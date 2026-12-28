package wire

import (
	"testing"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

func TestASpeakersSoundOnlyFormatsCrossTheWire(t *testing.T) {
	for _, tt := range []struct {
		container mediav1.ProgressiveSupport_Container
		codec     mediav1.AudioCodec
		transport media.Transport
		sound     media.Codec
		named     mediav1.Container
	}{
		{
			mediav1.ProgressiveSupport_CONTAINER_ADTS,
			mediav1.AudioCodec_AUDIO_CODEC_AAC,
			media.TransportADTS,
			media.CodecAAC,
			mediav1.Container_CONTAINER_ADTS,
		},
		{
			mediav1.ProgressiveSupport_CONTAINER_WAV,
			mediav1.AudioCodec_AUDIO_CODEC_PCM_S16LE,
			media.TransportWAV,
			media.CodecPCM,
			mediav1.Container_CONTAINER_WAV,
		},
	} {
		caps := FromCapabilities(&mediav1.Capabilities{Formats: []*mediav1.FormatSupport{{
			Transport: &mediav1.FormatSupport_Progressive{
				Progressive: &mediav1.ProgressiveSupport{Container: tt.container},
			},
			Tracks: &mediav1.FormatSupport_Audio{Audio: &mediav1.AudioSupport{Codec: tt.codec, MaxChannels: 2}},
		}}})
		if len(caps.Formats) != 1 {
			t.Fatalf("%v reached the server as %+v, want one format", tt.container, caps.Formats)
		}
		f := caps.Formats[0]
		if f.Transport != tt.transport || f.Audio.Codec != tt.sound || f.Video.Codec != "" {
			t.Errorf("%v reached the server as %+v, want %v carrying %s alone", tt.container, f, tt.transport, tt.sound)
		}
		if got := Container[mediav1.Container](f.Transport.ContentType()); got != tt.named {
			t.Errorf("%s is named %v on the wire, want %v", f.Transport.ContentType(), got, tt.named)
		}
	}
}
