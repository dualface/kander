import KanderFormal.Proofs.JournalPrefix

/-! Observations of physical writes and whole-entry renames, independent of
the positions used by JournalPrefix. A board-relative file is addressed by
column, entry basename and suffix components. Flat cards have an empty suffix;
directories preserve every component below their root, including spec.md.
Service group records are addressed below the control tree. -/
namespace KanderFormal.Proofs.JournalPaths
open JournalReplay

structure Address where
  column : String
  name : String
  suffix : List String
  deriving DecidableEq, Repr

structure Move where
  name : String
  src : String
  dst : String
  different : src ≠ dst

abbrev Disk (κ α : Type) := κ → Option α

def put [DecidableEq κ] (d : Disk κ α) (w : κ × α) : Disk κ α :=
  fun k => if k = w.1 then some w.2 else d k

/-- The production file and version loops apply their updates in sequence. -/
def writeAll [DecidableEq κ] (d : Disk κ α) (ws : List (κ × α)) := ws.foldl put d

private theorem unwritten [DecidableEq κ] (ws : List (κ × α)) (k : κ)
    (miss : ∀ w ∈ ws, k ≠ w.1) (d : Disk κ α) : writeAll d ws k = d k := by
  induction ws generalizing d with
  | nil => rfl
  | cons w ws ih =>
    change writeAll (put d w) ws k = d k
    rw [ih (fun x hx => miss x (by simp [hx]))]
    simp [put, miss w (by simp)]

theorem written [DecidableEq κ] (xs ys : List (κ × α)) (k : κ) (v : α)
    (later : ∀ w ∈ ys, k ≠ w.1) (d : Disk κ α) :
    writeAll d (xs ++ (k,v) :: ys) k = some v := by
  simp only [writeAll, List.foldl_append, List.foldl_cons]
  exact (unwritten ys k later _).trans (by simp [put])

/-- POSIX and Windows rename an entry together with its descendants. This
map expresses the atomic effect, including disappearance of the old names. -/
def relocate (d : Disk Address α) (m : Move) : Disk Address α := fun a =>
  if a.name ≠ m.name then d a else
  if a.column = m.src then none else
  if a.column = m.dst then d {a with column := m.src} else d a

def renameAll (d : Disk Address α) (ms : List Move) := ms.foldl relocate d

def Move.srcPath (m : Move) (suffix : List String) : Address := ⟨m.src, m.name, suffix⟩
def Move.dstPath (m : Move) (suffix : List String) : Address := ⟨m.dst, m.name, suffix⟩

def observe (d : Disk Address α) (m : Move) (suffix : List String) : FileImage α :=
  ⟨d (m.srcPath suffix), d (m.dstPath suffix)⟩

theorem unaffected_by_moves (ms : List Move) (a : Address)
    (other : ∀ m ∈ ms, a.name ≠ m.name) (d : Disk Address α) : renameAll d ms a = d a := by
  induction ms generalizing d with
  | nil => rfl
  | cons m ms ih =>
    change renameAll (relocate d m) ms a = d a
    rw [ih (fun x hx => other x (by simp [hx]))]
    simp [relocate, other m (by simp)]

/-- Inspect a not-yet-moved entry while earlier entries are already at
their new columns. The file reads come from the real addressed namespace. -/
theorem before_rename (ms : List Move) (m : Move) (tail : List String)
    (apart : ∀ x ∈ ms, m.name ≠ x.name) (d : Disk Address α) :
    observe (renameAll d ms) m tail = observe d m tail := by
  unfold observe
  rw [unaffected_by_moves ms _ apart, unaffected_by_moves ms _ apart]

theorem after_rename (xs ys : List Move) (m : Move) (tail : List String)
    (earlier : ∀ x ∈ xs, m.name ≠ x.name) (later : ∀ x ∈ ys, m.name ≠ x.name)
    (d : Disk Address α) :
    observe (renameAll d (xs ++ m :: ys)) m tail = ⟨none, d (m.srcPath tail)⟩ := by
  simp only [renameAll, List.foldl_append, List.foldl_cons]
  change observe (renameAll (relocate (renameAll d xs) m) ys) m tail = _
  rw [before_rename ys m tail later]
  have src := unaffected_by_moves xs (m.srcPath tail) earlier d
  simpa [observe, relocate, Move.srcPath, Move.dstPath, Ne.symm m.different] using src

/-- Derive the recovery kernel's actual read from an arbitrary finite prefix
of file writes followed by a prefix of entry renames. The inputs are the
distinct paths guaranteed by the producer, including an unused destination. -/
theorem physical_file_prefix [DecidableEq α] (d : Disk Address α) (m : Move) (tail : List String)
    (before : Option α) (after : α) (earlier later : List (Address × α))
    (prior rest : List Move) (notPrior : ∀ x ∈ prior, m.name ≠ x.name)
    (notRest : ∀ x ∈ rest, m.name ≠ x.name)
    (unique : ∀ w ∈ later, m.srcPath tail ≠ w.1)
    (unoccupied : ∀ w ∈ earlier ++ (m.srcPath tail, after) :: later, m.dstPath tail ≠ w.1)
    (vacant : d (m.dstPath tail) = none) :
    let files := writeAll d (earlier ++ (m.srcPath tail, after) :: later)
    let old := observe (renameAll files prior) m tail
    let moved := observe (renameAll files (prior ++ m :: rest)) m tail
    old = ⟨some after, none⟩ ∧ moved = ⟨none, some after⟩ ∧
    publishFile before after old = some old ∧ publishFile before after moved = some moved := by
  dsimp only
  rw [before_rename prior m tail notPrior, after_rename prior rest m tail notPrior notRest]
  simp only [observe, written earlier later _ after unique, unwritten _ _ unoccupied, vacant,
    already_written, already_relocated, and_self]

theorem physical_unwritten_file [DecidableEq α] (d : Disk Address α) (ws : List (Address × α))
    (m : Move) (tail : List String) (before : Option α) (after : α)
    (src : d (m.srcPath tail) = before) (dst : d (m.dstPath tail) = none)
    (earlier : ∀ w ∈ ws, m.srcPath tail ≠ w.1) (unused : ∀ w ∈ ws, m.dstPath tail ≠ w.1) :
    publishFile before after (observe (writeAll d ws) m tail) = some ⟨some after, none⟩ := by
  simp [observe, unwritten _ _ earlier, unwritten _ _ unused, src, dst, prepared_file]

/-- readVersion returns the zero-value Go record when the file is absent. -/
def readVersion (raw : Option (Nat × String)) : Nat × String := raw.getD (0, "")

/-- A version write is indexed by the task ID, so reordering other version
writes on restart leaves this member's revision and operation owner intact. -/
theorem physical_version_prefix (d : Disk String (Nat × String)) (id operation : String)
    (n : Nat) (oldOwner : String) (prior rest : List (String × (Nat × String)))
    (old : readVersion (d id) = (n,oldOwner))
    (a : ∀ w ∈ prior, id ≠ w.1) (b : ∀ w ∈ rest, id ≠ w.1) :
    publishVersion (n+1) operation (readVersion (writeAll d prior id)) = some (n+1,operation) ∧
    publishVersion (n+1) operation (readVersion (writeAll d (prior ++ (id,(n+1,operation)) :: rest) id)) =
      some (n+1,operation) := by
  rw [unwritten prior id a, old, written prior rest id _ b]
  exact ⟨each_version_finishes operation ⟨n,oldOwner,false⟩, each_version_finishes operation ⟨n,oldOwner,true⟩⟩

/-- In transaction.go the last staged write of the document supplies the
entry Text. A directory uses spec.md and a flat card uses the empty suffix. -/
def finalBytes (path : Address) (old : α) (ws : List (Address × α)) : α :=
  ws.foldl (fun v w => if path = w.1 then w.2 else v) old

theorem producer_text (d : Disk Address α) (a : Address) (old : α)
    (ws : List (Address × α)) (h : d a = some old) :
    writeAll d ws a = some (finalBytes a old ws) := by
  induction ws generalizing d old with
  | nil => exact h
  | cons w ws ih =>
    apply ih
    by_cases eq : a = w.1 <;> simp [put, eq, h]

/-- The entry's before and after views agree with the generated rename and
relocated-document guards even when no staged write changes its spec. -/
theorem physical_entry_prefix [DecidableEq α] (d : Disk Address α)
    (ws : List (Address × α)) (m : Move) (doc : List String) (old : α)
    (left right : List Move) (before : ∀ x ∈ left, m.name ≠ x.name)
    (after : ∀ x ∈ right, m.name ≠ x.name)
    (present : d (m.srcPath doc) = some old) (vacant : d (m.dstPath doc) = none)
    (noWrite : ∀ w ∈ ws, m.dstPath doc ≠ w.1) :
    let bytes := finalBytes (m.srcPath doc) old ws
    let disk := writeAll d ws
    let expected := some ({source := none, destination := some bytes} : FileImage α)
    publishRename bytes (observe (renameAll disk left) m doc) = expected ∧
    publishRename bytes (observe (renameAll disk (left ++ m :: right)) m doc) = expected := by
  dsimp only
  rw [before_rename left m doc before, after_rename left right m doc before after]
  simp only [observe, producer_text d _ old ws present, unwritten _ _ noWrite, vacant]
  exact ⟨each_entry_finishes (.rename _ false), each_entry_finishes (.rename _ true)⟩

/-- Relocating cards preserves a completed write to the service group even at
an intermediate cut where only some of the cards have moved. -/
theorem stationary_receipt (d : Disk Address α) (key : Address) (body : α)
    (early late : List (Address × α)) (moves : List Move)
    (unique : ∀ w ∈ late, key ≠ w.1) (separate : ∀ m ∈ moves, key.name ≠ m.name) :
    renameAll (writeAll d (early ++ (key,body) :: late)) moves key = some body := by
  rw [unaffected_by_moves moves key separate, written early late key body unique]

/-- For any split of the entry pass, derive the JournalPrefix file image from
the actual last write and directory moves. The two branches distinguish whether
the unique owner of this path occurs in the durable prefix. -/
theorem file_image_at_entry_cut [DecidableEq α] (d : Disk Address α) (m : Move) (tail : List String)
    (before : Option α) (after : α) (early late : List (Address × α)) (moves : List Move)
    (unique : ∀ w ∈ late, m.srcPath tail ≠ w.1)
    (free : ∀ w ∈ early ++ (m.srcPath tail,after) :: late, m.dstPath tail ≠ w.1)
    (vacant : d (m.dstPath tail) = none)
    (pending : List Move) (belongs : m ∈ moves ++ pending)
    (names : (moves ++ pending).Pairwise (fun a b => a.name ≠ b.name)) :
    let files := writeAll d (early ++ (m.srcPath tail,after) :: late)
    let cut := if (moves.map Move.name).contains m.name then FileCut.relocated else FileCut.written
    observe (renameAll files moves) m tail = (StagedFile.mk before after cut).image := by
  by_cases seen : m ∈ moves
  · obtain ⟨left, right, rfl⟩ := List.append_of_mem seen
    have pre := (List.pairwise_append.mp names).1
    have h₁ (x) (hx : x ∈ left) : m.name ≠ x.name :=
      Ne.symm ((List.pairwise_append.mp pre).2.2 x hx m (by simp))
    have h₂ := (List.pairwise_cons.mp (List.pairwise_append.mp pre).2.1).1
    simp [after_rename left right m tail h₁ h₂, written early late _ after unique, StagedFile.image]
  · have pendingOwner := (List.mem_append.mp belongs).resolve_left seen
    have untouched (x) (hx : x ∈ moves) : m.name ≠ x.name :=
      Ne.symm ((List.pairwise_append.mp names).2.2 x hx m pendingOwner)
    have absent : m.name ∉ moves.map Move.name := by
      intro h
      obtain ⟨x,hx,eq⟩ := List.mem_map.mp h
      exact untouched x hx eq.symm
    dsimp only
    rw [before_rename moves m tail untouched]
    simp [observe, written early late _ after unique,
      unwritten _ _ free, vacant, absent, StagedFile.image]

/-- The storage precondition of a newly created entry is absence at its
document path. Replaying the creation after the write consumes the same bytes. -/
theorem physical_create_prefix [DecidableEq α] (d : Disk Address α) (key : Address) (body : α)
    (early late : List (Address × α)) (missing : d key = none)
    (before : ∀ w ∈ early, key ≠ w.1) (after : ∀ w ∈ late, key ≠ w.1) :
    publishCreate body (writeAll d early key) = some body ∧
    publishCreate body (writeAll d (early ++ (key,body) :: late) key) = some body := by
  rw [unwritten early key before, missing, written early late key body after]
  simp [publishCreate, create_table, enumV]

def audited := [``physical_create_prefix, ``producer_text, ``physical_entry_prefix, ``stationary_receipt, ``file_image_at_entry_cut, ``unwritten, ``written, ``unaffected_by_moves, ``before_rename, ``after_rename,
  ``physical_file_prefix, ``physical_unwritten_file, ``physical_version_prefix]

end KanderFormal.Proofs.JournalPaths
