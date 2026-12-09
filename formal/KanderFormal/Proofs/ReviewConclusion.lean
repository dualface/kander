import KanderFormal.Machines.ReviewConclusion
import KanderFormal.Obligations
import KanderFormal.Proofs.ReviewAdvanceEvidence
import KanderFormal.Proofs.PlanEvidence
import KanderFormal.Proofs.ReviewCopyProgress
import KanderFormal.Proofs.ReviewRun

namespace KanderFormal.Proofs.ReviewConclusion
open KanderFormal Machines.ReviewConclusion

def accepts (name : String) (facts : List Bool) := (run machine (fun _ => 0) [] ⟨name, facts.map boolV⟩).2

theorem wellTyped : machine.wellTyped = true := by decide
theorem reachable_inv {p : Params} {s : State} (h : Reachable machine p s) : machine.StateConforms p s :=
  (SafetyCert.mk _ (initial_conforms wellTyped)
    (fun _ _ _ _ ok hs => step_preserves_conforms ok hs)).reachable h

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

/-- A linear history of distinct recorded runs, most recent first. The
prepare checks bind each follow-up to its named parent and reviewed commit. -/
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
  | root r _ initial => simp [referenced, initial.1] at seen
  | extend n r tail _ _ _ link _ ih =>
    change ((_ && _) || referenced (r :: tail) id) = true at seen
    simp only [Bool.or_eq_true, Bool.and_eq_true] at seen
    rcases seen with here | later
    · exact ⟨r, by simp, by simpa [link.1] using here.2⟩
    · obtain ⟨old, member, found⟩ := ih later
      exact ⟨old, List.mem_cons_of_mem _ member, found⟩

theorem tip_unreferenced {r : Node} {rs : List Node} (h : Chain (r :: rs)) :
    referenced (r :: rs) r.id = false := by
  suffices all : ∀ {ns : List Node} (_ : Chain ns) (x : Node) (xs : List Node), ns = x :: xs →
      referenced ns x.id = false from all h r rs rfl
  intro ns hist
  induction hist with
  | root n _ init =>
    intro x xs eq; cases eq; simp [referenced, init.1]
  | extend n r tail older _ fresh link binding ih =>
    intro x xs eq
    cases eq
    have ne := fresh r (by simp)
    have rest : referenced (r :: tail) n.id = false := by
      apply Bool.eq_false_iff.mpr
      intro seen
      obtain ⟨old, member, eq⟩ := references_member older seen
      exact fresh old member eq
    change ((_ && _) || referenced (r :: tail) n.id) = false
    simp [link.1, ne, rest]

private theorem named_tip {r : Node} (h : Chain (r :: rs)) : r.id ≠ "" := by
  cases h <;> assumption

theorem older_is_referenced {r : Node} (h : Chain (r :: rs)) (old : Node) (historical : old ∈ rs) :
    referenced (r :: rs) old.id = true := by
  generalize eq : r :: rs = nodes at h
  induction h generalizing r rs with
  | root old _ _ => simp_all
  | extend n p tail prior named fresh link binding ih =>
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

/-- The preparation transaction looks up the exact named predecessor before
checking its batch, reviewer, role, base and reviewed commit. -/
def predecessor (n : Node) (nodes : List Node) :=
  let prev := nodes.find? (fun r => r.id == n.previous)
  PlanEvidence.accepts "previousPair" [decide (n.previous ≠ ""), decide (n.reviewed ≠ "")] &&
    PlanEvidence.accepts "previousRun" [prev.isSome, prev.any (fun p => p.batch == n.batch),
      prev.any (fun p => p.role == n.role), prev.any (fun p => p.reviewer == n.reviewer),
      prev.any (fun p => p.base == n.base), prev.any (fun p => p.commit == n.reviewed)]

/-- The normal external reviewer execution, conditional on an intact,
published predecessor and matching current context. A successful process
can still return findings that require further work. -/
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

/-- From a completed parent review, construct its authorized successor,
execute the reviewer and publish to every member. The member observations
concern the actual supplied originals and group/eligibility evidence. -/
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
  refine ⟨?_, .extend n r rs history named fresh link binding, ?_⟩
  · simp only [executeFollowup, bound, processed, current, beq_self_eq_true, roster, List.all_eq_true.mpr settled]
    simp [oldNonempty]
    decide
  · obtain ⟨t, path, all, _⟩ := ReviewCopyProgress.finish_publication obs n.taskIDs (fun _ => finalized) unique ready
    exact ⟨t, path, by simp [nonempty, List.all_eq_true.mpr all]⟩

theorem unpublished_parent_refused (n : Node) (nodes : List Node) (intact context : Bool) :
    executeFollowup n nodes head batch excluded false intact context = none := by simp [executeFollowup]

def audited := [``publish_successor, ``unpublished_parent_refused, ``wellTyped, ``reachable_inv, ``role_candidate, ``replacement, ``supersede,
  ``tip_unreferenced, ``older_is_referenced, ``tip_can_be_selected, ``old_conclusion_refused]
end KanderFormal.Proofs.ReviewConclusion
