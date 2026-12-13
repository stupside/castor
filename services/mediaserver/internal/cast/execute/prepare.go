package execute

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/compose"
	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/subtitle"
)

// preparation builds one presentation within the attempt's context and resource
// scope. It cannot command the device or transition the attempt state machine.
type preparation struct {
	Machinery
	Publisher    output.Publisher
	Timelines    Timelines
	Captions     *Captions
	MaxHeight    media.HeightCap
	MaxBitrate   media.Bitrate
	Resolver     recovery.SourceResolver
	capabilities media.Capabilities
	ctx          context.Context
	attempt      recovery.Attempt
	scope        *teardown.Scope
	failures     chan<- error
	subtitles    Subtitles
	// caption is the source caption fetched once, nil where none can be shown.
	caption *fetchedCaption
}

func newPreparation(ctx context.Context, c Cast, a recovery.Attempt, scope *teardown.Scope, failures chan<- error) *preparation {
	p := &preparation{
		Machinery:  c.Machinery,
		Publisher:  c.Publisher,
		Timelines:  c.Timelines,
		Captions:   c.Captions,
		MaxHeight:  c.MaxHeight,
		MaxBitrate: c.MaxBitrate,
		Resolver:   c.Resolver,
		ctx:        ctx,
		attempt:    a,
		scope:      scope,
		failures:   failures,
	}

	if c.Device != nil {
		p.capabilities = c.Device.Capabilities()
	}
	if c.Transcription != nil {
		p.subtitles = c.Transcription(ctx, a.Rendition.AudioLanguage)
	}
	return p
}

// presentation is the result of preparation, handed to the coordinator only
// after preparation returns. Its resources remain in the attempt's ownership.
type presentation struct {
	captions    []media.Caption
	target      *url.URL
	contentType string
	segments    string
	// embeddedCaptions is a playlist that lists the generated captions itself.
	embeddedCaptions bool
	source           bool
	// runtime is what is left of the program from where the attempt begins, zero where the source declared none.
	runtime time.Duration
	// live is a program with no end, which has no runtime.
	live      bool
	readiness presentationReadiness
	delivery  *delivery
	feed      feed
	reached   ran
}

// inspectedPresentation retains the selected reading and any validated local
// buffer. Only this result can be passed to output planning.
type inspectedPresentation struct {
	presentation
	kind compose.Kind
	work string
	burn burnRenderer
}

// plannedPresentation binds codec and delivery decisions to their input.
type plannedPresentation struct {
	inspectedPresentation
	options encodePlan
}

func (s *preparation) inspectPresentation() (inspectedPresentation, error) {
	if err := s.ctx.Err(); err != nil {
		return inspectedPresentation{}, err
	}

	s.caption = s.fetchCaption()
	if err := s.ctx.Err(); err != nil {
		return inspectedPresentation{}, err
	}

	p := inspectedPresentation{
		kind:     s.compose(),
		runtime:  s.attempt.Runtime(),
		live:     s.attempt.Live(),
		reached:  ran{began: s.attempt.Program.Start},
		captions: s.shownCaptions(),
	}
	if p.kind == compose.Handoff {
		primary, _ := s.attempt.Program.PrimaryInput()
		p.target, p.contentType, p.source = primary.URL, primary.ContentType, true
		return p, nil
	}

	work, program, err := s.prepare()
	if err != nil {
		return p, err
	}
	p.work = work
	if p.kind != compose.ReadOnce {
		p.feed = feed{program: program}
		return p, nil
	}

	buf, err := s.read(work, program)
	if err != nil {
		return p, err
	}
	p.reached.reached, p.reached.reader = health.Reading, buf.reader
	if err := s.validateRead(buf); err != nil {
		return p, err
	}

	p.feed = feed{buffered: buf}
	if _, native := s.nativeOutput(p.feed); buf.transcript != nil && !native {
		p.burn = subtitle.NewCueFile(work, buf.transcript.Cues())
	}
	return p, nil
}

func (s *preparation) validateRead(buf *buffered) error {
	if err := gate(s.ctx, buf); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()

	probe := s.Probes.File(buf.reader.spool.ProbePath())
	if err := encoding.ValidateTracks(ctx, probe, buf.expected, buf.reader.Done()); err != nil {
		return fmt.Errorf("validating buffered read: %w", err)
	}
	return nil
}

func (s *preparation) planPresentation(inspected inspectedPresentation) (plannedPresentation, error) {
	p := plannedPresentation{inspectedPresentation: inspected}
	if err := s.ctx.Err(); err != nil {
		return p, err
	}
	if p.kind == compose.Handoff {
		p.readiness = sourceEligible
		return p, nil
	}

	opts, err := s.encode(p.feed, p.burn)
	if err != nil {
		return p, err
	}
	opts.sidecars = p.captions
	p.options = opts
	return p, nil
}

func (s *preparation) producePresentation(planned plannedPresentation) (presentation, error) {
	p := planned.presentation
	if err := s.ctx.Err(); err != nil {
		return p, err
	}

	d, err := s.produce(planned.work, p.feed, planned.options, planned.burn)
	if err != nil {
		return p, err
	}

	p.delivery = &d
	p.reached.reached = health.Opening
	if err := awaitArtifact(s.ctx, d); err != nil {
		return p, wedgedOn(err, d)
	}
	if err := s.validateOutput(d, planned.options, p.feed); err != nil {
		return p, err
	}

	p.target, p.contentType, p.segments = d.URL(), planned.options.Format.ContentType, planned.options.Format.Segments
	p.embeddedCaptions = planned.options.captioned
	p.readiness = outputValidated
	return p, nil
}

// prepare is the work directory and the program with its followed timelines, which a cast castor serves starts from.
func (s *preparation) prepare() (string, media.Program, error) {
	work, err := os.MkdirTemp("", "castor-")
	if err != nil {
		return "", media.Program{}, fmt.Errorf("creating work directory: %w", err)
	}
	s.scope.Push(func() error { return os.RemoveAll(work) })
	program, unfollow, err := s.follow(s.attempt.Program)
	if err != nil {
		return "", media.Program{}, err
	}
	s.scope.Push(unfollow)
	return work, program, nil
}

// compose is the kind of cast this attempt calls for.
func (s *preparation) compose() compose.Kind {
	shape := compose.Shape{
		Device:     s.playbackCapabilities(),
		Program:    s.attempt.Program,
		Delivery:   s.attempt.Delivery,
		Height:     s.attempt.SelfFetchHeight(),
		MaxHeight:  s.MaxHeight,
		MaxBitrate: s.MaxBitrate,
		Rate:       s.attempt.SelfFetchRate(),
	}
	kind := compose.For(shape)
	// Requested transcription needs a buffered PCM feed whenever no usable
	// native captions are shown, including sources that publish no caption track.
	if s.transcribing() {
		kind = compose.ReadOnce
	}
	slog.InfoContext(s.ctx, "cast composition", "composition", string(kind))
	return kind
}

// transcribing is a cast whose subtitles castor makes from the sound, since the source shows none.
func (s *preparation) transcribing() bool { return s.subtitles != nil && s.caption == nil }

// follow points the inputs whose timelines castor keeps at castor's republished playlists, which unfollow gives back.
func (s *preparation) follow(program media.Program) (followed media.Program, unfollow func() error, err error) {
	followed, unfollow, err = s.Timelines.Republish(s.ctx, program)
	if err != nil {
		return media.Program{}, nil, &timelineUnreadable{err: err}
	}
	return followed, unfollow, nil
}

// timelineUnreadable is a source whose timeline castor must keep and could not read.
type timelineUnreadable struct{ err error }

func (e *timelineUnreadable) Error() string {
	return "following the source's timeline: " + e.err.Error()
}

func (e *timelineUnreadable) Unwrap() error { return e.err }

type preparer interface {
	inspectPresentation() (inspectedPresentation, error)
	planPresentation(inspectedPresentation) (plannedPresentation, error)
	producePresentation(plannedPresentation) (presentation, error)
}

// A single worker owns the pending result during each phase. The coordinator
// reads it only after receiving the completion event or joining the worker.
type preparationJob struct {
	newPreparer func() preparer
	builder     preparer
	pending     plannedPresentation
}

func (j *preparationJob) inspect() error {
	j.builder = j.newPreparer()
	result, err := j.builder.inspectPresentation()
	j.pending.inspectedPresentation = result
	return err
}

func (j *preparationJob) plan() error {
	result, err := j.builder.planPresentation(j.pending.inspectedPresentation)
	j.pending = result
	return err
}

func (j *preparationJob) produce() error {
	result, err := j.builder.producePresentation(j.pending)
	j.pending.presentation = result
	return err
}
