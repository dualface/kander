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

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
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
	if err != nil {
		t.Fatal(err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	w.holder = &remote.Session{Client: a, Project: a.Project(info.ID), Info: info, ServerURL: httpServer.URL, Home: t.TempDir()}
	for _, slug := range []string{"first-member", "second-member"} {
		task, err := w.holder.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Joint policy revision", Language: "en"})
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+coordinatedGroup, 1)
		text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
		if task, err = w.holder.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil); err != nil {
			t.Fatal(err)
		}
		if task, err = w.holder.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil); err != nil {
			t.Fatal(err)
		}
		w.ids = append(w.ids, task.TaskID)
	}
	return w
}

// setPolicy writes the project policy, which moves its revision by one, and
// has the session read it.
func (w *jointPolicyWorld) setPolicy(t *testing.T) uint64 {
	t.Helper()
	current, err := w.holder.Project.Policy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	values := json.RawMessage(`{"git":{"branch_mode":"main-develop"},"review_stages":{"large":{"PMQA":"auto","Security":"auto"},"small":{"PMQA":"auto","Security":"auto"}},"agent_language":"en","issue":{"result_on_done":"auto"}}`)
	written, err := w.holder.Project.PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: current.Revision, Values: values, Submitter: "Dev"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.holder.RefreshPolicy(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := w.holder.PolicyRevision(); got != written.Revision || got == 0 {
		t.Fatalf("session policy revision %d, server %d", got, written.Revision)
	}
	return written.Revision
}

func (w *jointPolicyWorld) claim(t *testing.T) {
	t.Helper()
	for _, id := range w.ids {
		grant, err := w.holder.Project.Claim(t.Context(), "", id, api.ClaimRequest{BranchMode: "main-develop", PolicyRevision: w.holder.PolicyRevision(), ClientID: w.holder.Client.ClientID(), ExecutionID: "execution-" + id, Owner: "codex"})
		if err != nil {
			t.Fatal(err)
		}
		credential := remote.Credential{ServerURL: w.holder.ServerURL, ClientID: w.holder.Client.ClientID(), ProjectID: w.holder.Info.ID, TaskID: id, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
		if err := w.holder.SaveCredential(credential); err != nil {
			t.Fatal(err)
		}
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
		if id == "" {
			t.Fatalf("the wait names no publication: %v", err)
		}
		for _, task := range w.ids {
			if _, err := w.holder.ConfirmReviewPublication(t.Context(), id, task); err != nil {
				t.Fatalf("confirm %s: %v", task, err)
			}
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
	if err := readRemoteResource(t.Context(), w.holder, "batches", id, &batch); err != nil {
		t.Fatal(err)
	}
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
	var revision uint64
	if err := json.Unmarshal(raw, &revision); err != nil {
		t.Fatal(err)
	}
	return revision
}

// A joint review plan that creates a batch sends the policy revision with the
// confirmed payload, and the batch records it.
func TestJointPlanCarriesThePolicyRevision(t *testing.T) {
	w := newJointPolicyWorld(t)
	revision := w.setPolicy(t)
	w.claim(t)
	plan := w.plan(w.gitBatch("joint-batch", ""))
	if err := w.confirmed(t, func() error {
		_, err := sendReviewPlan(t.Context(), w.holder, plan)
		return err
	}); err != nil {
		t.Fatalf("the confirmed joint plan was refused: %v", err)
	}
	sent := w.sent("/reviews/plan")
	if len(sent) == 0 {
		t.Fatal("no plan write reached the server")
	}
	last := sent[len(sent)-1]
	if last.publication == "" || wireRevision(t, last) != revision {
		t.Fatalf("plan write: publication %q, revision %d", last.publication, wireRevision(t, last))
	}
	if got := w.batchRevision(t, "joint-batch"); got != revision {
		t.Fatalf("batch policy revision %d, want %d", got, revision)
	}
}

// A joint extend-plan that appends a batch after a closed one sends the policy
// revision with the confirmed payload, and the new batch records it.
func TestJointExtendPlanCarriesThePolicyRevision(t *testing.T) {
	w := newJointPolicyWorld(t)
	w.claim(t)
	first := board.ReviewPlanBatch{BatchID: "joint-b1", TaskIDs: w.ids, Base: "N/A", TargetCommit: "N/A", Requirements: map[string]string{"PMQA": "N/A: test", "Security": "N/A: test"}}
	if err := w.confirmed(t, func() error {
		_, err := sendReviewPlan(t.Context(), w.holder, w.plan(first))
		return err
	}); err != nil {
		t.Fatalf("plan: %v", err)
	}
	w.closeBatch(t, "joint-b1")
	revision := w.setPolicy(t)

	var current board.ReviewPlan
	if err := readRemoteResource(t.Context(), w.holder, "plans", "joint-plan", &current); err != nil {
		t.Fatal(err)
	}
	second := board.ReviewPlanBatch{BatchID: "joint-b2", PreviousBatchID: "joint-b1", TaskIDs: w.ids, Base: "N/A", TargetCommit: "N/A", Requirements: map[string]string{"PMQA": "N/A: test", "Security": "N/A: test"}}
	extension := board.ReviewPlanExtension{PlanID: current.PlanID, ExpectedRevision: current.Revision, Author: "orchestrator", Basis: "append a batch", Batch: &second}
	data, err := json.Marshal(extension)
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(t.TempDir(), "extension.json")
	if err := os.WriteFile(input, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := w.confirmed(t, func() error {
		_, err := remoteEvidenceAction(t.Context(), w.holder, "/host-a/clone", "extend-plan", input, nil)
		return err
	}); err != nil {
		t.Fatalf("the confirmed joint extend-plan was refused: %v", err)
	}
	sent := w.sent("/extend-plan")
	if len(sent) == 0 {
		t.Fatal("no extend-plan write reached the server")
	}
	if last := sent[len(sent)-1]; last.publication == "" || wireRevision(t, last) != revision {
		t.Fatalf("extend-plan write: publication %q, revision %d", last.publication, wireRevision(t, last))
	}
	if got := w.batchRevision(t, "joint-b2"); got != revision {
		t.Fatalf("batch policy revision %d, want %d", got, revision)
	}
}

// closeBatch closes an explicit N/A batch through the joint close write.
func (w *jointPolicyWorld) closeBatch(t *testing.T, batch string) {
	t.Helper()
	if _, err := w.holder.AggregateReview(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	v, err := remoteBatchView(t.Context(), w.holder, batch)
	if err != nil {
		t.Fatal(err)
	}
	request := board.ReviewCloseRequest{BatchID: batch, ExpectedRevision: v.Batch.Revision, ViewHash: board.ReviewViewDigest(v), Author: "orchestrator", Roles: map[string]board.ReviewRoleConclusion{}}
	evidence, err := closureEvidence("/host-a/clone", v, request)
	if err != nil {
		t.Fatal(err)
	}
	payload := map[string]any{"request": request, "evidence": evidence}
	if err := w.confirmed(t, func() error {
		proof, err := w.holder.ReviewAuthority(t.Context(), "review-close:"+batch, payload, v.Batch.TaskIDs)
		if err == nil {
			_, err = w.holder.Project.ReviewClose(t.Context(), client.NewKey(), payload, proof)
		}
		return err
	}); err != nil {
		t.Fatalf("close %s: %v", batch, err)
	}
}

// A joint run of the holder that creates its own batch sends the policy
// revision with the confirmed payload.
func TestJointRunThatCreatesItsBatchCarriesThePolicyRevision(t *testing.T) {
	w := newJointPolicyWorld(t)
	revision := w.setPolicy(t)
	w.claim(t)
	store, err := newRemoteReviewStore(w.holder)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := store.Lock("joint-run")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	input := board.ReviewInput{RunID: "joint-run", BatchID: "joint-run-batch", TaskIDs: w.ids, Role: "PMQA", Reviewer: "codex", Model: "test", Effort: "high", Base: coordinatedBase, Commit: coordinatedHead, ReportLanguage: "en"}
	requirements := map[string]string{"PMQA": "required", "Security": "N/A: test"}
	originals := map[string][]byte{"task-context.md": []byte("frozen task"), "review-context.md": []byte("context")}
	var run board.ReviewRun
	if err := w.confirmed(t, func() error {
		var err error
		run, _, err = store.Prepare(input, requirements, nil, originals, "test")
		return err
	}); err != nil {
		t.Fatalf("the confirmed joint prepare was refused: %v", err)
	}
	sent := w.sent("/prepare")
	if len(sent) == 0 {
		t.Fatal("no prepare write reached the server")
	}
	if last := sent[len(sent)-1]; last.publication == "" || wireRevision(t, last) != revision {
		t.Fatalf("prepare write: publication %q, revision %d", last.publication, wireRevision(t, last))
	}
	if run.RunID != "joint-run" {
		t.Fatalf("run: %+v", run)
	}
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
	if err := w.confirmed(t, func() error {
		_, err := sendReviewPlan(t.Context(), w.holder, plan)
		return err
	}); err != nil {
		t.Fatalf("the joint plan was refused after the refresh: %v", err)
	}
	sent := w.sent("/reviews/plan")
	if len(sent) != 2 {
		t.Fatalf("plan writes: %d, want the stale one and its retry", len(sent))
	}
	stale, retry := sent[0], sent[1]
	if stale.key == "" || stale.key != retry.key || stale.publication == "" || stale.publication != retry.publication {
		t.Fatalf("retry changed its identity: key %q/%q, publication %q/%q", stale.key, retry.key, stale.publication, retry.publication)
	}
	if wireRevision(t, stale) != read || wireRevision(t, retry) != read+1 {
		t.Fatalf("revisions %d then %d, read %d", wireRevision(t, stale), wireRevision(t, retry), read)
	}
	if got := w.batchRevision(t, "joint-batch"); got != read+1 {
		t.Fatalf("batch policy revision %d, want %d", got, read+1)
	}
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
	if err != nil {
		t.Error(err)
	}
}
