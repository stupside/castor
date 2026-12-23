package health

import (
	"cmp"
	"slices"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// uptake is what the device takes of the delivery.
type uptake struct {
	// handed is the bytes the device took, and sinceFetch how long since one moved.
	handed     int64
	sinceFetch time.Duration

	// restarted is the first reading after the device asked for the stream from elsewhere, when its new read has made nothing to judge it by.
	restarted bool

	// weight is the bytes one second of this delivery has weighed lately; zero while unmeasured.
	weight float64

	// took is the media the device took: what its link carried, not what the read made.
	took time.Duration

	// intake is the bytes a second the device took over the last intakeSpan.
	intake      float64
	intakeKnown bool
}

// Intake is the rate the device took the cast at, in bits per second, zero where the span was not covered.
func (u uptake) Intake() media.Bitrate {
	if !u.intakeKnown {
		return 0
	}
	return media.Bitrate(u.intake * 8)
}

// uptakeMeter keeps what the device took of its current fetch, and what that held.
type uptakeMeter struct {
	start time.Time
	// began is where in the program the current fetch began, and fetchedAt when its first byte was taken.
	began     time.Duration
	fetchedAt time.Time
	handed    int64

	// intake is the bytes taken over intakeSpan and its later half; the lower outlasts the burst that fills a device's buffer.
	intake, laterIntake media.Trail
	// weights is what the delivery made over the last intakeSpan.
	weights []made
	// curve maps bytes the delivery made to the media they hold.
	curve []made
}

func newUptakeMeter(start time.Time, began time.Duration) uptakeMeter {
	return uptakeMeter{start: start, began: began, intake: media.Trail{Span: intakeSpan}, laterIntake: media.Trail{Span: intakeSpan / 2}}
}

func (t *uptakeMeter) read(m Monitor, now time.Time) uptake {
	var u uptake
	if m.Audience != nil {
		handed, last := m.Audience.Handed()
		// A device that asked for the stream again was handed it afresh, even from where it was.
		if began := m.Audience.Began(); began != t.began || handed < t.handed {
			*t = newUptakeMeter(t.start, began)
			u.restarted = true
		}
		t.handed, u.handed = handed, handed
		if handed > 0 {
			if t.fetchedAt.IsZero() {
				t.fetchedAt = now
			}
			u.intake, u.intakeKnown = t.intakeRate(now, handed)
		}
		// A device that fetched nothing yet is measured from the watch's start, not from the epoch.
		u.sinceFetch = now.Sub(cmp.Or(last, t.start))
	}
	if m.Served != nil {
		u.weight = t.weigh(now, m.Served.Progress())
		u.took = t.mediaAt(u.handed)
		// Samples behind what the device passed are of no further use.
		for len(t.curve) > 1 && t.curve[1].bytes <= u.handed {
			t.curve = t.curve[1:]
		}
	}
	return u
}

// skipHold drops the intake measured so far, as what a held device takes says nothing of its link.
func (t *uptakeMeter) skipHold() {
	t.intake.Reset()
	t.laterIntake.Reset()
}

// rateChanged measures the delivery afresh from byte cut, where its new rate begins.
func (t *uptakeMeter) rateChanged(cut int64) {
	t.skipHold()
	t.weights = nil
	if cut > 0 {
		t.curve = slices.DeleteFunc(t.curve, func(m made) bool { return m.bytes > cut })
	}
}

// made is the media a delivery had made, and its bytes, at one instant.
type made struct {
	at       time.Time
	bytes    int64
	position time.Duration
}

// weigh records what the delivery has made and reports the bytes a second of it weighs over the last intakeSpan.
func (t *uptakeMeter) weigh(now time.Time, progress media.Progress) float64 {
	if progress.Bytes <= 0 || progress.Position <= 0 {
		return 0
	}
	sample := made{at: now, bytes: progress.Bytes, position: progress.Position}
	if n := len(t.curve); n == 0 || t.curve[n-1].bytes < sample.bytes {
		t.curve = append(t.curve, sample)
	}
	t.weights = append(t.weights, sample)
	for len(t.weights) > 1 && now.Sub(t.weights[1].at) >= intakeSpan {
		t.weights = t.weights[1:]
	}
	oldest := t.weights[0]
	if span := sample.position - oldest.position; span >= 2*time.Second {
		return float64(sample.bytes-oldest.bytes) / span.Seconds()
	}
	return float64(sample.bytes) / sample.position.Seconds()
}

// mediaAt is the media a delivery had made by the time it had made bytes, as far as it has been seen to.
func (t *uptakeMeter) mediaAt(bytes int64) time.Duration {
	if bytes <= 0 || len(t.curve) == 0 {
		return 0
	}
	i, found := slices.BinarySearchFunc(t.curve, bytes, func(m made, b int64) int { return cmp.Compare(m.bytes, b) })
	if found {
		return t.curve[i].position
	}
	if i == len(t.curve) {
		return t.curve[i-1].position
	}
	if i == 0 {
		return 0
	}
	lo, hi := t.curve[i-1], t.curve[i]
	share := float64(bytes-lo.bytes) / float64(hi.bytes-lo.bytes)
	return lo.position + time.Duration(share*float64(hi.position-lo.position))
}

// intakeRate records what the device has taken and reports bytes per second, once most of intakeSpan is covered.
func (t *uptakeMeter) intakeRate(now time.Time, handed int64) (float64, bool) {
	t.intake.Add(now, float64(handed))
	t.laterIntake.Add(now, float64(handed))
	rate, known := t.intake.Rate(0.75)
	if !known {
		return 0, false
	}
	if later, known := t.laterIntake.Rate(0); known {
		rate = min(rate, later)
	}
	return rate, true
}
