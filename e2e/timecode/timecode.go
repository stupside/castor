// Package timecode marks synthetic pictures with their original position.
// Remuxing and transcoding can both reset a recording's timestamps to zero.
package timecode

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// The top strip holds a white reference, fourteen binary digits and a black
// reference. Each digit occupies 1/16 of the width, so it survives scaling.
const (
	cells          = 16
	ticksPerSecond = 4
	// Limit is the longest representable fixture in seconds.
	Limit = (1 << (cells - 2)) / ticksPerSecond
)

// Filter stamps quarter-seconds since the start of the source. A replacement
// clip starts on the clock of the pictures it replaces.
func Filter(offsetSeconds int) string {
	var filter strings.Builder
	filter.WriteString("drawbox=x=0:y=0:w=iw:h=ih/16:c=black:t=fill")
	filter.WriteString(",drawbox=x=0:y=0:w=iw/16:h=ih/16:c=white:t=fill")
	for bit := range cells - 2 {
		fmt.Fprintf(&filter, ",drawbox=x=iw*%d/16:y=0:w=iw/16:h=ih/16:c=white:t=fill:enable='bitand(floor((t+%d)*%d),%d)'",
			bit+1, offsetSeconds, ticksPerSecond, 1<<bit)
	}
	return filter.String()
}

// Span records where playback joined, where it ended and the largest
// skip or reversal in the source picture sequence.
type Span struct {
	First, Last time.Duration
	MaxStep     time.Duration
}

// Read samples inside the strip on every original frame, without letting
// the raw video muxer fill timestamp gaps with duplicate pictures.
func Read(ctx context.Context, ffmpeg, tape string) (Span, error) {
	out, err := exec.CommandContext(ctx, ffmpeg, "-v", "error", "-i", tape,
		"-map", "0:v:0", "-fps_mode", "passthrough", "-vf", "crop=iw:ih/32:0:0,scale=16:1:flags=area",
		"-pix_fmt", "gray", "-f", "rawvideo", "pipe:1").Output()
	if err != nil {
		return Span{}, fmt.Errorf("reading live timecode: %w", err)
	}
	if len(out) == 0 || len(out)%cells != 0 {
		return Span{}, fmt.Errorf("invalid live timecode length %d", len(out))
	}

	var span Span
	for i := 0; i < len(out); i += cells {
		at, err := position(out[i : i+cells])
		if err != nil {
			return Span{}, fmt.Errorf("frame %d: %w", i/cells, err)
		}
		if i == 0 {
			span.First = at
		} else {
			span.MaxStep = max(span.MaxStep, (at - span.Last).Abs())
		}
		span.Last = at
	}
	return span, nil
}

func position(out []byte) (time.Duration, error) {
	if out[0] < 192 || out[cells-1] > 64 {
		return 0, fmt.Errorf("missing live timecode: %x", out)
	}
	var ticks int
	for bit, value := range out[1 : cells-1] {
		switch {
		case value >= 192:
			ticks |= 1 << bit
		case value > 64:
			return 0, fmt.Errorf("ambiguous live timecode: %x", out)
		}
	}
	return time.Duration(ticks) * time.Second / ticksPerSecond, nil
}
