import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.IssueResultSave

namespace KanderFormal.Proofs.IssueResultSave

open KanderFormal KanderFormal.Machines.IssueResultSave KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := issueResultSaveMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Rq where
  rev : Nat

def enc (x : Rq) : State := [("rev", natV x.rev)]

theorem enc_inj {x y : Rq} (h : enc x = enc y) : x = y := by prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) : ∃ x, s = enc x ∧ x.rev ≤ p "maxRev" := by
  prove_shape

theorem step_read (p : Params) (x : Rq) (found : Bool) :
    step M p (enc x) ⟨"read", [boolV found]⟩ = if found = false ∨ x.rev ≠ 0 then some (enc x) else none := by
  kander_step_simp [enc]; try ite_close

theorem step_save (p : Params) (x : Rq) (work : Bool) (expected : Nat) (room upd tx : Bool) :
    step M p (enc x) ⟨"save", [boolV work, natV expected, boolV room, boolV upd, boolV tx]⟩ =
      if expected ≤ p "maxRev" ∧ x.rev + 1 ≤ p "maxRev" ∧ work = true ∧ expected = x.rev ∧ room = true ∧
          upd = true ∧ tx = true then some (enc ⟨x.rev + 1⟩) else none := by
  kander_step_simp [enc]; try ite_close

theorem step_replay (p : Params) (x : Rq) : step M p (enc x) ⟨"replay", []⟩ = some (enc x) := by
  kander_step_simp [enc]

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) : ev = readEvent ∨ ev = saveEvent ∨ ev = replayEvent := by
  simpa [issueResultSaveMachine] using h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ fo, e = ⟨"read", [boolV fo]⟩) ∨ (∃ wk ex rm up tx, e = ⟨"save", [boolV wk, natV ex, boolV rm, boolV up, boolV tx]⟩) ∨
      e = ⟨"replay", []⟩ := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl <;> (unpack_bindArgs hb; close_accepted)

theorem rev_step {p : Params} {x y : Rq} {e : Event} (h : step M p (enc x) e = some (enc y)) :
    y.rev = x.rev ∨ y.rev = x.rev + 1 := by
  rcases accepted_cases h with ⟨fo, rfl⟩ | ⟨wk, ex, rm, up, tx, rfl⟩ | rfl
  · unpack_step step_read at h; exact .inl rfl
  · unpack_step step_save at h; exact .inr rfl
  · rw [step_replay] at h; cases enc_inj (Option.some.inj h); exact .inl rfl

theorem save_spec (p : Params) (x : Rq) (wk : Bool) (ex : Nat) (rm up tx : Bool) :
    step M p (enc x) ⟨"save", [boolV wk, natV ex, boolV rm, boolV up, boolV tx]⟩ ≠ none ↔
      ex ≤ p "maxRev" ∧ x.rev + 1 ≤ p "maxRev" ∧ wk = true ∧ ex = x.rev ∧ rm = true ∧ up = true ∧ tx = true := by
  rw [step_save, ite_ne_none_iff]

theorem save_result (p : Params) (x : Rq) (wk : Bool) (ex : Nat) (rm up tx : Bool) {s' : State}
    (h : step M p (enc x) ⟨"save", [boolV wk, natV ex, boolV rm, boolV up, boolV tx]⟩ = some s') :
    s' = enc ⟨x.rev + 1⟩ := by
  rw [step_save] at h; exact (ite_some_enc h).2

theorem save_refused (p : Params) (x : Rq) (wk : Bool) (ex : Nat) (rm up tx : Bool) :
    (wk = false → step M p (enc x) ⟨"save", [boolV wk, natV ex, boolV rm, boolV up, boolV tx]⟩ = none) ∧
    (ex ≠ x.rev → step M p (enc x) ⟨"save", [boolV wk, natV ex, boolV rm, boolV up, boolV tx]⟩ = none) ∧
    (rm = false → step M p (enc x) ⟨"save", [boolV wk, natV ex, boolV rm, boolV up, boolV tx]⟩ = none) ∧
    (up = false → step M p (enc x) ⟨"save", [boolV wk, natV ex, boolV rm, boolV up, boolV tx]⟩ = none) ∧
    (tx = false → step M p (enc x) ⟨"save", [boolV wk, natV ex, boolV rm, boolV up, boolV tx]⟩ = none) := by
  refine ⟨fun hn => ?_, fun hn => ?_, fun hn => ?_, fun hn => ?_, fun hn => ?_⟩ <;>
    (rw [step_save]; apply ite_none; intro ⟨_, _, c3, c4, c5, c6, c7⟩; simp_all)

theorem save_ceiling (p : Params) (x : Rq) (wk : Bool) (ex : Nat) (rm up tx : Bool) (h : x.rev = p "maxRev") :
    step M p (enc x) ⟨"save", [boolV wk, natV ex, boolV rm, boolV up, boolV tx]⟩ = none := by
  rw [step_save]; apply ite_none; intro c; have := c.2.1; omega

theorem replay_keeps (p : Params) (x : Rq) : step M p (enc x) ⟨"replay", []⟩ = some (enc x) := step_replay p x

theorem read_spec (p : Params) (x : Rq) (fo : Bool) :
    step M p (enc x) ⟨"read", [boolV fo]⟩ ≠ none ↔ (fo = false ∨ x.rev ≠ 0) := by
  rw [step_read, ite_ne_none_iff]

theorem read_refused (p : Params) (x : Rq) (h : x.rev = 0) :
    step M p (enc x) ⟨"read", [boolV true]⟩ = none := by
  rw [step_read]; simp [h]

def Inv (p : Params) (s : State) : Prop := M.StateConforms p s

theorem init (p : Params) : Inv p (initial M p) := initial_conforms wellTyped p

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := step_preserves_conforms hi h

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

end KanderFormal.Proofs.IssueResultSave
