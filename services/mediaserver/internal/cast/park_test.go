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
	"github.com/stupside/castor/internal/latest"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/lend"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// speaker plays an hour 30 seconds in, refuses Pause with refusal, and records what it and recovery were asked.
type speaker struct {
	refusal *mediav1.DeviceError
	// live refuses each move, as recovery does into a live media.
	live bool

	mu     sync.Mutex
	events []string
}

func (s *speaker) record(e string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
}

func (s *speaker) did(t *testing.T, when string, want ...string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Equal(s.events, want) {
		t.Errorf("%s did %v, want %v", when, s.events, want)
	}
	s.events = nil
}

func (s *speaker) answer(call *mediav1.DeviceCommand_Call) *mediav1.AnswerRequest {
	answer := &mediav1.AnswerRequest{CommandId: call.GetId(), Answer: &mediav1.AnswerRequest_Done_{Done: &mediav1.AnswerRequest_Done{}}}
	switch call.GetOperation().(type) {
	case *mediav1.DeviceCommand_Call_Pause:
		s.record("pause")
		answer.Answer = &mediav1.AnswerRequest_Error{Error: s.refusal}
	case *mediav1.DeviceCommand_Call_Stop:
		s.record("stop")
	case *mediav1.DeviceCommand_Call_Position:
		answer.Answer = &mediav1.AnswerRequest_Position_{Position: &mediav1.AnswerRequest_Position{At: durationpb.New(30 * time.Second)}}
	}
	return answer
}

// casting is a cast the speaker has played for 32 seconds.
func (s *speaker) casting(t *testing.T) *cast {
	t.Helper()
	ctx, cancel := context.WithCancelCause(t.Context())
	t.Cleanup(func() { cancel(nil) })
	c := &cast{ctx: ctx, cancel: cancel, line: lend.NewLine(), seeks: make(chan recovery.Seek)}
	t.Cleanup(c.line.Leave)
	c.now = latest.New(view{status: &castorv1.CastStatus{State: &castorv1.CastStatus_Casting{Casting: &castorv1.CastingStatus{Attempt: 1}}}})
	c.device.Store(lend.NewDevice(c.line, media.Capabilities{}, func() {}, c.heard))
	go func() {
		for {
			select {
			case cmd := <-c.line.Outbox():
				c.line.Answer(s.answer(cmd.GetCall()))
			case seek := <-c.seeks:
				if s.live {
					seek.Accepted <- recovery.ErrNoPosition
					continue
				}
				s.record(fmt.Sprintf("move %s held %t", seek.At, seek.Hold))
				seek.Leaving()
				seek.Accepted <- nil
			case <-c.line.Done():
				return
			}
		}
	}()
	s.play(t, c)
	time.Sleep(2 * time.Second)
	return c
}

func (s *speaker) play(t *testing.T, c *cast) {
	t.Helper()
	if err := c.device.Load().Play(t.Context(), playback.Request{URL: &url.URL{Scheme: "http", Host: "castor"}, Stream: playback.Progressive(media.MPEGTS, playback.Finite(time.Hour), false)}); err != nil {
		t.Fatal(err)
	}
	c.device.Load().Position(t.Context())
}

func shows(t *testing.T, c *cast, at time.Duration, paused bool) {
	t.Helper()
	now, _ := c.now.Load()
	head := now.status.GetCasting().GetPlayhead()
	if head.GetPosition().AsDuration() != at || head.GetPaused() != paused || head.GetDuration().AsDuration() != time.Hour {
		t.Errorf("the playhead shows %v, want %s of the hour, paused %t", head, at, paused)
	}
}

// Gigaset's speakers answer Pause with UPnP 401.
func pauseless() *mediav1.DeviceError {
	return &mediav1.DeviceError{Error: &mediav1.DeviceError_Unsupported_{Unsupported: &mediav1.DeviceError_Unsupported{Cause: "UPnPError 401 Invalid Action"}}}
}

func TestADeviceWithoutAPauseIsStoppedWhereItPlaysAndResumedFromThere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &speaker{refusal: pauseless()}
		c := s.casting(t)
		ctx := t.Context()
		if err := c.hold(ctx, true); err != nil {
			t.Fatalf("the viewer's pause: %v", err)
		}
		s.did(t, "the pause", "pause", "move 32s held true", "stop")
		shows(t, c, 32*time.Second, true)

		if err := c.hold(ctx, true); err != nil {
			t.Errorf("a second pause: %v", err)
		}
		s.did(t, "a second pause")

		if err := c.seek(45 * time.Second); err != nil {
			t.Fatal(err)
		}
		s.did(t, "a seek while paused", "move 45s held true")
		shows(t, c, 45*time.Second, true)

		if err := c.hold(ctx, false); err != nil {
			t.Fatal(err)
		}
		s.did(t, "the resume", "move 45s held false")
		shows(t, c, 45*time.Second, false)

		if err := c.hold(ctx, true); !errors.Is(err, lend.ErrNotPlaying) {
			t.Errorf("a pause before the next stream reached the device: %v, want %v", err, lend.ErrNotPlaying)
		}
		s.play(t, c)
		if err := c.seek(50 * time.Second); err != nil {
			t.Fatal(err)
		}
		s.did(t, "a seek of the resumed cast", "move 50s held false")
	})
}

func TestAPauseCastorCannotMakeAnotherWayIsRefused(t *testing.T) {
	for name, s := range map[string]*speaker{
		"the device has a pause and refused it": {refusal: &mediav1.DeviceError{Error: &mediav1.DeviceError_Message{Message: "busy"}}},
		"the media is live":                     {refusal: pauseless(), live: true},
	} {
		synctest.Test(t, func(t *testing.T) {
			c := s.casting(t)
			if err := c.hold(t.Context(), true); err == nil {
				t.Errorf("%s: the pause was taken", name)
			}
			s.did(t, name, "pause")
			shows(t, c, 30*time.Second, false)
		})
	}
}

func TestAParkedCastEndsWithItsLender(t *testing.T) {
	for _, parked := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			c := (&speaker{refusal: pauseless()}).casting(t)
			if parked {
				if err := c.hold(t.Context(), true); err != nil {
					t.Fatal(err)
				}
			}
			c.leave()
			if ended := errors.Is(context.Cause(c.ctx), lend.ErrLenderLeft); ended != parked {
				t.Errorf("parked %t, the cast ended with its lender %t", parked, ended)
			}
		})
	}
}
