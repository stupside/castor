package expect

import (
	"fmt"

	"github.com/stupside/castor/e2e/judge"
)

// Passthrough holds that the receiver was handed a URL on the origin and fetched it itself: of a ladder one rendition, never the master a device would pick from.
type Passthrough struct{}

func (Passthrough) Name() string { return "passthrough" }

func (Passthrough) Judge(e judge.Evidence) []string {
	if len(e.Origin.Stream.Heights) > 1 && e.Received.URL == e.Origin.URL {
		return []string{fmt.Sprintf("handed %s, the source's own entry, want one rendition of its ladder", e.Received.URL)}
	}
	return judge.FailIf(!e.HandedOrigin() || !e.ReceiverFetchedOrigin(),
		fmt.Sprintf("handed %s, want a URL on the origin fetched by the receiver itself", e.Received.URL))
}
