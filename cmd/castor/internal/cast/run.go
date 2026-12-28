// Package cast casts a source through castor's public API and follows the cast to its end, or prints what it would play.
package cast

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"time"

	"buf.build/go/protovalidate"
	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	castorv1 "github.com/stupside/castor/gen/castor/v1"
	"github.com/stupside/castor/gen/castor/v1/castorv1connect"
	"github.com/stupside/castor/internal/castid"
)

// stopGrace is how long a stopped cast is given to release its device before the command returns.
const stopGrace = 10 * time.Second

const (
	// watchLostAfter is how long a broken watch may bring no status before the cast is stopped.
	watchLostAfter = 30 * time.Second
	watchRetryWait = time.Second
)

var errStopped = errors.New("cast stopped")

// Run casts source to to and follows the cast to its end, cancelling ctx stops it.
func Run(
	ctx context.Context,
	casts castorv1connect.CastServiceClient,
	to *castorv1.Target,
	source *castorv1.Source,
	info *castorv1.MediaInfo,
	start time.Duration,
) error {
	req := &castorv1.CastRequest{Target: to, Source: source, MediaInfo: info}
	if start > 0 {
		req.Start = durationpb.New(start)
	}
	started, err := casts.Cast(ctx, req)
	if err != nil {
		return err
	}
	id := started.GetCastId()
	ctx = castid.With(ctx, id)
	ended, err := follow(ctx, casts, id)
	if err == nil {
		if ended.GetStopped() != nil && ctx.Err() != nil {
			return context.Cause(ctx)
		}
		return outcome(ended)
	}
	if cause := context.Cause(ctx); cause != nil {
		err = cause
	}
	// An interrupted command or lost watch stops the cast and waits for the device to be released.
	stopping, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopGrace)
	defer cancel()
	_, stopErr := casts.Stop(stopping, &castorv1.StopRequest{CastId: id})
	if stopErr != nil {
		slog.WarnContext(ctx, "stopping the cast", "error", stopErr)
	}
	final, watchErr := watch(stopping, casts, id, func(*castorv1.CastStatus) {})
	if watchErr != nil {
		return errors.Join(err, stopErr, watchErr)
	}
	if final.GetFailed() != nil {
		return errors.Join(err, outcome(final))
	}
	return err
}

// follow watches cast id to its end, logging what changes and watching again when the watch breaks.
func follow(ctx context.Context, casts castorv1connect.CastServiceClient, id string) (*castorv1.Ended, error) {
	watching, cancel := context.WithCancel(ctx)
	defer cancel()
	var last *castorv1.CastStatus
	var watchErr error // why the watch broke, nil again once a status arrives
	var giveUp *time.Timer
	for {
		ended, err := watch(watching, casts, id, func(now *castorv1.CastStatus) {
			if watchErr != nil && giveUp.Stop() {
				watchErr = nil
			}
			changed(ctx, last, now)
			last = now
		})
		if err == nil {
			return ended, nil
		}
		if watching.Err() != nil {
			return nil, cmp.Or(watchErr, err)
		}
		if _, malformed := errors.AsType[*protovalidate.ValidationError](err); malformed ||
			connect.CodeOf(err) == connect.CodeNotFound {
			return nil, err
		}
		if watchErr == nil {
			slog.WarnContext(ctx, "cast watch broke, watching again", "error", err)
			giveUp = time.AfterFunc(watchLostAfter, cancel)
		}
		watchErr = err
		select {
		case <-watching.Done():
		case <-time.After(watchRetryWait):
		}
	}
}

func watch(
	ctx context.Context,
	casts castorv1connect.CastServiceClient,
	id string,
	report func(*castorv1.CastStatus),
) (*castorv1.Ended, error) {
	stream, err := casts.Watch(ctx, &castorv1.WatchRequest{CastId: id})
	if err != nil {
		return nil, err
	}
	defer func() { _ = stream.Close() }()
	for stream.Receive() {
		switch u := stream.Msg().GetUpdate().(type) {
		case *castorv1.WatchResponse_Status:
			report(u.Status)
		case *castorv1.WatchResponse_Ended:
			return u.Ended, nil
		}
	}
	if err := stream.Err(); err != nil {
		return nil, err
	}
	return nil, errors.New("the watch ended without saying how the cast did")
}

// outcome is a cast's end as the command returns it.
func outcome(ended *castorv1.Ended) error {
	switch result := ended.GetResult().(type) {
	case *castorv1.Ended_Completed:
		return nil
	case *castorv1.Ended_Stopped:
		return errStopped
	case *castorv1.Ended_Failed:
		return errors.New(result.Failed.GetMessage())
	default:
		return errors.New("the cast ended without saying how it did")
	}
}
