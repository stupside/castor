package chromecast

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"

	castmedia "github.com/vishen/go-chromecast/cast"

	"github.com/stupside/castor/services/apiserver/internal/device"
)

var (
	errRefused = errors.New("chromecast refused the media: the receiver went idle with an error before playback began")
	errFailed  = errors.New("chromecast playback ended with receiver error")
)

// playback follows the one Play the device was last handed, from its LOAD to its end. What the receiver says becomes
// the facts of the device.Lifecycle every family shares; what is the Cast protocol's own stays here: which media
// session is the Play's, the code the receiver gave for an error, and the caption track to show.
// The session holds its lock around every use of it.
type playback struct {
	content string
	// receiver is the media receiver the Play loaded on, where its media commands go.
	receiver castmedia.Application
	// loadID is the request id of the Play's LOAD while its answer is awaited, zero from then on.
	loadID int
	// unconfirmed is the last status of content heard while awaiting that answer, which may be of an older session of the same URL.
	unconfirmed castmedia.Media
	// mediaSession is the receiver's session for the media, zero until it reports it.
	mediaSession int
	// receiverCode is the detailed code of the last error the receiver sent, zero when it sent none.
	receiverCode int
	// captionsWanted is a caption track of the playlist's own left to show; asked for once, so a viewer who turns it off keeps it off.
	captionsWanted bool

	life   *device.Lifecycle
	ending *device.Ending
	// identity carries the cast's id into the lifecycle's trace: the receiver's messages come from no call of the cast's.
	identity context.Context
}

// newPlayback starts following a Play of content loaded on receiver by the request loadID, whose playlist lists captions of its own or not.
func newPlayback(ctx context.Context, content string, loadID int, receiver castmedia.Application, listsCaptions bool) *playback {
	return &playback{
		content: content, loadID: loadID, receiver: receiver, captionsWanted: listsCaptions,
		life: device.NewLifecycle(familyType), ending: device.NewEnding(), identity: context.WithoutCancel(ctx),
	}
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
	if p.loadID != 0 && h.RequestID != p.loadID {
		if h.Type != msgClose {
			for _, status := range response.Status {
				if isStatusOf(status, p.content) {
					p.unconfirmed = status
				}
			}
			return editTracksInfo{}, false
		}
		// A receiver that closed answers nothing more.
		p.loadUnanswered()
	}
	p.loadID = 0
	p.apply(&response)
	return p.showCaptions(payload)
}

// loadUnanswered takes the last status of the content for the Play's own, as no answer will say which session is.
func (p *playback) loadUnanswered() {
	// The answer may have been heard as the wait for it was given up.
	if p.loadID == 0 {
		return
	}
	p.loadID = 0
	p.apply(&castmedia.MediaStatusResponse{Type: msgMediaStatus, Status: []castmedia.Media{p.unconfirmed}})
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

// stoppedPlaying is a status of media that ended without an error, as media a LOAD replaces does.
func stoppedPlaying(status castmedia.Media) bool {
	switch status.IdleReason {
	case idleFinished, idleCancelled, idleInterrupted:
		return status.PlayerState == stateIdle
	}
	return false
}

// observe turns one status into what it says of the device, if it is of this Play's media.
func (p *playback) observe(status castmedia.Media) {
	if p.mediaSession == 0 {
		if !isStatusOf(status, p.content) || status.MediaSessionId == 0 || stoppedPlaying(status) {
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
		switch {
		case stoppedPlaying(status):
			p.life.Stopped(p.identity)
		case status.IdleReason == idleError && p.life.Started():
			p.life.Failed(p.identity)
		case status.IdleReason == idleError:
			p.life.Refused(p.identity)
		}
	}
}

// showCaptions is the command that shows the playlist's own caption track once the receiver reports it.
func (p *playback) showCaptions(payload []byte) (editTracksInfo, bool) {
	if !p.captionsWanted || p.life.Over() {
		return editTracksInfo{}, false
	}
	for _, t := range reportedTracks(payload, p.mediaSession) {
		if t.Type == trackText {
			p.captionsWanted = false
			return editTracksInfo{Type: msgEditTracks, MediaSessionID: p.mediaSession, ActiveTrackIDs: []int{t.TrackID}}, true
		}
	}
	return editTracksInfo{}, false
}
