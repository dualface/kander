import KanderFormal.Proofs.StartOrderWorkerModel
import KanderFormal.Proofs.WorkerRequestModel
import KanderFormal.Proofs.UnifiedWorkflowKernels
import KanderFormal.Proofs.WorkflowProgress
import KanderFormal.Proofs.JournalMaintenanceRecovery
import KanderFormal.Proofs.StartupLeaseRecovery
import KanderFormal.Proofs.ImportPublicationRecovery
import KanderFormal.Proofs.ProjectPolicyRecovery
import KanderFormal.Proofs.ProjectBindingRecovery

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
  serverGCRoster : Params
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
  checkpointParams : Params := fun _ => 8
  ledgerParams : Params := fun _ => 8
  shellParams : Shell → Params := fun _ _ => 8

structure StopTicket where
  taskID : Nat
  generation : Nat
  revision : Nat
  decision : String
  stopped : Bool
  fresh : Bool

structure ExecutionRecord where
  generation : Nat
  launchRevision : Nat
  boundOrder : Bool
  ledger : State
  released : Option StopTicket := none

structure ReviewInput where
  runID : Nat
  planID : Nat
  batch : Nat
  revision : Nat
  cards : List (Nat × Nat × Nat)
  role : Nat
  digest : Nat
  deriving DecidableEq, BEq

structure FrozenRun where
  version : Nat
  input : ReviewInput
  run : State

structure RuntimeBatch where
  planID : Nat
  revision : Nat
  requirements : Nat
  members : List Nat
  deriving DecidableEq, BEq

structure PreparedRun where
  frozen : FrozenRun
  client : Nat
  writerHash : Nat

abbrev RequestKey := Nat × Nat

/-- The positive key models the opaque ID derived from Idempotency-Key.
The receipt scope and sender are distinct identities. -/
structure NoteInput where
  taskID : Nat
  generation : Nat
  key : Nat
  scope : Nat
  sender : Nat
  message : String
  cardRevision : Nat := 0
  holderTask : Nat := 0
  tokenGen : Nat := 0
  proofs : Nat := 0
  deriving DecidableEq, BEq, Repr

def NoteInput.address (n : NoteInput) : RequestKey := (n.taskID, n.key)

/-- White_Space as used by the server's strings.TrimSpace. -/
private def noteSpace (c : Char) : Bool :=
  let v := c.toNat
  (9 ≤ v && v ≤ 13) || (0x2000 ≤ v && v ≤ 0x200a) ||
    [32,0x85,0xa0,0x1680,0x2028,0x2029,0x202f,0x205f,0x3000].contains v

def NoteInput.valid (n : NoteInput) : Bool :=
  n.key != 0 && n.sender != 0 && n.taskID != 0 &&
    n.message.utf8ByteSize ≤ 65536 && n.message.toList.any (!noteSpace ·)

/-- A request's creation result is immutable even after an answer. -/
structure NoteReceipt where
  input : NoteInput
  status : Nat
  original : ServerRequest.Rq

def NoteInput.receipt (n : NoteInput) : NoteReceipt := ⟨n,201,⟨1,1,n.generation,false,0⟩⟩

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
  serverGCRoster : State
  clientGC : State
  startupLease : StartupLeaseRecovery.MultiProjectState
  importPub : ImportPublicationRecovery.PubFS
  maint : MaintBox
  importLeasePause : Bool
  -- The focused worker journal keeps its stable task key across roster edits.
  requestTask : RequestKey := (1,0)
  notes : List NoteReceipt := []
  otherRequests : RequestKey → WorkerRequestProgress.JointState := fun _ => WorkerRequestProgress.initJoint
  orderTask : Nat := 1
  otherOrders : Nat → StartOrderWorkerProgress.JointState := fun _ => StartOrderWorkerProgress.initJoint
  execution : Nat → Option ExecutionRecord := fun _ => none
  batches : Nat → Option RuntimeBatch := fun _ => none
  prepareCount : Nat := 0
  prepared : Nat → Option PreparedRun := fun _ => none
  shell : Shell → State
  policyLog : List (ProjectPolicyDiskRecovery.PolicyAuditLine Nat Nat Nat Nat Nat)
  bindingLog : List (ProjectBindingRecovery.BindingAuditLine Nat Nat Nat)

/-- The active file is decoded before replay of a pending journal. Partition
moves and retention of already committed history are separate operations. -/
def PendingJournalDecoded (c : ControlPlaneState) (schema name : Bool) : Prop :=
  c.maint.state.activeRec.slot = 3 →
    JournalMaintenanceRecovery.decodeSlot c.maint.state.activeRec schema name = 0

theorem pendingJournalDecoded_iff {c : ControlPlaneState} {schema name : Bool}
    (pending : c.maint.state.activeRec.slot = 3) :
    PendingJournalDecoded c schema name ↔ schema = true ∧ name = true := by
  unfold PendingJournalDecoded
  rw [JournalMaintenanceRecovery.decode_maintenance_slot _ _ _ (by omega) (by omega)]
  exact ⟨fun h => h pending, fun h _ => h⟩

def BoardMergeAllowed (conflicts skip : Bool) : Prop :=
  let m := Machines.BoardImport.boardImportMachine
  let p : Params := fun _ => 0
  (step m p (initial m p) ⟨"admitMerge", [boolV conflicts, boolV skip]⟩).isSome = true

def ArchivalAllowed (validGroup reserved checkpoint : Bool) : Prop :=
  let m := Machines.ArchivePruneGuards.archivePruneGuardsMachine
  let p : Params := fun _ => 0
  (step m p (initial m p)
    ⟨"groupControlGate", [boolV validGroup, boolV reserved, boolV checkpoint]⟩).isSome = true

def CompactionAllowed (retention pending : Bool) : Prop :=
  let m := Machines.CompactionGuards.compactionGuardsMachine
  let p : Params := fun _ => 0
  (step m p (initial m p)
    ⟨"compactionPreflight", [boolV retention, boolV pending]⟩).isSome = true

theorem refuse_unsafe_maintenance :
    BoardMergeAllowed true true ∧ ¬BoardMergeAllowed true false ∧
    ArchivalAllowed true false true ∧ ¬ArchivalAllowed true true true ∧
    CompactionAllowed true false ∧ ¬CompactionAllowed true true :=
  by unfold BoardMergeAllowed ArchivalAllowed CompactionAllowed; decide

def BusinessReady (c : ControlPlaneState) : Prop :=
  c.startupLease.serving = true ∧ c.startupLease.closing = false ∧
    c.importPub.intentPresent = false ∧ c.importLeasePause = false

def PolicyBindingReady (c : ControlPlaneState) : Prop :=
  lookup "broken" c.policy = some (boolV false) ∧
  lookup "writePhase" c.policy = some (enumV 0) ∧
  lookup "broken" c.binding = some (boolV false) ∧
  lookup "phase" c.binding = some (enumV 0)

def putShell (c : ControlPlaneState) (k : Shell) (s : State) : ControlPlaneState :=
  { c with shell := fun j => if j = k then s else c.shell j }

def ShellEnabled (cp : ControlPlaneParams) (c : ControlPlaneState) (k : Shell)
    (e : Event) (s : State) : Prop :=
  BusinessReady c ∧ PolicyBindingReady c ∧ step k.machine (cp.shellParams k) (c.shell k) e = some s

def initialControlPlane (cp : ControlPlaneParams) (t0 : Nat) (exp0 : String → Nat) : ControlPlaneState where
  cardMgmt := initial CardManagement.M cp.cardMgmt
  serverReceipt := initial ServerReceipt.M cp.serverReceipt
  policy := initial ProjectPolicy.M cp.policy
  binding := initial ProjectBinding.M cp.binding
  hostReg := []
  importLeasePause := false
  shell := fun k => initial k.machine (cp.shellParams k)
  policyLog := []
  bindingLog := []
  issueImport := initial IssueImport.M cp.issueImport
  archivePrune := initial Machines.ArchivePrune.archivePruneMachine cp.archivePrune
  reviewCompaction := initial Machines.ReviewCompaction.reviewCompactionMachine cp.reviewCompaction
  serverGC := initial Machines.ServerGCReceipt.serverGCReceiptMachine cp.serverGC
  serverGCRoster := initial Machines.ServerGCRoster.serverGCRosterMachine cp.serverGCRoster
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
  shellReach : ∀ k : Shell, Reachable k.machine (cp.shellParams k) (c.shell k)
  policyReach : Reachable ProjectPolicy.M cp.policy c.policy
  bindingReach : Reachable ProjectBinding.M cp.binding c.binding
  cardMgmtInv : CardManagement.Inv cp.cardMgmt c.cardMgmt
  serverReceiptInv : ServerReceipt.Inv cp.serverReceipt c.serverReceipt
  policyInv : ProjectPolicy.Inv cp.policy c.policy
  bindingInv : ProjectBinding.Inv cp.binding c.binding
  hostRegReach : HostRegistry.RegistryReachable cp.hostMaxR c.hostReg
  issueImportInv : IssueImport.Inv cp.issueImport c.issueImport
  archivePruneInv : ArchivePrune.Inv cp.archivePrune c.archivePrune
  reviewCompactionInv : ReviewCompaction.Inv cp.reviewCompaction c.reviewCompaction
  serverGCInv : ServerGCReceipt.Inv cp.serverGC c.serverGC
  serverGCRosterInv : ServerGCRoster.Inv cp.serverGCRoster c.serverGCRoster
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
  shellReach := fun _ => .init
  policyReach := .init
  bindingReach := .init
  cardMgmtInv := CardManagement.init cp.cardMgmt
  serverReceiptInv := ServerReceipt.init cp.serverReceipt
  policyInv := ProjectPolicy.init cp.policy
  bindingInv := ProjectBinding.init cp.binding
  hostRegReach := .init
  issueImportInv := IssueImport.init cp.issueImport
  archivePruneInv := ArchivePrune.init cp.archivePrune
  reviewCompactionInv := ReviewCompaction.init cp.reviewCompaction
  serverGCInv := ServerGCReceipt.init cp.serverGC
  serverGCRosterInv := ServerGCRoster.init cp.serverGCRoster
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
  | shell {c : ControlPlaneState} (k : Shell) {e : Event} {s : State}
      (h : ShellEnabled cp c k e s) : ControlPlaneStep cp c (putShell c k s)
  | recoverPolicy {c : ControlPlaneState} {x y : ProjectPolicy.PP}
      (disk : ProjectPolicyDiskRecovery.PolicyDisk Nat) (valid : disk.Valid)
      (rev : disk.rev = x.rev) (epoch : disk.epoch.isSome = x.hasEpoch)
      (log : List (ProjectPolicyDiskRecovery.PolicyAuditLine Nat Nat Nat Nat Nat))
      (encoded : c.policy = ProjectPolicy.enc x)
      (trace : ProjectPolicyRecovery.FaithfulPolicyTrace cp.policy x y 0)
      (idle : y.writePhase = 0) (clean : y.broken = false) :
      ControlPlaneStep cp c { c with
        policy := ProjectPolicy.enc y,
        policyLog := ProjectPolicyDiskRecovery.startupVoidPolicyLog cp.policy disk (c.policyLog ++ log) }
  | recoverBinding {c : ControlPlaneState} {x y : ProjectBinding.PB}
      (disk : ProjectBindingRecovery.BindingDisk Nat) (valid : disk.Valid)
      (rev : disk.bindingRev = x.bindingRev) (kind : disk.kind = x.kind)
      (log : List (ProjectBindingRecovery.BindingAuditLine Nat Nat Nat))
      (encoded : c.binding = ProjectBinding.enc x)
      (trace : ProjectBindingRecovery.FaithfulBindingTrace cp.binding x y 0)
      (idle : y.phase = 0) (clean : y.broken = false) :
      ControlPlaneStep cp c { c with
        binding := ProjectBinding.enc y,
        bindingLog := ProjectBindingRecovery.startupVoidBindingLog cp.binding disk (c.bindingLog ++ log) }
  | cardMgmt {c : ControlPlaneState} {e : Event} {s' : State}
      (ready : BusinessReady c)
      (h : step CardManagement.M cp.cardMgmt c.cardMgmt e = some s') :
      ControlPlaneStep cp c { c with cardMgmt := s' }
  | serverReceipt {c : ControlPlaneState} {e : Event} {s' : State}
      (ready : BusinessReady c)
      (h : step ServerReceipt.M cp.serverReceipt c.serverReceipt e = some s') :
      ControlPlaneStep cp c { c with serverReceipt := s' }
  | policy {c : ControlPlaneState} {e : Event} {s' : State}
      (ready : BusinessReady c)
      (h : step ProjectPolicy.M cp.policy c.policy e = some s') :
      ControlPlaneStep cp c { c with policy := s' }
  | binding {c : ControlPlaneState} {e : Event} {s' : State}
      (ready : BusinessReady c)
      (policyIdle : lookup "writePhase" c.policy = some (enumV 0))
      (policyClean : lookup "broken" c.policy = some (boolV false))
      (h : step ProjectBinding.M cp.binding c.binding e = some s') :
      ControlPlaneStep cp c { c with binding := s' }
  | hostHeartbeat {c : ControlPlaneState} (inp : HostRegistry.HeartbeatInput)
      {reg' : HostRegistry.HostTable} {ok : Bool}
      (ready : BusinessReady c)
      (hRes : HostRegistry.registryStep cp.hostMaxR c.hostReg inp = (reg', ok)) :
      ControlPlaneStep cp c { c with hostReg := reg' }
  | issueImport {c : ControlPlaneState} {e : Event} {s' : State}
      (ready : BusinessReady c)
      (h : step IssueImport.M cp.issueImport c.issueImport e = some s') :
      ControlPlaneStep cp c { c with issueImport := s' }
  | archivePrune {c : ControlPlaneState} {e : Event} {s' : State}
      (ready : BusinessReady c)
      (validGroup reserved checkpoint : Bool)
      (guard : ArchivalAllowed validGroup reserved checkpoint)
      (h : step Machines.ArchivePrune.archivePruneMachine cp.archivePrune c.archivePrune e = some s') :
      ControlPlaneStep cp c { c with archivePrune := s' }
  | reviewCompaction {c : ControlPlaneState} {e : Event} {s' : State}
      (ready : BusinessReady c)
      (retention pending : Bool)
      (guard : CompactionAllowed retention pending)
      (h : step Machines.ReviewCompaction.reviewCompactionMachine cp.reviewCompaction c.reviewCompaction e = some s') :
      ControlPlaneStep cp c { c with reviewCompaction := s' }
  | serverGC {c : ControlPlaneState} {e : Event} {s' : State}
      (ready : BusinessReady c)
      (h : step Machines.ServerGCReceipt.serverGCReceiptMachine cp.serverGC c.serverGC e = some s') :
      ControlPlaneStep cp c { c with serverGC := s' }
  | serverGCRoster {c : ControlPlaneState} {e : Event} {s' : State}
      (ready : BusinessReady c)
      (h : step Machines.ServerGCRoster.serverGCRosterMachine cp.serverGCRoster c.serverGCRoster e = some s') :
      ControlPlaneStep cp c { c with serverGCRoster := s' }
  | clientGC {c : ControlPlaneState} {e : Event} {s' : State}
      (ready : BusinessReady c)
      (admit : e.name = "writeRecord" → lookup "phase" (c.shell .clientGCAdmission) = some (enumV 3))
      (h : step Machines.ClientGCRemoval.clientGCRemovalMachine cp.clientGC c.clientGC e = some s') :
      ControlPlaneStep cp c { c with clientGC := s' }
  | startupLoad {c : ControlPlaneState} {sl' : StartupLeaseRecovery.MultiProjectState}
      (h : StartupLeaseRecovery.ServerLoadStep cp.startupTTL c.startupLease sl') :
      ControlPlaneStep cp c { c with startupLease := sl' }
  | beginImport {c : ControlPlaneState} (ready : BusinessReady c)
      (conflicts skip : Bool)
      (merge : BoardMergeAllowed conflicts skip) :
      ControlPlaneStep cp c { c with
        importLeasePause := true,
        importPub := ImportPublicationRecovery.preparedFS cp.importTargetDigest cp.importSourceDigest }
  | resumeImport {c : ControlPlaneState} (held : c.importLeasePause = true)
      (broken crashed pendingErr groupPending groupErr : Bool)
      (gate : ImportLeasePause.runProjectPauseGate broken crashed c.importLeasePause
        c.importPub.intentPresent pendingErr groupPending groupErr = 1) :
      ControlPlaneStep cp c { c with importLeasePause := false }
  | importPub {c : ControlPlaneState} {fs' : ImportPublicationRecovery.PubFS}
      (hValid : ImportPublicationRecovery.projectIntentValid cp.importIntent = true)
      (ht : cp.importIntent.effTarget = .valid cp.importTargetDigest)
      (hs : cp.importIntent.effStaged = .valid cp.importSourceDigest)
      (hStep : ImportPublicationRecovery.PubStep cp.importIntent c.importPub fs') :
      ControlPlaneStep cp c { c with importPub := fs' }
  | maintStep {c : ControlPlaneState} {st' : JournalMaintenanceRecovery.MaintState Nat cp.maintJournal}
      (hJ : c.maint.journal = cp.maintJournal)
      (schema name : Bool) (decode : PendingJournalDecoded c schema name)
      (hStep : JournalMaintenanceRecovery.MaintStep cp.maintLayout cp.maintD0 cp.maintMigSpec
        cp.maintBefore cp.maintAfter cp.maintOpID cp.maintModTime
        cp.maintMode cp.maintActiveCards true cp.maintRetention
        (hJ ▸ c.maint.state) st') :
      ControlPlaneStep cp c { c with maint := ⟨cp.maintJournal, st'⟩ }

theorem controlPlaneStep_preserves_inv {cp : ControlPlaneParams} {c c' : ControlPlaneState}
    (h : ControlPlaneStep cp c c') (hInv : ControlPlaneInv cp c) :
    ControlPlaneInv cp c' := by
  cases h with
  | shell k h =>
    refine { hInv with shellReach := ?_ }
    intro j
    dsimp only [putShell]
    split
    · next hj => subst j; exact .step _ (hInv.shellReach k) h.2.2
    · exact hInv.shellReach j
  | recoverPolicy _ _ _ _ _ h t _ _ =>
    have hr := t.reachable (h ▸ hInv.policyReach)
    exact { hInv with policyReach := hr, policyInv := ProjectPolicy.reachable_inv hr }
  | recoverBinding _ _ _ _ _ h t _ _ =>
    have hr := t.reachable (h ▸ hInv.bindingReach)
    exact { hInv with bindingReach := hr, bindingInv := ProjectBinding.reachable_inv hr }
  | cardMgmt _ hs => exact { hInv with cardMgmtInv := CardManagement.step_inv _ _ _ _ hInv.cardMgmtInv hs }
  | serverReceipt _ hs => exact { hInv with serverReceiptInv := ServerReceipt.step_inv _ _ _ _ hInv.serverReceiptInv hs }
  | policy _ hs => exact { hInv with policyReach := .step _ hInv.policyReach hs, policyInv := ProjectPolicy.step_inv _ _ _ _ hInv.policyInv hs }
  | binding _ _ _ hs => exact { hInv with bindingReach := .step _ hInv.bindingReach hs, bindingInv := ProjectBinding.step_inv _ _ _ _ hInv.bindingInv hs }
  | hostHeartbeat inp _ hRes => exact { hInv with hostRegReach := .step inp hInv.hostRegReach hRes }
  | issueImport _ hs => exact { hInv with issueImportInv := IssueImport.step_inv _ _ _ _ hInv.issueImportInv hs }
  | archivePrune _ _ _ _ _ hs => exact { hInv with archivePruneInv := ArchivePrune.step_inv _ _ _ _ hInv.archivePruneInv hs }
  | reviewCompaction _ _ _ _ hs => exact { hInv with reviewCompactionInv := ReviewCompaction.step_inv _ _ _ _ hInv.reviewCompactionInv hs }
  | serverGC _ hs => exact { hInv with serverGCInv := ServerGCReceipt.step_inv _ _ _ _ hInv.serverGCInv hs }
  | serverGCRoster _ hs => exact { hInv with serverGCRosterInv := ServerGCRoster.step_inv _ _ _ _ hInv.serverGCRosterInv hs }
  | clientGC _ _ hs => exact { hInv with clientGCInv := ClientGCRemoval.step_inv _ _ _ _ hInv.clientGCInv hs }
  | startupLoad hs => exact { hInv with startupLeaseInv := startupLoadStep_preserves_inv hInv.startupLeaseInv hs }
  | beginImport =>
    refine { hInv with importPubCut := ?_ }
    dsimp only
    unfold ImportPublicationRecovery.ReachableCut ImportPublicationRecovery.preparedFS
    by_cases heq : cp.importTargetDigest = cp.importSourceDigest <;> simp [heq]
  | resumeImport => exact { hInv with }
  | importPub hv ht hs hstep =>
    exact { hInv with
      importPubCut := ImportPublicationRecovery.reachableCut_closed hv ht hs
        (by simp only [ImportPublicationRecovery.IntentRecord.sameDigest, ht, hs]) hInv.importPubCut hstep }
  | maintStep hJ _ _ _ hs =>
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
      | mk cm sr po bi hr ii ap rc sg sgr cg sl ip mt pause shells pl bl =>
        cases mt with
        | mk j st =>
          dsimp only at hJ hEq; subst hJ; subst hEq; exact .nil _
    | @cons x y z hStep _ ih =>
      intro c0 hJ hEq
      have hStep1 : ControlPlaneStep cp c0 { c0 with maint := ⟨cp.maintJournal, y⟩ } :=
        .maintStep hJ true true (by
          intro pending
          exact (pendingJournalDecoded_iff pending).mpr ⟨rfl, rfl⟩ pending) (hEq.symm ▸ hStep)
      have hRest := ih { c0 with maint := ⟨cp.maintJournal, y⟩ } rfl rfl
      exact .cons hStep1 (by simpa using hRest)
  exact ⟨{ c with maint := ⟨cp.maintJournal, stFinal⟩ },
    hLift _ stFinal hTrace c hJ0 rfl, rfl, hCut, hInHist, hPruned⟩


/-! ## Startup, publication and protocol execution witnesses -/

def servingControlPlane (cp : ControlPlaneParams) (t0 : Nat) (exp0 : String → Nat) : ControlPlaneState :=
  let c := initialControlPlane cp t0 exp0
  { c with startupLease := { c.startupLease with opened := true, serving := true } }

theorem initial_to_servingControlPlane (cp : ControlPlaneParams) (t0 : Nat) (exp0 : String → Nat) :
    WorkflowProgress.Path (ControlPlaneStep cp) (initialControlPlane cp t0 exp0)
      (servingControlPlane cp t0 exp0) :=
  .cons (.startupLoad (.finishOpenLoad rfl rfl rfl rfl (by intro id h; cases h)))
    (.cons (.startupLoad (.publishServerReady rfl rfl rfl rfl (by intro id h; cases h))) (.nil _))

theorem controlPath_inv {cp : ControlPlaneParams} {c d : ControlPlaneState}
    (h : WorkflowProgress.Path (ControlPlaneStep cp) c d) (hi : ControlPlaneInv cp c) :
    ControlPlaneInv cp d := by
  induction h with
  | nil => exact hi
  | cons h _ ih => exact ih (controlPlaneStep_preserves_inv h hi)

theorem servingControlPlane_inv (cp : ControlPlaneParams) (t0 : Nat) (exp0 : String → Nat) :
    ControlPlaneInv cp (servingControlPlane cp t0 exp0) :=
  controlPath_inv (initial_to_servingControlPlane cp t0 exp0) (initialControlPlane_inv cp t0 exp0)

theorem servingControlPlane_ready (cp : ControlPlaneParams) (t0 : Nat) (exp0 : String → Nat) :
    BusinessReady (servingControlPlane cp t0 exp0) := ⟨rfl, rfl, rfl, rfl⟩

theorem servingControlPlane_policyBindingReady (cp : ControlPlaneParams) (t0 : Nat) (exp0 : String → Nat) :
    PolicyBindingReady (servingControlPlane cp t0 exp0) := ⟨rfl, rfl, rfl, rfl⟩

theorem shell_conforms {cp : ControlPlaneParams} {c : ControlPlaneState}
    (hi : ControlPlaneInv cp c) (k : Shell) :
    k.machine.StateConforms (cp.shellParams k) (c.shell k) :=
  reachable_conforms k.typed (hi.shellReach k)

/-- Local protocol reachability only. UnifiedStep also checks the owning board and lease. -/
theorem shell_path (cp : ControlPlaneParams) (t0 : Nat) (exp0 : String → Nat)
    (k : Shell) {s : State} (hr : Reachable k.machine (cp.shellParams k) s) :
    ∃ c, WorkflowProgress.Path (ControlPlaneStep cp) (initialControlPlane cp t0 exp0) c ∧
      BusinessReady c ∧ PolicyBindingReady c ∧ c.shell k = s := by
  induction hr with
  | init => exact ⟨_, initial_to_servingControlPlane cp t0 exp0, servingControlPlane_ready _ _ _,
      servingControlPlane_policyBindingReady _ _ _, rfl⟩
  | @step a b e _ hs ih =>
    obtain ⟨c, path, ready, pol, eq⟩ := ih
    have h : ControlPlaneStep cp c (putShell c k b) :=
      .shell k (e := e) ⟨ready, pol, by rw [eq]; exact hs⟩
    exact ⟨_, path.append (.cons h (.nil _)), ready, pol, by simp [putShell]⟩

theorem startup_refuses_shell (cp : ControlPlaneParams) (t0 : Nat) (exp0 : String → Nat)
    (k : Shell) (e : Event) (s : State) :
    ¬ShellEnabled cp (initialControlPlane cp t0 exp0) k e s := by
  intro h
  cases h.1.1

open ImportPublicationRecovery in
theorem pending_import_refuses_shell {c : ControlPlaneState} (cp : ControlPlaneParams)
    (ready : BusinessReady c) :
    ∃ d, ControlPlaneStep cp c d ∧ d.importLeasePause = true ∧ d.importPub.intentPresent = true ∧
      (∀ k e s, ¬ShellEnabled cp d k e s) ∧
      ImportLeasePause.runProjectPauseGate false false d.importLeasePause
        d.importPub.intentPresent false false false = 0 := by
  refine ⟨_, .beginImport ready false false rfl, rfl, rfl, ?_, rfl⟩
  intro k e s h
  cases h.1.2.2.1

open ImportPublicationRecovery in
theorem import_exec_path (cp : ControlPlaneParams) (c : ControlPlaneState)
    (hv : projectIntentValid cp.importIntent = true)
    (ht : cp.importIntent.effTarget = .valid cp.importTargetDigest)
    (hs : cp.importIntent.effStaged = .valid cp.importSourceDigest)
    {a b : PubFS} (tr : Trace (ExecStep cp.importIntent) a b) :
    WorkflowProgress.Path (ControlPlaneStep cp) { c with importPub := a } { c with importPub := b } := by
  induction tr with
  | nil => exact .nil _
  | cons e _ ih =>
    cases e with
    | step h => exact .cons (.importPub hv ht hs (.exec h)) ih

open ImportPublicationRecovery in
theorem import_reopens_business (cp : ControlPlaneParams) (c : ControlPlaneState)
    (ready : BusinessReady c) (hv : projectIntentValid cp.importIntent = true)
    (ht : cp.importIntent.effTarget = .valid cp.importTargetDigest)
    (hs : cp.importIntent.effStaged = .valid cp.importSourceDigest) :
    ∃ d, WorkflowProgress.Path (ControlPlaneStep cp) c d ∧
      BusinessReady d ∧ d.importPub.isCleanPublished cp.importIntent := by
  obtain ⟨_, clean, trace⟩ := every_reachable_cut_finishes cp.importIntent hv ht hs (.nil _)
  have run := import_exec_path cp { c with importLeasePause := true } hv ht hs trace
  exact ⟨_, .cons (.beginImport ready false false rfl) (run.append
    (.cons (.resumeImport rfl false false false false false rfl) (.nil _))),
    ⟨ready.1, ready.2.1, rfl, rfl⟩, clean⟩

theorem policy_binding_reopen {cp : ControlPlaneParams} {c : ControlPlaneState}
    (hi : ControlPlaneInv cp c) {x : ProjectPolicy.PP} {b : ProjectBinding.PB}
    (hp : c.policy = ProjectPolicy.enc x) (hb : c.binding = ProjectBinding.enc b)
    (pd : ProjectPolicyDiskRecovery.PolicyDisk Nat) (pv : pd.Valid)
    (pr : pd.rev = x.rev) (pe : pd.epoch.isSome = x.hasEpoch)
    (pl : List (ProjectPolicyDiskRecovery.PolicyAuditLine Nat Nat Nat Nat Nat))
    (bd : ProjectBindingRecovery.BindingDisk Nat) (bv : bd.Valid)
    (br : bd.bindingRev = b.bindingRev) (bk : bd.kind = b.kind)
    (bl : List (ProjectBindingRecovery.BindingAuditLine Nat Nat Nat)) :
    ∃ d, WorkflowProgress.Path (ControlPlaneStep cp) c d ∧ PolicyBindingReady d ∧
      d.policyLog = ProjectPolicyDiskRecovery.startupVoidPolicyLog cp.policy pd (c.policyLog ++ pl) ∧
      d.bindingLog = ProjectBindingRecovery.startupVoidBindingLog cp.binding bd (c.bindingLog ++ bl) := by
  obtain ⟨y, t, recP⟩ := ProjectPolicyRecovery.policy_recovery_converges (x := x) (p := cp.policy)
    (hp ▸ hi.policyReach)
  obtain ⟨z, u, recB⟩ := ProjectBindingRecovery.binding_recovery_converges (x := b) (p := cp.binding)
    (hb ▸ hi.bindingReach)
  refine ⟨_, .cons (.recoverPolicy pd pv pr pe pl hp t recP.idle recP.notBroken)
    (.cons (.recoverBinding bd bv br bk bl hb u recB.idle recB.notBroken) (.nil _)), ?_, rfl, rfl⟩
  simp [PolicyBindingReady, ProjectPolicy.enc, ProjectBinding.enc, lookup,
    recP.idle, recP.notBroken, recB.idle, recB.notBroken]

/-- Replacing a guard by unconditional success would admit the event even
though a real credential protocol has rejected it. -/
theorem malformed_shell_refused (cp : ControlPlaneParams) (t0 : Nat) (exp0 : String → Nat)
    (s : State) : ¬ ShellEnabled cp (servingControlPlane cp t0 exp0) .clientCredential
      ⟨"saveNew", []⟩ s := by
  intro h
  have fail : step Shell.clientCredential.machine (cp.shellParams .clientCredential)
      ((servingControlPlane cp t0 exp0).shell .clientCredential) ⟨"saveNew", []⟩ = none := rfl
  have impossible := fail.symm.trans h.2.2
  cases impossible

def controlAudited : List Lean.Name := [
  ``Shell.enumerated, ``Shell.typed, ``production_registry_complete,
  ``pendingJournalDecoded_iff, ``refuse_unsafe_maintenance, ``ImportPublicationRecovery.reachableCut_closed,
  ``initial_to_servingControlPlane, ``controlPath_inv, ``servingControlPlane_inv,
  ``servingControlPlane_ready, ``servingControlPlane_policyBindingReady, ``shell_conforms,
  ``shell_path, ``startup_refuses_shell, ``pending_import_refuses_shell, ``import_exec_path,
  ``import_reopens_business, ``policy_binding_reopen, ``malformed_shell_refused
]

end KanderFormal.Proofs.UnifiedWorkflow
