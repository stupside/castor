package execute

import (
	"sync"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/production"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// programRead is what reads the cast's program: one pull at a time, each taking the last one's place on the clock of the first.
type programRead struct {
	first *pull

	mu  sync.Mutex
	cur *pull
	// reached is how far the reads before cur got, which what is said of the read does not go back from.
	reached time.Duration
}

var _ producer = (*programRead)(nil)

func newProgramRead(first *pull) *programRead { return &programRead{first: first, cur: first} }

func (r *programRead) current() *pull {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cur
}

// carryOn has next, another rung of the source, take over about where the read got to.
func (r *programRead) carryOn(next *pull) { r.replace(next, r.Progress().Position) }

// seekTo has next take over from where the device asked, which may be before.
func (r *programRead) seekTo(next *pull) { r.replace(next, 0) }

func (r *programRead) replace(next *pull, reached time.Duration) {
	r.mu.Lock()
	left := r.cur
	r.cur, r.reached = next, reached
	r.mu.Unlock()
	left.stop(errReplaced)
}

// at is how far past where the cast began the program is when the reads' clock says pts.
func (r *programRead) at(pts time.Duration) time.Duration {
	return max(0, r.first.programAt(pts)-r.first.begins)
}

// clockAt is what the reads' clock says when the program is at past where the cast began, the inverse of at.
func (r *programRead) clockAt(at time.Duration) time.Duration {
	return r.first.clockAt(r.first.begins + at)
}

// Progress is what the read made, its position counted from where the cast began.
func (r *programRead) Progress() media.Progress {
	r.mu.Lock()
	cur, reached := r.cur, r.reached
	r.mu.Unlock()
	made := cur.progress()
	made.Position = max(reached, cur.begins-r.first.begins+made.Position)
	return made
}

// Done is closed once the read that speaks for the cast now has finished, cleanly or not, and its spool's write side with it.
func (r *programRead) Done() <-chan struct{} { return r.current().done }

func (r *programRead) Err() error {
	cur := r.current()
	select {
	case <-cur.done:
		return cur.err
	default:
		return nil
	}
}

func (r *programRead) Evidence() []string { return r.current().proc.Evidence().Lines }

// Fed is never a read's: castor holds none of its input.
func (r *programRead) Fed() bool { return false }

func (r *programRead) HardwareEncoder() string {
	return production.HardwareEncoder(r.current().floor.Video)
}
