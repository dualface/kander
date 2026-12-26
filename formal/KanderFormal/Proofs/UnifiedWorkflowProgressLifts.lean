import KanderFormal.Proofs.UnifiedWorkflowOrderAlignment
namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal

def LocalOrderStep (cfg : UnifiedConfig) (a b : StartOrderWorkerProgress.JointState) : Prop :=
  StartOrderWorkerProgress.JointStep cfg.startOrderParams cfg.startOrderAuth a b ∧ OrderFrame a b ∧
  (a.ord.st = 0 → b.ord.st ≠ 1)

theorem outcomes_no_todo {mt : TaskBoard.BoardState} {gs : List TaskBoard.Goal}
    (done : TaskBoard.outcomes mt = some gs) {m : TaskBoard.MemberSlot} (hm : m ∈ mt.members) :
    m.card.col ≠ 1 := by
  unfold TaskBoard.outcomes at done
  split at done
  · rename_i hall
    have h := List.all_eq_true.mp hall m hm
    cases hg : m.goal <;> rw [hg] at h <;> simp at h <;> omega
  · cases done

theorem lift_startOrder_path {cfg : UnifiedConfig} {u : UnifiedState} {so' : StartOrderWorkerProgress.JointState}
    (ready : WritesReady u.control) (done : ∃ gs, TaskBoard.outcomes u.board = some gs)
    (p : StartOrderWorkerProgress.Path
      (LocalOrderStep cfg) u.startOrder so') :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with startOrder := so' } := by
  generalize hS : u.startOrder = so0 at p
  induction p generalizing u with
  | nil =>
    cases u; simp only at hS; subst hS; exact .nil _
  | @cons a b c h rest ih =>
    subst hS
    obtain ⟨gs, hgs⟩ := done
    have hNoop : maybeBumpOrderSeq u.control u.control.orderTask u.startOrder b = u.control :=
      maybeBumpOrderSeq_noop u.control u.control.orderTask h.2.2
    have h1 : UnifiedStep cfg u { u with startOrder := b } := by
      have hs := UnifiedStep.stepStartOrder (cfg := cfg) (u := u) (so' := b) h.1 (.terminal ⟨gs, hgs⟩) h.2.1
        (fun h0 h1 => (h.2.2 h0 h1).elim)
        (fun _ ⟨_, m, hm, _, hcol⟩ => outcomes_no_todo hgs hm hcol) ready
      rwa [hNoop] at hs
    have h2 := ih (u := { u with startOrder := b }) ready ⟨gs, hgs⟩ rfl
    simpa using WorkflowProgress.Path.cons h1 h2

theorem request_stays_created {cl rq wd wr s t}
    (h : WorkerRequestProgress.JointStep cl rq wd wr s t) (created : s.req.st ≠ 0) :
    t.req.st ≠ 0 := by
  cases h with
  | createRequest _ _ _ a | createNote _ _ a =>
    rw [ServerRequest.step_create] at a
    split at a
    · rename_i facts; exact (created facts.2.2.2.1).elim
    · cases a
  | seedLegacyReservation _ a _ _ _ | workerReserve _ _ _ a _
  | workerSendTypedOk _ _ _ _ a _ _ | workerSendTypedLostReply _ _ a
  | workerSendAckOk _ _ _ _ a _ _ | workerSendAckLostReply _ _ a
  | legacyWorkerCommitTyped _ a _ | legacyWorkerCommitAcked _ a _
  | holderAnswerTerminal _ _ _ a _ _ _ _ =>
    rw [ServerRequest.step_answer] at a
    split at a
    · rename_i facts
      have eq := ServerRequest.enc_inj (Option.some.inj a)
      rw [← eq]
      dsimp only
      rcases facts.2.2.2.2.2.1.1 with h|h|h <;> omega
    · cases a
  | handoffSupersede _ a _ _ _ _ =>
    rw [ServerRequest.step_supersede] at a
    split at a
    · rw [← ServerRequest.enc_inj (Option.some.inj a)]; change 5 ≠ 0; decide
    · cases a
  | serverEvictReceipt k | workerClockAdvanceRetention k
  | workerSendRebuiltReceiptHit k | workerReplayReceiptHit k | workerSendRebuiltServerRefused k
  | workerDropOnTerminalServerRefusal k | workerAbandonExpired k | workerForgetOnClaimEnded k =>
    cases k <;> exact created
  | _ => exact created

theorem lift_workerReq_path {cfg : UnifiedConfig} {u : UnifiedState} {wr' : WorkerRequestProgress.JointState}
    (ready : WritesReady u.control) (done : ∃ gs, TaskBoard.outcomes u.board = some gs)
    (empty : u.workerReq.req.st = 0 → wr' = u.workerReq)
    (p : WorkerRequestProgress.Path
      (WorkerRequestProgress.DrainStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP) u.workerReq wr') :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with workerReq := wr' } := by
  by_cases created : u.workerReq.req.st = 0
  · rw [empty created]; exact .nil _
  clear empty
  generalize hW : u.workerReq = wr0 at p
  induction p generalizing u with
  | nil =>
    cases u; simp only at hW; subst hW; exact .nil _
  | @cons a b c h rest ih =>
    subst hW
    have h1 : UnifiedStep cfg u { u with workerReq := b } := .stepWorkerRequest h.1 (.localStep (.terminal done) (.inl created) h.2) ready
    have h2 := ih (u := { u with workerReq := b }) ready done (request_stays_created h.1 created) rfl
    simpa using WorkflowProgress.Path.cons h1 h2

end KanderFormal.Proofs.UnifiedWorkflow
