package encoder

import (
	"context"
	"os/exec"
	"slices"
	"testing"

	"github.com/stupside/castor/services/mediaserver/internal/media"
)

var (
	hardwareH264     = Encoder{Name: "h264_hardware", Codec: media.CodecH264, Hardware: true}
	softwareH264     = Encoder{Name: "h264_software", Codec: media.CodecH264}
	declaredOnlyH264 = Encoder{Name: "h264_declared_only", Codec: media.CodecH264, Hardware: true, DeclaredOnly: true}
)

// listed is a family offering exactly its encoders.
type listed []Encoder

func (l listed) Encoders() []Encoder { return slices.Clone(l) }

// passingFFmpeg is a binary every test encode passes with, so the first candidate wins.
func passingFFmpeg(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("true")
	if err != nil {
		t.Skip("no true binary")
	}
	return bin
}

func TestACancelledTestEncodeIsNotRemembered(t *testing.T) {
	proven := NewPool(passingFFmpeg(t), nil)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if works, _ := proven.available(cancelled, softwareH264); works {
		t.Fatal("a cancelled test encode reported the encoder available")
	}
	works, ran := proven.available(t.Context(), softwareH264)
	if !works {
		t.Error("a cancelled test encode was cached as unavailable")
	}
	if !ran {
		t.Error("the first uncancelled ask did not run the test encode")
	}
	if _, ran := proven.available(t.Context(), softwareH264); ran {
		t.Error("a proven encoder was tested again")
	}
}

func TestASoftwareAskNeverGetsAHardwareEncoder(t *testing.T) {
	best := NewPool(passingFFmpeg(t), nil, listed{hardwareH264}, listed{softwareH264}).Best
	if e, _ := best(t.Context(), media.CodecH264, false); !e.Hardware {
		t.Fatalf("an ask allowing hardware got %s, want a hardware encoder", e.Name)
	}
	if e, ok := best(t.Context(), media.CodecH264, true); !ok || e.Hardware {
		t.Fatalf("a software ask got %s (hardware %t), want a software encoder", e.Name, e.Hardware)
	}
}

func TestADeclaredEncoderIsTriedFirstAndAnotherNeverDeclaredIsNotTried(t *testing.T) {
	bin := passingFFmpeg(t)
	families := []Family{listed{declaredOnlyH264, hardwareH264}}
	if e, _ := NewPool(bin, []Encoder{declaredOnlyH264}, families...).Best(t.Context(), media.CodecH264, false); e.Name != declaredOnlyH264.Name {
		t.Errorf("with %s declared, got %s", declaredOnlyH264.Name, e.Name)
	}
	if e, _ := NewPool(bin, nil, families...).Best(t.Context(), media.CodecH264, false); e.Name != hardwareH264.Name {
		t.Errorf("with nothing declared, got %s, want the family's own hardware encoder", e.Name)
	}
}

func TestAnEncoderReadsALevelAsItsSpellingSaysAndAsGivenWhereItHasNone(t *testing.T) {
	spelled := Encoder{LevelSpelling: func(level string) string { return "level-" + level }}
	if got := spelled.Level("4.1"); got != "level-4.1" {
		t.Errorf("a spelled level is %q, want level-4.1", got)
	}
	if got := (Encoder{}).Level("4.1"); got != "4.1" {
		t.Errorf("a level with no spelling is %q, want 4.1", got)
	}
}

func TestConcurrentRetirementDoesNotAffectOtherPoolsOrSoftware(t *testing.T) {
	bin := passingFFmpeg(t)
	software := softwareH264
	software.Name = hardwareH264.Name
	newPool := func() *Pool { return NewPool(bin, nil, listed{hardwareH264, software}) }
	pool := newPool()
	results := make(chan bool, 8)
	for range cap(results) {
		go func() { results <- pool.Retire(hardwareH264.Name) }()
	}
	var retired int
	for range cap(results) {
		if <-results {
			retired++
		}
	}
	if retired != 1 {
		t.Errorf("retired %d times, want once", retired)
	}
	if got, ok := pool.Best(t.Context(), media.CodecH264, false); !ok || got.Hardware {
		t.Errorf("after retirement got %+v, want the software encoder", got)
	}
	if got, ok := newPool().Best(t.Context(), media.CodecH264, false); !ok || !got.Hardware {
		t.Errorf("fresh backend got %+v, want the hardware encoder", got)
	}
}

func TestAbsentEncoderPoolOffersNothing(t *testing.T) {
	for _, pool := range []*Pool{nil, {}} {
		if _, ok := pool.Best(t.Context(), media.CodecH264, false); ok || pool.Retire("absent") {
			t.Error("empty pool offered or retired an encoder")
		}
	}
}
