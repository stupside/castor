package progressive

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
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
	o     output.Opening
	spool *storage.Spool
	owned bool
	runs
	// seeks is nil where the stream is served from its start only.
	seeks *timeSeeks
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
	s := &Stream{o: o, spool: sp}
	s.audience.lastDisconnect = time.Now()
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

func (s *Stream) Audience() health.Audience { return &s.runs }

func (s *Stream) Settled(made media.Progress) error {
	if err := s.Err(); err != nil {
		return err
	}
	return health.Shortfall(s.Transfer().Bytes, made)
}
