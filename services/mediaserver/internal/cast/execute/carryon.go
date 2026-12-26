package execute

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/codec"
	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/production"
	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// hangPoll is how often a chain's encoder is looked at for silence.
const hangPoll = 250 * time.Millisecond

// chainHangWindow is how long a hardware encoder with input left may make nothing; under health.Warmup, which judges the cast wedged.
var chainHangWindow = 5 * time.Second

// errChainHung is a chain's hardware encoder stopped for making nothing while its input waited.
var errChainHung = errors.New("the hardware encoder made nothing while its input waited")

// carryState is what of a stage's output the delivery took, and how the stage ended.
type carryState struct {
	// scan reads the stage's output for what opens in it; nil where the chain's container cannot be cut.
	scan splice.Scanner
	// from is where the stage's picture begins on the read's clock, and clock the last time seen on it.
	from, clock       time.Duration
	clocked           bool
	picture, sound    time.Duration
	pictured, sounded bool

	// took is a stage the delivery took output from, which only then can be told hung.
	took atomic.Bool
	hung atomic.Bool
	// replaced is a failed stage another was cut in for, whose failure is not the delivery's.
	replaced bool

	reaped sync.Once
	err    error
}

func newCarried(opts encoding.EncodeOptions) *carryState {
	c := &carryState{}
	if cuts := opts.Format.Cuts; cuts != nil {
		c.scan = cuts.Scanner()
	}
	return c
}

// begin says the stage's picture begins at pts on the read's clock.
func (c *carryState) begin(pts time.Duration) { c.from, c.clock, c.clocked = pts, pts, true }

// saw notes what of the stage's output the delivery took.
func (c *carryState) saw(p []byte) {
	c.took.Store(true)
	if c.scan == nil {
		return
	}
	c.scan.Scan(p, func(e splice.Event) {
		// The read's clock runs on where the stream's starts over.
		if c.clocked {
			e.PTS = c.scan.Nearest(e.PTS, c.clock)
		}
		c.clock, c.clocked = e.PTS, true
		if e.Kind == splice.Sound {
			c.sound, c.sounded = max(c.sound, e.PTS), true
			return
		}
		c.picture, c.pictured = max(c.picture, e.PTS), true
	})
}

// reap is how the stage's encoder ended, waited for once.
func (f *stage) reap(ctx context.Context) error {
	f.carry.reaped.Do(func() {
		f.carry.err = production.Result(ctx, f.proc, production.HardwareEncoder(f.opts.Video), true)
	})
	return f.carry.err
}

// result is how the stage ended for the delivery: a stage carried on, or stopped hung, leaves no failure of its own.
func (f *stage) result(ctx context.Context) error {
	if f.carry.hung.Load() {
		// A hung encoder may sit in a driver call that holds off even a kill, so it is reaped without waiting on it.
		go func() { _ = f.reap(ctx) }()
		return nil
	}
	err := f.reap(ctx)
	if f.carry.replaced {
		return nil
	}
	return err
}

// carryable is a stage a failed encoder can be carried on from: a hardware picture in a scanned stream, with software to plan.
func (f *stages) carryable(st *stage) bool {
	return st.carry.scan != nil && production.HardwareEncoder(st.opts.Video) != "" && f.spec.soft != nil
}

// carryOn cuts a software encoder in where the failed hardware one left the device; the error is a hung stage's own, where none could be.
func (f *stages) carryOn(failed *stage) (bool, error) {
	hung := failed.carry.hung.Load()
	name := production.HardwareEncoder(failed.opts.Video)
	var failure error
	if hung {
		failure = &production.Failure{Err: errChainHung, Hardware: name, Lines: failed.proc.Evidence().Lines}
	}
	if !f.carryable(failed) {
		return false, failure
	}
	crashed := false
	if !hung {
		failure = failed.reap(f.ctx)
		own, ok := errors.AsType[*production.Failure](failure)
		if !ok {
			return false, nil
		}
		crashed = own.Crashed
	}
	if hung || crashed {
		// The cast goes on, so no attempt's end tells later casts to leave this encoder out.
		d := diagnosis{}
		d.record(name, failure)
		d.retire(f.ctx, f.spec.pool)
	}
	// The picture the device was handed last may have been cut short, so it is made again.
	from := failed.carry.from
	if failed.carry.pictured {
		from = failed.carry.picture
	}
	cut, ok := failed.src.index.Buffered(from, 0)
	if !ok {
		cut, ok = failed.src.index.After(0)
	}
	if !ok {
		slog.WarnContext(f.ctx, "no keyframe to carry the delivery on in software from", "encoder", name, "error", failure)
		return false, failure
	}
	opts, err := f.spec.soft(failed.src, f.ceiling())
	if err != nil {
		slog.WarnContext(f.ctx, "the delivery cannot be planned in software", "encoder", name, "error", errors.Join(failure, err))
		return false, failure
	}
	if venc, encoded := opts.Video.Encode(); encoded && from > cut.PTS {
		venc.From = from
		opts.Video = codec.Encode(venc)
	}
	var skip splice.Trimmer
	if failed.carry.sounded {
		skip = encoding.SpoolFormat.Cuts.Trimmer(cut.Tables, failed.carry.sound+time.Nanosecond)
	}
	next, err := cutStage(f.ctx, f.ctx, failed.src, f.spec, opts, cut, skip)
	if err != nil {
		slog.WarnContext(f.ctx, "software could not carry the delivery on", "encoder", name, "error", errors.Join(failure, err))
		return false, failure
	}
	next.carry.begin(from)
	failed.carry.replaced = true
	f.mu.Lock()
	changed := f.next != nil
	if !changed {
		f.next = next
	}
	f.mu.Unlock()
	if changed {
		// A change of rate was cut in meanwhile, which takes over instead.
		next.close()
	}
	f.advance()
	slog.WarnContext(f.ctx, "the hardware encoder failed, so the delivery carries on in software", "encoder", name, "from", from.Round(time.Millisecond), "error", failure)
	return true, nil
}

// watchHang stops a hardware encoder that makes nothing for chainHangWindow, so the chain carries it on.
func (f *stages) watchHang(ctx context.Context) {
	if f.spec.soft == nil {
		return
	}
	tick := time.NewTicker(hangPoll)
	defer tick.Stop()
	var watched *stage
	var quiet time.Duration
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		cur := f.current()
		if cur != watched {
			watched, quiet = cur, 0
		}
		if !f.carryable(cur) || !cur.carry.took.Load() || cur.carry.hung.Load() || !cur.made.Waiting() || !cur.in.Behind() {
			quiet = 0
			continue
		}
		if quiet += hangPoll; quiet >= chainHangWindow {
			cur.carry.hung.Store(true)
			slog.WarnContext(ctx, "the hardware encoder made nothing while its input waited, so it is stopped", "encoder", cur.opts.Video.Name(), "waited", quiet)
			cur.kill()
		}
	}
}

// softPlan is the plan of a chain's stages with hardware left out, nil where the host carries none on.
func (s *preparation) softPlan(opts encodePlan) func(*pull, media.Bitrate) (encoding.EncodeOptions, error) {
	if !s.CarryOn {
		return nil
	}
	software := *s
	software.attempt.Software = true
	return software.stagePlan(opts)
}
