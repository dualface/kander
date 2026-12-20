import KanderFormal.Proofs.ServerRequestSteps

namespace KanderFormal.Proofs.ServerRequest

open KanderFormal KanderFormal.Machines.ServerRequest KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = createEvent ∨ ev = answerSameEvent ∨ ev = answerEvent ∨
      ev = supersedeEvent := by
  simpa [serverRequestMachine] using h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ he sd tg pr ir, e = ⟨"create", [boolV he, boolV sd, natV tg, boolV pr, natV ir]⟩) ∨
    (∃ ho cg an ex sn wi ca,
      e = ⟨"answerSame", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩) ∨
    (∃ ho cg an ex sn wi ca,
      e = ⟨"answer", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩) ∨
    (∃ ng, e = ⟨"supersede", [natV ng]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

theorem ite_ne_none {c : Prop} [Decidable c] {α : Type} {v : α} (h : (if c then some v else none) ≠ none) : c :=
  ite_ne_none_iff.mp h

end KanderFormal.Proofs.ServerRequest
