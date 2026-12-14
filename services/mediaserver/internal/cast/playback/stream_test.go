package playback

import (
	"testing"
	"time"
)

func TestProgressiveTimeSeekRequiresBothSupportAndDuration(t *testing.T) {
	for _, tt := range []struct {
		name      string
		timeline  Timeline
		supported bool
		want      bool
	}{
		{"live", Live(), true, false},
		{"unknown duration", Timeline{}, true, false},
		{"no time seek support", Finite(time.Hour), false, false},
		{"seekable", Finite(time.Hour), true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := Progressive("video/example", tt.timeline, tt.supported)
			if s.TimeSeek() != tt.want {
				t.Errorf("time seek = %t, want %t", s.TimeSeek(), tt.want)
			}
		})
	}
}
