package invariant

import (
	"fmt"
	"slices"
	"time"

	"github.com/stupside/castor/e2e/judge"
	"github.com/stupside/castor/e2e/receiver"
)

// PlayedOut holds a cast watched to the end to the source's length and to decoding cleanly, and a stopping viewer to having stopped it.
type PlayedOut struct{}

func (PlayedOut) Name() string { return "length" }

func (PlayedOut) Judge(e judge.Evidence) []string {
	stopped := e.Received.Playback == receiver.Stopped
	if e.Viewer.WillStop() {
		return judge.FailIf(!stopped, "the viewer was to stop playback, but the media ended first: lengthen the stream")
	}
	p := e.Received.Played
	start := e.Received.Begins()
	duration := time.Duration(e.Origin.Stream.Seconds) * time.Second
	var failures []string
	if !e.Origin.LiveSince.IsZero() {
		// Check startup separately. A slow handoff can move the join point,
		// but it never excuses loss or replay after the first picture.
		start = p.Source.First
		edge := e.Origin.LiveEdgeAt(e.Received.HandedAt)
		if start >= duration || start > edge+judge.DurationSlack {
			failures = append(
				failures,
				fmt.Sprintf("live playback started at %v, edge at join %v, duration %v", start, edge, duration),
			)
		}
		if p.AudioPackets > 0 && p.VideoEnd-p.AudioEnd > freezeSlack {
			failures = append(failures, fmt.Sprintf("live audio ended at %v, video ends at %v", p.AudioEnd, p.VideoEnd))
		}
		if p.Source.MaxStep > freezeSlack {
			failures = append(failures, fmt.Sprintf("live picture sequence jumped by %v", p.Source.MaxStep))
		}
		if duration-p.Source.Last > freezeSlack {
			failures = append(
				failures, fmt.Sprintf("last live picture at %v, source ends at %v", p.Source.Last, duration),
			)
		}
	}

	want := duration - start
	return slices.Concat(failures,
		judge.FailIf(stopped, "castor stopped the device before the media had played out"),
		judge.FailIf(
			(p.Duration-want).Abs() > judge.DurationSlack,
			fmt.Sprintf("played %v from %v, want %v", p.Duration, start, want),
		),
		judge.FailIf(len(p.DecodeErrors) > 0, fmt.Sprintf("the tape does not decode cleanly: %v", p.DecodeErrors)),
	)
}
