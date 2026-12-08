package mpegts

import (
	"io"
	"time"
)

// trimmer drops the audio frames of a stream that open before a time, passing everything else on in whole packets.
type trimmer struct {
	before time.Duration
	sound  int
	pmt    int
	// dropping is whether the frame in progress is being dropped.
	dropping bool
	// partial is the start of a packet the last bytes ended in the middle of.
	partial []byte
}

// learn reads the audio stream out of the tables a cursor begins with.
func (s *trimmer) learn(tables []byte) {
	for at := 0; at+packetSize <= len(tables); at += packetSize {
		if pid := streamPID(tables[at:at+packetSize], soundStreams); pid >= 0 {
			s.sound = pid
		}
	}
}

// Trim is p less the dropped frames, which may be less than p holds or more, since a packet can end in a later call.
func (s *trimmer) Trim(p []byte) []byte {
	data := append(s.partial, p...)
	var kept []byte
	for len(data) >= packetSize {
		pkt := data[:packetSize]
		data = data[packetSize:]
		if !s.drop(pkt) {
			kept = append(kept, pkt...)
		}
	}
	s.partial = append([]byte(nil), data...)
	return kept
}

func (s *trimmer) drop(pkt []byte) bool {
	if pkt[0] != syncByte {
		return false
	}
	pid := int(pkt[1]&0x1f)<<8 | int(pkt[2])
	if pkt[1]&0x40 != 0 {
		switch pid {
		case 0:
			s.pmt = programMapPID(pkt)
		case s.pmt:
			if sound := streamPID(pkt, soundStreams); sound != s.sound {
				s.sound, s.dropping = sound, false
			}
		case s.sound:
			pts, ok := presentation(pkt)
			s.dropping = ok && pts < s.before
		}
	}
	return pid == s.sound && s.dropping
}

// TrimEncoderAudio removes whole audio PES packets that overlap the preceding
// encoder. It reads the new encoder's own PAT and PMT before touching its audio.
func TrimEncoderAudio(r io.Reader, before time.Duration) io.Reader {
	return &audioCut{source: r, filter: trimmer{before: before, sound: -1, pmt: -1}}
}

type audioCut struct {
	source io.Reader
	filter trimmer
	ready  []byte
	err    error
}

func (r *audioCut) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(r.ready) == 0 && r.err == nil {
		n, err := r.source.Read(p)
		r.ready = r.filter.Trim(p[:n])
		r.err = err
		if n == 0 && err == nil {
			return 0, nil
		}
	}
	n := copy(p, r.ready)
	r.ready = r.ready[n:]
	if n > 0 {
		return n, nil
	}
	return 0, r.err
}
