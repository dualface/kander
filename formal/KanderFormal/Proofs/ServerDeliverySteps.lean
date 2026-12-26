import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ServerDelivery

namespace KanderFormal.Proofs.ServerDelivery

open KanderFormal KanderFormal.Machines.ServerDelivery KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := serverDeliveryMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Dl where
  pur : Nat
  rgen : Nat
  rrev : Nat
  latest : Nat
  everDelivered : Bool

def enc (x : Dl) : State :=
  [("rec", enumV x.pur), ("rgen", natV x.rgen), ("rrev", natV x.rrev), ("latest", enumV x.latest),
    ("everDelivered", boolV x.everDelivered)]

theorem enc_inj {x y : Dl} (h : enc x = enc y) : x = y := by prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.pur < 3 ∧ x.rgen ≤ p "maxGen" ∧ x.rrev ≤ p "maxRev" ∧ x.latest < 3 := by
  prove_shape

theorem step_publish (p : Params) (x : Dl) (holder exec baseline : Bool) (gen cgen rev card : Nat) :
    step M p (enc x) ⟨"publish", [boolV holder, boolV exec, boolV baseline, natV gen, natV cgen, natV rev,
        natV card]⟩ =
      if gen ≤ p "maxGen" ∧ cgen ≤ p "maxGen" ∧ rev ≤ p "maxRev" ∧ card ≤ p "maxRev" ∧
          holder = true ∧ exec = true ∧ gen ≠ 0 ∧ gen = cgen ∧ rev ≠ 0 ∧ rev = card then
        some (enc ⟨if baseline = true then 2 else 1, gen, rev, 1, x.everDelivered || !baseline⟩) else none := by
  cases baseline <;> kander_step_simp [enc] <;> ite_close

theorem step_other (p : Params) (x : Dl) (baseline : Bool) :
    step M p (enc x) ⟨"other", [boolV baseline]⟩ =
      some (enc { x with latest := 2, everDelivered := x.everDelivered || !baseline }) := by
  cases baseline <;> kander_step_simp [enc]

theorem step_guard (p : Params) (x : Dl) (holder exec : Bool) (cgen card : Nat) :
    step M p (enc x) ⟨"guard", [boolV holder, boolV exec, natV cgen, natV card]⟩ =
      if cgen ≤ p "maxGen" ∧ card ≤ p "maxRev" ∧ holder = true ∧ x.pur = 1 ∧ x.rgen = cgen ∧ exec = true ∧
          x.rrev = card then some (enc x) else none := by
  kander_step_simp [enc]

end KanderFormal.Proofs.ServerDelivery
