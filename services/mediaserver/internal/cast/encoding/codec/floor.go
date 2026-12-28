package codec

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// Floor plans read-once encoding: which halves produce vs. pass through.
func Floor(ctx context.Context, in Inputs) (Plan, error) {
	if !in.Caps.PlaysPicture() && in.Measured && !in.Probe.HasAudio() {
		return Plan{}, errors.New("the source has no sound for a device that plays nothing else")
	}
	video, videoRefusals, err := floorVideoTrack(ctx, in)
	if err != nil {
		return Plan{}, fmt.Errorf("planning the buffer's video: %w", err)
	}
	audio, audioRefusals := floorAudioTrack(in)
	return Plan{Video: video, Audio: audio, Refusals: append(videoRefusals, audioRefusals...)}, nil
}

// Video half: stream copy or floor codec under VBV cap, scaled to ceiling.
func floorVideoTrack(ctx context.Context, in Inputs) (Track[VideoEncode], []Reason, error) {
	if !hasPicture(in) || !in.Caps.PlaysPicture() {
		return OmitVideo(), nil, nil
	}
	refused := refuse(videoCarriageRefusals, in)
	if len(refused) == 0 {
		return CopyVideo(), nil, nil
	}
	enc, ok := in.Encoders(ctx, floorVideo.codec, in.Software)
	if !ok {
		return Track[VideoEncode]{}, refused, fmt.Errorf("no working encoder for recovery codec %q", floorVideo.codec)
	}

	produced := VideoEncode{
		Encoder: enc,
		Maxrate: floorVideo.maxrate,
		Bufsize: floorVideo.bufsize,
		// Caps pixel rate where VBV cap cannot; prevents false slowness reports.
		MaxHeight:           in.MaxHeight,
		FrameRate:           cmp.Or(in.Probe.VideoFrameRate, playbackFrameRate),
		KeyframeIntervalSec: keyframeSeconds,
	}
	// Hardware uses bitrate, software uses quality; not interchangeable.
	if enc.Hardware {
		produced.Bitrate = floorVideo.bitrate
	} else {
		produced.Quality = floorVideoQuality
	}
	return Encode(produced), refused, nil
}

// Audio half: stream copy, else surround in a codec the device plays it in and anything else in stereo AAC; cannot fail.
func floorAudioTrack(in Inputs) (Track[AudioEncode], []Reason) {
	if in.Measured && !in.Probe.HasAudio() {
		return OmitAudio(), nil
	}
	refused := refuse(audioCarriageRefusals, in)
	if len(refused) == 0 {
		return CopyAudio(), nil
	}
	target, channels := floorAudio, floorAudio.maxChannels
	if in.Probe.AudioChannels > floorAudio.maxChannels {
		for _, t := range surroundTargets {
			if n := playedChannels(in.Caps, t, in.Probe.AudioChannels); n > floorAudio.maxChannels {
				target, channels = t, n
				break
			}
		}
	}
	return Encode(AudioEncode{
		Codec:      target.codec,
		Bitrate:    target.bitrate,
		SampleRate: media.PlaybackSampleRate,
		Channels:   channels,
		Resync:     in.Spliced,
	}), refused
}
