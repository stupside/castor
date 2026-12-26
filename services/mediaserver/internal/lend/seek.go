package lend

import (
	"context"
	"errors"
	"time"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
)

// parkWait outlasts the actions the API server makes to stop a renderer, each of which it bounds.
const parkWait = 10 * time.Second

// Park stops the device and leaves its stream, for a viewer's pause it cannot make itself. A device that refuses plays on.
func (d *Device) Park(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.streaming() {
		return ErrNotPlaying
	}
	// A device that did not answer may well have stopped, so its stream is left rather than taken to have ended.
	if err := d.stop(ctx, parkWait); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	d.leaveStream(ctx)
	return nil
}

// Leave drops the stream the device plays, if any, for another. It refuses once ctx ended.
func (d *Device) Leave(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := context.Cause(ctx); err != nil {
		return err
	}
	d.leaveStream(ctx)
	return nil
}

func (d *Device) stop(ctx context.Context, wait time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	return d.done(ctx, &mediav1.DeviceCommand_Call{Operation: &mediav1.DeviceCommand_Call_Stop{Stop: &mediav1.DeviceCommand_Stop{}}})
}

// Where estimates the position between receiver readings, and from when it was handed its stream for one that never says.
func (d *Device) Where() time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	at := d.said.At
	switch {
	case d.said.Asked.IsZero():
		at = now.Sub(d.handed) - d.said.Stopped.For(now)
	case !d.moves.State().held():
		at += now.Sub(d.said.Asked)
	}
	if d.runtime > 0 {
		at = min(at, d.runtime)
	}
	return d.begins + at
}
