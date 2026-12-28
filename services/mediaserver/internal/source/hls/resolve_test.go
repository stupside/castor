package hls

import (
	"context"
	"io"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source"
	"github.com/stupside/castor/services/mediaserver/internal/source/sourcetest"
	"github.com/stupside/castor/services/mediaserver/internal/source/timeline"
)

// newTestResolver wires resolution to this format alone, under a 1080 cap.
func newTestResolver(client source.Client) *source.Resolver {
	return source.NewResolver(client, 1080, nil, source.Formats{Format{}})
}

const mediaPlaylist = "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXTINF:4.0,\nseg0.ts\n#EXT-X-ENDLIST\n"

func resolve(t *testing.T, client source.Client, stream *source.Stream) source.Resolution {
	t.Helper()
	resolved, err := newTestResolver(client).Resolve(t.Context(), stream, source.Rendition{}, 0)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	return resolved
}

func hlsAt(t *testing.T, raw string) *source.Stream {
	t.Helper()
	return &source.Stream{URL: sourcetest.URL(t, raw), ContentType: media.HLS}
}

func TestResolveNarrowsAMasterToTheRungUnderTheCap(t *testing.T) {
	playlists := sourcetest.Testdata(t, "testdata")
	resolved := resolve(t, playlists, hlsAt(t, "http://a.example/master_ladder.m3u8"))
	origin, chosen := resolved.Origin, resolved.Rendition

	if got := sourcetest.PrimaryInput(t, resolved.Program).URL.String(); got != "http://a.example/ladder_1080.m3u8" {
		t.Errorf("chosen rendition = %s, want the 1080 rung under the 1080 cap", got)
	}
	if chosen.Height != 1080 || chosen.Bitrate != 6_200_000 {
		t.Errorf("chosen rung = %+v, want 1080p at the declared 6200000 bit/s", chosen)
	}
	if len(origin.Renditions) != 3 {
		t.Errorf("renditions = %v, want the whole three-rung ladder", origin.Renditions)
	}
	if origin.Framing != media.FramingOutOfBand || origin.Duration != 18*time.Second || origin.Live ||
		origin.Protection != "" {
		t.Errorf("origin = %+v, want the chosen rendition's facts: out-of-band, 18s, VOD, clear", origin)
	}
	if got := playlists.Asked(); !slices.Equal(got, []string{"/master_ladder.m3u8", "/ladder_1080.m3u8"}) {
		t.Errorf("fetched %v, want the master then the chosen rendition alone", got)
	}
}

func TestRecoveryKeepsTheHLSRungSettledEarlier(t *testing.T) {
	client := &sourcetest.Documents{ByPath: map[string]string{
		"/master.m3u8": "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000000,RESOLUTION=640x360\nlow.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=6000000,RESOLUTION=1920x1080\nhigh.m3u8\n",
		"/low.m3u8":    mediaPlaylist, "/high.m3u8": mediaPlaylist,
	}}
	chosen := source.Rendition{URL: sourcetest.URL(t, "https://origin.example/low.m3u8")}
	resolved, err := newTestResolver(client).Resolve(
		t.Context(), hlsAt(t, "https://origin.example/master.m3u8"), chosen, 0,
	)
	if err != nil {
		t.Fatal(err)
	}
	if got := sourcetest.PrimaryInput(t, resolved.Program).URL.Path; got != "/low.m3u8" {
		t.Errorf("recovery reads %q, want the already settled low rung", got)
	}
}

// signing is an origin whose master names each variant under a new token at every read, listing them as rungs says.
type signing struct {
	*sourcetest.Documents
	rungs func(read int) string
	read  int
}

func (s *signing) Fetch(ctx context.Context, u *url.URL, h http.Header) (string, *url.URL, int, error) {
	if u.Path != "/master.m3u8" {
		return mediaPlaylist, u, http.StatusOK, nil
	}
	s.read++
	return "#EXTM3U\n" + strings.ReplaceAll(s.rungs(s.read), "TOKEN", strconv.Itoa(s.read)), u, http.StatusOK, nil
}

func TestTheRungAskedForIsTheOneReadUnderANewSignature(t *testing.T) {
	const (
		hd       = "#EXT-X-STREAM-INF:BANDWIDTH=8000000,RESOLUTION=1920x1080\nhttps://cdn.example/hd.m3u8?token=TOKEN\n"
		sd       = "#EXT-X-STREAM-INF:BANDWIDTH=2000000,RESOLUTION=854x480\nhttps://cdn.example/sd.m3u8?token=TOKEN\n"
		sdBackup = "#EXT-X-STREAM-INF:BANDWIDTH=2000000,RESOLUTION=854x480\nhttps://backup.example/sd.m3u8?token=TOKEN\n"
		sdSigned = "#EXT-X-STREAM-INF:BANDWIDTH=2000000,RESOLUTION=854x480\nhttps://cdn.example/TOKEN/sd.m3u8\n"
		unsized  = "#EXT-X-STREAM-INF:BANDWIDTH=8000000\nhttps://cdn.example/hd.m3u8?token=TOKEN\n#EXT-X-STREAM-INF:BANDWIDTH=2000000\nhttps://cdn.example/sd.m3u8?token=TOKEN\n"
	)
	for _, tt := range []struct {
		name  string
		rungs func(read int) string
		// want is the address read the second time, empty for a rung the source no longer offers.
		want string
	}{
		{"a token in the query", func(int) string { return hd + sd }, "https://cdn.example/sd.m3u8?token=2"},
		{"a token in the path", func(int) string { return hd + sdSigned }, "https://cdn.example/2/sd.m3u8"},
		{"a backup of the same rung listed first", func(read int) string {
			if read == 1 {
				return hd + sd + sdBackup
			}
			return hd + sdBackup + sd
		}, "https://cdn.example/sd.m3u8?token=2"},
		{"a height measured only for the first choice", func(int) string {
			return unsized
		}, "https://cdn.example/sd.m3u8?token=2"},
		{"a rung that is gone", func(read int) string {
			if read == 1 {
				return unsized
			}
			return strings.ReplaceAll(unsized, "2000000", "1000000")
		}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			measured := 0
			resolver := source.NewResolver(&signing{
				Documents: &sourcetest.Documents{},
				rungs:     tt.rungs,
			}, 1080, nil, source.Formats{Format{ProbeRendition: func(
				context.Context,
				*url.URL,
				http.Header,
			) (media.ProbeInfo, error) {
				measured++
				return media.ProbeInfo{VideoHeight: 720}, nil
			}}})
			stream := hlsAt(t, "https://origin.example/master.m3u8")
			first, err := resolver.Resolve(t.Context(), stream, source.Rendition{}, 3_000_000)
			if err != nil {
				t.Fatal(err)
			}
			before := measured
			again, err := resolver.Resolve(t.Context(), stream, first.Rendition, 0)
			if measured != before {
				t.Errorf("measured %d heights for a rung already chosen", measured-before)
			}
			if tt.want == "" {
				if err == nil {
					t.Fatalf("read %s in place of a rung the source no longer offers", again.Rendition.URL)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := sourcetest.PrimaryInput(t, again.Program).URL.String(); got != tt.want {
				t.Errorf("asked for %s again and read %s, want %s", first.Rendition.URL, got, tt.want)
			}
		})
	}
}

func TestARungAskedOfAMasterThatCannotBeReadIsRefused(t *testing.T) {
	chosen := source.Rendition{URL: sourcetest.URL(t, "https://origin.example/low.m3u8"), Bitrate: 1_000_000}
	resolved, err := newTestResolver(&sourcetest.Document{Status: http.StatusForbidden}).Resolve(
		t.Context(), hlsAt(t, "https://origin.example/master.m3u8"), chosen, 0,
	)
	if err == nil {
		t.Errorf("read %s in place of the rung asked for", sourcetest.PrimaryInput(t, resolved.Program).URL)
	}
}

func TestCompanionAudioProtectionRefusesTheProgram(t *testing.T) {
	client := &sourcetest.Documents{ByPath: map[string]string{
		"/master.m3u8":    multivariantPlaylist,
		"/v/1080.m3u8":    mediaPlaylist,
		"/audio/eng.m3u8": "#EXTM3U\n#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"skd://key\",KEYFORMAT=\"com.apple.streamingkeydelivery\"\n#EXTINF:4,\na.m4s\n#EXT-X-ENDLIST\n",
	}}
	_, err := newTestResolver(client).Resolve(
		t.Context(),
		hlsAt(t, "https://origin.example/master.m3u8"),
		source.Rendition{},
		0,
	)
	if err == nil {
		t.Fatal("a program with DRM-protected companion audio was accepted")
	}
}

func TestResolveKeepsTheStreamWhenThePlaylistIsRefused(t *testing.T) {
	const raw = "http://a.example/spent.m3u8"
	resolved := resolve(t, &sourcetest.Document{Status: http.StatusForbidden}, hlsAt(t, raw))
	if got := sourcetest.PrimaryInput(t, resolved.Program).URL.String(); got != raw {
		t.Errorf("URL = %s, want the original %s", got, raw)
	}
	if resolved.Rendition.URL != nil {
		t.Errorf("chosen rung = %+v, want none: the source is attempted whole", resolved.Rendition)
	}
}

// A published shape that once panicked: a master listing only I-frame playlists.
func TestResolveSurvivesAMasterOfferingNothingCastable(t *testing.T) {
	resolved := resolve(t, sourcetest.Testdata(t, "testdata"), hlsAt(t, "http://a.example/master_iframe_only.m3u8"))
	if got := sourcetest.PrimaryInput(t, resolved.Program).URL.String(); got != "http://a.example/master_iframe_only.m3u8" {
		t.Errorf("URL = %s, want the original: there was no rendition to narrow to", got)
	}
	if len(resolved.Origin.Renditions) != 0 {
		t.Errorf("renditions = %v, want none", resolved.Origin.Renditions)
	}
}

func TestLivenessComesFromTheDocumentThatListsTheSegments(t *testing.T) {
	for _, tc := range []struct {
		document string
		wantLive bool
	}{{"master_ladder.m3u8", false}, {"media_live.m3u8", true}} {
		stream := hlsAt(t, "http://a.example/"+tc.document)
		// A probe that states no runtime, which alone would read as live.
		stream.Probe = &media.ProbeInfo{}
		if got := resolve(t, sourcetest.Testdata(t, "testdata"), stream).Origin.Live; got != tc.wantLive {
			t.Errorf("%s: Live = %v, want %v", tc.document, got, tc.wantLive)
		}
	}
}

func TestResolveChoosesTheDefaultCompanionAudio(t *testing.T) {
	const master = `#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aud",NAME="French",DEFAULT=NO,URI="audio/fr.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aud",NAME="English",DEFAULT=YES,URI="audio/en.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=6000000,RESOLUTION=1920x1080,CODECS="avc1.640028,mp4a.40.2",AUDIO="aud"
video.m3u8
`
	resolved := resolve(t, &sourcetest.Documents{ByPath: map[string]string{
		"/master.m3u8":   master,
		"/video.m3u8":    mediaPlaylist,
		"/audio/en.m3u8": mediaPlaylist,
	}}, hlsAt(t, "https://origin.example/master.m3u8"))

	if got := sourcetest.RequireInput(t, resolved.Program, media.AudioInputID).URL.Path; got != "/audio/en.m3u8" {
		t.Errorf("audio URL = %q, want the DEFAULT=YES rendition", got)
	}
	track, ok := resolved.Program.Track(media.TrackAudio)
	if !ok || track.Input != media.AudioInputID || track.Optional {
		t.Errorf("audio track = %+v, want it required of the companion input, which exists only to carry it", track)
	}
}

func TestPreferredAudioLanguageOutranksVariantBitrate(t *testing.T) {
	const master = `#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="low",NAME="French",LANGUAGE="fr",DEFAULT=YES,URI="audio/fr.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="high",NAME="German",LANGUAGE="de",DEFAULT=YES,URI="audio/de.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=1000000,RESOLUTION=854x480,CODECS="avc1.4d401f,mp4a.40.2",AUDIO="low"
low.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=6000000,RESOLUTION=1920x1080,CODECS="avc1.640028,mp4a.40.2",AUDIO="high"
high.m3u8
`
	client := &sourcetest.Documents{ByPath: map[string]string{
		"/master.m3u8": master, "/low.m3u8": mediaPlaylist, "/audio/fr.m3u8": mediaPlaylist,
	}}
	resolver := source.NewResolver(client, 1080, []string{"fr", "en"}, source.Formats{Format{}})
	got, err := resolver.Resolve(t.Context(), hlsAt(t, "https://origin.example/master.m3u8"), source.Rendition{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got.Rendition.URL.Path != "/low.m3u8" || got.Rendition.AudioLanguage != "fr" {
		t.Fatalf("selected %+v, want French low variant", got.Rendition)
	}
}

func TestThePreferredLanguageIsKeptWhenItIsMuxedIntoTheVariant(t *testing.T) {
	const master = `#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="a",NAME="English",LANGUAGE="en",DEFAULT=YES
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="a",NAME="French",LANGUAGE="fr",URI="audio/fr.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=1000000,RESOLUTION=854x480,CODECS="avc1.4d401f,mp4a.40.2",AUDIO="a"
low.m3u8
`
	client := &sourcetest.Documents{
		ByPath: map[string]string{"/master.m3u8": master, "/low.m3u8": mediaPlaylist, "/audio/fr.m3u8": mediaPlaylist},
	}
	resolver := source.NewResolver(client, 1080, []string{"en", "fr"}, source.Formats{Format{}})
	got, err := resolver.Resolve(t.Context(), hlsAt(t, "https://origin.example/master.m3u8"), source.Rendition{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got.Rendition.AudioLanguage != "en" || got.Rendition.AudioURL != nil {
		t.Fatalf(
			"selected %q from %v, want the English muxed into the variant", got.Rendition.AudioLanguage,
			got.Rendition.AudioURL,
		)
	}
}

// guarded records the hosts sent a cookie, and those asked without the page's Referer.
type guarded struct {
	*sourcetest.Documents
	mu              sync.Mutex
	cookied, unsure map[string]bool
}

func (g *guarded) Fetch(ctx context.Context, u *url.URL, h http.Header) (string, *url.URL, int, error) {
	g.mu.Lock()
	g.cookied[u.Host] = g.cookied[u.Host] || h.Get("Cookie") != ""
	g.unsure[u.Host] = g.unsure[u.Host] || h.Get("Referer") == ""
	g.mu.Unlock()
	return g.Documents.Fetch(ctx, u, h)
}

func (g *guarded) Read(ctx context.Context, u *url.URL, h http.Header, _ timeline.Range) (io.ReadCloser, error) {
	body, _, _, err := g.Fetch(ctx, u, h)
	return io.NopCloser(strings.NewReader(body)), err
}

func TestTheLinksCookiesAreNotSentToTheHostsItsManifestNames(t *testing.T) {
	const master = `#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="a",NAME="English",LANGUAGE="en",DEFAULT=YES,URI="https://sound.test/en.m3u8"
#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID="s",NAME="English",LANGUAGE="en",URI="https://text.test/en.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=1000000,RESOLUTION=854x480,CODECS="avc1.4d401f,mp4a.40.2",AUDIO="a",SUBTITLES="s"
https://media.origin.example/low.m3u8
`
	const elsewhere = "#EXTM3U\n#EXTINF:6,\nhttps://segments.test/0.ts\n#EXT-X-ENDLIST\n"
	client := &guarded{
		Documents: &sourcetest.Documents{
			ByPath: map[string]string{
				"/master.m3u8": master,
				"/low.m3u8":    elsewhere,
				"/en.m3u8":     elsewhere,
				"/0.ts":        "media",
			},
		},
		cookied: map[string]bool{}, unsure: map[string]bool{},
	}
	stream := hlsAt(t, "https://www.origin.example/master.m3u8")
	stream.Headers = http.Header{"Cookie": {"session=1"}, "Referer": {"https://player.example/"}}
	resolved, err := source.NewResolver(
		client,
		1080,
		nil,
		source.Formats{Format{}},
	).Resolve(t.Context(), stream, source.Rendition{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range resolved.Program.Inputs {
		window := (Format{}).Timeline(client, in, "").Source
		listed, err := window.Window(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := window.Read(t.Context(), listed.Segments[0].URI, timeline.Range{}); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]bool{
		"www.origin.example":   true,
		"media.origin.example": true,
		"sound.test":           false,
		"segments.test":        false,
	}
	if !maps.Equal(client.cookied, want) {
		t.Errorf("cookies sent = %v, want them on the link's own site alone", client.cookied)
	}
	for host, missing := range client.unsure {
		if missing {
			t.Errorf("%s was asked without the Referer a CDN checks", host)
		}
	}
	caption := resolved.Rendition.Captions[0]
	if caption.Headers.Get("Cookie") != "" || caption.Headers.Get("Referer") == "" {
		t.Errorf("captions on another site are read with %v, want the Referer and no cookie", caption.Headers)
	}
}

func TestAudioOnlyMasterIsNotAVideoRendition(t *testing.T) {
	const master = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=128000,CODECS=\"mp4a.40.2\"\naudio.m3u8\n"
	client := &sourcetest.Documents{ByPath: map[string]string{"/master.m3u8": master}}
	_, err := newTestResolver(client).Resolve(
		t.Context(),
		hlsAt(t, "https://origin.example/master.m3u8"),
		source.Rendition{},
		0,
	)
	if err == nil {
		t.Fatal("audio-only master was accepted as a video rendition")
	}
}

func TestFreshManifestDoesNotInheritOldCompanionTracks(t *testing.T) {
	const master = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000000,RESOLUTION=854x480,CODECS=\"avc1.4d401f,mp4a.40.2\"\nvideo.m3u8\n"
	client := &sourcetest.Documents{ByPath: map[string]string{"/master.m3u8": master, "/video.m3u8": mediaPlaylist}}
	prior := source.Rendition{
		URL:           sourcetest.URL(t, "https://origin.example/video.m3u8"),
		AudioURL:      sourcetest.URL(t, "https://origin.example/old-audio.m3u8"),
		AudioLanguage: "fr",
		Captions: []source.Caption{
			{URL: sourcetest.URL(t, "https://origin.example/old-captions.vtt"), Language: "fr"},
		},
	}
	got, err := newTestResolver(client).Resolve(t.Context(), hlsAt(t, "https://origin.example/master.m3u8"), prior, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got.Rendition.AudioURL != nil || got.Rendition.AudioLanguage != "" || len(got.Rendition.Captions) != 0 {
		t.Fatalf("fresh rendition retained old tracks: %+v", got.Rendition)
	}
	if len(got.Program.Inputs) != 1 {
		t.Fatalf("program inputs = %+v, want video with muxed audio only", got.Program.Inputs)
	}
}

// A master's CODECS describe the chosen rung in the vocabulary a probe answers in.
func TestResolveDescribesTheChosenRungFromWhatTheMasterDeclared(t *testing.T) {
	for _, tt := range []struct {
		codecs string
		want   *media.Declaration
	}{
		{
			"avc1.640028,mp4a.40.2",
			&media.Declaration{
				VideoCodec:    media.CodecH264,
				VideoProfile:  "High",
				VideoHeight:   1080,
				VideoBitDepth: 8,
				VideoLevel:    40,
				AudioCodec:    media.CodecAAC,
			},
		},
		// Main 10 does not fix the bit depth, so it declares too little to act on.
		{"hvc1.2.4.L120.90,mp4a.40.2", nil},
		{"mp4a.40.2", nil},
	} {
		t.Run(tt.codecs, func(t *testing.T) {
			stream := hlsAt(t, "https://origin.example/master.m3u8")
			stream.Probe = &media.ProbeInfo{
				VideoCodec:    media.CodecHEVC,
				VideoProfile:  "Main 10",
				VideoHeight:   2160,
				VideoBitDepth: 10,
			}
			master := "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=6000000,RESOLUTION=1920x1080,CODECS=\"" + tt.codecs +
				"\"\nvideo.m3u8\n"
			resolved := resolve(t, &sourcetest.Documents{ByPath: map[string]string{
				"/master.m3u8": master,
				"/video.m3u8":  mediaPlaylist,
			}}, stream)
			if observed, ok := resolved.Program.Measurement(); ok {
				t.Fatalf("manifest declaration became an observation: %+v", observed)
			}
			got, measured := resolved.Program.Declaration()
			if tt.want == nil {
				if measured {
					t.Errorf("measurement = %+v, want none for %q", got, tt.codecs)
				}
				return
			}
			if !measured || !reflect.DeepEqual(got, *tt.want) {
				t.Errorf("measurement = %+v, want the rung's declaration %+v", got, *tt.want)
			}
		})
	}
}

// A key only a DRM licence server applies refuses the link; a clear AES-128 key is castor's to decrypt.
func TestAPlaylistUnderDRMIsRefusedAndAClearKeyIsNot(t *testing.T) {
	for _, tt := range []struct {
		key     string
		refused bool
	}{
		{
			`#EXT-X-KEY:METHOD=SAMPLE-AES,URI="skd://key",KEYFORMAT="com.apple.streamingkeydelivery",KEYFORMATVERSIONS="1"`,
			true,
		},
		{`#EXT-X-KEY:METHOD=AES-128,URI="key.bin"`, false},
	} {
		body := "#EXTM3U\n#EXT-X-TARGETDURATION:4\n" + tt.key + "\n#EXTINF:4.0,\nseg0.ts\n#EXT-X-ENDLIST\n"
		_, err := newTestResolver(&sourcetest.Document{
			Body:   body,
			Status: http.StatusOK,
		}).Resolve(t.Context(), hlsAt(t, "http://a.example/media.m3u8"), source.Rendition{}, 0)
		if refused := err != nil; refused != tt.refused {
			t.Errorf("%s: Resolve = %v, want refused %v", tt.key, err, tt.refused)
		}
	}
}

// A rung's height is measured only for a choice still to make, never again for a rung settled earlier, nor for a lone one.
func TestHeightsAreMeasuredOnlyForAChoiceToMake(t *testing.T) {
	client := &sourcetest.Documents{ByPath: map[string]string{
		"/master.m3u8": "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000000\nlow.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=6000000\nhigh.m3u8\n",
		"/low.m3u8":    mediaPlaylist, "/high.m3u8": mediaPlaylist, "/media.m3u8": mediaPlaylist,
	}}
	var measured []string
	resolver := source.NewResolver(client, 1080, nil, source.Formats{Format{ProbeRendition: func(
		_ context.Context,
		u *url.URL,
		_ http.Header,
	) (media.ProbeInfo, error) {
		measured = append(measured, u.Path)
		return media.ProbeInfo{VideoHeight: 720}, nil
	}}})
	for _, tt := range []struct {
		name, url string
		chosen    source.Rendition
		want      int
	}{
		{"a master to choose in", "https://origin.example/master.m3u8", source.Rendition{}, 2},
		{
			"a master with a rung settled earlier",
			"https://origin.example/master.m3u8",
			source.Rendition{URL: sourcetest.URL(t, "https://origin.example/low.m3u8")},
			0,
		},
		{"a lone media playlist", "https://origin.example/media.m3u8", source.Rendition{}, 0},
	} {
		measured = nil
		if _, err := resolver.Resolve(t.Context(), hlsAt(t, tt.url), tt.chosen, 0); err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if len(measured) != tt.want {
			t.Errorf("%s: measured %v, want %d", tt.name, measured, tt.want)
		}
	}
}
