package chromecast

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
)

type handshakeError struct{ err error }

func (e *handshakeError) Error() string { return "tls handshake: " + e.err.Error() }

func (e *handshakeError) Unwrap() error { return e.err }

// dial opens a Cast channel. Older receivers can reset the socket on a modern ClientHello.
func dial(ctx context.Context, address string, observe func(messageHeader, []byte)) (*channel, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("tcp connect: %w", err)
	}

	classic := []tls.CurveID{tls.X25519, tls.CurveP256, tls.CurveP384}
	profiles := []struct {
		name       string
		curves     []tls.CurveID
		maxVersion uint16
	}{
		{name: "default"},
		{name: "classic", curves: classic},
		{name: "classic-tls12", curves: classic, maxVersion: tls.VersionTLS12},
	}

	var failures error
	for attempt, profile := range profiles {
		if ctx.Err() != nil {
			return nil, dialFailure(failures, context.Cause(ctx))
		}

		// Cast devices present certificates no public root signs.
		config := &tls.Config{
			InsecureSkipVerify: true,
			ServerName:         host,
			CurvePreferences:   profile.curves,
			MaxVersion:         profile.maxVersion,
		}
		conn, err := dialTLS(ctx, address, config)
		if err == nil {
			if attempt > 0 {
				slog.WarnContext(ctx, "chromecast tls fallback succeeded", "address", address,
					"profile", profile.name, "previous_failures", failures)
			}
			return newChannel(conn, observe), nil
		}

		failures = dialFailure(failures, fmt.Errorf("profile %s: %w", profile.name, err))
		if cause := context.Cause(ctx); cause != nil {
			return nil, dialFailure(failures, cause)
		}
		if _, rejected := errors.AsType[*handshakeError](err); !rejected {
			break
		}
	}
	return nil, failures
}

func dialFailure(previous, err error) error {
	if previous == nil {
		return err
	}
	return fmt.Errorf("%w; %w", previous, err)
}

func dialTLS(ctx context.Context, address string, config *tls.Config) (*tls.Conn, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("tcp connect: %w", err)
	}

	client := tls.Client(conn, config)
	if err := client.HandshakeContext(ctx); err != nil {
		_ = conn.Close()
		return nil, &handshakeError{err}
	}
	return client, nil
}
