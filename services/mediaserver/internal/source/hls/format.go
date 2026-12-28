// Package hls is castor's HLS reader: resolves a playlist to the rendition a cast reads.
package hls

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/stupside/castor/services/mediaserver/internal/ffmpeg"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source"
	"github.com/stupside/castor/services/mediaserver/internal/source/timeline"
)

// Format is HLS as a source.Format.
type Format struct {
	// ProbeRendition measures a variant when its master omits RESOLUTION.
	ProbeRendition func(context.Context, *url.URL, http.Header) (media.ProbeInfo, error)
}

var _ source.Format = Format{}

func (Format) Identity() source.Identity {
	return source.Identity{
		ContentType: media.HLS,
		Extensions:  []string{".m3u8"},
		MIMETypes: []string{
			"application/vnd.apple.mpegurl", "application/x-mpegurl", "audio/mpegurl", "audio/x-mpegurl",
		},
	}
}

// InputArgs names the demuxer, since it refuses odd names, and reads unseekable, or it walks byte ranges without delivering them.
// Each segment opens its own connection: a proxy may close an idle one unannounced, and a reader reusing it hangs until its deadline.
func (Format) InputArgs(segmentRetries int) []string {
	return append([]string{
		"-f", ffmpeg.FormatHLS, "-http_seekable", "0", "-http_persistent", "0",
	}, ffmpeg.HLSTolerances(segmentRetries)...)
}

const (
	// signature is the required first line of every playlist.
	signature = timeline.TagHeader
	// renditionDeclaration declares a rendition with its own attributes (multivariant only).
	renditionDeclaration = "#EXT-X-STREAM-INF"
)

// Recognize identifies a playlist by its signature without parsing the whole document.
func (Format) Recognize(body string) bool {
	return strings.Contains(body, signature)
}

// Timeline follows every media playlist: castor reads its segments ahead of the reader, several at once.
func (Format) Timeline(c source.Client, in media.Input, _ media.TrackKind) timeline.Reading {
	return timeline.Reading{
		Source:  follower{source.Upstream{Client: c, Home: in.URL, Headers: in.Headers}},
		Decoder: Decoder{},
	}
}

// follower reads the origin's current window of one media playlist, and the media it lists.
type follower struct{ source.Upstream }

func (f follower) Window(ctx context.Context) (timeline.Window, error) {
	body, from, status, err := f.Client.Fetch(ctx, f.Home, f.Headers)
	if err != nil {
		return timeline.Window{}, &timeline.Failure{Status: status, Err: err}
	}
	return ParseWindow(body, from)
}

// ParseWindow is what a media playlist that arrived from from lists.
func ParseWindow(body string, from *url.URL) (timeline.Window, error) {
	if multivariant(body) {
		return timeline.Window{}, fmt.Errorf("%s names renditions instead of listing segments", from.Redacted())
	}
	listed, err := scanMedia(body, from)
	if err != nil {
		return timeline.Window{}, err
	}
	return timeline.Window{From: from, Segments: listed.segments, Closed: listed.closed, Start: listed.start}, nil
}
