package cast

import (
	"context"
	"errors"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	castorv1 "github.com/stupside/castor/gen/castor/v1"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/lend"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// hold sets or ends the viewer's pause. A device with no pause of its own is stopped, and started again where it was.
func (c *cast) hold(ctx context.Context, held bool) error {
	c.steering.Lock()
	defer c.steering.Unlock()
	ctx, done := c.whileRunning(ctx)
	defer done()
	d := c.device.Load()
	switch {
	case d == nil:
		return lend.ErrNotPlaying
	case c.parked != nil && held:
		return nil
	case c.parked != nil:
		return c.unpark(ctx)
	}
	err := d.Hold(ctx, lend.Viewer, held)
	if !held || !errors.Is(err, media.ErrUnsupported) {
		return err
	}
	parking := c.park(ctx, d.Where())
	if errors.Is(parking, recovery.ErrNoPosition) {
		// A live program does not wait for its viewer, so the device's own answer stands.
		return err
	}
	return parking
}

// whileRunning has what the viewer asks of the device end with the cast.
func (c *cast) whileRunning(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	stop := context.AfterFunc(c.ctx, func() { cancel(errEnded) })
	return ctx, func() {
		stop()
		cancel(nil)
	}
}

// park holds the cast at at until unpark, stopping the device unless an earlier pause did.
func (c *cast) park(ctx context.Context, at time.Duration) error {
	leave := (*lend.Device).Park
	if c.parked != nil {
		leave = (*lend.Device).Leave
	}
	if err := c.move(ctx, at, true, leave); err != nil {
		return err
	}
	c.parked = &at
	c.show(at, true)
	return nil
}

func (c *cast) unpark(ctx context.Context) error {
	at := *c.parked
	if err := c.move(ctx, at, false, (*lend.Device).Leave); err != nil {
		return err
	}
	c.parked = nil
	c.show(at, false)
	return nil
}

// leave cuts the line to the device, and ends a parked cast, which has no delivery left to end it.
func (c *cast) leave() {
	c.line.Leave()
	c.steering.Lock()
	defer c.steering.Unlock()
	if c.parked != nil {
		c.cancel(lend.ErrLenderLeft)
	}
}

// show publishes the saved position until the device reports a new one.
func (c *cast) show(at time.Duration, paused bool) {
	now, _ := c.now.Load()
	c.heard(&castorv1.Playhead{Position: durationpb.New(at), Duration: now.status.GetCasting().GetPlayhead().GetDuration(), Paused: paused})
}
