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

type operation struct {
	event attempt.Event
	err   error
	done  chan struct{}
	// off calls the operation off: once it ends, what the operation reports is not heard.
	off context.Context
}

// coordinator owns one attempt: preparation, state transitions, playback, and
// cleanup. Only its event loop changes state; preparation registers resources
// before handing them back. Operations retain results through cancellation.
type coordinator struct {
	device     Device
	maxBitrate media.Bitrate
	climb      time.Duration
	job        preparationJob

	ctx  context.Context
	stop context.CancelCauseFunc
	// scope undoes everything the attempt acquired, once it ends.
	scope *teardown.Scope

	machine      *machine.Machine[attempt.State, attempt.Event]
	presentation presentation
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
			if c.presentation.delivery != nil {
				if made, sent, ok := starved(c.presentation.feed, *c.presentation.delivery); ok {
					c.starvation = health.DeviceStarved("the playing cast", made, sent)
				}
			}
		},
		attempt.PlaybackStarted: func(context.Context) { c.presentation.reached.reached = health.Playing },
	})
}

func (c *coordinator) launch(event attempt.Event, work func() error) *operation {
	return c.start(&operation{event: event}, work)
}

// A local transition retires a watch. Stopping the entire attempt still
// collects failures from the watches that were current at shutdown.
var errSuperseded = errors.New("watch superseded")

func (op *operation) superseded() bool {
	return op.off != nil && context.Cause(op.off) == errSuperseded
}

func (c *coordinator) launchUntil(off context.Context, event attempt.Event, work func() error) *operation {
	return c.start(&operation{event: event, off: off}, work)
}

func (c *coordinator) start(op *operation, work func() error) *operation {
	op.done = make(chan struct{})
	c.operations = append(c.operations, op)
	go func() {
		defer close(op.done)
		op.err = work()
		// Producer watches only report failures. A clean EOF leaves playback
		// running until the receiver finishes or the delivery drains.
		if op.event == attempt.Failed && op.err == nil {
			return
		}

		select {
		case c.events <- op:
		case <-c.ctx.Done():
		}
	}()
	return op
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
		c.presentation = verified.presentation
		c.ready = &verified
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
		p := c.ready.presentation
		if p.delivery != nil {
			if err := p.delivery.output.Err(); err != nil {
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

// watchProduction watches what makes the delivery anew, until it ends or the device seeks.
func (c *coordinator) watchProduction() {
	d := c.presentation.delivery
	if d == nil {
		return
	}
	c.made, c.unmade = context.WithCancelCause(c.ctx)
	made := c.made
	c.launchUntil(made, attempt.Failed, func() error { return ended(made, d.output) })
	if f := c.presentation.feed; f.buffered != nil && d.output != f.buffered.reader {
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
	if d := c.presentation.delivery; d != nil {
		c.settle(d)
		c.watchHealth(d)
		c.watchSeeks(d)
	}
}

// settle waits for the device to take the whole of what is made, once it is made.
func (c *coordinator) settle(d *delivery) {
	made := c.made
	produced := make(chan struct{})
	go func() {
		if madeDone(made, d.output) != nil {
			close(produced)
		}
	}()
	c.launchUntil(made, attempt.DeliverySettled, func() error { return d.sink.Wait(made, produced) })
}

// watchHealth judges the playing cast until nothing is left to judge.
func (c *coordinator) watchHealth(d *delivery) {
	aud := d.sink.Audience()
	if aud == nil {
		return
	}
	observer := health.Observe(playingMonitor(c.presentation.feed, *d, aud, c.maxBitrate, c.climb, c.device))
	c.observer = observer
	watching, stop := context.WithCancelCause(c.ctx)
	c.stopHealth = stop
	c.launchUntil(watching, attempt.HealthEnded, func() error { return wedgedOn(observeHealth(watching, observer, c.device, d.rate), *d) })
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
	d := c.presentation.delivery
	c.unmade(errSuperseded)
	c.watchProduction()
	c.settle(d)
	if c.stopDrain != nil {
		c.stopDrain(errSuperseded)
		c.stopDrain = nil
		c.watchHealth(d)
	}
	c.watchSeeks(d)
}

const (
	// drainGrace is how long past the media it holds a device that took the whole stream is given to say it ended.
	drainGrace = 30 * time.Second
	// drainMost bounds that wait for a device that cannot say where it is.
	drainMost = 5 * time.Minute
	askFor    = 5 * time.Second
)

// drain waits for a device that took the whole stream to say it played it out; one that never says is let go once that media has had time to play.
func (c *coordinator) drain() {
	if c.stopHealth != nil {
		c.stopHealth(errSuperseded)
	}
	d := c.presentation.delivery
	waiting, stop := context.WithCancelCause(c.ctx)
	c.stopDrain = stop
	c.launchUntil(waiting, attempt.DrainElapsed, func() error {
		// Castor held the device only while its read lagged, and that read is over.
		if err := c.device.Resume(waiting); err != nil {
			slog.WarnContext(waiting, "the device castor held would not resume", "error", err)
		}
		left, _, _ := c.leftToPlay(waiting, d)
		slog.InfoContext(waiting, "the device took the whole stream and plays out what it holds", "left", left.Round(time.Second))
		for {
			select {
			case <-time.After(left + drainGrace):
			case <-waiting.Done():
				return nil
			}
			// A paused device, or one still moving through what it holds, has not played out yet.
			next, held, known := c.leftToPlay(waiting, d)
			if !known || !held && (next == 0 || next >= left) {
				slog.WarnContext(waiting, "the device never said it ended; the cast ends with the media it held")
				return nil
			}
			left = next
		}
	})
}

// leftToPlay is what the device has yet to play of d, and whether it is paused.
func (c *coordinator) leftToPlay(ctx context.Context, d *delivery) (left time.Duration, held, known bool) {
	at, held, known := askPosition(ctx, c.device)
	if !known {
		return drainMost, false, false
	}
	return min(drainMost, max(0, d.output.Progress().Position-at)), held, true
}
