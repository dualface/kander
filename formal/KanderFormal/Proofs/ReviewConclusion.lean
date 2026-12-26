import KanderFormal.Machines.ReviewConclusion
import KanderFormal.Obligations
import KanderFormal.Proofs.ReviewAdvanceEvidence
import KanderFormal.Proofs.PlanEvidence
import KanderFormal.Proofs.ReviewCopyProgress
import KanderFormal.Proofs.ReviewRun

namespace KanderFormal.Proofs.ReviewConclusion
open KanderFormal Machines.ReviewConclusion

def accepts (name : String) (facts : List Bool) := (run machine (fun _ => 0) (initial machine (fun _ => 0)) ⟨name, facts.map boolV⟩).2

theorem wellTyped : machine.wellTyped = true := by decide
theorem reachable_inv {p : Params} {s : State} (h : Reachable machine p s) : machine.StateConforms p s :=
  (SafetyCert.mk _ (initial_conforms wellTyped) (fun _ _ _ _ ok hs => step_preserves_conforms ok hs)).reachable h

def classify (status : Nat) (equal keep must tip mechanical : Bool) :=
  let p : Params := fun _ => 0
  step machine p (initial machine p) ⟨"classifyRecord", enumV status ::
    [equal, keep, must, tip, mechanical].map boolV⟩

theorem classify_spec (status : Fin 5) (equal keep must tip mechanical : Bool) :
    classify status.val equal keep must tip mechanical = some [("action", enumV
      (match status.val with
      | 1 | 2 => 1
      | 3 => 2
      | 4 => if equal && !keep then 3 else if !must then 4 else if !tip then 5
          else if mechanical then 6 else 7
      | _ => 0))] := by
  obtain ⟨s, h⟩ := status
  have choices : s = 0 ∨ s = 1 ∨ s = 2 ∨ s = 3 ∨ s = 4 := by omega
  rcases choices with rfl | rfl | rfl | rfl | rfl <;>
    cases equal <;> cases keep <;> cases must <;> cases tip <;> cases mechanical <;> decide +revert

theorem close_request (batch revision view author : Bool) :
    accepts "closeRequest" [batch, revision, view, author] = (batch && revision && view && author) := by
  cases batch <;> cases revision <;> cases view <;> cases author <;> decide

theorem pass_target (equal mechanical : Bool) :
    accepts "passTarget" [equal, mechanical] = (equal || mechanical) := by
  cases equal <;> cases mechanical <;> decide

section
open ReviewReworkProgress

private def statusIndex : RecordStatus → Fin 5
  | .confirmed => 1
  | .unverifiable => 2
  | .waived => 3
  | .fixed => 4
  | .rejected | .deferred | .withdrawn => 0

def latestAction (s : Ledger) (k : Pair) (reviewed : String) (must tip : Bool) : Option State := do
  let r ← latest s k
  classify (statusIndex r.status) (r.evidence.fixCommit == reviewed) false must tip (r.mechanical != "")

theorem unresolved_blocks_closure (s : Ledger) (assigned : List Pair) (k : Pair) (reviewed : String)
    (must : Pair → Bool) (tip : Bool) (member : k ∈ assigned) (seen : latest s k = some r)
    (pending : r.status = .confirmed ∨ r.status = .unverifiable) :
    (assigned.any fun p => decide (latestAction s p reviewed (must p) tip =
      some [("action", enumV 1)])) = true :=
  List.any_eq_true.mpr ⟨k, member, decide_eq_true (by
    simp only [latestAction, seen, bind, Option.bind]
    rw [classify_spec]
    rcases pending with h | h <;> simp [h, statusIndex])⟩

theorem settle_prior_records (w : Window) (runInfo : ReviewReworkProgress.Run) (s : Ledger)
    (available : ∀ k ∈ runInfo.assigned, fixed s k = false → Ready w k) :
    ∃ t, Commands w runInfo s t ∧ ∀ k ∈ runInfo.assigned, ∃ r, latest t k = some r ∧
      ∀ reviewed, latestAction t k reviewed (runInfo.gate k.finding) false =
        some [("action", enumV (if r.evidence.fixCommit == reviewed then 3 else
          if runInfo.gate k.finding then 5 else 4))] := by
  obtain ⟨t, steps, settled⟩ := all_assignments_can_finish w runInfo s available
  refine ⟨t, steps, fun k hk => ?_⟩
  have done := settled k hk
  cases h : latest t k with
  | none => simp [fixed, ReviewReworkProgress.settled, h] at done
  | some r =>
    have st : r.status = .fixed := by simpa [fixed, ReviewReworkProgress.settled, h, Record.fixed] using done
    refine ⟨r, rfl, fun reviewed => ?_⟩
    simp only [latestAction, h, bind, Option.bind]
    rw [classify_spec]
    cases e : r.evidence.fixCommit == reviewed <;> cases g : runInfo.gate k.finding <;> simp [st, statusIndex] <;> rfl

end

theorem role_candidate (supplied found role success basis : Bool) :
    accepts "roleCandidate" [supplied, found, role, success, basis] =
      (supplied && found && role && success && basis) := by
  cases supplied <;> cases found <;> cases role <;> cases success <;> cases basis <;> decide

theorem tip (referenced : Bool) : accepts "tip" [referenced] = !referenced := by cases referenced <;> decide

theorem replacement (found onChain success : Bool) :
    accepts "replacement" [found, onChain, success] = (found && onChain && success) := by
  cases found <;> cases onChain <;> cases success <;> decide

theorem supersede (twin retired commit reviewer decision root previousDecision : Bool) :
    accepts "supersede" [twin, retired, commit, reviewer, decision, root, previousDecision] =
      (twin || retired && commit && reviewer || decision && (root || previousDecision)) := by
  cases twin <;> cases retired <;> cases commit <;> cases reviewer <;> cases decision <;> cases root <;>
    cases previousDecision <;> decide

structure Node where
  id : String
  previous : String
  commit : String
  reviewed : String
  batch : String
  role : String
  reviewer : String
  base : String
  success : Bool
  taskIDs : List String
  deriving DecidableEq

def referenced (nodes : List Node) (id : String) :=
  nodes.any fun n => n.previous != "" && n.previous == id

def candidate (nodes : List Node) (id role basis passedAt : String) : Bool :=
  let row := nodes.find? (fun n => n.id == id)
  accepts "roleCandidate" [true, row.isSome, row.any (fun n => n.role == role),
    row.any Node.success, ReviewAdvanceEvidence.nonblank basis] &&
    ReviewAdvanceEvidence.validCommit passedAt && accepts "tip" [referenced nodes id]

inductive Chain : List Node → Prop
  | root (r : Node) (named : r.id ≠ "") (initial : r.previous = "" ∧ r.reviewed = "") : Chain [r]
  | extend (n r : Node) (tail : List Node) (older : Chain (r :: tail)) (named : n.id ≠ "")
      (fresh : ∀ old ∈ r :: tail, old.id ≠ n.id)
      (link : n.previous = r.id ∧ n.reviewed = r.commit)
      (binding : n.batch = r.batch ∧ n.role = r.role ∧ n.reviewer = r.reviewer ∧ n.base = r.base) :
      Chain (n :: r :: tail)

private theorem references_member {id : String} (h : Chain nodes) (seen : referenced nodes id = true) :
    ∃ n ∈ nodes, n.id = id := by
  induction h with
  | root _ _ initial => simp [referenced, initial.1] at seen
  | extend _ r tail _ _ _ link _ ih =>
    change ((_ && _) || referenced (r :: tail) id) = true at seen
    rcases Bool.or_eq_true _ _ |>.mp seen with here | later
    · exact ⟨r, by simp, by simpa [link.1] using (Bool.and_eq_true _ _ |>.mp here).2⟩
    · obtain ⟨old, member, found⟩ := ih later
      exact ⟨old, List.mem_cons_of_mem _ member, found⟩

theorem tip_unreferenced {r : Node} {rs : List Node} (h : Chain (r :: rs)) :
    referenced (r :: rs) r.id = false := by
  cases h with
  | root _ _ init => simp [referenced, init.1]
  | extend _ p tail older _ fresh link _ =>
    have rest : referenced (p :: tail) r.id = false := Bool.eq_false_iff.mpr fun seen =>
      let ⟨old, member, eq⟩ := references_member older seen
      fresh old member eq
    change ((_ && _) || referenced (p :: tail) r.id) = false
    simp [link.1, fresh p (by simp), rest]

private theorem named_tip {r : Node} (h : Chain (r :: rs)) : r.id ≠ "" := by
  cases h <;> assumption

theorem older_is_referenced {r : Node} (h : Chain (r :: rs)) (old : Node) (historical : old ∈ rs) :
    referenced (r :: rs) old.id = true := by
  generalize eq : r :: rs = nodes at h
  induction h generalizing r rs with
  | root _ _ _ => simp_all
  | extend _ p tail prior _ _ link _ ih =>
    cases eq
    rcases List.mem_cons.mp historical with rfl | later
    · simp [referenced, link.1, named_tip prior]
    · change ((_ && _) || referenced (p :: tail) old.id) = true
      simp [ih later rfl]

theorem tip_can_be_selected (h : Chain (r :: rs)) (ok : r.success = true)
    (basis : ReviewAdvanceEvidence.nonblank reason = true)
    (sha : ReviewAdvanceEvidence.validCommit passedAt = true) :
    candidate (r :: rs) r.id r.role reason passedAt = true := by
  simp [candidate, role_candidate, tip, tip_unreferenced h, ok, basis, sha]

theorem old_conclusion_refused (h : Chain (r :: rs)) (historical : old ∈ rs) :
    candidate (r :: rs) old.id role reason passedAt = false := by
  simp [candidate, tip, older_is_referenced h _ historical]

def predecessor (n : Node) (nodes : List Node) :=
  let prev := nodes.find? (fun r => r.id == n.previous)
  PlanEvidence.accepts "previousPair" [decide (n.previous ≠ ""), decide (n.reviewed ≠ "")] &&
    PlanEvidence.accepts "previousRun" [prev.isSome, prev.any (fun p => p.batch == n.batch),
      prev.any (fun p => p.role == n.role), prev.any (fun p => p.reviewer == n.reviewer),
      prev.any (fun p => p.base == n.base), prev.any (fun p => p.commit == n.reviewed)]

def runMembers (named batch : List String) (excluded : String → Bool) :=
  named.all batch.contains && batch.all fun id => named.contains id || excluded id

def executeFollowup (n : Node) (nodes : List Node) (head : String) (batch : List String)
    (excluded : String → Bool) (complete intact context : Bool) :=
  if predecessor n nodes && n.success && (n.commit == head) && runMembers n.taskIDs batch excluded &&
      complete && intact && context then
    ReviewRun.runSeq (fun _ => 0) (initial ReviewRun.M (fun _ => 0))
      [ReviewRun.prepared, ReviewRun.launching, ReviewRun.running, ReviewRun.finalizing 2 1 true false]
  else none

def finalized : ReviewRun.Rn :=
  ⟨6, 2, 1, true, false, false, false, true, false, false, false⟩

theorem publish_successor (n r : Node) (rs : List Node) (history : Chain (r :: rs))
    (named : n.id ≠ "") (fresh : ∀ old ∈ r :: rs, old.id ≠ n.id)
    (link : n.previous = r.id ∧ n.reviewed = r.commit) (commit : r.commit ≠ "")
    (binding : n.batch = r.batch ∧ n.role = r.role ∧ n.reviewer = r.reviewer ∧ n.base = r.base)
    (head : String) (batch : List String) (excluded : String → Bool)
    (current : n.commit = head) (processed : n.success = true)
    (roster : runMembers n.taskIDs batch excluded = true)
    (unique : n.taskIDs.Nodup) (nonempty : n.taskIDs ≠ [])
    (copies : ReviewCopyProgress.Table) (oldNonempty : r.taskIDs ≠ [])
    (settled : ∀ id ∈ r.taskIDs, ReviewAdvanceRounds.completeCopy (ReviewRun.enc (copies id)) = true)
    (obs : String → ReviewCopyProgress.Observation)
    (ready : ∀ id ∈ n.taskIDs, ReviewCopyProgress.Ready finalized (obs id)) :
    executeFollowup n (r :: rs) head batch excluded
        (!r.taskIDs.isEmpty && r.taskIDs.all fun id => ReviewAdvanceRounds.completeCopy (ReviewRun.enc (copies id)))
        true true = some (ReviewRun.enc finalized) ∧
      Chain (n :: r :: rs) ∧
      ∃ t, ReviewCopyProgress.Visits obs (fun _ => finalized) n.taskIDs t ∧
        (!n.taskIDs.isEmpty && n.taskIDs.all fun id => ReviewAdvanceRounds.completeCopy (ReviewRun.enc (t id))) = true := by
  have bound : predecessor n (r :: rs) = true := by
    simp [predecessor, PlanEvidence.previous_pair, PlanEvidence.previous_run, link.1, link.2,
      named_tip history, commit, binding.1, binding.2.1, binding.2.2.1, binding.2.2.2]
  obtain ⟨t, path, all, _⟩ := ReviewCopyProgress.finish_publication obs n.taskIDs (fun _ => finalized) unique ready
  refine ⟨?_, .extend n r rs history named fresh link binding, t, path, by simp [nonempty, List.all_eq_true.mpr all]⟩
  simp only [executeFollowup, bound, processed, current, beq_self_eq_true, roster, List.all_eq_true.mpr settled]
  simp [oldNonempty]
  decide

theorem unpublished_parent_refused (n : Node) (nodes : List Node) (intact context : Bool) :
    executeFollowup n nodes head batch excluded false intact context = none := by simp [executeFollowup]

def audited := [``close_request, ``unresolved_blocks_closure, ``settle_prior_records, ``classify_spec, ``pass_target,
  ``publish_successor, ``unpublished_parent_refused, ``wellTyped, ``reachable_inv, ``role_candidate, ``replacement,
  ``supersede, ``tip_unreferenced, ``older_is_referenced, ``tip_can_be_selected, ``old_conclusion_refused]
end KanderFormal.Proofs.ReviewConclusion
