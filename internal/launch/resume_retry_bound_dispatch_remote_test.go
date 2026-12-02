package launch

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

const (
	retryDispatchID = "retry-sync-1"
	retryMessage    = "Take over and sync"
)

// prepareAsHolder prepares the dispatch through the controlled producer as the execution whose
// credential this client holds, and checks that the card binds it.
func prepareAsHolder(t *testing.T, session *remote.Session, task, id, base string) {
	t.Helper()
	// A queued proposal is prepared with the material it froze; without one the holder prepares
	// its own intent.
	var intent any = board.DispatchInput{ID: id, TaskID: task, Kind: "sync", Base: base, Message: retryMessage}
	if proposals := requestsWithDispatch(t, session, task, id); len(proposals) == 1 {
		intent = proposals[0].Dispatch
	}
	data, err := json.Marshal(intent)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "intent.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := captureStdout(t, func() int { return RunDispatchRemote([]string{"prepare", path}) }); code != 0 {
		t.Fatalf("holder prepare: exit %d %s", code, out)
	}
	card, err := session.Project.Show(t.Context(), task)
	if err != nil {
		t.Fatal(err)
	}
	if bound := board.MetadataFrom(card.Text, "DISPATCH_ID"); bound != id {
		t.Fatalf("DISPATCH_ID %q, want %q", bound, id)
	}
}

func claimOf(t *testing.T, session *remote.Session, task string) api.ClaimView {
	t.Helper()
	card, err := session.Project.Show(t.Context(), task)
	if err != nil {
		t.Fatal(err)
	}
	if card.Claim == nil {
		t.Fatal("the card has no claim")
	}
	return *card.Claim
}

// markRemoteExecutorAlive points the local credential of the task's executor at a process that
// keeps running until the test ends, so the client observes the executor as alive.
func markRemoteExecutorAlive(t *testing.T, session *remote.Session, task string) {
	t.Helper()
	credential, found, err := session.Credential(task)
	if err != nil || !found {
		t.Fatalf("credential: %v", err)
	}
	child := exec.CommandContext(t.Context(), "sleep", "600")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	facts, err := process.ObserveProcess(t.Context(), child.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	boot, err := process.BootIdentity()
	if err != nil {
		t.Fatal(err)
	}
	credential.AgentPID, credential.AgentStart, credential.BootID = facts.PID, facts.Start, boot
	if err := remote.WriteCredential(session.Home, credential); err != nil {
		t.Fatal(err)
	}
	if got := observeLocalExecution(t.Context(), session, credential); got.Status != "alive" {
		t.Fatalf("presence: %+v", got)
	}
}

// takeoverArgs is the explicit handoff of the tests: a takeover with --agent, or a native
// continuation with only --decision.
func takeoverArgs(task, head, decision string, withAgent bool) []string {
	args := []string{task}
	if withAgent {
		args = append(args, "--agent", "claude")
	}
	return append(args, "--decision", decision, "--kind", "sync", "--base", head, "--dispatch-id", retryDispatchID, "--message", retryMessage)
}

// handedOverAndPrepared runs the handoff from a stopped first generation and lets the successor
// prepare the dispatch the handoff queued. It returns the session, the task, and the handoff's
// arguments.
func handedOverAndPrepared(t *testing.T, slug string, withAgent bool) (*remote.Session, string, []string) {
	t.Helper()
	session, task, old, head := stoppedFirstGeneration(t, slug)
	args := takeoverArgs(task.TaskID, head, "test-takeover", withAgent)
	if code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(append([]string{"--json"}, args...)) }); code != 0 {
		t.Fatalf("handoff exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if claim := claimOf(t, session, task.TaskID); claim.Generation != old.Generation+1 {
		t.Fatalf("successor claim: %+v", claim)
	}
	prepareAsHolder(t, session, task.TaskID, retryDispatchID, head)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g3"))
	return session, task.TaskID, args
}

// T1: a takeover with dispatch ID X succeeded and its stopped successor prepared X. The same
// command again replays the first launch and the one request instead of handing over again.
func TestTakeoverRetryAfterBoundDispatchReplaysForStoppedSuccessor(t *testing.T) {
	skipOnWindows(t)
	session, task, args := handedOverAndPrepared(t, "retry-bound-stopped", true)
	markRemoteExecutorStopped(t, session, task)
	before := claimOf(t, session, task)
	logBefore := tmuxLog(t)
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(append([]string{"--json"}, args...)) })
	if code != 0 {
		t.Fatalf("retry exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if !bytes.Equal(logBefore, tmuxLog(t)) {
		t.Fatal("the retry launched an agent")
	}
	if after := claimOf(t, session, task); after.Generation != 2 || after.ExecutionID != before.ExecutionID {
		t.Fatalf("claim before %+v, after %+v", before, after)
	}
	if _, err := os.Stat(taskWorktreePath(t, task, "g3")); !os.IsNotExist(err) {
		t.Fatalf("g3 worktree: %v", err)
	}
	var result launchResult
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("stdout %q: %v", stdout, err)
	}
	if !result.Replayed || result.Request == nil || result.Request.Dispatch == nil || result.Request.Dispatch.ID != retryDispatchID || result.Request.TargetGeneration != 2 {
		t.Fatalf("result: %s", stdout)
	}
	t.Logf("request.status of the replay: %s", result.Request.Status)
	if requests := requestsWithDispatch(t, session, task, retryDispatchID); len(requests) != 1 {
		t.Fatalf("requests of %s: %+v", retryDispatchID, requests)
	}
}

// T2: the same retry while the successor still runs replays as well; it does not ask for the
// successor to stop.
func TestTakeoverRetryAfterBoundDispatchReplaysForRunningSuccessor(t *testing.T) {
	skipOnWindows(t)
	session, task, args := handedOverAndPrepared(t, "retry-bound-running", true)
	markRemoteExecutorAlive(t, session, task)
	logBefore := tmuxLog(t)
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
	if code != 0 {
		t.Fatalf("retry exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if strings.Contains(stderr, config.Text("remote.restart_needs_stopped")) {
		t.Fatalf("stderr: %s", stderr)
	}
	if !bytes.Equal(logBefore, tmuxLog(t)) {
		t.Fatal("the retry launched an agent")
	}
	if claim := claimOf(t, session, task); claim.Generation != 2 {
		t.Fatalf("claim: %+v", claim)
	}
}

// T3: an explicit native continuation (--decision without --agent) replays the same way.
func TestNativeContinuationRetryAfterBoundDispatchReplays(t *testing.T) {
	skipOnWindows(t)
	session, task, args := handedOverAndPrepared(t, "retry-bound-native", false)
	markRemoteExecutorStopped(t, session, task)
	logBefore := tmuxLog(t)
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
	if code != 0 {
		t.Fatalf("retry exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if !bytes.Equal(logBefore, tmuxLog(t)) {
		t.Fatal("the retry launched an agent")
	}
	if claim := claimOf(t, session, task); claim.Generation != 2 {
		t.Fatalf("claim: %+v", claim)
	}
	if _, err := os.Stat(taskWorktreePath(t, task, "g3")); !os.IsNotExist(err) {
		t.Fatalf("g3 worktree: %v", err)
	}
}

// moveClaimAway hands the stopped successor over to a third generation with another decision and
// stops that one too.
func moveClaimAway(t *testing.T, session *remote.Session, task string) {
	t.Helper()
	markRemoteExecutorStopped(t, session, task)
	if code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{task, "--agent", "claude", "--decision", "test-takeover-2", "--message", "Take over again"})
	}); code != 0 {
		t.Fatalf("second takeover exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if third := markRemoteExecutorStopped(t, session, task); third.Generation != 3 {
		t.Fatalf("third generation: %+v", third)
	}
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task, "g4"))
}

// assertClaimMovedRefusal runs the first handoff again after the claim moved to generation 3 and
// checks the refusal before any handoff.
func assertClaimMovedRefusal(t *testing.T, session *remote.Session, task string, args []string) {
	t.Helper()
	logBefore := tmuxLog(t)
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
	if code == 0 {
		t.Fatalf("retry exit 0\nstdout=%s\nstderr=%s", stdout, stderr)
	}
	if want := config.Text("remote.takeover_retry_claim_moved", retryDispatchID, 2, 3); !strings.Contains(stderr, want) {
		t.Fatalf("stderr %q does not contain %q", stderr, want)
	}
	if claim := claimOf(t, session, task); claim.Generation != 3 {
		t.Fatalf("claim: %+v", claim)
	}
	if !bytes.Equal(logBefore, tmuxLog(t)) {
		t.Fatal("the refused retry launched an agent")
	}
}

// T4: the dispatch is bound but the claim moved on to another execution: the retry is refused.
func TestTakeoverRetryAfterBoundDispatchRefusedWhenClaimMoved(t *testing.T) {
	skipOnWindows(t)
	session, task, args := handedOverAndPrepared(t, "retry-bound-moved", true)
	moveClaimAway(t, session, task)
	assertClaimMovedRefusal(t, session, task, args)
}

// T5: a dispatch bound before any resume is kept by the first takeover that names it, which hands
// over once; the same takeover again replays.
func TestTakeoverNamingDispatchBoundBeforeResumeHandsOverOnce(t *testing.T) {
	skipOnWindows(t)
	session, task, _ := remoteGitFixture(t, "retry-prebound")
	first := taskWorktreePath(t, task.TaskID, "g1")
	t.Setenv("KANBAN_LAUNCH_CWD", first)
	if _, err := StartRemote("claude", "tmux", task.TaskID); err != nil {
		t.Fatal(err)
	}
	head := lifecycleGit(t, first, "rev-parse", "HEAD")
	prepareAsHolder(t, session, task.TaskID, retryDispatchID, head)
	old := markRemoteExecutorStopped(t, session, task.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g2"))
	args := takeoverArgs(task.TaskID, head, "test-takeover", true)
	logBefore := tmuxLog(t)
	if code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) }); code != 0 {
		t.Fatalf("takeover exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	logAfter := tmuxLog(t)
	// The fake tmux records only its last call, which names the new generation's worktree.
	if bytes.Equal(logAfter, logBefore) {
		t.Fatalf("the takeover did not launch an agent\nbefore=%s\nafter=%s", logBefore, logAfter)
	}
	card, err := session.Project.Show(t.Context(), task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if card.Claim == nil || card.Claim.Generation != old.Generation+1 {
		t.Fatalf("claim: %+v", card.Claim)
	}
	if bound := board.MetadataFrom(card.Text, "DISPATCH_ID"); bound != retryDispatchID {
		t.Fatalf("DISPATCH_ID %q", bound)
	}
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g3"))
	if code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) }); code != 0 {
		t.Fatalf("retry exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if !bytes.Equal(logAfter, tmuxLog(t)) {
		t.Fatal("the retry launched an agent")
	}
	if claim := claimOf(t, session, task.TaskID); claim.Generation != old.Generation+1 {
		t.Fatalf("claim after retry: %+v", claim)
	}
}

// T6: the successor never prepared the dispatch, and the claim moved on to another execution:
// the retry names the moved claim instead of the superseded proposal, also once the later
// generation binds an unfinished dispatch of its own.
func TestTakeoverRetryUnboundRefusedWhenClaimMoved(t *testing.T) {
	skipOnWindows(t)
	session, task, old, head := stoppedFirstGeneration(t, "retry-unbound-moved")
	args := takeoverArgs(task.TaskID, head, "test-takeover", true)
	if code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) }); code != 0 {
		t.Fatalf("handoff exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if claim := claimOf(t, session, task.TaskID); claim.Generation != old.Generation+1 {
		t.Fatalf("successor claim: %+v", claim)
	}
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g3"))
	moveClaimAway(t, session, task.TaskID)
	assertClaimMovedRefusal(t, session, task.TaskID, args)
	// The third generation binds a dispatch of its own that is not finished: the retry still
	// names the moved claim, not the dispatch of the later generation.
	prepareAsHolder(t, session, task.TaskID, "third-generation-sync", head)
	assertClaimMovedRefusal(t, session, task.TaskID, args)
}
