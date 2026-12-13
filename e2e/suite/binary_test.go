package suite

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stupside/castor/e2e/settings"
)

// binary is castor as a user runs it, one process per cast so no case shares its state with another.
type binary string

func (b binary) Cast(ctx context.Context, launch settings.Launch, args []string) ([]byte, error) {
	var out bytes.Buffer
	cmd := b.command(ctx, launch, args, &out)
	err := cmd.Run()
	if cmd.Process != nil {
		killGroup(cmd)
	}
	return out.Bytes(), err
}

// command runs b in a process group of its own, so the browsers and encoders it starts die with it when ctx ends.
func (b binary) command(ctx context.Context, launch settings.Launch, args []string, out io.Writer) *exec.Cmd {
	// --debug brings the engine's lines back through the watch, so a failing case shows why.
	cmd := exec.CommandContext(ctx, string(b), slices.Concat([]string{"--debug"}, launch.Flags, args)...)
	// Personal endpoints, tokens and media settings must never escape into a fixture's cast.
	env := slices.DeleteFunc(os.Environ(), func(value string) bool {
		return strings.HasPrefix(value, "CASTOR_")
	})
	cmd.Dir, cmd.Env = launch.Dir, append(env, launch.Env...)
	cmd.Stdout, cmd.Stderr = out, out
	// Grandchildren holding the output pipe open must not keep Wait from returning.
	cmd.WaitDelay = 5 * time.Second
	grouped(cmd)
	cmd.Cancel = func() error {
		killGroup(cmd)
		return nil
	}
	return cmd
}

// buildCastor builds one binary for the real casts. Its directory lives until
// the parent test and all parallel topology subtests have finished.
func buildCastor(t *testing.T) binary {
	t.Helper()
	path := filepath.Join(t.TempDir(), "castor")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", path, "github.com/stupside/castor/cmd/castor")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building castor: %v\n%s", err, out)
	}
	return binary(path)
}
