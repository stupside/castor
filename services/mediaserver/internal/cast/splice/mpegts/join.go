package mpegts

import (
	"bufio"
	"io"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/cast/splice"
)

// Joiner keeps audio timestamps moving forward at encoder switches.
func (Framing) Joiner(first io.Reader) splice.Joiner {
	j := &joiner{}
	j.Next(first)
	return j
}

// Next resets the encoder-specific PIDs and packet state. Only the last
// emitted audio timestamp survives a switch.
func (r *joiner) Next(source io.Reader) {
	*r = joiner{
		source:  bufio.NewReader(source),
		last:    r.last,
		overlap: r.last,
		pmt:     -1,
		sound:   -1,
	}
}

type audioTime struct {
	pts   time.Duration
	known bool
}

type joiner struct {
	source     *bufio.Reader
	last       audioTime
	overlap    audioTime
	pmt, sound int
	dropping   bool
	// pending is the rest of a packet a small destination could not hold.
	pending []byte
}

func (r *joiner) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(r.pending) > 0 {
		n := copy(p, r.pending)
		r.pending = r.pending[n:]
		return n, nil
	}

	// Drain complete packets already buffered, without blocking for the next one.
	n := 0
	for n == 0 || len(p)-n >= packetSize && r.source.Buffered() >= packetSize {
		pkt, err := r.source.Peek(packetSize)
		if err != nil {
			if len(pkt) > 0 && err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return n, err
		}

		if !r.drop(pkt) {
			copied := copy(p[n:], pkt)
			n += copied
			if copied < packetSize {
				r.pending = append(r.pending[:0], pkt[copied:]...)
			}
		}
		_, _ = r.source.Discard(packetSize)
	}
	return n, nil
}

// drop discards an entire overlapping audio PES, including continuation packets.
func (r *joiner) drop(pkt []byte) bool {
	if pkt[0] != syncByte {
		return false
	}
	pid := int(pkt[1]&0x1f)<<8 | int(pkt[2])
	if pkt[1]&0x40 != 0 {
		switch pid {
		case 0:
			r.pmt = programMapPID(pkt)
		case r.pmt:
			if sound := streamPID(pkt, soundStreams); sound != r.sound {
				r.sound, r.dropping = sound, false
			}
		case r.sound:
			pts, ok := presentation(pkt)
			r.dropping = ok && r.overlap.known && !after(pts, r.overlap.pts)
			if ok && !r.dropping {
				r.overlap.known = false
				r.last = audioTime{pts: pts, known: true}
			}
		}
	}
	return pid == r.sound && r.dropping
}

// PTS wraps after 33 bits at 90 kHz. Compare adjacent timestamps across rollover.
func after(pts, previous time.Duration) bool {
	const wrap = (1 << 33) * time.Second / 90000
	delta := pts - previous
	return delta > 0 && delta < wrap/2 || delta < -wrap/2
}
