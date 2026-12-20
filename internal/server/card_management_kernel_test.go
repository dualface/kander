package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/cardmanagement"
	"github.com/dualface/kander/v2/internal/testassert"
)

func serveCardReq(t *testing.T, s *Server, method, path, key, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	req.Header.Set(api.HeaderClientID, "host-a")
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	if key != "" {
		req.Header.Set(api.HeaderIdempotencyKey, key)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	return w
}

func TestServerCardManagementAllSevenRoutesRefinement(t *testing.T) {
	t.Parallel()
	f := newLiveFixture(t)
	base := "/api/v1/projects/" + f.p.ID()

	w := serveCardReq(t, f.s, http.MethodPost, base+"/tasks", "cm-create-1", `{"type":"feature","slug":"cm-req","title":"Card management request","language":"en","submitter":"Alice","description":"Initial request"}`)
	testassert.Eq(t, w.Code, http.StatusCreated, "create task returned %d: %s", w.Code, w.Body.String())

	var created api.Task
	testassert.NoErr(t, json.Unmarshal(w.Body.Bytes(), &created))

	ks, ok := projectTaskManagement(created)
	testassert.False(t, !ok || !ks.IsRequest || ks.Column != cardmanagement.ColumnBacklog || ks.DecisionMode != cardmanagement.DecisionModeLeader, "created projection = %+v (ok=%v)", ks, ok)

	w = serveCardReq(t, f.s, http.MethodPut, base+"/tasks/"+created.TaskID+"/documents/notes.md", "cm-put-bad-path", fmt.Sprintf(`{"path":"other.md","text":"x","sha256":%q,"expected_revision":%d}`, digest("x"), created.Revision))
	testassert.Eq(t, w.Code, http.StatusBadRequest, "path mismatch returned %d, want 400: %s", w.Code, w.Body.String())

	w = serveCardReq(t, f.s, http.MethodPut, base+"/tasks/"+created.TaskID+"/documents/notes.md", "cm-put-bad-sha", fmt.Sprintf(`{"path":"notes.md","text":"x","sha256":"0000","expected_revision":%d}`, created.Revision))
	testassert.Eq(t, w.Code, http.StatusUnprocessableEntity, "digest mismatch returned %d, want 422: %s", w.Code, w.Body.String())

	for _, blocked := range []string{"request.md", "reviews/r1.json", "decisions/d1.json"} {
		w = serveCardReq(t, f.s, http.MethodPut, base+"/tasks/"+created.TaskID+"/documents/"+blocked, "cm-put-blocked-"+blocked, fmt.Sprintf(`{"path":%q,"text":"x","sha256":%q,"expected_revision":%d}`, blocked, digest("x"), created.Revision))
		testassert.NotEq(t, w.Code, http.StatusOK, "blocked path %q unexpectedly succeeded", blocked)
	}

	specText := strings.ReplaceAll(created.Text, "<FILL_IN>", "filled")
	specText = strings.Replace(specText, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	specText = strings.Replace(specText, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	specText = strings.Replace(specText, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	specBody, _ := json.Marshal(api.Document{Path: "spec.md", Text: specText, SHA256: digest(specText), ExpectedRevision: created.Revision})
	w = serveCardReq(t, f.s, http.MethodPut, base+"/tasks/"+created.TaskID+"/documents/spec.md", "cm-put-spec", string(specBody))
	testassert.Eq(t, w.Code, http.StatusOK, "spec update returned %d: %s", w.Code, w.Body.String())

	var updated api.Task
	testassert.NoErr(t, json.Unmarshal(w.Body.Bytes(), &updated))

	w = serveCardReq(t, f.s, http.MethodPost, base+"/tasks/"+created.TaskID+"/confirm", "cm-confirm-zero", `{"expected_revision":0,"confirmed_by":"Alice"}`)
	testassert.Eq(t, w.Code, http.StatusBadRequest, "confirm zero rev returned %d, want 400", w.Code)

	w = serveCardReq(t, f.s, http.MethodPost, base+"/tasks/"+created.TaskID+"/confirm", "cm-confirm-ok", fmt.Sprintf(`{"expected_revision":%d,"confirmed_by":"Alice"}`, updated.Revision))
	testassert.Eq(t, w.Code, http.StatusOK, "confirm returned %d: %s", w.Code, w.Body.String())

	var confirmed api.Task
	testassert.NoErr(t, json.Unmarshal(w.Body.Bytes(), &confirmed))
	testassert.Eq(t, confirmed.State, "todo", "confirmed state = %q, want todo", confirmed.State)
	testassert.False(t, allowMoveAppliedToTodo(confirmed, true), "allowMoveAppliedToTodo accepted request card in todo")

	ordInTodo := api.Task{TaskID: "20261210-ord-task", State: "todo", Text: "# Ord\n\n- SIZE: small\n"}
	testassert.True(t, allowMoveAppliedToTodo(ordInTodo, true), "allowMoveAppliedToTodo refused ordinary card in todo")

	w = serveCardReq(t, f.s, http.MethodPost, base+"/tasks/"+created.TaskID+"/assignee", "cm-assign-ok", fmt.Sprintf(`{"assignee":"Bob","expected_revision":%d}`, confirmed.Revision))
	testassert.Eq(t, w.Code, http.StatusOK, "assign returned %d: %s", w.Code, w.Body.String())

	var assigned api.Task
	testassert.NoErr(t, json.Unmarshal(w.Body.Bytes(), &assigned))
	testassert.Eq(t, board.MetadataFrom(assigned.Text, board.FieldAssignee), "Bob", "assignee = %q, want Bob", board.MetadataFrom(assigned.Text, board.FieldAssignee))

	leaderPayload := `{"question":"Ship?","options":[{"key":"yes","label":"Yes"}],"answer":"yes","recorded_by":"leader","channel":"cli","authorization":{"granted_by":"Alice","wording":"Approved","date":"2026-12-10"}}`
	w = serveCardReq(t, f.s, http.MethodPost, base+"/tasks/"+created.TaskID+"/decisions/leader", "cm-dec-leader-ok", leaderPayload)
	testassert.Eq(t, w.Code, http.StatusCreated, "leader decision returned %d: %s", w.Code, w.Body.String())

	w = serveCardReq(t, f.s, http.MethodPost, base+"/tasks/"+created.TaskID+"/decision-mode", "cm-mode-assignee", `{"mode":"assignee"}`)
	testassert.Eq(t, w.Code, http.StatusOK, "decision-mode returned %d: %s", w.Code, w.Body.String())

	w = serveCardReq(t, f.s, http.MethodPost, base+"/tasks/"+created.TaskID+"/decisions/leader", "cm-dec-leader-refused", leaderPayload)
	testassert.NotEq(t, w.Code, http.StatusCreated, "leader decision unexpectedly succeeded in assignee mode: %s", w.Body.String())

	humanPayload := `{"question":"Ship?","options":[{"key":"yes","label":"Yes"}],"answer":"yes","recorded_by":"Alice","channel":"web"}`
	w = serveCardReq(t, f.s, http.MethodPost, base+"/tasks/"+created.TaskID+"/decisions/human", "cm-dec-human-ok", humanPayload)
	testassert.Eq(t, w.Code, http.StatusCreated, "human decision returned %d: %s", w.Code, w.Body.String())

	w = serveCardReq(t, f.s, http.MethodPost, base+"/tasks/"+created.TaskID+"/decisions/human", "cm-dec-human-bad-auth", leaderPayload)
	testassert.NotEq(t, w.Code, http.StatusCreated, "human decision with authorization unexpectedly succeeded")
}

func TestServerCardManagementHTTPNegativeControls(t *testing.T) {
	t.Parallel()
	testassert.False(t, checkPutDocumentHTTPGuard(false, true), "negative control 1: path mismatch accepted")
	testassert.False(t, checkPutDocumentHTTPGuard(true, false), "negative control 2: digest mismatch accepted")
	testassert.False(t, checkConfirmHTTPGuard(true, false, true), "negative control 3: confirm with expected_revision == 0 accepted")
	testassert.False(t, checkAssignHTTPGuard(true, false), "negative control 4: unauthorized assignment accepted")
	testassert.False(t, checkDecisionHTTPGuard(false, true) || checkDecisionModeHTTPGuard(false), "negative control 5: non-canonical task ID accepted")

	requestCardTodo := api.Task{State: "todo", Text: "# Req\n\n- REQUEST: request.md\n"}
	testassert.False(t, allowMoveAppliedToTodo(requestCardTodo, true), "negative control 6: request card allowed by allowMoveAppliedToTodo")

	ordinaryCardTodo := api.Task{State: "todo", Text: "# Ord\n\n- SIZE: small\n"}
	testassert.True(t, allowMoveAppliedToTodo(ordinaryCardTodo, true), "ordinary card in todo with advanced revision refused by allowMoveAppliedToTodo")
	testassert.False(t, allowMoveAppliedToTodo(ordinaryCardTodo, false), "negative control 7: move without revision advance allowed by allowMoveAppliedToTodo")
}
