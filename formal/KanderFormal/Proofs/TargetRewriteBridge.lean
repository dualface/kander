import KanderFormal.Proofs.TargetRewriteInv
import KanderFormal.Proofs.TargetPushRecovery
import KanderFormal.Proofs.InFlightPush

namespace KanderFormal.Proofs.TargetRewriteProgress

open KanderFormal
open KanderFormal.Proofs.IntegrationClient
open KanderFormal.Proofs.IntegrationAction
open KanderFormal.Proofs.IntegrationClientGuards
open KanderFormal.Proofs.Containment
open KanderFormal.Proofs.ServerIntegration

theorem never_overwrites_foreign_commits {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w) :
    tcb.Anc t0 w.targetHead ∧ ∀ c ∈ w.foreignCommits, tcb.Anc c w.targetHead :=
  let ⟨hInv, hMono⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  ⟨hMono, hInv.foreignPreserved⟩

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
  refine ⟨fun hDone => ?_, fun em ts lt => confirmObserve_lazy_not_contained igP emptyIg em ts lt,
    fun x em ts => stageCall_confirm_refused (iaParams b) x em false ts (.inr (.inl rfl))⟩
  have hPh3 : w.srv.ph = 3 := by
    rcases hDone with h3 | h1 | h2
    · exact h3
    · exact hInv.finishedNeedsReceipt (.inl h1)
    · exact hInv.finishedNeedsReceipt (.inr h2)
  obtain ⟨t, m, ht, hm, hv, ha, _, _⟩ := hInv.integratedVerified hPh3
  exact ⟨t, m, ht, hm, hRevEq ▸ hv, ha⟩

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
  have hCl := mergeTreeClassify_spec igP emptyIg false 1 (by decide) true true
  refine ⟨hCl, JointStep.prepConflictAbort hOpen (by decide) hCl hConflict, fun mode adopt hAt hVal hRt => ?_⟩
  cases mode with
  | contained t => dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt; exact hNoDirect hVal
  | fastForward t => dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt; exact hNoForward hVal.1
  | replayed t => dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt; exact hNoReplay hVal
  | autoMerge t m =>
    dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt
    cases adopt
    · simp only [Bool.false_eq_true, ↓reduceIte, hConflict] at hRt; cases hRt.2
    · simp only [↓reduceIte] at hRt; exact hNoCarriedMatch m hRt.2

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
  refine ⟨fun r hr => keepMergeOnRetire_iff igP emptyIg r hr, hInv.cleanedNoRefs,
    fun hop1 => ⟨{ w with
      client := { w.client with op := 2, rel := false, mergeRef := 0 },
      stagedPrepRef := none, pinnedRef := none, carriedRef := none,
      knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0 },
      JointStep.cleanupDone (by rw [step_cleanupDone]; simp [hop1]), rfl, rfl, rfl, rfl, rfl⟩,
    fun t m hSt => ⟨{ w with stagedPrepRef := none }, JointStep.abortStagedPrepRef t m hSt, rfl⟩,
    fun pm x ct am hne => prepare_adopt_requires_carried_automerge pm x ct am (.inl hne)⟩

def toTargetPushSnapshot {Commit : Type} (w : World Commit) : TargetPushRecovery.Snapshot where
  phase := if w.srv.ph = 3 then .integrated else if w.srv.ph = 2 then .pushing else .reserved
  targetAdvanced := decide (w.srv.ph = 3)
  online := true
  call := if w.client.op = 0 then .prepared else .received
  doneA := false
  doneB := false

theorem confirmed_world_refines_target_push_recovery {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hInt : w.srv.ph = 3) :
    (∃ t mode, w.confirmedTarget = some t ∧ w.confirmedMode = some mode ∧
      ValidConfirmedContainment tcb reviewed t mode ∧ tcb.Anc t w.targetHead) ∧
    (w.srv.st = 3 ∧ w.srv.ob = true) ∧
    (∃ sRec, TargetPushRecovery.record .integrated = some sRec ∧
      lookup "status" sRec = some (enumV w.srv.st) ∧
      lookup "phase" sRec = some (enumV w.srv.ph) ∧
      lookup "obs" sRec = some (boolV w.srv.ob)) ∧
    (∃ sDone,
      (if w.client.op = 0 then
        ((TargetPushRecovery.next (toTargetPushSnapshot w) .replay).bind
          (fun s1 => (TargetPushRecovery.next s1 .finishA).bind
            (fun s2 => TargetPushRecovery.next s2 .finishB)))
       else
        ((TargetPushRecovery.next (toTargetPushSnapshot w) .finishA).bind
          (fun s1 => TargetPushRecovery.next s1 .finishB))) = some sDone ∧
      sDone.phase = .integrated ∧ sDone.targetAdvanced = true ∧
      sDone.doneA = true ∧ sDone.doneB = true) := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  have hRevEq : w.reviewed = reviewed := jointPath_preserves_reviewed hReach
  obtain ⟨t, mode, ht, hm, hv, ha, _, _⟩ := hInv.integratedVerified hInt
  have hSiProps := hInv.siInv.2 w.srv rfl
  have hSt3 : w.srv.st = 3 := hSiProps.releasedPhase.2 (.inl hInt)
  have hOb : w.srv.ob = true := hSiProps.integratedObs hInt
  refine ⟨⟨t, mode, ht, hm, hRevEq ▸ hv, ha⟩, ⟨hSt3, hOb⟩, ?_, ?_⟩
  · rw [hSt3, hInt, hOb]
    cases hr : TargetPushRecovery.record .integrated with
    | none => exact absurd hr (by decide +kernel)
    | some sRec =>
      exact ⟨sRec, rfl,
        by simpa [hr] using (show (TargetPushRecovery.record .integrated).bind (lookup "status") = some (enumV 3) by decide +kernel),
        by simpa [hr] using (show (TargetPushRecovery.record .integrated).bind (lookup "phase") = some (enumV 3) by decide +kernel),
        by simpa [hr] using (show (TargetPushRecovery.record .integrated).bind (lookup "obs") = some (boolV true) by decide +kernel)⟩
  · by_cases hop : w.client.op = 0 <;>
    · simp only [hop, ↓reduceIte, toTargetPushSnapshot, hInt, decide_true]
      exact ⟨⟨.integrated, true, true, .received, true, true⟩, by decide +kernel, rfl, rfl, rfl, rfl⟩

private theorem non_contained_inflight_match {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {w : World Commit}
    (hTr :
      (w.clientCasExecuted = false ∧ w.externalPushLanded = true ∧ w.directConfirmObserved = true ∧
        w.predecessorSettled = true ∧ w.attemptTrace = [.observe, .applyOld, .reobserveDirect, .confirm]) ∨
      (w.clientCasExecuted = true ∧ w.externalPushLanded = true ∧ w.directConfirmObserved = false ∧
        w.predecessorSettled = true ∧ w.attemptTrace = [.observe, .applyOld, .applyNew, .confirm]) ∨
      (w.clientCasExecuted = true ∧ w.externalPushLanded = false ∧ w.directConfirmObserved = false ∧
        w.predecessorSettled = false ∧ w.attemptTrace = [.observe, .applyNew, .confirm]) ∨
      (w.clientCasExecuted = true ∧ w.externalPushLanded = false ∧ w.directConfirmObserved = false ∧
        w.predecessorSettled = true ∧
        (w.attemptTrace = [.observe, .applyNew, .applyOld, .confirm] ∨
         w.attemptTrace = [.observe, .applyNew, .confirm, .applyOld]))) :
    (w.clientCasExecuted = false ∧ w.externalPushLanded = true ∧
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
        InFlightPush.confirmedMode (InFlightPush.replay wSettled.attemptTrace) = some false) := by
  rcases hTr with ⟨hCas, hExt, hDir, hPred, hEq⟩ | ⟨hCas, hExt, hDir, hPred, hEq⟩ |
    ⟨hCas, hExt, hDir, hPred, hEq⟩ | ⟨hCas, hExt, hDir, hPred, hOr⟩
  · exact .inl ⟨hCas, hExt, hDir, hPred, hEq, by rw [hEq]; decide +kernel⟩
  · exact .inr (.inl ⟨hCas, hExt, hDir, hPred, hEq, by rw [hEq]; decide +kernel⟩)
  · exact .inr (.inr (.inr ⟨hCas, hExt, hDir, hPred, hEq, by rw [hEq]; decide +kernel,
      _, JointStep.settlePredecessorPush hCas hPred, rfl, by simp [hEq], by simp [hEq]; decide +kernel⟩))
  · exact .inr (.inr (.inl ⟨hCas, hExt, hDir, hPred, hOr,
      by rcases hOr with h1 | h2; (rw [h1]; decide +kernel); (rw [h2]; decide +kernel)⟩))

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
    exact ⟨hCas, hExt, hDir, hPred, hEq, by rw [hEq]; decide +kernel, tcb.anc_trans hv.1 (tcb.anc_trans hv.2 ha)⟩
  | fastForward _ => exact ⟨non_contained_inflight_match tcb b hTr, tcb.anc_trans hv ha⟩
  | autoMerge _ _ => exact ⟨non_contained_inflight_match tcb b hTr, tcb.anc_trans hv.2.2 ha⟩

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
