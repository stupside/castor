package execute

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/production"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// gate holds a buffered cast until its read has proven it can deliver, and its transcription leads.
func gate(ctx context.Context, buf *buffered) error {
	return awaitHealth(ctx, readMonitor(buf.reader, health.Monitor{
		Subject: "playback gate",
		Phase:   health.Reading,
		Lead:    buf.transcript,
	}))
}

// awaitArtifact waits for the artifact the device will fetch to exist.
func awaitArtifact(ctx context.Context, d delivery) error {
	artifact := d.sink.Artifact()
	return awaitHealth(ctx, health.Monitor{
		Subject:   artifact.Subject,
		Phase:     health.Opening,
		Producer:  d.output,
		Telemetry: d.output,
		Served:    d.output,
		Fed:       d.output.Fed,
		Landed:    artifact.Landed,
		Grace:     artifact.Grace,
	})
}

// wedgedOn types a wedged verdict as the failure of the encode making the delivery when it wedged.
func wedgedOn(err error, d delivery) error {
	if f, ok := errors.AsType[*health.Fault](err); ok && f.Kind == health.Wedged {
		return &production.Failure{Err: err, Hardware: d.output.HardwareEncoder(), Lines: d.output.Evidence()}
	}
	return err
}

// readMonitor judges a buffered cast by its read.
func readMonitor(reader *programRead, m health.Monitor) health.Monitor {
	m.Producer = reader
	m.Telemetry = reader
	m.Landed = func() (int64, error) { return reader.current().spool.Size(), nil }
	return m
}

// playingMonitor judges a buffered cast by its read and encoder, and one reading its source by its encoder.
func playingMonitor(
	f feed,
	d delivery,
	aud health.Audience,
	maxBitrate media.Bitrate,
	climb time.Duration,
	dev playback.Device,
) health.Monitor {
	m := health.Monitor{
		Subject:    "the playing cast",
		Phase:      health.Playing,
		Audience:   aud,
		Player:     dev,
		Published:  d.sink.Artifact().Published,
		Served:     d.output,
		Fed:        d.output.Fed,
		Switchable: d.rate != nil,
		MaxBitrate: maxBitrate,
		Asked:      maxBitrate,
		Climb:      climb,
	}

	if d.rate != nil {
		// A watch begun again after a seek starts from the rate the delivery was changed to, not the cast's own.
		m.Asked = d.rate.Ceiling()
	}

	if f.buffered != nil {
		// Only a read that can get ahead of the device is worth holding the device for.
		m.Holdable = !f.buffered.live
		return readMonitor(f.buffered.reader, m)
	}

	m.Producer, m.Telemetry = d.output, d.output
	m.Landed = d.sink.Artifact().Landed
	return m
}

// awaitHealth observes preparation gates, which cannot request playback control.
func awaitHealth(ctx context.Context, monitor health.Monitor) error {
	decision, err := health.Observe(monitor).Next(ctx)
	if err != nil {
		return err
	}
	if decision != health.Complete {
		return fmt.Errorf("preparation requested playback control: %d", decision)
	}
	return nil
}

// playbackControl is the command port borrowed by the health worker.
// The attempt cancels and joins that worker before releasing the device.
type playbackControl interface {
	Pause(context.Context) error
	Resume(context.Context) error
}

// observeHealth applies each of the observer's decisions, and reports how it went.
func observeHealth(ctx context.Context, observer *health.Observer, device playbackControl, rate switchable) error {
	for {
		decision, err := observer.Next(ctx)
		if err != nil || decision == health.Complete {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		switch decision {
		case health.Pause:
			observer.Applied(ctx, decision, device.Pause(ctx))
		case health.Resume:
			observer.Applied(ctx, decision, device.Resume(ctx))
		case health.ChangeRate:
			if rate == nil {
				return fmt.Errorf("a delivery that cannot change was asked to")
			}
			cut, switchErr := rate.Switch(ctx, observer.Target())
			if err := observer.Rated(ctx, cut, switchErr); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unknown playback control decision: %d", decision)
		}
	}
}
