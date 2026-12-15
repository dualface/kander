import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.CoordinatorMember

namespace KanderFormal.Proofs.CoordinatorMember

open KanderFormal KanderFormal.Machines.CoordinatorMember KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := coordMemberMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Mb where
  col : Nat
  rev : Nat
  tseq : Nat
  dseq : Nat
  blocked : Bool
  confirmed : Bool

def enc (x : Mb) : State :=
  [("col", enumV x.col), ("rev", natV x.rev), ("tseq", natV x.tseq), ("dseq", natV x.dseq),
    ("blocked", boolV x.blocked), ("confirmed", boolV x.confirmed)]

theorem enc_inj {x y : Mb} (h : enc x = enc y) : x = y := by
  prove_enc_inj enc

def Fits (p : Params) (x : Mb) : Prop :=
  x.col < 6 ∧ x.rev ≤ p "maxRev" ∧ x.tseq ≤ p "maxSeq" ∧ x.dseq ≤ p "maxSeq"

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) : ∃ x, s = enc x ∧ Fits p x := by
  unfold Fits
  prove_shape

abbrev Terminal (c : Nat) : Prop := c = 4 ∨ c = 5
abbrev Finished (c : Nat) : Prop := c = 3 ∨ c = 4 ∨ c = 5
abbrev Active (c : Nat) : Prop := c = 1 ∨ c = 2

theorem step_block (p : Params) (x : Mb) (hx : Fits p x) :
    step M p (enc x) ⟨"block", []⟩ = some (enc { x with blocked := true }) := by
  have _ := hx
  kander_step_simp [enc]

theorem step_accept (p : Params) (x : Mb) (hx : Fits p x) (nc nr nt nd : Nat) (cs ok mi : Bool) :
    step M p (enc x) ⟨"accept", [enumV nc, natV nr, natV nt, natV nd, boolV cs, boolV ok, boolV mi]⟩ =
      if nc < 6 ∧ nr ≤ p "maxRev" ∧ nt ≤ p "maxSeq" ∧ nd ≤ p "maxSeq" ∧ ok = true ∧ mi = false ∧ ¬Terminal nc ∧
          ¬(x.confirmed = true ∧ Finished nc ∧ cs = true) ∧ x.rev ≤ nr ∧ x.tseq ≤ nt then
        some (enc ⟨nc, nr, nt, nd, false, false⟩) else none := by
  have _ := hx
  kander_step_simp [enc, Terminal, Finished]
  ite_close

theorem step_acceptConfirmed (p : Params) (x : Mb) (hx : Fits p x) (nc nr : Nat) (cs : Bool) :
    step M p (enc x) ⟨"acceptConfirmed", [enumV nc, natV nr, boolV cs]⟩ =
      if nc < 6 ∧ nr ≤ p "maxRev" ∧ x.confirmed = true ∧ Finished nc ∧ cs = true ∧ x.rev ≤ nr then
        some (enc { x with col := nc, rev := nr, blocked := false }) else none := by
  have _ := hx
  kander_step_simp [enc, Finished]
  ite_close

theorem step_acceptTerminal (p : Params) (x : Mb) (hx : Fits p x) (nc nr nt nd : Nat) (hr cs ok mi : Bool) :
    step M p (enc x) ⟨"acceptTerminal", [enumV nc, natV nr, natV nt, natV nd, boolV hr, boolV cs, boolV ok,
        boolV mi]⟩ =
      if nc < 6 ∧ nr ≤ p "maxRev" ∧ nt ≤ p "maxSeq" ∧ nd ≤ p "maxSeq" ∧ ok = true ∧ mi = false ∧ Terminal nc ∧
          ¬(x.confirmed = true ∧ cs = true) ∧ x.rev ≤ nr ∧ x.tseq ≤ nt then
        some (enc ⟨nc, nr, nt, if hr = true then nd else x.dseq, false, x.confirmed⟩) else none := by
  cases hr <;> kander_step_simp [enc, hx.2.2.2, Terminal] <;> ite_close

theorem step_recoverReset (p : Params) (x : Mb) (hx : Fits p x) (cc nr nt nd : Nat) (ok : Bool) :
    step M p (enc x) ⟨"recoverReset", [enumV cc, natV nr, natV nt, natV nd, boolV ok]⟩ =
      if cc < 6 ∧ nr ≤ p "maxRev" ∧ nt ≤ p "maxSeq" ∧ nd ≤ p "maxSeq" ∧ x.blocked = true ∧ Active cc ∧
          ok = true then
        some (enc ⟨1, nr, nt, nd, false, false⟩) else none := by
  have _ := hx
  kander_step_simp [enc, Active]
  ite_close

theorem step_recoverConfirm (p : Params) (x : Mb) (hx : Fits p x) (cc nr : Nat) (tr : Bool) (nt : Nat) (dr : Bool)
    (nd : Nat) :
    step M p (enc x) ⟨"recoverConfirm", [enumV cc, natV nr, boolV tr, natV nt, boolV dr, natV nd]⟩ =
      if cc < 6 ∧ nr ≤ p "maxRev" ∧ nt ≤ p "maxSeq" ∧ nd ≤ p "maxSeq" ∧ x.blocked = true ∧ Finished cc then
        some (enc ⟨cc, nr, if tr = true then nt else x.tseq, if dr = true then nd else x.dseq, false, true⟩)
      else none := by
  cases tr <;> cases dr <;> kander_step_simp [enc, hx.2.2.1, hx.2.2.2, Finished] <;> ite_close

end KanderFormal.Proofs.CoordinatorMember
