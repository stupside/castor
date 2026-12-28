package ffmpeg

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

func TestSilentFailuresAreCaughtOnAnyLine(t *testing.T) {
	for _, marker := range []string{
		"[mpegts @ 0x1] AAC bitstream not in ADTS format and extradata missing",
		"[mp4 @ 0x2] Malformed AAC bitstream detected: use the audio bitstream filter 'aac_adtstoasc' to fix it",
	} {
		t.Run(marker, func(t *testing.T) {
			// The marker never enters the bounded tail of complaints and must still be remembered.
			lines := []string{marker}
			for i := range stderrTailCapacity * 2 {
				lines = append(lines, fmt.Sprintf("[warning] late packet %d", i))
			}
			tail, markers := drainLines(t, lines...)
			if markers.failure() == nil {
				t.Error("the marker was forgotten once it left the tail")
			}
			if got := tail.snapshot(); len(got) != stderrTailCapacity || slices.Contains(got, marker) {
				t.Errorf("the tail holds %d lines, want the last %d", len(got), stderrTailCapacity)
			}
		})
	}

	t.Run("a clean transcript reports nothing", func(t *testing.T) {
		if _, markers := drainLines(
			t, "Input #0, mpegts, from 'pipe:0':", "frame=  250 fps=0.0",
		); markers.failure() != nil {
			t.Errorf("clean run reported %v", markers.failure())
		}
	})
}

func TestDemuxIOErrorMarksReadIncomplete(t *testing.T) {
	line := "[in#0/hls @ 0x710c28140] [error] Error during demuxing: Input/output error"
	_, markers := drainLines(t, line)
	if markers.failure() == nil {
		t.Fatal("the HLS demux error was treated as a clean read")
	}
	if !markers.lostMedia() {
		t.Error("the HLS demux error did not mark the read incomplete")
	}
}

// Each input reconnects on its own, and only from the byte its answer was cut at is nothing missing.
func TestACutAnswerIsLostUntilItsOwnConnectionResumesIt(t *testing.T) {
	const cut = "[http @ 0x1] [error] Stream ends prematurely at 500, should be 1000"
	resumed := func(connection string, at int) string {
		return fmt.Sprintf(
			"[http @ %s] [warning] Will reconnect at %d in 0 second(s), error=Input/output error.", connection, at,
		)
	}
	for _, tt := range []struct {
		name  string
		lines []string
		lost  bool
	}{
		{"never resumed", []string{cut}, true},
		{"resumed", []string{cut, resumed("0x1", 500)}, false},
		{"another connection resumed", []string{cut, resumed("0x2", 500)}, true},
		{"begun again from the start", []string{cut, resumed("0x1", 0)}, true},
		{"every try refused", []string{cut, resumed("0x1", 500), cut, resumed("0x1", 500), cut}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, markers := drainLines(t, tt.lines...)
			if markers.lostMedia() != tt.lost || (markers.failure() != nil) != tt.lost {
				t.Errorf("lost = %t with failure %v, want lost %t", markers.lostMedia(), markers.failure(), tt.lost)
			}
		})
	}
}

// The lines are ffmpeg's own, so what they mean is checked on the real one: an origin hangs up halfway through its first answer.
func TestARealReadOfAnAnswerCutHalfway(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not on PATH")
	}
	for _, extension := range []string{"mp4", "mkv", "ts"} {
		path := filepath.Join(t.TempDir(), "movie."+extension)
		made, err := exec.CommandContext(t.Context(), ffmpegPath, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=15:duration=20",
			"-c:v", "libx264", "-g", "15", "-pix_fmt", "yuv420p", "-movflags", "+faststart", path).CombinedOutput()
		if err != nil {
			t.Fatalf("generating the movie: %v\n%s", err, made)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for name, resumes := range map[string]bool{"resumed": true, "refused": false} {
			t.Run(extension+" "+name, func(t *testing.T) {
				origin := httptest.NewServer(cutHalfway(body, resumes))
				defer origin.Close()
				proc, err := Start(t.Context(), ffmpegPath, Command{Args: []string{
					"-nostdin", "-loglevel", "level+warning", "-reconnect", "1", "-reconnect_streamed", "1",
					"-reconnect_delay_max", "1",
					"-i", origin.URL + "/movie", "-c", "copy", "-f", "mpegts", "pipe:1",
				}}, Options{})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := io.Copy(io.Discard, proc.Stdout); err != nil {
					t.Fatal(err)
				}
				exit := proc.Wait()
				if proc.LostMedia() == resumes || (proc.SilentFailure() == nil) != resumes {
					t.Errorf(
						"lost = %t with failure %v (exit %v), want lost %t\n%q", proc.LostMedia(), proc.SilentFailure(),
						exit, !resumes, proc.Evidence().Lines,
					)
				}
			})
		}
	}
}

// cutHalfway hangs up halfway through an answer from the first byte, and answers from any other only if it resumes.
func cutHalfway(body []byte, resumes bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var from int
		_, _ = fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from)
		if from != 0 && !resumes {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(body)-1, len(body)))
		w.Header().Set("Content-Length", strconv.Itoa(len(body)-from))
		w.WriteHeader(http.StatusPartialContent)
		end := len(body)
		if from == 0 {
			end /= 2
		}
		_, _ = w.Write(body[from:end])
	}
}
