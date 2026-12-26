package dlna

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"
)

const (
	playTransitionTimeout = 8 * time.Second
	playTransitionPoll    = 300 * time.Millisecond
	playTransitionLimit   = 5
)

var playRequest = &struct{ InstanceID, Speed string }{"0", "1"}

func (s *session) sendPlay(ctx context.Context) error {
	return s.action(ctx, "Play", playRequest)
}

// The first Play may be held unanswered. Its elapsed time counts against
// the shorter window for transition polls and further Play commands.
func (s *session) startPlayback(ctx context.Context, target *url.URL) error {
	transition, cancel := context.WithTimeout(ctx, playTransitionTimeout)
	defer cancel()

	var fault error
	for attempt := 1; ; attempt++ {
		playCtx := transition
		if attempt == 1 {
			playCtx = ctx
		}
		if cause := context.Cause(playCtx); cause != nil {
			return errors.Join(fault, cause)
		}
		err := s.sendHeldPlay(playCtx, target)
		switch {
		case err == nil:
			return nil
		case ctx.Err() != nil:
			return errors.Join(fault, err, context.Cause(ctx))
		case upnpError(err, transitionUnavailable), upnpError(err, transportLocked):
			fault = err
		case errors.Is(err, context.DeadlineExceeded):
			// A renderer may start without acknowledging Play. Never resend on timeout.
			if s.playingStream(ctx, target) {
				return nil
			}
			return errors.Join(fault, err, context.Cause(ctx))
		default:
			return errors.Join(fault, err)
		}

		if attempt >= playTransitionLimit {
			// A transition fault can accompany a successful final Play too.
			// Confirm it within the remaining budget without another retry.
			if s.playingStream(transition, target) {
				return nil
			}
			return fmt.Errorf("Play attempt limit reached: %w", errors.Join(fault, context.Cause(transition)))
		}
		playing, err := s.awaitPlayTransition(transition, target)
		if err != nil {
			return fmt.Errorf("%w; recovery: %w", fault, err)
		}
		if playing {
			return nil
		}
	}
}

// awaitPlayTransition returns whether the renderer is already playing or ready
// for another Play. Another sender may have changed the URI while we waited.
func (s *session) awaitPlayTransition(ctx context.Context, target *url.URL) (bool, error) {
	for {
		select {
		case <-ctx.Done():
			return false, context.Cause(ctx)
		case <-time.After(playTransitionPoll):
		}
		state, err := s.playState(ctx, target, true)
		if err != nil {
			return false, errors.Join(err, context.Cause(ctx))
		}
		switch state {
		case statePlaying, stateStopped, statePaused:
			return state == statePlaying, nil
		case stateTransitioning:
			continue
		default:
			return false, fmt.Errorf("renderer cannot play in state %q", state)
		}
	}
}

// awaitLoaded waits for the renderer to play or hold its stream, false where it does neither in time.
func (s *session) awaitLoaded(ctx context.Context) bool {
	for {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(playTransitionPoll):
		}
		info, err := s.transportInfo(ctx)
		if err != nil {
			return false
		}
		if state := info.CurrentTransportState; state != stateTransitioning {
			return state == statePlaying || state == statePaused
		}
	}
}

// playState verifies the URI before accepting playback or resending Play.
// If either query is locked, fetch both again since the state can change.
func (s *session) playState(ctx context.Context, target *url.URL, mayRetry bool) (transportState, error) {
	var state transportState
	err := retryTransportLocked(ctx, func() error {
		info, err := s.transportInfo(ctx)
		if err != nil {
			return err
		}
		if info.CurrentTransportStatus == transportStatusError {
			return fmt.Errorf("renderer reported %s", info.CurrentTransportStatus)
		}
		state = info.CurrentTransportState
		if state == statePlaying || mayRetry && (state == stateStopped || state == statePaused) {
			return s.holdsURI(ctx, target)
		}
		return nil
	})
	return state, err
}
