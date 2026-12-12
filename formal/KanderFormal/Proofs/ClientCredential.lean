import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.ClientCredential

/-!
Safety proofs, step lemmas, non-empty reachability witnesses, and negative
controls for `ClientCredential` (`internal/remote/credential_store.go`,
`internal/remote/remote.go`).
-/
namespace KanderFormal.Proofs.ClientCredential

open KanderFormal KanderFormal.Machines.ClientCredential KanderFormal.Proofs.Scalar

abbrev M := clientCredentialMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- Explicit state of `ClientCredential`.
`file`: 0 absent, 1 active, 2 released.
`sessionStage`: 0 empty, 1 agentOnly, 2 withRef. -/
structure Cc where
  file : Nat
  execGen : Nat
  headGen : Nat
  latestPointsHere : Bool
  lost : Bool
  delivered : Bool
  stopAttempted : Bool
  sessionStage : Nat
  retained : Bool
  replaceRetained : Bool
  deriving DecidableEq, Repr

def enc (x : Cc) : State :=
  [("file", enumV x.file), ("execGen", natV x.execGen), ("headGen", natV x.headGen),
    ("latestPointsHere", boolV x.latestPointsHere), ("lost", boolV x.lost),
    ("delivered", boolV x.delivered), ("stopAttempted", boolV x.stopAttempted),
    ("sessionStage", enumV x.sessionStage), ("retained", boolV x.retained),
    ("replaceRetained", boolV x.replaceRetained)]

theorem enc_inj {x y : Cc} (h : enc x = enc y) : x = y := by
  obtain ⟨_, _, _, _, _, _, _, _, _, _⟩ := x
  obtain ⟨_, _, _, _, _, _, _, _, _, _⟩ := y
  simp [enc, enumV, natV, boolV] at h
  obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := h
  rfl

theorem shape {pm : Params} {s : State} (h : M.StateConforms pm s) :
    ∃ x, s = enc x ∧ x.file < 3 ∧ x.execGen ≤ pm "maxGen" ∧ x.headGen ≤ pm "maxGen" ∧ x.sessionStage < 3 := by
  obtain ⟨hn, hc⟩ := h
  match s, hn with
  | [(_, v1), (_, v2), (_, v3), (_, v4), (_, v5), (_, v6), (_, v7), (_, v8), (_, v9), (_, v10)], hn =>
    simp [clientCredentialMachine] at hn
    obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := hn
    obtain ⟨t1, ht1, c1⟩ := hc "file" v1 (by simp [lookup])
    obtain ⟨t2, ht2, c2⟩ := hc "execGen" v2 (by simp [lookup])
    obtain ⟨t3, ht3, c3⟩ := hc "headGen" v3 (by simp [lookup])
    obtain ⟨t4, ht4, c4⟩ := hc "latestPointsHere" v4 (by simp [lookup])
    obtain ⟨t5, ht5, c5⟩ := hc "lost" v5 (by simp [lookup])
    obtain ⟨t6, ht6, c6⟩ := hc "delivered" v6 (by simp [lookup])
    obtain ⟨t7, ht7, c7⟩ := hc "stopAttempted" v7 (by simp [lookup])
    obtain ⟨t8, ht8, c8⟩ := hc "sessionStage" v8 (by simp [lookup])
    obtain ⟨t9, ht9, c9⟩ := hc "retained" v9 (by simp [lookup])
    obtain ⟨t10, ht10, c10⟩ := hc "replaceRetained" v10 (by simp [lookup])
    cases (rfl : M.fieldTy "file" = some (.scalar (.enum "credFile"))).symm.trans ht1
    cases (rfl : M.fieldTy "execGen" = some (.scalar (.nat "maxGen"))).symm.trans ht2
    cases (rfl : M.fieldTy "headGen" = some (.scalar (.nat "maxGen"))).symm.trans ht3
    cases (rfl : M.fieldTy "latestPointsHere" = some (.scalar .bool)).symm.trans ht4
    cases (rfl : M.fieldTy "lost" = some (.scalar .bool)).symm.trans ht5
    cases (rfl : M.fieldTy "delivered" = some (.scalar .bool)).symm.trans ht6
    cases (rfl : M.fieldTy "stopAttempted" = some (.scalar .bool)).symm.trans ht7
    cases (rfl : M.fieldTy "sessionStage" = some (.scalar (.enum "sessStage"))).symm.trans ht8
    cases (rfl : M.fieldTy "retained" = some (.scalar .bool)).symm.trans ht9
    cases (rfl : M.fieldTy "replaceRetained" = some (.scalar .bool)).symm.trans ht10
    obtain ⟨fi, rfl, hfi⟩ := conforms_enum (rfl : M.enumSize "credFile" = some 3) c1
    obtain ⟨eg, rfl, heg⟩ := conforms_nat c2
    obtain ⟨hg, rfl, hhg⟩ := conforms_nat c3
    obtain ⟨lp, rfl⟩ := conforms_bool c4
    obtain ⟨lo, rfl⟩ := conforms_bool c5
    obtain ⟨dl, rfl⟩ := conforms_bool c6
    obtain ⟨sa, rfl⟩ := conforms_bool c7
    obtain ⟨ss, rfl, hss⟩ := conforms_enum (rfl : M.enumSize "sessStage" = some 3) c8
    obtain ⟨rt, rfl⟩ := conforms_bool c9
    obtain ⟨rp, rfl⟩ := conforms_bool c10
    exact ⟨⟨fi, eg, hg, lp, lo, dl, sa, ss, rt, rp⟩, rfl, hfi, heg, hhg, hss⟩

theorem find_saveNew : M.findEvent "saveNew" = some saveNewEvent := rfl
theorem find_saveSuccessor : M.findEvent "saveSuccessor" = some saveSuccessorEvent := rfl
theorem find_mergeWrite : M.findEvent "mergeWrite" = some mergeWriteEvent := rfl
theorem find_remove : M.findEvent "remove" = some removeEvent := rfl

theorem sz_cf : M.enumSize "credFile" = some 3 := rfl
theorem sz_ss : M.enumSize "sessStage" = some 3 := rfl
theorem ct_cf : M.ctorsOf "credFile" = some ["absent", "active", "released"] := rfl
theorem ct_ss : M.ctorsOf "sessStage" = some ["empty", "agentOnly", "withRef"] := rfl
theorem ty_fi : M.fieldTy "file" = some (.scalar (.enum "credFile")) := rfl
theorem ty_eg : M.fieldTy "execGen" = some (.scalar (.nat "maxGen")) := rfl
theorem ty_hg : M.fieldTy "headGen" = some (.scalar (.nat "maxGen")) := rfl
theorem ty_lp : M.fieldTy "latestPointsHere" = some (.scalar .bool) := rfl
theorem ty_lo : M.fieldTy "lost" = some (.scalar .bool) := rfl
theorem ty_dl : M.fieldTy "delivered" = some (.scalar .bool) := rfl
theorem ty_sa : M.fieldTy "stopAttempted" = some (.scalar .bool) := rfl
theorem ty_ss : M.fieldTy "sessionStage" = some (.scalar (.enum "sessStage")) := rfl
theorem ty_rt : M.fieldTy "retained" = some (.scalar .bool) := rfl

theorem ty_rp : M.fieldTy "replaceRetained" = some (.scalar .bool) := rfl

macro "cc_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, sz_cf, sz_ss, ct_cf, ct_ss,
      ty_fi, ty_eg, ty_hg, ty_lp, ty_lo, ty_dl, ty_sa, ty_ss, ty_rt, ty_rp, lookup,
      cfLit, ssLit, cfIs, ssIs, boolArg, genArg, enumArg, f, a, tt, ff, eq, ne, lt,
      andE, orE, notE, zero, bindArgs, Ty.conforms, STy.conforms, eval, evalCmp,
      boolAnd, boolOr, boolNot, indexOf, enumV, boolV, natV, evalAssigns, applyUpdates, enc, $ts,*])

theorem step_saveNew (pm : Params) (x : Cc) (g : Nat) (same : Bool) :
    step M pm (enc x) ⟨"saveNew", [natV g, boolV same]⟩ =
      if g ≤ pm "maxGen" ∧ g ≠ 0 ∧ x.file ≠ 2 ∧ (x.file = 0 ∨ x.execGen = g) ∧
          (x.headGen < g ∨ (x.headGen = g ∧ same = true)) then
        some (enc { x with replaceRetained := false, file := 1, execGen := g, headGen := g, latestPointsHere := true })
      else none := by
  by_cases hle : g ≤ pm "maxGen"
  · by_cases hg0 : g = 0
    · cc_simp [find_saveNew, saveNewEvent, hle, hg0]
    · by_cases hf2 : x.file = 2
      · cc_simp [find_saveNew, saveNewEvent, hle, hg0, hf2]
      · by_cases hfe : x.file = 0 ∨ x.execGen = g
        · have hfeb : (decide (x.file = 0) || decide (x.execGen = g)) = true := by
            rcases hfe with h | h <;> simp [h]
          by_cases hhg : x.headGen < g ∨ (x.headGen = g ∧ same = true)
          · have hhgb : (decide (x.headGen < g) || (decide (x.headGen = g) && same)) = true := by
              rcases hhg with h | ⟨h1, h2⟩
              · simp [h]
              · simp [h1, h2]
            cc_simp [find_saveNew, saveNewEvent, hle, hg0, hf2, hfe, hfeb, hhg, hhgb]
          · have hhgb : (decide (x.headGen < g) || (decide (x.headGen = g) && same)) = false := by
              simp [not_or, not_and] at hhg
              by_cases h1 : x.headGen = g
              · have hs : same = false := by cases same <;> simp_all
                simp [h1, hs]
              · simp [hhg.1, h1]
            cc_simp [find_saveNew, saveNewEvent, hle, hg0, hf2, hfe, hfeb, hhg, hhgb]
        · have hfeb : (decide (x.file = 0) || decide (x.execGen = g)) = false := by
            simp [not_or] at hfe; simp [hfe]
          cc_simp [find_saveNew, saveNewEvent, hle, hg0, hf2, hfe, hfeb]
  · cc_simp [find_saveNew, saveNewEvent, hle]

theorem step_saveSuccessor (pm : Params) (x : Cc) (g : Nat) :
    step M pm (enc x) ⟨"saveSuccessor", [natV g]⟩ =
      if g ≤ pm "maxGen" ∧ g ≠ 0 ∧ x.headGen < g then
        some (enc { x with replaceRetained := false, headGen := g, latestPointsHere := false })
      else none := by
  by_cases hle : g ≤ pm "maxGen"
  · by_cases hg0 : g = 0 <;> by_cases hlt : x.headGen < g <;>
      cc_simp [find_saveSuccessor, saveSuccessorEvent, hle, hg0, hlt]
  · cc_simp [find_saveSuccessor, saveSuccessorEvent, hle]

theorem step_mergeWrite (pm : Params) (x : Cc) (hss : x.sessionStage < 3)
    (idOk nl nd ns : Bool) (sess : Nat) (hs : sess < 3) (sComp : Bool) :
    step M pm (enc x) ⟨"mergeWrite", [boolV idOk, boolV nl, boolV nd, boolV ns, enumV sess, boolV sComp]⟩ =
      if x.file = 1 ∧ idOk = true ∧ sComp = true then
        some (enc { x with
          replaceRetained := false, lost := x.lost || nl,
          delivered := x.delivered || nd,
          stopAttempted := x.stopAttempted || ns,
          sessionStage := if sess = 2 then 2 else if sess = 1 ∧ x.sessionStage = 0 then 1 else x.sessionStage })
      else none := by
  by_cases hf1 : x.file = 1
  · cases idOk
    · cc_simp [find_mergeWrite, mergeWriteEvent, hf1, hs]
    · cases sComp
      · cc_simp [find_mergeWrite, mergeWriteEvent, hf1, hs]
      · match sess, hs with
        | 0, _ => cc_simp [find_mergeWrite, mergeWriteEvent, hf1, hss]
        | 1, _ => by_cases hs0 : x.sessionStage = 0 <;> cc_simp [find_mergeWrite, mergeWriteEvent, hf1, hss, hs0]
        | 2, _ => cc_simp [find_mergeWrite, mergeWriteEvent, hf1, hss]
  · cc_simp [find_mergeWrite, mergeWriteEvent, hf1, hs]

theorem step_remove (pm : Params) (x : Cc) (idOk chkOk pr : Bool) :
    step M pm (enc x) ⟨"remove", [boolV idOk, boolV chkOk, boolV pr]⟩ =
      if (x.file ≠ 1 ∨ idOk = true) ∧ chkOk = true then
        some (enc { x with file := 2, retained := true, replaceRetained := !pr, latestPointsHere := false })
      else none := by
  by_cases hf1 : x.file = 1 <;> cases idOk <;> cases chkOk <;>
    cc_simp [find_remove, removeEvent, hf1]

/-! ## Accepted event decomposition -/

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = saveNewEvent ∨ ev = saveSuccessorEvent ∨ ev = mergeWriteEvent ∨ ev = removeEvent := by
  simpa [clientCredentialMachine] using h

private theorem accepted_cases {pm : Params} {s s' : State} {e : Event} (h : step M pm s e = some s') :
    (∃ g same, e = ⟨"saveNew", [natV g, boolV same]⟩) ∨
    (∃ g, e = ⟨"saveSuccessor", [natV g]⟩) ∨
    (∃ idOk nl nd ns sess sComp, sess < 3 ∧
      e = ⟨"mergeWrite", [boolV idOk, boolV nl, boolV nd, boolV ns, enumV sess, boolV sComp]⟩) ∨
    (∃ idOk chkOk pr, e = ⟨"remove", [boolV idOk, boolV chkOk, boolV pr]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl
  · obtain ⟨v1, vs1, _, rfl, c1, h1, -⟩ := bindArgs_cons hb
    obtain ⟨g, rfl, -⟩ := conforms_nat c1
    obtain ⟨v2, vs2, _, rfl, c2, h2, -⟩ := bindArgs_cons h1
    obtain ⟨same, rfl⟩ := conforms_bool c2
    obtain ⟨rfl, -⟩ := bindArgs_nil h2
    exact .inl ⟨g, same, rfl⟩
  · obtain ⟨v1, vs1, _, rfl, c1, h1, -⟩ := bindArgs_cons hb
    obtain ⟨g, rfl, -⟩ := conforms_nat c1
    obtain ⟨rfl, -⟩ := bindArgs_nil h1
    exact .inr (.inl ⟨g, rfl⟩)
  · obtain ⟨v1, vs1, _, rfl, c1, h1, -⟩ := bindArgs_cons hb
    obtain ⟨idOk, rfl⟩ := conforms_bool c1
    obtain ⟨v2, vs2, _, rfl, c2, h2, -⟩ := bindArgs_cons h1
    obtain ⟨nl, rfl⟩ := conforms_bool c2
    obtain ⟨v3, vs3, _, rfl, c3, h3, -⟩ := bindArgs_cons h2
    obtain ⟨nd, rfl⟩ := conforms_bool c3
    obtain ⟨v4, vs4, _, rfl, c4, h4, -⟩ := bindArgs_cons h3
    obtain ⟨ns, rfl⟩ := conforms_bool c4
    obtain ⟨v5, vs5, _, rfl, c5, h5, -⟩ := bindArgs_cons h4
    obtain ⟨sess, rfl, hs⟩ := conforms_enum sz_ss c5
    obtain ⟨v6, vs6, _, rfl, c6, h6, -⟩ := bindArgs_cons h5
    obtain ⟨sComp, rfl⟩ := conforms_bool c6
    obtain ⟨rfl, -⟩ := bindArgs_nil h6
    exact .inr (.inr (.inl ⟨idOk, nl, nd, ns, sess, sComp, hs, rfl⟩))
  · obtain ⟨v1, vs1, _, rfl, c1, h1, -⟩ := bindArgs_cons hb
    obtain ⟨idOk, rfl⟩ := conforms_bool c1
    obtain ⟨v2, vs2, _, rfl, c2, h2, -⟩ := bindArgs_cons h1
    obtain ⟨chkOk, rfl⟩ := conforms_bool c2
    obtain ⟨v3, vs3, _, rfl, c3, h3, -⟩ := bindArgs_cons h2
    obtain ⟨pr, rfl⟩ := conforms_bool c3
    obtain ⟨rfl, -⟩ := bindArgs_nil h3
    exact .inr (.inr (.inr ⟨idOk, chkOk, pr, rfl⟩))

private theorem ite_some_enc {c : Prop} [Decidable c] {z : Cc} {s' : State}
    (h : (if c then some (enc z) else none) = some s') : c ∧ s' = enc z := by
  split at h
  · cases h; exact ⟨‹_›, rfl⟩
  · cases h

theorem accepted_result {pm : Params} {x : Cc} {e : Event} {s' : State}
    (hss : x.sessionStage < 3) (h : step M pm (enc x) e = some s') :
    (∃ g same, e = ⟨"saveNew", [natV g, boolV same]⟩ ∧ g ≤ pm "maxGen" ∧ g ≠ 0 ∧ x.file ≠ 2 ∧
      (x.file = 0 ∨ x.execGen = g) ∧ (x.headGen < g ∨ (x.headGen = g ∧ same = true)) ∧
      s' = enc { x with replaceRetained := false, file := 1, execGen := g, headGen := g, latestPointsHere := true }) ∨
    (∃ g, e = ⟨"saveSuccessor", [natV g]⟩ ∧ g ≤ pm "maxGen" ∧ g ≠ 0 ∧ x.headGen < g ∧
      s' = enc { x with replaceRetained := false, headGen := g, latestPointsHere := false }) ∨
    (∃ idOk nl nd ns sess sComp, sess < 3 ∧
      e = ⟨"mergeWrite", [boolV idOk, boolV nl, boolV nd, boolV ns, enumV sess, boolV sComp]⟩ ∧
      x.file = 1 ∧ idOk = true ∧ sComp = true ∧
      s' = enc { x with
        replaceRetained := false, lost := x.lost || nl, delivered := x.delivered || nd, stopAttempted := x.stopAttempted || ns,
        sessionStage := if sess = 2 then 2 else if sess = 1 ∧ x.sessionStage = 0 then 1 else x.sessionStage }) ∨
    (∃ idOk chkOk pr, e = ⟨"remove", [boolV idOk, boolV chkOk, boolV pr]⟩ ∧
      (x.file ≠ 1 ∨ idOk = true) ∧ chkOk = true ∧
      s' = enc { x with file := 2, retained := true, replaceRetained := !pr, latestPointsHere := false }) := by
  rcases accepted_cases h with ⟨g, same, rfl⟩ | ⟨g, rfl⟩ | ⟨idOk, nl, nd, ns, sess, sComp, hs, rfl⟩ | ⟨idOk, chkOk, pr, rfl⟩
  · rw [step_saveNew] at h; obtain ⟨⟨c1, c2, c3, c4, c5⟩, rfl⟩ := ite_some_enc h
    exact .inl ⟨g, same, rfl, c1, c2, c3, c4, c5, rfl⟩
  · rw [step_saveSuccessor] at h; obtain ⟨⟨c1, c2, c3⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inl ⟨g, rfl, c1, c2, c3, rfl⟩)
  · rw [step_mergeWrite pm x hss idOk nl nd ns sess hs sComp] at h
    obtain ⟨⟨c1, c2, c3⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inl ⟨idOk, nl, nd, ns, sess, sComp, hs, rfl, c1, c2, c3, rfl⟩))
  · rw [step_remove] at h; obtain ⟨⟨c1, c2⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inr ⟨idOk, chkOk, pr, rfl, c1, c2, rfl⟩))

/-! ## Safety invariant and proof obligations -/

structure Props (x : Cc) : Prop where
  absentGenZero : x.file = 0 → x.execGen = 0 ∧ x.latestPointsHere = false
  activeGenPos : x.file = 1 → x.execGen ≠ 0 ∧ x.execGen ≤ x.headGen
  releasedNotLatest : x.file = 2 → x.latestPointsHere = false ∧ x.retained = true
  latestMatchesHead : x.latestPointsHere = true → x.file = 1 ∧ x.execGen = x.headGen

def Inv (pm : Params) (s : State) : Prop :=
  M.StateConforms pm s ∧ ∀ x, s = enc x → Props x

theorem init (pm : Params) : Inv pm (initial M pm) := by
  refine ⟨initial_conforms wellTyped pm, ?_⟩
  intro x hx
  have : x = ⟨0, 0, 0, false, false, false, false, 0, false, false⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  exact ⟨fun _ => ⟨rfl, rfl⟩, by simp, by simp, by simp⟩

theorem step_inv (pm : Params) (s s' : State) (e : Event) (hi : Inv pm s)
    (h : KanderFormal.step M pm s e = some s') : Inv pm s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, -, -, -, hss⟩ := shape hc
  obtain ⟨hAb, hAc, hRl, hLt⟩ := hp x rfl
  intro y hy
  rcases accepted_result hss h with
      ⟨g, same, -, _, c2, _, _, _, rfl⟩ |
      ⟨g, -, _, _, c3, rfl⟩ |
      ⟨_, _, _, _, _, _, _, -, _, _, _, rfl⟩ |
      ⟨_, _, _, -, _, _, rfl⟩ <;>
    obtain rfl := enc_inj hy
  · exact ⟨by simp, fun _ => ⟨c2, Nat.le_refl g⟩, by simp, fun _ => ⟨rfl, rfl⟩⟩
  · exact ⟨fun hf => ⟨(hAb hf).1, rfl⟩,
      fun hf => ⟨(hAc hf).1, Nat.le_trans (hAc hf).2 (Nat.le_of_lt c3)⟩,
      fun hf => ⟨rfl, (hRl hf).2⟩, by simp⟩
  · exact ⟨hAb, hAc, hRl, hLt⟩
  · exact ⟨by simp, by simp, fun _ => ⟨rfl, rfl⟩, by simp⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {pm : Params} {s : State} (h : Reachable M pm s) : Inv pm s := cert.reachable h

/-- Tombstone irreversibility: once `file = released` (2), every step preserves
`file = 2`, and both `saveNew` and `mergeWrite` are refused. -/
theorem released_irreversible {pm : Params} {x y : Cc} {e : Event}
    (hss : x.sessionStage < 3) (hrl : x.file = 2)
    (h : step M pm (enc x) e = some (enc y)) :
    y.file = 2 ∧
    (∀ g same, step M pm (enc x) ⟨"saveNew", [natV g, boolV same]⟩ = none) ∧
    (∀ idOk nl nd ns sess sComp, sess < 3 →
      step M pm (enc x) ⟨"mergeWrite", [boolV idOk, boolV nl, boolV nd, boolV ns, enumV sess, boolV sComp]⟩ = none) := by
  refine ⟨?_, fun g same => ?_, fun idOk nl nd ns sess sComp hs => ?_⟩
  · rcases accepted_result hss h with
        ⟨_, _, -, _, _, c3, _, _, _⟩ | ⟨_, -, _, _, _, hs⟩ | ⟨_, _, _, _, _, _, _, -, c1, _, _, _⟩ | ⟨_, _, _, -, _, _, hs⟩
    · exact absurd hrl c3
    · obtain rfl := enc_inj hs; exact hrl
    · omega
    · obtain rfl := enc_inj hs; rfl
  · rw [step_saveNew]; simp [hrl]
  · rw [step_mergeWrite pm x hss idOk nl nd ns sess hs sComp]; simp [hrl]

/-- `RemoveCredential` idempotently writes the `.released` tombstone even when
`<exec>.json` is `absent` (`file = 0`). -/
theorem remove_from_absent_tombstones (pm : Params) (x : Cc) (hab : x.file = 0) (idOk pr : Bool) :
    step M pm (enc x) ⟨"remove", [boolV idOk, boolV true, boolV pr]⟩ =
      some (enc { x with file := 2, retained := true, replaceRetained := !pr, latestPointsHere := false }) := by
  rw [step_remove]; simp [hab]

theorem remove_preserveRetained_forbids_replace (pm : Params) (x y : Cc) (idOk chkOk : Bool)
    (h : step M pm (enc x) ⟨"remove", [boolV idOk, boolV chkOk, boolV true]⟩ = some (enc y)) :
    y.retained = true ∧ y.replaceRetained = false := by
  rw [step_remove] at h
  obtain ⟨_, hs⟩ := ite_some_enc h
  obtain rfl := enc_inj hs
  exact ⟨rfl, rfl⟩

theorem remove_default_allows_replace (pm : Params) (x y : Cc) (idOk chkOk : Bool)
    (h : step M pm (enc x) ⟨"remove", [boolV idOk, boolV chkOk, boolV false]⟩ = some (enc y)) :
    y.retained = true ∧ y.replaceRetained = true := by
  rw [step_remove] at h
  obtain ⟨_, hs⟩ := ite_some_enc h
  obtain rfl := enc_inj hs
  exact ⟨rfl, rfl⟩

/-- Task-level `latest-generation` head is strictly monotonic non-decreasing across every step. -/
theorem head_gen_monotone {pm : Params} {x y : Cc} {e : Event}
    (hss : x.sessionStage < 3) (h : step M pm (enc x) e = some (enc y)) :
    x.headGen ≤ y.headGen := by
  rcases accepted_result hss h with
      ⟨g, _, -, _, _, _, _, c5, hs⟩ | ⟨g, -, _, _, c3, hs⟩ | ⟨_, _, _, _, _, _, _, -, _, _, _, hs⟩ | ⟨_, _, _, -, _, _, hs⟩
  · obtain rfl := enc_inj hs; rcases c5 with hlt | ⟨heq, _⟩ <;> (simp only; omega)
  · obtain rfl := enc_inj hs; simp only; omega
  · obtain rfl := enc_inj hs; exact Nat.le_refl _
  · obtain rfl := enc_inj hs; exact Nat.le_refl _

/-- Stale or zero generation saves are always refused (including after a
successor generation was saved and later released). -/
theorem stale_save_refused (pm : Params) (x : Cc) (g : Nat) (same : Bool)
    (h : g = 0 ∨ g < x.headGen ∨ (g = x.headGen ∧ same = false)) :
    step M pm (enc x) ⟨"saveNew", [natV g, boolV same]⟩ = none := by
  rw [step_saveNew]
  rcases h with rfl | hlt | ⟨rfl, rfl⟩
  · simp
  · have h1 : ¬(x.headGen < g) := by omega
    have h2 : ¬(x.headGen = g) := by omega
    simp [h1, h2]
  · have h1 : ¬(x.headGen < x.headGen) := by omega
    simp [h1]

/-- Merged facts (`lost`, `delivered`, `stopAttempted`, `sessionStage`) never regress. -/
theorem facts_monotone {pm : Params} {x y : Cc} {e : Event}
    (hss : x.sessionStage < 3) (h : step M pm (enc x) e = some (enc y)) :
    (x.lost = true → y.lost = true) ∧
    (x.delivered = true → y.delivered = true) ∧
    (x.stopAttempted = true → y.stopAttempted = true) ∧
    x.sessionStage ≤ y.sessionStage := by
  rcases accepted_result hss h with
      ⟨_, _, -, _, _, _, _, _, hs⟩ | ⟨_, -, _, _, _, hs⟩ | ⟨_, nl, nd, ns, sess, _, _, -, _, _, _, hs⟩ | ⟨_, _, _, -, _, _, hs⟩
  · obtain rfl := enc_inj hs; exact ⟨id, id, id, Nat.le_refl _⟩
  · obtain rfl := enc_inj hs; exact ⟨id, id, id, Nat.le_refl _⟩
  · obtain rfl := enc_inj hs
    refine ⟨fun h => by simp [h], fun h => by simp [h], fun h => by simp [h], ?_⟩
    by_cases h2 : sess = 2
    · simp only [h2, ite_true]; omega
    · by_cases h1 : sess = 1 ∧ x.sessionStage = 0
      · simp [h1]
      · simp [h2, h1]
  · obtain rfl := enc_inj hs; exact ⟨id, id, id, Nat.le_refl _⟩

/-- `remove` preserves `headGen` and never steals a successor's `latest` pointer
(`latestPointsHere = false` stays `false`). -/
theorem remove_preserves_successor_latest (pm : Params) (x y : Cc) (idOk chkOk pr : Bool)
    (h : step M pm (enc x) ⟨"remove", [boolV idOk, boolV chkOk, boolV pr]⟩ = some (enc y)) :
    y.headGen = x.headGen ∧ y.latestPointsHere = false := by
  rw [step_remove] at h
  obtain ⟨_, hs⟩ := ite_some_enc h
  obtain rfl := enc_inj hs
  exact ⟨rfl, rfl⟩

/-- When `opts.Check` fails or active identity conflicts, `remove` is refused
and leaves state unchanged. -/
theorem remove_check_refused_unchanged (pm : Params) (x : Cc) (idOk chkOk pr : Bool)
    (h : chkOk = false ∨ (x.file = 1 ∧ idOk = false)) :
    step M pm (enc x) ⟨"remove", [boolV idOk, boolV chkOk, boolV pr]⟩ = none := by
  rw [step_remove]
  rcases h with rfl | ⟨hf1, rfl⟩ <;> simp_all

/-! ## Non-empty reachability witnesses and negative controls -/

private def p2 : Params := fun _ => 2

theorem witness_absent_remove_tombstone :
    Reachable M p2 (enc ⟨2, 0, 0, false, false, false, false, 0, true, true⟩) := by
  have h0 : Reachable M p2 (enc ⟨0, 0, 0, false, false, false, false, 0, false, false⟩) := .init
  exact .step _ h0 (remove_from_absent_tombstones p2 _ rfl true false)

theorem witness_save_merge_remove :
    Reachable M p2 (enc ⟨2, 1, 1, false, true, true, true, 2, true, true⟩) := by
  have h0 : Reachable M p2 (enc ⟨0, 0, 0, false, false, false, false, 0, false, false⟩) := .init
  have h1 : Reachable M p2 (enc ⟨1, 1, 1, true, false, false, false, 0, false, false⟩) :=
    .step _ h0 (by rw [step_saveNew p2 _ 1 true]; rfl)
  have h2 : Reachable M p2 (enc ⟨1, 1, 1, true, false, false, false, 1, false, false⟩) :=
    .step _ h1 (by rw [step_mergeWrite p2 _ (by decide) true false false false 1 (by decide) true]; rfl)
  have h3 : Reachable M p2 (enc ⟨1, 1, 1, true, true, true, true, 2, false, false⟩) :=
    .step _ h2 (by rw [step_mergeWrite p2 _ (by decide) true true true true 2 (by decide) true]; rfl)
  exact .step _ h3 (by rw [step_remove p2 _ true true false]; rfl)

theorem witness_successor_blocks_stale_save :
    ∃ x, Reachable M p2 (enc x) ∧ x.headGen = 2 ∧ x.latestPointsHere = false ∧
      step M p2 (enc x) ⟨"saveNew", [natV 1, boolV true]⟩ = none := by
  have h0 : Reachable M p2 (enc ⟨0, 0, 0, false, false, false, false, 0, false, false⟩) := .init
  have h1 : Reachable M p2 (enc ⟨0, 0, 2, false, false, false, false, 0, false, false⟩) :=
    .step _ h0 (by rw [step_saveSuccessor p2 _ 2]; rfl)
  exact ⟨_, h1, rfl, rfl, stale_save_refused p2 _ 1 true (.inr (.inl (by decide)))⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_inv,
  ``released_irreversible,
  ``remove_from_absent_tombstones,
  ``remove_preserveRetained_forbids_replace,
  ``remove_default_allows_replace,
  ``head_gen_monotone,
  ``stale_save_refused,
  ``facts_monotone,
  ``remove_preserves_successor_latest,
  ``remove_check_refused_unchanged,
  ``witness_absent_remove_tombstone,
  ``witness_save_merge_remove,
  ``witness_successor_blocks_stale_save
]

end KanderFormal.Proofs.ClientCredential
