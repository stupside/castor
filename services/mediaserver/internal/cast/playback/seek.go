package playback

import (
	"sync/atomic"
	"time"
)

// SeekConfirmation pairs a seek a device was told to make with its request for this stream from there. One is pending at a time.
type SeekConfirmation struct {
	pending atomic.Pointer[seek]
}

type seek struct {
	at    time.Duration
	asked chan struct{}
}

// Expect returns a channel closed once the device asks for the stream from at, and what gives up on it.
func (s *SeekConfirmation) Expect(at time.Duration) (<-chan struct{}, func()) {
	next := &seek{at: at, asked: make(chan struct{})}
	s.pending.Store(next)
	return next.asked, func() { s.pending.CompareAndSwap(next, nil) }
}

// Requested says the device asked for the stream from at, which confirms a seek to within a second: it was told whole ones.
func (s *SeekConfirmation) Requested(at time.Duration) {
	pending := s.pending.Load()
	if pending != nil && (at-pending.at).Abs() < time.Second && s.pending.CompareAndSwap(pending, nil) {
		close(pending.asked)
	}
}
