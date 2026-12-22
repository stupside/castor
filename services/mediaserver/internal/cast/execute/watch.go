package execute

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/attempt"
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
func readMonitor(reader *pull, m health.Monitor) health.Monitor {
	m.Producer = reader
	m.Telemetry = reader
	m.Landed = func() (int64, error) { return reader.tail().spool.Size(), nil }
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
		Playhead:   dev,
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

// observeHealth applies each decision synchronously in the same worker that
// reports it to the observer. The health FSM itself has no device dependency.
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
			err = observer.Applied(ctx, decision, device.Pause(ctx))
		case health.Resume:
			err = observer.Applied(ctx, decision, device.Resume(ctx))
		case health.ChangeRate:
			if rate == nil {
				return fmt.Errorf("a delivery that cannot change was asked to")
			}
			cut, switchErr := rate.Switch(ctx, observer.Target())
			err = observer.Rated(ctx, cut, switchErr)
		default:
			return fmt.Errorf("unknown playback control decision: %d", decision)
		}
		if err != nil {
			return err
		}
	}
}

// playingWatches is what watches the delivery while the device plays it, each called off by its own cancel.
type playingWatches struct {
	// made is the delivery as made since playback began or the device last sought; what watches it is called off with it.
	made       context.Context
	unmade     context.CancelCauseFunc
	stopHealth context.CancelCauseFunc
	// stopDrain is nil unless the device plays out what it holds.
	stopDrain context.CancelCauseFunc
	// observer judges the playing cast, nil before it plays.
	observer *health.Observer
}

// watchProduction watches what makes the delivery anew, until it ends or the device seeks.
func (c *coordinator) watchProduction() {
	d := c.ready.local()
	if d == nil {
		return
	}
	c.playing.made, c.playing.unmade = context.WithCancelCause(c.ctx)
	made := c.playing.made
	c.launchUntil(made, attempt.Failed, func() error { return ended(made, d.output) })
	if f := c.ready.feed; f.buffered != nil && d.output != f.buffered.reader {
		c.launchUntil(made, attempt.Failed, func() error { return ended(made, f.buffered.reader) })
	}
}

// ended says how what makes p ended, nothing where made ended first.
func ended(made context.Context, p producer) error {
	if madeDone(made, p) == nil {
		return nil
	}
	return p.Err()
}

// madeDone is p's Done once what makes p ended, followed through changes of rate or rung; nil once made ends first.
func madeDone(made context.Context, p producer) <-chan struct{} {
	for done := p.Done(); ; done = p.Done() {
		select {
		case <-done:
			if p.Done() == done {
				return done
			}
		case <-made.Done():
			return nil
		}
	}
}

func (c *coordinator) observePlayback() {
	c.launch(attempt.PlaybackEnded, func() error { return c.device.AwaitEnd(c.ctx) })
	if d := c.ready.local(); d != nil {
		c.settle(d)
		c.watchHealth(d)
		c.watchSeeks(d)
	}
}

// settle waits for the device to take the whole of what is made, once it is made.
func (c *coordinator) settle(d *delivery) {
	made := c.playing.made
	c.launchUntil(made, attempt.DeliverySettled, func() error {
		watching, stop := context.WithCancel(made)
		produced := make(chan struct{})
		var watch sync.WaitGroup
		watch.Go(func() {
			if madeDone(watching, d.output) != nil {
				close(produced)
			}
		})
		err := d.sink.Wait(made, produced)
		// A sink can return before the producer finishes.
		stop()
		watch.Wait()
		return err
	})
}

// watchHealth judges the playing cast until nothing is left to judge.
func (c *coordinator) watchHealth(d *delivery) {
	aud := d.sink.Audience()
	if aud == nil {
		return
	}
	observer := health.Observe(playingMonitor(c.ready.feed, *d, aud, c.maxBitrate, c.climb, c.device))
	c.playing.observer = observer
	watching, stop := context.WithCancelCause(c.ctx)
	c.playing.stopHealth = stop
	c.launchUntil(watching, attempt.Failed, func() error { return wedgedOn(observeHealth(watching, observer, c.device, d.rate), *d) })
}

func (c *coordinator) watchSeeks(d *delivery) {
	if d.sought == nil {
		return
	}
	c.launch(attempt.DeliverySought, func() error {
		select {
		case <-d.sought:
		case <-c.ctx.Done():
		}
		return nil
	})
}

// sought watches the delivery made anew from where the device asked, the device being no longer let play out what it held.
func (c *coordinator) sought() {
	d := c.ready.local()
	c.playing.unmade(errSuperseded)
	c.operations = slices.DeleteFunc(c.operations, (*operation).finishedBeforeSeek)
	c.watchProduction()
	c.settle(d)
	if c.playing.stopDrain != nil {
		c.playing.stopDrain(errSuperseded)
		c.playing.stopDrain = nil
		c.watchHealth(d)
	}
	c.watchSeeks(d)
}
