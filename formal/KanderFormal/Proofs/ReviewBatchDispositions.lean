import KanderFormal.Proofs.ReviewReworkProgress
import KanderFormal.Proofs.ReviewPlan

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
  cases b; simp [store, ledger]; funext k; split <;> simp_all

private theorem lift_commands {w : Run → Window} {run : Run} (hr : run ∈ runs)
    (h : Commands (w run) run s t) (b : Board) (current : ledger b run.id = s) :
    Actions w runs b (store b run.id t) := by
  induction h generalizing b with
  | stop _ => rw [← current, store_initial]; exact .stop b
  | submitFix r accepted _ ih =>
    subst_vars
    exact .submitFix run hr r accepted (by simpa [store_again] using ih (store b run.id (write (ledger b run.id) r)) (same_ledger ..))

private theorem append_actions (left : Actions w rs a b) (right : Actions w rs b c) :
    Actions w rs a c := by
  induction left with
  | stop => exact right
  | submitFix r hr record ok _ ih => exact .submitFix r hr record ok (ih right)

def assignmentCount (runs : List Run) := (runs.map fun r => r.assigned.length).sum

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
    refine ⟨.submitFix r member original (by rw [ReviewAdvanceEvidence.revision_writable _ (by omega)]; exact decide_eq_true (by omega))
      accepted checked, fun task => Nat.le_trans ?_ (mono task)⟩
    simp [store, write, ledger]; split <;> omega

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
  refine ⟨by simpa [inside] using unclosed, fun v hv => ?_⟩
  change v ∈ (p.touched.map boolV).set slot (boolV true) at hv
  rw [← List.map_set] at hv
  obtain ⟨_, _, rfl⟩ := List.mem_map.mp hv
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
      obtain ⟨r0, hCur, hOk0⟩ : ∃ r0, latest s k = some r0 ∧ ok k r0 = true := by
        cases hCur : latest s k with
        | none => simp [hCur] at hAny
        | some r0 => exact ⟨r0, rfl, by simpa [hCur] using hAny⟩
      obtain ⟨l, cmds, hOrd, hAll, hKeep, hNotOk, hExt, hBnd⟩ :=
        ih s (fun j hj => available j (List.mem_cons_of_mem _ hj)) (fun j hj => fixOK j (List.mem_cons_of_mem _ hj))
      exact ⟨l, cmds, fun j hj => (List.mem_cons.mp hj).elim (fun e => e ▸ ⟨r0, hKeep k r0 hCur hOk0, hOk0⟩) (hOrd j),
        hAll, hKeep, hNotOk, hExt, fun task => Nat.le_trans (hBnd task) (by simp)⟩
    | false =>
      obtain ⟨hMem, hReady⟩ := available k (by simp) hAny
      let r := makeFix w run s k
      let s' := write s r
      have hOkR : ok k r = true := fixOK k (by simp) r rfl rfl
      have hWriteSelf : latest s' k = some r := by simp [s', write, latest, r, makeFix]
      have hWriteOther : ∀ j, j ≠ k → latest s' j = latest s j := fun j hne => by
        simp [s', write, latest, r, makeFix, beq_false_of_ne (Ne.symm hne)]
      have hNotOkPrev : ∀ j, (latest s' j).any (ok j) = false → (latest s j).any (ok j) = false := fun j hj => by
        by_cases hjk : j = k
        · subst hjk; simp [hWriteSelf, hOkR] at hj
        · rwa [← hWriteOther j hjk]
      obtain ⟨l, cmds, hOrd, hAll, hKeep, hNotOk, ⟨added, hExt⟩, hBnd⟩ :=
        ih s' (fun j hj hF => available j (List.mem_cons_of_mem _ hj) (hNotOkPrev j hF))
          (fun j hj => fixOK j (List.mem_cons_of_mem _ hj))
      refine ⟨l, .submitFix r (submit_fresh hMem hReady) cmds,
        fun j hj => (List.mem_cons.mp hj).elim (fun e => e ▸ ⟨r, hKeep k r hWriteSelf hOkR, hOkR⟩) (hOrd j),
        fun j rec hL => (hAll j rec hL).elim (fun hInS' => ?_) Or.inr,
        fun j rec hInS hOkRec => hKeep j rec (by
          have hne : j ≠ k := fun h => by subst h; simp [hInS, hOkRec] at hAny
          rwa [hWriteOther j hne]) hOkRec,
        fun j hj => hNotOkPrev j (hNotOk j hj),
        ⟨added ++ [r], by simpa [s', write, List.append_assoc] using hExt⟩,
        fun task => Nat.le_trans (hBnd task) (by simp [s', write, r, makeFix]; split <;> omega)⟩
      by_cases hjk : j = k
      · subst hjk; rw [hWriteSelf] at hInS'
        have hEq : rec = r := (Option.some.inj hInS').symm
        exact Or.inr ⟨hEq ▸ rfl, hMem, hEq ▸ rfl⟩
      · rw [hWriteOther j hjk] at hInS'; exact Or.inl hInS'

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
        (∀ task, t.revision task ≤ b.revision task + assignmentCount order) from
    h runs b (fun _ hr => hr) ready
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
    have hNextKeep : ∀ id k rec, latest (ledger b id) k = some rec → ok id k rec = true → latest (ledger next id) k = some rec := fun id k rec hInB hOk => by
      by_cases eq : id = r.id
      · subst eq; simpa [next, same_ledger] using hKeepL k rec hInB hOk
      · simpa [next, store, ledger, latest, eq] using hInB
    have hNextNotOk : ∀ id k, (latest (ledger next id) k).any (ok id k) = false → (latest (ledger b id) k).any (ok id k) = false := fun id k hF => by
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
    have hOkR : ∀ k ∈ r.assigned, ∃ rec, latest (ledger t r.id) k = some rec ∧ ok r.id k rec = true := fun k hk =>
      let ⟨rec, hL, hOkRec⟩ := hAssigned k hk
      ⟨rec, hKeepT r.id k rec (by simpa [next, same_ledger] using hL) hOkRec, hOkRec⟩
    have hPresR : dispositionsPresent (ledger t r.id) r = true := List.all_eq_true.mpr fun k hk =>
      let ⟨_, hT, _⟩ := hOkR k hk; by simp [settled, hT]
    refine ⟨t, append_actions (lift_commands (included r (by simp)) commands b rfl) rest,
      fun j hj => (List.mem_cons.mp hj).elim (fun e => e ▸ hPresR) (all j),
      fun j hj => (List.mem_cons.mp hj).elim (fun e => e ▸ hOkR) (hOkAll j),
      fun id k rec hT => (hProv id k rec hT).elim (fun hInNext => ?_) Or.inr,
      fun id k rec h hOk => hKeepT id k rec (hNextKeep id k rec h hOk) hOk,
      fun id => let ⟨xs, hx⟩ := grows id; let ⟨ys, hy⟩ := later id; ⟨ys ++ xs, by simp [hy, hx, List.append_assoc]⟩,
      fun task => ?_⟩
    · by_cases eq : id = r.id
      · subst eq
        exact (hAllL k rec (by simpa [next, same_ledger] using hInNext)).elim Or.inl
          fun ⟨hSt, hMem, hEv⟩ => Or.inr ⟨hSt, r, included r (by simp), rfl, hMem, hEv⟩
      · exact Or.inl (by simpa [next, store, ledger, latest, eq] using hInNext)
    · have first := bound task; have last := finalBound task
      change t.revision task ≤ l.revision task + assignmentCount rs at last
      change l.revision task ≤ b.revision task + r.assigned.length at first
      simp [assignmentCount] at last ⊢; omega

theorem finish_batch (w : Run → Window) (runs : List Run) (b : Board)
    (ready : ∀ r ∈ runs, ∀ k ∈ r.assigned, latest (ledger b r.id) k = none → Ready (w r) k) :
    ∃ t, Actions w runs b t ∧ (∀ r ∈ runs, dispositionsPresent (ledger t r.id) r = true) ∧
      (∀ id, ∃ added, t.records id = added ++ b.records id) ∧
      (∀ task, t.revision task ≤ b.revision task + assignmentCount runs) := by
  obtain ⟨t, acts, pres, _, _, _, ext, bnd⟩ :=
    finish_batch_produced (fun _ _ _ => true) w runs b
      (fun r hr k hk hF => ready r hr k hk (by cases hL : latest (ledger b r.id) k <;> simp [hL] at hF ⊢))
      (fun _ _ _ _ _ _ _ => rfl)
  exact ⟨t, acts, pres, ext, bnd⟩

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
  exact ⟨t, path, by
    have different : a.newTarget ≠ a.observedTarget := previous ▸ changed
    simpa [advance, ReviewAdvanceEvidence.advance_target, revision, previous, different, valid, reason, last,
      attributed, rounds, List.all_eq_true.mpr prod.1] using advance_open p slot (by omega) limit sameSize unclosed, prod⟩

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
  obtain ⟨t, path, adv, pres, _, _, _, ext, bnd⟩ :=
    finish_and_advance_produced (fun _ _ _ => true) w runs b
      (fun r hr k hk hF => ready r hr k hk (by cases hL : latest (ledger b r.id) k <;> simp [hL] at hF ⊢))
      (fun _ _ _ _ _ _ _ => rfl) p slot last limit a revision previous changed valid reason attributed rounds sameSize unclosed
  exact ⟨t, path, adv, pres, ext, bnd⟩

def applyFix (w : Run → Window) (b : Board) (pk : Run × Pair) : Board :=
  store b pk.1.id (write (ledger b pk.1.id) (makeFix (w pk.1) pk.1 (ledger b pk.1.id) pk.2))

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
    have hStepKeep : ∀ id k, (latest (ledger b id) k).any (ok id k) = true → (latest (ledger b' id) k).any (ok id k) = true := fun id k hPrev => by
      by_cases eqId : id = pk.1.id
      · subst eqId
        by_cases eqK : k = pk.2
        · subst eqK; simp [hSelf, hOkNew]
        · simpa [b', applyFix, same_ledger, write, latest, makeFix, beq_false_of_ne (Ne.symm eqK)] using hPrev
      · simpa [b', applyFix, store, ledger, latest, eqId] using hPrev
    obtain ⟨hRest, hKeep, hBnd⟩ := ih b' (fun q hq => fixOK q (List.mem_cons_of_mem _ hq))
    refine ⟨fun q hq => (List.mem_cons.mp hq).elim (fun e => ?_) (hRest q),
      fun id k h => hKeep id k (hStepKeep id k h), fun task => ?_⟩
    · subst e
      have hAny := hKeep q.1.id q.2 (by simp [hSelf, hOkNew])
      cases hL : latest (ledger (applyFixes w b' rest) q.1.id) q.2 with
      | none => simp [hL] at hAny
      | some rec => exact ⟨rec, hL, by simpa [hL] using hAny⟩
    · have h1 := hBnd task
      have h0 : b'.revision task ≤ b.revision task + 1 := by
        simp only [b', applyFix, store, write, ledger, makeFix]; by_cases hEq : task = pk.2.task <;> simp [hEq]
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
