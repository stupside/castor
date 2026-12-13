package execute

import (
	"errors"

	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/attempt"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
)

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
		if op.event == attempt.DeliverySettled && op.err == nil && op.off == c.made {
			c.delivered = true
		}
	}
	return err
}

func (c *coordinator) finish() (ran, error) {
	err := c.join()
	p := c.presentation
	if err == nil && c.interruption == nil && p.delivery != nil {
		if c.delivered {
			err = p.delivery.sink.Settled(p.delivery.output.Progress())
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
	r := p.reached
	if c.ready == nil && c.preparation != nil {
		// Failed or interrupted preparation still supplies diagnostic evidence.
		r = c.job.pending.reached
	}
	// Read once every worker joined, so nothing still writes it.
	if c.observer != nil {
		r.seen = c.observer.Latest()
	}
	return r, err
}
