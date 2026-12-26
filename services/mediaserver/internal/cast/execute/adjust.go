package execute

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/storage"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// adjustable is a delivery whose rate and position change while the device plays it: the read's buffer as it is, or encoders over it.
type adjustable struct {
	reads *sourceReads
	// attempt outlives every seek.
	attempt  *teardown.Scope
	spec     stageSpec
	dir      string
	stream   served
	audience health.Audience
	read     *programRead
	sought   chan struct{}
	seeks    *playback.SeekConfirmation

	// changing serializes changes of rate and of position; mu guards what follows.
	changing sync.Mutex
	mu       sync.Mutex
	current  making
	ceiling  media.Bitrate
	unserved unserved
}

// unserved is why the last position the device asked for could not be served, and when it was told so.
type unserved struct {
	err error
	at  time.Time
}

// making is what makes the stream since the device last sought, or since it began.
type making struct {
	// run releases it, once a seek takes its place.
	run *teardown.Scope
	// chain is nil while the read's buffer is served as it is.
	chain *stages
}

var (
	_ switchable = (*adjustable)(nil)
	_ producer   = (*adjustable)(nil)
)

// served is the output an adjustable delivery is served through: carried on after a cut, or begun again from a seek.
type served interface {
	output.Continuer
	output.Seekable
}

func newAdjustable(s *preparation, spec stageSpec, dir string, stream served, audience health.Audience, read *programRead) *adjustable {
	a := &adjustable{
		reads: s.sourceReads, attempt: s.scope, spec: spec, dir: dir, stream: stream, audience: audience, read: read,
		sought: make(chan struct{}, 1), ceiling: s.MaxBitrate, current: making{run: s.scope.Child()},
	}
	// The attempt joins the read and reports how it ended; a seek only waits for it before its buffer goes.
	first := read.first
	a.current.run.Worker(nil, func() error { <-first.done; return nil })
	a.current.run.Push(first.spool.Close)
	return a
}

func (a *adjustable) now() making {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.current
}

// become makes next what makes the stream, and returns what did.
func (a *adjustable) become(next making) making {
	a.mu.Lock()
	defer a.mu.Unlock()
	left := a.current
	a.current = next
	return left
}

// unit is what makes the delivery now: its encoders, else the read whose buffer is served.
func (a *adjustable) unit() producer {
	if chain := a.now().chain; chain != nil {
		return chain
	}
	return a.read
}

// Done is closed once what makes the delivery now has ended; a change replaces it, so a watcher asks again.
func (a *adjustable) Done() <-chan struct{} { return a.unit().Done() }

func (a *adjustable) Err() error { return a.unit().Err() }

func (a *adjustable) Evidence() []string { return a.unit().Evidence() }

func (a *adjustable) Fed() bool { return a.unit().Fed() }

func (a *adjustable) HardwareEncoder() string { return a.unit().HardwareEncoder() }

func (a *adjustable) Progress() media.Progress { return a.unit().Progress() }

func (a *adjustable) Ceiling() media.Bitrate {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ceiling
}

func (a *adjustable) Withheld() bool {
	chain := a.now().chain
	return chain != nil && chain.Withheld()
}

func (a *adjustable) handed() int64 {
	return a.audience.Transfer().Bytes
}

// Switch cuts the delivery over to the plan for ceiling at the next keyframe it is not past; a newer ask replaces a cut still waiting for the device.
func (a *adjustable) Switch(ctx context.Context, ceiling media.Bitrate) (int64, error) {
	a.changing.Lock()
	defer a.changing.Unlock()
	// A cancelled request must not withdraw a pending cut after waiting for a seek.
	if err := context.Cause(ctx); err != nil {
		return 0, err
	}
	from, err := a.changeRate(ctx, ceiling)
	if err != nil {
		return 0, err
	}
	a.mu.Lock()
	a.ceiling = ceiling
	a.mu.Unlock()
	return from, nil
}

func (a *adjustable) changeRate(ctx context.Context, ceiling media.Bitrate) (int64, error) {
	chain := a.now().chain
	if chain == nil {
		return a.startEncoding(ctx, ceiling)
	}
	cur := chain.current()
	c, err := a.plan(ctx, cur.src, cur.in.Offset, ceiling)
	if err != nil {
		return 0, err
	}
	if c.makes(cur.opts) && chain.keep(cur) {
		return 0, nil
	}
	at := func(margin int64) (int64, error) {
		if cur = chain.current(); cur.src != c.from {
			// The delivery moved to another read meanwhile, whose bytes the change was not planned on.
			return 0, errCutMissed
		}
		return cur.in.OffsetAfter(margin), nil
	}
	cut, err := a.make(ctx, c, at, func(cut splice.Cut, next *stage) (bool, error) {
		return chain.cutIn(cur, cut.Offset, next), nil
	})
	if err != nil {
		return 0, err
	}
	slog.InfoContext(ctx, "the delivery is cut to a new encoder", "at", cut.PTS.Round(time.Millisecond), "offset", cut.Offset, "ceiling", ceiling.String(), "rung", c.to.rung.Bitrate.String())
	return 0, nil
}

// startEncoding has encoders carry the stream on from the read's buffer, past what the device was written.
func (a *adjustable) startEncoding(ctx context.Context, ceiling media.Bitrate) (int64, error) {
	c, err := a.plan(ctx, a.read.current(), a.handed, ceiling)
	if err != nil {
		return 0, err
	}
	run := a.now().run
	at := func(margin int64) (int64, error) { return a.handed() + margin, nil }
	cut, err := a.make(ctx, c, at, func(cut splice.Cut, next *stage) (bool, error) {
		out, err := a.newSpool(c.opts.Format.Extension)
		if err != nil {
			return false, err
		}
		if !a.stream.Continue(cut.Offset, out) {
			// The device was written past the cut meanwhile.
			return false, out.Close()
		}
		a.become(making{run: run, chain: a.encodeInto(run, next, out, cut)})
		return true, nil
	})
	if err != nil {
		return 0, err
	}
	slog.InfoContext(ctx, "the stream carries on from an encoder", "after_byte", cut.Offset, "at", cut.PTS.Round(time.Millisecond), "ceiling", ceiling.String(), "rung", c.to.rung.Bitrate.String())
	return cut.Offset, nil
}

// encodeInto runs encoders from first into out, carrying the stream on from after, both released with run.
func (a *adjustable) encodeInto(run *teardown.Scope, first *stage, out *storage.Spool, after splice.Cut) *stages {
	chain := startStages(a.reads.ctx, run, a.read, first, a.read.at(after.PTS), after.Offset, a.handed, a.spec, a.Ceiling, func(ctx context.Context, from io.Reader) error {
		_, err := io.Copy(out, from)
		out.CloseWrite(err)
		return err
	})
	chain.scope.Push(out.Close)
	return chain
}

// file names a new file of the delivery's.
func (a *adjustable) file(kind, extension string) string {
	return filepath.Join(a.dir, kind+"-"+rand.Text()+extension)
}

// newSpool opens a buffer owned by the caller until encodeInto takes it.
func (a *adjustable) newSpool(extension string) (*storage.Spool, error) {
	sp, err := storage.NewSpool(a.file("made", extension))
	if err != nil {
		return nil, fmt.Errorf("opening the spool a stream is made in: %w", err)
	}
	return sp, nil
}
