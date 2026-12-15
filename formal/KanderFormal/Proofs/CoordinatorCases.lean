import KanderFormal.Proofs.CoordinatorStep

namespace KanderFormal.Proofs.Coordinator

open KanderFormal KanderFormal.Machines.Coordinator KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = claimEvent ∨ ev = reconcileEvent ∨ ev = recoverEvent ∨ ev = removeMemberEvent := by
  simpa [coordinatorMachine] using h

theorem nat_arg {p : Params} {b : String} {v : Val} (h : Ty.conforms M p (.scalar (.nat b)) v = true) :
    ∃ n, v = natV n ∧ n ≤ p b :=
  conforms_nat h

theorem bool_arg {p : Params} {v : Val} (h : Ty.conforms M p (.scalar .bool) v = true) : ∃ b, v = boolV b :=
  conforms_bool h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ er ee sm ts rm mo mb, e = ⟨"claim", [natV er, natV ee, boolV sm, boolV ts, boolV rm, boolV mo, boolV mb]⟩) ∨
    (∃ os ts ea er sm mo mm rc rf ch ba rm,
      e = ⟨"reconcile", [boolV os, boolV ts, natV ea, natV er, boolV sm, boolV mo, boolV mm, boolV rc, boolV rf,
        boolV ch, natV ba, boolV rm]⟩) ∨
    (∃ er ee rm kn mb ex mo, e = ⟨"recover", [natV er, natV ee, boolV rm, boolV kn, boolV mb, boolV ex, boolV mo]⟩) ∨
    (∃ er ee rm kn un mb rem nd ba,
      e = ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV un, boolV mb, boolV rem, boolV nd, natV ba]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl <;> (unpack_bindArgs hb; close_accepted)

end KanderFormal.Proofs.Coordinator
