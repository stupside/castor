package hls

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"testing"

	"github.com/stupside/castor/services/mediaserver/internal/source/hls/envelope"
	"github.com/stupside/castor/services/mediaserver/internal/source/timeline"
)

func TestDecoderDecryptsAnHLSInitSection(t *testing.T) {
	clear := []byte("initialization")
	secret, iv := bytes.Repeat([]byte{7}, aes.BlockSize), bytes.Repeat([]byte{9}, aes.BlockSize)
	pad := aes.BlockSize - len(clear)%aes.BlockSize
	sealed := append(bytes.Clone(clear), bytes.Repeat([]byte{byte(pad)}, pad)...)
	block, err := aes.NewCipher(secret)
	if err != nil {
		t.Fatal(err)
	}
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(sealed, sealed)
	section := timeline.Map{
		Key: timeline.Key{Method: "AES-128", URI: "key", IV: fmt.Sprintf("0x%x", iv), Format: timeline.IdentityFormat},
	}
	keyReads := 0
	keys := func(_ context.Context, uri string) ([]byte, error) {
		if uri != "key" {
			t.Fatalf("read key %q", uri)
		}
		keyReads++
		return secret, nil
	}
	got, err := (Decoder{}).Map(t.Context(), section, sealed, keys)
	if err != nil || !bytes.Equal(got, clear) || keyReads != 1 {
		t.Fatalf("decoded init = %q, key reads = %d, error = %v", got, keyReads, err)
	}
	section.Key.Format = "com.example.drm"
	got, err = (Decoder{}).Map(t.Context(), section, sealed, keys)
	if err != nil || !bytes.Equal(got, sealed) || keyReads != 1 {
		t.Fatalf("unsupported key changed init: key reads = %d, error = %v", keyReads, err)
	}
}

func TestAKeyThatIsNotTheOneThatSealedItIsCaught(t *testing.T) {
	secret, iv := bytes.Repeat([]byte{7}, 16), bytes.Repeat([]byte{9}, 16)
	block, _ := aes.NewCipher(secret)
	sealed := make([]byte, 32)
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(
		sealed,
		append([]byte("sixteen bytes!!!"), bytes.Repeat([]byte{16}, 16)...),
	)
	if _, err := decryptAES128(sealed, bytes.Repeat([]byte{8}, 16), fmt.Sprintf("0x%x", iv)); err == nil {
		t.Error("decrypted with the wrong key as if it were right")
	}
	if clear, err := decryptAES128(sealed, secret, fmt.Sprintf("0x%x", iv)); err != nil ||
		string(clear) != "sixteen bytes!!!" {
		t.Errorf("decrypted = %q (%v), want the sealed text", clear, err)
	}
}

func TestAnIVWrittenAsAShortHexIntegerDecrypts(t *testing.T) {
	secret := bytes.Repeat([]byte{7}, 16)
	iv := make([]byte, aes.BlockSize)
	iv[15] = 1
	block, _ := aes.NewCipher(secret)
	padded := append([]byte("hello"), bytes.Repeat([]byte{11}, 11)...)
	sealed := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(sealed, padded)
	for _, written := range []string{"0x1", "0X01", "0x00000000000000000000000000000001"} {
		if clear, err := decryptAES128(sealed, secret, written); err != nil || string(clear) != "hello" {
			t.Errorf("decrypt with %s = %q (%v), want hello", written, clear, err)
		}
	}
}

func TestEncryptedPixelSegmentIsUnwrappedAfterDecryption(t *testing.T) {
	ts := bytes.Repeat(append([]byte{0x47}, make([]byte, 187)...), 4)
	var payload bytes.Buffer
	w := gzip.NewWriter(&payload)
	if _, err := w.Write(ts); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	header := binary.BigEndian.AppendUint32([]byte("TIKTIKPX"), uint32(payload.Len()))
	img := image.NewGray(image.Rect(0, 0, len(header)+payload.Len(), 1))
	copy(img.Pix, header)
	copy(img.Pix[len(header):], payload.Bytes())
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	clear := encoded.Bytes()
	secret, iv := bytes.Repeat([]byte{7}, 16), bytes.Repeat([]byte{9}, 16)
	pad := aes.BlockSize - len(clear)%aes.BlockSize
	padded := append(clear, bytes.Repeat([]byte{byte(pad)}, pad)...)
	block, err := aes.NewCipher(secret)
	if err != nil {
		t.Fatal(err)
	}
	sealed := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(sealed, padded)
	got, unwrapped, err := (Decoder{}).Segment(t.Context(), timeline.Segment{
		URI: "segment",
		Key: timeline.Key{Method: aes128, URI: "key", IV: fmt.Sprintf("0x%x", iv)},
	}, sealed,
		func(_ context.Context, uri string) ([]byte, error) { return secret, nil })
	if err != nil || !bytes.Equal(got, ts) || unwrapped != envelope.TIKTIKPX {
		t.Fatalf("decrypted envelope: %v, decoded %d bytes", err, len(got))
	}
}

func TestRawSegmentAtDecoderBoundary(t *testing.T) {
	ts := bytes.Repeat(append([]byte{0x47}, make([]byte, 187)...), 5)
	got, _, err := (Decoder{}).Segment(t.Context(), timeline.Segment{}, append([]byte("TIKTIKRAW"), ts...), nil)
	if err != nil || !bytes.Equal(got, ts) {
		t.Fatalf("got %d bytes, want %d, err=%v", len(got), len(ts), err)
	}
}
