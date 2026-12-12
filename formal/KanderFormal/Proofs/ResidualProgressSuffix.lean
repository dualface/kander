import KanderFormal.Proofs.ResidualProgressWrap

/-!
Atomic `.intake` completion and universal 8-constructor board completion
(`finish_board_from_consistent`) from ANY `ConsistentState` whose core is a
single-batch `Board` or a `.jointReview (.delivery b)` state.
-/
namespace KanderFormal.Proofs.ResidualProgressSuffix

open KanderFormal ResidualLedger ResidualEffective CompletionEvidence ResidualLedgerModel
open WorkflowProgress WorkflowRecords JointReviewProgress ResidualProgress ResidualProgressWrap

private def singlePages' : List WorkflowProgress.Goal → Nat → List WorkflowProgress.UploadPage
  | [], _ => []
  | g :: gs, i => ⟨[(⟨i, 1, 1⟩, g)], [], by change RosterAssembly.partOK 1 0 = true; decide⟩ :: singlePages' gs (i + 1)

private theorem single_goals' (gs : List WorkflowProgress.Goal) (i : Nat) :
    WorkflowProgress.pageGoals (singlePages' gs i) = gs := by
  induction gs generalizing i with
  | nil => rfl
  | cons g gs ih => simpa [singlePages', WorkflowProgress.pageGoals] using congrArg (g :: ·) (ih (i + 1))

private theorem single_order' (gs : List WorkflowProgress.Goal) (i : Nat) :
    WorkflowProgress.Ordered (singlePages' gs i) ∧ ∀ j ∈ WorkflowProgress.pageIDs (singlePages' gs i), i ≤ j := by
  induction gs generalizing i with
  | nil => simp [singlePages', WorkflowProgress.Ordered, WorkflowProgress.pageIDs]
  | cons g gs ih =>
    obtain ⟨tail, bound⟩ := ih (i + 1)
    change (i :: WorkflowProgress.pageIDs (singlePages' gs (i + 1))).Pairwise (· < ·) ∧ _
    constructor
    · exact .cons bound tail
    · intro j h
      change j ∈ i :: WorkflowProgress.pageIDs (singlePages' gs (i + 1)) at h
      rcases List.mem_cons.mp h with rfl | hj
      · exact Nat.le_refl _
      · exact Nat.le_trans (Nat.le_succ _) (bound j hj)

private theorem upload_prefix_nonTerminal (stored front suffix : List WorkflowProgress.UploadPage)
    (fresh : Bool) (sorted : WorkflowProgress.Ordered (stored ++ front ++ suffix)) :
    WorkflowProgress.Path NonTerminalBoardStep
      (.uploading stored (front ++ suffix) fresh) (.uploading (stored ++ front) suffix fresh) := by
  induction front generalizing stored with
  | nil => simp; exact .nil _
  | cons page rest ih =>
    have ord : WorkflowProgress.Ordered (stored ++ [page]) := by
      have app : (WorkflowProgress.pageIDs (stored ++ [page]) ++ WorkflowProgress.pageIDs (rest ++ suffix)).Pairwise (· < ·) := by
        simpa [WorkflowProgress.Ordered, WorkflowProgress.pageIDs, List.append_assoc] using sorted
      exact (List.pairwise_append.mp app).1
    have ok := (RosterAssembly.append_page_iff stored.length stored.length
      (stored.length + (page :: (rest ++ suffix)).length) (decide (WorkflowProgress.Ordered (stored ++ [page])))).mpr
      ⟨rfl, by simp, decide_eq_true ord⟩
    exact .cons (.storePart _ ok) (by simpa [List.append_assoc] using ih (stored ++ [page]) (by simpa [List.append_assoc] using sorted))

/-! ## Atomic `.intake` member completion -/

theorem review_to_transfer (gs : List WorkflowProgress.Goal) (q : WorkflowRecords.Review)
    (hLive : 0 < gs.count .deliver) :
    WorkflowProgress.Path NonTerminalBoardStep (.review gs q) (.transfer gs GroupPushRecovery.start) := by
    obtain ⟨n, hn⟩ : ∃ n, gs.count .deliver = n + 1 := ⟨gs.count .deliver - 1, by omega⟩
    obtain ⟨hClose, hRes⟩ := hn ▸ WorkflowRecords.count_checked n
    have pToSealed : WorkflowProgress.Path NonTerminalBoardStep (.review gs q) (.review gs .sealed) := by
      cases q with
      | running =>
        exact .cons (.publish WorkflowRecords.review_checked.2.1)
          (.cons (.close hClose) (.cons (.seal WorkflowRecords.review_checked.2.2) (.nil _)))
      | published =>
        exact .cons (.close hClose) (.cons (.seal WorkflowRecords.review_checked.2.2) (.nil _))
      | closed => exact .cons (.seal WorkflowRecords.review_checked.2.2) (.nil _)
      | sealed => exact .nil _
    have pSealedToTransfer : WorkflowProgress.Path NonTerminalBoardStep (.review gs .sealed) (.transfer gs GroupPushRecovery.start) := by
      by_cases hSmall : WorkflowProgress.fits gs
      · exact .cons (.reserve hSmall hRes) (.nil _)
      · let ps := singlePages' gs 0
        have hSame : WorkflowProgress.pageGoals ps = gs := single_goals' gs 0
        have hOrd : WorkflowProgress.Ordered ps := (single_order' gs 0).1
        have hStart : NonTerminalBoardStep (.review gs .sealed) (.uploading [] ps true) :=
          hSame ▸ NonTerminalBoardStep.startUpload (hSame ▸ hSmall) hOrd
        have hSend : WorkflowProgress.Path NonTerminalBoardStep (.uploading [] ps true) (.uploading ps [] true) := by
          simpa using upload_prefix_nonTerminal [] ps [] true (by simpa using hOrd)
        have hNonempty : ps ≠ [] := by intro h; simp [h, WorkflowProgress.pageGoals] at hSame; rw [hSame] at hLive; simp at hLive
        have hReady : RosterAssembly.claimReady true (!ps.isEmpty) true true true = true := by
          simpa [RosterAssembly.complete_claim] using hNonempty
        have hClaim : NonTerminalBoardStep (.uploading ps [] true) (.transfer gs GroupPushRecovery.start) :=
          hSame ▸ NonTerminalBoardStep.claimUpload (by decide +kernel) hReady (hSame ▸ hRes)
        exact .cons hStart (hSend.append (.cons hClaim (.nil _)))
    exact pToSealed.append pSealedToTransfer

theorem upload_to_transfer (stored rest : List WorkflowProgress.UploadPage) (fresh : Bool)
    (hLive : 0 < (WorkflowProgress.pageGoals (stored ++ rest)).count .deliver)
    (hOrd : WorkflowProgress.Ordered (stored ++ rest)) :
    WorkflowProgress.Path NonTerminalBoardStep (.uploading stored rest fresh)
      (.transfer (WorkflowProgress.pageGoals (stored ++ rest)) GroupPushRecovery.start) := by
    obtain ⟨n, hn⟩ : ∃ n, (WorkflowProgress.pageGoals (stored ++ rest)).count .deliver = n + 1 := ⟨_, (Nat.sub_add_cancel hLive).symm⟩
    have hRes := hn ▸ (WorkflowRecords.count_checked n).2
    have hNonempty : stored ++ rest ≠ [] := by intro h; simp [h, WorkflowProgress.pageGoals] at hLive
    have hReady : RosterAssembly.claimReady true (!(stored ++ rest).isEmpty) true true true = true := by
      simpa [RosterAssembly.complete_claim] using hNonempty
    have hSend : WorkflowProgress.Path NonTerminalBoardStep (.uploading stored rest fresh) (.uploading (stored ++ rest) [] fresh) := by
      simpa using upload_prefix_nonTerminal stored rest [] fresh (by simpa using hOrd)
    let ps := stored ++ rest
    have hTick : WorkflowProgress.Path NonTerminalBoardStep (.uploading ps [] fresh) (.uploading ps [] true) := by
      cases fresh with
      | true => exact .nil _
      | false =>
        let frozen := (ps ++ []).flatMap (fun (p : WorkflowProgress.UploadPage) => p.members.map Prod.fst)
        exact .cons (.refreshUpload frozen true true true (by
          rw [RosterAssembly.refresh_binding, (RosterAssembly.same_members_iff _ frozen).mpr rfl]; rfl)) (.nil _)
    exact ((hSend.append hTick).append (.cons (.claimUpload (by decide +kernel) hReady hRes) (.nil _)))

def IntakeStep (a b : UnifiedState) : Prop :=
  RecordedStep a b ∧ ∃ xs, a.core = .singleBatch (.intake xs)

theorem intake_recorded {a b} (p : WorkflowProgress.Path IntakeStep a b) :
    WorkflowProgress.Path RecordedStep a b := p.lift id (fun e => e.1)

theorem finish_intake_members
    (doneMs remMs : List WorkflowProgress.Member)
    (doneSlots remSlots : List MemberSlot) (l : ProjectLedger)
    (hLen : doneMs.length = doneSlots.length)
    (hLenRem : remMs.length = remSlots.length)
    (hGoalsDone : doneSlots.map MemberSlot.goal = doneMs.map WorkflowProgress.Member.goal)
    (hGoalsRem : remSlots.map MemberSlot.goal = remMs.map WorkflowProgress.Member.goal)
    (hIdsUnique : ((doneSlots ++ remSlots).map MemberSlot.taskID).Nodup)
    (hDoneCol : ∀ (i : Nat) (sl : MemberSlot), doneSlots[i]? = some sl →
      l.boardCards sl.taskID = memberColOfBoard (.intake (doneMs ++ remMs)) i)
    (hRemCol : ∀ (i : Nat) (sl : MemberSlot), remSlots[i]? = some sl →
      l.boardCards sl.taskID = memberColOfBoard (.intake (doneMs ++ remMs)) (doneSlots.length + i))
    (hRemCancelSync : ∀ (i : Nat) (sl : MemberSlot), remSlots[i]? = some sl →
      (sl.goal = .deliver → sl.cancelArchived = none) ∧
      (sl.goal = .cancel → memberColOfBoard (.intake (doneMs ++ remMs)) (doneSlots.length + i) = some .archived →
        ∃ ac auth, sl.cancelArchived = some ac ∧ sl.withdrawalAuth = some auth ∧
          ReviewAdvanceEvidence.nonblank auth.decisionRef = true ∧ ac.decisionRef = auth.decisionRef ∧
          WorkflowRecords.readsCancelled ac.record.val = true))
    (hRemWithdraw : ∀ sl ∈ remSlots, sl.goal = .cancel →
      ∃ auth, sl.withdrawalAuth = some auth ∧ ReviewAdvanceEvidence.nonblank auth.reasonText = true ∧
        auth.refKind = .authorized ∧ ReviewAdvanceEvidence.nonblank auth.decisionRef = true) :
    ∃ finSlots l',
      WorkflowProgress.Path IntakeStep
        ⟨.singleBatch (.intake (doneMs ++ remMs)), doneSlots ++ remSlots, l⟩
        ⟨.singleBatch (.intake (doneMs ++ (remMs.map WorkflowProgress.Member.goal).map WorkflowProgress.expected)),
          doneSlots ++ finSlots, l'⟩ ∧
      l'.seq = l.seq ∧ l'.activation = l.activation ∧ l'.cards = l.cards ∧
      finSlots.map MemberSlot.goal = remSlots.map MemberSlot.goal ∧
      finSlots.map MemberSlot.taskID = remSlots.map MemberSlot.taskID ∧
      finSlots.map MemberSlot.holderClaimed = remSlots.map MemberSlot.holderClaimed ∧
      finSlots.map MemberSlot.reviewDisps = remSlots.map MemberSlot.reviewDisps ∧
      finSlots.map MemberSlot.doneCommitted = remSlots.map MemberSlot.doneCommitted ∧
      finSlots.map MemberSlot.execBound = remSlots.map MemberSlot.execBound ∧
      finSlots.map MemberSlot.execRound = remSlots.map MemberSlot.execRound ∧
      finSlots.map MemberSlot.wrapUpGrantActive = remSlots.map MemberSlot.wrapUpGrantActive ∧
      finSlots.map MemberSlot.withdrawalAuth = remSlots.map MemberSlot.withdrawalAuth ∧
      (∀ sl ∈ finSlots,
        (sl.goal = .deliver → sl.cancelArchived = none) ∧
        (sl.goal = .cancel → ∃ ac auth, sl.cancelArchived = some ac ∧ sl.withdrawalAuth = some auth ∧
          ReviewAdvanceEvidence.nonblank auth.decisionRef = true ∧ ac.decisionRef = auth.decisionRef ∧
          WorkflowRecords.readsCancelled ac.record.val = true)) ∧
      (∀ (i : Nat) (sl : MemberSlot), (doneSlots ++ finSlots)[i]? = some sl →
        l'.boardCards sl.taskID =
          memberColOfBoard (.intake (doneMs ++ (remMs.map WorkflowProgress.Member.goal).map WorkflowProgress.expected)) i) := by
  induction remMs generalizing doneMs doneSlots remSlots l with
  | nil =>
    cases remSlots with
    | nil =>
      refine ⟨[], l, .nil _, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
        (fun _ h => by cases h), ?_⟩
      intro i sl hi; simp at hi ⊢; simpa using hDoneCol i sl hi
    | cons _ _ => simp at hLenRem
  | cons m restMs ih =>
    cases remSlots with
    | nil => simp at hLenRem
    | cons sl restSlots =>
      have hRestLen : restMs.length = restSlots.length := by simp at hLenRem; exact hLenRem
      have hGoalHd : sl.goal = m.goal := by simp at hGoalsRem; exact hGoalsRem.1
      have hGoalTl : restSlots.map MemberSlot.goal = restMs.map WorkflowProgress.Member.goal := by
        simp at hGoalsRem; exact hGoalsRem.2
      have hSlNotInDone : sl.taskID ∉ doneSlots.map MemberSlot.taskID := by
        have hN := List.nodup_append.mp (by simpa [List.map_append] using hIdsUnique)
        intro hIn; exact hN.2.2 sl.taskID hIn sl.taskID (by simp) rfl
      have hSlNotInRest : sl.taskID ∉ restSlots.map MemberSlot.taskID := by
        have hN := (List.nodup_append.mp (by simpa [List.map_append] using hIdsUnique)).2.1
        exact (List.nodup_cons.mp hN).1
      have hOne : ∃ sl1 l1,
          sl1.goal = sl.goal ∧ sl1.taskID = sl.taskID ∧ sl1.holderClaimed = sl.holderClaimed ∧
          sl1.reviewDisps = sl.reviewDisps ∧ sl1.doneCommitted = sl.doneCommitted ∧
          sl1.execBound = sl.execBound ∧ sl1.execRound = sl.execRound ∧ sl1.wrapUpGrantActive = sl.wrapUpGrantActive ∧
          sl1.withdrawalAuth = sl.withdrawalAuth ∧
          (sl1.goal = .deliver → sl1.cancelArchived = none) ∧
          (sl1.goal = .cancel → ∃ ac auth, sl1.cancelArchived = some ac ∧ sl1.withdrawalAuth = some auth ∧
            ReviewAdvanceEvidence.nonblank auth.decisionRef = true ∧ ac.decisionRef = auth.decisionRef ∧
            WorkflowRecords.readsCancelled ac.record.val = true) ∧
          l1.seq = l.seq ∧ l1.activation = l.activation ∧ l1.cards = l.cards ∧
          (∀ tid, tid ≠ sl.taskID → l1.boardCards tid = l.boardCards tid) ∧
          l1.boardCards sl.taskID = (match m.goal with | .deliver => some .review | .cancel => some .archived) ∧
          WorkflowProgress.Path IntakeStep
            ⟨.singleBatch (.intake (doneMs ++ [m] ++ restMs)), doneSlots ++ [sl] ++ restSlots, l⟩
            ⟨.singleBatch (.intake (doneMs ++ [WorkflowProgress.expected m.goal] ++ restMs)),
              doneSlots ++ [sl1] ++ restSlots, l1⟩ := by
        rcases m with ⟨g, st⟩ | stored
        · cases g with
          | cancel =>
            obtain ⟨auth, hAuth, hReas, hRefKind, hRefNB⟩ := hRemWithdraw sl List.mem_cons_self hGoalHd
            have hTD : ceAccepts "terminationDecision"
                [ReviewAdvanceEvidence.nonblank auth.reasonText, ReviewAdvanceEvidence.nonblank auth.decisionRef] = true := by
              rw [hReas, hRefNB]; decide
            have hW : WorkflowRecords.archiveWrite st .cancelled (ReviewAdvanceEvidence.nonblank auth.reasonText) auth.refKind =
                some WorkflowRecords.authorized.val := by
              rw [hReas, hRefKind]; exact WorkflowRecords.withdrawal_checked st
            have hRC : WorkflowRecords.readsCancelled WorkflowRecords.authorized.val = true := by decide
            let ac : ArchivedCancellation := ⟨WorkflowRecords.authorized, auth.decisionRef⟩
            have hStp : IntakeStep
                ⟨.singleBatch (.intake (doneMs ++ [.task .cancel st] ++ restMs)), doneSlots ++ [sl] ++ restSlots, l⟩
                ⟨.singleBatch (.intake (doneMs ++ [.archived WorkflowRecords.authorized] ++ restMs)),
                  doneSlots ++ [{ sl with cancelArchived := some ac }] ++ restSlots,
                  { l with boardCards := updateMap l.boardCards sl.taskID (some .archived) }⟩ := by
              refine ⟨⟨.archiveCancel, trivial, ?_⟩, _, rfl⟩
              simpa [replaceSlot, ac, WorkflowRecords.authorized] using
                LabeledStep.archiveCancelledMember (after := restSlots) auth .cancelled
                  WorkflowRecords.authorized.val hLen hGoalHd hAuth hTD hW hRC
            exact ⟨{ sl with cancelArchived := some ac },
              { l with boardCards := updateMap l.boardCards sl.taskID (some .archived) },
              rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
              (fun h => by rw [hGoalHd] at h; cases h),
              (fun _ => ⟨ac, auth, rfl, hAuth, hRefNB, rfl, hRC⟩),
              rfl, rfl, rfl, (fun tid hne => by simp [updateMap, hne]),
              (by simp [updateMap, WorkflowProgress.Member.goal]), .cons hStp (.nil _)⟩
          | deliver =>
            obtain ⟨a1, a2, a3⟩ := WorkflowRecords.intake_checked
            have hDelNone : sl.cancelArchived = none := (hRemCancelSync 0 sl rfl).1 hGoalHd
            cases st with
            | review =>
              have hBC : l.boardCards sl.taskID = some .review := by
                have h0 := hRemCol 0 sl rfl
                simpa [memberColOfBoard, ← hLen, intakeToCol] using h0
              exact ⟨sl, l, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
                (fun _ => hDelNone), (fun h => by rw [hGoalHd] at h; cases h),
                rfl, rfl, rfl, (fun _ _ => rfl), hBC, .nil _⟩
            | working =>
              have hS3 : IntakeStep
                  ⟨.singleBatch (.intake (doneMs ++ [.task .deliver .working] ++ restMs)), doneSlots ++ [sl] ++ restSlots, l⟩
                  ⟨.singleBatch (.intake (doneMs ++ [.task .deliver .review] ++ restMs)), doneSlots ++ [sl] ++ restSlots,
                    { l with boardCards := updateMap l.boardCards sl.taskID (some .review) }⟩ :=
                ⟨⟨.intakeAdvance, trivial, LabeledStep.advanceIntakeMember hLen hGoalHd a3⟩, _, rfl⟩
              exact ⟨sl, { l with boardCards := updateMap l.boardCards sl.taskID (some .review) },
                rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
                (fun _ => hDelNone), (fun h => by rw [hGoalHd] at h; cases h),
                rfl, rfl, rfl, (fun tid hne => by simp [updateMap, hne]),
                (by simp [updateMap, WorkflowProgress.Member.goal]), .cons hS3 (.nil _)⟩
            | todo =>
              have hS2 : IntakeStep
                  ⟨.singleBatch (.intake (doneMs ++ [.task .deliver .todo] ++ restMs)), doneSlots ++ [sl] ++ restSlots, l⟩
                  ⟨.singleBatch (.intake (doneMs ++ [.task .deliver .working] ++ restMs)), doneSlots ++ [sl] ++ restSlots,
                    { l with boardCards := updateMap l.boardCards sl.taskID (some .working) }⟩ :=
                ⟨⟨.intakeAdvance, trivial, LabeledStep.advanceIntakeMember hLen hGoalHd a2⟩, _, rfl⟩
              let lW : ProjectLedger := { l with boardCards := updateMap l.boardCards sl.taskID (some .working) }
              have hS3 : IntakeStep
                  ⟨.singleBatch (.intake (doneMs ++ [.task .deliver .working] ++ restMs)), doneSlots ++ [sl] ++ restSlots, lW⟩
                  ⟨.singleBatch (.intake (doneMs ++ [.task .deliver .review] ++ restMs)), doneSlots ++ [sl] ++ restSlots,
                    { lW with boardCards := updateMap lW.boardCards sl.taskID (some .review) }⟩ :=
                ⟨⟨.intakeAdvance, trivial, LabeledStep.advanceIntakeMember hLen hGoalHd a3⟩, _, rfl⟩
              exact ⟨sl, { lW with boardCards := updateMap lW.boardCards sl.taskID (some .review) },
                rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
                (fun _ => hDelNone), (fun h => by rw [hGoalHd] at h; cases h),
                rfl, rfl, rfl, (fun tid hne => by simp [updateMap, hne, lW]),
                (by simp [updateMap, WorkflowProgress.Member.goal]), .cons hS2 (.cons hS3 (.nil _))⟩
            | backlog =>
              have hS1 : IntakeStep
                  ⟨.singleBatch (.intake (doneMs ++ [.task .deliver .backlog] ++ restMs)), doneSlots ++ [sl] ++ restSlots, l⟩
                  ⟨.singleBatch (.intake (doneMs ++ [.task .deliver .todo] ++ restMs)), doneSlots ++ [sl] ++ restSlots,
                    { l with boardCards := updateMap l.boardCards sl.taskID (some .todo) }⟩ :=
                ⟨⟨.intakeAdvance, trivial, LabeledStep.advanceIntakeMember hLen hGoalHd a1⟩, _, rfl⟩
              let lT : ProjectLedger := { l with boardCards := updateMap l.boardCards sl.taskID (some .todo) }
              have hS2 : IntakeStep
                  ⟨.singleBatch (.intake (doneMs ++ [.task .deliver .todo] ++ restMs)), doneSlots ++ [sl] ++ restSlots, lT⟩
                  ⟨.singleBatch (.intake (doneMs ++ [.task .deliver .working] ++ restMs)), doneSlots ++ [sl] ++ restSlots,
                    { lT with boardCards := updateMap lT.boardCards sl.taskID (some .working) }⟩ :=
                ⟨⟨.intakeAdvance, trivial, LabeledStep.advanceIntakeMember hLen hGoalHd a2⟩, _, rfl⟩
              let lW : ProjectLedger := { lT with boardCards := updateMap lT.boardCards sl.taskID (some .working) }
              have hS3 : IntakeStep
                  ⟨.singleBatch (.intake (doneMs ++ [.task .deliver .working] ++ restMs)), doneSlots ++ [sl] ++ restSlots, lW⟩
                  ⟨.singleBatch (.intake (doneMs ++ [.task .deliver .review] ++ restMs)), doneSlots ++ [sl] ++ restSlots,
                    { lW with boardCards := updateMap lW.boardCards sl.taskID (some .review) }⟩ :=
                ⟨⟨.intakeAdvance, trivial, LabeledStep.advanceIntakeMember hLen hGoalHd a3⟩, _, rfl⟩
              exact ⟨sl, { lW with boardCards := updateMap lW.boardCards sl.taskID (some .review) },
                rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
                (fun _ => hDelNone), (fun h => by rw [hGoalHd] at h; cases h),
                rfl, rfl, rfl, (fun tid hne => by simp [updateMap, hne, lW, lT]),
                (by simp [updateMap, WorkflowProgress.Member.goal]), .cons hS1 (.cons hS2 (.cons hS3 (.nil _)))⟩
        · have hStEq : stored = WorkflowRecords.authorized := by
            rcases stored with ⟨v, hv⟩; rcases WorkflowRecords.authorized with ⟨v0, hv0⟩
            cases hv; cases hv0; rfl
          subst hStEq
          have hColArch : memberColOfBoard (.intake (doneMs ++ [.archived WorkflowRecords.authorized] ++ restMs)) (doneSlots.length + 0) = some .archived := by
            simp [memberColOfBoard, ← hLen]
          have hBC : l.boardCards sl.taskID = some .archived := by
            have h0 := hRemCol 0 sl rfl
            simpa [memberColOfBoard, ← hLen] using h0
          have hArchOK := (hRemCancelSync 0 sl rfl).2 hGoalHd (by simpa [List.append_assoc] using hColArch)
          exact ⟨sl, l, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
            (fun h => by rw [hGoalHd] at h; cases h), (fun _ => hArchOK),
            rfl, rfl, rfl, (fun _ _ => rfl), hBC, .nil _⟩
      obtain ⟨sl1, l1, hG1, hId1, hH1, hD1, hDc1, hEb1, hEa1, hWg1, hWa1, hDel1, hCan1, hSeq1, hAct1, hC1, hOtherBC1, hSlBC1, pOne⟩ := hOne
      obtain ⟨finRest, l', pRest, hSeqR, hActR, hCR, hGR, hIdR, hHR, hDR, hDcR, hEbR, hEaR, hWgR, hWaR, hAllR, hColR⟩ :=
        ih (doneMs ++ [WorkflowProgress.expected m.goal]) (doneSlots ++ [sl1]) restSlots l1
          (by simp [hLen]) hRestLen
          (by simp [hGoalsDone, hG1, hGoalHd]; cases m.goal <;> rfl) hGoalTl
          (by simpa [List.append_assoc, hId1] using hIdsUnique)
          (fun i x hx => by
            by_cases hLt : i < doneSlots.length
            · rw [List.getElem?_append_left hLt] at hx
              have hNe : x.taskID ≠ sl.taskID := fun heq =>
                hSlNotInDone (heq ▸ List.mem_map.mpr ⟨x, List.mem_of_getElem? hx, rfl⟩)
              rw [hOtherBC1 x.taskID hNe, hDoneCol i x hx]
              simp [memberColOfBoard, List.getElem?_append_left (by omega : i < doneMs.length), List.append_assoc]
            · have hEq : i = doneSlots.length := by
                have hLen2 : (doneSlots ++ [sl1]).length = doneSlots.length + 1 := by simp
                have hLt2 : i < (doneSlots ++ [sl1]).length := (List.getElem?_eq_some_iff.mp hx).1
                omega
              subst hEq; simp at hx; subst hx
              rw [hId1, hSlBC1]
              simp only [memberColOfBoard, List.append_assoc, ← hLen,
                List.getElem?_append_right (Nat.le_refl _), Nat.sub_self, List.singleton_append,
                List.getElem?_cons_zero]
              cases m.goal <;> rfl)
          (fun i x hx => by
            have hNe : x.taskID ≠ sl.taskID := fun heq =>
              hSlNotInRest (heq ▸ List.mem_map.mpr ⟨x, List.mem_of_getElem? hx, rfl⟩)
            rw [hOtherBC1 x.taskID hNe, hRemCol (i + 1) x hx]
            simp only [memberColOfBoard, List.length_append, List.length_singleton, List.append_assoc, ← hLen]
            have hGe : doneMs.length ≤ doneMs.length + (i + 1) := by omega
            have hGe2 : doneMs.length ≤ doneMs.length + 1 + i := by omega
            rw [List.getElem?_append_right hGe, List.getElem?_append_right hGe2]
            have hSub : doneMs.length + (i + 1) - doneMs.length = i + 1 := by omega
            have hSub2 : doneMs.length + 1 + i - doneMs.length = i + 1 := by omega
            rw [hSub, hSub2]; simp)
          (fun i x hx => by
            have hOld := hRemCancelSync (i + 1) x hx
            refine ⟨hOld.1, fun hCan hArch => hOld.2 hCan ?_⟩
            simp only [memberColOfBoard, List.length_append, List.length_singleton, List.append_assoc, ← hLen] at hArch ⊢
            have hGe : doneMs.length ≤ doneMs.length + (i + 1) := by omega
            have hGe2 : doneMs.length ≤ doneMs.length + 1 + i := by omega
            rw [List.getElem?_append_right hGe2] at hArch
            rw [List.getElem?_append_right hGe]
            have hSub : doneMs.length + (i + 1) - doneMs.length = i + 1 := by omega
            have hSub2 : doneMs.length + 1 + i - doneMs.length = i + 1 := by omega
            rw [hSub2] at hArch; rw [hSub]; simpa using hArch)
          (fun x hx => hRemWithdraw x (List.mem_cons_of_mem _ hx))
      refine ⟨sl1 :: finRest, l', ?_, hSeqR.trans hSeq1, hActR.trans hAct1, hCR.trans hC1,
        by simp [hG1, hGR], by simp [hId1, hIdR], by simp [hH1, hHR], by simp [hD1, hDR],
        by simp [hDc1, hDcR], by simp [hEb1, hEbR], by simp [hEa1, hEaR], by simp [hWg1, hWgR], by simp [hWa1, hWaR], ?_, ?_⟩
      · have pOne' : WorkflowProgress.Path IntakeStep
            ⟨.singleBatch (.intake (doneMs ++ m :: restMs)), doneSlots ++ sl :: restSlots, l⟩
            ⟨.singleBatch (.intake ((doneMs ++ [WorkflowProgress.expected m.goal]) ++ restMs)),
              (doneSlots ++ [sl1]) ++ restSlots, l1⟩ := by simpa [List.append_assoc] using pOne
        simpa [List.append_assoc] using pOne'.append pRest
      · intro x hx
        rcases List.mem_cons.mp hx with rfl | hx'
        · exact ⟨hDel1, hCan1⟩
        · exact hAllR x hx'
      · intro i x hx
        simpa [List.append_assoc] using hColR i x (by simpa [List.append_assoc] using hx)

/-! ## Universal 8-constructor board completion from `ConsistentState` -/

theorem map_expected_goals (gs : List WorkflowProgress.Goal) :
    (gs.map WorkflowProgress.expected).map WorkflowProgress.Member.goal = gs := by
  induction gs with
  | nil => rfl
  | cons g rest ih => cases g <;> simp [WorkflowProgress.expected, WorkflowProgress.Member.goal, ih]

/-- **Universal atomic board completion** from ANY `ConsistentState` whose core
is a single-batch `Board` or a `.jointReview (.delivery b)` state (all 8
`WorkflowProgress.Board` constructors), consuming explicit external claims for
`.deliver` cards and explicit card-bound `WithdrawalGrant`s for `.cancel` cards. -/
theorem finish_board_from_consistent
    (isJoint : Bool) (oracle : ExecAuthOracle)
    (b : WorkflowProgress.Board) (slots : List MemberSlot) (l : ProjectLedger)
    (hCons : ConsistentState ⟨if isJoint then .jointReview (.delivery b) else .singleBatch b, slots, l⟩)
    (hHolders : ∀ sl ∈ slots, sl.goal = .deliver → sl.holderClaimed = true)
    (hExec : ∀ i sl, slots[i]? = some sl → sl.goal = .deliver →
      SlotExecAuthorized (if isJoint then .jointReview (.delivery b) else .singleBatch b) i sl oracle)
    (hWithdraw : ∀ xs, b = .intake xs → ∀ sl ∈ slots, sl.goal = .cancel →
      ∃ auth, sl.withdrawalAuth = some auth ∧ ReviewAdvanceEvidence.nonblank auth.reasonText = true ∧
        auth.refKind = .authorized ∧ ReviewAdvanceEvidence.nonblank auth.decisionRef = true)
    (hSeqRoom : l.seq + (slots.map fun sl => sl.reviewDisps.length).sum < uint64Limit)
    (hNextRoom : ∀ sl ∈ slots, (cardOrInit l sl.taskID).next + sl.reviewDisps.length < uint64Limit)
    (hIntakeSingle : ∀ xs, b = .intake xs → isJoint = false) :
    let core0 : FlowCore := if isJoint then .jointReview (.delivery b) else .singleBatch b
    ∃ t : UnifiedState,
      WorkflowProgress.Path RecordedStep ⟨core0, slots, l⟩ t ∧
      cardOutcomes t = some (slots.map expectedTerminalOfSlot) := by
  have hFromReview : ∀ (gs : List WorkflowProgress.Goal) (q : WorkflowRecords.Review)
      (slots' : List MemberSlot) (l' : ProjectLedger)
      (hC : ConsistentState ⟨if isJoint then .jointReview (.delivery (.review gs q)) else .singleBatch (.review gs q), slots', l'⟩)
      (hH' : ∀ sl ∈ slots', sl.goal = .deliver → sl.holderClaimed = true)
      (hE' : ∀ i sl, slots'[i]? = some sl → sl.goal = .deliver →
        SlotExecAuthorized (if isJoint then .jointReview (.delivery (.review gs q)) else .singleBatch (.review gs q)) i sl oracle)
      (hS' : l'.seq + (slots'.map fun sl => sl.reviewDisps.length).sum < uint64Limit)
      (hN' : ∀ sl ∈ slots', (cardOrInit l' sl.taskID).next + sl.reviewDisps.length < uint64Limit),
      ∃ t, WorkflowProgress.Path RecordedStep
          ⟨if isJoint then .jointReview (.delivery (.review gs q)) else .singleBatch (.review gs q), slots', l'⟩ t ∧
        cardOutcomes t = some (slots'.map expectedTerminalOfSlot) := by
    intro gs q slots' l' hC hH' hE' hS' hN'
    have hLive : 0 < gs.count .deliver := by cases isJoint <;> exact hC.coherent
    have p1 := lift_nonTerminal_path (isJoint := isJoint) (slots := slots') (l := l') (review_to_transfer gs q hLive)
    have hConsT : ConsistentState ⟨if isJoint then .jointReview (.delivery (.transfer gs GroupPushRecovery.start)) else .singleBatch (.transfer gs GroupPushRecovery.start), slots', l'⟩ := {
      goalsMatch := by cases isJoint <;> exact hC.goalsMatch
      idsUnique := hC.idsUnique
      coherent := by cases isJoint <;> exact ⟨hLive, .initial⟩
      slotCol := by intro i sl hi; cases isJoint <;> exact hC.slotCol i sl hi
      cardValid := hC.cardValid
      doneSync := by intro i sl hi; cases isJoint <;> exact hC.doneSync i sl hi
      cancelSync := by intro i sl hi; cases isJoint <;> exact hC.cancelSync i sl hi
      execSync := by intro i sl hi; cases isJoint <;> exact hC.execSync i sl hi
      grantSync := by intro i sl hi hg; cases isJoint <;> exact hC.grantSync i sl hi hg
    }
    obtain ⟨t, p2, hOut⟩ := finish_transfer_from_consistent isJoint oracle gs GroupPushRecovery.start slots' l' hConsT hH'
      (fun i sl hi hg => by
        have he := hE' i sl hi hg; cases isJoint <;> simpa [SlotExecAuthorized, BoardExecAuthorized] using he) hS' hN'
    exact ⟨t, p1.append p2, hOut⟩
  cases b with
  | transfer gs snap =>
    exact finish_transfer_from_consistent isJoint oracle gs snap slots l hCons hHolders hExec hSeqRoom hNextRoom
  | review gs q =>
    exact hFromReview gs q slots l hCons hHolders hExec hSeqRoom hNextRoom
  | uploading stored rest fresh =>
    have hLive : 0 < (WorkflowProgress.pageGoals (stored ++ rest)).count .deliver := by cases isJoint <;> exact hCons.coherent.1
    have hOrd : WorkflowProgress.Ordered (stored ++ rest) := by cases isJoint <;> exact hCons.coherent.2
    let ps := stored ++ rest
    have p1 := lift_nonTerminal_path (isJoint := isJoint) (slots := slots) (l := l)
      (upload_to_transfer stored rest fresh hLive hOrd)
    have hConsT : ConsistentState ⟨if isJoint then .jointReview (.delivery (.transfer (WorkflowProgress.pageGoals ps) GroupPushRecovery.start)) else .singleBatch (.transfer (WorkflowProgress.pageGoals ps) GroupPushRecovery.start), slots, l⟩ := {
      goalsMatch := by cases isJoint <;> exact hCons.goalsMatch
      idsUnique := hCons.idsUnique
      coherent := by cases isJoint <;> exact ⟨hLive, .initial⟩
      slotCol := by intro i sl hi; cases isJoint <;> exact hCons.slotCol i sl hi
      cardValid := hCons.cardValid
      doneSync := by intro i sl hi; cases isJoint <;> exact hCons.doneSync i sl hi
      cancelSync := by intro i sl hi; cases isJoint <;> exact hCons.cancelSync i sl hi
      execSync := by intro i sl hi; cases isJoint <;> exact hCons.execSync i sl hi
      grantSync := by intro i sl hi hg; cases isJoint <;> exact hCons.grantSync i sl hi hg
    }
    obtain ⟨t, p2, hOut⟩ := finish_transfer_from_consistent isJoint oracle (WorkflowProgress.pageGoals ps) GroupPushRecovery.start slots l hConsT hHolders
      (fun i sl hi hg => by
        have he := hExec i sl hi hg; cases isJoint <;> simpa [SlotExecAuthorized, BoardExecAuthorized] using he) hSeqRoom hNextRoom
    exact ⟨t, p1.append p2, hOut⟩
  | received =>
    let midSnap : GroupPushRecovery.Snapshot := {GroupPushRecovery.start with phase := GroupPushRecovery.Phase.pushing}
    let applied : GroupPushRecovery.Snapshot := {midSnap with targetAdvanced := true}
    have hStep : NonTerminalBoardStep .received (.transfer WorkflowProgress.handoffRoster applied) :=
      .applyReceived (by decide +kernel)
    have hReach : GroupPushRecovery.Reachable applied :=
      GroupPushRecovery.transfer_reachable (.step (t := midSnap) .initial .intent (by decide +kernel)) .push (by decide +kernel)
    have p1 := lift_nonTerminal_path (isJoint := isJoint) (slots := slots) (l := l) (.cons hStep (.nil _))
    have hConsT : ConsistentState ⟨if isJoint then .jointReview (.delivery (.transfer WorkflowProgress.handoffRoster applied)) else .singleBatch (.transfer WorkflowProgress.handoffRoster applied), slots, l⟩ := {
      goalsMatch := by cases isJoint <;> exact hCons.goalsMatch
      idsUnique := hCons.idsUnique
      coherent := by cases isJoint <;> exact ⟨by decide, hReach⟩
      slotCol := by intro i sl hi; cases isJoint <;> exact hCons.slotCol i sl hi
      cardValid := hCons.cardValid
      doneSync := by intro i sl hi; cases isJoint <;> exact hCons.doneSync i sl hi
      cancelSync := by intro i sl hi; cases isJoint <;> exact hCons.cancelSync i sl hi
      execSync := by intro i sl hi; cases isJoint <;> exact hCons.execSync i sl hi
      grantSync := by intro i sl hi hg; cases isJoint <;> exact hCons.grantSync i sl hi hg
    }
    obtain ⟨t, p2, hOut⟩ := finish_transfer_from_consistent isJoint oracle WorkflowProgress.handoffRoster applied slots l hConsT hHolders
      (fun i sl hi hg => by
        have he := hExec i sl hi hg; cases isJoint <;> simpa [SlotExecAuthorized, BoardExecAuthorized] using he) hSeqRoom hNextRoom
    exact ⟨t, p1.append p2, hOut⟩
  | racing es =>
    obtain ⟨more, c, hOk⟩ := InFlightPush.every_prefix_can_settle es
    have p1 := lift_nonTerminal_path (isJoint := isJoint) (slots := slots) (l := l)
      ((race_nonTerminal es more).append (.cons (.replacementReceipt hOk) (.nil _)))
    have hColEq : ∀ i, memberColOfBoard (.replacement c false false) i = memberColOfBoard (.racing es) i := by
      intro i; match i with | 0 | 1 | 2 | _ + 3 => rfl
    have hConsR : ConsistentState ⟨if isJoint then .jointReview (.delivery (.replacement c false false)) else .singleBatch (.replacement c false false), slots, l⟩ := {
      goalsMatch := by cases isJoint <;> exact hCons.goalsMatch
      idsUnique := hCons.idsUnique
      coherent := by cases isJoint <;> trivial
      slotCol := by intro i sl hi; cases isJoint <;> simpa [memberColOfCore, hColEq] using hCons.slotCol i sl hi
      cardValid := hCons.cardValid
      doneSync := by intro i sl hi; cases isJoint <;> simpa [memberColOfCore, hColEq] using hCons.doneSync i sl hi
      cancelSync := by intro i sl hi; cases isJoint <;> simpa [memberColOfCore, hColEq] using hCons.cancelSync i sl hi
      execSync := by intro i sl hi; cases isJoint <;> exact hCons.execSync i sl hi
      grantSync := by intro i sl hi hg; cases isJoint <;> exact hCons.grantSync i sl hi hg
    }
    obtain ⟨t, p2, hOut⟩ := finish_replacement_from_consistent isJoint oracle c false false slots l hConsR hHolders
      (fun i sl hi hg => by
        have he := hExec i sl hi hg; cases isJoint <;> simpa [SlotExecAuthorized, BoardExecAuthorized] using he) hSeqRoom hNextRoom
    exact ⟨t, p1.append p2, hOut⟩
  | replacement c a b =>
    exact finish_replacement_from_consistent isJoint oracle c a b slots l hCons hHolders hExec hSeqRoom hNextRoom
  | wrap xs =>
    have hGoalsEq : slots.map MemberSlot.goal = xs.map wrapGoalOf := by cases isJoint <;> exact hCons.goalsMatch
    have hLenXs : xs.length = slots.length := by
      have := congrArg List.length hGoalsEq; simp at this; exact this.symm
    obtain ⟨finSlots, l', pWrap, hFinGoals, hFinWith, hFinAll⟩ :=
      finish_wrap_suffix isJoint oracle [] xs [] slots l rfl hLenXs rfl hGoalsEq
        hCons.idsUnique (fun _ h => by cases h)
        (fun sl hsl hCan => by
          obtain ⟨i, hi⟩ := List.mem_iff_getElem?.mp hsl
          have hXsi : xs[i]? = some none := by
            have hm := congrArg (fun ys => ys[i]?) hGoalsEq
            rw [List.getElem?_map, hi, Option.map_some, hCan, List.getElem?_map] at hm
            cases hxi : xs[i]? with
            | none => simp [hxi] at hm
            | some ow => cases ow <;> simp [hxi, wrapGoalOf] at hm ⊢
          have hColI : memberColOfCore (if isJoint then .jointReview (.delivery (.wrap xs)) else .singleBatch (.wrap xs)) i = some .archived := by
            cases isJoint <;> simp [memberColOfCore, memberColOfBoard, hXsi]
          exact ((hCons.cancelSync i sl hi).2 hCan).mp hColI)
        (fun i sl hi hDeliv => by
          have hXsi : ∃ w, xs[i]? = some (some w) := by
            have hm := congrArg (fun ys => ys[i]?) hGoalsEq
            rw [List.getElem?_map, hi, Option.map_some, hDeliv, List.getElem?_map] at hm
            cases hxi : xs[i]? with
            | none => simp [hxi] at hm
            | some ow =>
              cases ow with
              | none => simp [hxi, wrapGoalOf] at hm
              | some w => exact ⟨w, rfl⟩
          rcases hXsi with ⟨w, hw⟩
          have hColI : memberColOfCore (if isJoint then .jointReview (.delivery (.wrap xs)) else .singleBatch (.wrap xs)) i = some (wrapToCol w) := by
            cases isJoint <;> simp [memberColOfCore, memberColOfBoard, hw]
          have hExI := hExec i sl hi hDeliv
          refine ⟨hHolders sl (List.mem_of_getElem? hi) hDeliv, ?_, ?_, ?_, ?_⟩
          · have hD := (hCons.doneSync i sl hi).1
            rw [hColI] at hD; simp only [hw, Option.some.injEq]
            exact hD.trans (by cases w <;> simp [wrapToCol])
          · rintro (hP | hA)
            · have hP' : xs[i]? = some (some .prepared) := by simpa using hP
              have hEx := hCons.execSync i sl hi
              cases isJoint <;> (simp [wrapExecConsistent, hP'] at hEx; exact hEx.2)
            · have hA' : xs[i]? = some (some .accepted) := by simpa using hA
              have hEx := hCons.execSync i sl hi
              cases isJoint <;> (simp [wrapExecConsistent, hA'] at hEx; exact hEx.2)
          · cases isJoint <;> exact hExI
          · rw [hCons.slotCol i sl hi, hColI, hw]; rfl)
        hCons.cardValid hSeqRoom hNextRoom
    refine ⟨⟨if isJoint then .jointReview (.delivery (.wrap (xs.map finishedWrap))) else .singleBatch (.wrap (xs.map finishedWrap)), finSlots, l'⟩,
      pWrap, ?_⟩
    have hOut := cardOutcomes_of_done_wrap
      (if isJoint then .jointReview (.delivery (.wrap (xs.map finishedWrap))) else .singleBatch (.wrap (xs.map finishedWrap)))
      xs finSlots l' (by cases isJoint <;> simp) (hFinGoals.trans hGoalsEq) hFinAll
    rw [hOut, map_expectedTerminal_eq hFinGoals hFinWith]
  | intake xs =>
    have hF : isJoint = false := hIntakeSingle xs rfl
    subst hF
    simp only [Bool.false_eq_true, ↓reduceIte] at hCons hExec ⊢
    have hGoalsEq : slots.map MemberSlot.goal = xs.map WorkflowProgress.Member.goal := hCons.goalsMatch
    have hLenXs : xs.length = slots.length := by
      have := congrArg List.length hGoalsEq; simp at this; exact this.symm
    obtain ⟨finSlots, l1, pIn, hSeq1, _, hC1, hFG, hFId, hFH, hFD, hFDc, hFEb, hFEa, hFWg, hFWa, hFAll, hFCol⟩ :=
      finish_intake_members [] xs [] slots l rfl hLenXs rfl hGoalsEq hCons.idsUnique
        (fun _ _ h => by cases h) (fun i sl hi => by simpa [memberColOfCore] using hCons.slotCol i sl hi)
        (fun i sl hi => ⟨fun hd => ((hCons.cancelSync i sl hi).1 hd).1,
          fun hc ha => ((hCons.cancelSync i sl hi).2 hc).mp (by simpa [memberColOfCore] using ha)⟩)
        (hWithdraw xs rfl)
    have pIn := intake_recorded pIn
    let gs := xs.map WorkflowProgress.Member.goal
    by_cases hZero : gs.count .deliver = 0
    · refine ⟨⟨.singleBatch (.intake (gs.map WorkflowProgress.expected)), finSlots, l1⟩, pIn, ?_⟩
      have onlyCancel : ∀ g ∈ gs, g = .cancel := by
        intro g hg; cases g with | cancel => rfl | deliver => have := List.count_pos_iff.mpr hg; omega
      have hAllArch : (gs.map WorkflowProgress.expected).all (fun m => match m with | .archived c => WorkflowRecords.readsCancelled c.val | .task .. => false) = true := by
        apply List.all_eq_true.mpr; intro x hx
        obtain ⟨g, hg, rfl⟩ := List.mem_map.mp hx
        rw [onlyCancel g hg]; decide
      have hOutIn : WorkflowProgress.outcomes (.intake (gs.map WorkflowProgress.expected)) = some gs := by
        have hEq : gs = List.replicate gs.length .cancel := List.eq_replicate_iff.mpr ⟨rfl, onlyCancel⟩
        simp only [WorkflowProgress.outcomes, List.length_map]
        change (if (gs.map WorkflowProgress.expected).all (fun m => match m with | .archived c => WorkflowRecords.readsCancelled c.val | .task .. => false) = true
          then some (List.replicate gs.length .cancel) else none) = some gs
        rw [hAllArch]; simp [← hEq]
      have hFinGs : finSlots.map MemberSlot.goal = gs := hFG.trans hGoalsEq
      unfold cardOutcomes
      simp only [FlowCore.outcomes, hOutIn, hFinGs, beq_self_eq_true, ↓reduceIte]
      rw [← map_expectedTerminal_eq hFG hFWa]
      have hEveryCan : ∀ sl ∈ finSlots, sl.goal = .cancel := fun sl hsl =>
        onlyCancel sl.goal (by rw [← hFinGs]; exact List.mem_map.mpr ⟨sl, hsl, rfl⟩)
      have hMapFin : ∀ (ys : List MemberSlot), (∀ sl ∈ ys, sl.goal = .cancel) →
          (∀ sl ∈ ys, sl.goal = .cancel → ∃ ac auth, sl.cancelArchived = some ac ∧ sl.withdrawalAuth = some auth ∧
            ReviewAdvanceEvidence.nonblank auth.decisionRef = true ∧ ac.decisionRef = auth.decisionRef ∧
            WorkflowRecords.readsCancelled ac.record.val = true) →
          ys.mapM (fun sl => match sl.goal with
            | .deliver => if sl.doneCommitted = true then some CardTerminal.done else none
            | .cancel => match sl.cancelArchived, sl.withdrawalAuth with
              | some ac, some auth =>
                if (ReviewAdvanceEvidence.nonblank auth.decisionRef && ac.decisionRef == auth.decisionRef &&
                    WorkflowRecords.readsCancelled ac.record.val) = true
                then some (CardTerminal.archivedCancelled ac.record ac.decisionRef) else none
              | _, _ => none) =
          some (ys.map expectedTerminalOfSlot) := by
        intro ys hC hA
        induction ys with
        | nil => rfl
        | cons sl rest ih =>
          simp only [List.mapM_cons, List.map_cons]
          have hCan := hC sl List.mem_cons_self
          obtain ⟨ac, auth, hac, hauth, hnb, hrefeq, hrc⟩ := hA sl List.mem_cons_self hCan
          have hRecEq : ac.record = WorkflowRecords.authorized := by
            rcases ac with ⟨⟨v, hv⟩, dr⟩; rcases WorkflowRecords.authorized with ⟨v0, hv0⟩
            cases hv; cases hv0; rfl
          simp only [hCan, hac, hauth, hnb, hrefeq, beq_self_eq_true, Bool.and_self,
            expectedTerminalOfSlot, hRecEq, bind, Option.bind]
          rw [ih (fun x hx => hC x (List.mem_cons_of_mem _ hx)) (fun x hx => hA x (List.mem_cons_of_mem _ hx))]
          rfl
      exact hMapFin finSlots hEveryCan (fun x hx => (hFAll x hx).2)
    · have hLive : 0 < gs.count .deliver := by omega
      have hReady := map_expected_goals gs
      have hOpen : NonTerminalBoardStep (.intake (gs.map WorkflowProgress.expected)) (.review gs .running) := by
        simpa [hReady] using NonTerminalBoardStep.openPlan (xs := gs.map WorkflowProgress.expected)
          (by rw [hReady]) (by rw [hReady]; exact hLive) WorkflowRecords.review_checked.1
      have pOpen : WorkflowProgress.Path RecordedStep
          ⟨.singleBatch (.intake (gs.map WorkflowProgress.expected)), finSlots, l1⟩
          ⟨.singleBatch (.review gs .running), finSlots, l1⟩ :=
        .cons ⟨.board, trivial, .stepNonTerminalBoard (.single hOpen)⟩ (.nil _)
      have hColRev : ∀ i, memberColOfBoard (.review gs .running) i =
          memberColOfBoard (.intake (gs.map WorkflowProgress.expected)) i := fun i =>
        nonTerminalBoard_col hOpen i
      have hConsRev : ConsistentState ⟨.singleBatch (.review gs .running), finSlots, l1⟩ := {
        goalsMatch := hFG.trans hGoalsEq
        idsUnique := by simpa [hFId] using hCons.idsUnique
        coherent := hLive
        slotCol := fun i sl hi => by rw [hFCol i sl hi]; exact (hColRev i).symm
        cardValid := fun sl hsl => by
          obtain ⟨i, hi⟩ := List.mem_iff_getElem?.mp hsl
          have := congrArg (fun ys => ys[i]?) hFId
          rw [List.getElem?_map, hi, Option.map_some, List.getElem?_map] at this
          cases h0 : slots[i]? with
          | none => simp [h0] at this
          | some sl0 =>
            simp only [h0, Option.map_some, Option.some.injEq] at this
            simpa [cardOrInit, hC1, this] using hCons.cardValid sl0 (List.mem_of_getElem? h0)
        doneSync := fun i sl hi => by
          have hDc0 : sl.doneCommitted = false := by
            have := congrArg (fun ys => ys[i]?) hFDc
            rw [List.getElem?_map, hi, Option.map_some, List.getElem?_map] at this
            cases h0 : slots[i]? with
            | none => simp [h0] at this
            | some sl0 =>
              simp only [h0, Option.map_some, Option.some.injEq] at this
              have hd := (hCons.doneSync i sl0 h0).1
              have hNeDone : memberColOfCore (.singleBatch (.intake xs)) i ≠ some .done := by
                simp only [memberColOfCore, memberColOfBoard]
                cases xs[i]? with | none => simp | some m => cases m with | task _ st => cases st <;> simp [intakeToCol] | archived _ => simp
              rw [this]; exact Bool.eq_false_iff.mpr (fun h => hNeDone (hd.mp h))
          have hNeDone : memberColOfCore (.singleBatch (.review gs .running)) i ≠ some .done := by
            simp only [memberColOfCore, memberColOfBoard]
            cases gs[i]? with | none => simp | some g => cases g <;> simp
          exact ⟨⟨(fun h => by rw [hDc0] at h; cases h), (fun h => absurd h hNeDone)⟩, (fun _ => hDc0)⟩
        cancelSync := fun i sl hi => by
          have hAll := hFAll sl (List.mem_of_getElem? hi)
          have hGi : gs[i]? = some sl.goal := by
            have hm := congrArg (fun ys => ys[i]?) (hFG.trans hGoalsEq)
            rw [List.getElem?_map, hi, Option.map_some] at hm; exact hm.symm
          exact ⟨fun hd => ⟨hAll.1 hd, by simp [memberColOfCore, memberColOfBoard, hGi, hd]⟩,
            fun hc => ⟨fun _ => hAll.2 hc, fun _ => by simp [memberColOfCore, memberColOfBoard, hGi, hc]⟩⟩
        execSync := fun i sl hi => by
          have hEb := congrArg (fun ys => ys[i]?) hFEb
          have hWg := congrArg (fun ys => ys[i]?) hFWg
          rw [List.getElem?_map, hi, Option.map_some, List.getElem?_map] at hEb hWg
          cases h0 : slots[i]? with
          | none => simp [h0] at hEb
          | some sl0 =>
            simp only [h0, Option.map_some, Option.some.injEq] at hEb hWg
            have hEx0 := hCons.execSync i sl0 h0
            exact ⟨hEb.trans hEx0.1, hWg.trans hEx0.2⟩
        grantSync := fun i sl hi hg => by
          have := congrArg (fun ys => ys[i]?) hFWg
          rw [List.getElem?_map, hi, Option.map_some, List.getElem?_map] at this
          cases h0 : slots[i]? with
          | none => simp [h0] at this
          | some sl0 =>
            simp only [h0, Option.map_some, Option.some.injEq] at this
            have hW := (hCons.grantSync i sl0 h0 (this.symm.trans hg)).2.2.1
            cases hW
      }
      have hFinHolders : ∀ sl ∈ finSlots, sl.goal = .deliver → sl.holderClaimed = true := by
        intro sl hsl hDel
        obtain ⟨i, hi⟩ := List.mem_iff_getElem?.mp hsl
        have hEqG := congrArg (fun ys => ys[i]?) hFG
        have hEqH := congrArg (fun ys => ys[i]?) hFH
        rw [List.getElem?_map, hi, Option.map_some, List.getElem?_map] at hEqG hEqH
        cases h0 : slots[i]? with
        | none => simp [h0] at hEqG
        | some sl0 =>
          simp only [h0, Option.map_some, Option.some.injEq] at hEqG hEqH
          rw [hEqH]; exact hHolders sl0 (List.mem_of_getElem? h0) (hEqG.symm.trans hDel)
      have hFinExec : ∀ i sl, finSlots[i]? = some sl → sl.goal = .deliver →
          SlotExecAuthorized (.singleBatch (.review gs .running)) i sl oracle := by
        intro i sl hi hDel
        have hEqG := congrArg (fun ys => ys[i]?) hFG
        have hEqId := congrArg (fun ys => ys[i]?) hFId
        have hEqEr := congrArg (fun ys => ys[i]?) hFEa
        rw [List.getElem?_map, hi, Option.map_some, List.getElem?_map] at hEqG hEqId hEqEr
        cases h0 : slots[i]? with
        | none => simp [h0] at hEqG
        | some sl0 =>
          simp only [h0, Option.map_some, Option.some.injEq] at hEqG hEqId hEqEr
          have he0 := hExec i sl0 h0 (hEqG.symm.trans hDel)
          simpa [SlotExecAuthorized, BoardExecAuthorized, PreparedOrGrantAuthorized, nextWrapSlot, wrapDpOf, hEqId, hEqEr] using he0
      have hFinSeq : l1.seq + (finSlots.map fun sl => sl.reviewDisps.length).sum < uint64Limit := by
        have hMapEq : finSlots.map (fun sl => sl.reviewDisps.length) = slots.map (fun sl => sl.reviewDisps.length) := by
          have := congrArg (List.map List.length) hFD; simpa [List.map_map, Function.comp_def] using this
        rw [hSeq1, hMapEq]; exact hSeqRoom
      have hFinNext : ∀ sl ∈ finSlots, (cardOrInit l1 sl.taskID).next + sl.reviewDisps.length < uint64Limit := by
        intro sl hsl
        obtain ⟨i, hi⟩ := List.mem_iff_getElem?.mp hsl
        have hEqId := congrArg (fun ys => ys[i]?) hFId
        have hEqD := congrArg (fun ys => ys[i]?) hFD
        rw [List.getElem?_map, hi, Option.map_some, List.getElem?_map] at hEqId hEqD
        cases h0 : slots[i]? with
        | none => simp [h0] at hEqId
        | some sl0 =>
          simp only [h0, Option.map_some, Option.some.injEq] at hEqId hEqD
          simpa [cardOrInit, hC1, hEqId, hEqD] using hNextRoom sl0 (List.mem_of_getElem? h0)
      obtain ⟨t, pRev, hOut⟩ := hFromReview gs .running finSlots l1 hConsRev hFinHolders hFinExec hFinSeq hFinNext
      exact ⟨t, pIn.append (pOpen.append pRev), by rw [hOut, map_expectedTerminal_eq hFG hFWa]⟩

end KanderFormal.Proofs.ResidualProgressSuffix
