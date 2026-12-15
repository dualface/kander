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
	s, err := Open(Options{DataDir: t.TempDir(), Hooks: hooks, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(attributedHandler(s.Handler()))
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	holder, task := prepareTodo(t, h.URL)
	proj, err := s.project(holder.ID())
	if err != nil {
		t.Fatal(err)
	}
	grant, err := holder.Claim(t.Context(), "", task, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-a", Owner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(h.URL, "host-b")
	if err != nil {
		t.Fatal(err)
	}
	other := c.Project(holder.ID())
	request, err := other.CreateRequest(t.Context(), "", task, api.NewCollabRequest{Kind: api.RequestFix, Message: "fix the failing case", TargetGeneration: grant.Claim.Generation})
	if err != nil {
		t.Fatal(err)
	}
	return &scopeFixture{server: s, http: h, project: proj, holder: holder, other: other, task: task, proof: client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}, request: request}
}

func (f *scopeFixture) answer(note string) api.CollabAnswer {
	return api.CollabAnswer{ExpectedRevision: f.request.Revision, Status: api.RequestDone, Note: note}
}

func (f *scopeFixture) post(t *testing.T, path, key, token string, generation uint64, body any, header ...string) (int, []byte) {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.http.URL+"/api/v1/projects/"+f.holder.ID()+path, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, raw
}

func (f *scopeFixture) answerPath() string {
	return "/tasks/" + f.task + "/requests/" + f.request.ID + "/answer"
}

func (f *scopeFixture) stored(t *testing.T) api.CollabRequest {
	t.Helper()
	requests, err := f.holder.Requests(t.Context(), f.task)
	if err != nil {
		t.Fatal(err)
	}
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
	f := newScopeFixture(t, Hooks{})
	if _, err := f.other.CreateRequest(t.Context(), contentKey, f.task, api.NewCollabRequest{Kind: api.RequestNote, Message: "taken first", TargetGeneration: f.proof.Generation}); err != nil {
		t.Fatalf("the earlier write on the other route: %v", err)
	}
	answered, err := f.holder.AnswerRequest(t.Context(), contentKey, f.task, f.request.ID, f.answer("fixed and verified"), f.proof)
	if err != nil || answered.Status != api.RequestDone || answered.Note != "fixed and verified" {
		t.Fatalf("holder answer = %+v, %v", answered, err)
	}
	if stored := f.stored(t); stored.Note != "fixed and verified" {
		t.Fatalf("request record lost the note: %+v", stored)
	}
}

func TestReceiptScopeKeepsAnotherCallersRefusalFromTheHolder(t *testing.T) {
	for name, token := range map[string]string{
		"no token":    "",
		"wrong token": "f00dfeedf00dfeedf00dfeedf00dfeedf00dfeedf00dfeedf00dfeedf00dfeed",
	} {
		t.Run(name, func(t *testing.T) {
			f := newScopeFixture(t, Hooks{})
			answer := f.answer("fixed and verified")
			status, raw := f.post(t, f.answerPath(), contentKey, token, f.proof.Generation, answer)
			if code := errorCode(t, raw); status < 400 || !slices.Contains(claimRefusals, code) {
				t.Fatalf("earlier answer = %d %s, want a claim refusal", status, raw)
			}
			answered, err := f.holder.AnswerRequest(t.Context(), contentKey, f.task, f.request.ID, answer, f.proof)
			if err != nil || answered.Status != api.RequestDone || answered.Note != "fixed and verified" {
				t.Fatalf("holder answer = %+v, %v; the earlier refusal was replayed", answered, err)
			}
		})
	}
}

var claimRefusals = []string{api.CodeClaimRequired, api.CodeHeldByOther, api.CodeLeaseInvalid, api.CodeTakenOver}

func TestReceiptScopeReplaysTheSameCallersRetry(t *testing.T) {
	f := newScopeFixture(t, Hooks{})
	cursor := mustHeadCursor(t, f.server.events)
	answer := f.answer("fixed and verified")
	status, first := f.post(t, f.answerPath(), contentKey, f.proof.Token, f.proof.Generation, answer)
	if status != http.StatusOK {
		t.Fatalf("first answer = %d %s", status, first)
	}
	again, replay := f.post(t, f.answerPath(), contentKey, f.proof.Token, f.proof.Generation, answer)
	if again != status || !bytes.Equal(replay, first) {
		t.Fatalf("retry = %d %s, want %d %s", again, replay, status, first)
	}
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
	if written != 1 {
		t.Fatalf("request events = %d, want 1: %+v", written, page.Events)
	}
	err := f.project.readTx(t.Context(), func(rd *board.ReadTx) error {
		rows, e := rd.ListReceipts()
		if e != nil {
			return e
		}
		for _, row := range rows {
			if strings.Contains(string(row.Payload), f.proof.Token) {
				t.Errorf("receipt %s holds the claim token", row.ReceiptKey)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestReceiptScopeRefusesAnotherBodyInTheSameScope(t *testing.T) {
	f := newScopeFixture(t, Hooks{})
	if _, err := f.holder.AnswerRequest(t.Context(), contentKey, f.task, f.request.ID, f.answer("fixed and verified"), f.proof); err != nil {
		t.Fatal(err)
	}
	status, raw := f.post(t, f.answerPath(), contentKey, f.proof.Token, f.proof.Generation, f.answer("another note"))
	if status != http.StatusUnprocessableEntity || errorCode(t, raw) != api.CodeIdempotencyMismatch {
		t.Fatalf("other body = %d %s, want 422 idempotency_mismatch", status, raw)
	}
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
	for _, dispatch := range []bool{false, true} {
		for _, same := range []bool{false, true} {
			t.Run(fmt.Sprintf("dispatch=%t same body=%t", dispatch, same), func(t *testing.T) {
				f := newScopeFixture(t, attributedHooks())
				card, err := f.holder.Show(t.Context(), f.task)
				if err != nil {
					t.Fatal(err)
				}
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
				if err != nil {
					t.Fatal(err)
				}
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
				if status != http.StatusUnprocessableEntity || errorCode(t, raw) != api.CodeIdempotencyMismatch {
					t.Fatalf("B's request = %d %s, want 422 idempotency_mismatch", status, raw)
				}
				after, err := f.holder.Requests(t.Context(), f.task)
				if err != nil || !reflect.DeepEqual(after, before) {
					t.Fatalf("requests changed: %+v %v, want %+v", after, err, before)
				}
				if page := mustReadEvents(t, f.server.events, f.project.info.ID, cursor, 0); len(page.Events) != 0 {
					t.Fatalf("B's refusal added events: %+v", page.Events)
				}
			})
		}
	}
}

func TestReceiptScopeNeverSharesAFileWithALegacyReceipt(t *testing.T) {
	s, h := openTest(t, t.TempDir(), nil)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	p, id := prepareTodo(t, h.URL)
	proj, _ := s.project(p.ID())
	shown, err := p.Show(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	operation := "move:" + id
	spelled := "receipt-scope-v1" + strconv.Itoa(len(operation)) + ":" + operation + "0:0:1:k"
	if !api.ValidIdentity(spelled) {
		t.Fatalf("%q is no key", spelled)
	}
	if err := proj.writeReceipt(legacyReceipt(spelled), receipt{Key: spelled, Operation: "assign:" + id, Digest: "d", Status: receiptDone, HTTP: http.StatusOK, Body: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	moved, err := p.Move(t.Context(), "k", id, api.Move{State: "backlog", ExpectedRevision: &shown.Revision}, nil)
	if err != nil || moved.State != "backlog" {
		t.Fatalf("move = %+v %v, want it to run", moved, err)
	}
}

func TestReceiptScopeKeepsTheReleaseRecordOfAnEarlierGeneration(t *testing.T) {
	s, h := openTest(t, t.TempDir(), nil)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	p, id := prepareTodo(t, h.URL)
	proj, _ := s.project(p.ID())
	release := func(proof client.Claim) error {
		t.Helper()
		if _, err := p.ObserveAgent(t.Context(), "", id, api.AgentObservation{Status: "stopped", Reason: "test exit"}, proof); err != nil {
			t.Fatal(err)
		}
		state, err := p.ExecutionState(t.Context(), id, proof)
		if err != nil {
			t.Fatal(err)
		}
		_, err = p.Execution(t.Context(), "shared-release", id, api.ExecutionUpdate{Action: api.ExecutionRelease, ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket, Decision: "test release", Presence: &api.AgentObservation{Status: "stopped"}}, proof)
		return err
	}
	first, err := p.Claim(t.Context(), "", id, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-a", Owner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if err := release(client.Claim{Token: first.Token, Generation: first.Claim.Generation}); err != nil {
		t.Fatal(err)
	}
	relPath := "releases/" + id + "/" + digest("shared-release") + ".json"
	var recorded []byte
	if err := proj.readTx(t.Context(), func(rd *board.ReadTx) error {
		data, found, e := rd.ReadGroupDocument(serviceGroup, relPath)
		if e != nil || !found {
			t.Fatalf("read release record: found=%t err=%v", found, e)
		}
		recorded = data
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	second, err := p.Takeover(t.Context(), "", id, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-b", Owner: "claude", Decision: "test takeover", ExpectedGeneration: first.Claim.Generation})
	if err != nil {
		t.Fatal(err)
	}
	err = release(client.Claim{Token: second.Token, Generation: second.Claim.Generation})
	if !api.IsCode(err, api.CodeIdempotencyMismatch) {
		t.Fatalf("second release = %v, want idempotency_mismatch", err)
	}
	if err := proj.readTx(t.Context(), func(rd *board.ReadTx) error {
		after, found, e := rd.ReadGroupDocument(serviceGroup, relPath)
		if e != nil || !found || !bytes.Equal(after, recorded) {
			t.Fatalf("the earlier release record changed: %s %v", after, e)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func legacyMove(t *testing.T, proj *project, key, id string, move api.Move, r receipt) {
	t.Helper()
	r.Key = key
	if r.Operation == "" {
		r.Operation = "move:" + id
	}
	r.Digest = requestDigest(r.Operation, move)
	if err := proj.writeReceipt(legacyReceipt(key), r); err != nil {
		t.Fatal(err)
	}
}

func TestReceiptScopeReplaysALegacyReceiptOfTheSameRequest(t *testing.T) {
	s, h := openTest(t, t.TempDir(), nil)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	p, id := prepareTodo(t, h.URL)
	proj, _ := s.project(p.ID())
	before, err := p.Show(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	move := api.Move{State: "backlog", ExpectedRevision: &before.Revision}
	stored, err := json.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	legacyMove(t, proj, "legacy-move", id, move, receipt{Status: receiptDone, HTTP: http.StatusOK, Body: stored})
	f := &scopeFixture{http: h, holder: p}
	status, raw := f.post(t, "/tasks/"+id+"/move", "legacy-move", "", 0, move)
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil || status != http.StatusOK || !bytes.Equal(compact.Bytes(), stored) {
		t.Fatalf("retry = %d %s, want the legacy answer %s", status, raw, stored)
	}
	after, err := p.Show(t.Context(), id)
	if err != nil || after.State != "todo" || after.Revision != before.Revision {
		t.Fatalf("the operation ran: %+v %v", after, err)
	}
}

func TestReceiptScopeFinishesALegacyPendingReceipt(t *testing.T) {
	s, h := openTest(t, t.TempDir(), nil)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	p, id := prepareTodo(t, h.URL)
	proj, _ := s.project(p.ID())
	shown, err := p.Show(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	move := api.Move{State: "backlog", ExpectedRevision: &shown.Revision}
	legacyMove(t, proj, "legacy-pending", id, move, receipt{Status: receiptPending})
	if err := proj.writeTx(t.Context(), func(tx *board.Tx) error {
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
	}); err != nil {
		t.Fatal(err)
	}
	applied, err := p.Show(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	moved, err := p.Move(t.Context(), "legacy-pending", id, move, nil)
	if err != nil || moved.State != "backlog" || moved.Revision != applied.Revision {
		t.Fatalf("retry = %+v %v, want the applied move at revision %d", moved, err, applied.Revision)
	}
	if finished, found, err := proj.readReceipt(scopedReceiptPath("move:"+id, "legacy-pending", "")); err != nil || !found || finished.Status != receiptDone {
		t.Fatalf("the scoped receipt was not finished: %+v %t %v", finished, found, err)
	}
}

func TestReceiptScopeIgnoresALegacyReceiptOfAnotherOperation(t *testing.T) {
	s, h := openTest(t, t.TempDir(), nil)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	p, id := prepareTodo(t, h.URL)
	proj, _ := s.project(p.ID())
	shown, err := p.Show(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	move := api.Move{State: "backlog", ExpectedRevision: &shown.Revision}
	legacyMove(t, proj, "legacy-other", id, move, receipt{Operation: "request:" + id, Status: receiptDone, HTTP: http.StatusCreated, Body: json.RawMessage(`{}`)})
	moved, err := p.Move(t.Context(), "legacy-other", id, move, nil)
	if err != nil || moved.State != "backlog" {
		t.Fatalf("move = %+v %v, want it to run", moved, err)
	}
}

func TestServerGCExpiresScopedAndLegacyReceiptsAlike(t *testing.T) {
	f := newGCFixture(t)
	p := f.project("demo")
	task := gcTodoTask(t, p, "alpha", "")
	if _, err := p.Move(t.Context(), "archive", task.TaskID, api.Move{State: "archived", Result: "cancelled", Reason: "test", Decision: "user"}, nil); err != nil {
		t.Fatal(err)
	}
	info, err := f.s.projectByName("demo")
	if err != nil {
		t.Fatal(err)
	}
	proj, err := f.s.project(info.ID)
	if err != nil {
		t.Fatal(err)
	}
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
