import KanderFormal.Proofs.ReviewFindingsStep

namespace KanderFormal.Proofs.ReviewFindings

open KanderFormal KanderFormal.Machines.ReviewFindings KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = openEvent ∨ ev = closeEvent ∨ ev = interpretEvent ∨ ev = mapLegacyEvent ∨ ev = assignEvent := by
  simpa [reviewFindingsMachine] using h

theorem enum_arg {p : Params} {n : String} {k : Nat} {v : Val} (hk : M.enumSize n = some k)
    (h : Ty.conforms M p (.scalar (.enum n)) v = true) : ∃ i, v = enumV i := by
  obtain ⟨i, rfl, -⟩ := conforms_enum hk h; exact ⟨i, rfl⟩

theorem bool_list {p : Params} {names : List String} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p (boolArgs names) vs = some args) : ∃ bs : List Bool, vs = bs.map boolV ∧ bs.length = names.length := by
  obtain ⟨bs, rfl, hl⟩ := args_bools (m := M) (p := p) (ds := boolArgs names)
    (by intro d hd; simp [boolArgs] at hd; obtain ⟨n, -, rfl⟩ := hd; rfl) h
  exact ⟨bs, rfl, by simpa [boolArgs] using hl⟩

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ sc st fe co, e = ⟨"open", [enumV sc, boolV st, boolV fe, boolV co]⟩) ∨
      e = ⟨"close", []⟩ ∨
      (∃ v sa l, e = ⟨"interpret", [boolV v, boolV sa, boolV l]⟩) ∨
      (∃ v sa l, e = ⟨"mapLegacy", [boolV v, boolV sa, boolV l]⟩) ∨
      (∃ pv l c m ac o sa, e = ⟨"assign", [boolV pv, boolV l, boolV c, boolV m, boolV ac, boolV o, boolV sa]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl <;> (unpack_bindArgs hb; close_accepted)

end KanderFormal.Proofs.ReviewFindings
