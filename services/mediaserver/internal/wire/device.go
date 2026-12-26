// Package wire translates castor's own types to the media contract and back, with no state and no I/O.
package wire

import (
	"errors"
	"fmt"
	"net/url"
	"slices"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
	"github.com/stupside/castor/services/mediaserver/internal/media"
	"github.com/stupside/castor/services/mediaserver/internal/source/hls/envelope"
)

var audioCodecs = map[mediav1.AudioCodec]media.Codec{
	mediav1.AudioCodec_AUDIO_CODEC_AAC:       media.CodecAAC,
	mediav1.AudioCodec_AUDIO_CODEC_AC3:       media.CodecAC3,
	mediav1.AudioCodec_AUDIO_CODEC_EAC3:      media.CodecEAC3,
	mediav1.AudioCodec_AUDIO_CODEC_MP3:       media.CodecMP3,
	mediav1.AudioCodec_AUDIO_CODEC_VORBIS:    media.CodecVorbis,
	mediav1.AudioCodec_AUDIO_CODEC_PCM_S16LE: media.CodecPCM,
}

var h264Profiles = map[mediav1.H264Support_Profile]media.Profile{
	mediav1.H264Support_PROFILE_BASELINE:             media.ProfileBaseline,
	mediav1.H264Support_PROFILE_CONSTRAINED_BASELINE: media.ProfileConstrainedBaseline,
	mediav1.H264Support_PROFILE_MAIN:                 media.ProfileMain,
	mediav1.H264Support_PROFILE_HIGH:                 media.ProfileHigh,
}

var hevcProfiles = map[mediav1.HEVCSupport_Profile]media.Profile{
	mediav1.HEVCSupport_PROFILE_MAIN:    media.ProfileMain,
	mediav1.HEVCSupport_PROFILE_MAIN_10: media.ProfileMain10,
}

type playContainer interface {
	mediav1.Container | mediav1.DeviceCommand_Play_Progressive_Container | mediav1.DeviceCommand_Play_Playlist_Container
	Descriptor() protoreflect.EnumDescriptor
}

// Container returns the container in the requested stream's domain, or unspecified.
// All three domains share wire numbers and a single set of MIME annotations.
func Container[T playContainer](contentType string) T {
	var unspecified T
	if contentType == "" {
		return unspecified
	}
	values := unspecified.Descriptor().Values()
	for i := range values.Len() {
		number := values.Get(i).Number()
		if mime(mediav1.Container(number)) == contentType {
			return T(number)
		}
	}
	return unspecified
}

// mime is the content type the contract names c by, empty for one it does not.
func mime(c mediav1.Container) string {
	v := c.Descriptor().Values().ByNumber(c.Number())
	if v == nil {
		return ""
	}
	return proto.GetExtension(v.Options(), mediav1.E_Mime).(string)
}

var captionFormats = map[mediav1.CaptionFormat]media.CaptionFormat{
	mediav1.CaptionFormat_CAPTION_FORMAT_VTT: media.CaptionVTT,
	mediav1.CaptionFormat_CAPTION_FORMAT_SRT: media.CaptionSRT,
}

// Caption is c on the wire, its URL as the device reaches it.
func Caption(c media.Caption, reached *url.URL) *mediav1.DeviceCommand_Caption {
	format := mediav1.CaptionFormat_CAPTION_FORMAT_VTT
	if c.Format == media.CaptionSRT {
		format = mediav1.CaptionFormat_CAPTION_FORMAT_SRT
	}
	return &mediav1.DeviceCommand_Caption{Url: reached.String(), Format: format, Language: c.Language, Name: c.Name, Default: c.Default}
}

// FromCapabilities is what the wire says a device decodes, without what this server does not know.
func FromCapabilities(c *mediav1.Capabilities) media.Capabilities {
	out := media.Capabilities{SelfFetch: c.GetSelfFetch(), Provenance: c.GetProvenance(), Deinterlaces: c.GetDeinterlaces()}
	for _, f := range c.GetFormats() {
		var transport media.Transport
		switch t := f.GetTransport().(type) {
		case *mediav1.FormatSupport_Progressive:
			transport = map[mediav1.ProgressiveSupport_Container]media.Transport{
				mediav1.ProgressiveSupport_CONTAINER_MP4:    media.TransportMP4,
				mediav1.ProgressiveSupport_CONTAINER_MPEGTS: media.TransportMPEGTS,
				mediav1.ProgressiveSupport_CONTAINER_MKV:    media.TransportMKV,
				mediav1.ProgressiveSupport_CONTAINER_WEBM:   media.TransportWebM,
				mediav1.ProgressiveSupport_CONTAINER_ADTS:   media.TransportADTS,
				mediav1.ProgressiveSupport_CONTAINER_WAV:    media.TransportWAV,
			}[t.Progressive.GetContainer()]
		case *mediav1.FormatSupport_Hls:
			switch t.Hls.GetSubtitles() {
			case mediav1.HLSSupport_SUBTITLES_UNSPECIFIED:
				transport = media.TransportHLS
			case mediav1.HLSSupport_SUBTITLES_WEBVTT:
				transport = media.TransportHLSWebVTT
			}
		}
		if transport == 0 {
			continue
		}
		var video *mediav1.VideoSupport
		var audio *mediav1.AudioSupport
		switch tracks := f.GetTracks().(type) {
		case *mediav1.FormatSupport_Av:
			video, audio = tracks.Av.GetVideo(), tracks.Av.GetAudio()
			if video == nil || audio == nil {
				continue
			}
		case *mediav1.FormatSupport_Video:
			video = tracks.Video
		case *mediav1.FormatSupport_Audio:
			audio = tracks.Audio
		default:
			continue
		}
		support := media.FormatSupport{Transport: transport, ServedHeaders: f.GetProgressive().GetServedHeaders()}
		if seek := f.GetProgressive().GetTimeSeek(); seek != nil {
			support.TimeSeek = &media.TimeSeek{Headers: seek.GetHeaders()}
		}
		if slices.Contains(f.GetHls().GetExtraSegmentFormats(), mediav1.HLSSupport_EXTRA_SEGMENT_FORMAT_TIKTIKPX) {
			support.ExtraSegments.Add(envelope.TIKTIKPX)
		}
		if video != nil {
			v, ok := fromVideo(video)
			if !ok {
				continue
			}
			support.Video = v
		}
		if audio != nil {
			codec, ok := audioCodecs[audio.GetCodec()]
			if !ok {
				continue
			}
			support.Audio = media.AudioSupport{Codec: codec, MaxChannels: int(audio.GetMaxChannels())}
		}
		if support.Video.Codec == "" && support.Audio.Codec == "" {
			continue
		}
		for _, caption := range f.GetCaptions() {
			if format, ok := captionFormats[caption]; ok {
				support.Captions = append(support.Captions, format)
			}
		}
		out.Formats = append(out.Formats, support)
	}

	return out
}

func fromVideo(v *mediav1.VideoSupport) (media.VideoSupport, bool) {
	switch codec := v.GetCodec().(type) {
	case *mediav1.VideoSupport_H264:
		if codec.H264 == nil {
			return media.VideoSupport{}, false
		}
		vs := media.VideoSupport{Codec: media.CodecH264, MaxLevel: int(codec.H264.GetMaxLevel())}
		for _, p := range codec.H264.GetProfiles() {
			if profile, ok := h264Profiles[p]; ok {
				vs.Profiles = append(vs.Profiles, profile)
			}
		}
		if len(codec.H264.GetProfiles()) > 0 && len(vs.Profiles) == 0 {
			return media.VideoSupport{}, false
		}
		return vs, true
	case *mediav1.VideoSupport_Hevc:
		if codec.Hevc == nil {
			return media.VideoSupport{}, false
		}
		vs := media.VideoSupport{Codec: media.CodecHEVC, MaxLevel: int(codec.Hevc.GetMaxLevel())}
		for _, p := range codec.Hevc.GetProfiles() {
			if profile, ok := hevcProfiles[p]; ok {
				vs.Profiles = append(vs.Profiles, profile)
			}
		}
		if len(codec.Hevc.GetProfiles()) > 0 && len(vs.Profiles) == 0 {
			return media.VideoSupport{}, false
		}
		for _, depth := range codec.Hevc.GetBitDepths() {
			vs.BitDepths = append(vs.BitDepths, int(depth))
		}
		return vs, true
	case *mediav1.VideoSupport_Vp8:
		if codec.Vp8 != nil {
			return media.VideoSupport{Codec: media.CodecVP8}, true
		}
	}
	return media.VideoSupport{}, false
}

// FromDeviceError is how the wire says a device failed: a *media.Gone went away, a media.ErrUnsupported lacks the control.
func FromDeviceError(e *mediav1.DeviceError) error {
	if g := e.GetGone(); g != nil {
		gone := &media.Gone{Device: g.GetDevice(), Observed: g.GetObserved()}
		if g.GetCause() != "" {
			gone.Err = errors.New(g.GetCause())
		}
		return gone
	}
	if u := e.GetUnsupported(); u != nil {
		return fmt.Errorf("%w: %s", media.ErrUnsupported, u.GetCause())
	}
	return errors.New(e.GetMessage())
}
