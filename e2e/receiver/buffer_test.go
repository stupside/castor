package receiver

import (
	"bytes"
	"io"
	"testing"
	"testing/synctest"
	"time"
)

// pesPacket is one transport packet opening a PES with the given presentation time.
func pesPacket(pts time.Duration) []byte {
	pkt := make([]byte, tsPacket)
	for i := range pkt {
		pkt[i] = 0xff
	}
	pkt[0], pkt[1], pkt[2], pkt[3] = tsSync, 0x40|0x01, 0x00, 0x10
	ticks := int64(pts * 90000 / time.Second)
	copy(pkt[4:], []byte{0, 0, 1, 0xe0, 0, 0, 0x80, 0x80, 5,
		byte(0x21 | (ticks>>29)&0x0e), byte(ticks >> 22), byte(0x01 | (ticks>>14)&0xfe), byte(ticks >> 7),
		byte(0x01 | (ticks<<1)&0xfe)})
	return pkt
}

func TestTheClockFollowsThePresentationTimesItReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c clock
		stream := bytes.Join(
			[][]byte{pesPacket(10 * time.Second), make([]byte, tsPacket), pesPacket(12 * time.Second)},
			nil,
		)
		// Padding without the sync byte is skipped to the next packet.
		stream[tsPacket] = 0
		if _, err := io.Copy(io.Discard, &timed{r: bytes.NewReader(stream), clock: &c}); err != nil {
			t.Fatal(err)
		}
		if left, ok := c.buffered(time.Now()); !ok || left != 2*time.Second {
			t.Errorf("buffered = %v, %t; want the 2s of media between the first and last timestamps", left, ok)
		}
		c.hold(true)
		time.Sleep(50 * time.Millisecond)
		if held, _ := c.buffered(time.Now()); held != 2*time.Second {
			t.Errorf("buffered fell to %v while held, want the clock stopped", held)
		}
		c.hold(false)
		time.Sleep(50 * time.Millisecond)
		if left, _ := c.buffered(time.Now()); left != 1950*time.Millisecond {
			t.Errorf("buffered = %v once playing again, want 1.95s", left)
		}
	})
}

func TestClockPlaysWhatItWasGivenAtMostAndStopsWhileHeld(t *testing.T) {
	var c clock
	now := time.Now()
	c.started, c.first, c.latest = now, 0, 10*time.Second
	if got := c.played(now.Add(4 * time.Second)); got != 4*time.Second {
		t.Errorf("played = %v, want 4s", got)
	}
	if got := c.played(now.Add(30 * time.Second)); got != 10*time.Second {
		t.Errorf("played = %v, want what it was given, 10s", got)
	}
	c.held, c.heldSince = 0, now.Add(2*time.Second)
	if got := c.played(now.Add(8 * time.Second)); got != 2*time.Second {
		t.Errorf("played while held = %v, want it stopped at 2s", got)
	}
}

func TestAJumpRestartsTheClockAtThePositionWithoutEarlierPauses(t *testing.T) {
	var c clock
	now := time.Now()
	c.started, c.latest, c.held = now, 10*time.Second, 3*time.Second
	c.restart(30 * time.Second)
	if got := c.played(now); got != 30*time.Second {
		t.Errorf("played before anything landed = %v, want the position jumped to", got)
	}
	c.observe(31 * time.Second)
	c.observe(40 * time.Second)
	if got := c.played(c.started.Add(4 * time.Second)); got != 34*time.Second {
		t.Errorf("played = %v, want 30s plus the 4s since", got)
	}
	if got := c.taken(); got != 39*time.Second {
		t.Errorf("taken = %v, want 30s plus the 9s landed", got)
	}
}
