package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

const contentKey = "answer-0123456789abcdef0123456789abcdef"

type scopeFixture struct {
	server  *Server
	http    *httptest.Server
	project *project
	holder  *client.Project
	other   *client.Project
	task    string
	proof   client.Claim
	request api.CollabRequest
}

func newScopeFixture(t *testing.T, hooks Hooks) *scopeFixture {
	t.Helper()
	s, err := Open(Options{DataDir: FastTempDir(t), Hooks: hooks, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)

	h := httptest.NewServer(attributedHandler(s.Handler()))
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	holder, task := prepareTodo(t, h.URL)
	proj, err := s.project(holder.ID())
	testassert.NoErr(t, err)

	grant, err := holder.Claim(t.Context(), "", task, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-a", Owner: "claude"})
	testassert.NoErr(t, err)

	c, err := client.New(h.URL, "host-b")
	testassert.NoErr(t, err)

	other := c.Project(holder.ID())
	request, err := other.CreateRequest(t.Context(), "", task, api.NewCollabRequest{Kind: api.RequestFix, Message: "fix the failing case", TargetGeneration: grant.Claim.Generation})
	testassert.NoErr(t, err)

	return &scopeFixture{server: s, http: h, project: proj, holder: holder, other: other, task: task, proof: client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}, request: request}
}

func (f *scopeFixture) answer(note string) api.CollabAnswer {
	return api.CollabAnswer{ExpectedRevision: f.request.Revision, Status: api.RequestDone, Note: note}
}

func (f *scopeFixture) post(t *testing.T, path, key, token string, generation uint64, body any, header ...string) (int, []byte) {
	t.Helper()
	data, err := json.Marshal(body)
	testassert.NoErr(t, err)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.http.URL+"/api/v1/projects/"+f.holder.ID()+path, bytes.NewReader(data))
	testassert.NoErr(t, err)

	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	req.Header.Set(api.HeaderClientID, "host-raw")
	req.Header.Set(api.HeaderIdempotencyKey, key)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set(api.HeaderClaimToken, token)
		req.Header.Set(api.HeaderClaimGen, strconv.FormatUint(generation, 10))
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	testassert.NoErr(t, err)

	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	testassert.NoErr(t, err)

	return resp.StatusCode, raw
}

func (f *scopeFixture) answerPath() string {
	return "/tasks/" + f.task + "/requests/" + f.request.ID + "/answer"
}

func (f *scopeFixture) stored(t *testing.T) api.CollabRequest {
	t.Helper()
	requests, err := f.holder.Requests(t.Context(), f.task)
	testassert.NoErr(t, err)

	for _, r := range requests {
		if r.ID == f.request.ID {
			return r
		}
	}
	t.Fatalf("request %s is gone: %+v", f.request.ID, requests)
	return api.CollabRequest{}
}

func errorCode(t *testing.T, raw []byte) string {
	t.Helper()
	var e api.Error
	if err := json.Unmarshal(raw, &e); err != nil {
		t.Fatalf("error body %s: %v", raw, err)
	}
	return e.Code
}

func TestReceiptScopeKeepsAnotherRouteFromTakingTheHoldersKey(t *testing.T) {
	t.Parallel()
	f := newScopeFixture(t, Hooks{})
	testassert.NoErr(t, testassert.ErrOf(f.other.CreateRequest(t.Context(), contentKey, f.task, api.NewCollabRequest{Kind: api.RequestNote, Message: "taken first", TargetGeneration: f.proof.Generation})), "the earlier write on the other route")

	answered, err := f.holder.AnswerRequest(t.Context(), contentKey, f.task, f.request.ID, f.answer("fixed and verified"), f.proof)
	testassert.False(t, err != nil || answered.Status != api.RequestDone || answered.Note != "fixed and verified", "holder answer = %+v, %v", answered, err)

	if stored := f.stored(t); stored.Note != "fixed and verified" {
		t.Fatalf("request record lost the note: %+v", stored)
	}
}

func TestReceiptScopeKeepsAnotherCallersRefusalFromTheHolder(t *testing.T) {
	t.Parallel()
	for name, token := range map[string]string{"no token": "", "wrong token": "f00dfeedf00dfeedf00dfeedf00dfeedf00dfeedf00dfeedf00dfeedf00dfeed"} {
		t.Run(name, func(t *testing.T) {
			f := newScopeFixture(t, Hooks{})
			answer := f.answer("fixed and verified")
			status, raw := f.post(t, f.answerPath(), contentKey, token, f.proof.Generation, answer)
			if code := errorCode(t, raw); status < 400 || !slices.Contains(claimRefusals, code) {
				t.Fatalf("earlier answer = %d %s, want a claim refusal", status, raw)
			}
			answered, err := f.holder.AnswerRequest(t.Context(), contentKey, f.task, f.request.ID, answer, f.proof)
			testassert.False(t, err != nil || answered.Status != api.RequestDone || answered.Note != "fixed and verified", "holder answer = %+v, %v; the earlier refusal was replayed", answered, err)
		})
	}
}

var claimRefusals = []string{api.CodeClaimRequired, api.CodeHeldByOther, api.CodeLeaseInvalid, api.CodeTakenOver}

func TestReceiptScopeReplaysTheSameCallersRetry(t *testing.T) {
	t.Parallel()
	f := newScopeFixture(t, Hooks{})
	cursor := mustHeadCursor(t, f.server.events)
	answer := f.answer("fixed and verified")
	status, first := f.post(t, f.answerPath(), contentKey, f.proof.Token, f.proof.Generation, answer)
	testassert.Eq(t, status, http.StatusOK, "first answer = %d %s", status, first)

	again, replay := f.post(t, f.answerPath(), contentKey, f.proof.Token, f.proof.Generation, answer)
	testassert.False(t, again != status || !bytes.Equal(replay, first), "retry = %d %s, want %d %s", again, replay, status, first)

	if stored := f.stored(t); stored.Revision != f.request.Revision+1 || stored.Note != answer.Note {
		t.Fatalf("request applied %d times: %+v", stored.Revision-f.request.Revision, stored)
	}
	page := mustReadEvents(t, f.server.events, f.project.info.ID, cursor, 0)
	written := 0
	for _, event := range page.Events {
		if event.Kind == api.EventRequest && event.RequestID == f.request.ID {
			written++
		}
	}
	testassert.Eq(t, written, 1, "request events = %d, want 1: %+v", written, page.Events)

	err := f.project.readTx(t.Context(), func(rd *board.ReadTx) error {
		rows, e := rd.ListReceipts()
		if e != nil {
			return e
		}
		for _, row := range rows {
			testassert.CheckNotContains(t, string(row.Payload), f.proof.Token, "receipt %s holds the claim token", row.ReceiptKey)
		}
		return nil
	})
	testassert.NoErr(t, err)
}

func TestReceiptScopeRefusesAnotherBodyInTheSameScope(t *testing.T) {
	t.Parallel()
	f := newScopeFixture(t, Hooks{})
	testassert.NoErr(t, testassert.ErrOf(f.holder.AnswerRequest(t.Context(), contentKey, f.task, f.request.ID, f.answer("fixed and verified"), f.proof)))

	status, raw := f.post(t, f.answerPath(), contentKey, f.proof.Token, f.proof.Generation, f.answer("another note"))
	testassert.False(t, status != http.StatusUnprocessableEntity || errorCode(t, raw) != api.CodeIdempotencyMismatch, "other body = %d %s, want 422 idempotency_mismatch", status, raw)
}

const callerHeader = "X-Test-Caller"

func attributedHooks() Hooks {
	return Hooks{Attribution: func(ctx context.Context) (string, bool) {

		if caller, _ := ctx.Value(testCallerKey{}).(string); caller != "" {
			return caller, true
		}
		return "owner", true
	}}
}

type testCallerKey struct{}

func attributedHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), testCallerKey{}, r.Header.Get(callerHeader))))
	})
}

func TestReceiptScopeKeepsAKeyDerivedRequestFromAnotherScope(t *testing.T) {
	t.Parallel()
	for _, dispatch := range []bool{false, true} {
		for _, same := range []bool{false, true} {
			t.Run(fmt.Sprintf("dispatch=%t same body=%t", dispatch, same), func(t *testing.T) {
				f := newScopeFixture(t, attributedHooks())
				card, err := f.holder.Show(t.Context(), f.task)
				testassert.NoErr(t, err)

				body := api.NewCollabRequest{Kind: api.RequestNote, Message: "from A", FromClient: "host-a", TargetGeneration: f.proof.Generation}
				if dispatch {
					intent := board.DispatchInput{ID: "shared-proposal", TaskID: f.task, Kind: "sync", Base: strings.Repeat("a", 40), Message: "from A"}
					body.Kind, body.Dispatch, body.CardRevision, body.AcceptWithin = api.RequestSync, &intent, card.Revision, api.DurationOf(120*time.Second)
				}
				path := "/tasks/" + f.task + "/requests"
				if status, raw := f.post(t, path, "shared-request-key", "", 0, body, callerHeader, "alice"); status != http.StatusCreated {
					t.Fatalf("A's request = %d %s", status, raw)
				}
				before, err := f.holder.Requests(t.Context(), f.task)
				testassert.NoErr(t, err)

				cursor := mustHeadCursor(t, f.server.events)
				other := body
				if !same {
					other.Message = "from B"
					if dispatch {
						intent := *body.Dispatch
						intent.Message = other.Message
						other.Dispatch = &intent
					}
				}
				status, raw := f.post(t, path, "shared-request-key", "", 0, other, callerHeader, "bob")
				testassert.False(t, status != http.StatusUnprocessableEntity || errorCode(t, raw) != api.CodeIdempotencyMismatch, "B's request = %d %s, want 422 idempotency_mismatch", status, raw)

				after, err := f.holder.Requests(t.Context(), f.task)
				testassert.False(t, err != nil || !reflect.DeepEqual(after, before), "requests changed: %+v %v, want %+v", after, err, before)

				if page := mustReadEvents(t, f.server.events, f.project.info.ID, cursor, 0); len(page.Events) != 0 {
					t.Fatalf("B's refusal added events: %+v", page.Events)
				}
			})
		}
	}
}

func TestReceiptScopeNeverSharesAFileWithALegacyReceipt(t *testing.T) {
	t.Parallel()
	s, h := openTest(t, FastTempDir(t), nil)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	p, id := prepareTodo(t, h.URL)
	proj, _ := s.project(p.ID())
	shown, err := p.Show(t.Context(), id)
	testassert.NoErr(t, err)

	operation := "move:" + id
	spelled := "receipt-scope-v1" + strconv.Itoa(len(operation)) + ":" + operation + "0:0:1:k"
	testassert.True(t, api.ValidIdentity(spelled), "%q is no key", spelled)
	testassert.NoErr(t, proj.writeReceipt(legacyReceipt(spelled), receipt{Key: spelled, Operation: "assign:" + id, Digest: "d", Status: receiptDone, HTTP: http.StatusOK, Body: json.RawMessage(`{}`)}))

	moved, err := p.Move(t.Context(), "k", id, api.Move{State: "backlog", ExpectedRevision: &shown.Revision}, nil)
	testassert.False(t, err != nil || moved.State != "backlog", "move = %+v %v, want it to run", moved, err)
}

func TestReceiptScopeKeepsTheReleaseRecordOfAnEarlierGeneration(t *testing.T) {
	t.Parallel()
	s, h := openTest(t, FastTempDir(t), nil)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	p, id := prepareTodo(t, h.URL)
	proj, _ := s.project(p.ID())
	release := func(proof client.Claim) error {
		t.Helper()
		testassert.NoErr(t, testassert.ErrOf(p.ObserveAgent(t.Context(), "", id, api.AgentObservation{Status: "stopped", Reason: "test exit"}, proof)))

		state, err := p.ExecutionState(t.Context(), id, proof)
		testassert.NoErr(t, err)

		_, err = p.Execution(t.Context(), "shared-release", id, api.ExecutionUpdate{Action: api.ExecutionRelease, ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket, Decision: "test release", Presence: &api.AgentObservation{Status: "stopped"}}, proof)
		return err
	}
	first, err := p.Claim(t.Context(), "", id, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-a", Owner: "claude"})
	testassert.NoErr(t, err)
	testassert.NoErr(t, release(client.Claim{Token: first.Token, Generation: first.Claim.Generation}))

	relPath := "releases/" + id + "/" + digest("shared-release") + ".json"
	var recorded []byte
	testassert.NoErr(t, proj.readTx(t.Context(), func(rd *board.ReadTx) error {
		data, found, e := rd.ReadGroupDocument(serviceGroup, relPath)
		if e != nil || !found {
			t.Fatalf("read release record: found=%t err=%v", found, e)
		}
		recorded = data
		return nil
	}))

	second, err := p.Takeover(t.Context(), "", id, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-b", Owner: "claude", Decision: "test takeover", ExpectedGeneration: first.Claim.Generation})
	testassert.NoErr(t, err)

	err = release(client.Claim{Token: second.Token, Generation: second.Claim.Generation})
	expectCode(t, err, api.CodeIdempotencyMismatch)
	testassert.NoErr(t, proj.readTx(t.Context(), func(rd *board.ReadTx) error {
		after, found, e := rd.ReadGroupDocument(serviceGroup, relPath)
		if e != nil || !found || !bytes.Equal(after, recorded) {
			t.Fatalf("the earlier release record changed: %s %v", after, e)
		}
		return nil
	}))
}

func legacyMove(t *testing.T, proj *project, key, id string, move api.Move, r receipt) {
	t.Helper()
	r.Key = key
	if r.Operation == "" {
		r.Operation = "move:" + id
	}
	r.Digest = requestDigest(r.Operation, move)
	testassert.NoErr(t, proj.writeReceipt(legacyReceipt(key), r))
}

func TestReceiptScopeReplaysALegacyReceiptOfTheSameRequest(t *testing.T) {
	t.Parallel()
	s, h := openTest(t, FastTempDir(t), nil)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	p, id := prepareTodo(t, h.URL)
	proj, _ := s.project(p.ID())
	before, err := p.Show(t.Context(), id)
	testassert.NoErr(t, err)

	move := api.Move{State: "backlog", ExpectedRevision: &before.Revision}
	stored, err := json.Marshal(before)
	testassert.NoErr(t, err)

	legacyMove(t, proj, "legacy-move", id, move, receipt{Status: receiptDone, HTTP: http.StatusOK, Body: stored})
	f := &scopeFixture{http: h, holder: p}
	status, raw := f.post(t, "/tasks/"+id+"/move", "legacy-move", "", 0, move)
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil || status != http.StatusOK || !bytes.Equal(compact.Bytes(), stored) {
		t.Fatalf("retry = %d %s, want the legacy answer %s", status, raw, stored)
	}
	after, err := p.Show(t.Context(), id)
	testassert.False(t, err != nil || after.State != "todo" || after.Revision != before.Revision, "the operation ran: %+v %v", after, err)
}

func TestReceiptScopeFinishesALegacyPendingReceipt(t *testing.T) {
	t.Parallel()
	s, h := openTest(t, FastTempDir(t), nil)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	p, id := prepareTodo(t, h.URL)
	proj, _ := s.project(p.ID())
	shown, err := p.Show(t.Context(), id)
	testassert.NoErr(t, err)

	move := api.Move{State: "backlog", ExpectedRevision: &shown.Revision}
	legacyMove(t, proj, "legacy-pending", id, move, receipt{Status: receiptPending})
	testassert.NoErr(t, proj.writeTx(t.Context(), func(tx *board.Tx) error {
		view, err := tx.BoardView()
		if err != nil {
			return err
		}
		entry, err := board.Locate(view, id)
		if err != nil {
			return err
		}
		_, err = tx.MoveEntry(entry, "backlog", board.MoveOptions{})
		return err
	}))

	applied, err := p.Show(t.Context(), id)
	testassert.NoErr(t, err)

	moved, err := p.Move(t.Context(), "legacy-pending", id, move, nil)
	testassert.False(t, err != nil || moved.State != "backlog" || moved.Revision != applied.Revision, "retry = %+v %v, want the applied move at revision %d", moved, err, applied.Revision)

	if finished, found, err := proj.readReceipt(scopedReceiptPath("move:"+id, "legacy-pending", "")); err != nil || !found || finished.Status != receiptDone {
		t.Fatalf("the scoped receipt was not finished: %+v %t %v", finished, found, err)
	}
}

func TestReceiptScopeIgnoresALegacyReceiptOfAnotherOperation(t *testing.T) {
	t.Parallel()
	s, h := openTest(t, FastTempDir(t), nil)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	p, id := prepareTodo(t, h.URL)
	proj, _ := s.project(p.ID())
	shown, err := p.Show(t.Context(), id)
	testassert.NoErr(t, err)

	move := api.Move{State: "backlog", ExpectedRevision: &shown.Revision}
	legacyMove(t, proj, "legacy-other", id, move, receipt{Operation: "request:" + id, Status: receiptDone, HTTP: http.StatusCreated, Body: json.RawMessage(`{}`)})
	moved, err := p.Move(t.Context(), "legacy-other", id, move, nil)
	testassert.False(t, err != nil || moved.State != "backlog", "move = %+v %v, want it to run", moved, err)
}

func TestServerGCExpiresScopedAndLegacyReceiptsAlike(t *testing.T) {
	t.Parallel()
	f := newGCFixture(t)
	p := f.project("demo")
	task := gcTodoTask(t, p, "alpha", "")
	testassert.NoErr(t, testassert.ErrOf(p.Move(t.Context(), "archive", task.TaskID, api.Move{State: "archived", Result: "cancelled", Reason: "test", Decision: "user"}, nil)))

	info, err := f.s.projectByName("demo")
	testassert.NoErr(t, err)

	proj, err := f.s.project(info.ID)
	testassert.NoErr(t, err)

	operation := "put:" + task.TaskID + ":notes.md"
	legacy := receipt{Key: "legacy-put", Operation: operation, Digest: "d", Status: receiptDone, CreatedAt: f.clock.now().UTC()}
	scoped := legacy
	scoped.Schema, scoped.Key = receiptSchema, "scoped-put"
	ats := []receiptAt{legacyReceipt(legacy.Key), (receiptScope{key: scoped.Key}).receipt(operation)}
	for i, r := range []receipt{legacy, scoped} {
		writeSQLitePendingReceipt(t, proj, ats[i], r)
	}
	present := func() (n int) {
		for _, at := range ats {
			if receiptExistsInProject(t, proj, at.key()) {
				n++
			}
		}
		return n
	}
	request := api.ServerGCRequest{OlderThan: "48h", LogKeep: 1 << 20}
	f.clock.advance(47 * time.Hour)
	if _, err := f.gc(request); err != nil || present() != 2 {
		t.Fatalf("47h: %d of 2 receipts left, %v", present(), err)
	}
	f.clock.advance(2 * time.Hour)
	if _, err := f.gc(request); err != nil || present() != 0 {
		t.Fatalf("49h: %d of 2 receipts left, %v", present(), err)
	}
}
