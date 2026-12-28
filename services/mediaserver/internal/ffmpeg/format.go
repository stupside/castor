package ffmpeg

// The names ffmpeg muxes and demuxes a container under (-f), and ffprobe reports it by.
const (
	FormatMPEGTS = "mpegts"
	FormatMP4    = "mp4"
	FormatHLS    = "hls"
	FormatDASH   = "dash"
	FormatADTS   = "adts"
	FormatWAV    = "wav"
)

// MPEGTSResetArgs flag an output's continuity counters as restarting, so a reader drops nothing as corrupt.
var MPEGTSResetArgs = []string{"-mpegts_flags", "+initial_discontinuity", "-muxdelay", "0", "-muxpreload", "0"}
