package cast

import (
	"context"
	"errors"
	"strings"
	"time"

	castorv1 "github.com/stupside/castor/gen/castor/v1"
	"github.com/stupside/castor/internal/awake"
	"github.com/stupside/castor/internal/settings"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/lend"
)

// run finds the source's streams, readies them and casts them on d, then ends with how that went.
func (c *cast) run(d *lend.Device) {
	defer awake.Hold()()
	go d.Follow(c.ctx)
	c.end(eventEnd, outcome(c.ctx, c.play(d)))
}

func (c *cast) play(d *lend.Device) error {
	streams, err := c.source.streams()
	if err != nil {
		return err
	}
	c.fire(eventMeasure, func(next *view) { next.status.GetMeasuring().Streams = uint32(len(streams)) })
	ready, err := c.source.ready(c.ctx, c.caster, streams)
	if err != nil {
		return err
	}
	c.fire(eventRank, func(next *view) { next.status.GetMeasuring().Castable = new(uint32(len(ready))) })
	return c.caster.Play(c.ctx, d, c.publisher, ready, c.start, c, c.seeks)
}

// seek moves the cast to at in its media, refused while no attempt plays it.
func (c *cast) seek(ctx context.Context, at time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.ctx.Err() != nil {
		return errEnded
	}
	accepted := make(chan error, 1)
	select {
	// Recovery leaves the device before it starts the next attempt, so that attempt's Play always comes after.
	case c.seeks <- recovery.Seek{At: at, Accepted: accepted, Leaving: func() { c.device.Load().Reload() }}:
	default:
		return lend.ErrNotPlaying
	}
	select {
	case err := <-accepted:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// outcome preserves failures discovered while joining a canceled cast.
func outcome(ctx context.Context, err error) error {
	cause := context.Cause(ctx)
	if cause == nil {
		return err
	}
	if errors.Is(cause, context.Canceled) {
		cause = errStopped
	}
	if err == nil || err == context.Canceled {
		return cause
	}
	if errors.Is(err, cause) {
		return err
	}
	return errors.Join(cause, err)
}

// Attempting shows the cast on its try-th attempt.
func (c *cast) Attempting(try int) {
	// Invalidate outstanding position polls before publishing the next attempt.
	if d := c.device.Load(); try > 1 && d != nil {
		d.Reload()
	}
	c.fire(eventAttempt, func(next *view) {
		if next.status.GetCasting() == nil {
			measured := next.status.GetMeasuring()
			next.status.State = &castorv1.CastStatus_Casting{Casting: &castorv1.CastingStatus{
				Streams: measured.GetStreams(), Castable: measured.GetCastable(),
			}}
		}
		casting := next.status.GetCasting()
		casting.Attempt = uint32(try)
		casting.Playhead = nil
	})
}

// Revising shows the action the cast is revising its attempt with, and why.
func (c *cast) Revising(action recovery.Action, why string) {
	c.fire(eventRevise, func(next *view) {
		next.status.GetCasting().Revision = &castorv1.Revision{Action: recoveryAction(action), Why: why}
	})
}

// recoveryAction translates the engine's actions at the contract edge: switch-candidate is RECOVERY_ACTION_SWITCH_CANDIDATE.
func recoveryAction(action recovery.Action) castorv1.RecoveryAction {
	kind, _ := settings.ParseEnum[castorv1.RecoveryAction](strings.ReplaceAll(string(action), "-", "_"))
	return kind
}
