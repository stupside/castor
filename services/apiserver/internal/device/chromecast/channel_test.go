package chromecast

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"testing/synctest"

	castmedia "github.com/vishen/go-chromecast/cast"
)

func TestAReceiverThatAnswersNoPingIsDroppedAfterThreeMissedBeats(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		near, far := net.Pipe()
		sender := newChannel(near, func(messageHeader, []byte) {})
		// Reads every frame and answers none.
		silent := &channel{conn: far, gone: make(chan struct{})}
		go func() {
			for {
				if _, err := silent.receive(); err != nil {
					return
				}
			}
		}()

		synctest.Sleep((heartbeatMisses - 1) * heartbeatEvery)
		select {
		case <-sender.gone:
			t.Fatal("the connection was dropped before the receiver missed its beats")
		default:
		}
		synctest.Sleep(2 * heartbeatEvery)
		select {
		case <-sender.gone:
		default:
			t.Fatal("a receiver that answered no PING kept its connection")
		}
		_ = far.Close()
	})
}

func TestAReceiverThatAnswersEachPingKeepsItsConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		near, far := net.Pipe()
		sender := newChannel(near, func(messageHeader, []byte) {})
		peer := &channel{conn: far, writing: make(chan struct{}, 1)}
		go func() {
			for {
				if _, err := peer.receive(); err != nil {
					return
				}
				go func() {
					_ = peer.send(context.Background(), senderID, nsHeartbeat, &castmedia.PayloadHeader{Type: msgPong})
				}()
			}
		}()

		synctest.Sleep(10 * heartbeatMisses * heartbeatEvery)
		select {
		case <-sender.gone:
			t.Fatal("a receiver answering its pings was dropped")
		default:
		}
		_ = sender.Close()
		_ = far.Close()
	})
}

func TestAConnectionKnowsHowItEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		near, far := net.Pipe()
		dropped := newChannel(near, func(messageHeader, []byte) {})
		_ = far.Close()
		<-dropped.gone
		if !errors.Is(dropped.why(), io.EOF) {
			t.Errorf("a connection the receiver closed ended by %v, want the receiver's close", dropped.why())
		}

		near, far = net.Pipe()
		silenced := newChannel(near, func(messageHeader, []byte) {})
		silent := &channel{conn: far, gone: make(chan struct{})}
		go func() {
			for {
				if _, err := silent.receive(); err != nil {
					return
				}
			}
		}()
		<-silenced.gone
		if why := silenced.why(); why == nil || why.Error() != "the receiver said nothing for 20s" {
			t.Errorf("a receiver that answered no PING ended by %v, want its silence", why)
		}
		_ = far.Close()

		near, far = net.Pipe()
		mine := newChannel(near, func(messageHeader, []byte) {})
		_ = mine.Close()
		if !errors.Is(mine.why(), errClosedHere) {
			t.Errorf("a connection castor closed ended by %v, want its own close", mine.why())
		}
		_ = far.Close()
	})
}

func TestARequestTheReceiverClosedOnSaysHowItEnded(t *testing.T) {
	near, far := net.Pipe()
	ch := newChannel(near, func(messageHeader, []byte) {})
	t.Cleanup(func() { _ = ch.Close() })
	reader := &channel{conn: far}
	go func() {
		_, _ = reader.receive()
		_ = far.Close()
	}()
	_, _, err := ch.request(t.Context(), receiverID, nsReceiver, &castmedia.PayloadHeader{Type: "GET_STATUS"})
	if !errors.Is(err, io.EOF) {
		t.Errorf("request = %v, want the receiver's close as its cause", err)
	}
}

// halfWriting is a connection that takes half of any write and then fails.
type halfWriting struct {
	net.Conn
	err error
}

func (c halfWriting) Write(p []byte) (int, error) { return len(p) / 2, c.err }

func TestAFrameThatWentOutInPartEndsTheConnectionSayingSo(t *testing.T) {
	near, far := net.Pipe()
	t.Cleanup(func() { _ = far.Close() })
	broken := errors.New("broken pipe")
	ch := newChannel(halfWriting{Conn: near, err: broken}, func(messageHeader, []byte) {})
	if err := ch.send(
		t.Context(),
		receiverID,
		nsHeartbeat,
		&castmedia.PayloadHeader{Type: msgPing},
	); !errors.Is(err, broken) {
		t.Fatalf("send = %v, want the write's error", err)
	}
	<-ch.gone
	if !errors.Is(ch.why(), broken) {
		t.Errorf("the connection ended by %v, want the failed write", ch.why())
	}
}

func TestAReceiversErrorCodeIsLoggedAsItArrives(t *testing.T) {
	var logged bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	near, far := net.Pipe()
	observed := make(chan struct{})
	sender := newChannel(near, func(messageHeader, []byte) { observed <- struct{}{} })
	t.Cleanup(func() { _ = sender.Close(); _ = far.Close() })
	peer := &channel{conn: far, writing: make(chan struct{}, 1)}
	for _, message := range []any{
		map[string]any{"type": "ERROR", "detailedErrorCode": 104},
		castmedia.PayloadHeader{Type: msgMediaStatus},
	} {
		if err := peer.send(t.Context(), senderID, nsMedia, message); err != nil {
			t.Fatal(err)
		}
		<-observed
	}
	if got := logged.String(); strings.Count(got, "detailed_error_code=") != 1 ||
		!strings.Contains(got, "detailed_error_code=104") {
		t.Errorf("logged %q, want the receiver's detailed error code 104 once", got)
	}
}
