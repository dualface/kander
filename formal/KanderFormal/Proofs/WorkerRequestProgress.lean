import KanderFormal.Proofs.WorkerRequestModel

/-!
Cross-workflow safety theorems, direct `ServerRequest`-backed zero-mutation
proof for rebuilt attempts across all three per-kind replay slots, universal
convergence clearing all three slots, multi-slot restart witnesses, and
negative controls for `ServerClaim` × `ServerRequest` × `WorkerDelivery` ×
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
    let restarted := { s.deliv with stage := 0 }
    step WG wrP (WorkerGuards.enc wgZero)
      ⟨"candidateFilter", [enumV 1, boolV true, boolV true, boolV false]⟩ =
      some (WorkerGuards.enc { wgZero with candidate := 2 }) ∧
    step WD wdP (WorkerDelivery.enc restarted) ⟨"resume", []⟩ =
      some (WorkerDelivery.enc { restarted with stage := 1 }) := by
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
   refused (`none`) for every possible `(holder, cgen, ans, sameNote, window, card)`
   — derived directly from `ServerRequest.answer_expected`, NOT from record update;
3. Fallback on `CodeRevisionConflict` is disabled both in `WorkerAnswerReplay`
   (`sendRevConflict = none`) and in `WorkerGuards.answerSendClassify` (`dropRefused = 3`). -/
theorem rebuilt_never_mutates_server_request {clP rqP wdP wrP : Params} {s : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s) (k : SlotKind)
    (hOpen : (s.slot k).attempt ≠ 0) (hReb : (s.slot k).rebuilt = true) :
    (0 < s.expRev k ∧ s.expRev k < s.req.rev) ∧
    (∀ holder cgen ans sameNote window card,
      step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV holder, natV cgen, enumV ans, natV (s.expRev k), boolV sameNote, boolV window, natV card]⟩ = none ∧
      step SR rqP (ServerRequest.enc s.req)
        ⟨"answerSame", [boolV holder, natV cgen, enumV ans, natV (s.expRev k), boolV sameNote, boolV window, natV card]⟩ = none) ∧
    step WAR wrP (WorkerAnswerReplay.enc (s.slot k)) ⟨"sendRevConflict", []⟩ = none ∧
    step WG wrP (WorkerGuards.enc wgZero)
      ⟨"answerSendClassify", [boolV false, enumV 1, boolV true, enumV k.toNat, boolV true]⟩ =
      some (WorkerGuards.enc { wgZero with send := 3 }) := by
  have hi := reachable_joint_inv hp
  obtain ⟨hPos, hLt⟩ := hi.rebuiltRevBound k hOpen hReb
  refine ⟨⟨hPos, hLt⟩, ?_, ?_, ?_⟩
  · intro holder cgen ans sameNote window card
    exact serverRequest_refuses_older_expected_rev rqP s.req holder cgen ans (s.expRev k) card sameNote window hPos hLt
  · exact WorkerAnswerReplay.neg_rebuilt_fallback_refused wrP (s.slot k) hReb
  · cases k <;> rw [WorkerGuards.answerSendClassify_spec wrP wgZero false 1 (by decide) true _ (by decide) true] <;> rfl

/-- Safety corollary 6 (AC5): once the holder answers (`noteKind = .holderNote`),
`resultSlot.srv = 3` (`holderFinal`) so `fallbackResolve` drops any waiting
fallback attempt without overwriting the holder's terminal answer. -/
theorem fallback_preserves_holder_answer {clP rqP wdP wrP : Params} {s : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hHold : s.noteKind = .holderNote) (hWait : s.resultSlot.attempt = 2) :
    step WAR wrP (WorkerAnswerReplay.enc s.resultSlot) ⟨"fallbackResolve", []⟩ =
      some (WorkerAnswerReplay.enc { s.resultSlot with attempt := 0, fbUsed := false }) ∧
    s.resultSlot.srv = 3 := by
  have hi := reachable_joint_inv hp
  have hSrv3 : s.resultSlot.srv = 3 := (hi.holderNoteFinal hHold).2.1
  refine ⟨?_, hSrv3⟩
  rw [WorkerAnswerReplay.step_fallbackResolve]; simp [hWait, hSrv3]

/-- Helper: drain a single replay slot `k` to `attempt = 0` once the server
request exists (`s.req.st ≠ 0`) and `resultSlot.srv ≠ 0` when in `fallbackWait`. -/
private theorem drain_slot {clP rqP wdP wrP : Params} {s : JointState}
    (k : SlotKind) (hEx : s.req.st ≠ 0)
    (hReach : Reachable WAR wrP (WorkerAnswerReplay.enc (s.slot k)))
    (hWaitOk : (s.slot k).attempt = 2 → k = .result) :
    ∃ t, Path (JointStep clP rqP wdP wrP) s t ∧
      t.req = s.req ∧
      (t.slot k).attempt = 0 ∧
      (∀ j, j ≠ k → t.slot j = s.slot j) := by
  obtain ⟨hcW, -⟩ := WorkerAnswerReplay.reachable_inv hReach
  obtain ⟨w, hw, hAtt, -, -⟩ := WorkerAnswerReplay.shape hcW
  have := WorkerAnswerReplay.enc_inj hw; subst this
  match hA : (s.slot k).attempt, hAtt with
  | 0, _ => exact ⟨s, .nil s, rfl, hA, fun _ _ => rfl⟩
  | 1, _ =>
    let w' := { s.slot k with
      attempt := 0, rebuilt := false, fbUsed := false,
      closedRej := (s.slot k).closedRej || decide ((s.slot k).openKind = 2) }
    have hDrop : step WAR wrP (WorkerAnswerReplay.enc (s.slot k)) ⟨"settleDrop", []⟩ =
        some (WorkerAnswerReplay.enc w') := by
      rw [WorkerAnswerReplay.step_settleDrop]; simp [hA, w']
    refine ⟨s.setSlot k w' 0, .cons (JointStep.workerSettleDrop k hEx hDrop) (.nil _), ?_, ?_, ?_⟩
    · cases k <;> rfl
    · cases k <;> rfl
    · intro j hne; cases k <;> cases j <;> simp_all [JointState.setSlot, JointState.slot]
  | 2, _ =>
    have hRes : k = .result := hWaitOk hA
    subst hRes
    let w1 := { s.resultSlot with
      attempt := if s.resultSlot.srv = 0 then 1 else 0,
      fbUsed := decide (s.resultSlot.srv = 0) }
    have hFb : step WAR wrP (WorkerAnswerReplay.enc s.resultSlot) ⟨"fallbackResolve", []⟩ =
        some (WorkerAnswerReplay.enc w1) := by
      dsimp only [JointState.slot] at hA
      rw [WorkerAnswerReplay.step_fallbackResolve]
      by_cases h0 : s.resultSlot.srv = 0 <;> simp [hA, w1, h0]
    let s1 := { s with resultSlot := w1, resultExpRev := if w1.attempt = 1 then s.req.rev else 0 }
    have step1 : JointStep clP rqP wdP wrP s s1 := JointStep.workerFallbackResolve hEx hFb
    by_cases hs0 : s.resultSlot.srv = 0
    · have hA1 : w1.attempt = 1 := by simp [w1, hs0]
      let w2 := { w1 with
        attempt := 0, rebuilt := false, fbUsed := false,
        closedRej := w1.closedRej || decide (w1.openKind = 2) }
      have hDrop : step WAR wrP (WorkerAnswerReplay.enc s1.resultSlot) ⟨"settleDrop", []⟩ =
          some (WorkerAnswerReplay.enc w2) := by
        rw [WorkerAnswerReplay.step_settleDrop]; simp [s1, hA1, w2]
      refine ⟨s1.setSlot .result w2 0, .cons step1 (.cons (JointStep.workerSettleDrop .result hEx hDrop) (.nil _)),
        rfl, rfl, ?_⟩
      intro j hne; cases j <;> simp_all [JointState.setSlot, JointState.slot, s1]
    · have hA0 : w1.attempt = 0 := by simp [w1, hs0]
      refine ⟨s1, .cons step1 (.nil _), rfl, hA0, ?_⟩
      intro j hne; cases j <;> simp_all [JointState.slot, s1]

private theorem ite_some_p {c : Prop} [Decidable c] {α : Type} {a b : α}
    (h : (if c then some a else none) = some b) : c ∧ a = b := by
  split at h
  · exact ⟨‹_›, Option.some.inj h⟩
  · cases h

/-- Helper: in any reachable state, `typedSlot` and `rejSlot` never enter
`fallbackWait (2)` (only `resultSlot` invokes `sendRevConflict`). -/
private theorem non_result_slot_never_fallback_wait {clP rqP wdP wrP : Params} {s : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s) :
    s.typedSlot.attempt ≠ 2 ∧ s.rejSlot.attempt ≠ 2 := by
  have aux : ∀ a b, Path (JointStep clP rqP wdP wrP) a b →
      JointInv clP rqP wdP wrP a →
      (a.typedSlot.attempt ≠ 2 ∧ a.rejSlot.attempt ≠ 2) →
      (b.typedSlot.attempt ≠ 2 ∧ b.rejSlot.attempt ≠ 2) := by
    intro a b p
    induction p with
    | nil _ => intro _ h; exact h
    | cons hs _ ih =>
      intro hi ⟨hT, hJ⟩
      apply ih (step_joint_inv hi hs)
      obtain ⟨hcWT, -⟩ := WorkerAnswerReplay.reachable_inv hi.typedReach
      obtain ⟨yWT, hyWT, -, -, hsrvWT⟩ := WorkerAnswerReplay.shape hcWT
      have := WorkerAnswerReplay.enc_inj hyWT; subst this
      obtain ⟨hcWJ, -⟩ := WorkerAnswerReplay.reachable_inv hi.rejReach
      obtain ⟨yWJ, hyWJ, -, -, hsrvWJ⟩ := WorkerAnswerReplay.shape hcWJ
      have := WorkerAnswerReplay.enc_inj hyWJ; subst this
      cases hs with
      | workerSubmitTyped _ _ hWr =>
        rw [WorkerAnswerReplay.step_submit wrP _ 0 (by decide)] at hWr
        obtain ⟨_, hEq⟩ := ite_some_p hWr; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
        exact ⟨by simp, hJ⟩
      | workerSendTypedOk _ _ _ _ _ _ hWr =>
        rw [WorkerAnswerReplay.step_sendOk wrP _ hsrvWT] at hWr
        obtain ⟨_, hEq⟩ := ite_some_p hWr; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
        exact ⟨by simp, hJ⟩
      | workerSubmitRejection _ _ _ hWr =>
        rw [WorkerAnswerReplay.step_submit wrP _ 2 (by decide)] at hWr
        obtain ⟨_, hEq⟩ := ite_some_p hWr; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
        exact ⟨hT, by simp⟩
      | workerSendRejectionOk _ _ _ _ hWr =>
        rw [WorkerAnswerReplay.step_sendOk wrP _ hsrvWJ] at hWr
        obtain ⟨_, hEq⟩ := ite_some_p hWr; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
        exact ⟨hT, by simp⟩
      | workerSettleDrop k _ hWr =>
        rw [WorkerAnswerReplay.step_settleDrop] at hWr
        obtain ⟨_, hEq⟩ := ite_some_p hWr; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
        cases k <;> simp [JointState.setSlot, hT, hJ]
      | workerRestart _ hWt _ hWj =>
        rw [WorkerAnswerReplay.step_workerRestart] at hWt hWj
        obtain rfl := WorkerAnswerReplay.enc_inj (Option.some.inj hWt).symm
        obtain rfl := WorkerAnswerReplay.enc_inj (Option.some.inj hWj).symm
        exact ⟨by simp, by simp⟩
      | workerRebuildTypedOnly _ _ _ _ hWt =>
        rw [WorkerAnswerReplay.step_rebuild] at hWt
        obtain ⟨_, hEq⟩ := ite_some_p hWt; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
        refine ⟨?_, hJ⟩; dsimp only; split <;> decide
      | workerRebuildAckedRevGe3 _ _ _ _ hWt _ =>
        rw [WorkerAnswerReplay.step_rebuild] at hWt
        obtain ⟨_, hEq⟩ := ite_some_p hWt; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
        refine ⟨?_, hJ⟩; dsimp only; split <;> decide
      | workerRebuildRejected _ _ _ _ hWj =>
        rw [WorkerAnswerReplay.step_rebuild] at hWj
        obtain ⟨_, hEq⟩ := ite_some_p hWj; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
        refine ⟨hT, ?_⟩; dsimp only; split <;> decide
      | workerSendRebuiltReceiptHit k _ _ _ _ _ hWr =>
        cases k with
        | typed =>
          dsimp only [JointState.slot] at hWr
          rw [WorkerAnswerReplay.step_sendOk wrP _ hsrvWT] at hWr
          obtain ⟨_, hEq⟩ := ite_some_p hWr; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
          exact ⟨by simp [JointState.setSlot], hJ⟩
        | result => exact ⟨hT, hJ⟩
        | rejection =>
          dsimp only [JointState.slot] at hWr
          rw [WorkerAnswerReplay.step_sendOk wrP _ hsrvWJ] at hWr
          obtain ⟨_, hEq⟩ := ite_some_p hWr; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
          exact ⟨hT, by simp [JointState.setSlot]⟩
      | workerSendRebuiltServerRefused k _ _ _ _ _ _ _ _ _ hWr =>
        rw [WorkerAnswerReplay.step_settleDrop] at hWr
        obtain ⟨_, hEq⟩ := ite_some_p hWr; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
        cases k <;> simp [JointState.setSlot, hT, hJ]
      | holderAnswerTerminal _ _ _ _ _ hWt _ hWj =>
        have ht' : ∀ w w', holderDoneRel wrP w w' → w'.attempt = w.attempt := by
          intro w w' h; unfold holderDoneRel at h
          split at h
          · rw [WorkerAnswerReplay.step_holderDone] at h
            obtain ⟨_, hEq⟩ := ite_some_p h; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm; rfl
          · subst h; rfl
        exact ⟨(ht' _ _ hWt) ▸ hT, (ht' _ _ hWj) ▸ hJ⟩
      | handoffSupersede _ _ _ hWt _ hWj =>
        have ht' : ∀ w w', holderDoneRel wrP w w' → w'.attempt = w.attempt := by
          intro w w' h; unfold holderDoneRel at h
          split at h
          · rw [WorkerAnswerReplay.step_holderDone] at h
            obtain ⟨_, hEq⟩ := ite_some_p h; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm; rfl
          · subst h; rfl
        exact ⟨(ht' _ _ hWt) ▸ hT, (ht' _ _ hWj) ▸ hJ⟩
      | _ => exact ⟨hT, hJ⟩
  exact aux initJoint s hp (init_joint_inv clP rqP wdP wrP) ⟨by decide, by decide⟩

/-- Helper: drain all three per-kind replay slots to empty (`attempt = 0`). -/
private theorem drain_all_slots {clP rqP wdP wrP : Params} {s : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hTerm : s.req.st = 3 ∨ s.req.st = 4 ∨ s.req.st = 5) :
    ∃ t, Path (JointStep clP rqP wdP wrP) s t ∧
      (t.req.st = 3 ∨ t.req.st = 4 ∨ t.req.st = 5) ∧
      t.typedSlot.attempt = 0 ∧ t.resultSlot.attempt = 0 ∧ t.rejSlot.attempt = 0 := by
  have hi0 := reachable_joint_inv hp
  have hEx0 : s.req.st ≠ 0 := by rcases hTerm with h | h | h <;> omega
  obtain ⟨hTn0, hJn0⟩ := non_result_slot_never_fallback_wait hp
  obtain ⟨s1, p1, hEq1, hT0, hRest1⟩ := drain_slot .typed hEx0 hi0.typedReach (fun h2 => absurd h2 hTn0)
  have hp1 := hp.trans p1
  have hi1 := reachable_joint_inv hp1
  have hEx1 : s1.req.st ≠ 0 := by rw [hEq1]; exact hEx0
  obtain ⟨s2, p2, hEq2, hR0, hRest2⟩ := drain_slot .result hEx1 hi1.resultReach (fun _ => rfl)
  have hp2 := hp1.trans p2
  have hi2 := reachable_joint_inv hp2
  have hEx2 : s2.req.st ≠ 0 := by rw [hEq2, hEq1]; exact hEx0
  obtain ⟨-, hJn2⟩ := non_result_slot_never_fallback_wait hp2
  obtain ⟨s3, p3, hEq3, hJ0, hRest3⟩ := drain_slot .rejection hEx2 hi2.rejReach (fun h2 => absurd h2 hJn2)
  have hReq3 : s3.req = s.req := by rw [hEq3, hEq2, hEq1]
  have hT3 : s3.typedSlot.attempt = 0 := by
    have h3t := hRest3 .typed (by decide)
    have h2t := hRest2 .typed (by decide)
    simp only [JointState.slot] at h3t h2t hT0
    rw [h3t, h2t]; exact hT0
  have hR3 : s3.resultSlot.attempt = 0 := by
    have h3r := hRest3 .result (by decide)
    simp only [JointState.slot] at h3r hR0
    rw [h3r]; exact hR0
  exact ⟨s3, p1.trans (p2.trans p3), by rw [hReq3]; exact hTerm, hT3, hR3, hJ0⟩

/-- Universal convergence theorem (AC5, PMQA-002): under `ExternalTCB`, every
reachable created collaboration request (`req.st ≠ 0`) admits a finite
authorized continuation to a server terminal state (`done`/`rejected`/`superseded`)
with ALL THREE per-kind replay slots empty (`typedSlot.attempt = 0 ∧
resultSlot.attempt = 0 ∧ rejSlot.attempt = 0`). -/
theorem every_reachable_request_converges {clP rqP wdP wrP : Params} {s : JointState}
    (tcb : ExternalTCB rqP s.req.rev)
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hCreated : s.req.st ≠ 0) :
    ∃ t, Path (JointStep clP rqP wdP wrP) s t ∧
      (t.req.st = 3 ∨ t.req.st = 4 ∨ t.req.st = 5) ∧
      t.typedSlot.attempt = 0 ∧ t.resultSlot.attempt = 0 ∧ t.rejSlot.attempt = 0 := by
  have hi := reachable_joint_inv hp
  have hReqConf := reachable_conforms ServerRequest.wellTyped hi.reqReach
  obtain ⟨yR, hyR, hstR, hrevR, htgR, hprR⟩ := ServerRequest.shape hReqConf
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
      typedSlot := { s.typedSlot with srv := 3 },
      resultSlot := { s.resultSlot with srv := 3 },
      rejSlot := { s.rejSlot with srv := 3 },
      noteKind := .holderNote }
    have step1 : JointStep clP rqP wdP wrP s s1 :=
      JointStep.holderAnswerTerminal 3 (.inl rfl) hW hRq hWd
        (mkHD _ hT3) (mkHD _ hR3) (mkHD _ hJ3)
    obtain ⟨t, pt, hTerm, hT0, hR0, hJ0⟩ := drain_all_slots (hp.trans (.cons step1 (.nil _))) (.inl rfl)
    exact ⟨t, .cons step1 pt, hTerm, hT0, hR0, hJ0⟩

/-! ## Non-empty reachability witnesses and negative controls -/

private def p4 : Params := fun _ => 4

/-- Witness 1 (PMQA-002 multi-slot `acked` restart rebuild + real `ServerRequest` fence):
Delivers a request through `reserve` (rev=2), `typed` (rev=3, `typedReceiptRev=2`),
and `acked` (rev=4, `resultReceiptRev=3`). After `workerRestart`, `workerRebuildAckedRevGe3`
simultaneously populates BOTH `typedSlot` (`expRev=2`) AND `resultSlot` (`expRev=3`).
`typedSlot` settles via `workerSendRebuiltReceiptHit` and `resultSlot` hits the real
`ServerRequest` revision fence (`workerSendRebuiltServerRefused`, proving `step SR = none`
for `expRev=3 < 4`), leaving `req.rev = 4`, `noteKind = .acked`, and ALL 3 slots empty! -/
theorem witness_multi_slot_acked_restart_rebuild_zero_mutation :
    ∃ t, Path (JointStep p4 p4 p4 p4) initJoint t ∧
      t.req.st = 2 ∧ t.req.rev = 4 ∧ t.noteKind = .acked ∧
      t.deliv.typedCount = 1 ∧
      t.typedSlot.attempt = 0 ∧ t.resultSlot.attempt = 0 ∧ t.rejSlot.attempt = 0 := by
  let s1 : JointState := { initJoint with claim := ⟨true, 2, 1, true⟩ }
  have e1 : JointStep p4 p4 p4 p4 initJoint s1 :=
    JointStep.claimTask rfl (by rw [ServerClaim.step_claim p4 _ true]; rfl)
  let s2 : JointState := { s1 with req := ⟨1, 1, 1, false, 0⟩, noteKind := .none }
  have e2 : JointStep p4 p4 p4 p4 s1 s2 :=
    JointStep.createRequest false 0
      (by rw [ServerClaim.step_standing]; rfl)
      (by rw [ServerRequest.step_create]; rfl)
  let s3 : JointState := { s2 with req := ⟨2, 2, 1, false, 0⟩, deliv := ⟨1, false, 1, 0⟩, noteKind := .reserved }
  have e3 : JointStep p4 p4 p4 p4 s2 s3 :=
    JointStep.workerReserve (wg1 := { wgZero with candidate := 1 })
      (by rw [WorkerGuards.candidateFilter_spec p4 wgZero 0 (by decide)]; rfl) rfl
      (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s2, s1, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_reserve]; rfl)
  let s4 : JointState := { s3 with deliv := ⟨1, true, 2, 0⟩ }
  have e4 : JointStep p4 p4 p4 p4 s3 s4 :=
    JointStep.workerMarkDelivered (by decide) (by rw [WorkerDelivery.step_markDelivered]; rfl)
  let s5 : JointState := { s4 with deliv := ⟨1, true, 3, 1⟩ }
  have e5 : JointStep p4 p4 p4 p4 s4 s5 :=
    JointStep.workerTypePrompt true (by decide) (by rw [WorkerDelivery.step_typePrompt p4 _ true]; rfl)
  let s6 : JointState := { s5 with typedSlot := ⟨1, 0, false, false, false, false, 0⟩, typedExpRev := 2 }
  have e6 : JointStep p4 p4 p4 p4 s5 s6 :=
    JointStep.workerSubmitTyped (by decide) rfl (by rw [WorkerAnswerReplay.step_submit p4 _ 0 (by decide)]; rfl)
  let s7 : JointState := { s6 with
    req := ⟨2, 3, 1, false, 0⟩, deliv := ⟨3, true, 3, 1⟩,
    typedSlot := ⟨0, 0, false, false, false, false, 0⟩, typedExpRev := 0,
    typedReceiptRev := 2, noteKind := .typed }
  have e7 : JointStep p4 p4 p4 p4 s6 s7 :=
    JointStep.workerSendTypedOk ⟨rfl, rfl⟩ (wg1 := { wgZero with send := 0 })
      (by rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 0 (by decide) false]; rfl) rfl
      (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s6, s5, s4, s3, s2, s1, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_recordTyped]; rfl)
      (by rw [WorkerAnswerReplay.step_sendOk p4 _ (by decide)]; rfl)
  let s8 : JointState := { s7 with resultSlot := ⟨1, 1, false, false, false, false, 0⟩, resultExpRev := 3 }
  have e8 : JointStep p4 p4 p4 p4 s7 s8 :=
    JointStep.workerSubmitAck (by decide) rfl (by rw [WorkerAnswerReplay.step_submit p4 _ 1 (by decide)]; rfl)
  let s9 : JointState := { s8 with
    req := ⟨2, 4, 1, false, 0⟩, deliv := ⟨4, true, 0, 1⟩,
    resultSlot := ⟨0, 1, false, false, false, false, 1⟩, resultExpRev := 0,
    resultReceiptRev := 3, noteKind := .acked }
  have e9 : JointStep p4 p4 p4 p4 s8 s9 :=
    JointStep.workerSendAckOk ⟨rfl, rfl⟩ (wg1 := { wgZero with send := 0 })
      (by rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 1 (by decide) false]; rfl) rfl
      (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s8, s7, s6, s5, s4, s3, s2, s1, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_recordAck]; rfl)
      (by rw [WorkerAnswerReplay.step_sendOk p4 _ (by decide)]; rfl)
  -- Worker restarts: in-memory slots reset, server req stays at rev=4 acked
  let s10 : JointState := { s9 with
    deliv := ⟨4, true, 0, 1⟩,
    typedSlot := ⟨0, 0, false, false, false, false, 0⟩, typedExpRev := 0,
    resultSlot := ⟨0, 1, false, false, false, false, 1⟩, resultExpRev := 0,
    rejSlot := ⟨0, 0, false, false, false, false, 0⟩, rejExpRev := 0,
    tableRebuilt := false }
  have e10 : JointStep p4 p4 p4 p4 s9 s10 :=
    JointStep.workerRestart
      (by rw [WorkerDelivery.step_workerRestart])
      (by rw [WorkerAnswerReplay.step_workerRestart])
      (by rw [WorkerAnswerReplay.step_workerRestart])
      (by rw [WorkerAnswerReplay.step_workerRestart]; rfl)
  -- Restarted worker rebuilds BOTH typedSlot (expRev=2) and resultSlot (expRev=3) simultaneously!
  let s11 : JointState := { s10 with
    typedSlot := ⟨1, 0, true, false, false, true, 0⟩, typedExpRev := 2,
    resultSlot := ⟨1, 1, true, false, false, true, 1⟩, resultExpRev := 3,
    tableRebuilt := true }
  have e11 : JointStep p4 p4 p4 p4 s10 s11 :=
    JointStep.workerRebuildAckedRevGe3 rfl ⟨rfl, rfl, by decide⟩
      (wg1 := { wgZero with rebuild := 3 })
      (by rw [WorkerGuards.rebuildClassify_spec p4 wgZero true true 2 (by decide) 0 (by decide) 1 (by decide)]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_rebuild]; rfl)
      (by rw [WorkerAnswerReplay.step_rebuild]; rfl)
  -- Slot 1 (typed) hits server idempotency receipt at expRev=2 -> settles without mutating req
  let s12 : JointState := { s11 with
    typedSlot := ⟨0, 0, false, false, false, true, 0⟩, typedExpRev := 0 }
  have e12 : JointStep p4 p4 p4 p4 s11 s12 :=
    JointStep.workerSendRebuiltReceiptHit .typed (by decide) ⟨rfl, rfl⟩ ⟨by decide, rfl⟩
      (wg1 := { wgZero with send := 0 })
      (by dsimp only [SlotKind.toNat]; rw [WorkerGuards.answerSendClassify_spec p4 wgZero true 0 (by decide) true 0 (by decide) true]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_sendOk p4 _ (by decide)]; rfl)
  -- Slot 2 (result) misses receipt -> hits real ServerRequest fence (expRev=3 < 4 => none!) -> settleDrop
  let s13 : JointState := { s12 with
    resultSlot := ⟨0, 1, false, false, false, true, 1⟩, resultExpRev := 0 }
  have hFence := serverRequest_refuses_older_expected_rev p4 s12.req true 1 2 3 0 false true (by decide) (by decide)
  have hFenceSame := (serverRequest_refuses_older_expected_rev p4 s12.req true 1 2 3 0 true true (by decide) (by decide)).2
  have e13 : JointStep p4 p4 p4 p4 s12 s13 :=
    JointStep.workerSendRebuiltServerRefused .result 2 (by decide) ⟨rfl, rfl⟩
      hFence.1 hFenceSame
      (wg1 := { wgZero with refusal := 1 }) (wg2 := { wgZero with refusal := 1, send := 3 })
      (by rw [WorkerGuards.answerRefusalClassify_spec p4 wgZero true false 0 (by decide)]; rfl) rfl
      (by dsimp only [SlotKind.toNat]; rw [WorkerGuards.answerSendClassify_spec p4 _ false 1 (by decide) true 1 (by decide) true]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_settleDrop]; rfl)
  exact ⟨s13,
    .cons e1 (.cons e2 (.cons e3 (.cons e4 (.cons e5 (.cons e6 (.cons e7 (.cons e8
      (.cons e9 (.cons e10 (.cons e11 (.cons e12 (.cons e13 (.nil _))))))))))))),
    rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

/-- Witness 2: crash before `markDelivered` leaves `reservedUntyped`, resumes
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
  let s3 : JointState := { s2 with req := ⟨2, 2, 1, false, 0⟩, deliv := ⟨1, false, 1, 0⟩, noteKind := .reserved }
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
  let s5 : JointState := { s4 with deliv := ⟨1, false, 1, 0⟩ }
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

/-- Witness 3: legacy reservation is isolated (`deliv.srv = 2`, `typedCount = 0`). -/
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

/-- Witness 4: holder answers `done` while a fallback is pending -> fallback
drops without overwriting the holder's terminal answer. -/
theorem witness_holder_done_drops_fallback :
    ∃ t, Path (JointStep p4 p4 p4 p4) initJoint t ∧
      t.req.st = 3 ∧ t.noteKind = .holderNote ∧ t.resultSlot.attempt = 0 := by
  let s1 : JointState := { initJoint with claim := ⟨true, 2, 1, true⟩ }
  have e1 : JointStep p4 p4 p4 p4 initJoint s1 :=
    JointStep.claimTask rfl (by rw [ServerClaim.step_claim p4 _ true]; rfl)
  let s2 : JointState := { s1 with req := ⟨1, 1, 1, false, 0⟩, noteKind := .none }
  have e2 : JointStep p4 p4 p4 p4 s1 s2 :=
    JointStep.createRequest false 0 (by rw [ServerClaim.step_standing]; rfl) (by rw [ServerRequest.step_create]; rfl)
  let s3 : JointState := { s2 with req := ⟨2, 2, 1, false, 0⟩, deliv := ⟨1, false, 1, 0⟩, noteKind := .reserved }
  have e3 : JointStep p4 p4 p4 p4 s2 s3 :=
    JointStep.workerReserve (wg1 := { wgZero with candidate := 1 })
      (by rw [WorkerGuards.candidateFilter_spec p4 wgZero 0 (by decide)]; rfl) rfl
      (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s2, s1, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by rw [WorkerDelivery.step_reserve]; rfl)
  let s4 : JointState := { s3 with deliv := ⟨1, true, 2, 0⟩ }
  have e4 : JointStep p4 p4 p4 p4 s3 s4 :=
    JointStep.workerMarkDelivered (by decide) (by rw [WorkerDelivery.step_markDelivered]; rfl)
  let s5 : JointState := { s4 with deliv := ⟨1, true, 3, 1⟩ }
  have e5 : JointStep p4 p4 p4 p4 s4 s5 :=
    JointStep.workerTypePrompt true (by decide) (by rw [WorkerDelivery.step_typePrompt p4 _ true]; rfl)
  let s6 : JointState := { s5 with resultSlot := ⟨1, 1, false, false, false, false, 0⟩, resultExpRev := 2 }
  have e6 : JointStep p4 p4 p4 p4 s5 s6 :=
    JointStep.workerSubmitAck (by decide) rfl (by rw [WorkerAnswerReplay.step_submit p4 _ 1 (by decide)]; rfl)
  let s7 : JointState := { s6 with resultSlot := ⟨2, 1, false, false, false, false, 0⟩ }
  have e7 : JointStep p4 p4 p4 p4 s6 s7 :=
    JointStep.workerAckRevConflictFallback (by decide)
      (wg1 := { wgZero with refusal := 1 }) (wg2 := { wgZero with refusal := 1, send := 1 })
      (by rw [WorkerGuards.answerRefusalClassify_spec p4 wgZero true false 0 (by decide)]; rfl) rfl
      (by rw [WorkerGuards.answerSendClassify_spec p4 _ false 1 (by decide) true 1 (by decide) false]; rfl) rfl
      (by rw [WorkerAnswerReplay.step_sendRevConflict]; rfl)
  let s8 : JointState := { s7 with
    req := ⟨3, 3, 1, false, 0⟩, deliv := ⟨6, true, 0, 1⟩,
    typedSlot := { s7.typedSlot with srv := 3 },
    resultSlot := { s7.resultSlot with srv := 3 },
    rejSlot := { s7.rejSlot with srv := 3 },
    noteKind := .holderNote }
  have e8 : JointStep p4 p4 p4 p4 s7 s8 :=
    JointStep.holderAnswerTerminal 3 (.inl rfl)
      (by rw [ServerClaim.step_write]; rfl)
      (by dsimp only [s7, s6, s5, s4, s3, s2, s1, initJoint]; rw [ServerRequest.step_answer]; simp [p4, ServerRequest.AnsChecks, ServerRequest.SameAns])
      (by
        dsimp only [s7, s6, s5, s4, s3, s2, s1, initJoint]
        split
        · rw [WorkerDelivery.step_holderFinish]; rfl
        · rename_i h; exact absurd ⟨by decide, by decide⟩ h)
      (by
        dsimp only [s7, s6, s5, s4, s3, s2, s1, initJoint, initWar]; unfold holderDoneRel
        split
        · rw [WorkerAnswerReplay.step_holderDone]; rfl
        · rename_i h; exact absurd (by decide) h)
      (by
        dsimp only [s7, s6, s5, s4, s3, s2, s1, initJoint, initWar]; unfold holderDoneRel
        split
        · rw [WorkerAnswerReplay.step_holderDone]; rfl
        · rename_i h; exact absurd (by decide) h)
      (by
        dsimp only [s7, s6, s5, s4, s3, s2, s1, initJoint, initWar]; unfold holderDoneRel
        split
        · rw [WorkerAnswerReplay.step_holderDone]; rfl
        · rename_i h; exact absurd (by decide) h)
  let s9 : JointState := { s8 with resultSlot := { s8.resultSlot with attempt := 0, fbUsed := false }, resultExpRev := 0 }
  have e9 : JointStep p4 p4 p4 p4 s8 s9 :=
    JointStep.workerFallbackResolve (by decide) (by rw [WorkerAnswerReplay.step_fallbackResolve]; rfl)
  exact ⟨s9, .cons e1 (.cons e2 (.cons e3 (.cons e4 (.cons e5 (.cons e6 (.cons e7 (.cons e8 (.cons e9 (.nil _))))))))),
    rfl, rfl, rfl⟩

/-- Negative control 1: typing without persisting `delivered` first is refused
by `WorkerDelivery` (`neg_typePrompt_without_mark_refused`). -/
theorem neg_type_before_mark_allows_duplicate_typing :
    step WD p4 (WorkerDelivery.enc ⟨1, false, 1, 0⟩) ⟨"typePrompt", [boolV true]⟩ = none :=
  WorkerDelivery.neg_typePrompt_without_mark_refused p4 ⟨1, false, 1, 0⟩ rfl true

/-- Negative control 2: attempting fallback on a rebuilt attempt is refused by
both `WorkerAnswerReplay` (`sendRevConflict = none`) and `WorkerGuards`
(`answerSendClassify = dropRefused`), AND `ServerRequest` itself refuses the
older `ExpectedRevision = 2` against `rev = 3`. -/
theorem neg_rebuilt_fallback_would_mutate_server :
    step WAR p4 (WorkerAnswerReplay.enc ⟨1, 1, true, false, false, true, 1⟩) ⟨"sendRevConflict", []⟩ = none ∧
    step SR p4 (ServerRequest.enc ⟨2, 3, 1, false, 0⟩)
      ⟨"answer", [boolV true, natV 1, enumV 2, natV 2, boolV false, boolV true, natV 0]⟩ = none :=
  ⟨WorkerAnswerReplay.neg_rebuilt_fallback_refused p4 _ rfl,
   (serverRequest_refuses_older_expected_rev p4 ⟨2, 3, 1, false, 0⟩ true 1 2 2 0 false true (by decide) (by decide)).1⟩

def audited : List Lean.Name := [
  ``serverRequest_refuses_older_expected_rev,
  ``reachable_joint_inv,
  ``at_most_once_typing,
  ``crash_after_mark_never_retypes,
  ``crash_before_mark_safely_resumes,
  ``legacy_reservation_never_typed,
  ``rebuilt_never_mutates_server_request,
  ``fallback_preserves_holder_answer,
  ``every_reachable_request_converges,
  ``witness_multi_slot_acked_restart_rebuild_zero_mutation,
  ``witness_pre_mark_crash_resume_and_deliver,
  ``witness_legacy_reservation_isolated,
  ``witness_holder_done_drops_fallback,
  ``neg_type_before_mark_allows_duplicate_typing,
  ``neg_rebuilt_fallback_would_mutate_server
]

end KanderFormal.Proofs.WorkerRequestProgress
