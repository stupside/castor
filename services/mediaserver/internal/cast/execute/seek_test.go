package execute

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/output/storage"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source"
)

// seekable prepares a cast of a minute-long source whose runtime is declared, on a device with caps.
func seekable(t *testing.T, caps media.Capabilities) (presentation, context.Context) {
	t.Helper()
	ffmpegPath, _ := requireFFmpegTools(t)
	return seekableFrom(t, caps, serveHeavy(t, ffmpegPath))
}

func seekableFrom(t *testing.T, caps media.Capabilities, origin fixtureOrigin) (presentation, context.Context) {
	t.Helper()
	ffmpegPath, ffprobePath := requireFFmpegTools(t)
	c := realCast(&fakeDevice{caps: caps}, ffmpegPath, ffprobePath)
	program := programFromStream(t, origin.stream())
	ctx, cancel := context.WithTimeout(t.Context(), castTimeout)
	t.Cleanup(cancel)
	s := testPreparation(ctx, c, recovery.Attempt{Try: 1, Program: program, Origin: source.Origin{Duration: time.Minute}, Fetch: sourceFetchPlan(t, program, testReadDeadline)})
	t.Cleanup(func() { _ = s.scope.Release() })
	p, err := s.present()
	if err != nil {
		t.Fatalf("preparing: %v", err)
	}
	return p, ctx
}

// firstPicture is when the first picture of a transport stream is presented, in seconds.
func firstPicture(t *testing.T, ffprobePath string, stream []byte) float64 {
	t.Helper()
	file := filepath.Join(t.TempDir(), "served.ts")
	if err := os.WriteFile(file, stream, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(ffprobePath, "-v", "error", "-select_streams", "v", "-read_intervals", "%+#1", "-show_entries", "packet=pts_time", "-of", "csv=p=0", file).Output()
	if err != nil {
		t.Fatalf("ffprobe: %v", err)
	}
	pts, err := strconv.ParseFloat(strings.Trim(strings.Split(string(out), "\n")[0], " ,"), 64)
	if err != nil {
		t.Fatalf("no picture in what was served: %q", out)
	}
	return pts
}

func fetchFrom(t *testing.T, ctx context.Context, target, npt string, n int) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if npt != "" {
		req.Header.Set("TimeSeekRange.dlna.org", npt)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body := make([]byte, n)
	if _, err := io.ReadFull(resp.Body, body); err != nil {
		t.Fatalf("reading what was served: %v", err)
	}
	return resp, body
}

func TestASeekServesTheStreamFromWhereTheDeviceAsked(t *testing.T) {
	for name, caps := range map[string]media.Capabilities{
		"the read's buffer as it is": dlnaLike(),
		"encoders over the read":     ac3Only(),
	} {
		t.Run(name, func(t *testing.T) {
			_, ffprobePath := requireFFmpegTools(t)
			p, ctx := seekable(t, caps)
			if served, ok := p.stream().(playback.Served); !ok || !served.TimeSeek() {
				t.Fatalf("a cast with a runtime is played as %+v, want a stream served from any time", p.stream())
			}
			_, head := fetchFrom(t, ctx, p.target.String(), "", 200<<10)
			resp, body := fetchFrom(t, ctx, p.target.String(), "npt=30-", 200<<10)
			answer := resp.Header.Get("TimeSeekRange.dlna.org")
			start, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimPrefix(answer, "npt="), "-60.000/60.000"), 64)
			if resp.StatusCode != http.StatusOK || err != nil || start < 29 || start > 30 {
				t.Fatalf("a seek got %s with %q, want 200 and the keyframe at about 30s over the runtime", resp.Status, answer)
			}
			if from, at := firstPicture(t, ffprobePath, head), firstPicture(t, ffprobePath, body); at-from < 29 || at-from > 31 {
				t.Errorf("the seek served pictures from %.2fs into the source, want about 30s", at-from)
			}
		})
	}
}

func TestACastWithoutADeclaredRuntimeIsServedFromItsStartOnly(t *testing.T) {
	p, ctx := prepared(t, dlnaLike())
	if served, ok := p.stream().(playback.Served); !ok || served.Length() != 0 || served.TimeSeek() {
		t.Errorf("a cast with no runtime is played as %+v, want a stream served from its start only", p.stream())
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, p.target.String(), nil)
	req.Header.Set("TimeSeekRange.dlna.org", "npt=30-")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotAcceptable {
		t.Errorf("a seek on a cast served from its start only got %s, want 406", resp.Status)
	}
}

// A read releases its timeline at EOF. Both reads can finish before the
// test observes the first release, so count them separately.
type timelineReleases struct {
	published atomic.Int32
	released  [2]atomic.Int32
}

func (r *timelineReleases) Republish(_ context.Context, program media.Program) (media.Program, func() error, error) {
	i := int(r.published.Add(1)) - 1
	if i >= len(r.released) {
		return program, nil, errors.New("unexpected third timeline")
	}

	return program, func() error {
		r.released[i].Add(1)
		return nil
	}, nil
}

// Register before the cast so the final counts include teardown.
func trackTwoTimelines(t *testing.T) *timelineReleases {
	r := &timelineReleases{}
	t.Cleanup(func() {
		if t.Skipped() {
			return
		}
		for i := range r.released {
			if got := r.released[i].Load(); got != 1 {
				t.Errorf("timeline %d released %d times, want once", i+1, got)
			}
		}
	})
	return r
}

func TestASeekReleasesWhatTheSeekBeforeItStarted(t *testing.T) {
	timelines := trackTwoTimelines(t)
	p, ctx := seekable(t, dlnaLike())
	a := p.local().rate.(*adjustable)
	a.reads.Timelines = timelines

	fetchFrom(t, ctx, p.target.String(), "npt=20-", 64<<10)
	first := a.read.current().spool.Path()
	if _, err := os.Stat(first); err != nil {
		t.Fatalf("the first seek's read: %v", err)
	}

	fetchFrom(t, ctx, p.target.String(), "npt=40-", 64<<10)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		_, err := os.Stat(first)
		if errors.Is(err, fs.ErrNotExist) && timelines.released[0].Load() == 1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("first seek after replacement: stat = %v, timeline released %d times", err, timelines.released[0].Load())
		}
	}
}

// The 33-bit clock of a transport stream starts over every 26.5 hours, wherever that falls in a program.
func TestASeekPastWhereTheSourcesClockStartsOverIsServedFromThere(t *testing.T) {
	ffmpegPath, _ := requireFFmpegTools(t)
	dir := filepath.Dir(generateFixture(t, ffmpegPath, "%d.ts", 60, []string{
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-b:v", "2500k", "-g", "15",
		"-c:a", "aac", "-ac", "2", "-shortest", "-output_ts_offset", "95423", "-f", "segment", "-segment_time", "4", "-segment_format", "mpegts",
	}))
	// Written here, since ffmpeg counts the offset into the first segment's duration.
	playlist := "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:4\n#EXT-X-PLAYLIST-TYPE:VOD\n"
	for i := range 15 {
		playlist += fmt.Sprintf("#EXTINF:4,\n%d.ts\n", i)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.m3u8"), []byte(playlist+"#EXT-X-ENDLIST\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.FileServer(http.Dir(dir)))
	t.Cleanup(server.Close)
	p, ctx := seekableFrom(t, dlnaLike(), fixtureOrigin{server: server, path: "/index.m3u8", contentType: media.HLS})
	if err := p.local().rate.(*adjustable).Seek(ctx, 40*time.Second); err != nil {
		t.Fatal(err)
	}
	began := p.local().sink.Audience().Transfer().Fetch.Began
	if began.Round(time.Second) != 36*time.Second {
		t.Errorf("a seek to 40s was served from %v, want the segment holding it, at 36s", began)
	}
	reader := p.feed.buffered.reader
	select {
	case <-reader.Done():
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if got, want := reader.Progress().Position, began+reader.current().index.Extent(); got != want {
		t.Errorf("read to %v, want %v from the keyframe actually served", got, want)
	}
}

func TestASeekRemovesTheBufferTheCastBeganOn(t *testing.T) {
	for name, caps := range map[string]media.Capabilities{"served as it is": dlnaLike(), "encoded": ac3Only()} {
		t.Run(name, func(t *testing.T) {
			p, ctx := seekable(t, caps)
			began := p.reached.reader.first.spool.Path()
			if _, err := os.Stat(began); err != nil {
				t.Fatal(err)
			}
			fetchFrom(t, ctx, p.target.String(), "npt=30-", 64<<10)
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
				if _, err := os.Stat(began); errors.Is(err, fs.ErrNotExist) {
					return
				}
				if time.Now().After(deadline) {
					t.Fatal("the first read's buffer is still on disk after a seek")
				}
			}
		})
	}
}

func TestASeekTheDeviceGaveUpOnChangesNothing(t *testing.T) {
	p, _ := seekable(t, dlnaLike())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := p.local().rate.(*adjustable).Seek(ctx, 30*time.Second); err == nil {
		t.Fatal("a seek the device gave up on was made")
	}
	if began := p.local().sink.Audience().Transfer().Fetch.Began; began != 0 {
		t.Errorf("the stream began again at %v for a seek the device gave up on", began)
	}
}

type refusingContinuation struct {
	served
	paths []string
}

func (r *refusingContinuation) Continue(_ int64, next *storage.Spool) bool {
	r.paths = append(r.paths, next.Path())
	return false
}

func TestRefusedContinuationsReleaseTheirSpoolsWhileTheStreamKeepsPlaying(t *testing.T) {
	p, ctx := prepared(t, dlnaLike())
	a := p.local().rate.(*adjustable)
	refused := &refusingContinuation{served: a.stream}
	a.stream = refused
	if _, err := a.Switch(ctx, 1_200_000); !errors.Is(err, errCutMissed) {
		t.Fatalf("switch: %v, want missed cut", err)
	}
	if len(refused.paths) == 0 {
		t.Fatal("no continuation was attempted")
	}
	for _, path := range refused.paths {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("refused spool %s remains open: %v", path, err)
		}
	}
}

type cancellingTimeline struct {
	cancel  context.CancelFunc
	failure error
}

func (c cancellingTimeline) Republish(_ context.Context, program media.Program) (media.Program, func() error, error) {
	c.cancel()
	return program, func() error { return c.failure }, nil
}

func TestCancelledSeekPreservesIndependentCleanupFailure(t *testing.T) {
	p, ctx := seekable(t, dlnaLike())
	a := p.local().rate.(*adjustable)
	playing := a.now().run
	request, cancel := context.WithCancel(ctx)
	defer cancel()
	failure := errors.New("failed to release the seek's timeline")
	a.reads.Timelines = cancellingTimeline{cancel: cancel, failure: failure}
	err := a.Seek(request, 30*time.Second)
	if !errors.Is(err, context.Canceled) || !errors.Is(err, failure) {
		t.Fatalf("seek returned %v, want cancellation and the cleanup error", err)
	}
	if a.now().run != playing {
		t.Error("cancelled seek replaced the playing stream")
	}
}
