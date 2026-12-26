package cast

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// ParseStart reads a position as a duration (1h12m) or a clock (1:12 is H:MM, 1:12:30 is H:MM:SS); empty is the beginning.
func ParseStart(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	bad := fmt.Errorf("%q is not a position such as 1h12m or 1:12", s)
	if !strings.Contains(s, ":") {
		d, err := time.ParseDuration(s)
		if err != nil || d < 0 {
			return 0, bad
		}
		return d, nil
	}
	parts := strings.Split(s, ":")
	if len(parts) > 3 {
		return 0, bad
	}
	var d time.Duration
	for i, p := range parts {
		unit := [...]time.Duration{time.Hour, time.Minute, time.Second}[i]
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil || i > 0 && n > 59 || n > uint64((math.MaxInt64-d)/unit) {
			return 0, bad
		}
		d += time.Duration(n) * unit
	}
	return d, nil
}
