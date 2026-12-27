package ffmpeg

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// silentFailure is one stderr line that means the output is not playable, or that media is missing from it.
type silentFailure struct {
	marker string
	// lost is media the source never delivered, which a second read of the same link may still deliver.
	lost bool
}

// silentFailures are markers ffmpeg emits on exit 0 with unplayable or incomplete output.
var silentFailures = []silentFailure{
	{
		// aac_adtstoasc with ADTS input: muxer rejects every packet, output unplayable.
		marker: "AAC bitstream not in ADTS format and extradata missing",
	},
	{
		// The HLS demuxer drops a segment it could not open and carries on to exit 0.
		marker: "failed too many times, skipping",
		lost:   true,
	},
	{
		// The HLS demuxer can stop on a segment I/O error and still exit 0.
		marker: "Error during demuxing: Input/output error",
		lost:   true,
	},
	{
		// Exits non-zero; free to catch early.
		marker: "Malformed AAC bitstream detected",
	},
}

// answerCut is an answer shorter than its Content-Length, and answerResumed its reader asking for the rest; each refused try is reported cut again.
var (
	answerCut     = regexp.MustCompile(`(\[\w+ @ \w+\]).* Stream ends prematurely (at \d+)`)
	answerResumed = regexp.MustCompile(`(\[\w+ @ \w+\]).* Will reconnect (at \d+)`)
)

// cutAnswer is where an answer was cut, and the line that says so.
type cutAnswer struct{ connection, at, line string }

// SilentFailure returns a non-nil error once ffmpeg printed unplayable-output line, or nil.
func (p *Process) SilentFailure() error { return p.markers.failure() }

// LostMedia reports that the source delivered less than it declared, whatever ffmpeg's exit status says.
func (p *Process) LostMedia() bool { return p.markers.lostMedia() }

// markerWatch scans every line for unplayable-output markers (survives tail scrolling).
type markerWatch struct {
	mu sync.Mutex
	// silent is the FIRST silent-failure line (nil until one appears).
	silent error
	lost   bool
	// cuts are the answers cut and not resumed since.
	cuts []cutAnswer
}

func (w *markerWatch) Observe(line string) {
	if m := answerCut.FindStringSubmatch(line); m != nil {
		w.mu.Lock()
		w.cuts = append(w.cuts, cutAnswer{connection: m[1], at: m[2], line: line})
		w.mu.Unlock()
		return
	}
	if m := answerResumed.FindStringSubmatch(line); m != nil {
		w.mu.Lock()
		w.cuts = slices.DeleteFunc(w.cuts, func(c cutAnswer) bool { return c.connection == m[1] && c.at == m[2] })
		w.mu.Unlock()
		return
	}
	for _, f := range silentFailures {
		if !strings.Contains(line, f.marker) {
			continue
		}
		w.mu.Lock()
		if w.silent == nil {
			w.silent = unplayable(line)
		}
		w.lost = w.lost || f.lost
		w.mu.Unlock()
		return
	}
}

func (w *markerWatch) failure() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.silent == nil && len(w.cuts) != 0 {
		return unplayable(w.cuts[0].line)
	}
	return w.silent
}

func unplayable(line string) error {
	return fmt.Errorf("ffmpeg produced unplayable output: %s", line)
}

func (w *markerWatch) lostMedia() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lost || len(w.cuts) != 0
}
