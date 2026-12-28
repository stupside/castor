package progressive

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/container"
	"github.com/stupside/castor/services/mediaserver/internal/cast/health"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/storage"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

func seekFrom(t *testing.T, url, npt string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	req.Header.Set(timeSeekHeader, npt)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}

func TestAStreamServedFromItsStartOnlyRefusesASeek(t *testing.T) {
	stream, srv, _, _ := continuing(t)
	if resp, _ := seekFrom(t, srv.URL+"/"+stream.Path(), "npt=60-"); resp.StatusCode != http.StatusNotAcceptable {
		t.Errorf("a seek on a stream nobody can make elsewhere got %d, want 406", resp.StatusCode)
	}
}

func TestASeekServesTheStreamMadeFromThePositionAskedFor(t *testing.T) {
	stream, srv, _, rest := continuing(t)
	var asked time.Duration
	stream.SeekWith(2*time.Minute, func(_ context.Context, at time.Duration) error {
		asked = at
		stream.Restart(at, finished(t, rest))
		return nil
	})

	resp, body := seekFrom(t, srv.URL+"/"+stream.Path(), "npt=0:01:00.5-")
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, rest) {
		t.Fatalf(
			"a seek got %d with %d bytes, want 200 and the %d made from there", resp.StatusCode, len(body), len(rest),
		)
	}
	if asked != 60500*time.Millisecond || stream.Began() != asked {
		t.Errorf("made from %v and began at %v, want both at 1:00.5", asked, stream.Began())
	}
	if got := resp.Header.Get(timeSeekHeader); got != "npt=60.500-120.000/120.000" {
		t.Errorf("%s = %q, want the position served over the runtime", timeSeekHeader, got)
	}
	if handed := stream.Transfer().Bytes; handed != int64(len(rest)) {
		t.Errorf("handed %d bytes, want only the %d of the stream as it began again", handed, len(rest))
	}

	// Every request after it is served the stream as it began again.
	if _, body := retrieve(t, srv.URL+"/"+stream.Path(), ""); !bytes.Equal(body, rest) {
		t.Errorf("a later request got %d bytes, want the %d made from the seek", len(body), len(rest))
	}
}

var toldOfSeeks = &media.TimeSeek{Headers: map[string]string{"contentFeatures.dlna.org": "DLNA.ORG_OP=10"}}

func TestASeekToWhereTheStreamBeginsServesItAsItIs(t *testing.T) {
	stream, _, own, rest := continuing(t)
	stream.audience.record(health.Fetch{}, int64(len(own)), time.Now())
	if !stream.Reopen(0) || stream.run.Load().spool != stream.spool {
		t.Fatal("the stream there is was not served again from where it begins")
	}
	if handed := stream.Transfer().Bytes; handed != 0 {
		t.Errorf("handed %d bytes of the stream served again, want the count to begin again too", handed)
	}
	if stream.Reopen(time.Minute) {
		t.Error("the stream there is was served for a position it does not begin at")
	}
	stream.Restart(time.Minute, finished(t, rest))
	if stream.Reopen(0) || !stream.Reopen(time.Minute) {
		t.Error("a stream made from 1:00 begins there and nowhere else")
	}
}

func TestAStreamIsServedAgainFromAKeyframeOfItsBuffer(t *testing.T) {
	stream, srv, own, rest := continuing(t)
	const from = 600 << 10
	tables := []byte("tables")
	if stream.Replay(time.Minute, finished(t, rest), from, tables) {
		t.Error("the stream was served from a place in a buffer that is not its own")
	}
	if !stream.Replay(time.Minute, stream.spool, from, tables) || stream.Began() != time.Minute {
		t.Fatalf("the stream begins at %v, want it served from the keyframe at 1:00", stream.Began())
	}
	want := append(slices.Clone(tables), own[from:]...)
	for range 2 {
		if _, body := retrieve(t, srv.URL+"/"+stream.Path(), ""); !bytes.Equal(body, want) {
			t.Fatalf(
				"a request got %d bytes, want the tables and the %d from the keyframe on", len(body), len(own)-from,
			)
		}
		// The start of the run is asked for once more: the same bytes, tables included.
		if !stream.Reopen(time.Minute) {
			t.Fatal("the run was not served again from where it begins")
		}
	}
	if handed := stream.Transfer().Bytes; handed != 0 {
		t.Errorf("handed %d bytes of a run nobody fetched yet, want none", handed)
	}
	if stream.Continue(from, finished(t, rest)) {
		t.Fatal("the run carries on from another buffer before the byte it begins at")
	}
	// It carries on from another buffer at the same byte as before.
	if !stream.Continue(900<<10, finished(t, rest)) {
		t.Fatal("the run did not carry on")
	}
	_, body := retrieve(t, srv.URL+"/"+stream.Path(), "")
	if want := slices.Concat(tables, own[from:900<<10], rest); !bytes.Equal(body, want) {
		t.Errorf("the run that carries on is %d bytes, want %d", len(body), len(want))
	}
	if handed := stream.Transfer().Bytes; handed != 900<<10+int64(len(rest)) {
		t.Errorf("handed %d bytes, want them counted from the start of the buffer", handed)
	}
}

func TestOnlyAStreamSoughtInTimeSaysSo(t *testing.T) {
	stream, srv, _, rest := continuing(t)
	stream.o.TimeSeek = toldOfSeeks
	ask := func(info bool) http.Header {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodHead, srv.URL+"/"+stream.Path(), nil)
		if info {
			req.Header.Set("getMediaInfo.sec", "1")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.Header
	}
	if h := ask(true); h.Get("contentFeatures.dlna.org") != "" || h.Get("MediaInfo.sec") != "" {
		t.Errorf("a stream served from its start only answered %v", h)
	}
	stream.SeekWith(2*time.Minute, func(_ context.Context, at time.Duration) error {
		stream.Restart(at, finished(t, rest))
		return nil
	})
	if h := ask(true); h.Get("contentFeatures.dlna.org") != "DLNA.ORG_OP=10" ||
		h.Get("MediaInfo.sec") != "SEC_Duration=120000;" {
		t.Errorf("a stream sought in time answered %v, want its features and length", h)
	}
	if h := ask(false); h.Get("MediaInfo.sec") != "" {
		t.Errorf("a device that did not ask for the length got %v", h)
	}
}

// A Samsung UE50RU7170 asks for npt=0- in a HEAD before it plays, and its remote seeks only a stream that answers it.
func TestADeviceToldOfSeeksInTimeIsToldWhatItMayAskFor(t *testing.T) {
	for _, told := range []bool{true, false} {
		stream, srv, _, rest := continuing(t)
		if told {
			stream.o.TimeSeek = toldOfSeeks
		}
		stream.SeekWith(2*time.Minute, func(_ context.Context, at time.Duration) error {
			stream.Restart(at, finished(t, rest))
			return nil
		})
		check := func(when, method, npt, want string) {
			t.Helper()
			req, _ := http.NewRequestWithContext(t.Context(), method, srv.URL+"/"+stream.Path(), nil)
			if npt != "" {
				req.Header.Set(timeSeekHeader, npt)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			available := "1 npt=0.000-120.000"
			if !told {
				available = ""
				if method == http.MethodHead || npt == "" {
					want = ""
				}
			}
			if got := resp.Header.Get(timeSeekHeader); got != want {
				t.Errorf("told %t, %s: %s = %q, want %q", told, when, timeSeekHeader, got, want)
			}
			if got := resp.Header.Get(seekableHeader); got != available {
				t.Errorf("told %t, %s: %s = %q, want %q", told, when, seekableHeader, got, available)
			}
		}
		check("the question before it plays", http.MethodHead, "npt=0-", "npt=0.000-120.000/120.000")
		check("a question about a position", http.MethodHead, "npt=45.5-", "npt=45.500-120.000/120.000")
		check("a position past the end", http.MethodHead, "npt=120-", "")
		check("the first request", http.MethodGet, "", "npt=0.000-120.000/120.000")
		if stream.Began() != 0 {
			t.Fatalf("a question had the stream made again from %v", stream.Began())
		}
		check("a seek", http.MethodGet, "npt=30-", "npt=30.000-120.000/120.000")
		check("a request with no position after the seek", http.MethodGet, "", "npt=30.000-120.000/120.000")
		check("a seek past the end", http.MethodGet, "npt=120-", "")
	}
}

func TestASeekPastTheRuntimeIsRefused(t *testing.T) {
	stream, srv, _, rest := continuing(t)
	stream.SeekWith(time.Minute, func(_ context.Context, at time.Duration) error {
		stream.Restart(at, finished(t, rest))
		return nil
	})
	for _, npt := range []string{"npt=60-", "npt=-", "npt=NaN-", "bytes=0-"} {
		if resp, _ := seekFrom(
			t, srv.URL+"/"+stream.Path(), npt,
		); resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
			t.Errorf("%q got %d, want 416", npt, resp.StatusCode)
		}
	}
}

func TestAClientOfTheStreamBeforeASeekIsLeftBehind(t *testing.T) {
	stream, srv, own, rest := continuing(t)
	stream.SeekWith(2*time.Minute, func(_ context.Context, at time.Duration) error {
		stream.Restart(at, finished(t, rest))
		return nil
	})

	tail, err := stream.tailAt(t.Context(), stream.run.Load(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer tail.Close()
	if _, err := tail.Read(make([]byte, 1024)); err != nil {
		t.Fatal(err)
	}
	seekFrom(t, srv.URL+"/"+stream.Path(), "npt=30-")
	if _, err := tail.Read(make([]byte, len(own))); err != errRestarted {
		t.Errorf("a client of the stream before the seek read on with %v, want it left behind", err)
	}
}

func TestTheStartOfATimeSeekRangeIsReadInSecondsOrAsAClock(t *testing.T) {
	for npt, want := range map[string]time.Duration{
		"npt=12.5-":        12500 * time.Millisecond,
		"npt=0-":           0,
		"npt=1:02:03.250-": time.Hour + 2*time.Minute + 3250*time.Millisecond,
		"npt=90-120.0":     90 * time.Second,
		" npt=0:00:05- ":   5 * time.Second,
	} {
		if got, ok := nptStart(npt); !ok || got != want {
			t.Errorf("nptStart(%q) = %v, %t; want %v", npt, got, ok, want)
		}
	}
	for _, bad := range []string{"", "npt=", "12-", "npt=12", "npt=-5-", "npt=a-", "npt=Inf-"} {
		if _, ok := nptStart(bad); ok {
			t.Errorf("nptStart(%q) was read", bad)
		}
	}
}

func finished(t *testing.T, data []byte) *storage.Spool {
	t.Helper()
	sp, err := storage.NewSpool(filepath.Join(t.TempDir(), "s.ts"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sp.Close() })
	if _, err := sp.Write(data); err != nil {
		t.Fatal(err)
	}
	sp.CloseWrite(nil)
	return sp
}

func continuing(t *testing.T) (*Stream, *httptest.Server, []byte, []byte) {
	t.Helper()
	format, _ := container.For(media.MPEGTS)
	own, rest := bytes.Repeat([]byte("a"), 1<<20), bytes.Repeat([]byte("b"), 4096)
	stream := ServeSpool(output.Opening{Format: format}, finished(t, own))
	srv := httptest.NewServer(stream.Handler())
	t.Cleanup(srv.Close)
	return stream, srv, own, rest
}

func retrieve(t *testing.T, url, byteRange string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}

func TestAStreamCarriesOnFromAnotherBufferAfterTheCut(t *testing.T) {
	stream, srv, own, rest := continuing(t)
	const at = 600 << 10
	if !stream.Continue(at, finished(t, rest)) {
		t.Fatal("a stream nobody was written to refused to carry on")
	}
	_, body := retrieve(t, srv.URL+"/"+stream.Path(), "")
	if want := append(append([]byte{}, own[:at]...), rest...); !bytes.Equal(body, want) {
		t.Errorf(
			"served %d bytes, want the first %d of the stream's own then the %d it carries on with", len(body), at,
			len(rest),
		)
	}
}

func TestAClientStartingPastTheCutIsServedFromTheOtherBuffer(t *testing.T) {
	stream, srv, _, rest := continuing(t)
	const at = 600 << 10
	stream.Continue(at, finished(t, rest))
	resp, body := retrieve(t, srv.URL+"/"+stream.Path(), "bytes="+strconv.Itoa(at+100)+"-")
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(body, rest[100:]) {
		t.Errorf(
			"a range past the cut got %d with %d bytes, want 206 and the last %d of the other buffer", resp.StatusCode,
			len(body), len(rest)-100,
		)
	}
	if total := resp.Header.Get("Content-Range"); total != "bytes "+strconv.Itoa(at+
		100)+"-"+strconv.Itoa(at+len(rest)-1)+"/"+strconv.Itoa(at+len(rest)) {
		t.Errorf("Content-Range = %q, want the two buffers' length", total)
	}
}

func TestAStreamAlreadyServedPastTheCutDoesNotCarryOn(t *testing.T) {
	stream, srv, _, rest := continuing(t)
	retrieve(t, srv.URL+"/"+stream.Path(), "")
	if stream.Continue(600<<10, finished(t, rest)) {
		t.Error("a stream carried on from a cut a client had been served past")
	}
}

func TestAStreamCarriesOnOnlyOnce(t *testing.T) {
	stream, _, _, rest := continuing(t)
	if !stream.Continue(600<<10, finished(t, rest)) || stream.Continue(700<<10, finished(t, rest)) {
		t.Error("a stream carried on twice")
	}
}

func TestLateWritesCannotCompleteAReplayAtTheSamePosition(t *testing.T) {
	stream, _, _, _ := continuing(t)
	if !stream.Reopen(0) {
		t.Fatal("opening replay failed")
	}
	leave := stream.audience.joined()
	old := stream.Transfer().Fetch
	if !stream.Reopen(0) {
		t.Fatal("repeated replay failed")
	}
	stream.audience.record(old, 1024, time.Now())
	leave(old, true)
	if x := stream.Transfer(); x.Fetch == old || x.Bytes != 0 || stream.audience.settled(time.Hour) {
		t.Fatalf("the old client advanced or completed the new fetch: %+v", x)
	}
}
