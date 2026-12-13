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
  | bind | release
  deriving DecidableEq

def StopTicket.Valid (t : StopTicket) (id gen rev : Nat) : Prop :=
  t.taskID = id ∧ t.generation = gen ∧ t.revision = rev ∧
  (t.decision.toList.any fun c => !c.isWhitespace) = true ∧ t.stopped = true ∧ t.fresh = true

/-- Claims install the pending ledger and bind the journal in one transaction.
A stopped executor releases its holder and supersedes the matching journal.
The release record remains alongside the original execution ledger. -/
inductive OrderEffect (lp : Params) (c : ControlPlaneState) (id i : Nat)
    (m n : MemberSlot) (s t : JointState) (r : ExecutionRecord) : OrderTxnKind → Prop where
  | bind (old : s.claim = m.claim) (todo : m.card.col = 1) (empty : s.ord.bgen = 0)
      (owned : OwnsOrder n t) (held : n.claim = t.claim)
      (opened : OpenBinding t) (pending : t.execRecord = .pending)
      (stored : runLedger lp true ⟨i, id, t.claim.gen, t.claim.gen, .start (m.cardRev - 1) true⟩ n
        (c.execution id) = some r)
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
  sameRev : after.cardRev = before.cardRev
  releaseGen : kind = .release → after.claim.gen = before.claim.gen
  scope : OrderClaim mt id (taskOrder c f id).claim
  service : MultiTakeoverStep mt {mt with members := setSlot mt.members index after}
  order : JointStep pm auth (taskOrder c f id) next
  effect : OrderEffect lp c id index before after (taskOrder c f id) next record kind

namespace OrderTxn
variable {lp pm auth mt c f id} (x : OrderTxn lp pm auth mt c f id)

def board : MultiState := {mt with members := setSlot mt.members x.index x.after}
def store (ctrl : ControlPlaneState) : ControlPlaneState :=
  {putOrder ctrl id x.next with execution := fun k => if k = id then some x.record else ctrl.execution k}

end OrderTxn
end KanderFormal.Proofs.UnifiedWorkflow
