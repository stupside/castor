package dlna

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"testing"

	"buf.build/go/protovalidate"
	"github.com/huin/goupnp"
	"google.golang.org/protobuf/proto"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
)

func TestSamsungRendererOffersSRTWithoutAdvertisingIt(t *testing.T) {
	location := &url.URL{Scheme: "http", Host: "renderer.test", Path: "/description.xml"}
	for _, manufacturer := range []string{"Samsung Electronics", "sAmSuNg", "Other"} {
		root := &goupnp.RootDevice{Device: goupnp.Device{Manufacturer: manufacturer}}
		caps, _, err := negotiateCaps(t.Context(), root, location)
		if err != nil {
			t.Fatal(err)
		}
		want := []mediav1.CaptionFormat(nil)
		if manufacturer != "Other" {
			want = []mediav1.CaptionFormat{mediav1.CaptionFormat_CAPTION_FORMAT_SRT}
		}
		if got := caps.Formats[0].GetCaptions(); !slices.Equal(got, want) {
			t.Errorf("%s captions = %v, want %v", manufacturer, got, want)
		}
	}
}

func TestRendererWithoutConnectionManagerKeepsConservativePlayback(t *testing.T) {
	location, err := url.Parse("http://renderer.test/description.xml")
	if err != nil {
		t.Fatal(err)
	}
	caps, sinks, err := negotiateCaps(context.Background(), &goupnp.RootDevice{}, location)
	if err != nil {
		t.Fatal(err)
	}
	if err := protovalidate.Validate(caps); err != nil {
		t.Fatalf("fallback is not a valid capability envelope: %v", err)
	}
	if len(caps.Formats) != 1 ||
		caps.Formats[0].GetProgressive().GetContainer() != mediav1.ProgressiveSupport_CONTAINER_MPEGTS ||
		caps.Formats[0].GetAv().GetVideo().GetH264() == nil ||
		caps.Formats[0].GetAv().GetAudio().GetCodec() != mediav1.AudioCodec_AUDIO_CODEC_AAC ||
		caps.Formats[0].GetAv().GetAudio().GetMaxChannels() != 2 {
		t.Fatalf("unsafe DLNA fallback: %v", caps)
	}
	entry := sinks[mediav1.Container_CONTAINER_MPEGTS]
	if entry.mime != "video/mp2t" || entry.features != "*" {
		t.Fatalf("fallback advertised receiver-specific features: entry=%+v", entry)
	}
}

func TestFailedConnectionManagerQueryKeepsConservativePlayback(t *testing.T) {
	location, err := url.Parse("http://renderer.test/description.xml")
	if err != nil {
		t.Fatal(err)
	}
	root := &goupnp.RootDevice{Device: goupnp.Device{Services: []goupnp.Service{{
		ServiceType: "urn:schemas-upnp-org:service:ConnectionManager:1",
		// The unsupported URL scheme makes the SOAP request fail without a network socket.
		ControlURL: goupnp.URLField{
			URL: url.URL{Scheme: "unsupported", Host: "renderer.test", Path: "/control"},
			Ok:  true,
		},
	}}}}
	caps, sinks, err := negotiateCaps(context.Background(), root, location)
	if err != nil {
		t.Fatal(err)
	}
	if err := protovalidate.Validate(caps); err != nil {
		t.Fatalf("query failure produced invalid capabilities: %v", err)
	}
	if len(caps.Formats) != 1 ||
		caps.Formats[0].GetProgressive().GetContainer() != mediav1.ProgressiveSupport_CONTAINER_MPEGTS ||
		sinks[mediav1.Container_CONTAINER_MPEGTS].features != "*" {
		t.Fatalf("query failure lost the MPEG-TS fallback: caps=%v sinks=%v", caps, sinks)
	}
}

func TestCancelledCapabilityNegotiationDoesNotUseFallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	caps, sinks, err := negotiateCaps(ctx, &goupnp.RootDevice{}, &url.URL{Scheme: "http", Host: "renderer.test"})
	if !errors.Is(err, context.Canceled) || caps != nil || sinks != nil {
		t.Fatalf("cancelled negotiation = caps %v, sinks %v, err %v", caps, sinks, err)
	}
}

func TestParseSinkProtocolInfo(t *testing.T) {
	avcSink := "http-get:*:audio/mpeg:*," +
		"http-get:*:video/mp2t:DLNA.ORG_PN=AVC_TS_HD_50_AC3_ISO," +
		"http-get:*:video/mp4:DLNA.ORG_PN=AVC_MP4_MP_HD_AAC"

	caps, _ := parseSinkProtocolInfo(avcSink)
	withHEVC, _ := parseSinkProtocolInfo(avcSink + ",http-get:*:video/mp2t:DLNA.ORG_PN=HEVC_TS_MAIN_HD_AAC")
	if !slices.ContainsFunc(withHEVC.Formats, func(f *mediav1.FormatSupport) bool {
		return f.GetAv().GetVideo().GetHevc() != nil
	}) {
		t.Fatal("HEVC tuple missing")
	}
	if len(caps.Formats) != 2 || caps.Formats[0].GetAv().GetAudio().GetCodec() != mediav1.AudioCodec_AUDIO_CODEC_AC3 ||
		caps.Formats[1].GetProgressive().GetContainer() != mediav1.ProgressiveSupport_CONTAINER_MP4 ||
		caps.Formats[1].GetAv().GetAudio().GetCodec() != mediav1.AudioCodec_AUDIO_CODEC_AAC {
		t.Fatalf("tuples=%v", caps.Formats)
	}
	// A sink without a usable video tuple leaves negotiation to the fallback.
	if got, _ := parseSinkProtocolInfo("garbage,http-get:*:audio/mpeg:*"); len(got.Formats) != 0 {
		t.Errorf("unusable sink should yield no video, got %v", got.Formats)
	}
}

// lgC2Sink is an LG OLED42C24LA's video sink; only its CIF baseline MP4 row names codecs.
const lgC2Sink = "http-get:*:video/mp4:DLNA.ORG_PN=AVC_MP4_BL_CIF15_AAC_520,http-get:*:video/vnd.dlna.mpeg-tts:DLNA.ORG_PN=MPEG_TS_HD_KO," +
	"http-get:*:video/vnd.dlna.mpeg-tts:DLNA.ORG_PN=AVC_TS_NA_T,http-get:*:video/x-ms-wmv:*,http-get:*:video/mpeg:*," +
	"http-get:*:video/mp4:*,http-get:*:video/x-matroska:*,http-get:*:video/mp2t:*,http-get:*:video/x-msvideo:*"

func TestAContainerNamedWithoutAProfilePlaysTheFamilyDefault(t *testing.T) {
	caps, sinks := parseSinkProtocolInfo(lgC2Sink)
	fallback, _ := fallbackCaps()
	if !slices.ContainsFunc(caps.Formats, func(f *mediav1.FormatSupport) bool {
		return proto.Equal(f, fallback.Formats[0])
	}) {
		t.Fatalf("formats %v, want the MPEG-TS family default %v among them", caps.Formats, fallback.Formats[0])
	}
	if !slices.ContainsFunc(caps.Formats, func(f *mediav1.FormatSupport) bool {
		return f.GetProgressive().GetContainer() == mediav1.ProgressiveSupport_CONTAINER_MP4 &&
			slices.Contains(f.GetAv().GetVideo().GetH264().GetProfiles(), mediav1.H264Support_PROFILE_HIGH)
	}) {
		t.Errorf(
			"formats %v: a profile-less MP4 row must admit High H.264, not only the CIF baseline profile", caps.Formats,
		)
	}
	// The stream must not claim the CIF profile.
	if got := sinks[mediav1.Container_CONTAINER_MP4]; got.features != "*" {
		t.Errorf("MP4 sink entry = %+v, want no DLNA profile", got)
	}
	if got := sinks[mediav1.Container_CONTAINER_MPEGTS]; got != (sinkEntry{mime: "video/mp2t", features: "*"}) {
		t.Errorf("MPEG-TS sink entry = %+v, want the renderer's own profile-less row", got)
	}
}

func TestAnSCTEProfileAdmitsEverySoundItsStandardDoes(t *testing.T) {
	caps, _ := parseSinkProtocolInfo(lgC2Sink)
	var sounds []mediav1.AudioCodec
	for _, f := range caps.Formats {
		if f.GetProgressive().GetContainer() == mediav1.ProgressiveSupport_CONTAINER_MPEGTS &&
			f.GetAv().GetVideo().GetH264() != nil {
			sounds = append(sounds, f.GetAv().GetAudio().GetCodec())
		}
	}
	for _, want := range []mediav1.AudioCodec{
		mediav1.AudioCodec_AUDIO_CODEC_AC3,
		mediav1.AudioCodec_AUDIO_CODEC_EAC3,
		mediav1.AudioCodec_AUDIO_CODEC_AAC,
	} {
		if !slices.Contains(sounds, want) {
			t.Errorf("H.264 in MPEG-TS plays %v, want %v too: the C2 names AVC_TS_NA_T", sounds, want)
		}
	}
}

func TestAProfileAdmittingSeveralSoundsKeepsItsOwnEntry(t *testing.T) {
	_, sinks := parseSinkProtocolInfo("http-get:*:video/mp2t:DLNA.ORG_PN=AVC_TS_NA_ISO")
	if got, want := sinks[mediav1.Container_CONTAINER_MPEGTS], (sinkEntry{
		mime:     "video/mp2t",
		features: "DLNA.ORG_PN=AVC_TS_NA_ISO",
	}); got != want {
		t.Errorf(
			"MPEG-TS entry = %+v, want the row's own %+v: its sounds are not alternatives of each other", got, want,
		)
	}
}

func TestATimestampedRowNeverAnnouncesCastorsStream(t *testing.T) {
	for name, sink := range map[string]string{
		"SCTE":         "http-get:*:video/vnd.dlna.mpeg-tts:DLNA.ORG_PN=MPEG_TS_HD_KO,http-get:*:video/vnd.dlna.mpeg-tts:DLNA.ORG_PN=AVC_TS_NA_T",
		"single sound": "http-get:*:video/vnd.dlna.mpeg-tts:DLNA.ORG_PN=AVC_TS_HD_60_AC3_T",
		"zero stamped": "http-get:*:video/vnd.dlna.mpeg-tts:DLNA.ORG_PN=AVC_TS_HD_50_AC3",
	} {
		caps, sinks := parseSinkProtocolInfo(sink)
		if got, want := sinks[mediav1.Container_CONTAINER_MPEGTS], (sinkEntry{
			mime:     "video/mp2t",
			features: "*",
		}); len(caps.Formats) == 0 || got != want {
			t.Errorf(
				"%s: MPEG-TS entry %+v over %d formats, want %+v: castor writes 188-byte packets", name, got,
				len(caps.Formats), want,
			)
		}
	}
}

func TestATimestampedRowLeavesAnISORowItsOwnEntry(t *testing.T) {
	const stamped, iso = "http-get:*:video/vnd.dlna.mpeg-tts:DLNA.ORG_PN=AVC_TS_HD_50_AC3_T", "http-get:*:video/mp2t:DLNA.ORG_PN=AVC_TS_HD_50_AC3_ISO"
	for name, sink := range map[string]string{"stamped first": stamped + "," + iso, "ISO first": iso + "," + stamped} {
		_, sinks := parseSinkProtocolInfo(sink)
		if got, want := sinks[mediav1.Container_CONTAINER_MPEGTS], (sinkEntry{
			mime:     "video/mp2t",
			features: "DLNA.ORG_PN=AVC_TS_HD_50_AC3_ISO",
		}); got != want {
			t.Errorf("%s: MPEG-TS entry %+v, want the ISO row's %+v", name, got, want)
		}
	}
}

func TestOnlyCastorsOwnContainerWithoutAProfileImpliesTheDefault(t *testing.T) {
	for name, sink := range map[string]string{
		"a profile naming another codec":   "http-get:*:video/vnd.dlna.mpeg-tts:DLNA.ORG_PN=MPEG_TS_HD_KO",
		"192-byte timestamped MPEG-TS":     "http-get:*:video/vnd.dlna.mpeg-tts:*",
		"a container castor does not make": "http-get:*:video/x-matroska:*",
	} {
		if got, _ := parseSinkProtocolInfo(sink); len(got.Formats) != 0 {
			t.Errorf("%s yielded %v, want nothing castor makes", name, got.Formats)
		}
	}
}

func TestRepeatedSinkProfilesDoNotDuplicateCapabilities(t *testing.T) {
	const entry = "http-get:*:video/mp2t:DLNA.ORG_PN=AVC_TS_HD_50_AC3_ISO"
	caps, sinks := parseSinkProtocolInfo(entry + "," + entry + "," + entry)
	if len(caps.Formats) != 1 {
		t.Fatalf("repeated sink entry produced %d formats", len(caps.Formats))
	}
	if sinks[mediav1.Container_CONTAINER_MPEGTS].features != "DLNA.ORG_PN=AVC_TS_HD_50_AC3_ISO" {
		t.Fatalf("duplicate entry changed sink metadata: %+v", sinks)
	}
}

func TestAContainerIsSpokenForByTheEntryNamingACodec(t *testing.T) {
	caps, sinks := parseSinkProtocolInfo("http-get:*:video/mpeg:*,http-get:*:video/mp2t:DLNA.ORG_PN=MPEG_TS_SD_EU,http-get:*:video/mp2t:DLNA.ORG_PN=AVC_TS_HD_50_AC3_ISO")
	if got := sinks[mediav1.Container_CONTAINER_MPEGTS].features; got != "DLNA.ORG_PN=AVC_TS_HD_50_AC3_ISO" {
		t.Errorf("MPEG-TS entry = %q, want the one naming a codec", got)
	}
	if len(caps.Formats) != 1 ||
		caps.Formats[0].GetProgressive().GetContainer() != mediav1.ProgressiveSupport_CONTAINER_MPEGTS {
		t.Fatalf("expected MPEG-TS envelope: %v", caps)
	}

}

func TestSeparateAudioDoesNotWidenAVProfile(t *testing.T) {
	caps, _ := parseSinkProtocolInfo("http-get:*:video/mp2t:DLNA.ORG_PN=AVC_TS_HD_AC3_ISO,http-get:*:audio/mp4:DLNA.ORG_PN=AAC_ISO")
	if len(caps.Formats) != 1 || caps.Formats[0].GetAv().GetAudio().GetCodec() != mediav1.AudioCodec_AUDIO_CODEC_AC3 {
		t.Fatalf("widened capability: %v", caps)
	}
	if len(caps.Formats[0].Captions) > 0 {
		t.Fatal("unadvertised receiver features assumed")
	}
}

func TestMultipleProfilesDoNotAdvertiseWrongMetadata(t *testing.T) {
	caps, sinks := parseSinkProtocolInfo("http-get:*:video/mp2t:DLNA.ORG_PN=AVC_TS_HD_AC3_ISO,http-get:*:video/mp2t:DLNA.ORG_PN=AVC_TS_HD_AAC_ISO")
	if len(caps.Formats) != 2 || sinks[mediav1.Container_CONTAINER_MPEGTS].features != "*" {
		t.Fatalf("caps=%v sinks=%v", caps, sinks)
	}
}

func TestStaticWebVTTDoesNotImplyProgressiveSubtitles(t *testing.T) {
	caps, _ := parseSinkProtocolInfo("http-get:*:application/x-mpegURL:*,http-get:*:text/vtt:*,http-get:*:video/mp4:DLNA.ORG_PN=AVC_MP4_MP_HD_AAC")
	if slices.ContainsFunc(caps.Formats, func(f *mediav1.FormatSupport) bool { return f.GetHls() != nil }) {
		t.Fatal("DLNA protocolInfo does not establish HLS subtitle rendition support")
	}
}

func TestSamsungAddsSRTWithoutReplacingAdvertisedCaptions(t *testing.T) {
	caps, _ := fallbackCaps()
	format := caps.Formats[0]
	format.Captions = []mediav1.CaptionFormat{mediav1.CaptionFormat_CAPTION_FORMAT_VTT}
	addSamsungCaptions(caps)
	addSamsungCaptions(caps)
	if !slices.Equal(format.Captions, []mediav1.CaptionFormat{
		mediav1.CaptionFormat_CAPTION_FORMAT_VTT,
		mediav1.CaptionFormat_CAPTION_FORMAT_SRT,
	}) {
		t.Fatalf("advertised captions changed or duplicated: %v", format.Captions)
	}
}
