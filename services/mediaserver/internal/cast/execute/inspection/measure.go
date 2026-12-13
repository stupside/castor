// Package inspection measures tracks and aligns their input clocks before encoding.
package inspection

import (
	"context"
	"log/slog"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/fetch"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// Facts is what a cast knows about its tracks and whether it knows the whole subject.
type Facts struct {
	Probe    media.ProbeInfo
	Complete bool
}

// Measure probes subject once; failure leaves presence unproven and prevents
// treating missing codec parameters as evidence that a track can be omitted.
func Measure(ctx context.Context, subject string, p media.Prober) Facts {
	ctx, cancel := context.WithTimeout(ctx, probeBudget)
	defer cancel()

	// Reach separation (refused vs. unreached) costs the same re-encode by cast time.
	info, _, err := p.Probe(ctx)
	if err != nil {
		slog.WarnContext(ctx, "probe failed, so the cast re-encodes",
			"subject", subject, "error", err)
	}
	return Facts{Probe: info, Complete: err == nil}
}

// HasAudio reports whether program's read is sure to carry sound: heard by the probe, or else declared or required by the source.
func (f Facts) HasAudio(p media.Program) bool {
	if f.Probe.HasAudio() || f.Complete {
		return f.Probe.HasAudio()
	}
	return p.RequiredTracks().Audio
}

// Leave enough time for a fallback when a probe stalls on an unavailable input.
const probeBudget = fetch.BackoffMax / 2

// startSlack is under a frame at any real rate: two inputs this close already open together.
const startSlack = 10 * time.Millisecond

// Align offsets each input by its measured start, since ffmpeg rebases every input to zero.
func Align(p media.Program, starts map[media.InputID]time.Duration) media.Program {
	clock, measured := starts[p.ClockInput]
	if !measured || len(p.Inputs) < 2 {
		return p
	}
	out := p.Clone()
	for _, input := range p.Inputs {
		start, ok := starts[input.ID]
		_, declared := p.Offsets[input.ID]
		if !ok || declared || input.ID == p.ClockInput || (start-clock).Abs() < startSlack {
			continue
		}
		if out.Offsets == nil {
			out.Offsets = map[media.InputID]time.Duration{}
		}
		out.Offsets[input.ID] = start - clock
	}
	return out
}
