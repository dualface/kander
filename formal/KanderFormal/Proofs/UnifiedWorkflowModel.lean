import KanderFormal.Proofs.UnifiedWorkflowLostReplay
import KanderFormal.Proofs.UnifiedWorkflowOrderTxn
import KanderFormal.Proofs.UnifiedWorkflowPublicationInv
import KanderFormal.Proofs.IssueProviderJoint
import KanderFormal.Proofs.TargetRewriteInv
import KanderFormal.Proofs.ResidualLedgerModel
import KanderFormal.Proofs.ReviewedDelivery

namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal TaskBoard

structure UnifiedConfig where
  control : ControlPlaneParams
  startOrderParams : Params
  startOrderAuth : StartOrderWorkerProgress.UserAuthorization
  takeoverPermit : Option (PLift startOrderAuth.standaloneTakeoverApproved) := none
  wrClP : Params
  wrRqP : Params
  wrWdP : Params
  wrWrP : Params
  targetRewriteTCB : TargetRewriteProgress.ExternalTCB Nat
  targetRewriteBounds : TargetRewriteProgress.Bounds
  issueParams : Params
  issueAuthor : Nat
  issueBody : String
  stopVerified : Nat → Nat → Nat → State → StopTicket → Prop := fun _ _ _ _ _ => False

open ReviewBatchClosure ReviewBatchDispositions in
inductive ReviewWrite where
  | submit (w : ReviewReworkProgress.Window) (run : ReviewReworkProgress.Run)
      (s : ReviewReworkProgress.Ledger) (record : ReviewReworkProgress.Record)
      (valid : (ReviewReworkProgress.submit w run s record).isSome = true)
  | advance (plan : Plan) (i : Nat) (req : Attempt) (present : Bool)
      (valid : (ReviewBatchDispositions.advance plan i req present).isSome = true)
  | close (plan : Plan) (i : Nat) (history : List Receipt) (batch : Batch)
      (view : Materials) (req : Request)
      (valid : ReviewBatchClosure.close plan i history batch view req = some (mark plan i).state)
  | seal (plan : Plan) (window : SealWindow)
      (valid : finishSeal plan window = some ({plan with sealed := true}.state))

structure UnifiedState where
  board : BoardState
  control : ControlPlaneState
  startOrder : StartOrderWorkerProgress.JointState
  workerReq : WorkerRequestProgress.JointState
  reviewPub : ReviewPublicationProgress.MultiPubState
  reviewPlan : Option PlanSnapshot
  reviewFlow : WorkflowProgress.Board
  ledger : ResidualLedgerModel.ProjectLedger
  target : TargetRewriteProgress.World Nat
  issueSys : Option IssueProviderModel.Sys
  anchor : IssueProviderJoint.MemberEvidence
  reviews : List (Nat × ReviewWrite) := []

def memberKey (m : MemberSlot) := "t" ++ toString m.taskID

def ReviewWrite.bound (m : MemberSlot) : ReviewWrite → Prop
  | .submit _ run _ rec _ =>
      rec.pair.task = m.taskID ∧ rec.holder.generation = m.claim.gen ∧
      ∀ k ∈ run.assigned, k.task = m.taskID
  | .advance _ _ req _ _ => req.members = [memberKey m]
  | .close _ _ _ batch _ _ _ => batch.members = [m.taskID]
  | .seal _ w _ => w.memberIDs = [m.taskID] ∧ w.peers = []

def prepareFor (u : UnifiedState) (q : PrepareRequest) :=
  prepareRuntime u.board u.reviewPlan u.control q

def WritesReady (c : ControlPlaneState) : Prop :=
  BusinessReady c ∧ PolicyBindingReady c

inductive ShellClaim (mt : TaskBoard.BoardState) (c : ServerClaim.Cl) (id : Nat := 1) : Prop where
  | terminal (done : ∃ gs, TaskBoard.outcomes mt = some gs)
  | current (bound : ∃ m ∈ mt.members, m.taskID = id ∧ m.identified = true ∧ m.claim = c)

inductive RequestBinding (u : UnifiedState) (id : Nat) (s t : WorkerRequestProgress.JointState) : Prop where
  | localStep (bound : ShellClaim u.board s.claim id)
      (existing : s.req.st ≠ 0 ∨ t.req.st = 0)
      (noHandoff : t.req.st = 5 → s.req.st = 5)

def RequestPrefix (cfg : UnifiedConfig) (s : WorkerRequestProgress.JointState) :=
  WorkerRequestProgress.Path (WorkerRequestProgress.JointStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP)
    WorkerRequestProgress.initJoint s

structure Attestation where
  index : Nat
  taskID : Nat
  generation : Nat
  tokenGen : Nat
  revision : Nat
  executionMatches : Bool
  baseline : Bool

open TaskBoard

def Attestation.result (a : Attestation) (m : MemberSlot) : ServerDelivery.Dl :=
  ⟨if a.baseline then 2 else 1, a.generation, a.revision, 1, m.delivery.everDelivered || !a.baseline⟩

def Attestation.apply (a : Attestation) (m : MemberSlot) (mt : BoardState) : BoardState :=
  { mt with members := setSlot mt.members a.index { m with delivery := a.result m } }

def Attestation.publish (a : Attestation) (m : MemberSlot) : Event :=
  ⟨"publish", [boolV m.claim.held, boolV a.executionMatches, boolV a.baseline, natV a.generation,
    natV m.claim.gen, natV a.revision, natV m.cardRev]⟩

structure Attestation.Valid (a : Attestation) (mt : BoardState) (m : MemberSlot) : Prop where
  slot : mt.members[a.index]? = some m
  id : m.taskID = a.taskID
  write : step ServerClaim.M mt.bounds.claimParams (ServerClaim.enc m.claim)
    ⟨"write", [natV a.generation, natV a.tokenGen, boolV false]⟩ = some (ServerClaim.enc m.claim)
  standing : step ServerClaim.M mt.bounds.claimParams (ServerClaim.enc m.claim)
    ⟨"standing", [natV a.generation]⟩ = some (ServerClaim.enc m.claim)
  stored : step ServerDelivery.M mt.bounds.deliveryParams (ServerDelivery.enc m.delivery)
    (a.publish m) = some (ServerDelivery.enc (a.result m))

open TaskBoard in
theorem Attestation.Valid.preserve {a : Attestation} {m : MemberSlot} {mt : BoardState}
    (h : a.Valid mt m) (inv : BoardInv mt) :
    BoardInv (a.apply m mt) ∧ goals (a.apply m mt) = goals mt := by
  refine ⟨{ inv with idsOrdered := ?_, membersValid := ?_ },
    setSlot_map_eq _ _ m { m with delivery := a.result m } (·.goal) h.slot rfl⟩
  · unfold Attestation.apply
    dsimp only [setSlot]
    rw [setSlot_map_eq _ _ m { m with delivery := a.result m } (·.taskID) h.slot rfl]
    exact inv.idsOrdered
  · intro x hx
    rcases mem_setSlot_iff hx with rfl | old
    · exact { inv.membersValid m (List.mem_of_getElem? h.slot) with }
    · exact { inv.membersValid x old with }

namespace ExecutionCommit

variable {pm : Params} {auth : StartOrderWorkerProgress.UserAuthorization} {u : UnifiedState}
  {r : ExecutionRequest} (x : ExecutionCommit pm auth u.board (taskOrder u.control u.startOrder r.taskID) r)

def apply (u : UnifiedState) (y : ExecutionCommit pm auth u.board (taskOrder u.control u.startOrder r.taskID) r) :
    UnifiedState :=
  { u with
    board := if r.action.event.name = "start" then u.board else y.board
    control := y.store u.control
    startOrder := putFocus u.control u.startOrder r.taskID y.order.next }

end ExecutionCommit

def restartOrder (u : UnifiedState) (id : Nat) :=
  let t := retryState (taskOrder u.control u.startOrder id)
  { u with control := putOrder u.control id t, startOrder := putFocus u.control u.startOrder id t }

def OrderWritable (u : UnifiedState) (next : StartOrderWorkerProgress.JointState) : Prop :=
  OrderFrame u.startOrder next

def applyTxn {lp pm auth} (u : UnifiedState) (id : Nat)
    (x : OrderTxn lp pm auth u.board u.control u.startOrder id) :=
  { u with
    board := x.board
    control := x.store u.control
    startOrder := putFocus u.control u.startOrder id x.next }

def StopVerified {lp pm auth mt c f id} (cfg : UnifiedConfig)
    (x : OrderTxn lp pm auth mt c f id) : Prop :=
  x.kind = .release → ∃ ticket, x.record.released = some ticket ∧
    cfg.stopVerified id x.before.claim.gen x.before.cardRev x.record.ledger ticket

open ResidualLedgerModel in
inductive ResidualStep (u : UnifiedState) : ProjectLedger → Prop where
  | record (m : MemberSlot) (member : m ∈ u.board.members) (gen token : Nat)
      (live : m.card.col = 2 ∨ m.card.col = 3)
      (holder : step ServerClaim.M u.board.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"write",[natV gen, natV token, boolV false]⟩ = some (ServerClaim.enc m.claim))
      (noneFlag : Bool) (cats : List Nat) {next items}
      (write : recordResidualsStep u.ledger (memberKey m) "" false noneFlag cats = some (next,items)) :
      ResidualStep u next
  | triage (kind : Nat) (author decision : String)
      (valid : Bool) (entries : List TriageInput) {next items}
      (write : triageBatchStep u.ledger kind author decision true valid
        (ReviewAdvanceEvidence.nonblank decision) entries = some (next,items)) : ResidualStep u next
  | accept (kind : Nat) (author decision : String) (cats : List Nat) (filter : Option String)
      (ref : String → String) (label : String → Bool) {next items}
      (write : acceptProposalsStep u.ledger kind author decision true true
        (ReviewAdvanceEvidence.nonblank decision) cats filter ref label = some (next,items)) :
      ResidualStep u next

structure Completion (u : UnifiedState) where
  i : Nat
  m : MemberSlot
  selected : u.board.members[i]? = some m
  focus : m.taskID = u.anchor.taskID
  goal : m.goal = .deliver
  col : m.card.col = 3
  standing : m.claim.live = true
  delivery : m.delivery.rgen = m.claim.gen
  version : m.delivery.rrev = m.cardRev ∨ m.delivery.rrev + 1 = m.cardRev
  recorded : ∃ card, u.ledger.cards (memberKey m) = some card ∧ card.recorded = true
  target : u.target.srv.au = m.claim.gen
  current : u.target.srv.gen ≠ 0
  closed : WorkflowProgress.outcomes u.reviewFlow = some [.deliver]
  receipt : step ServerIntegration.M (fun _ => 0)
    (ServerIntegration.enc u.target.srv)
    ⟨"completion",[true,false,false,false,true,true].map boolV⟩ = some (ServerIntegration.enc u.target.srv)
  release : step ServerClaim.M u.board.bounds.claimParams (ServerClaim.enc m.claim)
    ⟨"leave",[natV m.claim.gen,natV m.claim.gen,boolV false]⟩ =
      some (ServerClaim.enc ⟨false,4,m.claim.gen,m.claim.live⟩)
  move : step CardLifecycle.M Bounds.cardParams (CardLifecycle.enc m.card)
    ⟨"move",[enumV 4,boolV true]⟩ = some (CardLifecycle.enc {m.card with col := 4})

def Completion.done {u : UnifiedState} (x : Completion u) : MemberSlot :=
  {x.m with
    card := {x.m.card with col := 4}, claim := ⟨false,4,x.m.claim.gen,x.m.claim.live⟩,
    cardRev := x.m.cardRev+1, receiptGen := some u.target.srv.gen,
    receiptMemberGen := some x.m.claim.gen, doneResult := some .completed}

def Completion.board {u : UnifiedState} (x : Completion u) : BoardState :=
  {u.board with members := setSlot u.board.members x.i x.done}

theorem Completion.preserve {u : UnifiedState} (x : Completion u) (inv : BoardInv u.board) :
    BoardInv x.board := by
  refine ⟨?_, ?_⟩
  · change ((u.board.members.set x.i x.done).map (·.taskID)).Pairwise (· < ·)
    rw [setSlot_map_eq _ _ _ _ _ x.selected (show x.done.taskID = x.m.taskID from rfl)]
    exact inv.idsOrdered
  intro n hn
  rcases mem_setSlot_iff hn with rfl | old
  · have prev := inv.membersValid _ (List.mem_of_getElem? x.selected)
    have clean := prev.nonArchivedProps (by rw [x.col]; decide)
    exact {prev with
      colBound := by simp [done]
      claimStBound := by simp [done]
      heldSync := rfl
      unclaimedCol := by intro h; cases h
      heldGenPos := by intro h; cases h
      revPos := Nat.succ_pos _
      nonArchivedProps := fun _ => clean
      archivedProps := by intro h; cases h
      cancelProps := by simp [done,x.goal]
      deliverProps := by simp [done]}
  exact {inv.membersValid _ old with}

inductive TaskMutation where
  | claim | renew | expire | takeover | reclaim | release | toReview | rework | handoff
  deriving DecidableEq

def TaskMutation.gate (kind : TaskMutation) (m n : MemberSlot) (event : Event) : Prop :=
  match kind with
  | .claim => m.card.col = 1 ∧ n.card.col = 2 ∧ event.name = "claim"
  | .renew => m.card = n.card ∧ event.name = "renew"
  | .expire => m.card = n.card ∧ event.name = "expire"
  | .takeover => m.card = n.card ∧ event.name = "takeover"
  | .reclaim => m.card.col = 3 ∧ n.card.col = 2 ∧ event.name = "takeover"
  | .release => m.card = n.card ∧ event.name = "release"
  | .toReview => m.card.col = 2 ∧ n.card.col = 3 ∧ event.name = "write" ∧
      m.delivery.rgen = m.claim.gen ∧ m.delivery.rrev = m.cardRev
  | .rework => m.card.col = 3 ∧ n.card.col = 2 ∧ event.name = "write"
  | .handoff => m.card.col = 2 ∧ n.card.col = 7 ∧ event.name = "leave" ∧
      event.args = [natV m.claim.gen,natV m.claim.gen,boolV false]

inductive ContractUpdate (pm : Params) (kind : TaskMutation) (gen : Nat) (before : State) : State → Prop where
  | standalone (noTransfer : kind ≠ .handoff) : ContractUpdate pm kind gen before before
  | first {after} (transfer : kind = .handoff) (worktree target base : Bool)
      (ok : step HandoffContract.M pm before
        ⟨"commitHandoff",[natV gen,boolV worktree,boolV target,boolV base]⟩ = some after) :
      ContractUpdate pm kind gen before after
  | head {after} (claim : kind = .claim) (graph prereqs binding : Bool)
      (ok : step HandoffContract.M pm before
        ⟨"claimHead",[boolV graph,boolV prereqs,boolV binding]⟩ = some after) :
      ContractUpdate pm kind gen before after
  | successor {after} (claim : kind = .claim) (host auto : Bool)
      (ok : step HandoffContract.M pm before
        ⟨"claimSuccessor",[boolV host,boolV auto]⟩ = some after) :
      ContractUpdate pm kind gen before after

structure TaskWrite (cfg : UnifiedConfig) (u : UnifiedState) where
  kind : TaskMutation
  index : Nat
  m : MemberSlot
  n : MemberSlot
  event : Event
  handoff : State
  selected : u.board.members[index]? = some m
  active : m.card.col = 1 ∨ m.card.col = 2 ∨ m.card.col = 3
  id : n.taskID = m.taskID
  standing : n.goal = m.goal
  unmodified : n = {m with claim := n.claim, card := n.card, cardRev := n.cardRev}
  revision : n.cardRev = if m.card.col = n.card.col then m.cardRev else m.cardRev + 1
  guard : kind.gate m n event
  lease : step ServerClaim.M u.board.bounds.claimParams (ServerClaim.enc m.claim) event =
    some (ServerClaim.enc n.claim)
  card : m.card = n.card ∨ step CardLifecycle.M Bounds.cardParams (CardLifecycle.enc m.card)
    ⟨"move",[enumV n.card.col,boolV true]⟩ = some (CardLifecycle.enc n.card)
  contract : ContractUpdate cfg.control.handoff kind m.claim.gen u.control.handoff handoff
  valid : SlotInv u.board n

def TaskWrite.apply {cfg u} (x : TaskWrite cfg u) :=
  {u with board := {u.board with members := setSlot u.board.members x.index x.n}
          control := {u.control with handoff := x.handoff}}

theorem TaskWrite.preserve {cfg u} (x : TaskWrite cfg u) (inv : BoardInv u.board) :
    BoardInv x.apply.board := by
  refine ⟨?_,?_⟩
  · change ((u.board.members.set x.index x.n).map (·.taskID)).Pairwise (· < ·)
    rw [setSlot_map_eq _ _ x.m x.n (·.taskID) x.selected x.id]
    exact inv.idsOrdered
  · intro m hm
    rcases mem_setSlot_iff hm with rfl | old
    · exact {x.valid with}
    · exact {inv.membersValid m old with}

inductive UnifiedStep (cfg : UnifiedConfig) : UnifiedState → UnifiedState → Prop where
  | taskWrite {u : UnifiedState} (x : TaskWrite cfg u)
      (ready : WritesReady u.control) (settled : ¬OpenBinding (taskOrder u.control u.startOrder x.m.taskID))
      (clear : u.issueSys = none) : UnifiedStep cfg u x.apply
  | orderTxn {u : UnifiedState} (id : Nat)
      (txn : OrderTxn cfg.control.ledgerParams cfg.startOrderParams cfg.startOrderAuth
        u.board u.control u.startOrder id)
      (clear : u.issueSys = none) (ready : WritesReady u.control) (evidence : StopVerified cfg txn) :
      UnifiedStep cfg u (applyTxn u id txn)
  | executeTaskWrite {u : UnifiedState} (r : ExecutionRequest)
      (x : ExecutionCommit cfg.startOrderParams cfg.startOrderAuth u.board (taskOrder u.control u.startOrder r.taskID) r)
      (ok : executeTask cfg.control.ledgerParams cfg.startOrderParams cfg.startOrderAuth
        u.board (taskOrder u.control u.startOrder r.taskID) u.control r = some x)
      (hNone : u.issueSys = none) (ready : WritesReady u.control) :
      UnifiedStep cfg u (x.apply u)
  | prepareRun {u : UnifiedState} (q : PrepareRequest) (run : PreparedRun)
      (ok : prepareFor u q = some run)
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with control := publishRun u.control q run }
  | attestDelivery {u : UnifiedState} (a : Attestation) (m : MemberSlot)
      (hNone : u.issueSys = none) (valid : a.Valid u.board m) (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with board := a.apply m u.board }
  | reorder {u : UnifiedState} (id : Nat)
      (ok : CanReorder cfg.startOrderParams u.board id (taskOrder u.control u.startOrder id))
      (ready : WritesReady u.control) :
      UnifiedStep cfg u (restartOrder u id)
  | stepLinkedOrder {u : UnifiedState} (id : Nat) {next : StartOrderWorkerProgress.JointState}
      (linked : id ≠ u.control.orderTask)
      (h : StartOrderWorkerProgress.JointStep cfg.startOrderParams cfg.startOrderAuth
        (u.control.otherOrders id) next)
      (bound : OrderClaim u.board id (u.control.otherOrders id).claim)
      (atomic : OrderFrame (u.control.otherOrders id) next)
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with control := putOrder u.control id next }
  | stepStartOrder {u : UnifiedState} {so' : StartOrderWorkerProgress.JointState}
      (h : StartOrderWorkerProgress.JointStep cfg.startOrderParams cfg.startOrderAuth u.startOrder so')
      (bound : OrderClaim u.board u.control.orderTask u.startOrder.claim) (atomic : OrderWritable u so')
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with startOrder := so' }
  | notePosted {u : UnifiedState} (n : NoteInput) (t : WorkerRequestProgress.JointState)
      (ok : CheckedNote cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP u.board u.control n t)
      (ready : WritesReady u.control) : UnifiedStep cfg u {u with control := postRequest u.control n t}
  | forgetLost {u : UnifiedState} (key : RequestKey) (gen : Nat)
      (lost : lostScope u.board u.control key gen = true) :
      UnifiedStep cfg u {u with control := forgetReplays u.control key.1 gen}
  | stepOtherRequest {u : UnifiedState} (id : RequestKey) (other : id ≠ u.control.requestTask)
      {t : WorkerRequestProgress.JointState}
      (h : WorkerRequestProgress.JointStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP (u.control.otherRequests id) t)
      (bound : RequestBinding u id.1 (u.control.otherRequests id) t) (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with control := putRequest u.control id t }
  | stepWorkerRequest {u : UnifiedState} {wr' : WorkerRequestProgress.JointState}
      (h : WorkerRequestProgress.JointStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP u.workerReq wr')
      (bound : RequestBinding u u.control.requestTask.1 u.workerReq wr')
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with workerReq := wr' }

  | stepControl {u : UnifiedState} {c' : ControlPlaneState}
      (hStep : ControlPlaneStep cfg.control u.control c') : UnifiedStep cfg u {u with control := c'}
  | editSpec {u : UnifiedState} (i : Nat) (m : MemberSlot) (q : SpecEdit)
      (slot : u.board.members[i]? = some m)
      (authorized : q.authorized u.board.bounds m) (fresh : freeReceipt u.board q.scopedKey = true)
      (ready : WritesReady u.control) : UnifiedStep cfg u {u with board := edit u.board i m q}
  | reviewWrite {u : UnifiedState} (action : ReviewWrite) (m : MemberSlot)
      (member : m ∈ u.board.members) (gen token : Nat)
      (bound : action.bound m)
      (holder : step ServerClaim.M u.board.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"write",[natV gen,natV token,boolV false]⟩ = some (ServerClaim.enc m.claim))
      (ready : WritesReady u.control) :
      UnifiedStep cfg u {u with reviews := (m.taskID,action) :: u.reviews}
  | publication {u : UnifiedState} {p : ReviewPublicationProgress.MultiPubState}
      (next : ReviewPublicationProgress.PubStep u.reviewPub p)
      (single : ∀ mat, p.material = some mat → mat.members.length = 1)
      (ready : WritesReady u.control) : UnifiedStep cfg u {u with reviewPub := p}
  | review {u : UnifiedState} {flow : WorkflowProgress.Board}
      (next : WorkflowProgress.Step false u.reviewFlow flow)
      (single : WorkflowProgress.goals u.reviewFlow = [.deliver])
      (ready : WritesReady u.control) : UnifiedStep cfg u {u with reviewFlow := flow}
  | integration {u : UnifiedState} {w : TargetRewriteProgress.World Nat} (faults : Bool)
      (next : TargetRewriteProgress.JointStep cfg.targetRewriteTCB cfg.targetRewriteBounds faults u.target w)
      (ready : WritesReady u.control) : UnifiedStep cfg u {u with target := w}
  | residual {u : UnifiedState} {l : ResidualLedgerModel.ProjectLedger}
      (next : ResidualStep u l) (ready : WritesReady u.control) : UnifiedStep cfg u {u with ledger := l}
  | complete {u : UnifiedState} (x : Completion u)
      (ready : WritesReady u.control) (settled : ¬OpenBinding (taskOrder u.control u.startOrder x.m.taskID))
      (closed : u.issueSys = none) : UnifiedStep cfg u {u with board := x.board}
  | issue {u : UnifiedState} {sys : IssueProviderModel.Sys}
      (noneYet : u.issueSys = none) (delivered : TaskBoard.outcomes u.board = some [.deliver])
      (source : ∃ m ∈ u.board.members, m.taskID = u.anchor.taskID ∧ m.specDigest = some u.anchor.specDigest)
      (admitted : IssueProviderJoint.admitFromBoard [] ⟨u.reviewFlow,u.anchor,[]⟩ ⟨u.anchor,[]⟩ = some sys)
      (ready : WritesReady u.control) : UnifiedStep cfg u {u with issueSys := some sys}
  | stepIssueProvider {u : UnifiedState} {sys sys' : IssueProviderModel.Sys}
      (hSome : u.issueSys = some sys)
      (hStep : IssueProviderModel.Step cfg.issueParams cfg.issueAuthor cfg.issueBody sys sys')
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with issueSys := some sys' }

end KanderFormal.Proofs.UnifiedWorkflow
