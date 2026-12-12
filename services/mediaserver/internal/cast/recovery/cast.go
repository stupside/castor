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
	a, ok := nextReadable(ctx, in, resolver, Attempt{Try: 1, candidate: -1, Delivery: in.Delivery})
	if !ok {
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
		return fmt.Errorf("none of the %d links could be resolved", len(in.Candidates))
	}
	if a, ok = a.at(in.Start); !ok {
		return fmt.Errorf("the source has no position %s to begin at", in.Start)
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
			// The viewer moved: what this attempt became says nothing of the next.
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
			// Cancellation explains why work stopped; it must not erase a
			// separate failure returned after the attempt joined its resources.
			cause := context.Cause(ctx)
			if cause == nil || errors.Is(out.Err, cause) {
				return out.Err
			}
			return errors.Join(cause, out.Err)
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

var errSought = errors.New("the viewer moved the cast")

// seekSettle is how long the seeks a viewer makes one after another are gathered into one, the last of them: each
// seek starts the cast over, reading and measuring the source again, which a run of taps on a timeline would repeat.
const seekSettle = time.Second

// steer runs a until it ends or a seek cuts it short, returning the attempt from the last seek of the run that cut it.
func steer(ctx context.Context, run Runner, a Attempt, seeks <-chan Seek) (Outcome, *Attempt) {
	attempt, cut := context.WithCancelCause(ctx)
	defer cut(nil)
	ran := make(chan Outcome, 1)
	go func() { ran <- run.Run(attempt, a) }()
	// take answers a seek, returning where it moves the cast; a seek outside the media is refused and moves nothing.
	take := func(s Seek) (Attempt, bool) {
		next, ok := a.at(s.At)
		if !ok {
			s.Accepted <- fmt.Errorf("%w: %s", ErrNoPosition, s.At)
			return Attempt{}, false
		}
		s.Leaving()
		s.Accepted <- nil
		return next, true
	}
	for {
		select {
		case out := <-ran:
			return out, nil
		case s := <-seeks:
			next, ok := take(s)
			if !ok {
				continue
			}
			cut(errSought)
			out, next, merged := settle(ctx, ran, seeks, take, next)
			if merged > 1 {
				slog.InfoContext(ctx, "the viewer's seeks were merged into the last", "seeks", merged, "to", next.Program.Start)
			}
			next.Try = a.Try + 1
			return out, &next
		}
	}
}

// settle waits for the cut attempt to join and for the viewer to stop seeking, whichever comes last; each later seek
// replaces the one before. A cast cancelled meanwhile waits for nothing more than the attempt.
func settle(ctx context.Context, ran <-chan Outcome, seeks <-chan Seek, take func(Seek) (Attempt, bool), next Attempt) (Outcome, Attempt, int) {
	quiet := time.NewTimer(seekSettle)
	defer quiet.Stop()
	var out Outcome
	merged, joined, settled := 1, false, false
	for !joined || !settled {
		select {
		case out = <-ran:
			joined, ran = true, nil
		case s := <-seeks:
			if later, ok := take(s); ok {
				next, merged = later, merged+1
				quiet.Reset(seekSettle)
			}
		case <-quiet.C:
			settled = true
		case <-ctx.Done():
			settled, seeks = true, nil
		}
	}
	return out, next, merged
}

// climbWait is none for the best ranked link, for a live one, which has no place to resume at on another, and once a climb found none to read.
func climbWait(a Attempt, wait time.Duration) time.Duration {
	if a.candidate == 0 || a.Live() {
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
