package execute

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/production"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
	"github.com/stupside/castor/services/mediaserver/internal/ffmpeg"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// cutWait bounds the wait for the next usable keyframe.
const cutWait = 30 * time.Second

// errCutMissed is an encoder that read past every cut offered before it could be stopped at one.
var errCutMissed = errors.New("the encoder read past the cut before it could be stopped")

// stage is one encoder reading the read's buffer from a place in it.
type stage struct {
	proc *ffmpeg.Process
	in   *splice.Cursor
	// src is the read whose buffer it reads, and opts how it makes what it passes.
	src  *pull
	opts encoding.EncodeOptions
	// made is the encoder's raw output; out buffers it.
	made *production.Output
	out  *bufio.Reader
	// passed is the bytes of its output the delivery took.
	passed int64
	// carry is what a failed hardware encoder is carried on from.
	carry *carryState
}

func newStage(proc *ffmpeg.Process, in *splice.Cursor, src *pull, opts encoding.EncodeOptions) *stage {
	made := &production.Output{Reader: proc.Stdout}
	return &stage{proc: proc, in: in, src: src, opts: opts, made: made, out: bufio.NewReaderSize(made, 64<<10), carry: newCarried(opts)}
}

func (f *stage) kill() {
	f.proc.Kill()
	_ = f.in.Close()
	_ = f.proc.Stdout.Close()
}

// close kills an encoder no chain will reap, and reaps it.
func (f *stage) close() {
	f.kill()
	_ = f.proc.Wait()
}

// stageSpec is how a delivery makes its stages: what each is to do over a read for a ceiling on the rate, and how it is started on an input.
type stageSpec struct {
	plan    func(src *pull, ceiling media.Bitrate) (encoding.EncodeOptions, error)
	probe   func(src *pull) media.ProbeInfo
	encoder production.Encoder
	pool    Encoders
	// ladder moves the read between the source's rungs, nil where it has one.
	ladder *ladder
	warm   *production.Warmup
	// soft plans what plan would in software, for a hardware encoder that fails; nil where nothing carries one on.
	soft func(src *pull, ceiling media.Bitrate) (encoding.EncodeOptions, error)
}

// stages is a chain of encoders over one buffer, each cut in where the last stopped, served as one stream no more than lead ahead of the device.
type stages struct {
	ctx    context.Context
	reader *pull
	spec   stageSpec
	out    splice.Joiner
	// from is where in the attempt's program the first encoder begins, which the chain's weight is counted from.
	from   time.Duration
	handed func() int64
	done   chan struct{}
	stop   func()
	err    error

	// switching serializes changes; mu guards the chain.
	switching sync.Mutex
	mu        sync.Mutex
	cur, next *stage
	retired   []*stage
	// base is the bytes the retired stages made.
	base int64

	lead     production.Lead
	passed   atomic.Int64
	withheld atomic.Bool

	// ceiling is the rate the chain was last cut for, which software carrying it on is made for too.
	ceiling atomic.Int64
}

// startStages starts the chain at first, from where in the program it begins, writing what it makes through write.
func startStages(
	parent context.Context,
	reader *pull,
	first *stage,
	from time.Duration,
	handed func() int64,
	spec stageSpec,
	write func(context.Context, io.Reader) error,
) *stages {
	ctx, cancel := context.WithCancel(parent)
	f := &stages{
		ctx:    ctx,
		reader: reader,
		spec:   spec,
		from:   from,
		handed: handed,
		cur:    first,
		done:   make(chan struct{}),
	}
	f.out = first.opts.Format.Cuts.Joiner(first.out)
	f.stop = func() {
		cancel()
		f.killAll()
	}
	stopped := context.AfterFunc(ctx, f.killAll)
	go f.watchHang(ctx)
	go func() {
		defer close(f.done)
		defer cancel()
		defer stopped()
		packaging := write(ctx, f)
		if packaging != nil {
			f.killAll()
		}
		f.release()
		f.err = errors.Join(teardown.Failures(ctx, packaging), f.results())
	}()
	return f
}

func (f *stages) all() []*stage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.DeleteFunc(append(slices.Clone(f.retired), f.cur, f.next), func(st *stage) bool { return st == nil })
}

func (f *stages) killAll() {
	for _, each := range f.all() {
		each.kill()
	}
}

func (f *stages) release() {
	for _, each := range f.all() {
		_ = each.in.Close()
		_ = each.proc.Stdout.Close()
	}
}

func (f *stages) results() error {
	var err error
	for _, each := range f.all() {
		err = errors.Join(err, each.result(f.ctx))
	}
	return err
}

// gate holds the delivery back while it is further ahead of the device than lead.
func (f *stages) gate() error {
	defer f.withheld.Store(false)
	for {
		handed := f.handed()
		if f.passed.Load()-handed <= f.lead.Allowance(f.Progress(), f.from, handed) {
			return nil
		}
		f.withheld.Store(true)
		select {
		case <-time.After(20 * time.Millisecond):
		case <-f.ctx.Done():
			return context.Cause(f.ctx)
		}
	}
}

// Withheld says the delivery is waiting for the device, so a device that took all it had been given did not outrun it.
func (f *stages) Withheld() bool { return f.withheld.Load() }

// Read is the stream the delivery writes: each encoder's output in turn, held back while the device is the lead behind.
func (f *stages) Read(p []byte) (int, error) {
	if err := f.gate(); err != nil {
		return 0, err
	}
	for {
		f.mu.Lock()
		cur := f.cur
		f.mu.Unlock()
		n, err := f.out.Read(p)
		if n > 0 {
			cur.passed += int64(n)
			cur.carry.saw(p[:n])
			f.passed.Add(int64(n))
			return n, nil
		}
		if errors.Is(err, io.EOF) && f.advance() {
			continue
		}
		if onward, failure := f.carryOn(cur); onward {
			continue
		} else if failure != nil {
			return 0, failure
		}
		return 0, err
	}
}

// advance takes up the encoder that was cut in for the one that ended, if there is one.
func (f *stages) advance() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.next == nil {
		return false
	}
	f.retired = append(f.retired, f.cur)
	f.base += f.cur.passed
	_ = f.cur.in.Close()
	f.out.Next(f.next.out)
	f.next.carry.sound, f.next.carry.sounded = f.cur.carry.sound, f.cur.carry.sounded
	f.cur, f.next = f.next, nil
	return true
}

// Switch cuts the delivery over to the plan for ceiling at the next keyframe the encoder has not read past; a newer ask replaces a cut still waiting.
func (f *stages) Switch(ctx context.Context, ceiling media.Bitrate) (int64, error) {
	f.switching.Lock()
	defer f.switching.Unlock()
	cur := f.current()
	change, err := f.spec.begin(ctx, f.ctx, cur.src, cur.in.Offset, ceiling)
	if err != nil {
		return 0, err
	}
	if !change.moved() && change.makes(cur.opts) {
		// What the stage makes already is what is asked, so a cut still waiting to replace it on the same read is withdrawn.
		if waiting, settled := f.withdraw(cur); settled {
			if waiting != nil {
				f.discard(waiting)
			}
			return 0, nil
		}
	}
	// An encoder that runs ahead while the new one warms up is cut further on the next time.
	for attempt := range cutAttempts {
		cur = f.current()
		cut, next, err := change.cut(ctx, cur.in.OffsetAfter(f.spec.warm.Margin(cur.src.Progress(), attempt)))
		if err != nil {
			change.abandon()
			return 0, err
		}
		superseded, stopped := f.cutIn(cur, cut.Offset, next)
		if stopped {
			if superseded != nil {
				f.discard(superseded)
			}
			change.done()
			f.ceiling.Store(int64(ceiling))
			slog.InfoContext(ctx, "the delivery is cut to a new encoder", append([]any{
				"at",
				cut.PTS.Round(time.Millisecond),
				"offset",
				cut.Offset,
				"ceiling",
				ceiling.String(),
			}, change.attrs()...)...)
			return 0, nil
		}
		f.discard(next)
	}
	change.abandon()
	return 0, errCutMissed
}

// discard stops an encoder that will not take over, and leaves it to be reaped with the chain.
func (f *stages) discard(st *stage) {
	st.kill()
	f.mu.Lock()
	f.retired = append(f.retired, st)
	f.mu.Unlock()
}

func (f *stages) current() *stage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cur
}

// withdraw drops the cut waiting to replace cur on cur's own read while cur can still read on; settled is that no cut is left to make.
func (f *stages) withdraw(cur *stage) (waiting *stage, settled bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// A stage on another read stands: the read cur makes from stopped when that stage was cut in.
	switch {
	case f.cur != cur:
		return nil, f.cur.src != cur.src
	case f.next == nil, f.next.src != cur.src:
		return nil, true
	case !cur.in.Unstop():
		return nil, false
	}
	waiting, f.next = f.next, nil
	return waiting, true
}

// cutIn has next take over from cur at byte at, refusing where cur moved on or cannot stop there.
func (f *stages) cutIn(cur *stage, at int64, next *stage) (superseded *stage, stopped bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cur != cur || !cur.in.Stop(at) {
		return nil, false
	}
	superseded, f.next = f.next, next
	return superseded, true
}

// cutStage starts an encoder on src's buffer from cut, less what skip drops, and waits for its first byte; life ends it, ctx the wait.
func cutStage(
	ctx, life context.Context,
	src *pull,
	spec stageSpec,
	opts encoding.EncodeOptions,
	cut splice.Cut,
	skip splice.Trimmer,
) (*stage, error) {
	in, err := splice.Open(life, src.spool, cut.Offset, cut.Tables, skip)
	if err != nil {
		return nil, fmt.Errorf("reading the buffer from the cut: %w", err)
	}
	proc, err := spec.encoder.Start(life, opts, in, nil)
	if err != nil {
		_ = in.Close()
		return nil, err
	}
	next := newStage(proc, in, src, opts)
	next.carry.from = cut.PTS
	began := time.Now()
	made := make(chan error, 1)
	go func() {
		_, err := next.out.Peek(1)
		made <- err
	}()
	select {
	case err := <-made:
		if err != nil {
			next.kill()
			failed := production.Result(life, proc, production.HardwareEncoder(opts.Video), true)
			// A failed cut never joins the chain. Retire its crashed encoder
			// here, before the watch logs the refusal and keeps playing.
			if own, ok := errors.AsType[*production.Failure](failed); ok {
				d := diagnosis{Cancelled: ctx.Err() != nil}
				d.checkFailures(own)
				d.retire(life, spec.pool)
				failed = own.WithLines()
			}
			return nil, fmt.Errorf("the encoder made nothing at the cut: %w", errors.Join(err, failed))
		}
		spec.warm.Observe(time.Since(began))
		return next, nil
	case <-time.After(health.Warmup):
		next.close()
		return nil, fmt.Errorf("the encoder made nothing at the cut within %s", health.Warmup)
	case <-ctx.Done():
		next.close()
		return nil, context.Cause(ctx)
	}
}

// Progress is what the chain has made: the bytes of every encoder, and the media since the read's picture began.
func (f *stages) Progress() media.Progress {
	f.mu.Lock()
	cur, base := f.cur, f.base
	f.mu.Unlock()
	made := cur.proc.Progress()
	// ffmpeg's out_time does not follow the media under -copyts, so the media is where the encoder has read the buffer to.
	at, _ := cur.src.index.At(cur.in.Offset())
	origin, _ := f.reader.index.First()
	return media.Progress{Position: max(0, at-origin), Bytes: base + made.Bytes, Speed: made.Speed}
}

func (f *stages) Done() <-chan struct{} { return f.done }

// Fed is castor waiting on the encoder with input left for it.
func (f *stages) Fed() bool {
	select {
	case <-f.done:
		return false
	default:
		cur := f.current()
		return cur.made.Waiting() && cur.in.Behind()
	}
}

func (f *stages) Err() error {
	select {
	case <-f.done:
		return f.err
	default:
		return nil
	}
}

func (f *stages) Evidence() []string {
	f.mu.Lock()
	cur := f.cur
	f.mu.Unlock()
	return cur.proc.Evidence().Lines
}

func (f *stages) HardwareEncoder() string { return production.HardwareEncoder(f.current().opts.Video) }

func (f *stages) Close() error {
	f.stop()
	<-f.done
	return f.err
}
