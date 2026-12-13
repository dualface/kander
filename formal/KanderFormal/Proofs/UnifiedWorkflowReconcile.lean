import KanderFormal.Proofs.UnifiedWorkflowControl
import KanderFormal.Proofs.UnifiedWorkflowCoupling

/-! Reconciliation joins request facts to live task records before publishing
a complete member table and a single checkpoint revision. -/
namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal MultiTakeoverModel

structure GitDelivery where
  taskID : Nat
  branch : String
  target : String
  commit : String
  deriving BEq

structure GroupObservation where
  generation : Nat
  tokenGen : Nat
  expected : Nat
  rows : List (Nat × Nat × MemberReport)
  checks : List (GitDelivery × Bool) := []

def GroupObservation.reports (q : GroupObservation) (id : Nat) : MemberReport :=
  ((q.rows.lookup id).map Prod.snd).getD {}

def unconfirmedExecution (c : ControlPlaneState) (m : MemberSlot) : Bool :=
  match c.execution m.taskID with
  | none => false
  | some x => x.released.isNone && x.generation == m.claim.gen &&
    (lookup "status" x.ledger == some (enumV 1) || lookup "status" x.ledger == some (enumV 3))

def evidenceAllows (name : String) (args : List Bool) : Bool :=
  let mach := Machines.CoordinatorEvidence.coordinatorEvidenceMachine
  (run mach (fun _ => 0) (initial mach (fun _ => 0)) ⟨name, args.map boolV⟩).2

abbrev commitValid := validOID

/-- The verifier is external. Only its verdict on the exact production
tuple can justify recording an unbound delivery. -/
def firstDelivery (m : MemberSlot) (q : GroupObservation)
    (report : MemberReport) : Bool :=
  let facts : GitDelivery := ⟨m.taskID, m.git.branch, m.git.target, report.commit⟩
  let verdicts := q.checks.filter (·.1 == facts)
  evidenceAllows "unboundObservation" [report.dispatch != 0, report.epoch != 0, !report.base.isEmpty] &&
    (report.commit.isEmpty ||
      (evidenceAllows "firstDelivery" [m.card.col == 3, m.git.valid,
          commitValid report.commit, !verdicts.isEmpty] &&
        m.git.branch != m.git.target && verdicts.all (·.2)))

def deliveryAllowed (c : ControlPlaneState) (m : MemberSlot) (q : GroupObservation) : Bool :=
  let report := q.reports m.taskID
  let pending := unconfirmedExecution c m
  evidenceAllows "observeDelivery" [pending, !report.commit.isEmpty] &&
    (pending || if !m.dispatch.bound then firstDelivery m q report
    else match m.dispatchRecord with
    | none => false
    | some record =>
      evidenceAllows "dispatchBinding"
        [report.dispatch == m.dispatch.round && report.epoch == m.dispatch.epoch &&
          record.matchesMember m,
         report.base == record.base] &&
      match record.completed with
      | none => report.commit.isEmpty
      | some (commit, col) => evidenceAllows "completionRecord"
          [commit == record.source && commit == report.commit, commitValid report.commit, col == 3, col == 4])

def mirrorColumn (m : MemberSlot) : Nat := m.card.col - 1

def memberDecision (c : ControlPlaneState) (m : MemberSlot) (q : GroupObservation)
    (old : CoordinatorMember.Mb) : Event :=
  let col := mirrorColumn m
  if m.cardRev < old.rev then ⟨"block", []⟩
  else if old.confirmed && col ≥ 3 then ⟨"acceptConfirmed", [enumV col, natV m.cardRev, boolV true]⟩
  else if col ≥ 4 then
    ⟨"acceptTerminal", [enumV col, natV m.cardRev, natV m.cardRev, natV m.dispatch.round,
      boolV m.dispatch.bound, boolV true, boolV true, boolV false]⟩
  else if deliveryAllowed c m q then
    ⟨"accept", [enumV col, natV m.cardRev, natV m.cardRev, natV m.dispatch.round,
      boolV false, boolV true, boolV false]⟩
  else ⟨"block", []⟩

abbrev Mirrors := Nat → CoordinatorMember.Mb

def observationRows (mt : MultiState) (q : GroupObservation) :=
  (mt.members.filter (·.inGroup)).map fun m => (m.taskID, m.cardRev, q.reports m.taskID)

def deliveryAfter (mt : MultiState) (q : GroupObservation) (next : Mirrors) (id : Nat) :=
  let old := mt.mirror.deliveries id
  let commit := (q.reports id).commit
  match mt.members.find? (fun m => m.taskID == id && m.inGroup) with
  | none => old
  | some m =>
    if (next id).blocked || (next id).confirmed || m.card.col ≥ 5 then old
    else if commit.isEmpty then
      match settledDelivery m with
      | some source => some (m.claim.gen, source)
      | none => old.filter (·.1 == m.claim.gen)
    else some (m.claim.gen, commit)

def changedMirrors (mt : MultiState) (q : GroupObservation) (next : Mirrors) : Bool :=
  mt.members.any fun m => m.inGroup &&
    (CoordinatorMember.enc (next m.taskID) != CoordinatorMember.enc (mt.mirror.entries m.taskID) ||
      deliveryAfter mt q next m.taskID != mt.mirror.deliveries m.taskID)

def reconcileResult (mt : MultiState) (r : Option PlanRoster) (q : GroupObservation)
    (next : Mirrors) : MultiState :=
  { mt with mirror := if changedMirrors mt q next then {
      entries := fun id => if (activeIDs mt r).contains id then next id else mt.mirror.entries id
      deliveries := deliveryAfter mt q next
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
        boolV true, boolV true, boolV true, boolV false, boolV (changedMirrors mt q next),
        natV after.blocked, boolV (old.rev < p "maxRev")]⟩ = some (Coordinator.enc after)
  commit : step ServerGroupLease.M mt.bounds.coordParams (ServerGroupLease.enc mt.coord)
    ⟨"writeAfter", [boolV true, natV q.generation, natV q.tokenGen, boolV true]⟩ =
      some (ServerGroupLease.enc mt.coord)

end KanderFormal.Proofs.UnifiedWorkflow
