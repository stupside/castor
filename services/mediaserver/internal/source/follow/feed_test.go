package follow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/source/timeline"
)

// listed is a window of one-second segments named after their origin sequence, as an origin numbering from first publishes them.
func listed(prefix string, first, last int64) timeline.Window {
	var w timeline.Window
	for n := first; n <= last; n++ {
		w.Segments = append(w.Segments, timeline.Segment{
			URI:      fmt.Sprintf("https://origin.example/%s%03d.ts", prefix, n),
			Duration: time.Second,
			Place:    timeline.Place{Start: n, End: n + 1},
		})
	}
	return w
}

// scripted answers each window request with the next reply in turn, repeating the last.
type scripted struct {
	replies []reply
	asked   int
}

type reply struct {
	window timeline.Window
	err    error
}

// testFeed uses an undecorated timeline, as the synthetic origins in relay tests do.
func testFeed(ctx context.Context, name string, origin timeline.Source, repackage Repackage) *feed {
	return newFeed(ctx, name, timeline.Reading{Source: origin, Decoder: timeline.IdentityDecoder{}}, repackage)
}

func (*scripted) Read(context.Context, string, timeline.Range) (io.ReadCloser, error) {
	return nil, errors.New("scripted origins serve no media")
}

func (s *scripted) Window(context.Context) (timeline.Window, error) {
	r := s.replies[min(s.asked, len(s.replies)-1)]
	s.asked++
	return r.window, r.err
}

func serving(t *testing.T, s timeline.Source, repackage Repackage) *server {
	t.Helper()
	server, err := serve(testFeed(t.Context(), "primary", s, repackage))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return server
}

func fetch(t *testing.T, u string) (int, string) {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestAReloadTheOriginCouldNotAnswerIsAnsweredFromTheLastRender(t *testing.T) {
	server := serving(t, &scripted{replies: []reply{
		{window: listed("a", 0, 3)},
		{err: &timeline.Failure{Status: http.StatusServiceUnavailable, Err: errors.New("busy")}},
	}}, nil)
	_, first := fetch(t, server.URL("primary").String())
	status, second := fetch(t, server.URL("primary").String())
	if status != http.StatusOK || second != first {
		t.Errorf("a 503 on reload answered %d %q, want the last render", status, second)
	}
}

func TestAnOriginsFinalNoIsRelayed(t *testing.T) {
	server := serving(t, &scripted{replies: []reply{
		{window: listed("a", 0, 3)},
		{err: &timeline.Failure{Status: http.StatusForbidden, Err: errors.New("expired")}},
	}}, nil)
	fetch(t, server.URL("primary").String())
	if status, _ := fetch(t, server.URL("primary").String()); status != http.StatusForbidden {
		t.Errorf("a 403 on reload answered %d, want the origin's 403", status)
	}
}

func TestAFirstReadTheOriginCouldNotAnswerIsABadGateway(t *testing.T) {
	server := serving(t, &scripted{replies: []reply{{err: errors.New("connection reset")}}}, nil)
	if status, _ := fetch(t, server.URL("primary").String()); status != http.StatusBadGateway {
		t.Errorf("answered %d with nothing to fall back on, want 502", status)
	}
}

func TestAClosedTimelineIsNeverFetchedAgain(t *testing.T) {
	w := listed("a", 0, 3)
	w.Closed = true
	origin := &scripted{replies: []reply{{window: w}}}
	server := serving(t, origin, nil)
	fetch(t, server.URL("primary").String())
	_, body := fetch(t, server.URL("primary").String())
	if origin.asked != 1 || !strings.HasSuffix(body, "#EXT-X-ENDLIST\n") {
		t.Errorf("fetched the origin %d times after it closed (body %q)", origin.asked, body)
	}
}

// A timeline castor must read before any cast starts is read again after a passing failure, never after a final no.
func TestAFeedStartsThroughAPassingFailureButNotARefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		busy := &timeline.Failure{Status: http.StatusServiceUnavailable, Err: errors.New("busy")}
		passing := &scripted{
			replies: []reply{{err: busy}, {err: errors.New("connection reset")}, {window: listed("a", 0, 3)}},
		}
		if err := testFeed(t.Context(), "primary", passing, nil).start(); err != nil {
			t.Errorf("start = %v after a 503 and a reset, want the window the origin answered next", err)
		}

		gone := &scripted{
			replies: []reply{
				{err: &timeline.Failure{Status: http.StatusGone, Err: errors.New("expired")}},
				{window: listed("a", 0, 3)},
			},
		}
		if err := testFeed(t.Context(), "primary", gone, nil).start(); err == nil || gone.asked != 1 {
			t.Errorf("start = %v after %d reads, want the origin's 410 at once", err, gone.asked)
		}
	})
}

// A reset removes the final pre-reset segment from the origin before a
// reader busy decoding its previous playlist has asked for another one.
type resettingOrigin struct {
	scripted
	began time.Time
}

func (o *resettingOrigin) Window(context.Context) (timeline.Window, error) {
	switch elapsed := time.Since(o.began); {
	case elapsed < time.Second:
		return listed("old", 0, 5), nil
	case elapsed < 2*time.Second:
		return listed("old", 1, 6), nil
	default:
		w := listed("new", 0, 0)
		w.Closed = true
		return w, nil
	}
}

func TestFollowKeepsTheLastSegmentBeforeAnEncoderReset(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		f := testFeed(ctx, "live", &resettingOrigin{began: time.Now()}, nil)
		if err := f.start(); err != nil {
			t.Fatal(err)
		}

		f.requested <- struct{}{}
		f.work.Go(f.follow)
		time.Sleep(2500 * time.Millisecond)
		if _, err := f.refresh(ctx); err != nil {
			t.Fatal(err)
		}
		cancel()
		f.wait()

		last, ok := f.ledger.Entry(6)
		if !ok || !strings.HasSuffix(last.URI, "old006.ts") || !f.ledger.Closed() || f.ledger.next != 8 {
			t.Fatalf("last segment %q, next %d, closed %t", last.URI, f.ledger.next, f.ledger.Closed())
		}
	})
}

func TestFollowDoesNotRetryARefusalWithoutAReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		refused := &timeline.Failure{Status: http.StatusForbidden, Err: errors.New("expired")}
		source := &scripted{replies: []reply{
			{window: listed("a", 0, 3)},
			{err: refused},
			{window: listed("a", 1, 4)},
		}}
		f := testFeed(ctx, "live", source, nil)
		if err := f.start(); err != nil {
			t.Fatal(err)
		}
		f.requested <- struct{}{}
		f.work.Go(f.follow)
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if source.asked != 2 || !errors.Is(f.result().err, refused) {
			t.Fatalf("reads %d, refusal %v", source.asked, f.result().err)
		}
		if result, err := f.refresh(ctx); err != nil || result.err != nil {
			t.Fatalf("reader failed to recover: %v, %v", err, result.err)
		}
		cancel()
		f.wait()
	})
}

func TestFollowJoinsPendingReloadOnShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		o := &closingWindow{closingOrigin{
			started: make(chan struct{}), cancelled: make(chan struct{}), release: make(chan struct{}),
		}}
		f := testFeed(ctx, "live", o, nil)
		f.requested <- struct{}{}
		f.work.Go(f.follow)
		<-o.started
		cancel()
		<-o.cancelled
		done := make(chan struct{})
		go func() {
			f.wait()
			close(done)
		}()
		synctest.Wait()
		select {
		case <-done:
			t.Error("shutdown returned before origin cleanup")
		default:
		}
		close(o.release)
		<-done
	})
}

func TestSamplingPreservesOnlyTheLastServedWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		source := &stored{
			window: listed("a", 0, 0),
			resources: map[string][]byte{
				"https://origin.example/a000.ts": []byte("first"),
				"https://origin.example/a001.ts": []byte("second"),
			},
		}
		f := testFeed(ctx, "live", source, nil)
		if err := f.start(); err != nil {
			t.Fatal(err)
		}
		source.window = listed("a", 1, 1)
		source.window.Closed = true
		f.requested <- struct{}{}
		f.work.Go(f.follow)
		f.wait()

		getFirst := func() *httptest.ResponseRecorder {
			r := httptest.NewRequest(http.MethodGet, "/live/0", nil)
			r.SetPathValue("sequence", "0")
			w := httptest.NewRecorder()
			f.segment(w, r)
			return w
		}
		if w := getFirst(); w.Code != http.StatusOK || w.Body.String() != "first" {
			t.Fatalf("previously served segment: %d %q", w.Code, w.Body)
		}
		if result, err := f.refresh(ctx); err != nil || !strings.Contains(string(result.body), "live/1") {
			t.Fatalf("new window: %q, %v", result.body, err)
		}
		if w := getFirst(); w.Code != http.StatusNotFound {
			t.Errorf("expired segment: %d", w.Code)
		}
		cancel()
		f.wait()
	})
}

func TestReaderShortensTheSamplingInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		first := listed("a", 0, 0)
		first.Segments[0].Duration = 10 * time.Second
		source := &scripted{replies: []reply{
			{window: first},
			{window: listed("a", 1, 1)},
			{window: listed("a", 2, 2)},
		}}
		f := testFeed(ctx, "live", source, nil)
		request := func() {
			f.playlist(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		}
		request()
		f.work.Go(f.follow)
		time.Sleep(100 * time.Millisecond)
		request()
		time.Sleep(600 * time.Millisecond)
		cancel()
		f.wait()
		if source.asked != 3 {
			t.Fatalf("got %d reads, want a sample before the short segment disappears", source.asked)
		}
	})
}

type movingWindow struct {
	scripted
	last atomic.Int64
}

func (w *movingWindow) Window(ctx context.Context) (timeline.Window, error) {
	return listed("track", 0, w.last.Load()), ctx.Err()
}

func TestLiveTracksOpenOnTheSamePublication(t *testing.T) {
	video, audio := new(movingWindow), new(movingWindow)
	video.last.Store(3)
	audio.last.Store(3)
	v := testFeed(t.Context(), "video", video, nil)
	a := testFeed(t.Context(), "audio", audio, nil)
	for _, f := range []*feed{v, a} {
		if err := f.start(); err != nil {
			t.Fatal(err)
		}
	}
	s, err := serve(v, a)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Publication advanced during preparation, then again between FFmpeg
	// opening its first and second inputs.
	video.last.Store(4)
	audio.last.Store(4)
	_, picture := fetch(t, s.URL("video").String())
	audio.last.Store(5)
	_, sound := fetch(t, s.URL("audio").String())
	if strings.Count(picture, "#EXTINF") != 5 || strings.Count(sound, "#EXTINF") != 5 {
		t.Errorf("opening windows differ: video %q audio %q", picture, sound)
	}
	// The production reader opens the same endpoints after inspection.
	video.last.Store(5)
	_, picture = fetch(t, s.URL("video").String())
	audio.last.Store(6)
	_, sound = fetch(t, s.URL("audio").String())
	if strings.Count(picture, "#EXTINF") != 6 || strings.Count(sound, "#EXTINF") != 6 {
		t.Errorf("production windows differ: video %q audio %q", picture, sound)
	}
}

func TestACancelledOpeningKeepsTheOtherTracksSnapshot(t *testing.T) {
	video, audio := new(movingWindow), new(movingWindow)
	video.last.Store(3)
	audio.last.Store(3)
	v := testFeed(t.Context(), "video", video, nil)
	a := testFeed(t.Context(), "audio", audio, nil)
	for _, f := range []*feed{v, a} {
		if err := f.start(); err != nil {
			t.Fatal(err)
		}
	}
	s, err := serve(v, a)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	video.last.Store(4)
	audio.last.Store(4)
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	_, _ = v.requestedWindow(gone)
	_, sound := fetch(t, s.URL("audio").String())
	if strings.Count(sound, "#EXTINF") != 5 {
		t.Errorf("the sound opened on a stale window after the video's reader left: %q", sound)
	}
}

func TestLiveOpeningPreservesEachTracksRefusal(t *testing.T) {
	w := listed("track", 0, 3)
	video := testFeed(t.Context(), "video", &stored{window: w}, nil)
	audio := testFeed(t.Context(), "audio", &scripted{replies: []reply{
		{window: w},
		{err: &timeline.Failure{Status: http.StatusForbidden, Err: errors.New("expired")}},
		{window: w},
	}}, nil)
	for _, f := range []*feed{video, audio} {
		if err := f.start(); err != nil {
			t.Fatal(err)
		}
	}
	s, err := serve(video, audio)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if status, _ := fetch(t, s.URL("video").String()); status != http.StatusOK {
		t.Fatalf("unaffected track: %d", status)
	}
	if status, _ := fetch(t, s.URL("audio").String()); status != http.StatusForbidden {
		t.Fatalf("opening refusal lost: %d", status)
	}
	if status, _ := fetch(t, s.URL("video").String()); status != http.StatusOK || audio.result().err == nil {
		t.Fatalf("video reload cleared audio refusal: video %d, audio %v", status, audio.result().err)
	}
	if status, _ := fetch(t, s.URL("audio").String()); status != http.StatusOK {
		t.Fatalf("recovered track: %d", status)
	}
}
