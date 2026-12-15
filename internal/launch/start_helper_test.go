package launch

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/terminal/builtin"
	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

var testBeginStartFn = board.BeginTaskStart

// selectTodoForTest resolves one explicit todo card or prompts on stdin for
// tests that drive the local launch harness.
func selectTodoForTest(b board.Board, task string) (board.Entry, error) {
	if task != "" {
		entry, err := board.Locate(b, task)
		if err != nil {
			return board.Entry{}, err
		}
		if entry.State != "todo" {
			return board.Entry{}, launchError("launch.start_only_accepts_tasks_in_todo_is_in", entry.TaskID, entry.State)
		}
		return entry, nil
	}
	var candidates []board.Entry
	for _, entry := range b.Entries {
		if entry.State == "todo" {
			candidates = append(candidates, entry)
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].TaskID < candidates[j].TaskID })
	if len(candidates) == 0 {
		return board.Entry{}, launchError("launch.no_tasks_in_todo")
	}
	for i, entry := range candidates {
		text, err := board.ReadDocument(entry)
		if err != nil {
			return board.Entry{}, err
		}
		fmt.Printf("%d. %s\t%s\n", i+1, entry.TaskID, board.TitleFrom(text))
	}
	reader := bufio.NewReader(os.Stdin)
	for {
		fmt.Print(t("board.choose_a_task_number"))
		line, err := reader.ReadString('\n')
		if err != nil {
			return board.Entry{}, launchError("board.no_task_selected_specify_task_id")
		}
		n, convErr := strconv.Atoi(strings.TrimSpace(line))
		if convErr == nil && n >= 1 && n <= len(candidates) {
			return candidates[n-1], nil
		}
		fmt.Print(t("board.enter_a_number_from_1_to", strconv.Itoa(len(candidates))))
	}
}

// localPreviewStart drives the live execution-resolution and launcher-preflight
// functions against a test board directory without a server.
func localPreviewStart(root, taskID string) (preview StartPreview, err error) {
	var warnings board.WarningLog
	defer func() { preview.Warnings = warnings.Messages() }()
	snapshot, err := board.ReadSnapshotWithWarnings(root, taskID, &warnings)
	if err != nil {
		return StartPreview{}, err
	}
	cfg, err := loadEffective()
	if err != nil {
		return StartPreview{}, err
	}
	tier := executionTier(snapshot.Entry.Kind, snapshot.Text)
	choice, err := resolveExecution(cfg, snapshot.Text, tier, "", execStart)
	if err != nil {
		return StartPreview{}, err
	}
	launcher, err := resolveStartLauncher(cfg.Launcher)
	if err != nil {
		return StartPreview{}, err
	}
	if err := agentPreflight(cfg, choice.Agent); err != nil {
		return StartPreview{}, err
	}
	return StartPreview{TaskID: taskID, State: snapshot.Entry.State, Size: snapshot.Entry.Kind, Tier: tier, Agent: choice.Agent, Launcher: launcher}, nil
}

// localStart drives the live agent-launch pipeline against a test board
// directory for unit tests of argv templates, prompt delivery, session
// discovery, and launcher contracts.
func localStart(root, agentOverride, launcherOverride, taskID string) (result StartResult, err error) {
	if taskID == "" {
		return result, launchError("launch.task_id_is_required")
	}
	var warnings board.WarningLog
	defer func() { result.Warnings = append(warnings.Messages(), result.Warnings...) }()
	loaded, err := board.LoadBoardWithWarnings(root, &warnings)
	if err != nil {
		return result, err
	}
	entry, err := selectTodoForTest(loaded, taskID)
	if err != nil {
		return result, err
	}
	cfg, err := loadEffective()
	if err != nil {
		return result, err
	}
	original, err := board.ReadDocument(entry)
	if err != nil {
		return result, err
	}
	if problem := board.ValidateMutable(entry, original); problem != nil {
		return result, problem
	}
	tier := executionTier(entry.Kind, original)
	choice, err := resolveExecution(cfg, original, tier, agentOverride, execStart)
	if err != nil {
		return result, err
	}
	agentName := choice.Agent
	if !config.HasAgent(agentName) {
		return result, unavailableAgentError(cfg, agentName)
	}
	launcher := launcherOverride
	if launcher == "" {
		launcher = cfg.Launcher
	}
	plan, err := prepareLaunch(launcher, parentDir(root), "start")
	if err != nil {
		return result, err
	}
	if err := applyAgentDelivery(&plan, cfg, agentName); err != nil {
		return result, err
	}
	plan.warning = func(message string) { result.Warnings = append(result.Warnings, message) }
	program, err := requireAgentProgram(agentName, cfg)
	if err != nil {
		return result, err
	}
	agentDef := config.AgentFor(agentName)
	session, err := newAgentSessionWithContext(sessionLaunch{
		AgentName: agentName, AgentDef: agentDef, TaskID: entry.TaskID, Kind: launchKindCard,
		Model: choice.Model, Effort: choice.Effort, CWD: parentDir(root), Program: program, Budget: plan.launchTimeout,
	}, cfg)
	if err != nil {
		return result, err
	}
	sessionVal := agentDef.Session
	sessionDef := &sessionVal
	provider, err := sessionProviderFor(cfg, agentName, sessionDef)
	if err != nil {
		return result, err
	}
	initialSession := session.Render()
	persistSession := sessionPersists(provider) || (plan.capabilities().SessionReport && sessionDiscovers(provider))
	discoverSession := plan.capabilities().PaneMetadata || persistSession
	launchFacts := sessionLaunch{
		AgentName: agentName, AgentDef: agentDef, TaskID: entry.TaskID, Kind: launchKindCard,
		Model: choice.Model, Effort: choice.Effort, CWD: parentDir(root), Program: program,
		Definition: sessionDef, Budget: plan.launchTimeout,
	}
	previous, err := snapshotSessions(provider, launchFacts, discoverSession)
	if err != nil {
		return result, err
	}
	window := ""
	if !plan.capabilities().Container {
		window = plan.Launcher
	}
	paths, err := currentInstallPaths()
	if err != nil {
		return result, err
	}
	body, err := startAgentPrompt(entry.TaskID, paths, taskGroupFrom(original), original)
	if err != nil {
		return result, err
	}
	taskFile, err := createTaskFile(body, "kander-"+entry.TaskID+"-start-", taskFileTrailer(paths))
	if err != nil {
		return result, err
	}
	taskFileHandedOff := false
	defer func() {
		if !taskFileHandedOff {
			_ = removeTaskFile(taskFile)
		}
	}()
	prompt, err := headedTaskFileInstruction(paths, "start", entry.TaskID, "", 0, taskFile)
	if err != nil {
		return result, err
	}
	launchFacts.Prompt = prompt
	prepared, err := prepareExecArguments(choice, session, false, cfg, sessionSettingsSpec{
		LaunchDir: filepath.Dir(root), Prefix: entry.TaskID, TaskID: entry.TaskID,
		Prompt: prompt, MovePromptToPane: plan.renameMovesPrompt(),
	})
	if err != nil {
		return result, err
	}
	keepSessionSettings := false
	defer func() {
		if !keepSessionSettings {
			removeSessionSettingsFile(prepared.SettingsFile)
			removeLaunchPromptFile(prepared.PromptFile)
		}
	}()
	launchFacts.PromptFile = prepared.PromptFile
	inv, err := launchInvocation(plan, *program, attachPromptWithTemplate(&plan, prepared.Template, prepared.Args, prompt))
	if err != nil {
		return result, err
	}
	inv = withInvocationEnvironment(plan, inv, agentLaunchEnvironment(
		config.AgentFor(agentName), *program, filepath.Dir(root), entry.TaskID, launchKindCard,
		session.Reference, choice.Model, choice.Effort, prepared.SettingsFile,
	))
	moved, err := testBeginStartFn(entry, root, board.TaskStartInput{Owner: agentName, Session: initialSession, Window: window, ExecResolved: choice.record})
	if err != nil {
		return result, err
	}
	name := windowName(entry, original)
	var launchStart time.Time
	var paneCB func() (AgentSession, error)
	if discoverSession {
		paneCB = func() (AgentSession, error) {
			if session.Reference != "" || !sessionDiscovers(provider) {
				return session, nil
			}
			launchFacts.TaskID, launchFacts.Start = moved.TaskID, launchStart
			ref, err := discoverLaunchSession(provider, launchFacts, previous)
			if err != nil {
				return AgentSession{}, err
			}
			return AgentSession{Agent: session.Agent, Reference: ref}, nil
		}
	}
	if persistSession {
		plan.sessionFinalize = func(effective AgentSession) error {
			return board.ConfirmTaskStartSession(root, moved, initialSession, effective.Render())
		}
	}
	var loc func(LaunchOutcome) error
	if plan.capabilities().Container {
		loc = func(outcome LaunchOutcome) error {
			_, err := board.RecordExecutionWindow(root, moved, locationOf(plan, outcome), "")
			return err
		}
	}
	launchStart = nowFn()
	outcome, err := launchAgent(plan, root, name, inv, loc, paneCB, &session)
	result.TaskID, result.Size, result.Tier, result.Agent = moved.TaskID, moved.Kind, tier, agentName
	result.Plan, result.Outcome = plan, outcome
	if err != nil {
		failure := asLaunchFailure(err)
		result.Outcome = failure.Outcome
		_ = board.RollbackDocument(root, moved, original, entry.State)
		keepSessionSettings = !shouldRemoveSessionSettings(failure)
		err = failure.Err
	} else {
		taskFileHandedOff = true
		keepSessionSettings = true
		if !persistSession {
			err = board.ConfirmTaskStart(root, moved)
		}
	}
	if errors.Is(err, board.ErrExecutionSuperseded) {
		result.Superseded = true
		return result, nil
	}
	return result, err
}

// commandStart starts one card of a local test board and reports the result.
func commandStart(root, agentOverride, launcherOverride, taskID string) error {
	if taskID == "" {
		loaded, err := board.LoadBoard(root)
		if err != nil {
			return err
		}
		entry, err := selectTodoForTest(loaded, "")
		if err != nil {
			return err
		}
		taskID = entry.TaskID
	}
	result, err := localStart(root, agentOverride, launcherOverride, taskID)
	for _, warning := range result.Warnings {
		fmt.Fprint(os.Stderr, warning)
	}
	if err != nil {
		return err
	}
	if result.Superseded {
		stepAside(result.TaskID, result.Plan, result.Outcome)
		return nil
	}
	return reportLaunch(t("launch.started"), board.Entry{TaskID: result.TaskID, Kind: result.Size}, result.Tier, result.Agent, result.Plan, result.Outcome)
}

// startOrchestratorLocal runs the orchestrator start against the cards of a
// local board root, without a server session.
func startOrchestratorLocal(request OrchestrateRequest) (OrchestrateResult, error) {
	var warnings board.WarningLog
	cfg, err := loadEffective()
	if err != nil {
		return OrchestrateResult{}, err
	}
	loaded, err := board.LoadBoardWithWarnings(request.Root, &warnings)
	if err != nil {
		return OrchestrateResult{}, err
	}
	result, err := startOrchestrator(request, cfg, loaded, nil)
	result.Warnings = append(warnings.Messages(), result.Warnings...)
	return result, err
}

const startProblemCard = "# Start problem\n\n- TYPE: Feature\n- SIZE: small\n- TASK_GROUP: GROUP\n- LANGUAGE: en\n\n" +
	"## GOAL\n\nGoal\n\n## EXPECTED_OUTCOME\n\nOutcome\n\n## ACCEPTANCE_CRITERIA\n\n- [ ] Test\n\n" +
	"## OUT_OF_SCOPE\n\nOther work\n\n## DISCUSSION\n\nSELF_REVIEW: passed\nCARD_REVIEW: passed\n"

// useRetiredGroupSwitches writes a configuration whose retired rules key turns
// task groups and Git off, and counts the configuration reads of the launch
// package.
func useRetiredGroupSwitches(t *testing.T) *int {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	data, err := json.Marshal(cfg)
	testassert.NoErr(t, err)
	doc := testkit.UnmarshalJSON[map[string]any](t, data)
	doc["rules"] = map[string]any{"task_groups": false, "git": false}
	data, err = json.Marshal(doc)
	testassert.NoErr(t, err)
	path := filepath.Join(t.TempDir(), "config.json")
	testassert.NoErr(t, os.WriteFile(path, data, 0o600))
	t.Setenv(config.EnvConfig, path)
	reads := new(int)
	oldLoad := loadEffective
	loadEffective = func() (*config.Config, error) {
		*reads++
		return oldLoad()
	}
	t.Cleanup(func() { loadEffective = oldLoad })
	return reads
}

func TestStartProblemChecksInOrderWithoutTheConfiguration(t *testing.T) {
	directory := board.Entry{TaskID: "20261024-start-problem-task", Path: "/board/backlog/20261024-start-problem-task", State: "backlog", Kind: "small"}
	legacy := directory
	legacy.Path += ".md"
	for _, tc := range []struct {
		name    string
		entry   board.Entry
		text    string
		problem string
	}{
		{"todo gate first", directory, strings.Replace(startProblemCard, "Goal", "<FILL_IN>", 1), "GOAL"},
		{"card form next", legacy, startProblemCard, "kander server maintain --project NAME"},
		{"group card startable whatever the retired switches say", directory, startProblemCard, ""},
		{"startable without group", directory, strings.Replace(startProblemCard, "GROUP", "", 1), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := useRetiredGroupSwitches(t)
			problem := StartProblem(tc.entry, tc.text)
			testassert.False(t, tc.problem == "" && problem != nil || tc.problem != "" && (problem == nil || !strings.Contains(problem.Error(), tc.problem)), "problem %v want %q", problem, tc.problem)
			testassert.Eq(t, *reads, 0, "StartProblem read the configuration")
		})
	}
}

// taskWorktreePath is where a start from the current directory creates the
// worktree of a generation: below the project main worktree, read here from
// Git's own listing rather than through the code under test (Git resolves
// symbolic links such as macOS's /var).
func taskWorktreePath(t *testing.T, task, generation string) string {
	t.Helper()
	listing := lifecycleGit(t, ".", "worktree", "list", "--porcelain")
	first, _, _ := strings.Cut(listing, "\n")
	main, ok := strings.CutPrefix(first, "worktree ")
	testassert.False(t, !ok || main == "", "Git names no main worktree: %q", listing)
	return filepath.Join(main, "worktrees", task, generation)
}

const (
	taskFileChildEnv  = "KANDER_LAUNCH_TEST_TASK_FILE_CHILD"
	testTempMarkerEnv = "TESTTEMP_DIR" // Same marker name as internal/testtemp.
	testTempDirPrefix = "ktmp-"        // Same directory prefix as internal/testtemp.
	taskFileEvidence  = "kander-task-file-evidence "
)

type taskFileChildEvidence struct {
	PrivateDir string
	TempDir    string
	TaskFile   string
	Exists     bool
}

func TestStartTaskFileIsRemovedWithPrivateTempDir(t *testing.T) {
	testkit.SkipOnWindows(t, "testtemp does not redirect on Windows, and the tmux fake is POSIX")
	if os.Getenv(taskFileChildEnv) != "" {
		runTaskFileChild(t)
		return
	}

	base, err := filepath.EvalSymlinks("/tmp")
	testassert.NoErr(t, err)
	inherited := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestStartTaskFileIsRemovedWithPrivateTempDir$", "-test.count=1", "-test.timeout=5m")
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "TMPDIR", testTempMarkerEnv, taskFileChildEnv:
			continue
		}
		cmd.Env = append(cmd.Env, entry)
	}
	cmd.Env = append(cmd.Env, "TMPDIR="+inherited, taskFileChildEnv+"="+inherited)
	out, runErr := cmd.CombinedOutput()

	var directory taskFileChildEvidence
	var files []taskFileChildEvidence
	// Register before parsing so even a failed child can leave enough evidence
	// to remove only the paths that belong to this invocation.
	t.Cleanup(func() {
		private := directory.PrivateDir
		if private != "" && filepath.Dir(private) == base && strings.HasPrefix(filepath.Base(private), testTempDirPrefix) && private != os.Getenv(testTempMarkerEnv) {
			if info, err := os.Lstat(private); err == nil && info.IsDir() {
				testassert.CheckNoErr(t, os.RemoveAll(private), "remove child private directory %q", private)
			}
		}
		for _, file := range files {
			if info, err := os.Lstat(file.TaskFile); err == nil && info.Mode().IsRegular() {
				testassert.CheckNoErr(t, os.Remove(file.TaskFile), "remove child task file %q", file.TaskFile)
			}
		}
	})
	for line := range strings.SplitSeq(string(out), "\n") {
		data, ok := strings.CutPrefix(line, taskFileEvidence)
		if !ok {
			continue
		}
		var evidence taskFileChildEvidence
		if err := json.Unmarshal([]byte(data), &evidence); err != nil {
			t.Errorf("decode child evidence %q: %v", line, err)
			continue
		}
		if evidence.TaskFile != "" {
			files = append(files, evidence)
		} else {
			directory = evidence
		}
	}
	testassert.NoErr(t, runErr, "child test failed: %v\n%s", runErr, out)

	private := directory.PrivateDir
	t.Logf("child private directory: %q; child os.TempDir(): %q", private, directory.TempDir)
	testassert.CheckNotEq(t, private, "", "child private directory is empty")
	testassert.CheckEq(t, private, directory.TempDir, "child private directory")
	testassert.CheckEq(t, filepath.Dir(private), base, "child private directory")
	testassert.CheckTrue(t, strings.HasPrefix(filepath.Base(private), testTempDirPrefix), "child private directory %q does not have prefix %q", private, testTempDirPrefix)
	testassert.CheckNotEq(t, private, os.Getenv(testTempMarkerEnv), "child private directory")
	testassert.CheckNotEq(t, len(files), 0, "child reported no task files\n%s", out)
	for _, file := range files {
		t.Logf("child task file: %q; exists after Start: %t", file.TaskFile, file.Exists)
		testassert.CheckTrue(t, file.Exists, "task file %q did not exist after Start", file.TaskFile)
		rel, err := filepath.Rel(private, file.TaskFile)
		testassert.CheckFalse(t, err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)), "task file %q is outside child private directory %q (relative path %q, error %v)", file.TaskFile, private, rel, err)
		testassert.CheckTrue(t, os.IsNotExist(testassert.ErrOf(os.Lstat(file.TaskFile))), "task file %q still exists after child exit or cannot be inspected", file.TaskFile)
	}
	if private != "" {
		testassert.CheckTrue(t, os.IsNotExist(testassert.ErrOf(os.Lstat(private))), "child private directory %q still exists after child exit or cannot be inspected", private)
	}
	entries, err := os.ReadDir(inherited)
	if err != nil {
		t.Errorf("read inherited TMPDIR %q: %v", inherited, err)
	} else if len(entries) != 0 {
		t.Errorf("inherited TMPDIR %q is not empty: %v", inherited, entries)
	}
}

func runTaskFileChild(t *testing.T) {
	t.Helper()
	reportTaskFileEvidence(t, taskFileChildEvidence{PrivateDir: os.Getenv(testTempMarkerEnv), TempDir: os.TempDir()})
	previous := createTaskFile
	t.Cleanup(func() { createTaskFile = previous })
	var paths []string
	createTaskFile = func(body, prefix string, trailer process.TaskFileTrailer) (string, error) {
		path, err := process.CreateTaskFile(body, prefix, trailer)
		if err == nil {
			paths = append(paths, path)
		}
		return path, err
	}
	root, _, _ := setupBoard(t)
	id, _ := makeTodo(t, root, "testtemp-task-file")
	_, _, err := capture(t, func() error {
		_, err := localStart(root, "claude", "tmux", id)
		return err
	})
	testassert.NoErr(t, err)
	for _, path := range paths {
		_, err := os.Lstat(path)
		reportTaskFileEvidence(t, taskFileChildEvidence{TaskFile: path, Exists: err == nil})
	}
}

func reportTaskFileEvidence(t *testing.T, evidence taskFileChildEvidence) {
	t.Helper()
	data := testkit.MarshalJSON(t, evidence)
	testassert.NoErr(t, testassert.ErrOf(fmt.Println(taskFileEvidence+string(data))))
}

func TestLaunchAgentSendsShellSpecificCommandToTmux(t *testing.T) {
	resetLang(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "main.go")
	// Record argv without shell interpretation, including on Windows hosts.
	const fakeTmux = `package main
import ("encoding/json"; "fmt"; "os")
func main() {
	args := os.Args[1:]
	switch args[0] {
	case "new-session", "new-window":
		fmt.Print("@9\t%9\n")
	case "respawn-pane":
		data, _ := json.Marshal(args)
		if err := os.WriteFile(os.Getenv("FAKE_TMUX_RUN_LOG"), data, 0600); err != nil { panic(err) }
	case "set-option":
	case "display-message":
		fmt.Print(os.Getenv("FAKE_TMUX_CWD") + "\n")
	default:
		os.Exit(1)
	}
}
`
	testassert.NoErr(t, os.WriteFile(source, []byte(fakeTmux), 0o600))
	binary := filepath.Join(dir, "tmux")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	out, err := exec.Command("go", "build", "-o", binary, source).CombinedOutput()
	testassert.False(t, err != nil, "build fake tmux: %v %s", err, out)
	log := filepath.Join(dir, "run.json")
	t.Setenv("FAKE_TMUX_RUN_LOG", log)
	t.Setenv("FAKE_TMUX_CWD", dir)
	oldRuntimeWindows := runtimeWindows
	t.Cleanup(func() { runtimeWindows = oldRuntimeWindows })
	invocation := process.ProcessInvocation{
		Argv: []string{"/tools/agent name", "--model", "gpt-x", "--ask-for-approval", "never", "", "a'b", "$(touch forbidden); & | 中文"},
	}
	for _, launcher := range []string{"tmux", "tmux-session"} {
		for _, windows := range []bool{false, true} {
			name := launcher + "/posix"
			wantArgs := []string{"respawn-pane", "-k", "-t", "%9", "-c", "/", "cd -- " + posixQuote(dir) + " && exec " + posixJoin(invocation.Argv)}
			if windows {
				name = launcher + "/windows"
				wantArgs = []string{"respawn-pane", "-k", "-t", "%9", powershellJoin(invocation.Argv, invocation.ShellEnv)}
			}
			t.Run(name, func(t *testing.T) {
				runtimeWindows = func() bool { return windows }
				plan := LaunchPlan{Launcher: launcher, Target: terminal.Target{Program: binary, Session: "test"}}
				testassert.NoErr(t, testassert.ErrOf(launchAgent(plan, filepath.Join(dir, "kanban"), "task", invocation, nil, nil, nil)))
				got := testkit.UnmarshalJSON[[]string](t, []byte(readRunLog(t, log)))
				testassert.DeepEq(t, got, wantArgs, "respawn argv")
			})
		}
	}
}

// A control character in any value of the typed line fails the launch before
// hc is asked for a terminal.
func TestWindowsHerdrCoreControlChars(t *testing.T) {
	resetLang(t)
	saved := runtimeWindows
	runtimeWindows = func() bool { return true }
	t.Cleanup(func() { runtimeWindows = saved })
	savedDirs := terminal.DefinitionDirs
	terminal.DefinitionDirs = func() []terminal.DefinitionDir { return nil }
	terminal.ReloadDefinitions()
	t.Cleanup(func() {
		terminal.DefinitionDirs = savedDirs
		terminal.ReloadDefinitions()
	})
	root := filepath.Join(t.TempDir(), "kanban")
	for _, where := range append([]string{"argv", "cmd variable"}, terminal.ForwardedEnv()...) {
		t.Run(where, func(t *testing.T) {
			for _, name := range terminal.ForwardedEnv() {
				t.Setenv(name, "")
			}
			const bad = "x\x1bcalc.exe #"
			invocation := process.ProcessInvocation{Argv: []string{"agent"}}
			switch where {
			case "argv":
				invocation.Argv = append(invocation.Argv, bad)
			case "cmd variable":
				invocation.ShellEnv = map[string]string{"KDR_0": bad}
			default:
				testassert.NoErr(t, os.Setenv(where, bad))
			}
			fake := terminaltest.New(t)
			plan := LaunchPlan{Launcher: builtin.HerdrCore, Target: terminal.Target{Program: fake.Program, Windows: true}}
			testassert.Err(t, testassert.ErrOf(launchAgent(plan, root, "kb-task", invocation, nil, nil, nil)), "the control character was accepted")
			calls := fake.Calls(t)
			testassert.False(t, len(calls) != 0, "hc ran before the refusal: %q", calls)
		})
	}
}

// A start refused by a POSIX-only override never advises the launcher it refuses.
func TestWindowsHerdrCoreOverrideLaunchMessages(t *testing.T) {
	resetLang(t)
	saved := runtimeWindows
	runtimeWindows = func() bool { return true }
	t.Cleanup(func() { runtimeWindows = saved })
	data, err := os.ReadFile(filepath.Join("..", "terminal", "builtin", "definitions", "herdr-core.json"))
	testassert.NoErr(t, err)
	share := t.TempDir()
	dir := filepath.Join(share, terminal.DefinitionsDirName)
	testassert.NoErr(t, os.Mkdir(dir, 0o700))
	old := strings.Replace(string(data), `"platform": "any"`, `"platform": "posix"`, 1)
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "herdr-core.json"), []byte(old), 0o600))
	savedDirs := terminal.DefinitionDirs
	terminal.DefinitionDirs = func() []terminal.DefinitionDir {
		return []terminal.DefinitionDir{{Source: terminal.SourceGlobal, Root: share, Path: dir}}
	}
	terminal.ReloadDefinitions()
	t.Cleanup(func() {
		terminal.DefinitionDirs = savedDirs
		terminal.ReloadDefinitions()
	})
	t.Setenv("HC_TERMINAL_ID", "t3")
	t.Setenv("HERDR_ENV", "")
	for launcher, want := range map[string]error{
		terminal.Auto:     launchError("launch.auto_cannot_be_resolved_only_herdr_on_windows"),
		builtin.HerdrCore: launchError("terminal.platform_unsupported_posix", builtin.HerdrCore),
	} {
		_, err := prepareLaunch(launcher, t.TempDir(), "start")
		testassert.CheckFalse(t, err == nil || err.Error() != want.Error(), "%s: err=%v, want %v", launcher, err, want)
	}
}
