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
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientresume"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

type startBaseFixture struct {
	cfg      *config.Config
	session  *remote.Session
	bare     string
	cwd      string
	fakeRoot string
	commits  map[string]string
}

func newStartBaseFixture(t *testing.T) startBaseFixture {
	t.Helper()
	source, root := integrationGit(t)
	commits := map[string]string{}
	for _, branch := range []string{"main", "develop", "v2"} {
		commits[branch] = startBaseCommit(t, source, root, branch)
		lifecycleGit(t, source, "update-ref", "refs/heads/"+branch, commits[branch])
	}
	bare := filepath.Join(t.TempDir(), "common.git")
	lifecycleGit(t, source, "clone", "--bare", source, bare)
	cfg, session, _, _, fakeRoot := remoteLifecycleFixture(t, "start-base-unused", bare)
	cwd, err := os.Getwd()
	testassert.NoErr(t, err)
	return startBaseFixture{cfg: cfg, session: session, bare: bare, cwd: cwd, fakeRoot: fakeRoot, commits: commits}
}

func startBaseCommit(t *testing.T, repo, parent, message string) string {
	t.Helper()
	return lifecycleGit(t, repo, "commit-tree", "-p", parent, "-m", message, parent+"^{tree}")
}

func (f startBaseFixture) todo(t *testing.T, slug string, header ...string) api.Task {
	t.Helper()
	return f.todoIn(t, "en", slug, header...)
}

func (f startBaseFixture) todoIn(t *testing.T, language, slug string, header ...string) api.Task {
	t.Helper()
	ctx := t.Context()
	card, err := f.session.Project.NewTask(ctx, "", api.NewTask{Type: "feature", Slug: slug, Title: "Verify the start base", Language: language})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(card.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- TASK_BRANCH:", "- TASK_BRANCH: remote-fixture-branch", 1)
	for _, line := range header {
		field, _, _ := strings.Cut(line, ":")
		current := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(field) + `:.*$`)
		if current.MatchString(text) {
			text = current.ReplaceAllLiteralString(text, line)
		} else {
			text = strings.Replace(text, "\n- RESULT:", "\n"+line+"\n- RESULT:", 1)
		}
	}
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	card, err = f.session.Project.PutDocument(ctx, "", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, nil)
	testassert.NoErr(t, err)
	card, err = f.session.Project.Move(ctx, "", card.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	return card
}

func (f startBaseFixture) worktree(t *testing.T, task string) string {
	t.Helper()
	return taskWorktreePath(t, task, "g1")
}

func (f startBaseFixture) start(t *testing.T, task, want string) {
	t.Helper()
	worktree := f.worktree(t, task)
	t.Setenv("KANBAN_LAUNCH_CWD", worktree)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", task)))
	testassert.Eq(t, lifecycleGit(t, worktree, "rev-parse", "HEAD"), want, "worktree HEAD")
	credential, found, err := f.session.Credential(task)
	testassert.False(t, err != nil || !found || credential.BaseCommit != want, "credential base %q (found=%t, %v), want %s", credential.BaseCommit, found, err, want)
	view, err := f.session.Project.Show(t.Context(), task)
	testassert.NoErr(t, err)
	testassert.False(t, view.Delivery == nil || view.Delivery.Purpose != "baseline" || view.Delivery.Commit != want, "baseline delivery %+v, want commit %s", view.Delivery, want)
}

func (f startBaseFixture) refused(t *testing.T, task string, err error, text string) {
	t.Helper()
	testassert.ErrContains(t, err, text, "start")
	view, showErr := f.session.Project.Show(t.Context(), task)
	testassert.NoErr(t, showErr)
	testassert.False(t, view.State != "todo" || view.Claim != nil, "refused start left state %s claim %+v", view.State, view.Claim)
	testassert.Eq(t, lifecycleGit(t, f.bare, "for-each-ref", "refs/heads/kander/"+f.session.Info.ID+"/"+task+"/"), "", "refused start published evidence refs")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(f.worktree(t, task)))), "refused start created a worktree")
	branch := "refs/heads/" + api.ExecutionBranch(f.session.Info.ID, task, 1)
	testassert.NotNil(t, exec.Command("git", "-C", f.cwd, "rev-parse", "--verify", "--quiet", branch).Run(), "refused start created the task branch")
}

func TestRemoteStartBasesTheWorktreeOnTheIntegrationTarget(t *testing.T) {
	skipOnWindows(t)
	f := newStartBaseFixture(t)
	testassert.Eq(t, lifecycleGit(t, f.cwd, "rev-parse", "HEAD"), f.commits["v2"], "caller checkout at")
	card := f.todo(t, "start-base-target", "- INTEGRATION_TARGET: develop")
	f.start(t, card.TaskID, f.commits["develop"])
}

func TestRemoteStartBasesACardWithoutTargetOnTheMainlineBranch(t *testing.T) {
	skipOnWindows(t)
	for _, tc := range []struct{ mode, branch string }{
		{config.GitBranchModeMainDevelop, "develop"},
		{config.GitBranchModeMainOnly, "main"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			f := newStartBaseFixture(t)
			policy := config.Clone(f.cfg)
			policy.Git.BranchMode = tc.mode
			putTestPolicy(t, f.session, policy)
			f.cfg.Git.BranchMode = config.GitBranchModeMainOnly
			if tc.mode == config.GitBranchModeMainOnly {
				f.cfg.Git.BranchMode = config.GitBranchModeMainDevelop
			}
			card := f.todo(t, "start-base-mainline")
			f.start(t, card.TaskID, f.commits[tc.branch])
		})
	}
}

func TestRemoteStartRefusesAMissingStartBranchBeforeTheClaim(t *testing.T) {
	skipOnWindows(t)
	f := newStartBaseFixture(t)
	card := f.todo(t, "start-base-missing", "- INTEGRATION_TARGET: release")
	lifecycleGit(t, f.bare, "update-ref", "refs/heads/shadow/refs/heads/release", f.commits["v2"])
	t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))
	_, err := StartRemote("claude", "tmux", card.TaskID)
	f.refused(t, card.TaskID, err, "release")

	release := startBaseCommit(t, f.bare, f.commits["develop"], "release")
	lifecycleGit(t, f.bare, "update-ref", "refs/heads/release", release)
	f.start(t, card.TaskID, release)
}

func TestRemoteStartRefusesMainInMainDevelopModeBeforeTheClaim(t *testing.T) {
	skipOnWindows(t)
	for _, tc := range []struct {
		name   string
		header []string
	}{
		{"standalone", []string{"- INTEGRATION_TARGET: main"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStartBaseFixture(t)
			card := f.todo(t, "start-base-main", tc.header...)
			t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))
			_, err := StartRemote("claude", "tmux", card.TaskID)
			f.refused(t, card.TaskID, err, "main-develop")
		})
	}
}

func TestRemoteStartNeverPublishesTheCallersUnpushedCommit(t *testing.T) {
	skipOnWindows(t)
	f := newStartBaseFixture(t)
	lifecycleGit(t, f.cwd, "commit", "--allow-empty", "-m", "local only")
	local := lifecycleGit(t, f.cwd, "rev-parse", "HEAD")
	card := f.todo(t, "start-base-local")
	f.start(t, card.TaskID, f.commits["develop"])
	refs := lifecycleGit(t, f.bare, "for-each-ref", "--format=%(objectname) %(refname)", "refs/heads/kander/"+f.session.Info.ID+"/"+card.TaskID+"/")
	testassert.False(t, refs == "" || strings.Contains(refs, local), "evidence refs %q, want the baseline only and never %s", refs, local)
	testassert.NotNil(t, exec.Command("git", "-C", f.bare, "cat-file", "-e", local+"^{commit}").Run(), "the caller's unpushed commit")
}

type requestKindFixture struct {
	session  *remote.Session
	task     string
	reviewed boardtest.Reviewed
	evidence string
}

func newRequestKindFixture(t *testing.T, slug string) requestKindFixture {
	t.Helper()
	_, session, card, _, _ := remoteLifecycleFixture(t, slug)
	grant, err := session.Project.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", PolicyRevision: session.PolicyRevision(), ClientID: session.Client.ClientID(), ExecutionID: "kind-holder", Owner: "claude", Start: &api.StartInput{Session: "claude kinds", Window: "tmux:$1:@1:%1"}})
	testassert.NoErr(t, err)
	credential := remote.Credential{ServerURL: session.ServerURL, ProjectID: session.Info.ID, TaskID: card.TaskID, ClientID: session.Client.ClientID(), ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
	testassert.NoErr(t, session.SaveCredential(credential))
	testassert.NoErr(t, testassert.ErrOf(session.Project.Execution(t.Context(), "", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, *credential.Claim())))
	reviewed := boardtest.ReviewedFinding(t, session.Info.BoardPath, card.TaskID)
	binding := board.DispatchFixBinding{BatchID: reviewed.BatchID, Findings: []board.DispatchFindingReference{{FindingRef: board.FindingRef{RunID: reviewed.RunID, FindingID: reviewed.FindingID}}}}
	data := testkit.MarshalJSON(t, board.DispatchEvidence{Fix: &binding})
	file := filepath.Join(t.TempDir(), "fix-evidence.json")
	testassert.NoErr(t, os.WriteFile(file, data, 0o600))
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "coordinator"))
	return requestKindFixture{session: session, task: card.TaskID, reviewed: reviewed, evidence: file}
}

type countingTransport struct {
	next          http.RoundTripper
	all, creating *atomic.Int32
}

func (c countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.all.Add(1)
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/requests") {
		c.creating.Add(1)
	}
	return c.next.RoundTrip(r)
}

func countServerCalls(t *testing.T) (all, creating *atomic.Int32) {
	t.Helper()
	all, creating = &atomic.Int32{}, &atomic.Int32{}
	saved := http.DefaultTransport
	http.DefaultTransport = countingTransport{next: saved, all: all, creating: creating}
	t.Cleanup(func() { http.DefaultTransport = saved })
	return all, creating
}

func (f requestKindFixture) requests(t *testing.T) []api.CollabRequest {
	t.Helper()
	requests, err := f.session.Project.Requests(t.Context(), f.task)
	testassert.NoErr(t, err)
	return requests
}

func stoppedFirstGeneration(t *testing.T, slug string) (*remote.Session, api.Task, remote.Credential, string) {
	t.Helper()
	session, task, _ := remoteGitFixture(t, slug)
	first := taskWorktreePath(t, task.TaskID, "g1")
	t.Setenv("KANBAN_LAUNCH_CWD", first)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)))
	head := lifecycleGit(t, first, "rev-parse", "HEAD")
	old := markRemoteExecutorStopped(t, session, task.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g2"))
	return session, task, old, head
}

func TestNativeResumeDeniedTransitionsDoNotWrite(t *testing.T) {
	for _, test := range []struct {
		phase string
		event clientresume.Event
	}{
		{"prepared", clientresume.Freeze{SameTask: true, Native: true, Confirmed: true}},
		{"pending", clientresume.Redecide{Handed: true}},
		{"pending", clientresume.Finish{SameInput: true, ChildMatches: false, ExecutionKnown: true, RoundReady: true}},
		{"complete", clientresume.Rotate{Stopped: true}},
		{"unknown", clientresume.Rotate{Stopped: true, SameExecution: true}},
	} {
		before := remote.LocalAction{ExecutionID: "original", Phase: test.phase, Result: json.RawMessage("{}")}
		j := &remote.ActionJournal{Value: before}
		err := saveResumeStep(j, test.event, nil)
		testassert.False(t, err == nil || !reflect.DeepEqual(j.Value, before), "%#v altered journal or was allowed", test.event)
	}
}

func TestNativeResumeRefusesMismatchedChild(t *testing.T) {
	input := takeoverInput("task", "", "resume", nil, "native-resume:parent")
	data, err := json.Marshal(nativeResumeIntent{Input: input})
	testassert.NoErr(t, err)
	command := remote.LocalAction{ExecutionID: "parent", Phase: "pending", Result: data}
	result := StartResult{TaskID: "task", executionID: "new"}
	child := remote.LocalAction{TaskID: "task", ExecutionID: "new", Phase: "complete"}
	check := func() error {
		_, err := completedResumeChild(stubReceiptReader{child, true}, &command, input, result)
		return err
	}
	testassert.NoErr(t, check())
	command.ExecutionID = "other-parent"
	testassert.Err(t, check(), "accepted a different decision")
	command.ExecutionID = "parent"
	child.ExecutionID = "old"
	testassert.Err(t, check(), "accepted a stale child")
	child.ExecutionID = "new"
	child.Phase = "launching"
	testassert.Err(t, check(), "accepted an unfinished child")
	child.Phase = "complete"
}

func TestNativeResumeFlushFailureBeforeHandoff(t *testing.T) {
	skipOnWindows(t)
	session, task, _ := remoteGitFixture(t, "resume-flush")
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)))
	before := markRemoteExecutorStopped(t, session, task.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g2"))
	args := []string{task.TaskID, "--message", "continue after flush"}
	injected := false
	restore := remote.UseActionSyncForTest(func(root, path string) error {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var action remote.LocalAction
		if err := json.Unmarshal(data, &action); err != nil {
			return err
		}
		if action.Kind == "native-resume-command" && action.Phase == "pending" {
			injected = true
			return errors.New("injected flush failure")
		}
		return nil
	})
	defer restore()
	testassert.False(t, RunResumeRemote(args) == 0 || !injected, "resume did not stop at the pending flush")
	restore()
	current, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || current.Claim.ExecutionID != before.ExecutionID, "handoff before flush: %+v %v", current.Claim, err)
	testassert.Eq(t, RunResumeRemote(args), 0, "pending decision could not be retried")
	current, err = session.Project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || current.Claim.Generation != before.Generation+1, "retry: %+v %v", current.Claim, err)
}

type claimCaptureTransport struct {
	next    http.RoundTripper
	mu      sync.Mutex
	claims  []api.ClaimRequest
	onClaim func(call int, req api.ClaimRequest)
}

func (c *claimCaptureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/claim") && r.Body != nil {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		var req api.ClaimRequest
		if json.Unmarshal(body, &req) == nil {
			c.mu.Lock()
			c.claims = append(c.claims, req)
			n := len(c.claims)
			cb := c.onClaim
			c.mu.Unlock()
			if cb != nil {
				cb(n, req)
			}
		}
	}
	return c.next.RoundTrip(r)
}

func captureClaims(t *testing.T, onClaim func(int, api.ClaimRequest)) *claimCaptureTransport {
	t.Helper()
	saved := http.DefaultTransport
	tr := &claimCaptureTransport{next: saved, onClaim: onClaim}
	http.DefaultTransport = tr
	t.Cleanup(func() { http.DefaultTransport = saved })
	return tr
}

func (f startBaseFixture) deliverPrerequisiteOnV2(t *testing.T, slug string) (api.Task, string) {
	t.Helper()
	ctx := t.Context()
	prereq := f.todo(t, slug, "- INTEGRATION_TARGET: v2")
	f.start(t, prereq.TaskID, f.commits["v2"])
	wt := f.worktree(t, prereq.TaskID)
	cred, ok, err := f.session.Credential(prereq.TaskID)
	testassert.NoErr(t, err)
	testassert.True(t, ok)
	own := cred.Claim()
	shown, err := f.session.Project.Show(ctx, prereq.TaskID)
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(shown.Text, "- [ ]", "- [x]")
	text = strings.Replace(text, "## SUMMARY\n", "## SUMMARY\n\nCompleted.\n", 1)
	_, err = f.session.Project.PutDocument(ctx, "", prereq.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: shown.Revision}, own)
	testassert.NoErr(t, err)
	_, err = f.session.Client.Project(f.session.Info.ID).RecordResiduals(ctx, "", prereq.TaskID, api.ResidualRecord{None: true}, own)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(wt, slug+".txt"), []byte(slug), 0o600))
	lifecycleGit(t, wt, "add", slug+".txt")
	lifecycleGit(t, wt, "-c", "user.name=Agent", "-c", "user.email=test@example.invalid", "commit", "-m", "Deliver "+slug)
	commit := lifecycleGit(t, wt, "rev-parse", "HEAD")
	_, err = f.session.PublishCommit(ctx, wt, prereq.TaskID, commit, cred)
	testassert.NoErr(t, err)
	_, err = f.session.Project.Move(ctx, "", prereq.TaskID, api.Move{State: "review", DeliveryCommit: commit}, own)
	testassert.NoErr(t, err)
	plan := board.ReviewPlan{
		Schema: 1, PlanID: "plan-" + prereq.TaskID, Sealed: true, Author: "claude", Basis: "fixture",
		CWD: "project:" + f.session.Info.ID, ReportLanguage: "en", TaskIDs: []string{prereq.TaskID},
		PolicyRevision: f.session.PolicyRevision(),
		Batches: []board.ReviewPlanBatch{{
			BatchID: "batch-" + prereq.TaskID, TaskIDs: []string{prereq.TaskID},
			Base: f.commits["v2"], TargetCommit: commit,
			Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"},
		}},
	}
	_, err = f.session.Project.ReviewPlan(ctx, "", plan, own)
	testassert.NoErr(t, err)
	raw, err := f.session.Project.ReviewBatchView(ctx, "batch-"+prereq.TaskID)
	testassert.NoErr(t, err)
	var view board.ReviewBatchView
	testassert.NoErr(t, json.Unmarshal(raw, &view))
	req := board.ReviewCloseRequest{BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "claude", Roles: map[string]board.ReviewRoleConclusion{}}
	edges, _, err := board.ReviewClosureEdges(view, req)
	testassert.NoErr(t, err)
	_, err = f.session.Project.ReviewClose(ctx, "", map[string]any{"request": req, "evidence": board.ReviewGitEvidence{CWD: plan.CWD, Head: commit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}}, own)
	testassert.NoErr(t, err)
	_, err = f.session.Integrate(ctx, wt, remote.IntegrationOptions{OperationID: "integrate-" + prereq.TaskID, Purpose: "deliver", TargetRef: "refs/heads/v2", Commit: commit, TaskID: prereq.TaskID, Decision: "deliver"})
	testassert.NoErr(t, err)
	done, err := f.session.MoveTask(ctx, prereq.TaskID, api.Move{State: "done", Result: "completed"})
	testassert.NoErr(t, err)
	return done, lifecycleGit(t, f.bare, "rev-parse", "refs/heads/v2")
}

func (f startBaseFixture) todoWithPrereq(t *testing.T, slug, prereqID string, extraHeader ...string) api.Task {
	t.Helper()
	ctx := t.Context()
	card := f.todo(t, slug, append([]string{"- INTEGRATION_TARGET: v2"}, extraHeader...)...)
	text := strings.Replace(card.Text, "## DISCUSSION\n", "## DISCUSSION\n\n```text\nPREREQUISITES: "+prereqID+"\n```\n", 1)
	card, err := f.session.Project.PutDocument(ctx, "", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision, ContractDecision: "DEC-PREREQ"}, nil)
	testassert.NoErr(t, err)
	return card
}

func (f startBaseFixture) acceptOrderFor(t *testing.T, task api.Task, prereqID, baseCommit string) api.StartOrder {
	t.Helper()
	ctx := t.Context()
	hostName := "start-base-host"
	_, err := f.session.Client.Heartbeat(ctx, api.HostHeartbeat{
		ClientID:      f.session.Client.ClientID(),
		Name:          hostName,
		WorkerID:      "worker-start-base",
		Version:       "test",
		Accepting:     true,
		OrderProtocol: api.StartOrderProtocol,
		Projects:      []api.HostProject{{Project: f.session.Info.Name, ProjectID: f.session.Info.ID, Agents: []string{"claude"}, Launchers: []string{"tmux"}}},
	}, 0)
	testassert.NoErr(t, err)
	var attest *api.PrerequisiteAttestation
	if prereqID != "" {
		attest = &api.PrerequisiteAttestation{TaskRevision: task.Revision, TargetBranch: "v2", BaseCommit: baseCommit, VerifiedIDs: []string{prereqID}}
	}
	order, err := f.session.Project.CreateStartOrder(ctx, "", api.NewStartOrder{
		TaskID: task.TaskID, Host: hostName, Agent: "claude", Launcher: "tmux", PrerequisiteCheck: attest,
	})
	testassert.NoErr(t, err)
	accepted, err := f.session.Project.AcceptStartOrder(ctx, "", order.ID)
	testassert.NoErr(t, err)
	return accepted
}

func TestRemoteStartBaseConsistencyWithAndWithoutOrder(t *testing.T) {
	skipOnWindows(t)
	for _, withOrder := range []bool{false, true} {
		name := "no-order"
		if withOrder {
			name = "with-order"
		}
		t.Run(name+"/consistent", func(t *testing.T) {
			f := newStartBaseFixture(t)
			prereq, baseA := f.deliverPrerequisiteOnV2(t, "base-ok-prereq")
			dep := f.todoWithPrereq(t, "base-ok-dep", prereq.TaskID)
			orderID := ""
			if withOrder {
				orderID = f.acceptOrderFor(t, dep, prereq.TaskID, baseA).ID
			}
			captured := captureClaims(t, nil)
			wt := f.worktree(t, dep.TaskID)
			t.Setenv("KANBAN_LAUNCH_CWD", wt)
			_, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: "tmux", TaskID: dep.TaskID, StartOrder: orderID})
			testassert.NoErr(t, err)
			testassert.Eq(t, len(captured.claims), 1)
			testassert.NotNil(t, captured.claims[0].PrerequisiteCheck)
			testassert.Eq(t, captured.claims[0].PrerequisiteCheck.BaseCommit, baseA)
			testassert.Eq(t, lifecycleGit(t, wt, "rev-parse", "HEAD"), baseA)
			cred, found, err := f.session.Credential(dep.TaskID)
			testassert.NoErr(t, err)
			testassert.True(t, found)
			testassert.Eq(t, cred.BaseCommit, baseA)
			view, err := f.session.Project.Show(t.Context(), dep.TaskID)
			testassert.NoErr(t, err)
			testassert.True(t, view.Delivery != nil && view.Delivery.Purpose == "baseline" && view.Delivery.Commit == baseA)
			if withOrder {
				order, err := f.session.Project.StartOrder(t.Context(), orderID)
				testassert.NoErr(t, err)
				testassert.Eq(t, order.State, api.StartOrderStarted)
			}
		})

		t.Run(name+"/branch-moved-before-resolve", func(t *testing.T) {
			f := newStartBaseFixture(t)
			prereq, baseA := f.deliverPrerequisiteOnV2(t, "base-move-prereq")
			dep := f.todoWithPrereq(t, "base-move-dep", prereq.TaskID)
			orderID := ""
			if withOrder {
				orderID = f.acceptOrderFor(t, dep, prereq.TaskID, baseA).ID
			}
			baseB := startBaseCommit(t, f.bare, baseA, "advance v2 to B")
			prevResolve := resolveStartBaseFn
			t.Cleanup(func() { resolveStartBaseFn = prevResolve })
			resolveStartBaseFn = func(ctx context.Context, session *remote.Session, cwd, branch string) (string, error) {
				lifecycleGit(t, f.bare, "update-ref", "refs/heads/v2", baseB)
				return prevResolve(ctx, session, cwd, branch)
			}
			captured := captureClaims(t, nil)
			t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, dep.TaskID))
			res, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: "tmux", TaskID: dep.TaskID, StartOrder: orderID})
			testassert.True(t, api.IsCode(err, api.CodeRevisionConflict), "want revision_conflict, got %v", err)
			testassert.Eq(t, len(captured.claims), 0)
			testassert.True(t, res.Outcome.Container == "" && res.Outcome.Pane == "" && res.Outcome.Process == nil)
			if raw, readErr := os.ReadFile(filepath.Join(f.fakeRoot, "tmux.log")); readErr == nil {
				testassert.False(t, strings.Contains(string(raw), dep.TaskID), "executor launched on conflict: %s", string(raw))
			}
			f.refused(t, dep.TaskID, err, "")
			if withOrder {
				order, err := f.session.Project.StartOrder(t.Context(), orderID)
				testassert.NoErr(t, err)
				testassert.Eq(t, order.State, api.StartOrderAccepted)
				testassert.Eq(t, order.Generation, uint64(0))
			}
		})

		t.Run(name+"/branch-moved-on-policy-stale-retry", func(t *testing.T) {
			f := newStartBaseFixture(t)
			prereq, baseA := f.deliverPrerequisiteOnV2(t, "base-stale-prereq")
			dep := f.todoWithPrereq(t, "base-stale-dep", prereq.TaskID)
			orderID := ""
			if withOrder {
				orderID = f.acceptOrderFor(t, dep, prereq.TaskID, baseA).ID
			}
			baseB := startBaseCommit(t, f.bare, baseA, "advance v2 on stale retry")
			captured := captureClaims(t, func(call int, _ api.ClaimRequest) {
				if call != 1 {
					return
				}
				next := config.Clone(f.cfg)
				next.ReviewStages["small"]["PMQA"] = "required"
				putTestPolicy(t, f.session, next)
				lifecycleGit(t, f.bare, "update-ref", "refs/heads/v2", baseB)
			})
			t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, dep.TaskID))
			res, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: "tmux", TaskID: dep.TaskID, StartOrder: orderID})
			testassert.True(t, api.IsCode(err, api.CodeRevisionConflict), "want revision_conflict, got %v", err)
			testassert.Eq(t, len(captured.claims), 1)
			testassert.True(t, res.Outcome.Container == "" && res.Outcome.Pane == "" && res.Outcome.Process == nil)
			if raw, readErr := os.ReadFile(filepath.Join(f.fakeRoot, "tmux.log")); readErr == nil {
				testassert.False(t, strings.Contains(string(raw), dep.TaskID), "executor launched on stale retry conflict: %s", string(raw))
			}
			f.refused(t, dep.TaskID, err, "")
			if withOrder {
				order, err := f.session.Project.StartOrder(t.Context(), orderID)
				testassert.NoErr(t, err)
				testassert.Eq(t, order.State, api.StartOrderAccepted)
				testassert.Eq(t, order.Generation, uint64(0))
			}
		})
	}
}

func TestRemoteStartRefusesHandoffHeadGuardWithoutClaimOrLaunch(t *testing.T) {
	skipOnWindows(t)
	f := newStartBaseFixture(t)
	ctx := t.Context()
	tail := f.todo(t, "guard-tail", "- INTEGRATION_TARGET: v2")
	head := f.todo(t, "guard-head", "- INTEGRATION_TARGET: v2", "- HANDOFF_TO: "+tail.TaskID)
	captured := captureClaims(t, nil)
	t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, head.TaskID))
	for _, orderID := range []string{"", "so-0123456789abcdef"} {
		res, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: "tmux", TaskID: head.TaskID, StartOrder: orderID})
		testassert.Err(t, err)
		testassert.Eq(t, len(captured.claims), 0)
		testassert.True(t, res.Outcome.Container == "" && res.Outcome.Pane == "" && res.Outcome.Process == nil)
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Join(f.fakeRoot, "tmux.log")))))
		view, showErr := f.session.Project.Show(ctx, head.TaskID)
		testassert.NoErr(t, showErr)
		testassert.Eq(t, view.State, "todo")
		testassert.True(t, view.Claim == nil)
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(f.worktree(t, head.TaskID)))))
	}
}

func (f startBaseFixture) acceptAutoOrderFor(t *testing.T, task api.Task, authLauncher, orderLauncher string) api.StartOrder {
	t.Helper()
	ctx := t.Context()
	hostName := "start-auto-launcher-host"
	_, err := f.session.Client.Heartbeat(ctx, api.HostHeartbeat{
		ClientID:      f.session.Client.ClientID(),
		Name:          hostName,
		WorkerID:      "worker-auto-launcher",
		Version:       "test",
		Accepting:     true,
		OrderProtocol: api.StartOrderProtocol,
		Projects:      []api.HostProject{{Project: f.session.Info.Name, ProjectID: f.session.Info.ID, Agents: []string{"claude"}, Launchers: []string{"tmux", "tmux-session"}}},
	}, 0)
	testassert.NoErr(t, err)
	auth, err := f.session.Client.Project(f.session.Info.ID).CreateStartAuthorization(ctx, "", api.NewStartAuthorization{
		Scope:          board.AuthorizationScopeSingleCard,
		Source:         board.AuthorizationSourceUser,
		DecisionRef:    "DEC-LAUNCH-CLIENT-LC",
		TargetHost:     hostName,
		TargetClientID: f.session.Client.ClientID(),
		Agent:          "claude",
		Launcher:       authLauncher,
		PolicyRevision: f.session.PolicyRevision(),
		Cards: []board.AuthorizedCardBinding{
			{TaskID: task.TaskID, ContractDigest: board.ContractDigest(task.Text), IntegrationTarget: "v2"},
		},
	})
	testassert.NoErr(t, err)
	order, err := f.session.Project.CreateStartOrder(ctx, "", api.NewStartOrder{
		TaskID:          task.TaskID,
		Host:            hostName,
		Agent:           "claude",
		Launcher:        orderLauncher,
		StartMode:       api.StartModeAutoAdvance,
		AuthorizationID: auth.ID,
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, order.ScheduleAttempt, 0)
	accepted, err := f.session.Project.AcceptStartOrder(ctx, "", order.ID)
	testassert.NoErr(t, err)
	return accepted
}

func TestRemoteStartOrderAutomaticClaimSendsResolvedLauncher(t *testing.T) {
	skipOnWindows(t)

	t.Run("auto-resolved-matches", func(t *testing.T) {
		f := newStartBaseFixture(t)
		card := f.todo(t, "auto-lc-resolve", "- INTEGRATION_TARGET: v2")
		order := f.acceptAutoOrderFor(t, card, "tmux", "")
		testassert.Eq(t, order.Launcher, "tmux")

		f.cfg.Launcher = "auto"
		for _, key := range []string{"HC_TERMINAL_ID", "HERDR_ENV", "HERDR_WORKSPACE_ID", "HERDR_SOCKET_PATH", "LUVUS_ENV", "LUVUS_PANE_ID"} {
			t.Setenv(key, "")
		}
		t.Setenv("TMUX", "/tmp/tmux-auto-test,1,0")
		t.Setenv("TMUX_PANE", "%1")
		captured := captureClaims(t, nil)
		t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))

		res, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: "", TaskID: card.TaskID, StartOrder: order.ID})
		testassert.NoErr(t, err)
		testassert.Eq(t, res.Plan.Launcher, "tmux")
		testassert.Eq(t, len(captured.claims), 1)
		testassert.Eq(t, captured.claims[0].StartOrderID, order.ID)
		testassert.Eq(t, captured.claims[0].Launcher, "tmux")
		afterOrder, err := f.session.Project.StartOrder(t.Context(), order.ID)
		testassert.NoErr(t, err)
		testassert.Eq(t, afterOrder.State, api.StartOrderStarted)
	})

	t.Run("explicit-match", func(t *testing.T) {
		f := newStartBaseFixture(t)
		card := f.todo(t, "auto-lc-explicit", "- INTEGRATION_TARGET: v2")
		order := f.acceptAutoOrderFor(t, card, "tmux", "")
		captured := captureClaims(t, nil)
		t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))

		res, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: "tmux", TaskID: card.TaskID, StartOrder: order.ID})
		testassert.NoErr(t, err)
		testassert.Eq(t, res.Plan.Launcher, "tmux")
		testassert.Eq(t, len(captured.claims), 1)
		testassert.Eq(t, captured.claims[0].StartOrderID, order.ID)
		testassert.Eq(t, captured.claims[0].Launcher, "tmux")
	})

	t.Run("explicit-mismatch-refused", func(t *testing.T) {
		f := newStartBaseFixture(t)
		card := f.todo(t, "auto-lc-mismatch", "- INTEGRATION_TARGET: v2")
		order := f.acceptAutoOrderFor(t, card, "tmux", "")
		captured := captureClaims(t, nil)
		t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))

		res, err := launchRemote(remoteLaunchInput{Agent: "claude", Launcher: "tmux-session", TaskID: card.TaskID, StartOrder: order.ID})
		testassert.True(t, api.IsCode(err, api.CodeHandoffConflict), "want handoff_conflict, got %v", err)
		testassert.Eq(t, len(captured.claims), 1)
		testassert.Eq(t, captured.claims[0].StartOrderID, order.ID)
		testassert.Eq(t, captured.claims[0].Launcher, "tmux-session")
		testassert.True(t, res.Outcome.Container == "" && res.Outcome.Pane == "" && res.Outcome.Process == nil)
		if raw, readErr := os.ReadFile(filepath.Join(f.fakeRoot, "tmux.log")); readErr == nil {
			testassert.False(t, strings.Contains(string(raw), card.TaskID), "executor launched on launcher conflict: %s", string(raw))
		}
		f.refused(t, card.TaskID, err, "")
		afterOrder, err := f.session.Project.StartOrder(t.Context(), order.ID)
		testassert.NoErr(t, err)
		testassert.Eq(t, afterOrder.State, api.StartOrderAccepted)
		testassert.Eq(t, afterOrder.Generation, uint64(0))
	})
}
