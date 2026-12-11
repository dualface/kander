import KanderFormal.Proofs.Dispatch
import KanderFormal.Proofs.DispatchSafety
import KanderFormal.Proofs.WorkflowProgress
import KanderFormal.Proofs.JointReviewReworkOps

/-!
Group D1 Part 1: pre-existing bound dispatch cleanup (`Machines.Dispatch`).

Primary theorem (`valid_dispatch_can_unbind`) takes
`Dispatch.Inv params (Dispatch.enc x)` rather than only `Reachable Dispatch.M`,
so legacy bound `failed` (`ph = 5`) and `cancelled` (`ph = 6`) states accepted
by `Dispatch.Inv` are covered non-vacuously alongside all `Reachable Dispatch.M`
phases (`prepared`, `unknown`, `accepted`, `completed`), all 3 kinds (`fix`,
`sync`, `wrapUp`), expired or unexpired deadlines, and with or without `grant`.
`reachable_dispatch_can_unbind` follows as a one-line corollary via
`Dispatch.reachable_inv`.
-/
namespace KanderFormal.Proofs.PreExistingDispatchCleanup

open KanderFormal KanderFormal.Proofs.Scalar
open KanderFormal.Proofs.WorkflowProgress

/-- Card column and dispatch state during pre-existing dispatch cleanup.
`col`: `0 = working`, `1 = review`. -/
structure CleanupState where
  col : Nat
  dp : Dispatch.Dp

/-- Unpack conformance and safety facts from `Dispatch.Inv` when a dispatch
binding is set (`x.bound = true`). -/
theorem inv_bound_facts {params : Params} {x : Dispatch.Dp}
    (hInv : Dispatch.Inv params (Dispatch.enc x)) (hBound : x.bound = true) :
    x.ph < 7 ∧ x.kd < 3 ∧ x.round ≤ params "maxRound" ∧ x.epoch ≤ params "maxEpoch" ∧
      x.ph ≠ 0 ∧ x.round ≠ 0 ∧ x.epoch ≠ 0 ∧ x.rel = false ∧ x.settled = false ∧
      Dispatch.Fenced x x.round x.epoch := by
  obtain ⟨hConf, hProps⟩ := hInv
  obtain ⟨x', hEnc, hPh, hKd, hRnd, hEp⟩ := Dispatch.shape hConf
  have hEq : x = x' := Dispatch.enc_inj hEnc
  subst hEq
  have P := hProps x rfl
  have hPhNe0 : x.ph ≠ 0 := P.boundLive hBound
  have hRndNe0 : x.round ≠ 0 := fun h0 => hPhNe0 (P.phaseRound.mpr h0)
  have hEpNe0 : x.epoch ≠ 0 := fun h0 => hRndNe0 (P.epochRound.mp h0)
  have hRel : x.rel = false := by
    cases hr : x.rel
    · rfl
    · have := (P.releasedUnbound hr).1; simp [hBound] at this
  have hSet : x.settled = false := by
    cases hs : x.settled
    · rfl
    · have := (P.settledSpec hs).2.1; simp [hBound] at this
  exact ⟨hPh, hKd, hRnd, hEp, hPhNe0, hRndNe0, hEpNe0, hRel, hSet,
    ⟨hBound, hRndNe0, hEpNe0, rfl, rfl⟩⟩

/-- Production-authorized dispatch cleanup transitions, each directly invoking
`Machines.Dispatch.dispatchMachine`. -/
inductive DispatchCleanupStep (params : Params) : CleanupState → CleanupState → Prop
  | accept (before : Bool) (dp' : Dispatch.Dp)
      (hCol : s.col < 2)
      (hStep : step Dispatch.M params (Dispatch.enc s.dp)
        ⟨"accept", [natV s.dp.round, natV s.dp.epoch, boolV true, boolV true, boolV before]⟩ =
        some (Dispatch.enc dp')) :
      DispatchCleanupStep params s ⟨0, dp'⟩
  | completeToReview (dp' : Dispatch.Dp)
      (hStep : step Dispatch.M params (Dispatch.enc s.dp)
        ⟨"complete", [natV s.dp.round, natV s.dp.epoch, boolV true, boolV true, boolV false,
          boolV true, boolV true, boolV true, boolV false, enumV s.col]⟩ =
        some (Dispatch.enc dp')) :
      DispatchCleanupStep params s ⟨1, dp'⟩
  | settle (dp' : Dispatch.Dp)
      (hStep : step Dispatch.M params (Dispatch.enc s.dp)
        ⟨"settle", [natV s.dp.round, natV s.dp.epoch, boolV true, enumV s.col, boolV true]⟩ =
        some (Dispatch.enc dp')) :
      DispatchCleanupStep params s ⟨s.col, dp'⟩
  | endRelease (decided toFailed : Bool) (dp' : Dispatch.Dp)
      (hCol : s.col < 2)
      (hStep : step Dispatch.M params (Dispatch.enc s.dp)
        ⟨"end", [natV s.dp.round, natV s.dp.epoch, boolV true, boolV true, boolV true,
          boolV decided, boolV toFailed]⟩ =
        some (Dispatch.enc dp')) :
      DispatchCleanupStep params s ⟨s.col, dp'⟩
  | cancelTerminate (dp' : Dispatch.Dp)
      (hCol : s.col < 2)
      (hStep : step Dispatch.M params (Dispatch.enc s.dp)
        ⟨"cancel", [boolV true, boolV true, boolV true]⟩ =
        some (Dispatch.enc dp')) :
      DispatchCleanupStep params s ⟨s.col, dp'⟩
  | terminateSettle (dp' : Dispatch.Dp)
      (hCol : s.col < 2)
      (hStep : step Dispatch.M params (Dispatch.enc s.dp)
        ⟨"terminateSettle", [boolV true, boolV true, boolV true]⟩ =
        some (Dispatch.enc dp')) :
      DispatchCleanupStep params s ⟨s.col, dp'⟩
  | prepareNext (kd : Nat) (dp' : Dispatch.Dp)
      (hCol : s.col < 2)
      (hStep : step Dispatch.M params (Dispatch.enc s.dp)
        ⟨"prepare", [enumV kd, enumV s.col, boolV true, boolV true]⟩ =
        some (Dispatch.enc dp')) :
      DispatchCleanupStep params s ⟨s.col, dp'⟩

theorem cleanupStep_preserves_inv {params : Params} {s t : CleanupState}
    (hInv : Dispatch.Inv params (Dispatch.enc s.dp)) (hCol : s.col < 2)
    (hStep : DispatchCleanupStep params s t) :
    Dispatch.Inv params (Dispatch.enc t.dp) ∧ t.col < 2 := by
  cases hStep with
  | accept _ _ _ hs => exact ⟨Dispatch.step_inv params _ _ _ hInv hs, by simp⟩
  | completeToReview _ hs => exact ⟨Dispatch.step_inv params _ _ _ hInv hs, by simp⟩
  | settle _ hs => exact ⟨Dispatch.step_inv params _ _ _ hInv hs, hCol⟩
  | endRelease _ _ _ _ hs => exact ⟨Dispatch.step_inv params _ _ _ hInv hs, hCol⟩
  | cancelTerminate _ _ hs => exact ⟨Dispatch.step_inv params _ _ _ hInv hs, hCol⟩
  | terminateSettle _ _ hs => exact ⟨Dispatch.step_inv params _ _ _ hInv hs, hCol⟩
  | prepareNext _ _ _ hs => exact ⟨Dispatch.step_inv params _ _ _ hInv hs, hCol⟩

theorem cleanupPath_preserves_inv {params : Params} {s t : CleanupState}
    (hInv : Dispatch.Inv params (Dispatch.enc s.dp)) (hCol : s.col < 2)
    (hPath : Path (DispatchCleanupStep params) s t) :
    Dispatch.Inv params (Dispatch.enc t.dp) ∧ t.col < 2 := by
  induction hPath with
  | nil => exact ⟨hInv, hCol⟩
  | cons e _ ih =>
    obtain ⟨hInv', hCol'⟩ := cleanupStep_preserves_inv hInv hCol e
    exact ih hInv' hCol'

/-- Any bound pending round (`prepared` or `unknown`), regardless of kind
(`fix`/`sync`/`wrapUp`), deadline expiry (`before`), `grant`, or column,
unbinds in one `end` step without needing a user decision. -/
theorem pending_end_release {params : Params} {x : Dispatch.Dp} {col : Nat}
    (hInv : Dispatch.Inv params (Dispatch.enc x)) (hCol : col < 2)
    (hBound : x.bound = true) (hPend : Dispatch.Pend x) (toFailed : Bool) :
    let y : Dispatch.Dp :=
      ⟨x.round, x.epoch, false, if toFailed = true then 5 else 6, x.kd, true, x.racc, x.rcmp, x.grant, x.settled⟩
    DispatchCleanupStep params ⟨col, x⟩ ⟨col, y⟩ ∧
      y.bound = false ∧ y.rel = true ∧ Dispatch.Inv params (Dispatch.enc y) := by
  obtain ⟨_, _, hRnd, hEp, _, _, _, hRel, _, hFenc⟩ := inv_bound_facts hInv hBound
  have hNe4 : x.ph ≠ 4 := by unfold Dispatch.Pend at hPend; omega
  have hNe3 : x.ph ≠ 3 := by unfold Dispatch.Pend at hPend; omega
  have hNotLeg : ¬Dispatch.Leg x := by unfold Dispatch.Pend at hPend; unfold Dispatch.Leg; omega
  have hStep : step Dispatch.M params (Dispatch.enc x)
      ⟨"end", [natV x.round, natV x.epoch, boolV true, boolV true, boolV true,
        boolV false, boolV toFailed]⟩ =
      some (Dispatch.enc ⟨x.round, x.epoch, false, if toFailed = true then 5 else 6,
        x.kd, true, x.racc, x.rcmp, x.grant, x.settled⟩) := by
    rw [Dispatch.step_end, ite_eq_left_iff]
    intro h
    exact absurd ⟨hRnd, hEp, rfl, hFenc, hNe4, hRel, rfl, rfl, Or.inl hNe3, Or.inl hNotLeg⟩ h
  have hClean : DispatchCleanupStep params ⟨col, x⟩
      ⟨col, ⟨x.round, x.epoch, false, if toFailed = true then 5 else 6,
        x.kd, true, x.racc, x.rcmp, x.grant, x.settled⟩⟩ :=
    .endRelease false toFailed _ hCol hStep
  exact ⟨hClean, rfl, rfl, Dispatch.step_inv params _ _ _ hInv hStep⟩

/-- An unexpired non-wrap-up pending round (`fix` or `sync`, `before = true`)
also has the full completion path `accept → complete(toDone=false) → settle`
landing in `review` (`col = 1`) with `bound = false, settled = true`. -/
theorem pending_before_nonwrap_complete_settle {params : Params} {x : Dispatch.Dp} {col : Nat}
    (hInv : Dispatch.Inv params (Dispatch.enc x)) (hCol : col < 2)
    (hBound : x.bound = true) (hPend : Dispatch.Pend x) (hNonWrap : x.kd ≠ 2) :
    let x1 : Dispatch.Dp := { x with ph := 3, racc := true }
    let x2 : Dispatch.Dp := { x1 with ph := 4, rcmp := true }
    let x3 : Dispatch.Dp := { x2 with bound := false, settled := true }
    Path (DispatchCleanupStep params) ⟨col, x⟩ ⟨1, x3⟩ ∧
      x3.bound = false ∧ x3.settled = true ∧ x3.ph = 4 ∧ x3.rcmp = true ∧
      Dispatch.Inv params (Dispatch.enc x3) := by
  obtain ⟨_, _, hRnd, hEp, _, hRnd0, hEp0, _, hSet, hFenc⟩ := inv_bound_facts hInv hBound
  let x1 : Dispatch.Dp := { x with ph := 3, racc := true }
  let x2 : Dispatch.Dp := { x1 with ph := 4, rcmp := true }
  let x3 : Dispatch.Dp := { x2 with bound := false, settled := true }
  have hAcc : step Dispatch.M params (Dispatch.enc x)
      ⟨"accept", [natV x.round, natV x.epoch, boolV true, boolV true, boolV true]⟩ =
      some (Dispatch.enc x1) := by
    rw [Dispatch.step_accept]
    have hCond : x.round ≤ params "maxRound" ∧ x.epoch ≤ params "maxEpoch" ∧
        Dispatch.Fenced x x.round x.epoch ∧ true = true ∧ true = true ∧
        (x.ph = 3 ∨ x.ph = 4 ∨ Dispatch.Pend x ∧ true = true) :=
      ⟨hRnd, hEp, hFenc, rfl, rfl, Or.inr (Or.inr ⟨hPend, rfl⟩)⟩
    split
    · simp [x1]
    · exact absurd hCond ‹_›
  have hCmp : step Dispatch.M params (Dispatch.enc x1)
      ⟨"complete", [natV x1.round, natV x1.epoch, boolV true, boolV true, boolV false,
        boolV true, boolV true, boolV true, boolV false, enumV 0]⟩ =
      some (Dispatch.enc x2) := by
    rw [Dispatch.step_complete, ite_eq_left_iff]
    intro h
    have hDec : decide (x1.kd = 2) = false := decide_eq_false hNonWrap
    exact absurd ⟨hRnd, hEp, by omega, ⟨hBound, hRnd0, hEp0, rfl, rfl⟩, rfl, rfl,
      hDec, rfl, rfl, rfl, Or.inr ⟨rfl, rfl⟩⟩ h
  have hSettle : step Dispatch.M params (Dispatch.enc x2)
      ⟨"settle", [natV x2.round, natV x2.epoch, boolV true, enumV 1, boolV true]⟩ =
      some (Dispatch.enc x3) := by
    rw [Dispatch.step_settle, ite_eq_left_iff]
    intro h
    exact absurd ⟨hRnd, hEp, by omega, rfl, ⟨hBound, hRnd0, hEp0, rfl, rfl⟩, rfl, hSet, by omega, rfl⟩ h
  have hPath : Path (DispatchCleanupStep params) ⟨col, x⟩ ⟨1, x3⟩ :=
    .cons (.accept true x1 hCol hAcc)
      (.cons (.completeToReview x2 hCmp)
        (.cons (.settle x3 hSettle) (.nil _)))
  exact ⟨hPath, rfl, rfl, rfl, rfl, (cleanupPath_preserves_inv hInv hCol hPath).1⟩

/-- Direct Wave-0 reuse: an unexpired `prepared` (`ph = 1`, `kd = 0`) or already
`accepted` (`ph = 3`, `kd = 0`) fix round satisfying `Dispatch.Inv` already
satisfies `JointReviewReworkOps.FixDispatchAvailable` without re-preparing. -/
theorem prepared_or_accepted_fix_reuses_wave0 {params : Params} {x : Dispatch.Dp}
    {facts : JointReviewProgress.DispatchAcceptFacts} {memberCycle : String} {col : Nat}
    (hInv : Dispatch.Inv params (Dispatch.enc x)) (hBound : x.bound = true)
    (hFix : x.kd = 0) (hRec : facts.recordMatches = true)
    (hMode : (x.ph = 1 ∧ facts.dispatchCycle = memberCycle ∧ facts.beforeDeadline = true) ∨ x.ph = 3) :
    JointReviewReworkOps.FixDispatchAvailable params x facts memberCycle col := by
  obtain ⟨_, _, hRnd, hEp, _, hRnd0, hEp0, _, _, _⟩ := inv_bound_facts hInv hBound
  rcases hMode with ⟨h1, hCyc, hBef⟩ | h3
  · exact Or.inr (Or.inl ⟨hBound, h1, hFix, by omega, by omega, hRnd, hEp, hRec, hCyc, hBef⟩)
  · exact Or.inr (Or.inr ⟨hBound, h3, hFix, by omega, by omega, hRnd, hEp, hRec⟩)

/-- Path A for an accepted non-wrap-up (`fix`/`sync`) round in `working`:
`complete(toDone=false) → settle` unbinds into `review` (`col = 1`). -/
theorem accepted_nonwrap_working_complete_settle {params : Params} {x : Dispatch.Dp}
    (hInv : Dispatch.Inv params (Dispatch.enc x))
    (hBound : x.bound = true) (hAcc : x.ph = 3) (hNonWrap : x.kd ≠ 2) :
    let x1 : Dispatch.Dp := { x with ph := 4, rcmp := true }
    let x2 : Dispatch.Dp := { x1 with bound := false, settled := true }
    Path (DispatchCleanupStep params) ⟨0, x⟩ ⟨1, x2⟩ ∧
      x2.bound = false ∧ x2.settled = true ∧ x2.ph = 4 ∧ x2.rcmp = true ∧
      Dispatch.Inv params (Dispatch.enc x2) := by
  obtain ⟨_, _, hRnd, hEp, _, hRnd0, hEp0, _, hSet, hFenc⟩ := inv_bound_facts hInv hBound
  let x1 : Dispatch.Dp := { x with ph := 4, rcmp := true }
  let x2 : Dispatch.Dp := { x1 with bound := false, settled := true }
  have hCmp : step Dispatch.M params (Dispatch.enc x)
      ⟨"complete", [natV x.round, natV x.epoch, boolV true, boolV true, boolV false,
        boolV true, boolV true, boolV true, boolV false, enumV 0]⟩ =
      some (Dispatch.enc x1) := by
    rw [Dispatch.step_complete, ite_eq_left_iff]
    intro h
    have hDec : decide (x.kd = 2) = false := decide_eq_false hNonWrap
    exact absurd ⟨hRnd, hEp, by omega, hFenc, rfl, rfl, hDec, rfl, rfl, rfl, Or.inr ⟨hAcc, rfl⟩⟩ h
  have hSettle : step Dispatch.M params (Dispatch.enc x1)
      ⟨"settle", [natV x1.round, natV x1.epoch, boolV true, enumV 1, boolV true]⟩ =
      some (Dispatch.enc x2) := by
    rw [Dispatch.step_settle, ite_eq_left_iff]
    intro h
    exact absurd ⟨hRnd, hEp, by omega, rfl, ⟨hBound, hRnd0, hEp0, rfl, rfl⟩, rfl, hSet, by omega, rfl⟩ h
  have hPath : Path (DispatchCleanupStep params) ⟨0, x⟩ ⟨1, x2⟩ :=
    .cons (.completeToReview x1 hCmp) (.cons (.settle x2 hSettle) (.nil _))
  exact ⟨hPath, rfl, rfl, rfl, rfl, (cleanupPath_preserves_inv hInv (by simp) hPath).1⟩

/-- Path B for any accepted round (including `wrapUp`, with or without `grant`,
in `working` or `review`): an authorized decision (`decided = true`) releases
the binding in one `end` step. -/
theorem accepted_any_end_release {params : Params} {x : Dispatch.Dp} {col : Nat}
    (hInv : Dispatch.Inv params (Dispatch.enc x)) (hCol : col < 2)
    (hBound : x.bound = true) (hAcc : x.ph = 3) (toFailed : Bool) :
    let y : Dispatch.Dp :=
      ⟨x.round, x.epoch, false, if toFailed = true then 5 else 6, x.kd, true, x.racc, x.rcmp, x.grant, x.settled⟩
    DispatchCleanupStep params ⟨col, x⟩ ⟨col, y⟩ ∧
      y.bound = false ∧ y.rel = true ∧ Dispatch.Inv params (Dispatch.enc y) := by
  obtain ⟨_, _, hRnd, hEp, _, _, _, hRel, _, hFenc⟩ := inv_bound_facts hInv hBound
  have hStep : step Dispatch.M params (Dispatch.enc x)
      ⟨"end", [natV x.round, natV x.epoch, boolV true, boolV true, boolV true,
        boolV true, boolV toFailed]⟩ =
      some (Dispatch.enc ⟨x.round, x.epoch, false, if toFailed = true then 5 else 6,
        x.kd, true, x.racc, x.rcmp, x.grant, x.settled⟩) := by
    rw [Dispatch.step_end, ite_eq_left_iff]
    intro h
    have hNotLeg : ¬Dispatch.Leg x := by unfold Dispatch.Leg; omega
    exact absurd ⟨hRnd, hEp, rfl, hFenc, by omega, hRel, rfl, rfl, Or.inr rfl, Or.inl hNotLeg⟩ h
  exact ⟨.endRelease true toFailed _ hCol hStep, rfl, rfl, Dispatch.step_inv params _ _ _ hInv hStep⟩

/-- A bound completed round (`ph = 4`) settles in one `settle` step, clearing
`bound` while keeping `ph = 4` and `rcmp = true`. -/
theorem completed_settle_unbind {params : Params} {x : Dispatch.Dp} {col : Nat}
    (hInv : Dispatch.Inv params (Dispatch.enc x)) (hCol : col < 2)
    (hBound : x.bound = true) (hCmp : x.ph = 4) :
    let y : Dispatch.Dp := { x with bound := false, settled := true }
    DispatchCleanupStep params ⟨col, x⟩ ⟨col, y⟩ ∧
      y.bound = false ∧ y.settled = true ∧ y.ph = 4 ∧ y.rcmp = true ∧
      Dispatch.Inv params (Dispatch.enc y) := by
  obtain ⟨_, _, hRnd, hEp, _, _, _, _, hSet, hFenc⟩ := inv_bound_facts hInv hBound
  have hRcmp : x.rcmp = true := ((hInv.2 x rfl).completedReceipts hCmp).2
  have hStep : step Dispatch.M params (Dispatch.enc x)
      ⟨"settle", [natV x.round, natV x.epoch, boolV true, enumV col, boolV true]⟩ =
      some (Dispatch.enc { x with bound := false, settled := true }) := by
    rw [Dispatch.step_settle, ite_eq_left_iff]
    intro h
    exact absurd ⟨hRnd, hEp, by omega, rfl, hFenc, hCmp, hSet, by omega, rfl⟩ h
  exact ⟨.settle _ hStep, rfl, rfl, hCmp, hRcmp, Dispatch.step_inv params _ _ _ hInv hStep⟩

/-- A legacy bound `failed` (`ph = 5`) or `cancelled` (`ph = 6`) round
satisfying `Dispatch.Inv` releases its binding in one `end` step with
`decided = true` and `toFailed = decide (x.ph = 5)`, preserving its terminal
phase. -/
theorem legacy_bound_end_release {params : Params} {x : Dispatch.Dp} {col : Nat}
    (hInv : Dispatch.Inv params (Dispatch.enc x)) (hCol : col < 2)
    (hBound : x.bound = true) (hLeg : Dispatch.Leg x) :
    let y : Dispatch.Dp :=
      ⟨x.round, x.epoch, false, x.ph, x.kd, true, x.racc, x.rcmp, x.grant, x.settled⟩
    DispatchCleanupStep params ⟨col, x⟩ ⟨col, y⟩ ∧
      y.bound = false ∧ y.rel = true ∧ y.ph = x.ph ∧ Dispatch.Inv params (Dispatch.enc y) := by
  obtain ⟨_, _, hRnd, hEp, _, _, _, hRel, _, hFenc⟩ := inv_bound_facts hInv hBound
  have hPhEq : (if decide (x.ph = 5) = true then 5 else 6) = x.ph := by
    unfold Dispatch.Leg at hLeg
    rcases hLeg with h5 | h6
    · simp [h5]
    · simp [h6]
  have hStep : step Dispatch.M params (Dispatch.enc x)
      ⟨"end", [natV x.round, natV x.epoch, boolV true, boolV true, boolV true,
        boolV true, boolV (decide (x.ph = 5))]⟩ =
      some (Dispatch.enc ⟨x.round, x.epoch, false, x.ph, x.kd, true, x.racc, x.rcmp, x.grant, x.settled⟩) := by
    rw [Dispatch.step_end, hPhEq, ite_eq_left_iff]
    intro h
    unfold Dispatch.Leg at hLeg
    have hIff : x.ph = 5 ↔ decide (x.ph = 5) = true := by simp
    exact absurd ⟨hRnd, hEp, rfl, hFenc, by omega, hRel, rfl, rfl, Or.inr rfl,
      Or.inr ⟨rfl, hIff⟩⟩ h
  exact ⟨.endRelease true (decide (x.ph = 5)) _ hCol hStep, rfl, rfl, rfl,
    Dispatch.step_inv params _ _ _ hInv hStep⟩

/-- Primary D1 cleanup theorem under `Dispatch.Inv`: from ANY state satisfying
`Dispatch.Inv` — covering unbound plus all 6 bound phases (`prepared`,
`unknown`, `accepted`, `completed`, and legacy bound `failed`/`cancelled`), all
3 kinds (`fix`/`sync`/`wrapUp`), expired or unexpired deadlines (`before`),
with or without `grant`, in `working` or `review` — a finite sequence of real
`Machines.Dispatch` transitions cleanly unbinds the card while preserving
`Dispatch.Inv` and recording settlement (`ph = 4`) or release (`ph ≠ 4`). -/
theorem valid_dispatch_can_unbind {params : Params} {x : Dispatch.Dp} {col : Nat}
    (hInv : Dispatch.Inv params (Dispatch.enc x)) (hCol : col < 2) :
    ∃ s', Path (DispatchCleanupStep params) ⟨col, x⟩ s' ∧
      s'.col < 2 ∧ s'.dp.bound = false ∧ Dispatch.Inv params (Dispatch.enc s'.dp) ∧
      s'.dp.round = x.round ∧
      (x.bound = true →
        (x.ph = 4 → s'.dp.settled = true ∧ s'.dp.ph = 4 ∧ s'.dp.rcmp = true) ∧
        (x.ph ≠ 4 → s'.dp.rel = true)) ∧
      (x.bound = false → s' = ⟨col, x⟩) ∧
      (x.bound = true → DispatchCleanupStep params ⟨col, x⟩ s') := by
  cases hB : x.bound with
  | false =>
    exact ⟨⟨col, x⟩, .nil _, hCol, hB, hInv, rfl, (fun h => by simp at h), (fun _ => rfl), (fun h => by cases h)⟩
  | true =>
    obtain ⟨hPhLt, _, _, _, hPhNe0, _, _, _, _, _⟩ := inv_bound_facts hInv hB
    have hPhCases : x.ph = 1 ∨ x.ph = 2 ∨ x.ph = 3 ∨ x.ph = 4 ∨ x.ph = 5 ∨ x.ph = 6 := by omega
    rcases hPhCases with h1 | h2 | h3 | h4 | h5 | h6
    · obtain ⟨hS, hU, hR, hI⟩ := pending_end_release hInv hCol hB (Or.inl h1) true
      exact ⟨_, .cons hS (.nil _), hCol, hU, hI, rfl, (fun _ => ⟨fun h => by omega, fun _ => hR⟩), (fun h => by cases h), (fun _ => hS)⟩
    · obtain ⟨hS, hU, hR, hI⟩ := pending_end_release hInv hCol hB (Or.inr h2) true
      exact ⟨_, .cons hS (.nil _), hCol, hU, hI, rfl, (fun _ => ⟨fun h => by omega, fun _ => hR⟩), (fun h => by cases h), (fun _ => hS)⟩
    · obtain ⟨hS, hU, hR, hI⟩ := accepted_any_end_release hInv hCol hB h3 true
      exact ⟨_, .cons hS (.nil _), hCol, hU, hI, rfl, (fun _ => ⟨fun h => by omega, fun _ => hR⟩), (fun h => by cases h), (fun _ => hS)⟩
    · obtain ⟨hS, hU, hSet, hPh4, hRc, hI⟩ := completed_settle_unbind hInv hCol hB h4
      exact ⟨_, .cons hS (.nil _), hCol, hU, hI, rfl, (fun _ => ⟨fun _ => ⟨hSet, hPh4, hRc⟩, fun h => absurd h4 h⟩), (fun h => by cases h), (fun _ => hS)⟩
    · obtain ⟨hS, hU, hR, _, hI⟩ := legacy_bound_end_release hInv hCol hB (Or.inl h5)
      exact ⟨_, .cons hS (.nil _), hCol, hU, hI, rfl, (fun _ => ⟨fun h => by omega, fun _ => hR⟩), (fun h => by cases h), (fun _ => hS)⟩
    · obtain ⟨hS, hU, hR, _, hI⟩ := legacy_bound_end_release hInv hCol hB (Or.inr h6)
      exact ⟨_, .cons hS (.nil _), hCol, hU, hI, rfl, (fun _ => ⟨fun h => by omega, fun _ => hR⟩), (fun h => by cases h), (fun _ => hS)⟩

/-- One-line corollary for every reachable state of `Machines.Dispatch`. -/
theorem reachable_dispatch_can_unbind {params : Params} {x : Dispatch.Dp} {col : Nat}
    (hReach : Reachable Dispatch.M params (Dispatch.enc x)) (hCol : col < 2) :
    ∃ s', Path (DispatchCleanupStep params) ⟨col, x⟩ s' ∧
      s'.col < 2 ∧ s'.dp.bound = false ∧ Dispatch.Inv params (Dispatch.enc s'.dp) ∧
      s'.dp.round = x.round ∧
      (x.bound = true →
        (x.ph = 4 → s'.dp.settled = true ∧ s'.dp.ph = 4 ∧ s'.dp.rcmp = true) ∧
        (x.ph ≠ 4 → s'.dp.rel = true)) ∧
      (x.bound = false → s' = ⟨col, x⟩) ∧
      (x.bound = true → DispatchCleanupStep params ⟨col, x⟩ s') :=
  valid_dispatch_can_unbind (Dispatch.reachable_inv hReach) hCol

/-- Cancellation termination exit (`Goal.cancel`): any `Dispatch.Inv`-valid
bound round terminates cleanly — `completed` (`ph = 4`) via `terminateSettle`,
and all other bound phases (`prepared`/`unknown`/`accepted`/legacy
`failed`/`cancelled`) via `cancel` — without losing the user's cancel intent. -/
theorem valid_dispatch_cancel_exit {params : Params} {x : Dispatch.Dp} {col : Nat}
    (hInv : Dispatch.Inv params (Dispatch.enc x)) (hCol : col < 2) (hBound : x.bound = true) :
    ∃ s', DispatchCleanupStep params ⟨col, x⟩ s' ∧
      Dispatch.Inv params (Dispatch.enc s'.dp) ∧
      ((x.ph = 4 ∧ s'.dp.bound = false ∧ s'.dp.settled = true) ∨
       (x.ph ≠ 4 ∧ Dispatch.Leg s'.dp)) := by
  obtain ⟨hPhLt, _, _, _, hPhNe0, _, _, _, _, _⟩ := inv_bound_facts hInv hBound
  by_cases h4 : x.ph = 4
  · have hStep : step Dispatch.M params (Dispatch.enc x)
        ⟨"terminateSettle", [boolV true, boolV true, boolV true]⟩ =
        some (Dispatch.enc { x with bound := false, settled := true }) := by
      rw [Dispatch.step_terminateSettle, ite_eq_left_iff]
      intro h; exact absurd ⟨hBound, rfl, rfl, rfl, h4⟩ h
    exact ⟨⟨col, { x with bound := false, settled := true }⟩,
      .terminateSettle _ hCol hStep,
      Dispatch.step_inv params _ _ _ hInv hStep,
      Or.inl ⟨h4, rfl, rfl⟩⟩
  · have hOpenOrLeg : Dispatch.Open x ∨ Dispatch.Leg x := by
      unfold Dispatch.Open Dispatch.Leg; omega
    have hStep : step Dispatch.M params (Dispatch.enc x)
        ⟨"cancel", [boolV true, boolV true, boolV true]⟩ =
        some (Dispatch.enc { x with ph := if Dispatch.Open x then 6 else x.ph }) := by
      rw [Dispatch.step_cancel, ite_eq_left_iff]
      intro h; exact absurd ⟨hBound, rfl, rfl, rfl, hOpenOrLeg⟩ h
    have hLegOut : Dispatch.Leg { x with ph := if Dispatch.Open x then 6 else x.ph } := by
      unfold Dispatch.Leg
      split
      · exact Or.inr rfl
      · rename_i hNotOpen
        exact hOpenOrLeg.resolve_left hNotOpen
    exact ⟨⟨col, { x with ph := if Dispatch.Open x then 6 else x.ph }⟩,
      .cancelTerminate _ hCol hStep,
      Dispatch.step_inv params _ _ _ hInv hStep,
      Or.inr ⟨h4, hLegOut⟩⟩

/-- Once `valid_dispatch_can_unbind` clears `bound`, the card satisfies
`JointReviewReworkOps.FixDispatchAvailable` (with counter room for a fresh fix
round) and can enter multi-batch rework without bypassing dispatch fences. -/
theorem unbound_satisfies_fixDispatchAvailable {params : Params} {dp : Dispatch.Dp}
    {facts : JointReviewProgress.DispatchAcceptFacts} {memberCycle : String} {col : Nat}
    (hCol : col < 2) (hUnbound : dp.bound = false)
    (hRoomR : dp.round + 1 ≤ params "maxRound") (hRoomE : 1 ≤ params "maxEpoch") :
    JointReviewReworkOps.FixDispatchAvailable params dp facts memberCycle col := by
  exact Or.inl ⟨hCol, Or.inl hUnbound, hRoomR, by simp [hUnbound, hRoomE]⟩

/-! ### Non-vacuous concrete witnesses for `Dispatch.Inv` and `Reachable Dispatch.M` -/

/-- Helper to establish `Dispatch.Inv` on a concrete `Dispatch.Dp`. -/
theorem mk_dispatch_inv {params : Params} {x : Dispatch.Dp}
    (hPh : x.ph < 7) (hKd : x.kd < 3)
    (hRnd : x.round ≤ params "maxRound") (hEp : x.epoch ≤ params "maxEpoch")
    (hP : Dispatch.Props x) :
    Dispatch.Inv params (Dispatch.enc x) := by
  refine ⟨⟨rfl, ?_⟩, fun y hy => (Dispatch.enc_inj hy) ▸ hP⟩
  intro fn v hL
  simp only [Dispatch.enc, lookup] at hL
  by_cases h1 : fn = "round"
  · subst h1; simp at hL; subst hL; exact ⟨_, Dispatch.ty_round, by simp [Ty.conforms, STy.conforms, natV, hRnd]⟩
  simp only [h1, ite_false] at hL
  by_cases h2 : fn = "epoch"
  · subst h2; simp at hL; subst hL; exact ⟨_, Dispatch.ty_epoch, by simp [Ty.conforms, STy.conforms, natV, hEp]⟩
  simp only [h2, ite_false] at hL
  by_cases h3 : fn = "bound"
  · subst h3; simp at hL; subst hL; exact ⟨_, Dispatch.ty_bound, by simp [Ty.conforms, STy.conforms, boolV]⟩
  simp only [h3, ite_false] at hL
  by_cases h4 : fn = "phase"
  · subst h4; simp at hL; subst hL
    exact ⟨_, Dispatch.ty_phase, by simp [Ty.conforms, STy.conforms, Dispatch.size_phase, enumV, hPh]⟩
  simp only [h4, ite_false] at hL
  by_cases h5 : fn = "kind"
  · subst h5; simp at hL; subst hL
    exact ⟨_, Dispatch.ty_kind, by simp [Ty.conforms, STy.conforms, Dispatch.size_kind, enumV, hKd]⟩
  simp only [h5, ite_false] at hL
  by_cases h6 : fn = "released"
  · subst h6; simp at hL; subst hL; exact ⟨_, Dispatch.ty_released, by simp [Ty.conforms, STy.conforms, boolV]⟩
  simp only [h6, ite_false] at hL
  by_cases h7 : fn = "acceptedReceipt"
  · subst h7; simp at hL; subst hL; exact ⟨_, Dispatch.ty_acceptedReceipt, by simp [Ty.conforms, STy.conforms, boolV]⟩
  simp only [h7, ite_false] at hL
  by_cases h8 : fn = "completedReceipt"
  · subst h8; simp at hL; subst hL; exact ⟨_, Dispatch.ty_completedReceipt, by simp [Ty.conforms, STy.conforms, boolV]⟩
  simp only [h8, ite_false] at hL
  by_cases h9 : fn = "grant"
  · subst h9; simp at hL; subst hL; exact ⟨_, Dispatch.ty_grant, by simp [Ty.conforms, STy.conforms, boolV]⟩
  simp only [h9, ite_false] at hL
  by_cases h10 : fn = "settled"
  · subst h10; simp at hL; subst hL; exact ⟨_, Dispatch.ty_settled, by simp [Ty.conforms, STy.conforms, boolV]⟩
  simp [h10] at hL

/-- Non-vacuous concrete witness: a legacy bound `failed` (`bound = true, ph = 5,
rel = false`) dispatch satisfies `Dispatch.Inv` (even though `Reachable Dispatch.M`
cannot construct it) and cleanly unbinds via `endRelease` preserving `ph = 5`. -/
theorem witness_legacy_bound_failed_unbinds :
    let params : Params := fun _ => 4
    let x : Dispatch.Dp := ⟨1, 1, true, 5, 0, false, true, false, false, false⟩
    Dispatch.Inv params (Dispatch.enc x) ∧
      ∃ s', Path (DispatchCleanupStep params) ⟨1, x⟩ s' ∧
        s'.dp.bound = false ∧ s'.dp.rel = true ∧ s'.dp.ph = 5 := by
  let params : Params := fun _ => 4
  let x : Dispatch.Dp := ⟨1, 1, true, 5, 0, false, true, false, false, false⟩
  have hInv : Dispatch.Inv params (Dispatch.enc x) :=
    mk_dispatch_inv (by decide) (by decide) (by decide) (by decide)
      ⟨by simp [x], by simp [x], by simp [x], by simp [x], by simp [x],
        by simp [x], by simp [x], by simp [x], by simp [x], by simp [x], by simp [x]⟩
  obtain ⟨hS, hU, hR, hPh, _⟩ := legacy_bound_end_release hInv (col := 1) (by omega) rfl (Or.inl rfl)
  exact ⟨hInv, _, .cons hS (.nil _), hU, hR, hPh⟩

/-- Non-vacuous concrete witness: a legacy bound `cancelled` (`bound = true,
ph = 6, rel = false`) dispatch satisfies `Dispatch.Inv` and cleanly unbinds via
`endRelease` preserving `ph = 6`. -/
theorem witness_legacy_bound_cancelled_unbinds :
    let params : Params := fun _ => 4
    let x : Dispatch.Dp := ⟨2, 1, true, 6, 1, false, false, false, false, false⟩
    Dispatch.Inv params (Dispatch.enc x) ∧
      ∃ s', Path (DispatchCleanupStep params) ⟨0, x⟩ s' ∧
        s'.dp.bound = false ∧ s'.dp.rel = true ∧ s'.dp.ph = 6 := by
  let params : Params := fun _ => 4
  let x : Dispatch.Dp := ⟨2, 1, true, 6, 1, false, false, false, false, false⟩
  have hInv : Dispatch.Inv params (Dispatch.enc x) :=
    mk_dispatch_inv (by decide) (by decide) (by decide) (by decide)
      ⟨by simp [x], by simp [x], by simp [x], by simp [x], by simp [x],
        by simp [x], by simp [x], by simp [x], by simp [x], by simp [x], by simp [x]⟩
  obtain ⟨hS, hU, hR, hPh, _⟩ := legacy_bound_end_release hInv (col := 0) (by omega) rfl (Or.inr rfl)
  exact ⟨hInv, _, .cons hS (.nil _), hU, hR, hPh⟩

/-- Non-vacuous concrete witnesses for all four reachable bound phases
(`prepared` including `wrapUp` + `grant`, `unknown`, `accepted`, `completed`)
explicitly constructed from `initial Dispatch.M params` via `Reachable`, each
cleanly unbinding through `reachable_dispatch_can_unbind`. -/
theorem witness_reachable_four_phases_unbind :
    let params : Params := fun _ => 4
    let xPrep : Dispatch.Dp := ⟨1, 1, true, 1, 0, false, false, false, false, false⟩
    let xUnk : Dispatch.Dp := ⟨1, 1, true, 2, 0, false, false, false, false, false⟩
    let xAcc : Dispatch.Dp := ⟨1, 1, true, 3, 0, false, true, false, false, false⟩
    let xCmp : Dispatch.Dp := ⟨1, 1, true, 4, 0, false, true, true, false, false⟩
    let xWrapGrant : Dispatch.Dp := ⟨1, 2, true, 1, 2, false, false, false, true, false⟩
    Reachable Dispatch.M params (Dispatch.enc xPrep) ∧
    Reachable Dispatch.M params (Dispatch.enc xUnk) ∧
    Reachable Dispatch.M params (Dispatch.enc xAcc) ∧
    Reachable Dispatch.M params (Dispatch.enc xCmp) ∧
    Reachable Dispatch.M params (Dispatch.enc xWrapGrant) ∧
    (∀ x ∈ [xPrep, xUnk, xAcc, xCmp, xWrapGrant],
      ∃ s', Path (DispatchCleanupStep params) ⟨1, x⟩ s' ∧ s'.dp.bound = false) := by
  let params : Params := fun _ => 4
  let x0 : Dispatch.Dp := ⟨0, 0, false, 0, 0, false, false, false, false, false⟩
  let xPrep : Dispatch.Dp := ⟨1, 1, true, 1, 0, false, false, false, false, false⟩
  let xUnk : Dispatch.Dp := ⟨1, 1, true, 2, 0, false, false, false, false, false⟩
  let xAcc : Dispatch.Dp := ⟨1, 1, true, 3, 0, false, true, false, false, false⟩
  let xCmp : Dispatch.Dp := ⟨1, 1, true, 4, 0, false, true, true, false, false⟩
  let xWrap : Dispatch.Dp := ⟨1, 1, true, 1, 2, false, false, false, false, false⟩
  let xWrapGrant : Dispatch.Dp := ⟨1, 2, true, 1, 2, false, false, false, true, false⟩
  have hInit : Reachable Dispatch.M params (Dispatch.enc x0) := Reachable.init
  have hPrep : Reachable Dispatch.M params (Dispatch.enc xPrep) :=
    Reachable.step ⟨"prepare", [enumV 0, enumV 1, boolV true, boolV true]⟩ hInit
      (by rw [Dispatch.step_prepare]; simp [params, x0, xPrep])
  have hUnk : Reachable Dispatch.M params (Dispatch.enc xUnk) :=
    Reachable.step ⟨"attempt", [natV 1, natV 1, boolV true, boolV true, boolV true, boolV true]⟩ hPrep
      (by rw [Dispatch.step_attempt]; simp [params, xPrep, xUnk, Dispatch.Fenced, Dispatch.Pend])
  have hAcc : Reachable Dispatch.M params (Dispatch.enc xAcc) :=
    Reachable.step ⟨"accept", [natV 1, natV 1, boolV true, boolV true, boolV true]⟩ hUnk
      (by rw [Dispatch.step_accept]; simp [params, xUnk, xAcc, Dispatch.Fenced, Dispatch.Pend])
  have hCmp : Reachable Dispatch.M params (Dispatch.enc xCmp) :=
    Reachable.step ⟨"complete", [natV 1, natV 1, boolV true, boolV true, boolV false,
        boolV true, boolV true, boolV true, boolV false, enumV 0]⟩ hAcc
      (by rw [Dispatch.step_complete]; simp [params, xAcc, xCmp, Dispatch.Fenced])
  have hWrap : Reachable Dispatch.M params (Dispatch.enc xWrap) :=
    Reachable.step ⟨"prepare", [enumV 2, enumV 1, boolV true, boolV true]⟩ hInit
      (by rw [Dispatch.step_prepare]; simp [params, x0, xWrap])
  have hWrapGrant : Reachable Dispatch.M params (Dispatch.enc xWrapGrant) :=
    Reachable.step ⟨"authorizeWrapUp", [natV 1, natV 1, boolV true, boolV true, enumV 1,
        boolV true, boolV true, enumV 0, boolV true, boolV true, boolV true]⟩ hWrap
      (by rw [Dispatch.step_authorize]; simp [params, xWrap, xWrapGrant, Dispatch.Fenced, Dispatch.Open])
  refine ⟨hPrep, hUnk, hAcc, hCmp, hWrapGrant, ?_⟩
  intro x hx
  simp only [List.mem_cons, List.not_mem_nil, or_false] at hx
  rcases hx with rfl | rfl | rfl | rfl | rfl
  · obtain ⟨s', hP, _, hU, _⟩ := reachable_dispatch_can_unbind hPrep (col := 1) (by omega); exact ⟨s', hP, hU⟩
  · obtain ⟨s', hP, _, hU, _⟩ := reachable_dispatch_can_unbind hUnk (col := 1) (by omega); exact ⟨s', hP, hU⟩
  · obtain ⟨s', hP, _, hU, _⟩ := reachable_dispatch_can_unbind hAcc (col := 1) (by omega); exact ⟨s', hP, hU⟩
  · obtain ⟨s', hP, _, hU, _⟩ := reachable_dispatch_can_unbind hCmp (col := 1) (by omega); exact ⟨s', hP, hU⟩
  · obtain ⟨s', hP, _, hU, _⟩ := reachable_dispatch_can_unbind hWrapGrant (col := 1) (by omega); exact ⟨s', hP, hU⟩

/-! ### Five direct `Machines.Dispatch` negative-control refusal theorems -/

/-- Negative control 1: an open bound round refuses preparing a second round. -/
theorem open_bound_refuses_prepare (params : Params) (x : Dispatch.Dp)
    (hBound : x.bound = true) (hOpen : Dispatch.Open x) (kd cl : Nat) (free room : Bool) :
    step Dispatch.M params (Dispatch.enc x)
      ⟨"prepare", [enumV kd, enumV cl, boolV free, boolV room]⟩ = none := by
  rw [Dispatch.step_prepare]
  have hNotTerm : ¬Dispatch.Term x := by unfold Dispatch.Open at hOpen; unfold Dispatch.Term; omega
  simp [hBound, hNotTerm]

/-- Negative control 2: ending an `accepted` round without a decision (`decided = false`)
is directly refused by `Machines.Dispatch`. -/
theorem accepted_end_requires_decision (params : Params) (x : Dispatch.Dp)
    (hAcc : x.ph = 3) (ar ae : Nat) (cas room cycle toFailed : Bool) :
    step Dispatch.M params (Dispatch.enc x)
      ⟨"end", [natV ar, natV ae, boolV cas, boolV room, boolV cycle, boolV false, boolV toFailed]⟩ = none := by
  rw [Dispatch.step_end]
  simp [hAcc]

/-- Negative control 3: a `completed` round (`ph = 4`) refuses `end` (must use `settle`). -/
theorem completed_refuses_end (params : Params) (x : Dispatch.Dp)
    (hCmp : x.ph = 4) (ar ae : Nat) (cas room cycle decided toFailed : Bool) :
    step Dispatch.M params (Dispatch.enc x)
      ⟨"end", [natV ar, natV ae, boolV cas, boolV room, boolV cycle, boolV decided, boolV toFailed]⟩ = none := by
  rw [Dispatch.step_end]
  simp [hCmp]

/-- Negative control 4: an expired pending round (`before = false`) refuses `accept`
while `end` (even with `decided = false`) succeeds and releases the binding. -/
theorem expired_pending_refuses_accept_allows_end (params : Params) (x : Dispatch.Dp)
    (hInv : Dispatch.Inv params (Dispatch.enc x)) (hBound : x.bound = true) (hPend : Dispatch.Pend x)
    (ar ae : Nat) (rec cycle : Bool) :
    step Dispatch.M params (Dispatch.enc x)
      ⟨"accept", [natV ar, natV ae, boolV rec, boolV cycle, boolV false]⟩ = none ∧
    ∃ y, step Dispatch.M params (Dispatch.enc x)
      ⟨"end", [natV x.round, natV x.epoch, boolV true, boolV true, boolV true, boolV false, boolV true]⟩ =
      some (Dispatch.enc y) ∧ y.bound = false ∧ y.rel = true := by
  constructor
  · rw [Dispatch.step_accept]
    have hNe34 : x.ph ≠ 3 ∧ x.ph ≠ 4 := by unfold Dispatch.Pend at hPend; omega
    simp [hNe34.1, hNe34.2]
  · obtain ⟨_, _, hRnd, hEp, _, _, _, hRel, _, hFenc⟩ := inv_bound_facts hInv hBound
    have hNe4 : x.ph ≠ 4 := by unfold Dispatch.Pend at hPend; omega
    have hNe3 : x.ph ≠ 3 := by unfold Dispatch.Pend at hPend; omega
    have hNotLeg : ¬Dispatch.Leg x := by unfold Dispatch.Pend at hPend; unfold Dispatch.Leg; omega
    refine ⟨⟨x.round, x.epoch, false, 5, x.kd, true, x.racc, x.rcmp, x.grant, x.settled⟩, ?_, rfl, rfl⟩
    rw [Dispatch.step_end]
    have hCond : x.round ≤ params "maxRound" ∧ x.epoch ≤ params "maxEpoch" ∧ true = true ∧
        Dispatch.Fenced x x.round x.epoch ∧ x.ph ≠ 4 ∧ x.rel = false ∧ true = true ∧ true = true ∧
        (x.ph ≠ 3 ∨ false = true) ∧ (¬Dispatch.Leg x ∨ false = true ∧ (x.ph = 5 ↔ true = true)) :=
      ⟨hRnd, hEp, rfl, hFenc, hNe4, hRel, rfl, rfl, Or.inl hNe3, Or.inl hNotLeg⟩
    simp [hCond, hNe3, hNotLeg]

/-- Negative control 5: a `wrapUp` round (`kd = 2`) refuses completing into `review`
(`toDone = false`). -/
theorem wrapup_refuses_complete_to_review (params : Params) (x : Dispatch.Dp)
    (hWrap : x.kd = 2) (ar ae : Nat) (rec cycle commit evidence disp same : Bool) (cl : Nat) :
    step Dispatch.M params (Dispatch.enc x)
      ⟨"complete", [natV ar, natV ae, boolV rec, boolV cycle, boolV false, boolV commit,
        boolV evidence, boolV disp, boolV same, enumV cl]⟩ = none := by
  rw [Dispatch.step_complete]
  simp [hWrap]

def audited : List Lean.Name := [
  ``inv_bound_facts,
  ``cleanupStep_preserves_inv,
  ``pending_end_release,
  ``pending_before_nonwrap_complete_settle,
  ``prepared_or_accepted_fix_reuses_wave0,
  ``accepted_nonwrap_working_complete_settle,
  ``accepted_any_end_release,
  ``completed_settle_unbind,
  ``legacy_bound_end_release,
  ``valid_dispatch_can_unbind,
  ``reachable_dispatch_can_unbind,
  ``valid_dispatch_cancel_exit,
  ``unbound_satisfies_fixDispatchAvailable,
  ``witness_legacy_bound_failed_unbinds,
  ``witness_legacy_bound_cancelled_unbinds,
  ``witness_reachable_four_phases_unbind,
  ``open_bound_refuses_prepare,
  ``accepted_end_requires_decision,
  ``completed_refuses_end,
  ``expired_pending_refuses_accept_allows_end,
  ``wrapup_refuses_complete_to_review
]

end KanderFormal.Proofs.PreExistingDispatchCleanup
