import KanderFormal.Proofs.CardManagementSteps

namespace KanderFormal.Proofs.CardManagement

open KanderFormal KanderFormal.Machines.CardManagement KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

structure Props (x : CS) : Prop where
  requestConfirmed :
    x.cardExists = true → x.isRequest = true →
    (x.column = 1 ∨ x.column = 2 ∨ x.column = 3 ∨ x.column = 4) →
    1 ≤ x.confirmCount
  nonExistInit :
    x.cardExists = false →
    x.column = 0 ∧ x.isRequest = false ∧ x.decisionMode = 0 ∧
    x.confirmCount = 0 ∧ x.decisionCount = 0

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ x : CS, s = enc x → Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun x hx => ?_⟩
  have h0 : initial M p = enc initCS := rfl
  cases enc_inj (hx.symm.trans h0)
  props_close [initCS]

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hb⟩ := shape hc
  have P := hp x rfl
  intro y hy; subst hy
  rcases accepted_cases h with
    ⟨sv, tv, kv, subV, dv, idf, hasReq, rfl⟩ | ⟨to, rfl⟩ |
    ⟨pm, dm, uv, rm, cho, wuo, ps, pk, hcd, scOk, rfl⟩ |
    ⟨cid, revNZ, revM, actP, hasCR, hasQ, rfl⟩ | ⟨revAdv, rfl⟩ |
    ⟨cid, assV, authOk, revM, dupA, rfl⟩ | ⟨cid, modeV, mode, dupDM, rfl⟩ |
    ⟨cid, kind, dupDM, chV, qV, aV, oV, rbV, hasAuth, authV, rfl⟩
  · unpack_step step_createCard at h; props_close [nextCreateCard]
  · unpack_step step_lifecycleMove at h with hg
    obtain ⟨_, hce, hit, hnr⟩ := hg
    refine ⟨fun _ hir hcol => P.requestConfirmed hce hir ?_, fun hne => by simp [hce] at hne⟩
    dsimp only at hir hcol
    rcases hcol with rfl | rfl | rfl | rfl <;> split_fin hb.col with hsrc <;>
      first | (simp [inTableFn, hsrc] at hit; done) | (simp [hir, hsrc] at hnr; done) | omega
  · unpack_step step_putDocument at h; exact P
  · unpack_step step_confirmRequest at h with hg
    exact ⟨fun _ _ _ => by simp, fun hne => by simp [hg.1] at hne⟩
  · unpack_step step_checkMoveAppliedToTodo at h; exact P
  · unpack_step step_assignCard at h; exact P
  · unpack_step step_setDecisionMode at h with hg
    exact ⟨P.requestConfirmed, fun hne => by simp [hg.2.1] at hne⟩
  · unpack_step step_recordDecision at h with hg
    have hce : x.cardExists = true := by
      have hgf := hg.2.1; cases hx : x.cardExists <;> simp_all [recordDecisionGuardFn]
    exact ⟨P.requestConfirmed, fun hne => by simp [hce] at hne⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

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
  refine ⟨fun hr hce hir hcol => ((reachable_inv hr).2 x rfl).requestConfirmed hce hir hcol,
    fun hir hc0 => by rw [step_lifecycleMove]; simp [hir, hc0],
    fun _ hir => by rw [step_checkMoveAppliedToTodo]; simp [hir],
    fun _ _ _ _ _ _ hbad => by rw [step_confirmRequest]; rcases hbad with h | h | h | h <;> simp [h]⟩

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
  refine ⟨fun _ _ _ _ _ _ _ _ _ => by rw [step_putDocument]; simp [putGuardFn],
    fun _ _ _ _ _ _ _ _ _ hir => by rw [step_putDocument]; simp [putGuardFn, hir],
    fun _ _ _ _ _ _ _ _ _ hne => by rw [step_putDocument]; simp [putGuardFn, beq_eq_false_iff_ne.mpr hne],
    fun _ _ _ _ _ _ _ _ _ _ hc5 => by rw [step_putDocument]; simp [putGuardFn, hc5],
    fun _ _ _ _ _ _ _ _ _ _ _ h => by rw [step_putDocument] at h; exact (ite_some h).2.symm⟩

private def decisionWritableQ : QueryDecl :=
  ⟨"decisionWritable", .base .bool, andE (f "exists") notFinal⟩

private def assignableQ : QueryDecl :=
  ⟨"assignable", .base .bool, andE (f "exists") notFinal⟩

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
  have hnf : ((x.column != 5) && (x.column != 6)) = false := by rcases hfin with h | h <;> simp [h]
  refine ⟨fun _ _ _ _ _ => by rw [step_assignCard]; rcases hfin with h | h <;> simp [h],
    fun _ _ _ _ => by rw [step_setDecisionMode]; rcases hfin with h | h <;> simp [h],
    fun _ _ _ _ _ _ _ _ _ _ => by rw [step_recordDecision]; simp [recordDecisionGuardFn, hnf],
    fun to => by rw [step_lifecycleMove]; have : inTableFn x.column to = false := (by rcases hfin with h | h <;> simp [inTableFn, h]); simp [this],
    by simp [M, cardManagementMachine, decisionWritableQ],
    by kander_step_simp [enc, decisionWritableQ]; rcases hfin with h | h <;> simp [h],
    by simp [M, cardManagementMachine, assignableQ],
    by kander_step_simp [enc, assignableQ]; rcases hfin with h | h <;> simp [h]⟩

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
  refine ⟨?_, fun _ _ _ _ _ _ _ _ => by rw [step_recordDecision]; simp [recordDecisionGuardFn], ?_, ?_⟩
  · intro _ _ _ _ _ _ _ _ _ hbad
    rw [step_recordDecision]
    rcases hbad with h1 | rfl | rfl | rfl
    · simp [recordDecisionGuardFn, beq_eq_false_iff_ne.mpr h1]
    · simp [recordDecisionGuardFn]
    · simp [recordDecisionGuardFn]
    · simp [recordDecisionGuardFn]
  · intro dupDM authV hce h5 h6 hroom
    rw [step_recordDecision]
    have hgf : recordDecisionGuardFn x true 0 dupDM true true true true true false authV = true := by
      simp [recordDecisionGuardFn, hce, bne_iff_ne, h5, h6]
    rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨by decide, hgf, hroom⟩)]
  · intro _ _ _ _ hbad; rw [step_setDecisionMode]; rcases hbad with rfl | rfl <;> simp

private def p2 : Params := fun _ => 2

private theorem reach_init : Reachable M p2 (enc initCS) := by
  have : initial M p2 = enc initCS := rfl; rw [← this]; exact .init

private def sOrd : CS := nextCreateCard false
private def sReq : CS := nextCreateCard true

private theorem reach_ord : Reachable M p2 (enc sOrd) :=
  .step ⟨"createCard", [boolV true, boolV true, boolV true, boolV true, boolV true, boolV true, boolV false]⟩
    reach_init (by rw [step_createCard]; decide)

private theorem reach_req : Reachable M p2 (enc sReq) :=
  .step ⟨"createCard", [boolV true, boolV true, boolV true, boolV true, boolV true, boolV true, boolV true]⟩
    reach_init (by rw [step_createCard]; decide)

theorem witness_request_reconfirm_after_backlog_return :
    ∃ sTodo1 sBack sTodo2,
      Reachable M p2 (enc sTodo1) ∧ sTodo1.column = 1 ∧ sTodo1.confirmCount = 1 ∧
      step M p2 (enc sTodo1) ⟨"checkMoveAppliedToTodo", [boolV true]⟩ = none ∧
      Reachable M p2 (enc sBack) ∧ sBack.column = 0 ∧
      step M p2 (enc sBack) ⟨"lifecycleMove", [enumV 1]⟩ = none ∧
      Reachable M p2 (enc sTodo2) ∧ sTodo2.column = 1 ∧ sTodo2.confirmCount = 2 := by
  let sTodo1 : CS := { sReq with column := 1, confirmCount := 1 }
  have hr1 : Reachable M p2 (enc sTodo1) :=
    .step ⟨"confirmRequest", [boolV true, boolV true, boolV true, boolV true, boolV true, boolV false]⟩
      reach_req (by rw [step_confirmRequest]; decide)
  let sBack : CS := { sTodo1 with column := 0 }
  have hr2 : Reachable M p2 (enc sBack) :=
    .step ⟨"lifecycleMove", [enumV 0]⟩ hr1 (by rw [step_lifecycleMove]; decide)
  let sTodo2 : CS := { sBack with column := 1, confirmCount := 2 }
  have hr3 : Reachable M p2 (enc sTodo2) :=
    .step ⟨"confirmRequest", [boolV true, boolV true, boolV true, boolV true, boolV true, boolV false]⟩
      hr2 (by rw [step_confirmRequest]; decide)
  exact ⟨sTodo1, sBack, sTodo2, hr1, rfl, rfl,
    by rw [step_checkMoveAppliedToTodo]; decide,
    hr2, rfl, by rw [step_lifecycleMove]; decide, hr3, rfl, rfl⟩

theorem witness_reachable_archived :
    ∃ sArch, Reachable M p2 (enc sArch) ∧ sArch.cardExists = true ∧ sArch.column = 5 ∧
      step M p2 (enc sArch) ⟨"putDocument", [boolV true, boolV true, boolV true, boolV true,
        boolV true, boolV true, boolV true, enumV 0, boolV false, boolV true]⟩ = none :=
  ⟨{ sOrd with column := 5 }, .step ⟨"lifecycleMove", [enumV 5]⟩ reach_ord (by rw [step_lifecycleMove]; decide),
    rfl, rfl, by rw [step_putDocument]; decide⟩

theorem witness_reachable_trash :
    ∃ sTrash, Reachable M p2 (enc sTrash) ∧ sTrash.cardExists = true ∧ sTrash.column = 6 ∧
      step M p2 (enc sTrash) ⟨"assignCard", [boolV true, boolV true, boolV true, boolV true, boolV false]⟩ = none ∧
      step M p2 (enc sTrash) ⟨"putDocument", [boolV true, boolV true, boolV true, boolV true,
        boolV true, boolV true, boolV true, enumV 3, boolV false, boolV true]⟩ = some (enc sTrash) :=
  ⟨{ sOrd with column := 6 }, .step ⟨"lifecycleMove", [enumV 6]⟩ reach_ord (by rw [step_lifecycleMove]; decide),
    rfl, rfl, by rw [step_assignCard]; decide, by rw [step_putDocument]; decide⟩

theorem witness_ordinary_card_allows_request_md :
    Reachable M p2 (enc sOrd) ∧
    step M p2 (enc sOrd) ⟨"putDocument", [boolV true, boolV true, boolV true, boolV true,
      boolV true, boolV true, boolV true, enumV 1, boolV false, boolV true]⟩ = some (enc sOrd) ∧
    Reachable M p2 (enc sReq) ∧
    step M p2 (enc sReq) ⟨"putDocument", [boolV true, boolV true, boolV true, boolV true,
      boolV true, boolV true, boolV true, enumV 1, boolV false, boolV true]⟩ = none :=
  ⟨reach_ord, by rw [step_putDocument]; decide, reach_req, by rw [step_putDocument]; decide⟩

theorem witness_reachable_assignee_mode :
    ∃ sAss sDec,
      Reachable M p2 (enc sAss) ∧ sAss.decisionMode = 1 ∧
      step M p2 (enc sAss) ⟨"recordDecision", [boolV true, enumV 1, boolV false,
        boolV true, boolV true, boolV true, boolV true, boolV true, boolV true, boolV true]⟩ = none ∧
      Reachable M p2 (enc sDec) ∧ sDec.decisionCount = 1 := by
  let sAss : CS := { sOrd with decisionMode := 1 }
  have hr1 : Reachable M p2 (enc sAss) :=
    .step ⟨"setDecisionMode", [boolV true, boolV true, enumV 1, boolV false]⟩
      reach_ord (by rw [step_setDecisionMode]; decide)
  let sDec : CS := { sAss with decisionCount := 1 }
  have hr2 : Reachable M p2 (enc sDec) :=
    .step ⟨"recordDecision", [boolV true, enumV 0, boolV true, boolV true, boolV true, boolV true, boolV true,
      boolV true, boolV false, boolV false]⟩ hr1 (by rw [step_recordDecision]; decide)
  exact ⟨sAss, sDec, hr1, rfl, by rw [step_recordDecision]; decide, hr2, rfl⟩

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
