package health

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/media"
)

func TestTheWatchEndsOnAVerdictCarryingTheProducersError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sentinel := errors.New("upstream pull: exit status 183")
		producer := &fakeProducer{
			done:     make(chan struct{}),
			err:      sentinel,
			evidence: []string{"HTTP error 404 Not Found"},
		}
		close(producer.done)

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		err := watchFixture(ctx, Monitor{
			Subject: "playback gate", Phase: Reading,
			Producer: producer, Telemetry: producer,
			Landed: func() (int64, error) { return 1, nil },
		})
		fault, ok := errors.AsType[*Fault](err)
		if !ok || fault.Kind != Dead || !fault.Revise || !errors.Is(err, sentinel) || len(fault.Evidence) != 1 {
			t.Fatalf("Watch = %v, want a revisable dead verdict carrying the reader's error and stderr", err)
		}
	})
}

// fakeProducer is a read that has already settled.
type fakeProducer struct {
	done     chan struct{}
	err      error
	evidence []string
}

func (f *fakeProducer) Progress() media.Progress { return media.Progress{} }

func (f *fakeProducer) Done() <-chan struct{} { return f.done }

func (f *fakeProducer) Err() error { return f.err }

func (f *fakeProducer) Evidence() []string { return f.evidence }

func TestBytesWithNoMediaBehindThemAreAStall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// A dead live edge: the muxer keeps writing tables while the media position never moves.
		producer := &frozenProducer{done: make(chan struct{}), position: 11 * time.Second}
		var landed int64
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
		defer cancel()
		err := watchFixture(ctx, Monitor{
			Subject: "the playing cast", Phase: Playing,
			Producer: producer, Telemetry: producer,
			Landed: func() (int64, error) { landed += 188; return landed, nil },
		})
		if fault, ok := errors.AsType[*Fault](err); !ok || fault.Kind != Stalled {
			t.Fatalf("Watch = %v, want a stall once no media arrived for the stall window", err)
		}
	})
}

// frozenProducer is a read whose media position stopped while it keeps running.
type frozenProducer struct {
	done     chan struct{}
	position time.Duration
}

func (f *frozenProducer) Progress() media.Progress {
	return media.Progress{Position: f.position, Speed: 1}
}

func (f *frozenProducer) Done() <-chan struct{} { return f.done }

func (f *frozenProducer) Err() error { return nil }

func (f *frozenProducer) Evidence() []string { return nil }

// A trickle never goes silent, so only growth judged against playback pace sees it stop.
func TestATrickleUnderHalfOfPlaybackIsAStall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		producer := &pacedProducer{
			done:  make(chan struct{}),
			start: time.Now(),
			made: func(d time.Duration) time.Duration {
				return d / time.Minute * time.Second
			},
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
		defer cancel()
		err := watchFixture(ctx, Monitor{
			Subject:   "the playing cast",
			Phase:     Playing,
			Producer:  producer,
			Telemetry: producer,
		})
		if fault, ok := errors.AsType[*Fault](err); !ok || fault.Kind != Stalled {
			t.Fatalf("Watch = %v, want a stall from a producer making a second of media a minute", err)
		}
	})
}

// A producer slower than playback but past half of it is still delivering, whatever it lost before.
func TestAProducerKeepingHalfOfPlaybackIsNotAStall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		producer := &pacedProducer{
			done:  make(chan struct{}),
			start: time.Now(),
			made: func(d time.Duration) time.Duration {
				return d * 6 / 10
			},
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
		defer cancel()
		err := watchFixture(ctx, Monitor{
			Subject:   "the playing cast",
			Phase:     Playing,
			Producer:  producer,
			Telemetry: producer,
		})
		if _, judged := errors.AsType[*Fault](err); judged {
			t.Fatalf("Watch = %v, want no verdict against a producer at 0.6x", err)
		}
	})
}

// pacedProducer makes media as a function of the time since it started.
type pacedProducer struct {
	done  chan struct{}
	start time.Time
	made  func(time.Duration) time.Duration
}

func (p *pacedProducer) Progress() media.Progress {
	return media.Progress{Position: p.made(time.Since(p.start)), Speed: 1}
}

func (p *pacedProducer) Done() <-chan struct{} { return p.done }

func (p *pacedProducer) Err() error { return nil }

func (p *pacedProducer) Evidence() []string { return nil }

// A read too slow to land even the cushion is given up before any device is pointed at it.
func TestAReadThatCannotLandItsCushionIsUndeliverable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		producer := &pacedProducer{
			done:  make(chan struct{}),
			start: time.Now(),
			made: func(d time.Duration) time.Duration {
				return d * 2 / 10
			},
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
		defer cancel()
		err := watchFixture(ctx, Monitor{
			Subject:   "playback gate",
			Phase:     Reading,
			Producer:  producer,
			Telemetry: producer,
			Landed: func() (int64, error) {
				return 1 << 20, nil
			},
		})
		fault, ok := errors.AsType[*Fault](err)
		if !ok || fault.Kind != Undeliverable || !fault.Revise {
			t.Fatalf("Watch = %v, want a revisable undeliverable verdict against a 0.2x read", err)
		}
		if waited := time.Since(producer.start); waited > deliverBudget+time.Second {
			t.Errorf("the gate waited %v on a read that never kept pace, want about the deliver budget", waited)
		}
	})
}

// A read at playback pace opens the gate once the cushion is landed.
func TestAReadKeepingPaceOpensOnItsCushion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		producer := &pacedProducer{
			done:  make(chan struct{}),
			start: time.Now(),
			made: func(d time.Duration) time.Duration {
				return d * 12 / 10
			},
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
		defer cancel()
		if err := watchFixture(ctx, Monitor{
			Subject:   "playback gate",
			Phase:     Reading,
			Producer:  producer,
			Telemetry: producer,
			Landed: func() (int64, error) {
				return 1 << 20, nil
			},
		}); err != nil {
			t.Fatalf("Watch = %v, want the gate open", err)
		}
		if waited := time.Since(producer.start); waited > readCushion+time.Second {
			t.Errorf("the gate waited %v, want it open as soon as the cushion landed", waited)
		}
	})
}

// heldDevice records every hold and release, and takes bytes the moment it is asked.
type heldDevice struct {
	mu       sync.Mutex
	holds    []time.Time
	releases []time.Time
	refuse   error
	// refuseResume fails every Resume.
	refuseResume error
	held         Hold
}

func (d *heldDevice) Playback() Playback {
	d.mu.Lock()
	defer d.mu.Unlock()
	return Playback{Stopped: d.held, Castor: d.held}
}

func (d *heldDevice) Transfer() Transfer { return Transfer{Bytes: 1 << 20, Last: time.Now()} }

func (d *heldDevice) Pause(context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.refuse != nil {
		return d.refuse
	}
	d.holds = append(d.holds, time.Now())
	d.held.Set(true, time.Now())
	return nil
}

func (d *heldDevice) Resume(context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.refuseResume != nil {
		return d.refuseResume
	}
	d.releases = append(d.releases, time.Now())
	d.held.Set(false, time.Now())
	return nil
}

// askingDevice asks for the stream from elsewhere once seekAt has passed.
type askingDevice struct {
	*heldDevice
	seekAt time.Time
	fetch  Fetch
}

func (d *askingDevice) Transfer() Transfer {
	x := d.heldDevice.Transfer()
	if !time.Now().Before(d.seekAt) {
		x.Fetch = d.fetch
	}
	return x
}

// A device that just asked from elsewhere finds a read that has made nothing yet, which is no reason to hold it.
func TestADeviceThatSoughtIsNotHeldOnTheReadingThatFindsItsNewReadEmpty(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		to := 29 * time.Minute
		seek := &askingDevice{
			heldDevice: &heldDevice{},
			seekAt:     start.Add(30*time.Second + 50*time.Millisecond),
			fetch:      Fetch{}.Restart(to),
		}
		// The new read has made a second when the watch first sees it, and the rest of the minute 100ms later.
		producer := &pacedProducer{done: make(chan struct{}), start: start, made: func(d time.Duration) time.Duration {
			switch since := d - 30*time.Second - 50*time.Millisecond; {
			case since < 0:
				return d + readCushion
			case since < 250*time.Millisecond:
				return to + time.Second
			default:
				return to + time.Minute
			}
		}}
		ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
		defer cancel()
		go func() {
			<-ctx.Done()
			close(producer.done)
		}()
		err := watchFixture(
			ctx,
			Monitor{
				Subject:   "the playing cast",
				Phase:     Playing,
				Producer:  producer,
				Telemetry: producer,
				Audience:  seek,
				Holdable:  true,
			},
			seek.heldDevice,
		)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Watch = %v, want it still watching a cast that sought", err)
		}
		seek.mu.Lock()
		defer seek.mu.Unlock()
		if len(seek.holds) != 0 {
			t.Errorf(
				"held %d times, want the device left playing while its new read landed within a poll", len(seek.holds),
			)
		}
	})
}

// A read that falls behind a playing device has the device held, and released once it is the cushion ahead again.
func TestADeviceOutrunningItsReadIsHeldThenReleased(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		// Ahead by the cushion for a minute, then frozen for a minute, then racing ahead again.
		producer := &pacedProducer{done: make(chan struct{}), start: start, made: func(d time.Duration) time.Duration {
			switch {
			case d < time.Minute:
				return d + readCushion
			case d < 2*time.Minute:
				return time.Minute + readCushion
			default:
				return time.Minute + readCushion + 3*(d-2*time.Minute)
			}
		}}
		dev := &heldDevice{}
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
		defer cancel()
		go func() {
			<-ctx.Done()
			close(producer.done)
		}()
		err := watchFixture(
			ctx,
			Monitor{
				Subject:   "the playing cast",
				Phase:     Playing,
				Producer:  producer,
				Telemetry: producer,
				Audience:  dev,
				Holdable:  true,
			},
			dev,
		)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Watch = %v, want it still watching a cast that recovered", err)
		}
		dev.mu.Lock()
		defer dev.mu.Unlock()
		if len(dev.holds) != 1 || len(dev.releases) != 1 {
			t.Fatalf("held %d times and released %d, want once each", len(dev.holds), len(dev.releases))
		}
		// Frozen from 1:00 with the cushion ahead, the device reaches the low-water mark 10s later.
		if held := dev.holds[0].Sub(start); held < time.Minute+9*time.Second || held > time.Minute+12*time.Second {
			t.Errorf("held at %v, want about 1m10s when the device came within the low-water mark", held)
		}
		// Racing from 2:00 at 3x, the read is the high-water mark ahead of the device held at 1:10 some 5s later.
		if released := dev.releases[0].Sub(start); released < 2*time.Minute+4*time.Second ||
			released > 2*time.Minute+7*time.Second {
			t.Errorf("released at %v, want about 2m05s when the read was the high-water mark ahead again", released)
		}
	})
}

// A device is as far from being starved as the media it can fetch, which a delivery listing after it makes trails what is made.
func TestADeviceIsHeldAndReleasedByWhatItCanFetchNotByWhatIsMade(t *testing.T) {
	run := func(t *testing.T, published bool) (holds, releases []time.Duration) {
		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			// The read stays half a minute ahead of the clock, and lists 18s less of it while it can.
			producer := &pacedProducer{
				done:  make(chan struct{}),
				start: start,
				made:  func(d time.Duration) time.Duration { return d + 30*time.Second },
			}
			listed := func() time.Duration {
				switch d := time.Since(start); {
				case d < time.Minute:
					return d + 12*time.Second
				case d < 2*time.Minute:
					return time.Minute + 12*time.Second
				default:
					return time.Minute + 12*time.Second + 3*(d-2*time.Minute)
				}
			}
			m := Monitor{
				Subject:   "the playing cast",
				Phase:     Playing,
				Producer:  producer,
				Telemetry: producer,
				Holdable:  true,
			}
			if published {
				m.Published = listed
			}
			dev := &heldDevice{}
			m.Audience = dev
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
			defer cancel()
			go func() {
				<-ctx.Done()
				close(producer.done)
			}()
			if err := watchFixture(ctx, m, dev); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Watch = %v, want it still watching", err)
			}
			dev.mu.Lock()
			defer dev.mu.Unlock()
			for _, at := range dev.holds {
				holds = append(holds, at.Sub(start))
			}
			for _, at := range dev.releases {
				releases = append(releases, at.Sub(start))
			}
		})
		return holds, releases
	}
	if holds, releases := run(t, false); len(holds) != 0 || len(releases) != 0 {
		t.Errorf(
			"a read half a minute ahead held the device at %v and released it at %v, want it left to play", holds,
			releases,
		)
	}
	holds, releases := run(t, true)
	if len(holds) != 1 || len(releases) != 1 {
		t.Fatalf("held at %v and released at %v, want once each", holds, releases)
	}
	// What is listed freezes at 1:12 and the device is 5s from it at 1:07.
	if holds[0] < time.Minute+6*time.Second || holds[0] > time.Minute+9*time.Second {
		t.Errorf(
			"held at %v, want about 1m07s, as the device came within the low-water mark of what it can fetch", holds[0],
		)
	}
	// Listing at 3x from 2:00, what is listed is the high-water mark ahead of the device held at 1:07 some 5s on.
	if releases[0] < 2*time.Minute+4*time.Second || releases[0] > 2*time.Minute+7*time.Second {
		t.Errorf(
			"released at %v, want about 2m05s, as what the device can fetch was the high-water mark ahead again",
			releases[0],
		)
	}
}

// A device held for the whole pause budget with the read still behind is starved.
func TestADeviceHeldPastThePauseBudgetIsStarved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		producer := &frozenProducer{done: make(chan struct{}), position: 5 * time.Second}
		dev := &heldDevice{}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
		defer cancel()
		err := watchFixture(
			ctx,
			Monitor{
				Subject:   "the playing cast",
				Phase:     Playing,
				Producer:  producer,
				Telemetry: producer,
				Audience:  dev,
				Holdable:  true,
			},
			dev,
		)
		fault, ok := errors.AsType[*Fault](err)
		if !ok || fault.Kind != Starved || fault.Revise {
			t.Fatalf("Watch = %v, want a starved verdict after the pause budget", err)
		}
		if fault.Vitals.Position != 5*time.Second || !fault.Vitals.paused {
			t.Errorf("the verdict carries %+v, want the measurements it was reached on", fault.Vitals)
		}
		dev.mu.Lock()
		defer dev.mu.Unlock()
		if len(dev.holds) != 1 || len(dev.releases) != 0 {
			t.Errorf(
				"held %d times and released %d, want held once and never released", len(dev.holds), len(dev.releases),
			)
		}
	})
}

// A device that will not be held is asked once, then judged as one that cannot be held.
func TestADeviceThatRefusesToPauseIsJudgedUnholdable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		producer := &frozenProducer{done: make(chan struct{}), position: 5 * time.Second}
		dev := &heldDevice{refuse: errors.New("UPnP 701: transition not available")}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
		defer cancel()
		err := watchFixture(
			ctx,
			Monitor{
				Subject:   "the playing cast",
				Phase:     Playing,
				Producer:  producer,
				Telemetry: producer,
				Audience:  dev,
				Holdable:  true,
			},
			dev,
		)
		if fault, ok := errors.AsType[*Fault](err); !ok || fault.Kind != Stalled {
			t.Fatalf("Watch = %v, want a stall once the device played out what the silent read had made", err)
		}
	})
}

// A device that refuses to resume is retried every tick but warned of once.
func TestARefusedResumeIsWarnedOnce(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	dev := &heldDevice{refuseResume: errors.New("UPnP 701")}
	tr := Observe(Monitor{Subject: "the playing cast", Holdable: true})
	for range 3 {
		tr.Applied(t.Context(), Resume, dev.Resume(t.Context()))
	}
	if got := strings.Count(logs.String(), "would not resume"); got != 1 {
		t.Errorf("warned %d times over 3 refused resumes, want once", got)
	}
}

// watchFixture applies decisions to a fake device; production orchestration lives in execute.
func watchFixture(ctx context.Context, m Monitor, devices ...*heldDevice) error {
	if len(devices) > 0 {
		m.Player = devices[0]
	}
	observer := Observe(m)
	for {
		decision, err := observer.Next(ctx)
		if err != nil || decision == Complete {
			return err
		}
		switch decision {
		case Pause:
			err = devices[0].Pause(ctx)
		case Resume:
			err = devices[0].Resume(ctx)
		}
		observer.Applied(ctx, decision, err)
	}
}

func TestRefusedPauseDisablesFurtherHolds(t *testing.T) {
	o := Observe(Monitor{Phase: Playing, Holdable: true})
	o.Applied(t.Context(), Pause, errors.New("unsupported"))
	h, err := o.read(t.Context())
	if err != nil || h.paused || h.holdable {
		t.Fatalf("refused pause: %+v, %v", h, err)
	}
}

// takingDevice takes bytes at a fixed rate from the moment it is built.
type takingDevice struct {
	start time.Time
	rate  float64
}

func (d *takingDevice) Transfer() Transfer {
	return Transfer{Bytes: int64(time.Since(d.start).Seconds() * d.rate), Last: time.Now()}
}

// burstingDevice fills its buffer in a burst, then takes what its link carries.
type burstingDevice struct {
	start       time.Time
	burst, rate float64
}

func (d *burstingDevice) Transfer() Transfer {
	t := time.Since(d.start).Seconds()
	const burstFor = 5.0
	if t <= burstFor {
		return Transfer{Bytes: int64(t * d.burst), Last: time.Now()}
	}
	return Transfer{Bytes: int64(burstFor*d.burst + (t-burstFor)*d.rate), Last: time.Now()}
}

// weighing is a delivery made a lead ahead of what its device took, whose rate a switch changes.
type weighing struct {
	pacedProducer
	dev     Audience
	mu      sync.Mutex
	perSec  float64
	atBytes int64
	atMedia time.Duration
	high    int64
}

const deliveryLead = 10 * time.Second

func newWeighing(start time.Time, dev Audience, bytesPerSecond float64) *weighing {
	return &weighing{done: make(chan struct{}), start: start, made: func(d time.Duration) time.Duration {
		return d + 90*time.Second
	}, dev: dev, perSec: bytesPerSecond}
}

// took is the media the device has taken, at the rates it was made at.
func (w *weighing) took() time.Duration {
	handed := w.dev.Transfer().Bytes
	return w.atMedia + time.Duration(float64(handed-w.atBytes)/w.perSec*float64(time.Second))
}

func (w *weighing) Progress() media.Progress {
	w.mu.Lock()
	defer w.mu.Unlock()
	handed := w.dev.Transfer().Bytes
	w.high = max(w.high, handed+int64(deliveryLead.Seconds()*w.perSec))
	return media.Progress{Position: w.took() + deliveryLead, Bytes: w.high, Speed: 1}
}

// switchTo makes media from now on at bytesPerSecond.
func (w *weighing) switchTo(bytesPerSecond float64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	handed := w.dev.Transfer().Bytes
	w.atMedia, w.atBytes, w.perSec = w.took(), handed, bytesPerSecond
}

// rated is one rate change the watch asked for, and when.
type rated struct {
	move   rateEvent
	target media.Bitrate
	after  time.Duration
}

// rateFixture applies every rate change the watch asks for, moving the delivery to the rate asked, until ctx ends.
func rateFixture(ctx context.Context, m Monitor, w *weighing, refuse error) []rated {
	observer := Observe(m)
	start := time.Now()
	var asked []rated
	for {
		decision, err := observer.Next(ctx)
		if err != nil || decision == Complete {
			return asked
		}
		if decision != ChangeRate {
			observer.Applied(ctx, decision, nil)
			continue
		}
		asked = append(asked, rated{observer.pending.move, observer.Target(), time.Since(start)})
		if refuse == nil {
			w.switchTo(float64(observer.Target()) / 8)
		}
		_ = observer.Rated(ctx, 0, refuse)
	}
}

const weight = 800_000

func TestWeightAfterSeekCountsOnlyTheMediaServed(t *testing.T) {
	const began = 20 * time.Minute
	now := time.Now()
	meter := newUptakeMeter(now)
	meter.restart(Fetch{}.Restart(began))
	// The encoder finished the last minute before the device started taking it.
	made := media.Progress{Position: began + time.Minute, Bytes: 60 * weight}
	for _, at := range []time.Time{now, now.Add(intakeSpan), now.Add(2 * intakeSpan)} {
		if got := meter.weigh(at, made); got != weight {
			t.Errorf("weight = %v bytes/s, want %d", got, weight)
		}
	}
	if got := meter.mediaAt(made.Bytes / 2); got < began {
		t.Errorf("media taken ends at %v, before the fetch began at %v", got, began)
	}
}

// A device whose link takes half of playback, with the read far ahead of it, is asked for a lighter cast, at the rate its link carries.
func TestADeviceTakingHalfOfPlaybackIsAskedForALighterCast(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		dev := &takingDevice{start: start, rate: weight / 2}
		w := newWeighing(start, dev, weight)
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
		defer cancel()
		asked := rateFixture(
			ctx,
			Monitor{
				Subject:    "the playing cast",
				Phase:      Playing,
				Producer:   w,
				Telemetry:  &w.pacedProducer,
				Served:     w,
				Audience:   dev,
				Switchable: true,
			},
			w,
			nil,
		)
		if len(asked) != 1 || asked[0].move != rateLightened {
			t.Fatalf("asked %+v, want one lighter cast", asked)
		}
		// Half of 800 kB/s is 3.2 Mbit/s taken; a share of it, to the step.
		if got, want := asked[0].target, media.Bitrate(2_400_000); got < want-step || got > want+step {
			t.Errorf("asked for %s, want about %s", got, want)
		}
		if asked[0].after > 40*time.Second {
			t.Errorf("asked after %v, want within a span or two of the device starting", asked[0].after)
		}
	})
}

// A burst at the start must not hide a link that settles under playback pace, nor set the rate the cast is lightened to.
func TestADeviceThatBurstsThenSettlesUnderPlaybackIsAskedForWhatItSettledTo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		dev := &burstingDevice{start: start, burst: 2 * weight, rate: 0.4 * weight}
		w := newWeighing(start, dev, weight)
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
		defer cancel()
		asked := rateFixture(
			ctx,
			Monitor{
				Subject:    "the playing cast",
				Phase:      Playing,
				Producer:   w,
				Telemetry:  &w.pacedProducer,
				Served:     w,
				Audience:   dev,
				Switchable: true,
			},
			w,
			nil,
		)
		if len(asked) == 0 || asked[0].move != rateLightened {
			t.Fatalf("asked %+v, want a lighter cast", asked)
		}
		// 0.4 of 800 kB/s is 2.56 Mbit/s settled, 1.9 Mbit/s a share of it; the burst's average would have said far more.
		if got, want := asked[0].target, media.Bitrate(1_920_000); got < want-2*step || got > want+3*step {
			t.Errorf("asked for %s, want about the settled %s", got, want)
		}
	})
}

// A device that fills its buffer first shows a slow link in what it takes, well before its picture stops.
func TestADeviceIsAskedForALighterCastBeforeItRunsDry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		dev := &burstingDevice{start: start, burst: 2 * weight, rate: 0.6 * weight}
		w := newWeighing(start, dev, weight)
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
		defer cancel()
		asked := rateFixture(
			ctx,
			Monitor{
				Subject:    "the playing cast",
				Phase:      Playing,
				Producer:   w,
				Telemetry:  &w.pacedProducer,
				Served:     w,
				Audience:   dev,
				Switchable: true,
			},
			w,
			nil,
		)
		if len(asked) == 0 || asked[0].move != rateLightened {
			t.Fatalf("asked %+v, want a lighter cast", asked)
		}
		// Five seconds in hand at 5s, lost at 0.4 a second, are gone at 17.5s.
		if asked[0].after >= 17*time.Second {
			t.Errorf("asked after %v, want it before the device runs dry at 17.5s", asked[0].after)
		}
	})
}

// A quiet scene weighs less than what the read makes now, which is no slow link while the device holds enough.
func TestADeviceWithEnoughInHandIsNotTakenForAChokedOne(t *testing.T) {
	for name, tt := range map[string]struct {
		intake float64
		held   time.Duration
		want   bool
	}{
		"15% short with half a minute in hand":  {0.85, 30 * time.Second, false},
		"15% short with five seconds in hand":   {0.85, 5 * time.Second, false},
		"half short with five seconds in hand":  {0.5, 5 * time.Second, true},
		"15% short and behind already":          {0.85, -time.Second, true},
		"at playback pace with nothing in hand": {1, 0, false},
	} {
		h := Vitals{
			Position:    10 * time.Minute,
			weight:      weight,
			intake:      tt.intake * weight,
			intakeKnown: true,
			fetching:    true,
		}
		h.took = h.at() + tt.held
		if got := h.chokingByBytes(); got != tt.want {
			t.Errorf("%s: choking %t, want %t", name, got, tt.want)
		}
	}
}

// A device that takes the cast at playback pace is left alone, however much the read has made beyond it.
func TestADeviceTakingPlaybackPaceIsLeftAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		dev := &takingDevice{start: start, rate: weight}
		w := newWeighing(start, dev, weight)
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
		defer cancel()
		if asked := rateFixture(
			ctx,
			Monitor{
				Subject:    "the playing cast",
				Phase:      Playing,
				Producer:   w,
				Telemetry:  &w.pacedProducer,
				Served:     w,
				Audience:   dev,
				Switchable: true,
			},
			w,
			nil,
		); len(asked) != 0 {
			t.Fatalf("asked %+v of a device keeping pace", asked)
		}
	})
}

// startingDevice takes the cast at playback pace but plays it some seconds after, as one filling its own buffer does.
type startingDevice struct {
	takingDevice
	after time.Duration
}

func (d *startingDevice) Playback() Playback {
	return Playback{At: max(0, time.Since(d.start)-d.after), Asked: time.Now()}
}

// The seconds a device takes to start playing say nothing of its link.
func TestADeviceSlowToStartPlayingIsLeftAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		dev := &startingDevice{start: start, rate: weight, after: 8 * time.Second}
		w := newWeighing(start, dev, weight)
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
		defer cancel()
		if asked := rateFixture(
			ctx,
			Monitor{
				Subject:    "the playing cast",
				Phase:      Playing,
				Producer:   w,
				Telemetry:  &w.pacedProducer,
				Served:     w,
				Audience:   dev,
				Player:     dev,
				Switchable: true,
			},
			w,
			nil,
		); len(asked) != 0 {
			t.Fatalf("asked %+v of a device keeping pace once it started", asked)
		}
	})
}

// stoppingNetwork carries a cast at full pace but for a while, when it carries a share of it.
type stoppingNetwork struct {
	start        time.Time
	from, length time.Duration
}

// carried is how much of the cast has come through where share of it still does meanwhile.
func (n *stoppingNetwork) carried(share float64) time.Duration {
	up := time.Since(n.start)
	down := max(0, min(up-n.from, n.length))
	return up - down + time.Duration(share*float64(down))
}

// bufferingDevice plays what it takes, five seconds after it, and stops where that runs out.
type bufferingDevice struct {
	*stoppingNetwork
	// share of the cast still reaches it while the network is down.
	share float64
}

func (d bufferingDevice) taken() time.Duration { return d.carried(d.share) }

func (d bufferingDevice) Transfer() Transfer {
	return Transfer{Bytes: int64(d.taken().Seconds() * weight), Last: time.Now()}
}

func (d bufferingDevice) Playback() Playback {
	return Playback{At: max(0, min(time.Since(d.start)-5*time.Second, d.taken())), Asked: time.Now()}
}

// A network that stops for the read too says nothing of the device's link, and the rate it would cost takes minutes to win back.
func TestOnlyALinkThatFallsShortByItselfLightensTheCast(t *testing.T) {
	for _, tt := range []struct {
		name string
		// readToo is the network down for the read as well.
		readToo bool
		length  time.Duration
		share   float64
		want    bool
	}{
		{"down for both", true, 22 * time.Second, 0.17, false},
		{"down for both for longer than a device is measured", true, 45 * time.Second, 0.17, false},
		{"down for both, with half still reaching the device", true, 45 * time.Second, 0.5, false},
		{"down for the device alone", false, 22 * time.Second, 0.17, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				network := &stoppingNetwork{start: time.Now(), from: 40 * time.Second, length: tt.length}
				dev := bufferingDevice{network, tt.share}
				w := newWeighing(network.start, dev, weight)
				w.made = func(up time.Duration) time.Duration {
					if tt.readToo {
						up = network.carried(0)
					}
					return up + 30*time.Second
				}
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
				defer cancel()
				asked := rateFixture(
					ctx,
					Monitor{
						Subject:    "the playing cast",
						Phase:      Playing,
						Producer:   w,
						Telemetry:  &w.pacedProducer,
						Served:     w,
						Audience:   dev,
						Player:     dev,
						Switchable: true,
					},
					w,
					nil,
				)
				if lightened := slices.ContainsFunc(asked, func(r rated) bool {
					return r.move == rateLightened
				}); lightened != tt.want {
					t.Errorf("asked %+v, want lightened %t", asked, tt.want)
				}
			})
		})
	}
}

// holdingDevice says nothing of its position, and took ten seconds more than the network carried since.
type holdingDevice struct{ *stoppingNetwork }

func (d holdingDevice) Transfer() Transfer {
	return Transfer{Bytes: int64((d.carried(0) + 10*time.Second).Seconds() * weight), Last: time.Now()}
}

// A device judged by its bytes alone falls short at the first seconds of an outage, well before it runs out of what it holds.
func TestAShortOutageOfTheWholeNetworkCostsNoQuality(t *testing.T) {
	for _, length := range []time.Duration{3 * time.Second, 5 * time.Second, 7 * time.Second, 9 * time.Second} {
		synctest.Test(t, func(t *testing.T) {
			network := &stoppingNetwork{start: time.Now(), from: 40 * time.Second, length: length}
			dev := holdingDevice{network}
			w := newWeighing(network.start, dev, weight)
			w.made = func(time.Duration) time.Duration { return network.carried(0) + 40*time.Second }
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			if asked := rateFixture(
				ctx,
				Monitor{
					Subject:    "the playing cast",
					Phase:      Playing,
					Producer:   w,
					Telemetry:  &w.pacedProducer,
					Served:     w,
					Audience:   dev,
					Switchable: true,
				},
				w,
				nil,
			); len(asked) != 0 {
				t.Errorf("a network down for %v had the cast changed: %+v", length, asked)
			}
		})
	}
}

// Only a delivery that can change while the device plays it is asked to.
func TestADeliveryThatCannotChangeIsLeftToPlay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		dev := &takingDevice{start: start, rate: weight / 2}
		w := newWeighing(start, dev, weight)
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
		defer cancel()
		if asked := rateFixture(
			ctx,
			Monitor{
				Subject:   "the playing cast",
				Phase:     Playing,
				Producer:  w,
				Telemetry: &w.pacedProducer,
				Served:    w,
				Audience:  dev,
			},
			w,
			nil,
		); len(asked) != 0 {
			t.Fatalf("asked %+v of a delivery that cannot change", asked)
		}
	})
}

// A link with room is asked for more once the cast ran well, never past the first rate, nor soon again for one it failed.
func TestACastThatRunsWellIsLiftedButNotBackToWhatTheLinkDroppedTooSoon(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		// A link carrying 2.4 Mbit/s of the 6.4 the cast weighs.
		dev := &takingDevice{start: start, rate: 300_000}
		w := newWeighing(start, dev, weight)
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
		defer cancel()
		asked := rateFixture(
			ctx,
			Monitor{
				Subject:    "the playing cast",
				Phase:      Playing,
				Producer:   w,
				Telemetry:  &w.pacedProducer,
				Served:     w,
				Audience:   dev,
				Switchable: true,
			},
			w,
			nil,
		)
		if len(asked) < 2 || asked[0].move != rateLightened {
			t.Fatalf("asked %+v, want a lighter cast first", asked)
		}
		lifted := slices.IndexFunc(asked, func(r rated) bool { return r.move == rateLifted })
		if lifted < 0 {
			t.Fatalf("asked %+v, want the cast lifted after it ran well", asked)
		}
		if gap := asked[lifted].after - asked[lifted-1].after; gap < liftAfter {
			t.Errorf("lifted %v after the last change, want at least %v", gap, liftAfter)
		}
		if asked[lifted].target <= asked[lifted-1].target {
			t.Errorf("lifted to %s from %s, want more", asked[lifted].target, asked[lifted-1].target)
		}
	})
}

// A switch the delivery cannot make leaves the cast as it is, and is tried again only after the device has been left alone a while.
func TestARefusedChangeIsNotTriedAgainAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		dev := &takingDevice{start: start, rate: weight / 2}
		w := newWeighing(start, dev, weight)
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
		defer cancel()
		asked := rateFixture(
			ctx,
			Monitor{
				Subject:    "the playing cast",
				Phase:      Playing,
				Producer:   w,
				Telemetry:  &w.pacedProducer,
				Served:     w,
				Audience:   dev,
				Switchable: true,
			},
			w,
			errors.New("no keyframe soon"),
		)
		if len(asked) < 2 {
			t.Fatalf("asked %+v, want it asked again after a while", asked)
		}
		if gap := asked[1].after - asked[0].after; gap < settle {
			t.Errorf("asked again after %v, want at least %v", gap, settle)
		}
	})
}

// A rate tried beyond what the link carries is given back as soon as the device falls short of it, and not tried again for a long while.
func TestAHeavierRateTheLinkCannotCarryIsGivenBackAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		// A link carrying 2.4 Mbit/s of the 6.4 the cast weighs.
		dev := &takingDevice{start: start, rate: 300_000}
		w := newWeighing(start, dev, weight)
		ctx, cancel := context.WithTimeout(t.Context(), 12*time.Minute)
		defer cancel()
		asked := rateFixture(
			ctx,
			Monitor{
				Subject:    "the playing cast",
				Phase:      Playing,
				Producer:   w,
				Telemetry:  &w.pacedProducer,
				Served:     w,
				Audience:   dev,
				Switchable: true,
			},
			w,
			nil,
		)
		given := slices.IndexFunc(asked[1:], func(r rated) bool { return r.move == rateGivenBack }) + 1
		if given < 2 {
			t.Fatalf("asked %+v, want a lift that fell short and was given back", asked)
		}
		if asked[given].target != asked[given-2].target {
			t.Errorf("given back to %s, want the %s it was lifted from", asked[given].target, asked[given-2].target)
		}
		if gap := asked[given].after - asked[given-1].after; gap > probeFor+2*pollInterval {
			t.Errorf("a rate the link could not carry was given back after %v, want within %v", gap, probeFor)
		}
		if asked[given].target >= asked[given-1].target {
			t.Errorf("given back to %s from %s, want less", asked[given].target, asked[given-1].target)
		}
		for _, r := range asked[given+1:] {
			if r.move == rateLifted && r.target >= asked[given-1].target && r.after-asked[given].after < 2*avoid {
				t.Errorf("the rate given back was tried again after %v: %+v", r.after-asked[given].after, r)
			}
		}
	})
}

// seekingDevice takes bytes at a fixed rate of a fetch that began at began, which a seek moves.
type seekingDevice struct {
	mu    sync.Mutex
	fetch Fetch
	since time.Time
	rate  float64
}

func (d *seekingDevice) Transfer() Transfer {
	d.mu.Lock()
	defer d.mu.Unlock()
	return Transfer{Bytes: int64(time.Since(d.since).Seconds() * d.rate), Last: time.Now(), Fetch: d.fetch}
}

func (d *seekingDevice) Playback() Playback {
	d.mu.Lock()
	defer d.mu.Unlock()
	return Playback{At: d.fetch.Began + time.Since(d.since), Asked: time.Now()}
}

func (d *seekingDevice) seek(to time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.fetch, d.since = d.fetch.Restart(to), time.Now()
}

// A device that asks for the stream from elsewhere is measured from there: what it took and played before says nothing of it now.
func TestADeviceThatSeeksIsMeasuredFromWhereItAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		dev := &seekingDevice{since: start, rate: weight}
		producer := &pacedProducer{done: make(chan struct{}), start: start, made: func(d time.Duration) time.Duration {
			return d + time.Minute
		}}
		o := Observe(Monitor{
			Subject:   "the playing cast",
			Phase:     Playing,
			Producer:  producer,
			Telemetry: producer,
			Audience:  dev,
			Player:    dev,
		})
		for range 40 {
			time.Sleep(time.Second)
			if _, err := o.read(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		before, _ := o.read(t.Context())
		if !before.intakeKnown || !before.headKnown {
			t.Fatalf("after 40s the device's intake and playhead are unknown: %+v", before)
		}

		dev.seek(20 * time.Minute)
		time.Sleep(time.Second)
		after, err := o.read(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if after.began != 20*time.Minute || after.intakeKnown || after.headKnown && after.head < 20*time.Minute ||
			after.played > 2*time.Second {
			t.Errorf(
				"right after the seek: began %v, intake known %t, head %v (known %t), played %v; want the measures started over at 20m",
				after.began, after.intakeKnown, after.head, after.headKnown, after.played,
			)
		}
		if got, _ := after.Reached(); got < 20*time.Minute || got > 20*time.Minute+2*time.Second {
			t.Errorf("reached %v right after the seek, want about 20m", got)
		}
		for range 10 {
			time.Sleep(time.Second)
			if _, err := o.read(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		if later, _ := o.read(t.Context()); !later.headKnown || later.head < 20*time.Minute+5*time.Second {
			t.Errorf(
				"10s after the seek the device's word is %v (known %t), want past 20m05s", later.head, later.headKnown,
			)
		}
	})
}

// pausingDevice plays from the start and says when its viewer holds it.
type pausingDevice struct {
	mu     sync.Mutex
	at     time.Duration
	since  time.Time
	held   Hold
	handed int64
}

func (d *pausingDevice) Transfer() Transfer {
	d.mu.Lock()
	defer d.mu.Unlock()
	return Transfer{Bytes: d.handed, Last: time.Now()}
}

func (d *pausingDevice) Playback() Playback {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := Playback{At: d.at, Asked: time.Now(), Stopped: d.held, Viewer: d.held.On()}
	if !p.Viewer {
		p.At += time.Since(d.since)
	}
	return p
}

func (d *pausingDevice) hold(on bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if on {
		d.at += time.Since(d.since)
	} else {
		d.since = time.Now()
	}
	d.held.Set(on, time.Now())
}

func TestAPauseBeforeTheFirstByteDoesNotMovePlaybackBackwards(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dev := &pausingDevice{since: time.Now()}
		o := Observe(Monitor{Phase: Playing, Audience: dev, Player: dev})
		dev.hold(true)
		time.Sleep(5 * time.Second)
		dev.handed = 1
		if h, err := o.read(t.Context()); err != nil || h.played != 0 {
			t.Fatalf("at the first byte: played %v, err %v, want zero", h.played, err)
		}
		time.Sleep(3 * time.Second)
		dev.hold(false)
		time.Sleep(2 * time.Second)
		if h, err := o.read(t.Context()); err != nil || h.played != 2*time.Second {
			t.Errorf("after resuming: played %v, err %v, want 2s", h.played, err)
		}
	})
}

// A device its viewer pauses is neither judged by its stopped playhead nor counted as playing while held.
func TestADevicesOwnPauseIsAHoldNotAStall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		dev := &pausingDevice{since: start, handed: 1 << 20}
		producer := &pacedProducer{done: make(chan struct{}), start: start, made: func(d time.Duration) time.Duration {
			return d + time.Minute
		}}
		o := Observe(Monitor{
			Subject:   "the playing cast",
			Phase:     Playing,
			Producer:  producer,
			Telemetry: producer,
			Audience:  dev,
			Player:    dev,
		})
		read := func() Vitals {
			h, err := o.read(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			return h
		}
		for range 40 {
			time.Sleep(time.Second)
			read()
		}
		before := read()
		dev.hold(true)
		for range 60 {
			time.Sleep(time.Second)
			if h := read(); h.paceKnown && h.pace < stallBelow {
				t.Fatalf("a device its viewer holds is judged by its pace %.2f", h.pace)
			}
		}
		held := read()
		if !held.viewerHeld || held.played != before.played {
			t.Errorf(
				"after a minute's hold by its viewer: held %t, played %v more; want held, the hold not counted as playing",
				held.viewerHeld, held.played-before.played,
			)
		}
		if held.held != 0 {
			t.Errorf("the viewer's hold counts %v as castor's, which would starve a cast it later holds", held.held)
		}
		if _, act, _ := judge(Playing, held); act == lighten {
			t.Error("a device its viewer holds is made lighter")
		}
	})
}

// A device that asks for the stream again from where it already began is measured afresh too.
func TestADeviceThatSeeksBackToWhereItBeganIsMeasuredAfresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		dev := &seekingDevice{since: start, rate: weight}
		producer := &pacedProducer{done: make(chan struct{}), start: start, made: func(d time.Duration) time.Duration {
			return d + time.Minute
		}}
		o := Observe(Monitor{
			Subject:   "the playing cast",
			Phase:     Playing,
			Producer:  producer,
			Telemetry: producer,
			Audience:  dev,
			Player:    dev,
		})
		for range 40 {
			time.Sleep(time.Second)
			if _, err := o.read(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		dev.seek(0)
		time.Sleep(time.Second)
		after, err := o.read(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if after.played > 2*time.Second || after.intakeKnown {
			t.Errorf(
				"right after seeking back to the start: played %v, intake known %t; want the measures started over",
				after.played, after.intakeKnown,
			)
		}
	})
}

// An encoder castor feeds is judged by what it makes, not by the read ahead of it.
func TestAnEncoderFedButMakingNothingIsWedged(t *testing.T) {
	for _, tt := range []struct {
		name string
		fed  bool
		// making is what the delivery makes as time passes.
		making func(time.Duration) media.Progress
		want   bool
	}{
		{"fed and silent", true, func(time.Duration) media.Progress {
			return media.Progress{Position: 30 * time.Second, Bytes: 1 << 20}
		}, true},
		{"held back by its device and silent", false, func(time.Duration) media.Progress {
			return media.Progress{Position: 30 * time.Second, Bytes: 1 << 20}
		}, false},
		{"fed and making", true, func(d time.Duration) media.Progress {
			return media.Progress{Position: d, Bytes: int64(d)}
		}, false},
		{"fed and making bytes between the keyframes its position is counted at", true,
			func(d time.Duration) media.Progress {
				return media.Progress{Position: 30 * time.Second, Bytes: int64(d)}
			}, false},
		{"fed and making media it states no bytes of", true, func(d time.Duration) media.Progress {
			return media.Progress{Position: d}
		}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				read := &pacedProducer{
					done:  make(chan struct{}),
					start: start,
					made: func(d time.Duration) time.Duration {
						return 2 * d
					},
				}
				delivery := makingFor{start: start, making: tt.making}
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
				defer cancel()
				err := watchFixture(ctx, Monitor{
					Subject: "the playing cast", Phase: Playing, Holdable: true,
					Producer: read, Telemetry: read, Served: delivery, Fed: func() bool { return tt.fed },
				})
				fault, wedged := errors.AsType[*Fault](err)
				if wedged = wedged && fault.Kind == Wedged; wedged != tt.want {
					t.Fatalf("Watch = %v, want wedged %t", err, tt.want)
				}
				if waited := time.Since(start); wedged && (waited <= Warmup || waited > Warmup+time.Second) {
					t.Errorf("wedged after %v, want just past the warmup", waited)
				}
			})
		})
	}
}

// makingFor is a delivery making what making says for the time since start.
type makingFor struct {
	start  time.Time
	making func(time.Duration) media.Progress
}

func (m makingFor) Progress() media.Progress { return m.making(time.Since(m.start)) }

func (makingFor) Err() error { return nil }

// aheadDevice takes a buffer more than it has played, and nothing while its viewer holds it.
type aheadDevice struct {
	pausingDevice
	rate float64
}

func (d *aheadDevice) Transfer() Transfer {
	return Transfer{Bytes: int64((d.Playback().At + 10*time.Second).Seconds() * d.rate), Last: time.Now()}
}

// A heavier rate is tried on a device that plays, so the time its viewer holds it proves nothing either way.
func TestATrialNeitherHoldsNorFailsWhileTheViewerHoldsTheDevice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		dev := &aheadDevice{since: start, rate: 500_000}
		w := newWeighing(start, dev, dev.rate)
		o := Observe(Monitor{
			Subject: "the playing cast", Phase: Playing,
			Producer: w, Telemetry: w, Served: w, Audience: dev, Player: dev,
			Switchable: true, Asked: 4_000_000,
		})
		if d, err := o.Next(t.Context()); d != ChangeRate || err != nil {
			t.Fatalf("decision = %v, %v, want a heavier rate asked", d, err)
		}
		if err := o.Rated(t.Context(), 0, nil); err != nil {
			t.Fatal(err)
		}
		watch := func(d time.Duration) {
			t.Helper()
			ctx, cancel := context.WithTimeout(t.Context(), d)
			defer cancel()
			if decision, err := o.Next(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("the watch asked for %v to %s, %v, want the trial left to run", decision, o.Target(), err)
			}
		}
		watch(settle + 5*time.Second)
		dev.hold(true)
		watch(5 * time.Minute)
		if !o.asked.onTrial() {
			t.Fatalf(
				"the rate is %s after five minutes held by the viewer, want it still on trial", o.asked.machine.State(),
			)
		}
		dev.hold(false)
		watch(probeFor)
		if !o.asked.machine.Is(rateProven) {
			t.Errorf("the rate is %s once the device played the trial out, want it proven", o.asked.machine.State())
		}
	})
}

// A Samsung asks for the stream again when its viewer presses Play, and the new read takes seconds to get ahead.
func TestADeviceThatSoughtIsHeldOnlyOnceItsNewReadHadTimeToGetAhead(t *testing.T) {
	for name, tc := range map[string]struct {
		pace  float64
		holds bool
	}{
		"a read that gets ahead in three seconds":  {pace: 3},
		"a read that never gets ahead of playback": {pace: 1, holds: true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				const sought = 30 * time.Second
				to := 29 * time.Minute
				seek := &askingDevice{heldDevice: &heldDevice{}, seekAt: start.Add(sought), fetch: Fetch{}.Restart(to)}
				producer := &pacedProducer{
					done:  make(chan struct{}),
					start: start,
					made: func(d time.Duration) time.Duration {
						if d < sought {
							return d + readCushion
						}
						return to + time.Second + time.Duration(tc.pace*float64(d-sought))
					},
				}
				ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
				defer cancel()
				go func() {
					<-ctx.Done()
					close(producer.done)
				}()
				_ = watchFixture(
					ctx,
					Monitor{
						Subject:   "the playing cast",
						Phase:     Playing,
						Producer:  producer,
						Telemetry: producer,
						Audience:  seek,
						Holdable:  true,
					},
					seek.heldDevice,
				)
				seek.mu.Lock()
				defer seek.mu.Unlock()
				if held := len(seek.holds) > 0; held != tc.holds {
					t.Errorf("held %t, want %t", held, tc.holds)
				}
			})
		})
	}
}

type replayAudience struct{ snapshot Transfer }

func (r *replayAudience) Transfer() Transfer { return r.snapshot }

func TestReplayKeepsMeasurementsOnlyForTheSameBuffer(t *testing.T) {
	now := time.Now()
	meter := newUptakeMeter(now)
	for i := 1; i <= 60; i++ {
		meter.weigh(now.Add(time.Duration(i)*time.Second), media.Progress{
			Bytes:    int64(i) * weight,
			Position: time.Duration(i) * time.Second,
		})
	}
	audience := &replayAudience{}
	audience.snapshot.Fetch = audience.snapshot.Fetch.Replay(40 * time.Second)
	m := Monitor{Audience: audience}
	if !meter.read(m, now.Add(time.Minute)).restarted || meter.mediaAt(45*weight) != 45*time.Second {
		t.Fatal("lost the position of bytes in the original buffer")
	}
	audience.snapshot.Fetch = audience.snapshot.Fetch.Restart(40 * time.Second)
	if !meter.read(m, now.Add(2*time.Minute)).restarted || len(meter.curve) != 0 || len(meter.weights) != 0 {
		t.Fatal("kept measurements from a replaced buffer")
	}
}

// A replay goes back behind what the device took, and a watch begun after the read ended saw only its last byte.
func TestWhatADeviceTookIsKnownAnywhereInTheBuffer(t *testing.T) {
	const minute = 60
	for name, seen := range map[string][]int{
		"the watch saw the buffer made": {1, 2, 3, 4, 5, 6, 7, 8, 9, 10},
		"the watch saw it only full":    {10},
	} {
		now := time.Now()
		meter := newUptakeMeter(now)
		audience := &replayAudience{}
		served := &servedSoFar{}
		m := Monitor{Audience: audience, Served: served}
		for i, minutes := range seen {
			served.progress = media.Progress{
				Bytes:    int64(minutes) * minute * weight,
				Position: time.Duration(minutes) * time.Minute,
			}
			audience.snapshot.Bytes = served.progress.Bytes
			meter.read(m, now.Add(time.Duration(i)*time.Second))
		}
		audience.snapshot.Fetch = audience.snapshot.Fetch.Replay(5 * time.Minute)
		audience.snapshot.Bytes = 5*minute*weight + 30*weight
		if took := meter.read(m, now.Add(time.Minute)).took; took != 5*time.Minute+30*time.Second {
			t.Errorf("%s: a device served 30s from 5m on took up to %v, want 5m30s", name, took)
		}
	}
}

func TestWhatADeviceTookIsKnownOnBothSidesOfAChangeOfRate(t *testing.T) {
	now := time.Now()
	meter := newUptakeMeter(now)
	meter.weigh(now, media.Progress{Bytes: 90 * weight, Position: 90 * time.Second})
	meter.rateChanged(20 * weight)
	meter.weigh(now.Add(time.Second), media.Progress{Bytes: 25 * weight, Position: 30 * time.Second})
	for bytes, want := range map[int64]time.Duration{
		15 * weight:   15 * time.Second,
		20 * weight:   20 * time.Second,
		22.5 * weight: 25 * time.Second,
	} {
		if got := meter.mediaAt(bytes); got != want {
			t.Errorf("%d bytes are %v of media, want %v", bytes, got, want)
		}
	}
}

type servedSoFar struct {
	Telemetry
	progress media.Progress
}

func (s *servedSoFar) Progress() media.Progress { return s.progress }
