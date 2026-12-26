package splice

import (
	"errors"
	"testing"
	"time"
)

// bytesScanner reads a keyframe (K), picture (p) or sound (s) each second.
type bytesScanner struct{ read int64 }

func (s *bytesScanner) Scan(p []byte, found func(Event)) {
	for _, b := range p {
		at := time.Duration(s.read) * time.Second
		switch b {
		case 'K':
			found(Event{Kind: Keyframe, Offset: s.read, PTS: at, Tables: []byte("T")})
		case 'p':
			found(Event{Kind: Picture, Offset: s.read, PTS: at})
		case 's':
			found(Event{Kind: Sound, Offset: s.read, PTS: at})
		}
		s.read++
	}
}

func (*bytesScanner) Nearest(pts, _ time.Duration) time.Duration { return pts }

func TestAnIndexListsWhatAnyFramingReports(t *testing.T) {
	x := NewIndex(&bytesScanner{})
	_, _ = x.Write([]byte("Kpp"))
	_, _ = x.Write([]byte("sKp"))
	cut, ok := x.After(1)
	if !ok || cut.Offset != 4 || cut.PTS != 4*time.Second || string(cut.Tables) != "T" {
		t.Fatalf("cut after 1 = %+v (%t), want the keyframe at 4s with its tables", cut, ok)
	}
	if got := x.Extent(); got != 5*time.Second {
		t.Errorf("extent = %v, want 5s: from the first keyframe to the last picture", got)
	}
	if pts, ok := x.SoundAfter(2); !ok || pts != 3*time.Second {
		t.Errorf("sound after 2 = %v (%t), want 3s", pts, ok)
	}
}

func TestAReaderIsAtTheLastFrameThatOpensBeforeWhereItRead(t *testing.T) {
	x := NewIndex(&bytesScanner{})
	_, _ = x.Write([]byte("KppsKp"))
	if _, ok := x.At(0); ok {
		t.Error("a reader that read nothing is at a frame")
	}
	for offset, want := range map[int64]time.Duration{1: 0, 4: 3 * time.Second, 6: 4 * time.Second} {
		if got, ok := x.At(offset); !ok || got != want {
			t.Errorf("at %d = %v (%t), want %v", offset, got, ok, want)
		}
	}
}

func TestAnIndexOfAStreamThatEndsWithoutACutSaysSo(t *testing.T) {
	x := NewIndex(&bytesScanner{})
	_, _ = x.Write([]byte("pp"))
	x.Close()
	if _, err := x.Wait(t.Context(), 0); !errors.Is(err, ErrNoCut) {
		t.Errorf("wait = %v, want ErrNoCut", err)
	}
}

func TestBufferedCutRequiresCoverageThroughReserve(t *testing.T) {
	x := NewIndex(&bytesScanner{})
	_, _ = x.Write([]byte("ppKppKpp"))
	for _, tt := range []struct {
		at, reserve time.Duration
		want        int64 // -1 when the read cannot serve this request
	}{
		{time.Second, 0, -1},
		{4 * time.Second, 3 * time.Second, 2},
		{4 * time.Second, 4 * time.Second, -1},
		{7 * time.Second, 0, 5},
		{8 * time.Second, 0, -1},
	} {
		cut, ok := x.Buffered(tt.at, tt.reserve)
		if ok != (tt.want >= 0) || ok && cut.Offset != tt.want {
			t.Errorf("Buffered(%v, %v) = %d, %t, want offset %d", tt.at, tt.reserve, cut.Offset, ok, tt.want)
		}
	}
}
