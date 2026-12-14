package launch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

const nativeResumeNewSessionKey = "launch.native_resume_new_session"

func TestNativeResumeNewSessionTextNamesTheAgent(t *testing.T) {
	for _, lang := range []string{"en", "cn", "ja"} {
		t.Run(lang, func(t *testing.T) {
			text := i18n.Text(lang, nativeResumeNewSessionKey, "opencode")
			testassert.False(t, text == nativeResumeNewSessionKey || !strings.Contains(text, "opencode"), "the text lacks the agent name: %s", text)
		})
	}
}

// resumeStoppedExecutor starts a card with the given claude session definition,
// marks its executor stopped, resumes it natively with --json, and returns the
// launch_warning messages of the resume and the credential of the stopped
// execution.
func resumeStoppedExecutor(t *testing.T, slug string, session *config.AgentSessionDefinition) ([]string, remote.Credential) {
	t.Helper()
	service, card, _ := remoteGitFixture(t, slug)
	if session != nil {
		def := config.AgentFor("claude")
		def.Session = *session
		installGlobalAgentDef(t, "claude", def)
	}
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g1"))
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", card.TaskID)))
	prior := markRemoteExecutorStopped(t, service, card.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g2"))
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{"--json", card.TaskID, "--message", "Continue after the stop"})
	})
	testassert.Eq(t, code, 0, "resume: code=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	current, found, err := service.Credential(card.TaskID)
	testassert.False(t, err != nil || !found || current.Generation != prior.Generation+1, "the resume started no new generation: %+v %v", current, err)
	var result struct {
		Notices []command.Notice `json:"notices"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("result: %v\n%s", err, stdout)
	}
	var warnings []string
	for _, notice := range result.Notices {
		if notice.Code == "launch_warning" {
			warnings = append(warnings, notice.Message)
		}
	}
	return warnings, prior
}

func TestNativeResumeOfNoneSessionAgentWarnsAboutTheNewSession(t *testing.T) {
	skipOnWindows(t)
	warnings, _ := resumeStoppedExecutor(t, "native-resume-none", &config.AgentSessionDefinition{Mode: "none"})
	want := config.Text(nativeResumeNewSessionKey, "claude")
	count := 0
	for _, message := range warnings {
		if message == want {
			count++
		}
	}
	testassert.Eq(t, count, 1, "launch warnings %q, want exactly one %q", warnings, want)
}

func TestNativeResumeOfResumableAgentDoesNotWarnAboutANewSession(t *testing.T) {
	skipOnWindows(t)
	warnings, _ := resumeStoppedExecutor(t, "native-resume-resumable", nil)
	want := config.Text(nativeResumeNewSessionKey, "claude")
	testassert.False(t, slices.Contains(warnings, want), "a resumable agent warned about a new session: %q", warnings)
}

// A resume request for an agent without a restorable session expands the start
// template without a session reference instead of failing.
func TestResumeArgumentsOfNoneSessionAgentUseTheStartTemplate(t *testing.T) {
	def := config.AgentFor("claude")
	def.Session = config.AgentSessionDefinition{Mode: "none"}
	installGlobalAgentDef(t, "claude", def)
	cfg := config.DefaultConfig()
	session := AgentSession{Agent: "claude", Reference: "terminal-marker"}
	start, err := expandAgentInvocation("claude", "model", "high", session, false, cfg)
	testassert.NoErr(t, err)
	resumed, err := expandAgentInvocation("claude", "model", "high", session, true, cfg)
	testassert.NoErr(t, err)
	testassert.False(t, !slices.Equal(resumed, start) || slices.Contains(resumed, "terminal-marker") || slices.Contains(resumed, "--resume"), "resume arguments %q, want the start arguments %q without a session reference", resumed, start)
}

// makeBacklog creates a card that stays in backlog; ready also writes the
// contract and review records the todo gate requires.
func makeBacklog(t *testing.T, root, slug string, ready bool) (string, string) {
	t.Helper()
	path, err := board.NewTask(root, "chore", slug, "任务 "+slug, "en", false)
	testassert.NoErr(t, err)
	document := filepath.Join(path, "spec.md")
	if ready {
		makeReady(t, document)
	}
	return filepath.Base(path), document
}

func replaceInFile(t *testing.T, path, old, updated string) {
	t.Helper()
	text := mustRead(t, path)
	testassert.Contains(t, text, old, "%s does not contain %q", path, old)
	testkit.WriteFile(t, path, strings.Replace(text, old, updated, 1))
}

func boardStates(t *testing.T, root string) map[string][]string {
	t.Helper()
	states := map[string][]string{}
	for _, state := range board.States {
		entries, err := os.ReadDir(filepath.Join(root, state))
		testassert.NoErr(t, err)
		for _, entry := range entries {
			states[state] = append(states[state], entry.Name())
		}
	}
	return states
}

func TestStartOrchestratorLaunchesSessionWithoutBoardWrites(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	firstID, _ := makeTodo(t, root, "orchestrate-first")
	secondID, _ := makeBacklog(t, root, "orchestrate-second", true)
	before := boardStates(t, root)

	oldCreate := createTaskFile
	var body, prefix, taskFile string
	createTaskFile = func(text, name string, trailer process.TaskFileTrailer) (string, error) {
		body, prefix = text, name
		path, err := oldCreate(text, name, trailer)
		taskFile = path
		return path, err
	}
	t.Cleanup(func() { createTaskFile = oldCreate })

	result, err := startOrchestratorLocal(OrchestrateRequest{
		Root: root, References: []string{secondID, firstID},
		Handover: "Run the second card first; both may run in parallel.", Agent: "claude", Launcher: "tmux",
	})
	testassert.NoErr(t, err)
	testassert.False(t, result.Agent != "claude" || result.Launcher != "tmux" || !strings.Contains(result.Address, ":"), "result=%+v", result)
	testassert.False(t, len(result.Tasks) != 2 || result.Tasks[0].TaskID != secondID || result.Tasks[0].State != "backlog" || result.Tasks[1].TaskID != firstID, "tasks lost the plan order: %+v", result.Tasks)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(taskFile)), "task file handed to the agent must stay")
	testassert.True(t, strings.HasPrefix(prefix, "kander-orchestrate-"+secondID+"-"), "prefix=%s", prefix)
	for _, want := range []string{secondID, firstID, "Run the second card first", "Orchestrator Sessions", `"en"`} {
		testassert.Contains(t, body, want, "prompt is missing")
	}
	testassert.False(t, strings.Index(body, secondID) > strings.Index(body, firstID), "prompt lost the plan order:\n%s", body)
	testassert.Contains(t, mustRead(t, filepath.Join(root, "tmux.log")), "or-"+secondID, "tmux")
	testassert.True(t, strings.Contains(lastCommand(t, root), "claude"), "command=%s", lastCommand(t, root))
	after := boardStates(t, root)
	for _, state := range board.States {
		testassert.Eq(t, strings.Join(before[state], ","), strings.Join(after[state], ","), "orchestrate changed board state")
	}
}

func TestStartOrchestratorLaunchesSingleCard(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	for _, state := range []string{"backlog", "todo"} {
		t.Run(state, func(t *testing.T) {
			root, _, _ := setupBoard(t)
			loadEffective = func() (*config.Config, error) {
				return envConfig("codex", "tmux", map[string]string{"large": "grok", "small": "codex"}), nil
			}
			var id, document string
			if state == "backlog" {
				id, document = makeBacklog(t, root, "orchestrate-single", true)
			} else {
				id, document = makeTodo(t, root, "orchestrate-single")
			}
			before := mustRead(t, document)
			result, err := startOrchestratorLocal(OrchestrateRequest{
				Root: root, References: []string{id}, Handover: "Start and monitor this card until it is done.",
			})
			testassert.NoErr(t, err)
			testassert.False(t, result.Agent != "grok" || result.Launcher != "tmux" || !strings.Contains(result.Address, ":"), "result=%+v", result)
			testassert.False(t, len(result.Tasks) != 1 || result.Tasks[0] != (OrchestrateTask{TaskID: id, State: state}), "tasks=%+v", result.Tasks)
			testassert.Eq(t, mustRead(t, document), before, "starting the orchestrator changed the card")
		})
	}
}

func TestStartOrchestratorUsesTheLargeAgentAndExpandsTaskGroups(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	loadEffective = func() (*config.Config, error) {
		return envConfig("codex", "tmux", map[string]string{"large": "grok", "small": "codex"}), nil
	}
	group := time.Now().Format("20060102") + "-orchestrate-group"
	for _, slug := range []string{"orchestrate-member-a", "orchestrate-member-b"} {
		_, document := makeBacklog(t, root, slug, true)
		replaceInFile(t, document, "- TASK_GROUP:", "- TASK_GROUP: "+group)
	}
	result, err := startOrchestratorLocal(OrchestrateRequest{Root: root, References: []string{group}, Handover: "Orchestrate the group."})
	testassert.NoErr(t, err)
	testassert.False(t, result.Agent != "grok" || len(result.Tasks) != 2 || result.Tasks[0].TaskGroup != group, "result=%+v", result)
}

func TestStartOrchestratorRejectsInvalidTaskSets(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	readyID, _ := makeTodo(t, root, "orchestrate-ready")
	otherID, _ := makeTodo(t, root, "orchestrate-other")
	draftID, _ := makeBacklog(t, root, "orchestrate-draft", false)
	startedID, _ := makeTodo(t, root, "orchestrate-started")
	loaded, err := board.LoadBoard(root)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(board.MoveEntry(loaded.Entries[startedID], root, "working")))
	emptyGroup := time.Now().Format("20060102") + "-empty-orchestrate-group"
	cases := []struct {
		name       string
		references []string
		want       string
	}{
		{"empty", nil, "需要至少一张任务卡"},
		{"repeated", []string{readyID, otherID, readyID}, "被重复指定"},
		{"started", []string{startedID}, "位于 working"},
		{"draft", []string{draftID}, "尚不能进入 todo"},
		{"group", []string{readyID, emptyGroup}, "没有成员卡"},
		{"missing", []string{readyID, time.Now().Format("20060102") + "-missing-task"}, "任务不存在"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testassert.ErrContains(t, testassert.ErrOf(startOrchestratorLocal(OrchestrateRequest{Root: root, References: tc.references, Handover: "plan"})), tc.want)
		})
	}
	testassert.Err(t, testassert.ErrOf(startOrchestratorLocal(OrchestrateRequest{Root: root, References: []string{readyID, otherID}})), "an empty handover must be rejected")
	testassert.Err(t, testassert.ErrOf(os.Stat(filepath.Join(root, "tmux.log"))), "a rejected task set must not create a container")
}

func TestStartOrchestratorFailureClosesTheContainerAndTaskFile(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	firstID, _ := makeTodo(t, root, "orchestrate-fail-first")
	secondID, _ := makeTodo(t, root, "orchestrate-fail-second")
	oldCreate := createTaskFile
	var taskFile string
	createTaskFile = func(text, name string, trailer process.TaskFileTrailer) (string, error) {
		path, err := oldCreate(text, name, trailer)
		taskFile = path
		return path, err
	}
	t.Cleanup(func() { createTaskFile = oldCreate })
	t.Setenv("KANBAN_TMUX_RESPAWN_FAIL", "1")
	testassert.Err(t, testassert.ErrOf(startOrchestratorLocal(OrchestrateRequest{Root: root, References: []string{firstID, secondID}, Handover: "plan", Agent: "claude", Launcher: "tmux"})), "expected the launch to fail")
	if kill, err := os.ReadFile(filepath.Join(root, "tmux.log.kill")); err != nil || !strings.Contains(string(kill), "kill-window") {
		t.Fatalf("created window was not closed: %q %v", kill, err)
	}
	if _, err := os.Stat(taskFile); taskFile == "" || !os.IsNotExist(err) {
		t.Fatalf("failed launch left task file %q", taskFile)
	}
}

func TestOrchestratorPromptFallsBackToConfiguredLanguageWhenCardsDisagree(t *testing.T) {
	setupBoard(t)
	paths := config.InstallPaths{RulesDir: filepath.Join(t.TempDir(), "rules")}
	tasks := []OrchestrateTask{{TaskID: "a"}, {TaskID: "b"}}
	body, err := orchestratorAgentPrompt(tasks, []string{"- LANGUAGE: ja\n", "- LANGUAGE: ja\n"}, "plan", paths)
	testassert.False(t, err != nil || !strings.Contains(body, `"ja"`), "shared language: err=%v\n%s", err, body)
	body, err = orchestratorAgentPrompt(tasks, []string{"- LANGUAGE: ja\n", "- LANGUAGE: en\n"}, "plan", paths)
	testassert.False(t, err != nil || !strings.Contains(body, `"zh-CN"`), "mixed languages must use the configured agent language: err=%v\n%s", err, body)
}

func TestOrchestratorWindowNameIsBounded(t *testing.T) {
	testassert.Eq(t, orchestratorWindowName("20260913-short-task"), "or-20260913-short-task", "name")
	name := orchestratorWindowName("20260913-" + strings.Repeat("a", 80) + "-task")
	testassert.False(t, len([]rune(name)) > 50 || strings.HasSuffix(name, "-"), "name=%s", name)
	stem := "20260913-" + strings.Repeat("a", 37)
	got, want := orchestratorWindowName(stem+"-task"), "or-"+stem
	testassert.False(t, got != want, "label trimmed at a dash: got %q, want %q", got, want)
}

func TestRunOrchestrateRequiresTasksAndHandover(t *testing.T) {
	setupBoard(t)
	testassert.Eq(t, RunOrchestrateRemote([]string{"--message", "plan"}), 2, "missing tasks: code")
	testassert.NotEq(t, RunOrchestrateRemote([]string{"20260913-a-task", "20260913-b-task"}), 0, "missing handover must fail")
	out, _, err := capture(t, func() error {
		if code := RunOrchestrateRemote([]string{"--help"}); code != 0 {
			return launchError("help exit "+itoa(code), "help exit "+itoa(code))
		}
		return nil
	})
	testassert.False(t, err != nil || !strings.Contains(out, "--message-file"), "help=%s err=%v", out, err)
}

// pinCard adds header pin lines after RESULT.
func pinCard(t *testing.T, path, lines string) {
	t.Helper()
	text := mustRead(t, path)
	testassert.Contains(t, text, "- RESULT:\n", "no RESULT line in")
	testkit.WriteFile(t, path, strings.Replace(text, "- RESULT:\n", "- RESULT:\n"+lines, 1))
}

func workingSpec(root, todoPath string) string {
	return filepath.Join(root, "working", filepath.Base(filepath.Dir(todoPath)), "spec.md")
}

func TestResolveExecutionUnpinnedMatchesConfiguration(t *testing.T) {
	cfg := envConfig("codex", "tmux", map[string]string{"routine": "claude", "standard": "claude", "hard": "codex", "frontier": "codex"})
	cards := map[string]string{
		"current": "# Card\n\n- TYPE: Chore\n- SIZE: small\n- OWNER: claude\n- SESSION: claude abc\n- WINDOW: tmux:$1:@2:%3\n- RESULT:\n\n## GOAL\n\n- EXEC_AGENT: grok\n",
		"legacy":  "# 旧卡\n\n- 负责人: claude\n- 会话: claude abc\n- 窗口:\n- 开始时间:\n- 完成时间:\n",
		"no-ids":  "# 旧卡\n\n- 负责人:\n- 开始时间:\n- 完成时间:\n",
	}
	for name, text := range cards {
		for _, tier := range config.ExecutionTiers {
			configured, _ := config.KanbanAgentFor(cfg, tier)
			for _, tc := range []struct {
				agent string
				mode  execMode
				want  string
			}{
				{"", execStart, configured},
				{"grok", execStart, "grok"},
				{"pi", execTakeover, "pi"},
				{"claude", execContinue, "claude"},
			} {
				choice, err := resolveExecution(cfg, text, tier, tc.agent, tc.mode)
				testassert.NoErr(t, err, "%s/%s/%v: %v", name, tier, tc.mode, err)
				entry := cfg.Models.Kanban[tc.want]
				want := execChoice{Agent: tc.want, Model: config.KanbanModelFor(entry, tier), Effort: config.KanbanEffortFor(entry, tier)}
				testassert.Eq(t, choice, want, "%s/%s/%v: choice=%+v want %+v", name, tier, tc.mode, choice, want)
				testassert.Eq(t, choice.record, "", "%s: unpinned card gained a record: %q", name, choice.record)
			}
		}
	}
}

func TestStartPinnedCardUsesCardValuesAndRecordsSources(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, fakeBin := setupBoard(t)
	cfg := envConfig("codex", "tmux", nil)

	fullID, fullPath := makeTodo(t, root, "pin-full")
	pinCard(t, fullPath, "- EXEC_AGENT: claude\n- EXEC_MODEL: my_model-1\n- EXEC_EFFORT: max\n")
	preview, err := localPreviewStart(root, fullID)
	testassert.False(t, err != nil || preview.Agent != "claude", "preview=%+v err=%v", preview, err)
	testassert.NoErr(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "", "", fullID) })))
	cmd := lastCommand(t, root)
	testassert.False(t, !strings.Contains(cmd, filepath.Join(fakeBin, "claude")) || !strings.Contains(cmd, "--model my_model-1 --effort max"), "command=%s", cmd)
	testassert.Contains(t, mustRead(t, workingSpec(root, fullPath)), "- EXEC_EFFORT: max\n- EXEC_RESOLVED: agent=claude(forced) model=my_model-1(forced) effort=max(forced)\n", "card")

	partialID, partialPath := makeTodo(t, root, "pin-partial")
	pinCard(t, partialPath, "- EXEC_AGENT: claude\n")
	testassert.NoErr(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "claude", "", partialID) })))
	entry := cfg.Models.Kanban["claude"]
	want := "- EXEC_RESOLVED: agent=claude(forced) model=" + config.KanbanModelFor(entry, "standard") + "(config:standard) effort=" + config.KanbanEffortFor(entry, "standard") + "(config:standard)\n"
	testassert.Contains(t, mustRead(t, workingSpec(root, partialPath)), want, "card")

	// A card that pins only a reviewer still records how its executor was chosen.
	cliID, cliPath := makeTodo(t, root, "pin-cli")
	pinCard(t, cliPath, "- REVIEW_PMQA_AGENT: grok\n")
	testassert.NoErr(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "cursor", "", cliID) })))
	cursor := cfg.Models.Kanban["cursor"]
	want = "- EXEC_RESOLVED: agent=cursor(cli) model=" + config.KanbanModelFor(cursor, "standard") + "(config:standard) effort=N/A\n"
	testassert.Contains(t, mustRead(t, workingSpec(root, cliPath)), want, "card")
}

func TestStartPinConflictsFailBeforeSideEffects(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	cases := []struct {
		slug, pins, agent, want string
	}{
		{"cli-conflict", "- EXEC_AGENT: claude\n", "codex", "--agent"},
		{"model-without-agent", "- EXEC_MODEL: m1\n", "", "EXEC_AGENT"},
		{"effort-unsupported", "- EXEC_AGENT: cursor\n- EXEC_EFFORT: high\n", "", "EXEC_EFFORT"},
		{"model-unsupported", "- EXEC_AGENT: droid\n- EXEC_MODEL: m1\n", "", "EXEC_MODEL"},
		{"unknown-agent", "- EXEC_AGENT: my_agent\n", "", "my_agent"},
		{"option-like-model", "- EXEC_AGENT: claude\n- EXEC_MODEL: --yolo\n", "", "--yolo"},
		{"duplicate", "- EXEC_AGENT: claude\n- EXEC_AGENT: codex\n", "", "EXEC_AGENT"},
	}
	before := mustRead(t, filepath.Join(root, "tmux.log"))
	for _, tc := range cases {
		id, path := makeTodo(t, root, tc.slug)
		pinCard(t, path, tc.pins)
		original := mustRead(t, path)
		testassert.ErrContains(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, tc.agent, "", id) })), tc.want)
		testassert.Eq(t, mustRead(t, path), original, "%s: card changed", tc.slug)
	}
	testassert.Eq(t, mustRead(t, filepath.Join(root, "tmux.log")), before, "a rejected start reached the launcher")
}

func TestExecutionRecordMarksAModelTheAgentDropsNotApplicable(t *testing.T) {
	cfg := envConfig("codex", "tmux", nil)
	cfg.Models.Kanban["droid"] = map[string]string{"hard_model": "never-passed", "standard_model": ""}
	text := "# Card\n\n- SIZE: large\n- RESULT:\n- EXEC_AGENT: droid\n\n## GOAL\n"
	choice, err := resolveExecution(cfg, text, "hard", "", execStart)
	testassert.NoErr(t, err)
	testassert.Eq(t, choice.record, "agent=droid(forced) model=N/A effort=N/A", "record")
}

func TestPinnedCustomAgentWithUnderscoreIsAccepted(t *testing.T) {
	installGlobalAgent(t, "my_agent", map[string]any{
		"path":    "my-agent",
		"args":    map[string]any{"start": []string{"--model", "{model}", "--effort", "{effort}"}, "resume": []string{}},
		"session": map[string]any{"mode": "none"},
	})
	cfg := envConfig("codex", "tmux", nil)
	text := "# Card\n\n- SIZE: large\n- RESULT:\n- EXEC_AGENT: my_agent\n- EXEC_MODEL: org_model.v2\n- EXEC_EFFORT: high\n\n## GOAL\n"
	choice, err := resolveExecution(cfg, text, "hard", "", execStart)
	testassert.NoErr(t, err)
	testassert.False(t, choice.Agent != "my_agent" || choice.Model != "org_model.v2" || choice.Effort != "high", "choice=%+v", choice)
	testassert.Eq(t, choice.record, "agent=my_agent(forced) model=org_model.v2(forced) effort=high(forced)", "record")
}

// plainAgent is a custom agent without an OSC 7501 declaration.
func plainAgent(bin string) config.AgentDefinition {
	return config.AgentDefinition{
		Path:    filepath.Join(bin, "claude"),
		Args:    config.AgentArgs{Start: []string{"--interactive"}, Resume: []string{"--interactive", "--resume", "{session=}"}},
		Session: config.AgentSessionDefinition{Mode: "generated"},
	}
}

// programStatusFixture prepares a board whose configuration knows the
// undeclared agent plaincli; launcher picks the configured launcher.
func programStatusFixture(t *testing.T, launcher string) (root, bin string, cfg *config.Config) {
	t.Helper()
	testkit.SkipOnWindows(t, "the fake hc of this fixture is a POSIX shell script")
	root, _, bin = setupBoard(t)
	installGlobalAgentDef(t, "plaincli", plainAgent(bin))
	cfg = envConfig("plaincli", launcher, nil)
	cfg.ChatAgent = "plaincli"
	loadEffective = func() (*config.Config, error) { return cfg, nil }
	return root, bin, cfg
}

// herdr-core runs an agent it cannot identify: one without a declaration and
// one that declares it does not report both start, with the prompt in argv and
// no wait for a program status report.
func TestHerdrCoreStartsAgentWithoutReports(t *testing.T) {
	for _, agent := range []string{"plaincli", "quietcli"} {
		t.Run(agent, func(t *testing.T) {
			root, bin, _ := programStatusFixture(t, "herdr-core")
			quiet := plainAgent(bin)
			quiet.ProgramStatus = &config.ProgramStatus{Reports: false}
			installGlobalAgentDef(t, "quietcli", quiet)
			log, _ := writeStatefulHC(t, bin, root)
			t.Setenv("HC_TERMINAL_ID", "")
			taskID, _ := makeTodo(t, root, "pstatus-"+agent)
			if _, _, err := capture(t, func() error { return commandStart(root, agent, "herdr-core", taskID) }); err != nil {
				t.Fatalf("start: %v\n%s", err, mustRead(t, log))
			}
			snapshot, err := board.ReadSnapshot(root, taskID)
			testassert.False(t, err != nil || snapshot.Entry.State != "working" || board.MetadataFrom(snapshot.Text, board.FieldWindow) != "herdr-core:t8", "state=%s err=%v text=%s", snapshot.Entry.State, err, snapshot.Text)
			calls := mustRead(t, log)
			testassert.False(t, !strings.Contains(calls, "&& exec ") || !strings.Contains(calls, "UTF-8"), "the agent command does not carry the prompt:\n%s", calls)
		})
	}
}

// writeStatefulHC installs an hc that opens terminal t8, answers get with the
// file named by the get argument of the test, and records every call.
func writeStatefulHC(t *testing.T, bin, root string) (log, getFile string) {
	t.Helper()
	log = filepath.Join(root, "hc.log")
	getFile = filepath.Join(root, "hc.get")
	script := `#!/bin/sh
printf '%s\n' "$*" >> ` + process.AgentPath(log) + `
case "$1" in
run) printf '%s\n' '{"address":"t8","agent":"sh","state":"live","turn":0}' ;;
read) printf '%s\n' '{"complete":true,"how":"screen","text":"$ "}' ;;
get)
  if [ -f ` + process.AgentPath(getFile) + ` ]; then cat ` + process.AgentPath(getFile) + `; else
  printf '%s\n' '{"address":"t8","labels":{},"reported":false,"state":"live","status":null}'; fi ;;
ls) printf '%s\n' '{"hidden_finished":0,"terminals":[{"address":"t8","state":"live"}]}' ;;
kill|rm) printf '%s\n' '{"error":{"kind":"not_found","message":"t8 was removed"}}' >&2; exit 3 ;;
send) printf 'send-env[%s] %s\n' "$HC_TERMINAL_ID" "$4" >> ` + process.AgentPath(log) + `; printf '{}\n' ;;
*) printf '{}\n' ;;
esac
`
	testassert.NoErr(t, os.WriteFile(filepath.Join(bin, "hc"), []byte(script), 0o755))
	return log, getFile
}

func reportApp(t *testing.T, getFile, app string) {
	t.Helper()
	body := `{"address":"t8","labels":{},"reported":true,"state":"live","status":{"app":"` + app + `","state":"idle"}}`
	testassert.NoErr(t, os.WriteFile(getFile, []byte(body+"\n"), 0o600))
}

// hc tags text sent from inside an hc terminal as <hc from="...">, so an agent
// reads the pane prompt as another terminal's message. The prompt delivery
// must run hc without the calling terminal, while the other sends may keep it.
func TestHerdrCorePaneDeliveryDropsCallerTerminal(t *testing.T) {
	root, bin, _ := programStatusFixture(t, "herdr-core")
	installGlobalAgentDef(t, "panecore", paneCoreAgent(bin))
	log, getFile := writeStatefulHC(t, bin, root)
	reportApp(t, getFile, "panecore-app")
	t.Setenv("HC_TERMINAL_ID", "t2b")
	taskID, _ := makeTodo(t, root, "pstatus-pane-env")
	if _, _, err := capture(t, func() error { return commandStart(root, "panecore", "herdr-core", taskID) }); err != nil {
		t.Fatalf("start: %v\n%s", err, mustRead(t, log))
	}
	var prompts []string
	for _, line := range strings.Split(mustRead(t, log), "\n") {
		if strings.HasPrefix(line, "send-env[") && strings.Contains(line, "UTF-8") {
			prompts = append(prompts, line)
		}
	}
	testassert.False(t, len(prompts) != 1 || !strings.HasPrefix(prompts[0], "send-env[] "), "prompt sends=%q", prompts)
}

// A herdr-core start opens a parentless terminal that inherits the Kander
// environment, runs the agent by its resolved absolute path, records WINDOW
// as herdr-core:<terminal>, and stores the session in the terminal label.
func TestHerdrCoreStartRecordsTerminal(t *testing.T) {
	root, bin, _ := programStatusFixture(t, "herdr-core")
	log, _ := writeStatefulHC(t, bin, root)
	t.Setenv("KANDER_CONFIG", filepath.Join(root, "custom-config.json"))
	t.Setenv("KANBAN_DIR", root)
	// Without a calling terminal the launch copies no placement labels, so
	// a run inside an hc terminal cannot add a get call before run.
	t.Setenv("HC_TERMINAL_ID", "")
	taskID, _ := makeTodo(t, root, "pstatus-launch")
	if _, _, err := capture(t, func() error { return commandStart(root, "claude", "herdr-core", taskID) }); err != nil {
		t.Fatalf("start: %v\n%s", err, mustRead(t, log))
	}
	snapshot, err := board.ReadSnapshot(root, taskID)
	testassert.NoErr(t, err)
	testassert.False(t, snapshot.Entry.State != "working" || board.MetadataFrom(snapshot.Text, board.FieldWindow) != "herdr-core:t8", "state=%s text=%s", snapshot.Entry.State, snapshot.Text)
	calls := strings.Split(strings.TrimSpace(mustRead(t, log)), "\n")
	run := calls[0]
	for _, want := range []string{"run --bg --no-parent --rm --json --cwd " + filepath.Dir(root) + " --name ", " --label kander.window=kb-",
		" -- /usr/bin/env PATH=", " KANBAN_DIR=" + root, " KANDER_CONFIG=" + filepath.Join(root, "custom-config.json"), " /bin/sh"} {
		testassert.Contains(t, run, want, "run call")
	}
	claude, err := filepath.Abs(filepath.Join(bin, "claude"))
	testassert.NoErr(t, err)
	var sent, labeled bool
	for _, call := range calls {
		sent = sent || strings.HasPrefix(call, "send --json t8 cd -- ") && strings.Contains(call, "&& exec env ") && strings.Contains(call, " "+claude+" ")
		labeled = labeled || strings.HasPrefix(call, "label --json t8 kander.session=")
	}
	testassert.False(t, !sent || !labeled, "agent command or session label missing:\n%s", strings.Join(calls, "\n"))
}

func paneCoreAgent(bin string) config.AgentDefinition {
	def := paneAgentDef(filepath.Join(bin, "claude"))
	def.PromptDelivery.Ready.TimeoutMS = 400
	def.ProgramStatus = &config.ProgramStatus{Reports: true, App: "panecore-app"}
	return def
}

// Pane delivery waits for the first OSC 7501 report of the declared app and
// never reads the screen for readiness; an unreported terminal or another app
// fails the start the way a pane that never became ready does.
func TestHerdrCorePaneDeliveryWaitsForProgramStatus(t *testing.T) {
	for _, tc := range []struct {
		name, app string
		wantErr   string
	}{
		{"reported", "panecore-app", ""},
		{"other app", "codex", "program_status.app_mismatch"},
		{"never reported", "", "program_status.ready_timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, bin, _ := programStatusFixture(t, "herdr-core")
			installGlobalAgentDef(t, "panecore", paneCoreAgent(bin))
			log, getFile := writeStatefulHC(t, bin, root)
			if tc.app != "" {
				reportApp(t, getFile, tc.app)
			}
			taskID, _ := makeTodo(t, root, "pstatus-pane")
			_, _, err := capture(t, func() error { return commandStart(root, "panecore", "herdr-core", taskID) })
			calls := mustRead(t, log)
			prompted := strings.Contains(calls, "send --json t8 ") && strings.Contains(calls, "UTF-8")
			if tc.wantErr == "" {
				testassert.False(t, err != nil || !prompted, "err=%v calls=\n%s", err, calls)
				return
			}
			var want string
			if tc.wantErr == "program_status.app_mismatch" {
				want = config.Text(tc.wantErr, "t8", tc.app, "panecore", "panecore-app")
			} else {
				want = config.Text(tc.wantErr, "t8", "panecore")
			}
			testassert.False(t, err == nil || !strings.Contains(err.Error(), want) || prompted, "err=%v prompted=%v", err, prompted)
			testassert.Contains(t, calls, "kill --json t8", "terminal not closed after the failed delivery")
			snapshot, readErr := board.ReadSnapshot(root, taskID)
			testassert.False(t, readErr != nil || snapshot.Entry.State != "todo", "card not rolled back: %+v %v", snapshot.Entry, readErr)
		})
	}
}

// The TUI start preview accepts an agent without reports on herdr-core.
func TestHerdrCorePreviewStartAcceptsAgentWithoutReports(t *testing.T) {
	root, _, _ := programStatusFixture(t, "herdr-core")
	path, err := board.NewTask(root, "chore", "pstatus-preview", "任务 pstatus-preview", "en", false)
	testassert.NoErr(t, err)
	preview, err := localPreviewStart(root, filepath.Base(path))
	testassert.False(t, err != nil || preview.Agent != "plaincli" || preview.Launcher != "herdr-core", "preview=%+v err=%v", preview, err)
}
