package remote_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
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

func publicationSessions(t *testing.T) (*remote.Session, *remote.Session, []string) {
	t.Helper()
	a, b, ids, _ := publicationSessionsAt(t)
	return a, b, ids
}

// publicationSessionsAt also returns the data directory of the server.
func publicationSessionsAt(t *testing.T) (*remote.Session, *remote.Session, []string, string) {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "server")
	srv, err := server.Open(server.Options{DataDir: dataDir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	a, _ := client.New(httpServer.URL, "host-a")
	b, _ := client.New(httpServer.URL, "host-b")
	info, err := a.Register(t.Context(), "joint-material", "")
	testassert.NoErr(t, err)
	sessions := []*remote.Session{{Client: a, Project: a.Project(info.ID), Info: info, ServerURL: httpServer.URL, Home: filepath.Join(t.TempDir(), "a")}, {Client: b, Project: b.Project(info.ID), Info: info, ServerURL: httpServer.URL, Home: filepath.Join(t.TempDir(), "b")}}
	var ids []string
	for i, s := range sessions {
		testassert.NoErr(t, os.MkdirAll(s.Home, 0o700))
		task, err := s.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: []string{"material-one", "material-two"}[i], Title: "Verify joint material recovery", Language: "en"})
		testassert.NoErr(t, err)
		text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: 20261112-material-group", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nCARD_REVIEW: PASS\n", 1)
		text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
		task, err = s.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
		testassert.NoErr(t, err)
		task, err = s.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
		testassert.NoErr(t, err)
		grant, err := s.Project.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: s.Client.ClientID(), ExecutionID: "execution-" + s.Client.ClientID(), Owner: "codex"})
		testassert.NoErr(t, err)
		testassert.NoErr(t, s.SaveCredential(remote.Credential{ServerURL: s.ServerURL, ClientID: s.Client.ClientID(), ProjectID: info.ID, TaskID: task.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}))
		ids = append(ids, task.TaskID)
	}
	return sessions[0], sessions[1], ids, dataDir
}

func pendingPublicationID(t *testing.T, err error) string {
	t.Helper()
	testassert.True(t, api.IsCode(err, api.CodeEvidenceIncomplete), "want pending confirmation: %v", err)
	id := regexp.MustCompile(`review-[0-9a-f]{64}`).FindString(err.Error())
	testassert.NotEq(t, id, "", "pending result omitted identity: %v", err)
	return id
}

func TestJointReviewRetryFreezesVerificationTimeAndSendsConfirmedMaterial(t *testing.T) {
	t.Setenv(remote.EnvExecutionID, "")
	a, b, ids := publicationSessions(t)
	plan := board.ReviewPlan{Schema: 1, PlanID: "material-plan", Sealed: true, Author: "coordinator", Basis: "verify recovery", CWD: "/host-a/clone", ReportLanguage: "en", TaskIDs: ids, Batches: []board.ReviewPlanBatch{{BatchID: "material-batch", TaskIDs: ids, Base: "N/A", TargetCommit: "N/A", Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: repository policy"}}}}
	_, err := a.ReviewAuthority(t.Context(), "review-plan", plan, ids)
	id := pendingPublicationID(t, err)
	testassert.NoErr(t, testassert.ErrOf(b.ConfirmReviewPublication(t.Context(), id, ids[1])))
	proof, err := a.ReviewAuthority(t.Context(), "review-plan", plan, ids)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(a.Project.ReviewPlan(t.Context(), "publish-plan", plan, proof)))
	raw, err := a.Project.ReviewBatchView(t.Context(), "material-batch")
	testassert.NoErr(t, err)
	view := testkit.UnmarshalJSON[board.ReviewBatchView](t, raw)
	request := board.ReviewCloseRequest{BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "coordinator", Roles: map[string]board.ReviewRoleConclusion{}}
	edges, _, err := board.ReviewClosureEdges(view, request)
	testassert.NoErr(t, err)
	evidence := board.ReviewGitEvidence{CWD: "/host-a/clone", Head: "N/A", NotApplicable: "review-plan: all roles explicitly N/A; no Git target", VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}
	body := map[string]any{"request": request, "evidence": evidence}
	_, err = a.ReviewAuthority(t.Context(), "review-close:material-batch", body, ids)
	closeID := pendingPublicationID(t, err)
	testassert.NoErr(t, testassert.ErrOf(b.ConfirmReviewPublication(t.Context(), closeID, ids[1])))
	// A new process rechecks the same Git facts at a different instant. The
	// payload sent to the producer must retain the one each holder confirmed.
	reopened := *a
	evidence.VerifiedAt = time.Now().Add(time.Second).UTC().Format(time.RFC3339Nano)
	body["evidence"] = evidence
	proof, err = reopened.ReviewAuthority(t.Context(), "review-close:material-batch", body, ids)
	testassert.False(t, err != nil || proof.PublicationID != closeID, "retry created different material: %+v %v", proof, err)
	testassert.NoErr(t, testassert.ErrOf(reopened.Project.ReviewClose(t.Context(), "close-confirmed-material", body, proof)))
	published, err := a.Project.Publication(t.Context(), closeID)
	testassert.False(t, err != nil || published.Status != "published", "confirmed material was not committed: %+v %v", published, err)
	// Publication itself advanced the card versions. A later member exclusion
	// changes the required holder set too. Neither fact can turn a read-only
	// replay of the already published operation into a fresh proposal.
	own, found, err := b.Credential(ids[1])
	testassert.False(t, err != nil || !found, "holder credential: %v", err)
	testassert.NoErr(t, testassert.ErrOf(b.Project.Move(t.Context(), "later-exclusion", ids[1], api.Move{State: "trash", Result: "trashed", Reason: "later cancellation", Decision: "fixture decision"}, own.Claim())))
	requestsBefore, err := a.Project.Requests(t.Context(), ids[1])
	testassert.NoErr(t, err)
	replay, err := reopened.ReviewAuthority(t.Context(), "review-close:material-batch", body, ids)
	testassert.False(t, err != nil || replay.PublicationID != closeID, "published replay required fresh authority: %+v %v", replay, err)
	testassert.NoErr(t, testassert.ErrOf(a.Project.ReviewClose(t.Context(), "published-material-replay", body, replay)))
	requestsAfter, err := a.Project.Requests(t.Context(), ids[1])
	testassert.False(t, err != nil || len(requestsBefore) != len(requestsAfter), "published replay sent new approval requests: %+v %v", requestsAfter, err)
}

// The policy revision a joint plan sends on the wire is no part of the
// confirmed material: the publication keeps the ID of the payload without it,
// and the server stores that payload.
func TestJointPublicationKeepsItsIdentityWithoutThePolicyRevision(t *testing.T) {
	t.Setenv(remote.EnvExecutionID, "")
	a, b, ids := publicationSessions(t)
	values := json.RawMessage(`{"git":{"branch_mode":"main-develop"},"review_stages":{"large":{"PMQA":"auto","Security":"auto"},"small":{"PMQA":"auto","Security":"auto"}},"agent_language":"en","issue":{"result_on_done":"auto"}}`)
	testassert.NoErr(t, testassert.ErrOf(a.Project.PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{Values: values, Submitter: "Dev"})))
	testassert.NoErr(t, a.RefreshPolicy(t.Context()))
	revision := a.PolicyRevision()
	testassert.NotEq(t, revision, 0, "the policy has no revision")
	plan := board.ReviewPlan{Schema: 1, PlanID: "policy-plan", Author: "coordinator", Basis: "wire revision", CWD: "/host-a/clone", ReportLanguage: "en", TaskIDs: ids, Batches: []board.ReviewPlanBatch{{BatchID: "policy-batch", TaskIDs: ids, Base: "N/A", TargetCommit: "N/A", Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}}}}
	want, err := remote.PublicationID(t.Context(), a, "review-plan", plan, ids)
	testassert.NoErr(t, err)
	_, err = a.ReviewAuthority(t.Context(), "review-plan", plan, ids)
	testassert.Eq(t, pendingPublicationID(t, err), want, "pending publication")
	testassert.NoErr(t, testassert.ErrOf(b.ConfirmReviewPublication(t.Context(), want, ids[1])))
	proof, err := a.ReviewAuthority(t.Context(), "review-plan", plan, ids)
	testassert.NoErr(t, err)
	testassert.Eq(t, proof.PublicationID, want, "proof publication")
	sent, err := proof.WithPolicyRevision(revision)
	testassert.NoErr(t, err)
	plan.PolicyRevision = revision
	testassert.NoErr(t, testassert.ErrOf(a.Project.ReviewPlan(t.Context(), client.NewKey(), plan, sent)), "the joint plan with the wire revision was refused")
	published, err := a.Project.Publication(t.Context(), want)
	testassert.False(t, err != nil || published.Status != "published", "publication: %+v %v", published, err)
	stored := testkit.UnmarshalJSON[map[string]json.RawMessage](t, published.Payload)
	testassert.NoKey(t, stored, "policy_revision", "the stored payload carries the wire revision: %s", published.Payload)
}

// requestsFor are the review requests of the card that name the publication.
func (f *singleMember) requestsFor(id string) []api.CollabRequest {
	f.t.Helper()
	var named []api.CollabRequest
	for _, request := range f.requests() {
		if request.Kind == api.RequestReview && strings.Contains(request.Message, id) {
			named = append(named, request)
		}
	}
	return named
}

// A client of an earlier version asked its holder with the key and the text of that version. The
// request is still the question for the publication; the client of this version must find it and
// not send the same question again under another text.
const earlierRequestText = "Joint review material %s is ready. Inspect its operation and versions, then confirm this task from your own local project directory: kander review confirm <absolute-CWD> %s %s. Confirmation is limited to this task revision and execution generation."

func earlierRequestKey(id, task string) string {
	sum := sha256.Sum256([]byte(id + "\x00" + task))
	return "approval-" + hex.EncodeToString(sum[:])
}

func TestRetryAfterAnUpgradeAsksNoSecondTime(t *testing.T) {
	f := newSingleMember(t, "20261118-single-group", "20261118-single-group")
	payload := map[string]string{"run_id": "single-run"}
	id, err := remote.PublicationID(t.Context(), f.coordinate, "review-assign", payload, f.ids)
	testassert.NoErr(t, err)
	earlier := api.NewCollabRequest{Kind: api.RequestReview, TargetGeneration: f.grant.Claim.Generation, Message: fmt.Sprintf(earlierRequestText, id, id, f.ids[0])}
	testassert.NoErr(t, testassert.ErrOf(f.coordinate.Project.CreateRequest(t.Context(), earlierRequestKey(id, f.ids[0]), f.ids[0], earlier)))
	for attempt := 1; attempt <= 2; attempt++ {
		_, err := f.coordinate.ReviewAuthority(t.Context(), "review-assign", payload, f.ids)
		testassert.False(t, api.IsCode(err, api.CodeIdempotencyMismatch), "attempt %d: the retry met the request of the earlier version: %v", attempt, err)
		got := pendingPublicationID(t, err)
		testassert.False(t, got != id, "attempt %d waits for %s, want %s", attempt, got, id)
		requests := f.requestsFor(id)
		testassert.False(t, len(requests) != 1 || requests[0].Message != earlier.Message, "attempt %d: requests=%+v, want the one of the earlier version", attempt, requests)
	}
}

// Without an earlier request the client asks once, whatever number of times and in whatever
// interface language the command is run again.
func TestRetryAsksTheHolderOnce(t *testing.T) {
	f := newSingleMember(t, "20261118-single-group", "20261118-single-group")
	payload := map[string]string{"run_id": "single-run"}
	_, err := f.coordinate.ReviewAuthority(t.Context(), "review-assign", payload, f.ids)
	id := pendingPublicationID(t, err)
	if requests := f.requestsFor(id); len(requests) != 1 {
		t.Fatalf("first run left %d requests, want one", len(requests))
	}
	for _, language := range []string{"en", "en", "ja", "zh-CN"} {
		t.Setenv(config.EnvLang, language)
		_, err := f.coordinate.ReviewAuthority(t.Context(), "review-assign", payload, f.ids)
		testassert.False(t, api.IsCode(err, api.CodeIdempotencyMismatch), "retry in %s: %v", language, err)
		got := pendingPublicationID(t, err)
		testassert.False(t, got != id, "retry in %s waits for %s, want %s", language, got, id)
		requests := f.requestsFor(id)
		testassert.False(t, len(requests) != 1, "retry in %s left %d requests, want one", language, len(requests))
	}
}

// A request the holder already answered still counts as the question for that publication.
func TestRetryAfterTheHolderAnsweredWithoutConfirmingAsksNoSecondTime(t *testing.T) {
	f := newSingleMember(t, "20261118-single-group", "20261118-single-group")
	payload := map[string]string{"run_id": "single-run"}
	_, err := f.coordinate.ReviewAuthority(t.Context(), "review-assign", payload, f.ids)
	id := pendingPublicationID(t, err)
	request := f.requestsFor(id)[0]
	testassert.NoErr(t, testassert.ErrOf(f.holder.Project.AnswerRequest(t.Context(), "answer-review", f.ids[0], request.ID, api.CollabAnswer{Status: api.RequestDone, Note: "read"}, client.Claim{Token: f.grant.Token, Generation: f.grant.Claim.Generation})))
	_, err = f.coordinate.ReviewAuthority(t.Context(), "review-assign", payload, f.ids)
	pendingPublicationID(t, err)
	requests := f.requestsFor(id)
	testassert.False(t, len(requests) != 1, "the retry left %d requests, want the answered one", len(requests))
}

func TestMoveReclaimRefusesProtocol6ServerWithoutCallingTakeover(t *testing.T) {
	var takeoverCalls, reclaimCalls atomic.Int32
	srv := startPolicyServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/version" {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: 6, MinProtocol: api.MinProtocolVersion, ServerVersion: "test-proto-6"})
				return
			}
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/takeover") {
				takeoverCalls.Add(1)
			}
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reclaim") {
				reclaimCalls.Add(1)
			}
			next.ServeHTTP(w, r)
		})
	})
	c := newServiceClient(t, srv.url(), nil)
	c.use(t)
	session := openSession(t)
	task := todoCard(t, session, "proto-6-reclaim")

	code, stdout, stderr := runService(remote.NewMoveCommand, task, "working", "--owner", "codex", "--decision", "user: reclaim")
	testassert.False(t, code == 0 || !strings.Contains(stderr, config.Text("remote.reclaim_server_old")), "protocol 6 reclaim: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	if takeoverCalls.Load() != 0 || reclaimCalls.Load() != 0 {
		t.Fatalf("protocol 6 reclaim sent requests: takeover=%d reclaim=%d", takeoverCalls.Load(), reclaimCalls.Load())
	}
}

func TestMoveReclaimRefusesBlankDecisionWithoutFallingBackToClaim(t *testing.T) {
	var claimCalls, reclaimCalls, takeoverCalls atomic.Int32
	srv := startPolicyServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				switch {
				case strings.HasSuffix(r.URL.Path, "/claim"):
					claimCalls.Add(1)
				case strings.HasSuffix(r.URL.Path, "/reclaim"):
					reclaimCalls.Add(1)
				case strings.HasSuffix(r.URL.Path, "/takeover"):
					takeoverCalls.Add(1)
				}
			}
			next.ServeHTTP(w, r)
		})
	})
	c := newServiceClient(t, srv.url(), nil)
	c.use(t)
	session := openSession(t)
	task := todoCard(t, session, "blank-decision")

	for _, value := range []string{"", "   "} {
		code, stdout, stderr := runService(remote.NewMoveCommand, task, "working", "--owner", "codex", "--decision", value)
		testassert.False(t, code == 0 || !strings.Contains(stderr, config.Text("remote.reclaim_decision_required")), "--decision %q: exit %d\nstdout=%s\nstderr=%s", value, code, stdout, stderr)
	}
	if claimCalls.Load() != 0 || reclaimCalls.Load() != 0 || takeoverCalls.Load() != 0 {
		t.Fatalf("blank decision sent requests: claim=%d reclaim=%d takeover=%d", claimCalls.Load(), reclaimCalls.Load(), takeoverCalls.Load())
	}
	shown, err := session.Project.Show(t.Context(), task)
	testassert.False(t, err != nil || shown.State != "todo", "card changed on blank decision: %+v %v", shown, err)
}

func TestMoveReclaimCallsProtocol7ReclaimAndPreservesExecutionEnv(t *testing.T) {
	var at atomic.Int64
	at.Store(time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC).UnixNano())
	var takeoverCalls, reclaimCalls atomic.Int32
	var receivedDispatch bool
	srv, err := server.Open(server.Options{
		DataDir: t.TempDir(), TTL: 90 * time.Second, RenewInterval: 15 * time.Second,
		Now: func() time.Time { return time.Unix(0, at.Load()) },
	})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = srv.Close() })
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/takeover") {
			takeoverCalls.Add(1)
		}
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reclaim") {
			reclaimCalls.Add(1)
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			var req api.ClaimRequest
			if json.Unmarshal(body, &req) == nil && req.Dispatch != nil {
				receivedDispatch = true
			}
		}
		srv.Handler().ServeHTTP(w, r)
	})
	httpSrv := httptest.NewServer(handler)
	t.Cleanup(httpSrv.Close)

	c := newServiceClient(t, httpSrv.URL, nil)
	c.use(t)
	session := openSession(t)
	task := todoCard(t, session, "proto-7-reclaim")

	// Claim and move to review from another client.
	other, err := client.New(httpSrv.URL, "other-host")
	testassert.NoErr(t, err)
	otherProj := other.Project(session.Info.ID)
	grant1, err := otherProj.Claim(t.Context(), "", task, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "other-host", ExecutionID: "exec-other", Owner: "claude",
		Start: &api.StartInput{Session: "claude old", Window: "tmux:$1:@1:%1"},
	})
	testassert.NoErr(t, err)
	proof1 := client.Claim{Token: grant1.Token, Generation: grant1.Claim.Generation}
	text := strings.Replace(grant1.Task.Text, "- TASK_BRANCH:", "- TASK_BRANCH: feat/proto-7-reclaim", 1)
	updated, err := otherProj.PutDocument(t.Context(), "", task, api.Document{Path: "spec.md", Text: text, ExpectedRevision: grant1.Task.Revision}, &proof1)
	testassert.NoErr(t, err)
	deliveryCommit := strings.Repeat("a", 40)
	testassert.NoErr(t, testassert.ErrOf(otherProj.PublishDelivery(t.Context(), "", api.DeliveryEvidence{Purpose: "delivery", TaskID: task, ExecutionID: grant1.Claim.ExecutionID, Generation: grant1.Claim.Generation, CardRevision: updated.Revision, Commit: deliveryCommit, Ref: api.DeliveryRef(otherProj.ID(), task, grant1.Claim.Generation, deliveryCommit), Remote: session.Info.Remote, ObservedAt: time.Unix(0, at.Load())}, proof1)))
	testassert.NoErr(t, testassert.ErrOf(otherProj.Move(t.Context(), "", task, api.Move{State: "review", DeliveryCommit: deliveryCommit}, &proof1)))
	at.Add(int64(95 * time.Second))

	// Reuse an explicit KANDER_EXECUTION_ID (for example from another task) and verify JSON output.
	sharedExec := remote.NewExecutionID()
	t.Setenv(remote.EnvExecutionID, sharedExec)
	code, stdout, stderr := runService(remote.NewMoveCommand, "--json", task, "working", "--owner", "codex", "--decision", "user: reclaim")
	testassert.Eq(t, code, 0, "protocol 7 reclaim: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	if takeoverCalls.Load() != 0 || reclaimCalls.Load() != 1 || receivedDispatch {
		t.Fatalf("unexpected calls: takeover=%d reclaim=%d dispatch=%t", takeoverCalls.Load(), reclaimCalls.Load(), receivedDispatch)
	}
	var out struct {
		TaskID      string `json:"task_id"`
		State       string `json:"state"`
		Generation  uint64 `json:"generation"`
		ExecutionID string `json:"execution_id"`
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil || out.TaskID != task || out.State != "working" || out.Generation != 2 || out.ExecutionID != sharedExec {
		t.Fatalf("unexpected JSON output: %s err=%v", stdout, err)
	}
	cred, found, err := session.Credential(task)
	testassert.False(t, err != nil || !found || cred.ExecutionID != sharedExec || cred.Generation != 2, "saved credential: found=%t err=%v %+v", found, err, cred)
	shown, err := session.Project.Show(t.Context(), task)
	testassert.False(t, err != nil || shown.State != "working" || board.MetadataFrom(shown.Text, board.FieldSession) != "" || board.MetadataFrom(shown.Text, board.FieldWindow) != "", "reclaimed card:\n%s err=%v", shown.Text, err)

	// Running move --owner --decision again as the current holder hits reclaimRefusal first.
	code, stdout, stderr = runService(remote.NewMoveCommand, task, "working", "--owner", "codex", "--decision", "user: repeat")
	testassert.False(t, code == 0 || !strings.Contains(stderr, config.Text("remote.execution_already_holder")), "holder reclaim refusal: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
}

type replayedMoveFixture struct {
	*integrationFixture
	worktree     remote.ExecutionWorktree
	evidenceRefs []string
}

func probeWithStatus(status string) remote.ExecutorProbe {
	return func(_ context.Context, executions []remote.RetainedExecution) []string {
		out := make([]string, len(executions))
		for i := range out {
			out[i] = status
		}
		return out
	}
}

func registerMoveProbe(t *testing.T, status string) {
	t.Helper()
	previous := remote.RegisteredExecutorProbe()
	remote.RegisterExecutorProbe(probeWithStatus(status))
	t.Cleanup(func() { remote.RegisterExecutorProbe(previous) })
}

// newReplayedMoveFixture builds a real Git + server fixture whose task worktree
// has a clean delivery integrated into origin/v2 by patch replay (so the task
// branch tip is NOT an ancestor of origin/v2 and only the delivery record plus
// its evidence ref prove integration).
func newReplayedMoveFixture(t *testing.T) *replayedMoveFixture {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv(remote.EnvExecutionID, "")

	f := newIntegrationGitFixture(t)
	f.mergeIdentity()

	// Create and claim a standalone card with INTEGRATION_TARGET: v2 so
	// ReclaimTaskWorktrees checks origin/v2 (the fixture's target branch).
	task, err := f.a.Project.NewTask(t.Context(), "", api.NewTask{
		Type: "feature", Slug: "replayed-reclaim", Title: "Reclaim replayed worktree", Language: "en",
	})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.ReplaceAll(text, "- [ ]", "- [x]")
	branch := api.ExecutionBranch(f.a.Info.ID, task.TaskID, 1)
	text = strings.Replace(text, "- TASK_BRANCH:", "- TASK_BRANCH: "+branch+"\n- INTEGRATION_TARGET: v2", 1)
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	task, err = f.a.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	testassert.NoErr(t, err)
	task, err = f.a.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	grant, err := f.a.Project.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "task-replayed-owner", Owner: "codex",
	})
	testassert.NoErr(t, err)
	f.task = grant.Task
	f.credential = remote.Credential{
		ServerURL: f.a.ServerURL, ClientID: "host-a", ProjectID: f.a.Info.ID,
		TaskID: task.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token,
	}
	testassert.NoErr(t, f.a.SaveCredential(f.credential))
	recordNoResiduals(t, f.a, task.TaskID, f.credential)
	testassert.

		// Write the client ID matching host-a so commands opening the client home
		// share the claim owner identity and ForgetReleasedCredential removes it.
		NoErr(t, os.WriteFile(filepath.Join(f.a.Home, "client-id"), []byte(f.a.Client.ClientID()+"\n"), 0o600))

	wt, err := f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)
	testassert.NoErr(t, err)
	mid := commitFile(t, wt.Path, "work.txt", "reviewed delivery\n", "Deliver reviewed work")
	tip := commitFile(t, wt.Path, "extra.txt", "extra work\n", "Add extra work")
	f.commit = tip

	f.credential.Worktree = wt.Path
	f.credential.Branch = wt.Branch
	f.credential.Window = "herdr:pane-1"
	f.credential.Session = "codex s-1"
	testassert.NoErr(t, f.a.SaveCredential(f.credential))
	testassert.NoErr(t, testassert.ErrOf(f.a.PublishCommit(t.Context(), wt.Path, task.TaskID, f.commit, f.credential)))
	task, err = f.a.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "review", DeliveryCommit: f.commit}, f.credential.Claim())
	testassert.NoErr(t, err)
	f.closeReviewPlan(task)
	testassert.NoErr(t, testassert.ErrOf(f.b.FetchDelivery(t.Context(), f.second, f.task.TaskID, f.commit)))
	deliveryGit(t, f.second, "fetch", "-q", "origin")
	f.pickOnTarget(mid, f.commit)

	// Confirm the replayed commits on origin/v2 do not contain the original tip.
	deliveryGit(t, f.first, "fetch", "-q", "origin")
	check := exec.CommandContext(t.Context(), "git", "-C", f.first, "merge-base", "--is-ancestor", f.commit, "origin/v2")
	testassert.Err(t, check.Run(), "fixture setup error: original tip is unexpectedly an ancestor of origin/v2")

	result, err := f.a.Integrate(t.Context(), f.first, f.options("replayed-move-done"))
	testassert.NoErr(t, err)
	testassert.Eq(t, result.Request.Containment, api.IntegrationReplayed, "integration containment")

	current, err := f.a.Project.Show(t.Context(), f.task.TaskID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(f.a.Project.PutDocument(t.Context(), "", f.task.TaskID, api.Document{Path: "report.md", Text: "Completed via replayed integration.", ExpectedRevision: current.Revision}, f.credential.Claim())))

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(remote.EnvClientHome, f.a.Home)
	t.Setenv(config.EnvConfig, cfgPath)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.Server.URL = f.a.ServerURL
	cfg.Project.Name = f.a.Info.Name
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))

	owned := []string{
		api.DeliveryRef(f.a.Info.ID, f.task.TaskID, f.credential.Generation, f.commit),
		result.SourceRef,
	}
	before := f.evidenceRefs()
	for _, ref := range owned {
		testassert.True(t, slices.Contains(before, ref), "fixture lacks evidence ref %s in %v", ref, before)
	}

	return &replayedMoveFixture{integrationFixture: f, worktree: wt, evidenceRefs: owned}
}

func (rf *replayedMoveFixture) branchExists(t *testing.T) bool {
	t.Helper()
	return deliveryGit(t, rf.first, "for-each-ref", "--format=%(refname)", "refs/heads/"+rf.worktree.Branch) != ""
}

func (rf *replayedMoveFixture) assertEvidenceRemoved(t *testing.T) {
	t.Helper()
	after := rf.integrationFixture.evidenceRefs()
	for _, ref := range rf.evidenceRefs {
		testassert.False(t, slices.Contains(after, ref), "evidence ref %s survived move done (remaining=%v)", ref, after)
	}
}

type moveJSONEnvelope struct {
	TaskID   string `json:"task_id"`
	State    string `json:"state"`
	Replayed bool   `json:"replayed"`
	Notices  []struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"notices"`
}

func decodeMoveJSON(t *testing.T, out string) moveJSONEnvelope {
	t.Helper()
	env := testkit.UnmarshalJSON[moveJSONEnvelope](t, []byte(out))
	return env
}

func TestMoveDoneReclaimsReplayedWorktreeBeforeCleaningEvidence(t *testing.T) {
	rf := newReplayedMoveFixture(t)
	registerMoveProbe(t, "stopped")
	t.Chdir(rf.first)

	code, stdout, stderr := runService(remote.NewMoveCommand, "--json", rf.task.TaskID, "done", "--result", "completed")
	testassert.Eq(t, code, 0, "move done failed: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	env := decodeMoveJSON(t, stdout)
	testassert.False(t, env.TaskID != rf.task.TaskID || env.State != "done" || env.Replayed, "unexpected json result: %+v", env)
	for _, notice := range env.Notices {
		testassert.False(t, notice.Code == "worktree_kept" || notice.Code == "worktree_reclaim_failed" || notice.Code == "worktree_reclaim_pending" || notice.Code == "evidence_cleanup", "unexpected cleanup notice %+v", notice)
	}
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(rf.worktree.Path))), "replayed worktree survived move done")
	testassert.False(t, rf.branchExists(t), "local task branch %s survived move done", rf.worktree.Branch)
	// After reclaimAfterDone deleted recorded (worktree.Path), CleanTaskEvidence
	// fell back to cwd (rf.first) through completionCheckout and removed all refs.
	rf.assertEvidenceRemoved(t)
}

func TestMoveDoneOutsideRepositoryKeepsWorktreeAndCleansEvidence(t *testing.T) {
	rf := newReplayedMoveFixture(t)
	registerMoveProbe(t, "stopped")
	t.Chdir(t.TempDir())

	code, stdout, stderr := runService(remote.NewMoveCommand, "--json", rf.task.TaskID, "done", "--result", "completed")
	testassert.Eq(t, code, 0, "move done outside repo failed: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	env := decodeMoveJSON(t, stdout)
	testassert.False(t, env.TaskID != rf.task.TaskID || env.State != "done", "unexpected json result: %+v", env)
	for _, notice := range env.Notices {
		testassert.False(t, notice.Code == "evidence_cleanup" || notice.Code == "worktree_kept" || notice.Code == "worktree_reclaim_failed", "unexpected notice %+v", notice)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(rf.worktree.Path)), "worktree should stay when move runs outside repository")
	testassert.True(t, rf.branchExists(t), "branch should stay when move runs outside repository")
	// CleanTaskEvidence still located the repository through recorded (worktree.Path).
	rf.assertEvidenceRemoved(t)
}

func TestMoveDoneKeepsProtectedWorktreeAndStillCleansEvidence(t *testing.T) {
	cases := []struct {
		name          string
		probe         string
		prepare       func(t *testing.T, rf *replayedMoveFixture)
		wantNotice    string
		wantSubstring string
	}{
		{
			name:  "dirty worktree",
			probe: "stopped",
			prepare: func(t *testing.T, rf *replayedMoveFixture) {
				testassert.NoErr(t, os.WriteFile(filepath.Join(rf.worktree.Path, "untracked.txt"), []byte("draft\n"), 0o600))
			},
			wantNotice:    "worktree_kept",
			wantSubstring: config.Text("gc.client_dirty"),
		},
		{
			name:          "running executor",
			probe:         "alive",
			prepare:       func(*testing.T, *replayedMoveFixture) {},
			wantNotice:    "worktree_reclaim_pending",
			wantSubstring: "",
		},
		{
			name:  "unintegrated local commit",
			probe: "stopped",
			prepare: func(t *testing.T, rf *replayedMoveFixture) {
				commitFile(t, rf.worktree.Path, "extra-local.txt", "not delivered\n", "Local extra commit")
			},
			wantNotice:    "worktree_kept",
			wantSubstring: "origin/v2",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rf := newReplayedMoveFixture(t)
			c.prepare(t, rf)
			registerMoveProbe(t, c.probe)
			t.Chdir(rf.first)

			code, stdout, stderr := runService(remote.NewMoveCommand, "--json", rf.task.TaskID, "done", "--result", "completed")
			testassert.Eq(t, code, 0, "move done failed: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
			env := decodeMoveJSON(t, stdout)
			testassert.False(t, env.TaskID != rf.task.TaskID || env.State != "done", "unexpected json result: %+v", env)
			var gotNotice bool
			for _, notice := range env.Notices {
				if notice.Code == c.wantNotice {
					testassert.False(t, c.wantSubstring != "" && !strings.Contains(notice.Message, c.wantSubstring), "notice %q = %q, want substring %q", notice.Code, notice.Message, c.wantSubstring)
					gotNotice = true
				}
				testassert.NotEq(t, notice.Code, "evidence_cleanup", "unexpected evidence_cleanup warning")
			}
			testassert.True(t, gotNotice, "expected notice %q in %+v", c.wantNotice, env.Notices)
			testassert.NoErr(t, testassert.ErrOf(os.Stat(rf.worktree.Path)), "protected worktree was removed")
			testassert.True(t, rf.branchExists(t), "protected branch was removed")
			rf.assertEvidenceRemoved(t)
		})
	}
}

type requestReceiptFixture struct {
	sender     *remote.Session
	holder     *client.Project
	grant      api.ClaimGrant
	blockFacts atomic.Bool
}

func newRequestReceiptFixture(t *testing.T, blockFacts bool) *requestReceiptFixture {
	t.Helper()
	f := &requestReceiptFixture{}
	f.blockFacts.Store(blockFacts)
	srv, err := server.Open(server.Options{DataDir: filepath.Join(t.TempDir(), "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	handler := srv.Handler()
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(api.HeaderClientID) == "sender" && strings.HasSuffix(r.URL.Path, "/requests") {
			if r.Method == http.MethodPost {
				// Commit the real domain operation, then lose its response.
				handler.ServeHTTP(httptest.NewRecorder(), r)
			} else if !f.blockFacts.Load() {
				handler.ServeHTTP(w, r)
				return
			}
			w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeInternal, Message: "injected response/facts outage"})
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	holder, err := client.New(httpServer.URL, "holder")
	testassert.NoErr(t, err)
	sender, err := client.New(httpServer.URL, "sender")
	testassert.NoErr(t, err)
	sender.Retries = 0
	info, err := holder.Register(t.Context(), "request-receipt", "")
	testassert.NoErr(t, err)
	f.holder = holder.Project(info.ID)
	card, err := f.holder.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "request-receipt", Title: "Recover a request without repeating delivery", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(card.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	card, err = f.holder.PutDocument(t.Context(), "", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, nil)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(f.holder.Move(t.Context(), "", card.TaskID, api.Move{State: "todo"}, nil)))
	f.grant, err = f.holder.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "holder", ExecutionID: "request-execution", Owner: "codex"})
	testassert.NoErr(t, err)
	home := filepath.Join(t.TempDir(), "client")
	testassert.NoErr(t, os.MkdirAll(home, 0o700))
	f.sender = &remote.Session{ServerURL: httpServer.URL, Client: sender, Project: sender.Project(info.ID), Info: info, Home: home}
	return f
}

func TestRequestReceiptInspectsFactsAfterResponseLoss(t *testing.T) {
	f := newRequestReceiptFixture(t, false)
	input := api.NewCollabRequest{Kind: api.RequestSync, Message: "Inspect the saved request", TargetGeneration: 1}
	result, err := f.sender.SendRequest(t.Context(), "saved-operation", f.grant.Task.TaskID, input, "one-logical-message")
	testassert.False(t, err != nil || result.ID != api.CollaborationRequestID("saved-operation") || result.Status != api.RequestOpen, "fact recovery: %+v %v", result, err)
	requests, err := f.holder.Requests(t.Context(), f.grant.Task.TaskID)
	testassert.False(t, err != nil || len(requests) != 1, "response loss duplicated request: %+v %v", requests, err)
}

func TestRequestReceiptRestartNeverRebindsUncertaintyToSuccessor(t *testing.T) {
	f := newRequestReceiptFixture(t, true)
	logical := "one-logical-message"
	input := api.NewCollabRequest{Kind: api.RequestSync, Message: "Inspect the saved request", TargetGeneration: 1}
	testassert.Err(t, testassert.ErrOf(f.sender.SendRequest(t.Context(), "saved-operation", f.grant.Task.TaskID, input, logical)), "outage was not surfaced")
	proof := client.Claim{Token: f.grant.Token, Generation: f.grant.Claim.Generation}
	testassert.NoErr(t, testassert.ErrOf(f.holder.ObserveAgent(t.Context(), "stopped-fixture", f.grant.Task.TaskID, api.AgentObservation{Status: "stopped"}, proof)))
	state, err := f.holder.ExecutionState(t.Context(), f.grant.Task.TaskID, proof)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(f.holder.Execution(t.Context(), "release-for-successor", f.grant.Task.TaskID, api.ExecutionUpdate{Action: api.ExecutionRelease, ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket, Decision: "holder releases stopped execution for successor", Presence: &api.AgentObservation{Status: "stopped"}}, proof)))
	successor, err := client.New(f.sender.ServerURL, "successor")
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(successor.Project(f.sender.Info.ID).Takeover(t.Context(), "successor", f.grant.Task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "successor", ExecutionID: "new-execution", Owner: "codex", Decision: "explicit successor fixture", ExpectedGeneration: 1})))
	f.blockFacts.Store(false)
	// A fresh process keeps the private operation receipt, not an in-memory key.
	connection, err := client.New(f.sender.ServerURL, "sender")
	testassert.NoErr(t, err)
	connection.Retries = 0
	restarted := &remote.Session{ServerURL: f.sender.ServerURL, Client: connection, Project: connection.Project(f.sender.Info.ID), Info: f.sender.Info, Home: f.sender.Home}
	result, found, err := restarted.RecoverRequest(t.Context(), logical)
	testassert.False(t, err != nil || !found || result.TargetGeneration != 1 || result.Status != api.RequestSuperseded, "uncertainty was rebound: %+v %v %v", result, found, err)
	requests, err := f.holder.Requests(t.Context(), f.grant.Task.TaskID)
	testassert.False(t, err != nil || len(requests) != 1, "recovery submitted to successor: %+v %v", requests, err)
}

type conflictingRequestFacts struct {
	remote.ProjectService
	input api.CollabRequest
}

func (c *conflictingRequestFacts) CreateRequest(_ context.Context, key, task string, in api.NewCollabRequest) (api.CollabRequest, error) {
	c.input = api.CollabRequest{ID: api.CollaborationRequestID(key), TaskID: task, FromClient: "sender", Kind: in.Kind, Message: in.Message, TargetGeneration: in.TargetGeneration, CardRevision: in.CardRevision}
	return c.input, nil
}

func (c *conflictingRequestFacts) Requests(context.Context, string) ([]api.CollabRequest, error) {
	got := c.input
	got.Message = "conflicting fact"
	return []api.CollabRequest{got}, nil
}

func TestRequestReceiptRejectsConflictingFactsAfterSend(t *testing.T) {
	f := newRequestReceiptFixture(t, false)
	svc := &conflictingRequestFacts{ProjectService: f.sender.Project}
	f.sender.Project = svc
	in := api.NewCollabRequest{Kind: api.RequestSync, Message: "original", TargetGeneration: 1}
	got, err := f.sender.SendRequest(t.Context(), "post-conflict", f.grant.Task.TaskID, in, "logical")
	testassert.False(t, err == nil || got.ID != "" || svc.input.ID == "", "conflicting request was accepted: %+v %v", got, err)
}
