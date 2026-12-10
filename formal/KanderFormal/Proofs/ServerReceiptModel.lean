import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.ServerReceipt

/-! State encoding, conformance shape lemma, evaluation helpers, and functional
next-state specifications for `Machines.ServerReceipt` (E6). -/
namespace KanderFormal.Proofs.ServerReceipt

open KanderFormal KanderFormal.Machines.ServerReceipt KanderFormal.Proofs.Scalar

abbrev M := serverReceiptMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- Decoded state of `serverReceiptMachine`.
Enum indices match declaration order in `Machines/ServerReceipt.lean`:
- `slotMode`: 0 scoped, 1 liveSlot
- `slotStatus`: 0 none, 1 pending, 2 done
- `legacyStatus`: 0 legacyNone, 1 legacyPending, 2 legacyDone
- `phase`: 0 idle, 1 foundPending, 2 pendingTxCleared, 3 needCheckPending,
           4 needCheckNew, 5 needSlotTxCheck, 6 running
- `outKind`: 0 ok, 1 apiErr, 2 transient
- `lastAction`: 0 none, 1 refuseInvalidKey, 2 refuseMismatch, 3 refusePendingTx,
                4 refuseLegacyNew, 5 refuseCheck, 6 refuseConfirmUnpublished,
                7 replay, 8 checkPendingTx, 9 checkApplied, 10 checkGatePending,
                11 checkGateNew, 12 checkSlotPendingTx, 13 finishApplied,
                14 runDomain, 15 keepPending, 16 commitDone -/
structure RS where
  slotMode : Nat
  slotStatus : Nat
  slotKeyMatch : Bool
  slotOpDigestMatch : Bool
  slotSchemaCurrent : Bool
  slotIsNew : Bool
  slotIsConfirm200 : Bool
  committedDone : Bool
  committedMatch : Bool
  hasPreparedServiceTx : Bool
  confirmPublished : Bool
  legacyActive : Bool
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
  ("slotSchemaCurrent", boolV x.slotSchemaCurrent),
  ("slotIsNew", boolV x.slotIsNew),
  ("slotIsConfirm200", boolV x.slotIsConfirm200),
  ("committedDone", boolV x.committedDone),
  ("committedMatch", boolV x.committedMatch),
  ("hasPreparedServiceTx", boolV x.hasPreparedServiceTx),
  ("confirmPublished", boolV x.confirmPublished),
  ("legacyActive", boolV x.legacyActive),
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
  slotSchemaCurrent := false
  slotIsNew := false
  slotIsConfirm200 := false
  committedDone := false
  committedMatch := false
  hasPreparedServiceTx := false
  confirmPublished := false
  legacyActive := false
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
  obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
          rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := h
  rfl

structure Bounds (p : Params) (x : RS) : Prop where
  mode : x.slotMode < 2
  status : x.slotStatus < 3
  phase : x.phase < 7
  act : x.lastAction < 17
  other : x.otherScopeWrites ≤ p "maxOps"
  commits : x.commitCount ≤ p "maxOps"
  postRuns : x.postCommitRuns ≤ p "maxOps"

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ Bounds p x := by
  obtain ⟨hn, hc⟩ := h
  match s, hn with
  | [(_, v1), (_, v2), (_, v3), (_, v4), (_, v5), (_, v6), (_, v7), (_, v8),
     (_, v9), (_, v10), (_, v11), (_, v12), (_, v13), (_, v14), (_, v15),
     (_, v16), (_, v17), (_, v18), (_, v19)], hn =>
    simp [M, serverReceiptMachine] at hn
    obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
            rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := hn
    obtain ⟨t1, ht1, c1⟩ := hc "slotMode" v1 (by simp [lookup])
    obtain ⟨t2, ht2, c2⟩ := hc "slotStatus" v2 (by simp [lookup])
    obtain ⟨t3, ht3, c3⟩ := hc "slotKeyMatch" v3 (by simp [lookup])
    obtain ⟨t4, ht4, c4⟩ := hc "slotOpDigestMatch" v4 (by simp [lookup])
    obtain ⟨t5, ht5, c5⟩ := hc "slotSchemaCurrent" v5 (by simp [lookup])
    obtain ⟨t6, ht6, c6⟩ := hc "slotIsNew" v6 (by simp [lookup])
    obtain ⟨t7, ht7, c7⟩ := hc "slotIsConfirm200" v7 (by simp [lookup])
    obtain ⟨t8, ht8, c8⟩ := hc "committedDone" v8 (by simp [lookup])
    obtain ⟨t9, ht9, c9⟩ := hc "committedMatch" v9 (by simp [lookup])
    obtain ⟨t10, ht10, c10⟩ := hc "hasPreparedServiceTx" v10 (by simp [lookup])
    obtain ⟨t11, ht11, c11⟩ := hc "confirmPublished" v11 (by simp [lookup])
    obtain ⟨t12, ht12, c12⟩ := hc "legacyActive" v12 (by simp [lookup])
    obtain ⟨t13, ht13, c13⟩ := hc "slotOverwritten" v13 (by simp [lookup])
    obtain ⟨t14, ht14, c14⟩ := hc "phase" v14 (by simp [lookup])
    obtain ⟨t15, ht15, c15⟩ := hc "lastAction" v15 (by simp [lookup])
    obtain ⟨t16, ht16, c16⟩ := hc "otherScopeWrites" v16 (by simp [lookup])
    obtain ⟨t17, ht17, c17⟩ := hc "domainCommitted" v17 (by simp [lookup])
    obtain ⟨t18, ht18, c18⟩ := hc "commitCount" v18 (by simp [lookup])
    obtain ⟨t19, ht19, c19⟩ := hc "postCommitRuns" v19 (by simp [lookup])
    cases (rfl : M.fieldTy "slotMode" = some (.scalar (.enum "slotMode"))).symm.trans ht1
    cases (rfl : M.fieldTy "slotStatus" = some (.scalar (.enum "slotStatus"))).symm.trans ht2
    cases (rfl : M.fieldTy "slotKeyMatch" = some (.scalar .bool)).symm.trans ht3
    cases (rfl : M.fieldTy "slotOpDigestMatch" = some (.scalar .bool)).symm.trans ht4
    cases (rfl : M.fieldTy "slotSchemaCurrent" = some (.scalar .bool)).symm.trans ht5
    cases (rfl : M.fieldTy "slotIsNew" = some (.scalar .bool)).symm.trans ht6
    cases (rfl : M.fieldTy "slotIsConfirm200" = some (.scalar .bool)).symm.trans ht7
    cases (rfl : M.fieldTy "committedDone" = some (.scalar .bool)).symm.trans ht8
    cases (rfl : M.fieldTy "committedMatch" = some (.scalar .bool)).symm.trans ht9
    cases (rfl : M.fieldTy "hasPreparedServiceTx" = some (.scalar .bool)).symm.trans ht10
    cases (rfl : M.fieldTy "confirmPublished" = some (.scalar .bool)).symm.trans ht11
    cases (rfl : M.fieldTy "legacyActive" = some (.scalar .bool)).symm.trans ht12
    cases (rfl : M.fieldTy "slotOverwritten" = some (.scalar .bool)).symm.trans ht13
    cases (rfl : M.fieldTy "phase" = some (.scalar (.enum "phase"))).symm.trans ht14
    cases (rfl : M.fieldTy "lastAction" = some (.scalar (.enum "action"))).symm.trans ht15
    cases (rfl : M.fieldTy "otherScopeWrites" = some (.scalar (.nat "maxOps"))).symm.trans ht16
    cases (rfl : M.fieldTy "domainCommitted" = some (.scalar .bool)).symm.trans ht17
    cases (rfl : M.fieldTy "commitCount" = some (.scalar (.nat "maxOps"))).symm.trans ht18
    cases (rfl : M.fieldTy "postCommitRuns" = some (.scalar (.nat "maxOps"))).symm.trans ht19
    obtain ⟨m1, rfl, hm1⟩ := conforms_enum (rfl : M.enumSize "slotMode" = some 2) c1
    obtain ⟨m2, rfl, hm2⟩ := conforms_enum (rfl : M.enumSize "slotStatus" = some 3) c2
    obtain ⟨b3, rfl⟩ := conforms_bool c3
    obtain ⟨b4, rfl⟩ := conforms_bool c4
    obtain ⟨b5, rfl⟩ := conforms_bool c5
    obtain ⟨b6, rfl⟩ := conforms_bool c6
    obtain ⟨b7, rfl⟩ := conforms_bool c7
    obtain ⟨b8, rfl⟩ := conforms_bool c8
    obtain ⟨b9, rfl⟩ := conforms_bool c9
    obtain ⟨b10, rfl⟩ := conforms_bool c10
    obtain ⟨b11, rfl⟩ := conforms_bool c11
    obtain ⟨b12, rfl⟩ := conforms_bool c12
    obtain ⟨b13, rfl⟩ := conforms_bool c13
    obtain ⟨m14, rfl, hm14⟩ := conforms_enum (rfl : M.enumSize "phase" = some 7) c14
    obtain ⟨m15, rfl, hm15⟩ := conforms_enum (rfl : M.enumSize "action" = some 17) c15
    obtain ⟨n16, rfl, hn16⟩ := conforms_nat c16
    obtain ⟨b17, rfl⟩ := conforms_bool c17
    obtain ⟨n18, rfl, hn18⟩ := conforms_nat c18
    obtain ⟨n19, rfl, hn19⟩ := conforms_nat c19
    exact ⟨⟨m1, m2, b3, b4, b5, b6, b7, b8, b9, b10, b11, b12, b13, m14, m15, n16, b17, n18, n19⟩,
      rfl, ⟨hm1, hm2, hm14, hm15, hn16, hn18, hn19⟩⟩

/-! ## Non-branching evaluation helpers -/

theorem eval_ite_val {env : Env} {c t e : Expr} {b : Bool} {v1 v2 : Val}
    (hc : eval env c = some (boolV b)) (ht : eval env t = some v1) (he : eval env e = some v2) :
    eval env (.ite c t e) = some (if b then v1 else v2) := by
  simp only [eval, hc, boolV, Option.bind_some]
  cases b <;> simp [ht, he]

theorem ite_boolV (c : Bool) (a b : Bool) :
    (if c then boolV a else boolV b) = boolV (if c then a else b) := by
  cases c <;> rfl

theorem ite_enumV (c : Bool) (a b : Nat) :
    (if c then enumV a else enumV b) = enumV (if c then a else b) := by
  cases c <;> rfl

theorem ite_natV (c : Bool) (a b : Nat) :
    (if c then natV a else natV b) = natV (if c then a else b) := by
  cases c <;> rfl

theorem eval_ite_bool {env : Env} {c t e : Expr} {b b1 b2 : Bool}
    (hc : eval env c = some (boolV b))
    (ht : eval env t = some (boolV b1))
    (he : eval env e = some (boolV b2)) :
    eval env (.ite c t e) = some (boolV (if b then b1 else b2)) := by
  rw [eval_ite_val hc ht he, ite_boolV]

theorem eval_ite_enum {env : Env} {c t e : Expr} {b : Bool} {i1 i2 : Nat}
    (hc : eval env c = some (boolV b))
    (ht : eval env t = some (enumV i1))
    (he : eval env e = some (enumV i2)) :
    eval env (.ite c t e) = some (enumV (if b then i1 else i2)) := by
  rw [eval_ite_val hc ht he, ite_enumV]

theorem eval_ite_nat {env : Env} {c t e : Expr} {b : Bool} {n1 n2 : Nat}
    (hc : eval env c = some (boolV b))
    (ht : eval env t = some (natV n1))
    (he : eval env e = some (natV n2)) :
    eval env (.ite c t e) = some (natV (if b then n1 else n2)) := by
  rw [eval_ite_val hc ht he, ite_natV]

theorem eval_and_bool {env : Env} {x y : Expr} {a b : Bool}
    (hx : eval env x = some (boolV a)) (hy : eval env y = some (boolV b)) :
    eval env (andE x y) = some (boolV (a && b)) := by
  simp [andE, eval, hx, hy, boolAnd, boolV]

theorem eval_or_bool {env : Env} {x y : Expr} {a b : Bool}
    (hx : eval env x = some (boolV a)) (hy : eval env y = some (boolV b)) :
    eval env (orE x y) = some (boolV (a || b)) := by
  simp [orE, eval, hx, hy, boolOr, boolV]

theorem eval_not_bool {env : Env} {x : Expr} {a : Bool}
    (hx : eval env x = some (boolV a)) :
    eval env (notE x) = some (boolV (!a)) := by
  simp [notE, eval, hx, boolNot, boolV]

theorem eval_eq_enum {env : Env} {x y : Expr} {i j : Nat}
    (hx : eval env x = some (enumV i)) (hy : eval env y = some (enumV j)) :
    eval env (.cmp .eq x y) = some (boolV (i == j)) := by
  simp only [eval, hx, hy, evalCmp, enumV, Option.bind_some]
  by_cases h : i = j
  · subst h; simp
  · simp [h, beq_eq_false_iff_ne.mpr h]

theorem eval_ne_enum {env : Env} {x y : Expr} {i j : Nat}
    (hx : eval env x = some (enumV i)) (hy : eval env y = some (enumV j)) :
    eval env (.cmp .ne x y) = some (boolV (i != j)) := by
  simp only [eval, hx, hy, evalCmp, enumV, Option.bind_some, bne]
  by_cases h : i = j
  · subst h; simp
  · simp [h, beq_eq_false_iff_ne.mpr h]

theorem eval_add_nat {env : Env} {x y : Expr} {i j : Nat}
    (hx : eval env x = some (natV i)) (hy : eval env y = some (natV j)) :
    eval env (.add x y) = some (natV (i + j)) := by
  simp [eval, hx, hy, natAdd, natV]

theorem cond_lt_of_ite {c : Bool} {a b k : Nat} (ha : a < k) (hb : b < k) :
    (if c then a else b) < k := by
  cases c <;> assumption

/-! ## Functional next-state specifications for all 13 events -/

def slotHitFn (x : RS) (mode : Nat) (slotKeyMatch : Bool) : Bool :=
  (x.slotStatus != 0) && ((mode == 0) || slotKeyMatch)

def legacyDoneHitFn (x : RS) (mode : Nat) (slotKeyMatch : Bool)
    (legacyStatus : Nat) (legacyMatch : Bool) : Bool :=
  !slotHitFn x mode slotKeyMatch && !x.legacyActive && (legacyStatus == 2) && legacyMatch

def legacyPendingHitFn (x : RS) (mode : Nat) (slotKeyMatch : Bool)
    (legacyStatus : Nat) (legacyMatch : Bool) : Bool :=
  !slotHitFn x mode slotKeyMatch && (mode == 0) &&
    (x.legacyActive || ((legacyStatus == 1) && legacyMatch))

def slotConfirmBlockedFn (x : RS) (isConfirm200 confirmPublished : Bool) : Bool :=
  (x.slotIsConfirm200 || isConfirm200) &&
    !((!x.slotIsConfirm200 || x.confirmPublished) && confirmPublished)

def nextLookup (x : RS) (mode : Nat) (keyValid slotKeyMatch : Bool)
    (legacyStatus : Nat) (legacyMatch opDigestMatch isNew schemaCurrent
      isConfirm200 confirmPublished : Bool) : RS :=
  let sh := slotHitFn x mode slotKeyMatch
  let ldh := legacyDoneHitFn x mode slotKeyMatch legacyStatus legacyMatch
  let lph := legacyPendingHitFn x mode slotKeyMatch legacyStatus legacyMatch
  let scb := slotConfirmBlockedFn x isConfirm200 confirmPublished
  let lcb := isConfirm200 && !confirmPublished
  { x with
    slotMode := if keyValid then mode else x.slotMode
    slotKeyMatch :=
      if !keyValid then x.slotKeyMatch
      else if sh then true
      else if ldh then x.slotKeyMatch
      else if lph then x.slotKeyMatch
      else false
    slotOpDigestMatch :=
      if !keyValid then x.slotOpDigestMatch
      else if sh then opDigestMatch
      else if lph then true
      else x.slotOpDigestMatch
    slotSchemaCurrent :=
      if !keyValid then x.slotSchemaCurrent
      else if sh && opDigestMatch && (x.slotStatus == 1) then x.slotSchemaCurrent || schemaCurrent
      else if lph then schemaCurrent
      else x.slotSchemaCurrent
    slotIsNew :=
      if !keyValid then x.slotIsNew
      else if sh && opDigestMatch && (x.slotStatus == 1) then isNew
      else if lph then isNew
      else if !sh && !ldh then isNew
      else x.slotIsNew
    legacyActive := if keyValid && lph then true else x.legacyActive
    phase :=
      if !keyValid then 0
      else if sh then
        if !opDigestMatch then 0
        else if x.slotStatus == 2 then 0
        else 1
      else if ldh then 0
      else if lph then 1
      else 4
    lastAction :=
      if !keyValid then 1
      else if sh then
        if !opDigestMatch then 2
        else if x.slotStatus == 2 then if scb then 6 else 7
        else 8
      else if ldh then if lcb then 6 else 7
      else if lph then 8
      else 11 }

def nextPendingTxCheck (x : RS) (argPrepared : Bool) : RS :=
  let eff := x.hasPreparedServiceTx || argPrepared
  { x with
    phase := if eff then 0 else if x.slotIsNew && !x.slotSchemaCurrent then 0 else 2
    lastAction := if eff then 3 else if x.slotIsNew && !x.slotSchemaCurrent then 4 else 9 }

def nextInspectApplied (x : RS) (appliedOk : Bool) : RS :=
  let eff := x.domainCommitted || appliedOk
  { x with
    phase := if eff then 6 else 3
    lastAction := if eff then 13 else 10
    domainCommitted := if eff then true else x.domainCommitted
    commitCount := if eff && !x.domainCommitted then x.commitCount + 1 else x.commitCount }

def nextGateCheckPending (x : RS) (checkOk : Bool) : RS :=
  { x with
    phase := if checkOk then 6 else 0
    lastAction := if checkOk then 14 else 5
    postCommitRuns := if checkOk && x.domainCommitted then x.postCommitRuns + 1 else x.postCommitRuns }

def nextGateCheckNew (x : RS) (checkOk : Bool) : RS :=
  let sc := checkOk && (x.slotMode == 0)
  { x with
    slotStatus := if sc then 1 else x.slotStatus
    slotKeyMatch := if sc then true else x.slotKeyMatch
    slotOpDigestMatch := if sc then true else x.slotOpDigestMatch
    slotSchemaCurrent := if sc then true else x.slotSchemaCurrent
    slotIsConfirm200 := if sc then false else x.slotIsConfirm200
    committedDone := if sc then false else x.committedDone
    committedMatch := if sc then false else x.committedMatch
    confirmPublished := if sc then false else x.confirmPublished
    phase := if !checkOk then 0 else if x.slotMode == 1 then 5 else 6
    lastAction := if !checkOk then 5 else if x.slotMode == 1 then 12 else 14
    postCommitRuns := if sc && x.domainCommitted then x.postCommitRuns + 1 else x.postCommitRuns }

def nextSlotPendingTxCheck (x : RS) (argPrepared : Bool) : RS :=
  let eff := x.hasPreparedServiceTx || argPrepared
  let over := x.slotStatus != 0
  { x with
    slotOverwritten := if !eff then x.slotOverwritten || over else x.slotOverwritten
    slotStatus := if !eff then 1 else x.slotStatus
    slotKeyMatch := if !eff then true else x.slotKeyMatch
    slotOpDigestMatch := if !eff then true else x.slotOpDigestMatch
    slotSchemaCurrent := if !eff then true else x.slotSchemaCurrent
    slotIsConfirm200 := if !eff then false else x.slotIsConfirm200
    committedDone := if !eff then false else x.committedDone
    committedMatch := if !eff then false else x.committedMatch
    confirmPublished := if !eff then false else x.confirmPublished
    domainCommitted := if !eff && over then false else x.domainCommitted
    commitCount := if !eff && over then 0 else x.commitCount
    phase := if eff then 0 else 6
    lastAction := if eff then 3 else 14
    postCommitRuns :=
      if !eff && over then 0
      else if !eff && (x.slotStatus == 0) && x.domainCommitted then x.postCommitRuns + 1
      else x.postCommitRuns }

def nextStageTxCommit (x : RS) (committedMatch isConfirm200 published : Bool) : RS :=
  { x with
    slotStatus := 2
    committedDone := true
    committedMatch := committedMatch
    slotOpDigestMatch := committedMatch
    slotIsConfirm200 := isConfirm200
    confirmPublished := published
    domainCommitted := if committedMatch then true else x.domainCommitted
    commitCount := if committedMatch && !x.domainCommitted then x.commitCount + 1 else x.commitCount }

def nextCrashInRunning (x : RS) (domainApplied stagedPrepared isConfirm200 : Bool) : RS :=
  let prep := !x.committedDone && (x.lastAction == 14) && stagedPrepared
  let app := !x.committedDone && (x.lastAction == 14) && domainApplied
  { x with
    phase := 0
    lastAction := 0
    hasPreparedServiceTx := if prep then true else x.hasPreparedServiceTx
    slotIsConfirm200 := if prep then isConfirm200 else x.slotIsConfirm200
    confirmPublished := if prep then !isConfirm200 else x.confirmPublished
    domainCommitted := if app then true else x.domainCommitted
    commitCount := if app && !x.domainCommitted then x.commitCount + 1 else x.commitCount }

def nextRecoverBoardTx (x : RS) : RS :=
  { x with
    hasPreparedServiceTx := false
    slotStatus := 2
    committedDone := true
    committedMatch := true
    slotOpDigestMatch := true
    confirmPublished := true
    domainCommitted := true
    commitCount := if x.domainCommitted then x.commitCount else x.commitCount + 1 }

def nextFinish (x : RS) (committedDone committedMatch : Bool) (outKind : Nat)
    (isConfirm200 confirmPublished : Bool) : RS :=
  let effCD := x.committedDone || committedDone
  let effCM := if x.committedDone then x.committedMatch else committedMatch
  let effC200 := if x.committedDone then x.slotIsConfirm200 || isConfirm200 else isConfirm200
  let effCPub := if x.committedDone then
      (!x.slotIsConfirm200 || x.confirmPublished) && confirmPublished
    else confirmPublished
  let cBlocked := effC200 && !effCPub
  let willOk := (!effCD && (outKind == 0)) || (effCD && effCM)
  { x with
    phase := 0
    lastAction :=
      if effCD then
        if !effCM then 2
        else if cBlocked then 6
        else 7
      else if outKind == 2 then 15
      else 16
    slotStatus :=
      if effCD then 2
      else if outKind == 2 then x.slotStatus
      else 2
    committedDone := effCD
    committedMatch := if effCD then effCM else x.committedMatch
    slotOpDigestMatch := if effCD then effCM else x.slotOpDigestMatch
    slotIsConfirm200 :=
      if effCD then effC200
      else if outKind == 0 then isConfirm200
      else if outKind == 1 then false
      else x.slotIsConfirm200
    confirmPublished :=
      if effCD then effCPub
      else if outKind == 0 then confirmPublished
      else if outKind == 1 then true
      else x.confirmPublished
    domainCommitted := if willOk then true else x.domainCommitted
    commitCount := if willOk && !x.domainCommitted then x.commitCount + 1 else x.commitCount }

def nextReplay (x : RS) (isConfirm200 confirmPublished : Bool) : RS :=
  { x with lastAction := if slotConfirmBlockedFn x isConfirm200 confirmPublished then 6 else 7 }

theorem findEvent_lookup : M.findEvent "lookup" = some lookupEvent := rfl
theorem findEvent_pendingTxCheck : M.findEvent "pendingTxCheck" = some pendingTxCheckEvent := rfl
theorem findEvent_inspectApplied : M.findEvent "inspectApplied" = some inspectAppliedEvent := rfl
theorem findEvent_gateCheckPending : M.findEvent "gateCheckPending" = some gateCheckPendingEvent := rfl
theorem findEvent_gateCheckNew : M.findEvent "gateCheckNew" = some gateCheckNewEvent := rfl
theorem findEvent_slotPendingTxCheck : M.findEvent "slotPendingTxCheck" = some slotPendingTxCheckEvent := rfl
theorem findEvent_otherScopeWrite : M.findEvent "otherScopeWrite" = some otherScopeWriteEvent := rfl
theorem findEvent_stageTxCommit : M.findEvent "stageTxCommit" = some stageTxCommitEvent := rfl
theorem findEvent_crashInRunning : M.findEvent "crashInRunning" = some crashInRunningEvent := rfl
theorem findEvent_recoverBoardTx : M.findEvent "recoverBoardTx" = some recoverBoardTxEvent := rfl
theorem findEvent_finish : M.findEvent "finish" = some finishEvent := rfl
theorem findEvent_replay : M.findEvent "replay" = some replayEvent := rfl
theorem findEvent_checkObservation : M.findEvent "checkObservation" = some checkObservationEvent := rfl

theorem enumSize_slotMode : M.enumSize "slotMode" = some 2 := rfl
theorem enumSize_slotStatus : M.enumSize "slotStatus" = some 3 := rfl
theorem enumSize_legacyStatus : M.enumSize "legacyStatus" = some 3 := rfl
theorem enumSize_phase : M.enumSize "phase" = some 7 := rfl
theorem enumSize_outKind : M.enumSize "outKind" = some 3 := rfl
theorem enumSize_action : M.enumSize "action" = some 17 := rfl

theorem fieldTy_slotMode : M.fieldTy "slotMode" = some (.scalar (.enum "slotMode")) := rfl
theorem fieldTy_slotStatus : M.fieldTy "slotStatus" = some (.scalar (.enum "slotStatus")) := rfl
theorem fieldTy_slotKeyMatch : M.fieldTy "slotKeyMatch" = some (.scalar .bool) := rfl
theorem fieldTy_slotOpDigestMatch : M.fieldTy "slotOpDigestMatch" = some (.scalar .bool) := rfl
theorem fieldTy_slotSchemaCurrent : M.fieldTy "slotSchemaCurrent" = some (.scalar .bool) := rfl
theorem fieldTy_slotIsNew : M.fieldTy "slotIsNew" = some (.scalar .bool) := rfl
theorem fieldTy_slotIsConfirm200 : M.fieldTy "slotIsConfirm200" = some (.scalar .bool) := rfl
theorem fieldTy_committedDone : M.fieldTy "committedDone" = some (.scalar .bool) := rfl
theorem fieldTy_committedMatch : M.fieldTy "committedMatch" = some (.scalar .bool) := rfl
theorem fieldTy_hasPreparedServiceTx : M.fieldTy "hasPreparedServiceTx" = some (.scalar .bool) := rfl
theorem fieldTy_confirmPublished : M.fieldTy "confirmPublished" = some (.scalar .bool) := rfl
theorem fieldTy_legacyActive : M.fieldTy "legacyActive" = some (.scalar .bool) := rfl
theorem fieldTy_slotOverwritten : M.fieldTy "slotOverwritten" = some (.scalar .bool) := rfl
theorem fieldTy_phase : M.fieldTy "phase" = some (.scalar (.enum "phase")) := rfl
theorem fieldTy_lastAction : M.fieldTy "lastAction" = some (.scalar (.enum "action")) := rfl
theorem fieldTy_otherScopeWrites : M.fieldTy "otherScopeWrites" = some (.scalar (.nat "maxOps")) := rfl
theorem fieldTy_domainCommitted : M.fieldTy "domainCommitted" = some (.scalar .bool) := rfl
theorem fieldTy_commitCount : M.fieldTy "commitCount" = some (.scalar (.nat "maxOps")) := rfl
theorem fieldTy_postCommitRuns : M.fieldTy "postCommitRuns" = some (.scalar (.nat "maxOps")) := rfl

end KanderFormal.Proofs.ServerReceipt
