import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.ProjectPolicy

/-
Encoded state and step-level evaluation lemmas for `ProjectPolicy`.
Every declared event evaluates to an explicit `if` on the state components `PP`.
-/
namespace KanderFormal.Proofs.ProjectPolicy

open KanderFormal KanderFormal.Machines.ProjectPolicy KanderFormal.Proofs.Scalar

abbrev M := projectPolicyMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- Explicit components of a `ProjectPolicy` state.
- `writePhase`: 0 idle, 1 auditAppended, 2 policyReplaced
- `attempt`: 0 none, 1 unapplied, 2 applied, 3 voided -/
structure PP where
  rev : Nat
  hasEpoch : Bool
  broken : Bool
  writePhase : Nat
  attempt : Nat
  attemptRev : Nat
  attemptSameEpoch : Bool
  lastSnapshotFromPolicy : Bool
  lastRecordDecision : Bool
  deriving DecidableEq, Repr

def enc (x : PP) : State :=
  [ ("rev", natV x.rev),
    ("hasEpoch", boolV x.hasEpoch),
    ("broken", boolV x.broken),
    ("writePhase", enumV x.writePhase),
    ("attempt", enumV x.attempt),
    ("attemptRev", natV x.attemptRev),
    ("attemptSameEpoch", boolV x.attemptSameEpoch),
    ("lastSnapshotFromPolicy", boolV x.lastSnapshotFromPolicy),
    ("lastRecordDecision", boolV x.lastRecordDecision) ]

def Bounds (p : Params) (x : PP) : Prop :=
  x.rev ≤ p "maxRev" ∧ x.writePhase < 3 ∧ x.attempt < 4 ∧ x.attemptRev ≤ p "maxRev"

theorem enc_inj {x y : PP} (h : enc x = enc y) : x = y := by
  cases x; cases y
  simp [enc, natV, boolV, enumV] at h
  obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := h
  rfl

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ Bounds p x := by
  obtain ⟨hn, hc⟩ := h
  match s, hn with
  | [(_, v1), (_, v2), (_, v3), (_, v4), (_, v5), (_, v6), (_, v7), (_, v8), (_, v9)], hn =>
    simp [projectPolicyMachine] at hn
    obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := hn
    obtain ⟨t1, ht1, c1⟩ := hc "rev" v1 (by simp [lookup])
    obtain ⟨t2, ht2, c2⟩ := hc "hasEpoch" v2 (by simp [lookup])
    obtain ⟨t3, ht3, c3⟩ := hc "broken" v3 (by simp [lookup])
    obtain ⟨t4, ht4, c4⟩ := hc "writePhase" v4 (by simp [lookup])
    obtain ⟨t5, ht5, c5⟩ := hc "attempt" v5 (by simp [lookup])
    obtain ⟨t6, ht6, c6⟩ := hc "attemptRev" v6 (by simp [lookup])
    obtain ⟨t7, ht7, c7⟩ := hc "attemptSameEpoch" v7 (by simp [lookup])
    obtain ⟨t8, ht8, c8⟩ := hc "lastSnapshotFromPolicy" v8 (by simp [lookup])
    obtain ⟨t9, ht9, c9⟩ := hc "lastRecordDecision" v9 (by simp [lookup])
    cases (rfl : M.fieldTy "rev" = some (.scalar (.nat "maxRev"))).symm.trans ht1
    cases (rfl : M.fieldTy "hasEpoch" = some (.scalar .bool)).symm.trans ht2
    cases (rfl : M.fieldTy "broken" = some (.scalar .bool)).symm.trans ht3
    cases (rfl : M.fieldTy "writePhase" = some (.scalar (.enum "writePhase"))).symm.trans ht4
    cases (rfl : M.fieldTy "attempt" = some (.scalar (.enum "attemptStatus"))).symm.trans ht5
    cases (rfl : M.fieldTy "attemptRev" = some (.scalar (.nat "maxRev"))).symm.trans ht6
    cases (rfl : M.fieldTy "attemptSameEpoch" = some (.scalar .bool)).symm.trans ht7
    cases (rfl : M.fieldTy "lastSnapshotFromPolicy" = some (.scalar .bool)).symm.trans ht8
    cases (rfl : M.fieldTy "lastRecordDecision" = some (.scalar .bool)).symm.trans ht9
    obtain ⟨rev, rfl, hrev⟩ := conforms_nat c1
    obtain ⟨he, rfl⟩ := conforms_bool c2
    obtain ⟨br, rfl⟩ := conforms_bool c3
    obtain ⟨wp, rfl, hwp⟩ := conforms_enum (rfl : M.enumSize "writePhase" = some 3) c4
    obtain ⟨att, rfl, hatt⟩ := conforms_enum (rfl : M.enumSize "attemptStatus" = some 4) c5
    obtain ⟨arev, rfl, harev⟩ := conforms_nat c6
    obtain ⟨ase, rfl⟩ := conforms_bool c7
    obtain ⟨lsf, rfl⟩ := conforms_bool c8
    obtain ⟨lrd, rfl⟩ := conforms_bool c9
    exact ⟨⟨rev, he, br, wp, att, arev, ase, lsf, lrd⟩, rfl, hrev, hwp, hatt, harev⟩

theorem find_admitPut : M.findEvent "admitPut" = some admitPutEvent := rfl
theorem find_writeBegin : M.findEvent "writeBegin" = some writeBeginEvent := rfl
theorem find_writeCommit : M.findEvent "writeCommit" = some writeCommitEvent := rfl
theorem find_writeFinish : M.findEvent "writeFinish" = some writeFinishEvent := rfl
theorem find_writeVoid : M.findEvent "writeVoid" = some writeVoidEvent := rfl
theorem find_writeVoidFailed : M.findEvent "writeVoidFailed" = some writeVoidFailedEvent := rfl
theorem find_recoverOpen : M.findEvent "recoverOpen" = some recoverOpenEvent := rfl
theorem find_checkApplied : M.findEvent "checkApplied" = some checkAppliedEvent := rfl
theorem find_requireCurrent : M.findEvent "requireCurrent" = some requireCurrentEvent := rfl
theorem find_checkSnapshotClaim : M.findEvent "checkSnapshotClaim" = some checkSnapshotClaimEvent := rfl
theorem find_selectSnapshotSource : M.findEvent "selectSnapshotSource" = some selectSnapshotSourceEvent := rfl
theorem find_checkBatchRole : M.findEvent "checkBatchRole" = some checkBatchRoleEvent := rfl
theorem find_cacheBehind : M.findEvent "cacheBehind" = some cacheBehindEvent := rfl
theorem find_cacheStore : M.findEvent "cacheStore" = some cacheStoreEvent := rfl

theorem size_writePhase : M.enumSize "writePhase" = some 3 := rfl
theorem ctors_writePhase : M.ctorsOf "writePhase" = some ["idle", "auditAppended", "policyReplaced"] := rfl
theorem size_attemptStatus : M.enumSize "attemptStatus" = some 4 := rfl
theorem ctors_attemptStatus : M.ctorsOf "attemptStatus" = some ["none", "unapplied", "applied", "voided"] := rfl
theorem size_cacheStatus : M.enumSize "cacheStatus" = some 4 := rfl
theorem ctors_cacheStatus : M.ctorsOf "cacheStatus" = some ["missing", "invalid", "unset", "set"] := rfl

theorem ty_rev : M.fieldTy "rev" = some (.scalar (.nat "maxRev")) := rfl
theorem ty_hasEpoch : M.fieldTy "hasEpoch" = some (.scalar .bool) := rfl
theorem ty_broken : M.fieldTy "broken" = some (.scalar .bool) := rfl
theorem ty_writePhase : M.fieldTy "writePhase" = some (.scalar (.enum "writePhase")) := rfl
theorem ty_attempt : M.fieldTy "attempt" = some (.scalar (.enum "attemptStatus")) := rfl
theorem ty_attemptRev : M.fieldTy "attemptRev" = some (.scalar (.nat "maxRev")) := rfl
theorem ty_attemptSameEpoch : M.fieldTy "attemptSameEpoch" = some (.scalar .bool) := rfl
theorem ty_lastSnapshotFromPolicy : M.fieldTy "lastSnapshotFromPolicy" = some (.scalar .bool) := rfl
theorem ty_lastRecordDecision : M.fieldTy "lastRecordDecision" = some (.scalar .bool) := rfl

macro "pp_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, size_writePhase, ctors_writePhase, size_attemptStatus, ctors_attemptStatus,
      size_cacheStatus, ctors_cacheStatus,
      ty_rev, ty_hasEpoch, ty_broken, ty_writePhase, ty_attempt, ty_attemptRev,
      ty_attemptSameEpoch, ty_lastSnapshotFromPolicy, ty_lastRecordDecision,
      lookup, attemptAppliedExpr, phaseLit, phaseIs, attemptLit, attemptIs, cacheLit,
      boolArg, revArg, bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, natAdd,
      boolAnd, boolOr, boolNot, indexOf, enumV, boolV, natV,
      f, a, p, tt, ff, eq, ne, lt, le, gt, andE, orE, notE,
      evalAssigns, applyUpdates, enc, gt_iff_lt,
      or_assoc, and_assoc, Bool.and_assoc, Bool.or_assoc, map_ite, ite_and_self,
      ite_ite_none, $ts,*])

macro "pp_close" : tactic =>
  `(tactic| ((try split) <;> (try split) <;> (try split) <;>
    first | rfl | (exfalso; simp_all; done) | (simp_all; done) |
      (exfalso; simp_all; omega) | (simp_all; omega)))

theorem step_admitPut (p : Params) (x : PP) (cv vv re sv : Bool) :
    step M p (enc x) ⟨"admitPut", [boolV cv, boolV vv, boolV re, boolV sv]⟩ =
      if x.broken = false ∧ cv = true ∧ vv = true ∧ (re = true ∨ sv = true) then
        some (enc x) else none := by
  pp_simp [find_admitPut, admitPutEvent]

theorem step_writeBegin (p : Params) (x : PP) (exp : Nat) (rm cv vv sv : Bool) :
    step M p (enc x) ⟨"writeBegin", [natV exp, boolV rm, boolV cv, boolV vv, boolV sv]⟩ =
      if exp ≤ p "maxRev" ∧ x.writePhase = 0 ∧ x.broken = false ∧ cv = true ∧ vv = true ∧
          sv = true ∧ exp = x.rev ∧ rm = true ∧ x.rev < p "maxRev" then
        some (enc { x with writePhase := 1, attempt := 1, attemptRev := x.rev + 1, attemptSameEpoch := true })
      else none := by
  by_cases hexp : exp ≤ p "maxRev"
  · pp_simp [find_writeBegin, writeBeginEvent, hexp]
    by_cases hlt : x.rev < p "maxRev"
    · have hle : x.rev + 1 ≤ p "maxRev" := by omega
      simp [hlt, hle]
    · simp [hlt]
  · pp_simp [find_writeBegin, writeBeginEvent, hexp]

theorem step_writeCommit (p : Params) (x : PP) (hb : Bounds p x) :
    step M p (enc x) ⟨"writeCommit", []⟩ =
      if x.writePhase = 1 ∧ x.broken = false ∧ x.attempt = 1 ∧ x.attemptRev = x.rev + 1 then
        some (enc { x with rev := x.attemptRev, hasEpoch := true, writePhase := 2, attempt := 2 })
      else none := by
  obtain ⟨_, _, _, harev⟩ := hb
  pp_simp [find_writeCommit, writeCommitEvent, harev]

theorem step_writeFinish (p : Params) (x : PP) :
    step M p (enc x) ⟨"writeFinish", []⟩ =
      if x.writePhase = 2 ∧ x.broken = false then
        some (enc { x with writePhase := 0 }) else none := by
  pp_simp [find_writeFinish, writeFinishEvent]

theorem step_writeVoid (p : Params) (x : PP) :
    step M p (enc x) ⟨"writeVoid", []⟩ =
      if x.writePhase = 1 ∧ x.broken = false ∧ x.attempt = 1 then
        some (enc { x with writePhase := 0, attempt := 3 }) else none := by
  pp_simp [find_writeVoid, writeVoidEvent]

theorem step_writeVoidFailed (p : Params) (x : PP) :
    step M p (enc x) ⟨"writeVoidFailed", []⟩ =
      if x.writePhase = 1 ∧ x.broken = false ∧ x.attempt = 1 then
        some (enc { x with writePhase := 0, broken := true }) else none := by
  pp_simp [find_writeVoidFailed, writeVoidFailedEvent]

def recoverAttempt (x : PP) : Nat :=
  if x.attempt = 1 then
    if 0 < x.rev ∧ x.attemptSameEpoch = true ∧ x.attemptRev ≤ x.rev then 2 else 3
  else x.attempt

theorem step_recoverOpen (p : Params) (x : PP) (hb : Bounds p x) (df dr de dv : Bool) :
    step M p (enc x) ⟨"recoverOpen", [boolV df, boolV dr, boolV de, boolV dv]⟩ =
      if (df = false ∧ x.rev = 0 ∧ x.hasEpoch = false) ∨
          (df = true ∧ dr = true ∧ de = true ∧ dv = true ∧ 0 < x.rev ∧ x.hasEpoch = true) then
        some (enc { x with broken := false, writePhase := 0, attempt := recoverAttempt x })
      else none := by
  obtain ⟨_, _, hatt, _⟩ := hb
  by_cases ha1 : x.attempt = 1
  · by_cases happ : 0 < x.rev ∧ x.attemptSameEpoch = true ∧ x.attemptRev ≤ x.rev
    · have hrec : recoverAttempt x = 2 := by simp [recoverAttempt, ha1, happ]
      pp_simp [find_recoverOpen, recoverOpenEvent, ha1, happ.1, happ.2.1, happ.2.2, hrec]
    · have hrec : recoverAttempt x = 3 := by simp [recoverAttempt, ha1, happ]
      have hfalse : (decide (0 < x.rev) && (x.attemptSameEpoch && decide (x.attemptRev ≤ x.rev))) = false := by
        cases h1 : decide (0 < x.rev) <;> cases h2 : x.attemptSameEpoch <;> cases h3 : decide (x.attemptRev ≤ x.rev)
        all_goals first | rfl | (exfalso; apply happ; simp_all)
      pp_simp [find_recoverOpen, recoverOpenEvent, ha1, hfalse, hrec]
  · have hrec : recoverAttempt x = x.attempt := by simp [recoverAttempt, ha1]
    pp_simp [find_recoverOpen, recoverOpenEvent, ha1, hatt, hrec]

theorem step_checkApplied (p : Params) (x : PP) (km : Bool) :
    step M p (enc x) ⟨"checkApplied", [boolV km]⟩ =
      if x.writePhase = 0 ∧ x.broken = false ∧ km = true ∧ x.attempt = 2 ∧
          0 < x.rev ∧ x.attemptSameEpoch = true ∧ x.attemptRev ≤ x.rev then
        some (enc x) else none := by
  pp_simp [find_checkApplied, checkAppliedEvent]

theorem step_requireCurrent (p : Params) (x : PP) (rr : Nat) :
    step M p (enc x) ⟨"requireCurrent", [natV rr]⟩ =
      if rr ≤ p "maxRev" ∧ (x.rev = 0 ∨ rr = x.rev) then some (enc x) else none := by
  by_cases hrr : rr ≤ p "maxRev"
  · pp_simp [find_requireCurrent, requireCurrentEvent, hrr]
  · pp_simp [find_requireCurrent, requireCurrentEvent, hrr]

theorem step_checkSnapshotClaim (p : Params) (x : PP) (cr : Bool) (rr : Nat) (bmv bme : Bool) :
    step M p (enc x) ⟨"checkSnapshotClaim", [boolV cr, natV rr, boolV bmv, boolV bme]⟩ =
      if rr ≤ p "maxRev" ∧
          ((cr = false ∧ (bme = true ∨ bmv = true)) ∨
           (cr = true ∧ bme = false ∧ bmv = true ∧ (x.rev = 0 ∨ rr = x.rev))) then
        some (enc { x with lastSnapshotFromPolicy := decide (0 < x.rev) })
      else none := by
  by_cases hrr : rr ≤ p "maxRev"
  · pp_simp [find_checkSnapshotClaim, checkSnapshotClaimEvent, hrr]
  · pp_simp [find_checkSnapshotClaim, checkSnapshotClaimEvent, hrr]

theorem step_selectSnapshotSource (p : Params) (x : PP) (bmv : Bool) :
    step M p (enc x) ⟨"selectSnapshotSource", [boolV bmv]⟩ =
      if 0 < x.rev ∨ bmv = true then
        some (enc { x with lastSnapshotFromPolicy := decide (0 < x.rev) })
      else none := by
  pp_simp [find_selectSnapshotSource, selectSnapshotSourceEvent]

def roleNeedsDecision (rev : Nat) (aml sr lr rl na : Bool) : Bool :=
  decide (0 < rev) && rl && (if aml then lr else sr) && na

theorem step_checkBatchRole (p : Params) (x : PP) (aml sr lr rl na hd dom : Bool) :
    step M p (enc x)
      ⟨"checkBatchRole", [boolV aml, boolV sr, boolV lr, boolV rl, boolV na, boolV hd, boolV dom]⟩ =
      if roleNeedsDecision x.rev aml sr lr rl na = false ∨ (hd = true ∧ dom = true) then
        some (enc { x with lastRecordDecision := roleNeedsDecision x.rev aml sr lr rl na })
      else none := by
  by_cases hpos : 0 < x.rev <;> cases aml <;>
    (pp_simp [find_checkBatchRole, checkBatchRoleEvent, roleNeedsDecision, hpos]; try pp_close)

theorem step_cacheBehind (p : Params) (x : PP) (cs : Nat) (se ngb nrp : Bool) :
    step M p (enc x) ⟨"cacheBehind", [enumV cs, boolV se, boolV ngb, boolV nrp]⟩ =
      if cs < 4 ∧
          (if cs = 2 ∨ cs = 3 then (se = false ∨ ngb = true) else nrp = true) then
        some (enc x) else none := by
  by_cases hlt : cs < 4
  · have hcases : cs = 0 ∨ cs = 1 ∨ cs = 2 ∨ cs = 3 := by omega
    rcases hcases with rfl | rfl | rfl | rfl <;>
      pp_simp [find_cacheBehind, cacheBehindEvent]
  · pp_simp [find_cacheBehind, cacheBehindEvent, hlt]

theorem step_cacheStore (p : Params) (x : PP) (cs : Nat) (se ngb : Bool) :
    step M p (enc x) ⟨"cacheStore", [enumV cs, boolV se, boolV ngb]⟩ =
      if cs < 4 ∧ (if cs = 2 ∨ cs = 3 then (se = false ∨ ngb = true) else True) then
        some (enc x) else none := by
  by_cases hlt : cs < 4
  · have hcases : cs = 0 ∨ cs = 1 ∨ cs = 2 ∨ cs = 3 := by omega
    rcases hcases with rfl | rfl | rfl | rfl <;>
      pp_simp [find_cacheStore, cacheStoreEvent]
  · pp_simp [find_cacheStore, cacheStoreEvent, hlt]

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = admitPutEvent ∨ ev = writeBeginEvent ∨ ev = writeCommitEvent ∨
      ev = writeFinishEvent ∨ ev = writeVoidEvent ∨ ev = writeVoidFailedEvent ∨
      ev = recoverOpenEvent ∨ ev = checkAppliedEvent ∨ ev = requireCurrentEvent ∨
      ev = checkSnapshotClaimEvent ∨ ev = selectSnapshotSourceEvent ∨
      ev = checkBatchRoleEvent ∨ ev = cacheBehindEvent ∨ ev = cacheStoreEvent := by
  simpa [projectPolicyMachine] using h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ cv vv re sv, e = ⟨"admitPut", [boolV cv, boolV vv, boolV re, boolV sv]⟩) ∨
    (∃ exp rm cv vv sv, exp ≤ p "maxRev" ∧
      e = ⟨"writeBegin", [natV exp, boolV rm, boolV cv, boolV vv, boolV sv]⟩) ∨
    (e = ⟨"writeCommit", []⟩) ∨
    (e = ⟨"writeFinish", []⟩) ∨
    (e = ⟨"writeVoid", []⟩) ∨
    (e = ⟨"writeVoidFailed", []⟩) ∨
    (∃ df dr de dv, e = ⟨"recoverOpen", [boolV df, boolV dr, boolV de, boolV dv]⟩) ∨
    (∃ km, e = ⟨"checkApplied", [boolV km]⟩) ∨
    (∃ rr, rr ≤ p "maxRev" ∧ e = ⟨"requireCurrent", [natV rr]⟩) ∨
    (∃ cr rr bmv bme, rr ≤ p "maxRev" ∧
      e = ⟨"checkSnapshotClaim", [boolV cr, natV rr, boolV bmv, boolV bme]⟩) ∨
    (∃ bmv, e = ⟨"selectSnapshotSource", [boolV bmv]⟩) ∨
    (∃ aml sr lr rl na hd dom,
      e = ⟨"checkBatchRole", [boolV aml, boolV sr, boolV lr, boolV rl, boolV na, boolV hd, boolV dom]⟩) ∨
    (∃ cs se ngb nrp, cs < 4 ∧
      e = ⟨"cacheBehind", [enumV cs, boolV se, boolV ngb, boolV nrp]⟩) ∨
    (∃ cs se ngb, cs < 4 ∧ e = ⟨"cacheStore", [enumV cs, boolV se, boolV ngb]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨_, _, _, rfl, c1, h1, _⟩ := bindArgs_cons hb
    obtain ⟨_, _, _, rfl, c2, h2, _⟩ := bindArgs_cons h1
    obtain ⟨_, _, _, rfl, c3, h3, _⟩ := bindArgs_cons h2
    obtain ⟨_, _, _, rfl, c4, h4, _⟩ := bindArgs_cons h3
    obtain ⟨rfl, _⟩ := bindArgs_nil h4
    obtain ⟨cv, rfl⟩ := conforms_bool c1; obtain ⟨vv, rfl⟩ := conforms_bool c2
    obtain ⟨re, rfl⟩ := conforms_bool c3; obtain ⟨sv, rfl⟩ := conforms_bool c4
    exact .inl ⟨cv, vv, re, sv, rfl⟩
  · obtain ⟨_, _, _, rfl, c1, h1, _⟩ := bindArgs_cons hb
    obtain ⟨_, _, _, rfl, c2, h2, _⟩ := bindArgs_cons h1
    obtain ⟨_, _, _, rfl, c3, h3, _⟩ := bindArgs_cons h2
    obtain ⟨_, _, _, rfl, c4, h4, _⟩ := bindArgs_cons h3
    obtain ⟨_, _, _, rfl, c5, h5, _⟩ := bindArgs_cons h4
    obtain ⟨rfl, _⟩ := bindArgs_nil h5
    obtain ⟨exp, rfl, hexp⟩ := conforms_nat c1
    obtain ⟨rm, rfl⟩ := conforms_bool c2; obtain ⟨cv, rfl⟩ := conforms_bool c3
    obtain ⟨vv, rfl⟩ := conforms_bool c4; obtain ⟨sv, rfl⟩ := conforms_bool c5
    exact .inr (.inl ⟨exp, rm, cv, vv, sv, hexp, rfl⟩)
  · obtain ⟨rfl, _⟩ := bindArgs_nil hb; exact .inr (.inr (.inl rfl))
  · obtain ⟨rfl, _⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inl rfl)))
  · obtain ⟨rfl, _⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inl rfl))))
  · obtain ⟨rfl, _⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inl rfl)))))
  · obtain ⟨_, _, _, rfl, c1, h1, _⟩ := bindArgs_cons hb
    obtain ⟨_, _, _, rfl, c2, h2, _⟩ := bindArgs_cons h1
    obtain ⟨_, _, _, rfl, c3, h3, _⟩ := bindArgs_cons h2
    obtain ⟨_, _, _, rfl, c4, h4, _⟩ := bindArgs_cons h3
    obtain ⟨rfl, _⟩ := bindArgs_nil h4
    obtain ⟨df, rfl⟩ := conforms_bool c1; obtain ⟨dr, rfl⟩ := conforms_bool c2
    obtain ⟨de, rfl⟩ := conforms_bool c3; obtain ⟨dv, rfl⟩ := conforms_bool c4
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨df, dr, de, dv, rfl⟩))))))
  · obtain ⟨km, rfl⟩ := args_b hb
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨km, rfl⟩)))))))
  · obtain ⟨_, _, _, rfl, c1, h1, _⟩ := bindArgs_cons hb
    obtain ⟨rfl, _⟩ := bindArgs_nil h1
    obtain ⟨rr, rfl, hrr⟩ := conforms_nat c1
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨rr, hrr, rfl⟩))))))))
  · obtain ⟨_, _, _, rfl, c1, h1, _⟩ := bindArgs_cons hb
    obtain ⟨_, _, _, rfl, c2, h2, _⟩ := bindArgs_cons h1
    obtain ⟨_, _, _, rfl, c3, h3, _⟩ := bindArgs_cons h2
    obtain ⟨_, _, _, rfl, c4, h4, _⟩ := bindArgs_cons h3
    obtain ⟨rfl, _⟩ := bindArgs_nil h4
    obtain ⟨cr, rfl⟩ := conforms_bool c1; obtain ⟨rr, rfl, hrr⟩ := conforms_nat c2
    obtain ⟨bmv, rfl⟩ := conforms_bool c3; obtain ⟨bme, rfl⟩ := conforms_bool c4
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨cr, rr, bmv, bme, hrr, rfl⟩)))))))))
  · obtain ⟨bmv, rfl⟩ := args_b hb
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨bmv, rfl⟩))))))))))
  · obtain ⟨_, _, _, rfl, c1, h1, _⟩ := bindArgs_cons hb
    obtain ⟨_, _, _, rfl, c2, h2, _⟩ := bindArgs_cons h1
    obtain ⟨_, _, _, rfl, c3, h3, _⟩ := bindArgs_cons h2
    obtain ⟨_, _, _, rfl, c4, h4, _⟩ := bindArgs_cons h3
    obtain ⟨_, _, _, rfl, c5, h5, _⟩ := bindArgs_cons h4
    obtain ⟨_, _, _, rfl, c6, h6, _⟩ := bindArgs_cons h5
    obtain ⟨_, _, _, rfl, c7, h7, _⟩ := bindArgs_cons h6
    obtain ⟨rfl, _⟩ := bindArgs_nil h7
    obtain ⟨aml, rfl⟩ := conforms_bool c1; obtain ⟨sr, rfl⟩ := conforms_bool c2
    obtain ⟨lr, rfl⟩ := conforms_bool c3; obtain ⟨rl, rfl⟩ := conforms_bool c4
    obtain ⟨na, rfl⟩ := conforms_bool c5; obtain ⟨hd, rfl⟩ := conforms_bool c6
    obtain ⟨dom, rfl⟩ := conforms_bool c7
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨aml, sr, lr, rl, na, hd, dom, rfl⟩)))))))))))
  · obtain ⟨_, _, _, rfl, c1, h1, _⟩ := bindArgs_cons hb
    obtain ⟨_, _, _, rfl, c2, h2, _⟩ := bindArgs_cons h1
    obtain ⟨_, _, _, rfl, c3, h3, _⟩ := bindArgs_cons h2
    obtain ⟨_, _, _, rfl, c4, h4, _⟩ := bindArgs_cons h3
    obtain ⟨rfl, _⟩ := bindArgs_nil h4
    obtain ⟨cs, rfl, hcs⟩ := conforms_enum size_cacheStatus c1
    obtain ⟨se, rfl⟩ := conforms_bool c2; obtain ⟨ngb, rfl⟩ := conforms_bool c3
    obtain ⟨nrp, rfl⟩ := conforms_bool c4
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨cs, se, ngb, nrp, hcs, rfl⟩))))))))))))
  · obtain ⟨_, _, _, rfl, c1, h1, _⟩ := bindArgs_cons hb
    obtain ⟨_, _, _, rfl, c2, h2, _⟩ := bindArgs_cons h1
    obtain ⟨_, _, _, rfl, c3, h3, _⟩ := bindArgs_cons h2
    obtain ⟨rfl, _⟩ := bindArgs_nil h3
    obtain ⟨cs, rfl, hcs⟩ := conforms_enum size_cacheStatus c1
    obtain ⟨se, rfl⟩ := conforms_bool c2; obtain ⟨ngb, rfl⟩ := conforms_bool c3
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr ⟨cs, se, ngb, hcs, rfl⟩))))))))))))

end KanderFormal.Proofs.ProjectPolicy
