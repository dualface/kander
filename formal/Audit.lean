import Lean
import KanderFormal

/-
Axiom audit, run by scripts/formal-check.sh as `lake env lean Audit.lean`.

It fails when a registered theorem is missing, or when any declaration of a
KanderFormal module depends on an axiom other than propext, Classical.choice,
and Quot.sound. A `sorry` shows up as the axiom sorryAx and fails the audit; so
does a custom axiom or native_decide (Lean.ofReduceBool).
-/
open Lean Elab Command

def allowedAxioms : List Name := [``propext, ``Classical.choice, ``Quot.sound]

/-- Follow the relation itself, including constructors, without importing
coverage through theorem proofs, witness lists or the registry. -/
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
    KanderFormal.Proofs.NormalGroup.audited ++ KanderFormal.Proofs.GroupPushRecovery.audited ++
    KanderFormal.Proofs.GroupDeliveryHandoff.audited ++ KanderFormal.Proofs.InFlightPush.audited ++
    KanderFormal.Proofs.WorkflowProgress.audited ++ KanderFormal.Proofs.ReviewedDelivery.audited ++
    KanderFormal.Proofs.JointReviewProgress.audited ++
    KanderFormal.Proofs.JointReviewRefusals.audited ++
    KanderFormal.Proofs.JointReviewReworkOps.audited ++
    KanderFormal.Proofs.JointReviewReclaim.audited ++
    KanderFormal.Proofs.IssueProviderSafety.audited ++
    KanderFormal.Proofs.IssueProviderProgress.audited ++
    KanderFormal.Proofs.IssueProviderJoint.audited ++
    KanderFormal.Proofs.ImportPublicationRecovery.audited ++
    KanderFormal.Proofs.JournalMaintenanceRecovery.audited ++
    KanderFormal.Proofs.JournalMaintenanceRecovery.batchAudited ++
    KanderFormal.Proofs.StartupLeaseRecovery.audited ++
    KanderFormal.Proofs.ResidualLedgerModel.audited ++
    KanderFormal.Proofs.ResidualLedgerWitnesses.audited ++
    KanderFormal.Proofs.ResidualProgressJoint.allAudited ++
    KanderFormal.Proofs.ReviewPublicationProgress.audited ++
    KanderFormal.Proofs.TargetRewriteProgress.audited ++
    KanderFormal.Proofs.PreExistingDispatchProgress.audited ++
    KanderFormal.Proofs.DynamicRosterProgress.audited ++
    KanderFormal.Proofs.StartOrderWorkerProgress.audited ++
    KanderFormal.Proofs.WorkerRequestProgress.audited ++
    KanderFormal.Proofs.MultiTakeoverProgress.audited ++
    KanderFormal.Proofs.UnifiedWorkflow.controlAudited ++
    KanderFormal.Proofs.UnifiedWorkflow.causalAudited ++
    KanderFormal.Proofs.UnifiedWorkflow.prefixAudited ++
    KanderFormal.Proofs.UnifiedWorkflow.audited ++
    KanderFormal.Proofs.UnifiedWorkflowRefinement.taskOrderAudited ++
    KanderFormal.Proofs.UnifiedWorkflowRefinement.LostHost.audited ++
    KanderFormal.Proofs.UnifiedWorkflowRefinement.transactionAudited ++
    KanderFormal.Proofs.UnifiedWorkflowRefinement.requestAudited ++
    KanderFormal.Proofs.UnifiedWorkflowRefinement.SpecChecks.audited ++
    KanderFormal.Proofs.UnifiedWorkflowRefinement.EditReplayChecks.audited ++
    KanderFormal.Proofs.UnifiedWorkflowRefinement.SpecHTTP.audited ++
    KanderFormal.Proofs.UnifiedWorkflowRefinement.HTTPAdmission.audited ++
    KanderFormal.Proofs.UnifiedWorkflowRefinement.HTTPAdmission.waitAudited ++
    KanderFormal.Proofs.UnifiedWorkflowRefinement.CoreExamples.noteAudited ++
    KanderFormal.Proofs.UnifiedWorkflowRefinement.RequestHandoffChecks.audited ++
    KanderFormal.Proofs.UnifiedWorkflowRefinement.LostReplayChecks.audited ++
    KanderFormal.Proofs.UnifiedWorkflowRefinement.CoreExamples.detachedAudited ++
    KanderFormal.Proofs.UnifiedWorkflowRefinement.Gap.audited ++
    KanderFormal.Proofs.UnifiedWorkflow.OrderProgressChecks.audited ++
    KanderFormal.Proofs.UnifiedWorkflowRefinement.LeaseChecks.audited ++
    KanderFormal.Proofs.UnifiedWorkflowRefinement.audited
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
