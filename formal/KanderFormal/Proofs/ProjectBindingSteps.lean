import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.ProjectBinding

/-
Encoded state and step-level evaluation lemmas for `ProjectBinding`.
Every declared event evaluates to an explicit `if` on the state components `PB`.
-/
namespace KanderFormal.Proofs.ProjectBinding

open KanderFormal KanderFormal.Machines.ProjectBinding KanderFormal.Proofs.Scalar

abbrev M := projectBindingMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- Explicit components of a `ProjectBinding` state.
- `kind`, `pendingKind`: 0 unbound, 1 origin, 2 local
- `phase`: 0 idle, 1 firstBindPending, 2 rebindAuditAppended, 3 rebindRegistryReplaced
- `attempt`: 0 none, 1 unapplied, 2 applied, 3 voided
- `lastAction`: 0 none, 1 created, 2 keep, 3 deferUnbound, 4 bindOrigin,
  5 bindLocal, 6 rebindNoop, 7 rebindCommitted -/
structure PB where
  registered : Bool
  kind : Nat
  bindingRev : Nat
  broken : Bool
  phase : Nat
  pendingKind : Nat
  attempt : Nat
  attemptRev : Nat
  lastAction : Nat
  deriving DecidableEq, Repr

def enc (x : PB) : State :=
  [ ("registered", boolV x.registered),
    ("kind", enumV x.kind),
    ("bindingRev", natV x.bindingRev),
    ("broken", boolV x.broken),
    ("phase", enumV x.phase),
    ("pendingKind", enumV x.pendingKind),
    ("attempt", enumV x.attempt),
    ("attemptRev", natV x.attemptRev),
    ("lastAction", enumV x.lastAction) ]

def Bounds (p : Params) (x : PB) : Prop :=
  x.kind < 3 ∧ x.bindingRev ≤ p "maxRev" ∧ x.phase < 4 ∧ x.pendingKind < 3 ∧
    x.attempt < 4 ∧ x.attemptRev ≤ p "maxRev" ∧ x.lastAction < 8

theorem enc_inj {x y : PB} (h : enc x = enc y) : x = y := by
  cases x; cases y
  simp [enc, natV, boolV, enumV] at h
  obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := h
  rfl

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ Bounds p x := by
  obtain ⟨hn, hc⟩ := h
  match s, hn with
  | [(_, v1), (_, v2), (_, v3), (_, v4), (_, v5), (_, v6), (_, v7), (_, v8), (_, v9)], hn =>
    simp [projectBindingMachine] at hn
    obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := hn
    obtain ⟨t1, ht1, c1⟩ := hc "registered" v1 (by simp [lookup])
    obtain ⟨t2, ht2, c2⟩ := hc "kind" v2 (by simp [lookup])
    obtain ⟨t3, ht3, c3⟩ := hc "bindingRev" v3 (by simp [lookup])
    obtain ⟨t4, ht4, c4⟩ := hc "broken" v4 (by simp [lookup])
    obtain ⟨t5, ht5, c5⟩ := hc "phase" v5 (by simp [lookup])
    obtain ⟨t6, ht6, c6⟩ := hc "pendingKind" v6 (by simp [lookup])
    obtain ⟨t7, ht7, c7⟩ := hc "attempt" v7 (by simp [lookup])
    obtain ⟨t8, ht8, c8⟩ := hc "attemptRev" v8 (by simp [lookup])
    obtain ⟨t9, ht9, c9⟩ := hc "lastAction" v9 (by simp [lookup])
    cases (rfl : M.fieldTy "registered" = some (.scalar .bool)).symm.trans ht1
    cases (rfl : M.fieldTy "kind" = some (.scalar (.enum "bindingKind"))).symm.trans ht2
    cases (rfl : M.fieldTy "bindingRev" = some (.scalar (.nat "maxRev"))).symm.trans ht3
    cases (rfl : M.fieldTy "broken" = some (.scalar .bool)).symm.trans ht4
    cases (rfl : M.fieldTy "phase" = some (.scalar (.enum "opPhase"))).symm.trans ht5
    cases (rfl : M.fieldTy "pendingKind" = some (.scalar (.enum "bindingKind"))).symm.trans ht6
    cases (rfl : M.fieldTy "attempt" = some (.scalar (.enum "attemptStatus"))).symm.trans ht7
    cases (rfl : M.fieldTy "attemptRev" = some (.scalar (.nat "maxRev"))).symm.trans ht8
    cases (rfl : M.fieldTy "lastAction" = some (.scalar (.enum "regAction"))).symm.trans ht9
    obtain ⟨reg, rfl⟩ := conforms_bool c1
    obtain ⟨kd, rfl, hkd⟩ := conforms_enum (rfl : M.enumSize "bindingKind" = some 3) c2
    obtain ⟨rev, rfl, hrev⟩ := conforms_nat c3
    obtain ⟨br, rfl⟩ := conforms_bool c4
    obtain ⟨ph, rfl, hph⟩ := conforms_enum (rfl : M.enumSize "opPhase" = some 4) c5
    obtain ⟨pk, rfl, hpk⟩ := conforms_enum (rfl : M.enumSize "bindingKind" = some 3) c6
    obtain ⟨att, rfl, hatt⟩ := conforms_enum (rfl : M.enumSize "attemptStatus" = some 4) c7
    obtain ⟨arev, rfl, harev⟩ := conforms_nat c8
    obtain ⟨la, rfl, hla⟩ := conforms_enum (rfl : M.enumSize "regAction" = some 8) c9
    exact ⟨⟨reg, kd, rev, br, ph, pk, att, arev, la⟩, rfl, hkd, hrev, hph, hpk, hatt, harev, hla⟩

theorem find_registerNew : M.findEvent "registerNew" = some registerNewEvent := rfl
theorem find_registerExisting : M.findEvent "registerExisting" = some registerExistingEvent := rfl
theorem find_commitFirstBind : M.findEvent "commitFirstBind" = some commitFirstBindEvent := rfl
theorem find_rollbackFirstBind : M.findEvent "rollbackFirstBind" = some rollbackFirstBindEvent := rfl
theorem find_rebindCheck : M.findEvent "rebindCheck" = some rebindCheckEvent := rfl
theorem find_rebindNoop : M.findEvent "rebindNoop" = some rebindNoopEvent := rfl
theorem find_rebindBegin : M.findEvent "rebindBegin" = some rebindBeginEvent := rfl
theorem find_rebindCommit : M.findEvent "rebindCommit" = some rebindCommitEvent := rfl
theorem find_rebindFinish : M.findEvent "rebindFinish" = some rebindFinishEvent := rfl
theorem find_rebindVoid : M.findEvent "rebindVoid" = some rebindVoidEvent := rfl
theorem find_rebindVoidFailed : M.findEvent "rebindVoidFailed" = some rebindVoidFailedEvent := rfl
theorem find_recoverOpen : M.findEvent "recoverOpen" = some recoverOpenEvent := rfl
theorem find_checkApplied : M.findEvent "checkApplied" = some checkAppliedEvent := rfl
theorem find_allowStartHost : M.findEvent "allowStartHost" = some allowStartHostEvent := rfl

theorem size_bindingKind : M.enumSize "bindingKind" = some 3 := rfl
theorem ctors_bindingKind : M.ctorsOf "bindingKind" = some ["unbound", "origin", "local"] := rfl
theorem size_reqMatch : M.enumSize "reqMatch" = some 3 := rfl
theorem ctors_reqMatch : M.ctorsOf "reqMatch" = some ["absent", "same", "different"] := rfl
theorem size_scanStatus : M.enumSize "scanStatus" = some 3 := rfl
theorem ctors_scanStatus : M.ctorsOf "scanStatus" = some ["clean", "incompleteInventory", "fatalError"] := rfl
theorem size_opPhase : M.enumSize "opPhase" = some 4 := rfl
theorem ctors_opPhase : M.ctorsOf "opPhase" = some ["idle", "firstBindPending", "rebindAuditAppended", "rebindRegistryReplaced"] := rfl
theorem size_attemptStatus : M.enumSize "attemptStatus" = some 4 := rfl
theorem ctors_attemptStatus : M.ctorsOf "attemptStatus" = some ["none", "unapplied", "applied", "voided"] := rfl
theorem size_regAction : M.enumSize "regAction" = some 8 := rfl
theorem ctors_regAction : M.ctorsOf "regAction" =
    some ["none", "created", "keep", "deferUnbound", "bindOrigin", "bindLocal", "rebindNoop", "rebindCommitted"] := rfl

theorem ty_registered : M.fieldTy "registered" = some (.scalar .bool) := rfl
theorem ty_kind : M.fieldTy "kind" = some (.scalar (.enum "bindingKind")) := rfl
theorem ty_bindingRev : M.fieldTy "bindingRev" = some (.scalar (.nat "maxRev")) := rfl
theorem ty_broken : M.fieldTy "broken" = some (.scalar .bool) := rfl
theorem ty_phase : M.fieldTy "phase" = some (.scalar (.enum "opPhase")) := rfl
theorem ty_pendingKind : M.fieldTy "pendingKind" = some (.scalar (.enum "bindingKind")) := rfl
theorem ty_attempt : M.fieldTy "attempt" = some (.scalar (.enum "attemptStatus")) := rfl
theorem ty_attemptRev : M.fieldTy "attemptRev" = some (.scalar (.nat "maxRev")) := rfl
theorem ty_lastAction : M.fieldTy "lastAction" = some (.scalar (.enum "regAction")) := rfl

def anyBlocker (hc hi hgl hso hg : Bool) : Bool :=
  hc || (hi || (hgl || (hso || hg)))

def newKind (ml hr hl : Bool) : Nat :=
  if ml = true ∨ hr = false then (if hl = true then 2 else 0) else 1

def regWantLocalScan (kind : Nat) (ml : Bool) (rr rl : Nat) : Bool :=
  decide (kind = 0) && (ml || decide (rr = 0)) && decide (rl ≠ 0)

def regWillBindOrigin (kind : Nat) (ml : Bool) (rr : Nat) : Bool :=
  decide (kind = 0) && !ml && decide (rr ≠ 0)

def regWillBindLocal (kind : Nat) (ml : Bool) (rr rl ss : Nat) (hc hi hgl hso hg : Bool) : Bool :=
  regWantLocalScan kind ml rr rl && decide (ss = 0) && !anyBlocker hc hi hgl hso hg

abbrev regExistingGuard (x : PB) (ml : Bool) (rr rl ss : Nat) (hc hi hgl hso hg : Bool) : Prop :=
  rr < 3 ∧ rl < 3 ∧ ss < 3 ∧
  x.registered = true ∧ x.phase = 0 ∧
  (ml = false ∨ rl ≠ 0) ∧
  (x.kind ≠ 2 ∨ rl ≠ 2) ∧
  (x.kind ≠ 1 ∨ (ml = false ∧ rr ≠ 2)) ∧
  (regWantLocalScan x.kind ml rr rl = false ∨
    (ss ≠ 2 ∧ (ml = false ∨ (ss = 0 ∧ anyBlocker hc hi hgl hso hg = false))))

def regExistingNext (x : PB) (ml : Bool) (rr rl ss : Nat) (hc hi hgl hso hg : Bool) : PB :=
  let wo := regWillBindOrigin x.kind ml rr
  let wl := regWillBindLocal x.kind ml rr rl ss hc hi hgl hso hg
  { x with
    phase := if wo || wl then 1 else 0
    pendingKind := if wo then 1 else if wl then 2 else 0
    lastAction :=
      if x.kind ≠ 0 then 2
      else if wo then 4
      else if rl = 0 then 2
      else if wl then 5
      else 3 }

def recoverAttempt (x : PB) : Nat :=
  if x.attempt = 1 then
    if 0 < x.attemptRev ∧ x.attemptRev ≤ x.bindingRev then 2 else 3
  else x.attempt

theorem eval_anyBlocker_reg (p : Params) (s : State) (ml : Bool) (rr rl ss : Nat)
    (hc hi hgl hso hg : Bool) :
    eval { m := M, params := p, state := s
           args := [("modeLocal", .scalar (.bool ml)), ("reqRemote", .scalar (.enum rr)),
             ("reqLocal", .scalar (.enum rl)), ("scanStatus", .scalar (.enum ss)),
             ("hasCards", .scalar (.bool hc)), ("hasIntegrations", .scalar (.bool hi)),
             ("hasGroupLeases", .scalar (.bool hgl)), ("hasStartOrders", .scalar (.bool hso)),
             ("hasGroups", .scalar (.bool hg))]
           bound := [] }
      anyBlockerExpr = some (.scalar (.bool (anyBlocker hc hi hgl hso hg))) := by
  simp [anyBlockerExpr, anyBlocker, orE, a, eval, lookup, boolOr, boolV]

theorem eval_anyBlocker_rebindCheck (p : Params) (s : State) (cv tv em st : Bool) (ss : Nat)
    (hc hi hgl hso hg rm : Bool) :
    eval { m := M, params := p, state := s
           args := [("clientValid", .scalar (.bool cv)), ("targetValid", .scalar (.bool tv)),
             ("expectedMatch", .scalar (.bool em)), ("sameTarget", .scalar (.bool st)),
             ("scanStatus", .scalar (.enum ss)),
             ("hasCards", .scalar (.bool hc)), ("hasIntegrations", .scalar (.bool hi)),
             ("hasGroupLeases", .scalar (.bool hgl)), ("hasStartOrders", .scalar (.bool hso)),
             ("hasGroups", .scalar (.bool hg)), ("room", .scalar (.bool rm))]
           bound := [] }
      anyBlockerExpr = some (.scalar (.bool (anyBlocker hc hi hgl hso hg))) := by
  simp [anyBlockerExpr, anyBlocker, orE, a, eval, lookup, boolOr, boolV]

theorem eval_anyBlocker_rebindBegin (p : Params) (s : State) (tk : Nat) (cv tv em : Bool) (ss : Nat)
    (hc hi hgl hso hg rm : Bool) :
    eval { m := M, params := p, state := s
           args := [("targetKind", .scalar (.enum tk)), ("clientValid", .scalar (.bool cv)),
             ("targetValid", .scalar (.bool tv)), ("expectedMatch", .scalar (.bool em)),
             ("scanStatus", .scalar (.enum ss)),
             ("hasCards", .scalar (.bool hc)), ("hasIntegrations", .scalar (.bool hi)),
             ("hasGroupLeases", .scalar (.bool hgl)), ("hasStartOrders", .scalar (.bool hso)),
             ("hasGroups", .scalar (.bool hg)), ("room", .scalar (.bool rm))]
           bound := [] }
      anyBlockerExpr = some (.scalar (.bool (anyBlocker hc hi hgl hso hg))) := by
  simp [anyBlockerExpr, anyBlocker, orE, a, eval, lookup, boolOr, boolV]

macro "pb_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step,
      size_bindingKind, ctors_bindingKind, size_reqMatch, ctors_reqMatch,
      size_scanStatus, ctors_scanStatus, size_opPhase, ctors_opPhase,
      size_attemptStatus, ctors_attemptStatus, size_regAction, ctors_regAction,
      ty_registered, ty_kind, ty_bindingRev, ty_broken, ty_phase,
      ty_pendingKind, ty_attempt, ty_attemptRev, ty_lastAction,
      lookup, blockerArgs, eval_anyBlocker_reg, eval_anyBlocker_rebindCheck, eval_anyBlocker_rebindBegin,
      kindLit, kindIs, matchLit, scanLit, phaseLit, phaseIs, attemptLit, attemptIs, actionLit,
      boolArg, bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, natAdd,
      boolAnd, boolOr, boolNot, indexOf, enumV, boolV, natV,
      f, a, p, tt, ff, eq, ne, lt, le, gt, andE, orE, notE,
      evalAssigns, applyUpdates, enc, gt_iff_lt,
      or_assoc, and_assoc, Bool.and_assoc, Bool.or_assoc, map_ite, ite_and_self,
      ite_ite_none, $ts,*])

theorem step_registerNew (p : Params) (x : PB) (nv rv lv mv ml hr hl cl un ic do_ : Bool) :
    step M p (enc x) ⟨"registerNew",
      [boolV nv, boolV rv, boolV lv, boolV mv, boolV ml, boolV hr, boolV hl,
       boolV cl, boolV un, boolV ic, boolV do_]⟩ =
      if x.registered = false ∧ x.phase = 0 ∧ x.broken = false ∧
          nv = true ∧ rv = true ∧ lv = true ∧ mv = true ∧
          (ml = false ∨ hl = true) ∧
          cl = false ∧ un = false ∧ ic = false ∧ do_ = false then
        some (enc { x with registered := true, kind := newKind ml hr hl, bindingRev := 0, lastAction := 1 })
      else none := by
  cases ml <;> cases hr <;> cases hl <;>
    pb_simp [find_registerNew, registerNewEvent, newKind]

private theorem step_registerExisting_unbound_auto (p : Params) (x : PB) (hk : x.kind = 0)
    (rr rl ss : Nat) (hrr : rr < 3) (hrl : rl < 3) (hss : ss < 3)
    (hc hi hgl hso hg : Bool) :
    step M p (enc x) ⟨"registerExisting",
      [boolV false, enumV rr, enumV rl, enumV ss,
       boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg]⟩ =
      if regExistingGuard x false rr rl ss hc hi hgl hso hg then
        some (enc (regExistingNext x false rr rl ss hc hi hgl hso hg))
      else none := by
  by_cases hrr0 : rr = 0
  · subst hrr0
    by_cases hrl0 : rl = 0
    · subst hrl0
      pb_simp [find_registerExisting, registerExistingEvent, hk, hss,
        regExistingGuard, regExistingNext, regWantLocalScan, regWillBindOrigin, regWillBindLocal]
    · have hssC : ss = 0 ∨ ss = 1 ∨ ss = 2 := by omega
      have habC : anyBlocker hc hi hgl hso hg = false ∨ anyBlocker hc hi hgl hso hg = true := by
        cases anyBlocker hc hi hgl hso hg <;> simp
      rcases hssC with rfl | rfl | rfl <;> rcases habC with hab | hab <;>
        pb_simp [find_registerExisting, registerExistingEvent, hk, hrl, hrl0, hab,
          regExistingGuard, regExistingNext, regWantLocalScan, regWillBindOrigin, regWillBindLocal]
  · pb_simp [find_registerExisting, registerExistingEvent, hk, hrr, hrr0, hrl, hss,
      regExistingGuard, regExistingNext, regWantLocalScan, regWillBindOrigin, regWillBindLocal]

private theorem step_registerExisting_unbound_local (p : Params) (x : PB) (hk : x.kind = 0)
    (rr rl ss : Nat) (hrr : rr < 3) (hrl : rl < 3) (hss : ss < 3)
    (hc hi hgl hso hg : Bool) :
    step M p (enc x) ⟨"registerExisting",
      [boolV true, enumV rr, enumV rl, enumV ss,
       boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg]⟩ =
      if regExistingGuard x true rr rl ss hc hi hgl hso hg then
        some (enc (regExistingNext x true rr rl ss hc hi hgl hso hg))
      else none := by
  by_cases hrl0 : rl = 0
  · subst hrl0
    pb_simp [find_registerExisting, registerExistingEvent, hk, hrr, hss,
      regExistingGuard, regExistingNext, regWantLocalScan, regWillBindOrigin, regWillBindLocal]
  · have hssC : ss = 0 ∨ ss = 1 ∨ ss = 2 := by omega
    have habC : anyBlocker hc hi hgl hso hg = false ∨ anyBlocker hc hi hgl hso hg = true := by
      cases anyBlocker hc hi hgl hso hg <;> simp
    rcases hssC with rfl | rfl | rfl <;> rcases habC with hab | hab <;>
      pb_simp [find_registerExisting, registerExistingEvent, hk, hrr, hrl, hrl0, hab,
        regExistingGuard, regExistingNext, regWantLocalScan, regWillBindOrigin, regWillBindLocal]

theorem step_registerExisting (p : Params) (x : PB) (hb : Bounds p x)
    (ml : Bool) (rr rl ss : Nat) (hc hi hgl hso hg : Bool) :
    step M p (enc x) ⟨"registerExisting",
      [boolV ml, enumV rr, enumV rl, enumV ss,
       boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg]⟩ =
      if regExistingGuard x ml rr rl ss hc hi hgl hso hg then
        some (enc (regExistingNext x ml rr rl ss hc hi hgl hso hg))
      else none := by
  by_cases hrr : rr < 3
  · by_cases hrl : rl < 3
    · by_cases hss : ss < 3
      · have hk : x.kind = 0 ∨ x.kind = 1 ∨ x.kind = 2 := by have := hb.1; omega
        rcases hk with hk | hk | hk
        · cases ml
          · exact step_registerExisting_unbound_auto p x hk rr rl ss hrr hrl hss hc hi hgl hso hg
          · exact step_registerExisting_unbound_local p x hk rr rl ss hrr hrl hss hc hi hgl hso hg
        · cases ml <;>
            pb_simp [find_registerExisting, registerExistingEvent, hk, hrr, hrl, hss,
              regExistingGuard, regExistingNext, regWantLocalScan, regWillBindOrigin, regWillBindLocal]
        · cases ml <;>
            pb_simp [find_registerExisting, registerExistingEvent, hk, hrr, hrl, hss,
              regExistingGuard, regExistingNext, regWantLocalScan, regWillBindOrigin, regWillBindLocal]
      · pb_simp [find_registerExisting, registerExistingEvent, hrr, hrl, hss, regExistingGuard]
    · pb_simp [find_registerExisting, registerExistingEvent, hrr, hrl, regExistingGuard]
  · pb_simp [find_registerExisting, registerExistingEvent, hrr, regExistingGuard]

theorem step_commitFirstBind (p : Params) (x : PB) (hb : Bounds p x) (cl : Bool) :
    step M p (enc x) ⟨"commitFirstBind", [boolV cl]⟩ =
      if x.registered = true ∧ x.phase = 1 ∧ x.kind = 0 ∧ x.pendingKind ≠ 0 ∧ cl = false then
        some (enc { x with kind := x.pendingKind, pendingKind := 0, phase := 0 })
      else none := by
  have hpk := hb.2.2.2.1
  pb_simp [find_commitFirstBind, commitFirstBindEvent, hpk]

theorem step_rollbackFirstBind (p : Params) (x : PB) :
    step M p (enc x) ⟨"rollbackFirstBind", []⟩ =
      if x.registered = true ∧ x.phase = 1 ∧ x.kind = 0 then
        some (enc { x with pendingKind := 0, phase := 0, lastAction := 0 })
      else none := by
  pb_simp [find_rollbackFirstBind, rollbackFirstBindEvent]

theorem step_rebindCheck (p : Params) (x : PB) (cv tv em st : Bool) (ss : Nat)
    (hc hi hgl hso hg rm : Bool) :
    step M p (enc x) ⟨"rebindCheck",
      [boolV cv, boolV tv, boolV em, boolV st, enumV ss,
       boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg, boolV rm]⟩ =
      if ss < 3 ∧ x.registered = true ∧ x.phase = 0 ∧ x.broken = false ∧
          cv = true ∧ tv = true ∧ em = true ∧ x.kind ≠ 0 ∧
          (st = true ∨ (ss = 0 ∧ anyBlocker hc hi hgl hso hg = false ∧ rm = true ∧ x.bindingRev < p "maxRev")) then
        some (enc x)
      else none := by
  by_cases hss : ss < 3
  · pb_simp [find_rebindCheck, rebindCheckEvent, hss]
  · pb_simp [find_rebindCheck, rebindCheckEvent, hss]

theorem step_rebindNoop (p : Params) (x : PB) (cv tv em : Bool) :
    step M p (enc x) ⟨"rebindNoop", [boolV cv, boolV tv, boolV em]⟩ =
      if x.registered = true ∧ x.phase = 0 ∧ x.broken = false ∧
          cv = true ∧ tv = true ∧ em = true ∧ x.kind ≠ 0 then
        some (enc { x with lastAction := 6 })
      else none := by
  pb_simp [find_rebindNoop, rebindNoopEvent]

theorem step_rebindBegin (p : Params) (x : PB) (tk : Nat) (cv tv em : Bool) (ss : Nat)
    (hc hi hgl hso hg rm : Bool) :
    step M p (enc x) ⟨"rebindBegin",
      [enumV tk, boolV cv, boolV tv, boolV em, enumV ss,
       boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg, boolV rm]⟩ =
      if tk < 3 ∧ ss < 3 ∧ x.registered = true ∧ x.phase = 0 ∧ x.broken = false ∧
          cv = true ∧ tv = true ∧ em = true ∧ x.kind ≠ 0 ∧ tk ≠ 0 ∧
          ss = 0 ∧ anyBlocker hc hi hgl hso hg = false ∧ rm = true ∧ x.bindingRev < p "maxRev" then
        some (enc { x with phase := 2, pendingKind := tk, attempt := 1, attemptRev := x.bindingRev + 1 })
      else none := by
  by_cases htk : tk < 3
  · by_cases hss : ss < 3
    · pb_simp [find_rebindBegin, rebindBeginEvent, htk, hss]
      by_cases hlt : x.bindingRev < p "maxRev"
      · have hle : x.bindingRev + 1 ≤ p "maxRev" := by omega
        simp [hlt, hle]
      · simp [hlt]
    · pb_simp [find_rebindBegin, rebindBeginEvent, htk, hss]
  · pb_simp [find_rebindBegin, rebindBeginEvent, htk]

theorem step_rebindCommit (p : Params) (x : PB) (hb : Bounds p x) :
    step M p (enc x) ⟨"rebindCommit", []⟩ =
      if x.registered = true ∧ x.phase = 2 ∧ x.broken = false ∧ x.kind ≠ 0 ∧
          x.pendingKind ≠ 0 ∧ x.attempt = 1 ∧ x.attemptRev = x.bindingRev + 1 then
        some (enc { x with
          kind := x.pendingKind, pendingKind := 0, bindingRev := x.attemptRev,
          phase := 3, attempt := 2, lastAction := 7 })
      else none := by
  obtain ⟨_, _, _, hpk, _, harev, _⟩ := hb
  pb_simp [find_rebindCommit, rebindCommitEvent, hpk, harev]

theorem step_rebindFinish (p : Params) (x : PB) :
    step M p (enc x) ⟨"rebindFinish", []⟩ =
      if x.registered = true ∧ x.phase = 3 ∧ x.broken = false then
        some (enc { x with phase := 0 })
      else none := by
  pb_simp [find_rebindFinish, rebindFinishEvent]

theorem step_rebindVoid (p : Params) (x : PB) :
    step M p (enc x) ⟨"rebindVoid", []⟩ =
      if x.registered = true ∧ x.phase = 2 ∧ x.broken = false ∧ x.attempt = 1 then
        some (enc { x with phase := 0, pendingKind := 0, attempt := 3 })
      else none := by
  pb_simp [find_rebindVoid, rebindVoidEvent]

theorem step_rebindVoidFailed (p : Params) (x : PB) :
    step M p (enc x) ⟨"rebindVoidFailed", []⟩ =
      if x.registered = true ∧ x.phase = 2 ∧ x.broken = false ∧ x.attempt = 1 then
        some (enc { x with phase := 0, pendingKind := 0, broken := true })
      else none := by
  pb_simp [find_rebindVoidFailed, rebindVoidFailedEvent]

theorem step_recoverOpen (p : Params) (x : PB) (hb : Bounds p x) :
    step M p (enc x) ⟨"recoverOpen", []⟩ =
      if x.registered = true then
        some (enc { x with broken := false, phase := 0, pendingKind := 0, attempt := recoverAttempt x })
      else none := by
  obtain ⟨_, _, _, _, hatt, _, _⟩ := hb
  by_cases ha1 : x.attempt = 1
  · by_cases happ : 0 < x.attemptRev ∧ x.attemptRev ≤ x.bindingRev
    · have hrec : recoverAttempt x = 2 := by simp [recoverAttempt, ha1, happ]
      pb_simp [find_recoverOpen, recoverOpenEvent, ha1, happ.1, happ.2, hrec]
    · have hrec : recoverAttempt x = 3 := by simp [recoverAttempt, ha1, happ]
      have hfalse : (decide (0 < x.attemptRev) && decide (x.attemptRev ≤ x.bindingRev)) = false := by
        cases h1 : decide (0 < x.attemptRev) <;> cases h2 : decide (x.attemptRev ≤ x.bindingRev)
        all_goals first | rfl | (exfalso; apply happ; simp_all)
      pb_simp [find_recoverOpen, recoverOpenEvent, ha1, hfalse, hrec]
  · have hrec : recoverAttempt x = x.attempt := by simp [recoverAttempt, ha1]
    pb_simp [find_recoverOpen, recoverOpenEvent, ha1, hatt, hrec]

theorem step_checkApplied (p : Params) (x : PB) (rm : Bool) :
    step M p (enc x) ⟨"checkApplied", [boolV rm]⟩ =
      if x.registered = true ∧ x.phase = 0 ∧ x.broken = false ∧ rm = true ∧
          x.attempt = 2 ∧ 0 < x.attemptRev ∧ x.attemptRev ≤ x.bindingRev then
        some (enc x)
      else none := by
  pb_simp [find_checkApplied, checkAppliedEvent]

theorem step_allowStartHost (p : Params) (x : PB) (sh : Bool) :
    step M p (enc x) ⟨"allowStartHost", [boolV sh]⟩ =
      if x.registered = true ∧ (x.kind = 1 ∨ (x.kind = 2 ∧ sh = true)) then
        some (enc x)
      else none := by
  pb_simp [find_allowStartHost, allowStartHostEvent]

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = registerNewEvent ∨ ev = registerExistingEvent ∨ ev = commitFirstBindEvent ∨
      ev = rollbackFirstBindEvent ∨ ev = rebindCheckEvent ∨ ev = rebindNoopEvent ∨
      ev = rebindBeginEvent ∨ ev = rebindCommitEvent ∨ ev = rebindFinishEvent ∨
      ev = rebindVoidEvent ∨ ev = rebindVoidFailedEvent ∨ ev = recoverOpenEvent ∨
      ev = checkAppliedEvent ∨ ev = allowStartHostEvent := by
  simpa [projectBindingMachine] using h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ nv rv lv mv ml hr hl cl un ic do_,
      e = ⟨"registerNew", [boolV nv, boolV rv, boolV lv, boolV mv, boolV ml, boolV hr, boolV hl,
        boolV cl, boolV un, boolV ic, boolV do_]⟩) ∨
    (∃ ml rr rl ss hc hi hgl hso hg, rr < 3 ∧ rl < 3 ∧ ss < 3 ∧
      e = ⟨"registerExisting", [boolV ml, enumV rr, enumV rl, enumV ss,
        boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg]⟩) ∨
    (∃ cl, e = ⟨"commitFirstBind", [boolV cl]⟩) ∨
    (e = ⟨"rollbackFirstBind", []⟩) ∨
    (∃ cv tv em st ss hc hi hgl hso hg rm, ss < 3 ∧
      e = ⟨"rebindCheck", [boolV cv, boolV tv, boolV em, boolV st, enumV ss,
        boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg, boolV rm]⟩) ∨
    (∃ cv tv em, e = ⟨"rebindNoop", [boolV cv, boolV tv, boolV em]⟩) ∨
    (∃ tk cv tv em ss hc hi hgl hso hg rm, tk < 3 ∧ ss < 3 ∧
      e = ⟨"rebindBegin", [enumV tk, boolV cv, boolV tv, boolV em, enumV ss,
        boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg, boolV rm]⟩) ∨
    (e = ⟨"rebindCommit", []⟩) ∨
    (e = ⟨"rebindFinish", []⟩) ∨
    (e = ⟨"rebindVoid", []⟩) ∨
    (e = ⟨"rebindVoidFailed", []⟩) ∨
    (e = ⟨"recoverOpen", []⟩) ∨
    (∃ rm, e = ⟨"checkApplied", [boolV rm]⟩) ∨
    (∃ sh, e = ⟨"allowStartHost", [boolV sh]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨_, _, _, rfl, c1, h1, _⟩ := bindArgs_cons hb
    obtain ⟨_, _, _, rfl, c2, h2, _⟩ := bindArgs_cons h1
    obtain ⟨_, _, _, rfl, c3, h3, _⟩ := bindArgs_cons h2
    obtain ⟨_, _, _, rfl, c4, h4, _⟩ := bindArgs_cons h3
    obtain ⟨_, _, _, rfl, c5, h5, _⟩ := bindArgs_cons h4
    obtain ⟨_, _, _, rfl, c6, h6, _⟩ := bindArgs_cons h5
    obtain ⟨_, _, _, rfl, c7, h7, _⟩ := bindArgs_cons h6
    obtain ⟨_, _, _, rfl, c8, h8, _⟩ := bindArgs_cons h7
    obtain ⟨_, _, _, rfl, c9, h9, _⟩ := bindArgs_cons h8
    obtain ⟨_, _, _, rfl, c10, h10, _⟩ := bindArgs_cons h9
    obtain ⟨_, _, _, rfl, c11, h11, _⟩ := bindArgs_cons h10
    obtain ⟨rfl, _⟩ := bindArgs_nil h11
    obtain ⟨nv, rfl⟩ := conforms_bool c1; obtain ⟨rv, rfl⟩ := conforms_bool c2
    obtain ⟨lv, rfl⟩ := conforms_bool c3; obtain ⟨mv, rfl⟩ := conforms_bool c4
    obtain ⟨ml, rfl⟩ := conforms_bool c5; obtain ⟨hr, rfl⟩ := conforms_bool c6
    obtain ⟨hl, rfl⟩ := conforms_bool c7; obtain ⟨cl, rfl⟩ := conforms_bool c8
    obtain ⟨un, rfl⟩ := conforms_bool c9; obtain ⟨ic, rfl⟩ := conforms_bool c10
    obtain ⟨do_, rfl⟩ := conforms_bool c11
    exact .inl ⟨nv, rv, lv, mv, ml, hr, hl, cl, un, ic, do_, rfl⟩
  · obtain ⟨_, _, _, rfl, c1, h1, _⟩ := bindArgs_cons hb
    obtain ⟨_, _, _, rfl, c2, h2, _⟩ := bindArgs_cons h1
    obtain ⟨_, _, _, rfl, c3, h3, _⟩ := bindArgs_cons h2
    obtain ⟨_, _, _, rfl, c4, h4, _⟩ := bindArgs_cons h3
    obtain ⟨_, _, _, rfl, c5, h5, _⟩ := bindArgs_cons h4
    obtain ⟨_, _, _, rfl, c6, h6, _⟩ := bindArgs_cons h5
    obtain ⟨_, _, _, rfl, c7, h7, _⟩ := bindArgs_cons h6
    obtain ⟨_, _, _, rfl, c8, h8, _⟩ := bindArgs_cons h7
    obtain ⟨_, _, _, rfl, c9, h9, _⟩ := bindArgs_cons h8
    obtain ⟨rfl, _⟩ := bindArgs_nil h9
    obtain ⟨ml, rfl⟩ := conforms_bool c1
    obtain ⟨rr, rfl, hrr⟩ := conforms_enum size_reqMatch c2
    obtain ⟨rl, rfl, hrl⟩ := conforms_enum size_reqMatch c3
    obtain ⟨ss, rfl, hss⟩ := conforms_enum size_scanStatus c4
    obtain ⟨hc, rfl⟩ := conforms_bool c5; obtain ⟨hi, rfl⟩ := conforms_bool c6
    obtain ⟨hgl, rfl⟩ := conforms_bool c7; obtain ⟨hso, rfl⟩ := conforms_bool c8
    obtain ⟨hg, rfl⟩ := conforms_bool c9
    exact .inr (.inl ⟨ml, rr, rl, ss, hc, hi, hgl, hso, hg, hrr, hrl, hss, rfl⟩)
  · obtain ⟨cl, rfl⟩ := args_b hb
    exact .inr (.inr (.inl ⟨cl, rfl⟩))
  · obtain ⟨rfl, _⟩ := bindArgs_nil hb
    exact .inr (.inr (.inr (.inl rfl)))
  · obtain ⟨_, _, _, rfl, c1, h1, _⟩ := bindArgs_cons hb
    obtain ⟨_, _, _, rfl, c2, h2, _⟩ := bindArgs_cons h1
    obtain ⟨_, _, _, rfl, c3, h3, _⟩ := bindArgs_cons h2
    obtain ⟨_, _, _, rfl, c4, h4, _⟩ := bindArgs_cons h3
    obtain ⟨_, _, _, rfl, c5, h5, _⟩ := bindArgs_cons h4
    obtain ⟨_, _, _, rfl, c6, h6, _⟩ := bindArgs_cons h5
    obtain ⟨_, _, _, rfl, c7, h7, _⟩ := bindArgs_cons h6
    obtain ⟨_, _, _, rfl, c8, h8, _⟩ := bindArgs_cons h7
    obtain ⟨_, _, _, rfl, c9, h9, _⟩ := bindArgs_cons h8
    obtain ⟨_, _, _, rfl, c10, h10, _⟩ := bindArgs_cons h9
    obtain ⟨_, _, _, rfl, c11, h11, _⟩ := bindArgs_cons h10
    obtain ⟨rfl, _⟩ := bindArgs_nil h11
    obtain ⟨cv, rfl⟩ := conforms_bool c1; obtain ⟨tv, rfl⟩ := conforms_bool c2
    obtain ⟨em, rfl⟩ := conforms_bool c3; obtain ⟨st, rfl⟩ := conforms_bool c4
    obtain ⟨ss, rfl, hss⟩ := conforms_enum size_scanStatus c5
    obtain ⟨hc, rfl⟩ := conforms_bool c6; obtain ⟨hi, rfl⟩ := conforms_bool c7
    obtain ⟨hgl, rfl⟩ := conforms_bool c8; obtain ⟨hso, rfl⟩ := conforms_bool c9
    obtain ⟨hg, rfl⟩ := conforms_bool c10; obtain ⟨rm, rfl⟩ := conforms_bool c11
    exact .inr (.inr (.inr (.inr (.inl ⟨cv, tv, em, st, ss, hc, hi, hgl, hso, hg, rm, hss, rfl⟩))))
  · obtain ⟨_, _, _, rfl, c1, h1, _⟩ := bindArgs_cons hb
    obtain ⟨_, _, _, rfl, c2, h2, _⟩ := bindArgs_cons h1
    obtain ⟨_, _, _, rfl, c3, h3, _⟩ := bindArgs_cons h2
    obtain ⟨rfl, _⟩ := bindArgs_nil h3
    obtain ⟨cv, rfl⟩ := conforms_bool c1; obtain ⟨tv, rfl⟩ := conforms_bool c2
    obtain ⟨em, rfl⟩ := conforms_bool c3
    exact .inr (.inr (.inr (.inr (.inr (.inl ⟨cv, tv, em, rfl⟩)))))
  · obtain ⟨_, _, _, rfl, c1, h1, _⟩ := bindArgs_cons hb
    obtain ⟨_, _, _, rfl, c2, h2, _⟩ := bindArgs_cons h1
    obtain ⟨_, _, _, rfl, c3, h3, _⟩ := bindArgs_cons h2
    obtain ⟨_, _, _, rfl, c4, h4, _⟩ := bindArgs_cons h3
    obtain ⟨_, _, _, rfl, c5, h5, _⟩ := bindArgs_cons h4
    obtain ⟨_, _, _, rfl, c6, h6, _⟩ := bindArgs_cons h5
    obtain ⟨_, _, _, rfl, c7, h7, _⟩ := bindArgs_cons h6
    obtain ⟨_, _, _, rfl, c8, h8, _⟩ := bindArgs_cons h7
    obtain ⟨_, _, _, rfl, c9, h9, _⟩ := bindArgs_cons h8
    obtain ⟨_, _, _, rfl, c10, h10, _⟩ := bindArgs_cons h9
    obtain ⟨_, _, _, rfl, c11, h11, _⟩ := bindArgs_cons h10
    obtain ⟨rfl, _⟩ := bindArgs_nil h11
    obtain ⟨tk, rfl, htk⟩ := conforms_enum size_bindingKind c1
    obtain ⟨cv, rfl⟩ := conforms_bool c2; obtain ⟨tv, rfl⟩ := conforms_bool c3
    obtain ⟨em, rfl⟩ := conforms_bool c4
    obtain ⟨ss, rfl, hss⟩ := conforms_enum size_scanStatus c5
    obtain ⟨hc, rfl⟩ := conforms_bool c6; obtain ⟨hi, rfl⟩ := conforms_bool c7
    obtain ⟨hgl, rfl⟩ := conforms_bool c8; obtain ⟨hso, rfl⟩ := conforms_bool c9
    obtain ⟨hg, rfl⟩ := conforms_bool c10; obtain ⟨rm, rfl⟩ := conforms_bool c11
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨tk, cv, tv, em, ss, hc, hi, hgl, hso, hg, rm, htk, hss, rfl⟩))))))
  · obtain ⟨rfl, _⟩ := bindArgs_nil hb
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl rfl)))))))
  · obtain ⟨rfl, _⟩ := bindArgs_nil hb
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl rfl))))))))
  · obtain ⟨rfl, _⟩ := bindArgs_nil hb
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl rfl)))))))))
  · obtain ⟨rfl, _⟩ := bindArgs_nil hb
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl rfl))))))))))
  · obtain ⟨rfl, _⟩ := bindArgs_nil hb
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl rfl)))))))))))
  · obtain ⟨rm, rfl⟩ := args_b hb
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨rm, rfl⟩))))))))))))
  · obtain ⟨sh, rfl⟩ := args_b hb
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr ⟨sh, rfl⟩))))))))))))

end KanderFormal.Proofs.ProjectBinding
