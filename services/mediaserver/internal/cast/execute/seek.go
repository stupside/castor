package execute

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/storage"
	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
)

// bufferedReserve is the media a growing buffer must hold past a position to be played from there while the source still arrives.
const bufferedReserve = 20 * time.Second

// Seek moves the current delivery only after the new position is ready.
func (a *adjustable) Seek(ctx context.Context, at time.Duration) error {
	if a.seeks != nil {
		// Said as the device asks, since making the stream from there can take longer than a seek waits.
		a.seeks.Requested(at)
	}
	a.changing.Lock()
	defer a.changing.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	err := a.move(ctx, at)
	if ctx.Err() == nil {
		a.mu.Lock()
		a.unserved = unserved{err: err, at: time.Now()}
		a.mu.Unlock()
	}
	if err != nil {
		return err
	}
	select {
	case a.sought <- struct{}{}:
	default:
	}
	return nil
}

// Unserved is the failure of the device's last seek, nil once it was served one or took more of the stream it had.
func (a *adjustable) Unserved() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.audience.Transfer().Last.After(a.unserved.at) {
		return nil
	}
	return a.unserved.err
}

// move tries the current output, then the buffered source, then a fresh read.
func (a *adjustable) move(ctx context.Context, at time.Duration) error {
	if a.seeks != nil {
		if replayed, err := a.replay(ctx, at); replayed || err != nil {
			return err
		}
	}

	run := a.attempt.Child()
	read, first, err := a.readFrom(ctx, run, at)
	if err == nil {
		err = a.restart(ctx, run, read, first)
	}
	if err != nil {
		return errors.Join(err, run.Release())
	}
	return nil
}

// replay serves at from what is buffered, false where the source has to be read again.
func (a *adjustable) replay(ctx context.Context, at time.Duration) (bool, error) {
	if a.stream.Reopen(at) {
		return true, nil
	}
	read := a.read.current()
	reserve := bufferedReserve
	if _, complete := read.spool.Snapshot(); complete {
		if read.spool.Err() != nil {
			return false, nil
		}
		reserve = 0
	}
	cut, ok := read.index.Buffered(a.read.clockAt(at), reserve)
	if !ok {
		return false, nil
	}
	began := a.read.at(cut.PTS)
	if began != at && a.stream.Reopen(began) {
		return true, nil
	}
	current := a.now()
	if current.chain == nil {
		return a.stream.Replay(began, read.spool, cut.Offset, cut.Tables), nil
	}
	return true, a.restart(ctx, current.run, read, cut)
}

// restart publishes a prepared replacement before retiring the previous producer.
// A buffered seek replaces only the encoder. Its source keeps running.
func (a *adjustable) restart(ctx context.Context, run *teardown.Scope, read *pull, first splice.Cut) error {
	next := making{run: run}
	out := read.spool
	if a.now().chain != nil {
		var err error
		out, next.chain, err = a.encodeFrom(ctx, run, read, first)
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
	began := a.read.at(first.PTS)
	left := a.become(next)
	a.stream.Restart(began, out)
	if left.run == run {
		left.chain.scope.Retire()
		// A chain that had yet to take up its new rung still held the one before.
		if src := left.chain.current().src; src != read {
			src.retire()
		}
	} else {
		a.read.seekTo(read)
		left.run.Retire()
	}
	slog.InfoContext(ctx, "restarted delivery", "at", began, "buffered", left.run == run, "encoded", next.chain != nil)
	return nil
}

// readFrom starts reading the rung the cast reads now from at, and waits for its first keyframe.
func (a *adjustable) readFrom(ctx context.Context, run *teardown.Scope, at time.Duration) (*pull, splice.Cut, error) {
	from, program := a.read.current(), a.reads.attempt.Program
	if a.spec.ladder != nil {
		var err error
		if program, err = a.spec.ladder.program(ctx, from.rung); err != nil {
			return nil, splice.Cut{}, err
		}
	}
	return a.reads.at(ctx, run, program, from.rung, a.reads.attempt.Program.Start+at, from, a.file("seek", encoding.SpoolFormat.Extension), &from.probe)
}

// encodeFrom starts encoders over read from first at the rate asked now, making a stream of their own.
func (a *adjustable) encodeFrom(ctx context.Context, run *teardown.Scope, read *pull, first splice.Cut) (*storage.Spool, *stages, error) {
	ceiling := a.Ceiling()
	opts, err := a.spec.plan(read, ceiling)
	if err != nil {
		return nil, nil, fmt.Errorf("planning the cast for %s: %w", ceiling, err)
	}
	st, err := cutStage(ctx, a.reads.ctx, read, a.spec, opts, first, nil)
	if err != nil {
		return nil, nil, err
	}
	out, err := a.newSpool(opts.Format.Extension)
	if err != nil {
		st.close()
		return nil, nil, err
	}
	return out, a.encodeInto(run, st, out, splice.Cut{PTS: first.PTS}), nil
}
