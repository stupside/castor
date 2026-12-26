package device

import (
	"context"
	"time"
)

// Seeker is a Device that moves within the stream it plays.
type Seeker interface {
	Seek(ctx context.Context, at time.Duration) error
}

// Seek has d move to at within the stream it plays, ErrUnsupported where it cannot.
func Seek(ctx context.Context, d Device, at time.Duration) error {
	if s, ok := d.(Seeker); ok {
		return s.Seek(ctx, at)
	}
	return ErrUnsupported
}

func (l *lease) Seek(ctx context.Context, at time.Duration) error {
	return l.command(ctx, func(ctx context.Context, d Device) error { return Seek(ctx, d, at) })
}

func (r *reconnecting) Seek(ctx context.Context, at time.Duration) error {
	dev, _ := r.current()
	return Seek(ctx, dev, at)
}
