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

func TestAnUnknownActionIsAProblemAndARefusedPauseIsNot(t *testing.T) {
	for action, problems := range map[string]int{"Pause": 0, "SetPlayMode": 1} {
		t.Run(action, func(t *testing.T) {
			u := upnp{session: receiver.NewSession(t, receiver.Setup{}), refusesPause: true}
			req := httptest.NewRequest(
				http.MethodPost, "/control/avt", strings.NewReader(`<Envelope><Body/></Envelope>`),
			)
			req.Header.Set("SOAPACTION", avTransport+"#"+action)
			response := httptest.NewRecorder()
			u.control(response, req)
			if response.Code != http.StatusInternalServerError ||
				!strings.Contains(response.Body.String(), "<errorCode>401</errorCode>") {
				t.Errorf("answered HTTP %d %s, want UPnP fault 401", response.Code, response.Body)
			}
			if got, _ := u.session.Received(t, 0); len(got.Problems) != problems {
				t.Errorf("problems %v, want %d", got.Problems, problems)
			}
		})
	}
}
