package dlna

import (
	"strings"

	mediav1 "github.com/stupside/castor/gen/castor/media/v1"
)

// soundContainers are the containers of sound alone castor makes, as the device names each to play it.
var soundContainers = map[mediav1.ProgressiveSupport_Container]mediav1.Container{
	mediav1.ProgressiveSupport_CONTAINER_ADTS: mediav1.Container_CONTAINER_ADTS,
	mediav1.ProgressiveSupport_CONTAINER_WAV:  mediav1.Container_CONTAINER_WAV,
}

// namesPicture is a sink with a video format, whether castor makes it or not.
func namesPicture(sink string) bool { return strings.Contains(strings.ToLower(sink), ":video/") }

// parseSoundSink is parseSinkProtocolInfo for a device that names no picture, as a speaker.
func parseSoundSink(sink string) (*mediav1.Capabilities, map[mediav1.Container]sinkEntry) {
	caps := &mediav1.Capabilities{Provenance: "receiver ConnectionManager protocolInfo: sound alone"}
	sinks := map[mediav1.Container]sinkEntry{}
	// ADTS first, since it takes the source's AAC as it is.
	for _, format := range []struct {
		container mediav1.ProgressiveSupport_Container
		codec     mediav1.AudioCodec
	}{
		{mediav1.ProgressiveSupport_CONTAINER_ADTS, mediav1.AudioCodec_AUDIO_CODEC_AAC},
		{mediav1.ProgressiveSupport_CONTAINER_WAV, mediav1.AudioCodec_AUDIO_CODEC_PCM_S16LE},
	} {
		entry, ok := soundEntry(sink, format.container)
		if !ok {
			continue
		}
		sinks[soundContainers[format.container]] = entry
		caps.Formats = append(caps.Formats, &mediav1.FormatSupport{
			Transport: &mediav1.FormatSupport_Progressive{Progressive: &mediav1.ProgressiveSupport{Container: format.container}},
			Tracks:    &mediav1.FormatSupport_Audio{Audio: audioSupportFor(format.codec)},
		})
	}
	return caps, sinks
}

// soundEntry is the first row of sink that names container.
func soundEntry(sink string, container mediav1.ProgressiveSupport_Container) (sinkEntry, bool) {
	for row := range strings.SplitSeq(sink, ",") {
		fields := strings.SplitN(strings.TrimSpace(row), ":", 4)
		if len(fields) == 4 && strings.EqualFold(fields[0], "http-get") && soundFromMIME(strings.ToLower(fields[2])) == container {
			return sinkEntry{mime: fields[2], features: fields[3]}, true
		}
	}
	return sinkEntry{}, false
}

// soundFromMIME reads the DLNA MIME spellings of the containers of sound alone castor makes.
func soundFromMIME(mime string) mediav1.ProgressiveSupport_Container {
	switch mime {
	case "audio/aac", "audio/x-aac", "audio/aacp", "audio/adts", "audio/vnd.dlna.adts":
		return mediav1.ProgressiveSupport_CONTAINER_ADTS
	case "audio/wav", "audio/x-wav", "audio/wave", "audio/vnd.wave":
		return mediav1.ProgressiveSupport_CONTAINER_WAV
	}
	return mediav1.ProgressiveSupport_CONTAINER_UNSPECIFIED
}
