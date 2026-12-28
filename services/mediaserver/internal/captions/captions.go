// Package captions turns the text renditions a source published into one caption file a device can show.
package captions

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/stupside/castor/services/mediaserver/internal/source"
	"github.com/stupside/castor/services/mediaserver/internal/source/hls"
	"github.com/stupside/castor/services/mediaserver/internal/source/timeline"
)

// Matches returns published captions in preference order, every track of a language so a broken one hides none, its forced ones last.
func Matches(available []source.Caption, languages []string) []source.Caption {
	var matches []source.Caption
	seen := make([]bool, len(available))
	for _, language := range languages {
		for _, forced := range []bool{false, true} {
			for i, c := range available {
				if !seen[i] && c.Forced == forced && source.SameLanguage(c.Language, language) {
					matches = append(matches, c)
					seen[i] = true
				}
			}
		}
	}
	return matches
}

const (
	maxCaptionSegments = 8192
	maxCaptionBytes    = 8 << 20
	// parallelSegments keeps a film's worth of segments, a request each, within trackDeadline.
	parallelSegments = 8
	trackDeadline    = 20 * time.Second
	// totalDeadline bounds how long captions hold up a cast, however many tracks are broken.
	totalDeadline = 40 * time.Second
)

// Fetch is the first of tracks the source serves whole, its cues timed from origin, the video's first timestamp.
// A nil origin means no shared clock has been established.
func Fetch(
	ctx context.Context,
	client source.Client,
	tracks []source.Caption,
	origin *time.Duration,
) (source.Caption, string, error) {
	ctx, cancel := context.WithTimeout(ctx, totalDeadline)
	defer cancel()
	var failures error
	for _, track := range tracks {
		vtt, err := fetch(ctx, client, track, origin)
		if err == nil {
			return track, vtt, nil
		}
		slog.WarnContext(ctx, "source caption unavailable", "language", track.Language, "error", err)
		failures = errors.Join(failures, err)
		if ctx.Err() != nil {
			break
		}
	}
	return source.Caption{}, "", failures
}

// fetch normalizes mapped captions against the first timestamp of the video.
// A nil origin means no shared clock has been established.
func fetch(ctx context.Context, client source.Client, c source.Caption, origin *time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, trackDeadline)
	defer cancel()
	if c.URL == nil {
		return "", errors.New("caption URL is missing")
	}
	d := &download{client: client, home: c.URL, headers: c.Headers}
	body, from, err := d.document(ctx, c.URL)
	if err != nil {
		return "", fmt.Errorf("reading captions: %w", err)
	}
	var pieces []string
	switch {
	case documentHeader(body, "WEBVTT"):
		pieces = []string{body}
	case documentHeader(body, "#EXTM3U"):
		if pieces, err = d.segments(ctx, body, from); err != nil {
			return "", err
		}
	default:
		return "", errors.New("caption document is neither WebVTT nor HLS")
	}
	for _, piece := range pieces {
		if !documentHeader(piece, "WEBVTT") {
			return "", errors.New("invalid WebVTT segment")
		}
		_, _, mapped := parse(piece)
		if headerHasMap(piece) && !mapped {
			return "", errors.New("invalid caption timestamp map")
		}
		if mapped && origin == nil {
			return "", errors.New("mapped captions require a measured media origin")
		}
	}
	start := time.Duration(0)
	if origin != nil {
		start = *origin
	}
	merged := merge(pieces, start)
	cues, _, _ := parse(merged)
	if len(cues) == 0 {
		return "", errors.New("captions contain no usable cues")
	}
	return merged, nil
}

// download reads one track's documents, at most maxCaptionBytes between them.
type download struct {
	client source.Client
	// home is the address headers were settled for.
	home    *url.URL
	headers http.Header
	read    atomic.Int64
}

// segments is every segment the playlist lists, in order.
func (d *download) segments(ctx context.Context, playlist string, from *url.URL) ([]string, error) {
	listed, err := hls.ParseWindow(playlist, from)
	if err != nil {
		return nil, fmt.Errorf("reading the caption playlist: %w", err)
	}
	// An immutable file cannot represent a rolling playlist. Refuse it explicitly
	// so it cannot suppress transcription after its initial window.
	if !listed.Closed {
		return nil, errors.New("live source captions require timeline-following delivery")
	}
	if len(listed.Segments) > maxCaptionSegments {
		return nil, fmt.Errorf("captions exceed %d segments", maxCaptionSegments)
	}
	if slices.ContainsFunc(listed.Segments[min(1, len(listed.Segments)):], func(s timeline.Segment) bool {
		return s.Seam
	}) {
		return nil, errors.New("caption discontinuity requires a new shared media clock")
	}
	pieces := make([]string, len(listed.Segments))
	readers, ctx := errgroup.WithContext(ctx)
	readers.SetLimit(parallelSegments)
	for i, segment := range listed.Segments {
		readers.Go(func() error {
			piece, err := d.segment(ctx, segment)
			if err != nil {
				return fmt.Errorf("reading caption segment: %w", err)
			}
			pieces[i] = piece
			return nil
		})
	}
	return pieces, readers.Wait()
}

func (d *download) segment(ctx context.Context, s timeline.Segment) (string, error) {
	u, err := url.Parse(s.URI)
	if err != nil {
		return "", err
	}
	var body string
	if s.Range.Length == 0 {
		body, _, err = d.document(ctx, u)
	} else {
		body, err = d.part(ctx, u, s.Range)
	}
	if err != nil {
		return "", err
	}
	clear, _, err := hls.Decoder{}.Segment(ctx, s, []byte(body), d.key)
	return string(clear), err
}

func (d *download) key(ctx context.Context, uri string) ([]byte, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return nil, err
	}
	body, _, err := d.document(ctx, u)
	return []byte(body), err
}

func (d *download) document(ctx context.Context, u *url.URL) (string, *url.URL, error) {
	if err := ctx.Err(); err != nil {
		return "", u, err
	}
	body, from, _, err := d.client.Fetch(ctx, u, source.HeadersFor(d.home, u, d.headers))
	if err != nil {
		return "", from, err
	}
	return body, cmp.Or(from, u), d.count(int64(len(body)))
}

func (d *download) part(ctx context.Context, u *url.URL, r timeline.Range) (string, error) {
	if err := d.count(r.Length); err != nil {
		return "", err
	}
	body, err := d.client.Read(ctx, u, source.HeadersFor(d.home, u, d.headers), r)
	if err != nil {
		return "", err
	}
	defer func() { _ = body.Close() }()
	b, err := io.ReadAll(body)
	return string(b), err
}

func (d *download) count(n int64) error {
	if d.read.Add(n) > maxCaptionBytes {
		return fmt.Errorf("captions exceed %d bytes", maxCaptionBytes)
	}
	return nil
}
