package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientcredential"
	"github.com/dualface/kander/v2/internal/statemachine/clientlocalguards"
	"github.com/dualface/kander/v2/internal/statemachine/clientrequestreceipt"
)

func TestClientCredentialKernelRefinementAndTombstones(t *testing.T) {
	// Negative controls on ClientCredential kernel (refusal leaves state unchanged).
	s0 := clientcredential.Initial(clientCredentialParams)
	if next, ok := clientcredential.Step(s0, clientcredential.SaveNew{Gen: 0, SameExecAsHead: true}, clientCredentialParams); ok || next != s0 {
		t.Fatalf("SaveNew(gen=0) must refuse unchanged: ok=%v next=%+v", ok, next)
	}
	sTomb, ok := clientcredential.Step(s0, clientcredential.Remove{IdMatch: false, CheckOk: true, PreserveRetained: false}, clientCredentialParams)
	if !ok || !clientcredential.IsReleased(sTomb, clientCredentialParams) || !clientcredential.HasRetained(sTomb, clientCredentialParams) {
		t.Fatalf("Remove from absent must write released tombstone: ok=%v state=%+v", ok, sTomb)
	}
	if next, ok := clientcredential.Step(sTomb, clientcredential.SaveNew{Gen: 1, SameExecAsHead: true}, clientCredentialParams); ok || next != sTomb {
		t.Fatalf("SaveNew after released tombstone must refuse unchanged: ok=%v next=%+v", ok, next)
	}
	if next, ok := clientcredential.Step(sTomb, clientcredential.MergeWrite{IdMatch: true, SessCompatible: true}, clientCredentialParams); ok || next != sTomb {
		t.Fatalf("MergeWrite after released tombstone must refuse unchanged: ok=%v next=%+v", ok, next)
	}
	sAct, ok := clientcredential.Step(s0, clientcredential.SaveNew{Gen: 1, SameExecAsHead: false}, clientCredentialParams)
	if !ok || !clientcredential.IsActive(sAct, clientCredentialParams) || !clientcredential.IsLatest(sAct, clientCredentialParams) {
		t.Fatalf("SaveNew(gen=1) must activate and point latest: ok=%v state=%+v", ok, sAct)
	}
	if next, ok := clientcredential.Step(sAct, clientcredential.Remove{IdMatch: true, CheckOk: false}, clientCredentialParams); ok || next != sAct {
		t.Fatalf("Remove with CheckOk=false must refuse unchanged: ok=%v next=%+v", ok, next)
	}
	if next, ok := clientcredential.Step(sAct, clientcredential.Remove{IdMatch: false, CheckOk: true}, clientCredentialParams); ok || next != sAct {
		t.Fatalf("Remove with IdMatch=false on active must refuse unchanged: ok=%v next=%+v", ok, next)
	}

	// Real filesystem credential store refinement with kernel trace verification.
	var credMu sync.Mutex
	var credTraces []clientKernelTrace
	restoreCred := setClientKernelObserver(func(tr clientKernelTrace) {
		if tr.Machine == "clientcredential" {
			credMu.Lock()
			credTraces = append(credTraces, tr)
			credMu.Unlock()
		}
	})
	defer restoreCred()

	home := t.TempDir()
	srvURL := "http://127.0.0.1:7979"
	cl, err := client.New(srvURL, "c-cred-test")
	if err != nil {
		t.Fatal(err)
	}
	sess := &Session{Home: home, ServerURL: srvURL, Client: cl, Info: api.Project{ID: "p-cred", Name: "cred"}}
	taskID := "20261211-cred-task"

	// 1. RemoveCredential from absent writes .released tombstone and blocks later SaveCredential/WriteCredential.
	absentCred := Credential{
		ServerURL: srvURL, ClientID: "c-cred-test", ProjectID: "p-cred",
		TaskID: taskID, ExecutionID: "x-absent", Generation: 1, Token: "tok-0",
	}
	if err := RemoveCredential(home, absentCred); err != nil {
		t.Fatalf("RemoveCredential from absent failed: %v", err)
	}
	if err := sess.SaveCredential(absentCred); !errors.Is(err, ErrCredentialReleased) {
		t.Fatalf("SaveCredential after absent tombstone = %v, want ErrCredentialReleased", err)
	}
	if err := WriteCredential(home, absentCred); !errors.Is(err, ErrCredentialReleased) {
		t.Fatalf("WriteCredential after absent tombstone = %v, want ErrCredentialReleased", err)
	}

	// 2. Generation 1 save, monotonic fact merge, and session conflict refusal.
	c1 := Credential{
		ServerURL: srvURL, ClientID: "c-cred-test", ProjectID: "p-cred",
		TaskID: taskID, ExecutionID: "x-gen1", Generation: 1, Token: "tok-1",
		Session: "codex", Window: "tmux:%1",
	}
	if err := sess.SaveCredential(c1); err != nil {
		t.Fatalf("SaveCredential gen=1 failed: %v", err)
	}
	c1Up := c1
	c1Up.Session = "codex ref-1"
	c1Up.Lost = true
	c1Up.Delivered = []string{"req-1", "req-2"}
	c1Up.StopAttempts = []string{"t-1", "t-2"}
	if err := WriteCredential(home, c1Up); err != nil {
		t.Fatalf("WriteCredential merge failed: %v", err)
	}
	// Delayed partial writer carrying only a subset of Delivered/StopAttempts
	// cannot erase Lost, Session reference, or any omitted ID/target.
	c1Partial := c1
	c1Partial.Session = "codex"
	c1Partial.Delivered = []string{"req-2"}
	c1Partial.StopAttempts = []string{"t-2"}
	if err := WriteCredential(home, c1Partial); err != nil {
		t.Fatalf("WriteCredential partial merge failed: %v", err)
	}
	got, found, err := sess.credentialFor(taskID, "x-gen1")
	if err != nil || !found {
		t.Fatalf("credentialFor x-gen1: found=%v err=%v", found, err)
	}
	if !got.Lost || !slices.Contains(got.Delivered, "req-1") || !slices.Contains(got.Delivered, "req-2") ||
		!slices.Contains(got.StopAttempts, "t-1") || !slices.Contains(got.StopAttempts, "t-2") || got.Session != "codex ref-1" {
		t.Fatalf("monotonic facts or per-ID sets regressed: %+v", got)
	}
	// Conflicting session is refused without mutating disk.
	c1Bad := c1
	c1Bad.Session = "claude ref-other"
	if err := WriteCredential(home, c1Bad); err == nil {
		t.Fatal("conflicting session write must fail")
	}

	// 3. opts.Check failure leaves active credential intact without tombstone.
	checkErr := errors.New("blocked by check")
	if err := RemoveCredential(home, c1, CredentialRemovalOptions{Check: func(Credential) error { return checkErr }}); !errors.Is(err, checkErr) {
		t.Fatalf("RemoveCredential with failing Check = %v, want %v", err, checkErr)
	}
	if _, found, err := sess.credentialFor(taskID, "x-gen1"); err != nil || !found {
		t.Fatalf("failed Check must keep credential active: found=%v err=%v", found, err)
	}

	// 4. Successor gen=2 advances head and latest; releasing gen=1 preserves gen=2 latest;
	// releasing gen=2 preserves latest-generation=2 so gen=1 cannot resurrect.
	c2 := Credential{
		ServerURL: srvURL, ClientID: "c-cred-test", ProjectID: "p-cred",
		TaskID: taskID, ExecutionID: "x-gen2", Generation: 2, Token: "tok-2",
	}
	if err := sess.SaveCredential(c2); err != nil {
		t.Fatalf("SaveCredential gen=2 failed: %v", err)
	}
	if err := RemoveCredential(home, c1); err != nil {
		t.Fatalf("RemoveCredential gen=1 failed: %v", err)
	}
	bindProcess(t, "", "")
	latest, found, err := sess.Credential(taskID)
	if err != nil || !found || latest.ExecutionID != "x-gen2" {
		t.Fatalf("removing gen=1 must preserve gen=2 latest: found=%v exec=%q err=%v", found, latest.ExecutionID, err)
	}
	if err := RemoveCredential(home, c2); err != nil {
		t.Fatalf("RemoveCredential gen=2 failed: %v", err)
	}
	// Idempotent second RemoveCredential sees CredFileReleased on disk.
	if err := RemoveCredential(home, c2); err != nil {
		t.Fatalf("idempotent RemoveCredential gen=2 failed: %v", err)
	}
	c1NewExec := Credential{
		ServerURL: srvURL, ClientID: "c-cred-test", ProjectID: "p-cred",
		TaskID: taskID, ExecutionID: "x-stale1", Generation: 1, Token: "tok-s",
	}
	if err := sess.SaveCredential(c1NewExec); !api.IsCode(err, api.CodeLeaseInvalid) {
		t.Fatalf("stale SaveCredential after gen=2 release = %v, want lease_invalid", err)
	}

	credMu.Lock()
	sawPerIDDeliv, sawPerTargetStop, sawRemoveNonLatest, sawRemoveLatest, sawRemoveReleased := false, false, false, false, false
	for _, tr := range credTraces {
		before, _ := tr.Before.(clientcredential.State)
		after, _ := tr.Expected.(clientcredential.State)
		switch ev := tr.Event.(type) {
		case clientcredential.MergeWrite:
			if tr.Accepted && before.Delivered && !ev.NewDelivered && after.Delivered {
				sawPerIDDeliv = true
			}
			if tr.Accepted && before.StopAttempted && !ev.NewStop && after.StopAttempted {
				sawPerTargetStop = true
			}
		case clientcredential.Remove:
			if tr.Accepted && before.File == clientcredential.CredFileActive && !before.LatestPointsHere && before.HeadGen == 2 && before.ExecGen == 1 && after.File == clientcredential.CredFileReleased {
				sawRemoveNonLatest = true
			}
			if tr.Accepted && before.File == clientcredential.CredFileActive && before.LatestPointsHere && !after.LatestPointsHere && after.File == clientcredential.CredFileReleased {
				sawRemoveLatest = true
			}
			if tr.Accepted && before.File == clientcredential.CredFileReleased && after.File == clientcredential.CredFileReleased {
				sawRemoveReleased = true
			}
		}
	}
	credMu.Unlock()
	if !sawPerIDDeliv || !sawPerTargetStop || !sawRemoveNonLatest || !sawRemoveLatest || !sawRemoveReleased {
		t.Fatalf("missing clientcredential refinement traces: perIDDeliv=%v perTargetStop=%v removeNonLatest=%v removeLatest=%v removeReleased=%v",
			sawPerIDDeliv, sawPerTargetStop, sawRemoveNonLatest, sawRemoveLatest, sawRemoveReleased)
	}
}

func TestClientRequestReceiptKernelRefinementAndInspectMiss(t *testing.T) {
	// Negative controls on ClientRequestReceipt kernel.
	r0 := clientrequestreceipt.Initial(clientReceiptParams)
	if next, ok := clientrequestreceipt.Step(r0, clientrequestreceipt.BeginRecover{}, clientReceiptParams); ok || next != r0 {
		t.Fatalf("BeginRecover from absent must refuse unchanged: ok=%v", ok)
	}
	if next, ok := clientrequestreceipt.Step(r0, clientrequestreceipt.BeginSend{NewKey: 0, NewInput: 1}, clientReceiptParams); ok || next != r0 {
		t.Fatalf("BeginSend(NewKey=0) must refuse unchanged: ok=%v", ok)
	}
	if next, ok := clientrequestreceipt.Step(r0, clientrequestreceipt.BeginSend{NewKey: 1, NewInput: 0}, clientReceiptParams); ok || next != r0 {
		t.Fatalf("BeginSend(NewInput=0) must refuse unchanged: ok=%v", ok)
	}
	// Pending preserves BOTH frozen keySlot=1 and inputSlot=1 even when BeginSend(2, 2) is attempted.
	r1, ok := clientrequestreceipt.Step(r0, clientrequestreceipt.BeginSend{NewKey: 1, NewInput: 1}, clientReceiptParams)
	if !ok || r1.KeySlot != 1 || r1.InputSlot != 1 {
		t.Fatalf("BeginSend(1, 1) from absent must bind slots 1, 1: ok=%v state=%+v", ok, r1)
	}
	rPend, ok := clientrequestreceipt.Step(r1, clientrequestreceipt.SendTransient{}, clientReceiptParams)
	if !ok || !clientrequestreceipt.CanRecover(rPend, clientReceiptParams) {
		t.Fatalf("SendTransient must keep pending and recoverable: %+v", rPend)
	}
	rInsp, ok := clientrequestreceipt.Step(rPend, clientrequestreceipt.BeginSend{NewKey: 2, NewInput: 2}, clientReceiptParams)
	if !ok || rInsp.KeySlot != 1 || rInsp.InputSlot != 1 || rInsp.Call != clientrequestreceipt.CallStepInspecting {
		t.Fatalf("BeginSend(2, 2) while pending must freeze KeySlot=1 & InputSlot=1 and inspect: %+v", rInsp)
	}
	rResend, ok := clientrequestreceipt.Step(rInsp, clientrequestreceipt.InspectMiss{}, clientReceiptParams)
	if !ok || rResend.KeySlot != 1 || rResend.InputSlot != 1 || rResend.Call != clientrequestreceipt.CallStepSending || rResend.Phase != clientrequestreceipt.ReceiptPhasePending {
		t.Fatalf("InspectMiss must keep pending+KeySlot=1+InputSlot=1 and re-enter sending: %+v", rResend)
	}

	// All 13 requestFailureKnown error codes match kernel; other errors stay transient.
	knownCodes := []string{
		api.CodeInvalidRequest, api.CodeNotFound, api.CodeRevisionConflict, api.CodeHeldByOther,
		api.CodeLeaseInvalid, api.CodeLeaseActive, api.CodeClaimRequired, api.CodeEvidenceIncomplete,
		api.CodeProtocolIncompatible, api.CodeIdempotencyMismatch, api.CodeProjectMismatch,
		api.CodeProjectNotEmpty, api.CodeBoardRejected,
	}
	for _, code := range knownCodes {
		if !requestFailureKnown(&api.Error{Status: 409, Code: code}) {
			t.Fatalf("code %s must classify as known failure", code)
		}
	}
	if requestFailureKnown(&api.Error{Status: 503, Code: api.CodeNotReady}) {
		t.Fatal("not_ready must stay transient")
	}
	if requestFailureKnown(errors.New("eof")) {
		t.Fatal("non-API error must stay transient")
	}

	// End-to-end Session.SendRequest / RecoverRequest against mock server.
	var mu sync.Mutex
	var postKeys []string
	var postInputs []api.NewCollabRequest
	var serverRequests []api.CollabRequest
	mode := "transient503"
	var postCount atomic.Int32

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(serverRequests)
		case http.MethodPost:
			postCount.Add(1)
			key := r.Header.Get(api.HeaderIdempotencyKey)
			postKeys = append(postKeys, key)
			var in api.NewCollabRequest
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			postInputs = append(postInputs, in)
			req := api.CollabRequest{
				ID: api.CollaborationRequestID(key), TaskID: "20261211-rr-task",
				FromClient: in.FromClient, TargetGeneration: in.TargetGeneration,
				CardRevision: in.CardRevision, Kind: in.Kind, Message: in.Message,
				Status: api.RequestOpen, Revision: 1,
			}
			switch mode {
			case "transient503":
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(api.Error{Status: 503, Code: api.CodeNotReady, Message: "retry"})
			case "ok":
				serverRequests = append(serverRequests, req)
				_ = json.NewEncoder(w).Encode(req)
			case "lostAfterCommit":
				serverRequests = append(serverRequests, req)
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(api.Error{Status: 500, Code: api.CodeInternal, Message: "lost"})
			case "knownFail":
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(api.Error{Status: 409, Code: api.CodeRevisionConflict, Message: "conflict"})
			}
		}
	}))
	defer ts.Close()

	cl, err := client.New(ts.URL, "c-sender")
	if err != nil {
		t.Fatal(err)
	}
	cl.Retries = 0
	sess := &Session{Home: t.TempDir(), ServerURL: ts.URL, Client: cl, Project: cl.Project("p-rr"), Info: api.Project{ID: "p-rr", Name: "rr"}}
	input := api.NewCollabRequest{TargetGeneration: 1, CardRevision: 2, Kind: api.RequestNote, Message: "hello"}

	// Case A: transient 503 -> InspectMiss -> resend MUST keep exact frozen key "key-frozen-1"
	// AND exact frozen input even when the caller supplies a different key and mutated input.
	logicalA := map[string]string{"op": "inspect-miss"}
	if _, found, err := sess.RecoverRequest(t.Context(), logicalA); err != nil || found {
		t.Fatalf("RecoverRequest on absent = found=%v err=%v", found, err)
	}
	if _, err := sess.SendRequest(t.Context(), "key-frozen-1", "20261211-rr-task", input, logicalA); err == nil {
		t.Fatal("transient 503 SendRequest must return error")
	}
	mu.Lock()
	mode = "ok"
	mu.Unlock()
	mutatedInput := api.NewCollabRequest{TargetGeneration: 99, CardRevision: 77, Kind: api.RequestNote, Message: "mutated-message"}
	got, err := sess.SendRequest(t.Context(), "key-ignored-2", "20261211-rr-task", mutatedInput, logicalA)
	if err != nil {
		t.Fatalf("SendRequest resend after inspectMiss failed: %v", err)
	}
	mu.Lock()
	keysCopy := slices.Clone(postKeys)
	inputsCopy := slices.Clone(postInputs)
	mu.Unlock()
	if len(keysCopy) != 2 || keysCopy[0] != "key-frozen-1" || keysCopy[1] != "key-frozen-1" {
		t.Fatalf("inspectMiss resend must reuse frozen key-frozen-1, got keys=%v", keysCopy)
	}
	if len(inputsCopy) != 2 || inputsCopy[1].Message != "hello" || inputsCopy[1].TargetGeneration != 1 || inputsCopy[1].CardRevision != 2 {
		t.Fatalf("inspectMiss resend must reuse frozen input, got second POST input=%+v", inputsCopy[1])
	}
	if got.ID != api.CollaborationRequestID("key-frozen-1") || got.Message != "hello" {
		t.Fatalf("returned request ID=%q message=%q want %q / %q", got.ID, got.Message, api.CollaborationRequestID("key-frozen-1"), "hello")
	}

	// Case B: lost response after commit (with inspect suppressed during first call) recovers via RecoverRequest.
	logicalB := map[string]string{"op": "lost-commit"}
	// Persist pending receipt manually as if the client crashed right after server commit.
	mu.Lock()
	serverRequests = append(serverRequests, api.CollabRequest{
		ID: api.CollaborationRequestID("key-lost-1"), TaskID: "20261211-rr-task",
		FromClient: "c-sender", TargetGeneration: 1, CardRevision: 2, Kind: api.RequestNote, Message: "hello",
		Status: api.RequestOpen, Revision: 1,
	})
	mu.Unlock()
	beforePosts := postCount.Load()
	// First write pending receipt via transient failure using a key not yet on server, then commit on server.
	mu.Lock()
	mode = "transient503"
	mu.Unlock()
	if _, err := sess.SendRequest(t.Context(), "key-lost-2", "20261211-rr-task", input, logicalB); err == nil {
		t.Fatal("expected transient error to leave pending receipt")
	}
	mu.Lock()
	serverRequests = append(serverRequests, api.CollabRequest{
		ID: api.CollaborationRequestID("key-lost-2"), TaskID: "20261211-rr-task",
		FromClient: "c-sender", TargetGeneration: 1, CardRevision: 2, Kind: api.RequestNote, Message: "hello",
		Status: api.RequestOpen, Revision: 1,
	})
	mu.Unlock()
	beforeRecoverPosts := postCount.Load()
	rec, found, err := sess.RecoverRequest(t.Context(), logicalB)
	if err != nil || !found || rec.ID != api.CollaborationRequestID("key-lost-2") {
		t.Fatalf("RecoverRequest lost-commit failed: found=%v id=%q err=%v", found, rec.ID, err)
	}
	if postCount.Load() != beforeRecoverPosts {
		t.Fatalf("RecoverRequest hit must not POST again: before=%d after=%d", beforeRecoverPosts, postCount.Load())
	}
	_ = beforePosts

	// Case C: known failure settles failed and permits a fresh SendRequest with a new key.
	logicalC := map[string]string{"op": "known-fail"}
	mu.Lock()
	mode = "knownFail"
	mu.Unlock()
	if _, err := sess.SendRequest(t.Context(), "key-fail-1", "20261211-rr-task", input, logicalC); !api.IsCode(err, api.CodeRevisionConflict) {
		t.Fatalf("knownFail SendRequest = %v, want revision_conflict", err)
	}
	if _, found, err := sess.RecoverRequest(t.Context(), logicalC); err != nil || found {
		t.Fatalf("RecoverRequest after failed receipt must be no-op: found=%v err=%v", found, err)
	}
	mu.Lock()
	mode = "ok"
	mu.Unlock()
	freshGot, err := sess.SendRequest(t.Context(), "key-fresh-2", "20261211-rr-task", input, logicalC)
	if err != nil || freshGot.ID != api.CollaborationRequestID("key-fresh-2") {
		t.Fatalf("fresh SendRequest after failed failed: id=%q err=%v", freshGot.ID, err)
	}
}

func TestClientLocalGuardsRetainedAndCoordinatorRefusals(t *testing.T) {
	var mu sync.Mutex
	var events []any
	restore := setClientKernelObserver(func(tr clientKernelTrace) {
		if tr.Machine == "clientlocalguards" {
			mu.Lock()
			events = append(events, tr.Event)
			mu.Unlock()
		}
	})
	defer restore()

	f := newDismissFixture(t)
	sess := f.session
	task := f.task

	// 1. no_claim
	noClaim := task
	noClaim.Claim = nil
	if _, err := sess.Retained(noClaim); err == nil || !strings.Contains(err.Error(), RefusalText(RefusalNoClaim, task.TaskID)) {
		t.Fatalf("no_claim refusal mismatch: %v", err)
	}
	// 2. invalid_identity (task ID and claim execution ID)
	badTask := task
	badTask.TaskID = "../escape"
	if _, err := sess.Retained(badTask); err == nil || !strings.Contains(err.Error(), RefusalText("label_task_id")) {
		t.Fatalf("invalid task ID refusal mismatch: %v", err)
	}
	badExec := task
	badExec.Claim = &api.ClaimView{ClientID: sess.Client.ClientID(), ExecutionID: "../bad", Generation: 1}
	if _, err := sess.Retained(badExec); err == nil || !strings.Contains(err.Error(), RefusalText("label_claim_execution_id")) {
		t.Fatalf("invalid claim exec ID refusal mismatch: %v", err)
	}
	// 3. foreign_client
	foreign := task
	foreign.Claim = &api.ClaimView{ClientID: "c-foreign", ExecutionID: dismissMemberExec, Generation: 1}
	if _, err := sess.Retained(foreign); err == nil || !strings.Contains(err.Error(), RefusalText(RefusalForeignClient, "c-foreign", sess.Client.ClientID())) {
		t.Fatalf("foreign_client refusal mismatch: %v", err)
	}
	// 4. bound_execution: dismiss conflict (bound != "" && coord != "" && coord != bound) has first priority
	// even when bound == claim.ExecutionID.
	bindProcess(t, dismissMemberExec, "other-coord")
	if _, err := sess.RetainedForDismiss(task); err == nil || !strings.Contains(err.Error(), RefusalText(RefusalBoundExecution, dismissMemberExec, dismissMemberExec, "other-coord")) {
		t.Fatalf("dismiss bound/coord conflict refusal mismatch: %v", err)
	}
	// Non-dismiss bound mismatch refuses immediately.
	bindProcess(t, dismissCoordinator, dismissCoordinator)
	if _, err := sess.Retained(task); err == nil || !strings.Contains(err.Error(), RefusalText(RefusalBoundExecution, dismissCoordinator, dismissMemberExec, dismissCoordinator)) {
		t.Fatalf("non-dismiss bound refusal mismatch: %v", err)
	}

	// 5. All coordinator_standalone verdicts (allow + 6 sub-reasons) via CoordinatorStandaloneCheck kernel + live RetainedForDismiss.
	noGroup := task
	noGroup.Text = "TITLE: standalone\n"
	// (a) invalidExecId
	bindProcess(t, "../escape", "../escape")
	if _, err := sess.RetainedForDismiss(noGroup); err == nil || !strings.Contains(err.Error(), RefusalText(RefusalCoordinatorStandalone, noGroup.TaskID, "../escape", reasonText(reasonSessionInvalidID))) {
		t.Fatalf("coordinator_standalone invalidExecId refusal mismatch: %v", err)
	}
	bindProcess(t, dismissCoordinator, dismissCoordinator)
	// (b) missing
	if _, err := sess.RetainedForDismiss(noGroup); err == nil || !strings.Contains(err.Error(), reasonText(reasonSessionMissing)) {
		t.Fatalf("coordinator_standalone missing refusal mismatch: %v", err)
	}
	sessPath := executionContextPath(sess.Home, sess.ServerURL, sess.Info.ID, dismissCoordinator)
	// (c) unreadable (directory at session path)
	if err := os.MkdirAll(sessPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.RetainedForDismiss(noGroup); err == nil || !strings.Contains(err.Error(), reasonText(reasonSessionUnreadable)) {
		t.Fatalf("coordinator_standalone unreadable refusal mismatch: %v", err)
	}
	if err := os.Remove(sessPath); err != nil {
		t.Fatal(err)
	}
	// (d) damaged (invalid JSON)
	if err := fs.WriteTextAtomic(sess.Home, sessPath, "{not-json", true); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.RetainedForDismiss(noGroup); err == nil || !strings.Contains(err.Error(), reasonText(reasonSessionDamaged)) {
		t.Fatalf("coordinator_standalone damaged refusal mismatch: %v", err)
	}
	// (e) mismatch (wrong ProjectID inside file)
	badSess, _ := json.Marshal(ExecutionContext{
		ServerURL: sess.ServerURL, ClientID: sess.Client.ClientID(), ProjectID: "p-other",
		ExecutionID: dismissCoordinator, Tasks: []string{noGroup.TaskID},
	})
	if err := fs.WriteTextAtomic(sess.Home, sessPath, string(badSess), true); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.RetainedForDismiss(noGroup); err == nil || !strings.Contains(err.Error(), reasonText(reasonSessionMismatch)) {
		t.Fatalf("coordinator_standalone mismatch refusal mismatch: %v", err)
	}
	// (f) notInPlan
	if err := SaveExecutionContext(sess.Home, ExecutionContext{
		ServerURL: sess.ServerURL, ClientID: sess.Client.ClientID(), ProjectID: sess.Info.ID,
		ExecutionID: dismissCoordinator, Tasks: []string{"20261118-other-task"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.RetainedForDismiss(noGroup); err == nil || !strings.Contains(err.Error(), reasonText(reasonNotInPlan)) {
		t.Fatalf("coordinator_standalone notInPlan refusal mismatch: %v", err)
	}
	// (g) allow
	if err := SaveExecutionContext(sess.Home, ExecutionContext{
		ServerURL: sess.ServerURL, ClientID: sess.Client.ClientID(), ProjectID: sess.Info.ID,
		ExecutionID: dismissCoordinator, Tasks: []string{noGroup.TaskID},
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := sess.RetainedForDismiss(noGroup); err != nil || got.ExecutionID != dismissMemberExec {
		t.Fatalf("coordinator_standalone allow failed: %+v %v", got, err)
	}

	// 6. All 6 coordinator_not_holder sub-reasons via CoordinatorGroupCheck kernel + live RetainedForDismiss.
	// (a) missing
	if _, err := sess.RetainedForDismiss(task); err == nil || !strings.Contains(err.Error(), reasonText(reasonMissing)) {
		t.Fatalf("coordinator missing refusal mismatch: %v", err)
	}
	// (b) not_group
	groupDir := credentialDir(sess.Home, sess.ServerURL, sess.Info.ID, dismissGroup)
	groupPath := filepath.Join(groupDir, dismissCoordinator+".json")
	writeGroup := func(c Credential) {
		if err := fs.EnsurePrivateDirectory(sess.Home, groupDir, true); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(c)
		if err := fs.WriteTextAtomic(sess.Home, groupPath, string(b), true); err != nil {
			t.Fatal(err)
		}
	}
	baseGroup := Credential{
		ServerURL: sess.ServerURL, ClientID: sess.Client.ClientID(), ProjectID: sess.Info.ID,
		TaskID: dismissGroup, ExecutionID: dismissCoordinator, Generation: 1, Token: dismissToken,
	}
	writeGroup(baseGroup) // ResourceKind == "" (not "group")
	if _, err := sess.RetainedForDismiss(task); err == nil || !strings.Contains(err.Error(), reasonText(reasonNotGroup)) {
		t.Fatalf("coordinator not_group refusal mismatch: %v", err)
	}
	// (c) lost
	lostGroup := baseGroup
	lostGroup.ResourceKind = "group"
	lostGroup.Lost = true
	lostGroup.LostReason = "taken_over"
	writeGroup(lostGroup)
	if _, err := sess.RetainedForDismiss(task); err == nil || !strings.Contains(err.Error(), reasonText(reasonLost, "taken_over")) {
		t.Fatalf("coordinator lost refusal mismatch: %v", err)
	}
	// (d) mismatch (wrong ProjectID inside file)
	mismatchGroup := baseGroup
	mismatchGroup.ResourceKind = "group"
	mismatchGroup.ProjectID = "p-other"
	writeGroup(mismatchGroup)
	if _, err := sess.RetainedForDismiss(task); err == nil || !strings.Contains(err.Error(), reasonText(reasonMismatch)) {
		t.Fatalf("coordinator mismatch refusal mismatch: %v", err)
	}
	// (e) damaged (invalid JSON)
	if err := fs.WriteTextAtomic(sess.Home, groupPath, "{not-json", true); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.RetainedForDismiss(task); err == nil || !strings.Contains(err.Error(), reasonText(reasonDamaged)) {
		t.Fatalf("coordinator damaged refusal mismatch: %v", err)
	}
	// (f) unreadable (non-fault error via kernel + symlink on disk)
	if got := evalCoordinatorGroupCheck(errors.New("io error"), false, "", false); got != clientlocalguards.CoordGroupVerdictUnreadable {
		t.Fatalf("unreadable coordinator verdict=%v want Unreadable", got)
	}

	// 7. retained_mismatch: valid retained file with wrong generation is refused.
	bindProcess(t, "", "")
	retPath := filepath.Join(sess.Home, "retained-executions", projectNamespace(sess.ServerURL, sess.Info.ID), task.TaskID, dismissMemberExec+".json")
	if err := fs.EnsurePrivateDirectory(sess.Home, filepath.Dir(retPath), true); err != nil {
		t.Fatal(err)
	}
	badRet, _ := json.Marshal(RetainedExecution{
		ServerURL: sess.ServerURL, ClientID: sess.Client.ClientID(), ProjectID: sess.Info.ID,
		TaskID: task.TaskID, ExecutionID: dismissMemberExec, Generation: 99,
	})
	if err := fs.WriteTextAtomic(sess.Home, retPath, string(badRet), true); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.Retained(task); err == nil || !strings.Contains(err.Error(), RefusalText(RefusalRetainedMismatch, retPath, dismissMemberExec, task.Claim.Generation)) {
		t.Fatalf("retained_mismatch refusal mismatch: %v", err)
	}

	mu.Lock()
	sawClaim, sawBinding, sawCoord, sawStandalone, sawSource := false, false, false, false, false
	for _, ev := range events {
		switch ev.(type) {
		case clientlocalguards.RetainedClaimCheck:
			sawClaim = true
		case clientlocalguards.RetainedBindingCheck:
			sawBinding = true
		case clientlocalguards.CoordinatorGroupCheck:
			sawCoord = true
		case clientlocalguards.CoordinatorStandaloneCheck:
			sawStandalone = true
		case clientlocalguards.RetainedSourceCheck:
			sawSource = true
		}
	}
	mu.Unlock()
	if !sawClaim || !sawBinding || !sawCoord || !sawStandalone || !sawSource {
		t.Fatalf("expected all retained/coordinator kernel guards observed: claim=%v binding=%v coord=%v standalone=%v source=%v", sawClaim, sawBinding, sawCoord, sawStandalone, sawSource)
	}
}

func TestClientLocalGuardsHostForgetFailClosedAndTOCTOU(t *testing.T) {
	// 1. ForgetRunGate checks.
	if got := evalForgetRunGate(false, false, false, false, false, false); got != clientlocalguards.ForgetGateVerdictRefuseInteractive {
		t.Fatalf("non-tty without --yes/--dry-run got=%v want RefuseInteractive", got)
	}
	if got := evalForgetRunGate(true, false, false, false, true, false); got != clientlocalguards.ForgetGateVerdictRefuseConfigured {
		t.Fatalf("configured server got=%v want RefuseConfigured", got)
	}
	if got := evalForgetRunGate(true, false, false, false, false, true); got != clientlocalguards.ForgetGateVerdictOutputEmpty {
		t.Fatalf("empty plan got=%v want OutputEmpty", got)
	}
	if got := evalForgetRunGate(false, true, true, false, false, false); got != clientlocalguards.ForgetGateVerdictProbeThenOutput {
		t.Fatalf("dry-run non-empty plan got=%v want ProbeThenOutput", got)
	}
	if got := evalForgetRunGate(true, false, false, false, false, false); got != clientlocalguards.ForgetGateVerdictProbeThenExecute {
		t.Fatalf("--yes non-empty plan got=%v want ProbeThenExecute", got)
	}
	if got := evalForgetRunGate(false, false, false, true, false, false); got != clientlocalguards.ForgetGateVerdictProbeConfirmProbeExecute {
		t.Fatalf("interactive non-empty plan got=%v want ProbeConfirmProbeExecute", got)
	}

	// 2. ForgetProbeClassify & ForgetDialFailureCheck fail-closed matrix.
	if got := evalForgetProbeClassify(true, false, false, false, clientlocalguards.ProbeDnsStateNotFound, true, true); got != clientlocalguards.ForgetProbeVerdictRefused {
		t.Fatalf("proxy configured must always refuse, got=%v", got)
	}
	if got := classifyForgetProbe(forgetTrace{answered: true}, nil); got != "reachable" {
		t.Fatalf("answered probe got=%q want reachable", got)
	}
	if got := classifyForgetProbe(forgetTrace{connected: true}, errors.New("reset")); got != "connected" {
		t.Fatalf("connected probe got=%q want connected", got)
	}
	if got := classifyForgetProbe(forgetTrace{started: false}, syscall.ECONNREFUSED); got != "refused" {
		t.Fatalf("unstarted dial must fail closed (refused), got=%q", got)
	}
	if got := classifyForgetProbe(forgetTrace{dnsError: &net.DNSError{IsNotFound: true}}, errors.New("dns")); got != "not_connected" {
		t.Fatalf("DNS IsNotFound got=%q want not_connected", got)
	}
	if got := classifyForgetProbe(forgetTrace{dnsError: &net.DNSError{IsTemporary: true}}, errors.New("dns")); got != "refused" {
		t.Fatalf("temporary DNS error must fail closed (refused), got=%q", got)
	}
	if got := classifyForgetProbe(forgetTrace{started: true, resolved: false}, context.DeadlineExceeded); got != "refused" {
		t.Fatalf("unresolved timeout must fail closed (refused), got=%q", got)
	}
	if got := classifyForgetProbe(forgetTrace{started: true, resolved: true}, context.DeadlineExceeded); got != "not_connected" {
		t.Fatalf("resolved timeout with started dial got=%q want not_connected", got)
	}

	// 3. PlanServerForget: damaged projects/<ns>/project.json dual-action (Kept + KeptDirectories),
	// retained-executions protection, StopUnfinished protection, and Execute locked TOCTOU preservation.
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	if _, err := config.Save(config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	srvURL := "http://192.0.2.99:7979"
	projID := "p-forget"
	ns := projectNamespace(srvURL, projID)

	// (a) Active credential that will become StopUnfinished AFTER planning and BEFORE Execute (TOCTOU).
	toctouCred := Credential{
		ServerURL: srvURL, ClientID: "c-host", ProjectID: projID,
		TaskID: "20261211-toctou-task", ExecutionID: "x-toctou", Generation: 1, Token: "tok-t",
		Window: "tmux:%9", Session: "codex s9", Lost: false,
	}
	if err := WriteCredential(home, toctouCred); err != nil {
		t.Fatal(err)
	}
	// (b) Already StopUnfinished credential (must stay in Kept during planning).
	unfinishedCred := Credential{
		ServerURL: srvURL, ClientID: "c-host", ProjectID: projID,
		TaskID: "20261211-unfin-task", ExecutionID: "x-unfin", Generation: 1, Token: "tok-u",
		Window: "tmux:%8", Session: "codex s8", Lost: true,
	}
	if err := WriteCredential(home, unfinishedCred); err != nil {
		t.Fatal(err)
	}
	// (c) Retained execution (must be counted and never removed).
	if err := retainExecution(home, toctouCred, true); err != nil {
		t.Fatal(err)
	}
	// (d) projects/<ns>/project.json with wrong schema (Schema: 2) -> dual action Kept + KeptDirectories.
	projDir := filepath.Join(home, "projects", ns)
	if err := fs.EnsurePrivateDirectory(home, projDir, true); err != nil {
		t.Fatal(err)
	}
	badMarker, _ := json.Marshal(map[string]any{"schema": 2, "server_url": srvURL, "project_id": projID})
	if err := fs.WriteTextAtomic(home, filepath.Join(projDir, "project.json"), string(badMarker), true); err != nil {
		t.Fatal(err)
	}

	plan, err := PlanServerForget(home, srvURL)
	if err != nil {
		t.Fatalf("PlanServerForget failed: %v", err)
	}
	if plan.Credentials.Count != 1 || plan.Credentials.Entries[0].ExecutionID != "x-toctou" {
		t.Fatalf("planned credentials = %+v, want only x-toctou", plan.Credentials)
	}
	if plan.RetainedExecutions != 1 {
		t.Fatalf("RetainedExecutions = %d, want 1", plan.RetainedExecutions)
	}
	// Both unfinished credential and damaged project.json must be in Kept, AND projDir must be in KeptDirectories.
	sawProjKept, sawUnfinKept := false, false
	for _, e := range plan.Kept {
		if e.Path == filepath.Join(projDir, "project.json") {
			sawProjKept = true
		}
		if e.ExecutionID == "x-unfin" {
			sawUnfinKept = true
		}
	}
	if !sawProjKept || !sawUnfinKept {
		t.Fatalf("expected both damaged project.json and StopUnfinished credential in Kept: %+v", plan.Kept)
	}
	if !slices.ContainsFunc(plan.KeptDirectories, func(d ForgetDirectory) bool { return d.Path == projDir }) {
		t.Fatalf("damaged project.json must still record project dir in KeptDirectories: %+v", plan.KeptDirectories)
	}

	// Simulate worker marking x-toctou lost between PlanServerForget and Execute.
	toctouCred.Lost = true
	toctouCred.LostReason = "taken_over"
	if err := WriteCredential(home, toctouCred); err != nil {
		t.Fatal(err)
	}
	plan.Execute(t.Context())
	if plan.Credentials.Removed != 0 {
		t.Fatalf("TOCTOU StopUnfinished credential must not be removed: removed=%d", plan.Credentials.Removed)
	}
	toctouDir := credentialDir(home, srvURL, projID, toctouCred.TaskID)
	if _, err := os.Stat(filepath.Join(toctouDir, "x-toctou.json")); err != nil {
		t.Fatalf("TOCTOU credential file must remain on disk: %v", err)
	}
	if _, err := os.Stat(filepath.Join(toctouDir, "x-toctou.released")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("TOCTOU refused credential must not write .released tombstone: %v", err)
	}
	if len(plan.Errors) == 0 || !slices.ContainsFunc(plan.Kept, func(e ForgetEntry) bool { return e.ExecutionID == "x-toctou" }) {
		t.Fatalf("TOCTOU refusal must record error and move x-toctou to Kept: errors=%v kept=%+v", plan.Errors, plan.Kept)
	}
	_ = time.Second
}

func TestRemoteCredentialReadVisibilityRefinesKernel(t *testing.T) {
	home := t.TempDir()
	srvURL := "http://192.0.2.77:7979"
	projID := "p-read"
	clientID := "c-read"
	cl, err := client.New(srvURL, clientID)
	if err != nil {
		t.Fatal(err)
	}
	sess := &Session{
		Home:      home,
		ServerURL: srvURL,
		Client:    cl,
		Info:      api.Project{ID: projID, Name: "read"},
	}
	cred := Credential{
		ServerURL: srvURL, ClientID: clientID, ProjectID: projID,
		TaskID: "20261211-read-task", ExecutionID: "x-read-1", Generation: 1, Token: "tok-r1",
	}
	if err := sess.SaveCredential(cred); err != nil {
		t.Fatal(err)
	}
	got, found, err := sess.credentialFor(cred.TaskID, cred.ExecutionID)
	if err != nil || !found || got.ExecutionID != cred.ExecutionID {
		t.Fatalf("active credential should be readable: got=%+v found=%v err=%v", got, found, err)
	}
	listed, err := Credentials(home)
	if err != nil || len(listed) != 1 || listed[0].ExecutionID != cred.ExecutionID {
		t.Fatalf("Credentials() = %+v, err=%v; want 1 active credential", listed, err)
	}
	// Write a .released tombstone alongside the .json file; both Credentials and credentialFor
	// must classify it as released via clientcredential.IsReleased and hide it.
	dir := credentialDir(home, srvURL, projID, cred.TaskID)
	if err := fs.WriteTextAtomic(home, filepath.Join(dir, cred.ExecutionID+".released"), "released\n", true); err != nil {
		t.Fatal(err)
	}
	if _, found, err := sess.credentialFor(cred.TaskID, cred.ExecutionID); err != nil || found {
		t.Fatalf("tombstoned credential must not be visible: found=%v err=%v", found, err)
	}
	listed, err = Credentials(home)
	if err != nil || len(listed) != 0 {
		t.Fatalf("Credentials() must skip tombstoned credential: got=%+v err=%v", listed, err)
	}
}

func TestRequestReceiptInspectMismatchStepsKernel(t *testing.T) {
	var traces []clientKernelTrace
	defer setClientKernelObserver(func(tr clientKernelTrace) {
		traces = append(traces, tr)
	})()

	const taskID = "20261211-mismatch-task"
	const frozenKey = "k-mismatch-key-1"
	reqID := api.CollaborationRequestID(frozenKey)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/requests") {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]api.CollabRequest{{
				ID:               reqID,
				TaskID:           taskID,
				FromClient:       "c-req",
				TargetGeneration: 1,
				CardRevision:     1,
				Kind:             api.RequestNote,
				Message:          "tampered-message",
				Status:           api.RequestOpen,
			}})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	home := t.TempDir()
	cl, err := client.New(srv.URL, "c-req")
	if err != nil {
		t.Fatal(err)
	}
	cl.Retries = 0
	sess := &Session{
		Home:      home,
		ServerURL: srv.URL,
		Client:    cl,
		Project:   cl.Project("p-req"),
		Info:      api.Project{ID: "p-req", Name: "req"},
	}
	logical := map[string]string{"op": "mismatch"}
	input := api.NewCollabRequest{
		FromClient: "c-req", TargetGeneration: 1, CardRevision: 1,
		Kind: api.RequestNote, Message: "original-message",
	}
	// Seed a pending receipt directly so RecoverRequest hits inspectRequestCall.
	root, err := sess.LocalDataRoot()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "request-calls")
	if err := fs.EnsurePrivateDirectory(home, dir, true); err != nil {
		t.Fatal(err)
	}
	identity, _ := json.Marshal(logical)
	sum := sha256.Sum256(identity)
	pending := requestCall{
		Schema: 1, ServerURL: srv.URL, ProjectID: "p-req", ClientID: "c-req",
		TaskID: taskID, Key: frozenKey, Input: input, Phase: "pending",
	}
	raw, _ := json.Marshal(pending)
	if err := fs.WriteTextAtomic(home, filepath.Join(dir, hex.EncodeToString(sum[:])+".json"), string(raw), true); err != nil {
		t.Fatal(err)
	}
	_, found, err := sess.RecoverRequest(t.Context(), logical)
	if err == nil || !found {
		t.Fatalf("expected mismatch error with found=true, got found=%v err=%v", found, err)
	}
	sawMismatchInspect := false
	for _, tr := range traces {
		if ev, ok := tr.Event.(clientrequestreceipt.InspectHit); ok && !ev.FactsMatch && tr.Accepted {
			sawMismatchInspect = true
		}
	}
	if !sawMismatchInspect {
		t.Fatalf("expected accepted InspectHit{FactsMatch: false} trace, got %+v", traces)
	}
}
