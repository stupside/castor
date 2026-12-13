package production

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/codec"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/storage"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
	"github.com/stupside/castor/services/mediaserver/internal/ffmpeg"
)

// HardwareEncoder names the hardware encoder making video's picture.
func HardwareEncoder(video codec.Track[codec.VideoEncode]) string {
	encode, ok := video.Encode()
	if ok && encode.Encoder.Hardware {
		return encode.Encoder.Name
	}
	return ""
}

// Result is how proc ended.
func Result(ctx context.Context, proc *ffmpeg.Process, hardware string, buffered bool) error {
	err := cmp.Or(proc.Wait(), proc.SilentFailure())
	if ctx.Err() == nil && errors.Is(err, storage.ErrSpoolExpired) {
		return fmt.Errorf("encoder input expired: %w", err)
	}
	err = teardown.Failures(ctx, err)
	evidence := proc.Evidence()
	if err == nil || evidence.ExitStatus < 0 {
		return nil
	}
	err = fmt.Errorf("encoder: %w", err)
	// An ffmpeg reading the source exits on the source's failure as on its own, so only a hardware encode is retried on its exit.
	if evidence.ExitStatus > 0 && (buffered || evidence.Signaled || hardware != "") {
		// The cast's fault quotes the encoder's lines itself.
		return &Failure{Err: err, Hardware: hardware, Lines: evidence.Lines, Crashed: evidence.Crashed()}
	}
	return quoting(err, evidence.Lines)
}

// quoting is err followed by the encoder's last lines, where no fault quotes them beside it.
func quoting(err error, lines []string) error {
	if err == nil || len(lines) == 0 {
		return err
	}
	return fmt.Errorf("%w: %s", err, strings.Join(lines[max(0, len(lines)-4):], " | "))
}

// Failure is an encode failing on its own account.
type Failure struct {
	Err      error
	Hardware string
	Lines    []string
	Crashed  bool
}

func (e *Failure) Error() string { return e.Err.Error() }

func (e *Failure) Unwrap() error { return e.Err }

// Validation types err as the encode's own where it refuses a half opts encoded.
func Validation(err error, opts encoding.EncodeOptions) error {
	mismatch, ok := errors.AsType[*encoding.Mismatch](err)
	// Both refused may be their pairing, not the encode.
	if !ok || mismatch.Refused.Video && mismatch.Refused.Audio {
		return err
	}
	_, encodedVideo := opts.Video.Encode()
	_, encodedAudio := opts.Audio.Encode()
	refusedVideo := encodedVideo && mismatch.Refused.Video
	refusedAudio := encodedAudio && mismatch.Refused.Audio
	if !refusedVideo && !refusedAudio {
		return err
	}
	failed := &Failure{Err: err}
	if refusedVideo {
		failed.Hardware = HardwareEncoder(opts.Video)
	}
	return failed
}

// WithLines includes the encoder's diagnostics when there is no separate fault report.
func (e *Failure) WithLines() error { return quoting(e, e.Lines) }
