import KanderFormal.Proofs.UnifiedWorkflowProdModel

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow

structure VisibleTaskListItem where
  taskID : Nat
  col : Nat
  claimGen : Nat
  lapsed : Bool
  cardRev : Nat
  deriving DecidableEq, Repr

structure TaskDetailView where
  taskID : Nat
  col : Nat
  claimHeld : Bool
  claimGen : Nat
  claimSt : Nat
  cardRev : Nat
  claimExpiresAt : Nat
  deriving DecidableEq, Repr

structure ExecutionView where
  taskID : Nat
  standingGen : Nat
  observationTicketExpiry : Nat
  integrationApplicable : Bool
  deriving DecidableEq, Repr

structure EventCursor where
  epoch : Nat
  seq : Nat
  deriving DecidableEq, Repr

structure ReadSelection where
  orderID : Nat := 0
  name : String := ""
  cursor : Option EventCursor := none
  taskID : Nat := 0
  path : String := ""

structure EventsView where
  cursor : EventCursor
  retentionFloor : Nat
  eventAt : Nat → ProdWriteEntry
  policyState : State

structure EventHint where
  cursor : EventCursor
  cause : ProdWriteEntry
  deriving DecidableEq, Repr

structure EventPage where
  cursor : EventCursor
  reset : Bool
  events : List EventHint
  deriving DecidableEq, Repr

structure EventHistoryPage where
  epoch : Nat
  prunedThrough : Nat
  headSeq : Nat
  events : List EventHint
  deriving DecidableEq, Repr

def EventsView.page (v : EventsView) (request : Option EventCursor) : EventPage :=
  match request with
  | none => ⟨v.cursor, true, []⟩
  | some c =>
    if c.epoch != v.cursor.epoch || c.seq > v.cursor.seq || c.seq < v.retentionFloor then
      ⟨v.cursor, true, []⟩
    else
      ⟨v.cursor, false, (List.range' (c.seq + 1) (v.cursor.seq - c.seq)).map
        fun i => ⟨⟨v.cursor.epoch, i⟩, v.eventAt i⟩⟩

def EventsView.history (v : EventsView) : EventHistoryPage :=
  ⟨v.cursor.epoch, v.retentionFloor, v.cursor.seq,
    (List.range' (v.retentionFloor + 1) (v.cursor.seq - v.retentionFloor)).map
      fun i => ⟨⟨v.cursor.epoch, i⟩, v.eventAt i⟩⟩

inductive Notification where
  | reset (cursor : EventCursor)
  | change (hint : EventHint)
  deriving DecidableEq, Repr

def EventPage.subscribe (page : EventPage) : List Notification :=
  if page.reset || page.events.length > 64 then [.reset page.cursor]
  else page.events.map Notification.change

structure ReadMetadata where
  name : String
  opened : Bool
  epoch : Nat
  hint : Nat → ProdWriteEntry
  targetDeadline : Nat
  orderDirectory : List StoredOrder
  retiredRequests : RetiredRequests
  attachments : Nat → String → Option String

inductive ProjectResponse where
  | found (name : String) (binding policy : State)
  | notFound
  | notReady

structure ResidualListView where
  defaultItems : List String
  withDeferredItems : List String
  categoryDeferredItems : List String
  deriving DecidableEq, Repr

structure ResidualItemRead where
  item : ResidualLedgerModel.LedgerItem
  history : List ResidualLedgerModel.LedgerTriage
  pending : Option ResidualLedgerModel.LedgerTriage
  effectiveState : Nat

def renderResidualItem (ledger : ResidualLedgerModel.ProjectLedger)
    (task id : String) : Option ResidualItemRead := do
  let card ← ledger.cards task
  let item ← ResidualLedgerModel.findItemOnCard card id
  pure ⟨item, card.triage.filter (·.itemID == id), ResidualLedgerModel.pendingProposalRec card id,
    ResidualLedgerModel.itemEffectiveState card id⟩

def renderVisibleList (now : Nat) (rows : List TaskIndexRow) : List VisibleTaskListItem :=
  rows.map fun r =>
    ⟨r.taskID, r.col, r.claimGen, r.claimHeld && r.claimSt == 2 && decide (r.claimExpiresAt ≤ now), r.cardRev⟩

def residualItems (res : ResidualLedgerModel.ProjectLedger) : List ResidualLedgerModel.LedgerItem :=
  res.taskIndex.flatMap fun tid =>
    match res.cards tid with
    | some c => c.items.filter (fun it => !it.superseded)
    | none => []

def renderResidualItems (items : List ResidualLedgerModel.LedgerItem) : ResidualListView :=
  let ids := (items.map (·.itemID)).eraseDups
  let deferred := ((items.filter (·.category == 6)).map (·.itemID)).eraseDups
  ⟨ids.filter (fun id => !deferred.contains id), ids, deferred⟩

def renderResidualList (res : ResidualLedgerModel.ProjectLedger) : ResidualListView :=
  renderResidualItems (residualItems res)
inductive TaskResponse (α : Type) where
  | found (value : α)
  | notFound
  | invalidPath

inductive DocumentBody where
  | spec (digest : Option Nat)
  | editedSpec (digest : Nat) (branch target : String)
  | text (content : String)
  deriving DecidableEq, Repr

structure DocumentView where
  taskID : Nat
  path : String
  revision : Nat
  body : DocumentBody
  deriving DecidableEq, Repr

def validDocumentPath (path : String) : Bool :=
  !path.toList.contains '\\' && !path.toList.contains ':' && !path.toList.contains (Char.ofNat 0) &&
  (path.toList.map Char.toLower != "spec.md".toList || path == "spec.md") &&
  (path.toList.splitOn '/').all (fun s =>
    !s.isEmpty && s.head? != some '.' && s.getLast? != some '.' && s.getLast? != some ' ')
def executionStatus (x : ExecutionRecord) : StartOrderWorkerProgress.ExecRecordStatus :=
  if x.released.isSome then .ended else
  match lookup "status" x.ledger with
  | some (.scalar (.enum 1)) | some (.scalar (.enum 3)) => .pending
  | some (.scalar (.enum 2)) => .confirmed
  | _ => .ended

def readMetadata (p : ProdState) : ReadMetadata :=
  ⟨p.controlFiles.projectName, p.controlFiles.projectOpen, p.localJournals.eventEpoch,
    p.localJournals.eventAt, p.controlFiles.targetExpiresAt, p.controlFiles.orderDirectory,
    p.controlFiles.retiredRequests, p.boardFiles.attachments⟩

def renderTaskDetail (now : Nat) (exp : Nat → Nat) (m : TaskBoard.MemberSlot) : TaskDetailView :=
  let deadline := if m.claim.held then exp m.taskID else 0
  let shown := if m.claim.st == 2 && deadline ≤ now then 5 else m.claim.st
  ⟨m.taskID,m.card.col,m.claim.held,m.claim.gen,shown,m.cardRev,deadline⟩

def document (a : IssueProviderJoint.MemberEvidence) (aux : Nat → String → Option String)
    (path : String) (m : TaskBoard.MemberSlot) : TaskResponse DocumentView :=
  let found := fun body => TaskResponse.found (DocumentView.mk m.taskID path m.cardRev body)
  if path == "spec.md" then
    match m.specDigest with
    | some digest => found (.editedSpec digest m.git.branch m.git.target)
    | none => found (.spec (if a.taskID == m.taskID then some a.specDigest else none))
  else if !validDocumentPath path then .invalidPath
  else if a.taskID == m.taskID && !a.isLarge then .notFound
  else match (if path == "report.md" && a.taskID == m.taskID then a.report else aux m.taskID path) with
    | none => .notFound
    | some text => found (.text text)

def reviewRange (id : Nat) (history : List (Nat × ReviewWrite)) : Option (String × String) := do
  let actions := history.filter (·.1 == id)
  let (_, .seal ..) :: tail := actions | none
  let ranges := tail.filterMap fun p => match p.2 with
    | .close _ _ _ batch _ _ _ => some (batch.base,batch.target)
    | _ => none
  let last ← ranges.head?
  let first ← ranges.getLast?
  return (first.1, last.2)

def receiptOf (m : TaskBoard.MemberSlot) : Option (Nat × Nat) := do
  let target ← m.receiptGen
  let member ← m.receiptMemberGen
  return (target,member)

inductive ProdReadOutput where
  | project (value : ProjectResponse)
  | policy (value : State)
  | tasks (value : List VisibleTaskListItem)
  | task (value : TaskResponse TaskDetailView)
  | document (value : TaskResponse DocumentView)
  | decisions (value : TaskResponse (State × Nat))
  | executionRecord (value : TaskResponse (ExecutionRecord × StartOrderWorkerProgress.ExecRecordStatus))
  | execution (value : TaskResponse (ExecutionView × Option ExecutionRecord))
  | requests (value : TaskResponse (List RequestView))
  | delivery (value : TaskResponse ServerDelivery.Dl)
  | reviewRange (value : TaskResponse (String × String))
  | integrationReceipt (value : TaskResponse (Nat × Nat))
  | cleanup (value : TaskResponse (Bool × Option (Nat × Nat)))
  | integration (value : ServerIntegration.It)
  | observation (value : ServerIntegration.It × Nat)
  | residuals (value : ResidualListView)
  | residualItem (value : Option ResidualItemRead)
  | plan (value : Option PlanSnapshot)
  | batch (value : Option RuntimeBatch)
  | run (value : Option FrozenRun)
  | batchView (value : Option RuntimeBatch × List (Nat × ReviewWrite))
  | evidence (value : List ReviewWrite)
  | status (value : Option (List WorkflowProgress.Goal))
  | publication (value : ReviewPublicationProgress.MultiPubState)
  | issues (value : State × IssueProviderJoint.MemberEvidence)
  | events (value : EventPage)
  | history (value : EventHistoryPage)
  | hosts (value : HostRegistry.HostTable)
  | order (value : TaskResponse StoredOrder)
  | handoff (value : TaskResponse State)
  | members (value : List Nat × (Nat → ReviewPublicationProgress.CardState))
  | check (value : State × List TaskDetailView × Option (List WorkflowProgress.Goal))
  | snapshot (value : List TaskDetailView × IssueProviderJoint.MemberEvidence)
  | results (value : Option (List WorkflowProgress.Goal) × Option IssueProviderModel.Sys × IssueProviderJoint.MemberEvidence)
  | access (value : List (Nat × Nat × Nat × Nat))
  | subscription (value : List Notification)

def response {α} : Option α → TaskResponse α
  | some a => .found a
  | none => .notFound

def selectRead (u : UnifiedState) (metadata : ReadMetadata) (now : Nat) (exp : Nat → Nat)
    (rows : List TaskIndexRow) (cursor floor : Nat) (req : ReadSelection) (entry : ProdReadEntry) : ProdReadOutput :=
  let id := req.taskID
  let c := u.control
  let ms := u.board.members
  let task := ms.find? (·.taskID == id)
  let details := ms.map (renderTaskDetail now exp)
  let events : EventsView := ⟨⟨metadata.epoch,cursor⟩,floor,metadata.hint,c.policy⟩
  let target := observedTarget now metadata.targetDeadline u.target.srv
  let work := TaskBoard.outcomes u.board
  match entry with
  | .getProjects | .getProject => .project (if req.name != "" && req.name != metadata.name then .notFound
      else if !metadata.opened then .notReady else .found metadata.name c.binding c.policy)
  | .getProjectPolicy => .policy c.policy
  | .getTasks => .tasks (renderVisibleList now rows)
  | .getTask => .task (response (task.map (renderTaskDetail now exp)))
  | .getTaskDocument => .document (match task with
      | none => .notFound
      | some m => document u.anchor metadata.attachments req.path m)
  | .getTaskDecisions => .decisions (response (task.map fun m => (c.cardMgmt,m.card.dec)))
  | .getTaskExecutionRecord => .executionRecord (response ((task.bind fun _ => c.execution id).map fun r => (r,executionStatus r)))
  | .getTaskExecution => .execution (response (task.map fun m =>
      (⟨id,m.claim.gen,now+30,decide (m.goal = .deliver)⟩, c.execution id)))
  | .getTaskRequests => .requests (response (task.map fun _ => serverRequests metadata.retiredRequests c u.workerReq id))
  | .getTaskDelivery => .delivery (response (task.map (·.delivery)))
  | .getTaskReviewRange => .reviewRange (response (task.bind fun _ => reviewRange id u.reviews))
  | .getTaskIntegration | .getIntegrationExecution => .integrationReceipt (response (task.bind receiptOf))
  | .getTaskEvidenceCleanup => .cleanup (response (task.map fun m => ([4,5,6].contains m.card.col, receiptOf m)))
  | .getIntegration => .integration target
  | .getIntegrationObservation => .observation (target,now+30)
  | .getResiduals => .residuals (renderResidualList u.ledger)
  | .getResidualItem => .residualItem (renderResidualItem u.ledger ("t" ++ toString id) req.name)
  | .getReviewPlan => .plan u.reviewPlan
  | .getReviewBatch => .batch (c.batches req.orderID)
  | .getReviewBatchView => .batchView (c.batches req.orderID,u.reviews)
  | .getReviewRun => .run ((c.prepared req.orderID).map (·.frozen))
  | .getReviewEvidence | .getReviewEvidenceIncremental => .evidence ((u.reviews.filter (·.1 == id)).map Prod.snd)
  | .getReviewEvidenceStatus | .getReviewProgress => .status (WorkflowProgress.outcomes u.reviewFlow)
  | .getPublication => .publication u.reviewPub
  | .getIssuesIndex => .issues (c.issueImport,u.anchor)
  | .getEvents | .getAllEvents => .events (events.page req.cursor)
  | .getProjectEventsHistory | .getAllEventsHistory => .history events.history
  | .getHosts | .getRulesOffer | .getRulesPackage | .getRulesStatus => .hosts c.hostReg
  | .getStartOrder => .order (response (metadata.orderDirectory.find? (·.orderID == req.orderID)))
  | .getTaskHandoff => .handoff (response (task.map fun _ => c.handoff))
  | .getStartAuthorizations | .getHandoffIntents => .handoff (.found c.handoff)
  | .queryReviewsMembers => .members (ms.map (·.taskID),u.reviewPub.world)
  | .queryCheck => .check (c.cardMgmt,details,work)
  | .querySnapshot => .snapshot (details,u.anchor)
  | .queryIssuesResultsView => .results (work,u.issueSys,u.anchor)
  | .embeddedTaskAccess => .access (ms.map fun m => (m.taskID,m.card.col,m.cardRev,m.claim.gen))
  | .embeddedSubscribe | .embeddedSubscribeAll => .subscription (events.page req.cursor).subscribe

def execRead (entry : ProdReadEntry) (p : ProdState) (req : ReadSelection := {}) : ProdReadOutput :=
  selectRead (project p) (readMetadata p) p.env.now p.controlFiles.claimExpiresAt p.taskIndex.rows
    p.localJournals.eventLogCursor p.localJournals.eventRetentionFloor req entry

def readOnlyQuery (entry : ProdReadEntry) (p : ProdState) (req : ReadSelection := {}) : ProdState × ProdReadOutput :=
  (p, execRead entry p req)

end KanderFormal.Proofs.UnifiedWorkflowRefinement
