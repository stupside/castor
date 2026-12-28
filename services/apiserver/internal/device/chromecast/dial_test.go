package chromecast

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"math/big"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDialFallsBackOnlyAfterARejectedHandshake(t *testing.T) {
	cert := castTestCertificate(t)
	t.Setenv("GODEBUG", "tlsmlkem=1")
	for _, tt := range []struct {
		name       string
		rejected   int
		wantHellos int
	}{
		{name: "default works", wantHellos: 1},
		{name: "hybrid rejected", rejected: 1, wantHellos: 2},
		{name: "TLS 1.3 rejected", rejected: 2, wantHellos: 3},
		{name: "every handshake rejected", rejected: 3, wantHellos: 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			type offer struct {
				versions []uint16
				curves   []tls.CurveID
			}
			hellos := make(chan offer, 3)
			go func() {
				for range tt.wantHellos {
					conn, err := listener.Accept()
					if err != nil {
						return
					}
					server := tls.Server(conn, &tls.Config{
						Certificates: []tls.Certificate{cert},
						GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
							hellos <- offer{slices.Clone(hello.SupportedVersions), slices.Clone(hello.SupportedCurves)}
							if tt.rejected == 1 && slices.Contains(hello.SupportedCurves, tls.X25519MLKEM768) {
								tcp := conn.(*net.TCPConn)
								_ = tcp.SetLinger(0)
								_ = tcp.Close()
								return nil, errors.New("receiver reset the connection")
							}
							if tt.rejected == 3 ||
								tt.rejected >= 2 && slices.Contains(hello.SupportedVersions, uint16(tls.VersionTLS13)) {
								return nil, errors.New("receiver rejected ClientHello")
							}
							return nil, nil
						},
					})
					_ = server.HandshakeContext(t.Context())
					_ = conn.Close()
				}
			}()
			ch, err := dial(t.Context(), listener.Addr().String(), nil)
			if tt.rejected == 3 {
				if _, ok := errors.AsType[*handshakeError](err); !ok || strings.Contains(err.Error(), "\n") {
					t.Fatalf("dial error = %v, want the wrapped handshake errors on one line", err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				defer ch.Close()
			}
			if got := len(hellos); got != tt.wantHellos {
				t.Fatalf("received %d ClientHellos, want %d", got, tt.wantHellos)
			}
			for i := range tt.wantHellos {
				hello := <-hellos
				if hybrid := slices.Contains(hello.curves, tls.X25519MLKEM768); hybrid != (i == 0) {
					t.Errorf("hello %d has hybrid group = %v", i, hybrid)
				}
				if tls13 := slices.Contains(hello.versions, uint16(tls.VersionTLS13)); tls13 != (i < 2) {
					t.Errorf("hello %d offers TLS 1.3 = %v", i, tls13)
				}
			}
		})
	}
}

func TestDialKeepsTCPFailuresSeparateFromRejectedHandshakes(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = dial(t.Context(), address, nil)
	if _, handshake := errors.AsType[*handshakeError](err); err == nil || handshake ||
		strings.Contains(err.Error(), "profile classic") {
		t.Fatalf("dial error = %v, want only a TCP failure", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = dial(ctx, address, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("dial error = %v, want context cancellation", err)
	}
}

func castTestCertificate(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func TestDialCancellationDuringHandshakeStopsFallback(t *testing.T) {
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	cause := errors.New("cast stopped")
	done := make(chan error, 1)
	go func() {
		ch, err := dial(ctx, listener.Addr().String(), nil)
		if ch != nil {
			_ = ch.Close()
		}
		done <- err
	}()
	deadline := time.Now().Add(3 * time.Second)
	if err := listener.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	cancel(cause)
	select {
	case err := <-done:
		if !errors.Is(err, cause) || strings.Contains(err.Error(), "profile classic") {
			t.Fatalf("dial returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("dial blocked after cancellation")
	}
}
