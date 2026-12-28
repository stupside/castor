package expect

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stupside/castor/e2e/judge"
	"github.com/stupside/castor/e2e/origin"
	"github.com/stupside/castor/e2e/origin/codec"
	"github.com/stupside/castor/e2e/origin/colour"
	"github.com/stupside/castor/e2e/origin/hls"
	"github.com/stupside/castor/e2e/receiver"
)

func TestPassthroughOfALadderIsOneOfItsRenditions(t *testing.T) {
	for _, tt := range []struct {
		name    string
		heights []int
		// rendition is the playlist handed, the source's own entry where it is empty.
		rendition string
		passes    bool
	}{
		{"a ladder's master", []int{240, 360}, "", false},
		{"a rendition of a ladder", []int{240, 360}, "/rendition_0.m3u8", true},
		{"the entry of a source with one height", []int{360}, "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// The judge reads who fetched what, never the media, so nothing is encoded.
			src := origin.Start(
				t,
				"true",
				origin.Stream{Packager: hls.TS{}, Video: codec.H264{}, Heights: tt.heights, Transfer: colour.SDR{}},
				nil,
			)
			handed := src.URL
			if tt.rendition != "" {
				handed = handed[:strings.LastIndex(handed, "/")] + tt.rendition
			}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, handed, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("User-Agent", receiver.UserAgent)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			got := Passthrough{}.Judge(judge.Evidence{Origin: src, Received: receiver.Received{URL: handed}})
			if (len(got) == 0) != tt.passes {
				t.Errorf("handing %s was judged %v, want it to pass %v", handed, got, tt.passes)
			}
		})
	}
}
