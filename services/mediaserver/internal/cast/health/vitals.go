package health

import (
	"fmt"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/fetch"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// Vitals is one reading of a watched cast, a part for each thing measured.
type Vitals struct {
	production
	burnIn
	uptake
	viewing
	holding
	asking
	// cutOff is a read gone silent, until it and the device both go on: the network they share may be down.
	cutOff bool
}

// burnIn is a cast whose subtitles are transcribed into it: how far that has committed, and whether it finished.
type burnIn struct {
	subtitles bool
	lead      float64
	leadDone  bool
}

// leads is a transcription far enough ahead, or finished.
func (b burnIn) leads() bool { return b.lead >= transcriptionLead.Seconds() || b.leadDone }

// asking is what may be asked of the device's link now.
type asking struct {
	// switchable is a delivery whose rate can change mid-play, and sinceChange how long the rate has stood.
	switchable  bool
	sinceChange time.Duration
	// room is that the cast may weigh more, once its rate has stood for liftWait.
	room     bool
	liftWait time.Duration
	// trying is a heavier rate on trial.
	trying bool
	// climbAfter is how long a cast plays well before a better link is tried, zero for never.
	climbAfter time.Duration
}

// outranked is a cast that has played well for as long as a better link is left alone.
func (h Vitals) outranked() bool {
	return h.climbAfter > 0 && h.played >= h.climbAfter && !h.paused && !h.viewerHeld && !h.trying && !h.ended
}

// WithHead is h with the device's word that it played to at, which places the viewer for a cast no watch kept a reading of.
func (h Vitals) WithHead(at time.Duration) Vitals {
	h.head, h.headKnown, h.playing = at, true, true
	return h
}

// inHand is the media the device took and has not played, by the clock less the time it had nothing to play.
func (h Vitals) inHand() time.Duration { return h.took - h.at() + h.dry }

// choking is a device short of the cast while media waits for it: by its own playhead where it reports one, else by the bytes it took.
func (h Vitals) choking() bool {
	if !h.switchable || h.sinceChange < settle || h.cutOff || h.Position-h.took < highWater {
		return false
	}
	if h.paceKnown {
		return h.pace < stallBelow
	}
	return h.chokingByBytes()
}

// chokingByBytes is a device taking media slower than it plays, with too little in hand to last until a change helps.
func (h Vitals) chokingByBytes() bool {
	if !h.intakeKnown || h.weight <= 0 || h.intake >= chokedBelow*h.weight {
		return false
	}
	if h.trying && h.fetching {
		// A heavier rate on trial shows in what the device takes before its buffer does.
		return true
	}
	return h.runsDry()
}

// runsDry is a device that played out what it took, or will within changeReach at the rate it takes the cast now.
func (h Vitals) runsDry() bool {
	if !h.fetching {
		// It may have stopped asking, which looks like a slow link until it runs dry.
		return h.inHand() <= 0
	}
	short := 1 - h.intake/h.weight
	return h.inHand().Seconds() <= short*changeReach.Seconds()
}

// keepsUp is a device measured to carry the cast as it weighs now.
func (h Vitals) keepsUp() bool {
	if h.cutOff {
		return false
	}
	if h.paceKnown {
		return h.pace >= keepsAbove
	}
	return h.intakeKnown && h.weight > 0 && h.intake >= chokedBelow*h.weight && h.inHand() > 0
}

// roomy is a device that has run well at the rate it is asked for, with room to ask more.
func (h Vitals) roomy() bool {
	return h.switchable && h.room && !h.paused && !h.viewerHeld && h.sinceChange >= h.liftWait && h.keepsUp()
}

// limit is what a cast is made lighter for.
type limit string

const (
	theLink       limit = "the device's link"
	theProduction limit = "what makes the cast"
)

// limitedBy is the production where the device takes everything made for it, else the link.
func (h Vitals) limitedBy() limit {
	if h.waiting < leftWaiting {
		return theProduction
	}
	return theLink
}

// whyNotLifted is why a cast that stood long enough is not asked for a heavier rate.
type whyNotLifted string

const (
	deliveryFixed      whyNotLifted = "the delivery cannot change while the device plays it"
	deviceHeld         whyNotLifted = "the device is held"
	intakeUnmeasured   whyNotLifted = "what the device takes is not measured yet"
	intakeBelowWeight  whyNotLifted = "the device takes less than the cast weighs"
	nothingInHand      whyNotLifted = "the device has played all it took"
	playsBelowRealTime whyNotLifted = "the device plays slower than real time"
	atSourceWeight     whyNotLifted = "the cast already weighs what the source does"
	rateOnTrial        whyNotLifted = "a heavier rate is on trial"
	rateDidNotHold     whyNotLifted = "a heavier rate did not hold lately"
	noRoom             whyNotLifted = "no heavier rate is allowed or known to be carried"
)

// notLifted is why a cast is not asked for more, and the measurement that moves while that holds; the zero value is nothing in the way.
type notLifted struct {
	why    whyNotLifted
	detail string
}

// unlifted is why a cast that stood long enough is not asked for more.
func (h Vitals) unlifted() notLifted {
	switch {
	case !h.switchable:
		return notLifted{why: deliveryFixed}
	case h.paused:
		return notLifted{why: deviceHeld}
	case h.paceKnown:
		return h.unliftedByPace()
	case !h.intakeKnown || h.weight <= 0:
		return notLifted{why: intakeUnmeasured}
	case h.intake < chokedBelow*h.weight:
		return notLifted{why: intakeBelowWeight, detail: fmt.Sprintf("%s of %s", h.Intake(), media.Bitrate(h.weight*8))}
	case h.inHand() <= 0:
		return notLifted{why: nothingInHand}
	case !h.room:
		return notLifted{why: noRoom}
	}
	return notLifted{}
}

func (h Vitals) unliftedByPace() notLifted {
	switch {
	case h.pace < keepsAbove:
		return notLifted{why: playsBelowRealTime, detail: fmt.Sprintf("%.2fx", h.pace)}
	case !h.room:
		return notLifted{why: noRoom}
	}
	return notLifted{}
}

// ahead is the least media the device provably still has to play: what it can fetch, less what it has played.
func (h Vitals) ahead() time.Duration {
	if h.publishedKnown {
		return h.published - h.at()
	}
	return h.Position - h.at()
}

// crawling is a device held for longer than it has played, once it has played long enough for that to be the source and not one outage.
func (h Vitals) crawling() bool { return h.played >= crawlAfter && h.held > h.played }

const (
	// playbackRate is the pace a device plays at.
	playbackRate = 1.0

	// readCushion is the media a read holds before a device is started; a source that falls behind later is met by a pause, not a longer wait.
	readCushion = 15 * time.Second

	// deliverBudget is how long a read may stay under playback pace without landing the cushion before the gate gives the link up.
	deliverBudget = fetch.BackoffMax

	// lowWater is the media left to a device under which the watch holds it; highWater is where it lets it go again.
	lowWater  = 5 * time.Second
	highWater = 20 * time.Second

	// intakeSpan is how far back the rate a device takes the cast at is measured, long enough to ride out reads in bursts.
	intakeSpan = 20 * time.Second

	// falterSpan is how long a paced read brings nothing, or a device takes nothing, before something else than a slow link is in the way.
	falterSpan = 2 * time.Second

	// hiccup is the gap that alone brings half of intakeSpan under chokedBelow.
	hiccup = time.Second

	// leftWaiting is the media a slow link always leaves behind; less is what is in flight from an encoder to its device.
	leftWaiting = time.Second

	// chokedBelow is the share of playback a device must take for its link to count as carrying the cast.
	chokedBelow = 0.9

	// changeReach is how long a lighter rate may take to reach a device, from the measurement that asks for it.
	changeReach = 20 * time.Second

	// pauseBudget is how long a device is held for a read to get ahead again before the cast is given up.
	pauseBudget = 2 * fetch.BackoffMax

	// crawlAfter is how much a device plays before the share of time it was held judges the source.
	crawlAfter = 2 * time.Minute

	// transcriptionLead is how far a burn-in leads before playback starts.
	transcriptionLead = fetch.EncodeBurst + 10*time.Second

	// StallWindow outlasts two reconnect ceilings, so a reconnecting read is never called silent.
	StallWindow = 2*fetch.BackoffMax + 30*time.Second

	// Warmup is how long an encoder castor feeds may make nothing before it has failed.
	Warmup = 10 * time.Second

	// fetchWindow is one reconnect ceiling: a device on the local network needs no longer.
	fetchWindow = fetch.BackoffMax

	// rateSpan is how far back the rate is measured: three segments of the longest common target duration.
	rateSpan = 30 * time.Second

	// minPace is the share of playback under which a producer counts as not growing.
	minPace = 0.5

	// pollInterval is under the producer's report period, so no sample is missed.
	pollInterval = 200 * time.Millisecond

	// reportInterval is how often a watch with nothing to decide says so.
	reportInterval = 5 * time.Second
)
