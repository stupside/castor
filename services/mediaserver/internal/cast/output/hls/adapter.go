// Package hls implements bounded HLS publication and generated subtitle renditions.
package hls

import (
	"strconv"

	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/container"
	"github.com/stupside/castor/services/mediaserver/internal/cast/encoding/fetch"
	"github.com/stupside/castor/services/mediaserver/internal/cast/output"
	"github.com/stupside/castor/services/mediaserver/internal/cast/playback"
	"github.com/stupside/castor/services/mediaserver/internal/ffmpeg"
	"github.com/stupside/castor/services/mediaserver/internal/media"
)

type Adapter struct{}

func (Adapter) Select(f media.FormatSupport, c *output.Captions) (output.Plan, bool) {
	switch f.Transport {
	case media.TransportHLS, media.TransportHLSWebVTT:
		if c != nil && (f.Transport != media.TransportHLSWebVTT || c.Cues == nil || c.VideoOffset < 0 ||
			c.VideoOffset >= CaptionSegmentDuration) {
			return nil, false
		}
		return hlsPlan{captions: c}, true
	}
	return nil, false
}

type hlsPlan struct{ captions *output.Captions }

// Every playlist castor makes is cut into fragmented MP4: one init section beside numbered segments.
const (
	segmentContainer = media.MP4
	segmentType      = "fmp4"
	initSection      = "init.mp4"
	segmentPrefix    = "seg_"
	segmentExt       = ".m4s"
	segmentNames     = segmentPrefix + "%05d" + segmentExt
)

func format() container.Format {
	return container.Format{
		ContentType: media.HLS,
		Extension:   ".m3u8",
		Muxer:       ffmpeg.FormatHLS,
		Delivery:    container.DeliverSegmented,
		Framing:     media.FramingOutOfBand,
		Tuning: container.Tuning{Args: []string{
			"-hls_time", strconv.FormatFloat(CaptionSegmentDuration.Seconds(), 'f', -1, 64),
			"-hls_list_size", strconv.Itoa(captionWindowSegments),
			"-hls_flags", "delete_segments+independent_segments",
			"-hls_segment_type", segmentType,
			"-hls_fmp4_init_filename", initSection,
			"-hls_segment_filename", segmentNames,
		}, Output: "stream.m3u8"},
	}
}

func (p hlsPlan) Stream(timeline playback.Timeline, _ bool) playback.Output {
	return playback.Playlist{
		Timeline:         timeline,
		Segments:         segmentContainer,
		EmbeddedCaptions: p.captions != nil,
	}
}

func (hlsPlan) Format() container.Format { return format() }

func (p hlsPlan) EncoderFormat() container.Format {
	if p.captions == nil {
		return p.Format()
	}
	f, _ := container.For(media.MP4)
	f.Tuning.MovFlags = []string{"delay_moov", "default_base_moof"}
	micros := strconv.FormatInt(CaptionSegmentDuration.Microseconds(), 10)
	f.Tuning.Args = []string{"-frag_duration", micros, "-min_frag_duration", micros}
	return f
}

func (p hlsPlan) Pace(burn bool) fetch.Pace {
	// Every rolling rendition stays at receiver speed, including burn-in.
	if p.captions != nil || burn {
		return fetch.Pace{Realtime: 1, Burst: fetch.EncodeBurst}
	}
	return fetch.Pace{Realtime: 1, Burst: CaptionSegmentDuration * captionWindowSegments}
}

func (hlsPlan) Reserve(dir string) (func() error, error) { return Reserve(dir) }

func (p hlsPlan) Prepare(o output.Opening, dir string) (output.Prepared, error) {
	o.Format = p.Format()
	srv, err := newSegments(o, dir, p.captions)
	if err != nil {
		return output.Prepared{}, err
	}
	return output.Prepared{Output: srv, Write: srv.Write, WatchStorage: srv.WatchStorage}, nil
}
