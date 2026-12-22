package teardown_test

import (
	"errors"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
)

// Releasing runs last acquired first, and reports every failure.
func TestReleasesRunLastAcquiredFirstAndReportEveryFailure(t *testing.T) {
	var order []string
	first, last := errors.New("first failed"), errors.New("last failed")
	r := teardown.NewScope(t.Context())
	r.Push(func() error { order = append(order, "workspace"); return first })
	r.Push(func() error {
		order = append(order, "read")
		return nil
	})
	r.Push(func() error { order = append(order, "encoder"); return last })

	err := r.Release()
	if want := []string{"encoder", "read", "workspace"}; !slices.Equal(order, want) {
		t.Errorf("released %v, want %v", order, want)
	}
	if !errors.Is(err, first) || !errors.Is(err, last) {
		t.Errorf("release = %v, want both failures", err)
	}
	if err := r.Release(); err != nil || len(order) != 3 {
		t.Errorf("a second release ran something again (%v, %v)", err, order)
	}
}

func TestScopeJoinsAllUsersBeforeReleasingAnyStorage(t *testing.T) {
	r := teardown.NewScope(t.Context())
	workerFailure := errors.New("worker failed")
	storageFailure := errors.New("storage close failed")
	stopped, joined, released := 0, 0, 0
	for range 2 {
		r.Worker(func() { stopped++ }, func() error {
			if stopped != 2 {
				t.Errorf("joined before all stop requests: %d", stopped)
			}
			if released != 0 {
				t.Error("storage released while a worker still owns it")
			}
			joined++
			return workerFailure
		})
		// A resource acquired later must still outlive every worker, regardless
		// of where its release falls in the acquisition order.
		r.Push(func() error {
			if joined != 2 {
				t.Errorf("released storage with %d workers joined", joined)
			}
			released++
			return storageFailure
		})
	}
	// The coordinator signals before joining its own operations.
	r.Signal()
	err := r.Release()
	if !errors.Is(err, workerFailure) || !errors.Is(err, storageFailure) {
		t.Fatalf("lost shutdown failure: %v", err)
	}
	if err := r.Release(); err != nil || stopped != 2 || joined != 2 || released != 2 {
		t.Fatalf("shutdown repeated: stops=%d joins=%d releases=%d err=%v", stopped, joined, released, err)
	}
}

func TestShutdownJoinsWorkersRegisteredByAnOutstandingRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := teardown.NewScope(t.Context())
		failure := errors.New("previous seek failed to close")
		finish := make(chan struct{})
		stopped, joined := false, false
		r.Push(func() error {
			if !joined {
				t.Error("storage released before the previous seek joined")
			}
			return nil
		})
		r.Publication(func() error {
			<-finish
			r.Worker(func() { stopped = true }, func() error {
				if !stopped {
					t.Error("late worker joined before it was stopped")
				}
				joined = true
				return failure
			})
			return nil
		})
		done := make(chan error, 1)
		go func() { done <- r.Release() }()
		synctest.Wait()
		close(finish)
		if err := <-done; !errors.Is(err, failure) {
			t.Fatalf("lost late shutdown failure: %v", err)
		}
		if err := r.Release(); err != nil {
			t.Fatalf("second release: %v", err)
		}
	})
}

func TestRetiredSeeksJoinBeforeStorageRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		attempt := teardown.NewScope(t.Context())
		previous := attempt.Child()
		failed := errors.New("seek cleanup failed")
		unblock := make(chan struct{})
		previous.Push(func() error { <-unblock; return failed })
		previous.Retire()
		released := false
		attempt.Push(func() error { released = true; return nil })
		done := make(chan error, 1)
		go func() { done <- attempt.Release() }()
		synctest.Wait()
		if released {
			t.Fatal("storage released before seek cleanup")
		}
		close(unblock)
		if err := <-done; !errors.Is(err, failed) || !released {
			t.Fatalf("released=%v err=%v", released, err)
		}
	})
}

func TestAChildIsStoppedAndReleasedWithItsParentUnlessItWasBefore(t *testing.T) {
	attempt := teardown.NewScope(t.Context())
	var order []string
	attempt.Push(func() error { order = append(order, "attempt"); return nil })
	failed := errors.New("read failed to close")
	open := func(name string, err error) *teardown.Scope {
		child := attempt.Child()
		child.Worker(func() { order = append(order, "stop "+name) }, func() error { return nil })
		child.Push(func() error { order = append(order, name); return err })
		return child
	}
	seek, read := open("seek", nil), open("read", failed)
	if err := seek.Release(); err != nil {
		t.Fatal(err)
	}
	attempt.Signal()
	if err := attempt.Release(); !errors.Is(err, failed) {
		t.Errorf("release = %v, want the child's failure", err)
	}
	if want := []string{"stop seek", "seek", "stop read", "read", "attempt"}; !slices.Equal(order, want) {
		t.Errorf("released %v, want %v", order, want)
	}
	read.Retire()
	started := false
	attempt.Child().Worker(func() { started = true }, func() error { return nil })
	if !started {
		t.Error("a child opened during shutdown was not told to stop")
	}
}
