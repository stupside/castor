package source

import (
	"context"
	"log/slog"

	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source/timeline"
)

// Reader reads the links of one shape.
type Reader interface {
	Resolve(ctx context.Context, env Env, s Subject) (Resolution, error)

	// Timeline describes an input castor follows; a zero Reading goes directly to ffmpeg.
	Timeline(c Client, in media.Input, reads media.TrackKind) timeline.Reading

	// InputArgs is how ffmpeg and ffprobe open an input of this shape; nil when they need no telling.
	InputArgs(segmentRetries int) []string
}

// Format is a Reader for a document grammar, which links announce and bodies show.
type Format interface {
	Reader

	// Identity is the content type this format reads and the names a link announces it under.
	Identity() Identity

	// Recognize reports whether a body carries this format's signature, even when a sniffed head is incomplete.
	Recognize(body string) bool
}

// Identity is how a link says it carries one content type: a file extension, or a server-confirmed MIME type.
type Identity struct {
	ContentType string
	Extensions  []string
	MIMETypes   []string
}

// Env is what every format resolves with: the origin's client and the cast's height ceiling.
type Env struct {
	Client    Client
	MaxHeight media.HeightCap
	// AudioLanguages are tried in order before the source's default.
	AudioLanguages []string
}

// Choose is the rung a cast reads from origin, and says so: the one settled on earlier while it is offered, else the best under the ceiling.
func (e Env) Choose(ctx context.Context, origin Origin, s Subject, preferred func(a, b Rendition) int) Rendition {
	chosen := origin.Choose(e.MaxHeight, s.Ceiling, preferred)
	if settled, ok := origin.Settled(s.Chosen); ok {
		chosen = settled
	}
	level, msg := slog.LevelInfo, "rendition selected"
	if !e.MaxHeight.Admits(chosen.Height) {
		level, msg = slog.LevelWarn, "no rendition under the height cap; reading the shortest on offer and scaling it down"
	}
	slog.Log(ctx, level, msg,
		"height", chosen.Height, "cap", int(e.MaxHeight), "declared_bitrate", int64(chosen.Bitrate), "ceiling", int64(s.Ceiling),
		"representation", chosen.Representation,
		"renditions", len(origin.Renditions))
	return chosen
}

// Settled is the rung of o that settled names, while the manifest still offers it.
func (o Origin) Settled(settled Rendition) (Rendition, bool) {
	// A CDN may sign addresses afresh in every listing, so rungs that declare the same are kept in case none has the address.
	var alike []Rendition
	for _, r := range o.Renditions {
		switch {
		case settled.Representation != "":
			if r.Representation == settled.Representation {
				return r, true
			}
		case settled.URL != nil && r.URL != nil:
			if r.URL.String() == settled.URL.String() {
				return r, true
			}
			if r.declaresSame(settled) {
				alike = append(alike, r)
			}
		}
	}
	for _, r := range alike {
		if r.URL.Host == settled.URL.Host && r.URL.EscapedPath() == settled.URL.EscapedPath() {
			return r, true
		}
	}
	if len(alike) == 0 {
		return Rendition{}, false
	}
	return alike[0], true
}

// Subject is the link a format resolves, what is known of its origin so far, the rung already settled on, and the most the device may be asked to take.
type Subject struct {
	Stream  Stream
	Origin  Origin
	Chosen  Rendition
	Ceiling media.Bitrate
}
