package execute

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// settling is a delivery the device took whole once, and is still taking after a seek.
type settling struct {
	fakeMechanism
	settles atomic.Int32
}

func (m *settling) Wait(ctx context.Context, _ <-chan struct{}) error {
	if m.settles.Add(1) == 1 {
		return nil
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestADeviceThatTookTheWholeStreamPlaysItOutBeforeTheCastEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := took(t, over)
		p.dev = observedDevice{wait: func(context.Context) error { time.Sleep(time.Minute); return nil }}
		began := time.Now()
		if err := superviseFixture(t.Context(), p.dev, p.delivery(), feed{buffered: p.buf}); err != nil {
			t.Fatal(err)
		}
		if waited := time.Since(began); waited != time.Minute {
			t.Errorf("the cast ended after %v, want the device saying it ended", waited)
		}
	})
}

func TestADeviceThatNeverSaysItEndedIsLetGoOnceWhatItHeldHasPlayed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := took(t, over)
		began := time.Now()
		if err := superviseFixture(t.Context(), p.dev, p.delivery(), feed{buffered: p.buf}); err != nil {
			t.Fatal(err)
		}
		if waited := time.Since(began); waited < drainMost {
			t.Errorf("the cast ended after %v, want the drain to elapse after %v", waited, drainMost+drainGrace)
		}
	})
}

// heldDevice is a device its viewer holds until a time, at the start of what it took.
type heldDevice struct {
	observedDevice
	until time.Time
}

func (h heldDevice) Position(context.Context) (time.Duration, bool, bool) {
	return 0, time.Now().Before(h.until), true
}

func TestADeviceItsViewerHoldsIsNotLetGoWhileHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := took(t, over)
		d := delivery{sink: p.mech, output: p.buf.reader}
		dev := heldDevice{wait: blocking, until: time.Now().Add(time.Hour)}
		began := time.Now()
		if err := superviseFixture(t.Context(), dev, d, feed{buffered: p.buf}); err != nil {
			t.Fatal(err)
		}
		if waited := time.Since(began); waited < time.Hour {
			t.Errorf("the cast ended after %v, want the drain to outlast the viewer's hour-long pause", waited)
		}
	})
}

func TestASeekWhileTheDevicePlaysOutBringsTheCastBackToPlaying(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := took(t, over)
		seeks := unsought()
		d := delivery{sink: &settling{}, output: p.buf.reader, seeks: seeks}
		// Well past what the device held when it first took the whole stream.
		const played = drainMost + drainGrace + 2*time.Minute
		p.dev = observedDevice{wait: func(ctx context.Context) error {
			select {
			case <-time.After(played):
			case <-ctx.Done():
			}
			return nil
		}}
		began := time.Now()
		time.AfterFunc(time.Minute, func() { serveSeek(seeks) })
		if err := superviseFixture(t.Context(), p.dev, d, feed{buffered: p.buf}); err != nil {
			// The read never ended, so a device that took all it made is starved.
			if fault, ok := errors.AsType[*health.Fault](err); !ok || fault.Kind != health.Starved {
				t.Fatal(err)
			}
		}
		if waited := time.Since(began); waited != played {
			t.Errorf(
				"the cast ended after %v, want the device's own end at %v, not the drain the seek called off", waited,
				played,
			)
		}
	})
}

// resumedDevice is held until a time, then plays on from the start of what it took.
type resumedDevice struct {
	observedDevice
	until time.Time
}

func (r resumedDevice) Position(context.Context) (time.Duration, bool, bool) {
	if now := time.Now(); now.Before(r.until) {
		return 0, true, true
	}
	return time.Since(r.until), false, true
}

// madeUpTo is a delivery that made a set length of media.
type madeUpTo struct {
	producer
	length time.Duration
}

func (m madeUpTo) Progress() media.Progress { return media.Progress{Position: m.length} }

func TestADeviceResumedAfterAPauseIsLetGoOnlyOnceItPlayedWhatItHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := took(t, over)
		held := 2 * time.Minute
		d := delivery{sink: p.mech, output: madeUpTo{producer: p.buf.reader, length: held}}
		// Resumed a second before the drain's third look, as a viewer would at any time.
		resumed := time.Now().Add(3*(held+drainGrace) - time.Second)
		dev := resumedDevice{wait: blocking, until: resumed}
		if err := superviseFixture(t.Context(), dev, d, feed{buffered: p.buf}); err != nil {
			t.Fatal(err)
		}
		if time.Now().Before(resumed.Add(held)) {
			t.Errorf(
				"the cast ended %v after the resume, want it to play the %v it held first", time.Since(resumed), held,
			)
		}
	})
}

// castorHeld is a device castor paused while its read lagged, still paused until resumed.
type castorHeld struct {
	observedDevice
	resumed atomic.Bool
}

func (h *castorHeld) Resume(context.Context) error {
	h.resumed.Store(true)
	return nil
}

func (h *castorHeld) Position(context.Context) (time.Duration, bool, bool) {
	return 0, !h.resumed.Load(), true
}

func TestADeviceCastorHeldPlaysOutOnceTheWholeStreamWasTaken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := took(t, over)
		d := delivery{sink: p.mech, output: madeUpTo{producer: p.buf.reader, length: time.Minute}}
		dev := &castorHeld{wait: blocking}
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		err := superviseFixture(ctx, dev, d, feed{buffered: p.buf})
		if !dev.resumed.Load() || err != nil {
			t.Errorf(
				"the cast ended on %v with the device resumed %v, want castor's hold lifted and the drain to elapse",
				err, dev.resumed.Load(),
			)
		}
	})
}

func TestRepeatedSeeksReleaseWhatTheyReplace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var waiting atomic.Int64
		p := took(t, func(ctx context.Context) error {
			waiting.Add(1)
			defer waiting.Add(-1)
			<-ctx.Done()
			return ctx.Err()
		})
		seeks := unsought()
		d := delivery{sink: p.mech, output: p.buf.reader, seeks: seeks}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- superviseFixture(ctx, p.dev, d, feed{buffered: p.buf}) }()
		for range 100 {
			serveSeek(seeks)
			synctest.Wait()
		}
		synctest.Wait()
		if n := waiting.Load(); n != 1 {
			t.Errorf("%d settlements still wait after seeking, want the last delivery's alone", n)
		}
		cancel()
		<-done
	})
}

type blockedProducer struct {
	producer
	release chan struct{}
}

func (p blockedProducer) Done() <-chan struct{} {
	<-p.release
	return nil
}

func TestSettlementJoinsTheProducerWatchBeforeRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := took(t, blocking)
		blocked := blockedProducer{producer: p.buf.reader, release: make(chan struct{})}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			_ = superviseFixture(ctx, p.dev, delivery{sink: p.mech, output: blocked}, feed{})
			close(done)
		}()
		synctest.Wait()
		cancel()
		synctest.Wait()
		select {
		case <-done:
			t.Error("attempt released while settlement still held the producer")
		default:
		}
		close(blocked.release)
		<-done
	})
}

func TestCustomCancellationCauseDoesNotBecomeACleanupFailure(t *testing.T) {
	for _, cleanupFails := range []bool{false, true} {
		t.Run(fmt.Sprint(cleanupFails), func(t *testing.T) {
			stopped := errors.New("cast stopped")
			ctx, cancel := context.WithCancelCause(t.Context())
			cancel(stopped)
			l := newLifetime(ctx)
			var cleanup error
			if cleanupFails {
				cleanup = errors.New("storage close failed")
			}
			l.scope.Worker(nil, func() error {
				return errors.Join(fmt.Errorf("worker: %w", context.Cause(l.ctx)), cleanup)
			})
			_, err := Cast{}.perform(l, recovery.Attempt{})
			err = l.end(err)
			interrupted, ok := errors.AsType[*recovery.Interrupted](err)
			if !ok || !errors.Is(interrupted.Cause, stopped) {
				t.Fatalf("lost cancellation cause: %v", err)
			}
			if cleanup == nil && interrupted.Failure != nil {
				t.Fatalf("clean stop became a failure: %v", interrupted.Failure)
			}
			if cleanup != nil && !errors.Is(interrupted.Failure, cleanup) {
				t.Fatalf("lost real cleanup failure: %v", interrupted.Failure)
			}
		})
	}
}

type bufferedDevice struct {
	observedDevice
	start   time.Time
	missing int
	polls   int
}

func (d *bufferedDevice) Position(context.Context) (time.Duration, bool, bool) {
	d.polls++
	if d.polls == d.missing {
		return 0, false, false
	}
	return time.Since(d.start), false, true
}

func TestDrainingWhilePlaybackAdvances(t *testing.T) {
	for _, tt := range []struct {
		name    string
		missing int
	}{
		{"continuous", 0}, {"initial position unavailable", 1}, {"one missed update", 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := took(t, over)
				const length = 12 * time.Minute
				d := delivery{sink: p.mech, output: madeUpTo{producer: p.buf.reader, length: length}}
				dev := &bufferedDevice{start: time.Now(), missing: tt.missing}
				dev.wait = func(ctx context.Context) error {
					select {
					case <-time.After(length):
					case <-ctx.Done():
					}
					return nil
				}
				if err := superviseFixture(t.Context(), dev, d, feed{buffered: p.buf}); err != nil {
					t.Fatal(err)
				}
				if elapsed := time.Since(dev.start); elapsed != length {
					t.Errorf("ended after %v, want the device's end at %v", elapsed, length)
				}
			})
		})
	}
}
