package dlna

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"

	"github.com/huin/goupnp"
	"github.com/huin/goupnp/soap"

	"github.com/stupside/castor/services/apiserver/internal/device"
	"github.com/stupside/castor/services/apiserver/internal/device/devicetest"
)

type actionTransport func(*http.Request) (*http.Response, error)

func (f actionTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAPlayTimeoutNeedsConfirmationOfTheRequestedStream(t *testing.T) {
	const target = "http://192.0.2.1:8080/media/stream"
	for _, tt := range []struct {
		name, state, uri string
		play, query      string
		states           []string
		playFaults       []int
		lockedReads      []string
		wantDuration     time.Duration
		wantRetry        int
		wantError        string
		firstPlayTime    time.Duration
		status           string
		cancelAt         string
		noProbe          bool
		want             bool
	}{
		{name: "acknowledged", noProbe: true, want: true},
		{
			name:          "first Play acknowledged after the retry window",
			firstPlayTime: 9 * time.Second,
			wantDuration:  9 * time.Second,
			noProbe:       true,
			want:          true,
		},
		{
			name:          "first Play locked after the retry window",
			firstPlayTime: 9 * time.Second,
			wantDuration:  9 * time.Second,
			playFaults:    []int{705},
			noProbe:       true,
			wantError:     "deadline exceeded",
		},
		{
			name:         "status locked until ready to retry",
			playFaults:   []int{705},
			lockedReads:  []string{"GetTransportInfo"},
			state:        "STOPPED",
			uri:          target,
			wantRetry:    1,
			want:         true,
			wantDuration: playTransitionPoll + transportLockedDelay,
		},
		{
			name:         "URI locked while playback starts",
			playFaults:   []int{701},
			lockedReads:  []string{"GetMediaInfo"},
			states:       []string{"STOPPED"},
			state:        "PLAYING",
			uri:          target,
			want:         true,
			wantDuration: playTransitionPoll + transportLockedDelay,
		},
		{
			name:         "locked URI belongs to another sender",
			playFaults:   []int{705},
			lockedReads:  []string{"GetMediaInfo"},
			state:        "STOPPED",
			uri:          target + "-old",
			wantError:    "different URI",
			wantDuration: playTransitionPoll + transportLockedDelay,
		},
		{
			name:          "locked read cannot extend the retry window",
			playFaults:    []int{705},
			lockedReads:   []string{"GetTransportInfo"},
			firstPlayTime: 7500 * time.Millisecond,
			wantDuration:  playTransitionTimeout,
			state:         "STOPPED",
			uri:           target,
			wantError:     "deadline exceeded",
		},
		{
			name:         "locked confirmation after Play timeout",
			play:         "timeout",
			lockedReads:  []string{"GetTransportInfo", "GetMediaInfo"},
			state:        "PLAYING",
			uri:          target,
			want:         true,
			wantDuration: actionTimeout + 2*transportLockedDelay,
		},
		{name: "701 but current stream is playing", playFaults: []int{701}, state: "PLAYING", uri: target, want: true},
		{
			name:       "701 while previous stream is playing",
			playFaults: []int{701},
			state:      "PLAYING",
			uri:        target + "-old",
			wantError:  "different URI",
		},
		{
			name:       "701 while no media is present",
			playFaults: []int{701},
			state:      "NO_MEDIA_PRESENT",
			wantError:  "NO_MEDIA_PRESENT",
		},
		{
			name:       "701 with renderer error",
			playFaults: []int{701},
			state:      "STOPPED",
			status:     "ERROR_OCCURRED",
			wantError:  "ERROR_OCCURRED",
		},
		{
			name:       "701 while renderer switches streams",
			playFaults: []int{701, 701},
			state:      "STOPPED",
			uri:        target,
			states:     []string{"TRANSITIONING", "STOPPED", "TRANSITIONING"},
			want:       true,
			wantRetry:  2,
		},
		{
			name:       "701 bounded retries",
			playFaults: []int{701, 701, 701, 701, 701},
			state:      "STOPPED",
			uri:        target,
			wantRetry:  4,
			wantError:  "attempt limit",
		},
		{
			name:         "last Play succeeded despite the fault",
			playFaults:   []int{705, 701, 705, 701, 701},
			states:       []string{"STOPPED", "STOPPED", "PAUSED_PLAYBACK", "STOPPED"},
			state:        "PLAYING",
			uri:          target,
			wantRetry:    4,
			wantDuration: 4 * playTransitionPoll,
			want:         true,
		},
		{name: "701 bounded waiting", playFaults: []int{701}, state: "TRANSITIONING", wantError: "deadline exceeded"},
		{
			name:          "701 budget includes first Play",
			playFaults:    []int{701},
			firstPlayTime: 7 * time.Second,
			wantDuration:  playTransitionTimeout,
			state:         "TRANSITIONING",
			wantError:     "deadline exceeded",
		},
		{
			name:         "URI unanswered after 705",
			playFaults:   []int{705},
			state:        "STOPPED",
			query:        "GetMediaInfo",
			wantDuration: playTransitionTimeout,
			wantError:    "deadline exceeded",
		},
		{
			name:       "705 on another stream",
			playFaults: []int{705},
			state:      "STOPPED",
			uri:        target + "-old",
			wantError:  "different URI",
		},
		{name: "705 when already playing", playFaults: []int{705}, state: "PLAYING", uri: target, want: true},
		{
			name:       "701 then 705",
			playFaults: []int{701, 705},
			state:      "PAUSED_PLAYBACK",
			uri:        target,
			wantRetry:  2,
			want:       true,
		},
		{
			name:         "mixed attempt limit",
			playFaults:   []int{705, 701, 705, 701, 705},
			state:        "STOPPED",
			uri:          target,
			wantRetry:    4,
			wantDuration: 4 * playTransitionPoll,
			wantError:    "attempt limit",
		},
		{
			name:          "705 budget includes first Play",
			playFaults:    []int{705},
			firstPlayTime: 7900 * time.Millisecond,
			state:         "STOPPED",
			uri:           target,
			wantDuration:  playTransitionTimeout,
			wantError:     "deadline exceeded",
		},
		{
			name:         "cancel during backoff",
			noProbe:      true,
			playFaults:   []int{705},
			state:        "STOPPED",
			uri:          target,
			cancelAt:     "backoff",
			wantDuration: 150 * time.Millisecond,
		},
		{
			name:         "unacknowledged second Play",
			playFaults:   []int{701},
			state:        "PLAYING",
			states:       []string{"STOPPED"},
			uri:          target,
			play:         "timeout",
			wantRetry:    1,
			want:         true,
			wantDuration: playTransitionTimeout,
		},
		{
			name:         "second Play timed out while stopped",
			playFaults:   []int{705},
			state:        "STOPPED",
			uri:          target,
			play:         "timeout",
			wantRetry:    1,
			wantError:    "deadline exceeded",
			wantDuration: playTransitionTimeout,
		},
		{
			name:   "error despite playing after timeout",
			play:   "timeout",
			state:  "PLAYING",
			status: "ERROR_OCCURRED",
			uri:    target,
		},
		{
			name:         "playing despite timeout",
			play:         "timeout",
			wantDuration: actionTimeout,
			state:        "PLAYING",
			uri:          target,
			want:         true,
		},
		{
			name:         "playing despite timeout, naming the stream its own way",
			play:         "timeout",
			wantDuration: actionTimeout,
			state:        "PLAYING",
			uri:          " " + strings.ToUpper(target) + " ",
			want:         true,
		},
		{name: "still stopped", play: "timeout", state: "STOPPED", uri: target},
		{name: "still buffering", play: "timeout", state: "TRANSITIONING", uri: target},
		{name: "playing another stream", play: "timeout", state: "PLAYING", uri: target + "-old"},
		{name: "state unanswered", play: "timeout", query: "GetTransportInfo"},
		{
			name:         "URI unanswered",
			play:         "timeout",
			wantDuration: heldPlayPatience + actionTimeout,
			state:        "PLAYING",
			query:        "GetMediaInfo",
		},
		{name: "explicit refusal", noProbe: true, play: "refused", state: "PLAYING", uri: target},
		{name: "SOAP refusal", noProbe: true, playFaults: []int{501}, state: "PLAYING", uri: target},
		{name: "cancelled", noProbe: true, play: "timeout", state: "PLAYING", uri: target, cancelAt: "Play"},
		{
			name:     "cancelled during confirmation",
			play:     "timeout",
			state:    "PLAYING",
			query:    "GetMediaInfo",
			cancelAt: "GetMediaInfo",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var actions []string
				var mu sync.Mutex
				var plays, polls int
				locks := tt.lockedReads
				client := soap.NewSOAPClient(url.URL{Scheme: "http", Host: "192.0.2.10", Path: "/control"})
				client.HTTPClient.Transport = actionTransport(func(r *http.Request) (*http.Response, error) {
					// A fake transport sees goupnp's headers before net/http canonicalizes them.
					var soapAction string
					for name, values := range r.Header {
						if strings.EqualFold(name, "SOAPAction") && len(values) > 0 {
							soapAction = values[0]
						}
					}
					action := strings.Split(strings.Trim(soapAction, `"`), "#")[1]
					mu.Lock()
					actions = append(actions, action)
					mu.Unlock()
					if action == "Play" {
						plays++
						if plays == 1 && tt.firstPlayTime > 0 {
							select {
							case <-time.After(tt.firstPlayTime):
							case <-r.Context().Done():
								return nil, r.Context().Err()
							}
						}
					}
					if action == "Play" && tt.play == "timeout" && plays > len(tt.playFaults) || action == tt.query {
						if tt.cancelAt == action {
							cancel()
						}
						<-r.Context().Done()
						return nil, r.Context().Err()
					}
					if action == "Play" && tt.play == "refused" {
						return nil, errors.New("device refused Play")
					}
					mu.Lock()
					defer mu.Unlock()
					var fault int
					switch {
					case action == "Play" && plays <= len(tt.playFaults):
						fault = tt.playFaults[plays-1]
					case len(locks) > 0 && action == locks[0]:
						fault, locks = transportLocked, locks[1:]
					}
					if fault != 0 {
						body := fmt.Sprintf(
							`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>%d</errorCode><errorDescription>Transition not available</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`,
							fault,
						)
						return &http.Response{
							StatusCode:    http.StatusInternalServerError,
							Body:          io.NopCloser(strings.NewReader(body)),
							ContentLength: int64(len(body)),
						}, nil
					}
					var body string
					switch action {
					case "GetTransportInfo":
						state := tt.state
						if polls < len(tt.states) {
							state = tt.states[polls]
						}
						polls++
						body = "<CurrentTransportState>" + state + "</CurrentTransportState><CurrentTransportStatus>" +
							tt.status + "</CurrentTransportStatus>"
					case "GetMediaInfo":
						body = "<CurrentURI>" + tt.uri + "</CurrentURI>"
					}
					body = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:` + action +
						`Response xmlns:u="urn:schemas-upnp-org:service:AVTransport:1">` + body + `</u:` + action +
						`Response></s:Body></s:Envelope>`
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
				})
				_, sinks := parseSinkProtocolInfo("http-get:*:video/mp2t:*")
				s := &session{transport: goupnp.ServiceClient{
					SOAPClient: client,
					Service:    &goupnp.Service{ServiceType: "urn:schemas-upnp-org:service:AVTransport:1"},
				}, sinks: sinks}
				u, _ := url.Parse(target)
				if tt.cancelAt == "backoff" {
					time.AfterFunc(150*time.Millisecond, cancel)
				}
				started := time.Now()
				err := s.Play(ctx, device.Playback{URL: u, Play: devicetest.Source(mediav1.Container_CONTAINER_MPEGTS)})
				if (err == nil) != tt.want {
					t.Fatalf("Play() = %v, want success %v; actions %v", err, tt.want, actions)
				}
				if tt.cancelAt != "" && !errors.Is(err, context.Canceled) {
					t.Fatalf("Play() = %v, want cancellation", err)
				}
				if len(locks) != 0 {
					t.Errorf("missing locked queries: %v", locks)
				}
				if plays != 1+tt.wantRetry {
					t.Errorf("sent %d Play commands, want %d", plays, 1+tt.wantRetry)
				}
				if tt.wantDuration > 0 && time.Since(started) != tt.wantDuration {
					t.Errorf("Play took %s, want %s including first Play", time.Since(started), tt.wantDuration)
				}
				if tt.wantError != "" && (err == nil || !strings.Contains(err.Error(), tt.wantError)) {
					t.Errorf("Play() = %v, want %q", err, tt.wantError)
				}
				if len(tt.playFaults) > 0 && !tt.want {
					if _, ok := errors.AsType[*soap.SOAPFaultError](err); !ok {
						t.Fatalf("Play() = %v, want preserved SOAP fault", err)
					}
				}
				if got := time.Since(started); got > heldPlayPatience+actionTimeout {
					t.Errorf("Play took %v, want at most a held Play and one bounded query", got)
				}
				if tt.noProbe && !slices.Equal(actions, []string{"SetAVTransportURI", "Play"}) {
					t.Errorf("unexpected actions: %v", actions)
				}
			})
		})
	}
}

func TestATransportStateIsWhatTheRendererHolds(t *testing.T) {
	for state, want := range map[transportState]device.Phase{
		"PLAYING":          device.Holding,
		"PAUSED_PLAYBACK":  device.Holding,
		"RECORDING":        device.Holding,
		"STOPPED":          device.Idle,
		"NO_MEDIA_PRESENT": device.Idle,
		"TRANSITIONING":    device.Settling,
		"PAUSED_RECORDING": device.Settling,
		"":                 device.Settling,
	} {
		if got := state.phase(); got != want {
			t.Errorf("%q is %v, want %v", state, got, want)
		}
	}
}

func TestAnUnbrokenRunOfFailedPollsIsNeededToEndTheCast(t *testing.T) {
	type answer = struct {
		info transportInfo
		err  error
	}
	gone := errors.New("connect: connection refused")
	var script []answer
	for range 2 {
		for range int(device.UnreachableWindow/device.PollInterval) - 1 {
			script = append(script, answer{err: gone})
		}
		script = append(script, answer{info: transportInfo{CurrentTransportState: "PLAYING"}})
	}
	script[len(script)-1].info.CurrentTransportState = "STOPPED"

	synctest.Test(t, func(t *testing.T) {
		calls := 0
		poll := func(context.Context) (transportInfo, error) {
			a := script[min(calls, len(script)-1)]
			calls++
			return a.info, a.err
		}
		if err := awaitTransportEnd(t.Context(), "Living Room", poll); err != nil {
			t.Fatalf("awaitTransportEnd() = %v, want nil: the device answered between the failures", err)
		}
		if calls != len(script) {
			t.Errorf("polled %d times, want %d", calls, len(script))
		}
	})
}

// playingDevice answers every GetTransportInfo with PLAYING, counting the polls.
type playingDevice struct{ polls atomic.Int32 }

func (r *playingDevice) RoundTrip(*http.Request) (*http.Response, error) {
	r.polls.Add(1)
	body := `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>` +
		`<u:GetTransportInfoResponse xmlns:u="urn:schemas-upnp-org:service:AVTransport:1">` +
		`<CurrentTransportState>PLAYING</CurrentTransportState><CurrentTransportStatus>OK</CurrentTransportStatus><CurrentSpeed>1</CurrentSpeed>` +
		`</u:GetTransportInfoResponse></s:Body></s:Envelope>`
	return &http.Response{
		StatusCode:    http.StatusOK,
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
	}, nil
}

func TestDLNAAnswersWhenTheCastEnds(t *testing.T) {
	dev := &playingDevice{}
	devicetest.AwaitsTheCastsEnd(t, func() device.Device {
		client := soap.NewSOAPClient(url.URL{Scheme: "http", Host: "192.0.2.10:2870", Path: "/control"})
		client.HTTPClient.Transport = dev
		return &session{transport: goupnp.ServiceClient{
			SOAPClient: client,
			Service:    &goupnp.Service{ServiceType: "urn:schemas-upnp-org:service:AVTransport:1"},
		}}
	})
	if dev.polls.Load() == 0 {
		t.Error("the suite never polled the device")
	}
}

func TestADeviceThatStaysStoppedNeverPlayedTheStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		polls := 0
		poll := func(context.Context) (transportInfo, error) {
			polls++
			return transportInfo{CurrentTransportState: "STOPPED"}, nil
		}
		err := awaitTransportEnd(t.Context(), "Living Room", poll)
		if err == nil || !strings.Contains(err.Error(), "refused the stream") {
			t.Fatalf("awaitTransportEnd() = %v, want the device named as having refused the stream", err)
		}
		if polls != idlePolls {
			t.Errorf("polled %d times, want %d", polls, idlePolls)
		}
	})
}

func TestADeviceBufferingBeforeItPlaysIsNotRefusing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		script := []transportState{"STOPPED", "STOPPED", "TRANSITIONING", "STOPPED", "PLAYING", "STOPPED"}
		i := 0
		poll := func(context.Context) (transportInfo, error) {
			state := script[i]
			i++
			return transportInfo{CurrentTransportState: state}, nil
		}
		if err := awaitTransportEnd(t.Context(), "Living Room", poll); err != nil || i != len(script) {
			t.Fatalf("awaitTransportEnd() = %v after %d polls, want a clean end once it played and stopped", err, i)
		}
	})
}

// renderer is a device answering each AVTransport action with the elements answer gives it.
func renderer(answer func(action string) string) *session {
	client := soap.NewSOAPClient(url.URL{Scheme: "http", Host: "192.0.2.10:2870", Path: "/control"})
	client.HTTPClient.Transport = actionTransport(func(r *http.Request) (*http.Response, error) {
		var action string
		for name, values := range r.Header {
			if strings.EqualFold(name, "SOAPAction") && len(values) > 0 {
				_, action, _ = strings.Cut(strings.Trim(values[0], `"`), "#")
			}
		}
		body := `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:` +
			action + `Response xmlns:u="urn:schemas-upnp-org:service:AVTransport:1">` +
			answer(action) + `</u:` + action + `Response></s:Body></s:Envelope>`
		return &http.Response{
			StatusCode:    http.StatusOK,
			Body:          io.NopCloser(strings.NewReader(body)),
			ContentLength: int64(len(body)),
		}, nil
	})
	return &session{
		transport: goupnp.ServiceClient{
			SOAPClient: client,
			Service:    &goupnp.Service{ServiceType: "urn:schemas-upnp-org:service:AVTransport:1"},
		},
	}
}

func TestADeviceThatStopsWithAnErrorFailsTheCast(t *testing.T) {
	for _, tt := range []struct {
		name   string
		script []string
		fails  bool
	}{
		{"stopped after playing", []string{"PLAYING OK", "STOPPED OK"}, false},
		{"stopped with an error after playing", []string{"PLAYING OK", "STOPPED ERROR_OCCURRED"}, true},
		{
			"an error left from an earlier playback",
			[]string{"STOPPED ERROR_OCCURRED", "PLAYING OK", "STOPPED OK"},
			false,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				polls := 0
				dev := renderer(func(string) string {
					state, status, _ := strings.Cut(tt.script[min(polls, len(tt.script)-1)], " ")
					polls++
					return "<CurrentTransportState>" + state + "</CurrentTransportState><CurrentTransportStatus>" +
						status + "</CurrentTransportStatus>"
				})
				err := dev.AwaitEnd(t.Context())
				if _, failed := errors.AsType[*device.PlaybackError](err); failed != tt.fails || !failed && err != nil {
					t.Fatalf("AwaitEnd = %v, want a playback error %v", err, tt.fails)
				}
				if polls != len(tt.script) {
					t.Errorf("polled %d times, want %d", polls, len(tt.script))
				}
			})
		})
	}
}

func TestADevicePositionSaysWhetherItsViewerHoldsIt(t *testing.T) {
	for state, paused := range map[string]bool{"PLAYING": false, "PAUSED_PLAYBACK": true} {
		dev := renderer(func(action string) string {
			if action == "GetPositionInfo" {
				return "<RelTime>0:01:30</RelTime>"
			}
			return "<CurrentTransportState>" + state +
				"</CurrentTransportState><CurrentTransportStatus>OK</CurrentTransportStatus>"
		})
		want := device.Playhead{At: 90 * time.Second, Paused: paused}
		if got, err := dev.Position(t.Context()); err != nil || got != want {
			t.Errorf("Position while %s = %v, %v; want %v", state, got, err, want)
		}
	}
}

func TestARendererThatTakesANewStreamOnlyOnceStoppedIsStoppedFirst(t *testing.T) {
	var actions []string
	stopped := false
	client := soap.NewSOAPClient(url.URL{Scheme: "http", Host: "192.0.2.10", Path: "/control"})
	client.HTTPClient.Transport = actionTransport(func(r *http.Request) (*http.Response, error) {
		var action string
		for name, values := range r.Header {
			if strings.EqualFold(name, "SOAPAction") && len(values) > 0 {
				_, action, _ = strings.Cut(strings.Trim(values[0], `"`), "#")
			}
		}
		actions = append(actions, action)
		stopped = stopped || action == "Stop"
		if action == "SetAVTransportURI" && !stopped {
			// LG's answer to a new stream while it holds a paused one.
			body := `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>701</errorCode><errorDescription>Transition not available</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`
			return &http.Response{
				StatusCode:    http.StatusInternalServerError,
				Body:          io.NopCloser(strings.NewReader(body)),
				ContentLength: int64(len(body)),
			}, nil
		}
		body := `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:` + action +
			`Response xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"></u:` + action +
			`Response></s:Body></s:Envelope>`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	_, sinks := parseSinkProtocolInfo("http-get:*:video/mp2t:*")
	s := &session{
		transport: goupnp.ServiceClient{
			SOAPClient: client,
			Service:    &goupnp.Service{ServiceType: "urn:schemas-upnp-org:service:AVTransport:1"},
		},
		sinks: sinks,
	}
	u, _ := url.Parse("http://192.0.2.1:8080/media/stream")
	if err := s.Play(t.Context(), device.Playback{
		URL:  u,
		Play: devicetest.Source(mediav1.Container_CONTAINER_MPEGTS),
	}); err != nil {
		t.Fatalf("Play() = %v; actions %v", err, actions)
	}
	if want := []string{"SetAVTransportURI", "Stop", "SetAVTransportURI", "Play"}; !slices.Equal(actions, want) {
		t.Fatalf("actions %v, want %v", actions, want)
	}
}

func TestAStopRefusedWithNothingLoadedHasNothingToStop(t *testing.T) {
	for _, tt := range []struct {
		state   string
		code    int
		refused bool
	}{
		// LG's answer to Stop while it holds no stream.
		{"NO_MEDIA_PRESENT", transitionUnavailable, false},
		{"STOPPED", transitionUnavailable, false},
		{"STOPPED", 501, false},
		{"PLAYING", transitionUnavailable, true},
		{"PLAYING", 501, true},
	} {
		client := soap.NewSOAPClient(url.URL{Scheme: "http", Host: "192.0.2.10", Path: "/control"})
		client.HTTPClient.Transport = actionTransport(func(r *http.Request) (*http.Response, error) {
			stop := false
			for name, values := range r.Header {
				stop = stop ||
					strings.EqualFold(name, "SOAPAction") && len(values) > 0 &&
						strings.HasSuffix(strings.Trim(values[0], `"`), "#Stop")
			}
			if stop {
				body := `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>` + strconv.Itoa(tt.code) + `</errorCode><errorDescription>Refused</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`
				return &http.Response{
					StatusCode:    http.StatusInternalServerError,
					Body:          io.NopCloser(strings.NewReader(body)),
					ContentLength: int64(len(body)),
				}, nil
			}
			body := `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:GetTransportInfoResponse xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"><CurrentTransportState>` + tt.state + `</CurrentTransportState><CurrentTransportStatus>OK</CurrentTransportStatus></u:GetTransportInfoResponse></s:Body></s:Envelope>`
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		s := &session{
			transport: goupnp.ServiceClient{
				SOAPClient: client,
				Service:    &goupnp.Service{ServiceType: "urn:schemas-upnp-org:service:AVTransport:1"},
			},
		}
		if err := s.stop(t.Context()); (err != nil) != tt.refused || tt.refused && !upnpError(err, tt.code) {
			t.Errorf("Stop answered %d while %s = %v, want a refusal %v", tt.code, tt.state, err, tt.refused)
		}
	}
}

func TestACancelWhileTheTransportStaysLockedCarriesItsCause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cause := errors.New("viewer stopped")
		ctx, cancel := context.WithCancelCause(t.Context())
		locked := &soap.SOAPFaultError{}
		locked.Detail.UPnPError.Errorcode = transportLocked
		err := retryTransportLocked(ctx, func() error { cancel(cause); return locked })
		if !errors.Is(err, cause) {
			t.Errorf("a cancel while the transport stayed locked ended with %v, want its cause", err)
		}
	})
}

const hangs = -1

// misbehaving is a renderer whose before says of each action: hangs, a UPnP error code, or 0 to let it be answered.
func misbehaving(answer func(action string) string, before func(action string) int) *session {
	s := renderer(answer)
	client := &s.transport.SOAPClient.HTTPClient
	answers := client.Transport
	client.Transport = actionTransport(func(r *http.Request) (*http.Response, error) {
		// net/http sends nothing on a context that has ended.
		if r.Context().Err() != nil {
			return nil, r.Context().Err()
		}
		var action string
		for name, values := range r.Header {
			if strings.EqualFold(name, "SOAPAction") && len(values) > 0 {
				_, action, _ = strings.Cut(strings.Trim(values[0], `"`), "#")
			}
		}
		switch code := before(action); code {
		case 0:
			return answers.RoundTrip(r)
		case hangs:
			<-r.Context().Done()
			return nil, r.Context().Err()
		default:
			body := fmt.Sprintf(
				`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>%d</errorCode></UPnPError></detail></s:Fault></s:Body></s:Envelope>`,
				code,
			)
			return &http.Response{
				StatusCode:    http.StatusInternalServerError,
				Body:          io.NopCloser(strings.NewReader(body)),
				ContentLength: int64(len(body)),
			}, nil
		}
	})
	_, s.sinks = parseSinkProtocolInfo("http-get:*:video/mp2t:*")
	return s
}

func playAt(ctx context.Context, s *session, at string) error {
	u, _ := url.Parse(at)
	return s.Play(ctx, device.Playback{URL: u, Play: devicetest.Source(mediav1.Container_CONTAINER_MPEGTS)})
}

func TestAStopGoesOutWithinItsCallersTimeWhenTheRendererNeverSaysWhatItHolds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stops := 0
		s := misbehaving(func(string) string { return "" }, func(action string) int {
			switch action {
			case "GetMediaInfo":
				return hangs
			case "Stop":
				stops++
			}
			return 0
		})
		if err := playAt(t.Context(), s, "http://192.0.2.1:8080/media/stream"); err != nil {
			t.Fatal(err)
		}
		// The media server gives a device this long before it hands it another stream.
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		if err := s.Stop(ctx); err != nil || stops != 1 {
			t.Errorf("Stop = %v after %d Stop actions, want exactly one the renderer obeyed", err, stops)
		}
	})
}

func TestAStreamTheRendererWasHandedWithoutAnsweringIsStopped(t *testing.T) {
	const first, second, third = "http://192.0.2.1:8080/media/first", "http://192.0.2.1:8080/media/second", "http://192.0.2.1:8080/media/third"
	for _, tt := range []struct {
		name string
		// played is the stream castor played before those whose hand-over fails with fault, if any.
		played, holds string
		failing       []string
		fault         int
		stops         int
	}{
		{name: "the first stream unanswered", failing: []string{first}, holds: first, fault: hangs, stops: 1},
		{
			name:    "a later stream unanswered but taken",
			played:  first,
			failing: []string{second},
			holds:   second,
			fault:   hangs,
			stops:   1,
		},
		{
			name:    "a later stream unanswered and not taken",
			played:  first,
			failing: []string{second},
			holds:   first,
			fault:   hangs,
			stops:   1,
		},
		{
			name:    "two later streams unanswered and neither taken",
			played:  first,
			failing: []string{second, third},
			holds:   first,
			fault:   hangs,
			stops:   1,
		},
		{name: "the first stream refused", failing: []string{first}, fault: 716},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				holds, fault, stops := tt.played, 0, 0
				s := misbehaving(func(action string) string {
					if action == "GetMediaInfo" {
						return "<CurrentURI>" + holds + "</CurrentURI>"
					}
					return ""
				}, func(action string) int {
					switch action {
					case "SetAVTransportURI":
						return fault
					case "Stop":
						stops++
					}
					return 0
				})
				if tt.played != "" {
					if err := playAt(t.Context(), s, tt.played); err != nil {
						t.Fatal(err)
					}
				}
				holds, fault = tt.holds, tt.fault
				for _, stream := range tt.failing {
					if err := playAt(t.Context(), s, stream); err == nil {
						t.Fatal("Play succeeded although its hand-over failed")
					}
				}
				if err := s.Stop(t.Context()); err != nil || stops != tt.stops {
					t.Errorf("Stop = %v after %d Stop actions, want %d", err, stops, tt.stops)
				}
			})
		})
	}
}

func TestACommandTheTransportIsLockedForIsSentAgain(t *testing.T) {
	for action, command := range map[string]func(*session, context.Context) error{
		"Stop":  (*session).Stop,
		"Pause": (*session).Pause,
		"Play":  (*session).Resume,
		"Seek":  func(s *session, ctx context.Context) error { return s.Seek(ctx, time.Minute) },
		"SetAVTransportURI": func(s *session, ctx context.Context) error {
			return playAt(ctx, s, "http://192.0.2.1:8080/media/next")
		},
	} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				locked, sent := false, 0
				s := misbehaving(func(action string) string {
					if action == "GetTransportInfo" {
						return "<CurrentTransportState>PLAYING</CurrentTransportState>"
					}
					return ""
				}, func(asked string) int {
					if asked != action {
						return 0
					}
					sent++
					if locked {
						locked = false
						return transportLocked
					}
					return 0
				})
				if err := playAt(t.Context(), s, "http://192.0.2.1:8080/media/stream"); err != nil {
					t.Fatal(err)
				}
				locked, sent = true, 0
				if err := command(s, t.Context()); err != nil || sent != 2 {
					t.Errorf("%s locked once = %v after %d requests, want it obeyed on the second", action, err, sent)
				}
			})
		})
	}
}

func TestACastEndsOnceAnotherSenderTakesTheRenderer(t *testing.T) {
	const ours, theirs = "http://192.0.2.1:8080/media/stream", "http://192.0.2.99/other.mp4"
	for _, tt := range []struct {
		name string
		// names is the stream the renderer names on each poll while it plays, the last one repeating.
		names []string
		ends  bool
	}{
		{"another sender's stream for good", []string{ours, ours, theirs, theirs}, true},
		{"another sender's stream before castor's was seen", []string{theirs}, false},
		{"another name for one poll", []string{ours, theirs, ours, theirs, "", theirs, ours}, false},
		{"no name after castor's", []string{ours, "NOT_IMPLEMENTED"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				polls := 0
				s := misbehaving(func(action string) string {
					switch action {
					case "GetMediaInfo":
						polls++
						return "<CurrentURI>" + tt.names[min(polls, len(tt.names))-1] + "</CurrentURI>"
					case "GetTransportInfo":
						return "<CurrentTransportState>PLAYING</CurrentTransportState><CurrentTransportStatus>OK</CurrentTransportStatus>"
					}
					return ""
				}, func(string) int { return 0 })
				if err := playAt(t.Context(), s, ours); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				err := s.AwaitEnd(ctx)
				if tt.ends && (err != nil || polls != len(tt.names)) {
					t.Errorf("AwaitEnd = %v after %d polls, want a clean end after %d", err, polls, len(tt.names))
				}
				if !tt.ends && !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("AwaitEnd = %v, want the cast still playing", err)
				}
			})
		})
	}
}

func TestAStreamAnotherSenderHandedTheRendererIsNotStopped(t *testing.T) {
	const ours = "http://192.0.2.1:8080/media/stream"
	for current, stops := range map[string]bool{
		ours: true, "": true, "NOT_IMPLEMENTED": true, " " + ours +
			" ": true, "HTTP://192.0.2.1:8080/MEDIA/stream": true,
		"http://192.0.2.99/other.mp4": false,
	} {
		var stopped atomic.Bool
		s := renderer(func(action string) string {
			switch action {
			case "GetMediaInfo":
				return "<CurrentURI>" + current + "</CurrentURI>"
			case "Stop":
				stopped.Store(true)
			}
			return ""
		})
		_, s.sinks = parseSinkProtocolInfo("http-get:*:video/mp2t:*")
		u, _ := url.Parse(ours)
		if err := s.Play(t.Context(), device.Playback{
			URL:  u,
			Play: devicetest.Source(mediav1.Container_CONTAINER_MPEGTS),
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.Stop(t.Context()); err != nil || stopped.Load() != stops {
			t.Errorf("renderer holding %q: Stop = %v, stopped %t, want stopped %t", current, err, stopped.Load(), stops)
		}
	}
}

func TestAPlayheadAskedOfTheStreamBeforeAPlayDoesNotTickTheNewOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rel := "0:00:42"
		held := make(chan struct{})
		var holding atomic.Bool
		holding.Store(true)
		s := renderer(func(action string) string {
			switch action {
			case "GetPositionInfo":
				return "<RelTime>" + rel + "</RelTime>"
			case "GetTransportInfo":
				if holding.CompareAndSwap(true, false) {
					<-held
				}
				return "<CurrentTransportState>PLAYING</CurrentTransportState><CurrentTransportStatus>OK</CurrentTransportStatus>"
			}
			return ""
		})
		_, s.sinks = parseSinkProtocolInfo("http-get:*:video/mp2t:*")
		u, _ := url.Parse("http://192.0.2.1:8080/media/first")
		_ = s.Play(t.Context(), device.Playback{URL: u, Play: devicetest.Source(mediav1.Container_CONTAINER_MPEGTS)})
		asked := make(chan struct{})
		go func() { _, _ = s.Position(t.Context()); close(asked) }()
		synctest.Wait()
		u, _ = url.Parse("http://192.0.2.1:8080/media/second")
		if err := s.Play(t.Context(), device.Playback{
			URL:  u,
			Play: devicetest.Source(mediav1.Container_CONTAINER_MPEGTS),
		}); err != nil {
			t.Fatal(err)
		}
		close(held)
		<-asked
		rel = "0:00:00"
		if head, err := s.Position(t.Context()); !errors.Is(err, device.ErrNoPosition) {
			t.Errorf(
				"a 0:00:00 of the second stream = %v, %v; want no position: the tick seen belonged to the first", head,
				err,
			)
		}
	})
}

func TestAPlayheadOfTheStreamPlayedUntilPlayLandsDoesNotTickTheNewOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		track, rel := "http://192.0.2.1:8080/media/first", "0:00:42"
		s := renderer(func(action string) string {
			switch action {
			case "GetPositionInfo":
				return "<TrackURI>" + track + "</TrackURI><RelTime>" + rel + "</RelTime>"
			case "GetTransportInfo":
				return "<CurrentTransportState>PLAYING</CurrentTransportState><CurrentTransportStatus>OK</CurrentTransportStatus>"
			}
			return ""
		})
		_, s.sinks = parseSinkProtocolInfo("http-get:*:video/mp2t:*")
		for _, stream := range []string{track, "http://192.0.2.1:8080/media/second"} {
			u, _ := url.Parse(stream)
			if err := s.Play(t.Context(), device.Playback{
				URL:  u,
				Play: devicetest.Source(mediav1.Container_CONTAINER_MPEGTS),
			}); err != nil {
				t.Fatal(err)
			}
		}
		u, _ := url.Parse("http://192.0.2.1:8080/media/second")
		if head, err := s.Position(t.Context()); !errors.Is(err, device.ErrNoPosition) {
			t.Errorf("the first stream's playhead = %v, %v; want no position of the second", head, err)
		}
		track, rel = u.String(), "0:00:00"
		if head, err := s.Position(t.Context()); !errors.Is(err, device.ErrNoPosition) {
			t.Errorf(
				"a 0:00:00 of the second stream = %v, %v; want no position: only the first was seen moving", head, err,
			)
		}
		rel = "0:00:03"
		if head, err := s.Position(t.Context()); err != nil || head.At != 3*time.Second {
			t.Errorf("the second stream moving = %v, %v; want 3s", head, err)
		}
	})
}

func TestALateAnswerAboutAReplacedStreamKeepsTheNewStreamsTick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rel := "0:00:42"
		held := make(chan struct{})
		var holding atomic.Bool
		holding.Store(true)
		s := renderer(func(action string) string {
			switch action {
			case "GetPositionInfo":
				return "<RelTime>" + rel + "</RelTime>"
			case "GetTransportInfo":
				if holding.CompareAndSwap(true, false) {
					<-held
				}
				return "<CurrentTransportState>PLAYING</CurrentTransportState><CurrentTransportStatus>OK</CurrentTransportStatus>"
			}
			return ""
		})
		_, s.sinks = parseSinkProtocolInfo("http-get:*:video/mp2t:*")
		u, _ := url.Parse("http://192.0.2.1:8080/media/first")
		_ = s.Play(t.Context(), device.Playback{URL: u, Play: devicetest.Source(mediav1.Container_CONTAINER_MPEGTS)})
		late := make(chan struct{})
		go func() { _, _ = s.Position(t.Context()); close(late) }()
		synctest.Wait()
		u, _ = url.Parse("http://192.0.2.1:8080/media/second")
		_ = s.Play(t.Context(), device.Playback{URL: u, Play: devicetest.Source(mediav1.Container_CONTAINER_MPEGTS)})
		if _, err := s.Position(t.Context()); err != nil {
			t.Fatal(err)
		}
		close(held)
		<-late
		rel = "0:00:00"
		if head, err := s.Position(t.Context()); err != nil {
			t.Errorf(
				"the second stream back at 0:00:00 after it moved = %v, %v; the first's late answer erased its tick",
				head, err,
			)
		}
	})
}

func TestARendererNamingItsTrackOtherwiseStillReportsWhereItPlays(t *testing.T) {
	for _, track := range []string{
		"", "NOT_IMPLEMENTED", " http://192.0.2.1:8080/media/second ", "HTTP://192.0.2.1:8080/MEDIA/second",
	} {
		synctest.Test(t, func(t *testing.T) {
			s := renderer(func(action string) string {
				switch action {
				case "GetPositionInfo":
					return "<TrackURI>" + track + "</TrackURI><RelTime>0:00:07</RelTime>"
				case "GetTransportInfo":
					return "<CurrentTransportState>PLAYING</CurrentTransportState><CurrentTransportStatus>OK</CurrentTransportStatus>"
				}
				return ""
			})
			_, s.sinks = parseSinkProtocolInfo("http-get:*:video/mp2t:*")
			// The one it plays may be one it was handed before.
			for _, stream := range []string{
				"http://192.0.2.1:8080/media/second", "http://192.0.2.1:8080/media/first",
				"http://192.0.2.1:8080/media/second",
			} {
				u, _ := url.Parse(stream)
				if err := s.Play(t.Context(), device.Playback{
					URL:  u,
					Play: devicetest.Source(mediav1.Container_CONTAINER_MPEGTS),
				}); err != nil {
					t.Fatal(err)
				}
			}
			if head, err := s.Position(t.Context()); err != nil || head.At != 7*time.Second {
				t.Errorf("a renderer naming its track %q = %v, %v; want 7s", track, head, err)
			}
		})
	}
}

func TestTransportLockStopsAtTheLastAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		locked := &soap.SOAPFaultError{}
		locked.Detail.UPnPError.Errorcode = transportLocked
		start := time.Now()
		calls := 0
		err := retryTransportLocked(t.Context(), func() error { calls++; return locked })
		if !errors.Is(err, locked) || calls != 5 || time.Since(start) != 4*transportLockedDelay {
			t.Fatalf("calls=%d elapsed=%v err=%v", calls, time.Since(start), err)
		}
	})
}

func TestAPauseTheRendererDoesNotHaveIsRefusedAsUnsupported(t *testing.T) {
	for code, unsupported := range map[string]bool{"401": true, "602": true, "701": false} {
		client := soap.NewSOAPClient(url.URL{Scheme: "http", Host: "192.0.2.10", Path: "/control"})
		client.HTTPClient.Transport = actionTransport(func(*http.Request) (*http.Response, error) {
			// Gigaset's speakers answer Pause with 401 Invalid Action, every time.
			body := `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>` + code + `</errorCode><errorDescription>Refused</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`
			return &http.Response{
				StatusCode:    http.StatusInternalServerError,
				Body:          io.NopCloser(strings.NewReader(body)),
				ContentLength: int64(len(body)),
			}, nil
		})
		s := &session{
			transport: goupnp.ServiceClient{
				SOAPClient: client,
				Service:    &goupnp.Service{ServiceType: "urn:schemas-upnp-org:service:AVTransport:1"},
			},
		}
		err := s.Pause(t.Context())
		if err == nil || errors.Is(err, device.ErrUnsupported) != unsupported {
			t.Errorf("Pause answered %s = %v, want unsupported %v", code, err, unsupported)
		}
	}
}
