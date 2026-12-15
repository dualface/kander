import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.IssueResultDecision

namespace KanderFormal.Proofs.IssueResultDecision

open KanderFormal KanderFormal.Machines.IssueResultDecision KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := issueResultDecisionMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Rq where
  ds : Nat
  acc : Nat
  did : Nat

def enc (x : Rq) : State := [("ds", enumV x.ds), ("acc", enumV x.acc), ("did", natV x.did)]

theorem enc_inj {x y : Rq} (h : enc x = enc y) : x = y := by prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) : ∃ x, s = enc x ∧ x.ds < 8 ∧ x.acc < 5 ∧ x.did ≤ p "maxId" := by
  prove_shape

theorem step_appendNo (p : Params) (x : Rq) (ndid : Nat) :
    step M p (enc x) ⟨"appendNo", [natV ndid]⟩ =
      if ndid ≤ p "maxId" ∧ x.ds = 0 ∧ ndid ≠ 0 then some (enc { x with ds := 1, did := ndid }) else none := by
  kander_step_simp [enc]; try ite_close

theorem step_appendYes (p : Params) (x : Rq) (ndid : Nat) :
    step M p (enc x) ⟨"appendYes", [natV ndid]⟩ =
      if ndid ≤ p "maxId" ∧ x.ds = 0 ∧ ndid ≠ 0 then some (enc { x with ds := 2, did := ndid }) else none := by
  kander_step_simp [enc]; try ite_close

theorem step_closeDone (p : Params) (x : Rq) :
    step M p (enc x) ⟨"closeDone", []⟩ = if x.ds = 2 then some (enc { x with ds := 3 }) else none := by
  kander_step_simp [enc]; try ite_close

theorem step_closeRejected (p : Params) (x : Rq) :
    step M p (enc x) ⟨"closeRejected", []⟩ = if x.ds = 2 then some (enc { x with ds := 6 }) else none := by
  kander_step_simp [enc]; try ite_close

theorem step_reconcile (p : Params) (x : Rq) (closed same : Bool) :
    step M p (enc x) ⟨"reconcile", [boolV closed, boolV same]⟩ =
      if x.ds = 2 ∧ (closed = true ∨ same = false) then
        some (enc { x with ds := if closed = true then 4 else 5 }) else none := by
  kander_step_simp [enc]; try ite_close

def cls (d : Nat) (rc nn : Bool) : Nat :=
  if d = 2 then 1
  else if d = 1 ∧ rc = false then (if nn = true then 4 else 2)
  else if (d = 3 ∨ d = 4 ∨ d = 5 ∨ d = 6) ∧ ¬(d = 6 ∧ rc = true) then 3 else 0

theorem step_visit (p : Params) (x : Rq) (hx : x.acc < 5) (d : Nat) (rc nn : Bool) :
    step M p (enc x) ⟨"visit", [enumV d, boolV rc, boolV nn]⟩ =
      if d < 8 then some (enc { x with acc := if x.acc = 0 then cls d rc nn else x.acc }) else none := by
  kander_step_simp [enc, cls, hx]; try ite_close

theorem step_settle (p : Params) (x : Rq) (nd : Nat) (idSame : Bool) :
    step M p (enc x) ⟨"settle", [enumV nd, boolV idSame]⟩ =
      if nd < 8 ∧ idSame = true ∧ x.ds ≠ 0 ∧ (x.ds = 2 ∨ nd = x.ds) then some (enc x) else none := by
  kander_step_simp [enc]; try ite_close

theorem step_valid (p : Params) (x : Rq) (yes : Bool) (v : Nat) :
    step M p (enc x) ⟨"valid", [boolV yes, enumV v]⟩ =
      if v < 8 ∧ ((yes = true ∧ 2 ≤ v ∧ v ≤ 6) ∨ (yes = false ∧ v = 1)) then some (enc x) else none := by
  kander_step_simp [enc]; try ite_close

end KanderFormal.Proofs.IssueResultDecision
