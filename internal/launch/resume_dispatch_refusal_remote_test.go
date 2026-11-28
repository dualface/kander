package launch

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

// stoppedFirstGeneration starts a card with tmux from a clean g1 worktree and stops its executor.
// It returns the stopped credential and the HEAD of g1.
func stoppedFirstGeneration(t *testing.T, slug string) (*remote.Session, api.Task, remote.Credential, string) {
	t.Helper()
	session, task, _ := remoteGitFixture(t, slug)
	first := taskWorktreePath(t, task.TaskID, "g1")
	t.Setenv("KANBAN_LAUNCH_CWD", first)
	if _, err := StartRemote("claude", "tmux", task.TaskID); err != nil {
		t.Fatal(err)
	}
	head := lifecycleGit(t, first, "rev-parse", "HEAD")
	old := markRemoteExecutorStopped(t, session, task.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g2"))
	return session, task, old, head
}

func tmuxLog(t *testing.T) []byte {
	t.Helper()
	data, _ := os.ReadFile(os.Getenv("KANBAN_TMUX_LOG"))
	return data
}

func requestsWithDispatch(t *testing.T, session *remote.Session, task, id string) []api.CollabRequest {
	t.Helper()
	requests, err := session.Project.Requests(t.Context(), task)
	if err != nil {
		t.Fatal(err)
	}
	var out []api.CollabRequest
	for _, request := range requests {
		if request.Dispatch != nil && request.Dispatch.ID == id {
			out = append(out, request)
		}
	}
	return out
}

// filesBelow counts the regular files below dir; a missing dir has none.
func filesBelow(t *testing.T, dir string) int {
	t.Helper()
	count := 0
	err := filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type().IsRegular() {
			count++
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return count
}

// A native continuation names a base other than the stopped worktree's HEAD: the command refuses
// before the handoff with both commits and the way out, not with the continuation transfer error.
func TestNativeResumeRefusesBaseOtherThanStoppedWorktreeHead(t *testing.T) {
	skipOnWindows(t)
	session, task, old, head := stoppedFirstGeneration(t, "native-base-refusal")
	other := lifecycleGit(t, ".", "commit-tree", head+"^{tree}", "-p", head, "-m", "Group branch tip")
	lifecycleGit(t, ".", "push", "origin", other+":refs/heads/group-tip")
	before, err := session.Project.Show(t.Context(), task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	logBefore := tmuxLog(t)
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{task.TaskID, "--kind", "sync", "--base", other, "--message", "Sync to the group branch"})
	})
	if code == 0 {
		t.Fatalf("resume exit 0\nstdout=%s\nstderr=%s", stdout, stderr)
	}
	if !strings.Contains(stderr, config.Text("remote.native_base_not_worktree_head", head, other)) || !strings.Contains(stderr, head) || !strings.Contains(stderr, other) {
		t.Fatalf("stderr does not name both commits: %s", stderr)
	}
	if strings.Contains(stderr, config.Text("remote.continuation_recovery_required")) {
		t.Fatalf("stderr reports the continuation transfer: %s", stderr)
	}
	after, err := session.Project.Show(t.Context(), task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision != before.Revision || after.Claim == nil || after.Claim.Generation != old.Generation || after.Claim.ExecutionID != old.ExecutionID {
		t.Fatalf("card changed: before revision %d, after %+v", before.Revision, after)
	}
	if _, err := os.Stat(taskWorktreePath(t, task.TaskID, "g2")); !os.IsNotExist(err) {
		t.Fatalf("g2 worktree: %v", err)
	}
	root, err := session.LocalDataRoot()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"continuations", "continuation-intents"} {
		if n := filesBelow(t, filepath.Join(root, dir, task.TaskID)); n != 0 {
			t.Fatalf("%s has %d files", dir, n)
		}
	}
	if !bytes.Equal(logBefore, tmuxLog(t)) {
		t.Fatal("the refused resume launched an agent")
	}
}

// The same continuation with the stopped worktree's HEAD as base hands over and queues the sync
// proposal for the new generation.
func TestNativeResumeWithStoppedWorktreeHeadQueuesProposalForNewGeneration(t *testing.T) {
	skipOnWindows(t)
	session, task, old, head := stoppedFirstGeneration(t, "native-base-head")
	if code := RunResumeRemote([]string{task.TaskID, "--kind", "sync", "--base", head, "--message", "Sync from the worktree head"}); code != 0 {
		t.Fatalf("resume exit %d", code)
	}
	card, err := session.Project.Show(t.Context(), task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if card.Claim == nil || card.Claim.Generation != old.Generation+1 {
		t.Fatalf("claim: %+v", card.Claim)
	}
	requests, err := session.Project.Requests(t.Context(), task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	var queued []api.CollabRequest
	for _, request := range requests {
		if request.Dispatch != nil && request.TargetGeneration == card.Claim.Generation {
			queued = append(queued, request)
		}
	}
	if len(queued) != 1 || queued[0].Dispatch.Base != head || queued[0].Kind != api.RequestSync {
		t.Fatalf("requests: %+v", requests)
	}
}

// A resume whose dispatch ID already names a proposal of the stopped generation is refused before
// the handoff, explicit takeover and native continuation alike.
func TestResumeRefusesDispatchIDOfStoppedGenerationProposal(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra []string
	}{
		{"takeover", []string{"--agent", "claude", "--decision", "test-takeover"}},
		{"native", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			skipOnWindows(t)
			session, task, old, head := stoppedFirstGeneration(t, "reused-proposal-"+tc.name)
			const id, message = "resfail-sync-1", "Sync the group branch"
			t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
			proposal, err := NotifyRemote(task.TaskID, message, "", "", true, 120, DispatchOptions{ID: id, Kind: "sync", Base: head})
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g2"))
			logBefore := tmuxLog(t)
			args := append([]string{task.TaskID}, tc.extra...)
			args = append(args, "--kind", "sync", "--base", head, "--dispatch-id", id, "--message", message)
			code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
			if code == 0 {
				t.Fatalf("resume exit 0\nstdout=%s\nstderr=%s", stdout, stderr)
			}
			if !strings.Contains(stderr, config.Text("remote.dispatch_proposal_superseded_by_handoff", id, proposal.TargetGeneration)) {
				t.Fatalf("stderr: %s", stderr)
			}
			card, err := session.Project.Show(t.Context(), task.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if card.Claim == nil || card.Claim.Generation != old.Generation {
				t.Fatalf("claim: %+v", card.Claim)
			}
			if !bytes.Equal(logBefore, tmuxLog(t)) {
				t.Fatal("the refused resume launched an agent")
			}
		})
	}
}

// A native continuation succeeded with dispatch ID X; its successor stops too. Continuing again
// with X is refused: the handoff would supersede the proposal X names.
func TestNativeResumeAgainWithSameDispatchIDIsRefused(t *testing.T) {
	skipOnWindows(t)
	session, task, old, _ := stoppedFirstGeneration(t, "native-same-id")
	args := []string{task.TaskID, "--kind", "sync", "--dispatch-id", "native-sync-1", "--message", "Continue the sync"}
	if code := RunResumeRemote(args); code != 0 {
		t.Fatalf("first continuation exit %d", code)
	}
	second := markRemoteExecutorStopped(t, session, task.TaskID)
	if second.Generation != old.Generation+1 {
		t.Fatalf("successor: %+v", second)
	}
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g3"))
	logBefore := tmuxLog(t)
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
	if code == 0 {
		t.Fatalf("second continuation exit 0\nstdout=%s\nstderr=%s", stdout, stderr)
	}
	card, err := session.Project.Show(t.Context(), task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if card.Claim == nil || card.Claim.Generation != second.Generation {
		t.Fatalf("claim: %+v", card.Claim)
	}
	if !bytes.Equal(logBefore, tmuxLog(t)) {
		t.Fatal("the refused continuation launched an agent")
	}
}

// A takeover with a new dispatch ID succeeded; the identical command again replays its receipt
// and the one proposal of the new generation.
func TestTakeoverRetryWithNewDispatchIDReplays(t *testing.T) {
	skipOnWindows(t)
	session, task, old, head := stoppedFirstGeneration(t, "takeover-retry-id")
	const id = "takeover-sync-1"
	args := []string{task.TaskID, "--agent", "claude", "--decision", "test-takeover", "--kind", "sync", "--base", head, "--dispatch-id", id, "--message", "Take over and sync"}
	if code := RunResumeRemote(args); code != 0 {
		t.Fatalf("takeover exit %d", code)
	}
	logBefore := tmuxLog(t)
	if code := RunResumeRemote(args); code != 0 {
		t.Fatalf("retry exit %d", code)
	}
	if !bytes.Equal(logBefore, tmuxLog(t)) {
		t.Fatal("the retry launched an agent")
	}
	requests := requestsWithDispatch(t, session, task.TaskID, id)
	if len(requests) != 1 || requests[0].TargetGeneration != old.Generation+1 {
		t.Fatalf("requests of %s: %+v", id, requests)
	}
}

// A resume that gets back a request of another generation fails instead of printing it as queued.
func TestResumeRefusesQueuedRequestOfAnotherGeneration(t *testing.T) {
	skipOnWindows(t)
	_, task, old, head := stoppedFirstGeneration(t, "resume-stale-request")
	stale := api.CollabRequest{ID: "stale-request-of-old-generation", TaskID: task.TaskID, Kind: api.RequestSync, TargetGeneration: old.Generation, Status: api.RequestSuperseded}
	previous := queueResumeRequest
	queueResumeRequest = func(string, string, float64, DispatchOptions, string) (api.CollabRequest, uint64, error) {
		return stale, old.Generation + 1, nil
	}
	t.Cleanup(func() { queueResumeRequest = previous })
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{task.TaskID, "--agent", "claude", "--decision", "test-takeover", "--kind", "sync", "--base", head, "--dispatch-id", "stale-sync-1", "--message", "Take over"})
	})
	if code == 0 {
		t.Fatalf("resume exit 0\nstdout=%s\nstderr=%s", stdout, stderr)
	}
	// The unresolved report may name the request; it must not print the request object as queued.
	if strings.Contains(stdout, `"id":"`+stale.ID+`"`) || strings.Contains(stdout, `"target_generation"`) {
		t.Fatalf("stdout prints the stale request: %s", stdout)
	}
}
