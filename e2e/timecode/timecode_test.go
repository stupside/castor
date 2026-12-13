package timecode

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestTimecodeSurvivesScalingAndClockReset(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("requires ffmpeg")
	}
	for _, tc := range []struct {
		name   string
		filter string
		want   time.Duration
	}{
		{"start", Filter(0), 0},
		{"late", Filter(0) + ",trim=start=6.5,setpts=PTS-STARTPTS", 6500 * time.Millisecond},
		{"replacement", Filter(9), 9 * time.Second},
		{"unmarked", "null", -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tape := filepath.Join(t.TempDir(), "tape.mp4")
			cmd := exec.CommandContext(t.Context(), ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc=size=640x360:rate=15:duration=7",
				"-vf", tc.filter+",scale=426:240", "-frames:v", "2", "-c:v", "libx264", "-pix_fmt", "yuv420p", tape)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("encoding fixture: %v %s", err, out)
			}
			got, err := Read(t.Context(), ffmpeg, tape)
			if tc.want < 0 {
				if err == nil {
					t.Fatalf("read %v from unmarked tape", got)
				}
				return
			}
			if err != nil || got.First != tc.want {
				t.Fatalf("got %v, %v, want %v", got, err, tc.want)
			}
		})
	}
}

func TestCutSurvivesRewritingTimestamps(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("requires ffmpeg")
	}
	// Cut out the middle second, then make the output timestamps continuous.
	tape := filepath.Join(t.TempDir(), "cut.mp4")
	filter := Filter(0) + ",select='lt(t,1)+gte(t,2)',setpts=N/(15*TB)"
	cmd := exec.CommandContext(t.Context(), ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc=size=320x180:rate=15:duration=3",
		"-vf", filter, "-c:v", "libx264", "-pix_fmt", "yuv420p", tape)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("encoding fixture: %v %s", err, out)
	}
	got, err := Read(t.Context(), ffmpeg, tape)
	if err != nil {
		t.Fatal(err)
	}
	want := Span{First: 0, Last: 2750 * time.Millisecond, MaxStep: 1250 * time.Millisecond}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
