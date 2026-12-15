import KanderFormal.Proofs.ResidualProgressSuffix
import KanderFormal.Proofs.ProofKit

namespace KanderFormal.Proofs.ResidualProgressInvariant

open KanderFormal ResidualLedger ResidualEffective CompletionEvidence ResidualLedgerModel
open WorkflowProgress WorkflowRecords JointReviewProgress ResidualProgress
open ResidualProgressWrap ResidualProgressSuffix ProofKit

private theorem boardCoherent_nonTerminal {b b' : WorkflowProgress.Board}
    (h : NonTerminalBoardStep b b') (hc : boardCoherent b) : boardCoherent b' :=
  match h with
  | .openPlan _ hLive _ => hLive
  | .publish _ | .close _ | .seal _ | .repeatPart _ _ _ | .expireUpload | .refreshUpload _ _ _ _ _ => hc
  | .reserve _ _ => ⟨hc, .initial⟩
  | .startUpload _ hOrd => ⟨hc, hOrd⟩
  | .storePart _ _ => by simpa [boardCoherent, List.append_assoc] using hc
  | .claimUpload _ _ _ => ⟨by simpa [boardCoherent] using hc.1, .initial⟩
  | .transport op ok => ⟨hc.1, GroupPushRecovery.transfer_reachable hc.2 op ok⟩
  | .applyReceived ok =>
    let midSnap : GroupPushRecovery.Snapshot := {GroupPushRecovery.start with phase := GroupPushRecovery.Phase.pushing}
    ⟨by decide, GroupPushRecovery.transfer_reachable (.step (t := midSnap) .initial .intent (by decide +kernel)) .push ok⟩
  | .receipts _ | .receiveOld | .takeover _ | .race _ | .replacementReceipt _ => trivial

private theorem nonTerminal_no_wrap_window {b b' : WorkflowProgress.Board}
    (h : NonTerminalBoardStep b b') (isJoint : Bool) (i : Nat) :
    ¬ wrapGrantWindow (if isJoint then .jointReview (.delivery b) else .singleBatch b) i := by
  cases h <;> cases isJoint <;> intro hw <;> cases hw

private theorem nonDelivery_col_eq {j1 j2 : JointReviewProgress.JointState}
    (h1 : ∀ b, j1 ≠ .delivery b) (h2 : ∀ b, j2 ≠ .delivery b)
    (hg : JointReviewProgress.goals j1 = JointReviewProgress.goals j2) (i : Nat) :
    memberColOfCore (.jointReview j2) i = memberColOfCore (.jointReview j1) i := by
  cases j1 with
  | delivery b => exact absurd rfl (h1 b)
  | _ => cases j2 with
    | delivery b => exact absurd rfl (h2 b)
    | _ => simp only [memberColOfCore, ← hg]

private theorem nonDelivery_no_wrap_window {j : JointReviewProgress.JointState}
    (hPre : ∀ b, j ≠ .delivery b) (i : Nat) : ¬ wrapGrantWindow (.jointReview j) i := by
  cases j with
  | delivery b => exact absurd rfl (hPre b)
  | _ => intro h; cases h

theorem joint_pre_delivery_coherent_and_col {j j' : JointReviewProgress.JointState}
    (hPre : ∀ b, j ≠ .delivery b) (hj : JointReviewProgress.JointStep j j') :
    coreCoherent (.jointReview j') ∧
    (∀ i, memberColOfCore (.jointReview j') i = memberColOfCore (.jointReview j) i) := by
  have hGoals := JointReviewProgress.step_preserves_intent hj
  cases hj with
  | deliverStep _ => exact absurd rfl (hPre _)
  | reserveDirect _ _ _ _ _ hLive | claimPagedUpload _ _ _ _ _ _ _ _ _ hLive =>
    exact ⟨⟨hLive, .initial⟩, fun i => by simp [memberColOfCore, memberColOfBoard, JointReviewProgress.goals]⟩
  | _ => exact ⟨trivial, fun i => nonDelivery_col_eq hPre (fun _ h => by cases h) hGoals i⟩

private theorem wrapStep_not_from_done (w' : WorkflowRecords.Wrap) :
    WorkflowRecords.wrapStep .done w' = false := by cases w' <;> decide

private theorem if_bool_none_eq_some {α : Type} {b : Bool} {body : Option α} {x : α}
    (h : (if b = true then none else body) = some x) : b = false ∧ body = some x := by
  cases b with
  | true => simp at h
  | false => exact ⟨rfl, by simpa using h⟩

private theorem recordResidualsStep_preserves_meta {l l' : ProjectLedger}
    {tid gid : String} {grant noneFlag : Bool} {cats : List Nat} {cur : List LedgerItem}
    (hRec : recordResidualsStep l tid gid grant noneFlag cats = some (l', cur))
    (hV : (cardOrInit l tid).taskID = tid ∧ 0 < (cardOrInit l tid).next ∧ (cardOrInit l tid).next < uint64Limit) :
    l'.boardCards = l.boardCards ∧ (∀ x, x ≠ tid → l'.cards x = l.cards x) ∧
    ((cardOrInit l' tid).taskID = tid ∧ 0 < (cardOrInit l' tid).next ∧ (cardOrInit l' tid).next < uint64Limit) := by
  unfold recordResidualsStep at hRec
  cases hbc : l.boardCards tid with
  | none => rw [hbc] at hRec; cases hRec
  | some col =>
    rw [hbc] at hRec; dsimp only at hRec
    obtain ⟨hNotRoom, h6⟩ := if_bool_none_eq_some (if_bool_none_eq_some (if_bool_none_eq_some
      (if_bool_none_eq_some (if_bool_none_eq_some (if_bool_none_eq_some hRec).2).2).2).2).2
    injection h6 with hEq; have hs' := congrArg Prod.fst hEq; subst hs'
    have hR : counterRoomSteps (cardOrInit l tid).next cats.length = true := by
      cases hcr : counterRoomSteps (cardOrInit l tid).next cats.length <;> simp_all
    rw [counterRoomSteps_iff _ _ hV.2.2] at hR
    have hLt : (cardOrInit l tid).next + cats.length < uint64Limit := of_decide_eq_true hR
    refine ⟨rfl, fun x hx => by simp [updateMap, hx], ?_⟩
    simp only [cardOrInit, updateMap, ↓reduceIte]
    have hT := hV.1; have hPos := hV.2.1; simp only [cardOrInit] at hT hPos hLt
    exact ⟨hT, by omega, hLt⟩

private theorem appendReviewDisps_preserves_valid (tid gid : String) (seq seq' : Nat)
    (c c' : CardLedger) (disps : List ReviewDispInput)
    (hApp : appendReviewDisps tid gid seq c disps = some (seq', c'))
    (hV : c.taskID = tid ∧ 0 < c.next ∧ c.next < uint64Limit) :
    c'.taskID = tid ∧ 0 < c'.next ∧ c'.next < uint64Limit := by
  induction disps generalizing seq c with
  | nil => simp only [appendReviewDisps, Option.some.injEq, Prod.mk.injEq] at hApp; exact hApp.2 ▸ hV
  | cons d rest ih =>
    unfold appendReviewDisps at hApp
    cases hcat : reviewCategoryOf d with
    | none => rw [hcat] at hApp; exact ih seq c hApp hV
    | some cat =>
      rw [hcat] at hApp
      by_cases hDup : hasReviewSnapshot c.items d.runID d.findingID = true
      · simp only [hDup, ↓reduceIte] at hApp; exact ih seq c hApp hV
      · simp only [hDup, Bool.false_eq_true, ↓reduceIte] at hApp
        by_cases hRoom : (ResidualLedger.counterWritable64 seq && ResidualLedger.counterWritable64 c.next) = true
        · simp only [hRoom, ↓reduceIte] at hApp
          have hNw : ResidualLedger.counterWritable64 c.next = true := ((Bool.and_eq_true _ _).mp hRoom).2
          rw [ResidualLedger.checkCounter_uint64_iff c.next hV.2.2] at hNw
          exact ih (seq + 1) _ hApp ⟨hV.1, by simp, of_decide_eq_true hNw⟩
        · simp only [hRoom, Bool.false_eq_true, ↓reduceIte] at hApp; cases hApp

private theorem stageDone_preserves_meta {l l' : ProjectLedger}
    {tid gid : String} {sv av ba : Bool} {disps : List ReviewDispInput}
    (hStage : stageDoneResidualsStep l tid gid sv av ba disps = some l')
    (hV : (cardOrInit l tid).taskID = tid ∧ 0 < (cardOrInit l tid).next ∧ (cardOrInit l tid).next < uint64Limit) :
    l'.boardCards = l.boardCards ∧ (∀ x, x ≠ tid → l'.cards x = l.cards x) ∧
    ((cardOrInit l' tid).taskID = tid ∧ 0 < (cardOrInit l' tid).next ∧ (cardOrInit l' tid).next < uint64Limit) := by
  unfold stageDoneResidualsStep at hStage; dsimp only at hStage
  have hRun := (if_bool_none_eq_some hStage).2
  cases hApp : appendReviewDisps tid gid l.seq (cardOrInit l tid) (selectLatestCardDisps tid disps) with
  | none => rw [hApp] at hRun; cases hRun
  | some pair =>
    rcases pair with ⟨seq', c'⟩; rw [hApp] at hRun; dsimp only at hRun
    have hV' := appendReviewDisps_preserves_valid tid gid l.seq seq' (cardOrInit l tid) c' _ hApp hV
    by_cases hSame : (c' == cardOrInit l tid) = true
    · simp only [hSame, ↓reduceIte, Option.some.injEq] at hRun; subst hRun; exact ⟨rfl, fun _ _ => rfl, hV⟩
    · simp only [hSame, Bool.false_eq_true, ↓reduceIte, Option.some.injEq] at hRun; subst hRun
      refine ⟨rfl, fun x hx => by simp [updateMap, hx], ?_⟩
      simp only [cardOrInit, updateMap, ↓reduceIte]; exact hV'

private theorem applyTriageList_preserves_meta (ak : Nat) (author decision : String)
    (l : ProjectLedger) (entries : List (TriageInput × Option String)) :
    (applyTriageList ak author decision l entries).1.boardCards = l.boardCards ∧
    ∀ tid, (cardOrInit (applyTriageList ak author decision l entries).1 tid).taskID = (cardOrInit l tid).taskID ∧
           (cardOrInit (applyTriageList ak author decision l entries).1 tid).next = (cardOrInit l tid).next := by
  induction entries generalizing l with
  | nil => exact ⟨rfl, fun _ => ⟨rfl, rfl⟩⟩
  | cons hd rest ih =>
    rcases hd with ⟨e, _⟩; unfold applyTriageList; dsimp only
    obtain ⟨hBC, hC⟩ := ih _
    refine ⟨hBC, fun tid => ?_⟩
    obtain ⟨h1, h2⟩ := hC tid
    by_cases heq : tid = e.taskID
    · subst heq; simp only [cardOrInit, updateMap, ↓reduceIte] at h1 h2; exact ⟨h1, h2⟩
    · simp only [cardOrInit, updateMap, heq, ↓reduceIte] at h1 h2; exact ⟨h1, h2⟩

private theorem triageBatchStep_preserves_meta {l l' : ProjectLedger}
    {ak : Nat} {author decision : String} {ha hd hc : Bool}
    {entries : List TriageInput} {recs : List LedgerTriage}
    (hTr : triageBatchStep l ak author decision ha hd hc entries = some (l', recs)) :
    l'.boardCards = l.boardCards ∧
    ∀ tid, (cardOrInit l' tid).taskID = (cardOrInit l tid).taskID ∧
           (cardOrInit l' tid).next = (cardOrInit l tid).next := by
  unfold triageBatchStep at hTr; dsimp only at hTr
  repeat (split at hTr; · cases hTr)
  injection hTr with hEq; have hs' := congrArg Prod.fst hEq; subst hs'
  exact applyTriageList_preserves_meta ak author decision l _

private theorem acceptProposalsStep_preserves_meta {l l' : ProjectLedger}
    {ak : Nat} {author decision : String} {ha hd hc : Bool}
    {cats : List Nat} {taskF : Option String}
    {refTaskOf : String → String} {labelValid : String → Bool} {recs : List LedgerTriage}
    (hAcc : acceptProposalsStep l ak author decision ha hd hc cats taskF refTaskOf labelValid = some (l', recs)) :
    l'.boardCards = l.boardCards ∧
    ∀ tid, (cardOrInit l' tid).taskID = (cardOrInit l tid).taskID ∧
           (cardOrInit l' tid).next = (cardOrInit l tid).next := by
  unfold acceptProposalsStep at hAcc; dsimp only at hAcc
  repeat (split at hAcc; · cases hAcc)
  injection hAcc with hEq; have hs' := congrArg Prod.fst hEq; subst hs'
  exact applyTriageList_preserves_meta ak author decision l _

private theorem list_replace_at {α : Type} (bs as : List α) (a b : α) {k : Nat}
    (hk : bs.length = k) (i : Nat) :
    (bs ++ [b] ++ as)[i]? = if i = k then some b else (bs ++ [a] ++ as)[i]? := by
  subst hk
  by_cases hEq : i = bs.length
  · subst hEq; simp
  · simp only [hEq, ↓reduceIte, List.append_assoc, List.singleton_append]
    by_cases hLt : i < bs.length
    · rw [List.getElem?_append_left hLt, List.getElem?_append_left hLt]
    · have hGe : bs.length ≤ i := by omega
      rw [List.getElem?_append_right hGe, List.getElem?_append_right hGe]
      cases hSub : i - bs.length with
      | zero => omega
      | succ d => simp

private theorem wrap_col_at {core : FlowCore} {bs as : List (Option WorkflowRecords.Wrap)}
    {w w' : WorkflowRecords.Wrap} {k : Nat}
    (hCore : core = .singleBatch (.wrap (bs ++ [some w] ++ as)) ∨
             core = .jointReview (.delivery (.wrap (bs ++ [some w] ++ as))))
    (hk : bs.length = k) (i : Nat) :
    memberColOfCore (withBoard core (.wrap (bs ++ [some w'] ++ as))) i =
      if i = k then some (wrapToCol w') else memberColOfCore core i := by
  rcases hCore with rfl | rfl <;> (
    simp only [withBoard, memberColOfCore, memberColOfBoard, list_replace_at bs as (some w) (some w') hk i]
    by_cases hEq : i = k <;> simp [hEq])

private theorem slot_at_replaceSlot {before after : List MemberSlot} {sl sl' x : MemberSlot} {i : Nat}
    (hi : (replaceSlot before sl' after)[i]? = some x) :
    (i = before.length ∧ x = sl') ∨ (i ≠ before.length ∧ (before ++ [sl] ++ after)[i]? = some x) := by
  rw [replaceSlot, list_replace_at before after sl sl' rfl i] at hi
  by_cases hEq : i = before.length
  · simp only [hEq, ↓reduceIte, Option.some.injEq] at hi; exact Or.inl ⟨hEq, hi.symm⟩
  · simp only [hEq, ↓reduceIte] at hi; exact Or.inr ⟨hEq, hi⟩

private theorem slot_id_ne_of_nodup {before after : List MemberSlot} {sl x : MemberSlot} {i : Nat}
    (hNd : ((before ++ [sl] ++ after).map MemberSlot.taskID).Nodup)
    (hi : (before ++ [sl] ++ after)[i]? = some x) (hne : i ≠ before.length) :
    x.taskID ≠ sl.taskID := by
  intro hEq
  have hNd' : (before.map MemberSlot.taskID ++ sl.taskID :: after.map MemberSlot.taskID).Nodup := by
    simpa [List.map_append, List.append_assoc] using hNd
  have hSplit := List.nodup_append.mp hNd'
  have hNotAfter := (List.nodup_cons.mp hSplit.2.1).1
  rw [List.append_assoc, List.singleton_append] at hi
  by_cases hLt : i < before.length
  · rw [List.getElem?_append_left hLt] at hi
    exact hSplit.2.2 x.taskID (List.mem_map.mpr ⟨x, List.mem_of_getElem? hi, rfl⟩) sl.taskID (by simp) hEq
  · have hGe : before.length ≤ i := by omega
    rw [List.getElem?_append_right hGe] at hi
    cases hSub : i - before.length with
    | zero => omega
    | succ d => rw [hSub, List.getElem?_cons_succ] at hi; exact hNotAfter (hEq ▸ List.mem_map.mpr ⟨x, List.mem_of_getElem? hi, rfl⟩)

private theorem nonTerminal_exec_preserved {b b' : WorkflowProgress.Board}
    (h : NonTerminalBoardStep b b') (isJoint : Bool) (i : Nat) (sl : MemberSlot)
    (hEx : wrapExecConsistent (if isJoint then .jointReview (.delivery b) else .singleBatch b) i sl) :
    wrapExecConsistent (if isJoint then .jointReview (.delivery b') else .singleBatch b') i sl :=
  match h with
  | .receipts (gs := gs) _ => by
    cases isJoint <;> (simp [wrapExecConsistent, List.getElem?_map] at hEx ⊢; cases gs[i]? with | none => exact hEx | some g => cases g <;> exact hEx)
  | .openPlan .. | .publish .. | .close .. | .seal .. | .reserve .. | .startUpload ..
  | .storePart .. | .repeatPart .. | .expireUpload | .refreshUpload .. | .claimUpload ..
  | .transport .. | .receiveOld | .applyReceived .. | .takeover .. | .race ..
  | .replacementReceipt .. => by cases isJoint <;> simpa [wrapExecConsistent] using hEx

private theorem nonDelivery_exec_preserved {j j' : JointReviewProgress.JointState}
    (hPre : ∀ b, j ≠ .delivery b) (hj : JointReviewProgress.JointStep j j') (i : Nat) (sl : MemberSlot)
    (hEx : wrapExecConsistent (.jointReview j) i sl) :
    wrapExecConsistent (.jointReview j') i sl := by
  have hUnb : sl.execBound = false ∧ sl.wrapUpGrantActive = false := by
    cases j with | delivery b => exact absurd rfl (hPre b) | _ => exact hEx
  cases hj with | deliverStep _ => exact absurd rfl (hPre _) | _ => exact hUnb

private theorem consistent_nonTerminal (isJoint : Bool) {b b' : WorkflowProgress.Board}
    {slots : List MemberSlot} {l : ProjectLedger}
    (hb : NonTerminalBoardStep b b')
    (hCons : ConsistentState ⟨if isJoint then .jointReview (.delivery b) else .singleBatch b, slots, l⟩)
    (hGoalsT : slots.map MemberSlot.goal = (if isJoint then FlowCore.jointReview (.delivery b') else FlowCore.singleBatch b').goals) :
    ConsistentState ⟨if isJoint then .jointReview (.delivery b') else .singleBatch b', slots, l⟩ := by
  have hCoh : coreCoherent (if isJoint then .jointReview (.delivery b') else .singleBatch b') := by
    cases isJoint <;> exact boardCoherent_nonTerminal hb hCons.coherent
  have hCol : ∀ i, memberColOfCore (if isJoint then .jointReview (.delivery b') else .singleBatch b') i =
      memberColOfCore (if isJoint then .jointReview (.delivery b) else .singleBatch b) i := by
    intro i; cases isJoint <;> simp [memberColOfCore, nonTerminalBoard_col hb]
  preserve_inv { hCons with
    goalsMatch := hGoalsT,
    coherent := hCoh,
    slotCol := (fun i sl hi => by rw [hCol i]; exact hCons.slotCol i sl hi),
    doneSync := (fun i sl hi => by rw [hCol i]; exact hCons.doneSync i sl hi),
    cancelSync := (fun i sl hi => by rw [hCol i]; exact hCons.cancelSync i sl hi),
    execSync := (fun i sl hi => nonTerminal_exec_preserved hb isJoint i sl (hCons.execSync i sl hi)),
    grantSync := (fun i sl hi hg => absurd (hCons.grantSync i sl hi hg).2.2.1 (nonTerminal_no_wrap_window hb isJoint i)) }

private theorem consistent_ledger_meta {core : FlowCore} {slots : List MemberSlot} {l l' : ProjectLedger}
    (hCons : ConsistentState ⟨core, slots, l⟩)
    (hBC : l'.boardCards = l.boardCards)
    (hMeta : ∀ tid, (cardOrInit l' tid).taskID = (cardOrInit l tid).taskID ∧ (cardOrInit l' tid).next = (cardOrInit l tid).next) :
    ConsistentState ⟨core, slots, l'⟩ := by
  preserve_inv { hCons with
    slotCol := (fun i x hi => by rw [hBC]; exact hCons.slotCol i x hi),
    cardValid := (fun x hx => by obtain ⟨hT, hN⟩ := hMeta x.taskID; have hV := hCons.cardValid x hx; exact ⟨hT.trans hV.1, hN ▸ hV.2.1, hN ▸ hV.2.2⟩) }

private theorem slot_prop_of_map_eq {α : Type} {slots0 slots1 : List MemberSlot}
    {f : MemberSlot → α} {P : α → Prop}
    (hG : slots1.map MemberSlot.goal = slots0.map MemberSlot.goal)
    (hF : slots1.map f = slots0.map f)
    (g : Goal) (h0 : ∀ sl ∈ slots0, sl.goal = g → P (f sl)) :
    ∀ sl ∈ slots1, sl.goal = g → P (f sl) := by
  intro sl hsl hGoal
  obtain ⟨i, hi⟩ := List.mem_iff_getElem?.mp hsl
  have hEqG := congrArg (fun ys => ys[i]?) hG
  have hEqF := congrArg (fun ys => ys[i]?) hF
  rw [List.getElem?_map, hi, Option.map_some, List.getElem?_map] at hEqG hEqF
  cases hAt : slots0[i]? with
  | none => simp [hAt] at hEqG
  | some sl0 =>
    simp only [hAt, Option.map_some, Option.some.injEq] at hEqG hEqF
    rw [hEqF]; exact h0 sl0 (List.mem_of_getElem? hAt) (hEqG.symm.trans hGoal)

theorem consistent_step {k : StepKind} {s t : UnifiedState}
    (e : LabeledStep k s t) (hCons : ConsistentState s) :
    ConsistentState t ∧
    t.slots.map MemberSlot.holderClaimed = s.slots.map MemberSlot.holderClaimed ∧
    t.slots.map MemberSlot.reviewDisps = s.slots.map MemberSlot.reviewDisps ∧
    t.slots.map MemberSlot.withdrawalAuth = s.slots.map MemberSlot.withdrawalAuth ∧
    ((∃ b, s.core = .singleBatch b) → ∃ b', t.core = .singleBatch b') := by
  have hG := labeled_step_preserves_goals e
  have hGoalsT : t.slots.map MemberSlot.goal = t.core.goals := by
    simpa [UnifiedState.goals] using hG.2.1.trans (hCons.goalsMatch.trans hG.1.symm)
  match e with
  | .stepNonTerminalBoard hLift =>
    cases hLift with
    | single hb => exact ⟨consistent_nonTerminal false hb hCons hGoalsT, rfl, rfl, rfl, fun _ => ⟨_, rfl⟩⟩
    | joint hb => exact ⟨consistent_nonTerminal true hb hCons hGoalsT, rfl, rfl, rfl, fun ⟨_, h⟩ => by cases h⟩
  | .stepJointPreDelivery hPre hj =>
    obtain ⟨hCoh, hColEq⟩ := joint_pre_delivery_coherent_and_col hPre hj
    refine ⟨?_, rfl, rfl, rfl, fun ⟨_, h⟩ => by cases h⟩
    preserve_inv { hCons with
      goalsMatch := hGoalsT, coherent := hCoh,
      slotCol := (fun i sl hi => by rw [hColEq i]; exact hCons.slotCol i sl hi),
      doneSync := (fun i sl hi => by rw [hColEq i]; exact hCons.doneSync i sl hi),
      cancelSync := (fun i sl hi => by rw [hColEq i]; exact hCons.cancelSync i sl hi),
      execSync := (fun i sl hi => nonDelivery_exec_preserved hPre hj i sl (hCons.execSync i sl hi)),
      grantSync := (fun i sl hi hg => absurd (hCons.grantSync i sl hi hg).2.2.1 (nonDelivery_no_wrap_window hPre i)) }
  | .advanceIntakeMember (bs := bs) (as := as) (before := before) (after := after) (sl := sl) (src := src) (dst := dst) hIdx hGoal _ =>
    have hColAt : ∀ i, memberColOfCore (.singleBatch (.intake (bs ++ [.task .deliver dst] ++ as))) i =
        if i = before.length then some (intakeToCol dst) else memberColOfCore (.singleBatch (.intake (bs ++ [.task .deliver src] ++ as))) i := fun i => by
      simp only [memberColOfCore, memberColOfBoard, list_replace_at bs as (.task .deliver src) (.task .deliver dst) hIdx i]
      by_cases hEq : i = before.length <;> simp [hEq]
    refine ⟨?_, rfl, rfl, rfl, fun _ => ⟨_, rfl⟩⟩
    preserve_inv { hCons with
      goalsMatch := hGoalsT, coherent := trivial,
      slotCol := (fun i x hi => by
        rw [hColAt i]
        by_cases hEq : i = before.length
        · subst hEq; simp at hi; subst hi; simp [updateMap]
        · have hNe := slot_id_ne_of_nodup hCons.idsUnique hi hEq
          simp only [hEq, ↓reduceIte, updateMap, hNe]; exact hCons.slotCol i x hi),
      doneSync := (fun i x hi => by
        rw [hColAt i]
        by_cases hEq : i = before.length
        · subst hEq; simp at hi; subst hi
          have hOld := hCons.doneSync before.length sl (by simp)
          have hSrcNe : memberColOfCore (.singleBatch (.intake (bs ++ [.task .deliver src] ++ as))) before.length ≠ some .done := by
            simp [memberColOfCore, memberColOfBoard, ← hIdx]; cases src <;> decide
          have hDstNe : some (intakeToCol dst) ≠ some .done := by cases dst <;> decide
          simp only [↓reduceIte]; exact ⟨⟨fun hd => absurd (hOld.1.mp hd) hSrcNe, fun h => absurd h hDstNe⟩, hOld.2⟩
        · simp only [hEq, ↓reduceIte]; exact hCons.doneSync i x hi),
      cancelSync := (fun i x hi => by
        rw [hColAt i]
        by_cases hEq : i = before.length
        · subst hEq; simp at hi; subst hi
          have hOld := hCons.cancelSync before.length sl (by simp)
          simp only [↓reduceIte]; exact ⟨fun hd => ⟨(hOld.1 hd).1, by cases dst <;> decide⟩, fun hc => by rw [hGoal] at hc; cases hc⟩
        · simp only [hEq, ↓reduceIte]; exact hCons.cancelSync i x hi),
      grantSync := (fun i x hi hg => absurd (hCons.grantSync i x hi hg).2.2.1 (by intro h; cases h)) }
  | .archiveCancelledMember (bs := bs) (as := as) (before := before) (after := after) (sl := sl) (col := col)
      auth _ rec hIdx hGoal hAuth hTermDec _ hCan =>
    have hRefNB : ReviewAdvanceEvidence.nonblank auth.decisionRef = true := by
      cases hR : ReviewAdvanceEvidence.nonblank auth.reasonText <;>
        cases hD : ReviewAdvanceEvidence.nonblank auth.decisionRef <;> simp [hR, hD] at hTermDec ⊢ <;> cases hTermDec
    have hColAt : ∀ i, memberColOfCore (.singleBatch (.intake (bs ++ [.archived ⟨rec, beq_iff_eq.mp hCan⟩] ++ as))) i =
        if i = before.length then some .archived else memberColOfCore (.singleBatch (.intake (bs ++ [.task .cancel col] ++ as))) i := fun i => by
      simp only [memberColOfCore, memberColOfBoard, list_replace_at bs as (.task .cancel col) (.archived ⟨rec, beq_iff_eq.mp hCan⟩) hIdx i]
      by_cases hEq : i = before.length <;> simp [hEq]
    refine ⟨?_, by simp [replaceSlot], by simp [replaceSlot], by simp [replaceSlot], fun _ => ⟨_, rfl⟩⟩
    preserve_inv { hCons with
      goalsMatch := hGoalsT, idsUnique := (by simpa [hG.2.2] using hCons.idsUnique), coherent := trivial,
      slotCol := (fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · simp [updateMap]
        · have hIdNe := slot_id_ne_of_nodup hCons.idsUnique hOldHi hNe
          simp only [hNe, ↓reduceIte, updateMap, hIdNe]; exact hCons.slotCol i x hOldHi),
      cardValid := (fun x hx => by
        obtain ⟨i, hi⟩ := List.mem_iff_getElem?.mp hx
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨_, hOldHi⟩
        · exact hCons.cardValid sl (by simp)
        · exact hCons.cardValid x (List.mem_of_getElem? hOldHi)),
      doneSync := (fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · have hDc0 : sl.doneCommitted = false := (hCons.doneSync before.length sl (by simp)).2 hGoal
          simp only [↓reduceIte]; exact ⟨⟨(fun h => by rw [hDc0] at h; cases h), (fun h => by cases h)⟩, fun _ => hDc0⟩
        · simp only [hNe, ↓reduceIte]; exact hCons.doneSync i x hOldHi),
      cancelSync := (fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · simp only [↓reduceIte]
          exact ⟨(fun hd => by rw [hGoal] at hd; cases hd),
            fun _ => ⟨fun _ => ⟨⟨⟨rec, beq_iff_eq.mp hCan⟩, auth.decisionRef⟩, auth, rfl, hAuth, hRefNB, rfl, hCan⟩, fun _ => trivial⟩⟩
        · simp only [hNe, ↓reduceIte]; exact hCons.cancelSync i x hOldHi),
      execSync := (fun i x hi => by
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨_, hOldHi⟩
        · exact hCons.execSync before.length sl (by simp)
        · exact hCons.execSync i x hOldHi),
      grantSync := (fun i x hi hg => by
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨_, hOldHi⟩
        · exact absurd (hCons.grantSync before.length sl (by simp) hg).2.2.1 (by intro h; cases h)
        · exact absurd (hCons.grantSync i x hOldHi hg).2.2.1 (by intro h; cases h)) }
  | .advanceWrapMember (core := core) (bs := bs) (as := as) (before := before) (after := after) (sl := sl) (w := w) (w' := w') da hCore hIdx hGoal hNotDone hWrap =>
    let sl' : MemberSlot := nextWrapSlot sl w w' da
    have hWNotDone : w ≠ .done := fun h => by rw [h, wrapStep_not_from_done] at hWrap; cases hWrap
    have hListAt := list_replace_at bs as (some w) (some w') hIdx
    have hColAt := wrap_col_at (w' := w') hCore hIdx
    have hExecAt : wrapExecConsistent (withBoard core (.wrap (bs ++ [some w'] ++ as))) before.length sl' := by
      have hOldEx := hCons.execSync before.length sl (by simp)
      have hAtOld : (bs ++ [some w] ++ as)[before.length]? = some (some w) := by simp [← hIdx]
      have hAtNew : (bs ++ [some w'] ++ as)[before.length]? = some (some w') := by simp [← hIdx]
      rcases hCore with rfl | rfl <;> (
        simp only [withBoard, wrapExecConsistent, hAtOld, hAtNew] at hOldEx ⊢
        cases w <;> cases w' <;> simp [WorkflowRecords.wrapStep] at hWrap
        all_goals (try exact hNotDone rfl)
        all_goals (simp [sl', nextWrapSlot, hOldEx]))
    refine ⟨?_, by simp [replaceSlot, nextWrapSlot_holder], by simp [replaceSlot, nextWrapSlot_disps],
      by simp [replaceSlot, nextWrapSlot_withdraw],
      fun ⟨_, hc⟩ => by rcases hCore with rfl | rfl <;> (try exact ⟨_, rfl⟩); cases hc⟩
    preserve_inv { hCons with
      goalsMatch := hGoalsT, idsUnique := (by simpa [replaceSlot, nextWrapSlot_taskID] using hCons.idsUnique),
      coherent := (by rcases hCore with rfl | rfl <;> trivial),
      slotCol := (fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · simp [nextWrapSlot_taskID, updateMap]
        · have hIdNe := slot_id_ne_of_nodup hCons.idsUnique hOldHi hNe
          simp only [hNe, ↓reduceIte, updateMap, hIdNe]; exact hCons.slotCol i x hOldHi),
      cardValid := (fun x hx => by
        obtain ⟨i, hi⟩ := List.mem_iff_getElem?.mp hx
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨_, hOldHi⟩
        · simpa [cardOrInit, nextWrapSlot_taskID] using hCons.cardValid sl (by simp)
        · exact hCons.cardValid x (List.mem_of_getElem? hOldHi)),
      doneSync := (fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · have hOld := hCons.doneSync before.length sl (by simp)
          have hSrcNe : memberColOfCore core before.length ≠ some .done := by
            rcases hCore with rfl | rfl <;> (simp [memberColOfCore, memberColOfBoard, ← hIdx]; cases w <;> simp [wrapToCol] at hWNotDone ⊢)
          have hDstNe : some (wrapToCol w') ≠ some .done := by cases w' <;> simp [wrapToCol] at hNotDone ⊢
          simp only [↓reduceIte, nextWrapSlot_done, nextWrapSlot_goal]
          exact ⟨⟨fun hd => absurd (hOld.1.mp hd) hSrcNe, fun h => absurd h hDstNe⟩, hOld.2⟩
        · simp only [hNe, ↓reduceIte]; exact hCons.doneSync i x hOldHi),
      cancelSync := (fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · have hOld := hCons.cancelSync before.length sl (by simp)
          simp only [↓reduceIte, nextWrapSlot_goal, nextWrapSlot_cancel, nextWrapSlot_withdraw]
          exact ⟨fun hd => ⟨(hOld.1 hd).1, by cases w' <;> decide⟩, fun hc => by rw [hGoal] at hc; cases hc⟩
        · simp only [hNe, ↓reduceIte]; exact hCons.cancelSync i x hOldHi),
      execSync := (fun i x hi => by
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · exact hExecAt
        · have hOldEx := hCons.execSync i x hOldHi
          rcases hCore with rfl | rfl <;> (simp only [withBoard, wrapExecConsistent, hListAt i, hNe, ↓reduceIte] at hOldEx ⊢; exact hOldEx)),
      grantSync := (fun i x hi hg => by
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · cases w <;> cases w' <;> simp [WorkflowRecords.wrapStep] at hWrap
          all_goals (try exact absurd rfl hNotDone)
          all_goals (try (simp [nextWrapSlot] at hg; done))
          simp only [nextWrapSlot] at hg ⊢
          have hOld := hCons.grantSync before.length sl (by simp) hg
          exact ⟨hOld.1, hOld.2.1, by rcases hCore with rfl | rfl <;> simp [withBoard, wrapGrantWindow, ← hIdx], hOld.2.2.2⟩
        · have hOld := hCons.grantSync i x hOldHi hg
          refine ⟨hOld.1, hOld.2.1, ?_, hOld.2.2.2⟩
          rcases hCore with rfl | rfl <;> (simp only [withBoard, wrapGrantWindow, hListAt i, hNe, ↓reduceIte]; exact hOld.2.2.1)) }
  | .authorizeWrapUpGrant (core := core) (bs := bs) (as := as) (before := before) (after := after)
      (sl := sl) (w := w) _ _ hCore hIdx hGoal hHolder hNotDone hAuth =>
    obtain ⟨_, _, _, _, _, _, _, _, _, _, _, hF, _, hOp, _⟩ := (requireAuthorizeWrapUp_iff _ _ _ _ _).mp hAuth
    have hWOpen : w = .prepared ∨ w = .accepted := by
      cases w with
      | prepared => exact Or.inl rfl
      | accepted => exact Or.inr rfl
      | expired => simp [wrapDpOf, Dispatch.Open] at hOp
      | waiting | done => have hb := hF.1; simp [wrapDpOf] at hb
    have hOldEx := hCons.execSync before.length sl (by simp)
    have hSlEx : sl.execBound = true ∧ 0 < sl.execRound ∧ 0 < sl.execEpoch := by
      have hAt : (bs ++ [some w] ++ as)[before.length]? = some (some w) := by simp [← hIdx]
      rcases hCore with rfl | rfl <;> (simp only [wrapExecConsistent, hAt] at hOldEx; rcases hWOpen with rfl | rfl <;> exact hOldEx)
    have hListAt := list_replace_at bs as (some w) (some .prepared) hIdx
    have hColAt := wrap_col_at (w' := .prepared) hCore hIdx
    refine ⟨?_, by simp [replaceSlot], by simp [replaceSlot], by simp [replaceSlot],
      fun ⟨_, hc⟩ => by rcases hCore with rfl | rfl <;> (try exact ⟨_, rfl⟩); cases hc⟩
    preserve_inv { hCons with
      goalsMatch := hGoalsT, idsUnique := (by simpa [hG.2.2] using hCons.idsUnique),
      coherent := (by rcases hCore with rfl | rfl <;> trivial),
      slotCol := (fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · simp [updateMap, wrapToCol]
        · have hIdNe := slot_id_ne_of_nodup hCons.idsUnique hOldHi hNe
          simp only [hNe, ↓reduceIte, updateMap, hIdNe]; exact hCons.slotCol i x hOldHi),
      cardValid := (fun x hx => by
        obtain ⟨i, hi⟩ := List.mem_iff_getElem?.mp hx
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨_, hOldHi⟩
        · exact hCons.cardValid sl (by simp)
        · exact hCons.cardValid x (List.mem_of_getElem? hOldHi)),
      doneSync := (fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · simp only [↓reduceIte, wrapToCol]
          exact ⟨⟨(fun h => by rw [hNotDone] at h; cases h), (fun h => by cases h)⟩, fun hc => by rw [hGoal] at hc; cases hc⟩
        · simp only [hNe, ↓reduceIte]; exact hCons.doneSync i x hOldHi),
      cancelSync := (fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · have hOld := hCons.cancelSync before.length sl (by simp)
          simp only [↓reduceIte, wrapToCol]
          exact ⟨fun hd => ⟨(hOld.1 hd).1, by decide⟩, fun hc => by rw [hGoal] at hc; cases hc⟩
        · simp only [hNe, ↓reduceIte]; exact hCons.cancelSync i x hOldHi),
      execSync := (fun i x hi => by
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · rcases hCore with rfl | rfl <;> simp [withBoard, wrapExecConsistent, ← hIdx, hSlEx.1, hSlEx.2.1]
        · have hOldEx' := hCons.execSync i x hOldHi
          rcases hCore with rfl | rfl <;> (simp only [withBoard, wrapExecConsistent, hListAt i, hNe, ↓reduceIte] at hOldEx' ⊢; exact hOldEx')),
      grantSync := (fun i x hi hg => by
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · exact ⟨hGoal, hHolder, by rcases hCore with rfl | rfl <;> simp [withBoard, wrapGrantWindow, ← hIdx], hSlEx.1, hSlEx.2.1, Nat.succ_pos _⟩
        · have hOld := hCons.grantSync i x hOldHi hg
          refine ⟨hOld.1, hOld.2.1, ?_, hOld.2.2.2⟩
          rcases hCore with rfl | rfl <;> (simp only [withBoard, wrapGrantWindow, hListAt i, hNe, ↓reduceIte]; exact hOld.2.2.1)) }
  | .recordOrdinary (sl := sl) _ _ _ _ _ _ _ _ _ _ _ _ hRec | .recordWrapUpGrant (sl := sl) _ _ _ _ _ _ _ _ _ _ _ _ hRec =>
    obtain ⟨hBC, hOtherC, hVSl⟩ := recordResidualsStep_preserves_meta hRec (hCons.cardValid sl (by simp))
    refine ⟨?_, rfl, rfl, rfl, id⟩
    preserve_inv { hCons with
      slotCol := (fun i x hi => by rw [hBC]; exact hCons.slotCol i x hi),
      cardValid := (fun x hx => by
        by_cases heq : x.taskID = sl.taskID
        · rw [heq]; exact hVSl
        · simpa [cardOrInit, hOtherC x.taskID heq] using hCons.cardValid x hx) }
  | .completeWrapMember (core := core) (bs := bs) (as := as) (before := before) (after := after) (sl := sl) _ hCore hIdx hGoal _ _ _ _ _ _ hStage =>
    obtain ⟨hBC, hOtherC, hVSl⟩ := stageDone_preserves_meta hStage (hCons.cardValid sl (by simp))
    have hListAt := list_replace_at bs as (some .accepted) (some .done) hIdx
    have hColAt := wrap_col_at (w' := .done) hCore hIdx
    refine ⟨?_, by simp [replaceSlot], by simp [replaceSlot], by simp [replaceSlot],
      fun ⟨_, hc⟩ => by rcases hCore with rfl | rfl <;> (try exact ⟨_, rfl⟩); cases hc⟩
    preserve_inv { hCons with
      goalsMatch := hGoalsT, idsUnique := (by simpa [hG.2.2] using hCons.idsUnique),
      coherent := (by rcases hCore with rfl | rfl <;> trivial),
      slotCol := (fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · simp [updateMap, wrapToCol]
        · have hIdNe := slot_id_ne_of_nodup hCons.idsUnique hOldHi hNe
          simp only [hNe, ↓reduceIte, updateMap, hIdNe, hBC]; exact hCons.slotCol i x hOldHi),
      cardValid := (fun x hx => by
        obtain ⟨i, hi⟩ := List.mem_iff_getElem?.mp hx
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · exact hVSl
        · have hIdNe := slot_id_ne_of_nodup hCons.idsUnique hOldHi hNe
          simpa [cardOrInit, hOtherC x.taskID hIdNe] using hCons.cardValid x (List.mem_of_getElem? hOldHi)),
      doneSync := (fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · simp only [↓reduceIte, wrapToCol]; exact ⟨trivial, fun hc => by rw [hGoal] at hc; cases hc⟩
        · simp only [hNe, ↓reduceIte]; exact hCons.doneSync i x hOldHi),
      cancelSync := (fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · have hOld := hCons.cancelSync before.length sl (by simp)
          simp only [↓reduceIte, wrapToCol]; exact ⟨fun hd => ⟨(hOld.1 hd).1, by intro h; cases h⟩, fun hc => by rw [hGoal] at hc; cases hc⟩
        · simp only [hNe, ↓reduceIte]; exact hCons.cancelSync i x hOldHi),
      execSync := (fun i x hi => by
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · rcases hCore with rfl | rfl <;> simp [withBoard, wrapExecConsistent, ← hIdx]
        · have hOldEx := hCons.execSync i x hOldHi
          rcases hCore with rfl | rfl <;> (simp only [withBoard, wrapExecConsistent, hListAt i, hNe, ↓reduceIte] at hOldEx ⊢; exact hOldEx)),
      grantSync := (fun i x hi hg => by
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · cases hg
        · have hOld := hCons.grantSync i x hOldHi hg
          refine ⟨hOld.1, hOld.2.1, ?_, hOld.2.2.2⟩
          rcases hCore with rfl | rfl <;> (simp only [withBoard, wrapGrantWindow, hListAt i, hNe, ↓reduceIte]; exact hOld.2.2.1)) }
  | .completeReplacement0 (core := core) (c := c) (b := b) (s0 := s0) (s1 := s1) (s2 := s2) hCore hGoal _ _ _ hStage =>
    obtain ⟨hBC, hOtherC, hV0⟩ := stageDone_preserves_meta hStage (hCons.cardValid s0 (by simp))
    have hNd := hCons.idsUnique
    simp only [List.map_cons, List.map_nil, List.nodup_cons, List.mem_cons, List.not_mem_nil, or_false, not_or] at hNd
    have h10 : s1.taskID ≠ s0.taskID := Ne.symm hNd.1.1
    have h20 : s2.taskID ≠ s0.taskID := Ne.symm hNd.1.2
    refine ⟨?_, rfl, rfl, rfl, fun ⟨_, hc⟩ => by rcases hCore with rfl | rfl <;> (try exact ⟨_, rfl⟩); cases hc⟩
    preserve_inv { hCons with
      goalsMatch := hGoalsT, idsUnique := (by simpa [hG.2.2] using hCons.idsUnique),
      coherent := (by rcases hCore with rfl | rfl <;> trivial),
      slotCol := (fun i x hi => by
        match i with
        | 0 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> simp [updateMap, withBoard, memberColOfCore, memberColOfBoard]
        | 1 => simp at hi; subst hi; simp only [updateMap, h10, ↓reduceIte, hBC]; rcases hCore with rfl | rfl <;> simpa [withBoard, memberColOfCore, memberColOfBoard] using hCons.slotCol 1 s1 rfl
        | 2 => simp at hi; subst hi; simp only [updateMap, h20, ↓reduceIte, hBC]; rcases hCore with rfl | rfl <;> simpa [withBoard, memberColOfCore, memberColOfBoard] using hCons.slotCol 2 s2 rfl
        | _ + 3 => simp at hi),
      cardValid := (fun x hx => by
        simp only [List.mem_cons, List.not_mem_nil, or_false] at hx
        rcases hx with rfl | rfl | rfl
        · exact hV0
        · simpa [cardOrInit, hOtherC x.taskID h10] using hCons.cardValid x (by simp)
        · simpa [cardOrInit, hOtherC x.taskID h20] using hCons.cardValid x (by simp)),
      doneSync := (fun i x hi => by
        match i with
        | 0 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact ⟨⟨fun _ => rfl, fun _ => rfl⟩, fun hc => by rw [hGoal] at hc; cases hc⟩
        | 1 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.doneSync 1 s1 rfl
        | 2 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.doneSync 2 s2 rfl
        | _ + 3 => simp at hi),
      cancelSync := (fun i x hi => by
        match i with
        | 0 => simp at hi; subst hi; have hOld := hCons.cancelSync 0 s0 rfl; rcases hCore with rfl | rfl <;> exact ⟨fun hd => ⟨(hOld.1 hd).1, fun h => by cases h⟩, fun hc => by rw [hGoal] at hc; cases hc⟩
        | 1 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.cancelSync 1 s1 rfl
        | 2 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.cancelSync 2 s2 rfl
        | _ + 3 => simp at hi),
      execSync := (fun i x hi => by
        match i with
        | 0 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact ⟨rfl, rfl⟩
        | 1 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.execSync 1 s1 rfl
        | 2 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.execSync 2 s2 rfl
        | _ + 3 => simp at hi),
      grantSync := (fun i x hi hg => by
        match i with
        | 0 => simp at hi; subst hi; cases hg
        | 1 => simp at hi; subst hi; have hW := (hCons.grantSync 1 s1 rfl hg).2.2.1; rcases hCore with rfl | rfl <;> cases hW
        | 2 => simp at hi; subst hi; have hW := (hCons.grantSync 2 s2 rfl hg).2.2.1; rcases hCore with rfl | rfl <;> cases hW
        | _ + 3 => simp at hi) }
  | .completeReplacement1 (core := core) (c := c) (a := a) (s0 := s0) (s1 := s1) (s2 := s2) hCore hGoal _ _ _ hStage =>
    obtain ⟨hBC, hOtherC, hV1⟩ := stageDone_preserves_meta hStage (hCons.cardValid s1 (by simp))
    have hNd := hCons.idsUnique
    simp only [List.map_cons, List.map_nil, List.nodup_cons, List.mem_cons, List.not_mem_nil, or_false, not_or] at hNd
    have h01 : s0.taskID ≠ s1.taskID := hNd.1.1
    have h21 : s2.taskID ≠ s1.taskID := Ne.symm hNd.2.1
    refine ⟨?_, rfl, rfl, rfl, fun ⟨_, hc⟩ => by rcases hCore with rfl | rfl <;> (try exact ⟨_, rfl⟩); cases hc⟩
    preserve_inv { hCons with
      goalsMatch := hGoalsT, idsUnique := (by simpa [hG.2.2] using hCons.idsUnique),
      coherent := (by rcases hCore with rfl | rfl <;> trivial),
      slotCol := (fun i x hi => by
        match i with
        | 0 => simp at hi; subst hi; simp only [updateMap, h01, ↓reduceIte, hBC]; rcases hCore with rfl | rfl <;> simpa [withBoard, memberColOfCore, memberColOfBoard] using hCons.slotCol 0 s0 rfl
        | 1 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> simp [updateMap, withBoard, memberColOfCore, memberColOfBoard]
        | 2 => simp at hi; subst hi; simp only [updateMap, h21, ↓reduceIte, hBC]; rcases hCore with rfl | rfl <;> simpa [withBoard, memberColOfCore, memberColOfBoard] using hCons.slotCol 2 s2 rfl
        | _ + 3 => simp at hi),
      cardValid := (fun x hx => by
        simp only [List.mem_cons, List.not_mem_nil, or_false] at hx
        rcases hx with rfl | rfl | rfl
        · simpa [cardOrInit, hOtherC x.taskID h01] using hCons.cardValid x (by simp)
        · exact hV1
        · simpa [cardOrInit, hOtherC x.taskID h21] using hCons.cardValid x (by simp)),
      doneSync := (fun i x hi => by
        match i with
        | 0 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.doneSync 0 s0 rfl
        | 1 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact ⟨⟨fun _ => rfl, fun _ => rfl⟩, fun hc => by rw [hGoal] at hc; cases hc⟩
        | 2 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.doneSync 2 s2 rfl
        | _ + 3 => simp at hi),
      cancelSync := (fun i x hi => by
        match i with
        | 0 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.cancelSync 0 s0 rfl
        | 1 => simp at hi; subst hi; have hOld := hCons.cancelSync 1 s1 rfl; rcases hCore with rfl | rfl <;> exact ⟨fun hd => ⟨(hOld.1 hd).1, fun h => by cases h⟩, fun hc => by rw [hGoal] at hc; cases hc⟩
        | 2 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.cancelSync 2 s2 rfl
        | _ + 3 => simp at hi),
      execSync := (fun i x hi => by
        match i with
        | 0 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.execSync 0 s0 rfl
        | 1 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact ⟨rfl, rfl⟩
        | 2 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.execSync 2 s2 rfl
        | _ + 3 => simp at hi),
      grantSync := (fun i x hi hg => by
        match i with
        | 0 => simp at hi; subst hi; have hW := (hCons.grantSync 0 s0 rfl hg).2.2.1; rcases hCore with rfl | rfl <;> cases hW
        | 1 => simp at hi; subst hi; cases hg
        | 2 => simp at hi; subst hi; have hW := (hCons.grantSync 2 s2 rfl hg).2.2.1; rcases hCore with rfl | rfl <;> cases hW
        | _ + 3 => simp at hi) }
  | .proposeTriage _ _ hTr | .decideTriageHuman _ _ _ hTr | .decideTriageLeader _ _ _ _ _ hTr =>
    obtain ⟨hBC, hMeta⟩ := triageBatchStep_preserves_meta hTr
    exact ⟨consistent_ledger_meta hCons hBC hMeta, rfl, rfl, rfl, id⟩
  | .acceptProposalsHuman _ _ _ _ _ _ hAcc | .acceptProposalsLeader _ _ _ _ _ _ _ _ hAcc =>
    obtain ⟨hBC, hMeta⟩ := acceptProposalsStep_preserves_meta hAcc
    exact ⟨consistent_ledger_meta hCons hBC hMeta, rfl, rfl, rfl, id⟩
  | .pruneArchived => exact ⟨hCons, rfl, rfl, rfl, id⟩
  | .deleteExternalTarget extID hExt =>
    refine ⟨?_, rfl, rfl, rfl, id⟩
    preserve_inv { hCons with
      slotCol := (fun i sl hi => by
        have hNe : sl.taskID ≠ extID := fun h => hExt (h ▸ List.mem_map.mpr ⟨sl, List.mem_of_getElem? hi, rfl⟩)
        simp only [updateMap, hNe, ↓reduceIte]; exact hCons.slotCol i sl hi) }

theorem consistent_path {s t : UnifiedState} (p : WorkflowProgress.Path UnifiedStep s t)
    (hCons : ConsistentState s) :
    ConsistentState t ∧
    t.slots.map MemberSlot.holderClaimed = s.slots.map MemberSlot.holderClaimed ∧
    t.slots.map MemberSlot.reviewDisps = s.slots.map MemberSlot.reviewDisps ∧
    t.slots.map MemberSlot.withdrawalAuth = s.slots.map MemberSlot.withdrawalAuth ∧
    ((∃ b, s.core = .singleBatch b) → ∃ b', t.core = .singleBatch b') := by
  induction p with
  | nil => exact ⟨hCons, rfl, rfl, rfl, id⟩
  | cons e _ ih =>
    rcases e with ⟨_, hk⟩
    obtain ⟨hC1, hH1, hD1, hW1, hS1⟩ := consistent_step hk hCons
    obtain ⟨hC2, hH2, hD2, hW2, hS2⟩ := ih hC1
    exact ⟨hC2, hH2.trans hH1, hD2.trans hD1, hW2.trans hW1, fun h => hS2 (hS1 h)⟩

theorem workflow_residual_prefix_can_finish
    (s0 sMid : UnifiedState) (b0 : WorkflowProgress.Board)
    (oracle : ExecAuthOracle)
    (hSingle : s0.core = .singleBatch b0)
    (hCons0 : ConsistentState s0)
    (hHolders0 : ∀ sl ∈ s0.slots, sl.goal = .deliver → sl.holderClaimed = true)
    (hWithdraw0 : ∀ sl ∈ s0.slots, sl.goal = .cancel →
      ∃ auth, sl.withdrawalAuth = some auth ∧ ReviewAdvanceEvidence.nonblank auth.reasonText = true ∧
        auth.refKind = .authorized ∧ ReviewAdvanceEvidence.nonblank auth.decisionRef = true)
    (hPref : WorkflowProgress.Path UnifiedStep s0 sMid)
    (hExecMid : ∀ i sl, sMid.slots[i]? = some sl → sl.goal = .deliver →
      SlotExecAuthorized sMid.core i sl oracle)
    (hSeqRoom : sMid.ledger.seq + (sMid.slots.map fun sl => sl.reviewDisps.length).sum < uint64Limit)
    (hNextRoom : ∀ sl ∈ sMid.slots, (cardOrInit sMid.ledger sl.taskID).next + sl.reviewDisps.length < uint64Limit) :
    ∃ t : UnifiedState,
      WorkflowProgress.Path NoHumanTriageStep sMid t ∧
      cardOutcomes t = some (s0.slots.map expectedTerminalOfSlot) := by
  obtain ⟨hConsMid, hHoldEq, _, hWithEq, hSingleMid⟩ := consistent_path hPref hCons0
  obtain ⟨_, hSlotGoalEq, _⟩ := unified_path_preserves_goals hPref
  obtain ⟨bMid, hCoreMid⟩ := hSingleMid ⟨b0, hSingle⟩
  have hHoldMid := slot_prop_of_map_eq (f := MemberSlot.holderClaimed) (P := fun b => b = true)
    hSlotGoalEq hHoldEq .deliver hHolders0
  have hWithMid := slot_prop_of_map_eq (f := MemberSlot.withdrawalAuth)
    (P := fun oa => ∃ auth, oa = some auth ∧ ReviewAdvanceEvidence.nonblank auth.reasonText = true ∧
      auth.refKind = .authorized ∧ ReviewAdvanceEvidence.nonblank auth.decisionRef = true)
    hSlotGoalEq hWithEq .cancel hWithdraw0
  rcases sMid with ⟨coreMid, slotsMid, ledgerMid⟩
  dsimp only at hCoreMid hConsMid hSlotGoalEq hWithEq hHoldMid hWithMid hExecMid hSeqRoom hNextRoom
  subst hCoreMid
  obtain ⟨t, pFin, hOut⟩ := finish_board_from_consistent false oracle bMid slotsMid ledgerMid
    hConsMid hHoldMid hExecMid (fun _ _ => hWithMid) hSeqRoom hNextRoom (fun _ _ => rfl)
  exact ⟨t, recorded_no_triage pFin, by rw [hOut, map_expectedTerminal_eq hSlotGoalEq hWithEq]⟩

end KanderFormal.Proofs.ResidualProgressInvariant
