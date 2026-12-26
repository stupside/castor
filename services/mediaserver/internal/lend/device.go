package lend

import (
	"context"
	"errors"
	"sync"
	"time"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
	castorv1 "github.com/stupside/castor/gen/castor/v1"
	"github.com/stupside/castor/internal/machine"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/wire"
	"google.golang.org/protobuf/types/known/durationpb"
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

// Device is the lent device as the engine sees it: its lender holds it for the whole cast and plays what it is asked.
type Device struct {
	line  *Line
	caps  media.Capabilities
	left  func()
	heard func(*castorv1.Playhead)

	// mu is held across pause and resume presses, so the viewer's and castor's never interleave.
	mu    sync.Mutex
	moves *machine.Machine[deviceState, deviceEvent]
	// Position calls overlap. A command invalidates all outstanding readings,
	// and a newer accepted reading invalidates earlier ones.
	requested, accepted uint64
	begins, runtime     time.Duration
	// handed is when the device took its stream.
	handed time.Time
	// askedAt is the last time anyone asked where the device plays.
	askedAt time.Time
	// said is the device's playback since it took its stream.
	said  health.Playback
	seeks *playback.SeekConfirmation
}

var _ playback.Device = (*Device)(nil)

// NewDevice plays on the device at the end of line, telling heard where it plays in the whole media.
func NewDevice(line *Line, caps media.Capabilities, left func(), heard func(*castorv1.Playhead)) *Device {
	return &Device{line: line, caps: caps, left: left, heard: heard, moves: lentDevice()}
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
	d.accepted = d.requested
	d.seeks = p.Seeks
	d.begins, d.runtime, d.said, d.handed = p.Begins, p.Stream.Length(), health.Playback{}, time.Now()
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
			runtime := &mediav1.DeviceCommand_Play_Runtime{Duration: durationpb.New(s.Length()), Seek: mediav1.DeviceCommand_Play_Runtime_SEEK_START}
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

// AwaitEnd waits for the device's end; once its lender has left, the cast's deliveries decide it.
func (d *Device) AwaitEnd(ctx context.Context) error {
	err := d.done(ctx, &mediav1.DeviceCommand_Call{Operation: &mediav1.DeviceCommand_Call_AwaitEnd{AwaitEnd: &mediav1.DeviceCommand_AwaitEnd{}}})
	if errors.Is(err, ErrLenderLeft) {
		<-ctx.Done()
		return ctx.Err()
	}
	return err
}

// Reload leaves the stream the device plays behind until the next Play, as when another attempt begins.
func (d *Device) Reload() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.leaveStream(context.Background())
}

// leaveStream drops the stream and every reading asked of it.
func (d *Device) leaveStream(ctx context.Context) {
	d.take(ctx, streamLeft)
	d.accepted = d.requested
}

// take moves the device by event, and counts the time it is held from there.
func (d *Device) take(ctx context.Context, event deviceEvent) {
	d.moves.Take(ctx, event)
	state, now := d.moves.State(), time.Now()
	d.said.Stopped.Set(state.held(), now)
	d.said.Castor.Set(state.byCastor(), now)
	d.said.Viewer = state.byViewer()
}

// Playback is what the device last said of its playback, and how long it was held, since it took its stream.
func (d *Device) Playback() health.Playback {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.said
}

func (d *Device) streaming() bool { return !d.moves.Is(noStream) }

// Pause and Resume are castor's hold while its read gets ahead.
func (d *Device) Pause(ctx context.Context) error { return d.Hold(ctx, Castor, true) }

func (d *Device) Resume(ctx context.Context) error { return d.Hold(ctx, Castor, false) }

// Hold sets or ends by's pause, pressing the device when that changes whether it should be paused.
func (d *Device) Hold(ctx context.Context, by Holder, held bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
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
				d.take(ctx, castorPauseFailed)
			}
			return err
		}
	}
	d.take(ctx, event)
	d.publish()
	return nil
}

// press pauses the device, or resumes it, and drops what it was asked before.
func (d *Device) press(ctx context.Context, pause bool) error {
	call := &mediav1.DeviceCommand_Call{Operation: &mediav1.DeviceCommand_Call_Resume{Resume: &mediav1.DeviceCommand_Resume{}}}
	if pause {
		call = &mediav1.DeviceCommand_Call{Operation: &mediav1.DeviceCommand_Call_Pause{Pause: &mediav1.DeviceCommand_Pause{}}}
	}
	err := d.done(ctx, call)
	d.accepted = d.requested
	return err
}

func (d *Device) Position(ctx context.Context) (at time.Duration, paused, ok bool) {
	d.mu.Lock()
	d.requested++
	request := d.requested
	asked := time.Now()
	d.askedAt = asked
	d.mu.Unlock()
	a, err := d.line.Call(ctx, &mediav1.DeviceCommand_Call{Operation: &mediav1.DeviceCommand_Call_Position{Position: &mediav1.DeviceCommand_Position{}}})
	p := a.GetPosition()
	if err != nil || p == nil {
		return 0, false, false
	}
	at, paused = p.GetAt().AsDuration(), p.GetPaused()
	d.mu.Lock()
	defer d.mu.Unlock()
	if request <= d.accepted || !d.streaming() {
		return 0, false, false
	}
	d.accepted = request

	paused, err = d.reconcile(ctx, paused)
	if err != nil {
		return 0, false, false
	}

	d.said.At, d.said.Asked = at, asked
	d.publish()
	return at, paused, true
}

// reconcile brings who holds the device in line with what it says, and says whether it is paused then.
// A press that fails leaves the state as it is, so the next reading tries again.
func (d *Device) reconcile(ctx context.Context, paused bool) (bool, error) {
	if !paused {
		d.take(ctx, viewerLetsGo)
	}
	switch state := d.moves.State(); {
	case state == pauseUnanswered:
		// Castor gave this pause up, so one that landed is undone rather than taken for the viewer's.
		if paused {
			if err := d.press(ctx, false); err != nil {
				return false, err
			}
		}
		d.take(ctx, castorLetsGo)
		return false, nil
	case paused && state == playing:
		d.take(ctx, viewerHolds)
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

// publish tells heard where the device plays in the whole media, once it said.
func (d *Device) publish() {
	if !d.streaming() || d.said.Asked.IsZero() {
		return
	}
	head := &castorv1.Playhead{Position: durationpb.New(d.begins + d.said.At), Paused: d.moves.State().held()}
	if d.runtime > 0 {
		head.Duration = durationpb.New(d.begins + d.runtime)
	}
	d.heard(head)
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
