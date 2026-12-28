package codec

import (
	"context"
	"testing"

	"github.com/stupside/castor/services/mediaserver/internal/encoder"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

func TestMeasuredAbsentTrackDoesNotRequestAnEncoderAtASplice(t *testing.T) {
	for _, tt := range []struct {
		name  string
		probe media.ProbeInfo
	}{
		{name: "audio only", probe: media.ProbeInfo{AudioCodec: media.CodecAAC}},
		{name: "video only", probe: media.ProbeInfo{VideoCodec: media.CodecH264}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			encoderCalls := 0
			in := Inputs{
				Probe: tt.probe, Measured: true, Spliced: true,
				Encoders: func(context.Context, media.Codec, bool) (encoder.Encoder, bool) {
					encoderCalls++
					return encoder.Encoder{}, false
				},
			}
			if tt.probe.VideoCodec == "" {
				video, reasons, err := floorVideoTrack(t.Context(), in)
				if err != nil || video.Action() != OmitTrack || len(reasons) != 0 || encoderCalls != 0 {
					t.Fatalf(
						"absent video: track=%s reasons=%v encoder calls=%d err=%v", video.Name(), reasons,
						encoderCalls, err,
					)
				}
			} else {
				audio, reasons := floorAudioTrack(in)
				if audio.Action() != OmitTrack || len(reasons) != 0 {
					t.Fatalf("absent audio: track=%s reasons=%v", audio.Name(), reasons)
				}
			}
		})
	}
}

func TestAnOmittedTrackIsNotReportedAsACopy(t *testing.T) {
	plan := Plan{Video: OmitVideo(), Audio: CopyAudio()}
	if got := plan.Copied(); got.Video || !got.Audio {
		t.Fatalf("copy evidence blames an omitted track: %+v", got)
	}
}

func TestUnidentifiedExistingTracksAreEncodedInsteadOfOmitted(t *testing.T) {
	in := Inputs{
		Probe: media.ProbeInfo{VideoPresent: true, AudioPresent: true}, Measured: true,
		Into: testFormat(t, media.MPEGTS), Encoders: hostEncoders,
		Caps: media.Capabilities{Formats: []media.FormatSupport{{Transport: media.TransportMPEGTS,
			Video: media.VideoSupport{Codec: media.CodecH264}, Audio: media.AudioSupport{Codec: media.CodecAAC}}}},
	}
	for _, planner := range []func(context.Context, Inputs) (Plan, error){Floor, Served} {
		plan, err := planner(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		if plan.Video.Action() != EncodeTrack || plan.Audio.Action() != EncodeTrack {
			t.Fatalf(
				"existing unidentified track was dropped or copied: video=%s audio=%s", plan.Video.Name(),
				plan.Audio.Name(),
			)
		}
	}
}

func TestABufferedPictureHasTheKeyframesOfAServedOne(t *testing.T) {
	for _, tt := range []struct{ probed, want float64 }{{25, 25}, {0, playbackFrameRate}} {
		plan, err := Floor(t.Context(), Inputs{
			Probe: media.ProbeInfo{VideoCodec: media.CodecVP9, VideoFrameRate: tt.probed}, Measured: true,
			Into: testFormat(t, media.MPEGTS), Encoders: hostEncoders,
		})
		if err != nil {
			t.Fatal(err)
		}
		if enc, ok := plan.Video.Encode(); !ok || enc.KeyframeIntervalSec != keyframeSeconds ||
			enc.FrameRate != tt.want {
			t.Errorf(
				"a source probed at %g fps is buffered as %+v, want a keyframe every %d s of %g fps", tt.probed, enc,
				keyframeSeconds, tt.want,
			)
		}
	}
}

func TestABufferedSurroundSoundIsEncodedAsTheDevicePlaysIt(t *testing.T) {
	stereo := media.AudioSupport{Codec: media.CodecAAC, MaxChannels: 2}
	for _, tt := range []struct {
		name  string
		plays []media.AudioSupport
		want  string
	}{
		{"stereo alone", []media.AudioSupport{stereo}, "omit + aac/2@256k"},
		{"AC-3 but not E-AC-3", []media.AudioSupport{stereo, {Codec: media.CodecAC3}}, "omit + ac3/6@448k"},
		{
			"both surround codecs",
			[]media.AudioSupport{stereo, {Codec: media.CodecAC3}, {Codec: media.CodecEAC3}},
			"omit + eac3/6@384k",
		},
		{
			"a surround codec in stereo",
			[]media.AudioSupport{{Codec: media.CodecEAC3, MaxChannels: 2}, stereo},
			"omit + aac/2@256k",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var formats []media.FormatSupport
			for _, audio := range tt.plays {
				formats = append(formats, media.FormatSupport{Transport: media.TransportMPEGTS, Audio: audio})
			}
			plan, err := Floor(t.Context(), Inputs{
				Caps: media.Capabilities{Formats: formats}, Probe: media.ProbeInfo{
					AudioCodec:    media.CodecAAC,
					AudioChannels: 6,
				}, Measured: true,
				Spliced: true, Into: testFormat(t, media.MPEGTS), Encoders: hostEncoders,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := cast(plan); got != tt.want {
				t.Errorf("buffered as %s, want %s", got, tt.want)
			}
		})
	}
}
