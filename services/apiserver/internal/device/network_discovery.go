package device

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
)

// NetworkDiscovery finds devices through Castor's protocol families; one that failed hides no other's devices.
func NetworkDiscovery(families []Family) Discovery {
	return func(ctx context.Context) ([]Info, error) {
		found := make([][]Info, len(families))
		failures := make([]error, len(families))
		var wg sync.WaitGroup
		for i, family := range families {
			wg.Go(func() {
				var err error
				if found[i], err = family.Discover(ctx); err != nil {
					failures[i] = fmt.Errorf("%s: %w", family.Type(), err)
				}
			})
		}
		wg.Wait()
		if len(families) > 0 && !slices.Contains(failures, nil) {
			return nil, errors.Join(failures...)
		}
		for _, err := range failures {
			if err != nil {
				slog.WarnContext(ctx, "discovering devices", "error", err)
			}
		}
		return slices.Concat(found...), nil
	}
}
