import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.CardManagement

/-! Typed state encoding, step evaluation lemmas, and accepted-event enumeration
for `Machines.CardManagement` (E1). -/
namespace KanderFormal.Proofs.CardManagement

open KanderFormal KanderFormal.Machines.CardManagement KanderFormal.Proofs.Scalar

abbrev M : Machine := cardManagementMachine

theorem wellTyped : M.wellTyped = true := by decide

/-! ## Typed state record and encoding -/

structure CS where
  cardExists    : Bool
  column        : Nat
  isRequest     : Bool
  decisionMode  : Nat
  confirmCount  : Nat
  decisionCount : Nat
  deriving DecidableEq, Repr

def enc (x : CS) : State := [
  ("exists", boolV x.cardExists),
  ("column", enumV x.column),
  ("isRequest", boolV x.isRequest),
  ("decisionMode", enumV x.decisionMode),
  ("confirmCount", natV x.confirmCount),
  ("decisionCount", natV x.decisionCount)
]

def initCS : CS := {
  cardExists := false
  column := 0
  isRequest := false
  decisionMode := 0
  confirmCount := 0
  decisionCount := 0
}

structure Bounds (p : Params) (x : CS) : Prop where
  col     : x.column < 7
  mode    : x.decisionMode < 2
  confirm : x.confirmCount ≤ p "maxConfirm"
  dec     : x.decisionCount ≤ p "maxDecision"

theorem enc_inj {x y : CS} (h : enc x = enc y) : x = y := by
  cases x; cases y
  simp [enc, boolV, enumV, natV] at h
  obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩ := h
  rfl

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x : CS, s = enc x ∧ Bounds p x := by
  obtain ⟨hn, hc⟩ := h
  match s, hn with
  | [(_, v1), (_, v2), (_, v3), (_, v4), (_, v5), (_, v6)], hn =>
    simp [M, cardManagementMachine] at hn
    obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩ := hn
    obtain ⟨t1, ht1, c1⟩ := hc "exists" v1 (by simp [lookup])
    obtain ⟨t2, ht2, c2⟩ := hc "column" v2 (by simp [lookup])
    obtain ⟨t3, ht3, c3⟩ := hc "isRequest" v3 (by simp [lookup])
    obtain ⟨t4, ht4, c4⟩ := hc "decisionMode" v4 (by simp [lookup])
    obtain ⟨t5, ht5, c5⟩ := hc "confirmCount" v5 (by simp [lookup])
    obtain ⟨t6, ht6, c6⟩ := hc "decisionCount" v6 (by simp [lookup])
    have ht1' : t1 = .scalar .bool := by
      have : M.fieldTy "exists" = some (.scalar .bool) := rfl; rw [this] at ht1; cases ht1; rfl
    have ht2' : t2 = .scalar (.enum "column") := by
      have : M.fieldTy "column" = some (.scalar (.enum "column")) := rfl; rw [this] at ht2; cases ht2; rfl
    have ht3' : t3 = .scalar .bool := by
      have : M.fieldTy "isRequest" = some (.scalar .bool) := rfl; rw [this] at ht3; cases ht3; rfl
    have ht4' : t4 = .scalar (.enum "decisionMode") := by
      have : M.fieldTy "decisionMode" = some (.scalar (.enum "decisionMode")) := rfl; rw [this] at ht4; cases ht4; rfl
    have ht5' : t5 = .scalar (.nat "maxConfirm") := by
      have : M.fieldTy "confirmCount" = some (.scalar (.nat "maxConfirm")) := rfl; rw [this] at ht5; cases ht5; rfl
    have ht6' : t6 = .scalar (.nat "maxDecision") := by
      have : M.fieldTy "decisionCount" = some (.scalar (.nat "maxDecision")) := rfl; rw [this] at ht6; cases ht6; rfl
    subst ht1' ht2' ht3' ht4' ht5' ht6'
    obtain ⟨ce, rfl⟩ := conforms_bool c1
    obtain ⟨col, rfl, hcol⟩ := conforms_enum (rfl : M.enumSize "column" = some 7) c2
    obtain ⟨ir, rfl⟩ := conforms_bool c3
    obtain ⟨dm, rfl, hdm⟩ := conforms_enum (rfl : M.enumSize "decisionMode" = some 2) c4
    obtain ⟨cc, rfl, hcc⟩ := conforms_nat c5
    obtain ⟨dc, rfl, hdc⟩ := conforms_nat c6
    exact ⟨⟨ce, col, ir, dm, cc, dc⟩, rfl, ⟨hcol, hdm, hcc, hdc⟩⟩

/-! ## Lookup lemmas (never unfold `M` in step proofs) -/

theorem findEvent_createCard : M.findEvent "createCard" = some createCardEvent := rfl
theorem findEvent_lifecycleMove : M.findEvent "lifecycleMove" = some lifecycleMoveEvent := rfl
theorem findEvent_putDocument : M.findEvent "putDocument" = some putDocumentEvent := rfl
theorem findEvent_confirmRequest : M.findEvent "confirmRequest" = some confirmRequestEvent := rfl
theorem findEvent_checkMoveAppliedToTodo : M.findEvent "checkMoveAppliedToTodo" = some checkMoveAppliedToTodoEvent := rfl
theorem findEvent_assignCard : M.findEvent "assignCard" = some assignCardEvent := rfl
theorem findEvent_setDecisionMode : M.findEvent "setDecisionMode" = some setDecisionModeEvent := rfl
theorem findEvent_recordDecision : M.findEvent "recordDecision" = some recordDecisionEvent := rfl

theorem enumSize_column : M.enumSize "column" = some 7 := rfl
theorem enumSize_decisionMode : M.enumSize "decisionMode" = some 2 := rfl
theorem enumSize_decisionKind : M.enumSize "decisionKind" = some 2 := rfl
theorem enumSize_docPathKind : M.enumSize "docPathKind" = some 4 := rfl

theorem fieldTy_exists : M.fieldTy "exists" = some (.scalar .bool) := rfl
theorem fieldTy_column : M.fieldTy "column" = some (.scalar (.enum "column")) := rfl
theorem fieldTy_isRequest : M.fieldTy "isRequest" = some (.scalar .bool) := rfl
theorem fieldTy_decisionMode : M.fieldTy "decisionMode" = some (.scalar (.enum "decisionMode")) := rfl
theorem fieldTy_confirmCount : M.fieldTy "confirmCount" = some (.scalar (.nat "maxConfirm")) := rfl
theorem fieldTy_decisionCount : M.fieldTy "decisionCount" = some (.scalar (.nat "maxDecision")) := rfl

/-! ## Non-branching evaluator helpers -/

theorem eval_and_bool {env : Env} {e1 e2 : Expr} {b1 b2 : Bool}
    (h1 : eval env e1 = some (boolV b1)) (h2 : eval env e2 = some (boolV b2)) :
    eval env (andE e1 e2) = some (boolV (b1 && b2)) := by
  simp [andE, eval, h1, h2, boolAnd, boolV]

theorem eval_or_bool {env : Env} {e1 e2 : Expr} {b1 b2 : Bool}
    (h1 : eval env e1 = some (boolV b1)) (h2 : eval env e2 = some (boolV b2)) :
    eval env (orE e1 e2) = some (boolV (b1 || b2)) := by
  simp [orE, eval, h1, h2, boolOr, boolV]

theorem eval_not_bool {env : Env} {e : Expr} {b : Bool}
    (h : eval env e = some (boolV b)) :
    eval env (notE e) = some (boolV (!b)) := by
  simp [notE, eval, h, boolNot, boolV]

theorem eval_eq_enum {env : Env} {e1 e2 : Expr} {i j : Nat}
    (h1 : eval env e1 = some (enumV i)) (h2 : eval env e2 = some (enumV j)) :
    eval env (.cmp .eq e1 e2) = some (boolV (i == j)) := by
  simp only [eval, h1, h2, Option.bind_some, evalCmp, enumV, boolV, Val.scalar.injEq, Scalar.enum.injEq]
  by_cases h : i = j
  · subst h; simp
  · simp [h, beq_eq_false_iff_ne.mpr h]

theorem eval_ne_enum {env : Env} {e1 e2 : Expr} {i j : Nat}
    (h1 : eval env e1 = some (enumV i)) (h2 : eval env e2 = some (enumV j)) :
    eval env (.cmp .ne e1 e2) = some (boolV (i != j)) := by
  simp only [eval, h1, h2, Option.bind_some, evalCmp, enumV, boolV, Val.scalar.injEq, Scalar.enum.injEq, bne]
  by_cases h : i = j
  · subst h; simp
  · simp [h, beq_eq_false_iff_ne.mpr h]

theorem eval_add_nat {env : Env} {e1 e2 : Expr} {n m : Nat}
    (h1 : eval env e1 = some (natV n)) (h2 : eval env e2 = some (natV m)) :
    eval env (.add e1 e2) = some (natV (n + m)) := by
  simp [eval, h1, h2, natAdd, natV]

theorem eval_notFinal {p : Params} {x : CS} {args : List (String × Val)} :
    eval ⟨M, p, enc x, args, []⟩ notFinal = some (boolV ((x.column != 5) && (x.column != 6))) :=
  eval_and_bool (eval_ne_enum (by rfl) (by rfl)) (eval_ne_enum (by rfl) (by rfl))

/-! ## Pure transition specifications -/

def inTableFn (c to : Nat) : Bool :=
  ((c == 0) && ((to == 1) || ((to == 5) || (to == 6)))) ||
  (((c == 1) && ((to == 0) || ((to == 2) || ((to == 5) || (to == 6))))) ||
  (((c == 2) && ((to == 3) || ((to == 4) || ((to == 5) || (to == 6))))) ||
  (((c == 3) && ((to == 2) || ((to == 4) || ((to == 5) || (to == 6))))) ||
  (((c == 4) && ((to == 5) || (to == 6))) || false))))

private theorem eval_inTable {p : Params} {x : CS} {to : Nat} :
    eval ⟨M, p, enc x, [("to", enumV to)], []⟩ (inTable (f "column") (a "to")) =
      some (boolV (inTableFn x.column to)) := by
  dsimp only [inTable, table, inCols, isCol, inTableFn, List.foldr]
  apply eval_or_bool
  · exact eval_and_bool (eval_eq_enum (by rfl) (by rfl))
      (eval_or_bool (eval_eq_enum (by rfl) (by rfl))
        (eval_or_bool (eval_eq_enum (by rfl) (by rfl)) (eval_eq_enum (by rfl) (by rfl))))
  apply eval_or_bool
  · exact eval_and_bool (eval_eq_enum (by rfl) (by rfl))
      (eval_or_bool (eval_eq_enum (by rfl) (by rfl))
        (eval_or_bool (eval_eq_enum (by rfl) (by rfl))
          (eval_or_bool (eval_eq_enum (by rfl) (by rfl)) (eval_eq_enum (by rfl) (by rfl)))))
  apply eval_or_bool
  · exact eval_and_bool (eval_eq_enum (by rfl) (by rfl))
      (eval_or_bool (eval_eq_enum (by rfl) (by rfl))
        (eval_or_bool (eval_eq_enum (by rfl) (by rfl))
          (eval_or_bool (eval_eq_enum (by rfl) (by rfl)) (eval_eq_enum (by rfl) (by rfl)))))
  apply eval_or_bool
  · exact eval_and_bool (eval_eq_enum (by rfl) (by rfl))
      (eval_or_bool (eval_eq_enum (by rfl) (by rfl))
        (eval_or_bool (eval_eq_enum (by rfl) (by rfl))
          (eval_or_bool (eval_eq_enum (by rfl) (by rfl)) (eval_eq_enum (by rfl) (by rfl)))))
  apply eval_or_bool
  · exact eval_and_bool (eval_eq_enum (by rfl) (by rfl))
      (eval_or_bool (eval_eq_enum (by rfl) (by rfl)) (eval_eq_enum (by rfl) (by rfl)))
  rfl

def nextCreateCard (hasReq : Bool) : CS := {
  cardExists := true
  column := 0
  isRequest := hasReq
  decisionMode := 0
  confirmCount := 0
  decisionCount := 0
}

def putGuardFn (x : CS) (pm dm uv rm cho wuo ps : Bool) (pk : Nat) (hcd scOk : Bool) : Bool :=
  x.cardExists && (pm && (dm && (uv && (rm && (cho && (wuo && (ps &&
    ((pk != 2) && (!((pk == 1) && x.isRequest) &&
      (((pk == 0) || !hcd) && ((x.column != 5) && ((pk != 0) || scOk))))))))))))

def recordDecisionGuardFn (x : CS) (cid : Bool) (kind : Nat)
    (dupDM chV qV aV oV rbV hasAuth authV : Bool) : Bool :=
  x.cardExists && (cid && (((x.column != 5) && (x.column != 6)) &&
    (((kind == 0) || ((x.decisionMode == 0) && !dupDM)) &&
      (chV && (qV && (aV && (oV && (rbV &&
        (((kind == 0) && !hasAuth) || ((kind == 1) && (hasAuth && authV)))))))))))

/-! ## Step evaluation lemmas -/

theorem step_createCard (p : Params) (x : CS)
    (sv tv kv subV dv idf hasReq : Bool) :
    step M p (enc x) ⟨"createCard", [boolV sv, boolV tv, boolV kv, boolV subV,
      boolV dv, boolV idf, boolV hasReq]⟩ =
    if x.cardExists = false ∧ sv = true ∧ tv = true ∧ kv = true ∧
        subV = true ∧ dv = true ∧ idf = true then
      some (enc (nextCreateCard hasReq))
    else none := by
  let env : Env := ⟨M, p, enc x, [
    ("slugValid", boolV sv), ("titleValid", boolV tv), ("kindValid", boolV kv),
    ("submitterValid", boolV subV), ("descValid", boolV dv),
    ("idFree", boolV idf), ("hasRequestDesc", boolV hasReq)], []⟩
  have hg : eval env createCardEvent.guard =
      some (boolV (!x.cardExists && (sv && (tv && (kv && (subV && (dv && idf))))))) :=
    eval_and_bool (eval_not_bool (by rfl))
      (eval_and_bool (by rfl) (eval_and_bool (by rfl) (eval_and_bool (by rfl)
        (eval_and_bool (by rfl) (eval_and_bool (by rfl) (by rfl))))))
  by_cases hcond : x.cardExists = false ∧ sv = true ∧ tv = true ∧ kv = true ∧
      subV = true ∧ dv = true ∧ idf = true
  · rw [ite_eq_left_of_eq_true _ _ (eq_true hcond)]
    rw [step, findEvent_createCard]
    simp only [createCardEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      boolV, Option.bind_some, Option.map_some, ↓reduceIte]
    change (eval env createCardEvent.guard).bind (fun g =>
      if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env createCardEvent.assigns) else none) = _
    rw [hg]
    rcases hcond with ⟨hce, rfl, rfl, rfl, rfl, rfl, rfl⟩
    simp only [hce, Bool.not_false, Bool.and_self, Option.bind_some, ↓reduceIte]
    have htt : eval env tt = some (boolV true) := rfl
    have hc0 : eval env (.enumLit "column" "backlog") = some (enumV 0) := rfl
    have hhr : eval env (a "hasRequestDesc") = some (boolV hasReq) := rfl
    have hm0 : eval env (.enumLit "decisionMode" "leader") = some (enumV 0) := rfl
    have hn0 : eval env (.natLit 0) = some (natV 0) := rfl
    simp only [createCardEvent, evalAssigns, htt, hc0, hhr, hm0, hn0]
    dsimp only [env]
    have h07 : 0 < 7 := by omega
    have h02 : 0 < 2 := by omega
    have h0mc : 0 ≤ p "maxConfirm" := Nat.zero_le _
    have h0md : 0 ≤ p "maxDecision" := Nat.zero_le _
    simp only [fieldTy_exists, fieldTy_column, fieldTy_isRequest, fieldTy_decisionMode,
      fieldTy_confirmCount, fieldTy_decisionCount, Ty.conforms, STy.conforms,
      enumSize_column, enumSize_decisionMode, enumV, boolV, natV,
      h07, h02, h0mc, h0md, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
    rfl
  · rw [ite_eq_right_of_eq_false _ _ (eq_false hcond)]
    rw [step, findEvent_createCard]
    simp only [createCardEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      boolV, Option.bind_some, Option.map_some, ↓reduceIte]
    change (eval env createCardEvent.guard).bind (fun g =>
      if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env createCardEvent.assigns) else none) = none
    rw [hg]
    have hbf : (!x.cardExists && (sv && (tv && (kv && (subV && (dv && idf)))))) = false := by
      cases hce : x.cardExists <;> cases sv <;> cases tv <;> cases kv <;>
        cases subV <;> cases dv <;> cases idf <;> simp_all
    rw [hbf]; rfl

theorem step_lifecycleMove (p : Params) (x : CS) (to : Nat) :
    step M p (enc x) ⟨"lifecycleMove", [enumV to]⟩ =
    if to < 7 ∧ x.cardExists = true ∧ inTableFn x.column to = true ∧
        !(x.isRequest && (x.column == 0) && (to == 1)) = true then
      some (enc { x with column := to })
    else none := by
  by_cases hto : to < 7
  · let env : Env := ⟨M, p, enc x, [("to", enumV to)], []⟩
    have hg : eval env lifecycleMoveEvent.guard =
        some (boolV (x.cardExists && (inTableFn x.column to &&
          !(x.isRequest && ((x.column == 0) && (to == 1)))))) :=
      eval_and_bool (by rfl)
        (eval_and_bool eval_inTable
          (eval_not_bool (eval_and_bool (by rfl)
            (eval_and_bool (eval_eq_enum (by rfl) (by rfl)) (eval_eq_enum (by rfl) (by rfl))))))
    by_cases hcond : to < 7 ∧ x.cardExists = true ∧ inTableFn x.column to = true ∧
        !(x.isRequest && (x.column == 0) && (to == 1)) = true
    · rw [ite_eq_left_of_eq_true _ _ (eq_true hcond)]
      rw [step, findEvent_lifecycleMove]
      simp only [lifecycleMoveEvent, bindArgs, Ty.conforms, STy.conforms,
        enumSize_column, enumV, hto, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env lifecycleMoveEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env lifecycleMoveEvent.assigns) else none) = _
      rw [hg]
      have hbt : (x.cardExists && (inTableFn x.column to &&
          !(x.isRequest && ((x.column == 0) && (to == 1))))) = true := by
        obtain ⟨_, hce, hit, hnr⟩ := hcond
        rw [hce, hit]; simp only [Bool.true_and]
        cases hir : x.isRequest <;> cases hc : (x.column == 0) <;> cases ht : (to == 1) <;> simp_all
      rw [hbt]
      have htoV : eval env (a "to") = some (enumV to) := rfl
      simp only [Option.bind_some, ↓reduceIte, lifecycleMoveEvent, evalAssigns, htoV]
      dsimp only [env]
      simp only [fieldTy_column, Ty.conforms, STy.conforms, enumSize_column, enumV,
        hto, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
      rfl
    · rw [ite_eq_right_of_eq_false _ _ (eq_false hcond)]
      rw [step, findEvent_lifecycleMove]
      simp only [lifecycleMoveEvent, bindArgs, Ty.conforms, STy.conforms,
        enumSize_column, enumV, hto, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env lifecycleMoveEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env lifecycleMoveEvent.assigns) else none) = none
      rw [hg]
      have hbf : (x.cardExists && (inTableFn x.column to &&
          !(x.isRequest && ((x.column == 0) && (to == 1))))) = false := by
        cases h1 : x.cardExists <;> cases h2 : inTableFn x.column to <;>
          cases h3 : x.isRequest <;> cases h4 : (x.column == 0) <;> cases h5 : (to == 1) <;> simp_all
      rw [hbf]; rfl
  · have hnot : ¬(to < 7 ∧ x.cardExists = true ∧ inTableFn x.column to = true ∧
        !(x.isRequest && (x.column == 0) && (to == 1)) = true) := fun h => hto h.1
    rw [ite_eq_right_of_eq_false _ _ (eq_false hnot)]
    rw [step, findEvent_lifecycleMove]
    simp [lifecycleMoveEvent, bindArgs, Ty.conforms, STy.conforms, enumSize_column, enumV, hto]

theorem step_putDocument (p : Params) (x : CS)
    (pm dm uv rm cho wuo ps : Bool) (pk : Nat) (hcd scOk : Bool) :
    step M p (enc x) ⟨"putDocument", [boolV pm, boolV dm, boolV uv, boolV rm,
      boolV cho, boolV wuo, boolV ps, enumV pk, boolV hcd, boolV scOk]⟩ =
    if pk < 4 ∧ putGuardFn x pm dm uv rm cho wuo ps pk hcd scOk = true then
      some (enc x)
    else none := by
  by_cases hpk : pk < 4
  · let env : Env := ⟨M, p, enc x, [
      ("pathMatch", boolV pm), ("digestMatch", boolV dm), ("utf8Valid", boolV uv),
      ("revisionMatch", boolV rm), ("claimHolderOk", boolV cho), ("wrapUpOk", boolV wuo),
      ("pathSafe", boolV ps), ("pathKind", enumV pk), ("hasContractDecision", boolV hcd),
      ("specContentOk", boolV scOk)], []⟩
    have hg : eval env putDocumentEvent.guard =
        some (boolV (putGuardFn x pm dm uv rm cho wuo ps pk hcd scOk)) := by
      dsimp only [putDocumentEvent, putGuardFn, nePath, isPath, neCol, f, a]
      exact eval_and_bool (by rfl) (eval_and_bool (by rfl) (eval_and_bool (by rfl)
        (eval_and_bool (by rfl) (eval_and_bool (by rfl) (eval_and_bool (by rfl)
          (eval_and_bool (by rfl) (eval_and_bool (by rfl)
            (eval_and_bool (eval_ne_enum (by rfl) (by rfl))
              (eval_and_bool (eval_not_bool (eval_and_bool (eval_eq_enum (by rfl) (by rfl)) (by rfl)))
                (eval_and_bool (eval_or_bool (eval_eq_enum (by rfl) (by rfl)) (eval_not_bool (by rfl)))
                  (eval_and_bool (eval_ne_enum (by rfl) (by rfl))
                    (eval_or_bool (eval_ne_enum (by rfl) (by rfl)) (by rfl)))))))))))))
    cases hgf : putGuardFn x pm dm uv rm cho wuo ps pk hcd scOk
    · simp only [Bool.false_eq_true, and_false, ↓reduceIte]
      rw [step, findEvent_putDocument]
      simp only [putDocumentEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        enumSize_docPathKind, enumV, boolV, hpk, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env putDocumentEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env putDocumentEvent.assigns) else none) = none
      rw [hg, hgf]; rfl
    · rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hpk, rfl⟩)]
      rw [step, findEvent_putDocument]
      simp only [putDocumentEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        enumSize_docPathKind, enumV, boolV, hpk, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env putDocumentEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env putDocumentEvent.assigns) else none) = _
      rw [hg, hgf]
      simp only [Option.bind_some, ↓reduceIte, putDocumentEvent, evalAssigns, Option.map_some]
      rfl
  · have hnot : ¬(pk < 4 ∧ putGuardFn x pm dm uv rm cho wuo ps pk hcd scOk = true) := fun h => hpk h.1
    rw [ite_eq_right_of_eq_false _ _ (eq_false hnot)]
    rw [step, findEvent_putDocument]
    simp [putDocumentEvent, flag, bindArgs, Ty.conforms, STy.conforms, enumSize_docPathKind, enumV, boolV, hpk]

theorem step_confirmRequest (p : Params) (x : CS)
    (cid revNZ revM actP hasCR hasQ : Bool) :
    step M p (enc x) ⟨"confirmRequest", [boolV cid, boolV revNZ, boolV revM,
      boolV actP, boolV hasCR, boolV hasQ]⟩ =
    if x.cardExists = true ∧ cid = true ∧ revNZ = true ∧ revM = true ∧
        actP = true ∧ x.isRequest = true ∧ x.column = 0 ∧
        hasQ = false ∧ hasCR = true ∧ x.confirmCount + 1 ≤ p "maxConfirm" then
      some (enc { x with column := 1, confirmCount := x.confirmCount + 1 })
    else none := by
  let env : Env := ⟨M, p, enc x, [
    ("canonicalID", boolV cid), ("expectedRevNonZero", boolV revNZ),
    ("revisionMatch", boolV revM), ("actorPresent", boolV actP),
    ("hasCardReview", boolV hasCR), ("hasSubmitterQuestions", boolV hasQ)], []⟩
  have hg : eval env confirmRequestEvent.guard =
      some (boolV (x.cardExists && (cid && (revNZ && (revM && (actP &&
        (x.isRequest && ((x.column == 0) && (!hasQ && hasCR))))))))) :=
    eval_and_bool (by rfl) (eval_and_bool (by rfl) (eval_and_bool (by rfl)
      (eval_and_bool (by rfl) (eval_and_bool (by rfl) (eval_and_bool (by rfl)
        (eval_and_bool (eval_eq_enum (by rfl) (by rfl))
          (eval_and_bool (eval_not_bool (by rfl)) (by rfl))))))))
  by_cases hbase : x.cardExists = true ∧ cid = true ∧ revNZ = true ∧ revM = true ∧
      actP = true ∧ x.isRequest = true ∧ x.column = 0 ∧ hasQ = false ∧ hasCR = true
  · rcases hbase with ⟨hce, rfl, rfl, rfl, rfl, hir, hc0, rfl, rfl⟩
    have hbt : (x.cardExists && (true && (true && (true && (true &&
        (x.isRequest && ((x.column == 0) && (!false && true)))))))) = true := by
      simp [hce, hir, hc0]
    have hcol1 : eval env (.enumLit "column" "todo") = some (enumV 1) := rfl
    have hinc : eval env (incNat "confirmCount") = some (natV (x.confirmCount + 1)) :=
      eval_add_nat (by rfl) (by rfl)
    by_cases hroom : x.confirmCount + 1 ≤ p "maxConfirm"
    · have hcond : x.cardExists = true ∧ true = true ∧ true = true ∧ true = true ∧
          true = true ∧ x.isRequest = true ∧ x.column = 0 ∧ false = false ∧ true = true ∧
          x.confirmCount + 1 ≤ p "maxConfirm" := ⟨hce, rfl, rfl, rfl, rfl, hir, hc0, rfl, rfl, hroom⟩
      rw [ite_eq_left_of_eq_true _ _ (eq_true hcond)]
      rw [step, findEvent_confirmRequest]
      simp only [confirmRequestEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        boolV, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env confirmRequestEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env confirmRequestEvent.assigns) else none) = _
      rw [hg, hbt]
      simp only [Option.bind_some, ↓reduceIte, confirmRequestEvent, evalAssigns, hcol1, hinc]
      dsimp only [env]
      have h17 : 1 < 7 := by omega
      simp only [fieldTy_column, fieldTy_confirmCount, Ty.conforms, STy.conforms,
        enumSize_column, enumV, natV, h17, hroom, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
      rfl
    · have hnot : ¬(x.cardExists = true ∧ true = true ∧ true = true ∧ true = true ∧
          true = true ∧ x.isRequest = true ∧ x.column = 0 ∧ false = false ∧ true = true ∧
          x.confirmCount + 1 ≤ p "maxConfirm") := fun h => hroom h.2.2.2.2.2.2.2.2.2
      rw [ite_eq_right_of_eq_false _ _ (eq_false hnot)]
      rw [step, findEvent_confirmRequest]
      simp only [confirmRequestEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        boolV, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env confirmRequestEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env confirmRequestEvent.assigns) else none) = none
      rw [hg, hbt]
      simp only [Option.bind_some, ↓reduceIte, confirmRequestEvent, evalAssigns, hcol1, hinc]
      dsimp only [env]
      have h17 : 1 < 7 := by omega
      simp only [fieldTy_column, fieldTy_confirmCount, Ty.conforms, STy.conforms,
        enumSize_column, enumV, natV, h17, hroom, decide_true, decide_false, Option.bind_some, Option.map_some, ↓reduceIte]
      rfl
  · have hnot : ¬(x.cardExists = true ∧ cid = true ∧ revNZ = true ∧ revM = true ∧
        actP = true ∧ x.isRequest = true ∧ x.column = 0 ∧
        hasQ = false ∧ hasCR = true ∧ x.confirmCount + 1 ≤ p "maxConfirm") :=
      fun h => hbase ⟨h.1, h.2.1, h.2.2.1, h.2.2.2.1, h.2.2.2.2.1, h.2.2.2.2.2.1,
        h.2.2.2.2.2.2.1, h.2.2.2.2.2.2.2.1, h.2.2.2.2.2.2.2.2.1⟩
    rw [ite_eq_right_of_eq_false _ _ (eq_false hnot)]
    rw [step, findEvent_confirmRequest]
    simp only [confirmRequestEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      boolV, Option.bind_some, Option.map_some, ↓reduceIte]
    change (eval env confirmRequestEvent.guard).bind (fun g =>
      if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env confirmRequestEvent.assigns) else none) = none
    rw [hg]
    have hbf : (x.cardExists && (cid && (revNZ && (revM && (actP &&
        (x.isRequest && ((x.column == 0) && (!hasQ && hasCR)))))))) = false := by
      cases hce : x.cardExists <;> cases cid <;> cases revNZ <;> cases revM <;> cases actP <;>
        cases hir : x.isRequest <;> cases hc : (x.column == 0) <;> cases hasQ <;> cases hasCR <;>
        simp_all [beq_iff_eq]
    rw [hbf]; rfl

theorem step_checkMoveAppliedToTodo (p : Params) (x : CS) (revAdv : Bool) :
    step M p (enc x) ⟨"checkMoveAppliedToTodo", [boolV revAdv]⟩ =
    if x.cardExists = true ∧ x.column = 1 ∧ revAdv = true ∧ x.isRequest = false then
      some (enc x)
    else none := by
  let env : Env := ⟨M, p, enc x, [("revAdvanced", boolV revAdv)], []⟩
  have hg : eval env checkMoveAppliedToTodoEvent.guard =
      some (boolV (x.cardExists && ((x.column == 1) && (revAdv && !x.isRequest)))) :=
    eval_and_bool (by rfl)
      (eval_and_bool (eval_eq_enum (by rfl) (by rfl))
        (eval_and_bool (by rfl) (eval_not_bool (by rfl))))
  by_cases hcond : x.cardExists = true ∧ x.column = 1 ∧ revAdv = true ∧ x.isRequest = false
  · rw [ite_eq_left_of_eq_true _ _ (eq_true hcond)]
    rw [step, findEvent_checkMoveAppliedToTodo]
    simp only [checkMoveAppliedToTodoEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      boolV, Option.bind_some, Option.map_some, ↓reduceIte]
    change (eval env checkMoveAppliedToTodoEvent.guard).bind (fun g =>
      if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env checkMoveAppliedToTodoEvent.assigns) else none) = _
    rw [hg]
    rcases hcond with ⟨hce, hc1, rfl, hir⟩
    simp only [hce, hc1, hir, beq_self_eq_true, Bool.not_false, Bool.and_self,
      Option.bind_some, ↓reduceIte, checkMoveAppliedToTodoEvent, evalAssigns, Option.map_some]
    rfl
  · rw [ite_eq_right_of_eq_false _ _ (eq_false hcond)]
    rw [step, findEvent_checkMoveAppliedToTodo]
    simp only [checkMoveAppliedToTodoEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      boolV, Option.bind_some, Option.map_some, ↓reduceIte]
    change (eval env checkMoveAppliedToTodoEvent.guard).bind (fun g =>
      if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env checkMoveAppliedToTodoEvent.assigns) else none) = none
    rw [hg]
    have hbf : (x.cardExists && ((x.column == 1) && (revAdv && !x.isRequest))) = false := by
      cases hce : x.cardExists <;> cases hc : (x.column == 1) <;> cases revAdv <;>
        cases hir : x.isRequest <;> simp_all [beq_iff_eq]
    rw [hbf]; rfl

theorem step_assignCard (p : Params) (x : CS)
    (cid assV authOk revM dupA : Bool) :
    step M p (enc x) ⟨"assignCard", [boolV cid, boolV assV, boolV authOk, boolV revM, boolV dupA]⟩ =
    if x.cardExists = true ∧ cid = true ∧ assV = true ∧ authOk = true ∧
        revM = true ∧ dupA = false ∧ x.column ≠ 5 ∧ x.column ≠ 6 then
      some (enc x)
    else none := by
  let env : Env := ⟨M, p, enc x, [
    ("canonicalID", boolV cid), ("assigneeValid", boolV assV),
    ("authAllowed", boolV authOk), ("revisionMatch", boolV revM),
    ("dupAssignee", boolV dupA)], []⟩
  have hg : eval env assignCardEvent.guard =
      some (boolV (x.cardExists && (cid && (assV && (authOk && (revM &&
        (!dupA && ((x.column != 5) && (x.column != 6))))))))) :=
    eval_and_bool (by rfl) (eval_and_bool (by rfl) (eval_and_bool (by rfl)
      (eval_and_bool (by rfl) (eval_and_bool (by rfl)
        (eval_and_bool (eval_not_bool (by rfl)) eval_notFinal)))))
  by_cases hcond : x.cardExists = true ∧ cid = true ∧ assV = true ∧ authOk = true ∧
      revM = true ∧ dupA = false ∧ x.column ≠ 5 ∧ x.column ≠ 6
  · rw [ite_eq_left_of_eq_true _ _ (eq_true hcond)]
    rw [step, findEvent_assignCard]
    simp only [assignCardEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      boolV, Option.bind_some, Option.map_some, ↓reduceIte]
    change (eval env assignCardEvent.guard).bind (fun g =>
      if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env assignCardEvent.assigns) else none) = _
    rw [hg]
    rcases hcond with ⟨hce, rfl, rfl, rfl, rfl, rfl, h5, h6⟩
    have hbt : (x.cardExists && (true && (true && (true && (true &&
        (!false && ((x.column != 5) && (x.column != 6)))))))) = true := by
      simp [hce, bne_iff_ne, h5, h6]
    rw [hbt]
    simp only [Option.bind_some, ↓reduceIte, assignCardEvent, evalAssigns, Option.map_some]
    rfl
  · rw [ite_eq_right_of_eq_false _ _ (eq_false hcond)]
    rw [step, findEvent_assignCard]
    simp only [assignCardEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      boolV, Option.bind_some, Option.map_some, ↓reduceIte]
    change (eval env assignCardEvent.guard).bind (fun g =>
      if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env assignCardEvent.assigns) else none) = none
    rw [hg]
    have hbf : (x.cardExists && (cid && (assV && (authOk && (revM &&
        (!dupA && ((x.column != 5) && (x.column != 6)))))))) = false := by
      cases hce : x.cardExists <;> cases cid <;> cases assV <;> cases authOk <;>
        cases revM <;> cases dupA <;> cases h5 : (x.column != 5) <;>
        cases h6 : (x.column != 6) <;> simp_all [bne_iff_ne]
    rw [hbf]; rfl

theorem step_setDecisionMode (p : Params) (x : CS)
    (cid modeV : Bool) (mode : Nat) (dupDM : Bool) :
    step M p (enc x) ⟨"setDecisionMode", [boolV cid, boolV modeV, enumV mode, boolV dupDM]⟩ =
    if mode < 2 ∧ x.cardExists = true ∧ cid = true ∧ modeV = true ∧
        dupDM = false ∧ x.column ≠ 5 ∧ x.column ≠ 6 then
      some (enc { x with decisionMode := mode })
    else none := by
  by_cases hm : mode < 2
  · let env : Env := ⟨M, p, enc x, [
      ("canonicalID", boolV cid), ("modeValid", boolV modeV),
      ("mode", enumV mode), ("dupDecisionMode", boolV dupDM)], []⟩
    have hg : eval env setDecisionModeEvent.guard =
        some (boolV (x.cardExists && (cid && (modeV && (!dupDM && ((x.column != 5) && (x.column != 6))))))) :=
      eval_and_bool (by rfl) (eval_and_bool (by rfl) (eval_and_bool (by rfl)
        (eval_and_bool (eval_not_bool (by rfl)) eval_notFinal)))
    by_cases hcond : mode < 2 ∧ x.cardExists = true ∧ cid = true ∧ modeV = true ∧
        dupDM = false ∧ x.column ≠ 5 ∧ x.column ≠ 6
    · rw [ite_eq_left_of_eq_true _ _ (eq_true hcond)]
      rw [step, findEvent_setDecisionMode]
      simp only [setDecisionModeEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        enumSize_decisionMode, enumV, boolV, hm, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env setDecisionModeEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env setDecisionModeEvent.assigns) else none) = _
      rw [hg]
      rcases hcond with ⟨_, hce, rfl, rfl, rfl, h5, h6⟩
      have hbt : (x.cardExists && (true && (true && (!false && ((x.column != 5) && (x.column != 6)))))) = true := by
        simp [hce, bne_iff_ne, h5, h6]
      rw [hbt]
      have hmV : eval env (a "mode") = some (enumV mode) := rfl
      simp only [Option.bind_some, ↓reduceIte, setDecisionModeEvent, evalAssigns, hmV]
      dsimp only [env]
      simp only [fieldTy_decisionMode, Ty.conforms, STy.conforms, enumSize_decisionMode,
        enumV, hm, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
      rfl
    · rw [ite_eq_right_of_eq_false _ _ (eq_false hcond)]
      rw [step, findEvent_setDecisionMode]
      simp only [setDecisionModeEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        enumSize_decisionMode, enumV, boolV, hm, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env setDecisionModeEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env setDecisionModeEvent.assigns) else none) = none
      rw [hg]
      have hbf : (x.cardExists && (cid && (modeV && (!dupDM && ((x.column != 5) && (x.column != 6)))))) = false := by
        cases hce : x.cardExists <;> cases cid <;> cases modeV <;> cases dupDM <;>
          cases h5 : (x.column != 5) <;> cases h6 : (x.column != 6) <;> simp_all [bne_iff_ne]
      rw [hbf]; rfl
  · have hnot : ¬(mode < 2 ∧ x.cardExists = true ∧ cid = true ∧ modeV = true ∧
        dupDM = false ∧ x.column ≠ 5 ∧ x.column ≠ 6) := fun h => hm h.1
    rw [ite_eq_right_of_eq_false _ _ (eq_false hnot)]
    rw [step, findEvent_setDecisionMode]
    simp [setDecisionModeEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      enumSize_decisionMode, enumV, boolV, hm]

theorem step_recordDecision (p : Params) (x : CS)
    (cid : Bool) (kind : Nat) (dupDM chV qV aV oV rbV hasAuth authV : Bool) :
    step M p (enc x) ⟨"recordDecision", [boolV cid, enumV kind, boolV dupDM,
      boolV chV, boolV qV, boolV aV, boolV oV, boolV rbV, boolV hasAuth, boolV authV]⟩ =
    if kind < 2 ∧ recordDecisionGuardFn x cid kind dupDM chV qV aV oV rbV hasAuth authV = true ∧
        x.decisionCount + 1 ≤ p "maxDecision" then
      some (enc { x with decisionCount := x.decisionCount + 1 })
    else none := by
  by_cases hk : kind < 2
  · let env : Env := ⟨M, p, enc x, [
      ("canonicalID", boolV cid), ("kind", enumV kind), ("dupDecisionMode", boolV dupDM),
      ("channelValid", boolV chV), ("questionValid", boolV qV), ("answerValid", boolV aV),
      ("optionsValid", boolV oV), ("recordedByValid", boolV rbV),
      ("hasAuthorization", boolV hasAuth), ("authFieldsValid", boolV authV)], []⟩
    have hg : eval env recordDecisionEvent.guard =
        some (boolV (recordDecisionGuardFn x cid kind dupDM chV qV aV oV rbV hasAuth authV)) := by
      dsimp only [recordDecisionEvent, recordDecisionGuardFn, isKind, isMode, f, a]
      exact eval_and_bool (by rfl) (eval_and_bool (by rfl) (eval_and_bool eval_notFinal
        (eval_and_bool (eval_or_bool (eval_eq_enum (by rfl) (by rfl))
            (eval_and_bool (eval_eq_enum (by rfl) (by rfl)) (eval_not_bool (by rfl))))
          (eval_and_bool (by rfl) (eval_and_bool (by rfl) (eval_and_bool (by rfl)
            (eval_and_bool (by rfl) (eval_and_bool (by rfl)
              (eval_or_bool (eval_and_bool (eval_eq_enum (by rfl) (by rfl)) (eval_not_bool (by rfl)))
                (eval_and_bool (eval_eq_enum (by rfl) (by rfl))
                  (eval_and_bool (by rfl) (by rfl))))))))))))
    cases hgf : recordDecisionGuardFn x cid kind dupDM chV qV aV oV rbV hasAuth authV
    · simp only [Bool.false_eq_true, false_and, and_false, ↓reduceIte]
      rw [step, findEvent_recordDecision]
      simp only [recordDecisionEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        enumSize_decisionKind, enumV, boolV, hk, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env recordDecisionEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env recordDecisionEvent.assigns) else none) = none
      rw [hg, hgf]; rfl
    · have hinc : eval env (incNat "decisionCount") = some (natV (x.decisionCount + 1)) :=
        eval_add_nat (by rfl) (by rfl)
      by_cases hroom : x.decisionCount + 1 ≤ p "maxDecision"
      · rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hk, rfl, hroom⟩)]
        rw [step, findEvent_recordDecision]
        simp only [recordDecisionEvent, flag, bindArgs, Ty.conforms, STy.conforms,
          enumSize_decisionKind, enumV, boolV, hk, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
        change (eval env recordDecisionEvent.guard).bind (fun g =>
          if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env recordDecisionEvent.assigns) else none) = _
        rw [hg, hgf]
        simp only [Option.bind_some, ↓reduceIte, recordDecisionEvent, evalAssigns, hinc]
        dsimp only [env]
        simp only [fieldTy_decisionCount, Ty.conforms, STy.conforms, natV,
          hroom, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
        rfl
      · have hnot : ¬(kind < 2 ∧ true = true ∧ x.decisionCount + 1 ≤ p "maxDecision") := fun h => hroom h.2.2
        rw [ite_eq_right_of_eq_false _ _ (eq_false hnot)]
        rw [step, findEvent_recordDecision]
        simp only [recordDecisionEvent, flag, bindArgs, Ty.conforms, STy.conforms,
          enumSize_decisionKind, enumV, boolV, hk, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
        change (eval env recordDecisionEvent.guard).bind (fun g =>
          if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env recordDecisionEvent.assigns) else none) = none
        rw [hg, hgf]
        simp only [Option.bind_some, ↓reduceIte, recordDecisionEvent, evalAssigns, hinc]
        dsimp only [env]
        simp only [fieldTy_decisionCount, Ty.conforms, STy.conforms, natV,
          hroom, decide_false, Option.bind_some, Option.map_some]
        rfl
  · have hnot : ¬(kind < 2 ∧ recordDecisionGuardFn x cid kind dupDM chV qV aV oV rbV hasAuth authV = true ∧
        x.decisionCount + 1 ≤ p "maxDecision") := fun h => hk h.1
    rw [ite_eq_right_of_eq_false _ _ (eq_false hnot)]
    rw [step, findEvent_recordDecision]
    simp [recordDecisionEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      enumSize_decisionKind, enumV, boolV, hk]

/-! ## Accepted event enumeration -/

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = createCardEvent ∨ ev = lifecycleMoveEvent ∨ ev = putDocumentEvent ∨
    ev = confirmRequestEvent ∨ ev = checkMoveAppliedToTodoEvent ∨ ev = assignCardEvent ∨
    ev = setDecisionModeEvent ∨ ev = recordDecisionEvent := by
  simpa [M, cardManagementMachine] using h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ sv tv kv subV dv idf hasReq,
      e = ⟨"createCard", [boolV sv, boolV tv, boolV kv, boolV subV, boolV dv, boolV idf, boolV hasReq]⟩) ∨
    (∃ to, e = ⟨"lifecycleMove", [enumV to]⟩) ∨
    (∃ pm dm uv rm cho wuo ps pk hcd scOk,
      e = ⟨"putDocument", [boolV pm, boolV dm, boolV uv, boolV rm, boolV cho, boolV wuo,
        boolV ps, enumV pk, boolV hcd, boolV scOk]⟩) ∨
    (∃ cid revNZ revM actP hasCR hasQ,
      e = ⟨"confirmRequest", [boolV cid, boolV revNZ, boolV revM, boolV actP, boolV hasCR, boolV hasQ]⟩) ∨
    (∃ revAdv, e = ⟨"checkMoveAppliedToTodo", [boolV revAdv]⟩) ∨
    (∃ cid assV authOk revM dupA,
      e = ⟨"assignCard", [boolV cid, boolV assV, boolV authOk, boolV revM, boolV dupA]⟩) ∨
    (∃ cid modeV mode dupDM,
      e = ⟨"setDecisionMode", [boolV cid, boolV modeV, enumV mode, boolV dupDM]⟩) ∨
    (∃ cid kind dupDM chV qV aV oV rbV hasAuth authV,
      e = ⟨"recordDecision", [boolV cid, enumV kind, boolV dupDM, boolV chV, boolV qV,
        boolV aV, boolV oV, boolV rbV, boolV hasAuth, boolV authV]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨bs, rfl, hl⟩ := args_bools (by simp [createCardEvent, flag]) hb
    match bs, hl with
    | [a1, a2, a3, a4, a5, a6, a7], _ => exact .inl ⟨a1, a2, a3, a4, a5, a6, a7, rfl⟩
  · obtain ⟨v1, vs1, _, rfl, c1, h1, -⟩ := bindArgs_cons hb
    obtain ⟨rfl, -⟩ := bindArgs_nil h1
    obtain ⟨to, rfl, -⟩ := conforms_enum (rfl : M.enumSize "column" = some 7) c1
    exact .inr (.inl ⟨to, rfl⟩)
  · obtain ⟨v1, vs1, _, rfl, c1, h1, -⟩ := bindArgs_cons hb
    obtain ⟨v2, vs2, _, rfl, c2, h2, -⟩ := bindArgs_cons h1
    obtain ⟨v3, vs3, _, rfl, c3, h3, -⟩ := bindArgs_cons h2
    obtain ⟨v4, vs4, _, rfl, c4, h4, -⟩ := bindArgs_cons h3
    obtain ⟨v5, vs5, _, rfl, c5, h5, -⟩ := bindArgs_cons h4
    obtain ⟨v6, vs6, _, rfl, c6, h6, -⟩ := bindArgs_cons h5
    obtain ⟨v7, vs7, _, rfl, c7, h7, -⟩ := bindArgs_cons h6
    obtain ⟨v8, vs8, _, rfl, c8, h8, -⟩ := bindArgs_cons h7
    obtain ⟨bs, rfl, hl⟩ := args_bools (by simp [flag]) h8
    obtain ⟨b1, rfl⟩ := conforms_bool c1
    obtain ⟨b2, rfl⟩ := conforms_bool c2
    obtain ⟨b3, rfl⟩ := conforms_bool c3
    obtain ⟨b4, rfl⟩ := conforms_bool c4
    obtain ⟨b5, rfl⟩ := conforms_bool c5
    obtain ⟨b6, rfl⟩ := conforms_bool c6
    obtain ⟨b7, rfl⟩ := conforms_bool c7
    obtain ⟨pk, rfl, -⟩ := conforms_enum (rfl : M.enumSize "docPathKind" = some 4) c8
    match bs, hl with
    | [b8, b9], _ => exact .inr (.inr (.inl ⟨b1, b2, b3, b4, b5, b6, b7, pk, b8, b9, rfl⟩))
  · obtain ⟨bs, rfl, hl⟩ := args_bools (by simp [confirmRequestEvent, flag]) hb
    match bs, hl with
    | [a1, a2, a3, a4, a5, a6], _ => exact .inr (.inr (.inr (.inl ⟨a1, a2, a3, a4, a5, a6, rfl⟩)))
  · obtain ⟨b, rfl⟩ := args_b hb; exact .inr (.inr (.inr (.inr (.inl ⟨b, rfl⟩))))
  · obtain ⟨bs, rfl, hl⟩ := args_bools (by simp [assignCardEvent, flag]) hb
    match bs, hl with
    | [a1, a2, a3, a4, a5], _ => exact .inr (.inr (.inr (.inr (.inr (.inl ⟨a1, a2, a3, a4, a5, rfl⟩)))))
  · obtain ⟨v1, vs1, _, rfl, c1, h1, -⟩ := bindArgs_cons hb
    obtain ⟨v2, vs2, _, rfl, c2, h2, -⟩ := bindArgs_cons h1
    obtain ⟨v3, vs3, _, rfl, c3, h3, -⟩ := bindArgs_cons h2
    obtain ⟨v4, vs4, _, rfl, c4, h4, -⟩ := bindArgs_cons h3
    obtain ⟨rfl, -⟩ := bindArgs_nil h4
    obtain ⟨b1, rfl⟩ := conforms_bool c1
    obtain ⟨b2, rfl⟩ := conforms_bool c2
    obtain ⟨m, rfl, -⟩ := conforms_enum (rfl : M.enumSize "decisionMode" = some 2) c3
    obtain ⟨b4, rfl⟩ := conforms_bool c4
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨b1, b2, m, b4, rfl⟩))))))
  · obtain ⟨v1, vs1, _, rfl, c1, h1, -⟩ := bindArgs_cons hb
    obtain ⟨v2, vs2, _, rfl, c2, h2, -⟩ := bindArgs_cons h1
    obtain ⟨bs, rfl, hl⟩ := args_bools (by simp [flag]) h2
    obtain ⟨b1, rfl⟩ := conforms_bool c1
    obtain ⟨k, rfl, -⟩ := conforms_enum (rfl : M.enumSize "decisionKind" = some 2) c2
    match bs, hl with
    | [a1, a2, a3, a4, a5, a6, a7, a8], _ =>
      exact .inr (.inr (.inr (.inr (.inr (.inr (.inr ⟨b1, k, a1, a2, a3, a4, a5, a6, a7, a8, rfl⟩))))))

end KanderFormal.Proofs.CardManagement
