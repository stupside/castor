package expect

import (
	"fmt"
	"slices"

	"github.com/stupside/castor/e2e/judge"
)

// HeldOnce holds that castor paused the device while it waited for the origin, and never handed it another stream.
type HeldOnce struct{}

func (HeldOnce) Name() string { return "held-once" }

func (HeldOnce) Judge(e judge.Evidence) []string {
	return slices.Concat(
		judge.FailIf(e.Received.Holds == 0, "castor never paused the receiver, want it held while castor waits"),
		judge.FailIf(
			e.Received.HandOffs > 1,
			fmt.Sprintf("castor handed the receiver a stream %d times, want once", e.Received.HandOffs),
		),
	)
}
