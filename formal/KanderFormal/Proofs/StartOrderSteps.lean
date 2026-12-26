import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.StartOrder

namespace KanderFormal.Proofs.StartOrder

open KanderFormal KanderFormal.Machines.StartOrder KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := startOrderMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Ord where
  st : Nat
  bgen : Nat

def enc (x : Ord) : State := [("st", enumV x.st), ("bgen", natV x.bgen)]

theorem enc_inj {x y : Ord} (h : enc x = enc y) : x = y := by
  prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.st < 7 ∧ x.bgen ≤ p "maxGen" := by
  prove_shape

theorem retry_accept (p : Params) (x : Ord) :
    evalQuery M p (enc x) retryAcceptQuery = some (boolV (decide (x.st = 2 ∧ x.bgen = 0))) := by
  kander_step_simp [evalQuery, retryAcceptQuery, enc]

theorem retry_cancel (p : Params) (x : Ord) :
    evalQuery M p (enc x) retryCancelQuery = some (boolV (decide (x.st = 5 ∧ x.bgen = 0))) := by
  kander_step_simp [evalQuery, retryCancelQuery, enc]

theorem retry_unclaimed (p : Params) (x : Ord) :
    evalQuery M p (enc x) retryUnclaimedQuery =
      some (boolV (decide (x.bgen = 0 ∧ (x.st = 4 ∨ x.st = 6)))) := by
  kander_step_simp [evalQuery, retryUnclaimedQuery, enc]

theorem bound_never_retries (p : Params) (x : Ord) (h : x.bgen ≠ 0) :
    evalQuery M p (enc x) retryUnclaimedQuery = some (boolV false) := by
  rw [retry_unclaimed]
  simp [h]

theorem step_create (p : Params) (x : Ord) :
    step M p (enc x) ⟨"create", []⟩ = if x.st = 0 then some (enc ⟨1, x.bgen⟩) else none := by
  kander_step_simp [enc]

theorem step_accept (p : Params) (x : Ord) (target : Bool) :
    step M p (enc x) ⟨"accept", [boolV target]⟩ =
      if x.st = 1 ∧ target = true then some (enc ⟨2, x.bgen⟩) else none := by
  kander_step_simp [enc]

theorem step_claim (p : Params) (x : Ord) (target task : Bool) (gen : Nat) :
    step M p (enc x) ⟨"claim", [boolV target, boolV task, natV gen]⟩ =
      if gen ≤ p "maxGen" ∧ x.st = 2 ∧ x.bgen = 0 ∧ target = true ∧ task = true ∧ gen ≠ 0 then
        some (enc ⟨2, gen⟩) else none := by
  kander_step_simp [enc]
  ite_close

theorem step_confirm (p : Params) (x : Ord) (gen : Nat) :
    step M p (enc x) ⟨"confirm", [natV gen]⟩ =
      if gen ≤ p "maxGen" ∧ x.st = 2 ∧ x.bgen ≠ 0 ∧ x.bgen = gen then some (enc ⟨3, x.bgen⟩) else none := by
  kander_step_simp [enc]

theorem step_rollback (p : Params) (x : Ord) (gen : Nat) :
    step M p (enc x) ⟨"rollback", [natV gen]⟩ =
      if gen ≤ p "maxGen" ∧ x.st = 2 ∧ x.bgen ≠ 0 ∧ x.bgen = gen then some (enc ⟨4, x.bgen⟩) else none := by
  kander_step_simp [enc]

theorem step_supersede (p : Params) (x : Ord) (gen : Nat) :
    step M p (enc x) ⟨"supersede", [natV gen]⟩ =
      if gen ≤ p "maxGen" ∧ x.st = 2 ∧ x.bgen ≠ 0 ∧ x.bgen = gen then some (enc ⟨4, x.bgen⟩) else none := by
  kander_step_simp [enc]

theorem step_fail (p : Params) (x : Ord) (target : Bool) :
    step M p (enc x) ⟨"fail", [boolV target]⟩ =
      if x.st = 2 ∧ x.bgen = 0 ∧ target = true then some (enc ⟨4, x.bgen⟩) else none := by
  kander_step_simp [enc]

theorem step_cancel (p : Params) (x : Ord) :
    step M p (enc x) ⟨"cancel", []⟩ =
      if x.st = 1 ∨ (x.st = 2 ∧ x.bgen = 0) then some (enc ⟨5, x.bgen⟩) else none := by
  kander_step_simp [enc]

theorem step_expire (p : Params) (x : Ord) (due : Bool) :
    step M p (enc x) ⟨"expire", [boolV due]⟩ =
      if x.st = 1 ∧ due = true then some (enc ⟨6, x.bgen⟩) else none := by
  kander_step_simp [enc]

theorem step_hostLost (p : Params) (x : Ord) (lost : Bool) :
    step M p (enc x) ⟨"hostLost", [boolV lost]⟩ =
      if x.st = 2 ∧ x.bgen = 0 ∧ lost = true then some (enc ⟨4, x.bgen⟩) else none := by
  kander_step_simp [enc]

theorem step_preempt (p : Params) (x : Ord) :
    step M p (enc x) ⟨"preempt", []⟩ =
      if (x.st = 1 ∨ x.st = 2) ∧ x.bgen = 0 then some (enc ⟨4, x.bgen⟩) else none := by
  kander_step_simp [enc]

end KanderFormal.Proofs.StartOrder
