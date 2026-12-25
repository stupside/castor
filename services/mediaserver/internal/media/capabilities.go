package media

import (
	"net/url"
	"slices"
)

// Capabilities contains atomic playback envelopes in preference order.
type Capabilities struct {
	Formats      []FormatSupport
	Provenance   string
	SelfFetch    bool
	Deinterlaces bool
}

// Served is the headers a response serving contentType carries, from the first format that serves it.
func (c Capabilities) Served(contentType string) map[string]string {
	for _, f := range c.Formats {
		if f.Transport.ContentType() == contentType {
			return f.ServedHeaders
		}
	}
	return nil
}

// TimeSought is the headers a response serving contentType carries besides, where the device may ask for a position in time.
func (c Capabilities) TimeSought(contentType string) map[string]string {
	for _, f := range c.Formats {
		if f.Transport.ContentType() == contentType {
			return f.TimeSeekHeaders
		}
	}
	return nil
}

// Transport is a complete delivery variant, including its rendition support.
type Transport uint8

const (
	TransportMP4 Transport = iota + 1
	TransportMPEGTS
	TransportMKV
	TransportWebM
	TransportHLS
	TransportHLSWebVTT
)

func (t Transport) ContentType() string {
	switch t {
	case TransportMP4:
		return MP4
	case TransportMPEGTS:
		return MPEGTS
	case TransportMKV:
		return MKV
	case TransportWebM:
		return WebM
	case TransportHLS, TransportHLSWebVTT:
		return HLS
	}
	return ""
}

// CaptionFormat is how a caption track is written.
type CaptionFormat string

const (
	CaptionVTT CaptionFormat = "vtt"
	CaptionSRT CaptionFormat = "srt"
)

// Caption is a text track a device shows over the stream, fetched at URL like the stream is.
type Caption struct {
	URL      *url.URL
	Format   CaptionFormat
	Language string
	Name     string
	Default  bool
}

// VideoSupport is one video envelope a device decodes natively (codec, profile, bit depth, level).
type VideoSupport struct {
	Codec     Codec
	Profiles  []Profile // nil or empty = any profile
	BitDepths []int     // nil or empty = {8}
	// MaxLevel is the highest level decoded, in ffprobe's units (H.264 x10); 0 = no advertised ceiling.
	MaxLevel int
}

// AudioSupport is one audio codec a device decodes natively, up to MaxChannels channels.
type AudioSupport struct {
	Codec Codec
	// MaxChannels is the highest channel count the device decodes (0 = no advertised ceiling).
	MaxChannels int
}

// PlaybackSampleRate is the highest audio sample rate any device castor serves plays.
const PlaybackSampleRate = 48000

func (c Capabilities) CanCopyVideo(v ProbeInfo) bool {
	return slices.ContainsFunc(c.Formats, func(f FormatSupport) bool { return f.acceptsVideo(v, c.Deinterlaces) })
}

func (c Capabilities) CanCopyAudio(p ProbeInfo) bool {
	return slices.ContainsFunc(c.Formats, func(f FormatSupport) bool { return f.Audio.accepts(p) })
}

func (s AudioSupport) accepts(p ProbeInfo) bool {
	if p.AudioCodec == "" || p.AudioCodec != s.Codec || p.AudioSampleRate > PlaybackSampleRate {
		return false
	}
	// Unknown source channel count (0) is trusted: don't force-transcode a matching codec with no layout.
	if s.MaxChannels > 0 && p.AudioChannels > s.MaxChannels {
		return false
	}
	return true
}

func (s VideoSupport) accepts(v ProbeInfo) bool {
	if v.VideoCodec == "" || v.VideoCodec != s.Codec {
		return false
	}
	if len(s.Profiles) > 0 && !slices.Contains(s.Profiles, v.VideoProfile) && !(v.VideoProfile == ProfileConstrainedBaseline && slices.Contains(s.Profiles, ProfileBaseline)) {
		return false
	}
	// Unknown source level (0) is trusted, as an unknown channel count is.
	if s.MaxLevel > 0 && v.VideoLevel > s.MaxLevel {
		return false
	}
	depths := s.BitDepths
	if len(depths) == 0 {
		depths = []int{8}
	}
	return slices.Contains(depths, v.VideoBitDepth)
}

// FormatSupport is one indivisible playback combination.
type FormatSupport struct {
	Transport     Transport
	Video         VideoSupport
	Audio         AudioSupport
	Captions      []CaptionFormat
	ExtraSegments SegmentEncodings
	ServedHeaders map[string]string
	// TimeSeekHeaders are set over ServedHeaders on a stream the device may ask for from a position in time.
	TimeSeekHeaders map[string]string
}

// SegmentEncoding identifies an additional decoding step required by the origin.
// Adapters name their own encodings. An empty value means no extra step.
type SegmentEncoding string

// SegmentEncodings records the distinct requirements of a source or a receiver.
type SegmentEncodings []SegmentEncoding

// Add records an encoding once, ignoring ordinary segments.
func (enc *SegmentEncodings) Add(value SegmentEncoding) {
	if value != "" && !slices.Contains(*enc, value) {
		*enc = append(*enc, value)
	}
}

func (enc SegmentEncodings) supports(required SegmentEncodings) bool {
	for _, value := range required {
		if !slices.Contains(enc, value) {
			return false
		}
	}
	return true
}

// CanPlaySourceIn checks the source's observed segment encodings as well as
// its tracks. Served output uses CanPlayIn because Castor has already unwrapped it.
func (c Capabilities) CanPlaySourceIn(container string, p ProbeInfo) bool {
	// The destination's HDR mode is not established by its codec capability.
	if p.VideoHDR {
		return false
	}
	return c.canPlay(container, p, p.SourceSegments)
}

func (c Capabilities) CanPlayIn(container string, p ProbeInfo) bool {
	return c.canPlay(container, p, nil)
}

// One advertised format must cover the tracks and all encodings together.
func (c Capabilities) canPlay(container string, p ProbeInfo, encodings SegmentEncodings) bool {
	return slices.ContainsFunc(c.Formats, func(f FormatSupport) bool {
		return f.Transport.ContentType() == container && f.accepts(p, c.Deinterlaces) && f.ExtraSegments.supports(encodings)
	})
}

// Refused is the halves of p no format in container plays, both where only their pairing fails.
func (c Capabilities) Refused(container string, p ProbeInfo) Axes {
	if c.CanPlayIn(container, p) {
		return Axes{}
	}
	offered := func(takes func(FormatSupport) bool) bool {
		return slices.ContainsFunc(c.Formats, func(f FormatSupport) bool { return f.Transport.ContentType() == container && takes(f) })
	}
	refused := Axes{
		Video: p.HasVideo() && !offered(func(f FormatSupport) bool { return f.acceptsVideo(p, c.Deinterlaces) }),
		Audio: p.HasAudio() && !offered(func(f FormatSupport) bool { return f.Audio.accepts(p) }),
	}
	if refused.Any() {
		return refused
	}
	return Axes{Video: p.HasVideo(), Audio: p.HasAudio()}
}

func (f FormatSupport) accepts(p ProbeInfo, deinterlaces bool) bool {
	return (p.HasVideo() || p.HasAudio()) &&
		(!p.HasVideo() || f.acceptsVideo(p, deinterlaces)) &&
		(!p.HasAudio() || f.Audio.accepts(p))
}

// acceptsVideo is whether f plays p's picture, an interlaced one only on a device that deinterlaces.
func (f FormatSupport) acceptsVideo(p ProbeInfo, deinterlaces bool) bool {
	return (!p.VideoInterlaced || deinterlaces) && f.Video.accepts(p)
}
