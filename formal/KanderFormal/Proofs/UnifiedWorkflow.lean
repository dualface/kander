import KanderFormal.Proofs.UnifiedWorkflowProgressOrders
import KanderFormal.Proofs.UnifiedWorkflowProgressRequests

namespace KanderFormal.Proofs.UnifiedWorkflow
open KanderFormal TaskBoard

theorem initForWork_ws_inv (p : Params) (body : String) (w : Nat)
    (ws : Option IssueProviderModel.WorkSetIdentity) :
    IssueProviderInvariant.SysInv p body (IssueProviderModel.initForWork w ws) where
  stBound := .inl rfl
  uncBound := Nat.zero_le _
  fhBound := Nat.zero_le _
  cleanNoUnc _ := ⟨rfl, rfl⟩
  uncPost h := by cases h
  pubFacts h := by rcases h with h | h <;> cases h
  verBound _ he := by cases he
  openDecisions _ := .inl (fun _ he _ => by cases he)
  closedDecisions h := by cases h
  existingNonMatch _ hc := by cases hc

structure UnifiedInv (cfg : UnifiedConfig) (u : UnifiedState) : Prop where
  boardInv : BoardInv u.board
  reviewPubInv : ReviewPubInv u.reviewPub
  targetInv : TargetRewriteProgress.JointInv cfg.targetRewriteTCB cfg.targetRewriteBounds u.target
  reviewReach : WorkflowProgress.Path (WorkflowProgress.Step false)
    (WorkflowProgress.initial [.deliver]) u.reviewFlow
  linkedInv : ∀ key, StartOrderWorkerProgress.JointInv cfg.startOrderParams (u.control.otherOrders key)
  startOrderInv : StartOrderWorkerProgress.JointInv cfg.startOrderParams u.startOrder
  finiteRequests : FiniteRequests u.control
  requestsValid : ∀ id, RequestPrefix cfg (u.control.otherRequests id)
  workerReqInv : WorkerRequestProgress.JointInv cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP u.workerReq
  controlInv : ControlPlaneInv cfg.control u.control
  issueValid : ∀ sys, u.issueSys = some sys →
    IssueProviderInvariant.SysInv cfg.issueParams cfg.issueBody sys

theorem unified_step_preserves_inv {cfg : UnifiedConfig} {u v : UnifiedState}
    (hStep : UnifiedStep cfg u v) (hInv : UnifiedInv cfg u) : UnifiedInv cfg v := by
  cases hStep with
  | preemptClaimOrder x _ _ =>
    have old : StartOrderWorkerProgress.JointInv cfg.startOrderParams
        (taskOrder u.control u.startOrder x.write.m.taskID) := by
      unfold taskOrder; split; exact hInv.startOrderInv; exact hInv.linkedInv _
    have stored := x.preserve_inv old
    have reach : Reachable HandoffContract.M cfg.control.handoff x.write.handoff := by
      have oldH := hInv.controlInv.handoffReach
      generalize hae : x.write.activeEdge = endEdge
      generalize he : x.write.handoff = endState
      have h := x.write.contract
      rw [hae, he] at h
      cases h with
      | standalone => exact oldH
      | first _ _ _ _ _ _ _ hs | head _ _ _ _ _ _ _ _ hs | successor _ _ _ _ _ _ hs => exact .step _ oldH hs
      | firstWithAuth _ _ _ _ _ gOk _ _ _ hs => exact .step _ (.step _ oldH gOk) hs
    refine { hInv with
      boardInv := x.preserve hInv.boardInv
      controlInv := { hInv.controlInv with handoffReach := reach }
      linkedInv := ?_
      startOrderInv := ?_ }
    · intro key; dsimp only [PreemptClaimOrder.apply, putOrder]; split; exact stored; exact hInv.linkedInv _
    · dsimp only [PreemptClaimOrder.apply, putFocus]; split; exact stored; exact hInv.startOrderInv
  | linkHandoffEdge x _ _ =>
    exact { hInv with boardInv := x.preserve hInv.boardInv }
  | handoffGrantAuth x _ =>
    have reach : Reachable HandoffContract.M cfg.control.handoff x.handoff := by
      rcases x.effect with ⟨_, _, _, _, _, _, _, _, _, hs⟩ | ⟨_, hEq⟩
      · exact .step _ hInv.controlInv.handoffReach hs
      · exact hEq ▸ hInv.controlInv.handoffReach
    exact { hInv with controlInv := { hInv.controlInv with handoffReach := reach } }
  | handoffReconcileIntent x _ =>
    exact { hInv with controlInv := { hInv.controlInv with
      handoffReach := .step _ hInv.controlInv.handoffReach x.contract } }
  | handoffCommit x _ _ =>
    have old : StartOrderWorkerProgress.JointInv cfg.startOrderParams
        (taskOrder u.control u.startOrder x.write.m.taskID) := by
      unfold taskOrder; split; exact hInv.startOrderInv; exact hInv.linkedInv _
    have stored := x.orderEffect.preserve_inv old
    have reach : Reachable HandoffContract.M cfg.control.handoff x.write.handoff := by
      have oldH := hInv.controlInv.handoffReach
      generalize hae : x.write.activeEdge = endEdge
      generalize he : x.write.handoff = endState
      have h := x.write.contract
      rw [hae, he] at h
      cases h with
      | standalone => exact oldH
      | first _ _ _ _ _ _ _ hs | head _ _ _ _ _ _ _ _ hs | successor _ _ _ _ _ _ hs => exact .step _ oldH hs
      | firstWithAuth _ _ _ _ _ gOk _ _ _ hs => exact .step _ (.step _ oldH gOk) hs
    refine { hInv with
      boardInv := x.preserve hInv.boardInv
      controlInv := { hInv.controlInv with handoffReach := reach }
      linkedInv := ?_
      startOrderInv := ?_ }
    · intro key; dsimp only [HandoffCommit.apply, putOrder]; split; exact stored; exact hInv.linkedInv _
    · dsimp only [HandoffCommit.apply, putFocus]; split; exact stored; exact hInv.startOrderInv
  | handoffReplay x _ =>
    exact { hInv with controlInv := { hInv.controlInv with
      handoffReach := .step _ hInv.controlInv.handoffReach x.contract } }
  | handoffOrderCreate x _ =>
    have old : StartOrderWorkerProgress.JointInv cfg.startOrderParams
        (taskOrder u.control u.startOrder x.taskID) := by
      unfold taskOrder; split; exact hInv.startOrderInv; exact hInv.linkedInv _
    have stored := x.order.preserve_inv old
    refine { hInv with
      controlInv := { hInv.controlInv with
        handoffReach := .step _ hInv.controlInv.handoffReach x.contract }
      linkedInv := ?_
      startOrderInv := ?_ }
    · intro key; dsimp only [HandoffOrderCreate.apply, bumpOrderSeq, putOrder]; split; exact stored; exact hInv.linkedInv _
    · dsimp only [HandoffOrderCreate.apply, putFocus]; split; exact stored; exact hInv.startOrderInv
  | handoffOrderRelease x _ =>
    have old : StartOrderWorkerProgress.JointInv cfg.startOrderParams
        (taskOrder u.control u.startOrder x.taskID) := by
      unfold taskOrder; split; exact hInv.startOrderInv; exact hInv.linkedInv _
    have stored := StartOrderWorkerProgress.step_joint_inv old x.ordStep
    refine { hInv with
      controlInv := { hInv.controlInv with
        handoffReach := .step _ hInv.controlInv.handoffReach x.contract }
      linkedInv := ?_
      startOrderInv := ?_ }
    · intro key; dsimp only [HandoffOrderRelease.apply, putOrder]; split; exact stored; exact hInv.linkedInv _
    · dsimp only [HandoffOrderRelease.apply, putFocus]; split; exact stored; exact hInv.startOrderInv
  | handoffClaimOrder x _ _ =>
    have oeq := x.orderTask_eq
    have old : StartOrderWorkerProgress.JointInv cfg.startOrderParams
        (taskOrder u.control u.startOrder x.orderTask) := by
      unfold taskOrder; split; exact hInv.startOrderInv; exact hInv.linkedInv _
    have stored := StartOrderWorkerProgress.step_joint_inv old x.order
    refine { hInv with
      boardInv := x.preserve hInv.boardInv
      controlInv := { hInv.controlInv with
        handoffReach := .step _ hInv.controlInv.handoffReach x.contract }
      linkedInv := ?_
      startOrderInv := ?_ }
    · intro key; dsimp only [HandoffClaimOrder.apply, putOrder]; split; exact stored; exact hInv.linkedInv _
    · dsimp only [HandoffClaimOrder.apply, putFocus]; split; exact stored; exact hInv.startOrderInv
  | orderTxn id txn clear _ =>
    have old : StartOrderWorkerProgress.JointInv cfg.startOrderParams (taskOrder u.control u.startOrder id) := by
      unfold taskOrder; split; exact hInv.startOrderInv; exact hInv.linkedInv _
    have stored := StartOrderWorkerProgress.step_joint_inv (source_inv txn.kind old) txn.order

    refine {hInv with
      boardInv := txn.preserve hInv.boardInv
      controlInv := {hInv.controlInv with}
      linkedInv := ?_
      startOrderInv := ?_}
    · intro key; dsimp only [applyTxn, OrderTxn.store, putOrder]; split; exact stored; exact hInv.linkedInv _
    · dsimp only [applyTxn, putFocus]; split; exact stored; exact hInv.startOrderInv
  | reorder id _ ok _ =>
    have old : StartOrderWorkerProgress.JointInv cfg.startOrderParams (taskOrder u.control u.startOrder id) := by
      unfold taskOrder; split; exact hInv.startOrderInv; exact hInv.linkedInv _
    have stored := ok.inv old cfg.startOrderAuth
    refine { hInv with controlInv := { hInv.controlInv with }, linkedInv := ?_, startOrderInv := ?_ }
    · intro key; dsimp only [restartOrder, bumpOrderSeq, putOrder]; split; exact stored; exact hInv.linkedInv _
    · dsimp only [restartOrder, putFocus]; split; exact stored; exact hInv.startOrderInv
  | @stepLinkedOrder id next other h _ _ _ _ _ =>
    have hCi : ControlPlaneInv cfg.control (putOrder u.control id next) := { hInv.controlInv with }
    refine { hInv with
      controlInv := maybeBumpOrderSeq_controlInv hCi id (u.control.otherOrders id) next
      finiteRequests := by unfold maybeBumpOrderSeq bumpOrderSeq; split <;> exact hInv.finiteRequests
      requestsValid := by intro k; unfold maybeBumpOrderSeq bumpOrderSeq; split <;> exact hInv.requestsValid k
      linkedInv := ?_ }
    intro key
    rw [maybeBumpOrderSeq_otherOrders]
    dsimp only [putOrder]
    split
    · exact StartOrderWorkerProgress.step_joint_inv (hInv.linkedInv id) h
    · exact hInv.linkedInv key
  | @stepStartOrder so' hs _ _ _ _ _ =>
    exact { hInv with
      controlInv := maybeBumpOrderSeq_controlInv hInv.controlInv u.control.orderTask u.startOrder so'
      finiteRequests := by unfold maybeBumpOrderSeq bumpOrderSeq; split <;> exact hInv.finiteRequests
      requestsValid := by intro k; unfold maybeBumpOrderSeq bumpOrderSeq; split <;> exact hInv.requestsValid k
      linkedInv := by intro k; rw [maybeBumpOrderSeq_otherOrders]; exact hInv.linkedInv k
      startOrderInv := StartOrderWorkerProgress.step_joint_inv hInv.startOrderInv hs }
  | notePosted n t ok _ =>
    refine { hInv with
      controlInv := { hInv.controlInv with },
      finiteRequests := hInv.finiteRequests.write n.address t, requestsValid := ?_ }
    intro key
    dsimp only [postRequest, putRequest]
    split
    · exact WorkerRequestProgress.Path.trans (hInv.requestsValid n.address) (.cons ok.edge (.nil _))
    · exact hInv.requestsValid _
  | forgetLost key gen _ =>
    refine { hInv with
      controlInv := { hInv.controlInv with },
      finiteRequests := forget_finite _ _ hInv.finiteRequests, requestsValid := ?_ }
    intro k
    dsimp only [forgetReplays]
    split
    · exact WorkerRequestProgress.Path.trans (hInv.requestsValid k) (.cons (closeReplay_step ..) (.nil _))
    · exact hInv.requestsValid k
  | stepOtherRequest id _ hs _ _ =>
    refine { hInv with
      controlInv := { hInv.controlInv with },
      finiteRequests := hInv.finiteRequests.write id _, requestsValid := ?_ }
    intro key
    dsimp only [putRequest]
    split
    · exact WorkerRequestProgress.Path.trans (hInv.requestsValid id) (.cons hs (.nil _))
    · exact hInv.requestsValid _
  | stepWorkerRequest hs _ _ =>
    exact { hInv with workerReqInv := WorkerRequestProgress.step_joint_inv hInv.workerReqInv hs }
  | prepareRun q run ok _ =>
    exact { hInv with controlInv := { hInv.controlInv with } }
  | executeTaskWrite r x _ hNone _ =>
    obtain ⟨so, linked⟩ := order_inv x.order u.control u.startOrder rfl hInv.startOrderInv hInv.linkedInv
    have ci : ControlPlaneInv cfg.control (x.store u.control) := { hInv.controlInv with }
    unfold ExecutionCommit.apply
    split
    · exact { hInv with controlInv := ci, linkedInv := linked, startOrderInv := so }
    obtain ⟨hi, goalsEq⟩ := x.preserve hInv.boardInv
    exact { hInv with
      boardInv := hi
      controlInv := ci
      linkedInv := linked
      startOrderInv := so
    }
  | attestDelivery _ _ _ valid =>
    exact {hInv with boardInv := (valid.preserve hInv.boardInv).1}
  | editSpec _ _ q hff slot _ _ _ sync _ =>
    have reach : Reachable HandoffContract.M cfg.control.handoff hff := by
      rcases sync with ⟨_, hs⟩ | ⟨_, rfl⟩
      · exact .step _ hInv.controlInv.handoffReach hs
      · exact hInv.controlInv.handoffReach
    exact {hInv with boardInv := edit_valid q hInv.boardInv slot,
                     controlInv := {hInv.controlInv with handoffReach := reach}}
  | taskWrite x =>
    have reach : Reachable HandoffContract.M cfg.control.handoff x.handoff := by
      have old := hInv.controlInv.handoffReach
      generalize hae : x.activeEdge = endEdge
      generalize he : x.handoff = endState
      have h := x.contract
      rw [hae, he] at h
      cases h with
      | standalone => exact old
      | first _ _ _ _ _ _ _ hs | head _ _ _ _ _ _ _ _ hs | successor _ _ _ _ _ _ hs => exact .step _ old hs
      | firstWithAuth _ _ _ _ _ gOk _ _ _ hs => exact .step _ (.step _ old gOk) hs
    exact {hInv with boardInv := x.preserve hInv.boardInv, controlInv := {hInv.controlInv with handoffReach := reach}}
  | complete x => exact {hInv with boardInv := x.preserve hInv.boardInv}
  | publication hs => exact {hInv with reviewPubInv := reviewPubStep_preserves_inv hInv.reviewPubInv hs}
  | integration _ hs => exact {hInv with targetInv := TargetRewriteProgress.jointStep_preserves_inv hInv.targetInv hs}
  | review hs => exact {hInv with reviewReach := hInv.reviewReach.append (.cons hs (.nil _))}
  | reviewWrite | residual => exact {hInv with}
  | issue _ _ _ hAdm =>
    refine {hInv with issueValid := ?_}
    intro sys eq
    simp only [Option.some.injEq] at eq
    subst sys
    unfold IssueProviderJoint.admitFromBoard at hAdm
    split at hAdm
    · dsimp only at hAdm
      split at hAdm
      · cases hAdm; exact initForWork_ws_inv _ _ _ _
      · contradiction
    · contradiction
  | stepIssueProvider hSome hs =>
    refine {hInv with issueValid := ?_}
    intro sys eq
    simp only [Option.some.injEq] at eq
    subst sys
    exact IssueProviderInvariant.step_preserves_inv (hInv.issueValid _ hSome) hs
  | stepControl hs =>
    exact { hInv with controlInv := controlPlaneStep_preserves_inv hs hInv.controlInv,
                       finiteRequests := by cases hs <;> exact hInv.finiteRequests,
                       requestsValid := by cases hs <;> exact hInv.requestsValid,
                       linkedInv := by cases hs <;> exact hInv.linkedInv }

theorem unified_safety_invariants {cfg : UnifiedConfig} {u v : UnifiedState}
    (path : WorkflowProgress.Path (UnifiedStep cfg) u v)
    (inv : UnifiedInv cfg u) (aligned : Aligned u) :
    UnifiedInv cfg v ∧ Aligned v := by
  induction path with
  | nil => exact ⟨inv,aligned⟩
  | cons h _ ih => exact ih (unified_step_preserves_inv h inv) (orders_aligned_step h aligned)

theorem unifiedStep_startup_publish_protects_leases {cfg : UnifiedConfig} {u v : UnifiedState}
    (hStep : UnifiedStep cfg u v) (p : Params)
    (hBefore : u.control.startupLease.serving = false)
    (hAfter : v.control.startupLease.serving = true) :
    ∀ id, (v.control.startupLease.br id).phase = 2 →
      StartupLeaseRecovery.healthyAt v.control.startupLease.now cfg.control.startupTTL
        (v.control.startupLease.leaseExp id) = true := by
  cases hStep with
  | stepControl hc =>
    cases hc with
    | startupLoad hsl =>
      intro id hPh
      exact (StartupLeaseRecovery.serverLoadStep_publish_requires_every_ready_project_live
        p cfg.control.startupTTL hsl hBefore hAfter id hPh).1
    | _ => simp [putShell, hBefore] at hAfter

  | stepLinkedOrder =>
    rw [maybeBumpOrderSeq_startupLease] at hAfter
    simp [putOrder, hBefore] at hAfter
  | stepStartOrder =>
    rw [maybeBumpOrderSeq_startupLease] at hAfter
    simp [hBefore] at hAfter
  | _ => simp [TaskWrite.apply, PreemptClaimOrder.apply, HandoffLinkEdit.apply, HandoffGrantAuth.apply, HandoffReconcileIntent.apply, HandoffCommit.apply, HandoffReplayTxn.apply, HandoffOrderCreate.apply, HandoffOrderRelease.apply, HandoffClaimOrder.apply, bumpOrderSeq, forgetReplays, postRequest, putRequest, applyTxn, OrderTxn.store, restartOrder, ExecutionCommit.apply, ExecutionCommit.store, putOrder, publishRun, hBefore] at hAfter

theorem preserve_spec_receipt {cfg : UnifiedConfig} {u v : UnifiedState} {k record}
    (path : WorkflowProgress.Path (UnifiedStep cfg) u v) (old : specAt u.board k = some record) :
    specAt v.board k = some record := by
  induction path with
  | nil => exact old
  | cons edge _ ih =>
    apply ih
    cases edge with
    | editSpec i m q _ => exact edit_replay i q m old
    | executeTaskWrite => unfold ExecutionCommit.apply; split <;> exact old
    | _ => exact old

theorem closed_requires_record {u : UnifiedState} (x : Completion u)
    (missing : ∀ c, u.ledger.cards (memberKey x.m) = some c → c.recorded = false) : False := by
  obtain ⟨c,found,h⟩ := x.recorded
  exact Bool.false_ne_true ((missing c found).symm.trans h)

theorem stale_target_fenced {u : UnifiedState} (x : Completion u)
    (changed : u.target.srv.au ≠ x.m.claim.gen) : False := changed x.target

theorem independent_review_only {s : BoardState} {p : Option PlanSnapshot} {i : ReviewInput}
    (ok : checkBatch s p i = true) : i.cards.length = 1 := by
  unfold checkBatch at ok
  split at ok
  · rename_i x y z eq
    simp [eq]
  · contradiction

end KanderFormal.Proofs.UnifiedWorkflow
