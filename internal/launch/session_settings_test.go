package launch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func extractSettingsFlag(t *testing.T, args []string) string {
	t.Helper()
	idx := slices.Index(args, "--settings")
	testassert.False(t, idx < 0 || idx+1 >= len(args), "argv %q does not contain --settings <path>", args)
	return args[idx+1]
}

// cmdArguments returns the argument list that a Windows cmd.exe invocation
// carries in KANDER_CMD_ variables (see process.NewProcessInvocation), so a
// test can read the flags of a batch or shell launch. Any other argv is
// returned as it is.
func cmdArguments(argv []string, env map[string]string) []string {
	if len(argv) != 6 || argv[4] != "/c" {
		return argv
	}
	var out []string
	for _, ref := range strings.Fields(argv[5]) {
		name := strings.Trim(ref, "%!")
		value, ok := env[name]
		if !ok || len(name) == len(ref) {
			return argv
		}
		if len(value) >= 2 && strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`) {
			value = strings.ReplaceAll(value[1:len(value)-1], `""`, `"`)
		}
		out = append(out, value)
	}
	return out
}

func readSettingsObject(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err, "read settings file %s: %v", path, err)
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		t.Fatalf("invalid JSON in %s: %v\nraw=%s", path, err, data)
	}
	return obj
}

func TestSessionSettingsFileLocationPrivacyAndPruning(t *testing.T) {
	home := filepath.Join(t.TempDir(), "client")
	t.Setenv(config.EnvClientHome, home)

	now := time.Date(2026, 12, 6, 23, 0, 0, 0, time.UTC)
	oldNow := nowFn
	nowFn = func() time.Time { return now }
	t.Cleanup(func() { nowFn = oldNow })

	dir, err := ensureSessionSettingsDir("")
	testassert.NoErr(t, err)
	wantDir := filepath.Join(home, launchSettingsDirName)
	testassert.Eq(t, dir, wantDir, "dir")

	staleJSON := filepath.Join(dir, "stale-old.json")
	freshJSON := filepath.Join(dir, "fresh-recent.json")
	staleOther := filepath.Join(dir, "keep-old.txt")
	for _, item := range []struct {
		path string
		age  time.Duration
	}{
		{staleJSON, 25 * time.Hour},
		{freshJSON, 23 * time.Hour},
		{staleOther, 48 * time.Hour},
	} {
		testassert.NoErr(t, os.WriteFile(item.path, []byte(`{}`), 0o600))
		ts := now.Add(-item.age)
		testassert.NoErr(t, os.Chtimes(item.path, ts, ts))
	}

	var symlinkTarget string
	var symlinkPath string
	if runtime.GOOS != "windows" {
		symlinkTarget = filepath.Join(t.TempDir(), "outside.json")
		testassert.NoErr(t, os.WriteFile(symlinkTarget, []byte(`{}`), 0o600))
		oldTime := now.Add(-48 * time.Hour)
		testassert.NoErr(t, os.Chtimes(symlinkTarget, oldTime, oldTime))
		symlinkPath = filepath.Join(dir, "linked-old.json")
		testassert.NoErr(t, os.Symlink(symlinkTarget, symlinkPath))
	}

	written, err := writeSessionSettingsFile(
		map[string]any{"trustedWorkspaces": []any{"{cwd}"}},
		sessionSettingsSpec{LaunchDir: `/work/dir "a" \ {b}`, Prefix: "20261206-demo-task"},
	)
	testassert.NoErr(t, err)
	testassert.Eq(t, filepath.Dir(written), wantDir, "written")
	testassert.False(t, !strings.HasPrefix(filepath.Base(written), "20261206-demo-task-") || !strings.HasSuffix(written, ".json"), "unexpected filename %q", filepath.Base(written))
	if runtime.GOOS != "windows" {
		dirInfo, err := os.Stat(wantDir)
		testassert.NoErr(t, err)
		testassert.Eq(t, dirInfo.Mode().Perm(), 0o700, "dir perm")
		fileInfo, err := os.Stat(written)
		testassert.NoErr(t, err)
		testassert.Eq(t, fileInfo.Mode().Perm(), 0o600, "file perm")
	}
	obj := readSettingsObject(t, written)
	testassert.DeepEq(t, obj, map[string]any{"trustedWorkspaces": []any{`/work/dir "a" \ {b}`}}, "decoded")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(staleJSON))), "stale .json file was not pruned")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(freshJSON)), "fresh .json file within 24h must be kept")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(staleOther)), "non-.json file must be kept")
	if symlinkTarget != "" {
		testassert.NoErr(t, testassert.ErrOf(os.Stat(symlinkTarget)), "pruning must never follow symlinks")
		testassert.NoErr(t, testassert.ErrOf(os.Lstat(symlinkPath)), "symlink entry should not be treated as a regular file")
	}
}

func TestSessionSettingsNotWrittenWhenPlaceholderAbsent(t *testing.T) {
	home := filepath.Join(t.TempDir(), "client")
	t.Setenv(config.EnvClientHome, home)

	def := config.AgentFor("agy")
	def.Args.Start = []string{"--model", "{model}", "--prompt-interactive"}
	def.Args.Resume = []string{"--conversation", "{session}", "--prompt-interactive"}
	installGlobalAgentDef(t, "agy", def)
	cfg := config.DefaultConfig()
	testassert.
		// Overridden agy definition still carries session_settings, but the template omits {session_settings}.
		NotNil(t, config.AgentFor("agy").SessionSettings, "expected agy definition to keep session_settings")
	prepared, err := prepareAgentArguments("agy", "m1", "high", AgentSession{Agent: "agy"}, false, cfg, sessionSettingsSpec{LaunchDir: "/tmp/worktree", Prefix: "20261206-no-placeholder-task"})
	testassert.NoErr(t, err)
	testassert.Eq(t, prepared.SettingsFile, "", "expected no settings file,")
	testassert.True(t, slices.Equal(prepared.Args, []string{"--model", "m1", "--prompt-interactive"}), "args=%q", prepared.Args)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Join(home, launchSettingsDirName)))), "launch-settings dir must not be created when no file is written")
}

func TestShouldRemoveSessionSettingsCases(t *testing.T) {
	boom := errors.New("boom")
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"nil error keeps file", nil, false},
		{"cleanup closed cleanly removes file", &LaunchFailure{Err: boom, Verdict: verdictCleanup}, true},
		{"cleanup with close error keeps file", &LaunchFailure{Err: boom, Verdict: verdictCleanup, CloseError: "kill failed"}, false},
		{"delivery unknown keeps file", &LaunchFailure{Err: boom, Verdict: verdictCleanup, DeliveryUnknown: true}, false},
		{"verdict keep keeps file", &LaunchFailure{Err: boom, Verdict: verdictKeep}, false},
		{"verdict superseded keeps file", &LaunchFailure{Err: boom, Verdict: verdictSuperseded}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testassert.Eq(t, shouldRemoveSessionSettings(tc.err), tc.want, "shouldRemoveSessionSettings(")
		})
	}
}

func TestSessionSettingsJoinPreservesPath(t *testing.T) {
	paths := []string{
		`/home/alice/client/launch-settings/20261206-agy-task-0123456789abcdef.json`,
		`/home/alice's work/kander client (v2)/launch-settings/20261206-agy-task-0123456789abcdef.json`,
		`C:\Users\Alice O'Brien\AppData\Local\kander\client\launch-settings\20261206-agy-task-0123456789abcdef.json`,
	}
	for _, path := range paths {
		testassert.NotContains(t, path, `"`, "test path contains double quote")
		argv := []string{"agy", "--settings", path, "--prompt-interactive"}

		posix := posixJoin(argv)
		if runtime.GOOS != "windows" {
			out, err := exec.Command("sh", "-c", `set -- `+posix+`; printf '%s\n' "$3"`).Output()
			testassert.NoErr(t, err, "sh parse %q: %v", posix, err)
			got := strings.TrimSuffix(string(out), "\n")
			testassert.False(t, got != path, "posixJoin decoded %q, want %q (line=%s)", got, path, posix)
		} else {
			testassert.Contains(t, posix, posixQuote(path), "posixJoin")
		}

		ps := powershellJoin(argv, nil)
		const marker = " '--settings' "
		_, after, ok := strings.Cut(ps, marker)
		testassert.True(t, ok, "powershellJoin=%q missing %q", ps, marker)
		quoted, _, ok := strings.Cut(after, " '--prompt-interactive'")
		testassert.True(t, ok, "powershellJoin=%q missing trailing flag", ps)
		testassert.False(t, !strings.HasPrefix(quoted, "'") || !strings.HasSuffix(quoted, "'"), "powershellJoin settings arg %q is not single-quoted", quoted)
		testassert.NotContains(t, quoted, `"`, "powershellJoin settings arg")
		unquoted := strings.ReplaceAll(quoted[1:len(quoted)-1], "''", "'")
		testassert.Eq(t, unquoted, path, "powershellJoin unquoted=%q, want %q (line=%s)", unquoted, path, ps)
	}
}

func captureShellArgs(t *testing.T) *[]string {
	t.Helper()
	var captured []string
	prev := newShellInvocation
	newShellInvocation = func(p process.AgentProgram, args []string, env map[string]string) (process.ProcessInvocation, error) {
		captured = slices.Clone(args)
		return prev(p, args, env)
	}
	t.Cleanup(func() { newShellInvocation = prev })
	return &captured
}

func TestRemoteStartWithRemoteWritesWorkspacePathToSessionSettings(t *testing.T) {
	skipOnWindows(t)
	f := newStartBaseFixture(t)
	card := f.todo(t, "agy-remote-settings", "- INTEGRATION_TARGET: v2")
	worktree := f.worktree(t, card.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", worktree)
	captured := captureShellArgs(t)

	fakeRoot := filepath.Dir(os.Getenv("KANBAN_TMUX_LOG"))
	scans := fakeAgyConversations(t, func() string { return lastCommand(t, fakeRoot) })
	testassert.NoErr(t, testassert.ErrOf(StartRemote("agy", "tmux", card.TaskID)))
	requireOneAgyScan(t, scans)

	settingsPath := extractSettingsFlag(t, *captured)
	settingsIdx := slices.Index(*captured, "--settings")
	promptIdx := slices.Index(*captured, "--prompt-interactive")
	testassert.False(t, settingsIdx < 0 || promptIdx < 0 || settingsIdx >= promptIdx, "--settings must appear before --prompt-interactive: %q", *captured)
	testassert.Eq(t, filepath.Dir(settingsPath), filepath.Join(f.session.Home, launchSettingsDirName), "settings file")
	// Successful launch keeps the settings file.
	obj := readSettingsObject(t, settingsPath)
	wantDir := filepath.Clean(worktree)
	projectDir := filepath.Clean(remote.ProjectDir(f.cwd))
	testassert.NotEq(t, wantDir, projectDir, "test setup error: worktree")
	testassert.DeepEq(t, obj, map[string]any{"trustedWorkspaces": []any{wantDir}}, "settings=%#v, want trustedWorkspaces=[%q] (not projectDir %q)", obj, wantDir, projectDir)
}

func TestStartChatAndTriageWriteLaunchDirToSessionSettingsAndKeepOnSuccess(t *testing.T) {
	skipOnWindows(t)
	t.Run("chat", func(t *testing.T) {
		root, _, _ := setupBoard(t)
		useChatConfig(t, "agy", "tmux")
		captured := captureShellArgs(t)
		testassert.NoErr(t, testassert.ErrOf(StartChat(ChatRequest{Root: root, Message: "hello agy"})))
		settingsPath := extractSettingsFlag(t, *captured)
		testassert.DeepEq(t, readSettingsObject(t, settingsPath), map[string]any{"trustedWorkspaces": []any{filepath.Dir(root)}}, "chat settings")
		testassert.NoErr(t, testassert.ErrOf(os.Stat(settingsPath)), "settings file must remain after successful chat launch")
	})

	t.Run("triage", func(t *testing.T) {
		root, _, _ := setupBoard(t)
		request := triageRequest(t, root)
		request.Agent, request.Launcher = "agy", "tmux"
		captured := captureShellArgs(t)
		testassert.NoErr(t, testassert.ErrOf(StartTriage(request)))
		settingsPath := extractSettingsFlag(t, *captured)
		wantDir := filepath.Dir(filepath.Join(parentDir(root), "task-context"))
		testassert.DeepEq(t, readSettingsObject(t, settingsPath), map[string]any{"trustedWorkspaces": []any{wantDir}}, "triage settings")
	})

	t.Run("chat with overridden session_settings", func(t *testing.T) {
		root, _, _ := setupBoard(t)
		def := config.AgentFor("agy")
		def.RenameCommand = ""
		def.SessionSettings = map[string]any{"trustedWorkspaces": []any{"{cwd}"}, "customSetting": "from-overlay"}
		installGlobalAgentDef(t, "agy", def)
		oldLoad := loadEffective
		loadEffective = func() (*config.Config, error) {
			cfg := envConfig("codex", "tmux", map[string]string{"large": "agy", "small": "codex"})
			cfg.ChatAgent = "agy"
			return cfg, nil
		}
		t.Cleanup(func() { loadEffective = oldLoad })
		captured := captureShellArgs(t)
		testassert.NoErr(t, testassert.ErrOf(StartChat(ChatRequest{Root: root, Message: "hello custom"})))
		settingsPath := extractSettingsFlag(t, *captured)
		want := map[string]any{"trustedWorkspaces": []any{filepath.Dir(root)}, "customSetting": "from-overlay"}
		testassert.DeepEq(t, readSettingsObject(t, settingsPath), want, "overridden settings")
	})
}

func TestSessionSettingsCleanupAndRetentionOnFailure(t *testing.T) {
	skipOnWindows(t)

	t.Run("cleanup closed container deletes settings file", func(t *testing.T) {
		root, _, _ := setupBoard(t)
		useChatConfig(t, "agy", "tmux")
		t.Setenv("KANBAN_TMUX_RESPAWN_FAIL", "1")
		captured := captureShellArgs(t)
		testassert.Err(t, testassert.ErrOf(StartChat(ChatRequest{Root: root, Message: "fail cleanly"})), "expected chat launch failure")
		settingsPath := extractSettingsFlag(t, *captured)
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(settingsPath))), "settings file %s must be removed after cleanup closed container", settingsPath)
	})

	t.Run("container close failure keeps settings file", func(t *testing.T) {
		root, _, _ := setupBoard(t)
		useChatConfig(t, "agy", "tmux")
		t.Setenv("KANBAN_TMUX_RESPAWN_FAIL", "1")
		t.Setenv("KANBAN_TMUX_KILL_FAIL", "1")
		captured := captureShellArgs(t)
		testassert.Err(t, testassert.ErrOf(StartChat(ChatRequest{Root: root, Message: "close fails"})), "expected chat launch failure")
		settingsPath := extractSettingsFlag(t, *captured)
		testassert.NoErr(t, testassert.ErrOf(os.Stat(settingsPath)), "settings file %s must be kept when closing container failed", settingsPath)
	})

	t.Run("started-unresolved keeps settings file", func(t *testing.T) {
		_, _, task, _, _ := remoteLifecycleFixture(t, "agy-unresolved-settings")
		// Freeze agy discovery with no matching transcript so launch fails after sending the
		// command (DeliveryUnknown -> started-unresolved, container kept).
		frozenDiscoveryClock(t)
		agyBrainDir(t)
		captured := captureShellArgs(t)

		_, err := StartRemote("agy", "tmux", task.TaskID)
		var unresolved *UnresolvedError
		testassert.True(t, errors.As(err, &unresolved), "err=%v, want UnresolvedError", err)
		settingsPath := extractSettingsFlag(t, *captured)
		testassert.NoErr(t, testassert.ErrOf(os.Stat(settingsPath)), "settings file %s must be kept on started-unresolved", settingsPath)
	})

	t.Run("superseded launch keeps settings file", func(t *testing.T) {
		offset := lateFailureClock(t)
		_, session, task, _, _ := remoteLifecycleFixture(t, "agy-superseded-settings")
		const mode = "hook:agy-transcript"
		orig := sessionProviders[mode]
		wrapped := orig.(sessionDiscoverer)
		frozenDiscoveryClock(t)
		agyBrainDir(t)
		sessionProviders[mode] = supersedeDuringScan{
			sessionDiscoverer: wrapped,
			supersede:         func() { endStartAttempt(t, session, task.TaskID, "takeover", offset) },
		}
		t.Cleanup(func() { sessionProviders[mode] = orig })
		captured := captureShellArgs(t)

		res, err := StartRemote("agy", "tmux", task.TaskID)
		testassert.NoErr(t, err, "superseded start returned")
		testassert.True(t, res.Superseded, "expected Superseded=true, got %+v", res)
		settingsPath := extractSettingsFlag(t, *captured)
		testassert.NoErr(t, testassert.ErrOf(os.Stat(settingsPath)), "settings file %s must be kept when superseded", settingsPath)
	})

	failWindowExecution := func(t *testing.T) {
		t.Helper()
		prev := remoteFixtureMiddleware
		remoteFixtureMiddleware = func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/execution") && r.Method == http.MethodPost {
					body, _ := io.ReadAll(r.Body)
					r.Body = io.NopCloser(bytes.NewReader(body))
					if strings.Contains(string(body), `"action":"window"`) {
						http.Error(w, "simulated window update failure", http.StatusInternalServerError)
						return
					}
				}
				next.ServeHTTP(w, r)
			})
		}
		t.Cleanup(func() { remoteFixtureMiddleware = prev })
	}

	t.Run("remote cleanup before command send with rollback success deletes settings file", func(t *testing.T) {
		failWindowExecution(t)
		_, _, task, _, _ := remoteLifecycleFixture(t, "agy-rollback-ok-settings")
		tmuxLog := filepath.Join(t.TempDir(), "tmux")
		t.Setenv("KANBAN_TMUX_LOG", tmuxLog)

		rollbackCalled := false
		prevAbandon := abandonUnlaunchedGenerationFn
		abandonUnlaunchedGenerationFn = func(ctx context.Context, service *remote.Session, credential remote.Credential, takeover bool, journal *remote.ActionJournal, reason string) error {
			rollbackCalled = true
			return prevAbandon(ctx, service, credential, takeover, journal, reason)
		}
		t.Cleanup(func() { abandonUnlaunchedGenerationFn = prevAbandon })
		captured := captureShellArgs(t)

		_, err := StartRemote("agy", "tmux", task.TaskID)
		testassert.Err(t, err, "expected remote launch failure")
		var unresolved *UnresolvedError
		testassert.False(t, errors.As(err, &unresolved), "clean rollback must not return UnresolvedError, got %v", err)
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(tmuxLog+".command"))), "expected failure before command send, but %s.command exists", tmuxLog)
		testassert.NoErr(t, testassert.ErrOf(os.Stat(tmuxLog+".kill")), "expected container close (%s.kill), got", tmuxLog)
		testassert.True(t, rollbackCalled, "expected server rollback to be invoked")
		settingsPath := extractSettingsFlag(t, *captured)
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(settingsPath))), "settings file %s must be removed after clean rollback", settingsPath)
	})

	t.Run("remote rollback failure returning started-unresolved keeps settings file", func(t *testing.T) {
		failWindowExecution(t)
		_, _, task, _, _ := remoteLifecycleFixture(t, "agy-rollback-fail-settings")
		tmuxLog := filepath.Join(t.TempDir(), "tmux")
		t.Setenv("KANBAN_TMUX_LOG", tmuxLog)

		rollbackCalled := false
		prevAbandon := abandonUnlaunchedGenerationFn
		abandonUnlaunchedGenerationFn = func(ctx context.Context, service *remote.Session, credential remote.Credential, takeover bool, journal *remote.ActionJournal, reason string) error {
			rollbackCalled = true
			return errors.New("simulated rollback timeout")
		}
		t.Cleanup(func() { abandonUnlaunchedGenerationFn = prevAbandon })
		captured := captureShellArgs(t)

		_, err := StartRemote("agy", "tmux", task.TaskID)
		var unresolved *UnresolvedError
		testassert.True(t, errors.As(err, &unresolved), "err=%v, want UnresolvedError", err)
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(tmuxLog+".command"))), "expected failure before command send, but %s.command exists", tmuxLog)
		testassert.NoErr(t, testassert.ErrOf(os.Stat(tmuxLog+".kill")), "expected container close (%s.kill), got", tmuxLog)
		testassert.True(t, rollbackCalled, "expected server rollback to be invoked")
		settingsPath := extractSettingsFlag(t, *captured)
		testassert.NoErr(t, testassert.ErrOf(os.Stat(settingsPath)), "settings file %s must be kept when rollback fails and returns started-unresolved", settingsPath)
	})
}

type supersedeDuringScan struct {
	sessionDiscoverer
	supersede func()
}

func (s supersedeDuringScan) Scan(l sessionLaunch, previous map[string]struct{}) (sessionScan, error) {
	s.supersede()
	return s.sessionDiscoverer.Scan(l, previous)
}

func TestSessionSettingsRemovedOnFailedDirectProcessLaunch(t *testing.T) {
	root, _, _ := setupBoard(t)
	id, _ := makeTodo(t, root, "agy-direct-fail")

	prevStart := startProcessFn
	var captured []string
	startProcessFn = func(argv []string, env map[string]string, dir string, detached bool) (*startedProc, error) {
		captured = cmdArguments(argv, env)
		return nil, errors.New("exec failed")
	}
	t.Cleanup(func() { startProcessFn = prevStart })

	prevTTY := stdinIsTTY
	prevOutTTY := stdoutIsTTY
	prevErrTTY := stderrIsTTY
	stdinIsTTY = func() bool { return true }
	stdoutIsTTY = func() bool { return true }
	stderrIsTTY = func() bool { return true }
	t.Cleanup(func() {
		stdinIsTTY, stdoutIsTTY, stderrIsTTY = prevTTY, prevOutTTY, prevErrTTY
	})
	testassert.Err(t, testassert.ErrOf(localStart(root, "agy", "foreground", id)), "expected foreground launch failure")
	settingsPath := extractSettingsFlag(t, captured)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(settingsPath))), "settings file %s must be removed when process failed to start", settingsPath)
}

func TestRemoteStartRefusesSessionSettingsPlaceholderWithoutDefinitionBeforeClaim(t *testing.T) {
	skipOnWindows(t)
	f := newStartBaseFixture(t)
	card := f.todo(t, "missing-session-settings", "- INTEGRATION_TARGET: v2")
	installGlobalAgent(t, "bad-settings", map[string]any{
		"path":    "claude",
		"args":    map[string]any{"start": []string{"--settings", "{session_settings}"}, "resume": []string{"--resume", "{session}"}},
		"session": map[string]any{"mode": "generated"},
	})
	t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))
	_, err := StartRemote("bad-settings", "tmux", card.TaskID)
	f.refused(t, card.TaskID, err, "bad-settings")
}

func TestCmdArgumentsDecodesWindowsInvocation(t *testing.T) {
	argv := []string{`C:\Windows\system32\cmd.exe`, "/d", "/s", "/v:off", "/c", "%KANDER_CMD_AB_0% %KANDER_CMD_AB_1% %KANDER_CMD_AB_2%"}
	env := map[string]string{
		"KANDER_CMD_AB_0": `"C:\Program Files\agy\agy.cmd"`,
		"KANDER_CMD_AB_1": "--settings",
		"KANDER_CMD_AB_2": `"C:\Temp\a ""b"".json"`,
	}
	want := []string{`C:\Program Files\agy\agy.cmd`, "--settings", `C:\Temp\a "b".json`}
	got := cmdArguments(argv, env)
	testassert.True(t, slices.Equal(got, want), "cmdArguments = %q, want %q", got, want)
	plain := []string{"agy", "--settings", "/tmp/s.json"}
	if got := cmdArguments(plain, nil); !slices.Equal(got, plain) {
		t.Fatalf("plain argv changed: %q", got)
	}
}
