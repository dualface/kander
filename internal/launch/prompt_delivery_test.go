package launch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func paneAgentDef(path string) config.AgentDefinition {
	return config.AgentDefinition{
		Path: path,
		Args: config.AgentArgs{
			Start:  []string{"--interactive"},
			Resume: []string{"--interactive", "--resume", "{session=}"},
		},
		Session: config.AgentSessionDefinition{Mode: "generated"},
		PromptDelivery: &config.PromptDelivery{
			Mode:    "pane",
			Ready:   &config.PromptReady{Match: "TUI_READY", TimeoutMS: 2000},
			Blocked: []config.PromptBlocked{{Match: "TRUST_DIALOG", Reason: "trust confirmation"}},
		},
	}
}

func usePaneAgent(t *testing.T, root, bin, launcher string) *config.Config {
	t.Helper()
	installGlobalAgentDef(t, "panecli", paneAgentDef(filepath.Join(bin, "claude")))
	cfg := envConfig("panecli", launcher, nil)
	loadEffective = func() (*config.Config, error) { return cfg, nil }
	return cfg
}

func TestRejectPaneDeliveryOnDirectLaunchers(t *testing.T) {
	for _, launcher := range []string{"foreground", "console"} {
		err := rejectPaneDirectLauncher(LaunchPlan{Launcher: launcher, PromptDelivery: config.PromptDelivery{Mode: "pane"}})
		testassert.False(t, err == nil || !strings.Contains(err.Error(), "tmux") || !strings.Contains(err.Error(), "herdr"), "%s: %v", launcher, err)
	}
	testassert.NoErr(t, rejectPaneDirectLauncher(LaunchPlan{Launcher: "tmux", PromptDelivery: config.PromptDelivery{Mode: "pane"}}))
	testassert.NoErr(t, rejectPaneDirectLauncher(LaunchPlan{Launcher: "foreground", PromptDelivery: config.PromptDelivery{Mode: "argv"}}))
}

func TestPaneDeliveryRejectedBeforeForegroundClaim(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX fakes")
	root, _, bin := setupBoard(t)
	stdinIsTTY, stdoutIsTTY, stderrIsTTY = func() bool { return true }, func() bool { return true }, func() bool { return true }
	t.Cleanup(func() {
		stdinIsTTY = func() bool { return fileIsTTY(os.Stdin) }
		stdoutIsTTY = func() bool { return fileIsTTY(os.Stdout) }
		stderrIsTTY = func() bool { return fileIsTTY(os.Stderr) }
	})
	usePaneAgent(t, root, bin, "foreground")
	taskID, path := makeTodo(t, root, "pane-fg")
	original := []byte(testkit.ReadFile(t, path))
	before, err := board.ReadSnapshot(root, taskID)
	testassert.NoErr(t, err)
	_, _, startErr := capture(t, func() error { return commandStart(root, "panecli", "foreground", taskID) })
	testassert.False(t, startErr == nil || !strings.Contains(startErr.Error(), "tmux") || !strings.Contains(startErr.Error(), "herdr"), "err=%v", startErr)
	got, _ := os.ReadFile(path)
	testassert.Eq(t, string(got), string(original), "card rewritten before claim")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(path)), "card left todo")
	after, err := board.ReadSnapshot(root, taskID)
	testassert.False(t, err != nil || after.Revision != before.Revision, "revision changed before claim: %d -> %d, %v", before.Revision, after.Revision, err)
}

func TestPaneDeliveryHerdrAndTmux(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX fakes")
	root, _, bin := setupBoard(t)
	var captured []string
	previous := newShellInvocation
	newShellInvocation = func(p process.AgentProgram, args []string, env map[string]string) (process.ProcessInvocation, error) {
		captured = append([]string{}, args...)
		return previous(p, args, env)
	}
	t.Cleanup(func() { newShellInvocation = previous })

	t.Run("tmux", func(t *testing.T) {
		captured = nil
		usePaneAgent(t, root, bin, "tmux")
		t.Setenv("KANBAN_TMUX_PANE_OUTPUT", "prefix TUI_READY")
		id, _ := makeTodo(t, root, "pane-tmux")
		testassert.NoErr(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "panecli", "tmux", id) })))
		testassert.False(t, len(captured) == 0 || strings.Contains(captured[len(captured)-1], "UTF-8"), "prompt leaked into argv: %q", captured)
		sent := []byte(testkit.ReadFile(t, filepath.Join(root, "tmux.log.send-keys")))
		text := string(sent)
		testassert.False(t, !strings.Contains(text, "send-keys") || !strings.Contains(text, "-l") || !strings.Contains(text, "UTF-8") || !strings.Contains(text, "Enter"), "send-keys=%s", text)
		setopt, _ := os.ReadFile(filepath.Join(root, "tmux.log.pane-setopt"))
		testassert.Contains(t, string(setopt), "@kander_session", "session marker missing")
	})

	t.Run("herdr", func(t *testing.T) {
		captured = nil
		usePaneAgent(t, root, bin, "herdr")
		log := filepath.Join(root, "herdr-pane.log")
		t.Setenv("KANBAN_HERDR_LOG", log)
		t.Setenv("HERDR_ENV", "1")
		t.Setenv("HERDR_WORKSPACE_ID", "w1")
		t.Setenv("KANBAN_HERDR_AGENT_OUTPUT", "prefix TUI_READY")
		writeFakeHerdr(t, filepath.Join(bin, "herdr"), log)
		id, _ := makeTodo(t, root, "pane-herdr")
		testassert.NoErr(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "panecli", "herdr", id) })))
		testassert.False(t, len(captured) == 0 || strings.Contains(captured[len(captured)-1], "UTF-8"), "prompt leaked into argv: %q", captured)
		order, _ := os.ReadFile(log + ".order")
		testassert.False(t, !strings.Contains(string(order), "pane run") || !strings.Contains(string(order), "agent prompt"), "order=%s", order)
		idxRun, idxPrompt := strings.Index(string(order), "pane run"), strings.Index(string(order), "agent prompt")
		testassert.False(t, idxRun < 0 || idxPrompt < idxRun, "prompt before run: %s", order)
		prompt, _ := os.ReadFile(log + ".prompt")
		testassert.Contains(t, string(prompt), "UTF-8", "prompt")
	})
}

func TestPaneDeliveryTwoStageReady(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX fakes")
	root, _, bin := setupBoard(t)
	usePaneAgent(t, root, bin, "herdr")
	log := filepath.Join(root, "herdr-stage.log")
	t.Setenv("KANBAN_HERDR_LOG", log)
	t.Setenv("HERDR_ENV", "1")
	t.Setenv("HERDR_WORKSPACE_ID", "w1")
	t.Setenv("KANBAN_HERDR_READY_AFTER", "2")
	t.Setenv("KANBAN_HERDR_PRE_READY_OUTPUT", "starting")
	t.Setenv("KANBAN_HERDR_AGENT_OUTPUT", "TUI_READY")
	writeFakeHerdr(t, filepath.Join(bin, "herdr"), log)
	freezeClock(t)
	advance := sleepFn
	waited := false
	sleepFn = func(d time.Duration) {
		if strings.TrimSpace(mustRead(t, log+".ready-count")) == "1" {
			waited = true
			testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(log+".prompt"))), "prompt delivered before TUI readiness")
		}
		advance(d)
	}
	id, _ := makeTodo(t, root, "pane-stage")
	testassert.NoErr(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "panecli", "herdr", id) })))
	testassert.True(t, waited, "second-stage readiness was skipped")
	order, _ := os.ReadFile(log + ".order")
	testassert.False(t, strings.Index(string(order), "pane run") > strings.Index(string(order), "agent prompt"), "order=%s", order)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(log+".prompt")), "prompt not delivered after ready")
}

func TestPaneDeliveryBlockedWinsBeforeTimeout(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX fakes")
	root, _, bin := setupBoard(t)
	_ = usePaneAgent(t, root, bin, "herdr")
	def := config.AgentFor("panecli")
	def.PromptDelivery.Ready.TimeoutMS = 5000
	installGlobalAgentDef(t, "panecli", def)
	log := filepath.Join(root, "herdr-block.log")
	t.Setenv("KANBAN_HERDR_LOG", log)
	t.Setenv("HERDR_ENV", "1")
	t.Setenv("HERDR_WORKSPACE_ID", "w1")
	t.Setenv("KANBAN_HERDR_BLOCKED_OUTPUT", "TUI_READY TRUST_DIALOG")
	writeFakeHerdr(t, filepath.Join(bin, "herdr"), log)
	id, path := makeTodo(t, root, "pane-block")
	original, _ := os.ReadFile(path)
	started := time.Now()
	_, _, err := capture(t, func() error { return commandStart(root, "panecli", "herdr", id) })
	elapsed := time.Since(started)
	testassert.ErrContains(t, err, "手动跑一次该 CLI 回答对话框后重试 `kander start`")
	testassert.False(t, elapsed > 1500*time.Millisecond, "blocked waited too long: %s", elapsed)
	assertPaneStartRolledBack(t, root, path, original, log)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(log+".prompt"))), "blocked dialog received prompt")
}

func TestPaneDeliveryHerdrPromptRejected(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX fakes")
	root, _, bin := setupBoard(t)
	usePaneAgent(t, root, bin, "herdr")
	log := filepath.Join(root, "herdr-reject.log")
	t.Setenv("KANBAN_HERDR_LOG", log)
	t.Setenv("HERDR_ENV", "1")
	t.Setenv("HERDR_WORKSPACE_ID", "w1")
	t.Setenv("KANBAN_HERDR_AGENT_OUTPUT", "TUI_READY")
	t.Setenv("KANBAN_HERDR_PROMPT_FAIL", "1")
	writeFakeHerdr(t, filepath.Join(bin, "herdr"), log)
	id, path := makeTodo(t, root, "pane-reject")
	original, _ := os.ReadFile(path)
	_, _, err := capture(t, func() error { return commandStart(root, "panecli", "herdr", id) })
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "在终端中手动运行一次该 CLI 回答对话框") || strings.Contains(err.Error(), "kander start"), "err=%v", err)
	testassert.Contains(t, err.Error(), "TUI_READY", "missing pane output")
	assertPaneStartRolledBack(t, root, path, original, log)
}

func TestPaneDeliveryReadyTimeout(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX fakes")
	root, _, bin := setupBoard(t)
	_ = usePaneAgent(t, root, bin, "herdr")
	def := config.AgentFor("panecli")
	def.PromptDelivery.Ready.TimeoutMS = 250
	installGlobalAgentDef(t, "panecli", def)
	log := filepath.Join(root, "herdr-timeout.log")
	t.Setenv("KANBAN_HERDR_LOG", log)
	t.Setenv("HERDR_ENV", "1")
	t.Setenv("HERDR_WORKSPACE_ID", "w1")
	t.Setenv("KANBAN_HERDR_AGENT_OUTPUT", "still starting")
	writeFakeHerdr(t, filepath.Join(bin, "herdr"), log)
	freezeClock(t)
	id, path := makeTodo(t, root, "pane-timeout")
	original, _ := os.ReadFile(path)
	_, _, err := capture(t, func() error { return commandStart(root, "panecli", "herdr", id) })
	testassert.False(t, err == nil || strings.Contains(err.Error(), "手动跑一次该 CLI 回答对话框后重试"), "err=%v", err)
	testassert.Contains(t, err.Error(), "still starting", "missing pane output")
	assertPaneStartRolledBack(t, root, path, original, log)
}

func TestPaneDeliveryDurableBlockedClosesTab(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX fakes")
	root, _, bin := setupBoard(t)
	cfg := usePaneAgent(t, root, bin, "herdr")
	log := filepath.Join(root, "herdr-durable-block.log")
	t.Setenv("KANBAN_HERDR_LOG", log)
	t.Setenv("HERDR_ENV", "1")
	t.Setenv("HERDR_WORKSPACE_ID", "w1")
	t.Setenv("KANBAN_HERDR_BLOCKED_OUTPUT", "TRUST_DIALOG")
	writeFakeHerdr(t, filepath.Join(bin, "herdr"), log)
	plan, err := prepareLaunch("herdr", filepath.Dir(root), "start")
	testassert.NoErr(t, err)
	testassert.NoErr(t, applyAgentDelivery(&plan, cfg, "panecli"))
	program, err := requireAgentProgram("panecli", cfg)
	testassert.NoErr(t, err)
	session, err := newAgentSession("panecli", program, cfg)
	testassert.NoErr(t, err)
	args, err := agentArguments("panecli", nil, "small", session, false, cfg)
	testassert.NoErr(t, err)
	inv, err := launchInvocation(plan, *program, attachPrompt(&plan, args, "prompt"))
	testassert.NoErr(t, err)
	_, err = launchAgent(plan, root, "pane-durable", inv, nil, nil, &session, true)
	failure := asLaunchFailure(err)
	testassert.False(t, err == nil || failure.DeliveryUnknown, "err=%v unknown=%v", err, failure.DeliveryUnknown)
	testassert.Contains(t, err.Error(), "手动跑一次该 CLI 回答对话框后重试")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(log+".close")), "tab not closed")
}

func assertPaneStartRolledBack(t *testing.T, root, todoPath string, original []byte, herdrLog string) {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(os.Stat(todoPath)), "card not in todo")
	got, _ := os.ReadFile(todoPath)
	testassert.Eq(t, string(got), string(original), "card changed")
	testassert.False(t, strings.Contains(string(got), "WINDOW:") && metadataFrom(string(got), windowField) != "", "WINDOW residual")
	testassert.Eq(t, metadataFrom(string(got), sessionField), "", "SESSION residual")
	if herdrLog != "" {
		testassert.NoErr(t, testassert.ErrOf(os.Stat(herdrLog+".close")), "tab not closed")
	}
	matches, _ := filepath.Glob(filepath.Join(root, "working", "*", "spec.md"))
	testassert.Eq(t, len(matches), 0, "working leftovers")
}

// goldenPaths keeps every rendered path deterministic; the rules root does not exist, so the
// embedded templates render.
var goldenPaths = config.InstallPaths{RulesDir: "/rules"}

func goldenConfig(t *testing.T) {
	t.Helper()
	config.ApplyLanguageArgument(nil)
	config.BindConfigLanguage(nil)
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	t.Setenv(config.EnvLangCLI, "")
	t.Setenv(config.EnvLang, "cn")
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))
}

// Every prompt body template carries the PhaseSnippets extension point.
func TestPromptTemplatesCarryPhaseSnippetsPlaceholder(t *testing.T) {
	for _, name := range []string{"start.md", "resume.md", "takeover.md", "orchestrate.md", "dispatch.md"} {
		data, err := config.ReadRulesFile(goldenPaths, "templates/prompt/"+name, nil)
		testassert.NoErr(t, err)
		testassert.Contains(t, string(data), "{{.PhaseSnippets}}", "%s has no PhaseSnippets extension point", name)
	}
}

// An installed template wins over the embedded copy: editing it changes the next prompt.
func TestInstalledPromptTemplateOverridesEmbedded(t *testing.T) {
	goldenConfig(t)
	paths := config.InstallPaths{RulesDir: t.TempDir()}
	testassert.NoErr(t, os.MkdirAll(filepath.Join(paths.RulesDir, "templates", "prompt"), 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(paths.RulesDir, "templates", "prompt", "start.md"), []byte("LOCAL START {{.TaskID}} {{.Preamble}}"), 0o600))
	start, err := startAgentPrompt("20260101-golden-task", paths, "", "- LANGUAGE: en\n- SIZE: small\n")
	testassert.NoErr(t, err)
	testassert.True(t, strings.HasPrefix(start, "LOCAL START 20260101-golden-task First read"), "installed template not used: %s", start)
}

// waitingReminder is the embedded text of templates/prompt/waiting.md, which every execution
// prompt carries.
func waitingReminder(t *testing.T) string {
	t.Helper()
	data, err := config.ReadRulesFile(goldenPaths, "templates/prompt/waiting.md", nil)
	testassert.False(t, err != nil || len(data) == 0, "embedded waiting template: %q %v", data, err)
	return string(data)
}

// The start, resume, and takeover prompts carry the preamble, the report reminder, the waiting reminder,
// and the SIZE sentence in this order, and read no configuration for it.
func TestExecutionPromptsCarryTheReportAndWaitingReminders(t *testing.T) {
	waiting := waitingReminder(t)
	card := "- LANGUAGE: en\n- SIZE: small\n"
	preamble, err := rulesAndLanguage(goldenPaths, "en")
	testassert.NoErr(t, err)
	reporting, err := render(goldenPaths, "reporting.md", nil)
	testassert.NoErr(t, err)
	sizeText, err := render(goldenPaths, "size.md", sizePromptData{Field: "SIZE", Value: "small", Report: false, Size: "small"})
	testassert.NoErr(t, err)
	want := preamble + " " + reporting + " " + waiting + " " + sizeText
	// An unreadable configuration changes nothing: the reminders come from the templates.
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "missing", "config.json"))
	prompts := map[string]func() (string, error){
		"start": func() (string, error) { return startAgentPrompt("20260101-golden-task", goldenPaths, "", card) },
		"resume": func() (string, error) {
			return resumeAgentPrompt("20260101-golden-task", "continue", goldenPaths, "working", card)
		},
		"takeover": func() (string, error) {
			return takeoverAgentPrompt("20260101-golden-task", "continue", goldenPaths, "codex", "working", card)
		},
	}
	for name, build := range prompts {
		text, err := build()
		testassert.NoErr(t, err)
		testassert.False(t, !strings.Contains(text, want) || !strings.Contains(reporting, "KANDER-REPORTING-RULES.md"), "%s prompt lacks the preamble, report reminder, waiting reminder, or SIZE sentence in order: %s", name, text)
	}
}

// The orchestrate prompt carries its own reminder: the wake-up rule of subscribe.md, the way each
// kind of subscription wakes the session, and the long-command rule.
func TestOrchestratePromptCarriesTheWaitingReminder(t *testing.T) {
	goldenConfig(t)
	text, err := orchestratorAgentPrompt([]OrchestrateTask{{TaskID: "20260101-golden-task", State: "todo"}}, []string{"- LANGUAGE: en\n- SIZE: small\n"}, "plan notes", goldenPaths)
	testassert.NoErr(t, err)
	for _, want := range []string{
		`Never end a turn without a wake-up source per ` + "`snippets/commands/subscribe.md`" + ` "Waking Up"`,
		"wait in its subscription loop, because a background `kander subscribe` wakes this session only through a report the runner delivers (its exit by default, each output line under `--follow`).",
		"Run long commands such as `kander review` in the foreground or in a background mode whose completion the runner reports; never detach them with & or nohup.",
	} {
		testassert.Contains(t, text, want, "orchestrate prompt lacks")
	}
}

// An installation from before the waiting reminder has no waiting.md: the prompt still builds and
// carries the embedded sentence, while the installed templates keep winning.
func TestOldInstallWithoutWaitingTemplateUsesEmbedded(t *testing.T) {
	goldenConfig(t)
	paths := config.InstallPaths{RulesDir: t.TempDir()}
	dir := filepath.Join(paths.RulesDir, "templates", "prompt")
	testassert.NoErr(t, os.MkdirAll(dir, 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "size.md"), []byte("OLD SIZE {{.Size}}"), 0o600))
	start, err := startAgentPrompt("20260101-golden-task", paths, "", "- LANGUAGE: en\n- SIZE: small\n")
	testassert.NoErr(t, err)
	testassert.Contains(t, start, waitingReminder(t)+" OLD SIZE small", "embedded waiting reminder missing before the installed size sentence")
}

// The rollout prefixes used to find a Codex session come from the same installed head template
// the launch wrote with, so a customized head still matches.
func TestPromptPrefixesFollowInstalledHead(t *testing.T) {
	goldenConfig(t)
	paths := config.InstallPaths{RulesDir: t.TempDir()}
	testassert.NoErr(t, os.MkdirAll(filepath.Join(paths.RulesDir, "templates", "prompt"), 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(paths.RulesDir, "templates", "prompt", "head.md"), []byte("Custom {{.Kind}} {{.TaskID}}."), 0o600))
	old := currentInstallPaths
	currentInstallPaths = func() (config.InstallPaths, error) { return paths, nil }
	t.Cleanup(func() { currentInstallPaths = old })
	prefixes := codexPromptPrefixes("task-9")
	testassert.False(t, !startsWithAny("Custom start task-9; full instructions", prefixes) || !startsWithAny("执行 Kanban 任务 task-9.", prefixes), "prefixes=%v", prefixes)
}

func TestSizePromptDocumentRequirements(t *testing.T) {
	cases := []struct {
		name    string
		card    string
		wantSub string
	}{
		{
			name:    "scale S",
			card:    "- LANGUAGE: en\n- SIZE: small\n- DIFFICULTY: standard\n- RISK: medium\n- SCALE: S\n",
			wantSub: "This card keeps its plan and records in IMPLEMENTATION and needs a non-empty SUMMARY before completion (SCALE: S).",
		},
		{
			name:    "scale M",
			card:    "- LANGUAGE: en\n- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n",
			wantSub: "This card keeps its plan in plan.md and needs a non-empty report.md before completion (SCALE: M).",
		},
		{
			name:    "legacy small",
			card:    "- LANGUAGE: en\n- SIZE: small\n",
			wantSub: "This card keeps its plan and records in IMPLEMENTATION and needs a non-empty SUMMARY before completion (SIZE: small).",
		},
		{
			name:    "legacy large",
			card:    "- LANGUAGE: en\n- SIZE: large\n",
			wantSub: "This card keeps its plan in plan.md and needs a non-empty report.md before completion (SIZE: large).",
		},
		{
			name:    "missing size falls back to large",
			card:    "- LANGUAGE: en\n",
			wantSub: "This card keeps its plan in plan.md and needs a non-empty report.md before completion (SIZE: large).",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, build := range []func() (string, error){
				func() (string, error) { return startAgentPrompt("20260101-golden-task", goldenPaths, "", tc.card) },
				func() (string, error) {
					return resumeAgentPrompt("20260101-golden-task", "continue", goldenPaths, "working", tc.card)
				},
				func() (string, error) {
					return takeoverAgentPrompt("20260101-golden-task", "continue", goldenPaths, "codex", "working", tc.card)
				},
			} {
				text, err := build()
				testassert.NoErr(t, err)
				testassert.Contains(t, text, tc.wantSub, "prompt missing")
				testassert.False(t, strings.Contains(text, "DIFFICULTY") || strings.Contains(text, "RISK"), "prompt must not mention DIFFICULTY or RISK:\n%s", text)
			}
		})
	}
}

type readyDeadlineBackend struct {
	*renameTestBackend
	read func(context.Context) (string, error)
	fact func(context.Context) (terminal.PaneFacts, error)
	send func(context.Context)
}

func (b *readyDeadlineBackend) ReadOutput(ctx context.Context, conn terminal.Conn, pane string) (string, error) {
	if b.read != nil {
		return b.read(ctx)
	}
	return b.renameTestBackend.ReadOutput(ctx, conn, pane)
}
func (b *readyDeadlineBackend) PaneFacts(ctx context.Context, conn terminal.Conn, pane string) (terminal.PaneFacts, error) {
	if b.fact != nil {
		return b.fact(ctx)
	}
	return b.renameTestBackend.PaneFacts(ctx, conn, pane)
}
func (b *readyDeadlineBackend) DeliverText(ctx context.Context, conn terminal.Conn, pane, text string) error {
	if b.send != nil && strings.HasPrefix(text, "/rename ") {
		b.send(ctx)
	}
	return b.renameTestBackend.DeliverText(ctx, conn, pane, text)
}

func readyDeadlinePlan(t *testing.T) (LaunchPlan, *readyDeadlineBackend) {
	t.Helper()
	b := &readyDeadlineBackend{renameTestBackend: &renameTestBackend{
		name: "deadline-" + terminal.ProjectKey(t.TempDir()), programStatus: true, agentIdentity: true,
		screens: []string{"ready"}, facts: terminal.PaneFacts{Agent: "sample", AgentApp: "sample", AgentStatus: "idle"},
	}}
	terminal.Register(b)
	return LaunchPlan{Launcher: b.name, agent: "sample", programStatusApp: "sample", diagnostics: &launchDiagnostics{},
		Prompt: "task instruction", PromptDelivery: config.PromptDelivery{Mode: "argv", Ready: &config.PromptReady{Match: "ready", TimeoutMS: 15000}},
		rename: sessionRename{command: "/rename {name}"}, warning: func(string) {}}, b
}

func contextBudget(t *testing.T, ctx context.Context, want time.Duration) time.Duration {
	t.Helper()
	deadline, ok := ctx.Deadline()
	testassert.True(t, ok, "observation has no caller deadline")
	remaining := time.Until(deadline)
	testassert.False(t, remaining > want || remaining < want-100*time.Millisecond, "caller budget = %v, want %v", remaining, want)
	return remaining
}

func TestLaunchCommandCap(t *testing.T) {
	testassert.False(t, launchCommandTimeout != 30*time.Second || probe.DefaultCommandTimeout != 10*time.Second, "launch=%v probe=%v", launchCommandTimeout, probe.DefaultCommandTimeout)
	previous := spawnRunnerWithin
	t.Cleanup(func() { spawnRunnerWithin = previous })
	var got time.Duration
	spawnRunnerWithin = func(timeout time.Duration) terminal.Runner {
		got = timeout
		return terminal.SpawnRunner
	}
	boundedSpawnConn(LaunchPlan{})
	testassert.Eq(t, got, 30*time.Second, "spawn command budget")
}

func TestReadyObservationDeadlines(t *testing.T) {
	for _, kind := range []string{"tui", "recognized", "program", "rename"} {
		for _, extended := range []bool{false, true} {
			t.Run(kind+"/"+map[bool]string{false: "default", true: "extended"}[extended], func(t *testing.T) {
				freezeClock(t)
				plan, b := readyDeadlinePlan(t)
				plan.extendedTimeouts = extended
				timeout := plan.launchTimeout(terminal.DefaultReadyTimeout)
				start := nowFn()
				deadline := start.Add(timeout)
				calls := 0
				hang := func(ctx context.Context) {
					calls++
					want := min(30*time.Second, deadline.Sub(nowFn()))
					testassert.False(t, want <= 0 || ctx.Err() != nil, "observation started after its deadline")
					remaining := contextBudget(t, ctx, want)
					// Advance the test clock as though this command waited for
					// cancellation. No wall-clock sleep is needed.
					sleepFn(remaining)
				}
				b.read = func(ctx context.Context) (string, error) { hang(ctx); return "", context.DeadlineExceeded }
				b.fact = func(ctx context.Context) (terminal.PaneFacts, error) {
					hang(ctx)
					return terminal.PaneFacts{}, context.DeadlineExceeded
				}
				var err error
				switch kind {
				case "tui":
					_, err = waitAgentTUI(plan, LaunchOutcome{Pane: "pane"})
				case "recognized":
					b.programStatus = false
					waitAgentRecognized(plan, LaunchOutcome{Pane: "pane"}, deadline)
				case "program":
					err = waitProgramStatus(plan, LaunchOutcome{Pane: "pane"})
				case "rename":
					p, probeErr := newRenameProbe(plan, LaunchOutcome{Pane: "pane"}, "label")
					testassert.NoErr(t, probeErr)
					_, err = p.waitReady(true, func(string) bool { return true })
				}
				testassert.False(t, kind != "recognized" && err == nil, "hung observation succeeded")
				elapsed := nowFn().Sub(start)
				testassert.False(t, calls == 0 || elapsed < timeout || elapsed > timeout+notifyPollInterval, "wait=%v budget=%v calls=%d", elapsed, timeout, calls)
			})
		}
	}
}

func TestRenamePostCompletionWait(t *testing.T) {
	resetLang(t)
	for _, scenario := range []string{"busy-then-ready", "read-errors-then-ready", "draft", "late-echo", "failed-send-echo", "after-argv", "pane"} {
		for _, extended := range []bool{false, true} {
			t.Run(scenario+"/"+map[bool]string{false: "default", true: "extended"}[extended], func(t *testing.T) {
				freezeClock(t)
				plan, b := readyDeadlinePlan(t)
				plan.extendedTimeouts = extended
				var warnings []string
				plan.warning = func(s string) { warnings = append(warnings, s) }
				start := nowFn()
				outcome := LaunchOutcome{Container: "window", Pane: "pane"}
				b.send = func(ctx context.Context) { contextBudget(t, ctx, 30*time.Second) }
				if scenario == "late-echo" || scenario == "failed-send-echo" {
					plan.rename.Complete = "renamed {name}"
				}
				if scenario == "failed-send-echo" {
					b.sendErr = errors.New("send failed")
				}
				if scenario == "after-argv" {
					plan.rename.AfterArgv = true
				}
				if scenario == "pane" {
					plan.PromptDelivery.Mode = "pane"
				}
				waitReads := 0
				b.read = func(context.Context) (string, error) {
					if plan.diagnostics.phase == phaseRenameWait {
						waitReads++
					}
					if len(b.delivered) == 0 {
						return "ready", nil
					}
					if scenario == "read-errors-then-ready" && nowFn().Sub(start) < 4*time.Second {
						return "", errors.New("read unavailable")
					}
					if scenario == "draft" || scenario == "pane" || scenario == "after-argv" {
						return "ready\n/rename label", nil
					}
					if nowFn().Sub(start) >= 4*time.Second && (scenario == "late-echo" || scenario == "failed-send-echo") {
						return "ready\n/rename label\nrenamed label", nil
					}
					return "ready", nil
				}
				b.fact = func(context.Context) (terminal.PaneFacts, error) {
					facts := b.facts
					if len(b.delivered) > 0 && nowFn().Sub(start) < 4*time.Second {
						facts.AgentStatus = "working"
					}
					return facts, nil
				}
				var err error
				if scenario == "after-argv" {
					err = renameAgentSession(plan, outcome, "label")
				} else {
					err = completePaneDelivery(plan, outcome, "label")
				}
				fails := scenario == "draft" || scenario == "failed-send-echo" || scenario == "pane"
				if fails {
					var failure *Error
					testassert.False(t, !errors.As(err, &failure) || failure.Code != "launch.pane_ready_timeout", "error=%v", err)
				} else if err != nil {
					t.Fatal(err)
				}
				wantSends := []string{"/rename label"}
				if !fails && scenario != "after-argv" {
					wantSends = append(wantSends, plan.Prompt)
				}
				testassert.False(t, !slices.Equal(b.delivered, wantSends) || !slices.Equal(warnings, []string{config.Text("launch.rename_unconfirmed")}), "sends=%q warnings=%q", b.delivered, warnings)
				elapsed := nowFn().Sub(start)
				if scenario == "pane" || scenario == "after-argv" {
					testassert.False(t, waitReads != 0 || elapsed != renameCompletionBudget, "unexpected post-completion wait: reads=%d elapsed=%v", waitReads, elapsed)
					testassert.False(t, fails && plan.diagnostics.phase != phaseRenameComplete, "phase=%s", plan.diagnostics.phase)
				} else if fails {
					want := renameCompletionBudget + plan.launchTimeout(terminal.DefaultReadyTimeout)
					testassert.False(t, elapsed != want || waitReads == 0 || plan.diagnostics.phase != phaseRenameWait || !plan.diagnostics.observations.DraftVisible, "elapsed=%v want=%v reads=%d diagnostics=%+v", elapsed, want, waitReads, plan.diagnostics)
				} else if waitReads == 0 || elapsed < 4*time.Second || elapsed >= 4*time.Second+notifyPollInterval {
					t.Fatalf("readiness not awaited: reads=%d elapsed=%v", waitReads, elapsed)
				}
				if scenario == "read-errors-then-ready" {
					o := plan.diagnostics.observations
					testassert.False(t, o.ObserveErrors == 0 || o.LastObserveError != "read unavailable" || o.LastFacts.Status != "idle", "observations=%+v", o)
				}
			})
		}
	}
}

func TestRenameDoesNotQueryFactsAfterReadCancellation(t *testing.T) {
	plan, b := readyDeadlinePlan(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b.read = func(context.Context) (string, error) {
		cancel()
		return "ready", nil
	}
	b.fact = func(context.Context) (terminal.PaneFacts, error) {
		t.Fatal("facts command started after the read exhausted the context")
		return terminal.PaneFacts{}, nil
	}
	p, err := newRenameProbe(plan, LaunchOutcome{Pane: "pane"}, "label")
	testassert.NoErr(t, err)
	_, ready, _, ok := p.observe(ctx)
	testassert.False(t, !ok || ready || plan.diagnostics.observations.LastObserveError != context.Canceled.Error(), "ready=%t ok=%t observations=%+v", ready, ok, plan.diagnostics.observations)
}
