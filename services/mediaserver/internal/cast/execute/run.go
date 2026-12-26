// Package execute runs one attempt of a cast over real processes, servers and devices.
package execute

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/stupside/castor/internal/telemetry"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
)

var _ recovery.Runner = Cast{}

// Run casts a end to end; everything it acquired is released before its outcome is read.
func (c Cast) Run(parent context.Context, a recovery.Attempt) (result recovery.Outcome) {
	parent, finish := telemetry.Start(parent, telemetry.Attempt)
	defer func() { finish(result.Err) }()
	if err := a.Program.Validate(); err != nil {
		err = fmt.Errorf("attempt has no valid media program: %w", err)
		return recovery.Outcome{Err: err, Evidence: evidence(ran{}, err, parent.Err() != nil).Evidence}
	}
	l := newLifetime(parent)
	r, err := c.perform(l, a)
	err = l.end(err)
	finding := evidence(r, err, parent.Err() != nil)
	out := recovery.Outcome{Err: err, Evidence: finding.Evidence}
	if err != nil {
		finding.retire(parent, c.Encoders)
		out.Evidence = withPlace(parent, c.Device, a, out.Evidence)
	}
	return out
}

// ran is how far an attempt got, where its playback began, and the read it started on the way (nil where it read nothing).
type ran struct {
	reached health.Phase
	began   time.Duration
	reader  *programRead
	// seen is the playing watch's last reading.
	seen health.Vitals
}

// perform prepares what the device plays, then has it played.
func (c Cast) perform(l *lifetime, a recovery.Attempt) (ran, error) {
	if err := l.ctx.Err(); err != nil {
		return ran{}, err
	}
	shown, err := newPreparation(l, c, a).present()
	if err != nil {
		return shown.reached, err
	}
	return newPlayer(l.ctx, c, a, shown).play()
}

// lifetime is what one attempt runs within: what stops it, and all it must release once it ends.
type lifetime struct {
	parent, ctx context.Context
	// stop ends the attempt for a failure none of its steps would report.
	stop  context.CancelCauseFunc
	scope *teardown.Scope
}

func newLifetime(parent context.Context) *lifetime {
	ctx, stop := context.WithCancelCause(parent)
	l := &lifetime{parent: parent, ctx: ctx, stop: stop, scope: teardown.NewScope(ctx)}
	// Signal every owner before joining or releasing any resource.
	l.scope.Interrupt(func() { stop(nil) })
	return l
}

// end releases the attempt that ended on err, telling one stopped from outside from one that failed.
func (l *lifetime) end(err error) error {
	interrupted := err != nil && l.parent.Err() != nil
	err = errors.Join(teardown.Failures(l.ctx, err), l.scope.Release())
	if interrupted {
		return &recovery.Interrupted{Cause: context.Cause(l.parent), Failure: err}
	}
	// The release itself stops the attempt with a plain cancellation, so any other cause is a failure.
	if cause := context.Cause(l.ctx); l.parent.Err() == nil && cause != context.Canceled {
		err = errors.Join(cause, err)
	}
	return err
}
