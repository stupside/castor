package mpegts

import (
	"bytes"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
)

// a second of pictures to a keyframe, as ffmpeg muxes them: what the index must read in a real stream.
func ffmpegStream(t *testing.T) []byte {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg to make a stream with")
	}
	file := filepath.Join(t.TempDir(), "in.ts")
	out, err := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc=size=160x120:rate=25", "-f", "lavfi", "-i", "sine=frequency=440",
		"-t", "6", "-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-keyint_min", "25", "-sc_threshold", "0",
		"-pix_fmt", "yuv420p", "-c:a", "aac", "-f", "mpegts", file).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestACutInARealStreamStartsAReaderAtAKeyframeAtItsTime(t *testing.T) {
	data := ffmpegStream(t)
	x := splice.NewIndex(Framing{}.Scanner())
	for rest := data; len(rest) > 0; {
		n := min(len(rest), 4096)
		_, _ = x.Write(rest[:n])
		rest = rest[n:]
	}
	var cuts []splice.Cut
	for at := int64(0); ; {
		cut, ok := x.After(at)
		if !ok {
			break
		}
		cuts = append(cuts, cut)
		at = cut.Offset + 1
	}
	if len(cuts) < 5 {
		t.Fatalf("listed %d cuts in 6 seconds of one-second keyframes, want at least 5", len(cuts))
	}
	for i := 1; i < len(cuts); i++ {
		if gap := (cuts[i].PTS - cuts[i-1].PTS).Seconds(); math.Abs(gap-1) > 0.05 {
			t.Errorf("cuts %d and %d are %.2fs apart, want 1s", i-1, i, gap)
		}
	}

	// A reader given the tables and the bytes from a cut finds a picture it can decode at the cut's time.
	cut := cuts[3]
	tail := filepath.Join(t.TempDir(), "tail.ts")
	if err := os.WriteFile(tail, bytes.Join([][]byte{cut.Tables, data[cut.Offset:]}, nil), 0o600); err != nil {
		t.Fatal(err)
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("no ffprobe to read the tail with")
	}
	out, err := exec.Command(ffprobe, "-v", "error", "-select_streams", "v", "-show_entries", "packet=pts_time,flags",
		"-read_intervals", "%+#1", "-of", "csv=p=0", tail).Output()
	if err != nil {
		t.Fatalf("ffprobe: %v", err)
	}
	fields := strings.Split(strings.TrimSpace(string(out)), ",")
	if len(fields) < 2 || !strings.HasPrefix(fields[1], "K") {
		t.Fatalf("the first packet at the cut is %q, want a keyframe", out)
	}
	if pts, _ := strconv.ParseFloat(fields[0], 64); math.Abs(pts-cut.PTS.Seconds()) > 0.001 {
		t.Errorf("the first picture at the cut is at %.3fs, the index said %s", pts, cut.PTS.Round(time.Millisecond))
	}
}

func TestTheSoundOfEveryCodecCopiedIntoAStreamIsIndexed(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg to make a stream with")
	}
	for _, encoder := range []string{"aac", "libmp3lame", "ac3", "eac3", "libopus", "dca", "truehd"} {
		t.Run(encoder, func(t *testing.T) {
			data, err := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error",
				"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", "1",
				"-c:a", encoder, "-strict", "-2", "-f", "mpegts", "pipe:1").Output()
			if err != nil {
				t.Skipf("this ffmpeg does not encode %s: %v", encoder, err)
			}
			x := splice.NewIndex(Framing{}.Scanner())
			_, _ = x.Write(data)
			if _, ok := x.SoundAfter(0); !ok {
				t.Error("no sound was found in the stream")
			}
		})
	}
}

func TestAPrivateStreamIsNotTakenForSound(t *testing.T) {
	if isSound(privateStream, []byte{0x59, 0x08, 'e', 'n', 'g', 0x10, 0, 1, 0, 1}) {
		t.Error("DVB subtitles were taken for sound")
	}
}

func TestAStreamOfSoundAloneIsCutAtItsFramesAndCounted(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg to make a stream with")
	}
	file := filepath.Join(t.TempDir(), "sound.ts")
	if out, err := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "sine=frequency=440",
		"-t", "6", "-c:a", "aac", "-ac", "2", "-f", "mpegts", file).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	x := splice.NewIndex(Framing{}.Scanner())
	for rest := data; len(rest) > 0; {
		n := min(len(rest), 4096)
		_, _ = x.Write(rest[:n])
		rest = rest[n:]
	}
	if got := x.Extent(); got < 5*time.Second {
		t.Fatalf("a stream of 6 seconds of sound holds %s, want at least 5s", got)
	}
	var cuts []splice.Cut
	for at := int64(0); ; {
		cut, ok := x.After(at)
		if !ok {
			break
		}
		cuts = append(cuts, cut)
		at = cut.Offset + 1
	}
	if len(cuts) < 10 {
		t.Fatalf("listed %d cuts in 6 seconds of sound, want one at each of its frames", len(cuts))
	}

	// A reader given the tables and the bytes from a cut finds sound it can decode at the cut's time.
	cut := cuts[len(cuts)/2]
	tail := filepath.Join(t.TempDir(), "tail.ts")
	if err := os.WriteFile(tail, bytes.Join([][]byte{cut.Tables, data[cut.Offset:]}, nil), 0o600); err != nil {
		t.Fatal(err)
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("no ffprobe to read the tail with")
	}
	out, err := exec.Command(ffprobe, "-v", "error", "-select_streams", "a", "-show_entries", "packet=pts_time",
		"-read_intervals", "%+#1", "-of", "csv=p=0", tail).Output()
	if err != nil {
		t.Fatalf("ffprobe: %v", err)
	}
	if pts, err := strconv.ParseFloat(strings.Split(strings.TrimSpace(string(out)), ",")[0], 64); err != nil ||
		math.Abs(pts-cut.PTS.Seconds()) > 0.001 {
		t.Errorf("the first sound at the cut is at %q, the index said %s", out, cut.PTS.Round(time.Millisecond))
	}
}
