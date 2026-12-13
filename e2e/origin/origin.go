// Package origin stands up a test stream from a case's spec and records who fetched it.
// What varies (codecs, colour, packaging, how it is served) is a strategy the composition root lists in a Catalog.
package origin

import (
	"cmp"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stupside/castor/e2e/timecode"
)

// Request is one fetch the origin answered.
type Request struct {
	Path      string
	UserAgent string
	Referer   string
	Status    int
	Completed time.Time
}

type Origin struct {
	URL    string
	Stream Stream
	// LiveSince is the source clock's zero, including the initial window.
	// It is unset for files.
	LiveSince time.Time

	mu         sync.Mutex
	requests   []Request
	published  Published
	firstMedia time.Time
}

// Requests returns every fetch so far, in arrival order.
func (o *Origin) Requests() []Request {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.requests)
}

// Start encodes s with ffmpeg and serves it through behaviours, outermost first, until the test ends.
func Start(t *testing.T, ffmpeg string, s Stream, behaviours []Behaviour) *Origin {
	t.Helper()
	initial := initialWindow(behaviours)
	if initial > 0 {
		if s.Seconds > timecode.Limit {
			t.Fatalf("live fixture exceeds the timecode range of %d seconds", timecode.Limit)
		}
		s.Filters = append(slices.Clip(s.Filters), timecode.Filter(0))
	}

	dir := t.TempDir()
	out := s.Packager.Package(dir, s.layout())
	for name, body := range out.Files {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
			t.Fatalf("packaging the origin: %v", err)
		}
	}
	if log, err := exec.CommandContext(t.Context(), ffmpeg, slices.Concat(s.encodeArgs(), out.Args)...).CombinedOutput(); err != nil {
		t.Fatalf("encoding the origin: %v\n%s", err, log)
	}
	for _, step := range out.Then {
		if log, err := exec.CommandContext(t.Context(), ffmpeg, step...).CombinedOutput(); err != nil {
			t.Fatalf("packaging the origin: %v\n%s", err, log)
		}
	}

	types := maps.Clone(out.Types)
	types[out.SegmentExt] = cmp.Or(s.Segments.ServedAs, types[out.SegmentExt])
	files := http.FileServer(http.Dir(dir))
	entryPath, _, _ := strings.Cut(s.Entry.Path, "?")
	var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Entry.Path != "" && r.URL.Path == "/"+entryPath {
			renamed := r.Clone(r.Context())
			renamed.URL.Path = "/" + out.Entry
			w.Header().Set("Content-Type", s.Entry.ServedAs)
			files.ServeHTTP(w, renamed)
			return
		}
		w.Header().Set("Content-Type", cmp.Or(types[path.Ext(r.URL.Path)], "application/octet-stream"))
		files.ServeHTTP(w, r)
	})
	closing := make(chan struct{})
	published := Published{SegmentExt: out.SegmentExt, InitPrefix: out.InitPrefix, Since: time.Now(), Closing: closing}
	for _, b := range slices.Backward(behaviours) {
		handler = b.Wrap(handler, published)
	}

	o := &Origin{Stream: s, published: published}
	if initial > 0 {
		o.LiveSince = published.Since.Add(-initial)
	}
	server := httptest.NewServer(o.record(handler))
	t.Cleanup(func() { close(closing); server.Close() })
	o.URL = server.URL + "/" + cmp.Or(s.Entry.Path, out.Entry)
	return o
}

// LiveEdgeAt caps a late handoff at the first successful media fetch.
// A relay may have read the entire stream before handing it to the device.
func (o *Origin) LiveEdgeAt(handoff time.Time) time.Duration {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.firstMedia.IsZero() && o.firstMedia.Before(handoff) {
		handoff = o.firstMedia
	}
	return handoff.Sub(o.LiveSince)
}

// record reserves the trace entry on arrival, then fills completion separately.
func (o *Origin) record(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.mu.Lock()
		arrived := time.Now()
		index := len(o.requests)
		o.requests = append(o.requests, Request{Path: r.URL.Path, UserAgent: r.UserAgent(), Referer: r.Referer()})
		o.mu.Unlock()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			o.mu.Lock()
			if !o.LiveSince.IsZero() && r.Method == http.MethodGet && rec.status/100 == 2 && o.published.IsSegment(r) {
				if o.firstMedia.IsZero() || arrived.Before(o.firstMedia) {
					o.firstMedia = arrived
				}
			}
			o.requests[index].Status = rec.status
			o.requests[index].Completed = time.Now()
			o.mu.Unlock()
		}()
		next.ServeHTTP(rec, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// Unwrap lets a behaviour that streams slowly flush each chunk through an http.ResponseController.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
