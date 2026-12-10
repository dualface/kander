package menu

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
)

func isolateMenuAgentDirs(t *testing.T, shareDir string) {
	t.Helper()
	saved := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return []config.AgentDefinitionDir{{
			Source: config.AgentSourceGlobal,
			Root:   shareDir,
			Path:   filepath.Join(shareDir, config.AgentDefinitionsDirName),
		}}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = saved
		config.ReloadAgentDefinitions()
	})
}

func TestDoctorAgentDefinitionsInventory(t *testing.T) {
	share := t.TempDir()
	agentsDir := filepath.Join(share, config.AgentDefinitionsDirName)
	if err := os.MkdirAll(agentsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	isolateMenuAgentDirs(t, share)

	// No external files: healthy, zero lines.
	healthy := true
	lines := CaptureReport(func() { healthy = reportAgentDefinitions() })
	if !healthy || len(lines) != 0 {
		t.Fatalf("empty agents dir: healthy=%v lines=%+v", healthy, lines)
	}

	// Valid external agent + valid override of claude.
	custom := `{"schema_version":2,"name":"myplugin","display_name":"My Plugin","path":"myplugin","args":{"start":["--model","{model}"]},"session":{"mode":"none"}}`
	if err := os.WriteFile(filepath.Join(agentsDir, "myplugin.json"), []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}
	override := `{"schema_version":2,"name":"claude","display_name":"Claude Custom","path":"claude","args":{"start":["--model","{model}"]},"session":{"mode":"none"}}`
	if err := os.WriteFile(filepath.Join(agentsDir, "claude.json"), []byte(override), 0o600); err != nil {
		t.Fatal(err)
	}
	config.ReloadAgentDefinitions()

	lines = CaptureReport(func() { healthy = reportAgentDefinitions() })
	if !healthy {
		t.Fatalf("expected healthy for valid global definitions, lines=%+v", lines)
	}
	foundCustom, foundOverride, foundEmbeddedHint := false, false, false
	for _, line := range lines {
		if strings.Contains(line.Text, "My Plugin") && line.Level == LevelOK {
			foundCustom = true
		}
		if strings.Contains(line.Text, "Claude Custom") && line.Level == LevelOK {
			foundOverride = true
		}
		if strings.Contains(line.Text, "agents/claude.json") && line.Level == LevelInfo {
			foundEmbeddedHint = true
		}
	}
	if !foundCustom || !foundOverride || !foundEmbeddedHint {
		t.Fatalf("missing expected doctor lines: custom=%v override=%v hint=%v lines=%+v", foundCustom, foundOverride, foundEmbeddedHint, lines)
	}

	// Broken override makes doctor unhealthy while embedded claude stays active.
	if err := os.WriteFile(filepath.Join(agentsDir, "claude.json"), []byte(`{broken`), 0o600); err != nil {
		t.Fatal(err)
	}
	config.ReloadAgentDefinitions()

	lines = CaptureReport(func() { healthy = reportAgentDefinitions() })
	if healthy {
		t.Fatalf("expected unhealthy for broken claude.json, lines=%+v", lines)
	}
	if !config.HasAgent("claude") {
		t.Fatal("embedded claude fallback should remain active")
	}
}

func TestDoctorConfiguredAgentHelpers(t *testing.T) {
	share := t.TempDir()
	agentsDir := filepath.Join(share, config.AgentDefinitionsDirName)
	helperDir := filepath.Join(agentsDir, "helperagent")
	if err := os.MkdirAll(helperDir, 0o700); err != nil {
		t.Fatal(err)
	}
	isolateMenuAgentDirs(t, share)

	// Build a tiny helper executable inside helperDir.
	src := filepath.Join(t.TempDir(), "main.go")
	if err := os.WriteFile(src, []byte("package main\nfunc main(){}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	cmd := exec.Command("go", "build", "-o", filepath.Join(helperDir, "discover"+ext), src)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build helper: %v\n%s", err, out)
	}

	// Missing allocate helper + present discovery helper.
	defWithMissing := `{
  "schema_version": 2,
  "name": "helperagent",
  "path": "helperagent",
  "args": { "start": ["--model", "{model}"] },
  "session": {
    "mode": "discovered",
    "discovery": {
      "command": ["{def_dir}/helperagent/discover", "list"],
      "format": "lines"
    }
  }
}`
	if err := os.WriteFile(filepath.Join(agentsDir, "helperagent.json"), []byte(defWithMissing), 0o600); err != nil {
		t.Fatal(err)
	}
	missingAlloc := `{
  "schema_version": 2,
  "name": "missingalloc",
  "path": "missingalloc",
  "args": {
    "start": ["--session", "{session}"],
    "resume": ["--resume", "{session}"]
  },
  "session": {
    "mode": "allocated",
    "allocate": {
      "command": ["definitely-missing-alloc-helper-xyz"],
      "output": { "source": "stdout", "parse": "last_line" }
    }
  }
}`
	if err := os.WriteFile(filepath.Join(agentsDir, "missingalloc.json"), []byte(missingAlloc), 0o600); err != nil {
		t.Fatal(err)
	}
	config.ReloadAgentDefinitions()

	cfg := config.DefaultConfig()
	cfg.KanbanAgent = "helperagent"
	cfg.KanbanAgents = map[string]string{"large": "helperagent", "small": "helperagent"}

	healthy := false
	lines := CaptureReport(func() { healthy = reportConfiguredAgentHelpers(cfg) })
	if !healthy {
		t.Fatalf("expected healthy for present discovery helper, lines=%+v", lines)
	}

	cfg.KanbanAgents["small"] = "missingalloc"
	lines = CaptureReport(func() { healthy = reportConfiguredAgentHelpers(cfg) })
	if healthy {
		t.Fatalf("expected unhealthy for missing allocate helper, lines=%+v", lines)
	}
}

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

	preserveBoundLanguage(t)
	code, out, _ := commandtest.Capture(func() int { return commandtest.Run(NewDoctorCommand(), "--json") })
	if code != 1 {
		t.Fatalf("doctor --json with broken agent def exit=%d, want 1; out=%s", code, out)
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
