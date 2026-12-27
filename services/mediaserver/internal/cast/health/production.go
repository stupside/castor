package health

import (
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// production is what the read or encoder makes, and how well it keeps up.
type production struct {
	// Landed is the bytes of artifact a device can start on now.
	Landed int64
	// Position is the media made so far.
	Position time.Duration
	// Samples counts the speeds the producer stated, none before its first packet.
	Samples int

	// published is how far into the media a device can fetch, where a delivery lists media after making it.
	published      time.Duration
	publishedKnown bool

	// rate is media made per wall-clock second over the last rateSpan, which is what the producer delivers now.
	rate float64
	// fill is media made per wall-clock second since the watch began, which a burst at the start cannot flatter.
	fill float64

	// sinceGrowth is how long no new media has arrived: Position when the producer states one, else Landed.
	sinceGrowth time.Duration
	// sinceDeficit is how long the rate has been under playback.
	sinceDeficit time.Duration
	// sinceMade is how long a fed delivery has made nothing.
	sinceMade time.Duration

	// silent is a read still going that has brought nothing for falterSpan.
	silent bool

	// ended is a producer that finished, which never stalls since its buffer will not grow again.
	ended  bool
	failed bool
	// overdue is a fact about the delivery's own patience, not about the producer.
	overdue bool
}

// playable reports that there is something to hand a device.
func (p production) playable() bool { return p.Landed > 0 }

// paced is a producer delivering at least as fast as playback consumes.
func (p production) paced() bool { return p.rate >= playbackRate }

// worthStarting is a cushion landed at a pace pauses can carry: a device held more than it plays is not watching anything.
func (p production) worthStarting() bool { return p.cushioned() && p.fill >= minPace }

// cushioned is a buffer deep enough to ride out a source that goes quiet for a moment.
func (p production) cushioned() bool { return p.Position >= readCushion }

// productionMeter keeps how long what makes the cast has done well or badly.
type productionMeter struct {
	start time.Time

	// landed is the artifact's size, and grew when the producer last grew.
	landed int64
	grew   time.Time

	// making and made are the output when last seen growing or unfed, and when.
	making media.Progress
	made   time.Time

	// trail is the media position over the last rateSpan, and kept when its rate last kept up with playback.
	trail media.Trail
	kept  time.Time

	// arrived is what the read had made and landed when it last brought something, at brought.
	arrived media.Progress
	brought time.Time

	// samples counts the speeds the producer stated, not the N/A it prints before.
	sample  media.Progress
	samples int
}

func newProductionMeter(now time.Time) productionMeter {
	return productionMeter{start: now, grew: now, kept: now, made: now, brought: now, trail: media.Trail{Span: rateSpan}}
}

// restart judges what is made afresh, as of a read begun elsewhere.
func (t *productionMeter) restart(now time.Time) {
	t.grew, t.kept, t.brought = now, now, now
	t.trail.Reset()
}

func (t *productionMeter) read(m Monitor, now time.Time) (production, error) {
	var p production
	if m.Landed != nil {
		var err error
		if p.Landed, err = m.Landed(); err != nil {
			return p, err
		}
	}
	if m.Producer != nil {
		select {
		case <-m.Producer.Done():
			p.ended = true
			// A terminal error is published with Done, never before.
			p.failed = m.Telemetry != nil && m.Telemetry.Err() != nil
		default:
		}
	}
	if m.Telemetry != nil {
		sample := m.Telemetry.Progress()
		if sample != t.sample && sample.Speed > 0 {
			t.samples++
		}
		t.sample = sample
		p.Position, p.Samples = sample.Position, t.samples
		// Position stands still while another rung catches up with the last one, though bytes land.
		if arrived := (media.Progress{Position: p.Position, Bytes: p.Landed}); arrived != t.arrived {
			t.arrived, t.brought = arrived, now
		}
		p.silent = !p.ended && now.Sub(t.brought) >= falterSpan
		t.trail.Add(now, p.Position.Seconds())
		p.rate, _ = t.trail.Rate(0)
		if since := now.Sub(t.start); since > 0 {
			p.fill = p.Position.Seconds() / since.Seconds()
		}
	}
	if m.Published != nil {
		p.published, p.publishedKnown = m.Published(), true
	}
	if p.paced() {
		t.kept = now
	}
	p.sinceDeficit = now.Sub(t.kept)

	// Growth is media at a pace: a muxer pads bytes with no media behind them, and a trickle never goes silent.
	grew := p.Landed != t.landed
	if m.Telemetry != nil {
		grew = p.rate >= minPace
	}
	if grew {
		t.landed, t.grew = p.Landed, now
	}
	p.sinceGrowth = now.Sub(t.grew)

	if m.Served != nil && m.Fed != nil {
		// Bytes see a long GOP between indexed keyframes; position sees HLS, which states no bytes.
		making := m.Served.Progress()
		if making.Bytes != t.making.Bytes || making.Position != t.making.Position || !m.Fed() {
			t.making, t.made = making, now
		}
		p.sinceMade = now.Sub(t.made)
	}
	p.overdue = m.Grace > 0 && now.Sub(t.start) > m.Grace
	return p, nil
}
