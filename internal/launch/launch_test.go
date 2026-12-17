package launch

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func resetLang(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvLang, "cn")
	t.Setenv(config.EnvLangCLI, "1")
	config.ApplyLanguageArgument([]string{"kander", "--lang", "cn"})
}

func capture(t *testing.T, fn func() error) (string, string, error) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	outR, outW, err := os.Pipe()
	testassert.NoErr(t, err)
	errR, errW, err := os.Pipe()
	testassert.NoErr(t, err)
	os.Stdout, os.Stderr = outW, errW
	runErr := fn()
	_ = outW.Close()
	_ = errW.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	out, _ := io.ReadAll(outR)
	errb, _ := io.ReadAll(errR)
	_ = outR.Close()
	_ = errR.Close()
	return string(out), string(errb), runErr
}

func parseCardPath(path string) (root, state, taskID string, ok bool) {
	if filepath.Base(path) != "spec.md" {
		return "", "", "", false
	}
	taskDir := filepath.Dir(path)
	stateDir := filepath.Dir(taskDir)
	st := filepath.Base(stateDir)
	r := filepath.Dir(stateDir)
	if !slices.Contains(board.States, st) || r == "" || r == "." {
		return "", "", "", false
	}
	return r, st, filepath.Base(taskDir), true
}

func readCardSpec(t *testing.T, path string) string {
	t.Helper()
	if root, _, taskID, ok := parseCardPath(path); ok {
		text, err := boardtest.ReadDocument(root, taskID, "spec.md")
		testassert.NoErr(t, err)
		return text
	}
	return testkit.ReadFile(t, path)
}

func writeCardSpec(t *testing.T, path, text string) {
	t.Helper()
	if root, _, taskID, ok := parseCardPath(path); ok {
		testassert.NoErr(t, boardtest.PutDocumentRaw(root, taskID, "spec.md", []byte(text)))
		return
	}
	testkit.WriteFile(t, path, text)
}

func assertCardState(t *testing.T, root, taskID, wantState string) {
	t.Helper()
	snap, err := boardtest.ReadSnapshot(root, taskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, snap.Entry.State, wantState, "card %s state", taskID)
}

func makeReady(t *testing.T, path string) {
	t.Helper()
	text := strings.ReplaceAll(readCardSpec(t, path), "\r\n", "\n")
	for _, replacement := range []string{"实现目标", "产生可验证结果", "满足验收", "无额外范围"} {
		text = strings.Replace(text, "<FILL_IN>", replacement, 1)
	}
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: 通过\nCARD_REVIEW: 通过\n", 1)
	writeCardSpec(t, path, text)
}

func setBranch(t *testing.T, path string) {
	t.Helper()
	text := strings.Replace(readCardSpec(t, path), "- TASK_BRANCH:\n", "- TASK_BRANCH: task-branch\n", 1)
	writeCardSpec(t, path, text)
}

func envConfig(agent, launcher string, agents map[string]string) *config.Config {
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.KanbanAgent = agent
	resolved := make(map[string]string, len(config.ExecutionTiers))
	for _, tier := range config.ExecutionTiers {
		resolved[tier] = agent
	}
	if agents != nil {
		if v, ok := agents["large"]; ok {
			resolved["hard"], resolved["frontier"] = v, v
		}
		if v, ok := agents["small"]; ok {
			resolved["routine"], resolved["standard"] = v, v
		}
		for _, tier := range config.ExecutionTiers {
			if v, ok := agents[tier]; ok {
				resolved[tier] = v
			}
		}
	}
	cfg.KanbanAgents = resolved
	cfg.Launcher = launcher
	return cfg
}

func setupBoard(t *testing.T) (root, home, fakeBin string) {
	t.Helper()
	resetLang(t)
	disableBuiltinRename(t)
	root = t.TempDir()
	boardtest.BindCleanup(t, root)
	for _, state := range board.States {
		testassert.NoErr(t, os.Mkdir(filepath.Join(root, state), 0o755))
	}
	t.Setenv(board.EnvBoardDir, root)
	t.Setenv("KANBAN_LAUNCH_CWD", filepath.Dir(root))
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("KANDER_CONFIG", filepath.Join(home, "config.json"))
	t.Setenv(config.EnvClientHome, filepath.Join(home, "client"))
	cfg := envConfig("codex", "tmux", nil)
	cfg.Language = "cn"
	cfg.AgentLanguage = "zh-CN"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	fakeBin = filepath.Join(root, "fake-bin")
	testassert.NoErr(t, os.Mkdir(fakeBin, 0o755))
	tmuxLog := filepath.Join(root, "tmux.log")
	writeFakeTmux(t, filepath.Join(fakeBin, "tmux"), tmuxLog)
	for _, name := range []string{"codex", "claude", "grok", "cursor-agent", "pi", "devin", "opencode", "kimi", "droid", "agy"} {
		writeFakeAgent(t, filepath.Join(fakeBin, name))
	}
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TMUX", "/tmp/fake-tmux,1,0")
	t.Setenv("TMUX_PANE", "%7")

	t.Setenv("HC_TERMINAL_ID", "")
	t.Setenv("KANBAN_TMUX_LOG", tmuxLog)
	loadEffective = func() (*config.Config, error) { return envConfig("codex", "tmux", nil), nil }
	currentInstallPaths = func() (config.InstallPaths, error) {
		return config.InstallPaths{BinDir: fakeBin}, nil
	}
	t.Cleanup(func() {
		loadEffective = func() (*config.Config, error) { return config.Load(false) }
		currentInstallPaths = config.CurrentInstallPaths
	})
	return root, home, fakeBin
}

func makeTodo(t *testing.T, root, slug string) (string, string) {
	t.Helper()
	path, err := boardtest.NewTask(root, "chore", slug, "任务 "+slug, "en", false)
	testassert.NoErr(t, err)
	makeReady(t, filepath.Join(path, "spec.md"))
	loaded, err := boardtest.LoadBoard(root)
	testassert.NoErr(t, err)
	entry, err := board.Locate(loaded, filepath.Base(strings.TrimSuffix(path, ".md")))
	if err != nil {
		entry, err = board.Locate(loaded, strings.TrimSuffix(filepath.Base(path), ".md"))
		testassert.NoErr(t, err)
	}
	moved, err := boardtest.MoveEntry(entry, root, "todo")
	testassert.NoErr(t, err)
	return moved.TaskID, filepath.Join(root, moved.State, moved.TaskID, "spec.md")
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	if root, _, taskID, ok := parseCardPath(path); ok {
		text, err := boardtest.ReadDocument(root, taskID, "spec.md")
		if err != nil {
			return err.Error()
		}
		return text
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err.Error()
	}
	return string(b)
}

func lastCommand(t *testing.T, root string) string {
	t.Helper()
	data := []byte(testkit.ReadFile(t, filepath.Join(root, "tmux.log.command")))
	return string(data)
}

func TestLookPathTmux(t *testing.T) {
	testkit.SkipOnWindows(t)
	_, _, fakeBin := setupBoard(t)
	p, err := lookPath("tmux")
	testassert.NoErr(t, err)
	if p != filepath.Join(fakeBin, "tmux") {
		t.Fatalf("lookPath=%s want %s PATH=%s", p, filepath.Join(fakeBin, "tmux"), os.Getenv("PATH"))
	}
	plan, err := prepareLaunch("tmux", t.TempDir(), "start")
	testassert.NoErr(t, err)
	testassert.Eq(t, plan.Target.Session, "$42", "session=%q", plan.Target.Session)
}

func TestStartSelectsAgentByScaleAndRecordsWindow(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, fakeBin := setupBoard(t)
	loadEffective = func() (*config.Config, error) {
		return envConfig("codex", "tmux", map[string]string{"large": "codex", "small": "cursor"}), nil
	}
	smallID, _ := makeTodo(t, root, "scale-small")
	out, _, err := capture(t, func() error { return commandStart(root, "", "", smallID) })
	testassert.NoErr(t, err)
	testassert.Contains(t, out, "SIZE=小任务\ttier=standard\tAgent=cursor", "stdout")
	cmd := lastCommand(t, root)
	testassert.False(t, !strings.Contains(cmd, filepath.Join(fakeBin, "cursor-agent")) || !strings.Contains(cmd, "--resume chat-fake-0001"), "command=%s", cmd)
	assertCardState(t, root, smallID, "working")
	text, err := boardtest.ReadDocument(root, smallID, "spec.md")
	testassert.NoErr(t, err)
	testassert.Contains(t, text, "- OWNER: cursor\n- SESSION: cursor chat-fake-0001\n- WINDOW: tmux:$42:@9:%9\n", "card")

	largePath, err := boardtest.NewTask(root, "chore", "scale-large", "大任务", "en", true)
	testassert.NoErr(t, err)
	spec := filepath.Join(largePath, "spec.md")
	makeReady(t, spec)
	loaded, _ := boardtest.LoadBoard(root)
	entry, _ := board.Locate(loaded, filepath.Base(largePath))
	testassert.NoErr(t, testassert.ErrOf(boardtest.MoveEntry(entry, root, "todo")))
	out, _, err = capture(t, func() error { return commandStart(root, "", "", entry.TaskID) })
	testassert.NoErr(t, err)
	testassert.Contains(t, out, "SIZE=大任务\ttier=hard\tAgent=codex", "stdout")
	cmd = lastCommand(t, root)
	testassert.False(t, !strings.Contains(cmd, filepath.Join(fakeBin, "codex")) || !strings.Contains(cmd, `model_reasoning_effort="high"`), "large command=%s", cmd)
	testassert.NotContains(t, cmd, " resume ", "start should not resume")
}

func TestStartAgentOverrideAndClaudeSession(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	taskID, _ := makeTodo(t, root, "claude-session")
	testassert.NoErr(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "claude", "", taskID) })))
	cmd := lastCommand(t, root)
	match := regexp.MustCompile(`--session-id ([0-9a-f-]{36})`).FindStringSubmatch(cmd)
	testassert.NotNil(t, match, "command=%s", cmd)
	assertCardState(t, root, taskID, "working")
	text, err := boardtest.ReadDocument(root, taskID, "spec.md")
	testassert.NoErr(t, err)
	testassert.Contains(t, text, "- SESSION: claude "+match[1]+"\n", "card")
	testassert.NotContains(t, cmd, "--resume", "start should not resume")
}

func TestStartCursorCreateChatFailureDoesNotClaim(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	t.Setenv("KANBAN_CURSOR_CHAT_FAIL", "1")
	taskID, _ := makeTodo(t, root, "cursor-chat-fail")
	_, errb, err := capture(t, func() error { return commandStart(root, "cursor", "", taskID) })
	testassert.Err(t, err, "expected failure")
	want := config.Text("launch.agent_allocate_failed", 1)
	testassert.False(t, err.Error() != want, "err=%v want=%q stderr=%s", err, want, errb)
	assertCardState(t, root, taskID, "todo")
	testassert.Err(t, testassert.ErrOf(os.Stat(filepath.Join(root, "tmux.log"))), "tmux should not have launched")
}

func TestStartFailureRestoresTodo(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	taskID, path := makeTodo(t, root, "rollback")
	original := readCardSpec(t, path)
	t.Setenv("KANBAN_TMUX_FAIL", "1")
	testassert.ErrContains(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "", "", taskID) })), "tmux new-window 失败")
	assertCardState(t, root, taskID, "todo")
	testassert.Eq(t, readCardSpec(t, path), original, "document changed")
}

func TestTmuxPersistsWindowBeforeMutationAndPaneMarker(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	taskID, _ := makeTodo(t, root, "tmux-order")
	testassert.NoErr(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "claude", "tmux", taskID) })))
	assertCardState(t, root, taskID, "working")
	text, err := boardtest.ReadDocument(root, taskID, "spec.md")
	testassert.NoErr(t, err)
	testassert.Contains(t, text, "- WINDOW: tmux:$42:@9:%9\n", "card")
	setopt, _ := os.ReadFile(filepath.Join(root, "tmux.log.pane-setopt"))
	testassert.Contains(t, string(setopt), "@kander_session", "setopt")
}

func TestTmuxPaneSessionWriteFailureRollsBack(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	taskID, path := makeTodo(t, root, "pane-session-rollback")
	original := readCardSpec(t, path)
	t.Setenv("KANBAN_TMUX_PANE_SETOPT_FAIL", "1")
	testassert.ErrContains(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "claude", "tmux", taskID) })), "tmux 写入 pane 会话失败")
	assertCardState(t, root, taskID, "todo")
	testassert.Eq(t, readCardSpec(t, path), original, "not restored")
	kill, _ := os.ReadFile(filepath.Join(root, "tmux.log.kill"))
	testassert.False(t, strings.TrimSpace(string(kill)) != "kill-window\n-t\n@9" && !strings.Contains(string(kill), "kill-window"), "kill=%q", kill)
}

func TestWindowsRejectsTmuxBeforeClaim(t *testing.T) {
	root, _, _ := setupBoard(t)
	runtimeWindows = func() bool { return true }
	t.Cleanup(func() { runtimeWindows = func() bool { return isWindowsGOOS() } })
	taskID, path := makeTodo(t, root, "win-tmux")
	original := readCardSpec(t, path)
	testassert.ErrContains(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "", "tmux", taskID) })), "Windows")
	assertCardState(t, root, taskID, "todo")
	testassert.Eq(t, readCardSpec(t, path), original, "claimed on windows")
}

func TestStartRemovesTaskFileWhenClaimFails(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	taskID, _ := makeTodo(t, root, "task-file-cleanup")
	oldCreate, oldStart := createTaskFile, testBeginStartFn
	var taskFile string
	createTaskFile = func(body, prefix string, trailer process.TaskFileTrailer) (string, error) {
		path, err := oldCreate(body, prefix, trailer)
		taskFile = path
		return path, err
	}
	testBeginStartFn = func(board.Entry, string, board.TaskStartInput) (board.Entry, error) {
		return board.Entry{}, os.ErrPermission
	}
	t.Cleanup(func() {
		createTaskFile = oldCreate
		testBeginStartFn = oldStart
	})
	testassert.Err(t, commandStart(root, "", "", taskID), "expected claim failure")
	testassert.NotEq(t, taskFile, "", "task file was not created")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(taskFile))), "failed launch left task file %s", taskFile)
}

func TestForegroundRejectsNonTTY(t *testing.T) {
	root, _, _ := setupBoard(t)
	stdinIsTTY, stdoutIsTTY, stderrIsTTY = func() bool { return false }, func() bool { return false }, func() bool { return false }
	t.Cleanup(func() {
		stdinIsTTY = func() bool { return fileIsTTY(os.Stdin) }
		stdoutIsTTY = func() bool { return fileIsTTY(os.Stdout) }
		stderrIsTTY = func() bool { return fileIsTTY(os.Stderr) }
	})
	taskID, _ := makeTodo(t, root, "fg-tty")
	testassert.ErrContains(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "", "foreground", taskID) })), "前台启动模式需要交互终端")
	assertCardState(t, root, taskID, "todo")
}

func TestHerdrStartWritesWindow(t *testing.T) {
	testkit.SkipOnWindows(t, "herdr fakes are POSIX")
	root, _, fakeBin := setupBoard(t)
	log := filepath.Join(root, "herdr.log")
	t.Setenv("KANBAN_HERDR_LOG", log)
	t.Setenv("HERDR_ENV", "1")
	t.Setenv("HERDR_WORKSPACE_ID", "w1")
	writeFakeHerdr(t, filepath.Join(fakeBin, "herdr"), log)
	taskID, _ := makeTodo(t, root, "herdr-start")
	out, _, err := capture(t, func() error { return commandStart(root, "claude", "herdr", taskID) })
	testassert.NoErr(t, err)
	testassert.False(t, !strings.Contains(out, "启动方式=herdr") || !strings.Contains(out, "tab=w1:t9"), "stdout=%s", out)
	assertCardState(t, root, taskID, "working")
	text, err := boardtest.ReadDocument(root, taskID, "spec.md")
	testassert.NoErr(t, err)
	testassert.Contains(t, text, "- WINDOW: herdr:w1:t9:w1:p9\n", "card")
}

func TestWindowsConsoleLauncher(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows console launcher only")
	}
	testConsoleStart(t)
}

func TestConsoleRejectedOffWindows(t *testing.T) {
	testkit.SkipOnWindows(t, "console is the Windows default")
	root, _, _ := setupBoard(t)
	taskID, path := makeTodo(t, root, "console-posix")
	original := readCardSpec(t, path)
	testassert.ErrContains(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "", "console", taskID) })), "console")
	assertCardState(t, root, taskID, "todo")
	testassert.Eq(t, readCardSpec(t, path), original, "claimed without console")
}

func TestConsoleStartRecordsWindow(t *testing.T) {
	testkit.SkipOnWindows(t, "covered by TestWindowsConsoleLauncher")
	runtimeWindows = func() bool { return true }
	t.Cleanup(func() { runtimeWindows = func() bool { return isWindowsGOOS() } })
	testConsoleStart(t)
}

func testConsoleStart(t *testing.T) {
	t.Helper()
	root, _, _ := setupBoard(t)
	oldStart := startProcessFn
	startProcessFn = func(argv []string, env map[string]string, cwd string, console bool) (*startedProc, error) {
		testassert.True(t, console, "expected console process")
		testassert.Eq(t, cwd, filepath.Dir(root), "cwd")
		ch := make(chan int, 1)
		ch <- 0
		p := &startedProc{proc: &os.Process{Pid: 4242}, wait: ch}
		code := 0
		p.code = &code
		return p, nil
	}
	t.Cleanup(func() { startProcessFn = oldStart })
	taskID, _ := makeTodo(t, root, "console-start")
	out, _, err := capture(t, func() error { return commandStart(root, "claude", "console", taskID) })
	testassert.NoErr(t, err)
	testassert.False(t, !strings.Contains(out, "启动方式=console") || !strings.Contains(out, "PID=4242"), "stdout=%s", out)
	assertCardState(t, root, taskID, "working")
	text, err := boardtest.ReadDocument(root, taskID, "spec.md")
	testassert.NoErr(t, err)
	testassert.Contains(t, text, "- WINDOW: console\n", "card")
}

func TestPaneCommandQuotesForTheContainerShell(t *testing.T) {
	t.Cleanup(func() { runtimeWindows = func() bool { return isWindowsGOOS() } })

	runtimeWindows = func() bool { return true }
	got, err := paneCommand(process.ProcessInvocation{Argv: []string{`C:\Program Files\codex\codex.cmd`, "exec", "it's"}})
	testassert.NoErr(t, err)
	want := `& 'C:\Program Files\codex\codex.cmd' 'exec' 'it''s'`
	testassert.Eq(t, got, want, "windows")

	got, err = paneCommand(process.ProcessInvocation{
		Argv:     []string{`C:\Windows\system32\cmd.exe`, "/d", "/s", "/v:off", "/c", "%KDR_0% %KDR_1%"},
		ShellEnv: map[string]string{"KDR_1": "exec", "KDR_0": `"C:\codex.cmd"`},
	})
	testassert.NoErr(t, err)
	want = `$env:KDR_0='"C:\codex.cmd"'; $env:KDR_1='exec'; & 'C:\Windows\system32\cmd.exe' '/d' '/s' '/v:off' '/c' '%KDR_0% %KDR_1%'`
	testassert.Eq(t, got, want, "batch")

	runtimeWindows = func() bool { return false }
	got, err = paneCommand(process.ProcessInvocation{Argv: []string{"/usr/bin/codex", "exec", "it's"}})
	testassert.NoErr(t, err)
	want = `/usr/bin/codex exec 'it'"'"'s'`
	testassert.Eq(t, got, want, "posix")
}

func TestPaneCommandRejectsControlCharacters(t *testing.T) {
	t.Cleanup(func() { runtimeWindows = func() bool { return isWindowsGOOS() } })
	for _, value := range []string{"a\nb", "a\rb", "a\x00b"} {
		for _, windows := range []bool{true, false} {
			runtimeWindows = func() bool { return windows }
			testassert.Err(t, testassert.ErrOf(paneCommand(process.ProcessInvocation{Argv: []string{"codex", value}})), "windows=%v value=%q accepted", windows, value)
			testassert.Err(t, testassert.ErrOf(paneCommand(process.ProcessInvocation{Argv: []string{"cmd.exe", "/c", "%KDR_0%"}, ShellEnv: map[string]string{"KDR_0": value}})), "windows=%v shellenv=%q accepted", windows, value)
		}
	}
}

func TestWindowsHerdrCoreControlCharsInPaneCommand(t *testing.T) {
	t.Cleanup(func() { runtimeWindows = func() bool { return isWindowsGOOS() } })
	for _, value := range []string{"a\x1bb", "a\tb", "a\bb", "a\x03b", "a\x7fb", "a\u009bb"} {
		invocations := []process.ProcessInvocation{
			{Argv: []string{"codex", value}},
			{Argv: []string{"cmd.exe"}, ShellEnv: map[string]string{"KDR_0": value}},
		}
		for _, invocation := range invocations {
			runtimeWindows = func() bool { return true }
			testassert.CheckErr(t, testassert.ErrOf(paneCommand(invocation)), "windows accepted %q", value)
			runtimeWindows = func() bool { return false }
			testassert.CheckNoErr(t, testassert.ErrOf(paneCommand(invocation)), "posix refused %q", value)
		}
	}
}

func TestLaunchInvocationUsesShellFormForPaneLaunchers(t *testing.T) {
	t.Cleanup(func() {
		newInvocation = process.NewProcessInvocation
		newShellInvocation = process.NewShellInvocation
	})
	var shell, direct int
	newShellInvocation = func(p process.AgentProgram, a []string, e map[string]string) (process.ProcessInvocation, error) {
		shell++
		return process.ProcessInvocation{}, nil
	}
	newInvocation = func(p process.AgentProgram, a []string, e map[string]string) (process.ProcessInvocation, error) {
		direct++
		return process.ProcessInvocation{}, nil
	}
	for _, launcher := range []string{"herdr", "tmux", "tmux-session"} {
		testassert.NoErr(t, testassert.ErrOf(launchInvocation(LaunchPlan{Launcher: launcher}, process.AgentProgram{}, nil)))
	}
	for _, launcher := range []string{"console", "foreground"} {
		testassert.NoErr(t, testassert.ErrOf(launchInvocation(LaunchPlan{Launcher: launcher}, process.AgentProgram{}, nil)))
	}
	testassert.False(t, shell != 3 || direct != 2, "shell=%d direct=%d", shell, direct)
}
