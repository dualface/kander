import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ServerRequest

namespace KanderFormal.Proofs.ServerRequest

open KanderFormal KanderFormal.Machines.ServerRequest KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := serverRequestMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Rq where
  st : Nat
  rev : Nat
  tgen : Nat
  prop : Bool
  prev : Nat

def enc (x : Rq) : State :=
  [("status", enumV x.st), ("rev", natV x.rev), ("tgen", natV x.tgen), ("prop", boolV x.prop),
    ("prev", natV x.prev)]

theorem enc_inj {x y : Rq} (h : enc x = enc y) : x = y := by prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.st < 6 ∧ x.rev ≤ p "maxRev" ∧ x.tgen ≤ p "maxGen" ∧ x.prev ≤ p "maxRev" := by
  prove_shape

theorem step_create (p : Params) (x : Rq) (held standing : Bool) (target : Nat) (prop : Bool) (inRev : Nat) :
    step M p (enc x) ⟨"create", [boolV held, boolV standing, natV target, boolV prop, natV inRev]⟩ =
      if target ≤ p "maxGen" ∧ inRev ≤ p "maxRev" ∧ 1 ≤ p "maxRev" ∧ x.st = 0 ∧
          held = true ∧ standing = true ∧ prop = false ∧ inRev = 0 then
        some (enc ⟨1, 1, target, prop, inRev⟩) else none := by
  kander_step_simp [enc]
  ite_close

theorem step_supersede (p : Params) (x : Rq) (ngen : Nat) :
    step M p (enc x) ⟨"supersede", [natV ngen]⟩ =
      if ngen ≤ p "maxGen" ∧ x.rev + 1 ≤ p "maxRev" ∧ x.tgen < ngen ∧ (x.st = 1 ∨ x.st = 2) then
        some (enc { x with st := 5, rev := x.rev + 1 }) else none := by
  kander_step_simp [enc]
  ite_close

def AnsChecks (x : Rq) (holder : Bool) (cgen ans expected : Nat) (window : Bool) (card : Nat) : Prop :=
  (ans = 2 ∨ ans = 3 ∨ ans = 4) ∧ holder = true ∧ x.st ≠ 0 ∧ x.tgen = cgen ∧ x.st ≠ 5 ∧
    (expected = 0 ∨ expected = x.rev) ∧ (¬(x.prop = true ∧ x.st = 1 ∧ ans = 2) ∨ window = true ∧ x.prev = card)

def SameAns (x : Rq) (ans : Nat) (sameNote : Bool) : Prop := ans = x.st ∧ sameNote = true

instance (x : Rq) (h : Bool) (c a e : Nat) (w : Bool) (d : Nat) : Decidable (AnsChecks x h c a e w d) := by
  unfold AnsChecks; infer_instance

instance (x : Rq) (a : Nat) (n : Bool) : Decidable (SameAns x a n) := by unfold SameAns; infer_instance

theorem step_answerSame (p : Params) (x : Rq) (holder : Bool) (cgen ans expected : Nat) (sameNote window : Bool)
    (card : Nat) :
    step M p (enc x) ⟨"answerSame", [boolV holder, natV cgen, enumV ans, natV expected, boolV sameNote,
        boolV window, natV card]⟩ =
      if cgen ≤ p "maxGen" ∧ ans < 6 ∧ expected ≤ p "maxRev" ∧ card ≤ p "maxRev" ∧
          AnsChecks x holder cgen ans expected window card ∧ SameAns x ans sameNote then some (enc x)
      else none := by
  kander_step_simp [enc, AnsChecks, SameAns]
  ite_close

theorem step_answer (p : Params) (x : Rq) (holder : Bool) (cgen ans expected : Nat) (sameNote window : Bool)
    (card : Nat) :
    step M p (enc x) ⟨"answer", [boolV holder, natV cgen, enumV ans, natV expected, boolV sameNote,
        boolV window, natV card]⟩ =
      if cgen ≤ p "maxGen" ∧ ans < 6 ∧ expected ≤ p "maxRev" ∧ card ≤ p "maxRev" ∧ x.rev + 1 ≤ p "maxRev" ∧
          AnsChecks x holder cgen ans expected window card ∧ ¬SameAns x ans sameNote ∧
          ¬(x.st = 3 ∨ x.st = 4) then some (enc { x with st := ans, rev := x.rev + 1 }) else none := by
  kander_step_simp [enc, AnsChecks, SameAns]
  ite_close

end KanderFormal.Proofs.ServerRequest
