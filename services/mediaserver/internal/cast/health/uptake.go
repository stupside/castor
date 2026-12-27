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

	// waiting is the media made for the device that it has not taken.
	waiting time.Duration

	// intake is the bytes a second the device took over the last intakeSpan.
	intake      float64
	intakeKnown bool
	// fetching is a device that never went falterSpan without taking a byte over the last intakeSpan.
	fetching bool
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
	fetch Fetch

	// intake is the bytes taken over intakeSpan and its later half; the lower outlasts the burst that fills a device's buffer.
	intake, laterIntake media.Trail
	// idled is when the device was last seen to have taken nothing for falterSpan, and hiccuped for hiccup.
	idled, hiccuped time.Time
	// weights is what the delivery made over the last intakeSpan.
	weights []made
	// curve maps bytes the delivery made to the media they hold.
	curve []made
}

func newUptakeMeter(start time.Time) uptakeMeter {
	return uptakeMeter{start: start, intake: media.Trail{Span: intakeSpan}, laterIntake: media.Trail{Span: intakeSpan / 2}}
}

// A replay changes the receiver's pace but bytes still map to the same media.
func (t *uptakeMeter) restart(f Fetch) {
	t.skipHold()
	if f.Buffer != t.fetch.Buffer {
		t.weights, t.curve = nil, nil
	}
	t.fetch = f
}

func (t *uptakeMeter) read(m Monitor, now time.Time) uptake {
	var u uptake
	if m.Audience != nil {
		x := m.Audience.Transfer()
		if x.Fetch != t.fetch {
			t.restart(x.Fetch)
			u.restarted = true
		}
		u.handed = x.Bytes
		if x.Bytes > 0 {
			since := now.Sub(x.Last)
			if since >= hiccup {
				t.hiccuped = now
			}
			if since >= falterSpan {
				t.idled = now
			}
			u.intake, u.intakeKnown = t.intakeRate(now, x.Bytes)
		}
		u.fetching = now.Sub(t.idled) >= intakeSpan
		u.sinceFetch = now.Sub(cmp.Or(x.Last, t.start))
	}
	if m.Served != nil {
		served := m.Served.Progress()
		u.weight = t.weigh(now, served)
		u.took = max(t.fetch.Began, t.mediaAt(u.handed))
		u.waiting = served.Position - u.took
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
		// What was made past the cut is gone, and what replaces it weighs another rate from there.
		at := made{bytes: cut, position: t.mediaAt(cut)}
		t.curve = append(slices.DeleteFunc(t.curve, func(m made) bool { return m.bytes >= cut }), at)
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
	origin := t.fetch.Buffer.Began
	if progress.Bytes <= 0 || progress.Position <= origin {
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
	// A seek resets the byte count, but positions stay on the cast's clock.
	return float64(sample.bytes) / (sample.position - origin).Seconds()
}

// mediaAt is the media a delivery had made by the time it had made bytes, as far as it has been seen to.
func (t *uptakeMeter) mediaAt(bytes int64) time.Duration {
	if bytes <= 0 || len(t.curve) == 0 {
		return t.fetch.Began
	}
	i, found := slices.BinarySearchFunc(t.curve, bytes, func(m made, b int64) int { return cmp.Compare(m.bytes, b) })
	if found {
		return t.curve[i].position
	}
	if i == len(t.curve) {
		return t.curve[i-1].position
	}
	lo, hi := made{position: t.fetch.Buffer.Began}, t.curve[i]
	if i > 0 {
		lo = t.curve[i-1]
	}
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
	if later, known := t.laterIntake.Rate(0); known && now.Sub(t.hiccuped) >= t.laterIntake.Span {
		rate = min(rate, later)
	}
	return rate, true
}
