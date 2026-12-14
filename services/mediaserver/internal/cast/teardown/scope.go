package teardown

import (
	"context"
	"errors"
	"slices"
	"sync"
)

// Scope owns workers and passive resources for one attempt or seek.
// Workers and publications stop before storage is released in reverse acquisition order.
type Scope struct {
	// ctx is what stopping the workers cancels; their joins drop what that provoked.
	ctx context.Context
	// mu guards what follows: a delivery that changes while it plays registers what it starts after the preparation is done.
	mu       sync.Mutex
	stack    []func() error
	joins    []func() error
	signals  []func()
	retired  sync.WaitGroup
	stopping bool
	failures []error
}

// NewScope uses ctx to distinguish cancellation from independent worker failures.
func NewScope(ctx context.Context) *Scope { return &Scope{ctx: ctx} }

// Push registers a resource to release after the workers have joined.
func (r *Scope) Push(release func() error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stack = append(r.stack, release)
}

// Interrupt registers a nonblocking stop request, sent before any joins.
func (r *Scope) Interrupt(stop func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.signals = append(r.signals, stop)
}

// Worker registers a stop request and its matching join as one acquisition.
// A nil stop means the worker observes the attempt context directly.
func (r *Scope) Worker(stop func(), join func() error) {
	r.mu.Lock()
	r.joins = append(r.joins, join)
	if stop != nil && !r.stopping {
		r.signals = append(r.signals, stop)
		stop = nil
	}
	r.mu.Unlock()
	// An outstanding request can start a worker after shutdown has begun.
	if stop != nil {
		stop()
	}
}

// Publication starts unpublishing alongside other stop requests. All requests
// must return before the scope releases any storage they could borrow.
func (r *Scope) Publication(close func() error) {
	done := make(chan error, 1)
	r.Worker(func() { go func() { done <- close() }() }, func() error { return <-done })
}

// Signal requests shutdown without waiting for any worker.
func (r *Scope) Signal() {
	r.mu.Lock()
	r.stopping = true
	signals := r.signals
	r.signals = nil
	r.mu.Unlock()
	for _, stop := range signals {
		stop()
	}
}

// Retire releases a superseded seek without blocking the next one. Only
// failures need to be retained until the attempt ends.
func (r *Scope) Retire(previous *Scope) {
	r.retired.Go(func() {
		if err := Failures(r.ctx, previous.Release()); err != nil {
			r.mu.Lock()
			r.failures = append(r.failures, err)
			r.mu.Unlock()
		}
	})
}

// Release waits for the workers to stop and then releases their resources.
// Its owner calls it after the last operation that can acquire resources has joined.
func (r *Scope) Release() error {
	r.Signal()
	var errs []error
	// A request still running while its publication closes can register the
	// previous seek's cleanup. Drain these joins before taking the storage.
	r.mu.Lock()
	for len(r.joins) != 0 {
		joins := r.joins
		r.joins = nil
		r.mu.Unlock()
		for _, join := range slices.Backward(joins) {
			errs = append(errs, Failures(r.ctx, join()))
		}
		r.mu.Lock()
	}
	stack := r.stack
	r.stack = nil
	r.mu.Unlock()
	// Publications have joined, so no request can retire another seek.
	r.retired.Wait()
	errs = append(errs, r.failures...)
	for _, release := range slices.Backward(stack) {
		errs = append(errs, release())
	}
	return errors.Join(errs...)
}
