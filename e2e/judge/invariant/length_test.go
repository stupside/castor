package invariant

import (
	"testing"
	"time"

	"github.com/stupside/castor/e2e/judge"
	"github.com/stupside/castor/e2e/origin"
	"github.com/stupside/castor/e2e/receiver"
	"github.com/stupside/castor/e2e/timecode"
)

func TestLiveJoinDoesNotExcuseLostMedia(t *testing.T) {
	const second = time.Second
	begin := time.Unix(100, 0)
	for _, tc := range []struct {
		name                            string
		edge, first, last, step, played time.Duration
		pass                            bool
	}{
		{"late join", 9 * second, 6 * second, 19750 * time.Millisecond, second / 4, 14037 * time.Millisecond, true},
		{
			"jump past published pictures",
			4 * second,
			12 * second,
			19750 * time.Millisecond,
			second / 4,
			8 * second,
			false,
		},
		{"tail missing behind full length audio", 9 * second, 6 * second, 19 * second, second / 4, 14 * second, false},
		{
			"one segment skipped or replayed",
			9 * second,
			6 * second,
			19750 * time.Millisecond,
			second,
			14 * second,
			false,
		},
		{"short presentation", 9 * second, 6 * second, 19750 * time.Millisecond, second / 4, 12 * second, false},
		{"stretched presentation", 9 * second, 6 * second, 19750 * time.Millisecond, second / 4, 16 * second, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := judge.Evidence{
				Origin: &origin.Origin{Stream: origin.Stream{Seconds: 20}, LiveSince: begin},
				Viewer: receiver.ToTheEnd{},
				Received: receiver.Received{HandedAt: begin.Add(tc.edge), Played: receiver.Measured{
					Duration: tc.played,
					Source:   timecode.Span{First: tc.first, Last: tc.last, MaxStep: tc.step},
				}},
			}
			if got := (PlayedOut{}).Judge(e); (len(got) == 0) != tc.pass {
				t.Errorf("violations %v, want pass %t", got, tc.pass)
			}
		})
	}
}

func TestFullVideoCannotMaskTruncatedLiveAudio(t *testing.T) {
	begin := time.Unix(100, 0)
	e := judge.Evidence{
		Origin: &origin.Origin{Stream: origin.Stream{Seconds: 20}, LiveSince: begin},
		Viewer: receiver.ToTheEnd{},
		Received: receiver.Received{
			HandedAt: begin.Add(4 * time.Second),
			Played: receiver.Measured{
				Source:       timecode.Span{Last: 19750 * time.Millisecond},
				Duration:     20 * time.Second,
				VideoEnd:     22 * time.Second,
				AudioPackets: 900,
				AudioEnd:     21 * time.Second,
			},
		},
	}
	if got := (PlayedOut{}).Judge(e); len(got) != 1 {
		t.Fatalf("missing second of audio, got %v", got)
	}
	e.Received.Played.AudioEnd += time.Second
	if got := (PlayedOut{}).Judge(e); len(got) != 0 {
		t.Errorf("complete audio: %v", got)
	}
}

func TestAFullTapeDoesNotExcuseADeviceStoppedBeforeItPlayedOut(t *testing.T) {
	e := judge.Evidence{
		Origin:   &origin.Origin{Stream: origin.Stream{Seconds: 20}},
		Viewer:   receiver.ToTheEnd{},
		Received: receiver.Received{Playback: receiver.Ended, Played: receiver.Measured{Duration: 20 * time.Second}},
	}
	if got := (PlayedOut{}).Judge(e); len(got) != 0 {
		t.Fatalf("played out: %v", got)
	}
	e.Received.Playback = receiver.Stopped
	if got := (PlayedOut{}).Judge(e); len(got) != 1 {
		t.Errorf("stopped with its buffer unplayed: violations %v, want 1", got)
	}
}
