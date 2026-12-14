//go:build unix

package menu

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestDoctorRepairsSmallTaskAgentUnavailable(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.fakeCommand("grok", "#!/bin/sh\nexit 1\n")
	h.writeConfig(defaultPayload(map[string]any{
		"kanban_agents": map[string]any{"large": "codex", "small": "grok"},
	}))
	code, _, err := h.run("doctor")
	testassert.Eq(t, code, 1, "code=%d %s", code, err)
	if cfg := readDoctorConfig(t, h); cfg.KanbanAgents["standard"] != "codex" || cfg.KanbanAgents["routine"] != "codex" || cfg.KanbanAgents["hard"] != "codex" || cfg.KanbanAgents["frontier"] != "codex" {
		t.Fatalf("task agents not repaired: %v", cfg.KanbanAgents)
	}
}

func TestDoctorFailsWithoutAgents(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{
		"kanban_agent":  "grok",
		"kanban_agents": map[string]any{"large": "grok", "small": "cursor"},
	}))
	code, _, err := h.run("doctor")
	testassert.Eq(t, code, 1, "code=%d %s", code, err)
	testassert.False(t, !strings.Contains(err, "没有发现可执行 Agent") || !strings.Contains(err, "没有发现 Reviewer"), "%s", err)
	if cfg := readDoctorConfig(t, h); cfg.KanbanAgents["standard"] != "cursor" || cfg.KanbanAgents["routine"] != "cursor" || cfg.KanbanAgent != "grok" {
		t.Fatal("must preserve choices when no usable replacement exists")
	}
}

func TestOperationalCommandsRequireCompleteConfig(t *testing.T) {
	commands := [][]string{
		{"config"},
		{"config", "--json"},
		{"new", "chore", "cfg-missing", "title"},
		{"new", "--language", "de", "chore", "cfg-lang", "title"},
		{"start", "20260909-cfg-task"},
		{"resume", "--message", "go", "20260909-cfg-task"},
		{"notify", "--message", "go", "20260909-cfg-task"},
		{"dismiss", "20260909-cfg-task"},
		{"review", "/tmp", strings.Repeat("a", 40), strings.Repeat("a", 40), "PM", "goal"},
		{"review", "progress", "/tmp", "20260909-cfg-task"},
		{"check"},
		{"subscribe", "20260909-cfg-group", "20260909-cfg-task"},
		{"coordinator", "show", "20260909-cfg-group"},
		{"dispatch", "show", "20260909-cfg-task", "disp-1"},
		{"dispatch", "fail", "20260909-cfg-task", "disp-1", "1", "reason"},
		{"dispatch", "cancel", "20260909-cfg-task", "disp-1", "1", "reason"},
	}
	for _, body := range []string{"", "{broken", `{"language":"xx"}`} {
		name := "missing"
		if body == "{broken" {
			name = "invalid-json"
		} else if body != "" {
			name = "invalid-schema"
		}
		t.Run(name, func(t *testing.T) {
			for _, args := range commands {
				t.Run(strings.Join(args, "_"), func(t *testing.T) {
					h := newHarness(t)
					if body != "" {
						testassert.NoErr(t, os.MkdirAll(filepath.Dir(h.configPath), 0o755))
						testassert.NoErr(t, os.WriteFile(h.configPath, []byte(body), 0o600))
					}
					code, out, err := h.run(args...)
					testassert.NotEq(t, code, 0, "code=0 out=%s err=%s", out, err)
					combined := out + err
					switch body {
					case "":
						testassert.Contains(t, combined, "配置不存在", "missing config: code=%d out=%q err=%q", code, out, err)
					case "{broken":
						testassert.Contains(t, combined, "读取配置失败", "invalid JSON: code=%d out=%q err=%q", code, out, err)
					default:
						testassert.False(t, !strings.Contains(combined, "schema_version") && !strings.Contains(combined, "必须是") && !strings.Contains(combined, "language"), "invalid schema: code=%d out=%q err=%q", code, out, err)
					}
				})
			}
		})
	}
}

func TestInvalidConfigReported(t *testing.T) {
	h := newHarness(t)
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(h.configPath), 0o755))
	testassert.NoErr(t, os.WriteFile(h.configPath, []byte("not json\n"), 0o600))
	code, _, err := h.run("config")
	testassert.Eq(t, code, 1, "%d %s", code, err)
	testassert.Contains(t, err, "读取配置失败", "%s", err)
}

func TestConfigHumanAndJSON(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"welcome_complete": false}))
	code, out, err := h.run("config")
	testassert.Eq(t, code, 0, "%d %s", code, err)
	testassert.False(t, !strings.Contains(out, "初始化: 未完成") || !strings.Contains(out, "看板 Agent: codex"), "%s", out)
	code, out, err = h.run("config", "--json")
	testassert.Eq(t, code, 0, "%d %s", code, err)
	var cfg map[string]any
	testassert.NoErr(t, json.Unmarshal([]byte(out), &cfg))
	testassert.Eq[any](t, cfg["welcome_complete"], false, "%v", cfg)
}

func TestConfigLanguageFromFile(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"language": "en"}))
	h.setenv("KANDER_LANG", "cn")
	code, out, err := h.run("config")
	testassert.Eq(t, code, 0, "%d %s", code, err)
	testassert.False(t, !strings.Contains(out, "initialized: complete") || !strings.Contains(out, "language: English"), "%s", out)
}

func TestCLILangOverridesConfigLanguage(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"language": "en"}))
	h.setenv("KANDER_LANG", "en")
	code, out, err := h.run("--lang", "cn", "config")
	testassert.Eq(t, code, 0, "%d %s", code, err)
	testassert.False(t, !strings.Contains(out, "初始化: 已完成") || !strings.Contains(out, "默认语言: 英文"), "%s", out)
}

func TestDoctorAutoLauncher(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "auto"}))
	code, _, err := h.run("doctor")
	testassert.Eq(t, code, 0, "%d %s", code, err)
	testassert.Contains(t, err, "launcher=auto 在启动时按当前环境选择", "%s", err)
}

func TestDoctorHerdrLauncher(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.fakeCommand("herdr", "")
	h.writeConfig(defaultPayload(map[string]any{"launcher": "herdr", "language": "cn"}))
	code, _, err := h.run("doctor")
	testassert.Eq(t, code, 0, "%d %s", code, err)
	testassert.Contains(t, err, "launcher=herdr 需要当前处于 herdr", "%s", err)
	h.setenv("HERDR_ENV", "1")
	h.setenv("HERDR_WORKSPACE_ID", "w1")
	code, _, err = h.run("doctor")
	testassert.Eq(t, code, 0, "%d %s", code, err)
	testassert.Contains(t, err, "会在当前 workspace 新建 tab", "%s", err)
}

func TestDoctorCursorAgent(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.fakeCommand("cursor-agent", "")
	code, _, err := h.run("doctor")
	testassert.True(t, regexp.MustCompile(`Cursor +cursor-agent test-version`).MatchString(err), "%d %s", code, err)
}

func TestDoctorVersionFailure(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.fakeCommand("codex", "#!/bin/sh\nexit 1\n")
	code, _, err := h.run("doctor")
	testassert.Eq(t, code, 1, "%d %s", code, err)
	testassert.Contains(t, err, "--version 失败", "%s", err)
}

func TestDoctorTmuxSessionOutsideTmux(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "tmux-session"}))
	code, _, err := h.run("doctor")
	testassert.Eq(t, code, 0, "%d %s", code, err)
	testassert.Contains(t, err, "按项目自动新建或复用专属 session", "%s", err)
	testassert.False(t, strings.Contains(err, "需要先进入") || strings.Contains(err, "已安装但当前不在 session"), "%s", err)
}

func TestConfigPrintsAgentLanguage(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"language": "en", "agent_language": "ja"}))
	code, out, err := h.run("config")
	testassert.Eq(t, code, 0, "%d %s", code, err)
	testassert.Contains(t, out, "agent language: ja", "%s", out)
}

func TestDoctorAutoLauncherWithOnlyHerdr(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	h.fakeCommand("herdr", "")
	h.writeConfig(defaultPayload(map[string]any{"launcher": "auto"}))
	code, _, err := h.run("doctor")
	testassert.Eq(t, code, 0, "%d %s", code, err)
	testassert.Contains(t, err, "launcher=auto 在启动时按当前环境选择", "%s", err)
}

// With launcher=auto and neither herdr nor tmux usable, doctor's repair
// rewrites the launcher to foreground and the report still points the user at
// the herdr install command; the unavailable-launcher warning cannot fire
// because the config no longer names auto by validation time.
func TestDoctorAutoLauncherWithoutTerminalTools(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "auto"}))
	code, _, err := h.run("doctor")
	testassert.Eq(t, code, 0, "%d %s", code, err)
	for _, want := range []string{"auto", "foreground", "curl -fsSL https://herdr.dev/install.sh"} {
		testassert.Contains(t, err, want, "missing %q: %s", want, err)
	}
	_, cfg, _ := h.run("config", "--json")
	testassert.Contains(t, cfg, `"launcher":"foreground"`, "launcher was not repaired to foreground: %s", cfg)
}

// herdr installed by the official installer but not yet on PATH must be reported
// by its location (reopen the terminal), never as "install one of them".
func TestDoctorAutoLauncherWithOffPathHerdr(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	bin := filepath.Join(h.home, ".local", "bin")
	testassert.NoErr(t, os.MkdirAll(bin, 0o755))
	herdr := filepath.Join(bin, "herdr")
	testassert.NoErr(t, os.WriteFile(herdr, []byte("#!/bin/sh\nexit 0\n"), 0o755))
	h.writeConfig(defaultPayload(map[string]any{"launcher": "auto"}))
	code, _, err := h.run("doctor")
	testassert.Eq(t, code, 1, "auto still cannot resolve to an off-PATH herdr: %d %s", code, err)
	testassert.False(t, !strings.Contains(err, "已安装于 "+herdr) || !strings.Contains(err, "重开终端"), "off-PATH herdr must be reported by its path: %s", err)
	testassert.NotContains(t, err, "请安装其一", "must not advise installing what is already installed: %s", err)
}

func TestDoctorRejectsHerdrWithoutWorkspaceID(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.fakeCommand("herdr", "")
	h.setenv("HERDR_ENV", "1")
	h.writeConfig(defaultPayload(map[string]any{"launcher": "herdr"}))
	code, _, err := h.run("doctor")
	testassert.Eq(t, code, 1, "%d %s", code, err)
	testassert.Contains(t, err, "缺少 HERDR_WORKSPACE_ID", "%s", err)
}

const fakeGitHubCLI = `#!/bin/sh
case "$1" in
  --version)
    printf 'gh version 2.46.0 (2025-12-13 Ubuntu 2.46.0-4)\n'
    ;;
  auth)
    printf 'github.com\n'
    printf '  \342\234\223 Logged in to github.com account dualface (/tmp/gh/hosts.yml)\n'
    ;;
esac
`

func TestDoctorReportsGitHubCLI(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.fakeCommand("gh", fakeGitHubCLI)
	h.writeConfig(defaultPayload(nil))
	h.setenv("GH_TOKEN", "")
	h.setenv("GITHUB_TOKEN", "")
	h.setenv("GH_ENTERPRISE_TOKEN", "")
	h.setenv("GITHUB_ENTERPRISE_TOKEN", "")

	code, _, err := h.run("doctor")
	testassert.Eq(t, code, 0, "code=%d stderr=%s", code, err)
	for _, want := range []string{"GitHub CLI", "2.46.0", "dualface", "github.com"} {
		testassert.Contains(t, err, want, "doctor output missing %q:\n%s", want, err)
	}
}

func TestDoctorTreatsGitHubCLIAsOptional(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.writeConfig(defaultPayload(nil))
	h.setenv("GH_TOKEN", "")
	h.setenv("GITHUB_TOKEN", "")
	h.setenv("GH_ENTERPRISE_TOKEN", "")
	h.setenv("GITHUB_ENTERPRISE_TOKEN", "")

	code, _, err := h.run("doctor")
	testassert.Eq(t, code, 0, "a missing optional GitHub CLI must not make doctor unhealthy: code=%d stderr=%s", code, err)
	testassert.Contains(t, err, "GitHub CLI", "doctor output missing the GitHub CLI line:\n%s", err)
}

const hostileGitHubCLI = `#!/bin/sh
case "$1" in
  --version)
    printf 'gh version \033]0;pwn\007 1.0\n'
    ;;
  auth)
    printf 'Logged in to \033[2Jevil.example.com account \033[31mroot\007 (key\033[2Jring)\n'
    ;;
esac
`

func TestDoctorSanitizesHostileGitHubCLIOutput(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.fakeCommand("gh", hostileGitHubCLI)
	h.writeConfig(defaultPayload(nil))
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"} {
		h.setenv(name, "")
	}

	code, _, err := h.run("doctor")
	testassert.Eq(t, code, 0, "code=%d stderr=%s", code, err)
	testassert.False(t, strings.ContainsAny(err, "\x1b\x07"), "doctor printed a terminal escape from gh output: %q", err)
	testassert.False(t, !strings.Contains(err, "evil.example.com") || !strings.Contains(err, "root"), "doctor dropped the real gh values:\n%s", err)
}

func TestDoctorReportsGitHubCLIEnvironmentTokens(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.fakeCommand("gh", fakeGitHubCLI)
	h.setenv("GH_TOKEN", "ghp_abcdefghijklmnopqrstuvwxyz012345")
	h.writeConfig(defaultPayload(nil))

	code, _, err := h.run("doctor")
	testassert.Eq(t, code, 0, "code=%d stderr=%s", code, err)
	testassert.Contains(t, err, "GH_TOKEN", "doctor output missing the environment token hint:\n%s", err)
	testassert.NotContains(t, err, "ghp_abcdefghijklmnopqrstuvwxyz012345", "doctor output leaks a token value:\n%s", err)
}

func TestDoctorRepairsOverlayEnabledIntegratedRoles(t *testing.T) {
	for _, role := range []string{"PMQA", "Security"} {
		for _, scale := range config.TaskScales {
			for _, stage := range []string{"auto", "required"} {
				t.Run(role+"/"+scale+"/"+stage, func(t *testing.T) {
					checkDoctorIntegratedOverlay(t, role, scale, stage, "valid", "auto", "")
				})
			}
		}
	}
}

func TestDoctorIntegratedOverlayRepairBoundaries(t *testing.T) {
	for _, scope := range []string{"missing", "broken"} {
		t.Run(scope, func(t *testing.T) {
			checkDoctorIntegratedOverlay(t, "PMQA", "large", "required", scope, "auto", "")
		})
	}
	t.Run("overlay-cannot-disable-scope-repair", func(t *testing.T) {
		checkDoctorIntegratedOverlay(t, "Security", "small", "skip", "valid", "auto", "")
	})
	t.Run("overlay-reviewer-remains-project-owned", func(t *testing.T) {
		checkDoctorIntegratedOverlay(t, "PMQA", "large", "auto", "valid", "auto", "grok")
	})
}

func TestDoctorIntegratedOverlayErrorsPreserveScopeRepair(t *testing.T) {
	for _, original := range []string{"broken JSON", `{"review_stages":{"large":{"PMQA":"invalid"}}}`} {
		t.Run(original, func(t *testing.T) {
			h := newHarness(t)
			h.fakeCommand("claude", "")
			project := filepath.Join(h.root, "project")
			testassert.NoErr(t, os.Mkdir(project, 0o755))
			overlay := filepath.Join(project, config.OverlayFilename)
			testassert.NoErr(t, os.WriteFile(overlay, []byte(original), 0o600))
			code, _, output := h.runIn(project, "doctor")
			testassert.Eq(t, code, 1, "invalid overlay must remain unhealthy: %d %s", code, output)
			cfg := readDoctorConfig(t, h)
			testassert.False(t, cfg.KanbanAgent != "claude" || cfg.Reviewers["large"]["PMQA"] != "claude", "invalid overlay prevented scope repair: %+v", cfg)
			after, err := os.ReadFile(overlay)
			testassert.False(t, err != nil || string(after) != original, "invalid overlay was rewritten: %s %v", after, err)
		})
	}
}

func checkDoctorIntegratedOverlay(t *testing.T, role, scale, stage, scopeState, scopeStage, overlayReviewer string) {
	t.Helper()
	h := newHarness(t)
	h.fakeCommand("claude", "")
	if scopeState == "valid" {
		h.writeConfig(defaultPayload(map[string]any{
			"kanban_agent": "claude", "launcher": "foreground", "language": "en",
			"reviewers": map[string]any{"PM": "claude", "QA": "claude", "CSA": "claude", "Hacker": "claude"},
			"review_stages": map[string]any{
				"large": map[string]any{}, "small": map[string]any{},
			},
		}))
		if scopeStage != "skip" {
			cfg := readDoctorConfig(t, h)
			cfg.ReviewStages[scale][role] = scopeStage
			t.Setenv(config.EnvConfig, h.configPath)
			testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
		}
	} else if scopeState == "broken" {
		testassert.NoErr(t, os.MkdirAll(filepath.Dir(h.configPath), 0o755))
		testassert.NoErr(t, os.WriteFile(h.configPath, []byte("broken JSON"), 0o600))
	}
	project := filepath.Join(h.root, "project")
	testassert.NoErr(t, os.Mkdir(project, 0o755))
	payload := map[string]any{
		"language":      "ja",
		"review_stages": map[string]any{scale: map[string]any{role: stage}},
		"models":        map[string]any{"review_roles": map[string]any{role: map[string]any{scale + "_model": "project-only"}}},
	}
	if overlayReviewer != "" {
		payload["reviewers"] = map[string]any{scale: map[string]any{role: overlayReviewer}}
	}
	overlay, original := writeOverlayFile(t, project, payload)
	code, _, output := h.runIn(project, "doctor")
	wantCode := 0
	if overlayReviewer != "" {
		wantCode = 1
	}
	testassert.CheckEq(t, code, wantCode, "doctor=%d want %d: %s", code, wantCode, output)
	after, err := os.ReadFile(overlay)
	testassert.False(t, err != nil || !bytes.Equal(after, original), "overlay changed: %s, %v", after, err)
	cfg := readDoctorConfig(t, h)
	testassert.False(t, cfg.Reviewers[scale][role] != "claude" || cfg.ReviewStages[scale][role] != scopeStage || cfg.Language != "en" || cfg.Models.ReviewRoles[role][scale+"_model"] == "project-only", "scope repair ignored active role or absorbed overlay: %+v", cfg)
	for _, otherScale := range config.TaskScales {
		testassert.False(t, otherScale != scale && (cfg.Reviewers[otherScale][role] != "claude" || cfg.ReviewStages[otherScale][role] != "auto"), "unrelated scale changed: %+v", cfg)
	}
	if overlayReviewer != "" {
		code, text, output := h.runIn(project, "config", "--json")
		merged, err := config.ValidateJSON([]byte(text))
		testassert.False(t, code != 0 || err != nil || merged.Reviewers[scale][role] != overlayReviewer, "effective overlay reviewer changed: %s %v", output, err)
	}
}

// writeLegacyResidue places files at the flat ~/.agents root that earlier global
// installs used as their rules directory; doctor repair must report what it did
// with each of them.
func writeLegacyResidue(t *testing.T, home string, files []string, dirs []string) string {
	t.Helper()
	legacyDir := filepath.Join(home, ".agents")
	testassert.NoErr(t, os.MkdirAll(legacyDir, 0o755))
	for _, name := range files {
		testassert.NoErr(t, os.WriteFile(filepath.Join(legacyDir, name), []byte("legacy"), 0o644))
	}
	for _, name := range dirs {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(legacyDir, name), 0o755))
	}
	return legacyDir
}

func TestDoctorReportsLegacyRulesRemoved(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground"}))
	removed := []string{"KANDER-AGENTS.md", "KANDER-BASE-RULES.md", "kander-rules-state.json"}
	legacyDir := writeLegacyResidue(t, h.home, removed, nil)
	code, _, out := h.run("doctor")
	testassert.Eq(t, code, 0, "doctor=%d %s", code, out)
	for _, name := range removed {
		path := filepath.Join(legacyDir, name)
		testassert.Contains(t, out, "delete  ~/.agents/"+name, "missing removal report for %s: %s", name, out)
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("legacy file still present: %s", path)
		}
	}
	// Without residue a second run must not print migration lines again.
	code, _, out = h.run("doctor")
	testassert.Eq(t, code, 0, "doctor=%d %s", code, out)
	testassert.NotContains(t, out, "delete  ~/.agents/KANDER-", "unexpected migration output without residue: %s", out)
}

func TestDoctorReportsLegacyRulesKept(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground"}))
	// A directory carrying a rule name cannot be removed by the migration and is
	// reported as kept instead of failing the repair.
	legacyDir := writeLegacyResidue(t, h.home, nil, []string{"KANDER-CODE-RULES.md"})
	kept := filepath.Join(legacyDir, "KANDER-CODE-RULES.md")
	code, _, out := h.run("doctor")
	testassert.Eq(t, code, 0, "doctor=%d %s", code, out)
	testassert.Contains(t, out, "无法删除旧规则位置的文件，已保留: "+kept, "missing kept report: %s", out)
	info, err := os.Lstat(kept)
	testassert.False(t, err != nil || !info.IsDir(), "kept directory lost: %v", err)
}

func TestDoctorWarnsAboutOverlayConfigDir(t *testing.T) {
	for _, value := range []string{"/tmp/elsewhere", "relative"} {
		t.Run(value, func(t *testing.T) { checkOverlayConfigDirWarning(t, value) })
	}
}

func checkOverlayConfigDirWarning(t *testing.T, value string) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en"}))
	work := t.TempDir()
	t.Chdir(work)
	overlay := filepath.Join(work, config.OverlayFilename)
	testassert.NoErr(t, os.WriteFile(overlay, []byte(`{"agents":{"codex":{"config_dir":"`+value+`"}}}`), 0o600))
	lines := CaptureReport(func() {
		printDoctorWithTools(TerminalTools{}, false)
	})
	for _, line := range lines {
		testassert.False(t, strings.Contains(line.Text, "config_dir") && !strings.Contains(line.Text, config.OverlayFilename), "overlay value failed validation: %+v", line)
	}
	for _, line := range lines {
		if line.Level == LevelWarning && strings.Contains(line.Text, "agents.codex.config_dir") &&
			strings.Contains(line.Text, config.OverlayFilename) {
			return
		}
	}
	t.Fatalf("missing overlay config_dir warning: %+v", lines)
}

// A binary left in a retired project install runs with the global configuration and names the
// retirement in a notice; no command but doctor and install removes the global injection.
func TestLegacyProjectBinaryRunsGloballyAndLeavesTheGlobalInjectionToDoctor(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"kanban_agent": "grok"}))
	project := filepath.Join(h.root, "app")
	if out, err := exec.Command("git", "init", "-q", project).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	bin := filepath.Join(project, ".kander", "bin", "kander")
	testassert.NoErr(t, copyFile(testKander, bin, 0o755))
	projectConfig := filepath.Join(project, ".kander", "config.json")
	writeRulesFile(t, projectConfig, `{"schema_version":1,"kanban_agent":"claude"}`)
	claude := filepath.Join(h.home, ".claude", "CLAUDE.md")
	writeRulesFile(t, claude, "# Mine\n\n@~/.agents/kander/KANDER-AGENTS.md\n")
	// An earlier release installed the rules root next to the injection.
	writeRulesFile(t, filepath.Join(h.home, ".agents", "kander", "KANDER-AGENTS.md"), "# entry\n")
	run := func(args ...string) (int, string, string) {
		cmd := exec.Command(bin, args...)
		cmd.Env, cmd.Dir = h.env, project
		var out, errOut strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errOut
		code := 0
		if err := cmd.Run(); err != nil {
			exit, ok := err.(*exec.ExitError)
			testassert.True(t, ok, err)
			code = exit.ExitCode()
		}
		return code, out.String(), errOut.String()
	}
	if code, _, errOut := run("version"); code != 0 || strings.Contains(errOut, ".kander") {
		t.Fatalf("version: code=%d err=%q", code, errOut)
	}
	if got, _ := os.ReadFile(claude); !strings.Contains(string(got), "KANDER-AGENTS.md") {
		t.Fatalf("version cleaned the global injection: %q", got)
	}
	code, out, errOut := run("config")
	testassert.False(t, code != 0 || !strings.Contains(out, "grok") || strings.Contains(out, "看板 Agent: claude"), "config did not use the global configuration: code=%d out=%q err=%q", code, out, errOut)
	testassert.False(t, !strings.Contains(errOut, filepath.Join(project, ".kander")) || !strings.Contains(errOut, "kander doctor"), "no retirement notice: %q", errOut)
	if got, _ := os.ReadFile(claude); !strings.Contains(string(got), "KANDER-AGENTS.md") {
		t.Fatalf("config cleaned the global injection: %q", got)
	}
	code, out, errOut = run("--json", "config")
	testassert.False(t, code != 0 || !strings.Contains(out, `"code":"project_install_retired"`) || strings.Contains(out, `"code":"global_rules_cleaned"`), "json notices: code=%d out=%q err=%q", code, out, errOut)
}
