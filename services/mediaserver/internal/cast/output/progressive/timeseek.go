package progressive

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

const (
	// timeSeekHeader is how a DLNA renderer asks for a stream from a position in time, and how it is told which it got.
	timeSeekHeader = "TimeSeekRange.dlna.org"
	// seekableHeader is how a response says which positions a renderer may ask for.
	seekableHeader = "X-AvailableSeekRange"
	// Samsung renderers ask how long what they are served plays.
	lengthAskedHeader = "getMediaInfo.sec"
	lengthHeader      = "MediaInfo.sec"
)

// timeSeeks answers a device that asks for the stream from a position in time.
type timeSeeks struct {
	*runs
	// told is how the device is told that it may, nil for one that is not.
	told    *media.TimeSeek
	runtime time.Duration
	seeker  output.Seeker
}

// SeekWith lets a device ask for the stream from a position within runtime.
func (s *Stream) SeekWith(runtime time.Duration, seek output.Seeker) bool {
	s.seeks = &timeSeeks{runs: &s.runs, told: s.o.TimeSeek, runtime: runtime, seeker: seek}
	return s.o.TimeSeek != nil
}

// describe tells the device what it may ask for of a stream served from any position.
func (s *timeSeeks) describe(w http.ResponseWriter, r *http.Request) {
	if s.told != nil {
		for k, v := range s.told.Headers {
			w.Header().Set(k, v)
		}
		s.stateRange(w, r)
	}
	if r.Header.Get(lengthAskedHeader) == "1" {
		w.Header().Set(lengthHeader, fmt.Sprintf("SEC_Duration=%d;", s.runtime.Milliseconds()))
	}
}

// stateRange answers a Samsung's npt=0- HEAD before it plays: without it, its remote's seek asks for no position.
func (s *timeSeeks) stateRange(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(seekableHeader, fmt.Sprintf("1 npt=0.000-%.3f", s.runtime.Seconds()))
	from := s.Began()
	if asked := r.Header.Get(timeSeekHeader); asked != "" {
		at, ok := nptStart(asked)
		// A GET is answered by the seek it makes.
		if r.Method != http.MethodHead || !ok || at >= s.runtime {
			return
		}
		from = at
	}
	w.Header().Set(timeSeekHeader, s.rangeFrom(from))
}

// rangeFrom is the TimeSeekRange of a response from at to the end of the stream.
func (s *timeSeeks) rangeFrom(at time.Duration) string {
	end := s.runtime.Seconds()
	return fmt.Sprintf("npt=%.3f-%.3f/%.3f", at.Seconds(), end, end)
}

// seekTo has the stream begin again at the position asked, for this request and every one after it.
func (s *timeSeeks) seekTo(ctx context.Context, w http.ResponseWriter, r *http.Request, asked string) (served, bool) {
	at, ok := nptStart(asked)
	slog.InfoContext(ctx, "stream seek", "from", r.RemoteAddr, "user_agent", r.UserAgent(), "asked", asked, "at", at)
	if !ok || at >= s.runtime {
		http.Error(w, "the position asked for is not in the stream", http.StatusRequestedRangeNotSatisfiable)
		return served{}, false
	}
	if err := s.seeker(ctx, at); err != nil {
		slog.WarnContext(ctx, "the stream could not be made from the position asked for", "at", at, "error", err)
		http.Error(w, "the stream could not be made from there", http.StatusServiceUnavailable)
		return served{}, false
	}
	// The stream begins at the keyframe the source has there, which the answer states.
	w.Header().Set(timeSeekHeader, s.rangeFrom(s.Began()))
	return served{code: http.StatusOK, start: 0, end: -1, total: -1}, true
}

// nptStart is the start of a TimeSeekRange npt range, in seconds (12.5) or as H:MM:SS(.f).
func nptStart(header string) (time.Duration, bool) {
	spec, found := strings.CutPrefix(strings.TrimSpace(header), "npt=")
	start, _, ranged := strings.Cut(spec, "-")
	if !found || !ranged {
		return 0, false
	}
	parts := strings.Split(strings.TrimSpace(start), ":")
	if len(parts) > 3 {
		return 0, false
	}
	var seconds float64
	for _, part := range parts {
		v, err := strconv.ParseFloat(part, 64)
		if err != nil || v < 0 || math.IsInf(v, 0) || math.IsNaN(v) {
			return 0, false
		}
		seconds = seconds*60 + v
	}
	// Anything past a year is no position in a cast, and would overflow a duration.
	if seconds > (365 * 24 * time.Hour).Seconds() {
		return 0, false
	}
	return time.Duration(seconds * float64(time.Second)), true
}
