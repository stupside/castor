package dlna

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"time"
)

const (
	playTransitionTimeout = 8 * time.Second
	playTransitionPoll    = 300 * time.Millisecond
	playTransitionLimit   = 5
)

// recoverPlayTransition gives a busy renderer time to settle after it answers Play with 701.
func (s *session) recoverPlayTransition(ctx context.Context, target *url.URL, play func(context.Context) error, attempts int, fault error) error {
	var info transportInfo
	var loggedAttempt int
	fail := func(reason error) error {
		slog.InfoContext(ctx, "dlna play handover abandoned", "device", s.name(), "state", info.CurrentTransportState,
			"status", info.CurrentTransportStatus, "reason", reason)
		return fmt.Errorf("sending DLNA Play in state %q (status %q): %w; recovery: %w",
			info.CurrentTransportState, info.CurrentTransportStatus, fault, reason)
	}
	for {
		if ctx.Err() != nil {
			return fail(context.Cause(ctx))
		}
		current, err := s.transportInfo(ctx)
		if err != nil {
			if ctx.Err() != nil {
				err = context.Cause(ctx)
			}
			return fail(err)
		}
		if loggedAttempt != attempts || current.CurrentTransportState != info.CurrentTransportState ||
			current.CurrentTransportStatus != info.CurrentTransportStatus {
			slog.InfoContext(ctx, "dlna transport after Play 701", "device", s.name(), "attempt", attempts,
				"state", current.CurrentTransportState, "status", current.CurrentTransportStatus)
			loggedAttempt = attempts
		}
		info = current
		if info.CurrentTransportStatus == transportStatusError {
			return fail(fmt.Errorf("renderer reported %s", transportStatusError))
		}
		switch info.CurrentTransportState {
		case statePlaying:
			if err := s.holdsURI(ctx, target); err != nil {
				return fail(err)
			}
			slog.InfoContext(ctx, "dlna renderer started on its own", "device", s.name())
			return nil
		case stateStopped, statePaused:
			if attempts >= playTransitionLimit {
				return fail(errors.New("Play attempt limit reached"))
			}
			// A second controller may have changed the resource while the renderer was busy.
			if err := s.holdsURI(ctx, target); err != nil {
				return fail(err)
			}
			attempts++
			err := play(ctx)
			if err == nil {
				slog.InfoContext(ctx, "dlna renderer accepted Play after retry", "device", s.name(), "attempt", attempts)
				return nil
			}
			if !upnpError(err, transitionUnavailable) {
				return fail(err)
			}
		case stateTransitioning:
			// Wait for the new resource to start or for the renderer to accept Play.
		default:
			return fail(errors.New("renderer is not ready to play"))
		}
		select {
		case <-ctx.Done():
			return fail(context.Cause(ctx))
		case <-time.After(playTransitionPoll):
		}
	}
}
