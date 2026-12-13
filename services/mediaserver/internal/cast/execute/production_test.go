package execute

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/container"
	"github.com/stupside/castor/services/mediaserver/internal/cast/execute/production"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/outputtest"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/progressive"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/ffmpeg"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

func TestProductionCompletionKeepsPublicationAndStorageGuard(t *testing.T) {
	failures := make(chan error)
	s := testPreparation(t.Context(), Cast{}, recovery.Attempt{})
	defer func() { _ = s.scope.Release() }()
	format, _ := container.For(media.MP4)
	stream, err := progressive.NewStream(output.Opening{Format: format}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.scope.Push(stream.Close)
	pub, err := (outputtest.Loopback{}).Publish(s.ctx, stream.Handler())
	if err != nil {
		t.Fatal(err)
	}
	s.scope.Publication(pub.Close)
	proc, err := ffmpeg.Start(s.ctx, "/bin/sh", ffmpeg.Command{Args: []string{"-c", "printf artifact"}}, ffmpeg.Options{})
	if err != nil {
		t.Fatal(err)
	}
	p := production.Package(s.ctx, proc, nil, "", stream.Write)
	s.scope.Worker(p.Stop, p.Wait)
	failStorage := make(chan struct{})
	s.failures = failures
	failure := errors.New("storage limit")
	s.watchStorage(func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return nil
		case <-failStorage:
			return failure
		}
	})
	select {
	case <-p.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("production did not join")
	}
	if p.Err() != nil {
		t.Fatal(p.Err())
	}
	resp, err := http.Get(pub.URL(stream.Path()).String())
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || string(body) != "artifact" {
		t.Fatalf("published artifact = %q, %v", body, err)
	}
	close(failStorage)
	select {
	case got := <-failures:
		if !errors.Is(got, failure) {
			t.Fatalf("storage report = %v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("storage monitor ended with production")
	}
	if s.ctx.Err() != nil {
		t.Fatal("preparation canceled the attempt instead of reporting its failure")
	}
}

func TestStorageFailureDuringTeardownIsRetained(t *testing.T) {
	s := testPreparation(t.Context(), Cast{}, recovery.Attempt{})
	failure := errors.New("final storage check failed")
	s.watchStorage(func(ctx context.Context) error {
		<-ctx.Done()
		return failure
	})
	s.scope.Signal()
	if err := s.scope.Release(); !errors.Is(err, failure) {
		t.Fatalf("cleanup lost storage failure: %v", err)
	}
}

type refusingPublisher struct{ err error }

func (p refusingPublisher) Publish(context.Context, http.Handler) (output.Publication, error) {
	return nil, p.err
}

func TestPublicationFailureReleasesPreparedOutputBeforeEncoderStart(t *testing.T) {
	refused := errors.New("publication unavailable")
	s := servingAttempt(t, "/nonexistent/castor-test-encoder")
	s.capabilities = observedDevice{}.Capabilities()
	s.Publisher = refusingPublisher{err: refused}
	opts := testEncoding(t, verbatim())
	work := t.TempDir()
	_, err := s.produce(work, feed{}, opts, nil)
	if !errors.Is(err, refused) {
		t.Fatalf("expected publication failure before encoder start: %v", err)
	}
	artifact := filepath.Join(work, "delivery", "out"+opts.Format.Extension)
	if _, err := os.Stat(artifact); err != nil {
		t.Fatalf("output was not prepared: %v", err)
	}
	if err := s.scope.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(artifact); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("prepared output leaked after publication failure: %v", err)
	}
}
