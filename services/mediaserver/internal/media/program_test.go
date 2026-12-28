package media

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestProgramValidationRejectsInvalidReferences(t *testing.T) {
	validInput := Input{ID: PrimaryInputID, URL: &url.URL{Scheme: "https", Host: "example.test", Path: "/video.mp4"}}
	validTrack := TrackRef{Input: PrimaryInputID, Kind: TrackVideo}
	validClock, validEnd := PrimaryInputID, EndAtLongest

	cases := []struct {
		name    string
		program Program
		want    string
	}{
		{
			"no inputs",
			Program{Tracks: []TrackRef{validTrack}, ClockInput: validClock, EndPolicy: validEnd},
			"no inputs",
		},
		{
			"empty input ID",
			Program{
				Inputs:     []Input{{URL: validInput.URL}},
				Tracks:     []TrackRef{validTrack},
				ClockInput: validClock,
				EndPolicy:  validEnd,
			},
			"has no ID",
		},
		{
			"duplicate input ID",
			Program{
				Inputs:     []Input{validInput, validInput},
				Tracks:     []TrackRef{validTrack},
				ClockInput: validClock,
				EndPolicy:  validEnd,
			},
			"duplicated",
		},
		{
			"missing URL",
			Program{
				Inputs:     []Input{{ID: PrimaryInputID}},
				Tracks:     []TrackRef{validTrack},
				ClockInput: validClock,
				EndPolicy:  validEnd,
			},
			"has no URL",
		},
		{
			"no tracks",
			Program{Inputs: []Input{validInput}, ClockInput: validClock, EndPolicy: validEnd},
			"selects no tracks",
		},
		{
			"unknown track input",
			Program{
				Inputs:     []Input{validInput},
				Tracks:     []TrackRef{{Input: "missing", Kind: TrackVideo}},
				ClockInput: validClock,
				EndPolicy:  validEnd,
			},
			"unknown input",
		},
		{
			"invalid track kind",
			Program{
				Inputs:     []Input{validInput},
				Tracks:     []TrackRef{{Input: PrimaryInputID, Kind: "data"}},
				ClockInput: validClock,
				EndPolicy:  validEnd,
			},
			"invalid kind",
		},
		{
			"negative track index",
			Program{
				Inputs:     []Input{validInput},
				Tracks:     []TrackRef{{Input: PrimaryInputID, Kind: TrackVideo, Index: -1}},
				ClockInput: validClock,
				EndPolicy:  validEnd,
			},
			"negative",
		},
		{
			"duplicate track kind",
			Program{
				Inputs:     []Input{validInput},
				Tracks:     []TrackRef{validTrack, validTrack},
				ClockInput: validClock,
				EndPolicy:  validEnd,
			},
			"more than one video",
		},
		{
			"unknown clock",
			Program{
				Inputs:     []Input{validInput},
				Tracks:     []TrackRef{validTrack},
				ClockInput: "missing",
				EndPolicy:  EndAtLongest,
			},
			"clock references unknown",
		},
		{
			"invalid end policy",
			Program{
				Inputs:     []Input{validInput},
				Tracks:     []TrackRef{validTrack},
				ClockInput: PrimaryInputID,
				EndPolicy:  "eventually",
			},
			"invalid end policy",
		},
		{
			"unknown offset input",
			Program{
				Inputs:     []Input{validInput},
				Tracks:     []TrackRef{validTrack},
				ClockInput: PrimaryInputID,
				EndPolicy:  EndAtLongest,
				Offsets:    map[InputID]time.Duration{"missing": 0},
			},
			"offset references unknown",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.program.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() = %v, want error containing %q", err, tc.want)
			}
		})
	}
	valid := Program{
		Inputs:     []Input{validInput},
		Tracks:     []TrackRef{validTrack},
		ClockInput: validClock,
		EndPolicy:  validEnd,
	}
	if err := valid.Validate(); err != nil {
		t.Errorf("Validate() = %v on a well-formed program", err)
	}
}

func TestProgramBindingsIncludeReplayHeaders(t *testing.T) {
	base := Program{
		Inputs: []Input{{ID: PrimaryInputID, URL: &url.URL{Scheme: "https", Host: "cdn.example", Path: "/movie.m3u8"}}},
		Tracks: []TrackRef{
			{Input: PrimaryInputID, Kind: TrackVideo},
		}, ClockInput: PrimaryInputID, EndPolicy: EndAtLongest,
	}
	withHeader := base.Clone()
	withHeader.Inputs[0].Headers = http.Header{"Referer": {"https://one.example/"}}
	otherHeader := withHeader.Clone()
	otherHeader.Inputs[0].Headers.Set("Referer", "https://two.example/")
	if base.SameBindings(withHeader) || withHeader.SameBindings(otherHeader) {
		t.Fatal("same URL with different replay headers was treated as the same measured input")
	}
}

func TestSelfFetchableRequiresTheMeasuredDefaultAudio(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tracks []AudioTrack
		index  int
		want   bool
	}{
		{"unmeasured first track", nil, 0, true},
		{"unmeasured later track", nil, 1, false},
		{"no default", []AudioTrack{{}, {}}, 0, true},
		{"first track overridden", []AudioTrack{{}, {Default: true}}, 0, false},
		{"later default", []AudioTrack{{}, {Default: true}}, 1, true},
		{"multiple defaults", []AudioTrack{{Default: true}, {Default: true}}, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := Program{
				Inputs:     []Input{{ID: PrimaryInputID, URL: &url.URL{Scheme: "https", Host: "example.test"}}},
				Tracks:     []TrackRef{{Input: PrimaryInputID, Kind: TrackAudio, Index: tc.index}},
				ClockInput: PrimaryInputID,
				EndPolicy:  EndAtLongest,
			}
			if tc.tracks != nil {
				p.SetMeasurement(ProbeInfo{AudioTracks: tc.tracks})
			}
			if got := p.SelfFetchable(); got != tc.want {
				t.Errorf("SelfFetchable() = %t, want %t", got, tc.want)
			}
		})
	}
}
