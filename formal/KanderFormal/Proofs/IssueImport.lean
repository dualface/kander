import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.IssueImport

/-
Proof obligations of the issue import uniqueness and anchor decision kernel
(`internal/issue/import.go`, `internal/board/import.go`, `internal/server/issues.go`).

Proves `wellTyped`, `SafetyCert`, unique anchor cardinality (`anchorCount ≤ 1`
across arbitrary reachable attempt sequences), no second creation after an
anchor exists, unconditional reuse of any existing binding (whether known
schema version 1 or an unknown future schema version), fail-closed refusal on
corrupt/unreadable `source/github-issue.json`, identity-mismatch refusal,
deterministic `canonical` -> `alternative` -> `refuse` ID fallback, concrete
board-level scan/import uniqueness across arbitrary finite import sequences,
and negative controls removing the unknown-schema match or corrupt-attachment
refusal branches.

External TCB assumptions:
- Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
  `Quot.sound`).
- Go emitter correspondence compensated by differential vectors (`depth ≥ 4`).
- `board.ImportTask`'s `ExclusiveBoard` lock serialization and atomic
  journaled file persistence, plus provider reply fidelity outside the
  validated identity fields.
-/
namespace KanderFormal.Proofs.IssueImport

open KanderFormal KanderFormal.Machines.IssueImport KanderFormal.Proofs.Scalar

abbrev M := issueImportMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- Explicit state components of `issueimport`.
`scanState`: 0 `searching`, 1 `matchedExisting`, 2 `scanError`.
`decision`: 0 `none`, 1 `reuse`, 2 `createCanonical`, 3 `createAlternative`, 4 `refuse`. -/
structure ISt where
  anchorCount : Nat
  scanState : Nat
  decision : Nat
  deriving DecidableEq

def enc (x : ISt) : State := [
  ("anchorCount", natV x.anchorCount),
  ("scanState", enumV x.scanState),
  ("decision", enumV x.decision)
]

theorem enc_inj {x y : ISt} (h : enc x = enc y) : x = y := by
  cases x; cases y
  simp [enc, natV, enumV] at h
  obtain ⟨rfl, rfl, rfl⟩ := h
  rfl

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.anchorCount ≤ p "maxAnchors" ∧ x.scanState < 3 ∧ x.decision < 5 := by
  obtain ⟨hn, hc⟩ := h
  match s, hn with
  | [(_, v1), (_, v2), (_, v3)], hn =>
    simp [issueImportMachine] at hn
    obtain ⟨rfl, rfl, rfl⟩ := hn
    obtain ⟨t1, ht1, c1⟩ := hc "anchorCount" v1 (by simp [lookup])
    obtain ⟨t2, ht2, c2⟩ := hc "scanState" v2 (by simp [lookup])
    obtain ⟨t3, ht3, c3⟩ := hc "decision" v3 (by simp [lookup])
    cases (rfl : M.fieldTy "anchorCount" = some (.scalar (.nat "maxAnchors"))).symm.trans ht1
    cases (rfl : M.fieldTy "scanState" = some (.scalar (.enum "scanState"))).symm.trans ht2
    cases (rfl : M.fieldTy "decision" = some (.scalar (.enum "decision"))).symm.trans ht3
    obtain ⟨ac, rfl, hac⟩ := conforms_nat c1
    obtain ⟨ss, rfl, hss⟩ := conforms_enum (rfl : M.enumSize "scanState" = some 3) c2
    obtain ⟨dc, rfl, hdc⟩ := conforms_enum (rfl : M.enumSize "decision" = some 5) c3
    exact ⟨⟨ac, ss, dc⟩, rfl, hac, hss, hdc⟩

/-! ## Step evaluation lemmas -/

theorem find_validate : M.findEvent "validateIdentity" = some validateIdentityEvent := rfl
theorem find_fast : M.findEvent "fastPathReuse" = some fastPathReuseEvent := rfl
theorem find_begin : M.findEvent "beginAttempt" = some beginAttemptEvent := rfl
theorem find_inspect : M.findEvent "inspectCard" = some inspectCardEvent := rfl
theorem find_decide : M.findEvent "decide" = some decideEvent := rfl
theorem ctors_scan : M.ctorsOf "scanState" = some ["searching", "matchedExisting", "scanError"] := rfl
theorem ctors_dec : M.ctorsOf "decision" = some ["none", "reuse", "createCanonical", "createAlternative", "refuse"] := rfl
theorem ctors_kind : M.ctorsOf "cardKind" =
    some ["absent", "validSameKeyKnownSchema", "validSameKeyUnknownSchema", "validOtherKey", "corruptOrReadError"] := rfl
theorem size_scan : M.enumSize "scanState" = some 3 := rfl
theorem size_dec : M.enumSize "decision" = some 5 := rfl
theorem size_kind : M.enumSize "cardKind" = some 5 := rfl
theorem ty_anchor : M.fieldTy "anchorCount" = some (.scalar (.nat "maxAnchors")) := rfl
theorem ty_scan : M.fieldTy "scanState" = some (.scalar (.enum "scanState")) := rfl
theorem ty_dec : M.fieldTy "decision" = some (.scalar (.enum "decision")) := rfl

macro "ii_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, find_validate, find_fast, find_begin, find_inspect, find_decide,
      ctors_scan, ctors_dec, ctors_kind, size_scan, size_dec, size_kind, ty_anchor, ty_scan, ty_dec,
      lookup, validateIdentityEvent, fastPathReuseEvent, beginAttemptEvent, inspectCardEvent, decideEvent,
      boolArg, scanLit, scanIs, decLit, decIs, kindLit, kindIs, isSameKeyKind,
      bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, boolAnd, boolOr, boolNot, indexOf,
      enumV, boolV, natV, f, a, p, eq, ne, ge, andE, orE, notE, evalAssigns, applyUpdates, enc,
      map_ite, ite_and_self, ite_ite_none, $ts,*])

theorem step_validateIdentity (pr : Params) (x : ISt) (rv np km um rm : Bool) :
    step M pr (enc x) ⟨"validateIdentity", [boolV rv, boolV np, boolV km, boolV um, boolV rm]⟩ =
      if rv = true ∧ np = true ∧ km = true ∧ um = true ∧ rm = true then some (enc x) else none := by
  cases rv <;> cases np <;> cases km <;> cases um <;> cases rm <;> ii_simp []

theorem step_fastPathReuse (pr : Params) (x : ISt) (inIdx : Bool) :
    step M pr (enc x) ⟨"fastPathReuse", [boolV inIdx]⟩ =
      if inIdx = true then some (enc x) else none := by
  cases inIdx <;> ii_simp []

theorem step_beginAttempt (pr : Params) (x : ISt) :
    step M pr (enc x) ⟨"beginAttempt", []⟩ = some (enc ⟨x.anchorCount, 0, 0⟩) := by
  ii_simp []

def inspectNextScan (ss k : Nat) : Nat :=
  if ss = 0 then
    if k = 1 ∨ k = 2 then 1
    else if k = 4 then 2
    else 0
  else ss

def inspectNextAnchor (maxA : Nat) (x : ISt) (k : Nat) : Nat :=
  if x.scanState = 0 ∧ (k = 1 ∨ k = 2) ∧ x.anchorCount = 0 ∧ 1 ≤ maxA then 1 else x.anchorCount

theorem step_inspectCard (pr : Params) (x : ISt) (hac : x.anchorCount ≤ pr "maxAnchors") (hss : x.scanState < 3) (k : Nat) :
    step M pr (enc x) ⟨"inspectCard", [enumV k]⟩ =
      if k < 5 ∧ x.decision = 0 then
        some (enc ⟨inspectNextAnchor (pr "maxAnchors") x k, inspectNextScan x.scanState k, x.decision⟩)
      else none := by
  by_cases hk : k < 5
  · by_cases hd : x.decision = 0
    · by_cases hs0 : x.scanState = 0
      · match k, hk with
        | 0, _ => ii_simp [inspectNextScan, inspectNextAnchor, hd, hs0, hac]
        | 1, _ =>
          by_cases hac0 : x.anchorCount = 0 <;> by_cases hma : 1 ≤ pr "maxAnchors" <;>
            ii_simp [inspectNextScan, inspectNextAnchor, hd, hs0, hac, hac0, hma]
        | 2, _ =>
          by_cases hac0 : x.anchorCount = 0 <;> by_cases hma : 1 ≤ pr "maxAnchors" <;>
            ii_simp [inspectNextScan, inspectNextAnchor, hd, hs0, hac, hac0, hma]
        | 3, _ => ii_simp [inspectNextScan, inspectNextAnchor, hd, hs0, hac]
        | 4, _ => ii_simp [inspectNextScan, inspectNextAnchor, hd, hs0, hac]
      · ii_simp [inspectNextScan, inspectNextAnchor, hk, hd, hs0, hac, hss]
    · ii_simp [hk, hd]
  · ii_simp [hk]

def decideNextDecision (x : ISt) (idOk canFree altFree : Bool) : Nat :=
  if idOk = false ∨ x.scanState = 2 then 4
  else if x.scanState = 1 then 1
  else if x.anchorCount = 0 ∧ canFree = true then 2
  else if x.anchorCount = 0 ∧ altFree = true then 3
  else 4

def decideWillCreate (x : ISt) (idOk canFree altFree : Bool) : Bool :=
  idOk && decide (x.scanState = 0) && decide (x.anchorCount = 0) && (canFree || altFree)

def decideNextAnchor (x : ISt) (idOk canFree altFree : Bool) : Nat :=
  if decideWillCreate x idOk canFree altFree = true then 1 else x.anchorCount

theorem step_decide (pr : Params) (x : ISt) (hac : x.anchorCount ≤ pr "maxAnchors")
    (idOk canFree altFree : Bool) :
    step M pr (enc x) ⟨"decide", [boolV idOk, boolV canFree, boolV altFree]⟩ =
      if x.decision = 0 ∧ (decideWillCreate x idOk canFree altFree = false ∨ 1 ≤ pr "maxAnchors") then
        some (enc ⟨decideNextAnchor x idOk canFree altFree, x.scanState, decideNextDecision x idOk canFree altFree⟩)
      else none := by
  by_cases hd : x.decision = 0
  · cases idOk
    · ii_simp [decideNextDecision, decideNextAnchor, decideWillCreate, hd, hac]
    · by_cases hss2 : x.scanState = 2
      · ii_simp [decideNextDecision, decideNextAnchor, decideWillCreate, hd, hac, hss2]
      · by_cases hss1 : x.scanState = 1
        · ii_simp [decideNextDecision, decideNextAnchor, decideWillCreate, hd, hac, hss2, hss1]
        · by_cases hss0 : x.scanState = 0
          · by_cases hac0 : x.anchorCount = 0
            · cases canFree <;> cases altFree
              · ii_simp [decideNextDecision, decideNextAnchor, decideWillCreate, hd, hac, hss0, hac0]
              · by_cases hma : 1 ≤ pr "maxAnchors" <;>
                  ii_simp [decideNextDecision, decideNextAnchor, decideWillCreate, hd, hac, hss0, hac0, hma]
              · by_cases hma : 1 ≤ pr "maxAnchors" <;>
                  ii_simp [decideNextDecision, decideNextAnchor, decideWillCreate, hd, hac, hss0, hac0, hma]
              · by_cases hma : 1 ≤ pr "maxAnchors" <;>
                  ii_simp [decideNextDecision, decideNextAnchor, decideWillCreate, hd, hac, hss0, hac0, hma]
            · ii_simp [decideNextDecision, decideNextAnchor, decideWillCreate, hd, hac, hss2, hss1, hss0, hac0]
          · by_cases hac0 : x.anchorCount = 0 <;> cases canFree <;> cases altFree <;>
              ii_simp [decideNextDecision, decideNextAnchor, decideWillCreate, hd, hac, hss2, hss1, hss0, hac0]
  · ii_simp [hd]

/-! ## Accepted event classification -/

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = validateIdentityEvent ∨ ev = fastPathReuseEvent ∨ ev = beginAttemptEvent ∨
      ev = inspectCardEvent ∨ ev = decideEvent := by
  simpa [issueImportMachine] using h

theorem bool_cons {pr : Params} {n : String} {ds : List ArgDecl} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M pr (boolArg n :: ds) vs = some args) :
    ∃ b vs' args', vs = boolV b :: vs' ∧ bindArgs M pr ds vs' = some args' := by
  obtain ⟨v, vs', a, rfl, c, h', -⟩ := bindArgs_cons h
  obtain ⟨b, rfl⟩ := conforms_bool c
  exact ⟨b, vs', a, rfl, h'⟩

theorem kind_cons {pr : Params} {ds : List ArgDecl} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M pr ({ name := "kind", ty := .scalar (.enum "cardKind") } :: ds) vs = some args) :
    ∃ k vs' args', vs = enumV k :: vs' ∧ k < 5 ∧ bindArgs M pr ds vs' = some args' := by
  obtain ⟨v, vs', a, rfl, hc, h', -⟩ := bindArgs_cons h
  obtain ⟨k, rfl, hlt⟩ := conforms_enum size_kind hc
  exact ⟨k, vs', a, rfl, hlt, h'⟩

theorem accepted_cases {pr : Params} {s s' : State} {e : Event} (h : step M pr s e = some s') :
    (∃ rv np km um rm, e = ⟨"validateIdentity", [boolV rv, boolV np, boolV km, boolV um, boolV rm]⟩) ∨
    (∃ ii, e = ⟨"fastPathReuse", [boolV ii]⟩) ∨
    e = ⟨"beginAttempt", []⟩ ∨
    (∃ k, e = ⟨"inspectCard", [enumV k]⟩) ∨
    (∃ iv cf af, e = ⟨"decide", [boolV iv, boolV cf, boolV af]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl
  · obtain ⟨rv, vs1, a1, rfl, h1⟩ := bool_cons hb
    obtain ⟨np, vs2, a2, rfl, h2⟩ := bool_cons h1
    obtain ⟨km, vs3, a3, rfl, h3⟩ := bool_cons h2
    obtain ⟨um, vs4, a4, rfl, h4⟩ := bool_cons h3
    obtain ⟨rm, vs5, a5, rfl, h5⟩ := bool_cons h4
    obtain ⟨rfl, -⟩ := bindArgs_nil h5
    exact .inl ⟨rv, np, km, um, rm, rfl⟩
  · obtain ⟨ii, vs1, a1, rfl, h1⟩ := bool_cons hb
    obtain ⟨rfl, -⟩ := bindArgs_nil h1
    exact .inr (.inl ⟨ii, rfl⟩)
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb
    exact .inr (.inr (.inl rfl))
  · obtain ⟨k, vs1, a1, rfl, -, h1⟩ := kind_cons hb
    obtain ⟨rfl, -⟩ := bindArgs_nil h1
    exact .inr (.inr (.inr (.inl ⟨k, rfl⟩)))
  · obtain ⟨iv, vs1, a1, rfl, h1⟩ := bool_cons hb
    obtain ⟨cf, vs2, a2, rfl, h2⟩ := bool_cons h1
    obtain ⟨af, vs3, a3, rfl, h3⟩ := bool_cons h2
    obtain ⟨rfl, -⟩ := bindArgs_nil h3
    exact .inr (.inr (.inr (.inr ⟨iv, cf, af, rfl⟩)))

/-! ## Safety invariant and certificate -/

structure Props (x : ISt) : Prop where
  atMostOneAnchor : x.anchorCount ≤ 1
  createMeansAnchor : (x.decision = 2 ∨ x.decision = 3) → x.anchorCount = 1 ∧ x.scanState = 0
  reuseMeansMatched : x.decision = 1 → x.scanState = 1

def Inv (pr : Params) (s : State) : Prop :=
  M.StateConforms pr s ∧ ∀ x, s = enc x → Props x

theorem init (pr : Params) : Inv pr (initial M pr) := by
  refine ⟨initial_conforms wellTyped pr, ?_⟩
  intro x hx
  have h0 : x = ⟨0, 0, 0⟩ := enc_inj (hx.symm.trans rfl)
  subst h0
  exact ⟨by decide, by simp, by simp⟩

theorem step_inv (pr : Params) (s s' : State) (e : Event) (hi : Inv pr s)
    (h : KanderFormal.step M pr s e = some s') : Inv pr s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hac, hss, hdc⟩ := shape hc
  obtain ⟨P1, P2, P3⟩ := hp x rfl
  intro y hy
  rcases accepted_cases h with ⟨rv, np, km, um, rm, rfl⟩ | ⟨ii, rfl⟩ | rfl | ⟨k, rfl⟩ | ⟨iv, cf, af, rfl⟩
  · rw [step_validateIdentity] at h
    split at h
    · cases h; obtain rfl := enc_inj hy; exact ⟨P1, P2, P3⟩
    · cases h
  · rw [step_fastPathReuse] at h
    split at h
    · cases h; obtain rfl := enc_inj hy; exact ⟨P1, P2, P3⟩
    · cases h
  · rw [step_beginAttempt] at h
    cases h; obtain rfl := enc_inj hy
    exact ⟨P1, by simp, by simp⟩
  · rw [step_inspectCard pr x hac hss] at h
    split at h
    · rename_i hg
      cases h; obtain rfl := enc_inj hy
      refine ⟨?_, by simp [hg.2], by simp [hg.2]⟩
      dsimp only [inspectNextAnchor]
      split <;> omega
    · cases h
  · rw [step_decide pr x hac] at h
    split at h
    · cases h; obtain rfl := enc_inj hy
      refine ⟨?_, ?_, ?_⟩
      · dsimp only [decideNextAnchor]
        split <;> omega
      · intro hcr
        dsimp only [decideNextDecision, decideNextAnchor, decideWillCreate] at hcr ⊢
        by_cases h1 : iv = false ∨ x.scanState = 2
        · simp [h1] at hcr
        · have hiv : iv = true := by cases iv <;> simp_all
          have hs2 : x.scanState ≠ 2 := fun h => h1 (.inr h)
          by_cases h2 : x.scanState = 1
          · simp [hiv, h2] at hcr
          · have hs0 : x.scanState = 0 := by omega
            by_cases h3 : x.anchorCount = 0 ∧ cf = true
            · simp [h3, hs0, hiv]
            · by_cases h4 : x.anchorCount = 0 ∧ af = true
              · simp [h4, hs0, hiv]
              · simp [hiv, hs2, h2, h3, h4] at hcr
      · intro hr
        dsimp only [decideNextDecision] at hr ⊢
        by_cases h1 : iv = false ∨ x.scanState = 2
        · simp [h1] at hr
        · have hiv : iv = true := by cases iv <;> simp_all
          have hs2 : x.scanState ≠ 2 := fun h => h1 (.inr h)
          by_cases h2 : x.scanState = 1
          · exact h2
          · by_cases h3 : x.anchorCount = 0 ∧ cf = true
            · simp [hiv, hs2, h2, h3] at hr
            · by_cases h4 : x.anchorCount = 0 ∧ af = true
              · have hcfF : cf = false := by cases cf <;> simp_all
                simp [hiv, hs2, h2, hcfF, h4] at hr
              · simp [hiv, hs2, h2, h3, h4] at hr
    · cases h

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {pr : Params} {s : State} (h : Reachable M pr s) : Inv pr s := cert.reachable h

/-! ## Machine-level uniqueness and decision theorems -/

/-- Across every reachable state and every parameter value, at most one anchor
exists for a canonical `SourceKey`. -/
theorem unique_anchor_le_one {pr : Params} {x : ISt} (hr : Reachable M pr (enc x)) :
    x.anchorCount ≤ 1 :=
  ((reachable_inv hr).2 x rfl).atMostOneAnchor

/-- Once an anchor already exists (`anchorCount ≥ 1`), no `decide` transition can
ever create a second card (neither `canonical` nor `alternative`), and
`anchorCount` stays unchanged. -/
theorem no_second_creation_after_anchor {pr : Params} {x y : ISt}
    (hac : x.anchorCount ≤ pr "maxAnchors") (hge : 1 ≤ x.anchorCount)
    {iv cf af : Bool}
    (h : step M pr (enc x) ⟨"decide", [boolV iv, boolV cf, boolV af]⟩ = some (enc y)) :
    y.decision ≠ 2 ∧ y.decision ≠ 3 ∧ y.anchorCount = x.anchorCount := by
  rw [step_decide pr x hac] at h
  split at h
  · have hy := enc_inj (Option.some.inj h).symm
    subst hy
    have hne : x.anchorCount ≠ 0 := by omega
    refine ⟨?_, ?_, ?_⟩
    · dsimp only [decideNextDecision]
      by_cases h1 : iv = false ∨ x.scanState = 2
      · simp [h1]
      · have hiv : iv = true := by cases iv <;> simp_all
        by_cases h2 : x.scanState = 1
        · simp [hiv, h2]
        · simp [hiv, h2, hne]
    · dsimp only [decideNextDecision]
      by_cases h1 : iv = false ∨ x.scanState = 2
      · simp [h1]
      · have hiv : iv = true := by cases iv <;> simp_all
        by_cases h2 : x.scanState = 1
        · simp [hiv, h2]
        · simp [hiv, h2, hne]
    · dsimp only [decideNextAnchor, decideWillCreate]
      simp [hne]
  · cases h

/-- Monotonicity of scan latching: once `scanState` is `matchedExisting` (1) or
`scanError` (2), any number of subsequent `inspectCard` steps keep `scanState`
and `anchorCount` unchanged. -/
theorem inspectCard_latched {pr : Params} {x : ISt} (hac : x.anchorCount ≤ pr "maxAnchors")
    (hss : x.scanState < 3) (hdone : x.scanState ≠ 0) (hdc : x.decision = 0)
    (ks : List Nat) (hks : ∀ k ∈ ks, k < 5) :
    ∀ {s' : State},
      ks.foldl (fun acc k => acc.bind fun s => step M pr s ⟨"inspectCard", [enumV k]⟩) (some (enc x)) = some s' →
      s' = enc x := by
  induction ks with
  | nil => intro s' h; cases h; rfl
  | cons k rest ih =>
    intro s' h
    simp only [List.foldl, Option.bind_some] at h
    have hk : k < 5 := hks k List.mem_cons_self
    have hstep : step M pr (enc x) ⟨"inspectCard", [enumV k]⟩ = some (enc x) := by
      rw [step_inspectCard pr x hac hss k]
      cases x
      simp only at hac hss hdone hdc
      simp [hk, hdc, inspectNextScan, inspectNextAnchor, hdone]
    rw [hstep] at h
    exact ih (fun j hj => hks j (List.mem_cons_of_mem _ hj)) h

/-- An existing card matching `SourceKey` (whether known schema 1 or an unknown
future schema version) latches `matchedExisting` and causes any valid `decide`
to return `reuse` (`Existing = true`) with `anchorCount` unchanged by `decide`. -/
theorem existing_known_or_future_schema_always_reuses (pr : Params) (x : ISt)
    (hac : x.anchorCount ≤ pr "maxAnchors") (hs0 : x.scanState = 0) (hd0 : x.decision = 0)
    (k : Nat) (hk : k = 1 ∨ k = 2) (canFree altFree : Bool) :
    ∃ x1 x2 : ISt,
      step M pr (enc x) ⟨"inspectCard", [enumV k]⟩ = some (enc x1) ∧
      x1.scanState = 1 ∧
      step M pr (enc x1) ⟨"decide", [boolV true, boolV canFree, boolV altFree]⟩ = some (enc x2) ∧
      x2.decision = 1 ∧
      x2.anchorCount = x1.anchorCount := by
  have hlt : k < 5 := by omega
  have h1 : step M pr (enc x) ⟨"inspectCard", [enumV k]⟩ =
      some (enc ⟨inspectNextAnchor (pr "maxAnchors") x k, 1, 0⟩) := by
    rw [step_inspectCard pr x hac (by omega) k]
    simp [hlt, hd0, inspectNextScan, hs0, hk]
  have hac1 : inspectNextAnchor (pr "maxAnchors") x k ≤ pr "maxAnchors" := by
    unfold inspectNextAnchor; split <;> omega
  refine ⟨⟨inspectNextAnchor (pr "maxAnchors") x k, 1, 0⟩,
          ⟨inspectNextAnchor (pr "maxAnchors") x k, 1, 1⟩, h1, rfl, ?_, rfl, rfl⟩
  rw [step_decide pr ⟨inspectNextAnchor (pr "maxAnchors") x k, 1, 0⟩ hac1]
  simp [decideNextDecision, decideNextAnchor, decideWillCreate]

/-- Encountering a corrupt or unreadable `source/github-issue.json` latches
`scanError` with `anchorCount` unchanged, and `decide` always returns `refuse`
with zero creation. -/
theorem corrupt_attachment_always_refuses (pr : Params) (x : ISt)
    (hac : x.anchorCount ≤ pr "maxAnchors") (hs0 : x.scanState = 0) (hd0 : x.decision = 0)
    (idOk canFree altFree : Bool) :
    ∃ x1 x2 : ISt,
      step M pr (enc x) ⟨"inspectCard", [enumV 4]⟩ = some (enc x1) ∧
      x1.scanState = 2 ∧
      x1.anchorCount = x.anchorCount ∧
      step M pr (enc x1) ⟨"decide", [boolV idOk, boolV canFree, boolV altFree]⟩ = some (enc x2) ∧
      x2.decision = 4 ∧
      x2.anchorCount = x.anchorCount := by
  have h1 : step M pr (enc x) ⟨"inspectCard", [enumV 4]⟩ = some (enc ⟨x.anchorCount, 2, 0⟩) := by
    rw [step_inspectCard pr x hac (by omega) 4]
    simp [hd0, inspectNextScan, inspectNextAnchor, hs0]
  refine ⟨⟨x.anchorCount, 2, 0⟩, ⟨x.anchorCount, 2, 4⟩, h1, rfl, rfl, ?_, rfl, rfl⟩
  rw [step_decide pr ⟨x.anchorCount, 2, 0⟩ hac]
  simp [decideNextDecision, decideNextAnchor, decideWillCreate]

/-- Identity validation accepts iff all five identity invariants hold, and any
`decide` with `identityValid = false` refuses without changing `anchorCount`. -/
theorem identity_mismatch_always_refuses (pr : Params) (x : ISt)
    (hac : x.anchorCount ≤ pr "maxAnchors") (hd0 : x.decision = 0)
    (rv np km um rm canFree altFree : Bool) :
    (step M pr (enc x) ⟨"validateIdentity", [boolV rv, boolV np, boolV km, boolV um, boolV rm]⟩ ≠ none ↔
      rv = true ∧ np = true ∧ km = true ∧ um = true ∧ rm = true) ∧
    step M pr (enc x) ⟨"decide", [boolV false, boolV canFree, boolV altFree]⟩ =
      some (enc ⟨x.anchorCount, x.scanState, 4⟩) := by
  refine ⟨?_, ?_⟩
  · rw [step_validateIdentity]
    by_cases h : rv = true ∧ np = true ∧ km = true ∧ um = true ∧ rm = true <;> simp [h]
  · rw [step_decide pr x hac]
    simp [hd0, decideNextDecision, decideNextAnchor, decideWillCreate]

/-- The read-only fast-path check reuses iff the canonical `SourceKey` is
present in the known-schema index. -/
theorem fast_path_reuse_spec (pr : Params) (x : ISt) (inIdx : Bool) :
    step M pr (enc x) ⟨"fastPathReuse", [boolV inIdx]⟩ ≠ none ↔ inIdx = true := by
  rw [step_fastPathReuse]
  cases inIdx <;> simp

/-- When no existing anchor and no scan error occurred on a clean board
(`anchorCount = 0`), valid `decide` deterministically chooses `canonical` ->
`alternative` -> `refuse`. -/
theorem id_fallback_deterministic (pr : Params) (hma : 1 ≤ pr "maxAnchors") :
    let x0 : ISt := ⟨0, 0, 0⟩
    step M pr (enc x0) ⟨"decide", [boolV true, boolV true, boolV true]⟩ = some (enc ⟨1, 0, 2⟩) ∧
    step M pr (enc x0) ⟨"decide", [boolV true, boolV true, boolV false]⟩ = some (enc ⟨1, 0, 2⟩) ∧
    step M pr (enc x0) ⟨"decide", [boolV true, boolV false, boolV true]⟩ = some (enc ⟨1, 0, 3⟩) ∧
    step M pr (enc x0) ⟨"decide", [boolV true, boolV false, boolV false]⟩ = some (enc ⟨0, 0, 4⟩) := by
  have hac : (0 : Nat) ≤ pr "maxAnchors" := Nat.zero_le _
  refine ⟨?_, ?_, ?_, ?_⟩ <;>
    (rw [step_decide pr ⟨0, 0, 0⟩ hac]; simp [hma, decideNextDecision, decideNextAnchor, decideWillCreate])

/-! ## Concrete board scan and multi-import uniqueness model -/

inductive Attachment where
  | absent
  | valid (schemaVersion : Nat) (sourceKey : String)
  | corrupt
  | readError
  deriving DecidableEq, Inhabited

structure BoardCard where
  taskID : String
  attachment : Attachment
  deriving DecidableEq, Inhabited

abbrev BoardCards := List BoardCard

def knownSchemaVersion : Nat := 1

def classifyAttachment (sourceKey : String) : Attachment → Nat
  | .absent => 0
  | .valid ver key =>
    if key = sourceKey then
      if ver = knownSchemaVersion then 1 else 2
    else 3
  | .corrupt => 4
  | .readError => 4

def countBoundCards (sourceKey : String) (cards : BoardCards) : Nat :=
  (cards.filter fun c => match c.attachment with
    | .valid _ key => decide (key = sourceKey)
    | _ => false).length

def hasCorrupt (cards : BoardCards) : Bool :=
  cards.any fun c => match c.attachment with
    | .corrupt | .readError => true
    | _ => false

/-- The first decisive card in deterministic scan order (`sortedTaskIDs`):
either a card bound to `sourceKey` (of any schema version) or a corrupt/unreadable
attachment. Cards without an attachment or bound to another key are skipped. -/
inductive FirstDecisive where
  | none
  | matched (taskID : String)
  | error (taskID : String)
  deriving DecidableEq, Repr

def firstDecisive (sourceKey : String) : BoardCards → FirstDecisive
  | [] => .none
  | c :: rest =>
    match c.attachment with
    | .valid _ key =>
      if key = sourceKey then .matched c.taskID else firstDecisive sourceKey rest
    | .corrupt | .readError => .error c.taskID
    | .absent => firstDecisive sourceKey rest

/-- Scans a board list in deterministic order by stepping `inspectCard` on the
`issueImportMachine` kernel (stopping at the first match or scan error, and
recording the matched `taskID`, matching `scanImportedCard`). -/
def scanBoard (pr : Params) (sourceKey : String) (st : State) (matched : Option String) : BoardCards → State × Option String
  | [] => (st, matched)
  | card :: rest =>
    match lookup "scanState" st with
    | some (.scalar (.enum 0)) =>
      match step M pr st ⟨"inspectCard", [enumV (classifyAttachment sourceKey card.attachment)]⟩ with
      | some st' =>
        let matched' :=
          match lookup "scanState" st' with
          | some (.scalar (.enum 1)) => some card.taskID
          | _ => matched
        scanBoard pr sourceKey st' matched' rest
      | none => (st, matched)
    | _ => (st, matched)

structure BoardImportOp where
  repoValid : Bool
  numberPositive : Bool
  keyMatches : Bool
  urlMatches : Bool
  replyMatches : Bool
  canonicalID : String
  alternativeID : String
  canonicalFree : Bool
  alternativeFree : Bool

/-- Executes one exclusive-board import transaction for `sourceKey` driven by
`issueImportMachine`: validates identity, scans board cards via `inspectCard`,
and applies `decide` to reuse (returning the exact matched task ID), create
(`canonical` or `alternative`), or refuse (`none`). -/
def boardImportStep (sourceKey : String) (cards : BoardCards) (op : BoardImportOp) : BoardCards × Nat × Option String :=
  let pr : Params := fun _ => 2
  let idOk := (step M pr (initial M pr)
    ⟨"validateIdentity", [boolV op.repoValid, boolV op.numberPositive, boolV op.keyMatches,
                          boolV op.urlMatches, boolV op.replyMatches]⟩).isSome
  let (stScan, matchedID) := scanBoard pr sourceKey (initial M pr) none cards
  match step M pr stScan ⟨"decide", [boolV idOk, boolV op.canonicalFree, boolV op.alternativeFree]⟩ with
  | none => (cards, 4, none)
  | some stDec =>
    match lookup "decision" stDec with
    | some (.scalar (.enum 1)) => (cards, 1, matchedID)
    | some (.scalar (.enum 2)) =>
      (cards ++ [⟨op.canonicalID, .valid knownSchemaVersion sourceKey⟩], 2, some op.canonicalID)
    | some (.scalar (.enum 3)) =>
      (cards ++ [⟨op.alternativeID, .valid knownSchemaVersion sourceKey⟩], 3, some op.alternativeID)
    | _ => (cards, 4, none)

private theorem scanBoard_already_stopped (pr : Params) (sourceKey : String) (x : ISt) (hne : x.scanState ≠ 0)
    (matched : Option String) :
    ∀ cards, scanBoard pr sourceKey (enc x) matched cards = (enc x, matched)
  | [] => rfl
  | _ :: _ => by
    unfold scanBoard
    cases hs : x.scanState with
    | zero => exact absurd hs hne
    | succ _ => simp [enc, lookup, enumV, hs]

private theorem scanBoard_enc (sourceKey : String) (cards : BoardCards) :
    ∀ (ac : Nat), ac ≤ 2 →
      ∃ ss ac' matched,
        scanBoard (fun _ => 2) sourceKey (enc ⟨ac, 0, 0⟩) none cards = (enc ⟨ac', ss, 0⟩, matched) ∧
        ss < 3 ∧ ac' ≤ 2 ∧
        (ss = 0 → firstDecisive sourceKey cards = .none ∧ countBoundCards sourceKey cards = 0 ∧ hasCorrupt cards = false ∧ ac' = ac) ∧
        (∀ tid, firstDecisive sourceKey cards = .matched tid → ss = 1 ∧ matched = some tid) ∧
        (∀ tid, firstDecisive sourceKey cards = .error tid → ss = 2 ∧ matched = none) := by
  induction cards with
  | nil =>
    intro ac hac
    exact ⟨0, ac, none, rfl, by omega, hac, fun _ => ⟨rfl, rfl, rfl, rfl⟩,
      fun _ h => (by cases h), fun _ h => (by cases h)⟩
  | cons card rest ih =>
    intro ac hac
    have hcls : classifyAttachment sourceKey card.attachment < 5 := by
      cases card.attachment with
      | absent => simp [classifyAttachment]
      | valid ver key =>
        simp only [classifyAttachment]
        split <;> (try split) <;> omega
      | corrupt => simp [classifyAttachment]
      | readError => simp [classifyAttachment]
    have hstep : step M (fun _ => 2) (enc ⟨ac, 0, 0⟩)
        ⟨"inspectCard", [enumV (classifyAttachment sourceKey card.attachment)]⟩ =
        some (enc ⟨inspectNextAnchor 2 ⟨ac, 0, 0⟩ (classifyAttachment sourceKey card.attachment),
                   inspectNextScan 0 (classifyAttachment sourceKey card.attachment), 0⟩) := by
      rw [step_inspectCard (fun _ => 2) ⟨ac, 0, 0⟩ hac (by dsimp only; omega) (classifyAttachment sourceKey card.attachment)]
      simp [hcls]
    have hscanStep : scanBoard (fun _ => 2) sourceKey (enc ⟨ac, 0, 0⟩) none (card :: rest) =
        scanBoard (fun _ => 2) sourceKey
          (enc ⟨inspectNextAnchor 2 ⟨ac, 0, 0⟩ (classifyAttachment sourceKey card.attachment),
                inspectNextScan 0 (classifyAttachment sourceKey card.attachment), 0⟩)
          (if inspectNextScan 0 (classifyAttachment sourceKey card.attachment) = 1 then some card.taskID else none)
          rest := by
      have hl : lookup "scanState" (enc ⟨ac, 0, 0⟩) = some (.scalar (.enum 0)) := rfl
      conv => lhs; rw [scanBoard, hl, hstep]
      dsimp only
      cases hns : inspectNextScan 0 (classifyAttachment sourceKey card.attachment) with
      | zero => rfl
      | succ n =>
        cases n with
        | zero => rfl
        | succ _ => rfl
    rw [hscanStep]
    cases hat : card.attachment with
    | absent =>
      have hns : inspectNextScan 0 (classifyAttachment sourceKey .absent) = 0 := rfl
      have hna : inspectNextAnchor 2 ⟨ac, 0, 0⟩ (classifyAttachment sourceKey .absent) = ac := by
        simp [classifyAttachment, inspectNextAnchor]
      rw [hns, hna]; simp only [Nat.reduceEqDiff, ↓reduceIte]
      obtain ⟨ss, ac', matched, hsc, hss, hac', h0, hm, he⟩ := ih ac hac
      refine ⟨ss, ac', matched, hsc, hss, hac', ?_, ?_, ?_⟩
      · intro hs0
        obtain ⟨hfd, hc0, hcr, heq⟩ := h0 hs0
        refine ⟨?_, ?_, ?_, heq⟩
        · simp [firstDecisive, hat, hfd]
        · unfold countBoundCards; rw [List.filter_cons, hat]; exact hc0
        · unfold hasCorrupt; rw [List.any_cons, hat]; exact hcr
      · intro tid hfd; simp only [firstDecisive, hat] at hfd; exact hm tid hfd
      · intro tid hfd; simp only [firstDecisive, hat] at hfd; exact he tid hfd
    | valid ver key =>
      by_cases hkey : key = sourceKey
      · subst hkey
        have hck : classifyAttachment key (.valid ver key) = 1 ∨ classifyAttachment key (.valid ver key) = 2 := by
          unfold classifyAttachment; simp only [↓reduceIte]; split <;> simp
        have hns : inspectNextScan 0 (classifyAttachment key (.valid ver key)) = 1 := by
          unfold inspectNextScan; rcases hck with h | h <;> simp [h]
        have hna : inspectNextAnchor 2 ⟨ac, 0, 0⟩ (classifyAttachment key (.valid ver key)) ≤ 2 := by
          unfold inspectNextAnchor; split <;> omega
        rw [hns]; simp only [↓reduceIte]
        rw [scanBoard_already_stopped _ _ _ (by dsimp only; omega)]
        refine ⟨1, inspectNextAnchor 2 ⟨ac, 0, 0⟩ (classifyAttachment key (.valid ver key)), some card.taskID,
          rfl, by omega, hna, by simp, ?_, ?_⟩
        · intro tid hfd
          simp only [firstDecisive, hat, ↓reduceIte, FirstDecisive.matched.injEq] at hfd
          exact ⟨rfl, by rw [hfd]⟩
        · intro tid hfd; simp [firstDecisive, hat] at hfd
      · have hck : classifyAttachment sourceKey (.valid ver key) = 3 := by
          simp [classifyAttachment, hkey]
        simp only [hck, inspectNextScan, inspectNextAnchor, ↓reduceIte, Nat.reduceEqDiff, or_self]
        obtain ⟨ss, ac', matched, hsc, hss, hac', h0, hm, he⟩ := ih ac hac
        refine ⟨ss, ac', matched, hsc, hss, hac', ?_, ?_, ?_⟩
        · intro hs0
          obtain ⟨hfd, hc0, hcr, heq⟩ := h0 hs0
          refine ⟨?_, ?_, ?_, heq⟩
          · simp [firstDecisive, hat, hkey, hfd]
          · unfold countBoundCards; rw [List.filter_cons, hat]; simp only [hkey, decide_false, Bool.false_eq_true, ↓reduceIte]; exact hc0
          · unfold hasCorrupt; rw [List.any_cons, hat]; exact hcr
        · intro tid hfd; simp only [firstDecisive, hat, hkey, ↓reduceIte] at hfd; exact hm tid hfd
        · intro tid hfd; simp only [firstDecisive, hat, hkey, ↓reduceIte] at hfd; exact he tid hfd
    | corrupt =>
      simp only [classifyAttachment, inspectNextScan, inspectNextAnchor, ↓reduceIte, Nat.reduceEqDiff, or_self]
      rw [scanBoard_already_stopped _ _ _ (by dsimp only; omega)]
      refine ⟨2, ac, none, rfl, by omega, hac, by simp, ?_, ?_⟩
      · intro tid hfd; simp [firstDecisive, hat] at hfd
      · intro tid hfd; exact ⟨rfl, rfl⟩
    | readError =>
      simp only [classifyAttachment, inspectNextScan, inspectNextAnchor, ↓reduceIte, Nat.reduceEqDiff, or_self]
      rw [scanBoard_already_stopped _ _ _ (by dsimp only; omega)]
      refine ⟨2, ac, none, rfl, by omega, hac, by simp, ?_, ?_⟩
      · intro tid hfd; simp [firstDecisive, hat] at hfd
      · intro tid hfd; exact ⟨rfl, rfl⟩

private theorem firstDecisive_of_bound_clean (sourceKey : String) :
    ∀ cards, countBoundCards sourceKey cards ≥ 1 → hasCorrupt cards = false →
      ∃ tid, firstDecisive sourceKey cards = .matched tid
  | [], hb, _ => by simp [countBoundCards] at hb
  | c :: rest, hb, hc => by
    cases hat : c.attachment with
    | absent =>
      simp only [countBoundCards, List.filter_cons, hat] at hb
      simp only [hasCorrupt, List.any_cons, hat] at hc
      simpa [firstDecisive, hat] using firstDecisive_of_bound_clean sourceKey rest hb hc
    | valid ver key =>
      by_cases hkey : key = sourceKey
      · exact ⟨c.taskID, by simp [firstDecisive, hat, hkey]⟩
      · simp only [countBoundCards, List.filter_cons, hat, hkey, decide_false, Bool.false_eq_true, ↓reduceIte] at hb
        simp only [hasCorrupt, List.any_cons, hat] at hc
        simpa [firstDecisive, hat, hkey] using firstDecisive_of_bound_clean sourceKey rest hb hc
    | corrupt => simp [hasCorrupt, hat] at hc
    | readError => simp [hasCorrupt, hat] at hc

private theorem firstDecisive_of_corrupt_no_bound (sourceKey : String) :
    ∀ cards, countBoundCards sourceKey cards = 0 → hasCorrupt cards = true →
      ∃ tid, firstDecisive sourceKey cards = .error tid
  | [], _, hc => by simp [hasCorrupt] at hc
  | c :: rest, hb, hc => by
    cases hat : c.attachment with
    | absent =>
      simp only [countBoundCards, List.filter_cons, hat] at hb
      simp only [hasCorrupt, List.any_cons, hat] at hc
      simpa [firstDecisive, hat] using firstDecisive_of_corrupt_no_bound sourceKey rest hb hc
    | valid ver key =>
      by_cases hkey : key = sourceKey
      · simp [countBoundCards, hat, hkey] at hb
      · simp only [countBoundCards, List.filter_cons, hat, hkey, decide_false, Bool.false_eq_true, ↓reduceIte] at hb
        simp only [hasCorrupt, List.any_cons, hat] at hc
        simpa [firstDecisive, hat, hkey] using firstDecisive_of_corrupt_no_bound sourceKey rest hb hc
    | corrupt => exact ⟨c.taskID, by simp [firstDecisive, hat]⟩
    | readError => exact ⟨c.taskID, by simp [firstDecisive, hat]⟩

private theorem countBoundCards_append (sourceKey : String) (cards : BoardCards) (c : BoardCard) :
    countBoundCards sourceKey (cards ++ [c]) = countBoundCards sourceKey cards + countBoundCards sourceKey [c] := by
  simp [countBoundCards, List.filter_append]

/-- First-decisive match theorem (covers mixed boards containing both an anchor
and a later corrupt/unreadable card): whenever the first decisive card in scan
order matches `sourceKey` (of any schema version, including unknown future
versions), any valid import returns `reuse` (1) with that exact anchor `tid`
and leaves the board unchanged. -/
theorem board_first_match_reuses (sourceKey : String) (cards : BoardCards) (op : BoardImportOp) (tid : String)
    (hfirst : firstDecisive sourceKey cards = .matched tid)
    (hrv : op.repoValid = true) (hnp : op.numberPositive = true)
    (hkm : op.keyMatches = true) (hum : op.urlMatches = true) (hrm : op.replyMatches = true) :
    boardImportStep sourceKey cards op = (cards, 1, some tid) := by
  unfold boardImportStep
  dsimp only
  have hinit : initial M (fun _ => 2) = enc ⟨0, 0, 0⟩ := rfl
  rw [hinit, step_validateIdentity]
  simp only [hrv, hnp, hkm, hum, hrm, and_self, ↓reduceIte, Option.isSome_some]
  obtain ⟨ss, ac', matched, hsc, _, hac', _, hm, _⟩ := scanBoard_enc sourceKey cards 0 (by omega)
  obtain ⟨hss1, hmt⟩ := hm tid hfirst
  subst hss1; subst hmt
  rw [hsc, step_decide (fun _ => 2) ⟨ac', 1, 0⟩ hac']
  simp [decideNextDecision, decideNextAnchor, decideWillCreate, enc, lookup, enumV]

/-- First-decisive error theorem (covers mixed boards containing a corrupt or
unreadable attachment before a later valid schema-1 or schema-2 anchor):
whenever the first decisive card in scan order is corrupt or unreadable,
importing always refuses (`4`, `none`) and leaves the board unchanged. -/
theorem board_first_error_refuses (sourceKey : String) (cards : BoardCards) (op : BoardImportOp) (tid : String)
    (hfirst : firstDecisive sourceKey cards = .error tid) :
    boardImportStep sourceKey cards op = (cards, 4, none) := by
  unfold boardImportStep
  dsimp only
  have hinit : initial M (fun _ => 2) = enc ⟨0, 0, 0⟩ := rfl
  rw [hinit]
  obtain ⟨ss, ac', matched, hsc, _, hac', _, _, he⟩ := scanBoard_enc sourceKey cards 0 (by omega)
  obtain ⟨hss2, hmt⟩ := he tid hfirst
  subst hss2; subst hmt
  rw [hsc, step_decide (fun _ => 2) ⟨ac', 2, 0⟩ hac']
  simp [decideNextDecision, decideNextAnchor, decideWillCreate, enc, lookup, enumV]

/-- Corollary: on a clean board that already contains an anchor for `sourceKey`
(of any schema version), any valid import reuses an existing anchor and leaves
the board unchanged. -/
theorem board_existing_any_schema_reuses (sourceKey : String) (cards : BoardCards) (op : BoardImportOp)
    (hexists : countBoundCards sourceKey cards ≥ 1) (hclean : hasCorrupt cards = false)
    (hrv : op.repoValid = true) (hnp : op.numberPositive = true)
    (hkm : op.keyMatches = true) (hum : op.urlMatches = true) (hrm : op.replyMatches = true) :
    ∃ tid, boardImportStep sourceKey cards op = (cards, 1, some tid) := by
  obtain ⟨tid, hfirst⟩ := firstDecisive_of_bound_clean sourceKey cards hexists hclean
  exact ⟨tid, board_first_match_reuses sourceKey cards op tid hfirst hrv hnp hkm hum hrm⟩

/-- Corollary: on a board with no bound card for `sourceKey` and a corrupt or
unreadable attachment, importing always refuses (`4`, `none`) and leaves the
board unchanged. -/
theorem board_corrupt_fails_closed (sourceKey : String) (cards : BoardCards) (op : BoardImportOp)
    (hnone : countBoundCards sourceKey cards = 0) (hbad : hasCorrupt cards = true) :
    boardImportStep sourceKey cards op = (cards, 4, none) := by
  obtain ⟨tid, hfirst⟩ := firstDecisive_of_corrupt_no_bound sourceKey cards hnone hbad
  exact board_first_error_refuses sourceKey cards op tid hfirst

/-- If any identity flag is false, `boardImportStep` always refuses (`4`, `none`)
and leaves the board unchanged. -/
theorem board_invalid_identity_refuses (sourceKey : String) (cards : BoardCards) (op : BoardImportOp)
    (hinvalid : ¬ (op.repoValid = true ∧ op.numberPositive = true ∧ op.keyMatches = true ∧
                   op.urlMatches = true ∧ op.replyMatches = true)) :
    boardImportStep sourceKey cards op = (cards, 4, none) := by
  unfold boardImportStep
  dsimp only
  have hinit : initial M (fun _ => 2) = enc ⟨0, 0, 0⟩ := rfl
  rw [hinit, step_validateIdentity]
  simp only [hinvalid, ↓reduceIte, Option.isSome_none]
  obtain ⟨ss, ac', matched, hsc, -, hac', -, -, -⟩ := scanBoard_enc sourceKey cards 0 (by omega)
  rw [hsc, step_decide (fun _ => 2) ⟨ac', ss, 0⟩ hac']
  simp [decideNextDecision, decideNextAnchor, decideWillCreate, enc, lookup, enumV]

/-- Every `boardImportStep` preserves `countBoundCards sourceKey ≤ 1`. -/
theorem boardImportStep_preserves_unique (sourceKey : String) {cards cards' : BoardCards} {op : BoardImportOp}
    {dec : Nat} {ret : Option String}
    (hu : countBoundCards sourceKey cards ≤ 1)
    (hs : boardImportStep sourceKey cards op = (cards', dec, ret)) :
    countBoundCards sourceKey cards' ≤ 1 := by
  unfold boardImportStep at hs
  dsimp only at hs
  have hinit : initial M (fun _ => 2) = enc ⟨0, 0, 0⟩ := rfl
  rw [hinit] at hs
  obtain ⟨ss, ac', matched, hsc, hss, hac', h0, _, _⟩ := scanBoard_enc sourceKey cards 0 (by omega)
  rw [hsc, step_decide (fun _ => 2) ⟨ac', ss, 0⟩ hac'] at hs
  generalize (step M (fun _ => 2) (enc ⟨0, 0, 0⟩)
    ⟨"validateIdentity", [boolV op.repoValid, boolV op.numberPositive, boolV op.keyMatches,
                          boolV op.urlMatches, boolV op.replyMatches]⟩).isSome = idOk at hs
  have hcond : ((0 : Nat) = 0 ∧ (decideWillCreate ⟨ac', ss, 0⟩ idOk op.canonicalFree op.alternativeFree = false ∨ 1 ≤ (2 : Nat))) :=
    ⟨rfl, .inr (by omega)⟩
  simp only [hcond, enc, enumV] at hs
  by_cases hss0 : ss = 0
  · obtain ⟨_, hc0, _, _⟩ := h0 hss0
    subst hss0
    dsimp only [decideNextDecision] at hs
    cases idOk
    · simp [lookup] at hs; obtain ⟨rfl, rfl, rfl⟩ := hs; exact hu
    · by_cases hcf : ac' = 0 ∧ op.canonicalFree = true
      · simp [hcf, lookup] at hs
        obtain ⟨rfl, rfl, rfl⟩ := hs
        rw [countBoundCards_append, hc0]; simp [countBoundCards]
      · by_cases haf : ac' = 0 ∧ op.alternativeFree = true
        · have hcfF : op.canonicalFree = false := by cases h : op.canonicalFree <;> simp_all
          simp [hcfF, haf, lookup] at hs
          obtain ⟨rfl, rfl, rfl⟩ := hs
          rw [countBoundCards_append, hc0]; simp [countBoundCards]
        · simp [hcf, haf, lookup] at hs; obtain ⟨rfl, rfl, rfl⟩ := hs; exact hu
  · have hdec : decideNextDecision ⟨ac', ss, 0⟩ idOk op.canonicalFree op.alternativeFree = 1 ∨
                decideNextDecision ⟨ac', ss, 0⟩ idOk op.canonicalFree op.alternativeFree = 4 := by
      dsimp only [decideNextDecision]
      by_cases hbad : idOk = false ∨ ss = 2
      · simp [hbad]
      · have hs1 : ss = 1 := by omega
        simp [hs1]
    rcases hdec with hd | hd <;> (rw [hd] at hs; simp [lookup] at hs; obtain ⟨rfl, rfl, rfl⟩ := hs; exact hu)

inductive BoardReachable (sourceKey : String) (initCards : BoardCards) : BoardCards → Prop where
  | init : BoardReachable sourceKey initCards initCards
  | step (op : BoardImportOp) {cards cards' : BoardCards} {dec : Nat} {ret : Option String} :
      BoardReachable sourceKey initCards cards →
      boardImportStep sourceKey cards op = (cards', dec, ret) →
      BoardReachable sourceKey initCards cards'

/-- Across any finite sequence of imports for `sourceKey` starting from any
board with at most one existing binding (including an empty board or a board
holding a schema-2 anchor), the board never holds more than one anchor card
for `sourceKey`. -/
theorem board_unique_anchor (sourceKey : String) {initCards cards : BoardCards}
    (hu : countBoundCards sourceKey initCards ≤ 1)
    (hr : BoardReachable sourceKey initCards cards) :
    countBoundCards sourceKey cards ≤ 1 := by
  induction hr with
  | init => exact hu
  | step _ _ hs ih => exact boardImportStep_preserves_unique sourceKey ih hs

/-! ## Negative controls -/

/-- Mutated attachment classifier that ignores unknown schema versions (`ver ≠ 1`). -/
def buggyClassifyIgnoreUnknownSchema (sourceKey : String) : Attachment → Nat
  | .absent => 0
  | .valid ver key =>
    if key = sourceKey ∧ ver = knownSchemaVersion then 1 else 3
  | .corrupt => 4
  | .readError => 4

/-- Negative control: dropping unknown-schema matching causes an import on a
board that already holds a `schema_version = 2` anchor to create a duplicate
card (`countBoundCards` jumps from `1` to `2`). -/
theorem neg_control_drop_unknown_schema_match :
    let key := "github://github.com/dualface/kander/issues/42"
    let card : BoardCard := ⟨"20261210-gh-dualface-kander-42-task", .valid 2 key⟩
    let existing : BoardCards := [card]
    let pr : Params := fun _ => 2
    let buggyKind := buggyClassifyIgnoreUnknownSchema key card.attachment
    let stAfterBuggy := (step M pr (initial M pr) ⟨"inspectCard", [enumV buggyKind]⟩).getD (initial M pr)
    let stDec := (step M pr stAfterBuggy ⟨"decide", [boolV true, boolV true, boolV true]⟩).getD stAfterBuggy
    countBoundCards key existing = 1 ∧
    lookup "decision" stDec = some (enumV 2) ∧
    countBoundCards key (existing ++ [⟨"20261210-gh-dualface-kander-42-alt-task", .valid 1 key⟩]) = 2 := by
  decide

/-- Mutated attachment classifier that skips corrupt attachments as absent. -/
def buggyClassifySkipCorrupt (sourceKey : String) : Attachment → Nat
  | .absent => 0
  | .valid ver key =>
    if key = sourceKey then
      if ver = knownSchemaVersion then 1 else 2
    else 3
  | .corrupt => 0
  | .readError => 0

/-- Negative control: dropping fail-closed corrupt-attachment refusal causes an
import on a board holding a corrupt `source/github-issue.json` to choose
`createCanonical` (2) instead of `refuse` (4). -/
theorem neg_control_drop_corrupt_refusal :
    let key := "github://github.com/dualface/kander/issues/42"
    let card : BoardCard := ⟨"20261210-gh-dualface-kander-42-task", .corrupt⟩
    let corruptBoard : BoardCards := [card]
    let pr : Params := fun _ => 2
    let buggyKind := buggyClassifySkipCorrupt key card.attachment
    let stBuggy := (step M pr (initial M pr) ⟨"inspectCard", [enumV buggyKind]⟩).getD (initial M pr)
    let stBuggyDec := (step M pr stBuggy ⟨"decide", [boolV true, boolV true, boolV true]⟩).getD stBuggy
    lookup "decision" stBuggyDec = some (enumV 2) ∧
    boardImportStep key corruptBoard ⟨true, true, true, true, true, "c", "a", true, true⟩ = (corruptBoard, 4, none) := by
  decide

end KanderFormal.Proofs.IssueImport
