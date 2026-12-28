package lend

import (
	"context"
	"errors"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"

	"google.golang.org/protobuf/types/known/durationpb"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
	castorv1 "github.com/stupside/castor/gen/castor/v1"
	"github.com/stupside/castor/internal/machine"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/wire"
)

// headEvery is how often a playing device is asked where it plays.
const headEvery = 5 * time.Second

// ErrNotPlaying refuses a pause before the device took a stream.
var ErrNotPlaying = errors.New("the device plays no stream yet")

// Holder is who asks for the device to be held paused; it plays while no one does.
type Holder uint8

const (
	Castor Holder = iota
	// Viewer owns a user pause, whether requested through Castor or the remote.
	Viewer
)

// holds and letsGo are the holder's moves, and alone the state only it holds the device in.
func (h Holder) holds() deviceEvent {
	return [...]deviceEvent{Castor: castorHolds, Viewer: viewerHolds}[h]
}

func (h Holder) letsGo() deviceEvent {
	return [...]deviceEvent{Castor: castorLetsGo, Viewer: viewerLetsGo}[h]
}

func (h Holder) alone() deviceState {
	return [...]deviceState{Castor: heldByCastor, Viewer: heldByViewer}[h]
}

// deviceState is what the lent device is doing, and who holds it paused.
type deviceState uint8

const (
	// noStream is a device that took no stream yet, or was moved off the one it took.
	noStream deviceState = iota
	playing
	// pauseUnanswered is a device castor failed to pause, which may have paused all the same.
	pauseUnanswered
	heldByCastor
	heldByViewer
	heldByBoth
)

func (s deviceState) String() string {
	return [...]string{
		noStream:        "no-stream",
		playing:         "playing",
		pauseUnanswered: "pause-unanswered",
		heldByCastor:    "held-by-castor",
		heldByViewer:    "held-by-viewer",
		heldByBoth:      "held-by-both",
	}[s]
}

func (s deviceState) byCastor() bool { return s == heldByCastor || s == heldByBoth }
func (s deviceState) byViewer() bool { return s == heldByViewer || s == heldByBoth }
func (s deviceState) held() bool     { return s.byCastor() || s.byViewer() }

type deviceEvent uint8

const (
	streamHanded deviceEvent = iota
	streamLeft
	castorHolds
	castorLetsGo
	castorPauseFailed
	viewerHolds
	viewerLetsGo
)

func (e deviceEvent) String() string {
	return [...]string{
		streamHanded:      "stream-handed",
		streamLeft:        "stream-left",
		castorHolds:       "castor-holds",
		castorLetsGo:      "castor-lets-go",
		castorPauseFailed: "castor-pause-failed",
		viewerHolds:       "viewer-holds",
		viewerLetsGo:      "viewer-lets-go",
	}[e]
}

// lentDevice is the lifecycle of a lent device, which no one holds without a stream.
func lentDevice() *machine.Machine[deviceState, deviceEvent] {
	streaming := []deviceState{playing, pauseUnanswered, heldByCastor, heldByViewer, heldByBoth}
	return machine.New("lent device", noStream, nil, []machine.Edge[deviceState, deviceEvent]{
		{On: streamHanded, From: append([]deviceState{noStream}, streaming...), To: playing},
		{On: streamLeft, From: streaming, To: noStream},
		{On: castorHolds, From: []deviceState{playing, pauseUnanswered}, To: heldByCastor},
		{On: castorHolds, From: []deviceState{heldByViewer}, To: heldByBoth},
		{On: castorLetsGo, From: []deviceState{heldByCastor, pauseUnanswered}, To: playing},
		{On: castorLetsGo, From: []deviceState{heldByBoth}, To: heldByViewer},
		{On: castorPauseFailed, From: []deviceState{playing, pauseUnanswered}, To: pauseUnanswered},
		{On: viewerHolds, From: []deviceState{playing, pauseUnanswered}, To: heldByViewer},
		{On: viewerHolds, From: []deviceState{heldByCastor}, To: heldByBoth},
		{On: viewerLetsGo, From: []deviceState{heldByViewer}, To: playing},
		{On: viewerLetsGo, From: []deviceState{heldByBoth}, To: heldByCastor},
	}, nil)
}

// Heard is told whether the device is paused, and where it plays in the whole media, nil until it says.
type Heard func(paused bool, head *castorv1.Playhead)

// Device is the lent device as the engine sees it: its lender holds it for the whole cast and plays what it is asked.
type Device struct {
	line  *Line
	caps  media.Capabilities
	left  func()
	heard Heard

	// turn is held by whoever presses, seeks or stops the device until it answered, so presses never interleave and none spans two streams.
	turn *semaphore.Weighted

	// mu guards what follows, and is never held while the device is asked anything.
	mu     sync.Mutex
	moves  *machine.Machine[deviceState, deviceEvent]
	stream handed
	readings
}

var _ playback.Device = (*Device)(nil)

// NewDevice plays on the device at the end of line, telling heard how it plays.
func NewDevice(line *Line, caps media.Capabilities, left func(), heard Heard) *Device {
	return &Device{
		line:  line,
		caps:  caps,
		left:  left,
		heard: heard,
		turn:  semaphore.NewWeighted(1),
		moves: lentDevice(),
	}
}

// Play points the device at a stream, which plays whatever pause came before.
func (d *Device) Play(ctx context.Context, p playback.Request) error {
	play, err := played(p)
	if err != nil {
		return err
	}

	err = d.done(ctx, &mediav1.DeviceCommand_Call{Operation: &mediav1.DeviceCommand_Call_Play{Play: play}})
	if errors.Is(err, ErrLenderLeft) {
		// No attempt reaches a device whose lender has left, so recovery tries none.
		d.left()
	}
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.take(ctx, streamHanded)
	d.drop()
	d.said = health.Playback{}
	_, direct := p.Stream.(playback.Source)
	d.stream = handed{begins: p.Begins, runtime: p.Stream.Length(), at: time.Now(), seeks: p.Seeks, direct: direct}
	return nil
}

func played(p playback.Request) (*mediav1.DeviceCommand_Play, error) {
	play := &mediav1.DeviceCommand_Play{Url: p.URL.String()}
	for _, c := range p.Captions {
		play.Captions = append(play.Captions, wire.Caption(c, c.URL))
	}
	switch s := p.Stream.(type) {
	case playback.Source:
		source := &mediav1.DeviceCommand_Play_Source{
			Container: wire.Container[mediav1.Container](s.ContentType),
		}
		switch {
		case s.IsLive():
			source.Length = &mediav1.DeviceCommand_Play_Source_Live{Live: &mediav1.DeviceCommand_Play_Live{}}
		case s.Length() > 0:
			source.Length = &mediav1.DeviceCommand_Play_Source_Duration{Duration: durationpb.New(s.Length())}
		}
		play.Stream = &mediav1.DeviceCommand_Play_Source_{Source: source}
	case playback.Served:
		served := &mediav1.DeviceCommand_Play_Progressive{
			Container: wire.Container[mediav1.DeviceCommand_Play_Progressive_Container](s.ContentType),
		}
		switch {
		case s.IsLive():
			served.Timeline = &mediav1.DeviceCommand_Play_Progressive_Live{Live: &mediav1.DeviceCommand_Play_Live{}}
		case s.Length() > 0:
			runtime := &mediav1.DeviceCommand_Play_Runtime{
				Duration: durationpb.New(s.Length()),
				Seek:     mediav1.DeviceCommand_Play_Runtime_SEEK_START,
			}
			if s.TimeSeek() {
				runtime.Seek = mediav1.DeviceCommand_Play_Runtime_SEEK_TIME
			}
			served.Timeline = &mediav1.DeviceCommand_Play_Progressive_Runtime{Runtime: runtime}
		}
		play.Stream = &mediav1.DeviceCommand_Play_Progressive_{Progressive: served}
	case playback.Playlist:
		playlist := &mediav1.DeviceCommand_Play_Playlist{
			Segments: wire.Container[mediav1.DeviceCommand_Play_Playlist_Container](s.Segments),
		}
		switch {
		case s.IsLive():
			playlist.Length = &mediav1.DeviceCommand_Play_Playlist_Live{Live: &mediav1.DeviceCommand_Play_Live{}}
		case s.Length() > 0:
			playlist.Length = &mediav1.DeviceCommand_Play_Playlist_Duration{Duration: durationpb.New(s.Length())}
		}
		if s.EmbeddedCaptions {
			playlist.EmbeddedCaptions = &mediav1.DeviceCommand_Play_EmbeddedCaptions{}
		}
		play.Stream = &mediav1.DeviceCommand_Play_Playlist_{Playlist: playlist}
	default:
		return nil, errors.New("unsupported playback stream")
	}
	return play, nil
}

// unsteeredMost is how long past the end of its stream a cast nobody can steer goes on, for a viewer pausing at the device itself.
const unsteeredMost = 12 * time.Hour

// AwaitEnd waits for the device's end; once its lender has left, the cast's delivery decides it, and a cast without one is ended.
func (d *Device) AwaitEnd(ctx context.Context) error {
	err := d.done(ctx, &mediav1.DeviceCommand_Call{
		Operation: &mediav1.DeviceCommand_Call_AwaitEnd{AwaitEnd: &mediav1.DeviceCommand_AwaitEnd{}},
	})
	if errors.Is(err, ErrLenderLeft) {
		if stream, _ := d.current(); !stream.direct {
			select {
			case <-time.After(max(0, time.Until(stream.at.Add(stream.runtime))) + unsteeredMost):
			case <-ctx.Done():
			}
		}
		d.left()
		<-ctx.Done()
		return ctx.Err()
	}
	return err
}

// Reload leaves the stream the device plays behind until the next Play, once whatever the device is being told is done.
func (d *Device) Reload(ctx context.Context) {
	if d.turn.Acquire(ctx, 1) == nil {
		defer d.turn.Release(1)
	}
	d.leaveStream(ctx)
}

// leaveStream drops the stream and every reading asked of it. Its caller holds the turn, so no command is answered on the next stream.
func (d *Device) leaveStream(ctx context.Context) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.take(ctx, streamLeft)
	d.drop()
}

// take moves the device by event, and counts the time it is held from there.
func (d *Device) take(ctx context.Context, event deviceEvent) bool {
	taken := d.moves.Take(ctx, event)
	state, now := d.moves.State(), time.Now()
	d.said.Stopped.Set(state.held(), now)
	d.said.Castor.Set(state.byCastor(), now)
	d.said.Viewer = state.byViewer()
	return taken
}

// move is take for a caller that does not hold mu.
func (d *Device) move(ctx context.Context, event deviceEvent) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.take(ctx, event)
}

// Playback is what the device last said of its playback, and how long it was held, since it took its stream.
func (d *Device) Playback() health.Playback {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.said
}

// ViewerHolds says the viewer paused the device, whoever else holds it.
func (d *Device) ViewerHolds() bool { return d.moves.State().byViewer() }

func (d *Device) streaming() bool { return !d.moves.Is(noStream) }

// Pause and Resume are castor's hold while its read gets ahead.
func (d *Device) Pause(ctx context.Context) error { return d.Hold(ctx, Castor, true) }

func (d *Device) Resume(ctx context.Context) error { return d.Hold(ctx, Castor, false) }

// Hold sets or ends by's pause, pressing the device when that changes whether it should be paused.
func (d *Device) Hold(ctx context.Context, by Holder, held bool) error {
	if d.turn.Acquire(ctx, 1) != nil {
		return context.Cause(ctx)
	}
	defer d.turn.Release(1)
	if !d.streaming() {
		return ErrNotPlaying
	}
	was := d.moves.State()
	event, pressed := by.holds(), !was.held()
	if !held {
		event, pressed = by.letsGo(), was == by.alone() || was == pauseUnanswered
	}
	if !d.moves.Can(event) {
		// It holds the device already, or did not.
		return nil
	}
	if pressed {
		if err := d.press(ctx, held); err != nil {
			if by == Castor && held {
				d.move(ctx, castorPauseFailed)
			}
			return err
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.take(ctx, event) {
		// The device was taken off its stream meanwhile.
		return ErrNotPlaying
	}
	d.publish()
	return nil
}

// press pauses the device, or resumes it, and drops what it was asked before.
func (d *Device) press(ctx context.Context, pause bool) error {
	call := &mediav1.DeviceCommand_Call{
		Operation: &mediav1.DeviceCommand_Call_Resume{Resume: &mediav1.DeviceCommand_Resume{}},
	}
	if pause {
		call = &mediav1.DeviceCommand_Call{
			Operation: &mediav1.DeviceCommand_Call_Pause{Pause: &mediav1.DeviceCommand_Pause{}},
		}
	}
	err := d.done(ctx, call)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.drop()
	return err
}

func (d *Device) Position(ctx context.Context) (at time.Duration, paused, ok bool) {
	asked, reading, ok := d.asking(ctx)
	if !ok {
		return 0, false, false
	}
	a, err := d.line.Call(ctx, &mediav1.DeviceCommand_Call{
		Operation: &mediav1.DeviceCommand_Call_Position{Position: &mediav1.DeviceCommand_Position{}},
	})
	p := a.GetPosition()
	if err != nil || p == nil {
		return 0, false, false
	}
	// A command given since is answered first, as it makes this reading worthless.
	if d.turn.Acquire(ctx, 1) != nil {
		return 0, false, false
	}
	defer d.turn.Release(1)
	if !d.accepts(reading) {
		return 0, false, false
	}
	at = p.GetAt().AsDuration()
	if paused, err = d.reconcile(ctx, p.GetPaused()); err != nil {
		return 0, false, false
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.streaming() {
		return 0, false, false
	}
	d.place(at, asked)
	d.publish()
	return at, paused, true
}

// asking starts a reading, once whatever the device is being told is done: one asked before says nothing of the device after.
func (d *Device) asking(ctx context.Context) (asked time.Time, reading uint64, ok bool) {
	if d.turn.Acquire(ctx, 1) != nil {
		return time.Time{}, 0, false
	}
	defer d.turn.Release(1)
	d.mu.Lock()
	defer d.mu.Unlock()
	asked = time.Now()
	return asked, d.ask(asked), true
}

func (d *Device) accepts(reading uint64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.streaming() && d.accept(reading)
}

// reconcile brings who holds the device in line with what it says, and says whether it is paused then.
// A press that fails leaves the state as it is, so the next reading tries again.
func (d *Device) reconcile(ctx context.Context, paused bool) (bool, error) {
	if !paused {
		d.move(ctx, viewerLetsGo)
	}
	switch state := d.moves.State(); {
	case state == pauseUnanswered:
		// Castor gave this pause up, so one that landed is undone rather than taken for the viewer's.
		if paused {
			if err := d.press(ctx, false); err != nil {
				return false, err
			}
		}
		d.move(ctx, castorLetsGo)
		return false, nil
	case paused && state == playing:
		d.move(ctx, viewerHolds)
	case !paused && state == heldByCastor:
		// The viewer resumed, but buffering still requires a pause.
		return true, d.press(ctx, true)
	}
	return paused, nil
}

// Follow asks the device where it plays whenever nothing else has for a while, until ctx ends.
func (d *Device) Follow(ctx context.Context) {
	timer := time.NewTimer(headEvery)
	defer timer.Stop()
	defer d.moves.End(context.WithoutCancel(ctx))
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		wait := headEvery
		d.mu.Lock()
		if d.streaming() {
			wait = time.Until(d.askedAt.Add(headEvery))
		}
		d.mu.Unlock()
		if wait > 0 {
			timer.Reset(wait)
			continue
		}
		timer.Reset(headEvery)

		asking, cancel := context.WithTimeout(ctx, headEvery)
		d.Position(asking)
		cancel()
	}
}

func (d *Device) publish() {
	if !d.streaming() {
		return
	}
	var head *castorv1.Playhead
	if d.known() {
		head = &castorv1.Playhead{Position: durationpb.New(d.stream.begins + d.said.At)}
		if d.stream.runtime > 0 {
			head.Duration = durationpb.New(d.stream.begins + d.stream.runtime)
		}
	}
	d.heard(d.moves.State().held(), head)
}

func (d *Device) Capabilities() media.Capabilities { return d.caps }

func (d *Device) done(ctx context.Context, cmd *mediav1.DeviceCommand_Call) error {
	a, err := d.line.Call(ctx, cmd)
	if err != nil {
		return err
	}
	if e := a.GetError(); e != nil {
		return wire.FromDeviceError(e)
	}
	return nil
}
