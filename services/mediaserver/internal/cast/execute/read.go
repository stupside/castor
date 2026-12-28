package execute

import (
	"context"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/codec"
	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/inspection"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// buffered is a read into castor's own spool, and the transcription it feeds (nil where it feeds none).
type buffered struct {
	reader     *programRead
	transcript Transcript
	expected   media.TrackRequirements
	// captionVideoOffset locates the first video sample on the PCM timeline.
	// An unknown clock cannot safely carry separately timed generated captions.
	captionVideoOffset *time.Duration
	// live is a read of an edge that arrives at 1x, which no pause gets ahead of.
	live bool
}

// captions is the generated captions a delivery may carry, nil where there are none to carry.
func (b *buffered) captions() *output.Captions {
	if b == nil || b.transcript == nil || b.captionVideoOffset == nil {
		return nil
	}
	return &output.Captions{
		Cues:        b.transcript.Cues(),
		VideoOffset: *b.captionVideoOffset,
		Language:    b.transcript.Language(),
	}
}

// read buffers program under its own context, so releasing it stops the read and its transcription before the work dir goes.
func (s *preparation) read(work string, program media.Program) (*buffered, error) {
	ctx, stop := context.WithCancel(s.ctx)
	source, err := s.open(program)
	if err != nil {
		stop()
		return nil, err
	}
	facts := inspection.Measure(ctx, "the source this cast buffers", s.Probes.Source(program, source.ProbeInputs()))
	program = inspection.Align(program, facts.Probe.InputStarts)
	if source, err = s.open(program); err != nil {
		stop()
		return nil, err
	}

	floor, err := codec.Floor(ctx, codec.Inputs{
		Caps:      s.capabilities,
		Probe:     facts.Probe,
		Measured:  facts.Complete,
		Into:      encoding.SpoolFormat,
		Decode:    s.attempt.Decode,
		MaxHeight: s.MaxHeight,
		Spliced:   program.Seamed(),
		Encoders:  s.bestEncoder,
		Software:  s.attempt.Software,
	})
	if err != nil {
		stop()
		return nil, err
	}
	logRefusals(ctx, floor)

	transcript := s.transcription(ctx, facts, s.attempt.Program)
	var pcmRate int
	if transcript != nil {
		pcmRate = transcript.SampleRate()
	}
	live := program.Live()
	var index *splice.Index
	if !live {
		index = splice.NewIndex(encoding.SpoolFormat.Cuts.Scanner())
	}
	pulled, err := startPull(ctx, pullSpec{
		live:       live,
		ffmpegPath: s.FFmpegPath,
		source:     source,
		probe:      facts.Probe,
		spoolPath:  filepath.Join(work, "spool"+encoding.SpoolFormat.Extension),
		floor:      floor,
		pcmRate:    pcmRate,
		// A read carried on from another rung or position keeps the source's clock; a seamed program has none, each seam restarts it.
		keepTimeline: !live && transcript == nil && !program.Seamed(),
		begins:       program.Start,
		rung:         s.attempt.Rendition,
		index:        index,
	})
	if err != nil {
		stop()
		return nil, err
	}

	var transcribing sync.WaitGroup
	if transcript != nil {
		transcribing.Go(func() { transcript.Run(ctx, pulled.pcm) })
	}
	s.scope.Push(pulled.spool.Close)
	s.scope.Worker(stop, func() error {
		err := pulled.joined()
		transcribing.Wait()
		return err
	})
	var videoOffset *time.Duration
	if track, ok := program.Track(media.TrackVideo); ok && facts.Probe.VideoStartOffset != nil {
		offset := *facts.Probe.VideoStartOffset + program.Offsets[track.Input]
		videoOffset = &offset
	}
	expected := playableTracks(facts.Probe.RequiredTracks().Or(s.attempt.Program.RequiredTracks()), s.capabilities)
	return &buffered{
		reader:             newProgramRead(pulled),
		transcript:         transcript,
		expected:           expected,
		captionVideoOffset: videoOffset,
		live:               live,
	}, nil
}

// transcription reads sound once; native subtitles and burn-in consume the same cues.
func (s *preparation) transcription(ctx context.Context, facts inspection.Facts, program media.Program) Transcript {
	if s.subtitles == nil {
		return nil
	}
	if s.caption != nil {
		slog.InfoContext(ctx, "no transcribed subtitles for this cast: the source's own captions are shown")
		return nil
	}
	if !facts.HasAudio(program) {
		slog.InfoContext(ctx, "no subtitles for this cast: nothing shows the source carries sound")
		return nil
	}
	return s.subtitles(ctx)
}
