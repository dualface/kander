import KanderFormal.Machines.FormMigration
import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar

/-! Proofs for the legacy single-file to directory card migration decision-table
kernel (`Machines.FormMigration`) and concrete crash-recovery disk model
covering all 4 `applyMigration` checkpoints, all 5 `rewriteMigrationDocument`
checkpoints, partial `WriteString` prefix appends, the `After == Before` fast
path, original-bytes preservation, finite convergence, and zero-mutation refusal
on tampered/conflicting states.

Trusted computing base (TCB) assumptions outside these theorems:
1. The Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
   `Quot.sound`).
2. The unverified Go/vector emitters in `formal/KanderFormal/Gen/`, compensated
   by exhaustive `depth := 1` differential vector replay (all 142 input tuples)
   and source SHA-256 verification in `scripts/formal-check.sh`.
3. OS/filesystem guarantees in `internal/board/{migration,migration_write,migration_structure}.go`:
   exclusive board lock serialization, atomic same-volume `fs.Rename`,
   `fs.OpenAppendFile` appending at EOF without corrupting existing prefix bytes,
   accurate regular-file reads, and symlink/reparse rejection. -/
namespace KanderFormal.Proofs.FormMigration

open KanderFormal KanderFormal.Machines.FormMigration KanderFormal.Proofs.Scalar

private abbrev M := formMigrationMachine
private def p0 : Params := fun _ => 0

theorem wellTyped : M.wellTyped = true := by decide

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s

theorem init (p : Params) : Inv p (initial M p) :=
  initial_conforms wellTyped p

theorem step_inv (p : Params) (s s' : State) (e : Event)
    (hi : Inv p s) (hstep : step M p s e = some s') : Inv p s' :=
  step_preserves_conforms hi hstep

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

/-! ## Exhaustive decision-table specifications (all 142 combinations) -/

def runApplyDecision (source target stage : Fin 3) (stageHasFile : Bool) : Nat :=
  match lookup "action" (run M p0 (initial M p0) ⟨"applyDecision", [
    enumV source.val, enumV target.val, enumV stage.val, boolV stageHasFile
  ]⟩).1 with
  | some (.scalar (.enum i)) => i
  | _ => 9

def expectedApplyDecision (source target stage : Fin 3) (stageHasFile : Bool) : Nat :=
  if target.val != 0 then
    if source.val != 0 || stage.val != 0 then 9
    else if target.val == 1 then 1 else 9
  else if source.val == 2 then 9
  else if stage.val == 2 then 9
  else if stage.val == 0 then
    if source.val == 1 then 2 else 9
  else if source.val == 1 then
    if stageHasFile then 9 else 3
  else 4

theorem applyDecision_spec (source target stage : Fin 3) (stageHasFile : Bool) :
    runApplyDecision source target stage stageHasFile =
      expectedApplyDecision source target stage stageHasFile := by
  match source, target, stage with
  | ⟨0, _⟩, ⟨0, _⟩, ⟨0, _⟩ | ⟨0, _⟩, ⟨0, _⟩, ⟨1, _⟩ | ⟨0, _⟩, ⟨0, _⟩, ⟨2, _⟩
  | ⟨0, _⟩, ⟨1, _⟩, ⟨0, _⟩ | ⟨0, _⟩, ⟨1, _⟩, ⟨1, _⟩ | ⟨0, _⟩, ⟨1, _⟩, ⟨2, _⟩
  | ⟨0, _⟩, ⟨2, _⟩, ⟨0, _⟩ | ⟨0, _⟩, ⟨2, _⟩, ⟨1, _⟩ | ⟨0, _⟩, ⟨2, _⟩, ⟨2, _⟩
  | ⟨1, _⟩, ⟨0, _⟩, ⟨0, _⟩ | ⟨1, _⟩, ⟨0, _⟩, ⟨1, _⟩ | ⟨1, _⟩, ⟨0, _⟩, ⟨2, _⟩
  | ⟨1, _⟩, ⟨1, _⟩, ⟨0, _⟩ | ⟨1, _⟩, ⟨1, _⟩, ⟨1, _⟩ | ⟨1, _⟩, ⟨1, _⟩, ⟨2, _⟩
  | ⟨1, _⟩, ⟨2, _⟩, ⟨0, _⟩ | ⟨1, _⟩, ⟨2, _⟩, ⟨1, _⟩ | ⟨1, _⟩, ⟨2, _⟩, ⟨2, _⟩
  | ⟨2, _⟩, ⟨0, _⟩, ⟨0, _⟩ | ⟨2, _⟩, ⟨0, _⟩, ⟨1, _⟩ | ⟨2, _⟩, ⟨0, _⟩, ⟨2, _⟩
  | ⟨2, _⟩, ⟨1, _⟩, ⟨0, _⟩ | ⟨2, _⟩, ⟨1, _⟩, ⟨1, _⟩ | ⟨2, _⟩, ⟨1, _⟩, ⟨2, _⟩
  | ⟨2, _⟩, ⟨2, _⟩, ⟨0, _⟩ | ⟨2, _⟩, ⟨2, _⟩, ⟨1, _⟩ | ⟨2, _⟩, ⟨2, _⟩, ⟨2, _⟩ =>
    cases stageHasFile <;> rfl

/-- When `target != absent` and `(source != absent || stage != absent)`,
`applyDecision` returns `conflict` (9) regardless of whether `target` holds
`after` (1) or `other` (2), justifying the Go shell's I/O short-circuit that
skips reading `to/spec.md` (`migration.go:108-111`). -/
theorem applyDecision_target_conflict_io_short_circuit (source stage : Fin 3)
    (stageHasFile : Bool) (h : source.val ≠ 0 ∨ stage.val ≠ 0) :
    runApplyDecision source ⟨1, by decide⟩ stage stageHasFile = 9 ∧
    runApplyDecision source ⟨2, by decide⟩ stage stageHasFile = 9 := by
  rw [applyDecision_spec, applyDecision_spec]
  match source, stage with
  | ⟨0, _⟩, ⟨0, _⟩ => simp at h
  | ⟨0, _⟩, ⟨1, _⟩ | ⟨0, _⟩, ⟨2, _⟩
  | ⟨1, _⟩, ⟨0, _⟩ | ⟨1, _⟩, ⟨1, _⟩ | ⟨1, _⟩, ⟨2, _⟩
  | ⟨2, _⟩, ⟨0, _⟩ | ⟨2, _⟩, ⟨1, _⟩ | ⟨2, _⟩, ⟨2, _⟩ =>
    cases stageHasFile <;> exact ⟨rfl, rfl⟩

def runRewriteDecision (spec rewrite : Fin 4) (original : Fin 3) : Nat :=
  match lookup "action" (run M p0 (initial M p0) ⟨"rewriteDecision", [
    enumV spec.val, enumV rewrite.val, enumV original.val
  ]⟩).1 with
  | some (.scalar (.enum i)) => i
  | _ => 9

def expectedRewriteDecision (spec rewrite : Fin 4) (original : Fin 3) : Nat :=
  if original.val == 2 then 9
  else if spec.val == 2 then
    if rewrite.val != 0 then 9
    else if original.val == 1 then 7 else 1
  else if spec.val == 3 then 9
  else if spec.val == 1 && original.val == 1 then 9
  else if spec.val == 0 && original.val == 0 then 9
  else if rewrite.val == 3 then 9
  else if spec.val == 1 then 5 else 6

theorem rewriteDecision_spec (spec rewrite : Fin 4) (original : Fin 3) :
    runRewriteDecision spec rewrite original =
      expectedRewriteDecision spec rewrite original := by
  match spec, rewrite, original with
  | ⟨0, _⟩, ⟨0, _⟩, ⟨0, _⟩ | ⟨0, _⟩, ⟨0, _⟩, ⟨1, _⟩ | ⟨0, _⟩, ⟨0, _⟩, ⟨2, _⟩
  | ⟨0, _⟩, ⟨1, _⟩, ⟨0, _⟩ | ⟨0, _⟩, ⟨1, _⟩, ⟨1, _⟩ | ⟨0, _⟩, ⟨1, _⟩, ⟨2, _⟩
  | ⟨0, _⟩, ⟨2, _⟩, ⟨0, _⟩ | ⟨0, _⟩, ⟨2, _⟩, ⟨1, _⟩ | ⟨0, _⟩, ⟨2, _⟩, ⟨2, _⟩
  | ⟨0, _⟩, ⟨3, _⟩, ⟨0, _⟩ | ⟨0, _⟩, ⟨3, _⟩, ⟨1, _⟩ | ⟨0, _⟩, ⟨3, _⟩, ⟨2, _⟩
  | ⟨1, _⟩, ⟨0, _⟩, ⟨0, _⟩ | ⟨1, _⟩, ⟨0, _⟩, ⟨1, _⟩ | ⟨1, _⟩, ⟨0, _⟩, ⟨2, _⟩
  | ⟨1, _⟩, ⟨1, _⟩, ⟨0, _⟩ | ⟨1, _⟩, ⟨1, _⟩, ⟨1, _⟩ | ⟨1, _⟩, ⟨1, _⟩, ⟨2, _⟩
  | ⟨1, _⟩, ⟨2, _⟩, ⟨0, _⟩ | ⟨1, _⟩, ⟨2, _⟩, ⟨1, _⟩ | ⟨1, _⟩, ⟨2, _⟩, ⟨2, _⟩
  | ⟨1, _⟩, ⟨3, _⟩, ⟨0, _⟩ | ⟨1, _⟩, ⟨3, _⟩, ⟨1, _⟩ | ⟨1, _⟩, ⟨3, _⟩, ⟨2, _⟩
  | ⟨2, _⟩, ⟨0, _⟩, ⟨0, _⟩ | ⟨2, _⟩, ⟨0, _⟩, ⟨1, _⟩ | ⟨2, _⟩, ⟨0, _⟩, ⟨2, _⟩
  | ⟨2, _⟩, ⟨1, _⟩, ⟨0, _⟩ | ⟨2, _⟩, ⟨1, _⟩, ⟨1, _⟩ | ⟨2, _⟩, ⟨1, _⟩, ⟨2, _⟩
  | ⟨2, _⟩, ⟨2, _⟩, ⟨0, _⟩ | ⟨2, _⟩, ⟨2, _⟩, ⟨1, _⟩ | ⟨2, _⟩, ⟨2, _⟩, ⟨2, _⟩
  | ⟨2, _⟩, ⟨3, _⟩, ⟨0, _⟩ | ⟨2, _⟩, ⟨3, _⟩, ⟨1, _⟩ | ⟨2, _⟩, ⟨3, _⟩, ⟨2, _⟩
  | ⟨3, _⟩, ⟨0, _⟩, ⟨0, _⟩ | ⟨3, _⟩, ⟨0, _⟩, ⟨1, _⟩ | ⟨3, _⟩, ⟨0, _⟩, ⟨2, _⟩
  | ⟨3, _⟩, ⟨1, _⟩, ⟨0, _⟩ | ⟨3, _⟩, ⟨1, _⟩, ⟨1, _⟩ | ⟨3, _⟩, ⟨1, _⟩, ⟨2, _⟩
  | ⟨3, _⟩, ⟨2, _⟩, ⟨0, _⟩ | ⟨3, _⟩, ⟨2, _⟩, ⟨1, _⟩ | ⟨3, _⟩, ⟨2, _⟩, ⟨2, _⟩
  | ⟨3, _⟩, ⟨3, _⟩, ⟨0, _⟩ | ⟨3, _⟩, ⟨3, _⟩, ⟨1, _⟩ | ⟨3, _⟩, ⟨3, _⟩, ⟨2, _⟩ => rfl

def runStagingParentDecision (recordKnown hasMigrations isDirectory : Bool) : Nat :=
  match lookup "action" (run M p0 (initial M p0) ⟨"stagingParentDecision", [
    boolV recordKnown, boolV hasMigrations, boolV isDirectory
  ]⟩).1 with
  | some (.scalar (.enum i)) => i
  | _ => 10

theorem stagingParentDecision_spec (recordKnown hasMigrations isDirectory : Bool) :
    runStagingParentDecision recordKnown hasMigrations isDirectory =
      if recordKnown && hasMigrations && isDirectory then 0 else 10 := by
  cases recordKnown <;> cases hasMigrations <;> cases isDirectory <;> rfl

def runStagingChildDecision (matchesTarget isDirectory recordPrepared : Bool) : Nat :=
  match lookup "action" (run M p0 (initial M p0) ⟨"stagingChildDecision", [
    boolV matchesTarget, boolV isDirectory, boolV recordPrepared
  ]⟩).1 with
  | some (.scalar (.enum i)) => i
  | _ => 9

theorem stagingChildDecision_spec (matchesTarget isDirectory recordPrepared : Bool) :
    runStagingChildDecision matchesTarget isDirectory recordPrepared =
      if matchesTarget && isDirectory && recordPrepared then 0 else 9 := by
  cases matchesTarget <;> cases isDirectory <;> cases recordPrepared <;> rfl

def runWindowDecision (acknowledged needsWindow hasActiveCards : Bool) : Nat :=
  match lookup "action" (run M p0 (initial M p0) ⟨"windowDecision", [
    boolV acknowledged, boolV needsWindow, boolV hasActiveCards
  ]⟩).1 with
  | some (.scalar (.enum i)) => i
  | _ => 11

theorem windowDecision_spec (acknowledged needsWindow hasActiveCards : Bool) :
    runWindowDecision acknowledged needsWindow hasActiveCards =
      if acknowledged || !needsWindow || !hasActiveCards then 0 else 11 := by
  cases acknowledged <;> cases needsWindow <;> cases hasActiveCards <;> rfl

def runStructureDecision (hasProblems hasChanges hasBlocked allHarmlessFiles : Bool) : Nat :=
  match lookup "action" (run M p0 (initial M p0) ⟨"structureDecision", [
    boolV hasProblems, boolV hasChanges, boolV hasBlocked, boolV allHarmlessFiles
  ]⟩).1 with
  | some (.scalar (.enum i)) => i
  | _ => 12

theorem structureDecision_spec (hasProblems hasChanges hasBlocked allHarmlessFiles : Bool) :
    runStructureDecision hasProblems hasChanges hasBlocked allHarmlessFiles =
      if !hasProblems then 0
      else if !hasChanges && !hasBlocked && allHarmlessFiles then 8
      else 12 := by
  cases hasProblems <;> cases hasChanges <;> cases hasBlocked <;> cases allHarmlessFiles <;> rfl

/-! ## Concrete disk model for `applyMigration` (4 checkpoints) + `rewriteMigrationDocument` (5 checkpoints + partial prefix) -/

/-- Contents of `control/migrations/<op>/<task>/` when present. -/
structure StageDir where
  spec : Option (List Char)
  rewrite : Option (List Char)
  original : Option (List Char)
  hasForeign : Bool
  deriving DecidableEq

/-- Concrete filesystem slice for one `FormMigration` item (`from`, `to`, `stage`). -/
structure MigrationDisk where
  source : Option (List Char)
  target : Option (List Char)
  stage : Option StageDir
  deriving DecidableEq

def initialMigrationDisk (before : List Char) : MigrationDisk where
  source := some before
  target := none
  stage := none

def finalMigrationDisk (after : List Char) : MigrationDisk where
  source := none
  target := some after
  stage := none

/-- Exact shell projection of `source`, `target`, `stage`, `stageHasFile`, and
the three staging files into `FormMigration` enums. Crucially, `projectSpec`
tests `bytes == after` BEFORE `bytes == before`, preserving the `After == Before`
fast path (`migration_write.go:48`). -/
def projectSource (before : List Char) : Option (List Char) → Fin 3
  | none => ⟨0, by decide⟩
  | some b => if b == before then ⟨1, by decide⟩ else ⟨2, by decide⟩

def projectTarget (after : List Char) : Option (List Char) → Fin 3
  | none => ⟨0, by decide⟩
  | some b => if b == after then ⟨1, by decide⟩ else ⟨2, by decide⟩

def projectStage : Option StageDir → Fin 3
  | none => ⟨0, by decide⟩
  | some st => if st.hasForeign then ⟨2, by decide⟩ else ⟨1, by decide⟩

def projectStageHasFile : Option StageDir → Bool
  | none => false
  | some st => st.spec.isSome || st.rewrite.isSome || st.original.isSome

def projectSpec (before after : List Char) : Option (List Char) → Fin 4
  | none => ⟨0, by decide⟩
  | some b =>
    if b == after then ⟨2, by decide⟩
    else if b == before then ⟨1, by decide⟩
    else ⟨3, by decide⟩

def projectRewrite (after : List Char) : Option (List Char) → Fin 4
  | none => ⟨0, by decide⟩
  | some b =>
    if b == after then ⟨2, by decide⟩
    else if List.isPrefixOf b after then ⟨1, by decide⟩
    else ⟨3, by decide⟩

def projectOrig (before : List Char) : Option (List Char) → Fin 3
  | none => ⟨0, by decide⟩
  | some b => if b == before then ⟨1, by decide⟩ else ⟨2, by decide⟩

/-- One fine-grained atomic step driven by `FormMigration` (`applyDecision` and
`rewriteDecision`). Every checkpoint of `applyMigration` (4 checkpoints:
`migration-stage`, `migration-source`, `migration-size`, `migration-publish`)
and `rewriteMigrationDocument` (5 checkpoints: `migration-write-created`,
`migration-write-synced`, `migration-original-saved`, `migration-write-published`,
`migration-original-removed`) appears as a distinct boundary between steps.
Partial `WriteString` interruptions are modeled separately in `MigrationStep`. -/
def atomicStep (before after : List Char) (d : MigrationDisk) : Option MigrationDisk :=
  let act := runApplyDecision
    (projectSource before d.source)
    (projectTarget after d.target)
    (projectStage d.stage)
    (projectStageHasFile d.stage)
  match act with
  | 1 => some d -- done (already published at target)
  | 2 => some { d with stage := some ⟨none, none, none, false⟩ } -- createStage -> "migration-stage"
  | 3 => -- moveSource -> "migration-source"
    match d.stage with
    | some st => some { d with source := none, stage := some { st with spec := d.source } }
    | none => none
  | 4 => -- rewrite stage via rewriteDecision
    match d.stage with
    | none => none
    | some st =>
      let ract := runRewriteDecision
        (projectSpec before after st.spec)
        (projectRewrite after st.rewrite)
        (projectOrig before st.original)
      match ract with
      | 1 => -- rewrite done -> "migration-size" -> rename stage to target ("migration-publish")
        some { source := none, target := st.spec, stage := none }
      | 7 => -- removeOriginal -> "migration-original-removed"
        some { d with stage := some { st with original := none } }
      | 5 => -- appendAndSave: step by step (create/sync rewrite, then save spec -> original)
        match st.rewrite with
        | none =>
          -- OpenAppendFile creates empty rewrite ("migration-write-created")
          some { d with stage := some { st with rewrite := some [] } }
        | some rw =>
          if rw == after then
            -- rewrite already fullAfter -> rename spec -> original ("migration-original-saved")
            some { d with stage := some { st with spec := none, original := st.spec } }
          else
            -- append remainder of after -> fullAfter ("migration-write-synced")
            some { d with stage := some { st with rewrite := some after } }
      | 6 => -- appendAndPublish: ensure rewrite is fullAfter, then rename rewrite -> spec
        match st.rewrite with
        | none =>
          some { d with stage := some { st with rewrite := some [] } }
        | some rw =>
          if rw == after then
            -- rename rewrite -> spec ("migration-write-published")
            some { d with stage := some { st with spec := some after, rewrite := none } }
          else
            -- finish appending remainder -> fullAfter ("migration-write-synced")
            some { d with stage := some { st with rewrite := some after } }
      | _ => none
  | _ => none

/-- Non-deterministic execution relation with arbitrary crashes/restarts and
partial `WriteString` prefix appends (`rw' = rw ++ chunk` where `rw'` is any
prefix of `after`) whenever `rewriteDecision` enters `appendAndSave` (5) or
`appendAndPublish` (6). -/
inductive MigrationStep (before after : List Char) : MigrationDisk → MigrationDisk → Prop where
  | exec {d d'} : atomicStep before after d = some d' → MigrationStep before after d d'
  | crashRestart (d) : MigrationStep before after d d
  | partialAppend {d st rw'} :
      runApplyDecision (projectSource before d.source) (projectTarget after d.target)
        (projectStage d.stage) (projectStageHasFile d.stage) = 4 →
      d.stage = some st →
      (runRewriteDecision (projectSpec before after st.spec) (projectRewrite after st.rewrite)
        (projectOrig before st.original) = 5 ∨
       runRewriteDecision (projectSpec before after st.spec) (projectRewrite after st.rewrite)
        (projectOrig before st.original) = 6) →
      List.isPrefixOf rw' after = true →
      MigrationStep before after d { d with stage := some { st with rewrite := some rw' } }

/-- Multi-step reflexive-transitive trace over any step relation. -/
inductive StepTrace {α : Type} (R : α → α → Prop) : α → α → Prop where
  | nil (a) : StepTrace R a a
  | cons {a b c} : R a b → StepTrace R b c → StepTrace R a c

theorem StepTrace.preserve {α : Type} {R : α → α → Prop} {P : α → Prop}
    {a b : α} (tr : StepTrace R a b) (hstep : ∀ x y, P x → R x y → P y) (ha : P a) : P b := by
  induction tr with
  | nil _ => exact ha
  | cons h _ ih => exact ih (hstep _ _ ha h)

/-- Deterministic recovery loop with bounded fuel `n` driven by `atomicStep`. -/
def recoverMigration (before after : List Char) : Nat → MigrationDisk → Option MigrationDisk
  | 0, d => some d
  | n + 1, d =>
    if d == finalMigrationDisk after then some d
    else
      match atomicStep before after d with
      | none => none
      | some d' => recoverMigration before after n d'

/-- Exact set of valid reachable cuts across all 4 `applyMigration` checkpoints,
all 5 `rewriteMigrationDocument` checkpoints, arbitrary partial `WriteString`
prefixes, and both `before = after` (fast path) and `before ≠ after` cases. -/
def ValidCut (before after : List Char) (d : MigrationDisk) : Prop :=
  d = { source := some before, target := none, stage := none } ∨
  d = { source := some before, target := none, stage := some ⟨none, none, none, false⟩ } ∨
  d = { source := none, target := none, stage := some ⟨some before, none, none, false⟩ } ∨
  (before ≠ after ∧ ∃ rw, List.isPrefixOf rw after = true ∧
    d = { source := none, target := none, stage := some ⟨some before, some rw, none, false⟩ }) ∨
  (before ≠ after ∧ ∃ rw, List.isPrefixOf rw after = true ∧
    d = { source := none, target := none, stage := some ⟨none, some rw, some before, false⟩ }) ∨
  (before ≠ after ∧
    d = { source := none, target := none, stage := some ⟨some after, none, some before, false⟩ }) ∨
  d = { source := none, target := none, stage := some ⟨some after, none, none, false⟩ } ∨
  d = { source := none, target := some after, stage := none }

/-- Original-bytes preservation invariant: at every cut, either the original
`before` bytes still exist intact on disk (`source`, `stage.spec`, or
`stage.original`), OR the complete replacement `after` has already been durably
published (`stage.spec = some after` or `target = some after`). -/
def OriginalBytesSafe (before after : List Char) (d : MigrationDisk) : Prop :=
  d.source = some before ∨
  (∃ st, d.stage = some st ∧ (st.spec = some before ∨ st.original = some before ∨ st.spec = some after)) ∨
  d.target = some after

private theorem validCut_original_safe {before after : List Char} {d : MigrationDisk}
    (h : ValidCut before after d) : OriginalBytesSafe before after d := by
  rcases h with rfl | rfl | rfl | ⟨_, rw, _, rfl⟩ | ⟨_, rw, _, rfl⟩ | ⟨_, rfl⟩ | rfl | rfl
  · exact Or.inl rfl
  · exact Or.inl rfl
  · exact Or.inr (Or.inl ⟨_, rfl, Or.inl rfl⟩)
  · exact Or.inr (Or.inl ⟨_, rfl, Or.inl rfl⟩)
  · exact Or.inr (Or.inl ⟨_, rfl, Or.inr (Or.inl rfl)⟩)
  · exact Or.inr (Or.inl ⟨_, rfl, Or.inr (Or.inl rfl)⟩)
  · exact Or.inr (Or.inl ⟨_, rfl, Or.inr (Or.inr rfl)⟩)
  · exact Or.inr (Or.inr rfl)

private theorem atomicStep_initial (before after : List Char) :
    atomicStep before after { source := some before, target := none, stage := none } =
      some { source := some before, target := none, stage := some ⟨none, none, none, false⟩ } := by
  simp [atomicStep, projectSource, projectTarget, projectStage, projectStageHasFile,
    applyDecision_spec, expectedApplyDecision]

private theorem atomicStep_emptyStage (before after : List Char) :
    atomicStep before after { source := some before, target := none, stage := some ⟨none, none, none, false⟩ } =
      some { source := none, target := none, stage := some ⟨some before, none, none, false⟩ } := by
  simp [atomicStep, projectSource, projectTarget, projectStage, projectStageHasFile,
    applyDecision_spec, expectedApplyDecision]

private theorem atomicStep_specAfter_noOrig (before after : List Char) :
    atomicStep before after { source := none, target := none, stage := some ⟨some after, none, none, false⟩ } =
      some { source := none, target := some after, stage := none } := by
  simp [atomicStep, projectSource, projectTarget, projectStage, projectStageHasFile,
    projectSpec, projectRewrite, projectOrig, applyDecision_spec, expectedApplyDecision,
    rewriteDecision_spec, expectedRewriteDecision]

private theorem atomicStep_specBefore_ne (before after : List Char) (hne : before ≠ after) :
    atomicStep before after { source := none, target := none, stage := some ⟨some before, none, none, false⟩ } =
      some { source := none, target := none, stage := some ⟨some before, some [], none, false⟩ } := by
  have hb : (before == after) = false := beq_false_of_ne hne
  simp [atomicStep, projectSource, projectTarget, projectStage, projectStageHasFile,
    projectSpec, projectRewrite, projectOrig, applyDecision_spec, expectedApplyDecision,
    rewriteDecision_spec, expectedRewriteDecision, hb]

private theorem atomicStep_specBefore_rw (before after rw : List Char) (hne : before ≠ after)
    (hpref : List.isPrefixOf rw after = true) :
    atomicStep before after { source := none, target := none, stage := some ⟨some before, some rw, none, false⟩ } =
      some (if rw = after then
        { source := none, target := none, stage := some ⟨none, some rw, some before, false⟩ }
      else
        { source := none, target := none, stage := some ⟨some before, some after, none, false⟩ }) := by
  have hb : (before == after) = false := beq_false_of_ne hne
  by_cases heq : rw = after
  · subst heq
    simp [atomicStep, projectSource, projectTarget, projectStage, projectStageHasFile,
      projectSpec, projectRewrite, projectOrig, applyDecision_spec, expectedApplyDecision,
      rewriteDecision_spec, expectedRewriteDecision, hb]
  · have hrw : (rw == after) = false := beq_false_of_ne heq
    simp [atomicStep, projectSource, projectTarget, projectStage, projectStageHasFile,
      projectSpec, projectRewrite, projectOrig, applyDecision_spec, expectedApplyDecision,
      rewriteDecision_spec, expectedRewriteDecision, hb, hrw, hpref, heq]

private theorem atomicStep_origSaved_rw (before after rw : List Char) (hne : before ≠ after)
    (hpref : List.isPrefixOf rw after = true) :
    atomicStep before after { source := none, target := none, stage := some ⟨none, some rw, some before, false⟩ } =
      some (if rw = after then
        { source := none, target := none, stage := some ⟨some after, none, some before, false⟩ }
      else
        { source := none, target := none, stage := some ⟨none, some after, some before, false⟩ }) := by
  by_cases heq : rw = after
  · subst heq
    simp [atomicStep, projectSource, projectTarget, projectStage, projectStageHasFile,
      projectSpec, projectRewrite, projectOrig, applyDecision_spec, expectedApplyDecision,
      rewriteDecision_spec, expectedRewriteDecision]
  · have hrw : (rw == after) = false := beq_false_of_ne heq
    simp [atomicStep, projectSource, projectTarget, projectStage, projectStageHasFile,
      projectSpec, projectRewrite, projectOrig, applyDecision_spec, expectedApplyDecision,
      rewriteDecision_spec, expectedRewriteDecision, hrw, hpref, heq]

private theorem atomicStep_published_withOrig (before after : List Char) :
    atomicStep before after { source := none, target := none, stage := some ⟨some after, none, some before, false⟩ } =
      some { source := none, target := none, stage := some ⟨some after, none, none, false⟩ } := by
  simp [atomicStep, projectSource, projectTarget, projectStage, projectStageHasFile,
    projectSpec, projectRewrite, projectOrig, applyDecision_spec, expectedApplyDecision,
    rewriteDecision_spec, expectedRewriteDecision]

private theorem atomicStep_final (before after : List Char) :
    atomicStep before after { source := none, target := some after, stage := none } =
      some { source := none, target := some after, stage := none } := by
  simp [atomicStep, projectSource, projectTarget, projectStage, projectStageHasFile,
    applyDecision_spec, expectedApplyDecision]

private theorem list_isPrefixOf_refl (xs : List Char) : List.isPrefixOf xs xs = true := by
  induction xs with
  | nil => rfl
  | cons x xs ih => simp [List.isPrefixOf, ih]

private theorem list_isPrefixOf_nil (xs : List Char) : List.isPrefixOf [] xs = true := by
  cases xs <;> rfl

private theorem validCut_closed {before after : List Char} {d d' : MigrationDisk}
    (hcut : ValidCut before after d) (hstep : MigrationStep before after d d') :
    ValidCut before after d' := by
  cases hstep with
  | crashRestart => exact hcut
  | exec hex =>
    rcases hcut with rfl | rfl | rfl | ⟨hne, rw, hpref, rfl⟩ | ⟨hne, rw, hpref, rfl⟩ | ⟨hne, rfl⟩ | rfl | rfl
    · rw [atomicStep_initial] at hex; cases hex; exact Or.inr (Or.inl rfl)
    · rw [atomicStep_emptyStage] at hex; cases hex; exact Or.inr (Or.inr (Or.inl rfl))
    · by_cases heq : before = after
      · subst heq
        rw [atomicStep_specAfter_noOrig] at hex; cases hex
        exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr rfl))))))
      · rw [atomicStep_specBefore_ne before after heq] at hex; cases hex
        exact Or.inr (Or.inr (Or.inr (Or.inl ⟨heq, [], list_isPrefixOf_nil after, rfl⟩)))
    · rw [atomicStep_specBefore_rw before after rw hne hpref] at hex
      cases hex
      by_cases heq : rw = after
      · simp only [heq, ↓reduceIte]
        exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inl ⟨hne, after, list_isPrefixOf_refl after, rfl⟩))))
      · simp only [heq, ↓reduceIte]
        exact Or.inr (Or.inr (Or.inr (Or.inl ⟨hne, after, list_isPrefixOf_refl after, rfl⟩)))
    · rw [atomicStep_origSaved_rw before after rw hne hpref] at hex
      cases hex
      by_cases heq : rw = after
      · simp only [heq, ↓reduceIte]
        exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl ⟨hne, rfl⟩)))))
      · simp only [heq, ↓reduceIte]
        exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inl ⟨hne, after, list_isPrefixOf_refl after, rfl⟩))))
    · rw [atomicStep_published_withOrig] at hex; cases hex
      exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl rfl))))))
    · rw [atomicStep_specAfter_noOrig] at hex; cases hex
      exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr rfl))))))
    · rw [atomicStep_final] at hex; cases hex
      exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr rfl))))))
  | partialAppend happ hst hrw hpref' =>
    rcases hcut with rfl | rfl | rfl | ⟨hne, rw, hpref, rfl⟩ | ⟨hne, rw, hpref, rfl⟩ | ⟨hne, rfl⟩ | rfl | rfl
    · cases hst
    · simp [projectSource, projectTarget, projectStage, projectStageHasFile,
        applyDecision_spec, expectedApplyDecision] at happ
    · cases hst
      by_cases heq : before = after
      · subst heq
        simp [projectSpec, projectRewrite, projectOrig, rewriteDecision_spec,
          expectedRewriteDecision] at hrw
      · exact Or.inr (Or.inr (Or.inr (Or.inl ⟨heq, _, hpref', rfl⟩)))
    · cases hst
      exact Or.inr (Or.inr (Or.inr (Or.inl ⟨hne, _, hpref', rfl⟩)))
    · cases hst
      exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inl ⟨hne, _, hpref', rfl⟩))))
    · cases hst
      simp [projectSpec, projectRewrite, projectOrig, rewriteDecision_spec,
        expectedRewriteDecision] at hrw
    · cases hst
      simp [projectSpec, projectRewrite, projectOrig, rewriteDecision_spec,
        expectedRewriteDecision] at hrw
    · cases hst

private theorem ne_final_of_target_none {d : MigrationDisk} {after : List Char}
    (ht : d.target = none) : (d == finalMigrationDisk after) = false := by
  apply beq_false_of_ne
  intro h
  have := congrArg MigrationDisk.target h
  simp [ht, finalMigrationDisk] at this

private theorem validCut_reaches_final {before after : List Char} {d : MigrationDisk}
    (hcut : ValidCut before after d) :
    recoverMigration before after 9 d = some (finalMigrationDisk after) := by
  have hfin : ∀ k, recoverMigration before after k (finalMigrationDisk after) = some (finalMigrationDisk after) := by
    intro k; cases k <;> simp [recoverMigration]
  have h7 : ∀ k ≥ 1, recoverMigration before after k
      { source := none, target := none, stage := some ⟨some after, none, none, false⟩ } =
      some (finalMigrationDisk after) := by
    intro k hk; cases k with
    | zero => omega
    | succ m =>
      have hne := ne_final_of_target_none (d := { source := none, target := none, stage := some ⟨some after, none, none, false⟩ }) (after := after) rfl
      rw [recoverMigration, hne]; simp only [Bool.false_eq_true, ↓reduceIte, atomicStep_specAfter_noOrig]
      exact hfin m
  have h6 : ∀ k ≥ 2, recoverMigration before after k
      { source := none, target := none, stage := some ⟨some after, none, some before, false⟩ } =
      some (finalMigrationDisk after) := by
    intro k hk; cases k with
    | zero => omega
    | succ m =>
      have hne := ne_final_of_target_none (d := { source := none, target := none, stage := some ⟨some after, none, some before, false⟩ }) (after := after) rfl
      simp [recoverMigration, hne, atomicStep_published_withOrig, h7 m (by omega)]
  have h5full : ∀ k ≥ 3, before ≠ after → recoverMigration before after k
      { source := none, target := none, stage := some ⟨none, some after, some before, false⟩ } =
      some (finalMigrationDisk after) := by
    intro k hk hne; cases k with
    | zero => omega
    | succ m =>
      have hneF := ne_final_of_target_none (d := { source := none, target := none, stage := some ⟨none, some after, some before, false⟩ }) (after := after) rfl
      simp [recoverMigration, hneF, atomicStep_origSaved_rw before after after hne (list_isPrefixOf_refl after),
        h6 m (by omega)]
  have h5 : ∀ k ≥ 4, before ≠ after → ∀ rw, List.isPrefixOf rw after = true →
      recoverMigration before after k
        { source := none, target := none, stage := some ⟨none, some rw, some before, false⟩ } =
      some (finalMigrationDisk after) := by
    intro k hk hne rw hpref; cases k with
    | zero => omega
    | succ m =>
      have hneF := ne_final_of_target_none (d := { source := none, target := none, stage := some ⟨none, some rw, some before, false⟩ }) (after := after) rfl
      rw [recoverMigration, hneF]; simp only [Bool.false_eq_true, ↓reduceIte,
        atomicStep_origSaved_rw before after rw hne hpref]
      split
      · exact h6 m (by omega)
      · exact h5full m (by omega) hne
  have h4full : ∀ k ≥ 5, before ≠ after → recoverMigration before after k
      { source := none, target := none, stage := some ⟨some before, some after, none, false⟩ } =
      some (finalMigrationDisk after) := by
    intro k hk hne; cases k with
    | zero => omega
    | succ m =>
      have hneF := ne_final_of_target_none (d := { source := none, target := none, stage := some ⟨some before, some after, none, false⟩ }) (after := after) rfl
      simp [recoverMigration, hneF, atomicStep_specBefore_rw before after after hne (list_isPrefixOf_refl after),
        h5full m (by omega) hne]
  have h4 : ∀ k ≥ 6, before ≠ after → ∀ rw, List.isPrefixOf rw after = true →
      recoverMigration before after k
        { source := none, target := none, stage := some ⟨some before, some rw, none, false⟩ } =
      some (finalMigrationDisk after) := by
    intro k hk hne rw hpref; cases k with
    | zero => omega
    | succ m =>
      have hneF := ne_final_of_target_none (d := { source := none, target := none, stage := some ⟨some before, some rw, none, false⟩ }) (after := after) rfl
      rw [recoverMigration, hneF]; simp only [Bool.false_eq_true, ↓reduceIte,
        atomicStep_specBefore_rw before after rw hne hpref]
      split
      · rename_i heq; subst heq; exact h5full m (by omega) hne
      · exact h4full m (by omega) hne
  have h3 : ∀ k ≥ 7, recoverMigration before after k
      { source := none, target := none, stage := some ⟨some before, none, none, false⟩ } =
      some (finalMigrationDisk after) := by
    intro k hk; cases k with
    | zero => omega
    | succ m =>
      by_cases heq : before = after
      · subst heq
        exact h7 (m + 1) (by omega)
      · have hneF := ne_final_of_target_none (d := { source := none, target := none, stage := some ⟨some before, none, none, false⟩ }) (after := after) rfl
        rw [recoverMigration, hneF]; simp only [Bool.false_eq_true, ↓reduceIte,
          atomicStep_specBefore_ne before after heq]
        exact h4 m (by omega) heq [] (list_isPrefixOf_nil after)
  have h2 : ∀ k ≥ 8, recoverMigration before after k
      { source := some before, target := none, stage := some ⟨none, none, none, false⟩ } =
      some (finalMigrationDisk after) := by
    intro k hk; cases k with
    | zero => omega
    | succ m =>
      have hneF := ne_final_of_target_none (d := { source := some before, target := none, stage := some ⟨none, none, none, false⟩ }) (after := after) rfl
      rw [recoverMigration, hneF]; simp only [Bool.false_eq_true, ↓reduceIte, atomicStep_emptyStage]
      exact h3 m (by omega)
  rcases hcut with rfl | rfl | rfl | ⟨hne, rw, hpref, rfl⟩ | ⟨hne, rw, hpref, rfl⟩ | ⟨hne, rfl⟩ | rfl | rfl
  · have hneF := ne_final_of_target_none (d := { source := some before, target := none, stage := none }) (after := after) rfl
    rw [recoverMigration, hneF]; simp only [Bool.false_eq_true, ↓reduceIte, atomicStep_initial]
    exact h2 8 (by decide)
  · exact h2 9 (by decide)
  · exact h3 9 (by decide)
  · exact h4 9 (by decide) hne rw hpref
  · exact h5 9 (by decide) hne rw hpref
  · exact h6 9 (by decide)
  · exact h7 9 (by decide)
  · exact hfin 9

/-- Original-bytes preservation theorem: across any trace of `applyMigration`
steps, `rewriteMigrationDocument` steps, partial `WriteString` prefix appends,
and arbitrary crashes/restarts from `initialMigrationDisk before`, original
bytes are never lost before complete `after` bytes are durably published. -/
theorem original_bytes_never_lost (before after : List Char) {d : MigrationDisk}
    (tr : StepTrace (MigrationStep before after) (initialMigrationDisk before) d) :
    OriginalBytesSafe before after d :=
  validCut_original_safe (tr.preserve (fun _ _ hc hs => validCut_closed hc hs) (Or.inl rfl))

/-- Convergence theorem: from any reachable crash cut (covering all 4
`applyMigration` checkpoints, all 5 `rewriteMigrationDocument` checkpoints,
partial prefix writes, and the `After == Before` fast path), restarting
`FormMigration`-driven recovery finishes in at most 9 atomic steps to the
exact target directory card state `finalMigrationDisk after`. -/
theorem every_reachable_cut_converges (before after : List Char) {d : MigrationDisk}
    (tr : StepTrace (MigrationStep before after) (initialMigrationDisk before) d) :
    recoverMigration before after 9 d = some (finalMigrationDisk after) :=
  validCut_reaches_final (tr.preserve (fun _ _ hc hs => validCut_closed hc hs) (Or.inl rfl))

/-- Fast-path theorem: when `before = after`, once `source` is moved into
`stage/spec.md`, `rewriteDecision` immediately returns `done` (1) without
creating `spec.write-<op>` or `spec.original-<op>`, publishing `stage → target`
in one step. -/
theorem after_eq_before_fast_path (doc : List Char) :
    let staged : MigrationDisk := { source := none, target := none, stage := some ⟨some doc, none, none, false⟩ }
    runRewriteDecision (projectSpec doc doc (some doc)) (projectRewrite doc none) (projectOrig doc none) = 1 ∧
    atomicStep doc doc staged = some (finalMigrationDisk doc) := by
  refine ⟨?_, atomicStep_specAfter_noOrig doc doc⟩
  simp [projectSpec, projectRewrite, projectOrig, rewriteDecision_spec, expectedRewriteDecision]

/-- Fail-closed zero-mutation refusal on tampered, duplicate, foreign-entry, or
corrupted-prefix disk states: `atomicStep` returns `none` (zero mutation). -/
theorem tampered_or_duplicate_refused_zero_mutation (before after bad : List Char) :
    (bad ≠ before →
      atomicStep before after { source := some bad, target := none, stage := none } = none) ∧
    (bad ≠ after →
      atomicStep before after { source := none, target := some bad, stage := none } = none) ∧
    (∀ t, atomicStep before after { source := some before, target := some t, stage := none } = none) ∧
    (∀ st, atomicStep before after { source := none, target := some after, stage := some st } = none) ∧
    (∀ s r o, atomicStep before after { source := none, target := none, stage := some ⟨s, r, o, true⟩ } = none) ∧
    (List.isPrefixOf bad after = false → before ≠ after →
      atomicStep before after { source := none, target := none, stage := some ⟨some before, some bad, none, false⟩ } = none) ∧
    (bad ≠ before →
      atomicStep before after { source := none, target := none, stage := some ⟨some before, none, some bad, false⟩ } = none) := by
  refine ⟨?_, ?_, ?_, ?_, ?_, ?_, ?_⟩
  · intro hne
    have hb : (bad == before) = false := beq_false_of_ne hne
    simp [atomicStep, projectSource, projectTarget, projectStage, projectStageHasFile,
      applyDecision_spec, expectedApplyDecision, hb]
  · intro hne
    have ha : (bad == after) = false := beq_false_of_ne hne
    simp [atomicStep, projectSource, projectTarget, projectStage, projectStageHasFile,
      applyDecision_spec, expectedApplyDecision, ha]
  · intro t
    by_cases ht : t = after
    · subst ht
      simp [atomicStep, projectSource, projectTarget, projectStage, projectStageHasFile,
        applyDecision_spec, expectedApplyDecision]
    · have htb : (t == after) = false := beq_false_of_ne ht
      simp [atomicStep, projectSource, projectTarget, projectStage, projectStageHasFile,
        applyDecision_spec, expectedApplyDecision, htb]
  · intro st
    cases hfor : st.hasForeign <;> cases hhf : projectStageHasFile (some st) <;>
      simp [atomicStep, projectSource, projectTarget, projectStage,
        applyDecision_spec, expectedApplyDecision, hfor, hhf]
  · intro s r o
    cases hhf : projectStageHasFile (some ⟨s, r, o, true⟩) <;>
      simp [atomicStep, projectSource, projectTarget, projectStage,
        applyDecision_spec, expectedApplyDecision, hhf]
  · intro hnp hne
    have hna : bad ≠ after := by
      intro h; subst h; rw [list_isPrefixOf_refl] at hnp; cases hnp
    have hb : (before == after) = false := beq_false_of_ne hne
    have hba : (bad == after) = false := beq_false_of_ne hna
    simp [atomicStep, projectSource, projectTarget, projectStage, projectStageHasFile,
      projectSpec, projectRewrite, projectOrig, applyDecision_spec, expectedApplyDecision,
      rewriteDecision_spec, expectedRewriteDecision, hb, hba, hnp]
    rfl
  · intro hne
    have hb : (bad == before) = false := beq_false_of_ne hne
    by_cases heq : before = after
    · subst heq
      simp [atomicStep, projectSource, projectTarget, projectStage, projectStageHasFile,
        projectSpec, projectRewrite, projectOrig, applyDecision_spec, expectedApplyDecision,
        rewriteDecision_spec, expectedRewriteDecision, hb]
    · have hba : (before == after) = false := beq_false_of_ne heq
      simp [atomicStep, projectSource, projectTarget, projectStage, projectStageHasFile,
        projectSpec, projectRewrite, projectOrig, applyDecision_spec, expectedApplyDecision,
        rewriteDecision_spec, expectedRewriteDecision, hb, hba]

theorem StepTrace.single {α : Type} {R : α → α → Prop} {a b : α} (h : R a b) : StepTrace R a b :=
  StepTrace.cons h (StepTrace.nil b)

theorem StepTrace.trans {α : Type} {R : α → α → Prop} {a b c : α}
    (h1 : StepTrace R a b) (h2 : StepTrace R b c) : StepTrace R a c := by
  induction h1 with
  | nil _ => exact h2
  | cons hs _ ih => exact StepTrace.cons hs (ih h2)

/-- Lifting lemma: whenever `recoverMigration` succeeds from `d` to `d'`, there
exists an explicit finite `StepTrace (MigrationStep before after) d d'`. -/
theorem recoverMigration_stepTrace (before after : List Char) :
    ∀ (budget : Nat) {d d' : MigrationDisk},
      recoverMigration before after budget d = some d' →
      StepTrace (MigrationStep before after) d d'
  | 0, d, d', h => by
    simp [recoverMigration] at h
    subst h
    exact StepTrace.nil d
  | budget + 1, d, d', h => by
    unfold recoverMigration at h
    cases hfin : (d == finalMigrationDisk after) with
    | true =>
      simp [hfin] at h
      subst h
      exact StepTrace.nil d
    | false =>
      simp only [hfin, Bool.false_eq_true, ↓reduceIte] at h
      cases hstep : atomicStep before after d with
      | none => simp [hstep] at h
      | some mid =>
        simp only [hstep] at h
        exact StepTrace.cons (MigrationStep.exec hstep)
          (recoverMigration_stepTrace before after budget h)

/-! ## Record path admission (`validateRecord` / `validateMigration`) -/

/-- Concrete admission predicates verified by `validateRecord` and
`validateMigration` (`internal/board/recovery.go:20-52`, `migration.go:183-214`)
before any migration filesystem write runs. -/
structure MigrationPathSpec where
  fromSafe        : Bool
  toSafe          : Bool
  pairMatches     : Bool
  writeNamesValid : Bool
  recordIDValid   : Bool
  afterExpected   : Bool
  deriving DecidableEq

def MigrationPathSpec.admitted (spec : MigrationPathSpec) : Bool :=
  spec.fromSafe && spec.toSafe && spec.pairMatches &&
    spec.writeNamesValid && spec.recordIDValid && spec.afterExpected

/-- Guarded disk step modeling `applyRecordWithCheckpoint`: path and record
admission (`spec.admitted = true`) strictly precedes any `MigrationStep` write. -/
def ValidatedMigrationStep (spec : MigrationPathSpec) (before after : List Char)
    (d d' : MigrationDisk) : Prop :=
  spec.admitted = true ∧ MigrationStep before after d d'

/-- Guarded recovery entry modeling `validateRecord` followed by `applyMigration`. -/
def applyValidatedMigration (spec : MigrationPathSpec) (before after : List Char)
    (budget : Nat) (d : MigrationDisk) : Option MigrationDisk :=
  if !spec.admitted then none else recoverMigration before after budget d

/-- Out-of-bounds or malformed migration record refusal with zero mutation:
if ANY path-safety or record-admission check fails (`fromSafe`, `toSafe`,
`pairMatches`, `writeNamesValid`, `recordIDValid`, or `afterExpected`), no
first migration write can execute, every trace leaves the disk unchanged, and
`applyValidatedMigration` returns `none`. -/
theorem out_of_bounds_migration_refused_zero_mutation (spec : MigrationPathSpec)
    (before after : List Char)
    (hbad : spec.fromSafe = false ∨ spec.toSafe = false ∨ spec.pairMatches = false ∨
      spec.writeNamesValid = false ∨ spec.recordIDValid = false ∨ spec.afterExpected = false) :
    (∀ d d', ¬ ValidatedMigrationStep spec before after d d') ∧
    (∀ d d', StepTrace (ValidatedMigrationStep spec before after) d d' → d' = d) ∧
    (∀ budget d, applyValidatedMigration spec before after budget d = none) := by
  have hna : spec.admitted = false := by
    rcases hbad with h | h | h | h | h | h <;> simp [MigrationPathSpec.admitted, h]
  have hno : ∀ d d', ¬ ValidatedMigrationStep spec before after d d' := by
    intro d d' ⟨hadm, _⟩
    rw [hna] at hadm
    cases hadm
  refine ⟨hno, ?_, ?_⟩
  · intro d d' htr
    induction htr with
    | nil _ => rfl
    | cons hstep _ _ => exact absurd hstep (hno _ _)
  · intro budget d
    simp [applyValidatedMigration, hna]

private theorem stepTrace_map {α : Type} {R S : α → α → Prop}
    (f : ∀ {x y}, R x y → S x y) {a b : α} (tr : StepTrace R a b) : StepTrace S a b := by
  induction tr with
  | nil _ => exact StepTrace.nil _
  | cons hs _ ih => exact StepTrace.cons (f hs) ih

/-- For an admitted migration record (`spec.admitted = true`), every reachable
`ValidatedMigrationStep` cut preserves `OriginalBytesSafe` and converges via an
explicit finite `StepTrace (ValidatedMigrationStep spec before after)` to
`finalMigrationDisk after`. -/
theorem admitted_migration_trace_converges (spec : MigrationPathSpec)
    (hadm : spec.admitted = true) (before after : List Char) {d : MigrationDisk}
    (htr : StepTrace (ValidatedMigrationStep spec before after) (initialMigrationDisk before) d) :
    OriginalBytesSafe before after d ∧
    applyValidatedMigration spec before after 9 d = some (finalMigrationDisk after) ∧
    StepTrace (ValidatedMigrationStep spec before after) d (finalMigrationDisk after) := by
  have hraw : StepTrace (MigrationStep before after) (initialMigrationDisk before) d :=
    stepTrace_map (fun h => h.2) htr
  have hsafe := original_bytes_never_lost before after hraw
  have hconv := every_reachable_cut_converges before after hraw
  have hsteps := recoverMigration_stepTrace before after 9 hconv
  have hlift : StepTrace (ValidatedMigrationStep spec before after) d (finalMigrationDisk after) :=
    stepTrace_map (fun h => ⟨hadm, h⟩) hsteps
  refine ⟨hsafe, ?_, hlift⟩
  simp [applyValidatedMigration, hadm, hconv]

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``applyDecision_spec,
  ``applyDecision_target_conflict_io_short_circuit,
  ``rewriteDecision_spec,
  ``stagingParentDecision_spec,
  ``stagingChildDecision_spec,
  ``windowDecision_spec,
  ``structureDecision_spec,
  ``original_bytes_never_lost,
  ``every_reachable_cut_converges,
  ``after_eq_before_fast_path,
  ``tampered_or_duplicate_refused_zero_mutation,
  ``out_of_bounds_migration_refused_zero_mutation,
  ``admitted_migration_trace_converges
]

end KanderFormal.Proofs.FormMigration
