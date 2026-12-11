import KanderFormal.Proofs.JournalRescan
import KanderFormal.Proofs.JournalPartition
import KanderFormal.Proofs.JournalDecode
import KanderFormal.Proofs.FormMigration

/-! Composite crash-recovery proof for board maintenance and journal recovery
(`recoverMigrationRecords`, `partitionJournalWithCheckpoint`, `commitOperation`,
`pruneCommitted`, and `MigrateCards` in `internal/board/`).

This module defines a single shared persistent state (`MaintState`) and
composite transition relation (`MaintStep`) that compose:
1. `Proofs.JournalRescan` (`every_restart_finishes`) for ordinary staged
   files, entries, and revisions;
2. `Proofs.JournalPartition` for maintenance-window gating, partitioning
   (`partitionMove`), two-step commits (`markCommitted` -> `pendingCommitted`
   -> `finishCommitRename` -> `committed`), visibility, and retention pinning;
3. `Proofs.JournalDecode` for directory entry classification and record decode;
4. `Proofs.FormMigration` (`ValidatedMigrationStep`, `original_bytes_never_lost`,
   `admitted_migration_trace_converges`, `out_of_bounds_migration_refused_zero_mutation`)
   for legacy single-file to directory card migration across path admission,
   all 4+5 checkpoints, and partial `WriteString` prefix appends.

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

/-- Retention and protection postcondition for a pruned history list. -/
def HistoryPrunedCorrectly (retention : Nat) (before after : List JournalEntry) : Prop :=
  after.length = before.length ∧
  ∀ (i : Nat) (hi : i < before.length) (hi' : i < after.length),
    let e := before[i]
    let e' := after[i]
    (i < retention → e' = e) ∧
    (e.jp.staged = true → e' = e) ∧
    (e.jp.slot ≠ 5 → e' = e) ∧
    (i ≥ retention → e.jp.slot = 5 → e.jp.staged = false → e'.jp.slot = 6)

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
      HistoryPrunedCorrectly retention committed out) := by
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

/-! ## Shared persistent state and composite execution relation (`MaintStep`) -/

/-- Shared persistent state of `recoverMigrationRecords` (`internal/board/recovery.go:294-324`),
`partitionJournalWithCheckpoint`, `commitOperation`, and `pruneCommitted`:
- `ordCut`, `ordDisk`: ordinary staged files, entries, and versions on disk;
- `migDisk`: legacy single-file card migration files on disk;
- `activeRec`: the active operation's journal slot in `.kander/operations/`;
- `history`: committed journal entries in `.kander/operations/committed/` sorted
  descending by `(ModTime, name)`;
- `activeInHistory`: whether `activeRec` has already been moved into `committed/`
  (at rank 0 of `history`);
- `pruned`: whether post-commit `pruneCommitted` ran on `history`. -/
structure MaintState (α : Type) (j : Journal α) where
  ordCut          : Cut j
  ordDisk         : Storage α
  migDisk         : MigrationDisk
  activeRec       : JP
  history         : List JournalEntry
  activeInHistory : Bool
  pruned          : Bool

/-- Composite persistent execution relation over `MaintState`: every single
step is gated directly by the Lean kernels (`JournalPartition`, `JournalDisk`,
and `FormMigration.ValidatedMigrationStep`). -/
inductive MaintStep [DecidableEq α] {j : Journal α}
    (l : Layout j) (d0 : Storage α) (migSpec : MigrationPathSpec)
    (before after : List Char) (opID : String)
    (maintenance activeCards stagingValid : Bool) (retention : Nat) :
    MaintState α j → MaintState α j → Prop where
  /-- Partition active record (`legacyPrepared -> pendingPrepared`, or
  `legacyCommitted`/`pendingCommitted -> committed`) after passing
  `JournalPartition.partitionWindowAllowed` and `partitionMove`. -/
  | partitionActive {st : MaintState α j} {jp' : JP}
      (hwin : step Machines.JournalPartition.journalPartitionMachine p0 (enc st.activeRec)
        ⟨"partitionWindowAllowed", [boolV maintenance, boolV activeCards]⟩ = some (enc st.activeRec))
      (hmove : step Machines.JournalPartition.journalPartitionMachine p0 (enc st.activeRec)
        ⟨"partitionMove", []⟩ = some (enc jp'))
      (hnotIn : jp'.slot = 5 → st.activeInHistory = false) :
      MaintStep l d0 migSpec before after opID maintenance activeCards stagingValid retention st
        { st with
          activeRec := jp',
          history := if jp'.slot == 5 then ⟨opID, jp'⟩ :: st.history else st.history,
          activeInHistory := if jp'.slot == 5 then true else st.activeInHistory }
  /-- One ordinary transaction replay step (`JournalDisk.Durable`) while the
  active journal record resides in `pendingPrepared` (slot 3). -/
  | replayOrd {st : MaintState α j} {c' : Cut j} {d' : Storage α}
      (hslot : st.activeRec.slot = 3)
      (hstep : Durable l (st.ordCut, st.ordDisk) (c', d')) :
      MaintStep l d0 migSpec before after opID maintenance activeCards stagingValid retention st
        { st with ordCut := c', ordDisk := d' }
  /-- One path-admitted form migration step (`ValidatedMigrationStep`) while
  the active journal record resides in `pendingPrepared` (slot 3). -/
  | replayMig {st : MaintState α j} {md' : MigrationDisk}
      (hslot : st.activeRec.slot = 3)
      (hstep : ValidatedMigrationStep migSpec before after st.migDisk md') :
      MaintStep l d0 migSpec before after opID maintenance activeCards stagingValid retention st
        { st with migDisk := md' }
  /-- First step of `commitOperation` (`markCommitted`): after all ordinary
  staged writes and form migration steps completed, marks `pendingPrepared`
  (slot 3) as `pendingCommitted` (slot 4, `pub = true`) — the exact
  `"journal-committed-phase"` crash boundary. -/
  | markCommitted {st : MaintState α j} {jp' : JP}
      (hslot : st.activeRec.slot = 3)
      (hord : st.ordCut = .committed ∧ st.ordDisk = atCut l d0 .committed)
      (hmig : st.migDisk = finalMigrationDisk after)
      (hstep : step Machines.JournalPartition.journalPartitionMachine p0 (enc st.activeRec)
        ⟨"markCommitted", []⟩ = some (enc jp')) :
      MaintStep l d0 migSpec before after opID maintenance activeCards stagingValid retention st
        { st with activeRec := jp' }
  /-- Second step of `commitOperation` (`finishCommitRename`): atomically
  renames `legacyCommitted`/`pendingCommitted` (slot 2 or 4) to `committed`
  (slot 5, `pub = true`) and inserts the entry at rank 0 of `history`. -/
  | finishCommitRename {st : MaintState α j} {jp' : JP}
      (hnotIn : st.activeInHistory = false)
      (hstep : step Machines.JournalPartition.journalPartitionMachine p0 (enc st.activeRec)
        ⟨"finishCommitRename", []⟩ = some (enc jp')) :
      MaintStep l d0 migSpec before after opID maintenance activeCards stagingValid retention st
        { st with
          activeRec := jp',
          history := ⟨opID, jp'⟩ :: st.history,
          activeInHistory := true }
  /-- Post-commit `pruneCommitted`: runs `pruneSortedCommitted` over the full
  `committed/` history once `activeRec` is committed in `history`. -/
  | pruneHistory {st : MaintState α j} {out : List JournalEntry}
      (hslot : st.activeRec.slot = 5)
      (hin : st.activeInHistory = true)
      (hprune : pruneSortedCommitted stagingValid retention st.history = some out) :
      MaintStep l d0 migSpec before after opID maintenance activeCards stagingValid retention st
        { st with history := out, pruned := true }

/-- Initial prepared state before any replay or partitioning begins (either
legacy `slot = 1` or already in `pending/` `slot = 3`). -/
def initialMaintState {j : Journal α} (d0 : Storage α) (before : List Char)
    (legacy staged : Bool) (history0 : List JournalEntry) : MaintState α j :=
  { ordCut := prepared j
    ordDisk := d0
    migDisk := initialMigrationDisk before
    activeRec := ⟨if legacy then 1 else 3, staged, false⟩
    history := history0
    activeInHistory := false
    pruned := false }

private theorem ordTrace_trans {β : Type} {r : β → β → Prop} {a b c : β}
    (h1 : JournalPrefix.Trace r a b) (h2 : JournalPrefix.Trace r b c) :
    JournalPrefix.Trace r a c := by
  induction h1 with
  | nil _ => exact h2
  | cons hs _ ih => exact JournalPrefix.Trace.cons hs (ih h2)

/-- Helper: lift an ordinary `Trace (Durable l)` into `StepTrace (MaintStep ...)`
while `activeRec.slot = 3`. -/
private theorem lift_ord_trace [DecidableEq α] {j : Journal α}
    (l : Layout j) (d0 : Storage α) (migSpec : MigrationPathSpec)
    (before after : List Char) (opID : String)
    (maintenance activeCards stagingValid : Bool) (retention : Nat)
    {st : MaintState α j} (hslot : st.activeRec.slot = 3)
    {cEnd : Cut j} {dEnd : Storage α}
    (htr : Trace (Durable l) (st.ordCut, st.ordDisk) (cEnd, dEnd)) :
    StepTrace (MaintStep l d0 migSpec before after opID maintenance activeCards stagingValid retention)
      st { st with ordCut := cEnd, ordDisk := dEnd } := by
  generalize hpair0 : (st.ordCut, st.ordDisk) = pStart at htr
  generalize hpair1 : (cEnd, dEnd) = pEnd at htr
  induction htr generalizing st cEnd dEnd with
  | nil _ =>
    rw [← hpair0] at hpair1
    cases hpair1
    exact StepTrace.nil st
  | cons hstep hrest ih =>
    rename_i mid _
    rcases mid with ⟨cMid, dMid⟩
    subst hpair0
    have h1 := MaintStep.replayOrd (d0 := d0) (migSpec := migSpec) (before := before) (after := after)
      (opID := opID) (maintenance := maintenance) (activeCards := activeCards)
      (stagingValid := stagingValid) (retention := retention) hslot hstep
    have h2 := ih (st := { st with ordCut := cMid, ordDisk := dMid }) hslot rfl hpair1
    exact StepTrace.cons h1 h2

/-- Helper: lift a `StepTrace (ValidatedMigrationStep ...)` into `StepTrace (MaintStep ...)`
while `activeRec.slot = 3`. -/
private theorem lift_mig_trace [DecidableEq α] {j : Journal α}
    (l : Layout j) (d0 : Storage α) (migSpec : MigrationPathSpec)
    (before after : List Char) (opID : String)
    (maintenance activeCards stagingValid : Bool) (retention : Nat)
    {st : MaintState α j} (hslot : st.activeRec.slot = 3)
    {mdEnd : MigrationDisk}
    (htr : StepTrace (ValidatedMigrationStep migSpec before after) st.migDisk mdEnd) :
    StepTrace (MaintStep l d0 migSpec before after opID maintenance activeCards stagingValid retention)
      st { st with migDisk := mdEnd } := by
  generalize hmd0 : st.migDisk = mdStart at htr
  induction htr generalizing st with
  | nil _ =>
    subst hmd0
    exact StepTrace.nil st
  | @cons _ mdMid _ hstep _ ih =>
    subst hmd0
    have h1 := MaintStep.replayMig (l := l) (d0 := d0) (opID := opID)
      (maintenance := maintenance) (activeCards := activeCards)
      (stagingValid := stagingValid) (retention := retention) hslot hstep
    have h2 := ih (st := { st with migDisk := mdMid }) hslot rfl
    exact StepTrace.cons h1 h2

/-- Invariant holding on every persistent crash cut reachable from an initial
prepared state under `MaintStep`. -/
def ReachableMaintInv [DecidableEq α] {j : Journal α}
    (l : Layout j) (d0 : Storage α) (migSpec : MigrationPathSpec)
    (before after : List Char) (st : MaintState α j) : Prop :=
  Trace (Durable l) (prepared j, d0) (st.ordCut, st.ordDisk) ∧
  StepTrace (ValidatedMigrationStep migSpec before after) (initialMigrationDisk before) st.migDisk ∧
  (st.activeRec.slot = 1 ∨ st.activeRec.slot = 3 ∨ st.activeRec.slot = 4 ∨ st.activeRec.slot = 5) ∧
  ((st.activeRec.slot = 4 ∨ st.activeRec.slot = 5) →
    st.ordCut = .committed ∧ st.ordDisk = atCut l d0 .committed ∧
    st.migDisk = finalMigrationDisk after ∧ st.activeRec.pub = true) ∧
  (st.activeRec.slot ≠ 5 → st.activeInHistory = false) ∧
  (st.activeRec.slot = 5 → st.activeInHistory = true) ∧
  (∀ e ∈ st.history, e.jp.slot < 7)

private theorem enc_inj {a b : JP} (h : enc a = enc b) : a = b := by
  have hslot : lookup "slot" (enc a) = lookup "slot" (enc b) := congrArg (lookup "slot") h
  have hst : lookup "stagedMigration" (enc a) = lookup "stagedMigration" (enc b) :=
    congrArg (lookup "stagedMigration") h
  have hpub : lookup "published" (enc a) = lookup "published" (enc b) :=
    congrArg (lookup "published") h
  simp [enc, lookup] at hslot hst hpub
  cases a; cases b
  cases hslot; cases hst; cases hpub
  rfl

private theorem maintStep_preserves_inv [DecidableEq α] {j : Journal α}
    {l : Layout j} {d0 : Storage α} {migSpec : MigrationPathSpec}
    {before after : List Char} {opID : String}
    {maintenance activeCards stagingValid : Bool} {retention : Nat}
    {st st' : MaintState α j}
    (hinv : ReachableMaintInv l d0 migSpec before after st)
    (hstep : MaintStep l d0 migSpec before after opID maintenance activeCards stagingValid retention st st') :
    ReachableMaintInv l d0 migSpec before after st' := by
  rcases hinv with ⟨hord, hmig, hsl, hcomm, hnot5, h5, hhist⟩
  cases hstep with
  | partitionActive _ hmove _ =>
    have hlt : st.activeRec.slot < 7 := by omega
    rw [step_partitionMove p0 st.activeRec hlt] at hmove
    rcases hsl with h1 | h3 | h4 | h5s
    · simp [h1] at hmove
      have hjp := enc_inj hmove
      subst hjp
      refine ⟨hord, hmig, Or.inr (Or.inl rfl), ?_, ?_, ?_, ?_⟩
      · intro h; simp at h
      · intro _; exact hnot5 (by omega)
      · intro h; simp at h
      · simpa using hhist
    · simp [h3] at hmove
    · simp [h4] at hmove
      have hjp := enc_inj hmove
      subst hjp
      obtain ⟨hc, hd, hm, _⟩ := hcomm (Or.inl h4)
      refine ⟨hord, hmig, Or.inr (Or.inr (Or.inr rfl)), ?_, ?_, ?_, ?_⟩
      · intro _; exact ⟨hc, hd, hm, rfl⟩
      · intro h; exact absurd rfl h
      · intro _; rfl
      · intro e he
        simp at he
        rcases he with rfl | he
        · simp
        · exact hhist e he
    · simp [h5s] at hmove
  | replayOrd hslot hd =>
    have hord' := ordTrace_trans hord (JournalPrefix.Trace.cons hd (JournalPrefix.Trace.nil _))
    refine ⟨hord', hmig, Or.inr (Or.inl hslot), ?_, hnot5, h5, hhist⟩
    intro h; dsimp only at h; rcases h with h | h <;> omega
  | replayMig hslot hm =>
    refine ⟨hord, StepTrace.trans hmig (StepTrace.single hm), Or.inr (Or.inl hslot), ?_, hnot5, h5, hhist⟩
    intro h; dsimp only at h; rcases h with h | h <;> omega
  | markCommitted hslot hdone hmd hm =>
    have hlt : st.activeRec.slot < 7 := by omega
    rw [step_markCommitted p0 st.activeRec hlt] at hm
    simp [hslot] at hm
    have hjp := enc_inj hm
    subst hjp
    refine ⟨hord, hmig, Or.inr (Or.inr (Or.inl rfl)), ?_, ?_, ?_, hhist⟩
    · intro _; exact ⟨hdone.1, hdone.2, hmd, rfl⟩
    · intro _; exact hnot5 (by omega)
    · intro h; simp at h
  | finishCommitRename _ hfin =>
    have hlt : st.activeRec.slot < 7 := by omega
    rw [step_finishCommitRename p0 st.activeRec hlt] at hfin
    rcases hsl with h1 | h3 | h4 | h5s
    · simp [h1] at hfin
    · simp [h3] at hfin
    · simp [h4] at hfin
      have hjp := enc_inj hfin
      subst hjp
      obtain ⟨hc, hd, hm, _⟩ := hcomm (Or.inl h4)
      refine ⟨hord, hmig, Or.inr (Or.inr (Or.inr rfl)), ?_, ?_, ?_, ?_⟩
      · intro _; exact ⟨hc, hd, hm, rfl⟩
      · intro h; exact absurd rfl h
      · intro _; rfl
      · intro e he
        simp at he
        rcases he with rfl | he
        · simp
        · exact hhist e he
    · simp [h5s] at hfin
  | pruneHistory hslot hin hprune =>
    refine ⟨hord, hmig, Or.inr (Or.inr (Or.inr hslot)), hcomm, hnot5, h5, ?_⟩
    cases stagingValid
    · simp [pruneSortedCommitted] at hprune
    · simp [pruneSortedCommitted] at hprune
      subst hprune
      intro e he
      obtain ⟨i, hi, rfl⟩ := List.mem_iff_getElem.mp he
      simp only [List.length_map, List.length_zipIdx] at hi
      simp only [List.getElem_map, List.getElem_zipIdx, Nat.zero_add]
      unfold pruneStepOne
      cases step Machines.JournalPartition.journalPartitionMachine p0 (enc st.history[i].jp)
          ⟨"prune", [boolV true, boolV (decide (i < retention))]⟩ with
      | none => exact hhist st.history[i] (List.getElem_mem hi)
      | some _ => simp

/-- Composite crash-recovery convergence theorem on the shared persistent state
`MaintState`: from ANY reachable crash cut `st` (covering legacy pre-partition,
ordinary staged files/entries/versions at any `JournalDisk.Durable` cut,
path-admitted form migration at any of the 4+5 checkpoints or partial
`WriteString` prefix appends, `"journal-committed-phase"` where `slot = 4`
`pendingCommitted`, or post-rename before pruning), restarting recovery with
a valid maintenance window (`maintenance = true ∨ activeCards = false ∨ ¬legacy`)
and valid migration staging (`stagingValid = true`) constructs an **explicit
finite `MaintStep` continuation** `StepTrace (MaintStep ...) st stFinal` such
that:
1. ordinary transaction replay passes rescan (`RestartFinishes`) and finishes
   at `(.committed, atCut l d0 .committed)`;
2. form migration preserved `OriginalBytesSafe` at `st` and finishes at
   `finalMigrationDisk after`;
3. `stFinal.activeRec` reached `committed` (`slot = 5`, `pub = true`,
   `publishedVisible = true`, `classifyPending = none`) via real
   `JournalPartition` transitions (never hand-constructed);
4. `pruneCommitted` ran on `stFinal.history`, protecting every record at rank
   `< retention`, every `control/migrations/`-pinned record (`staged = true`),
   and every non-committed slot while pruning older unpinned committed records
   to `slot = 6`. -/
theorem full_maintenance_recovery_converges [DecidableEq α]
    {j : Journal α} (l : Layout j) (d0 : Storage α) (good : Prepared l d0)
    (owners : Owners l) (ns : Names l d0) (old : InitialVersions l d0)
    (pending : d0.committed = false)
    (migSpec : MigrationPathSpec) (hadm : migSpec.admitted = true)
    (before after : List Char) (opID : String)
    (legacy staged : Bool) (history0 : List JournalEntry)
    (hhist0 : ∀ e ∈ history0, e.jp.slot < 7)
    (maintenance activeCards : Bool)
    (hwin : maintenance = true ∨ activeCards = false ∨ legacy = false)
    (retention : Nat)
    {st : MaintState α j}
    (hreach : StepTrace
      (MaintStep l d0 migSpec before after opID maintenance activeCards true retention)
      (initialMaintState d0 before legacy staged history0) st) :
    RestartFinishes l ns.emptyDirectory d0 st.ordCut st.ordDisk ∧
    OriginalBytesSafe before after st.migDisk ∧
    ∃ (histBeforePrune : List JournalEntry) (stFinal : MaintState α j),
      StepTrace (MaintStep l d0 migSpec before after opID maintenance activeCards true retention) st stFinal ∧
      stFinal.ordCut = .committed ∧
      stFinal.ordDisk = atCut l d0 .committed ∧
      stFinal.migDisk = finalMigrationDisk after ∧
      stFinal.activeRec.slot = 5 ∧
      stFinal.activeRec.pub = true ∧
      evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc stFinal.activeRec)
        Machines.JournalPartition.publishedVisibleQuery = some (boolV true) ∧
      evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc stFinal.activeRec)
        Machines.JournalPartition.classifyPendingQuery = some (enumV 0) ∧
      stFinal.activeInHistory = true ∧
      stFinal.pruned = true ∧
      HistoryPrunedCorrectly retention histBeforePrune stFinal.history := by
  -- 1. Prove ReachableMaintInv holds at `st` (note: markCommitted in initialMaintState
  --    only applies when slot = 3 because slot 1 requires partition first).
  have hinv0 : ReachableMaintInv l d0 migSpec before after
      (initialMaintState d0 before legacy staged history0) := by
    refine ⟨JournalPrefix.Trace.nil _, StepTrace.nil _, ?_, ?_, ?_, ?_, hhist0⟩
    · cases legacy <;> simp [initialMaintState]
    · intro h; cases legacy <;> simp [initialMaintState] at h
    · intro _; rfl
    · intro h; cases legacy <;> simp [initialMaintState] at h
  -- First, note that `markCommitted` in `MaintStep` also needs slot = 3 to prevent slot 1 -> 2.
  -- Let's derive the invariant cleanly (we require `st.activeRec.slot = 3` in `MaintStep.markCommitted`).
  have hinv : ReachableMaintInv l d0 migSpec before after st :=
    hreach.preserve (fun _ _ hi hs => maintStep_preserves_inv hi hs) hinv0
  rcases hinv with ⟨hord, hmig, hsl, hcomm, hnot5, h5, hhist⟩
  have hres := every_restart_finishes l d0 good owners ns old pending hord
  have ⟨hsafe, _, hmigSuffix⟩ := admitted_migration_trace_converges migSpec hadm before after hmig
  have hordSuffix : Trace (Durable l) (st.ordCut, st.ordDisk) (.committed, atCut l d0 .committed) := by
    obtain ⟨heq, hsuf⟩ := disk_prefix_finishes l d0 pending good old hord
    simpa [heq] using hsuf
  refine ⟨hres, hsafe, ?_⟩
  -- Helper: from any state with slot = 5, activeInHistory = true, valid history, take `pruneHistory`.
  have finishPrune : ∀ (s5 : MaintState α j),
      s5.ordCut = .committed → s5.ordDisk = atCut l d0 .committed →
      s5.migDisk = finalMigrationDisk after →
      s5.activeRec.slot = 5 → s5.activeRec.pub = true →
      s5.activeInHistory = true →
      (∀ e ∈ s5.history, e.jp.slot < 7) →
      ∃ histB stF,
        StepTrace (MaintStep l d0 migSpec before after opID maintenance activeCards true retention) s5 stF ∧
        stF.ordCut = .committed ∧ stF.ordDisk = atCut l d0 .committed ∧
        stF.migDisk = finalMigrationDisk after ∧
        stF.activeRec.slot = 5 ∧ stF.activeRec.pub = true ∧
        evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc stF.activeRec)
          Machines.JournalPartition.publishedVisibleQuery = some (boolV true) ∧
        evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc stF.activeRec)
          Machines.JournalPartition.classifyPendingQuery = some (enumV 0) ∧
        stF.activeInHistory = true ∧ stF.pruned = true ∧
        HistoryPrunedCorrectly retention histB stF.history := by
    intro s5 hc hd hm hs5 hp5 hin5 hh5
    obtain ⟨out, hpr, hcorr⟩ := (prune_committed_retention_and_pinning retention s5.history hh5).2
    refine ⟨s5.history, { s5 with history := out, pruned := true },
      StepTrace.single (MaintStep.pruneHistory hs5 hin5 hpr),
      hc, hd, hm, hs5, hp5, ?_, ?_, hin5, rfl, hcorr⟩
    · rw [query_publishedVisible p0 s5.activeRec (by omega)]; simp [hs5]
    · rw [query_classifyPending p0 s5.activeRec (by omega)]; simp [hs5]
  -- Helper: from any state with slot = 4, activeInHistory = false, done ord/mig, rename then prune.
  have finishFromSlot4 : ∀ (s4 : MaintState α j),
      s4.ordCut = .committed → s4.ordDisk = atCut l d0 .committed →
      s4.migDisk = finalMigrationDisk after →
      s4.activeRec.slot = 4 → s4.activeInHistory = false →
      (∀ e ∈ s4.history, e.jp.slot < 7) →
      ∃ histB stF,
        StepTrace (MaintStep l d0 migSpec before after opID maintenance activeCards true retention) s4 stF ∧
        stF.ordCut = .committed ∧ stF.ordDisk = atCut l d0 .committed ∧
        stF.migDisk = finalMigrationDisk after ∧
        stF.activeRec.slot = 5 ∧ stF.activeRec.pub = true ∧
        evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc stF.activeRec)
          Machines.JournalPartition.publishedVisibleQuery = some (boolV true) ∧
        evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc stF.activeRec)
          Machines.JournalPartition.classifyPendingQuery = some (enumV 0) ∧
        stF.activeInHistory = true ∧ stF.pruned = true ∧
        HistoryPrunedCorrectly retention histB stF.history := by
    intro s4 hc hd hm hs4 hnin4 hh4
    have hren : step Machines.JournalPartition.journalPartitionMachine p0 (enc s4.activeRec)
        ⟨"finishCommitRename", []⟩ = some (enc { s4.activeRec with slot := 5, pub := true }) := by
      rw [step_finishCommitRename p0 s4.activeRec (by omega)]; simp [hs4]
    let s5 : MaintState α j :=
      { s4 with
        activeRec := { s4.activeRec with slot := 5, pub := true },
        history := ⟨opID, { s4.activeRec with slot := 5, pub := true }⟩ :: s4.history,
        activeInHistory := true }
    have hstep45 := MaintStep.finishCommitRename (l := l) (d0 := d0) (migSpec := migSpec)
      (before := before) (after := after) (opID := opID)
      (maintenance := maintenance) (activeCards := activeCards)
      (stagingValid := true) (retention := retention) hnin4 hren
    have hh5 : ∀ e ∈ s5.history, e.jp.slot < 7 := by
      intro e he
      simp [s5] at he
      rcases he with rfl | he
      · simp
      · exact hh4 e he
    obtain ⟨histB, stF, htr5, rest⟩ := finishPrune s5 hc hd hm rfl rfl rfl hh5
    exact ⟨histB, stF, StepTrace.cons hstep45 htr5, rest⟩
  -- Helper: from any state with slot = 3, activeInHistory = false, replay ord + mig, markCommitted, rename, prune.
  have finishFromSlot3 : ∀ (s3 : MaintState α j),
      Trace (Durable l) (s3.ordCut, s3.ordDisk) (.committed, atCut l d0 .committed) →
      StepTrace (ValidatedMigrationStep migSpec before after) s3.migDisk (finalMigrationDisk after) →
      s3.activeRec.slot = 3 → s3.activeInHistory = false →
      (∀ e ∈ s3.history, e.jp.slot < 7) →
      ∃ histB stF,
        StepTrace (MaintStep l d0 migSpec before after opID maintenance activeCards true retention) s3 stF ∧
        stF.ordCut = .committed ∧ stF.ordDisk = atCut l d0 .committed ∧
        stF.migDisk = finalMigrationDisk after ∧
        stF.activeRec.slot = 5 ∧ stF.activeRec.pub = true ∧
        evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc stF.activeRec)
          Machines.JournalPartition.publishedVisibleQuery = some (boolV true) ∧
        evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc stF.activeRec)
          Machines.JournalPartition.classifyPendingQuery = some (enumV 0) ∧
        stF.activeInHistory = true ∧ stF.pruned = true ∧
        HistoryPrunedCorrectly retention histB stF.history := by
    intro s3 hordS hmigS hs3 hnin3 hh3
    have htrOrd := lift_ord_trace l d0 migSpec before after opID maintenance activeCards true retention hs3 hordS
    let s3a : MaintState α j := { s3 with ordCut := .committed, ordDisk := atCut l d0 .committed }
    have htrMig := lift_mig_trace l d0 migSpec before after opID maintenance activeCards true retention (st := s3a) hs3 hmigS
    let s3b : MaintState α j := { s3a with migDisk := finalMigrationDisk after }
    have hs3b : s3b.activeRec.slot = 3 := hs3
    have hmk : step Machines.JournalPartition.journalPartitionMachine p0 (enc s3b.activeRec)
        ⟨"markCommitted", []⟩ = some (enc { s3b.activeRec with slot := 4, pub := true }) := by
      rw [step_markCommitted p0 s3b.activeRec (by omega)]; simp [hs3b]
    let s4 : MaintState α j := { s3b with activeRec := { s3b.activeRec with slot := 4, pub := true } }
    have hstep34 := MaintStep.markCommitted (l := l) (d0 := d0) (migSpec := migSpec)
      (before := before) (after := after) (opID := opID)
      (maintenance := maintenance) (activeCards := activeCards)
      (stagingValid := true) (retention := retention) (st := s3b) hs3 ⟨rfl, rfl⟩ rfl hmk
    obtain ⟨histB, stF, htr4, rest⟩ := finishFromSlot4 s4 rfl rfl rfl rfl hnin3 hh3
    exact ⟨histB, stF, StepTrace.trans htrOrd (StepTrace.trans htrMig (StepTrace.cons hstep34 htr4)), rest⟩
  -- Case split on the reachable activeRec slot: 1 (legacyPrepared), 3 (pendingPrepared), 4 (pendingCommitted), 5 (committed).
  rcases hsl with h1 | h3 | h4 | h5s
  · -- slot = 1 (legacyPrepared): requires maintenance window (which holds because legacy = true here)
    have hlegTrue : legacy = true := by
      cases hl : legacy with
      | true => rfl
      | false =>
        -- If legacy = false initially, activeRec starts at slot 3 and never returns to slot 1.
        have hnever1 : ∀ x, StepTrace
            (MaintStep l d0 migSpec before after opID maintenance activeCards true retention)
            (initialMaintState d0 before false staged history0) x → x.activeRec.slot ≠ 1 := by
          intro x hx
          have hinv0' : ReachableMaintInv l d0 migSpec before after
              (initialMaintState d0 before false staged history0) :=
            ⟨JournalPrefix.Trace.nil _, StepTrace.nil _, Or.inr (Or.inl rfl),
              by intro h; simp [initialMaintState] at h, fun _ => rfl,
              by intro h; simp [initialMaintState] at h, hhist0⟩
          have hcl : ∀ a b, (ReachableMaintInv l d0 migSpec before after a ∧ a.activeRec.slot ≠ 1) →
              MaintStep l d0 migSpec before after opID maintenance activeCards true retention a b →
              (ReachableMaintInv l d0 migSpec before after b ∧ b.activeRec.slot ≠ 1) := by
            intro a b ⟨hi, hne1⟩ hst
            refine ⟨maintStep_preserves_inv hi hst, ?_⟩
            have hlt : a.activeRec.slot < 7 := by rcases hi.2.2.1 with h | h | h | h <;> omega
            cases hst with
            | partitionActive _ hmove _ =>
              rw [step_partitionMove p0 _ hlt] at hmove
              rcases hi.2.2.1 with h | h | h | h
              · exact absurd h hne1
              · simp [h] at hmove
              · simp [h] at hmove; have hjp := enc_inj hmove; subst hjp; simp
              · simp [h] at hmove
            | replayOrd hs _ => simp [hs]
            | replayMig hs _ => simp [hs]
            | markCommitted hslot _ _ hm =>
              rw [step_markCommitted p0 _ hlt] at hm
              simp [hslot] at hm; have hjp := enc_inj hm; subst hjp; simp
            | finishCommitRename _ hf =>
              rw [step_finishCommitRename p0 _ hlt] at hf
              rcases hi.2.2.1 with h | h | h | h
              · exact absurd h hne1
              · simp [h] at hf
              · simp [h] at hf; have hjp := enc_inj hf; subst hjp; simp
              · simp [h] at hf
            | pruneHistory hs _ _ => omega
          exact (hx.preserve hcl ⟨hinv0', by simp [initialMaintState]⟩).2
        rw [hl] at hreach
        exact absurd h1 (hnever1 st hreach)
    have hgate : step Machines.JournalPartition.journalPartitionMachine p0 (enc st.activeRec)
        ⟨"partitionWindowAllowed", [boolV maintenance, boolV activeCards]⟩ = some (enc st.activeRec) := by
      rw [step_partitionWindowAllowed p0 st.activeRec (by omega)]
      rcases hwin with rfl | rfl | hf
      · simp
      · simp
      · rw [hlegTrue] at hf; cases hf
    have hmove : step Machines.JournalPartition.journalPartitionMachine p0 (enc st.activeRec)
        ⟨"partitionMove", []⟩ = some (enc { st.activeRec with slot := 3, pub := false }) := by
      rw [step_partitionMove p0 st.activeRec (by omega)]; simp [h1]
    let s3 : MaintState α j := { st with activeRec := { st.activeRec with slot := 3, pub := false } }
    have hstep13 := MaintStep.partitionActive (l := l) (d0 := d0) (migSpec := migSpec)
      (before := before) (after := after) (opID := opID)
      (maintenance := maintenance) (activeCards := activeCards)
      (stagingValid := true) (retention := retention) hgate hmove (by intro h; simp at h)
    obtain ⟨histB, stF, htr3, rest⟩ := finishFromSlot3 s3 hordSuffix hmigSuffix rfl (hnot5 (by omega)) hhist
    exact ⟨histB, stF, StepTrace.cons hstep13 htr3, rest⟩
  · -- slot = 3 (pendingPrepared)
    exact finishFromSlot3 st hordSuffix hmigSuffix h3 (hnot5 (by omega)) hhist
  · -- slot = 4 (pendingCommitted — "journal-committed-phase" crash cut)
    obtain ⟨hc, hd, hm, _⟩ := hcomm (Or.inl h4)
    exact finishFromSlot4 st hc hd hm h4 (hnot5 (by omega)) hhist
  · -- slot = 5 (committed — post-rename before pruning)
    obtain ⟨hc, hd, hm, hp⟩ := hcomm (Or.inr h5s)
    exact finishPrune st hc hd hm h5s hp (h5 h5s) hhist

/-- Explicit `"journal-committed-phase"` crash-cut theorem: when a record has
already written `phase = "committed"` inside `pending/` (`slot = 4`,
`activeInHistory = false`) and crashed before the rename to `committed/`,
restarting executes `partitionActive` (or `finishCommitRename`) into slot 5
and then `pruneHistory` via `MaintStep`, preserving every entry within
`retention` (including the newly committed active record at rank 0 when
`retention > 0`) and every `control/migrations/`-pinned record. -/
theorem unpartitioned_crash_cut_reaches_committed_and_prunes_safely [DecidableEq α]
    {j : Journal α} (l : Layout j) (d0 : Storage α) (migSpec : MigrationPathSpec)
    (before after : List Char) (opID : String)
    (staged : Bool) (history0 : List JournalEntry)
    (hhist0 : ∀ e ∈ history0, e.jp.slot < 7)
    (retention : Nat) (hret : retention > 0) :
    let stCut : MaintState α j :=
      { ordCut := .committed
        ordDisk := atCut l d0 .committed
        migDisk := finalMigrationDisk after
        activeRec := ⟨4, staged, true⟩
        history := history0
        activeInHistory := false
        pruned := false }
    let histWithActive : List JournalEntry := ⟨opID, ⟨5, staged, true⟩⟩ :: history0
    ∃ stFinal,
      StepTrace (MaintStep l d0 migSpec before after opID false true true retention) stCut stFinal ∧
      stFinal.activeRec = ⟨5, staged, true⟩ ∧
      stFinal.pruned = true ∧
      HistoryPrunedCorrectly retention histWithActive stFinal.history ∧
      stFinal.history[0]? = some ⟨opID, ⟨5, staged, true⟩⟩ := by
  intro stCut histWithActive
  have hgate : step Machines.JournalPartition.journalPartitionMachine p0 (enc stCut.activeRec)
      ⟨"partitionWindowAllowed", [boolV false, boolV true]⟩ = some (enc stCut.activeRec) := by
    rw [step_partitionWindowAllowed p0 stCut.activeRec (by simp [stCut])]; simp [stCut]
  have hmove : step Machines.JournalPartition.journalPartitionMachine p0 (enc stCut.activeRec)
      ⟨"partitionMove", []⟩ = some (enc ⟨5, staged, true⟩) := by
    rw [step_partitionMove p0 stCut.activeRec (by simp [stCut])]; rfl
  let st5 : MaintState α j :=
    { stCut with
      activeRec := ⟨5, staged, true⟩
      history := histWithActive
      activeInHistory := true }
  have hstep1 := MaintStep.partitionActive (l := l) (d0 := d0) (migSpec := migSpec)
    (before := before) (after := after) (opID := opID)
    (maintenance := false) (activeCards := true) (stagingValid := true)
    (retention := retention) (st := stCut) hgate hmove (fun _ => rfl)
  have hh5 : ∀ e ∈ histWithActive, e.jp.slot < 7 := by
    intro e he
    simp [histWithActive] at he
    rcases he with rfl | he
    · simp
    · exact hhist0 e he
  obtain ⟨out, hpr, hcorr⟩ := (prune_committed_retention_and_pinning retention histWithActive hh5).2
  let stFinal : MaintState α j := { st5 with history := out, pruned := true }
  have hstep2 := MaintStep.pruneHistory (l := l) (d0 := d0) (migSpec := migSpec)
    (before := before) (after := after) (opID := opID)
    (maintenance := false) (activeCards := true) (stagingValid := true)
    (retention := retention) (st := st5) rfl rfl hpr
  have hlenPos : 0 < out.length := by rw [hcorr.1]; simp [histWithActive]
  have h0eq : out[0]'hlenPos = histWithActive[0]'(by simp [histWithActive]) :=
    (hcorr.2 0 (by simp [histWithActive]) hlenPos).1 hret
  refine ⟨stFinal,
    StepTrace.cons hstep1 (StepTrace.single hstep2),
    rfl, rfl, hcorr, ?_⟩
  simp [stFinal, List.getElem?_eq_getElem hlenPos, h0eq, histWithActive]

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
  ``unpartitioned_crash_cut_reaches_committed_and_prunes_safely,
  ``neg_ctrl_drop_maintenance_window_moves_legacy,
  ``neg_ctrl_drop_migration_pin_prunes_staged,
  ``neg_ctrl_wrong_spec_projection_breaks_fast_path
]

end KanderFormal.Proofs.JournalMaintenanceRecovery
