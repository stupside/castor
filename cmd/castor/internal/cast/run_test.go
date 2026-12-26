package cast

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"connectrpc.com/validate"
	"google.golang.org/protobuf/types/known/emptypb"

	castorv1 "github.com/stupside/castor/gen/castor/v1"
	"github.com/stupside/castor/gen/castor/v1/castorv1connect"
)

type lostWatch struct {
	castorv1connect.UnimplementedCastServiceHandler
	running        bool
	malformedEnd   bool
	cleanupFailure string
	interrupt      context.CancelFunc
}

func (s *lostWatch) Cast(context.Context, *castorv1.CastRequest) (*castorv1.CastResponse, error) {
	s.running = true
	return &castorv1.CastResponse{CastId: "started"}, nil
}

func (s *lostWatch) Watch(_ context.Context, _ *castorv1.WatchRequest, stream *connect.ServerStream[castorv1.WatchResponse]) error {
	if s.running {
		if s.interrupt != nil {
			s.interrupt()
		}
		if s.malformedEnd {
			return stream.Send(&castorv1.WatchResponse{Update: &castorv1.WatchResponse_Ended{Ended: &castorv1.Ended{}}})
		}
		return connect.NewError(connect.CodeUnavailable, errors.New("watch lost"))
	}
	ended := &castorv1.Ended{Result: &castorv1.Ended_Stopped{Stopped: &emptypb.Empty{}}}
	if s.cleanupFailure != "" {
		ended.Result = &castorv1.Ended_Failed{Failed: &castorv1.Failure{Message: s.cleanupFailure}}
	}
	return stream.Send(&castorv1.WatchResponse{Update: &castorv1.WatchResponse_Ended{Ended: ended}})
}

func TestAnInterruptedWatchReportsTheDeviceFailureFoundWhileStopping(t *testing.T) {
	for _, interrupted := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		service := &lostWatch{cleanupFailure: "receiver refused STOP"}
		if interrupted {
			service.interrupt = cancel
		}
		_, handler := castorv1connect.NewCastServiceHandler(service)
		srv := httptest.NewTestServer(t, handler)
		casts := castorv1connect.NewCastServiceClient(srv.Client(), srv.URL)
		err := Run(ctx, casts, nil, nil, nil, 0)
		cancel()
		if err == nil || !strings.Contains(err.Error(), service.cleanupFailure) {
			t.Fatalf("interrupted=%t: Run = %v, want the cleanup failure", interrupted, err)
		}
		if interrupted && !errors.Is(err, context.Canceled) || !interrupted && connect.CodeOf(err) != connect.CodeUnavailable {
			t.Fatalf("interrupted=%t: Run lost the watch failure: %v", interrupted, err)
		}
	}
}

func TestMalformedTerminalWatchResponseStillStopsTheCast(t *testing.T) {
	service := &lostWatch{malformedEnd: true}
	_, handler := castorv1connect.NewCastServiceHandler(service)
	srv := httptest.NewTestServer(t, handler)
	client := srv.Client()
	checked := connect.WithInterceptors(validate.NewInterceptor(validate.WithValidateResponses()))
	casts := castorv1connect.NewCastServiceClient(client, srv.URL, checked)
	target := &castorv1.Target{Target: &castorv1.Target_DeviceId{DeviceId: "device"}}
	source := &castorv1.Source{Source: &castorv1.Source_Stream{Stream: &castorv1.Stream{Url: "https://cdn.example/video"}}}
	err := Run(t.Context(), casts, target, source, nil, 0)
	if err == nil {
		t.Fatal("a malformed terminal watch response succeeded")
	}
	if service.running {
		t.Fatal("a malformed terminal watch response bypassed cast cleanup")
	}
}

func (s *lostWatch) Stop(ctx context.Context, req *castorv1.StopRequest) (*castorv1.StopResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if req.GetCastId() != "started" {
		return nil, errors.New("wrong cast stopped")
	}
	s.running = false
	return &castorv1.StopResponse{}, nil
}

func TestWatchFailureStopsTheCastBeforeReturningItsError(t *testing.T) {
	service := &lostWatch{}
	_, handler := castorv1connect.NewCastServiceHandler(service)
	srv := httptest.NewTestServer(t, handler)
	client := srv.Client()
	casts := castorv1connect.NewCastServiceClient(client, srv.URL)
	err := Run(t.Context(), casts, nil, nil, nil, 0)
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("Run = %v, want the original watch failure", err)
	}
	if service.running {
		t.Fatal("the failed watch left a remote cast running after the command exited")
	}
}
