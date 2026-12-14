// Package execute runs one attempt of a cast over real processes, servers and devices.
package execute

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/stupside/castor/internal/machine"
	"github.com/stupside/castor/internal/telemetry"
	"github.com/stupside/castor/services/mediaserver/internal/cast/compose"
	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/attempt"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

var _ recovery.Runner = Cast{}

// Run casts a end to end; everything it acquired is released before its outcome is read.
func (c Cast) Run(parent context.Context, a recovery.Attempt) (result recovery.Outcome) {
	parent, finish := telemetry.Start(parent, telemetry.Attempt)
	defer func() { finish(result.Err) }()
	if err := a.Program.Validate(); err != nil {
		err = fmt.Errorf("attempt has no valid media program: %w", err)
		return recovery.Outcome{Err: err, Evidence: evidence(ran{}, err, parent.Err() != nil).Evidence}
	}
	r, err := newCoordinator(parent, c, a).run()
	finding := evidence(r, err, parent.Err() != nil)
	out := recovery.Outcome{Err: err, Evidence: finding.Evidence}
	if err != nil {
		finding.retire(parent, c.Encoders)
		out.Evidence = withPlace(parent, c.Device, a, out.Evidence)
	}
	return out
}

// ran is how far an attempt got, where its playback began, and the read it started on the way (nil where it read nothing).
type ran struct {
	reached health.Phase
	began   time.Duration
	reader  *pull
	// seen is the playing watch's last reading.
	seen health.Vitals
}

// coordinator owns one attempt: preparation, state transitions, playback, and
// cleanup. Only its event loop changes state; preparation registers resources
// before handing them back. Operations retain results through cancellation.
type coordinator struct {
	device     playback.Device
	maxBitrate media.Bitrate
	climb      time.Duration
	job        preparationJob

	ctx  context.Context
	stop context.CancelCauseFunc
	// scope undoes everything the attempt acquired, once it ends.
	scope *teardown.Scope

	machine      *machine.Machine[attempt.State, attempt.Event]
	ready        *readyPresentation
	events       chan *operation
	failures     chan error
	operations   []*operation
	preparation  *operation
	terminal     *operation
	cause        error
	interruption error
	delivered    bool
	starvation   *health.Fault
	// made is the delivery as made since playback began or the device last sought; what watches it is called off with it.
	made       context.Context
	unmade     context.CancelCauseFunc
	stopHealth context.CancelCauseFunc
	stopDrain  context.CancelCauseFunc
	// observer judges the playing cast, nil before it plays.
	observer *health.Observer
}

func newCoordinator(parent context.Context, c Cast, a recovery.Attempt) *coordinator {
	ctx, cancel := context.WithCancelCause(parent)
	rel := teardown.NewScope(ctx)
	// Signal every owner before joining or releasing any resource.
	rel.Interrupt(func() { cancel(nil) })
	s := &coordinator{
		device:     c.Device,
		maxBitrate: c.MaxBitrate,
		climb:      a.Climb,
		ctx:        ctx,
		stop:       cancel,
		scope:      rel,
		events:     make(chan *operation),
		failures:   make(chan error),
	}
	s.machine = s.attemptMachine()
	s.job.newPreparer = func() preparer {
		return newPreparation(ctx, c, a, rel, s.failures)
	}
	return s
}

// Callbacks update state-local evidence. Operations and cleanup remain owned
// by the coordinator outside FSM callbacks.
func (c *coordinator) attemptMachine() *machine.Machine[attempt.State, attempt.Event] {
	return attempt.New(map[attempt.Event]func(context.Context){
		attempt.Cancelled: func(context.Context) { c.interruption = context.Cause(c.ctx) },
		attempt.PlaybackEnded: func(context.Context) {
			// Capture starvation before cleanup changes the producer's completion.
			if d := c.ready.local(); d != nil {
				if made, sent, ok := starved(c.ready.feed, *d); ok {
					c.starvation = health.DeviceStarved("the playing cast", made, sent)
				}
			}
		},
		attempt.PlaybackStarted: func(context.Context) { c.ready.reached.reached = health.Playing },
	})
}

func (c *coordinator) run() (ran, error) {
	if c.ctx.Err() != nil {
		c.move(attempt.Cancelled)
		return c.finish()
	}

	c.move(attempt.InspectionStarted)
	if c.machine.Is(attempt.Inspecting) {
		c.preparation = c.launch(attempt.InspectionFinished, c.job.inspect)
	}
	c.loop()
	return c.finish()
}

// move is an event the attempt takes; one its state refuses is an orchestration failure that stops it the machine's own way.
func (c *coordinator) move(event attempt.Event) {
	c.cause = errors.Join(c.cause, c.machine.FireOrFail(c.ctx, event, attempt.Failed))
}

func (c *coordinator) loop() {
	for !c.machine.Is(attempt.Stopping) {
		// Cancellation takes precedence over starting another operation, including
		// when an operation completion was already queued.
		if c.ctx.Err() != nil {
			c.move(attempt.Cancelled)
			break
		}
		select {
		case <-c.ctx.Done():
			c.move(attempt.Cancelled)
		case err := <-c.failures:
			c.cause = errors.Join(c.cause, err)
			c.move(attempt.Failed)
		case op := <-c.events:
			if c.ctx.Err() != nil {
				c.move(attempt.Cancelled)
				continue
			}
			if !op.superseded() {
				c.complete(op)
			}
		}
	}
}

// complete accepts a completion before starting any work for its destination.
func (c *coordinator) complete(op *operation) {
	switch {
	case op.err != nil:
		c.move(attempt.Failed)
	case op.event == attempt.PresentationReady:
		c.acceptPresentation()
	default:
		c.move(op.event)
	}

	if c.machine.Is(attempt.Stopping) {
		c.terminal = op
		return
	}

	switch c.machine.State() {
	case attempt.Planning:
		next := attempt.ProductionStarted
		if c.job.pending.kind == compose.Handoff {
			next = attempt.PresentationReady
		}
		c.preparation = c.launch(next, c.job.plan)
	case attempt.Producing:
		c.preparation = c.launch(attempt.PresentationReady, c.job.produce)
	case attempt.Ready:
		c.startPlayback()
	case attempt.PlayingBack:
		if op.event == attempt.DeliverySought {
			c.sought()
		} else {
			c.observePlayback()
		}
	case attempt.Draining:
		c.drain()
	}
}

func (c *coordinator) acceptPresentation() {
	verified, err := certifyPresentation(c.job.pending.presentation)
	if err != nil {
		c.cause = errors.Join(c.cause, err)
		c.move(attempt.Failed)
		return
	}
	c.move(attempt.PresentationReady)
	if c.machine.Is(attempt.Ready) {
		c.ready = verified
	}
}

func (c *coordinator) startPlayback() {
	if !c.machine.Is(attempt.Ready) {
		return
	}
	c.watchProduction()
	c.move(attempt.PlaybackRequested)
	if !c.machine.Is(attempt.StartingPlayback) {
		return
	}
	c.launch(attempt.PlaybackStarted, func() error {
		if err := c.ctx.Err(); err != nil {
			return err
		}
		p := c.ready
		if d := p.local(); d != nil {
			if err := d.output.Err(); err != nil {
				return err
			}
		}
		if p.feed.buffered != nil {
			if err := p.feed.buffered.reader.Err(); err != nil {
				return err
			}
		}
		return c.ready.play(c.ctx, c.device)
	})
}

const (
	// drainGrace is how long past the media it holds a device that took the whole stream is given to say it ended.
	drainGrace = 30 * time.Second
	// drainMost limits the interval between checks, even for long buffers.
	drainMost = 5 * time.Minute
	askFor    = 5 * time.Second
)

// drain waits for a device that took the whole stream to say it played it out; one that never says is let go once that media has had time to play.
func (c *coordinator) drain() {
	if c.stopHealth != nil {
		c.stopHealth(errSuperseded)
	}
	d := c.ready.local()
	waiting, stop := context.WithCancelCause(c.ctx)
	c.stopDrain = stop
	c.launchUntil(waiting, attempt.DrainElapsed, func() error {
		// Castor held the device only while its read lagged, and that read is over.
		if err := c.device.Resume(waiting); err != nil {
			slog.WarnContext(waiting, "the device castor held would not resume", "error", err)
		}
		last := c.drainPosition(waiting, d)
		slog.InfoContext(waiting, "the device took the whole stream and plays out what it holds", "left", last.left.Round(time.Second), "known", last.known)
		for {
			select {
			case <-time.After(last.wait()):
			case <-waiting.Done():
				return nil
			}

			next := c.drainPosition(waiting, d)
			if next.finishedAfter(last) {
				slog.WarnContext(waiting, "the device never said it ended; the cast ends with the media it held")
				return nil
			}
			last = next
		}
	})
}

type drainPosition struct {
	left          time.Duration
	paused, known bool
}

func (c *coordinator) drainPosition(ctx context.Context, d *delivery) drainPosition {
	at, paused, known := askPosition(ctx, c.device)
	if !known {
		return drainPosition{}
	}
	return drainPosition{left: max(0, d.output.Progress().Position-at), paused: paused, known: true}
}

func (p drainPosition) wait() time.Duration {
	if !p.known {
		return drainMost + drainGrace
	}
	return min(drainMost, p.left) + drainGrace
}

// Only compare actual playback samples. A missing reading or a pause
// breaks the interval over which we can conclude playback has stalled.
func (p drainPosition) finishedAfter(last drainPosition) bool {
	switch {
	case !p.known:
		// An unavailable receiver gets one bounded wait. A short buffer
		// already had its full playing time plus grace.
		return !last.known || !last.paused && last.left <= drainMost
	case p.paused:
		return false
	case p.left == 0:
		return true
	default:
		return last.known && !last.paused && p.left == last.left
	}
}
