package execute

import (
	"context"
	"errors"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/production"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/storage"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// diagnosis keeps the concrete encoder name local to execution.
type diagnosis struct {
	recovery.Evidence
	hardware string
}

// evidence is what an attempt left behind, read from how far it ran and how it ended.
func evidence(r ran, err error, cancelled bool) diagnosis {
	var hardware string
	e := recovery.Evidence{Reached: r.reached, Began: r.began, Cancelled: cancelled, Vitals: r.seen}
	if err == nil {
		e.Reached = health.Delivered
	}
	// A read cast reaches its delivery only once the playback gate proved the buffer.
	e.Buffered = r.reader != nil && r.reached >= health.Opening

	if p := r.reader; p != nil {
		e.ReadErr = p.Err()
		e.ReadExit = p.exitStatus()
		e.ReadIncomplete = p.lostMedia()
		e.Copied = p.copying()
		e.Lines = p.Evidence()
		// A hardware encode that exited on its own is retried in software: its exit cannot tell the encoder from the source.
		if name := p.tail().HardwareEncoder(); name != "" && e.ReadErr != nil && e.ReadExit > 0 {
			e.EncodeErr, hardware = e.ReadErr, name
		}
	}

	if refused, ok := errors.AsType[*playRefused](err); ok {
		e.PlayErr, e.Handoff = refused.err, refused.source
	}
	if unread, ok := errors.AsType[*timelineUnreadable](err); ok {
		e.TimelineErr = unread.err
	}
	if failed, ok := errors.AsType[*production.Failure](err); ok {
		e.EncodeErr, hardware, e.Lines = failed.Err, failed.Hardware, failed.Lines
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
	e.Hardware = hardware != ""
	return diagnosis{Evidence: e, hardware: hardware}
}

// withPlace asks the device where it got to when its encode failed in a delivery no watch placed the viewer in.
func withPlace(ctx context.Context, dev Device, a recovery.Attempt, e recovery.Evidence) recovery.Evidence {
	// A live program resumes at its edge, and a gone device has no place to say.
	if ctx.Err() != nil || e.EncodeErr == nil || e.Reached < health.Playing || e.DeviceGone != nil || a.Live() {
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
func askPosition(ctx context.Context, dev Device) (at time.Duration, held, known bool) {
	asking, cancel := context.WithTimeout(ctx, askFor)
	defer cancel()
	return dev.Position(asking)
}
