package viewer

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestTemporaryLimitEndsEvenDuringASlowRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := limited{rate: 8, burst: 1, lasts: 2 * time.Second}
		stream := v.Pace(strings.NewReader("abcdef"))
		start := time.Now()

		for _, step := range []struct {
			size    int
			elapsed time.Duration
		}{
			{1, 0},
			{1, time.Second},
			{3, 2 * time.Second},
			{1, 2 * time.Second},
		} {
			n, err := stream.Read(make([]byte, step.size))
			if err != nil || n != step.size || time.Since(start) != step.elapsed {
				t.Fatalf(
					"read %d bytes in %s, want %d in %s, err %v", n, time.Since(start), step.size, step.elapsed, err,
				)
			}
		}
	})
}
