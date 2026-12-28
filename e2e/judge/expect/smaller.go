package expect

import (
	"fmt"

	"github.com/stupside/castor/e2e/judge"
)

// Smaller holds that the picture ended below the source's height, as castor makes one lighter for a link that takes less.
type Smaller struct{}

func (Smaller) Name() string { return "smaller" }

func (Smaller) Judge(e judge.Evidence) []string {
	last, source := e.Received.Played.Last, e.Origin.Stream.Height()
	// A tape with no picture measures 0.
	return judge.FailIf(last == 0 ||
		last >= source, fmt.Sprintf(
		"the picture ended %dp, want castor to have made it smaller than the source's %dp", last, source,
	))
}
