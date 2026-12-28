package device

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
)

// nothing is a connection that ends for no reason it can tell.
func nothing() error { return nil }

func TestAnEndingIsDecidedByItsFirstFinish(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := NewEnding()
		first := errors.New("refused")
		e.Finish(first)
		e.Finish(nil)
		if err := AwaitEnding(
			t.Context(), e, make(chan struct{}), nothing, "Living Room", "closed",
		); !errors.Is(err, first) {
			t.Fatalf("AwaitEnding = %v, want the first end", err)
		}
	})
}

func TestAConnectionThatClosesNamesTheDeviceGoneUnlessTheEndWasReadFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gone := make(chan struct{})
		close(gone)
		if _, isGone := errors.AsType[*Gone](AwaitEnding(
			t.Context(), NewEnding(), gone, nothing, "Living Room", "the connection closed",
		)); !isGone {
			t.Error("a closed connection with no end read is not the device gone")
		}
		read := NewEnding()
		read.Finish(nil)
		if err := AwaitEnding(t.Context(), read, gone, nothing, "Living Room", "the connection closed"); err != nil {
			t.Errorf("AwaitEnding = %v, want the end that was read before the connection closed", err)
		}
	})
}

func TestAPlaybackNeverBegunNeverEndsButWithItsConnectionOrItsContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		cancel(errors.New("stopped"))
		if err := AwaitEnding(ctx, nil, make(chan struct{}), nothing, "Living Room", "closed"); err == nil ||
			err.Error() != "stopped" {
			t.Fatalf("AwaitEnding = %v, want the context's cause", err)
		}
	})
}

func TestAConnectionThatClosesTellsWhyTheDeviceIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gone := make(chan struct{})
		close(gone)
		reset := errors.New("connection reset by peer")
		g, isGone := errors.AsType[*Gone](AwaitEnding(t.Context(), NewEnding(), gone, func() error {
			return reset
		}, "Living Room", "the connection closed"))
		if !isGone || !errors.Is(g, reset) {
			t.Errorf("AwaitEnding = %v, want the device gone for the reason the connection gave", g)
		}
	})
}
