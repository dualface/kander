package launch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestErrorsUnwrapToExecutableNotFound(t *testing.T) {
	for _, err := range []interface {
		error
		Unwrap() error
	}{
		&probe.Error{Message: "probe", Err: process.ErrExecutableNotFound},
		&Error{Message: "launch", Err: process.ErrExecutableNotFound},
	} {
		testassert.False(t, err.Unwrap() != process.ErrExecutableNotFound || !errors.Is(err, process.ErrExecutableNotFound), "%T does not reach the sentinel: %v", err, err)
	}
	testassert.False(t, errors.Is(launchError("launch.task_id_is_required"), process.ErrExecutableNotFound), "an error without a cause reached the sentinel")
}

func TestStartJSONCodeOfMissingExecutables(t *testing.T) {
	skipOnWindows(t)
	for _, tc := range []struct {
		name, agent string
		setup       func(t *testing.T, cfg *config.Config, fakeRoot string)
		want        bool
	}{
		{"agent", "custom", func(t *testing.T, _ *config.Config, fakeRoot string) {
			installGlobalAgent(t, "custom", map[string]any{
				"path":    filepath.Join(fakeRoot, "missing-agent"),
				"args":    map[string]any{"start": []string{}, "resume": []string{"resume", "{session}"}},
				"session": map[string]any{"mode": "none"},
			})
		}, true},
		{"terminal", "codex", func(t *testing.T, _ *config.Config, _ string) {
			previous := lookPath
			lookPath = func(name string) (string, error) {
				if name == "tmux" {
					return "", exec.ErrNotFound
				}
				return previous(name)
			}
			t.Cleanup(func() { lookPath = previous })
		}, true},
		{"environment", "codex", func(t *testing.T, _ *config.Config, _ string) {
			t.Setenv("TMUX", "")
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, _, task, _, fakeRoot := remoteLifecycleFixture(t, "missing-executable-"+tc.name)
			tc.setup(t, cfg, fakeRoot)
			status, stdout, stderr := runJSON(func() int { return runStart(tc.agent, "tmux", []string{task.TaskID}) })
			var object struct {
				Error command.Notice `json:"error"`
			}
			testassert.False(t, status != 1 || stdout != "" || json.Unmarshal([]byte(stderr), &object) != nil || object.Error.Code == "", "status=%d stdout=%q stderr=%q", status, stdout, stderr)
			got := object.Error.Code == CodeExecutableNotFound
			testassert.False(t, got != tc.want, "code=%q message=%q, want executable_not_found=%t", object.Error.Code, object.Error.Message, tc.want)
		})
	}
}

func realDir(t *testing.T, dir string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(dir)
	testassert.NoErr(t, err)
	return resolved
}

func enterSubdirectory(t *testing.T, checkout string) {
	t.Helper()
	sub := filepath.Join(checkout, "nested", "dir")
	testassert.NoErr(t, os.MkdirAll(sub, 0o755))
	t.Chdir(sub)
}

func requireExecutionDir(t *testing.T, got, checkout string) {
	t.Helper()
	testassert.False(t, got == "" || realDir(t, got) != realDir(t, checkout), "execution directory = %q, want the main checkout %q", got, checkout)
}

func isolateExecutionDirTest(t *testing.T) {
	t.Helper()
	isolateTestGit(t)
	t.Setenv("HOME", t.TempDir())
	t.Chdir(t.TempDir())
	terminal.ReloadDefinitions()
	t.Cleanup(terminal.ReloadDefinitions)
}

func TestRemoteStartWithAWorktreeRecordsTheMainCheckout(t *testing.T) {
	skipOnWindows(t)
	isolateExecutionDirTest(t)
	source, head := integrationGit(t)
	lifecycleGit(t, source, "branch", "v2", head)
	bare := filepath.Join(t.TempDir(), "common.git")
	lifecycleGit(t, source, "clone", "--bare", source, bare)
	_, session, card, _, _ := remoteLifecycleFixture(t, "execution-dir-worktree", bare)
	terminal.ReloadDefinitions()
	checkout, err := os.Getwd()
	testassert.NoErr(t, err)
	worktree := taskWorktreePath(t, card.TaskID, "g1")
	t.Setenv("KANBAN_LAUNCH_CWD", worktree)
	enterSubdirectory(t, checkout)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", card.TaskID)))
	credential, found, err := session.Credential(card.TaskID)
	testassert.False(t, err != nil || !found || credential.Worktree != worktree, "managed workspace: %+v %v", credential, err)
	requireExecutionDir(t, credential.ProjectDir, checkout)
}

func TestRemoteStartOutsideGitRecordsTheLaunchDirectory(t *testing.T) {
	skipOnWindows(t)
	isolateExecutionDirTest(t)

	_, session, card, _, _ := remoteLifecycleFixture(t, "execution-dir-in-place")
	terminal.ReloadDefinitions()
	checkout, err := os.Getwd()
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", card.TaskID)))
	credential, found, err := session.Credential(card.TaskID)
	testassert.False(t, err != nil || !found || credential.Worktree != "", "a project without a Git remote got a worktree: %+v %v", credential, err)
	requireExecutionDir(t, credential.ProjectDir, checkout)
}

func TestPaneDeliveryExecutorWriteKeepsTheStart(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	covered := map[string]bool{}
	setupBoard(t)
	testassert.NoErr(t, testassert.ErrOf(loadEffective()))
	for _, name := range config.AgentNames() {
		definition := config.AgentFor(name)
		if definition.PromptDelivery == nil || definition.PromptDelivery.Mode != "pane" {
			continue
		}
		covered[name] = true
		t.Run(name, func(t *testing.T) {
			stub, ok := paneDiscoveryStubs[name]
			testassert.True(t, ok, "%s delivers through a pane and has no discovery stub", name)
			var (
				session       *remote.Session
				taskID        string
				sessionAppear func() error
				wrote         atomic.Bool
				wroteRev      atomic.Uint64
				writeErrMu    sync.Mutex
				writeErr      error
			)
			inject := sync.OnceFunc(func() {
				err := sessionAppear()
				if err == nil {
					var rev uint64
					rev, err = remoteExecutorWrite(t.Context(), session, taskID)
					wroteRev.Store(rev)
				}
				writeErrMu.Lock()
				writeErr = err
				writeErrMu.Unlock()
				wrote.Store(true)
			})
			observed := observeExecutionUpdates(t, func(update api.ExecutionUpdate) bool {
				if update.Action == api.ExecutionWindow {
					inject()
				}
				return false
			})
			_, sessionValue, card, _, fakeRoot := remoteLifecycleFixture(t, "pane-"+name)
			session, taskID = sessionValue, card.TaskID
			t.Setenv("KANBAN_TMUX_PANE_OUTPUT", definition.PromptDelivery.Ready.Match)
			launchDir, err := os.Getwd()
			testassert.NoErr(t, err)
			sessionAppear = stub(t, launchDir)
			result, err := StartRemote(name, "tmux", taskID)
			testassert.False(t, err != nil || result.Superseded, "result=%+v err=%v", result, err)
			writeErrMu.Lock()
			injectedErr := writeErr
			writeErrMu.Unlock()
			testassert.NoErr(t, injectedErr, "executor write before window update")
			testassert.True(t, wrote.Load(), "window update hook did not run")
			testassert.NotEq(t, len(observed.confirms()), 0, "session confirmation did not run")
			testassert.False(t, containerClosed(fakeRoot), "the confirmed launch closed its container")
			after, err := session.Project.Show(t.Context(), taskID)
			testassert.NoErr(t, err)
			if after.State != "working" || !strings.Contains(after.Text, "executor progress") || board.MetadataFrom(after.Text, board.FieldWindow) == "" {
				t.Fatalf("state=%s window=%q text=%q", after.State, board.MetadataFrom(after.Text, board.FieldWindow), after.Text)
			}
			testassert.False(t, after.Revision <= wroteRev.Load(), "revision did not advance after executor write: wrote=%d after=%d", wroteRev.Load(), after.Revision)
			credential, found, err := session.Credential(taskID)
			testassert.False(t, err != nil || !found, "missing launch credential: found=%v err=%v", found, err)
			state, err := session.Project.ExecutionState(t.Context(), taskID, *credential.Claim())
			testassert.False(t, err != nil || state.Record.Status != board.ExecutionRunning || !strings.Contains(state.Record.Session, name+"-race"), "state=%+v err=%v", state, err)
		})
	}
	for _, name := range []string{"kimi", "droid"} {
		testassert.CheckTrue(t, covered[name], "%s no longer delivers through a pane: review DE-16 for it", name)
	}
}

func TestStartConfirmsSessionOverExecutorWrite(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	taskID, _ := makeTodo(t, root, "confirm-race")
	stubDiscovery(t, func(call int) []string {
		if call == 1 {
			return []string{"existing"}
		}
		if call == 2 {
			executorWrite(t, root, taskID)
		}
		return []string{"existing", "devin-new-session"}
	})
	testassert.NoErr(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "devin", "tmux", taskID) })))
	record, _, err := boardtest.CurrentExecution(root, taskID)
	testassert.False(t, err != nil || record.Status != board.ExecutionRunning || !strings.Contains(record.Session, "devin-new-session"), "record=%+v err=%v", record, err)
	testassert.Err(t, testassert.ErrOf(os.Stat(filepath.Join(root, "tmux.log.kill"))), "the confirmed launch closed its container")
}

func TestSessionConfirmationAppliesBySessionDefinition(t *testing.T) {
	setupBoard(t)
	testassert.NoErr(t, testassert.ErrOf(loadEffective()))
	applies := map[string]bool{}
	for _, name := range config.AgentNames() {
		session := config.AgentFor(name).Session
		if config.SessionPersistsAfterStart(&session) {
			applies[name] = true
		}
	}
	for _, name := range []string{"agy", "devin", "droid", "kimi", "opencode"} {
		testassert.CheckTrue(t, applies[name], "%s no longer writes its session back after start: review DE-02 for it", name)
	}
}

func executorWrite(t *testing.T, root, taskID string) {
	t.Helper()
	s, err := boardtest.ReadSnapshot(root, taskID)
	testassert.NoErr(t, err)
	text := strings.TrimRight(s.Text, "\n") + "\n\n- executor progress\n"
	testassert.NoErr(t, boardtest.UpdateDocument(root, taskID, board.UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision}), "executor write")
}

func stubDiscovery(t *testing.T, poll func(call int) []string) {
	t.Helper()
	calls := 0
	previous := enumerateSessionsFn
	enumerateSessionsFn = func(context.Context, *config.SessionDiscovery, *process.AgentProgram, string, string) ([]string, error) {
		calls++
		return poll(calls), nil
	}
	t.Cleanup(func() { enumerateSessionsFn = previous })
}

func remoteExecutorWrite(ctx context.Context, session *remote.Session, taskID string) (uint64, error) {
	credential, found, err := session.Credential(taskID)
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, fmt.Errorf("missing launch credential for %s", taskID)
	}
	current, err := session.Project.Show(ctx, taskID)
	if err != nil {
		return 0, err
	}
	text := strings.TrimRight(current.Text, "\n") + "\n\n- executor progress\n"
	updated, err := session.Project.PutDocument(ctx, "pane-executor-progress", taskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: current.Revision}, credential.Claim())
	if err != nil {
		return 0, err
	}
	if updated.Revision <= current.Revision {
		return 0, fmt.Errorf("executor write did not advance revision: before=%d after=%d", current.Revision, updated.Revision)
	}
	return updated.Revision, nil
}

var paneDiscoveryStubs = map[string]func(t *testing.T, launchDir string) func() error{
	"kimi": func(t *testing.T, _ string) func() error {
		stubKimiDiscovery(t, "kimi-race")
		return func() error { return nil }
	},
	"droid": func(t *testing.T, launchDir string) func() error {
		sessions := droidHome(t)
		return func() error {
			path := filepath.Join(sessions, "race", "droid-race.jsonl")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return err
			}
			return os.WriteFile(path, []byte(droidHeader("droid-race", launchDir)), 0o600)
		}
	},
}

const (
	envFakeGitReal = "KANDER_TEST_FAKE_GIT_REAL"
	envFakeGitLog  = "KANDER_TEST_FAKE_GIT_LOG"

	envFakeGitSlow = "KANDER_TEST_FAKE_GIT_SLOW"

	envFakeGitRewind   = "KANDER_TEST_FAKE_GIT_REWIND"
	envFakeGitFailOnce = "KANDER_TEST_FAKE_GIT_FAIL_ONCE"
)

const fakeGitSeparator = "\x1f"

func serveFakeGit() {
	real := os.Getenv(envFakeGitReal)
	name := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	if real == "" || name != "git" {
		return
	}
	guardFakeGitForward(real)
	args := os.Args[1:]
	sub := fakeGitSubcommand(args)
	if sub == "ls-remote" {
		rewindBeforeLsRemote(real, args)
	}
	if path := os.Getenv(envFakeGitLog); path != "" {
		if f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			_, _ = f.WriteString(strings.Join(args, fakeGitSeparator) + "\n")
			_ = f.Close()
		}
	}
	for _, pair := range strings.Split(os.Getenv(envFakeGitSlow), ",") {
		command, delay, ok := strings.Cut(pair, "=")
		if d, err := time.ParseDuration(delay); ok && err == nil && command == sub {
			time.Sleep(d)
		}
	}
	if spec := os.Getenv(envFakeGitFailOnce); spec != "" {
		if sentinel, needle, ok := strings.Cut(spec, "|"); ok && sentinel != "" && needle != "" && strings.Contains(strings.Join(args, " "), needle) {
			if f, err := os.OpenFile(sentinel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil {
				_ = f.Close()
				os.Exit(1)
			}
		}
	}
	cmd := exec.Command(real, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		os.Exit(exit.ExitCode())
	case err != nil:
		os.Exit(128)
	}
	os.Exit(0)
}

func fakeGitSubcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "-c" || args[i] == "-C" || args[i] == "--git-dir" || args[i] == "--work-tree" {
			i++
			continue
		}
		if args[i] == "--no-optional-locks" {
			continue
		}
		return args[i]
	}
	return ""
}

func rewindBeforeLsRemote(real string, args []string) {
	parts := strings.Split(os.Getenv(envFakeGitRewind), "|")
	if len(parts) != 4 || len(args) == 0 || args[len(args)-1] != parts[1] {
		return
	}

	data, _ := os.ReadFile(os.Getenv(envFakeGitLog))
	seen := 0
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Split(line, fakeGitSeparator)
		if fakeGitSubcommand(fields) == "ls-remote" && fields[len(fields)-1] == parts[1] {
			seen++
		}
	}
	if parts[3] == strconv.Itoa(seen+1) {
		_ = exec.Command(real, "--git-dir", parts[0], "update-ref", parts[1], parts[2]).Run()
	}
}

func fakeGitCalls(t *testing.T, log, sub string) [][]string {
	t.Helper()
	data, err := os.ReadFile(log)
	testassert.False(t, err != nil && !os.IsNotExist(err), err)
	var calls [][]string
	for line := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, fakeGitSeparator)
		if fakeGitSubcommand(fields) == sub {
			calls = append(calls, fields)
		}
	}
	return calls
}

func TestUnavailableAgentsFailOnUse(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.KanbanAgents["hard"] = "newagent"
	cfg.ChatAgent = "newagent"

	_, err := requireAgentProgram("newagent", cfg)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "newagent") || err.Error() != config.UnavailableAgentError("newagent").Error(), "an unknown agent reference: %v", err)
	testassert.ErrContains(t, testassert.ErrOf3(sessionDefaults(cfg, "hard", "", "")), "newagent", "start defaults for an unknown agent")
	testassert.ErrContains(t, testassert.ErrOf3(chatDefaults(cfg)), "newagent", "chat with an unknown Chat Agent")
	testassert.ErrContains(t, testassert.ErrOf3(sessionDefaults(cfg, "standard", "futureagent", "")), "futureagent", "an explicit unknown agent")
}

func TestChatAndStartPreflightJudgeTheirOwnAgent(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.KanbanAgents["hard"] = "newagent"
	cfg.ChatAgent = "codex"
	_, _, err := chatDefaults(cfg)
	testassert.False(t, err != nil && strings.Contains(err.Error(), "newagent"), "an unknown hard-tier agent blocked the Chat Agent: %v", err)
	cfg.KanbanAgents["hard"] = "codex"
	cfg.ChatAgent = "newagent"
	testassert.ErrContains(t, testassert.ErrOf3(chatDefaults(cfg)), "newagent", "an unknown Chat Agent must be refused")
	testassert.ErrContains(t, agentPreflight(cfg, "newagent"), "newagent", "the shared preflight must refuse an unknown agent first")
}
