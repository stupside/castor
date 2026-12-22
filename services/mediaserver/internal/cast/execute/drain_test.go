package execute

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/attempt"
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
		c := newCoordinator(t.Context(), Cast{Device: observedDevice{wait: blocking}}, recovery.Attempt{})
		reachAttemptState(t, c, attempt.PlayingBack)
		played := make(chan struct{})
		c.launch(attempt.DeliverySettled, func() error { return nil })
		c.launch(attempt.PlaybackEnded, func() error {
			select {
			case <-played:
			case <-c.ctx.Done():
			}
			return nil
		})
		go func() {
			synctest.Wait()
			if !c.machine.Is(attempt.Draining) {
				t.Errorf("the attempt is %s once the device took the whole stream, want draining", c.machine.State())
			}
			close(played)
		}()
		c.loop()
		if _, err := c.finish(); err != nil {
			t.Fatal(err)
		}
		if c.terminal == nil || c.terminal.event != attempt.PlaybackEnded {
			t.Errorf("the cast ended on %v, want the device saying it ended", c.terminal)
		}
	})
}

func TestADeviceThatNeverSaysItEndedIsLetGoOnceWhatItHeldHasPlayed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCoordinator(t.Context(), Cast{Device: observedDevice{wait: blocking}}, recovery.Attempt{})
		reachAttemptState(t, c, attempt.PlayingBack)
		c.launch(attempt.DeliverySettled, func() error { return nil })
		c.launch(attempt.PlaybackEnded, func() error { <-c.ctx.Done(); return nil })
		began := time.Now()
		c.loop()
		if _, err := c.finish(); err != nil {
			t.Fatal(err)
		}
		if waited := time.Since(began); c.terminal == nil || c.terminal.event != attempt.DrainElapsed || waited < drainMost {
			t.Errorf("the cast ended on %v after %v, want the drain to elapse after %v", c.terminal, waited, drainMost+drainGrace)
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
		c := newCoordinator(t.Context(), Cast{Device: heldDevice{observedDevice: observedDevice{wait: blocking}, until: time.Now().Add(time.Hour)}}, recovery.Attempt{})
		c.ready = &readyPresentation{route: &d, feed: feed{buffered: p.buf}}
		reachAttemptState(t, c, attempt.PlayingBack)
		c.launch(attempt.DeliverySettled, func() error { return nil })
		c.launch(attempt.PlaybackEnded, func() error { <-c.ctx.Done(); return nil })
		began := time.Now()
		c.loop()
		if _, err := c.finish(); err != nil {
			t.Fatal(err)
		}
		if waited := time.Since(began); c.terminal == nil || c.terminal.event != attempt.DrainElapsed || waited < time.Hour {
			t.Errorf("the cast ended on %v after %v, want the drain to outlast the viewer's hour-long pause", c.terminal, waited)
		}
	})
}

func TestASeekWhileTheDevicePlaysOutBringsTheCastBackToPlaying(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := took(t, over)
		sought := make(chan struct{}, 1)
		mech := &settling{}
		d := delivery{sink: mech, output: p.buf.reader, sought: sought}
		c := newCoordinator(t.Context(), Cast{Device: p.dev}, recovery.Attempt{})
		c.ready = &readyPresentation{route: &d, feed: feed{buffered: p.buf}}
		reachAttemptState(t, c, attempt.PlayingBack)
		played := make(chan struct{})
		c.launch(attempt.PlaybackEnded, func() error {
			select {
			case <-played:
			case <-c.ctx.Done():
			}
			return nil
		})
		c.watchProduction()
		c.settle(&d)
		c.watchSeeks(&d)
		go func() {
			synctest.Wait()
			if !c.machine.Is(attempt.Draining) {
				t.Errorf("the attempt is %s once the device took the whole stream, want draining", c.machine.State())
			}
			sought <- struct{}{}
			synctest.Wait()
			if !c.machine.Is(attempt.PlayingBack) {
				t.Errorf("the attempt is %s after the device asked for the stream from elsewhere, want playing", c.machine.State())
			}
			// Well past what the device held when it first took the whole stream.
			time.Sleep(drainMost + drainGrace + time.Minute)
			close(played)
		}()
		c.loop()
		if _, err := c.finish(); err != nil {
			t.Fatal(err)
		}
		if c.terminal == nil || c.terminal.event != attempt.PlaybackEnded {
			t.Errorf("the cast ended on %v, want the device saying it ended, not the drain the seek called off", c.terminal)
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
		c := newCoordinator(t.Context(), Cast{Device: resumedDevice{observedDevice: observedDevice{wait: blocking}, until: resumed}}, recovery.Attempt{})
		c.ready = &readyPresentation{route: &d, feed: feed{buffered: p.buf}}
		reachAttemptState(t, c, attempt.PlayingBack)
		c.launch(attempt.DeliverySettled, func() error { return nil })
		c.launch(attempt.PlaybackEnded, func() error { <-c.ctx.Done(); return nil })
		c.loop()
		if _, err := c.finish(); err != nil {
			t.Fatal(err)
		}
		if c.terminal == nil || c.terminal.event != attempt.DrainElapsed || time.Now().Before(resumed.Add(held)) {
			t.Errorf("the cast ended on %v at %v after the resume, want it to play the %v it held first", c.terminal, time.Since(resumed), held)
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
		c := newCoordinator(ctx, Cast{Device: dev}, recovery.Attempt{})
		c.ready = &readyPresentation{route: &d, feed: feed{buffered: p.buf}}
		reachAttemptState(t, c, attempt.PlayingBack)
		c.launch(attempt.DeliverySettled, func() error { return nil })
		c.launch(attempt.PlaybackEnded, func() error { <-c.ctx.Done(); return nil })
		c.loop()
		_, _ = c.finish()
		if !dev.resumed.Load() || c.terminal == nil || c.terminal.event != attempt.DrainElapsed {
			t.Errorf("the cast ended on %v with the device resumed %v, want castor's hold lifted and the drain to elapse", c.terminal, dev.resumed.Load())
		}
	})
}

func TestRepeatedSeeksReleaseCompletedWatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := took(t, blocking)
		sought := make(chan struct{})
		d := delivery{sink: p.mech, output: p.buf.reader, sought: sought}
		c := newCoordinator(t.Context(), Cast{Device: p.dev}, recovery.Attempt{})
		c.ready = &readyPresentation{route: &d, feed: feed{buffered: p.buf}}
		reachAttemptState(t, c, attempt.PlayingBack)
		c.watchProduction()
		c.observePlayback()
		done := make(chan error, 1)
		go func() { c.loop(); _, err := c.finish(); done <- err }()
		synctest.Wait()
		initial := len(c.operations)
		for range 100 {
			sought <- struct{}{}
			synctest.Wait()
		}
		if n := len(c.operations); n > 2*initial {
			t.Errorf("retained %d operations after seeking with %d initial watches", n, initial)
		}
		c.stop(nil)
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
		c := newCoordinator(t.Context(), Cast{}, recovery.Attempt{})
		reachAttemptState(t, c, attempt.Stopping)
		c.playing.made = c.ctx
		p := blockedProducer{release: make(chan struct{})}
		c.settle(&delivery{sink: &fakeMechanism{wait: blocking}, output: p})
		synctest.Wait()
		done := make(chan struct{})
		go func() { _, _ = c.finish(); close(done) }()
		synctest.Wait()
		select {
		case <-done:
			t.Error("attempt released while settlement still held the producer")
		default:
		}
		close(p.release)
		<-done
	})
}

func TestCustomCancellationCauseDoesNotBecomeACleanupFailure(t *testing.T) {
	for _, cleanupFails := range []bool{false, true} {
		t.Run(fmt.Sprint(cleanupFails), func(t *testing.T) {
			stopped := errors.New("cast stopped")
			ctx, cancel := context.WithCancelCause(t.Context())
			cancel(stopped)
			c := newCoordinator(ctx, Cast{}, recovery.Attempt{})
			var cleanup error
			if cleanupFails {
				cleanup = errors.New("storage close failed")
			}
			c.scope.Worker(nil, func() error {
				return errors.Join(fmt.Errorf("worker: %w", context.Cause(c.ctx)), cleanup)
			})
			_, err := c.run()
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
				dev := &bufferedDevice{wait: blocking, start: time.Now(), missing: tt.missing}
				c := newCoordinator(t.Context(), Cast{Device: dev}, recovery.Attempt{})
				c.ready = &readyPresentation{route: &d, feed: feed{buffered: p.buf}}
				reachAttemptState(t, c, attempt.PlayingBack)
				c.launch(attempt.DeliverySettled, func() error { return nil })
				c.launch(attempt.PlaybackEnded, func() error {
					select {
					case <-time.After(length):
					case <-c.ctx.Done():
					}
					return nil
				})
				c.loop()
				if _, err := c.finish(); err != nil {
					t.Fatal(err)
				}
				if elapsed := time.Since(dev.start); elapsed != length || c.terminal.event != attempt.PlaybackEnded {
					t.Errorf("ended after %v, want the device's end at %v", elapsed, length)
				}
			})
		})
	}
}
