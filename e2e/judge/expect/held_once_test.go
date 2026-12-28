package expect

import (
	"testing"

	"github.com/stupside/castor/e2e/judge"
	"github.com/stupside/castor/e2e/receiver"
)

func TestHeldOnceWantsAHoldAndASingleHandOff(t *testing.T) {
	for _, tc := range []struct {
		name            string
		holds, handOffs int
		violations      int
	}{
		{"held, handed over once", 1, 1, 0},
		{"never held", 0, 1, 1},
		{"held, then pointed at another stream", 1, 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := judge.Evidence{Received: receiver.Received{Holds: tc.holds, HandOffs: tc.handOffs}}
			if got := (HeldOnce{}).Judge(e); len(got) != tc.violations {
				t.Errorf("violations %v, want %d", got, tc.violations)
			}
		})
	}
}
