package receiver

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestSenderStopCancelsPlaybackAndIsNotSuccessfulCompletion(t *testing.T) {
	s := NewSession(t, Setup{Viewer: ToTheEnd{}})
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	s.stopPlayback = cancel
	s.Stop()
	s.Stop()
	if !errors.Is(context.Cause(ctx), errSenderStopped) {
		t.Fatal("STOP did not cancel playback")
	}
	if got := s.play(ctx, "http://example.invalid/video", "tape"); got != Stopped {
		t.Fatalf("stopped playback reported %v", got)
	}
	if len(s.received.Problems) != 0 {
		t.Fatalf("normal stop reported protocol errors: %v", s.received.Problems)
	}
}

func TestBufferedPlaybackDrainHonorsPauseAndStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewSession(t, Setup{})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		s.Hold(true)
		done := make(chan struct{})
		go func() { s.drain(ctx, time.Now(), 0); close(done) }()
		time.Sleep(40 * time.Millisecond)
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("paused playback drained")
		default:
		}
		cancel()
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("STOP did not interrupt buffered playback")
		}
	})
}

func TestAPlaybackJumpsOnce(t *testing.T) {
	s := NewSession(t, Setup{})
	_, leave := context.WithCancelCause(t.Context())
	s.TimeSeeks("TimeSeekRange.dlna.org", func(at time.Duration) string { return at.String() })
	s.leaveFetch = leave
	if !s.Jump(30 * time.Second) {
		t.Fatal("the first jump was refused")
	}
	if s.Jump(40 * time.Second) {
		t.Error("the second jump was taken")
	}
	if s.received.Seek.To != 30*time.Second || len(s.received.Problems) != 1 {
		t.Errorf(
			"jumped to %v with problems %v, want the first jump kept and the second reported", s.received.Seek.To,
			s.received.Problems,
		)
	}
}
