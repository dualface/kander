import KanderFormal.Proofs.WorkerRequestProgressPipeline

namespace KanderFormal.Proofs.WorkerRequestProgress

open KanderFormal KanderFormal.Proofs.Scalar

theorem at_most_once_typing {clP rqP wdP wrP : Params} {s : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s) :
    s.deliv.typedCount ≤ 1 ∧ (s.deliv.typedCount = 1 → s.deliv.delivered = true) :=
  have hi := reachable_joint_inv hp
  ⟨WorkerDelivery.typed_le_one hi.delivReach, WorkerDelivery.typed_implies_delivered hi.delivReach⟩

theorem crash_after_mark_never_retypes {clP rqP wdP wrP : Params} {s : JointState}
    (_hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hDel : s.deliv.delivered = true) :
    let restarted := { s.deliv with stage := 0 }
    step WD wdP (WorkerDelivery.enc restarted) ⟨"reserve", []⟩ = none ∧
    step WD wdP (WorkerDelivery.enc restarted) ⟨"resume", []⟩ = none ∧
    ∀ ok, step WD wdP (WorkerDelivery.enc restarted) ⟨"typePrompt", [boolV ok]⟩ = none :=
  ⟨by rw [WorkerDelivery.step_reserve]; simp [hDel],
   by rw [WorkerDelivery.step_resume]; simp [hDel],
   fun ok => by rw [WorkerDelivery.step_typePrompt]; simp⟩

theorem crash_before_mark_safely_resumes {wdP wrP : Params} {s : JointState}
    (hRes : s.deliv.srv = 1) (hNotDel : s.deliv.delivered = false) :
    let restarted : WorkerDelivery.Wd := { s.deliv with stage := 0 }
    step WG wrP (WorkerGuards.enc wgZero)
      ⟨"candidateFilter", [enumV 1, boolV true, boolV true, boolV false]⟩ =
      some (WorkerGuards.enc { wgZero with candidate := 2 }) ∧
    step WD wdP (WorkerDelivery.enc restarted) ⟨"resume", []⟩ =
      some (WorkerDelivery.enc ({ restarted with stage := 1 } : WorkerDelivery.Wd)) :=
  ⟨by rw [WorkerGuards.candidateFilter_spec wrP wgZero 1 (by decide)]; rfl,
   by rw [WorkerDelivery.step_resume]; simp [hRes, hNotDel]⟩

theorem legacy_reservation_never_typed {clP rqP wdP wrP : Params} {s : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hLeg : s.noteKind = .legacyReserved) :
    step WD wdP (WorkerDelivery.enc s.deliv) ⟨"resume", []⟩ = none ∧
    step WD wdP (WorkerDelivery.enc s.deliv) ⟨"markDelivered", []⟩ = none ∧
    ∀ ok, step WD wdP (WorkerDelivery.enc s.deliv) ⟨"typePrompt", [boolV ok]⟩ = none := by
  have hi := reachable_joint_inv hp
  obtain ⟨-, h1, h2, h3⟩ := WorkerDelivery.legacy_never_resumed_or_typed hi.delivReach (hi.legacyCoupling hLeg)
  exact ⟨h1, h2, h3⟩

theorem rebuilt_never_mutates_server_request {clP rqP wdP wrP : Params} {s : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s) (k : SlotKind)
    (hOpen : (s.slot k).war.attempt ≠ 0) (hReb : (s.slot k).war.rebuilt = true) :
    (0 < (s.slot k).expRev ∧ (s.slot k).expRev < s.req.rev) ∧
    (∀ holder cgen ans sameNote window card,
      step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV holder, natV cgen, enumV ans, natV (s.slot k).expRev, boolV sameNote, boolV window, natV card]⟩ = none ∧
      step SR rqP (ServerRequest.enc s.req)
        ⟨"answerSame", [boolV holder, natV cgen, enumV ans, natV (s.slot k).expRev, boolV sameNote, boolV window, natV card]⟩ = none) ∧
    step WAR wrP (WorkerAnswerReplay.enc (s.slot k).war) ⟨"sendRevConflict", []⟩ = none ∧
    step WG wrP (WorkerGuards.enc wgZero)
      ⟨"answerSendClassify", [boolV false, enumV 1, boolV true, enumV k.toNat, boolV true]⟩ =
      some (WorkerGuards.enc { wgZero with send := 3 }) := by
  have hi := reachable_joint_inv hp
  have hSlotR : Reachable WAR wrP (WorkerAnswerReplay.enc (s.slot k).war) := by
    cases k; exact hi.typedReach; exact hi.resultReach; exact hi.rejReach
  obtain ⟨hcW, hPW⟩ := WorkerAnswerReplay.reachable_inv hSlotR
  obtain ⟨yW, hyW, hAtt, -, -⟩ := WorkerAnswerReplay.shape hcW
  obtain rfl := WorkerAnswerReplay.enc_inj hyW
  have hNot2 : (s.slot k).war.attempt ≠ 2 := fun h2 =>
    Bool.noConfusion (hReb.symm.trans ((hPW (s.slot k).war rfl).fbWaitInv h2).2.1)
  obtain ⟨hPos, _, hLtFn⟩ := hi.openExpRevBound k (by omega)
  have hLt := hLtFn (.inl hReb)
  exact ⟨⟨hPos, hLt⟩,
    fun holder cgen ans sameNote window card => serverRequest_refuses_older_expected_rev rqP s.req holder cgen ans (s.slot k).expRev card sameNote window hPos hLt,
    WorkerAnswerReplay.neg_rebuilt_fallback_refused wrP (s.slot k).war hReb,
    by cases k <;> rw [WorkerGuards.answerSendClassify_spec wrP wgZero false 1 (by decide) true _ (by decide) true] <;> rfl⟩

theorem fallback_preserves_holder_answer {clP rqP wdP wrP : Params} {s : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hHold : s.noteKind = .holderNote) (hWait : s.resultSlot.war.attempt = 2) :
    step WAR wrP (WorkerAnswerReplay.enc s.resultSlot.war) ⟨"fallbackResolve", []⟩ =
      some (WorkerAnswerReplay.enc { s.resultSlot.war with attempt := 0, fbUsed := false }) ∧
    s.resultSlot.war.srv = 3 := by
  have hSrv3 : s.resultSlot.war.srv = 3 := ((reachable_joint_inv hp).holderNoteFinal hHold).2.1
  exact ⟨by rw [WorkerAnswerReplay.step_fallbackResolve]; simp [hWait, hSrv3], hSrv3⟩

private theorem mk_replayDelivRel (wdP : Params) (k : SlotKind) (wd : WorkerDelivery.Wd) :
    ∃ wd', replayDelivRel wdP k wd wd' := by
  by_cases h1 : k = .typed ∧ wd.stage = 3 ∧ wd.srv = 1
  · exact ⟨{ wd with srv := 3 }, by unfold replayDelivRel; simp [h1, WorkerDelivery.step_recordTyped]⟩
  · by_cases h2 : k = .result ∧ wd.stage = 3 ∧ (wd.srv = 1 ∨ wd.srv = 3)
    · exact ⟨{ wd with srv := 4, stage := 0 }, by unfold replayDelivRel; simp [h2, WorkerDelivery.step_recordAck]⟩
    · by_cases h3 : k = .rejection ∧ (wd.srv = 0 ∨ wd.srv = 1) ∧ wd.delivered = false ∧ wd.stage = 0
      · exact ⟨{ wd with srv := 5, stage := 0 }, by unfold replayDelivRel; simp [h3, WorkerDelivery.step_rejectProposal]⟩
      · by_cases h4 : k = .rejection ∧ wd.srv = 1 ∧ wd.delivered = false ∧ wd.stage = 1
        · exact ⟨{ wd with srv := 5, stage := 0 }, by unfold replayDelivRel; simp [h4, WorkerDelivery.step_recheckReject]⟩
        · exact ⟨wd, by unfold replayDelivRel; simp [h1, h2, h3, h4]⟩

def DrainStep (cl rq wd wr : Params) (s t : JointState) :=
  JointStep cl rq wd wr s t ∧ (t.req.st = 5 → s.req.st = 5)

theorem drain_steps {cl rq wd wr s t} (p : Path (DrainStep cl rq wd wr) s t) :
    Path (JointStep cl rq wd wr) s t := by
  induction p with | nil => exact .nil _ | cons h _ ih => exact .cons h.1 ih

private theorem drain_single_setSlot {clP rqP wdP wrP : Params} {s s' : JointState}
    (k : SlotKind) {w' : WorkerAnswerReplay.War}
    (hReq : s'.req = s.req) (hSlots : ∀ j, j ≠ k → (s'.slot j).war = (s.slot j).war)
    (hAtt : w'.attempt = 0) (hStep : JointStep clP rqP wdP wrP s (s'.setSlot k ⟨w', 0, .none, false⟩)) :
    ∃ t, Path (DrainStep clP rqP wdP wrP) s t ∧ t.req = s.req ∧
      (t.slot k).war.attempt = 0 ∧ (∀ j, j ≠ k → (t.slot j).war = (s.slot j).war) :=
  ⟨s'.setSlot k ⟨w', 0, .none, false⟩,
    .cons ⟨hStep, by cases k <;> exact fun h => by simpa [JointState.setSlot, hReq] using h⟩ (.nil _),
    by cases k <;> exact hReq,
    by cases k <;> exact hAtt,
    fun j hne => by have h := hSlots j hne; cases k <;> cases j <;> simp_all [JointState.setSlot, JointState.slot]⟩

private theorem drain_slot {clP rqP wdP wrP : Params} {s : JointState}
    (k : SlotKind) (hi : JointInv clP rqP wdP wrP s)
    (hTerm : s.req.st = 3 ∨ s.req.st = 4 ∨ s.req.st = 5) :
    ∃ t, Path (DrainStep clP rqP wdP wrP) s t ∧
      t.req = s.req ∧
      (t.slot k).war.attempt = 0 ∧
      (∀ j, j ≠ k → (t.slot j).war = (s.slot j).war) := by
  have hEx : s.req.st ≠ 0 := by rcases hTerm with h | h | h <;> omega
  have hSlotR : Reachable WAR wrP (WorkerAnswerReplay.enc (s.slot k).war) := by
    cases k; exact hi.typedReach; exact hi.resultReach; exact hi.rejReach
  obtain ⟨w, hw, hAtt, _, hSrv⟩ := WorkerAnswerReplay.shape (WorkerAnswerReplay.reachable_inv hSlotR).1
  obtain rfl := WorkerAnswerReplay.enc_inj hw
  match hA : (s.slot k).war.attempt, hAtt with
  | 0, _ => exact ⟨s, .nil s, rfl, hA, fun _ _ => rfl⟩
  | 1, _ =>
    let wDrop := { (s.slot k).war with
      attempt := 0, rebuilt := false, fbUsed := false,
      closedRej := (s.slot k).war.closedRej || decide ((s.slot k).war.openKind = 2) }
    by_cases hHit : receiptHit s k
    · cases hRb : (s.slot k).war.rebuilt with
      | true =>
        have hOk : step WAR wrP (WorkerAnswerReplay.enc (s.slot k).war) ⟨"sendOk", []⟩ = some (WorkerAnswerReplay.enc wDrop) := by
          rw [WorkerAnswerReplay.step_sendOk wrP _ hSrv]; simp [hA, hRb, wDrop]
        have hCls : step WG wrP (WorkerGuards.enc wgZero) ⟨"answerSendClassify", [boolV true, enumV 0, boolV true, enumV k.toNat, boolV true]⟩ =
            some (WorkerGuards.enc { wgZero with send := 0 }) := by
          cases k <;> rw [WorkerGuards.answerSendClassify_spec wrP wgZero true 0 (by decide) true _ (by decide) true] <;> rfl
        exact drain_single_setSlot k rfl (fun _ _ => rfl) rfl
          (JointStep.workerSendRebuiltReceiptHit k hEx ⟨hRb, hA⟩ hHit hCls rfl hOk)
      | false =>
        obtain ⟨wd', hWdRel⟩ := mk_replayDelivRel wdP k s.deliv
        have hCls : step WG wrP (WorkerGuards.enc wgZero) ⟨"answerSendClassify", [boolV true, enumV 0, boolV true, enumV k.toNat, boolV false]⟩ =
            some (WorkerGuards.enc { wgZero with send := 0 }) := by
          cases k <;> rw [WorkerGuards.answerSendClassify_spec wrP wgZero true 0 (by decide) true _ (by decide) false] <;> rfl
        by_cases hs0 : (s.slot k).war.srv = 0
        · let w' := { wDrop with srv := if (s.slot k).war.openKind = 1 then 1 else if (s.slot k).war.openKind = 2 then 2 else 0 }
          have hRel : replayReceiptSlotRel wrP (s.slot k).war w' := by
            unfold replayReceiptSlotRel; simp only [hs0, ↓reduceIte]
            rw [WorkerAnswerReplay.step_sendOk wrP _ hSrv]; simp [hA, hRb, hs0, w', wDrop]
          exact drain_single_setSlot (s' := { s with deliv := wd' }) k rfl (fun j _ => by cases j <;> rfl) rfl
            (JointStep.workerReplayReceiptHit k hEx ⟨hRb, hA⟩ hHit hCls rfl hWdRel hRel)
        · have hRel : replayReceiptSlotRel wrP (s.slot k).war wDrop := by
            unfold replayReceiptSlotRel; simp only [hs0, ↓reduceIte]; rw [WorkerAnswerReplay.step_settleDrop]; simp [hA, wDrop]
          exact drain_single_setSlot (s' := { s with deliv := wd' }) k rfl (fun j _ => by cases j <;> rfl) rfl
            (JointStep.workerReplayReceiptHit k hEx ⟨hRb, hA⟩ hHit hCls rfl hWdRel hRel)
    · have hSrNone :
          step SR rqP (ServerRequest.enc s.req) ⟨"answer", [boolV true, natV s.claim.gen, enumV 2, natV (s.slot k).expRev, boolV false, boolV true, natV s.req.prev]⟩ = none ∧
          step SR rqP (ServerRequest.enc s.req) ⟨"answerSame", [boolV true, natV s.claim.gen, enumV 2, natV (s.slot k).expRev, boolV true, boolV true, natV s.req.prev]⟩ = none := by
        rcases hTerm with h3 | h4 | h5
        · obtain ⟨hPos, _, hLtFn⟩ := hi.openExpRevBound k hA
          exact ⟨(serverRequest_refuses_older_expected_rev rqP s.req true s.claim.gen 2 (s.slot k).expRev s.req.prev false true hPos (hLtFn (.inr (.inl h3)))).1,
            (serverRequest_refuses_older_expected_rev rqP s.req true s.claim.gen 2 (s.slot k).expRev s.req.prev true true hPos (hLtFn (.inr (.inl h3)))).2⟩
        · obtain ⟨hPos, _, hLtFn⟩ := hi.openExpRevBound k hA
          exact ⟨(serverRequest_refuses_older_expected_rev rqP s.req true s.claim.gen 2 (s.slot k).expRev s.req.prev false true hPos (hLtFn (.inr (.inr h4)))).1,
            (serverRequest_refuses_older_expected_rev rqP s.req true s.claim.gen 2 (s.slot k).expRev s.req.prev true true hPos (hLtFn (.inr (.inr h4)))).2⟩
        · exact ⟨(serverRequest_refuses_superseded rqP s.req true s.claim.gen 2 (s.slot k).expRev s.req.prev false true h5).1,
            (serverRequest_refuses_superseded rqP s.req true s.claim.gen 2 (s.slot k).expRev s.req.prev true true h5).2⟩
      have hDrop : step WAR wrP (WorkerAnswerReplay.enc (s.slot k).war) ⟨"settleDrop", []⟩ = some (WorkerAnswerReplay.enc wDrop) := by
        rw [WorkerAnswerReplay.step_settleDrop]; simp [hA, wDrop]
      have hRef0 : step WG wrP (WorkerGuards.enc wgZero) ⟨"answerRefusalClassify", [boolV true, boolV false, enumV 0]⟩ =
          some (WorkerGuards.enc { wgZero with refusal := 1 }) := by
        rw [WorkerGuards.answerRefusalClassify_spec wrP wgZero true false 0 (by decide)]; rfl
      cases hRb : (s.slot k).war.rebuilt with
      | true =>
        have hCls : step WG wrP (WorkerGuards.enc { wgZero with refusal := 1 }) ⟨"answerSendClassify", [boolV false, enumV 1, boolV true, enumV k.toNat, boolV true]⟩ =
            some (WorkerGuards.enc { wgZero with refusal := 1, send := 3 }) := by
          cases k <;> rw [WorkerGuards.answerSendClassify_spec wrP _ false 1 (by decide) true _ (by decide) true] <;> rfl
        exact drain_single_setSlot k rfl (fun _ _ => rfl) rfl
          (JointStep.workerSendRebuiltServerRefused k 2 hEx ⟨hRb, hA⟩ hHit hSrNone.1 hSrNone.2 hRef0 rfl hCls rfl hDrop)
      | false =>
        by_cases h5 : s.req.st = 5
        · have hRef : step WG wrP (WorkerGuards.enc wgZero) ⟨"answerRefusalClassify", [boolV true, boolV false, enumV 2]⟩ =
              some (WorkerGuards.enc { wgZero with refusal := 3 }) := by
            rw [WorkerGuards.answerRefusalClassify_spec wrP wgZero true false 2 (by decide)]; rfl
          have hCls : step WG wrP (WorkerGuards.enc { wgZero with refusal := 3 }) ⟨"answerSendClassify", [boolV false, enumV 3, boolV (!(s.slot k).war.fbUsed), enumV k.toNat, boolV false]⟩ =
              some (WorkerGuards.enc { wgZero with refusal := 3, send := 3 }) := by
            cases k <;> cases (s.slot _).war.fbUsed <;> rw [WorkerGuards.answerSendClassify_spec wrP _ false 3 (by decide) _ _ (by decide) false] <;> rfl
          exact drain_single_setSlot k rfl (fun _ _ => rfl) rfl
            (JointStep.workerDropOnTerminalServerRefusal k 2 3 hEx ⟨hRb, hA⟩ hHit hSrNone.1 hSrNone.2 (.inl ⟨rfl, .inl h5⟩) hRef rfl hCls rfl hDrop)
        · have h34 : s.req.st = 3 ∨ s.req.st = 4 := by rcases hTerm with h | h | h <;> omega
          cases k with
          | typed =>
            have hCls : step WG wrP (WorkerGuards.enc { wgZero with refusal := 1 }) ⟨"answerSendClassify", [boolV false, enumV 1, boolV (!s.typedSlot.war.fbUsed), enumV 0, boolV false]⟩ =
                some (WorkerGuards.enc { wgZero with refusal := 1, send := 3 }) := by
              cases s.typedSlot.war.fbUsed <;> rw [WorkerGuards.answerSendClassify_spec wrP _ false 1 (by decide) _ 0 (by decide) false] <;> rfl
            exact drain_single_setSlot .typed rfl (fun _ _ => rfl) rfl
              (JointStep.workerDropOnTerminalServerRefusal .typed 2 1 hEx ⟨hRb, hA⟩ hHit hSrNone.1 hSrNone.2 (.inr ⟨rfl, h34⟩) hRef0 rfl hCls rfl hDrop)
          | rejection =>
            have hCls : step WG wrP (WorkerGuards.enc { wgZero with refusal := 1 }) ⟨"answerSendClassify", [boolV false, enumV 1, boolV (!s.rejSlot.war.fbUsed), enumV 2, boolV false]⟩ =
                some (WorkerGuards.enc { wgZero with refusal := 1, send := 3 }) := by
              cases s.rejSlot.war.fbUsed <;> rw [WorkerGuards.answerSendClassify_spec wrP _ false 1 (by decide) _ 2 (by decide) false] <;> rfl
            exact drain_single_setSlot .rejection rfl (fun _ _ => rfl) rfl
              (JointStep.workerDropOnTerminalServerRefusal .rejection 2 1 hEx ⟨hRb, hA⟩ hHit hSrNone.1 hSrNone.2 (.inr ⟨rfl, h34⟩) hRef0 rfl hCls rfl hDrop)
          | result =>
            cases hFb : s.resultSlot.war.fbUsed with
            | true =>
              have hCls : step WG wrP (WorkerGuards.enc { wgZero with refusal := 1 })
                  ⟨"answerSendClassify", [boolV false, enumV 1, boolV (!s.resultSlot.war.fbUsed), enumV 1, boolV false]⟩ =
                  some (WorkerGuards.enc { wgZero with refusal := 1, send := 3 }) := by
                simp only [hFb, Bool.not_true]; rw [WorkerGuards.answerSendClassify_spec wrP _ false 1 (by decide) false 1 (by decide) false]; rfl
              exact drain_single_setSlot .result rfl (fun _ _ => rfl) rfl
                (JointStep.workerDropOnTerminalServerRefusal .result 2 1 hEx ⟨hRb, hA⟩ hHit hSrNone.1 hSrNone.2 (.inr ⟨rfl, h34⟩) hRef0 rfl hCls rfl hDrop)
            | false =>
              have hSrv3 : s.resultSlot.war.srv = 3 := hi.terminalResultFinal (by rcases h34 with h | h <;> omega)
              have hClsFb : step WG wrP (WorkerGuards.enc { wgZero with refusal := 1 })
                  ⟨"answerSendClassify", [boolV false, enumV 1, boolV true, enumV 1, boolV false]⟩ =
                  some (WorkerGuards.enc { wgZero with refusal := 1, send := 1 }) := by
                rw [WorkerGuards.answerSendClassify_spec wrP _ false 1 (by decide) true 1 (by decide) false]; rfl
              by_cases hOk1 : s.resultSlot.war.openKind = 1
              · let w1 := { s.resultSlot.war with attempt := 2 }
                let s1 := { s with resultSlot := { s.resultSlot with war := w1 } }
                let w2 := { w1 with attempt := 0, fbUsed := false }
                let s2 := { s1 with resultSlot := ⟨w2, 0, .none, false⟩ }
                have step1 : JointStep clP rqP wdP wrP s s1 :=
                  JointStep.workerAckRevConflictFallback hEx hHit hSrNone.1 hSrNone.2 hRef0 rfl hClsFb rfl
                    (by dsimp only [JointState.slot] at hA hRb; rw [WorkerAnswerReplay.step_sendRevConflict]; simp [hA, hOk1, hRb, hFb, w1])
                have step2 : JointStep clP rqP wdP wrP s1 s2 :=
                  JointStep.workerFallbackResolve (wr' := w2) hEx
                    (by rw [WorkerAnswerReplay.step_fallbackResolve]; simp [s1, w1, hSrv3, w2]) (by unfold fallbackDelivRel; simp [w2])
                exact ⟨s2, .cons ⟨step1, id⟩ (.cons ⟨step2, id⟩ (.nil _)), rfl, rfl, fun j hne => by cases j <;> simp_all [JointState.slot, s2, s1]⟩
              · let s1 := s.setSlot .result { s.resultSlot with retentionDue := true }
                exact ⟨s1.setSlot .result ⟨wDrop, 0, .none, false⟩,
                  .cons ⟨JointStep.workerClockAdvanceRetention .result hA, id⟩ (.cons ⟨JointStep.workerAbandonExpired .result hEx ⟨hA, rfl⟩ hDrop, id⟩ (.nil _)),
                  rfl, rfl, fun j hne => by cases j <;> simp_all [JointState.setSlot, JointState.slot, s1]⟩
  | 2, _ =>
    have hRes : k = .result := by cases k; exact absurd hA hi.nonResultNotFallbackWait.1; rfl; exact absurd hA hi.nonResultNotFallbackWait.2
    subst hRes
    have hSrv3 : s.resultSlot.war.srv = 3 := hi.terminalResultFinal (by rcases hTerm with h | h | h <;> omega)
    let w1 := { s.resultSlot.war with attempt := 0, fbUsed := false }
    let s1 := { s with resultSlot := ⟨w1, 0, .none, false⟩ }
    exact ⟨s1, .cons ⟨JointStep.workerFallbackResolve (wr' := w1) hEx
      (by dsimp only [JointState.slot] at hA; rw [WorkerAnswerReplay.step_fallbackResolve]; simp [hA, hSrv3, w1])
      (by unfold fallbackDelivRel; simp [w1]), id⟩ (.nil _), rfl, rfl, fun j hne => by cases j <;> simp_all [JointState.slot, s1]⟩

private theorem drain_all_slots {clP rqP wdP wrP : Params} {s : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hTerm : s.req.st = 3 ∨ s.req.st = 4 ∨ s.req.st = 5) :
    ∃ t, Path (DrainStep clP rqP wdP wrP) s t ∧
      (t.req.st = 3 ∨ t.req.st = 4 ∨ t.req.st = 5) ∧
      t.typedSlot.war.attempt = 0 ∧ t.resultSlot.war.attempt = 0 ∧ t.rejSlot.war.attempt = 0 := by
  obtain ⟨s1, p1, hEq1, hT0, _⟩ := drain_slot .typed (reachable_joint_inv hp) hTerm
  have hp1 := hp.trans (drain_steps p1)
  obtain ⟨s2, p2, hEq2, hR0, hRest2⟩ := drain_slot .result (reachable_joint_inv hp1) (by rw [hEq1]; exact hTerm)
  have hp2 := hp1.trans (drain_steps p2)
  obtain ⟨s3, p3, hEq3, hJ0, hRest3⟩ := drain_slot .rejection (reachable_joint_inv hp2) (by rw [hEq2, hEq1]; exact hTerm)
  have hT3 : s3.typedSlot.war.attempt = 0 := by
    have h3t := hRest3 .typed (by decide); have h2t := hRest2 .typed (by decide)
    simp only [JointState.slot] at h3t h2t hT0; rw [h3t, h2t]; exact hT0
  have hR3 : s3.resultSlot.war.attempt = 0 := by
    have h3r := hRest3 .result (by decide); simp only [JointState.slot] at h3r hR0; rw [h3r]; exact hR0
  exact ⟨s3, p1.trans (p2.trans p3), by rw [hEq3, hEq2, hEq1]; exact hTerm, hT3, hR3, hJ0⟩

theorem request_converges_without_handoff {clP rqP wdP wrP : Params} {s : JointState}
    (tcb : ExternalTCB rqP s.req.rev)
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hCreated : s.req.st ≠ 0) :
    ∃ t, Path (DrainStep clP rqP wdP wrP) s t ∧
      (t.req.st = 3 ∨ t.req.st = 4 ∨ t.req.st = 5) ∧
      t.typedSlot.war.attempt = 0 ∧ t.resultSlot.war.attempt = 0 ∧ t.rejSlot.war.attempt = 0 := by
  have hi := reachable_joint_inv hp
  obtain ⟨yR, hyR, hstR, -, htgR, hprR⟩ := ServerRequest.shape (reachable_conforms ServerRequest.wellTyped hi.reqReach)
  obtain rfl := ServerRequest.enc_inj hyR
  match hS : s.req.st, hstR with
  | 0, _ => exact absurd hS hCreated
  | 3, _ => exact drain_all_slots hp (.inl hS)
  | 4, _ => exact drain_all_slots hp (.inr (.inl hS))
  | 5, _ => exact drain_all_slots hp (.inr (.inr hS))
  | 1, _ | 2, _ =>
    have hAct : s.req.st = 1 ∨ s.req.st = 2 := by omega
    obtain ⟨hCs, hCg, hD5, hD6, hT3, hR3, hJ3⟩ := hi.activeClaimMatchesTarget hAct
    obtain ⟨yC, hyC, -, hgenC⟩ := ServerClaim.shape (ServerClaim.reachable_inv hi.claimReach).1
    obtain rfl := ServerClaim.enc_inj hyC
    have hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim) := by
      rw [ServerClaim.step_write]; simp [hgenC, hCs, ServerClaim.Holder]
    have hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 3, natV 0, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc { s.req with st := 3, rev := s.req.rev + 1 }) := by
      rw [ServerRequest.step_answer]
      have hGenLe : s.claim.gen ≤ rqP "maxGen" := by omega
      have hHR := tcb.revHeadroom
      have hAnsC : ServerRequest.AnsChecks s.req true s.claim.gen 3 0 true s.req.prev :=
        ⟨by decide, rfl, by omega, hCg.symm, by omega, .inl rfl, .inl (by intro ⟨_, _, h2⟩; omega)⟩
      have hNotSame : ¬ServerRequest.SameAns s.req 3 false := fun ⟨_, h⟩ => Bool.noConfusion h
      have hNotSet : ¬(s.req.st = 3 ∨ s.req.st = 4) := by omega
      simp [hGenLe, hprR, hHR, hAnsC, hNotSame, hNotSet]
    have mkHD : ∀ w : WorkerAnswerReplay.War, w.srv ≠ 3 → holderDoneRel wrP w { w with srv := 3 } := fun w hw3 => by
      unfold holderDoneRel; simp [hw3, WorkerAnswerReplay.step_holderDone]
    let s1 : JointState := { s with
      req := { s.req with st := 3, rev := s.req.rev + 1 }, deliv := { s.deliv with srv := 6, stage := 0 },
      typedSlot := { s.typedSlot with war := { s.typedSlot.war with srv := 3 } },
      resultSlot := { s.resultSlot with war := { s.resultSlot.war with srv := 3 } },
      rejSlot := { s.rejSlot with war := { s.rejSlot.war with srv := 3 } }, noteKind := .holderNote }
    have step1 : JointStep clP rqP wdP wrP s s1 :=
      JointStep.holderAnswerTerminal 3 (.inl rfl) hW hRq (by simp [hD5, hD6, WorkerDelivery.step_holderFinish])
        (mkHD _ hT3) (mkHD _ hR3) (mkHD _ hJ3)
    obtain ⟨t, pt, hTerm, hT0, hR0, hJ0⟩ := drain_all_slots (hp.trans (.cons step1 (.nil _))) (.inl rfl)
    exact ⟨t, .cons ⟨step1, fun h => by cases h⟩ pt, hTerm, hT0, hR0, hJ0⟩

theorem every_reachable_request_converges {clP rqP wdP wrP : Params} {s : JointState}
    (tcb : ExternalTCB rqP s.req.rev)
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hCreated : s.req.st ≠ 0) :
    ∃ t, Path (JointStep clP rqP wdP wrP) s t ∧
      (t.req.st = 3 ∨ t.req.st = 4 ∨ t.req.st = 5) ∧
      t.typedSlot.war.attempt = 0 ∧ t.resultSlot.war.attempt = 0 ∧ t.rejSlot.war.attempt = 0 := by
  obtain ⟨t, p, ok⟩ := request_converges_without_handoff tcb hp hCreated
  exact ⟨t, drain_steps p, ok⟩

theorem ready_request_pipeline_converges {clP rqP wdP wrP : Params} {s : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (ready : DeliveryReady s) (ht : 0 < wdP "maxTyped") (hr : s.req.rev + 4 ≤ rqP "maxRev") :
    ∃ a t, DeliveredThrough clP rqP wdP wrP s a ∧ Path (JointStep clP rqP wdP wrP) a t ∧
      (t.req.st = 3 ∨ t.req.st = 4 ∨ t.req.st = 5) ∧
      t.typedSlot.war.attempt = 0 ∧ t.resultSlot.war.attempt = 0 ∧ t.rejSlot.war.attempt = 0 := by
  obtain ⟨a, ha⟩ := ready_request_reaches_ack hp ready ht (by omega)
  obtain ⟨t, pt⟩ := every_reachable_request_converges ⟨by rw [ha.1]; exact hr⟩ (hp.trans ha.path) (by rw [ha.2.1]; decide)
  exact ⟨a, t, ha, pt⟩

theorem neg_short_revision_budget_blocks_ack {clP rqP wdP wrP : Params} {s a : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hr : rqP "maxRev" < s.req.rev + 3) : ¬DeliveredThrough clP rqP wdP wrP s a := fun ha => by
  have hi := reachable_joint_inv (hp.trans ha.path)
  obtain ⟨yr, he, -, hrev, -⟩ := ServerRequest.shape (reachable_conforms ServerRequest.wellTyped hi.reqReach)
  obtain rfl := ServerRequest.enc_inj he
  exact Nat.not_le_of_gt hr (ha.1 ▸ hrev)

private def p4 : Params := fun _ => 4

private def sCreated (prop : Bool) (inRev : Nat) : JointState :=
  { initJoint with claim := ⟨true, 2, 1, true⟩, req := ⟨1, 1, 1, prop, inRev⟩, noteKind := .none }

private theorem prefix_to_created (p : Params) (hp : 1 ≤ p "maxGen" ∧ 1 ≤ p "maxRev")
    (prop : Bool) (inRev : Nat) (hir : inRev ≤ p "maxRev" ∧ (prop = true ↔ inRev ≠ 0)) :
    Path (JointStep p p p p) initJoint (sCreated prop inRev) := by
  let s1 : JointState := { initJoint with claim := ⟨true, 2, 1, true⟩ }
  have e1 : JointStep p p p p initJoint s1 :=
    JointStep.claimTask rfl (by rw [ServerClaim.step_claim p _ true]; simp [initJoint, hp.1])
  have e2 : JointStep p p p p s1 (sCreated prop inRev) :=
    JointStep.createRequest prop inRev (by rw [ServerClaim.step_standing]; simp [s1, ServerClaim.Standing, hp.1])
      (by rw [ServerRequest.step_create]; simp [s1, initJoint, hp.1, hp.2, hir.1, hir.2])
  exact .cons e1 (.cons e2 (.nil _))

theorem witness_delivery_with_exact_headroom :
    let p : Params := fun _ => 5
    ∃ s a t, Path (JointStep p p p p) initJoint s ∧ DeliveredThrough p p p p s a ∧
      Path (JointStep p p p p) a t ∧ (t.req.st = 3 ∨ t.req.st = 4 ∨ t.req.st = 5) ∧
      t.typedSlot.war.attempt = 0 ∧ t.resultSlot.war.attempt = 0 ∧ t.rejSlot.war.attempt = 0 := by
  intro p
  have hp := prefix_to_created p (by decide) false 0 (by decide)
  obtain ⟨a, t, q⟩ := ready_request_pipeline_converges hp ⟨rfl, rfl, rfl, rfl⟩ (by decide) (by decide)
  exact ⟨_, a, t, hp, q⟩

private def s3Reserved : JointState :=
  { sCreated false 0 with req := ⟨2, 2, 1, false, 0⟩, deliv := ⟨1, false, 1, 0⟩, lastDeliveredRev := 2, noteKind := .reserved }

private theorem prefix_to_reserved : Path (JointStep p4 p4 p4 p4) initJoint s3Reserved :=
  (prefix_to_created p4 (by decide) false 0 (by decide)).trans (.cons
    (JointStep.workerReserve (wg1 := { wgZero with candidate := 1 })
      (by rw [WorkerGuards.candidateFilter_spec p4 wgZero 0 (by decide)]; rfl) rfl
      (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [sCreated, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_reserve]; rfl)) (.nil _))

private def s5TypedPrompt : JointState :=
  { s3Reserved with deliv := ⟨1, true, 3, 1⟩ }

private theorem prefix_to_prompted : Path (JointStep p4 p4 p4 p4) initJoint s5TypedPrompt := by
  let s4 : JointState := { s3Reserved with deliv := ⟨1, true, 2, 0⟩ }
  have e4 : JointStep p4 p4 p4 p4 s3Reserved s4 := JointStep.workerMarkDelivered (by decide) (by rw [WorkerDelivery.step_markDelivered]; rfl)
  have e5 : JointStep p4 p4 p4 p4 s4 s5TypedPrompt := JointStep.workerTypePrompt true (by decide) (by rw [WorkerDelivery.step_typePrompt p4 _ true]; rfl)
  exact prefix_to_reserved.trans (.cons e4 (.cons e5 (.nil _)))

theorem witness_restart_r2_content_keys_hit_receipts :
    ∃ t, Path (JointStep p4 p4 p4 p4) initJoint t ∧
      t.req.st = 2 ∧ t.req.rev = 4 ∧ t.noteKind = .acked ∧
      t.deliv.typedCount = 1 ∧
      t.typedSlot.war.attempt = 0 ∧ t.resultSlot.war.attempt = 0 ∧ t.rejSlot.war.attempt = 0 := by
  let s6 : JointState := { s5TypedPrompt with typedSlot := ⟨⟨1, 0, false, false, false, false, 0⟩, 2, .contentKey, false⟩ }
  have e6 : JointStep p4 p4 p4 p4 s5TypedPrompt s6 :=
    JointStep.workerSubmitTyped (by decide) rfl (by rw [WorkerAnswerReplay.step_submit p4 _ 0 (by decide)]; rfl)
  let s7 : JointState := { s6 with
    req := ⟨2, 3, 1, false, 0⟩, deliv := ⟨3, true, 3, 1⟩, lastDeliveredRev := 3,
    typedSlot := ⟨⟨0, 0, false, false, false, false, 0⟩, 0, .none, false⟩, typedReceipt := ⟨.contentKey, 2, true⟩, noteKind := .typed }
  have e7 : JointStep p4 p4 p4 p4 s6 s7 :=
    JointStep.workerSendTypedOk ⟨rfl, rfl⟩ (wg1 := { wgZero with send := 0 })
      (by rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 0 (by decide) false]; rfl) rfl
      (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s6, s5TypedPrompt, s3Reserved, sCreated, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_recordTyped]; rfl) (by rw [WorkerAnswerReplay.step_sendOk p4 _ (by decide)]; rfl)
  let s8 : JointState := { s7 with resultSlot := ⟨⟨1, 1, false, false, false, false, 0⟩, 3, .contentKey, false⟩ }
  have e8 : JointStep p4 p4 p4 p4 s7 s8 :=
    JointStep.workerSubmitAck (by decide) rfl (by rw [WorkerAnswerReplay.step_submit p4 _ 1 (by decide)]; rfl)
  let s9 : JointState := { s8 with
    req := ⟨2, 4, 1, false, 0⟩, deliv := ⟨4, true, 0, 1⟩,
    resultSlot := ⟨⟨0, 1, false, false, false, false, 1⟩, 0, .none, false⟩, resultReceipt := ⟨.contentKey, 3, true⟩, noteKind := .acked }
  have e9 : JointStep p4 p4 p4 p4 s8 s9 :=
    JointStep.workerSendAckOk ⟨rfl, rfl⟩ (wg1 := { wgZero with send := 0 })
      (by rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 1 (by decide) false]; rfl) rfl
      (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s8, s7, s6, s5TypedPrompt, s3Reserved, sCreated, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_recordAck]; rfl) (by rw [WorkerAnswerReplay.step_sendOk p4 _ (by decide)]; rfl)
  let s10 : JointState := { s9 with
    deliv := ⟨4, true, 0, 1⟩, typedSlot := ⟨⟨0, 0, false, false, false, false, 0⟩, 0, .none, false⟩,
    resultSlot := ⟨⟨0, 1, false, false, false, false, 1⟩, 0, .none, false⟩,
    rejSlot := ⟨⟨0, 0, false, false, false, false, 0⟩, 0, .none, false⟩, tableRebuilt := false }
  have e10 : JointStep p4 p4 p4 p4 s9 s10 :=
    JointStep.workerRestart (by rw [WorkerDelivery.step_workerRestart])
      (by rw [WorkerAnswerReplay.step_workerRestart]) (by rw [WorkerAnswerReplay.step_workerRestart]) (by rw [WorkerAnswerReplay.step_workerRestart]; rfl)
  let s11 : JointState := { s10 with
    typedSlot := ⟨⟨1, 0, true, false, false, true, 0⟩, 2, .contentKey, false⟩,
    resultSlot := ⟨⟨1, 1, true, false, false, true, 1⟩, 3, .contentKey, false⟩, tableRebuilt := true }
  have e11 : JointStep p4 p4 p4 p4 s10 s11 :=
    JointStep.workerRebuildAckedRevGe3 (wt' := ⟨1, 0, true, false, false, true, 0⟩) (wr' := ⟨1, 1, true, false, false, true, 1⟩)
      rfl ⟨rfl, rfl, by decide⟩ (wg1 := { wgZero with rebuild := 3 })
      (by rw [WorkerGuards.rebuildClassify_spec p4 wgZero true true 2 (by decide) 0 (by decide) 1 (by decide)]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_rebuild]; rfl) (by rw [WorkerAnswerReplay.step_rebuild]; rfl)
  let s12 : JointState := { s11 with typedSlot := ⟨⟨0, 0, false, false, false, true, 0⟩, 0, .none, false⟩ }
  have e12 : JointStep p4 p4 p4 p4 s11 s12 :=
    JointStep.workerSendRebuiltReceiptHit .typed (by decide) ⟨rfl, rfl⟩ ⟨rfl, by decide, rfl, rfl⟩ (wg1 := { wgZero with send := 0 })
      (by dsimp only [SlotKind.toNat]; rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 0 (by decide) true]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_sendOk p4 _ (by decide)]; rfl)
  let s13 : JointState := { s12 with resultSlot := ⟨⟨0, 1, false, false, false, true, 1⟩, 0, .none, false⟩ }
  have e13 : JointStep p4 p4 p4 p4 s12 s13 :=
    JointStep.workerSendRebuiltReceiptHit .result (by decide) ⟨rfl, rfl⟩ ⟨rfl, by decide, rfl, rfl⟩ (wg1 := { wgZero with send := 0 })
      (by dsimp only [SlotKind.toNat]; rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 1 (by decide) true]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_sendOk p4 _ (by decide)]; rfl)
  exact ⟨s13, prefix_to_prompted.trans (.cons e6 (.cons e7 (.cons e8 (.cons e9 (.cons e10 (.cons e11 (.cons e12 (.cons e13 (.nil _))))))))),
    rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

theorem witness_restart_r3_legacy_keys_hit_server_fence :
    ∃ t, Path (JointStep p4 p4 p4 p4) initJoint t ∧
      t.req.st = 2 ∧ t.req.rev = 4 ∧ t.noteKind = .acked ∧
      t.typedSlot.war.attempt = 0 ∧ t.resultSlot.war.attempt = 0 ∧ t.rejSlot.war.attempt = 0 := by
  let s6 : JointState := { s5TypedPrompt with req := ⟨2, 3, 1, false, 0⟩, deliv := ⟨3, true, 3, 1⟩, lastDeliveredRev := 3, typedReceipt := ⟨.randomKey, 2, true⟩, noteKind := .typed }
  have e6 : JointStep p4 p4 p4 p4 s5TypedPrompt s6 :=
    JointStep.legacyWorkerCommitTyped (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s5TypedPrompt, s3Reserved, sCreated, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_recordTyped]; rfl)
  let s7 : JointState := { s6 with req := ⟨2, 4, 1, false, 0⟩, deliv := ⟨4, true, 0, 1⟩, resultReceipt := ⟨.randomKey, 3, true⟩, noteKind := .acked }
  have e7 : JointStep p4 p4 p4 p4 s6 s7 :=
    JointStep.legacyWorkerCommitAcked (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s6, s5TypedPrompt, s3Reserved, sCreated, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_recordAck]; rfl)
  let s8 : JointState := { s7 with
    deliv := ⟨4, true, 0, 1⟩, typedSlot := ⟨⟨0, 0, false, false, false, false, 0⟩, 0, .none, false⟩,
    resultSlot := ⟨⟨0, 0, false, false, false, false, 0⟩, 0, .none, false⟩,
    rejSlot := ⟨⟨0, 0, false, false, false, false, 0⟩, 0, .none, false⟩, tableRebuilt := false }
  have e8 : JointStep p4 p4 p4 p4 s7 s8 :=
    JointStep.workerRestart (by rw [WorkerDelivery.step_workerRestart])
      (by rw [WorkerAnswerReplay.step_workerRestart]; rfl) (by rw [WorkerAnswerReplay.step_workerRestart]; rfl) (by rw [WorkerAnswerReplay.step_workerRestart]; rfl)
  let s9 : JointState := { s8 with
    typedSlot := ⟨⟨1, 0, true, false, false, true, 0⟩, 2, .contentKey, false⟩,
    resultSlot := ⟨⟨1, 0, true, false, false, true, 0⟩, 3, .contentKey, false⟩, tableRebuilt := true }
  have e9 : JointStep p4 p4 p4 p4 s8 s9 :=
    JointStep.workerRebuildAckedRevGe3 (wt' := ⟨1, 0, true, false, false, true, 0⟩) (wr' := ⟨1, 0, true, false, false, true, 0⟩)
      rfl ⟨rfl, rfl, by decide⟩ (wg1 := { wgZero with rebuild := 3 })
      (by rw [WorkerGuards.rebuildClassify_spec p4 wgZero true true 2 (by decide) 0 (by decide) 1 (by decide)]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_rebuild]; rfl) (by rw [WorkerAnswerReplay.step_rebuild]; rfl)
  have hRef : step WG p4 (WorkerGuards.enc wgZero) ⟨"answerRefusalClassify", [boolV true, boolV false, enumV 0]⟩ =
      some (WorkerGuards.enc { wgZero with refusal := 1 }) := by rw [WorkerGuards.answerRefusalClassify_spec p4 wgZero true false 0 (by decide)]; rfl
  let s10 : JointState := { s9 with typedSlot := ⟨⟨0, 0, false, false, false, true, 0⟩, 0, .none, false⟩ }
  have e10 : JointStep p4 p4 p4 p4 s9 s10 :=
    JointStep.workerSendRebuiltServerRefused .typed 2 (by decide) ⟨rfl, rfl⟩ (fun ⟨_, _, hk, _⟩ => by cases hk)
      (serverRequest_refuses_older_expected_rev p4 s9.req true 1 2 2 0 false true (by decide) (by decide)).1
      (serverRequest_refuses_older_expected_rev p4 s9.req true 1 2 2 0 true true (by decide) (by decide)).2
      (wg1 := { wgZero with refusal := 1 }) (wg2 := { wgZero with refusal := 1, send := 3 }) hRef rfl
      (by dsimp only [SlotKind.toNat]; rw [WorkerGuards.answerSendClassify_spec p4 _ false 1 (by decide) true 0 (by decide) true]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_settleDrop]; rfl)
  let s11 : JointState := { s10 with resultSlot := ⟨⟨0, 0, false, false, false, true, 0⟩, 0, .none, false⟩ }
  have e11 : JointStep p4 p4 p4 p4 s10 s11 :=
    JointStep.workerSendRebuiltServerRefused .result 2 (by decide) ⟨rfl, rfl⟩ (fun ⟨_, _, hk, _⟩ => by cases hk)
      (serverRequest_refuses_older_expected_rev p4 s10.req true 1 2 3 0 false true (by decide) (by decide)).1
      (serverRequest_refuses_older_expected_rev p4 s10.req true 1 2 3 0 true true (by decide) (by decide)).2
      (wg1 := { wgZero with refusal := 1 }) (wg2 := { wgZero with refusal := 1, send := 3 }) hRef rfl
      (by dsimp only [SlotKind.toNat]; rw [WorkerGuards.answerSendClassify_spec p4 _ false 1 (by decide) true 1 (by decide) true]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_settleDrop]; rfl)
  exact ⟨s11, prefix_to_prompted.trans (.cons e6 (.cons e7 (.cons e8 (.cons e9 (.cons e10 (.cons e11 (.nil _))))))),
    rfl, rfl, rfl, rfl, rfl, rfl⟩

theorem witness_lost_typed_reply_fallback_observes_typed_and_acks :
    ∃ t, Path (JointStep p4 p4 p4 p4) initJoint t ∧
      t.req.st = 2 ∧ t.req.rev = 4 ∧ t.noteKind = .acked ∧ t.deliv.srv = 4 ∧
      t.typedSlot.war.attempt = 0 ∧ t.resultSlot.war.attempt = 0 ∧ t.rejSlot.war.attempt = 0 := by
  let s6 : JointState := { s5TypedPrompt with typedSlot := ⟨⟨1, 0, false, false, false, false, 0⟩, 2, .contentKey, false⟩ }
  have e6 : JointStep p4 p4 p4 p4 s5TypedPrompt s6 :=
    JointStep.workerSubmitTyped (by decide) rfl (by rw [WorkerAnswerReplay.step_submit p4 _ 0 (by decide)]; rfl)
  let s7 : JointState := { s6 with req := ⟨2, 3, 1, false, 0⟩, typedReceipt := ⟨.contentKey, 2, true⟩, noteKind := .typed }
  have e7 : JointStep p4 p4 p4 p4 s6 s7 :=
    JointStep.workerSendTypedLostReply ⟨rfl, rfl, rfl⟩ (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s6, s5TypedPrompt, s3Reserved, sCreated, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
  let s8 : JointState := { s7 with resultSlot := ⟨⟨1, 1, false, false, false, false, 0⟩, 2, .contentKey, false⟩ }
  have e8 : JointStep p4 p4 p4 p4 s7 s8 :=
    JointStep.workerSubmitAck (by decide) rfl (by rw [WorkerAnswerReplay.step_submit p4 _ 1 (by decide)]; rfl)
  let s9 : JointState := { s8 with resultSlot := ⟨⟨2, 1, false, false, false, false, 0⟩, 2, .contentKey, false⟩ }
  have e9 : JointStep p4 p4 p4 p4 s8 s9 :=
    JointStep.workerAckRevConflictFallback (by decide) (fun ⟨hRet, _⟩ => by cases hRet)
      (serverRequest_refuses_older_expected_rev p4 s8.req true 1 2 2 0 false true (by decide) (by decide)).1
      (serverRequest_refuses_older_expected_rev p4 s8.req true 1 2 2 0 true true (by decide) (by decide)).2
      (wg1 := { wgZero with refusal := 1 }) (wg2 := { wgZero with refusal := 1, send := 1 })
      (by rw [WorkerGuards.answerRefusalClassify_spec p4 wgZero true false 0 (by decide)]; rfl) rfl
      (by rw [WorkerGuards.answerSendClassify_spec p4 _ false 1 (by decide) true 1 (by decide) false]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_sendRevConflict]; rfl)
  let s10 : JointState := { s9 with deliv := ⟨3, true, 3, 1⟩, resultSlot := ⟨⟨1, 1, false, true, false, false, 0⟩, 3, .contentKey, false⟩ }
  have e10 : JointStep p4 p4 p4 p4 s9 s10 :=
    JointStep.workerFallbackResolve (wr' := ⟨1, 1, false, true, false, false, 0⟩) (by decide)
      (by rw [WorkerAnswerReplay.step_fallbackResolve]; rfl)
      (by unfold fallbackDelivRel; simp only [s9, s8, s7, s6, s5TypedPrompt, s3Reserved, and_self, ↓reduceIte]; rw [WorkerDelivery.step_recordTyped]; rfl)
  let s11 : JointState := { s10 with
    req := ⟨2, 4, 1, false, 0⟩, deliv := ⟨4, true, 0, 1⟩,
    resultSlot := ⟨⟨0, 1, false, false, false, false, 1⟩, 0, .none, false⟩, resultReceipt := ⟨.contentKey, 3, true⟩, noteKind := .acked }
  have e11 : JointStep p4 p4 p4 p4 s10 s11 :=
    JointStep.workerSendAckOk ⟨rfl, rfl⟩ (wg1 := { wgZero with send := 0 })
      (by rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 1 (by decide) false]; rfl) rfl
      (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s10, s9, s8, s7, s6, s5TypedPrompt, s3Reserved, sCreated, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_recordAck]; rfl) (by rw [WorkerAnswerReplay.step_sendOk p4 _ (by decide)]; rfl)
  let s12 : JointState := { s11 with typedSlot := ⟨⟨0, 0, false, false, false, false, 0⟩, 0, .none, false⟩ }
  have e12 : JointStep p4 p4 p4 p4 s11 s12 :=
    JointStep.workerReplayReceiptHit .typed (by decide) ⟨rfl, rfl⟩ ⟨rfl, by decide, rfl, rfl⟩ (wg1 := { wgZero with send := 0 })
      (by dsimp only [SlotKind.toNat]; rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 0 (by decide) false]; rfl) rfl
      (by unfold replayDelivRel; simp [s11])
      (by unfold replayReceiptSlotRel; simp only [s11, s10, s9, s8, s7, s6]; rw [WorkerAnswerReplay.step_sendOk p4 _ (by decide)]; rfl)
  exact ⟨s12, prefix_to_prompted.trans (.cons e6 (.cons e7 (.cons e8 (.cons e9 (.cons e10 (.cons e11 (.cons e12 (.nil _)))))))),
    rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

theorem witness_scenario_p_holder_done_receipt_replay :
    ∃ t, Path (JointStep p4 p4 p4 p4) initJoint t ∧
      t.req.st = 3 ∧ t.noteKind = .holderNote ∧ t.resultSlot.war.attempt = 0 := by
  let s6 : JointState := { s5TypedPrompt with resultSlot := ⟨⟨1, 1, false, false, false, false, 0⟩, 2, .contentKey, false⟩ }
  have e6 : JointStep p4 p4 p4 p4 s5TypedPrompt s6 :=
    JointStep.workerSubmitAck (by decide) rfl (by rw [WorkerAnswerReplay.step_submit p4 _ 1 (by decide)]; rfl)
  let s7 : JointState := { s6 with req := ⟨2, 3, 1, false, 0⟩, resultReceipt := ⟨.contentKey, 2, true⟩, noteKind := .acked }
  have e7 : JointStep p4 p4 p4 p4 s6 s7 :=
    JointStep.workerSendAckLostReply ⟨rfl, rfl, rfl⟩ (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s6, s5TypedPrompt, s3Reserved, sCreated, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
  let s8 : JointState := { s7 with
    req := ⟨3, 4, 1, false, 0⟩, deliv := ⟨6, true, 0, 1⟩,
    typedSlot := { s7.typedSlot with war := { s7.typedSlot.war with srv := 3 } },
    resultSlot := { s7.resultSlot with war := { s7.resultSlot.war with srv := 3 } },
    rejSlot := { s7.rejSlot with war := { s7.rejSlot.war with srv := 3 } }, noteKind := .holderNote }
  have e8 : JointStep p4 p4 p4 p4 s7 s8 :=
    JointStep.holderAnswerTerminal 3 (.inl rfl) (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s7, s6, s5TypedPrompt, s3Reserved, sCreated, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by simp [s7, s6, s5TypedPrompt, s3Reserved, WorkerDelivery.step_holderFinish])
      (by unfold holderDoneRel; simp [s7, s6, s5TypedPrompt, s3Reserved, sCreated, initJoint, initSlot, initWar, WorkerAnswerReplay.step_holderDone])
      (by unfold holderDoneRel; simp [s7, s6, WorkerAnswerReplay.step_holderDone])
      (by unfold holderDoneRel; simp [s7, s6, s5TypedPrompt, s3Reserved, sCreated, initJoint, initSlot, initWar, WorkerAnswerReplay.step_holderDone])
  let s9 : JointState := { s8 with resultSlot := ⟨⟨0, 1, false, false, false, false, 3⟩, 0, .none, false⟩ }
  have e9 : JointStep p4 p4 p4 p4 s8 s9 :=
    JointStep.workerReplayReceiptHit .result (by decide) ⟨rfl, rfl⟩ ⟨rfl, by decide, rfl, rfl⟩ (wg1 := { wgZero with send := 0 })
      (by dsimp only [SlotKind.toNat]; rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 1 (by decide) false]; rfl) rfl
      (by unfold replayDelivRel; simp [s8])
      (by unfold replayReceiptSlotRel; simp [JointState.slot, s8, s7, s6, WorkerAnswerReplay.step_settleDrop])
  exact ⟨s9, prefix_to_prompted.trans (.cons e6 (.cons e7 (.cons e8 (.cons e9 (.nil _))))), rfl, rfl, rfl⟩

theorem witness_pre_mark_crash_resume_and_deliver :
    ∃ t, Path (JointStep p4 p4 p4 p4) initJoint t ∧
      t.deliv.typedCount = 1 ∧ t.deliv.delivered = true := by
  let s4 : JointState := { s3Reserved with deliv := ⟨1, false, 0, 0⟩ }
  have e4 : JointStep p4 p4 p4 p4 s3Reserved s4 :=
    JointStep.workerRestart (by rw [WorkerDelivery.step_workerRestart]; rfl)
      (by rw [WorkerAnswerReplay.step_workerRestart]; rfl) (by rw [WorkerAnswerReplay.step_workerRestart]; rfl) (by rw [WorkerAnswerReplay.step_workerRestart]; rfl)
  let s5 : JointState := { s4 with deliv := ⟨1, false, 1, 0⟩, lastDeliveredRev := 2 }
  have e5 : JointStep p4 p4 p4 p4 s4 s5 :=
    JointStep.workerResume rfl (wg1 := { wgZero with candidate := 2 })
      (by rw [WorkerGuards.candidateFilter_spec p4 wgZero 1 (by decide)]; rfl) rfl (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s4, s3Reserved, sCreated, initJoint]; rw [ServerRequest.step_answerSame]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_resume]; rfl)
  let s6 : JointState := { s5 with deliv := ⟨1, true, 2, 0⟩ }
  let s7 : JointState := { s6 with deliv := ⟨1, true, 3, 1⟩ }
  exact ⟨s7, prefix_to_reserved.trans (.cons e4 (.cons e5 (.cons
    (JointStep.workerMarkDelivered (by decide) (by rw [WorkerDelivery.step_markDelivered]; rfl))
    (.cons (JointStep.workerTypePrompt true (by decide) (by rw [WorkerDelivery.step_typePrompt p4 _ true]; rfl)) (.nil _))))), rfl, rfl⟩

theorem witness_legacy_reservation_isolated :
    ∃ t, Path (JointStep p4 p4 p4 p4) initJoint t ∧
      t.noteKind = .legacyReserved ∧ t.deliv.srv = 2 ∧ t.deliv.typedCount = 0 := by
  let s3 : JointState := { sCreated false 0 with req := ⟨2, 2, 1, false, 0⟩, deliv := ⟨2, false, 0, 0⟩, noteKind := .legacyReserved }
  have e3 : JointStep p4 p4 p4 p4 (sCreated false 0) s3 :=
    JointStep.seedLegacyReservation (wg1 := { wgZero with candidate := 0 }) (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [sCreated, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_seedLegacy]; rfl) (by rw [WorkerGuards.candidateFilter_spec p4 wgZero 1 (by decide)]; rfl) rfl
  exact ⟨s3, (prefix_to_created p4 (by decide) false 0 (by decide)).trans (.cons e3 (.nil _)), rfl, rfl, rfl⟩

theorem witness_holder_done_drops_fallback :
    ∃ t, Path (JointStep p4 p4 p4 p4) initJoint t ∧
      t.req.st = 3 ∧ t.noteKind = .holderNote ∧ t.resultSlot.war.attempt = 0 := by
  let s6 : JointState := { s5TypedPrompt with resultSlot := ⟨⟨1, 1, false, false, false, false, 0⟩, 2, .contentKey, false⟩ }
  have e6 : JointStep p4 p4 p4 p4 s5TypedPrompt s6 :=
    JointStep.workerSubmitAck (by decide) rfl (by rw [WorkerAnswerReplay.step_submit p4 _ 1 (by decide)]; rfl)
  let s7 : JointState := { s6 with
    req := ⟨3, 3, 1, false, 0⟩, deliv := ⟨6, true, 0, 1⟩,
    typedSlot := { s6.typedSlot with war := { s6.typedSlot.war with srv := 3 } },
    resultSlot := { s6.resultSlot with war := { s6.resultSlot.war with srv := 3 } },
    rejSlot := { s6.rejSlot with war := { s6.rejSlot.war with srv := 3 } }, noteKind := .holderNote }
  have e7 : JointStep p4 p4 p4 p4 s6 s7 :=
    JointStep.holderAnswerTerminal 3 (.inl rfl) (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s6, s5TypedPrompt, s3Reserved, sCreated, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by simp [s6, s5TypedPrompt, s3Reserved, WorkerDelivery.step_holderFinish])
      (by unfold holderDoneRel; simp [s6, s5TypedPrompt, s3Reserved, sCreated, initJoint, initSlot, initWar, WorkerAnswerReplay.step_holderDone])
      (by unfold holderDoneRel; simp [s6, WorkerAnswerReplay.step_holderDone])
      (by unfold holderDoneRel; simp [s6, s5TypedPrompt, s3Reserved, sCreated, initJoint, initSlot, initWar, WorkerAnswerReplay.step_holderDone])
  let s8 : JointState := { s7 with resultSlot := { s7.resultSlot with war := { s7.resultSlot.war with attempt := 2 } } }
  have e8 : JointStep p4 p4 p4 p4 s7 s8 :=
    JointStep.workerAckRevConflictFallback (by decide) (fun ⟨hRet, _⟩ => by cases hRet)
      (serverRequest_refuses_older_expected_rev p4 s7.req true 1 2 2 0 false true (by decide) (by decide)).1
      (serverRequest_refuses_older_expected_rev p4 s7.req true 1 2 2 0 true true (by decide) (by decide)).2
      (wg1 := { wgZero with refusal := 1 }) (wg2 := { wgZero with refusal := 1, send := 1 })
      (by rw [WorkerGuards.answerRefusalClassify_spec p4 wgZero true false 0 (by decide)]; rfl) rfl
      (by rw [WorkerGuards.answerSendClassify_spec p4 _ false 1 (by decide) true 1 (by decide) false]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_sendRevConflict]; rfl)
  let s9 : JointState := { s8 with resultSlot := ⟨{ s8.resultSlot.war with attempt := 0, fbUsed := false }, 0, .none, false⟩ }
  have e9 : JointStep p4 p4 p4 p4 s8 s9 :=
    JointStep.workerFallbackResolve (wr' := { s8.resultSlot.war with attempt := 0, fbUsed := false }) (by decide)
      (by rw [WorkerAnswerReplay.step_fallbackResolve]; rfl) (by unfold fallbackDelivRel; simp)
  exact ⟨s9, prefix_to_prompted.trans (.cons e6 (.cons e7 (.cons e8 (.cons e9 (.nil _))))), rfl, rfl, rfl⟩

theorem witness_stale_and_expired_rejection_503_replay (rejKey : ReceiptKeyKind)
    (hKey : rejKey = .staleKey ∨ rejKey = .expiredKey) :
    ∃ t, Path (JointStep p4 p4 p4 p4) initJoint t ∧
      t.req.st = 4 ∧ t.req.rev = 2 ∧ t.noteKind = .rejected ∧
      t.deliv.srv = 5 ∧ t.rejSlot.war.attempt = 0 ∧ t.rejSlot.war.closedRej = true ∧
      t.rejReceipt = ⟨rejKey, 1, true⟩ := by
  have hNe : rejKey ≠ .none := by rcases hKey with rfl | rfl <;> decide
  let s3 : JointState := { sCreated true 1 with rejSlot := ⟨⟨1, 2, false, false, false, false, 0⟩, 1, rejKey, false⟩ }
  have e3 : JointStep p4 p4 p4 p4 (sCreated true 1) s3 :=
    JointStep.workerSubmitRejection rejKey hKey ⟨rfl, .inl rfl⟩ (wg1 := { wgZero with proposal := 2 })
      (by rw [WorkerGuards.proposalUsability_spec]; rfl) rfl (by rw [WorkerAnswerReplay.step_submit p4 _ 2 (by decide)]; rfl)
  let s4 : JointState := { s3 with
    req := ⟨4, 2, 1, true, 1⟩,
    typedSlot := { s3.typedSlot with war := { s3.typedSlot.war with srv := 3 } },
    resultSlot := { s3.resultSlot with war := { s3.resultSlot.war with srv := 3 } },
    rejReceipt := ⟨rejKey, 1, true⟩, noteKind := .rejected }
  have e4 : JointStep p4 p4 p4 p4 s3 s4 :=
    JointStep.workerSendRejectionLostReply ⟨rfl, rfl, rfl⟩ (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s3, sCreated, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by unfold holderDoneRel; simp [s3, sCreated, initJoint, initSlot, initWar, WorkerAnswerReplay.step_holderDone])
      (by unfold holderDoneRel; simp [s3, sCreated, initJoint, initSlot, initWar, WorkerAnswerReplay.step_holderDone])
  let s5 : JointState := { s4 with deliv := ⟨5, false, 0, 0⟩, rejSlot := ⟨⟨0, 2, false, false, true, false, 2⟩, 0, .none, false⟩ }
  have e5 : JointStep p4 p4 p4 p4 s4 s5 :=
    JointStep.workerReplayReceiptHit (s := s4) .rejection (wd' := ⟨5, false, 0, 0⟩) (wr' := ⟨0, 2, false, false, true, false, 2⟩)
      (by simp [s4]) ⟨rfl, rfl⟩ ⟨rfl, hNe, rfl, rfl⟩ (wg1 := { wgZero with send := 0 })
      (by dsimp only [SlotKind.toNat]; rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 2 (by decide) false]; rfl) rfl
      (by unfold replayDelivRel; simp only [s4, s3, sCreated, initJoint]; simp [WorkerDelivery.step_rejectProposal])
      (by unfold replayReceiptSlotRel; simp only [JointState.slot, s4, s3]; rw [WorkerAnswerReplay.step_sendOk p4 _ (by decide)]; rfl)
  exact ⟨s5, (prefix_to_created p4 (by decide) true 1 (by decide)).trans (.cons e3 (.cons e4 (.cons e5 (.nil _)))),
    rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

theorem neg_type_before_mark_allows_duplicate_typing :
    step WD p4 (WorkerDelivery.enc ⟨1, false, 1, 0⟩) ⟨"typePrompt", [boolV true]⟩ = none :=
  WorkerDelivery.neg_typePrompt_without_mark_refused p4 ⟨1, false, 1, 0⟩ rfl true

theorem neg_rebuilt_fallback_would_mutate_server :
    step WAR p4 (WorkerAnswerReplay.enc ⟨1, 1, true, false, false, true, 1⟩) ⟨"sendRevConflict", []⟩ = none ∧
    step SR p4 (ServerRequest.enc ⟨2, 3, 1, false, 0⟩)
      ⟨"answer", [boolV true, natV 1, enumV 2, natV 2, boolV false, boolV true, natV 0]⟩ = none :=
  ⟨WorkerAnswerReplay.neg_rebuilt_fallback_refused p4 _ rfl,
   (serverRequest_refuses_older_expected_rev p4 ⟨2, 3, 1, false, 0⟩ true 1 2 2 0 false true (by decide) (by decide)).1⟩

theorem neg_matching_content_key_cannot_enter_refusal_branch :
    let s : JointState := { initJoint with
      resultSlot := ⟨⟨1, 1, true, false, false, true, 1⟩, 3, .contentKey, false⟩,
      resultReceipt := ⟨.contentKey, 3, true⟩ }
    receiptHit s .result := ⟨rfl, by decide, rfl, rfl⟩

def audited : List Lean.Name := [
  ``serverRequest_refuses_older_expected_rev,
  ``serverRequest_refuses_superseded,
  ``reachable_joint_inv,
  ``at_most_once_typing,
  ``crash_after_mark_never_retypes,
  ``crash_before_mark_safely_resumes,
  ``legacy_reservation_never_typed,
  ``rebuilt_never_mutates_server_request,
  ``fallback_preserves_holder_answer,
  ``every_reachable_request_converges,
  ``DeliveredThrough.path,
  ``ready_request_reaches_ack,
  ``ready_request_pipeline_converges,
  ``neg_short_revision_budget_blocks_ack,
  ``witness_delivery_with_exact_headroom,
  ``witness_restart_r2_content_keys_hit_receipts,
  ``witness_restart_r3_legacy_keys_hit_server_fence,
  ``witness_lost_typed_reply_fallback_observes_typed_and_acks,
  ``witness_scenario_p_holder_done_receipt_replay,
  ``witness_pre_mark_crash_resume_and_deliver,
  ``witness_legacy_reservation_isolated,
  ``witness_holder_done_drops_fallback,
  ``witness_stale_and_expired_rejection_503_replay,
  ``neg_type_before_mark_allows_duplicate_typing,
  ``neg_rebuilt_fallback_would_mutate_server,
  ``neg_matching_content_key_cannot_enter_refusal_branch
]

end KanderFormal.Proofs.WorkerRequestProgress
