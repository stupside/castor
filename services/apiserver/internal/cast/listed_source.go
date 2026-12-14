package cast

import (
	"slices"

	castorv1 "github.com/stupside/castor/gen/castor/v1"
)

// ListCasts shares the source description, never request credentials or unknown fields.
func shareable(source *castorv1.Source) *castorv1.Source {
	switch s := source.GetSource().(type) {
	case *castorv1.Source_Stream:
		return &castorv1.Source{Source: &castorv1.Source_Stream{Stream: listedStream(s.Stream)}}
	case *castorv1.Source_Pages_:
		pages := &castorv1.Source_Pages{Urls: slices.Clone(s.Pages.GetUrls())}
		return &castorv1.Source{Source: &castorv1.Source_Pages_{Pages: pages}}
	case *castorv1.Source_Streams:
		var resolved castorv1.Source_ResolvedStreams
		for _, candidate := range s.Streams.GetStreams() {
			resolved.Streams = append(resolved.Streams, &castorv1.StreamCandidate{
				Stream:     listedStream(candidate.GetStream()),
				SourcePage: candidate.GetSourcePage(),
				Ladder:     candidate.GetLadder(),
			})
		}
		return &castorv1.Source{Source: &castorv1.Source_Streams{Streams: &resolved}}
	}
	return nil
}

type streamMetadata interface {
	GetUrl() string
	GetContentType() string
	GetCaptions() []*castorv1.Caption
}

func listedStream(s streamMetadata) *castorv1.Stream {
	out := &castorv1.Stream{Url: s.GetUrl(), ContentType: s.GetContentType()}
	for _, c := range s.GetCaptions() {
		out.Captions = append(out.Captions, &castorv1.Caption{
			Url: c.GetUrl(), Language: c.GetLanguage(), Name: c.GetName(),
		})
	}
	return out
}
