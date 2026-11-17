package execute

import (
	"context"
	"errors"
	"io"
	"log/slog"

	"github.com/stupside/castor/internal/telemetry"
	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/encoder"
	"github.com/stupside/castor/services/mediaserver/internal/ffmpeg"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/probe"
	"github.com/stupside/castor/services/mediaserver/internal/subtitle"
)

// Encoders selects a working video encoder and can withdraw a failed one from later casts.
type Encoders interface {
	Best(ctx context.Context, codec media.Codec, software bool) (encoder.Encoder, bool)
	Retire(name string) bool
}

// Machinery is what every attempt of every cast runs on.
type Machinery struct {
	// Outputs are the delivery adapters installed by the media server.
	Outputs output.Factory

	// FFmpegPath is the binary every read and encode runs, and Binary what it understands.
	FFmpegPath string
	Binary     ffmpeg.Binary

	// Encoders is the host's encoder lookup, bound to that binary.
	Encoders Encoders

	// Probes measures what an attempt reads: its source program, or its local buffer.
	Probes probe.FFprobe

	// InputArgs is how ffmpeg opens an input, as its source format says.
	InputArgs encoding.InputArgs

	// CarryOn has software carry an MPEG-TS chain on in the same stream when its hardware encoder fails.
	CarryOn bool
}

// A host without encoders can still copy compatible tracks.
func (m *Machinery) bestEncoder(ctx context.Context, codec media.Codec, software bool) (encoder.Encoder, bool) {
	if m.Encoders == nil {
		return encoder.Encoder{}, false
	}
	return m.Encoders.Best(ctx, codec, software)
}

// Cast is what one cast's attempts run with, on the machinery every cast shares.
type Cast struct {
	Machinery

	Device playback.Device

	Publisher output.Publisher

	// Captions is nil for a cast that wants none of the source's own.
	Captions *Captions

	// Timelines uses this cast's source session across its recovery attempts.
	Timelines Timelines

	// Transcription selects an attempt's lazy recognizer after audio resolution.
	// Nil disables generated subtitles.
	Transcription func(ctx context.Context, audioLanguage string) Subtitles

	// MaxHeight is the tallest picture the cast may show.
	MaxHeight media.HeightCap

	// Resolver reads the other rungs of a source, which a cast moves between while it plays; nil keeps it on its first.
	Resolver recovery.SourceResolver

	// MaxBitrate is the most the cast may ask of the device's link, zero for none.
	MaxBitrate media.Bitrate
}

// Subtitles opens the transcription chosen for this attempt, independently of
// how its cues are rendered. Source and language selection happened upstream.
type Subtitles func(ctx context.Context) Transcript

// Transcript owns recognition and exposes committed timed cues to the selected renderer.
type Transcript interface {
	health.Lead
	SampleRate() int
	Run(ctx context.Context, pcm io.ReadCloser)
	Cues() *subtitle.Cues
	// Language is the tag the cues are in.
	Language() string
}

// burnRenderer draws committed cues into video for receivers without native delivery.
type burnRenderer interface {
	Create() (string, error)
	Writer(ctx context.Context) func(media.Progress)
}

// Timelines republishes a program's followed inputs for one read. The returned
// function joins serving and reports its final outcome, even if the reader succeeded.
type Timelines interface {
	Republish(ctx context.Context, program media.Program) (media.Program, func() error, error)
}

// Only a certified presentation can start playback. Partial results stay
// with the preparation job for diagnostics and cleanup.
type readyPresentation presentation

func certifyPresentation(p presentation) (*readyPresentation, error) {
	if p.target == nil || p.target.Host == "" {
		return nil, errors.New("presentation has no playable target")
	}
	if p.route == nil || !playback.Valid(p.stream()) {
		return nil, errors.New("presentation has no validated stream")
	}
	ready := readyPresentation(p)
	return &ready, nil
}

func (p *readyPresentation) play(ctx context.Context, device playback.Device) error {
	return hand(ctx, device, playback.Request{URL: p.target, Captions: p.captions, Stream: p.stream(), Begins: p.reached.began})
}

// hand points the device at p.
func hand(ctx context.Context, dev playback.Device, p playback.Request) (err error) {
	ctx, finish := telemetry.Start(ctx, telemetry.Play)
	defer func() { finish(err) }()
	_, source := p.Stream.(playback.Source)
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
