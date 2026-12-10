import KanderFormal.Proofs.CardManagementSteps

/-! Safety invariants, domain-guard theorems, and non-empty reachable witnesses
for `Machines.CardManagement` (E1). -/
namespace KanderFormal.Proofs.CardManagement

open KanderFormal KanderFormal.Machines.CardManagement KanderFormal.Proofs.Scalar

/-! ## Inductive safety invariant -/

structure Props (x : CS) : Prop where
  /-- Any request card that has entered an active execution column (`todo`,
  `working`, `review`, or `done`) has at least one recorded confirmation. -/
  requestConfirmed :
    x.cardExists = true → x.isRequest = true →
    (x.column = 1 ∨ x.column = 2 ∨ x.column = 3 ∨ x.column = 4) →
    1 ≤ x.confirmCount
  /-- Before creation, all fields stay at their initial defaults. -/
  nonExistInit :
    x.cardExists = false →
    x.column = 0 ∧ x.isRequest = false ∧ x.decisionMode = 0 ∧
    x.confirmCount = 0 ∧ x.decisionCount = 0

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ x : CS, s = enc x → Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, ?_⟩
  intro x hx
  have h0 : initial M p = enc initCS := rfl
  rw [h0] at hx
  cases enc_inj hx
  exact {
    requestConfirmed := by simp [initCS]
    nonExistInit := by simp [initCS]
  }

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hb⟩ := shape hc
  have P := hp x rfl
  intro y hy
  rcases accepted_cases h with
    ⟨sv, tv, kv, subV, dv, idf, hasReq, rfl⟩ | ⟨to, rfl⟩ |
    ⟨pm, dm, uv, rm, cho, wuo, ps, pk, hcd, scOk, rfl⟩ |
    ⟨cid, revNZ, revM, actP, hasCR, hasQ, rfl⟩ | ⟨revAdv, rfl⟩ |
    ⟨cid, assV, authOk, revM, dupA, rfl⟩ | ⟨cid, modeV, mode, dupDM, rfl⟩ |
    ⟨cid, kind, dupDM, chV, qV, aV, oV, rbV, hasAuth, authV, rfl⟩
  · rw [step_createCard] at h; split at h
    · cases h; cases enc_inj hy
      exact {
        requestConfirmed := by simp [nextCreateCard]
        nonExistInit := by simp [nextCreateCard]
      }
    · cases h
  · rw [step_lifecycleMove] at h; split at h
    · rename_i hg; cases h; cases enc_inj hy
      obtain ⟨hto, hce, hit, hnr⟩ := hg
      refine {
        requestConfirmed := fun _ hir hcol => ?_
        nonExistInit := fun hne => by simp [hce] at hne
      }
      have hsrc : x.column = 1 ∨ x.column = 2 ∨ x.column = 3 ∨ x.column = 4 := by
        have hx7 := hb.col
        rcases hcol with rfl | rfl | rfl | rfl
        · have : x.column = 0 := by
            by_cases hc0 : x.column = 0
            · exact hc0
            · exfalso
              have hcases : x.column = 1 ∨ x.column = 2 ∨ x.column = 3 ∨
                  x.column = 4 ∨ x.column = 5 ∨ x.column = 6 := by omega
              rcases hcases with h | h | h | h | h | h <;>
                simp [inTableFn, h] at hit
          dsimp only at hir
          simp [hir, this] at hnr
        · have hcases : x.column = 0 ∨ x.column = 1 ∨ x.column = 2 ∨ x.column = 3 ∨
              x.column = 4 ∨ x.column = 5 ∨ x.column = 6 := by omega
          rcases hcases with h0 | h1 | h2 | h3 | h4 | h5 | h6
          · simp [inTableFn, h0] at hit
          · exact .inl h1
          · simp [inTableFn, h2] at hit
          · exact .inr (.inr (.inl h3))
          · simp [inTableFn, h4] at hit
          · simp [inTableFn, h5] at hit
          · simp [inTableFn, h6] at hit
        · have hcases : x.column = 0 ∨ x.column = 1 ∨ x.column = 2 ∨ x.column = 3 ∨
              x.column = 4 ∨ x.column = 5 ∨ x.column = 6 := by omega
          rcases hcases with h0 | h1 | h2 | h3 | h4 | h5 | h6
          · simp [inTableFn, h0] at hit
          · simp [inTableFn, h1] at hit
          · exact .inr (.inl h2)
          · simp [inTableFn, h3] at hit
          · simp [inTableFn, h4] at hit
          · simp [inTableFn, h5] at hit
          · simp [inTableFn, h6] at hit
        · have hcases : x.column = 0 ∨ x.column = 1 ∨ x.column = 2 ∨ x.column = 3 ∨
              x.column = 4 ∨ x.column = 5 ∨ x.column = 6 := by omega
          rcases hcases with h0 | h1 | h2 | h3 | h4 | h5 | h6
          · simp [inTableFn, h0] at hit
          · simp [inTableFn, h1] at hit
          · exact .inr (.inl h2)
          · exact .inr (.inr (.inl h3))
          · simp [inTableFn, h4] at hit
          · simp [inTableFn, h5] at hit
          · simp [inTableFn, h6] at hit
      exact P.requestConfirmed hce hir hsrc
    · cases h
  · rw [step_putDocument] at h; split at h
    · cases h; cases enc_inj hy; exact P
    · cases h
  · rw [step_confirmRequest] at h; split at h
    · rename_i hg; cases h; cases enc_inj hy
      exact {
        requestConfirmed := fun _ _ _ => by simp
        nonExistInit := fun hne => by simp [hg.1] at hne
      }
    · cases h
  · rw [step_checkMoveAppliedToTodo] at h; split at h
    · cases h; cases enc_inj hy; exact P
    · cases h
  · rw [step_assignCard] at h; split at h
    · cases h; cases enc_inj hy; exact P
    · cases h
  · rw [step_setDecisionMode] at h; split at h
    · rename_i hg; cases h; cases enc_inj hy
      exact {
        requestConfirmed := P.requestConfirmed
        nonExistInit := fun hne => by simp [hg.2.1] at hne
      }
    · cases h
  · rw [step_recordDecision] at h; split at h
    · rename_i hg; cases h; cases enc_inj hy
      have hce : x.cardExists = true := by
        have hgf := hg.2.1
        cases hx : x.cardExists
        · simp [recordDecisionGuardFn, hx] at hgf
        · rfl
      exact {
        requestConfirmed := P.requestConfirmed
        nonExistInit := fun hne => by simp [hce] at hne
      }
    · cases h

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

/-! ## Core safety theorems -/

/-- Request cards cannot enter `todo` (or any downstream active column
`working`, `review`, `done`) without confirmation:
1. Every reachable request card in `todo`/`working`/`review`/`done` satisfies
   `confirmCount ≥ 1`.
2. Ordinary `lifecycleMove(todo)` from `backlog` is refused on request cards.
3. `checkMoveAppliedToTodo` (`internal/server/project.go:471`) refuses request
   cards even when already in `todo`.
4. `confirmRequest` refuses non-request cards, non-backlog cards, cards with
   open submitter questions, and cards missing `CARD_REVIEW`. -/
theorem request_card_cannot_enter_todo_without_confirm {p : Params} {x : CS} :
    (Reachable M p (enc x) → x.cardExists = true → x.isRequest = true →
      (x.column = 1 ∨ x.column = 2 ∨ x.column = 3 ∨ x.column = 4) → 1 ≤ x.confirmCount) ∧
    (x.isRequest = true → x.column = 0 →
      step M p (enc x) ⟨"lifecycleMove", [enumV 1]⟩ = none) ∧
    (∀ revAdv, x.isRequest = true →
      step M p (enc x) ⟨"checkMoveAppliedToTodo", [boolV revAdv]⟩ = none) ∧
    (∀ cid revNZ revM actP hasCR hasQ,
      (x.isRequest = false ∨ x.column ≠ 0 ∨ hasQ = true ∨ hasCR = false) →
      step M p (enc x) ⟨"confirmRequest", [boolV cid, boolV revNZ, boolV revM,
        boolV actP, boolV hasCR, boolV hasQ]⟩ = none) := by
  refine ⟨?_, ?_, ?_, ?_⟩
  · intro hr hce hir hcol
    exact (reachable_inv hr).2 x rfl |>.requestConfirmed hce hir hcol
  · intro hir hc0
    rw [step_lifecycleMove]; simp [hir, hc0]
  · intro revAdv hir
    rw [step_checkMoveAppliedToTodo]; simp [hir]
  · intro cid revNZ revM actP hasCR hasQ hbad
    rw [step_confirmRequest]
    rcases hbad with h | h | h | h <;> simp [h]

/-- Producer-owned paths, `request.md` on request cards, non-`spec.md` contract
decisions, and `archived` cards are protected against `putDocument`, and
`putDocument` never mutates any managed card-management field. -/
theorem producer_owned_paths_immutable_via_put {p : Params} {x : CS} :
    (∀ pm dm uv rm cho wuo ps hcd scOk,
      step M p (enc x) ⟨"putDocument", [boolV pm, boolV dm, boolV uv, boolV rm,
        boolV cho, boolV wuo, boolV ps, enumV 2, boolV hcd, boolV scOk]⟩ = none) ∧
    (∀ pm dm uv rm cho wuo ps hcd scOk, x.isRequest = true →
      step M p (enc x) ⟨"putDocument", [boolV pm, boolV dm, boolV uv, boolV rm,
        boolV cho, boolV wuo, boolV ps, enumV 1, boolV hcd, boolV scOk]⟩ = none) ∧
    (∀ pm dm uv rm cho wuo ps pk scOk, pk ≠ 0 →
      step M p (enc x) ⟨"putDocument", [boolV pm, boolV dm, boolV uv, boolV rm,
        boolV cho, boolV wuo, boolV ps, enumV pk, boolV true, boolV scOk]⟩ = none) ∧
    (∀ pm dm uv rm cho wuo ps pk hcd scOk, x.column = 5 →
      step M p (enc x) ⟨"putDocument", [boolV pm, boolV dm, boolV uv, boolV rm,
        boolV cho, boolV wuo, boolV ps, enumV pk, boolV hcd, boolV scOk]⟩ = none) ∧
    (∀ pm dm uv rm cho wuo ps pk hcd scOk s',
      step M p (enc x) ⟨"putDocument", [boolV pm, boolV dm, boolV uv, boolV rm,
        boolV cho, boolV wuo, boolV ps, enumV pk, boolV hcd, boolV scOk]⟩ = some s' →
      s' = enc x) := by
  refine ⟨?_, ?_, ?_, ?_, ?_⟩
  · intro pm dm uv rm cho wuo ps hcd scOk
    rw [step_putDocument]; simp [putGuardFn]
  · intro pm dm uv rm cho wuo ps hcd scOk hir
    rw [step_putDocument]; simp [putGuardFn, hir]
  · intro pm dm uv rm cho wuo ps pk scOk hne
    rw [step_putDocument]; simp [putGuardFn, beq_eq_false_iff_ne.mpr hne]
  · intro pm dm uv rm cho wuo ps pk hcd scOk hc5
    rw [step_putDocument]; simp [putGuardFn, hc5]
  · intro pm dm uv rm cho wuo ps pk hcd scOk s' h
    rw [step_putDocument] at h; split at h
    · cases h; rfl
    · cases h

private def decisionWritableQ : QueryDecl :=
  ⟨"decisionWritable", .base .bool, andE (f "exists") notFinal⟩

private def assignableQ : QueryDecl :=
  ⟨"assignable", .base .bool, andE (f "exists") notFinal⟩

/-- Final states (`archived = 5` and `trash = 6`) block `assignCard`,
`setDecisionMode`, `recordDecision` (both `human` and `leader`), and
`lifecycleMove`, and make `decisionWritable` and `assignable` queries `false`. -/
theorem final_states_block_assign_and_decisions {p : Params} {x : CS}
    (hfin : x.column = 5 ∨ x.column = 6) :
    (∀ cid assV authOk revM dupA,
      step M p (enc x) ⟨"assignCard", [boolV cid, boolV assV, boolV authOk, boolV revM, boolV dupA]⟩ = none) ∧
    (∀ cid modeV mode dupDM,
      step M p (enc x) ⟨"setDecisionMode", [boolV cid, boolV modeV, enumV mode, boolV dupDM]⟩ = none) ∧
    (∀ cid kind dupDM chV qV aV oV rbV hasAuth authV,
      step M p (enc x) ⟨"recordDecision", [boolV cid, enumV kind, boolV dupDM,
        boolV chV, boolV qV, boolV aV, boolV oV, boolV rbV, boolV hasAuth, boolV authV]⟩ = none) ∧
    (∀ to, step M p (enc x) ⟨"lifecycleMove", [enumV to]⟩ = none) ∧
    decisionWritableQ ∈ M.queries ∧ evalQuery M p (enc x) decisionWritableQ = some (boolV false) ∧
    assignableQ ∈ M.queries ∧ evalQuery M p (enc x) assignableQ = some (boolV false) := by
  have hnf : ((x.column != 5) && (x.column != 6)) = false := by
    rcases hfin with h | h <;> simp [h]
  refine ⟨?_, ?_, ?_, ?_, by simp [M, cardManagementMachine, decisionWritableQ], ?_,
    by simp [M, cardManagementMachine, assignableQ], ?_⟩
  · intro cid assV authOk revM dupA
    rw [step_assignCard]; rcases hfin with h | h <;> simp [h]
  · intro cid modeV mode dupDM
    rw [step_setDecisionMode]; rcases hfin with h | h <;> simp [h]
  · intro cid kind dupDM chV qV aV oV rbV hasAuth authV
    rw [step_recordDecision]; simp [recordDecisionGuardFn, hnf]
  · intro to
    rw [step_lifecycleMove]
    have hit : inTableFn x.column to = false := by rcases hfin with h | h <;> simp [inTableFn, h]
    simp [hit]
  · simp only [evalQuery, decisionWritableQ]
    rw [eval_and_bool (by rfl) eval_notFinal, hnf]; simp
  · simp only [evalQuery, assignableQ]
    rw [eval_and_bool (by rfl) eval_notFinal, hnf]; simp

/-- Decision mode, authorization symmetry, and three-way duplicate
`DECISION_MODE` compatibility:
1. `recordDecision(leader)` refuses whenever `decisionMode ≠ leader`,
   `dupDecisionMode = true`, `hasAuthorization = false`, or `authFieldsValid = false`.
2. `recordDecision(human)` refuses `hasAuthorization = true`, and succeeds
   when `hasAuthorization = false` (with valid inputs and budget) regardless of
   `decisionMode` or `dupDecisionMode`.
3. `setDecisionMode` refuses `dupDecisionMode = true` or `modeValid = false`. -/
theorem decision_mode_and_auth_symmetry {p : Params} {x : CS} :
    (∀ cid dupDM chV qV aV oV rbV hasAuth authV,
      (x.decisionMode ≠ 0 ∨ dupDM = true ∨ hasAuth = false ∨ authV = false) →
      step M p (enc x) ⟨"recordDecision", [boolV cid, enumV 1, boolV dupDM,
        boolV chV, boolV qV, boolV aV, boolV oV, boolV rbV, boolV hasAuth, boolV authV]⟩ = none) ∧
    (∀ cid dupDM chV qV aV oV rbV authV,
      step M p (enc x) ⟨"recordDecision", [boolV cid, enumV 0, boolV dupDM,
        boolV chV, boolV qV, boolV aV, boolV oV, boolV rbV, boolV true, boolV authV]⟩ = none) ∧
    (∀ dupDM authV,
      x.cardExists = true → x.column ≠ 5 → x.column ≠ 6 →
      x.decisionCount + 1 ≤ p "maxDecision" →
      step M p (enc x) ⟨"recordDecision", [boolV true, enumV 0, boolV dupDM,
        boolV true, boolV true, boolV true, boolV true, boolV true, boolV false, boolV authV]⟩ =
        some (enc { x with decisionCount := x.decisionCount + 1 })) ∧
    (∀ cid modeV mode dupDM,
      (modeV = false ∨ dupDM = true) →
      step M p (enc x) ⟨"setDecisionMode", [boolV cid, boolV modeV, enumV mode, boolV dupDM]⟩ = none) := by
  refine ⟨?_, ?_, ?_, ?_⟩
  · intro cid dupDM chV qV aV oV rbV hasAuth authV hbad
    rw [step_recordDecision]
    rcases hbad with h1 | rfl | rfl | rfl
    · simp [recordDecisionGuardFn, beq_eq_false_iff_ne.mpr h1]
    · simp [recordDecisionGuardFn]
    · simp [recordDecisionGuardFn]
    · simp [recordDecisionGuardFn]
  · intro cid dupDM chV qV aV oV rbV authV
    rw [step_recordDecision]; simp [recordDecisionGuardFn]
  · intro dupDM authV hce h5 h6 hroom
    rw [step_recordDecision]
    have hgf : recordDecisionGuardFn x true 0 dupDM true true true true true false authV = true := by
      simp [recordDecisionGuardFn, hce, bne_iff_ne, h5, h6]
    rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨by decide, hgf, hroom⟩)]
  · intro cid modeV mode dupDM hbad
    rw [step_setDecisionMode]
    rcases hbad with rfl | rfl <;> simp

/-! ## Non-empty reachable witnesses from `initial` -/

private def p2 : Params := fun _ => 2

private theorem reach_init : Reachable M p2 (enc initCS) := by
  have : initial M p2 = enc initCS := rfl
  rw [← this]; exact .init

private def sOrd : CS := nextCreateCard false
private def sReq : CS := nextCreateCard true

private theorem reach_ord : Reachable M p2 (enc sOrd) := by
  have h : step M p2 (enc initCS) ⟨"createCard", [boolV true, boolV true, boolV true,
      boolV true, boolV true, boolV true, boolV false]⟩ = some (enc sOrd) := by
    rw [step_createCard]; decide
  exact .step _ reach_init h

private theorem reach_req : Reachable M p2 (enc sReq) := by
  have h : step M p2 (enc initCS) ⟨"createCard", [boolV true, boolV true, boolV true,
      boolV true, boolV true, boolV true, boolV true]⟩ = some (enc sReq) := by
    rw [step_createCard]; decide
  exact .step _ reach_init h

/-- Reachable witness: a confirmed request card returned to `backlog` via
`todo -> backlog` still refuses `lifecycleMove(todo)`, refuses `checkMoveAppliedToTodo`
while in `todo`, and requires a second `confirmRequest` (`confirmCount = 2`). -/
theorem witness_request_reconfirm_after_backlog_return :
    ∃ sTodo1 sBack sTodo2,
      Reachable M p2 (enc sTodo1) ∧ sTodo1.column = 1 ∧ sTodo1.confirmCount = 1 ∧
      step M p2 (enc sTodo1) ⟨"checkMoveAppliedToTodo", [boolV true]⟩ = none ∧
      Reachable M p2 (enc sBack) ∧ sBack.column = 0 ∧
      step M p2 (enc sBack) ⟨"lifecycleMove", [enumV 1]⟩ = none ∧
      Reachable M p2 (enc sTodo2) ∧ sTodo2.column = 1 ∧ sTodo2.confirmCount = 2 := by
  let sTodo1 : CS := { sReq with column := 1, confirmCount := 1 }
  have h1 : step M p2 (enc sReq) ⟨"confirmRequest", [boolV true, boolV true, boolV true,
      boolV true, boolV true, boolV false]⟩ = some (enc sTodo1) := by
    rw [step_confirmRequest]; decide
  have hr1 : Reachable M p2 (enc sTodo1) := .step _ reach_req h1
  let sBack : CS := { sTodo1 with column := 0 }
  have h2 : step M p2 (enc sTodo1) ⟨"lifecycleMove", [enumV 0]⟩ = some (enc sBack) := by
    rw [step_lifecycleMove]; decide
  have hr2 : Reachable M p2 (enc sBack) := .step _ hr1 h2
  let sTodo2 : CS := { sBack with column := 1, confirmCount := 2 }
  have h3 : step M p2 (enc sBack) ⟨"confirmRequest", [boolV true, boolV true, boolV true,
      boolV true, boolV true, boolV false]⟩ = some (enc sTodo2) := by
    rw [step_confirmRequest]; decide
  have hr3 : Reachable M p2 (enc sTodo2) := .step _ hr2 h3
  exact ⟨sTodo1, sBack, sTodo2, hr1, by decide, by decide,
    by rw [step_checkMoveAppliedToTodo]; decide,
    hr2, by decide, by rw [step_lifecycleMove]; decide,
    hr3, by decide, by decide⟩

/-- Reachable witness: `archived` is reachable from `initial` and blocks
`putDocument`, `assignCard`, `setDecisionMode`, and `recordDecision`. -/
theorem witness_reachable_archived :
    ∃ sArch, Reachable M p2 (enc sArch) ∧ sArch.cardExists = true ∧ sArch.column = 5 ∧
      step M p2 (enc sArch) ⟨"putDocument", [boolV true, boolV true, boolV true, boolV true,
        boolV true, boolV true, boolV true, enumV 0, boolV false, boolV true]⟩ = none := by
  let sArch : CS := { sOrd with column := 5 }
  have h : step M p2 (enc sOrd) ⟨"lifecycleMove", [enumV 5]⟩ = some (enc sArch) := by
    rw [step_lifecycleMove]; decide
  exact ⟨sArch, .step _ reach_ord h, by decide, by decide, by rw [step_putDocument]; decide⟩

/-- Reachable witness: `trash` is reachable from `initial` (where `assignCard`,
`setDecisionMode`, and `recordDecision` are all blocked, while `putDocument`
remains permitted per `CardLifecycle`). -/
theorem witness_reachable_trash :
    ∃ sTrash, Reachable M p2 (enc sTrash) ∧ sTrash.cardExists = true ∧ sTrash.column = 6 ∧
      step M p2 (enc sTrash) ⟨"assignCard", [boolV true, boolV true, boolV true, boolV true, boolV false]⟩ = none ∧
      step M p2 (enc sTrash) ⟨"putDocument", [boolV true, boolV true, boolV true, boolV true,
        boolV true, boolV true, boolV true, enumV 3, boolV false, boolV true]⟩ = some (enc sTrash) := by
  let sTrash : CS := { sOrd with column := 6 }
  have h : step M p2 (enc sOrd) ⟨"lifecycleMove", [enumV 6]⟩ = some (enc sTrash) := by
    rw [step_lifecycleMove]; decide
  exact ⟨sTrash, .step _ reach_ord h, by decide, by decide,
    by rw [step_assignCard]; decide, by rw [step_putDocument]; decide⟩

/-- Reachable witness: `request.md` is accepted on an ordinary card and refused
on a request card. -/
theorem witness_ordinary_card_allows_request_md :
    Reachable M p2 (enc sOrd) ∧
    step M p2 (enc sOrd) ⟨"putDocument", [boolV true, boolV true, boolV true, boolV true,
      boolV true, boolV true, boolV true, enumV 1, boolV false, boolV true]⟩ = some (enc sOrd) ∧
    Reachable M p2 (enc sReq) ∧
    step M p2 (enc sReq) ⟨"putDocument", [boolV true, boolV true, boolV true, boolV true,
      boolV true, boolV true, boolV true, enumV 1, boolV false, boolV true]⟩ = none :=
  ⟨reach_ord, by rw [step_putDocument]; decide, reach_req, by rw [step_putDocument]; decide⟩

/-- Reachable witness: `decisionMode = assignee` (`1`) is reachable from
`initial`; in `assignee` mode, `leader` decisions are refused while `human`
decisions still succeed (including when `dupDecisionMode = true`). -/
theorem witness_reachable_assignee_mode :
    ∃ sAss sDec,
      Reachable M p2 (enc sAss) ∧ sAss.decisionMode = 1 ∧
      step M p2 (enc sAss) ⟨"recordDecision", [boolV true, enumV 1, boolV false,
        boolV true, boolV true, boolV true, boolV true, boolV true, boolV true, boolV true]⟩ = none ∧
      Reachable M p2 (enc sDec) ∧ sDec.decisionCount = 1 := by
  let sAss : CS := { sOrd with decisionMode := 1 }
  have h1 : step M p2 (enc sOrd) ⟨"setDecisionMode", [boolV true, boolV true, enumV 1, boolV false]⟩ =
      some (enc sAss) := by
    rw [step_setDecisionMode]; decide
  have hr1 : Reachable M p2 (enc sAss) := .step _ reach_ord h1
  let sDec : CS := { sAss with decisionCount := 1 }
  have h2 : step M p2 (enc sAss) ⟨"recordDecision", [boolV true, enumV 0, boolV true,
      boolV true, boolV true, boolV true, boolV true, boolV true, boolV false, boolV false]⟩ =
      some (enc sDec) := by
    rw [step_recordDecision]; decide
  exact ⟨sAss, sDec, hr1, by decide, by rw [step_recordDecision]; decide, .step _ hr1 h2, by decide⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``request_card_cannot_enter_todo_without_confirm,
  ``producer_owned_paths_immutable_via_put,
  ``final_states_block_assign_and_decisions,
  ``decision_mode_and_auth_symmetry,
  ``witness_request_reconfirm_after_backlog_return,
  ``witness_reachable_archived,
  ``witness_reachable_trash,
  ``witness_ordinary_card_allows_request_md,
  ``witness_reachable_assignee_mode
]

end KanderFormal.Proofs.CardManagement
