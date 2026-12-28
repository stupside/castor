package follow

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source/timeline"
)

// feed is one source's ledger, following publication independently of reader requests.
type feed struct {
	name      string
	source    timeline.Source
	decoder   timeline.Decoder
	repackage Repackage

	group *publicationGroup

	// Serialize origin reads without blocking segment requests during a reload.
	refreshing sync.Mutex
	nextRead   time.Time
	requested  chan struct{}

	mu        sync.Mutex
	unwrapped media.SegmentEncodings
	ledger    ledger
	current   playlistResult
	// Keep the last served window addressable while the origin moves on.
	served []entry
	// repackaging is decided once, before the first render, since a playlist cannot take back a MAP it has named.
	repackaging *bool
	carriage    map[timeline.Map]bool

	inits     registry[timeline.Map]
	keys      registry[string]
	initsHeld resources[timeline.Map]
	keysHeld  resources[string]

	// life bounds what the feed reads on its own; work is the follower running under it.
	life     context.Context
	work     sync.WaitGroup
	prefetch *prefetcher
}

// playlistResult is the published response. A refusal replaces the playlist;
// only a successful reload can publish media again.
type playlistResult struct {
	body []byte
	err  error
}

// newFeed follows source under name; repackage, when set, serves fMP4 as MPEG-TS.
func newFeed(ctx context.Context, name string, reading timeline.Reading, repackage Repackage) *feed {
	f := &feed{
		name:      name,
		source:    reading.Source,
		decoder:   reading.Decoder,
		repackage: repackage,
		requested: make(chan struct{}, 1),
		carriage:  make(map[timeline.Map]bool),
		life:      ctx,
	}
	f.prefetch = &prefetcher{
		input:   name,
		life:    ctx,
		listed:  f.listed,
		read:    f.read,
		reached: -1,
		slots:   make(map[int64]*slot),
	}
	return f
}

// listed is the segment the ledger holds under sequence.
func (f *feed) listed(sequence int64) (timeline.Segment, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ledger.Entry(sequence)
}

// refresh reads and merges one window, returning its published result before another reload can replace it.
func (f *feed) refresh(ctx context.Context) (playlistResult, error) {
	f.refreshing.Lock()
	defer f.refreshing.Unlock()

	// Reuse a fresh sample instead of requesting the same window twice.
	sampled := f.group == nil && f.served != nil && f.current.err == nil && time.Now().Before(f.nextRead)
	if f.ledger.Closed() && f.served == nil {
		return f.result(), nil
	}
	if !sampled && !f.ledger.Closed() {
		if err := f.readWindow(ctx, false); err != nil {
			return f.result(), err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.current = playlistResult{body: f.ledger.Render(f.view)}
	f.served = nil
	f.pruneResources()
	return f.current, nil
}

// follow observes short-lived windows even while the reader is busy with
// earlier segments. Only playback needs this, never a one-off inspection.
func (f *feed) follow() {
	// Stay idle until the first reader request. A new request can change
	// the segment cadence, so recalculate the deadline even while waiting.
	var due <-chan time.Time
	for {
		select {
		case <-f.life.Done():
			return
		case <-f.requested:
		case <-due:
		}

		f.refreshing.Lock()
		if f.life.Err() == nil && !f.ledger.Closed() && f.current.err == nil && !time.Now().Before(f.nextRead) {
			_ = f.readWindow(f.life, true)
		}
		if f.ledger.Closed() || f.life.Err() != nil {
			f.refreshing.Unlock()
			return
		}

		// Only a reader request may retry an explicit refusal.
		due = nil
		if f.current.err == nil {
			due = time.After(time.Until(f.nextRead))
		}
		f.refreshing.Unlock()
	}
}

// readWindow is serialized by refreshing. Sample twice per segment so a
// reset cannot hide the previous window between two ordinary reader polls.
func (f *feed) readWindow(ctx context.Context, background bool) error {
	defer func() {
		last, ok := f.ledger.last()
		delay := time.Second
		if ok && last.Duration > 0 {
			delay = max(250*time.Millisecond, last.Duration/2)
		}
		f.nextRead = time.Now().Add(delay)
	}()
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	w, err := f.source.Window(ctx)
	if err == nil {
		err = f.decide(ctx, w)
	}
	if err != nil {
		if refusal(err) != 0 {
			f.mu.Lock()
			f.current = playlistResult{err: err}
			f.mu.Unlock()
		}
		return err
	}
	f.mu.Lock()
	if background && f.served == nil {
		f.served = append([]entry{}, f.ledger.entries...)
	}
	merged := f.ledger.Merge(w)
	f.mu.Unlock()
	if background {
		f.prefetch.extend()
	}
	if merged.Restarts > 0 || merged.Gaps > 0 {
		slog.WarnContext(ctx, "the origin's timeline broke; castor marked a seam and carried on",
			"input", f.name, "restarts", merged.Restarts, "gaps", merged.Gaps)
	}
	return nil
}

// startTries is how often a feed's first window is asked for: an origin's passing failure must not cost the link.
const startTries = 3

// start reads the window a feed begins from, again after a passing failure, never after the origin's final no; ctx bounds its reads ahead.
func (f *feed) start() error {
	ctx := f.life
	var err error
	for try := range startTries {
		if _, err = f.refresh(ctx); err == nil || refusal(err) != 0 || try == startTries-1 {
			break
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-time.After(time.Second << try):
		}
	}
	return err
}

// decide settles whether this feed repackages, from the first init section it meets; undecided, nothing is rendered.
func (f *feed) decide(ctx context.Context, w timeline.Window) error {
	f.mu.Lock()
	decided := f.repackaging != nil
	f.mu.Unlock()
	// A window listing nothing names no MAP yet, so it is no evidence either way.
	if decided || len(w.Segments) == 0 {
		return nil
	}
	repackaging := false
	for _, s := range w.Segments {
		if f.repackage == nil || s.Map == nil {
			continue
		}
		carries, err := f.carries(ctx, *s.Map)
		if err != nil {
			return fmt.Errorf("reading the init section that decides how castor serves %s: %w", f.name, err)
		}
		repackaging = carries
		break
	}
	f.mu.Lock()
	f.repackaging = &repackaging
	f.mu.Unlock()
	return nil
}

// carries reports an init section whose every track MPEG-TS carries, reading it once.
func (f *feed) carries(ctx context.Context, m timeline.Map) (bool, error) {
	f.mu.Lock()
	verdict, known := f.carriage[m]
	f.mu.Unlock()
	if known {
		return verdict, nil
	}
	init, err := f.initBytes(ctx, m)
	if err != nil {
		return false, err
	}
	verdict = tsCarries(init)
	f.mu.Lock()
	f.carriage[m] = verdict
	f.mu.Unlock()
	return verdict, nil
}

// view is a segment as the reader is told to fetch it: from castor, which reads the origin with the live session.
func (f *feed) view(s timeline.Segment, sequence int64) timeline.Segment {
	seen := timeline.Segment{
		URI:      fmt.Sprintf("%s/%d", f.name, sequence),
		Duration: s.Duration,
		Seam:     s.Seam,
		Place:    s.Place,
	}
	if s.Map != nil && *f.repackaging {
		seen.URI += repackagedExtension
		return seen
	}
	if s.Map != nil {
		seen.Map = &timeline.Map{URI: fmt.Sprintf("%s/init/%d", f.name, f.inits.id(*s.Map))}
	}
	// Castor decrypts what it can; any other key it relays, for the reader to apply.
	if s.Key != (timeline.Key{}) && !f.decoder.ConsumesKey(s.Key) {
		seen.Key = s.Key
		seen.Key.URI = fmt.Sprintf("%s/key/%d", f.name, f.keys.id(s.Key.URI))
	}
	return seen
}

// Inspection and playback open the same tracks sequentially. Take a
// common snapshot for each round so probing one track cannot advance
// the others to a different live edge.
type publicationGroup struct {
	// life bounds a round's reads: a request that goes away must not cost the other tracks their snapshot.
	life    context.Context
	mu      sync.Mutex
	tracks  []*feed
	pending map[*feed]bool
}

func (f *feed) requestedWindow(ctx context.Context) (playlistResult, error) {
	g := f.group
	if g == nil {
		return f.refresh(ctx)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.pending) == 0 {
		var reads sync.WaitGroup
		for _, track := range g.tracks {
			// A request for another track must not retry a refusal.
			if track != f && track.result().err != nil {
				continue
			}
			g.pending[track] = true
			reads.Go(func() {
				// refresh stores the render or refusal for each reader.
				_, _ = track.refresh(g.life)
			})
		}
		reads.Wait()
	}
	if !g.pending[f] {
		// A faster track can reload independently while its companion
		// still needs the snapshot, including after a refusal.
		return f.refresh(ctx)
	}
	delete(g.pending, f)
	return f.result(), nil
}

func (f *feed) playlist(w http.ResponseWriter, r *http.Request) {
	result, err := f.requestedWindow(r.Context())
	select {
	case f.requested <- struct{}{}:
	default:
	}

	switch {
	case result.err != nil:
		http.Error(w, result.err.Error(), refusal(result.err))
		return
	case err != nil && result.body == nil:
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	case err != nil:
		slog.DebugContext(r.Context(), "the origin could not answer a reload; answering from the last render",
			"input", f.name, "error", err)
	}
	w.Header().Set("Content-Type", media.HLS)
	w.Header().Set("Content-Length", strconv.Itoa(len(result.body)))
	_, _ = w.Write(result.body)
}

// final is an origin's no, as opposed to a moment it could not answer.
var final = []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusGone}

// refusal is the status to relay for err, 0 when the origin only failed to answer this once.
func refusal(err error) int {
	if f, ok := errors.AsType[*timeline.Failure](err); ok && slices.Contains(final, f.Status) {
		return f.Status
	}
	return 0
}

// pruneResources retains names only while their segments can be served. Readers
// of expired playlists receive a missing resource, never another segment's key.
// f.mu must be held.
func (f *feed) pruneResources() {
	inits := make(map[timeline.Map]bool)
	keys := make(map[string]bool)
	for _, e := range f.ledger.entries {
		if e.Map != nil {
			inits[*e.Map] = true
		}
		if e.Key.URI != "" {
			keys[e.Key.URI] = true
		}
	}
	f.inits.retain(inits)
	f.keys.retain(keys)
	for m := range f.carriage {
		if !inits[m] {
			delete(f.carriage, m)
		}
	}
}

// wait runs after callers and request handlers have stopped launching work.
func (f *feed) wait() {
	f.work.Wait()
	f.prefetch.work.Wait()
	f.initsHeld.reads.Wait()
	f.keysHeld.reads.Wait()
}

// result is shared by HTTP serving and the final read outcome.
func (f *feed) result() playlistResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.current
}
