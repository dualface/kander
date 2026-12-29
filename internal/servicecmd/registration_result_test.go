package servicecmd

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/dualface/kander/v2/internal/svcinstall"
)

func TestRegistrationFailureReportsWrittenDefinition(t *testing.T) {
	for _, goos := range []string{"windows", "linux"} {
		t.Run(goos, func(t *testing.T) {
			h := newWorkerHost(t)
			denied := errors.New("denied")
			svcinstall.UseForTest(t, svcinstall.TestPlatform{GOOS: goos, Dir: h.unitDir, Temp: t.TempDir(), User: "alice", Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
				if name == "schtasks" {
					switch args[0] {
					case "/Create":
						return nil, denied
					case "/Query":
						if args[1] == "/TN" {
							return nil, os.ErrNotExist
						}
					}
					return nil, nil
				}
				if name == "systemctl" && len(args) > 1 && args[1] == "enable" {
					return nil, denied
				}
				return h.run(ctx, name, args...)
			}})
			r, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{})
			if !errors.Is(err, denied) || r.Changed != (goos == "linux") {
				t.Fatalf("changed=%v, err=%v", r.Changed, err)
			}
			if goos == "linux" {
				if _, err := os.Stat(r.Location); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
