// Package suite is the e2e framework's composition root, the only place strategies are listed, and runs every case in cases/:
// an origin streams the case's spec, castor casts it to a fake receiver on the device's own protocol, and the judge holds
// what was played to the case. Nothing here imports castor; its binary is the only boundary crossed.
package suite

import (
	"cmp"
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sync/semaphore"

	"github.com/stupside/castor/e2e/judge"
	"github.com/stupside/castor/e2e/origin"
	"github.com/stupside/castor/e2e/receiver"
)

func TestEveryCaseCastsWhatItsReceiverCanPlay(t *testing.T) {
	tools := findTools(t)
	files := caseFiles(t)
	castor := buildCastor(t)

	for _, file := range files {
		t.Run(strings.TrimSuffix(filepath.Base(file), ".yaml"), func(t *testing.T) {
			t.Parallel()
			s := read(t, file)
			layouts, err := s.layouts()
			if err != nil {
				t.Fatalf("%s: %v", file, err)
			}
			for _, layout := range layouts {
				t.Run(layout.Name(), func(t *testing.T) {
					t.Parallel()
					// Each cast binds its own strategies, since an origin's behaviours and a device keep state.
					p, err := s.resolve()
					if err != nil {
						t.Fatalf("%s: %v", file, err)
					}
					cast(t, castor, tools, p, layout)
				})
			}
		})
	}
}

const (
	// castTimeout bounds one cast, well past the longest verdict castor waits for (two stall windows).
	castTimeout = 8 * time.Minute
	// handOff is how long a hand-off already on the wire may take to be read once castor has exited.
	handOff = time.Second
)

// A cast runs several processes. Bound the total independently of -parallel.
var casting = semaphore.NewWeighted(int64(max(1, runtime.GOMAXPROCS(0)/2)))

func cast(t *testing.T, castor binary, tools receiver.Tools, p plan, layout topology) {
	if err := casting.Acquire(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	defer casting.Release(1)

	src := origin.Start(t, tools.FFmpeg, p.stream, p.behaviours)
	session := receiver.NewSession(t, receiver.Setup{
		Tools:   tools,
		Players: players,
		Viewer:  p.viewer,
		Live:    !src.LiveSince.IsZero(),
	})
	endpoint, err := p.device.Start(t, session)
	if err != nil {
		t.Fatal(err)
	}
	invocation := p.command.Invoke(t, src)
	doc := configDoc(t, p.castor, invocation.Config, p.device.Type(), endpoint.Host)

	ctx, cancel := context.WithTimeout(t.Context(), castTimeout)
	defer cancel()
	launch, api := layout.Launch(t, installation{binary: castor, carrier: p.carrier}, doc)
	driven := make(chan error, 1)
	if remote, ok := p.viewer.(receiver.Remote); ok {
		if api.URL == "" {
			t.Fatalf("viewer %s drives castor's API, which topology %s does not serve", remote.Name(), layout.Name())
		}
		go func() { driven <- remote.Drive(ctx, session, api) }()
	} else {
		close(driven)
	}
	out, castErr := castor.Cast(ctx, launch, invocation.Args)
	// Read now: waiting on the receiver below can outlast the deadline castor itself met.
	exited, killed := time.Now(), ctx.Err() != nil
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("castor's output:\n%s", out)
		}
	})

	got, handed := session.Received(t, handOff)
	// Ended first, so a command castor never answered fails the case rather than hold it.
	cancel()
	if err := <-driven; err != nil {
		t.Errorf("driving the cast through castor's API: %v", err)
	}
	e := judge.Evidence{
		Origin: src, Endpoint: endpoint, Viewer: p.viewer, Received: got, Handed: handed,
		CastErr: castErr, Exited: exited, Killed: killed, Ceiling: p.ceiling,
	}
	played := got.Played
	t.Logf("castor exited %v; handed %q (%s): %s %dp %d-bit %s, %s %dch, %v",
		castErr, got.URL, got.ContentType, played.Video, played.Height, played.Depth,
		cmp.Or(played.Transfer, "untagged"),
		played.Audio, played.Channels, played.Duration)
	if !src.LiveSince.IsZero() && !p.viewer.WillStop() && handed {
		t.Logf(
			"live source from %v to %v, largest step %v", played.Source.First, played.Source.Last,
			played.Source.MaxStep,
		)
	}

	for _, check := range slices.Concat([]judge.Check{p.outcome}, p.checks, invocation.Checks) {
		for _, failure := range check.Judge(e) {
			t.Errorf("%s: %s", check.Name(), failure)
		}
	}
}

func findTools(t *testing.T) receiver.Tools {
	t.Helper()
	if testing.Short() {
		t.Skip("every case casts in real time; skipped in -short mode")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatalf("this suite drives real ffmpeg: %v", err)
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Fatalf("this suite drives real ffprobe: %v", err)
	}
	return receiver.Tools{FFmpeg: ffmpeg, FFprobe: ffprobe}
}
