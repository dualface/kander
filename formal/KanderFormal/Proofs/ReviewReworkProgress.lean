import KanderFormal.Proofs.ReviewDispositionStep
import KanderFormal.Proofs.ReviewAdvanceEvidence

/-! Completion of the fixed dispositions of an open, assigned review run.
Record IDs stand for distinct serializable identifiers. The ledger is read
newest first so that a lookup returns the same predecessor as the board's
oldest-first scan. A window supplies observations from current holders and
their actual fix evidence. Revising a task changes the revision used by its
next command even when the other finding belongs to the same task. -/
namespace KanderFormal.Proofs.ReviewReworkProgress
open KanderFormal
open ReviewDisposition

structure Pair where
  finding : Nat
  task : Nat
  deriving DecidableEq

structure Holder where
  owner : Nat
  execution : Nat
  generation : Nat
  deriving DecidableEq

structure Evidence where
  fixCommit : String
  verification : String
  basis : String

structure Run where
  id : Nat
  batch : Nat
  reportHash : Nat
  original : Nat → Nat
  assigned : List Pair
  gate : Nat → Bool
  security : Bool

structure Window where
  holder : Nat → Holder
  working : Nat → Bool
  fullLease : Nat → Bool
  fix : Pair → Evidence

inductive RecordStatus where
  | confirmed | fixed | rejected | unverifiable | waived | deferred | withdrawn
  deriving DecidableEq

structure Record where
  id : Nat
  previous : Option Nat
  pair : Pair
  run : Nat
  batch : Nat
  reportHash : Nat
  original : Nat
  holder : Holder
  revision : Nat
  status : RecordStatus
  mechanical : String
  evidence : Evidence

def Record.fixed (r : Record) := decide (r.status = .fixed)

structure Ledger where
  records : List Record
  revision : Nat → Nat

def latest (s : Ledger) (k : Pair) := s.records.find? fun r => r.pair == k
def lastID (s : Ledger) (k : Pair) := (latest s k).map Record.id
/-- A target advance needs a record for every assigned pair. A run requiring
actual fixes uses the stricter fixed-status query. -/
def settled (needsFix : Bool) (s : Ledger) (k : Pair) :=
  (latest s k).any fun r => !needsFix || r.fixed

def fixed := settled true

private def fresh : List Record → Nat
  | [] => 1
  | r :: rs => max (r.id+1) (fresh rs)

private theorem below_fresh (h : r ∈ rs) : r.id < fresh rs := by
  induction rs with
  | nil => contradiction
  | cons a as ih =>
    rcases List.mem_cons.mp h with rfl | ht
    · exact Nat.lt_of_lt_of_le (Nat.lt_succ_self _) (Nat.le_max_left _ _)
    · exact Nat.lt_of_lt_of_le (ih ht) (Nat.le_max_right _ _)

def makeFix (w : Window) (run : Run) (s : Ledger) (k : Pair) : Record :=
  ⟨fresh s.records, lastID s k, k, run.id, run.batch, run.reportHash, run.original k.finding,
    w.holder k.task, s.revision k.task, .fixed, "", w.fix k⟩

def latestRef (last previous : Option Nat) : Nat :=
  match previous with
  | none => 0
  | some _ => if previous = last then 1 else 2

def evidenceOK (e : Evidence) : Bool :=
  ReviewAdvanceEvidence.validCommit e.fixCommit && ReviewAdvanceEvidence.nonblank e.verification

/-- Fresh author submissions only. A same-ID replay adds no record and is not
needed by this continuation. A stored ID cannot introduce a new record. -/
def submit (w : Window) (run : Run) (s : Ledger) (r : Record) :=
  let k := r.pair
  let chain := (lastID s k).isSome
  let dup := if s.records.any (fun old => old.id == r.id) then 2 else 0
  let ref := latestRef (lastID s k) r.previous
  let holder := w.holder k.task
  step M (fun _ => 0) (enc ⟨decide (k ∈ run.assigned), chain, false⟩)
    ⟨"submit", [enumV 1, enumV dup, enumV ref, boolV (run.gate k.finding), boolV run.security,
      boolV (w.working k.task && decide (r.revision = s.revision k.task)),
      boolV (decide (r.holder.execution = holder.execution ∧ r.holder.generation = holder.generation)),
      boolV (w.fullLease k.task), boolV (decide (r.holder.owner = holder.owner)),
      boolV true, boolV true, boolV r.fixed, boolV true, boolV (ReviewAdvanceEvidence.nonblank r.evidence.basis),
      boolV (decide (r.run = run.id ∧ r.batch = run.batch ∧ r.reportHash = run.reportHash ∧
        r.original = run.original k.finding)), boolV (evidenceOK r.evidence), boolV true]⟩

def write (s : Ledger) (r : Record) : Ledger :=
  ⟨r :: s.records, fun task => if task = r.pair.task then s.revision task + 1 else s.revision task⟩

def Ready (w : Window) (k : Pair) : Prop :=
  w.working k.task = true ∧ w.fullLease k.task = true ∧ evidenceOK (w.fix k) = true ∧
    ReviewAdvanceEvidence.nonblank (w.fix k).basis = true

theorem submit_fresh {run : Run} {s : Ledger} (member : k ∈ run.assigned) (ready : Ready w k) :
    submit w run s (makeFix w run s k) = some (enc ⟨true, true, false⟩) := by
  obtain ⟨working, full, evidence, basis⟩ := ready
  have unique : s.records.any (fun old => old.id == fresh s.records) = false := by
    apply Bool.eq_false_iff.mpr
    intro h
    obtain ⟨a, ha, eq⟩ := List.any_eq_true.mp h
    exact (Nat.ne_of_lt (below_fresh ha)) (by simpa using eq)
  unfold submit
  simp only [makeFix, Record.fixed, unique, Bool.false_eq_true, ite_false, step_submit]
  cases h : lastID s k <;> cases hg : run.gate k.finding <;>
    simp [latestRef, member, working, full, evidence, basis, StatusOk, ChainOk]

inductive Commands (w : Window) (run : Run) : Ledger → Ledger → Prop
  | stop (s) : Commands w run s s
  | submitFix (r : Record) :
      submit w run s r = some (enc ⟨true, true, false⟩) →
      Commands w run (write s r) t → Commands w run s t

private theorem after_write (needsFix : Bool) (s : Ledger) (r : Record) (k : Pair) :
    settled needsFix (write s r) k = if r.pair = k then (!needsFix || r.fixed) else settled needsFix s k := by
  by_cases h : r.pair = k <;> simp [settled, latest, write, h]

/-- Visit assigned pairs in any order, including repetitions and pairs already
fixed. Each new record extends its own original chain. Earlier fixed pairs
survive, including pairs omitted from the schedule. Only unfinished pairs
require an available holder and verifiable fix. -/
theorem finish_schedule (needsFix : Bool) (w : Window) (run : Run) (s : Ledger) (order : List Pair)
    (available : ∀ k ∈ order, settled needsFix s k = false → k ∈ run.assigned ∧ Ready w k) :
    ∃ t, Commands w run s t ∧ (∀ k ∈ order, settled needsFix t k = true) ∧
      (∀ k, settled needsFix s k = true → settled needsFix t k = true) ∧
      (∀ task, t.revision task ≤ s.revision task + order.length) := by
  induction order generalizing s with
  | nil => exact ⟨s, .stop s, by simp, fun _ h => h, by simp⟩
  | cons k ks ih =>
    by_cases done : settled needsFix s k = true
    · obtain ⟨t, steps, rest, keep, bound⟩ := ih s (fun j hj => available j (List.mem_cons_of_mem _ hj))
      exact ⟨t, steps, fun j hj => (List.mem_cons.mp hj).elim (fun e => e ▸ keep k done) (rest j), keep,
        fun task => Nat.le_trans (bound task) (by simp)⟩
    · have pending := Bool.eq_false_iff.mpr done
      obtain ⟨assigned, ready⟩ := available k (by simp) pending
      let r := makeFix w run s k
      have updated (j : Pair) : settled needsFix (write s r) j = if k = j then true else settled needsFix s j := by
        simpa [r, makeFix, Record.fixed] using after_write needsFix s r j
      have preserves (j : Pair) (h : settled needsFix s j = true) : settled needsFix (write s r) j = true := by simp [updated, h]
      obtain ⟨t, steps, rest, keep, bound⟩ := ih (write s r) (by
        intro j hj still
        apply available j (List.mem_cons_of_mem _ hj)
        cases prev : settled needsFix s j
        · rfl
        · simp [preserves j prev] at still)
      refine ⟨t, .submitFix r (submit_fresh assigned ready) steps, ?_, fun j h => keep j (preserves j h), ?_⟩
      · intro j hj
        rcases List.mem_cons.mp hj with rfl | h
        · exact keep j (by simp [updated])
        · exact rest j h
      · intro task
        apply Nat.le_trans (bound task)
        simp [write, r, makeFix]
        split <;> omega

theorem all_assignments_can_finish (w : Window) (run : Run) (s : Ledger)
    (available : ∀ k ∈ run.assigned, fixed s k = false → Ready w k) :
    ∃ t, Commands w run s t ∧ ∀ k ∈ run.assigned, fixed t k = true := by
  obtain ⟨t, path, all, _⟩ := finish_schedule true w run s run.assigned (fun k hk h => ⟨hk, available k hk h⟩)
  exact ⟨t, path, all⟩

theorem original_records_survive (h : Commands w runInfo s t) :
    ∃ added, t.records = added ++ s.records := by
  induction h with
  | stop => exact ⟨[], rfl⟩
  | submitFix r _ _ ih =>
    obtain ⟨added, eq⟩ := ih
    exact ⟨added ++ [r], by simpa [List.append_assoc, write] using eq⟩

theorem stale_claim_refused (w : Window) (run : Run) (s : Ledger) (r : Record)
    (stale : r.holder.generation ≠ (w.holder r.pair.task).generation) :
    submit w run s r = none := by simp [submit, step_submit, stale]

theorem stale_revision_refused (w : Window) (run : Run) (s : Ledger) (r : Record)
    (stale : r.revision ≠ s.revision r.pair.task) :
    submit w run s r = none := by simp [submit, step_submit, stale]

theorem foreign_batch_refused (w : Window) (run : Run) (s : Ledger) (r : Record)
    (foreign : r.batch ≠ run.batch) :
    submit w run s r = none := by simp [submit, step_submit, foreign]

def dispositionsPresent (s : Ledger) (run : Run) := run.assigned.all (settled false s)

theorem missing_pair_blocks (run : Run) (s : Ledger) (member : k ∈ run.assigned)
    (missing : latest s k = none) : dispositionsPresent s run = false := by
  apply Bool.eq_false_iff.mpr
  intro h
  have recorded := List.all_eq_true.mp h k member
  simp [settled, missing] at recorded

/-- Historical dispositions of any status already meet the author-record
condition of advance. Only a missing record needs a current holder. -/
theorem finish_author_records (w : Window) (run : Run) (s : Ledger)
    (available : ∀ k ∈ run.assigned, latest s k = none → Ready w k) :
    ∃ t, Commands w run s t ∧ dispositionsPresent t run = true ∧
      (∃ added, t.records = added ++ s.records) ∧
      (∀ task, t.revision task ≤ s.revision task + run.assigned.length) := by
  obtain ⟨t, path, all, _, bound⟩ := finish_schedule false w run s run.assigned (by
    intro k hk pending
    refine ⟨hk, available k hk ?_⟩
    cases h : latest s k with
    | none => rfl
    | some r => simp [settled, h] at pending)
  exact ⟨t, path, List.all_eq_true.mpr all, original_records_survive path, bound⟩

end KanderFormal.Proofs.ReviewReworkProgress
