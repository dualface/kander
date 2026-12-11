//go:build unix

package menu

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func readDoctorConfig(t *testing.T, h *harness) *config.Config {
	t.Helper()
	data, err := os.ReadFile(h.configPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.ValidateJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestDoctorCreatesAndRepairsConfig(t *testing.T) {
	for _, original := range []string{"", "broken JSON", `{"schema_version":1,"language":"en","kanban_agent":"grok"}`, `{"language":"cn"}`, `{}`} {
		t.Run(original, func(t *testing.T) {
			h := newHarness(t)
			h.fakeCommand("claude", "")
			if original != "" {
				if err := os.MkdirAll(filepath.Dir(h.configPath), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(h.configPath, []byte(original), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			code, _, out := h.run("doctor")
			if code != 0 {
				t.Fatalf("doctor=%d %s", code, out)
			}
			// The file changes name the configuration: created, or updated by the repair.
			feedback := "update  " + tildeIn(h, h.configPath)
			language := "en"
			if original == `{"language":"cn"}` {
				language = "cn"
			}
			if original == "" {
				feedback = "create  " + tildeIn(h, h.configPath)
			}
			if !strings.Contains(out, feedback) {
				t.Fatalf("missing config save feedback %q: %s", feedback, out)
			}
			cfg := readDoctorConfig(t, h)
			if cfg.Language != language {
				t.Fatalf("language=%s want %s", cfg.Language, language)
			}
			code, _, out = h.run("doctor")
			if code != 0 || strings.Contains(out, "update  "+tildeIn(h, h.configPath)) || strings.Contains(out, "create  "+tildeIn(h, h.configPath)) {
				t.Fatalf("a converged config was written again: doctor=%d %s", code, out)
			}
			if cfg.KanbanAgent != "claude" || cfg.KanbanAgents["frontier"] != "claude" || cfg.KanbanAgents["hard"] != "claude" || cfg.KanbanAgents["standard"] != "claude" || cfg.KanbanAgents["routine"] != "claude" || cfg.Launcher != "foreground" || !cfg.WelcomeComplete {
				t.Fatalf("unusable result: %+v", cfg)
			}
			for _, role := range config.ReviewRoles {
				for _, scale := range config.TaskScales {
					if cfg.Reviewers[scale][role] != "claude" {
						t.Fatalf("role %s scale %s not repaired: %+v", role, scale, cfg)
					}
				}
				roleEntry := cfg.Models.ReviewRoles[role]
				wantModel := cfg.Models.Review["claude"]["model"]
				if roleEntry["large_model"] != wantModel && roleEntry["model"] != wantModel {
					t.Fatalf("role %s model not repaired: %+v", role, roleEntry)
				}
			}
			backups, err := filepath.Glob(h.configPath + ".bak.*")
			if err != nil {
				t.Fatal(err)
			}
			if original == "" && len(backups) != 0 {
				t.Fatal("new config should not have an original backup")
			}
			if original != "" {
				if len(backups) != 1 {
					t.Fatalf("backups=%v", backups)
				}
				data, err := os.ReadFile(backups[0])
				if err != nil || !bytes.Equal(data, []byte(original)) {
					t.Fatalf("backup lost original: %v", err)
				}
			}
		})
	}
}

func TestDoctorRepairsUnavailableLaunchers(t *testing.T) {
	for _, tc := range []struct {
		launcher    string
		tmux, herdr bool
		want        string
	}{
		{"tmux", false, false, "foreground"},
		{"tmux-session", false, false, "foreground"},
		{"auto", false, false, "foreground"},
		{"herdr", true, false, "tmux-session"},
		{"console", true, false, "auto"},
		{"tmux", false, true, "herdr"},
	} {
		t.Run(tc.launcher+"-"+tc.want, func(t *testing.T) {
			h := newHarness(t)
			h.installFake(tc.tmux)
			if tc.herdr {
				h.fakeCommand("herdr", "")
			}
			h.writeConfig(defaultPayload(map[string]any{"launcher": tc.launcher}))
			code, _, out := h.run("doctor")
			if code != 0 {
				t.Fatalf("%d %s", code, out)
			}
			if cfg := readDoctorConfig(t, h); cfg.Launcher != tc.want {
				t.Fatalf("launcher=%s want %s", cfg.Launcher, tc.want)
			}
		})
	}
}

func TestDoctorWindowsLauncherKeepsHerdrWhenInstalled(t *testing.T) {
	previous := windowsOS
	windowsOS = true
	t.Cleanup(func() { windowsOS = previous })
	cfg := config.DefaultConfig()
	cfg.Launcher = "herdr"
	agents := map[string]agentState{"codex": {Path: "codex.exe", Version: "1", Review: true}}
	repairConfiguredTools(cfg, cfg, agents, TerminalTools{Herdr: TerminalTool{Path: "herdr.exe"}}, toolRepairDecisions{chatExplicit: true}, nil)
	if cfg.Launcher != "herdr" {
		t.Fatalf("launcher=%s", cfg.Launcher)
	}
}

func TestDoctorWindowsLauncherFallbackWithoutHerdr(t *testing.T) {
	previous := windowsOS
	windowsOS = true
	t.Cleanup(func() { windowsOS = previous })
	cfg := config.DefaultConfig()
	cfg.Launcher = "herdr"
	agents := map[string]agentState{"codex": {Path: "codex.exe", Version: "1", Review: true}}
	repairConfiguredTools(cfg, cfg, agents, TerminalTools{}, toolRepairDecisions{chatExplicit: true}, nil)
	if cfg.Launcher != "console" {
		t.Fatalf("launcher=%s", cfg.Launcher)
	}
}

func TestDoctorRepairWritesExtendedLaunchTimeoutsOff(t *testing.T) {
	h := newHarness(t)
	h.fakeCommand("claude", "")
	if err := os.MkdirAll(filepath.Dir(h.configPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.configPath, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, out := h.run("doctor"); code != 0 {
		t.Fatalf("doctor=%d %s", code, out)
	}
	data, err := os.ReadFile(h.configPath)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if value, ok := raw["extended_launch_timeouts"]; !ok || value != false {
		t.Fatalf("extended_launch_timeouts=%v present=%v", value, ok)
	}
}

// tildeIn writes path below the harness home as the report does.
func tildeIn(h *harness, path string) string {
	if rel, err := filepath.Rel(h.home, path); err == nil && !strings.HasPrefix(rel, "..") {
		return "~/" + filepath.ToSlash(rel)
	}
	return path
}
