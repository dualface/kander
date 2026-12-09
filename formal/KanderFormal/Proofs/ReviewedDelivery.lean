import KanderFormal.Proofs.MemberDelivery
import KanderFormal.Proofs.WorkflowProgress
import KanderFormal.Proofs.ReviewClosureMembers

namespace KanderFormal.Proofs.ReviewedDelivery
open WorkflowProgress ReviewBatchClosure ReviewBatchDispositions

/-- Delivery facts read separately from the review obligation projection. -/
structure DeliverySnapshot where
  lifecycle : State
  publication : State
  reviewCopy : State

def published (s : State) :=
  let m := Machines.ServerDelivery.serverDeliveryMachine
  ((m.queries.find? (fun q => q.name == "delivered")).bind
    (evalQuery m (fun key => if key == "maxRev" then 3 else 1) s)) == some (boolV true)

structure SourceRow where
  version : RosterAssembly.VersionedMember
  member : WorkflowRecords.Cancellation ⊕ DeliverySnapshot

def SourceRow.goal (r : SourceRow) : Goal := match r.member with
  | .inl _ => .cancel
  | .inr _ => .deliver

def row (p : Plan) (w : SealWindow) (r : SourceRow) : ReviewedRow :=
  ⟨r.version, r.member.map id fun d =>
    ⟨d.lifecycle, d.publication,
      ReviewObligation.enc 2 p.closed.length (ReviewClosureMembers.project p (w.member r.version.id)), d.reviewCopy⟩⟩

/-- The service reads batch assignment, required roles and current-cycle roles
from the plan and its closure receipts in chronological order. -/
def recordedWindow (w : SealWindow) (rs : List Receipt) (es : List Entry)
    (cycle : Nat → String) : SealWindow :=
  let receipts := rs.reverse ++ es.map Entry.receipt
  {w with member := fun id => {w.member id with
    count := receipts.length
    has := fun i => receipts[i]?.any fun r => r.batch.members.contains id
    req := fun i k => receipts[i]?.any fun r => r.batch.required.any fun role => role.index == k
    cur := fun i k => receipts[i]?.any fun r => r.batch.required.any fun role =>
      role.index == k && ReviewCycle.explicitCycle r.originals role id (cycle id)}}

structure Standing (count : Nat) (w : SealWindow) (r : SourceRow) (d : DeliverySnapshot) : Prop where
  listed : r.version.id ∈ w.memberIDs
  included : w.excluded r.version.id = false
  inReview : lookup "column" d.lifecycle = some (enumV 3)
  live : (lookup "excluded" d.lifecycle == some (boolV true)) = false
  published : published d.publication = true
  current : lookup "rgen" d.publication = some (natV 1)
  roles : ReviewClosureMembers.Evidence count (w.member r.version.id)

private theorem version_row (p : Plan) (w : SealWindow) (r : SourceRow) :
    (row p w r).version = r.version := rfl

private theorem goal_row (p : Plan) (w : SealWindow) (r : SourceRow) :
    (row p w r).goal = r.goal := by cases r with | mk v m => cases m <;> rfl

def effectiveTarget (w : SealWindow) (rs : List Receipt) (es : List Entry) : Option String :=
  let batches := (rs.map Receipt.batch).reverse ++ es.map Entry.batch
  let active := batches.filter fun b =>
    let nonempty := !b.members.isEmpty
    let void := PlanEvidence.accepts "voidBatch" [nonempty, b.members.all w.excluded]
    PlanEvidence.accepts "activeBatch" [nonempty, void]
  active.getLast?.map Batch.target

structure Observation where
  target : String
  revision : Nat → Nat
  generation : Nat → Nat

def rowOK (w : SealWindow) (o : Observation) (target : Option String) (closed : Bool) (r : SourceRow) :=
  let id := r.version.id
  let named := r.member.isRight
  let bound := (MemberDelivery.runFacts "versionBound" [true, true, named]).2
  let versions := (MemberDelivery.runFacts "sameVersion"
    [bound, o.revision id == r.version.revision, o.generation id == r.version.generation]).2
  let m := Machines.MemberDelivery.memberDeliveryMachine
  let decision := run m (fun _ => 0) (initial m (fun _ => 0))
    ⟨"memberAction", enumV 2 :: [named, w.excluded id, closed, target == some o.target, true, false].map boolV⟩
  versions && (lookup "action" decision.1 == some (enumV (if named then 5 else 0)))

private theorem version_facts (named rev gen : Bool) :
    (MemberDelivery.runFacts "sameVersion" [(MemberDelivery.runFacts "versionBound" [true, true, named]).2, rev, gen]).2 =
      (rev && gen) := by cases named <;> cases rev <;> cases gen <;> decide

theorem stale_member (w : SealWindow) (o : Observation) (t : Option String) (closed : Bool) (r : SourceRow)
    (stale : o.revision r.version.id ≠ r.version.revision ∨ o.generation r.version.id ≠ r.version.generation) :
    rowOK w o t closed r = false := by
  rcases stale with h | h <;> simp [rowOK, version_facts, h]

theorem wrong_target (w : SealWindow) (o : Observation) (r : SourceRow) (d : DeliverySnapshot)
    (live : r.member = .inr d) (included : w.excluded r.version.id = false) (stale : target ≠ some o.target) :
    rowOK w o target true r = false := by
  have action : lookup "action" (run Machines.MemberDelivery.memberDeliveryMachine (fun _ => 0)
      (initial Machines.MemberDelivery.memberDeliveryMachine (fun _ => 0))
      ⟨"memberAction", enumV 2 :: [true,false,true,false,true,false].map boolV⟩).1 = some (enumV 3) := by decide
  have wrong : (target == some o.target) = false := Bool.eq_false_iff.mpr (fun h => stale (eq_of_beq h))
  simp only [rowOK, live, Sum.isRight, included, wrong, action]
  simp [enumV]

def reserve (p : Plan) (sealed : State) (w : SealWindow) (o : Observation)
    (rs : List Receipt) (es : List Entry) (rows : List SourceRow) := do
  guard (p.count > 0 && p.closed.length < 2^32)
  guard (rows.map (fun (r : SourceRow) => r.version.id) == w.peers.map Peer.id)
  guard (rows.all (rowOK w o (effectiveTarget w rs es) (NormalGroup.closed sealed)))
  NormalGroup.reserveGroup sealed ((rows.map (row p w)).filterMap ReviewedRow.contributor)

/-- Close every remaining batch, seal when required, read each member's own
completion gate, then reserve and finish the original versioned roster. Local
review/Git validation, member and group observations, authorization and the
final stable I/O window are inputs to this conditional continuation. -/
theorem finish (history : History rs) (inputs : Inputs rs es) (p : Plan) (source : SealWindow) (cycle : Nat → String)
    (count : p.count = rs.length + es.length) (nonempty : 0 < p.count)
    (capacity : p.closed.length = p.count + 1) (representable : p.closed.length < 2^32)
    (slots : ∀ i, i < p.count → p.closed[i]? = some (decide (i < rs.length)))
    (ready : p.sealed = false → CanSeal (recordedWindow source rs es cycle)) (rows : List SourceRow) (pages : List UploadPage)
    (o : Observation) (target : effectiveTarget source rs es = some o.target)
    (roster : rows.map (fun (r : SourceRow) => r.version.id) = source.peers.map Peer.id)
    (versions : ∀ r ∈ rows, o.revision r.version.id = r.version.revision ∧
      o.generation r.version.id = r.version.generation)
    (withdrawn : ∀ r ∈ rows, ∀ c, r.member = .inl c → source.excluded r.version.id = true)
    (members : ∀ r ∈ rows, ∀ d, r.member = .inr d → Standing p.count (recordedWindow source rs es cycle) r d)
    (live : 0 < (rows.map SourceRow.goal).count .deliver)
    (frozen : pages.flatMap (fun page => page.members) = rows.map fun r => (r.version, r.goal))
    (ordered : Ordered pages) :
    ∃ final, Closures p rs es final ∧ ∃ sealed,
      finishSeal final (recordedWindow source rs es cycle) = some sealed ∧
      reserve final sealed (recordedWindow source rs es cycle) o rs es rows =
        GroupPushRecovery.record .reserved ∧
      ∃ t, Path (Step true) (.review (rows.map SourceRow.goal) .sealed) t ∧
        outcomes t = some (rows.map SourceRow.goal) := by
  let w := recordedWindow source rs es cycle
  change ∀ r ∈ rows, ∀ d, r.member = .inr d → Standing p.count w r d at members
  change effectiveTarget w rs es = some o.target at target
  change rows.map _ = w.peers.map Peer.id at roster
  change ∀ r ∈ rows, ∀ c, r.member = .inl c → w.excluded r.version.id = true at withdrawn
  have room : p.count < p.closed.length := by omega
  obtain ⟨final, path, already, size, _, complete⟩ := close_remaining history inputs p count room slots
  have bounds := capacity_preserved path
  have finalRoom : final.count < final.closed.length := by omega
  let sealed := {final with sealed := true}
  have closed := closed_query sealed rfl complete
  have each : ∀ c ∈ (rows.map (row final w)).filterMap ReviewedRow.contributor, NormalGroup.DeliveredMember c := by
    intro c hc
    obtain ⟨r', hr', rc⟩ := List.mem_filterMap.mp hc
    obtain ⟨r, hr, rfl⟩ := List.mem_map.mp hr'
    cases hm : r.member with
    | inl => simp [row, hm, ReviewedRow.contributor] at rc
    | inr d =>
      have obs := members r hr d hm
      simp [row, hm, ReviewedRow.contributor] at rc
      subst c
      have evidence : ReviewClosureMembers.Evidence final.count (w.member r.version.id) := size ▸ obs.roles
      refine ⟨?_, obs.live, ?_, obs.published, ?_⟩
      · change (lookup "column" d.lifecycle == some (enumV 3)) = true
        simp [obs.inReview]
      · rw [ReviewClosureMembers.projected_query _ _ finalRoom]
        exact ReviewClosureMembers.member_ready complete evidence
      · change (lookup "rgen" d.publication == some (natV 1)) = true
        simp [obs.current]
  have goals : (rows.map (row final w)).map ReviewedRow.goal = rows.map SourceRow.goal := by
    simp [List.map_map, Function.comp_def, goal_row]
  have pagesMatch : pages.flatMap (fun page => page.members) =
      (rows.map (row final w)).map fun r => (r.version, r.goal) := by
    simpa [List.map_map, Function.comp_def, goal_row, version_row] using frozen
  obtain ⟨reserved, terminal⟩ := reviewed_roster_terminal_path sealed.state _ pages closed each
    (goals ▸ live) pagesMatch ordered
  have allRows : rows.all (rowOK w o (effectiveTarget w rs es) (NormalGroup.closed sealed.state)) = true := by
    apply List.all_eq_true.mpr
    intro r hr
    obtain ⟨rev, gen⟩ := versions r hr
    cases hm : r.member with
    | inl c => simp [rowOK, hm, withdrawn r hr c hm, rev, gen, version_facts, target, closed]; decide
    | inr d => simp [rowOK, hm, (members r hr d hm).included, rev, gen, version_facts, target, closed]; decide
  refine ⟨final, path, sealed.state, finish_seal final w (already ▸ ready), ?_, goals ▸ terminal⟩
  change reserve final sealed.state w o rs es rows = _
  simpa [reserve, guard, size, bounds, nonempty, representable, roster, allRows] using reserved

def audited := [``finish, ``stale_member, ``wrong_target, ``ReviewClosureMembers.member_ready, ``ReviewClosureMembers.projected_query,
  ``ReviewBatchClosure.closed_query, ``ReviewBatchClosure.close_remaining, ``ReviewBatchClosure.reach_closed_plan,
  ``ReviewBatchClosure.aggregate_iff, ``ReviewBatchClosure.damaged_history, ``ReviewBatchClosure.finish_seal]

end KanderFormal.Proofs.ReviewedDelivery
