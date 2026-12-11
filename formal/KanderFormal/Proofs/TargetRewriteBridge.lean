import KanderFormal.Proofs.TargetRewriteInv
import KanderFormal.Proofs.GroupPushRecovery
import KanderFormal.Proofs.InFlightPush

/-!
Core safety theorems (`never_overwrites_foreign_commits`,
`never_fabricates_containment`, `conflict_aborts_cleanly`,
`auto_merge_ref_cleanup_and_adoption`) and path-projected semantic bridges
connecting any reachable confirmed world (`w.srv.ph = 3`) to:
1. `GroupPushRecovery` (server record + member completion projection), and
2. `InFlightPush` (exact event projection with ZERO fabricated events:
   separating normalized replay `[]`, initially contained `[.applyOld, .observe,
   .confirm]`, pre-push direct-confirm after external FF `[.observe, .applyOld,
   .reobserveDirect, .confirm]`, rejected CAS after external FF `[.observe,
   .applyOld, .applyNew, .confirm]`, and winning client CAS with explicit
   `settlePredecessorPush` — ALL non-replay settled paths yield
   `InFlightPush.confirmedMode = some mode.isContained` directly on
   `w.attemptTrace`).
-/
namespace KanderFormal.Proofs.TargetRewriteProgress

open KanderFormal
open KanderFormal.Proofs.IntegrationClient
open KanderFormal.Proofs.IntegrationAction
open KanderFormal.Proofs.IntegrationClientGuards
open KanderFormal.Proofs.Containment
open KanderFormal.Proofs.ServerIntegration

/-! ## Core Theorem 1: Never Overwrites Foreign Commits -/

theorem never_overwrites_foreign_commits {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w) :
    tcb.Anc t0 w.targetHead ∧ ∀ c ∈ w.foreignCommits, tcb.Anc c w.targetHead := by
  obtain ⟨hInv, hMono⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  exact ⟨hMono, hInv.foreignPreserved⟩

/-! ## Core Theorem 2: Never Fabricates Containment -/

theorem never_fabricates_containment {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w) :
    ((w.srv.ph = 3 ∨ w.client.op = 1 ∨ w.client.op = 2) →
      ∃ t m, w.confirmedTarget = some t ∧ w.confirmedMode = some m ∧
        ValidConfirmedContainment tcb reviewed t m ∧ tcb.Anc t w.targetHead) ∧
    (∀ (em ts lt : Bool),
      step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"confirmObserve", [boolV false, boolV em, boolV ts, boolV lt]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with observeResult := 2 })) ∧
    (∀ (x : Ia) (em ts : Bool),
      step IA (iaParams b) (IntegrationAction.enc x)
        ⟨"stageCall", [enumV 1, boolV em, boolV false, boolV ts]⟩ = none) := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  have hRevEq : w.reviewed = reviewed := jointPath_preserves_reviewed hReach
  refine ⟨?_, fun em ts lt => confirmObserve_lazy_not_contained igP emptyIg em ts lt,
    fun x em ts => stageCall_confirm_refused (iaParams b) x em false ts (.inr (.inl rfl))⟩
  intro hDone
  have hPh3 : w.srv.ph = 3 := by
    rcases hDone with h3 | h1 | h2
    · exact h3
    · exact hInv.finishedNeedsReceipt (.inl h1)
    · exact hInv.finishedNeedsReceipt (.inr h2)
  obtain ⟨t, m, ht, hm, hv, ha, _, _⟩ := hInv.integratedVerified hPh3
  rw [hRevEq] at hv
  exact ⟨t, m, ht, hm, hv, ha⟩

/-! ## Core Theorem 3: Content Conflict Aborts Cleanly -/

theorem conflict_aborts_cleanly {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {w : World Commit}
    (hOpen : w.client.op = 0 ∧ (w.client.att = 0 ∨ w.client.att = 4 ∨ w.client.att = 5))
    (hNoDirect : ¬tcb.Anc w.reviewed w.targetHead)
    (hNoForward : ¬tcb.Anc w.targetHead w.reviewed)
    (hNoReplay : ¬tcb.replayVerified w.reviewed w.targetHead)
    (hConflict : tcb.mergeCommit w.targetHead w.reviewed = none)
    (hNoCarriedMatch : ∀ m, w.carriedRef ≠ some (w.targetHead, m)) :
    step IG igP (IntegrationClientGuards.enc emptyIg)
      ⟨"mergeTreeClassify", [boolV false, enumV 1, boolV true, boolV true]⟩ =
      some (IntegrationClientGuards.enc { emptyIg with mergeResult := 1 }) ∧
    JointStep tcb b false w w ∧
    (∀ (mode : ContainmentMode Commit) (adopt : Bool),
      mode.expectedTarget = w.targetHead →
      ValidPreparedMode tcb w.reviewed mode →
      (match mode with
        | .contained _ => containmentRoute 2 0 0 = some (enumV 3) ∧ adopt = false
        | .fastForward _ => containmentRoute 1 2 0 = some (enumV 5) ∧ adopt = false
        | .replayed _ => containmentRoute 1 1 2 = some (enumV 7) ∧ adopt = false ∧ True
        | .autoMerge t m =>
            containmentRoute 1 1 1 = some (enumV 8) ∧
            if adopt then w.carriedRef = some (t, m) else tcb.mergeCommit t w.reviewed = some m) →
      False) := by
  have hCl : step IG igP (IntegrationClientGuards.enc emptyIg)
      ⟨"mergeTreeClassify", [boolV false, enumV 1, boolV true, boolV true]⟩ =
      some (IntegrationClientGuards.enc { emptyIg with mergeResult := 1 }) :=
    mergeTreeClassify_spec igP emptyIg false 1 (by decide) true true
  refine ⟨hCl, JointStep.prepConflictAbort hOpen (by decide) hCl hConflict, ?_⟩
  intro mode adopt hAt hVal hRt
  cases mode with
  | contained t => dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt; exact hNoDirect hVal
  | fastForward t => dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt; exact hNoForward hVal.1
  | replayed t => dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt; exact hNoReplay hVal
  | autoMerge t m =>
    dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt
    cases adopt
    · simp only [Bool.false_eq_true, ↓reduceIte] at hRt; rw [hConflict] at hRt; cases hRt.2
    · simp only [↓reduceIte] at hRt; exact hNoCarriedMatch m hRt.2

/-! ## Core Theorem 4: Auto-Merge Private Ref Ownership, Carry, Adoption, and Cleanup -/

theorem auto_merge_ref_cleanup_and_adoption {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w) :
    (∀ r, r < 6 →
      ((step IG igP (IntegrationClientGuards.enc emptyIg) ⟨"keepMergeOnRetire", [enumV r]⟩).isSome = true ↔
        (r = 2 ∨ r = 3 ∨ r = 4))) ∧
    (w.client.op = 2 →
      w.stagedPrepRef = none ∧ w.pinnedRef = none ∧ w.carriedRef = none ∧ w.client.mergeRef = 0) ∧
    (w.client.op = 1 →
      ∃ wClean, JointStep tcb b true w wClean ∧
        wClean.client.op = 2 ∧ wClean.stagedPrepRef = none ∧ wClean.pinnedRef = none ∧
        wClean.carriedRef = none ∧ wClean.client.mergeRef = 0) ∧
    (∀ t m, w.stagedPrepRef = some (t, m) →
      ∃ wClr, JointStep tcb b true w wClr ∧ wClr.stagedPrepRef = none) ∧
    (∀ pm x ct am, x.mergeRef ≠ 2 →
      step IC pm (IntegrationClient.enc x) ⟨"prepare", [boolV ct, boolV am, boolV true]⟩ = none) := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  refine ⟨fun r hr => keepMergeOnRetire_iff igP emptyIg r hr, hInv.cleanedNoRefs, ?_, ?_, ?_⟩
  · intro hop1
    let cClean : Ic := { w.client with op := 2, rel := false, mergeRef := 0 }
    let wClean : World Commit := { w with
      client := cClean, stagedPrepRef := none, pinnedRef := none, carriedRef := none,
      knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0 }
    refine ⟨wClean, ?_, rfl, rfl, rfl, rfl, rfl⟩
    apply JointStep.cleanupDone
    rw [step_cleanupDone]; simp [hop1, cClean]
  · intro t m hSt
    exact ⟨{ w with stagedPrepRef := none }, JointStep.abortStagedPrepRef t m hSt, rfl⟩
  · intro pm x ct am hne
    exact prepare_adopt_requires_carried_automerge pm x ct am (.inl hne)

/-! ## Semantic Bridges to `GroupPushRecovery` and `InFlightPush` (`PMQA-003`) -/

def toGroupPushSnapshot {Commit : Type} (w : World Commit) : GroupPushRecovery.Snapshot where
  phase := if w.srv.ph = 3 then .integrated else if w.srv.ph = 2 then .pushing else .reserved
  targetAdvanced := decide (w.srv.ph = 3)
  online := true
  call := if w.client.op = 0 then .prepared else .received
  doneA := false
  doneB := false

theorem confirmed_world_refines_group_push_recovery {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hInt : w.srv.ph = 3) :
    (∃ t mode, w.confirmedTarget = some t ∧ w.confirmedMode = some mode ∧
      ValidConfirmedContainment tcb reviewed t mode ∧ tcb.Anc t w.targetHead) ∧
    (w.srv.st = 3 ∧ w.srv.ob = true) ∧
    (∃ sRec, GroupPushRecovery.record .integrated = some sRec ∧
      lookup "status" sRec = some (enumV w.srv.st) ∧
      lookup "phase" sRec = some (enumV w.srv.ph) ∧
      lookup "obs" sRec = some (boolV w.srv.ob)) ∧
    (∃ sDone,
      (if w.client.op = 0 then
        ((GroupPushRecovery.next (toGroupPushSnapshot w) .replay).bind
          (fun s1 => (GroupPushRecovery.next s1 .finishA).bind
            (fun s2 => GroupPushRecovery.next s2 .finishB)))
       else
        ((GroupPushRecovery.next (toGroupPushSnapshot w) .finishA).bind
          (fun s1 => GroupPushRecovery.next s1 .finishB))) = some sDone ∧
      sDone.phase = .integrated ∧ sDone.targetAdvanced = true ∧
      sDone.doneA = true ∧ sDone.doneB = true) := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  have hRevEq : w.reviewed = reviewed := jointPath_preserves_reviewed hReach
  obtain ⟨t, mode, ht, hm, hv, ha, _, _⟩ := hInv.integratedVerified hInt
  rw [hRevEq] at hv
  have hSiProps := hInv.siInv.2 w.srv rfl
  have hSt3 : w.srv.st = 3 := hSiProps.releasedPhase.2 (.inl hInt)
  have hOb : w.srv.ob = true := hSiProps.integratedObs hInt
  refine ⟨⟨t, mode, ht, hm, hv, ha⟩, ⟨hSt3, hOb⟩, ?_, ?_⟩
  · rw [hSt3, hInt, hOb]
    cases hr : GroupPushRecovery.record .integrated with
    | none => exact absurd hr (by decide +kernel)
    | some sRec =>
      refine ⟨sRec, rfl, ?_, ?_, ?_⟩
      · have : (GroupPushRecovery.record .integrated).bind (lookup "status") = some (enumV 3) := by decide +kernel
        simpa [hr] using this
      · have : (GroupPushRecovery.record .integrated).bind (lookup "phase") = some (enumV 3) := by decide +kernel
        simpa [hr] using this
      · have : (GroupPushRecovery.record .integrated).bind (lookup "obs") = some (boolV true) := by decide +kernel
        simpa [hr] using this
  · by_cases hop : w.client.op = 0
    · have hSnap : toGroupPushSnapshot w = ⟨.integrated, true, true, .prepared, false, false⟩ := by
        simp [toGroupPushSnapshot, hInt, hop]
      simp only [hop, ↓reduceIte, hSnap]
      exact ⟨⟨.integrated, true, true, .received, true, true⟩, by decide +kernel, rfl, rfl, rfl, rfl⟩
    · have hSnap : toGroupPushSnapshot w = ⟨.integrated, true, true, .received, false, false⟩ := by
        simp [toGroupPushSnapshot, hInt, hop]
      simp only [hop, ↓reduceIte, hSnap]
      exact ⟨⟨.integrated, true, true, .received, true, true⟩, by decide +kernel, rfl, rfl, rfl, rfl⟩

/-- Exact path-projected semantic bridge to `InFlightPush` (`PMQA-003`):
every event in `w.attemptTrace` was emitted by a real transition along `hReach`,
and ALL settled non-replay paths retain `InFlightPush.confirmedMode = some mode.isContained`:
1. **Normalized patch replay (`mode = .replayed tExp`):** `w.attemptTrace = []`,
   zero CAS, zero external FF, `w.srv.ct = true`, `tcb.replayVerified reviewed tExp`.
2. **Initially contained (`mode = .contained _`):** `[.applyOld, .observe, .confirm]`,
   `InFlightPush.confirmedMode (InFlightPush.replay w.attemptTrace) = some true`.
3. **Non-contained (`mode = .fastForward _` or `.autoMerge _ _`):** exact
   four-way correspondence retaining `confirmedMode = some false` on EVERY
   settled branch:
   - **Pre-push direct confirm without CAS (`prePushDirectConfirmObserve`):**
     `[.observe, .applyOld, .reobserveDirect, .confirm]`, `clientCasExecuted = false`,
     `directConfirmObserved = true`, `confirmedMode = some false`.
   - **Submitted CAS rejected after external FF (`casPushRejectedContained`):**
     `[.observe, .applyOld, .applyNew, .confirm]`, `clientCasExecuted = true`,
     `externalPushLanded = true`, `confirmedMode = some false`.
   - **Winning client CAS + settled predecessor (`settlePredecessorPush`):**
     `[.observe, .applyNew, .applyOld, .confirm]` or
     `[.observe, .applyNew, .confirm, .applyOld]`, `confirmedMode = some false`.
   - **Winning client CAS, predecessor still in-flight:**
     `[.observe, .applyNew, .confirm]` (`oldPending = true`) plus 1-step real
     `settlePredecessorPush` reaching `confirmedMode = some false`. -/
theorem confirmed_world_matches_inflight_push {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hInt : w.srv.ph = 3) :
    ∃ t mode,
      w.confirmedTarget = some t ∧
      w.confirmedMode = some mode ∧
      ValidConfirmedContainment tcb reviewed t mode ∧
      tcb.Anc t w.targetHead ∧
      match mode with
      | .replayed tExp =>
          w.clientCasExecuted = false ∧ w.externalPushLanded = false ∧
          w.directConfirmObserved = false ∧ w.predecessorSettled = true ∧
          w.attemptTrace = [] ∧ w.srv.ct = true ∧
          tcb.replayVerified reviewed tExp ∧ tcb.Anc tExp w.targetHead
      | .contained _ =>
          w.clientCasExecuted = false ∧ w.externalPushLanded = false ∧
          w.directConfirmObserved = false ∧ w.predecessorSettled = true ∧
          w.attemptTrace = [.applyOld, .observe, .confirm] ∧
          InFlightPush.confirmedMode (InFlightPush.replay w.attemptTrace) = some true ∧
          tcb.Anc reviewed w.targetHead
      | .fastForward _ | .autoMerge _ _ =>
          ((w.clientCasExecuted = false ∧ w.externalPushLanded = true ∧
            w.directConfirmObserved = true ∧ w.predecessorSettled = true ∧
            w.attemptTrace = [.observe, .applyOld, .reobserveDirect, .confirm] ∧
            InFlightPush.confirmedMode (InFlightPush.replay w.attemptTrace) = some false) ∨
           (w.clientCasExecuted = true ∧ w.externalPushLanded = true ∧
            w.directConfirmObserved = false ∧ w.predecessorSettled = true ∧
            w.attemptTrace = [.observe, .applyOld, .applyNew, .confirm] ∧
            InFlightPush.confirmedMode (InFlightPush.replay w.attemptTrace) = some false) ∨
           (w.clientCasExecuted = true ∧ w.externalPushLanded = false ∧
            w.directConfirmObserved = false ∧ w.predecessorSettled = true ∧
            (w.attemptTrace = [.observe, .applyNew, .applyOld, .confirm] ∨
             w.attemptTrace = [.observe, .applyNew, .confirm, .applyOld]) ∧
            InFlightPush.confirmedMode (InFlightPush.replay w.attemptTrace) = some false) ∨
           (w.clientCasExecuted = true ∧ w.externalPushLanded = false ∧
            w.directConfirmObserved = false ∧ w.predecessorSettled = false ∧
            w.attemptTrace = [.observe, .applyNew, .confirm] ∧
            InFlightPush.replay w.attemptTrace = ⟨.confirmed false, true, 1, true⟩ ∧
            ∃ wSettled, JointStep tcb b false w wSettled ∧
              wSettled.predecessorSettled = true ∧
              wSettled.attemptTrace = [.observe, .applyNew, .confirm, .applyOld] ∧
              InFlightPush.confirmedMode (InFlightPush.replay wSettled.attemptTrace) = some false)) ∧
          tcb.Anc (mode.pushCommit reviewed) w.targetHead := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  have hRevEq : w.reviewed = reviewed := jointPath_preserves_reviewed hReach
  obtain ⟨t, mode, ht, hm, hv, ha, _, hTr⟩ := hInv.integratedVerified hInt
  rw [hRevEq] at hv
  refine ⟨t, mode, ht, hm, hv, ha, ?_⟩
  cases mode with
  | replayed tExp =>
    obtain ⟨hCt, hCas, hExt, hDir, hPred, hEq⟩ := hTr
    exact ⟨hCas, hExt, hDir, hPred, hEq, hCt, hv.1, tcb.anc_trans hv.2 ha⟩
  | contained _ =>
    obtain ⟨hCas, hExt, hDir, hPred, hEq⟩ := hTr
    refine ⟨hCas, hExt, hDir, hPred, hEq, ?_, tcb.anc_trans hv.1 (tcb.anc_trans hv.2 ha)⟩
    rw [hEq]; decide +kernel
  | fastForward _ =>
    refine ⟨?_, tcb.anc_trans hv ha⟩
    rcases hTr with ⟨hCas, hExt, hDir, hPred, hEq⟩ | ⟨hCas, hExt, hDir, hPred, hEq⟩ |
      ⟨hCas, hExt, hDir, hPred, hEq⟩ | ⟨hCas, hExt, hDir, hPred, hOr⟩
    · left; refine ⟨hCas, hExt, hDir, hPred, hEq, ?_⟩; rw [hEq]; decide +kernel
    · right; left; refine ⟨hCas, hExt, hDir, hPred, hEq, ?_⟩; rw [hEq]; decide +kernel
    · right; right; right
      refine ⟨hCas, hExt, hDir, hPred, hEq, ?_, ?_⟩
      · rw [hEq]; decide +kernel
      · let wS : World Commit := { w with predecessorSettled := true, attemptTrace := w.attemptTrace ++ [.applyOld] }
        refine ⟨wS, JointStep.settlePredecessorPush hCas hPred, rfl, by simp [wS, hEq], ?_⟩
        simp only [wS, hEq]; decide +kernel
    · right; right; left
      refine ⟨hCas, hExt, hDir, hPred, hOr, ?_⟩
      rcases hOr with h1 | h2
      · rw [h1]; decide +kernel
      · rw [h2]; decide +kernel
  | autoMerge _ _ =>
    refine ⟨?_, tcb.anc_trans hv.2.2 ha⟩
    rcases hTr with ⟨hCas, hExt, hDir, hPred, hEq⟩ | ⟨hCas, hExt, hDir, hPred, hEq⟩ |
      ⟨hCas, hExt, hDir, hPred, hEq⟩ | ⟨hCas, hExt, hDir, hPred, hOr⟩
    · left; refine ⟨hCas, hExt, hDir, hPred, hEq, ?_⟩; rw [hEq]; decide +kernel
    · right; left; refine ⟨hCas, hExt, hDir, hPred, hEq, ?_⟩; rw [hEq]; decide +kernel
    · right; right; right
      refine ⟨hCas, hExt, hDir, hPred, hEq, ?_, ?_⟩
      · rw [hEq]; decide +kernel
      · let wS : World Commit := { w with predecessorSettled := true, attemptTrace := w.attemptTrace ++ [.applyOld] }
        refine ⟨wS, JointStep.settlePredecessorPush hCas hPred, rfl, by simp [wS, hEq], ?_⟩
        simp only [wS, hEq]; decide +kernel
    · right; right; left
      refine ⟨hCas, hExt, hDir, hPred, hOr, ?_⟩
      rcases hOr with h1 | h2
      · rw [h1]; decide +kernel
      · rw [h2]; decide +kernel

/-- Uniform corollary across ALL non-replay settled confirmed worlds
(initially contained, direct-confirm without CAS, rejected CAS + `PostPushCheck`,
and winning CAS + `settlePredecessorPush`): `InFlightPush.confirmedMode`
evaluates directly to `some mode.isContained` on `w.attemptTrace`! -/
theorem settled_non_replay_confirmed_mode {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} {mode : ContainmentMode Commit}
    (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hInt : w.srv.ph = 3)
    (hMode : w.confirmedMode = some mode)
    (hNotReplay : ∀ t, mode ≠ .replayed t)
    (hSettled : w.predecessorSettled = true) :
    InFlightPush.confirmedMode (InFlightPush.replay w.attemptTrace) = some mode.isContained := by
  obtain ⟨_, m0, _, hm0, _, _, hBr⟩ :=
    confirmed_world_matches_inflight_push tcb b reviewed t0 budget hReach hInt
  rw [hMode] at hm0; cases hm0
  cases mode with
  | replayed t => exact absurd rfl (hNotReplay t)
  | contained _ => exact hBr.2.2.2.2.2.1
  | fastForward _ | autoMerge _ _ =>
    rcases hBr.1 with ⟨_, _, _, _, _, hCm⟩ | ⟨_, _, _, _, _, hCm⟩ | ⟨_, _, _, _, _, hCm⟩ | ⟨_, _, _, hp, _, _, _⟩
    · exact hCm
    · exact hCm
    · exact hCm
    · rw [hSettled] at hp; cases hp

end KanderFormal.Proofs.TargetRewriteProgress
