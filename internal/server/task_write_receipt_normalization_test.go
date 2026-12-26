package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func sendRawJSON(t *testing.T, baseURL, method, path, key, clientID string, claim *client.Claim, body any) (int, []byte) {
	t.Helper()
	raw, err := json.Marshal(body)
	testassert.NoErr(t, err)

	req, err := http.NewRequestWithContext(t.Context(), method, baseURL+path, bytes.NewReader(raw))
	testassert.NoErr(t, err)

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	if key != "" {
		req.Header.Set(api.HeaderIdempotencyKey, key)
	}
	if clientID != "" {
		req.Header.Set(api.HeaderClientID, clientID)
	}
	if claim != nil {
		req.Header.Set(api.HeaderClaimToken, claim.Token)
		req.Header.Set(api.HeaderClaimGen, strconv.FormatUint(claim.Generation, 10))
	}
	resp, err := http.DefaultClient.Do(req)
	testassert.NoErr(t, err)

	defer resp.Body.Close()
	var buf bytes.Buffer
	testassert.NoErr(t, testassert.ErrOf(buf.ReadFrom(resp.Body)))

	return resp.StatusCode, buf.Bytes()
}

func decodeAPIError(t *testing.T, data []byte) api.Error {
	t.Helper()
	var errBody api.Error
	if err := json.Unmarshal(data, &errBody); err != nil {
		t.Fatalf("unmarshal error body %q: %v", string(data), err)
	}
	return errBody
}

func assertAPIErrorStatus(t *testing.T, status int, data []byte, wantStatus int, wantCode string) {
	t.Helper()
	testassert.Eq(t, status, wantStatus, "status = %d (%s); want %d (%s)", status, string(data), wantStatus, wantCode)

	got := decodeAPIError(t, data)
	testassert.Eq(t, got.Code, wantCode, "error code = %q (%s); want %q", got.Code, string(data), wantCode)
}

func assertReceiptPresence(t *testing.T, proj *project, canonicalOp, aliasOp, key, token string) {
	t.Helper()
	if _, found, err := proj.readReceipt(scopedReceiptPath(canonicalOp, key, token)); err != nil || !found {
		t.Fatalf("expected canonical receipt %s: found=%v err=%v", canonicalOp, found, err)
	}
	if _, found, err := proj.readReceipt(scopedReceiptPath(aliasOp, key, token)); err != nil || found {
		t.Fatalf("alias receipt %s must not exist: found=%v err=%v", aliasOp, found, err)
	}
}

func listReceiptFiles(t *testing.T, proj *project) []string {
	t.Helper()
	var keys []string
	testassert.NoErr(t, proj.readTx(t.Context(), func(r *board.ReadTx) error {
		recs, err := r.ListReceipts()
		if err != nil {
			return err
		}
		for _, rec := range recs {
			keys = append(keys, rec.ReceiptKey)
		}
		return nil
	}))

	return keys
}

func prepareRemoteTodoTask(t *testing.T, s *Server, h *httptest.Server, remote string) (*project, *client.Project, string) {
	t.Helper()
	c, err := client.New(h.URL, "host-a")
	testassert.NoErr(t, err)

	c.Retries = 0
	info, err := c.Register(t.Context(), "demo", remote)
	testassert.NoErr(t, err)

	p := c.Project(info.ID)
	task, err := p.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "norm-receipt", Title: "Normalize receipt", Language: "en"})
	testassert.NoErr(t, err)

	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	if task, err = p.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil); err != nil {
		t.Fatal(err)
	}
	testassert.NoErr(t, testassert.ErrOf(p.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)))

	proj, err := s.project(info.ID)
	testassert.NoErr(t, err)

	return proj, p, task.TaskID
}

func TestExecutionAliasAndCanonicalShareReceiptAndOperationID(t *testing.T) {
	t.Parallel()
	s, h, _ := openRecoveryTest(t, quietIndexLogger())
	proj, p, id := prepareRemoteTodoTask(t, s, h, "git@example.invalid:demo.git")

	grant, err := p.Claim(t.Context(), "claim-start", id, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-a", Owner: "codex", Start: &api.StartInput{Session: "sess-init", Window: "win-init", ExecResolved: "/usr/bin/codex"}})
	testassert.NoErr(t, err)

	holder := &client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	base := "/api/v1/projects/" + p.ID() + "/tasks/"

	type execCase struct {
		name      string
		key       string
		firstID   string
		retryID   string
		payload   api.ExecutionUpdate
		different api.ExecutionUpdate
	}
	cases := []execCase{
		{
			name:    "workspace_canonical_then_alias",
			key:     "exec-workspace-1",
			firstID: id,
			retryID: id + ".md",
			payload: api.ExecutionUpdate{Action: api.ExecutionWorkspace, Branch: api.ExecutionBranch(proj.info.ID, id, holder.Generation), ExpectedRevision: grant.Task.Revision},

			different: api.ExecutionUpdate{Action: api.ExecutionWorkspace, Branch: api.ExecutionBranch(proj.info.ID, id, holder.Generation), ExpectedRevision: grant.Task.Revision + 1},
		},
		{
			name:      "window_alias_then_canonical",
			key:       "exec-window-1",
			firstID:   id + ".md",
			retryID:   id,
			payload:   api.ExecutionUpdate{Action: api.ExecutionWindow, Window: "win-updated", ExecResolved: "/usr/bin/codex"},
			different: api.ExecutionUpdate{Action: api.ExecutionWindow, Window: "win-other", ExecResolved: "/usr/bin/codex"},
		},
		{
			name:      "session_canonical_then_alias",
			key:       "exec-session-1",
			firstID:   id,
			retryID:   id + ".md",
			payload:   api.ExecutionUpdate{Action: api.ExecutionSession, SessionBefore: "sess-init", SessionAfter: "sess-after"},
			different: api.ExecutionUpdate{Action: api.ExecutionSession, SessionBefore: "sess-init", SessionAfter: "sess-other"},
		}, {name: "confirm_alias_then_canonical", key: "exec-confirm-1", firstID: id + ".md", retryID: id, payload: api.ExecutionUpdate{Action: api.ExecutionConfirm}, different: api.ExecutionUpdate{Action: api.ExecutionConfirm, SessionAfter: "sess-diff"}},
	}

	for _, tc := range cases {
		status, raw := sendRawJSON(t, h.URL, http.MethodPost, base+tc.firstID+"/execution", tc.key, "host-a", holder, tc.payload)
		testassert.Eq(t, status, http.StatusOK, "%s first status = %d (%s)", tc.name, status, string(raw))

		var first api.Task
		testassert.NoErr(t, json.Unmarshal(raw, &first))
		testassert.NotEq(t, first.OperationID, "", "%s first OperationID is empty: %+v", tc.name, first)

		assertReceiptPresence(t, proj, "execution:"+id, "execution:"+id+".md", tc.key, holder.Token)

		status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+tc.retryID+"/execution", tc.key, "host-a", holder, tc.payload)
		testassert.Eq(t, status, http.StatusOK, "%s replay status = %d (%s)", tc.name, status, string(raw))

		var replay api.Task
		testassert.NoErr(t, json.Unmarshal(raw, &replay))
		testassert.False(t, replay.OperationID == "" || replay.OperationID != first.OperationID || replay.Revision != first.Revision, "%s replay = (rev=%d, op=%q); want (rev=%d, op=%q)", tc.name, replay.Revision, replay.OperationID, first.Revision, first.OperationID)

		shown, err := p.Show(t.Context(), id)
		testassert.NoErr(t, err)
		testassert.False(t, shown.Revision != first.Revision || shown.OperationID != first.OperationID, "%s board after replay = (rev=%d, op=%q); want (rev=%d, op=%q)", tc.name, shown.Revision, shown.OperationID, first.Revision, first.OperationID)

		status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+tc.retryID+"/execution", tc.key, "host-a", holder, tc.different)
		assertAPIErrorStatus(t, status, raw, http.StatusUnprocessableEntity, api.CodeIdempotencyMismatch)
	}
}

func TestTaskWriteRoutesShareCanonicalReceiptAcrossAlias(t *testing.T) {
	t.Parallel()
	s, h, clock := openRecoveryTest(t, quietIndexLogger())
	c, err := client.New(h.URL, "host-a")
	testassert.NoErr(t, err)

	c.Retries = 0
	info, err := c.Register(t.Context(), "demo", "")
	testassert.NoErr(t, err)

	p := c.Project(info.ID)
	proj, err := s.project(info.ID)
	testassert.NoErr(t, err)

	created, err := p.NewTask(t.Context(), "new-task", api.NewTask{Type: "feature", Slug: "alias-routes", Title: "Alias routes", Language: "en"})
	testassert.NoErr(t, err)

	id := created.TaskID
	base := "/api/v1/projects/" + info.ID + "/tasks/"

	specText := strings.ReplaceAll(created.Text, "<FILL_IN>", "filled")
	specText = strings.Replace(specText, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	specText = strings.Replace(specText, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	specText = strings.Replace(specText, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	doc := api.Document{Path: "spec.md", Text: specText, SHA256: digest(specText), ExpectedRevision: created.Revision}
	status, raw := sendRawJSON(t, h.URL, http.MethodPut, base+id+".md/documents/spec.md", "put-key-1", "host-a", nil, doc)
	testassert.Eq(t, status, http.StatusOK, "putDocument alias status = %d (%s)", status, string(raw))

	var putFirst api.Task
	testassert.NoErr(t, json.Unmarshal(raw, &putFirst))

	assertReceiptPresence(t, proj, "put:"+id+":spec.md", "put:"+id+".md:spec.md", "put-key-1", "")
	status, raw = sendRawJSON(t, h.URL, http.MethodPut, base+id+"/documents/spec.md", "put-key-1", "host-a", nil, doc)
	testassert.Eq(t, status, http.StatusOK, "putDocument canonical replay status = %d (%s)", status, string(raw))

	var putReplay api.Task
	testassert.NoErr(t, json.Unmarshal(raw, &putReplay))
	testassert.False(t, putReplay.Revision != putFirst.Revision || putReplay.OperationID != putFirst.OperationID, "putDocument replay = (rev=%d, op=%q); want (rev=%d, op=%q)", putReplay.Revision, putReplay.OperationID, putFirst.Revision, putFirst.OperationID)

	diffDoc := doc
	diffDoc.Text = specText + "\nextra\n"
	diffDoc.SHA256 = digest(diffDoc.Text)
	status, raw = sendRawJSON(t, h.URL, http.MethodPut, base+id+"/documents/spec.md", "put-key-1", "host-a", nil, diffDoc)
	assertAPIErrorStatus(t, status, raw, http.StatusUnprocessableEntity, api.CodeIdempotencyMismatch)

	moveReq := api.Move{State: "todo", ExpectedRevision: &putFirst.Revision}
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+".md/move", "move-key-1", "host-a", nil, moveReq)
	testassert.Eq(t, status, http.StatusOK, "move alias status = %d (%s)", status, string(raw))

	var moveFirst api.Task
	testassert.NoErr(t, json.Unmarshal(raw, &moveFirst))

	assertReceiptPresence(t, proj, "move:"+id, "move:"+id+".md", "move-key-1", "")
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/move", "move-key-1", "host-a", nil, moveReq)
	testassert.Eq(t, status, http.StatusOK, "move canonical replay status = %d (%s)", status, string(raw))

	var moveReplay api.Task
	testassert.NoErr(t, json.Unmarshal(raw, &moveReplay))
	testassert.False(t, moveReplay.Revision != moveFirst.Revision || moveReplay.State != "todo" || moveReplay.OperationID != moveFirst.OperationID, "move replay = %+v; want %+v", moveReplay, moveFirst)

	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/move", "move-key-1", "host-a", nil, api.Move{State: "backlog"})
	assertAPIErrorStatus(t, status, raw, http.StatusUnprocessableEntity, api.CodeIdempotencyMismatch)

	claimReq := api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-1", Owner: "codex"}
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+".md/claim", "claim-key-1", "host-a", nil, claimReq)
	testassert.Eq(t, status, http.StatusOK, "claim alias status = %d (%s)", status, string(raw))

	var claimFirst api.ClaimGrant
	testassert.NoErr(t, json.Unmarshal(raw, &claimFirst))

	assertReceiptPresence(t, proj, "claim:"+id, "claim:"+id+".md", "claim-key-1", "")
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/claim", "claim-key-1", "host-a", nil, claimReq)
	testassert.Eq(t, status, http.StatusOK, "claim canonical replay status = %d (%s)", status, string(raw))

	var claimReplay api.ClaimGrant
	testassert.NoErr(t, json.Unmarshal(raw, &claimReplay))
	testassert.False(t, claimReplay.Token != claimFirst.Token || claimReplay.Claim.Generation != claimFirst.Claim.Generation || claimReplay.Task.Revision != claimFirst.Task.Revision, "claim replay = %+v; want %+v", claimReplay, claimFirst)

	diffClaim := claimReq
	diffClaim.Owner = "claude"
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/claim", "claim-key-1", "host-a", nil, diffClaim)
	assertAPIErrorStatus(t, status, raw, http.StatusUnprocessableEntity, api.CodeIdempotencyMismatch)
	holder := &client.Claim{Token: claimFirst.Token, Generation: claimFirst.Claim.Generation}

	reqInput := api.NewCollabRequest{Kind: api.RequestNote, Message: "check progress", FromClient: "host-b", TargetGeneration: claimFirst.Claim.Generation}

	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+".md/requests", "req-key-1", "host-b", nil, reqInput)
	testassert.Eq(t, status, http.StatusCreated, "createRequest alias status = %d (%s)", status, string(raw))

	var reqFirst api.CollabRequest
	testassert.NoErr(t, json.Unmarshal(raw, &reqFirst))

	assertReceiptPresence(t, proj, "request:"+id, "request:"+id+".md", "req-key-1", "")
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/requests", "req-key-1", "host-b", nil, reqInput)
	testassert.Eq(t, status, http.StatusCreated, "createRequest canonical replay status = %d (%s)", status, string(raw))

	var reqReplay api.CollabRequest
	testassert.NoErr(t, json.Unmarshal(raw, &reqReplay))
	testassert.False(t, reqReplay.ID != reqFirst.ID || reqReplay.Revision != reqFirst.Revision, "createRequest replay = %+v; want %+v", reqReplay, reqFirst)

	diffReq := reqInput
	diffReq.Message = "different message"
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/requests", "req-key-1", "host-b", nil, diffReq)
	assertAPIErrorStatus(t, status, raw, http.StatusUnprocessableEntity, api.CodeIdempotencyMismatch)

	ansInput := api.CollabAnswer{Status: api.RequestAccepted, Note: "acknowledged", ExpectedRevision: reqFirst.Revision}
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/requests/"+reqFirst.ID+"/answer", "ans-key-1", "host-a", holder, ansInput)
	testassert.Eq(t, status, http.StatusOK, "answerRequest canonical status = %d (%s)", status, string(raw))

	var ansFirst api.CollabRequest
	testassert.NoErr(t, json.Unmarshal(raw, &ansFirst))

	assertReceiptPresence(t, proj, "answer:"+id+":"+reqFirst.ID, "answer:"+id+".md:"+reqFirst.ID, "ans-key-1", holder.Token)
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+".md/requests/"+reqFirst.ID+"/answer", "ans-key-1", "host-a", holder, ansInput)
	testassert.Eq(t, status, http.StatusOK, "answerRequest alias replay status = %d (%s)", status, string(raw))

	var ansReplay api.CollabRequest
	testassert.NoErr(t, json.Unmarshal(raw, &ansReplay))
	testassert.False(t, ansReplay.Status != ansFirst.Status || ansReplay.Revision != ansFirst.Revision, "answerRequest replay = %+v; want %+v", ansReplay, ansFirst)

	diffAns := ansInput
	diffAns.Note = "other note"
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+".md/requests/"+reqFirst.ID+"/answer", "ans-key-1", "host-a", holder, diffAns)
	assertAPIErrorStatus(t, status, raw, http.StatusUnprocessableEntity, api.CodeIdempotencyMismatch)

	clock.seconds.Add(int64(2 * s.ttl / time.Second))
	shown, err := p.Show(t.Context(), id)
	testassert.NoErr(t, err)

	takeoverReq := api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "exec-2", Owner: "codex", Decision: "user-approved takeover", ExpectedGeneration: claimFirst.Claim.Generation, ExpectedRevision: shown.Revision}

	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+".md/takeover", "takeover-key-1", "host-b", nil, takeoverReq)
	testassert.Eq(t, status, http.StatusOK, "takeover alias status = %d (%s)", status, string(raw))

	var takeoverFirst api.ClaimGrant
	testassert.NoErr(t, json.Unmarshal(raw, &takeoverFirst))

	assertReceiptPresence(t, proj, "takeover:"+id, "takeover:"+id+".md", "takeover-key-1", "")
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/takeover", "takeover-key-1", "host-b", nil, takeoverReq)
	testassert.Eq(t, status, http.StatusOK, "takeover canonical replay status = %d (%s)", status, string(raw))

	var takeoverReplay api.ClaimGrant
	testassert.NoErr(t, json.Unmarshal(raw, &takeoverReplay))
	testassert.False(t, takeoverReplay.Token != takeoverFirst.Token || takeoverReplay.Claim.Generation != takeoverFirst.Claim.Generation || takeoverReplay.Task.Revision != takeoverFirst.Task.Revision, "takeover replay = %+v; want %+v", takeoverReplay, takeoverFirst)

	diffTakeover := takeoverReq
	diffTakeover.Decision = "different decision"
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/takeover", "takeover-key-1", "host-b", nil, diffTakeover)
	assertAPIErrorStatus(t, status, raw, http.StatusUnprocessableEntity, api.CodeIdempotencyMismatch)
}

func TestInvalidTaskIDWritesNoReceiptOnWriteRoutes(t *testing.T) {
	t.Parallel()
	s, h, _ := openRecoveryTest(t, quietIndexLogger())
	c, err := client.New(h.URL, "host-a")
	testassert.NoErr(t, err)

	info, err := c.Register(t.Context(), "demo", "")
	testassert.NoErr(t, err)

	proj, err := s.project(info.ID)
	testassert.NoErr(t, err)

	const badID = "INVALID_TASK"
	base := "/api/v1/projects/" + info.ID + "/tasks/" + badID

	cases := []struct {
		name   string
		method string
		path   string
		key    string
		body   any
	}{{name: "putDocument", method: http.MethodPut, path: base + "/documents/spec.md", key: "bad-put", body: api.Document{Path: "spec.md", Text: "x", SHA256: digest("x"), ExpectedRevision: 1}}, {name: "move", method: http.MethodPost, path: base + "/move", key: "bad-move", body: api.Move{State: "todo"}}, {name: "claim", method: http.MethodPost, path: base + "/claim", key: "bad-claim", body: api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-a", Owner: "codex"}}, {
		name:   "takeover",
		method: http.MethodPost,
		path:   base + "/takeover",
		key:    "bad-takeover",
		body:   api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-b", Owner: "codex", Decision: "dec-1", ExpectedGeneration: 1, ExpectedRevision: 1},
	}, {name: "execution", method: http.MethodPost, path: base + "/execution", key: "bad-exec", body: api.ExecutionUpdate{Action: api.ExecutionConfirm}}, {name: "createRequest", method: http.MethodPost, path: base + "/requests", key: "bad-req", body: api.NewCollabRequest{Kind: api.RequestNote, Message: "hi", FromClient: "host-a", TargetGeneration: 1}}, {name: "answerRequest", method: http.MethodPost, path: base + "/requests/req-1/answer", key: "bad-ans", body: api.CollabAnswer{Status: api.RequestAccepted}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, raw := sendRawJSON(t, h.URL, tc.method, tc.path, tc.key, "host-a", nil, tc.body)
			assertAPIErrorStatus(t, status, raw, http.StatusBadRequest, api.CodeInvalidRequest)
			if files := listReceiptFiles(t, proj); len(files) != 0 {
				t.Fatalf("%s wrote receipts for invalid task ID: %v", tc.name, files)
			}
		})
	}
}

func TestPublishDeliveryRejectsAliasAndInvalidIDWithoutReceipt(t *testing.T) {
	t.Parallel()
	s, h, clock := openRecoveryTest(t, quietIndexLogger())
	const remote = "git@example.invalid:demo.git"
	proj, p, id := prepareRemoteTodoTask(t, s, h, remote)

	grant, err := p.Claim(t.Context(), "claim-deliv", id, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-a", Owner: "codex"})
	testassert.NoErr(t, err)

	holder := &client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	const commit = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	base := "/api/v1/projects/" + p.ID() + "/tasks/"

	beforeReceipts := len(listReceiptFiles(t, proj))

	rejectCases := []struct {
		name      string
		urlTask   string
		inputTask string
		key       string
	}{{name: "alias_url_with_canonical_input", urlTask: id + ".md", inputTask: id, key: "deliv-alias-1"}, {name: "alias_url_with_alias_input", urlTask: id + ".md", inputTask: id + ".md", key: "deliv-alias-2"}, {name: "invalid_task_id", urlTask: "INVALID_TASK", inputTask: "INVALID_TASK", key: "deliv-bad-id"}}

	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			ev := api.DeliveryEvidence{
				TaskID:       tc.inputTask,
				ExecutionID:  grant.Claim.ExecutionID,
				Generation:   grant.Claim.Generation,
				CardRevision: grant.Task.Revision,
				Commit:       commit,
				Ref:          api.DeliveryRef(proj.info.ID, tc.urlTask, grant.Claim.Generation, commit),
				Remote:       remote,
				ObservedAt:   clock.now(),
			}
			status, raw := sendRawJSON(t, h.URL, http.MethodPost, base+tc.urlTask+"/deliveries", tc.key, "host-a", holder, ev)
			assertAPIErrorStatus(t, status, raw, http.StatusBadRequest, api.CodeInvalidRequest)
			if got := len(listReceiptFiles(t, proj)); got != beforeReceipts {
				t.Fatalf("%s wrote receipt files: before=%d after=%d", tc.name, beforeReceipts, got)
			}
		})
	}

	validEv := api.DeliveryEvidence{
		TaskID:       id,
		ExecutionID:  grant.Claim.ExecutionID,
		Generation:   grant.Claim.Generation,
		CardRevision: grant.Task.Revision,
		Commit:       commit,
		Ref:          api.DeliveryRef(proj.info.ID, id, grant.Claim.Generation, commit),
		Remote:       remote,
		ObservedAt:   clock.now(),
	}
	status, raw := sendRawJSON(t, h.URL, http.MethodPost, base+id+"/deliveries", "deliv-ok", "host-a", holder, validEv)
	testassert.Eq(t, status, http.StatusOK, "canonical publishDelivery status = %d (%s)", status, string(raw))

	assertReceiptPresence(t, proj, "delivery:"+id, "delivery:"+id+".md", "deliv-ok", holder.Token)
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/deliveries", "deliv-ok", "host-a", holder, validEv)
	testassert.Eq(t, status, http.StatusOK, "canonical publishDelivery replay status = %d (%s)", status, string(raw))
}
