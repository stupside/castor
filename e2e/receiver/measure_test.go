package receiver

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestSilentToolFailureCannotCertifyTheTape(t *testing.T) {
	failed, err := exec.LookPath("false")
	if err != nil {
		t.Skip("requires a silent failing executable")
	}
	t.Run("decode", func(t *testing.T) {
		errors, _ := decode(t.Context(), failed, filepath.Join(t.TempDir(), "tape"), false)
		if len(errors) == 0 {
			t.Fatal("an unsuccessful decoder certified the tape as clean")
		}
	})
	t.Run("keyframe heights", func(t *testing.T) {
		if _, _, err := keyframeHeights(t.Context(), failed, "tape"); err == nil {
			t.Fatal("an unsuccessful probe certified the picture height")
		}
	})
	t.Run("picture times", func(t *testing.T) {
		if _, _, err := packetTimes(t.Context(), failed, "tape", "v:0"); err == nil {
			t.Fatal("an unsuccessful probe certified uninterrupted playback")
		}
	})
}
