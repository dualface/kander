package menu

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/install"
)

func TestReportHookDefinitionsHealthyAndH4Warning(t *testing.T) {
	userDir := t.TempDir()
	dataDir := t.TempDir()
	clientHome := t.TempDir()
	t.Setenv("KANDER_CLIENT_HOME", clientHome)

	hookJSON := `{
  "schema_version": 1,
  "name": "notify",
  "mode": "exec",
  "match": {"events": ["task.moved"]},
  "exec": {"command": ["/bin/sh", "-c", "true"]}
}`
	if err := os.WriteFile(filepath.Join(userDir, "notify.json"), []byte(hookJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	prevUser := doctorUserHooksDir
	prevData := doctorServerDataDir
	prevWorker := doctorWorkerServiceActive
	prevPolicy := doctorHostInstallPolicy
	t.Cleanup(func() {
		doctorUserHooksDir = prevUser
		doctorServerDataDir = prevData
		doctorWorkerServiceActive = prevWorker
		doctorHostInstallPolicy = prevPolicy
	})

	doctorUserHooksDir = func() (string, error) { return userDir, nil }
	doctorServerDataDir = func() (string, error) { return dataDir, nil }
	doctorWorkerServiceActive = func(context.Context, string) (bool, error) { return false, nil }
	doctorHostInstallPolicy = func() install.HostInstallPolicy { return install.HostInstallPolicy{} }

	var healthy bool
	lines := CaptureReport(func() {
		healthy = reportHookDefinitions()
	})
	if !healthy {
		t.Fatalf("expected healthy=true for valid hook with H4 warning, got false; lines=%+v", lines)
	}
	foundLoaded := false
	foundH4 := false
	for _, line := range lines {
		if line.Level == LevelOK && strings.Contains(line.Text, userDir) {
			foundLoaded = true
		}
		if line.Level == LevelWarning && strings.Contains(line.Text, "kander service install worker") {
			foundH4 = true
		}
	}
	if !foundLoaded || !foundH4 {
		t.Fatalf("expected loaded=%v and H4 warning=%v; lines=%+v", foundLoaded, foundH4, lines)
	}

	doctorHostInstallPolicy = func() install.HostInstallPolicy {
		return install.HostInstallPolicy{NoWorkerService: true}
	}
	linesNoWorker := CaptureReport(func() {
		healthy = reportHookDefinitions()
	})
	for _, line := range linesNoWorker {
		if strings.Contains(line.Text, "kander service install worker") {
			t.Fatalf("unexpected H4 warning when NoWorkerService=true: %+v", linesNoWorker)
		}
	}

	doctorHostInstallPolicy = func() install.HostInstallPolicy { return install.HostInstallPolicy{} }
	doctorWorkerServiceActive = func(context.Context, string) (bool, error) { return true, nil }
	linesManaged := CaptureReport(func() {
		healthy = reportHookDefinitions()
	})
	for _, line := range linesManaged {
		if strings.Contains(line.Text, "kander service install worker") {
			t.Fatalf("unexpected H4 warning when worker service is managed: %+v", linesManaged)
		}
	}
}

func TestReportHookDefinitionsInvalidMarksUnhealthy(t *testing.T) {
	userDir := t.TempDir()
	dataDir := t.TempDir()
	serverHooks := filepath.Join(dataDir, "hooks")
	if err := os.MkdirAll(serverHooks, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "broken.json"), []byte(`{"schema_version":1,"name":"broken"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(serverHooks, "bad-server.json"), []byte(`not-json`), 0o600); err != nil {
		t.Fatal(err)
	}

	prevUser := doctorUserHooksDir
	prevData := doctorServerDataDir
	prevPolicy := doctorHostInstallPolicy
	t.Cleanup(func() {
		doctorUserHooksDir = prevUser
		doctorServerDataDir = prevData
		doctorHostInstallPolicy = prevPolicy
	})
	doctorUserHooksDir = func() (string, error) { return userDir, nil }
	doctorServerDataDir = func() (string, error) { return dataDir, nil }
	doctorHostInstallPolicy = func() install.HostInstallPolicy {
		return install.HostInstallPolicy{NoWorkerService: true}
	}

	var healthy bool
	lines := CaptureReport(func() {
		healthy = reportHookDefinitions()
	})
	if healthy {
		t.Fatalf("expected healthy=false for invalid hooks; lines=%+v", lines)
	}
	warnCount := 0
	for _, line := range lines {
		if line.Level == LevelWarning {
			warnCount++
		}
	}
	if warnCount < 2 {
		t.Fatalf("expected at least 2 warning lines, got %d: %+v", warnCount, lines)
	}
}
