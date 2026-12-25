package cast

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	castorv1 "github.com/stupside/castor/gen/castor/v1"
	"github.com/stupside/castor/services/mediaserver/internal/lend"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// hold sets or ends the viewer's pause. A device with no pause of its own is stopped, and started again where it was.
func (c *cast) hold(ctx context.Context, held bool) error {
	c.steering.Lock()
	defer c.steering.Unlock()
	d := c.device.Load()
	switch {
	case d == nil:
		return lend.ErrNotPlaying
	case c.parked != nil && held:
		return nil
	case c.parked != nil:
		return c.unpark()
	}
	err := d.Hold(ctx, lend.Viewer, held)
	if !held || !errors.Is(err, media.ErrUnsupported) {
		return err
	}
	if parking := c.park(d.Where()); parking != nil {
		return fmt.Errorf("%w; stopping it instead: %w", err, parking)
	}
	// Stopped only once recovery left the stream, or it would read the stop as the stream's end.
	if err := d.Stop(ctx); err != nil {
		slog.WarnContext(ctx, "the device plays what it fetched, since it did not stop for the viewer's pause", "error", err)
	}
	return nil
}

// park leaves the stream the device plays, and holds the cast at at until unpark.
func (c *cast) park(at time.Duration) error {
	if err := c.move(at, true); err != nil {
		return err
	}
	c.parked = &at
	c.show(at, true)
	return nil
}

func (c *cast) unpark() error {
	at := *c.parked
	if err := c.move(at, false); err != nil {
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

// show has the playhead at at until the device says where it plays.
func (c *cast) show(at time.Duration, paused bool) {
	now, _ := c.now.Load()
	c.heard(&castorv1.Playhead{Position: durationpb.New(at), Duration: now.status.GetCasting().GetPlayhead().GetDuration(), Paused: paused})
}
