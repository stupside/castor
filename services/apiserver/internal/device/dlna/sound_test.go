package dlna

import (
	"net/url"
	"slices"
	"strings"
	"testing"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
	"github.com/stupside/castor/services/apiserver/internal/device"
	"github.com/stupside/castor/services/apiserver/internal/device/devicetest"
)

// gigasetSink has the kinds of row a Gigaset L800HX lists, all of them sound.
const gigasetSink = "http-get:*:audio/mpeg:*,http-get:*:audio/wav:*,http-get:*:audio/x-aac:DLNA.ORG_PN=AAC_ADTS,http-get:*:audio/x-flac:*"

func TestADeviceThatNamesNoPictureIsGivenSoundAlone(t *testing.T) {
	caps, _ := parseSinkProtocolInfo(gigasetSink)
	var got []string
	for _, f := range caps.GetFormats() {
		got = append(got, f.GetProgressive().GetContainer().String()+"/"+f.GetAudio().GetCodec().String())
	}
	if want := []string{
		"CONTAINER_ADTS/AUDIO_CODEC_AAC", "CONTAINER_WAV/AUDIO_CODEC_PCM_S16LE",
	}; !slices.Equal(got, want) {
		t.Fatalf("formats = %v, want %v", got, want)
	}
	streamed(caps)
	for i, want := range []string{"audio/x-aac", "audio/wav"} {
		if served := caps.GetFormats()[i].GetProgressive().GetServedHeaders()["Content-Type"]; served != want {
			t.Errorf("%s is served as %q, want %q, the type the speaker named", got[i], served, want)
		}
	}
}

func TestASpeakerNamingSeveralProfilesIsToldOfNone(t *testing.T) {
	for sink, want := range map[string]string{
		"http-get:*:audio/vnd.dlna.adts:DLNA.ORG_PN=HEAAC_L2_ADTS,http-get:*:audio/vnd.dlna.adts:DLNA.ORG_PN=AAC_ADTS": "*",
		"http-get:*:audio/vnd.dlna.adts:DLNA.ORG_PN=AAC_ADTS,http-get:*:audio/x-aac:*":                                 "DLNA.ORG_PN=AAC_ADTS",
	} {
		_, sinks := parseSinkProtocolInfo(sink)
		if got := sinks[mediav1.Container_CONTAINER_ADTS]; got.features != want || got.mime != "audio/vnd.dlna.adts" {
			t.Errorf("%s is announced as %+v, want the first type with features %q", sink, got, want)
		}
	}
}

func TestADeviceThatNamesAPictureIsNoSpeaker(t *testing.T) {
	for sink, formats := range map[string]int{
		"http-get:*:audio/aac:*,http-get:*:video/mp2t:*": 1,
		// Castor makes no MPEG-2, so this television takes the conservative path.
		"http-get:*:audio/aac:*,http-get:*:video/mpeg:DLNA.ORG_PN=MPEG_PS_PAL": 0,
	} {
		caps, _ := parseSinkProtocolInfo(sink)
		if len(caps.GetFormats()) != formats ||
			slices.ContainsFunc(caps.GetFormats(), func(f *mediav1.FormatSupport) bool { return f.GetAudio() != nil }) {
			t.Errorf("%s: formats %v, want %d, none of sound alone", sink, caps.GetFormats(), formats)
		}
		streamed(caps)
		for _, f := range caps.GetFormats() {
			if served, set := f.GetProgressive().GetServedHeaders()["Content-Type"]; set {
				t.Errorf("%s: a stream with a picture is served as %q", sink, served)
			}
		}
	}
}

func TestASpeakerIsHandedAnAudioItem(t *testing.T) {
	_, sinks := parseSinkProtocolInfo(gigasetSink)
	play := device.Playback{
		URL:  &url.URL{Scheme: "http", Host: "192.0.2.1:8080", Path: "/stream"},
		Play: devicetest.Source(mediav1.Container_CONTAINER_ADTS),
	}
	metadata, err := buildDIDLMetadata(sinks[mediav1.Container_CONTAINER_ADTS], play, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(metadata, "object.item.audioItem.musicTrack") ||
		!strings.Contains(metadata, "http-get:*:audio/x-aac:") {
		t.Errorf("a speaker is handed %s, want an audio item of the type it named", metadata)
	}
}
