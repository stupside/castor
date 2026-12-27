package recovery

import (
	"context"
	"errors"
	"sync/atomic"
	"time"
)

var (
	// ErrNoPosition refuses a seek outside the media, or into a live one.
	ErrNoPosition = errors.New("the media has no such position")
	// ErrIdle refuses a command no attempt is there to take.
	ErrIdle = errors.New("no attempt is running")
	// ErrNotParked refuses to resume a cast that is not parked.
	ErrNotParked = errors.New("the cast is not parked")
)

// Command is what a viewer asks of a cast that may change which attempt runs: SeekTo, Park or Resume.
type Command interface{ command() }

// SeekTo moves the cast to At in its media; one its viewer paused stays paused there.
type SeekTo struct{ At time.Duration }

// Park stops the device and has the cast wait at At, with no attempt running, until it is resumed.
type Park struct{ At time.Duration }

// Resume plays a parked cast from where it waits.
type Resume struct{}

func (SeekTo) command() {}
func (Park) command()   {}
func (Resume) command() {}

// Steered is the device of a cast, as far as moving the cast concerns it.
type Steered interface {
	// Seek has the device move to at within the stream it plays, false where it did not.
	Seek(ctx context.Context, at time.Duration) bool
	// ViewerHolds says the viewer paused the device.
	ViewerHolds() bool
	// Leave drops the stream the device plays, for another.
	Leave(ctx context.Context)
	// Park stops the device and drops its stream; one that refuses plays on.
	Park(ctx context.Context) error
}

// Helm takes a viewer's commands to the loop that runs the attempts, which alone decides on them.
type Helm struct {
	device   Steered
	requests chan request
	// over closes once the loop takes no more commands, nil while none takes any.
	over atomic.Pointer[chan struct{}]
}

// request is a command, answered once it was taken or refused.
type request struct {
	command Command
	answer  chan<- error
}

func NewHelm(device Steered) *Helm { return &Helm{device: device, requests: make(chan request)} }

// receive opens the helm to commands until the returned func is called.
func (h *Helm) receive() (stop func()) {
	over := make(chan struct{})
	h.over.Store(&over)
	return func() {
		h.over.Store(nil)
		close(over)
	}
}

// Ask has the loop take c, ErrIdle where no attempt is running to take it. Once taken, c is the cast's: a caller that leaves does not
// have the device half told to stop.
func (h *Helm) Ask(ctx context.Context, c Command) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	over := h.over.Load()
	if over == nil {
		return ErrIdle
	}
	answer := make(chan error, 1)
	select {
	case h.requests <- request{command: c, answer: answer}:
		return <-answer
	case <-*over:
		return ErrIdle
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}
