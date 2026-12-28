package execute

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/codec"
	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/production"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/outputtest"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
	"github.com/stupside/castor/services/mediaserver/internal/encoder"
	"github.com/stupside/castor/services/mediaserver/internal/encoder/software"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source"
)

// TestTheOutcomeCarriesWhatTheRecoveryLoopClassifies folds each typed ending into the evidence.
func TestTheOutcomeCarriesWhatTheRecoveryLoopClassifies(t *testing.T) {
	playing := ran{reached: health.Playing}

	t.Run("an undelivered stream", func(t *testing.T) {
		short := &health.Undelivered{Handed: 2 * time.Minute, Produced: 2 * time.Hour}
		if e := evidence(playing, fmt.Errorf("delivering the stream: %w", short), false); e.Undelivered != short {
			t.Errorf("evidence Undelivered = %v, want the delivery's own account", e.Undelivered)
		}
	})

	t.Run("a device that went away", func(t *testing.T) {
		gone := &media.Gone{Device: "Living Room", Err: errors.New("no route to host")}
		if e := evidence(
			playing, errors.Join(gone, fmt.Errorf("delivering the stream: %w", context.Canceled)), false,
		); e.DeviceGone != gone {
			t.Error("the evidence does not carry the device's own account")
		}
	})

	t.Run("a watch verdict", func(t *testing.T) {
		verdict := &health.Fault{Kind: health.Dead, Vitals: health.Vitals{Samples: 4}, Evidence: []string{"404"}}
		if e := evidence(playing, verdict, false); e.Verdict != health.Dead || e.Vitals.Samples != 4 ||
			len(e.Lines) != 1 {
			t.Errorf("evidence = %+v, want the verdict, its measurements and its lines", e)
		}
	})
}

// The evidence is read off how the attempt ended, never off flags a step set on the way.
func TestTheEvidenceIsWhatThePipelineReturned(t *testing.T) {
	refusal := errors.New("SOAP 714")
	reader := newProgramRead(&pull{done: make(chan struct{}), proc: finished(t)})
	for _, tt := range []struct {
		name string
		r    ran
		err  error
		want func(recovery.Evidence) bool
	}{
		{"a cast that ended cleanly was delivered", ran{reached: health.Playing}, nil,
			func(e recovery.Evidence) bool { return e.Reached == health.Delivered }},
		{"a device refusing the source itself was handed it", ran{}, &playRefused{err: refusal, source: true},
			func(e recovery.Evidence) bool { return e.Handoff && errors.Is(e.PlayErr, refusal) }},
		{"a device refusing what castor serves was not handed the source", ran{reached: health.Opening},
			&playRefused{err: refusal},
			func(e recovery.Evidence) bool { return !e.Handoff && e.PlayErr != nil }},
		{"a timeline castor could not read is named", ran{}, &timelineUnreadable{err: refusal},
			func(e recovery.Evidence) bool { return errors.Is(e.TimelineErr, refusal) }},
		{"a read that reached its delivery served a proven buffer", ran{reached: health.Opening, reader: reader},
			errors.New("stalled"),
			func(e recovery.Evidence) bool { return e.Buffered && e.Reached == health.Opening }},
		{"a read stopped at its gate served nothing", ran{reached: health.Reading, reader: reader}, errors.New("dead"),
			func(e recovery.Evidence) bool { return !e.Buffered }},
		{"a remux that reached its delivery buffered nothing", ran{reached: health.Opening}, errors.New("stalled"),
			func(e recovery.Evidence) bool { return !e.Buffered }},
	} {
		if e := evidence(tt.r, tt.err, false); !tt.want(e.Evidence) {
			t.Errorf("%s: evidence = %+v", tt.name, e)
		}
	}
}

// Cancellation is read from the context the attempt ran under, not from how its error reads.
func TestACancelledAttemptSaysSo(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		ctx  context.Context
		want bool
	}{{ctx, true}, {t.Context(), false}} {
		dev := &fakeDevice{caps: outputtest.ChromecastLike(media.MP4), ended: true}
		out := Cast{Timelines: direct{}, Outputs: outputtest.Factory(), MaxHeight: 1080, Device: dev}.Run(tc.ctx,
			recovery.Attempt{Program: programFromStream(t, handoffStream())})
		if out.Evidence.Cancelled != tc.want {
			t.Errorf("Cancelled = %v under a context cancelled %v", out.Evidence.Cancelled, tc.want)
		}
	}
}

// headDevice is a device that says where it plays, or that it cannot.
type headDevice struct {
	playback.Device
	at    time.Duration
	known bool
}

func (d *headDevice) Position(context.Context) (time.Duration, bool, bool) {
	return d.at, false, d.known
}

func TestAnEncodeThatFailedHavingPlayedUnwatchedIsPlacedWhereTheDeviceSaysItGot(t *testing.T) {
	encoderFailed := errors.New("encoder: signal: killed")
	played := recovery.Evidence{Reached: health.Playing, EncodeErr: encoderFailed}
	live := recovery.Attempt{Program: media.Program{Inputs: []media.Input{{Fetch: media.Fetch{Live: true}}}}}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tt := range []struct {
		name    string
		ctx     context.Context
		dev     playback.Device
		attempt recovery.Attempt
		e       recovery.Evidence
		placed  bool
		at      time.Duration
	}{
		{
			"a device that says where it plays",
			t.Context(),
			&headDevice{at: 95 * time.Second, known: true},
			recovery.Attempt{},
			played,
			true,
			95 * time.Second,
		},
		{"a device that cannot say", t.Context(), &headDevice{known: false}, recovery.Attempt{}, played, false, 0},
		{
			"a device that says it is at the start",
			t.Context(),
			&headDevice{known: true},
			recovery.Attempt{},
			played,
			false,
			0,
		},
		{"a device with no playhead", t.Context(), &fakeDevice{}, recovery.Attempt{}, played, false, 0},
		{
			"a failure that is not the encode's",
			t.Context(),
			&headDevice{at: time.Minute, known: true},
			recovery.Attempt{},
			recovery.Evidence{Reached: health.Playing},
			false,
			0,
		},
		{
			"an attempt that never played",
			t.Context(),
			&headDevice{at: time.Minute, known: true},
			recovery.Attempt{},
			recovery.Evidence{Reached: health.Opening, EncodeErr: encoderFailed},
			false,
			0,
		},
		{
			"a live program, which resumes at its edge",
			t.Context(),
			&headDevice{at: time.Minute, known: true},
			live,
			played,
			false,
			0,
		},
		{
			"a device that went away",
			t.Context(),
			&headDevice{at: time.Minute, known: true},
			recovery.Attempt{},
			recovery.Evidence{
				Reached:    health.Playing,
				EncodeErr:  encoderFailed,
				DeviceGone: &media.Gone{Device: "salon"},
			},
			false,
			0,
		},
		{
			"a cast the viewer stopped",
			cancelled,
			&headDevice{at: time.Minute, known: true},
			recovery.Attempt{},
			played,
			false,
			0,
		},
		{
			"a place a watch already kept",
			t.Context(),
			&headDevice{at: time.Minute, known: true},
			recovery.Attempt{},
			recovery.Evidence{
				Reached:   health.Playing,
				EncodeErr: encoderFailed,
				Vitals:    health.Vitals{}.WithHead(7 * time.Second),
			},
			true,
			7 * time.Second,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := withPlace(tt.ctx, tt.dev, tt.attempt, tt.e)
			at, placed := got.Vitals.Reached()
			if placed != tt.placed || at != tt.at {
				t.Errorf("the viewer is placed at %s (%t), want %s (%t)", at, placed, tt.at, tt.placed)
			}
		})
	}
}

// provenPool accepts all candidates at probe time. The cast still runs the actual process.
func provenPool(t *testing.T, candidates []encoder.Encoder, families ...encoder.Family) *encoder.Pool {
	t.Helper()
	bin, err := exec.LookPath("true")
	if err != nil {
		t.Skip("no true binary")
	}
	return encoder.NewPool(bin, candidates, families...)
}

func TestAHardwareEncoderThatCrashesOrHangsIsKeptOutOfLaterCasts(t *testing.T) {
	t.Parallel()
	ffmpegPath, ffprobePath := requireFFmpegTools(t)
	faulty, err := filepath.Abs("testdata/ffmpeg-fault")
	if err != nil {
		t.Fatal(err)
	}
	// MPEG-4 forces an encode; noise makes it outweigh the socket buffers.
	stream := sourceOf(t, generateFixture(t, ffmpegPath, "movie.ts", 60, []string{
		"-vf",
		"noise=alls=40:allf=t",
		"-c:v",
		"mpeg4",
		"-c:a",
		"aac",
		"-ac",
		"2",
		"-shortest",
		"-f",
		"mpegts",
	}))

	for _, tt := range []struct {
		name    string
		encoder string
		slow    bool
		retired bool
	}{
		{"one that crashes while playing", "h264_crash", true, true},
		{"one that hangs while playing", "h264_hang", true, true},
		// A picture one encoder refuses says nothing of the next cast's.
		{"one that will not start", "h264_bogus", false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := realCast(&fetchingDevice{caps: dlnaLike(), slow: tt.slow}, faulty, ffprobePath)
			hardware := encoder.Encoder{
				Name:     tt.encoder,
				Codec:    media.CodecH264,
				Hardware: true,
				Flags:    []string{"-pix_fmt", "yuv420p"},
			}
			c.Encoders = provenPool(t, []encoder.Encoder{hardware}, software.Family{Preset: software.Veryfast})
			ctx, cancel := context.WithTimeout(t.Context(), castTimeout)
			defer cancel()
			intent := recovery.Intent{
				Candidates: []*source.Stream{stream},
				Deadline:   testReadDeadline,
				Turns:      &revisions{},
			}
			if err := recovery.Cast(ctx, intent, runnerFunc(c.Run), linkOrigin{t}); err != nil {
				t.Fatalf("the cast failed instead of going on in software: %v", err)
			}
			next, ok := c.Encoders.Best(t.Context(), media.CodecH264, false)
			if !ok || next.Hardware == tt.retired {
				t.Errorf(
					"the next cast encodes with %q (hardware %t), want hardware kept out %t", next.Name, next.Hardware,
					tt.retired,
				)
			}
		})
	}
}

func TestRetiringOneEncoderPreservesOtherHardwareForTheSameCodec(t *testing.T) {
	candidates := []encoder.Encoder{
		{Name: "first", Codec: media.CodecH264, Hardware: true},
		{Name: "second", Codec: media.CodecH264, Hardware: true},
		{Name: "software", Codec: media.CodecH264},
	}
	pool := provenPool(t, candidates)
	for _, want := range candidates {
		got, ok := pool.Best(t.Context(), media.CodecH264, false)
		if !ok || got.Name != want.Name {
			t.Fatalf("selected %q, want %q", got.Name, want.Name)
		}
		if want.Hardware {
			failure := &production.Failure{Hardware: want.Name, Err: &health.Fault{Kind: health.Wedged}}
			evidence(ran{}, failure, true).retire(t.Context(), pool)
			if e, ok := pool.Best(t.Context(), media.CodecH264, false); !ok || e.Name != want.Name {
				t.Fatalf("cancelled attempt retired %q", want.Name)
			}
			evidence(ran{}, failure, false).retire(t.Context(), pool)
		}
	}
}

type retiredEncoders struct {
	Encoders
	names []string
}

func (r *retiredEncoders) Retire(name string) bool {
	r.names = append(r.names, name)
	return true
}

func TestHardwareRetirementUsesEachEncodersOwnFailure(t *testing.T) {
	refusal := &production.Failure{Hardware: "refused", Err: errors.New("bad input")}
	wedged := &production.Failure{Hardware: "wedged", Err: &health.Fault{Kind: health.Wedged}}
	software := &production.Failure{Err: &health.Fault{Kind: health.Wedged}}
	crash := &production.Failure{Hardware: "crashed", Err: errors.New("signal"), Crashed: true}
	stages := fmt.Errorf("joining stages: %w", errors.Join(refusal, crash, wedged))
	for _, tt := range []struct {
		name string
		err  error
		want []string
	}{
		{"unrelated verdict", errors.Join(refusal, software.Err), nil},
		{"software wedge", errors.Join(refusal, software), nil},
		{"hardware wedge", errors.Join(refusal, wedged), []string{"wedged"}},
		{"earlier failure before two faulty encoders", stages, []string{"crashed", "wedged"}},
		{"reported again at cleanup", errors.Join(wedged, refusal, wedged), []string{"wedged"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pool := new(retiredEncoders)
			evidence(ran{}, tt.err, false).retire(t.Context(), pool)
			slices.Sort(pool.names)
			if !slices.Equal(pool.names, tt.want) {
				t.Fatalf("retired %v, want %v", pool.names, tt.want)
			}
		})
	}
}

// A rejected rate change never joins the active chain. Its encoder still ran.
func TestFailedCutRetiresOnlyCrashedHardware(t *testing.T) {
	if _, err := exec.LookPath("/bin/sh"); err != nil {
		t.Skip("requires a POSIX shell")
	}
	for _, tt := range []struct {
		name, script        string
		hardware, cancelled bool
		want                []string
	}{
		{"hardware crash", "kill -SEGV $$", true, false, []string{"candidate"}},
		{"ordinary refusal", "exit 1", true, false, nil},
		{"software crash", "kill -SEGV $$", false, false, nil},
		{"cancelled change", "kill -SEGV $$", true, true, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "encoder")
			if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+tt.script+"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			pool := new(retiredEncoders)
			s := servingAttempt(t, bin)
			s.Encoders = pool
			src := gateFixture(t).reader.first
			src.spool.CloseWrite(nil)
			opts := verbatim()
			opts.Video = codec.Encode(codec.VideoEncode{
				Encoder: encoder.Encoder{Name: "candidate", Codec: media.CodecH264, Hardware: tt.hardware},
			})
			spec := s.stageSpec(testEncoding(t, opts), dir, src)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.cancelled {
				cancel()
			}
			_, err := cutStage(ctx, s.ctx, src, *spec, opts, splice.Cut{}, nil)
			if err == nil {
				t.Fatal("failed stage accepted")
			}
			if !tt.cancelled {
				failure, ok := errors.AsType[*production.Failure](err)
				if !ok || failure.Crashed != (tt.script != "exit 1") {
					t.Fatalf("unexpected stage failure: %v", err)
				}
			}
			if !slices.Equal(pool.names, tt.want) {
				t.Fatalf("retired %v, want %v", pool.names, tt.want)
			}
		})
	}
}
