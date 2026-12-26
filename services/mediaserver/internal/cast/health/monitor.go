package health

import (
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// Monitor is one subject under watch.
type Monitor struct {
	// Subject is what's being waited on (e.g. "playback gate", "HLS playlist").
	Subject string

	// Phase is how far the cast has got, which decides what each verdict asks for.
	Phase Phase

	// Producer is the source read or encoder; a nil port is unmeasured, not absent.
	Producer Producer

	// Telemetry is the producer's pace (nil where rate is not judged).
	Telemetry Telemetry

	// Audience is the device side (nil until device holds URL).
	Audience Audience

	// Served maps the bytes the device took to media (nil where unmeasured).
	Served Telemetry

	// Published is how far into the media a device can fetch where that trails what is made, nil where it does not.
	Published func() time.Duration

	// Fed is castor waiting on Served's output with input for it; nil where castor feeds nothing.
	Fed func() bool

	// Player is the device's account of its own playback, nil where none plays.
	Player Player

	// Holdable says whether the attempt can pause this playback.
	Holdable bool

	// Switchable is a delivery whose rate can change mid-play.
	Switchable bool

	// MaxBitrate bounds the rate asked of the device, zero for none.
	MaxBitrate media.Bitrate

	// Asked is the rate the delivery is made at already, which the watch starts from; zero for none.
	Asked media.Bitrate

	// Climb is how long the cast plays well before a better link is tried, zero for never.
	Climb time.Duration

	// Lead is the transcription frontier (nil if no burn-in).
	Lead Lead

	// Landed is the artifact's own size, so the gate opens on the artifact rather than the producer.
	Landed func() (int64, error)

	// Grace is how long the artifact may take; zero waits on it alone.
	Grace time.Duration
}

// Producer is what makes the watched bytes: when it ended, and what it printed.
type Producer interface {
	Done() <-chan struct{}
	Evidence() []string
}

// Telemetry is a producer's media pace, judged in media rather than bytes a muxer pads.
type Telemetry interface {
	Progress() media.Progress
	Err() error
}

// Lead is how far a transcription has committed, in seconds of media, and whether it has finished.
type Lead interface {
	LatestEnd() float64
	Done() bool
}

// Audience is what the device took, to tell a pause from a device gone.
type Audience interface {
	Transfer() Transfer
}

// Transfer is what the device took of its current fetch, all of one observation.
type Transfer struct {
	Bytes int64
	// Last is when the last byte moved.
	Last  time.Time
	Fetch Fetch
}

// Fetch is one time the device asked for the stream. The zero value is the stream from its start.
type Fetch struct {
	// Began is where in the program the fetch begins; a seek moves it.
	Began time.Duration
	// Buffer is what its bytes are counted in.
	Buffer Buffer
	serial int
}

// Buffer is one making of the stream.
type Buffer struct {
	Began  time.Duration
	serial int
}

// Restart is the fetch after f, of a stream made again from at.
func (f Fetch) Restart(at time.Duration) Fetch {
	serial := f.serial + 1
	return Fetch{Began: at, Buffer: Buffer{Began: at, serial: serial}, serial: serial}
}

// Replay is the fetch after f, from at in the same buffer.
func (f Fetch) Replay(at time.Duration) Fetch {
	return Fetch{Began: at, Buffer: f.Buffer, serial: f.serial + 1}
}
