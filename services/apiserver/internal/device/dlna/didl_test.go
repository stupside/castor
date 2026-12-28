package dlna

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"buf.build/go/protovalidate"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
	castorv1 "github.com/stupside/castor/gen/castor/v1"
	"github.com/stupside/castor/services/apiserver/internal/device"
	"github.com/stupside/castor/services/apiserver/internal/device/devicetest"
)

// flags are what castor states of a stream it serves: streaming and background transfer under DLNA 1.5.
const flags = ";DLNA.ORG_FLAGS=01700000000000000000000000000000"

func TestADeviceIsAnnouncedTheProfileItNamedAndHowCastorServesTheStream(t *testing.T) {
	const sink = "http-get:*:video/mpeg:DLNA.ORG_PN=MPEG_PS_PAL," +
		"http-get:*:video/vnd.dlna.mpeg-tts:DLNA.ORG_PN=AVC_TS_HD_50_AC3_ISO;DLNA.ORG_OP=01;DLNA.ORG_CI=0," +
		"http-get:*:video/mp4:*"
	_, sinks := parseSinkProtocolInfo(sink)
	stream := &url.URL{Scheme: "http", Host: "192.0.2.1:8080", Path: "/stream"}
	servedTS := mediav1.DeviceCommand_Play_Progressive_CONTAINER_MPEGTS
	servedMP4 := mediav1.DeviceCommand_Play_Progressive_CONTAINER_MP4
	timed, from := mediav1.DeviceCommand_Play_Runtime_SEEK_TIME, mediav1.DeviceCommand_Play_Runtime_SEEK_START
	for _, tt := range []struct {
		container mediav1.Container
		play      *mediav1.DeviceCommand_Play
		want      string
	}{
		// A stream castor does not serve is announced as the device's own sink entry describes it.
		{
			mediav1.Container_CONTAINER_MPEGTS,
			devicetest.Source(mediav1.Container_CONTAINER_MPEGTS),
			"http-get:*:video/vnd.dlna.mpeg-tts:DLNA.ORG_PN=AVC_TS_HD_50_AC3_ISO;DLNA.ORG_OP=01;DLNA.ORG_CI=0",
		},
		{mediav1.Container_CONTAINER_MP4, devicetest.Source(mediav1.Container_CONTAINER_MP4), "http-get:*:video/mp4:*"},
		{
			mediav1.Container_CONTAINER_MPEGTS,
			devicetest.Served(servedTS, 0, 0),
			"http-get:*:video/vnd.dlna.mpeg-tts:DLNA.ORG_PN=AVC_TS_HD_50_AC3_ISO;DLNA.ORG_OP=00" + flags,
		},
		{
			mediav1.Container_CONTAINER_MPEGTS,
			devicetest.Served(servedTS, time.Hour, from),
			"http-get:*:video/vnd.dlna.mpeg-tts:DLNA.ORG_PN=AVC_TS_HD_50_AC3_ISO;DLNA.ORG_OP=00" + flags,
		},
		{
			mediav1.Container_CONTAINER_MPEGTS,
			devicetest.Served(servedTS, time.Hour, timed),
			"http-get:*:video/vnd.dlna.mpeg-tts:DLNA.ORG_PN=AVC_TS_HD_50_AC3_ISO;DLNA.ORG_OP=10" + flags,
		},
		{
			mediav1.Container_CONTAINER_MP4,
			devicetest.Served(servedMP4, 0, 0),
			"http-get:*:video/mp4:DLNA.ORG_OP=00" + flags,
		},
		{
			mediav1.Container_CONTAINER_MP4,
			devicetest.Served(servedMP4, time.Hour, timed),
			"http-get:*:video/mp4:DLNA.ORG_OP=10" + flags,
		},
	} {
		metadata, err := buildDIDLMetadata(sinks[tt.container], device.Playback{URL: stream, Play: tt.play}, false)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(metadata, `protocolInfo="`+tt.want+`"`) {
			t.Errorf("%v was announced as %s, want protocolInfo %q", tt.play, metadata, tt.want)
		}
	}
}

func TestAProgressiveStreamIsServedWithTheDLNAStreamingHeaders(t *testing.T) {
	progressive := func(c mediav1.ProgressiveSupport_Container) *mediav1.FormatSupport {
		return &mediav1.FormatSupport{
			Transport: &mediav1.FormatSupport_Progressive{Progressive: &mediav1.ProgressiveSupport{Container: c}},
		}
	}
	caps := &mediav1.Capabilities{
		Formats: []*mediav1.FormatSupport{
			progressive(mediav1.ProgressiveSupport_CONTAINER_MPEGTS),
			progressive(mediav1.ProgressiveSupport_CONTAINER_MP4),
		},
	}
	streamed(caps)
	for _, f := range caps.Formats {
		if p := f.GetProgressive(); p != nil && p.GetServedHeaders()["transferMode.dlna.org"] != "Streaming" {
			t.Errorf("%v is served with %v, want transferMode Streaming", p.GetContainer(), p.GetServedHeaders())
		}
	}
}

func TestACaptionIsAnnouncedBesideTheStreamTheWayRenderersReadIt(t *testing.T) {
	_, sinks := parseSinkProtocolInfo("http-get:*:video/mp4:*")
	stream := &url.URL{Scheme: "http", Host: "192.0.2.1:8080", Path: "/stream"}
	caption := &mediav1.DeviceCommand_Caption{
		Url:    "http://192.0.2.1:8080/en.srt",
		Format: mediav1.CaptionFormat_CAPTION_FORMAT_SRT,
	}
	play := device.Playback{
		URL:  stream,
		Play: &mediav1.DeviceCommand_Play{Captions: []*mediav1.DeviceCommand_Caption{caption}},
	}
	entry := sinks[mediav1.Container_CONTAINER_MP4]
	metadata, err := buildDIDLMetadata(entry, play, false)
	if err != nil {
		t.Fatal(err)
	}
	// Exact output for this input before the Samsung extension.
	want := `<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/">` +
		`<item id="0" parentID="-1" restricted="1"><dc:title>Castor Stream</dc:title><upnp:class>object.item.videoItem</upnp:class>` +
		`<res protocolInfo="http-get:*:video/mp4:DLNA.ORG_OP=00;DLNA.ORG_FLAGS=01700000000000000000000000000000">http://192.0.2.1:8080/stream</res>` +
		`<res protocolInfo="http-get:*:text/srt:*">http://192.0.2.1:8080/en.srt</res></item></DIDL-Lite>`
	if metadata != want {
		t.Errorf("standard metadata = %s, want %s", metadata, want)
	}
	samsung, err := buildDIDLMetadata(entry, play, true)
	if err != nil {
		t.Fatal(err)
	}
	namespace := ` xmlns:sec="http://www.sec.co.kr/"`
	element := `<sec:CaptionInfoEx sec:type="srt">http://192.0.2.1:8080/en.srt</sec:CaptionInfoEx>`
	if !strings.Contains(samsung, namespace) || !strings.Contains(samsung, element) {
		t.Fatalf("Samsung caption metadata = %s", samsung)
	}
	if standard := strings.ReplaceAll(strings.ReplaceAll(samsung, namespace, ""), element, ""); standard != metadata {
		t.Errorf("standard metadata = %s, Samsung metadata = %s", metadata, samsung)
	}
}

func TestSelectedMovieDetailsAreAnnouncedToDLNAReceiver(t *testing.T) {
	_, sinks := parseSinkProtocolInfo("http-get:*:video/mp4:*")
	stream := &url.URL{Scheme: "http", Host: "192.0.2.1:8080", Path: "/stream"}
	info := &castorv1.MediaInfo{
		Title:       "A & B",
		Synopsis:    "A story <on screen>",
		ImageUrl:    "https://image.tmdb.org/t/p/w500/poster.jpg",
		ReleaseDate: "2025-03-01",
	}
	metadata, err := buildDIDLMetadata(
		sinks[mediav1.Container_CONTAINER_MP4],
		device.Playback{URL: stream, Info: info},
		false,
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<dc:title>A &amp; B</dc:title>`,
		`<dc:description>A story &lt;on screen&gt;</dc:description>`,
		`<dc:date>2025-03-01</dc:date>`,
		`<upnp:albumArtURI>https://image.tmdb.org/t/p/w500/poster.jpg</upnp:albumArtURI>`,
	} {
		if !strings.Contains(metadata, want) {
			t.Errorf("metadata = %s, want %s", metadata, want)
		}
	}
}

func TestClock(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0:                                       "0:00:00",
		90 * time.Minute:                        "1:30:00",
		7325*time.Second + 400*time.Millisecond: "2:02:05",
	} {
		if got := clock(d); got != want {
			t.Errorf("clock(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestALiveStreamIsAnnouncedWithALengthTheRendererCounts(t *testing.T) {
	_, sinks := parseSinkProtocolInfo("http-get:*:video/mp4:*")
	stream := &url.URL{Scheme: "http", Host: "192.0.2.1:8080", Path: "/stream"}
	for _, tt := range []struct {
		name string
		play *mediav1.DeviceCommand_Play
		want string
	}{
		{"a live source", devicetest.Live(devicetest.Source(mediav1.Container_CONTAINER_MP4)), `duration="23:59:59"`},
		{
			"a live served stream",
			devicetest.Live(devicetest.Served(mediav1.DeviceCommand_Play_Progressive_CONTAINER_MP4, 0, 0)),
			`duration="23:59:59"`,
		},
		{
			"a live playlist",
			devicetest.Live(devicetest.Playlist(mediav1.DeviceCommand_Play_Playlist_CONTAINER_MP4)),
			`duration="23:59:59"`,
		},
		{
			"a stream with its own length",
			devicetest.Served(
				mediav1.DeviceCommand_Play_Progressive_CONTAINER_MP4, 90*time.Minute,
				mediav1.DeviceCommand_Play_Runtime_SEEK_START,
			),
			`duration="1:30:00"`,
		},
		{"a finite stream of no declared length", devicetest.Source(mediav1.Container_CONTAINER_MP4), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			metadata, err := buildDIDLMetadata(
				sinks[mediav1.Container_CONTAINER_MP4],
				device.Playback{URL: stream, Play: tt.play},
				false,
			)
			if err != nil {
				t.Fatal(err)
			}
			if tt.want == "" {
				if strings.Contains(metadata, "duration=") {
					t.Errorf("metadata = %s, want no duration", metadata)
				}
				return
			}
			if !strings.Contains(metadata, tt.want) {
				t.Errorf("metadata = %s, want %s", metadata, tt.want)
			}
		})
	}
}

func TestAStreamServedFromAnyTimeIsAnnouncedSeekableOverItsRuntime(t *testing.T) {
	_, sinks := parseSinkProtocolInfo("http-get:*:video/mp4:*")
	stream := &url.URL{Scheme: "http", Host: "192.0.2.1:8080", Path: "/stream"}
	metadata, err := buildDIDLMetadata(sinks[mediav1.Container_CONTAINER_MP4], device.Playback{
		URL: stream,
		Play: devicetest.Served(
			mediav1.DeviceCommand_Play_Progressive_CONTAINER_MP4, 102*time.Minute,
			mediav1.DeviceCommand_Play_Runtime_SEEK_TIME,
		),
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`DLNA.ORG_OP=10`, `duration="1:42:00"`} {
		if !strings.Contains(metadata, want) {
			t.Errorf("metadata = %s, want %s", metadata, want)
		}
	}
}

func TestAStreamForASamsungIsServedWithTheFeaturesItsMetadataStates(t *testing.T) {
	const sink = "http-get:*:video/mp2t:DLNA.ORG_PN=AVC_TS_HD_50_AC3_ISO;DLNA.ORG_OP=01,http-get:*:video/mp4:*"
	const header = "contentFeatures.dlna.org"
	caps, _ := parseSinkProtocolInfo(sink)
	streamed(caps)
	for _, f := range caps.GetFormats() {
		if p := f.GetProgressive(); p.GetTimeSeek() != nil || p.GetServedHeaders()[header] != "" {
			t.Errorf("%v is served with %v to a renderer that is no Samsung", p.GetContainer(), p)
		}
	}

	caps, sinks := parseSinkProtocolInfo(sink)
	addSamsungFeatures(caps, sinks)
	streamed(caps)
	if err := protovalidate.Validate(caps); err != nil {
		t.Fatal(err)
	}
	served := map[mediav1.ProgressiveSupport_Container]*mediav1.ProgressiveSupport{}
	for _, f := range caps.GetFormats() {
		served[f.GetProgressive().GetContainer()] = f.GetProgressive()
	}
	ts, mp4 := served[mediav1.ProgressiveSupport_CONTAINER_MPEGTS], served[mediav1.ProgressiveSupport_CONTAINER_MP4]
	if ts.GetServedHeaders()["transferMode.dlna.org"] != "Streaming" {
		t.Errorf("the features replaced the streaming headers: %v", ts.GetServedHeaders())
	}
	const playedTS = mediav1.DeviceCommand_Play_Progressive_CONTAINER_MPEGTS
	const playedMP4 = mediav1.DeviceCommand_Play_Progressive_CONTAINER_MP4
	for name, tt := range map[string]struct {
		container mediav1.Container
		play      *mediav1.DeviceCommand_Play
		features  string
		op        string
	}{
		"sought in time": {
			mediav1.Container_CONTAINER_MPEGTS,
			devicetest.Served(playedTS, time.Hour, mediav1.DeviceCommand_Play_Runtime_SEEK_TIME),
			ts.GetTimeSeek().GetHeaders()[header],
			"DLNA.ORG_OP=10",
		},
		"served from its start only": {
			mediav1.Container_CONTAINER_MPEGTS,
			devicetest.Served(playedTS, time.Hour, mediav1.DeviceCommand_Play_Runtime_SEEK_START),
			ts.GetServedHeaders()[header],
			"DLNA.ORG_OP=00",
		},
		"live": {
			mediav1.Container_CONTAINER_MPEGTS,
			devicetest.Live(devicetest.Served(playedTS, 0, 0)),
			ts.GetServedHeaders()[header],
			"DLNA.ORG_OP=00",
		},
		"MP4": {
			mediav1.Container_CONTAINER_MP4,
			devicetest.Served(playedMP4, time.Hour, mediav1.DeviceCommand_Play_Runtime_SEEK_START),
			mp4.GetServedHeaders()[header],
			"DLNA.ORG_OP=00",
		},
	} {
		metadata, err := buildDIDLMetadata(
			sinks[tt.container],
			device.Playback{URL: &url.URL{Scheme: "http", Host: "192.0.2.1"}, Play: tt.play},
			true,
		)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(tt.features, tt.op) || !strings.Contains(metadata, ":"+tt.features+`"`) {
			t.Errorf("%s: served with %q, want %s and what its metadata states: %s", name, tt.features, tt.op, metadata)
		}
	}
}
