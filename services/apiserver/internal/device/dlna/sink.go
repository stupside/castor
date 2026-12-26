package dlna

import "strings"

// sinkEntry is how the device itself names a container it accepts: the MIME and fourth field of its sink protocolInfo.
type sinkEntry struct {
	mime     string
	features string
}

// kind is the top-level type of the entry's MIME, such as video or audio.
func (e sinkEntry) kind() string {
	kind, _, _ := strings.Cut(strings.ToLower(e.mime), "/")
	return kind
}

const profileParam = "DLNA.ORG_PN"

// profile is the DLNA media profile the entry names, if it names one.
func (e sinkEntry) profile() (string, bool) {
	for param := range strings.SplitSeq(e.features, ";") {
		if name, value, found := strings.Cut(param, "="); found && strings.EqualFold(strings.TrimSpace(name), profileParam) {
			return strings.TrimSpace(value), true
		}
	}
	return "", false
}

// sharing is known, the entry named first for the same container, less its profile where the two disagree on it.
func (e sinkEntry) sharing(known sinkEntry) sinkEntry {
	if known == (sinkEntry{}) {
		return e
	}
	first, profiled := known.profile()
	if other, ok := e.profile(); profiled && ok && !strings.EqualFold(first, other) {
		known.features = "*"
	}
	return known
}

// protocolInfo is one row of a ConnectionManager Sink, protocol:network:contentFormat:additionalInfo.
type protocolInfo struct {
	protocol string
	entry    sinkEntry
}

func parseProtocolInfo(row string) (protocolInfo, bool) {
	fields := strings.SplitN(strings.TrimSpace(row), ":", 4)
	if len(fields) != 4 {
		return protocolInfo{}, false
	}
	return protocolInfo{protocol: strings.ToLower(fields[0]), entry: sinkEntry{mime: fields[2], features: fields[3]}}, true
}
