package execute

import (
	"context"
	"log/slog"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
)

const (
	// drainGrace is how long past the media it holds a device that took the whole stream is given to say it ended.
	drainGrace = 30 * time.Second
	// drainMost limits the interval between checks, even for long buffers.
	drainMost = 5 * time.Minute
	askFor    = 5 * time.Second
)

// drain waits for a device that took the whole stream to have played it out, for one that never says it ended.
func drain(ctx context.Context, device playback.Device, output producer) error {
	// Castor held the device only while its read lagged, and that read is over.
	if err := device.Resume(ctx); err != nil {
		slog.WarnContext(ctx, "the device castor held would not resume", "error", err)
	}
	last := askDrainPosition(ctx, device, output)
	slog.InfoContext(
		ctx, "the device took the whole stream and plays out what it holds",
		"left", last.left.Round(time.Second), "known", last.known,
	)
	for {
		select {
		case <-time.After(last.wait()):
		case <-ctx.Done():
			return nil
		}

		next := askDrainPosition(ctx, device, output)
		if next.finishedAfter(last) {
			slog.WarnContext(ctx, "the device never said it ended; the cast ends with the media it held")
			return nil
		}
		last = next
	}
}

type drainPosition struct {
	left          time.Duration
	paused, known bool
}

func askDrainPosition(ctx context.Context, device playback.Device, output producer) drainPosition {
	at, paused, known := askPosition(ctx, device)
	if !known {
		return drainPosition{}
	}
	return drainPosition{left: max(0, output.Progress().Position-at), paused: paused, known: true}
}

func (p drainPosition) wait() time.Duration {
	if !p.known {
		return drainMost + drainGrace
	}
	return min(drainMost, p.left) + drainGrace
}

// Only compare actual playback samples. A missing reading or a pause
// breaks the interval over which we can conclude playback has stalled.
func (p drainPosition) finishedAfter(last drainPosition) bool {
	switch {
	case !p.known:
		// An unavailable receiver gets one bounded wait. A short buffer
		// already had its full playing time plus grace.
		return !last.known || !last.paused && last.left <= drainMost
	case p.paused:
		return false
	case p.left == 0:
		return true
	default:
		return last.known && !last.paused && p.left == last.left
	}
}
