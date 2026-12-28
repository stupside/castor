package chromecast

import (
	"encoding/binary"
	"encoding/json/v2"
	"io"
	"net"
	"sync"

	pb "github.com/vishen/go-chromecast/cast/proto"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/protoadapt"

	"github.com/stupside/castor/e2e/receiver"
)

// castSession is one sender's connection.
type castSession struct {
	session  *receiver.Session
	conn     net.Conn
	cors     CORS
	wmu      sync.Mutex
	launched bool
	// content is what the last LOAD played, which PAUSE and PLAY report on.
	content string
}

// request is the part of any sender payload the receiver dispatches on.
type request struct {
	Type      string `json:"type"`
	RequestID int    `json:"requestId"`
	Media     struct {
		ContentID   string `json:"contentId"`
		ContentType string `json:"contentType"`
		Tracks      []struct {
			ContentID string `json:"trackContentId"`
		} `json:"tracks"`
	} `json:"media"`
	MediaSessionID int `json:"mediaSessionId"`
}

// reply dispatches by namespace because receiver and media commands share names.
func (c *castSession) reply(msg *pb.CastMessage, req request) map[string]any {
	switch msg.GetNamespace() {
	case "urn:x-cast:com.google.cast.tp.heartbeat":
		if req.Type == "PING" {
			return map[string]any{"type": "PONG"}
		}
	case nsReceiver:
		switch req.Type {
		case "LAUNCH":
			c.launched = true
		case "STOP":
			c.session.Stop()
			c.launched = false
		case "GET_STATUS":
		default:
			c.session.Problem("unexpected receiver message %q", req.Type)
			return nil
		}
		return c.receiverStatus()
	case nsMedia:
		switch req.Type {
		case "STOP":
			c.session.Stop()
			return c.mediaStatus(c.content, "IDLE", "CANCELLED")
		case "GET_STATUS":
			if c.content == "" {
				return map[string]any{"type": "MEDIA_STATUS", "status": []any{}}
			}
			return c.status()
		case "LOAD":
			return c.load(msg.GetSourceId(), req)
		case "PAUSE", "PLAY":
			return c.transport(req, req.Type == "PAUSE")
		default:
			c.session.Problem("unexpected media message %q", req.Type)
		}
	}
	return nil
}

func (c *castSession) load(sender string, req request) map[string]any {
	content := req.Media.ContentID
	if c.cors.refuses(c.session.Context(), content, req.Media.ContentType) ||
		!c.session.Hand(content, req.Media.ContentType) {
		c.send(mediaTransportID, sender, nsMedia, c.mediaStatus(content, "IDLE", "ERROR"))
		return map[string]any{"type": "LOAD_FAILED"}
	}

	c.content = content
	for _, track := range req.Media.Tracks {
		c.fetchCaption(track.ContentID)
	}
	c.session.Go(func() { c.report(sender, content) })
	return c.mediaStatus(content, "BUFFERING", "")
}

// transport pauses or resumes the media session, answering with the state it is now in.
func (c *castSession) transport(req request, hold bool) map[string]any {
	if req.MediaSessionID != mediaSessionID {
		c.session.Problem("%s on media session %d, want %d", req.Type, req.MediaSessionID, mediaSessionID)
	}
	if c.session.State() != receiver.Playing {
		c.session.Problem("%s while not playing", req.Type)
		return c.mediaStatus(c.content, "IDLE", idleReasons[c.session.State()])
	}
	c.session.Hold(hold)
	return c.status()
}

func (c *castSession) status() map[string]any {
	switch state := c.session.State(); {
	case state.Over():
		return c.mediaStatus(c.content, "IDLE", idleReasons[state])
	case c.session.Held():
		return c.mediaStatus(c.content, "PAUSED", "")
	}
	return c.mediaStatus(c.content, "PLAYING", "")
}

func (c *castSession) serve() {
	for {
		var length uint32
		if err := binary.Read(c.conn, binary.BigEndian, &length); err != nil {
			return
		}
		frame := make([]byte, length)
		if _, err := io.ReadFull(c.conn, frame); err != nil {
			return
		}
		var msg pb.CastMessage
		if err := proto.Unmarshal(frame, protoadapt.MessageV2Of(&msg)); err != nil {
			c.session.Problem("undecodable cast frame: %v", err)
			return
		}
		var req request
		if err := json.Unmarshal([]byte(msg.GetPayloadUtf8()), &req); err != nil {
			c.session.Problem("undecodable cast payload on %s: %v", msg.GetNamespace(), err)
			continue
		}
		// Connection-namespace CONNECT/CLOSE need no answer.
		reply := c.reply(&msg, req)
		if reply == nil {
			continue
		}
		reply["requestId"] = req.RequestID
		c.send(msg.GetDestinationId(), msg.GetSourceId(), msg.GetNamespace(), reply)
	}
}

// report pushes PLAYING, then IDLE with the reason playback ended, the way a receiver tells a sender it is over.
func (c *castSession) report(sender, content string) {
	c.send(mediaTransportID, sender, nsMedia, c.mediaStatus(content, "PLAYING", ""))
	select {
	case <-c.session.Done():
	case <-c.session.Context().Done():
		return
	}
	c.send(mediaTransportID, sender, nsMedia, c.mediaStatus(content, "IDLE", idleReasons[c.session.State()]))
}

func (c *castSession) receiverStatus() map[string]any {
	apps := []any{}
	if c.launched {
		apps = append(apps, map[string]any{
			"appId": defaultMediaApp, "displayName": "Default Media Receiver", "isIdleScreen": false,
			"sessionId": "session-1", "statusText": "", "transportId": mediaTransportID,
		})
	}
	return map[string]any{"type": "RECEIVER_STATUS", "status": map[string]any{
		"applications": apps, "volume": map[string]any{"level": 1, "muted": false},
	}}
}

// mediaStatus carries currentTime, the media played so far, where the session can tell.
func (c *castSession) mediaStatus(content, state, idleReason string) map[string]any {
	status := map[string]any{
		"mediaSessionId": mediaSessionID, "playerState": state, "idleReason": idleReason,
		"media": map[string]any{"contentId": content},
	}
	if c.session.Timed() {
		status["currentTime"] = c.session.Played().Seconds()
	}
	return map[string]any{"type": "MEDIA_STATUS", "status": []any{status}}
}

// send frames one message; a sender may disconnect during teardown.
func (c *castSession) send(source, destination, namespace string, payload map[string]any) {
	body, err := json.Marshal(payload)
	if err != nil {
		c.session.Problem("encoding a cast payload: %v", err)
		return
	}
	text := string(body)
	frame, err := proto.Marshal(protoadapt.MessageV2Of(&pb.CastMessage{
		ProtocolVersion: pb.CastMessage_CASTV2_1_0.Enum(),
		SourceId:        &source,
		DestinationId:   &destination,
		Namespace:       &namespace,
		PayloadType:     pb.CastMessage_STRING.Enum(),
		PayloadUtf8:     &text,
	}))
	if err != nil {
		c.session.Problem("encoding a cast frame: %v", err)
		return
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if err := binary.Write(c.conn, binary.BigEndian, uint32(len(frame))); err != nil {
		return
	}
	_, _ = c.conn.Write(frame)
}
