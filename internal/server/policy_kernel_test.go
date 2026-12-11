package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/projectpolicy"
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

// TestPolicyKernelRefinement verifies that real server policy writes, crash
// recovery, void failure broken-latch gating, pending-receipt applied checks,
// and claim/review enforcement drive projectpolicy.Step transitions matching
// the proved Lean kernel.
func TestPolicyKernelRefinement(t *testing.T) {
	t.Run("write CAS broken latch and restart recovery", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		steps, mu := attachPolicyObserver(f.srv)

		// First write: rev 0 -> 1, epoch created.
		first, err := f.put("k-ref-1", 0, policyValues("main-only"))
		if err != nil || first.Revision != 1 || first.Epoch == "" {
			t.Fatalf("first write: %+v %v", first, err)
		}
		mu.Lock()
		if !hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			_, ok := s.event.(projectpolicy.WriteBegin)
			return ok && s.ok && s.before.Rev == 0 && s.after.WritePhase == projectpolicy.WritePhaseAuditAppended
		}) || !hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			_, ok := s.event.(projectpolicy.WriteCommit)
			return ok && s.ok && s.after.Rev == 1 && s.after.HasEpoch
		}) || !hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			_, ok := s.event.(projectpolicy.WriteFinish)
			return ok && s.ok && s.after.WritePhase == projectpolicy.WritePhaseIdle
		}) {
			t.Fatalf("missing expected write lifecycle steps: %+v", *steps)
		}
		*steps = nil
		mu.Unlock()

		// CAS conflict: WriteBegin refused, disk untouched.
		policyBefore, auditBefore := f.files()
		_, err = f.put("k-ref-cas", 0, policyValues("main-develop"))
		requireAPICode(t, err, api.CodePolicyRevisionConflict, 409)
		if pAfter, aAfter := f.files(); !bytes.Equal(policyBefore, pAfter) || !bytes.Equal(auditBefore, aAfter) {
			t.Fatal("CAS conflict modified policy files")
		}
		mu.Lock()
		if !hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			ev, ok := s.event.(projectpolicy.WriteBegin)
			return ok && !s.ok && ev.Expected == 0 && s.before.Rev == 1
		}) {
			t.Fatalf("expected refused WriteBegin on CAS mismatch: %+v", *steps)
		}
		*steps = nil
		mu.Unlock()

		// Fail both audit append and void append so WriteVoidFailed latches policyBroken.
		f.policyProject().policyAppendFault = func() error {
			return errors.New("injected persistent audit failure")
		}
		if _, err := f.put("k-ref-broken", 1, policyValues("main-develop")); err == nil {
			t.Fatal("expected write error when audit and void both fail")
		}
		if !f.policyProject().policyBroken {
			t.Fatal("expected policyBroken latch after WriteVoidFailed")
		}
		mu.Lock()
		if !hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			_, ok := s.event.(projectpolicy.WriteVoidFailed)
			return ok && s.ok && s.after.Broken
		}) {
			t.Fatalf("expected WriteVoidFailed transition: %+v", *steps)
		}
		*steps = nil
		mu.Unlock()

		// While broken, even a fresh key or retry is refused with CodeNotReady before idempotency.
		f.policyProject().policyAppendFault = nil
		_, err = f.put("k-ref-while-broken", 1, policyValues("main-develop"))
		requireAPICode(t, err, api.CodeNotReady, 503)
		mu.Lock()
		if !hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			_, ok := s.event.(projectpolicy.AdmitPut)
			return ok && !s.ok && s.before.Broken
		}) {
			t.Fatalf("expected refused AdmitPut while policyBroken: %+v", *steps)
		}
		mu.Unlock()

		// Restart runs openPolicy (RecoverOpen), clears broken latch, voids unapplied attempt, and allows retry.
		f.restart()
		steps, mu = attachPolicyObserver(f.srv)
		records := f.auditRecords()
		if len(records) != 3 || records[2].Void == nil || records[2].Void.Attempt != records[1].Attempt {
			t.Fatalf("expected startup recovery void for failed attempt, got %+v", records)
		}
		second, err := f.put("k-ref-broken", 1, policyValues("main-develop"))
		if err != nil || second.Revision != 2 || second.Epoch != first.Epoch {
			t.Fatalf("retry after restart: %+v %v", second, err)
		}
		mu.Lock()
		if !hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			_, ok := s.event.(projectpolicy.CheckApplied)
			return ok && !s.ok
		}) {
			t.Fatalf("expected CheckApplied to refuse voided attempt before retry write: %+v", *steps)
		}
		mu.Unlock()
	})

	t.Run("policy-replaced crash replays via CheckApplied without duplicate revision", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		f.policyProject().policyFaultHook = func(stage string) {
			if stage == "policy-replaced" {
				panic("crash after policy.json replacement")
			}
		}
		if _, err := f.put("k-rep", 0, policyValues("main-only")); err == nil {
			t.Fatal("expected injected crash")
		}
		f.restart()
		steps, mu := attachPolicyObserver(f.srv)
		if _, err := f.put("k-next", 1, policyValues("main-develop")); err != nil {
			t.Fatal(err)
		}
		replayed, err := f.put("k-rep", 0, policyValues("main-only"))
		if err != nil || replayed.Revision != 1 {
			t.Fatalf("replay: %+v %v", replayed, err)
		}
		mu.Lock()
		if !hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			ev, ok := s.event.(projectpolicy.CheckApplied)
			return ok && s.ok && ev.KeyMatch && s.before.Attempt == projectpolicy.AttemptStatusApplied
		}) {
			t.Fatalf("expected accepted CheckApplied replay step: %+v", *steps)
		}
		mu.Unlock()
	})

	t.Run("damaged policy.json refused by RecoverOpen", func(t *testing.T) {
		cases := map[string]string{
			"zero_revision": `{"epoch":"e1","revision":0,"values":{"git":{"branch_mode":"main-only"}}}`,
			"empty_epoch":   `{"epoch":"","revision":1,"values":{"git":{"branch_mode":"main-only"}}}`,
			"empty_values":  `{"epoch":"e1","revision":1}`,
		}
		for name, content := range cases {
			t.Run(name, func(t *testing.T) {
				f := newPolicyFixture(t, Hooks{})
				p := f.policyProject()
				if err := os.WriteFile(filepath.Join(f.root(), policyFile), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
				steps, mu := attachPolicyObserver(f.srv)
				err := p.openPolicy()
				if err == nil || !strings.Contains(err.Error(), "damaged") {
					t.Fatalf("openPolicy(%s) = %v, want damaged error", name, err)
				}
				mu.Lock()
				if !hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
					_, ok := s.event.(projectpolicy.RecoverOpen)
					return ok && !s.ok
				}) {
					t.Fatalf("expected refused RecoverOpen for %s: %+v", name, *steps)
				}
				mu.Unlock()
			})
		}
	})

	t.Run("enforcement kernel refinement for snapshots and mixed-size review batches", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		steps, mu := attachPolicyObserver(f.srv)
		p := f.policyProject()

		// Unset policy selects client-reported branch mode.
		snap, err := p.newBranchSnapshot("task", "main-develop")
		if err != nil || snap.BranchMode != "main-develop" || snap.PolicyRevision != 0 {
			t.Fatalf("unset snapshot = %+v %v", snap, err)
		}
		if _, err := p.newBranchSnapshot("task", ""); err == nil {
			t.Fatal("expected error for empty reported branch mode without policy")
		}

		// Set policy: PMQA required on large, auto on small; branch_mode main-only.
		if _, err := f.put("k-enf", 0, policyValues("main-only")); err != nil {
			t.Fatal(err)
		}
		if err := p.checkSnapshotClaim(true, 0, "main-develop"); err == nil {
			t.Fatal("expected stale policy revision refusal")
		}
		requireAPICode(t, p.checkSnapshotClaim(true, 0, "main-develop"), api.CodePolicyRevisionStale, 409)
		if err := p.checkSnapshotClaim(true, 1, "main-develop"); err != nil {
			t.Fatalf("current revision claim check failed: %v", err)
		}
		snap, err = p.newBranchSnapshot("task", "")
		if err != nil || snap.BranchMode != "main-only" || snap.PolicyRevision != 1 {
			t.Fatalf("policy snapshot = %+v %v", snap, err)
		}

		// Create one small card and one large card, plus a foreign card with its own decision.
		smallCard, err := f.project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "small-item", Title: "Small task", Language: "en"})
		if err != nil {
			t.Fatal(err)
		}
		largeCard, err := f.project.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "large-item", Title: "Large task", Language: "en", Large: true})
		if err != nil {
			t.Fatal(err)
		}
		foreignCard, err := f.project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "foreign-item", Title: "Foreign task", Language: "en"})
		if err != nil {
			t.Fatal(err)
		}
		decInput := api.DecisionInput{
			Question: "Waive PMQA?", Options: []api.DecisionOption{{Key: "na", Label: "N/A"}},
			Answer: "na", Channel: "cli", RecordedBy: "user",
		}
		memberDec, err := f.project.RecordDecision(t.Context(), "", smallCard.TaskID, api.DecisionHuman, decInput)
		if err != nil {
			t.Fatal(err)
		}
		foreignDec, err := f.project.RecordDecision(t.Context(), "", foreignCard.TaskID, api.DecisionHuman, decInput)
		if err != nil {
			t.Fatal(err)
		}

		// Mixed batch (small + large) promotes scale to large, so PMQA N/A requires a member decision.
		_, err = p.checkNewReviewBatches(1, []newReviewBatch{{
			id:           "b-missing",
			taskIDs:      []string{smallCard.TaskID, largeCard.TaskID},
			requirements: map[string]string{"PMQA": "N/A: reason"},
		}})
		requireAPICode(t, err, api.CodePolicyRequirementUnmet, 400)

		// Decision belonging to a non-member card is refused.
		_, err = p.checkNewReviewBatches(1, []newReviewBatch{{
			id:           "b-foreign",
			taskIDs:      []string{smallCard.TaskID, largeCard.TaskID},
			requirements: map[string]string{"PMQA": "N/A: reason"},
			decisions:    map[string]string{"PMQA": foreignDec.ID},
		}})
		requireAPICode(t, err, api.CodePolicyRequirementUnmet, 400)

		// Valid member decision is accepted and recorded; unused Security decision is ignored.
		attest, err := p.checkNewReviewBatches(1, []newReviewBatch{{
			id:           "b-ok",
			taskIDs:      []string{smallCard.TaskID, largeCard.TaskID},
			requirements: map[string]string{"PMQA": "N/A: reason", "Security": "N/A: auto"},
			decisions:    map[string]string{"PMQA": memberDec.ID, "Security": memberDec.ID},
		}})
		if err != nil {
			t.Fatalf("valid mixed batch failed: %v", err)
		}
		if attest["b-ok"].RequirementDecisions["PMQA"] != memberDec.ID {
			t.Fatalf("expected PMQA decision recorded, got %+v", attest["b-ok"])
		}
		if _, hasSec := attest["b-ok"].RequirementDecisions["Security"]; hasSec {
			t.Fatalf("non-required Security decision should not be recorded: %+v", attest["b-ok"])
		}

		mu.Lock()
		if !hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			ev, ok := s.event.(projectpolicy.CheckBatchRole)
			return ok && s.ok && ev.AnyMemberLarge && s.after.LastRecordDecision
		}) || !hasObservedPolicyStep(*steps, func(s observedPolicyStep) bool {
			ev, ok := s.event.(projectpolicy.CheckBatchRole)
			return ok && !s.ok && ev.HasDecision && !ev.DecisionOnMember
		}) {
			t.Fatalf("missing expected CheckBatchRole transitions: %+v", *steps)
		}
		mu.Unlock()
	})
}

// TestPolicyRevisionUint64CeilingAndLargeRevision verifies order-preserving
// revision projection above uint32 and fail-closed uint64 ceiling protection
// without wrap-around or transient pending receipts.
func TestPolicyRevisionUint64CeilingAndLargeRevision(t *testing.T) {
	seedPolicy := func(t *testing.T, f *policyFixture, rev uint64) api.ProjectPolicy {
		t.Helper()
		first, err := f.put("k-seed", 0, policyValues("main-only"))
		if err != nil {
			t.Fatal(err)
		}
		f.close()
		seeded := first
		seeded.Revision = rev
		data, err := json.MarshalIndent(seeded, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.root(), policyFile), append(data, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		f.open()
		got, err := f.project.Policy(t.Context())
		if err != nil || got.Revision != rev {
			t.Fatalf("seeded policy = %+v %v, want rev %d", got, err, rev)
		}
		return got
	}

	t.Run("revision above uint32 increments normally", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		const highRev uint64 = (uint64(1) << 33) + 7
		seeded := seedPolicy(t, f, highRev)
		next, err := f.put("k-high", highRev, policyValues("main-develop"))
		if err != nil {
			t.Fatalf("write at high rev failed: %v", err)
		}
		if next.Revision != highRev+1 || next.Epoch != seeded.Epoch {
			t.Fatalf("next = %+v, want rev %d epoch %s", next, highRev+1, seeded.Epoch)
		}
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
		if err != nil || got.Revision != math.MaxUint64 || got.Epoch != seeded.Epoch {
			t.Fatalf("policy after ceiling refusal = %+v %v", got, err)
		}

		// Verify the first ceiling refusal invoked WriteBegin(Room=false) and
		// settled the persisted receipt to done (HTTP 409), not stuck pending.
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

		var rec receipt
		found, recErr := readJSON(f.root(), (receiptScope{key: "k-ceil"}).receipt(policyOperation).rel(), &rec)
		if recErr != nil || !found {
			t.Fatalf("expected settled receipt for k-ceil, found=%v err=%v", found, recErr)
		}
		if rec.Status != receiptDone || rec.HTTP != http.StatusConflict {
			t.Fatalf("receipt for k-ceil = %+v, want status=%q http=%d", rec, receiptDone, http.StatusConflict)
		}

		// Repeating the same key replays the completed 409 receipt without re-entering WriteBegin.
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

// TestPolicyKernelNegativeControls verifies direct kernel refusals for
// ceiling exhaustion, broken-latch writes, foreign review decisions, and
// damaged persisted policy files.
func TestPolicyKernelNegativeControls(t *testing.T) {
	params := projectpolicy.Params{MaxRev: 3}
	base := projectpolicy.State{Rev: 2, HasEpoch: true, WritePhase: projectpolicy.WritePhaseIdle}

	if _, ok := projectpolicy.Step(base, projectpolicy.WriteBegin{
		Expected: 2, Room: false, ClientValid: true, ValuesValid: true, SubmitterValid: true,
	}, params); ok {
		t.Fatal("WriteBegin with Room=false must be refused")
	}

	broken := base
	broken.Broken = true
	if _, ok := projectpolicy.Step(broken, projectpolicy.WriteBegin{
		Expected: 2, Room: true, ClientValid: true, ValuesValid: true, SubmitterValid: true,
	}, params); ok {
		t.Fatal("WriteBegin while Broken=true must be refused")
	}

	if _, ok := projectpolicy.Step(base, projectpolicy.CheckBatchRole{
		AnyMemberLarge: true, LargeRequired: true, RoleListed: true, MarkedNA: true,
		HasDecision: true, DecisionOnMember: false,
	}, params); ok {
		t.Fatal("CheckBatchRole with foreign decision must be refused")
	}

	if _, ok := projectpolicy.Step(base, projectpolicy.RecoverOpen{
		DiskFound: true, DiskRevPositive: true, DiskHasEpoch: false, DiskHasValues: true,
	}, params); ok {
		t.Fatal("RecoverOpen with missing disk epoch must be refused")
	}
}

// TestPolicyScopedAuditRecoveryAndLegacyCompatibility verifies:
//  1. Two attributed callers reusing the same Idempotency-Key do not cross-replay
//     after a post-policy-replaced crash (B receives rev 2, never A's rev 1).
//  2. When B crashes before replacement while A already committed the same bare
//     key, B's retry commits rev 2 rather than replaying A's rev 1.
//  3. Pre-upgrade legacy unscoped audit rows (empty Receipt) NEVER silently replay
//     for an unverified pending receipt, even when a single legacy candidate matches
//     key, expected+1, normalized submitter, and canonical values (covering both
//     holder-scope mismatch and whitespace-distinct raw caller attribution end-to-end
//     over HTTP), while legacy rows at unrelated revisions do not block retry and
//     duplicate scoped rows also refuse fail-closed with CodeEvidenceIncomplete.
func TestPolicyScopedAuditRecoveryAndLegacyCompatibility(t *testing.T) {
	stripAuditReceipts := func(t *testing.T, f *policyFixture) {
		t.Helper()
		auditPath := filepath.Join(f.root(), policyAuditFile)
		raw, err := os.ReadFile(auditPath)
		if err != nil {
			t.Fatal(err)
		}
		var out [][]byte
		for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
			if len(bytes.TrimSpace(line)) == 0 {
				continue
			}
			var doc map[string]any
			if err := json.Unmarshal(line, &doc); err != nil {
				t.Fatal(err)
			}
			delete(doc, "receipt")
			b, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, b)
		}
		if err := os.WriteFile(auditPath, append(bytes.Join(out, []byte("\n")), '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	putPolicyHTTP := func(t *testing.T, f *policyFixture, key, claimToken string, expected uint64, values json.RawMessage) (int, []byte) {
		t.Helper()
		body, err := json.Marshal(api.PolicyWrite{ExpectedRevision: expected, Values: values, Submitter: "Dev One"})
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, f.http.URL+"/api/v1/projects/"+f.info.ID+"/policy", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		req.Header.Set(api.HeaderClientID, "policy-client")
		req.Header.Set(api.HeaderIdempotencyKey, key)
		if claimToken != "" {
			req.Header.Set(api.HeaderClaimToken, claimToken)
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

	t.Run("dual-scope same-key crash after policy-replaced replays B rev 2 not A rev 1", func(t *testing.T) {
		var caller atomic.Value
		caller.Store("Dev One")
		f := newPolicyFixture(t, Hooks{Attribution: func(context.Context) (string, bool) {
			return caller.Load().(string), true
		}})

		first, err := f.put("k-shared", 0, policyValues("main-only"))
		if err != nil || first.Revision != 1 || first.UpdatedBy != "Dev One" {
			t.Fatalf("caller A write = %+v %v", first, err)
		}

		// Caller B legally reuses bare key "k-shared" in its own scope and crashes after policy.json replacement.
		caller.Store("Dev Two")
		f.policyProject().policyFaultHook = func(stage string) {
			if stage == "policy-replaced" {
				panic("injected crash after policy-replaced for caller B")
			}
		}
		if _, err := f.put("k-shared", 1, policyValues("main-develop")); err == nil {
			t.Fatal("expected injected crash for caller B")
		}

		f.restart()
		if got, err := f.project.Policy(t.Context()); err != nil || got.Revision != 2 || got.UpdatedBy != "Dev Two" {
			t.Fatalf("after restart policy = %+v %v, want rev 2 by Dev Two", got, err)
		}
		records := f.auditRecords()
		if len(records) != 2 || records[0].Receipt == "" || records[1].Receipt == "" || records[0].Receipt == records[1].Receipt {
			t.Fatalf("expected two distinct scoped audit rows, got %+v", records)
		}

		// Advance policy to rev 3 before caller B retries so replay must return B's original rev 2.
		caller.Store("Dev Three")
		third, err := f.put("k-third", 2, policyValues("main-only"))
		if err != nil || third.Revision != 3 {
			t.Fatalf("caller C rev 3 = %+v %v", third, err)
		}

		// Caller B retries "k-shared": must recover rev 2 (main-develop, Dev Two), NEVER A's rev 1.
		caller.Store("Dev Two")
		retryB, err := f.put("k-shared", 1, policyValues("main-develop"))
		if err != nil {
			t.Fatalf("caller B retry failed: %v", err)
		}
		if retryB.Revision != 2 || retryB.UpdatedBy != "Dev Two" || !strings.Contains(string(retryB.Values), "main-develop") {
			t.Fatalf("caller B retry = %+v, want rev 2 main-develop by Dev Two", retryB)
		}
		// Subsequent retry of B replays B's settled done receipt with rev 2.
		retryB2, err := f.put("k-shared", 1, policyValues("main-develop"))
		if err != nil || retryB2.Revision != 2 || retryB2.UpdatedBy != "Dev Two" {
			t.Fatalf("caller B second retry = %+v %v", retryB2, err)
		}
		// Caller A's receipt still replays rev 1 (main-only, Dev One).
		caller.Store("Dev One")
		retryA, err := f.put("k-shared", 0, policyValues("main-only"))
		if err != nil || retryA.Revision != 1 || retryA.UpdatedBy != "Dev One" || !strings.Contains(string(retryA.Values), "main-only") {
			t.Fatalf("caller A retry = %+v %v", retryA, err)
		}
		// Disk policy remains rev 3 with zero duplicate audit lines.
		if got, err := f.project.Policy(t.Context()); err != nil || got.Revision != 3 {
			t.Fatalf("final policy = %+v %v, want rev 3", got, err)
		}
		if len(f.auditRecords()) != 3 {
			t.Fatalf("unexpected duplicate audit lines: %+v", f.auditRecords())
		}
	})

	t.Run("dual-scope same-key crash before replace does not replay caller A", func(t *testing.T) {
		var caller atomic.Value
		caller.Store("Dev One")
		f := newPolicyFixture(t, Hooks{Attribution: func(context.Context) (string, bool) {
			return caller.Load().(string), true
		}})

		if _, err := f.put("k-void", 0, policyValues("main-only")); err != nil {
			t.Fatal(err)
		}
		caller.Store("Dev Two")
		f.policyProject().policyFaultHook = func(stage string) {
			if stage == "audit-appended" {
				panic("injected crash before policy replace")
			}
		}
		if _, err := f.put("k-void", 1, policyValues("main-develop")); err == nil {
			t.Fatal("expected injected crash")
		}
		f.restart()

		retryB, err := f.put("k-void", 1, policyValues("main-develop"))
		if err != nil || retryB.Revision != 2 || retryB.UpdatedBy != "Dev Two" || !strings.Contains(string(retryB.Values), "main-develop") {
			t.Fatalf("caller B retry after voided attempt = %+v %v, want rev 2 by Dev Two", retryB, err)
		}
	})

	t.Run("legacy unscoped audit row refuses fail-closed across holder and whitespace-caller scopes", func(t *testing.T) {
		var caller atomic.Value
		caller.Store("Dev One")
		f := newPolicyFixture(t, Hooks{Attribution: func(context.Context) (string, bool) {
			return caller.Load().(string), true
		}})

		// 1) Request A (no claim holder, caller "Dev One") crashes before policy.json replacement,
		//    leaving a pending receipt in A's scope.
		f.policyProject().policyFaultHook = func(stage string) {
			if stage == "audit-appended" {
				panic("injected crash before policy replace for A")
			}
		}
		if _, err := f.put("k-leg-holder", 0, policyValues("main-only")); err == nil {
			t.Fatal("expected injected crash for A")
		}
		f.restart() // voids A's unapplied attempt; A's receipt remains pending.

		// 2) Request B (same caller "Dev One", DIFFERENT holder scope, identical key/expected/values)
		//    commits rev 1. Then strip "receipt" to simulate both A and B having run on a pre-upgrade server.
		status, respBody := putPolicyHTTP(t, f, "k-leg-holder", strings.Repeat("b", 64), 0, policyValues("main-only"))
		if status != http.StatusOK || !strings.Contains(string(respBody), `"revision":1`) {
			t.Fatalf("holder-scoped B write = %d %s", status, respBody)
		}
		stripAuditReceipts(t, f)
		f.restart()

		// 3) Request A (no holder) retries with identical key/expected/values/caller.
		//    Even though B's legacy row is the sole matching candidate, it lacks receipt scope,
		//    so A MUST refuse with CodeEvidenceIncomplete (HTTP 422), NEVER persist B's 200.
		_, err := f.put("k-leg-holder", 0, policyValues("main-only"))
		requireAPICode(t, err, api.CodeEvidenceIncomplete, http.StatusUnprocessableEntity)
		// Repeating A's retry continues returning 422 evidence_incomplete, never 200.
		_, err = f.put("k-leg-holder", 0, policyValues("main-only"))
		requireAPICode(t, err, api.CodeEvidenceIncomplete, http.StatusUnprocessableEntity)

		// 4) Legacy row at an UNRELATED revision (rev 1) does NOT block an upgraded caller C
		//    whose pending request targets rev 2 (expected=1) and crashed before replace.
		caller.Store("Dev Two")
		f.policyProject().policyFaultHook = func(stage string) {
			if stage == "audit-appended" {
				panic("injected crash before policy replace for C")
			}
		}
		if _, err := f.put("k-leg-holder", 1, policyValues("main-develop")); err == nil {
			t.Fatal("expected injected crash for C")
		}
		f.restart()
		retryC, err := f.put("k-leg-holder", 1, policyValues("main-develop"))
		if err != nil || retryC.Revision != 2 || retryC.UpdatedBy != "Dev Two" {
			t.Fatalf("caller C retry at rev 2 = %+v %v, want rev 2 by Dev Two", retryC, err)
		}
	})

	t.Run("legacy unscoped audit row refuses fail-closed across whitespace-distinct raw callers and duplicate scoped rows", func(t *testing.T) {
		var caller atomic.Value
		caller.Store("Dev One")
		f := newPolicyFixture(t, Hooks{Attribution: func(context.Context) (string, bool) {
			return caller.Load().(string), true
		}})

		// Request A (raw caller "Dev One") crashes before replace.
		f.policyProject().policyFaultHook = func(stage string) {
			if stage == "audit-appended" {
				panic("injected crash for raw caller A")
			}
		}
		if _, err := f.put("k-leg-ws", 0, policyValues("main-only")); err == nil {
			t.Fatal("expected injected crash")
		}
		f.restart()

		// Request B (raw caller " Dev One " — different receiptScope hash, same normalized UpdatedBy "Dev One")
		// commits rev 1 with identical key/expected/values. Strip receipts to simulate pre-upgrade log.
		caller.Store(" Dev One ")
		writtenB, err := f.put("k-leg-ws", 0, policyValues("main-only"))
		if err != nil || writtenB.Revision != 1 || writtenB.UpdatedBy != "Dev One" {
			t.Fatalf("caller B write = %+v %v", writtenB, err)
		}
		stripAuditReceipts(t, f)
		f.restart()

		// Request A ("Dev One") retries: MUST refuse with CodeEvidenceIncomplete (422), never replay B's 200.
		caller.Store("Dev One")
		_, err = f.put("k-leg-ws", 0, policyValues("main-only"))
		requireAPICode(t, err, api.CodeEvidenceIncomplete, http.StatusUnprocessableEntity)

		// Duplicate matching scoped rows must also refuse with CodeEvidenceIncomplete instead of picking the first row.
		auditPath := filepath.Join(f.root(), policyAuditFile)
		scopedScope := receiptScope{key: "k-dup-scoped", caller: "Dev One"}
		scopedDup := f.auditRecords()[2].policyAuditWrite
		scopedDup.IdempotencyKey = "k-dup-scoped"
		scopedDup.Receipt = scopedScope.receipt(policyOperation).name
		scopedDup.Attempt = "scoped-dup-1"
		line1, err := json.Marshal(scopedDup)
		if err != nil {
			t.Fatal(err)
		}
		scopedDup.Attempt = "scoped-dup-2"
		line2, err := json.Marshal(scopedDup)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(auditPath)
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, append(line1, '\n')...)
		raw = append(raw, append(line2, '\n')...)
		if err := os.WriteFile(auditPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		out, applied := f.policyProject().policyApplied(scopedScope, 0)
		if !applied || out.err == nil {
			t.Fatalf("duplicate scoped check = (%+v, %v), want ambiguity refusal", out, applied)
		}
		requireAPICode(t, out.err, api.CodeEvidenceIncomplete, http.StatusUnprocessableEntity)
	})
}
