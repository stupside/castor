package dlna

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stupside/castor/e2e/receiver"
)

func TestMalformedSetURICannotReplaceTheCurrentStream(t *testing.T) {
	u := upnp{session: receiver.NewSession(t, receiver.Setup{}), uri: "current"}
	req := httptest.NewRequest(http.MethodPost, "/control/avt", strings.NewReader(
		`<Envelope><Body><SetAVTransportURI><CurrentURI>partial</CurrentURI>`))
	req.Header.Set("SOAPACTION", avTransport+"#SetAVTransportURI")
	response := httptest.NewRecorder()
	u.control(response, req)
	if response.Code != http.StatusBadRequest || u.uri != "current" {
		t.Fatalf("malformed SOAP returned HTTP %d and left URI %q", response.Code, u.uri)
	}
}
