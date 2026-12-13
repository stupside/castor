package attempt

import "testing"

func TestReadyAttemptRequiresPlaybackRequest(t *testing.T) {
	m := New(nil)
	for _, event := range []Event{InspectionStarted, InspectionFinished, PresentationReady} {
		if err := m.Fire(t.Context(), event); err != nil {
			t.Fatal(err)
		}
	}
	if !m.Is(Ready) {
		t.Fatalf("preparation reached %s, want ready", m.State())
	}

	if err := m.Fire(t.Context(), PlaybackStarted); err == nil || !m.Is(Ready) {
		t.Fatalf("playback started without a request: state=%s error=%v", m.State(), err)
	}

	if err := m.Fire(t.Context(), PlaybackRequested); err != nil || !m.Is(StartingPlayback) {
		t.Fatalf("playback request reached %s, want starting-playback: %v", m.State(), err)
	}
}

func TestLocalProductionCannotSkipValidation(t *testing.T) {
	m := New(nil)
	for _, event := range []Event{InspectionStarted, InspectionFinished, ProductionStarted} {
		if err := m.Fire(t.Context(), event); err != nil {
			t.Fatal(err)
		}
	}
	if !m.Is(Producing) || m.Can(PlaybackRequested) || m.Can(ProductionStarted) {
		t.Fatalf("unexpected transitions while producing in %s", m.State())
	}
	if err := m.Fire(t.Context(), PresentationReady); err != nil || !m.Is(Ready) {
		t.Fatalf("validated local output reached %s: %v", m.State(), err)
	}
}
