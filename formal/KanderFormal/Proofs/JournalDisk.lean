import KanderFormal.Proofs.JournalPaths

/-! Relate every durable write of an ordinary journal to the same Cut used for
replay and termination. A file put (including the stored HTTP receipt), create,
whole-entry rename and version put are independent address-space operations. -/
namespace KanderFormal.Proofs.JournalDisk
open JournalReplay JournalPrefix JournalPaths

structure Layout (j : Journal α) where
  file : Fin j.files.length → Address
  create : Fin j.entries.length → Address
  move : Fin j.entries.length → Move
  doc : Fin j.entries.length → List String
  key : Fin j.versions.length → String
  index : String → Option (Fin j.versions.length)
  lookup : ∀ i, index (key i) = some i
  named : ∀ k i, index k = some i → key i = k

@[ext] structure Storage (α : Type) where
  bytes : Disk Address α
  revisions : Disk String (Nat × String)
  committed : Bool

variable {α : Type} {j : Journal α}

def fileWrite (l : Layout j) (i : Fin j.files.length) (d : Disk Address α) :=
  put d (l.file i, j.files[i].after)

def entryWrite (l : Layout j) (i : Fin j.entries.length) (d : Disk Address α) :=
  match j.entries[i] with
  | .create body => put d (l.create i, body)
  | .rename _ => relocate d (l.move i)

def runPrefix (f : Fin n → β → β) (k : Nat) (d : β) :=
  ((List.finRange n).take k).foldl (fun b i => f i b) d

@[simp] private theorem prefix_zero (f : Fin n → β → β) (d : β) : runPrefix f 0 d = d := rfl

theorem next_prefix (f : Fin n → β → β) (k : Nat) (h : k < n) (d : β) :
    runPrefix f (k+1) d = f ⟨k,h⟩ (runPrefix f k d) := by
  simp [runPrefix, List.take_succ_eq_append_getElem (show k < (List.finRange n).length by simpa),
    List.foldl_append]

def finalRevision (j : Journal α) (i : Fin j.versions.length) := (j.versions[i].1+1, j.operation)

/-- Independently evaluate the bytes on disk after the durable prefix. The
version directory is keyed by card ID: only the complement of the remaining
keys has been replaced. Unrelated paths and absent version files are retained. -/
def atCut (l : Layout j) (d : Storage α) (s : Cut j) : Storage α :=
  ⟨runPrefix (entryWrite l) (entriesDone s) (runPrefix (fileWrite l) (filesDone s) d.bytes),
    fun k => match l.index k with
      | none => d.revisions k
      | some i => if versionDone s i then some (finalRevision j i) else d.revisions k,
    match s with | .committed => true | _ => false⟩

private theorem at_start (l : Layout j) (d : Storage α) (pending : d.committed = false) :
    atCut l d (prepared j) = d := by
  apply Storage.ext
  · simp [atCut, prepared, entriesDone, filesDone, runPrefix]
  · funext k
    cases e : l.index k <;> simp [atCut, prepared, versionDone, e]
  · exact pending.symm

def destination (l : Layout j) (i : Fin j.files.length) :=
  j.files[i].rename.map fun owner => (l.move owner).dstPath (l.file i).suffix

def fileView (l : Layout j) (i : Fin j.files.length) (d : Disk Address α) : FileImage α :=
  ⟨d (l.file i), (destination l i).bind d⟩

private def fileReady [DecidableEq α] (l : Layout j) (i : Fin j.files.length) (d : Disk Address α) :=
  publishFile j.files[i].before j.files[i].after (fileView l i d) = some ⟨some j.files[i].after, none⟩

def entryName (l : Layout j) (i : Fin j.entries.length) :=
  match j.entries[i] with | .create _ => (l.create i).name | .rename _ => (l.move i).name

private def entryReady [DecidableEq α] (l : Layout j) (i : Fin j.entries.length) (d : Disk Address α) :=
  match j.entries[i] with
  | .create v => publishCreate v (d (l.create i)) = some (some v)
  | .rename v => publishRename v (observe d (l.move i) (l.doc i)) = some (FileImage.mk none (some v))

/-- These are producer and initial namespace conditions, checked before any
entry is renamed. The producer chooses entry Text after collecting its file
puts (producer_text). A newly created document and a rename destination are
vacant. No premise concerns the contents of an intermediate or recovered disk. -/
structure Prepared (l : Layout j) (d : Storage α) : Prop where
  uniqueFiles : ∀ i k, l.file i = l.file k → i = k
  freeTarget : ∀ i k, destination l i ≠ some (l.file k)
  before : ∀ i, d.bytes (l.file i) = j.files[i].before
  vacant : ∀ i a, destination l i = some a → d.bytes a = none
  uniqueEntries : ∀ i k, entryName l i = entryName l k → i = k
  entry : ∀ i : Fin j.entries.length, let files := runPrefix (fileWrite l) j.files.length d.bytes
    match j.entries[i] with
    | .create _ => files (l.create i) = none
    | .rename v => observe files (l.move i) (l.doc i) = ⟨some v,none⟩

theorem untouched (f : Fin n → Disk κ α → Disk κ α) (k : Nat) (hk : k ≤ n)
    (a : κ) (d : Disk κ α) (keep : ∀ i : Fin n, i.val < k → ∀ b, f i b a = b a) :
    runPrefix f k d a = d a := by
  induction k with
  | zero => rfl
  | succ k ih =>
    rw [next_prefix f k (by omega), keep ⟨k,by omega⟩ (by simp)]
    exact ih (by omega) (fun i hi => keep i (by omega))

private theorem valid_file [DecidableEq α] (l : Layout j) (d : Storage α) (good : Prepared l d)
    (i : Fin j.files.length) :
    fileReady l i (runPrefix (fileWrite l) i.val d.bytes) := by
  have src := untouched (fileWrite l) i.val (by omega) (l.file i) d.bytes (by
    intro k hk b
    have different : l.file i ≠ l.file k := fun eq =>
      (Nat.ne_of_lt hk) (congrArg Fin.val (good.uniqueFiles _ _ eq)).symm
    simp [fileWrite, put, different])
  have dst : (destination l i).bind (runPrefix (fileWrite l) i.val d.bytes) = none := by
    cases eq : destination l i with
    | none => rfl
    | some a =>
      change runPrefix (fileWrite l) i.val d.bytes a = none
      rw [untouched (fileWrite l) i.val (by omega), good.vacant i a eq]
      intro k _ b
      have diff : a ≠ l.file k := fun same => good.freeTarget i k (same ▸ eq)
      simp [fileWrite, put, diff]
  unfold fileReady fileView
  rw [src, dst, good.before]
  exact prepared_file _ _

theorem entry_preserves_other (l : Layout j) (i : Fin j.entries.length) (a : Address)
    (diff : a.name ≠ entryName l i) (b : Disk Address α) : entryWrite l i b a = b a := by
  cases h : j.entries[i] with
  | create v =>
    simp only [entryName, h] at diff
    have apart : a ≠ l.create i := fun e => diff (congrArg Address.name e)
    simp [entryWrite, h, put, apart]
  | rename v =>
    simp only [entryName, h] at diff
    simp [entryWrite, h, relocate, diff]

private theorem valid_entry [DecidableEq α] (l : Layout j) (d : Storage α) (good : Prepared l d)
    (i : Fin j.entries.length) :
    let files := runPrefix (fileWrite l) j.files.length d.bytes
    entryReady l i (runPrefix (entryWrite l) i.val files) := by
  let files := runPrefix (fileWrite l) j.files.length d.bytes
  have keep (a : Address) (owner : a.name = entryName l i) :
      runPrefix (entryWrite l) i.val files a = files a := by
    apply untouched _ _ (by omega)
    intro k hk b
    have diff : a.name ≠ entryName l k := fun eq =>
      (Nat.ne_of_lt hk) (congrArg Fin.val (good.uniqueEntries _ _ (owner.symm.trans eq))).symm
    exact entry_preserves_other l k a diff b
  have start := good.entry i
  cases h : j.entries[i] with
  | create v =>
    simp only [h] at start
    simp only [entryReady, h]
    rw [keep _ (by simp [entryName, h])]
    simp [files, start, publishCreate, create_table, enumV]
  | rename v =>
    simp only [h] at start
    simp only [entryReady, h]
    have read : observe (runPrefix (entryWrite l) i.val files) (l.move i) (l.doc i) =
        observe files (l.move i) (l.doc i) := by
      unfold observe
      rw [keep _ (by simp [Move.srcPath, entryName, h]), keep _ (by simp [Move.dstPath, entryName, h])]
    rw [read, start]
    exact each_entry_finishes (.rename v false)

/-- One real storage effect. The journal fixes loop order; the version pass
may visit any remaining ID. Reopening or reinspecting a completed write
preserves the disk. No constructor can replace the storage with atCut. -/
inductive Durable [DecidableEq α] (l : Layout j) : (Cut j × Storage α) → (Cut j × Storage α) → Prop where
  | file (n : Nat) (h : n < j.files.length) (d : Storage α)
      (accepted : fileReady l ⟨j.files.length-(n+1), by omega⟩ d.bytes) :
    Durable l (.files ⟨n+1, by omega⟩,d) (.files ⟨n, by omega⟩,
      {d with bytes := fileWrite l ⟨j.files.length-(n+1), by omega⟩ d.bytes})
  | startEntries (d) : Durable l (.files ⟨0, by omega⟩,d) (.entries ⟨j.entries.length, by omega⟩,d)
  | entry (n : Nat) (h : n < j.entries.length) (d : Storage α)
      (accepted : entryReady l ⟨j.entries.length-(n+1), by omega⟩ d.bytes) :
    Durable l (.entries ⟨n+1, by omega⟩,d) (.entries ⟨n, by omega⟩,
      {d with bytes := entryWrite l ⟨j.entries.length-(n+1), by omega⟩ d.bytes})
  | startVersions (d) : Durable l (.entries ⟨0, by omega⟩,d) (.versions (List.finRange _),d)
  | version (i : Fin j.versions.length) (xs ys) (unique : i ∉ xs ++ ys) (d : Storage α)
      (accepted : publishVersion (j.versions[i].1+1) j.operation
        (readVersion (d.revisions (l.key i))) = some (finalRevision j i)) :
    Durable l (.versions (xs ++ i :: ys),d) (.versions (xs ++ ys),
      {d with revisions := put d.revisions (l.key i, finalRevision j i)})
  | commit (d) : Durable l (.versions [],d) (.committed,{d with committed := true})
  | restart (s d) : Durable l (s,d) (s,d)

private theorem version_update (l : Layout j) (d : Storage α) (i : Fin j.versions.length)
    (xs ys : List (Fin j.versions.length)) (h : i ∉ xs ++ ys) :
    put (atCut l d (.versions (xs ++ i :: ys))).revisions (l.key i, finalRevision j i) =
      (atCut l d (.versions (xs ++ ys))).revisions := by
  funext k
  by_cases key : k = l.key i
  · subst k; simp_all [put, atCut, l.lookup, versionDone]
  · simp only [put, key, ite_false, atCut]
    cases e : l.index k with
    | none => rfl
    | some a =>
      have different : a ≠ i := fun eq => key (eq ▸ (l.named k a e).symm)
      simp [versionDone, different]

private theorem files_next (l : Layout j) (d : Storage α) (n : Nat) (h : n < j.files.length) :
    atCut l d (.files ⟨n,by omega⟩) =
    {atCut l d (.files ⟨n+1,by omega⟩) with
      bytes := fileWrite l ⟨j.files.length-(n+1),by omega⟩ (atCut l d (.files ⟨n+1,by omega⟩)).bytes} := by
  have diff : j.files.length - n = j.files.length - (n+1) + 1 := by omega
  simp [atCut, filesDone, entriesDone, prefix_zero, diff, versionDone]
  apply next_prefix _ _ (by omega)

private theorem entries_next (l : Layout j) (d : Storage α) (n : Nat) (h : n < j.entries.length) :
    atCut l d (.entries ⟨n,by omega⟩) =
    {atCut l d (.entries ⟨n+1,by omega⟩) with
      bytes := entryWrite l ⟨j.entries.length-(n+1),by omega⟩ (atCut l d (.entries ⟨n+1,by omega⟩)).bytes} := by
  have diff : j.entries.length - n = j.entries.length - (n+1) + 1 := by omega
  simp [atCut, entriesDone, filesDone, diff, versionDone]
  apply next_prefix _ _ (by omega)


private theorem start_entries (l : Layout j) (d : Storage α) :
    atCut l d (.files ⟨0,by omega⟩) = atCut l d (.entries ⟨j.entries.length,by omega⟩) := by
  simp [atCut, filesDone, entriesDone, versionDone]

private theorem start_versions (l : Layout j) (d : Storage α) :
    atCut l d (.entries ⟨0,by omega⟩) = atCut l d (.versions (List.finRange _)) := by
  simp [atCut, filesDone, entriesDone, versionDone]

private theorem finish_commit (l : Layout j) (d : Storage α) :
    {atCut l d (.versions []) with committed := true} = atCut l d .committed := by
  simp [atCut, filesDone, entriesDone, versionDone]

/-- Initial reads are the producer's prior revisions. This includes new cards
whose absent file reads as (0,""). Later cuts need no new consistency premise. -/
def InitialVersions (l : Layout j) (d : Storage α) : Prop :=
  ∀ i, readVersion (d.revisions (l.key i)) = j.versions[i]

private theorem accept_version (l : Layout j) (d : Storage α) (old : InitialVersions l d)
    (i : Fin j.versions.length) (xs ys : List (Fin j.versions.length)) :
    publishVersion (j.versions[i].1+1) j.operation
      (readVersion ((atCut l d (.versions (xs ++ i :: ys))).revisions (l.key i))) =
      some (finalRevision j i) := by
  simp only [atCut, l.lookup, versionDone, List.mem_append, List.mem_cons, true_or, or_true,
    not_true_eq_false, decide_false, Bool.false_eq_true, ite_false]
  rw [old]
  exact each_version_finishes j.operation ⟨j.versions[i].1,j.versions[i].2,false⟩

/-- Each durable step both advances the original replay relation and preserves
the exact disk image of the *same* cut, including intermediate version sets. -/
theorem step_corresponds [DecidableEq α] (l : Layout j) (original : Storage α)
    {a b : Cut j × Storage α} (step : Durable l a b)
    (h : a.2 = atCut l original a.1) :
    Publish j a.1 b.1 ∧ b.2 = atCut l original b.1 := by
  cases step with
  | file n hn d _ =>
    dsimp only at h ⊢
    subst d
    exact ⟨file_accept _ _ hn, (files_next _ _ _ hn).symm⟩
  | startEntries d => exact ⟨.startEntries, h.trans (start_entries _ _)⟩
  | entry n hn d _ =>
    dsimp only at h ⊢
    subst d
    exact ⟨.entry n hn (each_entry_finishes _), (entries_next _ _ _ hn).symm⟩
  | startVersions d => exact ⟨.startVersions, h.trans (start_versions _ _)⟩
  | version i xs ys hu d ok =>
    dsimp only at h ⊢
    subst d
    exact ⟨.version i xs ys hu (each_version_finishes _ _),
      Storage.ext rfl (version_update _ _ _ _ _ hu) rfl⟩
  | commit d =>
    dsimp only at h ⊢
    subst d
    exact ⟨.commit, finish_commit _ _⟩
  | restart s d => exact ⟨.restart _,h⟩

private theorem realize [DecidableEq α] (l : Layout j) (d : Storage α) (good : Prepared l d) (old : InitialVersions l d)
    (e : Publish j s t) : Durable l (s,atCut l d s) (t,atCut l d t) := by
  cases e with
  | file n h _ => rw [files_next l d n h]; exact Durable.file n h _ (valid_file l d good _)
  | startEntries => rw [← start_entries]; apply Durable.startEntries
  | entry n h _ => rw [entries_next l d n h]; exact Durable.entry n h _ (valid_entry l d good _)
  | startVersions => rw [← start_versions]; apply Durable.startVersions
  | version i xs ys hu _ =>
    let prior := atCut l d (.versions (xs ++ i :: ys))
    have eq : {prior with revisions := put prior.revisions (l.key i, finalRevision j i)} =
        atCut l d (.versions (xs ++ ys)) := Storage.ext rfl (version_update l d i xs ys hu) rfl
    rw [← eq]
    exact Durable.version i xs ys hu _ (accept_version l d old i xs ys)
  | commit => rw [← finish_commit]; apply Durable.commit
  | restart => apply Durable.restart

private theorem trace_corresponds [DecidableEq α] (l : Layout j) (original : Storage α)
    {a b : Cut j × Storage α} (p : Trace (Durable l) a b) (h : a.2 = atCut l original a.1) :
    Trace (Publish j) a.1 b.1 ∧ b.2 = atCut l original b.1 := by
  induction p with
  | nil => exact ⟨.nil _,h⟩
  | cons step _ ih =>
    obtain ⟨e, disk⟩ := step_corresponds l original step h
    obtain ⟨rest, last⟩ := ih disk
    exact ⟨.cons e rest,last⟩

private theorem realize_trace [DecidableEq α] (l : Layout j) (d : Storage α)
    (good : Prepared l d) (old : InitialVersions l d) (p : Trace (Publish j) s t) :
    Trace (Durable l) (s,atCut l d s) (t,atCut l d t) := by
  induction p with
  | nil => exact .nil _
  | cons e _ ih => exact .cons (realize l d good old e) ih

theorem disk_prefix_finishes [DecidableEq α] (l : Layout j) (d : Storage α)
    (pending : d.committed = false) (good : Prepared l d) (old : InitialVersions l d) {s : Cut j} {actual : Storage α}
    (p : Trace (Durable l) (prepared j,d) (s,actual)) :
    actual = atCut l d s ∧ Trace (Durable l) (s,actual) (.committed,atCut l d .committed) := by
  obtain ⟨prefixTrace, eq⟩ := trace_corresponds l d p (at_start l d pending).symm
  dsimp only at eq prefixTrace
  subst actual
  exact ⟨rfl, realize_trace l d good old (reachable_finishes j prefixTrace)⟩

theorem committed_disk_stable [DecidableEq α] (l : Layout j) (d : Storage α) (e : Durable l (.committed,d) t) :
    t = (.committed,d) := by cases e; rfl

theorem scan_written (l : Layout j) (d : Storage α) (good : Prepared l d)
    (i : Fin j.files.length) (n : Nat) (within : n ≤ j.files.length) (past : i.val < n) :
    runPrefix (fileWrite l) n d.bytes (l.file i) = some j.files[i].after := by
  induction n with
  | zero => omega
  | succ n ih =>
    rw [next_prefix _ n (by omega)]
    by_cases last : i = ⟨n,by omega⟩
    · simp [fileWrite, put, ← last]
    · have distinct : l.file i ≠ l.file ⟨n,by omega⟩ := fun eq => last (good.uniqueFiles _ _ eq)
      have ne : i.val ≠ n := fun h => last (Fin.ext h)
      simpa [fileWrite, put, distinct] using ih (by omega) (by omega)

/-- A stationary file such as a completed service receipt is read at its real
address after all the other effects in this very operation have finished. -/
theorem final_receipt (l : Layout j) (d : Storage α) (good : Prepared l d) (i : Fin j.files.length)
    (separate : ∀ k, (l.file i).name ≠ entryName l k) :
    (atCut l d .committed).bytes (l.file i) = some j.files[i].after := by
  change runPrefix (entryWrite l) j.entries.length _ (l.file i) = _
  rw [untouched (entryWrite l) _ (by omega) _ _ (fun k _ => entry_preserves_other l k _ (separate k))]
  exact scan_written l d good i j.files.length (Nat.le_refl _) i.isLt

theorem final_version (l : Layout j) (d : Storage α) (i : Fin j.versions.length) :
    (atCut l d .committed).revisions (l.key i) = some (j.versions[i].1+1, j.operation) := by
  simp [atCut, l.lookup, versionDone, finalRevision]

def audited := [``step_corresponds, ``disk_prefix_finishes, ``committed_disk_stable, ``final_receipt, ``final_version]

end KanderFormal.Proofs.JournalDisk
