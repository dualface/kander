//go:build unix

package menu

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

// kander config --json shows agents.claude.executor_code_mode whether the file
// sets it or not.
func TestConfigJSONShowsExecutorCodeMode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		agents map[string]any
		want   bool
	}{
		{"missing", nil, false},
		{"on", map[string]any{"claude": map[string]any{"executor_code_mode": true}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			payload := map[string]any{"language": "en"}
			if tc.agents != nil {
				payload["agents"] = tc.agents
			}
			h.writeConfig(defaultPayload(payload))
			code, out, errOut := h.run("config", "--json")
			if code != 0 {
				t.Fatalf("config --json=%d %s", code, errOut)
			}
			var result struct {
				Agents map[string]map[string]any `json:"agents"`
			}
			if err := json.Unmarshal([]byte(out), &result); err != nil {
				t.Fatal(err)
			}
			if got, ok := result.Agents["claude"]["executor_code_mode"]; !ok || got != tc.want {
				t.Fatalf("agents=%v", result.Agents)
			}
		})
	}
}

func TestDoctorWarnsAboutOverlayAndMisplacedExecutorCodeMode(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en",
		"agents": map[string]any{"codex": map[string]any{"executor_code_mode": true}}}))
	work := t.TempDir()
	t.Chdir(work)
	overlay := filepath.Join(work, config.OverlayFilename)
	if err := os.WriteFile(overlay, []byte(`{"agents":{"claude":{"executor_code_mode":true}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	lines := CaptureReport(func() {
		printDoctorWithTools(TerminalTools{}, false)
	})
	var overlayWarned, misplacedWarned bool
	for _, line := range lines {
		if line.Level != LevelWarning {
			continue
		}
		overlayWarned = overlayWarned || strings.Contains(line.Text, "agents.claude.executor_code_mode") && strings.Contains(line.Text, config.OverlayFilename)
		misplacedWarned = misplacedWarned || strings.Contains(line.Text, "agents.codex.executor_code_mode")
	}
	if !overlayWarned || !misplacedWarned {
		t.Fatalf("overlay=%t misplaced=%t: %+v", overlayWarned, misplacedWarned, lines)
	}
}
