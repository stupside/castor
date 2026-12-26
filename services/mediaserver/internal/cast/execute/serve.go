package execute

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/production"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// feed is what a served cast's encoder reads: the read's buffer where there is one, else the program's source.
type feed struct {
	buffered *buffered
	program  media.Program
}

// spliced is whether the plan joins a seamed program itself; a buffer was made one stream by the floor.
func (f feed) spliced() bool { return f.buffered == nil && f.program.Seamed() }

// delivery is what serves a cast: the mechanism the device fetches from, and what writes the bytes it serves.
type delivery struct {
	validated playback.Output
	sink      output.Output
	output    producer
	pub       output.Publication
	// rate changes how the delivery is made while the device plays it, nil for a delivery that cannot.
	rate switchable
	// sought hears each time the device asked for the stream from elsewhere, nil for a stream served from its start only.
	sought <-chan struct{}
	seeks  *playback.SeekConfirmation
	// unserved is why the device was refused the position it last asked for, nil for a delivery that cannot change.
	unserved func() error
}

// switchable is a delivery whose rate can change while the device plays it.
type switchable interface {
	// Switch makes the delivery as the plan for ceiling says from the returned byte on, zero where what was made stands.
	Switch(ctx context.Context, ceiling media.Bitrate) (from int64, err error)
	// Withheld says the delivery is holding itself back for the device.
	Withheld() bool
	// Ceiling is the rate the delivery is made at now, zero for none.
	Ceiling() media.Bitrate
}

// producer is what writes the served bytes, judged by the media it has made rather than bytes a muxer pads.
type producer interface {
	health.Producer
	health.Telemetry
	// Fed is castor waiting on the output with input for it.
	Fed() bool
	// HardwareEncoder names the hardware encoder making what the producer writes now.
	HardwareEncoder() string
}

// validateOutput checks the encoder's actual result, not just its requested flags.
// Probing local artifacts never consumes the receiver's HTTP delivery counters.
func (s *preparation) validateOutput(d delivery, opts encodePlan, f feed) error {
	path := d.sink.Artifact().Path
	if path == "" {
		return fmt.Errorf("encoded delivery has no local artifact to validate")
	}
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()
	expected := playableTracks(opts.Probe.RequiredTracks().Or(s.attempt.Program.RequiredTracks()), s.capabilities)
	if f.buffered != nil {
		expected = expected.Or(f.buffered.expected)
	}

	err := encoding.ValidateOutput(
		ctx, s.Probes.File(path), opts.delivery.Capabilities,
		opts.Format.ContentType, expected, d.output.Done(),
	)
	return production.Validation(err, opts.EncodeOptions)
}

// playableTracks is required without the picture, for a device that plays none.
func playableTracks(required media.TrackRequirements, device media.Capabilities) media.TrackRequirements {
	required.Video = required.Video && device.PlaysPicture()
	return required
}

// live is a feed that arrives at playback pace, which no pause gets ahead of.
func (f feed) live() bool {
	return f.buffered != nil && f.buffered.live || f.program.Live()
}

func (opts encodePlan) opening(f feed) output.Opening {
	format, _ := opts.delivery.Capabilities.Format(opts.Format.ContentType)
	return output.Opening{
		Live:          f.live(),
		Sidecars:      opts.sidecars,
		Format:        opts.Format,
		Headers:       format.ServedHeaders,
		TimeSeek:      format.TimeSeek,
		IdleGrace:     idleGrace,
		WriteDeadline: writeDeadline,
	}
}

func (s *preparation) produce(work string, f feed, opts encodePlan, burn burnRenderer) (delivery, error) {
	dir := filepath.Join(work, "delivery")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return delivery{}, fmt.Errorf("creating the delivery directory: %w", err)
	}
	opening := opts.opening(f)
	encoderOpts := opts.EncodeOptions
	encoderOpts.Format = opts.delivery.Plan.EncoderFormat()

	var stages *stageSpec
	// A burn-in follows one encoder's progress for the whole delivery.
	if f.buffered != nil && burn == nil {
		reader := f.buffered.reader
		if reader.first.index != nil && opts.Format.Cuts != nil && encoderOpts.Format.Cuts != nil {
			stages = s.stageSpec(opts, dir, reader.first)
		}

		if relay, ok := opts.delivery.Plan.(output.Relayer); ok && opts.Verbatim() {
			d, err := s.relay(relay.ServeSpool(opening, reader.first.spool), reader, dir, stages)
			if err == nil {
				slog.InfoContext(s.ctx, "serving the read's buffer without another encoder")
			}
			return d, err
		}
	}

	prepared, err := s.prepareOutput(opts.delivery.Plan, opening, dir)
	if err != nil {
		return delivery{}, err
	}

	var d delivery
	if stages != nil {
		d, err = s.produceChain(f.buffered.reader, encoderOpts, prepared, dir, *stages)
	} else {
		d, err = s.produceOnce(f, encoderOpts, prepared, dir, burn)
	}
	if err != nil {
		return delivery{}, err
	}

	if prepared.WatchStorage != nil {
		s.watchStorage(prepared.WatchStorage)
	}
	return d, nil
}

// prepareOutput acquires storage in the order the attempt must release it in reverse.
func (s *preparation) prepareOutput(plan output.Plan, o output.Opening, dir string) (output.Prepared, error) {
	reservation, err := plan.Reserve(dir)
	if err != nil {
		return output.Prepared{}, err
	}
	if reservation != nil {
		s.scope.Push(reservation)
	}

	prepared, err := plan.Prepare(o, dir)
	if err != nil {
		return output.Prepared{}, err
	}
	s.scope.Push(prepared.Output.Close)
	return prepared, nil
}

// produceOnce runs one encoder over what the cast reads, for as long as the cast lasts.
func (s *preparation) produceOnce(
	f feed,
	encoderOpts encoding.EncodeOptions,
	prepared output.Prepared,
	dir string,
	burn burnRenderer,
) (delivery, error) {
	// Fail a refused publication before starting the encoder.
	pub, err := s.publish(prepared.Output)
	if err != nil {
		return delivery{}, err
	}
	var step func(media.Progress)
	if burn != nil {
		step = burn.Writer(s.ctx)
	}
	var in *splice.Cursor
	if f.buffered != nil {
		if in, err = splice.Open(s.ctx, f.buffered.reader.first.spool, 0, nil, nil); err != nil {
			return delivery{}, err
		}
	}
	encoder := production.Encoder{Path: s.FFmpegPath, Dir: dir}
	proc, err := encoder.Start(s.ctx, encoderOpts, in, step)
	if err != nil {
		if in != nil {
			_ = in.Close()
		}
		return delivery{}, err
	}
	stream := production.Package(s.ctx, proc, in, production.HardwareEncoder(encoderOpts.Video), prepared.Write)
	s.scope.Worker(stream.Stop, stream.Wait)
	return delivery{sink: prepared.Output, output: stream, pub: pub}, nil
}

// publish registers the publication for shutdown before its storage is released.
func (s *preparation) publish(sink output.Output) (output.Publication, error) {
	pub, err := s.Publisher.Publish(s.ctx, sink.Handler())
	if err != nil {
		return nil, err
	}
	s.scope.Publication(pub.Close)
	return pub, nil
}

// relay serves the read's spool until a change of rate or position calls for an encoder.
func (s *preparation) relay(sink output.Output, reader *programRead, dir string, stages *stageSpec) (delivery, error) {
	s.scope.Push(sink.Close)
	if stream, ok := sink.(served); ok && stages != nil {
		a := newAdjustable(s, *stages, dir, stream, sink.Audience(), reader)
		return s.publishAdjustable(sink, a)
	}
	pub, err := s.publish(sink)
	if err != nil {
		return delivery{}, err
	}
	return delivery{sink: sink, output: reader, pub: pub}, nil
}

// publishAdjustable wires seeks before the first request can reach the stream.
func (s *preparation) publishAdjustable(sink output.Output, a *adjustable) (delivery, error) {
	var sought <-chan struct{}
	if runtime := s.attempt.Timeline().Length(); runtime != 0 && a.read.first.timeline {
		sought = a.sought
		if a.stream.SeekWith(runtime, a.Seek) {
			a.seeks = new(playback.SeekConfirmation)
		}
	}
	pub, err := s.publish(sink)
	if err != nil {
		return delivery{}, err
	}
	return delivery{sink: sink, output: a, pub: pub, rate: a, sought: sought, seeks: a.seeks, unserved: a.Unserved}, nil
}

func (d delivery) URL() *url.URL { return d.pub.URL(d.sink.Path()) }

// Storage safety lasts until the attempt releases the published artifacts,
// including the interval after production has naturally completed.
func (s *preparation) watchStorage(watch func(context.Context) error) {
	done := make(chan struct{})
	var result error
	go func() {
		defer close(done)
		if result = watch(s.ctx); result != nil {
			s.stop(result)
		}
	}()
	s.scope.Worker(nil, func() error { <-done; return result })
}

// starved reports whether the device ended on an unfinished read after taking everything it had made, and what that was.
func starved(f feed, d delivery) (made media.Progress, sent int64, ok bool) {
	if f.buffered == nil {
		return made, 0, false
	}
	select {
	case <-f.buffered.reader.Done():
		return made, 0, false
	default:
	}
	audience := d.sink.Audience()
	if audience == nil {
		return made, 0, false
	}
	// A delivery that holds itself back for the device has made what the device took, and no more, by choice.
	if d.rate != nil && d.rate.Withheld() {
		return made, 0, false
	}
	sent = audience.Transfer().Bytes
	made = d.output.Progress()
	return made, sent, made.Bytes > 0 && sent >= made.Bytes
}

const (
	// idleGrace is how long a device that stopped asking is waited for before the delivery is done.
	idleGrace = 30 * time.Second

	// writeDeadline outlasts a stall verdict, so the watch judges a quiet device before an answer's write gives up.
	writeDeadline = health.StallWindow + idleGrace
)

func (s *preparation) stageSpec(opts encodePlan, dir string, reader *pull) *stageSpec {
	// A change of rung requires a shared source clock.
	var rungs *ladder
	if reader.timeline {
		rungs = s.ladder()
	}
	return &stageSpec{
		plan:    s.stagePlan(opts),
		soft:    s.softPlan(opts),
		probe:   func(src *pull) media.ProbeInfo { return s.bufferedFacts(src).Probe },
		encoder: production.Encoder{Path: s.FFmpegPath, Dir: dir},
		pool:    s.Encoders,
		ladder:  rungs,
		warm:    &production.Warmup{},
	}
}

// stagePlan is what each stage of opts' delivery is to do over a read for a ceiling on the rate.
func (s *preparation) stagePlan(opts encodePlan) func(*pull, media.Bitrate) (encoding.EncodeOptions, error) {
	return func(src *pull, ceiling media.Bitrate) (encoding.EncodeOptions, error) {
		facts := s.bufferedFacts(src)
		decided, err := s.decide(opts.delivery.Capabilities, opts.delivery.Plan.Format(), facts, "", false, ceiling, carried(opts.EncodeOptions))
		if err != nil {
			return encoding.EncodeOptions{}, err
		}
		return encoding.EncodeOptions{
			Input:        encoding.FromPipe(opts.delivery.Plan.Pace(false)),
			Format:       opts.delivery.Plan.EncoderFormat(),
			Probe:        facts.Probe,
			Video:        decided.Video,
			Audio:        decided.Audio,
			KeepTimeline: true,
		}, nil
	}
}

// produceChain makes a delivery by encoders in turn over the read's buffer, each cut in where the last stopped.
func (s *preparation) produceChain(
	reader *programRead,
	encoderOpts encoding.EncodeOptions,
	prepared output.Prepared,
	dir string,
	spec stageSpec,
) (delivery, error) {
	stream, ok := prepared.Output.(served)
	if !ok {
		return delivery{}, fmt.Errorf("a delivery made by encoders in turn has an output that cannot be carried on")
	}

	encoderOpts.KeepTimeline = true
	in, err := splice.Open(s.ctx, reader.first.spool, 0, nil, nil)
	if err != nil {
		return delivery{}, err
	}
	proc, err := spec.encoder.Start(s.ctx, encoderOpts, in, nil)
	if err != nil {
		_ = in.Close()
		return delivery{}, err
	}

	a := newAdjustable(s, spec, dir, stream, prepared.Output.Audience(), reader)
	a.current.chain = startStages(s.ctx, a.current.run, reader, newStage(proc, in, reader.first, encoderOpts), 0, 0, a.handed, a.spec, a.Ceiling, prepared.Write)
	return s.publishAdjustable(prepared.Output, a)
}

// carried is the audio codec opts gives the device, which a change of rate keeps.
func carried(opts encoding.EncodeOptions) media.Codec {
	if audio, encoded := opts.Audio.Encode(); encoded {
		return audio.Codec
	}
	return opts.Probe.AudioCodec
}
