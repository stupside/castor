// Package production runs encoders and joins their output packagers.
package production

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"

	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
	"github.com/stupside/castor/services/mediaserver/internal/cast/teardown"
	"github.com/stupside/castor/services/mediaserver/internal/ffmpeg"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// Stream owns an encoder and its output packager. Done publishes the final
// result only after packaging and process reaping have both finished.
type Stream struct {
	proc *ffmpeg.Process
	// in is nil when the encoder reads the source itself.
	in  *splice.Cursor
	out *Output
	// hardware names the video encoder, empty for software or copy.
	hardware  string
	done      chan struct{}
	cancel    context.CancelFunc
	interrupt func()
	err       error
}

// Package takes ownership of a running encoder, its input cursor and its output.
func Package(
	parent context.Context,
	proc *ffmpeg.Process,
	in *splice.Cursor,
	hardware string,
	write func(context.Context, io.Reader) error,
) *Stream {
	ctx, cancel := context.WithCancel(parent)
	p := &Stream{
		proc:     proc,
		in:       in,
		out:      &Output{Reader: proc.Stdout},
		hardware: hardware,
		done:     make(chan struct{}),
	}

	releaseIO := sync.OnceFunc(func() {
		if in != nil {
			_ = in.Close()
		}
		_ = proc.Stdout.Close()
	})
	interrupt := sync.OnceFunc(func() {
		proc.Kill()
		releaseIO()
	})
	p.cancel, p.interrupt = cancel, interrupt

	stopped := context.AfterFunc(ctx, interrupt)
	go func() {
		defer close(p.done)
		defer cancel()
		defer func() {
			stopped()
			interrupt()
		}()

		packaging := write(ctx, p.out)
		if packaging != nil {
			proc.Kill()
		}
		releaseIO()

		process := Result(ctx, proc, hardware, in != nil)
		p.err = errors.Join(teardown.Failures(ctx, packaging), process)
	}()

	return p
}

func (p *Stream) Done() <-chan struct{} { return p.done }

func (p *Stream) HardwareEncoder() string { return p.hardware }

// Fed is an encoder castor waits on with buffer left for it to read.
func (p *Stream) Fed() bool {
	select {
	case <-p.done:
		return false
	default:
		return p.in != nil && p.out.Waiting() && p.in.Behind()
	}
}

func (p *Stream) Err() error {
	select {
	case <-p.done:
		return p.err
	default:
		return nil
	}
}

func (p *Stream) Progress() media.Progress { return p.proc.Progress() }

func (p *Stream) Evidence() []string { return p.proc.Evidence().Lines }

// Stop interrupts input, encoding and packaging without waiting for cleanup.
func (p *Stream) Stop() {
	p.cancel()
	p.interrupt()
}

// Wait joins packaging and process cleanup.
func (p *Stream) Wait() error {
	<-p.done
	return p.err
}

func (p *Stream) Close() error {
	p.Stop()
	return p.Wait()
}

// Output is an encoder's output that knows whether castor is blocked reading it.
type Output struct {
	io.Reader
	reading atomic.Bool
}

func (a *Output) Read(p []byte) (int, error) {
	a.reading.Store(true)
	defer a.reading.Store(false)
	return a.Reader.Read(p)
}

func (a *Output) Waiting() bool { return a.reading.Load() }
