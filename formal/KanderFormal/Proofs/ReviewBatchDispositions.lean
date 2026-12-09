import KanderFormal.Proofs.ReviewReworkProgress
import KanderFormal.Proofs.ReviewPlan
import KanderFormal.Proofs.PlanEvidence

/-! One batch can contain a finite history of successful runs with shared
member tasks. Each run owns its disposition ledger. The task revision used
by a submission belongs to the task across all these ledgers. -/
namespace KanderFormal.Proofs.ReviewBatchDispositions
open KanderFormal ReviewReworkProgress

structure Board where
  records : Nat → List Record
  revision : Nat → Nat

def ledger (b : Board) (id : Nat) : Ledger := ⟨b.records id, b.revision⟩

def store (b : Board) (id : Nat) (l : Ledger) : Board :=
  ⟨fun key => if key = id then l.records else b.records key, l.revision⟩

inductive Actions (w : Run → Window) (runs : List Run) : Board → Board → Prop
  | stop (b) : Actions w runs b b
  | submitFix (r : Run) (member : r ∈ runs) (original : Record)
      (accepted : submit (w r) r (ledger b r.id) original =
        some (ReviewDisposition.enc ⟨true, true, false⟩))
      (next : Actions w runs (store b r.id (write (ledger b r.id) original)) t) : Actions w runs b t

private theorem same_ledger (b : Board) (id : Nat) (l : Ledger) :
    ledger (store b id l) id = l := by cases l; simp [ledger, store]

private theorem store_again (b : Board) (id : Nat) (l l' : Ledger) :
    store (store b id l) id l' = store b id l' := by
  simp [store]; funext k; split <;> simp_all

private theorem store_initial (b : Board) (id : Nat) : store b id (ledger b id) = b := by
  cases b with
  | mk rs rev =>
    simp [store, ledger]
    funext k; split <;> simp_all

private theorem lift_commands {w : Run → Window} {run : Run} (hr : run ∈ runs)
    (h : Commands (w run) run s t) (b : Board) (current : ledger b run.id = s) :
    Actions w runs b (store b run.id t) := by
  induction h generalizing b with
  | stop s => rw [← current, store_initial]; exact .stop b
  | submitFix r accepted _ ih =>
    subst_vars
    apply Actions.submitFix run hr r accepted
    simpa [store_again] using ih (store b run.id (write (ledger b run.id) r)) (same_ledger ..)

private theorem append_actions (left : Actions w rs a b) (right : Actions w rs b c) :
    Actions w rs a c := by
  induction left with
  | stop => exact right
  | submitFix r hr record ok _ ih => exact .submitFix r hr record ok (ih right)

private theorem present_accumulates (l : Ledger) (later : List Record) (r : Run)
    (h : dispositionsPresent l r = true) (revision : Nat → Nat) :
    dispositionsPresent ⟨later ++ l.records, revision⟩ r = true := by
  apply List.all_eq_true.mpr
  intro k hk
  have prev := List.all_eq_true.mp h k hk
  cases head : later.find? (fun a => a.pair == k) with
  | none => simpa [settled, latest, List.find?_append, head] using prev
  | some a => simp [settled, latest, List.find?_append, head]

/-- All historical runs read the same task revision map, even when a member
owes original records in several of them. Each continuation only appends to
one run. Previously recorded pairs require no fresh owner or fix. -/
theorem finish_batch (w : Run → Window) (runs : List Run) (b : Board)
    (ready : ∀ r ∈ runs, ∀ k ∈ r.assigned, latest (ledger b r.id) k = none → Ready (w r) k) :
    ∃ t, Actions w runs b t ∧ ∀ r ∈ runs, dispositionsPresent (ledger t r.id) r = true := by
  suffices h : ∀ (order : List Run) (b : Board), (∀ r ∈ order, r ∈ runs) →
      (∀ r ∈ order, ∀ k ∈ r.assigned, latest (ledger b r.id) k = none → Ready (w r) k) →
      ∃ t, Actions w runs b t ∧ (∀ r ∈ order, dispositionsPresent (ledger t r.id) r = true) ∧
        (∀ id, ∃ added, t.records id = added ++ b.records id) by
    obtain ⟨t, steps, all, _⟩ := h runs b (fun _ hr => hr) ready
    exact ⟨t, steps, all⟩
  intro order
  induction order with
  | nil => intro b _ _; exact ⟨b, .stop _, by simp, fun _ => ⟨[], rfl⟩⟩
  | cons r rs ih =>
    intro b included conditions
    obtain ⟨l, commands, present, added, history⟩ :=
      finish_author_records (w r) r (ledger b r.id) (conditions r (by simp))
    let next := store b r.id l
    have grows (id : Nat) : ∃ more, next.records id = more ++ b.records id := by
      by_cases eq : id = r.id
      · subst id; exact ⟨added, by simpa [next, store, ledger] using history⟩
      · exact ⟨[], by simp [next, store, eq]⟩
    obtain ⟨t, rest, all, later⟩ := ih next (fun j hj => included j (by simp [hj])) (by
      intro j hj k hk missing
      apply conditions j (by simp [hj]) k hk
      obtain ⟨more, extension⟩ := grows j.id
      simp [latest, ledger, extension, List.find?_append] at missing
      simpa [latest, ledger] using missing.2)
    refine ⟨t, append_actions (lift_commands (included r (by simp)) commands b rfl) rest, ?_, ?_⟩
    · intro j hj
      rcases List.mem_cons.mp hj with rfl | h
      · obtain ⟨more, eq⟩ := later j.id
        have base : dispositionsPresent (ledger next j.id) j = true := by
          simpa [next, same_ledger] using present
        have extended := present_accumulates _ more j base t.revision
        simpa [ledger, eq] using extended
      · exact all j h
    · intro id
      obtain ⟨xs, hx⟩ := grows id
      obtain ⟨ys, hy⟩ := later id
      exact ⟨ys ++ xs, by simp [hy, hx, List.append_assoc]⟩

open Machines.ReviewPlan

structure Plan where
  sealed : Bool
  count : Nat
  closed : List Bool
  touched : List Bool

def Plan.state (p : Plan) : State :=
  [("planned", boolV true), ("sealed", boolV p.sealed), ("count", natV p.count),
   ("closed", .arr (p.closed.map boolV)), ("touched", .arr (p.touched.map boolV))]

private def rawAdvance (p : Plan) (slot : Nat) (revision target noSuccessor attributed roundsSettled present : Bool) :=
  step reviewPlanMachine (fun _ => p.closed.length) p.state
    ⟨"advance", natV slot :: ([revision, target, noSuccessor, attributed, roundsSettled, present].map boolV)⟩

private theorem typeTouched : reviewPlanMachine.fieldTy "touched" =
    some (.arr "maxBatch" (.scalar .bool)) := rfl

private theorem advance_open (p : Plan) (slot : Nat) (inCount : slot < p.count)
    (limit : p.count ≤ p.closed.length) (sameSize : p.touched.length = p.closed.length)
    (unclosed : p.closed[slot]? = some false) :
    rawAdvance p slot true true true true true true = some ({p with touched := p.touched.set slot true}.state) := by
  have inside := Nat.lt_of_lt_of_le inCount limit
  simp [rawAdvance, step, ReviewPlan.find_advance, advanceEvent, advanceFacts, atArg, boolArgs,
    openAt, andE, f, a, lt, count, notE, tt, allArgs, bindArgs, Ty.conforms, STy.conforms,
    natV, boolV, Nat.le_of_lt inside, Plan.state, lookup, eval, evalCmp, arrGet, boolNot,
    boolAnd, inCount, evalAssigns, arrPut, inside, typeTouched, applyUpdates,
    sameSize, List.map_set]
  constructor
  · simpa [inside] using unclosed
  · intro v hv
    change v ∈ (p.touched.map boolV).set slot (boolV true) at hv
    rw [← List.map_set] at hv
    obtain ⟨b, _, rfl⟩ := List.mem_map.mp hv
    rfl

structure Attempt where
  observedRevision : Nat
  requestedRevision : Nat
  observedTarget : String
  previousTarget : String
  newTarget : String
  reason : String
  validCommit : String → Bool
  attributionVerified : Bool
  roundsSettled : Bool

def advance (p : Plan) (slot : Nat) (a : Attempt) (present : Bool) :=
  rawAdvance p slot (decide (a.requestedRevision = a.observedRevision))
    (PlanEvidence.accepts "advanceTarget" [decide (a.previousTarget = a.observedTarget),
      decide (a.newTarget = a.previousTarget), a.validCommit a.newTarget, !a.reason.trimAscii.isEmpty])
    (decide (slot+1 = p.count)) a.attributionVerified a.roundsSettled present

theorem finish_and_advance (w : Run → Window) (runs : List Run) (b : Board)
    (ready : ∀ r ∈ runs, ∀ k ∈ r.assigned, latest (ledger b r.id) k = none → Ready (w r) k)
    (p : Plan) (slot : Nat) (last : slot+1 = p.count) (limit : p.count ≤ p.closed.length)
    (a : Attempt) (revision : a.requestedRevision = a.observedRevision)
    (previous : a.previousTarget = a.observedTarget) (changed : a.newTarget ≠ a.previousTarget)
    (valid : a.validCommit a.newTarget = true) (reason : a.reason.trimAscii.isEmpty = false)
    (attributed : a.attributionVerified = true) (rounds : a.roundsSettled = true)
    (sameSize : p.touched.length = p.closed.length) (unclosed : p.closed[slot]? = some false) :
    ∃ t, Actions w runs b t ∧
      advance p slot a (runs.all fun r => dispositionsPresent (ledger t r.id) r) =
        some ({p with touched := p.touched.set slot true}.state) := by
  obtain ⟨t, path, covered⟩ := finish_batch w runs b ready
  refine ⟨t, path, ?_⟩
  have different : a.newTarget ≠ a.observedTarget := previous ▸ changed
  simpa [advance, PlanEvidence.advance_target, revision, previous, different, valid, reason, last,
    attributed, rounds, List.all_eq_true.mpr covered] using advance_open p slot (by omega) limit sameSize unclosed

def audited := [
  ``ReviewBatchDispositions.finish_batch,
  ``ReviewBatchDispositions.finish_and_advance,
  ``ReviewReworkProgress.original_records_survive,
  ``ReviewReworkProgress.stale_claim_refused,
  ``ReviewReworkProgress.stale_revision_refused,
  ``ReviewReworkProgress.foreign_batch_refused,
  ``ReviewReworkProgress.missing_pair_blocks,
  ``ReviewReworkProgress.finish_author_records,
  ``ReviewReworkProgress.finish_schedule,
  ``ReviewReworkProgress.all_assignments_can_finish]

end KanderFormal.Proofs.ReviewBatchDispositions
