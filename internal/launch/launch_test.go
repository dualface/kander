package launch

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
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
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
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

func makeReady(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// A Windows checkout gives the card template CRLF line ends; the edits of these
	// tests match LF.
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	for _, replacement := range []string{"实现目标", "产生可验证结果", "满足验收", "无额外范围"} {
		text = strings.Replace(text, "<FILL_IN>", replacement, 1)
	}
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: 通过\nCARD_REVIEW: 通过\n", 1)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func setBranch(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(data), "- TASK_BRANCH:\n", "- TASK_BRANCH: task-branch\n", 1)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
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
	for _, state := range board.States {
		if err := os.Mkdir(filepath.Join(root, state), 0o755); err != nil {
			t.Fatal(err)
		}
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
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	fakeBin = filepath.Join(root, "fake-bin")
	if err := os.Mkdir(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	tmuxLog := filepath.Join(root, "tmux.log")
	writeFakeTmux(t, filepath.Join(fakeBin, "tmux"), tmuxLog)
	for _, name := range []string{"codex", "claude", "grok", "cursor-agent", "pi", "devin", "opencode", "kimi", "droid", "agy"} {
		writeFakeAgent(t, filepath.Join(fakeBin, name))
	}
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TMUX", "/tmp/fake-tmux,1,0")
	t.Setenv("TMUX_PANE", "%7")
	// A run inside an hc terminal must not make auto resolve to herdr-core.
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
	path, err := board.NewTask(root, "chore", slug, "任务 "+slug, "en", false)
	if err != nil {
		t.Fatal(err)
	}
	makeReady(t, filepath.Join(path, "spec.md"))
	loaded, err := board.LoadBoard(root)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := board.Locate(loaded, filepath.Base(strings.TrimSuffix(path, ".md")))
	if err != nil {
		entry, err = board.Locate(loaded, strings.TrimSuffix(filepath.Base(path), ".md"))
		if err != nil {
			t.Fatal(err)
		}
	}
	moved, err := board.MoveEntry(entry, root, "todo")
	if err != nil {
		t.Fatal(err)
	}
	return moved.TaskID, moved.Document
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return err.Error()
	}
	return string(b)
}

func lastCommand(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "tmux.log.command"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestLookPathTmux(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	_, _, fakeBin := setupBoard(t)
	p, err := lookPath("tmux")
	if err != nil {
		t.Fatal(err)
	}
	if p != filepath.Join(fakeBin, "tmux") {
		t.Fatalf("lookPath=%s want %s PATH=%s", p, filepath.Join(fakeBin, "tmux"), os.Getenv("PATH"))
	}
	plan, err := prepareLaunch("tmux", t.TempDir(), "start")
	if err != nil {
		t.Fatal(err)
	}
	if id := plan.Target.Session; id != "$42" {
		t.Fatalf("session=%q", plan.Target.Session)
	}
}

func TestStartSelectsAgentByScaleAndRecordsWindow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tmux fakes are POSIX")
	}
	root, _, fakeBin := setupBoard(t)
	loadEffective = func() (*config.Config, error) {
		return envConfig("codex", "tmux", map[string]string{"large": "codex", "small": "cursor"}), nil
	}
	smallID, smallPath := makeTodo(t, root, "scale-small")
	out, _, err := capture(t, func() error { return commandStart(root, "", "", smallID) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "SIZE=小任务\ttier=standard\tAgent=cursor") {
		t.Fatalf("stdout=%s", out)
	}
	cmd := lastCommand(t, root)
	if !strings.Contains(cmd, filepath.Join(fakeBin, "cursor-agent")) || !strings.Contains(cmd, "--resume chat-fake-0001") {
		t.Fatalf("command=%s", cmd)
	}
	text, _ := os.ReadFile(filepath.Join(root, "working", filepath.Base(filepath.Dir(smallPath)), "spec.md"))
	if !strings.Contains(string(text), "- OWNER: cursor\n- SESSION: cursor chat-fake-0001\n- WINDOW: tmux:$42:@9:%9\n") {
		t.Fatalf("card=%s", text)
	}

	largePath, err := board.NewTask(root, "chore", "scale-large", "大任务", "en", true)
	if err != nil {
		t.Fatal(err)
	}
	spec := filepath.Join(largePath, "spec.md")
	makeReady(t, spec)
	loaded, _ := board.LoadBoard(root)
	entry, _ := board.Locate(loaded, filepath.Base(largePath))
	if _, err := board.MoveEntry(entry, root, "todo"); err != nil {
		t.Fatal(err)
	}
	out, _, err = capture(t, func() error { return commandStart(root, "", "", entry.TaskID) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "SIZE=大任务\ttier=hard\tAgent=codex") {
		t.Fatalf("stdout=%s", out)
	}
	cmd = lastCommand(t, root)
	if !strings.Contains(cmd, filepath.Join(fakeBin, "codex")) || !strings.Contains(cmd, `model_reasoning_effort="high"`) {
		t.Fatalf("large command=%s", cmd)
	}
	if strings.Contains(cmd, " resume ") {
		t.Fatalf("start should not resume: %s", cmd)
	}
}

func TestStartAgentOverrideAndClaudeSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tmux fakes are POSIX")
	}
	root, _, _ := setupBoard(t)
	taskID, path := makeTodo(t, root, "claude-session")
	_, _, err := capture(t, func() error { return commandStart(root, "claude", "", taskID) })
	if err != nil {
		t.Fatal(err)
	}
	cmd := lastCommand(t, root)
	match := regexp.MustCompile(`--session-id ([0-9a-f-]{36})`).FindStringSubmatch(cmd)
	if match == nil {
		t.Fatalf("command=%s", cmd)
	}
	text, _ := os.ReadFile(filepath.Join(root, "working", filepath.Base(filepath.Dir(path)), "spec.md"))
	if !strings.Contains(string(text), "- SESSION: claude "+match[1]+"\n") {
		t.Fatalf("card=%s", text)
	}
	if strings.Contains(cmd, "--resume") {
		t.Fatalf("start should not resume: %s", cmd)
	}
}

func TestStartCursorCreateChatFailureDoesNotClaim(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tmux fakes are POSIX")
	}
	root, _, _ := setupBoard(t)
	t.Setenv("KANBAN_CURSOR_CHAT_FAIL", "1")
	taskID, path := makeTodo(t, root, "cursor-chat-fail")
	_, errb, err := capture(t, func() error { return commandStart(root, "cursor", "", taskID) })
	if err == nil {
		t.Fatal("expected failure")
	}
	if want := config.Text("launch.agent_allocate_failed", 1); err.Error() != want {
		t.Fatalf("err=%v want=%q stderr=%s", err, want, errb)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatal("todo card should remain")
	}
	if _, err := os.Stat(filepath.Join(root, "tmux.log")); err == nil {
		t.Fatal("tmux should not have launched")
	}
}

func TestStartFailureRestoresTodo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tmux fakes are POSIX")
	}
	root, _, _ := setupBoard(t)
	taskID, path := makeTodo(t, root, "rollback")
	original, _ := os.ReadFile(path)
	t.Setenv("KANBAN_TMUX_FAIL", "1")
	_, _, err := capture(t, func() error { return commandStart(root, "", "", taskID) })
	if err == nil || !strings.Contains(err.Error(), "tmux new-window 失败") {
		t.Fatalf("err=%v", err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != string(original) {
		t.Fatal("document changed")
	}
	if _, err := os.Stat(filepath.Join(root, "working", filepath.Base(filepath.Dir(path)), "spec.md")); err == nil {
		t.Fatal("should not remain in working")
	}
}

func TestTmuxPersistsWindowBeforeMutationAndPaneMarker(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tmux fakes are POSIX")
	}
	root, _, _ := setupBoard(t)
	taskID, path := makeTodo(t, root, "tmux-order")
	working := filepath.Join(root, "working", filepath.Base(filepath.Dir(path)), "spec.md")
	t.Setenv("KANBAN_TMUX_MUTATE_CARD", working)
	_, _, err := capture(t, func() error { return commandStart(root, "claude", "tmux", taskID) })
	if err != nil {
		t.Fatal(err)
	}
	text, _ := os.ReadFile(working)
	if !strings.Contains(string(text), "- WINDOW: tmux:$42:@9:%9\n") || !strings.HasSuffix(string(text), "# agent mutation\n") {
		t.Fatalf("card=%s", text)
	}
	setopt, _ := os.ReadFile(filepath.Join(root, "tmux.log.pane-setopt"))
	if !strings.Contains(string(setopt), "@kander_session") {
		t.Fatalf("setopt=%s", setopt)
	}
}

func TestTmuxPaneSessionWriteFailureRollsBack(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tmux fakes are POSIX")
	}
	root, _, _ := setupBoard(t)
	taskID, path := makeTodo(t, root, "pane-session-rollback")
	original, _ := os.ReadFile(path)
	t.Setenv("KANBAN_TMUX_PANE_SETOPT_FAIL", "1")
	_, _, err := capture(t, func() error { return commandStart(root, "claude", "tmux", taskID) })
	if err == nil || !strings.Contains(err.Error(), "tmux 写入 pane 会话失败") {
		t.Fatalf("err=%v", err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != string(original) {
		t.Fatal("not restored")
	}
	kill, _ := os.ReadFile(filepath.Join(root, "tmux.log.kill"))
	if strings.TrimSpace(string(kill)) != "kill-window\n-t\n@9" && !strings.Contains(string(kill), "kill-window") {
		t.Fatalf("kill=%q", kill)
	}
}

func TestWindowsRejectsTmuxBeforeClaim(t *testing.T) {
	root, _, _ := setupBoard(t)
	runtimeWindows = func() bool { return true }
	t.Cleanup(func() { runtimeWindows = func() bool { return isWindowsGOOS() } })
	taskID, path := makeTodo(t, root, "win-tmux")
	original, _ := os.ReadFile(path)
	_, _, err := capture(t, func() error { return commandStart(root, "", "tmux", taskID) })
	if err == nil || !strings.Contains(err.Error(), "Windows") {
		t.Fatalf("err=%v", err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != string(original) {
		t.Fatal("claimed on windows")
	}
}

func TestStartRemovesTaskFileWhenClaimFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tmux fakes are POSIX")
	}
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
	if err := commandStart(root, "", "", taskID); err == nil {
		t.Fatal("expected claim failure")
	}
	if taskFile == "" {
		t.Fatal("task file was not created")
	}
	if _, err := os.Stat(taskFile); !os.IsNotExist(err) {
		t.Fatalf("failed launch left task file %s", taskFile)
	}
}

func TestForegroundRejectsNonTTY(t *testing.T) {
	root, _, _ := setupBoard(t)
	stdinIsTTY, stdoutIsTTY, stderrIsTTY = func() bool { return false }, func() bool { return false }, func() bool { return false }
	t.Cleanup(func() {
		stdinIsTTY = func() bool { return fileIsTTY(os.Stdin) }
		stdoutIsTTY = func() bool { return fileIsTTY(os.Stdout) }
		stderrIsTTY = func() bool { return fileIsTTY(os.Stderr) }
	})
	taskID, path := makeTodo(t, root, "fg-tty")
	_, _, err := capture(t, func() error { return commandStart(root, "", "foreground", taskID) })
	if err == nil || !strings.Contains(err.Error(), "前台启动模式需要交互终端") {
		t.Fatalf("err=%v", err)
	}
	if _, stat := os.Stat(path); stat != nil {
		t.Fatal("should remain in todo")
	}
}

func TestHerdrStartWritesWindow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("herdr fakes are POSIX")
	}
	root, _, fakeBin := setupBoard(t)
	log := filepath.Join(root, "herdr.log")
	t.Setenv("KANBAN_HERDR_LOG", log)
	t.Setenv("HERDR_ENV", "1")
	t.Setenv("HERDR_WORKSPACE_ID", "w1")
	writeFakeHerdr(t, filepath.Join(fakeBin, "herdr"), log)
	taskID, path := makeTodo(t, root, "herdr-start")
	out, _, err := capture(t, func() error { return commandStart(root, "claude", "herdr", taskID) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "启动方式=herdr") || !strings.Contains(out, "tab=w1:t9") {
		t.Fatalf("stdout=%s", out)
	}
	text, _ := os.ReadFile(filepath.Join(root, "working", filepath.Base(filepath.Dir(path)), "spec.md"))
	if !strings.Contains(string(text), "- WINDOW: herdr:w1:t9:w1:p9\n") {
		t.Fatalf("card=%s", text)
	}
}

func TestWindowsConsoleLauncher(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows console launcher only")
	}
	testConsoleStart(t)
}

func TestConsoleRejectedOffWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("console is the Windows default")
	}
	root, _, _ := setupBoard(t)
	taskID, path := makeTodo(t, root, "console-posix")
	original, _ := os.ReadFile(path)
	_, _, err := capture(t, func() error { return commandStart(root, "", "console", taskID) })
	if err == nil || !strings.Contains(err.Error(), "console") {
		t.Fatalf("err=%v", err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != string(original) {
		t.Fatal("claimed without console")
	}
}

func TestConsoleStartRecordsWindow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("covered by TestWindowsConsoleLauncher")
	}
	runtimeWindows = func() bool { return true }
	t.Cleanup(func() { runtimeWindows = func() bool { return isWindowsGOOS() } })
	testConsoleStart(t)
}

func testConsoleStart(t *testing.T) {
	t.Helper()
	root, _, _ := setupBoard(t)
	oldStart := startProcessFn
	startProcessFn = func(argv []string, env map[string]string, cwd string, console bool) (*startedProc, error) {
		if !console {
			t.Fatal("expected console process")
		}
		if cwd != filepath.Dir(root) {
			t.Fatalf("cwd=%s", cwd)
		}
		ch := make(chan int, 1)
		ch <- 0
		p := &startedProc{proc: &os.Process{Pid: 4242}, wait: ch}
		code := 0
		p.code = &code
		return p, nil
	}
	t.Cleanup(func() { startProcessFn = oldStart })
	taskID, path := makeTodo(t, root, "console-start")
	out, _, err := capture(t, func() error { return commandStart(root, "claude", "console", taskID) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "启动方式=console") || !strings.Contains(out, "PID=4242") {
		t.Fatalf("stdout=%s", out)
	}
	text, _ := os.ReadFile(filepath.Join(root, "working", filepath.Base(filepath.Dir(path)), "spec.md"))
	if !strings.Contains(string(text), "- WINDOW: console\n") {
		t.Fatalf("card=%s", text)
	}
}

// A herdr pane runs PowerShell on Windows: a quoted executable path only runs
// behind the call operator &, otherwise the shell prints the line back verbatim
// and the agent never starts.
func TestPaneCommandQuotesForTheContainerShell(t *testing.T) {
	t.Cleanup(func() { runtimeWindows = func() bool { return isWindowsGOOS() } })

	runtimeWindows = func() bool { return true }
	got, err := paneCommand(process.ProcessInvocation{
		Argv: []string{`C:\Program Files\codex\codex.cmd`, "exec", "it's"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `& 'C:\Program Files\codex\codex.cmd' 'exec' 'it''s'`
	if got != want {
		t.Fatalf("windows got %q want %q", got, want)
	}

	// When argv hides behind %VAR% references, the pane command must assign the variables back first.
	got, err = paneCommand(process.ProcessInvocation{
		Argv:     []string{`C:\Windows\system32\cmd.exe`, "/d", "/s", "/v:off", "/c", "%KDR_0% %KDR_1%"},
		ShellEnv: map[string]string{"KDR_1": "exec", "KDR_0": `"C:\codex.cmd"`},
	})
	if err != nil {
		t.Fatal(err)
	}
	want = `$env:KDR_0='"C:\codex.cmd"'; $env:KDR_1='exec'; & 'C:\Windows\system32\cmd.exe' '/d' '/s' '/v:off' '/c' '%KDR_0% %KDR_1%'`
	if got != want {
		t.Fatalf("batch got %q want %q", got, want)
	}

	runtimeWindows = func() bool { return false }
	got, err = paneCommand(process.ProcessInvocation{Argv: []string{"/usr/bin/codex", "exec", "it's"}})
	if err != nil {
		t.Fatal(err)
	}
	want = `/usr/bin/codex exec 'it'"'"'s'`
	if got != want {
		t.Fatalf("posix got %q want %q", got, want)
	}
}

// A terminal container treats the command as one line plus Enter, so argv with a
// newline must fail outright rather than send half a command.
func TestPaneCommandRejectsControlCharacters(t *testing.T) {
	t.Cleanup(func() { runtimeWindows = func() bool { return isWindowsGOOS() } })
	for _, value := range []string{"a\nb", "a\rb", "a\x00b"} {
		for _, windows := range []bool{true, false} {
			runtimeWindows = func() bool { return windows }
			if _, err := paneCommand(process.ProcessInvocation{Argv: []string{"codex", value}}); err == nil {
				t.Fatalf("windows=%v value=%q accepted", windows, value)
			}
			if _, err := paneCommand(process.ProcessInvocation{
				Argv:     []string{"cmd.exe", "/c", "%KDR_0%"},
				ShellEnv: map[string]string{"KDR_0": value},
			}); err == nil {
				t.Fatalf("windows=%v shellenv=%q accepted", windows, value)
			}
		}
	}
}

// A Windows line goes through a line editor, so it refuses every control
// character; a POSIX line keeps refusing only CR, LF and NUL.
func TestWindowsHerdrCoreControlCharsInPaneCommand(t *testing.T) {
	t.Cleanup(func() { runtimeWindows = func() bool { return isWindowsGOOS() } })
	for _, value := range []string{"a\x1bb", "a\tb", "a\bb", "a\x03b", "a\x7fb", "a\u009bb"} {
		invocations := []process.ProcessInvocation{
			{Argv: []string{"codex", value}},
			{Argv: []string{"cmd.exe"}, ShellEnv: map[string]string{"KDR_0": value}},
		}
		for _, invocation := range invocations {
			runtimeWindows = func() bool { return true }
			if _, err := paneCommand(invocation); err == nil {
				t.Errorf("windows accepted %q", value)
			}
			runtimeWindows = func() bool { return false }
			if _, err := paneCommand(invocation); err != nil {
				t.Errorf("posix refused %q: %v", value, err)
			}
		}
	}
}

// When PowerShell 5.1 hands arguments to a native exe it rebuilds the command
// line, swallowing embedded double quotes and dropping empty arguments. So on
// Windows an invocation bound for a terminal container always takes cmd.exe's
// variable-reference form, batch or not; directly spawned launchers keep native argv.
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
		if _, err := launchInvocation(LaunchPlan{Launcher: launcher}, process.AgentProgram{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, launcher := range []string{"console", "foreground"} {
		if _, err := launchInvocation(LaunchPlan{Launcher: launcher}, process.AgentProgram{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if shell != 3 || direct != 2 {
		t.Fatalf("shell=%d direct=%d", shell, direct)
	}
}
