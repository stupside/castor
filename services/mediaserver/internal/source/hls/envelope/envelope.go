// Package envelope decodes nonstandard MPEG-TS segment envelopes in HLS resources.
package envelope

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// Each encoding identifies the decoding step a receiver must support for direct playback.
const (
	TIKTIKPX   media.SegmentEncoding = "tiktikpx"
	kwp1       media.SegmentEncoding = "kwp1"
	pngText    media.SegmentEncoding = "png-text"
	PNGTrailer media.SegmentEncoding = "png-trailer"
	webPExif   media.SegmentEncoding = "webp-exif"
	rawMarker  media.SegmentEncoding = "tiktikraw"
	gzipMarker media.SegmentEncoding = "tiktiktsgz"
)

const pixelLimit = 32 << 20
const tsPacketSize = 188

// Unwrap reads media only from a recognized envelope. Plain HLS resources
// remain owned by their normal demuxer, including ordinary PNG and WebP images.
func Unwrap(body []byte) ([]byte, media.SegmentEncoding, error) {
	switch {
	case bytes.HasPrefix(body, []byte("\x89PNG\r\n\x1a\n")):
		return unwrapPNG(body)
	case len(body) >= 12 && string(body[:4]) == "RIFF" && string(body[8:12]) == "WEBP":
		return unwrapWebP(body)
	case len(body) >= tsPacketSize*2 && body[0] == 0x47 && body[tsPacketSize] == 0x47:
		return body, "", nil
	case bytes.HasPrefix(body, []byte{0x1a, 0x45, 0xdf, 0xa3}) || bytes.HasPrefix(body, []byte("ID3")):
		return body, "", nil
	}
	if len(body) >= 8 {
		switch string(body[4:8]) {
		case "ftyp", "styp", "moof", "mdat", "sidx", "moov", "emsg", "free":
			return body, "", nil
		}
	}
	return unwrapMarked(body)
}

func unwrapMarked(body []byte) ([]byte, media.SegmentEncoding, error) {
	remaining := body
	for {
		_, suffix, found := bytes.Cut(remaining, []byte("TIKTIK"))
		if !found {
			return body, "", nil
		}
		remaining = suffix
		if ts, ok := bytes.CutPrefix(remaining, []byte("RAW")); ok && validTS(ts) {
			return ts, rawMarker, nil
		}
		if gz, ok := bytes.CutPrefix(remaining, []byte("TSGZ")); ok && bytes.HasPrefix(gz, []byte{0x1f, 0x8b, 8}) {
			return inflateTS(gz, gzipMarker)
		}
	}
}

func unwrapWebP(body []byte) ([]byte, media.SegmentEncoding, error) {
	size := binary.LittleEndian.Uint32(body[4:])
	if size < 4 || uint64(size) > uint64(len(body)-8) {
		return nil, "", fmt.Errorf("invalid WebP RIFF length")
	}
	chunks := body[12 : 8+int(size)]
	var ts []byte
	for len(chunks) > 0 {
		if len(chunks) < 8 {
			return nil, "", fmt.Errorf("truncated WebP chunk header")
		}
		n := uint64(binary.LittleEndian.Uint32(chunks[4:]))
		end := 8 + n + n%2
		if end > uint64(len(chunks)) {
			return nil, "", fmt.Errorf("truncated WebP chunk")
		}
		if string(chunks[:4]) == "EXIF" && validTS(chunks[8:8+n]) {
			ts = chunks[8 : 8+n]
		}
		chunks = chunks[end:]
	}
	if ts != nil {
		return ts, webPExif, nil
	}
	return body, "", nil
}

func inflateTS(payload []byte, format media.SegmentEncoding) ([]byte, media.SegmentEncoding, error) {
	z, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, "", fmt.Errorf("opening compressed segment: %w", err)
	}
	defer z.Close()
	ts, err := io.ReadAll(io.LimitReader(z, pixelLimit+1))
	if err != nil {
		return nil, "", fmt.Errorf("expanding compressed segment: %w", err)
	}
	return checkedTS(ts, format)
}

func checkedTS(ts []byte, format media.SegmentEncoding) ([]byte, media.SegmentEncoding, error) {
	if !validTS(ts) {
		return nil, "", fmt.Errorf("segment payload exceeds the limit or is not packet-aligned MPEG-TS")
	}
	return ts, format, nil
}

func validTS(ts []byte) bool {
	return len(ts) != 0 && len(ts)%tsPacketSize == 0 && packetPrefix(ts) == len(ts)
}

// packetPrefix counts bytes in consecutive synchronized packets. Require
// at least three sync bytes to distinguish a stream from arbitrary pixels.
func packetPrefix(data []byte) int {
	if len(data) > pixelLimit {
		return 0
	}
	end := 0
	for end+tsPacketSize <= len(data) && data[end] == 0x47 {
		end += tsPacketSize
	}
	if end < 3*tsPacketSize {
		return 0
	}
	return end
}
