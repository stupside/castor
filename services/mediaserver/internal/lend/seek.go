package lend

import (
	"context"
	"errors"
	"log/slog"
	"time"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
	"google.golang.org/protobuf/types/known/durationpb"
)

const (
	// seekWait is how long a device has to answer a seek, the last one it still loads from included, and askWait to ask for the stream from there once it did.
	seekWait = 8 * time.Second
	askWait  = time.Second
	// parkWait outlasts the actions the API server makes to stop a renderer, each of which it bounds.
	parkWait = 10 * time.Second
	// leaveWait is short, as the device is handed another stream whether or not it stopped.
	leaveWait = 2 * time.Second
)

// errNotAsked is a device that took a seek and asked for nothing, as a renderer that ignores it.
var errNotAsked = errors.New("the device did not ask for the stream from there")

// Seek has the device move to at within the stream it plays, false where castor has to prepare one from there.
func (d *Device) Seek(ctx context.Context, at time.Duration) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	within := at - d.begins
	if d.seeks == nil || ctx.Err() != nil || !d.streaming() || within < 0 || within >= d.runtime {
		return false
	}
	// The contract seeks to a whole second, so that is the position the device asks for.
	within = within.Truncate(time.Second)
	if err := d.seekWithin(ctx, within); err != nil {
		slog.InfoContext(ctx, "the device did not seek within its stream, so castor prepares one from there", "at", at, "error", err)
		return false
	}
	d.said.At, d.said.Asked = within, time.Now()
	d.publish()
	d.accepted = d.requested
	return true
}

func (d *Device) seekWithin(ctx context.Context, within time.Duration) error {
	asked, forget := d.seeks.Expect(within)
	defer forget()
	answering, cancel := context.WithTimeout(ctx, seekWait)
	defer cancel()
	if err := d.done(answering, &mediav1.DeviceCommand_Call{Operation: &mediav1.DeviceCommand_Call_Seek{Seek: &mediav1.DeviceCommand_Seek{Position: durationpb.New(within)}}}); err != nil {
		select {
		// A renderer can play from there before it answers.
		case <-asked:
			return nil
		default:
			return err
		}
	}
	select {
	case <-asked:
		return nil
	case <-time.After(askWait):
		return errNotAsked
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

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
	// A device that asks for positions would ask for one of a stream being withdrawn.
	if d.seeks != nil && d.streaming() {
		if err := d.stop(ctx, leaveWait); err != nil {
			slog.InfoContext(ctx, "the device did not stop before its stream was replaced", "error", err)
		}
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
