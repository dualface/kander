import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ReviewPublication

namespace KanderFormal.Proofs.ReviewPublication

open KanderFormal KanderFormal.Machines.ReviewPublication KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := reviewPublicationMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Rp where
  status : Nat
  approved : Bool
  deriving DecidableEq, Repr

def enc (x : Rp) : State :=
  [("status", enumV x.status), ("approved", boolV x.approved)]

theorem enc_inj {x y : Rp} (h : enc x = enc y) : x = y := by prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.status < 4 := by prove_shape

theorem step_prepare (p : Params) (x : Rp) (v r mv mr ms : Bool) :
    step M p (enc x) ⟨"prepare", [boolV v, boolV r, boolV mv, boolV mr, boolV ms]⟩ =
      if x.status = 0 ∧ v = true ∧ r = true ∧ mv = true ∧ mr = true ∧ ms = true then
        some (enc ⟨1, false⟩) else none := by
  kander_step_simp [enc]

theorem step_prepareRetry (p : Params) (x : Rp) (sm : Bool) :
    step M p (enc x) ⟨"prepareRetry", [boolV sm]⟩ =
      if (x.status = 1 ∨ x.status = 2) ∧ sm = true then some (enc x) else none := by
  kander_step_simp [enc]

theorem step_confirm (p : Params) (x : Rp) (dm mm rm ho gm rrm rs sa : Bool) :
    step M p (enc x)
      ⟨"confirm", [boolV dm, boolV mm, boolV rm, boolV ho, boolV gm, boolV rrm, boolV rs, boolV sa]⟩ =
      if x.status = 1 ∧ dm = true ∧ mm = true ∧ rm = true ∧ ho = true ∧ gm = true ∧
          rrm = true ∧ rs = true ∧ (x.approved = false ∨ sa = true) then
        some (enc { x with approved := true }) else none := by
  kander_step_simp [enc]

theorem step_bindPrepared (p : Params) (x : Rp) (om dm mm : Bool) :
    step M p (enc x) ⟨"bindPrepared", [boolV om, boolV dm, boolV mm]⟩ =
      if x.status = 1 ∧ om = true ∧ dm = true ∧ mm = true then some (enc x) else none := by
  kander_step_simp [enc]

theorem step_replayPublished (p : Params) (x : Rp) (om dm : Bool) :
    step M p (enc x) ⟨"replayPublished", [boolV om, boolV dm]⟩ =
      if x.status = 2 ∧ om = true ∧ dm = true then some (enc x) else none := by
  kander_step_simp [enc]

theorem step_validateMember (p : Params) (x : Rp) (rm st am : Bool) :
    step M p (enc x) ⟨"validateMember", [boolV rm, boolV st, boolV am]⟩ =
      if x.status = 1 ∧ x.approved = true ∧ rm = true ∧ st = true ∧ am = true then
        some (enc x) else none := by
  kander_step_simp [enc]

theorem step_commit (p : Params) (x : Rp) (av sc hr : Bool) :
    step M p (enc x) ⟨"commit", [boolV av, boolV sc, boolV hr]⟩ =
      if x.status = 1 ∧ x.approved = true ∧ av = true ∧ sc = true ∧ hr = true then
        some (enc { x with status := 2 }) else none := by
  kander_step_simp [enc]

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = prepareEvent ∨ ev = prepareRetryEvent ∨ ev = confirmEvent ∨ ev = bindPreparedEvent ∨
      ev = replayPublishedEvent ∨ ev = validateMemberEvent ∨ ev = commitEvent := by
  simpa [reviewPublicationMachine] using h

theorem bool_list {p : Params} {names : List String} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p (boolArgs names) vs = some args) :
    ∃ bs : List Bool, vs = bs.map boolV ∧ bs.length = names.length := by
  obtain ⟨bs, rfl, hl⟩ := args_bools (m := M) (p := p) (ds := boolArgs names)
    (by intro d hd; simp [boolArgs] at hd; obtain ⟨n, -, rfl⟩ := hd; rfl) h
  exact ⟨bs, rfl, by simpa [boolArgs] using hl⟩

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ v r mv mr ms, e = ⟨"prepare", [boolV v, boolV r, boolV mv, boolV mr, boolV ms]⟩) ∨
      (∃ sm, e = ⟨"prepareRetry", [boolV sm]⟩) ∨
      (∃ dm mm rm ho gm rrm rs sa,
        e = ⟨"confirm", [boolV dm, boolV mm, boolV rm, boolV ho, boolV gm, boolV rrm, boolV rs, boolV sa]⟩) ∨
      (∃ om dm mm, e = ⟨"bindPrepared", [boolV om, boolV dm, boolV mm]⟩) ∨
      (∃ om dm, e = ⟨"replayPublished", [boolV om, boolV dm]⟩) ∨
      (∃ rm st am, e = ⟨"validateMember", [boolV rm, boolV st, boolV am]⟩) ∨
      (∃ av sc hr, e = ⟨"commit", [boolV av, boolV sc, boolV hr]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

end KanderFormal.Proofs.ReviewPublication
