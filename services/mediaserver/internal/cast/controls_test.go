package cast

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
	castorv1 "github.com/stupside/castor/gen/castor/v1"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/lend"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source"
)

// room is a device and the attempts that play an hour on it, run by the real recovery loop. It records what each was asked.
type room struct {
	// refusal answers a Pause, and refuseStop a Stop.
	refusal    *mediav1.DeviceError
	refuseStop bool
	// stopTakes is how long the device takes to answer a Stop it obeyed at once.
	stopTakes time.Duration
	// playTakes is how long it takes to take its stream.
	playTakes time.Duration
	live      bool
	// silent has the device never say where it plays.
	silent bool
	// seeks has the device told that it may ask for a position, and asks has it do so once told to seek.
	seeks, asks bool
	// sought is how the attempt ends when the device is told to seek, nil for one that plays on.
	sought *recovery.Outcome

	mu     sync.Mutex
	events []string
	// played is when the device took its stream, and ended how the attempt that handed it ends by itself.
	played  time.Time
	ended   chan recovery.Outcome
	pending *playback.SeekConfirmation
}

// Gigaset's speakers answer Pause with UPnP 401.
func pauseless() *mediav1.DeviceError {
	return &mediav1.DeviceError{
		Error: &mediav1.DeviceError_Unsupported_{
			Unsupported: &mediav1.DeviceError_Unsupported{Cause: "UPnPError 401 Invalid Action"},
		},
	}
}

func busy() *mediav1.DeviceError {
	return &mediav1.DeviceError{Error: &mediav1.DeviceError_Message{Message: "busy"}}
}

// deviceStopped is an attempt whose device no longer plays its stream.
var deviceStopped = recovery.Outcome{Evidence: recovery.Evidence{Reached: health.Playing}}

// end ends the attempt with out, unless it ended already.
func (r *room) end(out recovery.Outcome) {
	select {
	case r.ended <- out:
	default:
	}
}

func (r *room) record(e string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *room) did(t *testing.T, when string, want ...string) {
	t.Helper()
	synctest.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()
	if !slices.Equal(r.events, want) {
		t.Errorf("%s had %v, want %v", when, r.events, want)
	}
	r.events = nil
}

func (r *room) answer(call *mediav1.DeviceCommand_Call) *mediav1.AnswerRequest {
	answer := &mediav1.AnswerRequest{
		CommandId: call.GetId(),
		Answer:    &mediav1.AnswerRequest_Done_{Done: &mediav1.AnswerRequest_Done{}},
	}
	refuse := func(e *mediav1.DeviceError) { answer.Answer = &mediav1.AnswerRequest_Error{Error: e} }
	switch op := call.GetOperation().(type) {
	case *mediav1.DeviceCommand_Call_Play:
		r.mu.Lock()
		r.played, r.ended = time.Now(), make(chan recovery.Outcome, 1)
		r.mu.Unlock()
	case *mediav1.DeviceCommand_Call_Pause:
		r.record("pause")
		refuse(r.refusal)
	case *mediav1.DeviceCommand_Call_Seek:
		r.record("seek " + op.Seek.GetPosition().AsDuration().String())
		if r.asks {
			r.pending.Requested(op.Seek.GetPosition().AsDuration())
		}
		if r.sought != nil {
			r.end(*r.sought)
		}
	case *mediav1.DeviceCommand_Call_Stop:
		r.record("stop")
		if r.refuseStop {
			refuse(busy())
			break
		}
		r.end(deviceStopped)
	case *mediav1.DeviceCommand_Call_Position:
		if r.silent {
			break
		}
		r.mu.Lock()
		answer.Answer = &mediav1.AnswerRequest_Position_{
			Position: &mediav1.AnswerRequest_Position{At: durationpb.New(time.Since(r.played))},
		}
		r.mu.Unlock()
	}
	return answer
}

func (r *room) Rank(_ context.Context, streams []*source.Stream) ([]*source.Stream, error) {
	return streams, nil
}

func (r *room) Measure(_ context.Context, stream *source.Stream) (*source.Stream, error) {
	return stream, nil
}

func (r *room) Play(
	ctx context.Context,
	device playback.Device,
	_ output.Publisher,
	streams []*source.Stream,
	start time.Duration,
	turns recovery.Turns,
	helm *recovery.Helm,
) error {
	return recovery.Cast(
		ctx,
		recovery.Intent{Candidates: streams, Deadline: time.Minute, Start: start, Turns: turns, Helm: helm},
		attempts{room: r, device: device},
		r,
	)
}

func (r *room) Resolve(
	_ context.Context,
	s *source.Stream,
	_ source.Rendition,
	_ media.Bitrate,
) (source.Resolution, error) {
	program, err := source.ProgramFor(s)
	if err != nil {
		return source.Resolution{}, err
	}
	if r.live {
		program.Inputs[0].Fetch.Live = true
		return source.Resolution{Program: program, Origin: source.Origin{Live: true}}, nil
	}
	return source.Resolution{Program: program, Origin: source.Origin{Duration: time.Hour}}, nil
}

// attempts play until they are cut, or until the device stops, which is how a real one ends.
type attempts struct {
	room   *room
	device playback.Device
}

func (a attempts) Run(ctx context.Context, attempt recovery.Attempt) recovery.Outcome {
	r := a.room
	r.record(fmt.Sprintf("play from %s", attempt.Program.Start))
	request := playback.Request{
		URL:    &url.URL{Scheme: "http", Host: "castor"},
		Stream: playback.Progressive(media.MPEGTS, attempt.Timeline(), r.seeks),
		Begins: attempt.Program.Start,
	}
	if r.seeks {
		r.pending = new(playback.SeekConfirmation)
		request.Seeks = r.pending
	}
	if err := a.device.Play(ctx, request); err != nil {
		return recovery.Outcome{Err: err}
	}
	select {
	case out := <-r.ended:
		return out
	case <-ctx.Done():
		return recovery.Outcome{
			Err:      context.Cause(ctx),
			Evidence: recovery.Evidence{Reached: health.Playing, Cancelled: true},
		}
	}
}

// casting is a cast the device has played for 32 seconds.
func (r *room) casting(t *testing.T) *cast {
	t.Helper()
	stream := &mediav1.Source{
		Source: &mediav1.Source_Stream{Stream: &castorv1.Stream{Url: "https://cdn.example/direct"}},
	}
	c := newCast(t.Context(), "cast", nil, r, stream, 0)
	go func() {
		for {
			select {
			case cmd := <-c.line.Outbox():
				answer, takes := r.answer(cmd.GetCall()), time.Duration(0)
				switch {
				case cmd.GetCall().GetStop() != nil:
					takes = r.stopTakes
				case cmd.GetCall().GetPlay() != nil:
					takes = r.playTakes
				case cmd.GetCall().GetSeek() != nil && r.sought != nil:
					// Its attempt ends before it answers.
					takes = time.Second
				}
				time.AfterFunc(takes, func() { c.line.Answer(answer) })
			case <-c.line.Done():
				return
			}
		}
	}()
	if err := c.lend(media.Capabilities{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c.cancel(errStopped)
		<-c.done
		c.line.Leave()
	})
	time.Sleep(32 * time.Second)
	r.did(t, "the start", "play from 0s")
	return c
}

func shows(t *testing.T, c *cast, at time.Duration, paused bool) {
	t.Helper()
	synctest.Wait()
	now, _ := c.now.Load()
	casting := now.status.GetCasting()
	head := casting.GetPlayhead()
	//lint:ignore SA1019 released clients read the pause here.
	deprecated := head.GetPaused()
	if now.ended != nil || head.GetPosition().AsDuration() != at || casting.GetPaused() != paused ||
		deprecated != paused || head.GetDuration().AsDuration() != time.Hour {
		t.Errorf("the cast shows %v, ended %v; want %s of the hour, paused %t", casting, now.ended, at, paused)
	}
}

func TestADeviceWithoutAPauseIsStoppedWhereItPlaysAndResumedFromThere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &room{refusal: pauseless()}
		c := r.casting(t)
		ctx := t.Context()
		if err := c.hold(ctx, true); err != nil {
			t.Fatalf("the viewer's pause: %v", err)
		}
		r.did(t, "the pause", "pause", "stop")
		shows(t, c, 32*time.Second, true)

		time.Sleep(time.Hour)
		if err := c.hold(ctx, true); err != nil {
			t.Errorf("a second pause: %v", err)
		}
		r.did(t, "an hour paused, and paused again")

		if err := c.seek(ctx, 45*time.Second); err != nil {
			t.Fatal(err)
		}
		if err := c.seek(ctx, 2*time.Hour); !errors.Is(err, recovery.ErrNoPosition) {
			t.Errorf("a seek past the hour: %v, want %v", err, recovery.ErrNoPosition)
		}
		time.Sleep(time.Minute)
		r.did(t, "a seek while paused")
		shows(t, c, 45*time.Second, true)

		if err := c.hold(ctx, false); err != nil {
			t.Fatal(err)
		}
		shows(t, c, 45*time.Second, false)
		if err := c.hold(ctx, true); !errors.Is(err, lend.ErrNotPlaying) {
			t.Errorf("a pause before the next stream reached the device: %v, want %v", err, lend.ErrNotPlaying)
		}
		time.Sleep(6 * time.Second)
		r.did(t, "the resume", "play from 45s")

		if err := c.hold(ctx, false); err != nil {
			t.Errorf("resuming a cast that plays: %v", err)
		}
		if err := c.seek(ctx, 50*time.Second); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		r.did(t, "a seek of the resumed cast", "play from 50s")
	})
}

func TestAPauseShowsWithoutAPlayheadOnADeviceThatNeverSaysWhereItPlays(t *testing.T) {
	for name, tt := range map[string]struct {
		room  *room
		state castState
	}{
		"the device made the pause": {&room{silent: true}, stateCasting},
		"castor made the pause":     {&room{silent: true, refusal: pauseless()}, stateParked},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := tt.room.casting(t)
				showsPaused := func(paused bool) {
					t.Helper()
					synctest.Wait()
					now, _ := c.now.Load()
					if casting := now.status.GetCasting(); casting.GetPaused() != paused ||
						casting.GetPlayhead() != nil {
						t.Errorf("the cast shows %v, want paused %t and no playhead", casting, paused)
					}
				}
				showsPaused(false)
				if err := c.hold(t.Context(), true); err != nil {
					t.Fatal(err)
				}
				showsPaused(true)
				if !c.machine.Is(tt.state) {
					t.Errorf("the paused cast is %s, want %s", c.machine.State(), tt.state)
				}
				if err := c.seek(t.Context(), 20*time.Minute); err != nil {
					t.Fatal(err)
				}
				showsPaused(true)
				if err := c.hold(t.Context(), false); err != nil {
					t.Fatal(err)
				}
				showsPaused(false)
			})
		})
	}
}

func TestAPauseCastorCannotMakeAnotherWayIsRefused(t *testing.T) {
	for name, tt := range map[string]struct {
		room     *room
		pressed  []string
		tryAgain bool
	}{
		"the device has a pause and refused it": {&room{refusal: busy()}, []string{"pause"}, true},
		"the media is live":                     {&room{refusal: pauseless(), live: true}, []string{"pause"}, false},
		"the device refuses to stop": {
			&room{refusal: pauseless(), refuseStop: true},
			[]string{"pause", "stop"},
			true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := tt.room.casting(t)
				err := c.hold(t.Context(), true)
				if err == nil || errors.Is(err, media.ErrUnsupported) == tt.tryAgain {
					t.Errorf("the pause: %v, want one worth trying again: %t", err, tt.tryAgain)
				}
				time.Sleep(10 * time.Second)
				tt.room.did(t, name, tt.pressed...)
				if now, _ := c.now.Load(); now.ended != nil || now.status.GetCasting().GetPaused() ||
					!c.machine.Is(stateCasting) {
					t.Errorf("the cast shows %v and is %s, want it playing on", now.status, c.machine.State())
				}
			})
		})
	}
}

// The device stopped, so a pause refused for its late answer would have its silence taken for the end of the cast.
func TestADeviceSlowToAnswerItsStopIsPausedAllTheSame(t *testing.T) {
	for name, tt := range map[string]struct{ stopTakes, callerStays time.Duration }{
		"it answers after three seconds":    {3 * time.Second, time.Hour},
		"it never answers":                  {time.Minute, time.Hour},
		"the viewer's client leaves midway": {3 * time.Second, time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := &room{refusal: pauseless(), stopTakes: tt.stopTakes}
				c := r.casting(t)
				ctx, cancel := context.WithTimeout(t.Context(), tt.callerStays)
				defer cancel()
				if err := c.hold(ctx, true); err != nil {
					t.Fatalf("pausing: %v", err)
				}
				time.Sleep(time.Minute)
				r.did(t, "the pause", "pause", "stop")
				shows(t, c, 32*time.Second, true)
			})
		})
	}
}

func TestACastStoppedWhileItsDeviceIsPausedDoesNotWaitForIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for name, press := range map[string]func(*cast) error{
			"pausing": func(c *cast) error { return c.hold(t.Context(), true) },
			"seeking": func(c *cast) error { return c.seek(t.Context(), 20*time.Minute) },
		} {
			c := (&room{refusal: pauseless(), stopTakes: time.Minute, seeks: true}).casting(t)
			time.AfterFunc(500*time.Millisecond, func() { c.cancel(errStopped) })
			began := time.Now()
			if err := press(c); !errors.Is(err, errEnded) {
				t.Errorf("%s: %v, want %v", name, err, errEnded)
			}
			<-c.done
			if took := time.Since(began); took != 500*time.Millisecond {
				t.Errorf("%s: the cast ended %v after it was stopped", name, took-500*time.Millisecond)
			}
		}
	})
}

func TestASeekOfAPausedCastLeavesItPausedThere(t *testing.T) {
	for name, tt := range map[string]struct {
		room *room
		want []string
	}{
		"the device made the pause": {&room{}, []string{"pause", "stop"}},
		"castor made the pause":     {&room{refusal: pauseless()}, []string{"pause", "stop"}},
		"the device made the pause and seeks its stream": {
			&room{seeks: true, asks: true},
			[]string{"pause", "seek 20m0s"},
		},
		"the device made the pause and ignores the seek": {&room{seeks: true}, []string{"pause", "seek 20m0s", "stop"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := tt.room.casting(t)
				if err := c.hold(t.Context(), true); err != nil {
					t.Fatal(err)
				}
				if err := c.seek(t.Context(), 20*time.Minute); err != nil {
					t.Fatal(err)
				}
				shows(t, c, 20*time.Minute, true)
				time.Sleep(time.Second)
				tt.room.did(t, "the seek", tt.want...)
				if !c.machine.Is(stateParked) {
					return
				}
				if err := c.hold(t.Context(), false); err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Second)
				tt.room.did(t, "the resume", "play from 20m0s")
			})
		})
	}
}

func TestAParkedCastNobodyResumesEndsStopped(t *testing.T) {
	for _, moved := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			c := (&room{refusal: pauseless()}).casting(t)
			if err := c.hold(t.Context(), true); err != nil {
				t.Fatal(err)
			}
			at := 32 * time.Second
			time.Sleep(5 * time.Hour)
			if moved {
				at = 20 * time.Minute
				if err := c.seek(t.Context(), at); err != nil {
					t.Fatal(err)
				}
				time.Sleep(5 * time.Hour)
			}
			shows(t, c, at, true)
			time.Sleep(time.Hour)
			synctest.Wait()
			if now, _ := c.now.Load(); now.ended.GetStopped() == nil {
				t.Errorf(
					"moved %t, six hours later the cast shows %v, ended %v; want it stopped", moved, now.status,
					now.ended,
				)
			}
		})
	}
}

func TestAParkedCastEndsWithItsLender(t *testing.T) {
	for _, parked := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			c := (&room{refusal: pauseless()}).casting(t)
			if parked {
				if err := c.hold(t.Context(), true); err != nil {
					t.Fatal(err)
				}
			}
			c.leave()
			synctest.Wait()
			if now, _ := c.now.Load(); (now.ended != nil) != parked {
				t.Errorf("parked %t, the cast ended with its lender: %v", parked, now.ended)
			}
		})
	}
}

// A resume and the attempt it starts are published by one loop, so no status can show them the wrong way round.
func TestAResumedCastIsShownPlayingBeforeItsNextAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := (&room{refusal: pauseless()}).casting(t)
		if err := c.hold(t.Context(), true); err != nil {
			t.Fatal(err)
		}
		if err := c.hold(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		now, changed := c.now.Load()
		if casting := now.status.GetCasting(); casting.GetAttempt() != 1 || casting.GetPaused() ||
			!c.machine.Is(stateCasting) {
			t.Errorf("once resumed the cast shows %v", casting)
		}
		<-changed
		if now, _ := c.now.Load(); now.status.GetCasting().GetAttempt() != 2 {
			t.Errorf("then it shows %v, want its second attempt", now.status)
		}
	})
}

func TestTheDeviceMakesTheSeekOrIsStoppedBeforeCastorDoes(t *testing.T) {
	starved := &health.Fault{Kind: health.Starved, Revise: true, Vitals: health.Vitals{}.WithHead(34 * time.Second)}
	reloaded := []string{"seek 20m0s", "stop", "play from 20m0s"}
	for name, tt := range map[string]struct {
		asks bool
		// stays is how long the caller waits for its answer.
		stays  time.Duration
		sought *recovery.Outcome
		want   []string
	}{
		"it asks for the stream there":  {true, time.Hour, nil, []string{"seek 20m0s"}},
		"it does not":                   {false, time.Hour, nil, reloaded},
		"it asks, but its attempt ends": {true, time.Hour, &deviceStopped, reloaded},
		"it stops instead":              {false, time.Hour, &deviceStopped, reloaded},
		"the attempt fails meanwhile": {
			false,
			time.Hour,
			&recovery.Outcome{
				Err:      starved,
				Evidence: recovery.Evidence{Reached: health.Playing, Verdict: health.Starved, Vitals: starved.Vitals},
			},
			reloaded,
		},
		"the caller leaves meanwhile": {false, 500 * time.Millisecond, nil, reloaded},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := &room{seeks: true, asks: tt.asks, sought: tt.sought}
				c := r.casting(t)
				ctx, cancel := context.WithTimeout(t.Context(), tt.stays)
				defer cancel()
				if err := c.seek(ctx, 20*time.Minute); err != nil {
					t.Error(err)
				}
				time.Sleep(time.Second)
				r.did(t, "the seek", tt.want...)
				if now, _ := c.now.Load(); now.ended != nil {
					t.Errorf("the cast ended with the seek: %v", now.ended)
				}
			})
		})
	}
}

func TestACastWithNoDeviceYetIsNotSteered(t *testing.T) {
	c := newCast(t.Context(), "cast", nil, nil, nil, 0)
	defer c.cancel(errStopped)
	if err := c.seek(t.Context(), time.Minute); !errors.Is(err, lend.ErrNotPlaying) {
		t.Errorf("seeking: %v", err)
	}
	if err := c.hold(t.Context(), true); !errors.Is(err, lend.ErrNotPlaying) {
		t.Errorf("pausing: %v", err)
	}
}

func TestACallerThatLeftMovesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &room{seeks: true, asks: true}
		c := r.casting(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := c.seek(ctx, 20*time.Minute); !errors.Is(err, context.Canceled) {
			t.Errorf("seeking: %v", err)
		}
		if err := c.hold(ctx, true); !errors.Is(err, context.Canceled) {
			t.Errorf("pausing: %v", err)
		}
		time.Sleep(time.Second)
		r.did(t, "a caller that left")
	})
}

func TestAPauseBeforeTheDevicePlaysStopsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &room{refusal: pauseless(), playTakes: time.Minute}
		c := r.casting(t)
		for _, held := range []bool{true, false} {
			if err := c.hold(t.Context(), held); !errors.Is(err, lend.ErrNotPlaying) {
				t.Errorf("holding %t a device still taking its stream: %v, want %v", held, err, lend.ErrNotPlaying)
			}
		}
		r.did(t, "a pause while the device opens the stream")
	})
}
