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
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// reviewWrite is one review write as the server received it.
type reviewWrite struct {
	path, key, publication string
	body                   map[string]json.RawMessage
}

// jointPolicyWorld is a project with a set policy in which one client holds two
// claimed cards of a group, so every review write over both is a joint
// publication that the holder confirms for each card.
type jointPolicyWorld struct {
	holder *remote.Session
	url    string
	ids    []string
	mu     sync.Mutex
	writes []reviewWrite
	// before, when set, runs once before the next review write reaches the
	// server.
	before func()
}

func newJointPolicyWorld(t *testing.T) *jointPolicyWorld {
	t.Helper()
	t.Setenv(remote.EnvExecutionID, "")
	t.Setenv(remote.EnvCoordinatorExecutionID, "")
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	w := &jointPolicyWorld{}
	srv, err := server.Open(server.Options{DataDir: filepath.Join(t.TempDir(), "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	inner := srv.Handler()
	httpServer := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/reviews/") && !strings.Contains(r.URL.Path, "/publications/") {
			data, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(strings.NewReader(string(data)))
			write := reviewWrite{path: r.URL.Path, key: r.Header.Get(api.HeaderIdempotencyKey), publication: r.Header.Get(api.HeaderPublication)}
			// The body of aggregate is a JSON string; only object bodies carry a revision.
			_ = json.Unmarshal(data, &write.body)
			w.mu.Lock()
			w.writes = append(w.writes, write)
			before := w.before
			w.before = nil
			w.mu.Unlock()
			if before != nil {
				before()
			}
		}
		inner.ServeHTTP(rw, r)
	}))
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	w.url = httpServer.URL
	a, _ := client.New(httpServer.URL, "host-a")
	info, err := a.Register(t.Context(), "joint-policy", "")
	testassert.NoErr(t, err)
	w.holder = &remote.Session{Client: a, Project: a.Project(info.ID), Info: info, ServerURL: httpServer.URL, Home: t.TempDir()}
	for _, slug := range []string{"first-member", "second-member"} {
		task, err := w.holder.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Joint policy revision", Language: "en"})
		testassert.NoErr(t, err)
		text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+coordinatedGroup, 1)
		text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
		task, err = w.holder.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
		testassert.NoErr(t, err)
		task, err = w.holder.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
		testassert.NoErr(t, err)
		w.ids = append(w.ids, task.TaskID)
	}
	return w
}

// setPolicy writes the project policy, which moves its revision by one, and
// has the session read it.
func (w *jointPolicyWorld) setPolicy(t *testing.T) uint64 {
	t.Helper()
	current, err := w.holder.Project.Policy(t.Context())
	testassert.NoErr(t, err)
	values := json.RawMessage(`{"git":{"branch_mode":"main-develop"},"review_stages":{"large":{"PMQA":"auto","Security":"auto"},"small":{"PMQA":"auto","Security":"auto"}},"agent_language":"en","issue":{"result_on_done":"auto"}}`)
	written, err := w.holder.Project.PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: current.Revision, Values: values, Submitter: "Dev"})
	testassert.NoErr(t, err)
	testassert.NoErr(t, w.holder.RefreshPolicy(t.Context()))
	got := w.holder.PolicyRevision()
	testassert.False(t, got != written.Revision || got == 0, "session policy revision %d, server %d", got, written.Revision)
	return written.Revision
}

func (w *jointPolicyWorld) claim(t *testing.T) {
	t.Helper()
	for _, id := range w.ids {
		grant, err := w.holder.Project.Claim(t.Context(), "", id, api.ClaimRequest{BranchMode: "main-develop", PolicyRevision: w.holder.PolicyRevision(), ClientID: w.holder.Client.ClientID(), ExecutionID: "execution-" + id, Owner: "codex"})
		testassert.NoErr(t, err)
		credential := remote.Credential{ServerURL: w.holder.ServerURL, ClientID: w.holder.Client.ClientID(), ProjectID: w.holder.Info.ID, TaskID: id, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
		testassert.NoErr(t, w.holder.SaveCredential(credential))
	}
}

// confirmed runs write until the holder confirmed the joint publication it
// waits for on both cards, and returns its result.
func (w *jointPolicyWorld) confirmed(t *testing.T, write func() error) error {
	t.Helper()
	for range 4 {
		err := write()
		if !api.IsCode(err, api.CodeEvidenceIncomplete) {
			return err
		}
		id := regexp.MustCompile(`review-[0-9a-f]{64}`).FindString(err.Error())
		testassert.NotEq(t, id, "", "the wait names no publication: %v", err)
		for _, task := range w.ids {
			testassert.NoErr(t, testassert.ErrOf(w.holder.ConfirmReviewPublication(t.Context(), id, task)), "confirm %s", task)
		}
	}
	t.Fatal("the joint publication never completed")
	return nil
}

// sent returns the review writes to a path ending in suffix.
func (w *jointPolicyWorld) sent(suffix string) []reviewWrite {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []reviewWrite
	for _, write := range w.writes {
		if strings.HasSuffix(write.path, suffix) {
			out = append(out, write)
		}
	}
	return out
}

func (w *jointPolicyWorld) batchRevision(t *testing.T, id string) uint64 {
	t.Helper()
	var batch board.ReviewBatch
	testassert.NoErr(t, readRemoteResource(t.Context(), w.holder, "batches", id, &batch))
	return batch.PolicyRevision
}

func (w *jointPolicyWorld) plan(batches ...board.ReviewPlanBatch) board.ReviewPlan {
	return board.ReviewPlan{Schema: 1, PlanID: "joint-plan", Author: "orchestrator", Basis: "joint policy revision", CWD: "/host-a/clone", ReportLanguage: "en", TaskIDs: w.ids, Batches: batches}
}

func (w *jointPolicyWorld) gitBatch(id, previous string) board.ReviewPlanBatch {
	return board.ReviewPlanBatch{BatchID: id, PreviousBatchID: previous, TaskIDs: w.ids, Base: coordinatedBase, TargetCommit: coordinatedHead, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: test"}}
}

// wireRevision is the policy_revision of a write body, 0 when it has none.
func wireRevision(t *testing.T, write reviewWrite) uint64 {
	t.Helper()
	raw, found := write.body["policy_revision"]
	if !found {
		return 0
	}
	revision := testkit.UnmarshalJSON[uint64](t, raw)
	return revision
}

// A joint review plan that creates a batch sends the policy revision with the
// confirmed payload, and the batch records it.
func TestJointPlanCarriesThePolicyRevision(t *testing.T) {
	w := newJointPolicyWorld(t)
	revision := w.setPolicy(t)
	w.claim(t)
	plan := w.plan(w.gitBatch("joint-batch", ""))
	testassert.NoErr(t, w.confirmed(t, func() error { _, err := sendReviewPlan(t.Context(), w.holder, plan); return err }), "the confirmed joint plan was refused")
	sent := w.sent("/reviews/plan")
	testassert.NotEq(t, len(sent), 0, "no plan write reached the server")
	last := sent[len(sent)-1]
	if last.publication == "" || wireRevision(t, last) != revision {
		t.Fatalf("plan write: publication %q, revision %d", last.publication, wireRevision(t, last))
	}
	testassert.Eq(t, w.batchRevision(t, "joint-batch"), revision, "batch policy revision")
}

// A joint extend-plan that appends a batch after a closed one sends the policy
// revision with the confirmed payload, and the new batch records it.
func TestJointExtendPlanCarriesThePolicyRevision(t *testing.T) {
	w := newJointPolicyWorld(t)
	w.claim(t)
	first := board.ReviewPlanBatch{BatchID: "joint-b1", TaskIDs: w.ids, Base: "N/A", TargetCommit: "N/A", Requirements: map[string]string{"PMQA": "N/A: test", "Security": "N/A: test"}}
	testassert.NoErr(t, w.confirmed(t, func() error { _, err := sendReviewPlan(t.Context(), w.holder, w.plan(first)); return err }), "plan")
	w.closeBatch(t, "joint-b1")
	revision := w.setPolicy(t)

	var current board.ReviewPlan
	testassert.NoErr(t, readRemoteResource(t.Context(), w.holder, "plans", "joint-plan", &current))
	second := board.ReviewPlanBatch{BatchID: "joint-b2", PreviousBatchID: "joint-b1", TaskIDs: w.ids, Base: "N/A", TargetCommit: "N/A", Requirements: map[string]string{"PMQA": "N/A: test", "Security": "N/A: test"}}
	extension := board.ReviewPlanExtension{PlanID: current.PlanID, ExpectedRevision: current.Revision, Author: "orchestrator", Basis: "append a batch", Batch: &second}
	data, err := json.Marshal(extension)
	testassert.NoErr(t, err)
	input := filepath.Join(t.TempDir(), "extension.json")
	testassert.NoErr(t, os.WriteFile(input, data, 0o600))
	testassert.NoErr(t, w.confirmed(t, func() error {
		_, err := remoteEvidenceAction(t.Context(), w.holder, "/host-a/clone", "extend-plan", input, nil)
		return err
	}), "the confirmed joint extend-plan was refused")
	sent := w.sent("/extend-plan")
	testassert.NotEq(t, len(sent), 0, "no extend-plan write reached the server")
	if last := sent[len(sent)-1]; last.publication == "" || wireRevision(t, last) != revision {
		t.Fatalf("extend-plan write: publication %q, revision %d", last.publication, wireRevision(t, last))
	}
	testassert.Eq(t, w.batchRevision(t, "joint-b2"), revision, "batch policy revision")
}

// closeBatch closes an explicit N/A batch through the joint close write.
func (w *jointPolicyWorld) closeBatch(t *testing.T, batch string) {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(w.holder.AggregateReview(t.Context(), batch)))
	v, err := remoteBatchView(t.Context(), w.holder, batch)
	testassert.NoErr(t, err)
	request := board.ReviewCloseRequest{BatchID: batch, ExpectedRevision: v.Batch.Revision, ViewHash: board.ReviewViewDigest(v), Author: "orchestrator", Roles: map[string]board.ReviewRoleConclusion{}}
	evidence, err := closureEvidence("/host-a/clone", v, request)
	testassert.NoErr(t, err)
	payload := map[string]any{"request": request, "evidence": evidence}
	testassert.NoErr(t, w.confirmed(t, func() error {
		proof, err := w.holder.ReviewAuthority(t.Context(), "review-close:"+batch, payload, v.Batch.TaskIDs)
		if err == nil {
			_, err = w.holder.Project.ReviewClose(t.Context(), client.NewKey(), payload, proof)
		}
		return err
	}), "close %s", batch)
}

// A joint run of the holder that creates its own batch sends the policy
// revision with the confirmed payload.
func TestJointRunThatCreatesItsBatchCarriesThePolicyRevision(t *testing.T) {
	w := newJointPolicyWorld(t)
	revision := w.setPolicy(t)
	w.claim(t)
	store, err := newRemoteReviewStore(w.holder)
	testassert.NoErr(t, err)
	unlock, err := store.Lock("joint-run")
	testassert.NoErr(t, err)
	defer unlock()
	input := board.ReviewInput{RunID: "joint-run", BatchID: "joint-run-batch", TaskIDs: w.ids, Role: "PMQA", Reviewer: "codex", Model: "test", Effort: "high", Base: coordinatedBase, Commit: coordinatedHead, ReportLanguage: "en"}
	requirements := map[string]string{"PMQA": "required", "Security": "N/A: test"}
	originals := map[string][]byte{"task-context.md": []byte("frozen task"), "review-context.md": []byte("context")}
	var run board.ReviewRun
	testassert.NoErr(t, w.confirmed(t, func() error {
		var err error
		run, _, err = store.Prepare(input, requirements, nil, originals, "test")
		return err
	}), "the confirmed joint prepare was refused")
	sent := w.sent("/prepare")
	testassert.NotEq(t, len(sent), 0, "no prepare write reached the server")
	if last := sent[len(sent)-1]; last.publication == "" || wireRevision(t, last) != revision {
		t.Fatalf("prepare write: publication %q, revision %d", last.publication, wireRevision(t, last))
	}
	testassert.Eq(t, run.RunID, "joint-run", "run")
}

// A policy that changes after the client read it refuses the first joint write;
// the client reads the policy again and sends the same request, with the same
// key and publication, at the new revision.
func TestJointPlanRetriesAStaleRevisionWithTheSameKey(t *testing.T) {
	w := newJointPolicyWorld(t)
	read := w.setPolicy(t)
	w.claim(t)
	plan := w.plan(w.gitBatch("joint-batch", ""))
	// The confirmation waits happen before any plan write, so the change lands
	// right before the first write of the confirmed plan.
	w.before = func() { bumpJointPolicy(t, w.url) }
	testassert.NoErr(t, w.confirmed(t, func() error { _, err := sendReviewPlan(t.Context(), w.holder, plan); return err }), "the joint plan was refused after the refresh")
	sent := w.sent("/reviews/plan")
	testassert.Eq(t, len(sent), 2, "plan writes")
	stale, retry := sent[0], sent[1]
	testassert.False(t, stale.key == "" || stale.key != retry.key || stale.publication == "" || stale.publication != retry.publication, "retry changed its identity: key %q/%q, publication %q/%q", stale.key, retry.key, stale.publication, retry.publication)
	if wireRevision(t, stale) != read || wireRevision(t, retry) != read+1 {
		t.Fatalf("revisions %d then %d, read %d", wireRevision(t, stale), wireRevision(t, retry), read)
	}
	got := w.batchRevision(t, "joint-batch")
	testassert.False(t, got != read+1, "batch policy revision %d, want %d", got, read+1)
}

// bumpJointPolicy writes the policy again unchanged through another client,
// which moves its revision.
func bumpJointPolicy(t *testing.T, url string) {
	t.Helper()
	c, err := client.New(url, "policy-bumper")
	if err != nil {
		t.Error(err)
		return
	}
	info, err := c.Register(t.Context(), "joint-policy", "")
	if err != nil {
		t.Error(err)
		return
	}
	p := c.Project(info.ID)
	current, err := p.Policy(t.Context())
	if err == nil {
		_, err = p.PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: current.Revision, Values: current.Values})
	}
	testassert.CheckNoErr(t, err)
}

// remoteWorld is a server project with one claimed card and a client checkout.
// The evidence commands of the tests run through the same entry as the CLI, so
// the Git checks run in h.repo and the server only revalidates the board side.
type remoteWorld struct {
	h       *reviewHarness
	session *remote.Session
	task    string
	writes  *writeRecorder
}

// writeRecorder lists the requests that reached the service with a method other than GET.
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

// take returns the writes recorded since the last call and forgets them.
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
	// Register outside the checkout to keep this fixture unbound. Its active
	// claim preserves that binding on subsequent checkout sessions (rule 7).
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

// closeRequest aggregates the batch through the service and writes the close
// request that binds the aggregated view.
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
	// With --json the command prints the same object on one line, and nothing on stderr.
	code, out, stderr := captureRun(t, []string{"progress", w.h.repo, w.task, "--json"})
	var printed board.ReviewProgress
	err := json.Unmarshal([]byte(out), &printed)
	testassert.False(t, code != 0 || stderr != "" || err != nil || printed.Status != "closed" || strings.Count(out, "\n") != 1, "progress --json: %d %q %q %v", code, out, stderr, err)
	// A refused request is the error object, with the status of the text form.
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

// TestServerRefusesANoDeliveryMarkerOnABatchWithADelivery sends the closure
// without the client's own checks: the request a hand-built client could send.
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
	// The same batch closes through the client, which sends no marker.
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
	// The aggregate view changed with the batch revision: the old hash closes nothing.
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
	// A closed batch cannot be corrected, though the request is well formed.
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

// resolveWorld is a blocked card on a real repository: b1 closed from base to head,
// the stray batch reviewed head to strayTarget, and b3 closed from head to cover.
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
	run, _, err := board.PrepareReviewRun(root, in, requirements, nil, originals, "test")
	testassert.NoErr(t, err)
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	report, err := json.Marshal(f)
	testassert.NoErr(t, err)
	run, err = board.FinalizeReviewRun(root, run, []byte("```kander-findings\n"+string(report)+"\n```\n"))
	testassert.NoErr(t, err)
	_, failures, err := board.PublishReviewRun(root, run.RunID)
	testassert.False(t, err != nil || len(failures) > 0, "publish: %v %v", failures, err)
	return run
}

func closeResolveBatch(t *testing.T, root, batch string, roles map[string]board.ReviewRoleConclusion, cwd string) {
	t.Helper()
	v, err := board.ReadReviewBatchView(root, batch)
	testassert.NoErr(t, err)
	r := board.ReviewCloseRequest{BatchID: batch, ExpectedRevision: v.Batch.Revision, ViewHash: board.ReviewViewDigest(v), Author: "coordinator", Roles: roles}
	edges, _, err := board.ReviewClosureEdges(v, r)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(board.CloseReviewBatch(root, r, board.ReviewGitEvidence{CWD: cwd, Head: v.Batch.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges})))
}

// newResolveWorld writes the stray run as v1.0.0 did: with the plan pointer away,
// because develop refuses a batch outside the plan before it exists.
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
	p := board.ReviewPlan{Schema: 1, PlanID: "stray-plan", Author: "coordinator", Basis: "fixture", CWD: repo, ReportLanguage: "zh-CN", TaskIDs: []string{w.id}, Batches: []board.ReviewPlanBatch{{BatchID: "b1", TaskIDs: []string{w.id}, Base: h.base, TargetCommit: h.head, Requirements: notApplicable}}}
	commandOK(t, "plan", h.repo, dispositionJSON(t, h, "plan", p))
	closeResolveBatch(t, root, "b1", map[string]board.ReviewRoleConclusion{}, repo)
	input := func(run, batch, base, commit string) board.ReviewInput {
		return board.ReviewInput{RunID: run, BatchID: batch, TaskIDs: []string{w.id}, Role: "PMQA", Reviewer: "codex", Model: "model", Effort: "high", CWD: repo, Base: base, Commit: commit, ReportLanguage: "zh-CN"}
	}
	pointer := filepath.Join(root, ".kander", "groups", "00000000-review-archive-group", "task-plans", w.id+".json")
	testassert.NoErr(t, os.Rename(pointer, pointer+".moved"))
	publishResolveRun(t, root, input(resolveRun, resolveStray, strayBase(w), strayTarget(w)), required, resolveFinding())
	testassert.NoErr(t, os.Rename(pointer+".moved", pointer))
	b3 := board.ReviewPlanBatch{BatchID: resolveCover, PreviousBatchID: "b1", TaskIDs: []string{w.id}, Base: h.head, TargetCommit: w.cover, Requirements: required}
	commandOK(t, "extend-plan", h.repo, dispositionJSON(t, h, "extend", board.ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 1, Batch: &b3, Author: "coordinator", Basis: "next batch"}))
	run := publishResolveRun(t, root, input("b3-run", resolveCover, h.head, w.cover), nil, board.ReviewFindings{Findings: []board.ReviewFinding{}, NonBlocking: []board.ReviewFinding{}})
	testassert.NoErr(t, board.AssignReviewFindings(root, board.ReviewAssignment{RunID: run.RunID, BatchID: resolveCover, Author: "coordinator", Basis: "no findings", Items: map[string][]string{}}))
	closeResolveBatch(t, root, resolveCover, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: run.RunID, PassedAt: run.Commit, Basis: "fixture"}}, repo)
	return w
}

func (w *resolveWorld) fixed(fix string) board.ReviewResolvedFinding {
	return board.ReviewResolvedFinding{RunID: resolveRun, FindingID: "PMQA-001", Status: "fixed", Basis: "fixed in the next commit", FixCommit: fix, Verification: "b3 reviewed the fix"}
}

// decided carries no fix commit, so only the coverage edges can refuse it.
func decided() board.ReviewResolvedFinding {
	return board.ReviewResolvedFinding{RunID: resolveRun, FindingID: "PMQA-001", Status: "rejected", Basis: "user accepted the wording", Decision: "user-1"}
}

func (w *resolveWorld) request(t *testing.T, finding board.ReviewResolvedFinding) string {
	t.Helper()
	p, err := board.ReadReviewPlan(w.root, "stray-plan")
	testassert.NoErr(t, err)
	return dispositionJSON(t, w.h, "resolve", board.ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, Author: "claude", Basis: "b3 reviewed the range", ResolveBatch: &board.ReviewBatchResolutionRequest{BatchID: resolveStray, CoveringBatchID: resolveCover, Findings: []board.ReviewResolvedFinding{finding}}})
}

func (w *resolveWorld) refused(t *testing.T, finding board.ReviewResolvedFinding) {
	t.Helper()
	before, err := board.ReadReviewPlan(w.root, "stray-plan")
	testassert.NoErr(t, err)
	code, _, stderr := captureRun(t, []string{"extend-plan", w.h.repo, w.request(t, finding)})
	testassert.False(t, code == 0 || !strings.Contains(stderr, "Git ancestry"), "accepted: %d %s", code, stderr)
	after, err := board.ReadReviewPlan(w.root, "stray-plan")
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
	p, err := board.ReadReviewPlan(w.root, "stray-plan")
	testassert.NoErr(t, err)
	git := p.ResolvedBatches[0].Git
	testassert.False(t, git.CWD != w.h.repoReal || len(git.Edges) != 3, "Git evidence: %+v", git)
	out := commandOK(t, "progress", w.h.repo, w.id)
	testassert.False(t, !strings.Contains(out, `"resolved_batches"`) || !strings.Contains(out, `"PMQA-001"`) || !strings.Contains(out, w.cover), out)
	problems := board.CheckReviewGate(w.root, []string{w.id})
	testassert.False(t, len(problems) > 0, "%+v", problems)
}

func TestResolveBatchRefusesACoverOutsideTheRange(t *testing.T) {
	t.Run("target", func(t *testing.T) {
		w := newResolveWorld(t, stayOnHead, func(w *resolveWorld) string { return w.side })
		w.refused(t, decided())
	})
	// A range that spans two closed batches has no single cover: the known limit.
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
