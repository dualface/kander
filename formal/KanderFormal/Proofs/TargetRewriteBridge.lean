import KanderFormal.Proofs.TargetRewriteInv
import KanderFormal.Proofs.GroupPushRecovery
import KanderFormal.Proofs.InFlightPush

/-!
Path-projected semantic bridges connecting any reachable confirmed world
(`w.srv.ph = 3`) of `TargetRewriteModel` to:
1. `GroupPushRecovery` (server record + member completion projection), and
2. `InFlightPush` (exact event projection with ZERO fabricated `.applyNew` or
   `.applyOld` events: separates normalized replay, initially contained,
   pushing direct-confirm after external fast-forward, and actual client CAS
   with honest `predecessorSettled` and 1-step `settlePredecessorPush`).
-/
namespace KanderFormal.Proofs.TargetRewriteProgress

open KanderFormal
open KanderFormal.Proofs.IntegrationClient
open KanderFormal.Proofs.IntegrationAction
open KanderFormal.Proofs.IntegrationClientGuards
open KanderFormal.Proofs.Containment
open KanderFormal.Proofs.ServerIntegration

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
every event in `w.attemptTrace` was emitted by a real transition along `hReach`
(never synthesized in `stageConfirm`, never silently appended in the theorem):
1. **Normalized patch replay (`mode = .replayed tExp`):** `w.attemptTrace = []`,
   `w.clientCasExecuted = false`, `w.externalFastForwardContained = false`,
   `w.srv.ct = true`, `tcb.replayVerified reviewed tExp`, `tcb.Anc tExp w.targetHead`.
2. **Initially contained (`mode = .contained _`):** `w.attemptTrace =
   [.applyOld, .observe, .confirm]`, `w.clientCasExecuted = false`,
   `InFlightPush.confirmedMode (InFlightPush.replay w.attemptTrace) = some true`,
   and `tcb.Anc reviewed w.targetHead`.
3. **Non-contained (`mode = .fastForward _` or `.autoMerge _ _`):** exact
   three-way split distinguishing direct-confirm after external fast-forward
   (ZERO `UpdateRef` / ZERO `.applyNew`) from actual client CAS push (settled vs
   still-in-flight predecessor with explicit 1-step `settlePredecessorPush`). -/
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
          w.clientCasExecuted = false ∧ w.externalFastForwardContained = false ∧
          w.predecessorSettled = true ∧ w.attemptTrace = [] ∧ w.srv.ct = true ∧
          tcb.replayVerified reviewed tExp ∧ tcb.Anc tExp w.targetHead
      | .contained _ =>
          w.clientCasExecuted = false ∧ w.externalFastForwardContained = false ∧
          w.predecessorSettled = true ∧
          w.attemptTrace = [.applyOld, .observe, .confirm] ∧
          InFlightPush.confirmedMode (InFlightPush.replay w.attemptTrace) = some true ∧
          tcb.Anc reviewed w.targetHead
      | .fastForward _ | .autoMerge _ _ =>
          ((w.clientCasExecuted = false ∧ w.externalFastForwardContained = true ∧
            w.predecessorSettled = true ∧
            w.attemptTrace = [.observe, .applyOld, .confirm] ∧
            InFlightPush.replay w.attemptTrace = ⟨.pushing, true, 1, false⟩ ∧
            step IG igP (IntegrationClientGuards.enc emptyIg)
              ⟨"prePushCheck", [boolV true, boolV false]⟩ =
              some (IntegrationClientGuards.enc { emptyIg with pushAction := 0 })) ∨
           (w.clientCasExecuted = true ∧ w.externalFastForwardContained = false ∧
            w.predecessorSettled = true ∧
            (w.attemptTrace = [.observe, .applyNew, .applyOld, .confirm] ∨
             w.attemptTrace = [.observe, .applyNew, .confirm, .applyOld]) ∧
            InFlightPush.confirmedMode (InFlightPush.replay w.attemptTrace) = some false) ∨
           (w.clientCasExecuted = true ∧ w.externalFastForwardContained = false ∧
            w.predecessorSettled = false ∧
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
    obtain ⟨hCt, hCas, hExt, hPred, hEq⟩ := hTr
    exact ⟨hCas, hExt, hPred, hEq, hCt, hv.1, tcb.anc_trans hv.2 ha⟩
  | contained tExp =>
    obtain ⟨hCas, hExt, hPred, hEq⟩ := hTr
    refine ⟨hCas, hExt, hPred, hEq, ?_, tcb.anc_trans hv.1 (tcb.anc_trans hv.2 ha)⟩
    rw [hEq]; decide +kernel
  | fastForward _ =>
    refine ⟨?_, tcb.anc_trans hv ha⟩
    rcases hTr with ⟨hCas, hExt, hPred, hEq⟩ | ⟨hCas, hExt, hPred, hEq⟩ | ⟨hCas, hExt, hPred, hOr⟩
    · left
      refine ⟨hCas, hExt, hPred, hEq, ?_, prePushCheck_spec igP emptyIg true false⟩
      rw [hEq]; decide +kernel
    · right; right
      refine ⟨hCas, hExt, hPred, hEq, ?_, ?_⟩
      · rw [hEq]; decide +kernel
      · let wS : World Commit := { w with predecessorSettled := true, attemptTrace := w.attemptTrace ++ [.applyOld] }
        refine ⟨wS, JointStep.settlePredecessorPush hCas hPred, rfl, by simp [wS, hEq], ?_⟩
        simp only [wS, hEq]; decide +kernel
    · right; left
      refine ⟨hCas, hExt, hPred, hOr, ?_⟩
      rcases hOr with h1 | h2
      · rw [h1]; decide +kernel
      · rw [h2]; decide +kernel
  | autoMerge _ _ =>
    refine ⟨?_, tcb.anc_trans hv.2.2 ha⟩
    rcases hTr with ⟨hCas, hExt, hPred, hEq⟩ | ⟨hCas, hExt, hPred, hEq⟩ | ⟨hCas, hExt, hPred, hOr⟩
    · left
      refine ⟨hCas, hExt, hPred, hEq, ?_, prePushCheck_spec igP emptyIg true false⟩
      rw [hEq]; decide +kernel
    · right; right
      refine ⟨hCas, hExt, hPred, hEq, ?_, ?_⟩
      · rw [hEq]; decide +kernel
      · let wS : World Commit := { w with predecessorSettled := true, attemptTrace := w.attemptTrace ++ [.applyOld] }
        refine ⟨wS, JointStep.settlePredecessorPush hCas hPred, rfl, by simp [wS, hEq], ?_⟩
        simp only [wS, hEq]; decide +kernel
    · right; left
      refine ⟨hCas, hExt, hPred, hOr, ?_⟩
      rcases hOr with h1 | h2
      · rw [h1]; decide +kernel
      · rw [h2]; decide +kernel

/-- Direct corollary for any confirmed client-CAS world whose predecessor push
command has settled (`w.predecessorSettled = true`): `InFlightPush.confirmedMode`
evaluates directly to `some false` on `w.attemptTrace` with ZERO appended events. -/
theorem settled_cas_world_confirmed_mode {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hInt : w.srv.ph = 3)
    (hCas : w.clientCasExecuted = true)
    (hSettled : w.predecessorSettled = true) :
    InFlightPush.confirmedMode (InFlightPush.replay w.attemptTrace) = some false := by
  obtain ⟨_, mode, _, _, _, _, hBr⟩ :=
    confirmed_world_matches_inflight_push tcb b reviewed t0 budget hReach hInt
  cases mode with
  | replayed _ => rw [hCas] at hBr; cases hBr.1
  | contained _ => rw [hCas] at hBr; cases hBr.1
  | fastForward _ | autoMerge _ _ =>
    rcases hBr.1 with ⟨hc, _, _, _, _, _⟩ | ⟨_, _, _, _, hCm⟩ | ⟨_, _, hp, _, _, _⟩
    · rw [hCas] at hc; cases hc
    · exact hCm
    · rw [hSettled] at hp; cases hp

end KanderFormal.Proofs.TargetRewriteProgress
