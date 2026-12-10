import KanderFormal.Proofs.ServerReceipt

/-! Crash-replay convergence proofs and reachable witnesses for
`Machines.ServerReceipt` (E6).

## Trusted Computing Base (TCB) assumptions for crash-replay convergence

The convergence theorem `crash_replay_converges` and its five crash-cut
witnesses hold under the following explicit operational assumptions of the
`internal/server` storage shell:

1. **Atomic board transactions**: `internal/board` transaction commit/recovery
   is atomic and durable; `recoverBoardTx` models `board.Recover` / index
   rebuild completing any prepared `serviceGroup` transaction (including staged
   done receipts and confirmation publications) before serving normal retries.
2. **Atomic receipt persistence**: `stageReceipt` / `putReceipt` writes receipt
   files atomically (`fs.WriteFileAtomic` / temp-file rename), so a persisted
   receipt is either absent, `pending`, or `done` with complete JSON fields.
3. **Accurate inspection predicates**: `RequireNoPendingFor(serviceGroup)`
   returns an error whenever a prepared service-group board transaction exists;
   `applied()` returns `true` whenever a non-staged domain effect has already
   landed on disk; `RequirePublishedOperation` succeeds once confirmation
   publication completes.
4. **Retry fidelity**: the client retries with the same `Idempotency-Key`,
   operation, and input digest (matching `opDigestMatch = true`,
   `keyValid = true`, `committedMatch = true`), and for `liveSlot` receipts no
   newer key has overwritten the single execution slot (`slotOverwritten = false`).
5. **Bounded step budget**: `p "maxOps" ≥ 1` so at least one domain commit can
   be recorded in the bounded counter model. -/
namespace KanderFormal.Proofs.ServerReceiptRecovery

open KanderFormal KanderFormal.Machines.ServerReceipt
open KanderFormal.Proofs.Scalar KanderFormal.Proofs.ServerReceipt

/-- Multi-step recovery/retry trace preserving zero post-commit `runDomain`
entries and zero duplicate commits after `domainCommitted = true`. -/
inductive CleanTrace (p : Params) : RS → RS → Prop where
  | refl (x : RS) : CleanTrace p x x
  | cons {x y z : RS} {e : Event}
      (hstep : step M p (enc x) e = some (enc y))
      (hmon : x.domainCommitted = true →
        y.domainCommitted = true ∧ y.commitCount = x.commitCount ∧
        y.postCommitRuns = x.postCommitRuns ∧ ¬(y.phase = 6 ∧ y.lastAction = 14))
      (rest : CleanTrace p y z) :
      CleanTrace p x z

theorem CleanTrace.trans {p : Params} {x y z : RS}
    (h1 : CleanTrace p x y) (h2 : CleanTrace p y z) : CleanTrace p x z := by
  induction h1 with
  | refl _ => exact h2
  | cons hs hm _ ih => exact .cons hs hm (ih h2)

theorem CleanTrace.reachable {p : Params} {x y : RS}
    (hr : Reachable M p (enc x)) (ht : CleanTrace p x y) : Reachable M p (enc y) := by
  induction ht with
  | refl _ => exact hr
  | cons hs _ _ ih => exact ih (.step _ hr hs)

/-- Converged terminal predicate after crash recovery and client retry. -/
def Converged (x y : RS) : Prop :=
  y.phase = 0 ∧
  y.slotStatus = 2 ∧
  y.lastAction = 7 ∧
  y.slotOverwritten = false ∧
  y.commitCount ≤ 1 ∧
  y.postCommitRuns = 0 ∧
  (x.domainCommitted = true → y.domainCommitted = true ∧ y.commitCount = 1)

private theorem bounds_of_reach {p : Params} {x : RS} (hr : Reachable M p (enc x)) :
    Bounds p x := by
  obtain ⟨y, hy, hb⟩ := shape (reachable_inv hr).1
  cases enc_inj hy
  exact hb

private theorem props_of_reach {p : Params} {x : RS} (hr : Reachable M p (enc x)) :
    Props x :=
  (reachable_inv hr).2 x rfl

private theorem step_replay_ok {p : Params} {x : RS}
    (hp0 : x.phase = 0) (hs2 : x.slotStatus = 2)
    (hpub : x.slotIsConfirm200 = true → x.confirmPublished = true) :
    let y := nextReplay x false true
    step M p (enc x) ⟨"replay", [boolV false, boolV true]⟩ = some (enc y) ∧
    y.phase = 0 ∧ y.slotStatus = 2 ∧ y.lastAction = 7 ∧
    y.slotOverwritten = x.slotOverwritten ∧ y.domainCommitted = x.domainCommitted ∧
    y.commitCount = x.commitCount ∧ y.postCommitRuns = x.postCommitRuns := by
  dsimp only
  have hcb : slotConfirmBlockedFn x false true = false := by
    cases hc : x.slotIsConfirm200
    · simp [slotConfirmBlockedFn, hc]
    · simp [slotConfirmBlockedFn, hc, hpub hc]
  refine ⟨by rw [step_replay, ite_eq_left_of_eq_true _ _ (eq_true ⟨hp0, hs2⟩)], ?_⟩
  simp [nextReplay, hcb, hp0, hs2]

/-- From a `done`, non-overwritten, idle state (with `hasPreparedServiceTx = false`),
recovery (if an unpublished `confirm:` 200 OK is pending) followed by `replay`
converges without re-running `runDomain`. -/
private theorem converge_from_done_idle {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hp0 : x.phase = 0) (hs2 : x.slotStatus = 2)
    (hno : x.slotOverwritten = false) :
    ∃ y, CleanTrace p x y ∧ Converged x y := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  obtain ⟨hcc, hpr⟩ := P.preOverwriteCount hno
  by_cases hcp : x.slotIsConfirm200 = true ∧ x.confirmPublished = false
  · have hroom : x.domainCommitted = false → x.commitCount + 1 ≤ p "maxOps" := by
      intro hdc; simp [hdc] at hcc; omega
    let x1 := nextRecoverBoardTx x
    have hstep1 : step M p (enc x) ⟨"recoverBoardTx", []⟩ = some (enc x1) := by
      rw [step_recoverBoardTx p x hb,
        ite_eq_left_of_eq_true _ _ (eq_true ⟨hp0, .inr ⟨hs2, hcp.1, hcp.2⟩, hroom⟩)]
    have hmon1 : x.domainCommitted = true →
        x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
        x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
      intro hdc; simp [x1, nextRecoverBoardTx, hdc, hp0]
    have hx1p : x1.phase = 0 := by simp [x1, nextRecoverBoardTx, hp0]
    have hx1s : x1.slotStatus = 2 := by simp [x1, nextRecoverBoardTx]
    have hx1pub : x1.slotIsConfirm200 = true → x1.confirmPublished = true := by
      intro _; simp [x1, nextRecoverBoardTx]
    obtain ⟨hstep2, h2p, h2s, h2a, h2o, h2d, h2c, h2pr⟩ := step_replay_ok (p := p) hx1p hx1s hx1pub
    refine ⟨nextReplay x1 false true,
      .cons hstep1 hmon1 (.cons hstep2 (fun hdc => by simp [h2d, h2c, h2pr, h2p, hdc]) (.refl _)),
      h2p, h2s, h2a, ?_, ?_, ?_, ?_⟩
    · simp [nextReplay, x1, nextRecoverBoardTx, hno]
    · rw [h2c]; dsimp [x1, nextRecoverBoardTx]
      cases hdc : x.domainCommitted <;> simp [hdc] at hcc ⊢ <;> omega
    · simp [nextReplay, x1, nextRecoverBoardTx, hpr]
    · intro hdc; simp [nextReplay, x1, nextRecoverBoardTx, hdc] at hcc ⊢; exact hcc
  · have hpub : x.slotIsConfirm200 = true → x.confirmPublished = true := by
      intro hc200
      cases hcf : x.confirmPublished
      · exact absurd ⟨hc200, hcf⟩ hcp
      · rfl
    obtain ⟨hstep, hp', hs', ha', ho', hd', hc', hpr'⟩ := step_replay_ok (p := p) hp0 hs2 hpub
    refine ⟨nextReplay x false true,
      .cons hstep (fun hdc => by simp [hd', hc', hpr', hp', hdc]) (.refl _),
      hp', hs', ha', ?_, ?_, ?_, ?_⟩
    · simp [ho', hno]
    · rw [hc']; cases hdc : x.domainCommitted <;> simp [hdc] at hcc <;> omega
    · simp [hpr', hpr]
    · intro hdc; simp [hd', hc', hdc] at hcc ⊢; exact hcc

/-- From `phase = 6` (`running`) with `committedDone = true → committedMatch = true`,
calling `finish` with `outKind = ok` completes the receipt and `replay` converges. -/
private theorem converge_from_running {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hp6 : x.phase = 6) (hno : x.slotOverwritten = false)
    (hcm : x.committedDone = true → x.committedMatch = true) :
    ∃ y, CleanTrace p x y ∧ Converged x y := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  obtain ⟨hcc, hpr⟩ := P.preOverwriteCount hno
  have hwill : ((!(x.committedDone || false) && (0 == 0)) ||
      ((x.committedDone || false) && (if x.committedDone then x.committedMatch else true))) = true := by
    cases hcd : x.committedDone
    · simp
    · simp [hcm hcd]
  have hroom : (((!(x.committedDone || false) && (0 == 0)) ||
      ((x.committedDone || false) && (if x.committedDone then x.committedMatch else true))) &&
      !x.domainCommitted = true) → x.commitCount + 1 ≤ p "maxOps" := by
    intro hc
    cases hdc : x.domainCommitted
    · simp [hdc] at hcc; omega
    · simp [hdc] at hc
  let x1 := nextFinish x false true 0 false true
  have hstep1 : step M p (enc x) ⟨"finish", [boolV false, boolV true, enumV 0, boolV false, boolV true]⟩ =
      some (enc x1) := by
    rw [step_finish p x hb]; dsimp only
    rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨by decide, hp6, hroom⟩)]
  have hmon1 : x.domainCommitted = true →
      x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
      x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
    intro hdc
    simp [x1, nextFinish, hdc]
  have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
  have hx1p : x1.phase = 0 := by simp [x1, nextFinish]
  have hx1s : x1.slotStatus = 2 := by
    dsimp [x1, nextFinish]; cases x.committedDone <;> simp
  have hx1o : x1.slotOverwritten = false := by simp [x1, nextFinish, hno]
  obtain ⟨y, ht2, hc2⟩ := converge_from_done_idle hr1 hmax hx1p hx1s hx1o
  refine ⟨y, .cons hstep1 hmon1 ht2, hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1, hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
  intro hdc
  exact hc2.2.2.2.2.2.2 (hmon1 hdc).1

/-- From `phase = 2` (`pendingTxCleared`), `inspectApplied` jumps directly to
`finishApplied` if `domainCommitted = true` (zero `runDomain` calls), or runs
`gateCheckPending(true)` and finishes once if `domainCommitted = false`. -/
private theorem converge_from_phase2 {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hp2 : x.phase = 2) (hno : x.slotOverwritten = false)
    (hcm : x.committedDone = true → x.committedMatch = true) :
    ∃ y, CleanTrace p x y ∧ Converged x y := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  obtain ⟨hcc, hpr⟩ := P.preOverwriteCount hno
  let x1 := nextInspectApplied x false
  have hstep1 : step M p (enc x) ⟨"inspectApplied", [boolV false]⟩ = some (enc x1) := by
    rw [step_inspectApplied p x hb]
    rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hp2, fun hc => by cases hdc : x.domainCommitted <;> simp [hdc] at hc⟩)]
  have hmon1 : x.domainCommitted = true →
      x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
      x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
    intro hdc; simp [x1, nextInspectApplied, hdc]
  have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
  cases hdc : x.domainCommitted
  · have hx1p : x1.phase = 3 := by simp [x1, nextInspectApplied, hdc]
    have hx1dc : x1.domainCommitted = false := by simp [x1, nextInspectApplied, hdc]
    have hb1 := bounds_of_reach hr1
    let x2 := nextGateCheckPending x1 true
    have hstep2 : step M p (enc x1) ⟨"gateCheckPending", [boolV true]⟩ = some (enc x2) := by
      rw [step_gateCheckPending p x1 hb1]
      rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hx1p, by simp [hx1dc]⟩)]
    have hmon2 : x1.domainCommitted = true →
        x2.domainCommitted = true ∧ x2.commitCount = x1.commitCount ∧
        x2.postCommitRuns = x1.postCommitRuns ∧ ¬(x2.phase = 6 ∧ x2.lastAction = 14) := by
      intro h; simp [hx1dc] at h
    have hr2 : Reachable M p (enc x2) := .step _ hr1 hstep2
    have hx2p : x2.phase = 6 := by simp [x2, nextGateCheckPending]
    have hx2o : x2.slotOverwritten = false := by simp [x2, nextGateCheckPending, x1, nextInspectApplied, hno]
    have hx2cm : x2.committedDone = true → x2.committedMatch = true := by
      simpa [x2, nextGateCheckPending, x1, nextInspectApplied] using hcm
    obtain ⟨y, ht3, hc3⟩ := converge_from_running hr2 hmax hx2p hx2o hx2cm
    refine ⟨y, .cons hstep1 hmon1 (.cons hstep2 hmon2 ht3),
      hc3.1, hc3.2.1, hc3.2.2.1, hc3.2.2.2.1, hc3.2.2.2.2.1, hc3.2.2.2.2.2.1, ?_⟩
    intro h; simp [hdc] at h
  · have hx1p : x1.phase = 6 := by simp [x1, nextInspectApplied, hdc]
    have hx1o : x1.slotOverwritten = false := by simp [x1, nextInspectApplied, hno]
    have hx1cm : x1.committedDone = true → x1.committedMatch = true := by
      simpa [x1, nextInspectApplied] using hcm
    obtain ⟨y, ht2, hc2⟩ := converge_from_running hr1 hmax hx1p hx1o hx1cm
    refine ⟨y, .cons hstep1 hmon1 ht2,
      hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1, hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
    intro h; exact hc2.2.2.2.2.2.2 (hmon1 h).1

/-- From `phase = 0` (`idle`) and `slotOverwritten = false`, recovery + retry
always converges to a replayed `done` receipt with `commitCount ≤ 1` and
`postCommitRuns = 0`. -/
private theorem converge_from_idle {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hp0 : x.phase = 0) (hno : x.slotOverwritten = false)
    (hcm : x.committedDone = true → x.committedMatch = true) :
    ∃ y, CleanTrace p x y ∧ Converged x y := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  obtain ⟨hcc, hpr⟩ := P.preOverwriteCount hno
  -- Case 1: prepared service-group board tx exists -> recoverBoardTx completes it first.
  by_cases hprep : x.hasPreparedServiceTx = true
  · have hroom : x.domainCommitted = false → x.commitCount + 1 ≤ p "maxOps" := by
      intro hdc; simp [hdc] at hcc; omega
    let x1 := nextRecoverBoardTx x
    have hstep1 : step M p (enc x) ⟨"recoverBoardTx", []⟩ = some (enc x1) := by
      rw [step_recoverBoardTx p x hb,
        ite_eq_left_of_eq_true _ _ (eq_true ⟨hp0, .inl hprep, hroom⟩)]
    have hmon1 : x.domainCommitted = true →
        x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
        x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
      intro hdc; simp [x1, nextRecoverBoardTx, hdc, hp0]
    have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
    have hx1p : x1.phase = 0 := by simp [x1, nextRecoverBoardTx, hp0]
    have hx1s : x1.slotStatus = 2 := by simp [x1, nextRecoverBoardTx]
    have hx1o : x1.slotOverwritten = false := by simp [x1, nextRecoverBoardTx, hno]
    obtain ⟨y, ht2, hc2⟩ := converge_from_done_idle hr1 hmax hx1p hx1s hx1o
    refine ⟨y, .cons hstep1 hmon1 ht2,
      hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1, hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
    intro hdc; exact hc2.2.2.2.2.2.2 (hmon1 hdc).1
  · have hnp : x.hasPreparedServiceTx = false := by
      cases h : x.hasPreparedServiceTx
      · rfl
      · exact absurd h hprep
    have hstat : x.slotStatus = 0 ∨ x.slotStatus = 1 ∨ x.slotStatus = 2 := by have := hb.status; omega
    rcases hstat with hs0 | hs1 | hs2
    · -- Case 2: slotStatus = none (0)
      cases hla : x.legacyActive
      · -- Subcase 2a: empty non-legacy slot -> fresh scoped retry
        have hdc : x.domainCommitted = false := (P.emptyUncommitted hs0 hla).1
        let x1 := nextLookup x 0 true false 0 false true false true false true
        have hstep1 : step M p (enc x) ⟨"lookup", [enumV 0, boolV true, boolV false, enumV 0,
            boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ = some (enc x1) := by
          rw [step_lookup p x hb]
          rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨by decide, by decide, hp0, .inl ⟨hs0, hla⟩⟩)]
        have hmon1 : x.domainCommitted = true →
            x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
            x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
          intro h; simp [hdc] at h
        have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
        have hb1 := bounds_of_reach hr1
        have hx1p : x1.phase = 4 := by
          simp [x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn, hs0, hla]
        have hx1dc : x1.domainCommitted = false := by simp [x1, nextLookup, hdc]
        let x2 := nextGateCheckNew x1 true
        have hstep2 : step M p (enc x1) ⟨"gateCheckNew", [boolV true]⟩ = some (enc x2) := by
          rw [step_gateCheckNew p x1 hb1]
          rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hx1p, by simp [hx1dc]⟩)]
        have hmon2 : x1.domainCommitted = true →
            x2.domainCommitted = true ∧ x2.commitCount = x1.commitCount ∧
            x2.postCommitRuns = x1.postCommitRuns ∧ ¬(x2.phase = 6 ∧ x2.lastAction = 14) := by
          intro h; simp [hx1dc] at h
        have hr2 : Reachable M p (enc x2) := .step _ hr1 hstep2
        have hx2p : x2.phase = 6 := by simp [x2, nextGateCheckNew, x1, nextLookup]
        have hx2o : x2.slotOverwritten = false := by simp [x2, nextGateCheckNew, x1, nextLookup, hno]
        have hx2cm : x2.committedDone = true → x2.committedMatch = true := by
          intro hcd; simp [x2, nextGateCheckNew, x1, nextLookup] at hcd
        obtain ⟨y, ht3, hc3⟩ := converge_from_running hr2 hmax hx2p hx2o hx2cm
        refine ⟨y, .cons hstep1 hmon1 (.cons hstep2 hmon2 ht3),
          hc3.1, hc3.2.1, hc3.2.2.1, hc3.2.2.2.1, hc3.2.2.2.2.1, hc3.2.2.2.2.2.1, ?_⟩
        intro h; simp [hdc] at h
      · -- Subcase 2b: legacyPending active (slotMode = 0 by liveNoLegacy)
        have hm0 : x.slotMode = 0 := by
          have := hb.mode
          by_cases h1 : x.slotMode = 1
          · have := P.liveNoLegacy h1; simp [hla] at this
          · omega
        let x1 := nextLookup x 0 true false 1 true true false true false true
        have hstep1 : step M p (enc x) ⟨"lookup", [enumV 0, boolV true, boolV false, enumV 1,
            boolV true, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ = some (enc x1) := by
          rw [step_lookup p x hb]
          rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨by decide, by decide, hp0, .inr hm0⟩)]
        have hmon1 : x.domainCommitted = true →
            x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
            x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
          intro hdc
          simp [x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn, hs0, hla, hdc]
        have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
        have hx1p : x1.phase = 1 := by
          simp [x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn, hs0, hla]
        have hx1np : x1.hasPreparedServiceTx = false := by simp [x1, nextLookup, hnp]
        have hx1new : x1.slotIsNew = false := by
          simp [x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn, hs0, hla]
        let x2 := nextPendingTxCheck x1 false
        have hstep2 : step M p (enc x1) ⟨"pendingTxCheck", [boolV false]⟩ = some (enc x2) := by
          rw [step_pendingTxCheck, ite_eq_left_of_eq_true _ _ (eq_true hx1p)]
        have hmon2 : x1.domainCommitted = true →
            x2.domainCommitted = true ∧ x2.commitCount = x1.commitCount ∧
            x2.postCommitRuns = x1.postCommitRuns ∧ ¬(x2.phase = 6 ∧ x2.lastAction = 14) := by
          intro hdc; simp [x2, nextPendingTxCheck, hx1np, hx1new, hdc]
        have hr2 : Reachable M p (enc x2) := .step _ hr1 hstep2
        have hx2p : x2.phase = 2 := by simp [x2, nextPendingTxCheck, hx1np, hx1new]
        have hx2o : x2.slotOverwritten = false := by simp [x2, nextPendingTxCheck, x1, nextLookup, hno]
        have hx2cm : x2.committedDone = true → x2.committedMatch = true := by
          simpa [x2, nextPendingTxCheck, x1, nextLookup] using hcm
        obtain ⟨y, ht3, hc3⟩ := converge_from_phase2 hr2 hmax hx2p hx2o hx2cm
        refine ⟨y, .cons hstep1 hmon1 (.cons hstep2 hmon2 ht3),
          hc3.1, hc3.2.1, hc3.2.2.1, hc3.2.2.2.1, hc3.2.2.2.2.1, hc3.2.2.2.2.2.1, ?_⟩
        intro hdc; exact hc3.2.2.2.2.2.2 (hmon2 (hmon1 hdc).1).1
    · -- Case 3: slotStatus = pending (1)
      have hsh : slotHitFn x x.slotMode true = true := by simp [slotHitFn, hs1]
      let x1 := nextLookup x x.slotMode true true 0 false true false true false true
      have hstep1 : step M p (enc x) ⟨"lookup", [enumV x.slotMode, boolV true, boolV true, enumV 0,
          boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ = some (enc x1) := by
        rw [step_lookup p x hb]
        rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hb.mode, by decide, hp0, .inr rfl⟩)]
      have hmon1 : x.domainCommitted = true →
          x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
          x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
        intro hdc; simp [x1, nextLookup, hsh, hs1, hdc]
      have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
      have hx1p : x1.phase = 1 := by simp [x1, nextLookup, hsh, hs1]
      have hx1np : x1.hasPreparedServiceTx = false := by simp [x1, nextLookup, hnp]
      have hx1new : x1.slotIsNew = false := by simp [x1, nextLookup, hsh, hs1]
      let x2 := nextPendingTxCheck x1 false
      have hstep2 : step M p (enc x1) ⟨"pendingTxCheck", [boolV false]⟩ = some (enc x2) := by
        rw [step_pendingTxCheck, ite_eq_left_of_eq_true _ _ (eq_true hx1p)]
      have hmon2 : x1.domainCommitted = true →
          x2.domainCommitted = true ∧ x2.commitCount = x1.commitCount ∧
          x2.postCommitRuns = x1.postCommitRuns ∧ ¬(x2.phase = 6 ∧ x2.lastAction = 14) := by
        intro hdc; simp [x2, nextPendingTxCheck, hx1np, hx1new, hdc]
      have hr2 : Reachable M p (enc x2) := .step _ hr1 hstep2
      have hx2p : x2.phase = 2 := by simp [x2, nextPendingTxCheck, hx1np, hx1new]
      have hx2o : x2.slotOverwritten = false := by simp [x2, nextPendingTxCheck, x1, nextLookup, hno]
      have hx2cm : x2.committedDone = true → x2.committedMatch = true := by
        simpa [x2, nextPendingTxCheck, x1, nextLookup] using hcm
      obtain ⟨y, ht3, hc3⟩ := converge_from_phase2 hr2 hmax hx2p hx2o hx2cm
      refine ⟨y, .cons hstep1 hmon1 (.cons hstep2 hmon2 ht3),
        hc3.1, hc3.2.1, hc3.2.2.1, hc3.2.2.2.1, hc3.2.2.2.2.1, hc3.2.2.2.2.2.1, ?_⟩
      intro hdc; exact hc3.2.2.2.2.2.2 (hmon2 (hmon1 hdc).1).1
    · -- Case 4: slotStatus = done (2)
      exact converge_from_done_idle hr hmax hp0 hs2 hno

/-- Universal crash-replay convergence theorem:
From ANY reachable non-overwritten state `x` (in any phase `0..6`) with
`p "maxOps" ≥ 1` and consistent committed digest (`committedDone → committedMatch`),
there exists a finite `CleanTrace` of recovery and retry steps reaching a
converged `idle` + `done` + `replay` state with:
- `commitCount ≤ 1` and `postCommitRuns = 0`,
- zero `runDomain` entries and zero additional commits on every step after
  `domainCommitted = true`. -/
theorem crash_replay_converges {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hno : x.slotOverwritten = false)
    (hcm : x.committedDone = true → x.committedMatch = true) :
    ∃ y, CleanTrace p x y ∧ Converged x y := by
  have hb := bounds_of_reach hr
  have hph : x.phase = 0 ∨ x.phase = 1 ∨ x.phase = 2 ∨ x.phase = 3 ∨
      x.phase = 4 ∨ x.phase = 5 ∨ x.phase = 6 := by have := hb.phase; omega
  rcases hph with hp0 | hp1 | hp2 | hp3 | hp4 | hp5 | hp6
  · exact converge_from_idle hr hmax hp0 hno hcm
  · -- phase = 1: abort via pendingTxCheck(true) -> idle, then converge_from_idle
    let x1 := nextPendingTxCheck x true
    have hstep1 : step M p (enc x) ⟨"pendingTxCheck", [boolV true]⟩ = some (enc x1) := by
      rw [step_pendingTxCheck, ite_eq_left_of_eq_true _ _ (eq_true hp1)]
    have hmon1 : x.domainCommitted = true →
        x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
        x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
      intro hdc; simp [x1, nextPendingTxCheck, hdc]
    have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
    have hx1p : x1.phase = 0 := by simp [x1, nextPendingTxCheck]
    have hx1o : x1.slotOverwritten = false := by simp [x1, nextPendingTxCheck, hno]
    have hx1cm : x1.committedDone = true → x1.committedMatch = true := by
      simpa [x1, nextPendingTxCheck] using hcm
    obtain ⟨y, ht2, hc2⟩ := converge_from_idle hr1 hmax hx1p hx1o hx1cm
    refine ⟨y, .cons hstep1 hmon1 ht2,
      hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1, hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
    intro hdc; exact hc2.2.2.2.2.2.2 (hmon1 hdc).1
  · exact converge_from_phase2 hr hmax hp2 hno hcm
  · -- phase = 3: gateCheckPending(false) -> idle, then converge_from_idle
    let x1 := nextGateCheckPending x false
    have hstep1 : step M p (enc x) ⟨"gateCheckPending", [boolV false]⟩ = some (enc x1) := by
      rw [step_gateCheckPending p x hb, ite_eq_left_of_eq_true _ _ (eq_true ⟨hp3, by simp⟩)]
    have hmon1 : x.domainCommitted = true →
        x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
        x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
      intro hdc; simp [x1, nextGateCheckPending, hdc]
    have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
    have hx1p : x1.phase = 0 := by simp [x1, nextGateCheckPending]
    have hx1o : x1.slotOverwritten = false := by simp [x1, nextGateCheckPending, hno]
    have hx1cm : x1.committedDone = true → x1.committedMatch = true := by
      simpa [x1, nextGateCheckPending] using hcm
    obtain ⟨y, ht2, hc2⟩ := converge_from_idle hr1 hmax hx1p hx1o hx1cm
    refine ⟨y, .cons hstep1 hmon1 ht2,
      hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1, hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
    intro hdc; exact hc2.2.2.2.2.2.2 (hmon1 hdc).1
  · -- phase = 4: gateCheckNew(false) -> idle without modifying slotStatus
    let x1 := nextGateCheckNew x false
    have hstep1 : step M p (enc x) ⟨"gateCheckNew", [boolV false]⟩ = some (enc x1) := by
      rw [step_gateCheckNew p x hb, ite_eq_left_of_eq_true _ _ (eq_true ⟨hp4, by simp⟩)]
    have hmon1 : x.domainCommitted = true →
        x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
        x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
      intro hdc; simp [x1, nextGateCheckNew, hdc]
    have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
    have hx1p : x1.phase = 0 := by simp [x1, nextGateCheckNew]
    have hx1o : x1.slotOverwritten = false := by simp [x1, nextGateCheckNew, hno]
    have hx1cm : x1.committedDone = true → x1.committedMatch = true := by
      simpa [x1, nextGateCheckNew] using hcm
    obtain ⟨y, ht2, hc2⟩ := converge_from_idle hr1 hmax hx1p hx1o hx1cm
    refine ⟨y, .cons hstep1 hmon1 ht2,
      hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1, hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
    intro hdc; exact hc2.2.2.2.2.2.2 (hmon1 hdc).1
  · -- phase = 5: slotPendingTxCheck(true) -> idle without overwriting the slot
    let x1 := nextSlotPendingTxCheck x true
    have hstep1 : step M p (enc x) ⟨"slotPendingTxCheck", [boolV true]⟩ = some (enc x1) := by
      rw [step_slotPendingTxCheck p x hb, ite_eq_left_of_eq_true _ _ (eq_true ⟨hp5, by simp⟩)]
    have hmon1 : x.domainCommitted = true →
        x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
        x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
      intro hdc; simp [x1, nextSlotPendingTxCheck, hdc]
    have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
    have hx1p : x1.phase = 0 := by simp [x1, nextSlotPendingTxCheck]
    have hx1o : x1.slotOverwritten = false := by simp [x1, nextSlotPendingTxCheck, hno]
    have hx1cm : x1.committedDone = true → x1.committedMatch = true := by
      simpa [x1, nextSlotPendingTxCheck] using hcm
    obtain ⟨y, ht2, hc2⟩ := converge_from_idle hr1 hmax hx1p hx1o hx1cm
    refine ⟨y, .cons hstep1 hmon1 ht2,
      hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1, hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
    intro hdc; exact hc2.2.2.2.2.2.2 (hmon1 hdc).1
  · exact converge_from_running hr hmax hp6 hno hcm

/-! ## Constructive reachable witnesses across all 5 crash cuts and liveSlot mode -/

private def p2 : Params := fun _ => 2

private theorem reach_step {x y : RS} {e : Event}
    (hr : Reachable M p2 (enc x)) (hs : step M p2 (enc x) e = some (enc y)) :
    Reachable M p2 (enc y) := .step _ hr hs

private theorem reach_init : Reachable M p2 (enc initRS) := by
  have : initial M p2 = enc initRS := rfl
  rw [← this]; exact .init

/-- Helper: reach the running state of a fresh `scoped` request (pending slot). -/
private def sScopedRunning : RS :=
  nextGateCheckNew (nextLookup initRS 0 true false 0 false true false true false true) true

private theorem reach_scoped_running : Reachable M p2 (enc sScopedRunning) := by
  let s0 := nextLookup initRS 0 true false 0 false true false true false true
  have h1 : step M p2 (enc initRS) ⟨"lookup", [enumV 0, boolV true, boolV false, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ =
      some (enc s0) := by
    rw [step_lookup p2 initRS (bounds_of_reach reach_init)]; decide
  have hr1 := reach_step reach_init h1
  have h2 : step M p2 (enc s0) ⟨"gateCheckNew", [boolV true]⟩ = some (enc sScopedRunning) := by
    rw [step_gateCheckNew p2 s0 (bounds_of_reach hr1)]; decide
  exact reach_step hr1 h2

/-- Crash cut 1: crash after writing `pending` before domain effect lands.
Retry executes `runDomain` once and converges with `commitCount = 1, postCommitRuns = 0`. -/
theorem witness_cut1_crash_before_apply :
    ∃ sCrash y, Reachable M p2 (enc sCrash) ∧ sCrash.slotStatus = 1 ∧
      sCrash.domainCommitted = false ∧ CleanTrace p2 sCrash y ∧
      Converged sCrash y ∧ y.domainCommitted = true ∧ y.commitCount = 1 := by
  let sCrash := nextCrashInRunning sScopedRunning false false false
  have hs : step M p2 (enc sScopedRunning) ⟨"crashInRunning", [boolV false, boolV false, boolV false]⟩ =
      some (enc sCrash) := by
    rw [step_crashInRunning p2 sScopedRunning (bounds_of_reach reach_scoped_running)]; decide
  have hrc := reach_step reach_scoped_running hs
  obtain ⟨y, ht, hc⟩ := crash_replay_converges hrc (by decide) (by decide) (by decide)
  have h1 : step M p2 (enc sCrash) ⟨"lookup", [enumV 0, boolV true, boolV true, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ =
      some (enc (nextLookup sCrash 0 true true 0 false true false true false true)) := by
    rw [step_lookup p2 sCrash (bounds_of_reach hrc)]; decide
  let s1 := nextLookup sCrash 0 true true 0 false true false true false true
  let s2 := nextPendingTxCheck s1 false
  have h2 : step M p2 (enc s1) ⟨"pendingTxCheck", [boolV false]⟩ = some (enc s2) := by
    rw [step_pendingTxCheck]; decide
  let s3 := nextInspectApplied s2 false
  have hr2 := reach_step (reach_step hrc h1) h2
  have h3 : step M p2 (enc s2) ⟨"inspectApplied", [boolV false]⟩ = some (enc s3) := by
    rw [step_inspectApplied p2 s2 (bounds_of_reach hr2)]; decide
  let s4 := nextGateCheckPending s3 true
  have hr3 := reach_step hr2 h3
  have h4 : step M p2 (enc s3) ⟨"gateCheckPending", [boolV true]⟩ = some (enc s4) := by
    rw [step_gateCheckPending p2 s3 (bounds_of_reach hr3)]; decide
  let s5 := nextFinish s4 false true 0 false true
  have hr4 := reach_step hr3 h4
  have h5 : step M p2 (enc s4) ⟨"finish", [boolV false, boolV true, enumV 0, boolV false, boolV true]⟩ =
      some (enc s5) := by
    rw [step_finish p2 s4 (bounds_of_reach hr4)]; decide
  let s6 := nextReplay s5 false true
  have h6 : step M p2 (enc s5) ⟨"replay", [boolV false, boolV true]⟩ = some (enc s6) := by
    rw [step_replay]; decide
  have _ := ht; have _ := hc
  refine ⟨sCrash, s6, hrc, by decide, by decide,
    .cons h1 (by decide) (.cons h2 (by decide) (.cons h3 (by decide)
      (.cons h4 (by decide) (.cons h5 (by decide) (.cons h6 (by decide) (.refl _)))))),
    ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩,
    by decide, by decide⟩

/-- Crash cut 1b: crash after non-staged domain effect lands before `finish`.
Retry hits `inspectApplied` -> `finishApplied` (`13`), skipping `check()` and
`runDomain`, and converges with `commitCount = 1, postCommitRuns = 0`. -/
theorem witness_cut1b_crash_after_nonstaged_apply :
    ∃ sCrash y, Reachable M p2 (enc sCrash) ∧ sCrash.slotStatus = 1 ∧
      sCrash.domainCommitted = true ∧ sCrash.commitCount = 1 ∧
      CleanTrace p2 sCrash y ∧ Converged sCrash y ∧ y.commitCount = 1 ∧ y.postCommitRuns = 0 := by
  let sCrash := nextCrashInRunning sScopedRunning true false false
  have hs : step M p2 (enc sScopedRunning) ⟨"crashInRunning", [boolV true, boolV false, boolV false]⟩ =
      some (enc sCrash) := by
    rw [step_crashInRunning p2 sScopedRunning (bounds_of_reach reach_scoped_running)]; decide
  have hrc := reach_step reach_scoped_running hs
  obtain ⟨y, ht, hc⟩ := crash_replay_converges hrc (by decide) (by decide) (by decide)
  exact ⟨sCrash, y, hrc, by decide, by decide, by decide, ht, hc,
    (hc.2.2.2.2.2.2 (by decide)).2, hc.2.2.2.2.2.1⟩

/-- Crash cut 2: crash while a `serviceGroup` board tx is `prepared`.
First retry is refused by `pendingTxCheck` (`refusePendingTx = 3`); after
`recoverBoardTx`, retry converges cleanly with `commitCount = 1, postCommitRuns = 0`. -/
theorem witness_cut2_crash_prepared_tx :
    ∃ sCrash sRefused y, Reachable M p2 (enc sCrash) ∧ sCrash.hasPreparedServiceTx = true ∧
      Reachable M p2 (enc sRefused) ∧ sRefused.lastAction = 3 ∧
      CleanTrace p2 sRefused y ∧ Converged sRefused y ∧ y.commitCount = 1 := by
  let sCrash := nextCrashInRunning sScopedRunning false true false
  have hs : step M p2 (enc sScopedRunning) ⟨"crashInRunning", [boolV false, boolV true, boolV false]⟩ =
      some (enc sCrash) := by
    rw [step_crashInRunning p2 sScopedRunning (bounds_of_reach reach_scoped_running)]; decide
  have hrc := reach_step reach_scoped_running hs
  let sLook := nextLookup sCrash 0 true true 0 false true false true false true
  have h1 : step M p2 (enc sCrash) ⟨"lookup", [enumV 0, boolV true, boolV true, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ = some (enc sLook) := by
    rw [step_lookup p2 sCrash (bounds_of_reach hrc)]; decide
  let sRefused := nextPendingTxCheck sLook false
  have h2 : step M p2 (enc sLook) ⟨"pendingTxCheck", [boolV false]⟩ = some (enc sRefused) := by
    rw [step_pendingTxCheck]; decide
  have hrr := reach_step (reach_step hrc h1) h2
  obtain ⟨y, ht, hc⟩ := crash_replay_converges hrr (by decide) (by decide) (by decide)
  -- Also exhibit recovery gives commitCount = 1 explicitly.
  let sRec := nextRecoverBoardTx sRefused
  have hrec : step M p2 (enc sRefused) ⟨"recoverBoardTx", []⟩ = some (enc sRec) := by
    rw [step_recoverBoardTx p2 sRefused (bounds_of_reach hrr)]; decide
  let sDone := nextReplay sRec false true
  have hrep : step M p2 (enc sRec) ⟨"replay", [boolV false, boolV true]⟩ = some (enc sDone) := by
    rw [step_replay]; decide
  have _ := ht; have _ := hc
  refine ⟨sCrash, sRefused, sDone, hrc, by decide, hrr, by decide,
    .cons hrec (by decide) (.cons hrep (by decide) (.refl _)),
    ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩, by decide⟩

/-- Crash cut 3: `confirm:` 200 OK staged tx commits before publication (`published = false`).
`finish` refuses with `refuseConfirmUnpublished` (`6`) while keeping `slotStatus = done`;
after `recoverBoardTx` completes publication, `replay` converges with `commitCount = 1`. -/
theorem witness_cut3_confirm_unpublished_then_recovered :
    ∃ sUnpub y, Reachable M p2 (enc sUnpub) ∧ sUnpub.slotStatus = 2 ∧
      sUnpub.lastAction = 6 ∧ sUnpub.confirmPublished = false ∧
      CleanTrace p2 sUnpub y ∧ Converged sUnpub y ∧ y.commitCount = 1 := by
  let sStaged := nextStageTxCommit sScopedRunning true true false
  have h1 : step M p2 (enc sScopedRunning) ⟨"stageTxCommit", [boolV true, boolV true, boolV false]⟩ =
      some (enc sStaged) := by
    rw [step_stageTxCommit p2 sScopedRunning (bounds_of_reach reach_scoped_running)]; decide
  have hr1 := reach_step reach_scoped_running h1
  let sUnpub := nextFinish sStaged false true 0 true false
  have h2 : step M p2 (enc sStaged) ⟨"finish", [boolV false, boolV true, enumV 0, boolV true, boolV false]⟩ =
      some (enc sUnpub) := by
    rw [step_finish p2 sStaged (bounds_of_reach hr1)]; decide
  have hr2 := reach_step hr1 h2
  obtain ⟨y, ht, hc⟩ := crash_replay_converges hr2 (by decide) (by decide) (by decide)
  exact ⟨sUnpub, y, hr2, by decide, by decide, by decide, ht, hc,
    (hc.2.2.2.2.2.2 (by decide)).2⟩

/-- Crash cut 4: `finish` with transient error (`Internal`/`NotReady`, `outKind = 2`)
preserves `slotStatus = pending` (`keepPending = 15`) and converges on retry. -/
theorem witness_cut4_transient_error_retry :
    ∃ sKeep y, Reachable M p2 (enc sKeep) ∧ sKeep.slotStatus = 1 ∧
      sKeep.lastAction = 15 ∧ CleanTrace p2 sKeep y ∧ Converged sKeep y := by
  let sKeep := nextFinish sScopedRunning false true 2 false true
  have h1 : step M p2 (enc sScopedRunning) ⟨"finish", [boolV false, boolV true, enumV 2, boolV false, boolV true]⟩ =
      some (enc sKeep) := by
    rw [step_finish p2 sScopedRunning (bounds_of_reach reach_scoped_running)]; decide
  have hr1 := reach_step reach_scoped_running h1
  obtain ⟨y, ht, hc⟩ := crash_replay_converges hr1 (by decide) (by decide) (by decide)
  exact ⟨sKeep, y, hr1, by decide, by decide, ht, hc⟩

/-- Crash cut 5: response lost after `finish(ok)` persists `done`.
Retry replays immediately with `lastAction = 7`, `commitCount = 1`, `postCommitRuns = 0`. -/
theorem witness_cut5_done_response_lost :
    ∃ sDone y, Reachable M p2 (enc sDone) ∧ sDone.slotStatus = 2 ∧
      sDone.domainCommitted = true ∧ CleanTrace p2 sDone y ∧
      Converged sDone y ∧ y.commitCount = 1 ∧ y.postCommitRuns = 0 := by
  let sDone := nextFinish sScopedRunning false true 0 false true
  have h1 : step M p2 (enc sScopedRunning) ⟨"finish", [boolV false, boolV true, enumV 0, boolV false, boolV true]⟩ =
      some (enc sDone) := by
    rw [step_finish p2 sScopedRunning (bounds_of_reach reach_scoped_running)]; decide
  have hr1 := reach_step reach_scoped_running h1
  obtain ⟨y, ht, hc⟩ := crash_replay_converges hr1 (by decide) (by decide) (by decide)
  exact ⟨sDone, y, hr1, by decide, by decide, ht, hc,
    (hc.2.2.2.2.2.2 (by decide)).2, hc.2.2.2.2.2.1⟩

/-- Witness that `liveSlot` mode and different-key slot overwrite (`slotOverwritten = true`)
are both reachable from `initial`, proving the `scoped` vs `liveSlot` distinction
in `no_double_domain_effect` is non-vacuous. -/
theorem witness_live_slot_overwrite_reachable :
    ∃ s1 s2, Reachable M p2 (enc s1) ∧ s1.slotMode = 1 ∧ s1.slotStatus = 2 ∧
      s1.slotOverwritten = false ∧
      Reachable M p2 (enc s2) ∧ s2.slotMode = 1 ∧ s2.slotOverwritten = true := by
  let a1 := nextLookup initRS 1 true false 0 false true false true false true
  have h1 : step M p2 (enc initRS) ⟨"lookup", [enumV 1, boolV true, boolV false, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ = some (enc a1) := by
    rw [step_lookup p2 initRS (bounds_of_reach reach_init)]; decide
  have hr1 := reach_step reach_init h1
  let a2 := nextGateCheckNew a1 true
  have h2 : step M p2 (enc a1) ⟨"gateCheckNew", [boolV true]⟩ = some (enc a2) := by
    rw [step_gateCheckNew p2 a1 (bounds_of_reach hr1)]; decide
  have hr2 := reach_step hr1 h2
  let a3 := nextSlotPendingTxCheck a2 false
  have h3 : step M p2 (enc a2) ⟨"slotPendingTxCheck", [boolV false]⟩ = some (enc a3) := by
    rw [step_slotPendingTxCheck p2 a2 (bounds_of_reach hr2)]; decide
  have hr3 := reach_step hr2 h3
  let s1 := nextFinish a3 false true 0 false true
  have h4 : step M p2 (enc a3) ⟨"finish", [boolV false, boolV true, enumV 0, boolV false, boolV true]⟩ =
      some (enc s1) := by
    rw [step_finish p2 a3 (bounds_of_reach hr3)]; decide
  have hrs1 := reach_step hr3 h4
  -- Different key arrives for the same liveSlot (slotKeyMatch = false):
  let b1 := nextLookup s1 1 true false 0 false true false true false true
  have h5 : step M p2 (enc s1) ⟨"lookup", [enumV 1, boolV true, boolV false, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ = some (enc b1) := by
    rw [step_lookup p2 s1 (bounds_of_reach hrs1)]; decide
  have hrb1 := reach_step hrs1 h5
  let b2 := nextGateCheckNew b1 true
  have h6 : step M p2 (enc b1) ⟨"gateCheckNew", [boolV true]⟩ = some (enc b2) := by
    rw [step_gateCheckNew p2 b1 (bounds_of_reach hrb1)]; decide
  have hrb2 := reach_step hrb1 h6
  let s2 := nextSlotPendingTxCheck b2 false
  have h7 : step M p2 (enc b2) ⟨"slotPendingTxCheck", [boolV false]⟩ = some (enc s2) := by
    rw [step_slotPendingTxCheck p2 b2 (bounds_of_reach hrb2)]; decide
  have hrs2 := reach_step hrb2 h7
  exact ⟨s1, s2, hrs1, by decide, by decide, by decide, hrs2, by decide, by decide⟩

def audited : List Lean.Name := [
  ``crash_replay_converges,
  ``witness_cut1_crash_before_apply,
  ``witness_cut1b_crash_after_nonstaged_apply,
  ``witness_cut2_crash_prepared_tx,
  ``witness_cut3_confirm_unpublished_then_recovered,
  ``witness_cut4_transient_error_retry,
  ``witness_cut5_done_response_lost,
  ``witness_live_slot_overwrite_reachable
]

end KanderFormal.Proofs.ServerReceiptRecovery
