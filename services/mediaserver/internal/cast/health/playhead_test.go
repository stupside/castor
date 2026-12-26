package health

import (
	"testing"
	"time"
)

func TestPlayTrailMeasuresPaceFromThePlayhead(t *testing.T) {
	const every = 5 * time.Second
	trail := newPlayTrail()
	start := time.Now()
	for i := range time.Duration(7) {
		trail.add(i*every/2, start.Add(i*every))
	}
	if pace, known := trail.rate(start.Add(6 * every)); !known || pace < 0.49 || pace > 0.51 {
		t.Fatalf("pace = %v, %v; want a device playing half real time", pace, known)
	}
	if _, known := trail.rate(start.Add(6*every + paceSpan)); known {
		t.Error("a pace older than the span still stands")
	}
}

func TestAHoldCountsEveryTimeItWasOn(t *testing.T) {
	var h Hold
	start := time.Now()
	h.Set(false, start)
	h.Set(true, start)
	// Set again as it is, it goes on.
	h.Set(true, start.Add(time.Second))
	h.Set(false, start.Add(3*time.Second))
	h.Set(true, start.Add(10*time.Second))
	if got := h.For(start.Add(12 * time.Second)); !h.On() || got != 5*time.Second {
		t.Errorf("held %v (on %t), want 3s then 2s so far", got, h.On())
	}
}
