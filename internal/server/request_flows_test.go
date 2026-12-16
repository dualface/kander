package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestDispatchRequestIdentityIsUniqueAndUsesServiceDeadline(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	holder, sender := f.project("host-a"), f.project("host-b")
	card := todoTask(t, holder, "unique-dispatch-proposal")
	grant, err := claim(t, holder, card.TaskID, "host-a")
	testassert.NoErr(t, err)

	intent := board.DispatchInput{ID: "unique-proposal", TaskID: card.TaskID, Kind: "sync", Base: strings.Repeat("a", 40), Message: "Inspect the synchronized commit"}
	input := api.NewCollabRequest{Kind: api.RequestSync, Message: intent.Message, Dispatch: &intent, CardRevision: grant.Task.Revision, TargetGeneration: grant.Claim.Generation, AcceptWithin: api.DurationOf(120 * time.Second)}
	first, err := sender.CreateRequest(t.Context(), "first-http-key", card.TaskID, input)
	testassert.NoErr(t, err)
	testassert.False(t, !first.Dispatch.CreatedAt.Equal(f.clock.now()) || !first.Dispatch.ConfirmBy.Equal(f.clock.now().Add(120*time.Second)), "client clock determined deadline: %+v", first)

	second, err := sender.CreateRequest(t.Context(), "second-http-key", card.TaskID, input)
	testassert.False(t, err != nil || second.ID != first.ID, "retry duplicated proposal: %+v %v", second, err)

	changed := intent
	changed.Message = "Different proposed work"
	other := input
	other.Dispatch, other.Message = &changed, changed.Message
	_, err = sender.CreateRequest(t.Context(), "different-material", card.TaskID, other)
	expectCode(t, err, api.CodeIdempotencyMismatch)
	invalid := input
	invalid.AcceptWithin = 1 << 62
	_, err = sender.CreateRequest(t.Context(), "overflow-window", card.TaskID, invalid)
	expectCode(t, err, api.CodeInvalidRequest)
	f.clock.advance(61 * time.Second)
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	testassert.NoErr(t, testassert.ErrOf(holder.Renew(t.Context(), card.TaskID, proof)))

	f.clock.advance(60 * time.Second)
	_, err = holder.AnswerRequest(t.Context(), "late-reservation", card.TaskID, first.ID, api.CollabAnswer{Status: api.RequestAccepted, ExpectedRevision: first.Revision}, proof)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	requests, err := sender.Requests(t.Context(), card.TaskID)
	testassert.False(t, err != nil || len(requests) != 1, "proposal uniqueness lost: %+v %v", requests, err)
}

func TestServerCreatesNoteAndWrapUpRequests(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	holder, sender := f.project("host-a"), f.project("host-b")
	card := todoTask(t, holder, "note-and-wrap-up")
	grant, err := claim(t, holder, card.TaskID, "host-a")
	testassert.NoErr(t, err)

	gen := grant.Claim.Generation
	note, err := sender.CreateRequest(t.Context(), "note-key", card.TaskID, api.NewCollabRequest{Kind: api.RequestNote, Message: "group branch advanced", TargetGeneration: gen})
	testassert.False(t, err != nil || note.Kind != api.RequestNote || note.Dispatch != nil, "note: %+v %v", note, err)

	wrapUp := board.DispatchInput{ID: "wrap-up-kind", TaskID: card.TaskID, Kind: "wrap-up", Base: strings.Repeat("a", 40), Message: "Wrap up the delivery"}
	proposal := api.NewCollabRequest{Kind: api.RequestWrapUp, Message: wrapUp.Message, Dispatch: &wrapUp, CardRevision: grant.Task.Revision, TargetGeneration: gen, AcceptWithin: api.DurationOf(120 * time.Second)}
	created, err := sender.CreateRequest(t.Context(), "wrap-up-key", card.TaskID, proposal)
	testassert.False(t, err != nil || created.Kind != api.RequestWrapUp || created.Dispatch == nil || created.Dispatch.Kind != "wrap-up", "wrap-up proposal: %+v %v", created, err)

	other := proposal
	other.Kind = api.RequestSync
	again, err := sender.CreateRequest(t.Context(), "wrap-up-retry", card.TaskID, other)
	testassert.False(t, err != nil || again.ID != created.ID || again.Kind != api.RequestWrapUp, "retry with another kind: %+v %v", again, err)

	withDispatch := proposal
	withDispatch.Kind = api.RequestNote
	_, err = sender.CreateRequest(t.Context(), "note-with-dispatch", card.TaskID, withDispatch)
	expectCode(t, err, api.CodeInvalidRequest)
	testassert.Contains(t, err.Error(), "note request carries no dispatch", "note with dispatch: %v", err)

	_, err = sender.CreateRequest(t.Context(), "wrap-up-bare", card.TaskID, api.NewCollabRequest{Kind: api.RequestWrapUp, Message: "bare", TargetGeneration: gen})
	expectCode(t, err, api.CodeInvalidRequest)
	_, err = sender.CreateRequest(t.Context(), "unknown-kind", card.TaskID, api.NewCollabRequest{Kind: "surprise", Message: "x", TargetGeneration: gen})
	expectCode(t, err, api.CodeInvalidRequest)
	testassert.Contains(t, err.Error(), `"surprise"`, "unknown kind is not named: %v", err)

	listed, err := sender.Requests(t.Context(), card.TaskID)
	kinds := map[string]bool{}
	for _, r := range listed {
		kinds[r.Kind] = true
	}
	testassert.False(t, err != nil || len(listed) != 2 || !kinds[api.RequestNote] || !kinds[api.RequestWrapUp], "listed requests: %+v %v", listed, err)
}

func requestRecordPost(t *testing.T, f *fixture, project, key, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/projects/"+project+"/tasks", strings.NewReader(body))
	req.Header.Set(api.HeaderClientID, "host-a")
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	req.Header.Set(api.HeaderIdempotencyKey, key)
	w := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(w, req)
	testassert.Eq(t, w.Code, status, "create status = %d, want %d: %.800s", w.Code, status, w.Body.String())

	return w
}

func TestRequestRecordCreationReceiptEventAndProjection(t *testing.T) {
	t.Parallel()
	f := newFixtureWithHooks(t, server.Hooks{Attribution: func(context.Context) (string, bool) { return "Alice", true }})
	p := f.project("host-a")
	ctx := t.Context()
	ordinary, err := p.NewTask(ctx, "", api.NewTask{Type: "feature", Slug: "ordinary", Title: "Ordinary"})
	testassert.NoErr(t, err)

	before, err := p.List(ctx, "")
	testassert.NoErr(t, err)

	const original = " 用户原话 \r\n## DISCUSSION\r\nSELF_REVIEW: x\r\n- OWNER: x\r\n```\r\n\ttext\r\n``` 最后一行 "
	input := api.NewTask{Type: "feature", Slug: "request", Title: "Request", Submitter: "ignored", Description: original}
	raw, err := json.Marshal(input)
	testassert.NoErr(t, err)

	const key = "request-creation"
	res := requestRecordPost(t, f, p.ID(), key, string(raw), http.StatusCreated)
	var created api.Task
	testassert.NoErr(t, json.Unmarshal(res.Body.Bytes(), &created))
	testassert.False(t, created.State != "backlog" || created.Revision != 1 || !strings.Contains(board.CardHeader(created.Text), "- SUBMITTER: Alice\n- REQUEST: request.md\n"), "unexpected created card: %+v", created)

	headings := regexp.MustCompile(`(?m)^## [^\n]+`)
	discussion, _ := board.SectionBody(created.Text, board.SectionDiscussion)
	testassert.False(t, !slices.Equal(headings.FindAllString(created.Text, -1), headings.FindAllString(ordinary.Text, -1)) || strings.Contains(discussion, "SELF_REVIEW") || board.MetadataFrom(created.Text, board.FieldOwner) != "", "request text affected the contract:\n%s", created.Text)

	doc, err := p.Document(ctx, created.TaskID, "request.md")
	testassert.False(t, err != nil || doc.Text != strings.ReplaceAll(original, "\r\n", "\n") || doc.ExpectedRevision != created.Revision, "request document = %+v, %v", doc, err)

	replay := requestRecordPost(t, f, p.ID(), key, string(raw), http.StatusCreated)
	testassert.Eq(t, replay.Body.String(), res.Body.String(), "replayed response changed: %s -> %s", res.Body, replay.Body)

	input.Description += "different"
	raw, err = json.Marshal(input)
	testassert.NoErr(t, err)

	mismatch := requestRecordPost(t, f, p.ID(), key, string(raw), http.StatusUnprocessableEntity)
	assertRequestRecordError(t, mismatch.Body.Bytes(), api.CodeIdempotencyMismatch, "")

	list, err := p.List(ctx, "")
	testassert.False(t, err != nil || len(list.Tasks) != 2, "list after replay: %+v, %v", list, err)

	want := map[string]bool{ordinary.TaskID: false, created.TaskID: true}
	for _, item := range list.Tasks {
		isRequest, ok := want[item.TaskID]
		testassert.False(t, !ok || item.Request != isRequest, "unexpected list row: %+v", item)

		access, err := f.srv.TaskAccess(ctx, p.ID(), item.TaskID)
		testassert.False(t, err != nil || access.Request != isRequest, "unexpected task access: %+v, %v", access, err)
	}
	page, err := p.Events(ctx, before.Cursor, 0)
	testassert.False(t, err != nil || page.Reset || len(page.Events) != 1 || page.Events[0].Kind != api.EventTaskChanged || page.Events[0].TaskID != created.TaskID || page.Events[0].Revision != created.Revision, "expected exactly one task_changed: %+v, %v", page, err)
}

func assertRequestRecordError(t *testing.T, body []byte, code, boardCode string) {
	t.Helper()
	var result api.Error
	if err := json.Unmarshal(body, &result); err != nil || result.Code != code || result.BoardCode != boardCode {
		t.Fatalf("expected error %s (%s), got %s, %v", code, boardCode, body, err)
	}
}

func TestRequestDescriptionValidation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	for _, tc := range []struct{ name, description string }{
		{"blank", " \t\r\n\u3000"},
		{"large", strings.Repeat("界", 21846) + "\r\n"},
		{"nul", "NUL\x00"},
		{"escape", "ESC\x1b"},
		{"carriage-return", "CR\rtext"},
		{"delete", "DEL\x7f"},
		{"c1", "C1\u0085"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(api.NewTask{Type: "feature", Slug: tc.name, Title: tc.name, Description: tc.description})
			testassert.NoErr(t, err)

			res := requestRecordPost(t, f, p.ID(), tc.name, string(raw), http.StatusBadRequest)
			assertRequestRecordError(t, res.Body.Bytes(), api.CodeInvalidRequest, "board.request_description_invalid")
		})
	}
	invalidUTF8 := requestRecordPost(t, f, p.ID(), "invalid-utf8", "{\"type\":\"feature\",\"slug\":\"invalid-utf8\",\"title\":\"Invalid UTF-8\",\"description\":\"text\xff\"}", http.StatusBadRequest)

	assertRequestRecordError(t, invalidUTF8.Body.Bytes(), api.CodeInvalidRequest, "")
	if list, err := p.List(t.Context(), ""); err != nil || len(list.Tasks) != 0 {
		t.Fatalf("invalid requests created cards: %+v, %v", list, err)
	}

	normalized := "\t" + strings.Repeat("x", 65534) + "\n"
	raw, err := json.Marshal(api.NewTask{Type: "feature", Slug: "boundary", Title: "Boundary", Description: strings.ReplaceAll(normalized, "\n", "\r\n")})
	testassert.NoErr(t, err)

	res := requestRecordPost(t, f, p.ID(), "boundary", string(raw), http.StatusCreated)
	var task api.Task
	testassert.NoErr(t, json.Unmarshal(res.Body.Bytes(), &task))

	if doc, err := p.Document(t.Context(), task.TaskID, "request.md"); err != nil || doc.Text != normalized {
		t.Fatalf("record at limit: %d bytes, %v", len(doc.Text), err)
	}
}

func TestRequestRecordIsManagedAcrossUpdatesAndMoves(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	ctx := t.Context()
	newCard := func(slug, description string) api.Task {
		t.Helper()
		task, err := p.NewTask(ctx, "", api.NewTask{Type: "feature", Slug: slug, Title: slug, Description: description})
		testassert.NoErr(t, err)

		return task
	}
	const (
		marker   = "- REQUEST: request.md\n"
		original = "Original request"
	)
	task := newCard("protected", original)
	plain := newCard("ordinary", "")
	assertManaged := func(task api.Task, path, text, decision string) {
		t.Helper()
		_, err := p.PutDocument(ctx, "", task.TaskID, api.Document{Path: path, Text: text, ExpectedRevision: task.Revision, ContractDecision: decision}, nil)

		var apiErr *api.Error
		testassert.False(t, !errors.As(err, &apiErr) || apiErr.Status != http.StatusUnprocessableEntity || apiErr.Code != api.CodeBoardRejected || apiErr.BoardCode != "board.transaction_managed", "PUT %s, with decision=%t: %v", path, decision != "", err)

		shown, err := p.Show(ctx, task.TaskID)
		testassert.False(t, err != nil || shown.Revision != task.Revision || shown.Text != task.Text, "rejected update changed card: %+v, %v", shown, err)
	}
	for _, decision := range []string{"", "Approve the contract change"} {
		assertManaged(task, "spec.md", strings.Replace(task.Text, marker, "", 1), decision)
		assertManaged(task, "spec.md", strings.Replace(task.Text, marker, "- REQUEST: other.md\n", 1), decision)
		assertManaged(task, "request.md", "replacement", decision)
	}
	assertManaged(task, "request.md", "", "")
	assertManaged(task, "REQUEST.MD", "case variant", "")
	assertManaged(plain, "spec.md", strings.Replace(plain.Text, "- ASSIGNEE:", marker+"- ASSIGNEE:", 1), "")
	testassert.NoErr(t, testassert.ErrOf(p.PutDocument(ctx, "", plain.TaskID, api.Document{Path: "request.md", Text: "ordinary attachment", ExpectedRevision: plain.Revision}, nil)))

	if doc, err := p.Document(ctx, plain.TaskID, "request.md"); err != nil || doc.Text != "ordinary attachment" {
		t.Fatalf("ordinary attachment: %+v, %v", doc, err)
	}
	replacement := strings.Replace(task.Text, "# protected", "# Renamed", 1)
	updated, err := p.PutDocument(ctx, "", task.TaskID, api.Document{Path: "spec.md", Text: replacement, ExpectedRevision: task.Revision}, nil)
	testassert.False(t, err != nil || updated.Text != replacement, "update preserving REQUEST: %+v, %v", updated, err)

	if doc, err := p.Document(ctx, task.TaskID, "request.md"); err != nil || doc.Text != original {
		t.Fatalf("record changed after updates: %+v, %v", doc, err)
	}

	for _, tc := range []struct {
		task          api.Task
		state, result string
	}{
		{updated, "archived", "cancelled"},
		{newCard("trash", original), "trash", "trashed"},
	} {
		moved, err := p.Move(ctx, "", tc.task.TaskID, api.Move{State: tc.state, Result: tc.result, Reason: "Test move", Decision: "test-decision"}, nil)
		testassert.False(t, err != nil || moved.State != tc.state || !strings.Contains(moved.Text, marker), "move into %s: %+v, %v", tc.state, moved, err)

		doc, err := p.Document(ctx, moved.TaskID, "request.md")
		testassert.False(t, err != nil || doc.Text != original, "record after move into %s: %+v, %v", tc.state, doc, err)
	}
}

func TestCollaborationAnswerCASAndSettledStateSurviveRestart(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.project("host-a"), f.project("host-b")
	task := todoTask(t, a, "request-cas")
	grant, err := claim(t, a, task.TaskID, "host-a")
	testassert.NoErr(t, err)

	request, err := b.CreateRequest(t.Context(), "request-cas", task.TaskID, api.NewCollabRequest{Kind: api.RequestFix, Message: "fix the failing case", TargetGeneration: grant.Claim.Generation})
	testassert.NoErr(t, err)

	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	done, err := a.AnswerRequest(t.Context(), "finish-request", task.TaskID, request.ID, api.CollabAnswer{ExpectedRevision: request.Revision, Status: api.RequestDone, Note: "fixed and verified"}, proof)
	testassert.NoErr(t, err)

	_, err = a.AnswerRequest(t.Context(), "late-delivery", task.TaskID, request.ID, api.CollabAnswer{ExpectedRevision: request.Revision, Status: api.RequestAccepted}, proof)
	expectCode(t, err, api.CodeRevisionConflict)
	_, err = a.AnswerRequest(t.Context(), "reopen", task.TaskID, request.ID, api.CollabAnswer{ExpectedRevision: done.Revision, Status: api.RequestAccepted}, proof)
	expectCode(t, err, api.CodeRevisionConflict)
	dir, clock := f.dir, f.clock
	f.stop()
	f = start(t, dir, clock)
	a = f.project("host-a")
	replay, err := a.AnswerRequest(t.Context(), "finish-request", task.TaskID, request.ID, api.CollabAnswer{ExpectedRevision: request.Revision, Status: api.RequestDone, Note: "fixed and verified"}, proof)
	testassert.False(t, err != nil || replay.Revision != done.Revision || replay.Status != api.RequestDone, "answer receipt changed: %+v %v", replay, err)
}

func TestTakeoverSupersedesRequestsInTheClaimTransaction(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.project("host-a"), f.project("host-b")
	task := todoTask(t, a, "request-handoff")
	grant, err := claim(t, a, task.TaskID, "host-a")
	testassert.NoErr(t, err)

	request, err := b.CreateRequest(t.Context(), "", task.TaskID, api.NewCollabRequest{Kind: api.RequestReview, Message: "confirm material", TargetGeneration: grant.Claim.Generation})
	testassert.NoErr(t, err)

	f.clock.advance(90 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(b.Takeover(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "successor", Owner: "codex", Decision: "test explicit handoff", ExpectedGeneration: grant.Claim.Generation})))

	requests, err := b.Requests(t.Context(), task.TaskID)
	testassert.False(t, err != nil || len(requests) != 1 || requests[0].ID != request.ID || requests[0].Status != api.RequestSuperseded || requests[0].Revision != request.Revision+1, "old actionable request survived handoff: %+v %v", requests, err)
}
