package chromecast

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"

	castmedia "github.com/vishen/go-chromecast/cast"

	"github.com/stupside/castor/internal/machine"
	"github.com/stupside/castor/services/apiserver/internal/device"
)

var (
	errRefused = errors.New("chromecast refused the media: the receiver went idle with an error before playback began")
	errFailed  = errors.New("chromecast playback ended with receiver error")
)

// captionsState is a playlist's own caption track, from the playlist listing it to the receiver being asked to show it.
type captionsState uint8

const (
	// captionsListed is a track the receiver has not been asked to show.
	captionsListed captionsState = iota
	// captionsAsked is a track the receiver was asked to show, once, so a viewer who turns it off keeps it off.
	captionsAsked
)

func (s captionsState) String() string {
	return [...]string{captionsListed: "listed", captionsAsked: "asked"}[s]
}

type captionsEvent uint8

const captionsShown captionsEvent = iota

func (captionsEvent) String() string { return "shown" }

// ownCaptions is the track of a playlist that lists captions of its own.
func ownCaptions() *machine.Machine[captionsState, captionsEvent] {
	return machine.New("chromecast captions", captionsListed, []captionsState{captionsAsked}, []machine.Edge[captionsState, captionsEvent]{
		{On: captionsShown, From: []captionsState{captionsListed}, To: captionsAsked},
	}, nil)
}

// playback follows the one Play the device was last handed, from its LOAD to its end. What the receiver says becomes
// the facts of the device.Lifecycle every family shares; what is the Cast protocol's own stays here: which media
// session is the Play's, the code the receiver gave for an error, and the caption track to show.
// The session holds its lock around every use of it.
type playback struct {
	content string
	// transport is the media receiver the Play loaded on, where its media commands go.
	transport string
	// mediaSession is the receiver's session for the media, zero until it reports it.
	mediaSession int
	// receiverCode is the detailed code of the last error the receiver sent, zero when it sent none.
	receiverCode int
	// captions is the playlist's own caption track, nil for a playlist that lists none.
	captions *machine.Machine[captionsState, captionsEvent]

	life   *device.Lifecycle
	ending *device.Ending
	// identity carries the cast's id into the lifecycle's trace: the receiver's messages come from no call of the cast's.
	identity context.Context
}

// newPlayback starts following a Play of content loaded on transport, whose playlist lists captions of its own or not.
func newPlayback(ctx context.Context, content, transport string, listsCaptions bool) *playback {
	p := &playback{
		content: content, transport: transport,
		life: device.NewLifecycle(familyType), ending: device.NewEnding(), identity: context.WithoutCancel(ctx),
	}
	if listsCaptions {
		p.captions = ownCaptions()
	}
	return p
}

// abandon ends the trace of a Play its session is done with before it ended; a session with no Play has none to end.
func (p *playback) abandon() {
	if p != nil {
		p.life.Abandon(p.identity)
	}
}

// outcome is the error the Play ended on, nil for a clean end.
func (p *playback) outcome() error {
	switch {
	case p.life.WasRefused():
		return p.named(errRefused)
	case p.life.HasFailed():
		return p.named(errFailed)
	}
	return nil
}

// named is err with the receiver's own code for why it failed, when it gave one.
func (p *playback) named(err error) error {
	if err == nil || p.receiverCode == 0 {
		return err
	}
	return fmt.Errorf("%w (receiver error code %d)", err, p.receiverCode)
}

// hear folds one receiver message into the Play, and returns the command the Play now asks the receiver for.
func (p *playback) hear(h messageHeader, payload []byte) (editTracksInfo, bool) {
	if h.DetailedErrorCode != 0 {
		p.receiverCode = h.DetailedErrorCode
	}
	var response castmedia.MediaStatusResponse
	if json.Unmarshal(payload, &response) != nil {
		return editTracksInfo{}, false
	}
	p.apply(&response)
	return p.showCaptions(payload)
}

// apply turns a message into what it says of the device, and ends the Play once that ends it.
func (p *playback) apply(response *castmedia.MediaStatusResponse) {
	switch response.Type {
	case msgClose:
		p.life.Stopped(p.identity)
	case msgMediaStatus:
		for _, status := range response.Status {
			p.observe(status)
		}
	}
	if p.life.Over() {
		p.ending.Finish(p.outcome())
	}
}

// isStatusOf is whether a status names the stream loaded; one that names none may be another sender's.
func isStatusOf(status castmedia.Media, content string) bool {
	return status.Media.ContentId == content
}

// observe turns one status into what it says of the device, if it is of this Play's media.
func (p *playback) observe(status castmedia.Media) {
	if p.mediaSession == 0 {
		if !isStatusOf(status, p.content) || status.MediaSessionId == 0 {
			return
		}
		p.mediaSession = status.MediaSessionId
	} else if status.MediaSessionId != p.mediaSession {
		return
	}
	switch status.PlayerState {
	case stateBuffering, statePlaying, statePaused:
		p.life.Played(p.identity)
	case stateIdle:
		switch status.IdleReason {
		case idleError:
			if p.life.Started() {
				p.life.Failed(p.identity)
			} else {
				p.life.Refused(p.identity)
			}
		case idleFinished, idleCancelled, idleInterrupted:
			p.life.Stopped(p.identity)
		}
	}
}

// showCaptions is the command that shows the playlist's own caption track once the receiver reports it.
func (p *playback) showCaptions(payload []byte) (editTracksInfo, bool) {
	if p.captions == nil || !p.captions.Is(captionsListed) || p.life.Over() {
		return editTracksInfo{}, false
	}
	for _, t := range reportedTracks(payload, p.mediaSession) {
		if t.Type == trackText && p.captions.Take(p.identity, captionsShown) {
			return editTracksInfo{Type: msgEditTracks, MediaSessionID: p.mediaSession, ActiveTrackIDs: []int{t.TrackID}}, true
		}
	}
	return editTracksInfo{}, false
}
