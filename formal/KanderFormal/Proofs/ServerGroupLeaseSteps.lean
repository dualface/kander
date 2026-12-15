import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ServerGroupLease

namespace KanderFormal.Proofs.ServerGroupLease

open KanderFormal KanderFormal.Machines.ServerGroupLease KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := serverGroupLeaseMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Gl where
  st : Nat
  gen : Nat
  live : Bool

def enc (x : Gl) : State :=
  [("status", enumV x.st), ("gen", natV x.gen), ("live", boolV x.live)]

theorem enc_inj {x y : Gl} (h : enc x = enc y) : x = y := by prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.st < 5 ∧ x.gen ≤ p "maxGen" := by prove_shape

def Holder (x : Gl) (hdr : Bool) (g tg : Nat) : Prop :=
  hdr = true ∧ x.st = 1 ∧ tg = x.gen ∧ g = x.gen

instance (x : Gl) (hdr : Bool) (g tg : Nat) : Decidable (Holder x hdr g tg) := by
  unfold Holder; infer_instance

def Valid (x : Gl) : Prop := x.st = 1 ∧ x.live = true

instance (x : Gl) : Decidable (Valid x) := by unfold Valid; infer_instance

theorem step_renew (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) :
    step M p (enc x) ⟨"renew", [boolV hdr, natV g, natV tg]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ Holder x hdr g tg then some (enc { x with live := true })
      else none := by
  kander_step_simp [enc, Holder]
  ite_close

theorem step_observe (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) (stopped : Bool) :
    step M p (enc x) ⟨"observe", [boolV hdr, natV g, natV tg, boolV stopped]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ Holder x hdr g tg then
        some (enc ⟨if stopped = true then 2 else x.st, x.gen, if stopped = true then false else x.live⟩)
      else none := by
  kander_step_simp [enc, Holder]
  cases stopped <;> ite_close

theorem step_release (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) :
    step M p (enc x) ⟨"release", [boolV hdr, natV g, natV tg]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ Holder x hdr g tg then some (enc { x with st := 3 })
      else none := by
  kander_step_simp [enc, Holder]
  ite_close

theorem step_require (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) :
    step M p (enc x) ⟨"require", [boolV hdr, natV g, natV tg]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ Holder x hdr g tg then some (enc x) else none := by
  kander_step_simp [enc, Holder]
  ite_close

theorem step_writeAfter (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) (members : Bool) :
    step M p (enc x) ⟨"writeAfter", [boolV hdr, natV g, natV tg, boolV members]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ Holder x hdr g tg ∧ members = true then some (enc x) else none := by
  kander_step_simp [enc, Holder]

theorem step_recoverOwned (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat)
    (stopped claimed member ticket pending : Bool) :
    step M p (enc x) ⟨"recoverOwned", [boolV hdr, natV g, natV tg, boolV stopped, boolV claimed, boolV member,
        boolV ticket, boolV pending]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ Holder x hdr g tg ∧ stopped = true ∧
          (claimed = false ∨ member = true ∧ ticket = true) ∧ pending = false then some (enc x) else none := by
  kander_step_simp [enc, Holder]

theorem step_recoverLost (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) (decision unknown execOk : Bool) :
    step M p (enc x) ⟨"recoverLost", [boolV hdr, natV g, natV tg, boolV decision, boolV unknown, boolV execOk]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ Holder x hdr g tg ∧ decision = true ∧ unknown = true ∧
          execOk = true then some (enc x) else none := by
  kander_step_simp [enc, Holder]

theorem step_startup (p : Params) (x : Gl) :
    step M p (enc x) ⟨"startup", []⟩ = if x.st = 1 then some (enc { x with live := true }) else none := by
  kander_step_simp [enc]

def Standing (x : Gl) (g : Nat) : Prop := x.st = 1 ∧ x.gen = g

instance (x : Gl) (g : Nat) : Decidable (Standing x g) := by unfold Standing; infer_instance

theorem step_standing (p : Params) (x : Gl) (g : Nat) :
    step M p (enc x) ⟨"standing", [natV g]⟩ = if g ≤ p "maxGen" ∧ Standing x g then some (enc x) else none := by
  kander_step_simp [enc, Standing]
  ite_close

theorem step_expire (p : Params) (x : Gl) :
    step M p (enc x) ⟨"expire", []⟩ = if x.live = true then some (enc { x with live := false }) else none := by
  kander_step_simp [enc]

theorem step_claim (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) (sameExec sameClient : Bool)
    (expected : Nat) (room decision : Bool) :
    step M p (enc x) ⟨"claim", [boolV hdr, natV g, natV tg, boolV sameExec, boolV sameClient, natV expected,
        boolV room, boolV decision]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ expected ≤ p "maxGen" ∧
          (if sameExec = true then sameClient = true ∧ Holder x hdr g tg ∧ x.gen ≤ p "maxGen"
           else ¬Valid x ∧ expected = x.gen ∧ room = true ∧ (x.st = 0 ∨ decision = true) ∧
             x.gen + 1 ≤ p "maxGen") then
        some (enc ⟨1, if sameExec = true then x.gen else x.gen + 1, true⟩) else none := by
  cases sameExec <;> kander_step_simp [enc, Holder, Valid] <;> ite_close

end KanderFormal.Proofs.ServerGroupLease
