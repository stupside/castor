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
	"google.golang.org/protobuf/types/known/durationpb"
)

// run finds the source's streams, readies them and casts them on d, then ends with how that went.
func (c *cast) run(d *lend.Device, helm *recovery.Helm) {
	defer awake.Hold()()
	go d.Follow(c.ctx)
	c.end(eventEnd, outcome(c.ctx, c.play(d, helm)))
}

func (c *cast) play(d *lend.Device, helm *recovery.Helm) error {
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
	return c.caster.Play(c.ctx, d, c.publisher, ready, c.start, c, helm)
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
	if v := c.viewer.Load(); try > 1 && v != nil {
		v.device.Reload(c.ctx)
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

// Parked shows the cast paused at at, where it waits for its viewer.
func (c *cast) Parked(at time.Duration) {
	c.fire(eventPark, func(next *view) {
		casting := next.status.GetCasting()
		casting.Playhead = &castorv1.Playhead{Position: durationpb.New(at), Duration: casting.GetPlayhead().GetDuration(), Paused: true}
	})
}

// Resumed shows the cast going on from where it waited.
func (c *cast) Resumed() {
	c.fire(eventResume, func(next *view) { next.status.GetCasting().GetPlayhead().Paused = false })
}

// recoveryAction translates the engine's actions at the contract edge: switch-candidate is RECOVERY_ACTION_SWITCH_CANDIDATE.
func recoveryAction(action recovery.Action) castorv1.RecoveryAction {
	kind, _ := settings.ParseEnum[castorv1.RecoveryAction](strings.ReplaceAll(string(action), "-", "_"))
	return kind
}
