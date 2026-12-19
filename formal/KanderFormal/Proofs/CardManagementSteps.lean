import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.CardManagement

namespace KanderFormal.Proofs.CardManagement

open KanderFormal KanderFormal.Machines.CardManagement KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M : Machine := cardManagementMachine

theorem wellTyped : M.wellTyped = true := by decide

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
  col     : x.column < 8
  mode    : x.decisionMode < 2
  confirm : x.confirmCount ≤ p "maxConfirm"
  dec     : x.decisionCount ≤ p "maxDecision"

theorem enc_inj {x y : CS} (h : enc x = enc y) : x = y := by prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x : CS, s = enc x ∧ Bounds p x := by prove_shape

theorem eval_and_bool {env : Env} {e1 e2 : Expr} {b1 b2 : Bool}
    (h1 : eval env e1 = some (boolV b1)) (h2 : eval env e2 = some (boolV b2)) :
    eval env (andE e1 e2) = some (boolV (b1 && b2)) := by
  simp [andE, eval, h1, h2, boolAnd, boolV]

theorem eval_notFinal {p : Params} {x : CS} {args : List (String × Val)} :
    eval ⟨M, p, enc x, args, []⟩ notFinal = some (boolV ((x.column != 5) && (x.column != 6))) := by
  kander_step_simp [enc]; grind

def inTableFn (c to : Nat) : Bool :=
  ((c == 0) && ((to == 1) || ((to == 5) || (to == 6)))) ||
  (((c == 1) && ((to == 0) || ((to == 2) || ((to == 5) || (to == 6))))) ||
  (((c == 2) && ((to == 7) || ((to == 3) || ((to == 4) || ((to == 5) || (to == 6)))))) ||
  (((c == 3) && ((to == 2) || ((to == 4) || ((to == 5) || (to == 6))))) ||
  (((c == 4) && ((to == 5) || (to == 6))) ||
  (((c == 7) && ((to == 5) || (to == 6))) || false)))))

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

theorem step_createCard (p : Params) (x : CS)
    (sv tv kv subV dv idf hasReq : Bool) :
    step M p (enc x) ⟨"createCard", [boolV sv, boolV tv, boolV kv, boolV subV,
      boolV dv, boolV idf, boolV hasReq]⟩ =
    if x.cardExists = false ∧ sv = true ∧ tv = true ∧ kv = true ∧
        subV = true ∧ dv = true ∧ idf = true then
      some (enc (nextCreateCard hasReq))
    else none := by
  kander_step_simp [enc, nextCreateCard]

theorem step_lifecycleMove (p : Params) (x : CS) (to : Nat) :
    step M p (enc x) ⟨"lifecycleMove", [enumV to]⟩ =
    if to < 8 ∧ x.cardExists = true ∧ inTableFn x.column to = true ∧
        !(x.isRequest && (x.column == 0) && (to == 1)) = true then
      some (enc { x with column := to })
    else none := by
  kander_step_simp [enc, inTableFn]; ite_close

theorem step_putDocument (p : Params) (x : CS)
    (pm dm uv rm cho wuo ps : Bool) (pk : Nat) (hcd scOk : Bool) :
    step M p (enc x) ⟨"putDocument", [boolV pm, boolV dm, boolV uv, boolV rm,
      boolV cho, boolV wuo, boolV ps, enumV pk, boolV hcd, boolV scOk]⟩ =
    if pk < 4 ∧ putGuardFn x pm dm uv rm cho wuo ps pk hcd scOk = true then
      some (enc x)
    else none := by
  kander_step_simp [enc, putGuardFn]

theorem step_confirmRequest (p : Params) (x : CS)
    (cid revNZ revM actP hasCR hasQ : Bool) :
    step M p (enc x) ⟨"confirmRequest", [boolV cid, boolV revNZ, boolV revM,
      boolV actP, boolV hasCR, boolV hasQ]⟩ =
    if x.cardExists = true ∧ cid = true ∧ revNZ = true ∧ revM = true ∧
        actP = true ∧ x.isRequest = true ∧ x.column = 0 ∧
        hasQ = false ∧ hasCR = true ∧ x.confirmCount + 1 ≤ p "maxConfirm" then
      some (enc { x with column := 1, confirmCount := x.confirmCount + 1 })
    else none := by
  kander_step_simp [enc]

theorem step_checkMoveAppliedToTodo (p : Params) (x : CS) (revAdv : Bool) :
    step M p (enc x) ⟨"checkMoveAppliedToTodo", [boolV revAdv]⟩ =
    if x.cardExists = true ∧ x.column = 1 ∧ revAdv = true ∧ x.isRequest = false then
      some (enc x)
    else none := by
  kander_step_simp [enc]

theorem step_assignCard (p : Params) (x : CS)
    (cid assV authOk revM dupA : Bool) :
    step M p (enc x) ⟨"assignCard", [boolV cid, boolV assV, boolV authOk, boolV revM, boolV dupA]⟩ =
    if x.cardExists = true ∧ cid = true ∧ assV = true ∧ authOk = true ∧
        revM = true ∧ dupA = false ∧ x.column ≠ 5 ∧ x.column ≠ 6 then
      some (enc x)
    else none := by
  kander_step_simp [enc]

theorem step_setDecisionMode (p : Params) (x : CS)
    (cid modeV : Bool) (mode : Nat) (dupDM : Bool) :
    step M p (enc x) ⟨"setDecisionMode", [boolV cid, boolV modeV, enumV mode, boolV dupDM]⟩ =
    if mode < 2 ∧ x.cardExists = true ∧ cid = true ∧ modeV = true ∧
        dupDM = false ∧ x.column ≠ 5 ∧ x.column ≠ 6 then
      some (enc { x with decisionMode := mode })
    else none := by
  kander_step_simp [enc]; ite_close

theorem step_recordDecision (p : Params) (x : CS)
    (cid : Bool) (kind : Nat) (dupDM chV qV aV oV rbV hasAuth authV : Bool) :
    step M p (enc x) ⟨"recordDecision", [boolV cid, enumV kind, boolV dupDM,
      boolV chV, boolV qV, boolV aV, boolV oV, boolV rbV, boolV hasAuth, boolV authV]⟩ =
    if kind < 2 ∧ recordDecisionGuardFn x cid kind dupDM chV qV aV oV rbV hasAuth authV = true ∧
        x.decisionCount + 1 ≤ p "maxDecision" then
      some (enc { x with decisionCount := x.decisionCount + 1 })
    else none := by
  kander_step_simp [enc, recordDecisionGuardFn]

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
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

end KanderFormal.Proofs.CardManagement
