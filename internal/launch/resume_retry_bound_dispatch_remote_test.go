package launch

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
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
	data := testkit.MarshalJSON(t, intent)
	path := filepath.Join(t.TempDir(), "intent.json")
	testassert.NoErr(t, os.WriteFile(path, data, 0o600))
	code, out := captureStdout(t, func() int { return RunDispatchRemote([]string{"prepare", path}) })
	testassert.False(t, code != 0, "holder prepare: exit %d %s", code, out)
	card, err := session.Project.Show(t.Context(), task)
	testassert.NoErr(t, err)
	testassert.Eq(t, board.MetadataFrom(card.Text, "DISPATCH_ID"), id, "DISPATCH_ID")
}

func claimOf(t *testing.T, session *remote.Session, task string) api.ClaimView {
	t.Helper()
	card, err := session.Project.Show(t.Context(), task)
	testassert.NoErr(t, err)
	testassert.NotNil(t, card.Claim, "the card has no claim")
	return *card.Claim
}

// markRemoteExecutorAlive points the local credential of the task's executor at a process that
// keeps running until the test ends, so the client observes the executor as alive.
func markRemoteExecutorAlive(t *testing.T, session *remote.Session, task string) {
	t.Helper()
	credential, found, err := session.Credential(task)
	testassert.False(t, err != nil || !found, "credential: %v", err)
	child := exec.CommandContext(t.Context(), "sleep", "600")
	testassert.NoErr(t, child.Start())
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	facts, err := process.ObserveProcess(t.Context(), child.Process.Pid)
	testassert.NoErr(t, err)
	boot, err := process.BootIdentity()
	testassert.NoErr(t, err)
	credential.AgentPID, credential.AgentStart, credential.BootID = facts.PID, facts.Start, boot
	testassert.NoErr(t, remote.WriteCredential(session.Home, credential))
	got := observeLocalExecution(t.Context(), session, credential)
	testassert.False(t, got.Status != "alive", "presence: %+v", got)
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
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(append([]string{"--json"}, args...)) })
	testassert.False(t, code != 0, "handoff exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	claim := claimOf(t, session, task.TaskID)
	testassert.False(t, claim.Generation != old.Generation+1, "successor claim: %+v", claim)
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
	testassert.Eq(t, code, 0, "retry exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	testassert.True(t, bytes.Equal(logBefore, tmuxLog(t)), "the retry launched an agent")
	after := claimOf(t, session, task)
	testassert.False(t, after.Generation != 2 || after.ExecutionID != before.ExecutionID, "claim before %+v, after %+v", before, after)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(taskWorktreePath(t, task, "g3")))), "g3 worktree")
	result := testkit.UnmarshalJSON[launchResult](t, []byte(stdout))
	testassert.False(t, !result.Replayed || result.Request == nil || result.Request.Dispatch == nil || result.Request.Dispatch.ID != retryDispatchID || result.Request.TargetGeneration != 2, "result: %s", stdout)
	t.Logf("request.status of the replay: %s", result.Request.Status)
	requests := requestsWithDispatch(t, session, task, retryDispatchID)
	testassert.False(t, len(requests) != 1, "requests of %s: %+v", retryDispatchID, requests)
}

// T2: the same retry while the successor still runs replays as well; it does not ask for the
// successor to stop.
func TestTakeoverRetryAfterBoundDispatchReplaysForRunningSuccessor(t *testing.T) {
	skipOnWindows(t)
	session, task, args := handedOverAndPrepared(t, "retry-bound-running", true)
	markRemoteExecutorAlive(t, session, task)
	logBefore := tmuxLog(t)
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
	testassert.Eq(t, code, 0, "retry exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	testassert.NotContains(t, stderr, config.Text("remote.restart_needs_stopped"), "stderr")
	testassert.True(t, bytes.Equal(logBefore, tmuxLog(t)), "the retry launched an agent")
	claim := claimOf(t, session, task)
	testassert.False(t, claim.Generation != 2, "claim: %+v", claim)
}

// T3: an explicit native continuation (--decision without --agent) replays the same way.
func TestNativeContinuationRetryAfterBoundDispatchReplays(t *testing.T) {
	skipOnWindows(t)
	session, task, args := handedOverAndPrepared(t, "retry-bound-native", false)
	markRemoteExecutorStopped(t, session, task)
	logBefore := tmuxLog(t)
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
	testassert.Eq(t, code, 0, "retry exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	testassert.True(t, bytes.Equal(logBefore, tmuxLog(t)), "the retry launched an agent")
	claim := claimOf(t, session, task)
	testassert.False(t, claim.Generation != 2, "claim: %+v", claim)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(taskWorktreePath(t, task, "g3")))), "g3 worktree")
}

// moveClaimAway hands the stopped successor over to a third generation with another decision and
// stops that one too.
func moveClaimAway(t *testing.T, session *remote.Session, task string) {
	t.Helper()
	markRemoteExecutorStopped(t, session, task)
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{task, "--agent", "claude", "--decision", "test-takeover-2", "--message", "Take over again"})
	})
	testassert.False(t, code != 0, "second takeover exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	third := markRemoteExecutorStopped(t, session, task)
	testassert.False(t, third.Generation != 3, "third generation: %+v", third)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task, "g4"))
}

// assertClaimMovedRefusal runs the first handoff again after the claim moved to generation 3 and
// checks the refusal before any handoff.
func assertClaimMovedRefusal(t *testing.T, session *remote.Session, task string, args []string) {
	t.Helper()
	logBefore := tmuxLog(t)
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
	testassert.NotEq(t, code, 0, "retry exit 0\nstdout=%s\nstderr=%s", stdout, stderr)
	want := config.Text("remote.takeover_retry_claim_moved", retryDispatchID, 2, 3)
	testassert.True(t, strings.Contains(stderr, want), "stderr %q does not contain %q", stderr, want)
	claim := claimOf(t, session, task)
	testassert.False(t, claim.Generation != 3, "claim: %+v", claim)
	testassert.True(t, bytes.Equal(logBefore, tmuxLog(t)), "the refused retry launched an agent")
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
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)))
	head := lifecycleGit(t, first, "rev-parse", "HEAD")
	prepareAsHolder(t, session, task.TaskID, retryDispatchID, head)
	old := markRemoteExecutorStopped(t, session, task.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g2"))
	args := takeoverArgs(task.TaskID, head, "test-takeover", true)
	logBefore := tmuxLog(t)
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
	testassert.False(t, code != 0, "takeover exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	logAfter := tmuxLog(t)
	testassert.
		// The fake tmux records only its last call, which names the new generation's worktree.
		False(t, bytes.Equal(logAfter, logBefore), "the takeover did not launch an agent\nbefore=%s\nafter=%s", logBefore, logAfter)
	card, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	testassert.False(t, card.Claim == nil || card.Claim.Generation != old.Generation+1, "claim: %+v", card.Claim)
	testassert.Eq(t, board.MetadataFrom(card.Text, "DISPATCH_ID"), retryDispatchID, "DISPATCH_ID")
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g3"))
	if code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) }); code != 0 {
		t.Fatalf("retry exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	testassert.True(t, bytes.Equal(logAfter, tmuxLog(t)), "the retry launched an agent")
	claim := claimOf(t, session, task.TaskID)
	testassert.False(t, claim.Generation != old.Generation+1, "claim after retry: %+v", claim)
}

// T6: the successor never prepared the dispatch, and the claim moved on to another execution:
// the retry names the moved claim instead of the superseded proposal, also once the later
// generation binds an unfinished dispatch of its own.
func TestTakeoverRetryUnboundRefusedWhenClaimMoved(t *testing.T) {
	skipOnWindows(t)
	session, task, old, head := stoppedFirstGeneration(t, "retry-unbound-moved")
	args := takeoverArgs(task.TaskID, head, "test-takeover", true)
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
	testassert.False(t, code != 0, "handoff exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	claim := claimOf(t, session, task.TaskID)
	testassert.False(t, claim.Generation != old.Generation+1, "successor claim: %+v", claim)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g3"))
	moveClaimAway(t, session, task.TaskID)
	assertClaimMovedRefusal(t, session, task.TaskID, args)
	// The third generation binds a dispatch of its own that is not finished: the retry still
	// names the moved claim, not the dispatch of the later generation.
	prepareAsHolder(t, session, task.TaskID, "third-generation-sync", head)
	assertClaimMovedRefusal(t, session, task.TaskID, args)
}

func boundRoundStart(t *testing.T, slug string) (deadStart, string) {
	t.Helper()
	skipOnWindows(t)
	isolateExecutionDirTest(t)
	source, head := integrationGit(t)
	lifecycleGit(t, source, "branch", "v2", head)
	bare := filepath.Join(t.TempDir(), "common.git")
	lifecycleGit(t, source, "clone", "--bare", source, bare)
	d := newDeadStart(t, slug, nil, bare)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, d.task, "g2"))
	return d, head
}

func roundFile(t *testing.T, name, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	testassert.NoErr(t, os.WriteFile(path, []byte(data), 0o600))
	return path
}

func takeoverRoundArgs(d deadStart, head string) []string {
	return []string{d.task, "--agent", "claude", "--decision", "resume round test", "--base", head}
}

func assertRoundRefused(t *testing.T, d deadStart, args []string, want string) {
	t.Helper()
	assertRoundRefusedWith(t, d, args, func(code int, stdout, stderr string) {
		testassert.False(t, code != 1 || !strings.Contains(stderr, want), "resume %q exit %d\nstdout=%s\nstderr=%s\nwant %q", args, code, stdout, stderr, want)
	})
}

// assertRoundShapeRefusedJSON checks that a --json resume refuses a shape mismatch with the
// code notify gives for the same input, and with the resume text of key.
func assertRoundShapeRefusedJSON(t *testing.T, d deadStart, args []string, key string) {
	t.Helper()
	assertRoundRefusedWith(t, d, args, func(code int, stdout, stderr string) {
		testassert.False(t, code != 1 || stdout != "", "resume %q exit %d\nstdout=%s\nstderr=%s", args, code, stdout, stderr)
		if got := jsonError(t, stderr); got.Code != "board.dispatch_evidence_invalid" || got.Message != config.Text(key) {
			t.Fatalf("resume %q JSON error %+v, want board.dispatch_evidence_invalid with %q", args, got, config.Text(key))
		}
	})
}

// assertRoundRefusedWith runs a refused resume, passes its result to check, and checks that
// the refusal changed no card, request, agent launch or worktree.
func assertRoundRefusedWith(t *testing.T, d deadStart, args []string, check func(code int, stdout, stderr string)) {
	t.Helper()
	before := d.state(t)
	requests, err := d.session.Project.Requests(t.Context(), d.task)
	testassert.NoErr(t, err)
	log := tmuxLog(t)
	check(commandtest.Capture(func() int { return RunResumeRemote(args) }))
	if after := d.state(t); !reflect.DeepEqual(before, after) {
		t.Fatalf("state changed: before %+v\nafter %+v", before, after)
	}
	after, err := d.session.Project.Requests(t.Context(), d.task)
	testassert.False(t, err != nil || len(after) != len(requests), "requests: %+v %v", after, err)
	testassert.True(t, bytes.Equal(log, tmuxLog(t)), "the refused resume launched an agent")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(taskWorktreePath(t, d.task, "g2")))), "g2 worktree")
}

func TestResumeRoundPrecheckDefaultFixBeforeHandoff(t *testing.T) {
	for _, entry := range []string{"takeover", "plain", "native", "dispatch-id"} {
		t.Run(entry, func(t *testing.T) {
			var d deadStart
			var head string
			if entry == "takeover" || entry == "dispatch-id" {
				d, head = boundRoundStart(t, "round-default-"+entry)
			} else {
				skipOnWindows(t)
				session, task, old, h := stoppedFirstGeneration(t, "round-default-"+entry)
				d, head = deadStart{session: session, task: task.TaskID, credential: old}, h
			}
			args := []string{d.task, "--base", head, "--message", "Continue this round"}
			if entry == "takeover" || entry == "dispatch-id" {
				args = append(args, "--agent", "claude", "--decision", "take over")
			} else if entry == "native" {
				args = append(args, "--decision", "continue natively")
			}
			if entry == "dispatch-id" {
				args = []string{d.task, "--dispatch-id", "round-new-id", "--agent", "claude", "--decision", "take over", "--message", "Continue this round"}
			}
			assertRoundRefused(t, d, args, config.Text("remote.resume_round_default_fix"))
			if entry == "plain" {
				assertRoundRefused(t, d, args, config.Text("remote.resume_round_default_fix"))
			}
			if entry == "plain" || entry == "native" {
				// With --json the launcher check runs first; a container launcher lets the
				// resume reach the round precheck.
				assertRoundShapeRefusedJSON(t, d, append(args, "--json"), "remote.resume_round_default_fix")
			}
		})
	}
}

func TestResumeRoundPrecheckInvalidInputsLeaveStateUnchanged(t *testing.T) {
	for _, tc := range []struct {
		name string
		args func(*testing.T) []string
		want string
	}{
		{"wrap-up", func(*testing.T) []string { return []string{"--kind", "wrap-up"} }, "remote.resume_round_shape_wrap-up"},
		{"sync-fix", func(t *testing.T) []string {
			return []string{"--kind", "sync", "--evidence-file", roundFile(t, "fix.json", `{"fix":{"batch_id":"missing"}}`)}
		}, "remote.resume_round_shape_sync"},
		{"fix-wrap", func(t *testing.T) []string {
			return []string{"--kind", "fix", "--evidence-file", roundFile(t, "wrap.json", `{"wrap_up":{}}`)}
		}, "remote.resume_round_shape_fix"},
		{"missing-file", func(t *testing.T) []string {
			return []string{"--kind", "sync", "--evidence-file", filepath.Join(t.TempDir(), "missing.json")}
		}, ""},
		{"invalid-json", func(t *testing.T) []string {
			return []string{"--kind", "sync", "--evidence-file", roundFile(t, "invalid.json", "invalid JSON")}
		}, ""},
		{"timeout", func(*testing.T) []string { return []string{"--kind", "sync", "--timeout", "90000"} }, "remote.request_timeout_bound"},
		{"long-message", func(t *testing.T) []string {
			return []string{"--kind", "sync", "--message-file", roundFile(t, "long.txt", strings.Repeat("x", api.MaxRequestMessage+1))}
		}, "remote.request_message_too_long"},
		{"utf8", func(t *testing.T) []string {
			return []string{"--kind", "sync", "--message-file", roundFile(t, "invalid.txt", "\xff\xfe")}
		}, "board.task_document_is_not_valid_utf_8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, head := boundRoundStart(t, "round-input-"+tc.name)
			extra := tc.args(t)
			args := append(takeoverRoundArgs(d, head), extra...)
			messageFile := ""
			for i, arg := range extra {
				if arg == "--message-file" {
					messageFile = extra[i+1]
				}
			}
			if messageFile == "" {
				args = append(args, "--message", "Take over")
			}
			want := config.Text(tc.want)
			switch tc.name {
			case "missing-file", "invalid-json":
				_, err := readDispatchEvidence(extra[3])
				testassert.Err(t, err, "expected evidence error")
				want = err.Error()
			case "long-message":
				want = config.Text(tc.want, api.MaxRequestMessage>>10)
			case "utf8":
				want = config.Text(tc.want, messageFile)
			}
			assertRoundRefused(t, d, args, want)
		})
	}
}

func TestResumeRoundPrecheckShapeRefusalJSONCode(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra []string
		key   string
	}{
		{"wrap-up", []string{"--kind", "wrap-up"}, "remote.resume_round_shape_wrap-up"},
		{"default-fix", nil, "remote.resume_round_default_fix"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, head := boundRoundStart(t, "round-json-"+tc.name)
			args := append(takeoverRoundArgs(d, head), tc.extra...)
			args = append(args, "--json", "--message", "Take over")
			assertRoundShapeRefusedJSON(t, d, args, tc.key)
		})
	}
}

func TestResumeRoundReplayOmitsKindWithoutAnotherHandoff(t *testing.T) {
	d, head := boundRoundStart(t, "round-replay")
	const id = "round-replay-sync"
	args := append(takeoverRoundArgs(d, head), "--dispatch-id", id, "--message", "Continue sync")
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(append(args, "--kind", "sync")) })
	testassert.False(t, code != 0, "first exit %d\n%s\n%s", code, stdout, stderr)
	log := tmuxLog(t)
	if code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) }); code != 0 {
		t.Fatalf("replay exit %d\n%s\n%s", code, stdout, stderr)
	}
	testassert.True(t, bytes.Equal(log, tmuxLog(t)), "replay launched an agent")
	requests := requestsWithDispatch(t, d.session, d.task, id)
	testassert.False(t, claimOf(t, d.session, d.task).Generation != 2 || len(requests) != 1 || requests[0].Kind != api.RequestSync, "replay requests %+v", requests)
}

func TestResumeRoundLiveExecutorStillQueuesWithoutPrecheck(t *testing.T) {
	skipOnWindows(t)
	session, task, _ := remoteGitFixture(t, "round-live")
	first := taskWorktreePath(t, task.TaskID, "g1")
	t.Setenv("KANBAN_LAUNCH_CWD", first)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)))
	credential, _, _ := session.Credential(task.TaskID)
	facts, err := process.ObserveProcess(t.Context(), os.Getpid())
	testassert.NoErr(t, err)
	boot, err := process.BootIdentity()
	testassert.NoErr(t, err)
	credential.AgentPID, credential.AgentStart, credential.BootID = facts.PID, facts.Start, boot
	testassert.NoErr(t, remote.WriteCredential(session.Home, credential))
	head := lifecycleGit(t, first, "rev-parse", "HEAD")
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{task.TaskID, "--json", "--base", head, "--message", "Continue"})
	})
	testassert.False(t, code != 1 || !strings.Contains(stderr, `"code":"board.dispatch_evidence_invalid"`) || claimOf(t, session, task.TaskID).Generation != credential.Generation, "exit %d\n%s\n%s", code, stdout, stderr)
}

func TestResumeRoundUnqueuedRecoverySteps(t *testing.T) {
	for _, name := range []string{"semantic", "transport", "rejected", "lease", "json"} {
		t.Run(name, func(t *testing.T) {
			d, head := boundRoundStart(t, "round-unqueued-"+name)
			const id = "round-unqueued"
			args := append(takeoverRoundArgs(d, head), "--dispatch-id", id)
			messageFile := roundFile(t, "message with space.txt", "Continue this round")
			args = append(args, "--message-file", messageFile)
			var cause string
			semantic := name == "semantic" || name == "json"
			if semantic {
				args = append(args, "--kind", "fix", "--evidence-file", roundFile(t, "fix.json", `{"fix":{"batch_id":"missing-batch"}}`))
				cause = "board.dispatch_evidence_invalid"
			} else {
				args = append(args, "--kind", "sync")
				previous := queueResumeRequest
				t.Cleanup(func() { queueResumeRequest = previous })
				queueResumeRequest = func(task, message string, timeout float64, options DispatchOptions, execution string) (api.CollabRequest, uint64, error) {
					switch name {
					case "transport":
						return api.CollabRequest{}, 0, fmt.Errorf("queue transport failed")
					case "lease":
						return api.CollabRequest{}, 0, &api.Error{Code: api.CodeLeaseInvalid, Message: config.Text("remote.git_owner_changed")}
					default:
						return api.CollabRequest{ID: "rejected-request", TargetGeneration: 2, Status: api.RequestRejected}, 2, nil
					}
				}
				switch name {
				case "transport":
					args = append(args, "--timeout", "600")
					cause = "queue transport failed"
				case "lease":
					cause = config.Text("remote.git_owner_changed")
				case "rejected":
					cause = config.Text("remote.resume_request_not_current", "rejected-request", 2, api.RequestRejected, 2)
				}
			}
			if name == "json" {
				args = append(args, "--json")
			}
			code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
			if name == "json" {
				var result struct {
					Error struct{ Code, Message string }
				}
				err := json.Unmarshal([]byte(stderr), &result)
				testassert.False(t, err != nil || result.Error.Code != "launch_unresolved", "JSON error: %s (%v)", stderr, err)
				stdout = result.Error.Message
			}
			testassert.False(t, code != 3 || claimOf(t, d.session, d.task).Generation != 2 || !strings.Contains(stdout, cause), "exit %d\n%s\n%s", code, stdout, stderr)
			testassert.False(t, name != "json" && !strings.HasPrefix(stdout, "started-unresolved: "+d.task+" "), "first line: %s", stdout)
			_, steps, found := strings.Cut(stdout, config.Text("remote.resume_round_next_steps"))
			testassert.True(t, found, "next steps missing: %s", stdout)
			for _, absent := range []string{"--adopt", "--agent", "--dispatch-id"} {
				testassert.NotContains(t, steps, absent, "steps contain")
			}
			if name == "lease" {
				for _, present := range []string{"kander show " + d.task, "kander check " + d.task, config.Text("remote.resume_round_claim_moved")} {
					testassert.Contains(t, steps, present, "steps missing")
				}
				for _, absent := range []string{"kander notify", "kander request show", "持有卡片并等待请求"} {
					testassert.NotContains(t, steps, absent, "steps contain")
				}
				return
			}
			digest := sha256.Sum256([]byte(d.task + "\x00" + id))
			requestID := api.CollaborationRequestID("dispatch-proposal-" + hex.EncodeToString(digest[:]))
			kind := "sync"
			if semantic {
				kind = "fix"
			}
			for _, present := range []string{"kander request show " + d.task + " " + requestID, "kander notify " + d.task + " --kind " + kind, "--base " + head, "--message-file"} {
				testassert.Contains(t, steps, present, "steps missing")
			}
			testassert.False(t, name != "json" && !strings.Contains(steps, posixQuote(messageFile)), "message file missing: %s", steps)
			testassert.Eq(t, strings.Contains(steps, "--evidence-file"), semantic, "evidence option")
			testassert.Eq(t, strings.Contains(steps, "--timeout"), (name == "transport"), "timeout option")
			testassert.False(t, name == "transport" && !strings.Contains(steps, "--timeout 600"), "timeout value: %s", steps)
		})
	}
}

func TestWrapTolerantPattern(t *testing.T) {
	for _, tc := range []struct {
		name, literal, screen string
		want                  bool
	}{
		{"unwrapped", "Session renamed to: kb-a", "  ⎿  Session renamed to: kb-a", true},
		{"wrap-at-blank", "Session renamed to: kb-a", "⎿  Session renamed to:\n     kb-a", true},
		{"wrap-inside-word", "Session renamed to: kb-abcdef", "Session renamed to: kb-abc\n     def", true},
		{"trailing-blanks-and-indent", "Session renamed to: kb-abcdef", "Session renamed to: kb-abc   \r\n     def", true},
		{"wrap-without-indent", "/rename kb-a", "❯ /rename\nkb-a", true},
		{"boxed-dialog", "WARNING: Claude Code running in Bypass Permissions mode", "│ WARNING: Claude Code running in Bypass │\n│ Permissions mode                       │", true},
		{"boxed-dialog-inside-word", "Bypass Permissions", "│ Bypass Permi │\n│ ssions       │", true},
		{"blank-run-stays-one-break", "to: kb", "to:\n\n kb", false},
		{"other-text-between", "Session renamed to: kb-a", "Session renamed to: x kb-a", false},
		{"other-text-on-next-row", "Session renamed to: kb-abcdef", "Session renamed to: kb-abc\n  > def", false},
		{"two-breaks-between-characters", "kb-abcdef", "kb-abc\n\ndef", false},
		{"blank-required", "to: kb", "to:kb", false},
		{"quoted-metacharacters", "? for help", "  ? for\n  help", true},
		{"metacharacters-are-literal", "? for help", "x for help", false},
		{"unwrapped-ideographic-space", "準備完了　入力待ち", "状態 準備完了　入力待ち", true},
		{"ideographic-space-wraps", "準備完了　入力待ち", "準備完了\n入力待ち", true},
		{"unwrapped-blank-count-is-exact", "a  b", "x a b", false},
		{"unwrapped-single-blank-is-exact", "a b", "x a  b", false},
		{"unwrapped-blank-kind-is-exact", "a b", "x a\tb", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			re := regexp.MustCompile(wrapTolerantPattern(tc.literal))
			got := re.MatchString(tc.screen)
			testassert.False(t, got != tc.want, "match %q in %q = %t, want %t (pattern %s)", tc.literal, tc.screen, got, tc.want, re)
		})
	}
}

func TestCompileDeliveryMatchWraps(t *testing.T) {
	literal, err := compileDeliveryMatch("Trust this folder?")
	testassert.NoErr(t, err)
	testassert.False(t, !literal("  Trust this\n  folder? Codex can read") || literal("Trust this folder"), "a literal matcher must tolerate a soft wrap and stay literal")
	// A regex: matcher is applied as written: its author decides about line breaks.
	pattern, err := compileDeliveryMatch("regex:Trust this folder")
	testassert.NoErr(t, err)
	testassert.False(t, !pattern("Trust this folder") || pattern("Trust this\nfolder"), "a regex: matcher must keep its own semantics")
}

func TestScreenTextIgnoresWrapPosition(t *testing.T) {
	a := screenText("Session renamed to: kb-abc\n     def")
	b := screenText("Session renamed to:\n kb-abcdef")
	testassert.False(t, a != b || a != "Sessionrenamedto:kb-abcdef", "screenText = %q and %q", a, b)
}

// The screen of the first start of this fix's own card, on a herdr-core pane
// 54 columns wide with Claude Code v2.1.345: the echo wraps at the blank with
// no indent, the acknowledgement wraps inside the name with a five-column
// indent, and the composer border shows the session name.
const (
	narrowLabel   = "kb-Recognize wrapped screen text on narrow termina"
	narrowName    = "kb-Recognize-wrapped-screen-text-on-narrow-termina"
	narrowRename  = "/rename " + narrowName
	narrowBanner  = "           Claude Code v2.1.345\n ▐▛███▛█   Sonnet 5.5 with high effort\n\n"
	narrowEcho    = "❯ /rename\n" + narrowName + "\n"
	narrowClaude  = "  ⎿  Session renamed to: kb-Recognize-wrapped-screen-t\n     ext-on-narrow-termina\n"
	narrowCursor  = "  Renamed chat to kb-Recognize-wrapped-screen-text-on-\n  narrow-termina\n"
	narrowEmpty   = "─ " + narrowName + " ─\n❯ \n──────────────────────────────────────────────────────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)"
	narrowDraft   = "──────────────────────────────────────────────────────\n❯ /rename\n" + narrowName + "\n──────────────────────────────────────────────────────"
	narrowBefore  = narrowBanner + "\n" + narrowEmpty
	narrowPrompt  = "task instruction"
	narrowWarning = "╭────────────────────────────────────────╮\n│ WARNING: Claude Code running in Bypass │\n│ Permissions mode                       │\n╰────────────────────────────────────────╯"
)

type narrowLaunch struct {
	label    string
	agent    string
	mode     string
	terminal string
	screens  []string
}

type narrowResult struct {
	delivered []string
	warnings  []string
	err       error
	stopped   bool
}

// runNarrowLaunch starts an agent with its embedded definition on a fake
// terminal that shows the given screens.
func runNarrowLaunch(t *testing.T, tc narrowLaunch) narrowResult {
	t.Helper()
	freezeClock(t)
	resetLang(t)
	dir := t.TempDir()
	definition := config.AgentFor(tc.agent)
	b := &renameTestBackend{
		name: "narrow-" + terminal.ProjectKey(dir), screens: tc.screens,
		programStatus: tc.terminal == "", agentIdentity: tc.terminal != plainTerminal,
		facts: terminal.PaneFacts{Agent: tc.agent, AgentApp: tc.agent, AgentStatus: "idle"},
	}
	terminal.Register(b)
	delivery := *definition.PromptDelivery
	if tc.mode != "" {
		delivery.Mode = tc.mode
	}
	if delivery.Ready != nil {
		ready := *delivery.Ready
		ready.TimeoutMS = 500
		delivery.Ready = &ready
	}
	var result narrowResult
	plan := LaunchPlan{
		Launcher: b.Name(), agent: tc.agent, programStatusApp: tc.agent,
		PromptDelivery: delivery,
		rename:         resolveSessionRename(definition, delivery.Blocked),
		warning:        func(message string) { result.warnings = append(result.warnings, message) },
	}
	if tc.terminal == plainTerminal {
		plan.rename = sessionRename{}
	}
	argv := attachPrompt(&plan, []string{"agent"}, narrowPrompt)
	label := tc.label
	if label == "" {
		label = narrowLabel
	}
	_, result.err = launchAgent(plan, filepath.Join(dir, "context"), label, process.ProcessInvocation{Argv: argv}, nil, nil, nil, true)
	result.delivered, result.stopped = b.delivered, b.stopped
	return result
}

func wantLaunchCode(t *testing.T, err error, code string) {
	t.Helper()
	var failure *LaunchFailure
	var launch *Error
	testassert.False(t, !errors.As(err, &failure) || !errors.As(failure.Err, &launch) || launch.Code != code, "err = %v, want %s", err, code)
}

func TestNarrowPaneRenameDelivery(t *testing.T) {
	testassert.Eq(t, sessionName(narrowLabel), narrowName, "sessionName")
	unconfirmed := []string{"launch.rename_unconfirmed"}
	for _, tc := range []struct {
		name         string
		agent        string
		screens      []string
		wantSends    []string
		wantCode     string
		wantWarnings []string
	}{
		{
			name: "claude-wrapped-echo-and-acknowledgement", agent: "claude",
			screens:   []string{narrowBefore, narrowBanner + narrowEcho + narrowClaude + "\n" + narrowEmpty},
			wantSends: []string{narrowRename, narrowPrompt},
		},
		{
			name: "claude-acknowledgement-wrapped-at-blank", agent: "claude",
			screens:   []string{narrowBefore, narrowBanner + narrowEcho + "  ⎿  Session renamed to:\n     " + narrowName + "\n\n" + narrowEmpty},
			wantSends: []string{narrowRename, narrowPrompt},
		},
		{
			name: "cursor-wrapped-echo-and-acknowledgement", agent: "cursor",
			screens:   []string{narrowBefore, narrowBanner + narrowEcho + narrowCursor + "\n" + narrowEmpty},
			wantSends: []string{narrowRename, narrowPrompt},
		},
		{
			name: "wrapped-draft-without-acknowledgement", agent: "claude",
			screens:   []string{narrowBefore, narrowBanner + "\n" + narrowDraft},
			wantSends: []string{narrowRename}, wantCode: "launch.pane_ready_timeout", wantWarnings: unconfirmed,
		},
		{
			name: "acknowledgement-with-another-wrapped-draft", agent: "claude",
			screens:   []string{narrowBefore, narrowBanner + narrowEcho + narrowClaude + "\n" + narrowDraft},
			wantSends: []string{narrowRename}, wantCode: "launch.pane_ready_timeout", wantWarnings: unconfirmed,
		},
		{
			name: "wrapped-blocked-dialog", agent: "claude",
			screens:  []string{narrowBanner + narrowWarning},
			wantCode: "launch.pane_ready_blocked",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := runNarrowLaunch(t, narrowLaunch{agent: tc.agent, screens: tc.screens})
			if tc.wantCode != "" {
				wantLaunchCode(t, got.err, tc.wantCode)
				testassert.True(t, got.stopped, "a failed launch must close its container")
			} else if got.err != nil {
				t.Fatal(got.err)
			}
			testassert.True(t, slices.Equal(got.delivered, tc.wantSends), "pane input = %q, want %q", got.delivered, tc.wantSends)
			var wantWarnings []string
			for _, id := range tc.wantWarnings {
				wantWarnings = append(wantWarnings, config.Text(id))
			}
			testassert.True(t, slices.Equal(got.warnings, wantWarnings), "warnings = %q, want %q", got.warnings, wantWarnings)
		})
	}
}

func TestNarrowPaneScreenDelivery(t *testing.T) {
	// Kimi delivers its prompt in the pane and is read by its screen marks
	// on a terminal without agent status.
	kimi := config.AgentFor("kimi")
	testassert.False(t, kimi.PromptDelivery == nil || kimi.PromptDelivery.Ready == nil || len(kimi.PromptDelivery.Blocked) == 0, "the test needs Kimi's ready and blocked screen marks")
	ready := kimi.PromptDelivery.Ready.Match
	blocked := kimi.PromptDelivery.Blocked[0].Match
	wrap := func(text string) string {
		// Split the text inside its last word, as a narrow pane wraps it.
		cut := len(text) - 2
		return "status line " + text[:cut] + "\n  " + text[cut:]
	}
	testassert.False(t, strings.Contains(wrap(ready), ready) || strings.Contains(wrap(blocked), blocked), "the fixtures must wrap the marks")
	t.Run("wrapped-ready-mark", func(t *testing.T) {
		got := runNarrowLaunch(t, narrowLaunch{agent: "kimi", terminal: plainTerminal, screens: []string{wrap(ready)}})
		testassert.Nil(t, got.err, got.err)
		testassert.True(t, slices.Equal(got.delivered, []string{narrowPrompt}), "pane input = %q", got.delivered)
	})
	t.Run("wrapped-blocked-mark", func(t *testing.T) {
		got := runNarrowLaunch(t, narrowLaunch{agent: "kimi", terminal: plainTerminal, screens: []string{wrap(blocked)}})
		wantLaunchCode(t, got.err, "launch.pane_ready_blocked")
		testassert.Eq(t, len(got.delivered), 0, "pane input")
	})
}

func TestClassifyDialogOnWrappedScreen(t *testing.T) {
	resetLang(t)
	definition := config.AgentFor("claude")
	plan := LaunchPlan{agent: "claude", rename: resolveSessionRename(definition, definition.PromptDelivery.Blocked), PromptDelivery: *definition.PromptDelivery}
	d := &launchDiagnostics{phase: phaseSession}
	d.screen.Text = narrowBanner + narrowWarning
	hint := d.classifyDialog(plan, t.TempDir(), "rolled_back")
	want := "Claude Code is asking to confirm Bypass Permissions mode."
	testassert.False(t, d.observations.BlockedReason != want || hint == "", "reason = %q, hint = %q", d.observations.BlockedReason, hint)
}

// Screens 40 columns wide: the echo wraps at the blank and inside the name,
// the acknowledgement at the blank and inside the name.
const (
	name40      = "20261211-mobile-rename-wrap-detection-task"
	echo40      = "❯ /rename\n20261211-mobile-rename-wrap-detection-ta\nsk\n"
	claude40    = "  ⎿  Session renamed to:\n     20261211-mobile-rename-wrap-detecti\n     on-task\n"
	cursor40    = "  Renamed chat to\n  20261211-mobile-rename-wrap-detection-\n  task\n"
	composer40  = "────────────────────────────────────────\n❯ \n────────────────────────────────────────"
	draft40     = "────────────────────────────────────────\n❯ /rename\n20261211-mobile-rename-wrap-detection-ta\nsk\n────────────────────────────────────────"
	before40    = "Claude Code\n\n" + composer40
	wrapRows40  = 40
	rename40Cmd = "/rename " + name40
)

func TestRenameAt40Columns(t *testing.T) {
	for _, screen := range []string{echo40, claude40, cursor40, composer40, draft40} {
		for _, row := range strings.Split(screen, "\n") {
			n := len([]rune(row))
			testassert.False(t, n > wrapRows40, "fixture row %q has %d columns", row, n)
		}
	}
	for _, tc := range []struct{ agent, acknowledgement string }{{"claude", claude40}, {"cursor", cursor40}} {
		t.Run(tc.agent, func(t *testing.T) {
			after := "Claude Code\n\n" + echo40 + tc.acknowledgement + "\n" + composer40
			definition := config.AgentFor(tc.agent)
			plan := LaunchPlan{agent: tc.agent, rename: resolveSessionRename(definition, nil)}
			probe, err := newRenameProbe(plan, LaunchOutcome{}, name40)
			testassert.NoErr(t, err)
			acks := probe.acknowledgements(after, rename40Cmd)
			testassert.False(t, len(acks) != 1 || !acks[0].hasEcho(), "acknowledgements = %+v", acks)
			rest := after[:acks[0].echoStart] + after[acks[0].lineStart:]
			restRows := strings.Split(rest, "\n")
			for _, row := range strings.Split(echo40, "\n") {
				testassert.False(t, row != "" && slices.Contains(restRows, row), "echo row %q left after removing the echo:\n%s", row, rest)
			}
			testassert.False(t, renameDraftVisible(before40, rest, rename40Cmd), "draft visible after removing the echo:\n%s", rest)
			got := runNarrowLaunch(t, narrowLaunch{label: name40, agent: tc.agent, screens: []string{before40, after}})
			testassert.False(t, got.err != nil || len(got.warnings) != 0, "err = %v, warnings = %q", got.err, got.warnings)
			testassert.True(t, slices.Equal(got.delivered, []string{rename40Cmd, narrowPrompt}), "pane input = %q", got.delivered)
		})
	}
	t.Run("wrapped-draft-holds-the-prompt", func(t *testing.T) {
		got := runNarrowLaunch(t, narrowLaunch{label: name40, agent: "claude", screens: []string{before40, "Claude Code\n\n" + echo40 + claude40 + "\n" + draft40}})
		wantLaunchCode(t, got.err, "launch.pane_ready_timeout")
		testassert.True(t, slices.Equal(got.delivered, []string{rename40Cmd}), "pane input = %q", got.delivered)
	})
}
