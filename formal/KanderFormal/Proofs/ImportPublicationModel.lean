import KanderFormal.Proofs.ImportPublication

/-! Concrete digest/intent filesystem model and pre-intent safety lemmas for v1
board import atomic directory publication (`recoverImport` and `publishImport`).

Models concrete persisted intent fields (`IntentRecord`: Schema 1 `EmptyDigest`
plus optional `StagedDigest` falling back to `Record.Snapshot`, Schema 2
`TargetDigest` plus mandatory `StagedDigest`), abstract content digests
(`Digest := Nat`), derived effective target/staged digests and their equality
(`sameDigest`), and the discrete filesystem (`PubFS`). -/
namespace KanderFormal.Proofs.ImportPublicationRecovery

open KanderFormal KanderFormal.Proofs.ImportPublication

/-- Abstract content digest representing a canonical 64-hex SHA-256 tree digest. -/
abbrev Digest := Nat

inductive SchemaKind where
  | schema1
  | schema2
  | other
  deriving DecidableEq, Repr

/-- Persisted digest field in `control/import-pending.json`. -/
inductive DigestField where
  | missing
  | invalid
  | valid (d : Digest)
  deriving DecidableEq, Repr

def DigestField.isPresent : DigestField → Bool
  | .missing => false
  | _        => true

def DigestField.isValid : DigestField → Bool
  | .valid _ => true
  | _        => false

/-- Concrete persisted intent fields mirroring `importPublication` in
`internal/server/migrate_publication.go`. -/
structure IntentRecord where
  schema         : SchemaKind
  snapshot       : DigestField
  emptyDigest    : DigestField
  targetDigest   : DigestField
  stagedDigest   : DigestField
  sourceNonEmpty : Bool
  countsValid    : Bool
  deriving DecidableEq, Repr

def SchemaKind.toFin : SchemaKind → Fin 3
  | .schema1 => ⟨0, by decide⟩
  | .schema2 => ⟨1, by decide⟩
  | .other   => ⟨2, by decide⟩

/-- Effective target digest (`importPublication.targetDigest`). -/
def IntentRecord.effTarget (r : IntentRecord) : DigestField :=
  match r.schema with
  | .schema1 => r.emptyDigest
  | _        => r.targetDigest

/-- Effective staged digest (`importPublication.stagedDigest`), falling back to
`Record.Snapshot` when `StagedDigest` is omitted. -/
def IntentRecord.effStaged (r : IntentRecord) : DigestField :=
  match r.stagedDigest with
  | .missing => r.snapshot
  | other    => other

/-- Derived equality between effective target and effective staged digests
(`pending.targetDigest() == pending.stagedDigest()`). -/
def IntentRecord.sameDigest (r : IntentRecord) : Bool :=
  match r.effTarget, r.effStaged with
  | .valid dt, .valid ds => decide (dt = ds)
  | _, _                 => false

/-- Kernel validation of a concrete `IntentRecord` (`validateImportPublicationIntent`). -/
def projectIntentValid (r : IntentRecord) : Bool :=
  runValidateIntent r.schema.toFin
    r.snapshot.isValid
    r.emptyDigest.isValid
    r.targetDigest.isValid
    r.stagedDigest.isPresent
    r.stagedDigest.isValid
    r.sourceNonEmpty
    r.countsValid

/-- A valid intent always yields concrete valid effective target and staged digests
whose equality equals `r.sameDigest`. -/
theorem valid_effective_digests {r : IntentRecord} (hv : projectIntentValid r = true) :
    ∃ dt ds : Digest,
      r.effTarget = .valid dt ∧
      r.effStaged = .valid ds ∧
      r.sameDigest = decide (dt = ds) := by
  unfold projectIntentValid at hv
  rw [validateIntent_spec, expectedValidateIntent] at hv
  cases r with
  | mk sc sn ed td sd sne cv =>
    cases sc <;> cases sn <;> cases ed <;> cases td <;> cases sd <;>
      cases sne <;> cases cv <;>
      simp [SchemaKind.toFin, DigestField.isValid, DigestField.isPresent] at hv
    all_goals exact ⟨_, _, rfl, rfl, rfl⟩

/-- Concrete directory state on disk: absent, partially removed during
interrupted `os.RemoveAll`, or an intact tree with digest `d`. -/
inductive DirEntry where
  | absent
  | partialRem
  | tree (d : Digest)
  deriving DecidableEq, Repr

inductive ReceiptContent where
  | absent
  | matched
  | conflicts
  deriving DecidableEq, Repr

/-- Discrete filesystem state for one project's import publication. -/
structure PubFS where
  intentPresent : Bool
  board         : DirEntry
  staging       : DirEntry
  backup        : DirEntry
  receipt       : ReceiptContent
  deriving DecidableEq, Repr

/-! ## Faithful projection from `(IntentRecord, PubFS)` into `ImportPublication` -/

/-- Board projection mirroring `observeImportPublication`: checks
`digest == stagedDigest()` first, then `digest == targetDigest()`. -/
def projectBoard (r : IntentRecord) (e : DirEntry) : Fin 4 :=
  match e with
  | .absent => ⟨0, by decide⟩
  | .partialRem => ⟨3, by decide⟩
  | .tree d =>
    if r.effStaged == .valid d then ⟨2, by decide⟩
    else if r.effTarget == .valid d then ⟨1, by decide⟩
    else ⟨3, by decide⟩

def projectReceipt : ReceiptContent → Fin 3
  | .absent    => ⟨0, by decide⟩
  | .matched   => ⟨1, by decide⟩
  | .conflicts => ⟨2, by decide⟩

/-- Backup projection mirroring `observeImportPublication`: after `recorded`,
projects any existing directory as `partial` (2) without hashing; before
`recorded`, compares its digest against `targetDigest()`. -/
def projectBackup (r : IntentRecord) (rc : ReceiptContent) (e : DirEntry) : Fin 4 :=
  match e with
  | .absent => ⟨0, by decide⟩
  | _ =>
    match rc with
    | .matched => ⟨2, by decide⟩
    | _ =>
      match e with
      | .absent => ⟨0, by decide⟩
      | .partialRem => ⟨2, by decide⟩
      | .tree d => if r.effTarget == .valid d then ⟨1, by decide⟩ else ⟨3, by decide⟩

/-- Staging projection mirroring `observeImportPublication`: after `recorded`,
projects any existing directory as `partial` (2) without hashing; before
`recorded`, compares its digest against `stagedDigest()`. -/
def projectStaging (r : IntentRecord) (rc : ReceiptContent) (e : DirEntry) : Fin 4 :=
  match e with
  | .absent => ⟨0, by decide⟩
  | _ =>
    match rc with
    | .matched => ⟨2, by decide⟩
    | _ =>
      match e with
      | .absent => ⟨0, by decide⟩
      | .partialRem => ⟨2, by decide⟩
      | .tree d => if r.effStaged == .valid d then ⟨1, by decide⟩ else ⟨3, by decide⟩

/-- Single kernel step decision for disk state `fs` under concrete intent `r`. -/
def kernelAction (r : IntentRecord) (fs : PubFS) : Nat :=
  runDecideStep fs.intentPresent (projectIntentValid r) r.sameDigest
    (projectBoard r fs.board)
    (projectStaging r fs.receipt fs.staging)
    (projectBackup r fs.receipt fs.backup)
    (projectReceipt fs.receipt)

/-- Concrete atomic filesystem effect of one accepted kernel action. Any refusal
(`action ≥ 8`) returns `none` and performs zero filesystem mutations. -/
def applyAction (r : IntentRecord) (fs : PubFS) : Option PubFS :=
  match kernelAction r fs with
  | 0 => some fs
  | 1 => some { fs with staging := .absent }
  | 2 => some { fs with board := .absent, backup := fs.board }
  | 3 => some { fs with board := fs.staging, staging := .absent }
  | 4 => some { fs with receipt := .matched }
  | 5 => some { fs with staging := .absent }
  | 6 => some { fs with backup := .absent }
  | 7 => some { fs with intentPresent := false }
  | _ => none

/-- Total single-step execution returning `(nextFS, accepted)`. On any refusal,
the disk state is guaranteed unchanged. -/
def runStep (r : IntentRecord) (fs : PubFS) : PubFS × Bool :=
  match applyAction r fs with
  | some fs' => (fs', true)
  | none     => (fs, false)

theorem runStep_refused_zero_mutation (r : IntentRecord) (fs : PubFS)
    (href : applyAction r fs = none) : runStep r fs = (fs, false) := by
  simp [runStep, href]

/-- Deterministic uninterrupted recovery loop matching `recoverImport`/`publishImport`. -/
def recover : Nat → IntentRecord → PubFS → Option PubFS
  | 0, _, fs => some fs
  | fuel + 1, r, fs =>
    if kernelAction r fs == 0 then some fs
    else match applyAction r fs with
      | none     => none
      | some fs' => recover fuel r fs'

/-! ## Operational transition system with arbitrary crashes and partial cleanups -/

inductive PubStep (r : IntentRecord) : PubFS → PubFS → Prop where
  | exec {fs fs'} (h : applyAction r fs = some fs') : PubStep r fs fs'
  | crashRestart (fs) : PubStep r fs fs
  | crashDuringDiscardStaging {fs} (h : kernelAction r fs = 1) :
      PubStep r fs { fs with staging := .partialRem }
  | crashDuringRemoveStaging {fs} (h : kernelAction r fs = 5) :
      PubStep r fs { fs with staging := .partialRem }
  | crashDuringRemoveBackup {fs} (h : kernelAction r fs = 6) :
      PubStep r fs { fs with backup := .partialRem }

inductive Trace (rel : α → α → Prop) : α → α → Prop where
  | nil (s) : Trace rel s s
  | cons : rel s t → Trace rel t u → Trace rel s u

theorem Trace.preserve {rel : α → α → Prop} {P : α → Prop}
    {a b : α} (htr : Trace rel a b) (hstep : ∀ x y, P x → rel x y → P y) (ha : P a) : P b := by
  induction htr with
  | nil => exact ha
  | cons e _ ih => exact ih (hstep _ _ ha e)

inductive ExecStep (r : IntentRecord) : PubFS → PubFS → Prop where
  | step {fs fs'} (h : applyAction r fs = some fs') : ExecStep r fs fs'

/-! ## Projection rewrite lemmas (preventing unfolding into raw `if`) -/

theorem projectBoard_absent (r : IntentRecord) : projectBoard r .absent = ⟨0, by decide⟩ := rfl
theorem projectBoard_staged {r : IntentRecord} {ds : Digest} (hs : r.effStaged = .valid ds) :
    projectBoard r (.tree ds) = ⟨2, by decide⟩ := by simp [projectBoard, hs]
theorem projectBoard_target_ne {r : IntentRecord} {dt ds : Digest}
    (ht : r.effTarget = .valid dt) (hs : r.effStaged = .valid ds) (hne : dt ≠ ds) :
    projectBoard r (.tree dt) = ⟨1, by decide⟩ := by
  have h1 : (r.effStaged == .valid dt) = false := by
    rw [hs]; simp; exact Ne.symm hne
  have h2 : (r.effTarget == .valid dt) = true := by rw [ht]; simp
  simp [projectBoard, h1, h2]

theorem projectStaging_absent (r : IntentRecord) (rc : ReceiptContent) :
    projectStaging r rc .absent = ⟨0, by decide⟩ := rfl
theorem projectStaging_staged {r : IntentRecord} {ds : Digest} (hs : r.effStaged = .valid ds) :
    projectStaging r .absent (.tree ds) = ⟨1, by decide⟩ := by simp [projectStaging, hs]
theorem projectStaging_matched_tree (r : IntentRecord) (d : Digest) :
    projectStaging r .matched (.tree d) = ⟨2, by decide⟩ := rfl
theorem projectStaging_matched_partial (r : IntentRecord) :
    projectStaging r .matched .partialRem = ⟨2, by decide⟩ := rfl

theorem projectBackup_absent (r : IntentRecord) (rc : ReceiptContent) :
    projectBackup r rc .absent = ⟨0, by decide⟩ := rfl
theorem projectBackup_target {r : IntentRecord} {dt : Digest} (ht : r.effTarget = .valid dt) :
    projectBackup r .absent (.tree dt) = ⟨1, by decide⟩ := by simp [projectBackup, ht]
theorem projectBackup_matched_tree (r : IntentRecord) (d : Digest) :
    projectBackup r .matched (.tree d) = ⟨2, by decide⟩ := rfl
theorem projectBackup_matched_partial (r : IntentRecord) :
    projectBackup r .matched .partialRem = ⟨2, by decide⟩ := rfl

theorem projectStaging_absent_iff (r : IntentRecord) (rc : ReceiptContent) (e : DirEntry) :
    (projectStaging r rc e).val = 0 ↔ e = .absent := by
  cases e with
  | absent => simp [projectStaging]
  | partialRem => cases rc <;> simp [projectStaging]
  | tree d =>
    cases rc <;> simp [projectStaging]
    all_goals split <;> simp

theorem kernelAction_eval {r : IntentRecord} (hv : projectIntentValid r = true) (fs : PubFS) :
    kernelAction r fs = expectedDecideStep fs.intentPresent true r.sameDigest
      (projectBoard r fs.board)
      (projectStaging r fs.receipt fs.staging)
      (projectBackup r fs.receipt fs.backup)
      (projectReceipt fs.receipt) := by
  unfold kernelAction
  rw [hv, decideStep_spec]

/-! ## Pre-intent crash safety -/

def preIntentFS (dt : Digest) (stg : DirEntry) : PubFS where
  intentPresent := false
  board         := .tree dt
  staging       := stg
  backup        := .absent
  receipt       := .absent

def cleanPreIntentFS (dt : Digest) : PubFS where
  intentPresent := false
  board         := .tree dt
  staging       := .absent
  backup        := .absent
  receipt       := .absent

private def PreIntentInv (dt : Digest) (fs : PubFS) : Prop :=
  fs.intentPresent = false ∧ fs.board = .tree dt ∧ fs.backup = .absent ∧ fs.receipt = .absent

private theorem preIntent_step_preserves (r : IntentRecord) (dt : Digest) {fs fs' : PubFS}
    (hinv : PreIntentInv dt fs) (hs : PubStep r fs fs') : PreIntentInv dt fs' := by
  obtain ⟨hi, hb, hbk, hr⟩ := hinv
  have hact : kernelAction r fs = if (projectStaging r fs.receipt fs.staging).val != 0 then 1 else 0 := by
    unfold kernelAction; rw [hi, decide_no_intent_spec]
  cases hs with
  | exec hex =>
    unfold applyAction at hex
    rw [hact] at hex
    cases hc : ((projectStaging r fs.receipt fs.staging).val != 0) <;>
      simp [hc] at hex <;> subst hex <;> simp [PreIntentInv, hi, hb, hbk, hr]
  | crashRestart => exact ⟨hi, hb, hbk, hr⟩
  | crashDuringDiscardStaging => exact ⟨hi, hb, hbk, hr⟩
  | crashDuringRemoveStaging h5 =>
    rw [hact] at h5; split at h5 <;> cases h5
  | crashDuringRemoveBackup h6 =>
    rw [hact] at h6; split at h6 <;> cases h6

/-- Any crash and arbitrary restarts before `import-pending.json` is written
preserves `board = .tree dt` with no backup or receipt, and `recoverImport`
cleanly discards any leftover `board.import` in at most 1 step. -/
theorem pre_intent_crash_preserves_target (r : IntentRecord) (dt : Digest) (stg : DirEntry)
    {fs : PubFS} (htr : Trace (PubStep r) (preIntentFS dt stg) fs) :
    fs.intentPresent = false ∧ fs.board = .tree dt ∧ fs.backup = .absent ∧ fs.receipt = .absent ∧
    recover 2 r fs = some (cleanPreIntentFS dt) ∧
    Trace (ExecStep r) fs (cleanPreIntentFS dt) := by
  have hinv : PreIntentInv dt fs :=
    Trace.preserve htr (fun _ _ h e => preIntent_step_preserves r dt h e) ⟨rfl, rfl, rfl, rfl⟩
  obtain ⟨hi, hb, hbk, hr⟩ := hinv
  cases fs with
  | mk ip bd st bk rc =>
    simp only at hi hb hbk hr
    subst hi hb hbk hr
    refine ⟨rfl, rfl, rfl, rfl, ?_, ?_⟩
    · cases st with
      | absent =>
        simp [recover, kernelAction, cleanPreIntentFS, decide_no_intent_spec, projectStaging_absent]
      | partialRem =>
        simp [recover, applyAction, kernelAction, cleanPreIntentFS, decide_no_intent_spec, projectStaging]
      | tree d =>
        have hnz : (projectStaging r .absent (.tree d)).val ≠ 0 := by
          intro h0; exact DirEntry.noConfusion ((projectStaging_absent_iff r .absent (.tree d)).mp h0)
        have hne : ((projectStaging r .absent (.tree d)).val != 0) = true := bne_iff_ne.mpr hnz
        simp [recover, applyAction, kernelAction, cleanPreIntentFS, decide_no_intent_spec, hne, projectStaging_absent]
    · cases st with
      | absent => exact .nil _
      | partialRem =>
        exact .cons (.step (by
          simp [applyAction, kernelAction, cleanPreIntentFS, decide_no_intent_spec, projectStaging])) (.nil _)
      | tree d =>
        have hnz : (projectStaging r .absent (.tree d)).val ≠ 0 := by
          intro h0; exact DirEntry.noConfusion ((projectStaging_absent_iff r .absent (.tree d)).mp h0)
        have hne : ((projectStaging r .absent (.tree d)).val != 0) = true := bne_iff_ne.mpr hnz
        exact .cons (.step (by
          simp [applyAction, kernelAction, cleanPreIntentFS, decide_no_intent_spec, hne])) (.nil _)

end KanderFormal.Proofs.ImportPublicationRecovery
