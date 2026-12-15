import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ServerProposal

namespace KanderFormal.Proofs.ServerProposal

open KanderFormal KanderFormal.Machines.ServerProposal KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := serverProposalMachine

theorem wellTyped : M.wellTyped = true := by decide

def enc (n : Nat) : State := [("count", natV n)]

theorem enc_inj {x y : Nat} (h : enc x = enc y) : x = y := by
  simp [enc, natV] at h; exact h

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) : ∃ n, s = enc n ∧ n ≤ p "maxCount" := by
  obtain ⟨hn, hc⟩ := h
  match s, hn with
  | [(_, v)], hn =>
    simp [serverProposalMachine] at hn; subst hn
    obtain ⟨n, rfl, hn⟩ := conforms_field_nat hc (by rfl) (rfl : M.fieldTy "count" = some (.scalar (.nat "maxCount")))
    exact ⟨n, rfl, hn⟩

theorem step_admit (p : Params) (n : Nat) :
    step M p (enc n) ⟨"admit", []⟩ = if n = 0 ∧ 1 ≤ p "maxCount" then some (enc 1) else none := by
  kander_step_simp [enc]

theorem step_repeat (p : Params) (n : Nat) :
    step M p (enc n) ⟨"repeat", []⟩ = if 1 ≤ n then some (enc n) else none := by
  kander_step_simp [enc]

theorem step_lookup (p : Params) (n : Nat) :
    step M p (enc n) ⟨"lookup", []⟩ = if n = 1 then some (enc n) else none := by
  kander_step_simp [enc]

theorem admit_spec (p : Params) (n : Nat) :
    step M p (enc n) ⟨"admit", []⟩ ≠ none ↔ n = 0 ∧ 1 ≤ p "maxCount" := by
  rw [step_admit, ite_ne_none_iff]

theorem admit_result (p : Params) (n : Nat) {s' : State} (h : step M p (enc n) ⟨"admit", []⟩ = some s') :
    s' = enc 1 := by
  rw [step_admit] at h
  exact (ite_some_enc h).2

theorem admit_once (p : Params) (n : Nat) {s' : State} (h : step M p (enc n) ⟨"admit", []⟩ = some s') :
    step M p s' ⟨"admit", []⟩ = none ∧ step M p s' ⟨"repeat", []⟩ ≠ none ∧ step M p s' ⟨"lookup", []⟩ ≠ none := by
  rw [admit_result p n h, step_admit, step_repeat, step_lookup]
  simp

theorem admit_repeat_exclusive (p : Params) (n : Nat) :
    step M p (enc n) ⟨"admit", []⟩ ≠ none → step M p (enc n) ⟨"repeat", []⟩ = none := by
  rw [admit_spec, step_repeat]
  rintro ⟨h0, -⟩
  simp [h0]

theorem repeat_spec (p : Params) (n : Nat) :
    step M p (enc n) ⟨"repeat", []⟩ ≠ none ↔ 1 ≤ n := by
  rw [step_repeat, ite_ne_none_iff]

theorem lookup_spec (p : Params) (n : Nat) :
    step M p (enc n) ⟨"lookup", []⟩ ≠ none ↔ n = 1 := by
  rw [step_lookup, ite_ne_none_iff]

theorem lookup_ambiguous (p : Params) (n : Nat) (h : 2 ≤ n) : step M p (enc n) ⟨"lookup", []⟩ = none := by
  rw [step_lookup]; simp; omega

theorem ambiguous_not_admitted (p : Params) (n : Nat) (h : 1 ≤ n) : step M p (enc n) ⟨"admit", []⟩ = none := by
  rw [step_admit]; simp; omega

def Inv (p : Params) (s : State) : Prop := M.StateConforms p s ∧ ∀ n, s = enc n → n ≤ 1

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun n hn => ?_⟩
  have : n = 0 := enc_inj (hn.symm.trans rfl)
  omega

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨n, rfl, hn⟩ := shape hc
  have hle := hp n rfl
  intro m hm; subst hm
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨name, vs⟩ := e
  simp only at hname hb
  subst hname
  have hcases : ev = admitEvent ∨ ev = repeatEvent ∨ ev = lookupEvent := by simpa [serverProposalMachine] using hmem
  rcases hcases with rfl | rfl | rfl
  · unpack_bindArgs hb; dsimp only [admitEvent] at h; unpack_step step_admit at h; omega
  · unpack_bindArgs hb; dsimp only [repeatEvent] at h; unpack_step step_repeat at h; omega
  · unpack_bindArgs hb; dsimp only [lookupEvent] at h; unpack_step step_lookup at h; omega

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem reachable_unique {p : Params} {n : Nat} (h : Reachable M p (enc n)) : n ≤ 1 :=
  (reachable_inv h).2 n rfl

end KanderFormal.Proofs.ServerProposal
