package execute

import (
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/outputtest"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/storage"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source"
	"github.com/stupside/castor/services/mediaserver/internal/subtitle"
)

func TestEncodeTriesNextTransportWhenHostCannotEncodeForFirst(t *testing.T) {
	ffmpegPath, ffprobePath := requireFFmpegTools(t)
	body, err := os.ReadFile(generateFixture(t, ffmpegPath, "fallback.ts", 1,
		[]string{"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-ac", "2", "-shortest", "-f", "mpegts"}))
	if err != nil {
		t.Fatal(err)
	}
	s, buf := bufferedCast(t, ffmpegPath, ffprobePath)
	t.Cleanup(func() { _ = buf.reader.first.spool.Close() })
	if _, err := buf.reader.first.spool.Write(body); err != nil {
		t.Fatal(err)
	}
	buf.reader.first.spool.CloseWrite(nil)
	s.capabilities = media.Capabilities{Formats: []media.FormatSupport{
		{
			Transport: media.TransportHLS,
			Video:     media.VideoSupport{Codec: media.CodecHEVC},
			Audio:     media.AudioSupport{Codec: media.CodecAAC, MaxChannels: 2},
		},
		{
			Transport: media.TransportMP4,
			Video:     media.VideoSupport{Codec: media.CodecH264},
			Audio:     media.AudioSupport{Codec: media.CodecAAC, MaxChannels: 2},
		},
	}}
	s.Encoders = nil
	opts, err := s.encode(feed{buffered: buf}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if opts.Format.ContentType != media.MP4 || opts.Video.Name() != "copy" || opts.Audio.Name() != "copy" {
		t.Fatalf(
			"fallback envelope = %s, video=%s audio=%s", opts.Format.ContentType, opts.Video.Name(), opts.Audio.Name(),
		)
	}
}

// TestTheBurnInsCueReachesTheEncodeThatDrawsIt: the cue must be an input before the copy decision.
func TestTheBurnInsCueReachesTheEncodeThatDrawsIt(t *testing.T) {
	ffmpegPath, ffprobePath := requireFFmpegTools(t)

	cuePath := filepath.Join(t.TempDir(), "cue.txt")
	if err := os.WriteFile(cuePath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	s, buf := bufferedCast(t, ffmpegPath, ffprobePath)

	s.capabilities = dlnaLike()
	opts, err := s.encode(feed{buffered: buf}, subtitle.NewCueFile(filepath.Dir(cuePath), &subtitle.Cues{}))
	if err != nil {
		t.Fatalf("building the encode: %v", err)
	}
	cmd, err := encoding.EncodeArgs(opts.EncodeOptions)
	if err != nil {
		t.Fatalf("building the args: %v", err)
	}
	if !slices.ContainsFunc(cmd.Args, func(arg string) bool { return strings.Contains(arg, cuePath) }) {
		t.Errorf("no argument names the cue file the burn-in prepared: %v", cmd.Args)
	}
}

func TestTheBufferedEncodeIsMeasuredFromTheBufferAndNotTheSource(t *testing.T) {
	ffmpegPath, ffprobePath := requireFFmpegTools(t)

	program, err := os.ReadFile(generateFixture(t, ffmpegPath, "buffer.ts", 1,
		[]string{"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-ac", "2", "-shortest", "-f", "mpegts"}))
	if err != nil {
		t.Fatal(err)
	}

	s, buf := bufferedCast(t, ffmpegPath, ffprobePath)
	if _, err := buf.reader.first.spool.Write(program); err != nil {
		t.Fatal(err)
	}
	// A source nothing can measure: nothing is listening on that port.
	s.attempt.Program = programFromStream(t, &source.Stream{
		URL:         &url.URL{Scheme: "http", Host: "127.0.0.1:1", Path: "/gone.mp4"},
		ContentType: media.MP4,
	})

	s.capabilities = dlnaLike()
	opts, err := s.encode(feed{buffered: buf}, nil)
	if err != nil {
		t.Fatalf("building the encode: %v", err)
	}
	if opts.Video.Name() != "copy" || opts.Probe.VideoCodec != media.CodecH264 {
		t.Errorf("video %q from %+v, want a copy decided from the buffer's own h264", opts.Video.Name(), opts.Probe)
	}
}

// bufferedCast is the read-once composition's material for building an encode (empty buffer).
func bufferedCast(t *testing.T, ffmpegPath, ffprobePath string) (*preparation, *buffered) {
	t.Helper()
	sp, err := storage.NewSpool(filepath.Join(t.TempDir(), "spool.ts"))
	if err != nil {
		t.Fatal(err)
	}
	s := readingAttempt(t, realCast(&fakeDevice{}, ffmpegPath, ffprobePath), recovery.Attempt{})
	return s, &buffered{reader: newProgramRead(&pull{spool: sp, done: make(chan struct{})})}
}

func TestALiveCastIsOfferedSegmentedBeforeWhatTheDeviceListsFirst(t *testing.T) {
	for _, tt := range []struct {
		name string
		live bool
		want string
	}{
		{"live", true, media.HLS},
		{"finite", false, media.MP4},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// The device lists MP4 first.
			offered := outputtest.Factory().Selections(outputtest.ChromecastLike(media.MP4, media.HLS), nil, tt.live)
			if len(offered) != 2 || offered[0].Plan.Format().ContentType != tt.want {
				t.Fatalf(
					"offered %d deliveries, the first %v, want 2 and %s first", len(offered),
					offered[0].Plan.Format().ContentType, tt.want,
				)
			}
		})
	}
}
