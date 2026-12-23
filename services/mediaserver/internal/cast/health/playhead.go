package health

import (
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/media"
)

const (
	paceSpan   = 30 * time.Second
	stallBelow = 0.9
	keepsAbove = 0.97
)

// Player is a device that keeps account of its own playback.
type Player interface {
	Playback() Playback
}

// Playback is where a device last said it plays, and how long it has been held since it took its stream.
type Playback struct {
	At time.Duration
	// Asked is when it was asked for At, zero until it has answered.
	Asked time.Time
	// Stopped is held by anyone, Castor held by castor; both run while castor and the viewer hold it.
	Stopped, Castor Hold
	// Viewer is a device its viewer holds, whoever else does.
	Viewer bool
}

// Hold is how long a device has been held, over every hold so far.
type Hold struct {
	since time.Time
	ended time.Duration
}

// Set starts or ends a hold at now; one that is as it was goes on.
func (h *Hold) Set(on bool, now time.Time) {
	switch {
	case on && h.since.IsZero():
		h.since = now
	case !on && !h.since.IsZero():
		h.ended += now.Sub(h.since)
		h.since = time.Time{}
	}
}

func (h Hold) On() bool { return !h.since.IsZero() }

func (h Hold) For(now time.Time) time.Duration {
	if !h.On() {
		return h.ended
	}
	return h.ended + now.Sub(h.since)
}

// playTrail measures the media a device plays per second of wall clock from what it says of its playhead.
type playTrail struct {
	heads  media.Trail
	pace   float64
	paceAt time.Time
	// at is what the device last said, when asked.
	at    time.Duration
	asked time.Time
	// moving is a playhead seen advancing since the trail last started; before, the device is still opening the stream.
	moving bool
}

func newPlayTrail() playTrail { return playTrail{heads: media.Trail{Span: paceSpan}} }

func (p *playTrail) add(at time.Duration, asked time.Time) {
	if !asked.After(p.asked) {
		return
	}
	p.moving = p.moving || !p.asked.IsZero() && at > p.at
	p.at, p.asked = at, asked
	if !p.moving {
		// The time a device takes to start playing says nothing of its link.
		return
	}
	p.heads.Add(asked, at.Seconds())
	if pace, known := p.heads.Rate(0.75); known {
		p.pace, p.paceAt = pace, asked
	}
}

// rate is the pace over the last paceSpan, false while it is unmeasured or stale.
func (p *playTrail) rate(now time.Time) (float64, bool) {
	return p.pace, !p.paceAt.IsZero() && now.Sub(p.paceAt) < paceSpan
}
