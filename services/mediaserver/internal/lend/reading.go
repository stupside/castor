package lend

import (
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
)

// handed is the stream the device was last handed.
type handed struct {
	// begins is where in the whole media the stream begins, and runtime how long it lasts, zero where that is not known.
	begins, runtime time.Duration
	at              time.Time
	// seeks hears the device ask for the stream from a position, nil for one that is not told it may.
	seeks *playback.SeekConfirmation
	// direct is a stream the device fetches from its origin, so no delivery of castor's tells how it goes.
	direct bool
}

// readings is what the device said of its playback since it took its stream. Its owner guards it.
type readings struct {
	// Readings overlap: a newer one accepted makes the earlier ones worthless.
	requested, accepted uint64
	// askedAt is the last time anyone asked where the device plays.
	askedAt time.Time
	said    health.Playback
}

// ask is a new reading, to be given back to accept.
func (r *readings) ask(now time.Time) uint64 {
	r.requested++
	r.askedAt = now
	return r.requested
}

func (r *readings) accept(reading uint64) bool {
	if reading <= r.accepted {
		return false
	}
	r.accepted = reading
	return true
}

// drop makes every reading still under way worthless, as after a command the device had yet to obey when it was asked.
func (r *readings) drop() { r.accepted = r.requested }

// place notes that the device was at at, counted from the start of its stream, when it was asked.
func (r *readings) place(at time.Duration, asked time.Time) { r.said.At, r.said.Asked = at, asked }

// known is whether the device ever said where it plays.
func (r *readings) known() bool { return !r.said.Asked.IsZero() }
