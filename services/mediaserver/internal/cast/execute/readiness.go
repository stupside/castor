package execute

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/stupside/castor/internal/telemetry"
)

// presentationReadiness records the evidence preparation acquired before a
// device may receive a URL. The two paths have different evidence: a source
// handoff is eligible for self-fetch, while a served output was validated.
type presentationReadiness uint8

const (
	sourceEligible presentationReadiness = iota + 1
	outputValidated
)

// readyPresentation is the only presentation the coordinator may hand to a
// device. Preparation can retain a partial presentation for cleanup and
// failure evidence without making it ready for playback.
type readyPresentation struct{ presentation }

func certifyPresentation(p presentation) (readyPresentation, error) {
	if p.target == nil || p.contentType == "" {
		return readyPresentation{}, fmt.Errorf("presentation has no playable target")
	}
	switch p.readiness {
	case sourceEligible:
		if !p.source || p.delivery != nil {
			return readyPresentation{}, fmt.Errorf("source handoff has inconsistent delivery")
		}
	case outputValidated:
		if p.source || p.delivery == nil {
			return readyPresentation{}, fmt.Errorf("validated output has inconsistent delivery")
		}
	default:
		return readyPresentation{}, fmt.Errorf("presentation has no readiness evidence")
	}
	return readyPresentation{presentation: p}, nil
}

func (p readyPresentation) play(ctx context.Context, device Device) error {
	return hand(ctx, device, Playback{URL: p.target, Captions: p.captions, Stream: p.stream(), Begins: p.reached.began})
}

// stream is how what the device is handed reaches it.
func (p presentation) stream() Stream {
	switch {
	case p.source:
		return Source{ContentType: p.contentType, Runtime: p.runtime, Live: p.live}
	case p.segments != "":
		return Playlist{Runtime: p.runtime, Segments: p.segments, Live: p.live, EmbeddedCaptions: p.embeddedCaptions}
	}
	served := Served{ContentType: p.contentType, Live: p.live}
	if p.runtime > 0 {
		served.Runtime = &Runtime{Length: p.runtime, TimeSeek: p.delivery != nil && p.delivery.sought != nil}
	}
	return served
}

// hand points the device at p.
func hand(ctx context.Context, dev Device, p Playback) (err error) {
	ctx, finish := telemetry.Start(ctx, telemetry.Play)
	defer func() { finish(err) }()
	_, source := p.Stream.(Source)
	slog.InfoContext(ctx, "starting playback", "host", p.URL.Host, "stream", p.Stream)
	if err := dev.Play(ctx, p); err != nil {
		return &playRefused{err: err, source: source}
	}
	return nil
}

// playRefused is the device's own refusal of the URL it was handed.
type playRefused struct {
	err    error
	source bool
}

func (e *playRefused) Error() string { return "starting playback: " + e.err.Error() }

func (e *playRefused) Unwrap() error { return e.err }
