package progressive

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/container"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/storage"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

func TestSplicingRequiresAJoinerForTheSelectedOutput(t *testing.T) {
	for _, tc := range []struct {
		transport media.Transport
		want      bool
	}{
		{media.TransportMPEGTS, true},
		{media.TransportMP4, false},
	} {
		plan, ok := (Adapter{}).Select(media.FormatSupport{Transport: tc.transport}, nil)
		if !ok || (plan.Format().Cuts != nil) != tc.want {
			t.Errorf("transport %v: want splice support %t", tc.transport, tc.want)
		}
	}
}

func TestCompletedDeliveryPreservesSpoolFailure(t *testing.T) {
	spool, err := storage.NewSpoolWithLimit(filepath.Join(t.TempDir(), "stream"), 4)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	spool.CloseWrite(storage.ErrSpoolLimit)
	done := make(chan struct{})
	close(done)
	stream := ServeSpool(output.Opening{}, spool)
	stream.audience.completed = true
	if err := stream.Wait(t.Context(), done); !errors.Is(err, storage.ErrSpoolLimit) {
		t.Fatalf("delivery erased producer failure: %v", err)
	}
}

func TestCancelledWriterRetainsOnlyIndependentFailures(t *testing.T) {
	for _, fails := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		format, _ := container.For(media.MPEGTS)
		stream, err := NewStream(output.Opening{Format: format}, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = stream.Close() })
		read, write := io.Pipe()
		t.Cleanup(func() { _ = read.Close(); _ = write.Close() })
		done := make(chan error, 1)
		go func() { done <- stream.Write(ctx, read) }()
		var failure error
		if fails {
			failure = errors.New("storage failed")
		}
		cancel()
		_ = write.CloseWithError(errors.Join(os.ErrClosed, failure))
		err = <-done
		if failure == nil && (err != nil || errors.Is(stream.spool.Err(), os.ErrClosed)) {
			t.Fatalf("canceled pipe became a producer failure: write=%v spool=%v", err, stream.spool.Err())
		}
		if failure == nil && !errors.Is(stream.spool.Err(), context.Canceled) {
			t.Fatalf("truncated spool reported success: %v", stream.spool.Err())
		}
		if failure != nil && (!errors.Is(err, failure) || !errors.Is(stream.spool.Err(), failure)) {
			t.Fatalf("lost independent failure: write=%v spool=%v", err, stream.spool.Err())
		}
	}
}

func TestVideoReturnsSamsungCaptionInfoOnlyWhenRequested(t *testing.T) {
	target := &url.URL{Scheme: "http", Host: "renderer.test", Path: "/en.srt"}
	for _, tt := range []struct {
		kind    media.CaptionFormat
		request string
		want    string
	}{
		{media.CaptionSRT, "1", target.String()},
		{media.CaptionSRT, "", ""},
		{media.CaptionSRT, "0", ""},
		{media.CaptionVTT, "1", ""},
		{"", "1", ""},
	} {
		var opening output.Opening
		if tt.kind != "" {
			opening.Sidecars = []media.Caption{{Format: tt.kind, URL: target}}
		}
		stream, err := NewStream(opening, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = stream.Close() })
		if err := stream.Write(context.Background(), strings.NewReader("video")); err != nil {
			t.Fatal(err)
		}
		for _, method := range []string{http.MethodHead, http.MethodGet} {
			req := httptest.NewRequest(method, "/"+stream.Path(), nil)
			if tt.request != "" {
				req.Header.Set("getCaptionInfo.sec", tt.request)
			}
			rec := httptest.NewRecorder()
			stream.Handler().ServeHTTP(rec, req)
			if got := rec.Header().Get("CaptionInfo.sec"); got != tt.want || rec.Code != http.StatusOK {
				t.Errorf(
					"%s %q request=%q: header=%q status=%d, want %q and 200", method, tt.kind, tt.request, got,
					rec.Code, tt.want,
				)
			}
		}
	}
}
