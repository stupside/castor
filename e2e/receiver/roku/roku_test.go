package roku

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stupside/castor/e2e/receiver"
)

func TestARequestTheRokuDoesNotServeIsAProblem(t *testing.T) {
	s := receiver.NewSession(t, receiver.Setup{})
	ecp := (&device{}).ecp(s)
	for path, code := range map[string]int{
		"/query/active-app":  http.StatusOK,
		"/query/tv-channels": http.StatusNotFound,
	} {
		response := httptest.NewRecorder()
		ecp.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != code {
			t.Errorf("GET %s answered HTTP %d, want %d", path, response.Code, code)
		}
	}
	if got, _ := s.Received(t, 0); len(got.Problems) != 1 || !strings.Contains(got.Problems[0], "/query/tv-channels") {
		t.Errorf("problems %v, want the one request it does not serve", got.Problems)
	}
}
