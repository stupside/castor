package lend

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// anHourServed is a stream castor makes, handed from a minute in to a device whose requests asked hears.
func anHourServed(asked *playback.SeekConfirmation) playback.Request {
	return playback.Request{
		URL:    fromAMinuteIn.URL,
		Stream: playback.Progressive(media.MPEGTS, playback.Finite(time.Hour), true),
		Begins: time.Minute,
		Seeks:  asked,
	}
}

func TestADeviceSeeksWithinItsStreamByAskingForItFromThere(t *testing.T) {
	for name, tt := range map[string]struct {
		refuses, asks bool
		answers       time.Duration
		want          bool
	}{
		"it asks for the stream there":           {asks: true, want: true},
		"it answers only once it plays again":    {asks: true, answers: 2 * seekWait, want: true},
		"it takes the seek and asks for nothing": {},
		"it refuses the seek":                    {refuses: true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				asked := new(playback.SeekConfirmation)
				r := &remote{}
				d := r.device(t, 0)
				if !tt.refuses {
					r.sought = func() {
						asked.Requested(0)
						if tt.asks {
							asked.Requested(30 * time.Minute)
						}
						time.Sleep(tt.answers)
					}
				}
				ctx := t.Context()
				_ = d.Play(ctx, anHourServed(asked))
				// What the device asked for before the seek says nothing of it.
				asked.Requested(30 * time.Minute)
				began := time.Now()
				if got := d.Seek(ctx, 31*time.Minute); got != tt.want {
					t.Errorf("Seek = %v, want %v", got, tt.want)
				}
				if took := time.Since(began); took > seekWait+askWait {
					t.Errorf("the seek took %v, want no more than %v", took, seekWait+askWait)
				}
				if want := []string{"play", "seek 30m0s"}; !slices.Equal(r.presses, want) {
					t.Errorf("the device was pressed %v, want %v", r.presses, want)
				}
				if !tt.want {
					if len(r.heard) != 0 {
						t.Error("reported an unconfirmed seek")
					}
					return
				}
				if head := r.heard[len(r.heard)-1].head; head.GetPosition().AsDuration() != 31*time.Minute {
					t.Errorf("playhead %v, want 31m into the whole media", head)
				}
				// The device's answer outlives the seek castor gave up on.
				time.Sleep(3 * seekWait)
			})
		})
	}
}

func TestADeviceIsNotAskedToSeekOutsideItsStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{sought: func() {}}
		d := r.device(t, 0)
		ctx := t.Context()
		asked := new(playback.SeekConfirmation)
		if d.Seek(ctx, 2*time.Minute) {
			t.Error("a device handed no stream made a seek")
		}
		_ = d.Play(ctx, anHourServed(asked))
		for _, at := range []time.Duration{30 * time.Second, 61 * time.Minute} {
			if d.Seek(ctx, at) {
				t.Errorf("a device handed 1m to 1h1m made a seek to %v", at)
			}
		}
		_ = d.Play(ctx, anHourServed(nil))
		if d.Seek(ctx, 31*time.Minute) {
			t.Error("a device not told that it may ask for a position made a seek")
		}
		if want := []string{"play", "play"}; !slices.Equal(r.presses, want) {
			t.Errorf("the device was pressed %v, want %v", r.presses, want)
		}
	})
}

func TestOnlyADeviceThatAsksForItsStreamIsStoppedBeforeCastorTakesItAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for asked, want := range map[*playback.SeekConfirmation][]string{
			new(playback.SeekConfirmation): {"play", "stop"},
			nil:                            {"play"},
		} {
			r := &remote{}
			d := r.device(t, 0)
			ctx := t.Context()
			_ = d.Play(ctx, anHourServed(asked))
			d.Leave(ctx)
			d.Leave(ctx)
			if !slices.Equal(r.presses, want) {
				t.Errorf("the device was pressed %v, want %v", r.presses, want)
			}
		}
	})
}

// The health watch reads the device's playback every few hundred milliseconds, and would take a wait for a stall.
func TestADeviceSlowToObeyIsStillReadMeanwhile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{sought: func() { time.Sleep(seekWait) }}
		d := r.device(t, 30*time.Second)
		ctx := t.Context()
		_ = d.Play(ctx, anHourServed(new(playback.SeekConfirmation)))
		d.Position(ctx)
		seeking := make(chan bool, 1)
		go func() { seeking <- d.Seek(ctx, 31*time.Minute) }()
		synctest.Wait()

		began := time.Now()
		if said := d.Playback(); said.At != 30*time.Second || time.Since(began) != 0 {
			t.Errorf("read %v after %v, want the 30s it last said, at once", said.At, time.Since(began))
		}
		giving, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if err := d.Hold(giving, Viewer, true); !errors.Is(err, context.DeadlineExceeded) ||
			time.Since(began) != time.Second {
			t.Errorf(
				"a press waiting its turn ended with %v after %v, want its caller's own second", err, time.Since(began),
			)
		}
		<-seeking
	})
}
