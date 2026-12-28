package execute

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sync/semaphore"

	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/production"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/storage"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/ffmpeg"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/probe"
	"github.com/stupside/castor/services/mediaserver/internal/source"
)

// TestTheReadsFloorEncodeIsCappedAtTheCastsCeiling: an uncapped read encode falls below realtime.
func TestTheReadsFloorEncodeIsCappedAtTheCastsCeiling(t *testing.T) {
	ffmpegPath, ffprobePath := requireFFmpegTools(t)
	origin := serveFixture(t, ffmpegPath)

	// The fixture is 240p; the ceiling sits under it.
	c := realCast(&fakeDevice{}, ffmpegPath, ffprobePath)
	c.MaxHeight = 120
	program := programFromStream(t, origin.stream())

	s := readingAttempt(t, c, recovery.Attempt{
		Program: program,
		Fetch:   sourceFetchPlan(t, program, testReadDeadline),
		Decode:  media.Axes{Video: true},
	})
	followed, unfollow, err := s.follow(t.Context(), program)
	if err != nil {
		t.Fatal(err)
	}
	s.scope.Push(unfollow)
	buf, err := s.read(t.TempDir(), followed)
	if err != nil {
		t.Fatal(err)
	}
	<-buf.reader.Done()
	if err := buf.reader.Err(); err != nil {
		t.Fatalf("the read failed: %v\n%q", err, buf.reader.Evidence())
	}

	info, _, err := probe.FFprobe(ffprobePath).File(buf.reader.first.spool.Path()).Probe(t.Context())
	if err != nil {
		t.Fatalf("probing the buffer this read wrote: %v", err)
	}
	if info.VideoHeight != 120 {
		t.Errorf("the read produced a %dp picture, want the 120p ceiling", info.VideoHeight)
	}
}

// A spool that stops taking writes ends the read at once instead of leaving its ffmpeg blocked on a full pipe.
func TestAFailedSpoolWriteKillsTheReader(t *testing.T) {
	sp, err := storage.NewSpool(filepath.Join(t.TempDir(), "spool.ts"))
	if err != nil {
		t.Fatal(err)
	}
	sp.CloseWrite(nil)

	// yes writes to its stdout until it is killed.
	proc, err := ffmpeg.Start(t.Context(), "yes", ffmpeg.Command{}, ffmpeg.Options{})
	if err != nil {
		t.Fatal(err)
	}
	p := &pull{proc: proc, spool: sp, done: make(chan struct{})}
	go p.run(t.Context())

	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
		proc.Kill()
		t.Fatal("the read never ended after its spool refused a write")
	}
	if p.joined() == nil {
		t.Error("the read reported success after its spool refused a write")
	}
}

func TestAStoppedReadIsTruncatedButNotFailed(t *testing.T) {
	sp, err := storage.NewSpool(filepath.Join(t.TempDir(), "spool.ts"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	stopped := errors.New("cast stopped")
	proc, err := ffmpeg.Start(ctx, "yes", ffmpeg.Command{}, ffmpeg.Options{})
	if err != nil {
		t.Fatal(err)
	}
	p := &pull{proc: proc, spool: sp, done: make(chan struct{})}
	go p.run(ctx)
	cancel(stopped)
	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
		proc.Kill()
		t.Fatal("the read never ended after it was stopped")
	}
	if err := p.joined(); err != nil {
		t.Errorf("a stopped read reported a failure: %v", err)
	}
	if !errors.Is(sp.Err(), context.Canceled) {
		t.Errorf("a stopped read left its spool %v, want it truncated", sp.Err())
	}
}

// What a read missed long ago is its failure where it ended by itself, not where castor had no more use for it.
func TestOnlyAReadThatEndedByItselfFailsOnWhatItMissed(t *testing.T) {
	const missed = "echo '[hls @ 0x1] [warning] Segment 3 of playlist 0 failed too many times, skipping' >&2"
	for name, tt := range map[string]struct {
		script  string
		stopped bool
	}{
		"it ended by itself": {script: missed},
		"castor stopped it":  {script: missed + "; exec yes", stopped: true},
	} {
		t.Run(name, func(t *testing.T) {
			sp, err := storage.NewSpool(filepath.Join(t.TempDir(), "spool.ts"))
			if err != nil {
				t.Fatal(err)
			}
			ctx, stop := context.WithTimeout(t.Context(), 30*time.Second)
			defer stop()
			proc, err := ffmpeg.Start(ctx, "sh", ffmpeg.Command{Args: []string{"-c", tt.script}}, ffmpeg.Options{})
			if err != nil {
				t.Fatal(err)
			}
			p := &pull{proc: proc, spool: sp, done: make(chan struct{})}
			go p.run(ctx)
			for !proc.LostMedia() {
				if ctx.Err() != nil {
					t.Fatal("the line was never read")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if tt.stopped {
				stop()
			}
			if err := p.joined(); (err == nil) != tt.stopped {
				t.Errorf("the read ended with %v, want a failure: %t", err, !tt.stopped)
			}
		})
	}
}

func TestSpoolExhaustionSurvivesKilledFFmpegPipe(t *testing.T) {
	sp, err := storage.NewSpoolWithLimit(filepath.Join(t.TempDir(), "limited.ts"), 4)
	if err != nil {
		t.Fatal(err)
	}
	proc, err := ffmpeg.Start(t.Context(), "yes", ffmpeg.Command{}, ffmpeg.Options{})
	if err != nil {
		t.Fatal(err)
	}
	p := &pull{proc: proc, spool: sp, done: make(chan struct{})}
	go p.run(t.Context())
	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
		proc.Kill()
		t.Fatal("writer did not stop")
	}
	if !errors.Is(p.joined(), storage.ErrSpoolLimit) {
		t.Fatalf("lost budget error: %v", p.joined())
	}
	e := evidence(ran{reader: newProgramRead(p)}, p.joined(), false)
	if !errors.Is(e.ResourceErr, storage.ErrSpoolLimit) {
		t.Fatalf("lost budget evidence: %+v", e)
	}
}

func TestEncoderResultPreservesExpiredLiveInput(t *testing.T) {
	sp, err := storage.NewLiveSpoolWithBudget(filepath.Join(t.TempDir(), "live.ts"), 8, semaphore.NewWeighted(16))
	if err != nil {
		t.Fatal(err)
	}
	defer sp.Close()
	tail, err := sp.TailAt(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer tail.Close()
	if _, err := sp.Write([]byte("0123456789abcdef")); err != nil {
		t.Fatal(err)
	}
	proc, err := ffmpeg.Start(
		t.Context(),
		"sh",
		ffmpeg.Command{Args: []string{"-c", "cat >/dev/null; exit 7"}},
		ffmpeg.Options{Stdin: tail},
	)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, proc.Stdout)
	err = production.Result(t.Context(), proc, "", false)
	if !errors.Is(err, storage.ErrSpoolExpired) {
		t.Fatalf("encoder erased expiry: %v", err)
	}
	if got := evidence(ran{}, err, false); !errors.Is(got.ResourceErr, storage.ErrSpoolExpired) {
		t.Fatalf("lost expiry evidence: %+v", got)
	}
}

func TestAReadWhoseHardwareEncodeExitedIsTakenForTheEncodesFailure(t *testing.T) {
	ffmpegPath, ffprobePath := requireFFmpegTools(t)
	origin := serveFixture(t, ffmpegPath)
	gone := httptest.NewServer(http.HandlerFunc(http.NotFound))
	t.Cleanup(gone.Close)
	deadURL, _ := url.Parse(gone.URL + "/gone.mp4")

	c := realCast(&fakeDevice{}, ffmpegPath, ffprobePath)
	// libx264 refuses 4:4:4 in a baseline profile as a phone's encoder might refuse a picture.
	c.Encoders = assumedHardware{c.Encoders, "libx264", []string{"-profile:v", "baseline", "-pix_fmt", "yuv444p"}}

	for _, tt := range []struct {
		name     string
		stream   *source.Stream
		software bool
		blamed   bool
		whole    bool
	}{
		{"a hardware encode that refuses the picture", origin.stream(), false, true, false},
		{"the same read made in software", origin.stream(), true, false, true},
		{
			"a hardware read of a dead link, which cannot be told from it",
			&source.Stream{URL: deadURL, ContentType: media.MP4},
			false,
			true,
			false,
		},
		{"a software read of a dead link", &source.Stream{URL: deadURL, ContentType: media.MP4}, true, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			program := programFromStream(t, tt.stream)
			s := readingAttempt(t, c, recovery.Attempt{
				Program:  program,
				Fetch:    sourceFetchPlan(t, program, testReadDeadline),
				Decode:   media.Axes{Video: true},
				Software: tt.software,
			})
			buf, err := s.read(t.TempDir(), program)
			if err != nil {
				t.Fatal(err)
			}
			<-buf.reader.Done()
			e := evidence(ran{reader: buf.reader}, buf.reader.Err(), false)
			if blamed := e.EncodeErr != nil && e.Hardware; blamed != tt.blamed {
				t.Errorf(
					"the read ended on %v with encode error %v (hardware %t), want its encoder blamed %t", e.ReadErr,
					e.EncodeErr, e.Hardware, tt.blamed,
				)
			}
			if whole := e.ReadErr == nil; whole != tt.whole {
				t.Errorf("the read ended on %v, want it whole %t", e.ReadErr, tt.whole)
			}
		})
	}
}
