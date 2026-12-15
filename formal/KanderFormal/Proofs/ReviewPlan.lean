import KanderFormal.Obligations
import KanderFormal.EvalLemmas
import KanderFormal.Machines.ReviewPlan

namespace KanderFormal.Proofs.ReviewPlan

open KanderFormal KanderFormal.Machines.ReviewPlan

abbrev M := reviewPlanMachine

theorem wellTyped : M.wellTyped = true := by decide

theorem allArgs_true {env : Env} : ∀ {ns : List String}, eval env (allArgs ns) = some (boolV true) →
    ∀ n ∈ ns, lookup n env.args = some (boolV true)
  | [], _, _, hn => by simp at hn
  | [_], h, _, hn => by simp only [List.mem_singleton] at hn; subst hn; simpa [allArgs, a, eval] using h
  | _ :: _ :: _, h, n, hn => by
    obtain ⟨h1, h2⟩ := eval_and_true h
    rcases List.mem_cons.mp hn with rfl | hn
    · simpa [a, eval] using h1
    · exact allArgs_true h2 n hn

theorem accepted_args {p : Params} {s s' : State} {name : String} {vs : List Val} {ev : EventDecl}
    (hev : M.findEvent name = some ev) (h : step M p s ⟨name, vs⟩ = some s') :
    ∃ args, bindArgs M p ev.args vs = some args ∧ eval ⟨M, p, s, args, []⟩ ev.guard = some (boolV true) := by
  obtain ⟨ev', args, -, hev', hargs, hg, -, -⟩ := step_accepted h
  rw [hev] at hev'; cases hev'; exact ⟨args, hargs, hg⟩

theorem bind_pairs {m : Machine} {p : Params} :
    ∀ {ds : List ArgDecl} {vs : List Val} {args : List (String × Val)}, bindArgs m p ds vs = some args →
      args = (ds.map ArgDecl.name).zip vs
  | [], _, _, h => by obtain ⟨rfl, rfl⟩ := bindArgs_nil h; rfl
  | _ :: _, _, _, h => by obtain ⟨_, _, _, rfl, -, h', rfl⟩ := bindArgs_cons h; simp [bind_pairs h']

theorem find_advance : M.findEvent "advance" = some advanceEvent := rfl
theorem find_close : M.findEvent "close" = some closeEvent := rfl
theorem find_resolve : M.findEvent "resolve" = some resolveEvent := rfl

theorem advance_facts {p : Params} {s s' : State} {at_ v1 v2 v3 v4 v5 v6 : Val}
    (h : step M p s ⟨"advance", [at_, v1, v2, v3, v4, v5, v6]⟩ = some s') :
    v1 = boolV true ∧ v2 = boolV true ∧ v3 = boolV true ∧ v4 = boolV true ∧ v5 = boolV true ∧ v6 = boolV true := by
  obtain ⟨args, hb, hg⟩ := accepted_args find_advance h
  have hf := allArgs_true (eval_and_true (eval_and_true hg).2).2
  rw [bind_pairs hb] at hf; simp [advanceEvent, advanceFacts, boolArgs, atArg, lookup] at hf; simp_all

theorem close_facts {p : Params} {s s' : State} {at_ v1 v2 v3 v4 v5 v6 v7 : Val}
    (h : step M p s ⟨"close", [at_, v1, v2, v3, v4, v5, v6, v7]⟩ = some s') :
    v1 = boolV true ∧ v2 = boolV true ∧ v3 = boolV true ∧ v4 = boolV true ∧ v5 = boolV true ∧
      v6 = boolV true ∧ v7 = boolV true := by
  obtain ⟨args, hb, hg⟩ := accepted_args find_close h
  have hf := allArgs_true (eval_and_true (eval_and_true hg).2).2
  rw [bind_pairs hb] at hf; simp [closeEvent, closeFacts, boolArgs, atArg, lookup] at hf; simp_all

theorem resolve_facts {p : Params} {s s' : State} {v1 v2 v3 v4 v5 : Val}
    (h : step M p s ⟨"resolve", [v1, v2, v3, v4, v5]⟩ = some s') :
    v1 = boolV true ∧ v2 = boolV true ∧ v3 = boolV true ∧ v4 = boolV true ∧ v5 = boolV true := by
  obtain ⟨args, hb, hg⟩ := accepted_args find_resolve h
  have hf := allArgs_true (eval_and_true hg).2
  rw [bind_pairs hb] at hf; simp [resolveEvent, resolveFacts, boolArgs, lookup] at hf; simp_all

theorem integrity_refused {p : Params} {s : State} {e : Event}
    (h : (e.name = "advance" ∧ ∃ at_ vs, e.args = at_ :: vs ∧ vs.length = 6 ∧ boolV false ∈ vs) ∨
      (e.name = "close" ∧ ∃ at_ vs, e.args = at_ :: vs ∧ vs.length = 7 ∧ boolV false ∈ vs) ∨
      (e.name = "resolve" ∧ e.args.length = 5 ∧ boolV false ∈ e.args)) :
    step M p s e = none ∧ run M p s e = (s, false) := by
  have hn : step M p s e = none := by
    cases hs : step M p s e with
    | none => rfl
    | some s' =>
      exfalso; obtain ⟨n, as⟩ := e
      rcases h with ⟨rfl, at_, vs, rfl, hl, hf⟩ | ⟨rfl, at_, vs, rfl, hl, hf⟩ | ⟨rfl, hl, hf⟩
      · match vs, hl with
        | [_, _, _, _, _, _], _ => obtain ⟨h1, h2, h3, h4, h5, h6⟩ := advance_facts hs; simp [h1, h2, h3, h4, h5, h6, boolV] at hf
      · match vs, hl with
        | [_, _, _, _, _, _, _], _ => obtain ⟨h1, h2, h3, h4, h5, h6, h7⟩ := close_facts hs; simp [h1, h2, h3, h4, h5, h6, h7, boolV] at hf
      · match as, hl with
        | [_, _, _, _, _], _ => obtain ⟨h1, h2, h3, h4, h5⟩ := resolve_facts hs; simp [h1, h2, h3, h4, h5, boolV] at hf
  exact ⟨hn, by simp [run, hn]⟩

theorem assigns_cons' {env : Env} {fn : String} {x : Expr} {as : List (String × Expr)} {us : List (String × Val)}
    (h : AssignsMatch env ((fn, x) :: as) us) :
    ∃ v us', us = (fn, v) :: us' ∧ eval env x = some v ∧ AssignsMatch env as us' := by
  cases h with | cons hv _ ht => exact ⟨_, _, rfl, hv, ht⟩

theorem find_append : M.findEvent "append" = some appendEvent := rfl
theorem find_seal : M.findEvent "seal" = some sealEvent := rfl
theorem find_admit : M.findEvent "admit" = some admitEvent := rfl

theorem eval_sealed {p : Params} {s : State} {args : List (String × Val)} (h : lookup "sealed" s = some (boolV true)) :
    eval ⟨M, p, s, args, []⟩ (notE (f "sealed")) = some (boolV false) := by
  simp [notE, f, eval, h, boolV, boolNot]

theorem arg_true {p : Params} {s : State} {args : List (String × Val)} {n : String} {c : Bool}
    (h : eval ⟨M, p, s, args, []⟩ (a n) = some (boolV c)) : lookup n args = some (boolV c) := by
  simpa [a, eval] using h

private theorem eval_or_rhs_of_false {env : Env} {x y : Expr}
    (h : eval env (orE x y) = some (boolV true)) (hx : eval env x = some (boolV false)) :
    eval env y = some (boolV true) := by
  obtain ⟨_, _, hx', hy, hc⟩ := eval_or_parts h
  rw [hx] at hx'; cases Option.some.inj hx'; simp only [Bool.false_or] at hc; exact hc ▸ hy

theorem sealed_append {p : Params} {s s' : State} {vs : List Val} (hs : lookup "sealed" s = some (boolV true))
    (h : step M p s ⟨"append", vs⟩ = some s') : ∃ rest, vs = boolV false :: boolV true :: rest := by
  obtain ⟨args, hb, hg⟩ := accepted_args find_append h
  have hy := eval_or_rhs_of_false (eval_and_true (eval_and_true (eval_and_true (eval_and_true hg).2).2).2).1 (eval_sealed hs)
  obtain ⟨hu, hw⟩ := eval_and_true hy
  have h1 := arg_true (eval_not_parts hu); have h2 := arg_true hw
  rw [bind_pairs hb] at h1 h2
  match vs with
  | v1 :: v2 :: rest => simp [appendEvent, boolArgs, appendFacts, lookup] at h1 h2; exact ⟨rest, by rw [← h1, ← h2]⟩
  | [] => simp [lookup] at h1
  | [_] => simp [appendEvent, boolArgs, appendFacts, lookup] at h2

theorem sealed_seal {p : Params} {s : State} {vs : List Val} (hs : lookup "sealed" s = some (boolV true)) :
    step M p s ⟨"seal", vs⟩ = none := by
  cases h : step M p s ⟨"seal", vs⟩ with
  | none => rfl
  | some s' =>
    obtain ⟨args, -, hg⟩ := accepted_args find_seal h
    have g := (eval_and_true (eval_and_true hg).2).1
    rw [eval_sealed hs] at g; simp [boolV] at g

theorem sealed_admit {p : Params} {s s' : State} {cas otherOp batchOnly owed : Val}
    (hs : lookup "sealed" s = some (boolV true)) (h : step M p s ⟨"admit", [cas, otherOp, batchOnly, owed]⟩ = some s') :
    otherOp = boolV true ∨ (batchOnly = boolV true ∧ owed = boolV true) := by
  obtain ⟨args, hb, hg⟩ := accepted_args find_admit h
  have hargs : args = [("cas", cas), ("otherOp", otherOp), ("batchOnly", batchOnly), ("owed", owed)] := by
    rw [bind_pairs hb]; rfl
  subst hargs
  have hy := eval_or_rhs_of_false (eval_and_true (eval_and_true hg).2).2 (eval_sealed hs)
  obtain ⟨u, w, hu, hw, hc⟩ := eval_or_parts hy
  have hu' := arg_true hu; simp only [lookup] at hu'
  cases u
  · simp only [Bool.false_or] at hc
    obtain ⟨h1, h2⟩ := eval_and_true (hc ▸ hw)
    exact .inr ⟨by simpa [lookup] using arg_true h1, by simpa [lookup] using arg_true h2⟩
  · exact .inl (by simpa using hu')

theorem find_addMembers : M.findEvent "addMembers" = some addMembersEvent := rfl

theorem addMembers_facts {p : Params} {s s' : State} {v1 v2 v3 v4 v5 v6 v7 v8 : Val}
    (h : step M p s ⟨"addMembers", [v1, v2, v3, v4, v5, v6, v7, v8]⟩ = some s') :
    v1 = boolV true ∧ v2 = boolV true ∧ v3 = boolV true ∧ v4 = boolV true ∧ v5 = boolV true ∧ v6 = boolV true ∧
      v7 = boolV true ∧ v8 = boolV true := by
  obtain ⟨args, hb, hg⟩ := accepted_args find_addMembers h
  have hf := allArgs_true (eval_and_true (eval_and_true hg).2).2
  rw [bind_pairs hb] at hf; simp [addMembersEvent, addMembersFacts, boolArgs, lookup] at hf; simp_all

theorem sealed_addMembers {p : Params} {s : State} {vs : List Val} (hs : lookup "sealed" s = some (boolV true)) :
    step M p s ⟨"addMembers", vs⟩ = none := by
  cases h : step M p s ⟨"addMembers", vs⟩ with
  | none => rfl
  | some s' =>
    obtain ⟨args, -, hg⟩ := accepted_args find_addMembers h
    have g := (eval_and_true (eval_and_true hg).2).1
    rw [eval_sealed hs] at g; simp [boolV] at g

theorem addMembers_refused {p : Params} {s : State} {e : Event}
    (h : e.name = "addMembers" ∧ e.args.length = 8 ∧ boolV false ∈ e.args) :
    step M p s e = none ∧ run M p s e = (s, false) := by
  have hn : step M p s e = none := by
    cases hs : step M p s e with
    | none => rfl
    | some s' =>
      exfalso; obtain ⟨n, as⟩ := e; obtain ⟨rfl, hl, hf⟩ := h
      match as, hl with
      | [_, _, _, _, _, _, _, _], _ =>
        obtain ⟨h1, h2, h3, h4, h5, h6, h7, h8⟩ := addMembers_facts hs
        simp [h1, h2, h3, h4, h5, h6, h7, h8, boolV] at hf
  exact ⟨hn, by simp [run, hn]⟩

theorem find_create : M.findEvent "create" = some createEvent := rfl

theorem create_groupFree_refused {p : Params} {s : State} {batches seal_ coversAll chain noUnplanned membersFree groupCovered : Val} :
    step M p s ⟨"create", [batches, seal_, coversAll, chain, noUnplanned, membersFree, boolV false, groupCovered]⟩ = none := by
  cases h : step M p s ⟨"create", [batches, seal_, coversAll, chain, noUnplanned, membersFree, boolV false, groupCovered]⟩ with
  | none => rfl
  | some s' =>
    obtain ⟨args, hb, hg⟩ := accepted_args find_create h
    have hf := allArgs_true (eval_and_true (eval_and_true (eval_and_true hg).2).2).2
    rw [bind_pairs hb] at hf
    have hgf := hf "groupFree" (by decide)
    simp [createEvent, createFacts, boolArgs, lookup, boolV] at hgf

theorem create_seal_groupCovered_refused {p : Params} {s : State} {batches coversAll chain noUnplanned membersFree groupFree : Val} :
    step M p s ⟨"create", [batches, boolV true, coversAll, chain, noUnplanned, membersFree, groupFree, boolV false]⟩ = none := by
  cases h : step M p s ⟨"create", [batches, boolV true, coversAll, chain, noUnplanned, membersFree, groupFree, boolV false]⟩ with
  | none => rfl
  | some s' =>
    obtain ⟨args, hb, hg⟩ := accepted_args find_create h
    have hb' := bind_pairs hb
    have hseal : eval ⟨M, p, s, args, []⟩ (notE (a "seal")) = some (boolV false) := by
      rw [hb']; simp [notE, a, eval, createEvent, createFacts, boolArgs, lookup, boolV, boolNot]
    have hy := eval_or_rhs_of_false (eval_and_true (eval_and_true (eval_and_true hg).2).2).1 hseal
    have hgc' := arg_true (eval_and_true hy).2
    rw [hb'] at hgc'; simp [createEvent, createFacts, boolArgs, lookup, boolV] at hgc'

theorem seal_groupCovered_refused {p : Params} {s : State} {cas allAssigned noDropOwed : Val} :
    step M p s ⟨"seal", [cas, allAssigned, noDropOwed, boolV false]⟩ = none := by
  cases h : step M p s ⟨"seal", [cas, allAssigned, noDropOwed, boolV false]⟩ with
  | none => rfl
  | some s' =>
    obtain ⟨args, hb, hg⟩ := accepted_args find_seal h
    have hf := allArgs_true (eval_and_true (eval_and_true hg).2).2
    rw [bind_pairs hb] at hf
    have hgc := hf "groupCovered" (by decide)
    simp [sealEvent, boolArgs, lookup, boolV] at hgc

theorem append_seal_groupCovered_refused {p : Params} {s : State}
    {owed cas binding membersActive previousClosed requirements allAssigned noDropOwed : Val} :
    step M p s ⟨"append", [boolV true, owed, cas, binding, membersActive, previousClosed, requirements, allAssigned, noDropOwed, boolV false]⟩ = none := by
  cases h : step M p s ⟨"append", [boolV true, owed, cas, binding, membersActive, previousClosed, requirements, allAssigned, noDropOwed, boolV false]⟩ with
  | none => rfl
  | some s' =>
    obtain ⟨args, hb, hg⟩ := accepted_args find_append h
    have hb' := bind_pairs hb
    have hseal : eval ⟨M, p, s, args, []⟩ (notE (a "seal")) = some (boolV false) := by
      rw [hb']; simp [notE, a, eval, appendEvent, appendFacts, boolArgs, lookup, boolV, boolNot]
    have hy := eval_or_rhs_of_false (eval_and_true (eval_and_true (eval_and_true (eval_and_true hg).2).2).2).2 hseal
    have hgc' := arg_true (eval_and_true (eval_and_true hy).2).2
    rw [hb'] at hgc'; simp [appendEvent, appendFacts, boolArgs, lookup, boolV] at hgc'

theorem find_drop : M.findEvent "drop" = some dropEvent := rfl

theorem drop_sealed_groupFree_refused {p : Params} {s : State}
    {n cas trailing withoutRuns retainRoles noUnplanned : Val}
    (hs : lookup "sealed" s = some (boolV true)) :
    step M p s ⟨"drop", [n, cas, trailing, withoutRuns, retainRoles, boolV false, noUnplanned]⟩ = none := by
  cases h : step M p s ⟨"drop", [n, cas, trailing, withoutRuns, retainRoles, boolV false, noUnplanned]⟩ with
  | none => rfl
  | some s' =>
    obtain ⟨args, hb, hg⟩ := accepted_args find_drop h
    have hy := eval_or_rhs_of_false (eval_and_true (eval_and_true (eval_and_true (eval_and_true (eval_and_true hg).2).2).2).2).1 (eval_sealed hs)
    have hgf' := arg_true (eval_and_true hy).1
    rw [bind_pairs hb] at hgf'; simp [dropEvent, boolArgs, lookup, boolV] at hgf'

theorem drop_sealed_noUnplannedRuns_refused {p : Params} {s : State}
    {n cas trailing withoutRuns retainRoles groupFree : Val}
    (hs : lookup "sealed" s = some (boolV true)) :
    step M p s ⟨"drop", [n, cas, trailing, withoutRuns, retainRoles, groupFree, boolV false]⟩ = none := by
  cases h : step M p s ⟨"drop", [n, cas, trailing, withoutRuns, retainRoles, groupFree, boolV false]⟩ with
  | none => rfl
  | some s' =>
    obtain ⟨args, hb, hg⟩ := accepted_args find_drop h
    have hy := eval_or_rhs_of_false (eval_and_true (eval_and_true (eval_and_true (eval_and_true (eval_and_true hg).2).2).2).2).1 (eval_sealed hs)
    have hnu' := arg_true (eval_and_true hy).2
    rw [bind_pairs hb] at hnu'; simp [dropEvent, boolArgs, lookup, boolV] at hnu'

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ (lookup "planned" s = some (boolV false) → s = initial M p)

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = createEvent ∨ ev = extendEvent ∨ ev ∈ [admitEvent, appendEvent, sealEvent, rebindEvent, syncEvent, retargetEvent, addMembersEvent,
      dropEvent, releaseEvent, resolveEvent, runEvent, advanceEvent, aggregateEvent, closeEvent] := by
  simpa [M, reviewPlanMachine] using h

theorem planned_guard {ev : EventDecl}
    (h : ev ∈ [admitEvent, appendEvent, sealEvent, rebindEvent, syncEvent, retargetEvent, addMembersEvent, dropEvent, releaseEvent,
      resolveEvent, runEvent, advanceEvent, aggregateEvent, closeEvent]) :
    ∃ g, ev.guard = .and (f "planned") g ∧ ∀ x, ("planned", x) ∉ ev.assigns := by
  simp only [List.mem_cons, List.not_mem_nil, or_false] at h
  rcases h with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    exact ⟨_, rfl, by simp [admitEvent, appendEvent, sealEvent, rebindEvent, syncEvent, retargetEvent, addMembersEvent, dropEvent,
      releaseEvent, resolveEvent, runEvent, advanceEvent, aggregateEvent, closeEvent]⟩

theorem lookup_names {s : State} {f : String} (hn : s.map Prod.fst = M.fields.map FieldDecl.name)
    (hf : f ∈ M.fields.map FieldDecl.name) : ∃ v, lookup f s = some v :=
  lookup_some_of_mem (hn ▸ hf)

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s) (h : step M p s e = some s') :
    Inv p s' := by
  obtain ⟨hc, hinit⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨ev, args, us, hev, hargs, hg, hu, rfl⟩ := step_accepted h
  rcases events_cases (lookup_map_mem hev) with rfl | rfl | hin
  · intro hp
    have hm := evalAssigns_spec hu; simp only [createEvent] at hm
    obtain ⟨v1, us1, rfl, h1, -⟩ := assigns_cons' hm
    obtain ⟨w, hw⟩ := lookup_names hc.1 (f := "planned") (by decide)
    rw [lookup_applyUpdates, hw] at hp
    simp only [eval, tt] at h1; cases h1; simp [lookup, boolV] at hp
  · intro hp
    have hm := evalAssigns_spec hu; simp only [extendEvent] at hm; cases hm
    have : applyUpdates s [] = s := by simp [applyUpdates, lookup]
    rw [this] at hp ⊢; exact hinit hp
  · intro hp
    obtain ⟨g, hgd, hna⟩ := planned_guard hin; rw [hgd] at hg
    have hs : lookup "planned" s = some (boolV true) := by simpa [f, eval] using (eval_and_true hg).1
    rw [step_unassigned_unchanged h hev hna, hs] at hp; simp [boolV] at hp

def cert : SafetyCert M where
  Inv := Inv
  init := fun p => ⟨initial_conforms wellTyped p, fun _ => rfl⟩
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem step_keeps_planned {p : Params} {s s' : State} {e : Event} {ev : EventDecl}
    (hev : M.findEvent e.name = some ev) (hna : ∀ x, ("planned", x) ∉ ev.assigns)
    (hp : lookup "planned" s = some (boolV true)) (hs : step M p s e = some s') :
    lookup "planned" s' = some (boolV true) := by
  rw [step_unassigned_unchanged hs hev hna, hp]

theorem create_post {p : Params} {nb : Nat} {sealFlag cAll ch noUnp mFree gFree gCov : Bool} {s' : State}
    (h : step M p (initial M p)
      ⟨"create", [natV nb, boolV sealFlag, boolV cAll, boolV ch, boolV noUnp, boolV mFree, boolV gFree, boolV gCov]⟩ =
      some s') :
    lookup "planned" s' = some (boolV true) ∧
    lookup "sealed" s' = some (boolV sealFlag) ∧
    noUnp = true ∧ gFree = true ∧ (sealFlag = true → gCov = true) := by
  have hNoUnp : noUnp = true := by
    cases noUnp with
    | true => rfl
    | false =>
      obtain ⟨args, hb, hg⟩ := accepted_args find_create h
      have hf := allArgs_true (eval_and_true (eval_and_true (eval_and_true hg).2).2).2
      rw [bind_pairs hb] at hf; have hnu := hf "noUnplannedRuns" (by decide)
      simp [createEvent, createFacts, boolArgs, lookup, boolV] at hnu
  have hGFree : gFree = true := by
    cases gFree with
    | true => rfl
    | false => rw [create_groupFree_refused] at h; cases h
  have hGCov : sealFlag = true → gCov = true := by
    intro hS; subst hS
    cases gCov with
    | true => rfl
    | false => rw [create_seal_groupCovered_refused] at h; cases h
  obtain ⟨ev, args, us, hev, hargs, _, hu, rfl⟩ := step_accepted h
  rw [find_create] at hev; cases hev
  have hm := evalAssigns_spec hu; simp only [createEvent] at hm
  obtain ⟨_, _, rfl, h1, hm1⟩ := assigns_cons' hm
  obtain ⟨_, _, rfl, h2, hm2⟩ := assigns_cons' hm1
  obtain ⟨v3, _, rfl, _, hm3⟩ := assigns_cons' hm2
  cases hm3
  simp only [eval, tt] at h1; cases h1
  simp only [a, eval, bind_pairs hargs, createEvent, createFacts, boolArgs] at h2; cases h2
  exact ⟨by rw [lookup_applyUpdates]; simp [initial, M, reviewPlanMachine, lookup],
    by rw [lookup_applyUpdates]; simp [initial, M, reviewPlanMachine, lookup], hNoUnp, hGFree, hGCov⟩

theorem addMembers_post {p : Params} {s s' : State} {b : Bool} {vs : List Val}
    (_hp : lookup "planned" s = some (boolV true))
    (hs : lookup "sealed" s = some (boolV b))
    (h : step M p s ⟨"addMembers", vs⟩ = some s') :
    b = false ∧ s' = s := by
  have hb : b = false := by cases b; rfl; rw [sealed_addMembers hs] at h; cases h
  obtain ⟨ev, _, _, hev, _, _, hu, rfl⟩ := step_accepted h
  rw [find_addMembers] at hev; cases hev
  have hm := evalAssigns_spec hu; simp only [addMembersEvent] at hm; cases hm
  exact ⟨hb, by simp [applyUpdates, lookup]⟩

theorem append_post {p : Params} {s s' : State} {b sealFlag owed v1 v2 v3 v4 v5 v6 v7 gCov : Bool}
    (hp : lookup "planned" s = some (boolV true))
    (hs : lookup "sealed" s = some (boolV b))
    (h : step M p s
      ⟨"append", [boolV sealFlag, boolV owed, boolV v1, boolV v2, boolV v3, boolV v4, boolV v5, boolV v6, boolV v7, boolV gCov]⟩ =
      some s') :
    lookup "planned" s' = some (boolV true) ∧
    lookup "sealed" s' = some (boolV (b || sealFlag)) ∧
    (sealFlag = true → gCov = true) := by
  have hPl := step_keeps_planned find_append (by simp [appendEvent]) hp h
  have hCov : sealFlag = true → gCov = true := by
    intro hS; subst hS
    cases gCov with
    | true => rfl
    | false => rw [append_seal_groupCovered_refused] at h; cases h
  obtain ⟨ev, _, _, hev, hargs, _, hu, rfl⟩ := step_accepted h
  rw [find_append] at hev; cases hev
  have hm := evalAssigns_spec hu; simp only [appendEvent] at hm
  obtain ⟨_, _, rfl, _, hm1⟩ := assigns_cons' hm
  obtain ⟨_, _, rfl, _, hm2⟩ := assigns_cons' hm1
  obtain ⟨_, _, rfl, _, hm3⟩ := assigns_cons' hm2
  obtain ⟨_, _, rfl, h4, hm4⟩ := assigns_cons' hm3
  cases hm4
  simp only [orE, f, a, eval, hs, bind_pairs hargs, appendEvent, appendFacts, boolArgs, boolOr, boolV] at h4; cases h4
  exact ⟨hPl, by rw [lookup_applyUpdates, hs]; simp [lookup, boolV], hCov⟩

theorem seal_post {p : Params} {s s' : State} {b cas allA noDrop gCov : Bool}
    (hp : lookup "planned" s = some (boolV true))
    (hs : lookup "sealed" s = some (boolV b))
    (h : step M p s ⟨"seal", [boolV cas, boolV allA, boolV noDrop, boolV gCov]⟩ = some s') :
    lookup "planned" s' = some (boolV true) ∧
    lookup "sealed" s' = some (boolV true) ∧
    gCov = true := by
  have hPl := step_keeps_planned find_seal (by simp [sealEvent]) hp h
  have hCov : gCov = true := by
    cases gCov with
    | true => rfl
    | false => rw [seal_groupCovered_refused] at h; cases h
  obtain ⟨ev, _, _, hev, _, _, hu, rfl⟩ := step_accepted h
  rw [find_seal] at hev; cases hev
  have hm := evalAssigns_spec hu; simp only [sealEvent] at hm
  obtain ⟨_, _, rfl, h1, hm1⟩ := assigns_cons' hm; cases hm1
  simp only [eval, tt] at h1; cases h1
  exact ⟨hPl, by rw [lookup_applyUpdates, hs]; simp [lookup, boolV], hCov⟩

theorem drop_post {p : Params} {s s' : State} {b cas tr wr rr gf nu : Bool} {n : Nat}
    (hp : lookup "planned" s = some (boolV true))
    (hs : lookup "sealed" s = some (boolV b))
    (h : step M p s
      ⟨"drop", [natV n, boolV cas, boolV tr, boolV wr, boolV rr, boolV gf, boolV nu]⟩ = some s') :
    lookup "planned" s' = some (boolV true) ∧
    lookup "sealed" s' = some (boolV false) ∧
    (b = true → gf = true ∧ nu = true) := by
  have hPl := step_keeps_planned find_drop (by simp [dropEvent]) hp h
  have hReopen : b = true → gf = true ∧ nu = true := by
    intro hb; subst hb
    exact ⟨(by cases gf with | true => rfl | false => rw [drop_sealed_groupFree_refused hs] at h; cases h),
      (by cases nu with | true => rfl | false => rw [drop_sealed_noUnplannedRuns_refused hs] at h; cases h)⟩
  obtain ⟨ev, _, _, hev, _, _, hu, rfl⟩ := step_accepted h
  rw [find_drop] at hev; cases hev
  have hm := evalAssigns_spec hu; simp only [dropEvent] at hm
  obtain ⟨_, _, rfl, _, hm1⟩ := assigns_cons' hm
  obtain ⟨_, _, rfl, h2, hm2⟩ := assigns_cons' hm1
  obtain ⟨_, _, rfl, _, hm3⟩ := assigns_cons' hm2
  obtain ⟨_, _, rfl, _, hm4⟩ := assigns_cons' hm3
  cases hm4
  simp only [eval, ff] at h2; cases h2
  exact ⟨hPl, by rw [lookup_applyUpdates, hs]; simp [lookup], hReopen⟩

end KanderFormal.Proofs.ReviewPlan
