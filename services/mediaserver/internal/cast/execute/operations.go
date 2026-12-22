package execute

import (
	"context"
	"errors"

	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/attempt"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
)

type operation struct {
	event attempt.Event
	err   error
	done  chan struct{}
	// off calls the operation off: once it ends, what the operation reports is not heard.
	off context.Context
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

// A seek invalidates the previous delivery's settlement. Keep running workers
// and independent failures for join, even when cancellation races their result.
func (op *operation) finishedBeforeSeek() bool {
	select {
	case <-op.done:
		return op.err == nil || op.superseded()
	default:
		return false
	}
}

// join ends every coordinator operation, including preparation. Resource
// cleanup cannot race a late acquisition or an outstanding device command.
func (c *coordinator) join() error {
	c.stop(nil)
	// Preparation is the only operation allowed to register resources. Join it
	// before taking ownership of its partial acquisitions and sending stop signals.
	if c.preparation != nil {
		<-c.preparation.done
	}
	c.scope.Signal()
	err := c.cause
	for _, op := range c.operations {
		<-op.done
		if op.superseded() {
			continue
		}
		if op == c.terminal {
			err = errors.Join(err, op.err)
		} else {
			err = errors.Join(err, teardown.Failures(c.ctx, op.err))
		}
		// Only the delivery as made last counts, however the device's end raced it.
		if op.event == attempt.DeliverySettled && op.err == nil && op.off == c.playing.made {
			c.delivered = true
		}
	}
	return err
}

func (c *coordinator) finish() (ran, error) {
	err := c.join()
	p := c.ready
	if err == nil && c.interruption == nil && p != nil && p.local() != nil {
		if c.delivered {
			err = p.local().sink.Settled(p.local().output.Progress())
		} else if c.starvation != nil {
			err = c.starvation
		}
	}
	err = errors.Join(err, c.scope.Release())
	// This is the final transition: its error must join the returned outcome,
	// not be stored in c.cause after join has already collected it.
	err = errors.Join(err, c.machine.Fire(c.ctx, attempt.CleanupFinished))
	if c.interruption != nil {
		err = &recovery.Interrupted{Cause: c.interruption, Failure: err}
	}
	var r ran
	if p != nil {
		r = p.reached
	} else if c.preparation != nil {
		// Failed or interrupted preparation still supplies diagnostic evidence.
		r = c.job.pending.reached
	}
	// Read once every worker joined, so nothing still writes it.
	if c.playing.observer != nil {
		r.seen = c.playing.observer.Latest()
	}
	return r, err
}
