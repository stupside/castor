package execute

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/stupside/castor/internal/telemetry"
	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/codec"
	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/container"
	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/fetch"
	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/inspection"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/subtitle"
)

// encodePlan keeps the producer instructions bound to the selected publisher.
type encodePlan struct {
	encoding.EncodeOptions
	delivery output.Selection
	sidecars []media.Caption
}

// encode decides codecs within the envelope accepted by the output adapter.
func (s *preparation) encode(f feed, burn *subtitle.CueFile) (encodePlan, error) {
	_, native := s.nativeOutput(f)
	var captions *output.Captions
	if native && burn == nil {
		captions = f.buffered.captions()
	}
	selections := s.Outputs.Selections(s.playbackCapabilities(), captions, f.live())
	if len(selections) == 0 {
		return encodePlan{}, fmt.Errorf("no delivery adapter accepts the requested playback envelopes")
	}

	var burnIn string
	if burn != nil {
		var err error
		if burnIn, err = burn.Create(); err != nil {
			return encodePlan{}, err
		}
	}

	var planningErr error
	for _, selected := range selections {
		into := selected.Plan.Format()
		pace := selected.Plan.Pace(burnIn != "")
		facts, input, err := s.input(f, pace)
		if err != nil {
			return encodePlan{}, err
		}
		decided, err := s.decide(selected.Capabilities, into, facts, burnIn, f.spliced(), s.MaxBitrate, "")
		if err != nil {
			planningErr = errors.Join(planningErr, fmt.Errorf("%s: %w", into.ContentType, err))
			continue
		}
		return encodePlan{
			delivery: selected,
			Input:    input,
			Format:   into,
			Probe:    facts.Probe,
			Video:    decided.Video,
			Audio:    decided.Audio,
		}, nil
	}
	return encodePlan{}, fmt.Errorf("no usable playback envelope: %w", planningErr)
}

// input is what the encoder reads from f, measured where it reads it: the spool as it grows, or the source itself.
func (s *preparation) input(f feed, ceiling fetch.Pace) (inspection.Facts, encoding.EncodeInput, error) {
	if f.buffered != nil {
		return s.bufferedFacts(f.buffered.reader.first), encoding.FromPipe(ceiling), nil
	}
	policies := s.attempt.Fetch.Encoding(f.program, ceiling)
	source, err := encoding.NewProgramSource(f.program, policies, s.Binary, s.InputArgs)
	if err != nil {
		return inspection.Facts{}, encoding.EncodeInput{}, err
	}
	measured := inspection.Measure(
		s.ctx, "the source this remux reads", s.Probes.Source(f.program, source.ProbeInputs()),
	)
	if source, err = encoding.NewProgramSource(
		inspection.Align(f.program, measured.Probe.InputStarts), policies, s.Binary, s.InputArgs,
	); err != nil {
		return inspection.Facts{}, encoding.EncodeInput{}, err
	}
	return measured, encoding.FromSource(source), nil
}

func (s *preparation) bufferedFacts(src *pull) inspection.Facts {
	return inspection.Measure(s.ctx, "the local buffer this encode reads", s.Probes.File(src.spool.ProbePath()))
}

func (s *preparation) decide(
	caps media.Capabilities,
	into container.Format,
	facts inspection.Facts,
	burnIn string,
	spliced bool,
	ceiling media.Bitrate,
	keepAudio media.Codec,
) (codec.Plan, error) {
	decided, err := codec.Served(s.ctx, codec.Inputs{
		Caps: caps, Probe: facts.Probe, Measured: facts.Complete, Into: into, MaxHeight: s.MaxHeight,
		// A playlist's own bit_rate is not the media's, so the rate its rung declares stands in.
		MaxBitrate: ceiling, Rate: cmp.Or(media.Bitrate(facts.Probe.BitRate), s.attempt.Rendition.Bitrate),
		Spliced: spliced, KeepAudio: keepAudio,
		// Attempt's evidence: axis a reader already died copying not handed to second process to copy again.
		Decode:   s.attempt.Decode,
		BurnIn:   burnIn,
		Encoders: s.bestEncoder,
		Software: s.attempt.Software,
	})
	if err != nil {
		return codec.Plan{}, fmt.Errorf("planning media: %w", err)
	}

	slog.InfoContext(s.ctx, "encode decision",
		"video_codec", decided.Video.Name(),
		"audio_codec", decided.Audio.Name(),
		"source_video_codec", string(facts.Probe.VideoCodec),
		"source_audio_codec", string(facts.Probe.AudioCodec),
		"source_video", fmt.Sprintf(
			"%s/%d/%d-bit", facts.Probe.VideoProfile, facts.Probe.VideoLevel, facts.Probe.VideoBitDepth,
		),
	)
	logRefusals(s.ctx, decided)
	observePlan(s.ctx, decided)
	if decided.DeviceRefusedVideo() {
		slog.InfoContext(s.ctx, "device video envelope", "accepts", deviceVideo(caps))
	}
	return decided, nil
}

// logRefusals states once why each axis a plan encodes is not copied.
func logRefusals(ctx context.Context, decided codec.Plan) {
	if len(decided.Refusals) > 0 {
		slog.InfoContext(ctx, "not copied", "reasons", decided.Refusals)
	}
}

// observePlan counts how each axis is carried and why a copy was refused.
func observePlan(ctx context.Context, decided codec.Plan) {
	encoded, copied := decided.Encoded(), decided.Copied()
	carry := func(axis telemetry.Axis, encode, copy bool) {
		switch {
		case encode:
			telemetry.MediaPlanned(ctx, axis, telemetry.Encode)
		case copy:
			telemetry.MediaPlanned(ctx, axis, telemetry.Copy)
		}
	}
	carry(telemetry.Video, encoded.Video, copied.Video)
	carry(telemetry.Audio, encoded.Audio, copied.Audio)
	for _, r := range decided.Refusals {
		telemetry.MediaRefused(ctx, string(r))
	}
}

// deviceVideo lists each video envelope the device accepts as codec/profiles/max level.
func deviceVideo(caps media.Capabilities) []string {
	var out []string
	for _, f := range caps.Formats {
		v := f.Video
		out = append(out, fmt.Sprintf("%s/%v/%d", v.Codec, v.Profiles, v.MaxLevel))
	}
	return slices.Compact(out)
}
