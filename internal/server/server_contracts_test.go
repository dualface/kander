package server_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

func postWithProtocol(t *testing.T, f *fixture, path string, protocol int, key string, body any, wantStatus int) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	testassert.NoErr(t, err)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(string(raw)))
	req.Header.Set(api.HeaderClientID, "host-a")
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(protocol))
	if key != "" {
		req.Header.Set(api.HeaderIdempotencyKey, key)
	}
	w := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(w, req)
	testassert.Eq(t, w.Code, wantStatus, "POST %s (proto %d) status = %d, want %d: %s", path, protocol, w.Code, wantStatus, w.Body.String())

	return w
}

func TestServerAssessmentProtocolAndCreation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	base := "/api/v1/projects/" + p.ID()

	w := postWithProtocol(t, f, base+"/tasks", api.ProtocolVersion, "k-new-empty", api.NewTask{Type: "chore", Slug: "p10-empty", Title: "P10 empty", Language: "en"}, http.StatusCreated)

	var created api.Task
	testassert.NoErr(t, json.Unmarshal(w.Body.Bytes(), &created))
	testassert.Contains(t, created.Text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "protocol 10 missing empty assessment lines:\n%s", created.Text)

	w = postWithProtocol(t, f, base+"/tasks", api.ProtocolVersion, "k-new-fields", api.NewTask{Type: "feature", Slug: "p10-fields", Title: "P10 fields", Language: "en", Difficulty: "hard", Risk: "high", Scale: "M"}, http.StatusCreated)
	testassert.NoErr(t, json.Unmarshal(w.Body.Bytes(), &created))
	testassert.False(t, board.MetadataFrom(created.Text, board.FieldSize) != "large" || board.MetadataFrom(created.Text, board.FieldDifficulty) != "hard" || board.MetadataFrom(created.Text, board.FieldRisk) != "high" || board.MetadataFrom(created.Text, board.FieldScale) != "M", "unexpected created card:\n%s", created.Text)

	w = postWithProtocol(t, f, base+"/tasks", api.ProtocolVersion, "k-new-bad", api.NewTask{Type: "chore", Slug: "p10-bad", Title: "P10 bad", Language: "en", Difficulty: "impossible"}, http.StatusBadRequest)

	var apiErr api.Error
	if err := json.Unmarshal(w.Body.Bytes(), &apiErr); err != nil || apiErr.Code != api.CodeInvalidRequest {
		t.Fatalf("expected invalid_request, got %s", w.Body.String())
	}

	w = postWithProtocol(t, f, base+"/tasks", 9, "k-new-p9", api.NewTask{Type: "chore", Slug: "p9-legacy", Title: "P9 legacy", Language: "en"}, http.StatusCreated)
	testassert.NoErr(t, json.Unmarshal(w.Body.Bytes(), &created))
	testassert.False(t, strings.Contains(created.Text, "- DIFFICULTY:") || strings.Contains(created.Text, "- RISK:") || strings.Contains(created.Text, "- SCALE:"), "protocol 9 peer should receive legacy template:\n%s", created.Text)

	w = postWithProtocol(t, f, base+"/tasks", 9, "k-new-p9-bad", api.NewTask{Type: "chore", Slug: "p9-fields", Title: "P9 fields", Language: "en", Difficulty: "standard"}, http.StatusPreconditionFailed)

	if err := json.Unmarshal(w.Body.Bytes(), &apiErr); err != nil || apiErr.Code != api.CodeProtocolIncompatible {
		t.Fatalf("expected protocol_incompatible, got %s", w.Body.String())
	}
}

func TestServerAssessmentImportProtocol(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	base := "/api/v1/projects/" + p.ID()

	makeSnap := func(num int) json.RawMessage {
		snap, err := issue.BuildImportSnapshot(issue.IssueSnapshot{
			Repository: issue.Repository{Host: "github.com", Owner: "acme", Name: "demo", URL: "https://github.com/acme/demo"},
			Number:     num,
			Title:      "Issue title",
			State:      "open",
			Author:     "alice",
			CreatedAt:  time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
			UpdatedAt:  time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
			Body:       "Body",
		})
		testassert.NoErr(t, err)

		raw, err := issue.MarshalImportSnapshot(snap)
		testassert.NoErr(t, err)

		return raw
	}

	w := postWithProtocol(t, f, base+"/issues/import", api.ProtocolVersion, "k-imp-10", api.IssueImport{Snapshot: makeSnap(101), Type: "bug", Language: "en", Difficulty: "hard", Risk: "high", Scale: "M"}, http.StatusOK)

	var imp issue.ImportResult
	testassert.NoErr(t, json.Unmarshal(w.Body.Bytes(), &imp))

	task, err := p.Show(t.Context(), imp.TaskID)
	testassert.NoErr(t, err)
	testassert.False(t, board.MetadataFrom(task.Text, board.FieldSize) != "large" || board.MetadataFrom(task.Text, board.FieldScale) != "M", "protocol 10 imported card:\n%s", task.Text)

	w = postWithProtocol(t, f, base+"/issues/import", 9, "k-imp-9", api.IssueImport{Snapshot: makeSnap(102), Type: "bug", Language: "en"}, http.StatusOK)
	testassert.NoErr(t, json.Unmarshal(w.Body.Bytes(), &imp))

	task9, err := p.Show(t.Context(), imp.TaskID)
	testassert.NoErr(t, err)
	testassert.NotContains(t, task9.Text, "- DIFFICULTY:", "protocol 9 imported card should not carry assessment lines:\n%s", task9.Text)
}

func TestServerPutDocumentDerivedSizeAndReplay(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	ctx := t.Context()

	created, err := p.NewTask(ctx, "", api.NewTask{Type: "feature", Slug: "put-derive", Title: "Put derive", Language: "en"})
	testassert.NoErr(t, err)

	updatedText := strings.Replace(created.Text, "- DIFFICULTY:", "- DIFFICULTY: hard", 1)
	updatedText = strings.Replace(updatedText, "- RISK:", "- RISK: high", 1)
	updatedText = strings.Replace(updatedText, "- SCALE:", "- SCALE: M", 1)

	sum := sha256.Sum256([]byte(updatedText))
	doc := api.Document{Path: "spec.md", Text: updatedText, SHA256: hex.EncodeToString(sum[:]), ExpectedRevision: created.Revision}

	const key = "put-derive-key"
	put := func() api.Task {
		raw, _ := json.Marshal(doc)
		req := httptest.NewRequestWithContext(ctx, http.MethodPut, "/api/v1/projects/"+p.ID()+"/tasks/"+created.TaskID+"/documents/spec.md", strings.NewReader(string(raw)))
		req.Header.Set(api.HeaderClientID, "host-a")
		req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		req.Header.Set(api.HeaderIdempotencyKey, key)
		w := httptest.NewRecorder()
		f.srv.Handler().ServeHTTP(w, req)
		testassert.Eq(t, w.Code, http.StatusOK, "PUT status = %d: %s", w.Code, w.Body.String())

		var out api.Task
		testassert.NoErr(t, json.Unmarshal(w.Body.Bytes(), &out))

		return out
	}

	first := put()
	testassert.Eq(t, board.MetadataFrom(first.Text, board.FieldSize), "large", "first PUT did not derive SIZE=large:\n%s", first.Text)

	second := put()
	testassert.False(t, second.Revision != first.Revision || second.Text != first.Text, "replay mismatch: first rev=%d second rev=%d", first.Revision, second.Revision)
}

func branchPolicy(mode string) enforcedPolicy {
	return enforcedPolicy{mode: mode, smallPMQA: "auto", largePM: "auto"}
}

func wantSnapshot(t *testing.T, what string, got *api.BranchSnapshot, mode string, revision uint64, scope string) {
	t.Helper()
	testassert.False(t, got == nil || *got != (api.BranchSnapshot{BranchMode: mode, PolicyRevision: revision, Scope: scope}), "%s: want %s/%d/%s, got %+v", what, mode, revision, scope, got)
}

func TestFirstClaimFixesTheBranchSnapshotOfACard(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	first := putPolicy(t, p, branchPolicy("main-only"))
	task := todoTask(t, p, "snapshot-card")
	grant, err := claimFor(t, p, "", task.TaskID, "exec-first", first, "main-develop")
	testassert.NoErr(t, err)

	wantSnapshot(t, "grant", grant.Claim.BranchSnapshot, "main-only", first, api.BranchSnapshotTask)
	putPolicy(t, p, branchPolicy("main-develop"))
	shown, err := p.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)

	wantSnapshot(t, "show after a policy change", shown.Claim.BranchSnapshot, "main-only", first, api.BranchSnapshotTask)

	f.clock.advance(91 * time.Second)
	next, err := p.Takeover(t.Context(), "", task.TaskID, api.ClaimRequest{ClientID: "host-a", ExecutionID: "exec-second", Owner: "claude", Decision: "takeover fixture", ExpectedGeneration: grant.Claim.Generation, ExpectedRevision: shown.Revision, PolicyRevision: first, BranchMode: "main-develop"})
	testassert.NoErr(t, err, "takeover with an old policy revision")

	wantSnapshot(t, "takeover", next.Claim.BranchSnapshot, "main-only", first, api.BranchSnapshotTask)
}

func TestFirstClaimWithoutPolicyTakesTheReportedBranchMode(t *testing.T) {
	t.Parallel()
	p := newFixture(t).project("host-a")
	task := todoTask(t, p, "reported-mode")
	for _, mode := range []string{"", "trunk"} {
		_, err := claimFor(t, p, "", task.TaskID, "exec-"+mode, 0, mode)
		refusal(t, err, api.CodeInvalidRequest, http.StatusBadRequest, "", "branch_mode")
	}
	grant, err := claimFor(t, p, "", task.TaskID, "exec-reported", 0, "main-only")
	testassert.NoErr(t, err)

	wantSnapshot(t, "grant", grant.Claim.BranchSnapshot, "main-only", 0, api.BranchSnapshotTask)
}

func TestStaleFirstClaimWritesNothing(t *testing.T) {
	english(t)
	p := newFixture(t).project("host-a")
	old := putPolicy(t, p, branchPolicy("main-develop"))
	current := putPolicy(t, p, branchPolicy("main-only"))
	task := todoTask(t, p, "stale-claim")
	_, err := claimFor(t, p, "claim-key", task.TaskID, "exec-stale", old, "main-develop")
	refusal(t, err, api.CodePolicyRevisionStale, http.StatusConflict, "", "revision 2")
	shown, err := p.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || shown.State != "todo" || shown.Claim != nil, "stale claim wrote: %+v %v", shown, err)

	grant, err := claimFor(t, p, "claim-key", task.TaskID, "exec-stale", current, "main-develop")
	testassert.NoErr(t, err, "resend with the current revision")

	wantSnapshot(t, "grant", grant.Claim.BranchSnapshot, "main-only", current, api.BranchSnapshotTask)
	putPolicy(t, p, branchPolicy("main-develop"))
	replay, err := claimFor(t, p, "claim-key", task.TaskID, "exec-stale", current, "main-develop")
	testassert.False(t, err != nil || replay.Claim.Generation != grant.Claim.Generation, "replay of the done receipt: %+v %v", replay, err)
}

func TestGroupClaimFixesTheSnapshotOfTheGroupForItsMembers(t *testing.T) {
	english(t)
	p := newFixture(t).project("host-a")
	first := putPolicy(t, p, branchPolicy("main-develop"))
	request := groupRequest(t, p)
	request.PolicyRevision, request.BranchMode = first, "main-only"
	grant, err := p.ClaimGroup(t.Context(), "", request.Request.GroupID, request, nil)
	testassert.NoErr(t, err)

	wantSnapshot(t, "group grant", grant.Claim.BranchSnapshot, "main-develop", first, api.BranchSnapshotGroup)

	second := putPolicy(t, p, branchPolicy("main-only"))
	view, err := p.Group(t.Context(), request.Request.GroupID)
	testassert.NoErr(t, err)

	wantSnapshot(t, "group view after a policy change", view.Claim.BranchSnapshot, "main-develop", first, api.BranchSnapshotGroup)
	member := request.Request.Members[0]
	memberGrant, err := claimFor(t, p, "", member, "exec-member", first, "main-only")
	testassert.NoErr(t, err, "member claim with an old revision")

	wantSnapshot(t, "member grant", memberGrant.Claim.BranchSnapshot, "main-develop", first, api.BranchSnapshotGroup)
	shown, err := p.Show(t.Context(), member)
	testassert.NoErr(t, err)

	wantSnapshot(t, "member show", shown.Claim.BranchSnapshot, "main-develop", first, api.BranchSnapshotGroup)

	other := todoTask(t, p, "later-group-member", "20261127-later-group")
	later := request
	later.ExecutionID = "later-coordinator"
	later.Request.GroupID, later.Request.Members = "20261127-later-group", []string{other.TaskID}
	_, err = p.ClaimGroup(t.Context(), "later-key", later.Request.GroupID, later, nil)
	refusal(t, err, api.CodePolicyRevisionStale, http.StatusConflict, "")
	later.PolicyRevision = second
	laterGrant, err := p.ClaimGroup(t.Context(), "later-key", later.Request.GroupID, later, nil)
	testassert.NoErr(t, err)

	wantSnapshot(t, "later group", laterGrant.Claim.BranchSnapshot, "main-only", second, api.BranchSnapshotGroup)
}

func TestFirstClaimWithPolicyStillNeedsTheReportedBranchMode(t *testing.T) {
	english(t)
	p := newFixture(t).project("host-a")
	revision := putPolicy(t, p, branchPolicy("main-only"))
	task := todoTask(t, p, "policy-reported-mode")
	for _, mode := range []string{"", "trunk"} {
		_, err := claimFor(t, p, "card-"+mode, task.TaskID, "exec-"+mode, revision, mode)
		refusal(t, err, api.CodeInvalidRequest, http.StatusBadRequest, "", "branch_mode")
	}
	if shown, err := p.Show(t.Context(), task.TaskID); err != nil || shown.State != "todo" || shown.Claim != nil {
		t.Fatalf("a refused claim wrote: %+v %v", shown, err)
	}
	grant, err := claimFor(t, p, "card-reported", task.TaskID, "exec-reported", revision, "main-develop")
	testassert.NoErr(t, err)

	wantSnapshot(t, "grant", grant.Claim.BranchSnapshot, "main-only", revision, api.BranchSnapshotTask)

	request := groupRequest(t, p)
	request.PolicyRevision, request.BranchMode = revision, ""
	_, err = p.ClaimGroup(t.Context(), "group-empty", request.Request.GroupID, request, nil)
	refusal(t, err, api.CodeInvalidRequest, http.StatusBadRequest, "", "branch_mode")
	if view, err := p.Group(t.Context(), request.Request.GroupID); err != nil || view.Claim != nil {
		t.Fatalf("a refused group claim wrote: %+v %v", view.Claim, err)
	}
	request.BranchMode = "main-develop"
	groupGrant, err := p.ClaimGroup(t.Context(), "group-reported", request.Request.GroupID, request, nil)
	testassert.NoErr(t, err)

	wantSnapshot(t, "group grant", groupGrant.Claim.BranchSnapshot, "main-only", revision, api.BranchSnapshotGroup)
	member, err := claimFor(t, p, "member-empty", request.Request.Members[0], "exec-member", revision, "")
	testassert.NoErr(t, err, "a member claim, which creates no snapshot, needs a branch mode")

	wantSnapshot(t, "member grant", member.Claim.BranchSnapshot, "main-only", revision, api.BranchSnapshotGroup)
}

func TestPutDocumentReplaysConflictAfterRevisionCatchesUp(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := newFixture(t).project("host-a")
	card, err := p.NewTask(ctx, "", api.NewTask{Type: "feature", Slug: "doc-retry", Title: "Document retry", Language: "en"})
	testassert.NoErr(t, err)

	now := api.Document{Path: "spec.md", Text: card.Text, ExpectedRevision: card.Revision}
	future := now
	future.ExpectedRevision++
	put := func(key string, doc api.Document) (api.Task, error) {
		return p.PutDocument(ctx, key, card.TaskID, doc, nil)
	}

	_, err = put("future", future)
	refusal(t, err, api.CodeRevisionConflict, http.StatusConflict, "board.transaction_conflict")
	first := err.Error()
	_, err = put("future", now)
	refusal(t, err, api.CodeIdempotencyMismatch, http.StatusUnprocessableEntity, "")
	advanced, err := put("advance", now)
	testassert.False(t, err != nil || advanced.Revision != future.ExpectedRevision, "advance = (rev=%d, err=%v)", advanced.Revision, err)

	_, err = put("future", future)
	refusal(t, err, api.CodeRevisionConflict, http.StatusConflict, "board.transaction_conflict")
	if replay := err.Error(); replay != first {
		t.Fatalf("replayed refusal = %+v, want %+v", replay, first)
	}
	updated, err := put("fresh", future)
	testassert.False(t, err != nil || updated.Revision != advanced.Revision+1, "new key = (rev=%d, err=%v)", updated.Revision, err)
}

func TestDocumentReceiptsWaitForServerReadiness(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	var closeAtAuth atomic.Pointer[server.Server]
	f := newFixtureWithHooks(t, server.Hooks{Authorize: func(_ context.Context, r server.Request) error {
		if r.Method == http.MethodPut {
			if srv := closeAtAuth.Swap(nil); srv != nil {
				return srv.Close()
			}
		}
		return nil
	}})
	p := f.project("host-a")
	task := backlogTask(t, p, "document-ready")
	doc := api.Document{Path: "spec.md", Text: task.Text, ExpectedRevision: task.Revision}
	put := func(key string) (api.Task, error) {
		return p.PutDocument(ctx, key, task.TaskID, doc, nil)
	}
	accepted, err := put("success")
	testassert.NoErr(t, err)

	_, conflict := put("conflict")
	refusal(t, conflict, api.CodeRevisionConflict, http.StatusConflict, "board.transaction_conflict")
	next, err := p.PutDocument(ctx, "advance", task.TaskID, api.Document{Path: doc.Path, Text: accepted.Text, ExpectedRevision: accepted.Revision}, nil)
	testassert.NoErr(t, err)

	c, err := client.New(f.http.URL, "host-a")
	testassert.NoErr(t, err)

	c.Retries = 0
	p = c.Project(p.ID())
	closeAtAuth.Store(f.srv)
	_, err = put("success")
	refusal(t, err, api.CodeNotReady, http.StatusServiceUnavailable, "", "server is shutting down")
	f.srv = nil
	for _, key := range []string{"success", "conflict"} {
		_, err := put(key)
		refusal(t, err, api.CodeNotReady, http.StatusServiceUnavailable, "")
	}
	f.stop()

	p = start(t, f.dir, f.clock).project("host-a")
	replayed, err := put("success")
	testassert.False(t, err != nil || replayed.Revision != accepted.Revision || replayed.Text != accepted.Text, "success replay = (rev=%d, err=%v), want original revision %d", replayed.Revision, err, accepted.Revision)

	_, err = put("conflict")
	refusal(t, err, api.CodeRevisionConflict, http.StatusConflict, "board.transaction_conflict")
	testassert.Eq(t, err.Error(), conflict.Error(), "replayed conflict = %v, want %v", err, conflict)

	current, err := p.Show(ctx, task.TaskID)
	testassert.False(t, err != nil || current.Revision != next.Revision, "current revision = %d, err=%v, want %d", current.Revision, err, next.Revision)
}

func policyEvents(t *testing.T, p *client.Project, cursor string) ([]api.Event, string) {
	t.Helper()
	page, err := p.Events(t.Context(), cursor, 0)
	testassert.NoErr(t, err)
	testassert.False(t, page.Reset && cursor != "", "the event cursor %s was reset", cursor)

	var out []api.Event
	for _, e := range page.Events {
		if e.Kind == api.EventProjectPolicyChanged {
			out = append(out, e)
		}
	}
	return out, page.Cursor
}

func TestPolicyWriteAppendsOneChangeEventWithTheNewRevision(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	_, cursor := policyEvents(t, p, "")
	if page, err := p.Events(t.Context(), cursor, 0); err != nil || page.PolicyEpoch != "" || page.PolicyRevision != 0 {
		t.Fatalf("an unset policy shows %q/%d on the event page: %v", page.PolicyEpoch, page.PolicyRevision, err)
	}
	first := putPolicy(t, p, requiredPMQA())
	second := putPolicy(t, p, enforcedPolicy{mode: "main-only", smallPMQA: "auto", largePM: "auto"})
	events, _ := policyEvents(t, p, cursor)
	testassert.False(t, len(events) != 2 || events[0].Revision != first || events[1].Revision != second, "policy events %+v, want revisions %d and %d", events, first, second)

	for _, e := range events {
		testassert.False(t, e.TaskID != "" || e.GroupID != "" || e.State != "", "a policy event names a resource: %+v", e)
	}

	current, err := p.Policy(t.Context())
	testassert.NoErr(t, err)

	page, err := p.Events(t.Context(), cursor, 0)
	testassert.False(t, err != nil || page.PolicyEpoch != current.Epoch || page.PolicyRevision != second, "event page policy %q/%d %v, want %q/%d", page.PolicyEpoch, page.PolicyRevision, err, current.Epoch, second)
}

func TestPolicyWriteThatFailsOrRepeatsAppendsNoEvent(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	revision := putPolicy(t, p, requiredPMQA())
	current, err := p.Policy(t.Context())
	testassert.NoErr(t, err)

	_, cursor := policyEvents(t, p, "")
	expectCode(t, testassert.ErrOf(p.PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: revision - 1, Values: current.Values})), api.CodePolicyRevisionConflict)

	bad := json.RawMessage(strings.Replace(string(current.Values), `"main-develop"`, `"trunk"`, 1))
	expectCode(t, testassert.ErrOf(p.PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: revision, Values: bad})), api.CodeInvalidRequest)

	if events, _ := policyEvents(t, p, cursor); len(events) != 0 {
		t.Fatalf("refused writes appended %+v", events)
	}

	write := api.PolicyWrite{ExpectedRevision: revision, Values: current.Values}
	written, err := p.PutPolicy(t.Context(), "policy-retry-key", write)
	testassert.NoErr(t, err)

	again, err := p.PutPolicy(t.Context(), "policy-retry-key", write)
	testassert.False(t, err != nil || again.Revision != written.Revision, "retry answered %+v %v, want revision %d", again, err, written.Revision)

	events, _ := policyEvents(t, p, cursor)
	testassert.False(t, len(events) != 1 || events[0].Revision != written.Revision, "one write and its retry appended %+v", events)
}

func TestLeaseRenewalsCarryTheCurrentPolicyVersion(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	member, taskGrant := integrationTask(t, f, p, "host-a", "renew-policy")
	taskProof := client.Claim{Token: taskGrant.Token, Generation: taskGrant.Claim.Generation}
	integration, err := p.ClaimIntegration(t.Context(), "", integrationInput(t, p, member, taskGrant.Claim.ExecutionID, "renew-policy-target"), taskProof)
	testassert.NoErr(t, err)

	integrationProof := client.Claim{Token: integration.Token, Generation: integration.Integration.Generation}
	request := groupRequest(t, p)
	group, err := p.ClaimGroup(t.Context(), "", request.Request.GroupID, request, nil)
	testassert.NoErr(t, err)

	groupProof := client.Claim{Token: group.Token, Generation: group.Claim.Generation}
	renewals := map[string]func() (api.Renewal, error){
		"task":  func() (api.Renewal, error) { return p.Renew(t.Context(), member.TaskID, taskProof) },
		"group": func() (api.Renewal, error) { return p.RenewGroup(t.Context(), request.Request.GroupID, groupProof) },
		"integration": func() (api.Renewal, error) {
			return p.RenewIntegration(t.Context(), integration.Integration.ID, integrationProof)
		},
	}
	check := func(epoch string, revision uint64) {
		t.Helper()
		f.clock.advance(16 * time.Second)
		for kind, renew := range renewals {
			renewal, err := renew()
			testassert.NoErr(t, err, "%s renewal: %v", kind, err)
			testassert.False(t, renewal.PolicyEpoch != epoch || renewal.PolicyRevision != revision, "%s renewal carries policy %q/%d, want %q/%d", kind, renewal.PolicyEpoch, renewal.PolicyRevision, epoch, revision)
		}
	}
	check("", 0)
	putPolicy(t, p, requiredPMQA())
	putPolicy(t, p, requiredPMQA())
	current, err := p.Policy(t.Context())
	testassert.NoErr(t, err)

	check(current.Epoch, 2)
}

func hostConflict(t *testing.T, h *orderHost) string {
	t.Helper()
	list, err := h.c.Hosts(t.Context())
	testassert.False(t, err != nil || len(list.Hosts) != 1, "hosts = %+v %v", list, err)

	return list.Hosts[0].Conflict
}

func withWorker(h *orderHost, workerID string) *orderHost {
	other := *h
	other.hb.WorkerID = workerID
	return &other
}

func TestHostHeartbeatReplacingWorkerIsNoConflict(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	w1 := f.host("c-000000000001-hostb", "hostb")
	w1.beat()
	w2 := withWorker(w1, "w-restarted")
	for range 3 {
		f.clock.advance(20 * time.Second)
		if got := w2.beat().Host.Conflict; got != "" {
			t.Fatalf("heartbeat conflict = %q", got)
		}
		if got := hostConflict(t, w1); got != "" {
			t.Fatalf("listed conflict = %q", got)
		}
	}
}

func TestHostConflictPassesAfterTheWindow(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	w1 := f.host("c-000000000001-hostb", "hostb")
	w2 := withWorker(w1, "w-second")
	w1.beat()
	w2.beat()
	if got := w1.beat().Host.Conflict; got != api.ConflictClientID {
		t.Fatalf("conflict = %q", got)
	}

	f.clock.advance(api.HostOnlineWindow - time.Second)
	w1.beat()
	if got := hostConflict(t, w1); got != api.ConflictClientID {
		t.Fatalf("conflict before the window passed = %q", got)
	}
	f.clock.advance(time.Second)
	if got := hostConflict(t, w1); got != "" {
		t.Fatalf("conflict after the window = %q", got)
	}
}

func TestHostHeartbeatStaleWorkerReturnIsNoConflict(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	w1 := f.host("c-000000000001-hostb", "hostb")
	w2 := withWorker(w1, "w-second")
	w1.beat()
	f.clock.advance(10 * time.Second)
	w2.beat()

	f.clock.advance(api.HostOnlineWindow - 10*time.Second)
	if got := w1.beat().Host.Conflict; got != "" {
		t.Fatalf("conflict = %q", got)
	}
}

func TestHostConflictSurvivesRestart(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	w1 := f.host("c-000000000001-hostb", "hostb")
	w1.beat()
	withWorker(w1, "w-second").beat()

	dir, clock := f.dir, f.clock
	f.stop()
	f = start(t, dir, clock)
	f.clock.advance(5 * time.Second)
	again := f.host("c-000000000001-hostb", "hostb")
	if got := again.beat().Host.Conflict; got != api.ConflictClientID {
		t.Fatalf("conflict after restart = %q", got)
	}
}

func TestHostHeartbeatLoadsOldHostsFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	w1 := f.host("c-000000000001-hostb", "hostb")
	w1.beat()
	dir, clock := f.dir, f.clock
	f.stop()

	path := filepath.Join(dir, "hosts.json")
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)

	var reg struct {
		Hosts []map[string]json.RawMessage `json:"hosts"`
	}
	if err := json.Unmarshal(data, &reg); err != nil || len(reg.Hosts) != 1 {
		t.Fatalf("hosts.json = %s %v", data, err)
	}
	if _, ok := reg.Hosts[0]["recent_workers"]; !ok {
		t.Fatalf("hosts.json has no recent worker IDs: %s", data)
	}
	delete(reg.Hosts[0], "recent_workers")
	if data, err = json.Marshal(reg); err != nil {
		t.Fatal(err)
	}
	testassert.NoErr(t, os.WriteFile(path, data, 0o600))

	f = start(t, dir, clock)
	f.clock.advance(5 * time.Second)
	again := f.host("c-000000000001-hostb", "hostb")
	if got := hostConflict(t, again); got != "" {
		t.Fatalf("conflict after loading = %q", got)
	}
	if got := withWorker(again, "w-upgraded").beat().Host.Conflict; got != "" {
		t.Fatalf("conflict of a new worker ID = %q", got)
	}
}
