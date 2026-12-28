package dlna

import (
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
	"github.com/stupside/castor/services/apiserver/internal/device"
	"github.com/stupside/castor/services/apiserver/internal/device/devicetest"
)

// abandonable gives up on a scripted answer once its request does, as a connection would.
func abandonable(s *session) {
	client := &s.transport.SOAPClient.HTTPClient
	answers := client.Transport
	client.Transport = actionTransport(func(r *http.Request) (*http.Response, error) {
		answered := make(chan *http.Response, 1)
		go func() {
			response, _ := answers.RoundTrip(r)
			answered <- response
		}()
		select {
		case response := <-answered:
			return response, nil
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	})
}

func TestAPlayHeldBehindAPromptIsWaitedOut(t *testing.T) {
	const target = "http://192.0.2.1/stream"
	for _, tt := range []struct {
		name string
		// answers is when the renderer answers Play, plays when it says that what it holds plays.
		answers, plays, poll time.Duration
		holds, status        string
		want                 bool
		took                 time.Duration
	}{
		{
			name:    "Play answers during a blocked poll",
			answers: 11 * time.Second,
			poll:    time.Minute,
			plays:   time.Hour,
			holds:   target,
			status:  "OK",
			want:    true,
			took:    11 * time.Second,
		},
		{
			name:    "answered once the viewer confirms",
			answers: 25 * time.Second,
			plays:   time.Hour,
			holds:   target,
			status:  "OK",
			want:    true,
			took:    25 * time.Second,
		},
		{
			name:    "plays the stream and never answers",
			answers: time.Hour,
			plays:   20500 * time.Millisecond,
			holds:   target,
			status:  "OK",
			want:    true,
			took:    21 * time.Second,
		},
		{
			name:    "an older stream plays behind the prompt",
			answers: time.Hour,
			holds:   target + "-old",
			status:  "OK",
			took:    heldPlayPatience,
		},
		{
			name:    "plays the stream with an error",
			answers: time.Hour,
			holds:   target,
			status:  "ERROR_OCCURRED",
			took:    heldPlayPatience,
		},
		{
			name:    "never confirmed",
			answers: time.Hour,
			plays:   time.Hour,
			holds:   target,
			status:  "OK",
			took:    heldPlayPatience,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				started := time.Now()
				var plays atomic.Int32
				s := renderer(func(action string) string {
					switch action {
					case "Play":
						plays.Add(1)
						time.Sleep(tt.answers)
					case "GetTransportInfo":
						time.Sleep(tt.poll)
						state := "STOPPED"
						if time.Since(started) >= tt.plays {
							state = "PLAYING"
						}
						return "<CurrentTransportState>" + state + "</CurrentTransportState><CurrentTransportStatus>" +
							tt.status + "</CurrentTransportStatus>"
					case "GetMediaInfo":
						return "<CurrentURI>" + tt.holds + "</CurrentURI>"
					}
					return ""
				})
				abandonable(s)
				_, s.sinks = parseSinkProtocolInfo("http-get:*:video/mp2t:*")
				u, _ := url.Parse(target)
				err := s.Play(t.Context(), device.Playback{
					URL:  u,
					Play: devicetest.Source(mediav1.Container_CONTAINER_MPEGTS),
				})
				if took := time.Since(started); (err == nil) != tt.want || took != tt.took {
					t.Errorf("Play() = %v after %v, want success %v after %v", err, took, tt.want, tt.took)
				}
				if n := plays.Load(); n != 1 {
					t.Errorf("sent Play %d times, want once", n)
				}
				// The renderer's answer outlives the request castor gave up on.
				time.Sleep(time.Hour)
			})
		})
	}
}
