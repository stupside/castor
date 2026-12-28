package outcome

import (
	"fmt"
	"slices"

	"github.com/stupside/castor/e2e/judge"
	"github.com/stupside/castor/e2e/judge/expect"
)

// Aborted is a cast that reached the receiver and then failed, castor exiting with an error rather than serving forever.
type Aborted struct{}

func (Aborted) Name() string { return "aborted" }

func (Aborted) Judge(e judge.Evidence) []string {
	return slices.Concat(
		judge.FailIf(e.CastErr == nil, "castor exited cleanly, want it to fail the cast"),
		judge.FailIf(
			e.Killed,
			"castor never gave up and was killed at the suite's deadline, want it to fail the cast on its own",
		),
		judge.FailIf(!e.Handed, "castor never handed the receiver anything, want it to fail after the hand-off"),
	)
}

// Scope takes only what a cast cut short still answers: how the device was held and handed its stream.
func (Aborted) Scope(_, expectations []judge.Check) ([]judge.Check, error) {
	for _, check := range expectations {
		if _, ok := check.(expect.HeldOnce); !ok {
			return nil, fmt.Errorf(
				"expect: %s cannot be judged on a cast that aborts; drop it or expect outcome plays", check.Name(),
			)
		}
	}
	return expectations, nil
}
