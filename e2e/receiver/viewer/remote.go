package viewer

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.yaml.in/yaml/v3"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/stupside/castor/e2e/receiver"
	"github.com/stupside/castor/e2e/strategy"
	castorv1 "github.com/stupside/castor/gen/castor/v1"
	"github.com/stupside/castor/gen/castor/v1/castorv1connect"
	"github.com/stupside/castor/internal/transport"
)

// Remote builds a viewer on another client of castor's API: `remote: {after: 8s, seek: 30s}` or `{after: 8s, pause: 5s}`.
type Remote struct{}

func (Remote) Name() string { return "remote" }

func (Remote) Build(settings yaml.Node) (receiver.Viewer, error) {
	var in struct {
		After time.Duration `yaml:"after"`
		Seek  time.Duration `yaml:"seek"`
		Pause time.Duration `yaml:"pause"`
	}
	if err := strategy.Decode(settings, &in); err != nil {
		return nil, err
	}
	if in.After <= 0 || in.Seek < 0 || in.Pause < 0 || (in.Seek > 0) == (in.Pause > 0) {
		return nil, errors.New("remote: want after with a positive seek or pause, such as {after: 8s, seek: 30s}")
	}
	return remote{after: in.After, seek: in.Seek, pause: in.Pause}, nil
}

type remote struct {
	receiver.ToTheEnd
	after, seek, pause time.Duration
}

var _ receiver.Remote = remote{}

func (remote) Name() string { return "remote" }

func (r remote) Pauses() time.Duration { return r.pause }

func (r remote) Drive(ctx context.Context, s *receiver.Session, api transport.Endpoint) error {
	if !s.Reach(ctx, r.after) {
		return nil
	}
	casts := castorv1connect.NewCastServiceClient(api.Client(), api.URL, transport.Options())
	listed, err := casts.ListCasts(ctx, &castorv1.ListCastsRequest{})
	if err != nil {
		return fmt.Errorf("listing the casts: %w", err)
	}
	if len(listed.GetCasts()) != 1 {
		return fmt.Errorf("castor lists %d casts, want the one playing", len(listed.GetCasts()))
	}
	id := listed.GetCasts()[0].GetId()
	if r.seek > 0 {
		if _, err := casts.Seek(ctx, &castorv1.SeekRequest{CastId: id, Position: durationpb.New(r.seek)}); err != nil {
			return fmt.Errorf("seeking: %w", err)
		}
		return nil
	}
	if _, err := casts.Pause(ctx, &castorv1.PauseRequest{CastId: id}); err != nil {
		return fmt.Errorf("pausing: %w", err)
	}
	select {
	case <-ctx.Done():
		return nil
	case <-time.After(r.pause):
	}
	if _, err := casts.Resume(ctx, &castorv1.ResumeRequest{CastId: id}); err != nil {
		return fmt.Errorf("resuming: %w", err)
	}
	return nil
}
