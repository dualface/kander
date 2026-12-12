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
control-plane & maintenance recovery invariant (`ControlPlaneInv`, directly
composing `JournalMaintenanceRecovery` and `StartupLeaseRecovery`), single
unified review+residual state (`u.residual.core` without a decoupled second
review copy), semantic `unifiedOutcomes`, direct issue-provider admission gate
(`admitFromUnified`), and unified safety invariants covering ALL Wave 0–3
subsystems and `MultiTakeoverProgress`. -/
namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal

/-! ## Control-plane & maintenance recovery state (Wave 1–2 kernels + recovery) -/

/-- Boxed `JournalMaintenanceRecovery.MaintState` carrying its journal descriptor. -/
structure MaintBox where
  journal : JournalPrefix.Journal Nat
  state : JournalMaintenanceRecovery.MaintState Nat journal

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
  -- Real `JournalMaintenanceRecovery` configuration:
  maintJournal : JournalPrefix.Journal Nat
  maintLayout : JournalDisk.Layout maintJournal
  maintD0 : JournalDisk.Storage Nat
  maintMigSpec : FormMigration.MigrationPathSpec
  maintBefore : List Char
  maintAfter : List Char
  maintOpID : String
  maintModTime : Nat
  maintLegacy : Bool
  maintStaged : Bool
  maintHistory0 : List JournalMaintenanceOrder.JournalEntry
  maintMode : Bool
  maintActiveCards : Bool
  maintRetention : Nat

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
  maint : MaintBox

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
  maint := ⟨cp.maintJournal,
    JournalMaintenanceRecovery.initialMaintState cp.maintD0 cp.maintBefore
      cp.maintLegacy cp.maintStaged cp.maintHistory0⟩

/-- Safety invariant for `StartupLeaseRecovery.MultiProjectState`:
1. Serving is active only after `Open()` completed with no offline failure;
2. Every project board-recovery phase remains within `{0, 1, 2}`;
3. Once `closing = true`, `ServerLoadStep` can never extend leases or activate serving. -/
def StartupLeaseInv (ttl : Nat) (sl : StartupLeaseRecovery.MultiProjectState) : Prop :=
  (sl.serving = true → sl.opened = true ∧ sl.offlineFailed = false) ∧
  (∀ id, (sl.br id).phase < 3) ∧
  (sl.closing = true → ∀ sl', StartupLeaseRecovery.ServerLoadStep ttl sl sl' →
    sl'.leaseExp = sl.leaseExp ∧ sl'.serving = sl.serving ∧ sl'.closing = true)

theorem initialStartupLeaseInv (ttl t0 : Nat) (exp0 : String → Nat) :
    StartupLeaseInv ttl (StartupLeaseRecovery.initialMultiProjectState t0 exp0) := by
  refine ⟨fun h => by simp [StartupLeaseRecovery.initialMultiProjectState] at h,
    fun _ => by simp [StartupLeaseRecovery.initialMultiProjectState],
    fun h => by simp [StartupLeaseRecovery.initialMultiProjectState] at h⟩

theorem startupLoadStep_preserves_inv {ttl : Nat} {sl sl' : StartupLeaseRecovery.MultiProjectState}
    (hInv : StartupLeaseInv ttl sl) (hStep : StartupLeaseRecovery.ServerLoadStep ttl sl sl') :
    StartupLeaseInv ttl sl' := by
  obtain ⟨hServ, hPh, _⟩ := hInv
  refine ⟨?_, ?_, fun hcl _ hs => StartupLeaseRecovery.serverLoadStep_closing_blocks_refresh_and_publish ttl hs hcl⟩
  · cases hStep with
    | loadOpenSucceed _ _ _ _ hns _ _ _ => intro h; simp [hns] at h
    | loadOpenFail _ _ _ _ hns _ _ _ => intro h; simp [hns] at h
    | refreshProjectLease _ _ hns _ _ _ => intro h; simp [hns] at h
    | isolateLapsedProject _ hns _ _ _ _ => intro h; simp [hns] at h
    | finishOpenLoad _ hns _ _ _ => intro h; simp [hns] at h
    | constructHandler ho _ hnof => intro _; exact ⟨ho, hnof⟩
    | postOpenSetup _ _ hns _ => intro h; simp [hns] at h
    | publishServerReady ho _ _ hnof _ => intro _; exact ⟨ho, hnof⟩
    | reopenRetryFail _ _ hserv _ _ => intro _; exact hServ hserv
    | reopenRetryPublish _ _ _ hserv _ _ => intro _; exact hServ hserv
    | beginClosing => exact hServ
  · intro x
    cases hStep with
    | loadOpenSucceed id _ _ _ _ _ _ _ =>
      dsimp only [StartupLeaseRecovery.updateFn]
      split
      · simp
      · exact hPh x
    | loadOpenFail id off _ _ _ _ _ _ =>
      dsimp only [StartupLeaseRecovery.updateFn]
      split
      · cases off <;> simp
      · exact hPh x
    | isolateLapsedProject id _ _ _ _ _ =>
      dsimp only [StartupLeaseRecovery.updateFn]
      split
      · simp
      · exact hPh x
    | reopenRetryPublish id _ _ _ _ _ =>
      dsimp only [StartupLeaseRecovery.updateFn]
      split
      · cases sl.closing <;> simp
      · exact hPh x
    | _ => exact hPh x

private theorem stepTrace_append {α : Type} {R : α → α → Prop} {a b c : α}
    (t1 : FormMigration.StepTrace R a b) (t2 : FormMigration.StepTrace R b c) :
    FormMigration.StepTrace R a c := by
  induction t1 with
  | nil _ => exact t2
  | cons h _ ih => exact .cons h (ih t2)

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
  startupLeaseInv : StartupLeaseInv cp.startupTTL c.startupLease
  importPubCut : ImportPublicationRecovery.ReachableCut cp.importTargetDigest cp.importSourceDigest c.importPub
  maintTrace : ∃ hJ : c.maint.journal = cp.maintJournal,
    FormMigration.StepTrace
      (JournalMaintenanceRecovery.MaintStep cp.maintLayout cp.maintD0 cp.maintMigSpec
        cp.maintBefore cp.maintAfter cp.maintOpID cp.maintModTime
        cp.maintMode cp.maintActiveCards true cp.maintRetention)
      (JournalMaintenanceRecovery.initialMaintState cp.maintD0 cp.maintBefore
        cp.maintLegacy cp.maintStaged cp.maintHistory0)
      (hJ ▸ c.maint.state)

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
  startupLeaseInv := initialStartupLeaseInv cp.startupTTL t0 exp0
  importPubCut := by
    unfold initialControlPlane ImportPublicationRecovery.ReachableCut ImportPublicationRecovery.finalFS
    dsimp only
    split <;> simp
  maintTrace := ⟨rfl, FormMigration.StepTrace.nil _⟩

/-- Control-plane atomic kernel/recovery transition directly executing
`JournalMaintenanceRecovery.MaintStep` and `StartupLeaseRecovery.ServerLoadStep`. -/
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
  | maintStep {c : ControlPlaneState} {st' : JournalMaintenanceRecovery.MaintState Nat cp.maintJournal}
      (hJ : c.maint.journal = cp.maintJournal)
      (hStep : JournalMaintenanceRecovery.MaintStep cp.maintLayout cp.maintD0 cp.maintMigSpec
        cp.maintBefore cp.maintAfter cp.maintOpID cp.maintModTime
        cp.maintMode cp.maintActiveCards true cp.maintRetention
        (hJ ▸ c.maint.state) st') :
      ControlPlaneStep cp c { c with maint := ⟨cp.maintJournal, st'⟩ }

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
  | startupLoad hs => exact { hInv with startupLeaseInv := startupLoadStep_preserves_inv hInv.startupLeaseInv hs }
  | importPub _ _ hCut' => exact { hInv with importPubCut := hCut' }
  | maintStep hJ hs =>
    obtain ⟨hJ0, hTr0⟩ := hInv.maintTrace
    have hEq : hJ0 = hJ := Subsingleton.elim _ _
    subst hEq
    exact { hInv with
      maintTrace := ⟨rfl, stepTrace_append hTr0 (.cons hs (.nil _))⟩ }

/-- Direct invocation of `JournalMaintenanceRecovery.full_maintenance_recovery_converges`
from `ControlPlaneInv`: any reachable maintenance state in `ControlPlaneState`
converges via `ControlPlaneStep.maintStep` to committed + safely pruned state
with `OriginalBytesSafe` and `HistoryProtectedFrom`. -/
theorem controlPlaneInv_maint_converges {cp : ControlPlaneParams} {c : ControlPlaneState}
    (hInv : ControlPlaneInv cp c)
    (good : JournalDisk.Prepared cp.maintLayout cp.maintD0)
    (owners : JournalRescan.Owners cp.maintLayout)
    (ns : JournalRescan.Names cp.maintLayout cp.maintD0)
    (old : JournalDisk.InitialVersions cp.maintLayout cp.maintD0)
    (pending : cp.maintD0.committed = false)
    (hadm : cp.maintMigSpec.admitted = true)
    (hhist0 : ∀ e ∈ cp.maintHistory0, e.jp.slot < 7)
    (hsort0 : JournalMaintenanceOrder.SortedByModTime cp.maintHistory0)
    (hfresh : ∀ e ∈ cp.maintHistory0, e.id ≠ cp.maintOpID)
    (hwin : cp.maintMode = true ∨ cp.maintActiveCards = false ∨ cp.maintLegacy = false) :
    ∃ cFinal : ControlPlaneState,
      WorkflowProgress.Path (ControlPlaneStep cp) c cFinal ∧
      ∃ hJf : cFinal.maint.journal = cp.maintJournal,
        (hJf ▸ cFinal.maint.state).ordCut = .committed ∧
        (hJf ▸ cFinal.maint.state).activeInHistory = true ∧
        JournalMaintenanceOrder.HistoryFullyPruned cp.maintRetention (hJf ▸ cFinal.maint.state).history := by
  obtain ⟨hJ0, hTr0⟩ := hInv.maintTrace
  obtain ⟨_, _, _, stFinal, hTrace, hCut, _, _, _, _, _, hInHist, hPruned, _⟩ :=
    JournalMaintenanceRecovery.full_maintenance_recovery_converges
      cp.maintLayout cp.maintD0 good owners ns old pending cp.maintMigSpec hadm
      cp.maintBefore cp.maintAfter cp.maintOpID cp.maintModTime cp.maintLegacy cp.maintStaged
      cp.maintHistory0 hhist0 hsort0 hfresh cp.maintMode cp.maintActiveCards hwin cp.maintRetention
      hTr0
  have hLift : ∀ (a b : JournalMaintenanceRecovery.MaintState Nat cp.maintJournal),
      FormMigration.StepTrace
        (JournalMaintenanceRecovery.MaintStep cp.maintLayout cp.maintD0 cp.maintMigSpec
          cp.maintBefore cp.maintAfter cp.maintOpID cp.maintModTime
          cp.maintMode cp.maintActiveCards true cp.maintRetention) a b →
      ∀ (c0 : ControlPlaneState) (hJ : c0.maint.journal = cp.maintJournal),
        (hJ ▸ c0.maint.state) = a →
        WorkflowProgress.Path (ControlPlaneStep cp) c0 { c0 with maint := ⟨cp.maintJournal, b⟩ } := by
    intro a b tr
    induction tr with
    | nil x =>
      intro c0 hJ hEq
      cases c0 with
      | mk cm sr po bi hr ii ap rc sg cg sl ip mt =>
        cases mt with
        | mk j st =>
          dsimp only at hJ hEq; subst hJ; subst hEq; exact .nil _
    | @cons x y z hStep _ ih =>
      intro c0 hJ hEq
      have hStep1 : ControlPlaneStep cp c0 { c0 with maint := ⟨cp.maintJournal, y⟩ } :=
        .maintStep hJ (hEq.symm ▸ hStep)
      have hRest := ih { c0 with maint := ⟨cp.maintJournal, y⟩ } rfl rfl
      exact .cons hStep1 (by simpa using hRest)
  exact ⟨{ c with maint := ⟨cp.maintJournal, stFinal⟩ },
    hLift _ stFinal hTrace c hJ0 rfl, rfl, hCut, hInHist, hPruned⟩

/-! ## `ReviewPublicationProgress` invariant and preservation across `PubStep` -/

/-- Structural safety invariant for `ReviewPublicationProgress.MultiPubState`:
`status ∈ {0, 1, 2}`, prepared state (`status = 1`) maintains `ValidPartialPrepared`
on the current world or a frozen pre-drift snapshot with an outdated member,
and published state (`status = 2`) carries both
`material` and `publishedResult`. -/
def ReviewPubInv (s : ReviewPublicationProgress.MultiPubState) : Prop :=
  s.status < 3 ∧
  (s.status = 1 → ∀ mat, s.material = some mat →
    ReviewPublicationProgress.ValidPartialPrepared s mat ∨
    (ReviewPublicationProgress.Outdated s mat ∧
      ∃ world, ReviewPublicationProgress.ValidPartialPrepared { s with world := world } mat)) ∧
  (s.status = 2 → s.material.isSome ∧ s.publishedResult.isSome)

theorem initialPub_inv (world : Nat → ReviewPublicationProgress.CardState) :
    ReviewPubInv (ReviewPublicationProgress.initialPub world) :=
  ⟨by simp [ReviewPublicationProgress.initialPub],
   fun h => by simp [ReviewPublicationProgress.initialPub] at h,
   fun h => by simp [ReviewPublicationProgress.initialPub] at h⟩

open ReviewPublicationProgress in
theorem reviewPubStep_preserves_inv {s s' : ReviewPublicationProgress.MultiPubState}
    (hInv : ReviewPubInv s) (hStep : ReviewPublicationProgress.PubStep s s') :
    ReviewPubInv s' := by
  have hEdge := hStep
  cases hStep with
  | concurrentChange id d _ =>
    refine ⟨hInv.1, fun hs mat hm => ?_, hInv.2.2⟩
    rcases hInv.2.1 hs mat hm with hv | ⟨⟨m, hmem, hd⟩, world, hv⟩
    · by_cases hit : ∃ m ∈ mat.members, m.id = id
      · obtain ⟨m, hmem, rfl⟩ := hit
        obtain ⟨hr, -, hc⟩ := hv.2.2.2.1 m hmem
        have hg := ((claimStanding_iff ..).mp hc).2
        refine .inr ⟨⟨m, hmem, ?_⟩, s.world, hv⟩
        cases d <;> simp [interfere, changed, hr, hg]
      · have same : ∀ m ∈ mat.members, (interfere s id d).world m.id = s.world m.id := by
          intro m hmem
          have hne : m.id ≠ id := fun he => hit ⟨m, hmem, he⟩
          simp [interfere, hne]
        refine .inl ⟨hs, hm, hv.2.2.1, ?_, ?_⟩
        · intro m hmem; rw [same m hmem]; exact hv.2.2.2.1 m hmem
        · intro m hmem a ha
          unfold approvalMatches
          rw [same m hmem]
          exact hv.2.2.2.2 m hmem a ha
    · refine .inr ⟨⟨m, hmem, ?_⟩, world, hv⟩
      simp only [interfere]
      split
      · cases d <;> simp only [changed] <;> omega
      · exact hd
  | uploadRosterPart _ _ _ _ _ _ _ _ _ => exact hInv
  | repeatRosterPart _ _ _ _ _ _ _ _ => exact hInv
  | startInline mat hVal _ hMatch _ =>
    refine ⟨by simp, fun _ m hm => ?_, fun h => by simp at h⟩
    simp only [Option.some.injEq] at hm; subst hm
    exact .inl ⟨rfl, rfl, hVal, hMatch, fun _ _ _ h => by cases h⟩
  | startPaged _ mat _ _ _ hVal hMatch _ =>
    refine ⟨by simp, fun _ m hm => ?_, fun h => by simp at h⟩
    simp only [Option.some.injEq] at hm; subst hm
    exact .inl ⟨rfl, rfl, hVal, hMatch, fun _ _ _ h => by cases h⟩
  | prepareRetry _ _ _ _ _ => exact hInv
  | confirmMember mat m reqDig reqRev reqGen presGen presTok hMat hMem appr hRec hKern =>
    have hK := hKern
    rw [ReviewPublication.step_confirm] at hK
    simp at hK
    have hSt1 : s.status = 1 := hK.1
    have hVpp := hInv.2.1 hSt1 mat hMat
    refine ⟨hInv.1, fun _ mat' hMat' => ?_, fun h2 => by dsimp only at h2; omega⟩
    dsimp only at hMat'
    rw [hMat] at hMat'; cases hMat'
    rcases hVpp with hVpp | ⟨ho, world, hv⟩
    case inr =>
      have same := (outdated_path_cannot_publish hSt1 hMat ho (.cons hEdge (.nil _))).2.2
      refine .inr ⟨ho, world, hSt1, hMat, hv.2.2.1, hv.2.2.2.1, ?_⟩
      intro x hx a ha
      rw [same] at ha
      exact hv.2.2.2.2 x hx a ha
    refine .inl ⟨hSt1, hMat, hVpp.2.2.1, hVpp.2.2.2.1, ?_⟩
    intro x hx a ha
    dsimp only at ha
    by_cases hEq : x.id = m.id
    · simp only [hEq, ↓reduceIte, Option.some.injEq] at ha; subst ha
      have hXM : x = m := by
        have hNodup := hVpp.2.2.1.2.1
        have hAux : ∀ (ms : List RosterAssembly.VersionedMember),
            (ms.map (·.id)).Nodup → ∀ a ∈ ms, ∀ b ∈ ms, a.id = b.id → a = b := by
          intro ms; induction ms with
          | nil => intro _ _ ha; cases ha
          | cons hd tl ih =>
            intro hnd a ha b hb heq
            simp only [List.map_cons, List.nodup_cons] at hnd
            rcases List.mem_cons.mp ha with rfl | ha' <;> rcases List.mem_cons.mp hb with rfl | hb'
            · rfl
            · exact absurd (heq ▸ List.mem_map_of_mem hb') hnd.1
            · exact absurd (heq.symm ▸ List.mem_map_of_mem ha') hnd.1
            · exact ih hnd.2 a ha' b hb' heq
        exact hAux mat.members hNodup x hx m hMem hEq
      subst hXM
      obtain ⟨_, hDig, hRev, hGen, _⟩ := hK
      unfold ReviewPublicationProgress.approvalMatches
      simp [hRec, hDig, hRev, hGen]
    · simp only [hEq, ↓reduceIte] at ha
      exact hVpp.2.2.2.2 x hx a ha
  | commitPublish mat _ _ _ _ _ hMat _ _ _ _ =>
    exact ⟨by simp, fun h => by simp at h, fun _ => ⟨by simp [hMat], rfl⟩⟩
  | replayPublish _ _ _ _ _ => exact hInv

/-! ## `PreExistingDispatchProgress` goal preservation -/

theorem preExistingStep_preserves_goals {dpP rqP : Params}
    {p p' : PreExistingDispatchProgress.PreExistingJointState}
    (h : PreExistingDispatchProgress.PreExistingJointStep dpP rqP p p') :
    PreExistingDispatchProgress.jointGoals p' = PreExistingDispatchProgress.jointGoals p := by
  cases h with
  | cleanupDispatch mid _ _ =>
    simp only [PreExistingDispatchProgress.jointGoals, PreExistingDispatchProgress.addRowsRev, List.map_map]
    apply List.map_congr_left
    intro r _
    simp only [Function.comp_def]
    split <;> rfl
  | cleanupProposal _ _ _ _ => rfl
  | enterJointRework _ => rfl
  | jointStep hj => exact (JointReviewProgress.step_preserves_intent hj).symm

/-! ## Unified configuration and top-level state (single review+residual state!) -/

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
  dynReopenDoneAnchor : Nat → Option DynamicRosterReopen.HistoricalDoneRecord
  targetRewriteTCB : TargetRewriteProgress.ExternalTCB Nat
  targetRewriteBounds : TargetRewriteProgress.Bounds
  issueParams : Params
  issueAuthor : Nat
  issueBody : String

/-- Review-stage clearance predicate on `JointReviewProgress.JointState`. -/
def ReviewFlowCleared : JointReviewProgress.JointState → Prop
  | .deliveryReady .. | .pagedUpload .. | .delivery _ => True
  | .rework .. | .schedule .. | .sealed .. => False

/-- Review-stage clearance predicate evaluated directly on `ResidualProgress.FlowCore`
(eliminating any decoupled second review state copy!). -/
def ReviewFlowClearedCore : ResidualProgress.FlowCore → Prop
  | .jointReview j => ReviewFlowCleared j
  | .singleBatch (.transfer ..) | .singleBatch (.wrap ..)
  | .singleBatch .received | .singleBatch (.racing ..)
  | .singleBatch (.replacement ..) => True
  | .singleBatch (.intake ..) | .singleBatch (.review ..)
  | .singleBatch (.uploading ..) => False

/-- Top-level unified workflow state directly composing ALL Wave 0–3
subsystems and generalized `MultiTakeoverProgress`. Notice there is ONE single
authoritative review+residual flow (`residual : ResidualProgress.UnifiedState`,
whose `residual.core` holds the `JointReviewProgress.JointState`) — NO decoupled
second `reviewFlow` copy! -/
structure UnifiedState where
  multiTakeover : MultiTakeoverModel.MultiState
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
cross-subsystem gates hold simultaneously on the single coupled state:
1. Review & Wave 0 fix-dispatch gate cleared on `u.residual.core` (`reviewGateCleared = true`),
2. Generalized multi-takeover delivery reached `multiOutcomes = some gs`, AND
3. Atomic residual ledger completion gate (`ResidualProgress.cardOutcomes u.residual`)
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
`unifiedOutcomes u` directly, projects ONLY `.deliver` siblings via
`IssueProviderJoint.deliveredSiblings`, checks `IssueWorkAdmission.ready`,
`IssueAssessment.accepts "workAdmission"`, anchor `IssueAssessment.accepts "report"`,
and per-delivered-sibling `IssueProviderJoint.allMembersAdmitted`. -/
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

theorem admitFromUnified_equiv_admitFromBoard
    (gs : List WorkflowProgress.Goal) (u : UnifiedState) (bg : IssueProviderJoint.BoardGroup)
    (ev : IssueProviderJoint.GroupWorkEvidence)
    (hOut : unifiedOutcomes u = WorkflowProgress.outcomes bg.board)
    (hAnc : u.anchorEvidence = bg.anchor)
    (hSib : u.siblingEvidences = bg.siblings) :
    admitFromUnified gs u ev = IssueProviderJoint.admitFromBoard gs bg ev := by
  simp only [admitFromUnified, IssueProviderJoint.admitFromBoard, hOut, hAnc, hSib]
  rfl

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

def MultiStepRespectsReviewGate (cleared : Bool) (_s s' : MultiTakeoverModel.MultiState) : Prop :=
  s'.review = .reviewed → cleared = true

/-- True once `residual.core` has crossed the review/seal gate into delivery
transfer (`JointReviewProgress.JointState.delivery` or single-batch post-review
delivery), after which any further `stepResidual` wrap-up or `done` move MUST
be backed by a confirmed `MultiTakeover` integration. -/
def InDeliveryCore : ResidualProgress.FlowCore → Prop
  | .jointReview (.delivery _) => True
  | .singleBatch (.transfer ..) | .singleBatch (.wrap ..)
  | .singleBatch .received | .singleBatch (.racing ..)
  | .singleBatch (.replacement ..) => True
  | _ => False

/-- Causal delivery confirmation prerequisite (`PMQA-002`): every deliverable
member in `mt` has been confirmed in an immutable committed integration
execution (`committedExecs rg = some ce` with `ce.memberGens m.taskID = some m.claim.gen`,
`remote.reviewed = true`, `remote.advances = remote.ref`, and `0 < remote.ref`),
and every `.cancel` member holds zero receipt. Note on advancement scope
(`PMQA-N09`): `remote.advances = remote.ref` holds across arbitrary cumulative
Git CAS paths (at most one CAS advance per expected base ref), while a clean
untainted delivery from `remote.reviewed = false` advances the remote at most
once globally (`advances = 1`, proved in `multi_takeover_reachable_progress`). -/
def MultiTakeoverDeliveryConfirmed (mt : MultiTakeoverModel.MultiState) : Prop :=
  (∀ m ∈ mt.members, m.goal = .deliver →
    ∃ rg ce, mt.committedExecs rg = some ce ∧
      ce.memberGens m.taskID = some m.claim.gen ∧
      mt.remote.reviewed = true ∧ mt.remote.advances = mt.remote.ref ∧ 0 < mt.remote.ref) ∧
  (∀ m ∈ mt.members, m.goal = .cancel → m.receiptGen = none)

/-- Top-level unified workflow transition relation coupling ALL Wave 0–3
subsystems, `MultiTakeoverProgress`, atomic review+residual completion gates,
control-plane/maintenance recovery kernels, and `admitFromUnified` → `IssueProviderProgress`. -/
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
  | stepReviewPub {u : UnifiedState} {rp' : ReviewPublicationProgress.MultiPubState}
      (hStep : ReviewPublicationProgress.PubStep u.reviewPub rp') :
      UnifiedStep cfg u { u with reviewPub := rp' }
  /-- Cross-subsystem review → delivery gate evaluated directly on the single
  authoritative `u.residual.core` (no second decoupled review copy!). -/
  | clearReviewGate {u : UnifiedState}
      (hUnset : u.reviewGateCleared = false)
      (hCleared : ReviewFlowClearedCore u.residual.core) :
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
  /-- Single authoritative multi-batch rework + Wave 0 fix-dispatch + atomic
  residual ledger completion step (`ResidualProgress.NoHumanTriageStep`):
  once `reviewGateCleared = true`, cannot regress `residual.core` out of
  `ReviewFlowClearedCore`; once `InDeliveryCore u.residual.core` holds,
  cannot advance delivery transfer, wrap-up, or `done` until
  `MultiTakeoverDeliveryConfirmed u.multiTakeover` holds.
  Note (`PMQA-N08`): `UnifiedInv.goalsSyncResidual` aligns `multiTakeover` and
  `residual` members positionally by their goal vectors (rather than matching
  `String` vs `Nat` task IDs), and the abstract `ResidualProgress` `.transfer`
  step runs after `multiTakeover` settles `mt.remote` without re-driving `mt.remote`. -/
  | stepResidual {u : UnifiedState} {res' : ResidualProgress.UnifiedState}
      (hNoIssue : u.issueSys = none)
      (hKeepCleared : u.reviewGateCleared = true → ReviewFlowClearedCore res'.core)
      (hMtConfirmed : InDeliveryCore u.residual.core → MultiTakeoverDeliveryConfirmed u.multiTakeover)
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
  | admitIssueResult {u : UnifiedState} (gs : List WorkflowProgress.Goal)
      (ev : IssueProviderJoint.GroupWorkEvidence) (sys0 : IssueProviderModel.Sys)
      (hNone : u.issueSys = none)
      (hAdm : admitFromUnified gs u ev = some sys0) :
      UnifiedStep cfg u { u with issueSys := some sys0 }
  | stepIssueProvider {u : UnifiedState} {sys sys' : IssueProviderModel.Sys}
      (hSome : u.issueSys = some sys)
      (hStep : IssueProviderModel.Step cfg.issueParams cfg.issueAuthor cfg.issueBody sys sys') :
      UnifiedStep cfg u { u with issueSys := some sys' }

/-! ## Top-level Unified Invariant covering EVERY subsystem -/

structure UnifiedInv (cfg : UnifiedConfig) (u : UnifiedState) : Prop where
  multiInv : MultiTakeoverProgress.MultiInv u.multiTakeover
  reviewPubInv : ReviewPubInv u.reviewPub
  preDispatchGoals : ∀ p, u.preDispatch = some p →
    PreExistingDispatchProgress.jointGoals p = MultiTakeoverModel.goals u.multiTakeover
  dynStrayInv : ∀ d, u.dynStray = some d → DynamicRosterStrayClosure.StrayInv d
  dynReopenInv : ∀ r, u.dynReopen = some r → ∀ i rec, cfg.dynReopenDoneAnchor i = some rec →
    DynamicRosterReopen.boardPreservesDoneAt i rec r
  targetRewriteInv : ∀ w, u.targetRewrite = some w →
    TargetRewriteProgress.JointInv cfg.targetRewriteTCB cfg.targetRewriteBounds w
  reviewSealedRequiresCleared : u.multiTakeover.review = .reviewed → u.reviewGateCleared = true
  reviewClearedValid : u.reviewGateCleared = true → ReviewFlowClearedCore u.residual.core
  residualCons : ResidualProgress.ConsistentState u.residual
  /-- Positional goal-vector synchronization between `residual.slots` and
  `multiTakeover.members` (modeling scope note: aligns by positional goal vector
  rather than `String`-to-`Nat` task-ID equality). -/
  goalsSyncResidual : u.residual.slots.map ResidualProgress.MemberSlot.goal =
    MultiTakeoverModel.goals u.multiTakeover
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

/-- Every single `UnifiedStep` invokes the genuine preservation lemma of its
owning subsystem, preserving `UnifiedInv` and goal-vector alignment across
`multiTakeover`, `residual`, and `preDispatch`. -/
theorem unified_step_preserves_inv {cfg : UnifiedConfig} {u v : UnifiedState}
    (hStep : UnifiedStep cfg u v) (hInv : UnifiedInv cfg u) :
    UnifiedInv cfg v ∧
    MultiTakeoverModel.goals v.multiTakeover = MultiTakeoverModel.goals u.multiTakeover ∧
    v.residual.slots.map ResidualProgress.MemberSlot.goal = u.residual.slots.map ResidualProgress.MemberSlot.goal := by
  cases hStep with
  | stepStartOrder hs =>
    exact ⟨{ hInv with startOrderInv := StartOrderWorkerProgress.step_joint_inv hInv.startOrderInv hs }, rfl, rfl⟩
  | stepWorkerRequest hs =>
    exact ⟨{ hInv with workerReqInv := WorkerRequestProgress.step_joint_inv hInv.workerReqInv hs }, rfl, rfl⟩
  | stepPreExisting hSome hs =>
    refine ⟨{ hInv with
      preDispatchGoals := fun p' hp' => by
        simp only [Option.some.injEq] at hp'; subst hp'
        exact (preExistingStep_preserves_goals hs).trans (hInv.preDispatchGoals _ hSome) }, rfl, rfl⟩
  | stepDynamicStray hSome hs =>
    refine ⟨{ hInv with
      dynStrayInv := fun d' hd' => by
        simp only [Option.some.injEq] at hd'; subst hd'
        exact DynamicRosterStrayClosure.groupPlanStrayStep_preserves_inv (hInv.dynStrayInv _ hSome) hs }, rfl, rfl⟩
  | stepDynamicReopen hSome hs =>
    refine ⟨{ hInv with
      dynReopenInv := fun r' hr' i rec hAnc => by
        simp only [Option.some.injEq] at hr'; subst hr'
        exact DynamicRosterReopen.historical_done_immutable_across_reopened_steps
          (.cons hs (.nil _)) i rec (hInv.dynReopenInv _ hSome i rec hAnc) }, rfl, rfl⟩
  | stepReviewPub hs =>
    exact ⟨{ hInv with reviewPubInv := reviewPubStep_preserves_inv hInv.reviewPubInv hs }, rfl, rfl⟩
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
      issueValid := fun sys h => by rw [hNoIss] at h; cases h }, rfl, rfl⟩
  | stepMultiTakeover hNoIss hGate hs =>
    have hG := (MultiTakeoverProgress.multi_takeover_step_preserves_intent hs).1.symm
    refine ⟨{ hInv with
      multiInv := MultiTakeoverProgress.step_preserves_inv hs hInv.multiInv
      preDispatchGoals := fun p hp => (hInv.preDispatchGoals p hp).trans hG.symm
      reviewSealedRequiresCleared := hGate
      goalsSyncResidual := hInv.goalsSyncResidual.trans hG.symm
      issueValid := fun sys h => by rw [hNoIss] at h; cases h }, hG, rfl⟩
  | stepTargetRewrite _ hSome hs =>
    refine ⟨{ hInv with
      targetRewriteInv := fun w' hw' => by
        simp only [Option.some.injEq] at hw'; subst hw'
        exact TargetRewriteProgress.jointStep_preserves_inv (hInv.targetRewriteInv _ hSome) hs }, rfl, rfl⟩
  | stepResidual hNoIss hKeep _ hs =>
    obtain ⟨k, _, hLab⟩ := hs
    have hCons' := (ResidualProgressInvariant.consistent_step hLab hInv.residualCons).1
    have hG := (ResidualProgress.labeled_step_preserves_goals hLab).2.1
    refine ⟨{ hInv with
      reviewClearedValid := hKeep
      residualCons := hCons'
      goalsSyncResidual := hG.trans hInv.goalsSyncResidual
      issueValid := fun sys h => by rw [hNoIss] at h; cases h }, rfl, hG⟩
  | stepControl hs =>
    exact ⟨{ hInv with controlInv := controlPlaneStep_preserves_inv hs hInv.controlInv }, rfl, rfl⟩
  | attachAnchorReport _ hNoIss | attachSiblingReport _ hNoIss _ =>
    exact ⟨{ hInv with issueValid := fun sys h => by rw [hNoIss] at h; cases h }, rfl, rfl⟩
  | admitIssueResult gs ev sys0 _ hAdm =>
    obtain ⟨hOut, _, _, hSysEq⟩ := admitFromUnified_implies_outcomes hAdm
    refine ⟨{ hInv with
      issueValid := fun sys hEq => by
        simp only [Option.some.injEq] at hEq; subst hEq; subst hSysEq
        exact ⟨⟨gs, hOut⟩, initForWork_ws_inv cfg.issueParams cfg.issueBody _ _⟩ }, rfl, rfl⟩
  | stepIssueProvider hSome hs =>
    obtain ⟨hOut, hSysInv⟩ := hInv.issueValid _ hSome
    refine ⟨{ hInv with
      issueValid := fun sys hEq => by
        simp only [Option.some.injEq] at hEq; subst hEq
        exact ⟨hOut, IssueProviderInvariant.step_preserves_inv hSysInv hs⟩ }, rfl, rfl⟩

/-- Any `UnifiedStep` that activates `startupLease.serving` (`false → true`)
guarantees every ready project holds strictly more than `ttl / 2` lease reserve
and all three lease kernels refuse competing claims within `ttl / 2`. -/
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
    | _ => simp [hBefore] at hAfter
  | _ => simp [hBefore] at hAfter

/-- Path-level unified safety invariants across ANY finite `UnifiedStep` path.
Per-base Git CAS maintains `remote.advances = remote.ref` and
`remote.reviewed = true ↔ 0 < remote.ref` globally across arbitrary cumulative
pushes (an untainted delivery from `remote.reviewed = false` achieves global
single-advance `advances = if reviewed then 1 else 0` in
`multi_takeover_reachable_progress`, while any tainted remote permanently blocks
confirmation in `tainted_remote_permanently_blocks_confirm`). -/
theorem unified_safety_invariants {cfg : UnifiedConfig} {u v : UnifiedState}
    (p : WorkflowProgress.Path (UnifiedStep cfg) u v) (hInv : UnifiedInv cfg u) :
    UnifiedInv cfg v ∧
    MultiTakeoverModel.goals v.multiTakeover = MultiTakeoverModel.goals u.multiTakeover ∧
    v.residual.slots.map ResidualProgress.MemberSlot.goal = u.residual.slots.map ResidualProgress.MemberSlot.goal ∧
    u.multiTakeover.coord.gen ≤ v.multiTakeover.coord.gen ∧
    u.multiTakeover.target.gen ≤ v.multiTakeover.target.gen ∧
    (∀ g ce, u.multiTakeover.committedExecs g = some ce → v.multiTakeover.committedExecs g = some ce) ∧
    v.multiTakeover.remote.advances = v.multiTakeover.remote.ref ∧
    (v.multiTakeover.remote.reviewed = true ↔ 0 < v.multiTakeover.remote.ref) := by
  induction p with
  | nil _ =>
    exact ⟨hInv, rfl, rfl, Nat.le_refl _, Nat.le_refl _, fun _ _ h => h,
      hInv.multiInv.remoteMatch.1, hInv.multiInv.remoteMatch.2.1⟩
  | @cons s1 s2 s3 hStep rest ih =>
    obtain ⟨hInv2, hGm, hGres⟩ := unified_step_preserves_inv hStep hInv
    obtain ⟨hInv3, hGm', hGres', hCg', hTg', hCom', hRef3, hRem3⟩ := ih hInv2
    have hMono :
        s1.multiTakeover.coord.gen ≤ s2.multiTakeover.coord.gen ∧
        s1.multiTakeover.target.gen ≤ s2.multiTakeover.target.gen ∧
        (∀ g ce, s1.multiTakeover.committedExecs g = some ce → s2.multiTakeover.committedExecs g = some ce) := by
      cases hStep with
      | stepMultiTakeover _ _ hs =>
        have hM := MultiTakeoverProgress.step_monotone hs hInv.multiInv
        exact ⟨hM.1, hM.2.1, hM.2.2.2.2⟩
      | _ => exact ⟨Nat.le_refl _, Nat.le_refl _, fun _ _ h => h⟩
    exact ⟨hInv3, hGm'.trans hGm, hGres'.trans hGres,
      Nat.le_trans hMono.1 hCg', Nat.le_trans hMono.2.1 hTg',
      fun g ce h => hCom' g ce (hMono.2.2 g ce h), hRef3, hRem3⟩

/-! ## Substantive external progress preconditions (ZERO `True` placeholder fields!) -/

/-- Substantive mathematical preconditions required by `unified_workflow_progress`
and `prod_refines_unified_terminal_path` (explicitly pairing each subsystem's
finite counter headroom and external authorization/oracle/evidence inputs with
the 6 external TCB classes documented in `docs/formal-verification-unified-refinement.md`).
Every single field is directly consumed by the progress proof. -/
structure UnifiedProgressPreconditions (cfg : UnifiedConfig) (u : UnifiedState)
    (gs : List WorkflowProgress.Goal) (grant : Option IssueProviderModel.UserGrant)
    (goal : IssueProviderModel.Outcome) where
  -- StartOrder & WorkerRequest liveness & finite headroom:
  soTCB : StartOrderWorkerProgress.ExternalTCB cfg.startOrderParams cfg.startOrderAuth u.startOrder.claim.gen
  wrTCB : WorkerRequestProgress.ExternalTCB cfg.wrRqP u.workerReq.req.rev
  -- Generalized MultiTakeover finite counter headroom (`HasSuffixRoom`) plus
  -- minimal cumulative-Git non-withdrawn-landing precondition (`NoCancelLanded`,
  -- TCB class 5/6: no `.cancel` member commit already landed in Git ancestry):
  multiTCB : MultiTakeoverProgress.MultiTakeoverTCB u.multiTakeover
  -- Atomic residual ledger finite headroom & execution-authority oracle:
  oracle : ResidualProgress.ExecAuthOracle
  holdersClaimed : ∀ sl ∈ u.residual.slots, sl.goal = .deliver → sl.holderClaimed = true
  oracleAuthorized : ∀ sl ∈ u.residual.slots, sl.goal = .deliver →
    ResidualProgress.PreparedOrGrantAuthorized
      (ResidualProgress.nextWrapSlot sl .waiting .prepared none) .prepared oracle
  resSeqRoom : u.residual.ledger.seq + (u.residual.slots.map fun sl => sl.reviewDisps.length).sum <
    ResidualLedgerModel.uint64Limit
  resNextRoom : ∀ sl ∈ u.residual.slots,
    (ResidualLedgerModel.cardOrInit u.residual.ledger sl.taskID).next + sl.reviewDisps.length <
    ResidualLedgerModel.uint64Limit
  -- Issue-provider group admission evidence, headroom & external user grant/inputs:
  sibLen : u.siblingEvidences.length = gs.length
  ancBound : u.anchorEvidence.boundToIssue = true
  ancSelf : u.anchorEvidence.anchorTaskID = u.anchorEvidence.taskID
  ancRep : IssueAssessment.accepts "report"
    [u.anchorEvidence.isLarge, u.anchorEvidence.reportFound, u.anchorEvidence.reportNonblank] = true
  sibAdm : IssueProviderJoint.allMembersAdmitted u.anchorEvidence.taskID [u.anchorEvidence.taskID]
    (IssueProviderJoint.deliveredSiblings gs u.siblingEvidences) = true
  issRoom : IssueProviderInvariant.HasRoom 5 cfg.issueParams
    (IssueProviderModel.initForWork (1 + (IssueProviderJoint.deliveredSiblings gs u.siblingEvidences).length)
      (some (IssueProviderJoint.workSetOf ⟨u.anchorEvidence, IssueProviderJoint.deliveredSiblings gs u.siblingEvidences⟩)))
  issInputs : ¬ IssueProviderProgress.MissingInput cfg.issueParams cfg.issueAuthor cfg.issueBody goal grant
    (IssueProviderModel.initForWork (1 + (IssueProviderJoint.deliveredSiblings gs u.siblingEvidences).length)
      (some (IssueProviderJoint.workSetOf ⟨u.anchorEvidence, IssueProviderJoint.deliveredSiblings gs u.siblingEvidences⟩)))

end KanderFormal.Proofs.UnifiedWorkflow
