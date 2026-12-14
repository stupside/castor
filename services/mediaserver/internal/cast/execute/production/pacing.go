package production

import (
	"cmp"
	"sync"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/media"
)

const (
	// LeadWindow bounds how far ahead of playback an encoder may run.
	LeadWindow = 10 * time.Second
	MinLead    = 2 << 20
	// CutMargin leaves room to stop the running encoder at the selected cut.
	CutMargin = 256 << 10
)

// Lead estimates intake over a trailing window for one encoder chain.
type Lead struct {
	mu      sync.Mutex
	sampled time.Time
	intake  media.Trail
}

// Allowance caps buffered bytes at the slower of production and consumption.
func (l *Lead) Allowance(made media.Progress, from time.Duration, handed int64) int64 {
	span := made.Position - from
	if span <= 0 || made.Bytes <= 0 {
		return MinLead
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if now := time.Now(); now.Sub(l.sampled) >= 250*time.Millisecond {
		l.sampled = now
		l.intake.Span = LeadWindow
		l.intake.Add(now, float64(handed))
	}

	rate := float64(made.Bytes) / span.Seconds()
	if intake, known := l.intake.Rate(0.5); known {
		rate = min(rate, intake)
	}
	return max(MinLead, int64(rate*LeadWindow.Seconds()))
}

// Warmup estimates encoder startup time across successive switches.
type Warmup struct {
	mu   sync.Mutex
	took time.Duration
}

func (w *Warmup) Observe(elapsed time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.took = max(elapsed, (w.took+elapsed)/2)
}

// Margin leaves enough input for the new encoder to warm up. Each missed
// cut moves the next attempt four times farther ahead.
func (w *Warmup) Margin(read media.Progress, attempt int) int64 {
	w.mu.Lock()
	took := cmp.Or(w.took, 2*time.Second)
	w.mu.Unlock()

	rate := int64(MinLead / 2)
	if read.Position > 0 && read.Bytes > 0 {
		rate = int64(float64(read.Bytes) / read.Position.Seconds())
	}
	return max(CutMargin, int64(took.Seconds()*1.5*float64(rate))) << (2 * attempt)
}
