package launch

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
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
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientresume"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

const startBaseGroup = "20261127-start-base-group"

// startBaseFixture is a project whose registered remote holds main, develop,
// v2 and a group branch, each at its own commit, and whose caller checkout is
// on v2. It returns the remote's branch commits.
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
	for _, branch := range []string{"main", "develop", "v2", "group/" + startBaseGroup} {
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

// startBaseCommit creates a distinct child commit of parent in repo without
// touching any checkout.
func startBaseCommit(t *testing.T, repo, parent, message string) string {
	t.Helper()
	return lifecycleGit(t, repo, "commit-tree", "-p", parent, "-m", message, parent+"^{tree}")
}

// todo creates a todo card whose header carries the given lines. A line
// replaces the template's line with the same field, or is added after the
// header otherwise.
func (f startBaseFixture) todo(t *testing.T, slug string, header ...string) api.Task {
	t.Helper()
	ctx := t.Context()
	card, err := f.session.Project.NewTask(ctx, "", api.NewTask{Type: "feature", Slug: slug, Title: "Verify the start base", Language: "en"})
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

// start launches the card and asserts that the execution worktree, the
// credential and the published baseline all sit on want.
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

// refused asserts that a start failed before the claim: the card stays in
// todo with no claim, no evidence ref, worktree or task branch.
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
			// The server policy decides the branch mode; the local value is the other one.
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

func TestRemoteStartBasesAGroupMemberOnTheGroupBranch(t *testing.T) {
	skipOnWindows(t)
	f := newStartBaseFixture(t)
	card := f.todo(t, "start-base-member", "- TASK_GROUP: "+startBaseGroup, "- INTEGRATION_TARGET: v2")
	testassert.Eq(t, taskGroupFrom(card.Text), startBaseGroup, "fixture card group")
	f.start(t, card.TaskID, f.commits["group/"+startBaseGroup])
}

func TestRemoteStartRefusesAMissingStartBranchBeforeTheClaim(t *testing.T) {
	skipOnWindows(t)
	f := newStartBaseFixture(t)
	card := f.todo(t, "start-base-missing", "- INTEGRATION_TARGET: release")
	// ls-remote matches this ref against the pattern by its tail; it is not the branch.
	lifecycleGit(t, f.bare, "update-ref", "refs/heads/shadow/refs/heads/release", f.commits["v2"])
	t.Setenv("KANBAN_LAUNCH_CWD", f.worktree(t, card.TaskID))
	_, err := StartRemote("claude", "tmux", card.TaskID)
	f.refused(t, card.TaskID, err, "release")

	// Once the branch exists on the registered remote, the same card starts.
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
		// The group branch exists on the remote; the member is refused anyway.
		{"group-member", []string{"- TASK_GROUP: " + startBaseGroup, "- INTEGRATION_TARGET: main"}},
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

// newRequestKindFixture gives a claimed card with reviewed fix evidence, and
// switches the client home to another client: the one that notifies is not the
// holder.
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

// countingTransport counts what reaches the server: every call, and the
// creations of requests among them.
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

// The request kind follows the dispatch of a notify: none is a note, and a
// dispatch gives its own kind, also when only the dispatch options imply it.
func TestRemoteNotifyRequestKindFollowsTheDispatch(t *testing.T) {
	f := newRequestKindFixture(t, "notify-request-kind")
	sha := strings.Repeat("a", 40)
	for _, tc := range []struct {
		name         string
		message      string
		options      DispatchOptions
		kind         string
		dispatchKind string
	}{
		{"plain", "The group branch advanced", DispatchOptions{}, api.RequestNote, ""},
		{"fix", "Fix the finding", DispatchOptions{ID: "kind-fix", Kind: "fix", Base: f.reviewed.Commit, EvidenceFile: f.evidence}, api.RequestFix, "fix"},
		{"default kind", "Fix by default", DispatchOptions{ID: "kind-default", Base: f.reviewed.Commit, EvidenceFile: f.evidence}, api.RequestFix, "fix"},
		{"sync", "Sync the branch", DispatchOptions{ID: "kind-sync", Kind: "sync", Base: sha}, api.RequestSync, "sync"},
	} {
		request, err := NotifyRemote(f.task, tc.message, "", "", true, 120, tc.options)
		if err != nil || request.Kind != tc.kind {
			t.Errorf("%s: %+v %v", tc.name, request, err)
			continue
		}
		testassert.CheckFalse(t, tc.dispatchKind == "" && request.Dispatch != nil || tc.dispatchKind != "" && (request.Dispatch == nil || request.Dispatch.Kind != tc.dispatchKind), "%s: dispatch %+v", tc.name, request.Dispatch)
	}
}

// A non-holder dispatch prepare proposes the dispatch under the request kind of
// the same name.
func TestRemoteDispatchProposalKindEqualsTheDispatchKind(t *testing.T) {
	f := newRequestKindFixture(t, "proposal-request-kind")
	var fix board.DispatchEvidence
	data, err := os.ReadFile(f.evidence)
	testassert.False(t, err != nil || json.Unmarshal(data, &fix) != nil, "evidence: %v", err)
	for _, tc := range []struct {
		kind, base string
		evidence   board.DispatchEvidence
	}{
		{"fix", f.reviewed.Commit, fix},
		{"sync", strings.Repeat("a", 40), board.DispatchEvidence{}},
	} {
		input := board.DispatchInput{ID: "proposal-" + tc.kind, TaskID: f.task, Kind: tc.kind, Base: tc.base, Message: "Propose " + tc.kind, Evidence: tc.evidence}
		raw := testkit.MarshalJSON(t, input)
		path := filepath.Join(t.TempDir(), "intent.json")
		testassert.NoErr(t, os.WriteFile(path, raw, 0o600))
		code, out := captureStdout(t, func() int { return RunDispatchRemote([]string{"prepare", path}) })
		var request api.CollabRequest
		testassert.CheckFalse(t, code != 0 || json.Unmarshal(out, &request) != nil || request.Kind != tc.kind || request.Dispatch == nil || request.Dispatch.Kind != tc.kind, "%s: exit %d %s", tc.kind, code, out)
	}
}

// A message the server would refuse is refused before any request exists, so a
// refusal of the older server can only mean the kind.
func TestRemoteNotifyChecksTheMessageBeforeSending(t *testing.T) {
	f := newRequestKindFixture(t, "notify-message-check")
	_, creating := countServerCalls(t)
	for name, message := range map[string]string{"blank": " \t\n ", "long": strings.Repeat("a", api.MaxRequestMessage+1)} {
		testassert.CheckErr(t, testassert.ErrOf(NotifyRemote(f.task, message, "", "", true, 120, DispatchOptions{})), "%s message was sent", name)
	}
	for _, kind := range []string{"sync", "wrap-up"} {
		options := DispatchOptions{ID: "blank-" + kind, Kind: kind, Base: strings.Repeat("a", 40)}
		testassert.CheckErr(t, testassert.ErrOf(NotifyRemote(f.task, "   ", "", "", true, 120, options)), "blank %s proposal was sent", kind)
	}
	if requests := f.requests(t); len(requests) != 0 || creating.Load() != 0 {
		t.Fatalf("refused messages reached the server: %d creations, requests %+v", creating.Load(), requests)
	}
	// A dispatch kind that is not fix, sync or wrap-up never becomes a request kind.
	if _, err := NotifyRemote(f.task, "Stop", "", "", true, 120, DispatchOptions{ID: "kind-stop", Kind: "stop", Base: strings.Repeat("a", 40)}); !api.IsCode(err, api.CodeInvalidRequest) || creating.Load() != 0 {
		t.Fatalf("a stop dispatch: %v (%d creations)", err, creating.Load())
	}
	testassert.NoErr(t, testassert.ErrOf(NotifyRemote(f.task, strings.Repeat("a", api.MaxRequestMessage), "", "", true, 120, DispatchOptions{})), "a message at the bound")
}

// A blank or oversized intent message is refused by a non-holder prepare
// before the request is created.
func TestRemoteDispatchProposalChecksTheMessageBeforeSending(t *testing.T) {
	f := newRequestKindFixture(t, "proposal-message-check")
	_, creating := countServerCalls(t)
	for name, message := range map[string]string{"blank": "  ", "long": strings.Repeat("a", api.MaxRequestMessage+1)} {
		raw := testkit.MarshalJSON(t, board.DispatchInput{ID: "proposal-" + name, TaskID: f.task, Kind: "sync", Base: strings.Repeat("a", 40), Message: message})
		path := filepath.Join(t.TempDir(), "intent.json")
		testassert.NoErr(t, os.WriteFile(path, raw, 0o600))
		code, _ := captureStdout(t, func() int { return RunDispatchRemote([]string{"prepare", path}) })
		testassert.CheckFalse(t, code == 0, "%s message was proposed", name)
	}
	raw := testkit.MarshalJSON(t, board.DispatchInput{ID: "proposal-stop", TaskID: f.task, Kind: "stop", Base: strings.Repeat("a", 40), Message: "Stop"})
	path := filepath.Join(t.TempDir(), "intent.json")
	testassert.NoErr(t, os.WriteFile(path, raw, 0o600))
	if code, _ := captureStdout(t, func() int { return RunDispatchRemote([]string{"prepare", path}) }); code == 0 {
		t.Error("a stop dispatch was proposed")
	}
	if requests := f.requests(t); len(requests) != 0 || creating.Load() != 0 {
		t.Fatalf("refused proposals reached the server: %d creations, requests %+v", creating.Load(), requests)
	}
}

// kander request takes the note kind and never takes wrap-up, which has no
// meaning without the dispatch evidence of notify.
func TestRequestCommandCreatesNotesAndRefusesWrapUp(t *testing.T) {
	f := newRequestKindFixture(t, "request-command-kinds")
	all, _ := countServerCalls(t)
	testassert.Eq(t, runRequest([]string{f.task, "note", "the", "group", "advanced"}), 0, "request note: exit")
	requests := f.requests(t)
	testassert.False(t, len(requests) != 1 || requests[0].Kind != api.RequestNote || requests[0].Message != "the group advanced" || requests[0].Dispatch != nil, "note request: %+v", requests)
	// None of the refused forms contacts the server.
	before := all.Load()
	testassert.Eq(t, runRequest([]string{f.task, "wrap-up", "finish"}), 2, "request wrap-up: exit")
	for _, message := range [][]string{{" ", "\t"}, {strings.Repeat("a", api.MaxRequestMessage+1)}} {
		code := runRequest(append([]string{f.task, "note"}, message...))
		testassert.False(t, code != 1, "request note %q: exit %d, want a local failure", message, code)
	}
	testassert.Eq(t, all.Load(), before, "a refused request form contacted the server %d times", all.Load()-before)
	if requests := f.requests(t); len(requests) != 1 {
		t.Fatalf("a refused request was sent: %+v", requests)
	}
}

// request list and request show print the kinds as stored, wrap-up included.
func TestRequestCommandPrintsNoteAndWrapUpKinds(t *testing.T) {
	f := newRequestKindFixture(t, "request-command-output")
	testassert.Eq(t, runRequest([]string{f.task, "note", "status", "only"}), 0, "request note: exit")
	// The server does not check wrap-up evidence when a proposal is created, so a minimal
	// wrap-up binding gives a stored wrap-up request.
	card, err := f.session.Project.Show(t.Context(), f.task)
	testassert.NoErr(t, err)
	input := board.DispatchInput{ID: "output-wrap-up", TaskID: f.task, Kind: "wrap-up", Base: strings.Repeat("a", 40), Message: "Deliver it", Evidence: board.DispatchEvidence{WrapUp: &board.DispatchWrapUpBinding{}}}
	testassert.NoErr(t, testassert.ErrOf(f.session.Project.CreateRequest(t.Context(), "output-wrap-up", f.task, api.NewCollabRequest{Kind: api.RequestWrapUp, Message: input.Message, Dispatch: &input, CardRevision: card.Revision, TargetGeneration: card.Claim.Generation})))
	stored := f.requests(t)
	wantKinds := map[string]string{}
	for _, r := range stored {
		wantKinds[r.ID] = r.Kind
	}
	testassert.False(t, len(stored) != 2 || len(wantKinds) != 2, "stored requests: %+v", stored)
	code, list := captureStdout(t, func() int { return runRequest([]string{"list", f.task}) })
	listed := map[string]string{}
	for _, line := range strings.Split(string(list), "\n") {
		if fields := strings.Fields(line); len(fields) > 1 {
			listed[fields[0]] = fields[1]
		}
	}
	testassert.False(t, code != 0 || !maps.Equal(listed, wantKinds), "request list: exit %d, kinds %v, want %v\n%s", code, listed, wantKinds, list)
	seen := map[string]bool{}
	for _, r := range stored {
		code, out := captureStdout(t, func() int { return runRequest([]string{"show", f.task, r.ID, "--json"}) })
		var shown api.CollabRequest
		testassert.False(t, code != 0 || json.Unmarshal(out, &shown) != nil || shown.Kind != r.Kind, "request show of %s: exit %d %s", r.Kind, code, out)
		seen[shown.Kind] = true
	}
	testassert.False(t, !seen[api.RequestNote] || !seen[api.RequestWrapUp], "kinds shown: %v", seen)
}

// A resume of a task whose executor is not stopped turns into a notify; the
// request kind follows the dispatch options of the resume.
func TestRemoteResumeThatBecomesANotifyKeepsTheRequestKind(t *testing.T) {
	f := newRequestKindFixture(t, "resume-request-kind")
	for _, tc := range []struct {
		name string
		args []string
		kind string
	}{
		{"plain", []string{"--message", "Continue with the group branch"}, api.RequestNote},
		{"sync", []string{"--message", "Sync the branch", "--dispatch-id", "resume-sync", "--kind", "sync", "--base", strings.Repeat("a", 40)}, api.RequestSync},
	} {
		code, out := captureStdout(t, func() int { return RunResumeRemote(append(tc.args, f.task)) })
		var request api.CollabRequest
		testassert.CheckFalse(t, code != 0 || json.Unmarshal(out, &request) != nil || request.Kind != tc.kind, "%s: exit %d %s", tc.name, code, out)
	}
}

// Lose the first committed response and block both HTTP retries and inspection
// until the command returns. The next command must recover the same proposal.
type lostProposalTransport struct {
	next         http.RoundTripper
	disconnected bool
	posts        int
}

func (l *lostProposalTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if l.disconnected {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, io.ErrUnexpectedEOF
	}
	resp, err := l.next.RoundTrip(r)
	if err == nil && r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/requests") {
		l.posts++
		if l.posts == 1 {
			l.disconnected = true
			_ = resp.Body.Close()
			return nil, io.ErrUnexpectedEOF
		}
	}
	return resp, err
}

func TestRemoteDispatchProposalRecoversLostResponse(t *testing.T) {
	for _, id := range []string{"explicit-id", ""} {
		t.Run("id="+id, func(t *testing.T) {
			f := newRequestKindFixture(t, "proposal-retry")
			input := board.DispatchInput{ID: id, TaskID: f.task, Kind: "sync", Base: strings.Repeat("a", 40), Message: "Sync branch"}
			raw := testkit.MarshalJSON(t, input)
			path := filepath.Join(t.TempDir(), "intent.json")
			testassert.NoErr(t, os.WriteFile(path, raw, 0o600))
			lost := &lostProposalTransport{next: http.DefaultTransport}
			http.DefaultTransport = lost
			t.Cleanup(func() { http.DefaultTransport = lost.next })
			prepare := func() int { return RunDispatchRemote([]string{"prepare", path}) }
			if code, _ := captureStdout(t, prepare); code == 0 || !lost.disconnected {
				t.Fatal("expected lost proposal response")
			}
			lost.disconnected = false
			code, out := captureStdout(t, prepare)
			var recovered api.CollabRequest
			testassert.False(t, code != 0 || json.Unmarshal(out, &recovered) != nil || recovered.Dispatch == nil, "retry: exit=%d output=%s", code, out)
			key := fmt.Sprintf("dispatch-proposal-%x", sha256.Sum256([]byte(f.task+"\x00"+recovered.Dispatch.ID)))
			requests := f.requests(t)
			testassert.False(t, lost.posts != 1 || len(requests) != 1 || requests[0].ID != recovered.ID || recovered.ID != api.CollaborationRequestID(key), "posts=%d requests=%+v recovered=%+v", lost.posts, requests, recovered)
		})
	}
}

func TestRemoteDispatchProposalCorrectedEvidenceReusesDispatchID(t *testing.T) {
	f := newRequestKindFixture(t, "proposal-correction")
	var evidence board.DispatchEvidence
	data, err := os.ReadFile(f.evidence)
	testassert.False(t, err != nil || json.Unmarshal(data, &evidence) != nil, "evidence: %v", err)
	input := board.DispatchInput{ID: "fix-first", TaskID: f.task, Kind: "fix", Base: f.reviewed.Commit, Message: "Fix the finding", Evidence: evidence}
	path := filepath.Join(t.TempDir(), "intent.json")
	prepare := func(previous string) int {
		input.Evidence.Fix.Findings[0].PreviousRunID = previous
		raw := testkit.MarshalJSON(t, input)
		testassert.NoErr(t, os.WriteFile(path, raw, 0o600))
		code, _ := captureStdout(t, func() int { return RunDispatchRemote([]string{"prepare", path}) })
		return code
	}
	testassert.False(t, prepare("earlier") == 0 || len(f.requests(t)) != 0, "invalid evidence created a proposal")
	testassert.Eq(t, prepare(""), 0, "corrected proposal refused")
	requests := f.requests(t)
	testassert.False(t, len(requests) != 1 || requests[0].Dispatch == nil || requests[0].Dispatch.ID != input.ID, "unexpected proposals: %+v", requests)
}

func TestRemoteDispatchProposalRecoversAfterOutputFailure(t *testing.T) {
	f := newRequestKindFixture(t, "proposal-output")
	raw := testkit.MarshalJSON(t, board.DispatchInput{TaskID: f.task, Kind: "sync", Base: strings.Repeat("a", 40), Message: "Sync branch"})
	path := filepath.Join(t.TempDir(), "intent.json")
	testassert.NoErr(t, os.WriteFile(path, raw, 0o600))
	prepare := func() int { return RunDispatchRemote([]string{"prepare", path}) }
	// Use a read-only output file: the proposal commits but printing it fails.
	out, err := os.Open(path)
	testassert.NoErr(t, err)
	defer out.Close()
	func() {
		original := os.Stdout
		os.Stdout = out
		defer func() { os.Stdout = original }()
		testassert.NotEq(t, prepare(), 0, "missing output error")
	}()
	first := f.requests(t)
	testassert.Eq(t, len(first), 1, "created")
	code, data := captureStdout(t, prepare)
	var recovered api.CollabRequest
	testassert.False(t, code != 0 || json.Unmarshal(data, &recovered) != nil || recovered.ID != first[0].ID || len(f.requests(t)) != 1, "retry: code=%d request=%s", code, data)
}

// stoppedFirstGeneration starts a card with tmux from a clean g1 worktree and stops its executor.
// It returns the stopped credential and the HEAD of g1.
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

func tmuxLog(t *testing.T) []byte {
	t.Helper()
	data, _ := os.ReadFile(os.Getenv("KANBAN_TMUX_LOG"))
	return data
}

func requestsWithDispatch(t *testing.T, session *remote.Session, task, id string) []api.CollabRequest {
	t.Helper()
	requests, err := session.Project.Requests(t.Context(), task)
	testassert.NoErr(t, err)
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
	testassert.False(t, err != nil && !os.IsNotExist(err), err)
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
	testassert.NoErr(t, err)
	logBefore := tmuxLog(t)
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{task.TaskID, "--kind", "sync", "--base", other, "--message", "Sync to the group branch"})
	})
	testassert.NotEq(t, code, 0, "resume exit 0\nstdout=%s\nstderr=%s", stdout, stderr)
	testassert.False(t, !strings.Contains(stderr, config.Text("remote.native_base_not_worktree_head", head, other)) || !strings.Contains(stderr, head) || !strings.Contains(stderr, other), "stderr does not name both commits: %s", stderr)
	testassert.NotContains(t, stderr, config.Text("remote.continuation_recovery_required"), "stderr reports the continuation transfer")
	after, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	testassert.False(t, after.Revision != before.Revision || after.Claim == nil || after.Claim.Generation != old.Generation || after.Claim.ExecutionID != old.ExecutionID, "card changed: before revision %d, after %+v", before.Revision, after)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(taskWorktreePath(t, task.TaskID, "g2")))), "g2 worktree")
	root, err := session.LocalDataRoot()
	testassert.NoErr(t, err)
	for _, dir := range []string{"continuations", "continuation-intents"} {
		n := filesBelow(t, filepath.Join(root, dir, task.TaskID))
		testassert.False(t, n != 0, "%s has %d files", dir, n)
	}
	testassert.True(t, bytes.Equal(logBefore, tmuxLog(t)), "the refused resume launched an agent")
}

// The same continuation with the stopped worktree's HEAD as base hands over and queues the sync
// proposal for the new generation.
func TestNativeResumeWithStoppedWorktreeHeadQueuesProposalForNewGeneration(t *testing.T) {
	skipOnWindows(t)
	session, task, old, head := stoppedFirstGeneration(t, "native-base-head")
	testassert.Eq(t, RunResumeRemote([]string{task.TaskID, "--kind", "sync", "--base", head, "--message", "Sync from the worktree head"}), 0, "resume exit")
	card, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	testassert.False(t, card.Claim == nil || card.Claim.Generation != old.Generation+1, "claim: %+v", card.Claim)
	requests, err := session.Project.Requests(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	var queued []api.CollabRequest
	for _, request := range requests {
		if request.Dispatch != nil && request.TargetGeneration == card.Claim.Generation {
			queued = append(queued, request)
		}
	}
	testassert.False(t, len(queued) != 1 || queued[0].Dispatch.Base != head || queued[0].Kind != api.RequestSync, "requests: %+v", requests)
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
			testassert.NoErr(t, err)
			t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g2"))
			logBefore := tmuxLog(t)
			args := append([]string{task.TaskID}, tc.extra...)
			args = append(args, "--kind", "sync", "--base", head, "--dispatch-id", id, "--message", message)
			code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
			testassert.NotEq(t, code, 0, "resume exit 0\nstdout=%s\nstderr=%s", stdout, stderr)
			testassert.Contains(t, stderr, config.Text("remote.dispatch_proposal_superseded_by_handoff", id, proposal.TargetGeneration), "stderr")
			card, err := session.Project.Show(t.Context(), task.TaskID)
			testassert.NoErr(t, err)
			testassert.False(t, card.Claim == nil || card.Claim.Generation != old.Generation, "claim: %+v", card.Claim)
			testassert.True(t, bytes.Equal(logBefore, tmuxLog(t)), "the refused resume launched an agent")
		})
	}
}

// A native continuation succeeded with dispatch ID X; its successor stops too. Continuing again
// with X is refused: the handoff would supersede the proposal X names.
func TestNativeResumeAgainWithSameDispatchIDIsRefused(t *testing.T) {
	skipOnWindows(t)
	session, task, old, _ := stoppedFirstGeneration(t, "native-same-id")
	args := []string{task.TaskID, "--kind", "sync", "--dispatch-id", "native-sync-1", "--message", "Continue the sync"}
	testassert.Eq(t, RunResumeRemote(args), 0, "first continuation exit")
	second := markRemoteExecutorStopped(t, session, task.TaskID)
	testassert.Eq(t, second.Generation, old.Generation+1, "successor")
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g3"))
	logBefore := tmuxLog(t)
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(args) })
	testassert.NotEq(t, code, 0, "second continuation exit 0\nstdout=%s\nstderr=%s", stdout, stderr)
	card, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	testassert.False(t, card.Claim == nil || card.Claim.Generation != second.Generation, "claim: %+v", card.Claim)
	testassert.True(t, bytes.Equal(logBefore, tmuxLog(t)), "the refused continuation launched an agent")
}

// A takeover with a new dispatch ID succeeded; the identical command again replays its receipt
// and the one proposal of the new generation.
func TestTakeoverRetryWithNewDispatchIDReplays(t *testing.T) {
	skipOnWindows(t)
	session, task, old, head := stoppedFirstGeneration(t, "takeover-retry-id")
	const id = "takeover-sync-1"
	args := []string{task.TaskID, "--agent", "claude", "--decision", "test-takeover", "--kind", "sync", "--base", head, "--dispatch-id", id, "--message", "Take over and sync"}
	testassert.Eq(t, RunResumeRemote(args), 0, "takeover exit")
	logBefore := tmuxLog(t)
	testassert.Eq(t, RunResumeRemote(args), 0, "retry exit")
	testassert.True(t, bytes.Equal(logBefore, tmuxLog(t)), "the retry launched an agent")
	requests := requestsWithDispatch(t, session, task.TaskID, id)
	testassert.False(t, len(requests) != 1 || requests[0].TargetGeneration != old.Generation+1, "requests of %s: %+v", id, requests)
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
	testassert.NotEq(t, code, 0, "resume exit 0\nstdout=%s\nstderr=%s", stdout, stderr)
	testassert.
		// The unresolved report may name the request; it must not print the request object as queued.
		False(t, strings.Contains(stdout, `"id":"`+stale.ID+`"`) || strings.Contains(stdout, `"target_generation"`), "stdout prints the stale request: %s", stdout)
}

// Denied events must return before even the in-memory value or the file
// changes. A zero ActionJournal has no writer, so a write also panics.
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
	opts := DispatchOptions{Decision: "native-resume:parent", ID: "round"}
	input := takeoverInput("task", "", "resume", nil, opts, true)
	data, err := json.Marshal(nativeResumeIntent{Input: input, Options: opts, NewRound: true})
	testassert.NoErr(t, err)
	command := remote.LocalAction{ExecutionID: "parent", Phase: "pending", Result: data}
	result := StartResult{TaskID: "task", executionID: "new"}
	child := remote.LocalAction{TaskID: "task", ExecutionID: "new", Phase: "complete"}
	check := func() error {
		_, err := completedResumeChild(stubReceiptReader{child, true}, &command, input, opts, true, result)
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
	opts.ID = "another-round"
	testassert.Err(t, check(), "accepted a different round")
}

func TestResumeRequiresStopAndCurrentRound(t *testing.T) {
	testassert.False(t, sameResumeExecution(&api.ClaimView{ExecutionID: "e", Generation: 2}, remote.Credential{ExecutionID: "e", Generation: 1}), "accepted a credential from an earlier generation")
	for _, status := range []string{"alive", "unknown", ""} {
		obs := localObservation{Presence: api.AgentObservation{Status: status}}
		testassert.False(t, refuseUnprovenStop("task", obs, false) == nil || resumeAllows(clientresume.Release{Found: true, Stopped: status == "stopped"}), "%s authorized restart or release", status)
	}
	obs := localObservation{Presence: api.AgentObservation{Status: "stopped"}, ReceiptProof: true}
	testassert.False(t, refuseUnprovenStop("task", obs, true) == nil || refuseUnprovenStop("task", obs, false) != nil, "incorrect receipt-only stop proof")
	testassert.NotNil(t, checkResumeRequest(api.CollabRequest{Status: api.RequestOpen, TargetGeneration: 2}, 3), "accepted an earlier generation")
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
