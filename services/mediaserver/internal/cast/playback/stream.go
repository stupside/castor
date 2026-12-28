package playback

import (
	"log/slog"
	"time"
)

// Timeline describes the part of the program left to play. Its zero value is
// a finite stream whose length is unknown.
type Timeline struct {
	duration time.Duration
	live     bool
}

func Live() Timeline { return Timeline{live: true} }

func Finite(remaining time.Duration) Timeline {
	return Timeline{duration: max(0, remaining)}
}

func (t Timeline) IsLive() bool          { return t.live }
func (t Timeline) Length() time.Duration { return t.duration }

// Stream describes the delivery the receiver was offered.
type Stream interface {
	Length() time.Duration
	IsLive() bool
	stream()
}

// Output is produced locally. An adapter cannot return a direct source.
type Output interface {
	Stream
	output()
}

func (Served) output()   {}
func (Playlist) output() {}

// Source is fetched directly from the origin, which owns seeking.
type Source struct {
	Timeline
	ContentType string
}

// Served is a single stream served by Castor.
type Served struct {
	Timeline
	ContentType string
	timeSeek    bool
}

// Progressive offers time seeks only for a stream of known length.
func Progressive(contentType string, timeline Timeline, timeSeek bool) Served {
	return Served{Timeline: timeline, ContentType: contentType, timeSeek: timeSeek}
}

func (s Served) TimeSeek() bool { return s.timeSeek && s.Length() > 0 }

// Playlist lets the receiver seek within the published segments.
type Playlist struct {
	Timeline
	Segments         string
	EmbeddedCaptions bool
}

func (Source) stream()   {}
func (Served) stream()   {}
func (Playlist) stream() {}

func (s Source) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("kind", "source"), slog.String("content_type", s.ContentType),
		slog.Duration("runtime", s.Length()), slog.Bool("live", s.IsLive()),
	)
}

func (s Served) LogValue() slog.Value {
	attrs := []slog.Attr{
		slog.String("kind", "served"),
		slog.String("content_type", s.ContentType),
		slog.Bool("live", s.IsLive()),
	}
	if s.Length() > 0 {
		attrs = append(attrs, slog.Duration("runtime", s.Length()), slog.Bool("time_seek", s.TimeSeek()))
	}
	return slog.GroupValue(attrs...)
}

func (p Playlist) LogValue() slog.Value {
	return slog.GroupValue(slog.String("kind", "playlist"), slog.Duration("runtime", p.Length()))
}

// Valid reports whether the stream describes a concrete receiver format.
// Only value variants can be serialized into a device command.
func Valid(stream Stream) bool {
	switch s := stream.(type) {
	case Source:
		return s.ContentType != ""
	case Served:
		return s.ContentType != ""
	case Playlist:
		return s.Segments != ""
	default:
		return false
	}
}
