package launch

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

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
	cfg     *config.Config
	session *remote.Session
	bare    string
	cwd     string
	commits map[string]string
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
	cfg, session, _, _, _ := remoteLifecycleFixture(t, "start-base-unused", bare)
	cwd, err := os.Getwd()
	testassert.NoErr(t, err)
	return startBaseFixture{cfg: cfg, session: session, bare: bare, cwd: cwd, commits: commits}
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
