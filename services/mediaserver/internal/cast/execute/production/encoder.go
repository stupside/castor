package production

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
	"github.com/stupside/castor/services/mediaserver/internal/ffmpeg"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// Encoder runs a delivery's processes in their shared working directory.
type Encoder struct {
	Path string
	Dir  string
}

// Start runs one encoder. A nil cursor lets the encoder read the source directly.
func (e Encoder) Start(
	ctx context.Context,
	opts encoding.EncodeOptions,
	in *splice.Cursor,
	step func(media.Progress),
) (*ffmpeg.Process, error) {
	cmd, err := encoding.EncodeArgs(opts)
	if err != nil {
		return nil, fmt.Errorf("building encode args: %w", err)
	}

	slog.DebugContext(ctx, "encoder ffmpeg command", "path", e.Path, "args", cmd.Args)

	options := ffmpeg.Options{WorkDir: e.Dir, Progress: step}
	if in != nil {
		options.Stdin = in
	}
	proc, err := ffmpeg.Start(ctx, e.Path, cmd, options)
	if err != nil {
		return nil, fmt.Errorf("starting transcode: %w", err)
	}
	return proc, nil
}
