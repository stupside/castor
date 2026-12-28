package production

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/output/storage"
	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
	"github.com/stupside/castor/services/mediaserver/internal/ffmpeg"
)

func awaitProduction(t *testing.T, p *Stream) {
	t.Helper()
	select {
	case <-p.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("production did not join")
	}
}

func TestProductionDoneIncludesProcessResult(t *testing.T) {
	input, send := io.Pipe()
	defer input.Close()
	defer send.Close()
	proc, err := ffmpeg.Start(
		t.Context(),
		"/bin/sh",
		ffmpeg.Command{Args: []string{"-c", "exec 1>&-; read line; exit 7"}},
		ffmpeg.Options{Stdin: input},
	)
	if err != nil {
		t.Fatal(err)
	}
	packaged := make(chan struct{})
	p := Package(t.Context(), proc, nil, "", func(_ context.Context, r io.Reader) error {
		_, err := io.Copy(io.Discard, r)
		close(packaged)
		return err
	})
	t.Cleanup(func() {
		_ = input.Close()
		_ = p.Close()
	})
	<-packaged
	select {
	case <-p.Done():
		t.Fatal("stdout EOF published completion before the process exited")
	default:
	}
	_ = send.Close()
	awaitProduction(t, p)
	if p.Err() == nil || !strings.Contains(p.Err().Error(), "exit status 7") {
		t.Fatalf("final result = %v", p.Err())
	}
}

func TestProductionCancellationInterruptsAndJoinsPackager(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	proc, err := ffmpeg.Start(ctx, "/bin/sh", ffmpeg.Command{Args: []string{"-c", "exec sleep 30"}}, ffmpeg.Options{})
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	failure := errors.New("packager failure")
	p := Package(ctx, proc, nil, "", func(_ context.Context, r io.Reader) error {
		close(entered)
		_, err := io.Copy(io.Discard, r)
		return errors.Join(err, context.Canceled, failure)
	})
	t.Cleanup(func() { _ = p.Close() })
	<-entered
	cancel()
	awaitProduction(t, p)
	if !errors.Is(p.Err(), failure) {
		t.Fatalf("lost unrelated packaging failure: %v", p.Err())
	}
	if errors.Is(p.Err(), context.Canceled) {
		t.Fatalf("the stop became a packaging failure: %v", p.Err())
	}
}

func TestPackagerFailureStopsEncoder(t *testing.T) {
	proc, err := ffmpeg.Start(
		t.Context(),
		"/bin/sh",
		ffmpeg.Command{Args: []string{"-c", "exec sleep 30"}},
		ffmpeg.Options{},
	)
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("cannot store output")
	p := Package(t.Context(), proc, nil, "", func(context.Context, io.Reader) error { return failure })
	t.Cleanup(func() { _ = p.Close() })
	awaitProduction(t, p)
	if !errors.Is(p.Err(), failure) {
		t.Fatalf("result = %v", p.Err())
	}
}

func TestCancellationPreservesExitedEncoderFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	proc, err := ffmpeg.Start(ctx, "/bin/sh", ffmpeg.Command{Args: []string{"-c", "exit 7"}}, ffmpeg.Options{})
	if err != nil {
		t.Fatal(err)
	}
	drained := make(chan struct{})
	p := Package(ctx, proc, nil, "", func(ctx context.Context, r io.Reader) error {
		_, err := io.Copy(io.Discard, r)
		close(drained)
		<-ctx.Done()
		return err
	})
	t.Cleanup(func() { _ = p.Close() })
	<-drained
	cancel()
	awaitProduction(t, p)
	if p.Err() == nil || !strings.Contains(p.Err().Error(), "exit status 7") {
		t.Fatalf("cancellation hid process failure: %v", p.Err())
	}
}

func TestAnEncoderIsFedOnlyWhileCastorWaitsOnIt(t *testing.T) {
	for _, tt := range []struct {
		name  string
		reads bool
	}{{"waited on", true}, {"held back", false}} {
		t.Run(tt.name, func(t *testing.T) {
			sp, err := storage.NewSpool(filepath.Join(t.TempDir(), "spool.ts"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				sp.CloseWrite(nil)
				_ = sp.Close()
			})
			if _, err := sp.Write(make([]byte, 4<<20)); err != nil {
				t.Fatal(err)
			}
			in, err := splice.Open(t.Context(), sp, 0, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			// It takes and makes nothing, so only castor's side differs.
			proc, err := ffmpeg.Start(
				t.Context(),
				"/bin/sh",
				ffmpeg.Command{Args: []string{"-c", "sleep 30"}},
				ffmpeg.Options{Stdin: in},
			)
			if err != nil {
				t.Fatal(err)
			}
			held := make(chan struct{})
			p := Package(t.Context(), proc, in, "", func(ctx context.Context, r io.Reader) error {
				if tt.reads {
					_, err := io.Copy(io.Discard, r)
					return err
				}
				select {
				case <-held:
				case <-ctx.Done():
				}
				return nil
			})
			t.Cleanup(func() {
				close(held)
				_ = p.Close()
			})
			deadline := time.Now().Add(time.Second)
			for p.Fed() != tt.reads && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			// Still unfed after a while, not only at start.
			time.Sleep(100 * time.Millisecond)
			if p.Fed() != tt.reads {
				t.Errorf("fed %t, want %t", p.Fed(), tt.reads)
			}
		})
	}
}
