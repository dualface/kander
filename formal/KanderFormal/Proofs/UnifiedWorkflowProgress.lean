import KanderFormal.Proofs.UnifiedWorkflow
import KanderFormal.Proofs.TargetRewriteProgress

namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal ProofKit TaskBoard
open WorkflowProgress (Path)
open TargetRewriteProgress

private theorem review_single {a b : WorkflowProgress.Board}
    (path : Path (WorkflowProgress.Step false) a b) :
    WorkflowProgress.goals a = WorkflowProgress.goals b := by
  induction path with
  | nil => rfl
  | cons e _ ih => exact (WorkflowProgress.step_preserves_intent e).trans ih

private theorem lift_review {cfg : UnifiedConfig} {u : UnifiedState}
    (ready : WritesReady u.control) {a b}
    (path : Path (WorkflowProgress.Step false) a b)
    (single : WorkflowProgress.goals a = [.deliver]) :
    Path (UnifiedStep cfg) {u with reviewFlow := a} {u with reviewFlow := b} := by
  induction path with
  | nil => exact .nil _
  | cons e _ ih =>
    exact .cons (.review e single ready) (ih ((WorkflowProgress.step_preserves_intent e).symm.trans single))

theorem review_from_any_cut {cfg : UnifiedConfig} {u : UnifiedState}
    (inv : UnifiedInv cfg u) (ready : WritesReady u.control) :
    ∃ f, Path (UnifiedStep cfg) u {u with reviewFlow := f} ∧
      WorkflowProgress.outcomes f = some [.deliver] := by
  obtain ⟨f,path,done⟩ := (WorkflowProgress.terminal_path_iff _ inv.reviewReach).mpr (fun _ => by unfold WorkflowProgress.fits; decide)
  exact ⟨f, lift_review ready path (review_single inv.reviewReach).symm, done⟩

def DeliveryAuthority (s : ServerIntegration.It) : Prop :=
  s.pu = 0 ∨ s.pu = 3 ∧ s.au = 1

private theorem authority_step {tc : ExternalTCB Nat} {b stable a z}
    (e : JointStep tc b stable a z) (bound : DeliveryAuthority a.srv) : DeliveryAuthority z.srv := by
  cases e with
  | serverCommitClaim _ _ h =>
    unpack_step ServerIntegration.step_claim using ServerIntegration.enc_inj at h
    exact .inr ⟨rfl,rfl⟩
  | sendPushingOk _ _ _ _ _ h =>
    unpack_step ServerIntegration.step_pushing using ServerIntegration.enc_inj at h
    exact bound
  | sendConfirmOk _ _ _ h | confirmCommittedResponseLost _ _ _ _ h =>
    unpack_step ServerIntegration.step_confirm using ServerIntegration.enc_inj at h
    exact bound
  | sendReleaseOk _ _ _ h | releaseCommittedResponseLost _ h =>
    unpack_step ServerIntegration.step_release using ServerIntegration.enc_inj at h
    exact bound
  | serverExpire h =>
    unpack_step ServerIntegration.step_expire using ServerIntegration.enc_inj at h
    exact bound
  | _ => exact bound

theorem delivery_authority {tc : ExternalTCB Nat} {b a z}
    (path : JointPath tc b a z) (bound : DeliveryAuthority a.srv) : DeliveryAuthority z.srv := by
  induction path with
  | nil => exact bound
  | cons e _ ih => exact ih (authority_step e bound)

theorem lift_target {cfg : UnifiedConfig} {u : UnifiedState}
    (ready : WritesReady u.control) {a z}
    (path : JointPath cfg.targetRewriteTCB cfg.targetRewriteBounds a z) :
    Path (UnifiedStep cfg) {u with target := a} {u with target := z} := by
  induction path with
  | nil => exact .nil _
  | cons e _ ih => exact .cons (.integration _ e ready) ih

structure StableCut (cfg : UnifiedConfig) (w : World Nat) : Prop where
  prefixReach : ∃ t budget, JointPath cfg.targetRewriteTCB cfg.targetRewriteBounds
    (initialWorld w.reviewed t budget) w
  merge : ∀ t, ∃ m, cfg.targetRewriteTCB.mergeCommit t w.reviewed = some m
  attempts : w.client.op = 0 ∧ w.srv.ph ≠ 3 → w.client.attempts + 1 ≤ cfg.targetRewriteBounds.maxAttempts
  generation : w.client.op = 0 ∧ w.srv.ph ≠ 3 → w.srv.gen + 2 ≤ cfg.targetRewriteBounds.maxGen
  revision : w.client.op = 0 ∧ w.srv.ph ≠ 3 → w.srv.rev + 5 ≤ cfg.targetRewriteBounds.maxRev
  calls : w.client.op = 0 ∧ w.srv.ph ≠ 3 →
    w.pushingSlot.callId + 1 ≤ cfg.targetRewriteBounds.maxCalls ∧
    w.confirmSlot.callId + 1 ≤ cfg.targetRewriteBounds.maxCalls ∧
    w.releaseSlot.callId + 1 ≤ cfg.targetRewriteBounds.maxCalls

structure Confirmed (cfg : UnifiedConfig) (w : World Nat) : Prop where
  holder : w.srv.au = 1
  current : w.srv.gen ≠ 0
  receipt : step ServerIntegration.M (fun _ => 0) (ServerIntegration.enc w.srv)
    ⟨"completion",[true,false,false,false,true,true].map boolV⟩ = some (ServerIntegration.enc w.srv)
  contains : ∃ t mode, w.confirmedTarget = some t ∧ w.confirmedMode = some mode ∧
    ValidConfirmedContainment cfg.targetRewriteTCB w.reviewed t mode ∧
    cfg.targetRewriteTCB.Anc t w.targetHead
  cleanup : w.stagedPrepRef = none ∧ w.pinnedRef = none ∧ w.carriedRef = none ∧ w.client.mergeRef = 0

theorem target_from_any_cut {cfg : UnifiedConfig} {u : UnifiedState}
    (ready : WritesReady u.control) (cut : StableCut cfg u.target) (sameProcess : Bool) :
    ∃ w, Path (UnifiedStep cfg) u {u with target := w} ∧ Confirmed cfg w ∧
      cfg.targetRewriteTCB.Anc u.target.targetHead w.targetHead := by
  obtain ⟨t,budget,p⟩ := cut.prefixReach
  obtain ⟨w, stable, ph, _, s, pin, car, ref, contains, _, mono⟩ :=
    target_rewrite_progress_from_any_cut _ _ _ _ _ sameProcess p cut.merge
      cut.attempts cut.generation cut.revision cut.calls
  have path := p.append stable.toJointPath
  have inv := (jointPath_preserves_inv (initialWorld_inv _ _ _ _ _) path).1
  have props := inv.siInv.2 _ rfl
  have released := props.releasedPhase.mpr (.inl ph)
  have st : w.srv.st ≠ 0 := by omega
  have gen : w.srv.gen ≠ 0 := fun eq => st (props.noneGen.mpr eq)
  obtain ⟨purpose,auth⟩ := (delivery_authority path (.inl rfl)).resolve_left (props.purposeSet st)
  refine ⟨w, lift_target ready stable.toJointPath, ⟨auth, gen, ?_, ?_, s, pin, car, ref⟩, mono⟩
  · simp only [List.map_cons, List.map_nil]
    rw [ServerIntegration.step_completion, ite_eq_left (.inr ⟨ph,released,purpose,props.integratedObs ph,rfl,rfl,rfl⟩)]
  · have same : w.reviewed = u.target.reviewed := jointPath_preserves_reviewed stable.toJointPath
    rw [same]
    exact contains

structure ReviewDelivery (u : UnifiedState) (m : MemberSlot) : Prop where
  only : u.board.members = [m]
  focus : m.taskID = u.anchor.taskID
  goal : m.goal = .deliver
  col : m.card.col = 3
  frozen : m.card.frozen = true
  active : m.claim.st = 2
  live : m.claim.live = true
  generation : m.claim.gen = 1
  delivered : m.delivery.rgen = m.claim.gen
  version : m.delivery.rrev = m.cardRev ∨ m.delivery.rrev + 1 = m.cardRev
  settled : ¬OpenBinding (taskOrder u.control u.startOrder m.taskID)
  absent : u.issueSys = none

private def finishDelivery {cfg : UnifiedConfig} {u : UnifiedState} {m : MemberSlot}
    (ok : ReviewDelivery u m) (bounds : BoardInv u.board)
    (recorded : ∃ card, u.ledger.cards (memberKey m) = some card ∧ card.recorded = true)
    (closed : WorkflowProgress.outcomes u.reviewFlow = some [.deliver])
    (confirmed : Confirmed cfg u.target) : Completion u where
  i := 0
  m := m
  selected := by simp [ok.only]
  focus := ok.focus
  goal := ok.goal
  col := ok.col
  standing := ok.live
  delivery := ok.delivered
  version := ok.version
  recorded := recorded
  target := confirmed.holder.trans ok.generation.symm
  current := confirmed.current
  closed := closed
  receipt := confirmed.receipt
  release := by
    have inv := bounds.membersValid m (by simp [ok.only])
    have held := inv.heldSync
    simp [ok.col] at held
    rw [ServerClaim.step_leave]
    simp [ServerClaim.Holder, held, ok.active, TaskBoard.Bounds.claimParams, inv.claimGenBound]
  move := by
    rw [CardLifecycle.step_move]
    simp [CardLifecycle.Table, ok.col, ok.frozen, CardLifecycle.excludedAfter, CardLifecycle.enc]

theorem single_task_progress {cfg : UnifiedConfig} {u : UnifiedState} {m : MemberSlot}
    (inv : UnifiedInv cfg u) (aligned : Aligned u) (ready : WritesReady u.control)
    (ok : ReviewDelivery u m) (cut : StableCut cfg u.target) (sameProcess : Bool)
    (recorded : ∃ card, u.ledger.cards (memberKey m) = some card ∧ card.recorded = true) :
    ∃ v, Path (UnifiedStep cfg) u v ∧ TaskBoard.outcomes v.board = some [.deliver] ∧
      Confirmed cfg v.target ∧ cfg.targetRewriteTCB.Anc u.target.targetHead v.target.targetHead ∧
      UnifiedInv cfg v ∧ Aligned v := by
  obtain ⟨f,review,closed⟩ := review_from_any_cut inv ready
  let a := {u with reviewFlow := f}
  obtain ⟨w,path,confirmed,mono⟩ := target_from_any_cut (u := a) ready cut sameProcess
  let b := {a with target := w}
  have ok' : ReviewDelivery b m := {ok with}
  let x : Completion b := finishDelivery ok' inv.boardInv recorded closed confirmed
  let v := {b with board := x.board}
  have toEnd : Path (UnifiedStep cfg) u v := (review.append path).append
    (.cons (.complete x ready ok.settled ok.absent) (.nil _))
  refine ⟨v, toEnd, ?_, confirmed, mono, unified_safety_invariants toEnd inv aligned⟩
  change TaskBoard.outcomes {u.board with members := setSlot u.board.members 0 x.done} = _
  have goal : x.done.goal = .deliver := ok.goal
  simp [TaskBoard.outcomes, TaskBoard.goals, ok.only, setSlot, Completion.done, show x.m = m from rfl, ok.goal]

theorem record_committed {l l' : ResidualLedgerModel.ProjectLedger} {key flag cats items}
    (write : ResidualLedgerModel.recordResidualsStep l key "" false flag cats = some (l', items)) :
    ∃ card, l'.cards key = some card ∧ card.recorded = true := by
  unfold ResidualLedgerModel.recordResidualsStep at write
  split at write
  · contradiction
  dsimp only at write
  repeat' first | contradiction | split at write
  cases write
  simp [ResidualLedgerModel.updateMap]

theorem residual_to_done {cfg : UnifiedConfig} {u : UnifiedState} {m : MemberSlot}
    (inv : UnifiedInv cfg u) (aligned : Aligned u) (ready : WritesReady u.control)
    (ok : ReviewDelivery u m) (cut : StableCut cfg u.target) (sameProcess : Bool)
    {l flag cats items}
    (write : ResidualLedgerModel.recordResidualsStep u.ledger (memberKey m) "" false flag cats =
      some (l, items)) :
    ∃ v, Path (UnifiedStep cfg) u v ∧ TaskBoard.outcomes v.board = some [.deliver] ∧
      Confirmed cfg v.target ∧ cfg.targetRewriteTCB.Anc u.target.targetHead v.target.targetHead ∧
      UnifiedInv cfg v ∧ Aligned v := by
  have mem : m ∈ u.board.members := by simp [ok.only]
  let a := {u with ledger := l}
  have posted : UnifiedStep cfg u a := .residual
    (.record m mem m.claim.gen m.claim.gen (.inr ok.col) (by
      rw [ServerClaim.step_write]
      simp [ServerClaim.Holder, ok.active, TaskBoard.Bounds.claimParams,
        (inv.boardInv.membersValid _ mem).claimGenBound]) flag cats write) ready
  obtain ⟨v,p,rest⟩ := single_task_progress (unified_step_preserves_inv posted inv)
    (orders_aligned_step posted aligned) ready (m := m) {ok with} cut sameProcess (record_committed write)
  exact ⟨v,.cons posted p,rest⟩

end KanderFormal.Proofs.UnifiedWorkflow
