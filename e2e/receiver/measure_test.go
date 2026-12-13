package receiver

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"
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

func TestLiveDurationExcludesRetainedTimestamps(t *testing.T) {
	m := Measured{
		Duration:   20015 * time.Millisecond,
		VideoStart: 2 * time.Second, VideoEnd: 20 * time.Second,
		AudioStart: 2 * time.Second, AudioEnd: 20015 * time.Millisecond,
		AudioPackets: 850,
	}
	if got := m.liveDuration(); got != 18015*time.Millisecond {
		t.Errorf("live recording lasted %v, want 18.015s", got)
	}
	m.AudioPackets = 0
	if got := m.liveDuration(); got != 18*time.Second {
		t.Errorf("silent recording lasted %v, want 18s", got)
	}
}
