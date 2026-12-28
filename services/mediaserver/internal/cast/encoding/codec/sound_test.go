package codec

import (
	"context"
	"testing"

	"github.com/stupside/castor/services/mediaserver/internal/encoder"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// speakerInput is a rotated phone video, whose picture no container carries as it is, for a device that plays only sound.
func speakerInput(t *testing.T, transport media.Transport, sound media.Codec) Inputs {
	t.Helper()
	return Inputs{
		Measured: true,
		Probe: media.ProbeInfo{
			VideoCodec: media.CodecH264, VideoBitDepth: 8, VideoHeight: 1080, VideoRotation: 90,
			AudioCodec: media.CodecAAC, AudioChannels: 2, AudioSampleRate: 48000,
		},
		Caps: media.Capabilities{
			Formats: []media.FormatSupport{
				{Transport: transport, Audio: media.AudioSupport{Codec: sound, MaxChannels: 2}},
			},
		},
		Into: testFormat(t, transport.ContentType()),
		Encoders: func(_ context.Context, c media.Codec, _ bool) (encoder.Encoder, bool) {
			t.Errorf("asked for a %s encoder for a device that plays no picture", c)
			return encoder.Encoder{}, false
		},
	}
}

func TestASpeakerIsServedTheSoundOfAVideoAlone(t *testing.T) {
	for _, tt := range []struct {
		transport media.Transport
		sound     media.Codec
		want      Action
	}{
		{media.TransportADTS, media.CodecAAC, CopyTrack},
		{media.TransportWAV, media.CodecPCM, EncodeTrack},
	} {
		for _, channels := range []int{2, 6} {
			in := speakerInput(t, tt.transport, tt.sound)
			in.Probe.AudioChannels = channels
			plan, err := Served(t.Context(), in)
			if err != nil {
				t.Fatalf("%s of %d channels: %v", tt.sound, channels, err)
			}
			if plan.Video.Action() != OmitTrack {
				t.Errorf("%s: the picture is %s, want it left out", tt.sound, plan.Video.Name())
			}
			want := tt.want
			if channels > 2 {
				want = EncodeTrack
			}
			if plan.Audio.Action() != want {
				t.Errorf("%s of %d channels is %s", tt.sound, channels, plan.Audio.Name())
			}
			if enc, ok := plan.Audio.Encode(); ok && (enc.Codec != tt.sound || enc.Channels != 2) {
				t.Errorf("the sound is made %+v, want %s in stereo", enc, tt.sound)
			}
		}
	}
}

func TestTheBufferKeepsThePictureOnlyForADeviceThatPlaysOne(t *testing.T) {
	in := speakerInput(t, media.TransportADTS, media.CodecAAC)
	in.Into = testFormat(t, media.MPEGTS)
	if plan, err := Floor(t.Context(), in); err != nil || plan.Video.Action() != OmitTrack ||
		plan.Audio.Action() != CopyTrack {
		t.Errorf(
			"a speaker's buffer holds video %s, audio %s, %v; want the sound alone, copied", plan.Video.Name(),
			plan.Audio.Name(), err,
		)
	}
	in.Probe.VideoRotation = 0
	in.Caps = media.Capabilities{}
	if plan, err := Floor(t.Context(), in); err != nil || plan.Video.Action() != CopyTrack {
		t.Errorf(
			"the buffer of a device not known yet holds video %s, %v; want the picture copied", plan.Video.Name(), err,
		)
	}
}

func TestSpeakerRequiresAudioInTheAdvertisedContainer(t *testing.T) {
	in := speakerInput(t, media.TransportWAV, media.CodecAAC)
	if _, err := Served(t.Context(), in); err == nil {
		t.Fatal("planned AAC for a PCM WAV output")
	}
	in.Into = testFormat(t, media.MPEGTS)
	in.Probe = media.ProbeInfo{VideoCodec: media.CodecH264}
	if _, err := Floor(t.Context(), in); err == nil {
		t.Fatal("planned an empty buffer for a video without sound")
	}
}
