import KanderFormal.Proofs.ReviewAdvanceRounds
import KanderFormal.Proofs.ReviewRunStep

namespace KanderFormal.Proofs.ReviewCopyProgress
open KanderFormal ReviewRun ReviewAdvanceRounds

structure Observation where
  sameInput : Bool
  sameGroup : Bool
  excluded : Bool
  eligible : Bool
  integrity : Bool
  verified : Bool

def selected (x : Rn) :=
  (M.queries.find? (fun q => q.name == "selectCopy")).bind (evalQuery M (fun _ => 0) (enc x))

theorem select_action (x : Rn) : selected x =
    some (enumV (if x.skipped then 2 else if x.published then 1 else 0)) := by
  cases x with
  | mk _ _ _ _ _ _ _ _ published skipped _ => cases skipped <;> cases published <;> rfl

def operation (x : Rn) (o : Observation) : Event :=
  if selected x == some (enumV 2) then ⟨"passSkipped", [boolV o.sameInput, boolV o.sameGroup]⟩
  else if selected x == some (enumV 1) then
    ⟨"verify", [boolV o.sameInput, boolV o.sameGroup, boolV o.integrity, boolV o.verified]⟩
  else if o.excluded then ⟨"skip", [boolV o.sameInput, boolV o.sameGroup, boolV o.excluded]⟩
  else ⟨"stage", [boolV o.sameInput, boolV o.sameGroup, boolV o.excluded, boolV o.eligible, boolV o.integrity]⟩

def afterCopy (x : Rn) (o : Observation) : Rn :=
  if x.published || x.skipped then x else {x with published := true, skipped := o.excluded}

def Ready (x : Rn) (o : Observation) : Prop :=
  x.phase = 6 ∧ x.abandoned = false ∧ (x.skipped = true → x.published = true) ∧
  o.sameInput = true ∧ o.sameGroup = true ∧
  (x.skipped = false → x.published = true → o.integrity = true ∧ o.verified = true) ∧
  (x.published = false → o.excluded = false → o.eligible = true ∧ o.integrity = true)

theorem complete_one (x : Rn) (o : Observation) (h : Ready x o) :
    step M (fun _ => 0) (enc x) (operation x o) = some (enc (afterCopy x o)) ∧
      completeCopy (enc (afterCopy x o)) = true := by
  obtain ⟨phase, live, skip, same, group, verify, stage⟩ := h
  have done (y : Rn) (p : y.phase = 6) (v : y.published = true) :
      completeCopy (enc y) = true := by cases y; subst_vars; rfl
  cases s : x.skipped <;> cases p : x.published <;> cases e : o.excluded <;>
    simp_all [operation, select_action, enumV, afterCopy, step_verify, step_passSkipped, step_skip, step_stage]

theorem corrupt_existing_refused (x : Rn) (o : Observation) (s : x.skipped = false)
    (p : x.published = true) (bad : o.verified = false) :
    step M (fun _ => 0) (enc x) (operation x o) = none := by
  simp [operation, select_action, enumV, s, p, step_verify, bad]

abbrev Table := String → Rn
def put (table : Table) (id : String) (x : Rn) : Table := fun k => if k = id then x else table k

inductive Visits (o : String → Observation) : Table → List String → Table → Prop
  | stop (t) : Visits o t [] t
  | visit {t id ids final}
      (ok : step M (fun _ => 0) (enc (t id)) (operation (t id) (o id)) =
        some (enc (afterCopy (t id) (o id))))
      (rest : Visits o (put t id (afterCopy (t id) (o id))) ids final) :
      Visits o t (id :: ids) final

theorem finish_publication (o : String → Observation) (ids : List String) (t : Table)
    (unique : ids.Nodup) (ready : ∀ id ∈ ids, Ready (t id) (o id)) :
    ∃ final, Visits o t ids final ∧ (∀ id ∈ ids, completeCopy (enc (final id)) = true) ∧
      (∀ id ∉ ids, final id = t id) ∧ (∀ id, (t id).published = true → final id = t id) ∧
      (∀ id ∈ ids, final id = afterCopy (t id) (o id)) := by
  induction ids generalizing t with
  | nil => exact ⟨t, .stop _, by simp, by simp, by simp, by simp⟩
  | cons id ids ih =>
    obtain ⟨absent, restUnique⟩ := List.nodup_cons.mp unique
    obtain ⟨ok, complete⟩ := complete_one (t id) (o id) (ready id (by simp))
    let next := put t id (afterCopy (t id) (o id))
    have untouched (k : String) (ne : k ≠ id) : next k = t k := by simp [next, put, ne]
    obtain ⟨final, steps, done, outside, frozen, written⟩ := ih next restUnique fun k hk => by
      rw [untouched k fun e => absent (e ▸ hk)]
      exact ready k (by simp [hk])
    refine ⟨final, .visit ok steps,
      fun k hk => (List.mem_cons.mp hk).elim (fun e => e ▸ by simpa [outside id absent, next, put] using complete) (done k),
      fun k hk => by simp only [List.mem_cons, not_or] at hk; exact (outside k hk.2).trans (untouched k hk.1),
      fun k hp => if eq : k = id then by subst eq; simp [outside k absent, next, put, afterCopy, hp]
        else (frozen k ((untouched k eq).symm ▸ hp)).trans (untouched k eq),
      fun k hk => (List.mem_cons.mp hk).elim (fun e => e ▸ by simp [outside id absent, next, put])
        (fun later => by simpa [untouched k fun eq => absent (eq ▸ later)] using written k later)⟩

abbrev Copies := Nat → Table

def saveCopies (all : Copies) (run : Nat) (t : Table) : Copies :=
  fun r => if r = run then t else all r

inductive Publications (tasks : Nat → List String) (obs : Nat → String → Observation) :
    Copies → List Nat → Copies → Prop
  | stop (s) : Publications tasks obs s [] s
  | publish {s run rs t final}
      (visits : Visits (obs run) (s run) (tasks run) t)
      (next : Publications tasks obs (saveCopies s run t) rs final) :
      Publications tasks obs s (run :: rs) final

theorem settle_observed_runs (c : Correction) (prior : List ReviewReworkProgress.Run)
    (initial : Copies) (obs : Nat → String → Observation)
    (order : List Nat) (runs : ∀ r ∈ c.published ++ prior, r.id ∈ order)
    (unique : order.Nodup) (nonempty : ∀ run ∈ order, c.taskIDs run ≠ [])
    (distinct : ∀ run ∈ order, (c.taskIDs run).Nodup)
    (ready : ∀ run ∈ order, ∀ id ∈ c.taskIDs run, Ready (initial run id) (obs run id)) :
    ∃ final, Publications c.taskIDs obs initial order final ∧
      ({c with memberCopy := fun run id => enc (final run id)}.settled prior = true) ∧
      ∀ run ∉ order, final run = initial run := by
  suffices each : ∀ (order : List Nat) (s : Copies), order.Nodup →
      (∀ run ∈ order, (c.taskIDs run).Nodup) →
      (∀ run ∈ order, ∀ id ∈ c.taskIDs run, Ready (s run id) (obs run id)) →
      ∃ final, Publications c.taskIDs obs s order final ∧
        (∀ run ∈ order, ∀ id ∈ c.taskIDs run, completeCopy (enc (final run id)) = true) ∧
        (∀ run ∉ order, final run = s run) by
    obtain ⟨final, path, complete, other⟩ := each order initial unique distinct ready
    exact ⟨final, path, List.all_eq_true.mpr fun r hr => by
      simp [Correction.complete, nonempty r.id (runs r hr), List.all_eq_true.mpr (complete r.id (runs r hr))], other⟩
  intro order
  induction order with
  | nil => intro s _ _ _; exact ⟨s, .stop _, by simp, by simp⟩
  | cons run rs ih =>
    intro s unique distinct ready
    obtain ⟨absent, tailUnique⟩ := List.nodup_cons.mp unique
    obtain ⟨t, visits, done, _⟩ := finish_publication (obs run) (c.taskIDs run) (s run)
      (distinct run (by simp)) (ready run (by simp))
    obtain ⟨final, steps, all, other⟩ := ih (saveCopies s run t) tailUnique
      (fun r hr => distinct r (by simp [hr])) fun r hr id hi => by
        simpa [saveCopies, show r ≠ run from fun e => absent (e ▸ hr)] using ready r (by simp [hr]) id hi
    exact ⟨final, .publish visits steps,
      fun r hr => (List.mem_cons.mp hr).elim (fun e => e ▸ by simpa [other run absent, saveCopies] using done) (all r),
      fun r hr => by simp only [List.mem_cons, not_or] at hr; simpa [saveCopies, hr.1] using other r hr.2⟩

def audited := [``select_action, ``finish_publication, ``corrupt_existing_refused, ``settle_observed_runs]

end KanderFormal.Proofs.ReviewCopyProgress
