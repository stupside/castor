package captions

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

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
			"/en.m3u8": fmt.Sprintf(
				"#EXTM3U\n#EXTINF:6,\n#EXT-X-BYTERANGE:%d@0\nall.vtt\n#EXTINF:6,\n#EXT-X-BYTERANGE:%d\nall.vtt\n#EXT-X-ENDLIST\n",
				len(first), len(second),
			),
			"/all.vtt": first + second,
		},
		"encrypted segments": {
			"/en.m3u8": "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"key\"\n#EXTINF:6,\n0.vtt\n#EXTINF:6,\n1.vtt\n#EXT-X-ENDLIST\n",
			"/key":     secret, "/0.vtt": seal(first, 0), "/1.vtt": seal(second, 1),
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := fetch(
				t.Context(),
				&sourcetest.Documents{ByPath: documents},
				source.Caption{URL: sourcetest.URL(t, "https://origin.example/en.m3u8")},
				nil,
			)
			if err != nil || strings.Count(got, "one") != 1 || strings.Count(got, "two") != 1 {
				t.Errorf("captions = %q, %v; want both segments' cues", got, err)
			}
		})
	}
}

// distant answers each request after a wait, honouring cancellation.
type distant struct {
	pages
	wait time.Duration
}

func (d distant) Fetch(ctx context.Context, u *url.URL, h http.Header) (string, *url.URL, int, error) {
	select {
	case <-time.After(d.wait):
		return d.pages.Fetch(ctx, u, h)
	case <-ctx.Done():
		return "", u, 0, ctx.Err()
	}
}

func TestAFilmsCaptionSegmentsArriveBeforeTheDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const segments = 1200
		track := pages{}
		var playlist strings.Builder
		playlist.WriteString("#EXTM3U\n")
		for i := range segments {
			fmt.Fprintf(&playlist, "#EXTINF:6,\n%d.vtt\n", i)
			track[fmt.Sprintf("/%d.vtt", i)] = fmt.Sprintf(
				"WEBVTT\n\n%02d:%02d:%02d.000 --> %02d:%02d:%02d.500\ncue %d.\n", i*6/3600, i*6/60%60, i*6%60, i*6/3600,
				i*6/60%60, i*6%60, i,
			)
		}
		track["/en.m3u8"] = playlist.String() + "#EXT-X-ENDLIST\n"
		client := distant{track, 50 * time.Millisecond}
		got, err := fetch(
			t.Context(),
			client,
			source.Caption{URL: sourcetest.URL(t, "https://origin.example/en.m3u8")},
			nil,
		)
		if err != nil || strings.Count(got, "-->") != segments {
			t.Fatalf("read %d cues, %v; want all %d", strings.Count(got, "-->"), err, segments)
		}
		if strings.Index(got, "cue 7.") > strings.Index(got, "cue 8.") {
			t.Error("cues out of order")
		}
	})
}

func TestBrokenTracksHoldUpACastForABoundedTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tracks := make([]source.Caption, 10)
		for i := range tracks {
			tracks[i].URL = sourcetest.URL(t, "https://origin.example/en.vtt")
		}
		began := time.Now()
		_, _, err := Fetch(t.Context(), distant{pages{}, time.Hour}, tracks, nil)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Fetch = %v, want the deadline", err)
		}
		if took := time.Since(began); took > totalDeadline {
			t.Errorf("10 tracks that never answer took %v, want at most %v", took, totalDeadline)
		}
	})
}
