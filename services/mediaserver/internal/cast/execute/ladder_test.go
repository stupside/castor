package execute

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/fetch"
	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/inspection"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source"
)

// ladderSeconds is longer than the burst a read gets ahead of a device by, so it is not complete when a cast moves.
const ladderSeconds = 100

// ladderOrigin serves a program as two HLS rungs whose keyframes fall together: a heavy 720p one and a light 360p one.
type ladderOrigin struct {
	server   *httptest.Server
	hi, lo   source.Rendition
	programs map[string]media.Program
	// held is closed once holdLightRead kept the lighter rung's read waiting.
	held chan struct{}
}

func serveLadder(t *testing.T, ffmpegPath string) *ladderOrigin {
	t.Helper()
	return serveLadderWithGOPs(t, ffmpegPath, 50, 50)
}

// serveLadderWithGOPs is serveLadder with a keyframe every so many pictures of each rung.
func serveLadderWithGOPs(t *testing.T, ffmpegPath string, hiGOP, loGOP int) *ladderOrigin {
	t.Helper()
	dir := t.TempDir()
	for _, rung := range []struct {
		name, size, rate string
		gop              int
	}{{"hi", "1280x720", "2400k", hiGOP}, {"lo", "640x360", "600k", loGOP}} {
		if err := os.Mkdir(filepath.Join(dir, rung.name), 0o700); err != nil {
			t.Fatal(err)
		}
		args := []string{
			"-hide_banner", "-loglevel", "error", "-y",
			"-f", "lavfi", "-i", "testsrc2=size=" + rung.size + ":rate=25,format=yuv420p",
			"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
			"-t", strconv.Itoa(ladderSeconds), "-c:v", "libx264", "-preset", "veryfast", "-profile:v", "main", "-b:v",
			rung.rate, "-maxrate", rung.rate, "-bufsize", rung.rate,
			"-g", strconv.Itoa(rung.gop), "-keyint_min", strconv.Itoa(rung.gop), "-sc_threshold", "0",
			"-c:a", "aac", "-ac", "2", "-b:a", "128k",
			"-f", "hls", "-hls_time", "4", "-hls_playlist_type", "vod", "-hls_segment_type", "mpegts",
			"-hls_segment_filename", filepath.Join(dir, rung.name, "seg%d.ts"),
			filepath.Join(dir, rung.name, "index.m3u8"),
		}
		if out, err := exec.CommandContext(t.Context(), ffmpegPath, args...).CombinedOutput(); err != nil {
			t.Fatalf("generating the %s rung: %v\n%s", rung.name, err, out)
		}
	}
	server := httptest.NewServer(http.FileServer(http.Dir(dir)))
	t.Cleanup(server.Close)
	l := &ladderOrigin{server: server, programs: map[string]media.Program{}}
	rung := func(name string, bitrate media.Bitrate, height int) source.Rendition {
		u, _ := url.Parse(server.URL + "/" + name + "/index.m3u8")
		r := source.Rendition{URL: u, Bitrate: bitrate, Height: height}
		l.programs[u.String()] = programFromStream(t, &source.Stream{URL: u, ContentType: media.HLS})
		return r
	}
	l.hi, l.lo = rung("hi", 2_600_000, 720), rung("lo", 800_000, 360)
	return l
}

// intercept has answer see each request first, and serve it where it returns true; it is set before anything is read.
func (l *ladderOrigin) intercept(answer func(w http.ResponseWriter, r *http.Request) bool) {
	files := l.server.Config.Handler
	l.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !answer(w, r) {
			files.ServeHTTP(w, r)
		}
	})
}

// loses has the origin refuse the segments of a rung from its nth on, until its mth.
func (l *ladderOrigin) loses(rung string, n, m int) {
	l.intercept(func(w http.ResponseWriter, r *http.Request) bool {
		var segment int
		if _, err := fmt.Sscanf(r.URL.Path, "/"+rung+"/seg%d.ts", &segment); err != nil || segment < n || segment >= m {
			return false
		}
		http.NotFound(w, r)
		return true
	})
}

// holdLightRead has the origin answer the lighter rung's segments to a probe only, and keep the read opened next waiting.
func (l *ladderOrigin) holdLightRead() {
	l.held = make(chan struct{})
	held := sync.OnceFunc(func() { close(l.held) })
	var opened atomic.Int32
	l.intercept(func(_ http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/lo/index.m3u8" {
			opened.Add(1)
		}
		if !strings.HasPrefix(r.URL.Path, "/lo/seg") || opened.Load() < 2 {
			return false
		}
		held()
		<-r.Context().Done()
		return true
	})
}

// onHeavyRung prepares a cast of the ladder's heavy rung on caps, within an attempt stopped with parent.
func (l *ladderOrigin) onHeavyRung(
	parent context.Context,
	t *testing.T,
	caps media.Capabilities,
) (*lifetime, presentation) {
	t.Helper()
	ffmpegPath, ffprobePath := requireFFmpegTools(t)
	c := realCast(&fakeDevice{caps: caps}, ffmpegPath, ffprobePath)
	c.Resolver = l
	program := l.programs[l.hi.URL.String()]
	attempt := newLifetime(parent)
	t.Cleanup(func() { _ = attempt.scope.Release() })
	p, err := newPreparation(attempt, c, recovery.Attempt{
		Try: 1, Program: program, Fetch: ladderPlan(program),
		Stream: &source.Stream{URL: l.hi.URL, ContentType: media.HLS},
		Origin: source.Origin{
			Duration:   ladderSeconds * time.Second,
			Renditions: []source.Rendition{l.hi, l.lo},
		}, Rendition: l.hi,
	}).present()
	if err != nil {
		t.Fatalf("preparing: %v", err)
	}
	if p.local() == nil || p.local().rate == nil {
		t.Fatalf("the delivery cannot change: %+v", p.local())
	}
	return attempt, p
}

// plan reads every input of a rung with a burst of a minute, then at playback pace.
func ladderPlan(program media.Program) fetch.Plan {
	return uniformFetchPlan(program, fetch.Policy{
		Deadline:       testReadDeadline,
		SegmentRetries: 3,
		Pace:           fetch.Pace{Realtime: 1, Burst: time.Minute, Catchup: 2},
	})
}

func (l *ladderOrigin) Resolve(
	_ context.Context,
	_ *source.Stream,
	chosen source.Rendition,
	_ media.Bitrate,
) (source.Resolution, error) {
	program, ok := l.programs[chosen.URL.String()]
	if !ok {
		return source.Resolution{}, fmt.Errorf("no such rung: %s", chosen.URL)
	}
	return source.Resolution{Program: program.Clone(), Rendition: chosen}, nil
}

// frames is the width of each picture of a stream by second since its first, and the biggest jump its timestamps make.
func frames(t *testing.T, ffprobePath, file string) (widths map[int]map[int]int, jump float64) {
	t.Helper()
	out, err := exec.Command(
		ffprobePath, "-v", "error", "-select_streams", "v", "-show_entries", "frame=pts_time,width", "-of", "csv=p=0",
		file,
	).Output()
	if err != nil {
		t.Fatalf("ffprobe: %v", err)
	}
	reader := csv.NewReader(strings.NewReader(string(out)))
	reader.FieldsPerRecord = -1
	rows, err := reader.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	widths = map[int]map[int]int{}
	last, origin := -1.0, -1.0
	for _, row := range rows {
		if len(row) < 2 {
			continue
		}
		width, _ := strconv.Atoi(row[0])
		pts, _ := strconv.ParseFloat(row[1], 64)
		if width == 0 {
			width, _ = strconv.Atoi(row[1])
			pts, _ = strconv.ParseFloat(row[0], 64)
		}
		if origin < 0 {
			origin = pts
		}
		second := int(pts - origin)
		if widths[second] == nil {
			widths[second] = map[int]int{}
		}
		widths[second][width]++
		if last >= 0 && pts-last > jump {
			jump = pts - last
		}
		last = pts
	}
	return widths, jump
}

// moved switches a cast of the heavy rung to ceiling once its device took head bytes, and returns it after bytes later.
func moved(
	t *testing.T,
	caps media.Capabilities,
	head, after int,
	ceiling media.Bitrate,
) (served []byte, ladder *ladderOrigin, p presentation) {
	t.Helper()
	ffmpegPath, _ := requireFFmpegTools(t)
	ladder = serveLadder(t, ffmpegPath)
	ctx, cancel := context.WithTimeout(t.Context(), castTimeout)
	t.Cleanup(cancel)
	_, p = ladder.onHeavyRung(ctx, t, caps)
	return switchedMidway(ctx, t, p, head, after, ceiling), ladder, p
}

// switchedMidway switches p to ceiling once its device has taken head bytes, and is all it was served, with after bytes more.
func switchedMidway(ctx context.Context, t *testing.T, p presentation, head, after int, ceiling media.Bitrate) []byte {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, p.target.String(), nil)
	resp, err := reader.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	first := make([]byte, head)
	if _, err := io.ReadFull(resp.Body, first); err != nil {
		t.Fatalf("reading the head of the stream: %v", err)
	}
	from, err := p.local().rate.Switch(ctx, ceiling)
	if err != nil {
		t.Fatalf("switching to %s: %v", ceiling, err)
	}
	// Some seconds of what follows the cut; the rest of the program is no part of what is checked.
	rest := make([]byte, max(int(from), head)+after-head)
	n, err := io.ReadFull(resp.Body, rest)
	if err != nil {
		t.Fatalf("reading what follows the switch: %v (%d bytes)", err, n)
	}
	served := append(first, rest[:n]...)
	return served[:len(served)/packet*packet]
}

// packet is the size of a transport stream packet.
const packet = 188

func checkMovedStream(t *testing.T, served []byte, wantLate int) {
	t.Helper()
	ffmpegPath, ffprobePath := requireFFmpegTools(t)
	file := filepath.Join(t.TempDir(), "served.ts")
	if err := os.WriteFile(file, served, 0o600); err != nil {
		t.Fatal(err)
	}
	widths, jump := frames(t, ffprobePath, file)
	if jump > 0.5 {
		t.Errorf("the timestamps jump %.2fs somewhere: the cut did not join one timeline", jump)
	}
	last := len(widths) - 1
	if early := widths[1]; early[1280] == 0 {
		t.Errorf("the pictures at the start are %v, want the heavy rung's 1280", early)
	}
	if late := widths[last-1]; late[wantLate] == 0 || len(late) != 1 {
		t.Errorf("the pictures near the end are %v, want only %d wide", late, wantLate)
	}
	if last < 20 {
		t.Errorf("the stream holds %d seconds of pictures, want some after the cut", last)
	}
	// What was served is cut short, so the last seconds are not asked to decode.
	out, err := exec.Command(
		ffmpegPath, "-v", "error", "-i", file, "-t", strconv.Itoa(last-3), "-f", "null", "-",
	).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "" {
		t.Errorf("decoding what was served: %v\n%s", err, out)
	}
}

// A buffer served as it is carries on from the lighter rung of the source when its device cannot take the heavy one, with no encode at all.
func TestAStreamServedAsItIsMovesToALighterRungOfItsSource(t *testing.T) {
	served, _, p := moved(t, dlnaLike(), 400<<10, 3<<20, 1_200_000)
	checkMovedStream(t, served, 640)
	if p.reached.reader.current() == p.reached.reader.first {
		t.Error("the read was not carried on by the lighter rung")
	}
}

// A rung the stream cannot carry on from has the one it reads encoded lighter, and is not read again.
func TestACastThatCannotMoveToALighterRungIsMadeLighterFromTheOneItReads(t *testing.T) {
	ffmpegPath, _ := requireFFmpegTools(t)
	for name, tt := range map[string]struct {
		loGOP int
		// lost is the first segment of the lighter rung the origin refuses.
		lost       int
		readsAgain bool
	}{
		"its keyframes fall elsewhere": {loGOP: 37, lost: math.MaxInt},
		"its origin lost most of it":   {loGOP: 50, lost: 1, readsAgain: true},
	} {
		t.Run(name, func(t *testing.T) {
			ladder := serveLadderWithGOPs(t, ffmpegPath, 50, tt.loGOP)
			ladder.loses("lo", tt.lost, math.MaxInt)
			var asked atomic.Int32
			ladder.intercept(func(_ http.ResponseWriter, r *http.Request) bool {
				if strings.HasPrefix(r.URL.Path, "/lo/") {
					asked.Add(1)
				}
				return false
			})
			ctx, cancel := context.WithTimeout(t.Context(), castTimeout)
			defer cancel()
			attempt, p := ladder.onHeavyRung(ctx, t, dlnaLike())
			// An encoder at this rate makes the heavy rung's picture 960 wide.
			checkMovedStream(t, switchedMidway(ctx, t, p, 400<<10, 3<<20, 1_200_000), 960)
			if p.reached.reader.current() != p.reached.reader.first {
				t.Error("the read was carried on by a rung that does not match it")
			}

			first := asked.Load()
			if first == 0 {
				t.Fatal("the lighter rung was never tried")
			}
			if _, err := p.local().rate.Switch(ctx, 1_000_000); err != nil {
				t.Fatalf("switching lighter still: %v", err)
			}
			if again := asked.Load() != first; again != tt.readsAgain {
				t.Errorf("the lighter rung was read again by the next change: %t, want %t", again, tt.readsAgain)
			}
			if err := attempt.end(nil); err != nil {
				t.Errorf("a cast that played to its end is failed by a rung it never played: %v", err)
			}
		})
	}
}

// A buffer that has only just begun says nothing against its rung, which a later change still moves to.
func TestARungThatCouldNotBeMeasuredIsTriedAgain(t *testing.T) {
	ffmpegPath, _ := requireFFmpegTools(t)
	for name, unmeasured := range map[string]func(f *inspection.Facts){
		"its sound has yet to come": func(f *inspection.Facts) {
			f.Probe.AudioChannels, f.Probe.AudioSampleRate = 0, 0
		},
		"its buffer was not probed": func(f *inspection.Facts) { *f = inspection.Facts{} },
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), castTimeout)
			defer cancel()
			_, p := serveLadder(t, ffmpegPath).onHeavyRung(ctx, t, dlnaLike())
			a := p.local().rate.(*rateChanger)
			first, measure, early := a.read.current(), a.spec.measure, true
			a.spec.measure = func(src *pull) inspection.Facts {
				f := measure(src)
				if src != first && early {
					early = false
					unmeasured(&f)
				}
				return f
			}
			if _, err := a.Switch(ctx, 1_200_000); err != nil {
				t.Fatalf("the cast was not made lighter: %v", err)
			}
			if early || a.read.current() != first {
				t.Fatal("the cast moved to a rung nothing was known of")
			}
			if _, err := a.Switch(ctx, 1_000_000); err != nil {
				t.Fatal(err)
			}
			if a.read.current() == first {
				t.Error("a rung that could not be measured once is never moved to")
			}
		})
	}
}

// A seek ends the attempt too, and the next one starts only where nothing failed to be released.
func TestASeekIsNotFailedByWhatAReadLostBeforeIt(t *testing.T) {
	ffmpegPath, _ := requireFFmpegTools(t)
	for name, tt := range map[string]struct {
		rung string
		// from and to are the segments of rung its origin refuses.
		from, to int
		// lost returns once the cast found them missing.
		lost func(ctx context.Context, t *testing.T, p presentation)
	}{
		"a rung tried and left": {"lo", 1, math.MaxInt, func(ctx context.Context, t *testing.T, p presentation) {
			if _, err := p.local().rate.Switch(ctx, 1_200_000); err != nil {
				t.Fatal(err)
			}
		}},
		"a segment the read missed": {"hi", 5, 6, func(ctx context.Context, t *testing.T, p presentation) {
			for read := p.reached.reader.current(); !read.proc.LostMedia(); time.Sleep(20 * time.Millisecond) {
				if ctx.Err() != nil {
					t.Fatal("the read never missed the segment")
				}
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			ladder := serveLadder(t, ffmpegPath)
			ladder.loses(tt.rung, tt.from, tt.to)
			ctx, cancel := context.WithTimeout(t.Context(), castTimeout)
			defer cancel()
			ctx, move := context.WithCancelCause(ctx)
			attempt, p := ladder.onHeavyRung(ctx, t, dlnaLike())
			tt.lost(ctx, t, p)
			sought := errors.New("the viewer moved the cast")
			move(sought)
			interrupted, ok := errors.AsType[*recovery.Interrupted](attempt.end(ctx.Err()))
			if !ok || interrupted.Cause != sought || interrupted.Failure != nil {
				t.Errorf("the attempt a seek ended = %v, want it interrupted with nothing failed", interrupted)
			}
		})
	}
}

// A seamed program has no one clock another rung's read could join, so a lighter ceiling is made from the rung it reads.
func TestASeamedProgramIsNeverCarriedOnFromAnotherRung(t *testing.T) {
	ffmpegPath, ffprobePath := requireFFmpegTools(t)
	ladder := serveLadder(t, ffmpegPath)
	for _, program := range ladder.programs {
		for i := range program.Inputs {
			program.Inputs[i].Fetch.Spliced = true
		}
	}
	c := realCast(&fakeDevice{caps: dlnaLike()}, ffmpegPath, ffprobePath)
	c.Resolver = ladder
	program := ladder.programs[ladder.hi.URL.String()]
	ctx, cancel := context.WithTimeout(t.Context(), castTimeout)
	defer cancel()
	s := testPreparation(ctx, c, recovery.Attempt{
		Try: 1, Program: program, Fetch: ladderPlan(program),
		Stream: &source.Stream{
			URL:         ladder.hi.URL,
			ContentType: media.HLS,
		}, Origin: source.Origin{Renditions: []source.Rendition{ladder.hi, ladder.lo}}, Rendition: ladder.hi,
	})
	t.Cleanup(func() { _ = s.scope.Release() })
	p, err := s.present()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.local().rate.Switch(ctx, 1_200_000); err != nil {
		t.Fatalf("switching to a lighter ceiling: %v", err)
	}
	if p.reached.reader.current() != p.reached.reader.first {
		t.Error("the seamed read was carried on by another rung")
	}
}

// The same, from a read well into the program, which the lighter rung is started a little before.
func TestAStreamFarIntoTheProgramMovesToALighterRungToo(t *testing.T) {
	served, _, _ := moved(t, dlnaLike(), 9<<20, 3<<20, 1_200_000)
	checkMovedStream(t, served, 640)
}

// A delivery made by encoders moves to the lighter rung too, and its sound is made as it was.
func TestADeliveryFromAnEncoderMovesToALighterRungOfItsSource(t *testing.T) {
	served, _, _ := moved(t, ac3Only(), 400<<10, 9<<20, 1_200_000)
	checkMovedStream(t, served, 640)
}

// The cast that read the lighter rung is asked for more once its device can take it, and goes back to the heavy one.
func TestACastOnALighterRungGoesBackToTheHeavyOne(t *testing.T) {
	timelines := trackTwoTimelines(t)
	ffmpegPath, ffprobePath := requireFFmpegTools(t)
	ladder := serveLadder(t, ffmpegPath)
	c := realCast(&fakeDevice{caps: dlnaLike()}, ffmpegPath, ffprobePath)
	c.Resolver = ladder
	program := ladder.programs[ladder.hi.URL.String()]
	ctx, cancel := context.WithTimeout(t.Context(), castTimeout)
	defer cancel()
	s := testPreparation(ctx, c, recovery.Attempt{
		Try: 1, Program: program, Fetch: ladderPlan(program),
		Stream: &source.Stream{
			URL:         ladder.hi.URL,
			ContentType: media.HLS,
		}, Origin: source.Origin{Renditions: []source.Rendition{ladder.hi, ladder.lo}}, Rendition: ladder.hi,
	})
	t.Cleanup(func() { _ = s.scope.Release() })
	p, err := s.present()
	if err != nil {
		t.Fatal(err)
	}
	s.Timelines = timelines
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, p.target.String(), nil)
	resp, err := reader.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var served []byte
	take := func(n int) {
		chunk := make([]byte, n)
		got, err := io.ReadFull(resp.Body, chunk)
		if err != nil {
			t.Fatalf("reading the stream: %v", err)
		}
		served = append(served, chunk[:got]...)
	}
	take(600 << 10)
	if _, err := p.local().rate.Switch(ctx, 1_200_000); err != nil {
		t.Fatalf("switch to the lighter rung: %v", err)
	}
	light := p.reached.reader.current().spool.Path()
	// Time for the first cut to reach the device before the next.
	take(3 << 20)
	if _, err := p.local().rate.Switch(ctx, 0); err != nil {
		t.Fatalf("switch back to the heavy rung: %v", err)
	}
	take(9 << 20)
	deadline := time.Now().Add(5 * time.Second)
	for ; timelines.released[0].Load() != 1; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the lighter rung did not release its timeline exactly once after switching back")
		}
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(light); errors.Is(err, fs.ErrNotExist) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the buffer of the rung left behind is still on disk while the cast plays")
		}
	}
	served = served[:len(served)/packet*packet]
	file := filepath.Join(t.TempDir(), "served.ts")
	if err := os.WriteFile(file, served, 0o600); err != nil {
		t.Fatal(err)
	}
	widths, jump := frames(t, ffprobePath, file)
	if jump > 0.5 {
		t.Errorf("the timestamps jump %.2fs somewhere across two moves", jump)
	}
	last := len(widths) - 1
	if mid := widths[last/2]; mid[640] == 0 && mid[1280] == 0 {
		t.Errorf("the pictures in the middle are %v", mid)
	}
	if end := widths[last-1]; end[1280] == 0 || len(end) != 1 {
		t.Errorf("the pictures near the end are %v, want the heavy rung's again", end)
	}
	seen := map[int]bool{}
	for _, byWidth := range widths {
		for width := range byWidth {
			seen[width] = true
		}
	}
	if !seen[640] || !seen[1280] {
		t.Errorf("the pictures were of widths %v, want both rungs' to have been served", seen)
	}
	out, err := exec.Command(
		ffmpegPath, "-v", "error", "-i", file, "-t", strconv.Itoa(last-3), "-f", "null", "-",
	).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "" {
		t.Errorf("decoding what was served: %v\n%s", err, out)
	}
}

// failingResolver can read no rung of the source again.
type failingResolver struct{}

func (failingResolver) Resolve(
	context.Context,
	*source.Stream,
	source.Rendition,
	media.Bitrate,
) (source.Resolution, error) {
	return source.Resolution{}, errors.New("origin unreachable now")
}

// movingToALighterRung is a cast whose move to the lighter rung waits for the device to reach the cut.
func movingToALighterRung(t *testing.T) (context.Context, *rateChanger, *stages) {
	t.Helper()
	ffmpegPath, _ := requireFFmpegTools(t)
	ctx, cancel := context.WithTimeout(t.Context(), castTimeout)
	t.Cleanup(cancel)
	_, p := serveLadder(t, ffmpegPath).onHeavyRung(ctx, t, ac3Only())
	a := p.local().rate.(*rateChanger)
	chain := a.now().chain
	time.Sleep(3 * time.Second)
	if _, err := a.Switch(ctx, 1_200_000); err != nil {
		t.Fatalf("switching to the lighter rung: %v", err)
	}
	if waiting := chain.waiting(); waiting == nil || waiting.src == chain.current().src {
		t.Fatal("no move to another rung is waiting for the device")
	}
	return ctx, a, chain
}

func (f *stages) waiting() *stage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.next
}

// The read a move leaves has stopped, so whatever is asked while the move waits is made from the rung it goes to.
func TestWhatIsAskedWhileAMoveWaitsIsMadeFromTheRungItGoesTo(t *testing.T) {
	ctx, a, chain := movingToALighterRung(t)
	waiting := chain.waiting()
	// The heavy rung cannot be read again.
	a.spec.ladder.resolver = failingResolver{}
	for _, ceiling := range []media.Bitrate{0, 300_000} {
		if _, err := a.Switch(ctx, ceiling); err != nil {
			t.Fatalf("asking for %s: %v", ceiling, err)
		}
		now := chain.waiting()
		if now == nil || now.src != waiting.src {
			t.Fatalf("asked for %s, the delivery ends on the read the move stopped", ceiling)
		}
		select {
		case <-now.src.done:
			if now.src.err != nil || now.src.spool.Err() != nil {
				t.Errorf("asked for %s, the rung the move goes to was stopped", ceiling)
			}
		default:
		}
	}
}

func TestAMoveThatIsReplacedBeforeItIsMadeFreesTheRungItRead(t *testing.T) {
	ctx, a, chain := movingToALighterRung(t)
	replaced := chain.waiting().src
	if _, err := a.Switch(ctx, 0); err != nil {
		t.Fatalf("switching back to the heavy rung: %v", err)
	}
	select {
	case <-replaced.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the rung nothing plays is still being read")
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(replaced.spool.Path()); errors.Is(err, fs.ErrNotExist) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the buffer of the rung nothing plays is still on disk")
		}
	}
}

// Seeking into the rung a move waits to take up leaves nothing to play the one before.
func TestASeekWhileAMoveWaitsFreesTheRungItLeaves(t *testing.T) {
	ctx, a, chain := movingToALighterRung(t)
	freed := make(chan struct{})
	left := chain.current().src
	left.own = a.now().run.Child()
	left.own.Push(func() error { close(freed); return nil })
	to := a.read.current()
	pts, ok := to.index.First()
	if !ok {
		t.Fatal("the rung the move goes to has nothing buffered")
	}
	cut, ok := to.index.Buffered(pts+4*time.Second, 0)
	if !ok {
		t.Fatal("the rung the move goes to has no keyframe to start from")
	}
	seeks := &seeker{assembly: a.assembly, stream: a.stream.(output.Seekable)}
	if err := seeks.restart(ctx, a.now().run, to, cut); err != nil {
		t.Fatalf("seeking: %v", err)
	}
	select {
	case <-freed:
	case <-time.After(5 * time.Second):
		t.Fatal("the rung nothing plays any more is still held")
	}
}
