package cast

import (
	"strings"
	"testing"

	"buf.build/go/protovalidate"
	"google.golang.org/protobuf/proto"

	castorv1 "github.com/stupside/castor/gen/castor/v1"
)

func TestCastStatusCounts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status proto.Message
		valid  bool
	}{
		{"initial measurement", &castorv1.MeasuringStatus{}, true},
		{"none admitted", &castorv1.MeasuringStatus{Streams: 2, Castable: new(uint32(0))}, true},
		{"more admitted than measured", &castorv1.MeasuringStatus{Streams: 1, Castable: new(uint32(2))}, false},
		{"retry on the only candidate", &castorv1.CastingStatus{Streams: 1, Castable: 1, Attempt: 2}, true},
		{"more castable than measured", &castorv1.CastingStatus{Streams: 1, Castable: 2, Attempt: 1}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := protovalidate.Validate(tc.status); (err == nil) != tc.valid {
				t.Fatalf("validation = %v, want valid %t", err, tc.valid)
			}
		})
	}
}

func TestListedCastsAreCompleteAndShareable(t *testing.T) {
	stream := &castorv1.Stream{Url: "https://media.test/play"}
	listed := &castorv1.Cast{
		Id:     "cast",
		Device: &castorv1.Device{Type: castorv1.DeviceType_DEVICE_TYPE_DLNA, Address: "tv.local"},
		Source: &castorv1.Source{Source: &castorv1.Source_Stream{Stream: stream}},
		Status: &castorv1.CastStatus{State: &castorv1.CastStatus_Measuring{Measuring: &castorv1.MeasuringStatus{}}},
	}
	if err := protovalidate.Validate(listed); err != nil {
		t.Fatalf("pinned device: %v", err)
	}
	for name, invalidate := range map[string]func(*castorv1.Cast){
		"missing ID":            func(c *castorv1.Cast) { c.Id = "" },
		"ID too long for watch": func(c *castorv1.Cast) { c.Id = strings.Repeat("x", 65) },
		"missing device":        func(c *castorv1.Cast) { c.Device = nil },
		"missing source":        func(c *castorv1.Cast) { c.Source = nil },
		"missing status":        func(c *castorv1.Cast) { c.Status = nil },
	} {
		t.Run(name, func(t *testing.T) {
			c := proto.CloneOf(listed)
			invalidate(c)
			if err := protovalidate.Validate(&castorv1.ListCastsResponse{Casts: []*castorv1.Cast{c}}); err == nil {
				t.Fatal("accepted incomplete cast")
			}
		})
	}

	candidates := &castorv1.Source_ResolvedStreams{Streams: []*castorv1.StreamCandidate{
		{Stream: &castorv1.Stream{Url: "https://media.test/public"}},
		{Stream: stream},
	}}
	stream.Headers = map[string]string{"Cookie": "session=private"}
	for _, source := range []*castorv1.Source{
		listed.Source,
		{Source: &castorv1.Source_Streams{Streams: candidates}},
	} {
		if err := protovalidate.Validate(source); err != nil {
			t.Fatalf("source with headers: %v", err)
		}
		listed.Source = source
		if err := protovalidate.Validate(listed); err == nil {
			t.Error("accepted a listed cast exposing request headers")
		}
		listed.Source = shareable(source)
		if err := protovalidate.Validate(listed); err != nil {
			t.Fatalf("redacted cast: %v", err)
		}
	}

	pages := &castorv1.Source_Pages{Urls: []string{"https://media.test/watch"}}
	listed.Source = &castorv1.Source{Source: &castorv1.Source_Pages_{Pages: pages}}
	if err := protovalidate.Validate(listed); err != nil {
		t.Fatalf("unresolved pages: %v", err)
	}
}

func TestListedSourcesCopyOnlyPublicFields(t *testing.T) {
	stream := &castorv1.Stream{
		Url: "https://media.test/play", ContentType: "video/mp4",
		Captions: []*castorv1.Caption{{Url: "https://media.test/sub", Language: "fr", Name: "Français"}},
	}
	candidates := &castorv1.Source_ResolvedStreams{Streams: []*castorv1.StreamCandidate{{
		Stream: stream, SourcePage: "https://media.test/show", Ladder: castorv1.Ladder_LADDER_SOLE,
	}}}
	pages := &castorv1.Source_Pages{Urls: []string{"https://media.test/show"}}
	direct := &castorv1.Source{Source: &castorv1.Source_Stream{Stream: stream}}
	resolved := &castorv1.Source{Source: &castorv1.Source_Streams{Streams: candidates}}
	unresolved := &castorv1.Source{Source: &castorv1.Source_Pages_{Pages: pages}}
	want := []*castorv1.Source{proto.CloneOf(direct), proto.CloneOf(resolved), proto.CloneOf(unresolved)}

	// Future request fields must stay private until explicitly published.
	stream.Headers = map[string]string{"Cookie": "session=private"}
	for _, message := range []proto.Message{
		direct, resolved, unresolved, stream, stream.Captions[0], candidates, candidates.Streams[0], pages,
	} {
		message.ProtoReflect().SetUnknown([]byte{0x78, 1})
	}
	for i, source := range []*castorv1.Source{direct, resolved, unresolved} {
		before := proto.CloneOf(source)
		got := shareable(source)
		if !proto.Equal(got, want[i]) {
			t.Errorf("%T: got %v, want %v", source.Source, got, want[i])
		}
		if !proto.Equal(source, before) {
			t.Errorf("%T: listing changed the private source", source.Source)
		}
	}
}

func TestRankedStreamsHavePlayableURLs(t *testing.T) {
	for _, tc := range []struct {
		url   string
		valid bool
	}{
		{"", false},
		{"/media", false},
		{"file:///media", false},
		{"http://media.test/movie", true},
		{"https://media.test/movie?expires=123", true},
	} {
		ranked := &castorv1.RankedStream{Url: tc.url, LastResort: true}
		if err := protovalidate.Validate(ranked); (err == nil) != tc.valid {
			t.Errorf("URL %q validation = %v, want valid %t", tc.url, err, tc.valid)
		}
	}
}
