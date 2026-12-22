package captions

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"fmt"
	"strings"
	"testing"

	"github.com/stupside/castor/services/mediaserver/internal/source"
	"github.com/stupside/castor/services/mediaserver/internal/source/sourcetest"
)

func TestACaptionPlaylistIsReadAsAnyMediaPlaylist(t *testing.T) {
	const (
		first  = "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\none\n"
		second = "WEBVTT\n\n00:00:07.000 --> 00:00:08.000\ntwo\n"
		secret = "0123456789abcdef"
	)
	seal := func(clear string, sequence byte) string {
		pad := aes.BlockSize - len(clear)%aes.BlockSize
		sealed := append([]byte(clear), bytes.Repeat([]byte{byte(pad)}, pad)...)
		block, err := aes.NewCipher([]byte(secret))
		if err != nil {
			t.Fatal(err)
		}
		iv := make([]byte, aes.BlockSize)
		iv[aes.BlockSize-1] = sequence
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(sealed, sealed)
		return string(sealed)
	}
	for name, documents := range map[string]map[string]string{
		"a track counting its discontinuities": {
			"/en.m3u8": "#EXTM3U\n#EXT-X-DISCONTINUITY-SEQUENCE:0\n#EXTINF:6,\n0.vtt\n#EXTINF:6,\n1.vtt\n#EXT-X-ENDLIST\n",
			"/0.vtt":   first, "/1.vtt": second,
		},
		"segments that are parts of one file": {
			"/en.m3u8": fmt.Sprintf("#EXTM3U\n#EXTINF:6,\n#EXT-X-BYTERANGE:%d@0\nall.vtt\n#EXTINF:6,\n#EXT-X-BYTERANGE:%d\nall.vtt\n#EXT-X-ENDLIST\n", len(first), len(second)),
			"/all.vtt": first + second,
		},
		"encrypted segments": {
			"/en.m3u8": "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"key\"\n#EXTINF:6,\n0.vtt\n#EXTINF:6,\n1.vtt\n#EXT-X-ENDLIST\n",
			"/key":     secret, "/0.vtt": seal(first, 0), "/1.vtt": seal(second, 1),
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := FetchAt(t.Context(), &sourcetest.Documents{ByPath: documents}, source.Caption{URL: sourcetest.URL(t, "https://origin.example/en.m3u8")}, nil, nil)
			if err != nil || strings.Count(got, "one") != 1 || strings.Count(got, "two") != 1 {
				t.Errorf("captions = %q, %v; want both segments' cues", got, err)
			}
		})
	}
}
