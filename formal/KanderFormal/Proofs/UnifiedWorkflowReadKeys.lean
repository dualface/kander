import KanderFormal.Proofs.UnifiedWorkflowMutation

namespace KanderFormal.Proofs.UnifiedWorkflow
open KanderFormal MultiTakeoverModel StartOrderWorkerProgress

def retrySeed (s : JointState) := { initJoint with claim := s.claim }
def retryState (s : JointState) := { retrySeed s with ord := ⟨1,0⟩, inTaskGroup := true }

structure CanReorder (pm : Params) (mt : MultiState) (id : Nat) (s : JointState) : Prop where
  terminal : s.ord.st = 4 ∨ s.ord.st = 5 ∨ s.ord.st = 6
  ready : ∃ m ∈ mt.members, m.taskID = id ∧ m.card.col = 1 ∧ m.claim.held = false ∧
    m.claim = s.claim ∧ m.inGroup = true
  create : step SO pm (StartOrder.enc ⟨0,0⟩) ⟨"create",[]⟩ = some (StartOrder.enc ⟨1,0⟩)

theorem CanReorder.scope {pm mt id s} (ok : CanReorder pm mt id s) :
    OrderClaim mt id s.claim := by
  obtain ⟨m, mem, key, _, _, eq, g⟩ := ok.ready
  exact .current ⟨m, mem, key, g, eq⟩

theorem CanReorder.inv {pm mt id s} (ok : CanReorder pm mt id s)
    (old : JointInv pm s) (auth : UserAuthorization) : JointInv pm (retryState s) := by
  have seed : JointInv pm (retrySeed s) := {
    init_joint_inv pm with
    claimReach := old.claimReach
    bgenLeClaimGen := Nat.zero_le _
    acceptedBoundActive := by simp [retrySeed, initJoint]
    nonStartedNoDangling := by simp [retrySeed, initJoint] }
  exact step_joint_inv (auth := auth) seed (.createOrder true ok.create (by simp [retrySeed, initJoint]))

structure StoredOrder where
  orderID : Nat
  taskID : Nat
  order : StartOrder.Ord

/-- Newest first. A fresh opaque key models the server ID. A terminal
record survives later attempts and cannot be overwritten by their updates. -/
def updateOrders (rows : List StoredOrder) (id : Nat) (o : StartOrder.Ord) :=
  let insert := StoredOrder.mk (rows.length + 101) id o :: rows
  if o.st = 0 then rows else
  match rows.find? (·.taskID == id) with
  | none => insert
  | some prev =>
    if prev.order.st ≥ 3 then if o.st = 1 then insert else rows
    else rows.map fun r => if r.orderID = prev.orderID then { r with order := o } else r

def syncOrders (rows : List StoredOrder) (mt : MultiState) (c : ControlPlaneState) (focus : JointState) :=
  mt.members.foldl (fun db m => updateOrders db m.taskID (taskOrder c focus m.taskID).ord) rows

def proposals (pre : Option PreExistingDispatchProgress.PreExistingJointState)
    (id : Nat) : List ServerRequest.Rq :=
  match pre with
  | some (.preRework _ _ _ _ _ _ _ _ _ _ _ _ _ _ _ props) => (props id).map (·.req)
  | _ => []

/-- Each task owns its worker protocol, including replay slots. The local
journal keeps its original key when group members move or leave. -/
def requestAt (c : ControlPlaneState) (focus : WorkerRequestProgress.JointState) (id : RequestKey) :=
  if id = c.requestTask then focus else c.otherRequests id

def putRequest (c : ControlPlaneState) (id : RequestKey) (t : WorkerRequestProgress.JointState) :=
  { c with otherRequests := fun k => if k = id then t else c.otherRequests k }

def FiniteRequests (c : ControlPlaneState) : Prop :=
  ∃ keys : List RequestKey, ∀ id, (c.otherRequests id).req.st ≠ 0 → id ∈ keys

theorem FiniteRequests.empty {c : ControlPlaneState}
    (h : ∀ id, c.otherRequests id = WorkerRequestProgress.initJoint) : FiniteRequests c :=
  ⟨[], fun id ne => (ne (by rw [h]; rfl)).elim⟩

theorem FiniteRequests.write {c : ControlPlaneState}
    (h : FiniteRequests c) (id : RequestKey) (next : WorkerRequestProgress.JointState) :
    FiniteRequests (putRequest c id next) := by
  obtain ⟨keys, cover⟩ := h
  refine ⟨id :: keys, ?_⟩
  intro key active
  by_cases e : key = id
  · exact List.mem_cons.mpr (.inl e)
  exact List.mem_cons.mpr (.inr (cover key (by simpa [putRequest, e] using active)))

/-- One commit appends a frozen creation response and installs its own
mutable request journal. The directory is in server creation order. -/
def postRequest (c : ControlPlaneState) (n : NoteInput) (t : WorkerRequestProgress.JointState) :=
  {putRequest c n.address t with notes := c.notes ++ [n.receipt]}

def receiptFor (c : ControlPlaneState) (key : Nat) :=
  c.notes.find? fun r => r.input.key == key

def noteReplay (c : ControlPlaneState) (n : NoteInput) : Option NoteReceipt := do
  let old ← receiptFor c n.key
  guard (old.input = n)
  return old

structure CheckedNote (cl rq wd wr : Params) (mt : MultiState) (roster : Option PlanRoster)
    (c : ControlPlaneState) (n : NoteInput) (t : WorkerRequestProgress.JointState) : Prop where
  shape : n.valid = true
  unique : receiptFor c n.key = none
  other : n.address ≠ c.requestTask
  empty : (c.otherRequests n.address).req.st = 0
  target : ∃ m ∈ mt.members ++ (roster.map (·.detached)).getD [],
    m.taskID = n.taskID ∧ (m.card.col = 2 ∨ m.card.col = 3) ∧
    m.claim = t.claim ∧ m.claim.gen = n.generation
  original : t.req = n.receipt.original
  edge : WorkerRequestProgress.JointStep cl rq wd wr (c.otherRequests n.address) t

/-- The request ID abstracts the hash of the idempotency key.
The private receipt scope is absent from both GET and POST responses. -/
structure NoteView where
  taskID : Nat
  requestID : Nat
  generation : Nat
  sender : Nat
  message : String
  cardRevision : Nat

def NoteInput.visible (n : NoteInput) : NoteView :=
  ⟨n.taskID,n.key,n.generation,n.sender,n.message,n.cardRevision⟩

structure RequestView where
  note : Option NoteView
  state : ServerRequest.Rq

def taskRequests (c : ControlPlaneState) (focus : WorkerRequestProgress.JointState)
    (pre : Option PreExistingDispatchProgress.PreExistingJointState) (id : Nat) : List RequestView :=
  let prior := (proposals pre id).map fun r => RequestView.mk none r
  let history := if c.requestTask.1 == id && focus.req.st != 0 then ⟨none,focus.req⟩ :: prior else prior
  history ++ c.notes.filterMap fun r =>
    if r.input.taskID == id then some ⟨some r.input.visible, (c.otherRequests r.input.address).req⟩ else none

end KanderFormal.Proofs.UnifiedWorkflow
