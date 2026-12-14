import KanderFormal.Proofs.WorkerRequestProgressPipeline

/-!
Cross-workflow safety theorems, direct `ServerRequest`-backed zero-mutation
proof for rebuilt attempts across all three per-kind replay slots, universal
convergence clearing all three slots WITHOUT any unguarded drop, Scenario R2 /
R3 / lost-reply fallback / post-holder receipt-replay witnesses, and negative
controls for `ServerClaim` × `ServerRequest` × `WorkerDelivery` ×
`WorkerAnswerReplay` × `WorkerGuards`.
-/
namespace KanderFormal.Proofs.WorkerRequestProgress

open KanderFormal KanderFormal.Proofs.Scalar

/-- Safety corollary 1 (AC5): across arbitrary crashes and restarts, every
collaboration request is typed into the agent pane at most once, and any
typing implies `Credential.Delivered` was durably persisted first. -/
theorem at_most_once_typing {clP rqP wdP wrP : Params} {s : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s) :
    s.deliv.typedCount ≤ 1 ∧ (s.deliv.typedCount = 1 → s.deliv.delivered = true) := by
  have hi := reachable_joint_inv hp
  exact ⟨WorkerDelivery.typed_le_one hi.delivReach,
    WorkerDelivery.typed_implies_delivered hi.delivReach⟩

/-- Safety corollary 2 (AC5): once `markDelivered` persisted `delivered = true`,
a worker restart leaves the request permanently non-deliverable and refuses
every subsequent `reserve`, `resume`, and `typePrompt`. -/
theorem crash_after_mark_never_retypes {clP rqP wdP wrP : Params} {s : JointState}
    (_hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hDel : s.deliv.delivered = true) :
    let restarted := { s.deliv with stage := 0 }
    step WD wdP (WorkerDelivery.enc restarted) ⟨"reserve", []⟩ = none ∧
    step WD wdP (WorkerDelivery.enc restarted) ⟨"resume", []⟩ = none ∧
    ∀ ok, step WD wdP (WorkerDelivery.enc restarted) ⟨"typePrompt", [boolV ok]⟩ = none := by
  refine ⟨?_, ?_, ?_⟩
  · rw [WorkerDelivery.step_reserve]; simp [hDel]
  · rw [WorkerDelivery.step_resume]; simp [hDel]
  · intro ok; rw [WorkerDelivery.step_typePrompt]; simp

/-- Safety corollary 3 (AC5): a crash before `markDelivered` (`srv = reserved`,
`delivered = false`) cleanly resumes after `workerRestart` through both
`WorkerGuards.candidateFilter` (`resumeReserved`) and `WorkerDelivery.resume`. -/
theorem crash_before_mark_safely_resumes {wdP wrP : Params} {s : JointState}
    (hRes : s.deliv.srv = 1) (hNotDel : s.deliv.delivered = false) :
    let restarted : WorkerDelivery.Wd := { s.deliv with stage := 0 }
    step WG wrP (WorkerGuards.enc wgZero)
      ⟨"candidateFilter", [enumV 1, boolV true, boolV true, boolV false]⟩ =
      some (WorkerGuards.enc { wgZero with candidate := 2 }) ∧
    step WD wdP (WorkerDelivery.enc restarted) ⟨"resume", []⟩ =
      some (WorkerDelivery.enc ({ restarted with stage := 1 } : WorkerDelivery.Wd)) := by
  constructor
  · rw [WorkerGuards.candidateFilter_spec wrP wgZero 1 (by decide)]; rfl
  · rw [WorkerDelivery.step_resume]; simp [hRes, hNotDel]

/-- Safety corollary 4 (AC5): a legacy reservation (`noteKind = .legacyReserved`)
is permanently isolated from resumption, marking, and typing. -/
theorem legacy_reservation_never_typed {clP rqP wdP wrP : Params} {s : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hLeg : s.noteKind = .legacyReserved) :
    step WD wdP (WorkerDelivery.enc s.deliv) ⟨"resume", []⟩ = none ∧
    step WD wdP (WorkerDelivery.enc s.deliv) ⟨"markDelivered", []⟩ = none ∧
    ∀ ok, step WD wdP (WorkerDelivery.enc s.deliv) ⟨"typePrompt", [boolV ok]⟩ = none := by
  have hi := reachable_joint_inv hp
  have hSrv2 : s.deliv.srv = 2 := hi.legacyCoupling hLeg
  obtain ⟨-, h1, h2, h3⟩ := WorkerDelivery.legacy_never_resumed_or_typed hi.delivReach hSrv2
  exact ⟨h1, h2, h3⟩

/-- Safety corollary 5 (AC5, PMQA-002): for ANY reachable state and ANY of the
three per-kind replay slots (`typed`, `result`, `rejection`) holding an open
rebuilt attempt:
1. Its carried `ExpectedRevision` is strictly positive and strictly below the
   request's current revision (`0 < expRev < s.req.rev`);
2. Sending it directly to `ServerRequest` (`answer` or `answerSame`) is ALWAYS
   refused (`none`) for every `(holder, cgen, ans, sameNote, window, card)` —
   derived directly from `ServerRequest.answer_expected`;
3. Fallback on `CodeRevisionConflict` is disabled both in `WorkerAnswerReplay`
   (`sendRevConflict = none`) and in `WorkerGuards.answerSendClassify` (`dropRefused = 3`). -/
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
  have := WorkerAnswerReplay.enc_inj hyW; subst this
  have hNot2 : (s.slot k).war.attempt ≠ 2 := by
    intro h2
    have := (hPW (s.slot k).war rfl).fbWaitInv h2 |>.2.1
    exact Bool.noConfusion (hReb.symm.trans this)
  have hAtt1 : (s.slot k).war.attempt = 1 := by omega
  obtain ⟨hPos, _, hLtFn⟩ := hi.openExpRevBound k hAtt1
  have hLt : (s.slot k).expRev < s.req.rev := hLtFn (.inl hReb)
  refine ⟨⟨hPos, hLt⟩, ?_, ?_, ?_⟩
  · intro holder cgen ans sameNote window card
    exact serverRequest_refuses_older_expected_rev rqP s.req holder cgen ans (s.slot k).expRev card sameNote window hPos hLt
  · exact WorkerAnswerReplay.neg_rebuilt_fallback_refused wrP (s.slot k).war hReb
  · cases k <;> rw [WorkerGuards.answerSendClassify_spec wrP wgZero false 1 (by decide) true _ (by decide) true] <;> rfl

/-- Safety corollary 6 (AC5): once the holder answers (`noteKind = .holderNote`),
`resultSlot.war.srv = 3` (`holderFinal`) so `fallbackResolve` drops any waiting
fallback attempt without overwriting the holder's terminal answer. -/
theorem fallback_preserves_holder_answer {clP rqP wdP wrP : Params} {s : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hHold : s.noteKind = .holderNote) (hWait : s.resultSlot.war.attempt = 2) :
    step WAR wrP (WorkerAnswerReplay.enc s.resultSlot.war) ⟨"fallbackResolve", []⟩ =
      some (WorkerAnswerReplay.enc { s.resultSlot.war with attempt := 0, fbUsed := false }) ∧
    s.resultSlot.war.srv = 3 := by
  have hi := reachable_joint_inv hp
  have hSrv3 : s.resultSlot.war.srv = 3 := (hi.holderNoteFinal hHold).2.1
  refine ⟨?_, hSrv3⟩
  rw [WorkerAnswerReplay.step_fallbackResolve]; simp [hWait, hSrv3]

/-- Helper: construct a `replayDelivRel` witness for any delivery state `wd`. -/
private theorem mk_replayDelivRel (wdP : Params) (k : SlotKind) (wd : WorkerDelivery.Wd) :
    ∃ wd', replayDelivRel wdP k wd wd' := by
  by_cases h1 : k = .typed ∧ wd.stage = 3 ∧ wd.srv = 1
  · refine ⟨{ wd with srv := 3 }, ?_⟩
    unfold replayDelivRel; simp [h1, WorkerDelivery.step_recordTyped]
  · by_cases h2 : k = .result ∧ wd.stage = 3 ∧ (wd.srv = 1 ∨ wd.srv = 3)
    · refine ⟨{ wd with srv := 4, stage := 0 }, ?_⟩
      unfold replayDelivRel; simp [h2, WorkerDelivery.step_recordAck]
    · by_cases h3 : k = .rejection ∧ (wd.srv = 0 ∨ wd.srv = 1) ∧ wd.delivered = false ∧ wd.stage = 0
      · refine ⟨{ wd with srv := 5, stage := 0 }, ?_⟩
        unfold replayDelivRel; simp [h3, WorkerDelivery.step_rejectProposal]
      · by_cases h4 : k = .rejection ∧ wd.srv = 1 ∧ wd.delivered = false ∧ wd.stage = 1
        · refine ⟨{ wd with srv := 5, stage := 0 }, ?_⟩
          unfold replayDelivRel; simp [h4, WorkerDelivery.step_recheckReject]
        · refine ⟨wd, ?_⟩
          unfold replayDelivRel; simp [h1, h2, h3, h4]

/-- A drain never fabricates a server-side holder change. -/
def DrainStep (cl rq wd wr : Params) (s t : JointState) :=
  JointStep cl rq wd wr s t ∧ (t.req.st = 5 → s.req.st = 5)

theorem drain_steps {cl rq wd wr s t} (p : Path (DrainStep cl rq wd wr) s t) :
    Path (JointStep cl rq wd wr) s t := by
  induction p with
  | nil => exact .nil _
  | cons h _ ih => exact .cons h.1 ih

/-- Helper: drain a single replay slot `k` to `attempt = 0` once the server
request is terminal (`s.req.st ∈ {3, 4, 5}`) using ONLY real production cleanup
paths (receipt hit -> `sendOk`/`replayReceiptSlotRel`, or receipt miss -> direct
`ServerRequest` refusal -> `dropRefused` or `fallback` + `fallbackResolve`). -/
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
  obtain ⟨hcW, -⟩ := WorkerAnswerReplay.reachable_inv hSlotR
  obtain ⟨w, hw, hAtt, hKd, hSrv⟩ := WorkerAnswerReplay.shape hcW
  have := WorkerAnswerReplay.enc_inj hw; subst this
  match hA : (s.slot k).war.attempt, hAtt with
  | 0, _ => exact ⟨s, .nil s, rfl, hA, fun _ _ => rfl⟩
  | 1, _ =>
    by_cases hHit : receiptHit s k
    · cases hRb : (s.slot k).war.rebuilt with
      | true =>
        let w' := { (s.slot k).war with
          attempt := 0, rebuilt := false, fbUsed := false,
          closedRej := (s.slot k).war.closedRej || decide ((s.slot k).war.openKind = 2) }
        have hOk : step WAR wrP (WorkerAnswerReplay.enc (s.slot k).war) ⟨"sendOk", []⟩ =
            some (WorkerAnswerReplay.enc w') := by
          rw [WorkerAnswerReplay.step_sendOk wrP _ hSrv]; simp [hA, hRb, w']
        have hCls : step WG wrP (WorkerGuards.enc wgZero)
            ⟨"answerSendClassify", [boolV true, enumV 0, boolV true, enumV k.toNat, boolV true]⟩ =
            some (WorkerGuards.enc { wgZero with send := 0 }) := by
          cases k <;> rw [WorkerGuards.answerSendClassify_spec wrP wgZero true 0 (by decide) true _ (by decide) true] <;> rfl
        refine ⟨s.setSlot k ⟨w', 0, .none, false⟩,
          .cons ⟨JointStep.workerSendRebuiltReceiptHit k hEx ⟨hRb, hA⟩ hHit hCls rfl hOk, by cases k <;> exact id⟩ (.nil _),
          ?_, ?_, ?_⟩
        · cases k <;> rfl
        · cases k <;> rfl
        · intro j hne; cases k <;> cases j <;> simp_all [JointState.setSlot, JointState.slot]
      | false =>
        obtain ⟨wd', hWdRel⟩ := mk_replayDelivRel wdP k s.deliv
        have hCls : step WG wrP (WorkerGuards.enc wgZero)
            ⟨"answerSendClassify", [boolV true, enumV 0, boolV true, enumV k.toNat, boolV false]⟩ =
            some (WorkerGuards.enc { wgZero with send := 0 }) := by
          cases k <;> rw [WorkerGuards.answerSendClassify_spec wrP wgZero true 0 (by decide) true _ (by decide) false] <;> rfl
        by_cases hs0 : (s.slot k).war.srv = 0
        · let w' := { (s.slot k).war with
            attempt := 0, rebuilt := false, fbUsed := false,
            closedRej := (s.slot k).war.closedRej || decide ((s.slot k).war.openKind = 2),
            srv := if (s.slot k).war.openKind = 1 then 1 else if (s.slot k).war.openKind = 2 then 2 else 0 }
          have hRel : replayReceiptSlotRel wrP (s.slot k).war w' := by
            unfold replayReceiptSlotRel; simp only [hs0, ↓reduceIte]
            rw [WorkerAnswerReplay.step_sendOk wrP _ hSrv]; simp [hA, hRb, hs0, w']
          refine ⟨{ s with deliv := wd' }.setSlot k ⟨w', 0, .none, false⟩,
            .cons ⟨JointStep.workerReplayReceiptHit k hEx ⟨hRb, hA⟩ hHit hCls rfl hWdRel hRel, by cases k <;> exact id⟩ (.nil _),
            ?_, ?_, ?_⟩
          · cases k <;> rfl
          · cases k <;> rfl
          · intro j hne; cases k <;> cases j <;> simp_all [JointState.setSlot, JointState.slot]
        · let w' := { (s.slot k).war with
            attempt := 0, rebuilt := false, fbUsed := false,
            closedRej := (s.slot k).war.closedRej || decide ((s.slot k).war.openKind = 2) }
          have hRel : replayReceiptSlotRel wrP (s.slot k).war w' := by
            unfold replayReceiptSlotRel; simp only [hs0, ↓reduceIte]
            rw [WorkerAnswerReplay.step_settleDrop]; simp [hA, w']
          refine ⟨{ s with deliv := wd' }.setSlot k ⟨w', 0, .none, false⟩,
            .cons ⟨JointStep.workerReplayReceiptHit k hEx ⟨hRb, hA⟩ hHit hCls rfl hWdRel hRel, by cases k <;> exact id⟩ (.nil _),
            ?_, ?_, ?_⟩
          · cases k <;> rfl
          · cases k <;> rfl
          · intro j hne; cases k <;> cases j <;> simp_all [JointState.setSlot, JointState.slot]
    · -- Receipt miss: prove direct ServerRequest refusal from `s.req.st ∈ {3, 4, 5}`!
      have hSrNone :
          step SR rqP (ServerRequest.enc s.req)
            ⟨"answer", [boolV true, natV s.claim.gen, enumV 2, natV (s.slot k).expRev, boolV false, boolV true, natV s.req.prev]⟩ = none ∧
          step SR rqP (ServerRequest.enc s.req)
            ⟨"answerSame", [boolV true, natV s.claim.gen, enumV 2, natV (s.slot k).expRev, boolV true, boolV true, natV s.req.prev]⟩ = none := by
        rcases hTerm with h3 | h4 | h5
        · obtain ⟨hPos, _, hLtFn⟩ := hi.openExpRevBound k hA
          have hLt := hLtFn (.inr (.inl h3))
          exact ⟨(serverRequest_refuses_older_expected_rev rqP s.req true s.claim.gen 2 (s.slot k).expRev s.req.prev false true hPos hLt).1,
            (serverRequest_refuses_older_expected_rev rqP s.req true s.claim.gen 2 (s.slot k).expRev s.req.prev true true hPos hLt).2⟩
        · obtain ⟨hPos, _, hLtFn⟩ := hi.openExpRevBound k hA
          have hLt := hLtFn (.inr (.inr h4))
          exact ⟨(serverRequest_refuses_older_expected_rev rqP s.req true s.claim.gen 2 (s.slot k).expRev s.req.prev false true hPos hLt).1,
            (serverRequest_refuses_older_expected_rev rqP s.req true s.claim.gen 2 (s.slot k).expRev s.req.prev true true hPos hLt).2⟩
        · exact ⟨(serverRequest_refuses_superseded rqP s.req true s.claim.gen 2 (s.slot k).expRev s.req.prev false true h5).1,
            (serverRequest_refuses_superseded rqP s.req true s.claim.gen 2 (s.slot k).expRev s.req.prev true true h5).2⟩
      let wDrop := { (s.slot k).war with
        attempt := 0, rebuilt := false, fbUsed := false,
        closedRej := (s.slot k).war.closedRej || decide ((s.slot k).war.openKind = 2) }
      have hDrop : step WAR wrP (WorkerAnswerReplay.enc (s.slot k).war) ⟨"settleDrop", []⟩ =
          some (WorkerAnswerReplay.enc wDrop) := by
        rw [WorkerAnswerReplay.step_settleDrop]; simp [hA, wDrop]
      cases hRb : (s.slot k).war.rebuilt with
      | true =>
        have hRef : step WG wrP (WorkerGuards.enc wgZero)
            ⟨"answerRefusalClassify", [boolV true, boolV false, enumV 0]⟩ =
            some (WorkerGuards.enc { wgZero with refusal := 1 }) := by
          rw [WorkerGuards.answerRefusalClassify_spec wrP wgZero true false 0 (by decide)]; rfl
        have hCls : step WG wrP (WorkerGuards.enc { wgZero with refusal := 1 })
            ⟨"answerSendClassify", [boolV false, enumV 1, boolV true, enumV k.toNat, boolV true]⟩ =
            some (WorkerGuards.enc { wgZero with refusal := 1, send := 3 }) := by
          cases k <;> rw [WorkerGuards.answerSendClassify_spec wrP _ false 1 (by decide) true _ (by decide) true] <;> rfl
        refine ⟨s.setSlot k ⟨wDrop, 0, .none, false⟩,
          .cons ⟨JointStep.workerSendRebuiltServerRefused k 2 hEx ⟨hRb, hA⟩ hHit hSrNone.1 hSrNone.2 hRef rfl hCls rfl hDrop, by cases k <;> exact id⟩ (.nil _),
          ?_, ?_, ?_⟩
        · cases k <;> rfl
        · cases k <;> rfl
        · intro j hne; cases k <;> cases j <;> simp_all [JointState.setSlot, JointState.slot]
      | false =>
        by_cases h5 : s.req.st = 5
        · -- `st = 5` (`superseded`) -> `CodeLeaseInvalid` (`refusal = 3`) -> `dropRefused` for ALL kinds!
          have hRef : step WG wrP (WorkerGuards.enc wgZero)
              ⟨"answerRefusalClassify", [boolV true, boolV false, enumV 2]⟩ =
              some (WorkerGuards.enc { wgZero with refusal := 3 }) := by
            rw [WorkerGuards.answerRefusalClassify_spec wrP wgZero true false 2 (by decide)]; rfl
          have hCls : step WG wrP (WorkerGuards.enc { wgZero with refusal := 3 })
              ⟨"answerSendClassify", [boolV false, enumV 3, boolV (!(s.slot k).war.fbUsed), enumV k.toNat, boolV false]⟩ =
              some (WorkerGuards.enc { wgZero with refusal := 3, send := 3 }) := by
            cases k <;> cases (s.slot _).war.fbUsed <;>
              rw [WorkerGuards.answerSendClassify_spec wrP _ false 3 (by decide) _ _ (by decide) false] <;> rfl
          refine ⟨s.setSlot k ⟨wDrop, 0, .none, false⟩,
            .cons ⟨JointStep.workerDropOnTerminalServerRefusal k 2 3 hEx ⟨hRb, hA⟩ hHit hSrNone.1 hSrNone.2
              (.inl ⟨rfl, .inl h5⟩) hRef rfl hCls rfl hDrop,by cases k <;> exact id⟩ (.nil _),
            ?_, ?_, ?_⟩
          · cases k <;> rfl
          · cases k <;> rfl
          · intro j hne; cases k <;> cases j <;> simp_all [JointState.setSlot, JointState.slot]
        · -- `st = 3 ∨ st = 4` (`done` / `rejected`) -> `CodeRevisionConflict` (`refusal = 1`).
          have h34 : s.req.st = 3 ∨ s.req.st = 4 := by rcases hTerm with h | h | h <;> omega
          have hRef : step WG wrP (WorkerGuards.enc wgZero)
              ⟨"answerRefusalClassify", [boolV true, boolV false, enumV 0]⟩ =
              some (WorkerGuards.enc { wgZero with refusal := 1 }) := by
            rw [WorkerGuards.answerRefusalClassify_spec wrP wgZero true false 0 (by decide)]; rfl
          cases k with
          | typed =>
            have hCls : step WG wrP (WorkerGuards.enc { wgZero with refusal := 1 })
                ⟨"answerSendClassify", [boolV false, enumV 1, boolV (!s.typedSlot.war.fbUsed), enumV 0, boolV false]⟩ =
                some (WorkerGuards.enc { wgZero with refusal := 1, send := 3 }) := by
              cases s.typedSlot.war.fbUsed <;> rw [WorkerGuards.answerSendClassify_spec wrP _ false 1 (by decide) _ 0 (by decide) false] <;> rfl
            exact ⟨s.setSlot .typed ⟨wDrop, 0, .none, false⟩,
              .cons ⟨JointStep.workerDropOnTerminalServerRefusal .typed 2 1 hEx ⟨hRb, hA⟩ hHit hSrNone.1 hSrNone.2
                (.inr ⟨rfl, h34⟩) hRef rfl hCls rfl hDrop,id⟩ (.nil _),
              rfl, rfl, fun j hne => by cases j <;> simp_all [JointState.setSlot, JointState.slot]⟩
          | rejection =>
            have hCls : step WG wrP (WorkerGuards.enc { wgZero with refusal := 1 })
                ⟨"answerSendClassify", [boolV false, enumV 1, boolV (!s.rejSlot.war.fbUsed), enumV 2, boolV false]⟩ =
                some (WorkerGuards.enc { wgZero with refusal := 1, send := 3 }) := by
              cases s.rejSlot.war.fbUsed <;> rw [WorkerGuards.answerSendClassify_spec wrP _ false 1 (by decide) _ 2 (by decide) false] <;> rfl
            exact ⟨s.setSlot .rejection ⟨wDrop, 0, .none, false⟩,
              .cons ⟨JointStep.workerDropOnTerminalServerRefusal .rejection 2 1 hEx ⟨hRb, hA⟩ hHit hSrNone.1 hSrNone.2
                (.inr ⟨rfl, h34⟩) hRef rfl hCls rfl hDrop,id⟩ (.nil _),
              rfl, rfl, fun j hne => by cases j <;> simp_all [JointState.setSlot, JointState.slot]⟩
          | result =>
            cases hFb : s.resultSlot.war.fbUsed with
            | true =>
              have hCls : step WG wrP (WorkerGuards.enc { wgZero with refusal := 1 })
                  ⟨"answerSendClassify", [boolV false, enumV 1, boolV (!s.resultSlot.war.fbUsed), enumV 1, boolV false]⟩ =
                  some (WorkerGuards.enc { wgZero with refusal := 1, send := 3 }) := by
                simp only [hFb, Bool.not_true]
                rw [WorkerGuards.answerSendClassify_spec wrP _ false 1 (by decide) false 1 (by decide) false]; rfl
              exact ⟨s.setSlot .result ⟨wDrop, 0, .none, false⟩,
                .cons ⟨JointStep.workerDropOnTerminalServerRefusal .result 2 1 hEx ⟨hRb, hA⟩ hHit hSrNone.1 hSrNone.2
                  (.inr ⟨rfl, h34⟩) hRef rfl hCls rfl hDrop,id⟩ (.nil _),
                rfl, rfl, fun j hne => by cases j <;> simp_all [JointState.setSlot, JointState.slot]⟩
            | false =>
              have hSrv3 : s.resultSlot.war.srv = 3 := hi.terminalResultFinal (by rcases h34 with h | h <;> omega)
              have hClsFb : step WG wrP (WorkerGuards.enc { wgZero with refusal := 1 })
                  ⟨"answerSendClassify", [boolV false, enumV 1, boolV true, enumV 1, boolV false]⟩ =
                  some (WorkerGuards.enc { wgZero with refusal := 1, send := 1 }) := by
                rw [WorkerGuards.answerSendClassify_spec wrP _ false 1 (by decide) true 1 (by decide) false]; rfl
              by_cases hOk1 : s.resultSlot.war.openKind = 1
              · let w1 := { s.resultSlot.war with attempt := 2 }
                have hRC : step WAR wrP (WorkerAnswerReplay.enc s.resultSlot.war) ⟨"sendRevConflict", []⟩ =
                    some (WorkerAnswerReplay.enc w1) := by
                  dsimp only [JointState.slot] at hA hRb
                  rw [WorkerAnswerReplay.step_sendRevConflict]; simp [hA, hOk1, hRb, hFb, w1]
                let s1 := { s with resultSlot := { s.resultSlot with war := w1 } }
                have step1 : JointStep clP rqP wdP wrP s s1 :=
                  JointStep.workerAckRevConflictFallback hEx hHit hSrNone.1 hSrNone.2 hRef rfl hClsFb rfl hRC
                let w2 := { w1 with attempt := 0, fbUsed := false }
                have hResFb : step WAR wrP (WorkerAnswerReplay.enc w1) ⟨"fallbackResolve", []⟩ =
                    some (WorkerAnswerReplay.enc w2) := by
                  rw [WorkerAnswerReplay.step_fallbackResolve]; simp [w1, hSrv3, w2]
                have hWdFb : fallbackDelivRel wdP s1.noteKind w2.attempt s1.deliv s1.deliv := by
                  unfold fallbackDelivRel; simp [w2]
                let s2 := { s1 with resultSlot := ⟨w2, 0, .none, false⟩ }
                have step2 : JointStep clP rqP wdP wrP s1 s2 :=
                  JointStep.workerFallbackResolve (wr' := w2) hEx hResFb hWdFb
                exact ⟨s2, .cons ⟨step1,id⟩ (.cons ⟨step2,id⟩ (.nil _)), rfl, rfl,
                  fun j hne => by cases j <;> simp_all [JointState.slot, s2, s1]⟩
              · let s1 := s.setSlot .result { s.resultSlot with retentionDue := true }
                have step1 : JointStep clP rqP wdP wrP s s1 := JointStep.workerClockAdvanceRetention .result hA
                have step2 : JointStep clP rqP wdP wrP s1 (s1.setSlot .result ⟨wDrop, 0, .none, false⟩) :=
                  JointStep.workerAbandonExpired .result hEx ⟨hA, rfl⟩ hDrop
                exact ⟨s1.setSlot .result ⟨wDrop, 0, .none, false⟩, .cons ⟨step1,id⟩ (.cons ⟨step2,id⟩ (.nil _)),
                  rfl, rfl, fun j hne => by cases j <;> simp_all [JointState.setSlot, JointState.slot, s1]⟩
  | 2, _ =>
    have hRes : k = .result := by
      cases k with
      | typed => exact absurd hA hi.nonResultNotFallbackWait.1
      | result => rfl
      | rejection => exact absurd hA hi.nonResultNotFallbackWait.2
    subst hRes
    have hSrv3 : s.resultSlot.war.srv = 3 := hi.terminalResultFinal (by rcases hTerm with h | h | h <;> omega)
    let w1 := { s.resultSlot.war with attempt := 0, fbUsed := false }
    have hFb : step WAR wrP (WorkerAnswerReplay.enc s.resultSlot.war) ⟨"fallbackResolve", []⟩ =
        some (WorkerAnswerReplay.enc w1) := by
      dsimp only [JointState.slot] at hA
      rw [WorkerAnswerReplay.step_fallbackResolve]; simp [hA, hSrv3, w1]
    have hWdFb : fallbackDelivRel wdP s.noteKind w1.attempt s.deliv s.deliv := by
      unfold fallbackDelivRel; simp [w1]
    let s1 := { s with resultSlot := ⟨w1, 0, .none, false⟩ }
    have step1 : JointStep clP rqP wdP wrP s s1 :=
      JointStep.workerFallbackResolve (wr' := w1) hEx hFb hWdFb
    exact ⟨s1, .cons ⟨step1,id⟩ (.nil _), rfl, rfl, fun j hne => by cases j <;> simp_all [JointState.slot, s1]⟩

/-- Helper: drain all three per-kind replay slots to empty (`attempt = 0`). -/
private theorem drain_all_slots {clP rqP wdP wrP : Params} {s : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hTerm : s.req.st = 3 ∨ s.req.st = 4 ∨ s.req.st = 5) :
    ∃ t, Path (DrainStep clP rqP wdP wrP) s t ∧
      (t.req.st = 3 ∨ t.req.st = 4 ∨ t.req.st = 5) ∧
      t.typedSlot.war.attempt = 0 ∧ t.resultSlot.war.attempt = 0 ∧ t.rejSlot.war.attempt = 0 := by
  have hi0 := reachable_joint_inv hp
  obtain ⟨s1, p1, hEq1, hT0, hRest1⟩ := drain_slot .typed hi0 hTerm
  have hp1 := hp.trans (drain_steps p1)
  have hi1 := reachable_joint_inv hp1
  have hTerm1 : s1.req.st = 3 ∨ s1.req.st = 4 ∨ s1.req.st = 5 := by rw [hEq1]; exact hTerm
  obtain ⟨s2, p2, hEq2, hR0, hRest2⟩ := drain_slot .result hi1 hTerm1
  have hp2 := hp1.trans (drain_steps p2)
  have hi2 := reachable_joint_inv hp2
  have hTerm2 : s2.req.st = 3 ∨ s2.req.st = 4 ∨ s2.req.st = 5 := by rw [hEq2]; exact hTerm1
  obtain ⟨s3, p3, hEq3, hJ0, hRest3⟩ := drain_slot .rejection hi2 hTerm2
  have hReq3 : s3.req = s.req := by rw [hEq3, hEq2, hEq1]
  have hT3 : s3.typedSlot.war.attempt = 0 := by
    have h3t := hRest3 .typed (by decide)
    have h2t := hRest2 .typed (by decide)
    simp only [JointState.slot] at h3t h2t hT0
    rw [h3t, h2t]; exact hT0
  have hR3 : s3.resultSlot.war.attempt = 0 := by
    have h3r := hRest3 .result (by decide)
    simp only [JointState.slot] at h3r hR0
    rw [h3r]; exact hR0
  exact ⟨s3, p1.trans (p2.trans p3), by rw [hReq3]; exact hTerm, hT3, hR3, hJ0⟩

/-- Universal convergence theorem (AC5, PMQA-002): under `ExternalTCB`, every
reachable created collaboration request (`req.st ≠ 0`) admits a finite
authorized continuation to a server terminal state (`done`/`rejected`/`superseded`)
with ALL THREE per-kind replay slots empty (`attempt = 0`) using ONLY real
production cleanup transitions (no unguarded drop). -/
theorem request_converges_without_handoff {clP rqP wdP wrP : Params} {s : JointState}
    (tcb : ExternalTCB rqP s.req.rev)
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hCreated : s.req.st ≠ 0) :
    ∃ t, Path (DrainStep clP rqP wdP wrP) s t ∧
      (t.req.st = 3 ∨ t.req.st = 4 ∨ t.req.st = 5) ∧
      t.typedSlot.war.attempt = 0 ∧ t.resultSlot.war.attempt = 0 ∧ t.rejSlot.war.attempt = 0 := by
  have hi := reachable_joint_inv hp
  have hReqConf := reachable_conforms ServerRequest.wellTyped hi.reqReach
  obtain ⟨yR, hyR, hstR, -, htgR, hprR⟩ := ServerRequest.shape hReqConf
  have := ServerRequest.enc_inj hyR; subst this
  match hS : s.req.st, hstR with
  | 0, _ => exact absurd hS hCreated
  | 3, _ => exact drain_all_slots hp (.inl hS)
  | 4, _ => exact drain_all_slots hp (.inr (.inl hS))
  | 5, _ => exact drain_all_slots hp (.inr (.inr hS))
  | 1, _ | 2, _ =>
    have hAct : s.req.st = 1 ∨ s.req.st = 2 := by omega
    obtain ⟨hCs, hCg, hD5, hD6, hT3, hR3, hJ3⟩ := hi.activeClaimMatchesTarget hAct
    obtain ⟨hcC, -⟩ := ServerClaim.reachable_inv hi.claimReach
    obtain ⟨yC, hyC, -, hgenC⟩ := ServerClaim.shape hcC
    have := ServerClaim.enc_inj hyC; subst this
    have hW : step SC clP (ServerClaim.enc s.claim)
        ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ =
        some (ServerClaim.enc s.claim) := by
      rw [ServerClaim.step_write]; simp [hgenC, hCs, ServerClaim.Holder]
    have hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 3, natV 0, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc { s.req with st := 3, rev := s.req.rev + 1 }) := by
      rw [ServerRequest.step_answer]
      have hGenLe : s.claim.gen ≤ rqP "maxGen" := by omega
      have hZLe : 0 ≤ rqP "maxRev" := Nat.zero_le _
      have hHR := tcb.revHeadroom
      have hAnsC : ServerRequest.AnsChecks s.req true s.claim.gen 3 0 true s.req.prev :=
        ⟨by decide, rfl, by omega, hCg.symm, by omega, .inl rfl, .inl (by intro ⟨_, _, h2⟩; omega)⟩
      have hNotSame : ¬ServerRequest.SameAns s.req 3 false := fun ⟨_, h⟩ => Bool.noConfusion h
      have hNotSet : ¬(s.req.st = 3 ∨ s.req.st = 4) := by omega
      simp [hGenLe, hZLe, hprR, hHR, hAnsC, hNotSame, hNotSet]
    have hWd : if s.deliv.srv ≠ 5 ∧ s.deliv.srv ≠ 6 then
        step WD wdP (WorkerDelivery.enc s.deliv) ⟨"holderFinish", []⟩ =
          some (WorkerDelivery.enc { s.deliv with srv := 6, stage := 0 })
      else { s.deliv with srv := 6, stage := 0 } = s.deliv := by
      simp [hD5, hD6, WorkerDelivery.step_holderFinish]
    have mkHD : ∀ w : WorkerAnswerReplay.War, w.srv ≠ 3 →
        holderDoneRel wrP w { w with srv := 3 } := by
      intro w hw3; unfold holderDoneRel; simp [hw3, WorkerAnswerReplay.step_holderDone]
    let s1 : JointState := { s with
      req := { s.req with st := 3, rev := s.req.rev + 1 },
      deliv := { s.deliv with srv := 6, stage := 0 },
      typedSlot := { s.typedSlot with war := { s.typedSlot.war with srv := 3 } },
      resultSlot := { s.resultSlot with war := { s.resultSlot.war with srv := 3 } },
      rejSlot := { s.rejSlot with war := { s.rejSlot.war with srv := 3 } },
      noteKind := .holderNote }
    have step1 : JointStep clP rqP wdP wrP s s1 :=
      JointStep.holderAnswerTerminal 3 (.inl rfl) hW hRq hWd
        (mkHD _ hT3) (mkHD _ hR3) (mkHD _ hJ3)
    obtain ⟨t, pt, hTerm, hT0, hR0, hJ0⟩ := drain_all_slots (hp.trans (.cons step1 (.nil _))) (.inl rfl)
    exact ⟨t, .cons ⟨step1,by intro h; cases h⟩ pt, hTerm, hT0, hR0, hJ0⟩

theorem every_reachable_request_converges {clP rqP wdP wrP : Params} {s : JointState}
    (tcb : ExternalTCB rqP s.req.rev)
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hCreated : s.req.st ≠ 0) :
    ∃ t, Path (JointStep clP rqP wdP wrP) s t ∧
      (t.req.st = 3 ∨ t.req.st = 4 ∨ t.req.st = 5) ∧
      t.typedSlot.war.attempt = 0 ∧ t.resultSlot.war.attempt = 0 ∧ t.rejSlot.war.attempt = 0 := by
  obtain ⟨t,p,ok⟩ := request_converges_without_handoff tcb hp hCreated
  exact ⟨t,drain_steps p,ok⟩

/-- With room for three delivery answers and a terminal holder answer, the
continuation actually delivers before settling and draining all three slots. -/
theorem ready_request_pipeline_converges {clP rqP wdP wrP : Params} {s : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (ready : DeliveryReady s) (ht : 0 < wdP "maxTyped") (hr : s.req.rev + 4 ≤ rqP "maxRev") :
    ∃ a t, DeliveredThrough clP rqP wdP wrP s a ∧ Path (JointStep clP rqP wdP wrP) a t ∧
      (t.req.st = 3 ∨ t.req.st = 4 ∨ t.req.st = 5) ∧
      t.typedSlot.war.attempt = 0 ∧ t.resultSlot.war.attempt = 0 ∧ t.rejSlot.war.attempt = 0 := by
  obtain ⟨a, ha⟩ := ready_request_reaches_ack hp ready ht (by omega)
  have hpa := hp.trans ha.path
  obtain ⟨t, pt⟩ := every_reachable_request_converges
    ⟨by rw [ha.1]; exact hr⟩ hpa (by rw [ha.2.1]; decide)
  exact ⟨a, t, ha, pt⟩

/-- No full delivery can fit if the revision budget runs out before ack. -/
theorem neg_short_revision_budget_blocks_ack {clP rqP wdP wrP : Params} {s a : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hr : rqP "maxRev" < s.req.rev + 3) : ¬DeliveredThrough clP rqP wdP wrP s a := by
  intro ha
  have hi := reachable_joint_inv (hp.trans ha.path)
  obtain ⟨yr, he, -, hrev, -⟩ := ServerRequest.shape (reachable_conforms ServerRequest.wellTyped hi.reqReach)
  have := ServerRequest.enc_inj he; subst this
  exact Nat.not_le_of_gt hr (ha.1 ▸ hrev)

/-- The four spare revisions suffice for a real claim and request created from scratch. -/
theorem witness_delivery_with_exact_headroom :
    let p : Params := fun _ => 5
    ∃ s a t, Path (JointStep p p p p) initJoint s ∧ DeliveredThrough p p p p s a ∧
      Path (JointStep p p p p) a t ∧ (t.req.st = 3 ∨ t.req.st = 4 ∨ t.req.st = 5) ∧
      t.typedSlot.war.attempt = 0 ∧ t.resultSlot.war.attempt = 0 ∧ t.rejSlot.war.attempt = 0 := by
  intro p
  let c := { initJoint with claim := ⟨true, 2, 1, true⟩ }
  have e1 : JointStep p p p p initJoint c :=
    JointStep.claimTask rfl (by rw [ServerClaim.step_claim p _ true]; rfl)
  let s := { c with req := ⟨1, 1, 1, false, 0⟩, noteKind := .none }
  have e2 : JointStep p p p p c s :=
    JointStep.createRequest false 0 (by rw [ServerClaim.step_standing]; rfl) (by rw [ServerRequest.step_create]; rfl)
  have hp : Path (JointStep p p p p) initJoint s := .cons e1 (.cons e2 (.nil _))
  obtain ⟨a, t, q⟩ := ready_request_pipeline_converges hp ⟨rfl, rfl, rfl, rfl⟩ (by decide) (by decide)
  exact ⟨s, a, t, hp, q⟩

/-! ## Non-empty reachability witnesses and negative controls -/

private def p4 : Params := fun _ => 4

/-- Shared witness prefix up to `typePrompt` (`req.rev = 2`, `deliv.stage = 3`,
`lastDeliveredRev = 2`). -/
private def s5TypedPrompt : JointState :=
  { initJoint with
    claim := ⟨true, 2, 1, true⟩,
    req := ⟨2, 2, 1, false, 0⟩,
    deliv := ⟨1, true, 3, 1⟩,
    lastDeliveredRev := 2,
    noteKind := .reserved }

private theorem prefix_to_prompted : Path (JointStep p4 p4 p4 p4) initJoint s5TypedPrompt := by
  let s1 : JointState := { initJoint with claim := ⟨true, 2, 1, true⟩ }
  have e1 : JointStep p4 p4 p4 p4 initJoint s1 :=
    JointStep.claimTask rfl (by rw [ServerClaim.step_claim p4 _ true]; rfl)
  let s2 : JointState := { s1 with req := ⟨1, 1, 1, false, 0⟩, noteKind := .none }
  have e2 : JointStep p4 p4 p4 p4 s1 s2 :=
    JointStep.createRequest false 0 (by rw [ServerClaim.step_standing]; rfl) (by rw [ServerRequest.step_create]; rfl)
  let s3 : JointState := { s2 with req := ⟨2, 2, 1, false, 0⟩, deliv := ⟨1, false, 1, 0⟩, lastDeliveredRev := 2, noteKind := .reserved }
  have e3 : JointStep p4 p4 p4 p4 s2 s3 :=
    JointStep.workerReserve (wg1 := { wgZero with candidate := 1 })
      (by rw [WorkerGuards.candidateFilter_spec p4 wgZero 0 (by decide)]; rfl) rfl
      (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s2, s1, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_reserve]; rfl)
  let s4 : JointState := { s3 with deliv := ⟨1, true, 2, 0⟩ }
  have e4 : JointStep p4 p4 p4 p4 s3 s4 :=
    JointStep.workerMarkDelivered (by decide) (by rw [WorkerDelivery.step_markDelivered]; rfl)
  have e5 : JointStep p4 p4 p4 p4 s4 s5TypedPrompt :=
    JointStep.workerTypePrompt true (by decide) (by rw [WorkerDelivery.step_typePrompt p4 _ true]; rfl)
  exact .cons e1 (.cons e2 (.cons e3 (.cons e4 (.cons e5 (.nil _)))))

/-- Witness 1 (Scenario R2, PMQA-002): normal worker commits `typed` (`contentKey`,
rev=2->3) and `acked` (`contentKey`, rev=3->4). After `workerRestart`,
`workerRebuildAckedRevGe3` populates BOTH `typedSlot` (`expRev=2, contentKey`)
and `resultSlot` (`expRev=3, contentKey`); BOTH hit matching stored receipts via
`workerSendRebuiltReceiptHit`, mutating nothing and draining all 3 slots! -/
theorem witness_restart_r2_content_keys_hit_receipts :
    ∃ t, Path (JointStep p4 p4 p4 p4) initJoint t ∧
      t.req.st = 2 ∧ t.req.rev = 4 ∧ t.noteKind = .acked ∧
      t.deliv.typedCount = 1 ∧
      t.typedSlot.war.attempt = 0 ∧ t.resultSlot.war.attempt = 0 ∧ t.rejSlot.war.attempt = 0 := by
  let s5 := s5TypedPrompt; have p5 := prefix_to_prompted
  let s6 : JointState := { s5 with typedSlot := ⟨⟨1, 0, false, false, false, false, 0⟩, 2, .contentKey, false⟩ }
  have e6 : JointStep p4 p4 p4 p4 s5 s6 :=
    JointStep.workerSubmitTyped (by decide) rfl (by rw [WorkerAnswerReplay.step_submit p4 _ 0 (by decide)]; rfl)
  let s7 : JointState := { s6 with
    req := ⟨2, 3, 1, false, 0⟩, deliv := ⟨3, true, 3, 1⟩, lastDeliveredRev := 3,
    typedSlot := ⟨⟨0, 0, false, false, false, false, 0⟩, 0, .none, false⟩,
    typedReceipt := ⟨.contentKey, 2, true⟩, noteKind := .typed }
  have e7 : JointStep p4 p4 p4 p4 s6 s7 :=
    JointStep.workerSendTypedOk ⟨rfl, rfl⟩ (wg1 := { wgZero with send := 0 })
      (by rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 0 (by decide) false]; rfl) rfl
      (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s6, s5, s5TypedPrompt, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_recordTyped]; rfl)
      (by rw [WorkerAnswerReplay.step_sendOk p4 _ (by decide)]; rfl)
  let s8 : JointState := { s7 with resultSlot := ⟨⟨1, 1, false, false, false, false, 0⟩, 3, .contentKey, false⟩ }
  have e8 : JointStep p4 p4 p4 p4 s7 s8 :=
    JointStep.workerSubmitAck (by decide) rfl (by rw [WorkerAnswerReplay.step_submit p4 _ 1 (by decide)]; rfl)
  let s9 : JointState := { s8 with
    req := ⟨2, 4, 1, false, 0⟩, deliv := ⟨4, true, 0, 1⟩,
    resultSlot := ⟨⟨0, 1, false, false, false, false, 1⟩, 0, .none, false⟩,
    resultReceipt := ⟨.contentKey, 3, true⟩, noteKind := .acked }
  have e9 : JointStep p4 p4 p4 p4 s8 s9 :=
    JointStep.workerSendAckOk ⟨rfl, rfl⟩ (wg1 := { wgZero with send := 0 })
      (by rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 1 (by decide) false]; rfl) rfl
      (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s8, s7, s6, s5, s5TypedPrompt, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_recordAck]; rfl)
      (by rw [WorkerAnswerReplay.step_sendOk p4 _ (by decide)]; rfl)
  let s10 : JointState := { s9 with
    deliv := ⟨4, true, 0, 1⟩,
    typedSlot := ⟨⟨0, 0, false, false, false, false, 0⟩, 0, .none, false⟩,
    resultSlot := ⟨⟨0, 1, false, false, false, false, 1⟩, 0, .none, false⟩,
    rejSlot := ⟨⟨0, 0, false, false, false, false, 0⟩, 0, .none, false⟩,
    tableRebuilt := false }
  have e10 : JointStep p4 p4 p4 p4 s9 s10 :=
    JointStep.workerRestart (by rw [WorkerDelivery.step_workerRestart])
      (by rw [WorkerAnswerReplay.step_workerRestart]) (by rw [WorkerAnswerReplay.step_workerRestart])
      (by rw [WorkerAnswerReplay.step_workerRestart]; rfl)
  let s11 : JointState := { s10 with
    typedSlot := ⟨⟨1, 0, true, false, false, true, 0⟩, 2, .contentKey, false⟩,
    resultSlot := ⟨⟨1, 1, true, false, false, true, 1⟩, 3, .contentKey, false⟩,
    tableRebuilt := true }
  have e11 : JointStep p4 p4 p4 p4 s10 s11 :=
    JointStep.workerRebuildAckedRevGe3 (wt' := ⟨1, 0, true, false, false, true, 0⟩) (wr' := ⟨1, 1, true, false, false, true, 1⟩)
      rfl ⟨rfl, rfl, by decide⟩ (wg1 := { wgZero with rebuild := 3 })
      (by rw [WorkerGuards.rebuildClassify_spec p4 wgZero true true 2 (by decide) 0 (by decide) 1 (by decide)]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_rebuild]; rfl) (by rw [WorkerAnswerReplay.step_rebuild]; rfl)
  let s12 : JointState := { s11 with typedSlot := ⟨⟨0, 0, false, false, false, true, 0⟩, 0, .none, false⟩ }
  have e12 : JointStep p4 p4 p4 p4 s11 s12 :=
    JointStep.workerSendRebuiltReceiptHit .typed (by decide) ⟨rfl, rfl⟩ ⟨rfl, by decide, rfl, rfl⟩
      (wg1 := { wgZero with send := 0 })
      (by dsimp only [SlotKind.toNat]; rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 0 (by decide) true]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_sendOk p4 _ (by decide)]; rfl)
  let s13 : JointState := { s12 with resultSlot := ⟨⟨0, 1, false, false, false, true, 1⟩, 0, .none, false⟩ }
  have e13 : JointStep p4 p4 p4 p4 s12 s13 :=
    JointStep.workerSendRebuiltReceiptHit .result (by decide) ⟨rfl, rfl⟩ ⟨rfl, by decide, rfl, rfl⟩
      (wg1 := { wgZero with send := 0 })
      (by dsimp only [SlotKind.toNat]; rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 1 (by decide) true]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_sendOk p4 _ (by decide)]; rfl)
  exact ⟨s13, p5.trans (.cons e6 (.cons e7 (.cons e8 (.cons e9 (.cons e10 (.cons e11 (.cons e12 (.cons e13 (.nil _))))))))),
    rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

/-- Witness 2 (Scenario R3, PMQA-002): an older worker committed `typed` and
`acked` using `.randomKey` receipts (`answer_restart_test.go:100-135`). After
`workerRestart`, `workerRebuildAckedRevGe3` rebuilds BOTH slots with `.contentKey`:
BOTH miss receipts (`randomKey ≠ contentKey`, proving `¬receiptHit`) and BOTH
hit the real `ServerRequest` revision fence (`expRev=2 < 4` and `expRev=3 < 4`)
via `workerSendRebuiltServerRefused`, leaving `req.rev = 4` unchanged and all 3
slots empty! -/
theorem witness_restart_r3_legacy_keys_hit_server_fence :
    ∃ t, Path (JointStep p4 p4 p4 p4) initJoint t ∧
      t.req.st = 2 ∧ t.req.rev = 4 ∧ t.noteKind = .acked ∧
      t.typedSlot.war.attempt = 0 ∧ t.resultSlot.war.attempt = 0 ∧ t.rejSlot.war.attempt = 0 := by
  let s5 := s5TypedPrompt; have p5 := prefix_to_prompted
  let s6 : JointState := { s5 with
    req := ⟨2, 3, 1, false, 0⟩, deliv := ⟨3, true, 3, 1⟩, lastDeliveredRev := 3,
    typedReceipt := ⟨.randomKey, 2, true⟩, noteKind := .typed }
  have e6 : JointStep p4 p4 p4 p4 s5 s6 :=
    JointStep.legacyWorkerCommitTyped (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s5, s5TypedPrompt, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_recordTyped]; rfl)
  let s7 : JointState := { s6 with
    req := ⟨2, 4, 1, false, 0⟩, deliv := ⟨4, true, 0, 1⟩,
    resultReceipt := ⟨.randomKey, 3, true⟩, noteKind := .acked }
  have e7 : JointStep p4 p4 p4 p4 s6 s7 :=
    JointStep.legacyWorkerCommitAcked (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s6, s5, s5TypedPrompt, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_recordAck]; rfl)
  let s8 : JointState := { s7 with
    deliv := ⟨4, true, 0, 1⟩,
    typedSlot := ⟨⟨0, 0, false, false, false, false, 0⟩, 0, .none, false⟩,
    resultSlot := ⟨⟨0, 0, false, false, false, false, 0⟩, 0, .none, false⟩,
    rejSlot := ⟨⟨0, 0, false, false, false, false, 0⟩, 0, .none, false⟩,
    tableRebuilt := false }
  have e8 : JointStep p4 p4 p4 p4 s7 s8 :=
    JointStep.workerRestart (by rw [WorkerDelivery.step_workerRestart])
      (by rw [WorkerAnswerReplay.step_workerRestart]; rfl) (by rw [WorkerAnswerReplay.step_workerRestart]; rfl)
      (by rw [WorkerAnswerReplay.step_workerRestart]; rfl)
  let s9 : JointState := { s8 with
    typedSlot := ⟨⟨1, 0, true, false, false, true, 0⟩, 2, .contentKey, false⟩,
    resultSlot := ⟨⟨1, 0, true, false, false, true, 0⟩, 3, .contentKey, false⟩,
    tableRebuilt := true }
  have e9 : JointStep p4 p4 p4 p4 s8 s9 :=
    JointStep.workerRebuildAckedRevGe3 (wt' := ⟨1, 0, true, false, false, true, 0⟩) (wr' := ⟨1, 0, true, false, false, true, 0⟩)
      rfl ⟨rfl, rfl, by decide⟩ (wg1 := { wgZero with rebuild := 3 })
      (by rw [WorkerGuards.rebuildClassify_spec p4 wgZero true true 2 (by decide) 0 (by decide) 1 (by decide)]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_rebuild]; rfl) (by rw [WorkerAnswerReplay.step_rebuild]; rfl)
  let s10 : JointState := { s9 with typedSlot := ⟨⟨0, 0, false, false, false, true, 0⟩, 0, .none, false⟩ }
  have hMissT : ¬receiptHit s9 .typed := fun ⟨_, _, hk, _⟩ => by cases hk
  have hFT := serverRequest_refuses_older_expected_rev p4 s9.req true 1 2 2 0 false true (by decide) (by decide)
  have hFTS := (serverRequest_refuses_older_expected_rev p4 s9.req true 1 2 2 0 true true (by decide) (by decide)).2
  have e10 : JointStep p4 p4 p4 p4 s9 s10 :=
    JointStep.workerSendRebuiltServerRefused .typed 2 (by decide) ⟨rfl, rfl⟩ hMissT hFT.1 hFTS
      (wg1 := { wgZero with refusal := 1 }) (wg2 := { wgZero with refusal := 1, send := 3 })
      (by rw [WorkerGuards.answerRefusalClassify_spec p4 wgZero true false 0 (by decide)]; rfl) rfl
      (by dsimp only [SlotKind.toNat]; rw [WorkerGuards.answerSendClassify_spec p4 _ false 1 (by decide) true 0 (by decide) true]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_settleDrop]; rfl)
  let s11 : JointState := { s10 with resultSlot := ⟨⟨0, 0, false, false, false, true, 0⟩, 0, .none, false⟩ }
  have hMissR : ¬receiptHit s10 .result := fun ⟨_, _, hk, _⟩ => by cases hk
  have hFR := serverRequest_refuses_older_expected_rev p4 s10.req true 1 2 3 0 false true (by decide) (by decide)
  have hFRS := (serverRequest_refuses_older_expected_rev p4 s10.req true 1 2 3 0 true true (by decide) (by decide)).2
  have e11 : JointStep p4 p4 p4 p4 s10 s11 :=
    JointStep.workerSendRebuiltServerRefused .result 2 (by decide) ⟨rfl, rfl⟩ hMissR hFR.1 hFRS
      (wg1 := { wgZero with refusal := 1 }) (wg2 := { wgZero with refusal := 1, send := 3 })
      (by rw [WorkerGuards.answerRefusalClassify_spec p4 wgZero true false 0 (by decide)]; rfl) rfl
      (by dsimp only [SlotKind.toNat]; rw [WorkerGuards.answerSendClassify_spec p4 _ false 1 (by decide) true 1 (by decide) true]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_settleDrop]; rfl)
  exact ⟨s11, p5.trans (.cons e6 (.cons e7 (.cons e8 (.cons e9 (.cons e10 (.cons e11 (.nil _))))))),
    rfl, rfl, rfl, rfl, rfl, rfl⟩

/-- Witness 3 (PMQA-007 `gatewayLostReply` on `typedNote`): `typedNote` commits
on the server (`rev=2->3`, receipt stored) with reply lost, keeping `deliv.srv = 1`
(`reserved`) and `lastDeliveredRev = 2`. Initial `ackedNote` expects `rev=2`,
hits `409` (`workerAckRevConflictFallback`), `workerFallbackResolve` observes
live `noteKind = .typed` and advances `WorkerDelivery` via `recordTyped` (`1 -> 3`)
and retries at `rev=3`, `workerSendAckOk` commits `rev=3->4` (`recordAck`: `3 -> 4`),
and `typedSlot` replays its stored receipt cleanly! -/
theorem witness_lost_typed_reply_fallback_observes_typed_and_acks :
    ∃ t, Path (JointStep p4 p4 p4 p4) initJoint t ∧
      t.req.st = 2 ∧ t.req.rev = 4 ∧ t.noteKind = .acked ∧ t.deliv.srv = 4 ∧
      t.typedSlot.war.attempt = 0 ∧ t.resultSlot.war.attempt = 0 ∧ t.rejSlot.war.attempt = 0 := by
  let s5 := s5TypedPrompt; have p5 := prefix_to_prompted
  let s6 : JointState := { s5 with typedSlot := ⟨⟨1, 0, false, false, false, false, 0⟩, 2, .contentKey, false⟩ }
  have e6 : JointStep p4 p4 p4 p4 s5 s6 :=
    JointStep.workerSubmitTyped (by decide) rfl (by rw [WorkerAnswerReplay.step_submit p4 _ 0 (by decide)]; rfl)
  let s7 : JointState := { s6 with req := ⟨2, 3, 1, false, 0⟩, typedReceipt := ⟨.contentKey, 2, true⟩, noteKind := .typed }
  have e7 : JointStep p4 p4 p4 p4 s6 s7 :=
    JointStep.workerSendTypedLostReply ⟨rfl, rfl, rfl⟩ (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s6, s5, s5TypedPrompt, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
  let s8 : JointState := { s7 with resultSlot := ⟨⟨1, 1, false, false, false, false, 0⟩, 2, .contentKey, false⟩ }
  have e8 : JointStep p4 p4 p4 p4 s7 s8 :=
    JointStep.workerSubmitAck (by decide) rfl (by rw [WorkerAnswerReplay.step_submit p4 _ 1 (by decide)]; rfl)
  let s9 : JointState := { s8 with resultSlot := ⟨⟨2, 1, false, false, false, false, 0⟩, 2, .contentKey, false⟩ }
  have hMiss8 : ¬receiptHit s8 .result := fun ⟨hRet, _⟩ => by cases hRet
  have hF8 := serverRequest_refuses_older_expected_rev p4 s8.req true 1 2 2 0 false true (by decide) (by decide)
  have hF8S := (serverRequest_refuses_older_expected_rev p4 s8.req true 1 2 2 0 true true (by decide) (by decide)).2
  have e9 : JointStep p4 p4 p4 p4 s8 s9 :=
    JointStep.workerAckRevConflictFallback (by decide) hMiss8 hF8.1 hF8S
      (wg1 := { wgZero with refusal := 1 }) (wg2 := { wgZero with refusal := 1, send := 1 })
      (by rw [WorkerGuards.answerRefusalClassify_spec p4 wgZero true false 0 (by decide)]; rfl) rfl
      (by rw [WorkerGuards.answerSendClassify_spec p4 _ false 1 (by decide) true 1 (by decide) false]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_sendRevConflict]; rfl)
  let s10 : JointState := { s9 with
    deliv := ⟨3, true, 3, 1⟩,
    resultSlot := ⟨⟨1, 1, false, true, false, false, 0⟩, 3, .contentKey, false⟩ }
  have e10 : JointStep p4 p4 p4 p4 s9 s10 :=
    JointStep.workerFallbackResolve (wr' := ⟨1, 1, false, true, false, false, 0⟩) (by decide)
      (by rw [WorkerAnswerReplay.step_fallbackResolve]; rfl)
      (by unfold fallbackDelivRel; simp only [s9, s8, s7, s6, s5, s5TypedPrompt, and_self, ↓reduceIte]; rw [WorkerDelivery.step_recordTyped]; rfl)
  let s11 : JointState := { s10 with
    req := ⟨2, 4, 1, false, 0⟩, deliv := ⟨4, true, 0, 1⟩,
    resultSlot := ⟨⟨0, 1, false, false, false, false, 1⟩, 0, .none, false⟩,
    resultReceipt := ⟨.contentKey, 3, true⟩, noteKind := .acked }
  have e11 : JointStep p4 p4 p4 p4 s10 s11 :=
    JointStep.workerSendAckOk ⟨rfl, rfl⟩ (wg1 := { wgZero with send := 0 })
      (by rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 1 (by decide) false]; rfl) rfl
      (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s10, s9, s8, s7, s6, s5, s5TypedPrompt, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_recordAck]; rfl)
      (by rw [WorkerAnswerReplay.step_sendOk p4 _ (by decide)]; rfl)
  let s12 : JointState := { s11 with typedSlot := ⟨⟨0, 0, false, false, false, false, 0⟩, 0, .none, false⟩ }
  have e12 : JointStep p4 p4 p4 p4 s11 s12 :=
    JointStep.workerReplayReceiptHit .typed (by decide) ⟨rfl, rfl⟩ ⟨rfl, by decide, rfl, rfl⟩
      (wg1 := { wgZero with send := 0 })
      (by dsimp only [SlotKind.toNat]; rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 0 (by decide) false]; rfl) rfl
      (by unfold replayDelivRel; simp [s11])
      (by unfold replayReceiptSlotRel; simp only [s11, s10, s9, s8, s7, s6]; rw [WorkerAnswerReplay.step_sendOk p4 _ (by decide)]; rfl)
  exact ⟨s12, p5.trans (.cons e6 (.cons e7 (.cons e8 (.cons e9 (.cons e10 (.cons e11 (.cons e12 (.nil _)))))))),
    rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

/-- Witness 4 (`TestScenarioPReplaysTheFallbackAfterTheHolderAnswered`, PMQA-002):
worker commits `ackedNote` with lost reply (503 after commit, receipt stored),
holder answers `done` (`req.st = 3`), and worker replays `resultSlot` hitting
the stored receipt (`workerReplayReceiptHit`), clearing `resultSlot` while
preserving holder's `done` (`req.st = 3, noteKind = .holderNote`). -/
theorem witness_scenario_p_holder_done_receipt_replay :
    ∃ t, Path (JointStep p4 p4 p4 p4) initJoint t ∧
      t.req.st = 3 ∧ t.noteKind = .holderNote ∧ t.resultSlot.war.attempt = 0 := by
  let s5 := s5TypedPrompt; have p5 := prefix_to_prompted
  let s6 : JointState := { s5 with resultSlot := ⟨⟨1, 1, false, false, false, false, 0⟩, 2, .contentKey, false⟩ }
  have e6 : JointStep p4 p4 p4 p4 s5 s6 :=
    JointStep.workerSubmitAck (by decide) rfl (by rw [WorkerAnswerReplay.step_submit p4 _ 1 (by decide)]; rfl)
  let s7 : JointState := { s6 with req := ⟨2, 3, 1, false, 0⟩, resultReceipt := ⟨.contentKey, 2, true⟩, noteKind := .acked }
  have e7 : JointStep p4 p4 p4 p4 s6 s7 :=
    JointStep.workerSendAckLostReply ⟨rfl, rfl, rfl⟩ (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s6, s5, s5TypedPrompt, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
  let s8 : JointState := { s7 with
    req := ⟨3, 4, 1, false, 0⟩, deliv := ⟨6, true, 0, 1⟩,
    typedSlot := { s7.typedSlot with war := { s7.typedSlot.war with srv := 3 } },
    resultSlot := { s7.resultSlot with war := { s7.resultSlot.war with srv := 3 } },
    rejSlot := { s7.rejSlot with war := { s7.rejSlot.war with srv := 3 } },
    noteKind := .holderNote }
  have e8 : JointStep p4 p4 p4 p4 s7 s8 :=
    JointStep.holderAnswerTerminal 3 (.inl rfl) (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s7, s6, s5, s5TypedPrompt, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by simp [s7, s6, s5, s5TypedPrompt, WorkerDelivery.step_holderFinish])
      (by unfold holderDoneRel; simp [s7, s6, s5, s5TypedPrompt, initJoint, initSlot, initWar, WorkerAnswerReplay.step_holderDone])
      (by unfold holderDoneRel; simp [s7, s6, WorkerAnswerReplay.step_holderDone])
      (by unfold holderDoneRel; simp [s7, s6, s5, s5TypedPrompt, initJoint, initSlot, initWar, WorkerAnswerReplay.step_holderDone])
  let s9 : JointState := { s8 with resultSlot := ⟨⟨0, 1, false, false, false, false, 3⟩, 0, .none, false⟩ }
  have e9 : JointStep p4 p4 p4 p4 s8 s9 :=
    JointStep.workerReplayReceiptHit .result (by decide) ⟨rfl, rfl⟩ ⟨rfl, by decide, rfl, rfl⟩
      (wg1 := { wgZero with send := 0 })
      (by dsimp only [SlotKind.toNat]; rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 1 (by decide) false]; rfl) rfl
      (by unfold replayDelivRel; simp [s8])
      (by unfold replayReceiptSlotRel; simp [JointState.slot, s8, s7, s6, WorkerAnswerReplay.step_settleDrop])
  exact ⟨s9, p5.trans (.cons e6 (.cons e7 (.cons e8 (.cons e9 (.nil _))))), rfl, rfl, rfl⟩

/-- Witness 5: crash before `markDelivered` leaves `reservedUntyped`, resumes
cleanly after restart, and types exactly once. -/
theorem witness_pre_mark_crash_resume_and_deliver :
    ∃ t, Path (JointStep p4 p4 p4 p4) initJoint t ∧
      t.deliv.typedCount = 1 ∧ t.deliv.delivered = true := by
  let s1 : JointState := { initJoint with claim := ⟨true, 2, 1, true⟩ }
  have e1 : JointStep p4 p4 p4 p4 initJoint s1 :=
    JointStep.claimTask rfl (by rw [ServerClaim.step_claim p4 _ true]; rfl)
  let s2 : JointState := { s1 with req := ⟨1, 1, 1, false, 0⟩, noteKind := .none }
  have e2 : JointStep p4 p4 p4 p4 s1 s2 :=
    JointStep.createRequest false 0 (by rw [ServerClaim.step_standing]; rfl) (by rw [ServerRequest.step_create]; rfl)
  let s3 : JointState := { s2 with req := ⟨2, 2, 1, false, 0⟩, deliv := ⟨1, false, 1, 0⟩, lastDeliveredRev := 2, noteKind := .reserved }
  have e3 : JointStep p4 p4 p4 p4 s2 s3 :=
    JointStep.workerReserve (wg1 := { wgZero with candidate := 1 })
      (by rw [WorkerGuards.candidateFilter_spec p4 wgZero 0 (by decide)]; rfl) rfl
      (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s2, s1, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_reserve]; rfl)
  let s4 : JointState := { s3 with deliv := ⟨1, false, 0, 0⟩ }
  have e4 : JointStep p4 p4 p4 p4 s3 s4 :=
    JointStep.workerRestart (by rw [WorkerDelivery.step_workerRestart])
      (by rw [WorkerAnswerReplay.step_workerRestart]; rfl)
      (by rw [WorkerAnswerReplay.step_workerRestart]; rfl)
      (by rw [WorkerAnswerReplay.step_workerRestart]; rfl)
  let s5 : JointState := { s4 with deliv := ⟨1, false, 1, 0⟩, lastDeliveredRev := 2 }
  have e5 : JointStep p4 p4 p4 p4 s4 s5 :=
    JointStep.workerResume rfl (wg1 := { wgZero with candidate := 2 })
      (by rw [WorkerGuards.candidateFilter_spec p4 wgZero 1 (by decide)]; rfl) rfl
      (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s4, s3, s2, s1, initJoint]; rw [ServerRequest.step_answerSame]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_resume]; rfl)
  let s6 : JointState := { s5 with deliv := ⟨1, true, 2, 0⟩ }
  have e6 : JointStep p4 p4 p4 p4 s5 s6 :=
    JointStep.workerMarkDelivered (by decide) (by rw [WorkerDelivery.step_markDelivered]; rfl)
  let s7 : JointState := { s6 with deliv := ⟨1, true, 3, 1⟩ }
  have e7 : JointStep p4 p4 p4 p4 s6 s7 :=
    JointStep.workerTypePrompt true (by decide) (by rw [WorkerDelivery.step_typePrompt p4 _ true]; rfl)
  exact ⟨s7, .cons e1 (.cons e2 (.cons e3 (.cons e4 (.cons e5 (.cons e6 (.cons e7 (.nil _))))))), rfl, rfl⟩

/-- Witness 6: legacy reservation is isolated (`deliv.srv = 2`, `typedCount = 0`). -/
theorem witness_legacy_reservation_isolated :
    ∃ t, Path (JointStep p4 p4 p4 p4) initJoint t ∧
      t.noteKind = .legacyReserved ∧ t.deliv.srv = 2 ∧ t.deliv.typedCount = 0 := by
  let s1 : JointState := { initJoint with claim := ⟨true, 2, 1, true⟩ }
  have e1 : JointStep p4 p4 p4 p4 initJoint s1 :=
    JointStep.claimTask rfl (by rw [ServerClaim.step_claim p4 _ true]; rfl)
  let s2 : JointState := { s1 with req := ⟨1, 1, 1, false, 0⟩, noteKind := .none }
  have e2 : JointStep p4 p4 p4 p4 s1 s2 :=
    JointStep.createRequest false 0 (by rw [ServerClaim.step_standing]; rfl) (by rw [ServerRequest.step_create]; rfl)
  let s3 : JointState := { s2 with req := ⟨2, 2, 1, false, 0⟩, deliv := ⟨2, false, 0, 0⟩, noteKind := .legacyReserved }
  have e3 : JointStep p4 p4 p4 p4 s2 s3 :=
    JointStep.seedLegacyReservation (wg1 := { wgZero with candidate := 0 })
      (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s2, s1, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_seedLegacy]; rfl)
      (by rw [WorkerGuards.candidateFilter_spec p4 wgZero 1 (by decide)]; rfl) rfl
  exact ⟨s3, .cons e1 (.cons e2 (.cons e3 (.nil _))), rfl, rfl, rfl⟩

/-- Witness 7: holder answers `done` while a fallback is pending -> fallback
drops without overwriting the holder's terminal answer. -/
theorem witness_holder_done_drops_fallback :
    ∃ t, Path (JointStep p4 p4 p4 p4) initJoint t ∧
      t.req.st = 3 ∧ t.noteKind = .holderNote ∧ t.resultSlot.war.attempt = 0 := by
  let s5 := s5TypedPrompt; have p5 := prefix_to_prompted
  let s6 : JointState := { s5 with resultSlot := ⟨⟨1, 1, false, false, false, false, 0⟩, 2, .contentKey, false⟩ }
  have e6 : JointStep p4 p4 p4 p4 s5 s6 :=
    JointStep.workerSubmitAck (by decide) rfl (by rw [WorkerAnswerReplay.step_submit p4 _ 1 (by decide)]; rfl)
  -- Holder answers `done` (rev=2->3), THEN ack hits 409 -> fallback -> resolves to drop!
  let s7 : JointState := { s6 with
    req := ⟨3, 3, 1, false, 0⟩, deliv := ⟨6, true, 0, 1⟩,
    typedSlot := { s6.typedSlot with war := { s6.typedSlot.war with srv := 3 } },
    resultSlot := { s6.resultSlot with war := { s6.resultSlot.war with srv := 3 } },
    rejSlot := { s6.rejSlot with war := { s6.rejSlot.war with srv := 3 } },
    noteKind := .holderNote }
  have e7 : JointStep p4 p4 p4 p4 s6 s7 :=
    JointStep.holderAnswerTerminal 3 (.inl rfl) (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s6, s5, s5TypedPrompt, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by simp [s6, s5, s5TypedPrompt, WorkerDelivery.step_holderFinish])
      (by unfold holderDoneRel; simp [s6, s5, s5TypedPrompt, initJoint, initSlot, initWar, WorkerAnswerReplay.step_holderDone])
      (by unfold holderDoneRel; simp [s6, WorkerAnswerReplay.step_holderDone])
      (by unfold holderDoneRel; simp [s6, s5, s5TypedPrompt, initJoint, initSlot, initWar, WorkerAnswerReplay.step_holderDone])
  let s8 : JointState := { s7 with resultSlot := { s7.resultSlot with war := { s7.resultSlot.war with attempt := 2 } } }
  have hMiss7 : ¬receiptHit s7 .result := fun ⟨hRet, _⟩ => by cases hRet
  have hF7 := serverRequest_refuses_older_expected_rev p4 s7.req true 1 2 2 0 false true (by decide) (by decide)
  have hF7S := (serverRequest_refuses_older_expected_rev p4 s7.req true 1 2 2 0 true true (by decide) (by decide)).2
  have e8 : JointStep p4 p4 p4 p4 s7 s8 :=
    JointStep.workerAckRevConflictFallback (by decide) hMiss7 hF7.1 hF7S
      (wg1 := { wgZero with refusal := 1 }) (wg2 := { wgZero with refusal := 1, send := 1 })
      (by rw [WorkerGuards.answerRefusalClassify_spec p4 wgZero true false 0 (by decide)]; rfl) rfl
      (by rw [WorkerGuards.answerSendClassify_spec p4 _ false 1 (by decide) true 1 (by decide) false]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_sendRevConflict]; rfl)
  let s9 : JointState := { s8 with resultSlot := ⟨{ s8.resultSlot.war with attempt := 0, fbUsed := false }, 0, .none, false⟩ }
  have e9 : JointStep p4 p4 p4 p4 s8 s9 :=
    JointStep.workerFallbackResolve (wr' := { s8.resultSlot.war with attempt := 0, fbUsed := false }) (by decide)
      (by rw [WorkerAnswerReplay.step_fallbackResolve]; rfl)
      (by unfold fallbackDelivRel; simp)
  exact ⟨s9, p5.trans (.cons e6 (.cons e7 (.cons e8 (.cons e9 (.nil _))))), rfl, rfl, rfl⟩

/-- Witness 8 (`TestStaleRejectionIsReplayedAfterAFailedAudit` and
`TestExpiredRejectionIsReplayedAfterAFailedAudit`, PMQA-002): for BOTH
`staleKey` and `expiredKey`, a proposal rejection commits on the server
(`req.st = 4`, `req.rev = 2`, `rejReceipt` stored with `rejKey` and `expRev = 1`)
with a lost/503 audit reply (`workerSendRejectionLostReply`) while keeping
`rejSlot` open (`attempt = 1`, `keyKind = rejKey`). On backoff replay, the same
worker hits the stored receipt (`workerReplayReceiptHit .rejection`), settling
`rejSlot` (`attempt = 0`, `closedRej = true`), stepping `WorkerDelivery` via
`rejectProposal` (`deliv.srv = 5`), and leaving `req.st = 4, req.rev = 2`
unchanged. -/
theorem witness_stale_and_expired_rejection_503_replay (rejKey : ReceiptKeyKind)
    (hKey : rejKey = .staleKey ∨ rejKey = .expiredKey) :
    ∃ t, Path (JointStep p4 p4 p4 p4) initJoint t ∧
      t.req.st = 4 ∧ t.req.rev = 2 ∧ t.noteKind = .rejected ∧
      t.deliv.srv = 5 ∧ t.rejSlot.war.attempt = 0 ∧ t.rejSlot.war.closedRej = true ∧
      t.rejReceipt = ⟨rejKey, 1, true⟩ := by
  have hNe : rejKey ≠ .none := by rcases hKey with rfl | rfl <;> decide
  let s1 : JointState := { initJoint with claim := ⟨true, 2, 1, true⟩ }
  have e1 : JointStep p4 p4 p4 p4 initJoint s1 :=
    JointStep.claimTask rfl (by rw [ServerClaim.step_claim p4 _ true]; rfl)
  let s2 : JointState := { s1 with req := ⟨1, 1, 1, true, 1⟩, noteKind := .none }
  have e2 : JointStep p4 p4 p4 p4 s1 s2 :=
    JointStep.createRequest true 1 (by rw [ServerClaim.step_standing]; rfl) (by rw [ServerRequest.step_create]; rfl)
  let s3 : JointState := { s2 with rejSlot := ⟨⟨1, 2, false, false, false, false, 0⟩, 1, rejKey, false⟩ }
  have e3 : JointStep p4 p4 p4 p4 s2 s3 :=
    JointStep.workerSubmitRejection rejKey hKey ⟨rfl, .inl rfl⟩
      (wg1 := { wgZero with proposal := 2 })
      (by rw [WorkerGuards.proposalUsability_spec]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_submit p4 _ 2 (by decide)]; rfl)
  let s4 : JointState := { s3 with
    req := ⟨4, 2, 1, true, 1⟩,
    typedSlot := { s3.typedSlot with war := { s3.typedSlot.war with srv := 3 } },
    resultSlot := { s3.resultSlot with war := { s3.resultSlot.war with srv := 3 } },
    rejReceipt := ⟨rejKey, 1, true⟩,
    noteKind := .rejected }
  have e4 : JointStep p4 p4 p4 p4 s3 s4 :=
    JointStep.workerSendRejectionLostReply ⟨rfl, rfl, rfl⟩
      (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s3, s2, s1, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by unfold holderDoneRel; simp [s3, s2, s1, initJoint, initSlot, initWar, WorkerAnswerReplay.step_holderDone])
      (by unfold holderDoneRel; simp [s3, s2, s1, initJoint, initSlot, initWar, WorkerAnswerReplay.step_holderDone])
  let s5 : JointState := { s4 with
    deliv := ⟨5, false, 0, 0⟩,
    rejSlot := ⟨⟨0, 2, false, false, true, false, 2⟩, 0, .none, false⟩ }
  have e5 : JointStep p4 p4 p4 p4 s4 s5 :=
    JointStep.workerReplayReceiptHit (s := s4) .rejection (wd' := ⟨5, false, 0, 0⟩)
      (wr' := ⟨0, 2, false, false, true, false, 2⟩) (by simp [s4]) ⟨rfl, rfl⟩
      ⟨rfl, hNe, rfl, rfl⟩
      (wg1 := { wgZero with send := 0 })
      (by dsimp only [SlotKind.toNat]; rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 2 (by decide) false]; rfl) rfl
      (by unfold replayDelivRel; simp only [s4, s3, s2, s1, initJoint]; simp [WorkerDelivery.step_rejectProposal])
      (by unfold replayReceiptSlotRel; simp only [JointState.slot, s4, s3]; rw [WorkerAnswerReplay.step_sendOk p4 _ (by decide)]; rfl)
  exact ⟨s5, .cons e1 (.cons e2 (.cons e3 (.cons e4 (.cons e5 (.nil _))))),
    rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

/-- Negative control 1: typing without persisting `delivered` first is refused
by `WorkerDelivery` (`neg_typePrompt_without_mark_refused`). -/
theorem neg_type_before_mark_allows_duplicate_typing :
    step WD p4 (WorkerDelivery.enc ⟨1, false, 1, 0⟩) ⟨"typePrompt", [boolV true]⟩ = none :=
  WorkerDelivery.neg_typePrompt_without_mark_refused p4 ⟨1, false, 1, 0⟩ rfl true

/-- Negative control 2: attempting fallback on a rebuilt attempt is refused by
`WorkerAnswerReplay` (`sendRevConflict = none`), AND `ServerRequest` itself
refuses the older `ExpectedRevision = 2` against `rev = 3`. -/
theorem neg_rebuilt_fallback_would_mutate_server :
    step WAR p4 (WorkerAnswerReplay.enc ⟨1, 1, true, false, false, true, 1⟩) ⟨"sendRevConflict", []⟩ = none ∧
    step SR p4 (ServerRequest.enc ⟨2, 3, 1, false, 0⟩)
      ⟨"answer", [boolV true, natV 1, enumV 2, natV 2, boolV false, boolV true, natV 0]⟩ = none :=
  ⟨WorkerAnswerReplay.neg_rebuilt_fallback_refused p4 _ rfl,
   (serverRequest_refuses_older_expected_rev p4 ⟨2, 3, 1, false, 0⟩ true 1 2 2 0 false true (by decide) (by decide)).1⟩

/-- Negative control 3 (PMQA-002): a rebuilt `contentKey` attempt matching a
retained `contentKey` server receipt satisfies `receiptHit` and therefore CANNOT
enter the refusal branch (`¬receiptHit` fails). -/
theorem neg_matching_content_key_cannot_enter_refusal_branch :
    let s : JointState := { initJoint with
      resultSlot := ⟨⟨1, 1, true, false, false, true, 1⟩, 3, .contentKey, false⟩,
      resultReceipt := ⟨.contentKey, 3, true⟩ }
    receiptHit s .result := by
  exact ⟨rfl, by decide, rfl, rfl⟩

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
