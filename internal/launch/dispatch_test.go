package launch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestDispatchPromptTranslations(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	for _, lang := range []string{"en", "cn", "ja"} {
		config.ApplyLanguageArgument([]string{"kander", "--lang", lang})
		d := board.Dispatch{Input: board.DispatchInput{ID: "prompt-one", TaskID: "20260908-prompt-task", Kind: "fix"}, Authorization: board.ExecutionAuthorization{DispatchID: "prompt-one", Epoch: 4}}
		prompt, err := DispatchInstruction(config.InstallPaths{}, d)
		testassert.NoErr(t, err)
		for _, part := range []string{"--dispatch-id prompt-one", "--execution-epoch 4", "--expect-revision", "--delivery-commit", "--disposition", "replayed=false"} {
			testassert.Contains(t, prompt, part, "%s missing %s: %s", lang, part, prompt)
		}
	}
}

// A wrap-up completion binds the source_commit of its evidence and takes no disposition, so the
// prompt names that exact command and never offers the disposition flag or the integration file
// as one.
func TestDispatchPromptWrapUpNamesSourceCommit(t *testing.T) {
	source := strings.Repeat("d", 40)
	d := board.Dispatch{
		Input: board.DispatchInput{ID: "wrap-one", TaskID: "20260908-prompt-task", Kind: "wrap-up", Evidence: board.DispatchEvidence{WrapUp: &board.DispatchWrapUpBinding{
			Artifact: board.ArtifactReference{TaskID: "20260908-prompt-task", Path: "dispatches/wrap-one/integration.json"},
			Git:      board.DispatchIntegration{SourceCommit: source},
		}}},
		Authorization: board.ExecutionAuthorization{DispatchID: "wrap-one", Epoch: 3},
	}
	prompt, err := DispatchInstruction(config.InstallPaths{}, d)
	testassert.NoErr(t, err)
	command := "kander move 20260908-prompt-task done --result completed --dispatch-id wrap-one --execution-epoch 3 --delivery-commit " + source + ";"
	for _, part := range []string{command, "INTEGRATION: dispatches/wrap-one/integration.json (read-only integration evidence, not a disposition argument)"} {
		testassert.Contains(t, prompt, part, "prompt lacks")
	}
	testassert.False(t, strings.Contains(prompt, "--disposition") || strings.Contains(prompt, "<final full SHA>"), "wrap-up prompt offers a disposition or a placeholder commit: %s", prompt)
}

// probe.Error and launch.Error unwrap to their cause, so errors.Is finds the sentinel.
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

// kander start --json reports an agent or a terminal program missing from PATH with the code
// executable_not_found, and a missing environment variable of the terminal definition with
// another code.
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

// realDir is dir with its symbolic links resolved, as Git reports a main
// worktree.
func realDir(t *testing.T, dir string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(dir)
	testassert.NoErr(t, err)
	return resolved
}

// enterSubdirectory turns the process directory into a subdirectory of a
// checkout, so the execution directory must be found as its main worktree.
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

// isolateExecutionDirTest keeps the user's home, Git configuration and
// terminal definitions out of the test before any fixture runs. The terminal
// definitions are read again after the fixture moves HOME, and again for the
// next test.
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

func TestRemoteStartWithoutAWorktreeRecordsTheMainCheckout(t *testing.T) {
	skipOnWindows(t)
	isolateExecutionDirTest(t)
	// Protocol 5 preserves unbound in-place execution for a no-origin checkout.
	previous := remoteFixtureMiddleware
	remoteFixtureMiddleware = func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/version" {
				_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: 5, MinProtocol: 5})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	t.Cleanup(func() { remoteFixtureMiddleware = previous })
	_, session, card, _, _ := remoteLifecycleFixture(t, "execution-dir-in-place")
	terminal.ReloadDefinitions()
	checkout, err := os.Getwd()
	testassert.NoErr(t, err)
	lifecycleGit(t, checkout, "init", "-q")
	testkit.WriteFile(t, filepath.Join(checkout, "CLAUDE.md"), "@~/.agents/kander/KANDER-AGENTS.md\n")
	lifecycleGit(t, checkout, "add", "CLAUDE.md")
	lifecycleGit(t, checkout, "commit", "-q", "-m", "fixture")
	enterSubdirectory(t, checkout)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", card.TaskID)))
	credential, found, err := session.Credential(card.TaskID)
	testassert.False(t, err != nil || !found || credential.Worktree != "", "a project without a Git remote got a worktree: %+v %v", credential, err)
	requireExecutionDir(t, credential.ProjectDir, checkout)
}

func TestRemoteOrchestratorRecordsTheMainCheckout(t *testing.T) {
	skipOnWindows(t)
	isolateExecutionDirTest(t)
	_, _, _ = setupBoard(t)
	terminal.ReloadDefinitions()
	checkout := t.TempDir()
	lifecycleGit(t, checkout, "init", "-q")
	lifecycleGit(t, checkout, "commit", "--allow-empty", "-q", "-m", "fixture")
	enterSubdirectory(t, checkout)
	t.Setenv("KANBAN_LAUNCH_CWD", checkout)
	t.Setenv(board.EnvBoardDir, filepath.Join(checkout, "forbidden-board"))
	home := filepath.Join(t.TempDir(), "client")
	t.Setenv(remote.EnvClientHome, home)
	srv, err := server.Open(server.Options{DataDir: filepath.Join(t.TempDir(), "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	connection, err := client.New(httpServer.URL, "fixture-host")
	testassert.NoErr(t, err)
	info, err := connection.Register(t.Context(), "execution-dir-project", "")
	testassert.NoErr(t, err)
	project := connection.Project(info.ID)
	const group = "20261127-execution-dir-group"
	task, err := project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "execution-dir-member", Title: "Record the execution directory", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	testassert.NoErr(t, testassert.ErrOf(project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)))
	cfg := envConfig("claude", "tmux", nil)
	cfg.Server.URL, cfg.Project.Name = httpServer.URL, info.Name
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	loadEffective = func() (*config.Config, error) { return cfg, nil }
	testassert.NoErr(t, testassert.ErrOf(StartOrchestrator(OrchestrateRequest{References: []string{group}, Handover: "Execute the group.", Agent: "claude", Launcher: "tmux"})))
	files, err := filepath.Glob(filepath.Join(home, "sessions", "*", "*.json"))
	testassert.False(t, err != nil || len(files) != 1, "missing private session context: %v %v", files, err)
	context := testkit.ReadJSON[remote.ExecutionContext](t, files[0])
	requireExecutionDir(t, context.ProjectDir, checkout)
}

// A pane-delivery executor runs before WINDOW is registered with the service.
// Its claimed card write must not fail the remote start (DE-16). The agents
// come from their definitions so every pane-delivery agent runs this case.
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

// DE-02: a fast executor's write no longer fails the session confirmation.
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
	record, _, err := board.CurrentExecution(root, taskID)
	testassert.False(t, err != nil || record.Status != board.ExecutionRunning || !strings.Contains(record.Session, "devin-new-session"), "record=%+v err=%v", record, err)
	testassert.Err(t, testassert.ErrOf(os.Stat(filepath.Join(root, "tmux.log.kill"))), "the confirmed launch closed its container")
}

// DE-02 reaches every agent whose session a launcher writes back after start. The
// list comes from the definitions, so a new agent cannot miss the fix.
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

// executorWrite stands in for the executor publishing progress on the card.
func executorWrite(t *testing.T, root, taskID string) {
	t.Helper()
	s, err := board.ReadSnapshot(root, taskID)
	testassert.NoErr(t, err)
	text := strings.TrimRight(s.Text, "\n") + "\n\n- executor progress\n"
	testassert.NoErr(t, board.UpdateDocument(root, taskID, board.UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision}), "executor write")
}

// stubDiscovery lets poll run on each session enumeration of a launch.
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

// remoteExecutorWrite stands in for a claimed executor publishing progress
// through the service before WINDOW is recorded.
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

// paneDiscoveryStubs prepares the session discovery of each pane agent. The
// function it returns runs after prompt delivery and before WINDOW is recorded.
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

// The test binary doubles as git: installFakeGit copies it under that name in
// front of PATH, and TestMain hands control to serveFakeGit, which records the
// arguments, delays the network commands a test names, can move a ref of the
// bare repository before an ls-remote, and then runs the real git.
const (
	envFakeGitReal = "KANDER_TEST_FAKE_GIT_REAL"
	envFakeGitLog  = "KANDER_TEST_FAKE_GIT_LOG"
	// envFakeGitSlow lists "<subcommand>=<duration>" pairs separated by commas.
	envFakeGitSlow = "KANDER_TEST_FAKE_GIT_SLOW"
	// envFakeGitRewind is "<bare>|<ref>|<commit>|<n>": the n-th ls-remote of
	// ref first points ref of the bare repository at commit.
	envFakeGitRewind = "KANDER_TEST_FAKE_GIT_REWIND"
)

// fakeGitSeparator joins the arguments of one call on its log line.
const fakeGitSeparator = "\x1f"

func serveFakeGit() {
	real := os.Getenv(envFakeGitReal)
	name := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	if real == "" || name != "git" {
		return
	}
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

// fakeGitSubcommand skips the "-c name=value" options git takes before its
// subcommand.
func fakeGitSubcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "-c" {
			i++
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
	// The log holds the earlier calls; this one is not written yet.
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

// installFakeGit puts the fake git in front of PATH for the rest of the test
// and returns the file its calls are recorded in.
func installFakeGit(t *testing.T) string {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skipf("git: %v", err)
	}
	self, err := os.Executable()
	testassert.NoErr(t, err)
	dir := t.TempDir()
	name := "git"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	data := []byte(testkit.ReadFile(t, self))
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, name), data, 0o700))
	log := filepath.Join(t.TempDir(), "git.log")
	t.Setenv(envFakeGitReal, real)
	t.Setenv(envFakeGitLog, log)
	// Each fake Git is a race-instrumented copy of this binary. Remove its
	// default one-second exit sleep so it does not consume command deadlines.
	// The parent detector is already initialized; keep all other options.
	t.Setenv("GORACE", os.Getenv("GORACE")+" atexit_sleep_ms=0")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

// fakeGitCalls returns the recorded calls of one subcommand.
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

// A coordinator whose fix evidence is wrong learns it from the notify itself:
// the command fails with the list of problems, the server keeps no proposal,
// and the corrected evidence sent again without a dispatch ID creates one.
func TestRemoteNotifyRefusesWrongFixEvidenceAndAcceptsTheCorrection(t *testing.T) {
	_, session, card, _, _ := remoteLifecycleFixture(t, "remote-fix-evidence")
	grant, err := session.Project.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", PolicyRevision: session.PolicyRevision(), ClientID: session.Client.ClientID(), ExecutionID: "fix-evidence-holder", Owner: "claude", Start: &api.StartInput{Session: "claude fix evidence", Window: "tmux:$1:@1:%1"}})
	testassert.NoErr(t, err)
	credential := remote.Credential{ServerURL: session.ServerURL, ProjectID: session.Info.ID, TaskID: card.TaskID, ClientID: session.Client.ClientID(), ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
	testassert.NoErr(t, session.SaveCredential(credential))
	testassert.NoErr(
		// A notify is refused while the start has not ended.
		t, testassert.ErrOf(session.Project.Execution(t.Context(), "", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, *credential.Claim())))
	testassert.NotEq(t, session.Info.BoardPath, "", "the session does not name the board of the test server")
	reviewed := boardtest.ReviewedFinding(t, session.Info.BoardPath, card.TaskID)
	// The coordinator is another client of the project.
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "coordinator"))

	evidence := func(previous string) string {
		t.Helper()
		binding := board.DispatchFixBinding{BatchID: reviewed.BatchID, Findings: []board.DispatchFindingReference{{FindingRef: board.FindingRef{RunID: reviewed.RunID, FindingID: reviewed.FindingID}, PreviousRunID: previous}}}
		data := testkit.MarshalJSON(t, board.DispatchEvidence{Fix: &binding})
		return string(data)
	}
	file := filepath.Join(t.TempDir(), "evidence.json")
	write := func(previous string) {
		t.Helper()
		testassert.NoErr(t, os.WriteFile(file, []byte(evidence(previous)), 0o600))
	}
	notify := func() (api.CollabRequest, error) {
		return NotifyRemote(card.TaskID, "Fix the reviewed finding", "", "", true, 120, DispatchOptions{Kind: "fix", Base: reviewed.Commit, EvidenceFile: file})
	}

	write("earlier")
	_, err = notify()
	var refusal *api.Error
	testassert.False(t, !errors.As(err, &refusal) || refusal.Code != api.CodeBoardRejected || refusal.BoardCode != "board.dispatch_evidence_invalid", "wrong evidence: %v", err)
	for _, want := range []string{reviewed.RunID + "/PM-01", "previous_run_id", `"earlier"`, "kander notify"} {
		testassert.Contains(t, refusal.Message, want, "refusal lacks")
	}
	requests, err := session.Project.Requests(t.Context(), card.TaskID)
	testassert.False(t, err != nil || len(requests) != 0, "a refused notify left proposals: %+v %v", requests, err)

	write("")
	request, err := notify()
	testassert.False(t, err != nil || request.Status != api.RequestOpen || request.Dispatch == nil || request.Dispatch.Kind != "fix", "corrected notify: %+v %v", request, err)
	requests, err = session.Project.Requests(t.Context(), card.TaskID)
	testassert.False(t, err != nil || len(requests) != 1, "proposals after the correction: %+v %v", requests, err)
}

// A role that names an agent this version cannot use fails when the role is used,
// with a message that names the agent and says why.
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

// Each role is judged on its own: an unusable large-scale agent does not block a
// usable Chat Agent, and the other way round. Start-side preflights refuse first.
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
