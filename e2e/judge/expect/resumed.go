package expect

import (
	"fmt"

	"github.com/stupside/castor/e2e/judge"
	"github.com/stupside/castor/e2e/receiver"
)

// Resumed holds that castor made the viewer's pause by stopping the device, and handed it the stream again only once they resumed.
type Resumed struct{}

func (Resumed) Name() string { return "resumed" }

func (Resumed) Judge(e judge.Evidence) []string {
	resumed := e.Received.Resumed
	remote, ok := e.Viewer.(receiver.Remote)
	if resumed == nil || !ok {
		return []string{"the device was never stopped for a pause and handed its stream again"}
	}
	return judge.FailIf(resumed.Stopped < remote.Pauses(),
		fmt.Sprintf(
			"the device was handed its stream %v after it was stopped, want it left alone for the viewer's %v pause",
			resumed.Stopped, remote.Pauses(),
		))
}
