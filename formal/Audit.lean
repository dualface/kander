import Lean
import KanderFormal

open Lean Elab Command

def allowedAxioms : List Name := [``propext, ``Classical.choice, ``Quot.sound]

def transitionDependencies (env : Environment) : NameSet := Id.run do
  let mut todo := [``KanderFormal.Proofs.UnifiedWorkflow.UnifiedStep]
  let mut seen : NameSet := {}
  repeat
    let n :: rest := todo | break
    todo := rest
    if seen.contains n || !(`KanderFormal).isPrefixOf (privateToUserName n) then continue
    seen := seen.insert n
    let some ci := env.find? n | continue
    todo := ci.type.getUsedConstants.toList ++ todo
    match ci with
    | .inductInfo v => todo := v.ctors ++ todo
    | .defnInfo v => todo := v.value.getUsedConstants.toList ++ todo
    | _ => pure ()
  return seen

#eval show CommandElabM Unit from do
  let env ← getEnv
  let deps := transitionDependencies env
  let mut kernels := #[]
  for (mod, idx) in env.header.moduleNames.zipIdx do
    if !(`KanderFormal.Machines).isPrefixOf mod || mod == `KanderFormal.Machines.Example then continue
    for c in env.header.moduleData[idx]!.constNames do
      let some (.defnInfo info) := env.find? c | continue
      if info.type.isConstOf ``KanderFormal.Machine then
        kernels := kernels.push c
        unless deps.contains c do logError m!"UnifiedStep does not use {c}"
  logInfo m!"production kernel dependencies checked: {kernels.size}"

#eval show CommandElabM Unit from do
  let env ← getEnv
  let mut failures : Array String := #[]
  let registered := KanderFormal.Registry.genericTheorems ++
    KanderFormal.Registry.entries.flatMap (·.theorems) ++
    KanderFormal.Proofs.ClientPublicationProgress.audited ++
    KanderFormal.Proofs.ClientLaunchRecovery.progress ++
    KanderFormal.Proofs.ClientTransportProgress.audited ++
    KanderFormal.Proofs.ReviewedTransfer.audited ++ KanderFormal.Proofs.TargetPushRecovery.audited ++
    KanderFormal.Proofs.TargetDeliveryRecovery.audited ++ KanderFormal.Proofs.InFlightPush.audited ++
    KanderFormal.Proofs.WorkflowProgress.audited ++ KanderFormal.Proofs.ReviewedDelivery.audited ++
    KanderFormal.Proofs.IssueProviderSafety.audited ++
    KanderFormal.Proofs.IssueProviderProgress.audited ++
    KanderFormal.Proofs.IssueProviderJoint.audited ++
    KanderFormal.Proofs.StartupLeaseRecovery.audited ++
    KanderFormal.Proofs.ResidualLedgerModel.audited ++
    KanderFormal.Proofs.ResidualLedgerWitnesses.audited ++
    KanderFormal.Proofs.ReviewPublicationProgress.audited ++
    KanderFormal.Proofs.TargetRewriteProgress.audited ++
    KanderFormal.Proofs.StartOrderWorkerProgress.audited ++
    KanderFormal.Proofs.WorkerRequestProgress.audited ++
    KanderFormal.Proofs.UnifiedWorkflow.controlAudited ++
    KanderFormal.Proofs.UnifiedWorkflow.bindingControlAudited ++
    KanderFormal.Proofs.UnifiedWorkflow.registryWriteAudited ++
    KanderFormal.Proofs.RegistryReadBack.audited ++
    [``KanderFormal.Proofs.UnifiedWorkflow.unified_safety_invariants,
     ``KanderFormal.Proofs.UnifiedWorkflow.unifiedStep_startup_publish_protects_leases,
     ``KanderFormal.Proofs.UnifiedWorkflow.OrdersStable.expire,
     ``KanderFormal.Proofs.UnifiedWorkflow.preserve_spec_receipt,
     ``KanderFormal.Proofs.UnifiedWorkflow.closed_requires_record,
     ``KanderFormal.Proofs.UnifiedWorkflow.stale_target_fenced,
     ``KanderFormal.Proofs.UnifiedWorkflow.independent_review_only,
     ``KanderFormal.Proofs.UnifiedWorkflow.drain_linked_orders,
     ``KanderFormal.Proofs.UnifiedWorkflow.drain_other_requests,
     ``KanderFormal.Proofs.UnifiedWorkflow.review_from_any_cut,
     ``KanderFormal.Proofs.UnifiedWorkflow.delivery_authority,
     ``KanderFormal.Proofs.UnifiedWorkflow.target_from_any_cut,
     ``KanderFormal.Proofs.UnifiedWorkflow.single_task_progress,
     ``KanderFormal.Proofs.UnifiedWorkflow.record_committed,
     ``KanderFormal.Proofs.UnifiedWorkflow.residual_to_done,
     ``KanderFormal.Proofs.UnifiedWorkflow.witness_inv,
     ``KanderFormal.Proofs.UnifiedWorkflow.standalone_delivery_witness,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.apply_preserves_event_bounds,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.unifiedStep_lifts_to_prodStep,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.prod_step_refines_unified,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.prod_step_preserves_inv,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.prod_refines_unified_terminal_path,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.execRead_agrees_with_project,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.readOnlyQuery_preserves_state,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.stale_taskindex_detected,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.read_write_agreement,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.renewBinding_request_target,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.renderResidualList_nodup,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.neg_duplicate_deferred,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.held_sibling_expiry_unchanged,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.observation_at_deadline,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.stale_renewal_refused,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.renew_refreshes_claimExpiresAt,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.clock_advance_flips_visibleClaim_lapsed,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.task_handoff_fences_predecessor,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.OnlyOrderTxn.slot_frame,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.OnlyExecutionLedger.claim_frame,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.OnlyExecutionLedger.fence_frame,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.answer_key_unique,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.prodReadEntry_complete,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.prodWriteEntry_complete,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.retire_old_active,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.preserve_current_or_closed,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.preserve_other_task,
     ``KanderFormal.Proofs.TaskBoard.BoardState.hasHandoffEdge_distinct,
     ``KanderFormal.Proofs.UnifiedWorkflow.OrderTxn.handoff_map,
     ``KanderFormal.Proofs.UnifiedWorkflow.maybeBumpOrderSeq_noop,
     ``KanderFormal.Proofs.UnifiedWorkflow.maybeBumpOrderSeq_startupLease,
     ``KanderFormal.Proofs.UnifiedWorkflow.maybeBumpOrderSeq_otherOrders,
     ``KanderFormal.Proofs.UnifiedWorkflow.maybeBumpOrderSeq_orderTask,
     ``KanderFormal.Proofs.UnifiedWorkflow.maybeBumpOrderSeq_execution,
     ``KanderFormal.Proofs.UnifiedWorkflow.maybeBumpOrderSeq_controlInv,
     ``KanderFormal.Proofs.UnifiedWorkflow.HandoffLinkEdit.preserve,
     ``KanderFormal.Proofs.UnifiedWorkflow.HandoffLinkEdit.establishes_edge,
     ``KanderFormal.Proofs.UnifiedWorkflow.HandoffLinkEdit.preserves_existing_edges,
     ``KanderFormal.Proofs.UnifiedWorkflow.HandoffOrderEffect.preserve_inv,
     ``KanderFormal.Proofs.UnifiedWorkflow.HandoffOrderEffect.not_open,
     ``KanderFormal.Proofs.UnifiedWorkflow.HandoffCommit.preserve,
     ``KanderFormal.Proofs.UnifiedWorkflow.OrderCreateStep.preserve_inv,
     ``KanderFormal.Proofs.UnifiedWorkflow.HandoffClaimOrder.orderTask_eq,
     ``KanderFormal.Proofs.UnifiedWorkflow.HandoffClaimOrder.bound_gen,
     ``KanderFormal.Proofs.UnifiedWorkflow.HandoffClaimOrder.preserve,
     ``KanderFormal.Proofs.UnifiedWorkflow.PreemptClaimOrder.preserve,
     ``KanderFormal.Proofs.UnifiedWorkflow.PreemptClaimOrder.preserve_inv,
     ``KanderFormal.Proofs.UnifiedWorkflow.PreemptClaimOrder.preempted_ord,
     ``KanderFormal.Proofs.UnifiedWorkflow.PreemptClaimOrder.not_open,
     ``KanderFormal.Proofs.UnifiedWorkflow.outcomes_no_todo,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.handoffCommit_is_pred,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.handoffCommit_supersedes_bound_order_and_preserves_others,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.handoffCommit_no_applicable_order_preserves_all_orders,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.handoffCommit_unbound_order_not_superseded,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.handoffCommit_rejects_wrong_card,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.handoffCommit_rejects_wrong_gen_open_order,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.handoffReplay_noop_and_preserves_orders,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.handoffReplay_rejects_mismatch,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.handoffOrderCreate_targets_succ_unbound_and_preserves_others,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.handoffOrderCreate_rejects_wrong_card,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.handoffOrderRelease_unbound_only_and_preserves_others,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.handoffClaimOrder_successor_binds_exact_task_and_gen,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.handoffClaimOrder_rejects_mismatches,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.preemptClaimOrder_preempts_unbound_and_preserves_others,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.route_postTaskHandoff_no_bypass,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.route_postStartOrders_no_bypass,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.route_postTaskClaim_no_bypass,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.route_postTaskClaim_preserves_handoffTo,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.route_postStartOrderCancel_fail_sweep_no_bypass,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.unifiedStep_handoff_ordered_blocks_generic_end,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.handoffCommit_drifted_no_pending,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.handoffOrderCreate_drifted_rejects_auto,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.handoffCommit_unmatched_auth_no_pending,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.handoffReconcileIntent_rejects_unmatched_auth,
     ``KanderFormal.Proofs.CardLifecycle.update_todo_other_requires_decision,
     ``KanderFormal.Proofs.HandoffContract.orderSuccessor_manual_preserves_state,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.specEdit_todo_contract_change_requires_decision,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.specEdit_contract_change_invalidates_auth,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.specEdit_contract_change_clears_matching_auth,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.specEdit_frozen_chain_rejects_target_change,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.route_putTaskDocument_frozen_chain_rejects_target_change,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.specEdit_preserves_hasHandoffEdge_iff,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.specEdit_non_contract_preserves_auth,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.route_postTaskHandoff_unmatched_auth_no_pending,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.route_postHandoffIntents_unmatched_auth_noop,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.route_postStartOrders_unmatched_auth_no_auto_order,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.handoffClaimOrder_unmatched_auth_rejects_auto,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.witness_first_handoff_supersede_replay_and_successor_claim,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.witness_handoff_no_applicable_order_preserves_orders,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.witness_pre_claim_auth_handoff_pending_and_auto_order,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.witness_standalone_auth_then_link_refuses_intent_and_auto_order,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.witness_todo_contract_drift_invalidates_auth_vs_valid_controls,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.acceptance_tick_preserves_contractDigest,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.frozenHeader_pin_classification,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.witness_second_decision_contract_drift_invalidates_auth,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.witness_frozen_chain_target_edit_guard,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.witness_exec_pin_drift_and_blank_line_invariance,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.witness_prereq_space_drift_and_section_reorder_invariance,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.witness_decoy_heading_criterion_drift_and_decoy_edit_invariance,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.witness_standalone_task2_order_and_preempt_claim,
     ``KanderFormal.Proofs.UnifiedWorkflowRefinement.witness_non_default_handoff_edge_and_standalone_task2]
  for n in registered do
    match env.find? n with
    | some (.thmInfo _) => pure ()
    | some _ => failures := failures.push s!"{n} is registered but is not a theorem"
    | none => failures := failures.push s!"{n} is registered but does not exist"
  for en in KanderFormal.Registry.entries do
    if en.theorems.isEmpty then
      failures := failures.push s!"machine {en.machine.name} registers no theorem"
  let mut checked : Nat := 0
  for (mod, idx) in env.header.moduleNames.zipIdx do
    if !(`KanderFormal).isPrefixOf mod then continue
    for c in env.header.moduleData[idx]!.constNames do
      checked := checked + 1
      let axioms ← liftCoreM (collectAxioms c)
      for a in axioms do
        if !allowedAxioms.contains a then
          failures := failures.push s!"{c} depends on axiom {a}"
  if failures.isEmpty then
    logInfo m!"axiom audit passed: {registered.length} registered theorems, {checked} declarations"
  else
    throwError ("axiom audit failed:\n" ++ "\n".intercalate failures.toList)
