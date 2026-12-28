//go:build unix

package process

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/urfave/cli/v3"
)

const hangupChild = "CASTOR_TEST_HANGUP_CHILD"

func TestAHangupLetsTheCommandCleanUp(t *testing.T) {
	if os.Getenv(hangupChild) != "" {
		os.Args = []string{"castor"}
		Run(&cli.Command{Name: "castor", Action: func(ctx context.Context, _ *cli.Command) error {
			fmt.Println("started")
			select {
			case <-ctx.Done():
				fmt.Println("asked to stop")
			case <-time.After(time.Second):
				fmt.Println("left running")
			}
			// Outlives the second hangup a closing terminal sends.
			time.Sleep(time.Second)
			fmt.Println("cleaned up")
			return ctx.Err()
		}}, func(*cli.Command) bool { return false })
		return
	}
	for name, tc := range map[string]struct{ launcher, want string }{
		"terminal": {`exec "$0" "$@"`, "asked to stop"},
		"nohup":    {`trap '' HUP; exec "$0" "$@"`, "left running"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			child := exec.CommandContext(
				t.Context(), "sh", "-c", tc.launcher, os.Args[0], "-test.run=^TestAHangupLetsTheCommandCleanUp$",
			)
			child.Env = append(os.Environ(), hangupChild+"=1")
			out, err := child.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			var said []string
			for lines := bufio.NewScanner(out); lines.Scan(); {
				said = append(said, lines.Text())
				if len(said) <= 2 {
					if err := child.Process.Signal(syscall.SIGHUP); err != nil {
						t.Error(err)
					}
				}
			}
			if err := child.Wait(); err != nil {
				t.Errorf("the hangup killed the command: %v", err)
			}
			if got, want := strings.Join(
				said[:min(3, len(said))], ", ",
			), "started, "+tc.want+", cleaned up"; got != want {
				t.Errorf("the command said %q, want %q", got, want)
			}
		})
	}
}
