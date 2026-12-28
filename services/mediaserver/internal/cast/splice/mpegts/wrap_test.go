package mpegts

import (
	"slices"
	"testing"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
)

// onAirFrom is seconds of media whose clock reads start at its first picture, a keyframe and a frame of sound each second.
func onAirFrom(start time.Duration, seconds int) []byte {
	var data []byte
	for i := range seconds {
		pts := (start + time.Duration(i)*time.Second) % wrap
		data = slices.Concat(data, pat(), pmt(), frame(pts, true), soundAt(pts))
	}
	return data
}

func indexed(t *testing.T, data []byte) *splice.Index {
	t.Helper()
	return written(t, splice.NewIndex(Framing{}.Scanner()), data)
}

func written(t *testing.T, x *splice.Index, data []byte) *splice.Index {
	t.Helper()
	if _, err := x.Write(data); err != nil {
		t.Fatal(err)
	}
	return x
}

const tick = time.Second / 90000

func close(a, b time.Duration) bool { return (a - b).Abs() <= 2*tick }

func TestTimeRunsOnWhereTheClockStartsOver(t *testing.T) {
	data := onAirFrom(wrap-10*time.Second, 30)
	x := indexed(t, data)
	first, _ := x.First()
	at, _ := x.At(int64(len(data)))
	sound, _ := x.SoundAfter(int64(len(data) * 2 / 3))
	if !close(x.Extent(), 29*time.Second) || !close(at-first, 29*time.Second) || !close(sound-first, 20*time.Second) {
		t.Errorf(
			"extent %v, last frame %v in, sound two thirds through %v in; want 29s, 29s and 20s", x.Extent(), at-first,
			sound-first,
		)
	}
}

func TestAReadJustBeforeClockZeroDoesNotInventMediaUpToZero(t *testing.T) {
	data := onAirFrom(wrap-5*time.Second, 2)
	// Stop before the first sound to measure the picture alone.
	x := written(t, splice.NewIndexNear(Framing{}.Scanner(), 0), data[:3*packetSize])
	if at, ok := x.At(3 * packetSize); !ok || !close(at, -5*time.Second) {
		t.Errorf("first picture at %v (%t), want -5s", at, ok)
	}
	written(t, x, data[3*packetSize:])
	if got := x.Extent(); !close(got, time.Second) {
		t.Errorf("extent %v, want 1s between the pictures", got)
	}
}

func TestReadsThatBeganOnEitherSideOfAWrapMeetAtTheSamePicture(t *testing.T) {
	before, after := onAirFrom(wrap-10*time.Second, 30), onAirFrom(5*time.Second, 15)
	for name, tc := range map[string]struct{ from, to []byte }{
		"to a read that began after it":  {before, after},
		"to a read that began before it": {after, before},
	} {
		t.Run(name, func(t *testing.T) {
			from, to := indexed(t, tc.from), indexed(t, tc.to)
			left, ok := from.After(int64(len(tc.from) * 9 / 10))
			if !ok {
				t.Fatal("no cut near the end")
			}
			to.Close()
			meet, err := to.Matching(t.Context(), left.PTS, 20*time.Millisecond)
			if err != nil {
				t.Fatalf("matching %v: %v", left.PTS, err)
			}
			if pts, _ := presentation(tc.to[meet.Offset:]); !close(pts, left.PTS%wrap) {
				t.Errorf("met at the picture of %v, want the one of %v", pts, left.PTS%wrap)
			}
		})
	}
}

func TestAReadFarAlongCountsOnTheClockItIsToldItBeginsNear(t *testing.T) {
	const origin, sought = 20 * time.Hour, 15 * time.Hour
	first, _ := indexed(t, onAirFrom(origin, 3)).First()
	began, _ := written(t, splice.NewIndexNear(Framing{}.Scanner(), first+sought), onAirFrom(origin+sought, 3)).First()
	if !close(began-first, sought) {
		t.Errorf("a read from %v in counts itself %v in", sought, began-first)
	}
}

func TestSoundIsTrimmedUpToATimePastAWrap(t *testing.T) {
	tables := slices.Concat(pat(), pmt())
	data := onAirFrom(wrap-2*time.Second, 5)
	// before is the third second on, as an index that ran past the wrap counts it.
	kept := Framing{}.Trimmer(tables, wrap+time.Second).Trim(data)
	var sounds []time.Duration
	for at := 0; at < len(kept); at += packetSize {
		pkt := kept[at : at+packetSize]
		if pts, ok := presentation(pkt); ok && pkt[2] == audioStream&0xff {
			sounds = append(sounds, pts)
		}
	}
	if len(sounds) != 2 || !close(sounds[0], time.Second) {
		t.Errorf("sound kept at %v, want that of 1s and 2s past the wrap", sounds)
	}
}
