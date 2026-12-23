package execute

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/production"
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

// errNotTheSame is a rung that does not carry the same pictures and sound as the one being left.
var errNotTheSame = errors.New("the rung carries other media than the one it would replace")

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

// plan is the change to ceiling from the read from to the one the cast reads now, or to another rung of the source when the ladder says; offset is the byte of from the delivery has passed.
func (a *adjustable) plan(ctx context.Context, from *pull, offset func() int64, ceiling media.Bitrate) (*change, error) {
	// A move still waiting for the device has the cast read another rung than the one it leaves, which has stopped.
	to := a.read.current()
	if a.spec.ladder != nil {
		if rung, ok := a.spec.ladder.choose(to.rung, ceiling); ok {
			c, err := a.moveTo(ctx, from, offset, rung, ceiling)
			if err == nil {
				return c, nil
			}
			slog.WarnContext(ctx, "the cast could not move to another rung of its source, so it is made lighter from the one it reads", "rung", rung.Bitrate.String(), "error", err)
		}
	}
	opts, err := a.spec.plan(to, ceiling)
	if err != nil {
		return nil, fmt.Errorf("planning the cast for %s: %w", ceiling, err)
	}
	return &change{from: from, to: to, opts: opts}, nil
}

// moveTo starts reading rung from a little before the next cut of the read being left, so that it has the keyframe to meet it at.
func (a *adjustable) moveTo(ctx context.Context, from *pull, offset func() int64, rung source.Rendition, ceiling media.Bitrate) (*change, error) {
	select {
	case <-a.read.Done():
		return nil, errors.New("the read is complete")
	default:
	}
	cut, err := nextCut(ctx, from, offset()+production.CutMargin)
	if err != nil {
		return nil, err
	}
	to, err := a.spec.ladder.open(ctx, a.now().run, rung, max(0, from.programAt(cut.PTS)-lookback), from, a.file("rung", encoding.SpoolFormat.Extension))
	if err != nil {
		return nil, err
	}
	c := &change{from: from, to: to, opened: true}
	if c.opts, err = a.arrive(ctx, from, to, ceiling); err != nil {
		c.abandon()
		return nil, err
	}
	return c, nil
}

// arrive waits for the rung's first keyframe and plans the encode over what it carries.
func (a *adjustable) arrive(ctx context.Context, from, to *pull, ceiling media.Bitrate) (encoding.EncodeOptions, error) {
	if _, err := nextCut(ctx, to, 0); err != nil {
		return encoding.EncodeOptions{}, fmt.Errorf("opening the rung: %w", err)
	}
	if !carriesSame(a.spec.probe(from), a.spec.probe(to)) {
		return encoding.EncodeOptions{}, errNotTheSame
	}
	return a.spec.plan(to, ceiling)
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
	return left, taken, errors.New("the rung has no keyframe where the one it replaces has")
}

// cut finds where the change can be made at or past offset, and starts the encoder taking over there.
func (a *adjustable) cut(ctx context.Context, c *change, offset int64) (splice.Cut, *stage, error) {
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
	st, err := cutStage(ctx, a.reads.ctx, c.to, a.spec, c.opts, taken, skip)
	return left, st, err
}

// errCutMissed is a delivery that was past every cut offered before it could be stopped at one.
var errCutMissed = errors.New("the delivery was past the cut before it could be stopped")

// make cuts the change in: at is the byte a cut must be past to leave margin, and cutIn has the delivery take over there, refusing where it is past it.
func (a *adjustable) make(ctx context.Context, c *change, at func(margin int64) (int64, error), cutIn func(splice.Cut, *stage) (bool, error)) (splice.Cut, error) {
	// A delivery that runs on while the new encoder warms up is cut further on the next time.
	for attempt := range cutAttempts {
		offset, err := at(a.spec.warm.Margin(a.read.Progress(), attempt))
		if err != nil {
			c.abandon()
			return splice.Cut{}, err
		}
		cut, next, err := a.cut(ctx, c, offset)
		if err != nil {
			c.abandon()
			return splice.Cut{}, err
		}
		made, err := cutIn(cut, next)
		if made {
			if c.opened {
				a.read.carryOn(c.to)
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
