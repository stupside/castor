package cast

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/lend"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// controls are the viewer's hold on a cast: the device pauses by itself where it can, and the loop running the attempts does the rest.
type controls struct {
	// cast ends what is asked of the device with it.
	cast   context.Context
	device *lend.Device
	helm   *recovery.Helm
	// parked is whether the cast waits for its viewer, which only a command given on a turn of theirs, or its end, changes.
	parked func() bool
	// pressing is held across each press and seek, so none starts on what another is changing.
	pressing sync.Mutex
}

// begin takes the viewer's turn; what they ask for ends with the cast, and done lets the next one in.
func (c *controls) begin(ctx context.Context) (asked context.Context, done func()) {
	c.pressing.Lock()
	asked, cancel := context.WithCancelCause(ctx)
	if c.cast.Err() != nil {
		cancel(errEnded)
	}
	stop := context.AfterFunc(c.cast, func() { cancel(errEnded) })
	return asked, func() {
		stop()
		cancel(nil)
		c.pressing.Unlock()
	}
}

// seek moves the cast to at in its media.
func (c *controls) seek(ctx context.Context, at time.Duration) error {
	ctx, done := c.begin(ctx)
	defer done()
	return c.ask(ctx, recovery.SeekTo{At: at})
}

// hold sets or ends the viewer's pause. A device with no pause of its own is parked, and started again where it was.
func (c *controls) hold(ctx context.Context, held bool) error {
	ctx, done := c.begin(ctx)
	defer done()
	switch {
	case c.parked() && held:
		return nil
	case c.parked():
		return c.ask(ctx, recovery.Resume{})
	}
	err := c.device.Hold(ctx, lend.Viewer, held)
	if !held || !errors.Is(err, media.ErrUnsupported) {
		return err
	}
	parking := c.ask(ctx, recovery.Park{At: c.device.Where()})
	if errors.Is(parking, recovery.ErrNoPosition) {
		// A live program waits for no one, so the device's own answer stands.
		return err
	}
	return parking
}

func (c *controls) ask(ctx context.Context, command recovery.Command) error {
	err := c.helm.Ask(ctx, command)
	if c.cast.Err() != nil {
		return errEnded
	}
	return err
}
