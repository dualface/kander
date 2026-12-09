import KanderFormal.Proofs.ReviewBatchDispositions
import KanderFormal.Machines.ReviewRun

/-! Repeated corrections of the last open business batch. Each round observes
the additional published runs, supplies its own holder/evidence window, writes
any missing dispositions and advances the batch against its actual head and
revision. Publication and the later role conclusion are separate operations. -/
namespace KanderFormal.Proofs.ReviewAdvanceRounds
open KanderFormal ReviewReworkProgress ReviewBatchDispositions ReviewAdvanceEvidence

structure Batch where
  plan : Plan
  board : Board
  runs : List Run
  head : String
  revision : Nat
  planRevision : Nat
  planTarget : String
  changes : List Change

structure Correction where
  published : List Run
  change : Change
  window : Run → Window
  taskIDs : Nat → List String
  memberCopy : Nat → String → State
  interveningWrites : Nat → Nat
  planCopies : List Nat

/-- Committed card transactions since the previous advance, including the
publication of a newly observed run or a change of execution. -/
def observedBoard (b : Board) (c : Correction) : Board :=
  {b with revision := fun task => b.revision task + c.interveningWrites task}

def copyWrites (c : Correction) (task : Nat) := if task ∈ c.planCopies then 1 else 0

/-- A target sync writes one plan copy per eligible task under one transaction. -/
def syncedBoard (board : Board) (c : Correction) : Board :=
  {board with revision := fun task => board.revision task + copyWrites c task}

def writeBudget (task : Nat) (prior : List Run) : List Correction → Nat
  | [] => 0
  | c :: cs =>
    c.interveningWrites task + assignmentCount (c.published ++ prior) +
      copyWrites c task + writeBudget task (c.published ++ prior) cs

def completeCopy (s : State) : Bool :=
  let m := Machines.ReviewRun.reviewRunMachine
  ((m.queries.find? (fun q => q.name == "complete")).bind (evalQuery m (fun _ => 0) s)) == some (boolV true)

def Correction.complete (c : Correction) (r : Run) : Bool :=
  let ids := c.taskIDs r.id
  !ids.isEmpty && ids.all fun id => completeCopy (c.memberCopy r.id id)

def Correction.settled (c : Correction) (prior : List Run) : Bool :=
  (c.published ++ prior).all c.complete

theorem missing_copy_blocks (id : String) (c : Correction) (r : Run) (prior : List Run)
    (known : r ∈ c.published ++ prior) (listed : id ∈ c.taskIDs r.id)
    (missing : completeCopy (c.memberCopy r.id id) = false) : c.settled prior = false := by
  apply Bool.eq_false_iff.mpr
  intro passed
  have allCopies := List.all_eq_true.mp passed r known
  simp only [Correction.complete, Bool.and_eq_true] at allCopies
  simpa [missing] using List.all_eq_true.mp allCopies.2 id listed

def Correction.request (c : Correction) (b : Batch) (members : List String) : Attempt :=
  ⟨b.revision, b.revision, b.head, c.change.previous, c.change.target, c.change.reason,
    c.change.deliveries, c.change.foreignCommits, members, c.settled b.runs⟩

def nextBatch (b : Batch) (c : Correction) (slot : Nat) (board : Board) : Batch :=
  ⟨{b.plan with touched := b.plan.touched.set slot true}, syncedBoard board c, c.published ++ b.runs,
    c.change.target, b.revision + 1, b.planRevision + 1, c.change.target, c.change :: b.changes⟩

/-- Replayable board operations. The numeric guard bounds the model to
representable revision increments; exhaustion has no progress hypothesis. -/
inductive Steps (members : List String) (slot : Nat) : Batch → List Correction → Batch → Prop
  | stop (b) : Steps members slot b [] b
  | advanceRound {b c cs t final} :
      revisionWritable b.revision = true → revisionWritable b.planRevision = true →
      b.planTarget = c.change.previous →
      CheckedActions c.window (c.published ++ b.runs) (observedBoard b.board c) t →
      (∀ task ∈ c.planCopies, revisionWritable (t.revision task) = true) →
      advance b.plan slot (c.request b members)
        ((c.published ++ b.runs).all fun r => dispositionsPresent (ledger t r.id) r) =
        some ({b.plan with touched := b.plan.touched.set slot true}.state) →
      Steps members slot (nextBatch b c slot t) cs final →
      Steps members slot b (c :: cs) final

/-- External inputs for the next corrections, independent of future board
states. The caller supplies available authors for newly observed assignments.
Already-settled historical runs require no available author. -/
def Available (members : List String) (head : String) (prior : List Run) : List Correction → Prop
  | [] => True
  | c :: cs =>
    c.change.previous = head ∧ c.change.target ≠ head ∧ validCommit c.change.target = true ∧
    nonblank c.change.reason = true ∧ attributed members c.change = true ∧ c.settled prior = true ∧
    (∀ r ∈ c.published, ∀ k ∈ r.assigned, Ready (c.window r) k) ∧
    Available members c.change.target (c.published ++ prior) cs

def Historical (b : Batch) (cs : List Correction) : Prop :=
  match cs with
  | [] => True
  | c :: _ => ∀ r ∈ b.runs, ∀ k ∈ r.assigned,
      latest (ledger b.board r.id) k = none → Ready (c.window r) k

theorem finish_rounds (members : List String) (slot : Nat) (cs : List Correction) (b : Batch)
    (last : slot + 1 = b.plan.count) (limit : b.plan.count ≤ b.plan.closed.length)
    (sizes : b.plan.touched.length = b.plan.closed.length) (unclosed : b.plan.closed[slot]? = some false)
    (room : b.revision + cs.length < 2^64) (planRoom : b.planRevision + cs.length < 2^64)
    (cardRoom : ∀ task, b.board.revision task + writeBudget task b.runs cs < 2^64)
    (aligned : b.planTarget = b.head) (available : Available members b.head b.runs cs)
    (priorAuthors : Historical b cs) (readback : readTargets members b.head b.changes = some targets) :
    ∃ final, Steps members slot b cs final ∧ final.revision = b.revision + cs.length ∧
      final.planRevision = b.planRevision + cs.length ∧ final.planTarget = final.head ∧
      readTargets members final.head final.changes = some (targets ++ cs.map (fun c => c.change.target)) ∧
      (∀ id, ∃ added, final.board.records id = added ++ b.board.records id) := by
  induction cs generalizing b targets with
  | nil => exact ⟨b, .stop _, by simp, by simp, aligned, by simpa using readback, fun _ => ⟨[], rfl⟩⟩
  | cons c cs ih =>
    obtain ⟨previous, different, valid, reason, attributed, settledRounds, authors, remaining⟩ := available
    have w : ∀ r ∈ c.published ++ b.runs, ∀ k ∈ r.assigned,
        latest (ledger (observedBoard b.board c) r.id) k = none → Ready (c.window r) k := by
      intro r hr k hk absent
      rcases List.mem_append.mp hr with h | h
      · exact authors r h k hk
      · exact priorAuthors r h k hk absent
    obtain ⟨t, writes, accepted, covered, preserved, cost⟩ := finish_and_advance c.window _ (observedBoard b.board c) w b.plan slot
      last limit (c.request b members) rfl previous (by simpa [Correction.request, previous] using different) valid reason attributed
      settledRounds sizes unclosed
    let next := nextBatch b c slot t
    have capacity (task) :
        t.revision task + copyWrites c task + writeBudget task (c.published ++ b.runs) cs < 2^64 := by
      have hi := cost task
      have budget := cardRoom task
      simp only [writeBudget, observedBoard] at budget hi
      omega
    have checked := (check_action_revisions writes (fun task => by have := capacity task; omega)).1
    have copyRoom (task) (member : task ∈ c.planCopies) : revisionWritable (t.revision task) = true := by
      have bound := capacity task
      simp [copyWrites, member] at bound
      rw [revision_writable _ (by omega)]
      exact decide_eq_true (by omega)
    have hist : Historical next cs := by
      cases cs with
      | nil => trivial
      | cons j js =>
        intro r hr k hk absent
        have present := List.all_eq_true.mp (covered r hr) k hk
        change latest (ledger t r.id) k = none at absent
        simp [settled, absent] at present
    have read := append_readback members c.change reason attributed (previous.symm ▸ readback)
    simp only [List.length_cons] at room planRoom
    obtain ⟨final, rest, rev, pr, target, obs, extensions⟩ := ih next last limit (by simpa [next, nextBatch] using sizes)
      unclosed (by dsimp [next, nextBatch]; omega) (by dsimp [next, nextBatch]; omega) capacity rfl remaining hist read
    refine ⟨final, .advanceRound (by rw [revision_writable _ (by omega)]; exact decide_eq_true (by omega))
      (by rw [revision_writable _ (by omega)]; exact decide_eq_true (by omega))
      (aligned.trans previous.symm) checked copyRoom accepted rest, ?_, ?_, target, ?_, ?_⟩
    · simp [next, nextBatch, Nat.add_comm, Nat.add_left_comm] at rev ⊢
      exact rev
    · simpa [next, nextBatch, Nat.add_comm, Nat.add_left_comm] using pr
    · simpa [List.append_assoc] using obs
    · intro id
      obtain ⟨xs, first⟩ := preserved id
      obtain ⟨ys, more⟩ := extensions id
      exact ⟨ys ++ xs, by simpa [next, nextBatch, syncedBoard, first, observedBoard, List.append_assoc] using more⟩

def audited := [``ReviewBatchDispositions.check_action_revisions, ``ReviewAdvanceEvidence.revision_writable,
  ``missing_copy_blocks, ``finish_rounds, ``ReviewAdvanceEvidence.append_readback,
  ``ReviewAdvanceEvidence.wrong_head_refused, ``ReviewAdvanceEvidence.unicode_blank_refused]

end KanderFormal.Proofs.ReviewAdvanceRounds
