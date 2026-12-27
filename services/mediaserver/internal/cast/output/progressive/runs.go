package progressive

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/storage"
)

// runs is which making of the stream is served now and what the device took of it, which move together.
type runs struct {
	run      atomic.Pointer[run]
	audience streamAudience
}

// run is the stream as served since it last began.
type run struct {
	spool *storage.Spool
	next  *successor
	fetch health.Fetch
	// from is the byte of spool the run begins at, which a reader needs tables before.
	from   int64
	tables []byte
}

// successor is the buffer the stream carries on with from byte at.
type successor struct {
	at    int64
	spool *storage.Spool
}

// errRestarted ends a client of a run that a seek replaced.
var errRestarted = errors.New("the stream began again from another position")

// Continue serves next after byte at, false where a client was written too close to at.
func (s *runs) Continue(at int64, next *storage.Spool) bool {
	r := s.run.Load()
	// A replay can start past the last byte sent.
	if r.next != nil || at < max(s.Transfer().Bytes, r.from)+cutMargin {
		return false
	}
	carried := *r
	carried.next = &successor{at: at, spool: next}
	return s.run.CompareAndSwap(r, &carried)
}

// Began is where in the program the current run begins.
func (s *runs) Began() time.Duration { return s.run.Load().fetch.Began }

// Restart serves sp, made from began, to every request from now on.
func (s *runs) Restart(began time.Duration, sp *storage.Spool) {
	s.serve(run{spool: sp, fetch: s.run.Load().fetch.Restart(began)})
}

// serve moves the audience and the run together, so a client of the run left credits nothing of the next.
func (s *runs) serve(next run) {
	s.audience.mu.Lock()
	defer s.audience.mu.Unlock()
	s.audience.transfer = health.Transfer{Fetch: next.fetch, Last: time.Now()}
	s.audience.completed = false
	s.run.Store(&next)
}

// Reopen serves the current run once more, to a device that asked for where it begins.
func (s *runs) Reopen(at time.Duration) bool {
	r := s.run.Load()
	if r.fetch.Began != at || r.next != nil || r.spool.Live() {
		return false
	}
	next := *r
	next.fetch = r.fetch.Replay(at)
	s.serve(next)
	return true
}

// Replay starts a new fetch at a buffered keyframe, prefixed with its MPEG-TS tables.
func (s *runs) Replay(began time.Duration, sp *storage.Spool, offset int64, tables []byte) bool {
	r := s.run.Load()
	if r.spool != sp || r.next != nil || sp.Live() {
		return false
	}
	next := *r
	next.fetch, next.from, next.tables = r.fetch.Replay(began), offset, tables
	s.serve(next)
	return true
}

// cutMargin is how far past what any client was written a cut must lie, so no client is mid-write across it.
const cutMargin = 128 << 10

// snapshot counts the buffer the stream carries on with.
func (s *runs) snapshot() (int64, bool) {
	r := s.run.Load()
	size, final := r.spool.Snapshot()
	if r.next != nil {
		tail, tailFinal := r.next.spool.Snapshot()
		return r.next.at + tail, tailFinal
	}
	return size, final
}

// Err is the producer failure retained by this delivery.
func (s *runs) Err() error {
	r := s.run.Load()
	err := r.spool.Err()
	if r.next != nil {
		err = errors.Join(err, r.next.spool.Err())
	}
	return err
}

// streamAudience owns the changing observations of concurrent HTTP readers.
// Producer ownership and server configuration never change with these observations.
type streamAudience struct {
	mu             sync.Mutex
	active         int
	completed      bool
	lastDisconnect time.Time
	transfer       health.Transfer
}

func (s *runs) Transfer() health.Transfer {
	s.audience.mu.Lock()
	defer s.audience.mu.Unlock()
	return s.audience.transfer
}

func (a *streamAudience) joined() func(health.Fetch, bool) {
	a.mu.Lock()
	a.active++
	a.mu.Unlock()
	return func(fetch health.Fetch, reachedEOF bool) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.active--
		a.completed = a.completed || reachedEOF && fetch == a.transfer.Fetch
		a.lastDisconnect = time.Now()
	}
}

func (a *streamAudience) record(fetch health.Fetch, sent int64, at time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if fetch == a.transfer.Fetch {
		a.transfer.Bytes = max(a.transfer.Bytes, sent)
		a.transfer.Last = at
	}
}

func (a *streamAudience) settled(grace time.Duration) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.active == 0 && (a.completed || time.Since(a.lastDisconnect) > grace)
}
