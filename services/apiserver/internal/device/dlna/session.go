package dlna

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"

	"github.com/huin/goupnp"
	"github.com/huin/goupnp/soap"

	"github.com/stupside/castor/services/apiserver/internal/device"
)

// actionTimeout keeps an unresponsive device from wedging an AVTransport action.
const actionTimeout = 10 * time.Second

// session is a device driven over AVTransport with a generic client, since goupnp av1 hardcodes the :1 URN.
type session struct {
	transport goupnp.ServiceClient
	caps      *mediav1.Capabilities
	// sinks is how the device names each container it accepts.
	sinks map[mediav1.Container]sinkEntry
	// played is the stream castor last handed the renderer, nil before any.
	played atomic.Pointer[handed]
}

// handed is one stream castor handed the renderer, and what the renderer said of it since.
type handed struct {
	uri string
	// before are the streams castor handed it earlier, one of which it still holds where the later ones went unanswered.
	before []string
	// moved is set once the playhead was seen moving, before which its 0:00:00 says nothing.
	moved atomic.Bool
}

// holder is whose stream a renderer holds.
type holder uint8

const (
	// unknownHolder is a renderer that does not say.
	unknownHolder holder = iota
	castorHolds
	anotherHolds
)

// holderOf is whose stream uri names.
func (h *handed) holderOf(uri string) holder {
	switch {
	case strings.TrimSpace(uri) == "", namesStream(uri, "NOT_IMPLEMENTED"):
		return unknownHolder
	case namesStream(uri, h.uri), h.namesEarlier(uri):
		return castorHolds
	}
	return anotherHolds
}

// namesEarlier is whether uri names a stream castor handed before this one.
func (h *handed) namesEarlier(uri string) bool {
	return !namesStream(uri, h.uri) && slices.ContainsFunc(h.before, func(stream string) bool { return namesStream(uri, stream) })
}

// namesStream is whether a renderer's answer names stream, which some pad or put in another case.
func namesStream(answer, stream string) bool {
	return strings.EqualFold(strings.TrimSpace(answer), stream)
}

func (s *session) Capabilities() *mediav1.Capabilities { return s.caps }

// name is the device's FriendlyName, else its location.
func (s *session) name() string {
	var friendly, location string
	if s.transport.RootDevice != nil {
		friendly = s.transport.RootDevice.Device.FriendlyName
	}
	if s.transport.Location != nil {
		location = s.transport.Location.String()
	}
	return cmp.Or(friendly, location, "DLNA device")
}

var (
	_ device.Device = (*session)(nil)
	_ device.Seeker = (*session)(nil)
)

const (
	transportLockedAttempts = 5
	transportLockedDelay    = 300 * time.Millisecond
)

// Play hands over one video resource, announcing the caption to show beside it when there is one.
func (s *session) Play(ctx context.Context, playback device.Playback) error {
	entry, ok := s.sinks[playback.Container()]
	if !ok {
		return fmt.Errorf("the device does not advertise container %v", playback.Container())
	}
	samsung := samsungRenderer(s.transport.RootDevice)
	metadata, err := buildDIDLMetadata(entry, playback, samsung)
	if err != nil {
		return fmt.Errorf("building DIDL-Lite metadata: %w", err)
	}
	slog.DebugContext(ctx, "DIDL metadata", "xml", metadata)

	setURI := &struct {
		InstanceID         string
		CurrentURI         string
		CurrentURIMetaData string
	}{"0", playback.URL.String(), metadata}
	err = s.action(ctx, "SetAVTransportURI", setURI)
	// A renderer may refuse a new stream while paused, so it is stopped first.
	if upnpError(err, transitionUnavailable) && s.stop(ctx) == nil {
		err = s.action(ctx, "SetAVTransportURI", setURI)
	}
	// A renderer that did not answer may have taken the stream all the same.
	if _, refused := errors.AsType[*soap.SOAPFaultError](err); !refused {
		var before []string
		if last := s.played.Load(); last != nil {
			before = append(slices.Clone(last.before), last.uri)
		}
		s.played.Store(&handed{uri: playback.URL.String(), before: before})
	}
	if err != nil {
		return fmt.Errorf("setting transport URI: %w", err)
	}

	if err := s.startPlayback(ctx, playback.URL); err != nil {
		return fmt.Errorf("starting playback: %w", err)
	}
	return nil
}

// playingStream confirms both playback and the resource, since an older stream playing is not success.
func (s *session) playingStream(ctx context.Context, streamURL *url.URL) bool {
	ctx, cancel := context.WithTimeout(ctx, actionTimeout)
	defer cancel()
	state, err := s.playState(ctx, streamURL, false)
	return err == nil && state == statePlaying
}

func (s *session) holdsURI(ctx context.Context, streamURL *url.URL) error {
	uri, err := s.currentURI(ctx)
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if err != nil {
		return err
	}
	if !namesStream(uri, streamURL.String()) {
		return errors.New("renderer holds a different URI")
	}
	return nil
}

// currentURI is the stream the renderer holds now, whoever handed it.
func (s *session) currentURI(ctx context.Context) (string, error) {
	var response struct{ CurrentURI string }
	err := s.transport.SOAPClient.PerformActionCtx(ctx, s.transport.Service.ServiceType,
		"GetMediaInfo", &struct{ InstanceID string }{"0"}, &response)
	return response.CurrentURI, err
}

// shownCaption is the one caption a renderer is told of: the default, else the first.
func shownCaption(captions []*mediav1.DeviceCommand_Caption) *mediav1.DeviceCommand_Caption {
	for _, c := range captions {
		if c.GetDefault() {
			return c
		}
	}
	if len(captions) > 0 {
		return captions[0]
	}
	return nil
}

func (s *session) Pause(ctx context.Context) error {
	err := s.action(ctx, "Pause", &struct{ InstanceID string }{"0"})
	if upnpError(err, invalidAction, optionalActionNotImplemented) {
		err = fmt.Errorf("%w: %w", device.ErrUnsupported, err)
	}
	if err != nil {
		return fmt.Errorf("pausing playback: %w", err)
	}
	return nil
}

// Seek moves the renderer within the stream it plays, counted from that stream's own start.
func (s *session) Seek(ctx context.Context, at time.Duration) error {
	loading, cancel := context.WithTimeout(ctx, playTransitionTimeout)
	defer cancel()
	for attempt := 1; ; attempt++ {
		err := s.action(ctx, "Seek", &struct{ InstanceID, Unit, Target string }{"0", "REL_TIME", clock(at.Truncate(time.Second))})
		if err == nil {
			return nil
		}
		// A Samsung refuses a seek while it still loads from the one before.
		if !upnpError(err, transitionUnavailable) || attempt == playTransitionLimit || !s.awaitLoaded(loading) {
			return fmt.Errorf("seeking playback: %w", err)
		}
		slog.DebugContext(ctx, "the renderer refused a seek it may take now, asking again", "attempt", attempt+1)
	}
}

func (s *session) Resume(ctx context.Context) error {
	if err := s.sendPlay(ctx); err != nil {
		return fmt.Errorf("resuming playback: %w", err)
	}
	return nil
}

func retryTransportLocked(ctx context.Context, do func() error) error {
	var err error
	for attempt := 1; ; attempt++ {
		if cause := context.Cause(ctx); cause != nil {
			return errors.Join(err, cause)
		}
		err = do()
		if !upnpError(err, transportLocked) || attempt == transportLockedAttempts {
			return err
		}
		slog.DebugContext(ctx, "transport locked, retrying action", "attempt", attempt+1)
		select {
		case <-ctx.Done():
			return errors.Join(err, context.Cause(ctx))
		case <-time.After(transportLockedDelay):
		}
	}
}

// AVTransport error codes.
const (
	invalidAction                = 401
	optionalActionNotImplemented = 602
	transitionUnavailable        = 701
	transportLocked              = 705
)

// upnpError is whether the device refused an action with one of codes.
func upnpError(err error, codes ...int) bool {
	fault, ok := errors.AsType[*soap.SOAPFaultError](err)
	return ok && slices.Contains(codes, fault.Detail.UPnPError.Errorcode)
}

// action performs a SOAP action namespaced to the service version the device published, again while its transport is locked.
func (s *session) action(ctx context.Context, name string, request any) error {
	return retryTransportLocked(ctx, func() error {
		ctx, cancel := context.WithTimeout(ctx, actionTimeout)
		defer cancel()
		return s.perform(ctx, name, request)
	})
}

// perform sends one action for as long as ctx allows.
func (s *session) perform(ctx context.Context, name string, request any) error {
	err := s.transport.SOAPClient.PerformActionCtx(
		ctx, s.transport.Service.ServiceType, name, request, nil)
	// goupnp formats HTTP errors with %v, so preserve the context cause structurally.
	if err != nil && ctx.Err() != nil {
		return errors.Join(err, context.Cause(ctx))
	}
	return err
}

const transportQuery = "GetTransportInfo"

// idlePolls is how many polls in a row a device may sit stopped with nothing playing before it is taken to have refused the stream.
const idlePolls = 15

// transportState is AVTransport's TransportState.
type transportState string

const (
	statePlaying       transportState = "PLAYING"
	statePaused        transportState = "PAUSED_PLAYBACK"
	stateRecording     transportState = "RECORDING"
	stateStopped       transportState = "STOPPED"
	stateTransitioning transportState = "TRANSITIONING"
	stateNoMedia       transportState = "NO_MEDIA_PRESENT"
)

func (t transportState) active() bool {
	return t == statePlaying || t == statePaused || t == stateRecording
}

// idle is a renderer holding no stream.
func (t transportState) idle() bool { return t == stateStopped || t == stateNoMedia }

// phase is what a transport state says of the stream the renderer was handed.
func (t transportState) phase() device.Phase {
	switch {
	case t.active():
		return device.Holding
	case t.idle():
		return device.Idle
	}
	return device.Settling
}

// transportStatusError is AVTransport's TransportStatus of a renderer that failed.
const transportStatusError = "ERROR_OCCURRED"

// takenOverPolls is how many polls in a row another sender's stream is seen before castor's is over, as a renderer may name one oddly once.
const takenOverPolls = 2

// AwaitEnd polls AVTransport because UPnP families share no dependable event subscription.
func (s *session) AwaitEnd(ctx context.Context) error {
	// A renderer never seen naming castor's stream names streams its own way, so another name says nothing.
	namedCastors := false
	others := 0
	return awaitTransportEnd(ctx, s.name(), func(ctx context.Context) (transportInfo, error) {
		info, err := s.transportInfo(ctx)
		if err != nil || !info.CurrentTransportState.active() {
			return info, err
		}
		switch s.holder(ctx) {
		case castorHolds:
			namedCastors, others = true, 0
		case anotherHolds:
			others++
		case unknownHolder:
			others = 0
		}
		if namedCastors && others >= takenOverPolls {
			return transportInfo{CurrentTransportState: stateNoMedia}, nil
		}
		return info, nil
	})
}

// awaitTransportEnd runs AVTransport's polls through the playback lifecycle every polled family shares.
func awaitTransportEnd(ctx context.Context, name string, poll func(context.Context) (transportInfo, error)) error {
	return device.AwaitPlayback(ctx, familyType, name, transportQuery, transportPoll(poll))
}

// transportPoll is AVTransport as a polled device.
type transportPoll func(context.Context) (transportInfo, error)

func (p transportPoll) Read(ctx context.Context) (device.Reading, error) {
	info, err := p(ctx)
	if err != nil {
		return device.Reading{}, err
	}
	reading := device.Reading{Phase: info.CurrentTransportState.phase(), Observed: string(info.CurrentTransportState)}
	if info.CurrentTransportStatus == transportStatusError {
		reading.Fault = &device.PlaybackError{Err: fmt.Errorf("the device went %s with transport status %s", info.CurrentTransportState, info.CurrentTransportStatus)}
	}
	return reading, nil
}

func (transportPoll) Patience() device.Patience { return device.IdlePolls(idlePolls) }

func (transportPoll) Refusal(device.Reading) error {
	return fmt.Errorf("the device refused the stream: it stayed stopped for %d polls without playing", idlePolls)
}

type transportInfo struct {
	CurrentTransportState  transportState
	CurrentTransportStatus string
}

func (s *session) transportInfo(ctx context.Context) (transportInfo, error) {
	var response transportInfo
	err := s.transport.SOAPClient.PerformActionCtx(ctx, s.transport.Service.ServiceType,
		transportQuery, &struct{ InstanceID string }{"0"}, &response)
	return response, err
}

// Stop ends castor's stream; one another sender handed the renderer since is left alone.
func (s *session) Stop(ctx context.Context) error {
	if s.played.Load() == nil || s.holder(ctx) == anotherHolds {
		return nil
	}
	return s.stop(ctx)
}

// holder asks the renderer whose stream it holds, unknown where it does not say in time.
func (s *session) holder(ctx context.Context) holder {
	played := s.played.Load()
	if played == nil {
		return unknownHolder
	}
	asking, cancel := context.WithTimeout(ctx, device.HolderTimeout)
	defer cancel()
	uri, err := s.currentURI(asking)
	if err != nil {
		return unknownHolder
	}
	return played.holderOf(uri)
}

// stop ends whatever the renderer plays.
func (s *session) stop(ctx context.Context) error {
	err := s.action(ctx, "Stop", &struct{ InstanceID string }{"0"})
	if err == nil {
		return nil
	}
	// A renderer may refuse Stop while it holds nothing, whichever error it gives, and may obey one it answers badly.
	asking, cancel := context.WithTimeout(ctx, actionTimeout)
	defer cancel()
	if info, _ := s.transportInfo(asking); info.CurrentTransportState.idle() {
		return nil
	}
	return fmt.Errorf("stopping playback: %w", err)
}

func (s *session) Close() error {
	return nil
}
