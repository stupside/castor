package chromecast

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	castmedia "github.com/vishen/go-chromecast/cast"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
	castorv1 "github.com/stupside/castor/gen/castor/v1"
	"github.com/stupside/castor/services/apiserver/internal/device"
	"github.com/stupside/castor/services/apiserver/internal/device/devicetest"
)

// receiverAnswering is a Cast receiver on the other end of a pipe; loadAnswers says what it sends once LOAD arrives.
func receiverAnswering(t *testing.T, loadAnswers func(requestID int, load mediaItem) []any) *session {
	t.Helper()
	return receiverSaying(t, running, loadAnswers)
}

// running is the receiver status of a device with the Default Media Receiver up.
func running(requestID int) any {
	status := castmedia.ReceiverStatusResponse{Type: "RECEIVER_STATUS", RequestId: requestID}
	status.Status.Applications = []castmedia.Application{
		{AppId: defaultMediaReceiver, SessionId: "session-1", TransportId: "transport-1"},
	}
	return status
}

// receiverSaying is receiverAnswering answering GET_STATUS with status.
func receiverSaying(
	t *testing.T,
	status func(requestID int) any,
	loadAnswers func(requestID int, load mediaItem) []any,
) *session {
	t.Helper()
	near, far := net.Pipe()
	dev := &session{}
	dev.ch = newChannel(near, dev.watchMessage)
	var receiver *channel
	receiver = newChannel(far, func(_ messageHeader, payload []byte) {
		var req struct {
			Type      string    `json:"type"`
			RequestID int       `json:"requestId"`
			Media     mediaItem `json:"media"`
		}
		if json.Unmarshal(payload, &req) != nil {
			return
		}
		var answers []any
		switch req.Type {
		case "GET_STATUS":
			answers = []any{status(req.RequestID)}
		case "LOAD":
			answers = loadAnswers(req.RequestID, req.Media)
		}
		for _, a := range answers {
			if receiver.send(t.Context(), senderID, nsMedia, a) != nil {
				return
			}
		}
	})
	t.Cleanup(func() {
		_ = dev.Close()
		_ = receiver.Close()
	})
	return dev
}

func mediaStatus(requestID int, content, playerState, idleReason string) castmedia.MediaStatusResponse {
	return castmedia.MediaStatusResponse{
		Type:      "MEDIA_STATUS",
		RequestId: requestID,
		Status: []castmedia.Media{
			{
				MediaSessionId: 1,
				PlayerState:    playerState,
				IdleReason:     idleReason,
				Media:          castmedia.MediaItem{ContentId: content},
			},
		},
	}
}

// A device's own answers carry fields and spellings go-chromecast's structs never produce, so they are read as captured.
func TestADevicesAnswersAreReadAsItSendsThem(t *testing.T) {
	stream := &url.URL{Scheme: "http", Host: "media.test", Path: "/stream.mp4", RawQuery: "a=1&b=2"}
	dev := receiverSaying(t, func(id int) any {
		return jsontext.Value(fmt.Sprintf(
			`{"requestId":%d,"status":{"applications":[{"appId":"CC1AD845","appType":"WEB","displayName":"Default Media Receiver","iconUrl":"","isIdleScreen":false,"launchedFromCloud":false,"namespaces":[{"name":"urn:x-cast:com.google.cast.media"}],"sessionId":"7E2FF513","statusText":"Default Media Receiver","transportId":"7E2FF513","universalAppId":"CC1AD845"}],"userEq":{},"volume":{"controlType":"attenuation","level":1.0,"muted":false,"stepInterval":0.05000000074505806}},"type":"RECEIVER_STATUS"}`,
			id,
		))
	}, func(id int, load mediaItem) []any {
		return []any{
			jsontext.Value(fmt.Sprintf(
				`{"type":"MEDIA_STATUS","status":[{"mediaSessionId":1,"playbackRate":1,"playerState":"BUFFERING","currentTime":0,"supportedMediaCommands":12303,"volume":{"level":1,"muted":false},"activeTrackIds":[],"media":{"contentId":%q,"streamType":"BUFFERED","contentType":"video/mp4","mediaCategory":"VIDEO","duration":596.474195,"tracks":[{"trackId":1,"type":"VIDEO"}]},"currentItemId":1,"repeatMode":"REPEAT_OFF"}],"requestId":%d}`,
				load.ContentId, id,
			)),
			jsontext.Value(`{"type":"MEDIA_STATUS","status":[{"mediaSessionId":1,"playbackRate":1,"playerState":"PLAYING","currentTime":1.5,"supportedMediaCommands":12303,"volume":{"level":1,"muted":false},"currentItemId":1,"repeatMode":"REPEAT_OFF"}],"requestId":0}`),
			jsontext.Value(`{"type":"MEDIA_STATUS","status":[{"mediaSessionId":1,"playbackRate":1,"playerState":"IDLE","currentTime":596.4,"supportedMediaCommands":12303,"volume":{"level":1,"muted":false},"currentItemId":1,"idleReason":"FINISHED","extendedStatus":null}],"requestId":0}`),
		}
	})
	if err := dev.Play(t.Context(), device.Playback{
		URL:  stream,
		Play: devicetest.Source(mediav1.Container_CONTAINER_MP4),
	}); err != nil {
		t.Fatal(err)
	}
	if err := dev.AwaitEnd(t.Context()); err != nil {
		t.Errorf("AwaitEnd = %v, want the device's finish read as a clean end", err)
	}
}

func TestChromecastPositionIsTheCurrentTimeOfTheMediaItLoaded(t *testing.T) {
	stream := &url.URL{Scheme: "http", Host: "media.test", Path: "/stream.mp4"}
	for _, tt := range []struct {
		name, status string
		want         device.Playhead
		err          error
	}{
		{
			"its own session among others",
			`[{"mediaSessionId":2,"currentTime":99},{"mediaSessionId":1,"playerState":"PLAYING","currentTime":12.5}]`,
			device.Playhead{At: 12500 * time.Millisecond},
			nil,
		},
		{
			"paused by its viewer",
			`[{"mediaSessionId":1,"playerState":"PAUSED","currentTime":30}]`,
			device.Playhead{At: 30 * time.Second, Paused: true},
			nil,
		},
		{
			"a status without a current time",
			`[{"mediaSessionId":1,"playerState":"PLAYING"}]`,
			device.Playhead{},
			device.ErrNoPosition,
		},
		{"only another session", `[{"mediaSessionId":2,"currentTime":99}]`, device.Playhead{}, device.ErrNoPosition},
	} {
		t.Run(tt.name, func(t *testing.T) {
			asked := false
			dev := receiverSaying(t, func(id int) any {
				// Play asks the receiver once; every later GET_STATUS is Position's.
				if asked {
					return jsontext.Value(fmt.Sprintf(
						`{"type":"MEDIA_STATUS","requestId":%d,"status":%s}`, id, tt.status,
					))
				}
				asked = true
				return running(id)
			}, func(id int, load mediaItem) []any {
				return []any{mediaStatus(id, load.ContentId, "BUFFERING", "")}
			})
			if _, err := dev.Position(t.Context()); !errors.Is(err, device.ErrNoPosition) {
				t.Fatalf("Position before any Play = %v, want ErrNoPosition", err)
			}
			if err := dev.Play(t.Context(), device.Playback{
				URL:  stream,
				Play: devicetest.Source(mediav1.Container_CONTAINER_MP4),
			}); err != nil {
				t.Fatal(err)
			}
			if got, err := dev.Position(t.Context()); got != tt.want || !errors.Is(err, tt.err) {
				t.Errorf("Position = %v, %v; want %v, %v", got, err, tt.want, tt.err)
			}
		})
	}
}

func TestChromecastLoadIncludesSelectedMovieDetails(t *testing.T) {
	info := &castorv1.MediaInfo{
		Title:       "The Matrix",
		Synopsis:    "A hacker learns the truth.",
		ImageUrl:    "https://image.tmdb.org/t/p/w500/matrix.jpg",
		ReleaseDate: "1999-03-31",
	}
	loaded := make(chan castmedia.MediaMetadata, 1)
	dev := receiverAnswering(t, func(id int, load mediaItem) []any {
		loaded <- load.Metadata
		return []any{mediaStatus(id, load.ContentId, "BUFFERING", "")}
	})
	stream := &url.URL{Scheme: "http", Host: "media.test", Path: "/movie.mp4"}
	if err := dev.Play(t.Context(), device.Playback{
		URL:  stream,
		Play: devicetest.Source(mediav1.Container_CONTAINER_MP4),
		Info: info,
	}); err != nil {
		t.Fatal(err)
	}
	got := <-loaded
	if got.Title != info.Title || got.Subtitle != info.Synopsis || got.ReleaseDate != info.ReleaseDate ||
		len(got.Images) != 1 || got.Images[0].URL != info.ImageUrl {
		t.Errorf("LOAD metadata = %+v, want %+v", got, info)
	}
}

func TestChromecastPlayReturnsTheReceiversVerdictOnTheLoad(t *testing.T) {
	stream := &url.URL{Scheme: "http", Host: "origin.test", Path: "/stream.m3u8"}
	for _, tt := range []struct {
		name    string
		answer  func(id int, load mediaItem) []any
		wantErr bool
	}{
		{"initial idle without a session is not a refusal", func(id int, load mediaItem) []any {
			initial := mediaStatus(id, load.ContentId, "IDLE", "")
			initial.Status[0].MediaSessionId = 0
			return []any{initial, mediaStatus(0, load.ContentId, "PLAYING", "")}
		}, false},
		{"a buffering load is accepted", func(id int, load mediaItem) []any {
			return []any{mediaStatus(id, load.ContentId, "BUFFERING", "")}
		}, false},
		{"a load failure fails the hand-off", func(id int, load mediaItem) []any {
			return []any{
				mediaStatus(0, load.ContentId, "IDLE", "ERROR"),
				castmedia.PayloadHeader{Type: "LOAD_FAILED", RequestId: id},
			}
		}, true},
		{"an invalid request fails the hand-off", func(id int, _ mediaItem) []any {
			return []any{castmedia.PayloadHeader{Type: "INVALID_REQUEST", RequestId: id}}
		}, true},
		{"a status already idle on an error fails the hand-off", func(id int, load mediaItem) []any {
			return []any{mediaStatus(id, load.ContentId, "IDLE", "ERROR")}
		}, true},
		{"a status for an older stream does not accept the load", func(id int, _ mediaItem) []any {
			return []any{mediaStatus(id, "http://origin.test/previous.mp4", "PLAYING", "")}
		}, true},
		{"a status that names no stream does not accept the load", func(id int, _ mediaItem) []any {
			return []any{mediaStatus(id, "", "PLAYING", "")}
		}, true},
		{"another media session beside this load is ignored", func(id int, load mediaItem) []any {
			answer := mediaStatus(id, load.ContentId, "BUFFERING", "")
			answer.Status = append([]castmedia.Media{
				{
					MediaSessionId: 2,
					PlayerState:    "IDLE",
					IdleReason:     "ERROR",
					Media:          castmedia.MediaItem{ContentId: "http://origin.test/previous.mp4"},
				},
			}, answer.Status...)
			return []any{answer}
		}, false},
		{"an empty status does not accept the load", func(id int, _ mediaItem) []any {
			return []any{castmedia.MediaStatusResponse{Type: msgMediaStatus, RequestId: id}}
		}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dev := receiverAnswering(t, tt.answer)
			err := dev.Play(t.Context(), device.Playback{
				URL:  stream,
				Play: devicetest.Source(mediav1.Container_CONTAINER_HLS),
			})
			if (err != nil) != tt.wantErr {
				t.Errorf("Play = %v, want error %v", err, tt.wantErr)
			}
		})
	}
}

func TestALoadNamesItsContainerAsAReceiverKnowsIt(t *testing.T) {
	loaded := make(chan string, 1)
	dev := receiverAnswering(t, func(id int, load mediaItem) []any {
		loaded <- load.ContentType
		return []any{mediaStatus(id, load.ContentId, "BUFFERING", "")}
	})
	if err := dev.Play(t.Context(), device.Playback{
		URL:  &url.URL{Scheme: "http", Host: "media.test", Path: "/stream.m3u8"},
		Play: devicetest.Source(mediav1.Container_CONTAINER_HLS),
	}); err != nil {
		t.Fatal(err)
	}
	if got := <-loaded; got != "application/x-mpegURL" {
		t.Errorf("the receiver was asked to load %q, want the HLS MIME type", got)
	}
}

func TestALoadSaysWhenAPlaylistIsCutIntoFMP4(t *testing.T) {
	for _, tt := range []struct {
		name string
		play *mediav1.DeviceCommand_Play
		want string
	}{
		{
			"a playlist of fragmented MP4",
			devicetest.Playlist(mediav1.DeviceCommand_Play_Playlist_CONTAINER_MP4),
			"fmp4",
		},
		{"a playlist of MPEG-TS", devicetest.Playlist(mediav1.DeviceCommand_Play_Playlist_CONTAINER_MPEGTS), ""},
		{"a source playlist is left to the receiver", devicetest.Source(mediav1.Container_CONTAINER_HLS), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			loaded := make(chan mediaItem, 1)
			dev := receiverAnswering(t, func(id int, load mediaItem) []any {
				loaded <- load
				return []any{mediaStatus(id, load.ContentId, "BUFFERING", "")}
			})
			if err := dev.Play(t.Context(), device.Playback{
				URL:  &url.URL{Scheme: "http", Host: "media.test", Path: "/stream.m3u8"},
				Play: tt.play,
			}); err != nil {
				t.Fatal(err)
			}
			if got := <-loaded; got.HLSSegmentFormat != tt.want || got.HLSVideoSegmentFormat != tt.want {
				t.Errorf("segment formats = %q, %q, want %q", got.HLSSegmentFormat, got.HLSVideoSegmentFormat, tt.want)
			}
		})
	}
}

func TestALoadSaysWhetherTheStreamEnds(t *testing.T) {
	for _, tt := range []struct {
		name string
		play *mediav1.DeviceCommand_Play
		want string
	}{
		{"a source with an end", devicetest.Source(mediav1.Container_CONTAINER_MP4), "BUFFERED"},
		{
			"a served stream with an end",
			devicetest.Served(
				mediav1.DeviceCommand_Play_Progressive_CONTAINER_MPEGTS, time.Hour,
				mediav1.DeviceCommand_Play_Runtime_SEEK_START,
			),
			"BUFFERED",
		},
		{"a playlist with an end", devicetest.Playlist(mediav1.DeviceCommand_Play_Playlist_CONTAINER_MP4), "BUFFERED"},
		{"a live source", devicetest.Live(devicetest.Source(mediav1.Container_CONTAINER_HLS)), "LIVE"},
		{
			"a live served stream",
			devicetest.Live(devicetest.Served(mediav1.DeviceCommand_Play_Progressive_CONTAINER_MPEGTS, 0, 0)),
			"LIVE",
		},
		{
			"a live playlist",
			devicetest.Live(devicetest.Playlist(mediav1.DeviceCommand_Play_Playlist_CONTAINER_MP4)),
			"LIVE",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			loaded := make(chan mediaItem, 1)
			dev := receiverAnswering(t, func(id int, load mediaItem) []any {
				loaded <- load
				return []any{mediaStatus(id, load.ContentId, "BUFFERING", "")}
			})
			if err := dev.Play(t.Context(), device.Playback{
				URL:  &url.URL{Scheme: "http", Host: "media.test", Path: "/stream"},
				Play: tt.play,
			}); err != nil {
				t.Fatal(err)
			}
			if got := <-loaded; got.StreamType != tt.want {
				t.Errorf("stream type = %q, want %q", got.StreamType, tt.want)
			}
		})
	}
}

func TestAnErrorTheReceiverGaveEndsTheCastNamingItsCode(t *testing.T) {
	stream := &url.URL{Scheme: "http", Host: "media.test", Path: "/stream.m3u8"}
	play := func(dev *session) error {
		return dev.Play(t.Context(), device.Playback{
			URL:  stream,
			Play: devicetest.Source(mediav1.Container_CONTAINER_HLS),
		})
	}
	t.Run("a refused load", func(t *testing.T) {
		dev := receiverAnswering(t, func(id int, _ mediaItem) []any {
			return []any{map[string]any{"type": "LOAD_FAILED", "requestId": id, "detailedErrorCode": 104}}
		})
		if err := play(dev); err == nil || !strings.Contains(err.Error(), "receiver error code 104") {
			t.Errorf("Play = %v, want the refusal to name the receiver's code 104", err)
		}
	})
	t.Run("a cast failing while it plays", func(t *testing.T) {
		dev := receiverAnswering(t, func(id int, load mediaItem) []any {
			return []any{
				mediaStatus(id, load.ContentId, "PLAYING", ""),
				map[string]any{"type": "ERROR", "detailedErrorCode": 905},
				mediaStatus(0, load.ContentId, "IDLE", "ERROR"),
			}
		})
		if err := play(dev); err != nil {
			t.Fatal(err)
		}
		if err := dev.AwaitEnd(t.Context()); err == nil || !strings.Contains(err.Error(), "receiver error code 905") {
			t.Errorf("AwaitEnd = %v, want the end to name the receiver's code 905", err)
		}
	})
	t.Run("a refusal that gave none", func(t *testing.T) {
		dev := receiverAnswering(t, func(id int, _ mediaItem) []any {
			return []any{castmedia.PayloadHeader{Type: "LOAD_FAILED", RequestId: id}}
		})
		if err := play(dev); err == nil || strings.Contains(err.Error(), "receiver error code") {
			t.Errorf("Play = %v, want a refusal naming no code", err)
		}
	})
	t.Run("a code of an earlier play", func(t *testing.T) {
		loads := 0
		dev := receiverAnswering(t, func(id int, load mediaItem) []any {
			loads++
			if loads == 1 {
				return []any{
					mediaStatus(id, load.ContentId, "PLAYING", ""),
					map[string]any{"type": "ERROR", "detailedErrorCode": 905},
					mediaStatus(0, load.ContentId, "IDLE", "FINISHED"),
				}
			}
			return []any{castmedia.PayloadHeader{Type: "LOAD_FAILED", RequestId: id}}
		})
		if err := play(dev); err != nil {
			t.Fatal(err)
		}
		if err := dev.AwaitEnd(t.Context()); err != nil {
			t.Fatalf("the first cast ended with %v, want a clean end", err)
		}
		if err := play(dev); err == nil || strings.Contains(err.Error(), "receiver error code") {
			t.Errorf("Play = %v, want the second refusal not to name the first cast's code", err)
		}
	})
}

func TestAPlayRetriedAfterARefusedOneIsAwaitedToItsOwnEnd(t *testing.T) {
	refused := &url.URL{Scheme: "http", Host: "media.test", Path: "/attempt-1.mp4"}
	retried := &url.URL{Scheme: "http", Host: "media.test", Path: "/attempt-2.mp4"}
	dev := receiverAnswering(t, func(id int, load mediaItem) []any {
		if load.ContentId == refused.String() {
			return []any{
				mediaStatus(0, load.ContentId, "IDLE", "ERROR"),
				castmedia.PayloadHeader{Type: "LOAD_FAILED", RequestId: id},
			}
		}
		return []any{mediaStatus(id, load.ContentId, "PLAYING", ""), mediaStatus(0, load.ContentId, "IDLE", "FINISHED")}
	})
	if err := dev.Play(t.Context(), device.Playback{
		URL:  refused,
		Play: devicetest.Source(mediav1.Container_CONTAINER_MP4),
	}); err == nil {
		t.Fatal("the receiver refused the first load, yet Play accepted it")
	}
	if err := dev.Play(t.Context(), device.Playback{
		URL:  retried,
		Play: devicetest.Source(mediav1.Container_CONTAINER_MP4),
	}); err != nil {
		t.Fatal(err)
	}
	if err := dev.AwaitEnd(t.Context()); err != nil {
		t.Errorf("AwaitEnd = %v, want the retried playback's clean finish rather than the refused one's error", err)
	}
}

// A receiver that already has the URL loaded reports that older media session as interrupted before it answers the LOAD.
func TestAPlayFollowsItsOwnMediaSessionAmongThoseOfTheSameURL(t *testing.T) {
	for _, tt := range []struct {
		name string
		// older is what the receiver says of the older session, whose id is 1, before the LOAD's own of id 2.
		older    []string
		answered bool
	}{
		{"an interrupted one", []string{"IDLE INTERRUPTED"}, true},
		{"one that played until interrupted", []string{"PLAYING", "IDLE INTERRUPTED"}, true},
		{"one that played until interrupted, the load never answered", []string{"PLAYING", "IDLE INTERRUPTED"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				stream := &url.URL{Scheme: "http", Host: "media.test", Path: "/stream.mp4"}
				dev, heard := receiverRecording(t, func(id int, load mediaItem) []any {
					var said []any
					for _, older := range tt.older {
						state, reason, _ := strings.Cut(older, " ")
						said = append(said, mediaStatus(0, load.ContentId, state, reason))
					}
					if !tt.answered {
						id = 0
					}
					loaded := mediaStatus(id, load.ContentId, "BUFFERING", "")
					loaded.Status[0].MediaSessionId = 2
					return append(said, loaded)
				}, func(id int, command mediaCommand) []any {
					paused := mediaStatus(id, "", "PAUSED", "")
					paused.Status[0].MediaSessionId = 2
					finished := mediaStatus(0, stream.String(), "IDLE", "FINISHED")
					finished.Status[0].MediaSessionId = 2
					return []any{paused, finished}
				})
				loading, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				err := dev.Play(loading, device.Playback{
					URL:  stream,
					Play: devicetest.Source(mediav1.Container_CONTAINER_MP4),
				})
				if (err == nil) != tt.answered {
					t.Fatalf("Play = %v, want it answered %v", err, tt.answered)
				}
				playing, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				if err := dev.AwaitEnd(playing); !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("AwaitEnd = %v while the media the Play loaded still plays", err)
				}
				if err := dev.Pause(t.Context()); err != nil {
					t.Fatal(err)
				}
				if got := heard(); len(got) != 1 || got[0].MediaSessionID != 2 {
					t.Errorf("the receiver heard %+v, want one PAUSE of media session 2", got)
				}
				ending, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				if err := dev.AwaitEnd(ending); err != nil {
					t.Errorf("AwaitEnd = %v once the media the Play loaded finished, want a clean end", err)
				}
			})
		})
	}
}

func TestAPlayAbandonedForANewerOneLeavesTheNewerOneWatched(t *testing.T) {
	abandoned := &url.URL{Scheme: "http", Host: "media.test", Path: "/attempt-1.mp4"}
	current := &url.URL{Scheme: "http", Host: "media.test", Path: "/attempt-2.mp4"}
	loading := make(chan struct{})
	dev := receiverAnswering(t, func(id int, load mediaItem) []any {
		if load.ContentId == abandoned.String() {
			close(loading)
			return nil
		}
		return []any{mediaStatus(id, load.ContentId, "BUFFERING", "")}
	})
	ctx, abandon := context.WithCancel(t.Context())
	first := make(chan error, 1)
	go func() {
		first <- dev.Play(ctx, device.Playback{
			URL:  abandoned,
			Play: devicetest.Source(mediav1.Container_CONTAINER_MP4),
		})
	}()
	<-loading
	if err := dev.Play(t.Context(), device.Playback{
		URL:  current,
		Play: devicetest.Source(mediav1.Container_CONTAINER_MP4),
	}); err != nil {
		t.Fatal(err)
	}
	abandon()
	if err := <-first; err == nil {
		t.Fatal("the abandoned Play reported the load it never heard back about as accepted")
	}
	dev.watchMu.Lock()
	defer dev.watchMu.Unlock()
	if dev.watch == nil || dev.watch.content != current.String() {
		t.Errorf("after the abandoned Play failed the watch is %+v, want it still on the newer Play's media", dev.watch)
	}
}

// The receiver cancels a superseded LOAD under that LOAD's request id.
func TestAnEarlierLoadsCancellationLeavesTheNewerCastPlaying(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		abandoned := &url.URL{Scheme: "http", Host: "media.test", Path: "/attempt-1.m3u8"}
		current := &url.URL{Scheme: "http", Host: "media.test", Path: "/attempt-2.m3u8"}
		loading := make(chan struct{})
		first := 0
		dev := receiverAnswering(t, func(id int, load mediaItem) []any {
			if load.ContentId == abandoned.String() {
				first = id
				close(loading)
				return nil
			}
			return []any{
				castmedia.PayloadHeader{Type: "LOAD_CANCELLED", RequestId: first},
				mediaStatus(id, load.ContentId, "BUFFERING", ""),
				mediaStatus(0, load.ContentId, "PLAYING", ""),
			}
		})
		ctx, abandon := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			done <- dev.Play(ctx, device.Playback{
				URL:  abandoned,
				Play: devicetest.Source(mediav1.Container_CONTAINER_HLS),
			})
		}()
		<-loading
		abandon()
		<-done
		if err := dev.Play(t.Context(), device.Playback{
			URL:  current,
			Play: devicetest.Source(mediav1.Container_CONTAINER_HLS),
		}); err != nil {
			t.Fatal(err)
		}
		// Shorter than the heartbeat's silence window.
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := dev.AwaitEnd(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("AwaitEnd() = %v, want the newer cast still playing", err)
		}
	})
}

func TestAPlayOnADroppedConnectionIsGone(t *testing.T) {
	near, far := net.Pipe()
	dev := &session{name: "Living Room"}
	dev.ch = newChannel(near, dev.watchMessage)
	t.Cleanup(func() { _ = dev.Close() })
	_ = far.Close()
	<-dev.ch.gone
	if _, gone := errors.AsType[*device.Gone](dev.Play(t.Context(), device.Playback{
		URL:  &url.URL{Scheme: "http", Host: "media.test"},
		Play: devicetest.Source(mediav1.Container_CONTAINER_MP4),
	})); !gone {
		t.Error("a Play on a connection the receiver dropped is not reported gone, so its lender never connects again")
	}
}

func TestChromecastClosesWhileTheReceiverKeepsTalking(t *testing.T) {
	stream := &url.URL{Scheme: "http", Host: "origin.test", Path: "/stream.mp4"}
	for range 50 {
		dev := receiverAnswering(t, func(id int, load mediaItem) []any {
			answers := []any{mediaStatus(id, load.ContentId, "BUFFERING", "")}
			for range 20 {
				answers = append(answers, mediaStatus(0, load.ContentId, "PLAYING", ""))
			}
			return answers
		})
		if err := dev.Play(t.Context(), device.Playback{
			URL:  stream,
			Play: devicetest.Source(mediav1.Container_CONTAINER_MP4),
		}); err != nil {
			t.Fatalf("Play = %v", err)
		}
		if err := dev.Close(); err != nil {
			t.Fatalf("Close = %v", err)
		}
	}
}

// badlyClosing is a connection whose close fails, as a TLS one whose receiver reset it does.
type badlyClosing struct{ net.Conn }

func (c badlyClosing) Close() error {
	_ = c.Conn.Close()
	return errors.New("write: broken pipe")
}

func TestAConnectionThatClosedBadlyIsNoFailedCleanup(t *testing.T) {
	near, far := net.Pipe()
	t.Cleanup(func() { _ = far.Close() })
	dev := &session{}
	dev.ch = newChannel(badlyClosing{near}, dev.watchMessage)
	if err := dev.Close(); err != nil {
		t.Errorf("Close = %v, want nothing to report of a device that plays nothing", err)
	}
}

// writingConn is a connection that says when the test's own write reaches it.
type writingConn struct {
	net.Conn
	watched atomic.Bool
	started chan struct{}
}

func (c *writingConn) Write(p []byte) (int, error) {
	if c.watched.CompareAndSwap(true, false) {
		close(c.started)
	}
	return c.Conn.Write(p)
}

func TestCancellingABlockedCastWriteEndsTheConnection(t *testing.T) {
	near, far := net.Pipe()
	receiver := tls.Server(far, &tls.Config{Certificates: []tls.Certificate{castTestCertificate(t)}})
	handshaken := make(chan error, 1)
	go func() { handshaken <- receiver.Handshake() }()
	writing := &writingConn{Conn: near, started: make(chan struct{})}
	sender := tls.Client(writing, &tls.Config{InsecureSkipVerify: true, MaxVersion: tls.VersionTLS12})
	if err := sender.Handshake(); err != nil {
		t.Fatal(err)
	}
	if err := <-handshaken; err != nil {
		t.Fatal(err)
	}
	writing.watched.Store(true)
	ch := newChannel(sender, func(messageHeader, []byte) {})
	t.Cleanup(func() { _ = ch.Close() })
	t.Cleanup(func() { _ = far.Close() })

	ctx, cancel := context.WithCancelCause(t.Context())
	cause := errors.New("load abandoned")
	result := make(chan error, 1)
	go func() {
		_, _, err := ch.request(ctx, receiverID, nsReceiver, &castmedia.PayloadHeader{Type: msgGetStatus})
		result <- err
	}()
	// Nothing reads the peer, so sending cannot complete before cancellation.
	<-writing.started
	cancel(cause)
	if err := <-result; !errors.Is(err, cause) {
		t.Fatalf("request = %v, want cancellation cause %v", err, cause)
	}
	select {
	case <-ch.gone:
	case <-time.After(3 * time.Second):
		t.Fatal("a TLS connection that takes no further write was kept as if it did")
	}
	if !errors.Is(ch.why(), cause) {
		t.Errorf("the connection ended by %v, want %v", ch.why(), cause)
	}
}

func TestCancellingAPartialCastFrameClosesTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		near, far := net.Pipe()
		ch := newChannel(near, func(messageHeader, []byte) {})
		t.Cleanup(func() { _ = ch.Close() })
		t.Cleanup(func() { _ = far.Close() })
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		result := make(chan error, 1)
		go func() {
			result <- ch.send(ctx, receiverID, nsConnection, &castmedia.PayloadHeader{Type: msgConnect})
		}()
		var prefix [4]byte
		if _, err := io.ReadFull(far, prefix[:]); err != nil {
			t.Fatal(err)
		}
		cancel()
		select {
		case err := <-result:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("partial send = %v, want cancelled", err)
			}
		case <-time.After(time.Second):
			t.Fatal("partial send ignored cancellation")
		}
		select {
		case <-ch.gone:
		case <-time.After(time.Second):
			t.Fatal("partial frame left an unusable connection open")
		}
	})
}

func TestAnInvalidCastFrameClosesTheSocket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		near, far := net.Pipe()
		ch := newChannel(near, func(messageHeader, []byte) {})
		t.Cleanup(func() { _ = ch.Close() })
		t.Cleanup(func() { _ = far.Close() })
		// Install the deadline before the invalid header can close the socket.
		if err := far.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if err := binary.Write(far, binary.BigEndian, uint32(maxFrame+1)); err != nil {
			t.Fatal(err)
		}
		if _, err := far.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
			t.Fatalf("read after invalid frame = %v, want the socket closed", err)
		}
	})
}

func TestCaptionsAreLoadedAsTextTracksWithTheDefaultActive(t *testing.T) {
	tracks, active := textTracks([]*mediav1.DeviceCommand_Caption{
		{
			Url:      "http://media.test/a.vtt",
			Format:   mediav1.CaptionFormat_CAPTION_FORMAT_VTT,
			Language: "en",
			Name:     "English",
			Default:  true,
		},
		{Url: "http://media.test/b.vtt", Format: mediav1.CaptionFormat_CAPTION_FORMAT_VTT, Language: "fr"},
	})
	if len(tracks) != 2 || tracks[1].TrackID != 2 || tracks[0].TrackContentType != "text/vtt" ||
		tracks[0].Type != "TEXT" {
		t.Errorf("tracks = %+v", tracks)
	}
	if len(active) != 1 || active[0] != 1 {
		t.Errorf("active = %v, want [1]", active)
	}
	body, err := json.Marshal(&loadCommand{Media: mediaItem{Tracks: tracks}, ActiveTrackIds: active}, wire)
	if err != nil || !strings.Contains(string(body), `"tracks":[{"trackId":1`) ||
		!strings.Contains(string(body), `"activeTrackIds":[1]`) {
		t.Errorf("LOAD = %s, %v", body, err)
	}
}

func TestDefaultReceiverSupportsProgressiveWebVTT(t *testing.T) {
	for _, f := range (&session{}).Capabilities().Formats {
		if f.GetHls() != nil && f.GetHls().GetSubtitles() == mediav1.HLSSupport_SUBTITLES_WEBVTT {
			return
		}
	}
	t.Fatal("default receiver lacks explicit HLS subtitle rendition envelope")
}

func TestRequestTimeoutRetainsDeadlineIdentity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, remote := net.Pipe()
		defer local.Close()
		defer remote.Close()
		// Drain outgoing frames but never answer. No heartbeat participates in this request.
		go func() { _, _ = io.Copy(io.Discard, remote) }()
		ch := &channel{
			conn:      local,
			writing:   make(chan struct{}, 1),
			waiting:   map[int]chan []byte{},
			gone:      make(chan struct{}),
			closeConn: local.Close,
		}
		_, _, err := ch.request(t.Context(), receiverID, nsReceiver, &castmedia.PayloadHeader{Type: msgGetStatus})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("request timeout lost deadline identity: %v", err)
		}
	})
}

// mediaCommand is a media command the receiver was sent, and who it was addressed to.
type mediaCommand struct {
	Type, Destination string
	// SessionID is the receiver session a receiver command names.
	SessionID      string
	MediaSessionID int
	ActiveTrackIDs []int
}

// receiverRecording answers a LOAD with what loaded says, and records and answers every media command after it.
// The receiver reads the envelopes itself, which say who a message is addressed to.
func receiverRecording(
	t *testing.T,
	loaded func(requestID int, load mediaItem) []any,
	answer func(requestID int, command mediaCommand) []any,
) (*session, func() []mediaCommand) {
	t.Helper()
	near, far := net.Pipe()
	return recordOn(t, near, far, loaded, answer)
}

func recordOn(
	t *testing.T,
	near, far net.Conn,
	loaded func(int, mediaItem) []any,
	answer func(int, mediaCommand) []any,
) (*session, func() []mediaCommand) {
	t.Helper()
	dev := &session{}
	dev.ch = newChannel(near, dev.watchMessage)
	receiver := &channel{
		conn:    far,
		writing: make(chan struct{}, 1),
		waiting: map[int]chan []byte{},
		gone:    make(chan struct{}),
	}
	var mu sync.Mutex
	var heard []mediaCommand
	go func() {
		for {
			msg, err := receiver.receive()
			if err != nil {
				return
			}
			var req struct {
				Type           string    `json:"type"`
				RequestID      int       `json:"requestId"`
				SessionID      string    `json:"sessionId"`
				MediaSessionID int       `json:"mediaSessionId"`
				ActiveTrackIDs []int     `json:"activeTrackIds"`
				Media          mediaItem `json:"media"`
			}
			if json.Unmarshal([]byte(msg.GetPayloadUtf8()), &req) != nil {
				continue
			}
			var answers []any
			switch req.Type {
			case "GET_STATUS":
				answers = []any{running(req.RequestID)}
			case "LOAD":
				answers = loaded(req.RequestID, req.Media)
			case "CONNECT":
			default:
				command := mediaCommand{
					Type:           req.Type,
					Destination:    msg.GetDestinationId(),
					SessionID:      req.SessionID,
					MediaSessionID: req.MediaSessionID,
					ActiveTrackIDs: req.ActiveTrackIDs,
				}
				mu.Lock()
				heard = append(heard, command)
				mu.Unlock()
				answers = answer(req.RequestID, command)
			}
			for _, a := range answers {
				if receiver.send(t.Context(), senderID, nsMedia, a) != nil {
					return
				}
			}
		}
	}()
	t.Cleanup(func() {
		_ = dev.Close()
		_ = far.Close()
	})
	return dev, func() []mediaCommand {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(heard)
	}
}

// obeys answers a media command as a receiver that carried it out.
func obeys(requestID int, command mediaCommand) []any {
	if command.Destination == receiverID {
		return []any{castmedia.ReceiverStatusResponse{Type: "RECEIVER_STATUS", RequestId: requestID}}
	}
	if command.Type == "PAUSE" {
		return []any{mediaStatus(requestID, "", "PAUSED", "")}
	}
	return []any{mediaStatus(requestID, "", "PLAYING", "")}
}

func playingNothingYet(requestID int, load mediaItem) []any {
	return []any{mediaStatus(requestID, load.ContentId, "BUFFERING", "")}
}

func TestAMediaCommandGoesToTheTransportThePlayLoadedOn(t *testing.T) {
	dev, heard := receiverRecording(t, playingNothingYet, obeys)
	if err := dev.Play(t.Context(), device.Playback{
		URL:  &url.URL{Scheme: "http", Host: "media.test", Path: "/stream.mp4"},
		Play: devicetest.Source(mediav1.Container_CONTAINER_MP4),
	}); err != nil {
		t.Fatal(err)
	}
	if err := dev.Pause(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := heard(); len(got) != 1 || got[0].Type != "PAUSE" || got[0].Destination != "transport-1" {
		t.Errorf("the receiver heard %+v, want one PAUSE addressed to the transport the Play loaded on", got)
	}
}

// playingWithACaptionTrack is a status of the media loaded, reporting the caption track its playlist lists.
func playingWithACaptionTrack(requestID int, content string) any {
	return jsontext.Value(fmt.Sprintf(
		`{"type":"MEDIA_STATUS","status":[{"mediaSessionId":1,"playerState":"PLAYING","activeTrackIds":[],"media":{"contentId":%q,"tracks":[{"trackId":1,"type":"TEXT","language":"und","name":"Transcription"}]}}],"requestId":%d}`,
		content, requestID,
	))
}

// reportsItsTrack reports the track more than once, as a receiver repeats its media in later statuses.
func reportsItsTrack(requestID int, load mediaItem) []any {
	return []any{
		mediaStatus(requestID, load.ContentId, "BUFFERING", ""),
		playingWithACaptionTrack(0, load.ContentId),
		playingWithACaptionTrack(0, load.ContentId),
	}
}

func TestAPlaylistsOwnCaptionsAreShownOnceTheReceiverReportsThem(t *testing.T) {
	for _, tt := range []struct {
		name     string
		captions *mediav1.DeviceCommand_Play_EmbeddedCaptions
		want     []mediaCommand
	}{
		{
			"a playlist that lists its own captions",
			&mediav1.DeviceCommand_Play_EmbeddedCaptions{},
			[]mediaCommand{
				{Type: "EDIT_TRACKS_INFO", Destination: "transport-1", MediaSessionID: 1, ActiveTrackIDs: []int{1}},
			},
		},
		{"a playlist that lists none", nil, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dev, heard := receiverRecording(t, reportsItsTrack, obeys)
				play := devicetest.Playlist(mediav1.DeviceCommand_Play_Playlist_CONTAINER_MP4)
				play.GetPlaylist().EmbeddedCaptions = tt.captions
				if err := dev.Play(t.Context(), device.Playback{
					URL:  &url.URL{Scheme: "http", Host: "media.test", Path: "/master.m3u8"},
					Play: play,
				}); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				if got := heard(); !slices.EqualFunc(got, tt.want, func(a, b mediaCommand) bool {
					return a.Type == b.Type && a.Destination == b.Destination && a.MediaSessionID == b.MediaSessionID &&
						slices.Equal(a.ActiveTrackIDs, b.ActiveTrackIDs)
				}) {
					t.Errorf("the receiver heard %+v, want %+v", got, tt.want)
				}
			})
		})
	}
}

func TestCaptionsTheReceiverRefusedToShowAreAskedForAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		asked := 0
		dev, heard := receiverRecording(t, reportsItsTrack, func(requestID int, command mediaCommand) []any {
			if command.Type != "EDIT_TRACKS_INFO" {
				return []any{playingWithACaptionTrack(requestID, "")}
			}
			if asked++; asked == 1 {
				return []any{castmedia.PayloadHeader{Type: "INVALID_PLAYER_STATE", RequestId: requestID}}
			}
			return obeys(requestID, command)
		})
		play := devicetest.Playlist(mediav1.DeviceCommand_Play_Playlist_CONTAINER_MP4)
		play.GetPlaylist().EmbeddedCaptions = &mediav1.DeviceCommand_Play_EmbeddedCaptions{}
		if err := dev.Play(t.Context(), device.Playback{
			URL:  &url.URL{Scheme: "http", Host: "media.test", Path: "/master.m3u8"},
			Play: play,
		}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		// Each resume is answered with another status that reports the track.
		for range 2 {
			if err := dev.Resume(t.Context()); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
		}
		var commands []string
		for _, command := range heard() {
			commands = append(commands, command.Type)
		}
		if want := []string{"EDIT_TRACKS_INFO", "PLAY", "EDIT_TRACKS_INFO", "PLAY"}; !slices.Equal(commands, want) {
			t.Errorf(
				"the receiver heard %v, want %v: asked again once after its refusal, and never after it obeyed",
				commands, want,
			)
		}
	})
}

type cancelAfterConnect struct {
	net.Conn
	cancel context.CancelFunc
	writes int
}

func (c *cancelAfterConnect) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.writes++
	if c.writes == 2 { // GET_STATUS and CONNECT went out, LOAD did not.
		c.cancel()
	}
	return n, err
}

func TestCancellingBeforeLoadLeavesTheRunningReceiverAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		near, far := net.Pipe()
		dev, heard := recordOn(t, &cancelAfterConnect{Conn: near, cancel: cancel}, far, playingNothingYet, obeys)
		err := dev.Play(ctx, device.Playback{
			URL:  &url.URL{Scheme: "http", Host: "media.test"},
			Play: devicetest.Source(mediav1.Container_CONTAINER_MP4),
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Play = %v, want cancellation before LOAD", err)
		}
		if err := dev.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
		if commands := heard(); len(commands) != 0 {
			t.Errorf("the receiver heard %v although no LOAD went out", commands)
		}
	})
}

func TestStoppingWhatAPlayLoadedReachesTheReceiver(t *testing.T) {
	closesTheReceiver := []mediaCommand{{Type: "STOP", Destination: receiverID, SessionID: "session-1"}}
	stopsTheMedia := []mediaCommand{{Type: "STOP", Destination: "transport-1", MediaSessionID: 1}}
	for _, tt := range []struct {
		name string
		// loaded is what the receiver says of the LOAD, which the Play is cancelled on when it is no answer.
		loaded func(id int, load mediaItem) []any
		want   []mediaCommand
	}{
		{"a load the receiver has said nothing of", func(int, mediaItem) []any { return nil }, closesTheReceiver},
		{"a load it plays and has not answered", func(_ int, load mediaItem) []any {
			return []any{mediaStatus(0, load.ContentId, "BUFFERING", "")}
		}, stopsTheMedia},
		{"a load it plays and closes without answering", func(_ int, load mediaItem) []any {
			return []any{mediaStatus(0, load.ContentId, "BUFFERING", ""), castmedia.PayloadHeader{Type: "CLOSE"}}
		}, nil},
		{"a load it has not answered, which interrupted older media of the same URL",
			func(_ int, load mediaItem) []any {
				return []any{mediaStatus(0, load.ContentId, "IDLE", "INTERRUPTED")}
			}, closesTheReceiver},
		{"a load it accepted without a media session", func(id int, load mediaItem) []any {
			status := mediaStatus(id, load.ContentId, "IDLE", "")
			status.Status[0].MediaSessionId = 0
			return []any{status}
		}, closesTheReceiver},
		{"media it plays", playingNothingYet, stopsTheMedia},
		{"a load it refused", func(id int, _ mediaItem) []any {
			return []any{castmedia.PayloadHeader{Type: "LOAD_FAILED", RequestId: id}}
		}, nil},
		{"media that ended", func(id int, load mediaItem) []any {
			return []any{
				mediaStatus(id, load.ContentId, "PLAYING", ""),
				mediaStatus(0, load.ContentId, "IDLE", "FINISHED"),
			}
		}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dev, heard := receiverRecording(t, tt.loaded, obeys)
				ctx, abandon := context.WithCancel(t.Context())
				played := make(chan struct{})
				go func() {
					_ = dev.Play(ctx, device.Playback{
						URL:  &url.URL{Scheme: "http", Host: "media.test", Path: "/stream.mp4"},
						Play: devicetest.Source(mediav1.Container_CONTAINER_MP4),
					})
					close(played)
				}()
				synctest.Wait()
				abandon()
				<-played
				if err := dev.Stop(t.Context()); err != nil {
					t.Fatal(err)
				}
				if got := heard(); !reflect.DeepEqual(got, tt.want) {
					t.Errorf("the receiver heard %+v, want %+v", got, tt.want)
				}
			})
		})
	}
}
