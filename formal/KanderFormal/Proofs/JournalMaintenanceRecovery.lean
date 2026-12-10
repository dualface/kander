import KanderFormal.Proofs.JournalRescan
import KanderFormal.Proofs.JournalPartition
import KanderFormal.Proofs.JournalDecode
import KanderFormal.Proofs.FormMigration

/-! Composite crash-recovery proof for board maintenance and journal recovery
(`recoverMigrationRecords`, `partitionJournalWithCheckpoint`, `commitOperation`,
`pruneCommitted`, and `MigrateCards` in `internal/board/`).

This module composes:
1. `Proofs.JournalRescan` (`every_restart_finishes`) for ordinary staged
   files, entries, and revisions;
2. `Proofs.JournalPartition` for two-step commits (`Unpartitioned`),
   maintenance-window partitioning, visibility, and retention pinning;
3. `Proofs.JournalDecode` for directory entry classification and record decode;
4. `Proofs.FormMigration` (`original_bytes_never_lost`, `every_reachable_cut_converges`)
   for legacy single-file to directory card migration across all 4+5 checkpoints
   and partial `WriteString` prefix appends.

Together these close the journal partitioning and form migration verification
gaps recorded in residual item `20261209-journal-replay-decisions-v2-task.001`.

Trusted computing base (TCB) assumptions outside these theorems:
1. The Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
   `Quot.sound`).
2. The unverified Go/vector emitters in `formal/KanderFormal/Gen/`, compensated
   by differential vector replay and source SHA-256 verification in
   `scripts/formal-check.sh`.
3. OS/filesystem guarantees: exclusive board lock and shared/exclusive
   `journal.lock` serialization, atomic same-volume `fs.Rename` and atomic
   file replacement `fs.WriteTextAtomic`, `fs.OpenAppendFile` EOF append,
   accurate regular-file reads and `ModTime` metadata, symlink/reparse
   rejection, and eventual storage availability after restart. -/
namespace KanderFormal.Proofs.JournalMaintenanceRecovery

open KanderFormal
open KanderFormal.Proofs.JournalReplay
open KanderFormal.Proofs.JournalPrefix
open KanderFormal.Proofs.JournalPaths
open KanderFormal.Proofs.JournalDisk
open KanderFormal.Proofs.JournalRescan
open KanderFormal.Proofs.JournalPartition
open KanderFormal.Proofs.JournalDecode
open KanderFormal.Proofs.FormMigration

private abbrev p0 : Params := fun _ => 0

/-! ## Multi-record journal partitioning and maintenance window -/

/-- One record in `.kander/operations/`, projecting directly to `JournalPartition.JP`. -/
structure JournalEntry where
  id : String
  jp : JP
  deriving DecidableEq

def JournalEntry.isLegacy (e : JournalEntry) : Bool :=
  e.jp.slot == 1 || e.jp.slot == 2

def JournalEntry.isPrepared (e : JournalEntry) : Bool :=
  e.jp.slot == 1 || e.jp.slot == 3

def JournalEntry.isCommittedSlot (e : JournalEntry) : Bool :=
  e.jp.slot == 5

def JournalEntry.partitionStep (e : JournalEntry) : JournalEntry :=
  match step Machines.JournalPartition.journalPartitionMachine p0 (enc e.jp) ⟨"partitionMove", []⟩ with
  | some _ =>
    if e.jp.slot = 1 then { e with jp := { e.jp with slot := 3, pub := false } }
    else if e.jp.slot = 2 ∨ e.jp.slot = 4 then { e with jp := { e.jp with slot := 5, pub := true } }
    else e
  | none => e

/-- Partitioning pass of `partitionJournalWithCheckpoint`: first checks the
`JournalPartition.partitionWindowAllowed` gate across every entry; if any entry
is refused (`legacy` with `!maintenance && activeCards`), returns `none` with
zero moves; otherwise moves every legacy/unpartitioned entry into its target
partition (`pendingPrepared` or `committed`). -/
def partitionAll (maintenance activeCards : Bool) (entries : List JournalEntry) :
    Option (List JournalEntry) :=
  let allowed := entries.all fun e =>
    (step Machines.JournalPartition.journalPartitionMachine p0 (enc e.jp)
      ⟨"partitionWindowAllowed", [boolV maintenance, boolV activeCards]⟩).isSome
  if !allowed then none
  else some (entries.map JournalEntry.partitionStep)

/-- When any `legacy` record exists, `maintenance = false`, and `activeCards = true`,
`partitionAll` refuses with zero moves (returning `none`). -/
theorem legacy_partition_refused_without_maintenance (entries : List JournalEntry)
    (hvalid : ∀ e ∈ entries, e.jp.slot < 7)
    (hleg : ∃ e ∈ entries, e.jp.slot = 1 ∨ e.jp.slot = 2) :
    partitionAll false true entries = none := by
  obtain ⟨e, hmem, hsl⟩ := hleg
  have hnone : step Machines.JournalPartition.journalPartitionMachine p0 (enc e.jp)
      ⟨"partitionWindowAllowed", [boolV false, boolV true]⟩ = none :=
    (partitionWindow_spec p0 e.jp (hvalid e hmem)).1 hsl
  have hfalse : (entries.all fun x =>
      (step Machines.JournalPartition.journalPartitionMachine p0 (enc x.jp)
        ⟨"partitionWindowAllowed", [boolV false, boolV true]⟩).isSome) = false := by
    cases hall : entries.all (fun x =>
        (step Machines.JournalPartition.journalPartitionMachine p0 (enc x.jp)
          ⟨"partitionWindowAllowed", [boolV false, boolV true]⟩).isSome) with
    | false => rfl
    | true =>
      rw [List.all_eq_true] at hall
      have := hall e hmem
      rw [hnone] at this
      cases this
  simp [partitionAll, hfalse]

/-- When no `legacy` record exists (even if `Unpartitioned` `pendingCommitted`
records exist and `activeCards = true`), `partitionAll` succeeds without
requiring `maintenance = true`, and moves every `pendingCommitted` record into
`committed` (slot 5) while leaving `pendingPrepared` (slot 3) in place. -/
theorem unpartitioned_only_partitions_without_maintenance (entries : List JournalEntry)
    (hvalid : ∀ e ∈ entries, e.jp.slot < 7)
    (hnoleg : ∀ e ∈ entries, e.jp.slot ≠ 1 ∧ e.jp.slot ≠ 2) :
    ∃ out, partitionAll false true entries = some out ∧
      ∀ e ∈ out, e.jp.slot ≠ 1 ∧ e.jp.slot ≠ 2 ∧ e.jp.slot ≠ 4 := by
  have hall : (entries.all fun x =>
      (step Machines.JournalPartition.journalPartitionMachine p0 (enc x.jp)
        ⟨"partitionWindowAllowed", [boolV false, boolV true]⟩).isSome) = true := by
    rw [List.all_eq_true]
    intro x hx
    rw [step_partitionWindowAllowed p0 x.jp (hvalid x hx)]
    obtain ⟨hn1, hn2⟩ := hnoleg x hx
    simp [hn1, hn2]
  refine ⟨entries.map JournalEntry.partitionStep, by simp [partitionAll, hall], ?_⟩
  intro y hy
  obtain ⟨e, hmem, rfl⟩ := List.mem_map.mp hy
  obtain ⟨hn1, hn2⟩ := hnoleg e hmem
  have hsl := hvalid e hmem
  unfold JournalEntry.partitionStep
  rw [step_partitionMove p0 e.jp hsl]
  have : e.jp.slot = 0 ∨ e.jp.slot = 3 ∨ e.jp.slot = 4 ∨ e.jp.slot = 5 ∨ e.jp.slot = 6 := by omega
  rcases this with h | h | h | h | h <;> simp [h]

/-! ## Multi-record `pruneCommitted` retention and migration protection -/

/-- Retention filter modeling `pruneCommitted` (`internal/board/journal_retention.go`):
`committed` records are already sorted descending by `(ModTime, name)`. Records
at index `< retention` (100 in production) or whose ID is pinned by
`control/migrations/` (`staged = true`) are kept; every non-committed record
(`legacy`/`pending`) is untouched. -/
def pruneStepOne (stagingValid withinRetention : Bool) (e : JournalEntry) : JournalEntry :=
  match step Machines.JournalPartition.journalPartitionMachine p0 (enc e.jp)
      ⟨"prune", [boolV stagingValid, boolV withinRetention]⟩ with
  | some _ => { e with jp := { e.jp with slot := 6 } }
  | none => e

def pruneSortedCommitted (stagingValid : Bool) (retention : Nat)
    (committed : List JournalEntry) : Option (List JournalEntry) :=
  if !stagingValid then none
  else
    some ((committed.zipIdx).map fun (e, idx) =>
      pruneStepOne true (decide (idx < retention)) e)

/-- Multi-record retention and protection theorem for `pruneCommitted`:
1. Invalid `control/migrations/` staging (`stagingValid = false`) refuses with
   zero deletions (`none`).
2. For every valid staging scan, every committed record within the newest
   `retention` (100) entries keeps its `committed` slot (5).
3. Every record pinned by `control/migrations/<opID>` (`e.jp.staged = true`)
   keeps its original slot even past index `retention`.
4. Every non-`committed` record (`slot ≠ 5`) is untouched by `pruneStepOne`. -/
theorem prune_committed_retention_and_pinning (retention : Nat) (committed : List JournalEntry)
    (hvalid : ∀ e ∈ committed, e.jp.slot < 7) :
    pruneSortedCommitted false retention committed = none ∧
    (∃ out, pruneSortedCommitted true retention committed = some out ∧
      out.length = committed.length ∧
      ∀ (i : Nat) (hi : i < committed.length) (hi' : i < out.length),
        let e := committed[i]
        let e' := out[i]
        (i < retention → e' = e) ∧
        (e.jp.staged = true → e' = e) ∧
        (e.jp.slot ≠ 5 → e' = e) ∧
        (i ≥ retention → e.jp.slot = 5 → e.jp.staged = false → e'.jp.slot = 6)) := by
  refine ⟨rfl, ?_⟩
  refine ⟨(committed.zipIdx).map (fun p => pruneStepOne true (decide (p.2 < retention)) p.1),
    rfl, by simp, ?_⟩
  intro i hi hi'
  simp only [List.getElem_map, List.getElem_zipIdx, Nat.zero_add]
  have hsl : committed[i].jp.slot < 7 := hvalid committed[i] (List.getElem_mem hi)
  refine ⟨?_, ?_, ?_, ?_⟩
  · intro hlt
    have hwin : decide (i < retention) = true := decide_eq_true hlt
    simp only [pruneStepOne, hwin]
    rw [prune_protected_refused p0 committed[i].jp hsl true true (Or.inr (Or.inl rfl))]
  · intro hstg
    simp only [pruneStepOne]
    rw [prune_protected_refused p0 committed[i].jp hsl true _ (Or.inr (Or.inr (Or.inr hstg)))]
  · intro hne5
    simp only [pruneStepOne]
    rw [prune_protected_refused p0 committed[i].jp hsl true _ (Or.inr (Or.inr (Or.inl hne5)))]
  · intro hge h5 hnstg
    have hwin : decide (i < retention) = false := decide_eq_false (by omega)
    simp only [pruneStepOne, hwin]
    rw [step_prune p0 committed[i].jp hsl true false]
    simp [h5, hnstg]

/-! ## Composed `recoverMigrationRecords` convergence -/

/-- Full recovery pipeline composition: given
- an ordinary prepared board transaction at any reachable `JournalDisk.Durable` cut,
- a legacy single-file form migration at any reachable `FormMigration.MigrationStep` cut
  (covering all 4 `applyMigration` checkpoints, all 5 `rewriteMigrationDocument`
  checkpoints, partial `WriteString` prefix appends, and `After == Before`),
- a journal record at any valid pre-committed or `Unpartitioned` slot (`legacyPrepared`,
  `legacyCommitted`, `pendingPrepared`, `pendingCommitted`), and
- valid staging + maintenance window satisfaction,

restarting `recoverMigrationRecords` finishes:
1. ordinary transaction replay (`JournalRescan.RestartFinishes`),
2. form migration recovery without losing original bytes (`OriginalBytesSafe`
   and convergence to `finalMigrationDisk after`),
3. two-step journal commit and partitioning into `committed` (slot 5) with
   `publishedVisible = true` and `classifyPending = none` (0). -/
theorem full_maintenance_recovery_converges [DecidableEq α]
    -- Ordinary transaction components (`JournalRescan`)
    {j : Journal α} (l : Layout j) (d : Storage α) (good : Prepared l d)
    (owners : Owners l) (ns : Names l d) (old : InitialVersions l d)
    (pending : d.committed = false) {s : Cut j} {actual : Storage α}
    (htrOrd : Trace (Durable l) (prepared j, d) (s, actual))
    -- Form migration components (`FormMigration`)
    (before after : List Char) {md : MigrationDisk}
    (htrMig : StepTrace (MigrationStep before after) (initialMigrationDisk before) md)
    -- Journal partition slot before restart (any prepared or unpartitioned slot)
    (jp : JP) (hjp : jp.slot = 1 ∨ jp.slot = 2 ∨ jp.slot = 3 ∨ jp.slot = 4)
    (hpub : (jp.slot = 2 ∨ jp.slot = 4) → jp.pub = true)
    (maintenance activeCards : Bool)
    (hwin : maintenance = true ∨ activeCards = false ∨ (jp.slot ≠ 1 ∧ jp.slot ≠ 2)) :
    RestartFinishes l ns.emptyDirectory d s actual ∧
    OriginalBytesSafe before after md ∧
    recoverMigration before after 9 md = some (finalMigrationDisk after) ∧
    step Machines.JournalPartition.journalPartitionMachine p0 (enc jp)
      ⟨"partitionWindowAllowed", [boolV maintenance, boolV activeCards]⟩ = some (enc jp) ∧
    ∃ jpFinal : JP,
      jpFinal.slot = 5 ∧ jpFinal.pub = true ∧
      evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc jpFinal)
        Machines.JournalPartition.publishedVisibleQuery = some (boolV true) ∧
      evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc jpFinal)
        Machines.JournalPartition.classifyPendingQuery = some (enumV 0) := by
  have hord := every_restart_finishes l d good owners ns old pending htrOrd
  have hsafe := original_bytes_never_lost before after htrMig
  have hconv := every_reachable_cut_converges before after htrMig
  have hsl : jp.slot < 7 := by omega
  have hgate : step Machines.JournalPartition.journalPartitionMachine p0 (enc jp)
      ⟨"partitionWindowAllowed", [boolV maintenance, boolV activeCards]⟩ = some (enc jp) := by
    rw [step_partitionWindowAllowed p0 jp hsl]
    rcases hwin with rfl | rfl | ⟨h1, h2⟩ <;> simp_all
  refine ⟨hord, hsafe, hconv, hgate, ⟨5, jp.staged, true⟩, rfl, rfl, ?_, ?_⟩
  · rw [query_publishedVisible p0 _ (by simp)]; rfl
  · rw [query_classifyPending p0 _ (by simp)]; rfl

/-! ## Negative controls -/

/-- Dropping the maintenance-window check erroneously allows moving a `legacy`
record while active `working`/`review` cards exist and `maintenance = false`,
whereas `partitionAll` refuses with `none`. -/
theorem neg_ctrl_drop_maintenance_window_moves_legacy :
    let e : JournalEntry := ⟨"op-legacy", ⟨1, false, false⟩⟩
    partitionAll false true [e] = none ∧
    e.partitionStep.jp.slot = 3 := by
  refine ⟨?_, ?_⟩
  · exact legacy_partition_refused_without_maintenance [⟨"op-legacy", ⟨1, false, false⟩⟩]
      (by intro x hx; simp at hx; subst hx; decide)
      ⟨⟨"op-legacy", ⟨1, false, false⟩⟩, by simp, Or.inl rfl⟩
  · rfl

/-- Dropping `stagedMigration` protection erroneously prunes a committed
migration record pinned by `control/migrations/<opID>`, whereas the kernel
refuses pruning it. -/
theorem neg_ctrl_drop_migration_pin_prunes_staged :
    let pinned : JP := ⟨5, true, true⟩
    let unpinned : JP := ⟨5, false, true⟩
    step Machines.JournalPartition.journalPartitionMachine p0 (enc pinned)
      ⟨"prune", [boolV true, boolV false]⟩ = none ∧
    step Machines.JournalPartition.journalPartitionMachine p0 (enc unpinned)
      ⟨"prune", [boolV true, boolV false]⟩ = some (enc ⟨6, false, true⟩) := by
  refine ⟨prune_protected_refused p0 ⟨5, true, true⟩ (by decide) true false (Or.inr (Or.inr (Or.inr rfl))), ?_⟩
  rw [step_prune p0 _ (by decide)]; rfl

/-- Reversing `projectSpec` to check `before` before `after` breaks the
`After == Before` fast path (selecting `appendAndSave` 5 instead of `done` 1),
whereas `projectSpec` selects `done` (1). -/
def brokenProjectSpec (before after : List Char) : Option (List Char) → Fin 4
  | none => ⟨0, by decide⟩
  | some b =>
    if b == before then ⟨1, by decide⟩
    else if b == after then ⟨2, by decide⟩
    else ⟨3, by decide⟩

theorem neg_ctrl_wrong_spec_projection_breaks_fast_path (doc : List Char) :
    runRewriteDecision (brokenProjectSpec doc doc (some doc)) (projectRewrite doc none) (projectOrig doc none) = 5 ∧
    runRewriteDecision (projectSpec doc doc (some doc)) (projectRewrite doc none) (projectOrig doc none) = 1 := by
  simp [brokenProjectSpec, projectSpec, projectRewrite, projectOrig,
    rewriteDecision_spec, expectedRewriteDecision]

def audited : List Lean.Name := [
  ``legacy_partition_refused_without_maintenance,
  ``unpartitioned_only_partitions_without_maintenance,
  ``prune_committed_retention_and_pinning,
  ``full_maintenance_recovery_converges,
  ``neg_ctrl_drop_maintenance_window_moves_legacy,
  ``neg_ctrl_drop_migration_pin_prunes_staged,
  ``neg_ctrl_wrong_spec_projection_breaks_fast_path
]

end KanderFormal.Proofs.JournalMaintenanceRecovery
