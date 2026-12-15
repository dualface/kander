import KanderFormal.Proofs.ReviewDispositionStep
import KanderFormal.Proofs.ProofKit

namespace KanderFormal.Proofs.ReviewDisposition

open KanderFormal KanderFormal.Machines.ReviewDisposition KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev.assigns = [] ∨ ev = assignEvent ∨ ev = closeEvent ∨ ev = submitEvent ∨ ev = withdrawEvent := by
  change ev ∈ [assignEvent, closeEvent, submitEvent, withdrawEvent] ++ resolutionChecks at h
  rcases List.mem_append.mp h with h | h
  · right; simpa using h
  · left; simp [resolutionChecks] at h; rcases h with rfl | rfl | rfl | rfl | rfl | rfl <;> rfl

theorem enum_arg {p : Params} {n : String} {k : Nat} {v : Val} (hk : M.enumSize n = some k)
    (h : Ty.conforms M p (.scalar (.enum n)) v = true) : ∃ i, v = enumV i := by
  obtain ⟨i, rfl, -⟩ := conforms_enum hk h; exact ⟨i, rfl⟩

theorem bool_list {p : Params} {names : List String} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p (boolArgs names) vs = some args) : ∃ bs : List Bool, vs = bs.map boolV ∧ bs.length = names.length := by
  obtain ⟨bs, rfl, hl⟩ := args_bools (m := M) (p := p) (ds := boolArgs names)
    (by intro d hd; simp [boolArgs] at hd; obtain ⟨n, -, rfl⟩ := hd; rfl) h
  exact ⟨bs, rfl, by simpa [boolArgs] using hl⟩

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    s' = s ∨ e = ⟨"assign", []⟩ ∨ e = ⟨"close", []⟩ ∨
      (∃ st du rf g se e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12,
        e = ⟨"submit", [enumV st, enumV du, enumV rf, boolV g, boolV se, boolV e1, boolV e2, boolV e3, boolV e4,
          boolV e5, boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩) ∨
      (∃ du rf e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12,
        e = ⟨"withdraw", [enumV du, enumV rf, boolV e1, boolV e2, boolV e3, boolV e4, boolV e5, boolV e6, boolV e7,
          boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩) := by
  obtain ⟨ev, args, us, he, hb, -, ha, hs⟩ := step_accepted h
  rcases events_cases (lookup_map_mem he) with hRead | hWrite
  · left; rw [hRead] at ha; simp [evalAssigns] at ha; subst us; simpa [applyUpdates, lookup] using hs
  right
  have hname : ev.name = e.name := lookup_map_key he
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases hWrite with rfl | rfl | rfl | rfl <;> (unpack_bindArgs hb; close_accepted)

end KanderFormal.Proofs.ReviewDisposition
