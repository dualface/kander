package launch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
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

func replaceInFile(t *testing.T, path, old, updated string) {
	t.Helper()
	text := readCardSpec(t, path)
	testassert.Contains(t, text, old, "%s does not contain %q", path, old)
	writeCardSpec(t, path, strings.Replace(text, old, updated, 1))
}

func pinCard(t *testing.T, path, lines string) {
	t.Helper()
	text := readCardSpec(t, path)
	testassert.Contains(t, text, "- RESULT:\n", "no RESULT line in")
	writeCardSpec(t, path, strings.Replace(text, "- RESULT:\n", "- RESULT:\n"+lines, 1))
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

func plainAgent(bin string) config.AgentDefinition {
	return config.AgentDefinition{
		Path:    filepath.Join(bin, "claude"),
		Args:    config.AgentArgs{Start: []string{"--interactive"}, Resume: []string{"--interactive", "--resume", "{session=}"}},
		Session: config.AgentSessionDefinition{Mode: "generated"},
	}
}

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
			snapshot, err := boardtest.ReadSnapshot(root, taskID)
			testassert.False(t, err != nil || snapshot.Entry.State != "working" || board.MetadataFrom(snapshot.Text, board.FieldWindow) != "herdr-core:t8", "state=%s err=%v text=%s", snapshot.Entry.State, err, snapshot.Text)
			calls := mustRead(t, log)
			testassert.False(t, !strings.Contains(calls, "&& exec ") || !strings.Contains(calls, "UTF-8"), "the agent command does not carry the prompt:\n%s", calls)
		})
	}
}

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

func TestHerdrCoreStartRecordsTerminal(t *testing.T) {
	root, bin, _ := programStatusFixture(t, "herdr-core")
	log, _ := writeStatefulHC(t, bin, root)
	t.Setenv("KANDER_CONFIG", filepath.Join(root, "custom-config.json"))
	t.Setenv("KANBAN_DIR", root)

	t.Setenv("HC_TERMINAL_ID", "")
	taskID, _ := makeTodo(t, root, "pstatus-launch")
	if _, _, err := capture(t, func() error { return commandStart(root, "claude", "herdr-core", taskID) }); err != nil {
		t.Fatalf("start: %v\n%s", err, mustRead(t, log))
	}
	snapshot, err := boardtest.ReadSnapshot(root, taskID)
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
			snapshot, readErr := boardtest.ReadSnapshot(root, taskID)
			testassert.False(t, readErr != nil || snapshot.Entry.State != "todo", "card not rolled back: %+v %v", snapshot.Entry, readErr)
		})
	}
}

func TestHerdrCorePreviewStartAcceptsAgentWithoutReports(t *testing.T) {
	root, _, _ := programStatusFixture(t, "herdr-core")
	path, err := boardtest.NewTask(root, "chore", "pstatus-preview", "任务 pstatus-preview", "en", false)
	testassert.NoErr(t, err)
	preview, err := localPreviewStart(root, filepath.Base(path))
	testassert.False(t, err != nil || preview.Agent != "plaincli" || preview.Launcher != "herdr-core", "preview=%+v err=%v", preview, err)
}
