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

// ErrNotPlaying refuses a pause before the device took a stream.
var ErrNotPlaying = errors.New("the device plays no stream yet")

// Holder is who holds the device paused; it plays while no one does.
type Holder uint8

const (
	Castor Holder = 1 << iota
	// Viewer owns a user pause, whether requested through Castor or the remote.
	Viewer
)

// deviceState is what the lent device is doing, as the last stream handed and the last hold left it.
type deviceState uint8

const (
	// noStream is a device that took no stream yet, or was moved off the one it took.
	noStream deviceState = iota
	playing
	// held is a device paused by at least one holder.
	held
)

func (s deviceState) String() string {
	return [...]string{noStream: "no-stream", playing: "playing", held: "held"}[s]
}

type deviceEvent uint8

const (
	streamHanded deviceEvent = iota
	streamLeft
	holdBegun
	holdEnded
)

func (e deviceEvent) String() string {
	return [...]string{streamHanded: "stream-handed", streamLeft: "stream-left", holdBegun: "hold-begun", holdEnded: "hold-ended"}[e]
}

// lentDevice is the lifecycle of a lent device: held exactly while someone holds it, and never without a stream.
func lentDevice() *machine.Machine[deviceState, deviceEvent] {
	return machine.New("lent device", noStream, nil, []machine.Edge[deviceState, deviceEvent]{
		{On: streamHanded, From: []deviceState{noStream, playing, held}, To: playing},
		{On: streamLeft, From: []deviceState{playing, held}, To: noStream},
		{On: holdBegun, From: []deviceState{playing}, To: held},
		{On: holdEnded, From: []deviceState{held}, To: playing},
	}, nil)
}

// Device is the lent device as the engine sees it: its lender holds it for the whole cast and plays what it is asked.
type Device struct {
	line  *Line
	caps  media.Capabilities
	left  func()
	heard func(*castorv1.Playhead)

	// mu is held across pause and resume presses, so the viewer's and castor's never interleave.
	mu sync.Mutex
	// moves is held exactly while holders is not empty; only handStream, leaveStream and hold change either.
	moves   *machine.Machine[deviceState, deviceEvent]
	holders Holder
	// Position calls overlap. A command invalidates all outstanding readings,
	// and a newer accepted reading invalidates earlier ones.
	requested, accepted uint64
	begins, runtime     time.Duration
	at                  time.Duration
	// askedAt is the last time anyone asked where the device plays, saidAt the last it answered.
	askedAt, saidAt time.Time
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
	d.handStream(ctx)
	d.accepted = d.requested
	d.begins, d.runtime, d.saidAt = p.Begins, p.Stream.Length(), time.Time{}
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

// Reload leaves the stream the device plays behind until the next Play, as when the viewer moved the cast.
func (d *Device) Reload() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.leaveStream()
	d.accepted = d.requested
}

// Where is where in the whole media the device plays, by what it last said.
func (d *Device) Where() time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.saidAt.IsZero() {
		return d.begins
	}
	at := d.at
	if d.moves.Is(playing) {
		at += time.Since(d.saidAt)
	}
	if d.runtime > 0 {
		at = min(at, d.runtime)
	}
	return d.begins + at
}

// Stop ends the stream castor handed the device.
func (d *Device) Stop(ctx context.Context) error {
	return d.done(ctx, &mediav1.DeviceCommand_Call{Operation: &mediav1.DeviceCommand_Call_Stop{Stop: &mediav1.DeviceCommand_Stop{}}})
}

// handStream is a stream handed, which plays whatever pause came before.
func (d *Device) handStream(ctx context.Context) {
	d.holders = 0
	d.moves.Take(ctx, streamHanded)
}

// leaveStream is the device moved off its stream, which no one holds any longer.
func (d *Device) leaveStream() {
	d.holders = 0
	d.moves.Take(context.Background(), streamLeft)
}

// hold is who holds the device now, paused while anyone does.
func (d *Device) hold(ctx context.Context, holders Holder) {
	before := d.holders
	d.holders = holders
	switch {
	case before == 0 && holders != 0:
		d.moves.Take(ctx, holdBegun)
	case before != 0 && holders == 0:
		d.moves.Take(ctx, holdEnded)
	}
}

func (d *Device) streaming() bool { return !d.moves.Is(noStream) }

// Pause and Resume are castor's hold while its read gets ahead.
func (d *Device) Pause(ctx context.Context) error { return d.Hold(ctx, Castor, true) }

func (d *Device) Resume(ctx context.Context) error { return d.Hold(ctx, Castor, false) }

// Hold sets or ends by's pause, pressing the device when that changes whether it should be paused.
func (d *Device) Hold(ctx context.Context, by Holder, held bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.streaming() {
		return ErrNotPlaying
	}
	holders := d.holders &^ by
	if held {
		holders |= by
	}
	if pause := holders != 0; pause != (d.holders != 0) {
		if err := d.done(ctx, press(pause)); err != nil {
			return err
		}
		d.accepted = d.requested
	}
	d.hold(ctx, holders)
	d.publish()
	return nil
}

// press is the call that pauses the device, or resumes it.
func press(pause bool) *mediav1.DeviceCommand_Call {
	if pause {
		return &mediav1.DeviceCommand_Call{Operation: &mediav1.DeviceCommand_Call_Pause{Pause: &mediav1.DeviceCommand_Pause{}}}
	}
	return &mediav1.DeviceCommand_Call{Operation: &mediav1.DeviceCommand_Call_Resume{Resume: &mediav1.DeviceCommand_Resume{}}}
}

func (d *Device) Position(ctx context.Context) (at time.Duration, paused, ok bool) {
	d.mu.Lock()
	d.requested++
	request := d.requested
	d.askedAt = time.Now()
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

	switch {
	case paused && d.holders == 0:
		d.hold(ctx, Viewer)
	case !paused && d.holders&Castor != 0:
		// The viewer resumed, but buffering still requires a pause. Keep
		// that hold on failure so the next observation can retry it.
		d.hold(ctx, Castor)
		if err := d.done(ctx, press(true)); err != nil {
			return 0, false, false
		}
		d.accepted = d.requested
		paused = true
	case !paused && d.holders == Viewer:
		d.hold(ctx, 0)
	}

	d.at, d.saidAt = at, time.Now()
	d.publish()
	return at, paused, true
}

// Follow asks the device where it plays whenever nothing else has for a while, until ctx ends.
func (d *Device) Follow(ctx context.Context) {
	timer := time.NewTimer(health.HeadEvery)
	defer timer.Stop()
	defer d.moves.End(context.WithoutCancel(ctx))
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		wait := health.HeadEvery
		d.mu.Lock()
		if d.streaming() {
			wait = time.Until(d.askedAt.Add(health.HeadEvery))
		}
		d.mu.Unlock()
		if wait > 0 {
			timer.Reset(wait)
			continue
		}
		timer.Reset(health.HeadEvery)

		asking, cancel := context.WithTimeout(ctx, health.HeadEvery)
		d.Position(asking)
		cancel()
	}
}

// publish tells heard where the device plays in the whole media, once it said.
func (d *Device) publish() {
	if !d.streaming() || d.saidAt.IsZero() {
		return
	}
	head := &castorv1.Playhead{Position: durationpb.New(d.begins + d.at), Paused: d.moves.Is(held)}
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
