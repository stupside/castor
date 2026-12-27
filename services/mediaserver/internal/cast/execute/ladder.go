package execute

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source"
)

// ladder is the versions of a program its source published, and reads them while the device plays.
type ladder struct {
	reads     *sourceReads
	resolver  recovery.SourceResolver
	maxHeight media.HeightCap
	stream    *source.Stream
	rungs     []source.Rendition
}

// rungs is the versions of its program a cast can move between: those that declared what they weigh and the cast admits.
func (s *preparation) rungs() []source.Rendition {
	a := s.attempt
	if s.Resolver == nil || a.Stream == nil || a.Rendition.Bitrate == 0 {
		return nil
	}
	var usable []source.Rendition
	for _, r := range a.Origin.Renditions {
		// A rung in another language would change what the viewer hears.
		if r.Bitrate > 0 && s.MaxHeight.Admits(r.Height) && r.AudioLanguage == a.Rendition.AudioLanguage {
			usable = append(usable, r)
		}
	}
	if len(usable) < 2 {
		return nil
	}
	return usable
}

// ladder is nil where the cast has one version of its program.
func (s *preparation) ladder() *ladder {
	rungs := s.rungs()
	if rungs == nil {
		return nil
	}
	return &ladder{
		reads: s.sourceReads, resolver: s.Resolver, maxHeight: s.MaxHeight,
		stream: s.attempt.Stream, rungs: rungs,
	}
}

// choose is the rung to read for ceiling when it is not current: the heaviest the ceiling admits, else the lightest there is.
func (l *ladder) choose(current source.Rendition, ceiling media.Bitrate) (source.Rendition, bool) {
	best := source.Origin{Renditions: l.rungs}.Choose(l.maxHeight, ceiling, source.ByBitrate)
	return best, !best.Is(current)
}

// drop leaves rung out of every later choice.
func (l *ladder) drop(rung source.Rendition) {
	l.rungs = slices.DeleteFunc(l.rungs, rung.Is)
}

// program is rung's, resolved again.
func (l *ladder) program(ctx context.Context, rung source.Rendition) (media.Program, error) {
	resolved, err := l.resolver.Resolve(ctx, l.stream, rung, 0)
	if err != nil {
		return media.Program{}, fmt.Errorf("reading the rung: %w", err)
	}
	return resolved.Program, nil
}

// open starts reading rung from the program time at into spool, on the clock of the read it takes over from, in a scope of its own within run.
func (l *ladder) open(ctx context.Context, run *teardown.Scope, rung source.Rendition, at time.Duration, from *pull, spool string) (*pull, error) {
	program, err := l.program(ctx, rung)
	if err != nil {
		return nil, err
	}
	own := run.Child()
	read, _, err := l.reads.at(ctx, own, program, rung, at, from, spool, nil)
	if err != nil {
		return nil, errors.Join(err, own.Release())
	}
	read.own = own
	return read, nil
}
