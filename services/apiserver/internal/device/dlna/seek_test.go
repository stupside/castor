package dlna

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestASeekCountsFromTheStartOfTheStream(t *testing.T) {
	for at, want := range map[time.Duration]string{0: "0:00:00", 90*time.Minute + 5*time.Second + 900*time.Millisecond: "1:30:05"} {
		s := renderer(func(string) string { return "" })
		client := &s.transport.SOAPClient.HTTPClient
		answers := client.Transport
		var sent string
		client.Transport = actionTransport(func(r *http.Request) (*http.Response, error) {
			body, _ := io.ReadAll(r.Body)
			sent = string(body)
			return answers.RoundTrip(r)
		})
		if err := s.Seek(t.Context(), at); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(sent, "<Unit>REL_TIME</Unit>") || !strings.Contains(sent, "<Target>"+want+"</Target>") {
			t.Errorf("a seek to %v sent %s, want REL_TIME %s", at, sent, want)
		}
	}
}
