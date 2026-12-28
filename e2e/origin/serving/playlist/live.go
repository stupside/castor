// Package playlist holds HLS origins that publish their playlists the hard way: live, restarted, spliced, stale or rewritten.
package playlist

import (
	"fmt"
	"maps"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/stupside/castor/e2e/origin"
	"github.com/stupside/castor/e2e/origin/serving"
	"github.com/stupside/castor/e2e/strategy"
)

// End is what a live playlist does once every segment is revealed.
type End string

const (
	// Endlist closes the event with EXT-X-ENDLIST, as a live event that finished.
	Endlist End = "endlist"
	// Silence leaves the playlist open and never growing, as an encoder that died.
	Silence End = "silence"
)

// Live builds a live edge: the playlist reveals segments over time, as in `live: {start: 4, every: 1s, end: endlist, window: 6}`.
type Live struct{}

func (Live) Name() string { return "live" }

func (Live) Build(settings yaml.Node) (origin.Behaviour, error) {
	l := live{Start: 4, Every: time.Second, End: Endlist}
	if err := strategy.Decode(settings, &l); err != nil {
		return nil, fmt.Errorf("live: %w", err)
	}
	if l.Start < 1 || l.Every <= 0 || (l.End != Endlist && l.End != Silence) || l.Window < 0 {
		return nil, fmt.Errorf(
			"live: want start >= 1, a positive every, end one of %s, %s, and window 0 (keep every segment) or >= 1",
			Endlist, Silence,
		)
	}
	return l, nil
}

type live struct {
	Start int           `yaml:"start"`
	Every time.Duration `yaml:"every"`
	End   End           `yaml:"end"`
	// Window is how many of the newest segments the playlist lists and the origin keeps; 0 keeps them all.
	Window int `yaml:"window"`
}

// place is where a segment sits in its media playlist, of how many.
type place struct {
	at, of     int
	start, end int64
	ranged     bool
}

func (live) Name() string              { return "live" }
func (l live) LiveEdge() time.Duration { return time.Duration(l.Start) * l.Every }

func (l live) Wrap(next http.Handler, p origin.Published) http.Handler {
	var mu sync.Mutex
	places := map[string][]place{}
	playlists := serving.RewritesPlaylists(next, func(playlist string) (string, bool) {
		mu.Lock()
		maps.Copy(places, placed(playlist))
		mu.Unlock()
		return l.edge(playlist, l.revealed(p)), true
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p.IsSegment(r) {
			mu.Lock()
			spans := places[path.Base(r.URL.Path)]
			allowed := l.available(spans, l.revealed(p), r.Header.Get("Range"))
			mu.Unlock()
			if !allowed {
				http.Error(w, "segment not currently published", http.StatusNotFound)
				return
			}
		}
		playlists.ServeHTTP(w, r)
	})
}

func (l live) revealed(p origin.Published) int { return l.Start + int(time.Since(p.Since)/l.Every) }

// placed maps each segment a media playlist lists to its place, so a segment request knows whether it slid out.
func placed(playlist string) map[string][]place {
	places := map[string][]place{}
	total := strings.Count(playlist, "#EXTINF")
	index := 0
	ends := map[string]int64{}
	for line := range serving.Lines(playlist) {
		if !line.Entry() {
			continue
		}
		uri := path.Base(uriPath(line.URI))
		span := place{at: index, of: total}
		for tag := range strings.Lines(line.Text) {
			if value, ok := strings.CutPrefix(strings.TrimSpace(tag), "#EXT-X-BYTERANGE:"); ok {
				length, offset, explicit := strings.Cut(value, "@")
				n, lengthErr := strconv.ParseInt(length, 10, 64)
				var err error
				start := ends[uri]
				if explicit {
					start, err = strconv.ParseInt(offset, 10, 64)
				}
				if lengthErr == nil && err == nil && n > 0 && start >= 0 && start <= (1<<63-1)-n {
					span.start, span.end, span.ranged = start, start+n-1, true
					ends[uri] = start + n
				}
			}
		}
		places[uri] = append(places[uri], span)
		index++
	}
	return places
}

// available guards bytes as well as filenames, so a single-file live fixture
// cannot expose its future through an unrestricted or oversized range request.
func (l live) available(spans []place, revealed int, header string) bool {
	if len(spans) == 0 {
		return false
	}
	if !spans[0].ranged {
		for _, s := range spans {
			if s.at < revealed && (l.Window == 0 || s.at >= min(revealed, s.of)-l.Window) {
				return true
			}
		}
		return false
	}
	raw, ok := strings.CutPrefix(header, "bytes=")
	if !ok || strings.Contains(raw, ",") {
		return false
	}
	low, high, ok := strings.Cut(raw, "-")
	start, e1 := strconv.ParseInt(low, 10, 64)
	end, e2 := strconv.ParseInt(high, 10, 64)
	if !ok || e1 != nil || e2 != nil || start < 0 || end < start {
		return false
	}
	if end < spans[0].start {
		return true
	} // initialization bytes precede media
	for _, s := range spans {
		if s.at >= revealed || (l.Window > 0 && s.at < min(revealed, s.of)-l.Window) {
			continue
		}
		if start >= s.start && start <= s.end {
			if end <= s.end {
				return true
			}
			start = s.end + 1
		}
	}
	return false
}

// edge is a media playlist cut to its revealed segments, the newest window of them if any, typed as live; a master passes through.
func (l live) edge(playlist string, revealed int) string {
	spans := placed(playlist)
	var out strings.Builder
	total := strings.Count(playlist, "#EXTINF")
	last := min(revealed, total)
	first := 0
	if l.Window > 0 {
		first = max(0, last-l.Window)
	}
	seen := 0
	for line := range serving.Lines(playlist) {
		switch {
		case strings.HasPrefix(line.Text, "#EXT-X-PLAYLIST-TYPE"), strings.HasPrefix(line.Text, "#EXT-X-ENDLIST"):
		case l.Window > 0 && strings.HasPrefix(line.Text, "#EXT-X-MEDIA-SEQUENCE:"):
			fmt.Fprintf(&out, "#EXT-X-MEDIA-SEQUENCE:%d\n", first)
		case line.Entry():
			if seen >= first && seen < last {
				// A sliding window may remove the preceding implicit byte offset.
				text := line.Text
				for _, span := range spans[path.Base(uriPath(line.URI))] {
					if span.at == seen && span.ranged {
						var explicit strings.Builder
						for tag := range strings.Lines(text) {
							if value, ok := strings.CutPrefix(strings.TrimSpace(tag), "#EXT-X-BYTERANGE:"); ok &&
								!strings.Contains(value, "@") {
								fmt.Fprintf(&explicit, "#EXT-X-BYTERANGE:%s@%d\n", value, span.start)
							} else {
								explicit.WriteString(tag)
							}
						}
						text = explicit.String()
					}
				}
				out.WriteString(text)
				out.WriteString(line.URI)
			}
			seen++
		default:
			if seen == 0 {
				out.WriteString(line.Text)
			}
		}
	}
	if total > 0 && revealed >= total && l.End == Endlist {
		out.WriteString("#EXT-X-ENDLIST\n")
	}
	return out.String()
}
