package execute

import (
	"context"
	"encoding/binary"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/output/outputtest"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/subtitle"
)

// beeps finds where a beep begins in 16 kHz mono PCM, one 20 ms window at a time.
type beeps struct {
	seen int64
	loud bool
}

func (b *beeps) feed(window []byte) (at float64, began bool) {
	var sum float64
	for i := 0; i < len(window); i += 2 {
		s := float64(int16(binary.LittleEndian.Uint16(window[i:])))
		sum += s * s
	}
	loud := math.Sqrt(sum/float64(len(window)/2)) > 3000
	at, began = float64(b.seen)/16000, loud && !b.loud
	b.loud = loud
	b.seen += int64(len(window) / 2)
	return at, began
}

const beepWindow = 640

// beepTranscript is a transcription that calls each beep it hears in the sound a word.
type beepTranscript struct{ fakeTranscript }

func (t *beepTranscript) Run(_ context.Context, pcm io.ReadCloser) {
	defer t.cues.Close()
	if pcm == nil {
		return
	}
	defer pcm.Close()
	var heard beeps
	window := make([]byte, beepWindow)
	for {
		if _, err := io.ReadFull(pcm, window); err != nil {
			return
		}
		at, began := heard.feed(window)
		settled := float64(heard.seen) / 16000
		switch {
		case began:
			t.cues.Commit([]subtitle.Word{{Start: at, End: at + 0.9, Text: "beep"}}, settled)
		case heard.seen%16000 == 0:
			t.cues.Commit(nil, settled)
		}
	}
}

// A caption lands on the sound it was heard in, whether the read began at the start of the source, on a keyframe, or between two.
func TestGeneratedCaptionsStayOnTheirSoundWhereverTheReadResumes(t *testing.T) {
	ffmpegPath, ffprobePath := requireFFmpegTools(t)
	// A beep of a second at 3, 11 and 19 s, in a source with a keyframe every 4 s.
	source := filepath.Join(t.TempDir(), "beeps.mp4")
	generate := exec.Command(ffmpegPath, "-y", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25",
		"-f", "lavfi", "-i", `aevalsrc=0.5*sin(2*PI*1000*t)*lt(mod(t+5\,8)\,1):s=44100`, "-t", "24",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-profile:v", "baseline", "-g", "100", "-keyint_min", "100",
		"-sc_threshold", "0",
		"-c:a", "aac", "-ac", "2", "-movflags", "+faststart", source)
	if out, err := generate.CombinedOutput(); err != nil {
		t.Fatalf("generating the source: %v\n%s", err, out)
	}
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, source)
	}))
	t.Cleanup(origin.Close)

	for _, resumed := range []time.Duration{0, 4 * time.Second, 6 * time.Second} {
		t.Run(resumed.String(), func(t *testing.T) {
			program := programFromStream(
				t,
				fixtureOrigin{server: origin, path: "/movie.mp4", contentType: media.MP4}.stream(),
			)
			program.Start = resumed
			c := realCast(&fakeDevice{}, ffmpegPath, ffprobePath)
			c.Transcription = subtitling(&beepTranscript{})
			s := readingAttempt(t, c, recovery.Attempt{
				Program: program,
				Fetch:   sourceFetchPlan(t, program, testReadDeadline),
			})
			buf, err := s.read(t.TempDir(), program)
			if err != nil {
				t.Fatal(err)
			}
			s.FFmpegPath = ffmpegPath
			s.Publisher = outputtest.Loopback{}
			s.capabilities = outputtest.ChromecastLike(media.HLS, media.MP4)
			s.capabilities.Formats[0].Transport = media.TransportHLSWebVTT
			f := feed{buffered: buf}
			opts, err := s.encode(f, nil)
			if err != nil {
				t.Fatal(err)
			}
			d, err := s.produce(t.TempDir(), f, opts, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := awaitArtifact(t.Context(), d); err != nil {
				t.Fatalf("%v: %v", err, d.output.Evidence())
			}
			heard := beepsInServedSound(t, d.URL(), ffmpegPath, ffprobePath)
			shown := captionStarts(t, d.URL())
			if len(heard) == 0 || len(shown) != len(heard) {
				t.Fatalf(
					"%d beeps in the sound served from %v, %d captions: %.2f and %.2f", len(heard), resumed, len(shown),
					heard, shown,
				)
			}
			for i := range heard {
				if late := shown[i] - heard[i]; math.Abs(late) > 0.5 {
					t.Errorf(
						"the caption of the beep at %.2fs shows at %.2fs, %+.2fs from it", heard[i], shown[i], late,
					)
				}
			}
		})
	}
}

// servedFiles is every file the HLS delivery at base lists, its init section first, once the delivery has ended.
func servedFiles(t *testing.T, base *url.URL) (names []string) {
	t.Helper()
	var playlist string
	for range 120 {
		for line := range strings.Lines(getCaptionArtifact(t, t.Context(), base)) {
			if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
				playlist = getCaptionArtifact(t, t.Context(), base.ResolveReference(&url.URL{Path: line}))
			}
		}
		if strings.Contains(playlist, "#EXT-X-ENDLIST") {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if init := regexp.MustCompile(`#EXT-X-MAP:URI="([^"]+)"`).FindStringSubmatch(playlist); init != nil {
		names = append(names, init[1])
	}
	for line := range strings.Lines(playlist) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			names = append(names, line)
		}
	}
	return names
}

// beepsInServedSound is where each beep begins in the sound the delivery at base serves, on the clock the device plays it by.
func beepsInServedSound(t *testing.T, base *url.URL, ffmpegPath, ffprobePath string) (at []float64) {
	t.Helper()
	var served []byte
	for _, name := range servedFiles(t, base) {
		resp, err := http.Get(base.ResolveReference(&url.URL{Path: name}).String())
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		served = append(served, body...)
	}
	file := filepath.Join(t.TempDir(), "served.mp4")
	if err := os.WriteFile(file, served, 0o600); err != nil {
		t.Fatal(err)
	}
	start, err := exec.Command(
		ffprobePath, "-v", "error", "-select_streams", "a:0", "-show_entries", "stream=start_time", "-of", "csv=p=0",
		file,
	).Output()
	if err != nil {
		t.Fatal(err)
	}
	soundStart, _ := strconv.ParseFloat(strings.TrimSpace(string(start)), 64)
	pcm, err := exec.Command(
		ffmpegPath, "-v", "error", "-i", file, "-vn", "-ac", "1", "-ar", "16000", "-f", "s16le", "-",
	).Output()
	if err != nil {
		t.Fatal(err)
	}
	var heard beeps
	for i := 0; i+beepWindow <= len(pcm); i += beepWindow {
		// A beep already sounding when the served sound begins did not begin there.
		if offset, began := heard.feed(pcm[i : i+beepWindow]); began && offset > 0.05 {
			at = append(at, soundStart+offset)
		}
	}
	return at
}

// captionStarts is where each caption of the delivery at base begins on the clock its X-TIMESTAMP-MAP names.
func captionStarts(t *testing.T, base *url.URL) (at []float64) {
	t.Helper()
	mapped, cue := regexp.MustCompile(`MPEGTS:(\d+)`), regexp.MustCompile(`(\d\d):(\d\d):(\d\d)\.(\d\d\d) -->`)
	for line := range strings.Lines(getCaptionArtifact(
		t,
		t.Context(),
		base.ResolveReference(&url.URL{Path: "captions.m3u8"}),
	)) {
		if line = strings.TrimSpace(line); line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		vtt := getCaptionArtifact(t, t.Context(), base.ResolveReference(&url.URL{Path: line}))
		m := mapped.FindStringSubmatch(vtt)
		if m == nil {
			continue
		}
		ticks, _ := strconv.ParseFloat(m[1], 64)
		for _, c := range cue.FindAllStringSubmatch(vtt, -1) {
			h, _ := strconv.Atoi(c[1])
			min, _ := strconv.Atoi(c[2])
			sec, _ := strconv.Atoi(c[3])
			ms, _ := strconv.Atoi(c[4])
			at = append(at, ticks/90000+float64(h*3600+min*60+sec)+float64(ms)/1000)
		}
	}
	slices.Sort(at)
	return at
}
