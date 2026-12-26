package execute

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/production"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/storage"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// Recovery handles one failure. Several encoders can fail in the same attempt.
type diagnosis struct {
	recovery.Evidence
	retirements map[string]error
}

// evidence is what an attempt left behind, read from how far it ran and how it ended.
func evidence(r ran, err error, cancelled bool) diagnosis {
	d := diagnosis{Reached: r.reached, Began: r.began, Cancelled: cancelled, Vitals: r.seen}
	e := &d.Evidence
	if err == nil {
		e.Reached = health.Delivered
	}
	// A read cast reaches its delivery only once the playback gate proved the buffer.
	e.Buffered = r.reader != nil && r.reached >= health.Opening

	if p := r.reader; p != nil {
		read := p.current()
		status := read.proc.Evidence()
		e.ReadErr = p.Err()
		e.ReadExit = status.ExitStatus
		e.ReadIncomplete = read.proc.LostMedia()
		e.Copied = read.floor.Copied()
		e.Lines = status.Lines
		// A hardware encode that exited on its own is retried in software: its exit cannot tell the encoder from the source.
		if name := p.HardwareEncoder(); name != "" && e.ReadErr != nil && e.ReadExit > 0 {
			e.EncodeErr, e.Hardware = e.ReadErr, true
			if status.Crashed() {
				d.record(name, e.ReadErr)
			}
		}
	}

	if refused, ok := errors.AsType[*playRefused](err); ok {
		e.PlayErr, e.Handoff = refused.err, refused.source
	}
	if unread, ok := errors.AsType[*timelineUnreadable](err); ok {
		e.TimelineErr = unread.err
	}
	if failed, ok := errors.AsType[*production.Failure](err); ok {
		e.EncodeErr, e.Hardware, e.Lines = failed.Err, failed.Hardware != "", failed.Lines
		d.checkFailures(err)
	}
	if undelivered, ok := errors.AsType[*health.Undelivered](err); ok {
		e.Undelivered = undelivered
	}
	// A device its family saw go away while the cast played (reported by the playback observer).
	if gone, ok := errors.AsType[*media.Gone](err); ok {
		e.DeviceGone = gone
	}
	if verdict, ok := errors.AsType[*health.Fault](err); ok {
		e.Verdict, e.Vitals = verdict.Kind, verdict.Vitals
		if len(e.Lines) == 0 {
			e.Lines = verdict.Evidence
		}
	}
	if errors.Is(err, storage.ErrSpoolExpired) {
		e.ResourceErr = storage.ErrSpoolExpired
	}
	if errors.Is(err, storage.ErrSpoolLimit) || errors.Is(e.ReadErr, storage.ErrSpoolLimit) {
		e.ResourceErr = storage.ErrSpoolLimit
	}
	return d
}

// withPlace asks the device where it got to when its encode failed in a delivery no watch placed the viewer in.
func withPlace(ctx context.Context, dev playback.Device, a recovery.Attempt, e recovery.Evidence) recovery.Evidence {
	// A live program resumes at its edge, and a gone device has no place to say.
	if ctx.Err() != nil || e.EncodeErr == nil || e.Reached < health.Playing || e.DeviceGone != nil || a.Program.Live() {
		return e
	}
	if _, placed := e.Vitals.Reached(); placed {
		return e
	}
	// A device that has played says more than nothing; one that says nothing has not been watched.
	if at, _, known := askPosition(ctx, dev); known && at > 0 {
		e.Vitals = e.Vitals.WithHead(at)
	}
	return e
}

// askPosition is where dev says it plays, within askFor; known is false for a device that cannot say.
func askPosition(ctx context.Context, dev playback.Device) (at time.Duration, held, known bool) {
	asking, cancel := context.WithTimeout(ctx, askFor)
	defer cancel()
	return dev.Position(asking)
}

// A joined result can contain several stages and a separate watch verdict.
// Only a failure's own cause can implicate its hardware.
func (d *diagnosis) checkFailures(err error) {
	for ; err != nil; err = errors.Unwrap(err) {
		switch failure := err.(type) {
		case *production.Failure:
			fault, ok := failure.Err.(*health.Fault)
			if failure.Crashed || ok && fault.Kind == health.Wedged {
				d.record(failure.Hardware, failure.Err)
			}
		case interface{ Unwrap() []error }:
			for _, child := range failure.Unwrap() {
				d.checkFailures(child)
			}
		}
	}
}

func (d *diagnosis) record(name string, cause error) {
	if name == "" || d.Cancelled {
		return
	}
	// Shutdown may collect the same process exit again from its owner.
	if d.retirements == nil {
		d.retirements = make(map[string]error)
	}
	d.retirements[name] = cause
}

// A crash or hang retires the hardware encoder for the lifetime of the backend.
func (d diagnosis) retire(ctx context.Context, pool Encoders) {
	if pool == nil || ctx.Err() != nil {
		return
	}
	for name, cause := range d.retirements {
		if pool.Retire(name) {
			slog.WarnContext(ctx, "retiring hardware encoder until restart", "encoder", name, "error", cause)
		}
	}
}
