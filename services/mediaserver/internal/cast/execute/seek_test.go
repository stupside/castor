package execute

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/storage"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source"
)

// seekable prepares a cast of a minute-long source whose runtime is declared, on a device with caps.
func seekable(t *testing.T, caps media.Capabilities) (presentation, context.Context) {
	t.Helper()
	ffmpegPath, ffprobePath := requireFFmpegTools(t)
	origin := serveHeavy(t, ffmpegPath)
	c := realCast(&fakeDevice{caps: caps}, ffmpegPath, ffprobePath)
	program := programFromStream(t, origin.stream())
	ctx, cancel := context.WithTimeout(t.Context(), castTimeout)
	t.Cleanup(cancel)
	s := testPreparation(ctx, c, recovery.Attempt{Try: 1, Program: program, Origin: source.Origin{Duration: time.Minute}, Fetch: sourceFetchPlan(t, program, testReadDeadline)})
	t.Cleanup(func() { _ = s.scope.Release() })
	p, err := s.preparePresentation()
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

// A Samsung is told in the response that the stream is sought in time, and may open every connection with a seek to 0.
func TestASamsungOpeningTheStreamAtItsStartWaitsForNoOtherRead(t *testing.T) {
	const features = "DLNA.ORG_OP=10"
	caps := dlnaLike()
	for i := range caps.Formats {
		caps.Formats[i].TimeSeekHeaders = map[string]string{"contentFeatures.dlna.org": features}
	}
	p, ctx := seekable(t, caps)
	a := p.local().rate.(*adjustable)
	_, head := fetchFrom(t, ctx, p.target.String(), "", 64<<10)
	for range 3 {
		resp, body := fetchFrom(t, ctx, p.target.String(), "npt=0-", 64<<10)
		if resp.StatusCode != http.StatusOK || !bytes.Equal(body, head) || resp.Header.Get("contentFeatures.dlna.org") != features {
			t.Fatalf("a seek to the start got %s with %v, want the stream as it began", resp.Status, resp.Header)
		}
	}
	if a.made != 0 {
		t.Errorf("%d reads of the source were made for it, want none", a.made)
	}
	select {
	case <-p.local().sought:
	default:
		t.Error("nothing heard that the device went back to the start")
	}
	d := &fakeDevice{caps: caps}
	if err := (*readyPresentation)(&p).play(ctx, d); err != nil || d.handed.Asked == nil {
		t.Fatalf("the device was handed %+v, %v; want it heard when it asks for a position", d.handed, err)
	}
	for len(d.handed.Asked) > 0 {
		<-d.handed.Asked
	}
	// What the read holds is served from there, as a stream that begins at a keyframe.
	_, ffprobePath := requireFFmpegTools(t)
	resp, body := fetchFrom(t, ctx, p.target.String(), "npt=30.2-", 200<<10)
	if a.made != 0 || len(d.handed.Asked) != 1 {
		t.Errorf("a seek to what the read holds made %d reads and was heard %d times, want none and one", a.made, len(d.handed.Asked))
	}
	if answer := resp.Header.Get("TimeSeekRange.dlna.org"); answer != "npt=30.000-60.000/60.000" {
		t.Errorf("a seek to 0:30.2 is answered %q, want the keyframe at 0:30", answer)
	}
	if at := firstPicture(t, ffprobePath, body) - firstPicture(t, ffprobePath, head); at < 29.9 || at > 30.1 {
		t.Errorf("the first picture served is %.2fs into the source, want the one at 30s", at)
	}
	if handed, _ := a.audience.Handed(); handed < 9<<20 {
		t.Errorf("the device is counted %d bytes, want those of the read's buffer up to where it got", handed)
	}
	// A read under way that holds little past a position is begun again there.
	a.reader.err = errors.New("under way")
	resp, body = fetchFrom(t, ctx, p.target.String(), "npt=45-", 64<<10)
	if a.made != 1 {
		t.Errorf("a seek to 0:45, 15s short of what the read holds, made %d reads, want one", a.made)
	}
	// Held just after the seek, it asks on resuming for the instant it was held at.
	held := fmt.Sprintf("npt=%.3f-", a.stream.(output.Output).Audience().Began().Seconds()+0.022)
	again, same := fetchFrom(t, ctx, p.target.String(), held, 64<<10)
	if a.made != 1 || !bytes.Equal(same, body) || again.Header.Get("TimeSeekRange.dlna.org") != resp.Header.Get("TimeSeekRange.dlna.org") {
		t.Errorf("asked for %s it made %d reads and answered %q, want the stream it was served", held, a.made, again.Header.Get("TimeSeekRange.dlna.org"))
	}
	if fetchFrom(t, ctx, p.target.String(), "npt=20-", 64<<10); a.made != 2 {
		t.Errorf("a seek to before what the read holds made %d reads in all, want another", a.made)
	}
}

func TestADeviceNotToldOfSeeksInTimeIsNotAskedToSeek(t *testing.T) {
	p, ctx := seekable(t, dlnaLike())
	d := &fakeDevice{caps: dlnaLike()}
	if err := (*readyPresentation)(&p).play(ctx, d); err != nil || d.handed.Asked != nil {
		t.Errorf("the device was handed %+v, %v; want castor to move the cast", d.handed, err)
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
	a.s.Timelines = timelines

	fetchFrom(t, ctx, p.target.String(), "npt=20-", 64<<10)
	first := filepath.Join(a.dir, "seek-1"+encoding.SpoolFormat.Extension)
	if _, err := os.Stat(first); err != nil {
		t.Fatalf("the first seek's read: %v", err)
	}

	fetchFrom(t, ctx, p.target.String(), "npt=40-", 64<<10)
	if a.reader.continuedBy.Load().next != a.reader.tail() {
		t.Fatal("the reader retained the previous seek")
	}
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

func TestASeekTheDeviceGaveUpOnChangesNothing(t *testing.T) {
	p, _ := seekable(t, dlnaLike())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := p.local().rate.(*adjustable).Seek(ctx, 30*time.Second); err == nil {
		t.Fatal("a seek the device gave up on was made")
	}
	if began := p.local().sink.Audience().Began(); began != 0 {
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
	request, cancel := context.WithCancel(ctx)
	defer cancel()
	failure := errors.New("failed to release the seek's timeline")
	a.s.Timelines = cancellingTimeline{cancel: cancel, failure: failure}
	err := a.Seek(request, 30*time.Second)
	if !errors.Is(err, context.Canceled) || !errors.Is(err, failure) {
		t.Fatalf("seek returned %v, want cancellation and the cleanup error", err)
	}
	if a.run != nil {
		t.Error("cancelled seek replaced the playing stream")
	}
}
