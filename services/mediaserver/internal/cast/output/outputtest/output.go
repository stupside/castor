// Package outputtest supplies delivery adapters and a local publisher for cast tests.
package outputtest

import (
	"context"
	"net"
	"net/http"

	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	hlsoutput "github.com/stupside/castor/services/mediaserver/internal/cast/output/hls"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output/progressive"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/testhttp"
)

// Loopback serves deliveries where these tests' devices reach them.
type Loopback struct{}

func (Loopback) Publish(ctx context.Context, h http.Handler) (output.Publication, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	return testhttp.Publish(ctx, smallSends{ln}, h), nil
}

// SocketBuffer keeps kernel buffering small, so handed bytes match what the device read on any OS.
const SocketBuffer = 64 << 10

type smallSends struct{ net.Listener }

func (l smallSends) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetWriteBuffer(SocketBuffer)
	}
	return c, err
}

func Factory() output.Factory { return output.Factory{progressive.Adapter{}, hlsoutput.Adapter{}} }

func ChromecastLike(accepts ...string) media.Capabilities {
	caps := media.Capabilities{SelfFetch: true}
	for _, contentType := range accepts {
		transport := media.TransportMP4
		switch contentType {
		case media.HLS:
			transport = media.TransportHLS
		case media.MPEGTS:
			transport = media.TransportMPEGTS
		case media.MKV:
			transport = media.TransportMKV
		case media.WebM:
			transport = media.TransportWebM
		}
		caps.Formats = append(caps.Formats, media.FormatSupport{
			Transport: transport,
			Video:     media.VideoSupport{Codec: media.CodecH264},
			Audio:     media.AudioSupport{Codec: media.CodecAAC, MaxChannels: 2},
		})
	}
	return caps
}
