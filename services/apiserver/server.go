// Package apiserver is castor's API server, run as `castor api-server` or inside castor itself.
package apiserver

import (
	"context"
	"fmt"
	"net/http"

	"buf.build/go/protovalidate"

	"github.com/stupside/castor/gen/castor/v1/castorv1connect"
	"github.com/stupside/castor/internal/transport"
	"github.com/stupside/castor/services/apiserver/internal/cast"
	"github.com/stupside/castor/services/apiserver/internal/device"
	"github.com/stupside/castor/services/apiserver/internal/mediaclient"
)

// Backend is what the API server casts with, bound at the composition root.
type Backend struct {
	Devices  device.Registry
	Discover device.Discovery
	Media    *mediaclient.Client
	Scraping cast.Resolver
}

// Server is the API server: the public API, for UIs and integrations.
type Server struct {
	http.Handler
	devices *device.Directory
	casts   *cast.Service
}

// New serves the public contract with b, every cast asking what cfg says unless its request says otherwise.
func New(b Backend, cfg CastConfig) (*Server, error) {
	if cfg.Subtitles.TranscribeIfMissing && len(cfg.Subtitles.Languages) == 0 {
		return nil, fmt.Errorf("cast: subtitle transcription requires preferred languages")
	}
	defaults := cfg.settings()
	// Hold the defaults to the same contract as a request before the first cast.
	if err := protovalidate.Validate(defaults); err != nil {
		return nil, fmt.Errorf("cast: %w", err)
	}
	devices := device.NewDirectory(b.Devices, b.Discover)
	casts := cast.New(defaults, devices, b.Media, b.Scraping)

	valid := transport.Options()
	mux := http.NewServeMux()
	mux.Handle(castorv1connect.NewDeviceServiceHandler(devices, valid))
	mux.Handle(castorv1connect.NewCastServiceHandler(casts, valid))
	transport.Introspect(mux, castorv1connect.DeviceServiceName, castorv1connect.CastServiceName)
	return &Server{Handler: mux, devices: devices, casts: casts}, nil
}

// Shutdown ends every device watch, takes no new cast, ends those running, failed as the server shuts down, and waits until they let go of their devices, or ctx ends.
func (s *Server) Shutdown(ctx context.Context) {
	s.devices.Shutdown()
	s.casts.Drain(ctx)
}
