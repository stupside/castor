package lend

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
	castorv1 "github.com/stupside/castor/gen/castor/v1"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// heard is what the device told its cast of how it plays.
type heard struct {
	paused bool
	head   *castorv1.Playhead
}

// remote is a device that says it plays at, paused when its own remote paused it, and records every press it takes.
type remote struct {
	presses     []string
	plays       []*mediav1.DeviceCommand_Play
	heard       []heard
	paused      bool
	refusePause bool
	sought      func()
	// pressTakes is how long it takes to answer a Pause.
	pressTakes time.Duration
	// late, where set, holds where the device says it plays until it is closed.
	late chan struct{}
}

func (r *remote) device(t *testing.T, at time.Duration) *Device {
	t.Helper()
	l, sent := attached(t)
	t.Cleanup(l.Leave)
	go func() {
		for {
			var cmd *mediav1.DeviceCommand
			select {
			case cmd = <-sent:
			case <-l.Done():
				return
			}
			call := cmd.GetCall()
			answer := &mediav1.AnswerRequest{
				CommandId: call.GetId(),
				Answer:    &mediav1.AnswerRequest_Done_{Done: &mediav1.AnswerRequest_Done{}},
			}
			switch op := call.GetOperation().(type) {
			case *mediav1.DeviceCommand_Call_Play:
				r.presses = append(r.presses, "play")
				r.plays = append(r.plays, op.Play)
			case *mediav1.DeviceCommand_Call_Pause:
				r.presses = append(r.presses, "pause")
				time.Sleep(r.pressTakes)
				if r.refusePause {
					answer.Answer = &mediav1.AnswerRequest_Error{
						Error: &mediav1.DeviceError{Error: &mediav1.DeviceError_Message{Message: "busy"}},
					}
				} else {
					r.paused = true
				}
			case *mediav1.DeviceCommand_Call_Resume:
				r.paused = false
				r.presses = append(r.presses, "resume")
			case *mediav1.DeviceCommand_Call_Stop:
				r.presses = append(r.presses, "stop")
			case *mediav1.DeviceCommand_Call_Seek:
				r.presses = append(r.presses, "seek "+op.Seek.GetPosition().AsDuration().String())
				if r.sought == nil {
					answer.Answer = &mediav1.AnswerRequest_Error{
						Error: &mediav1.DeviceError{Error: &mediav1.DeviceError_Message{Message: "UPnPError 701"}},
					}
				} else {
					r.sought()
				}
			case *mediav1.DeviceCommand_Call_Position:
				answer.Answer = &mediav1.AnswerRequest_Position_{
					Position: &mediav1.AnswerRequest_Position{At: durationpb.New(at), Paused: r.paused},
				}
				if late := r.late; late != nil {
					go func() { <-late; l.Answer(answer) }()
					continue
				}
			}
			l.Answer(answer)
		}
	}()
	return NewDevice(l, media.Capabilities{}, func() {}, func(paused bool, head *castorv1.Playhead) {
		r.heard = append(r.heard, heard{paused, head})
	})
}

// fromAMinuteIn is ninety minutes of the media handed from a minute in.
var fromAMinuteIn = playback.Request{
	URL:    &url.URL{Scheme: "http", Host: "castor"},
	Stream: playback.Source{Timeline: playback.Finite(90 * time.Minute)},
	Begins: time.Minute,
}

func TestTheDevicePlaysOnlyOnceNeitherTheViewerNorCastorHoldsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{}
		d := r.device(t, 0)
		ctx := t.Context()
		for _, err := range []error{
			d.Play(ctx, fromAMinuteIn),
			d.Hold(ctx, Viewer, true),
			d.Resume(ctx),
			d.Pause(ctx),
			d.Hold(ctx, Viewer, false),
			d.Hold(ctx, Viewer, false),
			d.Resume(ctx),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
		if want := []string{"play", "pause", "resume"}; !slices.Equal(r.presses, want) {
			t.Errorf("the device was pressed %v, want %v", r.presses, want)
		}
	})
}

func TestACanceledPauseDoesNotKeepTheDeviceHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{}
		d := r.device(t, 0)
		if err := d.Play(t.Context(), fromAMinuteIn); err != nil {
			t.Fatal(err)
		}
		if err := d.Pause(t.Context()); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := d.Hold(ctx, Viewer, true); !errors.Is(err, context.Canceled) {
			t.Errorf("canceled pause = %v", err)
		}
		if err := d.Resume(t.Context()); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(r.presses, []string{"play", "pause", "resume"}) {
			t.Errorf("device stayed paused after Castor resumed: %v", r.presses)
		}
	})
}

func TestANewStreamPlaysWhateverPauseCameBefore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{}
		d := r.device(t, 0)
		ctx := t.Context()
		if err := d.Hold(ctx, Viewer, true); !errors.Is(err, ErrNotPlaying) {
			t.Errorf("holding a device handed nothing yet: %v, want %v", err, ErrNotPlaying)
		}
		_ = d.Play(ctx, fromAMinuteIn)
		_ = d.Hold(ctx, Viewer, true)
		_ = d.Play(ctx, fromAMinuteIn)
		_ = d.Hold(ctx, Viewer, true)
		if want := []string{"play", "pause", "play", "pause"}; !slices.Equal(r.presses, want) {
			t.Errorf("the device was pressed %v, want %v", r.presses, want)
		}
	})
}

func TestAPauseIsHeardBeforeAnyPositionAndThePlayheadIsInTheWholeMedia(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{}
		d := r.device(t, 30*time.Second)
		ctx := t.Context()
		d.Position(ctx)
		_ = d.Play(ctx, fromAMinuteIn)
		_ = d.Hold(ctx, Viewer, true)
		d.Position(ctx)
		if len(r.heard) != 2 || !r.heard[0].paused || r.heard[0].head != nil {
			t.Fatalf(
				"heard %+v, want the pause without a playhead, then one: nothing before the device took a stream",
				r.heard,
			)
		}
		if last := r.heard[1]; last.head.GetPosition().AsDuration() != 90*time.Second ||
			last.head.GetDuration().AsDuration() != 91*time.Minute || !last.paused {
			t.Errorf("heard %+v, want 1m30s into 1h31m, paused by the viewer", last)
		}
	})
}

func TestFollowPollsOneIntervalAfterAnIndependentReading(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{}
		d := r.device(t, 30*time.Second)
		published := func() int {
			d.mu.Lock()
			defer d.mu.Unlock()
			return len(r.heard)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		if err := d.Play(ctx, fromAMinuteIn); err != nil {
			t.Fatal(err)
		}
		go d.Follow(ctx)
		synctest.Wait()
		time.Sleep(headEvery / 2)
		if _, _, ok := d.Position(ctx); !ok {
			t.Fatal("independent position reading failed")
		}
		time.Sleep(headEvery / 2)
		synctest.Wait()
		if got := published(); got != 1 {
			t.Fatalf("position reports before the interval elapsed = %d, want 1", got)
		}
		time.Sleep(headEvery / 2)
		synctest.Wait()
		if got := published(); got != 2 {
			t.Fatalf("position reports one interval after the independent reading = %d, want 2", got)
		}
	})
}

func TestAPlaylistTellsTheDeviceWhatItIsCutInto(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{}
		d := r.device(t, 0)
		if err := d.Play(t.Context(), playback.Request{
			URL:    &url.URL{Scheme: "http", Host: "castor"},
			Stream: playback.Playlist{Segments: media.MP4},
		}); err != nil {
			t.Fatal(err)
		}
		if got := r.plays[0].GetPlaylist().GetSegments(); got != mediav1.DeviceCommand_Play_Playlist_CONTAINER_MP4 {
			t.Errorf("segments = %v, want MP4", got)
		}
	})
}

func TestAStreamTellsTheDeviceWhetherItEndsAndHowLong(t *testing.T) {
	told := func(p *mediav1.DeviceCommand_Play) (live bool, length time.Duration) {
		live = p.GetSource().GetLive() != nil || p.GetProgressive().GetLive() != nil || p.GetPlaylist().GetLive() != nil
		length = cmp.Or(
			p.GetSource().GetDuration(), p.GetProgressive().GetRuntime().GetDuration(), p.GetPlaylist().GetDuration(),
		).AsDuration()
		return live, length
	}
	for _, tt := range []struct {
		name   string
		stream playback.Stream
		live   bool
		length time.Duration
	}{
		{name: "a source of an hour", stream: playback.Source{Timeline: playback.Finite(time.Hour)}, length: time.Hour},
		{name: "a live source", stream: playback.Source{Timeline: playback.Live()}, live: true},
		{name: "a source that declared none", stream: playback.Source{}},
		{
			name:   "a served stream of an hour",
			stream: playback.Served{Timeline: playback.Finite(time.Hour)},
			length: time.Hour,
		},
		{name: "a live served stream", stream: playback.Served{Timeline: playback.Live()}, live: true},
		{name: "a served stream that declared none", stream: playback.Served{}},
		{
			name:   "a playlist of an hour",
			stream: playback.Playlist{Timeline: playback.Finite(time.Hour), Segments: media.MP4},
			length: time.Hour,
		},
		{
			name:   "a live playlist",
			stream: playback.Playlist{Timeline: playback.Live(), Segments: media.MP4},
			live:   true,
		},
		{name: "a playlist that declared none", stream: playback.Playlist{Segments: media.MP4}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := &remote{}
				d := r.device(t, 0)
				if err := d.Play(t.Context(), playback.Request{
					URL:    &url.URL{Scheme: "http", Host: "castor"},
					Stream: tt.stream,
				}); err != nil {
					t.Fatal(err)
				}
				if live, length := told(r.plays[0]); live != tt.live || length != tt.length {
					t.Errorf(
						"the device was told live=%v and length %v, want live=%v and length %v", live, length, tt.live,
						tt.length,
					)
				}
			})
		})
	}
}

func TestTheViewerResumesADeviceItsOwnRemotePaused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{paused: true}
		d := r.device(t, 0)
		ctx := t.Context()
		_ = d.Play(ctx, fromAMinuteIn)
		d.Position(ctx)
		if err := d.Hold(ctx, Viewer, false); err != nil {
			t.Fatal(err)
		}
		_ = d.Hold(ctx, Viewer, true)
		_ = d.Hold(ctx, Viewer, true)
		if want := []string{"play", "resume", "pause"}; !slices.Equal(r.presses, want) {
			t.Errorf(
				"the device was pressed %v, want %v: resumed though no holder paused it, and paused once however often asked",
				r.presses, want,
			)
		}
		if last := r.heard[len(r.heard)-1]; !last.paused {
			t.Errorf("heard %+v, want paused", last)
		}
		r.paused = false
		_ = d.Hold(ctx, Viewer, false)
		if last := r.heard[len(r.heard)-1]; last.paused {
			t.Errorf("heard %+v after the viewer resumed, want playing", last)
		}
	})
}

func TestWhatTheDeviceSaidBeforeAPressOrAStreamIsDropped(t *testing.T) {
	for _, change := range []string{"press", "stream"} {
		synctest.Test(t, func(t *testing.T) {
			r := &remote{paused: true, late: make(chan struct{})}
			d := r.device(t, 30*time.Second)
			ctx := t.Context()
			_ = d.Play(ctx, fromAMinuteIn)
			asked := make(chan bool)
			go func() { _, _, ok := d.Position(ctx); asked <- ok }()
			synctest.Wait()
			if change == "press" {
				_ = d.Hold(ctx, Viewer, true)
				_ = d.Hold(ctx, Viewer, false)
			} else {
				_ = d.Play(ctx, fromAMinuteIn)
			}
			close(r.late)
			if <-asked || slices.ContainsFunc(r.heard, func(h heard) bool { return h.head != nil }) {
				t.Errorf("after a %s, the paused answer asked before it was kept: %+v", change, r.heard)
			}
			_ = d.Pause(ctx)
			if got := r.presses[len(r.presses)-1]; got != "pause" {
				t.Errorf(
					"after a %s, castor's pause pressed %v, want it pressed though the stale answer said paused",
					change, r.presses,
				)
			}
		})
	}
}

func TestCastorNeverResumesADeviceItsViewerPaused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{paused: true}
		d := r.device(t, 0)
		ctx := t.Context()
		_ = d.Play(ctx, fromAMinuteIn)
		d.Position(ctx)
		_ = d.Resume(ctx)
		_ = d.Pause(ctx)
		_ = d.Resume(ctx)
		if want := []string{"play"}; !slices.Equal(r.presses, want) {
			t.Errorf("the device was pressed %v, want %v: castor held nothing, so it resumes nothing", r.presses, want)
		}
	})
}

func TestWhatTheDeviceSaysOfAStreamItWasMovedOffIsDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{}
		d := r.device(t, 30*time.Second)
		ctx := t.Context()
		_ = d.Play(ctx, fromAMinuteIn)
		d.Reload(ctx)
		if _, _, ok := d.Position(ctx); ok || len(r.heard) != 0 {
			t.Errorf("a position of the stream the viewer moved off was kept: %+v", r.heard)
		}
		if err := d.Hold(ctx, Viewer, true); !errors.Is(err, ErrNotPlaying) {
			t.Errorf("holding a device between streams: %v, want %v", err, ErrNotPlaying)
		}
	})
}

func TestTheViewersResumeOfARemotePauseWaitsForCastorsHold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{paused: true}
		d := r.device(t, 0)
		ctx := t.Context()
		_ = d.Play(ctx, fromAMinuteIn)
		d.Position(ctx)
		_ = d.Pause(ctx)
		_ = d.Hold(ctx, Viewer, false)
		if want := []string{"play"}; !slices.Equal(r.presses, want) {
			t.Errorf("the device was pressed %v, want %v: resumed while castor still held it", r.presses, want)
		}
		_ = d.Resume(ctx)
		if want := []string{"play", "resume"}; !slices.Equal(r.presses, want) {
			t.Errorf("the device was pressed %v, want %v once castor let go", r.presses, want)
		}
	})
}

func TestADeviceResumedFromItsOwnRemoteIsHeldByNoOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{paused: true}
		d := r.device(t, 0)
		ctx := t.Context()
		_ = d.Play(ctx, fromAMinuteIn)
		d.Position(ctx)
		r.paused = false
		d.Position(ctx)
		if last := r.heard[len(r.heard)-1]; last.paused {
			t.Errorf("heard %+v after the device's own remote resumed it, want playing", last)
		}
		_ = d.Pause(ctx)
		if want := []string{"play", "pause"}; !slices.Equal(r.presses, want) {
			t.Errorf(
				"the device was pressed %v, want %v: castor's pause pressed once the remote let go", r.presses, want,
			)
		}
	})
}

func TestCastorsHoldOverARemotePauseIsPressedOnceTheRemotePlaysOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{paused: true}
		d := r.device(t, 0)
		ctx := t.Context()
		_ = d.Play(ctx, fromAMinuteIn)
		d.Position(ctx)
		_ = d.Pause(ctx)
		r.paused = false
		d.Position(ctx)
		if want := []string{"play", "pause"}; !slices.Equal(r.presses, want) {
			t.Errorf(
				"the device was pressed %v, want %v: castor still held it when its remote played on", r.presses, want,
			)
		}
		if last := r.heard[len(r.heard)-1]; !last.paused {
			t.Errorf("heard %+v, want paused while castor holds it", last)
		}
		_ = d.Resume(ctx)
		if want := []string{"play", "pause", "resume"}; !slices.Equal(r.presses, want) {
			t.Errorf("the device was pressed %v, want %v once castor let go", r.presses, want)
		}
	})
}

func TestAPlaylistTellsTheDeviceWhenItListsItsOwnCaptions(t *testing.T) {
	for _, tt := range []struct {
		name     string
		playlist playback.Playlist
		want     bool
	}{
		{
			"a playlist that lists the generated captions",
			playback.Playlist{Segments: media.MP4, EmbeddedCaptions: true},
			true,
		},
		{"a playlist that lists none", playback.Playlist{Segments: media.MP4}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := &remote{}
				d := r.device(t, 0)
				if err := d.Play(t.Context(), playback.Request{
					URL:    &url.URL{Scheme: "http", Host: "castor"},
					Stream: tt.playlist,
				}); err != nil {
					t.Fatal(err)
				}
				if got := r.plays[0].GetPlaylist().GetEmbeddedCaptions() != nil; got != tt.want {
					t.Errorf("the device was told its playlist lists captions = %v, want %v", got, tt.want)
				}
			})
		})
	}
}

// A device is held exactly while someone holds it, and a device with no stream is held by no one.
func TestTheDeviceIsHeldExactlyWhileSomeoneHoldsItAndNeverWithoutAStream(t *testing.T) {
	r := &remote{}
	d := r.device(t, time.Minute)
	if err := d.Hold(t.Context(), Castor, true); !errors.Is(err, ErrNotPlaying) {
		t.Fatalf("holding a device that took no stream = %v, want %v", err, ErrNotPlaying)
	}
	if err := d.Play(t.Context(), fromAMinuteIn); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		name  string
		do    func()
		state deviceState
	}{
		{"it plays what it was handed", func() {}, playing},
		{"the viewer resumes an already playing device", func() { _ = d.Hold(t.Context(), Viewer, false) }, playing},
		{"castor holds it", func() { _ = d.Hold(t.Context(), Castor, true) }, heldByCastor},
		{"castor repeats its hold", func() { _ = d.Hold(t.Context(), Castor, true) }, heldByCastor},
		{"the viewer holds it too", func() { _ = d.Hold(t.Context(), Viewer, true) }, heldByBoth},
		{"castor lets go while the viewer holds", func() { _ = d.Hold(t.Context(), Castor, false) }, heldByViewer},
		{"the viewer lets go", func() { _ = d.Hold(t.Context(), Viewer, false) }, playing},
		{"castor holds it again", func() { _ = d.Hold(t.Context(), Castor, true) }, heldByCastor},
		{"another attempt begins", func() { d.Reload(t.Context()) }, noStream},
	} {
		step.do()
		d.mu.Lock()
		state := d.moves.State()
		d.mu.Unlock()
		if state != step.state {
			t.Fatalf("after %q the device is %s, want %s", step.name, state, step.state)
		}
	}
	if err := d.Hold(t.Context(), Castor, true); !errors.Is(err, ErrNotPlaying) {
		t.Errorf("holding a device moved off its stream = %v, want %v", err, ErrNotPlaying)
	}
}

func TestPlayRejectsUnsupportedStreamBeforeCallingDevice(t *testing.T) {
	var d Device
	for _, s := range []playback.Stream{nil, (*playback.Served)(nil), &playback.Served{ContentType: media.MP4}} {
		if err := d.Play(t.Context(), playback.Request{URL: fromAMinuteIn.URL, Stream: s}); err == nil {
			t.Errorf("accepted stream %T", s)
		}
	}
}

func TestViewerCanPauseAgainAfterRemoteResume(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{}
		d := r.device(t, 30*time.Second)
		ctx := t.Context()
		if err := d.Play(ctx, fromAMinuteIn); err != nil {
			t.Fatal(err)
		}
		if err := d.Hold(ctx, Viewer, true); err != nil {
			t.Fatal(err)
		}
		if _, paused, ok := d.Position(ctx); !ok || !paused {
			t.Fatal("pause unconfirmed")
		}
		r.paused = false
		if _, paused, ok := d.Position(ctx); !ok || paused {
			t.Fatal("resume unconfirmed")
		}
		if r.heard[len(r.heard)-1].paused {
			t.Error("published a pause after the receiver resumed")
		}
		if err := d.Hold(ctx, Viewer, true); err != nil {
			t.Fatal(err)
		}
		if want := []string{"play", "pause", "pause"}; !slices.Equal(r.presses, want) {
			t.Errorf("presses %v, want %v", r.presses, want)
		}
	})
}

func TestLatePositionCannotRestoreAnOldPause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		late := make(chan struct{})
		r := &remote{paused: true, late: late}
		d := r.device(t, 30*time.Second)
		ctx := t.Context()
		if err := d.Play(ctx, fromAMinuteIn); err != nil {
			t.Fatal(err)
		}
		first := make(chan bool, 1)
		go func() { _, _, ok := d.Position(ctx); first <- ok }()
		synctest.Wait()
		r.late = nil
		r.paused = false
		if _, paused, ok := d.Position(ctx); !ok || paused {
			t.Fatal("new position missing")
		}
		close(late)
		if <-first || len(r.heard) != 1 {
			t.Errorf("accepted a stale position, published %+v", r.heard)
		}
	})
}

func TestBufferingHoldSurvivesARefusedPauseAfterRemoteResume(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{paused: true}
		d := r.device(t, 0)
		ctx := t.Context()
		if err := d.Play(ctx, fromAMinuteIn); err != nil {
			t.Fatal(err)
		}
		d.Position(ctx)
		if err := d.Pause(ctx); err != nil {
			t.Fatal(err)
		}
		r.paused = false
		r.refusePause = true
		d.Position(ctx)
		r.refusePause = false
		if _, paused, ok := d.Position(ctx); !ok || !paused {
			t.Fatalf("buffering hold lost, presses %v", r.presses)
		}
		if err := d.Resume(ctx); err != nil {
			t.Fatal(err)
		}
		if want := []string{"play", "pause", "pause", "resume"}; !slices.Equal(r.presses, want) {
			t.Errorf("presses %v, want %v", r.presses, want)
		}
	})
}

func TestAPauseOfCastorsThatLandedUnansweredIsUndoneNotTakenForTheViewers(t *testing.T) {
	for _, tt := range []struct {
		name string
		then func(context.Context, *Device)
	}{
		{"the device says it is paused", func(ctx context.Context, d *Device) { d.Position(ctx) }},
		{"castor lets the device go", func(ctx context.Context, d *Device) { _ = d.Resume(ctx) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := &remote{refusePause: true}
				d := r.device(t, 30*time.Second)
				ctx := t.Context()
				if err := d.Play(ctx, fromAMinuteIn); err != nil {
					t.Fatal(err)
				}
				if err := d.Pause(ctx); err == nil {
					t.Fatal("the failed pause was not reported")
				}
				r.paused = true
				tt.then(ctx, d)
				if want := []string{"play", "pause", "resume"}; !slices.Equal(r.presses, want) {
					t.Errorf("the device was pressed %v, want %v", r.presses, want)
				}
				if _, paused, ok := d.Position(ctx); !ok || paused {
					t.Errorf("paused = %v, known = %v, want the device playing on", paused, ok)
				}
			})
		})
	}
}

func TestAPauseTheViewersRemoteMakesAfterCastorsFailedIsTheViewers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{refusePause: true}
		d := r.device(t, 30*time.Second)
		ctx := t.Context()
		if err := d.Play(ctx, fromAMinuteIn); err != nil {
			t.Fatal(err)
		}
		_ = d.Pause(ctx)
		d.Position(ctx)
		r.paused = true
		if _, paused, ok := d.Position(ctx); !ok || !paused {
			t.Errorf("paused = %v, known = %v, want the viewer's pause kept", paused, ok)
		}
		if want := []string{"play", "pause"}; !slices.Equal(r.presses, want) {
			t.Errorf("the device was pressed %v, want %v", r.presses, want)
		}
	})
}

func TestTheDeviceCountsHowLongItIsHeldAndByWhom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{}
		d := r.device(t, 30*time.Second)
		ctx := t.Context()
		if err := d.Play(ctx, fromAMinuteIn); err != nil {
			t.Fatal(err)
		}
		for _, step := range []func() error{
			func() error { return d.Pause(ctx) },
			func() error { return d.Hold(ctx, Viewer, true) },
			func() error { return d.Resume(ctx) },
			func() error { return d.Hold(ctx, Viewer, false) },
		} {
			if err := step(); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Second)
		}
		// Castor held it for two seconds and the viewer for two, one of them together.
		p, now := d.Playback(), time.Now()
		if p.Castor.For(now) != 2*time.Second || p.Stopped.For(now) != 3*time.Second || p.Stopped.On() || p.Viewer {
			t.Errorf(
				"held by castor %v and by anyone %v (on %t), want 2s and 3s, over", p.Castor.For(now),
				p.Stopped.For(now), p.Stopped.On(),
			)
		}
		if err := d.Play(ctx, fromAMinuteIn); err != nil {
			t.Fatal(err)
		}
		if held := d.Playback().Stopped.For(time.Now()); held != 0 {
			t.Errorf("a new stream begins with %v held", held)
		}
	})
}

func TestADeviceThatNeverSaysWhereItPlaysIsWhereItsStreamHasPlayedTo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{}
		d := r.device(t, 0)
		ctx := t.Context()
		_ = d.Play(ctx, fromAMinuteIn)
		time.Sleep(20 * time.Minute)
		_ = d.Pause(ctx)
		time.Sleep(time.Minute)
		_ = d.Resume(ctx)
		time.Sleep(5 * time.Minute)
		if at := d.Where(); at != 26*time.Minute {
			t.Errorf("a device handed its stream 1m in, and played for 25 minutes, is at %v, want 26m", at)
		}
	})
}

func TestTheDeviceIsWhereItLastSaidAndPlaysOnFromThere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{}
		d := r.device(t, 30*time.Second)
		ctx := t.Context()
		_ = d.Play(ctx, fromAMinuteIn)
		if at := d.Where(); at != time.Minute {
			t.Errorf("a device that has not said where it plays is at %v, want where its stream begins, 1m", at)
		}
		d.Position(ctx)
		time.Sleep(5 * time.Second)
		if at := d.Where(); at != time.Minute+35*time.Second {
			t.Errorf("a device that said 30s into its stream 5s ago is at %v, want 1m35s", at)
		}
		time.Sleep(2 * time.Hour)
		if at := d.Where(); at != 91*time.Minute {
			t.Errorf(
				"a device long past its last answer is at %v, want no further than the end of its stream, 1h31m", at,
			)
		}
		r.paused = true
		d.Position(ctx)
		time.Sleep(5 * time.Second)
		if at := d.Where(); at != time.Minute+30*time.Second {
			t.Errorf("a device paused from its own remote is at %v, want where it said, 1m30s", at)
		}
	})
}

// A pause answered once the next attempt plays would pass for the viewer's hold on a stream nobody paused.
func TestAStreamIsLeftOnlyOnceTheCommandUnderWayIsAnswered(t *testing.T) {
	for name, command := range map[string]func(*Device, context.Context){
		"a pause": func(d *Device, ctx context.Context) { _ = d.Hold(ctx, Viewer, true) },
		"a seek":  func(d *Device, ctx context.Context) { d.Seek(ctx, 31*time.Minute) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				asked := new(playback.SeekConfirmation)
				r := &remote{pressTakes: time.Second, sought: func() {
					asked.Requested(30 * time.Minute)
					time.Sleep(time.Second)
				}}
				d := r.device(t, 0)
				ctx := t.Context()
				_ = d.Play(ctx, anHourServed(asked))
				began := time.Now()
				go command(d, ctx)
				time.Sleep(500 * time.Millisecond)
				d.Reload(ctx)
				if waited := time.Since(began); waited != time.Second {
					t.Errorf("the stream was left after %v, want once the device answered at 1s", waited)
				}
				next := fromAMinuteIn
				next.Begins = 20 * time.Minute
				_ = d.Play(ctx, next)
				synctest.Wait()
				if said := d.Playback(); said.Viewer || said.Stopped.On() || d.Where() != 20*time.Minute {
					t.Errorf("the next stream is at %v and says %+v, want it playing from its start", d.Where(), said)
				}
			})
		})
	}
}

// A drain takes no answer from a device that gave one before for its end.
func TestAPositionAskedDuringAPressIsAnsweredAfterIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &remote{pressTakes: time.Second}
		d := r.device(t, 30*time.Second)
		ctx := t.Context()
		_ = d.Play(ctx, fromAMinuteIn)
		go func() { _ = d.Hold(ctx, Viewer, true) }()
		synctest.Wait()
		if at, paused, ok := d.Position(ctx); !ok || !paused || at != 30*time.Second {
			t.Errorf(
				"asked during a pause, the device is at %v, paused %t, known %t; want 30s and paused", at, paused, ok,
			)
		}
	})
}

// A delivery held back for a device that is gone never ends, and nobody is left to stop the cast.
func TestACastNobodyCanSteerEndsOnceItsStreamIsLongOver(t *testing.T) {
	for name, tt := range map[string]struct {
		stream playback.Stream
		after  time.Duration
	}{
		"one the device fetches from its origin": {playback.Source{ContentType: media.MP4}, 0},
		"one castor serves for an hour": {
			playback.Progressive(media.MPEGTS, playback.Finite(time.Hour), false),
			time.Hour + unsteeredMost,
		},
		"a live one castor serves": {playback.Progressive(media.MPEGTS, playback.Live(), false), unsteeredMost},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				line, sent := attached(t)
				go func() {
					cmd := <-sent
					line.Answer(&mediav1.AnswerRequest{
						CommandId: cmd.GetCall().GetId(),
						Answer:    &mediav1.AnswerRequest_Done_{Done: &mediav1.AnswerRequest_Done{}},
					})
				}()
				d := NewDevice(line, media.Capabilities{}, cancel, func(bool, *castorv1.Playhead) {})
				if err := d.Play(ctx, playback.Request{URL: fromAMinuteIn.URL, Stream: tt.stream}); err != nil {
					t.Fatal(err)
				}
				line.Leave()
				began := time.Now()
				_ = d.AwaitEnd(ctx)
				if took := time.Since(began); took != tt.after {
					t.Errorf("the cast ended %v after its lender left, want %v", took, tt.after)
				}
			})
		})
	}
}
