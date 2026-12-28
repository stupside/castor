package suite

import (
	"crypto/rand"
	"maps"
	"testing"

	"github.com/stupside/castor/e2e/settings"
	"github.com/stupside/castor/e2e/strategy"
	"github.com/stupside/castor/internal/transport"
)

// An installation uses the same binary and configuration carrier for every process in a cast.
type installation struct {
	binary
	carrier settings.Carrier
}

func (i installation) launch(t *testing.T, doc map[string]any) settings.Launch {
	t.Helper()
	launch, err := i.carrier.Carry(t, doc)
	if err != nil {
		t.Fatal(err)
	}
	return launch
}

// A topology starts any external services and configures the client command.
type topology interface {
	strategy.Named
	// Launch also says where castor's API is served, nowhere while the command keeps it to itself.
	Launch(t *testing.T, app installation, doc map[string]any) (settings.Launch, transport.Endpoint)
}

// embedded is castor as most users run it: one command, all three services inside it.
type embedded struct{}

func (embedded) Name() string { return "embedded" }

func (embedded) Launch(t *testing.T, app installation, doc map[string]any) (settings.Launch, transport.Endpoint) {
	return app.launch(t, doc), transport.Endpoint{}
}

// split runs all three services in separate processes, with independent tokens, and castor as their client.
type split struct{}

func (split) Name() string { return "split" }

func (split) Launch(t *testing.T, app installation, doc map[string]any) (settings.Launch, transport.Endpoint) {
	media := app.serve(t, doc, "media", nil)
	scraping := app.serve(t, doc, "scraping", nil)
	api := app.serve(t, doc, "api", map[string]any{"media": connection(media), "scraping": connection(scraping)})
	return app.launch(t, with(t, doc, map[string]any{"servers": map[string]any{"api": connection(api)}})), api
}

// connection is how a client's config names a service.
func connection(service transport.Endpoint) map[string]any {
	return map[string]any{"url": service.URL, "token": service.Token}
}

// serve starts one service and returns the endpoint and token its clients need.
func (i installation) serve(t *testing.T, doc map[string]any, name string, peers map[string]any) transport.Endpoint {
	t.Helper()
	token := rand.Text()
	// Let each process bind a free port, even when cases run in parallel.
	servers := map[string]any{name: map[string]any{"listen": ":0", "token": token}}
	maps.Copy(servers, peers)
	s := i.start(t, with(t, doc, map[string]any{"servers": servers}), name+"-server")
	return transport.Endpoint{URL: s.ready(t, token), Token: token}
}
