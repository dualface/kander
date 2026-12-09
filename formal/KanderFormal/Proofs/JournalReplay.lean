import KanderFormal.Machines.JournalReplay
import KanderFormal.Obligations

namespace KanderFormal.Proofs.JournalReplay
open KanderFormal KanderFormal.Machines.JournalReplay

private abbrev M := journalReplayMachine
theorem wellTyped : M.wellTyped = true := by decide

private def observed (name : String) (args : List Bool) :=
  lookup "action" (run M (fun _ => 0) (initial M (fun _ => 0)) ⟨name, args.map boolV⟩).1

theorem origin_table (present after before : Bool) :
    observed "fileOrigin" [present, after, before] = some (enumV
      (if !present then 3 else if after then 1 else if before then 2 else 0)) := by
  cases present <;> cases after <;> cases before <;> rfl

theorem missing_table (relocated expected : Bool) :
    observed "fileMissing" [relocated, expected] =
      some (enumV (if relocated then 1 else if expected then 0 else 2)) := by
  cases relocated <;> cases expected <;> rfl

theorem create_table (present after : Bool) :
    observed "createEntry" [present, after] =
      some (enumV (if !present then 2 else if after then 1 else 0)) := by
  cases present <;> cases after <;> rfl

theorem rename_table (source target : Bool) :
    observed "renameEntry" [source, target] =
      some (enumV (if source == target then 0 else if source then 2 else 3)) := by
  cases source <;> cases target <;> rfl

theorem relocated_table (after : Bool) :
    observed "relocatedEntry" [after] = some (enumV (if after then 1 else 0)) := by
  cases after <;> rfl

theorem version_table (previous current owner : Bool) :
    observed "version" [previous, current, owner] =
      some (enumV (if previous then 2 else if current && owner then 1 else 0)) := by
  cases previous <;> cases current <;> cases owner <;> rfl

/- A destination observation refers to the same relative path in the recorded
renamed entry. The source and destination both carry bytes, including the
empty string. Absence is a separate value. -/
structure FileImage (α : Type) where
  source : Option α
  destination : Option α
  deriving DecidableEq

private def fileChoice [DecidableEq α] (before : Option α) (after : α) (s : FileImage α) :=
  let first := observed "fileOrigin"
    [s.source.isSome, decide (s.source = some after), decide (s.source = before) && before.isSome]
  if first = some (enumV 3) then
    observed "fileMissing" [decide (s.destination = some after), before.isSome]
  else first

def publishFile [DecidableEq α] (before : Option α) (after : α) (s : FileImage α) :
    Option (FileImage α) :=
  let action := fileChoice before after s
  if action = some (enumV 1) then some s else
  if action = some (enumV 2) then some {s with source := some after} else none

theorem prepared_file [DecidableEq α] (before : Option α) (after : α) :
    publishFile before after ⟨before, none⟩ = some ⟨some after, none⟩ := by
  cases before with
  | none => simp [publishFile, fileChoice, origin_table, missing_table, enumV]
  | some old =>
    by_cases h : old = after <;> simp_all [publishFile, fileChoice, origin_table, enumV]

theorem already_written [DecidableEq α] (before : Option α) (after : α) (target : Option α) :
    publishFile before after ⟨some after, target⟩ = some ⟨some after, target⟩ := by
  simp [publishFile, fileChoice, origin_table, enumV]

theorem already_relocated [DecidableEq α] (before : Option α) (after : α) :
    publishFile before after ⟨none, some after⟩ = some ⟨none, some after⟩ := by
  simp [publishFile, fileChoice, origin_table, missing_table, enumV]

theorem changed_source_refused [DecidableEq α] (before : Option α) (after actual : α)
    (target : Option α) (h : some actual ≠ before) (h' : actual ≠ after) :
    publishFile before after ⟨some actual, target⟩ = none := by
  simp [publishFile, fileChoice, origin_table, enumV, h, h']

inductive FileCut | prepared | written | relocated

/-- One distinct staged path. A renamed entry moves its already-written
descendants with it. Recovery can encounter any mixture of those cuts. -/
structure StagedFile (α : Type) where
  before : Option α
  after : α
  cut : FileCut

def StagedFile.image (f : StagedFile α) : FileImage α :=
  match f.cut with
  | .prepared => ⟨f.before, none⟩
  | .written => ⟨some f.after, none⟩
  | .relocated => ⟨none, some f.after⟩

def StagedFile.settled (f : StagedFile α) : StagedFile α :=
  match f.cut with | .prepared => {f with cut := .written} | _ => f

def replayFiles [DecidableEq α] (files : List (StagedFile α)) : Option (List (FileImage α)) :=
  files.mapM fun f => publishFile f.before f.after f.image

private theorem one_file_finishes [DecidableEq α] (f : StagedFile α) :
    publishFile f.before f.after f.image = some f.settled.image := by
  obtain ⟨before, after, cut⟩ := f
  cases cut
  · exact prepared_file before after
  · exact already_written before after none
  · exact already_relocated before after

/-- File observations can include both an already-relocated sibling and a
source still containing its original bytes. Each input retains its position. -/
theorem any_file_prefix_finishes [DecidableEq α] (files : List (StagedFile α)) :
    replayFiles files = some (files.map (fun f => f.settled.image)) := by
  induction files with
  | nil => rfl
  | cons f fs ih =>
    unfold replayFiles at ih ⊢
    rw [List.mapM_cons, ih, one_file_finishes]
    rfl

theorem file_retry_idempotent [DecidableEq α] (files : List (StagedFile α)) :
    replayFiles (files.map StagedFile.settled) = replayFiles files := by
  rw [any_file_prefix_finishes, any_file_prefix_finishes, List.map_map]
  congr 1
  apply List.map_congr_left
  intro f _
  obtain ⟨before, after, cut⟩ := f
  cases cut <;> rfl

def publishCreate [DecidableEq α] (text : α) (disk : Option α) : Option (Option α) :=
  let op := observed "createEntry" [disk.isSome, decide (disk = some text)]
  if op = some (enumV 2) then some (some text) else
  if op = some (enumV 1) then some disk else none

def publishRename [DecidableEq α] (text : α) (disk : FileImage α) : Option (FileImage α) :=
  let op := observed "renameEntry" [disk.source.isSome, disk.destination.isSome]
  if op = some (enumV 2) then some ⟨none, disk.source⟩ else
  if op = some (enumV 3) &&
      observed "relocatedEntry" [decide (disk.destination = some text)] = some (enumV 1)
  then some disk else none

def publishVersion (requested : Nat) (operation : String) (current : Nat × String) :
    Option (Nat × String) :=
  let op := observed "version"
    [decide (current.1 + 1 = requested), decide (current.1 = requested), decide (current.2 = operation)]
  if op = some (enumV 2) then some (requested, operation) else
  if op = some (enumV 1) then some current else none

/-- Names and versions in a prepared record are fixed during recovery. The
producer supplies distinct destinations. A source that is ready for rename
contains the staged document. An already-advanced version belongs to this
operation. The concrete transaction rechecks these facts under the lock. -/
inductive EntryWork (α : Type) where
  | create (text : α) (applied : Bool)
  | rename (text : α) (applied : Bool)

def replayEntry [DecidableEq α] : EntryWork α → Option (FileImage α)
  | .create text applied => do
    let disk ← publishCreate text (if applied then some text else none)
    pure ⟨none, disk⟩
  | .rename text applied =>
    publishRename text (if applied then ⟨none, some text⟩ else ⟨some text, none⟩)

def EntryWork.result : EntryWork α → FileImage α
  | .create text _ | .rename text _ => ⟨none, some text⟩

theorem each_entry_finishes [DecidableEq α] (e : EntryWork α) :
    replayEntry e = some e.result := by
  cases e with
  | create text b => cases b <;> simp [replayEntry, EntryWork.result, publishCreate, create_table, enumV]
  | rename text b => cases b <;> simp [replayEntry, EntryWork.result, publishRename, rename_table, relocated_table, enumV]

structure VersionWork where
  prior : Nat
  priorOwner : String
  applied : Bool

def replayVersion (id : String) (v : VersionWork) :=
  publishVersion (v.prior+1) id
    (if v.applied then (v.prior+1, id) else (v.prior, v.priorOwner))

theorem each_version_finishes (id : String) (v : VersionWork) :
    replayVersion id v = some (v.prior+1, id) := by
  obtain ⟨n, owner, b⟩ := v
  cases b <;> simp [replayVersion, publishVersion, version_table, enumV]

theorem wrong_version_owner (n : Nat) (actual requested : String) (h : actual ≠ requested) :
    publishVersion n requested (n, actual) = none := by
  simp [publishVersion, version_table, enumV, h]

private theorem replayList (apply : α → Option β) (result : α → β)
    (h : ∀ x, apply x = some (result x)) (xs : List α) :
    xs.mapM apply = some (xs.map result) := by
  induction xs with
  | nil => rfl
  | cons x xs ih => rw [List.mapM_cons, ih, h]; rfl

/-- The uninterrupted continuation re-reads files, then entries, then versions.
Each list may begin at any of the production cuts above. Versions may be
enumerated in any order, as in the Go map. This covers the ordinary publish
stages up to the committed journal record, whose persistence is separate. -/
theorem prepared_stages_can_finish [DecidableEq α] (id : String) (files : List (StagedFile α))
    (entries : List (EntryWork α)) (versions : List VersionWork) :
    (do
      let f ← replayFiles files
      let e ← entries.mapM replayEntry
      let v ← versions.mapM (replayVersion id)
      pure (f, e, v)) =
    some (files.map (fun f => f.settled.image), entries.map EntryWork.result,
      versions.map (fun v => (v.prior+1, id))) := by
  rw [any_file_prefix_finishes, replayList _ _ each_entry_finishes,
    replayList _ _ (each_version_finishes id)]
  rfl

def audited := [``wellTyped, ``origin_table, ``missing_table, ``create_table,
  ``rename_table, ``relocated_table, ``version_table, ``prepared_file, ``already_written,
  ``already_relocated, ``changed_source_refused, ``any_file_prefix_finishes, ``file_retry_idempotent,
  ``each_entry_finishes, ``each_version_finishes, ``wrong_version_owner, ``prepared_stages_can_finish]

end KanderFormal.Proofs.JournalReplay
