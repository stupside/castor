package chromecast

import (
	"context"
	"encoding/json/v2"
	"log/slog"

	castmedia "github.com/vishen/go-chromecast/cast"

	"github.com/stupside/castor/services/apiserver/internal/device"
)

// AwaitEnd observes the Cast channel rather than polling it.
func (s *session) AwaitEnd(ctx context.Context) error {
	s.watchMu.Lock()
	var e *device.Ending
	if s.watch != nil {
		e = s.watch.ending
	}
	s.watchMu.Unlock()
	return device.AwaitEnding(
		ctx, e, s.ch.gone, s.ch.why, s.name, "the Cast connection closed while the cast was playing",
	)
}

// follow makes p the Play the session follows, and gives up the one it followed.
func (s *session) follow(p *playback) {
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	s.watch.abandon()
	s.watch = p
}

// watchMessage lets the Play hear what the receiver says, and asks the receiver for what the Play then wants.
func (s *session) watchMessage(h messageHeader, payload []byte) {
	if p, show, ok := s.hear(h, payload); ok {
		// Off the reader, which alone delivers the answer.
		go s.askForCaptions(p, show)
	}
}

// hear gives the Play a message under the session's lock, and returns the Play with what it asks for.
func (s *session) hear(h messageHeader, payload []byte) (p *playback, show editTracksInfo, ok bool) {
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	if s.watch == nil {
		return nil, editTracksInfo{}, false
	}
	show, ok = s.watch.hear(h, payload)
	return s.watch, show, ok
}

// askForCaptions asks the receiver to show p's captions, again at its next status if it refuses.
func (s *session) askForCaptions(p *playback, show editTracksInfo) {
	slog.Info("asking the chromecast to show the captions", "track", show.ActiveTrackIDs[0])
	reply, _, err := s.ch.request(context.Background(), p.receiver.TransportId, nsMedia, &show)
	if err != nil {
		slog.Warn("the chromecast did not say whether it shows the captions", "error", err)
		return
	}
	var answer castmedia.PayloadHeader
	if json.Unmarshal(reply, &answer) == nil && answer.Type == msgMediaStatus {
		return
	}
	slog.Warn("the chromecast refused to show the captions", "answer", answer.Type)
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	p.captionsWanted = true
}
