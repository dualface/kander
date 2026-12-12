import KanderFormal.Proofs.UnifiedWorkflowControl
import KanderFormal.Proofs.UnifiedWorkflowCoupling

/-! Reconciliation joins request facts to live task records before publishing
a complete member table and a single checkpoint revision. -/
namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal MultiTakeoverModel

structure GroupObservation where
  generation : Nat
  tokenGen : Nat
  expected : Nat
  rows : List (Nat × Nat × Bool)

def unconfirmedExecution (c : ControlPlaneState) (m : MemberSlot) : Bool :=
  match c.execution m.taskID with
  | none => false
  | some x => x.generation == m.claim.gen &&
    (lookup "status" x.ledger == some (enumV 1) || lookup "status" x.ledger == some (enumV 3))

/-- A stale observation rejects the request. An invalid delivery observed on
a pending execution is a member failure and preserves its last accepted row. -/
def deliveryAllowed (c : ControlPlaneState) (m : MemberSlot) (reported : Bool) : Bool :=
  let mach := Machines.CoordinatorEvidence.coordinatorEvidenceMachine
  (run mach (fun _ => 0) (initial mach (fun _ => 0))
    ⟨"observeDelivery", [boolV (unconfirmedExecution c m), boolV reported]⟩).2

def mirrorColumn (m : MemberSlot) : Nat :=
  m.card.col - 1

def GroupObservation.reports (q : GroupObservation) (id : Nat) : Bool :=
  (q.rows.lookup id).any (·.2)

def memberDecision (c : ControlPlaneState) (m : MemberSlot) (q : GroupObservation)
    (old : CoordinatorMember.Mb) : Event :=
  let col := mirrorColumn m
  if m.cardRev < old.rev then ⟨"block", []⟩
  else if old.confirmed && col ≥ 3 then ⟨"acceptConfirmed", [enumV col, natV m.cardRev, boolV true]⟩
  else if col ≥ 4 then
    ⟨"acceptTerminal", [enumV col, natV m.cardRev, natV m.cardRev, natV m.dispatch.round,
      boolV m.dispatch.bound, boolV true, boolV true, boolV false]⟩
  else if deliveryAllowed c m (q.reports m.taskID) then
    ⟨"accept", [enumV col, natV m.cardRev, natV m.cardRev, natV m.dispatch.round,
      boolV false, boolV true, boolV false]⟩
  else ⟨"block", []⟩

abbrev Mirrors := Nat → CoordinatorMember.Mb

def observationRows (mt : MultiState) (q : GroupObservation) :=
  (mt.members.filter (·.inGroup)).map fun m => (m.taskID, m.cardRev, q.reports m.taskID)

def changedMirrors (mt : MultiState) (next : Mirrors) : Bool :=
  mt.members.any fun m => m.inGroup &&
    CoordinatorMember.enc (next m.taskID) != CoordinatorMember.enc (mt.mirror.entries m.taskID)

def reconcileResult (mt : MultiState) (r : Option PlanRoster) (q : GroupObservation)
    (next : Mirrors) : MultiState :=
  { mt with mirror := if changedMirrors mt next then {
      entries := fun id => if (activeIDs mt r).contains id then next id else mt.mirror.entries id
      version := mt.mirror.version + 1
      epoch := mt.coord.gen
      removals := removalCount r
      request := q.rows } else mt.mirror }

structure CheckedReconcile (p : Params) (mt : MultiState) (r : Option PlanRoster)
    (c : ControlPlaneState) (q : GroupObservation) (next : Mirrors) : Prop where
  lease : step ServerGroupLease.M mt.bounds.coordParams (ServerGroupLease.enc mt.coord)
    ⟨"require", [boolV true, natV q.generation, natV q.tokenGen]⟩ = some (ServerGroupLease.enc mt.coord)
  members : q.rows.map Prod.fst = activeIDs mt r
  unique : (q.rows.map Prod.fst).Nodup
  present : q.rows ≠ []
  snapshot : q.rows = observationRows mt q
  verified : ∀ m ∈ mt.members, m.inGroup = true →
    let old := mt.mirror.entries m.taskID
    step CoordinatorMember.M p (CoordinatorMember.enc old) (memberDecision c m q old) =
      some (CoordinatorMember.enc (next m.taskID))
  checkpoint :
    let old := checkpointOf mt r
    let after := checkpointOf (reconcileResult mt r q next) r
    step Coordinator.M p (Coordinator.enc old)
      ⟨"reconcile", [boolV true, boolV true, natV q.generation, natV q.expected,
        boolV (q.rows == mt.mirror.request && q.expected + 1 == old.rev),
        boolV true, boolV true, boolV true, boolV false, boolV (changedMirrors mt next),
        natV after.blocked, boolV (old.rev < p "maxRev")]⟩ = some (Coordinator.enc after)
  commit : step ServerGroupLease.M mt.bounds.coordParams (ServerGroupLease.enc mt.coord)
    ⟨"writeAfter", [boolV true, natV q.generation, natV q.tokenGen, boolV true]⟩ =
      some (ServerGroupLease.enc mt.coord)

end KanderFormal.Proofs.UnifiedWorkflow
