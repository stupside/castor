package encoding

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/codec"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

func TestHDRToneMappingRunsOnFramesAlreadyBounded(t *testing.T) {
	binary, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not on PATH")
	}
	for _, tt := range []struct {
		name, input, want string
		width             int
		height            media.HeightCap
	}{
		{"wide 4K", "3840x1608", "1920x804", 1920, 1080},
		{"portrait", "1080x1920", "608x1080", 1920, 1080},
		{"small source is not upscaled", "960x540", "960x540", 1920, 1080},
		{"height only", "3840x1608", "1920x804", 0, 804},
	} {
		t.Run(tt.name, func(t *testing.T) {
			graph := strings.Join(
				videoFilters(codec.VideoEncode{
					ToneMap:      true,
					MaxWidth:     tt.width,
					MaxHeight:    tt.height,
					MaxFrameRate: 30,
				}),
				",",
			)
			// Observe the pixels entering Hable, not the geometry named in an argv.
			graph = strings.Replace(graph, "tonemap=", "showinfo@mapped,tonemap=", 1) + ",showinfo@output"
			out, err := exec.CommandContext(t.Context(), binary, "-hide_banner",
				"-f", "lavfi", "-i", fmt.Sprintf("testsrc2=size=%s:rate=1:duration=1", tt.input),
				"-vf",
				"format=yuv420p10le,setparams=range=limited:color_primaries=bt2020:color_trc=smpte2084:colorspace=bt2020nc,"+graph,
				"-frames:v", "1", "-f", "null", "-").CombinedOutput()
			if err != nil {
				t.Fatalf("running the HDR chain: %v\n%s", err, out)
			}
			var mapped, output bool
			for line := range strings.SplitSeq(string(out), "\n") {
				mapped = mapped ||
					strings.Contains(line, "showinfo@mapped") && strings.Contains(line, "fmt:gbrpf32le") &&
						strings.Contains(line, "s:"+tt.want+" ")
				output = output ||
					strings.Contains(line, "showinfo@output") && strings.Contains(line, "fmt:yuv420p ") &&
						strings.Contains(line, "s:"+tt.want+" ")
			}
			if !mapped || !output || !strings.Contains(string(out), "color_primaries:bt709 color_trc:bt709") {
				t.Fatalf("want %s linear frames into the tone map and %s BT.709 SDR out\n%s", tt.want, tt.want, out)
			}
		})
	}
}

func TestFrameRateCapPreservesLateFirstFrame(t *testing.T) {
	for _, binary := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Skipf("%s not on PATH", binary)
		}
	}

	// A live join can leave the first frame a second past the input time origin.
	// Capping a second of 30 fps video to 15 fps should still yield one second.
	for _, ext := range []string{"m3u8", "mp4"} {
		t.Run(ext, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "late."+ext)
			args := []string{
				"-v", "error", "-itsoffset", "1",
				"-f", "lavfi", "-i", "testsrc2=size=128x72:rate=30:duration=1",
			}
			args = append(args, videoFilterArgs(codec.Encode(codec.VideoEncode{MaxFrameRate: 15}))...)
			args = append(args, "-c:v", "libx264", output)
			if out, err := exec.CommandContext(t.Context(), "ffmpeg", args...).CombinedOutput(); err != nil {
				t.Fatalf("encode: %v\n%s", err, out)
			}
			out, err := exec.CommandContext(t.Context(), "ffprobe",
				"-v", "error", "-count_packets",
				"-show_entries", "stream=nb_read_packets,avg_frame_rate",
				"-of", "json", output).Output()
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				Streams []struct {
					Packets int    `json:"nb_read_packets,string"`
					Rate    string `json:"avg_frame_rate"`
				}
			}
			if err := json.Unmarshal(out, &result); err != nil {
				t.Fatal(err)
			}
			if len(result.Streams) != 1 || result.Streams[0].Packets != 15 || result.Streams[0].Rate != "15/1" {
				t.Fatalf("want 15 video packets at 15 fps, got %s", out)
			}
		})
	}
}
