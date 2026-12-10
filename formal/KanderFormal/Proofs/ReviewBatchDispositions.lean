import KanderFormal.Proofs.ReviewReworkProgress
import KanderFormal.Proofs.ReviewPlan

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

def assignmentCount (runs : List Run) := (runs.map fun r => r.assigned.length).sum

/-- All historical runs read the same task revision map, even when a member
owes original records in several of them. Each continuation only appends to
one run. Previously recorded pairs require no fresh owner or fix. -/
theorem finish_batch (w : Run → Window) (runs : List Run) (b : Board)
    (ready : ∀ r ∈ runs, ∀ k ∈ r.assigned, latest (ledger b r.id) k = none → Ready (w r) k) :
    ∃ t, Actions w runs b t ∧ (∀ r ∈ runs, dispositionsPresent (ledger t r.id) r = true) ∧
      (∀ id, ∃ added, t.records id = added ++ b.records id) ∧
      (∀ task, t.revision task ≤ b.revision task + assignmentCount runs) := by
  suffices h : ∀ (order : List Run) (b : Board), (∀ r ∈ order, r ∈ runs) →
      (∀ r ∈ order, ∀ k ∈ r.assigned, latest (ledger b r.id) k = none → Ready (w r) k) →
      ∃ t, Actions w runs b t ∧ (∀ r ∈ order, dispositionsPresent (ledger t r.id) r = true) ∧
        (∀ id, ∃ added, t.records id = added ++ b.records id) ∧
        (∀ task, t.revision task ≤ b.revision task + assignmentCount order) by
    exact h runs b (fun _ hr => hr) ready
  intro order
  induction order with
  | nil => intro b _ _; exact ⟨b, .stop _, by simp, fun _ => ⟨[], rfl⟩, by simp [assignmentCount]⟩
  | cons r rs ih =>
    intro b included conditions
    obtain ⟨l, commands, present, ⟨added, history⟩, bound⟩ :=
      finish_author_records (w r) r (ledger b r.id) (conditions r (by simp))
    let next := store b r.id l
    have grows (id : Nat) : ∃ more, next.records id = more ++ b.records id := by
      by_cases eq : id = r.id
      · subst id; exact ⟨added, by simpa [next, store, ledger] using history⟩
      · exact ⟨[], by simp [next, store, eq]⟩
    obtain ⟨t, rest, all, later, finalBound⟩ := ih next (fun j hj => included j (by simp [hj])) (by
      intro j hj k hk missing
      apply conditions j (by simp [hj]) k hk
      obtain ⟨more, extension⟩ := grows j.id
      simp [latest, ledger, extension, List.find?_append] at missing
      simpa [latest, ledger] using missing.2)
    refine ⟨t, append_actions (lift_commands (included r (by simp)) commands b rfl) rest, ?_, ?_, ?_⟩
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

    · intro task
      have first := bound task
      have last := finalBound task
      change t.revision task ≤ l.revision task + assignmentCount rs at last
      change l.revision task ≤ b.revision task + r.assigned.length at first
      simp [assignmentCount] at last ⊢
      omega

/-- The board transaction increments the touched task revision after accepting
its fresh disposition. A uint64 ceiling aborts that write. -/
inductive CheckedActions (w : Run → Window) (runs : List Run) : Board → Board → Prop
  | stop (b) : CheckedActions w runs b b
  | submitFix (r : Run) (member : r ∈ runs) (original : Record)
      (room : ReviewAdvanceEvidence.revisionWritable (b.revision original.pair.task) = true)
      (accepted : submit (w r) r (ledger b r.id) original =
        some (ReviewDisposition.enc ⟨true, true, false⟩))
      (next : CheckedActions w runs (store b r.id (write (ledger b r.id) original)) t) : CheckedActions w runs b t

theorem check_action_revisions (acts : Actions w runs b t) (bounded : ∀ task, t.revision task < 2^64) :
    CheckedActions w runs b t ∧ ∀ task, b.revision task ≤ t.revision task := by
  induction acts with
  | stop => exact ⟨.stop _, fun _ => Nat.le_refl _⟩
  | @submitFix b t r member original accepted acts ih =>
    obtain ⟨checked, mono⟩ := ih bounded
    have updated := mono original.pair.task
    simp [store, write, ledger] at updated
    have capacity := bounded original.pair.task
    refine ⟨.submitFix r member original ?_ accepted checked, ?_⟩
    · rw [ReviewAdvanceEvidence.revision_writable _ (by omega)]
      exact decide_eq_true (by omega)
    · intro task
      apply Nat.le_trans _ (mono task)
      simp [store, write, ledger]
      split <;> omega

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

theorem advance_open (p : Plan) (slot : Nat) (inCount : slot < p.count)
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
  deliveries : List (String × String)
  foreignCommits : List (String × String)
  members : List String
  roundsSettled : Bool

def Attempt.change (a : Attempt) : ReviewAdvanceEvidence.Change :=
  ⟨a.previousTarget, a.newTarget, a.reason, a.deliveries, a.foreignCommits⟩

def advance (p : Plan) (slot : Nat) (a : Attempt) (present : Bool) :=
  rawAdvance p slot (decide (a.requestedRevision = a.observedRevision))
    (ReviewAdvanceEvidence.accepts "advanceTarget" [decide (a.previousTarget = a.observedTarget),
      decide (a.newTarget = a.previousTarget), ReviewAdvanceEvidence.validCommit a.newTarget, ReviewAdvanceEvidence.nonblank a.reason])
    (decide (slot+1 = p.count)) (ReviewAdvanceEvidence.attributed a.members a.change) a.roundsSettled present

theorem finish_and_advance (w : Run → Window) (runs : List Run) (b : Board)
    (ready : ∀ r ∈ runs, ∀ k ∈ r.assigned, latest (ledger b r.id) k = none → Ready (w r) k)
    (p : Plan) (slot : Nat) (last : slot+1 = p.count) (limit : p.count ≤ p.closed.length)
    (a : Attempt) (revision : a.requestedRevision = a.observedRevision)
    (previous : a.previousTarget = a.observedTarget) (changed : a.newTarget ≠ a.previousTarget)
    (valid : ReviewAdvanceEvidence.validCommit a.newTarget = true) (reason : ReviewAdvanceEvidence.nonblank a.reason = true)
    (attributed : ReviewAdvanceEvidence.attributed a.members a.change = true) (rounds : a.roundsSettled = true)
    (sameSize : p.touched.length = p.closed.length) (unclosed : p.closed[slot]? = some false) :
    ∃ t, Actions w runs b t ∧
      advance p slot a (runs.all fun r => dispositionsPresent (ledger t r.id) r) =
        some ({p with touched := p.touched.set slot true}.state) ∧
      (∀ r ∈ runs, dispositionsPresent (ledger t r.id) r = true) ∧
      (∀ id, ∃ added, t.records id = added ++ b.records id) ∧
      (∀ task, t.revision task ≤ b.revision task + assignmentCount runs) := by
  obtain ⟨t, path, covered, extended, bound⟩ := finish_batch w runs b ready
  refine ⟨t, path, ?_, covered, extended, bound⟩
  have different : a.newTarget ≠ a.observedTarget := previous ▸ changed
  simpa [advance, ReviewAdvanceEvidence.advance_target, revision, previous, different, valid, reason, last,
    attributed, rounds, List.all_eq_true.mpr covered] using advance_open p slot (by omega) limit sameSize unclosed

/-- Exact post-condition of `finish_batch_produced` on board `b` for runs `runs`
under predicate `ok`: every assigned pair has a latest record satisfying `ok`
(either preserved from `b` or freshly chained via `makeFix` over missing or
blocking records such as `confirmed`), already-`ok` latest records are never
overwritten, every run ledger only prepends records, and every task revision
grows by at most `assignmentCount runs`. -/
def AdvanceProduced (ok : Nat → Pair → Record → Bool) (w : Run → Window) (runs : List Run) (b t : Board) : Prop :=
  (∀ r ∈ runs, dispositionsPresent (ledger t r.id) r = true) ∧
  (∀ r ∈ runs, ∀ k ∈ r.assigned, ∃ rec, latest (ledger t r.id) k = some rec ∧ ok r.id k rec = true) ∧
  (∀ id k rec, latest (ledger t id) k = some rec →
    latest (ledger b id) k = some rec ∨
      (rec.status = .fixed ∧ ∃ r' ∈ runs, r'.id = id ∧ k ∈ r'.assigned ∧ rec.evidence = (w r').fix k)) ∧
  (∀ id k rec, latest (ledger b id) k = some rec → ok id k rec = true → latest (ledger t id) k = some rec) ∧
  (∀ id, ∃ added, t.records id = added ++ b.records id) ∧
  (∀ task, t.revision task ≤ b.revision task + assignmentCount runs)

private theorem finish_ledger_produced (ok : Pair → Record → Bool) (w : Window) (run : Run)
    (s : Ledger) (order : List Pair)
    (available : ∀ k ∈ order, (latest s k).any (ok k) = false → k ∈ run.assigned ∧ Ready w k)
    (fixOK : ∀ k ∈ order, ∀ rec : Record, rec.status = .fixed → rec.evidence = w.fix k → ok k rec = true) :
    ∃ l, Commands w run s l ∧
      (∀ k ∈ order, ∃ rec, latest l k = some rec ∧ ok k rec = true) ∧
      (∀ k rec, latest l k = some rec →
        latest s k = some rec ∨ (rec.status = .fixed ∧ k ∈ run.assigned ∧ rec.evidence = w.fix k)) ∧
      (∀ k rec, latest s k = some rec → ok k rec = true → latest l k = some rec) ∧
      (∀ k, (latest l k).any (ok k) = false → (latest s k).any (ok k) = false) ∧
      (∃ added, l.records = added ++ s.records) ∧
      (∀ task, l.revision task ≤ s.revision task + order.length) := by
  induction order generalizing s with
  | nil => exact ⟨s, .stop s, by simp, fun _ _ h => Or.inl h, fun _ _ h _ => h, fun _ h => h, ⟨[], rfl⟩, by simp⟩
  | cons k ks ih =>
    cases hAny : (latest s k).any (ok k) with
    | true =>
      have hSome : ∃ r0, latest s k = some r0 ∧ ok k r0 = true := by
        cases hCur : latest s k with
        | none => simp [hCur] at hAny
        | some r0 => exact ⟨r0, rfl, by simpa [hCur] using hAny⟩
      obtain ⟨r0, hCur, hOk0⟩ := hSome
      obtain ⟨l, cmds, hOrd, hAll, hKeep, hNotOk, hExt, hBnd⟩ :=
        ih s (fun j hj => available j (List.mem_cons_of_mem _ hj))
          (fun j hj => fixOK j (List.mem_cons_of_mem _ hj))
      refine ⟨l, cmds, ?_, hAll, hKeep, hNotOk, hExt, fun task => Nat.le_trans (hBnd task) (by simp)⟩
      intro j hj
      rcases List.mem_cons.mp hj with rfl | hj'
      · exact ⟨r0, hKeep j r0 hCur hOk0, hOk0⟩
      · exact hOrd j hj'
    | false =>
      obtain ⟨hMem, hReady⟩ := available k (by simp) hAny
      let r := makeFix w run s k
      let s' := write s r
      have hOkR : ok k r = true := fixOK k (by simp) r rfl rfl
      have hWriteSelf : latest s' k = some r := by simp [s', write, latest, r, makeFix]
      have hWriteOther : ∀ j, j ≠ k → latest s' j = latest s j := by
        intro j hne; simp [s', write, latest, r, makeFix, beq_false_of_ne (Ne.symm hne)]
      have hNotOkPrev : ∀ j, (latest s' j).any (ok j) = false → (latest s j).any (ok j) = false := by
        intro j hj
        by_cases hjk : j = k
        · subst hjk; simp [hWriteSelf, hOkR] at hj
        · rwa [← hWriteOther j hjk]
      obtain ⟨l, cmds, hOrd, hAll, hKeep, hNotOk, ⟨added, hExt⟩, hBnd⟩ :=
        ih s' (fun j hj hF => available j (List.mem_cons_of_mem _ hj) (hNotOkPrev j hF))
          (fun j hj => fixOK j (List.mem_cons_of_mem _ hj))
      refine ⟨l, .submitFix r (submit_fresh hMem hReady) cmds, ?_, ?_, ?_, fun j hj => hNotOkPrev j (hNotOk j hj),
        ⟨added ++ [r], by simpa [s', write, List.append_assoc] using hExt⟩, ?_⟩
      · intro j hj
        rcases List.mem_cons.mp hj with rfl | hj'
        · exact ⟨r, hKeep j r hWriteSelf hOkR, hOkR⟩
        · exact hOrd j hj'
      · intro j rec hL
        rcases hAll j rec hL with hInS' | hFix
        · by_cases hjk : j = k
          · subst hjk; rw [hWriteSelf] at hInS'
            have hEq : rec = r := (Option.some.inj hInS').symm
            exact Or.inr ⟨hEq ▸ rfl, hMem, hEq ▸ rfl⟩
          · rw [hWriteOther j hjk] at hInS'; exact Or.inl hInS'
        · exact Or.inr hFix
      · intro j rec hInS hOkRec
        have hne : j ≠ k := by intro h; subst h; simp [hInS, hOkRec] at hAny
        exact hKeep j rec (by rwa [hWriteOther j hne]) hOkRec
      · intro task
        apply Nat.le_trans (hBnd task)
        simp [s', write, r, makeFix]; split <;> omega

theorem finish_batch_produced (ok : Nat → Pair → Record → Bool) (w : Run → Window) (runs : List Run) (b : Board)
    (ready : ∀ r ∈ runs, ∀ k ∈ r.assigned, (latest (ledger b r.id) k).any (ok r.id k) = false → Ready (w r) k)
    (fixOK : ∀ r ∈ runs, ∀ k ∈ r.assigned, ∀ rec : Record, rec.status = .fixed → rec.evidence = (w r).fix k → ok r.id k rec = true) :
    ∃ t, Actions w runs b t ∧ AdvanceProduced ok w runs b t := by
  suffices h : ∀ (order : List Run) (b : Board), (∀ r ∈ order, r ∈ runs) →
      (∀ r ∈ order, ∀ k ∈ r.assigned, (latest (ledger b r.id) k).any (ok r.id k) = false → Ready (w r) k) →
      ∃ t, Actions w runs b t ∧
        (∀ r ∈ order, dispositionsPresent (ledger t r.id) r = true) ∧
        (∀ r ∈ order, ∀ k ∈ r.assigned, ∃ rec, latest (ledger t r.id) k = some rec ∧ ok r.id k rec = true) ∧
        (∀ id k rec, latest (ledger t id) k = some rec →
          latest (ledger b id) k = some rec ∨
            (rec.status = .fixed ∧ ∃ r' ∈ runs, r'.id = id ∧ k ∈ r'.assigned ∧ rec.evidence = (w r').fix k)) ∧
        (∀ id k rec, latest (ledger b id) k = some rec → ok id k rec = true → latest (ledger t id) k = some rec) ∧
        (∀ id, ∃ added, t.records id = added ++ b.records id) ∧
        (∀ task, t.revision task ≤ b.revision task + assignmentCount order) by
    exact h runs b (fun _ hr => hr) ready
  intro order
  induction order with
  | nil =>
    intro b _ _
    exact ⟨b, .stop _, by simp, by simp, fun _ _ _ h => Or.inl h, fun _ _ _ h _ => h, fun _ => ⟨[], rfl⟩, by simp [assignmentCount]⟩
  | cons r rs ih =>
    intro b included conditions
    obtain ⟨l, commands, hAssigned, hAllL, hKeepL, hNotOkL, ⟨added, history⟩, bound⟩ :=
      finish_ledger_produced (ok r.id) (w r) r (ledger b r.id) r.assigned
        (fun k hk h => ⟨hk, conditions r (by simp) k hk h⟩)
        (fun k hk => fixOK r (included r (by simp)) k hk)
    let next := store b r.id l
    have hNextKeep : ∀ id k rec, latest (ledger b id) k = some rec → ok id k rec = true → latest (ledger next id) k = some rec := by
      intro id k rec hInB hOk
      by_cases eq : id = r.id
      · subst eq; simpa [next, same_ledger] using hKeepL k rec hInB hOk
      · simpa [next, store, ledger, latest, eq] using hInB
    have hNextNotOk : ∀ id k, (latest (ledger next id) k).any (ok id k) = false → (latest (ledger b id) k).any (ok id k) = false := by
      intro id k hF
      by_cases eq : id = r.id
      · subst eq; exact hNotOkL k (by simpa [next, same_ledger] using hF)
      · simpa [next, store, ledger, latest, eq] using hF
    have grows (id : Nat) : ∃ more, next.records id = more ++ b.records id := by
      by_cases eq : id = r.id
      · subst eq; exact ⟨added, by simpa [next, store, ledger] using history⟩
      · exact ⟨[], by simp [next, store, eq]⟩
    obtain ⟨t, rest, all, hOkAll, hProv, hKeepT, later, finalBound⟩ :=
      ih next (fun j hj => included j (by simp [hj]))
        (fun j hj k hk hF => conditions j (by simp [hj]) k hk (hNextNotOk j.id k hF))
    have hOkR : ∀ k ∈ r.assigned, ∃ rec, latest (ledger t r.id) k = some rec ∧ ok r.id k rec = true := by
      intro k hk
      obtain ⟨rec, hL, hOkRec⟩ := hAssigned k hk
      exact ⟨rec, hKeepT r.id k rec (by simpa [next, same_ledger] using hL) hOkRec, hOkRec⟩
    have hPresR : dispositionsPresent (ledger t r.id) r = true := by
      apply List.all_eq_true.mpr
      intro k hk
      obtain ⟨rec, hT, _⟩ := hOkR k hk
      simp [settled, hT]
    refine ⟨t, append_actions (lift_commands (included r (by simp)) commands b rfl) rest, ?_, ?_, ?_,
      fun id k rec h hOk => hKeepT id k rec (hNextKeep id k rec h hOk) hOk, ?_, ?_⟩
    · intro j hj
      rcases List.mem_cons.mp hj with rfl | h
      · exact hPresR
      · exact all j h
    · intro j hj
      rcases List.mem_cons.mp hj with rfl | h
      · exact hOkR
      · exact hOkAll j h
    · intro id k rec hT
      rcases hProv id k rec hT with hInNext | hFix
      · by_cases eq : id = r.id
        · subst eq
          rcases hAllL k rec (by simpa [next, same_ledger] using hInNext) with hInB | ⟨hSt, hMem, hEv⟩
          · exact Or.inl hInB
          · exact Or.inr ⟨hSt, r, included r (by simp), rfl, hMem, hEv⟩
        · exact Or.inl (by simpa [next, store, ledger, latest, eq] using hInNext)
      · exact Or.inr hFix
    · intro id
      obtain ⟨xs, hx⟩ := grows id
      obtain ⟨ys, hy⟩ := later id
      exact ⟨ys ++ xs, by simp [hy, hx, List.append_assoc]⟩
    · intro task
      have first := bound task
      have last := finalBound task
      change t.revision task ≤ l.revision task + assignmentCount rs at last
      change l.revision task ≤ b.revision task + r.assigned.length at first
      simp [assignmentCount] at last ⊢
      omega

theorem finish_and_advance_produced (ok : Nat → Pair → Record → Bool) (w : Run → Window) (runs : List Run) (b : Board)
    (ready : ∀ r ∈ runs, ∀ k ∈ r.assigned, (latest (ledger b r.id) k).any (ok r.id k) = false → Ready (w r) k)
    (fixOK : ∀ r ∈ runs, ∀ k ∈ r.assigned, ∀ rec : Record, rec.status = .fixed → rec.evidence = (w r).fix k → ok r.id k rec = true)
    (p : Plan) (slot : Nat) (last : slot+1 = p.count) (limit : p.count ≤ p.closed.length)
    (a : Attempt) (revision : a.requestedRevision = a.observedRevision)
    (previous : a.previousTarget = a.observedTarget) (changed : a.newTarget ≠ a.previousTarget)
    (valid : ReviewAdvanceEvidence.validCommit a.newTarget = true) (reason : ReviewAdvanceEvidence.nonblank a.reason = true)
    (attributed : ReviewAdvanceEvidence.attributed a.members a.change = true) (rounds : a.roundsSettled = true)
    (sameSize : p.touched.length = p.closed.length) (unclosed : p.closed[slot]? = some false) :
    ∃ t, Actions w runs b t ∧
      advance p slot a (runs.all fun r => dispositionsPresent (ledger t r.id) r) =
        some ({p with touched := p.touched.set slot true}.state) ∧
      AdvanceProduced ok w runs b t := by
  obtain ⟨t, path, prod⟩ := finish_batch_produced ok w runs b ready fixOK
  refine ⟨t, path, ?_, prod⟩
  have different : a.newTarget ≠ a.observedTarget := previous ▸ changed
  simpa [advance, ReviewAdvanceEvidence.advance_target, revision, previous, different, valid, reason, last,
    attributed, rounds, List.all_eq_true.mpr prod.1] using advance_open p slot (by omega) limit sameSize unclosed

/-- Apply one standalone `makeFix` disposition submission to board `b`. -/
def applyFix (w : Run → Window) (b : Board) (pk : Run × Pair) : Board :=
  store b pk.1.id (write (ledger b pk.1.id) (makeFix (w pk.1) pk.1 (ledger b pk.1.id) pk.2))

/-- Sequentially apply standalone `makeFix` disposition submissions `pks`. -/
def applyFixes (w : Run → Window) : Board → List (Run × Pair) → Board
  | b, [] => b
  | b, pk :: rest => applyFixes w (applyFix w b pk) rest

theorem applyFixes_props (ok : Nat → Pair → Record → Bool) (w : Run → Window)
    (b : Board) (pks : List (Run × Pair))
    (fixOK : ∀ pk ∈ pks, ∀ rec : Record, rec.status = .fixed → rec.evidence = (w pk.1).fix pk.2 → ok pk.1.id pk.2 rec = true) :
    (∀ pk ∈ pks, ∃ rec, latest (ledger (applyFixes w b pks) pk.1.id) pk.2 = some rec ∧ ok pk.1.id pk.2 rec = true) ∧
    (∀ id k, (latest (ledger b id) k).any (ok id k) = true → (latest (ledger (applyFixes w b pks) id) k).any (ok id k) = true) ∧
    (∀ task, (applyFixes w b pks).revision task ≤ b.revision task + pks.length) := by
  induction pks generalizing b with
  | nil => exact ⟨by simp, fun _ _ h => h, by simp [applyFixes]⟩
  | cons pk rest ih =>
    let b' := applyFix w b pk
    let rNew := makeFix (w pk.1) pk.1 (ledger b pk.1.id) pk.2
    have hOkNew : ok pk.1.id pk.2 rNew = true := fixOK pk (by simp) rNew rfl rfl
    have hSelf : latest (ledger b' pk.1.id) pk.2 = some rNew := by
      simp [b', applyFix, same_ledger, write, latest, rNew, makeFix]
    have hStepKeep : ∀ id k, (latest (ledger b id) k).any (ok id k) = true → (latest (ledger b' id) k).any (ok id k) = true := by
      intro id k hPrev
      by_cases eqId : id = pk.1.id
      · subst eqId
        by_cases eqK : k = pk.2
        · subst eqK; simp [hSelf, hOkNew]
        · simpa [b', applyFix, same_ledger, write, latest, makeFix, beq_false_of_ne (Ne.symm eqK)] using hPrev
      · simpa [b', applyFix, store, ledger, latest, eqId] using hPrev
    obtain ⟨hRest, hKeep, hBnd⟩ := ih b' (fun q hq => fixOK q (List.mem_cons_of_mem _ hq))
    refine ⟨?_, fun id k h => hKeep id k (hStepKeep id k h), ?_⟩
    · intro q hq
      rcases List.mem_cons.mp hq with rfl | hq'
      · have hAny : (latest (ledger (applyFixes w b' rest) q.1.id) q.2).any (ok q.1.id q.2) = true :=
          hKeep q.1.id q.2 (by simp [hSelf, hOkNew])
        cases hL : latest (ledger (applyFixes w b' rest) q.1.id) q.2 with
        | none => simp [hL] at hAny
        | some rec => exact ⟨rec, hL, by simpa [hL] using hAny⟩
      · exact hRest q hq'
    · intro task
      have h1 := hBnd task
      have h0 : b'.revision task ≤ b.revision task + 1 := by
        simp only [b', applyFix, store, write, ledger, makeFix]
        by_cases hEq : task = pk.2.task <;> simp [hEq]
      change (applyFixes w b' rest).revision task ≤ b.revision task + (rest.length + 1)
      omega

def audited := [
  ``ReviewBatchDispositions.finish_batch,
  ``ReviewBatchDispositions.finish_and_advance,
  ``ReviewBatchDispositions.finish_batch_produced,
  ``ReviewBatchDispositions.finish_and_advance_produced,
  ``ReviewReworkProgress.original_records_survive,
  ``ReviewReworkProgress.stale_claim_refused,
  ``ReviewReworkProgress.stale_revision_refused,
  ``ReviewReworkProgress.foreign_batch_refused,
  ``ReviewReworkProgress.missing_pair_blocks,
  ``ReviewReworkProgress.finish_author_records,
  ``ReviewReworkProgress.finish_schedule,
  ``ReviewReworkProgress.all_assignments_can_finish]

end KanderFormal.Proofs.ReviewBatchDispositions
