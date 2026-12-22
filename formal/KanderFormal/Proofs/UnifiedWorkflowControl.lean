import KanderFormal.Proofs.StartOrderWorkerModel
import KanderFormal.Proofs.WorkerRequestModel
import KanderFormal.Proofs.UnifiedWorkflowKernels
import KanderFormal.Proofs.WorkflowProgress
import KanderFormal.Proofs.StartupLeaseRecovery
import KanderFormal.Proofs.ProjectPolicyRecovery
import KanderFormal.Proofs.ProjectBindingJournal
import KanderFormal.Proofs.ProjectRenameJournal
import KanderFormal.Proofs.BoardImportModel

namespace KanderFormal.Proofs.UnifiedWorkflow
open KanderFormal

structure ControlPlaneParams where
  cardMgmt : Params
  serverReceipt : Params
  policy : Params
  binding : Params
  hostMaxR : Nat
  issueImport : Params
  reviewCompaction : Params
  clientGC : Params
  startupTTL : Nat
  ledgerParams : Params := fun _ => 8
  handoff : Params := fun _ => 2
  shellParams : Shell → Params := fun _ _ => 8
  rename : Params := fun _ => 2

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

private def noteSpace (c : Char) : Bool :=
  let v := c.toNat
  (9 ≤ v && v ≤ 13) || (0x2000 ≤ v && v ≤ 0x200a) ||
    [32,0x85,0xa0,0x1680,0x2028,0x2029,0x202f,0x205f,0x3000].contains v

def NoteInput.valid (n : NoteInput) : Bool :=
  n.key != 0 && n.sender != 0 && n.taskID != 0 &&
    n.message.utf8ByteSize ≤ 65536 && n.message.toList.any (!noteSpace ·)

structure NoteReceipt where
  input : NoteInput
  status : Nat
  original : ServerRequest.Rq

def NoteInput.receipt (n : NoteInput) : NoteReceipt := ⟨n,201,⟨1,1,n.generation,false,0⟩⟩

inductive ImportRoute where
  | project | server | offline
  deriving DecidableEq, Repr

inductive ImportRecordKind where
  | execution | prune | reviewRun | reviewPlan | reviewBatch | reviewTask | issueResult
  | version | operation | runtime
  deriving DecidableEq, Repr

def isSkippedImportRecordKind : ImportRecordKind → Bool
  | .version | .operation | .runtime => true
  | _ => false

structure ImportCardEntry where
  taskID : Nat
  content : Nat := 0
  deriving DecidableEq, Repr

structure ImportRecordEntry where
  kind : ImportRecordKind
  recordID : Nat
  files : List (Nat × Nat) := []
  owners : List Nat := []
  deriving DecidableEq, Repr

structure ImportTargetSnapshot where
  cards : List ImportCardEntry
  claimedTaskIDs : List Nat
  blockedTaskIDs : List Nat
  records : List ImportRecordEntry
  hasProblems : Bool := false
  deriving DecidableEq, Repr

structure BoardImportInput where
  route : ImportRoute
  tasks : List ImportCardEntry
  records : List ImportRecordEntry := []
  skipConflicts : Bool
  deriving DecidableEq, Repr

structure BoardImportPlan where
  hasConflicts : Bool
  addedCards : List ImportCardEntry
  copiedRecords : List ImportRecordEntry
  deriving DecidableEq, Repr

structure BoardImportRecord where
  route : ImportRoute
  tasks : List ImportCardEntry
  records : List ImportRecordEntry
  hasConflicts : Bool
  skipConflicts : Bool
  deriving DecidableEq, Repr

def importRecordMatches (snap : ImportTargetSnapshot) (r : ImportRecordEntry) : Bool × Bool :=
  let targetFiles := (snap.records.filter (fun x => x.kind == r.kind && x.recordID == r.recordID)).flatMap (·.files)
  let present := r.files.any (fun (p, _) => targetFiles.any (·.1 == p))
  let allSame := !r.files.isEmpty && r.files.all (fun f => targetFiles.contains f)
  (present, present && allSame)

def importDirectBlock (inSource : Nat → Bool) (ident : Nat → Bool)
    (owners : List Nat) (blk : Nat → Bool) : Nat → Bool :=
  owners.foldl (fun acc id =>
    let nb := Proofs.BoardImport.boolField "cardBlocked" "propagateDirectConflict"
      [inSource id, ident id, acc id]
    fun x => if x == id then nb else acc x) blk

def importSharedRound (inSource : Nat → Bool) (ident : Nat → Bool)
    (activeRecs : List (ImportRecordEntry × Bool × Bool × Bool × Bool)) (blk : Nat → Bool) : (Nat → Bool) × Bool :=
  activeRecs.foldl (fun (curBlk, curChg) (r, recSame, _, _, _) =>
    let anyBlk := r.owners.any curBlk
    r.owners.foldl (fun (b, chg) id =>
      let nb := Proofs.BoardImport.boolField "cardBlocked" "propagateShared"
        [recSame, r.kind == .operation, anyBlk, inSource id, ident id, b id]
      let sc := Proofs.BoardImport.boolField "changed" "propagateShared"
        [recSame, r.kind == .operation, anyBlk, inSource id, ident id, b id]
      (fun x => if x == id then nb else b x, chg || sc)) (curBlk, curChg)) (blk, false)

def importClosure (fuel : Nat) (inSource : Nat → Bool) (ident : Nat → Bool)
    (activeRecs : List (ImportRecordEntry × Bool × Bool × Bool × Bool)) (blk : Nat → Bool) : Nat → Bool :=
  match fuel with
  | 0 => blk
  | k + 1 =>
    let res := importSharedRound inSource ident activeRecs blk
    if res.2 then importClosure k inSource ident activeRecs res.1 else res.1

def boardImportPlan (snap : ImportTargetSnapshot) (req : BoardImportInput) : BoardImportPlan :=
  let activeRecs := req.records.filter (fun r => !isSkippedImportRecordKind r.kind)
  let hasPersistent := !snap.claimedTaskIDs.isEmpty || !snap.records.isEmpty
  let mode := Proofs.BoardImport.enumField "mode" "chooseImportMode"
    [!snap.cards.isEmpty, snap.hasProblems, hasPersistent]
  if mode == 0 then
    ⟨false, req.tasks, activeRecs⟩
  else
    let inSource : Nat → Bool := fun id => req.tasks.any (·.taskID == id)
    let initPair : (Nat → Bool) × (Nat → Bool) := req.tasks.foldl (fun (idF, blkF) t =>
      let targetCard := snap.cards.find? (·.taskID == t.taskID)
      let inTarget := targetCard.isSome
      let filesSame := targetCard.any (·.content == t.content)
      let ci := Proofs.BoardImport.boolField "cardIdentical" "classifyCard"
        [inTarget, filesSame, snap.claimedTaskIDs.contains t.taskID, snap.blockedTaskIDs.contains t.taskID]
      let cb := Proofs.BoardImport.boolField "cardBlocked" "classifyCard"
        [inTarget, filesSame, snap.claimedTaskIDs.contains t.taskID, snap.blockedTaskIDs.contains t.taskID]
      (fun x => if x == t.taskID then ci else idF x,
       fun x => if x == t.taskID then cb else blkF x)) (fun _ => false, fun _ => false)
    let ident := initPair.1
    let recInfo := activeRecs.map (fun r =>
      let (present, sameContent) := importRecordMatches snap r
      let rSame := Proofs.BoardImport.boolField "recordSame" "classifyRecord" [present, sameContent]
      let rDiff := Proofs.BoardImport.boolField "recordDifferent" "classifyRecord" [present, sameContent]
      let rConf := Proofs.BoardImport.boolField "conflictRecorded" "classifyRecord" [present, sameContent]
      let rProp := Proofs.BoardImport.boolField "propagateOwners" "classifyRecord" [present, sameContent]
      (r, rSame, rDiff, rConf, rProp))
    let recConflicts := recInfo.any (fun (_, _, _, rConf, _) => rConf)
    let directBlk := recInfo.foldl (fun blk (r, _, _, _, rProp) =>
      if rProp then importDirectBlock inSource ident r.owners blk else blk) initPair.2
    let finalBlk := importClosure req.tasks.length inSource ident recInfo directBlk
    let cardConflicts := req.tasks.any (fun t =>
      Proofs.BoardImport.boolField "cardIsConflict" "cardConflict" [finalBlk t.taskID, ident t.taskID])
    let addedCards := req.tasks.filter (fun t =>
      Proofs.BoardImport.enumField "cardAction" "selectCard" [ident t.taskID, finalBlk t.taskID] == 2)
    let copiedRecords := recInfo.filterMap (fun (r, rSame, rDiff, _, _) =>
      let anyBlk := r.owners.any finalBlk
      let hasOwners := !r.owners.isEmpty
      let anyAddedOrAbsent := r.owners.any (fun id =>
        addedCards.any (·.taskID == id) || (!inSource id && !(snap.cards.any (·.taskID == id))))
      if Proofs.BoardImport.enumField "recordAction" "selectRecord"
          [rSame, rDiff, r.kind == .operation, anyBlk, hasOwners, anyAddedOrAbsent] == 0 then
        some r
      else none)
    ⟨recConflicts || cardConflicts, addedCards, copiedRecords⟩

structure HandoffAuthBinding where
  taskID : Nat
  incomingPred : Option Nat
  outgoingSucc : Option Nat
  contractDigest : List String
  integrationTarget : String := "v2"
  deriving DecidableEq, Repr

structure ControlPlaneState where
  cardMgmt : State
  serverReceipt : State
  policy : State
  binding : State
  hostReg : HostRegistry.HostTable
  issueImport : State
  reviewCompaction : State
  clientGC : State
  startupLease : StartupLeaseRecovery.MultiProjectState
  importCount : Nat := 0
  lastImport : Option BoardImportRecord := none
  importedCards : List ImportCardEntry := []
  importedRecords : List ImportRecordEntry := []
  requestTask : RequestKey := (1,0)
  notes : List NoteReceipt := []
  otherRequests : RequestKey → WorkerRequestProgress.JointState := fun _ => WorkerRequestProgress.initJoint
  orderTask : Nat := 1
  otherOrders : Nat → StartOrderWorkerProgress.JointState := fun _ => StartOrderWorkerProgress.initJoint
  execution : Nat → Option ExecutionRecord := fun _ => none
  batches : Nat → Option RuntimeBatch := fun _ => none
  prepareCount : Nat := 0
  prepared : Nat → Option PreparedRun := fun _ => none
  orderSeq : Nat → Nat := fun _ => 0
  handoffActiveEdge : Option (Nat × Nat) := none
  handoffAuths : List HandoffAuthBinding := []
  handoff : State
  shell : Shell → State
  policyLog : List (ProjectPolicyDiskRecovery.PolicyAuditLine Nat Nat Nat Nat Nat)
  bindingLog : List (ProjectBindingRecovery.BindingAuditLine Nat Nat Nat)
  rename : State
  renameLog : List (ProjectRenameRecovery.RenameAuditLine Nat Nat Nat)

def BoardMergeAllowed (conflicts skip : Bool) : Prop :=
  let m := Machines.BoardImport.boardImportMachine
  let p : Params := fun _ => 0
  (step m p (initial m p) ⟨"admitMerge", [boolV conflicts, boolV skip]⟩).isSome = true

instance (conflicts skip : Bool) : Decidable (BoardMergeAllowed conflicts skip) := by
  unfold BoardMergeAllowed
  infer_instance

def CompactionAllowed (retention dryRun : Bool) : Prop :=
  let m := Machines.ReviewCompaction.reviewCompactionMachine
  let p : Params := fun _ => 0
  (match step m p (initial m p)
      ⟨"evalBase", [boolV true, boolV true, boolV true, boolV true, boolV true, boolV retention]⟩ with
    | some s => step m p s ⟨"compact", [boolV dryRun]⟩
    | none => none).isSome = true

theorem refuse_unsafe_maintenance :
    BoardMergeAllowed true true ∧ ¬BoardMergeAllowed true false ∧
    CompactionAllowed true false ∧ ¬CompactionAllowed false false ∧ ¬CompactionAllowed true true :=
  by unfold BoardMergeAllowed CompactionAllowed; decide

def BusinessReady (c : ControlPlaneState) : Prop :=
  c.startupLease.serving = true ∧ c.startupLease.closing = false

def PolicyBindingReady (c : ControlPlaneState) : Prop :=
  lookup "broken" c.policy = some (boolV false) ∧
  lookup "writePhase" c.policy = some (enumV 0) ∧
  lookup "broken" c.binding = some (boolV false) ∧
  lookup "phase" c.binding = some (enumV 0)

def RenameReady (c : ControlPlaneState) : Prop :=
  lookup "registered" c.rename = some (boolV true) ∧
  lookup "broken" c.rename = some (boolV false) ∧
  lookup "phase" c.rename = some (enumV 0)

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
  handoff := initial HandoffContract.M cp.handoff
  shell := fun k => initial k.machine (cp.shellParams k)
  policyLog := []
  bindingLog := []
  rename := initial ProjectRename.M cp.rename
  renameLog := []
  issueImport := initial IssueImport.M cp.issueImport
  reviewCompaction := initial Machines.ReviewCompaction.reviewCompactionMachine cp.reviewCompaction
  clientGC := initial Machines.ClientGCRemoval.clientGCRemovalMachine cp.clientGC
  startupLease := StartupLeaseRecovery.initialMultiProjectState t0 exp0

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

structure ControlPlaneInv (cp : ControlPlaneParams) (c : ControlPlaneState) : Prop where
  shellReach : ∀ k : Shell, Reachable k.machine (cp.shellParams k) (c.shell k)
  handoffReach : Reachable HandoffContract.M cp.handoff c.handoff
  policyReach : Reachable ProjectPolicy.M cp.policy c.policy
  bindingReach : Reachable ProjectBinding.M cp.binding c.binding
  renameReach : Reachable ProjectRename.M cp.rename c.rename
  cardMgmtInv : CardManagement.Inv cp.cardMgmt c.cardMgmt
  serverReceiptInv : ServerReceipt.Inv cp.serverReceipt c.serverReceipt
  policyInv : ProjectPolicy.Inv cp.policy c.policy
  bindingInv : ProjectBinding.Inv cp.binding c.binding
  renameInv : ProjectRename.Inv cp.rename c.rename
  renameJournal : ∃ x : ProjectRename.PR, c.rename = ProjectRename.enc x ∧
    ∀ name : Nat, ProjectRenameJournal.RenameJournal cp.rename x ⟨name, x.renameRev⟩ c.renameLog
  bindingJournal : ∃ x : ProjectBinding.PB, c.binding = ProjectBinding.enc x ∧
    ∀ remote : Nat, ProjectBindingJournal.BindingJournal cp.binding x
      (ProjectBindingJournal.diskOf x remote) c.bindingLog
  hostRegReach : HostRegistry.RegistryReachable cp.hostMaxR c.hostReg
  issueImportInv : IssueImport.Inv cp.issueImport c.issueImport
  reviewCompactionInv : ReviewCompaction.Inv cp.reviewCompaction c.reviewCompaction
  clientGCInv : ClientGCRemoval.Inv cp.clientGC c.clientGC
  startupLeaseInv : StartupLeaseInv cp.startupTTL c.startupLease

theorem initialControlPlane_inv (cp : ControlPlaneParams) (t0 : Nat) (exp0 : String → Nat) :
    ControlPlaneInv cp (initialControlPlane cp t0 exp0) where
  shellReach := fun _ => .init
  handoffReach := .init
  policyReach := .init
  bindingReach := .init
  renameReach := .init
  cardMgmtInv := CardManagement.init cp.cardMgmt
  serverReceiptInv := ServerReceipt.init cp.serverReceipt
  policyInv := ProjectPolicy.init cp.policy
  bindingInv := ProjectBinding.init cp.binding
  renameInv := ProjectRename.init cp.rename
  renameJournal := ⟨⟨false, 0, false, 0, 0, 0⟩, rfl, fun _ =>
    .settled ⟨⟨Nat.zero_le _, (by intro w h; cases h), List.nodup_nil, List.nodup_nil, List.nodup_nil,
      (by intro r h; cases h)⟩, (by intro w h; cases h)⟩ rfl (by decide)⟩
  bindingJournal := ⟨_, rfl, ProjectBindingJournal.binding_journal_init cp.binding⟩
  hostRegReach := .init
  issueImportInv := IssueImport.init cp.issueImport
  reviewCompactionInv := ReviewCompaction.init cp.reviewCompaction
  clientGCInv := ClientGCRemoval.init cp.clientGC
  startupLeaseInv := initialStartupLeaseInv cp.startupTTL t0 exp0

def HandoffStandaloneEvent (e : Event) : Prop :=
  e.name = "confirmStopWrite" ∨
  e.name = "mutateFrozenEdge" ∨
  e.name = "contractDrift" ∨
  e.name = "controlledUpdate" ∨
  e.name = "predWrite" ∨
  e.name = "breakChain" ∨
  e.name = "completeTail" ∨
  e.name = "predComplete" ∨
  e.name = "expireStopWrite"

structure RenameEnabled (cp : ControlPlaneParams) (c : ControlPlaneState) (e : Event) (s : State) : Prop where
  ready : BusinessReady c
  policyIdle : lookup "writePhase" c.policy = some (enumV 0)
  bindingIdle : lookup "phase" c.binding = some (enumV 0)
  ordinary : e.name ≠ "recoverOpen"
  accepted : step ProjectRename.M cp.rename c.rename e = some s

structure RenameSettled (cp : ControlPlaneParams) (c : ControlPlaneState)
    (disk : ProjectRenameRecovery.RenameDisk Nat)
    (stored : List (ProjectRenameRecovery.RenameAuditLine Nat Nat Nat))
    (x : ProjectRename.PR) (log' : List (ProjectRenameRecovery.RenameAuditLine Nat Nat Nat)) : Prop where
  encoded : c.rename = ProjectRename.enc x
  rev : disk.renameRev = x.renameRev
  read : ProjectRenameJournal.RenameLogRead cp.rename disk c.renameLog stored
  settled : ProjectRenameRecovery.settleRenameLog cp.rename disk stored = some log'

structure BindingEnabled (cp : ControlPlaneParams) (c : ControlPlaneState) (e : Event) (s : State) : Prop where
  ready : BusinessReady c
  policyIdle : lookup "writePhase" c.policy = some (enumV 0)
  policyClean : lookup "broken" c.policy = some (boolV false)
  ordinary : e.name ≠ "recoverOpen"
  accepted : step ProjectBinding.M cp.binding c.binding e = some s

structure BindingSettled (cp : ControlPlaneParams) (c : ControlPlaneState)
    (disk : ProjectBindingRecovery.BindingDisk Nat)
    (stored : List (ProjectBindingRecovery.BindingAuditLine Nat Nat Nat))
    (x : ProjectBinding.PB) (log' : List (ProjectBindingRecovery.BindingAuditLine Nat Nat Nat)) : Prop where
  encoded : c.binding = ProjectBinding.enc x
  rev : disk.bindingRev = x.bindingRev
  kind : disk.kind = x.kind
  read : ProjectBindingJournal.BindingLogRead cp.binding disk c.bindingLog stored
  settled : ProjectBindingRecovery.settleBindingLog cp.binding disk stored = some log'

inductive ControlPlaneStep (cp : ControlPlaneParams) : ControlPlaneState → ControlPlaneState → Prop where
  | shell {c : ControlPlaneState} (k : Shell) {e : Event} {s : State}
      (h : ShellEnabled cp c k e s) : ControlPlaneStep cp c (putShell c k s)
  | handoffStandalone {c : ControlPlaneState} {e : Event} {s' : State}
      (ready : BusinessReady c)
      (pol : PolicyBindingReady c)
      (standalone : HandoffStandaloneEvent e)
      (h : step HandoffContract.M cp.handoff c.handoff e = some s') :
      ControlPlaneStep cp c { c with handoff := s' }
  | handoffRevokeAuth {c : ControlPlaneState} {e : Event} {s' : State}
      (ready : BusinessReady c)
      (pol : PolicyBindingReady c)
      (ev : e.name = "revokeAuth")
      (h : step HandoffContract.M cp.handoff c.handoff e = some s') :
      ControlPlaneStep cp c { c with handoff := s', handoffAuths := [] }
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
  | recoverBinding {c : ControlPlaneState} {x : ProjectBinding.PB}
      {disk : ProjectBindingRecovery.BindingDisk Nat}
      {stored log' : List (ProjectBindingRecovery.BindingAuditLine Nat Nat Nat)}
      (h : BindingSettled cp c disk stored x log') :
      ControlPlaneStep cp c { c with
        binding := ProjectBinding.enc (ProjectBinding.recovered x), bindingLog := log' }
  | recoverRename {c : ControlPlaneState} {x : ProjectRename.PR}
      {disk : ProjectRenameRecovery.RenameDisk Nat}
      {stored log' : List (ProjectRenameRecovery.RenameAuditLine Nat Nat Nat)}
      (h : RenameSettled cp c disk stored x log') :
      ControlPlaneStep cp c { c with
        rename := ProjectRename.enc (ProjectRename.recovered x), renameLog := log' }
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
      (ordinary : e.name ≠ "recoverOpen")
      (h : step ProjectPolicy.M cp.policy c.policy e = some s') :
      ControlPlaneStep cp c { c with policy := s' }
  | binding {c : ControlPlaneState} {e : Event} {s' : State} {x : ProjectBinding.PB}
      {rows : List (ProjectBindingRecovery.BindingAuditLine Nat Nat Nat)}
      (h : BindingEnabled cp c e s') (encoded : c.binding = ProjectBinding.enc x)
      (written : ProjectBindingJournal.BindingRows x c.bindingLog e rows) :
      ControlPlaneStep cp c { c with binding := s', bindingLog := c.bindingLog ++ rows }
  | rename {c : ControlPlaneState} {e : Event} {s' : State} {x : ProjectRename.PR}
      {rows : List (ProjectRenameRecovery.RenameAuditLine Nat Nat Nat)}
      (h : RenameEnabled cp c e s') (encoded : c.rename = ProjectRename.enc x)
      (written : ProjectRenameJournal.RenameRows x c.renameLog e rows) :
      ControlPlaneStep cp c { c with rename := s', renameLog := c.renameLog ++ rows }
  | hostHeartbeat {c : ControlPlaneState} (inp : HostRegistry.HeartbeatInput)
      {reg' : HostRegistry.HostTable} {ok : Bool}
      (ready : BusinessReady c)
      (hRes : HostRegistry.registryStep cp.hostMaxR c.hostReg inp = (reg', ok)) :
      ControlPlaneStep cp c { c with hostReg := reg' }
  | issueImport {c : ControlPlaneState} {e : Event} {s' : State}
      (ready : BusinessReady c)
      (h : step IssueImport.M cp.issueImport c.issueImport e = some s') :
      ControlPlaneStep cp c { c with issueImport := s' }
  | reviewCompaction {c : ControlPlaneState} {e : Event} {s' : State}
      (ready : BusinessReady c)
      (retention dryRun : Bool)
      (guard : CompactionAllowed retention dryRun)
      (h : step Machines.ReviewCompaction.reviewCompactionMachine cp.reviewCompaction c.reviewCompaction e = some s') :
      ControlPlaneStep cp c { c with reviewCompaction := s' }
  | clientGC {c : ControlPlaneState} {e : Event} {s' : State}
      (ready : BusinessReady c)
      (admit : e.name = "writeRecord" → lookup "phase" (c.shell .clientGCAdmission) = some (enumV 3))
      (h : step Machines.ClientGCRemoval.clientGCRemovalMachine cp.clientGC c.clientGC e = some s') :
      ControlPlaneStep cp c { c with clientGC := s' }
  | startupLoad {c : ControlPlaneState} {sl' : StartupLeaseRecovery.MultiProjectState}
      (h : StartupLeaseRecovery.ServerLoadStep cp.startupTTL c.startupLease sl') :
      ControlPlaneStep cp c { c with startupLease := sl' }
  | importBoard {c : ControlPlaneState} (ready : BusinessReady c)
      (snap : ImportTargetSnapshot) (req : BoardImportInput)
      (merge : BoardMergeAllowed (boardImportPlan snap req).hasConflicts req.skipConflicts) :
      ControlPlaneStep cp c
        { c with
          importCount := c.importCount + 1
          lastImport := some ⟨req.route, req.tasks, req.records,
            (boardImportPlan snap req).hasConflicts, req.skipConflicts⟩
          importedCards := c.importedCards ++ (boardImportPlan snap req).addedCards
          importedRecords := c.importedRecords ++ (boardImportPlan snap req).copiedRecords }

theorem rename_settled_log {cp : ControlPlaneParams} {c : ControlPlaneState}
    (hi : ControlPlaneInv cp c) {disk : ProjectRenameRecovery.RenameDisk Nat}
    {stored log' : List (ProjectRenameRecovery.RenameAuditLine Nat Nat Nat)} {x : ProjectRename.PR}
    (h : RenameSettled cp c disk stored x log') :
    log' = ProjectRenameRecovery.startupVoidRenameLog cp.rename disk c.renameLog ∧
    ProjectRenameJournal.RenameJournal cp.rename (ProjectRename.recovered x) disk log' ∧
    (x.attempt = 1 → ∃ before w, c.renameLog = before ++ [.write w] ∧ w.rev = x.attemptRev ∧
      log' = c.renameLog ++ [.void w.attemptId]) := by
  obtain ⟨x', hx, hj⟩ := hi.renameJournal
  obtain rfl : x = x' := ProjectRename.enc_inj (h.encoded.symm.trans hx)
  obtain ⟨name, r⟩ := disk
  obtain rfl : r = x.renameRev := h.rev
  exact ProjectRenameJournal.rename_journal_recover (hx ▸ hi.renameReach) (hj name) h.read h.settled

theorem binding_settled_log {cp : ControlPlaneParams} {c : ControlPlaneState}
    (hi : ControlPlaneInv cp c) {disk : ProjectBindingRecovery.BindingDisk Nat}
    {stored log' : List (ProjectBindingRecovery.BindingAuditLine Nat Nat Nat)} {x : ProjectBinding.PB}
    (h : BindingSettled cp c disk stored x log') :
    log' = ProjectBindingRecovery.startupVoidBindingLog cp.binding disk c.bindingLog ∧
    ProjectBindingJournal.BindingJournal cp.binding (ProjectBinding.recovered x) disk log' ∧
    (x.attempt = 1 → ∃ before w, c.bindingLog = before ++ [.write w] ∧ w.rev = x.attemptRev ∧
      log' = c.bindingLog ++ [.void w.attemptId]) := by
  obtain ⟨x', hx, hj⟩ := hi.bindingJournal
  obtain rfl : x = x' := ProjectBinding.enc_inj (h.encoded.symm.trans hx)
  obtain ⟨remote, k, r⟩ := disk
  obtain rfl : r = x.bindingRev := h.rev
  obtain rfl : k = x.kind := h.kind
  exact ProjectBindingJournal.binding_journal_recover (hx ▸ hi.bindingReach) (hj remote) h.read h.settled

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
  | handoffStandalone _ _ _ hs => exact { hInv with handoffReach := .step _ hInv.handoffReach hs }
  | handoffRevokeAuth _ _ _ hs => exact { hInv with handoffReach := .step _ hInv.handoffReach hs }
  | recoverPolicy _ _ _ _ _ h t _ _ =>
    have hr := t.reachable (h ▸ hInv.policyReach)
    exact { hInv with policyReach := hr, policyInv := ProjectPolicy.reachable_inv hr }
  | recoverBinding h =>
    rename_i x disk stored log'
    have hx := h.encoded ▸ hInv.bindingReach
    have hr := (ProjectBindingRecovery.binding_recovered_settles hx).1.reachable hx
    exact { hInv with
      bindingReach := hr
      bindingInv := ProjectBinding.reachable_inv hr
      bindingJournal := by
        refine ⟨_, rfl, fun remote => ?_⟩
        obtain ⟨x', hx', hj⟩ := hInv.bindingJournal
        obtain rfl : x = x' := ProjectBinding.enc_inj (h.encoded.symm.trans hx')
        have valid := ProjectBindingJournal.binding_journal_recoverable hx (hj remote)
        have same : ProjectBindingRecovery.startupVoidBindingLog cp.binding disk c.bindingLog =
            ProjectBindingRecovery.startupVoidBindingLog cp.binding
              (ProjectBindingJournal.diskOf x remote) c.bindingLog := by
          obtain ⟨_, k, r⟩ := disk
          obtain rfl : r = x.bindingRev := h.rev
          obtain rfl : k = x.kind := h.kind
          rfl
        rw [(binding_settled_log hInv h).1, same]
        exact (ProjectBindingJournal.binding_journal_recover hx (hj remote) (.inl rfl)
          (ProjectBindingRecovery.binding_startupVoidLog_sound_and_idempotent valid).1).2.1 }
  | recoverRename h =>
    rename_i x disk stored log'
    have hx := h.encoded ▸ hInv.renameReach
    have hr := (ProjectRenameRecovery.rename_recovered_settles hx).1.reachable hx
    exact { hInv with
      renameReach := hr
      renameInv := ProjectRename.reachable_inv hr
      renameJournal := by
        refine ⟨_, rfl, fun name => ?_⟩
        obtain ⟨x', hx', hj⟩ := hInv.renameJournal
        obtain rfl : x = x' := ProjectRename.enc_inj (h.encoded.symm.trans hx')
        have hlog := (rename_settled_log hInv h).1
        have valid := ProjectRenameJournal.rename_journal_recoverable hx (hj name)
        obtain ⟨settled, _⟩ := ProjectRenameRecovery.rename_startupVoidLog_sound_and_idempotent valid
        have same : ProjectRenameRecovery.startupVoidRenameLog cp.rename disk c.renameLog =
            ProjectRenameRecovery.startupVoidRenameLog cp.rename
              (⟨name, x.renameRev⟩ : ProjectRenameRecovery.RenameDisk Nat) c.renameLog := by
          obtain ⟨n, r⟩ := disk
          obtain rfl : r = x.renameRev := h.rev
          rfl
        rw [hlog, same]
        exact (ProjectRenameJournal.rename_journal_recover hx (hj name) (.inl rfl) settled).2.1 }
  | cardMgmt _ hs => exact { hInv with cardMgmtInv := CardManagement.step_inv _ _ _ _ hInv.cardMgmtInv hs }
  | serverReceipt _ hs => exact { hInv with serverReceiptInv := ServerReceipt.step_inv _ _ _ _ hInv.serverReceiptInv hs }
  | policy _ _ hs => exact { hInv with policyReach := .step _ hInv.policyReach hs, policyInv := ProjectPolicy.step_inv _ _ _ _ hInv.policyInv hs }
  | binding h encoded written =>
    obtain ⟨x, hx, hj⟩ := hInv.bindingJournal
    obtain rfl := ProjectBinding.enc_inj (encoded.symm.trans hx)
    exact { hInv with
      bindingReach := .step _ hInv.bindingReach h.accepted
      bindingInv := ProjectBinding.step_inv _ _ _ _ hInv.bindingInv h.accepted
      bindingJournal := ProjectBindingJournal.binding_journal_step
        (hx ▸ hInv.bindingReach) hj h.ordinary (hx ▸ h.accepted) written }
  | rename h encoded written =>
    obtain ⟨x, hx, hj⟩ := hInv.renameJournal
    obtain rfl := ProjectRename.enc_inj (encoded.symm.trans hx)
    exact { hInv with
      renameReach := .step _ hInv.renameReach h.accepted
      renameInv := ProjectRename.step_inv _ _ _ _ hInv.renameInv h.accepted
      renameJournal := ProjectRenameJournal.rename_journal_step
        (hx ▸ hInv.renameReach) hj h.ordinary (hx ▸ h.accepted) written }
  | hostHeartbeat inp _ hRes => exact { hInv with hostRegReach := .step inp hInv.hostRegReach hRes }
  | issueImport _ hs => exact { hInv with issueImportInv := IssueImport.step_inv _ _ _ _ hInv.issueImportInv hs }
  | reviewCompaction _ _ _ _ hs => exact { hInv with reviewCompactionInv := ReviewCompaction.step_inv _ _ _ _ hInv.reviewCompactionInv hs }
  | clientGC _ _ hs => exact { hInv with clientGCInv := ClientGCRemoval.step_inv _ _ _ _ hInv.clientGCInv hs }
  | startupLoad hs => exact { hInv with startupLeaseInv := startupLoadStep_preserves_inv hInv.startupLeaseInv hs }
  | importBoard => exact { hInv with }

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
    BusinessReady (servingControlPlane cp t0 exp0) := ⟨rfl, rfl⟩

theorem servingControlPlane_policyBindingReady (cp : ControlPlaneParams) (t0 : Nat) (exp0 : String → Nat) :
    PolicyBindingReady (servingControlPlane cp t0 exp0) := ⟨rfl, rfl, rfl, rfl⟩

theorem shell_conforms {cp : ControlPlaneParams} {c : ControlPlaneState}
    (hi : ControlPlaneInv cp c) (k : Shell) :
    k.machine.StateConforms (cp.shellParams k) (c.shell k) :=
  reachable_conforms k.typed (hi.shellReach k)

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

theorem closing_refuses_shell {c : ControlPlaneState} (cp : ControlPlaneParams)
    (_ready : BusinessReady c) :
    ∃ d, ControlPlaneStep cp c d ∧ d.startupLease.closing = true ∧
      (∀ k e s, ¬ShellEnabled cp d k e s) := by
  refine ⟨_, .startupLoad .beginClosing, rfl, ?_⟩
  intro k e s h
  cases h.1.2

theorem binding_reopen_settles {cp : ControlPlaneParams} {c : ControlPlaneState}
    (hi : ControlPlaneInv cp c) {x : ProjectBinding.PB} (hx : c.binding = ProjectBinding.enc x)
    (disk : ProjectBindingRecovery.BindingDisk Nat) (rev : disk.bindingRev = x.bindingRev)
    (kind : disk.kind = x.kind)
    {stored : List (ProjectBindingRecovery.BindingAuditLine Nat Nat Nat)}
    (read : ProjectBindingJournal.BindingLogRead cp.binding disk c.bindingLog stored) :
    ProjectBindingRecovery.BindingRecordsValid cp.binding disk c.bindingLog ∧
    BindingSettled cp c disk stored x
      (ProjectBindingRecovery.startupVoidBindingLog cp.binding disk c.bindingLog) := by
  have valid : ProjectBindingRecovery.BindingRecordsValid cp.binding disk c.bindingLog := by
    obtain ⟨x', hx', hj⟩ := hi.bindingJournal
    obtain rfl : x = x' := ProjectBinding.enc_inj (hx.symm.trans hx')
    obtain ⟨remote, k, r⟩ := disk
    obtain rfl : r = x.bindingRev := rev
    obtain rfl : k = x.kind := kind
    exact ProjectBindingJournal.binding_journal_recoverable (hx ▸ hi.bindingReach) (hj remote)
  obtain ⟨settled, _, _, _, _, _, again⟩ :=
    ProjectBindingRecovery.binding_startupVoidLog_sound_and_idempotent valid
  exact ⟨valid, hx, rev, kind, read, by rcases read with rfl | rfl <;> assumption⟩

theorem policy_binding_reopen {cp : ControlPlaneParams} {c : ControlPlaneState}
    (hi : ControlPlaneInv cp c) {x : ProjectPolicy.PP} {b : ProjectBinding.PB}
    (hp : c.policy = ProjectPolicy.enc x) (hb : c.binding = ProjectBinding.enc b)
    (pd : ProjectPolicyDiskRecovery.PolicyDisk Nat) (pv : pd.Valid)
    (pr : pd.rev = x.rev) (pe : pd.epoch.isSome = x.hasEpoch)
    (pl : List (ProjectPolicyDiskRecovery.PolicyAuditLine Nat Nat Nat Nat Nat))
    (bd : ProjectBindingRecovery.BindingDisk Nat)
    (br : bd.bindingRev = b.bindingRev) (bk : bd.kind = b.kind)
    {stored : List (ProjectBindingRecovery.BindingAuditLine Nat Nat Nat)}
    (read : ProjectBindingJournal.BindingLogRead cp.binding bd c.bindingLog stored) :
    ∃ d, WorkflowProgress.Path (ControlPlaneStep cp) c d ∧ PolicyBindingReady d ∧
      d.policyLog = ProjectPolicyDiskRecovery.startupVoidPolicyLog cp.policy pd (c.policyLog ++ pl) ∧
      d.bindingLog = ProjectBindingRecovery.startupVoidBindingLog cp.binding bd c.bindingLog := by
  obtain ⟨y, t, recP⟩ := ProjectPolicyRecovery.policy_recovery_converges (x := x) (p := cp.policy)
    (hp ▸ hi.policyReach)
  have h := (binding_reopen_settles hi hb bd br bk read).2
  refine ⟨_, .cons (.recoverPolicy pd pv pr pe pl hp t recP.idle recP.notBroken)
    (.cons (.recoverBinding (disk := bd) (stored := stored) (x := b)
      ⟨h.encoded, h.rev, h.kind, h.read, h.settled⟩) (.nil _)), ?_, rfl, rfl⟩
  simp [PolicyBindingReady, ProjectPolicy.enc, ProjectBinding.enc, ProjectBinding.recovered, lookup,
    recP.idle, recP.notBroken]

theorem rename_reopen {cp : ControlPlaneParams} {c : ControlPlaneState}
    (hi : ControlPlaneInv cp c) {x : ProjectRename.PR}
    (hx : c.rename = ProjectRename.enc x) (registered : x.registered = true)
    (disk : ProjectRenameRecovery.RenameDisk Nat) (rev : disk.renameRev = x.renameRev)
    {stored : List (ProjectRenameRecovery.RenameAuditLine Nat Nat Nat)}
    (read : ProjectRenameJournal.RenameLogRead cp.rename disk c.renameLog stored) :
    ∃ d : ControlPlaneState,
      ControlPlaneStep cp c d ∧ ControlPlaneInv cp d ∧
      RenameSettled cp c disk stored x d.renameLog ∧
      d = { c with rename := ProjectRename.enc (ProjectRename.recovered x), renameLog := d.renameLog } ∧
      (∀ w, .write w ∈ c.renameLog → ¬ ProjectRenameRecovery.renameAppliedTo disk w →
        ProjectRenameRecovery.voidedRenameAttempts d.renameLog w.attemptId = true) ∧
      ProjectRenameRecovery.RenameRecovered cp.rename x (ProjectRename.recovered x) 0 ∧
      RenameReady d ∧ (PolicyBindingReady c → PolicyBindingReady d) := by
  have hr : Reachable ProjectRename.M cp.rename (ProjectRename.enc x) := hx ▸ hi.renameReach
  have recR := (ProjectRenameRecovery.rename_recovered_settles hr).2
  have valid : ProjectRenameRecovery.RenameRecordsValid cp.rename disk c.renameLog := by
    obtain ⟨x', hx', hj⟩ := hi.renameJournal
    obtain rfl : x = x' := ProjectRename.enc_inj (hx.symm.trans hx')
    obtain ⟨name, r⟩ := disk
    obtain rfl : r = x.renameRev := rev
    exact ProjectRenameJournal.rename_journal_recoverable hr (hj name)
  obtain ⟨settled, _, _, voided, _, _, again⟩ :=
    ProjectRenameRecovery.rename_startupVoidLog_sound_and_idempotent valid
  have h : RenameSettled cp c disk stored x
      (ProjectRenameRecovery.startupVoidRenameLog cp.rename disk c.renameLog) :=
    ⟨hx, rev, read, by rcases read with rfl | rfl <;> assumption⟩
  refine ⟨_, .recoverRename h, controlPlaneStep_preserves_inv (.recoverRename h) hi, h, rfl, voided, recR, ?_, id⟩
  simp [RenameReady, ProjectRename.enc, ProjectRename.recovered, lookup, registered]

theorem rename_reopen_always_possible {cp : ControlPlaneParams} {c : ControlPlaneState}
    (hi : ControlPlaneInv cp c) (registered : lookup "registered" c.rename = some (boolV true)) :
    ∃ x disk d, RenameSettled cp c disk c.renameLog x d.renameLog ∧ ControlPlaneStep cp c d ∧
      ControlPlaneInv cp d ∧ RenameReady d := by
  obtain ⟨x, hx, _⟩ := hi.renameJournal
  have hreg : x.registered = true := by
    rw [hx] at registered; simpa [ProjectRename.enc, lookup, boolV] using registered
  obtain ⟨d, hd, hid, hs, _, _, _, ready, _⟩ := rename_reopen hi hx hreg ⟨0, x.renameRev⟩ rfl (.inl rfl)
  exact ⟨x, _, d, hs, hd, hid, ready⟩

theorem rename_lost_row_keeps_closed {cp : ControlPlaneParams} {c : ControlPlaneState}
    {stored : List (ProjectRenameRecovery.RenameAuditLine Nat Nat Nat)}
    {row : ProjectRenameRecovery.RenameAuditLine Nat Nat Nat}
    (written : row ∈ c.renameLog) (lost : row ∉ stored) (disk : ProjectRenameRecovery.RenameDisk Nat)
    (x : ProjectRename.PR) (log' : List (ProjectRenameRecovery.RenameAuditLine Nat Nat Nat)) :
    ¬ RenameSettled cp c disk stored x log' :=
  fun h => ProjectRenameJournal.rename_lost_row_not_read written lost h.read

theorem rename_enabled_steps {cp : ControlPlaneParams} {c : ControlPlaneState}
    (hi : ControlPlaneInv cp c) {e : Event} {s : State} (h : RenameEnabled cp c e s) :
    ∃ rows, ControlPlaneStep cp c { c with rename := s, renameLog := c.renameLog ++ rows } := by
  obtain ⟨x, hx, hj⟩ := hi.renameJournal
  obtain ⟨rows, written⟩ := ProjectRenameJournal.rename_rows_exist (hj 0) (hx ▸ h.accepted)
  exact ⟨rows, .rename h hx written⟩

theorem rename_refused_until_reopen {cp : ControlPlaneParams} {c : ControlPlaneState}
    (hi : ControlPlaneInv cp c) {x : ProjectRename.PR} (hx : c.rename = ProjectRename.enc x)
    (broken : x.broken = true) (e : Event) (s : State) : ¬ RenameEnabled cp c e s := by
  intro h
  have hr : Reachable ProjectRename.M cp.rename (ProjectRename.enc x) := hx ▸ hi.renameReach
  obtain ⟨_, _, _, _, only, _, _⟩ := (ProjectRename.rename_crash_audit_soundness_and_broken_lock hr).2.1 broken
  exact h.ordinary (by rw [(only e s (hx ▸ h.accepted)).1])

theorem rename_broken_clears_only_by_settlement {cp : ControlPlaneParams} {c d : ControlPlaneState}
    (hi : ControlPlaneInv cp c) {x : ProjectRename.PR} (hx : c.rename = ProjectRename.enc x)
    (broken : x.broken = true) (h : ControlPlaneStep cp c d) (changed : d.rename ≠ c.rename) :
    ∃ disk stored, RenameSettled cp c disk stored x d.renameLog ∧
      d.rename = ProjectRename.enc (ProjectRename.recovered x) ∧
      ∃ before w, c.renameLog = before ++ [.write w] ∧ w.rev = x.attemptRev ∧
        d.renameLog = c.renameLog ++ [.void w.attemptId] := by
  have hr : Reachable ProjectRename.M cp.rename (ProjectRename.enc x) := hx ▸ hi.renameReach
  cases h with
  | recoverRename h =>
    rename_i x' disk stored log'
    obtain rfl : x = x' := ProjectRename.enc_inj (hx.symm.trans h.encoded)
    exact ⟨disk, stored, h, rfl, (rename_settled_log hi h).2.2
      ((ProjectRename.props_of_reach hr).brokenState broken).2.2⟩
  | rename h _ _ => exact absurd h (rename_refused_until_reopen hi hx broken _ _)
  | _ => exact absurd rfl changed

def renameCut (cp : ControlPlaneParams) (t0 : Nat) (exp0 : String → Nat) (x : ProjectRename.PR)
    (log : List (ProjectRenameRecovery.RenameAuditLine Nat Nat Nat)) : ControlPlaneState :=
  { servingControlPlane cp t0 exp0 with rename := ProjectRename.enc x, renameLog := log }

private theorem renameCut_step {cp : ControlPlaneParams} {t0 : Nat} {exp0 : String → Nat}
    {x y : ProjectRename.PR} {log rows : List (ProjectRenameRecovery.RenameAuditLine Nat Nat Nat)} {e : Event}
    (ordinary : e.name ≠ "recoverOpen")
    (accepted : step ProjectRename.M cp.rename (ProjectRename.enc x) e = some (ProjectRename.enc y))
    (written : ProjectRenameJournal.RenameRows x log e rows) :
    ControlPlaneStep cp (renameCut cp t0 exp0 x log) (renameCut cp t0 exp0 y (log ++ rows)) := by
  obtain ⟨_, hpol, _, hbind⟩ := servingControlPlane_policyBindingReady cp t0 exp0
  exact .rename (c := renameCut cp t0 exp0 x log) (x := x)
    ⟨servingControlPlane_ready cp t0 exp0, hpol, hbind, ordinary, accepted⟩ rfl written

private theorem renameCut_begun (cp : ControlPlaneParams) (t0 : Nat) (exp0 : String → Nat)
    (hmax : cp.rename "maxRev" = 2) :
    WorkflowProgress.Path (ControlPlaneStep cp) (initialControlPlane cp t0 exp0)
      (renameCut cp t0 exp0 ⟨true, 0, false, 1, 1, 1⟩ [.write ⟨1, 1, 9, 100⟩]) := by
  refine (initial_to_servingControlPlane cp t0 exp0).append ?_
  refine .cons (renameCut_step (x := ⟨false, 0, false, 0, 0, 0⟩) (y := ⟨true, 0, false, 0, 0, 0⟩)
    (log := []) (rows := []) (e := ⟨"registerInit", []⟩) (by decide)
    (by rw [ProjectRename.step_registerInit]; simp) (.silent (by decide) (by decide))) ?_
  refine .cons (renameCut_step (y := ⟨true, 0, false, 1, 1, 1⟩) (rows := [.write ⟨1, 1, 9, 100⟩])
    (e := ProjectRenameRecovery.cleanBegin) (by decide) ?_
    (.begun ⟨1, 1, 9, 100⟩ rfl rfl ⟨by simp, by simp⟩ (by simp))) (.nil _)
  rw [ProjectRenameRecovery.cleanBegin, ProjectRename.beginEv, ProjectRename.step_renameBegin]
  simp [ProjectRename.ReadyFor, ProjectRename.RealAllowed, ProjectRename.anyBlocker, hmax]

theorem witness_rename_void_failed_cut_requires_settlement (cp : ControlPlaneParams) (t0 : Nat)
    (exp0 : String → Nat) (hmax : cp.rename "maxRev" = 2) :
    let c := renameCut cp t0 exp0 ⟨true, 0, true, 0, 1, 1⟩ [.write ⟨1, 1, 9, 100⟩]
    let disk : ProjectRenameRecovery.RenameDisk Nat := ⟨0, 0⟩
    WorkflowProgress.Path (ControlPlaneStep cp) (initialControlPlane cp t0 exp0) c ∧
    (∀ e s, ¬ RenameEnabled cp c e s) ∧
    (∀ x log', ¬ RenameSettled cp c disk [] x log') ∧
    (∀ x log', ¬ RenameSettled cp c disk [.write ⟨1, 3, 9, 100⟩] x log') ∧
    ∃ x d, RenameSettled cp c disk [.write ⟨1, 1, 9, 100⟩] x d.renameLog ∧ ControlPlaneStep cp c d ∧
      d.renameLog = [.write ⟨1, 1, 9, 100⟩, .void 1] ∧ RenameReady d := by
  intro c disk
  have path : WorkflowProgress.Path (ControlPlaneStep cp) (initialControlPlane cp t0 exp0) c :=
    (renameCut_begun cp t0 exp0 hmax).append (.cons (renameCut_step (rows := [])
      (e := ⟨"renameVoidFailed", []⟩) (by decide) (by rw [ProjectRename.step_renameVoidFailed]; simp)
      (.silent (by decide) (by decide))) (.nil _))
  have hi := controlPath_inv path (initialControlPlane_inv cp t0 exp0)
  have hx : c.rename = ProjectRename.enc ⟨true, 0, true, 0, 1, 1⟩ := rfl
  have row : .write ⟨1, 1, 9, 100⟩ ∈ c.renameLog := .head _
  obtain ⟨d, hd, _, hs, _, _, _, ready, _⟩ := rename_reopen hi hx rfl disk rfl (.inl rfl)
  obtain ⟨before, w, hlog, _, hd'⟩ := (rename_settled_log hi hs).2.2 rfl
  have hw : some (ProjectRenameRecovery.RenameAuditLine.write ⟨1, 1, 9, 100⟩) = some (.write w) :=
    (congrArg List.getLast? hlog).trans List.getLast?_concat
  cases hw
  exact ⟨path, rename_refused_until_reopen hi hx rfl,
    rename_lost_row_keeps_closed row (by decide) disk, rename_lost_row_keeps_closed row (by decide) disk,
    _, d, hs, hd, hd', ready⟩

theorem witness_rename_reused_revision_requires_current_row (cp : ControlPlaneParams) (t0 : Nat)
    (exp0 : String → Nat) (hmax : cp.rename "maxRev" = 2) :
    let c := renameCut cp t0 exp0 ⟨true, 0, true, 0, 1, 1⟩
      [.write ⟨1, 1, 9, 100⟩, .void 1, .write ⟨2, 1, 10, 200⟩]
    let disk : ProjectRenameRecovery.RenameDisk Nat := ⟨0, 0⟩
    WorkflowProgress.Path (ControlPlaneStep cp) (initialControlPlane cp t0 exp0) c ∧
    (∀ e s, ¬ RenameEnabled cp c e s) ∧
    (∀ x log', ¬ RenameSettled cp c disk [.write ⟨1, 1, 9, 100⟩, .void 1] x log') ∧
    ∃ x d, RenameSettled cp c disk [.write ⟨1, 1, 9, 100⟩, .void 1, .write ⟨2, 1, 10, 200⟩] x d.renameLog ∧
      ControlPlaneStep cp c d ∧
      d.renameLog = [.write ⟨1, 1, 9, 100⟩, .void 1, .write ⟨2, 1, 10, 200⟩, .void 2] ∧ RenameReady d := by
  intro c disk
  have path : WorkflowProgress.Path (ControlPlaneStep cp) (initialControlPlane cp t0 exp0) c := by
    refine (renameCut_begun cp t0 exp0 hmax).append ?_
    refine .cons (renameCut_step (y := ⟨true, 0, false, 0, 3, 1⟩) (rows := [.void 1])
      (e := ⟨"renameVoid", []⟩) (by decide) (by rw [ProjectRename.step_renameVoid]; simp)
      (.voided ⟨1, 1, 9, 100⟩ rfl (.head _) rfl (by decide))) ?_
    refine .cons (renameCut_step (y := ⟨true, 0, false, 1, 1, 1⟩) (rows := [.write ⟨2, 1, 10, 200⟩])
      (e := ProjectRenameRecovery.cleanBegin) (by decide) ?_
      (.begun ⟨2, 1, 10, 200⟩ rfl rfl ⟨by decide, by simp⟩ (by simp))) ?_
    · rw [ProjectRenameRecovery.cleanBegin, ProjectRename.beginEv, ProjectRename.step_renameBegin]
      simp [ProjectRename.ReadyFor, ProjectRename.RealAllowed, ProjectRename.anyBlocker, hmax]
    exact .cons (renameCut_step (rows := []) (e := ⟨"renameVoidFailed", []⟩) (by decide)
      (by rw [ProjectRename.step_renameVoidFailed]; simp) (.silent (by decide) (by decide))) (.nil _)
  have hi := controlPath_inv path (initialControlPlane_inv cp t0 exp0)
  have hx : c.rename = ProjectRename.enc ⟨true, 0, true, 0, 1, 1⟩ := rfl
  have row : .write ⟨2, 1, 10, 200⟩ ∈ c.renameLog := .tail _ (.tail _ (.head _))
  obtain ⟨d, hd, _, hs, _, _, _, ready, _⟩ := rename_reopen hi hx rfl disk rfl (.inl rfl)
  obtain ⟨before, w, hlog, _, hd'⟩ := (rename_settled_log hi hs).2.2 rfl
  have hw : some (ProjectRenameRecovery.RenameAuditLine.write ⟨2, 1, 10, 200⟩) = some (.write w) :=
    (congrArg List.getLast? hlog).trans List.getLast?_concat
  cases hw
  exact ⟨path, rename_refused_until_reopen hi hx rfl,
    rename_lost_row_keeps_closed row (by decide) disk, _, d, hs, hd, hd', ready⟩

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
  ``refuse_unsafe_maintenance,
  ``initial_to_servingControlPlane, ``controlPath_inv, ``servingControlPlane_inv,
  ``servingControlPlane_ready, ``servingControlPlane_policyBindingReady, ``shell_conforms,
  ``shell_path, ``startup_refuses_shell, ``closing_refuses_shell,
  ``binding_settled_log, ``binding_reopen_settles, ``policy_binding_reopen,
  ``rename_settled_log, ``rename_reopen, ``rename_reopen_always_possible,
  ``rename_lost_row_keeps_closed, ``rename_enabled_steps,
  ``rename_refused_until_reopen,
  ``rename_broken_clears_only_by_settlement, ``witness_rename_void_failed_cut_requires_settlement,
  ``witness_rename_reused_revision_requires_current_row,
  ``malformed_shell_refused
]

end KanderFormal.Proofs.UnifiedWorkflow
