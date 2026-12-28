package dlna

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"sync"
	"time"
)

const (
	// heldPlayPatience is how long Play may stay unanswered: an LG on webOS 5 holds it behind a prompt until its viewer presses OK.
	heldPlayPatience = 45 * time.Second
	heldPlayPoll     = time.Second
)

// errPlaying gives up on the answer to a Play the renderer has already obeyed.
var errPlaying = errors.New("the renderer plays the stream without having answered Play")

// sendHeldPlay sends Play once, done when the renderer answers it or is seen playing target.
func (s *session) sendHeldPlay(ctx context.Context, target *url.URL) error {
	ctx, cancel := context.WithTimeout(ctx, heldPlayPatience)
	defer cancel()
	ctx, finish := context.WithCancelCause(ctx)
	var polling sync.WaitGroup
	polling.Go(func() {
		for wait := actionTimeout; ; wait = heldPlayPoll {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			if wait == actionTimeout {
				slog.InfoContext(
					ctx, "the renderer holds Play unanswered, so castor watches for the stream to play",
					"after", wait, "patience", heldPlayPatience,
				)
			}
			if s.playingStream(ctx, target) {
				finish(errPlaying)
				return
			}
		}
	})

	err := s.perform(ctx, "Play", playRequest)
	finish(nil)
	polling.Wait()
	if context.Cause(ctx) == errPlaying {
		return nil
	}
	return err
}
