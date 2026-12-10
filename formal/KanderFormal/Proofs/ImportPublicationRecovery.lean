import KanderFormal.Proofs.ImportPublication

/-! Crash-recovery model and convergence proofs for v1 board import atomic
directory publication (`recoverImport` and `publishImport`).

Models Schema 1 (`EmptyDigest`, optional `StagedDigest` falling back to
`Record.Snapshot`) and Schema 2 (`TargetDigest`, mandatory `StagedDigest`),
both distinct-digest imports (`targetDigest ≠ stagedDigest`) and zero-add /
empty imports (`targetDigest == stagedDigest`), the three directories (`board`,
`board.import`, `board.before-import`), the snapshot receipt
(`control/imports/<snapshot>.json`), arbitrary crashes/restarts across all
cuts (`before-intent`, `prepared`, `backup-renamed`, `published`, `recorded`,
and mid-cleanup partial removals), and fail-closed zero-mutation refusals on
tampered or missing directories.

Trusted computing base (TCB) assumptions outside these theorems:
1. The Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
   `Quot.sound`).
2. The unverified Go/vector emitters in `formal/KanderFormal/Gen/`, compensated
   by exhaustive `depth := 1` differential vector replay and source SHA-256 checks
   in `scripts/formal-check.sh`.
3. OS/filesystem guarantees in the server shell: project lock exclusivity
   (`p.maintenance`, `p.mu`), atomic same-directory `os.Rename`, durable atomic
   file writes (`writeJSON`) and stage fsync (`syncImportStage`), SHA-256
   collision resistance, and symlink/reparse-point refusal (`importDirectoryExists`). -/
namespace KanderFormal.Proofs.ImportPublicationRecovery

open KanderFormal KanderFormal.Proofs.ImportPublication

inductive SchemaKind where
  | schema1
  | schema2
  deriving DecidableEq, Repr

/-- Abstract directory contents on disk. `partial` models an interrupted
`os.RemoveAll` during cleanup; `tampered` models arbitrary external mutation
whose digest matches neither `targetDigest` nor `stagedDigest`. -/
inductive DirContent where
  | absent
  | target
  | staged
  | partialRem
  | tampered
  deriving DecidableEq, Repr

inductive ReceiptContent where
  | absent
  | matches
  | conflicts
  deriving DecidableEq, Repr

/-- Parameters of a single publication intent (`control/import-pending.json`).
- `schema`: Schema 1 or Schema 2.
- `stagedOmitted`: whether `StagedDigest` is omitted (permitted in Schema 1,
  falling back to `Record.Snapshot`; forbidden in Schema 2).
- `sameDigest`: whether `targetDigest == stagedDigest` (empty import or
  zero-addition merge where the published tree digest equals the target). -/
structure Scenario where
  schema : SchemaKind
  stagedOmitted : Bool
  sameDigest : Bool
  deriving DecidableEq, Repr

def Scenario.valid (sc : Scenario) : Prop :=
  sc.schema = .schema2 → sc.stagedOmitted = false

/-- Discrete filesystem state for one project's import publication. -/
structure PubFS where
  intentPresent : Bool
  board : DirContent
  staging : DirContent
  backup : DirContent
  receipt : ReceiptContent
  deriving DecidableEq, Repr

/-! ## Faithful projection from `PubFS` into the `ImportPublication` kernel -/

def projectIntentValid (sc : Scenario) : Bool :=
  match sc.schema with
  | .schema1 =>
    runValidateIntent ⟨0, by decide⟩ true true false (!sc.stagedOmitted) (!sc.stagedOmitted) true true
  | .schema2 =>
    runValidateIntent ⟨1, by decide⟩ true false true (!sc.stagedOmitted) (!sc.stagedOmitted) true true

theorem projectIntentValid_eq_true {sc : Scenario} (h : sc.valid) :
    projectIntentValid sc = true := by
  unfold projectIntentValid Scenario.valid at *
  cases hs : sc.schema with
  | schema1 =>
    cases sc.stagedOmitted <;> simp [validateIntent_spec, expectedValidateIntent]
  | schema2 =>
    have hno := h hs
    simp [hno, validateIntent_spec, expectedValidateIntent]

def projectBoard (sc : Scenario) (d : DirContent) : Fin 4 :=
  match d with
  | .absent => ⟨0, by decide⟩
  | .staged => ⟨2, by decide⟩
  | .target => if sc.sameDigest then ⟨2, by decide⟩ else ⟨1, by decide⟩
  | .partialRem => ⟨3, by decide⟩
  | .tampered => ⟨3, by decide⟩

def projectReceipt : ReceiptContent → Fin 3
  | .absent => ⟨0, by decide⟩
  | .matches => ⟨1, by decide⟩
  | .conflicts => ⟨2, by decide⟩

/-- Backup directory projection matching `migrate_publication.go:L212`: once
`recorded` (`receipt = matches`), the shell does not digest `board.before-import`
and projects any existing directory as `partial` (2). Before `recorded`, it
checks `digest == targetDigest()`. -/
def projectBackup (sc : Scenario) (r : ReceiptContent) (d : DirContent) : Fin 4 :=
  match d with
  | .absent => ⟨0, by decide⟩
  | _ =>
    match r with
    | .matches => ⟨2, by decide⟩
    | _ =>
      match d with
      | .target => ⟨1, by decide⟩
      | .staged => if sc.sameDigest then ⟨1, by decide⟩ else ⟨3, by decide⟩
      | .partialRem => ⟨2, by decide⟩
      | .tampered => ⟨3, by decide⟩
      | .absent => ⟨0, by decide⟩

/-- Staging directory projection matching `migrate_publication.go:L228`: once
`recorded` (`receipt = matches`), the shell does not digest `board.import` and
projects any existing directory as `partial` (2). Before `recorded`, it checks
`digest == stagedDigest()`. -/
def projectStaging (sc : Scenario) (r : ReceiptContent) (d : DirContent) : Fin 4 :=
  match d with
  | .absent => ⟨0, by decide⟩
  | _ =>
    match r with
    | .matches => ⟨2, by decide⟩
    | _ =>
      match d with
      | .staged => ⟨1, by decide⟩
      | .target => if sc.sameDigest then ⟨1, by decide⟩ else ⟨3, by decide⟩
      | .partialRem => ⟨2, by decide⟩
      | .tampered => ⟨3, by decide⟩
      | .absent => ⟨0, by decide⟩

/-- Single kernel step decision for disk state `fs` under scenario `sc`. -/
def kernelAction (sc : Scenario) (fs : PubFS) : Nat :=
  runDecideStep fs.intentPresent (projectIntentValid sc)
    (projectBoard sc fs.board)
    (projectStaging sc fs.receipt fs.staging)
    (projectBackup sc fs.receipt fs.backup)
    (projectReceipt fs.receipt)

/-- Concrete atomic filesystem effect of one accepted kernel action. Any refusal
(`action ≥ 8`) returns `none` and performs zero filesystem mutations. -/
def applyAction (sc : Scenario) (fs : PubFS) : Option PubFS :=
  match kernelAction sc fs with
  | 0 => some fs
  | 1 => some { fs with staging := .absent }
  | 2 => some { fs with board := .absent, backup := fs.board }
  | 3 => some { fs with board := fs.staging, staging := .absent }
  | 4 => some { fs with receipt := .matches }
  | 5 => some { fs with staging := .absent }
  | 6 => some { fs with backup := .absent }
  | 7 => some { fs with intentPresent := false }
  | _ => none

/-- Total single-step execution returning `(nextFS, accepted)`. On any refusal,
the disk state is guaranteed unchanged. -/
def runStep (sc : Scenario) (fs : PubFS) : PubFS × Bool :=
  match applyAction sc fs with
  | some fs' => (fs', true)
  | none => (fs, false)

theorem runStep_refused_zero_mutation (sc : Scenario) (fs : PubFS)
    (href : applyAction sc fs = none) : runStep sc fs = (fs, false) := by
  simp [runStep, href]

/-- Deterministic uninterrupted recovery loop matching `recoverImport`/`publishImport`. -/
def recover : Nat → Scenario → PubFS → Option PubFS
  | 0, _, fs => some fs
  | fuel + 1, sc, fs =>
    if kernelAction sc fs == 0 then some fs
    else match applyAction sc fs with
      | none => none
      | some fs' => recover fuel sc fs'

/-! ## Operational transition system with arbitrary crashes and partial cleanups -/

/-- Operational step relation modeling atomic execution plus arbitrary crashes,
restarts, and interrupted `os.RemoveAll` during cleanup. -/
inductive PubStep (sc : Scenario) : PubFS → PubFS → Prop where
  | exec {fs fs'} (h : applyAction sc fs = some fs') : PubStep sc fs fs'
  | crashRestart (fs) : PubStep sc fs fs
  | crashDuringDiscardStaging {fs} (h : kernelAction sc fs = 1) :
      PubStep sc fs { fs with staging := .partialRem }
  | crashDuringRemoveStaging {fs} (h : kernelAction sc fs = 5) :
      PubStep sc fs { fs with staging := .partialRem }
  | crashDuringRemoveBackup {fs} (h : kernelAction sc fs = 6) :
      PubStep sc fs { fs with backup := .partialRem }

inductive Trace (r : α → α → Prop) : α → α → Prop where
  | nil (s) : Trace r s s
  | cons : r s t → Trace r t u → Trace r s u

private theorem Trace.preserve {r : α → α → Prop} {P : α → Prop}
    {a b : α} (htr : Trace r a b) (hstep : ∀ x y, P x → r x y → P y) (ha : P a) : P b := by
  induction htr with
  | nil => exact ha
  | cons e _ ih => exact ih (hstep _ _ ha e)

/-- Pure non-crashing recovery trace using only `applyAction` steps. -/
inductive ExecStep (sc : Scenario) : PubFS → PubFS → Prop where
  | step {fs fs'} (h : applyAction sc fs = some fs') : ExecStep sc fs fs'

/-! ## Pre-intent crash safety -/

def preIntentFS (stg : DirContent) : PubFS where
  intentPresent := false
  board := .target
  staging := stg
  backup := .absent
  receipt := .absent

def cleanPreIntentFS : PubFS where
  intentPresent := false
  board := .target
  staging := .absent
  backup := .absent
  receipt := .absent

private def PreIntentInv (fs : PubFS) : Prop :=
  fs.intentPresent = false ∧ fs.board = .target ∧ fs.backup = .absent ∧ fs.receipt = .absent

private theorem preIntent_step_preserves (sc : Scenario) {fs fs' : PubFS}
    (hinv : PreIntentInv fs) (hs : PubStep sc fs fs') : PreIntentInv fs' := by
  obtain ⟨hi, hb, hbk, hr⟩ := hinv
  have hact : kernelAction sc fs = if (projectStaging sc fs.receipt fs.staging).val != 0 then 1 else 0 := by
    unfold kernelAction; rw [hi, decide_no_intent_spec]
  cases hs with
  | exec hex =>
    unfold applyAction at hex
    rw [hact] at hex
    cases hsd : sc.sameDigest <;> cases hst : fs.staging <;>
      simp [projectStaging, hr, hst, hsd] at hex <;>
      cases hex <;> simp [PreIntentInv, hi, hb, hbk, hr]
  | crashRestart => exact ⟨hi, hb, hbk, hr⟩
  | crashDuringDiscardStaging => exact ⟨hi, hb, hbk, hr⟩
  | crashDuringRemoveStaging h5 =>
    rw [hact] at h5; split at h5 <;> cases h5
  | crashDuringRemoveBackup h6 =>
    rw [hact] at h6; split at h6 <;> cases h6

/-- Any crash and arbitrary number of restarts before `import-pending.json` is
written preserves the original `board = target` with no backup or receipt, and
`recoverImport` cleanly discards any leftover `board.import` in at most 1 step. -/
theorem pre_intent_crash_preserves_target (sc : Scenario) (stg : DirContent) {fs : PubFS}
    (htr : Trace (PubStep sc) (preIntentFS stg) fs) :
    fs.intentPresent = false ∧ fs.board = .target ∧ fs.backup = .absent ∧ fs.receipt = .absent ∧
    recover 2 sc fs = some cleanPreIntentFS ∧
    Trace (ExecStep sc) fs cleanPreIntentFS := by
  have hinv : PreIntentInv fs :=
    Trace.preserve htr (fun _ _ h e => preIntent_step_preserves sc h e) ⟨rfl, rfl, rfl, rfl⟩
  obtain ⟨hi, hb, hbk, hr⟩ := hinv
  cases fs with
  | mk ip bd st bk rc =>
    simp only at hi hb hbk hr
    subst hi hb hbk hr
    refine ⟨rfl, rfl, rfl, rfl, ?_, ?_⟩
    · cases hsd : sc.sameDigest <;> cases st <;>
        simp [recover, applyAction, kernelAction, cleanPreIntentFS, decide_no_intent_spec, projectStaging, hsd]
    · cases st with
      | absent => exact .nil _
      | target | staged | partialRem | tampered =>
        exact .cons (.step (by
          cases hsd : sc.sameDigest <;>
            simp [applyAction, kernelAction, cleanPreIntentFS, decide_no_intent_spec, projectStaging, hsd]))
          (.nil _)

/-! ## Post-intent reachable cuts and finite convergence -/

def preparedFS (_sc : Scenario) : PubFS where
  intentPresent := true
  board := .target
  staging := .staged
  backup := .absent
  receipt := .absent

/-- The clean published terminal state. When `sameDigest = true` (empty import
or zero-add merge), `board` stays `.target` (whose digest equals `stagedDigest`,
so `projectBoard sc` is `staged = 2`). -/
def finalFS (sc : Scenario) : PubFS where
  intentPresent := false
  board := if sc.sameDigest then .target else .staged
  staging := .absent
  backup := .absent
  receipt := .matches

def PubFS.isCleanPublished (sc : Scenario) (fs : PubFS) : Prop :=
  fs.intentPresent = false ∧
  projectBoard sc fs.board = ⟨2, by decide⟩ ∧
  fs.staging = .absent ∧
  fs.backup = .absent ∧
  fs.receipt = .matches

theorem finalFS_isCleanPublished (sc : Scenario) : (finalFS sc).isCleanPublished sc := by
  cases hs : sc.sameDigest <;> simp [PubFS.isCleanPublished, finalFS, projectBoard, hs]

/-- Exact characterization of every state reachable after `import-pending.json`
is durably persisted (for both `sameDigest = false` and `sameDigest = true`),
including all cuts (`prepared`, `backup-renamed`, `published`, `recorded`,
partial post-`recorded` removal of `board.import` or `board.before-import`,
cleaned directories before intent removal, and clean terminal state). -/
def ReachableCut (sc : Scenario) (fs : PubFS) : Prop :=
  if sc.sameDigest then
    fs = { intentPresent := true,  board := .target, staging := .staged,  backup := .absent, receipt := .absent } ∨
    fs = { intentPresent := true,  board := .target, staging := .staged,  backup := .absent, receipt := .matches } ∨
    fs = { intentPresent := true,  board := .target, staging := .partialRem, backup := .absent, receipt := .matches } ∨
    fs = { intentPresent := true,  board := .target, staging := .absent,  backup := .absent, receipt := .matches } ∨
    fs = { intentPresent := false, board := .target, staging := .absent,  backup := .absent, receipt := .matches }
  else
    fs = { intentPresent := true,  board := .target, staging := .staged, backup := .absent,  receipt := .absent } ∨
    fs = { intentPresent := true,  board := .absent, staging := .staged, backup := .target,  receipt := .absent } ∨
    fs = { intentPresent := true,  board := .staged, staging := .absent, backup := .target,  receipt := .absent } ∨
    fs = { intentPresent := true,  board := .staged, staging := .absent, backup := .target,  receipt := .matches } ∨
    fs = { intentPresent := true,  board := .staged, staging := .absent, backup := .partialRem, receipt := .matches } ∨
    fs = { intentPresent := true,  board := .staged, staging := .absent, backup := .absent,  receipt := .matches } ∨
    fs = { intentPresent := false, board := .staged, staging := .absent, backup := .absent,  receipt := .matches }

private theorem kernelAction_eval {sc : Scenario} (hv : sc.valid) (fs : PubFS) :
    kernelAction sc fs = expectedDecideStep fs.intentPresent true
      (projectBoard sc fs.board)
      (projectStaging sc fs.receipt fs.staging)
      (projectBackup sc fs.receipt fs.backup)
      (projectReceipt fs.receipt) := by
  unfold kernelAction
  rw [projectIntentValid_eq_true hv, decideStep_spec]

private theorem reachableCut_closed {sc : Scenario} (hv : sc.valid) {fs fs' : PubFS}
    (hcut : ReachableCut sc fs) (hstep : PubStep sc fs fs') : ReachableCut sc fs' := by
  unfold ReachableCut at hcut ⊢
  cases hsd : sc.sameDigest with
  | true =>
    simp only [hsd, ↓reduceIte] at hcut ⊢
    rcases hcut with rfl | rfl | rfl | rfl | rfl <;>
      cases hstep with
      | crashRestart => simp
      | exec hex =>
        simp only [applyAction, kernelAction_eval hv, hsd, projectBoard, projectStaging,
          projectBackup, projectReceipt, expectedDecideStep] at hex
        injection hex with hex; subst hex; simp
      | crashDuringDiscardStaging h1 =>
        simp only [kernelAction_eval hv, hsd, projectBoard, projectStaging,
          projectBackup, projectReceipt, expectedDecideStep] at h1
        cases h1
      | crashDuringRemoveStaging h5 =>
        simp only [kernelAction_eval hv, hsd, projectBoard, projectStaging,
          projectBackup, projectReceipt, expectedDecideStep] at h5
        try cases h5
        try simp
      | crashDuringRemoveBackup h6 =>
        simp only [kernelAction_eval hv, hsd, projectBoard, projectStaging,
          projectBackup, projectReceipt, expectedDecideStep] at h6
        cases h6
  | false =>
    simp only [hsd, Bool.false_eq_true, ↓reduceIte] at hcut ⊢
    rcases hcut with rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
      cases hstep with
      | crashRestart => simp
      | exec hex =>
        simp only [applyAction, kernelAction_eval hv, hsd, projectBoard, projectStaging,
          projectBackup, projectReceipt, expectedDecideStep] at hex
        injection hex with hex; subst hex; simp
      | crashDuringDiscardStaging h1 =>
        simp only [kernelAction_eval hv, hsd, projectBoard, projectStaging,
          projectBackup, projectReceipt, expectedDecideStep] at h1
        cases h1
      | crashDuringRemoveStaging h5 =>
        simp only [kernelAction_eval hv, hsd, projectBoard, projectStaging,
          projectBackup, projectReceipt, expectedDecideStep] at h5
        cases h5
      | crashDuringRemoveBackup h6 =>
        simp only [kernelAction_eval hv, hsd, projectBoard, projectStaging,
          projectBackup, projectReceipt, expectedDecideStep] at h6
        try cases h6
        try simp

private theorem reachableCut_recover {sc : Scenario} (hv : sc.valid) {fs : PubFS}
    (hcut : ReachableCut sc fs) :
    recover 6 sc fs = some (finalFS sc) ∧ Trace (ExecStep sc) fs (finalFS sc) := by
  unfold ReachableCut at hcut
  cases hsd : sc.sameDigest with
  | true =>
    simp only [hsd, ↓reduceIte] at hcut
    have ha0 : applyAction sc { intentPresent := true, board := .target, staging := .staged, backup := .absent, receipt := .absent } =
        some { intentPresent := true, board := .target, staging := .staged, backup := .absent, receipt := .matches } := by
      simp [applyAction, kernelAction_eval hv, hsd, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep]
    have ha1 : applyAction sc { intentPresent := true, board := .target, staging := .staged, backup := .absent, receipt := .matches } =
        some { intentPresent := true, board := .target, staging := .absent, backup := .absent, receipt := .matches } := by
      simp [applyAction, kernelAction_eval hv, hsd, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep]
    have ha1p : applyAction sc { intentPresent := true, board := .target, staging := .partialRem, backup := .absent, receipt := .matches } =
        some { intentPresent := true, board := .target, staging := .absent, backup := .absent, receipt := .matches } := by
      simp [applyAction, kernelAction_eval hv, hsd, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep]
    have ha2 : applyAction sc { intentPresent := true, board := .target, staging := .absent, backup := .absent, receipt := .matches } =
        some (finalFS sc) := by
      simp [applyAction, finalFS, kernelAction_eval hv, hsd, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep]
    rcases hcut with rfl | rfl | rfl | rfl | rfl
    · exact ⟨by simp [recover, applyAction, finalFS, kernelAction_eval hv, hsd, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep],
        .cons (.step ha0) (.cons (.step ha1) (.cons (.step ha2) (.nil _)))⟩
    · exact ⟨by simp [recover, applyAction, finalFS, kernelAction_eval hv, hsd, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep],
        .cons (.step ha1) (.cons (.step ha2) (.nil _))⟩
    · exact ⟨by simp [recover, applyAction, finalFS, kernelAction_eval hv, hsd, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep],
        .cons (.step ha1p) (.cons (.step ha2) (.nil _))⟩
    · exact ⟨by simp [recover, applyAction, finalFS, kernelAction_eval hv, hsd, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep],
        .cons (.step ha2) (.nil _)⟩
    · exact ⟨by simp [recover, finalFS, kernelAction_eval hv, hsd, projectStaging, expectedDecideStep],
        by simp [finalFS, hsd]; exact .nil _⟩
  | false =>
    simp only [hsd, Bool.false_eq_true, ↓reduceIte] at hcut
    have hb0 : applyAction sc { intentPresent := true, board := .target, staging := .staged, backup := .absent, receipt := .absent } =
        some { intentPresent := true, board := .absent, staging := .staged, backup := .target, receipt := .absent } := by
      simp [applyAction, kernelAction_eval hv, hsd, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep]
    have hb1 : applyAction sc { intentPresent := true, board := .absent, staging := .staged, backup := .target, receipt := .absent } =
        some { intentPresent := true, board := .staged, staging := .absent, backup := .target, receipt := .absent } := by
      simp [applyAction, kernelAction_eval hv, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep]
    have hb2 : applyAction sc { intentPresent := true, board := .staged, staging := .absent, backup := .target, receipt := .absent } =
        some { intentPresent := true, board := .staged, staging := .absent, backup := .target, receipt := .matches } := by
      simp [applyAction, kernelAction_eval hv, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep]
    have hb3 : applyAction sc { intentPresent := true, board := .staged, staging := .absent, backup := .target, receipt := .matches } =
        some { intentPresent := true, board := .staged, staging := .absent, backup := .absent, receipt := .matches } := by
      simp [applyAction, kernelAction_eval hv, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep]
    have hb3p : applyAction sc { intentPresent := true, board := .staged, staging := .absent, backup := .partialRem, receipt := .matches } =
        some { intentPresent := true, board := .staged, staging := .absent, backup := .absent, receipt := .matches } := by
      simp [applyAction, kernelAction_eval hv, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep]
    have hb4 : applyAction sc { intentPresent := true, board := .staged, staging := .absent, backup := .absent, receipt := .matches } =
        some (finalFS sc) := by
      simp [applyAction, finalFS, kernelAction_eval hv, hsd, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep]
    rcases hcut with rfl | rfl | rfl | rfl | rfl | rfl | rfl
    · exact ⟨by simp [recover, applyAction, finalFS, kernelAction_eval hv, hsd, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep],
        .cons (.step hb0) (.cons (.step hb1) (.cons (.step hb2) (.cons (.step hb3) (.cons (.step hb4) (.nil _)))))⟩
    · exact ⟨by simp [recover, applyAction, finalFS, kernelAction_eval hv, hsd, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep],
        .cons (.step hb1) (.cons (.step hb2) (.cons (.step hb3) (.cons (.step hb4) (.nil _))))⟩
    · exact ⟨by simp [recover, applyAction, finalFS, kernelAction_eval hv, hsd, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep],
        .cons (.step hb2) (.cons (.step hb3) (.cons (.step hb4) (.nil _)))⟩
    · exact ⟨by simp [recover, applyAction, finalFS, kernelAction_eval hv, hsd, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep],
        .cons (.step hb3) (.cons (.step hb4) (.nil _))⟩
    · exact ⟨by simp [recover, applyAction, finalFS, kernelAction_eval hv, hsd, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep],
        .cons (.step hb3p) (.cons (.step hb4) (.nil _))⟩
    · exact ⟨by simp [recover, applyAction, finalFS, kernelAction_eval hv, hsd, projectBoard, projectStaging, projectBackup, projectReceipt, expectedDecideStep],
        .cons (.step hb4) (.nil _)⟩
    · exact ⟨by simp [recover, finalFS, kernelAction_eval hv, hsd, projectStaging, expectedDecideStep],
        by simp [finalFS, hsd]; exact .nil _⟩

/-- Main convergence theorem: from `import-pending.json` (Schema 1 or Schema 2,
whether `targetDigest ≠ stagedDigest` or `targetDigest == stagedDigest`) across
every reachable cut—including `prepared`, `backup-renamed`, `published`,
`recorded`, mid-cleanup partial deletions of `board.import` or
`board.before-import`, and arbitrarily many repeated crashes/restarts—recovery
always finishes in at most 6 atomic steps to the unique clean published state. -/
theorem every_reachable_cut_finishes (sc : Scenario) (hv : sc.valid) {fs : PubFS}
    (htr : Trace (PubStep sc) (preparedFS sc) fs) :
    recover 6 sc fs = some (finalFS sc) ∧
    (finalFS sc).isCleanPublished sc ∧
    Trace (ExecStep sc) fs (finalFS sc) := by
  have h0 : ReachableCut sc (preparedFS sc) := by
    unfold ReachableCut preparedFS; cases sc.sameDigest <;> simp
  have hcut : ReachableCut sc fs :=
    Trace.preserve htr (fun _ _ h e => reachableCut_closed hv h e) h0
  obtain ⟨hrec, hexec⟩ := reachableCut_recover hv hcut
  exact ⟨hrec, finalFS_isCleanPublished sc, hexec⟩

/-! ## Fail-closed zero-mutation refusals on tampered or missing directories -/

/-- Comprehensive tamper/missing-directory predicate covering both:
1. any stage (including after `recorded`) with tampered or missing/unpublished `board`;
2. any pre-`recorded` stage with conflicting receipt, tampered/conflicting `backup`,
   tampered `staging`, missing `staging` while unpublished, or simultaneous loss
   of both `board` and `backup`. -/
def TamperedOrMissing (sc : Scenario) (fs : PubFS) : Prop :=
  fs.intentPresent = true ∧ (
    -- Any phase (including after `recorded`): `board` tampered/partial
    (fs.board = .tampered ∨ fs.board = .partialRem) ∨
    -- After `recorded`: `board` missing or not matching `staged`
    (fs.receipt = .matches ∧ projectBoard sc fs.board ≠ ⟨2, by decide⟩) ∨
    -- Receipt conflicts with publication intent
    fs.receipt = .conflicts ∨
    -- Pre-`recorded` backup tampered/partial, or backup present with unpublished board
    (fs.receipt = .absent ∧ fs.backup ≠ .absent ∧
      (projectBackup sc .absent fs.backup ≠ ⟨1, by decide⟩ ∨ projectBoard sc fs.board = ⟨1, by decide⟩)) ∨
    -- Pre-`recorded` staging missing while unpublished
    (fs.receipt = .absent ∧ projectBoard sc fs.board ≠ ⟨2, by decide⟩ ∧ fs.staging = .absent) ∨
    -- Pre-`recorded` staging tampered/partial (or wrong digest)
    (fs.receipt = .absent ∧ fs.staging ≠ .absent ∧ projectStaging sc .absent fs.staging ≠ ⟨1, by decide⟩) ∨
    -- Pre-`recorded` simultaneous loss of `board` and `backup`
    (fs.receipt = .absent ∧ fs.board = .absent ∧ fs.backup = .absent)
  )

/-- Every tampered or missing-directory cut is refused by the `ImportPublication`
kernel with a rejection action (`≥ 8`) and zero filesystem mutation (`runStep`
returns `(fs, false)`). -/
theorem tampered_cut_refused_without_mutation (sc : Scenario) (hv : sc.valid) (fs : PubFS)
    (hbad : TamperedOrMissing sc fs) :
    kernelAction sc fs ≥ 8 ∧ applyAction sc fs = none ∧ runStep sc fs = (fs, false) := by
  obtain ⟨hi, hdisj⟩ := hbad
  have hge : kernelAction sc fs ≥ 8 := by
    rw [kernelAction_eval hv, hi]
    cases hsd : sc.sameDigest <;> cases hb : fs.board <;> cases hst : fs.staging <;>
      cases hbk : fs.backup <;> cases hr : fs.receipt <;>
      simp [hsd, hb, hst, hbk, hr, projectBoard, projectStaging, projectBackup, projectReceipt,
        expectedDecideStep] at hdisj ⊢ <;>
      decide
  have hnone : applyAction sc fs = none := by
    unfold applyAction
    have hcases : kernelAction sc fs ≠ 0 ∧ kernelAction sc fs ≠ 1 ∧ kernelAction sc fs ≠ 2 ∧
        kernelAction sc fs ≠ 3 ∧ kernelAction sc fs ≠ 4 ∧ kernelAction sc fs ≠ 5 ∧
        kernelAction sc fs ≠ 6 ∧ kernelAction sc fs ≠ 7 := by omega
    split <;> simp_all
  exact ⟨hge, hnone, runStep_refused_zero_mutation sc fs hnone⟩

/-! ## Schema 1 / Schema 2 compatibility and post-recovery idempotency -/

/-- Schema 1 (whether `StagedDigest` is present or omitted) and Schema 2
(with `StagedDigest` present) induce identical kernel decisions and identical
recovery outcomes on every disk state for the same `sameDigest` flag. -/
theorem schema1_schema2_compat_and_post_recovery_idempotent (sameDigest stagedOmitted : Bool)
    (fs : PubFS) (k : Nat) :
    let sc1 : Scenario := ⟨.schema1, stagedOmitted, sameDigest⟩
    let sc2 : Scenario := ⟨.schema2, false, sameDigest⟩
    projectIntentValid sc1 = true ∧
    projectIntentValid sc2 = true ∧
    kernelAction sc1 fs = kernelAction sc2 fs ∧
    recover k sc1 fs = recover k sc2 fs ∧
    kernelAction sc1 (finalFS sc1) = 0 ∧
    recover k sc1 (finalFS sc1) = some (finalFS sc1) ∧
    (finalFS sc1).receipt = .matches := by
  intro sc1 sc2
  have hv1 : sc1.valid := by intro h; cases h
  have hv2 : sc2.valid := by intro _; rfl
  have hp1 : projectIntentValid sc1 = true := projectIntentValid_eq_true hv1
  have hp2 : projectIntentValid sc2 = true := projectIntentValid_eq_true hv2
  have hact : ∀ s, kernelAction sc1 s = kernelAction sc2 s := by
    intro s; unfold kernelAction
    rw [hp1, hp2]; rfl
  have hrecEq : ∀ n s, recover n sc1 s = recover n sc2 s := by
    intro n
    induction n with
    | zero => intro s; rfl
    | succ n ih =>
      intro s; simp only [recover, hact s, applyAction]
      split
      · rfl
      · split <;> try rfl
        all_goals exact ih _
  have hdone : kernelAction sc1 (finalFS sc1) = 0 := by
    rw [kernelAction_eval hv1]
    cases sameDigest <;> simp [sc1, finalFS, projectStaging, expectedDecideStep]
  have hidem : ∀ n, recover n sc1 (finalFS sc1) = some (finalFS sc1) := by
    intro n; cases n with
    | zero => rfl
    | succ n => simp [recover, hdone]
  exact ⟨hp1, hp2, hact fs, hrecEq k fs, hdone, hidem k, rfl⟩

/-! ## Negative controls (Lean side)

Prove that weakening or removing any critical recovery guard produces concrete
counterexamples on reachable or tampered cuts. -/

/-- Mutated decision rule that drops the `!recorded` exemption on `backup`
digest validation (rejecting `backup != target` even when `receipt = matches`). -/
def strictBackupAfterRecorded (intentPresent intentValid : Bool)
    (board staging backup : Fin 4) (receipt : Fin 3) : Nat :=
  if intentPresent && intentValid && backup.val != 0 && backup.val != 1 then 12
  else expectedDecideStep intentPresent intentValid board staging backup receipt

/-- Removing the `!recorded` exemption on backup validation stalls recovery on
the reachable cut where `board.before-import` was partially removed after
`recorded`, whereas the real kernel removes the backup and finishes. -/
theorem neg_ctrl_strict_backup_after_recorded_stalls :
    let sc : Scenario := ⟨.schema2, false, false⟩
    let cut : PubFS := {
      intentPresent := true, board := .staged, staging := .absent,
      backup := .partialRem, receipt := .matches
    }
    Trace (PubStep sc) (preparedFS sc) cut ∧
    strictBackupAfterRecorded cut.intentPresent (projectIntentValid sc)
      (projectBoard sc cut.board) (projectStaging sc cut.receipt cut.staging)
      (projectBackup sc cut.receipt cut.backup) (projectReceipt cut.receipt) = 12 ∧
    kernelAction sc cut = 6 ∧
    recover 6 sc cut = some (finalFS sc) := by
  intro sc cut
  have hv : sc.valid := by intro _; rfl
  have s0 : PubStep sc (preparedFS sc)
      { intentPresent := true, board := .absent, staging := .staged, backup := .target, receipt := .absent } :=
    .exec (by decide)
  have s1 : PubStep sc
      { intentPresent := true, board := .absent, staging := .staged, backup := .target, receipt := .absent }
      { intentPresent := true, board := .staged, staging := .absent, backup := .target, receipt := .absent } :=
    .exec (by decide)
  have s2 : PubStep sc
      { intentPresent := true, board := .staged, staging := .absent, backup := .target, receipt := .absent }
      { intentPresent := true, board := .staged, staging := .absent, backup := .target, receipt := .matches } :=
    .exec (by decide)
  have s3 : PubStep sc
      { intentPresent := true, board := .staged, staging := .absent, backup := .target, receipt := .matches }
      cut :=
    .crashDuringRemoveBackup (by decide)
  refine ⟨.cons s0 (.cons s1 (.cons s2 (.cons s3 (.nil _)))), by decide, by decide, by decide⟩

/-- Mutated decision rule that drops the `!recorded` exemption on `staging`
digest validation (rejecting `staging != staged` even when `receipt = matches`). -/
def strictStagingAfterRecorded (intentPresent intentValid : Bool)
    (board staging backup : Fin 4) (receipt : Fin 3) : Nat :=
  if intentPresent && intentValid && staging.val != 0 && staging.val != 1 then 14
  else expectedDecideStep intentPresent intentValid board staging backup receipt

/-- On a zero-addition merge (`targetDigest == stagedDigest`), removing the
`!recorded` exemption on staging validation stalls recovery on the reachable cut
where `board.import` was partially removed after `recorded`, whereas the real
kernel removes staging and finishes. -/
theorem neg_ctrl_strict_staging_after_recorded_zero_diff_stalls :
    let sc : Scenario := ⟨.schema2, false, true⟩
    let cut : PubFS := {
      intentPresent := true, board := .target, staging := .partialRem,
      backup := .absent, receipt := .matches
    }
    Trace (PubStep sc) (preparedFS sc) cut ∧
    strictStagingAfterRecorded cut.intentPresent (projectIntentValid sc)
      (projectBoard sc cut.board) (projectStaging sc cut.receipt cut.staging)
      (projectBackup sc cut.receipt cut.backup) (projectReceipt cut.receipt) = 14 ∧
    kernelAction sc cut = 5 ∧
    recover 6 sc cut = some (finalFS sc) := by
  intro sc cut
  have s0 : PubStep sc (preparedFS sc)
      { intentPresent := true, board := .target, staging := .staged, backup := .absent, receipt := .matches } :=
    .exec (by decide)
  have s1 : PubStep sc
      { intentPresent := true, board := .target, staging := .staged, backup := .absent, receipt := .matches }
      cut :=
    .crashDuringRemoveStaging (by decide)
  refine ⟨.cons s0 (.cons s1 (.nil _)), by decide, by decide, by decide⟩

/-- Mutated decision rule that omits the pre-`recorded` backup digest check. -/
def laxBackupBeforeRecorded (intentPresent intentValid : Bool)
    (board staging backup : Fin 4) (receipt : Fin 3) : Nat :=
  if !intentPresent then
    if staging.val != 0 then 1 else 0
  else if !intentValid then 8
  else if board.val == 3 then 9
  else if receipt.val == 2 then 10
  else if receipt.val == 1 && board.val != 2 then 11
  else if board.val != 2 && staging.val == 0 then 13
  else if receipt.val == 0 && staging.val != 0 && staging.val != 1 then 14
  else if board.val != 2 then
    if backup.val == 0 then
      if board.val == 0 then 15 else 2
    else 3
  else if receipt.val == 0 then 4
  else if staging.val != 0 then 5
  else if backup.val != 0 then 6
  else 7

/-- Omitting the pre-`recorded` backup digest check erroneously advances with
`renameStagingToBoard` (3) when `board.before-import` is tampered; the real
kernel refuses with `rejectBackupConflict` (12) and zero mutation. -/
theorem neg_ctrl_unchecked_backup_before_recorded_accepts_tampered :
    let sc : Scenario := ⟨.schema2, false, false⟩
    let bad : PubFS := {
      intentPresent := true, board := .absent, staging := .staged,
      backup := .tampered, receipt := .absent
    }
    laxBackupBeforeRecorded bad.intentPresent (projectIntentValid sc)
      (projectBoard sc bad.board) (projectStaging sc bad.receipt bad.staging)
      (projectBackup sc bad.receipt bad.backup) (projectReceipt bad.receipt) = 3 ∧
    kernelAction sc bad = 12 ∧
    runStep sc bad = (bad, false) := by
  decide

def audited : List Lean.Name := [
  ``projectIntentValid_eq_true,
  ``runStep_refused_zero_mutation,
  ``pre_intent_crash_preserves_target,
  ``finalFS_isCleanPublished,
  ``every_reachable_cut_finishes,
  ``tampered_cut_refused_without_mutation,
  ``schema1_schema2_compat_and_post_recovery_idempotent,
  ``neg_ctrl_strict_backup_after_recorded_stalls,
  ``neg_ctrl_strict_staging_after_recorded_zero_diff_stalls,
  ``neg_ctrl_unchecked_backup_before_recorded_accepts_tampered
]

end KanderFormal.Proofs.ImportPublicationRecovery
