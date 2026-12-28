package cast

import (
	"testing"

	"connectrpc.com/connect"
	"golang.org/x/sync/semaphore"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
	castorv1 "github.com/stupside/castor/gen/castor/v1"
	"github.com/stupside/castor/internal/admission"
)

func TestWatchRejectsAtCapacityBeforeFindingCast(t *testing.T) {
	s := &Service{ctx: t.Context(), watchers: semaphore.NewWeighted(256), resolutions: admission.New(t.Context(), 16)}
	for range 256 {
		if !s.watchers.TryAcquire(1) {
			t.Fatal("cannot occupy capacity")
		}
		defer s.watchers.Release(1)
	}
	err := s.Watch(t.Context(), &castorv1.WatchRequest{CastId: "missing"}, nil)
	if connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("capacity = %v", err)
	}
}

func TestResolveRejectsAtCapacity(t *testing.T) {
	s := &Service{ctx: t.Context(), watchers: semaphore.NewWeighted(256), resolutions: admission.New(t.Context(), 16)}
	for range 16 {
		release, err := s.resolutions.Take()
		if err != nil {
			t.Fatal("cannot occupy capacity")
		}
		defer release()
	}
	_, err := s.Resolve(t.Context(), &castorv1.ResolveRequest{})
	if connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("capacity = %v", err)
	}
}

func TestCastsStartWhileEveryResolutionSlotIsTaken(t *testing.T) {
	s := New(&mediav1.PlaybackSettings{}, busyDevice{interruptedTarget{cancel: func() {}}}, nil, nil)
	defer s.Drain(t.Context())
	for range resolutionCapacity {
		release, err := s.resolutions.Take()
		if err != nil {
			t.Fatal(err)
		}
		defer release()
	}
	if _, err := s.Cast(t.Context(), &castorv1.CastRequest{}); err != nil {
		t.Errorf("Cast = %v, want page resolutions to leave casts room to start", err)
	}
}
