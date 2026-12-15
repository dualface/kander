import KanderFormal.Proofs.ServerRequestSteps

namespace KanderFormal.Proofs.ServerRequest

open KanderFormal KanderFormal.Machines.ServerRequest KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = bindEvent ∨ ev = createEvent ∨ ev = recreateEvent ∨ ev = answerSameEvent ∨ ev = answerEvent ∨
      ev = supersedeEvent ∨ ev = prepareEvent ∨ ev = completeEvent := by
  simpa [serverRequestMachine] using h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ tk ir ca, e = ⟨"bind", [boolV tk, natV ir, natV ca]⟩) ∨
    (∃ he sd tg pr ir, e = ⟨"create", [boolV he, boolV sd, natV tg, boolV pr, natV ir]⟩) ∨
    (∃ he sd tg ca sm, e = ⟨"recreate", [boolV he, boolV sd, natV tg, natV ca, boolV sm]⟩) ∨
    (∃ ho cg an ex sn wi ca,
      e = ⟨"answerSame", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩) ∨
    (∃ ho cg an ex sn wi ca,
      e = ⟨"answer", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩) ∨
    (∃ ng, e = ⟨"supersede", [natV ng]⟩) ∨
    (∃ un ho cg wi ca ma, e = ⟨"prepare", [boolV un, boolV ho, natV cg, boolV wi, natV ca, boolV ma]⟩) ∨
    (∃ co fo im cg, e = ⟨"complete", [boolV co, boolV fo, boolV im, natV cg]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

theorem ite_ne_none {c : Prop} [Decidable c] {α : Type} {v : α} (h : (if c then some v else none) ≠ none) : c :=
  ite_ne_none_iff.mp h

end KanderFormal.Proofs.ServerRequest
