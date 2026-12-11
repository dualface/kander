import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.ReviewPublication

/-
Encoded state and step-level evaluation lemmas for `ReviewPublication`.
Every event evaluates to an explicit `if` on the state components `Rp`.
-/
namespace KanderFormal.Proofs.ReviewPublication

open KanderFormal KanderFormal.Machines.ReviewPublication KanderFormal.Proofs.Scalar

abbrev M := reviewPublicationMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- Explicit components of a publication state as seen by one member.
`status`: 0 none, 1 prepared, 2 published, 3 other. -/
structure Rp where
  status : Nat
  approved : Bool
  deriving DecidableEq, Repr

def enc (x : Rp) : State :=
  [("status", enumV x.status), ("approved", boolV x.approved)]

theorem enc_inj {x y : Rp} (h : enc x = enc y) : x = y := by
  obtain ⟨_, _⟩ := x
  obtain ⟨_, _⟩ := y
  simp [enc, enumV, boolV] at h
  obtain ⟨rfl, rfl⟩ := h
  rfl

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.status < 4 := by
  obtain ⟨hn, hc⟩ := h
  match s, hn with
  | [(_, v1), (_, v2)], hn =>
    simp [reviewPublicationMachine] at hn
    obtain ⟨rfl, rfl⟩ := hn
    obtain ⟨t1, ht1, c1⟩ := hc "status" v1 (by simp [lookup])
    obtain ⟨t2, ht2, c2⟩ := hc "approved" v2 (by simp [lookup])
    cases (rfl : M.fieldTy "status" = some (.scalar (.enum "status"))).symm.trans ht1
    cases (rfl : M.fieldTy "approved" = some (.scalar .bool)).symm.trans ht2
    obtain ⟨st, rfl, hst⟩ := conforms_enum (rfl : M.enumSize "status" = some 4) c1
    obtain ⟨ap, rfl⟩ := conforms_bool c2
    exact ⟨⟨st, ap⟩, rfl, hst⟩

theorem find_prepare : M.findEvent "prepare" = some prepareEvent := rfl
theorem find_prepareRetry : M.findEvent "prepareRetry" = some prepareRetryEvent := rfl
theorem find_confirm : M.findEvent "confirm" = some confirmEvent := rfl
theorem find_bindPrepared : M.findEvent "bindPrepared" = some bindPreparedEvent := rfl
theorem find_replayPublished : M.findEvent "replayPublished" = some replayPublishedEvent := rfl
theorem find_validateMember : M.findEvent "validateMember" = some validateMemberEvent := rfl
theorem find_commit : M.findEvent "commit" = some commitEvent := rfl

theorem size_status : M.enumSize "status" = some 4 := rfl
theorem ctors_status : M.ctorsOf "status" = some ["none", "prepared", "published", "other"] := rfl
theorem ty_status : M.fieldTy "status" = some (.scalar (.enum "status")) := rfl
theorem ty_approved : M.fieldTy "approved" = some (.scalar .bool) := rfl

macro "rp_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, find_prepare, find_prepareRetry, find_confirm, find_bindPrepared,
      find_replayPublished, find_validateMember, find_commit, size_status, ctors_status,
      ty_status, ty_approved, lookup, prepareEvent, prepareRetryEvent, confirmEvent,
      bindPreparedEvent, replayPublishedEvent, validateMemberEvent, commitEvent,
      prepareFacts, confirmFacts, bindPreparedFacts, replayPublishedFacts,
      validateMemberFacts, commitFacts, statusIs, allArgs, boolArgs, bindArgs,
      Ty.conforms, STy.conforms, eval, evalCmp, boolAnd, boolOr, boolNot, indexOf,
      enumV, boolV, f, a, tt, ff, andE, orE, notE, eq, evalAssigns, applyUpdates, enc,
      or_assoc, and_assoc, Bool.and_assoc, Bool.or_assoc, map_ite, ite_and_self,
      ite_ite_none, $ts,*])

macro "rp_close" : tactic =>
  `(tactic| ((try split) <;> (try split) <;> first | rfl | (exfalso; simp_all; done) | (simp_all; done) |
    (exfalso; simp_all; omega)))

theorem step_prepare (p : Params) (x : Rp) (v r mv mr ms : Bool) :
    step M p (enc x) ⟨"prepare", [boolV v, boolV r, boolV mv, boolV mr, boolV ms]⟩ =
      if x.status = 0 ∧ v = true ∧ r = true ∧ mv = true ∧ mr = true ∧ ms = true then
        some (enc ⟨1, false⟩) else none := by
  by_cases h0 : x.status = 0 <;> rp_simp [h0] <;> rp_close

theorem step_prepareRetry (p : Params) (x : Rp) (sm : Bool) :
    step M p (enc x) ⟨"prepareRetry", [boolV sm]⟩ =
      if (x.status = 1 ∨ x.status = 2) ∧ sm = true then some (enc x) else none := by
  by_cases h1 : x.status = 1 <;> by_cases h2 : x.status = 2 <;> rp_simp [h1, h2] <;> rp_close

theorem step_confirm (p : Params) (x : Rp) (dm mm rm ho gm rrm rs sa : Bool) :
    step M p (enc x)
      ⟨"confirm", [boolV dm, boolV mm, boolV rm, boolV ho, boolV gm, boolV rrm, boolV rs, boolV sa]⟩ =
      if x.status = 1 ∧ dm = true ∧ mm = true ∧ rm = true ∧ ho = true ∧ gm = true ∧
          rrm = true ∧ rs = true ∧ (x.approved = false ∨ sa = true) then
        some (enc { x with approved := true }) else none := by
  by_cases h1 : x.status = 1 <;> cases ha : x.approved <;> rp_simp [h1, ha] <;> rp_close

theorem step_bindPrepared (p : Params) (x : Rp) (om dm mm : Bool) :
    step M p (enc x) ⟨"bindPrepared", [boolV om, boolV dm, boolV mm]⟩ =
      if x.status = 1 ∧ om = true ∧ dm = true ∧ mm = true then some (enc x) else none := by
  by_cases h1 : x.status = 1 <;> rp_simp [h1] <;> rp_close

theorem step_replayPublished (p : Params) (x : Rp) (om dm : Bool) :
    step M p (enc x) ⟨"replayPublished", [boolV om, boolV dm]⟩ =
      if x.status = 2 ∧ om = true ∧ dm = true then some (enc x) else none := by
  by_cases h2 : x.status = 2 <;> rp_simp [h2] <;> rp_close

theorem step_validateMember (p : Params) (x : Rp) (rm st am : Bool) :
    step M p (enc x) ⟨"validateMember", [boolV rm, boolV st, boolV am]⟩ =
      if x.status = 1 ∧ x.approved = true ∧ rm = true ∧ st = true ∧ am = true then
        some (enc x) else none := by
  by_cases h1 : x.status = 1 <;> cases ha : x.approved <;> rp_simp [h1, ha] <;> rp_close

theorem step_commit (p : Params) (x : Rp) (av sc hr : Bool) :
    step M p (enc x) ⟨"commit", [boolV av, boolV sc, boolV hr]⟩ =
      if x.status = 1 ∧ x.approved = true ∧ av = true ∧ sc = true ∧ hr = true then
        some (enc { x with status := 2 }) else none := by
  by_cases h1 : x.status = 1 <;> cases ha : x.approved <;> rp_simp [h1, ha] <;> rp_close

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
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨bs, rfl, hl⟩ := bool_list (names := prepareFacts) hb
    match bs, hl with
    | [v, r, mv, mr, ms], _ => exact .inl ⟨v, r, mv, mr, ms, rfl⟩
  · obtain ⟨bs, rfl, hl⟩ := bool_list (names := ["sameMaterial"]) hb
    match bs, hl with
    | [sm], _ => exact .inr (.inl ⟨sm, rfl⟩)
  · obtain ⟨bs, rfl, hl⟩ := bool_list (names := confirmFacts ++ ["sameApproval"]) hb
    match bs, hl with
    | [dm, mm, rm, ho, gm, rrm, rs, sa], _ =>
      exact .inr (.inr (.inl ⟨dm, mm, rm, ho, gm, rrm, rs, sa, rfl⟩))
  · obtain ⟨bs, rfl, hl⟩ := bool_list (names := bindPreparedFacts) hb
    match bs, hl with
    | [om, dm, mm], _ => exact .inr (.inr (.inr (.inl ⟨om, dm, mm, rfl⟩)))
  · obtain ⟨bs, rfl, hl⟩ := bool_list (names := replayPublishedFacts) hb
    match bs, hl with
    | [om, dm], _ => exact .inr (.inr (.inr (.inr (.inl ⟨om, dm, rfl⟩))))
  · obtain ⟨bs, rfl, hl⟩ := bool_list (names := validateMemberFacts) hb
    match bs, hl with
    | [rm, st, am], _ => exact .inr (.inr (.inr (.inr (.inr (.inl ⟨rm, st, am, rfl⟩)))))
  · obtain ⟨bs, rfl, hl⟩ := bool_list (names := commitFacts) hb
    match bs, hl with
    | [av, sc, hr], _ => exact .inr (.inr (.inr (.inr (.inr (.inr ⟨av, sc, hr, rfl⟩)))))

end KanderFormal.Proofs.ReviewPublication
