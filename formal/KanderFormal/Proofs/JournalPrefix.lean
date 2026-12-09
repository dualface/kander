import KanderFormal.Proofs.JournalReplay

/-! An ordinary producer freezes the file and entry order before publishing a
prepared record. File positions include the service receipt. Each renamed
source owns its staged descendants, whose relative paths survive the rename.
Version keys are independent and can be visited in a different order on retry. -/
namespace KanderFormal.Proofs.JournalPrefix
open JournalReplay

structure File (α : Type) (entries : Nat) where
  before : Option α
  after : α
  rename : Option (Fin entries)

inductive Entry (α : Type)
  | create (document : α)
  | rename (document : α)

structure Journal (α : Type) where
  entries : List (Entry α)
  files : List (File α entries.length)
  versions : List (Nat × String)
  operation : String

/-- The counters count the positions remaining in each ordered pass. Version keys are
removed in any order. All positions of earlier stages have been visited. -/
inductive Cut (j : Journal α)
  | files (remaining : Fin (j.files.length + 1))
  | entries (remaining : Fin (j.entries.length + 1))
  | versions (remaining : List (Fin j.versions.length))
  | committed

variable {α : Type} {j : Journal α}

def prepared (j : Journal α) : Cut j := .files ⟨j.files.length, by omega⟩

def filesDone (s : Cut j) : Nat := match s with
  | .files n => j.files.length - n.val
  | _ => j.files.length

def entriesDone (s : Cut j) : Nat := match s with
  | .files _ => 0
  | .entries n => j.entries.length - n.val
  | _ => j.entries.length

def versionDone (s : Cut j) (i : Fin j.versions.length) : Bool := match s with
  | .files _ | .entries _ => false
  | .versions xs => decide (i ∉ xs)
  | .committed => true

def staged (s : Cut j) (i : Fin j.files.length) : StagedFile α :=
  let f := j.files[i]
  let moved := f.rename.any fun owner => decide (owner.val < entriesDone s)
  ⟨f.before, f.after, if moved then .relocated else if i.val < filesDone s then .written else .prepared⟩

def entry (s : Cut j) (i : Fin j.entries.length) : EntryWork α :=
  let applied := decide (i.val < entriesDone s)
  match j.entries[i] with
  | .create text => .create text applied
  | .rename text => .rename text applied

def version (s : Cut j) (i : Fin j.versions.length) : VersionWork :=
  let (n, owner) := j.versions[i]
  ⟨n, owner, versionDone s i⟩

def image (s : Cut j) (i : Fin j.files.length) := (staged s i).image

/-- Operational edges check the observed bytes or versions with the same kernel
decisions as the publisher. A restart scans from the beginning. Earlier writes
are projected at the source or its actual renamed location. -/
inductive Publish [DecidableEq α] (j : Journal α) : Cut j → Cut j → Prop where
  | file (n : Nat) (h : n < j.files.length)
      (accepted : let i : Fin j.files.length := ⟨j.files.length - (n+1), by omega⟩
        let f := j.files[i]
        publishFile f.before f.after (image (.files ⟨n+1, by omega⟩) i) =
          some (image (.files ⟨n, by omega⟩) i)) :
      Publish j (.files ⟨n+1, by omega⟩) (.files ⟨n, by omega⟩)
  | startEntries : Publish j (.files ⟨0, by omega⟩) (.entries ⟨j.entries.length, by omega⟩)
  | entry (n : Nat) (h : n < j.entries.length)
      (accepted : let i : Fin j.entries.length := ⟨j.entries.length - (n+1), by omega⟩
        let e := JournalPrefix.entry (.entries ⟨n+1, by omega⟩) i
        replayEntry e = some e.result) :
      Publish j (.entries ⟨n+1, by omega⟩) (.entries ⟨n, by omega⟩)
  | startVersions : Publish j (.entries ⟨0, by omega⟩) (.versions (List.finRange _))
  | version (i : Fin j.versions.length) (xs ys) (unique : i ∉ xs ++ ys)
      (accepted : replayVersion j.operation (JournalPrefix.version (.versions (xs ++ i :: ys)) i) =
        some (j.versions[i].1+1, j.operation)) :
      Publish j (.versions (xs ++ i :: ys)) (.versions (xs ++ ys))
  | commit : Publish j (.versions []) .committed
  | restart (s : Cut j) : Publish j s s

private theorem file_accept [DecidableEq α] (j : Journal α) (n : Nat) (h : n < j.files.length) :
    Publish j (.files ⟨n+1, by omega⟩) (.files ⟨n, by omega⟩) := by
  apply Publish.file n h
  dsimp only
  let i : Fin j.files.length := ⟨j.files.length - (n+1), by omega⟩
  have lt : i.val < j.files.length - n := by dsimp [i]; omega
  have stationary : ((j.files[i]).rename.any fun owner => decide (owner.val < 0)) = false := by
    cases (j.files[i]).rename <;> simp
  change publishFile j.files[i].before j.files[i].after (image _ i) = some (image _ i)
  simpa [image, staged, filesDone, entriesDone, stationary, lt, i, StagedFile.image]
    using prepared_file j.files[j.files.length - (n+1)].before j.files[j.files.length - (n+1)].after

inductive Trace (r : β → β → Prop) : β → β → Prop where
  | nil (s) : Trace r s s
  | cons : r s t → Trace r t u → Trace r s u

private theorem versions_finish [DecidableEq α] (j : Journal α) (xs : List (Fin j.versions.length))
    (h : xs.Nodup) : Trace (Publish j) (.versions xs) .committed := by
  induction xs with
  | nil => exact .cons .commit (.nil _)
  | cons i xs ih =>
    have disjoint := List.nodup_cons.mp h
    refine .cons (.version i [] xs disjoint.1 ?_) (ih disjoint.2)
    exact each_version_finishes _ _

private theorem entries_finish [DecidableEq α] (j : Journal α) (n : Nat) (h : n ≤ j.entries.length) :
    Trace (Publish j) (.entries ⟨n, by omega⟩) .committed := by
  induction n with
  | zero => exact .cons .startVersions (versions_finish _ _ (List.nodup_finRange _))
  | succ n ih =>
    exact .cons (.entry n (by omega) (each_entry_finishes _)) (ih (by omega))

private theorem files_finish [DecidableEq α] (j : Journal α) (n : Nat) (h : n ≤ j.files.length) :
    Trace (Publish j) (.files ⟨n, by omega⟩) .committed := by
  induction n with
  | zero => exact .cons .startEntries (entries_finish _ _ (by omega))
  | succ n ih => exact .cons (file_accept _ _ (by omega)) (ih (by omega))

private def valid (s : Cut j) : Prop := match s with
  | .versions xs => xs.Nodup
  | _ => True

private theorem valid_step [DecidableEq α] (e : Publish j s t) (h : valid s) : valid t := by
  cases e with
  | startVersions => exact List.nodup_finRange _
  | version i xs ys _ _ =>
    exact List.Pairwise.sublist (List.Sublist.append_left (List.Sublist.cons i (List.Sublist.refl ys)) xs) h
  | restart => exact h
  | _ => trivial

/-- From every reachable interruption, including repeated retries and any
order of version writes, a finite suffix publishes the same complete record. -/
theorem reachable_finishes [DecidableEq α] (j : Journal α) {s : Cut j} (p : Trace (Publish j) (prepared j) s) :
    Trace (Publish j) s .committed := by
  have propagate : ∀ {a b}, Trace (Publish j) a b → valid a → valid b := by
    intro a b tr
    induction tr with
    | nil => exact id
    | cons e _ ih => exact fun h => ih (valid_step e h)
  have h := propagate p (by trivial)
  cases s with
  | files n => exact files_finish _ _ (by omega)
  | entries n => exact entries_finish _ _ (by omega)
  | versions xs => exact versions_finish _ _ h
  | committed => exact .nil _

theorem committed_fixed [DecidableEq α] (e : Publish j .committed s) : s = .committed := by
  cases e; rfl

/-- After the file pass, renaming the owning entry relocates the staged bytes.
A replay after that rename reads the bytes at their destination. A service
receipt has no owning rename and stays at its staged path. -/
private def finalLocation (owner : Option β) (f : FileImage α) : FileImage α :=
  if owner.isSome then ⟨none, f.source.orElse (fun _ => f.destination)⟩ else f

def replayFile [DecidableEq α] (s : Cut j) (i : Fin j.files.length) := do
  let f := j.files[i]
  let written ← publishFile f.before f.after (image s i)
  pure (finalLocation f.rename written)

private def finalFile (f : File α n) : FileImage α :=
  if f.rename.isSome then ⟨none, some f.after⟩ else ⟨some f.after, none⟩

theorem file_at_final_path [DecidableEq α] (s : Cut j) (i : Fin j.files.length) :
    replayFile s i = some (finalFile j.files[i]) := by
  unfold replayFile image staged
  generalize j.files[i] = f
  cases f with
  | mk before after owner =>
    cases owner with
    | none =>
      by_cases ready : i.val < filesDone s <;>
        simp [ready, StagedFile.image, finalFile, finalLocation, prepared_file, already_written]
    | some k =>
      by_cases moved : k.val < entriesDone s <;> by_cases ready : i.val < filesDone s <;>
        simp [moved, ready, StagedFile.image, finalFile, finalLocation, prepared_file,
          already_written, already_relocated]

private def finalEntry : Entry α → FileImage α
  | .create v | .rename v => ⟨none, some v⟩

private theorem entry_at_final_path [DecidableEq α] (s : Cut j) (i : Fin j.entries.length) :
    replayEntry (entry s i) = some (finalEntry j.entries[i]) := by
  rw [each_entry_finishes]
  unfold entry
  cases j.entries[i] <;> rfl

/-- Result of an uninterrupted suffix, retaining each file, entry, revision
and operation ID in record order for comparison across restarts. -/
def replay [DecidableEq α] (s : Cut j) := do
  let files ← (List.finRange j.files.length).mapM (replayFile s)
  let entries ← (List.finRange j.entries.length).mapM (fun i => replayEntry (entry s i))
  let versions ← (List.finRange j.versions.length).mapM (fun i => replayVersion j.operation (version s i))
  pure (files, entries, versions)

private theorem traverse (xs : List β) (f : β → Option γ) (g : β → γ)
    (h : ∀ i, f i = some (g i)) : xs.mapM f = some (xs.map g) := by
  induction xs with
  | nil => rfl
  | cons x xs ih => rw [List.mapM_cons, ih, h]; rfl

theorem same_publication [DecidableEq α] (j : Journal α) (s : Cut j) :
    replay s = some ((List.finRange j.files.length).map (fun i => finalFile j.files[i]),
      (List.finRange j.entries.length).map (fun i => finalEntry j.entries[i]),
      (List.finRange j.versions.length).map (fun i => (j.versions[i].1+1, j.operation))) := by
  unfold replay
  rw [traverse _ _ _ (file_at_final_path s), traverse _ _ _ (entry_at_final_path s),
    traverse _ _ _ (fun i => each_version_finishes j.operation (version s i))]
  rfl

theorem completed_replay_idempotent [DecidableEq α] (j : Journal α) (s : Cut j) :
    replay (.committed : Cut j) = replay s := by rw [same_publication, same_publication]

structure Observation (α : Type) where
  path : String
  before : Option α
  after : α
  disk : FileImage α

def Observation.write [DecidableEq α] (f : Observation α) := publishFile f.before f.after f.disk

/-- Keep the durable effects of earlier files when the first refusal stops the
loop in recovery.go. Arbitrary disk observations include conflicting writers. -/
def filePass [DecidableEq α] : List (Observation α) → List (FileImage α) × Option String
  | [] => ([], none)
  | f :: fs => match f.write with
    | none => (f.disk :: fs.map Observation.disk, some f.path)
    | some image =>
      let (rest, failure) := filePass fs
      (image :: rest, failure)

theorem first_conflict_preserves_prefix [DecidableEq α] (prior : List (Observation α))
    (bad : Observation α) (later : List (Observation α))
    (compatible : ∀ f ∈ prior, f.write.isSome = true) (refused : bad.write = none) :
    filePass (prior ++ bad :: later) =
      (prior.map (fun f => f.write.getD f.disk) ++ bad.disk :: later.map Observation.disk, some bad.path) := by
  induction prior with
  | nil => simp [filePass, refused]
  | cons f fs ih =>
    obtain ⟨v, hv⟩ := Option.isSome_iff_exists.mp (compatible f (by simp))
    have tail := ih (fun x hx => compatible x (by simp [hx]))
    simp [filePass, hv, tail]

def audited := [``reachable_finishes, ``committed_fixed, ``file_at_final_path,
  ``same_publication, ``completed_replay_idempotent, ``first_conflict_preserves_prefix]

end KanderFormal.Proofs.JournalPrefix
