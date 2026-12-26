package device

import (
	"context"
	"errors"
	"testing"
	"time"
)

type seeking struct {
	leaseDevice
	at time.Duration
}

func (s *seeking) Seek(_ context.Context, at time.Duration) error { s.at = at; return nil }

type seekingFamily struct {
	leaseFamily
	device Device
}

func (f *seekingFamily) Connect(context.Context, Info) (Device, error) { return f.device, nil }

func TestAConnectedDeviceSeeksWhereItCan(t *testing.T) {
	f := &seekingFamily{}
	able, unable := &seeking{family: &f.leaseFamily}, &leaseDevice{family: &f.leaseFamily}
	for _, tt := range []struct {
		device Device
		want   error
	}{{able, nil}, {unable, ErrUnsupported}} {
		f.device = tt.device
		d := directoryWithFamilies(Registry{Families: []Family{f}, Timeout: time.Second})
		connected, err := d.Connect(t.Context(), Info{Type: "push", Address: "192.0.2.1"})
		if err != nil {
			t.Fatal(err)
		}
		if err := Seek(t.Context(), connected, time.Minute); !errors.Is(err, tt.want) {
			t.Errorf("Seek() = %v, want %v", err, tt.want)
		}
		_ = connected.Close()
	}
	if able.at != time.Minute {
		t.Errorf("the device was moved to %v, want 1m", able.at)
	}
}
