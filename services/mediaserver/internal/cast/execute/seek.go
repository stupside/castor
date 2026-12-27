package execute

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/stupside/castor/internal/latest"
	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/storage"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
)

// bufferedReserve is the media a growing buffer must hold past a position to be played from there while the source still arrives.
const bufferedReserve = 20 * time.Second

// seeker moves a stream to where its device asks for it, and publishes how each move went.
type seeker struct {
	*assembly
	stream output.Seekable
	// attempt outlives every seek.
	attempt *teardown.Scope
	// asked hears the device ask for a position, nil for one that is not told it may.
	asked *playback.SeekConfirmation
	last  *latest.Value[sought]
}

// sought is how the device's last seek went.
type sought struct {
	// served counts the seeks the stream was moved for.
	served int
	// refused is why it could not be moved, told the device at at, nil once it was.
	refused error
	at      time.Time
}

func newSeeker(a *assembly, stream output.Seekable, attempt *teardown.Scope, runtime time.Duration) *seeker {
	k := &seeker{assembly: a, stream: stream, attempt: attempt, last: latest.New(sought{})}
	if stream.SeekWith(runtime, k.Seek) {
		k.asked = new(playback.SeekConfirmation)
	}
	return k
}

// Seek moves the current delivery only after the new position is ready.
func (k *seeker) Seek(ctx context.Context, at time.Duration) error {
	k.beginSeek()
	defer k.endSeek()
	if k.asked != nil {
		// Said as the device asks, since making the stream from there can take longer than a seek waits.
		k.asked.Requested(at)
	}
	if err := k.changing.Acquire(ctx, 1); err != nil {
		return err
	}
	defer k.changing.Release(1)
	err := k.move(ctx, at)
	k.last.Update(func(was sought) (sought, bool) {
		switch {
		case err == nil:
			return sought{served: was.served + 1}, true
		case ctx.Err() != nil:
			// The device gave up on it, so it was told nothing.
			return was, false
		}
		return sought{served: was.served, refused: err, at: time.Now()}, true
	})
	return err
}

// followedSeeks is how far a reader has followed the device's seeks.
type followedSeeks struct {
	last *latest.Value[sought]
	// changed closes at the next seek, nil for a stream that takes none.
	changed <-chan struct{}
	served  int
}

func followSeeks(last *latest.Value[sought]) followedSeeks {
	f := followedSeeks{last: last}
	f.moved()
	return f
}

// moved catches up with the last seek, and says whether the stream was moved since the one before.
func (f *followedSeeks) moved() bool {
	last, changed := f.last.Load()
	moved := last.served != f.served
	f.changed, f.served = changed, last.served
	return moved
}

// refusal is why the device was not served the position it last asked for, nil where it was, or took more of the stream it had.
func (k *seeker) refusal() error {
	last, _ := k.last.Load()
	if last.refused == nil || k.audience.Transfer().Last.After(last.at) {
		return nil
	}
	return last.refused
}

// move tries the current output, then the buffered source, then a fresh read.
func (k *seeker) move(ctx context.Context, at time.Duration) error {
	if k.asked != nil {
		if replayed, err := k.replay(ctx, at); replayed || err != nil {
			return err
		}
	}

	run := k.attempt.Child()
	read, first, err := k.readFrom(ctx, run, at)
	if err == nil {
		err = k.restart(ctx, run, read, first)
	}
	if err != nil {
		return errors.Join(err, run.Release())
	}
	return nil
}

// replay serves at from what is buffered, false where the source has to be read again.
func (k *seeker) replay(ctx context.Context, at time.Duration) (bool, error) {
	if k.stream.Reopen(at) {
		return true, nil
	}
	read := k.read.current()
	reserve := bufferedReserve
	if _, complete := read.spool.Snapshot(); complete {
		if read.spool.Err() != nil {
			return false, nil
		}
		reserve = 0
	}
	cut, ok := read.index.Buffered(k.read.clockAt(at), reserve)
	if !ok {
		return false, nil
	}
	began := k.read.at(cut.PTS)
	if began != at && k.stream.Reopen(began) {
		return true, nil
	}
	current := k.now()
	if current.chain == nil {
		return k.stream.Replay(began, read.spool, cut.Offset, cut.Tables), nil
	}
	return true, k.restart(ctx, current.run, read, cut)
}

// restart publishes a prepared replacement before retiring the previous producer.
// A buffered seek replaces only the encoder. Its source keeps running.
func (k *seeker) restart(ctx context.Context, run *teardown.Scope, read *pull, first splice.Cut) error {
	next := making{run: run}
	out := read.spool
	if k.now().chain != nil {
		var err error
		out, next.chain, err = k.encodeFrom(ctx, run, read, first)
		if err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		if next.chain != nil {
			return errors.Join(err, next.chain.scope.Release())
		}
		return err
	}
	began := k.read.at(first.PTS)
	left := k.become(next)
	k.stream.Restart(began, out)
	if left.run == run {
		left.chain.scope.Retire()
		// A chain that had yet to take up its new rung still held the one before.
		if src := left.chain.current().src; src != read {
			src.retire()
		}
	} else {
		k.read.seekTo(read)
		left.run.Retire()
	}
	slog.InfoContext(ctx, "restarted delivery", "at", began, "buffered", left.run == run, "encoded", next.chain != nil)
	return nil
}

// readFrom starts reading the rung the cast reads now from at, and waits for its first keyframe.
func (k *seeker) readFrom(ctx context.Context, run *teardown.Scope, at time.Duration) (*pull, splice.Cut, error) {
	from, program := k.read.current(), k.reads.attempt.Program
	if k.spec.ladder != nil {
		var err error
		if program, err = k.spec.ladder.program(ctx, from.rung); err != nil {
			return nil, splice.Cut{}, err
		}
	}
	return k.reads.at(ctx, run, program, from.rung, k.reads.attempt.Program.Start+at, from, k.file("seek", encoding.SpoolFormat.Extension), &from.probe)
}

// encodeFrom starts encoders over read from first at the rate asked now, making a stream of their own.
func (k *seeker) encodeFrom(ctx context.Context, run *teardown.Scope, read *pull, first splice.Cut) (*storage.Spool, *stages, error) {
	ceiling := k.Ceiling()
	opts, err := k.spec.plan(read, ceiling)
	if err != nil {
		return nil, nil, fmt.Errorf("planning the cast for %s: %w", ceiling, err)
	}
	st, err := cutStage(ctx, k.reads.ctx, read, k.spec, opts, first, nil)
	if err != nil {
		return nil, nil, err
	}
	out, err := k.newSpool(opts.Format.Extension)
	if err != nil {
		st.close()
		return nil, nil, err
	}
	return out, k.encodeInto(run, st, out, splice.Cut{PTS: first.PTS}), nil
}
