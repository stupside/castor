package production

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"testing"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/codec"
	"github.com/stupside/castor/services/mediaserver/internal/encoder"
	"github.com/stupside/castor/services/mediaserver/internal/ffmpeg"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

func TestAnOutputTheReceiverRefusesIsTheEncodesOnlyWhereItEncodedWhatWasRefused(t *testing.T) {
	hardware := codec.Encode(codec.VideoEncode{Encoder: encoder.Encoder{Name: "h264_videotoolbox", Hardware: true}})
	sound := codec.Encode(codec.AudioEncode{Codec: media.CodecAAC})
	refused := func(axes media.Axes) error { return fmt.Errorf("validating: %w", &encoding.Mismatch{Refused: axes}) }
	for _, tt := range []struct {
		name     string
		err      error
		opts     encoding.EncodeOptions
		failed   bool
		onDevice bool
	}{
		{
			"a picture made on hardware",
			refused(media.Axes{Video: true}),
			encoding.EncodeOptions{Video: hardware, Audio: codec.CopyAudio()},
			true,
			true,
		},
		{
			"a picture copied as it was",
			refused(media.Axes{Video: true}),
			encoding.EncodeOptions{Video: codec.CopyVideo(), Audio: sound},
			false,
			false,
		},
		{
			"a sound encoded beside a hardware picture",
			refused(media.Axes{Audio: true}),
			encoding.EncodeOptions{Video: hardware, Audio: sound},
			true,
			false,
		},
		{
			"both halves",
			refused(media.Axes{Video: true, Audio: true}),
			encoding.EncodeOptions{Video: hardware, Audio: sound},
			false,
			false,
		},
		{
			"a validation that ran out of time",
			fmt.Errorf("validating encoded output: %w", context.DeadlineExceeded),
			encoding.EncodeOptions{Video: hardware, Audio: sound},
			false,
			false,
		},
	} {
		failed, ok := errors.AsType[*Failure](Validation(tt.err, tt.opts))
		if ok != tt.failed || ok && (failed.Hardware != "") != tt.onDevice {
			t.Errorf("%s: encode failed %t (hardware %t), want %t (hardware %t)", tt.name, ok, ok &&
				failed.Hardware != "", tt.failed, tt.onDevice)
		}
	}
}

func TestAnExitOverTheSourceIsTheEncodesOnlyBySignalOrOnHardware(t *testing.T) {
	if _, err := exec.LookPath("/bin/sh"); err != nil {
		t.Skip("requires a POSIX shell")
	}
	for _, tt := range []struct {
		name     string
		script   string
		hardware bool
		buffered bool
		own      bool
		crashed  bool
	}{
		{name: "an exit over castor's buffer", script: "exit 3", buffered: true, own: true},
		{name: "an exit over the source", script: "exit 3"},
		{name: "an exit of a hardware encode over the source", script: "exit 3", hardware: true, own: true},
		{name: "a signal of its own over the source", script: "kill -SEGV $$", own: true, crashed: true},
		{name: "external termination", script: "kill -TERM $$", hardware: true, own: true},
	} {
		proc, err := ffmpeg.Start(
			t.Context(),
			"/bin/sh",
			ffmpeg.Command{Args: []string{"-c", tt.script}},
			ffmpeg.Options{},
		)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, proc.Stdout)
		hardware := ""
		if tt.hardware {
			hardware = "test"
		}
		failure, own := errors.AsType[*Failure](Result(t.Context(), proc, hardware, tt.buffered))
		if own && failure.Crashed != tt.crashed {
			t.Errorf("%s: crash %t, want %t", tt.name, failure.Crashed, tt.crashed)
		}
		if own != tt.own {
			t.Errorf("%s: the encode's own failure %t, want %t", tt.name, own, tt.own)
		}
	}
}

func TestOnlyAStandaloneFailureQuotesTheEncoderTail(t *testing.T) {
	cause := errors.New("encode failed")
	failure := &Failure{Err: cause, Lines: []string{"old", "one", "two", "three", "four"}}
	if failure.Error() != cause.Error() {
		t.Fatalf("fault already quotes diagnostics: %v", failure)
	}
	standalone := failure.WithLines()
	if !errors.Is(standalone, cause) || standalone.Error() != "encode failed: one | two | three | four" {
		t.Fatalf("standalone diagnostic: %v", standalone)
	}
}
