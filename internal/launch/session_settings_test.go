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
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

func extractSettingsFlag(t *testing.T, args []string) string {
	t.Helper()
	idx := slices.Index(args, "--settings")
	if idx < 0 || idx+1 >= len(args) {
		t.Fatalf("argv %q does not contain --settings <path>", args)
	}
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
	if err != nil {
		t.Fatalf("read settings file %s: %v", path, err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	wantDir := filepath.Join(home, launchSettingsDirName)
	if dir != wantDir {
		t.Fatalf("dir=%q, want %q", dir, wantDir)
	}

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
		if err := os.WriteFile(item.path, []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		ts := now.Add(-item.age)
		if err := os.Chtimes(item.path, ts, ts); err != nil {
			t.Fatal(err)
		}
	}

	var symlinkTarget string
	var symlinkPath string
	if runtime.GOOS != "windows" {
		symlinkTarget = filepath.Join(t.TempDir(), "outside.json")
		if err := os.WriteFile(symlinkTarget, []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		oldTime := now.Add(-48 * time.Hour)
		if err := os.Chtimes(symlinkTarget, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
		symlinkPath = filepath.Join(dir, "linked-old.json")
		if err := os.Symlink(symlinkTarget, symlinkPath); err != nil {
			t.Fatal(err)
		}
	}

	written, err := writeSessionSettingsFile(
		map[string]any{"trustedWorkspaces": []any{"{cwd}"}},
		sessionSettingsSpec{LaunchDir: `/work/dir "a" \ {b}`, Prefix: "20261206-demo-task"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(written) != wantDir {
		t.Fatalf("written=%q, want under %q", written, wantDir)
	}
	if !strings.HasPrefix(filepath.Base(written), "20261206-demo-task-") || !strings.HasSuffix(written, ".json") {
		t.Fatalf("unexpected filename %q", filepath.Base(written))
	}
	if runtime.GOOS != "windows" {
		dirInfo, err := os.Stat(wantDir)
		if err != nil {
			t.Fatal(err)
		}
		if perm := dirInfo.Mode().Perm(); perm != 0o700 {
			t.Fatalf("dir perm=%#o, want 0700", perm)
		}
		fileInfo, err := os.Stat(written)
		if err != nil {
			t.Fatal(err)
		}
		if perm := fileInfo.Mode().Perm(); perm != 0o600 {
			t.Fatalf("file perm=%#o, want 0600", perm)
		}
	}
	obj := readSettingsObject(t, written)
	if !reflect.DeepEqual(obj, map[string]any{"trustedWorkspaces": []any{`/work/dir "a" \ {b}`}}) {
		t.Fatalf("decoded=%#v", obj)
	}
	if _, err := os.Stat(staleJSON); !os.IsNotExist(err) {
		t.Fatalf("stale .json file was not pruned: %v", err)
	}
	if _, err := os.Stat(freshJSON); err != nil {
		t.Fatalf("fresh .json file within 24h must be kept: %v", err)
	}
	if _, err := os.Stat(staleOther); err != nil {
		t.Fatalf("non-.json file must be kept: %v", err)
	}
	if symlinkTarget != "" {
		if _, err := os.Stat(symlinkTarget); err != nil {
			t.Fatalf("pruning must never follow symlinks: %v", err)
		}
		if _, err := os.Lstat(symlinkPath); err != nil {
			t.Fatalf("symlink entry should not be treated as a regular file: %v", err)
		}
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
	// Overridden agy definition still carries session_settings, but the template omits {session_settings}.
	if config.AgentFor("agy").SessionSettings == nil {
		t.Fatal("expected agy definition to keep session_settings")
	}
	prepared, err := prepareAgentArguments("agy", "m1", "high", AgentSession{Agent: "agy"}, false, cfg, sessionSettingsSpec{
		LaunchDir: "/tmp/worktree",
		Prefix:    "20261206-no-placeholder-task",
	})
	if err != nil {
		t.Fatal(err)
	}
	if prepared.SettingsFile != "" {
		t.Fatalf("expected no settings file, got %q", prepared.SettingsFile)
	}
	if !slices.Equal(prepared.Args, []string{"--model", "m1", "--prompt-interactive"}) {
		t.Fatalf("args=%q", prepared.Args)
	}
	if _, err := os.Stat(filepath.Join(home, launchSettingsDirName)); !os.IsNotExist(err) {
		t.Fatalf("launch-settings dir must not be created when no file is written: %v", err)
	}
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
			if got := shouldRemoveSessionSettings(tc.err); got != tc.want {
				t.Fatalf("shouldRemoveSessionSettings(%+v) = %t, want %t", tc.err, got, tc.want)
			}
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
		if strings.Contains(path, `"`) {
			t.Fatalf("test path contains double quote: %q", path)
		}
		argv := []string{"agy", "--settings", path, "--prompt-interactive"}

		posix := posixJoin(argv)
		if runtime.GOOS != "windows" {
			out, err := exec.Command("sh", "-c", `set -- `+posix+`; printf '%s\n' "$3"`).Output()
			if err != nil {
				t.Fatalf("sh parse %q: %v", posix, err)
			}
			if got := strings.TrimSuffix(string(out), "\n"); got != path {
				t.Fatalf("posixJoin decoded %q, want %q (line=%s)", got, path, posix)
			}
		} else {
			if !strings.Contains(posix, posixQuote(path)) {
				t.Fatalf("posixJoin=%q missing quoted %q", posix, path)
			}
		}

		ps := powershellJoin(argv, nil)
		const marker = " '--settings' "
		_, after, ok := strings.Cut(ps, marker)
		if !ok {
			t.Fatalf("powershellJoin=%q missing %q", ps, marker)
		}
		quoted, _, ok := strings.Cut(after, " '--prompt-interactive'")
		if !ok {
			t.Fatalf("powershellJoin=%q missing trailing flag", ps)
		}
		if !strings.HasPrefix(quoted, "'") || !strings.HasSuffix(quoted, "'") {
			t.Fatalf("powershellJoin settings arg %q is not single-quoted", quoted)
		}
		if strings.Contains(quoted, `"`) {
			t.Fatalf("powershellJoin settings arg %q must not contain double quotes", quoted)
		}
		unquoted := strings.ReplaceAll(quoted[1:len(quoted)-1], "''", "'")
		if unquoted != path {
			t.Fatalf("powershellJoin unquoted=%q, want %q (line=%s)", unquoted, path, ps)
		}
	}
}

func TestRemoteStartWithRemoteWritesWorkspacePathToSessionSettings(t *testing.T) {
	skipOnWindows(t)
	f := newStartBaseFixture(t)
	card := f.todo(t, "agy-remote-settings", "- INTEGRATION_TARGET: v2")
	worktree := f.worktree(t, card.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", worktree)

	var captured []string
	prevShell := newShellInvocation
	newShellInvocation = func(p process.AgentProgram, args []string, env map[string]string) (process.ProcessInvocation, error) {
		captured = slices.Clone(args)
		return prevShell(p, args, env)
	}
	t.Cleanup(func() { newShellInvocation = prevShell })

	fakeRoot := filepath.Dir(os.Getenv("KANBAN_TMUX_LOG"))
	scans := fakeAgyConversations(t, func() string { return lastCommand(t, fakeRoot) })

	if _, err := StartRemote("agy", "tmux", card.TaskID); err != nil {
		t.Fatal(err)
	}
	requireOneAgyScan(t, scans)

	settingsPath := extractSettingsFlag(t, captured)
	settingsIdx := slices.Index(captured, "--settings")
	promptIdx := slices.Index(captured, "--prompt-interactive")
	if settingsIdx < 0 || promptIdx < 0 || settingsIdx >= promptIdx {
		t.Fatalf("--settings must appear before --prompt-interactive: %q", captured)
	}
	if filepath.Dir(settingsPath) != filepath.Join(f.session.Home, launchSettingsDirName) {
		t.Fatalf("settings file %q not under client home launch-settings", settingsPath)
	}
	// Successful launch keeps the settings file.
	obj := readSettingsObject(t, settingsPath)
	wantDir := filepath.Clean(worktree)
	projectDir := filepath.Clean(remote.ProjectDir(f.cwd))
	if wantDir == projectDir {
		t.Fatalf("test setup error: worktree %q equals projectDir %q", wantDir, projectDir)
	}
	if !reflect.DeepEqual(obj, map[string]any{"trustedWorkspaces": []any{wantDir}}) {
		t.Fatalf("settings=%#v, want trustedWorkspaces=[%q] (not projectDir %q)", obj, wantDir, projectDir)
	}
}

func TestStartChatAndTriageWriteLaunchDirToSessionSettingsAndKeepOnSuccess(t *testing.T) {
	skipOnWindows(t)
	t.Run("chat", func(t *testing.T) {
		root, _, _ := setupBoard(t)
		useChatConfig(t, "agy", "tmux")

		var captured []string
		prevShell := newShellInvocation
		newShellInvocation = func(p process.AgentProgram, args []string, env map[string]string) (process.ProcessInvocation, error) {
			captured = slices.Clone(args)
			return prevShell(p, args, env)
		}
		t.Cleanup(func() { newShellInvocation = prevShell })

		if _, err := StartChat(ChatRequest{Root: root, Message: "hello agy"}); err != nil {
			t.Fatal(err)
		}
		settingsPath := extractSettingsFlag(t, captured)
		obj := readSettingsObject(t, settingsPath)
		wantDir := filepath.Dir(root)
		if !reflect.DeepEqual(obj, map[string]any{"trustedWorkspaces": []any{wantDir}}) {
			t.Fatalf("chat settings=%#v, want trustedWorkspaces=[%q]", obj, wantDir)
		}
		if _, err := os.Stat(settingsPath); err != nil {
			t.Fatalf("settings file must remain after successful chat launch: %v", err)
		}
	})

	t.Run("triage", func(t *testing.T) {
		root, _, _ := setupBoard(t)
		request := triageRequest(t, root)
		request.Agent, request.Launcher = "agy", "tmux"

		var captured []string
		prevShell := newShellInvocation
		newShellInvocation = func(p process.AgentProgram, args []string, env map[string]string) (process.ProcessInvocation, error) {
			captured = slices.Clone(args)
			return prevShell(p, args, env)
		}
		t.Cleanup(func() { newShellInvocation = prevShell })

		if _, err := StartTriage(request); err != nil {
			t.Fatal(err)
		}
		settingsPath := extractSettingsFlag(t, captured)
		obj := readSettingsObject(t, settingsPath)
		wantDir := filepath.Dir(filepath.Join(parentDir(root), "task-context"))
		if !reflect.DeepEqual(obj, map[string]any{"trustedWorkspaces": []any{wantDir}}) {
			t.Fatalf("triage settings=%#v, want trustedWorkspaces=[%q]", obj, wantDir)
		}
	})

	t.Run("chat with overridden session_settings", func(t *testing.T) {
		root, _, _ := setupBoard(t)
		def := config.AgentFor("agy")
		def.RenameCommand = ""
		def.SessionSettings = map[string]any{
			"trustedWorkspaces": []any{"{cwd}"},
			"customSetting":     "from-overlay",
		}
		installGlobalAgentDef(t, "agy", def)
		oldLoad := loadEffective
		loadEffective = func() (*config.Config, error) {
			cfg := envConfig("codex", "tmux", map[string]string{"large": "agy", "small": "codex"})
			cfg.ChatAgent = "agy"
			return cfg, nil
		}
		t.Cleanup(func() { loadEffective = oldLoad })

		var captured []string
		prevShell := newShellInvocation
		newShellInvocation = func(p process.AgentProgram, args []string, env map[string]string) (process.ProcessInvocation, error) {
			captured = slices.Clone(args)
			return prevShell(p, args, env)
		}
		t.Cleanup(func() { newShellInvocation = prevShell })

		if _, err := StartChat(ChatRequest{Root: root, Message: "hello custom"}); err != nil {
			t.Fatal(err)
		}
		settingsPath := extractSettingsFlag(t, captured)
		obj := readSettingsObject(t, settingsPath)
		want := map[string]any{
			"trustedWorkspaces": []any{filepath.Dir(root)},
			"customSetting":     "from-overlay",
		}
		if !reflect.DeepEqual(obj, want) {
			t.Fatalf("overridden settings=%#v, want %#v", obj, want)
		}
	})
}

func TestSessionSettingsCleanupAndRetentionOnFailure(t *testing.T) {
	skipOnWindows(t)

	t.Run("cleanup closed container deletes settings file", func(t *testing.T) {
		root, _, _ := setupBoard(t)
		useChatConfig(t, "agy", "tmux")
		t.Setenv("KANBAN_TMUX_RESPAWN_FAIL", "1")

		var captured []string
		prevShell := newShellInvocation
		newShellInvocation = func(p process.AgentProgram, args []string, env map[string]string) (process.ProcessInvocation, error) {
			captured = slices.Clone(args)
			return prevShell(p, args, env)
		}
		t.Cleanup(func() { newShellInvocation = prevShell })

		if _, err := StartChat(ChatRequest{Root: root, Message: "fail cleanly"}); err == nil {
			t.Fatal("expected chat launch failure")
		}
		settingsPath := extractSettingsFlag(t, captured)
		if _, err := os.Stat(settingsPath); !os.IsNotExist(err) {
			t.Fatalf("settings file %s must be removed after cleanup closed container: %v", settingsPath, err)
		}
	})

	t.Run("container close failure keeps settings file", func(t *testing.T) {
		root, _, _ := setupBoard(t)
		useChatConfig(t, "agy", "tmux")
		t.Setenv("KANBAN_TMUX_RESPAWN_FAIL", "1")
		t.Setenv("KANBAN_TMUX_KILL_FAIL", "1")

		var captured []string
		prevShell := newShellInvocation
		newShellInvocation = func(p process.AgentProgram, args []string, env map[string]string) (process.ProcessInvocation, error) {
			captured = slices.Clone(args)
			return prevShell(p, args, env)
		}
		t.Cleanup(func() { newShellInvocation = prevShell })

		if _, err := StartChat(ChatRequest{Root: root, Message: "close fails"}); err == nil {
			t.Fatal("expected chat launch failure")
		}
		settingsPath := extractSettingsFlag(t, captured)
		if _, err := os.Stat(settingsPath); err != nil {
			t.Fatalf("settings file %s must be kept when closing container failed: %v", settingsPath, err)
		}
	})

	t.Run("started-unresolved keeps settings file", func(t *testing.T) {
		_, _, task, _, _ := remoteLifecycleFixture(t, "agy-unresolved-settings")
		// Freeze agy discovery with no matching transcript so launch fails after sending the
		// command (DeliveryUnknown -> started-unresolved, container kept).
		frozenDiscoveryClock(t)
		agyBrainDir(t)

		var captured []string
		prevShell := newShellInvocation
		newShellInvocation = func(p process.AgentProgram, args []string, env map[string]string) (process.ProcessInvocation, error) {
			captured = slices.Clone(args)
			return prevShell(p, args, env)
		}
		t.Cleanup(func() { newShellInvocation = prevShell })

		_, err := StartRemote("agy", "tmux", task.TaskID)
		var unresolved *UnresolvedError
		if !errors.As(err, &unresolved) {
			t.Fatalf("err=%v, want UnresolvedError", err)
		}
		settingsPath := extractSettingsFlag(t, captured)
		if _, err := os.Stat(settingsPath); err != nil {
			t.Fatalf("settings file %s must be kept on started-unresolved: %v", settingsPath, err)
		}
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
			supersede: func() {
				endStartAttempt(t, session, task.TaskID, "takeover", offset)
			},
		}
		t.Cleanup(func() { sessionProviders[mode] = orig })

		var captured []string
		prevShell := newShellInvocation
		newShellInvocation = func(p process.AgentProgram, args []string, env map[string]string) (process.ProcessInvocation, error) {
			captured = slices.Clone(args)
			return prevShell(p, args, env)
		}
		t.Cleanup(func() { newShellInvocation = prevShell })

		res, err := StartRemote("agy", "tmux", task.TaskID)
		if err != nil {
			t.Fatalf("superseded start returned err=%v", err)
		}
		if !res.Superseded {
			t.Fatalf("expected Superseded=true, got %+v", res)
		}
		settingsPath := extractSettingsFlag(t, captured)
		if _, err := os.Stat(settingsPath); err != nil {
			t.Fatalf("settings file %s must be kept when superseded: %v", settingsPath, err)
		}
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

		var captured []string
		prevShell := newShellInvocation
		newShellInvocation = func(p process.AgentProgram, args []string, env map[string]string) (process.ProcessInvocation, error) {
			captured = slices.Clone(args)
			return prevShell(p, args, env)
		}
		t.Cleanup(func() { newShellInvocation = prevShell })

		_, err := StartRemote("agy", "tmux", task.TaskID)
		if err == nil {
			t.Fatal("expected remote launch failure")
		}
		var unresolved *UnresolvedError
		if errors.As(err, &unresolved) {
			t.Fatalf("clean rollback must not return UnresolvedError, got %v", err)
		}
		if _, statErr := os.Stat(tmuxLog + ".command"); !os.IsNotExist(statErr) {
			t.Fatalf("expected failure before command send, but %s.command exists", tmuxLog)
		}
		if _, statErr := os.Stat(tmuxLog + ".kill"); statErr != nil {
			t.Fatalf("expected container close (%s.kill), got %v", tmuxLog, statErr)
		}
		if !rollbackCalled {
			t.Fatal("expected server rollback to be invoked")
		}
		settingsPath := extractSettingsFlag(t, captured)
		if _, err := os.Stat(settingsPath); !os.IsNotExist(err) {
			t.Fatalf("settings file %s must be removed after clean rollback: %v", settingsPath, err)
		}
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

		var captured []string
		prevShell := newShellInvocation
		newShellInvocation = func(p process.AgentProgram, args []string, env map[string]string) (process.ProcessInvocation, error) {
			captured = slices.Clone(args)
			return prevShell(p, args, env)
		}
		t.Cleanup(func() { newShellInvocation = prevShell })

		_, err := StartRemote("agy", "tmux", task.TaskID)
		var unresolved *UnresolvedError
		if !errors.As(err, &unresolved) {
			t.Fatalf("err=%v, want UnresolvedError", err)
		}
		if _, statErr := os.Stat(tmuxLog + ".command"); !os.IsNotExist(statErr) {
			t.Fatalf("expected failure before command send, but %s.command exists", tmuxLog)
		}
		if _, statErr := os.Stat(tmuxLog + ".kill"); statErr != nil {
			t.Fatalf("expected container close (%s.kill), got %v", tmuxLog, statErr)
		}
		if !rollbackCalled {
			t.Fatal("expected server rollback to be invoked")
		}
		settingsPath := extractSettingsFlag(t, captured)
		if _, err := os.Stat(settingsPath); err != nil {
			t.Fatalf("settings file %s must be kept when rollback fails and returns started-unresolved: %v", settingsPath, err)
		}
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

	if _, err := localStart(root, "agy", "foreground", id); err == nil {
		t.Fatal("expected foreground launch failure")
	}
	settingsPath := extractSettingsFlag(t, captured)
	if _, err := os.Stat(settingsPath); !os.IsNotExist(err) {
		t.Fatalf("settings file %s must be removed when process failed to start: %v", settingsPath, err)
	}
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
	if got := cmdArguments(argv, env); !slices.Equal(got, want) {
		t.Fatalf("cmdArguments = %q, want %q", got, want)
	}
	plain := []string{"agy", "--settings", "/tmp/s.json"}
	if got := cmdArguments(plain, nil); !slices.Equal(got, plain) {
		t.Fatalf("plain argv changed: %q", got)
	}
}
