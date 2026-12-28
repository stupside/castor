package cast

import (
	"context"
	"errors"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/validate"
	"google.golang.org/protobuf/types/known/emptypb"

	castorv1 "github.com/stupside/castor/gen/castor/v1"
	"github.com/stupside/castor/gen/castor/v1/castorv1connect"
)

type lostWatch struct {
	castorv1connect.UnimplementedCastServiceHandler
	running        atomic.Bool
	malformedEnd   bool
	unknown        bool
	cleanupFailure string
	interrupt      context.CancelFunc
	// onWatch answers a running cast's nth watch, counted from 1, instead of losing it.
	onWatch func(ctx context.Context, n int, stream *connect.ServerStream[castorv1.WatchResponse]) error
	watches int
}

func (s *lostWatch) client(t *testing.T, opts ...connect.ClientOption) castorv1connect.CastServiceClient {
	_, handler := castorv1connect.NewCastServiceHandler(s)
	srv := httptest.NewTestServer(t, handler)
	return castorv1connect.NewCastServiceClient(srv.Client(), srv.URL, opts...)
}

func (s *lostWatch) Cast(context.Context, *castorv1.CastRequest) (*castorv1.CastResponse, error) {
	s.running.Store(true)
	return &castorv1.CastResponse{CastId: "started"}, nil
}

func (s *lostWatch) Watch(
	ctx context.Context,
	_ *castorv1.WatchRequest,
	stream *connect.ServerStream[castorv1.WatchResponse],
) error {
	if s.running.Load() {
		if s.interrupt != nil {
			s.interrupt()
		}
		if s.malformedEnd {
			return stream.Send(&castorv1.WatchResponse{Update: &castorv1.WatchResponse_Ended{Ended: &castorv1.Ended{}}})
		}
		if s.unknown {
			return connect.NewError(connect.CodeNotFound, errors.New("no such cast"))
		}
		if s.onWatch != nil {
			s.watches++
			return s.onWatch(ctx, s.watches, stream)
		}
		return connect.NewError(connect.CodeUnavailable, errors.New("watch lost"))
	}
	ended := &castorv1.Ended{Result: &castorv1.Ended_Stopped{Stopped: &emptypb.Empty{}}}
	if s.cleanupFailure != "" {
		ended.Result = &castorv1.Ended_Failed{Failed: &castorv1.Failure{Message: s.cleanupFailure}}
	}
	return stream.Send(&castorv1.WatchResponse{Update: &castorv1.WatchResponse_Ended{Ended: ended}})
}

func TestALostOrInterruptedWatchReportsTheDeviceFailureFoundWhileStopping(t *testing.T) {
	for _, interrupted := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			service := &lostWatch{cleanupFailure: "receiver refused STOP"}
			if interrupted {
				service.interrupt = cancel
			}
			began := time.Now()
			err := Run(ctx, service.client(t), nil, nil, nil, 0)
			if err == nil || !strings.Contains(err.Error(), service.cleanupFailure) {
				t.Fatalf("interrupted=%t: Run = %v, want the cleanup failure", interrupted, err)
			}
			if interrupted && !errors.Is(err, context.Canceled) ||
				!interrupted && connect.CodeOf(err) != connect.CodeUnavailable {
				t.Fatalf("interrupted=%t: Run lost the watch failure: %v", interrupted, err)
			}
			if waited := time.Since(began); interrupted && waited != 0 {
				t.Errorf("an interrupted cast was stopped after %s, want at once", waited)
			}
		})
	}
}

func TestAMalformedEndOrAnUnknownCastStopsTheCastAtOnce(t *testing.T) {
	for name, service := range map[string]*lostWatch{
		"malformed end": {malformedEnd: true},
		"unknown cast":  {unknown: true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				casts := service.client(t, connect.WithInterceptors(validate.NewInterceptor(validate.WithValidateResponses())))
				target := &castorv1.Target{Target: &castorv1.Target_DeviceId{DeviceId: "device"}}
				source := &castorv1.Source{
					Source: &castorv1.Source_Stream{Stream: &castorv1.Stream{Url: "https://cdn.example/video"}},
				}
				began := time.Now()
				if err := Run(t.Context(), casts, target, source, nil, 0); err == nil {
					t.Fatal("Run succeeded")
				}
				if service.running.Load() {
					t.Fatal("the cast was not stopped")
				}
				if waited := time.Since(began); waited != 0 {
					t.Errorf("the cast was stopped after %s, want at once", waited)
				}
			})
		})
	}
}

func (s *lostWatch) Stop(ctx context.Context, req *castorv1.StopRequest) (*castorv1.StopResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if req.GetCastId() != "started" {
		return nil, errors.New("wrong cast stopped")
	}
	s.running.Store(false)
	return &castorv1.StopResponse{}, nil
}

func TestAWatchLostFor30SecondsStopsTheCastBeforeReturningItsError(t *testing.T) {
	lost := connect.NewError(connect.CodeUnavailable, errors.New("watch lost"))
	for name, onWatch := range map[string]func(
		context.Context,
		int,
		*connect.ServerStream[castorv1.WatchResponse],
	) error{
		"every watch fails": func(context.Context, int, *connect.ServerStream[castorv1.WatchResponse]) error {
			return lost
		},
		"the next watch stays silent": func(
			ctx context.Context,
			n int,
			_ *connect.ServerStream[castorv1.WatchResponse],
		) error {
			if n == 1 {
				return lost
			}
			<-ctx.Done()
			return ctx.Err()
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				service := &lostWatch{onWatch: onWatch}
				began := time.Now()
				err := Run(t.Context(), service.client(t), nil, nil, nil, 0)
				if connect.CodeOf(err) != connect.CodeUnavailable {
					t.Errorf("Run = %v, want the watch failure", err)
				}
				if service.running.Load() {
					t.Error("the lost watch left a remote cast running after the command exited")
				}
				if waited := time.Since(began); waited != 30*time.Second {
					t.Errorf("the cast was stopped after %s, want 30s", waited)
				}
			})
		})
	}
}

func TestAWatchThatComesBackWithin30SecondsFollowsTheCastToItsEnd(t *testing.T) {
	var msgs []string
	prev := slog.Default()
	slog.SetDefault(slog.New(said{msgs: &msgs}))
	t.Cleanup(func() { slog.SetDefault(prev) })
	synctest.Test(t, func(t *testing.T) {
		service := &lostWatch{onWatch: func(
			_ context.Context,
			n int,
			stream *connect.ServerStream[castorv1.WatchResponse],
		) error {
			if n == 60 {
				return stream.Send(&castorv1.WatchResponse{
					Update: &castorv1.WatchResponse_Ended{
						Ended: &castorv1.Ended{Result: &castorv1.Ended_Completed{Completed: &emptypb.Empty{}}},
					},
				})
			}
			if n%20 == 0 {
				if err := stream.Send(&castorv1.WatchResponse{
					Update: &castorv1.WatchResponse_Status{
						Status: &castorv1.CastStatus{
							State: &castorv1.CastStatus_Connecting{Connecting: &emptypb.Empty{}},
						},
					},
				}); err != nil {
					return err
				}
			}
			return connect.NewError(connect.CodeUnavailable, errors.New("watch lost"))
		}}
		if err := Run(t.Context(), service.client(t), nil, nil, nil, 0); err != nil {
			t.Errorf("Run = %v, want the cast's completed end", err)
		}
		if !service.running.Load() {
			t.Error("a watch that came back stopped the cast")
		}
		lost := "cast watch broke, watching again"
		if want := []string{lost, "cast connecting the device", lost, lost}; !slices.Equal(msgs, want) {
			t.Errorf("said %q, want each break and the unchanged status once: %q", msgs, want)
		}
	})
}
