import KanderFormal.Proofs.CoordinatorMemberStep

namespace KanderFormal.Proofs.CoordinatorMember

open KanderFormal KanderFormal.Machines.CoordinatorMember KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = acceptEvent ∨ ev = acceptConfirmedEvent ∨ ev = acceptTerminalEvent ∨ ev = blockEvent ∨
      ev = recoverResetEvent ∨ ev = recoverConfirmEvent := by
  simpa [coordMemberMachine] using h

theorem nat_arg {p : Params} {b : String} {v : Val} (h : Ty.conforms M p (.scalar (.nat b)) v = true) :
    ∃ n, v = natV n ∧ n ≤ p b :=
  conforms_nat h

theorem bool_arg {p : Params} {v : Val} (h : Ty.conforms M p (.scalar .bool) v = true) : ∃ b, v = boolV b :=
  conforms_bool h

theorem col_arg {p : Params} {v : Val} (h : Ty.conforms M p (.scalar (.enum "col")) v = true) :
    ∃ i, v = enumV i ∧ i < 6 :=
  conforms_enum (rfl : M.enumSize "col" = some 6) h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ nc nr nt nd cs ok mi,
      e = ⟨"accept", [enumV nc, natV nr, natV nt, natV nd, boolV cs, boolV ok, boolV mi]⟩) ∨
    (∃ nc nr cs, e = ⟨"acceptConfirmed", [enumV nc, natV nr, boolV cs]⟩) ∨
    (∃ nc nr nt nd hr cs ok mi,
      e = ⟨"acceptTerminal", [enumV nc, natV nr, natV nt, natV nd, boolV hr, boolV cs, boolV ok, boolV mi]⟩) ∨
    e = ⟨"block", []⟩ ∨
    (∃ cc nr nt nd ok, e = ⟨"recoverReset", [enumV cc, natV nr, natV nt, natV nd, boolV ok]⟩) ∨
    (∃ cc nr tr nt dr nd, e = ⟨"recoverConfirm", [enumV cc, natV nr, boolV tr, natV nt, boolV dr, natV nd]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl <;> (unpack_bindArgs hb; close_accepted)

end KanderFormal.Proofs.CoordinatorMember
