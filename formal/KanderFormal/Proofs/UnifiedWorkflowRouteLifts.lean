import KanderFormal.Proofs.UnifiedWorkflowProdModel

/-! Exhaustive route selection for the client/server joint protocols. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow

theorem named_order_route_lift {p auth} (u : UnifiedState) (id : Nat) {t}
    (h : StartOrderWorkerProgress.JointStep p auth (taskOrder u.control u.startOrder id) t) :
    ∃ e, e ≠ ProdWriteEntry.postTaskRenew ∧ entryAllows e u
      { u with control := putOrder u.control id t, startOrder := putFocus u.control u.startOrder id t } := by
  have frame : ∀ {action : StartOrderWorkerProgress.JointState → StartOrderWorkerProgress.JointState → Prop}
      {next}, action (taskOrder u.control u.startOrder id) next →
      OnlyStartOrder action u { u with control := putOrder u.control id next, startOrder := putFocus u.control u.startOrder id next } :=
    fun h => ⟨id, _, h, rfl⟩
  cases h with
  | createOrder _ h _ => exact ⟨.postStartOrders, by decide, .inl (frame ⟨rfl, p, h⟩)⟩
  | workerAcceptAndQueue _ _ h _ _ _ => exact ⟨.postStartOrderAccept, by decide, frame ⟨rfl, p, h⟩⟩
  | workerSettleReportFail a b _ _ h _ _ => exact ⟨.postStartOrderFail, by decide, frame ⟨a, b, rfl, p, h⟩⟩
  | cancelOrder h => exact ⟨.postStartOrderCancel, by decide, frame ⟨rfl, p, h⟩⟩
  | sweepExpire a h => exact ⟨.loopStartOrderSweeper, by decide, frame ⟨rfl, .inl ⟨a, p, h⟩⟩⟩
  | sweepHostLost a h => exact ⟨.loopStartOrderSweeper, by decide, frame ⟨rfl, .inr ⟨a, p, h⟩⟩⟩
  | childClaimBindOnServer _ _ _ _ _ h =>
    exact ⟨.loopWorkerHostAgent, by decide, .inl (frame (.inr (.inl ⟨p, h⟩)))⟩
  | childConfirmOnServer _ _ _ _ h =>
    exact ⟨.loopWorkerHostAgent, by decide, .inl (frame (.inr (.inr (.inl ⟨p, h⟩))))⟩
  | childRollbackUnlaunched _ _ _ _ _ h =>
    exact ⟨.loopWorkerHostAgent, by decide, .inl (frame (.inr (.inr (.inr (.inl ⟨p, h⟩)))))⟩
  | preemptByOtherClaim _ h =>
    exact ⟨.loopWorkerHostAgent, by decide, .inl (frame (.inr (.inr (.inr (.inr (.inl ⟨rfl, p, h⟩))))))⟩
  | supersedeByRelease _ _ _ h | supersedeByLeave _ h | supersedeByTakeover _ _ h
  | supersedeByAudit _ _ _ _ h =>
    refine ⟨.loopWorkerHostAgent, by decide, .inl (frame (?_))⟩
    split at h
    · exact .inr (.inr (.inr (.inr (.inr ⟨p, h⟩))))
    · exact .inl h
  | _ => exact ⟨.loopWorkerHostAgent, by decide, .inl (frame (.inl rfl))⟩

theorem order_route_lift {p auth} (u : UnifiedState) {t}
    (h : StartOrderWorkerProgress.JointStep p auth u.startOrder t) :
    ∃ e, e ≠ ProdWriteEntry.postTaskRenew ∧ entryAllows e u { u with startOrder := t } := by
  simpa [putOrder, putFocus] using named_order_route_lift (p := p) (auth := auth)
    u u.control.orderTask (t := t) (by simpa [taskOrder] using h)

theorem named_request_route_lift {cl rq wd wr} (u : UnifiedState) (id : RequestKey) {t}
    (h : WorkerRequestProgress.JointStep cl rq wd wr (requestAt u.control u.workerReq id) t)
    (bound : RequestBinding u id.1 (requestAt u.control u.workerReq id) t) :
    ∃ e, e ≠ ProdWriteEntry.postTaskRenew ∧ entryAllows e u (writeRequest u id t) := by
  have frame : ∀ {action : WorkerRequestProgress.JointState → WorkerRequestProgress.JointState → Prop}
      {next}, action (requestAt u.control u.workerReq id) next →
      OnlyWorkerReq action u (writeRequest u id next) := fun h => ⟨id, _, h, rfl⟩
  cases h with
  | createNote _ _ h | createRequest _ _ _ h =>
    rw [ServerRequest.step_create] at h
    split at h
    · rename_i facts
      have eq := ServerRequest.enc_inj (Option.some.inj h)
      have empty := facts.2.2.2.1
      cases bound with
      | independent created => exact (created empty).elim
      | localStep _ old =>
        have zero := old.resolve_left (fun ne => ne empty)
        dsimp only at zero
        rw [← eq] at zero
        cases zero
    · cases h
  | seedLegacyReservation _ h _ _ _ | workerReserve _ _ _ h _
  | workerSendTypedOk _ _ _ _ h _ _ | workerSendTypedLostReply _ _ h
  | workerSendAckOk _ _ _ _ h _ _ | workerSendAckLostReply _ _ h
  | workerSendRejectionOk _ _ h _ _ _ _ | workerSendRejectionLostReply _ _ h _ _
  | legacyWorkerCommitTyped _ h _ | legacyWorkerCommitAcked _ h _
  | holderAnswerTerminal _ _ _ h _ _ _ _ =>
    exact ⟨.postTaskRequestAnswer, by decide, frame ⟨rfl, _, _, rq, h⟩⟩
  | handoffSupersede _ h _ _ _ _ => exact ⟨.loopWorkerServe, by decide, .inl (frame (.inr ⟨rq, h⟩))⟩
  | serverEvictReceipt k | workerClockAdvanceRetention k
  | workerSendRebuiltReceiptHit k | workerReplayReceiptHit k | workerSendRebuiltServerRefused k
  | workerDropOnTerminalServerRefusal k | workerAbandonExpired k | workerForgetOnClaimEnded k =>
    cases k <;> exact ⟨.loopWorkerServe, by decide, .inl (frame (.inl rfl))⟩
  | _ => exact ⟨.loopWorkerServe, by decide, .inl (frame (.inl rfl))⟩

theorem request_route_lift {cl rq wd wr} (u : UnifiedState) {t}
    (h : WorkerRequestProgress.JointStep cl rq wd wr u.workerReq t)
    (bound : RequestBinding u u.control.requestTask.1 u.workerReq t) :
    ∃ e, e ≠ ProdWriteEntry.postTaskRenew ∧ entryAllows e u { u with workerReq := t } := by
  simpa only [writeRequest, ↓reduceIte] using named_request_route_lift (cl := cl) (rq := rq)
    (wd := wd) (wr := wr) u u.control.requestTask (t := t) (by simpa [requestAt] using h) (by simpa [requestAt] using bound)

private theorem accepted_guard {g : Prop} [Decidable g] {x y : State}
    (h : (if g then some x else none) = some y) : g := by
  split at h
  · assumption
  · cases h

theorem publication_route_lift (u : UnifiedState) {t}
    (h : ReviewPublicationProgress.PubStep u.reviewPub t) :
    ∃ e, e ≠ ProdWriteEntry.postTaskRenew ∧ entryAllows e u { u with reviewPub := t } := by
  cases h with
  | concurrentChange id d h =>
    exact ⟨.postReviewsAction, by decide, .inr (.inr (.inr (.inr ⟨rfl, id, d, h, rfl⟩)))⟩
  | uploadRosterPart pub client part count owner fresh =>
    exact ⟨.postPublicationRosterParts, by decide, rfl, pub, client, part, count, owner, .inl ⟨fresh, rfl⟩⟩
  | repeatRosterPart pub client part old count owner h r =>
    exact ⟨.postPublicationRosterParts, by decide, rfl, pub, client, part, count, owner,
      .inr ⟨rfl, old, h, r⟩⟩
  | startInline mat _ _ _ hk | startPaged _ mat _ _ _ _ _ hk =>
    have h := hk 0
    rw [ReviewPublication.step_prepare] at h
    split at h
    · rename_i g
      exact ⟨.postPublications, by decide, .inl ⟨rfl, .inl ⟨g.1, mat, rfl⟩⟩⟩
    · cases h
  | prepareRetry mat _ h _ hk =>
    rw [ReviewPublication.step_prepareRetry] at hk
    split at hk
    · rename_i g
      exact ⟨.postPublications, by decide, .inl ⟨rfl, .inr ⟨by simp [h], g.1, rfl⟩⟩⟩
    · cases hk
  | confirmMember mat m _ _ _ _ _ h mem a recEq hk =>
    rw [ReviewPublication.step_confirm] at hk
    have g := accepted_guard hk
    have digest := of_decide_eq_true g.2.1
    obtain ⟨rev, gen⟩ := of_decide_eq_true g.2.2.1
    exact ⟨.postPublicationConfirm, by decide, rfl, g.1, mat, h, m, mem,
      by simp only [recEq, digest, rev, gen]⟩
  | commitPublish _ _ _ _ _ result _ _ hk =>
    rw [ReviewPublication.step_bindPrepared] at hk
    split at hk
    · rename_i g
      exact ⟨.postReviewsBatchAggregate, by decide, .inl (.inr (.inr ⟨rfl, .inl ⟨g.1, result, rfl⟩⟩))⟩
    · cases hk
  | replayPublish _ _ _ _ h =>
    rw [ReviewPublication.step_replayPublished] at h
    split at h
    · rename_i e
      exact ⟨.postReviewsBatchAggregate, by decide, .inl (.inr (.inr ⟨rfl, .inr ⟨e.1, rfl⟩⟩))⟩
    · cases h

end KanderFormal.Proofs.UnifiedWorkflowRefinement
