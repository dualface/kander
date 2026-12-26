//go:build unix

package review

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

type remoteWorld struct {
	h       *reviewHarness
	session *remote.Session
	task    string
	writes  *writeRecorder
}

type writeRecorder struct {
	mu    sync.Mutex
	calls []string
}

func (r *writeRecorder) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet {
			r.mu.Lock()
			r.calls = append(r.calls, req.Method+" "+req.URL.Path)
			r.mu.Unlock()
		}
		next.ServeHTTP(w, req)
	})
}

func (r *writeRecorder) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	calls := r.calls
	r.calls = nil
	return calls
}

func newRemoteWorld(t *testing.T) *remoteWorld {
	t.Helper()
	h := newCodexHarness(t)
	t.Chdir(h.repo)
	useServer(t)
	t.Setenv(board.EnvBoardDir, filepath.Join(h.root, "forbidden-board"))
	t.Setenv(remote.EnvClientHome, filepath.Join(h.root, "client"))
	srv, err := server.Open(server.Options{DataDir: filepath.Join(h.root, "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = srv.Close() })
	writes := &writeRecorder{}
	httpServer := httptest.NewServer(writes.wrap(srv.Handler()))
	t.Cleanup(httpServer.Close)
	var cfg map[string]any
	configPath := os.Getenv(config.EnvConfig)
	testassert.NoErr(t, json.Unmarshal([]byte(readFile(t, configPath)), &cfg))
	cfg["server"] = map[string]string{"url": httpServer.URL}
	cfg["project"] = map[string]string{"name": "no-delivery"}
	data := testkit.MarshalJSON(t, cfg)
	testassert.NoErr(t, os.WriteFile(configPath, data, 0600))
	effective, err := config.Load(false)
	testassert.NoErr(t, err)

	session, err := remote.Open(t.Context(), effective, h.root)
	testassert.NoErr(t, err)
	task, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "no-delivery", Title: "No delivery", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	testassert.NoErr(t, testassert.ErrOf(session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)))
	testassert.NoErr(t, testassert.ErrOf(session.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)))
	grant, err := session.Project.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: session.Client.ClientID(), ExecutionID: "no-delivery-execution", Owner: "codex"})
	testassert.NoErr(t, err)
	credential := remote.Credential{ServerURL: session.ServerURL, ClientID: session.Client.ClientID(), ProjectID: session.Info.ID, TaskID: task.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token, RenewedAt: grant.Claim.RenewedAt, TTL: grant.TTL, RenewInterval: grant.RenewInterval}
	testassert.NoErr(t, session.SaveCredential(credential))
	return &remoteWorld{h: h, session: session, task: task.TaskID, writes: writes}
}

func (w *remoteWorld) batch(id, previous, base, target string) board.ReviewPlanBatch {
	return board.ReviewPlanBatch{BatchID: id, PreviousBatchID: previous, TaskIDs: []string{w.task}, Base: base, TargetCommit: target, Requirements: noDeliveryNA}
}

func (w *remoteWorld) plan(t *testing.T, sealed bool, batches ...board.ReviewPlanBatch) {
	t.Helper()
	p := board.ReviewPlan{Schema: 1, Sealed: sealed, PlanID: "plan", Author: "owner", Basis: "the card has no delivery commit", CWD: w.h.repo, ReportLanguage: "en", TaskIDs: []string{w.task}, Batches: batches}
	commandOK(t, "plan", w.h.repo, dispositionJSON(t, w.h, "plan", p))
}

func (w *remoteWorld) view(t *testing.T, batch string) board.ReviewBatchView {
	t.Helper()
	v, err := remoteBatchView(t.Context(), w.session, batch)
	testassert.NoErr(t, err)
	return v
}

func (w *remoteWorld) closeRequest(t *testing.T, batch string) (board.ReviewCloseRequest, string) {
	t.Helper()
	commandOK(t, "aggregate", w.h.repo, batch)
	v := w.view(t, batch)
	r := board.ReviewCloseRequest{BatchID: batch, ExpectedRevision: v.Batch.Revision, ViewHash: board.ReviewViewDigest(v), Author: "owner", Roles: map[string]board.ReviewRoleConclusion{}}
	return r, dispositionJSON(t, w.h, "close-"+batch, r)
}

func (w *remoteWorld) progress(t *testing.T) board.ReviewProgress {
	t.Helper()
	raw, err := w.session.Project.ReviewProgress(t.Context(), w.task)
	testassert.NoErr(t, err)
	progress := testkit.UnmarshalJSON[board.ReviewProgress](t, raw)
	return progress
}

func (w *remoteWorld) resource(t *testing.T, kind, id string, value any) {
	t.Helper()
	testassert.NoErr(t, readRemoteResource(t.Context(), w.session, kind, id, value))
}

func TestRemoteNoDeliveryBatchClosesAfterHeadMovedOnAndWorktreeIsDirty(t *testing.T) {
	w := newRemoteWorld(t)
	w.plan(t, true, w.batch("batch", "", w.h.head, w.h.head))
	later := commitFile(t, w.h.repo, "later.txt", "another card's delivery\n", "later delivery")
	testassert.NoErr(t, os.WriteFile(filepath.Join(w.h.repo, "uncommitted"), []byte("user change"), 0o600))
	_, file := w.closeRequest(t, "batch")
	c := closureOf(t, commandOK(t, "close", w.h.repo, file))
	testassert.False(t, !c.Git.NoDelivery || c.Git.ObservedHead != later || c.Git.Head != w.h.head || c.TargetCommit != w.h.head, "closure evidence: %+v", c.Git)
	testassert.True(t, strings.HasPrefix(c.Git.CWD, "project:"), "the server stored the client path: %q", c.Git.CWD)
	got := w.progress(t)
	testassert.False(t, got.Status != "closed", "progress: %+v", got)

	code, out, stderr := captureRun(t, []string{"progress", w.h.repo, w.task, "--json"})
	var printed board.ReviewProgress
	err := json.Unmarshal([]byte(out), &printed)
	testassert.False(t, code != 0 || stderr != "" || err != nil || printed.Status != "closed" || strings.Count(out, "\n") != 1, "progress --json: %d %q %q %v", code, out, stderr, err)

	code, out, stderr = captureRun(t, []string{"progress", w.h.repo, "20260101-no-such-task", "--json"})
	testassert.False(t, code == 0 || out != "" || !strings.Contains(stderr, `{"error":{"code":`) || strings.Count(stderr, "\n") != 1, "missing card --json: %d %q %q", code, out, stderr)
}

func TestRemoteNoDeliveryBatchRefusesATargetOutsideHeadHistory(t *testing.T) {
	w := newRemoteWorld(t)
	side := commitFile(t, w.h.repo, "side.txt", "side\n", "side")
	w.plan(t, true, w.batch("batch", "", side, side))
	_, file := w.closeRequest(t, "batch")
	gitRepo(t, w.h.repo, "reset", "-q", "--hard", w.h.base)
	code, _, stderr := captureRun(t, []string{"close", w.h.repo, file})
	testassert.False(t, code == 0 || !strings.Contains(stderr, side) || !strings.Contains(stderr, w.h.base), "accepted: %d %s", code, stderr)
	got := w.progress(t)
	testassert.False(t, got.Status == "closed", "the refused close left the batch closed: %+v", got)
	gitRepo(t, w.h.repo, "reset", "-q", "--hard", side)
	commandOK(t, "close", w.h.repo, file)
}

func TestRemoteBatchWithADeliveryKeepsTheStrictClosureChecks(t *testing.T) {
	w := newRemoteWorld(t)
	w.plan(t, true, w.batch("batch", "", w.h.base, w.h.head))
	_, file := w.closeRequest(t, "batch")
	commitFile(t, w.h.repo, "later.txt", "later\n", "later")
	code, _, stderr := captureRun(t, []string{"close", w.h.repo, file})
	testassert.False(t, code == 0 || !strings.Contains(stderr, "clean worktree"), "moved HEAD accepted: %d %s", code, stderr)
	gitRepo(t, w.h.repo, "reset", "-q", "--hard", w.h.head)
	c := closureOf(t, commandOK(t, "close", w.h.repo, file))
	testassert.False(t, c.Git.NoDelivery || c.Git.ObservedHead != "", "a batch with a delivery carries the marker: %+v", c.Git)
}

func TestServerRefusesANoDeliveryMarkerOnABatchWithADelivery(t *testing.T) {
	w := newRemoteWorld(t)
	w.plan(t, true, w.batch("batch", "", w.h.base, w.h.head))
	r, _ := w.closeRequest(t, "batch")
	v := w.view(t, "batch")
	edges, _, err := board.ReviewClosureEdges(v, r)
	testassert.NoErr(t, err)
	evidence := board.ReviewGitEvidence{CWD: w.h.repo, Head: w.h.head, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges, NoDelivery: true, ObservedHead: w.h.head}
	for name, change := range map[string]func(*board.ReviewGitEvidence){
		"marker on a batch with a delivery": func(*board.ReviewGitEvidence) {},
		"observed head without marker":      func(e *board.ReviewGitEvidence) { e.NoDelivery = false },
	} {
		forged := evidence
		change(&forged)
		payload := map[string]any{"request": r, "evidence": forged}
		proof, err := w.session.ReviewAuthority(t.Context(), "review-close:"+r.BatchID, payload, v.Batch.TaskIDs)
		testassert.NoErr(t, err)
		testassert.Err(t, testassert.ErrOf(w.session.Project.ReviewClose(t.Context(), client.NewKey(), payload, proof)), "%s: the server accepted the closure", name)
		got := w.progress(t)
		testassert.False(t, got.Status == "closed", "%s: the refused closure was written: %+v", name, got)
	}

	commandOK(t, "close", w.h.repo, dispositionJSON(t, w.h, "close", r))
}

func (w *remoteWorld) retarget(t *testing.T, batch string, r board.ReviewBatchRetarget) string {
	t.Helper()
	var plan board.ReviewPlan
	w.resource(t, "plans", "plan", &plan)
	x := board.ReviewPlanExtension{PlanID: "plan", ExpectedRevision: plan.Revision, Author: "owner", Basis: "the target was wrong", RetargetBatches: map[string]board.ReviewBatchRetarget{batch: r}}
	return dispositionJSON(t, w.h, "retarget-"+batch, x)
}

func TestRemoteRetargetCorrectsAnUnrunBatchThroughTheServer(t *testing.T) {
	w := newRemoteWorld(t)
	next := commitFile(t, w.h.repo, "next.txt", "next\n", "next")
	w.plan(t, true, w.batch("batch", "", w.h.base, w.h.base))
	commandOK(t, "aggregate", w.h.repo, "batch")
	var before board.ReviewPlan
	var batchBefore board.ReviewBatch
	w.resource(t, "plans", "plan", &before)
	w.resource(t, "batches", "batch", &batchBefore)
	viewBefore := w.view(t, "batch")

	file := w.retarget(t, "batch", board.ReviewBatchRetarget{PreviousBase: w.h.base, PreviousTarget: w.h.base, Base: w.h.head, Target: next})
	commandOK(t, "extend-plan", w.h.repo, file)

	var after board.ReviewPlan
	var batchAfter board.ReviewBatch
	w.resource(t, "plans", "plan", &after)
	w.resource(t, "batches", "batch", &batchAfter)
	testassert.False(t, after.Revision != before.Revision+1 || batchAfter.Revision != batchBefore.Revision+1 || !after.Sealed, "revisions: plan %d to %d, batch %d to %d, sealed %v", before.Revision, after.Revision, batchBefore.Revision, batchAfter.Revision, after.Sealed)
	got := after.Batches[0]
	testassert.False(t, got.Base != w.h.head || got.TargetCommit != next || batchAfter.Base != w.h.head || batchAfter.TargetCommit != next, "plan %+v, batch %+v", got, batchAfter)

	viewAfter := w.view(t, "batch")
	testassert.False(t, board.ReviewViewDigest(viewAfter) == board.ReviewViewDigest(viewBefore) || viewAfter.Batch.TargetCommit != next, "the aggregate view kept the old target: %+v", viewAfter.Batch)
	stale := board.ReviewCloseRequest{BatchID: "batch", ExpectedRevision: viewBefore.Batch.Revision, ViewHash: board.ReviewViewDigest(viewBefore), Author: "owner", Roles: map[string]board.ReviewRoleConclusion{}}
	code, _, _ := captureRun(t, []string{"close", w.h.repo, dispositionJSON(t, w.h, "stale-close", stale)})
	testassert.NotEq(t, code, 0, "the old view hash closed the batch")
	_, fresh := w.closeRequest(t, "batch")
	commandOK(t, "close", w.h.repo, fresh)
}

func TestRemoteRetargetRefusalsWriteNothing(t *testing.T) {
	w := newRemoteWorld(t)
	next := commitFile(t, w.h.repo, "next.txt", "next\n", "next")
	w.plan(t, false, w.batch("one", "", w.h.base, w.h.head), w.batch("two", "one", w.h.head, next))
	var before board.ReviewPlan
	w.resource(t, "plans", "plan", &before)
	cases := map[string]struct {
		batch string
		r     board.ReviewBatchRetarget
	}{
		"stale previous values":        {"one", board.ReviewBatchRetarget{PreviousBase: w.h.head, PreviousTarget: w.h.head, Base: w.h.base, Target: w.h.head}},
		"base is not the predecessor":  {"two", board.ReviewBatchRetarget{PreviousBase: w.h.head, PreviousTarget: next, Base: w.h.base, Target: next}},
		"target with a successor":      {"one", board.ReviewBatchRetarget{PreviousBase: w.h.base, PreviousTarget: w.h.head, Base: w.h.base, Target: next}},
		"git ancestry of the new edge": {"two", board.ReviewBatchRetarget{PreviousBase: w.h.head, PreviousTarget: next, Base: w.h.head, Target: w.h.base}},
	}
	for name, c := range cases {
		code, _, _ := captureRun(t, []string{"extend-plan", w.h.repo, w.retarget(t, c.batch, c.r)})
		testassert.NotEq(t, code, 0, "%s: accepted", name)
		var after board.ReviewPlan
		w.resource(t, "plans", "plan", &after)
		testassert.Eq(t, after.Revision, before.Revision, "%s: the refused request wrote the plan", name)
	}

	gitRepo(t, w.h.repo, "reset", "-q", "--hard", w.h.head)
	_, file := w.closeRequest(t, "one")
	commandOK(t, "close", w.h.repo, file)
	code, _, _ := captureRun(t, []string{"extend-plan", w.h.repo, w.retarget(t, "one", board.ReviewBatchRetarget{PreviousBase: w.h.base, PreviousTarget: w.h.head, Base: w.h.head, Target: w.h.head})})
	testassert.NotEq(t, code, 0, "a closed batch was retargeted")
}

const (
	resolveStray = "stray-b2"
	resolveRun   = "stray-run"
	resolveCover = "b3"
)

type resolveWorld struct {
	h           *reviewHarness
	root, id    string
	strayBase   string
	strayTarget string
	cover       string
	side        string
	later       string
}

func resolveFinding() board.ReviewFindings {
	return board.ReviewFindings{Findings: []board.ReviewFinding{{ID: "PMQA-001", Tier: "medium", Text: "stale document", Evidence: "docs/x.md:1"}}, NonBlocking: []board.ReviewFinding{}}
}

func publishResolveRun(t *testing.T, root string, in board.ReviewInput, requirements map[string]string, f board.ReviewFindings) board.ReviewRun {
	t.Helper()
	originals := map[string][]byte{"task-context.md": []byte("task\n"), "review-context.md": []byte("context\n")}
	run, _, err := boardtest.PrepareReviewRun(root, in, requirements, nil, originals, "test")
	testassert.NoErr(t, err)
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	report, err := json.Marshal(f)
	testassert.NoErr(t, err)
	run, err = boardtest.FinalizeReviewRun(root, run, []byte("```kander-findings\n"+string(report)+"\n```\n"))
	testassert.NoErr(t, err)
	_, failures, err := boardtest.PublishReviewRun(root, run.RunID)
	testassert.False(t, err != nil || len(failures) > 0, "publish: %v %v", failures, err)
	return run
}

func closeResolveBatch(t *testing.T, root, batch string, roles map[string]board.ReviewRoleConclusion, cwd string) {
	t.Helper()
	v, err := boardtest.ReadReviewBatchView(root, batch)
	testassert.NoErr(t, err)
	r := board.ReviewCloseRequest{BatchID: batch, ExpectedRevision: v.Batch.Revision, ViewHash: board.ReviewViewDigest(v), Author: "owner", Roles: roles}
	edges, _, err := board.ReviewClosureEdges(v, r)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(boardtest.CloseReviewBatch(root, r, board.ReviewGitEvidence{CWD: cwd, Head: v.Batch.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges})))
}

func newResolveWorld(t *testing.T, strayBase func(*resolveWorld) string, strayTarget func(*resolveWorld) string) *resolveWorld {
	t.Helper()
	h, root, _ := archiveHarness(t)
	w := &resolveWorld{h: h, root: root, id: "20260907-archive-test-task"}
	w.side = commitFile(t, h.repo, "side.txt", "side\n", "side")
	gitRepo(t, h.repo, "reset", "-q", "--hard", h.head)
	w.strayTarget = commitFile(t, h.repo, "c.txt", "c\n", "stray target")
	w.cover = commitFile(t, h.repo, "d.txt", "d\n", "fix")
	w.later = commitFile(t, h.repo, "e.txt", "e\n", "later")
	gitRepo(t, h.repo, "reset", "-q", "--hard", w.cover)
	w.strayBase = h.head
	repo := h.repoReal
	notApplicable := map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}
	required := map[string]string{"PMQA": "required", "Security": "N/A: fixture"}
	p := board.ReviewPlan{Schema: 1, PlanID: "stray-plan", Author: "owner", Basis: "fixture", CWD: repo, ReportLanguage: "zh-CN", TaskIDs: []string{w.id}, Batches: []board.ReviewPlanBatch{{BatchID: "b1", TaskIDs: []string{w.id}, Base: h.base, TargetCommit: h.head, Requirements: notApplicable}}}
	commandOK(t, "plan", h.repo, dispositionJSON(t, h, "plan", p))
	closeResolveBatch(t, root, "b1", map[string]board.ReviewRoleConclusion{}, repo)
	input := func(run, batch, base, commit string) board.ReviewInput {
		return board.ReviewInput{RunID: run, BatchID: batch, TaskIDs: []string{w.id}, Role: "PMQA", Reviewer: "codex", Model: "model", Effort: "high", CWD: repo, Base: base, Commit: commit, ReportLanguage: "zh-CN"}
	}
	var savedPointer []byte
	testassert.NoErr(t, boardtest.Write(root, func(tx *board.Tx) error {
		b, ok, err := tx.ReadGroupDocument("00000000-review-archive-group", "task-plans/"+w.id+".json")
		if err != nil {
			return err
		}
		if ok {
			savedPointer = b
			_, err = tx.DeleteGroupDocument("00000000-review-archive-group", "task-plans/"+w.id+".json")
		}
		return err
	}))
	publishResolveRun(t, root, input(resolveRun, resolveStray, strayBase(w), strayTarget(w)), required, resolveFinding())
	testassert.NoErr(t, boardtest.Write(root, func(tx *board.Tx) error {
		return tx.PutGroupDocument("00000000-review-archive-group", "task-plans/"+w.id+".json", savedPointer)
	}))
	b3 := board.ReviewPlanBatch{BatchID: resolveCover, PreviousBatchID: "b1", TaskIDs: []string{w.id}, Base: h.head, TargetCommit: w.cover, Requirements: required}
	commandOK(t, "extend-plan", h.repo, dispositionJSON(t, h, "extend", board.ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 1, Batch: &b3, Author: "owner", Basis: "next batch"}))
	run := publishResolveRun(t, root, input("b3-run", resolveCover, h.head, w.cover), nil, board.ReviewFindings{Findings: []board.ReviewFinding{}, NonBlocking: []board.ReviewFinding{}})
	testassert.NoErr(t, boardtest.AssignReviewFindings(root, board.ReviewAssignment{RunID: run.RunID, BatchID: resolveCover, Author: "owner", Basis: "no findings", Items: map[string][]string{}}))
	closeResolveBatch(t, root, resolveCover, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: run.RunID, PassedAt: run.Commit, Basis: "fixture"}}, repo)
	return w
}

func (w *resolveWorld) fixed(fix string) board.ReviewResolvedFinding {
	return board.ReviewResolvedFinding{RunID: resolveRun, FindingID: "PMQA-001", Status: "fixed", Basis: "fixed in the next commit", FixCommit: fix, Verification: "b3 reviewed the fix"}
}

func decided() board.ReviewResolvedFinding {
	return board.ReviewResolvedFinding{RunID: resolveRun, FindingID: "PMQA-001", Status: "rejected", Basis: "user accepted the wording", Decision: "user-1"}
}

func (w *resolveWorld) request(t *testing.T, finding board.ReviewResolvedFinding) string {
	t.Helper()
	p, err := boardtest.ReadReviewPlan(w.root, "stray-plan")
	testassert.NoErr(t, err)
	return dispositionJSON(t, w.h, "resolve", board.ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, Author: "claude", Basis: "b3 reviewed the range", ResolveBatch: &board.ReviewBatchResolutionRequest{BatchID: resolveStray, CoveringBatchID: resolveCover, Findings: []board.ReviewResolvedFinding{finding}}})
}

func (w *resolveWorld) refused(t *testing.T, finding board.ReviewResolvedFinding) {
	t.Helper()
	before, err := boardtest.ReadReviewPlan(w.root, "stray-plan")
	testassert.NoErr(t, err)
	code, _, stderr := captureRun(t, []string{"extend-plan", w.h.repo, w.request(t, finding)})
	testassert.False(t, code == 0 || !strings.Contains(stderr, "Git ancestry"), "accepted: %d %s", code, stderr)
	after, err := boardtest.ReadReviewPlan(w.root, "stray-plan")
	testassert.NoErr(t, err)
	testassert.False(t, after.Revision != before.Revision || len(after.ResolvedBatches) != 0, "plan changed: %+v", after)
}

func stayOnHead(w *resolveWorld) string    { return w.h.head }
func onStrayTarget(w *resolveWorld) string { return w.strayTarget }

func TestResolveBatchRecordsVerifiedGitThroughCLI(t *testing.T) {
	w := newResolveWorld(t, stayOnHead, onStrayTarget)
	code, _, stderr := captureRun(t, []string{"progress", w.h.repo, w.id})
	testassert.False(t, code == 0 || !strings.Contains(stderr, "unplanned execution batch: "+resolveStray), "stray batch not reported: %d %s", code, stderr)
	commandOK(t, "extend-plan", w.h.repo, w.request(t, w.fixed(w.cover)))
	p, err := boardtest.ReadReviewPlan(w.root, "stray-plan")
	testassert.NoErr(t, err)
	git := p.ResolvedBatches[0].Git
	testassert.False(t, git.CWD != w.h.repoReal || len(git.Edges) != 3, "Git evidence: %+v", git)
	out := commandOK(t, "progress", w.h.repo, w.id)
	testassert.False(t, !strings.Contains(out, `"resolved_batches"`) || !strings.Contains(out, `"PMQA-001"`) || !strings.Contains(out, w.cover), out)
	problems := boardtest.CheckReviewGate(w.root, []string{w.id})
	testassert.False(t, len(problems) > 0, "%+v", problems)
}

func TestResolveBatchRefusesACoverOutsideTheRange(t *testing.T) {
	t.Run("target", func(t *testing.T) {
		w := newResolveWorld(t, stayOnHead, func(w *resolveWorld) string { return w.side })
		w.refused(t, decided())
	})

	t.Run("base", func(t *testing.T) {
		w := newResolveWorld(t, func(w *resolveWorld) string { return w.h.base }, onStrayTarget)
		w.refused(t, decided())
	})
}

func TestResolveBatchRefusesAFixOutsideTheReviewedRange(t *testing.T) {
	w := newResolveWorld(t, stayOnHead, onStrayTarget)
	t.Run("not after the reviewed commit", func(t *testing.T) { w.refused(t, w.fixed(w.side)) })
	t.Run("after the conclusion run", func(t *testing.T) { w.refused(t, w.fixed(w.later)) })
	t.Run("the reviewed commit", func(t *testing.T) {
		code, _, stderr := captureRun(t, []string{"extend-plan", w.h.repo, w.request(t, w.fixed(w.strayTarget))})
		testassert.False(t, code == 0 || !strings.Contains(stderr, w.strayTarget), "accepted: %d %s", code, stderr)
	})
}

func TestExtendPlanSchemaDescribesResolveBatch(t *testing.T) {
	text, err := evidenceSchema("extend-plan")
	testassert.NoErr(t, err)
	for _, field := range []string{"resolve_batch", "resolve_batch.batch_id", "resolve_batch.covering_batch_id", "resolve_batch.findings", "resolve_batch.findings[].run_id", "resolve_batch.findings[].finding_id", "resolve_batch.findings[].status", "resolve_batch.findings[].basis", "resolve_batch.findings[].fix_commit", "resolve_batch.findings[].verification", "resolve_batch.findings[].decision"} {
		testassert.Contains(t, text, "field: "+field+"\n", "schema misses")
	}
}
