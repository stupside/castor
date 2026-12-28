package dlna

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestASeekCountsFromTheStartOfTheStream(t *testing.T) {
	for at, want := range map[time.Duration]string{
		0: "0:00:00",
		90*time.Minute + 5*time.Second + 900*time.Millisecond: "1:30:05",
	} {
		s := renderer(func(string) string { return "" })
		client := &s.transport.SOAPClient.HTTPClient
		answers := client.Transport
		var sent string
		client.Transport = actionTransport(func(r *http.Request) (*http.Response, error) {
			body, _ := io.ReadAll(r.Body)
			sent = string(body)
			return answers.RoundTrip(r)
		})
		if err := s.Seek(t.Context(), at); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(sent, "<Unit>REL_TIME</Unit>") || !strings.Contains(sent, "<Target>"+want+"</Target>") {
			t.Errorf("a seek to %v sent %s, want REL_TIME %s", at, sent, want)
		}
	}
}

func TestASeekRefusedWhileTheRendererLoadsIsSentAgain(t *testing.T) {
	for _, tt := range []struct {
		name string
		// refuses is how long the renderer answers a seek with code, and says it is in state.
		refuses time.Duration
		code    int
		state   transportState
		seeks   int
		took    time.Duration
		fails   bool
	}{
		{
			name:    "it loads from the seek before",
			refuses: 3 * time.Second,
			code:    transitionUnavailable,
			state:   stateTransitioning,
			seeks:   2,
			took:    3 * time.Second,
		},
		{
			name:    "it says it plays before it takes one",
			refuses: time.Second,
			code:    transitionUnavailable,
			state:   statePlaying,
			seeks:   5,
			took:    1200 * time.Millisecond,
		},
		{
			name:    "it never stops loading",
			refuses: time.Hour,
			code:    transitionUnavailable,
			state:   stateTransitioning,
			seeks:   1,
			took:    playTransitionTimeout,
			fails:   true,
		},
		{
			name:    "it refuses every seek",
			refuses: time.Hour,
			code:    transitionUnavailable,
			state:   statePlaying,
			seeks:   playTransitionLimit,
			took:    (playTransitionLimit - 1) * playTransitionPoll,
			fails:   true,
		},
		{
			name:    "it stopped",
			refuses: time.Hour,
			code:    transitionUnavailable,
			state:   stateStopped,
			seeks:   1,
			took:    playTransitionPoll,
			fails:   true,
		},
		{
			name:    "it has no seek",
			refuses: time.Hour,
			code:    optionalActionNotImplemented,
			state:   statePlaying,
			seeks:   1,
			fails:   true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				began, seeks := time.Now(), 0
				refusing := func() bool { return time.Since(began) < tt.refuses }
				s := renderer(func(string) string {
					state := statePlaying
					if refusing() {
						state = tt.state
					}
					return "<CurrentTransportState>" + string(state) + "</CurrentTransportState>"
				})
				client := &s.transport.SOAPClient.HTTPClient
				answers := client.Transport
				client.Transport = actionTransport(func(r *http.Request) (*http.Response, error) {
					if !strings.Contains(fmt.Sprint(r.Header), "#Seek") {
						return answers.RoundTrip(r)
					}
					seeks++
					if !refusing() {
						return answers.RoundTrip(r)
					}
					body := fmt.Sprintf(
						`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>%d</errorCode></UPnPError></detail></s:Fault></s:Body></s:Envelope>`,
						tt.code,
					)
					return &http.Response{
						StatusCode:    http.StatusInternalServerError,
						Body:          io.NopCloser(strings.NewReader(body)),
						ContentLength: int64(len(body)),
					}, nil
				})
				err := s.Seek(t.Context(), time.Minute)
				if took := time.Since(began); (err != nil) != tt.fails || seeks != tt.seeks || took != tt.took {
					t.Errorf(
						"Seek() = %v after %v and %d requests, want it failed %v after %v and %d", err, took, seeks,
						tt.fails, tt.took, tt.seeks,
					)
				}
			})
		})
	}
}
