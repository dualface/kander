package remote

import (
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/process"
)

// A worker started at a handover gets the environment of its predecessor's process, never the
// base environment the predecessor resolved: it resolves on its own.
func TestStartedWorkerEnvironmentIsNotTheBaseEnvironment(t *testing.T) {
	process.SetBaseEnvironment([]string{"PATH=/login/bin", "KANDER_UNIQUE_LOGIN_VALUE=login"})
	t.Cleanup(func() { process.SetBaseEnvironment(nil) })
	for _, entry := range workerCommand(t.TempDir(), "/kander").Env {
		if strings.HasPrefix(entry, "KANDER_UNIQUE_LOGIN_VALUE=") || entry == "PATH=/login/bin" {
			t.Fatalf("%s reached the successor", entry)
		}
	}
}
