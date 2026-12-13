package suite

import (
	"crypto/rand"
	"maps"
	"testing"

	"github.com/stupside/castor/e2e/settings"
	"github.com/stupside/castor/e2e/strategy"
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
	Launch(t *testing.T, app installation, doc map[string]any) settings.Launch
}

// embedded is castor as most users run it: one command, all three services inside it.
type embedded struct{}

func (embedded) Name() string { return "embedded" }

func (embedded) Launch(t *testing.T, app installation, doc map[string]any) settings.Launch {
	return app.launch(t, doc)
}

// split runs all three services in separate processes, with independent tokens, and castor as their client.
type split struct{}

func (split) Name() string { return "split" }

func (split) Launch(t *testing.T, app installation, doc map[string]any) settings.Launch {
	media := app.serve(t, doc, "media", nil)
	scraping := app.serve(t, doc, "scraping", nil)
	api := app.serve(t, doc, "api", map[string]any{"media": media, "scraping": scraping})
	return app.launch(t, with(t, doc, map[string]any{"servers": map[string]any{"api": api}}))
}

// serve starts one service and returns the endpoint and token its clients need.
func (i installation) serve(t *testing.T, doc map[string]any, name string, peers map[string]any) map[string]any {
	t.Helper()
	token := rand.Text()
	// Let each process bind a free port, even when cases run in parallel.
	servers := map[string]any{name: map[string]any{"listen": ":0", "token": token}}
	maps.Copy(servers, peers)
	s := i.start(t, with(t, doc, map[string]any{"servers": servers}), name+"-server")
	return map[string]any{"url": s.ready(t, token), "token": token}
}
