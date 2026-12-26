package commands

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/server"
)

func TestServerStartInjectsStandaloneHooksPolicy(t *testing.T) {
	t.Setenv("KANDER_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	dataDir := t.TempDir()

	var (
		called bool
		gotOpt server.Options
	)
	cmd := NewServerCommand(func(_ context.Context, opts server.Options, _ string) error {
		called = true
		gotOpt = opts
		return nil
	})
	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(cmd, "start", "--foreground", "--data", dataDir, "--listen", "127.0.0.1:0")
	})
	if code != 0 {
		t.Fatalf("server start --foreground exited %d: stdout=%s stderr=%s", code, stdout, stderr)
	}
	if !called {
		t.Fatal("expected runForeground to be called")
	}
	want := server.ServerHooksPolicy{
		Enabled:                    true,
		AllowExecHooks:             true,
		AllowPrivateWebhookTargets: true,
	}
	if gotOpt.HooksPolicy != want {
		t.Fatalf("HooksPolicy = %+v, want %+v", gotOpt.HooksPolicy, want)
	}
}
