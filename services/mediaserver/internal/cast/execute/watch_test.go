package execute

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/codec"
	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/production"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/outputtest"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/storage"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/encoder"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// fakeLead mocks transcriber for gate testing without whisper model.
type fakeLead struct {
	latest float64
	done   bool
}

func (f fakeLead) LatestEnd() float64 { return f.latest }

func (f fakeLead) Done() bool { return f.done }

func TestWaitForPlayableHoldsUntilTheTranscriptionLeads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Pace omitted: starving verdict would confuse the assertion.
		buf := gateFixture(t)
		buf.transcript = &fakeTranscript{lead: &fakeLead{latest: 1}}
		if _, err := buf.reader.first.spool.Write(make([]byte, 4<<20)); err != nil {
			t.Fatal(err)
		}

		const held = 10 * time.Second
		ctx, cancel := context.WithTimeout(t.Context(), held)
		defer cancel()
		opened := make(chan error, 1)
		go func() {
			opened <- gate(ctx, buf)
		}()

		synctest.Sleep(held - time.Nanosecond)
		select {
		case err := <-opened:
			t.Fatalf("the gate opened ahead of the transcription's committed frontier (err %v)", err)
		default:
		}

		cancel()
		if err := <-opened; !errors.Is(err, context.Canceled) {
			t.Errorf("gate error = %v, want context.Canceled", err)
		}
	})
}

// stoppedDevice took nothing, last asked at last.
type stoppedDevice struct {
	last time.Time
}

func (stoppedDevice) Began() time.Duration { return 0 }

func (s stoppedDevice) Handed() (int64, time.Time) { return 0, s.last }

// gateFixture is a buffered read over an empty spool.
func gateFixture(t *testing.T) *buffered {
	t.Helper()
	sp, err := storage.NewSpool(filepath.Join(t.TempDir(), "spool.ts"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sp.CloseWrite(nil) })

	return &buffered{reader: newProgramRead(&pull{
		proc:  finished(t),
		spool: sp,
		done:  make(chan struct{}),
	})}
}

// An audience read holds the health worker inside its resource until released.
type heldAudience struct {
	entered chan struct{}
	release chan struct{}
}

func (heldAudience) Began() time.Duration { return 0 }

func (a heldAudience) Handed() (int64, time.Time) {
	close(a.entered)
	<-a.release
	return 0, time.Now()
}

func TestPlaybackJoinsTheHealthWorkerBeforeReturning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := heldAudience{entered: make(chan struct{}), release: make(chan struct{})}
		p := took(t, blocking)
		p.mech.audience = a
		p.dev = observedDevice{wait: func(context.Context) error { <-a.entered; return nil }}
		done := make(chan error, 1)
		go func() {
			err := superviseFixture(t.Context(), p.dev, p.delivery(), feed{})
			done <- err
		}()
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("returned while the health worker still holds delivery resources")
		default:
		}
		close(a.release)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

// shownFixture is a delivery ready for the device.
func shownFixture(d delivery, f feed) presentation {
	d.validated = playback.Served{ContentType: media.MP4}
	return presentation{target: &url.URL{Scheme: "http", Host: "localhost"}, route: &d, feed: f}
}

// superviseFixture has dev play d to its end without acquiring real artifacts.
func superviseFixture(ctx context.Context, dev playback.Device, d delivery, f feed) error {
	l := newLifetime(ctx)
	_, err := newPlayer(l.ctx, Cast{Device: dev}, recovery.Attempt{}, shownFixture(d, f)).play()
	return l.end(err)
}

// The execution worker borrows only pause/resume, and stays alive until an
// in-flight command finishes its cancellation cleanup.
type blockedPlaybackControl struct {
	entered  chan struct{}
	canceled chan struct{}
	release  chan struct{}
	returned bool
}

func (d *blockedPlaybackControl) Pause(ctx context.Context) error {
	close(d.entered)
	<-ctx.Done()
	close(d.canceled)
	<-d.release
	d.returned = true
	return ctx.Err()
}

func (*blockedPlaybackControl) Resume(context.Context) error { return nil }

type fetchingAudience struct{}

func (fetchingAudience) Began() time.Duration { return 0 }

func (fetchingAudience) Handed() (int64, time.Time) { return 1, time.Now() }

// blockedPauseDevice is a device whose pause takes until released to be undone.
type blockedPauseDevice struct {
	observedDevice
	*blockedPlaybackControl
}

func (d blockedPauseDevice) Pause(ctx context.Context) error {
	return d.blockedPlaybackControl.Pause(ctx)
}

func (d blockedPauseDevice) Resume(ctx context.Context) error {
	return d.blockedPlaybackControl.Resume(ctx)
}

func TestCancellationJoinsHealthControlBeforeReleasingResources(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := took(t, blocking)
		p.mech.audience = fetchingAudience{}
		control := &blockedPlaybackControl{entered: make(chan struct{}), canceled: make(chan struct{}), release: make(chan struct{})}
		dev := blockedPauseDevice{wait: blocking, blockedPlaybackControl: control}
		ctx, cancel := context.WithCancel(t.Context())
		l := newLifetime(ctx)
		l.scope.Push(func() error {
			if !control.returned {
				t.Error("resource released before control command returned")
			}
			return nil
		})
		done := make(chan error, 1)
		go func() {
			_, err := newPlayer(l.ctx, Cast{Device: dev}, recovery.Attempt{}, shownFixture(p.delivery(), feed{buffered: p.buf})).play()
			done <- l.end(err)
		}()
		<-control.entered
		cancel()
		<-control.canceled
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("attempt returned while Pause was still cleaning up")
		default:
		}
		close(control.release)
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("result = %v", err)
		}
	})
}

// A relayed cast copies at first, so what wedges is the encoder a change of rate cut in, not the plan it began with.
func TestAWedgeIsBlamedOnTheEncoderMakingTheDeliveryWhenItWedged(t *testing.T) {
	hardware := encoding.EncodeOptions{Video: codec.Encode(codec.VideoEncode{Encoder: encoder.Encoder{Name: "h264_videotoolbox", Hardware: true}})}
	relayed := &adjustable{read: newProgramRead(&pull{proc: finished(t)})}
	for _, tt := range []struct {
		name  string
		chain *stages
		want  bool
	}{
		{"the read's buffer served as it is", nil, false},
		{"a hardware encoder cut in by a change of rate", &stages{cur: &stage{proc: finished(t), opts: hardware}}, true},
	} {
		relayed.current.chain = tt.chain
		failed, ok := errors.AsType[*production.Failure](wedgedOn(&health.Fault{Kind: health.Wedged}, delivery{output: relayed}))
		if !ok || (failed.Hardware != "") != tt.want {
			t.Errorf("%s: wedged on hardware %t, want %t", tt.name, ok && failed.Hardware != "", tt.want)
		}
	}
}

// The playing watch is told where the device plays, which is how a link that cannot carry the cast is told from a read that cannot keep up.
func TestThePlayingWatchReadsTheDevicesPlayback(t *testing.T) {
	dev := &fakeDevice{}
	read := feed{buffered: &buffered{reader: newProgramRead(&pull{})}}
	if m := playingMonitor(read, delivery{output: &adjustable{}, sink: &fakeMechanism{}}, nil, 6_000_000, 0, dev); m.Player != health.Player(dev) {
		t.Errorf("monitored with player %v, want the device", m.Player)
	}
}

// The playing watch is told how far a device can fetch where the delivery lists after it makes, which is how a device is held before it reaches the end of what is listed.
func TestThePlayingWatchIsToldHowFarTheDeliveryListsMedia(t *testing.T) {
	read := feed{buffered: &buffered{reader: newProgramRead(&pull{})}}
	listing := &fakeMechanism{published: func() time.Duration { return 42 * time.Second }}
	m := playingMonitor(read, delivery{output: &adjustable{}, sink: listing}, nil, 6_000_000, 0, &fakeDevice{})
	if m.Published == nil || m.Published() != 42*time.Second {
		t.Errorf("monitored without the delivery's listing, want its 42s")
	}
	if m := playingMonitor(read, delivery{output: &adjustable{}, sink: &fakeMechanism{}}, nil, 6_000_000, 0, &fakeDevice{}); m.Published != nil {
		t.Error("monitored with a listing for a delivery that states none")
	}
}

// A watch begun again after a seek is told the rate its delivery was changed to, not the cast's own ceiling.
func TestThePlayingWatchStartsFromTheRateTheDeliveryIsMadeAt(t *testing.T) {
	lighter := &adjustable{ceiling: 3_000_000}
	read := feed{buffered: &buffered{reader: newProgramRead(&pull{})}}
	if m := playingMonitor(read, delivery{output: lighter, rate: lighter, sink: &fakeMechanism{}}, nil, 6_000_000, 0, &fakeDevice{}); m.Asked != 3_000_000 {
		t.Errorf("asked %s, want the 3 Mbit/s the delivery is made at", m.Asked)
	}
}

// TestADeviceThatEndsHavingTakenEverythingTheUnfinishedReadMadeIsStarved is told apart from one that stopped with media still to come.
func TestADeviceThatEndsHavingTakenEverythingTheUnfinishedReadMadeIsStarved(t *testing.T) {
	sp, err := storage.NewSpool(filepath.Join(t.TempDir(), "spool.ts"))
	if err != nil {
		t.Fatal(err)
	}
	body := make([]byte, 64<<10)
	if _, err := sp.Write(body); err != nil {
		t.Fatal(err)
	}
	madeBytes := int64(len(body))
	progress := func() media.Progress { return media.Progress{Position: time.Minute, Bytes: madeBytes} }
	selected, err := outputtest.Factory().Select(outputtest.ChromecastLike(media.MPEGTS), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	srv := selected.Plan.(output.Relayer).ServeSpool(output.Opening{
		Format:        selected.Plan.Format(),
		WriteDeadline: time.Minute,
	}, sp)
	pub, err := (outputtest.Loopback{}).Publish(t.Context(), srv.Handler())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pub.Close(); _ = srv.Close(); sp.CloseWrite(nil); _ = sp.Close() })

	resp, err := http.Get(pub.URL(srv.Path()).String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if _, err := io.ReadFull(resp.Body, make([]byte, len(body))); err != nil {
		t.Fatal(err)
	}

	read := newProgramRead(&pull{done: make(chan struct{})})
	feedOf := func(r *programRead) feed { return feed{buffered: &buffered{reader: r}} }
	d := delivery{sink: audienceOutput{Output: srv}, output: progressProducer{programRead: read, progress: progress}}
	// Receiving the socket's bytes can precede the server recording its completed write.
	streamed := srv.Audience()
	deadline := time.Now().Add(time.Second)
	for handed, _ := streamed.Handed(); handed < madeBytes; handed, _ = streamed.Handed() {
		if time.Now().After(deadline) {
			t.Fatalf("server recorded %d handed bytes, want %d", handed, madeBytes)
		}
		time.Sleep(time.Millisecond)
	}

	if _, _, ok := starved(feedOf(read), d); !ok {
		t.Error("a device that took all the read had made, while the read still ran, was not starved")
	}

	madeBytes = int64(len(body)) * 2
	if _, _, ok := starved(feedOf(read), d); ok {
		t.Error("a device that stopped with media still waiting for it was called starved")
	}

	madeBytes = int64(len(body))
	close(read.first.done)
	if _, _, ok := starved(feedOf(read), d); ok {
		t.Error("a device that took everything from a read that had finished was called starved")
	}
}

type progressProducer struct {
	*programRead
	progress func() media.Progress
}

func (p progressProducer) Progress() media.Progress { return p.progress() }

// Expose only the output contract, without progressive's concrete Handed method.
// Starvation detection must use Audience, as any protocol adapter can provide it.
type audienceOutput struct{ output.Output }
