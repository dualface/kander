import KanderFormal.Machines.ReviewCycle
import KanderFormal.Obligations
import KanderFormal.Proofs.PlanEvidence

namespace KanderFormal.Proofs.ReviewCycle
open KanderFormal Machines.ReviewCycle

private def params : Params := fun _ => 0
def state (seen remember : Bool) : State := [("seen", boolV seen), ("remember", boolV remember)]
def observeCycle (seen remember empty same : Bool) :=
  step machine params (state seen remember) ⟨"observe", [boolV empty, boolV same]⟩

theorem wellTyped : machine.wellTyped = true := by decide
theorem reachable_inv {p : Params} {s : State} (h : Reachable machine p s) : machine.StateConforms p s :=
  (SafetyCert.mk _ (initial_conforms wellTyped)
    (fun _ _ _ _ ok hs => step_preserves_conforms ok hs)).reachable h

theorem observe_cycle (seen remember empty same : Bool) :
    observeCycle seen remember empty same =
      if empty || !seen || same then some (state (seen || !empty) (!seen && !empty)) else none := by
  cases seen <;> cases remember <;> cases empty <;> cases same <;> decide

def covers (bound listed same legacy : Bool) :=
  (run machine params (initial machine params) ⟨"coverage", [bound, listed, same, legacy].map boolV⟩).2

theorem coverage_rule (bound listed same legacy : Bool) :
    covers bound listed same legacy = (if bound then listed && same else legacy) := by
  cases bound <;> cases listed <;> cases same <;> cases legacy <;> decide

/-- Fold raw cycle identities with the generated step. Keep empty sentinel
identity separate from the empty string and from the absence of an anchor. -/
def scan (empty : String) (anchor : Option String) (remember : Bool) : List String → Bool
  | [] => true
  | x :: rest =>
    let next := observeCycle anchor.isSome remember (x == empty) (anchor == some x)
    next.any fun s =>
      scan empty (if lookup "remember" s == some (boolV true) then some x else anchor)
        (lookup "remember" s == some (boolV true)) rest

private theorem keeps (seen remember : Bool) :
    (lookup "remember" (state seen remember) == some (boolV true)) = remember := by
  cases seen <;> cases remember <;> decide

private theorem remembered (seen remember : Bool) :
    lookup "remember" (state seen remember) = some (boolV true) ↔ remember = true := by
  cases seen <;> cases remember <;> decide

theorem scan_iff (empty : String) (anchor : Option String) (remember : Bool) (xs : List String) :
    scan empty anchor remember xs = true ↔
      ∃ sample : String, (∀ a ∈ anchor, sample = a) ∧ ∀ x ∈ xs, x ≠ empty → x = sample := by
  induction xs generalizing anchor remember with
  | nil =>
    cases anchor with
    | none => exact ⟨fun _ => ⟨empty, by simp⟩, fun _ => rfl⟩
    | some a => exact ⟨fun _ => ⟨a, by simp⟩, fun _ => rfl⟩
  | cons x xs ih =>
    cases anchor with
    | none =>
      by_cases e : x = empty
      · subst x
        simpa [scan, observe_cycle, keeps, remembered] using ih none false
      · simp [scan, observe_cycle, keeps, remembered, show (x == empty) = false from Bool.eq_false_iff.mpr (fun h => e (eq_of_beq h)), e, ih]
    | some a =>
      by_cases e : x = empty
      · subst x
        simpa [scan, observe_cycle, keeps, remembered] using ih (some a) false
      · by_cases same : a = x
        · subst a
          simp [scan, observe_cycle, keeps, show (x == empty) = false from Bool.eq_false_iff.mpr (fun h => e (eq_of_beq h)), e, ih]
        · simp [scan, observe_cycle, e, same, Ne.symm same]

structure Snapshot where
  current : String
  empty : String
  transitions : List (String × String)

def observations (s : Snapshot) :=
  s.current :: s.transitions.flatMap fun t => [t.1, t.2]

inductive Role | pmqa | security | pm | qa | csa | hacker deriving DecidableEq

/-- Historical reviewer roles remain distinct through closure. The member
obligation projection folds them into the two production roles. -/
def Role.index : Role → Nat
  | .pmqa | .pm | .qa => 0
  | .security | .csa | .hacker => 1

structure Run where
  id : String
  batch : String
  role : Role
  successful : Bool
  bindings : Option (Nat → Option String)

def runCovers (r : Run) (id : Nat) (s : Snapshot) :=
  match r.bindings with
  | some members =>
    let recorded := members id
    covers true recorded.isSome (recorded == some s.current) false
  | none => covers false false false (scan s.empty none false (observations s))

theorem bound_iff (r : Run) (h : r.bindings = some members) (id : Nat) (s : Snapshot) :
    runCovers r id s = true ↔ members id = some s.current := by
  cases k : members id <;> simp [runCovers, coverage_rule, h, k]

theorem legacy_iff (r : Run) (h : r.bindings = none) (id : Nat) (s : Snapshot) :
    runCovers r id s = true ↔ ∃ sample, ∀ x ∈ observations s, x ≠ s.empty → x = sample := by
  simp [runCovers, coverage_rule, h, scan_iff]

theorem legacy_stale (r : Run) (h : r.bindings = none) (id : Nat) (s : Snapshot)
    (first : a ∈ observations s) (second : b ∈ observations s)
    (ha : a ≠ s.empty) (hb : b ≠ s.empty) (different : a ≠ b) : runCovers r id s = false := by
  apply Bool.eq_false_iff.mpr
  intro ok
  obtain ⟨sample, all⟩ := (legacy_iff r h id s).mp ok
  exact different ((all _ first ha).trans (all _ second hb).symm)

/-- A new review reads the current cycle of every named task when it is
prepared. Other tasks have no binding in that run. -/
def capture (ids : List Nat) (snapshot : Nat → Snapshot) (id : Nat) :=
  if id ∈ ids then some (snapshot id).current else none

theorem fresh_covers {id : Nat} (r : Run) (ids : List Nat) (snap : Nat → Snapshot)
    (captured : r.bindings = some (capture ids snap)) (member : id ∈ ids) :
    runCovers r id (snap id) = true := (bound_iff r captured ..).2 (by simp [capture, member])

structure Conclusions where
  selected : Role → String
  runs : List Run

def Conclusions.source (c : Conclusions) (role : Role) :=
  c.runs.find? (fun r => r.id == c.selected role)

/-- The current-cycle role set persisted by a closure needs an explicit
per-member binding. Legacy eligibility at close consults the execution ledger
and does not manufacture a binding to persist. -/
def explicitCycle (c : Conclusions) (role : Role) (id : Nat) (cycle : String) :=
  let run := c.source role
  let binding := (run.bind Run.bindings).bind fun members => members id
  PlanEvidence.accepts "cycleConclusion" [c.selected role != "", run.isSome,
    binding.getD "" != "", binding.getD "" == cycle]

theorem legacy_has_no_explicit_role {id : Nat} (c : Conclusions) (found : c.source role = some r)
    (legacy : r.bindings = none) : explicitCycle c role id cycle = false := by
  simp [explicitCycle, found, legacy, PlanEvidence.matching_conclusion]

def accepted (c : Conclusions) (batch : String) (roles : List Role) (members : List Nat)
    (snap : Nat → Snapshot) (excluded : Nat → Bool) :=
  roles.all fun role => (c.source role).any fun r =>
    c.selected role != "" && r.batch == batch && r.role == role && r.successful &&
      members.all (fun id => excluded id || runCovers r id (snap id))

/-- The role must name its own successful batch run. A bound run checks its
original member entry. A legacy run checks the current card and both ends
of every execution ledger link. -/
def Current (c : Conclusions) (batch : String) (roles : List Role) (members : List Nat)
    (snap : Nat → Snapshot) (excluded : Nat → Bool) : Prop :=
  ∀ role ∈ roles, ∃ r, c.source role = some r ∧ c.selected role ≠ "" ∧
    r.batch = batch ∧ r.role = role ∧ r.successful = true ∧
    ∀ id ∈ members, excluded id = false →
      match r.bindings with
      | some bindings => bindings id = some (snap id).current
      | none => ∃ sample, ∀ x ∈ observations (snap id), x ≠ (snap id).empty → x = sample

theorem accepted_iff : accepted c batch roles members snap excluded = true ↔
    Current c batch roles members snap excluded := by
  unfold accepted Current
  simp only [List.all_eq_true, Option.any_eq_true, Bool.and_eq_true, bne_iff_ne, beq_iff_eq, Bool.or_eq_true]
  constructor
  · intro all role hr
    obtain ⟨r, eq, ⟨⟨⟨named, same⟩, own⟩, ok⟩, checked⟩ := all role hr
    refine ⟨r, eq, named, same, own, ok, ?_⟩
    intro id hi ex
    have covers := (checked id hi).resolve_left (by simp [ex])
    cases h : r.bindings with
    | none => exact (legacy_iff r h id _).mp covers
    | some bindings => exact (bound_iff r h id _).mp covers
  · intro all role hr
    obtain ⟨r, eq, named, same, own, ok, ids⟩ := all role hr
    refine ⟨r, eq, ⟨⟨⟨named, same⟩, own⟩, ok⟩, ?_⟩
    intro id hi
    cases ex : excluded id with
    | true => exact Or.inl rfl
    | false =>
      right
      have original := ids id hi ex
      cases h : r.bindings with
      | none => exact (legacy_iff r h id _).2 (by simpa [h] using original)
      | some bindings => exact (bound_iff r h id _).2 (by simpa [h] using original)

def audited := [``accepted_iff, ``fresh_covers, ``legacy_has_no_explicit_role, ``wellTyped, ``reachable_inv, ``observe_cycle, ``coverage_rule, ``scan_iff,
  ``bound_iff, ``legacy_iff, ``legacy_stale]

end KanderFormal.Proofs.ReviewCycle
