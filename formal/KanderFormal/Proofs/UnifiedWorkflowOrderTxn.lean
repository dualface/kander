import KanderFormal.Proofs.UnifiedWorkflowMutation

namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal MultiTakeoverModel StartOrderWorkerProgress

def OpenBinding (s : JointState) : Prop :=
  s.ord.st = 2 ∧ s.ord.bgen ≠ 0

def NoBindings (c : ControlPlaneState) (f : JointState) :=
  ∀ id, ¬ OpenBinding (taskOrder c f id)

/-- Expiry affects the lease clock, while the order is keyed by generation. -/
structure OwnsOrder (m : MemberSlot) (s : JointState) : Prop where
  working : m.card.col = 2
  group : m.inGroup = true
  held : m.claim.held = true
  active : m.claim.st = 2
  same : m.claim.gen = s.claim.gen

def OwnsRecord (c : ControlPlaneState) (id : Nat) (s : JointState) :=
  ∃ x, c.execution id = some x ∧ x.generation = s.claim.gen ∧ x.boundOrder = true ∧ x.released = none

def OrdersAligned (c : ControlPlaneState) (f : JointState) (mt : MultiState) : Prop :=
  ∀ id, OpenBinding (taskOrder c f id) →
    (∃ m ∈ mt.members, m.taskID = id ∧ OwnsOrder m (taskOrder c f id)) ∧
    OwnsRecord c id (taskOrder c f id)

/-- A plain group step may neither discard nor replace a pending holder. -/
def OrdersStable (c : ControlPlaneState) (f : JointState) (a b : MultiState) :=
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

theorem OrdersStable.expire {c f} {mt : MultiState} {i : Nat} {m : MemberSlot}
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

/-- The member kernel transfers the lease. The execution kernel owns
the optional revision bump when the new launcher changes the text. -/
def serviceSlot (kind : OrderTxnKind) (m n : MemberSlot) :=
  {n with cardRev := if kind = OrderTxnKind.takeover true then m.cardRev else n.cardRev}

/-- The order journal caches the claim at bind time. Observe lease expiry
inside the transaction, using the service holder as the clock authority. -/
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
      exact step_joint_inv (auth := ⟨true,true⟩) inv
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
  q.taskID == m.taskID && m.inGroup && m.card.col == 2 && !m.dispatch.bound &&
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

/-- Zero omits the optional expected version. The ledger event always
uses the authoritative todo revision read inside the transaction. -/
def startBoundLedger (lp : Params) (expected i id gen : Nat) (m n : MemberSlot)
    (prior : Option ExecutionRecord) : Option ExecutionRecord := do
  guard (expected == 0 || expected == m.cardRev)
  runLedger lp true ⟨i,id,gen,gen,.start m.cardRev true⟩ n prior

/-- Claims install the pending ledger and bind the journal in one transaction.
A stopped executor releases its holder and supersedes the matching journal.
The release record remains alongside the original execution ledger. -/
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

structure OrderTxn (lp pm : Params) (auth : UserAuthorization) (mt : MultiState)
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
  service : MultiTakeoverStep mt {mt with members := setSlot mt.members index (serviceSlot kind before after)}
  order : JointStep pm auth (orderSource kind (taskOrder c f id)) next
  effect : OrderEffect lp c id index before after (taskOrder c f id) next record kind

namespace OrderTxn
variable {lp pm auth mt c f id} (x : OrderTxn lp pm auth mt c f id)

def board : MultiState := {mt with members := setSlot mt.members x.index x.after}
def store (ctrl : ControlPlaneState) : ControlPlaneState :=
  {putOrder ctrl id x.next with execution := fun k => if k = id then some x.record else ctrl.execution k}

open MultiTakeoverProgress

theorem keys : x.board.members.map (·.taskID) = mt.members.map (·.taskID) :=
  setSlot_map_eq _ _ _ _ _ x.slot (x.key.trans x.identity.symm)

theorem intent : goals x.board = goals mt := by
  have e := (multi_takeover_step_preserves_intent x.service).1.symm
  simpa only [goals, board, setSlot, List.map_set, serviceSlot] using e

theorem preserve (inv : MultiInv mt) : MultiInv x.board := by
  have mid := step_preserves_inv x.service inv
  refine { mid with idsOrdered := x.keys.symm ▸ inv.idsOrdered, membersValid := ?_ }
  intro n h
  rcases mem_setSlot_iff h with rfl | old
  · have has := mid.membersValid (serviceSlot x.kind x.before x.after)
      (List.mem_of_getElem? (i := x.index) (List.getElem?_set_self (List.getElem?_eq_some_iff.mp x.slot).1))
    have pos := (inv.membersValid _ (List.mem_of_getElem? x.slot)).revPos
    exact {has with revPos := by rw [x.revision]; unfold txnRevision; split <;> omega}
  exact {inv.membersValid _ old with}

end OrderTxn
end KanderFormal.Proofs.UnifiedWorkflow
