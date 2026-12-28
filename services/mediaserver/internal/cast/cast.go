package cast

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/proto"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
	castorv1 "github.com/stupside/castor/gen/castor/v1"
	"github.com/stupside/castor/internal/castid"
	"github.com/stupside/castor/internal/latest"
	"github.com/stupside/castor/internal/machine"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/lend"
)

var (
	errStopped  = errors.New("cast stopped")
	errUndriven = errors.New("no device was lent to this cast")
	errEnded    = errors.New("the cast has ended")
)

// undriven is how long a cast waits for a device before it gives up.
const undriven = time.Minute

// cast is one cast: where it stands, its line to the device, and what it serves.
type cast struct {
	ctx    context.Context
	id     string
	cancel context.CancelCauseFunc
	caster Caster
	source origin
	start  time.Duration

	// machine moves only inside an update of now, so each move is taken and published as one.
	machine *machine.Machine[castState, castEvent]
	now     *latest.Value[view]
	done    chan struct{} // closes once the cast has ended

	line      *lend.Line
	publisher output.Publisher
	// viewer is what steers the cast, nil until it has its device.
	viewer atomic.Pointer[controls]
}

// newCast awaits its device for undriven, and no longer than parent lasts; lending it one starts the cast.
func newCast(
	parent context.Context,
	id string,
	publisher output.Publisher,
	caster Caster,
	src *mediav1.Source,
	start time.Duration,
) *cast {
	ctx, cancel := context.WithCancelCause(castid.With(parent, id))
	c := &cast{
		id:        id,
		ctx:       ctx,
		cancel:    cancel,
		caster:    caster,
		start:     start,
		source:    originOf(src),
		done:      make(chan struct{}),
		line:      lend.NewLine(),
		publisher: publisher,
	}
	c.machine = lifecycle()
	c.now = latest.New(view{
		status: &castorv1.CastStatus{State: &castorv1.CastStatus_Measuring{Measuring: &castorv1.MeasuringStatus{}}},
	})
	abandon := time.AfterFunc(undriven, func() { c.end(eventAbandon, errUndriven) })
	context.AfterFunc(ctx, func() {
		abandon.Stop()
		c.end(eventAbandon, outcome(ctx, nil))
	})
	return c
}

// view is a cast's status at one moment, and how it ended once it has.
type view struct {
	status *castorv1.CastStatus
	ended  *castorv1.Ended
}

// heard shows how the device plays while the cast is casting; a parked one stays where the viewer left it.
func (c *cast) heard(paused bool, head *castorv1.Playhead) {
	c.now.Update(func(now view) (view, bool) {
		if !c.machine.Is(stateCasting) {
			return now, false
		}
		next := view{status: proto.CloneOf(now.status)}
		show(next.status.GetCasting(), paused, head)
		return next, !proto.Equal(now.status, next.status)
	})
}

func show(casting *castorv1.CastingStatus, paused bool, head *castorv1.Playhead) {
	casting.Paused, casting.Playhead = paused, head
	if head != nil {
		//lint:ignore SA1019 released clients read the pause here.
		head.Paused = paused
	}
}

// seek and hold are the viewer's; a cast still awaiting its device plays nothing to steer.
func (c *cast) seek(ctx context.Context, at time.Duration) error {
	v := c.viewer.Load()
	if v == nil {
		return lend.ErrNotPlaying
	}
	return v.seek(ctx, at)
}

func (c *cast) hold(ctx context.Context, held bool) error {
	v := c.viewer.Load()
	if v == nil {
		return lend.ErrNotPlaying
	}
	return v.hold(ctx, held)
}

// leave cuts the line to the device, and ends a parked cast, which has no delivery left to end it.
func (c *cast) leave() {
	c.line.Leave()
	// Whatever was being asked of the device fails now, and shows in the cast before the next turn is taken.
	v := c.viewer.Load()
	_, done := v.begin(c.ctx)
	defer done()
	if v.parked() {
		c.cancel(lend.ErrLenderLeft)
	}
}
