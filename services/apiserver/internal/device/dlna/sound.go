package dlna

import mediav1 "github.com/stupside/castor/gen/castor/media/v1"

// speakerFormats are what castor makes for a device that plays sound alone, preferred first: AAC sources pass into ADTS unchanged.
var speakerFormats = []struct {
	container mediav1.Container
	served    mediav1.ProgressiveSupport_Container
	codec     mediav1.AudioCodec
}{
	{mediav1.Container_CONTAINER_ADTS, mediav1.ProgressiveSupport_CONTAINER_ADTS, mediav1.AudioCodec_AUDIO_CODEC_AAC},
	{mediav1.Container_CONTAINER_WAV, mediav1.ProgressiveSupport_CONTAINER_WAV, mediav1.AudioCodec_AUDIO_CODEC_PCM_S16LE},
}

// speakerCapabilities offers a speaker the sounds it named, each served as the MIME type it gave.
func speakerCapabilities(sounds map[mediav1.Container]sinkEntry) *mediav1.Capabilities {
	caps := &mediav1.Capabilities{Provenance: "receiver ConnectionManager protocolInfo: audio only"}
	for _, f := range speakerFormats {
		entry, ok := sounds[f.container]
		if !ok {
			continue
		}
		caps.Formats = append(caps.Formats, &mediav1.FormatSupport{
			Transport: &mediav1.FormatSupport_Progressive{Progressive: &mediav1.ProgressiveSupport{
				Container:     f.served,
				ServedHeaders: map[string]string{"Content-Type": entry.mime},
			}},
			Tracks: &mediav1.FormatSupport_Audio{Audio: audioSupportFor(f.codec)},
		})
	}
	return caps
}
