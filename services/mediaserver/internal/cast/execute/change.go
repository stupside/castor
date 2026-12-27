package execute

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/inspection"
	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/production"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source"
)

const (
	cutAttempts = 4

	// matchTolerance is how far apart two keyframes may lie to be the same picture of two rungs.
	matchTolerance = 20 * time.Millisecond

	// lookback is how far before a cut another rung is read from: a read begins at the segment holding the time asked, which can lie some way before it.
	lookback = 20 * time.Second

	// matchCuts is how many keyframes of the rung being left are tried for one the rung moved to has too.
	matchCuts = 8
)

// errUnmatched is a rung a device cannot follow from the one being left, which no later try changes.
var errUnmatched = errors.New("the rung does not match the one it would replace")

// errSought is why a change of rate the viewer moved the cast during was not made.
var errSought = errors.New("the viewer moved the cast meanwhile")

// measured reports that a probe says all carriesSame compares: a buffer just begun can name its sound and not say how it is made.
func measured(f inspection.Facts) bool {
	p := f.Probe
	return f.Complete && (!p.HasVideo() || p.VideoCodec != "") && (!p.HasAudio() || p.AudioChannels != 0 && p.AudioSampleRate != 0)
}

// carriesSame reports that two reads carry the same codecs and sound, which is what a device can follow from one to the other.
func carriesSame(a, b media.ProbeInfo) bool {
	return a.VideoCodec == b.VideoCodec && a.AudioCodec == b.AudioCodec && a.AudioChannels == b.AudioChannels && a.AudioSampleRate == b.AudioSampleRate
}

// change is how a delivery is made from its next cut on: the read it leaves, the one it carries on from, maybe the same, and the encode.
type change struct {
	from, to *pull
	opts     encoding.EncodeOptions
	// opened is a read started for the change, which goes with it if it is not made.
	opened bool
}

func (c *change) moved() bool { return c.to != c.from }

// makes reports that the encode opts already makes what the change plans.
func (c *change) makes(opts encoding.EncodeOptions) bool {
	return !c.moved() && reflect.DeepEqual(c.opts.Video, opts.Video) && reflect.DeepEqual(c.opts.Audio, opts.Audio)
}

// abandon drops what a change started that was not cut in.
func (c *change) abandon() {
	if c.opened {
		c.to.retire()
	}
}

// rateChanger changes the rate a stream is made at while the device plays it.
type rateChanger struct {
	*assembly
	stream output.Continuer
}

var _ switchable = (*rateChanger)(nil)

// Switch cuts the delivery over to the plan for ceiling at the next keyframe it is not past; a newer ask replaces a cut still waiting for the device.
func (r *rateChanger) Switch(ctx context.Context, ceiling media.Bitrate) (int64, error) {
	ctx, callOff := context.WithCancelCause(ctx)
	defer callOff(nil)
	if err := r.beginChange(callOff); err != nil {
		return 0, err
	}
	if r.changing.Acquire(ctx, 1) != nil {
		return 0, context.Cause(ctx)
	}
	defer r.changing.Release(1)
	from, err := r.changeRate(ctx, ceiling)
	if err != nil {
		return 0, err
	}
	r.limit(ceiling)
	return from, nil
}

// changeRate moves the cast to the rung that fits ceiling, and where it cannot, has the one it reads made to it.
func (r *rateChanger) changeRate(ctx context.Context, ceiling media.Bitrate) (int64, error) {
	rung, ok := r.otherRung(ceiling)
	if !ok {
		return r.cutTo(ctx, ceiling, nil)
	}
	from, err := r.cutTo(ctx, ceiling, &rung)
	if err == nil {
		return from, nil
	}
	if cause := context.Cause(ctx); cause != nil {
		return 0, cause
	}
	if errors.Is(err, errUnmatched) {
		r.spec.ladder.drop(rung)
	}
	slog.WarnContext(ctx, "the cast could not move to another rung of its source, so the one it reads is made to the rate", "rung", rung.Bitrate.String(), "ceiling", ceiling.String(), "error", err)
	return r.cutTo(ctx, ceiling, nil)
}

// otherRung is the rung to move to for ceiling, false where the cast stays on the one it reads.
func (r *rateChanger) otherRung(ceiling media.Bitrate) (source.Rendition, bool) {
	if r.spec.ladder == nil {
		return source.Rendition{}, false
	}
	select {
	case <-r.read.Done():
		// The rest of the program is buffered already.
		return source.Rendition{}, false
	default:
		return r.spec.ladder.choose(r.read.current().rung, ceiling)
	}
}

// cutTo cuts the delivery over to the plan for ceiling from rung, nil for the one the cast reads.
func (r *rateChanger) cutTo(ctx context.Context, ceiling media.Bitrate, rung *source.Rendition) (int64, error) {
	chain := r.now().chain
	if chain == nil {
		return r.startEncoding(ctx, ceiling, rung)
	}
	cur := chain.current()
	c, err := r.plan(ctx, cur.src, cur.in.Offset, ceiling, rung)
	if err != nil {
		return 0, err
	}
	if c.makes(cur.opts) && chain.keep(cur) {
		return 0, nil
	}
	at := func(margin int64) (int64, error) {
		if cur = chain.current(); cur.src != c.from {
			// The delivery moved to another read meanwhile, whose bytes the change was not planned on.
			return 0, errCutMissed
		}
		return cur.in.OffsetAfter(margin), nil
	}
	cut, err := r.make(ctx, c, at, func(cut splice.Cut, next *stage) (bool, error) {
		return chain.cutIn(cur, cut.Offset, next), nil
	})
	if err != nil {
		return 0, err
	}
	slog.InfoContext(ctx, "the delivery is cut to a new encoder", "at", cut.PTS.Round(time.Millisecond), "offset", cut.Offset, "ceiling", ceiling.String(), "rung", c.to.rung.Bitrate.String())
	return 0, nil
}

// startEncoding has encoders carry the stream on from the read's buffer, past what the device was written.
func (r *rateChanger) startEncoding(ctx context.Context, ceiling media.Bitrate, rung *source.Rendition) (int64, error) {
	c, err := r.plan(ctx, r.read.current(), r.handed, ceiling, rung)
	if err != nil {
		return 0, err
	}
	run := r.now().run
	at := func(margin int64) (int64, error) { return r.handed() + margin, nil }
	cut, err := r.make(ctx, c, at, func(cut splice.Cut, next *stage) (bool, error) {
		out, err := r.newSpool(c.opts.Format.Extension)
		if err != nil {
			return false, err
		}
		if !r.stream.Continue(cut.Offset, out) {
			// The device was written past the cut meanwhile.
			return false, out.Close()
		}
		r.become(making{run: run, chain: r.encodeInto(run, next, out, cut)})
		return true, nil
	})
	if err != nil {
		return 0, err
	}
	slog.InfoContext(ctx, "the stream carries on from an encoder", "after_byte", cut.Offset, "at", cut.PTS.Round(time.Millisecond), "ceiling", ceiling.String(), "rung", c.to.rung.Bitrate.String())
	return cut.Offset, nil
}

// plan is the change to ceiling from the read from to rung, nil for the one the cast reads now; offset is the byte of from the delivery has passed.
func (r *rateChanger) plan(ctx context.Context, from *pull, offset func() int64, ceiling media.Bitrate, rung *source.Rendition) (*change, error) {
	if rung != nil {
		return r.moveTo(ctx, from, offset, *rung, ceiling)
	}
	// A move still waiting for the device has the cast read another rung than the one it leaves, which has stopped.
	to := r.read.current()
	opts, err := r.spec.plan(to, ceiling)
	if err != nil {
		return nil, fmt.Errorf("planning the cast for %s: %w", ceiling, err)
	}
	return &change{from: from, to: to, opts: opts}, nil
}

// moveTo starts reading rung from a little before the next cut of the read being left, so that it has the keyframe to meet it at.
func (r *rateChanger) moveTo(ctx context.Context, from *pull, offset func() int64, rung source.Rendition, ceiling media.Bitrate) (*change, error) {
	cut, err := nextCut(ctx, from, offset()+production.CutMargin)
	if err != nil {
		return nil, err
	}
	to, err := r.spec.ladder.open(ctx, r.now().run, rung, max(0, from.programAt(cut.PTS)-lookback), from, r.file("rung", encoding.SpoolFormat.Extension))
	if err != nil {
		return nil, err
	}
	c := &change{from: from, to: to, opened: true}
	left, taken := r.spec.measure(from), r.spec.measure(to)
	if !measured(left) || !measured(taken) {
		c.abandon()
		return nil, errors.New("the rung could not be compared with the one it would replace")
	}
	if !carriesSame(left.Probe, taken.Probe) {
		c.abandon()
		return nil, fmt.Errorf("%w: it carries other codecs or sound", errUnmatched)
	}
	if c.opts, err = r.spec.plan(to, ceiling); err != nil {
		c.abandon()
		return nil, err
	}
	return c, nil
}

// nextCut is the first keyframe of read at or past offset, once it is made.
func nextCut(ctx context.Context, read *pull, offset int64) (splice.Cut, error) {
	waiting, cancel := context.WithTimeout(ctx, cutWait)
	defer cancel()
	cut, err := read.index.Wait(waiting, offset)
	if err != nil {
		return splice.Cut{}, fmt.Errorf("finding a keyframe to cut at: %w", err)
	}
	return cut, nil
}

// meet is the first keyframe at or past offset that both reads of the change have, as each has it.
func (c *change) meet(ctx context.Context, offset int64) (left, taken splice.Cut, err error) {
	ctx, cancel := context.WithTimeout(ctx, cutWait)
	defer cancel()
	if left, err = nextCut(ctx, c.from, offset); err != nil || !c.moved() {
		return left, left, err
	}
	for range matchCuts {
		taken, err = c.to.index.Matching(ctx, left.PTS, matchTolerance)
		if !errors.Is(err, splice.ErrNoMatch) {
			return left, taken, err
		}
		if left, err = nextCut(ctx, c.from, left.Offset+1); err != nil {
			return left, taken, err
		}
	}
	return left, taken, fmt.Errorf("%w: it has no keyframe where that one has", errUnmatched)
}

// cut finds where the change can be made at or past offset, and starts the encoder taking over there.
func (r *rateChanger) cut(ctx context.Context, c *change, offset int64) (splice.Cut, *stage, error) {
	left, taken, err := c.meet(ctx, offset)
	if err != nil {
		return splice.Cut{}, nil, err
	}
	// A rung is cut in at the picture, but not at the sound the one it replaces has already given the device.
	var skip splice.Trimmer
	if c.moved() {
		if next, ok := c.from.index.SoundAfter(left.Offset); ok {
			skip = encoding.SpoolFormat.Cuts.Trimmer(taken.Tables, next)
		}
	}
	st, err := cutStage(ctx, r.reads.ctx, c.to, r.spec, c.opts, taken, skip)
	return left, st, err
}

// errCutMissed is a delivery that was past every cut offered before it could be stopped at one.
var errCutMissed = errors.New("the delivery was past the cut before it could be stopped")

// make cuts the change in: at is the byte a cut must be past to leave margin, and cutIn has the delivery take over there, refusing where it is past it.
func (r *rateChanger) make(ctx context.Context, c *change, at func(margin int64) (int64, error), cutIn func(splice.Cut, *stage) (bool, error)) (splice.Cut, error) {
	// A delivery that runs on while the new encoder warms up is cut further on the next time.
	for attempt := range cutAttempts {
		// The margin is in bytes of the buffer being left, even after a seek or a pending rung change.
		offset, err := at(r.spec.warm.Margin(c.from.progress(), attempt))
		if err != nil {
			c.abandon()
			return splice.Cut{}, err
		}
		cut, next, err := r.cut(ctx, c, offset)
		if err != nil {
			c.abandon()
			return splice.Cut{}, err
		}
		if err := context.Cause(ctx); err != nil {
			next.close()
			c.abandon()
			return splice.Cut{}, err
		}
		made, err := cutIn(cut, next)
		if made {
			if c.opened {
				r.read.carryOn(c.to)
			}
			return cut, nil
		}
		next.close()
		if err != nil {
			c.abandon()
			return splice.Cut{}, err
		}
	}
	c.abandon()
	return splice.Cut{}, errCutMissed
}
