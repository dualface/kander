package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/cardmanagement"
)

func serveCardReq(t *testing.T, s *Server, method, path, key, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	req.Header.Set(api.HeaderClientID, "host-a")
	req.Header.Set(api.HeaderProtocol, "8")
	if key != "" {
		req.Header.Set(api.HeaderIdempotencyKey, key)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	return w
}

func TestServerCardManagementAllSevenRoutesRefinement(t *testing.T) {
	f := newLiveFixture(t)
	base := "/api/v1/projects/" + f.p.ID()

	// Route 1: POST /projects/{project}/tasks (create request card)
	w := serveCardReq(t, f.s, http.MethodPost, base+"/tasks", "cm-create-1",
		`{"type":"feature","slug":"cm-req","title":"Card management request","language":"en","submitter":"Alice","description":"Initial request"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create task returned %d: %s", w.Code, w.Body.String())
	}
	var created api.Task
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	ks, ok := projectTaskManagement(created)
	if !ok || !ks.IsRequest || ks.Column != cardmanagement.ColumnBacklog || ks.DecisionMode != cardmanagement.DecisionModeLeader {
		t.Fatalf("created projection = %+v (ok=%v)", ks, ok)
	}

	// Route 2: PUT /projects/{project}/tasks/{task}/documents/{path...}
	// 2a. URL path mismatch refused by HTTP pre-guard.
	w = serveCardReq(t, f.s, http.MethodPut, base+"/tasks/"+created.TaskID+"/documents/notes.md", "cm-put-bad-path",
		fmt.Sprintf(`{"path":"other.md","text":"x","sha256":%q,"expected_revision":%d}`, digest("x"), created.Revision))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("path mismatch returned %d, want 400: %s", w.Code, w.Body.String())
	}
	// 2b. Digest mismatch refused with CodeEvidenceIncomplete (HTTP 422).
	w = serveCardReq(t, f.s, http.MethodPut, base+"/tasks/"+created.TaskID+"/documents/notes.md", "cm-put-bad-sha",
		fmt.Sprintf(`{"path":"notes.md","text":"x","sha256":"0000","expected_revision":%d}`, created.Revision))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("digest mismatch returned %d, want 422: %s", w.Code, w.Body.String())
	}
	// 2c. Producer-owned path and request.md refused on request card.
	for _, blocked := range []string{"request.md", "reviews/r1.json", "decisions/d1.json"} {
		w = serveCardReq(t, f.s, http.MethodPut, base+"/tasks/"+created.TaskID+"/documents/"+blocked, "cm-put-blocked-"+blocked,
			fmt.Sprintf(`{"path":%q,"text":"x","sha256":%q,"expected_revision":%d}`, blocked, digest("x"), created.Revision))
		if w.Code == http.StatusOK {
			t.Fatalf("blocked path %q unexpectedly succeeded", blocked)
		}
	}
	// 2d. Valid spec.md update adding CARD_REVIEW succeeds.
	specText := strings.ReplaceAll(created.Text, "<FILL_IN>", "filled")
	specText = strings.Replace(specText, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	specText = strings.Replace(specText, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	specText = strings.Replace(specText, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	specBody, _ := json.Marshal(api.Document{Path: "spec.md", Text: specText, SHA256: digest(specText), ExpectedRevision: created.Revision})
	w = serveCardReq(t, f.s, http.MethodPut, base+"/tasks/"+created.TaskID+"/documents/spec.md", "cm-put-spec", string(specBody))
	if w.Code != http.StatusOK {
		t.Fatalf("spec update returned %d: %s", w.Code, w.Body.String())
	}
	var updated api.Task
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}

	// Route 3: POST /projects/{project}/tasks/{task}/confirm
	// 3a. expected_revision == 0 refused by HTTP pre-guard.
	w = serveCardReq(t, f.s, http.MethodPost, base+"/tasks/"+created.TaskID+"/confirm", "cm-confirm-zero",
		`{"expected_revision":0,"confirmed_by":"Alice"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("confirm zero rev returned %d, want 400", w.Code)
	}
	// 3b. Valid confirm moves request card to todo.
	w = serveCardReq(t, f.s, http.MethodPost, base+"/tasks/"+created.TaskID+"/confirm", "cm-confirm-ok",
		fmt.Sprintf(`{"expected_revision":%d,"confirmed_by":"Alice"}`, updated.Revision))
	if w.Code != http.StatusOK {
		t.Fatalf("confirm returned %d: %s", w.Code, w.Body.String())
	}
	var confirmed api.Task
	if err := json.Unmarshal(w.Body.Bytes(), &confirmed); err != nil {
		t.Fatal(err)
	}
	if confirmed.State != "todo" {
		t.Fatalf("confirmed state = %q, want todo", confirmed.State)
	}

	// Check move applied() (project.go:471): request card in todo MUST NOT satisfy allowMoveAppliedToTodo,
	// whereas ordinary card in todo MUST satisfy it.
	if allowMoveAppliedToTodo(confirmed, true) {
		t.Fatal("allowMoveAppliedToTodo accepted request card in todo")
	}
	ordInTodo := api.Task{TaskID: "20261210-ord-task", State: "todo", Text: "# Ord\n\n- SIZE: small\n"}
	if !allowMoveAppliedToTodo(ordInTodo, true) {
		t.Fatal("allowMoveAppliedToTodo refused ordinary card in todo")
	}

	// Route 4: POST /projects/{project}/tasks/{task}/assignee
	w = serveCardReq(t, f.s, http.MethodPost, base+"/tasks/"+created.TaskID+"/assignee", "cm-assign-ok",
		fmt.Sprintf(`{"assignee":"Bob","expected_revision":%d}`, confirmed.Revision))
	if w.Code != http.StatusOK {
		t.Fatalf("assign returned %d: %s", w.Code, w.Body.String())
	}
	var assigned api.Task
	if err := json.Unmarshal(w.Body.Bytes(), &assigned); err != nil {
		t.Fatal(err)
	}
	if board.MetadataFrom(assigned.Text, board.FieldAssignee) != "Bob" {
		t.Fatalf("assignee = %q, want Bob", board.MetadataFrom(assigned.Text, board.FieldAssignee))
	}

	// Route 5: POST /projects/{project}/tasks/{task}/decisions/leader (allowed in leader mode with auth)
	leaderPayload := `{"question":"Ship?","options":[{"key":"yes","label":"Yes"}],"answer":"yes","recorded_by":"leader","channel":"cli","authorization":{"granted_by":"Alice","wording":"Approved","date":"2026-12-10"}}`
	w = serveCardReq(t, f.s, http.MethodPost, base+"/tasks/"+created.TaskID+"/decisions/leader", "cm-dec-leader-ok", leaderPayload)
	if w.Code != http.StatusCreated {
		t.Fatalf("leader decision returned %d: %s", w.Code, w.Body.String())
	}

	// Route 6: POST /projects/{project}/tasks/{task}/decision-mode -> assignee
	w = serveCardReq(t, f.s, http.MethodPost, base+"/tasks/"+created.TaskID+"/decision-mode", "cm-mode-assignee",
		`{"mode":"assignee"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("decision-mode returned %d: %s", w.Code, w.Body.String())
	}
	// Leader decision is now refused in assignee mode.
	w = serveCardReq(t, f.s, http.MethodPost, base+"/tasks/"+created.TaskID+"/decisions/leader", "cm-dec-leader-refused", leaderPayload)
	if w.Code == http.StatusCreated {
		t.Fatalf("leader decision unexpectedly succeeded in assignee mode: %s", w.Body.String())
	}

	// Route 7: POST /projects/{project}/tasks/{task}/decisions/human (allowed in assignee mode without auth)
	humanPayload := `{"question":"Ship?","options":[{"key":"yes","label":"Yes"}],"answer":"yes","recorded_by":"Alice","channel":"web"}`
	w = serveCardReq(t, f.s, http.MethodPost, base+"/tasks/"+created.TaskID+"/decisions/human", "cm-dec-human-ok", humanPayload)
	if w.Code != http.StatusCreated {
		t.Fatalf("human decision returned %d: %s", w.Code, w.Body.String())
	}
	// Human decision with authorization block is refused.
	w = serveCardReq(t, f.s, http.MethodPost, base+"/tasks/"+created.TaskID+"/decisions/human", "cm-dec-human-bad-auth", leaderPayload)
	if w.Code == http.StatusCreated {
		t.Fatalf("human decision with authorization unexpectedly succeeded")
	}
}

func TestServerCardManagementHTTPNegativeControls(t *testing.T) {
	if checkPutDocumentHTTPGuard(false, true) {
		t.Fatal("negative control 1: path mismatch accepted")
	}
	if checkPutDocumentHTTPGuard(true, false) {
		t.Fatal("negative control 2: digest mismatch accepted")
	}
	if checkConfirmHTTPGuard(true, false, true) {
		t.Fatal("negative control 3: confirm with expected_revision == 0 accepted")
	}
	if checkAssignHTTPGuard(true, false) {
		t.Fatal("negative control 4: unauthorized assignment accepted")
	}
	if checkDecisionHTTPGuard(false, true) || checkDecisionModeHTTPGuard(false) {
		t.Fatal("negative control 5: non-canonical task ID accepted")
	}
	requestCardTodo := api.Task{State: "todo", Text: "# Req\n\n- REQUEST: request.md\n"}
	if allowMoveAppliedToTodo(requestCardTodo, true) {
		t.Fatal("negative control 6: request card allowed by allowMoveAppliedToTodo")
	}
	ordinaryCardTodo := api.Task{State: "todo", Text: "# Ord\n\n- SIZE: small\n"}
	if !allowMoveAppliedToTodo(ordinaryCardTodo, true) {
		t.Fatal("ordinary card in todo with advanced revision refused by allowMoveAppliedToTodo")
	}
	if allowMoveAppliedToTodo(ordinaryCardTodo, false) {
		t.Fatal("negative control 7: move without revision advance allowed by allowMoveAppliedToTodo")
	}
}
