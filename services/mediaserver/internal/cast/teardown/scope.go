package teardown

import (
	"context"
	"errors"
	"slices"
	"sync"
)

// Scope owns workers and passive resources for one attempt, or for what may end before it: a seek, a read.
// Workers and publications stop before storage is released in reverse acquisition order.
type Scope struct {
	// ctx is what stopping the workers cancels; their joins drop what that provoked.
	ctx context.Context
	// parent releases this scope with its own, unless it was released before; nil for an attempt's.
	parent *Scope
	// mu guards what follows: a delivery that changes while it plays registers what it starts after the preparation is done.
	mu       sync.Mutex
	stack    []func() error
	joins    []func() error
	signals  []func()
	children []*Scope
	retired  sync.WaitGroup
	stopping bool
	failures []error
}

// NewScope uses ctx to distinguish cancellation from independent worker failures.
func NewScope(ctx context.Context) *Scope { return &Scope{ctx: ctx} }

// Child is a scope released with r, before r's own storage, or on its own earlier.
func (r *Scope) Child() *Scope {
	r.mu.Lock()
	defer r.mu.Unlock()
	child := &Scope{ctx: r.ctx, parent: r, stopping: r.stopping}
	r.children = append(r.children, child)
	return child
}

// leave takes r from its parent, false when it left before.
func (r *Scope) leave() bool {
	if r.parent == nil {
		return false
	}
	r.parent.mu.Lock()
	defer r.parent.mu.Unlock()
	i := slices.Index(r.parent.children, r)
	if i < 0 {
		return false
	}
	r.parent.children = slices.Delete(r.parent.children, i, i+1)
	return true
}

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
	children := slices.Clone(r.children)
	r.mu.Unlock()
	for _, stop := range signals {
		stop()
	}
	for _, child := range children {
		child.Signal()
	}
}

// Retire releases a child nothing uses any more without waiting for it; what
// fails is its parent's to report. A second call does nothing.
func (r *Scope) Retire() {
	if !r.leave() {
		return
	}
	parent := r.parent
	parent.retired.Go(func() {
		if err := Failures(parent.ctx, r.Release()); err != nil {
			parent.mu.Lock()
			parent.failures = append(parent.failures, err)
			parent.mu.Unlock()
		}
	})
}

// Release waits for the workers to stop and then releases their resources.
// Its owner calls it after the last operation that can acquire resources has joined.
func (r *Scope) Release() error {
	r.leave()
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
	stack, children := r.stack, slices.Clone(r.children)
	r.stack = nil
	r.mu.Unlock()
	// The workers have joined, so nothing can retire another child.
	r.retired.Wait()
	errs = append(errs, r.failures...)
	for _, child := range slices.Backward(children) {
		errs = append(errs, child.Release())
	}
	for _, release := range slices.Backward(stack) {
		errs = append(errs, release())
	}
	return errors.Join(errs...)
}
