package dlna

import (
	"context"
	"log/slog"
	"net/url"
	"time"
)

const (
	// heldPlayPatience is how long Play may stay unanswered: an LG on webOS 5 holds it behind a prompt until its viewer presses OK.
	heldPlayPatience = 45 * time.Second
	heldPlayPoll     = time.Second
)

// sendHeldPlay sends Play once; past actionTimeout, the renderer playing target is taken for its answer.
func (s *session) sendHeldPlay(ctx context.Context, target *url.URL) error {
	ctx, cancel := context.WithTimeout(ctx, heldPlayPatience)
	defer cancel()
	answered := make(chan error, 1)
	go func() {
		answered <- s.perform(ctx, "Play", &struct{ InstanceID, Speed string }{"0", "1"})
	}()
	wait := time.NewTimer(actionTimeout)
	defer wait.Stop()
	for held := false; ; held = true {
		select {
		case err := <-answered:
			return err
		case <-wait.C:
		}
		if !held {
			slog.InfoContext(ctx, "the renderer holds Play unanswered, as while a prompt on its screen waits for the viewer", "patience", heldPlayPatience)
		}
		if s.playingStream(ctx, target) {
			return nil
		}
		wait.Reset(heldPlayPoll)
	}
}
