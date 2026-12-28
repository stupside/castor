package execute

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// speakers are the devices that play sound alone, by the one format each names.
var speakers = map[string]media.Capabilities{
	media.ADTS: {
		Formats: []media.FormatSupport{
			{Transport: media.TransportADTS, Audio: media.AudioSupport{Codec: media.CodecAAC, MaxChannels: 2}},
		},
	},
	media.WAV: {
		Formats: []media.FormatSupport{
			{Transport: media.TransportWAV, Audio: media.AudioSupport{Codec: media.CodecPCM, MaxChannels: 2}},
		},
	},
}

// video is an origin serving seconds of an MP4 with a picture and sound.
func video(t *testing.T, ffmpegPath string, seconds int, codec string) fixtureOrigin {
	t.Helper()
	file := generateFixture(t, ffmpegPath, "video.mp4", seconds, []string{"-c:v", "mpeg4", "-c:a", codec, "-ac", "2"})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, file)
	}))
	t.Cleanup(server.Close)
	return fixtureOrigin{server: server, path: "/video.mp4", contentType: media.MP4}
}

func TestASpeakerIsServedTheSoundOfAVideo(t *testing.T) {
	ffmpegPath, ffprobePath := requireFFmpegTools(t)
	origin := video(t, ffmpegPath, 2, "aac")
	for contentType, want := range map[string]string{media.ADTS: "aac,audio", media.WAV: "pcm_s16le,audio"} {
		t.Run(contentType, func(t *testing.T) {
			dev := &fakeDevice{caps: speakers[contentType], drain: true}
			ctx, cancel := context.WithTimeout(t.Context(), castTimeout)
			defer cancel()
			if err := castOnce(ctx, t, realCast(dev, ffmpegPath, ffprobePath), origin.stream()); err != nil {
				t.Fatalf("casting a video to a speaker: %v", err)
			}
			if served, ok := dev.handed.Stream.(playback.Served); !ok || served.ContentType != contentType {
				t.Errorf("the speaker was handed %#v, want a served %s stream", dev.handed.Stream, contentType)
			}
			got := filepath.Join(t.TempDir(), "served")
			if err := os.WriteFile(got, dev.served, 0o600); err != nil {
				t.Fatal(err)
			}
			probed, err := exec.CommandContext(
				t.Context(), ffprobePath, "-v", "error", "-show_entries", "stream=codec_type,codec_name",
				"-of", "csv=p=0", got,
			).Output()
			if err != nil {
				t.Fatalf("ffprobe of the %d bytes served: %v", len(dev.served), err)
			}
			if streams := strings.Fields(string(probed)); len(streams) != 1 || streams[0] != want {
				t.Errorf("the speaker was served streams %q, want %s alone", streams, want)
			}
		})
	}
}

// signalling is a device that says when it is handed its stream.
type signalling struct {
	*fakeDevice
	once   sync.Once
	played chan struct{}
}

func (d *signalling) Play(ctx context.Context, p playback.Request) error {
	d.once.Do(func() { close(d.played) })
	return d.fakeDevice.Play(ctx, p)
}

func TestASpeakerIsHandedItsStreamWhileTheSourceIsStillRead(t *testing.T) {
	ffmpegPath, ffprobePath := requireFFmpegTools(t)
	// Longer than the read's first burst, so the read cannot have ended.
	origin := video(t, ffmpegPath, 150, "libopus")
	dev := &signalling{fakeDevice: &fakeDevice{caps: speakers[media.ADTS]}, played: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	var failed error
	ran := make(chan struct{})
	go func() { failed = castOnce(ctx, t, realCast(dev, ffmpegPath, ffprobePath), origin.stream()); close(ran) }()
	defer func() { cancel(); <-ran }()
	select {
	case <-dev.played:
	case <-ran:
		t.Fatalf("the cast ended before the speaker was handed anything: %v", failed)
	case <-time.After(20 * time.Second):
		t.Fatal("the speaker was handed nothing in 20s while its sound was being read")
	}
}
