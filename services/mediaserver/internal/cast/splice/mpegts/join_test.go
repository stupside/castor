package mpegts

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"testing"
	"testing/iotest"
	"time"
)

func TestEncoderOutputDropsOverlappingAudioAfterReadingItsOwnTables(t *testing.T) {
	last := 500 * time.Millisecond
	tables := append(pat(), pmt()...)
	picture := frame(last, true)
	older := soundAt(last - 20*time.Millisecond)
	duplicate := soundAt(last)
	future := soundAt(last + 12*time.Millisecond)
	continuation := append([]byte(nil), duplicate...)
	continuation[1] &^= 0x40
	stream := bytes.Join([][]byte{tables, picture, older, duplicate, continuation, future}, nil)
	first := bytes.Join([][]byte{tables, soundAt(last)}, nil)
	join := Framing{}.Joiner(bytes.NewReader(first))
	if got, err := io.ReadAll(join); err != nil || !bytes.Equal(got, first) {
		t.Fatalf("first encoder changed: %d bytes, error %v", len(got), err)
	}
	join.Next(bytes.NewReader(stream))
	got, err := io.ReadAll(join)
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Join([][]byte{tables, picture, future}, nil)
	if !bytes.Equal(got, want) {
		t.Fatalf(
			"trimmed TS has %d bytes, want exactly the tables, video and subsequent audio (%d bytes)", len(got),
			len(want),
		)
	}
}

func TestJoinTracksAudioAcrossPIDChangesAndSilentStages(t *testing.T) {
	join := Framing{}.Joiner(bytes.NewReader(nil))
	previous := time.Second
	tables := append(pat(), pmt()...)
	// The next encoder chooses another audio PID.
	changed := bytes.Clone(tables)
	// The audio ES PID occupies the low byte of the second stream descriptor.
	changed[packetSize+24]++
	sound := func(pts time.Duration) []byte {
		p := soundAt(pts)
		p[2]++
		return p
	}
	for _, tc := range []struct {
		name     string
		in, want []byte
	}{
		{"original", slices.Concat(tables, soundAt(previous)), slices.Concat(tables, soundAt(previous))},
		{"silent", tables, tables},
		{"entirely overlapping", slices.Concat(changed, sound(previous)), changed},
		{
			"continuation",
			bytes.Join([][]byte{changed, sound(previous - time.Millisecond), sound(previous + time.Millisecond)}, nil),
			slices.Concat(changed, sound(previous+time.Millisecond)),
		},
	} {
		join.Next(iotest.OneByteReader(bytes.NewReader(tc.in)))
		if err := iotest.TestReader(join, tc.want); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
	}
}

func TestJoinAccountsForTimestampRollover(t *testing.T) {
	tables := slices.Concat(pat(), pmt())
	last, first := soundAt(wrap-20*time.Millisecond), soundAt(0)
	join := Framing{}.Joiner(bytes.NewReader(slices.Concat(tables, last)))
	if err := iotest.TestReader(join, slices.Concat(tables, last)); err != nil {
		t.Fatal(err)
	}
	join.Next(bytes.NewReader(slices.Concat(tables, last, first)))
	if err := iotest.TestReader(join, slices.Concat(tables, first)); err != nil {
		t.Fatalf("sound past the rollover: %v", err)
	}
}

func TestJoinPropagatesEncoderFailuresWithoutForwardingPartialPackets(t *testing.T) {
	failure := errors.New("encoder failed")
	full := slices.Concat(pat(), pmt(), soundAt(0))
	for _, tc := range []struct {
		name string
		end  io.Reader
		want error
	}{
		{"short packet", bytes.NewReader(frame(time.Second, false)[:42]), io.ErrUnexpectedEOF},
		{"failed read", iotest.ErrReader(failure), failure},
	} {
		got, err := io.ReadAll(Framing{}.Joiner(io.MultiReader(bytes.NewReader(full), tc.end)))
		if !errors.Is(err, tc.want) || !bytes.Equal(got, full) {
			t.Errorf("%s: got %d bytes and %v, want %d and %v", tc.name, len(got), err, len(full), tc.want)
		}
	}
}

func TestASeekStartsAnIndependentChain(t *testing.T) {
	f := Framing{}
	stream := slices.Concat(pat(), pmt(), soundAt(time.Second))
	first := f.Joiner(bytes.NewReader(stream))
	if _, err := io.Copy(io.Discard, first); err != nil {
		t.Fatal(err)
	}
	earlier := slices.Concat(pat(), pmt(), soundAt(0))
	got, err := io.ReadAll(f.Joiner(bytes.NewReader(earlier)))
	if err != nil || !bytes.Equal(got, earlier) {
		t.Fatalf("earlier audio was lost on a new chain: %d bytes, error %v", len(got), err)
	}
}
