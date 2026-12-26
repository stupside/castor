// Package recovery runs a cast's attempts to a verdict: what each failure was, and which cheaper attempt answers it.
package recovery

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/stupside/castor/internal/telemetry"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source"
)

// climbAfter is how long a cast plays well on an outranked link before the better one is tried; it doubles at each try, up to climbMost.
const (
	climbAfter = 10 * time.Minute
	climbMost  = 40 * time.Minute
)

// Runner runs one attempt and returns only after joining its work and releasing
// its resources. Recovery may start the next attempt as soon as Run returns.
type Runner interface {
	Run(ctx context.Context, a Attempt) Outcome
}

// SourceResolver resolves a link, narrowed to a rung once one was chosen and to rungs a rate ceiling leaves.
type SourceResolver interface {
	Resolve(ctx context.Context, s *source.Stream, chosen source.Rendition, ceiling media.Bitrate) (source.Resolution, error)
}

// Cast runs attempts until one works, revising while a fault has an answer and refusing once none does.
func Cast(ctx context.Context, in Intent, run Runner, resolver SourceResolver) error {
	if err := validate(in); err != nil {
		return err
	}
	first := change{intent: in, resolver: resolver, position: in.Start, attempt: Attempt{Try: 1, Delivery: in.Delivery}}
	a, ok := first.readable(ctx, 0, len(in.Candidates))
	if !ok {
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
		return fmt.Errorf("none of the %d links could be resolved for playback at %s", len(in.Candidates), in.Start)
	}

	led := &ledger{}
	led.admit(a)
	wait := climbAfter
	// left is the attempt a climb left, kept for the very next attempt only.
	var left *Attempt

	// tried names every strategy already run and what prompted it, for the refusal to state.
	var tried []revised

	for {
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
		a.Climb = climbWait(a, wait)
		slog.InfoContext(ctx, "attempt", "try", a.Try, "candidate", a.candidate+1, "candidates", len(in.Candidates))
		in.Turns.Attempting(a.Try)

		out, sought := steer(ctx, run, a, in.Seeks)
		if sought != nil {
			// A seek supersedes playback failures, but the next attempt needs
			// the previous one to have released its resources successfully.
			if interrupted, ok := errors.AsType[*Interrupted](out.Err); ok && interrupted.Failure != nil {
				return cancellation(ctx, out.Err)
			}
			slog.InfoContext(ctx, "the viewer moved the cast", "to", sought.Program.Start)
			led.admit(*sought)
			left = nil
			a = *sought
			continue
		}
		// Whose account to report is settled before cancellation is, which reads it.
		out.Err = attribute(out.Err, out.Evidence.ReadErr)
		if out.Err == nil {
			return nil
		}

		f := classify(a, out, tried)
		if f.kind == cancelled {
			return cancellation(ctx, out.Err)
		}

		revisionCtx, finish := telemetry.Start(ctx, telemetry.Recovery)
		rev := fallBack(left, f, led)
		left = nil
		if !rev.offered {
			rev = revise(revisionCtx, in, out, f, led, resolver)
		}
		if !rev.offered {
			finish(f)
			return f
		}
		finish(nil)
		switch {
		case rev.action == Stay:
			// No better link could be read, so the cast is not torn down for one again.
			wait = 0
		case f.kind == outranked:
			wait = min(2*wait, climbMost)
			pos, _ := f.resumeAt()
			if back, ok := f.attempt.at(pos); ok {
				left = &back
			}
		}

		revising(ctx, f, rev)
		in.Turns.Revising(rev.action, f.why)
		tried = append(tried, revised{action: rev.action, why: f.why})
		a = rev.attempt
	}
}

// cancellation preserves both the cast's stop cause and the attempt's failure.
func cancellation(ctx context.Context, err error) error {
	cause := context.Cause(ctx)
	if cause == nil || errors.Is(err, cause) {
		return err
	}
	return errors.Join(cause, err)
}

var errSought = errors.New("the viewer moved the cast")

// Wait briefly after the last seek before reopening and measuring the source.
const seekSettle = 400 * time.Millisecond

// steer joins the current attempt before starting the last accepted seek, which waits while it holds.
// A nil timeout disables the quiet period until the first valid seek.
func steer(ctx context.Context, run Runner, a Attempt, seeks <-chan Seek) (Outcome, *Attempt) {
	attempt, cut := context.WithCancelCause(ctx)
	defer cut(nil)

	ran := make(chan Outcome, 1)
	go func() { ran <- run.Run(attempt, a) }()

	var out Outcome
	var next *Attempt
	var timeout <-chan time.Time
	held := false
	for ran != nil || timeout != nil || held {
		select {
		case out = <-ran:
			ran = nil
		case s, open := <-seeks:
			if !open {
				seeks, timeout, held = nil, nil, false
				continue
			}

			target, ok := a.at(s.At)
			if !ok || (s.Hold && a.Program.Live()) {
				s.Accepted <- fmt.Errorf("%w: %s", ErrNoPosition, s.At)
				continue
			}

			if err := s.Leaving(); err != nil {
				s.Accepted <- err
				continue
			}
			target.Try = a.Try + 1
			next, held = &target, s.Hold
			s.Accepted <- nil
			cut(errSought)
			timeout = time.After(seekSettle)
		case <-timeout:
			timeout = nil
		case <-ctx.Done():
			if ran != nil {
				out = <-ran
			}
			return out, next
		}
	}
	return out, next
}

// climbWait is none for the best ranked link, for a live one, which has no place to resume at on another, and once a climb found none to read.
func climbWait(a Attempt, wait time.Duration) time.Duration {
	if a.candidate == 0 || a.Program.Live() {
		return 0
	}
	return wait
}

func validate(in Intent) error {
	if len(in.Candidates) == 0 {
		// A caller's bug, not the source's, so it is an error rather than a refusal.
		return errors.New("a cast needs at least one candidate link to attempt")
	}
	for i, candidate := range in.Candidates {
		if candidate == nil || candidate.URL == nil {
			return fmt.Errorf("cast candidate %d has no URL", i)
		}
	}
	return nil
}

func revising(ctx context.Context, f *fault, rev revision) {
	telemetry.RecoveryRevised(ctx, string(rev.action))
	slog.WarnContext(ctx, "revising the cast",
		"verdict", f.kind.String(),
		"error", f.err,
		"strategy", rev.action,
	)
}

// ledger refuses an attempt already run, so a strategy table edited wrong cannot loop.
type ledger struct{ ran map[identity]bool }

// admit records a and reports whether it had not run yet.
func (l *ledger) admit(a Attempt) bool {
	id := a.identify()
	if l.ran[id] {
		return false
	}
	if l.ran == nil {
		l.ran = make(map[identity]bool)
	}
	l.ran[id] = true
	return true
}
