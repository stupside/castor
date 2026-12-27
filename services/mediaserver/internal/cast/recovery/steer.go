package recovery

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/stupside/castor/internal/machine"
)

var (
	errSought = errors.New("the viewer moved the cast")
	// ErrNeverResumed ends a cast its viewer left parked.
	ErrNeverResumed = errors.New("the viewer never resumed the cast")
)

// Wait briefly after the last seek before reopening and measuring the source.
const seekSettle = 400 * time.Millisecond

// parkedMost is how long a parked cast waits for its viewer: its device is asked nothing meanwhile, so may be long gone.
const parkedMost = 6 * time.Hour

type courseState uint8

const (
	// courseSteady is an attempt nothing moved.
	courseSteady courseState = iota
	// courseSettling is a cast that was moved, and may be again at once.
	courseSettling
	// courseParked is a cast that waits for its viewer.
	courseParked
	// courseSet is a cast whose next attempt starts once the one it replaces is joined.
	courseSet
	// courseAbandoned is a parked cast its viewer never came back to.
	courseAbandoned
)

func (s courseState) String() string {
	return [...]string{courseSteady: "steady", courseSettling: "settling", courseParked: "parked", courseSet: "set", courseAbandoned: "abandoned"}[s]
}

type courseEvent uint8

const (
	courseSought courseEvent = iota
	courseHeld
	courseResumed
	// courseLeftAlone is a viewer who asked nothing more for as long as the course waits for them.
	courseLeftAlone
)

func (e courseEvent) String() string {
	return [...]string{courseSought: "sought", courseHeld: "held", courseResumed: "resumed", courseLeftAlone: "left-alone"}[e]
}

// course is where the viewer takes a cast while one of its attempts runs. Only the loop running the attempt touches it.
type course struct {
	moves *machine.Machine[courseState, courseEvent]
	from  Attempt
	// ran holds the attempt's outcome once it ended.
	ran    <-chan Outcome
	turns  Turns
	device Steered
	// next is the attempt to run after this one, nil while the course is steady.
	next *Attempt
	// quiet fires once the course has waited long enough for the viewer, nil while it waits for nothing.
	quiet <-chan time.Time
}

func newCourse(from Attempt, ran <-chan Outcome, turns Turns, device Steered) *course {
	moving := []courseState{courseSteady, courseSettling, courseSet}
	return &course{from: from, ran: ran, turns: turns, device: device, moves: machine.New("course", courseSteady, nil, []machine.Edge[courseState, courseEvent]{
		{On: courseSought, From: moving, To: courseSettling},
		{On: courseSought, From: []courseState{courseParked}, To: courseParked},
		{On: courseHeld, From: moving, To: courseParked},
		{On: courseResumed, From: []courseState{courseParked}, To: courseSettling},
		{On: courseLeftAlone, From: []courseState{courseSettling}, To: courseSet},
		{On: courseLeftAlone, From: []courseState{courseParked}, To: courseAbandoned},
	}, nil)}
}

// decided is whether nothing more is awaited of the viewer before the attempt's end counts.
func (c *course) decided() bool { return !c.moves.Is(courseSettling) && !c.moves.Is(courseParked) }

// take does what the viewer asked, or says why the cast goes on as it was.
func (c *course) take(ctx context.Context, asked Command) error {
	switch asked := asked.(type) {
	case SeekTo:
		return c.seek(ctx, asked.At)
	case Park:
		return c.park(ctx, asked.At)
	case Resume:
		return c.resume(ctx)
	default:
		return fmt.Errorf("no such command: %T", asked)
	}
}

func (c *course) seek(ctx context.Context, at time.Duration) error {
	next, err := c.target(at)
	if err != nil {
		return err
	}
	if c.moves.Is(courseParked) {
		if err := c.moves.Fire(ctx, courseSought); err != nil {
			return err
		}
		c.next, c.quiet = next, time.After(parkedMost)
		c.turns.Parked(at)
		return nil
	}
	// An attempt that ended meanwhile serves nothing where the device moved to.
	if c.device.Seek(ctx, at) && len(c.ran) == 0 {
		return nil
	}
	// The next stream would play, so a cast its viewer paused waits there instead.
	if c.device.ViewerHolds() && !c.from.Program.Live() {
		return c.park(ctx, at)
	}
	c.device.Leave(ctx)
	if err := c.moves.Fire(ctx, courseSought); err != nil {
		return err
	}
	c.next, c.quiet = next, time.After(seekSettle)
	return nil
}

func (c *course) park(ctx context.Context, at time.Duration) error {
	if c.moves.Is(courseParked) {
		return nil
	}
	next, err := c.target(at)
	if err != nil {
		return err
	}
	if c.from.Program.Live() {
		return fmt.Errorf("%w: a live program waits for no one", ErrNoPosition)
	}
	if err := c.device.Park(ctx); err != nil {
		return err
	}
	if err := c.moves.Fire(ctx, courseHeld); err != nil {
		return err
	}
	c.next, c.quiet = next, time.After(parkedMost)
	c.turns.Parked(at)
	return nil
}

func (c *course) resume(ctx context.Context) error {
	if !c.moves.Is(courseParked) {
		return ErrNotParked
	}
	if err := c.moves.Fire(ctx, courseResumed); err != nil {
		return err
	}
	c.quiet = time.After(seekSettle)
	c.turns.Resumed()
	return nil
}

func (c *course) leftAlone(ctx context.Context) error {
	c.quiet = nil
	return c.moves.Fire(ctx, courseLeftAlone)
}

// target is the attempt that plays from at.
func (c *course) target(at time.Duration) (*Attempt, error) {
	next, ok := c.from.at(at)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNoPosition, at)
	}
	next.Try = c.from.Try + 1
	return &next, nil
}

// steer runs a and takes the viewer's commands meanwhile. It returns once a is joined and the viewer is done moving the cast,
// with the attempt to run next where they moved it, and ErrNeverResumed where they parked the cast for good.
func steer(ctx context.Context, run Runner, a Attempt, in Intent) (Outcome, *Attempt, error) {
	attempt, cut := context.WithCancelCause(ctx)
	defer cut(nil)

	ran := make(chan Outcome, 1)
	go func() { ran <- run.Run(attempt, a) }()

	var requests <-chan request
	var device Steered
	if in.Helm != nil {
		requests, device = in.Helm.requests, in.Helm.device
		defer in.Helm.receive()()
	}
	course := newCourse(a, ran, in.Turns, device)
	defer course.moves.End(ctx)

	var out Outcome
	for ran != nil || !course.decided() {
		select {
		case out = <-ran:
			ran = nil
		case r := <-requests:
			err := course.take(ctx, r.command)
			if course.next != nil {
				cut(errSought)
			}
			r.answer <- err
		case <-course.quiet:
			if err := course.leftAlone(ctx); err != nil {
				slog.ErrorContext(ctx, "a moved cast did not go on", "error", err)
			}
		case <-ctx.Done():
			if ran != nil {
				out = <-ran
			}
			return out, course.next, nil
		}
	}
	if course.moves.Is(courseAbandoned) {
		return out, course.next, ErrNeverResumed
	}
	return out, course.next, nil
}
