package captions

import (
	"slices"
	"time"

	"github.com/stupside/castor/services/mediaserver/internal/media"
)

// Select prefers the original WebVTT cues when the receiver can display them.
func Select(c media.Capabilities) (media.CaptionFormat, bool) {
	for _, kind := range []media.CaptionFormat{media.CaptionVTT, media.CaptionSRT} {
		for _, format := range c.Formats {
			if slices.Contains(format.Captions, kind) {
				return kind, true
			}
		}
	}
	return "", false
}

// File is a rendered sidecar ready to publish.
type File struct {
	Name        string
	ContentType string
	Body        string
}

// Render shifts the selected cues to the playback clock.
func Render(kind media.CaptionFormat, vtt string, start time.Duration) File {
	if start > 0 {
		vtt = Shifted(vtt, start)
	}
	if kind == media.CaptionSRT {
		return File{Name: "captions.srt", ContentType: "text/srt", Body: SRT(vtt)}
	}
	return File{Name: "captions.vtt", ContentType: "text/vtt", Body: vtt}
}
