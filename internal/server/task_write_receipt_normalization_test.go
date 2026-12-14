package server

import (
	"bytes"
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
	"github.com/dualface/kander/v2/internal/client"
)

func sendRawJSON(t *testing.T, baseURL, method, path, key, clientID string, claim *client.Claim, body any) (int, []byte) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, baseURL+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		t.Fatal(err)
	}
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
	if status != wantStatus {
		t.Fatalf("status = %d (%s); want %d (%s)", status, string(data), wantStatus, wantCode)
	}
	got := decodeAPIError(t, data)
	if got.Code != wantCode {
		t.Fatalf("error code = %q (%s); want %q", got.Code, string(data), wantCode)
	}
}

func assertReceiptPresence(t *testing.T, proj *project, canonicalOp, aliasOp, key, token string) {
	t.Helper()
	canonicalPath := filepath.Join(proj.root, scopedReceiptPath(canonicalOp, key, token))
	if _, err := os.Stat(canonicalPath); err != nil {
		t.Fatalf("expected canonical receipt %s (%s): %v", canonicalOp, canonicalPath, err)
	}
	aliasPath := filepath.Join(proj.root, scopedReceiptPath(aliasOp, key, token))
	if _, err := os.Stat(aliasPath); !os.IsNotExist(err) {
		t.Fatalf("alias receipt %s (%s) must not exist, stat err = %v", aliasOp, aliasPath, err)
	}
}

func listReceiptFiles(t *testing.T, proj *project) []string {
	t.Helper()
	dir := filepath.Join(proj.root, servicePath("receipts"))
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		t.Fatal(err)
	}
	var files []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, relErr := filepath.Rel(dir, path)
			if relErr != nil {
				return relErr
			}
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func prepareRemoteTodoTask(t *testing.T, s *Server, h *httptest.Server, remote string) (*project, *client.Project, string) {
	t.Helper()
	c, err := client.New(h.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	c.Retries = 0
	info, err := c.Register(t.Context(), "demo", remote)
	if err != nil {
		t.Fatal(err)
	}
	p := c.Project(info.ID)
	task, err := p.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "norm-receipt", Title: "Normalize receipt", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	if task, err = p.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = p.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil); err != nil {
		t.Fatal(err)
	}
	proj, err := s.project(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	return proj, p, task.TaskID
}

func TestExecutionAliasAndCanonicalShareReceiptAndOperationID(t *testing.T) {
	s, h, _ := openRecoveryTest(t, quietIndexLogger())
	proj, p, id := prepareRemoteTodoTask(t, s, h, "git@example.invalid:demo.git")

	grant, err := p.Claim(t.Context(), "claim-start", id, api.ClaimRequest{
		BranchMode:  "main-develop",
		ClientID:    "host-a",
		ExecutionID: "exec-a",
		Owner:       "codex",
		Start:       &api.StartInput{Session: "sess-init", Window: "win-init", ExecResolved: "/usr/bin/codex"},
	})
	if err != nil {
		t.Fatal(err)
	}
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
			payload: api.ExecutionUpdate{
				Action:           api.ExecutionWorkspace,
				Branch:           api.ExecutionBranch(proj.info.ID, id, holder.Generation),
				ExpectedRevision: grant.Task.Revision,
			},
			different: api.ExecutionUpdate{
				Action:           api.ExecutionWorkspace,
				Branch:           api.ExecutionBranch(proj.info.ID, id, holder.Generation),
				ExpectedRevision: grant.Task.Revision + 1,
			},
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
		},
		{
			name:      "confirm_alias_then_canonical",
			key:       "exec-confirm-1",
			firstID:   id + ".md",
			retryID:   id,
			payload:   api.ExecutionUpdate{Action: api.ExecutionConfirm},
			different: api.ExecutionUpdate{Action: api.ExecutionConfirm, SessionAfter: "sess-diff"},
		},
	}

	for _, tc := range cases {
		status, raw := sendRawJSON(t, h.URL, http.MethodPost, base+tc.firstID+"/execution", tc.key, "host-a", holder, tc.payload)
		if status != http.StatusOK {
			t.Fatalf("%s first status = %d (%s)", tc.name, status, string(raw))
		}
		var first api.Task
		if err := json.Unmarshal(raw, &first); err != nil {
			t.Fatal(err)
		}
		if first.OperationID == "" {
			t.Fatalf("%s first OperationID is empty: %+v", tc.name, first)
		}
		assertReceiptPresence(t, proj, "execution:"+id, "execution:"+id+".md", tc.key, holder.Token)

		status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+tc.retryID+"/execution", tc.key, "host-a", holder, tc.payload)
		if status != http.StatusOK {
			t.Fatalf("%s replay status = %d (%s)", tc.name, status, string(raw))
		}
		var replay api.Task
		if err := json.Unmarshal(raw, &replay); err != nil {
			t.Fatal(err)
		}
		if replay.OperationID == "" || replay.OperationID != first.OperationID || replay.Revision != first.Revision {
			t.Fatalf("%s replay = (rev=%d, op=%q); want (rev=%d, op=%q)", tc.name, replay.Revision, replay.OperationID, first.Revision, first.OperationID)
		}
		shown, err := p.Show(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if shown.Revision != first.Revision || shown.OperationID != first.OperationID {
			t.Fatalf("%s board after replay = (rev=%d, op=%q); want (rev=%d, op=%q)", tc.name, shown.Revision, shown.OperationID, first.Revision, first.OperationID)
		}
		status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+tc.retryID+"/execution", tc.key, "host-a", holder, tc.different)
		assertAPIErrorStatus(t, status, raw, http.StatusUnprocessableEntity, api.CodeIdempotencyMismatch)
	}
}

func TestExecutionAliasCrashRecoveryReplaysToBothPaths(t *testing.T) {
	for _, stage := range []string{"prepared", "files"} {
		t.Run(stage, func(t *testing.T) {
			s, h, clock := openRecoveryTest(t, quietIndexLogger())
			proj, p, id := recoveryProject(t, s, h)
			grant, err := p.Claim(t.Context(), "claim-crash", id, api.ClaimRequest{
				BranchMode:  "main-develop",
				ClientID:    "host-a",
				ExecutionID: "exec-a",
				Owner:       "codex",
				Start:       &api.StartInput{Session: "sess-1", Window: "win-1", ExecResolved: "/usr/bin/codex"},
			})
			if err != nil {
				t.Fatal(err)
			}
			holder := &client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}

			var blocked atomic.Bool
			blocked.Store(true)
			s.indexFault = func(_ *project, phase string) error {
				if phase == "recover" && blocked.Load() {
					return errInterruptedPublication
				}
				return nil
			}
			s.indexRetryDelay = func(int) time.Duration { return 5 * time.Millisecond }
			failPublicationOnce(s, stage)

			const key = "exec-crash-alias"
			payload := api.ExecutionUpdate{
				Action:        api.ExecutionConfirm,
				SessionBefore: "sess-1",
				SessionAfter:  "sess-confirmed",
			}
			base := "/api/v1/projects/" + p.ID() + "/tasks/"
			status, raw := sendRawJSON(t, h.URL, http.MethodPost, base+id+".md/execution", key, "host-a", holder, payload)
			if stage == "prepared" {
				assertAPIErrorStatus(t, status, raw, http.StatusInternalServerError, api.CodeInternal)
			} else if status != http.StatusOK {
				t.Fatalf("stage %s expected staged replay 200, got %d (%s)", stage, status, string(raw))
			}

			op := onlyPreparedID(t, proj)
			clock.seconds.Add(int64(2 * s.ttl / time.Second))
			blocked.Store(false)
			waitForRecoveryList(t, p)
			if left := preparedIDs(t, proj); len(left) != 0 {
				t.Fatalf("prepared operations left after recovery: %v", left)
			}

			assertReceiptPresence(t, proj, "execution:"+id, "execution:"+id+".md", key, holder.Token)
			var stored receipt
			found, err := readJSON(proj.root, scopedReceiptPath("execution:"+id, key, holder.Token), &stored)
			if err != nil || !found || stored.Status != receiptDone || stored.Operation != "execution:"+id {
				t.Fatalf("recovered receipt = (%+v, found=%v, err=%v)", stored, found, err)
			}
			shown, err := p.Show(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			if shown.Revision != grant.Task.Revision+1 || shown.OperationID == "" || shown.OperationID != op {
				t.Fatalf("shown after recovery = (rev=%d, op=%q); want (rev=%d, op=%q)", shown.Revision, shown.OperationID, grant.Task.Revision+1, op)
			}

			for _, pathID := range []string{id, id + ".md"} {
				status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+pathID+"/execution", key, "host-a", holder, payload)
				if status != http.StatusOK {
					t.Fatalf("retry via %s status = %d (%s)", pathID, status, string(raw))
				}
				var replayed api.Task
				if err := json.Unmarshal(raw, &replayed); err != nil {
					t.Fatal(err)
				}
				if replayed.OperationID == "" || replayed.OperationID != shown.OperationID || replayed.Revision != shown.Revision {
					t.Fatalf("retry via %s = (rev=%d, op=%q); want (rev=%d, op=%q)", pathID, replayed.Revision, replayed.OperationID, shown.Revision, shown.OperationID)
				}
			}
		})
	}
}

func TestTaskWriteRoutesShareCanonicalReceiptAcrossAlias(t *testing.T) {
	s, h, clock := openRecoveryTest(t, quietIndexLogger())
	c, err := client.New(h.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	c.Retries = 0
	info, err := c.Register(t.Context(), "demo", "")
	if err != nil {
		t.Fatal(err)
	}
	p := c.Project(info.ID)
	proj, err := s.project(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	created, err := p.NewTask(t.Context(), "new-task", api.NewTask{Type: "feature", Slug: "alias-routes", Title: "Alias routes", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	id := created.TaskID
	base := "/api/v1/projects/" + info.ID + "/tasks/"

	// 1. putDocument: .md -> canonical
	specText := strings.ReplaceAll(created.Text, "<FILL_IN>", "filled")
	specText = strings.Replace(specText, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	specText = strings.Replace(specText, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	specText = strings.Replace(specText, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	doc := api.Document{Path: "spec.md", Text: specText, SHA256: digest(specText), ExpectedRevision: created.Revision}
	status, raw := sendRawJSON(t, h.URL, http.MethodPut, base+id+".md/documents/spec.md", "put-key-1", "host-a", nil, doc)
	if status != http.StatusOK {
		t.Fatalf("putDocument alias status = %d (%s)", status, string(raw))
	}
	var putFirst api.Task
	if err := json.Unmarshal(raw, &putFirst); err != nil {
		t.Fatal(err)
	}
	assertReceiptPresence(t, proj, "put:"+id+":spec.md", "put:"+id+".md:spec.md", "put-key-1", "")
	status, raw = sendRawJSON(t, h.URL, http.MethodPut, base+id+"/documents/spec.md", "put-key-1", "host-a", nil, doc)
	if status != http.StatusOK {
		t.Fatalf("putDocument canonical replay status = %d (%s)", status, string(raw))
	}
	var putReplay api.Task
	if err := json.Unmarshal(raw, &putReplay); err != nil {
		t.Fatal(err)
	}
	if putReplay.Revision != putFirst.Revision || putReplay.OperationID != putFirst.OperationID {
		t.Fatalf("putDocument replay = (rev=%d, op=%q); want (rev=%d, op=%q)", putReplay.Revision, putReplay.OperationID, putFirst.Revision, putFirst.OperationID)
	}
	diffDoc := doc
	diffDoc.Text = specText + "\nextra\n"
	diffDoc.SHA256 = digest(diffDoc.Text)
	status, raw = sendRawJSON(t, h.URL, http.MethodPut, base+id+"/documents/spec.md", "put-key-1", "host-a", nil, diffDoc)
	assertAPIErrorStatus(t, status, raw, http.StatusUnprocessableEntity, api.CodeIdempotencyMismatch)

	// 2. move: .md -> canonical
	moveReq := api.Move{State: "todo", ExpectedRevision: &putFirst.Revision}
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+".md/move", "move-key-1", "host-a", nil, moveReq)
	if status != http.StatusOK {
		t.Fatalf("move alias status = %d (%s)", status, string(raw))
	}
	var moveFirst api.Task
	if err := json.Unmarshal(raw, &moveFirst); err != nil {
		t.Fatal(err)
	}
	assertReceiptPresence(t, proj, "move:"+id, "move:"+id+".md", "move-key-1", "")
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/move", "move-key-1", "host-a", nil, moveReq)
	if status != http.StatusOK {
		t.Fatalf("move canonical replay status = %d (%s)", status, string(raw))
	}
	var moveReplay api.Task
	if err := json.Unmarshal(raw, &moveReplay); err != nil {
		t.Fatal(err)
	}
	if moveReplay.Revision != moveFirst.Revision || moveReplay.State != "todo" || moveReplay.OperationID != moveFirst.OperationID {
		t.Fatalf("move replay = %+v; want %+v", moveReplay, moveFirst)
	}
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/move", "move-key-1", "host-a", nil, api.Move{State: "backlog"})
	assertAPIErrorStatus(t, status, raw, http.StatusUnprocessableEntity, api.CodeIdempotencyMismatch)

	// 3. claim: .md -> canonical
	claimReq := api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-1", Owner: "codex"}
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+".md/claim", "claim-key-1", "host-a", nil, claimReq)
	if status != http.StatusOK {
		t.Fatalf("claim alias status = %d (%s)", status, string(raw))
	}
	var claimFirst api.ClaimGrant
	if err := json.Unmarshal(raw, &claimFirst); err != nil {
		t.Fatal(err)
	}
	assertReceiptPresence(t, proj, "claim:"+id, "claim:"+id+".md", "claim-key-1", "")
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/claim", "claim-key-1", "host-a", nil, claimReq)
	if status != http.StatusOK {
		t.Fatalf("claim canonical replay status = %d (%s)", status, string(raw))
	}
	var claimReplay api.ClaimGrant
	if err := json.Unmarshal(raw, &claimReplay); err != nil {
		t.Fatal(err)
	}
	if claimReplay.Token != claimFirst.Token || claimReplay.Claim.Generation != claimFirst.Claim.Generation || claimReplay.Task.Revision != claimFirst.Task.Revision {
		t.Fatalf("claim replay = %+v; want %+v", claimReplay, claimFirst)
	}
	diffClaim := claimReq
	diffClaim.Owner = "claude"
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/claim", "claim-key-1", "host-a", nil, diffClaim)
	assertAPIErrorStatus(t, status, raw, http.StatusUnprocessableEntity, api.CodeIdempotencyMismatch)
	holder := &client.Claim{Token: claimFirst.Token, Generation: claimFirst.Claim.Generation}

	// 4. createRequest: .md -> canonical
	reqInput := api.NewCollabRequest{
		Kind:             api.RequestNote,
		Message:          "check progress",
		FromClient:       "host-b",
		TargetGeneration: claimFirst.Claim.Generation,
	}
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+".md/requests", "req-key-1", "host-b", nil, reqInput)
	if status != http.StatusCreated {
		t.Fatalf("createRequest alias status = %d (%s)", status, string(raw))
	}
	var reqFirst api.CollabRequest
	if err := json.Unmarshal(raw, &reqFirst); err != nil {
		t.Fatal(err)
	}
	assertReceiptPresence(t, proj, "request:"+id, "request:"+id+".md", "req-key-1", "")
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/requests", "req-key-1", "host-b", nil, reqInput)
	if status != http.StatusCreated {
		t.Fatalf("createRequest canonical replay status = %d (%s)", status, string(raw))
	}
	var reqReplay api.CollabRequest
	if err := json.Unmarshal(raw, &reqReplay); err != nil {
		t.Fatal(err)
	}
	if reqReplay.ID != reqFirst.ID || reqReplay.Revision != reqFirst.Revision {
		t.Fatalf("createRequest replay = %+v; want %+v", reqReplay, reqFirst)
	}
	diffReq := reqInput
	diffReq.Message = "different message"
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/requests", "req-key-1", "host-b", nil, diffReq)
	assertAPIErrorStatus(t, status, raw, http.StatusUnprocessableEntity, api.CodeIdempotencyMismatch)

	// 5. answerRequest: canonical -> .md
	ansInput := api.CollabAnswer{Status: api.RequestAccepted, Note: "acknowledged", ExpectedRevision: reqFirst.Revision}
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/requests/"+reqFirst.ID+"/answer", "ans-key-1", "host-a", holder, ansInput)
	if status != http.StatusOK {
		t.Fatalf("answerRequest canonical status = %d (%s)", status, string(raw))
	}
	var ansFirst api.CollabRequest
	if err := json.Unmarshal(raw, &ansFirst); err != nil {
		t.Fatal(err)
	}
	assertReceiptPresence(t, proj, "answer:"+id+":"+reqFirst.ID, "answer:"+id+".md:"+reqFirst.ID, "ans-key-1", holder.Token)
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+".md/requests/"+reqFirst.ID+"/answer", "ans-key-1", "host-a", holder, ansInput)
	if status != http.StatusOK {
		t.Fatalf("answerRequest alias replay status = %d (%s)", status, string(raw))
	}
	var ansReplay api.CollabRequest
	if err := json.Unmarshal(raw, &ansReplay); err != nil {
		t.Fatal(err)
	}
	if ansReplay.Status != ansFirst.Status || ansReplay.Revision != ansFirst.Revision {
		t.Fatalf("answerRequest replay = %+v; want %+v", ansReplay, ansFirst)
	}
	diffAns := ansInput
	diffAns.Note = "other note"
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+".md/requests/"+reqFirst.ID+"/answer", "ans-key-1", "host-a", holder, diffAns)
	assertAPIErrorStatus(t, status, raw, http.StatusUnprocessableEntity, api.CodeIdempotencyMismatch)

	// 6. takeover: .md -> canonical (after lease expiration)
	clock.seconds.Add(int64(2 * s.ttl / time.Second))
	shown, err := p.Show(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	takeoverReq := api.ClaimRequest{
		BranchMode:         "main-develop",
		ClientID:           "host-b",
		ExecutionID:        "exec-2",
		Owner:              "codex",
		Decision:           "user-approved takeover",
		ExpectedGeneration: claimFirst.Claim.Generation,
		ExpectedRevision:   shown.Revision,
	}
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+".md/takeover", "takeover-key-1", "host-b", nil, takeoverReq)
	if status != http.StatusOK {
		t.Fatalf("takeover alias status = %d (%s)", status, string(raw))
	}
	var takeoverFirst api.ClaimGrant
	if err := json.Unmarshal(raw, &takeoverFirst); err != nil {
		t.Fatal(err)
	}
	assertReceiptPresence(t, proj, "takeover:"+id, "takeover:"+id+".md", "takeover-key-1", "")
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/takeover", "takeover-key-1", "host-b", nil, takeoverReq)
	if status != http.StatusOK {
		t.Fatalf("takeover canonical replay status = %d (%s)", status, string(raw))
	}
	var takeoverReplay api.ClaimGrant
	if err := json.Unmarshal(raw, &takeoverReplay); err != nil {
		t.Fatal(err)
	}
	if takeoverReplay.Token != takeoverFirst.Token || takeoverReplay.Claim.Generation != takeoverFirst.Claim.Generation || takeoverReplay.Task.Revision != takeoverFirst.Task.Revision {
		t.Fatalf("takeover replay = %+v; want %+v", takeoverReplay, takeoverFirst)
	}
	diffTakeover := takeoverReq
	diffTakeover.Decision = "different decision"
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/takeover", "takeover-key-1", "host-b", nil, diffTakeover)
	assertAPIErrorStatus(t, status, raw, http.StatusUnprocessableEntity, api.CodeIdempotencyMismatch)
}

func TestInvalidTaskIDWritesNoReceiptOnWriteRoutes(t *testing.T) {
	s, h, _ := openRecoveryTest(t, quietIndexLogger())
	c, err := client.New(h.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	info, err := c.Register(t.Context(), "demo", "")
	if err != nil {
		t.Fatal(err)
	}
	proj, err := s.project(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	const badID = "INVALID_TASK"
	base := "/api/v1/projects/" + info.ID + "/tasks/" + badID

	cases := []struct {
		name   string
		method string
		path   string
		key    string
		body   any
	}{
		{
			name:   "putDocument",
			method: http.MethodPut,
			path:   base + "/documents/spec.md",
			key:    "bad-put",
			body:   api.Document{Path: "spec.md", Text: "x", SHA256: digest("x"), ExpectedRevision: 1},
		},
		{
			name:   "move",
			method: http.MethodPost,
			path:   base + "/move",
			key:    "bad-move",
			body:   api.Move{State: "todo"},
		},
		{
			name:   "claim",
			method: http.MethodPost,
			path:   base + "/claim",
			key:    "bad-claim",
			body:   api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-a", Owner: "codex"},
		},
		{
			name:   "takeover",
			method: http.MethodPost,
			path:   base + "/takeover",
			key:    "bad-takeover",
			body:   api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-b", Owner: "codex", Decision: "dec-1", ExpectedGeneration: 1, ExpectedRevision: 1},
		},
		{
			name:   "execution",
			method: http.MethodPost,
			path:   base + "/execution",
			key:    "bad-exec",
			body:   api.ExecutionUpdate{Action: api.ExecutionConfirm},
		},
		{
			name:   "createRequest",
			method: http.MethodPost,
			path:   base + "/requests",
			key:    "bad-req",
			body:   api.NewCollabRequest{Kind: api.RequestNote, Message: "hi", FromClient: "host-a", TargetGeneration: 1},
		},
		{
			name:   "answerRequest",
			method: http.MethodPost,
			path:   base + "/requests/req-1/answer",
			key:    "bad-ans",
			body:   api.CollabAnswer{Status: api.RequestAccepted},
		},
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
	s, h, clock := openRecoveryTest(t, quietIndexLogger())
	const remote = "git@example.invalid:demo.git"
	proj, p, id := prepareRemoteTodoTask(t, s, h, remote)

	grant, err := p.Claim(t.Context(), "claim-deliv", id, api.ClaimRequest{
		BranchMode:  "main-develop",
		ClientID:    "host-a",
		ExecutionID: "exec-a",
		Owner:       "codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	holder := &client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	const commit = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	base := "/api/v1/projects/" + p.ID() + "/tasks/"

	beforeReceipts := len(listReceiptFiles(t, proj))

	rejectCases := []struct {
		name      string
		urlTask   string
		inputTask string
		key       string
	}{
		{
			name:      "alias_url_with_canonical_input",
			urlTask:   id + ".md",
			inputTask: id,
			key:       "deliv-alias-1",
		},
		{
			name:      "alias_url_with_alias_input",
			urlTask:   id + ".md",
			inputTask: id + ".md",
			key:       "deliv-alias-2",
		},
		{
			name:      "invalid_task_id",
			urlTask:   "INVALID_TASK",
			inputTask: "INVALID_TASK",
			key:       "deliv-bad-id",
		},
	}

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

	// Canonical delivery publication and same-key replay still succeed.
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
	if status != http.StatusOK {
		t.Fatalf("canonical publishDelivery status = %d (%s)", status, string(raw))
	}
	assertReceiptPresence(t, proj, "delivery:"+id, "delivery:"+id+".md", "deliv-ok", holder.Token)
	status, raw = sendRawJSON(t, h.URL, http.MethodPost, base+id+"/deliveries", "deliv-ok", "host-a", holder, validEv)
	if status != http.StatusOK {
		t.Fatalf("canonical publishDelivery replay status = %d (%s)", status, string(raw))
	}
}
