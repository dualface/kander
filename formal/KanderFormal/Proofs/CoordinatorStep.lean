import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.Coordinator

namespace KanderFormal.Proofs.Coordinator

open KanderFormal KanderFormal.Machines.Coordinator KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := coordinatorMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Gp where
  exists_ : Bool
  rev : Nat
  epoch : Nat
  last : Bool
  blocked : Nat

def enc (x : Gp) : State :=
  [("exists", boolV x.exists_), ("rev", natV x.rev), ("epoch", natV x.epoch), ("last", boolV x.last),
    ("blocked", natV x.blocked)]

theorem enc_inj {x y : Gp} (h : enc x = enc y) : x = y := by
  prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.rev ≤ p "maxRev" ∧ x.epoch ≤ p "maxEpoch" ∧ x.blocked ≤ p "members" := by
  prove_shape

def Replay (x : Gp) (sm : Bool) : Prop := x.exists_ = true ∧ sm = true

instance (x : Gp) (sm : Bool) : Decidable (Replay x sm) := by unfold Replay; infer_instance

def ClaimOk (x : Gp) (er ee : Nat) (ts rm mo mb : Bool) : Prop :=
  er = x.rev ∧ ee = x.epoch ∧ rm = true ∧ ¬(x.exists_ = true ∧ ts = true) ∧
    (x.exists_ = false ∨ mo = true) ∧ mb = true

instance (x : Gp) (er ee : Nat) (ts rm mo mb : Bool) : Decidable (ClaimOk x er ee ts rm mo mb) := by
  unfold ClaimOk; infer_instance

theorem step_claim (p : Params) (x : Gp) (hr : x.rev ≤ p "maxRev") (he : x.epoch ≤ p "maxEpoch") (er ee : Nat) (sm ts rm mo mb : Bool) :
    step M p (enc x) ⟨"claim", [natV er, natV ee, boolV sm, boolV ts, boolV rm, boolV mo, boolV mb]⟩ =
      if er ≤ p "maxRev" ∧ ee ≤ p "maxEpoch" then
        (if Replay x sm then some (enc x)
        else if ClaimOk x er ee ts rm mo mb ∧ x.rev + 1 ≤ p "maxRev" ∧ x.epoch + 1 ≤ p "maxEpoch" then
          some (enc ⟨true, x.rev + 1, x.epoch + 1, false, x.blocked⟩) else none)
      else none := by
  cases hxe : x.exists_ <;> cases sm <;> kander_step_simp [enc, hr, he, hxe, Replay, ClaimOk] <;> ite_close

def RecOk (x : Gp) (os ts : Bool) (ea : Nat) (mo mm rc rf : Bool) : Prop :=
  x.exists_ = true ∧ os = true ∧ ts = true ∧ ea = x.epoch ∧ mo = true ∧ mm = true ∧ rc = true ∧ rf = false

instance (x : Gp) (os ts : Bool) (ea : Nat) (mo mm rc rf : Bool) : Decidable (RecOk x os ts ea mo mm rc rf) := by
  unfold RecOk; infer_instance

theorem step_reconcile (p : Params) (x : Gp) (hr : x.rev ≤ p "maxRev") (hb : x.blocked ≤ p "members") (os ts : Bool) (ea er : Nat) (sm mo mm rc rf ch : Bool) (ba : Nat)
    (rm : Bool) :
    step M p (enc x) ⟨"reconcile", [boolV os, boolV ts, natV ea, natV er, boolV sm, boolV mo, boolV mm, boolV rc,
        boolV rf, boolV ch, natV ba, boolV rm]⟩ =
      if ea ≤ p "maxEpoch" ∧ er ≤ p "maxRev" ∧ ba ≤ p "members" then
        (if RecOk x os ts ea mo mm rc rf ∧ (er = x.rev ∨ x.last = true ∧ sm = true) ∧ (ch = false ∨ rm = true) then
          (if ch = true then
            (if x.rev + 1 ≤ p "maxRev" then some (enc ⟨x.exists_, x.rev + 1, x.epoch, true, ba⟩) else none)
          else some (enc x))
        else none)
      else none := by
  cases ch <;> kander_step_simp [enc, hr, hb, RecOk] <;> ite_close

def RecvOk (x : Gp) (rm kn mb ex mo : Bool) : Prop :=
  x.exists_ = true ∧ rm = true ∧ kn = true ∧ mb = true ∧ ex = true ∧ mo = true ∧ 1 ≤ x.blocked

instance (x : Gp) (rm kn mb ex mo : Bool) : Decidable (RecvOk x rm kn mb ex mo) := by
  unfold RecvOk; infer_instance

theorem step_recover (p : Params) (x : Gp) (he : x.epoch ≤ p "maxEpoch") (hb : x.blocked ≤ p "members") (er ee : Nat) (rm kn mb ex mo : Bool) :
    step M p (enc x) ⟨"recover", [natV er, natV ee, boolV rm, boolV kn, boolV mb, boolV ex, boolV mo]⟩ =
      if er ≤ p "maxRev" ∧ ee ≤ p "maxEpoch" ∧ er = x.rev ∧ ee = x.epoch ∧ RecvOk x rm kn mb ex mo ∧
          x.rev + 1 ≤ p "maxRev" then
        some (enc ⟨x.exists_, x.rev + 1, x.epoch, false, x.blocked - 1⟩) else none := by
  have _ := he
  kander_step_simp [enc, hb, RecvOk]
  ite_close

def RemOk (x : Gp) (rm kn un mb rem nd : Bool) : Prop :=
  x.exists_ = true ∧ rm = true ∧ kn = true ∧ un = true ∧ mb = true ∧ rem = true ∧ nd = true

instance (x : Gp) (rm kn un mb rem nd : Bool) : Decidable (RemOk x rm kn un mb rem nd) := by
  unfold RemOk; infer_instance

theorem step_removeMember (p : Params) (x : Gp) (he : x.epoch ≤ p "maxEpoch") (hb : x.blocked ≤ p "members") (er ee : Nat)
    (rm kn un mb rem nd : Bool) (ba : Nat) :
    step M p (enc x) ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV un, boolV mb, boolV rem, boolV nd,
        natV ba]⟩ =
      if er ≤ p "maxRev" ∧ ee ≤ p "maxEpoch" ∧ ba ≤ p "members" ∧ er = x.rev ∧ ee = x.epoch ∧
          RemOk x rm kn un mb rem nd ∧ ba ≤ x.blocked ∧ x.rev + 1 ≤ p "maxRev" then
        some (enc ⟨x.exists_, x.rev + 1, x.epoch, false, ba⟩) else none := by
  have _ := And.intro he hb
  kander_step_simp [enc, RemOk]
  ite_close

end KanderFormal.Proofs.Coordinator
