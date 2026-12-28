package extract

import (
	"net/url"
	"regexp"
	"strings"

	castorv1 "github.com/stupside/castor/gen/castor/v1"
)

var attributeURI = regexp.MustCompile(`URI="([^"]*)"`)

func inspectHLS(body string, base *url.URL) document {
	var d document
	d.ladder = castorv1.Ladder_LADDER_SOLE
	for line := range strings.Lines(body) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#EXT-X-STREAM-INF:") || strings.HasPrefix(line, "#EXT-X-I-FRAME-STREAM-INF:") {
			d.ladder = castorv1.Ladder_LADDER_MULTIVARIANT
		}
		if line != "" && !strings.HasPrefix(line, "#") {
			d.addReference(line, base)
		}
		for _, m := range attributeURI.FindAllStringSubmatch(line, -1) {
			d.addReference(m[1], base)
		}
	}
	return d
}
