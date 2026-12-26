package execute

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/cast/recovery"
	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
	"github.com/stupside/castor/services/mediaserver/internal/encoder"
	"github.com/stupside/castor/services/mediaserver/internal/encoder/software"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source"
)

// recordingDevice reads what it is handed in the background at up to rate bytes a second (0 for as fast as it comes), keeps it, and says it ended a moment after its stream did.
type recordingDevice struct {
	noPlayhead
	caps  media.Capabilities
	rate  int
	mu    sync.Mutex
	loads int
	got   []byte
	read  chan struct{}
}

func (d *recordingDevice) Play(ctx context.Context, p playback.Request) error {
	req, err := http.NewRequestWithContext(context.WithoutCancel(ctx), http.MethodGet, p.URL.String(), nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	read := make(chan struct{})
	d.mu.Lock()
	d.loads++
	d.read = read
	d.mu.Unlock()
	go func() {
		defer close(read)
		defer resp.Body.Close()
		chunk := make([]byte, 16<<10)
		for {
			n, err := resp.Body.Read(chunk)
			d.mu.Lock()
			d.got = append(d.got, chunk[:n]...)
			d.mu.Unlock()
			if err != nil {
				return
			}
			if d.rate > 0 {
				time.Sleep(time.Duration(float64(n) / float64(d.rate) * float64(time.Second)))
			}
		}
	}()
	return nil
}

func (d *recordingDevice) AwaitEnd(ctx context.Context) error {
	d.mu.Lock()
	read := d.read
	d.mu.Unlock()
	select {
	case <-read:
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	select {
	case <-time.After(time.Second):
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

func (*recordingDevice) Pause(context.Context) error        { return nil }
func (*recordingDevice) Resume(context.Context) error       { return nil }
func (d *recordingDevice) Capabilities() media.Capabilities { return d.caps }

// steps is the largest step forward and back between consecutive times.
func steps(times []time.Duration) (forward, back time.Duration) {
	for i := 1; i < len(times); i++ {
		d := times[i] - times[i-1]
		forward, back = max(forward, d), max(back, -d)
	}
	return forward, back
}

// tsOpenings is the pictures and sounds that open in an MPEG-TS stream, in the order they come, on a clock that never starts over.
func tsOpenings(ts []byte) (pictures, sounds []time.Duration) {
	scan := encoding.SpoolFormat.Cuts.Scanner()
	var clock *time.Duration
	scan.Scan(ts, func(e splice.Event) {
		if clock != nil {
			e.PTS = scan.Nearest(e.PTS, *clock)
		}
		clock = &e.PTS
		if e.Kind == splice.Sound {
			sounds = append(sounds, e.PTS)
		} else {
			pictures = append(pictures, e.PTS)
		}
	})
	return pictures, sounds
}

// chainFixture serves a movie a DLNA renderer is sent through an encoder chain: buffered, indexed and carried as MPEG-TS.
func chainFixture(t *testing.T, ffmpegPath string, seconds int, muxing ...string) *source.Stream {
	t.Helper()
	file := generateFixture(t, ffmpegPath, "movie.ts", seconds, append([]string{"-c:v", "mpeg4", "-g", "15", "-c:a", "aac", "-ac", "2", "-shortest", "-f", "mpegts"}, muxing...))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, file) }))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL + "/movie.ts")
	return &source.Stream{URL: u, ContentType: media.MPEGTS}
}

// failingHardware is libx264 posing as a hardware encoder without B-frames, as MediaCodec runs, with filters that make it fail.
func failingHardware(filters ...string) encoder.Encoder {
	return encoder.Encoder{Name: "libx264", Codec: media.CodecH264, Hardware: true, Filters: filters,
		Flags: []string{"-preset", "veryfast", "-pix_fmt", "yuv420p", "-bf", "0"}}
}

// carriedCast is how a cast went: the revisions it made, whether hardware was retired, and each attempt's software choice.
type carriedCast struct {
	actions  []recovery.Action
	retired  bool
	software []bool
	err      error
}

// untested offers hardware without testing it first, until it is retired.
type untested struct {
	Encoders
	hardware encoder.Encoder
	retired  atomic.Bool
}

func (u *untested) Best(ctx context.Context, codec media.Codec, soft bool) (encoder.Encoder, bool) {
	if soft || codec != media.CodecH264 || u.retired.Load() {
		return u.Encoders.Best(ctx, codec, true)
	}
	return u.hardware, true
}

func (u *untested) Retire(name string) bool {
	return name == u.hardware.Name && u.retired.CompareAndSwap(false, true)
}

// castWith casts stream to dev with encoder offered as the hardware one until it is retired.
func castWith(t *testing.T, dev playback.Device, stream *source.Stream, hardware encoder.Encoder) carriedCast {
	t.Helper()
	ffmpegPath, ffprobePath := requireFFmpegTools(t)
	c := realCast(dev, ffmpegPath, ffprobePath)
	pool := &untested{Encoders: encoder.NewPool(ffmpegPath, nil, software.Family{Preset: software.Veryfast}), hardware: hardware}
	c.Encoders, c.CarryOn = pool, true
	var mu sync.Mutex
	var out carriedCast
	run := runnerFunc(func(ctx context.Context, a recovery.Attempt) recovery.Outcome {
		mu.Lock()
		out.software = append(out.software, a.Software)
		mu.Unlock()
		return c.Run(ctx, a)
	})
	turns := &revisions{}
	ctx, cancel := context.WithTimeout(t.Context(), castTimeout)
	defer cancel()
	out.err = recovery.Cast(ctx, recovery.Intent{Candidates: []*source.Stream{stream}, Deadline: testReadDeadline, Turns: turns}, run, linkOrigin{t})
	out.actions, out.retired = turns.actions, pool.retired.Load()
	return out
}

// shorterHangWindow lets the tests tell a hung encoder within seconds.
func shorterHangWindow(t *testing.T) {
	window := chainHangWindow
	chainHangWindow = 2 * time.Second
	t.Cleanup(func() { chainHangWindow = window })
}

func TestAHardwareEncoderThatFailsInAChainIsCarriedOnInSoftwareInTheSameStream(t *testing.T) {
	ffmpegPath, _ := requireFFmpegTools(t)
	shorterHangWindow(t)
	dyingAfter := func(seconds int) encoder.Encoder {
		return failingHardware(fmt.Sprintf("scale=w='if(gt(n,%d),160,320)':h=-2:eval=frame", seconds*15))
	}
	for _, tt := range []struct {
		name    string
		encoder encoder.Encoder
		// retired: only a crash or a hang keeps hardware out of later casts.
		retired bool
		seconds int
		muxing  []string
	}{
		{name: "it dies", encoder: dyingAfter(8), seconds: 16},
		// An MPEG-TS clock counts to 95443.7 s.
		{name: "it dies after the source's clock started over", encoder: dyingAfter(72), seconds: 80, muxing: []string{"-output_ts_offset", "95376"}},
		{name: "it hangs", encoder: failingHardware("sendcmd=c='8.0 realtime speed 0.000001'", "realtime=limit=100000"), retired: true, seconds: 16},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dev := &recordingDevice{caps: dlnaLike()}
			cast := castWith(t, dev, chainFixture(t, ffmpegPath, tt.seconds, tt.muxing...), tt.encoder)
			if cast.err != nil {
				t.Fatalf("the cast failed instead of carrying on: %v", cast.err)
			}
			if len(cast.actions) != 0 || dev.loads != 1 {
				t.Fatalf("revisions %v over %d streams, want the delivery carried on in the one stream", cast.actions, dev.loads)
			}
			if cast.retired != tt.retired {
				t.Fatalf("hardware retired %t, want %t", cast.retired, tt.retired)
			}
			for at := 0; at+188 <= len(dev.got); at += 188 {
				if dev.got[at] != 0x47 {
					t.Fatalf("the stream loses its packet alignment at byte %d", at)
				}
			}
			pictures, sounds := tsOpenings(dev.got)
			// Pictures come in decode order; the device shows them in presentation order.
			shown := slices.Sorted(slices.Values(pictures))
			frame := time.Second / 15
			gap, repeats := time.Duration(0), 0
			for i := 1; i < len(shown); i++ {
				gap = max(gap, shown[i]-shown[i-1])
				if shown[i]-shown[i-1] < frame/2 {
					repeats++
				}
			}
			if gap > frame*3/2 || repeats > 1 {
				t.Fatalf("the shown pictures leave a gap of %v and repeat %d times across the cut, want none missing and at most the one cut short made again", gap, repeats)
			}
			if forward, back := steps(sounds); forward > 300*time.Millisecond || back > 0 {
				t.Fatalf("sound steps forward up to %v and back up to %v across the cut, want it continuous", forward, back)
			}
			if span := shown[len(shown)-1] - shown[0]; span < time.Duration(tt.seconds-2)*time.Second {
				t.Fatalf("the device saw %v of a %d s movie", span, tt.seconds)
			}
		})
	}
}

func TestAnEncoderIsNotToldHungWhileCastorHoldsItBack(t *testing.T) {
	ffmpegPath, _ := requireFFmpegTools(t)
	shorterHangWindow(t)
	healthy := failingHardware()
	t.Run("the device takes the stream slowly", func(t *testing.T) {
		cast := castWith(t, &recordingDevice{caps: dlnaLike(), rate: 40 << 10}, chainFixture(t, ffmpegPath, 8), healthy)
		if cast.err != nil || len(cast.actions) != 0 || cast.retired {
			t.Fatalf("err %v, revisions %v, retired %t: a device that reads slowly made a healthy encoder look hung", cast.err, cast.actions, cast.retired)
		}
	})
	t.Run("the source arrives slowly", func(t *testing.T) {
		file := generateFixture(t, ffmpegPath, "movie.ts", 8, []string{"-c:v", "mpeg4", "-g", "15", "-c:a", "aac", "-ac", "2", "-shortest", "-f", "mpegts"})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.ServeContent(w, r, "movie.ts", time.Time{}, slowFile(t, file))
		}))
		t.Cleanup(srv.Close)
		u, _ := url.Parse(srv.URL + "/movie.ts")
		cast := castWith(t, &recordingDevice{caps: dlnaLike()}, &source.Stream{URL: u, ContentType: media.MPEGTS}, healthy)
		if slices.Contains(cast.actions, recovery.SoftwareEncode) || cast.retired {
			t.Fatalf("revisions %v, retired %t: an encoder waiting on a slow source was told hung", cast.actions, cast.retired)
		}
	})
}

// slowFile is a file read at about 20 KB a second, slower than the movie plays.
func slowFile(t *testing.T, path string) io.ReadSeeker {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return &trickle{data: data}
}

type trickle struct {
	data []byte
	at   int64
}

func (r *trickle) Read(p []byte) (int, error) {
	if r.at >= int64(len(r.data)) {
		return 0, io.EOF
	}
	n := copy(p[:min(len(p), 4<<10)], r.data[r.at:])
	r.at += int64(n)
	time.Sleep(200 * time.Millisecond)
	return n, nil
}

func (r *trickle) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
		r.at = offset
	case io.SeekCurrent:
		r.at += offset
	case io.SeekEnd:
		r.at = int64(len(r.data)) + offset
	}
	return r.at, nil
}
