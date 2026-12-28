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
	s := testPreparation(ctx, c, recovery.Attempt{
		Try:     1,
		Program: program,
		Origin:  source.Origin{Duration: time.Minute},
		Fetch:   sourceFetchPlan(t, program, testReadDeadline),
	})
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
	out, err := exec.Command(
		ffprobePath, "-v", "error", "-select_streams", "v", "-read_intervals", "%+#1",
		"-show_entries", "packet=pts_time", "-of", "csv=p=0", file,
	).Output()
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
			start, err := strconv.ParseFloat(
				strings.TrimSuffix(strings.TrimPrefix(answer, "npt="), "-60.000/60.000"), 64,
			)
			if resp.StatusCode != http.StatusOK || err != nil || start < 29 || start > 30 {
				t.Fatalf(
					"a seek got %s with %q, want 200 and the keyframe at about 30s over the runtime", resp.Status,
					answer,
				)
			}
			if from, at := firstPicture(t, ffprobePath, head), firstPicture(t, ffprobePath, body); at-from < 29 ||
				at-from > 31 {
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
	a := p.local().seeks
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
			t.Fatalf(
				"first seek after replacement: stat = %v, timeline released %d times", err,
				timelines.released[0].Load(),
			)
		}
	}
}

// The 33-bit clock of a transport stream starts over every 26.5 hours, wherever that falls in a program.
func TestASeekPastWhereTheSourcesClockStartsOverIsServedFromThere(t *testing.T) {
	ffmpegPath, _ := requireFFmpegTools(t)
	dir := filepath.Dir(generateFixture(t, ffmpegPath, "%d.ts", 60, []string{
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-b:v", "2500k", "-g", "15",
		"-c:a", "aac", "-ac", "2", "-shortest", "-output_ts_offset", "95423", "-f", "segment", "-segment_time", "4",
		"-segment_format", "mpegts",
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
	if err := p.local().seeks.Seek(ctx, 40*time.Second); err != nil {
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
			// The read's own, and what encoders made of it, the same file where it is served as it is.
			began := []string{p.reached.reader.first.spool.Path(), p.local().sink.Artifact().Path}
			for _, path := range began {
				if _, err := os.Stat(path); err != nil {
					t.Fatal(err)
				}
			}
			fetchFrom(t, ctx, p.target.String(), "npt=30-", 64<<10)
			deadline := time.Now().Add(5 * time.Second)
			for _, path := range began {
				for {
					if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("%s is still on disk after a seek", filepath.Base(path))
					}
					time.Sleep(50 * time.Millisecond)
				}
			}
		})
	}
}

func TestASeekTheDeviceGaveUpOnChangesNothing(t *testing.T) {
	p, _ := seekable(t, dlnaLike())
	a := p.local().seeks
	// Another change holds the delivery for longer than the device waits.
	if err := a.changing.Acquire(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	gaveUp := make(chan error, 1)
	go func() { gaveUp <- a.Seek(ctx, 30*time.Second) }()
	select {
	case err := <-gaveUp:
		if err == nil {
			t.Error("a seek the device gave up on was made")
		}
	case <-time.After(5 * time.Second):
		t.Error("a seek the device gave up on still waits its turn")
	}
	a.changing.Release(1)
	if began := p.local().sink.Audience().Transfer().Fetch.Began; began != 0 {
		t.Errorf("the stream began again at %v for a seek the device gave up on", began)
	}
}

type refusingContinuation struct{ paths []string }

func (r *refusingContinuation) Continue(_ int64, next *storage.Spool) bool {
	r.paths = append(r.paths, next.Path())
	return false
}

func TestRefusedContinuationsReleaseTheirSpoolsWhileTheStreamKeepsPlaying(t *testing.T) {
	p, ctx := prepared(t, dlnaLike())
	a := p.local().rate.(*rateChanger)
	refused := &refusingContinuation{}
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
	a := p.local().seeks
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

func TestSamsungReusesReadForOpeningAndBufferedSeeks(t *testing.T) {
	for name, caps := range map[string]media.Capabilities{"relay": dlnaLike(), "transcode": ac3Only()} {
		t.Run(name, func(t *testing.T) {
			_, probe := requireFFmpegTools(t)
			caps.Formats[0].TimeSeek = &media.TimeSeek{
				Headers: map[string]string{"contentFeatures.dlna.org": "DLNA.ORG_OP=10"},
			}
			p, ctx := seekable(t, caps)
			a := p.local().seeks
			original := a.read.current()
			d := &fakeDevice{caps: caps}
			if err := p.hand(ctx, d); err != nil || d.handed.Seeks == nil {
				t.Fatalf("no native seek support: %v", err)
			}
			resp, head := fetchFrom(t, ctx, p.target.String(), "npt=0-", 200<<10)
			if resp.Header.Get("contentFeatures.dlna.org") != "DLNA.ORG_OP=10" || a.read.current() != original {
				t.Fatal("opening at zero replaced the read or omitted the features")
			}
			select {
			case <-original.done:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			start := firstPicture(t, probe, head)
			for _, at := range []time.Duration{30 * time.Second, 10 * time.Second, 50 * time.Second} {
				confirmed, forget := d.handed.Seeks.Expect(at)
				resp, body := fetchFrom(t, ctx, p.target.String(), fmt.Sprintf("npt=%.3f-", at.Seconds()), 200<<10)
				select {
				case <-confirmed:
				default:
					t.Fatal("seek was not confirmed")
				}
				forget()
				if resp.StatusCode != http.StatusOK || a.read.current() != original {
					t.Fatalf("seek to %v restarted the read or failed: %s", at, resp.Status)
				}
				if got := firstPicture(t, probe, body) - start; got < at.Seconds()-1 || got > at.Seconds()+0.1 {
					t.Fatalf("seek to %s started at %.3f", at, got)
				}
			}
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			if err := a.Seek(cancelled, 0); !errors.Is(err, context.Canceled) {
				t.Fatalf("cancelled seek: %v", err)
			}
		})
	}
}

// A TV refused its seek stops, which must not pass for the end of the program.
func TestADeviceThatEndsOnARefusedSeekHasNotPlayedTheProgramOut(t *testing.T) {
	for name, playsOn := range map[string]bool{"it stops there": false, "it goes on with the stream it had": true} {
		t.Run(name, func(t *testing.T) {
			ffmpegPath, _ := requireFFmpegTools(t)
			origin := serveHeavy(t, ffmpegPath)
			p, ctx := seekableFrom(t, dlnaLike(), origin)
			dev := &startedDevice{caps: dlnaLike()}
			dev.start = func(context.Context) error { return nil }
			dev.wait = func(ctx context.Context) error {
				origin.server.CloseClientConnections()
				origin.server.Close()
				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, p.target.String(), nil)
				req.Header.Set("TimeSeekRange.dlna.org", "npt=30-")
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Error(err)
					return nil
				}
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusServiceUnavailable {
					t.Errorf("a seek into a source that is gone got %s, want 503", resp.Status)
				}
				if playsOn {
					fetchFrom(t, ctx, p.target.String(), "", 200<<10)
				}
				return nil
			}
			// The read is over, so only the seek needs the source.
			select {
			case <-p.local().seeks.read.current().done:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			_, err := newPlayer(ctx, Cast{Device: dev}, recovery.Attempt{}, p).play()
			if (err == nil) != playsOn {
				t.Errorf("the attempt ended with %v, want a failure: %t", err, !playsOn)
			}
		})
	}
}

// heldTimelines opens no timeline until it is called off.
type heldTimelines struct{ entered chan struct{} }

func (h heldTimelines) Republish(ctx context.Context, _ media.Program) (media.Program, func() error, error) {
	close(h.entered)
	<-ctx.Done()
	return media.Program{}, nil, ctx.Err()
}

// heldResolver reads no rung until it is called off.
type heldResolver struct{ entered chan struct{} }

func (h heldResolver) Resolve(
	ctx context.Context,
	_ *source.Stream,
	_ source.Rendition,
	_ media.Bitrate,
) (source.Resolution, error) {
	close(h.entered)
	<-ctx.Done()
	return source.Resolution{}, ctx.Err()
}

// A change of rate waits on the source for as long as that takes, for a cut in a stream the seek replaces.
func TestASeekCallsOffTheChangeOfRateInFlight(t *testing.T) {
	ffmpegPath, _ := requireFFmpegTools(t)
	for name, hold := range map[string]func(ladder *ladderOrigin, a *assembly) <-chan struct{}{
		"resolving the rung": func(_ *ladderOrigin, a *assembly) <-chan struct{} {
			held := heldResolver{make(chan struct{})}
			a.spec.ladder.resolver = held
			return held.entered
		},
		"opening its timeline": func(_ *ladderOrigin, a *assembly) <-chan struct{} {
			held := heldTimelines{make(chan struct{})}
			a.reads.Timelines = held
			return held.entered
		},
		"waiting for its keyframe": func(ladder *ladderOrigin, _ *assembly) <-chan struct{} { return ladder.held },
	} {
		t.Run(name, func(t *testing.T) {
			ladder := serveLadder(t, ffmpegPath)
			ladder.holdLightRead()
			ctx, cancel := context.WithTimeout(t.Context(), castTimeout)
			defer cancel()
			caps := dlnaLike()
			caps.Formats[0].TimeSeek = &media.TimeSeek{}
			_, p := ladder.onHeavyRung(ctx, t, caps)
			a := p.local().rate.(*rateChanger)
			first := a.read.current()
			for first.progress().Position < 10*time.Second+2*bufferedReserve {
				if ctx.Err() != nil {
					t.Fatal("the read never buffered the position sought")
				}
				time.Sleep(20 * time.Millisecond)
			}
			waiting := hold(ladder, a.assembly)
			changed := make(chan error, 1)
			go func() { _, err := a.Switch(ctx, 1_200_000); changed <- err }()
			select {
			case <-waiting:
			case err := <-changed:
				t.Fatalf("the change did not wait on the source: %v", err)
			}

			patience, giveUp := context.WithTimeout(ctx, 5*time.Second)
			defer giveUp()
			if err := p.local().seeks.Seek(patience, 10*time.Second); err != nil {
				t.Fatalf("a seek to a buffered position waited on the source a change of rate asks: %v", err)
			}
			if err := <-changed; !errors.Is(err, errSought) {
				t.Errorf("the change ended with %v, want it called off by the seek", err)
			}
			if a.read.current() != first {
				t.Error("the change called off moved the read")
			}
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
				left, err := filepath.Glob(filepath.Join(a.dir, "rung-*"))
				if err != nil {
					t.Fatal(err)
				}
				if len(left) == 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("the read of the rung was not released: %q", left)
				}
			}
		})
	}
}

// A change asked while a seek waits its turn would go before it, or cut the new stream at a rate measured over the old.
func TestAChangeOfRateAskedDuringASeekIsRefused(t *testing.T) {
	caps := dlnaLike()
	caps.Formats[0].TimeSeek = &media.TimeSeek{}
	p, ctx := seekable(t, caps)
	a := p.local().seeks
	asked, forget := a.asked.Expect(30 * time.Second)
	defer forget()
	if err := a.changing.Acquire(ctx, 1); err != nil {
		t.Fatal(err)
	}
	patience, giveUp := context.WithTimeout(ctx, 5*time.Second)
	defer giveUp()
	served := make(chan error, 1)
	go func() { served <- a.Seek(ctx, 30*time.Second) }()
	<-asked
	if _, err := p.local().rate.Switch(patience, 1_200_000); !errors.Is(err, errSought) {
		t.Errorf("a change asked while a seek waits = %v, want it refused at once", err)
	}
	a.changing.Release(1)
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	if _, err := p.local().rate.Switch(ctx, 1_200_000); err != nil {
		t.Errorf("no change can be made once the seek is over: %v", err)
	}
}

// Reading the source again takes longer than a seek waits for the device to ask.
func TestASeekIsConfirmedBeforeItsStreamIsReady(t *testing.T) {
	caps := dlnaLike()
	caps.Formats[0].TimeSeek = &media.TimeSeek{}
	p, ctx := seekable(t, caps)
	a := p.local().seeks
	asked, forget := a.asked.Expect(30 * time.Second)
	defer forget()
	if err := a.changing.Acquire(ctx, 1); err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- a.Seek(ctx, 30*time.Second) }()
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		t.Error("the seek waited for the stream to be made")
	}
	a.changing.Release(1)
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}
