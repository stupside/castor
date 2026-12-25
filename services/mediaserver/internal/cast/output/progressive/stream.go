package progressive

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/storage"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

const (
	// sendChunkSize is the per-connection read/write granularity.
	sendChunkSize = 32 * 1024

	// Startup timeout; generous because it catches early container failures.
	firstBytesTimeout = 10 * time.Second
)

// Stream serves a spool. Its owner runs Write, publishes Handler, and closes
// the spool only after writers and requests have stopped.
type Stream struct {
	o        output.Opening
	spool    *storage.Spool
	owned    bool
	audience streamAudience
	run      atomic.Pointer[run]

	// seek is nil where the stream is served from its start only.
	seek    output.Seeker
	runtime time.Duration
}

// run is the stream as served since it last began.
type run struct {
	spool *storage.Spool
	next  *successor
	began time.Duration
	gen   int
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
func (s *Stream) Continue(at int64, next *storage.Spool) bool {
	r := s.run.Load()
	// No client may have been written yet the byte the run begins at.
	if handed, _ := s.audience.handed(); r.next != nil || at < max(handed, r.from)+cutMargin {
		return false
	}
	carried := *r
	carried.next = &successor{at: at, spool: next}
	return s.run.CompareAndSwap(r, &carried)
}

// SeekWith lets a device ask for the stream from a position within runtime.
func (s *Stream) SeekWith(runtime time.Duration, seek output.Seeker) {
	s.runtime, s.seek = runtime, seek
}

// Began is where in the program the current run begins.
func (s *Stream) Began() time.Duration { return s.run.Load().began }

// Restart serves sp, made from began, to every request from now on.
func (s *Stream) Restart(began time.Duration, sp *storage.Spool) {
	s.serve(run{spool: sp, began: began})
}

func (s *Stream) serve(next run) {
	// The audience moves first, so a client of the run it leaves credits nothing of the next.
	next.gen = s.audience.restart()
	s.run.Store(&next)
}

// Again serves the run there is once more where it began at at: a device told that the stream is sought in time may open every connection by asking for its start.
func (s *Stream) Again(at time.Duration) bool {
	r := s.run.Load()
	if first, _ := r.spool.Retained(); len(s.o.TimeSeekHeaders) == 0 || r.began != at || r.next != nil || first != 0 {
		return false
	}
	s.serve(run{spool: r.spool, began: at, from: r.from, tables: r.tables})
	return true
}

// Replay serves the run there is from a keyframe of its buffer, for a device told of seeks in time.
func (s *Stream) Replay(began time.Duration, sp *storage.Spool, offset int64, tables []byte) bool {
	r := s.run.Load()
	if len(s.o.TimeSeekHeaders) == 0 || r.spool != sp || r.next != nil || sp.Live() {
		return false
	}
	s.serve(run{spool: sp, began: began, from: offset, tables: tables})
	return true
}

// cutMargin is how far past what any client was written a cut must lie, so no client is mid-write across it.
const cutMargin = 128 << 10

// snapshot counts the buffer the stream carries on with.
func (s *Stream) snapshot() (int64, bool) {
	r := s.run.Load()
	size, final := r.spool.Snapshot()
	if r.next != nil {
		tail, tailFinal := r.next.spool.Snapshot()
		return r.next.at + tail, tailFinal
	}
	return size, final
}

func NewStream(o output.Opening, dir string) (*Stream, error) {
	openSpool := storage.NewSpool
	if o.Live {
		openSpool = storage.NewLiveSpool
	}
	sp, err := openSpool(filepath.Join(dir, "out"+o.Format.Extension))
	if err != nil {
		return nil, fmt.Errorf("opening stream spool: %w", err)
	}
	s := ServeSpool(o, sp)
	s.owned = true
	return s, nil
}

// ServeSpool borrows sp; the caller retains ownership of its writer and storage.
func ServeSpool(o output.Opening, sp *storage.Spool) *Stream {
	s := &Stream{o: o, spool: sp, audience: streamAudience{lastDisconnect: time.Now()}}
	s.run.Store(&run{spool: sp})
	return s
}

// Write consumes producer synchronously. The caller owns and interrupts the reader.
func (s *Stream) Write(ctx context.Context, producer io.Reader) error {
	_, err := io.Copy(s.spool, producer)
	err = teardown.Failures(ctx, err)
	// A stopped write is truncated: a killed producer ends its copy as cleanly as a finished one.
	s.spool.CloseWrite(cmp.Or(err, ctx.Err()))
	return err
}

func (s *Stream) Path() string { return "stream" + s.o.Format.Extension }

func (s *Stream) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /"+s.Path(), s.handleStream)
	return mux
}

// Handed returns most bytes to any one client and when byte last moved; safe over-count.
func (s *Stream) Handed() (int64, time.Time) {
	return s.audience.handed()
}

func (s *Stream) Artifact() output.Artifact {
	return output.Artifact{
		Path:    s.spool.ProbePath(),
		Subject: "the stream output",
		Landed:  func() (int64, error) { n, _ := s.snapshot(); return n, nil },
		Grace:   firstBytesTimeout,
	}
}

func (s *Stream) Close() error {
	if s.owned {
		return s.spool.Close()
	}
	return nil
}

func (s *Stream) Wait(ctx context.Context, produced <-chan struct{}) error {
	err := output.Settle(ctx, produced, func() bool { return s.audience.settled(s.o.IdleGrace) })
	return errors.Join(err, s.Err())
}

// Err is the producer failure retained by this delivery.
func (s *Stream) Err() error {
	r := s.run.Load()
	err := r.spool.Err()
	if r.next != nil {
		err = errors.Join(err, r.next.spool.Err())
	}
	return err
}

func (s *Stream) Audience() health.Audience { return s }

func (s *Stream) Settled(made media.Progress) error {
	if err := s.Err(); err != nil {
		return err
	}
	handed, _ := s.Handed()
	return health.Shortfall(handed, made)
}

// streamAudience owns the changing observations of concurrent HTTP readers.
// Producer ownership and server configuration never change with these observations.
type streamAudience struct {
	mu             sync.Mutex
	active         int
	completed      bool
	lastDisconnect time.Time
	sent           int64
	lastFetch      time.Time
	// gen is the current run; a client of an earlier one is not credited.
	gen int
}

func (a *streamAudience) joined() func(gen int, reachedEOF bool) {
	a.mu.Lock()
	a.active++
	a.mu.Unlock()
	return func(gen int, reachedEOF bool) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.active--
		a.completed = a.completed || reachedEOF && gen == a.gen
		a.lastDisconnect = time.Now()
	}
}

func (a *streamAudience) record(gen int, sent int64, at time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if gen != a.gen {
		return
	}
	a.sent = max(a.sent, sent)
	a.lastFetch = at
}

// restart begins the next run, forgetting what clients took of the last.
func (a *streamAudience) restart() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.gen++
	a.sent, a.completed, a.lastFetch = 0, false, time.Now()
	return a.gen
}

func (a *streamAudience) handed() (int64, time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sent, a.lastFetch
}

func (a *streamAudience) settled(grace time.Duration) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.active == 0 && (a.completed || time.Since(a.lastDisconnect) > grace)
}
