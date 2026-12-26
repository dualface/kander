package launch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func remoteGitFixture(t *testing.T, slug string) (*remote.Session, api.Task, string) {
	t.Helper()
	source, head := integrationGit(t)
	lifecycleGit(t, source, "branch", "v2", head)
	bare := filepath.Join(t.TempDir(), "common.git")
	lifecycleGit(t, source, "clone", "--bare", source, bare)
	_, session, task, forbidden, _ := remoteLifecycleFixture(t, slug, bare)
	return session, task, forbidden
}

func TestRemoteNativeResumeRenamesExactlyOnce(t *testing.T) {
	skipOnWindows(t)
	session, card, _ := remoteGitFixture(t, "native-session-rename")
	command := "/rename {name}"
	def := config.AgentFor("claude")
	def.RenameCommand = command
	def.RenameDelivery = &config.RenameDelivery{}
	installGlobalAgentDef(t, "claude", def)
	t.Setenv("KANBAN_TMUX_PANE_OUTPUT", "agent screen")
	launcher := registerStatusLauncher(t, "status-native-resume", "claude")
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g1"))
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", launcher, card.TaskID)))
	prior := markRemoteExecutorStopped(t, session, card.TaskID)
	log := os.Getenv("KANBAN_TMUX_LOG") + ".send-keys"
	want := strings.ReplaceAll(command, "{name}", sessionName(windowName(board.Entry{TaskID: card.TaskID}, card.Text)))
	before := mustRead(t, log)
	testassert.Eq(t, strings.Count(before, want+"\n"), 1, "start delivered")
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g2"))
	testassert.Eq(t, RunResumeRemote([]string{card.TaskID, "--message", "Continue this session", "--launcher", launcher}), 0, "resume exit")
	after := mustRead(t, log)
	round, ok := strings.CutPrefix(after, before)
	testassert.False(t, !ok || strings.Count(round, want+"\n") != 1, "resume delivered %q, want one %q", round, want)
	current, ok, err := session.Credential(card.TaskID)
	testassert.False(t, err != nil || !ok || current.Generation != prior.Generation+1 || current.Session != prior.Session, "native resume did not keep the agent session: found=%t error=%v", ok, err)
}

func markRemoteExecutorStopped(t *testing.T, session *remote.Session, task string) remote.Credential {
	t.Helper()
	credential, found, err := session.Credential(task)
	testassert.False(t, err != nil || !found, "credential: %v", err)
	child := exec.CommandContext(t.Context(), "sleep", "60")
	testassert.NoErr(t, child.Start())
	t.Cleanup(func() { _ = child.Process.Kill() })
	facts, err := process.ObserveProcess(t.Context(), child.Process.Pid)
	testassert.NoErr(t, err)
	boot, err := process.BootIdentity()
	testassert.NoErr(t, err)
	_ = child.Process.Kill()
	_ = child.Wait()
	credential.AgentPID, credential.AgentStart, credential.BootID = facts.PID, facts.Start, boot
	testassert.NoErr(t, remote.WriteCredential(session.Home, credential))
	got := observeLocalExecution(t.Context(), session, credential)
	testassert.False(t, got.Status != "stopped", "presence: %+v", got)
	return credential
}

func TestRemoteNativeResumePreservesIndexWorktreeAndUntrackedFiles(t *testing.T) {
	skipOnWindows(t)
	session, task, forbidden := remoteGitFixture(t, "native-local-continuation")
	first := taskWorktreePath(t, task.TaskID, "g1")
	t.Setenv("KANBAN_LAUNCH_CWD", first)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)))
	file := filepath.Join(first, "staged.txt")
	testassert.NoErr(t, os.WriteFile(file, []byte("staged version\n"), 0o600))
	lifecycleGit(t, first, "add", "staged.txt")
	testassert.NoErr(t, os.WriteFile(file, []byte("unstaged version\n"), 0o600))
	binary := []byte{0, 1, 2, 0, 255, '\n'}
	testassert.NoErr(t, os.WriteFile(filepath.Join(first, "untracked.bin"), binary, 0o600))
	old := markRemoteExecutorStopped(t, session, task.TaskID)
	second := taskWorktreePath(t, task.TaskID, "g2")
	t.Setenv("KANBAN_LAUNCH_CWD", second)
	testassert.Eq(t, RunResumeRemote([]string{task.TaskID, "--message", "Continue the preserved local edits"}), 0, "resume exit")
	next, found, err := session.Credential(task.TaskID)
	testassert.False(t, err != nil || !found || next.Generation != old.Generation+1 || next.ExecutionID == old.ExecutionID || next.Session != old.Session || next.Worktree != second, "continuation credential: %+v %v", next, err)
	for _, dir := range []string{first, second} {
		testassert.Eq(t, lifecycleGit(t, dir, "show", ":staged.txt"), "staged version", "index changed in %s", dir)
		actual, err := os.ReadFile(filepath.Join(dir, "staged.txt"))
		testassert.False(t, err != nil || string(actual) != "unstaged version\n", "working content: %q %v", actual, err)
		if actual, err := os.ReadFile(filepath.Join(dir, "untracked.bin")); err != nil || !bytes.Equal(actual, binary) {
			t.Fatalf("untracked bytes: %q %v", actual, err)
		}
	}
	testassert.Err(t, testassert.ErrOf(session.Project.Renew(t.Context(), task.TaskID, *old.Claim())), "predecessor retained write authority")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(forbidden))), "local board was used")
}

func TestRemoteResumeOfLiveAgentQueuesRequestWithoutLaunching(t *testing.T) {
	skipOnWindows(t)
	session, task, forbidden := remoteGitFixture(t, "resume-live-collaboration")
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)))
	before, _, _ := session.Credential(task.TaskID)
	facts, err := process.ObserveProcess(t.Context(), os.Getpid())
	testassert.NoErr(t, err)
	boot, err := process.BootIdentity()
	testassert.NoErr(t, err)
	before.AgentPID, before.AgentStart, before.BootID = facts.PID, facts.Start, boot
	testassert.NoErr(t, remote.WriteCredential(session.Home, before))
	log := os.Getenv("KANBAN_TMUX_LOG")
	prior, _ := os.ReadFile(log)
	testassert.Eq(t, RunResumeRemote([]string{task.TaskID, "--message", "Read this collaborative update"}), 0, "resume exit")
	after, _, _ := session.Credential(task.TaskID)
	testassert.Eq(t, before.ExecutionID, after.ExecutionID, "live resume replaced its executor")
	actual, _ := os.ReadFile(log)
	testassert.True(t, bytes.Equal(prior, actual), "requesting client invoked the terminal")
	requests, err := session.Project.Requests(t.Context(), task.TaskID)
	testassert.False(t, err != nil || len(requests) != 1 || !strings.Contains(requests[0].Message, "collaborative update"), "requests: %+v %v", requests, err)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(forbidden))), "local board was used")
}

// A message to a live executor starts nothing, so a default launcher that takes the terminal does
// not refuse it with --json: the request is queued and the terminal is not called.
func TestRemoteResumeOfLiveAgentWithJSONIgnoresATerminalDefaultLauncher(t *testing.T) {
	skipOnWindows(t)
	session, task, _ := remoteGitFixture(t, "resume-live-json")
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)))
	before, _, _ := session.Credential(task.TaskID)
	facts, err := process.ObserveProcess(t.Context(), os.Getpid())
	testassert.NoErr(t, err)
	boot, err := process.BootIdentity()
	testassert.NoErr(t, err)
	before.AgentPID, before.AgentStart, before.BootID = facts.PID, facts.Start, boot
	testassert.NoErr(t, remote.WriteCredential(session.Home, before))
	// The default launcher of the configuration takes the terminal.
	t.Cleanup(withTerminalDefaultLauncher(t))
	effective, err := loadEffective()
	testassert.False(t, err != nil || effective.Launcher != "foreground", "the default launcher is %q (%v)", effective.Launcher, err)
	log := os.Getenv("KANBAN_TMUX_LOG")
	prior, _ := os.ReadFile(log)
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{"--json", task.TaskID, "--message", "Read this update with --json"})
	})
	testassert.False(t, code != 0 || stderr != "" || !strings.Contains(stdout, "request") && !strings.Contains(stdout, "status"), "resume: code=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	actual, _ := os.ReadFile(log)
	testassert.True(t, bytes.Equal(prior, actual), "requesting client invoked the terminal")
	requests, err := session.Project.Requests(t.Context(), task.TaskID)
	testassert.False(t, err != nil || len(requests) != 1 || !strings.Contains(requests[0].Message, "with --json"), "requests: %+v %v", requests, err)
}

// withTerminalDefaultLauncher makes the default launcher of the configuration one that takes the
// terminal, and returns the function that restores it.
func withTerminalDefaultLauncher(t *testing.T) (restore func()) {
	t.Helper()
	loaded := loadEffective
	loadEffective = func() (*config.Config, error) {
		cfg, err := loaded()
		if err != nil {
			return nil, err
		}
		terminal := *cfg
		terminal.Launcher = "foreground"
		return &terminal, nil
	}
	return func() { loadEffective = loaded }
}

// A stopped executor of this host is continued by an implicit resume. With --json and a default
// launcher that takes the terminal the command is refused before its receipt changes, so the
// same command without --json launches; and once it completed, repeating it with --json replays
// the receipt even after the continued executor stopped too, because a replay starts nothing.
func TestImplicitNativeResumeWithJSONRefusesBeforeTheReceiptAndReplaysCompletedOnes(t *testing.T) {
	skipOnWindows(t)
	session, task, _ := remoteGitFixture(t, "implicit-native-json")
	root, err := session.LocalDataRoot()
	testassert.NoErr(t, err)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)))
	markRemoteExecutorStopped(t, session, task.TaskID)
	args := []string{task.TaskID, "--message", "Continue after the stop"}
	log := os.Getenv("KANBAN_TMUX_LOG")
	prior, _ := os.ReadFile(log)
	receipts := func() []string {
		entries, _ := os.ReadDir(filepath.Join(root, "launch-actions"))
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		return names
	}
	receiptsBefore := receipts()

	restore := withTerminalDefaultLauncher(t)
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(append([]string{"--json"}, args...)) })
	restore()
	testassert.False(t, code != 2 || stdout != "" || !strings.Contains(stderr, "interactive_required"), "refusal: code=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	actual, _ := os.ReadFile(log)
	testassert.True(t, bytes.Equal(prior, actual), "the refused command invoked the terminal")
	after := receipts()
	testassert.True(t, slices.Equal(receiptsBefore, after), "the refusal wrote a receipt: before %v, after %v", receiptsBefore, after)
	// The refusal left no pending receipt: the same command without --json continues the executor,
	// in the worktree of the next generation.
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g2"))
	testassert.Eq(t, RunResumeRemote(args), 0, "retry without --json: exit")
	if actual, _ := os.ReadFile(log); bytes.Equal(prior, actual) {
		t.Fatal("the retry did not launch")
	}
	// The continued executor stops: repeating the command is a new intentional continuation, which
	// starts an agent, so --json refuses it before the receipt changes.
	markRemoteExecutorStopped(t, session, task.TaskID)

	restore = withTerminalDefaultLauncher(t)
	code, stdout, stderr = commandtest.Capture(func() int { return RunResumeRemote(append([]string{"--json"}, args...)) })
	restore()
	testassert.False(t, code != 2 || !strings.Contains(stderr, "interactive_required"), "new continuation: code=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	// Another command takes the card over. When that executor has stopped too, the completed receipt
	// of the implicit command belongs to an older execution, so repeating it is a replay that starts
	// nothing, and --json must not refuse it for the launcher.
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g3"))
	testassert.Eq(t, RunResumeRemote([]string{task.TaskID, "--agent", "claude", "--decision", "test-takeover", "--message", "Take over"}), 0, "takeover: exit")
	markRemoteExecutorStopped(t, session, task.TaskID)
	afterTakeover, _ := os.ReadFile(log)
	restore = withTerminalDefaultLauncher(t)
	defer restore()
	code, stdout, stderr = commandtest.Capture(func() int { return RunResumeRemote(append([]string{"--json"}, args...)) })
	testassert.False(t, code != 0 || strings.Contains(stderr, "interactive_required") || !strings.Contains(stdout, `"replayed":true`) || !strings.Contains(stdout, `"size":"small"`) || !strings.Contains(stdout, `"tier":"standard"`), "replay: code=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	if actual, _ := os.ReadFile(log); !bytes.Equal(afterTakeover, actual) {
		t.Fatal("the replay invoked the terminal")
	}
	code, stdout, stderr = commandtest.Capture(func() int { return RunResumeRemote(args) })
	testassert.False(t, code != 0 || !strings.Contains(stdout, "tier=standard"), "text replay: code=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	if actual, _ := os.ReadFile(log); !bytes.Equal(afterTakeover, actual) {
		t.Fatal("the text replay invoked the terminal")
	}
}

// pendingImplicitResume runs an implicit resume to completion and then reopens its command
// receipt, as an interruption after the launch leaves it: the command receipt is pending and the
// launch receipt it wraps is complete. It returns the task and the arguments of the command.
func pendingImplicitResume(t *testing.T, slug string) (api.Task, []string) {
	t.Helper()
	skipOnWindows(t)
	session, task, _ := remoteGitFixture(t, slug)
	root, err := session.LocalDataRoot()
	testassert.NoErr(t, err)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)))
	markRemoteExecutorStopped(t, session, task.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g2"))
	args := []string{task.TaskID, "--message", "Continue after the stop"}
	testassert.Eq(t, RunResumeRemote(args), 0, "resume: exit")
	dir := filepath.Join(root, "launch-actions")
	entries, err := os.ReadDir(dir)
	testassert.NoErr(t, err)
	reopened := 0
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		data := []byte(testkit.ReadFile(t, path))
		receipt := testkit.UnmarshalJSON[map[string]any](t, data)
		if receipt["kind"] == "native-resume-command" {
			receipt["phase"] = "pending"
			data, _ = json.Marshal(receipt)
			testassert.NoErr(t, os.WriteFile(path, data, 0o600))
			reopened++
		}
	}
	testassert.Eq(t, reopened, 1, "found")
	return task, args
}

// An implicit resume that was interrupted after its launch completed leaves the command receipt
// pending and the launch receipt complete. Repeating it with --json under a terminal default
// launcher replays the completed launch: it starts nothing, so the launcher does not matter.
func TestImplicitNativeResumeWithJSONReplaysACompletedLaunchOfAPendingCommand(t *testing.T) {
	_, args := pendingImplicitResume(t, "implicit-native-pending")
	log := os.Getenv("KANBAN_TMUX_LOG")
	before, _ := os.ReadFile(log)
	restore := withTerminalDefaultLauncher(t)
	defer restore()
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(append([]string{"--json"}, args...)) })
	testassert.False(t, code != 0 || strings.Contains(stderr, "interactive_required") || !strings.Contains(stdout, "replayed"), "replay: code=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	after, _ := os.ReadFile(log)
	testassert.True(t, bytes.Equal(before, after), "the replay invoked the terminal")
}

// The session of an implicit resume is open when its launch runs, so the check that precedes the
// session (and reads the project through the service) does not run for it. A service that fails
// that read therefore changes nothing: the replay of the completed launch still succeeds.
func TestImplicitNativeResumeWithJSONDoesNotLookTheProjectUpAgain(t *testing.T) {
	_, args := pendingImplicitResume(t, "implicit-native-lookup")
	lookups := 0
	failing := errors.New("lookup failed: the service is restarting")
	lookup := lookupHost
	t.Cleanup(func() { lookupHost = lookup })
	lookupHost = func(context.Context, *config.Config) (receiptReader, bool, error) {
		lookups++
		return nil, false, failing
	}
	restore := withTerminalDefaultLauncher(t)
	defer restore()
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(append([]string{"--json"}, args...)) })
	testassert.False(t, code != 0 || strings.Contains(stderr, "interactive_required") || strings.Contains(stderr, failing.Error()) || !strings.Contains(stdout, "replayed"), "replay: code=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	testassert.Eq(t, lookups, 0, "the launch of an open session looked the project up")
}

func TestRemoteReleaseAndFreshTakeoverAcrossIndependentClones(t *testing.T) {
	skipOnWindows(t)
	session, task, forbidden := remoteGitFixture(t, "cross-clone-takeover")
	first := taskWorktreePath(t, task.TaskID, "g1")
	t.Setenv("KANBAN_LAUNCH_CWD", first)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)))
	testassert.NoErr(t, os.WriteFile(filepath.Join(first, "delivered.txt"), []byte("shared takeover source\n"), 0o600))
	lifecycleGit(t, first, "add", "delivered.txt")
	lifecycleGit(t, first, "commit", "-m", "Publish takeover source")
	commit := lifecycleGit(t, first, "rev-parse", "HEAD")
	old, _, _ := session.Credential(task.TaskID)
	testassert.NoErr(t, testassert.ErrOf(session.PublishCommit(t.Context(), first, task.TaskID, commit, old)))
	testassert.NoErr(t, os.WriteFile(filepath.Join(first, "private-dirty.txt"), []byte("preserve predecessor scene"), 0o600))
	old = markRemoteExecutorStopped(t, session, task.TaskID)
	// With --json the release is one object and nothing on stderr.
	code, released, diagnostics := commandtest.Capture(func() int {
		return RunResumeRemote([]string{task.TaskID, "--release", "--json", "--decision", "Release stopped executor for another host"})
	})
	var releaseResult struct {
		Action string `json:"action"`
		TaskID string `json:"task_id"`
	}
	if err := json.Unmarshal([]byte(released), &releaseResult); code != 0 || diagnostics != "" || err != nil || releaseResult.Action != "release" || releaseResult.TaskID != task.TaskID {
		t.Fatalf("release exit %d stdout=%q stderr=%q %v", code, released, diagnostics, err)
	}
	lost, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || lost.Claim.Status != api.ClaimLost, "release: %+v %v", lost, err)
	second := t.TempDir()
	lifecycleGit(t, second, "clone", "--no-local", "--single-branch", "--branch", "v2", session.Info.Remote, second)
	testassert.NotEq(t, lifecycleGit(t, second, "rev-parse", "--path-format=absolute", "--git-common-dir"), lifecycleGit(t, first, "rev-parse", "--path-format=absolute", "--git-common-dir"), "clones share object storage")
	testassert.Err(t, exec.CommandContext(t.Context(), "git", "-C", second, "cat-file", "-e", commit+"^{commit}").Run(), "fresh clone already had delivery object")
	t.Chdir(second)
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "second-client"))
	cfg, err := loadEffective()
	testassert.NoErr(t, err)
	successor, err := remote.Open(t.Context(), cfg, second)
	testassert.NoErr(t, err)
	nextWorktree := taskWorktreePath(t, task.TaskID, "g2")
	t.Setenv("KANBAN_LAUNCH_CWD", nextWorktree)
	testassert.Eq(t, RunResumeRemote([]string{task.TaskID, "--agent", "claude", "--decision", "Explicit cross-host handoff", "--message", "Continue from the published source"}), 0, "takeover exit")
	next, found, err := successor.Credential(task.TaskID)
	testassert.False(t, err != nil || !found || next.Generation != 2 || next.ClientID == old.ClientID || next.BaseCommit != commit, "new holder: %+v %v", next, err)
	if actual, err := os.ReadFile(filepath.Join(nextWorktree, "delivered.txt")); err != nil || string(actual) != "shared takeover source\n" {
		t.Fatalf("shared delivery: %q %v", actual, err)
	}
	if actual, err := os.ReadFile(filepath.Join(first, "private-dirty.txt")); err != nil || string(actual) != "preserve predecessor scene" {
		t.Fatalf("predecessor scene: %q %v", actual, err)
	}
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(forbidden))), "local board was used")
}

// receiptFiles returns the contents of every receipt below root, by file name.
func receiptFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	dir := filepath.Join(root, "launch-actions")
	entries, _ := os.ReadDir(dir)
	files := map[string]string{}
	for _, entry := range entries {
		data := []byte(testkit.ReadFile(t, filepath.Join(dir, entry.Name())))
		files[entry.Name()] = string(data)
	}
	return files
}

// setReceiptPhase rewrites the phase of every receipt of the kind and returns the names changed.
func setReceiptPhase(t *testing.T, root, kind, phase string) []string {
	t.Helper()
	dir := filepath.Join(root, "launch-actions")
	entries, _ := os.ReadDir(dir)
	var changed []string
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		data := []byte(testkit.ReadFile(t, path))
		receipt := testkit.UnmarshalJSON[map[string]any](t, data)
		if receipt["kind"] != kind {
			continue
		}
		receipt["phase"] = phase
		data, _ = json.Marshal(receipt)
		testassert.NoErr(t, os.WriteFile(path, data, 0o600))
		changed = append(changed, entry.Name())
	}
	return changed
}

// A failed launch receipt is not overwritten by a --json retry that the launcher gate refuses:
// BeginAction would start a new attempt over it, so the retry is refused first, with the receipt
// as it was.
func TestFailedLaunchReceiptSurvivesARefusedJSONRetry(t *testing.T) {
	skipOnWindows(t)
	session, task, _ := remoteGitFixture(t, "failed-receipt-json")
	root, err := session.LocalDataRoot()
	testassert.NoErr(t, err)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "", task.TaskID)))
	changed := setReceiptPhase(t, root, "task-launch", "failed")
	testassert.False(t, len(changed) != 1, "changed %v", changed)
	before := receiptFiles(t, root)
	log := os.Getenv("KANBAN_TMUX_LOG")
	prior, _ := os.ReadFile(log)
	restore := withTerminalDefaultLauncher(t)
	defer restore()
	code, stdout, stderr := commandtest.Capture(func() int { return RunStartRemote([]string{"--json", "--agent", "claude", task.TaskID}) })
	testassert.False(t, code != 2 || stdout != "" || !strings.Contains(stderr, "interactive_required"), "code=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	after := receiptFiles(t, root)
	testassert.True(t, maps.Equal(before, after), "the refused retry changed the receipts:\nbefore %v\nafter  %v", before, after)
	actual, _ := os.ReadFile(log)
	testassert.True(t, bytes.Equal(prior, actual), "the refused retry invoked the terminal")
}

// Two overlapping retries of an implicit resume whose launch completed but whose command receipt
// is still pending: the first one completes the command receipt between the read-only decision
// of the second (a replay) and its lock. Under the lock the second one sees a completed command
// and a stopped executor, which is a new continuation, and is refused with the receipt untouched.
func TestOverlappingImplicitResumeRetriesRefuseUnderTheLockWithoutRewriting(t *testing.T) {
	skipOnWindows(t)
	session, task, _ := remoteGitFixture(t, "implicit-native-overlap")
	root, err := session.LocalDataRoot()
	testassert.NoErr(t, err)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)))
	markRemoteExecutorStopped(t, session, task.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g2"))
	args := []string{task.TaskID, "--message", "Continue after the stop"}
	testassert.Eq(t, RunResumeRemote(args), 0, "resume: exit")
	complete := receiptFiles(t, root)
	changed := setReceiptPhase(t, root, "native-resume-command", "pending")
	testassert.False(t, len(changed) != 1, "changed %v", changed)
	pending := receiptFiles(t, root)
	markRemoteExecutorStopped(t, session, task.TaskID)
	// The other retry completes the command receipt after this one decided.
	old := afterEarlyNativeGate
	t.Cleanup(func() { afterEarlyNativeGate = old })
	afterEarlyNativeGate = func() {
		for name, text := range complete {
			if text != pending[name] {
				testassert.CheckNoErr(t, os.WriteFile(filepath.Join(root, "launch-actions", name), []byte(text), 0o600))
			}
		}
	}
	log := os.Getenv("KANBAN_TMUX_LOG")
	prior, _ := os.ReadFile(log)
	restore := withTerminalDefaultLauncher(t)
	defer restore()
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(append([]string{"--json"}, args...)) })
	testassert.False(t, code != 2 || stdout != "" || !strings.Contains(stderr, "interactive_required"), "code=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	after := receiptFiles(t, root)
	testassert.True(t, maps.EqualFunc(after, complete, func(a, b string) bool { return a == b || strings.TrimSpace(a) == strings.TrimSpace(b) }), "the refusal rewrote a receipt:\nwant %v\ngot  %v", complete, after)
	actual, _ := os.ReadFile(log)
	testassert.True(t, bytes.Equal(prior, actual), "the refused retry invoked the terminal")
}
