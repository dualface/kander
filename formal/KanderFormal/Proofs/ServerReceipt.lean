import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.ServerReceipt

namespace KanderFormal.Proofs.ServerReceipt

open KanderFormal KanderFormal.Machines.ServerReceipt KanderFormal.Proofs.Scalar

abbrev M := serverReceiptMachine

theorem wellTyped : M.wellTyped = true := by decide

structure RS where
  slotMode : Nat
  slotStatus : Nat
  slotKeyMatch : Bool
  slotOpDigestMatch : Bool
  slotOverwritten : Bool
  phase : Nat
  lastAction : Nat
  otherScopeWrites : Nat
  domainCommitted : Bool
  commitCount : Nat
  postCommitRuns : Nat
  deriving DecidableEq, Repr

def enc (x : RS) : State := [
  ("slotMode", enumV x.slotMode),
  ("slotStatus", enumV x.slotStatus),
  ("slotKeyMatch", boolV x.slotKeyMatch),
  ("slotOpDigestMatch", boolV x.slotOpDigestMatch),
  ("slotOverwritten", boolV x.slotOverwritten),
  ("phase", enumV x.phase),
  ("lastAction", enumV x.lastAction),
  ("otherScopeWrites", natV x.otherScopeWrites),
  ("domainCommitted", boolV x.domainCommitted),
  ("commitCount", natV x.commitCount),
  ("postCommitRuns", natV x.postCommitRuns)
]

def initRS : RS where
  slotMode := 0
  slotStatus := 0
  slotKeyMatch := false
  slotOpDigestMatch := false
  slotOverwritten := false
  phase := 0
  lastAction := 0
  otherScopeWrites := 0
  domainCommitted := false
  commitCount := 0
  postCommitRuns := 0

theorem initial_eq_enc (p : Params) : initial M p = enc initRS := rfl

theorem enc_inj {x y : RS} (h : enc x = enc y) : x = y := by
  cases x; cases y
  simp [enc, enumV, boolV, natV] at h
  obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := h
  rfl

structure Bounds (p : Params) (x : RS) : Prop where
  mode : x.slotMode < 2
  status : x.slotStatus < 2
  phase : x.phase < 3
  act : x.lastAction < 9
  other : x.otherScopeWrites ≤ p "maxOps"
  commits : x.commitCount ≤ p "maxOps"
  postRuns : x.postCommitRuns ≤ p "maxOps"

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ Bounds p x := by
  obtain ⟨hn, hc⟩ := h
  match s, hn with
  | [(_, v1), (_, v2), (_, v3), (_, v4), (_, v5), (_, v6), (_, v7), (_, v8),
     (_, v9), (_, v10), (_, v11)], hn =>
    simp [M, serverReceiptMachine] at hn
    obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := hn
    obtain ⟨t1, ht1, c1⟩ := hc "slotMode" v1 (by simp [lookup])
    obtain ⟨t2, ht2, c2⟩ := hc "slotStatus" v2 (by simp [lookup])
    obtain ⟨t3, ht3, c3⟩ := hc "slotKeyMatch" v3 (by simp [lookup])
    obtain ⟨t4, ht4, c4⟩ := hc "slotOpDigestMatch" v4 (by simp [lookup])
    obtain ⟨t5, ht5, c5⟩ := hc "slotOverwritten" v5 (by simp [lookup])
    obtain ⟨t6, ht6, c6⟩ := hc "phase" v6 (by simp [lookup])
    obtain ⟨t7, ht7, c7⟩ := hc "lastAction" v7 (by simp [lookup])
    obtain ⟨t8, ht8, c8⟩ := hc "otherScopeWrites" v8 (by simp [lookup])
    obtain ⟨t9, ht9, c9⟩ := hc "domainCommitted" v9 (by simp [lookup])
    obtain ⟨t10, ht10, c10⟩ := hc "commitCount" v10 (by simp [lookup])
    obtain ⟨t11, ht11, c11⟩ := hc "postCommitRuns" v11 (by simp [lookup])
    cases (rfl : M.fieldTy "slotMode" = some (.scalar (.enum "slotMode"))).symm.trans ht1
    cases (rfl : M.fieldTy "slotStatus" = some (.scalar (.enum "slotStatus"))).symm.trans ht2
    cases (rfl : M.fieldTy "slotKeyMatch" = some (.scalar .bool)).symm.trans ht3
    cases (rfl : M.fieldTy "slotOpDigestMatch" = some (.scalar .bool)).symm.trans ht4
    cases (rfl : M.fieldTy "slotOverwritten" = some (.scalar .bool)).symm.trans ht5
    cases (rfl : M.fieldTy "phase" = some (.scalar (.enum "phase"))).symm.trans ht6
    cases (rfl : M.fieldTy "lastAction" = some (.scalar (.enum "action"))).symm.trans ht7
    cases (rfl : M.fieldTy "otherScopeWrites" = some (.scalar (.nat "maxOps"))).symm.trans ht8
    cases (rfl : M.fieldTy "domainCommitted" = some (.scalar .bool)).symm.trans ht9
    cases (rfl : M.fieldTy "commitCount" = some (.scalar (.nat "maxOps"))).symm.trans ht10
    cases (rfl : M.fieldTy "postCommitRuns" = some (.scalar (.nat "maxOps"))).symm.trans ht11
    obtain ⟨m1, rfl, hm1⟩ := conforms_enum (rfl : M.enumSize "slotMode" = some 2) c1
    obtain ⟨m2, rfl, hm2⟩ := conforms_enum (rfl : M.enumSize "slotStatus" = some 2) c2
    obtain ⟨b3, rfl⟩ := conforms_bool c3
    obtain ⟨b4, rfl⟩ := conforms_bool c4
    obtain ⟨b5, rfl⟩ := conforms_bool c5
    obtain ⟨m6, rfl, hm6⟩ := conforms_enum (rfl : M.enumSize "phase" = some 3) c6
    obtain ⟨m7, rfl, hm7⟩ := conforms_enum (rfl : M.enumSize "action" = some 9) c7
    obtain ⟨n8, rfl, hn8⟩ := conforms_nat c8
    obtain ⟨b9, rfl⟩ := conforms_bool c9
    obtain ⟨n10, rfl, hn10⟩ := conforms_nat c10
    obtain ⟨n11, rfl, hn11⟩ := conforms_nat c11
    exact ⟨⟨m1, m2, b3, b4, b5, m6, m7, n8, b9, n10, n11⟩, rfl, ⟨hm1, hm2, hm6, hm7, hn8, hn10, hn11⟩⟩

private theorem eval_ite {env : Env} {c t e : Expr} {b : Bool} {v1 v2 : Val}
    (hc : eval env c = some (boolV b)) (ht : eval env t = some v1) (he : eval env e = some v2) :
    eval env (.ite c t e) = some (if b then v1 else v2) := by
  simp only [eval, hc, boolV, Option.bind_some]; cases b <;> simpa using (by first | exact ht | exact he)

private theorem eval_ite_b {env : Env} {c t e : Expr} {b b1 b2 : Bool}
    (hc : eval env c = some (boolV b)) (ht : eval env t = some (boolV b1)) (he : eval env e = some (boolV b2)) :
    eval env (.ite c t e) = some (boolV (if b then b1 else b2)) := by
  rw [eval_ite hc ht he]; cases b <;> rfl

private theorem eval_ite_e {env : Env} {c t e : Expr} {b : Bool} {i1 i2 : Nat}
    (hc : eval env c = some (boolV b)) (ht : eval env t = some (enumV i1)) (he : eval env e = some (enumV i2)) :
    eval env (.ite c t e) = some (enumV (if b then i1 else i2)) := by
  rw [eval_ite hc ht he]; cases b <;> rfl

private theorem eval_ite_n {env : Env} {c t e : Expr} {b : Bool} {n1 n2 : Nat}
    (hc : eval env c = some (boolV b)) (ht : eval env t = some (natV n1)) (he : eval env e = some (natV n2)) :
    eval env (.ite c t e) = some (natV (if b then n1 else n2)) := by
  rw [eval_ite hc ht he]; cases b <;> rfl

private theorem eval_and_b {env : Env} {x y : Expr} {a b : Bool}
    (hx : eval env x = some (boolV a)) (hy : eval env y = some (boolV b)) :
    eval env (andE x y) = some (boolV (a && b)) := by
  simp [andE, eval, hx, hy, boolAnd, boolV]

private theorem eval_or_b {env : Env} {x y : Expr} {a b : Bool}
    (hx : eval env x = some (boolV a)) (hy : eval env y = some (boolV b)) :
    eval env (orE x y) = some (boolV (a || b)) := by
  simp [orE, eval, hx, hy, boolOr, boolV]

private theorem eval_not_b {env : Env} {x : Expr} {a : Bool}
    (hx : eval env x = some (boolV a)) :
    eval env (notE x) = some (boolV (!a)) := by
  simp [notE, eval, hx, boolNot, boolV]

private theorem eval_eq_e {env : Env} {x y : Expr} {i j : Nat}
    (hx : eval env x = some (enumV i)) (hy : eval env y = some (enumV j)) :
    eval env (.cmp .eq x y) = some (boolV (i == j)) := by
  simp only [eval, hx, hy, evalCmp, enumV, Option.bind_some]
  by_cases h : i = j
  · subst h; simp
  · simp [h, beq_eq_false_iff_ne.mpr h]

private theorem eval_ne_e {env : Env} {x y : Expr} {i j : Nat}
    (hx : eval env x = some (enumV i)) (hy : eval env y = some (enumV j)) :
    eval env (.cmp .ne x y) = some (boolV (i != j)) := by
  simp only [eval, hx, hy, evalCmp, enumV, Option.bind_some]
  by_cases h : i = j
  · subst h; simp
  · simp [h, bne_iff_ne.mpr h]

private theorem eval_add_n {env : Env} {x y : Expr} {i j : Nat}
    (hx : eval env x = some (natV i)) (hy : eval env y = some (natV j)) :
    eval env (.add x y) = some (natV (i + j)) := by
  simp [eval, hx, hy, natAdd, natV]

private theorem cond_lt {c : Bool} {a b k : Nat} (ha : a < k) (hb : b < k) :
    (if c then a else b) < k := by cases c <;> assumption

def slotHitFn (x : RS) (mode : Nat) (slotKeyMatch : Bool) : Bool :=
  (x.slotStatus == 1) && ((mode == 0) || slotKeyMatch)

def replacingFn (x : RS) : Bool :=
  (x.slotMode == 1) && ((x.slotStatus == 1) && !x.slotKeyMatch)

def finishCommitsFn (cd : Bool) (ok : Nat) : Bool :=
  cd || (ok != 2)

def nextLookup (x : RS) (mode : Nat) (keyValid slotKeyMatch opDigestMatch : Bool) : RS :=
  let sh := slotHitFn x mode slotKeyMatch
  { x with
    slotMode := if keyValid then mode else x.slotMode
    slotKeyMatch := if !keyValid then x.slotKeyMatch else sh
    slotOpDigestMatch := if !keyValid then x.slotOpDigestMatch else if sh then opDigestMatch else x.slotOpDigestMatch
    phase := if !keyValid then 0 else if sh then 0 else 1
    lastAction := if !keyValid then 1 else if sh then (if opDigestMatch then 4 else 2) else 5 }

def nextGateCheck (x : RS) (checkOk : Bool) : RS :=
  let fresh := checkOk && (x.slotStatus == 0)
  { x with
    slotKeyMatch := if fresh then true else x.slotKeyMatch
    slotOpDigestMatch := if fresh then true else x.slotOpDigestMatch
    postCommitRuns := if checkOk && ((x.slotStatus == 0) && x.domainCommitted) then x.postCommitRuns + 1 else x.postCommitRuns
    phase := if checkOk then 2 else 0
    lastAction := if checkOk then 6 else 3 }

def nextFinish (x : RS) (cd cm : Bool) (ok : Nat) : RS :=
  let fc := finishCommitsFn cd ok
  let cr := replacingFn x && fc
  let willOk := (!cd && (ok == 0)) || (cd && cm)
  { x with
    phase := 0
    lastAction := if cd then (if cm then 4 else 2) else if ok == 2 then 7 else 8
    slotOverwritten := if cr then true else x.slotOverwritten
    slotStatus := if fc then 1 else x.slotStatus
    slotKeyMatch := if cr then true else x.slotKeyMatch
    slotOpDigestMatch := if cd then cm else if cr then true else x.slotOpDigestMatch
    domainCommitted := if cr then willOk else if willOk then true else x.domainCommitted
    commitCount := if cr then (if willOk then 1 else 0) else if willOk && !x.domainCommitted then x.commitCount + 1 else x.commitCount
    postCommitRuns := if cr then 0 else x.postCommitRuns }

private theorem findEvent_lookup : M.findEvent "lookup" = some lookupEvent := rfl
private theorem findEvent_gateCheck : M.findEvent "gateCheck" = some gateCheckEvent := rfl
private theorem findEvent_otherScopeWrite : M.findEvent "otherScopeWrite" = some otherScopeWriteEvent := rfl
private theorem findEvent_finish : M.findEvent "finish" = some finishEvent := rfl
private theorem findEvent_checkObservation : M.findEvent "checkObservation" = some checkObservationEvent := rfl

private theorem enumSize_slotMode : M.enumSize "slotMode" = some 2 := rfl
private theorem enumSize_slotStatus : M.enumSize "slotStatus" = some 2 := rfl
private theorem enumSize_phase : M.enumSize "phase" = some 3 := rfl
private theorem enumSize_outKind : M.enumSize "outKind" = some 3 := rfl
private theorem enumSize_action : M.enumSize "action" = some 9 := rfl

private theorem fieldTy_slotMode : M.fieldTy "slotMode" = some (.scalar (.enum "slotMode")) := rfl
private theorem fieldTy_slotStatus : M.fieldTy "slotStatus" = some (.scalar (.enum "slotStatus")) := rfl
private theorem fieldTy_slotKeyMatch : M.fieldTy "slotKeyMatch" = some (.scalar .bool) := rfl
private theorem fieldTy_slotOpDigestMatch : M.fieldTy "slotOpDigestMatch" = some (.scalar .bool) := rfl
private theorem fieldTy_slotOverwritten : M.fieldTy "slotOverwritten" = some (.scalar .bool) := rfl
private theorem fieldTy_phase : M.fieldTy "phase" = some (.scalar (.enum "phase")) := rfl
private theorem fieldTy_lastAction : M.fieldTy "lastAction" = some (.scalar (.enum "action")) := rfl
private theorem fieldTy_otherScopeWrites : M.fieldTy "otherScopeWrites" = some (.scalar (.nat "maxOps")) := rfl
private theorem fieldTy_domainCommitted : M.fieldTy "domainCommitted" = some (.scalar .bool) := rfl
private theorem fieldTy_commitCount : M.fieldTy "commitCount" = some (.scalar (.nat "maxOps")) := rfl
private theorem fieldTy_postCommitRuns : M.fieldTy "postCommitRuns" = some (.scalar (.nat "maxOps")) := rfl

theorem step_lookup (p : Params) (x : RS) (hb : Bounds p x) (mode : Nat) (kv skm odm : Bool) :
    step M p (enc x) ⟨"lookup", [enumV mode, boolV kv, boolV skm, boolV odm]⟩ =
    if mode < 2 ∧ x.phase = 0 ∧ ((x.slotStatus = 0 ∧ x.slotOverwritten = false) ∨ x.slotMode = mode) then
      some (enc (nextLookup x mode kv skm odm))
    else none := by
  let args : List (String × Val) := [("mode", enumV mode), ("keyValid", boolV kv), ("slotKeyMatch", boolV skm), ("opDigestMatch", boolV odm)]
  let env : Env := ⟨M, p, enc x, args, []⟩
  by_cases hmode : mode < 2
  · have hbind : bindArgs M p lookupEvent.args [enumV mode, boolV kv, boolV skm, boolV odm] = some args := by
      simp [lookupEvent, bindArgs, flag, Ty.conforms, STy.conforms, enumSize_slotMode, enumV, boolV, hmode, args]
    have hg : eval env lookupEvent.guard = some (boolV ((x.phase == 0) && (((x.slotStatus == 0) && !x.slotOverwritten) || (x.slotMode == mode)))) :=
      eval_and_b (eval_eq_e (by rfl) (by rfl)) (eval_or_b (eval_and_b (eval_eq_e (by rfl) (by rfl)) (eval_not_b (by rfl))) (eval_eq_e (by rfl) (by rfl)))
    have hgc : ((x.phase == 0) && (((x.slotStatus == 0) && !x.slotOverwritten) || (x.slotMode == mode))) = true ↔
        (x.phase = 0 ∧ ((x.slotStatus = 0 ∧ x.slotOverwritten = false) ∨ x.slotMode = mode)) := by
      simp [Bool.and_eq_true, Bool.or_eq_true, beq_iff_eq]
    by_cases hcond : x.phase = 0 ∧ ((x.slotStatus = 0 ∧ x.slotOverwritten = false) ∨ x.slotMode = mode)
    · have hgt : eval env lookupEvent.guard = some (boolV true) := by rw [hg, hgc.mpr hcond]
      have hsh : eval env slotHitExpr = some (boolV (slotHitFn x mode skm)) :=
        eval_and_b (eval_eq_e (by rfl) (by rfl)) (eval_or_b (eval_eq_e (by rfl) (by rfl)) (by rfl))
      have e1 : eval env (.ite (a "keyValid") (a "mode") (f "slotMode")) = some (enumV (if kv then mode else x.slotMode)) := eval_ite_e (by rfl) (by rfl) (by rfl)
      have e2a : eval env (.ite slotHitExpr tt ff) = some (boolV (if slotHitFn x mode skm then true else false)) := eval_ite_b hsh (by rfl) (by rfl)
      have e2 : eval env (.ite (notE (a "keyValid")) (f "slotKeyMatch") (.ite slotHitExpr tt ff)) = some (boolV (if !kv then x.slotKeyMatch else slotHitFn x mode skm)) := by
        simpa using eval_ite_b (eval_not_b (by rfl)) (by rfl) e2a
      have e3 : eval env (.ite (notE (a "keyValid")) (f "slotOpDigestMatch") (.ite slotHitExpr (a "opDigestMatch") (f "slotOpDigestMatch"))) =
          some (boolV (if !kv then x.slotOpDigestMatch else if slotHitFn x mode skm then odm else x.slotOpDigestMatch)) :=
        eval_ite_b (eval_not_b (by rfl)) (by rfl) (eval_ite_b hsh (by rfl) (by rfl))
      have e4 : eval env (.ite (notE (a "keyValid")) (phaseLit "idle") (.ite slotHitExpr (phaseLit "idle") (phaseLit "needCheck"))) =
          some (enumV (if !kv then 0 else if slotHitFn x mode skm then 0 else 1)) :=
        eval_ite_e (eval_not_b (by rfl)) (by rfl) (eval_ite_e hsh (by rfl) (by rfl))
      have e5 : eval env (.ite (notE (a "keyValid")) (actLit "refuseInvalidKey")
          (.ite slotHitExpr (.ite (a "opDigestMatch") (actLit "replay") (actLit "refuseMismatch")) (actLit "checkGate"))) =
          some (enumV (if !kv then 1 else if slotHitFn x mode skm then (if odm then 4 else 2) else 5)) :=
        eval_ite_e (eval_not_b (by rfl)) (by rfl) (eval_ite_e hsh (eval_ite_e (by rfl) (by rfl) (by rfl)) (by rfl))
      have hm1 : (if kv then mode else x.slotMode) < 2 := cond_lt hmode hb.mode
      have hp1 : (if !kv then 0 else if slotHitFn x mode skm then 0 else 1) < 3 := cond_lt (by decide) (cond_lt (by decide) (by decide))
      have ha1 : (if !kv then 1 else if slotHitFn x mode skm then (if odm then 4 else 2) else 5) < 9 :=
        cond_lt (by decide) (cond_lt (cond_lt (by decide) (by decide)) (by decide))
      have hm : env.m = M := rfl; have hp : env.params = p := rfl
      rw [ite_eq_left_iff.mpr (fun h => absurd ⟨hmode, hcond⟩ h), step, findEvent_lookup, Option.bind_some, hbind, Option.bind_some]
      change (eval env lookupEvent.guard).bind (fun g => if g = boolV true then (evalAssigns env lookupEvent.assigns).map (applyUpdates (enc x)) else none) = _
      rw [hgt, Option.bind_some, ite_eq_left_iff.mpr (fun h => absurd rfl h)]
      simp only [lookupEvent, evalAssigns, e1, e2, e3, e4, e5, hm, hp, Option.bind_some, Option.map_some,
        fieldTy_slotMode, fieldTy_slotKeyMatch, fieldTy_slotOpDigestMatch, fieldTy_phase, fieldTy_lastAction,
        Ty.conforms, STy.conforms, enumSize_slotMode, enumSize_phase, enumSize_action,
        enumV, boolV, hm1, hp1, ha1, decide_true, ↓reduceIte, applyUpdates, enc, nextLookup, lookup]
      rfl
    · have hgf : eval env lookupEvent.guard = some (boolV false) := by
        rw [hg]; cases hb' : ((x.phase == 0) && (((x.slotStatus == 0) && !x.slotOverwritten) || (x.slotMode == mode)))
        · rfl
        · exact absurd (hgc.mp hb') hcond
      rw [ite_eq_right_iff.mpr (fun h => absurd h.2 hcond), step, findEvent_lookup, Option.bind_some, hbind, Option.bind_some]
      change (eval env lookupEvent.guard).bind _ = _; rw [hgf]; rfl
  · rw [ite_eq_right_iff.mpr (fun h => absurd h.1 hmode)]
    simp [step, findEvent_lookup, lookupEvent, bindArgs, Ty.conforms, STy.conforms, enumSize_slotMode, enumV, hmode]

theorem step_gateCheck (p : Params) (x : RS) (hb : Bounds p x) (ck : Bool) :
    step M p (enc x) ⟨"gateCheck", [boolV ck]⟩ =
    if x.phase = 1 ∧
        ((ck && ((x.slotStatus == 0) && x.domainCommitted)) = true → x.postCommitRuns + 1 ≤ p "maxOps") then
      some (enc (nextGateCheck x ck))
    else none := by
  let args : List (String × Val) := [("checkOk", boolV ck)]
  let env : Env := ⟨M, p, enc x, args, []⟩
  have hbind : bindArgs M p gateCheckEvent.args [boolV ck] = some args := by
    simp [gateCheckEvent, bindArgs, flag, Ty.conforms, STy.conforms, boolV, args]
  have hg : eval env gateCheckEvent.guard = some (boolV (x.phase == 1)) := eval_eq_e (by rfl) (by rfl)
  by_cases hp1 : x.phase = 1
  · have hgt : eval env gateCheckEvent.guard = some (boolV true) := by rw [hg, hp1]; rfl
    have hfr : eval env (andE (a "checkOk") (statusIs "none")) = some (boolV (ck && (x.slotStatus == 0))) :=
      eval_and_b (by rfl) (eval_eq_e (by rfl) (by rfl))
    have e1 : eval env (.ite (andE (a "checkOk") (statusIs "none")) tt (f "slotKeyMatch")) =
        some (boolV (if ck && (x.slotStatus == 0) then true else x.slotKeyMatch)) := eval_ite_b hfr (by rfl) (by rfl)
    have e2 : eval env (.ite (andE (a "checkOk") (statusIs "none")) tt (f "slotOpDigestMatch")) =
        some (boolV (if ck && (x.slotStatus == 0) then true else x.slotOpDigestMatch)) := eval_ite_b hfr (by rfl) (by rfl)
    have e3 : eval env (.ite (andE (a "checkOk") (andE (statusIs "none") (f "domainCommitted"))) (incNat "postCommitRuns") (f "postCommitRuns")) =
        some (natV (if ck && ((x.slotStatus == 0) && x.domainCommitted) then x.postCommitRuns + 1 else x.postCommitRuns)) :=
      eval_ite_n (eval_and_b (by rfl) (eval_and_b (eval_eq_e (by rfl) (by rfl)) (by rfl))) (eval_add_n (by rfl) (by rfl)) (by rfl)
    have e4 : eval env (.ite (a "checkOk") (phaseLit "running") (phaseLit "idle")) = some (enumV (if ck then 2 else 0)) := eval_ite_e (by rfl) (by rfl) (by rfl)
    have e5 : eval env (.ite (a "checkOk") (actLit "runDomain") (actLit "refuseCheck")) = some (enumV (if ck then 6 else 3)) := eval_ite_e (by rfl) (by rfl) (by rfl)
    have hp2 : (if ck then 2 else 0) < 3 := cond_lt (by decide) (by decide)
    have ha2 : (if ck then 6 else 3) < 9 := cond_lt (by decide) (by decide)
    have hstep_eq : step M p (enc x) ⟨"gateCheck", [boolV ck]⟩ =
        if (if ck && ((x.slotStatus == 0) && x.domainCommitted) then x.postCommitRuns + 1 else x.postCommitRuns) ≤ p "maxOps" then
          some (enc (nextGateCheck x ck))
        else none := by
      have hm : env.m = M := rfl; have hp : env.params = p := rfl
      rw [step, findEvent_gateCheck, Option.bind_some, hbind, Option.bind_some]
      change (eval env gateCheckEvent.guard).bind (fun g => if g = boolV true then (evalAssigns env gateCheckEvent.assigns).map (applyUpdates (enc x)) else none) = _
      rw [hgt, Option.bind_some, ite_eq_left_iff.mpr (fun h => absurd rfl h)]
      simp only [gateCheckEvent, evalAssigns, e1, e2, e3, e4, e5, hm, hp, Option.bind_some, Option.map_some,
        fieldTy_slotKeyMatch, fieldTy_slotOpDigestMatch, fieldTy_postCommitRuns, fieldTy_phase, fieldTy_lastAction,
        Ty.conforms, STy.conforms, enumSize_phase, enumSize_action,
        enumV, boolV, natV, hp2, ha2, decide_true, ↓reduceIte]
      simp [applyUpdates, enc, nextGateCheck, lookup, enumV, boolV, natV]
    rw [hstep_eq]
    cases hcd : (ck && ((x.slotStatus == 0) && x.domainCommitted)) <;> simp [hp1, hb.postRuns]
  · have hgf : eval env gateCheckEvent.guard = some (boolV false) := by rw [hg, beq_eq_false_iff_ne.mpr hp1]
    rw [ite_eq_right_iff.mpr (fun h => absurd h.1 hp1), step, findEvent_gateCheck, Option.bind_some, hbind, Option.bind_some]
    change (eval env gateCheckEvent.guard).bind _ = _; rw [hgf]; rfl

theorem step_otherScopeWrite (p : Params) (x : RS) :
    step M p (enc x) ⟨"otherScopeWrite", []⟩ =
    if x.otherScopeWrites + 1 ≤ p "maxOps" then
      some (enc { x with otherScopeWrites := x.otherScopeWrites + 1 })
    else none := by
  by_cases ho : x.otherScopeWrites + 1 ≤ p "maxOps" <;>
    simp [step, findEvent_otherScopeWrite, otherScopeWriteEvent, bindArgs, tt, incNat, f, eval, lookup,
      natAdd, evalAssigns, applyUpdates, Ty.conforms, STy.conforms, fieldTy_otherScopeWrites,
      enc, natV, boolV, ho]

theorem step_finish (p : Params) (x : RS) (hb : Bounds p x) (cd cm : Bool) (ok : Nat) :
    step M p (enc x) ⟨"finish", [boolV cd, boolV cm, enumV ok]⟩ =
    if ok < 3 ∧ x.phase = 2 ∧
        (let cr := replacingFn x && finishCommitsFn cd ok
         let willOk := (!cd && (ok == 0)) || (cd && cm)
         (if cr then (if willOk then 1 else 0)
          else if willOk && !x.domainCommitted then x.commitCount + 1 else x.commitCount) ≤ p "maxOps") then
      some (enc (nextFinish x cd cm ok))
    else none := by
  let args : List (String × Val) := [("committedDone", boolV cd), ("committedMatch", boolV cm), ("outKind", enumV ok)]
  let env : Env := ⟨M, p, enc x, args, []⟩
  by_cases hok : ok < 3
  · have hbind : bindArgs M p finishEvent.args [boolV cd, boolV cm, enumV ok] = some args := by
      simp [finishEvent, bindArgs, flag, Ty.conforms, STy.conforms, enumSize_outKind, enumV, boolV, hok, args]
    have hg : eval env finishEvent.guard = some (boolV (x.phase == 2)) := eval_eq_e (by rfl) (by rfl)
    by_cases hp2 : x.phase = 2
    · have hgt : eval env finishEvent.guard = some (boolV true) := by rw [hg, hp2]; rfl
      let fc := finishCommitsFn cd ok
      let cr := replacingFn x && fc
      let willOk := (!cd && (ok == 0)) || (cd && cm)
      have hfc : eval env finishCommitsExpr = some (boolV fc) := eval_or_b (by rfl) (eval_ne_e (by rfl) (by rfl))
      have hrep : eval env replacingExpr = some (boolV (replacingFn x)) :=
        eval_and_b (eval_eq_e (by rfl) (by rfl)) (eval_and_b (eval_eq_e (by rfl) (by rfl)) (eval_not_b (by rfl)))
      have hcr : eval env commitReplaceExpr = some (boolV cr) := eval_and_b hrep hfc
      have hwo : eval env finishWillOkExpr = some (boolV willOk) :=
        eval_or_b (eval_and_b (eval_not_b (by rfl)) (eval_eq_e (by rfl) (by rfl))) (eval_and_b (by rfl) (by rfl))
      have e1 : eval env (phaseLit "idle") = some (enumV 0) := rfl
      have e2 : eval env (.ite (a "committedDone") (.ite (a "committedMatch") (actLit "replay") (actLit "refuseMismatch"))
          (.ite (outIs "transient") (actLit "dropTransient") (actLit "commitDone"))) =
          some (enumV (if cd then (if cm then 4 else 2) else if ok == 2 then 7 else 8)) :=
        eval_ite_e (by rfl) (eval_ite_e (by rfl) (by rfl) (by rfl)) (eval_ite_e (eval_eq_e (by rfl) (by rfl)) (by rfl) (by rfl))
      have e3 : eval env (.ite commitReplaceExpr tt (f "slotOverwritten")) = some (boolV (if cr then true else x.slotOverwritten)) := eval_ite_b hcr (by rfl) (by rfl)
      have e4 : eval env (.ite finishCommitsExpr (.enumLit "slotStatus" "done") (f "slotStatus")) = some (enumV (if fc then 1 else x.slotStatus)) := eval_ite_e hfc (by rfl) (by rfl)
      have e5 : eval env (.ite commitReplaceExpr tt (f "slotKeyMatch")) = some (boolV (if cr then true else x.slotKeyMatch)) := eval_ite_b hcr (by rfl) (by rfl)
      have e6 : eval env (.ite (a "committedDone") (a "committedMatch") (.ite commitReplaceExpr tt (f "slotOpDigestMatch"))) =
          some (boolV (if cd then cm else if cr then true else x.slotOpDigestMatch)) :=
        eval_ite_b (by rfl) (by rfl) (eval_ite_b hcr (by rfl) (by rfl))
      have e7 : eval env (.ite commitReplaceExpr finishWillOkExpr (.ite finishWillOkExpr tt (f "domainCommitted"))) =
          some (boolV (if cr then willOk else if willOk then true else x.domainCommitted)) :=
        eval_ite_b hcr hwo (eval_ite_b hwo (by rfl) (by rfl))
      have e8 : eval env (.ite commitReplaceExpr (.ite finishWillOkExpr (.natLit 1) (.natLit 0))
          (.ite (andE finishWillOkExpr (notE (f "domainCommitted"))) (incNat "commitCount") (f "commitCount"))) =
          some (natV (if cr then (if willOk then 1 else 0) else if willOk && !x.domainCommitted then x.commitCount + 1 else x.commitCount)) :=
        eval_ite_n hcr (eval_ite_n hwo (by rfl) (by rfl)) (eval_ite_n (eval_and_b hwo (eval_not_b (by rfl))) (eval_add_n (by rfl) (by rfl)) (by rfl))
      have e9 : eval env (.ite commitReplaceExpr (.natLit 0) (f "postCommitRuns")) = some (natV (if cr then 0 else x.postCommitRuns)) := eval_ite_n hcr (by rfl) (by rfl)
      have ha1 : (if cd then (if cm then 4 else 2) else if ok == 2 then 7 else 8) < 9 :=
        cond_lt (cond_lt (by decide) (by decide)) (cond_lt (by decide) (by decide))
      have hs1 : (if fc then 1 else x.slotStatus) < 2 := cond_lt (by decide) hb.status
      have hpr1 : (if cr then 0 else x.postCommitRuns) ≤ p "maxOps" := by cases cr <;> simp [hb.postRuns]
      have hm : env.m = M := rfl; have hp : env.params = p := rfl
      rw [step, findEvent_finish, Option.bind_some, hbind, Option.bind_some]
      change (eval env finishEvent.guard).bind (fun g => if g = boolV true then (evalAssigns env finishEvent.assigns).map (applyUpdates (enc x)) else none) = _
      rw [hgt, Option.bind_some, ite_eq_left_iff.mpr (fun h => absurd rfl h)]
      simp only [finishEvent, evalAssigns, e1, e2, e3, e4, e5, e6, e7, e8, e9, hm, hp, Option.bind_some, Option.map_some,
        fieldTy_phase, fieldTy_lastAction, fieldTy_slotOverwritten, fieldTy_slotStatus, fieldTy_slotKeyMatch,
        fieldTy_slotOpDigestMatch, fieldTy_domainCommitted, fieldTy_commitCount, fieldTy_postCommitRuns,
        Ty.conforms, STy.conforms, enumSize_phase, enumSize_action, enumSize_slotStatus,
        enumV, boolV, natV, ha1, hs1, hpr1, decide_true, ↓reduceIte]
      simp [hok, hp2, applyUpdates, enc, nextFinish, fc, cr, willOk, lookup, enumV, boolV, natV]
    · have hgf : eval env finishEvent.guard = some (boolV false) := by rw [hg, beq_eq_false_iff_ne.mpr hp2]
      rw [ite_eq_right_iff.mpr (fun h => absurd h.2.1 hp2), step, findEvent_finish, Option.bind_some, hbind, Option.bind_some]
      change (eval env finishEvent.guard).bind _ = _; rw [hgf]; rfl
  · rw [ite_eq_right_iff.mpr (fun h => absurd h.1 hok)]
    simp [step, findEvent_finish, finishEvent, bindArgs, flag, Ty.conforms, STy.conforms, enumSize_outKind, enumV, boolV, hok]

theorem step_checkObservation (p : Params) (x : RS) (sv ro rto sc : Bool) :
    step M p (enc x) ⟨"checkObservation", [boolV sv, boolV ro, boolV rto, boolV sc]⟩ =
    if sv = true ∧ ro = true ∧ rto = true ∧ sc = true then some (enc x) else none := by
  cases sv <;> cases ro <;> cases rto <;> cases sc <;> rfl

private theorem accepted_cases {p : Params} {s s' : State} {e : Event}
    (h : step M p s e = some s') :
    (∃ mode kv skm odm, e = ⟨"lookup", [enumV mode, boolV kv, boolV skm, boolV odm]⟩) ∨
    (∃ ck, e = ⟨"gateCheck", [boolV ck]⟩) ∨
    (e = ⟨"otherScopeWrite", []⟩) ∨
    (∃ cd cm ok, e = ⟨"finish", [boolV cd, boolV cm, enumV ok]⟩) ∨
    (∃ sv ro rto sc, e = ⟨"checkObservation", [boolV sv, boolV ro, boolV rto, boolV sc]⟩) := by
  obtain ⟨ev, args, hev, hname, hargs⟩ := accepted_event h
  cases e with | mk en ea =>
  simp only at hname; subst hname
  have hevs : ev = lookupEvent ∨ ev = gateCheckEvent ∨ ev = otherScopeWriteEvent ∨
      ev = finishEvent ∨ ev = checkObservationEvent := by
    simpa [M, serverReceiptMachine] using hev
  rcases hevs with rfl | rfl | rfl | rfl | rfl
  · obtain ⟨v1, vs1, _, rfl, c1, h1, -⟩ := bindArgs_cons hargs
    obtain ⟨v2, vs2, _, rfl, c2, h2, -⟩ := bindArgs_cons h1
    obtain ⟨v3, vs3, _, rfl, c3, h3, -⟩ := bindArgs_cons h2
    obtain ⟨v4, vs4, _, rfl, c4, h4, -⟩ := bindArgs_cons h3
    obtain ⟨rfl, -⟩ := bindArgs_nil h4
    obtain ⟨m, rfl, -⟩ := conforms_enum enumSize_slotMode c1
    obtain ⟨kv, rfl⟩ := conforms_bool c2
    obtain ⟨skm, rfl⟩ := conforms_bool c3
    obtain ⟨odm, rfl⟩ := conforms_bool c4
    exact .inl ⟨m, kv, skm, odm, rfl⟩
  · obtain ⟨ck, rfl⟩ := args_b hargs
    exact .inr (.inl ⟨ck, rfl⟩)
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    exact .inr (.inr (.inl rfl))
  · obtain ⟨v1, vs1, _, rfl, c1, h1, -⟩ := bindArgs_cons hargs
    obtain ⟨v2, vs2, _, rfl, c2, h2, -⟩ := bindArgs_cons h1
    obtain ⟨v3, vs3, _, rfl, c3, h3, -⟩ := bindArgs_cons h2
    obtain ⟨rfl, -⟩ := bindArgs_nil h3
    obtain ⟨cd, rfl⟩ := conforms_bool c1
    obtain ⟨cm, rfl⟩ := conforms_bool c2
    obtain ⟨ok, rfl, -⟩ := conforms_enum enumSize_outKind c3
    exact .inr (.inr (.inr (.inl ⟨cd, cm, ok, rfl⟩)))
  · obtain ⟨bs, rfl, hlen⟩ := args_bools (by intro d hd; simp [checkObservationEvent, flag] at hd; rcases hd with rfl | rfl | rfl | rfl <;> rfl) hargs
    match bs, hlen with
    | [b1, b2, b3, b4], _ => exact .inr (.inr (.inr (.inr ⟨b1, b2, b3, b4, rfl⟩)))

structure Props (x : RS) : Prop where
  scopedNeverOverwritten : x.slotMode = 0 → x.slotOverwritten = false
  emptyUncommitted : x.slotStatus = 0 → x.domainCommitted = false
  inFlightConsistent : x.phase ≠ 0 → x.slotStatus = 0 ∨ (x.slotMode = 1 ∧ x.slotKeyMatch = false)
  currentKeyCount : x.commitCount = (if x.domainCommitted then 1 else 0) ∧ x.postCommitRuns = 0

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ x, s = enc x → Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun x hx => ?_⟩
  cases enc_inj (hx.symm.trans (initial_eq_enc p))
  exact ⟨by simp [initRS], by simp [initRS], by simp [initRS], by simp [initRS]⟩

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hb⟩ := shape hc
  have P := hp x rfl
  intro y hy
  rcases accepted_cases h with
    ⟨mode, kv, skm, odm, rfl⟩ | ⟨ck, rfl⟩ | rfl | ⟨cd, cm, ok, rfl⟩ | ⟨sv, ro, rto, sc, rfl⟩
  · rw [step_lookup p x hb] at h; split at h
    · rename_i hg; cases h; cases enc_inj hy
      rcases hg with ⟨hm2, _, hmode⟩
      cases kv
      · simp only [nextLookup, Bool.false_eq_true, ↓reduceIte, Bool.not_false]
        exact ⟨P.scopedNeverOverwritten, P.emptyUncommitted, by simp, P.currentKeyCount⟩
      · refine ⟨fun hm0 => ?_, P.emptyUncommitted, fun hne => ?_, P.currentKeyCount⟩
        · simp only [nextLookup, ↓reduceIte] at hm0
          rcases hmode with ⟨_, hsow⟩ | hme
          · exact hsow
          · rw [← hme] at hm0; exact P.scopedNeverOverwritten hm0
        · simp only [nextLookup, ↓reduceIte, Bool.not_true] at hne ⊢
          cases hsh : slotHitFn x mode skm
          · simp only [slotHitFn, Bool.and_eq_false_iff, Bool.or_eq_false_iff, beq_eq_false_iff_ne] at hsh
            have hs := hb.status
            rcases hsh with hsne | ⟨hmne, _⟩
            · exact .inl (by omega)
            · exact .inr ⟨by omega, rfl⟩
          · simp [hsh] at hne
    · cases h
  · rw [step_gateCheck p x hb] at h; split at h
    · rename_i hg; cases h; cases enc_inj hy
      cases ck
      · simp only [nextGateCheck, Bool.false_and, Bool.false_eq_true, ↓reduceIte]
        exact ⟨P.scopedNeverOverwritten, P.emptyUncommitted, by simp, P.currentKeyCount⟩
      · have hs := hb.status
        rcases (by omega : x.slotStatus = 0 ∨ x.slotStatus = 1) with hs0 | hs1
        · have hdc := P.emptyUncommitted hs0
          simp only [nextGateCheck, hs0, beq_self_eq_true, hdc, Bool.and_true, Bool.and_false, ↓reduceIte]
          exact ⟨P.scopedNeverOverwritten, fun _ => rfl, fun _ => .inl rfl, by simpa [hdc] using P.currentKeyCount⟩
        · have hlive : x.slotMode = 1 ∧ x.slotKeyMatch = false := by
            rcases P.inFlightConsistent (by omega : x.phase ≠ 0) with h0 | h1
            · omega
            · exact h1
          simp only [nextGateCheck, hs1, Nat.reduceBEq, Bool.false_and, Bool.and_false, Bool.false_eq_true, ↓reduceIte]
          exact ⟨P.scopedNeverOverwritten, fun h => by simp at h, fun _ => .inr hlive, P.currentKeyCount⟩
    · cases h
  · rw [step_otherScopeWrite] at h; split at h
    · cases h; cases enc_inj hy; exact ⟨P.scopedNeverOverwritten, P.emptyUncommitted, P.inFlightConsistent, P.currentKeyCount⟩
    · cases h
  · rw [step_finish p x hb] at h; split at h
    · rename_i hg; cases h; cases enc_inj hy
      have hs := hb.status
      obtain ⟨hcc, hpr⟩ := P.currentKeyCount
      rcases (by omega : x.slotStatus = 0 ∨ x.slotStatus = 1) with hs0 | hs1
      · have hdc := P.emptyUncommitted hs0
        simp only [hdc, Bool.false_eq_true, ↓reduceIte] at hcc
        have hrep : replacingFn x = false := by simp [replacingFn, hs0]
        refine ⟨by simpa [nextFinish, hrep] using P.scopedNeverOverwritten, fun hs' => ?_, by simp [nextFinish], ?_⟩
        · simp only [nextFinish, hrep, Bool.false_and, Bool.false_eq_true, ↓reduceIte] at hs' ⊢
          cases hfc : finishCommitsFn cd ok
          · simp only [finishCommitsFn, Bool.or_eq_false_iff, bne_eq_false_iff_eq] at hfc
            simp [hfc.1, hfc.2, hdc]
          · simp [hfc] at hs'
        · simp only [nextFinish, hrep, Bool.false_and, Bool.false_eq_true, ↓reduceIte, hdc, hcc, hpr, Bool.not_false, Bool.and_true]
          cases ((!cd && (ok == 0)) || (cd && cm)) <;> simp
      · have hlive : x.slotMode = 1 ∧ x.slotKeyMatch = false := by
          rcases P.inFlightConsistent (by omega : x.phase ≠ 0) with h0 | h1
          · omega
          · exact h1
        have hrep : replacingFn x = true := by simp [replacingFn, hlive.1, hs1, hlive.2]
        cases hfc : finishCommitsFn cd ok
        · have hne : cd = false ∧ ok = 2 := by
            simpa [finishCommitsFn, Bool.or_eq_false_iff, bne_eq_false_iff_eq] using hfc
          refine ⟨by simp [nextFinish, hlive.1], by simp [nextFinish, hfc, hs1], by simp [nextFinish], ?_⟩
          simp only [nextFinish, hrep, hne.1, hne.2, Bool.and_false, Bool.false_eq_true, ↓reduceIte,
            Nat.reduceBEq, Bool.false_or]
          exact ⟨hcc, hpr⟩
        · refine ⟨by simp [nextFinish, hlive.1], by simp [nextFinish, hfc], by simp [nextFinish], ?_⟩
          simp only [nextFinish, hrep, hfc, Bool.and_true, ↓reduceIte]
          cases ((!cd && (ok == 0)) || (cd && cm)) <;> simp
    · cases h
  · rw [step_checkObservation] at h; split at h
    · cases h; cases enc_inj hy; exact P
    · cases h

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

theorem no_double_domain_effect {p : Params} {x : RS} (hr : Reachable M p (enc x)) :
    (x.slotMode = 0 → x.slotOverwritten = false) ∧ x.commitCount ≤ 1 ∧ x.postCommitRuns = 0 := by
  have P := (reachable_inv hr).2 x rfl
  obtain ⟨hcc, hpr⟩ := P.currentKeyCount
  refine ⟨P.scopedNeverOverwritten, ?_, hpr⟩
  cases hdc : x.domainCommitted <;> simp [hdc] at hcc <;> omega

theorem scoped_no_double_domain_effect {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hscoped : x.slotMode = 0) :
    x.slotOverwritten = false ∧ x.commitCount ≤ 1 ∧ x.postCommitRuns = 0 := by
  obtain ⟨h1, h2, h3⟩ := no_double_domain_effect hr
  exact ⟨h1 hscoped, h2, h3⟩

theorem scope_isolation_and_non_preemption {p : Params} {x : RS} (hb : Bounds p x) :
    (x.otherScopeWrites + 1 ≤ p "maxOps" →
      step M p (enc x) ⟨"otherScopeWrite", []⟩ =
        some (enc { x with otherScopeWrites := x.otherScopeWrites + 1 })) ∧
    (x.phase = 1 →
      ∃ y, step M p (enc x) ⟨"gateCheck", [boolV false]⟩ = some (enc y) ∧
        y.phase = 0 ∧ y.lastAction = 3 ∧ y.slotStatus = x.slotStatus ∧ y.slotOverwritten = x.slotOverwritten) := by
  constructor
  · intro ho; rw [step_otherScopeWrite, ite_eq_left_iff.mpr (fun h => absurd ho h)]
  · intro hp
    refine ⟨nextGateCheck x false, ?_, by simp [nextGateCheck]⟩
    rw [step_gateCheck p x hb, ite_eq_left_iff.mpr (fun h => absurd ⟨hp, by simp⟩ h)]

theorem lookup_invalid_key_refused {p : Params} {x : RS} (hb : Bounds p x)
    (mode : Nat) (hm : mode < 2) (skm odm : Bool)
    (hp : x.phase = 0) (hmode : (x.slotStatus = 0 ∧ x.slotOverwritten = false) ∨ x.slotMode = mode) :
    ∃ y, step M p (enc x) ⟨"lookup", [enumV mode, boolV false, boolV skm, boolV odm]⟩ = some (enc y) ∧
      y.phase = 0 ∧ y.lastAction = 1 ∧ y.slotStatus = x.slotStatus ∧ y.slotMode = x.slotMode := by
  refine ⟨nextLookup x mode false skm odm, ?_, by simp [nextLookup]⟩
  rw [step_lookup p x hb, ite_eq_left_iff.mpr (fun h => absurd ⟨hm, hp, hmode⟩ h)]

theorem done_replay_and_mismatch_spec {p : Params} {x : RS} (hb : Bounds p x)
    (mode : Nat) (hm : mode < 2) (skm odm : Bool)
    (hp : x.phase = 0) (hs : x.slotStatus = 1) (hmode : x.slotMode = mode)
    (hkey : mode = 0 ∨ skm = true) :
    ∃ y, step M p (enc x) ⟨"lookup", [enumV mode, boolV true, boolV skm, boolV odm]⟩ = some (enc y) ∧
      y.phase = 0 ∧ y.slotStatus = 1 ∧ y.lastAction = (if odm then 4 else 2) := by
  refine ⟨nextLookup x mode true skm odm, ?_, ?_⟩
  · rw [step_lookup p x hb, ite_eq_left_iff.mpr (fun h => absurd ⟨hm, hp, .inr hmode⟩ h)]
  · have hsh : slotHitFn x mode skm = true := by rcases hkey with rfl | rfl <;> simp [slotHitFn, hs]
    simp [nextLookup, hsh, hs]

theorem committed_receipt_precedence {p : Params} {x : RS} (hb : Bounds p x)
    (hp : x.phase = 2) (cm : Bool) (outKind : Nat) (ho : outKind < 3)
    (hroom : cm = true →
      (if replacingFn x then 1
       else if x.domainCommitted then x.commitCount
       else x.commitCount + 1) ≤ p "maxOps") :
    ∃ y, step M p (enc x) ⟨"finish", [boolV true, boolV cm, enumV outKind]⟩ = some (enc y) ∧
      y.phase = 0 ∧ y.slotStatus = 1 ∧ y.lastAction = (if cm then 4 else 2) := by
  refine ⟨nextFinish x true cm outKind, ?_, by simp [nextFinish, finishCommitsFn]⟩
  rw [step_finish p x hb]
  have hle : (if replacingFn x && finishCommitsFn true outKind then (if (!true && (outKind == 0)) || (true && cm) then 1 else 0)
      else if ((!true && (outKind == 0)) || (true && cm)) && !x.domainCommitted then x.commitCount + 1 else x.commitCount) ≤ p "maxOps" := by
    cases cm
    · cases hrep : replacingFn x <;> simp [finishCommitsFn, hb.commits]
    · have hr := hroom rfl
      cases hrep : replacingFn x <;> cases hdc : x.domainCommitted <;>
        simp [finishCommitsFn, hrep, hdc] at hr ⊢ <;> exact hr
  rw [ite_eq_left_iff.mpr (fun h => absurd ⟨ho, hp, hle⟩ h)]

theorem transient_error_non_poisoning {p : Params} {x : RS} (hb : Bounds p x)
    (hp : x.phase = 2) (cm : Bool) :
    ∃ y, step M p (enc x) ⟨"finish", [boolV false, boolV cm, enumV 2]⟩ = some (enc y) ∧
      y.phase = 0 ∧ y.lastAction = 7 ∧ y.slotStatus = x.slotStatus ∧
      y.slotOverwritten = x.slotOverwritten ∧ y.domainCommitted = x.domainCommitted := by
  refine ⟨nextFinish x false cm 2, ?_, by simp [nextFinish, finishCommitsFn]⟩
  rw [step_finish p x hb]
  rw [ite_eq_left_iff.mpr (fun h => absurd ⟨by decide, hp, by simp [finishCommitsFn, hb.commits]⟩ h)]

theorem live_slot_transient_preserves_prior_key {p : Params} {x : RS} (hb : Bounds p x)
    (hp : x.phase = 0) (hm : x.slotMode = 1) (hs : x.slotStatus = 1) :
    ∃ s1 s2 s3 s4,
      step M p (enc x) ⟨"lookup", [enumV 1, boolV true, boolV false, boolV true]⟩ = some (enc s1) ∧
      step M p (enc s1) ⟨"gateCheck", [boolV true]⟩ = some (enc s2) ∧
      step M p (enc s2) ⟨"finish", [boolV false, boolV false, enumV 2]⟩ = some (enc s3) ∧
      step M p (enc s3) ⟨"lookup", [enumV 1, boolV true, boolV true, boolV true]⟩ = some (enc s4) ∧
      s3.slotStatus = 1 ∧ s3.slotOverwritten = x.slotOverwritten ∧ s3.domainCommitted = x.domainCommitted ∧
      s4.phase = 0 ∧ s4.lastAction = 4 ∧ s4.slotStatus = 1 := by
  let s1 := nextLookup x 1 true false true
  let s2 := nextGateCheck s1 true
  let s3 := nextFinish s2 false false 2
  let s4 := nextLookup s3 1 true true true
  have hb1 : Bounds p s1 := ⟨by simp [s1, nextLookup], hb.status, by simp [s1, nextLookup, slotHitFn, hs], by simp [s1, nextLookup, slotHitFn, hs], hb.other, hb.commits, hb.postRuns⟩
  have hb2 : Bounds p s2 := ⟨by simp [s2, nextGateCheck, s1, nextLookup], hb.status, by simp [s2, nextGateCheck], by simp [s2, nextGateCheck], hb.other, hb.commits, by simp [s2, nextGateCheck, s1, nextLookup, hs, hb.postRuns]⟩
  have hb3 : Bounds p s3 := ⟨by simp [s3, nextFinish, s2, nextGateCheck, s1, nextLookup], by simp [s3, nextFinish, finishCommitsFn, s2, nextGateCheck, s1, nextLookup, hs], by simp [s3, nextFinish], by simp [s3, nextFinish], hb.other, by simp [s3, nextFinish, finishCommitsFn, s2, nextGateCheck, s1, nextLookup, hb.commits], by simp [s3, nextFinish, finishCommitsFn, s2, nextGateCheck, s1, nextLookup, hs, hb.postRuns]⟩
  refine ⟨s1, s2, s3, s4, ?_, ?_, ?_, ?_, ?_⟩
  · rw [step_lookup p x hb, ite_eq_left_iff.mpr (fun h => absurd ⟨by decide, hp, .inr hm⟩ h)]
  · rw [step_gateCheck p s1 hb1, ite_eq_left_iff.mpr (fun h => absurd ⟨by simp [s1, nextLookup, slotHitFn, hs], by simp [s1, nextLookup, hs]⟩ h)]
  · rw [step_finish p s2 hb2, ite_eq_left_iff.mpr (fun h => absurd ⟨by decide, by simp [s2, nextGateCheck], by simp [finishCommitsFn, s2, nextGateCheck, s1, nextLookup, hb.commits]⟩ h)]
  · rw [step_lookup p s3 hb3, ite_eq_left_iff.mpr (fun h => absurd ⟨by decide, by simp [s3, nextFinish], .inr (by simp [s3, nextFinish, s2, nextGateCheck, s1, nextLookup])⟩ h)]
  · simp [s4, s3, s2, s1, nextLookup, nextGateCheck, nextFinish, finishCommitsFn, slotHitFn, hs]

theorem live_slot_commit_replaces_and_resets {p : Params} {x : RS} (hb : Bounds p x) (h1 : 1 ≤ p "maxOps")
    (hp : x.phase = 2) (hm : x.slotMode = 1) (hs : x.slotStatus = 1) (hkm : x.slotKeyMatch = false) :
    ∃ y, step M p (enc x) ⟨"finish", [boolV false, boolV false, enumV 0]⟩ = some (enc y) ∧
      y.phase = 0 ∧ y.lastAction = 8 ∧ y.slotOverwritten = true ∧ y.slotStatus = 1 ∧
      y.slotKeyMatch = true ∧ y.domainCommitted = true ∧ y.commitCount = 1 ∧ y.postCommitRuns = 0 := by
  refine ⟨nextFinish x false false 0, ?_, by simp [nextFinish, replacingFn, finishCommitsFn, hm, hs, hkm]⟩
  rw [step_finish p x hb, ite_eq_left_iff.mpr (fun h => absurd ⟨by decide, hp, by simp [replacingFn, finishCommitsFn, hm, hs, hkm, h1]⟩ h)]

theorem observation_guard_spec (p : Params) (x : RS) (sv ro rto sc : Bool) :
    (step M p (enc x) ⟨"checkObservation", [boolV sv, boolV ro, boolV rto, boolV sc]⟩).isSome ↔
      (sv = true ∧ ro = true ∧ rto = true ∧ sc = true) := by
  rw [step_checkObservation]
  by_cases h : sv = true ∧ ro = true ∧ rto = true ∧ sc = true <;> simp [h]

theorem witness_scoped_and_live_slot_lifecycle (p : Params) (hp : 1 ≤ p "maxOps") :
    (∃ s1 s2, Reachable M p s1 ∧ Reachable M p s2 ∧
      lookup "slotStatus" s1 = some (enumV 1) ∧ lookup "lastAction" s2 = some (enumV 4)) ∧
    (∃ s3 s4, Reachable M p s3 ∧ Reachable M p s4 ∧
      lookup "slotOverwritten" s3 = some (boolV true) ∧ lookup "lastAction" s4 = some (enumV 4)) := by
  have hz : Reachable M p (enc initRS) := .init
  have ha1 : Reachable M p (enc ⟨0, 0, false, false, false, 1, 5, 0, false, 0, 0⟩) :=
    .step ⟨"lookup", [enumV 0, boolV true, boolV false, boolV true]⟩ hz rfl
  have ha2 : Reachable M p (enc ⟨0, 0, true, true, false, 2, 6, 0, false, 0, 0⟩) :=
    .step ⟨"gateCheck", [boolV true]⟩ ha1
      (by rw [step_gateCheck p _ ⟨by decide, by decide, by decide, by decide, Nat.zero_le _, Nat.zero_le _, Nat.zero_le _⟩]; rfl)
  have ha3 : Reachable M p (enc ⟨0, 1, true, true, false, 0, 8, 0, true, 1, 0⟩) :=
    .step ⟨"finish", [boolV false, boolV true, enumV 0]⟩ ha2
      (by rw [step_finish p _ ⟨by decide, by decide, by decide, by decide, Nat.zero_le _, Nat.zero_le _, Nat.zero_le _⟩]; simp [nextFinish, replacingFn, finishCommitsFn, hp])
  have ha4 : Reachable M p (enc ⟨0, 1, true, true, false, 0, 4, 0, true, 1, 0⟩) :=
    .step ⟨"lookup", [enumV 0, boolV true, boolV true, boolV true]⟩ ha3 rfl
  have hb1 : Reachable M p (enc ⟨1, 0, false, false, false, 1, 5, 0, false, 0, 0⟩) :=
    .step ⟨"lookup", [enumV 1, boolV true, boolV false, boolV true]⟩ hz rfl
  have hb2 : Reachable M p (enc ⟨1, 0, true, true, false, 2, 6, 0, false, 0, 0⟩) :=
    .step ⟨"gateCheck", [boolV true]⟩ hb1
      (by rw [step_gateCheck p _ ⟨by decide, by decide, by decide, by decide, Nat.zero_le _, Nat.zero_le _, Nat.zero_le _⟩]; rfl)
  have hb3 : Reachable M p (enc ⟨1, 1, true, true, false, 0, 8, 0, true, 1, 0⟩) :=
    .step ⟨"finish", [boolV false, boolV true, enumV 0]⟩ hb2
      (by rw [step_finish p _ ⟨by decide, by decide, by decide, by decide, Nat.zero_le _, Nat.zero_le _, Nat.zero_le _⟩]; simp [nextFinish, replacingFn, finishCommitsFn, hp])
  have hb4 : Reachable M p (enc ⟨1, 1, false, true, false, 1, 5, 0, true, 1, 0⟩) :=
    .step ⟨"lookup", [enumV 1, boolV true, boolV false, boolV true]⟩ hb3 rfl
  have hb5 : Reachable M p (enc ⟨1, 1, false, true, false, 2, 6, 0, true, 1, 0⟩) :=
    .step ⟨"gateCheck", [boolV true]⟩ hb4
      (by rw [step_gateCheck p _ ⟨by decide, by decide, by decide, by decide, Nat.zero_le _, hp, Nat.zero_le _⟩]; rfl)
  have hb6 : Reachable M p (enc ⟨1, 1, false, true, false, 0, 7, 0, true, 1, 0⟩) :=
    .step ⟨"finish", [boolV false, boolV false, enumV 2]⟩ hb5
      (by rw [step_finish p _ ⟨by decide, by decide, by decide, by decide, Nat.zero_le _, hp, Nat.zero_le _⟩]; simp [nextFinish, replacingFn, finishCommitsFn, hp])
  have hb7 : Reachable M p (enc ⟨1, 1, true, true, false, 0, 4, 0, true, 1, 0⟩) :=
    .step ⟨"lookup", [enumV 1, boolV true, boolV true, boolV true]⟩ hb6 rfl
  have hb8 : Reachable M p (enc ⟨1, 1, false, true, false, 1, 5, 0, true, 1, 0⟩) :=
    .step ⟨"lookup", [enumV 1, boolV true, boolV false, boolV true]⟩ hb7 rfl
  have hb9 : Reachable M p (enc ⟨1, 1, false, true, false, 2, 6, 0, true, 1, 0⟩) :=
    .step ⟨"gateCheck", [boolV true]⟩ hb8
      (by rw [step_gateCheck p _ ⟨by decide, by decide, by decide, by decide, Nat.zero_le _, hp, Nat.zero_le _⟩]; rfl)
  have hb10 : Reachable M p (enc ⟨1, 1, true, true, true, 0, 8, 0, true, 1, 0⟩) :=
    .step ⟨"finish", [boolV false, boolV false, enumV 0]⟩ hb9
      (by rw [step_finish p _ ⟨by decide, by decide, by decide, by decide, Nat.zero_le _, hp, Nat.zero_le _⟩]; simp [nextFinish, replacingFn, finishCommitsFn, hp])
  have hb11 : Reachable M p (enc ⟨1, 1, true, true, true, 0, 4, 0, true, 1, 0⟩) :=
    .step ⟨"lookup", [enumV 1, boolV true, boolV true, boolV true]⟩ hb10 rfl
  exact ⟨⟨_, _, ha3, ha4, rfl, rfl⟩, ⟨_, _, hb10, hb11, rfl, rfl⟩⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``no_double_domain_effect,
  ``scoped_no_double_domain_effect,
  ``scope_isolation_and_non_preemption,
  ``lookup_invalid_key_refused,
  ``done_replay_and_mismatch_spec,
  ``committed_receipt_precedence,
  ``transient_error_non_poisoning,
  ``live_slot_transient_preserves_prior_key,
  ``live_slot_commit_replaces_and_resets,
  ``observation_guard_spec,
  ``witness_scoped_and_live_slot_lifecycle
]

end KanderFormal.Proofs.ServerReceipt
