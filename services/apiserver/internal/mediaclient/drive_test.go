// The drive and the watch against the media server's contract, with a fake device lent between them.
package mediaclient_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"buf.build/go/protovalidate"
	"connectrpc.com/connect"
	"connectrpc.com/validate"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/emptypb"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
	"github.com/stupside/castor/gen/castor/media/v1/mediav1connect"
	castorv1 "github.com/stupside/castor/gen/castor/v1"
	"github.com/stupside/castor/services/apiserver/internal/device"
	"github.com/stupside/castor/services/apiserver/internal/device/devicetest"
	"github.com/stupside/castor/services/apiserver/internal/mediaclient"
)

// media is the media server at its contract: its one cast plays commands on the lent device, each once the last is answered, then ends.
type media struct {
	mediav1connect.UnimplementedCastServiceHandler
	commands []*mediav1.DeviceCommand
	// lent is the capabilities the cast was lent its device with.
	lent chan *mediav1.Capabilities
	// answered is every answer, in order.
	answered chan *mediav1.AnswerRequest
	answers  chan *mediav1.AnswerRequest
	driven   chan struct{}
}

const castID = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"

func (*media) Start(context.Context, *mediav1.StartRequest) (*mediav1.StartResponse, error) {
	return &mediav1.StartResponse{}, nil
}

func (*media) Stop(context.Context, *castorv1.StopRequest) (*castorv1.StopResponse, error) {
	return &castorv1.StopResponse{}, nil
}

// Watch shows the cast casting, then how its device answered: ended, or failed by the device.
func (m *media) Watch(
	ctx context.Context,
	_ *castorv1.WatchRequest,
	out *connect.ServerStream[castorv1.WatchResponse],
) error {
	if err := out.Send(&castorv1.WatchResponse{
		Update: &castorv1.WatchResponse_Status{
			Status: &castorv1.CastStatus{
				State: &castorv1.CastStatus_Casting{Casting: &castorv1.CastingStatus{Attempt: 1}},
			},
		},
	}); err != nil {
		return err
	}
	select {
	case <-m.driven:
	case <-ctx.Done():
		return ctx.Err()
	}
	return out.Send(&castorv1.WatchResponse{
		Update: &castorv1.WatchResponse_Ended{
			Ended: &castorv1.Ended{Result: &castorv1.Ended_Completed{Completed: &emptypb.Empty{}}},
		},
	})
}

func (m *media) Drive(
	ctx context.Context,
	req *mediav1.DriveRequest,
	out *connect.ServerStream[mediav1.DriveResponse],
) error {
	defer close(m.driven)
	m.lent <- req.GetCapabilities()
	for _, cmd := range m.commands {
		if err := out.Send(&mediav1.DriveResponse{Command: cmd}); err != nil {
			return err
		}
		select {
		case a := <-m.answers:
			m.answered <- a
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (m *media) Answer(_ context.Context, req *mediav1.AnswerRequest) (*mediav1.AnswerResponse, error) {
	m.answers <- req
	return &mediav1.AnswerResponse{}, nil
}

func play(raw string, container mediav1.Container) *mediav1.DeviceCommand {
	p := devicetest.Source(container)
	p.Url = raw
	return &mediav1.DeviceCommand{
		Command: &mediav1.DeviceCommand_Call_{
			Call: &mediav1.DeviceCommand_Call{Id: "play", Operation: &mediav1.DeviceCommand_Call_Play{Play: p}},
		},
	}
}

func TestAPlayIsRefusedAStreamItsKindCannotHold(t *testing.T) {
	timed := mediav1.DeviceCommand_Play_Runtime_SEEK_TIME
	served := mediav1.DeviceCommand_Play_Progressive_CONTAINER_MPEGTS
	segments := mediav1.DeviceCommand_Play_Playlist_CONTAINER_MP4
	emptyRuntime := devicetest.Served(served, time.Hour, timed)
	emptyRuntime.GetProgressive().GetRuntime().Duration = nil
	for name, play := range map[string]*mediav1.DeviceCommand_Play{
		"no stream": {},
		"a served playlist": devicetest.Served(
			mediav1.DeviceCommand_Play_Progressive_Container(mediav1.Container_CONTAINER_HLS), 0, 0,
		),
		"unspecified progressive container": devicetest.Served(0, 0, 0),
		"unknown progressive container":     devicetest.Served(999, 0, 0),
		"unspecified segments":              devicetest.Playlist(0),
		"unknown segments":                  devicetest.Playlist(999),
		"Matroska segments":                 devicetest.Playlist(mediav1.DeviceCommand_Play_Playlist_Container(mediav1.Container_CONTAINER_MKV)),
		"a runtime unstated":                devicetest.Served(served, time.Hour, 0),
		"a runtime of nothing":              emptyRuntime,
	} {
		play.Url = "http://192.0.2.1/stream"
		if err := protovalidate.Validate(play); err == nil {
			t.Errorf("a play of %s was accepted", name)
		}
	}
	for _, play := range []*mediav1.DeviceCommand_Play{
		devicetest.Source(mediav1.Container_CONTAINER_HLS),
		devicetest.Served(served, time.Hour, timed),
		devicetest.Playlist(segments),
		devicetest.Live(devicetest.Source(mediav1.Container_CONTAINER_HLS)),
		devicetest.Live(devicetest.Served(served, 0, 0)),
		devicetest.Live(devicetest.Playlist(segments)),
	} {
		play.Url = "http://192.0.2.1/stream"
		if err := protovalidate.Validate(play); err != nil {
			t.Errorf("a play of %v was refused: %v", play, err)
		}
	}
}

func serve(t *testing.T, commands ...*mediav1.DeviceCommand) (*mediaclient.Client, *media) {
	t.Helper()
	m := &media{
		commands: commands,
		lent:     make(chan *mediav1.Capabilities, 1),
		answered: make(chan *mediav1.AnswerRequest, len(commands)),
		answers:  make(chan *mediav1.AnswerRequest, 1),
		driven:   make(chan struct{}),
	}
	// Every message is held to the rules the contract states, as the media server holds them.
	valid := connect.WithInterceptors(validate.NewInterceptor(validate.WithValidateResponses()))
	mux := http.NewServeMux()
	mux.Handle(mediav1connect.NewCastServiceHandler(m, valid))
	mux.Handle(mediav1connect.NewDeviceServiceHandler(m, valid))
	api := httptest.NewTestServer(t, mux)
	return mediaclient.New(api.Client(), api.URL), m
}

// lentDevice plays what it is handed, or refuses it with refusal, and says it stands at playhead when it has one.
type lentDevice struct {
	played   chan *url.URL
	play     chan *mediav1.DeviceCommand_Play
	info     chan *castorv1.MediaInfo
	refusal  error
	playhead *device.Playhead
}

func newLentDevice() *lentDevice {
	return &lentDevice{
		played: make(chan *url.URL, 1),
		play:   make(chan *mediav1.DeviceCommand_Play, 1),
		info:   make(chan *castorv1.MediaInfo, 1),
	}
}

func (s *lentDevice) Play(_ context.Context, playback device.Playback) error {
	if s.refusal != nil {
		return s.refusal
	}
	s.played <- playback.URL
	s.play <- playback.Play
	s.info <- playback.Info
	return nil
}

func (s *lentDevice) Position(context.Context) (device.Playhead, error) {
	if s.playhead == nil {
		return device.Playhead{}, device.ErrNoPosition
	}
	return *s.playhead, nil
}

func (*lentDevice) AwaitEnd(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func (*lentDevice) Capabilities() *mediav1.Capabilities {
	return &mediav1.Capabilities{
		SelfFetch: true,
		Formats: []*mediav1.FormatSupport{
			{
				Transport: &mediav1.FormatSupport_Progressive{
					Progressive: &mediav1.ProgressiveSupport{Container: mediav1.ProgressiveSupport_CONTAINER_MP4},
				},
				Tracks: &mediav1.FormatSupport_Av{
					Av: &mediav1.AVSupport{
						Video: &mediav1.VideoSupport{
							Codec: &mediav1.VideoSupport_H264{H264: &mediav1.H264Support{MaxLevel: 42}},
						},
						Audio: &mediav1.AudioSupport{Codec: mediav1.AudioCodec_AUDIO_CODEC_AAC},
					},
				},
			},
		},
	}
}

var asked = &mediav1.PlaybackSettings{
	Delivery:  castorv1.Delivery_DELIVERY_AUTO,
	MaxHeight: 1080,
	Subtitles: &castorv1.SubtitleSelection{Mode: &castorv1.SubtitleSelection_Disabled{Disabled: &emptypb.Empty{}}},
}

// watching is what a watch of a cast was shown, and how it ended.
type watching struct {
	shown []*castorv1.CastStatus
	ended *castorv1.Ended
}

// cast starts a cast of one stream, lends it device and watches it to its end, returning what the watch saw and what the drive returned.
func cast(t *testing.T, c *mediaclient.Client, lent device.Device) (watching, error) {
	return castWithInfo(t, c, lent, nil)
}

func castWithInfo(t *testing.T, c *mediaclient.Client, lent device.Device, info *castorv1.MediaInfo) (watching, error) {
	t.Helper()
	err := c.Start(
		t.Context(),
		castID,
		&mediav1.Source{Source: &mediav1.Source_Stream{Stream: &castorv1.Stream{Url: "https://cdn.example/direct"}}},
		asked,
		0,
	)
	if err != nil {
		t.Fatal(err)
	}
	driven := make(chan error, 1)
	go func() { driven <- c.Drive(t.Context(), castID, lent, info) }()
	var w watching
	w.ended, err = c.Watch(t.Context(), castID, func(s *castorv1.CastStatus) { w.shown = append(w.shown, s) })
	if err != nil {
		t.Fatal(err)
	}
	return w, <-driven
}

func TestDriveHandsCastMetadataToTheDevice(t *testing.T) {
	c, _ := serve(t, play("https://cdn.example/direct", mediav1.Container_CONTAINER_HLS))
	lent := newLentDevice()
	info := &castorv1.MediaInfo{Title: "The Matrix", ImageUrl: "https://image.tmdb.org/t/p/w500/matrix.jpg"}
	if _, err := castWithInfo(t, c, lent, info); err != nil {
		t.Fatal(err)
	}
	if got := taken(t, lent.info); !proto.Equal(got, info) {
		t.Errorf("device info = %+v, want %+v", got, info)
	}
}

// taken is what ch already holds, failing t when it holds nothing: once a cast has ended, nothing more comes.
func taken[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	default:
		var zero T
		t.Fatalf("nothing came on %T before the cast ended", ch)
		return zero
	}
}

func TestADriveLendsItsDeviceForTheCastToPlayOn(t *testing.T) {
	cmd := play("https://cdn.example/direct", mediav1.Container_CONTAINER_HLS)
	c, m := serve(t, cmd)
	lent := newLentDevice()

	w, driven := cast(t, c, lent)
	if driven != nil {
		t.Errorf("the drive ended with %v", driven)
	}
	if w.ended.GetCompleted() == nil || len(w.shown) != 1 || w.shown[0].GetCasting().GetAttempt() != 1 {
		t.Errorf("the watch was shown %v then %v, want the cast's status then its end", w.shown, w.ended)
	}
	if got := taken(t, lent.played); got.String() != "https://cdn.example/direct" {
		t.Errorf("the device played %s, want the stream", got)
	}
	if got := taken(t, lent.play); !proto.Equal(got, cmd.GetCall().GetPlay()) {
		t.Errorf("the device was handed %v, want the play as the cast stated it", got)
	}
	if got := taken(t, m.answered); got.GetDone() == nil || got.GetCommandId() != "play" || got.GetCastId() != castID {
		t.Errorf("the play was answered %v, want it done", got)
	}
	if got := taken(t, m.lent); !proto.Equal(got, lent.Capabilities()) {
		t.Errorf("the cast was lent a device with %v, want the device's own capabilities", got)
	}
}

func TestADeviceFailureWithoutAMessageFailsThePlayNotTheDrive(t *testing.T) {
	c, m := serve(t, play("https://cdn.example/direct", mediav1.Container_CONTAINER_HLS))
	lent := newLentDevice()
	lent.refusal = errors.New("")

	if _, driven := cast(t, c, lent); driven != nil {
		t.Errorf("the drive ended with %v, want it to have carried the failure", driven)
	}
	if got := taken(t, m.answered); got.GetError().GetMessage() == "" {
		t.Errorf("the play was answered %v, want the device's failure", got)
	}
}

func TestADeviceGoneIsAnsweredGoneSoTheCastsRecoveryReadsIt(t *testing.T) {
	c, m := serve(t, play("https://cdn.example/direct", mediav1.Container_CONTAINER_HLS))
	lent := newLentDevice()
	lent.refusal = &device.Gone{Device: "Bedroom", Observed: "stopped answering", Err: errors.New("connection refused")}

	if _, driven := cast(t, c, lent); driven != nil {
		t.Errorf("the drive ended with %v", driven)
	}
	want := &mediav1.DeviceError_Gone{Device: "Bedroom", Observed: "stopped answering", Cause: "connection refused"}
	if got := taken(t, m.answered).GetError().GetGone(); !proto.Equal(got, want) {
		t.Errorf("the play was answered gone as %v, want %v", got, want)
	}
}

func TestAPositionIsAnsweredWithWhetherTheViewerHoldsTheDevice(t *testing.T) {
	position := &mediav1.DeviceCommand{
		Command: &mediav1.DeviceCommand_Call_{
			Call: &mediav1.DeviceCommand_Call{
				Id:        "position",
				Operation: &mediav1.DeviceCommand_Call_Position{Position: &mediav1.DeviceCommand_Position{}},
			},
		},
	}
	c, m := serve(t, position)
	lent := newLentDevice()
	lent.playhead = &device.Playhead{At: 42 * time.Second, Paused: true}

	if _, driven := cast(t, c, lent); driven != nil {
		t.Errorf("the drive ended with %v", driven)
	}
	if got := taken(t, m.answered).GetPosition(); got.GetAt().AsDuration() != 42*time.Second || !got.GetPaused() {
		t.Errorf("the position was answered %v, want 42s held by the viewer", got)
	}
}

// steered is a lent device that records where it is moved.
type steered struct {
	*lentDevice
	moves chan string
}

func (s steered) Seek(_ context.Context, at time.Duration) error { s.moves <- at.String(); return nil }
func (s steered) Stop(context.Context) error                     { s.moves <- "stop"; return nil }

func TestASeekAndAStopReachTheDevice(t *testing.T) {
	for want, call := range map[string]*mediav1.DeviceCommand_Call{
		"1m30s": {
			Id: "seek",
			Operation: &mediav1.DeviceCommand_Call_Seek{
				Seek: &mediav1.DeviceCommand_Seek{Position: durationpb.New(90 * time.Second)},
			},
		},
		"stop": {Id: "stop", Operation: &mediav1.DeviceCommand_Call_Stop{Stop: &mediav1.DeviceCommand_Stop{}}},
	} {
		c, m := serve(t, &mediav1.DeviceCommand{Command: &mediav1.DeviceCommand_Call_{Call: call}})
		lent := steered{newLentDevice(), make(chan string, 1)}
		if _, driven := cast(t, c, lent); driven != nil {
			t.Errorf("the drive ended with %v", driven)
		}
		if got := taken(t, lent.moves); got != want {
			t.Errorf("the device was told %s, want %s", got, want)
		}
		if got := taken(t, m.answered); got.GetDone() == nil {
			t.Errorf("%s was answered %v, want it done", want, got)
		}
	}
}

// pauseless is a lent device that has no pause.
type pauseless struct{ *lentDevice }

func (pauseless) Pause(context.Context) error {
	return fmt.Errorf("pausing playback: %w", device.ErrUnsupported)
}

func TestAPauseTheDeviceDoesNotHaveIsAnsweredAsUnsupported(t *testing.T) {
	c, m := serve(t, &mediav1.DeviceCommand{
		Command: &mediav1.DeviceCommand_Call_{
			Call: &mediav1.DeviceCommand_Call{
				Id:        "pause",
				Operation: &mediav1.DeviceCommand_Call_Pause{Pause: &mediav1.DeviceCommand_Pause{}},
			},
		},
	})
	if _, driven := cast(t, c, pauseless{newLentDevice()}); driven != nil {
		t.Errorf("the drive ended with %v", driven)
	}
	if got := taken(t, m.answered).GetError(); got.GetUnsupported().GetCause() == "" {
		t.Errorf("the pause was answered %v, want it unsupported, and why", got)
	}
}

func (*lentDevice) Stop(context.Context) error   { return nil }
func (*lentDevice) Close() error                 { return nil }
func (*lentDevice) Pause(context.Context) error  { return nil }
func (*lentDevice) Resume(context.Context) error { return nil }
