import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.Dispatch

namespace KanderFormal.Proofs.Dispatch

open KanderFormal KanderFormal.Machines.Dispatch KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := dispatchMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Dp where
  round : Nat
  epoch : Nat
  bound : Bool
  ph : Nat
  kd : Nat
  rel : Bool
  racc : Bool
  rcmp : Bool
  grant : Bool
  settled : Bool

def enc (x : Dp) : State :=
  [("round", natV x.round), ("epoch", natV x.epoch), ("bound", boolV x.bound), ("phase", enumV x.ph),
    ("kind", enumV x.kd), ("released", boolV x.rel), ("acceptedReceipt", boolV x.racc),
    ("completedReceipt", boolV x.rcmp), ("grant", boolV x.grant), ("settled", boolV x.settled)]

theorem enc_inj {x y : Dp} (h : enc x = enc y) : x = y := by prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.ph < 7 ∧ x.kd < 3 ∧ x.round ≤ p "maxRound" ∧ x.epoch ≤ p "maxEpoch" := by
  prove_shape

theorem size_exit : M.enumSize "exit" = some 3 := rfl
theorem size_phase : M.enumSize "phase" = some 7 := rfl
theorem size_kind : M.enumSize "kind" = some 3 := rfl
theorem size_col : M.enumSize "col" = some 3 := rfl
theorem ty_round : M.fieldTy "round" = some (.scalar (.nat "maxRound")) := rfl
theorem ty_epoch : M.fieldTy "epoch" = some (.scalar (.nat "maxEpoch")) := rfl
theorem ty_bound : M.fieldTy "bound" = some (.scalar .bool) := rfl
theorem ty_phase : M.fieldTy "phase" = some (.scalar (.enum "phase")) := rfl
theorem ty_kind : M.fieldTy "kind" = some (.scalar (.enum "kind")) := rfl
theorem ty_released : M.fieldTy "released" = some (.scalar .bool) := rfl
theorem ty_acceptedReceipt : M.fieldTy "acceptedReceipt" = some (.scalar .bool) := rfl
theorem ty_completedReceipt : M.fieldTy "completedReceipt" = some (.scalar .bool) := rfl
theorem ty_grant : M.fieldTy "grant" = some (.scalar .bool) := rfl
theorem ty_settled : M.fieldTy "settled" = some (.scalar .bool) := rfl

def Fenced (x : Dp) (ar ae : Nat) : Prop := x.bound = true ∧ ar ≠ 0 ∧ ae ≠ 0 ∧ ar = x.round ∧ ae = x.epoch
instance (x : Dp) (ar ae : Nat) : Decidable (Fenced x ar ae) := by unfold Fenced; infer_instance

def Pend (x : Dp) : Prop := x.ph = 1 ∨ x.ph = 2
def Open (x : Dp) : Prop := x.ph = 1 ∨ x.ph = 2 ∨ x.ph = 3
def Term (x : Dp) : Prop := x.ph = 4 ∨ x.ph = 5 ∨ x.ph = 6
def Leg (x : Dp) : Prop := x.ph = 5 ∨ x.ph = 6
instance (x : Dp) : Decidable (Pend x) := by unfold Pend; infer_instance
instance (x : Dp) : Decidable (Open x) := by unfold Open; infer_instance
instance (x : Dp) : Decidable (Term x) := by unfold Term; infer_instance
instance (x : Dp) : Decidable (Leg x) := by unfold Leg; infer_instance

theorem step_exec (p : Params) (x : Dp) (ar ae : Nat) (rec before author : Bool) :
    step M p (enc x) ⟨"exec", [natV ar, natV ae, boolV rec, boolV before, boolV author]⟩ =
      if ar ≤ p "maxRound" ∧ ae ≤ p "maxEpoch" ∧
          ((x.bound = false ∧ ar = 0 ∧ ae = 0) ∨
           (Fenced x ar ae ∧ rec = true ∧ (x.ph = 3 ∨ before = true) ∧ Open x ∧ (author = false ∨ x.ph = 3))) then
        some (enc x) else none := by
  kander_step_simp [enc, Fenced, Open]

theorem step_retry (p : Params) (x : Dp) (same : Bool) :
    step M p (enc x) ⟨"retry", [boolV same]⟩ = if same = true then some (enc x) else none := by
  kander_step_simp [enc]

theorem step_prepare (p : Params) (x : Dp) (kd cl : Nat) (free room : Bool) :
    step M p (enc x) ⟨"prepare", [enumV kd, enumV cl, boolV free, boolV room]⟩ =
      if kd < 3 ∧ cl < 3 ∧ cl ≠ 2 ∧ free = true ∧ (x.bound = false ∨ Term x) ∧ room = true ∧
          x.round + 1 ≤ p "maxRound" ∧ (if x.bound = true then x.epoch + 1 else 1) ≤ p "maxEpoch" then
        some (enc ⟨x.round + 1, if x.bound = true then x.epoch + 1 else 1, true, 1, kd, false, false, false, false, false⟩)
      else none := by
  kander_step_simp [enc, Term]; ite_close

theorem step_attempt (p : Params) (x : Dp) (ar ae : Nat) (cas cycle evidence before : Bool) :
    step M p (enc x) ⟨"attempt", [natV ar, natV ae, boolV cas, boolV cycle, boolV evidence, boolV before]⟩ =
      if ar ≤ p "maxRound" ∧ ae ≤ p "maxEpoch" ∧ x.grant = false ∧ cas = true ∧ Fenced x ar ae ∧ cycle = true ∧
          evidence = true ∧ Pend x ∧ before = true then some (enc { x with ph := 2 }) else none := by
  kander_step_simp [enc, Fenced, Pend]

theorem step_reauthorize (p : Params) (x : Dp) (ar ae : Nat) (cas room cycle fresh before : Bool) :
    step M p (enc x) ⟨"reauthorize", [natV ar, natV ae, boolV cas, boolV room, boolV cycle, boolV fresh,
        boolV before]⟩ =
      if ar ≤ p "maxRound" ∧ ae ≤ p "maxEpoch" ∧ x.grant = false ∧ cas = true ∧ Fenced x ar ae ∧ Open x ∧
          room = true ∧ cycle = true ∧ (if x.ph = 3 then fresh = true else before = true) ∧
          x.epoch + 1 ≤ p "maxEpoch" then
        some (enc { x with epoch := x.epoch + 1, ph := 1, racc := false, rcmp := false }) else none := by
  kander_step_simp [enc, Fenced, Open]

theorem step_accept (p : Params) (x : Dp) (ar ae : Nat) (rec cycle before : Bool) :
    step M p (enc x) ⟨"accept", [natV ar, natV ae, boolV rec, boolV cycle, boolV before]⟩ =
      if ar ≤ p "maxRound" ∧ ae ≤ p "maxEpoch" ∧ Fenced x ar ae ∧ rec = true ∧ cycle = true ∧
          (x.ph = 3 ∨ x.ph = 4 ∨ Pend x ∧ before = true) then
        some (enc { x with ph := if Pend x then 3 else x.ph, racc := if Pend x then true else x.racc }) else none := by
  kander_step_simp [enc, Fenced, Pend]; ite_close

theorem step_complete (p : Params) (x : Dp) (ar ae : Nat) (rec cycle toDone commit evidence disp same : Bool)
    (cl : Nat) :
    step M p (enc x) ⟨"complete", [natV ar, natV ae, boolV rec, boolV cycle, boolV toDone, boolV commit,
        boolV evidence, boolV disp, boolV same, enumV cl]⟩ =
      if ar ≤ p "maxRound" ∧ ae ≤ p "maxEpoch" ∧ cl < 3 ∧ Fenced x ar ae ∧ rec = true ∧ cycle = true ∧
          decide (x.kd = 2) = toDone ∧ commit = true ∧ evidence = true ∧ disp = true ∧
          (x.ph = 4 ∧ same = true ∨ x.ph = 3 ∧ cl = 0) then
        some (enc { x with ph := 4, rcmp := true }) else none := by
  kander_step_simp [enc, Fenced]

theorem step_end (p : Params) (x : Dp) (ar ae : Nat) (cas room cycle decided toFailed : Bool) :
    step M p (enc x) ⟨"end", [natV ar, natV ae, boolV cas, boolV room, boolV cycle, boolV decided,
        boolV toFailed]⟩ =
      if ar ≤ p "maxRound" ∧ ae ≤ p "maxEpoch" ∧ cas = true ∧ Fenced x ar ae ∧ x.ph ≠ 4 ∧ x.rel = false ∧
          room = true ∧ cycle = true ∧ (x.ph ≠ 3 ∨ decided = true) ∧
          (¬Leg x ∨ decided = true ∧ (x.ph = 5 ↔ toFailed = true)) then
        some (enc ⟨x.round, x.epoch, false, if toFailed = true then 5 else 6, x.kd, true, x.racc, x.rcmp, x.grant, x.settled⟩)
      else none := by
  kander_step_simp [enc, Fenced, Leg]; ite_close

theorem step_cancel (p : Params) (x : Dp) (reasoned authOk cycle : Bool) :
    step M p (enc x) ⟨"cancel", [boolV reasoned, boolV authOk, boolV cycle]⟩ =
      if x.bound = true ∧ reasoned = true ∧ authOk = true ∧ cycle = true ∧ (Open x ∨ Leg x) then
        some (enc { x with ph := if Open x then 6 else x.ph }) else none := by
  kander_step_simp [enc, Open, Leg]; ite_close

theorem step_retain (p : Params) (x : Dp) (ar ae : Nat) (decided rev rec cycle : Bool) :
    step M p (enc x) ⟨"retain", [natV ar, natV ae, boolV decided, boolV rev, boolV rec, boolV cycle]⟩ =
      if ar ≤ p "maxRound" ∧ ae ≤ p "maxEpoch" ∧ Fenced x ar ae ∧ decided = true ∧ rev = true ∧ rec = true ∧
          cycle = true ∧ Open x then some (enc x) else none := by
  kander_step_simp [enc, Fenced, Open]

theorem step_authorize (p : Params) (x : Dp) (ar ae : Nat) (cas room named cycle decided fresh evidence : Bool)
    (cl ot : Nat) :
    step M p (enc x) ⟨"authorizeWrapUp", [natV ar, natV ae, boolV cas, boolV room, enumV cl, boolV named,
        boolV cycle, enumV ot, boolV decided, boolV fresh, boolV evidence]⟩ =
      if ar ≤ p "maxRound" ∧ ae ≤ p "maxEpoch" ∧ cl < 3 ∧ ot < 3 ∧ cas = true ∧ Fenced x ar ae ∧ x.kd = 2 ∧
          Open x ∧ x.grant = false ∧ room = true ∧ cl ≠ 2 ∧ named = true ∧ cycle = true ∧
          (ot = 0 ∨ ot = 1 ∧ decided = true) ∧ fresh = true ∧ evidence = true ∧ x.epoch + 1 ≤ p "maxEpoch" then
        some (enc { x with epoch := x.epoch + 1, ph := 1, racc := false, rcmp := false, grant := true })
      else none := by
  kander_step_simp [enc, Fenced, Open]

theorem step_full (p : Params) (x : Dp) :
    step M p (enc x) ⟨"full", []⟩ = if x.bound = false ∨ x.grant = false then some (enc x) else none := by
  kander_step_simp [enc]

theorem step_wrapUpWrite (p : Params) (x : Dp) (ct sp ap pa sm : Bool) :
    step M p (enc x) ⟨"wrapUpWrite", [boolV ct, boolV sp, boolV ap, boolV pa, boolV sm]⟩ =
      if x.bound = false ∨ x.grant = false ∨ ct = false ∧ (if sp = true then ap = true else pa = true ∧ sm = true)
      then some (enc x) else none := by
  kander_step_simp [enc]

theorem step_settle (p : Params) (x : Dp) (ar ae : Nat) (cas cycle : Bool) (cl : Nat) :
    step M p (enc x) ⟨"settle", [natV ar, natV ae, boolV cas, enumV cl, boolV cycle]⟩ =
      if ar ≤ p "maxRound" ∧ ae ≤ p "maxEpoch" ∧ cl < 3 ∧ cas = true ∧ Fenced x ar ae ∧ x.ph = 4 ∧
          x.settled = false ∧ cl ≠ 2 ∧ cycle = true then
        some (enc { x with bound := false, settled := true }) else none := by
  kander_step_simp [enc, Fenced]

theorem step_terminateSettle (p : Params) (x : Dp) (reasoned authOk cycle : Bool) :
    step M p (enc x) ⟨"terminateSettle", [boolV reasoned, boolV authOk, boolV cycle]⟩ =
      if x.bound = true ∧ reasoned = true ∧ authOk = true ∧ cycle = true ∧ x.ph = 4 then
        some (enc { x with bound := false, settled := true }) else none := by
  kander_step_simp [enc]

theorem step_takeoverSettle (p : Params) (x : Dp) (ar ae : Nat) (decided rev rec cycle : Bool) :
    step M p (enc x) ⟨"takeoverSettle", [natV ar, natV ae, boolV decided, boolV rev, boolV rec, boolV cycle]⟩ =
      if ar ≤ p "maxRound" ∧ ae ≤ p "maxEpoch" ∧ Fenced x ar ae ∧ decided = true ∧ rev = true ∧ rec = true ∧
          cycle = true ∧ x.ph = 4 ∧ x.settled = false then
        some (enc { x with bound := false, settled := true }) else none := by
  kander_step_simp [enc, Fenced]

end KanderFormal.Proofs.Dispatch
