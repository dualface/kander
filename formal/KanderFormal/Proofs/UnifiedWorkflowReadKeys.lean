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
def requestAt (c : ControlPlaneState) (focus : WorkerRequestProgress.JointState) (id : Nat) :=
  if id = c.requestTask then focus else c.otherRequests id

def putRequest (c : ControlPlaneState) (id : Nat) (t : WorkerRequestProgress.JointState) :=
  { c with otherRequests := fun k => if k = id then t else c.otherRequests k }

def taskRequests (c : ControlPlaneState) (focus : WorkerRequestProgress.JointState)
    (pre : Option PreExistingDispatchProgress.PreExistingJointState) (id : Nat) :=
  let prior := proposals pre id
  let q := (requestAt c focus id).req
  if q.st ≠ 0 then q :: prior else prior

end KanderFormal.Proofs.UnifiedWorkflow
