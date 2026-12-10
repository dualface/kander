//go:build unix

package menu

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func TestDoctorAndPanelProbeAgentOverride(t *testing.T) {
	h := newHarness(t)
	path := filepath.Join(h.fakeBin, "renamed-agent")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho renamed-version\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", h.fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// Write into the harness's global agents directory so both in-process probes
	// and the subprocess `kander doctor` load the same definitions.
	globalPaths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	agentsDir := filepath.Join(globalPaths.ShareDir, config.AgentDefinitionsDirName)
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, doc := range map[string]map[string]any{
		"codex": {
			"schema_version": 2,
			"name":           "codex",
			"display_name":   "Codex",
			"path":           path,
			"args":           map[string]any{"start": []string{}, "resume": []string{"resume", "{session}"}},
			"session":        map[string]any{"mode": "none"},
		},
		"helper": {
			"schema_version": 2,
			"name":           "helper",
			"path":           path,
			"args":           map[string]any{"start": []string{"--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
			"session":        map[string]any{"mode": "generated"},
		},
	} {
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(agentsDir, name+".json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(config.ReloadAgentDefinitions)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Launcher = "foreground"
	for _, scale := range config.TaskScales {
		for _, role := range config.ReviewRoles {
			cfg.Reviewers[scale][role] = "claude"
		}
	}
	states := findAgents(cfg)
	t.Setenv("PATH", h.fakeBin)
	states = findAgents(cfg)
	if reviewerUsable(states["codex"]) {
		t.Fatal("execution wrapper offered as reviewer")
	}
	if states["helper"].Review {
		t.Fatal("helper without review offered as reviewer")
	}
	if states["codex"].Path != path || states["helper"].Version != "renamed-version" {
		t.Fatal(states)
	}
	t.Setenv(config.EnvConfig, h.configPath)
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	_, out, diagnostic := h.run("doctor")
	out += diagnostic
	if !regexp.MustCompile(`Codex +renamed-version`).MatchString(out) || !regexp.MustCompile(`helper +renamed-version`).MatchString(out) {
		t.Fatalf("%s %s", out, diagnostic)
	}
}

// Each fake agent announces itself and then waits until all three have
// started, so only probes that overlap in time can report the version. The
// judgment is made from the start markers, not from the clock. The barrier
// gives up after 300 polls, which is about 3 seconds of nominal sleep, so a
// sequential findAgents normally fails with a readable value instead of the 5
// second probe timeout. Under heavy load the polls take longer than nominal: a
// late third probe can still end the barrier early, and the probe timeout can
// come first. PATH holds only the fake directory and the reviewer override
// variables are cleared, so the real agent CLIs of the machine are not probed:
// limiting PATH alone is not enough, because an absolute <NAME>_REVIEW_BIN does
// not consult PATH. The scripts call only shell builtins and /bin/sleep because
// they run with that PATH.
func TestFindAgentsProbesConcurrently(t *testing.T) {
	h := newHarness(t)
	t.Setenv("PATH", h.fakeBin)
	for _, name := range config.ExecutionAgents {
		t.Setenv(strings.ToUpper(name)+"_REVIEW_BIN", "")
	}
	started := filepath.Join(h.root, "probe-started")
	if err := os.MkdirAll(started, 0o755); err != nil {
		t.Fatal(err)
	}
	// The directory sits inside a single-quoted shell string, so escape any
	// quote that a custom TMPDIR may put in its path.
	quotedStarted := strings.ReplaceAll(started, "'", `'\''`)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Launcher = "foreground"
	for _, scale := range config.TaskScales {
		for _, role := range config.ReviewRoles {
			cfg.Reviewers[scale][role] = "claude"
		}
	}
	names := []string{"slow-a", "slow-b", "slow-c"}
	defs := map[string]map[string]any{}
	for _, name := range names {
		script := strings.NewReplacer("@DIR@", quotedStarted, "@NAME@", name, "@COUNT@", strconv.Itoa(len(names))).Replace(`#!/bin/sh
dir='@DIR@'
: > "$dir/@NAME@"
i=0
while [ "$i" -lt 300 ]; do
  n=0
  for f in "$dir"/*; do
    [ -e "$f" ] && n=$((n+1))
  done
  if [ "$n" -ge @COUNT@ ]; then
    echo slow-version
    exit 0
  fi
  /bin/sleep 0.01
  i=$((i+1))
done
echo barrier-timeout
`)
		path := filepath.Join(h.fakeBin, name)
		if err := os.WriteFile(path, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		defs[name] = map[string]any{
			"path":    path,
			"args":    map[string]any{"start": []string{"--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
			"session": map[string]any{"mode": "generated"},
		}
	}
	installGlobalAgentDefs(t, defs)
	states := findAgents(cfg)
	for _, name := range names {
		if states[name].Version != "slow-version" {
			t.Fatalf("%s did not run alongside the other probes: version %q", name, states[name].Version)
		}
	}
}

func TestPanelCanConfigureUnselectedRenamedBuiltin(t *testing.T) {
	isolateOverlay(t)
	h := newHarness(t)
	t.Setenv("PATH", h.fakeBin)
	t.Setenv(config.EnvConfig, h.configPath)
	wrapper := filepath.Join(h.fakeBin, "kander-codex")
	for _, name := range []string{"claude", "kander-codex"} {
		if err := os.WriteFile(filepath.Join(h.fakeBin, name), []byte("#!/bin/sh\necho fixture\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Launcher = "foreground"
	for _, scale := range config.TaskScales {
		for _, role := range config.ReviewRoles {
			cfg.Reviewers[scale][role] = "claude"
		}
	}
	cfg.KanbanAgent = "claude"
	cfg.KanbanAgents = map[string]string{"large": "claude", "small": "claude"}
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	s, err := NewSession(cfg, true)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, choice := range s.ExecutionChoicesFor("claude") {
		if choice.Value == "codex" {
			found = true
		}
	}
	if !found {
		t.Fatal("unavailable Codex cannot be selected")
	}
	s.SetExecutionAgent("small", "codex")
	installGlobalAgentDefs(t, map[string]map[string]any{
		"codex": {
			"path":    wrapper,
			"args":    map[string]any{"start": []string{}, "resume": []string{"resume", "{session}"}},
			"session": map[string]any{"mode": "none"},
		},
	})
	if config.AgentPath("codex") != wrapper {
		t.Fatalf("AgentPath(codex)=%q, want %q", config.AgentPath("codex"), wrapper)
	}
}
