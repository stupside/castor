package device

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

// stub is a family that locates every address as given and connects nothing.
type stub struct{}

func (stub) Type() Type { return "push" }

func (stub) Discover(context.Context) ([]Info, error) { return nil, nil }

func (stub) Locate(_ context.Context, address string) (string, error) { return address, nil }

func (stub) Connect(context.Context, Info) (Device, error) {
	return nil, errors.New("stub devices do not connect")
}

func TestAPinnedDeviceWithNoNameIsNamedByItsHost(t *testing.T) {
	for _, tt := range []struct {
		target Info
		want   string
	}{
		{Info{Type: "push", Address: "http://192.168.0.5:9197/desc.xml"}, "192.168.0.5"},
		{Info{Type: "push", Address: "192.168.0.3:8060", Name: "Bedroom"}, "Bedroom"},
	} {
		_, info, err := (Registry{Families: []Family{stub{}}, Timeout: time.Second}).locate(t.Context(), tt.target)
		if err != nil {
			t.Fatalf("locate(%+v) error = %v", tt.target, err)
		}
		if info != (Info{Name: tt.want, Type: "push", Address: tt.target.Address}) {
			t.Errorf("locate(%+v) = %+v, want it labelled %q", tt.target, info, tt.want)
		}
	}
}

type unresponsive struct{ stub }

func (unresponsive) Connect(ctx context.Context, _ Info) (Device, error) {
	<-ctx.Done()
	return nil, context.Cause(ctx)
}

func TestConnectingAnUnresponsiveDeviceUsesTheNetworkBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		start := time.Now()
		_, err := (Registry{
			Families: []Family{unresponsive{}},
			Timeout:  time.Second,
		}).Connect(ctx, Info{Type: "push", Address: "10.0.0.9"})
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != time.Second {
			t.Fatalf(
				"Connect = %v after %s, want deadline exceeded within the one-second network budget", err,
				time.Since(start),
			)
		}
	})
}

// slowToPrepare is a device that takes a minute to be ready once connected.
type slowToPrepare struct {
	idle
	closed *bool
}

func (slowToPrepare) Prepare(ctx context.Context) error {
	select {
	case <-time.After(time.Minute):
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

func (d slowToPrepare) Close() error { *d.closed = true; return nil }

type installing struct {
	stub
	closed *bool
}

func (f installing) Connect(context.Context, Info) (Device, error) {
	return slowToPrepare{closed: f.closed}, nil
}

func TestADeviceIsPreparedForLongerThanAConnectionTakes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		closed := false
		reach := Registry{Families: []Family{installing{closed: &closed}}, Timeout: time.Second}
		if _, err := reach.Connect(t.Context(), Info{Type: "push", Address: "10.0.0.9"}); err != nil || closed {
			t.Errorf("Connect = %v, closed %t; want the device once it is prepared", err, closed)
		}
		stopped := errors.New("cast stopped")
		ctx, stop := context.WithCancelCause(t.Context())
		time.AfterFunc(10*time.Second, func() { stop(stopped) })
		if _, err := reach.Connect(ctx, Info{Type: "push", Address: "10.0.0.9"}); !errors.Is(err, stopped) || !closed {
			t.Errorf("Connect = %v, closed %t; want the cast's stop, with the connection let go", err, closed)
		}
	})
}
