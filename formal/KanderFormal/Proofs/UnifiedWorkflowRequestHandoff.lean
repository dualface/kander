import KanderFormal.Proofs.UnifiedWorkflowProdRoutes

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement
open KanderFormal UnifiedWorkflow MultiTakeoverModel

/-- Frozen POST receipts and the worker's mutable delivery journals are
separate from the server's terminal writes. Key zero designates the
legacy journal. Dispatch rows have their own namespace. -/
inductive RequestIdentity where
  | journal (key : Nat)
  | proposal (dispatchID generation revision ordinal : Nat)

abbrev RetiredRequests := Nat → RequestIdentity → Option ServerRequest.Rq

def initialRetired : RetiredRequests := fun _ _ => none

/-- Same operation-relative frame as internal/server/request_kernel.go.
The increment is applied to the original durable revision. -/
def supersedeRequest (next : Nat) (r : ServerRequest.Rq) : Option ServerRequest.Rq :=
  let rev := if r.rev ≥ 2^31 then 1 else r.rev
  let x := {r with
    rev := rev
    tgen := if r.tgen < next then 0 else if r.tgen = next then 1 else 2
    prev := if r.prev = 0 then 0 else 2}
  let pm : Params := fun k => if k = "maxGen" then 2 else max (rev + 1) 2
  if (step ServerRequest.M pm (ServerRequest.enc x) ⟨"supersede",[natV 1]⟩).isSome
  then some {r with st := 5, rev := r.rev + 1} else none

theorem supersedeRequest_spec (next : Nat) (r : ServerRequest.Rq) :
    supersedeRequest next r =
      if r.tgen < next ∧ (r.st = 1 ∨ r.st = 2)
      then some {r with st := 5, rev := r.rev + 1} else none := by
  unfold supersedeRequest
  dsimp only
  rw [ServerRequest.step_supersede]
  by_cases lt : r.tgen < next
  · simp [lt,Nat.le_max_left]
  simp [lt,Nat.le_max_left]
  split <;> simp

def incomingGeneration (a b : MultiState) (id : Nat) : Option Nat := do
  let old ← a.members.find? (·.taskID == id)
  let current ← b.members.find? (·.taskID == id)
  guard (old.claim.held && old.claim.gen < current.claim.gen)
  return current.claim.gen

/-- The proposal model has dispatch identity and target generation but
no per-file ID. Count only duplicates within one dispatch snapshot so
inserting another dispatch cannot retarget a stored result. -/
def sameProposal (did gen rev : Nat) (s : PreExistingDispatchProgress.ProposalSlot) :=
  s.dispatchID == did && s.req.tgen == gen && s.req.prev == rev

def journalRequest (u : UnifiedState) (id : Nat) : RequestIdentity → Option ServerRequest.Rq
  | .journal key => some (requestAt u.control u.workerReq (id,key)).req
  | .proposal did gen rev ordinal =>
    (((proposalSlots u.preDispatch id).filter (sameProposal did gen rev))[ordinal]?).map (·.req)

/-- The atomic write scans the previous request files for each changed
holder. A retained terminal file is never replaced by a late worker
response, a retry, a new generation or an index refresh. -/
def stageSupersedeRequests (prior : RetiredRequests) (u v : UnifiedState) : RetiredRequests :=
  fun id key => match prior id key with
  | some r => some r
  | none => do
    let gen ← incomingGeneration u.multiTakeover v.multiTakeover id
    let old ← journalRequest u id key
    supersedeRequest gen old

def serverRequest (retired : RetiredRequests) (key : RequestKey) (localRq : ServerRequest.Rq) :=
  (retired key.1 (.journal key.2)).getD localRq

def serverProposals (retired : RetiredRequests)
    (pre : Option PreExistingDispatchProgress.PreExistingJointState) (id : Nat) :=
  let xs := proposalSlots pre id
  xs.zipIdx.map fun (s,i) =>
    let rank := (xs.take i).countP (sameProposal s.dispatchID s.req.tgen s.req.prev)
    (retired id (.proposal s.dispatchID s.req.tgen s.req.prev rank)).getD s.req

def serverRequests (retired : RetiredRequests) (c : ControlPlaneState)
    (focus : WorkerRequestProgress.JointState)
    (pre : Option PreExistingDispatchProgress.PreExistingJointState) (id : Nat) : List RequestView :=
  let prior := (serverProposals retired pre id).map fun r => RequestView.mk none r
  let history := if c.requestTask.1 == id && focus.req.st != 0
    then ⟨none,serverRequest retired c.requestTask focus.req⟩ :: prior else prior
  history ++ c.notes.filterMap fun r =>
    if r.input.taskID == id then
      some ⟨some r.input.visible,serverRequest retired r.input.address (c.otherRequests r.input.address).req⟩
    else none

theorem retire_old_active {u v : UnifiedState} {id gen key} {r : ServerRequest.Rq}
    {prior : RetiredRequests} (fresh : prior id key = none)
    (changed : incomingGeneration u.multiTakeover v.multiTakeover id = some gen)
    (row : journalRequest u id key = some r) (old : r.tgen < gen)
    (active : r.st = 1 ∨ r.st = 2) :
    stageSupersedeRequests prior u v id key = some {r with st := 5, rev := r.rev+1} := by
  simp [stageSupersedeRequests,fresh,changed,row,supersedeRequest_spec,old,active]

theorem preserve_other_task {u v : UnifiedState} {id}
    (other : incomingGeneration u.multiTakeover v.multiTakeover id = none)
    (prior : RetiredRequests) :
    stageSupersedeRequests prior u v id = prior id := by
  funext key
  unfold stageSupersedeRequests
  cases prior id key <;> simp [other]

theorem preserve_current_or_closed {u v : UnifiedState} {id gen key} {r : ServerRequest.Rq}
    (changed : incomingGeneration u.multiTakeover v.multiTakeover id = some gen)
    (row : journalRequest u id key = some r)
    (keep : gen ≤ r.tgen ∨ (r.st ≠ 1 ∧ r.st ≠ 2)) (prior : RetiredRequests) :
    stageSupersedeRequests prior u v id key = prior id key := by
  have deny : ¬ (r.tgen < gen ∧ (r.st = 1 ∨ r.st = 2)) := by omega
  unfold stageSupersedeRequests
  cases prior id key <;> simp [changed,row,supersedeRequest_spec,deny]

end KanderFormal.Proofs.UnifiedWorkflowRefinement
