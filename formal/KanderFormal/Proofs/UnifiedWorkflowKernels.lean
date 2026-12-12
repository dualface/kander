import KanderFormal.Registry

/-! The registry is partitioned into kernels with a dedicated domain model (including
decision tables used directly by a gate), and protocols interpreted by the generic
production interpreter in ControlPlaneStep. Changing the registered inventory requires
a new classification. The example has no production transition. -/
namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal

inductive Shell where
  | coordinatorEvidence
  | clientReviewRuntime
  | clientReviewPair
  | clientResume
  | workerHandover
  | workerSchedule
  | clientCredential
  | clientRequestReceipt
  | clientLocalGuards
  | clientGCAdmission
  | clientAdoption
  | clientWorktree
  | clientContinuation
  | clientEvidence
  | clientRebind
  | clientDelivery
  | clientLaunchReceipt
  | clientLaunchControl
  | clientPublicationRoute
  | clientPublicationChecks
  | executionLedger
  | reviewFindings
  | reviewMechanical
  | coordinator
  | coordinatorMember
  | wrapUpWitness
  deriving DecidableEq, Repr

def Shell.machine : Shell → Machine
  | .coordinatorEvidence => Machines.CoordinatorEvidence.coordinatorEvidenceMachine
  | .clientReviewRuntime => Machines.ClientReviewRuntime.clientReviewRuntimeMachine
  | .clientReviewPair => Machines.ClientReviewPair.clientReviewPairMachine
  | .clientResume => Machines.ClientResume.clientResumeMachine
  | .workerHandover => Machines.WorkerHandover.workerHandoverMachine
  | .workerSchedule => Machines.WorkerSchedule.workerScheduleMachine
  | .clientCredential => Machines.ClientCredential.clientCredentialMachine
  | .clientRequestReceipt => Machines.ClientRequestReceipt.clientRequestReceiptMachine
  | .clientLocalGuards => Machines.ClientLocalGuards.clientLocalGuardsMachine
  | .clientGCAdmission => Machines.ClientGCAdmission.clientGCAdmissionMachine
  | .clientAdoption => Machines.ClientAdoption.clientAdoptionMachine
  | .clientWorktree => Machines.ClientTransport.worktree
  | .clientContinuation => Machines.ClientTransport.continuation
  | .clientEvidence => Machines.ClientTransport.evidence
  | .clientRebind => Machines.ClientTransport.rebind
  | .clientDelivery => Machines.ClientTransport.delivery
  | .clientLaunchReceipt => Machines.ClientLaunchReceipt.receipt
  | .clientLaunchControl => Machines.ClientLaunchReceipt.control
  | .clientPublicationRoute => Machines.ClientPublicationRoute.publicationRoute
  | .clientPublicationChecks => Machines.ClientPublicationRoute.checks
  | .executionLedger => Machines.ExecutionLedger.executionLedgerMachine
  | .reviewMechanical => Machines.ReviewMechanical.reviewMechanicalMachine
  | .reviewFindings => Machines.ReviewFindings.reviewFindingsMachine
  | .coordinator => Machines.Coordinator.coordinatorMachine
  | .coordinatorMember => Machines.CoordinatorMember.coordMemberMachine
  | .wrapUpWitness => Machines.WrapUpWitness.wrapUpWitnessMachine

def Shell.all : List Shell := [
  .coordinatorEvidence,
  .clientReviewRuntime,
  .clientReviewPair,
  .clientResume,
  .workerHandover,
  .workerSchedule,
  .clientCredential,
  .clientRequestReceipt,
  .clientLocalGuards,
  .clientGCAdmission,
  .clientAdoption,
  .clientWorktree,
  .clientContinuation,
  .clientEvidence,
  .clientRebind,
  .clientDelivery,
  .clientLaunchReceipt,
  .clientLaunchControl,
  .clientPublicationRoute,
  .clientPublicationChecks,
  .executionLedger,
  .reviewFindings,
  .reviewMechanical,
  .coordinator,
  .coordinatorMember,
  .wrapUpWitness]

theorem Shell.enumerated (k : Shell) : k ∈ Shell.all := by cases k <;> decide

theorem Shell.typed (k : Shell) : k.machine.wellTyped = true := by
  cases k with
  | coordinatorEvidence => exact CoordinatorEvidence.wellTyped
  | clientReviewRuntime => exact ClientReviewRuntime.wellTyped
  | clientReviewPair => exact ClientReviewPair.wellTyped
  | clientResume => exact ClientResume.wellTyped
  | workerHandover => exact WorkerHandover.wellTyped
  | workerSchedule => exact WorkerSchedule.wellTyped
  | clientCredential => exact ClientCredential.wellTyped
  | clientRequestReceipt => exact ClientRequestReceipt.wellTyped
  | clientLocalGuards => exact ClientLocalGuards.wellTyped
  | clientGCAdmission => exact ClientGCAdmission.wellTyped
  | clientAdoption => exact ClientAdoption.wellTyped
  | clientWorktree => exact ClientTransport.Worktree.wellTyped
  | clientContinuation => exact ClientTransport.Continuation.wellTyped
  | clientEvidence => exact ClientTransport.Evidence.wellTyped
  | clientRebind => exact ClientTransport.Rebind.wellTyped
  | clientDelivery => exact ClientTransport.Delivery.wellTyped
  | clientLaunchReceipt => exact ClientLaunchReceipt.wellTyped
  | clientLaunchControl => exact ClientLaunchReceipt.controlWellTyped
  | clientPublicationRoute => exact ClientPublicationRoute.route_typed
  | clientPublicationChecks => exact ClientPublicationRoute.checks_typed
  | executionLedger => exact ExecutionLedger.wellTyped
  | reviewMechanical => exact ReviewMechanical.wellTyped
  | reviewFindings => exact ReviewFindings.wellTyped
  | coordinator => exact Coordinator.wellTyped
  | coordinatorMember => exact CoordinatorMember.wellTyped
  | wrapUpWitness => exact WrapUpWitness.wellTyped

def dedicatedMachines : List Machine := [
  Machines.ServerReceipt.serverReceiptMachine,
  Machines.CardManagement.cardManagementMachine,
  Machines.BoardImport.boardImportMachine,
  Machines.ImportPublication.importPublicationMachine,
  Machines.JournalReplay.journalReplayMachine,
  Machines.JournalPartition.journalPartitionMachine,
  Machines.JournalDecode.journalDecodeMachine,
  Machines.FormMigration.formMigrationMachine,
  Machines.BoardRecovery.boardRecoveryMachine,
  Machines.ImportLeasePause.importLeasePauseMachine,
  Machines.RosterAssembly.rosterAssemblyMachine,
  Machines.CompletionEvidence.completionEvidenceMachine,
  Machines.PlanEvidence.planEvidenceMachine,
  Machines.Containment.containmentMachine,
  Machines.MemberDelivery.memberDeliveryMachine,
  Machines.IssueAssessment.machine,
  Machines.IssueResult.issueResultMachine,
  Machines.IssueResultDecision.issueResultDecisionMachine,
  Machines.IssueResultSave.issueResultSaveMachine,
  Machines.HostRegistry.hostRegistryMachine,
  Machines.IssueImport.issueImportMachine,
  Machines.ResidualLedger.residualLedgerMachine,
  Machines.ResidualEffective.residualEffectiveMachine,
  Machines.ReviewPublication.reviewPublicationMachine,
  Machines.ProjectPolicy.projectPolicyMachine,
  Machines.ProjectBinding.projectBindingMachine,
  Machines.IntegrationClient.integrationClientMachine,
  Machines.IntegrationAction.integrationActionMachine,
  Machines.IntegrationClientGuards.integrationClientGuardsMachine,
  Machines.WorkerGuards.workerGuardsMachine,
  Machines.WorkerDelivery.workerDeliveryMachine,
  Machines.WorkerAnswerReplay.workerAnswerReplayMachine,
  Machines.ArchivePrune.archivePruneMachine,
  Machines.ArchivePruneGuards.archivePruneGuardsMachine,
  Machines.ReviewCompaction.reviewCompactionMachine,
  Machines.CompactionGuards.compactionGuardsMachine,
  Machines.ServerGCReceipt.serverGCReceiptMachine,
  Machines.ClientGCRemoval.clientGCRemovalMachine,
  Machines.ReviewCycle.machine,
  Machines.ReviewConclusion.machine,
  Machines.ReviewAdvance.reviewAdvanceMachine,
  Machines.ReviewObligation.reviewObligationMachine,
  Machines.ReviewPlan.reviewPlanMachine,
  Machines.CardLifecycle.cardLifecycleMachine,
  Machines.ServerClaim.serverClaimMachine,
  Machines.ServerGroupLease.serverGroupLeaseMachine,
  Machines.ServerRequest.serverRequestMachine,
  Machines.ServerDelivery.serverDeliveryMachine,
  Machines.ServerProposal.serverProposalMachine,
  Machines.Dispatch.dispatchMachine,
  Machines.ReviewRun.reviewRunMachine,
  Machines.ReviewDisposition.reviewDispositionMachine,
  Machines.ServerIntegration.serverIntegrationMachine,
  Machines.StartOrder.startOrderMachine]

set_option maxHeartbeats 8000000 in
set_option maxRecDepth 10000 in
theorem production_registry_complete :
    let inventory := (dedicatedMachines ++ Shell.all.map Shell.machine).map Machine.name
    let actual := (Registry.entries.map (·.machine.name)).filter (· != "example")
    inventory.Nodup ∧ actual.Nodup ∧ inventory.length = actual.length ∧
      actual.all (fun n => inventory.contains n) = true := by decide

end KanderFormal.Proofs.UnifiedWorkflow
