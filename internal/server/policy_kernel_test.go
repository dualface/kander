package server

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/projectpolicy"
	"github.com/dualface/kander/v2/internal/testassert"
)

type observedPolicyStep struct {
	before projectpolicy.State
	event  projectpolicy.Event
	after  projectpolicy.State
	ok     bool
}

func attachPolicyObserver(srv *Server) (*[]observedPolicyStep, *sync.Mutex) {
	var mu sync.Mutex
	var steps []observedPolicyStep
	srv.policyObserver = func(before projectpolicy.State, ev projectpolicy.Event, after projectpolicy.State, ok bool) {
		mu.Lock()
		defer mu.Unlock()
		steps = append(steps, observedPolicyStep{before: before, event: ev, after: after, ok: ok})
	}
	return &steps, &mu
}

func hasObservedPolicyStep(steps []observedPolicyStep, match func(observedPolicyStep) bool) bool {
	for _, s := range steps {
		if match(s) {
			return true
		}
	}
	return false
}

func TestPolicyKernelRefinement(t *testing.T) {
	t.Parallel()
	t.Run("write CAS broken latch and restart recovery", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		steps, mu := attachPolicyObserver(f.srv)

		first, err := f.put("k-ref-1", 0, policyValues("main-only"))
		testassert.False(t, err != nil || first.Revision != 1 || first.Epoch == "", "first write: %+v %v", first, err)

		mu.Lock()
		testassert.False(t, !hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			_, ok := s.event.(projectpolicy.WriteBegin)
			return ok && s.ok && s.before.Rev == 0 && s.after.WritePhase == projectpolicy.WritePhaseAuditAppended
		}) || !hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			_, ok := s.event.(projectpolicy.WriteCommit)
			return ok && s.ok && s.after.Rev == 1 && s.after.HasEpoch
		}) || !hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			_, ok := s.event.(projectpolicy.WriteFinish)
			return ok && s.ok && s.after.WritePhase == projectpolicy.WritePhaseIdle
		}), "missing expected write lifecycle steps: %+v", *steps)

		*steps = nil
		mu.Unlock()

		policyBefore, auditBefore := f.files()
		_, err = f.put("k-ref-cas", 0, policyValues("main-develop"))
		requireAPICode(t, err, api.CodePolicyRevisionConflict, 409)
		if pAfter, aAfter := f.files(); !bytes.Equal(policyBefore, pAfter) || !bytes.Equal(auditBefore, aAfter) {
			t.Fatal("CAS conflict modified policy files")
		}
		mu.Lock()
		testassert.True(t, hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			ev, ok := s.event.(projectpolicy.WriteBegin)
			return ok && !s.ok && ev.Expected == 0 && s.before.Rev == 1
		}), "expected refused WriteBegin on CAS mismatch: %+v", *steps)

		*steps = nil
		mu.Unlock()

		second, err := f.put("k-ref-2", 1, policyValues("main-develop"))
		testassert.False(t, err != nil || second.Revision != 2 || second.Epoch != first.Epoch, "second write: %+v %v", second, err)
	})

	t.Run("policy-replaced crash replays via CheckApplied without duplicate revision", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		f.policyProject().policyFaultHook = func(stage string) {
			if stage == "policy-replaced" {
				panic("crash after policy.json replacement")
			}
		}
		testassert.Err(t, testassert.ErrOf(f.put("k-rep", 0, policyValues("main-only"))), "expected injected crash")

		f.restart()
		steps, mu := attachPolicyObserver(f.srv)
		testassert.NoErr(t, testassert.ErrOf(f.put("k-next", 1, policyValues("main-develop"))))

		replayed, err := f.put("k-rep", 0, policyValues("main-only"))
		testassert.False(t, err != nil || replayed.Revision != 1, "replay: %+v %v", replayed, err)

		mu.Lock()
		testassert.True(t, hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			ev, ok := s.event.(projectpolicy.CheckApplied)
			return ok && s.ok && ev.KeyMatch && s.before.Attempt == projectpolicy.AttemptStatusApplied
		}), "expected accepted CheckApplied replay step: %+v", *steps)

		mu.Unlock()
	})

	t.Run("damaged policy.json refused by RecoverOpen", func(t *testing.T) {
		cases := map[string]string{"zero_revision": `{"epoch":"e1","revision":0,"values":{"git":{"branch_mode":"main-only"}}}`, "empty_epoch": `{"epoch":"","revision":1,"values":{"git":{"branch_mode":"main-only"}}}`, "empty_values": `{"epoch":"e1","revision":1}`}

		for name, content := range cases {
			t.Run(name, func(t *testing.T) {
				f := newPolicyFixture(t, Hooks{})
				p := f.policyProject()
				var pol api.ProjectPolicy
				_ = json.Unmarshal([]byte(content), &pol)
				testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
					return tx.PutPolicy(board.StoredPolicy{Epoch: pol.Epoch, Revision: pol.Revision, ValuesJSON: string(pol.Values), UpdatedAt: formatOptionalTime(pol.UpdatedAt), UpdatedBy: pol.UpdatedBy})
				}))

				steps, mu := attachPolicyObserver(f.srv)
				err := p.openPolicy()
				testassert.False(t, err == nil || !strings.Contains(err.Error(), "damaged"), "openPolicy(%s) = %v, want damaged error", name, err)

				mu.Lock()
				testassert.True(t, hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
					_, ok := s.event.(projectpolicy.RecoverOpen)
					return ok && !s.ok
				}), "expected refused RecoverOpen for %s: %+v", name, *steps)

				mu.Unlock()
			})
		}
	})

	t.Run("enforcement kernel refinement for snapshots and mixed-size review batches", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		steps, mu := attachPolicyObserver(f.srv)
		p := f.policyProject()

		snap, err := p.newBranchSnapshot("task", "main-develop")
		testassert.False(t, err != nil || snap.BranchMode != "main-develop" || snap.PolicyRevision != 0, "unset snapshot = %+v %v", snap, err)
		testassert.Err(t, testassert.ErrOf(p.newBranchSnapshot("task", "")), "expected error for empty reported branch mode without policy")
		testassert.NoErr(t, testassert.ErrOf(f.put("k-enf", 0, policyValues("main-only"))))
		testassert.Err(t, p.checkSnapshotClaim(true, 0, "main-develop"), "expected stale policy revision refusal")

		requireAPICode(t, p.checkSnapshotClaim(true, 0, "main-develop"), api.CodePolicyRevisionStale, 409)
		testassert.NoErr(t, p.checkSnapshotClaim(true, 1, "main-develop"), "current revision claim check failed")

		snap, err = p.newBranchSnapshot("task", "")
		testassert.False(t, err != nil || snap.BranchMode != "main-only" || snap.PolicyRevision != 1, "policy snapshot = %+v %v", snap, err)

		smallCard, err := f.project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "small-item", Title: "Small task", Language: "en"})
		testassert.NoErr(t, err)

		largeCard, err := f.project.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "large-item", Title: "Large task", Language: "en", Large: true})
		testassert.NoErr(t, err)

		foreignCard, err := f.project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "foreign-item", Title: "Foreign task", Language: "en"})
		testassert.NoErr(t, err)

		decInput := api.DecisionInput{Question: "Waive PMQA?", Options: []api.DecisionOption{{Key: "na", Label: "N/A"}}, Answer: "na", Channel: "cli", RecordedBy: "user"}

		memberDec, err := f.project.RecordDecision(t.Context(), "", smallCard.TaskID, api.DecisionHuman, decInput)
		testassert.NoErr(t, err)

		foreignDec, err := f.project.RecordDecision(t.Context(), "", foreignCard.TaskID, api.DecisionHuman, decInput)
		testassert.NoErr(t, err)

		_, err = p.checkNewReviewBatches(1, []newReviewBatch{{id: "b-missing", taskIDs: []string{smallCard.TaskID, largeCard.TaskID}, requirements: map[string]string{"PMQA": "N/A: reason"}}})

		requireAPICode(t, err, api.CodePolicyRequirementUnmet, 400)

		_, err = p.checkNewReviewBatches(1, []newReviewBatch{{id: "b-foreign", taskIDs: []string{smallCard.TaskID, largeCard.TaskID}, requirements: map[string]string{"PMQA": "N/A: reason"}, decisions: map[string]string{"PMQA": foreignDec.ID}}})

		requireAPICode(t, err, api.CodePolicyRequirementUnmet, 400)

		attest, err := p.checkNewReviewBatches(1, []newReviewBatch{{id: "b-ok", taskIDs: []string{smallCard.TaskID, largeCard.TaskID}, requirements: map[string]string{"PMQA": "N/A: reason", "Security": "N/A: auto"}, decisions: map[string]string{"PMQA": memberDec.ID, "Security": memberDec.ID}}})
		testassert.NoErr(t, err, "valid mixed batch failed")
		testassert.Eq(t, attest["b-ok"].RequirementDecisions["PMQA"], memberDec.ID, "expected PMQA decision recorded, got %+v", attest["b-ok"])

		if _, hasSec := attest["b-ok"].RequirementDecisions["Security"]; hasSec {
			t.Fatalf("non-required Security decision should not be recorded: %+v", attest["b-ok"])
		}

		mu.Lock()
		testassert.False(t, !hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			ev, ok := s.event.(projectpolicy.CheckBatchRole)
			return ok && s.ok && ev.AnyMemberLarge && s.after.LastRecordDecision
		}) || !hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			ev, ok := s.event.(projectpolicy.CheckBatchRole)
			return ok && !s.ok && ev.HasDecision && !ev.DecisionOnMember
		}), "missing expected CheckBatchRole transitions: %+v", *steps)

		mu.Unlock()
	})
}

func TestPolicyRevisionUint64CeilingAndLargeRevision(t *testing.T) {
	t.Parallel()
	seedPolicy := func(t *testing.T, f *policyFixture, rev uint64) api.ProjectPolicy {
		t.Helper()
		first, err := f.put("k-seed", 0, policyValues("main-only"))
		testassert.NoErr(t, err)

		p := f.policyProject()
		testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
			return tx.PutPolicy(board.StoredPolicy{Epoch: first.Epoch, Revision: rev, ValuesJSON: string(first.Values), UpdatedAt: first.UpdatedAt.UTC().Format(time.RFC3339Nano), UpdatedBy: first.UpdatedBy})
		}))

		f.restart()
		got, err := f.project.Policy(t.Context())
		testassert.False(t, err != nil || got.Revision != rev, "seeded policy = %+v %v, want rev %d", got, err, rev)

		return got
	}

	t.Run("revision above uint32 increments normally", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		const highRev uint64 = (uint64(1) << 33) + 7
		seeded := seedPolicy(t, f, highRev)
		next, err := f.put("k-high", highRev, policyValues("main-develop"))
		testassert.NoErr(t, err, "write at high rev failed")
		testassert.False(t, next.Revision != highRev+1 || next.Epoch != seeded.Epoch, "next = %+v, want rev %d epoch %s", next, highRev+1, seeded.Epoch)
	})

	t.Run("math.MaxUint64 ceiling refuses with non-transient 409 without wrap-around", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		seeded := seedPolicy(t, f, math.MaxUint64)
		steps, mu := attachPolicyObserver(f.srv)
		policyBefore, auditBefore := f.files()

		_, err := f.put("k-ceil", math.MaxUint64, policyValues("main-develop"))
		requireAPICode(t, err, api.CodePolicyRevisionConflict, 409)

		if pAfter, aAfter := f.files(); !bytes.Equal(policyBefore, pAfter) || !bytes.Equal(auditBefore, aAfter) {
			t.Fatal("ceiling refusal modified policy.json or policy-audit.jsonl")
		}
		got, err := f.project.Policy(t.Context())
		testassert.False(t, err != nil || got.Revision != math.MaxUint64 || got.Epoch != seeded.Epoch, "policy after ceiling refusal = %+v %v", got, err)

		mu.Lock()
		if !hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			ev, ok := s.event.(projectpolicy.WriteBegin)
			return ok && !s.ok && !ev.Room
		}) {
			mu.Unlock()
			t.Fatalf("expected refused WriteBegin with Room=false: %+v", *steps)
		}
		*steps = nil
		mu.Unlock()

		rec, found, recErr := f.policyProject().readReceipt((receiptScope{key: "k-ceil"}).receipt(policyOperation).key())
		testassert.False(t, recErr != nil || !found, "expected settled receipt for k-ceil, found=%v err=%v", found, recErr)
		testassert.False(t, rec.Status != receiptDone || rec.HTTP != http.StatusConflict, "receipt for k-ceil = %+v, want status=%q http=%d", rec, receiptDone, http.StatusConflict)

		_, err = f.put("k-ceil", math.MaxUint64, policyValues("main-develop"))
		requireAPICode(t, err, api.CodePolicyRevisionConflict, 409)

		mu.Lock()
		if hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			_, ok := s.event.(projectpolicy.WriteBegin)
			return ok
		}) {
			mu.Unlock()
			t.Fatalf("replay of settled 409 receipt unexpectedly re-entered WriteBegin: %+v", *steps)
		}
		mu.Unlock()
	})
}

func TestPolicyKernelNegativeControls(t *testing.T) {
	t.Parallel()
	params := projectpolicy.Params{MaxRev: 3}
	base := projectpolicy.State{Rev: 2, HasEpoch: true, WritePhase: projectpolicy.WritePhaseIdle}

	if _, ok := projectpolicy.Step(base, projectpolicy.WriteBegin{Expected: 2, Room: false, ClientValid: true, ValuesValid: true, SubmitterValid: true}, params); ok {
		t.Fatal("WriteBegin with Room=false must be refused")
	}

	broken := base
	broken.Broken = true
	if _, ok := projectpolicy.Step(broken, projectpolicy.WriteBegin{Expected: 2, Room: true, ClientValid: true, ValuesValid: true, SubmitterValid: true}, params); ok {
		t.Fatal("WriteBegin while Broken=true must be refused")
	}

	if _, ok := projectpolicy.Step(base, projectpolicy.CheckBatchRole{AnyMemberLarge: true, LargeRequired: true, RoleListed: true, MarkedNA: true, HasDecision: true, DecisionOnMember: false}, params); ok {
		t.Fatal("CheckBatchRole with foreign decision must be refused")
	}

	if _, ok := projectpolicy.Step(base, projectpolicy.RecoverOpen{DiskFound: true, DiskRevPositive: true, DiskHasEpoch: false, DiskHasValues: true}, params); ok {
		t.Fatal("RecoverOpen with missing disk epoch must be refused")
	}
}

func TestPolicyScopedAuditRecoveryAndLegacyCompatibility(t *testing.T) {
	t.Parallel()
	stripAuditReceipts := func(t *testing.T, f *policyFixture) {
		t.Helper()
		p := f.policyProject()
		testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
			rows, err := tx.ListPolicyAudit()
			if err != nil {
				return err
			}
			for _, row := range rows {
				var doc map[string]any
				if err := json.Unmarshal(row.Payload, &doc); err != nil {
					return err
				}
				delete(doc, "receipt")
				b, err := json.Marshal(doc)
				if err != nil {
					return err
				}
				if _, err := tx.AppendPolicyAudit(board.StoredPolicyAudit{Attempt: row.Attempt, Epoch: row.Epoch, Revision: row.Revision, VoidAttempt: row.VoidAttempt, Payload: b, CreatedAt: row.CreatedAt}); err != nil {
					return err
				}
			}
			return nil
		}))
	}

	putPolicyHTTP := func(t *testing.T, f *policyFixture, key, claimToken string, expected uint64, values json.RawMessage) (int, []byte) {
		t.Helper()
		body, err := json.Marshal(api.PolicyWrite{ExpectedRevision: expected, Values: values, Submitter: "Dev One"})
		testassert.NoErr(t, err)

		req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, f.http.URL+"/api/v1/projects/"+f.info.ID+"/policy", bytes.NewReader(body))
		testassert.NoErr(t, err)

		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		req.Header.Set(api.HeaderClientID, "policy-client")
		req.Header.Set(api.HeaderIdempotencyKey, key)
		if claimToken != "" {
			req.Header.Set(api.HeaderClaimToken, claimToken)
		}
		resp, err := http.DefaultClient.Do(req)
		testassert.NoErr(t, err)

		defer resp.Body.Close()
		var buf bytes.Buffer
		testassert.NoErr(t, testassert.ErrOf(buf.ReadFrom(resp.Body)))

		return resp.StatusCode, buf.Bytes()
	}

	t.Run("dual-scope same-key crash after policy-replaced replays B rev 2 not A rev 1", func(t *testing.T) {
		var caller atomic.Value
		caller.Store("Dev One")
		f := newPolicyFixture(t, Hooks{Attribution: func(context.Context) (string, bool) {
			return caller.Load().(string), true
		}})

		first, err := f.put("k-shared", 0, policyValues("main-only"))
		testassert.False(t, err != nil || first.Revision != 1 || first.UpdatedBy != "Dev One", "caller A write = %+v %v", first, err)

		caller.Store("Dev Two")
		f.policyProject().policyFaultHook = func(stage string) {
			if stage == "policy-replaced" {
				panic("injected crash after policy-replaced for caller B")
			}
		}
		testassert.Err(t, testassert.ErrOf(f.put("k-shared", 1, policyValues("main-develop"))), "expected injected crash for caller B")

		f.restart()
		if got, err := f.project.Policy(t.Context()); err != nil || got.Revision != 2 || got.UpdatedBy != "Dev Two" {
			t.Fatalf("after restart policy = %+v %v, want rev 2 by Dev Two", got, err)
		}
		records := f.auditRecords()
		testassert.False(t, len(records) != 2 || records[0].Receipt == "" || records[1].Receipt == "" || records[0].Receipt == records[1].Receipt, "expected two distinct scoped audit rows, got %+v", records)

		caller.Store("Dev Three")
		third, err := f.put("k-third", 2, policyValues("main-only"))
		testassert.False(t, err != nil || third.Revision != 3, "caller C rev 3 = %+v %v", third, err)

		caller.Store("Dev Two")
		retryB, err := f.put("k-shared", 1, policyValues("main-develop"))
		testassert.NoErr(t, err, "caller B retry failed")
		testassert.False(t, retryB.Revision != 2 || retryB.UpdatedBy != "Dev Two" || !strings.Contains(string(retryB.Values), "main-develop"), "caller B retry = %+v, want rev 2 main-develop by Dev Two", retryB)

		retryB2, err := f.put("k-shared", 1, policyValues("main-develop"))
		testassert.False(t, err != nil || retryB2.Revision != 2 || retryB2.UpdatedBy != "Dev Two", "caller B second retry = %+v %v", retryB2, err)

		caller.Store("Dev One")
		retryA, err := f.put("k-shared", 0, policyValues("main-only"))
		testassert.False(t, err != nil || retryA.Revision != 1 || retryA.UpdatedBy != "Dev One" || !strings.Contains(string(retryA.Values), "main-only"), "caller A retry = %+v %v", retryA, err)

		if got, err := f.project.Policy(t.Context()); err != nil || got.Revision != 3 {
			t.Fatalf("final policy = %+v %v, want rev 3", got, err)
		}
		testassert.Eq(t, len(f.auditRecords()), 3, "unexpected duplicate audit lines: %+v", f.auditRecords())
	})

	t.Run("dual-scope same-key crash before replace does not replay caller A", func(t *testing.T) {
		var caller atomic.Value
		caller.Store("Dev One")
		f := newPolicyFixture(t, Hooks{Attribution: func(context.Context) (string, bool) {
			return caller.Load().(string), true
		}})
		testassert.NoErr(t, testassert.ErrOf(f.put("k-void", 0, policyValues("main-only"))))

		caller.Store("Dev Two")
		f.policyProject().policyFaultHook = func(stage string) {
			if stage == "audit-appended" {
				panic("injected crash before policy replace")
			}
		}
		testassert.Err(t, testassert.ErrOf(f.put("k-void", 1, policyValues("main-develop"))), "expected injected crash")

		f.restart()

		retryB, err := f.put("k-void", 1, policyValues("main-develop"))
		testassert.False(t, err != nil || retryB.Revision != 2 || retryB.UpdatedBy != "Dev Two" || !strings.Contains(string(retryB.Values), "main-develop"), "caller B retry after voided attempt = %+v %v, want rev 2 by Dev Two", retryB, err)
	})

	t.Run("legacy unscoped audit row refuses fail-closed across holder and whitespace-caller scopes", func(t *testing.T) {
		var caller atomic.Value
		caller.Store("Dev One")
		f := newPolicyFixture(t, Hooks{Attribution: func(context.Context) (string, bool) {
			return caller.Load().(string), true
		}})

		f.policyProject().policyFaultHook = func(stage string) {
			if stage == "audit-appended" {
				panic("injected crash before policy replace for A")
			}
		}
		testassert.Err(t, testassert.ErrOf(f.put("k-leg-holder", 0, policyValues("main-only"))), "expected injected crash for A")

		f.restart()

		status, respBody := putPolicyHTTP(t, f, "k-leg-holder", strings.Repeat("b", 64), 0, policyValues("main-only"))
		testassert.False(t, status != http.StatusOK || !strings.Contains(string(respBody), `"revision":1`), "holder-scoped B write = %d %s", status, respBody)

		stripAuditReceipts(t, f)
		f.restart()

		_, err := f.put("k-leg-holder", 0, policyValues("main-only"))
		requireAPICode(t, err, api.CodeEvidenceIncomplete, http.StatusUnprocessableEntity)

		_, err = f.put("k-leg-holder", 0, policyValues("main-only"))
		requireAPICode(t, err, api.CodeEvidenceIncomplete, http.StatusUnprocessableEntity)

		caller.Store("Dev Two")
		f.policyProject().policyFaultHook = func(stage string) {
			if stage == "audit-appended" {
				panic("injected crash before policy replace for C")
			}
		}
		testassert.Err(t, testassert.ErrOf(f.put("k-leg-holder", 1, policyValues("main-develop"))), "expected injected crash for C")

		f.restart()
		retryC, err := f.put("k-leg-holder", 1, policyValues("main-develop"))
		testassert.False(t, err != nil || retryC.Revision != 2 || retryC.UpdatedBy != "Dev Two", "caller C retry at rev 2 = %+v %v, want rev 2 by Dev Two", retryC, err)
	})

	t.Run("legacy unscoped audit row refuses fail-closed across whitespace-distinct raw callers and duplicate scoped rows", func(t *testing.T) {
		var caller atomic.Value
		caller.Store("Dev One")
		f := newPolicyFixture(t, Hooks{Attribution: func(context.Context) (string, bool) {
			return caller.Load().(string), true
		}})

		f.policyProject().policyFaultHook = func(stage string) {
			if stage == "audit-appended" {
				panic("injected crash for raw caller A")
			}
		}
		testassert.Err(t, testassert.ErrOf(f.put("k-leg-ws", 0, policyValues("main-only"))), "expected injected crash")

		f.restart()

		caller.Store(" Dev One ")
		writtenB, err := f.put("k-leg-ws", 0, policyValues("main-only"))
		testassert.False(t, err != nil || writtenB.Revision != 1 || writtenB.UpdatedBy != "Dev One", "caller B write = %+v %v", writtenB, err)

		stripAuditReceipts(t, f)
		f.restart()

		caller.Store("Dev One")
		_, err = f.put("k-leg-ws", 0, policyValues("main-only"))
		requireAPICode(t, err, api.CodeEvidenceIncomplete, http.StatusUnprocessableEntity)

		scopedScope := receiptScope{key: "k-dup-scoped", caller: "Dev One"}
		recs := f.auditRecords()
		scopedDup := recs[len(recs)-1].policyAuditWrite
		scopedDup.IdempotencyKey = "k-dup-scoped"
		scopedDup.Receipt = scopedScope.receipt(policyOperation).name
		scopedDup.Attempt = "scoped-dup-1"
		line1, err := json.Marshal(scopedDup)
		testassert.NoErr(t, err)

		scopedDup.Attempt = "scoped-dup-2"
		line2, err := json.Marshal(scopedDup)
		testassert.NoErr(t, err)
		testassert.NoErr(t, f.policyProject().writeTx(t.Context(), func(tx *board.Tx) error {
			for i, line := range [][]byte{line1, line2} {
				if _, err := tx.AppendPolicyAudit(board.StoredPolicyAudit{Attempt: "scoped-dup-" + strconv.Itoa(i+1), Epoch: scopedDup.Epoch, Revision: scopedDup.Revision, Payload: line, CreatedAt: formatOptionalTime(scopedDup.At)}); err != nil {
					return err
				}
			}
			return nil
		}))

		out, applied := f.policyProject().policyApplied(scopedScope, 0)
		testassert.False(t, !applied || out.err == nil, "duplicate scoped check = (%+v, %v), want ambiguity refusal", out, applied)

		requireAPICode(t, out.err, api.CodeEvidenceIncomplete, http.StatusUnprocessableEntity)
	})
}
