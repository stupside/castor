package execute

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/codec"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/storage"
	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
	"github.com/stupside/castor/services/mediaserver/internal/ffmpeg"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source"
)

type pull struct {
	// pcm is the transcription's feed and pcmOut its write end, both nil where the read tees none.
	pcm    io.ReadCloser
	pcmOut *io.PipeWriter

	floor codec.Plan
	// probe is what the source was measured to hold, reused by a read of it from elsewhere.
	probe media.ProbeInfo
	spool *storage.Spool
	// timeline is a read keeping the source's clock, so its media is counted from its keyframes: ffmpeg's account starts at the first picture's time.
	timeline bool
	// index lists the spool's keyframes, which a delivery cuts at; nil for a live read, which keeps no past.
	index *splice.Index
	proc  *ffmpeg.Process

	stop context.CancelCauseFunc
	// own releases this read alone, once no encoder is left on it; nil for one whose buffer may be served as it is, released with the delivery.
	own *teardown.Scope
	// begins is where in the program the read started.
	begins time.Duration
	// rung is the version of the program it reads, zero where the source has one.
	rung source.Rendition

	// done is closed once this read has ended, publishing err with it.
	done chan struct{}
	err  error
}

// pullSpec is everything one upstream read starts with.
type pullSpec struct {
	live       bool
	ffmpegPath string
	source     encoding.ProgramSource
	probe      media.ProbeInfo
	spoolPath  string
	floor      codec.Plan
	// pcmRate is the rate of the PCM tee a transcription reads, zero for none.
	pcmRate int
	// keepTimeline keeps the source's clock, so the read can be carried on from another rung of the same program.
	keepTimeline bool
	begins       time.Duration
	rung         source.Rendition
	// index is to list the keyframes of what is read, nil for a live read, which keeps no past.
	index *splice.Index
}

func startPull(parent context.Context, spec pullSpec) (*pull, error) {
	ctx, stop := context.WithCancelCause(parent)
	openSpool := storage.NewSpool
	if spec.live {
		openSpool = storage.NewLiveSpool
	}
	sp, err := openSpool(spec.spoolPath)
	if err != nil {
		stop(nil)
		return nil, err
	}
	var (
		pcm    io.ReadCloser
		pcmOut *io.PipeWriter
	)
	if spec.pcmRate > 0 {
		r, w := io.Pipe()
		pcm, pcmOut = r, w
	}
	proc, err := startPuller(ctx, spec, pcmOut)
	if err != nil {
		stop(nil)
		sp.CloseWrite(err)
		_ = sp.Close()
		if pcmOut != nil {
			_ = pcmOut.CloseWithError(err)
			_ = pcm.Close()
		}
		return nil, err
	}
	p := &pull{
		pcm:      pcm,
		pcmOut:   pcmOut,
		floor:    spec.floor,
		probe:    spec.probe,
		spool:    sp,
		proc:     proc,
		stop:     stop,
		begins:   spec.begins,
		rung:     spec.rung,
		index:    spec.index,
		timeline: spec.keepTimeline,
		done:     make(chan struct{}),
	}

	go p.run(ctx)
	return p, nil
}

// errReplaced stops a read whose place another has taken.
var errReplaced = errors.New("another read took its place")

// startPuller runs the read's ffmpeg, teeing PCM into pcmOut where there is one.
func startPuller(ctx context.Context, spec pullSpec, pcmOut *io.PipeWriter) (*ffmpeg.Process, error) {
	cmd, err := encoding.PullArgs(encoding.PullOptions{
		Source:        spec.source,
		Probe:         spec.probe,
		Video:         spec.floor.Video,
		Audio:         spec.floor.Audio,
		Verbose:       slog.Default().Enabled(ctx, slog.LevelDebug),
		PCMSampleRate: spec.pcmRate,
		KeepTimeline:  spec.keepTimeline,
	})
	if err != nil {
		return nil, fmt.Errorf("building the puller command line: %w", err)
	}

	var opts ffmpeg.Options
	// Set only when there is a tee: a nil *PipeWriter in the field would read as a consumer.
	if pcmOut != nil {
		opts.PCM = pcmOut
	}
	proc, err := ffmpeg.Start(ctx, spec.ffmpegPath, cmd, opts)
	if err != nil {
		return nil, fmt.Errorf("starting puller ffmpeg: %w", err)
	}

	// Full invocation at debug so the pull can be reproduced by hand.
	slog.DebugContext(ctx, "puller ffmpeg command", "path", spec.ffmpegPath, "args", cmd.Args)
	return proc, nil
}

func (p *pull) run(ctx context.Context) {
	defer close(p.done)
	// The read owns this pipe. Cancellation must unblock the PCM tee even if
	// transcription has stopped consuming but has not returned yet.
	if p.pcmOut != nil {
		closePCM := sync.OnceFunc(func() { _ = p.pcmOut.CloseWithError(ctx.Err()) })
		stop := context.AfterFunc(ctx, closePCM)
		defer func() {
			if !stop() {
				closePCM()
			}
			_ = p.pcmOut.CloseWithError(p.err)
		}()
	}

	var spooled io.Writer = p.spool
	if p.index != nil {
		// The spool first: a cut is only listed once its bytes can be read.
		spooled = io.MultiWriter(p.spool, p.index)
		defer p.index.Close()
	}
	_, err := io.Copy(spooled, p.proc.Stdout)
	if err != nil {
		// A reader nobody drains blocks on its pipe, so Wait would never return.
		p.proc.Kill()
	}
	// A clean exit is not a complete read: the demuxer skips or truncates media and still exits 0.
	processErr := errors.Join(p.proc.Wait(), p.proc.SilentFailure())
	if p.proc.Evidence().ExitStatus < 0 {
		// Castor killed it, and nobody waits for the media it was missing any more.
		processErr = nil
	}
	if context.Cause(ctx) == errReplaced {
		// Stopped on purpose, so what it made is whole as far as it goes.
		p.spool.CloseWrite(nil)
		return
	}
	err = teardown.Failures(ctx, errors.Join(err, processErr))
	if err != nil {
		err = fmt.Errorf("upstream pull: %w", err)
	}
	p.err = err
	// A stopped read is truncated: a killed ffmpeg ends its copy as cleanly as a finished one.
	p.spool.CloseWrite(cmp.Or(err, ctx.Err()))

	if err == nil && ctx.Err() == nil {
		slog.InfoContext(ctx, "upstream pull complete", "spooled_bytes", p.spool.Size())
	}
}

// progress is what this read has made, counted from where it began.
func (p *pull) progress() media.Progress {
	made := p.proc.Progress()
	if p.timeline {
		made.Position = p.index.Extent()
	}
	return made
}

// clockAt is the time its clock says where the program is at, once its picture began.
func (p *pull) clockAt(at time.Duration) time.Duration {
	origin, _ := p.index.First()
	return origin + at - p.begins
}

// programAt is where the program is when its clock says pts.
func (p *pull) programAt(pts time.Duration) time.Duration {
	origin, _ := p.index.First()
	return p.begins + pts - origin
}

// joined waits for the read to end, and is how its owner releases it.
func (p *pull) joined() error {
	<-p.done
	return p.err
}

// retire releases a read of its own scope, once nothing reads what it made; another is released with the delivery.
func (p *pull) retire() {
	if p.own != nil {
		p.own.Retire()
	}
}
