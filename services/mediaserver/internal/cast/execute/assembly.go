package execute

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"path/filepath"
	"sync"

	"golang.org/x/sync/semaphore"

	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/storage"
	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// assembly is what makes the stream now: the read's buffer as it is, or encoders over it. The rate and the seeks of a cast each change it.
type assembly struct {
	reads    *sourceReads
	spec     stageSpec
	dir      string
	audience health.Audience
	read     *programRead

	// changing is held across a change of rate or of position, so one never plans on what the other is leaving.
	changing *semaphore.Weighted

	// mu guards what follows.
	mu      sync.Mutex
	current making
	ceiling media.Bitrate
	// callOff cancels the last change of rate asked, nil before the first.
	callOff context.CancelCauseFunc
	// seeking counts the seeks asked and not over, during which no change of rate begins.
	seeking int
}

// making is what makes the stream since the device last sought, or since it began.
type making struct {
	// run releases it, once a seek takes its place.
	run *teardown.Scope
	// chain is nil while the read's buffer is served as it is.
	chain *stages
}

var _ producer = (*assembly)(nil)

func newAssembly(s *preparation, spec stageSpec, dir string, audience health.Audience, read *programRead) *assembly {
	a := &assembly{
		reads: s.sourceReads, spec: spec, dir: dir, audience: audience, read: read,
		changing: semaphore.NewWeighted(1), ceiling: s.MaxBitrate, current: making{run: s.scope.Child()},
	}
	// The attempt joins the read and reports how it ended; a seek only waits for it before its buffer goes.
	first := read.first
	a.current.run.Worker(nil, func() error { <-first.done; return nil })
	a.current.run.Push(first.spool.Close)
	return a
}

func (a *assembly) now() making {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.current
}

// become makes next what makes the stream, and returns what did.
func (a *assembly) become(next making) making {
	a.mu.Lock()
	defer a.mu.Unlock()
	left := a.current
	a.current = next
	return left
}

// beginChange keeps what cancels a change of rate, refusing one asked during a seek.
func (a *assembly) beginChange(callOff context.CancelCauseFunc) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.seeking > 0 {
		return errSought
	}
	a.callOff = callOff
	return nil
}

// beginSeek calls off the change of rate in flight, which cuts a stream the seek replaces and can wait on the source for long.
func (a *assembly) beginSeek() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.seeking++
	if a.callOff != nil {
		a.callOff(errSought)
	}
}

func (a *assembly) endSeek() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.seeking--
}

// unit is what makes the delivery now: its encoders, else the read whose buffer is served.
func (a *assembly) unit() producer {
	if chain := a.now().chain; chain != nil {
		return chain
	}
	return a.read
}

// Done is closed once what makes the delivery now has ended; a change replaces it, so a watcher asks again.
func (a *assembly) Done() <-chan struct{} { return a.unit().Done() }

func (a *assembly) Err() error { return a.unit().Err() }

func (a *assembly) Evidence() []string { return a.unit().Evidence() }

func (a *assembly) Fed() bool { return a.unit().Fed() }

func (a *assembly) HardwareEncoder() string { return a.unit().HardwareEncoder() }

func (a *assembly) Progress() media.Progress { return a.unit().Progress() }

func (a *assembly) Ceiling() media.Bitrate {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ceiling
}

func (a *assembly) limit(ceiling media.Bitrate) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ceiling = ceiling
}

// Withheld says the delivery is holding itself back for the device.
func (a *assembly) Withheld() bool {
	chain := a.now().chain
	return chain != nil && chain.Withheld()
}

func (a *assembly) handed() int64 {
	return a.audience.Transfer().Bytes
}

// encodeInto runs encoders from first into out, carrying the stream on from after, both released with run.
func (a *assembly) encodeInto(run *teardown.Scope, first *stage, out *storage.Spool, after splice.Cut) *stages {
	chain := startStages(a.reads.ctx, run, a.read, first, a.read.at(after.PTS), after.Offset, a.handed, func(ctx context.Context, from io.Reader) error {
		_, err := io.Copy(out, from)
		out.CloseWrite(err)
		return err
	})
	chain.scope.Push(out.Close)
	return chain
}

// file names a new file of the delivery's.
func (a *assembly) file(kind, extension string) string {
	return filepath.Join(a.dir, kind+"-"+rand.Text()+extension)
}

// newSpool opens a buffer owned by the caller until encodeInto takes it.
func (a *assembly) newSpool(extension string) (*storage.Spool, error) {
	sp, err := storage.NewSpool(a.file("made", extension))
	if err != nil {
		return nil, fmt.Errorf("opening the spool a stream is made in: %w", err)
	}
	return sp, nil
}
