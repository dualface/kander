import KanderFormal.Proofs.ReviewRunStep

namespace KanderFormal.Proofs.ReviewRun

open KanderFormal KanderFormal.Machines.ReviewRun KanderFormal.Proofs.Scalar

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = createEvent ∨ ev = retryEvent ∨ ev = updateEvent ∨ ev = storePromptEvent ∨ ev = storeContractEvent ∨
      ev = storeEvidenceEvent ∨ ev = finalizeEvent ∨ ev = stageEvent ∨ ev = skipEvent ∨ ev = verifyEvent ∨
      ev = passSkippedEvent ∨ ev = abandonEvent := by
  simpa [reviewRunMachine] using h

theorem enum_arg {p : Params} {n : String} {k : Nat} {v : Val} (hk : M.enumSize n = some k)
    (h : Ty.conforms M p (.scalar (.enum n)) v = true) : ∃ i, v = enumV i := by
  obtain ⟨i, rfl, -⟩ := conforms_enum hk h; exact ⟨i, rfl⟩

theorem bool_list {p : Params} {names : List String} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p (boolArgs names) vs = some args) : ∃ bs : List Bool, vs = bs.map boolV ∧ bs.length = names.length := by
  obtain ⟨bs, rfl, hl⟩ := args_bools (m := M) (p := p) (ds := boolArgs names)
    (by intro d hd; simp [boolArgs] at hd; obtain ⟨n, -, rfl⟩ := hd; rfl) h
  exact ⟨bs, rfl, by simpa [boolArgs] using hl⟩

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ i c b r, e = ⟨"create", [boolV i, boolV c, boolV b, boolV r]⟩) ∨
      (∃ i c sa b r, e = ⟨"retry", [boolV i, boolV c, boolV sa, boolV b, boolV r]⟩) ∨
      (∃ tp tl te ez si, e = ⟨"update", [enumV tp, enumV tl, enumV te, boolV ez, boolV si]⟩) ∨
      (∃ sm, e = ⟨"storePrompt", [boolV sm]⟩) ∨ (∃ sm, e = ⟨"storeContract", [boolV sm]⟩) ∨
      (∃ sm, e = ⟨"storeEvidence", [boolV sm]⟩) ∨
      (∃ l ex ez ro rs inv cm si,
        e = ⟨"finalize", [enumV l, enumV ex, boolV ez, boolV ro, boolV rs, boolV inv, boolV cm, boolV si]⟩) ∨
      (∃ si g ex m ig, e = ⟨"stage", [boolV si, boolV g, boolV ex, boolV m, boolV ig]⟩) ∨
      (∃ si g ex, e = ⟨"skip", [boolV si, boolV g, boolV ex]⟩) ∨
      (∃ si g ig v, e = ⟨"verify", [boolV si, boolV g, boolV ig, boolV v]⟩) ∨
      (∃ si g, e = ⟨"passSkipped", [boolV si, boolV g]⟩) ∨
      (∃ si g d lv nc bo ns, e = ⟨"abandon", [boolV si, boolV g, boolV d, boolV lv, boolV nc, boolV bo, boolV ns]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨bs, rfl, hl⟩ := bool_list hb; match bs, hl with | [a, b, c, d], _ => exact .inl ⟨a, b, c, d, rfl⟩
  · obtain ⟨bs, rfl, hl⟩ := bool_list hb; match bs, hl with | [a, b, c, d, f], _ => exact .inr (.inl ⟨a, b, c, d, f, rfl⟩)
  · obtain ⟨v1, vs1, _, rfl, c1, h1, -⟩ := bindArgs_cons hb
    obtain ⟨v2, vs2, _, rfl, c2, h2, -⟩ := bindArgs_cons h1
    obtain ⟨v3, vs3, _, rfl, c3, h3, -⟩ := bindArgs_cons h2
    obtain ⟨bs, rfl, hl⟩ := bool_list h3
    obtain ⟨tp, rfl⟩ := enum_arg (rfl : M.enumSize "phase" = some 8) c1
    obtain ⟨tl, rfl⟩ := enum_arg (rfl : M.enumSize "launch" = some 4) c2
    obtain ⟨te, rfl⟩ := enum_arg (rfl : M.enumSize "exec" = some 6) c3
    match bs, hl with | [ez, si], _ => exact .inr (.inr (.inl ⟨tp, tl, te, ez, si, rfl⟩))
  · obtain ⟨bs, rfl, hl⟩ := bool_list hb; match bs, hl with | [a], _ => exact .inr (.inr (.inr (.inl ⟨a, rfl⟩)))
  · obtain ⟨bs, rfl, hl⟩ := bool_list hb; match bs, hl with | [a], _ => exact .inr (.inr (.inr (.inr (.inl ⟨a, rfl⟩))))
  · obtain ⟨bs, rfl, hl⟩ := bool_list hb; match bs, hl with | [a], _ => exact .inr (.inr (.inr (.inr (.inr (.inl ⟨a, rfl⟩)))))
  · obtain ⟨v1, vs1, _, rfl, c1, h1, -⟩ := bindArgs_cons hb
    obtain ⟨v2, vs2, _, rfl, c2, h2, -⟩ := bindArgs_cons h1
    obtain ⟨bs, rfl, hl⟩ := bool_list h2
    obtain ⟨l, rfl⟩ := enum_arg (rfl : M.enumSize "launch" = some 4) c1
    obtain ⟨ex, rfl⟩ := enum_arg (rfl : M.enumSize "exec" = some 6) c2
    match bs, hl with
    | [ez, ro, rs, inv, cm, si], _ => exact .inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨l, ex, ez, ro, rs, inv, cm, si, rfl⟩))))))
  · obtain ⟨bs, rfl, hl⟩ := bool_list hb
    match bs, hl with | [a, b, c, d, f], _ => exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨a, b, c, d, f, rfl⟩)))))))
  · obtain ⟨bs, rfl, hl⟩ := bool_list hb
    match bs, hl with | [a, b, c], _ => exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨a, b, c, rfl⟩))))))))
  · obtain ⟨bs, rfl, hl⟩ := bool_list hb
    match bs, hl with | [a, b, c, d], _ => exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨a, b, c, d, rfl⟩)))))))))
  · obtain ⟨bs, rfl, hl⟩ := bool_list hb
    match bs, hl with | [a, b], _ => exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨a, b, rfl⟩))))))))))
  · obtain ⟨bs, rfl, hl⟩ := bool_list hb
    match bs, hl with
    | [a, b, c, d, f, g, i], _ => exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr ⟨a, b, c, d, f, g, i, rfl⟩))))))))))

end KanderFormal.Proofs.ReviewRun
