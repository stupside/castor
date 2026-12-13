package envelope

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"strconv"

	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// unwrapPNG checks structural metadata before decoding the image's pixel channels.
func unwrapPNG(body []byte) ([]byte, media.SegmentEncoding, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(body))
	if err != nil {
		return nil, "", fmt.Errorf("reading PNG segment: %w", err)
	}
	// Bound the decoder's four-byte pixels before allocating the image.
	pixels := uint64(cfg.Width) * uint64(cfg.Height)
	if pixels > pixelLimit/4 {
		return nil, "", fmt.Errorf("PNG segment exceeds %d decoded bytes", pixelLimit)
	}
	chunks, err := readPNGChunks(body)
	if err != nil {
		return nil, "", err
	}
	if validTS(chunks.trailer) {
		return chunks.trailer, PNGTrailer, nil
	}
	if len(chunks.trailer) != 0 {
		if ts, format, err := unwrapMarked(chunks.trailer); format != "" || err != nil {
			return ts, format, err
		}
	}
	if len(chunks.parts) != 0 {
		return chunks.textSegment()
	}
	if body[24] != 8 { // IHDR bit depth
		return body, "", nil
	}
	img, err := png.Decode(bytes.NewReader(body))
	if err != nil {
		return nil, "", fmt.Errorf("decoding PNG segment: %w", err)
	}
	// Go's decoder owns these tightly packed pixels. Discard alpha in place;
	// grayscale+alpha is expanded to four channels by image/png.
	var rgb []byte
	switch img := img.(type) {
	case *image.Gray:
		rgb = img.Pix
	case *image.RGBA:
		rgb = colorBytes(img.Pix, 3)
	case *image.NRGBA:
		channels := 3
		if body[25] == 4 || body[25] == 0 { // grayscale with alpha or transparency
			channels = 1
		}
		rgb = colorBytes(img.Pix, channels)
	default:
		return body, "", nil
	}
	if chunks.hasLength {
		if uint64(chunks.length) > uint64(len(rgb)) {
			return nil, "", fmt.Errorf("invalid kwLn pixel payload length")
		}
		rgb = rgb[:chunks.length]
	}
	if data, ok := bytes.CutPrefix(rgb, []byte("KWP1")); ok {
		if len(data) < 4 || uint64(binary.BigEndian.Uint32(data)) > uint64(len(data)-4) {
			return nil, "", fmt.Errorf("invalid KWP1 segment length")
		}
		return checkedTS(data[4:4+int(binary.BigEndian.Uint32(data))], kwp1)
	}
	if chunks.hasLength {
		return checkedTS(rgb, kwp1)
	}
	if ts := pixelPackets(rgb, len(rgb)/cfg.Height); ts != nil {
		return ts, kwp1, nil
	}
	magic := []byte("TIKTIKPX")
	_, header, found := bytes.Cut(rgb, magic)
	if !found {
		return body, "", nil
	}
	for found && len(header) >= 4 {
		length := binary.BigEndian.Uint32(header)
		data := header[4:]
		if length <= uint32(len(data)) && bytes.HasPrefix(data[:length], []byte{0x1f, 0x8b, 0x08}) {
			return inflateTS(data[:length], TIKTIKPX)
		}
		// Skip an unframed marker in the prefix. Inflate only a framed payload.
		_, header, found = bytes.Cut(header, magic)
	}
	return nil, "", fmt.Errorf("invalid TIKTIKPX segment header")
}

// A raw pixel payload ends with whole TS packets and at most one partial
// row of identical padding bytes. Padding is binary, so compare bytes directly.
func pixelPackets(rgb []byte, rowBytes int) []byte {
	end := packetPrefix(rgb)
	padding := rgb[end:]
	if end == 0 || len(padding) >= rowBytes {
		return nil
	}
	if bytes.Count(padding, []byte{0}) != len(padding) && bytes.Count(padding, []byte{0xff}) != len(padding) {
		return nil
	}
	return rgb[:end]
}

func colorBytes(pix []byte, channels int) []byte {
	out := pix[:0]
	for i := 0; i < len(pix); i += 4 {
		out = append(out, pix[i:i+channels]...)
	}
	return out
}

type pngChunks struct {
	trailer   []byte
	parts     map[int]textPart
	length    uint32
	hasLength bool
}

type textPart struct {
	body       []byte
	compressed bool
}

// Walk real chunk boundaries so an IEND or iTXt string inside IDAT is never
// mistaken for metadata. Check checksums even on paths that skip pixel decoding.
func readPNGChunks(body []byte) (pngChunks, error) {
	var chunks pngChunks
	data := body[8:]
	hasImage := false
	for len(data) >= 12 {
		n := binary.BigEndian.Uint32(data)
		if uint64(n) > uint64(len(data)-12) {
			return chunks, fmt.Errorf("truncated PNG chunk")
		}
		end := 8 + int(n)
		if crc32.ChecksumIEEE(data[4:end]) != binary.BigEndian.Uint32(data[end:]) {
			return chunks, fmt.Errorf("invalid PNG chunk checksum")
		}
		content := data[8:end]
		switch string(data[4:8]) {
		case "IDAT":
			hasImage = true
		case "kwLn":
			if len(content) != 4 || chunks.hasLength {
				return chunks, fmt.Errorf("invalid kwLn metadata")
			}
			chunks.hasLength = true
			chunks.length = binary.BigEndian.Uint32(content)
		case "iTXt":
			if err := chunks.addText(content); err != nil {
				return chunks, err
			}
		case "IEND":
			if !hasImage || n != 0 {
				return chunks, fmt.Errorf("invalid PNG end")
			}
			chunks.trailer = data[end+4:]
			return chunks, nil
		}
		data = data[end+4:]
	}
	return chunks, fmt.Errorf("missing PNG end")
}

func (p *pngChunks) addText(content []byte) error {
	payload, ok := bytes.CutPrefix(content, []byte("payload-"))
	if !ok {
		return nil
	}
	name, fields, ok := bytes.Cut(payload, []byte{0})
	// PNG keywords are at most 79 bytes. Bound both the ordinal and the
	// number of retained slices independently of the value a chunk declares.
	if len(name) == 0 || len(bytes.Trim(name, "0123456789")) != 0 {
		return nil // An unrelated, ordinary iTXt keyword.
	}
	if !ok || len(name) > 4 {
		return fmt.Errorf("invalid PNG payload part number")
	}
	index, err := strconv.Atoi(string(name))
	if err != nil || index >= 4096 {
		return fmt.Errorf("invalid PNG payload part number")
	}
	if len(fields) < 2 || fields[0] > 1 || fields[1] != 0 {
		return fmt.Errorf("invalid PNG payload compression")
	}
	_, translated, hasLanguage := bytes.Cut(fields[2:], []byte{0})
	_, text, hasTranslation := bytes.Cut(translated, []byte{0})
	if !hasLanguage || !hasTranslation {
		return fmt.Errorf("invalid PNG payload text fields")
	}
	if _, dup := p.parts[index]; dup {
		return fmt.Errorf("duplicate PNG payload part %d", index)
	}
	if p.parts == nil {
		p.parts = make(map[int]textPart)
	}
	p.parts[index] = textPart{body: text, compressed: fields[0] == 1}
	return nil
}

func (p pngChunks) textSegment() ([]byte, media.SegmentEncoding, error) {
	var encoded bytes.Buffer
	limit := base64.StdEncoding.EncodedLen(pixelLimit)
	for index := range len(p.parts) {
		part, ok := p.parts[index]
		if !ok {
			return nil, "", fmt.Errorf("missing PNG payload part %d", index)
		}
		remaining := limit - encoded.Len()
		if part.compressed {
			r, err := zlib.NewReader(bytes.NewReader(part.body))
			if err != nil {
				return nil, "", err
			}
			_, err = io.Copy(&encoded, io.LimitReader(r, int64(remaining)+1))
			r.Close()
			if err != nil {
				return nil, "", err
			}
		} else if len(part.body) <= remaining {
			encoded.Write(part.body)
		} else {
			return nil, "", fmt.Errorf("PNG payload text exceeds size limit")
		}
		if encoded.Len() > limit {
			return nil, "", fmt.Errorf("PNG payload text exceeds size limit")
		}
	}
	ts, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding.Strict(), &encoded))
	if err != nil {
		return nil, "", fmt.Errorf("decoding PNG payload text: %w", err)
	}
	return checkedTS(ts, pngText)
}
