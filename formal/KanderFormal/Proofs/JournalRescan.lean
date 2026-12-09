import KanderFormal.Proofs.JournalDisk

/-! Observations made by a restart that scans the journal from the beginning.
Every skip reads the source or recorded destination from the addressed disk. -/
namespace KanderFormal.Proofs.JournalRescan
open JournalReplay JournalPrefix JournalPaths JournalDisk

variable {α : Type} {j : Journal α}

/-- The producer associates each staged descendant with exactly its enclosing
rename, using the old column, whole entry basename, and suffix components.
The service control tree and stationary cards have no enclosing entry. -/
structure Owners (l : Layout j) : Prop where
  stationary : ∀ i, j.files[i].rename = none → ∀ k, (l.file i).name ≠ entryName l k
  moving : ∀ i k, j.files[i].rename = some k →
    (∃ v, j.entries[k] = .rename v) ∧ l.file i = (l.move k).srcPath (l.file i).suffix

private theorem before_owner (l : Layout j) (d : Storage α) (good : Prepared l d)
    (i : Fin j.entries.length) (n : Nat) (pending : n ≤ i.val)
    (disk : Disk Address α) (a : Address) (owner : a.name = entryName l i) :
    runPrefix (entryWrite l) n disk a = disk a := by
  apply untouched _ _ (by omega)
  intro k hk b
  apply entry_preserves_other
  exact fun eq => (Nat.ne_of_lt (show k.val < i.val by omega))
    (congrArg Fin.val (good.uniqueEntries _ _ (owner.symm.trans eq))).symm

private theorem after_owner (l : Layout j) (d : Storage α) (good : Prepared l d)
    (i : Fin j.entries.length) (n : Nat) (within : n ≤ j.entries.length) (past : i.val < n)
    (disk : Disk Address α) (a : Address) (owner : a.name = entryName l i) :
    runPrefix (entryWrite l) n disk a =
      entryWrite l i (runPrefix (entryWrite l) i.val disk) a := by
  induction n with
  | zero => omega
  | succ n ih =>
    rw [next_prefix _ n (by omega)]
    by_cases last : i = ⟨n,by omega⟩
    · rw [← last]
      rw [show i.val = n from congrArg Fin.val last]
    · have ne : i.val ≠ n := fun h => last (Fin.ext h)
      rw [entry_preserves_other _ _ _ (fun eq => last (good.uniqueEntries _ _ (owner.symm.trans eq)))]
      exact ih (by omega) (by omega)

private theorem observed_move (l : Layout j) (d : Storage α) (good : Prepared l d)
    (i : Fin j.entries.length) (v : α) (kind : j.entries[i] = .rename v)
    (disk : Disk Address α) (suffix : List String) (n : Nat) (within : n ≤ j.entries.length) :
    let m := l.move i
    observe (runPrefix (entryWrite l) n disk) m suffix =
      if i.val < n then ⟨none, disk (m.srcPath suffix)⟩ else observe disk m suffix := by
  have src : ((l.move i).srcPath suffix).name = entryName l i := by simp [entryName,kind,Move.srcPath]
  have dst : ((l.move i).dstPath suffix).name = entryName l i := by simp [entryName,kind,Move.dstPath]
  by_cases past : i.val < n
  · simp only [past, ite_true, observe]
    rw [after_owner l d good i n within past _ _ src, after_owner l d good i n within past _ _ dst]
    have old := before_owner l d good i i.val (Nat.le_refl _) disk _ src
    simpa [entryWrite, kind, relocate, Move.srcPath, Move.dstPath, Ne.symm (l.move i).different] using old
  · simp only [past, ite_false, observe]
    rw [before_owner l d good i n (by omega) _ _ src, before_owner l d good i n (by omega) _ _ dst]

private theorem files_bound (s : Cut j) : filesDone s ≤ j.files.length := by
  cases s <;> simp [filesDone]
private theorem entries_bound (s : Cut j) : entriesDone s ≤ j.entries.length := by
  cases s <;> simp [entriesDone]

theorem written_files_rescan [DecidableEq α] (l : Layout j) (d : Storage α) (good : Prepared l d)
    (owners : Owners l) (s : Cut j) (i : Fin j.files.length) (done : i.val < filesDone s) :
    let value := fileView l i (atCut l d s).bytes
    publishFile j.files[i].before j.files[i].after value = some value := by
  let files := runPrefix (fileWrite l) (filesDone s) d.bytes
  let disk := runPrefix (entryWrite l) (entriesDone s) files
  have written : files (l.file i) = some j.files[i].after :=
    scan_written l d good i _ (files_bound s) done
  change publishFile _ _ (fileView l i disk) = some (fileView l i disk)
  cases attached : j.files[i].rename with
  | none =>
    have eq := untouched (entryWrite l) _ (entries_bound s) (l.file i) files
      (fun k _ => entry_preserves_other l k _ (owners.stationary i attached k))
    have src : disk (l.file i) = some j.files[i].after := eq.trans written
    simp [fileView, destination, src, already_written]
  | some k =>
    obtain ⟨⟨v,kind⟩,location⟩ := owners.moving i k attached
    have moveRead := observed_move l d good k v kind files (l.file i).suffix _ (entries_bound s)
    have read : fileView l i disk = observe disk (l.move k) (l.file i).suffix := by
      simp only [fileView, destination, attached, Option.map_some, Option.bind_some, observe]
      rw [← location]
    rw [read]
    change publishFile _ _ (observe (runPrefix (entryWrite l) (entriesDone s) files) _ _) = _
    rw [moveRead]
    by_cases past : k.val < entriesDone s
    · simp [past, ← location, written, already_relocated]
    · simp [past, observe, ← location, written, already_written]


private def keepEntry [DecidableEq α] (l : Layout j) (i : Fin j.entries.length) (disk : Disk Address α) :=
  match j.entries[i] with
  | .create v => disk (l.create i) = some v ∧ publishCreate v (disk (l.create i)) = some (disk (l.create i))
  | .rename v => let view := observe disk (l.move i) (l.doc i)
    view.source = none ∧ view.destination = some v ∧ publishRename v view = some view

private theorem all_files_before_entry (s : Cut j) (nonempty : 0 < entriesDone s) :
    filesDone s = j.files.length := by cases s <;> simp_all [entriesDone, filesDone]

theorem applied_entries_rescan [DecidableEq α] (l : Layout j) (d : Storage α) (good : Prepared l d)
    (s : Cut j) (i : Fin j.entries.length) (done : i.val < entriesDone s) :
    keepEntry l i (atCut l d s).bytes := by
  let files := runPrefix (fileWrite l) j.files.length d.bytes
  have allFiles := all_files_before_entry s (by omega)
  have initial := good.entry i
  unfold keepEntry
  cases kind : j.entries[i] with
  | create v =>
    have name : (l.create i).name = entryName l i := by simp [entryName, kind]
    simp only [atCut, allFiles]
    rw [after_owner l d good i _ (entries_bound s) done _ _ name]
    simp [entryWrite, kind, put, publishCreate, create_table, enumV]
  | rename v =>
    simp only [kind] at initial
    have read := observed_move l d good i v kind files (l.doc i) _ (entries_bound s)
    have src := congrArg FileImage.source initial
    simp only [atCut, allFiles]
    change (observe (runPrefix (entryWrite l) (entriesDone s) files) _ _).source = none ∧ _
    rw [read]
    simp only [done, ite_true, files, observe] at src ⊢
    rw [src]
    exact ⟨trivial,rfl,each_entry_finishes (.rename v true)⟩

/-- Version admission is inspected both during validateRecord and in its final
version pass. A missing first version, an old version, or this operation's
already-written version give the same expected result at either inspection. -/
theorem preflight_versions (l : Layout j) (d : Storage α) (old : InitialVersions l d)
    (s : Cut j) (i : Fin j.versions.length) :
    let current := readVersion ((atCut l d s).revisions (l.key i))
    publishVersion (j.versions[i].1+1) j.operation current = some (finalRevision j i) ∧
      (versionDone s i = true → current = finalRevision j i) := by
  dsimp only
  cases h : versionDone s i with
  | false =>
    have raw : (atCut l d s).revisions (l.key i) = d.revisions (l.key i) := by simp [atCut,l.lookup,h]
    rw [raw, old i]
    exact ⟨each_version_finishes j.operation ⟨j.versions[i].1,j.versions[i].2,false⟩, Bool.noConfusion⟩
  | true =>
    have raw : (atCut l d s).revisions (l.key i) = some (finalRevision j i) := by simp [atCut,l.lookup,h]
    rw [raw]
    exact ⟨each_version_finishes j.operation ⟨j.versions[i].1,j.versions[i].2,true⟩, fun _ => rfl⟩


/-- The column/shape scan checks every possible flat or directory card entry.
A stationary or new card has one allowed home. A relocated card may use its
source or destination. POSIX/Windows stat and directory/document correspondence
are storage facts. The positive proof below excludes duplicates at all cuts. -/
inductive Homes (n : Nat)
  | fixed (only : Address)
  | moved (owner : Fin n)

private def Homes.allowed (l : Layout j) (h : Homes j.entries.length) (a : Address) :=
  match h with
  | .fixed only => a = only
  | .moved k => a = (l.move k).srcPath (l.doc k) ∨ a = (l.move k).dstPath (l.doc k)

/-- validateRecord stats both supported shapes in every board column. The
directory's document is its byte address; an empty new directory is handled
by the separate stat observation below. -/
def cardRoots (l : Layout j) (i : Fin j.versions.length) : List Address :=
  ["backlog", "todo", "working", "review", "done", "archived", "trash"].flatMap fun column =>
    [⟨column, l.key i ++ ".md", []⟩, ⟨column, l.key i, ["spec.md"]⟩]

/-- These facts concern only the original namespace and the producer's frozen
paths. A foreign card entry cannot be created by a file put, create or rename. -/
structure Names (l : Layout j) (d : Storage α) where
  homes : Fin j.versions.length → Homes j.entries.length
  /-- An entry directory may be created before spec.md is written. Only a
  stationary or newly created card can have an empty home in an intact board. -/
  emptyDirectory : Address → Bool
  emptyHome : ∀ i a, a ∈ cardRoots l i → emptyDirectory a = true → homes i = .fixed a
  rename : ∀ i k, homes i = .moved k → ∃ v, j.entries[k] = .rename v
  vacantTarget : ∀ i k, homes i = .moved k → d.bytes ((l.move k).dstPath (l.doc k)) = none
  noTargetPut : ∀ i k, homes i = .moved k → ∀ f, (l.move k).dstPath (l.doc k) ≠ l.file f
  initial : ∀ i a, a ∈ cardRoots l i → ¬ (homes i).allowed l a → d.bytes a = none
  noPut : ∀ i a, a ∈ cardRoots l i → ¬ (homes i).allowed l a → ∀ f, a ≠ l.file f
  noEntry : ∀ i a, a ∈ cardRoots l i → ¬ (homes i).allowed l a → ∀ k : Fin j.entries.length,
    match j.entries[k] with
    | .create _ => a ≠ l.create k
    | .rename _ => a.name ≠ (l.move k).name ∨ a.column ≠ (l.move k).dst

private theorem foreign_absent (l : Layout j) (d : Storage α) (ns : Names l d) (s : Cut j)
    (i : Fin j.versions.length) (a : Address) (candidate : a ∈ cardRoots l i)
    (other : ¬ (ns.homes i).allowed l a) : (atCut l d s).bytes a = none := by
  have files := untouched (fileWrite l) _ (files_bound s) a d.bytes (by
    intro k _ b; simp [fileWrite, put, ns.noPut i a candidate other k])
  let disk := runPrefix (fileWrite l) (filesDone s) d.bytes
  have empty : disk a = none := files.trans (ns.initial i a candidate other)
  have remains (n : Nat) (bound : n ≤ j.entries.length) : runPrefix (entryWrite l) n disk a = none := by
    induction n with
    | zero => exact empty
    | succ n ih =>
      let k : Fin j.entries.length := ⟨n,by omega⟩
      have rule := ns.noEntry i a candidate other k
      have old := ih (show n ≤ j.entries.length by omega)
      rw [next_prefix _ n (by omega)]
      change entryWrite l k _ a = _
      cases kind : j.entries[k] with
      | create v =>
        simp only [kind] at rule
        simp [entryWrite, kind, put, rule, old]
      | rename v =>
        simp only [kind] at rule
        rcases rule with diff | diff
        · simp [entryWrite, kind, relocate, diff, old]
        · simp [entryWrite, kind, relocate, diff, old]
  exact remains _ (entries_bound s)

private def isEntry (disk : Disk Address α) (empty : Address → Bool) (a : Address) :=
  (disk a).isSome || empty a

private def UniqueHome (disk : Disk Address α) (empty : Address → Bool) (roots : List Address) : Prop :=
  ∀ a ∈ roots, ∀ b ∈ roots, isEntry disk empty a → isEntry disk empty b → a = b

theorem preflight_entries (l : Layout j) (d : Storage α) (good : Prepared l d)
    (ns : Names l d) (s : Cut j) (i : Fin j.versions.length) :
    UniqueHome (atCut l d s).bytes ns.emptyDirectory (cardRoots l i) := by
  intro a ha b hb liveA liveB
  have allowed (x : Address) (hx : x ∈ cardRoots l i) (live : isEntry (atCut l d s).bytes ns.emptyDirectory x) :
      (ns.homes i).allowed l x := by
    by_cases empty : ns.emptyDirectory x = true
    · simp [ns.emptyHome i x hx empty, Homes.allowed]
    · apply Classical.byContradiction
      intro no
      simp [isEntry, empty, foreign_absent l d ns s i x hx no] at live
  have aa := allowed a ha liveA
  have ab := allowed b hb liveB
  cases model : ns.homes i with
  | fixed one => simp [model,Homes.allowed] at aa ab; exact aa.trans ab.symm
  | moved k =>
    obtain ⟨v,kind⟩ := ns.rename i k model
    let files := runPrefix (fileWrite l) (filesDone s) d.bytes
    have read := observed_move l d good k v kind files (l.doc k) _ (entries_bound s)
    have vacant : files ((l.move k).dstPath (l.doc k)) = none := by
      apply Eq.trans (untouched _ _ (files_bound s) _ d.bytes ?_) (ns.vacantTarget i k model)
      intro f _ disk
      simp [fileWrite, put, ns.noTargetPut i k model f]
    have oneSide : (atCut l d s).bytes ((l.move k).srcPath (l.doc k)) = none ∨
        (atCut l d s).bytes ((l.move k).dstPath (l.doc k)) = none := by
      change runPrefix (entryWrite l) (entriesDone s) files _ = none ∨ runPrefix (entryWrite l) (entriesDone s) files _ = none
      by_cases past : k.val < entriesDone s
      · exact Or.inl (by simpa [past, observe] using congrArg FileImage.source read)
      · exact Or.inr (by simpa [past, observe, vacant] using congrArg FileImage.destination read)
    have nonempty (x : Address) (hx : x ∈ cardRoots l i) : ns.emptyDirectory x = false := by
      cases eq : ns.emptyDirectory x
      · rfl
      · have fixed := ns.emptyHome i x hx eq
        simp [model] at fixed
    simp [isEntry, nonempty a ha, nonempty b hb] at liveA liveB
    simp only [model,Homes.allowed] at aa ab
    rcases aa with rfl | rfl <;> rcases ab with rfl | rfl
    all_goals first | rfl | rcases oneSide with h | h <;> simp_all


private def checkHomes (disk : Disk Address α) (empty : Address → Bool) (roots : List Address) :=
  roots.all fun a => roots.all fun b => !isEntry disk empty a || !isEntry disk empty b || a == b

private theorem check_homes (disk : Disk Address α) (empty : Address → Bool) (roots : List Address) (h : UniqueHome disk empty roots) :
    checkHomes disk empty roots = true := by
  simp only [checkHomes, List.all_eq_true]
  intro a ha b hb
  cases ea : isEntry disk empty a <;> cases eb : isEntry disk empty b <;> simp_all [h a ha b hb]

private def checkEntry [DecidableEq α] (l : Layout j) (i : Fin j.entries.length) (disk : Disk Address α) :=
  match j.entries[i] with
  | .create v => decide (disk (l.create i) = some v ∧ publishCreate v (disk (l.create i)) = some (disk (l.create i)))
  | .rename v => let view := observe disk (l.move i) (l.doc i)
    decide (view.source = none ∧ view.destination = some v ∧ publishRename v view = some view)

private theorem check_entry [DecidableEq α] (l : Layout j) (i : Fin j.entries.length) (disk : Disk Address α)
    (h : keepEntry l i disk) : checkEntry l i disk = true := by
  cases kind : j.entries[i] <;> simpa only [keepEntry, checkEntry, kind, decide_eq_true_eq] using h

/-- Replay starts with validateRecord, including all revision reads and the
cross-column duplicate scan. Files and entries already published are visited
in record order. Every skipped version must read the original operation ID.
Unvisited positions are precisely the guarded writes still in Durable. -/
def prefixAccepted [DecidableEq α] (l : Layout j) (empty : Address → Bool)
    (s : Cut j) (disk : Storage α) : Bool :=
  let versions := List.finRange j.versions.length
  let current i := readVersion (disk.revisions (l.key i))
  let validVersions := versions.all fun i =>
    (publishVersion (j.versions[i].1+1) j.operation (current i)).isSome && checkHomes disk.bytes empty (cardRoots l i)
  let readFiles := ((List.finRange j.files.length).take (filesDone s)).all fun i =>
    let view := fileView l i disk.bytes
    decide (publishFile j.files[i].before j.files[i].after view = some view)
  let readEntries := ((List.finRange j.entries.length).take (entriesDone s)).all fun i => checkEntry l i disk.bytes
  let readVersions := versions.all fun i => !versionDone s i ||
    decide (publishVersion (j.versions[i].1+1) j.operation (current i) = some (current i))
  validVersions && readFiles && readEntries && readVersions

private theorem scanned_index {i : Fin n} (h : i ∈ (List.finRange n).take k) : i.val < k := by
  obtain ⟨a,ha,eq⟩ := List.getElem_of_mem h
  have hk : a < k := by simp only [List.length_take, List.length_finRange] at ha; omega
  have small : ((List.finRange n).take k)[a].val < k := by simpa using hk
  exact eq ▸ small

theorem rescan_accepts [DecidableEq α] (l : Layout j) (d : Storage α) (good : Prepared l d)
    (owners : Owners l) (ns : Names l d) (old : InitialVersions l d) (s : Cut j) :
    prefixAccepted l ns.emptyDirectory s (atCut l d s) = true := by
  simp only [prefixAccepted, Bool.and_eq_true, List.all_eq_true, decide_eq_true_eq]
  refine ⟨⟨⟨?_,?_⟩,?_⟩,?_⟩
  · intro i _
    rw [(preflight_versions l d old s i).1]
    exact ⟨rfl,check_homes _ _ _ (preflight_entries l d good ns s i)⟩
  · intro i hi
    exact written_files_rescan l d good owners s i (scanned_index hi)
  · intro i hi
    exact check_entry _ _ _ (applied_entries_rescan l d good s i (scanned_index hi))
  · intro i _
    obtain ⟨admit,wasApplied⟩ := preflight_versions l d old s i
    cases h : versionDone s i
    · rfl
    · simp only [Bool.not_true, Bool.false_or, decide_eq_true_eq]
      exact admit.trans (congrArg some (wasApplied h)).symm

/-- Reachability starts at the prepared disk. Restart must pass the actual
prefix inspection before it can consume the existing guarded completion
suffix. A committed journal is already published and may be partitioned. -/
def RestartFinishes [DecidableEq α] (l : Layout j) (empty : Address → Bool)
    (d : Storage α) (s : Cut j) (actual : Storage α) : Prop :=
  match prefixAccepted l empty s actual with
  | false => False
  | true => Trace (Durable l) (s,actual) (.committed,atCut l d .committed)

theorem every_restart_finishes [DecidableEq α] (l : Layout j) (d : Storage α) (good : Prepared l d)
    (owners : Owners l) (ns : Names l d) (old : InitialVersions l d) (pending : d.committed = false)
    (p : Trace (Durable l) (prepared j,d) (s,actual)) : RestartFinishes l ns.emptyDirectory d s actual := by
  obtain ⟨eq,suffix⟩ := disk_prefix_finishes l d pending good old p
  subst actual
  simpa [RestartFinishes, rescan_accepts l d good owners ns old s] using suffix

theorem wrong_version_stops_preflight [DecidableEq α] (l : Layout j) (empty : Address → Bool)
    (s : Cut j) (disk : Storage α) (i : Fin j.versions.length) (other : String)
    (wrong : other ≠ j.operation) (observed : readVersion (disk.revisions (l.key i)) =
      (j.versions[i].1+1,other)) : prefixAccepted l empty s disk = false := by
  cases accepted : prefixAccepted l empty s disk
  · rfl
  · simp only [prefixAccepted, Bool.and_eq_true, List.all_eq_true] at accepted
    have first := (accepted.1.1.1 i (List.mem_finRange _)).1
    rw [observed, wrong_version_owner _ _ _ wrong] at first
    contradiction

theorem corrupted_file_stops_before_remaining [DecidableEq α] (l : Layout j) (empty : Address → Bool)
    (s : Cut j) (disk : Storage α) (i : Fin j.files.length) (bad : α)
    (visited : i ∈ (List.finRange j.files.length).take (filesDone s))
    (changed : some bad ≠ j.files[i].before) (different : bad ≠ j.files[i].after)
    (source : (fileView l i disk.bytes).source = some bad) :
    prefixAccepted l empty s disk = false := by
  cases accepted : prefixAccepted l empty s disk
  · rfl
  · simp only [prefixAccepted, Bool.and_eq_true, List.all_eq_true, decide_eq_true_eq] at accepted
    have keep := accepted.1.1.2 i visited
    generalize eq : fileView l i disk.bytes = view at keep source
    obtain ⟨src,dst⟩ := view
    change src = some bad at source
    subst src
    rw [changed_source_refused _ _ _ _ changed different] at keep
    contradiction

def audited := [``written_files_rescan, ``applied_entries_rescan, ``preflight_versions,
  ``preflight_entries, ``rescan_accepts, ``every_restart_finishes,
  ``wrong_version_stops_preflight, ``corrupted_file_stops_before_remaining]

end KanderFormal.Proofs.JournalRescan
