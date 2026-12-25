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
	// seekWait is how long a device has to answer a seek, and askWait to ask for the stream from there once it did.
	seekWait = 5 * time.Second
	askWait  = time.Second
	stopWait = 2 * time.Second
)

// errNotAsked is a device that took a seek and asked for nothing, as a renderer that ignores it.
var errNotAsked = errors.New("the device did not ask for the stream from there")

// Seek has the device move to at within the stream it plays, false where castor has to prepare one from there.
func (d *Device) Seek(ctx context.Context, at time.Duration) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	within := at - d.begins
	if d.asked == nil || !d.streaming() || within < 0 || within >= d.runtime {
		return false
	}
	// The playhead moves at once, since the device answers only when it plays again.
	d.at, d.saidAt = within, time.Now()
	d.publish()
	if err := d.seekWithin(ctx, within); err != nil {
		slog.InfoContext(ctx, "the device did not seek within its stream, so castor prepares one from there", "at", at, "error", err)
		return false
	}
	d.accepted = d.requested
	return true
}

// seekWithin takes the device asking for the stream, not its answer, for the seek made.
func (d *Device) seekWithin(ctx context.Context, within time.Duration) error {
	select {
	case <-d.asked:
	default:
	}
	answering, cancel := context.WithTimeout(ctx, seekWait)
	defer cancel()
	err := d.done(answering, &mediav1.DeviceCommand_Call{Operation: &mediav1.DeviceCommand_Call_Seek{Seek: &mediav1.DeviceCommand_Seek{Position: durationpb.New(within)}}})
	if err != nil {
		select {
		case <-d.asked:
			return nil
		default:
			return err
		}
	}
	select {
	case <-d.asked:
		return nil
	case <-time.After(askWait):
		return errNotAsked
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// stop ends the stream before castor takes it away: cut while it plays, a Samsung shows its viewer a network error.
func (d *Device) stop(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopWait)
	defer cancel()
	if err := d.done(ctx, &mediav1.DeviceCommand_Call{Operation: &mediav1.DeviceCommand_Call_Stop{Stop: &mediav1.DeviceCommand_Stop{}}}); err != nil {
		slog.InfoContext(ctx, "the device did not stop before castor took its stream away", "error", err)
	}
}
