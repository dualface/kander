import KanderFormal.Proofs.UnifiedWorkflowMutation

namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal TaskBoard StartOrderWorkerProgress

def OpenBinding (s : JointState) : Prop :=
  s.ord.st = 2 ∧ s.ord.bgen ≠ 0

def NoBindings (c : ControlPlaneState) (f : JointState) :=
  ∀ id, ¬ OpenBinding (taskOrder c f id)

structure OwnsOrder (m : MemberSlot) (s : JointState) : Prop where
  working : m.card.col = 2
  identified : m.identified = true
  held : m.claim.held = true
  active : m.claim.st = 2
  same : m.claim.gen = s.claim.gen

def OwnsRecord (c : ControlPlaneState) (id : Nat) (s : JointState) :=
  ∃ x, c.execution id = some x ∧ x.generation = s.claim.gen ∧ x.boundOrder = true ∧ x.released = none

def OrdersAligned (c : ControlPlaneState) (f : JointState) (mt : BoardState) : Prop :=
  ∀ id, OpenBinding (taskOrder c f id) →
    (∃ m ∈ mt.members, m.taskID = id ∧ OwnsOrder m (taskOrder c f id)) ∧
    OwnsRecord c id (taskOrder c f id)

def OrdersStable (c : ControlPlaneState) (f : JointState) (a b : BoardState) :=
  OrdersAligned c f a → OrdersAligned c f b

theorem OrdersStable.no_orders {c f a b} (none : NoBindings c f) : OrdersStable c f a b :=
  fun _ id h => (none id h).elim

theorem OrdersStable.same_members {c f a b} (h : b.members = a.members) : OrdersStable c f a b := by
  unfold OrdersStable OrdersAligned
  rw [h]
  exact id

theorem NoBindings.init {c : ControlPlaneState}
    (h : ∀ id, c.otherOrders id = initJoint) : NoBindings c initJoint := by
  intro id active
  have eq : taskOrder c initJoint id = initJoint := by simp [taskOrder, h]
  rw [eq] at active
  cases active.1

theorem keep_other {ms : List MemberSlot} {i : Nat} {m a : MemberSlot}
    (slot : ms[i]? = some m) (old : a ∈ ms) (diff : a ≠ m) (n : MemberSlot) :
    a ∈ setSlot ms i n := by
  obtain ⟨j, hj, rfl⟩ := List.mem_iff_getElem.mp old
  have ne : j ≠ i := by
    intro eq; subst j
    rw [List.getElem?_eq_getElem hj] at slot
    exact diff (Option.some.inj slot)
  exact List.mem_of_getElem? (by rw [setSlot, List.getElem?_set_ne ne.symm, List.getElem?_eq_getElem hj])

theorem OrdersStable.expire {c f} {mt : BoardState} {i : Nat} {m : MemberSlot}
    (slot : mt.members[i]? = some m) :
    OrdersStable c f mt {mt with members := setSlot mt.members i {m with claim := {m.claim with live := false}}} := by
  intro aligned id active
  obtain ⟨⟨a, mem, key, own⟩, recd⟩ := aligned id active
  refine ⟨?_, recd⟩
  by_cases same : a = m
  · subst a
    refine ⟨{m with claim := {m.claim with live := false}}, List.mem_of_getElem? (i := i) ?_, key, {own with}⟩
    simp [setSlot, (List.getElem?_eq_some_iff.mp slot).1]
  exact ⟨a, keep_other slot mem same _, key, own⟩

inductive OrderTxnKind where
  | bind | release | takeover (changes : Bool)
  deriving DecidableEq

def txnRevision (kind : OrderTxnKind) (rev : Nat) : Nat :=
  match kind with
  | .bind | .takeover true => rev + 1
  | _ => rev

def serviceSlot (kind : OrderTxnKind) (m n : MemberSlot) :=
  {n with cardRev := if kind = OrderTxnKind.takeover true then m.cardRev else n.cardRev}

def orderSource (kind : OrderTxnKind) (s : JointState) :=
  match kind with
  | .takeover _ => {s with claim := {s.claim with live := false}}
  | _ => s

theorem source_inv {pm s} (kind : OrderTxnKind) (inv : JointInv pm s) :
    JointInv pm (orderSource kind s) := by
  cases kind with
  | bind | release => exact inv
  | takeover =>
    cases h : s.claim.live with
    | true =>
      exact step_joint_inv (auth := ⟨true⟩) inv
        (.leaseExpire (by rw [ServerClaim.step_expire]; simp [h]))
    | false =>
      have same : {s.claim with live := false} = s.claim := by rw [← h]
      simpa only [orderSource, same] using inv

structure TakeoverInput where
  taskID : Nat
  revision : Nat
  generation : Nat
  freshExecution : Bool
  decision : String
  changes : Bool

def TakeoverInput.checked (q : TakeoverInput) (m : MemberSlot) (s : JointState)
    (old : ExecutionRecord) : Bool :=
  q.taskID == m.taskID && m.identified && m.card.col == 2 &&
  q.revision != 0 && q.revision == m.cardRev && q.revision == revisionOf old.ledger &&
  q.generation == m.claim.gen && m.claim.held && m.claim.st == 2 && !m.claim.live &&
  q.freshExecution && (q.decision.toList.any fun c => !c.isWhitespace) &&
  s.ord.st == 2 && s.ord.bgen != 0 && s.ord.bgen == q.generation &&
  s.claim.gen == q.generation && s.claim.held && s.claim.st == 2 &&
  old.generation == q.generation && old.boundOrder && old.released.isNone

def takeoverLedger (lp : Params) (q : TakeoverInput) (old : ExecutionRecord) :
    Option ExecutionRecord := do
  let some (.scalar (.nat f)) := lookup "record" old.ledger | none
  let ledger ← step Machines.ExecutionLedger.executionLedgerMachine lp old.ledger
    ⟨"takeover", [natV f, boolV true, boolV q.changes]⟩
  return ⟨q.generation + 1, revisionOf ledger, false, ledger, none⟩

def StopTicket.Valid (t : StopTicket) (id gen rev : Nat) : Prop :=
  t.taskID = id ∧ t.generation = gen ∧ t.revision = rev ∧
  (t.decision.toList.any fun c => !c.isWhitespace) = true ∧ t.stopped = true ∧ t.fresh = true

def startBoundLedger (lp : Params) (expected i id gen : Nat) (m n : MemberSlot)
    (prior : Option ExecutionRecord) : Option ExecutionRecord := do
  guard (expected == 0 || expected == m.cardRev)
  runLedger lp true ⟨i,id,gen,gen,.start m.cardRev true⟩ n prior

inductive OrderEffect (lp : Params) (c : ControlPlaneState) (id i : Nat)
    (m n : MemberSlot) (s t : JointState) (r : ExecutionRecord) : OrderTxnKind → Prop where
  | bind (old : s.claim = m.claim) (todo : m.card.col = 1) (empty : s.ord.bgen = 0)
      (owned : OwnsOrder n t) (held : n.claim = t.claim)
      (opened : OpenBinding t) (pending : t.execRecord = .pending)
      (expected : Nat)
      (stored : startBoundLedger lp expected i id t.claim.gen m n (c.execution id) = some r)
      (launch : r.launchRevision = n.cardRev) (published : revisionOf r.ledger = n.cardRev)
      (recorded : lookup "recRev" r.ledger = some (natV n.cardRev))
      (generation : r.generation = t.claim.gen) (bound : r.boundOrder = true) (fresh : r.released = none) :
      OrderEffect lp c id i m n s t r .bind
  | release (ticket : StopTicket) (valid : ticket.Valid id m.claim.gen m.cardRev)
      (openOrder : OpenBinding s) (owned : OwnsOrder m s)
      (lost : n.claim = t.claim) (state : n.claim.st = 3) (ended : t.execRecord = .ended)
      (closed : t.ord.st = 4)
      (prior : ExecutionRecord) (found : c.execution id = some prior)
      (gen : prior.generation = m.claim.gen) (bound : prior.boundOrder = true)
      (current : prior.released = none)
      (write : r = {prior with released := some ticket}) :
      OrderEffect lp c id i m n s t r .release

  | takeover (q : TakeoverInput) (old : ExecutionRecord) (found : c.execution id = some old)
      (checked : q.checked m s old = true) (same : n.claim = t.claim)
      (closed : t.ord.st = 4) (ended : t.execRecord = .ended)
      (newHolder : n.claim = ⟨true,2,q.generation+1,true⟩)
      (handoff : takeoverLedger lp q old = some r)
      (aligned : revisionOf r.ledger = n.cardRev) :
      OrderEffect lp c id i m n s t r (.takeover q.changes)

structure OrderTxn (lp pm : Params) (auth : UserAuthorization) (mt : BoardState)
    (c : ControlPlaneState) (f : JointState) (id : Nat) where
  kind : OrderTxnKind
  index : Nat
  before : MemberSlot
  after : MemberSlot
  next : JointState
  record : ExecutionRecord
  slot : mt.members[index]? = some before
  identity : before.taskID = id
  key : after.taskID = id
  notDone : after.card.col ≠ 4
  revision : after.cardRev = txnRevision kind before.cardRev
  releaseGen : kind = .release → after.claim.gen = before.claim.gen
  scope : OrderClaim mt id (taskOrder c f id).claim
  goal : after.goal = before.goal
  handoff : after.handoffTo = before.handoffTo
  valid : SlotInv mt after
  lease : ∃ e, step ServerClaim.M mt.bounds.claimParams (ServerClaim.enc before.claim) e =
    some (ServerClaim.enc after.claim)
  order : JointStep pm auth (orderSource kind (taskOrder c f id)) next
  standaloneBind : kind = .bind → ¬ mt.isHandoffPred id ∧ ¬ mt.isHandoffSucc id
  effect : OrderEffect lp c id index before after (taskOrder c f id) next record kind

namespace OrderTxn
variable {lp pm auth mt c f id} (x : OrderTxn lp pm auth mt c f id)

def board : BoardState := {mt with members := setSlot mt.members x.index x.after}
def store (ctrl : ControlPlaneState) : ControlPlaneState :=
  {putOrder ctrl id x.next with execution := fun k => if k = id then some x.record else ctrl.execution k}

open TaskBoard

theorem keys : x.board.members.map (·.taskID) = mt.members.map (·.taskID) :=
  setSlot_map_eq _ _ _ _ _ x.slot (x.key.trans x.identity.symm)

theorem intent : goals x.board = goals mt :=
  setSlot_map_eq _ _ _ _ _ x.slot x.goal

theorem handoff_map :
    x.board.members.map (fun m => (m.taskID, m.handoffTo)) =
      mt.members.map (fun m => (m.taskID, m.handoffTo)) :=
  setSlot_map_eq _ _ _ _ _ x.slot (by rw [x.key, x.identity, x.handoff])

theorem preserve (inv : BoardInv mt) : BoardInv x.board := by
  refine ⟨x.keys.symm ▸ inv.idsOrdered, ?_⟩
  intro n h
  rcases mem_setSlot_iff h with rfl | old
  · exact {x.valid with}
  exact {inv.membersValid _ old with}

end OrderTxn
end KanderFormal.Proofs.UnifiedWorkflow
