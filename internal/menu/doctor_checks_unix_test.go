//go:build unix

package menu

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestDoctorRepairsSmallTaskAgentUnavailable(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.fakeCommand("grok", "#!/bin/sh\nexit 1\n")
	h.writeDefault(map[string]any{"kanban_agents": map[string]any{"large": "codex", "small": "grok"}})
	h.mustRunCode(1, "doctor")
	cfg := h.readConfig()
	for _, tier := range config.ExecutionTiers {
		testassert.Eq(t, cfg.KanbanAgents[tier], "codex", "tier %s not repaired: %v", tier, cfg.KanbanAgents)
	}
}

func TestDoctorFailsWithoutAgents(t *testing.T) {
	h := newHarness(t)
	h.writeDefault(map[string]any{
		"kanban_agent":  "grok",
		"kanban_agents": map[string]any{"large": "grok", "small": "cursor"},
	})
	_, errOut := h.mustRunCode(1, "doctor")
	testassert.Contains(t, errOut, "没有发现可执行 Agent")
	testassert.Contains(t, errOut, "没有发现 Reviewer")
	cfg := h.readConfig()
	testassert.Eq(t, cfg.KanbanAgent, "grok")
	testassert.Eq(t, cfg.KanbanAgents["standard"], "cursor")
	testassert.Eq(t, cfg.KanbanAgents["routine"], "cursor")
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
	for _, state := range []struct{ name, body string }{
		{"missing", ""},
		{"invalid-json", "{broken"},
		{"invalid-schema", `{"language":"xx"}`},
	} {
		t.Run(state.name, func(t *testing.T) {
			for _, args := range commands {
				t.Run(strings.Join(args, "_"), func(t *testing.T) {
					h := newHarness(t)
					if state.body != "" {
						testkit.WriteConfig(t, h.configPath, state.body)
					}
					code, out, errOut := h.run(args...)
					testassert.NotEq(t, code, 0, "code=0 out=%s err=%s", out, errOut)
					combined := out + errOut
					switch state.body {
					case "":
						testassert.Contains(t, combined, "配置不存在")
					case "{broken":
						testassert.Contains(t, combined, "读取配置失败")
					default:
						testassert.True(t, strings.Contains(combined, "schema_version") || strings.Contains(combined, "必须是") || strings.Contains(combined, "language"),
							"invalid schema: code=%d out=%q err=%q", code, out, errOut)
					}
				})
			}
		})
	}
}

func TestInvalidConfigReported(t *testing.T) {
	h := newHarness(t)
	testkit.WriteConfig(t, h.configPath, "not json\n")
	_, errOut := h.mustRunCode(1, "config")
	testassert.Contains(t, errOut, "读取配置失败")
}

func TestConfigOutputVariants(t *testing.T) {
	t.Run("human and json", func(t *testing.T) {
		h := newHarness(t)
		h.writeDefault(map[string]any{"welcome_complete": false})
		out, _ := h.mustRun("config")
		testassert.Contains(t, out, "初始化: 未完成")
		testassert.Contains(t, out, "看板 Agent: codex")
		out, _ = h.mustRun("config", "--json")
		var cfg map[string]any
		testassert.NoErr(t, json.Unmarshal([]byte(out), &cfg))
		testassert.Eq[any](t, cfg["welcome_complete"], false)
	})

	for _, tc := range []struct {
		name      string
		overrides map[string]any
		envLang   string
		args      []string
		want      []string
	}{
		{"language from file", map[string]any{"language": "en"}, "cn", []string{"config"}, []string{"initialized: complete", "language: English"}},
		{"cli lang overrides config", map[string]any{"language": "en"}, "en", []string{"--lang", "cn", "config"}, []string{"初始化: 已完成", "默认语言: 英文"}},
		{"prints agent language", map[string]any{"language": "en", "agent_language": "ja"}, "", []string{"config"}, []string{"agent language: ja"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.writeDefault(tc.overrides)
			if tc.envLang != "" {
				h.setenv("KANDER_LANG", tc.envLang)
			}
			out, _ := h.mustRun(tc.args...)
			for _, want := range tc.want {
				testassert.Contains(t, out, want)
			}
		})
	}
}

func TestDoctorLauncherChecks(t *testing.T) {
	for _, tc := range []struct {
		name       string
		tmux       bool
		herdr      bool
		env        map[string]string
		overrides  map[string]any
		wantCode   int
		wantText   []string
		forbidText []string
	}{
		{
			name:      "auto with tmux",
			tmux:      true,
			overrides: map[string]any{"launcher": "auto"},
			wantText:  []string{"launcher=auto 在启动时按当前环境选择"},
		},
		{
			name:      "auto with only herdr",
			herdr:     true,
			overrides: map[string]any{"launcher": "auto"},
			wantText:  []string{"launcher=auto 在启动时按当前环境选择"},
		},
		{
			name:       "tmux-session outside tmux",
			tmux:       true,
			overrides:  map[string]any{"launcher": "tmux-session"},
			wantText:   []string{"按项目自动新建或复用专属 session"},
			forbidText: []string{"需要先进入", "已安装但当前不在 session"},
		},
		{
			name:      "herdr outside herdr",
			tmux:      true,
			herdr:     true,
			overrides: map[string]any{"launcher": "herdr", "language": "cn"},
			wantText:  []string{"launcher=herdr 需要当前处于 herdr"},
		},
		{
			name:      "herdr inside workspace",
			tmux:      true,
			herdr:     true,
			env:       map[string]string{"HERDR_ENV": "1", "HERDR_WORKSPACE_ID": "w1"},
			overrides: map[string]any{"launcher": "herdr", "language": "cn"},
			wantText:  []string{"会在当前 workspace 新建 tab"},
		},
		{
			name:      "herdr without workspace id",
			tmux:      true,
			herdr:     true,
			env:       map[string]string{"HERDR_ENV": "1"},
			overrides: map[string]any{"launcher": "herdr"},
			wantCode:  1,
			wantText:  []string{"缺少 HERDR_WORKSPACE_ID"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.installFake(tc.tmux)
			if tc.herdr {
				h.fakeCommand("herdr", "")
			}
			for k, v := range tc.env {
				h.setenv(k, v)
			}
			h.writeDefault(tc.overrides)
			_, errOut := h.mustRunCode(tc.wantCode, "doctor")
			for _, want := range tc.wantText {
				testassert.Contains(t, errOut, want)
			}
			for _, forbid := range tc.forbidText {
				testassert.NotContains(t, errOut, forbid)
			}
		})
	}
}

func TestDoctorCursorAgentAndVersionFailure(t *testing.T) {
	t.Run("cursor agent version", func(t *testing.T) {
		h := newHarness(t)
		h.installFake(true)
		h.fakeCommand("cursor-agent", "")
		code, _, errOut := h.run("doctor")
		testassert.True(t, regexp.MustCompile(`Cursor +cursor-agent test-version`).MatchString(errOut), "code=%d %s", code, errOut)
	})

	t.Run("version failure", func(t *testing.T) {
		h := newHarness(t)
		h.installFake(true)
		h.fakeCommand("codex", "#!/bin/sh\nexit 1\n")
		_, errOut := h.mustRunCode(1, "doctor")
		testassert.Contains(t, errOut, "--version 失败")
	})
}

// With launcher=auto and neither herdr nor tmux usable, doctor's repair
// rewrites the launcher to foreground and the report still points the user at
// the herdr install command; the unavailable-launcher warning cannot fire
// because the config no longer names auto by validation time.
func TestDoctorAutoLauncherWithoutTerminalTools(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	h.writeDefault(map[string]any{"launcher": "auto"})
	_, errOut := h.mustRun("doctor")
	for _, want := range []string{"auto", "foreground", "curl -fsSL https://herdr.dev/install.sh"} {
		testassert.Contains(t, errOut, want)
	}
	cfg, _ := h.mustRun("config", "--json")
	testassert.Contains(t, cfg, `"launcher":"foreground"`, "launcher was not repaired to foreground")
}

// herdr installed by the official installer but not yet on PATH must be reported
// by its location (reopen the terminal), never as "install one of them".
func TestDoctorAutoLauncherWithOffPathHerdr(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	herdr := testkit.WriteExecutable(t, filepath.Join(h.home, ".local", "bin"), "herdr", "#!/bin/sh\nexit 0\n")
	h.writeDefault(map[string]any{"launcher": "auto"})
	_, errOut := h.mustRunCode(1, "doctor")
	testassert.Contains(t, errOut, "已安装于 "+herdr)
	testassert.Contains(t, errOut, "重开终端")
	testassert.NotContains(t, errOut, "请安装其一")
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

func TestDoctorGitHubCLI(t *testing.T) {
	for _, tc := range []struct {
		name      string
		ghScript  string
		ghToken   string
		want      []string
		forbid    []string
		noEscapes bool
	}{
		{"installed and logged in", fakeGitHubCLI, "", []string{"GitHub CLI", "2.46.0", "dualface", "github.com"}, nil, false},
		{"optional when missing", "", "", []string{"GitHub CLI"}, nil, false},
		{"sanitizes hostile output", hostileGitHubCLI, "", []string{"evil.example.com", "root"}, nil, true},
		{"reports env token without leaking value", fakeGitHubCLI, "ghp_abcdefghijklmnopqrstuvwxyz012345", []string{"GH_TOKEN"}, []string{"ghp_abcdefghijklmnopqrstuvwxyz012345"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.installFake(true)
			if tc.ghScript != "" {
				h.fakeCommand("gh", tc.ghScript)
			}
			h.writeDefault(nil)
			h.clearGHEnv()
			if tc.ghToken != "" {
				h.setenv("GH_TOKEN", tc.ghToken)
			}
			_, errOut := h.mustRun("doctor")
			for _, want := range tc.want {
				testassert.Contains(t, errOut, want)
			}
			for _, forbid := range tc.forbid {
				testassert.NotContains(t, errOut, forbid)
			}
			if tc.noEscapes {
				testassert.False(t, strings.ContainsAny(errOut, "\x1b\x07"), "doctor printed a terminal escape: %q", errOut)
			}
		})
	}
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
			overlay := filepath.Join(project, config.OverlayFilename)
			testkit.WriteConfig(t, overlay, original)
			code, _, output := h.runIn(project, "doctor")
			testassert.Eq(t, code, 1, "invalid overlay must remain unhealthy: %s", output)
			cfg := h.readConfig()
			testassert.Eq(t, cfg.KanbanAgent, "claude")
			testassert.Eq(t, cfg.Reviewers["large"]["PMQA"], "claude")
			testassert.Eq(t, testkit.ReadFile(t, overlay), original, "invalid overlay was rewritten")
		})
	}
}

func checkDoctorIntegratedOverlay(t *testing.T, role, scale, stage, scopeState, scopeStage, overlayReviewer string) {
	t.Helper()
	h := newHarness(t)
	h.fakeCommand("claude", "")
	switch scopeState {
	case "valid":
		h.writeDefault(map[string]any{
			"kanban_agent": "claude", "launcher": "foreground", "language": "en",
			"reviewers":     map[string]any{"PM": "claude", "QA": "claude", "CSA": "claude", "Hacker": "claude"},
			"review_stages": map[string]any{"large": map[string]any{}, "small": map[string]any{}},
		})
		if scopeStage != "skip" {
			cfg := h.readConfig()
			cfg.ReviewStages[scale][role] = scopeStage
			t.Setenv(config.EnvConfig, h.configPath)
			saveConfig(t, cfg)
		}
	case "broken":
		testkit.WriteConfig(t, h.configPath, "broken JSON")
	}
	project := filepath.Join(h.root, "project")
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
	testassert.CheckEq(t, code, wantCode, "doctor output: %s", output)
	testassert.Eq(t, testkit.ReadFile(t, overlay), string(original), "overlay changed")
	cfg := h.readConfig()
	testassert.Eq(t, cfg.Reviewers[scale][role], "claude")
	testassert.Eq(t, cfg.ReviewStages[scale][role], scopeStage)
	testassert.Eq(t, cfg.Language, "en")
	testassert.NotEq(t, cfg.Models.ReviewRoles[role][scale+"_model"], "project-only")
	for _, otherScale := range config.TaskScales {
		if otherScale != scale {
			testassert.Eq(t, cfg.Reviewers[otherScale][role], "claude")
			testassert.Eq(t, cfg.ReviewStages[otherScale][role], "auto")
		}
	}
	if overlayReviewer != "" {
		text, _ := h.mustRunIn(project, "config", "--json")
		merged, err := config.ValidateJSON([]byte(text))
		testassert.NoErr(t, err)
		testassert.Eq(t, merged.Reviewers[scale][role], overlayReviewer)
	}
}

// writeLegacyResidue places files at the flat ~/.agents root that earlier global
// installs used as their rules directory; doctor repair must report what it did
// with each of them.
func writeLegacyResidue(t *testing.T, home string, files, dirs []string) string {
	t.Helper()
	legacyDir := filepath.Join(home, ".agents")
	testassert.NoErr(t, os.MkdirAll(legacyDir, 0o755))
	for _, name := range files {
		testkit.WriteFile(t, filepath.Join(legacyDir, name), "legacy")
	}
	for _, name := range dirs {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(legacyDir, name), 0o755))
	}
	return legacyDir
}

func TestDoctorReportsLegacyRulesRemoved(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	h.writeDefault(map[string]any{"launcher": "foreground"})
	removed := []string{"KANDER-AGENTS.md", "KANDER-BASE-RULES.md", "kander-rules-state.json"}
	legacyDir := writeLegacyResidue(t, h.home, removed, nil)
	_, out := h.mustRun("doctor")
	for _, name := range removed {
		testassert.Contains(t, out, "delete  ~/.agents/"+name)
		assertNotExists(t, filepath.Join(legacyDir, name), "legacy file still present")
	}
	// Without residue a second run must not print migration lines again.
	_, out = h.mustRun("doctor")
	testassert.NotContains(t, out, "delete  ~/.agents/KANDER-")
}

func TestDoctorReportsLegacyRulesKept(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	h.writeDefault(map[string]any{"launcher": "foreground"})
	// A directory carrying a rule name cannot be removed by the migration and is
	// reported as kept instead of failing the repair.
	kept := filepath.Join(writeLegacyResidue(t, h.home, nil, []string{"KANDER-CODE-RULES.md"}), "KANDER-CODE-RULES.md")
	_, out := h.mustRun("doctor")
	testassert.Contains(t, out, "无法删除旧规则位置的文件，已保留: "+kept)
	info, err := os.Lstat(kept)
	testassert.NoErr(t, err)
	testassert.True(t, info.IsDir(), "kept directory lost")
}

func TestDoctorWarnsAboutOverlayConfigDir(t *testing.T) {
	for _, value := range []string{"/tmp/elsewhere", "relative"} {
		t.Run(value, func(t *testing.T) {
			h := newHarness(t)
			h.writeDefault(map[string]any{"launcher": "foreground", "language": "en"})
			work := t.TempDir()
			t.Chdir(work)
			testkit.WriteConfig(t, filepath.Join(work, config.OverlayFilename), `{"agents":{"codex":{"config_dir":"`+value+`"}}}`)
			lines := CaptureReport(func() { printDoctorWithTools(TerminalTools{}, false) })
			var warned bool
			for _, line := range lines {
				testassert.False(t, strings.Contains(line.Text, "config_dir") && !strings.Contains(line.Text, config.OverlayFilename), "overlay value failed validation: %+v", line)
				if line.Level == LevelWarning && strings.Contains(line.Text, "agents.codex.config_dir") && strings.Contains(line.Text, config.OverlayFilename) {
					warned = true
				}
			}
			testassert.True(t, warned, "missing overlay config_dir warning: %+v", lines)
		})
	}
}

// A binary left in a retired project install runs with the global configuration and names the
// retirement in a notice; no command but doctor and install removes the global injection.
func TestLegacyProjectBinaryRunsGloballyAndLeavesTheGlobalInjectionToDoctor(t *testing.T) {
	h := newHarness(t)
	h.writeDefault(map[string]any{"kanban_agent": "grok"})
	project := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(h.root, "app")))
	bin := filepath.Join(project, ".kander", "bin", "kander")
	testassert.NoErr(t, copyFile(testKander, bin, 0o755))
	testkit.WriteFile(t, filepath.Join(project, ".kander", "config.json"), `{"schema_version":1,"kanban_agent":"claude"}`)
	claude := filepath.Join(h.home, ".claude", "CLAUDE.md")
	testkit.WriteFile(t, claude, "# Mine\n\n@~/.agents/kander/KANDER-AGENTS.md\n")
	// An earlier release installed the rules root next to the injection.
	testkit.WriteFile(t, filepath.Join(h.home, ".agents", "kander", "KANDER-AGENTS.md"), "# entry\n")
	run := func(args ...string) (string, string) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Env, cmd.Dir = h.env, project
		var out, errOut strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errOut
		testassert.NoErr(t, cmd.Run(), "kander %v: out=%q err=%q", args, out.String(), errOut.String())
		return out.String(), errOut.String()
	}

	_, errOut := run("version")
	testassert.NotContains(t, errOut, ".kander")
	testassert.Contains(t, testkit.ReadFile(t, claude), "KANDER-AGENTS.md", "version cleaned the global injection")

	out, errOut := run("config")
	testassert.Contains(t, out, "grok")
	testassert.NotContains(t, out, "看板 Agent: claude")
	testassert.Contains(t, errOut, filepath.Join(project, ".kander"))
	testassert.Contains(t, errOut, "kander doctor")
	testassert.Contains(t, testkit.ReadFile(t, claude), "KANDER-AGENTS.md", "config cleaned the global injection")

	out, _ = run("--json", "config")
	testassert.Contains(t, out, `"code":"project_install_retired"`)
	testassert.NotContains(t, out, `"code":"global_rules_cleaned"`)
}
