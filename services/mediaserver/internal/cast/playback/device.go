// Package playback defines the contract between a cast and its receiver.
package playback

import (
	"context"
	"net/url"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// Device is what a cast plays on, connected for the whole cast by whoever lent it, who also closes it.
type Device interface {
	health.Player

	// Position asks the device where it plays, and whether it is held there; ok is false when it cannot say.
	Position(context.Context) (at time.Duration, paused, ok bool)

	Play(ctx context.Context, p Request) error

	AwaitEnd(ctx context.Context) error

	// Pause holds the device on its picture until Resume, while the read behind it gets ahead again.
	Pause(context.Context) error
	Resume(context.Context) error

	Capabilities() media.Capabilities
}

// Request is what a device is pointed at: the stream at URL, and the captions shown over it.
type Request struct {
	URL      *url.URL
	Captions []media.Caption
	Stream   Stream
	// Begins is where in the media the stream starts.
	Begins time.Duration
	// Seeks confirms receiver-side seeks on streams that support them.
	Seeks *SeekConfirmation
}
