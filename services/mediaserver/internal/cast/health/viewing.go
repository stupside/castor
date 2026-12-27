package health

import "time"

// viewing is where the device plays, and how fast.
type viewing struct {
	// playing is a reading taken while a device played; only those place the viewer.
	playing bool
	// began is where in the program the device's current fetch began; played is how long it has played since, less the time it was held.
	began  time.Duration
	played time.Duration
	// dry is how much of played the device had nothing to play, by the clock.
	dry time.Duration
	// head is where the device says it has played to, when it says.
	head      time.Duration
	headKnown bool

	pace      float64
	paceKnown bool
}

// at is where the device has played to by the clock.
func (v viewing) at() time.Duration { return v.began + v.played }

// Reached is where the viewer got to: the device's word where it says, else the clock; false unless a device played.
func (v viewing) Reached() (time.Duration, bool) {
	if v.headKnown {
		return v.head, v.playing
	}
	return v.at(), v.playing
}

// holding is who holds the device, and for how long castor has.
type holding struct {
	// holdable is a device the watch may pause; paused is one castor holds, for sincePause, and held is every such hold so far.
	holdable   bool
	paused     bool
	sincePause time.Duration
	held       time.Duration
	// viewerHeld is a device its viewer holds, which castor neither judges nor commands.
	viewerHeld bool
}

// viewingMeter keeps what the device said and was held before its current fetch, which counts for nothing since.
type viewingMeter struct {
	since           time.Time
	fetchedAt       time.Time
	castor, stopped time.Duration
	trail           playTrail
	dry             time.Duration
	// seen is how long the device had been held by the last reading.
	seen time.Duration
}

func newViewingMeter(p Playback, now time.Time) viewingMeter {
	stopped := p.Stopped.For(now)
	return viewingMeter{since: now, castor: p.Castor.For(now), stopped: stopped, trail: newPlayTrail(), seen: stopped}
}

// heldSinceLast is how long the device was held since the last reading, any of which starts its pace over.
func (t *viewingMeter) heldSinceLast(p Playback, now time.Time) time.Duration {
	stopped := p.Stopped.For(now)
	held := stopped - t.seen
	t.seen = stopped
	if held > 0 {
		t.trail = newPlayTrail()
	}
	return held
}

// read places the viewer of a fetch that began at began.
func (t *viewingMeter) read(p Playback, now time.Time, began time.Duration, fetched bool) viewing {
	v := viewing{playing: true, began: began}
	// What it was asked before this fetch began is of the last one.
	if v.headKnown = !p.Asked.Before(t.since); v.headKnown {
		v.head = p.At
	}
	if !p.Stopped.On() {
		if v.headKnown {
			t.trail.add(v.head, p.Asked)
		}
		v.pace, v.paceKnown = t.trail.rate(now)
	}
	if fetched && t.fetchedAt.IsZero() {
		// Only the part of a hold after the first byte counts against playback.
		t.fetchedAt = now
		t.stopped = p.Stopped.For(now)
	}
	if !t.fetchedAt.IsZero() {
		v.played = now.Sub(t.fetchedAt) - (p.Stopped.For(now) - t.stopped)
	}
	return v
}

// ranDry is how long the device has had nothing to play, now that the clock has it at at and what it took ends at took.
func (t *viewingMeter) ranDry(at, took time.Duration) time.Duration {
	t.dry = max(t.dry, at-took)
	return t.dry
}

func (t *viewingMeter) holding(p Playback, now time.Time) holding {
	h := holding{paused: p.Castor.On(), viewerHeld: p.Viewer, held: p.Castor.For(now) - t.castor}
	if h.paused {
		h.sincePause = min(now.Sub(p.Castor.since), now.Sub(t.since))
	}
	return h
}
