package health

import (
	"context"
	"log/slog"
	"time"
)

// tracker is one watch's derived state, a meter for each thing measured.
type tracker struct {
	m     Monitor
	start time.Time

	production productionMeter
	uptake     uptakeMeter
	viewing    viewingMeter
	asked      pacing

	// cutOff is the last reading's, and afresh when the device was last measured afresh for it.
	cutOff bool
	afresh time.Time
	// pauseRefused is a device that would not be held, and is not asked again.
	pauseRefused bool
	// A fresh read needs a few seconds to build its playback cushion.
	holdAfter time.Time

	reported time.Time
}

func newTracker(m Monitor) tracker {
	t := tracker{m: m}
	player := t.player()
	t.start = time.Now()
	t.production = newProductionMeter(t.start)
	t.uptake = newUptakeMeter(t.start)
	t.viewing = newViewingMeter(player, t.start)
	if m.Audience == nil {
		// With no audience to say when it began, the device is taken to play from the start.
		t.viewing.fetchedAt = t.start
	}
	t.asked = newPacing(m.MaxBitrate, m.Asked)
	return t
}

func (t *tracker) player() Playback {
	if t.m.Player == nil {
		return Playback{}
	}
	return t.m.Player.Playback()
}

// read takes one reading of every port.
func (t *tracker) read(ctx context.Context) (Vitals, error) {
	player := t.player()
	now := time.Now()
	if held := t.viewing.heldSinceLast(player, now); held > 0 {
		t.asked.idle(held)
		t.uptake.skipHold()
	}

	var h Vitals
	var err error
	if h.production, err = t.production.read(t.m, now); err != nil {
		return h, err
	}
	if l := t.m.Lead; l != nil {
		h.burnIn = burnIn{subtitles: true, lead: l.LatestEnd(), leadDone: l.Done()}
	}
	from := t.uptake.fetch.Began
	h.uptake = t.uptake.read(t.m, now)
	// The device's connection may take longer to come back than the read's.
	h.cutOff = t.m.Switchable && (h.silent || t.cutOff && h.sinceFetch >= falterSpan)
	// A read silent again within settle pauses by habit, which must not keep the device from being measured.
	if t.cutOff && !h.cutOff && now.Sub(t.afresh) >= settle {
		// What the device took and played while the network was down says nothing of its link.
		slog.InfoContext(
			ctx, "the read goes on after it brought nothing, so the device is measured afresh",
			"gate", t.m.Subject,
		)
		t.afresh, h.intakeKnown = now, false
		t.uptake.skipHold()
		t.viewing.trail = newPlayTrail()
	}
	t.cutOff = h.cutOff
	if h.restarted {
		// What was measured before says nothing of the device now.
		slog.InfoContext(
			ctx, "the device asked for the stream from elsewhere",
			"gate", t.m.Subject, "from", from, "to", t.uptake.fetch.Began,
		)
		t.production.restart(now)
		t.holdAfter = now.Add(lowWater)
		t.viewing = newViewingMeter(player, now)
	}
	h.asking = t.asked.asking(now)
	h.switchable, h.climbAfter = t.m.Switchable, t.m.Climb
	// Only a device plays, and not before it first fetches: the watch starts as Play returns, which understates the media on hand.
	if t.m.Phase == Playing {
		h.viewing = t.viewing.read(player, now, t.uptake.fetch.Began, h.handed > 0)
		if h.weight > 0 {
			h.dry = t.viewing.ranDry(h.at(), h.took)
		}
		h.holding = t.viewing.holding(player, now)
	}
	h.holdable = t.m.Holdable && !t.pauseRefused && !now.Before(t.holdAfter)
	return h, nil
}

// fault ends the watch with the producer's own error and evidence; only an abandon is logged, a revise is the recovery's to say.
func (t *tracker) fault(ctx context.Context, r rule, act action, h Vitals) error {
	f := &Fault{
		Kind:    r.kind,
		Revise:  act == revise,
		Subject: t.m.Subject,
		Vitals:  h,
	}
	if r.blames == theProducer && t.m.Producer != nil {
		if tm := t.m.Telemetry; tm != nil {
			f.Err = tm.Err()
		}
		f.Evidence = t.m.Producer.Evidence()
	}
	if act == abandon {
		slog.WarnContext(ctx, "cast abandoned", "gate", t.m.Subject, "verdict", r.kind.String(), "rule", r.name)
	}
	return f
}

// report says what the watch is waiting on.
func (t *tracker) report(ctx context.Context, r rule, h Vitals) {
	if time.Since(t.reported) < reportInterval {
		return
	}
	t.reported = time.Now()
	slog.DebugContext(ctx, "watch",
		"gate", t.m.Subject,
		"rule", r.name,
		"media_position", h.Position.Round(time.Second),
		"ahead", h.ahead().Round(time.Second),
		"paused", h.paused,
	)
}
