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

def bumpOrderSeq (c : ControlPlaneState) (id : Nat) : ControlPlaneState :=
  { c with orderSeq := fun k => if k = id then c.orderSeq id + 1 else c.orderSeq k }

def maybeBumpOrderSeq (c : ControlPlaneState) (id : Nat)
    (before after : StartOrderWorkerProgress.JointState) : ControlPlaneState :=
  if before.ord.st = 0 ∧ after.ord.st = 1 then bumpOrderSeq c id else c

theorem maybeBumpOrderSeq_noop (c : ControlPlaneState) (id : Nat)
    {a b : StartOrderWorkerProgress.JointState} (h : a.ord.st = 0 → b.ord.st ≠ 1) :
    maybeBumpOrderSeq c id a b = c := by
  unfold maybeBumpOrderSeq
  exact ite_eq_right (fun ⟨h0, h1⟩ => h h0 h1)

theorem maybeBumpOrderSeq_startupLease (c : ControlPlaneState) (id : Nat)
    (a b : StartOrderWorkerProgress.JointState) :
    (maybeBumpOrderSeq c id a b).startupLease = c.startupLease := by
  unfold maybeBumpOrderSeq bumpOrderSeq
  split <;> rfl

theorem maybeBumpOrderSeq_otherOrders (c : ControlPlaneState) (id : Nat)
    (a b : StartOrderWorkerProgress.JointState) :
    (maybeBumpOrderSeq c id a b).otherOrders = c.otherOrders := by
  unfold maybeBumpOrderSeq bumpOrderSeq
  split <;> rfl

theorem maybeBumpOrderSeq_orderTask (c : ControlPlaneState) (id : Nat)
    (a b : StartOrderWorkerProgress.JointState) :
    (maybeBumpOrderSeq c id a b).orderTask = c.orderTask := by
  unfold maybeBumpOrderSeq bumpOrderSeq
  split <;> rfl

theorem maybeBumpOrderSeq_execution (c : ControlPlaneState) (id : Nat)
    (a b : StartOrderWorkerProgress.JointState) :
    (maybeBumpOrderSeq c id a b).execution = c.execution := by
  unfold maybeBumpOrderSeq bumpOrderSeq
  split <;> rfl

theorem maybeBumpOrderSeq_controlInv {cp : ControlPlaneParams} {c : ControlPlaneState}
    (inv : ControlPlaneInv cp c) (id : Nat)
    (a b : StartOrderWorkerProgress.JointState) :
    ControlPlaneInv cp (maybeBumpOrderSeq c id a b) := by
  unfold maybeBumpOrderSeq bumpOrderSeq
  split
  · exact { inv with }
  · exact inv

def HandoffOrdered (mt : TaskBoard.BoardState) (c : ControlPlaneState) (id : Nat) : Prop :=
  ∃ pred, mt.hasHandoffEdge pred id ∧ c.handoffActiveEdge = some (pred, id) ∧
    lookup "intentState" c.handoff = some (enumV 2)

def _root_.KanderFormal.Proofs.TaskBoard.BoardState.authBindingMatches
    (mt : TaskBoard.BoardState) (b : HandoffAuthBinding) : Prop :=
  ∃ m ∈ mt.members, m.taskID = b.taskID ∧
    m.handoffTo = b.outgoingSucc ∧
    m.contractDigest = b.contractDigest ∧
    m.git.target = b.integrationTarget ∧
    (match b.incomingPred with
     | none => ¬ mt.isHandoffSucc b.taskID
     | some p => mt.hasHandoffEdge p b.taskID)

def _root_.KanderFormal.Proofs.TaskBoard.BoardState.hasMatchingAuth
    (mt : TaskBoard.BoardState) (c : ControlPlaneState) (pred succ : Nat) : Prop :=
  ∃ b ∈ c.handoffAuths, b.taskID = succ ∧ b.incomingPred = some pred ∧ mt.authBindingMatches b

structure HandoffGrantAuth (cfg : UnifiedConfig) (u : UnifiedState) where
  bindings : List HandoffAuthBinding
  nonEmpty : bindings ≠ []
  allMatch : ∀ b ∈ bindings, u.board.authBindingMatches b
  handoff : State
  effect :
    (∃ p s b, u.control.handoffActiveEdge = some (p, s) ∧
      b ∈ bindings ∧ b.taskID = s ∧ b.incomingPred = some p ∧
      ∃ e : Event, e.name = "grantAuth" ∧
        step HandoffContract.M cfg.control.handoff u.control.handoff e = some handoff) ∨
    ((∀ p s b, u.control.handoffActiveEdge = some (p, s) →
      b ∈ bindings → b.taskID = s → b.incomingPred = some p → False) ∧
      handoff = u.control.handoff)

def HandoffGrantAuth.apply {cfg u} (x : HandoffGrantAuth cfg u) : UnifiedState :=
  { u with control := { u.control with
    handoff := x.handoff, handoffAuths := x.bindings ++ u.control.handoffAuths } }

structure HandoffReconcileIntent (cfg : UnifiedConfig) (u : UnifiedState) where
  pred : Nat
  succ : Nat
  activeEdge : u.control.handoffActiveEdge = some (pred, succ)
  notYetActive : lookup "authStatus" u.control.handoff = some (enumV 0)
  matchingAuth : u.board.hasMatchingAuth u.control pred succ
  event : Event
  isGrant : event.name = "grantAuth"
  handoff : State
  contract : step HandoffContract.M cfg.control.handoff u.control.handoff event = some handoff

def HandoffReconcileIntent.apply {cfg u} (x : HandoffReconcileIntent cfg u) : UnifiedState :=
  { u with control := { u.control with handoff := x.handoff } }

def UnboundTermination (s t : StartOrderWorkerProgress.JointState) : Prop :=
  (s.ord.st = 1 ∨ s.ord.st = 2) ∧ s.ord.bgen = 0 ∧ (t.ord.st = 4 ∨ t.ord.st = 5 ∨ t.ord.st = 6)

def restartOrder (u : UnifiedState) (id : Nat) :=
  let t := retryState (taskOrder u.control u.startOrder id)
  { u with
    control := bumpOrderSeq (putOrder u.control id t) id
    startOrder := putFocus u.control u.startOrder id t }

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

inductive ContractUpdate (pm : Params) (mt : BoardState) (taskID : Nat) (kind : TaskMutation) (gen : Nat)
    (beforeEdge : Option (Nat × Nat)) (before : State) : Option (Nat × Nat) → State → Prop where
  | standalone (noTransfer : kind ≠ .handoff)
      (notHandoffClaim : kind = .claim → ¬ mt.isHandoffPred taskID ∧ ¬ mt.isHandoffSucc taskID) :
      ContractUpdate pm mt taskID kind gen beforeEdge before beforeEdge before
  | first {pred succ after} (hasEdge : mt.hasHandoffEdge pred succ)
      (edgeMatch : beforeEdge = some (pred, succ))
      (transfer : kind = .handoff) (isPred : taskID = pred) (worktree target base : Bool)
      (ok : step HandoffContract.M pm before
        ⟨"commitHandoff",[natV gen,boolV worktree,boolV target,boolV base]⟩ = some after) :
      ContractUpdate pm mt taskID kind gen beforeEdge before (some (pred, succ)) after
  | firstWithAuth {pred succ pre after} (hasEdge : mt.hasHandoffEdge pred succ)
      (edgeMatch : beforeEdge = some (pred, succ))
      (transfer : kind = .handoff) (isPred : taskID = pred)
      (notYetActive : lookup "authStatus" before = some (enumV 0))
      (grantOk : step HandoffContract.M pm before
        ⟨"grantAuth",[boolV false,boolV true,boolV true,boolV true]⟩ = some pre)
      (worktree target base : Bool)
      (ok : step HandoffContract.M pm pre
        ⟨"commitHandoff",[natV gen,boolV worktree,boolV target,boolV base]⟩ = some after) :
      ContractUpdate pm mt taskID kind gen beforeEdge before (some (pred, succ)) after
  | head {pred succ after} (hasEdge : mt.hasHandoffEdge pred succ)
      (isHead : ¬ mt.isHandoffSucc pred)
      (edgeReady : beforeEdge = none ∨ beforeEdge = some (pred, succ))
      (claim : kind = .claim) (isPred : taskID = pred) (graph prereqs binding : Bool)
      (ok : step HandoffContract.M pm before
        ⟨"claimHead",[boolV graph,boolV prereqs,boolV binding]⟩ = some after) :
      ContractUpdate pm mt taskID kind gen beforeEdge before (some (pred, succ)) after
  | successor {pred succ after} (hasEdge : mt.hasHandoffEdge pred succ)
      (edgeMatch : beforeEdge = some (pred, succ))
      (predHandedOff : ∃ p ∈ mt.members, p.taskID = pred ∧ p.card.col = 7)
      (claim : kind = .claim) (isSucc : taskID = succ) (host : Bool)
      (ok : step HandoffContract.M pm before
        ⟨"claimSuccessor",[boolV host,boolV false]⟩ = some after) :
      ContractUpdate pm mt taskID kind gen beforeEdge before (some (pred, succ)) after

structure TaskWrite (cfg : UnifiedConfig) (u : UnifiedState) where
  kind : TaskMutation
  index : Nat
  m : MemberSlot
  n : MemberSlot
  event : Event
  activeEdge : Option (Nat × Nat)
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
  contract : ContractUpdate cfg.control.handoff u.board m.taskID kind m.claim.gen u.control.handoffActiveEdge u.control.handoff activeEdge handoff
  valid : SlotInv u.board n

def TaskWrite.apply {cfg u} (x : TaskWrite cfg u) :=
  {u with board := {u.board with members := setSlot u.board.members x.index x.n}
          control := {u.control with handoffActiveEdge := x.activeEdge, handoff := x.handoff}}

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

inductive HandoffOrderEffect (pm : Params) (auth : StartOrderWorkerProgress.UserAuthorization)
    (m n : MemberSlot) (s : StartOrderWorkerProgress.JointState) :
    StartOrderWorkerProgress.JointState → Prop where
  | supersede {ord' : StartOrder.Ord}
      (openBound : OpenBinding s)
      (sameGen : s.ord.bgen = m.claim.gen)
      (sameClaim : s.claim = m.claim)
      (leave : step ServerClaim.M pm (ServerClaim.enc s.claim)
        ⟨"leave", [natV m.claim.gen, natV m.claim.gen, boolV false]⟩ = some (ServerClaim.enc n.claim))
      (ordStep : step StartOrder.M pm (StartOrder.enc s.ord)
        ⟨"supersede", [natV m.claim.gen]⟩ = some (StartOrder.enc ord')) :
      HandoffOrderEffect pm auth m n s { s with claim := n.claim, ord := ord', execRecord := .ended }
  | noneApplicable
      (notOpen : ¬ OpenBinding s)
      (noSupersede : step StartOrder.M pm (StartOrder.enc s.ord)
        ⟨"supersede", [natV m.claim.gen]⟩ = none) :
      HandoffOrderEffect pm auth m n s s

theorem HandoffOrderEffect.preserve_inv {pm auth m n s next}
    (h : HandoffOrderEffect pm auth m n s next)
    (inv : StartOrderWorkerProgress.JointInv pm s) :
    StartOrderWorkerProgress.JointInv pm next := by
  cases h with
  | noneApplicable => exact inv
  | @supersede ord' openBound sameGen sameClaim leave ordStep =>
    have hGen : s.ord.bgen = s.claim.gen := sameGen.trans (congrArg ServerClaim.Cl.gen sameClaim.symm)
    have hCl : step ServerClaim.M pm (ServerClaim.enc s.claim)
        ⟨"leave", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc n.claim) := by
      simpa [sameClaim] using leave
    have hOrd : if s.ord.st = 2 ∧ s.ord.bgen = s.claim.gen ∧ s.ord.bgen ≠ 0 then
        step StartOrder.M pm (StartOrder.enc s.ord) ⟨"supersede", [natV s.claim.gen]⟩ = some (StartOrder.enc ord')
      else ord' = s.ord := by
      rw [ite_eq_left ⟨openBound.1, hGen, openBound.2⟩]
      simpa [sameClaim] using ordStep
    exact StartOrderWorkerProgress.step_joint_inv inv
      (StartOrderWorkerProgress.JointStep.supersedeByLeave (auth := auth) hCl hOrd)

theorem HandoffOrderEffect.not_open {pm auth m n s next}
    (h : HandoffOrderEffect pm auth m n s next) :
    ¬ OpenBinding next := by
  cases h with
  | noneApplicable notOpen => exact notOpen
  | @supersede ord' _ _ _ _ ordStep =>
    rw [StartOrder.step_supersede] at ordStep
    split at ordStep
    · have eq := StartOrder.enc_inj (Option.some.inj ordStep)
      intro active
      have stEq := congrArg StartOrder.Ord.st eq
      have h2 := active.1
      dsimp only at stEq h2
      omega
    · cases ordStep

structure HandoffLinkEdit (u : UnifiedState) where
  index : Nat
  pred : MemberSlot
  succ : MemberSlot
  slot : u.board.members[index]? = some pred
  succMem : succ ∈ u.board.members
  distinct : pred.taskID ≠ succ.taskID
  predTodo : pred.card.col = 1
  predUnclaimed : pred.claim.held = false
  succTodo : succ.card.col = 1
  notFrozen : lookup "frozen" u.control.handoff = some (boolV false)
  noPredLink : pred.handoffTo = none
  noExistingIncoming : ¬ u.board.isHandoffSucc succ.taskID
  noTwoCycle : succ.handoffTo ≠ some pred.taskID
  noOpenSuccOrder : (taskOrder u.control u.startOrder succ.taskID).ord.st ≠ 1 ∧
    (taskOrder u.control u.startOrder succ.taskID).ord.st ≠ 2

def HandoffLinkEdit.linked {u : UnifiedState} (x : HandoffLinkEdit u) : MemberSlot :=
  { x.pred with handoffTo := some x.succ.taskID, cardRev := x.pred.cardRev + 1, specLines := setHandoffToLine x.pred.specLines x.succ.taskID }

def HandoffLinkEdit.apply {u : UnifiedState} (x : HandoffLinkEdit u) : UnifiedState :=
  { u with board := { u.board with members := setSlot u.board.members x.index x.linked } }

theorem HandoffLinkEdit.preserve {u : UnifiedState} (x : HandoffLinkEdit u) (inv : BoardInv u.board) :
    BoardInv x.apply.board := by
  refine ⟨?_, ?_⟩
  · change ((u.board.members.set x.index x.linked).map (·.taskID)).Pairwise (· < ·)
    rw [setSlot_map_eq _ _ x.pred x.linked (·.taskID) x.slot rfl]
    exact inv.idsOrdered
  · intro m hm
    rcases mem_setSlot_iff hm with rfl | old
    · have prev := inv.membersValid _ (List.mem_of_getElem? x.slot)
      exact { prev with revPos := Nat.succ_pos _ }
    · exact { inv.membersValid _ old with }

theorem HandoffLinkEdit.establishes_edge {u : UnifiedState} (x : HandoffLinkEdit u) :
    x.apply.board.hasHandoffEdge x.pred.taskID x.succ.taskID := by
  have hLt := (List.getElem?_eq_some_iff.mp x.slot).1
  have hLinkedIn : x.linked ∈ setSlot u.board.members x.index x.linked :=
    List.mem_of_getElem? (i := x.index) (by simp [setSlot, hLt])
  have hDiffSlot : x.succ ≠ x.pred := fun eq => x.distinct (congrArg MemberSlot.taskID eq.symm)
  have hSuccIn : x.succ ∈ setSlot u.board.members x.index x.linked :=
    keep_other x.slot x.succMem hDiffSlot x.linked
  exact ⟨x.distinct, ⟨x.linked, hLinkedIn, rfl, rfl⟩, ⟨x.succ, hSuccIn, rfl⟩⟩

theorem HandoffLinkEdit.preserves_existing_edges {u : UnifiedState} (x : HandoffLinkEdit u)
    {a b : Nat} (h : u.board.hasHandoffEdge a b) : x.apply.board.hasHandoffEdge a b := by
  obtain ⟨hNe, ⟨m, hm, hmId, hmTo⟩, ⟨n, hn, hnId⟩⟩ := h
  have hLt := (List.getElem?_eq_some_iff.mp x.slot).1
  have hLinkedIn : x.linked ∈ setSlot u.board.members x.index x.linked :=
    List.mem_of_getElem? (i := x.index) (by simp [setSlot, hLt])
  have hmNe : m ≠ x.pred := by
    intro eq
    rw [eq, x.noPredLink] at hmTo
    cases hmTo
  refine ⟨hNe, ⟨m, keep_other x.slot hm hmNe x.linked, hmId, hmTo⟩, ?_⟩
  by_cases hnEq : n = x.pred
  · exact ⟨x.linked, hLinkedIn, by rw [HandoffLinkEdit.linked, ← hnEq, hnId]⟩
  · exact ⟨n, keep_other x.slot hn hnEq x.linked, hnId⟩

structure HandoffCommit (cfg : UnifiedConfig) (u : UnifiedState) where
  pred : Nat
  succ : Nat
  edge : u.board.hasHandoffEdge pred succ
  activeEdge : u.control.handoffActiveEdge = some (pred, succ)
  write : TaskWrite cfg u
  authTargetMatch : lookup "intentState" write.handoff = some (enumV 1) ↔
    (u.board.hasMatchingAuth u.control pred succ ∧
      (lookup "authStatus" u.control.handoff = some (enumV 0) ∨
       lookup "authContractMatch" u.control.handoff = some (boolV true)))
  isPred : write.m.taskID = pred
  isHandoff : write.kind = .handoff
  distinct : pred ≠ succ
  succTodo : ∃ m ∈ u.board.members, m.taskID = succ ∧ m.card.col = 1
  nextOrder : StartOrderWorkerProgress.JointState
  orderEffect : HandoffOrderEffect cfg.startOrderParams cfg.startOrderAuth write.m write.n
    (taskOrder u.control u.startOrder write.m.taskID) nextOrder

def HandoffCommit.apply {cfg u} (x : HandoffCommit cfg u) : UnifiedState :=
  { u with
    board := { u.board with members := setSlot u.board.members x.write.index x.write.n }
    control := { putOrder u.control x.write.m.taskID x.nextOrder with
      handoffActiveEdge := x.write.activeEdge, handoff := x.write.handoff }
    startOrder := putFocus u.control u.startOrder x.write.m.taskID x.nextOrder }

theorem HandoffCommit.preserve {cfg u} (x : HandoffCommit cfg u) (inv : BoardInv u.board) :
    BoardInv x.apply.board := x.write.preserve inv

structure HandoffReplayTxn (cfg : UnifiedConfig) (u : UnifiedState) where
  pred : Nat
  succ : Nat
  edge : u.board.hasHandoffEdge pred succ
  activeEdge : u.control.handoffActiveEdge = some (pred, succ)
  index : Nat
  m : MemberSlot
  selected : u.board.members[index]? = some m
  isPred : m.taskID = pred
  handedOff : m.card.col = 7
  released : m.claim.held = false
  gen : Nat
  sameGen : gen = m.claim.gen
  samePayload : Bool
  handoff : State
  contract : step HandoffContract.M cfg.control.handoff u.control.handoff
    ⟨"replayHandoff", [natV gen, boolV samePayload]⟩ = some handoff

def HandoffReplayTxn.apply {cfg u} (x : HandoffReplayTxn cfg u) : UnifiedState :=
  { u with control := { u.control with handoff := x.handoff } }

inductive OrderCreateStep (pm : Params) (auth : StartOrderWorkerProgress.UserAuthorization)
    (mt : BoardState) (id : Nat) (s : StartOrderWorkerProgress.JointState) :
    StartOrderWorkerProgress.JointState → Prop where
  | fresh {next : StartOrderWorkerProgress.JointState}
      (ordCreate : StartOrderWorkerProgress.JointStep pm auth s next)
      (created : step StartOrder.M pm (StartOrder.enc s.ord) ⟨"create", []⟩ = some (StartOrder.enc next.ord))
      (frame : next = { s with ord := next.ord }) :
      OrderCreateStep pm auth mt id s next
  | retry (ok : CanReorder pm mt id s) :
      OrderCreateStep pm auth mt id s (retryState s)

theorem OrderCreateStep.preserve_inv {pm auth mt id s next}
    (h : OrderCreateStep pm auth mt id s next)
    (inv : StartOrderWorkerProgress.JointInv pm s) :
    StartOrderWorkerProgress.JointInv pm next := by
  cases h with
  | fresh ordCreate => exact StartOrderWorkerProgress.step_joint_inv inv ordCreate
  | retry ok => exact ok.inv inv auth

structure HandoffOrderCreate (cfg : UnifiedConfig) (u : UnifiedState) where
  pred : Nat
  succ : Nat
  edge : u.board.hasHandoffEdge pred succ
  activeEdge : u.control.handoffActiveEdge = some (pred, succ)
  predHandedOff : ∃ p ∈ u.board.members, p.taskID = pred ∧ p.card.col = 7
  taskID : Nat
  isSucc : taskID = succ
  distinct : pred ≠ succ
  target : ∃ m ∈ u.board.members, m.taskID = taskID ∧ m.identified = true ∧
    m.card.col = 1 ∧ m.claim.held = false
  sameHost : Bool
  auto : Bool
  autoAuth : auto = true → u.board.hasMatchingAuth u.control pred succ
  handoff : State
  contract : step HandoffContract.M cfg.control.handoff u.control.handoff
    ⟨"orderSuccessor", [boolV sameHost, boolV auto]⟩ = some handoff
  nextOrder : StartOrderWorkerProgress.JointState
  order : OrderCreateStep cfg.startOrderParams cfg.startOrderAuth u.board taskID
    (taskOrder u.control u.startOrder taskID) nextOrder
  unbound : nextOrder.ord.bgen = 0

def HandoffOrderCreate.apply {cfg u} (x : HandoffOrderCreate cfg u) : UnifiedState :=
  { u with
    control := bumpOrderSeq { putOrder u.control x.taskID x.nextOrder with handoff := x.handoff } x.taskID
    startOrder := putFocus u.control u.startOrder x.taskID x.nextOrder }

inductive UnboundOrderEnd where
  | fail | cancel | sweep
  deriving DecidableEq

def UnboundOrderEnd.matches (kind : UnboundOrderEnd) (pm : Params)
    (s t : StartOrderWorkerProgress.JointState) : Prop :=
  match kind with
  | .fail =>
      s.workerPendingOutcome = true ∧ s.workerOutcomeQueued = true ∧
      t = { s with
        ord := t.ord, workerPendingOutcome := false, workerOutcomeQueued := false,
        workerOutcomeDue := false } ∧
      step StartOrder.M pm (StartOrder.enc s.ord) ⟨"fail", [boolV true]⟩ = some (StartOrder.enc t.ord)
  | .cancel =>
      t = { s with ord := t.ord } ∧
      step StartOrder.M pm (StartOrder.enc s.ord) ⟨"cancel", []⟩ = some (StartOrder.enc t.ord)
  | .sweep =>
      t = { s with ord := t.ord } ∧
      ((s.orderExpired = true ∧
          step StartOrder.M pm (StartOrder.enc s.ord) ⟨"expire", [boolV true]⟩ = some (StartOrder.enc t.ord)) ∨
       (s.hostOnline = false ∧
          step StartOrder.M pm (StartOrder.enc s.ord) ⟨"hostLost", [boolV true]⟩ = some (StartOrder.enc t.ord)))

structure HandoffOrderRelease (cfg : UnifiedConfig) (u : UnifiedState) where
  pred : Nat
  succ : Nat
  edge : u.board.hasHandoffEdge pred succ
  activeEdge : u.control.handoffActiveEdge = some (pred, succ)
  kind : UnboundOrderEnd
  taskID : Nat
  isSucc : taskID = succ
  unboundBefore : (taskOrder u.control u.startOrder taskID).ord.bgen = 0
  nextOrder : StartOrderWorkerProgress.JointState
  ordStep : StartOrderWorkerProgress.JointStep cfg.startOrderParams cfg.startOrderAuth
    (taskOrder u.control u.startOrder taskID) nextOrder
  action : kind.matches cfg.startOrderParams (taskOrder u.control u.startOrder taskID) nextOrder
  unboundAfter : nextOrder.ord.bgen = 0
  handoff : State
  contract : step HandoffContract.M cfg.control.handoff u.control.handoff
    ⟨"releaseOrder", []⟩ = some handoff

def HandoffOrderRelease.apply {cfg u} (x : HandoffOrderRelease cfg u) : UnifiedState :=
  { u with
    control := { putOrder u.control x.taskID x.nextOrder with handoff := x.handoff }
    startOrder := putFocus u.control u.startOrder x.taskID x.nextOrder }

inductive HandoffClaimRole where
  | head (graph prereqs binding : Bool)
  | successor (sameHost auto : Bool)
  deriving DecidableEq

def HandoffClaimRole.target (pred succ : Nat) : HandoffClaimRole → Nat
  | .head .. => pred
  | .successor .. => succ

def HandoffClaimRole.event : HandoffClaimRole → Event
  | .head g p b => ⟨"claimHead", [boolV g, boolV p, boolV b]⟩
  | .successor sh auto => ⟨"claimSuccessor", [boolV sh, boolV auto]⟩

structure HandoffClaimOrder (cfg : UnifiedConfig) (u : UnifiedState) where
  pred : Nat
  succ : Nat
  edge : u.board.hasHandoffEdge pred succ
  role : HandoffClaimRole
  headOnly : (∃ g p b, role = .head g p b) → ¬ u.board.isHandoffSucc pred
  headEdge : (∃ g p b, role = .head g p b) →
    u.control.handoffActiveEdge = none ∨ u.control.handoffActiveEdge = some (pred, succ)
  succEdge : (∃ sh auto, role = .successor sh auto) →
    u.control.handoffActiveEdge = some (pred, succ) ∧
    ∃ p ∈ u.board.members, p.taskID = pred ∧ p.card.col = 7
  succAuth : ∀ sh, role = .successor sh true → u.board.hasMatchingAuth u.control pred succ
  index : Nat
  before : MemberSlot
  after : MemberSlot
  taskID : Nat
  orderTask : Nat
  requestOrderID : Nat
  nextOrder : StartOrderWorkerProgress.JointState
  record : ExecutionRecord
  handoff : State
  slot : u.board.members[index]? = some before
  identity : before.taskID = taskID
  key : after.taskID = taskID
  roleMatch : role.target pred succ = taskID
  distinct : pred ≠ succ
  orderIDPos : requestOrderID ≠ 0
  orderIDMatch : requestOrderID = u.control.orderSeq orderTask
  goal : after.goal = before.goal
  unmodified : after = { before with claim := after.claim, card := after.card, cardRev := after.cardRev }
  revision : after.cardRev = before.cardRev + 1
  valid : SlotInv u.board after
  card : step CardLifecycle.M Bounds.cardParams (CardLifecycle.enc before.card)
    ⟨"move", [enumV 2, boolV true]⟩ = some (CardLifecycle.enc after.card)
  lease : step ServerClaim.M u.board.bounds.claimParams (ServerClaim.enc before.claim)
    ⟨"claim", [boolV true]⟩ = some (ServerClaim.enc after.claim)
  orderClaim : step StartOrder.M cfg.startOrderParams
    (StartOrder.enc (taskOrder u.control u.startOrder orderTask).ord)
    ⟨"claim", [boolV true, boolV (orderTask == taskID), natV after.claim.gen]⟩ =
    some (StartOrder.enc nextOrder.ord)
  order : StartOrderWorkerProgress.JointStep cfg.startOrderParams cfg.startOrderAuth
    (taskOrder u.control u.startOrder orderTask) nextOrder
  effect : OrderEffect cfg.control.ledgerParams u.control taskID index before after
    (taskOrder u.control u.startOrder orderTask) nextOrder record .bind
  contract : step HandoffContract.M cfg.control.handoff u.control.handoff
    role.event = some handoff

def HandoffClaimOrder.apply {cfg u} (x : HandoffClaimOrder cfg u) : UnifiedState :=
  { u with
    board := { u.board with members := setSlot u.board.members x.index x.after }
    control := { putOrder u.control x.taskID x.nextOrder with
      execution := fun k => if k = x.taskID then some x.record else u.control.execution k
      handoffActiveEdge := some (x.pred, x.succ)
      handoff := x.handoff }
    startOrder := putFocus u.control u.startOrder x.taskID x.nextOrder }

theorem HandoffClaimOrder.orderTask_eq {cfg u} (x : HandoffClaimOrder cfg u) :
    x.orderTask = x.taskID := by
  have h := x.orderClaim
  rw [StartOrder.step_claim] at h
  split at h
  · rename_i ok
    exact beq_iff_eq.mp ok.2.2.2.2.1
  · cases h

theorem HandoffClaimOrder.bound_gen {cfg u} (x : HandoffClaimOrder cfg u) :
    x.nextOrder.ord = ⟨2, x.after.claim.gen⟩ ∧ x.nextOrder.ord.bgen = x.after.claim.gen ∧
    x.after.claim.gen ≠ 0 := by
  have h := x.orderClaim
  rw [StartOrder.step_claim] at h
  split at h
  · rename_i ok
    have eq := StartOrder.enc_inj (Option.some.inj h)
    exact ⟨eq.symm, by rw [← eq], ok.2.2.2.2.2⟩
  · cases h

theorem HandoffClaimOrder.preserve {cfg u} (x : HandoffClaimOrder cfg u) (inv : BoardInv u.board) :
    BoardInv x.apply.board := by
  refine ⟨?_, ?_⟩
  · change ((u.board.members.set x.index x.after).map (·.taskID)).Pairwise (· < ·)
    rw [setSlot_map_eq _ _ x.before x.after (·.taskID) x.slot (x.key.trans x.identity.symm)]
    exact inv.idsOrdered
  · intro m hm
    rcases mem_setSlot_iff hm with rfl | old
    · exact { x.valid with }
    · exact { inv.membersValid m old with }

structure PreemptClaimOrder (cfg : UnifiedConfig) (u : UnifiedState) where
  write : TaskWrite cfg u
  isClaim : write.kind = .claim
  sameClaim : (taskOrder u.control u.startOrder write.m.taskID).claim = write.m.claim
  openUnbound : ((taskOrder u.control u.startOrder write.m.taskID).ord.st = 1 ∨
    (taskOrder u.control u.startOrder write.m.taskID).ord.st = 2) ∧
    (taskOrder u.control u.startOrder write.m.taskID).ord.bgen = 0
  nextOrd : StartOrder.Ord
  leaseOrd : step ServerClaim.M cfg.startOrderParams
    (ServerClaim.enc (taskOrder u.control u.startOrder write.m.taskID).claim)
    ⟨"claim", [boolV true]⟩ = some (ServerClaim.enc write.n.claim)
  preempt : step StartOrder.M cfg.startOrderParams
    (StartOrder.enc (taskOrder u.control u.startOrder write.m.taskID).ord)
    ⟨"preempt", []⟩ = some (StartOrder.enc nextOrd)

def PreemptClaimOrder.nextOrder {cfg u} (x : PreemptClaimOrder cfg u) :
    StartOrderWorkerProgress.JointState :=
  { taskOrder u.control u.startOrder x.write.m.taskID with
    claim := x.write.n.claim, ord := x.nextOrd, execRecord := .pending }

def PreemptClaimOrder.apply {cfg u} (x : PreemptClaimOrder cfg u) : UnifiedState :=
  { u with
    board := { u.board with members := setSlot u.board.members x.write.index x.write.n }
    control := { putOrder u.control x.write.m.taskID x.nextOrder with
      handoffActiveEdge := x.write.activeEdge, handoff := x.write.handoff }
    startOrder := putFocus u.control u.startOrder x.write.m.taskID x.nextOrder }

theorem PreemptClaimOrder.preserve {cfg u} (x : PreemptClaimOrder cfg u) (inv : BoardInv u.board) :
    BoardInv x.apply.board := x.write.preserve inv

theorem PreemptClaimOrder.preserve_inv {cfg u} (x : PreemptClaimOrder cfg u)
    (inv : StartOrderWorkerProgress.JointInv cfg.startOrderParams
      (taskOrder u.control u.startOrder x.write.m.taskID)) :
    StartOrderWorkerProgress.JointInv cfg.startOrderParams x.nextOrder :=
  StartOrderWorkerProgress.step_joint_inv inv
    (StartOrderWorkerProgress.JointStep.preemptByOtherClaim (auth := cfg.startOrderAuth) x.leaseOrd x.preempt)

theorem PreemptClaimOrder.preempted_ord {cfg u} (x : PreemptClaimOrder cfg u) :
    x.nextOrd = ⟨4, 0⟩ := by
  have h := x.preempt
  rw [StartOrder.step_preempt] at h
  split at h
  · have eq := StartOrder.enc_inj (Option.some.inj h)
    rw [← eq, x.openUnbound.2]
  · cases h

theorem PreemptClaimOrder.not_open {cfg u} (x : PreemptClaimOrder cfg u) :
    ¬ OpenBinding x.nextOrder := by
  intro active
  have hEq := x.preempted_ord
  have h2 := active.1
  dsimp only [PreemptClaimOrder.nextOrder] at h2
  rw [hEq] at h2
  cases h2

def _root_.KanderFormal.Proofs.TaskBoard.BoardState.inFrozenChain
    (mt : TaskBoard.BoardState) (c : ControlPlaneState) (id : Nat) : Prop :=
  lookup "frozen" c.handoff = some (boolV true) ∧
    ∃ p s, c.handoffActiveEdge = some (p, s) ∧ mt.sameHandoffChain p id

def SpecEdit.frozenChainGuard (u : UnifiedState) (m : MemberSlot) (q : SpecEdit) : Prop :=
  u.board.inFrozenChain u.control m.taskID → q.git.target = m.git.target

def SpecEdit.handoffSync (pm : Params) (u : UnifiedState) (i : Nat) (m : MemberSlot) (q : SpecEdit)
    (after : State) : Prop :=
  ((∃ p, u.control.handoffActiveEdge = some (p, m.taskID) ∧
      lookup "authContractMatch" u.control.handoff = some (boolV true) ∧
      ¬ (edit u.board i m q).hasMatchingAuth u.control p m.taskID) ∧
    step HandoffContract.M pm u.control.handoff ⟨"contractDrift", []⟩ = some after) ∨
  ((∀ p, u.control.handoffActiveEdge = some (p, m.taskID) →
      lookup "authContractMatch" u.control.handoff = some (boolV true) →
      (edit u.board i m q).hasMatchingAuth u.control p m.taskID) ∧
    after = u.control.handoff)

inductive UnifiedStep (cfg : UnifiedConfig) : UnifiedState → UnifiedState → Prop where
  | taskWrite {u : UnifiedState} (x : TaskWrite cfg u)
      (noHandoff : x.kind ≠ .handoff)
      (noOpenClaimOrder : x.kind = .claim →
        (taskOrder u.control u.startOrder x.m.taskID).ord.st ≠ 1 ∧
        (taskOrder u.control u.startOrder x.m.taskID).ord.st ≠ 2)
      (ready : WritesReady u.control) (settled : ¬OpenBinding (taskOrder u.control u.startOrder x.m.taskID))
      (clear : u.issueSys = none) : UnifiedStep cfg u x.apply
  | preemptClaimOrder {u : UnifiedState} (x : PreemptClaimOrder cfg u)
      (ready : WritesReady u.control) (clear : u.issueSys = none) :
      UnifiedStep cfg u x.apply
  | linkHandoffEdge {u : UnifiedState} (x : HandoffLinkEdit u)
      (ready : WritesReady u.control) (clear : u.issueSys = none) :
      UnifiedStep cfg u x.apply
  | handoffGrantAuth {u : UnifiedState} (x : HandoffGrantAuth cfg u)
      (ready : WritesReady u.control) : UnifiedStep cfg u x.apply
  | handoffReconcileIntent {u : UnifiedState} (x : HandoffReconcileIntent cfg u)
      (ready : WritesReady u.control) : UnifiedStep cfg u x.apply
  | handoffCommit {u : UnifiedState} (x : HandoffCommit cfg u)
      (ready : WritesReady u.control) (clear : u.issueSys = none) :
      UnifiedStep cfg u x.apply
  | handoffReplay {u : UnifiedState} (x : HandoffReplayTxn cfg u)
      (ready : WritesReady u.control) :
      UnifiedStep cfg u x.apply
  | handoffOrderCreate {u : UnifiedState} (x : HandoffOrderCreate cfg u)
      (ready : WritesReady u.control) :
      UnifiedStep cfg u x.apply
  | handoffOrderRelease {u : UnifiedState} (x : HandoffOrderRelease cfg u)
      (ready : WritesReady u.control) :
      UnifiedStep cfg u x.apply
  | handoffClaimOrder {u : UnifiedState} (x : HandoffClaimOrder cfg u)
      (ready : WritesReady u.control) (clear : u.issueSys = none) :
      UnifiedStep cfg u x.apply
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
      (notSucc : ¬ u.board.isHandoffSucc id)
      (ok : CanReorder cfg.startOrderParams u.board id (taskOrder u.control u.startOrder id))
      (ready : WritesReady u.control) :
      UnifiedStep cfg u (restartOrder u id)
  | stepLinkedOrder {u : UnifiedState} (id : Nat) {next : StartOrderWorkerProgress.JointState}
      (linked : id ≠ u.control.orderTask)
      (h : StartOrderWorkerProgress.JointStep cfg.startOrderParams cfg.startOrderAuth
        (u.control.otherOrders id) next)
      (bound : OrderClaim u.board id (u.control.otherOrders id).claim)
      (atomic : OrderFrame (u.control.otherOrders id) next)
      (noSuccCreate : (u.control.otherOrders id).ord.st = 0 → next.ord.st = 1 → ¬ u.board.isHandoffSucc id)
      (noHandoffReleaseBypass : UnboundTermination (u.control.otherOrders id) next →
        ¬ (HandoffOrdered u.board u.control id ∧ ∃ m ∈ u.board.members, m.taskID = id ∧ m.card.col = 1))
      (ready : WritesReady u.control) :
      UnifiedStep cfg u
        { u with control := maybeBumpOrderSeq (putOrder u.control id next) id (u.control.otherOrders id) next }
  | stepStartOrder {u : UnifiedState} {so' : StartOrderWorkerProgress.JointState}
      (h : StartOrderWorkerProgress.JointStep cfg.startOrderParams cfg.startOrderAuth u.startOrder so')
      (bound : OrderClaim u.board u.control.orderTask u.startOrder.claim) (atomic : OrderWritable u so')
      (noSuccCreate : u.startOrder.ord.st = 0 → so'.ord.st = 1 → ¬ u.board.isHandoffSucc u.control.orderTask)
      (noHandoffReleaseBypass : UnboundTermination u.startOrder so' →
        ¬ (HandoffOrdered u.board u.control u.control.orderTask ∧
          ∃ m ∈ u.board.members, m.taskID = u.control.orderTask ∧ m.card.col = 1))
      (ready : WritesReady u.control) :
      UnifiedStep cfg u
        { u with
          control := maybeBumpOrderSeq u.control u.control.orderTask u.startOrder so'
          startOrder := so' }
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
  | editSpec {u : UnifiedState} (i : Nat) (m : MemberSlot) (q : SpecEdit) (handoff : State)
      (slot : u.board.members[i]? = some m)
      (authorized : q.authorized u.board.bounds m) (fresh : freeReceipt u.board q.scopedKey = true)
      (frozenOk : SpecEdit.frozenChainGuard u m q)
      (sync : SpecEdit.handoffSync cfg.control.handoff u i m q handoff)
      (ready : WritesReady u.control) :
      UnifiedStep cfg u {u with board := edit u.board i m q, control := {u.control with handoff := handoff}}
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
