package execute

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/stupside/castor/services/mediaserver/internal/cast/compose"
	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/inspection"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/outputtest"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source"
	"github.com/stupside/castor/services/mediaserver/internal/source/timeline"
	"github.com/stupside/castor/services/mediaserver/internal/testhttp"
)

type textPages map[string]string

func (p textPages) Fetch(_ context.Context, u *url.URL, _ http.Header) (string, *url.URL, int, error) {
	return p[u.Path], u, http.StatusOK, nil
}
func (textPages) Replay(_ *url.URL, h http.Header) http.Header { return h }
func (textPages) Read(context.Context, *url.URL, http.Header, timeline.Range) (io.ReadCloser, error) {
	return nil, io.EOF
}

func captionedAttempt(t *testing.T, caps media.Capabilities, languages []string) *preparation {
	t.Helper()
	published := []source.Caption{
		{URL: &url.URL{Scheme: "http", Host: "origin.test", Path: "/subs/en.vtt"}, Language: "en", Name: "English"},
	}
	client := textPages{"/subs/en.vtt": "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nhello\n"}
	s := testPreparation(t.Context(),
		Cast{
			Outputs:   outputtest.Factory(),
			Device:    &fakeDevice{caps: caps},
			Publisher: outputtest.Loopback{},
			Captions:  &Captions{Languages: languages, Client: client},
		},
		recovery.Attempt{
			Program: media.Program{
				Inputs: []media.Input{
					{ID: media.PrimaryInputID, URL: &url.URL{Scheme: "http", Host: "origin.test", Path: "/v.m3u8"}},
				},
			},
			Rendition: source.Rendition{Captions: published},
		})
	t.Cleanup(func() { _ = s.scope.Release() })
	return s
}

func TestTheSourcesCaptionIsServedToADeviceThatShowsThem(t *testing.T) {
	s := captionedAttempt(
		t,
		media.Capabilities{
			Formats: []media.FormatSupport{
				{Transport: media.TransportMP4, Captions: []media.CaptionFormat{media.CaptionSRT}},
			},
		},
		[]string{"en"},
	)
	t.Cleanup(func() { _ = s.scope.Release() })
	s.caption = s.fetchCaption()
	shown := s.shownCaptions()
	if len(shown) != 1 || shown[0].Format != media.CaptionSRT || !shown[0].Default {
		t.Fatalf("shown = %+v, want one SubRip caption", shown)
	}
	resp, err := http.Get(shown[0].URL.String())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "00:00:01,000 --> 00:00:02,000\nhello") {
		t.Errorf("served %q", body)
	}
}

func TestNoCaptionIsShownWhenTheDeviceTakesNoneOrTheLanguageIsAbsent(t *testing.T) {
	for name, s := range map[string]*preparation{
		"a device with no caption format": captionedAttempt(t, media.Capabilities{}, []string{"en"}),
		"a language the source lacks": captionedAttempt(
			t,
			media.Capabilities{
				Formats: []media.FormatSupport{
					{Transport: media.TransportMP4, Captions: []media.CaptionFormat{media.CaptionVTT}},
				},
			},
			[]string{"fr"},
		),
	} {
		if s.caption = s.fetchCaption(); s.caption != nil {
			t.Errorf("%s: fetched %+v, want none", name, s.caption)
		}
		if shown := s.shownCaptions(); len(shown) != 0 {
			t.Errorf("%s: shown = %+v, want none", name, shown)
		}
	}
}

func TestTheSourcesCaptionsReplaceTheTranscription(t *testing.T) {
	s := captionedAttempt(
		t,
		media.Capabilities{
			Formats: []media.FormatSupport{
				{Transport: media.TransportMP4, Captions: []media.CaptionFormat{media.CaptionVTT}},
			},
		},
		[]string{"en"},
	)
	t.Cleanup(func() { _ = s.scope.Release() })
	s.subtitles = func(context.Context) Transcript {
		t.Error("transcription started beside the source's own captions")
		return nil
	}
	s.caption = s.fetchCaption()
	if burn := s.transcription(t.Context(), inspection.Facts{}, media.Program{}); burn != nil {
		t.Errorf("burn = %v, want none", burn)
	}
}

func TestBrokenPreferredCaptionTriesTheNextLanguage(t *testing.T) {
	s := captionedAttempt(
		t,
		media.Capabilities{
			Formats: []media.FormatSupport{
				{Transport: media.TransportMP4, Captions: []media.CaptionFormat{media.CaptionVTT}},
			},
		},
		[]string{"en", "fr"},
	)
	s.attempt.Rendition.Captions = append(s.attempt.Rendition.Captions, source.Caption{
		URL: &url.URL{Scheme: "http", Host: "origin.test", Path: "/subs/fr.vtt"}, Language: "fr",
	})
	s.Captions.Client = textPages{
		"/subs/en.vtt": "broken captions",
		"/subs/fr.vtt": "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nbonjour\n",
	}
	t.Cleanup(func() { _ = s.scope.Release() })
	s.caption = s.fetchCaption()
	shown := s.shownCaptions()
	if len(shown) != 1 || shown[0].Language != "fr" {
		t.Fatalf("shown = %+v, want the working French track", shown)
	}
}

func TestUnusableSourceCaptionsSelectTheTranscriptionPipeline(t *testing.T) {
	s := captionedAttempt(t, outputtest.ChromecastLike(media.MP4), []string{"en"})
	s.attempt.Program = programFromStream(t, handoffStream())
	s.subtitles = func(context.Context) Transcript { return nil }
	if got := s.compose(); got != compose.ReadOnce {
		t.Fatalf("missing source captions selected %s", got)
	}
	s.capabilities.Formats[0].Captions = []media.CaptionFormat{media.CaptionVTT}
	s.caption = &fetchedCaption{language: "en", format: media.CaptionVTT}
	if got := s.compose(); got != compose.Handoff {
		t.Fatalf("usable source captions selected %s", got)
	}
}

func TestRequestedSubtitlesWithoutPublishedTracksNeedPCM(t *testing.T) {
	s := captionedAttempt(t, outputtest.ChromecastLike(media.MP4), []string{"en"})
	s.attempt.Program = programFromStream(t, handoffStream())
	s.attempt.Rendition.Captions = nil
	s.subtitles = func(context.Context) Transcript { return nil }
	if got := s.compose(); got != compose.ReadOnce {
		t.Fatalf("requested transcription selected %s without PCM", got)
	}
	// The same source can be handed off when subtitles were disabled.
	s.Captions = nil
	s.subtitles = nil
	if got := s.compose(); got != compose.Handoff {
		t.Fatalf("disabled subtitles selected %s", got)
	}
}

func TestSourceSidecarPinsCompatiblePlaybackEnvelopes(t *testing.T) {
	caps := outputtest.ChromecastLike(media.MP4)
	// The direct source uses MP4, but only the HLS envelope accepts WebVTT.
	caps.Formats[0].Captions = nil
	hls := caps.Formats[0]
	hls.Transport = media.TransportHLS
	hls.Captions = []media.CaptionFormat{media.CaptionVTT}
	caps.Formats = append(caps.Formats, hls)
	s := captionedAttempt(t, caps, []string{"en"})
	s.attempt.Program = programFromStream(t, handoffStream())
	t.Cleanup(func() { _ = s.scope.Release() })
	if got := s.compose(); got != compose.Handoff {
		t.Fatalf("uncaptioned control = %s, want handoff", got)
	}
	if s.caption = s.fetchCaption(); s.caption == nil {
		t.Fatal("source caption not selected")
	}
	selected := s.playbackCapabilities()
	if len(selected.Formats) != 1 || selected.Formats[0].Transport != media.TransportHLS {
		t.Fatalf("caption support crossed envelopes: %+v", selected.Formats)
	}
	if got := s.compose(); got == compose.Handoff {
		t.Fatal("MP4 handed off with captions advertised only for HLS")
	}
	if len(s.capabilities.Formats) != 2 {
		t.Fatal("selection mutated receiver capability snapshot")
	}
}

type captionPlayback struct {
	fakeDevice
	shown []media.Caption
	wait  func(context.Context) error
}

func (d *captionPlayback) Play(_ context.Context, p playback.Request) error {
	d.shown = p.Captions
	return nil
}

func (d *captionPlayback) AwaitEnd(ctx context.Context) error { return d.wait(ctx) }

func TestHandoffKeepsCaptionsAvailableUntilPlaybackEnds(t *testing.T) {
	caps := outputtest.ChromecastLike(media.MP4)
	caps.Formats[0].Captions = []media.CaptionFormat{media.CaptionVTT}
	s := captionedAttempt(t, caps, []string{"en"})
	listener := &pipeListener{connections: make(chan net.Conn), done: make(chan struct{})}
	s.Publisher = listener
	transport := &http.Transport{DialContext: listener.dial, DisableKeepAlives: true}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport}
	d := &captionPlayback{caps: caps}
	waited := false
	d.wait = func(ctx context.Context) error {
		waited = true
		if len(d.shown) != 1 {
			return errors.New("caption missing from LOAD")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.shown[0].URL.String(), nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		if !strings.Contains(string(body), "hello") {
			return errors.New("caption content missing")
		}
		return nil
	}
	s.attempt.Program = programFromStream(t, handoffStream())
	c := Cast{Machinery: s.Machinery, Device: d, Publisher: s.Publisher, Captions: s.Captions}
	result := c.Run(t.Context(), s.attempt)
	if result.Err != nil || !waited {
		t.Fatalf("playback ended: %v, awaited=%v", result.Err, waited)
	}
	resp, err := client.Get(d.shown[0].URL.String())
	if err == nil {
		resp.Body.Close()
		t.Fatal("caption listener leaked after playback")
	}
}

// pipeListener exercises the real HTTP serving lifecycle without binding a port.
type pipeListener struct {
	connections chan net.Conn
	done        chan struct{}
	once        sync.Once
}

func (l *pipeListener) Publish(ctx context.Context, h http.Handler) (output.Publication, error) {
	return testhttp.Publish(ctx, l, h), nil
}
func (l *pipeListener) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1} }
func (l *pipeListener) Close() error   { l.once.Do(func() { close(l.done) }); return nil }
func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.connections:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}
func (l *pipeListener) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case l.connections <- server:
		return client, nil
	case <-l.done:
		client.Close()
		server.Close()
		return nil, net.ErrClosed
	case <-ctx.Done():
		client.Close()
		server.Close()
		return nil, ctx.Err()
	}
}

func TestHandoffPropagatesPlaybackFailureAndCancellation(t *testing.T) {
	failed := errors.New("receiver decoder failed")
	for _, ending := range []error{failed, context.Canceled} {
		d := &captionPlayback{caps: outputtest.ChromecastLike(media.MP4)}
		d.wait = func(context.Context) error { return ending }
		got := Cast{Device: d}.Run(t.Context(), recovery.Attempt{Program: programFromStream(t, handoffStream())})
		if !errors.Is(got.Err, ending) {
			t.Fatalf("got %v, want %v", got.Err, ending)
		}
	}
}
