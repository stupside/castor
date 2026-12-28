package execute

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stupside/castor/internal/latest"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/outputtest"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source"
)

// countedPublisher is the delivery publisher a handed-off cast must never reach.
type countedPublisher struct{ asked *atomic.Int64 }

func (a countedPublisher) Publish(context.Context, http.Handler) (output.Publication, error) {
	a.asked.Add(1)
	return nil, errors.New("this host has no local route")
}

func handoffStream() *source.Stream {
	c := &source.Stream{URL: &url.URL{Scheme: "https", Host: "cdn.example", Path: "/movie.mp4"}, ContentType: media.MP4}
	c.Probe = &media.ProbeInfo{
		VideoCodec:    media.CodecH264,
		VideoHeight:   360,
		VideoBitDepth: 8,
		AudioCodec:    media.CodecAAC,
		AudioChannels: 2,
	}
	return c
}

func TestAHandoffBuildsNoLocalMachinery(t *testing.T) {
	var asked atomic.Int64
	dev := &fakeDevice{caps: outputtest.ChromecastLike(media.MP4), ended: true}
	got := Cast{
		Timelines: direct{},
		Outputs:   outputtest.Factory(),
		MaxHeight: 1080,
		Device:    dev,
		Publisher: countedPublisher{asked: &asked},
	}.Run(t.Context(),
		recovery.Attempt{Program: programFromStream(t, handoffStream())})
	if got.Err != nil {
		t.Fatalf("a handoff depended on local relay resources: %v", got.Err)
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("delivery listener opened %d time(s), want none for a handoff", n)
	}
	if got.Evidence.Reached != health.Delivered {
		t.Errorf("reached %s, want %s", got.Evidence.Reached, health.Delivered)
	}
}

func TestADeviceIsHandedWhetherTheSourceItFetchesEnds(t *testing.T) {
	for _, tt := range []struct {
		name    string
		live    bool
		runtime time.Duration
	}{
		{"a source with an end", false, time.Hour},
		{"a source with no end", true, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			program := programFromStream(t, handoffStream())
			program.Inputs[0].Fetch.Live = tt.live
			dev := &fakeDevice{caps: outputtest.ChromecastLike(media.MP4), ended: true}
			got := Cast{
				Timelines: direct{},
				Outputs:   outputtest.Factory(),
				MaxHeight: 1080,
				Device:    dev,
				Publisher: countedPublisher{asked: new(atomic.Int64)},
			}.Run(t.Context(),
				recovery.Attempt{Program: program, Origin: source.Origin{Live: tt.live, Duration: tt.runtime}})
			if got.Err != nil {
				t.Fatal(got.Err)
			}
			if handed, ok := dev.handed.Stream.(playback.Source); !ok || handed.IsLive() != tt.live ||
				handed.Length() != tt.runtime {
				t.Errorf(
					"the device was handed %+v, want live=%v and a runtime of %v", dev.handed.Stream, tt.live,
					tt.runtime,
				)
			}
		})
	}
}

func TestADeviceThatRefusesPlayIsBlamed(t *testing.T) {
	refused := errors.New("SOAP SetAVTransportURI: 714")
	dev := &fakeDevice{caps: outputtest.ChromecastLike(media.MP4), refuse: refused}
	out := realCast(dev, "", "").
		Run(t.Context(), recovery.Attempt{Try: 1, Program: programFromStream(t, handoffStream())})

	if out.Err == nil {
		t.Fatal("the cast reported success though the device refused the URL")
	}
	if !errors.Is(out.Evidence.PlayErr, refused) {
		t.Errorf("evidence carries PlayErr %v, want the device's own refusal %v", out.Evidence.PlayErr, refused)
	}
	if out.Evidence.Reached == health.Playing {
		t.Error("a cast whose device refused the URL reached Playing")
	}
}

// TestEveryAttemptOwnsAFreshWorkDirectoryAndLeavesNoneBehind is what makes a revised cast safe to offer.
func TestEveryAttemptOwnsAFreshWorkDirectoryAndLeavesNoneBehind(t *testing.T) {
	var dirs []string
	for range 2 {
		s := testPreparation(t.Context(), Cast{
			Timelines: direct{},
			Outputs:   outputtest.Factory(),
		}, recovery.Attempt{Program: programFromStream(t, handoffStream())})
		work, _, err := s.prepare()
		if err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, work)
		if _, err := os.Stat(work); err != nil {
			t.Fatal(err)
		}
		if err := s.scope.Release(); err != nil {
			t.Fatal(err)
		}
	}

	if len(dirs) != 2 || dirs[0] == dirs[1] {
		t.Fatalf("two attempts ran in %v, want two different directories", dirs)
	}
	for _, dir := range dirs {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("the abandoned attempt's directory %s is still on disk (%v)", dir, err)
		}
	}
}

// TestABufferCopiedWholeIsServedAsItIs: an encoder that would change nothing is not run, so the film is on disk once.
func TestABufferCopiedWholeIsServedAsItIs(t *testing.T) {
	ffmpegPath, ffprobePath := requireFFmpegTools(t)
	origin := serveFixture(t, ffmpegPath)

	dev := &fakeDevice{caps: dlnaLike(), drain: true}
	c := realCast(dev, ffmpegPath, ffprobePath)
	program := programFromStream(t, origin.stream())

	ctx, cancel := context.WithTimeout(t.Context(), castTimeout)
	defer cancel()
	s := testPreparation(ctx, c, recovery.Attempt{
		Try:     1,
		Program: program,
		Fetch:   sourceFetchPlan(t, program, testReadDeadline),
	})
	t.Cleanup(func() { _ = s.scope.Release() })
	p, err := s.present()
	r := p.reached
	if err == nil {
		r, err = newPlayer(s.ctx, c, s.attempt, p).play()
	}
	if err != nil {
		t.Fatalf("casting a program the device takes as it is: %v", err)
	}

	// An encoder would have written its delivery beside the buffer.
	spool := r.reader.first.spool.Path()
	err = filepath.WalkDir(filepath.Dir(spool), func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && path != spool {
			t.Errorf("the work directory also holds %s, want the read's buffer alone", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	spooled, err := os.ReadFile(spool)
	if err != nil {
		t.Fatal(err)
	}
	if len(spooled) == 0 || !bytes.Equal(dev.served, spooled) {
		t.Errorf("the device was served %d bytes, want exactly the %d the read buffered", len(dev.served), len(spooled))
	}
	if copied := evidence(r, nil, false).Copied; !copied.Video || !copied.Audio {
		t.Errorf("the outcome says the read copied %s, want both halves", copied)
	}
}

func TestEachAttemptSelectsItsOwnTranscription(t *testing.T) {
	var selected []string
	var started []string
	c := Cast{Transcription: func(_ context.Context, language string) Subtitles {
		selected = append(selected, language)
		return func(context.Context) Transcript {
			started = append(started, language)
			return nil
		}
	}}
	first := testPreparation(t.Context(), c, recovery.Attempt{Rendition: source.Rendition{AudioLanguage: "en"}})
	defer first.scope.Release()
	second := testPreparation(t.Context(), c, recovery.Attempt{Rendition: source.Rendition{AudioLanguage: "fr"}})
	defer second.scope.Release()
	if len(started) != 0 {
		t.Fatal("opening an attempt started recognition before a PCM read")
	}
	second.subtitles(t.Context())
	first.subtitles(t.Context())
	if len(selected) != 2 || selected[0] != "en" || selected[1] != "fr" || len(started) != 2 || started[0] != "fr" ||
		started[1] != "en" {
		t.Fatalf("attempt selections leaked: selected=%v started=%v", selected, started)
	}
}

type startedDevice struct {
	fakeDevice
	start func(context.Context) error
	wait  func(context.Context) error
}

func (d *startedDevice) Play(ctx context.Context, _ playback.Request) error {
	return d.start(ctx)
}
func (d *startedDevice) AwaitEnd(ctx context.Context) error { return d.wait(ctx) }

func TestCancellationDuringPlayJoinsCommandWithoutStartingPlayback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered := make(chan struct{})
		returned := make(chan struct{})
		var awaited atomic.Bool
		d := &startedDevice{
			start: func(ctx context.Context) error { close(entered); <-ctx.Done(); close(returned); return nil },
			wait:  func(context.Context) error { awaited.Store(true); return nil },
		}
		ctx, cancel := context.WithCancel(t.Context())
		p := took(t, blocking)
		done := make(chan error, 1)
		go func() { done <- superviseFixture(ctx, d, p.delivery(), feed{buffered: p.buf}) }()
		<-entered
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("result=%v", err)
		}
		select {
		case <-returned:
		default:
			t.Fatal("Play not joined")
		}
		if awaited.Load() {
			t.Fatal("late Play result started playback observation")
		}
	})
}

func TestProductionCompletionDoesNotEndPlayingAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := took(t, blocking)
		close(p.buf.reader.first.done)
		playback := make(chan struct{})
		p.dev = observedDevice{wait: func(context.Context) error { <-playback; return nil }}
		done := make(chan error, 1)
		go func() { done <- superviseFixture(t.Context(), p.dev, p.delivery(), feed{buffered: p.buf}) }()
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatalf("production ended playback: %v", err)
		default:
		}
		close(playback)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestLateWorkerFailureSurvivesSuccessfulDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		failure := errors.New("device failed while stopping")
		p := took(t, over)
		// The drain ends the playback, and only then does the device fail.
		p.dev = observedDevice{wait: func(ctx context.Context) error { <-ctx.Done(); return failure }}
		if err := superviseFixture(t.Context(), p.dev, p.delivery(), feed{buffered: p.buf}); !errors.Is(err, failure) {
			t.Fatalf("late failure lost: %v", err)
		}
	})
}

func TestStoppingSignalsAllPublicationsBeforeJoining(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLifetime(t.Context())
		second := make(chan struct{})
		firstJoined := false
		cleanupFailure := errors.New("storage close failed")
		l.scope.Push(func() error {
			if !firstJoined {
				t.Error("storage released before requests joined")
			}
			return cleanupFailure
		})
		l.scope.Publication(func() error { <-second; firstJoined = true; return nil })
		l.scope.Publication(func() error { close(second); return nil })
		if err := l.end(nil); !errors.Is(err, cleanupFailure) {
			t.Fatalf("err=%v", err)
		}
	})
}

func TestFailedProductionCannotStartPlayback(t *testing.T) {
	p := took(t, blocking)
	failure := errors.New("read failed after readiness")
	p.buf.reader.first.err = failure
	close(p.buf.reader.first.done)
	for name, d := range map[string]delivery{
		"served as it is":            p.delivery(),
		"encoded, the encoder going": {sink: p.mech, output: gateFixture(t).reader},
	} {
		t.Run(name, func(t *testing.T) {
			var started atomic.Bool
			dev := &startedDevice{
				start: func(context.Context) error { started.Store(true); return nil },
				wait:  blocking,
			}
			// Only the start is asked, since the watch on the read would end the cast just as well.
			player := newPlayer(
				t.Context(),
				Cast{Device: dev},
				recovery.Attempt{},
				shownFixture(d, feed{buffered: p.buf}),
			)
			if err := player.start(t.Context()); !errors.Is(err, failure) || started.Load() {
				t.Fatalf("started playback %v with a known failure, reported as %v", started.Load(), err)
			}
		})
	}
}

func TestAStorageFailureEndsTheAttemptWithItself(t *testing.T) {
	failure := errors.New("storage exhausted")
	synctest.Test(t, func(t *testing.T) {
		l := newLifetime(t.Context())
		s := newPreparation(l, Cast{}, recovery.Attempt{})
		cleaned := false
		s.watchStorage(func(context.Context) error { return failure })
		<-l.ctx.Done()
		// An acquisition already in progress can finish after the failure.
		l.scope.Push(func() error { cleaned = true; return nil })
		p := took(t, blocking)
		_, err := newPlayer(
			l.ctx,
			Cast{Device: p.dev},
			recovery.Attempt{},
			shownFixture(p.delivery(), feed{buffered: p.buf}),
		).play()
		err = l.end(err)
		if _, interrupted := errors.AsType[*recovery.Interrupted](err); interrupted || !errors.Is(err, failure) ||
			!cleaned {
			t.Fatalf("failure=%v cleaned=%v", err, cleaned)
		}
	})
}

func TestAStorageFailureOfAStreamPlayedToItsEndStillFailsTheAttempt(t *testing.T) {
	failure := errors.New("storage exhausted")
	l := newLifetime(t.Context())
	newPreparation(l, Cast{}, recovery.Attempt{}).watchStorage(func(context.Context) error { return failure })
	<-l.ctx.Done()
	if err := l.end(nil); !errors.Is(err, failure) {
		t.Fatalf("storage failure lost: %v", err)
	}
}

func TestAnInterruptionKeepsWhatFailedApartFromItsCause(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	l := newLifetime(ctx)
	failure := errors.New("preparation failed during cancellation")
	cancel()
	err := l.end(failure)
	interrupted, ok := errors.AsType[*recovery.Interrupted](err)
	if !ok || !errors.Is(interrupted.Cause, context.Canceled) || !errors.Is(interrupted.Failure, failure) {
		t.Fatalf("interruption lost its separate failure: %v", err)
	}
}

func TestCancelledAttemptDoesNotSelectPreparationServices(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	selected := false
	err := Cast{Transcription: func(context.Context, string) Subtitles {
		selected = true
		return nil
	}}.Run(ctx, recovery.Attempt{Program: programFromStream(t, handoffStream())}).Err
	interrupted, ok := errors.AsType[*recovery.Interrupted](err)
	if !ok || interrupted.Failure != nil {
		t.Fatalf("clean cancellation became a failure: %v", err)
	}
	if selected || !errors.Is(err, context.Canceled) {
		t.Fatalf("selected=%v error=%v", selected, err)
	}
}

// unsought is the seeks of a delivery no device asked to move yet.
func unsought() *seeker { return &seeker{last: latest.New(sought{})} }

func serveSeek(k *seeker) {
	k.last.Update(func(was sought) (sought, bool) { return sought{served: was.served + 1}, true })
}

func TestASeekLeavesBehindWhatTheDeliveryItReplacedReports(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stale := errors.New("previous delivery failed")
		var waits atomic.Int64
		p := took(t, func(ctx context.Context) error {
			<-ctx.Done()
			if waits.Add(1) == 1 {
				return stale
			}
			return ctx.Err()
		})
		ended := make(chan struct{})
		p.dev = observedDevice{wait: func(context.Context) error { <-ended; return nil }}
		d := p.delivery()
		d.seeks = unsought()
		done := make(chan error, 1)
		go func() { done <- superviseFixture(t.Context(), p.dev, d, feed{buffered: p.buf}) }()
		synctest.Wait()
		serveSeek(d.seeks)
		synctest.Wait()
		close(ended)
		if err := <-done; errors.Is(err, stale) {
			t.Fatalf("the delivery the seek replaced failed the cast: %v", err)
		}
	})
}

func TestADeviceIsOnlyHandedACheckedStream(t *testing.T) {
	somewhere := &url.URL{Scheme: "https", Host: "example.test"}
	for _, p := range []presentation{
		{target: somewhere},
		{route: handoff{ContentType: media.MP4}},
		{target: somewhere, route: handoff{}},
		{target: somewhere, route: &delivery{}},
		{target: somewhere, route: &delivery{validated: playback.Served{}}},
		{target: somewhere, route: &delivery{validated: playback.Playlist{}}},
	} {
		var handed atomic.Bool
		dev := &startedDevice{start: func(context.Context) error { handed.Store(true); return nil }}
		if err := p.hand(t.Context(), dev); err == nil || handed.Load() {
			t.Errorf("the device was handed %#v", p.route)
		}
	}
}
