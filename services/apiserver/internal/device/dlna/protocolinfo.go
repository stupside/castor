package dlna

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/huin/goupnp"
	"google.golang.org/protobuf/proto"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
	"github.com/stupside/castor/services/apiserver/internal/device"
)

// capsTimeout bounds the ConnectionManager question a Connect asks.
const capsTimeout = 3 * time.Second

// negotiateCaps asks the device what it accepts over ConnectionManager GetProtocolInfo.
// Renderers without usable answers retain the conservative MPEG-TS path from 1.9.x.
func negotiateCaps(
	ctx context.Context,
	loc *goupnp.RootDevice,
	u *url.URL,
) (*mediav1.Capabilities, map[mediav1.Container]sinkEntry, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, nil, err
	}
	sink, err := querySink(ctx, loc, u)
	if cause := context.Cause(ctx); cause != nil {
		return nil, nil, fmt.Errorf("asking the device what it plays: %w", errors.Join(cause, err))
	}
	caps, sinks := parseSinkProtocolInfo(sink)
	if len(caps.Formats) == 0 {
		slog.WarnContext(ctx, "DLNA sink unavailable or unsupported, using conservative capabilities", "error", err)
		caps, sinks = fallbackCaps()
	} else {
		slog.InfoContext(ctx, "negotiated device capabilities", "formats", len(caps.Formats), "containers", containers(caps))
	}
	if samsungRenderer(loc) {
		addSamsungCaptions(caps)
		addSamsungFeatures(caps, sinks)
	}
	return caps, sinks, nil
}

func querySink(ctx context.Context, loc *goupnp.RootDevice, u *url.URL) (string, error) {
	manager, err := findService(loc, u, "ConnectionManager")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, capsTimeout)
	defer cancel()
	var response struct{ Source, Sink string }
	if err := manager.SOAPClient.PerformActionCtx(ctx, manager.Service.ServiceType, "GetProtocolInfo", nil, &response); err != nil {
		return "", err
	}
	return response.Sink, nil
}

// samsungRenderer identifies the renderers that use Samsung's SRT extension.
func samsungRenderer(root *goupnp.RootDevice) bool {
	return root != nil && strings.Contains(strings.ToLower(root.Device.Manufacturer), "samsung")
}

func addSamsungCaptions(caps *mediav1.Capabilities) {
	const srt = mediav1.CaptionFormat_CAPTION_FORMAT_SRT
	for _, format := range caps.Formats {
		if format.GetProgressive() != nil && format.GetAv().GetVideo() != nil && !slices.Contains(format.Captions, srt) {
			format.Captions = append(format.Captions, srt)
		}
	}
}

// addSamsungFeatures states each stream's features in the response, without which a Samsung refuses to pause it.
func addSamsungFeatures(caps *mediav1.Capabilities, sinks map[mediav1.Container]sinkEntry) {
	for _, format := range caps.Formats {
		p := format.GetProgressive()
		switch p.GetContainer() {
		case mediav1.ProgressiveSupport_CONTAINER_MPEGTS:
			entry := sinks[mediav1.Container_CONTAINER_MPEGTS]
			p.ServedHeaders = contentFeatures(entry, false)
			p.TimeSeek = &mediav1.ProgressiveSupport_TimeSeek{Headers: contentFeatures(entry, true)}
		case mediav1.ProgressiveSupport_CONTAINER_MP4:
			p.ServedHeaders = contentFeatures(sinks[mediav1.Container_CONTAINER_MP4], false)
		}
	}
}

func contentFeatures(entry sinkEntry, timeSeek bool) map[string]string {
	return map[string]string{"contentFeatures.dlna.org": streamFeatures(entry, timeSeek)}
}

// containers names each container the device accepts progressively, in preference order.
func containers(caps *mediav1.Capabilities) []string {
	var out []string
	for _, f := range caps.Formats {
		out = append(out, f.GetProgressive().GetContainer().String())
	}
	return slices.Compact(out)
}

// fallbackCaps provides one valid stream for renderers whose sink cannot be
// queried. It deliberately omits receiver-specific headers and captions.
func fallbackCaps() (*mediav1.Capabilities, map[mediav1.Container]sinkEntry) {
	const container = mediav1.Container_CONTAINER_MPEGTS
	return &mediav1.Capabilities{
		Provenance: "DLNA compatibility fallback: MPEG-TS, H.264 and stereo AAC (receiver support unverified)",
		Formats: []*mediav1.FormatSupport{{
			Transport: &mediav1.FormatSupport_Progressive{Progressive: &mediav1.ProgressiveSupport{Container: mediav1.ProgressiveSupport_CONTAINER_MPEGTS}},
			Tracks: &mediav1.FormatSupport_Av{Av: &mediav1.AVSupport{
				Video: device.H264Support(),
				Audio: &mediav1.AudioSupport{Codec: mediav1.AudioCodec_AUDIO_CODEC_AAC, MaxChannels: 2},
			}},
		}},
	}, map[mediav1.Container]sinkEntry{container: {mime: device.MIME(container), features: "*"}}
}

// audioSupportFor builds the copy envelope for an audio codec.
func audioSupportFor(codec mediav1.AudioCodec) *mediav1.AudioSupport {
	switch codec {
	case mediav1.AudioCodec_AUDIO_CODEC_AAC, mediav1.AudioCodec_AUDIO_CODEC_PCM_S16LE:
		return &mediav1.AudioSupport{Codec: codec, MaxChannels: 2}
	}
	return &mediav1.AudioSupport{Codec: codec}
}

// parseSinkProtocolInfo maps a ConnectionManager Sink protocolInfo CSV into capabilities and the device's own entry per container.
func parseSinkProtocolInfo(sink string) (*mediav1.Capabilities, map[mediav1.Container]sinkEntry) {
	r := &mediav1.Capabilities{Provenance: "receiver ConnectionManager protocolInfo; video envelope uses conservative family defaults"}
	sinks := map[mediav1.Container]sinkEntry{}
	var captions []mediav1.CaptionFormat
	var unannounced []mediav1.Container
	sounds := map[mediav1.Container]sinkEntry{}
	playsPicture := false
	for row := range strings.SplitSeq(sink, ",") {
		info, ok := parseProtocolInfo(row)
		if !ok {
			continue
		}
		entry := info.entry
		// Even a video castor cannot send says the device is a TV, not a speaker.
		playsPicture = playsPicture || entry.kind() == "video"
		if info.protocol != "http-get" {
			continue
		}
		mime, pn := strings.ToLower(entry.mime), strings.ToUpper(entry.features)
		profile, profiled := entry.profile()
		switch mime {
		case "application/x-subrip", "text/srt":
			captions = append(captions, mediav1.CaptionFormat_CAPTION_FORMAT_SRT)
		case "text/vtt":
			captions = append(captions, mediav1.CaptionFormat_CAPTION_FORMAT_VTT)
		}
		ct, cok := containerFromMIME(mime)
		if entry.kind() == "audio" {
			if cok {
				sounds[ct] = entry.sharing(sounds[ct])
			}
			continue
		}
		// A 192-byte MPEG-TS row says what the device decodes, never how to announce castor's 188-byte packets.
		timestamped := ct == mediav1.Container_CONTAINER_MPEGTS && profiled && timestampedProfile(profile)
		video := videoFromProfile(mime, pn)
		audios := audioFromProfile(mime, pn)
		if video == nil && mime == device.MIME(ct) && !profiled {
			// A container named by its contract MIME and no profile plays the family default.
			video, audios = device.H264Support(), []mediav1.AudioCodec{mediav1.AudioCodec_AUDIO_CODEC_AAC}
		}
		// A separate audio-only profile says nothing about this video container.
		if !cok || video == nil || len(audios) == 0 {
			continue
		}
		if h264 := video.GetH264(); h264 != nil && strings.Contains(pn, "_BL_") {
			h264.Profiles = []mediav1.H264Support_Profile{mediav1.H264Support_PROFILE_BASELINE, mediav1.H264Support_PROFILE_CONSTRAINED_BASELINE}
		}
		if h264 := video.GetH264(); h264 != nil && strings.Contains(pn, "_MP_") {
			h264.Profiles = []mediav1.H264Support_Profile{mediav1.H264Support_PROFILE_MAIN}
		}
		if hevc := video.GetHevc(); hevc != nil && strings.Contains(pn, "_MP_") {
			hevc.Profiles = []mediav1.HEVCSupport_Profile{mediav1.HEVCSupport_PROFILE_MAIN}
		}
		progressive := mediav1.ProgressiveSupport_CONTAINER_MP4
		if ct == mediav1.Container_CONTAINER_MPEGTS {
			progressive = mediav1.ProgressiveSupport_CONTAINER_MPEGTS
		}
		var row []*mediav1.FormatSupport
		for _, a := range audios {
			row = append(row, &mediav1.FormatSupport{Transport: &mediav1.FormatSupport_Progressive{Progressive: &mediav1.ProgressiveSupport{Container: progressive}}, Tracks: &mediav1.FormatSupport_Av{Av: &mediav1.AVSupport{Video: video, Audio: audioSupportFor(a)}}})
		}
		alternative := slices.ContainsFunc(r.Formats, func(existing *mediav1.FormatSupport) bool {
			return existing.GetProgressive().GetContainer() == progressive && !slices.ContainsFunc(row, func(f *mediav1.FormatSupport) bool { return proto.Equal(existing, f) })
		})
		for _, format := range row {
			if !slices.ContainsFunc(r.Formats, func(existing *mediav1.FormatSupport) bool { return proto.Equal(existing, format) }) {
				r.Formats = append(r.Formats, format)
			}
		}
		switch {
		case alternative || sinks[ct].features == "*":
			// The play contract names a container, not a DLNA profile. With another row's
			// alternatives, omit the profile rather than advertise one not selected.
			sinks[ct] = sinkEntry{mime: device.MIME(ct), features: "*"}
		case timestamped:
			unannounced = append(unannounced, ct)
		default:
			sinks[ct] = entry
		}
	}
	if !playsPicture {
		return speakerCapabilities(sounds), sounds
	}
	// A container only 192-byte rows name is announced by its contract MIME alone.
	for _, ct := range unannounced {
		if _, ok := sinks[ct]; !ok {
			sinks[ct] = sinkEntry{mime: device.MIME(ct), features: "*"}
		}
	}
	// Prefer MPEG-TS, then MP4, keeping each receiver-advertised tuple intact.
	slices.SortStableFunc(r.Formats, func(a, b *mediav1.FormatSupport) int {
		return cmp.Compare(b.GetProgressive().GetContainer(), a.GetProgressive().GetContainer())
	})
	for _, f := range r.Formats {
		f.Captions = slices.Clone(captions)
	}
	return r, sinks
}

// videoFromProfile reads the DLNA.ORG_PN token (already upper-cased), failing that the MIME type.
func videoFromProfile(mime, pn string) *mediav1.VideoSupport {
	switch {
	case strings.Contains(pn, "HEVC") || strings.Contains(pn, "H265") || strings.Contains(mime, "hevc") || strings.Contains(mime, "h265"):
		return &mediav1.VideoSupport{Codec: &mediav1.VideoSupport_Hevc{Hevc: &mediav1.HEVCSupport{
			Profiles:  []mediav1.HEVCSupport_Profile{mediav1.HEVCSupport_PROFILE_MAIN, mediav1.HEVCSupport_PROFILE_MAIN_10},
			BitDepths: []uint32{8, 10},
		}}}
	case strings.Contains(pn, "AVC") || strings.Contains(pn, "H264") || strings.Contains(mime, "avc") || strings.Contains(mime, "h264"):
		return device.H264Support()
	}
	return nil
}

// audioFromProfile is the sound a DLNA.ORG_PN token (already upper-cased) or failing that the MIME type admits, nil for none.
func audioFromProfile(mime, pn string) []mediav1.AudioCodec {
	switch {
	case strings.Contains(pn, "EAC3") || strings.Contains(mime, "eac3") || strings.Contains(mime, "dd+"):
		return []mediav1.AudioCodec{mediav1.AudioCodec_AUDIO_CODEC_EAC3}
	case strings.Contains(pn, "AC3") || strings.Contains(mime, "ac3") || strings.Contains(mime, "dolby.dd"):
		return []mediav1.AudioCodec{mediav1.AudioCodec_AUDIO_CODEC_AC3}
	case strings.Contains(pn, "AAC") || strings.Contains(mime, "aac") || mime == "audio/mp4":
		return []mediav1.AudioCodec{mediav1.AudioCodec_AUDIO_CODEC_AAC}
	case strings.Contains(pn, "_TS_NA"):
		// SCTE's profiles name no sound: they admit AC-3, E-AC-3, HE-AAC v2 or MPEG-1 Layer II.
		return []mediav1.AudioCodec{mediav1.AudioCodec_AUDIO_CODEC_AC3, mediav1.AudioCodec_AUDIO_CODEC_EAC3, mediav1.AudioCodec_AUDIO_CODEC_AAC}
	}
	return nil
}

// timestampedProfile is whether an MPEG-TS profile names 192-byte packets, as all but the _ISO profiles do.
func timestampedProfile(profile string) bool {
	return !strings.HasSuffix(strings.ToUpper(profile), "_ISO")
}

// containerFromMIME reads the MIME spellings renderers give the containers castor serves.
func containerFromMIME(mime string) (mediav1.Container, bool) {
	switch mime {
	case "video/mp2t", "video/vnd.dlna.mpeg-tts", "video/x-mpegts":
		return mediav1.Container_CONTAINER_MPEGTS, true
	case "video/mp4":
		return mediav1.Container_CONTAINER_MP4, true
	case "audio/aac", "audio/x-aac", "audio/aacp", "audio/adts", "audio/vnd.dlna.adts":
		return mediav1.Container_CONTAINER_ADTS, true
	case "audio/wav", "audio/x-wav", "audio/wave", "audio/vnd.wave":
		return mediav1.Container_CONTAINER_WAV, true
	}
	return mediav1.Container_CONTAINER_UNSPECIFIED, false
}
