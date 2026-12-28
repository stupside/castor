package cast

import (
	"context"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"

	castorv1 "github.com/stupside/castor/gen/castor/v1"
	"github.com/stupside/castor/internal/latest"
)

// cast is one cast this server runs, and where it stands for its watchers.
type cast struct {
	id        string
	device    *castorv1.Device
	source    *castorv1.Source
	mediaInfo *castorv1.MediaInfo
	start     time.Duration
	// order rises with every cast accepted; the latest to want a device keeps it.
	order int64
	// stop ends the cast; its cause is why, errStopped when asked.
	stop context.CancelCauseFunc
	now  *latest.Value[view]
	// done closes once the cast ended and let its device go.
	done chan struct{}
}

// view is a cast at one moment.
type view struct {
	status *castorv1.CastStatus
	ended  *castorv1.Ended
}

func newCast(id string, device *castorv1.Device, req *castorv1.CastRequest, stop context.CancelCauseFunc) *cast {
	return &cast{
		id:        id,
		device:    device,
		source:    proto.CloneOf(req.GetSource()),
		mediaInfo: proto.CloneOf(req.GetMediaInfo()),
		start:     req.GetStart().AsDuration(),
		stop:      stop,
		now: latest.New(view{
			status: &castorv1.CastStatus{State: &castorv1.CastStatus_Connecting{Connecting: &emptypb.Empty{}}},
		}),
		done: make(chan struct{}),
	}
}

// show publishes a new status snapshot until the cast has ended.
func (c *cast) show(status *castorv1.CastStatus) {
	c.now.Update(func(v view) (view, bool) {
		if v.ended != nil {
			return v, false
		}
		return view{status: proto.CloneOf(status)}, true
	})
}

// end publishes how the cast ended, once; the last status stays what it was.
func (c *cast) end(ended *castorv1.Ended) {
	c.now.Update(func(v view) (view, bool) {
		if v.ended != nil {
			return v, false
		}
		return view{status: v.status, ended: ended}, true
	})
}

// over reports whether the cast has ended.
func (c *cast) over() bool {
	v, _ := c.now.Load()
	return v.ended != nil
}
