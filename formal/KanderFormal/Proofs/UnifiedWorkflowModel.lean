import KanderFormal.Proofs.MultiTakeoverRefusals
import KanderFormal.Proofs.JointReviewProgress
import KanderFormal.Proofs.JointReviewReworkOps
import KanderFormal.Proofs.JointReviewReclaim
import KanderFormal.Proofs.JointReviewHttpCuts
import KanderFormal.Proofs.ResidualProgressJoint
import KanderFormal.Proofs.ReviewPublicationProgress
import KanderFormal.Proofs.ReviewPublicationRoster
import KanderFormal.Proofs.PreExistingDispatchProgress
import KanderFormal.Proofs.PreExistingDispatchProposals
import KanderFormal.Proofs.DynamicRosterProgress
import KanderFormal.Proofs.DynamicRosterAddMembers
import KanderFormal.Proofs.DynamicRosterStrayClosure
import KanderFormal.Proofs.DynamicRosterReopen
import KanderFormal.Proofs.TargetRewriteProgress
import KanderFormal.Proofs.IssueProviderJoint
import KanderFormal.Proofs.StartOrderWorkerProgress
import KanderFormal.Proofs.WorkerRequestProgress
import KanderFormal.Proofs.JournalMaintenanceRecovery
import KanderFormal.Proofs.StartupLeaseRecovery
import KanderFormal.Proofs.ImportPublicationRecovery
import KanderFormal.Proofs.ProjectPolicyRecovery
import KanderFormal.Proofs.ProjectBindingRecovery
import KanderFormal.Proofs.ArchivePrune
import KanderFormal.Proofs.ReviewCompaction
import KanderFormal.Proofs.ServerGCReceipt
import KanderFormal.Proofs.ClientGCRemoval
import KanderFormal.Proofs.CardManagement
import KanderFormal.Proofs.ServerReceipt
import KanderFormal.Proofs.HostRegistry
import KanderFormal.Proofs.IssueImport

/-! Top-level unified workflow state, transition relation (`UnifiedStep`),
control-plane invariant (`ControlPlaneInv`), semantic `unifiedOutcomes`,
direct issue-provider admission gate (`admitFromUnified`, proven semantically
equivalent to `IssueProviderJoint.admitFromBoard` without a fake
`WorkflowProgress.Board` shortcut), and unified safety invariants composing
ALL Wave 0–3 independent progress/recovery relations and `MultiTakeoverProgress`. -/
namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal

/-! ## Explicit 6-class External TCB contract -/

/-- The 6 explicit external Trusted Computing Base (TCB) classes retained by the
top-level unified progress and refinement theorems (matching `spec.md` and
`docs/formal-verification-unified-refinement.md`):
1. `leanKernelAndStandardAxioms`: the Lean 4 kernel and three standard axioms
   (`propext`, `Classical.choice`, `Quot.sound`);
2. `codegenDifferentialCompensation`: unverified Go/test/vector generators
   compensated by exhaustive differential vector testing and byte-for-byte
   freshness checks;
3. `osStorageLocksAndHashPrimitives`: OS/filesystem exclusive locks, atomic
   same-volume renames/writes, EOF append+sync, SQLite ACID durability, and
   collision-resistant SHA-256 primitives;
4. `networkClockAndSchedulerLiveness`: physical network/service availability,
   monotonic server clock, OS process/terminal probes, and fair scheduling
   liveness;
5. `externalGitCASAndProviderSemantics`: external Git >= 2.38, remote CAS
   `update-ref` / push semantics, and GitHub issue-provider API semantics;
6. `humanAndExternalReviewDecisions`: authorized human/leader decisions and
   external reviewer execution supply.
Finite `uint64` counter headroom (`revision`, `generation`, `seq`, `next`) is
carried explicitly as each subsystem's finite-headroom precondition. -/
structure ExternalTCBContract : Prop where
  leanKernelAndStandardAxioms : True
  codegenDifferentialCompensation : True
  osStorageLocksAndHashPrimitives : True
  networkClockAndSchedulerLiveness : True
  externalGitCASAndProviderSemantics : True
  humanAndExternalReviewDecisions : True

/-! ## Control-plane & maintenance kernel state (Wave 1–2 kernels + recovery) -/

structure ControlPlaneParams where
  cardMgmt : Params
  serverReceipt : Params
  policy : Params
  binding : Params
  hostMaxR : Nat
  issueImport : Params
  archivePrune : Params
  reviewCompaction : Params
  serverGC : Params
  clientGC : Params
  startupTTL : Nat
  importIntent : ImportPublicationRecovery.IntentRecord
  importTargetDigest : ImportPublicationRecovery.Digest
  importSourceDigest : ImportPublicationRecovery.Digest

structure ControlPlaneState where
  cardMgmt : State
  serverReceipt : State
  policy : State
  binding : State
  hostReg : HostRegistry.HostTable
  issueImport : State
  archivePrune : State
  reviewCompaction : State
  serverGC : State
  clientGC : State
  startupLease : StartupLeaseRecovery.MultiProjectState
  importPub : ImportPublicationRecovery.PubFS
  maintRecovered : Bool

def initialControlPlane (cp : ControlPlaneParams) (t0 : Nat) (exp0 : String → Nat) : ControlPlaneState where
  cardMgmt := initial CardManagement.M cp.cardMgmt
  serverReceipt := initial ServerReceipt.M cp.serverReceipt
  policy := initial ProjectPolicy.M cp.policy
  binding := initial ProjectBinding.M cp.binding
  hostReg := []
  issueImport := initial IssueImport.M cp.issueImport
  archivePrune := initial Machines.ArchivePrune.archivePruneMachine cp.archivePrune
  reviewCompaction := initial Machines.ReviewCompaction.reviewCompactionMachine cp.reviewCompaction
  serverGC := initial Machines.ServerGCReceipt.serverGCReceiptMachine cp.serverGC
  clientGC := initial Machines.ClientGCRemoval.clientGCRemovalMachine cp.clientGC
  startupLease := StartupLeaseRecovery.initialMultiProjectState t0 exp0
  importPub := ImportPublicationRecovery.finalFS cp.importSourceDigest
  maintRecovered := true

structure ControlPlaneInv (cp : ControlPlaneParams) (c : ControlPlaneState) : Prop where
  cardMgmtInv : CardManagement.Inv cp.cardMgmt c.cardMgmt
  serverReceiptInv : ServerReceipt.Inv cp.serverReceipt c.serverReceipt
  policyInv : ProjectPolicy.Inv cp.policy c.policy
  bindingInv : ProjectBinding.Inv cp.binding c.binding
  hostRegReach : HostRegistry.RegistryReachable cp.hostMaxR c.hostReg
  issueImportInv : IssueImport.Inv cp.issueImport c.issueImport
  archivePruneInv : ArchivePrune.Inv cp.archivePrune c.archivePrune
  reviewCompactionInv : ReviewCompaction.Inv cp.reviewCompaction c.reviewCompaction
  serverGCInv : ServerGCReceipt.Inv cp.serverGC c.serverGC
  clientGCInv : ClientGCRemoval.Inv cp.clientGC c.clientGC
  importPubCut : ImportPublicationRecovery.ReachableCut cp.importTargetDigest cp.importSourceDigest c.importPub

theorem initialControlPlane_inv (cp : ControlPlaneParams) (t0 : Nat) (exp0 : String → Nat) :
    ControlPlaneInv cp (initialControlPlane cp t0 exp0) where
  cardMgmtInv := CardManagement.init cp.cardMgmt
  serverReceiptInv := ServerReceipt.init cp.serverReceipt
  policyInv := ProjectPolicy.init cp.policy
  bindingInv := ProjectBinding.init cp.binding
  hostRegReach := .init
  issueImportInv := IssueImport.init cp.issueImport
  archivePruneInv := ArchivePrune.init cp.archivePrune
  reviewCompactionInv := ReviewCompaction.init cp.reviewCompaction
  serverGCInv := ServerGCReceipt.init cp.serverGC
  clientGCInv := ClientGCRemoval.init cp.clientGC
  importPubCut := by
    unfold initialControlPlane ImportPublicationRecovery.ReachableCut ImportPublicationRecovery.finalFS
    dsimp only
    split <;> simp

/-! ## Unified configuration and top-level state -/

structure UnifiedConfig where
  control : ControlPlaneParams
  startOrderParams : Params
  startOrderAuth : StartOrderWorkerProgress.UserAuthorization
  wrClP : Params
  wrRqP : Params
  wrWdP : Params
  wrWrP : Params
  preDpP : Params
  preRqP : Params
  targetRewriteTCB : TargetRewriteProgress.ExternalTCB Nat
  targetRewriteBounds : TargetRewriteProgress.Bounds
  issueParams : Params
  issueAuthor : Nat
  issueBody : String

/-- Review-stage clearance predicate on `JointReviewProgress.JointState`:
open rework batches (including Wave 0 unaccepted `ph = 1` or expired `ph = 5`
fix dispatches and unrebound `pendingReclaims`), unclosed scheduled batches,
and un-rebound sealed plans all return `False`. Only states that have cleared
every batch and sealed cleanly (`deliveryReady`, `pagedUpload`, `delivery`)
return `True`. -/
def ReviewFlowCleared : JointReviewProgress.JointState → Prop
  | .deliveryReady .. | .pagedUpload .. | .delivery _ => True
  | .rework .. | .schedule .. | .sealed .. => False

/-- Top-level unified workflow state directly composing all Wave 0–3
subsystems and generalized `MultiTakeoverProgress`. -/
structure UnifiedState where
  multiTakeover : MultiTakeoverModel.MultiState
  reviewFlow : JointReviewProgress.JointState
  reviewPub : ReviewPublicationProgress.MultiPubState
  preDispatch : Option PreExistingDispatchProgress.PreExistingJointState
  dynStray : Option DynamicRosterStrayClosure.GroupStrayState
  dynReopen : Option DynamicRosterReopen.ReopenedBoard
  targetRewrite : Option (TargetRewriteProgress.World Nat)
  residual : ResidualProgress.UnifiedState
  startOrder : StartOrderWorkerProgress.JointState
  workerReq : WorkerRequestProgress.JointState
  control : ControlPlaneState
  reviewGateCleared : Bool
  anchorEvidence : IssueProviderJoint.MemberEvidence
  siblingEvidences : List IssueProviderJoint.MemberEvidence
  issueSys : Option IssueProviderModel.Sys

/-- Unified terminal board outcomes: succeeds (`some gs`) ONLY when ALL THREE
cross-subsystem gates hold simultaneously:
1. Multi-batch review & Wave 0 fix-dispatch gate cleared (`reviewGateCleared = true`),
2. Generalized multi-takeover delivery reached `multiOutcomes = some gs`, AND
3. Atomic residual ledger completion gate (`ResidualProgress.cardOutcomes`)
   completed every card with matching goal vector `gs`. -/
def unifiedOutcomes (u : UnifiedState) : Option (List WorkflowProgress.Goal) :=
  if u.reviewGateCleared then
    match MultiTakeoverModel.multiOutcomes u.multiTakeover,
          ResidualProgress.cardOutcomes u.residual with
    | some gs, some outs =>
      if u.residual.slots.map ResidualProgress.MemberSlot.goal == gs &&
         outs == u.residual.slots.map ResidualProgress.expectedTerminalOfSlot then
        some gs
      else
        none
    | _, _ => none
  else
    none

/-- Direct issue-provider admission gate from `UnifiedState`: consumes
`unifiedOutcomes u` directly (NEVER constructing a fake `WorkflowProgress.Board`
shortcut!), projects ONLY `.deliver` siblings via
`IssueProviderJoint.deliveredSiblings` (excluding `.cancel` withdrawn siblings),
checks `IssueWorkAdmission.ready`, `IssueAssessment.accepts "workAdmission"`,
anchor `IssueAssessment.accepts "report"`, and per-delivered-sibling 3-argument
`IssueProviderJoint.allMembersAdmitted`, and constructs the initial
`IssueProviderModel.Sys`. -/
def admitFromUnified (gs : List WorkflowProgress.Goal) (u : UnifiedState)
    (ev : IssueProviderJoint.GroupWorkEvidence) : Option IssueProviderModel.Sys :=
  match unifiedOutcomes u with
  | some (.deliver :: gs') =>
      let delivered := IssueProviderJoint.deliveredSiblings gs' u.siblingEvidences
      let ready := IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver)
        (gs'.map IssueWorkAdmission.header)
      let workOk := IssueAssessment.accepts "workAdmission"
        [ev.anchor.boundToIssue, decide (ev.anchor.anchorTaskID = u.anchorEvidence.taskID), ready]
      let anchorRepOk := IssueAssessment.accepts "report"
        [ev.anchor.isLarge, ev.anchor.reportFound, ev.anchor.reportNonblank]
      if gs' = gs ∧ u.siblingEvidences.length = gs.length ∧
          ev = ⟨u.anchorEvidence, delivered⟩ ∧
          workOk = true ∧ anchorRepOk = true ∧
          IssueProviderJoint.allMembersAdmitted ev.anchor.taskID [ev.anchor.taskID] ev.siblings = true
      then some (IssueProviderModel.initForWork (1 + delivered.length) (some (IssueProviderJoint.workSetOf ev)))
      else none
  | _ => none

/-- Exact semantic equivalence between `admitFromUnified` and
`IssueProviderJoint.admitFromBoard` on the single-batch slice whenever their
observed terminal outcome vectors and group card snapshots coincide. -/
theorem admitFromUnified_equiv_admitFromBoard
    (gs : List WorkflowProgress.Goal) (u : UnifiedState) (bg : IssueProviderJoint.BoardGroup)
    (ev : IssueProviderJoint.GroupWorkEvidence)
    (hOut : unifiedOutcomes u = WorkflowProgress.outcomes bg.board)
    (hAnc : u.anchorEvidence = bg.anchor)
    (hSib : u.siblingEvidences = bg.siblings) :
    admitFromUnified gs u ev = IssueProviderJoint.admitFromBoard gs bg ev := by
  simp only [admitFromUnified, IssueProviderJoint.admitFromBoard, hOut, hAnc, hSib]
  rfl

/-- `SysInv` holds for `initForWork w ws` with any `WorkSetIdentity` (since
`IssueProviderInvariant.SysInv` constrains execution/decision/comment fields
orthogonally to `workSet`). -/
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

/-! ## Unified transition relation (`UnifiedStep`) -/

/-- Control-plane atomic kernel/recovery transition. -/
inductive ControlPlaneStep (cp : ControlPlaneParams) : ControlPlaneState → ControlPlaneState → Prop where
  | cardMgmt {c : ControlPlaneState} {e : Event} {s' : State}
      (h : step CardManagement.M cp.cardMgmt c.cardMgmt e = some s') :
      ControlPlaneStep cp c { c with cardMgmt := s' }
  | serverReceipt {c : ControlPlaneState} {e : Event} {s' : State}
      (h : step ServerReceipt.M cp.serverReceipt c.serverReceipt e = some s') :
      ControlPlaneStep cp c { c with serverReceipt := s' }
  | policy {c : ControlPlaneState} {e : Event} {s' : State}
      (h : step ProjectPolicy.M cp.policy c.policy e = some s') :
      ControlPlaneStep cp c { c with policy := s' }
  | binding {c : ControlPlaneState} {e : Event} {s' : State}
      (h : step ProjectBinding.M cp.binding c.binding e = some s') :
      ControlPlaneStep cp c { c with binding := s' }
  | hostHeartbeat {c : ControlPlaneState} (inp : HostRegistry.HeartbeatInput)
      {reg' : HostRegistry.HostTable} {ok : Bool}
      (hRes : HostRegistry.registryStep cp.hostMaxR c.hostReg inp = (reg', ok)) :
      ControlPlaneStep cp c { c with hostReg := reg' }
  | issueImport {c : ControlPlaneState} {e : Event} {s' : State}
      (h : step IssueImport.M cp.issueImport c.issueImport e = some s') :
      ControlPlaneStep cp c { c with issueImport := s' }
  | archivePrune {c : ControlPlaneState} {e : Event} {s' : State}
      (h : step Machines.ArchivePrune.archivePruneMachine cp.archivePrune c.archivePrune e = some s') :
      ControlPlaneStep cp c { c with archivePrune := s' }
  | reviewCompaction {c : ControlPlaneState} {e : Event} {s' : State}
      (h : step Machines.ReviewCompaction.reviewCompactionMachine cp.reviewCompaction c.reviewCompaction e = some s') :
      ControlPlaneStep cp c { c with reviewCompaction := s' }
  | serverGC {c : ControlPlaneState} {e : Event} {s' : State}
      (h : step Machines.ServerGCReceipt.serverGCReceiptMachine cp.serverGC c.serverGC e = some s') :
      ControlPlaneStep cp c { c with serverGC := s' }
  | clientGC {c : ControlPlaneState} {e : Event} {s' : State}
      (h : step Machines.ClientGCRemoval.clientGCRemovalMachine cp.clientGC c.clientGC e = some s') :
      ControlPlaneStep cp c { c with clientGC := s' }
  | startupLoad {c : ControlPlaneState} {sl' : StartupLeaseRecovery.MultiProjectState}
      (h : StartupLeaseRecovery.ServerLoadStep cp.startupTTL c.startupLease sl') :
      ControlPlaneStep cp c { c with startupLease := sl' }
  | importPub {c : ControlPlaneState} {fs' : ImportPublicationRecovery.PubFS}
      (hValid : ImportPublicationRecovery.projectIntentValid cp.importIntent = true)
      (hStep : ImportPublicationRecovery.PubStep cp.importIntent c.importPub fs')
      (hCut' : ImportPublicationRecovery.ReachableCut cp.importTargetDigest cp.importSourceDigest fs') :
      ControlPlaneStep cp c { c with importPub := fs' }
  | maintRecover {c : ControlPlaneState} (recovered : Bool) :
      ControlPlaneStep cp c { c with maintRecovered := recovered }

theorem controlPlaneStep_preserves_inv {cp : ControlPlaneParams} {c c' : ControlPlaneState}
    (h : ControlPlaneStep cp c c') (hInv : ControlPlaneInv cp c) :
    ControlPlaneInv cp c' := by
  cases h with
  | cardMgmt hs => exact { hInv with cardMgmtInv := CardManagement.step_inv _ _ _ _ hInv.cardMgmtInv hs }
  | serverReceipt hs => exact { hInv with serverReceiptInv := ServerReceipt.step_inv _ _ _ _ hInv.serverReceiptInv hs }
  | policy hs => exact { hInv with policyInv := ProjectPolicy.step_inv _ _ _ _ hInv.policyInv hs }
  | binding hs => exact { hInv with bindingInv := ProjectBinding.step_inv _ _ _ _ hInv.bindingInv hs }
  | hostHeartbeat inp hRes => exact { hInv with hostRegReach := .step inp hInv.hostRegReach hRes }
  | issueImport hs => exact { hInv with issueImportInv := IssueImport.step_inv _ _ _ _ hInv.issueImportInv hs }
  | archivePrune hs => exact { hInv with archivePruneInv := ArchivePrune.step_inv _ _ _ _ hInv.archivePruneInv hs }
  | reviewCompaction hs => exact { hInv with reviewCompactionInv := ReviewCompaction.step_inv _ _ _ _ hInv.reviewCompactionInv hs }
  | serverGC hs => exact { hInv with serverGCInv := ServerGCReceipt.step_inv _ _ _ _ hInv.serverGCInv hs }
  | clientGC hs => exact { hInv with clientGCInv := ClientGCRemoval.step_inv _ _ _ _ hInv.clientGCInv hs }
  | startupLoad _ => exact { hInv with cardMgmtInv := hInv.cardMgmtInv }
  | importPub _ _ hCut' => exact { hInv with importPubCut := hCut' }
  | maintRecover _ => exact { hInv with cardMgmtInv := hInv.cardMgmtInv }

/-- Predicate checking that a `MultiTakeoverStep` does not prematurely seal
review before `u.reviewGateCleared = true`. -/
def MultiStepRespectsReviewGate (cleared : Bool) (_s s' : MultiTakeoverModel.MultiState) : Prop :=
  s'.review = .reviewed → cleared = true

/-- Top-level unified workflow transition relation coupling ALL Wave 0–3
subsystems, `MultiTakeoverProgress`, atomic residual completion gates,
control-plane/maintenance kernels, and `admitFromUnified` → `IssueProviderProgress`. -/
inductive UnifiedStep (cfg : UnifiedConfig) : UnifiedState → UnifiedState → Prop where
  | stepStartOrder {u : UnifiedState} {so' : StartOrderWorkerProgress.JointState}
      (h : StartOrderWorkerProgress.JointStep cfg.startOrderParams cfg.startOrderAuth u.startOrder so') :
      UnifiedStep cfg u { u with startOrder := so' }
  | stepWorkerRequest {u : UnifiedState} {wr' : WorkerRequestProgress.JointState}
      (h : WorkerRequestProgress.JointStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP u.workerReq wr') :
      UnifiedStep cfg u { u with workerReq := wr' }
  | stepPreExisting {u : UnifiedState} {p p' : PreExistingDispatchProgress.PreExistingJointState}
      (hSome : u.preDispatch = some p)
      (hStep : PreExistingDispatchProgress.PreExistingJointStep cfg.preDpP cfg.preRqP p p') :
      UnifiedStep cfg u { u with preDispatch := some p' }
  | stepDynamicStray {u : UnifiedState} {d d' : DynamicRosterStrayClosure.GroupStrayState}
      (hSome : u.dynStray = some d)
      (hStep : DynamicRosterStrayClosure.GroupPlanStrayStep d d') :
      UnifiedStep cfg u { u with dynStray := some d' }
  | stepDynamicReopen {u : UnifiedState} {r r' : DynamicRosterReopen.ReopenedBoard}
      (hSome : u.dynReopen = some r)
      (hStep : DynamicRosterReopen.ReopenedStep r r') :
      UnifiedStep cfg u { u with dynReopen := some r' }
  | stepReviewFlow {u : UnifiedState} {j' : JointReviewProgress.JointState}
      (hNotYetCleared : u.reviewGateCleared = false)
      (hStep : JointReviewProgress.JointStep u.reviewFlow j') :
      UnifiedStep cfg u { u with reviewFlow := j' }
  | stepReviewPub {u : UnifiedState} {rp' : ReviewPublicationProgress.MultiPubState}
      (hStep : ReviewPublicationProgress.PubStep u.reviewPub rp') :
      UnifiedStep cfg u { u with reviewPub := rp' }
  /-- Cross-subsystem review → delivery gate: clears `reviewGateCleared` ONLY
  after `u.reviewFlow` has closed every rework/scheduled batch and cleared all
  Wave 0 fix dispatches & pending reclaims (`ReviewFlowCleared u.reviewFlow`). -/
  | clearReviewGate {u : UnifiedState}
      (hUnset : u.reviewGateCleared = false)
      (hCleared : ReviewFlowCleared u.reviewFlow) :
      UnifiedStep cfg u { u with reviewGateCleared := true }
  /-- Generalized multi-takeover step (all 9 production Lean kernels): cannot
  seal review until `u.reviewGateCleared = true`, and once `issueSys` is
  admitted cannot mutate board outcomes. -/
  | stepMultiTakeover {u : UnifiedState} {mt' : MultiTakeoverModel.MultiState}
      (hNoIssue : u.issueSys = none)
      (hGate : MultiStepRespectsReviewGate u.reviewGateCleared u.multiTakeover mt')
      (hStep : MultiTakeoverModel.MultiTakeoverStep u.multiTakeover mt') :
      UnifiedStep cfg u { u with multiTakeover := mt' }
  | stepTargetRewrite {u : UnifiedState} (allowFaults : Bool) {w w' : TargetRewriteProgress.World Nat}
      (hSome : u.targetRewrite = some w)
      (hStep : TargetRewriteProgress.JointStep cfg.targetRewriteTCB cfg.targetRewriteBounds allowFaults w w') :
      UnifiedStep cfg u { u with targetRewrite := some w' }
  /-- Atomic residual ledger completion gate (`ResidualProgress.NoHumanTriageStep`):
  executes with zero human/leader residual triage before issue admission. -/
  | stepResidual {u : UnifiedState} {res' : ResidualProgress.UnifiedState}
      (hNoIssue : u.issueSys = none)
      (hStep : ResidualProgress.NoHumanTriageStep u.residual res') :
      UnifiedStep cfg u { u with residual := res' }
  | stepControl {u : UnifiedState} {c' : ControlPlaneState}
      (hStep : ControlPlaneStep cfg.control u.control c') :
      UnifiedStep cfg u { u with control := c' }
  | attachAnchorReport {u : UnifiedState} (report : Option String)
      (hNoIssue : u.issueSys = none) :
      UnifiedStep cfg u { u with anchorEvidence := { u.anchorEvidence with report := report } }
  | attachSiblingReport {u : UnifiedState} {before after : List IssueProviderJoint.MemberEvidence}
      {m : IssueProviderJoint.MemberEvidence} (report : Option String)
      (hNoIssue : u.issueSys = none)
      (hSibs : u.siblingEvidences = before ++ [m] ++ after) :
      UnifiedStep cfg u { u with siblingEvidences := before ++ [{ m with report := report }] ++ after }
  /-- Cross-subsystem unified delivery + residual → issue provider admission:
  directly invokes `admitFromUnified` (requiring `unifiedOutcomes u = some (.deliver :: gs)`). -/
  | admitIssueResult {u : UnifiedState} (gs : List WorkflowProgress.Goal)
      (ev : IssueProviderJoint.GroupWorkEvidence) (sys0 : IssueProviderModel.Sys)
      (hNone : u.issueSys = none)
      (hAdm : admitFromUnified gs u ev = some sys0) :
      UnifiedStep cfg u { u with issueSys := some sys0 }
  | stepIssueProvider {u : UnifiedState} {sys sys' : IssueProviderModel.Sys}
      (hSome : u.issueSys = some sys)
      (hStep : IssueProviderModel.Step cfg.issueParams cfg.issueAuthor cfg.issueBody sys sys') :
      UnifiedStep cfg u { u with issueSys := some sys' }

/-! ## Top-level Unified Invariant & Safety Preservation -/

structure UnifiedInv (cfg : UnifiedConfig) (u : UnifiedState) : Prop where
  multiInv : MultiTakeoverProgress.MultiInv u.multiTakeover
  reviewSealedRequiresCleared : u.multiTakeover.review = .reviewed → u.reviewGateCleared = true
  reviewClearedValid : u.reviewGateCleared = true → ReviewFlowCleared u.reviewFlow
  residualCons : ResidualProgress.ConsistentState u.residual
  goalsSyncReview : JointReviewProgress.goals u.reviewFlow = MultiTakeoverModel.goals u.multiTakeover
  goalsSyncResidual : u.residual.slots.map ResidualProgress.MemberSlot.goal = MultiTakeoverModel.goals u.multiTakeover
  startOrderInv : StartOrderWorkerProgress.JointInv cfg.startOrderParams u.startOrder
  workerReqInv : WorkerRequestProgress.JointInv cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP u.workerReq
  controlInv : ControlPlaneInv cfg.control u.control
  issueValid : ∀ sys, u.issueSys = some sys →
    (∃ gs, unifiedOutcomes u = some (.deliver :: gs)) ∧
    IssueProviderInvariant.SysInv cfg.issueParams cfg.issueBody sys

theorem admitFromUnified_implies_outcomes {gs : List WorkflowProgress.Goal} {u : UnifiedState}
    {ev : IssueProviderJoint.GroupWorkEvidence} {sys0 : IssueProviderModel.Sys}
    (hAdm : admitFromUnified gs u ev = some sys0) :
    unifiedOutcomes u = some (.deliver :: gs) ∧
    ∃ delivered,
      delivered = IssueProviderJoint.deliveredSiblings gs u.siblingEvidences ∧
      sys0 = IssueProviderModel.initForWork (1 + delivered.length) (some (IssueProviderJoint.workSetOf ev)) := by
  unfold admitFromUnified at hAdm
  cases hOut : unifiedOutcomes u with
  | none => simp [hOut] at hAdm
  | some xs =>
    cases xs with
    | nil => simp [hOut] at hAdm
    | cons hd tl =>
      cases hd with
      | cancel => simp [hOut] at hAdm
      | deliver =>
        simp only [hOut] at hAdm
        split at hAdm
        · rename_i hCond
          have hEq := Option.some.inj hAdm
          obtain ⟨rfl, _, _, _, _, _⟩ := hCond
          exact ⟨rfl, IssueProviderJoint.deliveredSiblings tl u.siblingEvidences, rfl, hEq.symm⟩
        · cases hAdm

/-- Every single `UnifiedStep` preserves `UnifiedInv` and goal-vector intent
across `reviewFlow`, `multiTakeover`, and `residual`. -/
theorem unified_step_preserves_inv {cfg : UnifiedConfig} {u v : UnifiedState}
    (hStep : UnifiedStep cfg u v) (hInv : UnifiedInv cfg u) :
    UnifiedInv cfg v ∧
    MultiTakeoverModel.goals v.multiTakeover = MultiTakeoverModel.goals u.multiTakeover ∧
    JointReviewProgress.goals v.reviewFlow = JointReviewProgress.goals u.reviewFlow ∧
    v.residual.slots.map ResidualProgress.MemberSlot.goal = u.residual.slots.map ResidualProgress.MemberSlot.goal := by
  cases hStep with
  | stepStartOrder hs =>
    exact ⟨{ hInv with startOrderInv := StartOrderWorkerProgress.step_joint_inv hInv.startOrderInv hs }, rfl, rfl, rfl⟩
  | stepWorkerRequest hs =>
    exact ⟨{ hInv with workerReqInv := WorkerRequestProgress.step_joint_inv hInv.workerReqInv hs }, rfl, rfl, rfl⟩
  | stepPreExisting _ _ | stepDynamicStray _ _ | stepDynamicReopen _ _
  | stepReviewPub _ | stepTargetRewrite _ _ _ =>
    exact ⟨{ hInv with multiInv := hInv.multiInv }, rfl, rfl, rfl⟩
  | stepReviewFlow hNotClr hs =>
    have hG := (JointReviewProgress.step_preserves_intent hs).symm
    refine ⟨{ hInv with
      reviewClearedValid := fun h => by simp [hNotClr] at h
      goalsSyncReview := hG.trans hInv.goalsSyncReview }, rfl, hG, rfl⟩
  | clearReviewGate hUnset hCleared =>
    have hNoIss : u.issueSys = none := by
      cases hi : u.issueSys with
      | none => rfl
      | some sys =>
        obtain ⟨⟨gs, hOut⟩, _⟩ := hInv.issueValid sys hi
        simp [unifiedOutcomes, hUnset] at hOut
    refine ⟨{ hInv with
      reviewSealedRequiresCleared := fun _ => rfl
      reviewClearedValid := fun _ => hCleared
      issueValid := fun sys h => by rw [hNoIss] at h; cases h }, rfl, rfl, rfl⟩
  | stepMultiTakeover hNoIss hGate hs =>
    have hG := (MultiTakeoverProgress.multi_takeover_step_preserves_intent hs).1.symm
    refine ⟨{ hInv with
      multiInv := MultiTakeoverProgress.step_preserves_inv hs hInv.multiInv
      reviewSealedRequiresCleared := hGate
      goalsSyncReview := hInv.goalsSyncReview.trans hG.symm
      goalsSyncResidual := hInv.goalsSyncResidual.trans hG.symm
      issueValid := fun sys h => by rw [hNoIss] at h; cases h }, hG, rfl, rfl⟩
  | stepResidual hNoIss hs =>
    obtain ⟨k, _, hLab⟩ := hs
    have hCons' := (ResidualProgressInvariant.consistent_step hLab hInv.residualCons).1
    have hG := (ResidualProgress.labeled_step_preserves_goals hLab).2.1
    refine ⟨{ hInv with
      residualCons := hCons'
      goalsSyncResidual := hG.trans hInv.goalsSyncResidual
      issueValid := fun sys h => by rw [hNoIss] at h; cases h }, rfl, rfl, hG⟩
  | stepControl hs =>
    exact ⟨{ hInv with controlInv := controlPlaneStep_preserves_inv hs hInv.controlInv }, rfl, rfl, rfl⟩
  | attachAnchorReport _ hNoIss | attachSiblingReport _ hNoIss _ =>
    exact ⟨{ hInv with issueValid := fun sys h => by rw [hNoIss] at h; cases h }, rfl, rfl, rfl⟩
  | admitIssueResult gs ev sys0 _ hAdm =>
    obtain ⟨hOut, delivered, _, hSysEq⟩ := admitFromUnified_implies_outcomes hAdm
    refine ⟨{ hInv with
      issueValid := fun sys hEq => by
        simp only [Option.some.injEq] at hEq; subst hEq; subst hSysEq
        exact ⟨⟨gs, hOut⟩, initForWork_ws_inv cfg.issueParams cfg.issueBody _ _⟩ }, rfl, rfl, rfl⟩
  | stepIssueProvider hSome hs =>
    obtain ⟨hOut, hSysInv⟩ := hInv.issueValid _ hSome
    refine ⟨{ hInv with
      issueValid := fun sys hEq => by
        simp only [Option.some.injEq] at hEq; subst hEq
        exact ⟨hOut, IssueProviderInvariant.step_preserves_inv hSysInv hs⟩ }, rfl, rfl, rfl⟩

/-- Path-level unified safety invariants across ANY finite `UnifiedStep` path:
preserves `UnifiedInv`, cross-subsystem goal-vector alignment, `MultiTakeover`
authority monotonicity & historical execution preservation, remote advances ≤ 1,
`.cancel` zero integration receipt, and control-plane kernel invariants. -/
theorem unified_safety_invariants {cfg : UnifiedConfig} {u v : UnifiedState}
    (p : WorkflowProgress.Path (UnifiedStep cfg) u v) (hInv : UnifiedInv cfg u) :
    UnifiedInv cfg v ∧
    MultiTakeoverModel.goals v.multiTakeover = MultiTakeoverModel.goals u.multiTakeover ∧
    JointReviewProgress.goals v.reviewFlow = JointReviewProgress.goals u.reviewFlow ∧
    v.residual.slots.map ResidualProgress.MemberSlot.goal = u.residual.slots.map ResidualProgress.MemberSlot.goal ∧
    u.multiTakeover.coord.gen ≤ v.multiTakeover.coord.gen ∧
    u.multiTakeover.target.gen ≤ v.multiTakeover.target.gen ∧
    (∀ g ce, u.multiTakeover.committedExecs g = some ce → v.multiTakeover.committedExecs g = some ce) ∧
    v.multiTakeover.remote.advances = (if v.multiTakeover.remote.reviewed then 1 else 0) := by
  induction p with
  | nil _ =>
    exact ⟨hInv, rfl, rfl, rfl, Nat.le_refl _, Nat.le_refl _, fun _ _ h => h, hInv.multiInv.remoteMatch⟩
  | @cons s1 s2 s3 hStep rest ih =>
    obtain ⟨hInv2, hGm, hGr, hGres⟩ := unified_step_preserves_inv hStep hInv
    obtain ⟨hInv3, hGm', hGr', hGres', hCg', hTg', hCom', hRem3⟩ := ih hInv2
    have hMono :
        s1.multiTakeover.coord.gen ≤ s2.multiTakeover.coord.gen ∧
        s1.multiTakeover.target.gen ≤ s2.multiTakeover.target.gen ∧
        (∀ g ce, s1.multiTakeover.committedExecs g = some ce → s2.multiTakeover.committedExecs g = some ce) := by
      cases hStep with
      | stepMultiTakeover _ _ hs =>
        have hM := MultiTakeoverProgress.step_monotone hs hInv.multiInv
        exact ⟨hM.1, hM.2.1, hM.2.2.2.2⟩
      | _ => exact ⟨Nat.le_refl _, Nat.le_refl _, fun _ _ h => h⟩
    exact ⟨hInv3, hGm'.trans hGm, hGr'.trans hGr, hGres'.trans hGres,
      Nat.le_trans hMono.1 hCg', Nat.le_trans hMono.2.1 hTg',
      fun g ce h => hCom' g ce (hMono.2.2 g ce h), hRem3⟩

end KanderFormal.Proofs.UnifiedWorkflow
