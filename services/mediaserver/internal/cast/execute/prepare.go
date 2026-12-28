package execute

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/compose"
	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/subtitle"
)

// preparation builds one presentation within the attempt's context and resource
// scope. It cannot command the device.
type preparation struct {
	*sourceReads
	Publisher    output.Publisher
	Captions     *Captions
	MaxHeight    media.HeightCap
	MaxBitrate   media.Bitrate
	Resolver     recovery.SourceResolver
	capabilities media.Capabilities
	scope        *teardown.Scope
	// stop ends the attempt for a failure of what it stores.
	stop      context.CancelCauseFunc
	subtitles Subtitles
	// caption is the source caption fetched once, nil where none can be shown.
	caption *fetchedCaption
}

func newPreparation(l *lifetime, c Cast, a recovery.Attempt) *preparation {
	p := &preparation{
		sourceReads: &sourceReads{Machinery: c.Machinery, Timelines: c.Timelines, ctx: l.ctx, attempt: a},
		Publisher:   c.Publisher,
		Captions:    c.Captions,
		MaxHeight:   c.MaxHeight,
		MaxBitrate:  c.MaxBitrate,
		Resolver:    c.Resolver,
		scope:       l.scope,
		stop:        l.stop,
	}

	if c.Device != nil {
		p.capabilities = c.Device.Capabilities()
	}
	if c.Transcription != nil && p.capabilities.PlaysPicture() {
		p.subtitles = c.Transcription(l.ctx, a.Rendition.AudioLanguage)
	}
	return p
}

// presentation is what the device is shown, or how far its preparation got. The attempt still owns its resources.
type presentation struct {
	captions []media.Caption
	target   *url.URL
	route
	feed    feed
	reached ran
}

// A handoff never owns local resources. A delivery can only offer the
// output its adapter produced after validation.
type route interface {
	stream() playback.Stream
	local() *delivery
}

type handoff playback.Source

func (h handoff) stream() playback.Stream { return playback.Source(h) }
func (handoff) local() *delivery          { return nil }

func (d *delivery) stream() playback.Stream { return d.validated }
func (d *delivery) local() *delivery        { return d }

// present takes the attempt from its source to what the device can play, stopping at the first step that fails.
func (s *preparation) present() (presentation, error) {
	s.caption = s.fetchCaption()
	// A caption is only ever missed, so what stopped its fetch is asked here.
	if err := s.ctx.Err(); err != nil {
		return presentation{}, err
	}
	p := presentation{
		captions: s.shownCaptions(),
		reached:  ran{began: s.attempt.Program.Start},
	}
	kind := s.compose()
	if kind == compose.Handoff {
		return s.handOff(p)
	}

	work, program, err := s.prepare()
	if err != nil {
		return p, err
	}
	p.feed = feed{program: program}
	var burn *subtitle.CueFile
	if kind == compose.ReadOnce {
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
			burn = subtitle.NewCueFile(work, buf.transcript.Cues())
		}
	}

	opts, err := s.encode(p.feed, burn)
	if err != nil {
		return p, err
	}
	opts.sidecars = p.captions
	d, err := s.produce(work, p.feed, opts, burn)
	if err != nil {
		return p, err
	}
	p.route = &d
	p.reached.reached = health.Opening
	if err := awaitArtifact(s.ctx, d); err != nil {
		return p, wedgedOn(err, d)
	}
	if err := s.validateOutput(d, opts, p.feed); err != nil {
		return p, err
	}
	p.target = d.URL()
	d.validated = opts.delivery.Plan.Stream(s.attempt.Timeline(), d.seeks != nil)
	return p, nil
}

// handOff points the device at the source itself, which acquires nothing here.
func (s *preparation) handOff(p presentation) (presentation, error) {
	primary, ok := s.attempt.Program.PrimaryInput()
	if !ok {
		return p, errors.New("source handoff has no primary input")
	}
	p.target = primary.URL
	p.route = handoff{Timeline: s.attempt.Timeline(), ContentType: primary.ContentType}
	return p, nil
}

func (s *preparation) validateRead(buf *buffered) error {
	if err := gate(s.ctx, buf); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()

	probe := s.Probes.File(buf.reader.first.spool.ProbePath())
	if err := encoding.ValidateTracks(ctx, probe, buf.expected, buf.reader.Done()); err != nil {
		return fmt.Errorf("validating buffered read: %w", err)
	}
	return nil
}

// prepare is the work directory and the program with its followed timelines, which a cast castor serves starts from.
func (s *preparation) prepare() (string, media.Program, error) {
	work, err := os.MkdirTemp("", "castor-")
	if err != nil {
		return "", media.Program{}, fmt.Errorf("creating work directory: %w", err)
	}
	s.scope.Push(func() error { return os.RemoveAll(work) })
	program, unfollow, err := s.follow(s.ctx, s.attempt.Program)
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
