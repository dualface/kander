package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/serverreceipt"
)

func readReceiptSlotProjection(t *testing.T, p *project, at receiptAt, key, operation, digest string) serverreceipt.State {
	t.Helper()
	r, found, err := p.readReceipt(at.key())
	if err != nil {
		t.Fatalf("read receipt %s: %v", at.key(), err)
	}
	return projectReceiptSlot(receiptSlotMode(at), found, r, key, operation, digest)
}

func stepReceiptSeq(t *testing.T, s serverreceipt.State, events ...serverreceipt.Event) serverreceipt.State {
	t.Helper()
	for i, ev := range events {
		next, ok := serverreceipt.Step(s, ev, receiptKernelParams)
		if !ok {
			t.Fatalf("serverreceipt.Step refused event %d (%T) from state %+v", i, ev, s)
		}
		s = next
	}
	return s
}

func assertReceiptSlotMatches(t *testing.T, label string, got, want serverreceipt.State) {
	t.Helper()
	if got.SlotMode != want.SlotMode ||
		got.SlotStatus != want.SlotStatus ||
		got.SlotKeyMatch != want.SlotKeyMatch ||
		got.SlotOpDigestMatch != want.SlotOpDigestMatch ||
		got.SlotSchemaCurrent != want.SlotSchemaCurrent ||
		got.SlotIsNew != want.SlotIsNew {
		t.Fatalf("%s: persisted slot projection = {Mode:%d Status:%d KeyMatch:%v OpDigestMatch:%v Schema:%v IsNew:%v}, want {Mode:%d Status:%d KeyMatch:%v OpDigestMatch:%v Schema:%v IsNew:%v}",
			label,
			got.SlotMode, got.SlotStatus, got.SlotKeyMatch, got.SlotOpDigestMatch, got.SlotSchemaCurrent, got.SlotIsNew,
			want.SlotMode, want.SlotStatus, want.SlotKeyMatch, want.SlotOpDigestMatch, want.SlotSchemaCurrent, want.SlotIsNew)
	}
}

func writePreparedServiceGroupTx(t *testing.T, _ *project, _ string) { t.Helper() }

func removePreparedServiceGroupTx(t *testing.T, _ *project, _ string) { t.Helper() }

func TestServerReceiptScopedLifecycleAndLazyShortCircuitRefinement(t *testing.T) {
	f := newLiveFixture(t)
	p := f.proj
	scope := receiptScope{key: "op-scoped-1", holder: "holder-a", caller: "alice"}
	op := "assign:" + f.task
	req := api.Assign{Assignee: "alice"}
	at := scope.receipt(op)
	dig := requestDigest(op, req)

	before := readReceiptSlotProjection(t, p, at, scope.key, op, dig)
	var checks, runs, appliedCalls int
	out := p.idempotentChecked(scope, op, req,
		func() error { checks++; return nil },
		func() outcome { runs++; return outcome{status: http.StatusOK, body: map[string]string{"ok": "yes"}} },
		func() (outcome, bool) { appliedCalls++; return outcome{}, false },
	)
	if out.err != nil || out.status != http.StatusOK {
		t.Fatalf("first write failed: status=%d err=%v", out.status, out.err)
	}
	if checks != 1 || runs != 1 || appliedCalls != 0 {
		t.Fatalf("fresh write callbacks: checks=%d runs=%d applied=%d, want 1/1/0", checks, runs, appliedCalls)
	}
	want := stepReceiptSeq(t, before,
		serverreceipt.Lookup{
			Mode: serverreceipt.SlotModeScoped, KeyValid: true, OpDigestMatch: true,
			SchemaCurrent: true, ConfirmPublished: true,
		},
		serverreceipt.GateCheckNew{CheckOk: true},
		serverreceipt.Finish{OutKind: serverreceipt.OutKindOk, ConfirmPublished: true},
	)
	after := readReceiptSlotProjection(t, p, at, scope.key, op, dig)
	assertReceiptSlotMatches(t, "fresh scoped write", after, want)

	replayOut := p.idempotentChecked(scope, op, req,
		func() error { checks++; return nil },
		func() outcome { runs++; return outcome{status: http.StatusCreated} },
		func() (outcome, bool) { appliedCalls++; return outcome{}, true },
	)
	if replayOut.err != nil || replayOut.status != http.StatusOK {
		t.Fatalf("replay failed: status=%d err=%v", replayOut.status, replayOut.err)
	}
	if checks != 1 || runs != 1 || appliedCalls != 0 {
		t.Fatalf("replay invoked callbacks: checks=%d runs=%d applied=%d, want 1/1/0", checks, runs, appliedCalls)
	}

	mismatch := p.idempotentChecked(scope, op, api.Assign{Assignee: "bob"},
		func() error { checks++; return nil },
		func() outcome { runs++; return outcome{status: http.StatusOK} },
		func() (outcome, bool) { appliedCalls++; return outcome{}, false },
	)
	if mismatch.err == nil || asAPIError(mismatch.err).Code != api.CodeIdempotencyMismatch {
		t.Fatalf("mismatch err = %v, want %s", mismatch.err, api.CodeIdempotencyMismatch)
	}
	if checks != 1 || runs != 1 || appliedCalls != 0 {
		t.Fatalf("mismatch invoked callbacks: checks=%d runs=%d applied=%d", checks, runs, appliedCalls)
	}

	otherScope := receiptScope{key: scope.key, holder: "holder-b", caller: "bob"}
	otherRuns := 0
	otherOut := p.idempotent(otherScope, op, api.Assign{Assignee: "bob"},
		func() outcome {
			otherRuns++
			return outcome{status: http.StatusOK, body: map[string]string{"scope": "other"}}
		},
		func() (outcome, bool) { return outcome{}, false },
	)
	if otherOut.err != nil || otherRuns != 1 {
		t.Fatalf("other scope write failed: err=%v runs=%d", otherOut.err, otherRuns)
	}
	afterOther := readReceiptSlotProjection(t, p, at, scope.key, op, dig)
	wantOther := stepReceiptSeq(t, after, serverreceipt.OtherScopeWrite{})
	assertReceiptSlotMatches(t, "other scope write isolation", afterOther, wantOther)
}

func TestServerReceiptCheckFailureNonPreemptionAndTransientPending(t *testing.T) {
	f := newLiveFixture(t)
	p := f.proj
	scope := receiptScope{key: "op-check-fail", holder: "holder-a"}
	op := "assign:" + f.task
	req := api.Assign{Assignee: "alice"}
	at := scope.receipt(op)
	dig := requestDigest(op, req)

	before := readReceiptSlotProjection(t, p, at, scope.key, op, dig)
	out := p.idempotentChecked(scope, op, req,
		func() error { return apiError(api.CodeRevisionConflict, "stale") },
		func() outcome { t.Fatal("run should not execute when check fails"); return outcome{} },
		func() (outcome, bool) { t.Fatal("applied should not execute on new write"); return outcome{}, false },
	)
	if out.err == nil || asAPIError(out.err).Code != api.CodeRevisionConflict {
		t.Fatalf("check failure err = %v, want %s", out.err, api.CodeRevisionConflict)
	}
	wantEmpty := stepReceiptSeq(t, before,
		serverreceipt.Lookup{Mode: serverreceipt.SlotModeScoped, KeyValid: true, OpDigestMatch: true, SchemaCurrent: true, ConfirmPublished: true},
		serverreceipt.GateCheckNew{CheckOk: false},
	)
	afterRefusal := readReceiptSlotProjection(t, p, at, scope.key, op, dig)
	assertReceiptSlotMatches(t, "gateCheckNew(false) leaves empty slot", afterRefusal, wantEmpty)
	if afterRefusal.SlotStatus != serverreceipt.SlotStatusNone {
		t.Fatalf("slot status = %d, want none", afterRefusal.SlotStatus)
	}

	for _, code := range []string{api.CodeInternal, api.CodeNotReady} {
		tScope := receiptScope{key: "op-transient-" + code, holder: "holder-a"}
		tAt := tScope.receipt(op)
		tBefore := readReceiptSlotProjection(t, p, tAt, tScope.key, op, dig)
		tOut := p.idempotent(tScope, op, req,
			func() outcome { return outcome{err: apiError(code, "temporary outage")} },
			func() (outcome, bool) { return outcome{}, false },
		)
		if tOut.err == nil || asAPIError(tOut.err).Code != code {
			t.Fatalf("transient %s err = %v", code, tOut.err)
		}
		tWant := stepReceiptSeq(t, tBefore,
			serverreceipt.Lookup{Mode: serverreceipt.SlotModeScoped, KeyValid: true, OpDigestMatch: true, SchemaCurrent: true, ConfirmPublished: true},
			serverreceipt.GateCheckNew{CheckOk: true},
			serverreceipt.Finish{OutKind: serverreceipt.OutKindTransient, ConfirmPublished: true},
		)
		tAfter := readReceiptSlotProjection(t, p, tAt, tScope.key, op, dig)
		assertReceiptSlotMatches(t, "transient "+code+" keeps pending", tAfter, tWant)
		if tAfter.SlotStatus != serverreceipt.SlotStatusPending {
			t.Fatalf("transient %s slot status = %d, want pending", code, tAfter.SlotStatus)
		}
	}
}

func TestServerReceiptPendingInspectionPreparedTxLegacyNewAndAppliedHit(t *testing.T) {
	f := newLiveFixture(t)
	p := f.proj

	scope := receiptScope{key: "op-pending-tx", holder: "holder-a"}
	op := "assign:" + f.task
	req := api.Assign{Assignee: "alice"}
	at := scope.receipt(op)
	dig := requestDigest(op, req)
	pending := receipt{Schema: receiptSchema, Key: scope.key, Operation: op, Digest: dig, Status: receiptPending, CreatedAt: time.Now().UTC()}
	if err := p.writeReceipt(at, pending); err != nil {
		t.Fatal(err)
	}

	before := readReceiptSlotProjection(t, p, at, scope.key, op, dig)
	appliedCalls := 0
	out := p.idempotentChecked(scope, op, req,
		func() error { t.Fatal("check must be skipped when applied() hits"); return nil },
		func() outcome { t.Fatal("run must be skipped when applied() hits"); return outcome{} },
		func() (outcome, bool) {
			appliedCalls++
			return outcome{status: http.StatusOK, body: map[string]string{"applied": "yes"}}, true
		},
	)
	if out.err != nil || out.status != http.StatusOK || appliedCalls != 1 {
		t.Fatalf("applied hit failed: status=%d err=%v appliedCalls=%d", out.status, out.err, appliedCalls)
	}
	wantDone := stepReceiptSeq(t, before,
		serverreceipt.Lookup{Mode: serverreceipt.SlotModeScoped, KeyValid: true, SlotKeyMatch: true, OpDigestMatch: true, SchemaCurrent: true, ConfirmPublished: true},
		serverreceipt.PendingTxCheck{HasPreparedServiceTx: false},
		serverreceipt.InspectApplied{AppliedOk: true},
		serverreceipt.Finish{OutKind: serverreceipt.OutKindOk, ConfirmPublished: true},
	)
	assertReceiptSlotMatches(t, "applied hit finishes done", readReceiptSlotProjection(t, p, at, scope.key, op, dig), wantDone)

	newScope := receiptScope{key: "op-legacy-new-0"}
	newReq := api.NewTask{Type: "chore", Slug: "legacy-new", Title: "Legacy", Language: "en"}
	newAt := newScope.receipt("new")
	newDig := requestDigest("new", newReq)
	legacyPendingNew := receipt{Schema: 0, Key: newScope.key, Operation: "new", Digest: newDig, Status: receiptPending, CreatedAt: time.Now().UTC()}
	if err := p.writeReceipt(newAt, legacyPendingNew); err != nil {
		t.Fatal(err)
	}
	newOut := p.idempotent(newScope, "new", newReq,
		func() outcome { t.Fatal("run must not execute on legacy schema-0 pending new"); return outcome{} },
		func() (outcome, bool) {
			t.Fatal("applied must not execute on legacy schema-0 pending new")
			return outcome{}, false
		},
	)
	if newOut.err == nil || asAPIError(newOut.err).Code != api.CodeEvidenceIncomplete {
		t.Fatalf("legacy schema-0 new err = %v, want %s", newOut.err, api.CodeEvidenceIncomplete)
	}
}

func TestServerReceiptFinishCommittedPrecedenceAndConfirmPublishGate(t *testing.T) {
	f := newLiveFixture(t)
	p := f.proj
	scope := receiptScope{key: "op-finish-prec"}
	op := confirmOperation + f.task
	req := api.Confirm{ExpectedRevision: 1, ConfirmedBy: "alice"}
	at := scope.receipt(op)
	dig := requestDigest(op, req)

	pendingConfirm := receipt{
		Schema: receiptSchema, Key: scope.key, Operation: op, Digest: dig,
		Status: receiptPending, CreatedAt: time.Now().UTC(),
	}
	if err := p.writeReceipt(at, pendingConfirm); err != nil {
		t.Fatal(err)
	}
	const opID = "0123456789abcdef0123456789abcde3"
	body, _ := json.Marshal(api.Task{TaskID: f.task, OperationID: opID})
	out := p.idempotent(scope, op, req,
		func() outcome {
			staged := receipt{
				Schema: receiptSchema, Key: scope.key, Operation: op, Digest: dig,
				Status: receiptDone, HTTP: http.StatusOK, Body: body, CreatedAt: time.Now().UTC(),
			}
			if err := p.writeReceipt(at, staged); err != nil {
				t.Fatal(err)
			}
			return outcome{err: apiError(api.CodeInternal, "post-commit transient")}
		},
		func() (outcome, bool) { return outcome{}, false },
	)
	if out.err != nil || out.status != http.StatusOK {
		t.Fatalf("committed done receipt precedence = (%d, %v), want (200, nil)", out.status, out.err)
	}
	after := readReceiptSlotProjection(t, p, at, scope.key, op, dig)
	if after.SlotStatus != serverreceipt.SlotStatusDone {
		t.Fatalf("slotStatus=%d, want done", after.SlotStatus)
	}

	replayed := p.idempotent(scope, op, req,
		func() outcome { t.Fatal("run must not re-execute on committed done receipt"); return outcome{} },
		func() (outcome, bool) { return outcome{}, false },
	)
	if replayed.err != nil || replayed.status != http.StatusOK {
		t.Fatalf("replay = (%d, %v), want (200, nil)", replayed.status, replayed.err)
	}

	mismatchScope := receiptScope{key: "op-finish-mismatch"}
	mismatchAt := mismatchScope.receipt("assign:" + f.task)
	mismatchOut := p.idempotent(mismatchScope, "assign:"+f.task, api.Assign{Assignee: "alice"},
		func() outcome {
			corrupted := receipt{
				Schema: receiptSchema, Key: mismatchScope.key, Operation: "assign:" + f.task,
				Digest: "different-digest", Status: receiptDone, HTTP: http.StatusOK, Body: []byte(`{}`), CreatedAt: time.Now().UTC(),
			}
			if err := p.writeReceipt(mismatchAt, corrupted); err != nil {
				t.Fatal(err)
			}
			return outcome{status: http.StatusOK, body: map[string]string{"ok": "1"}}
		},
		func() (outcome, bool) { return outcome{}, false },
	)
	if mismatchOut.err == nil || asAPIError(mismatchOut.err).Code != api.CodeIdempotencyMismatch {
		t.Fatalf("committed digest mismatch err = %v, want %s", mismatchOut.err, api.CodeIdempotencyMismatch)
	}
}

func TestServerReceiptLiveSlotSemanticsAndObservationSchema(t *testing.T) {
	f := newLiveFixture(t)
	p := f.proj

	body := `{"status":"alive","reason":"steady","runtime_state":"working"}`
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
		"/api/v1/projects/"+f.p.ID()+"/tasks/"+f.task+"/observation", strings.NewReader(body))
	req.Header.Set(api.HeaderClientID, "gc-host")
	req.Header.Set(api.HeaderProtocol, "8")
	req.Header.Set(api.HeaderIdempotencyKey, "obs-key-1")
	req.Header.Set(api.HeaderClaimToken, f.taskProof.Token)
	req.Header.Set(api.HeaderClaimGen, "1")
	w := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("observation returned %d: %s", w.Code, w.Body.String())
	}
	slot := liveReceipt("observation:"+f.task, f.taskProof.Token)
	persisted, found, err := p.readReceipt(slot.key())
	if err != nil || !found {
		t.Fatalf("read observation receipt: found=%v err=%v", found, err)
	}
	if persisted.Schema != receiptSchema {
		t.Fatalf("observation receipt schema = %d, want %d", persisted.Schema, receiptSchema)
	}

	groupReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
		"/api/v1/projects/"+f.p.ID()+"/groups/"+f.group+"/observation", strings.NewReader(body))
	groupReq.Header.Set(api.HeaderClientID, "gc-host")
	groupReq.Header.Set(api.HeaderProtocol, "8")
	groupReq.Header.Set(api.HeaderIdempotencyKey, "group-obs-key-1")
	groupReq.Header.Set(api.HeaderClaimToken, f.groupProof.Token)
	groupReq.Header.Set(api.HeaderClaimGen, "1")
	gw := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(gw, groupReq)
	if gw.Code != http.StatusOK {
		t.Fatalf("group observation returned %d: %s", gw.Code, gw.Body.String())
	}
	groupSlot := liveReceipt("group-observation:"+f.group, f.groupProof.Token)
	if groupPersisted, ok, err := p.readReceipt(groupSlot.key()); err != nil || !ok || groupPersisted.Schema != receiptSchema {
		t.Fatalf("group observation receipt: ok=%v err=%v schema=%d", ok, err, groupPersisted.Schema)
	}

	legacyKey := "obs-key-2"
	legacyOp := "observation:" + f.task
	legacyReq := alive("second")
	legacyRec := receipt{
		Schema: 0, Key: legacyKey, Operation: legacyOp, Digest: requestDigest(legacyOp, legacyReq),
		Status: receiptPending, CreatedAt: time.Now().UTC(),
	}
	if err := p.writeReceipt(legacyReceipt(legacyKey), legacyRec); err != nil {
		t.Fatal(err)
	}
	checkFail := p.idempotentAt(slot, receiptScope{key: legacyKey}, legacyOp, legacyReq,
		func() error { return apiError(api.CodeRevisionConflict, "precheck refused") },
		func() outcome { t.Fatal("run must not execute after gateCheckNew(false)"); return outcome{} },
		func() (outcome, bool) { t.Fatal("liveSlot must never continue legacyPending"); return outcome{}, true },
	)
	if checkFail.err == nil || asAPIError(checkFail.err).Code != api.CodeRevisionConflict {
		t.Fatalf("liveSlot check refusal err = %v", checkFail.err)
	}
	if stillFirst, ok, err := p.readReceipt(slot.key()); err != nil || !ok || stillFirst.Key != "obs-key-1" {
		t.Fatalf("liveSlot check refusal overwrote earlier key: ok=%v err=%v key=%q", ok, err, stillFirst.Key)
	}

	if checkObservationInput(api.AgentObservation{Status: "bogus"}) {
		t.Fatal("accepted invalid observation status")
	}
	if checkObservationInput(api.AgentObservation{Status: "alive", Reason: strings.Repeat("x", 4097)}) {
		t.Fatal("accepted oversized observation reason")
	}
	if checkObservationInput(api.AgentObservation{Status: "alive", RuntimeState: strings.Repeat("x", 33)}) {
		t.Fatal("accepted oversized observation runtime_state")
	}
	if checkObservationClaimedState(false) {
		t.Fatal("accepted observation on non-claimed state")
	}
}

func TestServerReceiptKernelNegativeControls(t *testing.T) {
	p := receiptKernelParams

	s := stepReceiptSeq(t, serverreceipt.Initial(p),
		serverreceipt.Lookup{Mode: serverreceipt.SlotModeScoped, KeyValid: true, OpDigestMatch: true, SchemaCurrent: true, ConfirmPublished: true},
		serverreceipt.GateCheckNew{CheckOk: true},
		serverreceipt.CrashInRunning{StagedPrepared: true},
		serverreceipt.Lookup{Mode: serverreceipt.SlotModeScoped, KeyValid: true, SlotKeyMatch: true, OpDigestMatch: true, SchemaCurrent: true, ConfirmPublished: true},
	)
	afterPrep := stepReceiptSeq(t, s, serverreceipt.PendingTxCheck{HasPreparedServiceTx: false})
	if afterPrep.LastAction != serverreceipt.ActionRefusePendingTx || afterPrep.Phase != serverreceipt.PhaseIdle {
		t.Fatalf("negative control 1: prepared tx was not blocked: action=%d phase=%d", afterPrep.LastAction, afterPrep.Phase)
	}

	sRun := stepReceiptSeq(t, serverreceipt.Initial(p),
		serverreceipt.Lookup{Mode: serverreceipt.SlotModeScoped, KeyValid: true, OpDigestMatch: true, SchemaCurrent: true, ConfirmPublished: true},
		serverreceipt.GateCheckNew{CheckOk: true},
	)
	afterFin := stepReceiptSeq(t, sRun, serverreceipt.Finish{
		CommittedDone: true, CommittedMatch: true, OutKind: serverreceipt.OutKindTransient, ConfirmPublished: true,
	})
	if afterFin.LastAction != serverreceipt.ActionReplay || afterFin.SlotStatus != serverreceipt.SlotStatusDone {
		t.Fatalf("negative control 2: committed done lost precedence: action=%d status=%d", afterFin.LastAction, afterFin.SlotStatus)
	}

	sUnpub := stepReceiptSeq(t, sRun,
		serverreceipt.StageTxCommit{CommittedMatch: true, IsConfirm200: true, Published: false},
		serverreceipt.Finish{CommittedDone: false, CommittedMatch: true, OutKind: serverreceipt.OutKindOk, IsConfirm200: true, ConfirmPublished: false},
	)
	if sUnpub.LastAction != serverreceipt.ActionRefuseConfirmUnpublished || sUnpub.SlotStatus != serverreceipt.SlotStatusDone {
		t.Fatalf("negative control 3a (finish): action=%d status=%d", sUnpub.LastAction, sUnpub.SlotStatus)
	}
	afterReplay := stepReceiptSeq(t, sUnpub, serverreceipt.Replay{IsConfirm200: true, ConfirmPublished: false})
	if afterReplay.LastAction != serverreceipt.ActionRefuseConfirmUnpublished {
		t.Fatalf("negative control 3b (replay): action=%d, want RefuseConfirmUnpublished", afterReplay.LastAction)
	}
	afterLookup := stepReceiptSeq(t, sUnpub, serverreceipt.Lookup{
		Mode: serverreceipt.SlotModeScoped, KeyValid: true, SlotKeyMatch: true,
		OpDigestMatch: true, SchemaCurrent: true, IsConfirm200: true, ConfirmPublished: false,
	})
	if afterLookup.LastAction != serverreceipt.ActionRefuseConfirmUnpublished {
		t.Fatalf("negative control 3c (lookup): action=%d, want RefuseConfirmUnpublished", afterLookup.LastAction)
	}

	sLive := stepReceiptSeq(t, serverreceipt.Initial(p),
		serverreceipt.Lookup{Mode: serverreceipt.SlotModeLiveSlot, KeyValid: true, OpDigestMatch: true, SchemaCurrent: true, ConfirmPublished: true},
		serverreceipt.GateCheckNew{CheckOk: true},
		serverreceipt.SlotPendingTxCheck{HasPreparedServiceTx: false},
		serverreceipt.Finish{OutKind: serverreceipt.OutKindOk, ConfirmPublished: true},
		serverreceipt.Lookup{Mode: serverreceipt.SlotModeLiveSlot, KeyValid: true, SlotKeyMatch: false, OpDigestMatch: true, SchemaCurrent: true, ConfirmPublished: true},
		serverreceipt.GateCheckNew{CheckOk: false},
	)
	if sLive.SlotStatus != serverreceipt.SlotStatusDone || sLive.SlotOverwritten || sLive.LastAction != serverreceipt.ActionRefuseCheck {
		t.Fatalf("negative control 4: liveSlot corrupted on GateCheckNew(false): %+v", sLive)
	}

	sKeyB := stepReceiptSeq(t, sLive,
		serverreceipt.Lookup{Mode: serverreceipt.SlotModeLiveSlot, KeyValid: true, SlotKeyMatch: false, OpDigestMatch: true, SchemaCurrent: true, ConfirmPublished: true},
		serverreceipt.GateCheckNew{CheckOk: true},
		serverreceipt.SlotPendingTxCheck{HasPreparedServiceTx: false},
	)
	if !sKeyB.SlotOverwritten || sKeyB.CommitCount != 0 || sKeyB.PostCommitRuns != 0 {
		t.Fatalf("negative control 5a: Key B takeover did not reset per-key counters: %+v", sKeyB)
	}
	sKeyBCrash := stepReceiptSeq(t, sKeyB,
		serverreceipt.CrashInRunning{DomainApplied: true},
		serverreceipt.Lookup{Mode: serverreceipt.SlotModeLiveSlot, KeyValid: true, SlotKeyMatch: true, OpDigestMatch: true, SchemaCurrent: true, ConfirmPublished: true},
		serverreceipt.PendingTxCheck{HasPreparedServiceTx: false},
		serverreceipt.InspectApplied{AppliedOk: true},
		serverreceipt.Finish{OutKind: serverreceipt.OutKindOk, ConfirmPublished: true},
		serverreceipt.Lookup{Mode: serverreceipt.SlotModeLiveSlot, KeyValid: true, SlotKeyMatch: true, OpDigestMatch: true, SchemaCurrent: true, ConfirmPublished: true},
	)
	if sKeyBCrash.SlotStatus != serverreceipt.SlotStatusDone || sKeyBCrash.LastAction != serverreceipt.ActionReplay ||
		sKeyBCrash.CommitCount != 1 || sKeyBCrash.PostCommitRuns != 0 {
		t.Fatalf("negative control 5b: Key B crash-retry failed to converge cleanly: %+v", sKeyBCrash)
	}
}

func TestServerReceiptLiveSlotKeyBCrashRetryRefinement(t *testing.T) {
	f := newLiveFixture(t)
	p := f.proj
	op := "observation:" + f.task
	slot := liveReceipt(op, f.taskProof.Token)

	outA := p.idempotentAt(slot, receiptScope{key: "obs-key-a"}, op, alive("a"), nil,
		func() outcome { return outcome{status: http.StatusOK, body: map[string]string{"key": "a"}} },
		nil,
	)
	if outA.err != nil || outA.status != http.StatusOK {
		t.Fatalf("Key A failed: %+v", outA)
	}

	var runsB int
	outB1 := p.idempotentAt(slot, receiptScope{key: "obs-key-b"}, op, alive("b"), nil,
		func() outcome {
			runsB++
			return outcome{err: apiError(api.CodeInternal, "crashed after apply")}
		},
		func() (outcome, bool) { return outcome{}, false },
	)
	if outB1.err == nil || runsB != 1 {
		t.Fatalf("Key B initial attempt = (%v, runs=%d), want transient error and runs=1", outB1.err, runsB)
	}

	var appliedB int
	outB2 := p.idempotentAt(slot, receiptScope{key: "obs-key-b"}, op, alive("b"),
		func() error { t.Fatal("check must be skipped when Key B applied() hits"); return nil },
		func() outcome { t.Fatal("run must not re-execute on Key B retry"); return outcome{} },
		func() (outcome, bool) {
			appliedB++
			return outcome{status: http.StatusOK, body: map[string]string{"key": "b"}}, true
		},
	)
	if outB2.err != nil || outB2.status != http.StatusOK || appliedB != 1 || runsB != 1 {
		t.Fatalf("Key B crash retry = (%+v, applied=%d, runs=%d)", outB2, appliedB, runsB)
	}

	outB3 := p.idempotentAt(slot, receiptScope{key: "obs-key-b"}, op, alive("b"),
		func() error { t.Fatal("check must not run on Key B replay"); return nil },
		func() outcome { t.Fatal("run must not execute on Key B replay"); return outcome{} },
		func() (outcome, bool) { t.Fatal("applied must not run on Key B replay"); return outcome{}, false },
	)
	if outB3.err != nil || outB3.status != http.StatusOK {
		t.Fatalf("Key B lost-response replay = %+v", outB3)
	}
}

func TestServerReceiptConfirmPendingCrashRevisionConflictReplay(t *testing.T) {
	s, h := openTest(t, t.TempDir(), nil)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	p, card := prepareRequestCard(t, h.URL)
	proj, err := s.project(p.ID())
	if err != nil {
		t.Fatal(err)
	}

	const key = "confirm-pending-crash-stale-rev"
	op := confirmOperation + card.TaskID
	req := struct {
		Input api.Confirm
		Actor string
	}{api.Confirm{ExpectedRevision: card.Revision, ConfirmedBy: "Alice"}, "Alice"}
	scope := receiptScope{key: key}
	rel := scopedReceiptPath(op, key, "")
	writeSQLitePendingReceipt(t, proj, scope.receipt(op), receipt{
		Schema:    receiptSchema,
		Key:       key,
		Operation: op,
		Digest:    requestDigest(op, req),
		Status:    receiptPending,
		CreatedAt: time.Now().UTC(),
	})

	bumped, err := p.PutDocument(t.Context(), "concurrent-note-edit", card.TaskID, api.Document{
		Path: "notes.md", Text: "concurrent update\n", ExpectedRevision: card.Revision,
	}, nil)
	if err != nil || bumped.Revision != card.Revision+1 {
		t.Fatalf("concurrent update = (rev=%d, err=%v), want rev=%d", bumped.Revision, err, card.Revision+1)
	}
	cursor := mustHeadCursor(t, s.events)

	first := postRecoveryConfirmation(t, s, p.ID(), key, card)
	var firstErr api.Error
	if first.Code != http.StatusConflict || json.Unmarshal(first.Body.Bytes(), &firstErr) != nil || firstErr.Code != api.CodeRevisionConflict {
		t.Fatalf("first stale retry = HTTP %d (%q), want 409 %s", first.Code, first.Body.String(), api.CodeRevisionConflict)
	}
	saved, found, err := proj.readReceipt(rel)
	if err != nil || !found || saved.Status != receiptDone || saved.HTTP != http.StatusConflict {
		t.Fatalf("persisted receipt = (found=%v, status=%q, http=%d, err=%v), want done/409", found, saved.Status, saved.HTTP, err)
	}
	if isConfirm200Receipt(saved) {
		t.Fatalf("deterministic 409 confirm receipt must not be treated as confirm 200 OK")
	}

	second := postRecoveryConfirmation(t, s, p.ID(), key, card)
	var secondErr api.Error
	if second.Code != http.StatusConflict || second.Body.String() != string(saved.Body)+"\n" ||
		json.Unmarshal(second.Body.Bytes(), &secondErr) != nil || secondErr != firstErr {
		t.Fatalf("replayed stale retry = HTTP %d (%q), want stored receipt %q (%+v)",
			second.Code, second.Body.String(), string(saved.Body)+"\n", firstErr)
	}
	shown, err := p.Show(t.Context(), card.TaskID)
	if err != nil || shown.State != "backlog" || shown.Revision != bumped.Revision {
		t.Fatalf("card after conflict replay = (state=%q, rev=%d, err=%v), want backlog rev=%d", shown.State, shown.Revision, err, bumped.Revision)
	}
	if got := mustReadEvents(t, s.events, proj.info.ID, cursor, 0); got.Reset || len(got.Events) != 0 {
		t.Fatalf("deterministic conflict replay emitted unexpected event: %+v", got)
	}
}
