package execute

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/inspection"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source"
)

// sourceReads opens reads of an attempt's source, both to prepare a delivery and to change it while it plays.
type sourceReads struct {
	Machinery
	Timelines Timelines
	ctx       context.Context
	attempt   recovery.Attempt
}

// open is how ffmpeg reads program on the attempt's fetch terms.
func (s *sourceReads) open(program media.Program) (encoding.ProgramSource, error) {
	return encoding.NewProgramSource(program, s.attempt.Fetch, s.Binary, s.InputArgs)
}

// follow points the inputs whose timelines castor keeps at castor's republished playlists, which unfollow gives back; ctx bounds only opening them.
func (s *sourceReads) follow(ctx context.Context, program media.Program) (followed media.Program, unfollow func() error, err error) {
	serving, stop := context.WithCancel(s.ctx)
	detach := context.AfterFunc(ctx, stop)
	followed, release, err := s.Timelines.Republish(serving, program)
	opened := detach()
	if err != nil {
		stop()
		return media.Program{}, nil, &timelineUnreadable{err: err}
	}
	unfollow = func() error {
		defer stop()
		return release()
	}
	if !opened {
		return media.Program{}, nil, errors.Join(context.Cause(ctx), unfollow())
	}
	return followed, unfollow, nil
}

// timelineUnreadable is a source whose timeline castor must keep and could not read.
type timelineUnreadable struct{ err error }

func (e *timelineUnreadable) Error() string {
	return "following the source's timeline: " + e.err.Error()
}

func (e *timelineUnreadable) Unwrap() error { return e.err }

// at starts reading program, as rung, from start into spool on the clock of from, released with rel; a known probe of the program spares measuring it again.
func (s *sourceReads) at(
	ctx context.Context,
	rel *teardown.Scope,
	program media.Program,
	rung source.Rendition,
	start time.Duration,
	from *pull,
	spool string,
	known *media.ProbeInfo,
) (_ *pull, first splice.Cut, err error) {
	program.Start = start
	followed, unfollow, err := s.follow(ctx, program)
	if err != nil {
		return nil, first, err
	}
	var pulled *pull
	defer func() {
		if pulled == nil {
			err = errors.Join(err, unfollow())
		}
	}()
	read, err := s.open(followed)
	if err != nil {
		return nil, first, err
	}
	var probe media.ProbeInfo
	if known != nil {
		probe = *known
	} else {
		measured := inspection.Measure(ctx, "the source this cast reads again", s.Probes.Source(followed, read.ProbeInputs()))
		if !measured.Complete {
			return nil, first, fmt.Errorf("the source could not be measured to read it again")
		}
		probe = measured.Probe
	}
	followed = inspection.Align(followed, probe.InputStarts)
	if read, err = s.open(followed); err != nil {
		return nil, first, err
	}
	pulled, err = startPull(s.ctx, pullSpec{
		ffmpegPath:   s.FFmpegPath,
		source:       read,
		probe:        probe,
		spoolPath:    spool,
		floor:        from.floor,
		keepTimeline: true,
		rung:         rung,
		index:        splice.NewIndexNear(encoding.SpoolFormat.Cuts.Scanner(), from.clockAt(start)),
	})
	if err != nil {
		return nil, first, err
	}
	rel.Push(pulled.spool.Close)
	// The program's read reports how it ended while it speaks for the cast; releasing it only waits.
	rel.Worker(func() { pulled.stop(nil) }, func() error { <-pulled.done; return nil })
	// The timeline serves only this read, so it is given back once another read replaces it, not with rel.
	unfollowed := make(chan error, 1)
	go func() { <-pulled.done; unfollowed <- unfollow() }()
	rel.Worker(nil, func() error { return <-unfollowed })
	first, err = nextCut(ctx, pulled, 0)
	if err != nil {
		pulled.stop(nil)
		return nil, first, errors.Join(err, pulled.joined())
	}
	// A seek can land at the beginning of the segment containing start.
	pulled.begins = from.programAt(first.PTS)
	return pulled, first, nil
}
