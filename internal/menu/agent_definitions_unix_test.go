//go:build unix

package menu

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
)

func TestDoctorJSONReportsInvalidAgentDefinition(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	stubKanderInventory(t, []install.PathKanderBinary{{Path: "/usr/local/bin/kander", Version: "dev"}})

	share := t.TempDir()
	agentsDir := filepath.Join(share, config.AgentDefinitionsDirName)
	if err := os.MkdirAll(agentsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentsDir, "claude.json"), []byte(`{invalid`), 0o600); err != nil {
		t.Fatal(err)
	}
	isolateMenuAgentDirs(t, share)

	// Exercise the diagnostic once Doctor can run without unrelated prompts.
	oldConfirmations := confirmationsOf
	confirmationsOf = func(TerminalTools, []install.PathKanderBinary) []string { return nil }
	t.Cleanup(func() { confirmationsOf = oldConfirmations })

	preserveBoundLanguage(t)
	code, out, stderr := commandtest.Capture(func() int { return commandtest.Run(NewDoctorCommand(), "--json") })
	if code != 1 {
		t.Fatalf("doctor --json with broken agent def exit=%d, want 1; stdout=%s stderr=%s", code, out, stderr)
	}
	var payload struct {
		Healthy bool `json:"healthy"`
		Lines   []struct {
			Level   string `json:"level"`
			Message string `json:"message"`
		} `json:"lines"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("unmarshal doctor --json: %v\n%s", err, out)
	}
	if payload.Healthy {
		t.Fatalf("expected doctor healthy=false: %s", out)
	}
	found := false
	for _, line := range payload.Lines {
		if strings.Contains(line.Message, "claude.json") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected claude.json diagnostic in doctor --json output: %s", out)
	}
}
