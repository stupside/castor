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
	// Playhead is where the device says it plays; a device that cannot say answers with ok false.
	health.Playhead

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
	// Asked hears each time the device asks for Stream from a position in time, nil for a device not told that it may.
	Asked <-chan struct{}
}
