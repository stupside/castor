// Package captions turns the text renditions a source published into one caption file a device can show.
package captions

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/source"
	"github.com/stupside/castor/services/mediaserver/internal/source/hls"
	"github.com/stupside/castor/services/mediaserver/internal/source/timeline"
)

// Matches returns published captions in preference order, including alternative tracks
// in the same language so a broken track does not hide another usable one.
func Matches(available []source.Caption, languages []string) []source.Caption {
	var matches []source.Caption
	seen := make([]bool, len(available))
	for _, language := range languages {
		for i, c := range available {
			if !seen[i] && source.SameLanguage(c.Language, language) {
				matches = append(matches, c)
				seen[i] = true
			}
		}
	}
	return matches
}

const (
	maxCaptionSegments = 2048
	maxCaptionBytes    = 8 << 20
	captionDeadline    = 30 * time.Second
)

// readRange is the part of a resource r names, refusing more than limit bytes.
func readRange(ctx context.Context, client source.Client, u *url.URL, headers http.Header, r timeline.Range, limit int) (string, error) {
	if r.Length > int64(limit) {
		return "", fmt.Errorf("captions exceed %d bytes", maxCaptionBytes)
	}
	body, err := client.Read(ctx, u, headers, r)
	if err != nil {
		return "", err
	}
	defer func() { _ = body.Close() }()
	b, err := io.ReadAll(body)
	return string(b), err
}

// FetchAt normalizes mapped captions against the first timestamp of the video.
// A nil origin means no shared clock has been established.
func FetchAt(ctx context.Context, client source.Client, c source.Caption, headers http.Header, origin *time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, captionDeadline)
	defer cancel()
	if c.URL == nil {
		return "", fmt.Errorf("caption URL is missing")
	}
	bytes := 0
	fetch := func(u *url.URL) (string, *url.URL, error) {
		if err := ctx.Err(); err != nil {
			return "", u, err
		}
		body, from, _, err := client.Fetch(ctx, u, headers)
		if err != nil {
			return "", from, err
		}
		if err := ctx.Err(); err != nil {
			return "", from, err
		}
		if len(body) > maxCaptionBytes-bytes {
			return "", from, fmt.Errorf("captions exceed %d bytes", maxCaptionBytes)
		}
		bytes += len(body)
		if from == nil {
			from = u
		}
		return body, from, nil
	}
	key := func(_ context.Context, uri string) ([]byte, error) {
		u, err := url.Parse(uri)
		if err != nil {
			return nil, err
		}
		body, _, err := fetch(u)
		return []byte(body), err
	}
	read := func(segment timeline.Segment) (string, error) {
		u, err := url.Parse(segment.URI)
		if err != nil {
			return "", err
		}
		var body string
		if segment.Range.Length == 0 {
			body, _, err = fetch(u)
		} else {
			body, err = readRange(ctx, client, u, headers, segment.Range, maxCaptionBytes-bytes)
			bytes += len(body)
		}
		if err != nil {
			return "", err
		}
		clear, _, err := hls.Decoder{}.Segment(ctx, segment, []byte(body), key)
		return string(clear), err
	}
	body, from, err := fetch(c.URL)
	if err != nil {
		return "", fmt.Errorf("reading captions: %w", err)
	}
	var pieces []string
	if documentHeader(body, "WEBVTT") {
		pieces = []string{body}
	} else {
		if !documentHeader(body, "#EXTM3U") {
			return "", fmt.Errorf("caption document is neither WebVTT nor HLS")
		}
		listed, err := hls.ParseWindow(body, from)
		if err != nil {
			return "", fmt.Errorf("reading the caption playlist: %w", err)
		}
		// An immutable file cannot represent a rolling playlist. Refuse it explicitly
		// so it cannot suppress transcription after its initial window.
		if !listed.Closed {
			return "", fmt.Errorf("live source captions require timeline-following delivery")
		}
		if len(listed.Segments) > maxCaptionSegments {
			return "", fmt.Errorf("captions exceed %d segments", maxCaptionSegments)
		}
		for i, segment := range listed.Segments {
			if segment.Seam && i > 0 {
				return "", fmt.Errorf("caption discontinuity requires a new shared media clock")
			}
			piece, err := read(segment)
			if err != nil {
				return "", fmt.Errorf("reading caption segment: %w", err)
			}
			pieces = append(pieces, piece)
		}
	}
	for _, piece := range pieces {
		if !documentHeader(piece, "WEBVTT") {
			return "", fmt.Errorf("invalid WebVTT segment")
		}
		_, _, mapped := parse(piece)
		if headerHasMap(piece) && !mapped {
			return "", fmt.Errorf("invalid caption timestamp map")
		}
		if mapped && origin == nil {
			return "", fmt.Errorf("mapped captions require a measured media origin")
		}
	}
	start := time.Duration(0)
	if origin != nil {
		start = *origin
	}
	merged := merge(pieces, start)
	cues, _, _ := parse(merged)
	if len(cues) == 0 {
		return "", fmt.Errorf("captions contain no usable cues")
	}
	return merged, nil
}
