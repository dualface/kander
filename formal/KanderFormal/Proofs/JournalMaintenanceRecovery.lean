import KanderFormal.Proofs.JournalRescan
import KanderFormal.Proofs.JournalPartition
import KanderFormal.Proofs.JournalDecode
import KanderFormal.Proofs.FormMigration
import KanderFormal.Proofs.JournalMaintenanceOrder

/-! Composite crash-recovery proof for board maintenance and journal recovery
(`recoverMigrationRecords`, `partitionJournalWithCheckpoint`, `commitOperation`,
`pruneCommitted`, and `MigrateCards` in `internal/board/`).

This module defines a single shared persistent state (`MaintState`) and
per-entry composite transition relation (`MaintStep`) that compose:
1. `Proofs.JournalRescan` (`every_restart_finishes`) for ordinary staged
   files, entries, and revisions;
2. `Proofs.JournalPartition` and `Proofs.JournalMaintenanceOrder` for
   maintenance-window gating, partitioning (`partitionMove`), two-step commits
   (`markCommitted` -> `pendingCommitted` -> `finishCommitRename` -> `committed`
   preserving `ModTime` in production `(ModTime, file.name)` order), visibility,
   and single-entry `pruneCommitted` deletion steps (`MaintStep.pruneOne`) that
   advance `activeRec.slot` to `6` (`pruned`) whenever the active record itself
   is deleted from disk, preserving exact `ActiveSlotMatchesHistory`;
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
   `journal.lock` serialization, atomic same-volume `fs.Rename` (preserving
   `ModTime`) and atomic file replacement `fs.WriteTextAtomic`,
   `fs.OpenAppendFile` EOF append, accurate regular-file reads and `ModTime`
   metadata, symlink/reparse rejection, and eventual storage availability after
   restart. -/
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
open KanderFormal.Proofs.JournalMaintenanceOrder

private abbrev p0 : Params := fun _ => 0

/-- Shared persistent state of `recoverMigrationRecords`,
`partitionJournalWithCheckpoint`, `commitOperation`, and `pruneCommitted`:
- `ordCut`, `ordDisk`: ordinary staged files, entries, and versions on disk;
- `migDisk`: legacy single-file card migration files on disk;
- `activeRec`: the active operation's physical journal slot (`1, 3, 4, 5`, or
  `6` once pruned from `committed/`);
- `history`: live records in `.kander/operations/committed/` sorted descending
  by production `(ModTime, file.name)` order;
- `activeInHistory`: whether `activeRec` has passed commit-rename into `committed/`. -/
structure MaintState (α : Type) (j : Journal α) where
  ordCut          : Cut j
  ordDisk         : Storage α
  migDisk         : MigrationDisk
  activeRec       : JP
  history         : List JournalEntry
  activeInHistory : Bool

/-- Composite persistent execution relation over `MaintState`: every single
step is gated directly by the Lean kernels (`JournalPartition`, `JournalDisk`,
and `FormMigration.ValidatedMigrationStep`), including single-entry `pruneOne`
deletion steps matching `checkpoint("journal-pruned")` after each removal in
`internal/board/journal_retention.go:90-112`. When `pruneOne` removes the entry
whose ID is `opID`, it advances `activeRec.slot` to `6` (`pruned`). -/
inductive MaintStep [DecidableEq α] {j : Journal α}
    (l : Layout j) (d0 : Storage α) (migSpec : MigrationPathSpec)
    (before after : List Char) (opID : String) (activeModTime : Nat)
    (maintenance activeCards stagingValid : Bool) (retention : Nat) :
    MaintState α j → MaintState α j → Prop where
  | partitionActive {st : MaintState α j} {jp' : JP}
      (hwin : step Machines.JournalPartition.journalPartitionMachine p0 (enc st.activeRec)
        ⟨"partitionWindowAllowed", [boolV maintenance, boolV activeCards]⟩ = some (enc st.activeRec))
      (hmove : step Machines.JournalPartition.journalPartitionMachine p0 (enc st.activeRec)
        ⟨"partitionMove", []⟩ = some (enc jp'))
      (hnotIn : jp'.slot = 5 → st.activeInHistory = false) :
      MaintStep l d0 migSpec before after opID activeModTime maintenance activeCards stagingValid retention st
        { st with
          activeRec := jp',
          history := if jp'.slot == 5 then insertByModTime ⟨opID, activeModTime, jp'⟩ st.history else st.history,
          activeInHistory := if jp'.slot == 5 then true else st.activeInHistory }
  | replayOrd {st : MaintState α j} {c' : Cut j} {d' : Storage α}
      (hslot : st.activeRec.slot = 3)
      (hstep : Durable l (st.ordCut, st.ordDisk) (c', d')) :
      MaintStep l d0 migSpec before after opID activeModTime maintenance activeCards stagingValid retention st
        { st with ordCut := c', ordDisk := d' }
  | replayMig {st : MaintState α j} {md' : MigrationDisk}
      (hslot : st.activeRec.slot = 3)
      (hstep : ValidatedMigrationStep migSpec before after st.migDisk md') :
      MaintStep l d0 migSpec before after opID activeModTime maintenance activeCards stagingValid retention st
        { st with migDisk := md' }
  | markCommitted {st : MaintState α j} {jp' : JP}
      (hslot : st.activeRec.slot = 3)
      (hord : st.ordCut = .committed ∧ st.ordDisk = atCut l d0 .committed)
      (hmig : st.migDisk = finalMigrationDisk after)
      (hstep : step Machines.JournalPartition.journalPartitionMachine p0 (enc st.activeRec)
        ⟨"markCommitted", []⟩ = some (enc jp')) :
      MaintStep l d0 migSpec before after opID activeModTime maintenance activeCards stagingValid retention st
        { st with activeRec := jp' }
  | finishCommitRename {st : MaintState α j} {jp' : JP}
      (hnotIn : st.activeInHistory = false)
      (hstep : step Machines.JournalPartition.journalPartitionMachine p0 (enc st.activeRec)
        ⟨"finishCommitRename", []⟩ = some (enc jp')) :
      MaintStep l d0 migSpec before after opID activeModTime maintenance activeCards stagingValid retention st
        { st with
          activeRec := jp',
          history := insertByModTime ⟨opID, activeModTime, jp'⟩ st.history,
          activeInHistory := true }
  | pruneOne {st : MaintState α j} {idx : Nat}
      (hslot : st.activeRec.slot = 5 ∨ st.activeRec.slot = 6)
      (hin : st.activeInHistory = true)
      (hidx : idx < st.history.length)
      (hstep : step Machines.JournalPartition.journalPartitionMachine p0
        (enc (st.history[idx]'hidx).jp)
        ⟨"prune", [boolV stagingValid, boolV (decide (idx < retention))]⟩ =
        some (enc { (st.history[idx]'hidx).jp with slot := 6 })) :
      MaintStep l d0 migSpec before after opID activeModTime maintenance activeCards stagingValid retention st
        { st with
          activeRec := if (st.history[idx]'hidx).id == opID then { st.activeRec with slot := 6 } else st.activeRec,
          history := st.history.eraseIdx idx }

def initialMaintState {j : Journal α} (d0 : Storage α) (before : List Char)
    (legacy staged : Bool) (history0 : List JournalEntry) : MaintState α j :=
  { ordCut := prepared j
    ordDisk := d0
    migDisk := initialMigrationDisk before
    activeRec := ⟨if legacy then 1 else 3, staged, false⟩
    history := history0
    activeInHistory := false }

private theorem ordTrace_trans {β : Type} {r : β → β → Prop} {a b c : β}
    (h1 : JournalPrefix.Trace r a b) (h2 : JournalPrefix.Trace r b c) :
    JournalPrefix.Trace r a c := by
  induction h1 with
  | nil _ => exact h2
  | cons hs _ ih => exact JournalPrefix.Trace.cons hs (ih h2)

private theorem lift_ord_trace [DecidableEq α] {j : Journal α}
    (l : Layout j) (d0 : Storage α) (migSpec : MigrationPathSpec)
    (before after : List Char) (opID : String) (activeModTime : Nat)
    (maintenance activeCards stagingValid : Bool) (retention : Nat)
    {st : MaintState α j} (hslot : st.activeRec.slot = 3)
    {cEnd : Cut j} {dEnd : Storage α}
    (htr : Trace (Durable l) (st.ordCut, st.ordDisk) (cEnd, dEnd)) :
    StepTrace (MaintStep l d0 migSpec before after opID activeModTime maintenance activeCards stagingValid retention)
      st { st with ordCut := cEnd, ordDisk := dEnd } := by
  generalize hpair0 : (st.ordCut, st.ordDisk) = pStart at htr
  generalize hpair1 : (cEnd, dEnd) = pEnd at htr
  induction htr generalizing st cEnd dEnd with
  | nil _ =>
    rw [← hpair0] at hpair1; cases hpair1; exact StepTrace.nil st
  | @cons _ mid _ hstep _ ih =>
    rcases mid with ⟨cMid, dMid⟩
    subst hpair0
    have h1 := MaintStep.replayOrd (d0 := d0) (migSpec := migSpec) (before := before) (after := after)
      (opID := opID) (activeModTime := activeModTime) (maintenance := maintenance)
      (activeCards := activeCards) (stagingValid := stagingValid) (retention := retention) hslot hstep
    have h2 := ih (st := { st with ordCut := cMid, ordDisk := dMid }) hslot rfl hpair1
    exact StepTrace.cons h1 h2

private theorem lift_mig_trace [DecidableEq α] {j : Journal α}
    (l : Layout j) (d0 : Storage α) (migSpec : MigrationPathSpec)
    (before after : List Char) (opID : String) (activeModTime : Nat)
    (maintenance activeCards stagingValid : Bool) (retention : Nat)
    {st : MaintState α j} (hslot : st.activeRec.slot = 3)
    {mdEnd : MigrationDisk}
    (htr : StepTrace (ValidatedMigrationStep migSpec before after) st.migDisk mdEnd) :
    StepTrace (MaintStep l d0 migSpec before after opID activeModTime maintenance activeCards stagingValid retention)
      st { st with migDisk := mdEnd } := by
  generalize hmd0 : st.migDisk = mdStart at htr
  induction htr generalizing st with
  | nil _ => subst hmd0; exact StepTrace.nil st
  | @cons _ mdMid _ hstep _ ih =>
    subst hmd0
    have h1 := MaintStep.replayMig (l := l) (d0 := d0) (opID := opID) (activeModTime := activeModTime)
      (maintenance := maintenance) (activeCards := activeCards)
      (stagingValid := stagingValid) (retention := retention) hslot hstep
    have h2 := ih (st := { st with migDisk := mdMid }) hslot rfl
    exact StepTrace.cons h1 h2

private theorem enc_inj {a b : JP} (h : enc a = enc b) : a = b := by
  have hslot : lookup "slot" (enc a) = lookup "slot" (enc b) := congrArg (lookup "slot") h
  have hst : lookup "stagedMigration" (enc a) = lookup "stagedMigration" (enc b) :=
    congrArg (lookup "stagedMigration") h
  have hpub : lookup "published" (enc a) = lookup "published" (enc b) :=
    congrArg (lookup "published") h
  simp [enc, lookup] at hslot hst hpub
  cases a; cases b; cases hslot; cases hst; cases hpub; rfl

private theorem pruneOne_preserves_active_slot {opID : String} {activeModTime : Nat} {staged : Bool}
    {activeRec : JP} {hist : List JournalEntry} {idx : Nat} (hidx : idx < hist.length)
    (hmatch : ActiveSlotMatchesHistory opID activeModTime staged activeRec hist)
    (hcnt : countID opID hist ≤ 1) :
    let rec' := if (hist[idx]'hidx).id == opID then { activeRec with slot := 6 } else activeRec
    ActiveSlotMatchesHistory opID activeModTime staged rec' (hist.eraseIdx idx) ∧
    countID opID (hist.eraseIdx idx) ≤ 1 := by
  have hce := countID_eraseIdx opID hist idx hidx
  by_cases hid : (hist[idx]'hidx).id = opID
  · have hbe : ((hist[idx]'hidx).id == opID) = true := beq_iff_eq.mpr hid
    simp only [hbe, ↓reduceIte] at hce ⊢
    have hcnt0 : countID opID (hist.eraseIdx idx) = 0 := by omega
    have hnoMem : ⟨opID, activeModTime, ⟨5, staged, true⟩⟩ ∉ hist.eraseIdx idx := by
      intro hmem
      have hall := (countID_eq_zero_iff opID (hist.eraseIdx idx)).mp hcnt0
      exact hall _ hmem rfl
    have hrec6 : ({ activeRec with slot := 6 } : JP) = ⟨6, staged, true⟩ := by
      rcases hmatch with ⟨rfl, _⟩ | ⟨rfl, _⟩ <;> rfl
    exact ⟨Or.inr ⟨hrec6, hnoMem⟩, by omega⟩
  · have hbe : ((hist[idx]'hidx).id == opID) = false := beq_false_of_ne hid
    simp only [hbe, Bool.false_eq_true, ↓reduceIte] at hce ⊢
    refine ⟨?_, by omega⟩
    rcases hmatch with ⟨hr5, hmem⟩ | ⟨hr6, hnot⟩
    · refine Or.inl ⟨hr5, mem_eraseIdx_of_ne hist idx hidx hmem ?_⟩
      intro heq; apply hid; exact congrArg JournalEntry.id heq.symm
    · refine Or.inr ⟨hr6, fun hmem => hnot (List.Sublist.subset (List.eraseIdx_sublist hist idx) hmem)⟩

/-- Invariant holding on every persistent crash cut reachable from an initial
prepared state under `MaintStep` (including every intermediate single-entry
`pruneOne` deletion prefix and physical `activeRec.slot = 6` when pruned). -/
def ReachableMaintInv [DecidableEq α] {j : Journal α}
    (l : Layout j) (d0 : Storage α) (migSpec : MigrationPathSpec)
    (before after : List Char) (opID : String) (activeModTime : Nat)
    (staged : Bool) (history0 : List JournalEntry) (retention : Nat)
    (st : MaintState α j) : Prop :=
  Trace (Durable l) (prepared j, d0) (st.ordCut, st.ordDisk) ∧
  StepTrace (ValidatedMigrationStep migSpec before after) (initialMigrationDisk before) st.migDisk ∧
  st.activeRec.staged = staged ∧
  (st.activeRec.slot = 1 ∨ st.activeRec.slot = 3 ∨ st.activeRec.slot = 4 ∨
    st.activeRec.slot = 5 ∨ st.activeRec.slot = 6) ∧
  ((st.activeRec.slot = 4 ∨ st.activeRec.slot = 5 ∨ st.activeRec.slot = 6) →
    st.ordCut = .committed ∧ st.ordDisk = atCut l d0 .committed ∧
    st.migDisk = finalMigrationDisk after ∧ st.activeRec.pub = true) ∧
  ((st.activeRec.slot ≠ 5 ∧ st.activeRec.slot ≠ 6) →
    st.activeInHistory = false ∧ st.history = history0) ∧
  ((st.activeRec.slot = 5 ∨ st.activeRec.slot = 6) →
    st.activeInHistory = true ∧
    ActiveSlotMatchesHistory opID activeModTime staged st.activeRec st.history ∧
    countID opID st.history ≤ 1 ∧
    HistoryProtectedFrom retention
      (insertByModTime ⟨opID, activeModTime, ⟨5, staged, true⟩⟩ history0) st.history) ∧
  (∀ e ∈ st.history, e.jp.slot < 7) ∧
  SortedByModTime st.history

theorem maintStep_preserves_inv [DecidableEq α] {j : Journal α}
    {l : Layout j} {d0 : Storage α} {migSpec : MigrationPathSpec}
    {before after : List Char} {opID : String} {activeModTime : Nat}
    {staged : Bool} {history0 : List JournalEntry}
    (hfresh : ∀ e ∈ history0, e.id ≠ opID)
    {maintenance activeCards stagingValid : Bool} {retention : Nat}
    {st st' : MaintState α j}
    (hinv : ReachableMaintInv l d0 migSpec before after opID activeModTime staged history0 retention st)
    (hstep : MaintStep l d0 migSpec before after opID activeModTime maintenance activeCards stagingValid retention st st') :
    ReachableMaintInv l d0 migSpec before after opID activeModTime staged history0 retention st' := by
  rcases hinv with ⟨hord, hmig, hstg, hsl, hcomm, hnot56, h56, hhist, hsort⟩
  have hcntBase : countID opID (insertByModTime ⟨opID, activeModTime, ⟨5, staged, true⟩⟩ history0) ≤ 1 := by
    rw [countID_insertByModTime, (countID_eq_zero_iff opID history0).mpr hfresh]; simp
  cases hstep with
  | partitionActive _ hmove _ =>
    have hlt : st.activeRec.slot < 7 := by omega
    rw [step_partitionMove p0 st.activeRec hlt] at hmove
    rcases hsl with h1 | h3 | h4 | h5s | h6s
    · simp [h1] at hmove
      have hjp := enc_inj hmove; subst hjp
      obtain ⟨hnin, hheq⟩ := hnot56 ⟨by omega, by omega⟩
      refine ⟨hord, hmig, hstg, Or.inr (Or.inl rfl), ?_, ?_, ?_, hhist, hsort⟩
      · intro h; simp at h
      · intro _; exact ⟨hnin, hheq⟩
      · intro h; simp at h
    · simp [h3] at hmove
    · simp [h4] at hmove
      have hjp := enc_inj hmove; subst hjp
      obtain ⟨hc, hd, hm, _⟩ := hcomm (Or.inl h4)
      obtain ⟨_, hheq⟩ := hnot56 ⟨by omega, by omega⟩
      have hrec : ({ st.activeRec with slot := 5, pub := true } : JP) = ⟨5, staged, true⟩ := by
        cases h : st.activeRec; simp [h] at hstg; simp [hstg]
      have hsort' : SortedByModTime (insertByModTime ⟨opID, activeModTime, ⟨5, staged, true⟩⟩ history0) := by
        rw [← hheq]; exact insertByModTime_sorted _ _ hsort
      refine ⟨hord, hmig, hstg, Or.inr (Or.inr (Or.inr (Or.inl rfl))), ?_, ?_, ?_, ?_, ?_⟩
      · intro _; exact ⟨hc, hd, hm, rfl⟩
      · intro h; simp at h
      · intro _
        simp only [beq_self_eq_true, ↓reduceIte, hrec, hheq]
        exact ⟨trivial, Or.inl ⟨rfl, (mem_insertByModTime _ _ _).mpr (Or.inl rfl)⟩, hcntBase,
          hsort', fun _ h => h, fun _ _ => rfl, fun _ h _ => h, fun _ h _ => h⟩
      · intro e he
        simp only [beq_self_eq_true, ↓reduceIte] at he
        rw [mem_insertByModTime] at he
        rcases he with rfl | he
        · simp
        · exact hhist e he
      · simp only [beq_self_eq_true, ↓reduceIte, hrec, hheq]; exact hsort'
    · simp [h5s] at hmove
    · simp [h6s] at hmove
  | replayOrd hs hdur =>
    refine ⟨ordTrace_trans hord (JournalPrefix.Trace.cons hdur (JournalPrefix.Trace.nil _)),
      hmig, hstg, hsl, ?_, hnot56, h56, hhist, hsort⟩
    intro h; dsimp only at h; omega
  | replayMig hs hms =>
    refine ⟨hord, StepTrace.trans hmig (StepTrace.single hms), hstg, hsl, ?_, hnot56, h56, hhist, hsort⟩
    intro h; dsimp only at h; omega
  | markCommitted hslot ho hm hmk =>
    have hlt : st.activeRec.slot < 7 := by omega
    rw [step_markCommitted p0 st.activeRec hlt] at hmk
    simp [hslot] at hmk
    have hjp := enc_inj hmk; subst hjp
    obtain ⟨hnin, hheq⟩ := hnot56 ⟨by omega, by omega⟩
    refine ⟨hord, hmig, hstg, Or.inr (Or.inr (Or.inl rfl)), ?_, ?_, ?_, hhist, hsort⟩
    · intro _; exact ⟨ho.1, ho.2, hm, rfl⟩
    · intro _; exact ⟨hnin, hheq⟩
    · intro h; simp at h
  | finishCommitRename _ hf =>
    have hlt : st.activeRec.slot < 7 := by omega
    rw [step_finishCommitRename p0 st.activeRec hlt] at hf
    rcases hsl with h1 | h3 | h4 | h5s | h6s
    · simp [h1] at hf
    · simp [h3] at hf
    · simp [h4] at hf
      have hjp := enc_inj hf; subst hjp
      obtain ⟨hc, hd, hm, _⟩ := hcomm (Or.inl h4)
      obtain ⟨_, hheq⟩ := hnot56 ⟨by omega, by omega⟩
      have hrec : ({ st.activeRec with slot := 5, pub := true } : JP) = ⟨5, staged, true⟩ := by
        cases h : st.activeRec; simp [h] at hstg; simp [hstg]
      have hsort' : SortedByModTime (insertByModTime ⟨opID, activeModTime, ⟨5, staged, true⟩⟩ history0) := by
        rw [← hheq]; exact insertByModTime_sorted _ _ hsort
      refine ⟨hord, hmig, hstg, Or.inr (Or.inr (Or.inr (Or.inl rfl))), ?_, ?_, ?_, ?_, ?_⟩
      · intro _; exact ⟨hc, hd, hm, rfl⟩
      · intro h; simp at h
      · intro _
        simp only [hrec, hheq]
        exact ⟨trivial, Or.inl ⟨rfl, (mem_insertByModTime _ _ _).mpr (Or.inl rfl)⟩, hcntBase,
          hsort', fun _ h => h, fun _ _ => rfl, fun _ h _ => h, fun _ h _ => h⟩
      · intro e he
        rw [mem_insertByModTime] at he
        rcases he with rfl | he
        · simp
        · exact hhist e he
      · simp only [hrec, hheq]; exact hsort'
    · simp [h5s] at hf
    · simp [h6s] at hf
  | @pruneOne idx hs56 hin hidx hpr =>
    obtain ⟨_, hmatch, hcnt, hprot⟩ := h56 hs56
    obtain ⟨hsv, _, _, _⟩ := prune_accept_facts (hhist _ (List.getElem_mem hidx)) hpr
    subst hsv
    have hprot' := pruneOne_preserves_protected hidx hhist hprot hpr
    obtain ⟨hmatch', hcnt'⟩ := pruneOne_preserves_active_slot hidx hmatch hcnt
    have ⟨hc, hd, hm, hp⟩ := hcomm (Or.inr hs56)
    have hslot' : (if (st.history[idx]'hidx).id == opID then { st.activeRec with slot := 6 } else st.activeRec).slot = 5 ∨
        (if (st.history[idx]'hidx).id == opID then { st.activeRec with slot := 6 } else st.activeRec).slot = 6 := by
      split <;> simp [hs56]
    have hstg' : (if (st.history[idx]'hidx).id == opID then { st.activeRec with slot := 6 } else st.activeRec).staged = staged := by
      split <;> simp [hstg]
    have hpub' : (if (st.history[idx]'hidx).id == opID then { st.activeRec with slot := 6 } else st.activeRec).pub = true := by
      split <;> simp [hp]
    refine ⟨hord, hmig, hstg', Or.inr (Or.inr (Or.inr hslot')),
      fun _ => ⟨hc, hd, hm, hpub'⟩,
      fun ⟨hn5, hn6⟩ => by
        dsimp only at hn5 hn6
        rcases hslot' with h | h
        · exact absurd h hn5
        · exact absurd h hn6,
      fun _ => ⟨hin, hmatch', hcnt', hprot'⟩,
      fun e he => hhist e (List.Sublist.subset (List.eraseIdx_sublist st.history _) he),
      eraseIdx_sorted _ _ hsort⟩

private theorem finish_prune_prefix [DecidableEq α] {j : Journal α}
    (l : Layout j) (d0 : Storage α) (migSpec : MigrationPathSpec)
    (before after : List Char) (opID : String) (activeModTime : Nat)
    (staged : Bool) (maintenance activeCards : Bool) (retention : Nat)
    (base : List JournalEntry) :
    ∀ (n : Nat) (s56 : MaintState α j),
      s56.history.length = n →
      (s56.activeRec.slot = 5 ∨ s56.activeRec.slot = 6) →
      s56.activeInHistory = true →
      ActiveSlotMatchesHistory opID activeModTime staged s56.activeRec s56.history →
      countID opID s56.history ≤ 1 →
      (∀ e ∈ s56.history, e.jp.slot < 7) →
      HistoryProtectedFrom retention base s56.history →
      ∃ stF : MaintState α j,
        StepTrace (MaintStep l d0 migSpec before after opID activeModTime maintenance activeCards true retention) s56 stF ∧
        stF.ordCut = s56.ordCut ∧ stF.ordDisk = s56.ordDisk ∧
        stF.migDisk = s56.migDisk ∧
        ActiveSlotMatchesHistory opID activeModTime staged stF.activeRec stF.history ∧
        stF.activeInHistory = true ∧
        HistoryFullyPruned retention stF.history ∧
        HistoryProtectedFrom retention base stF.history := by
  intro n
  induction n with
  | zero =>
    intro s56 hlen _ hin hmatch _ _ hprot
    have hempty : s56.history = [] := List.eq_nil_of_length_eq_zero hlen
    refine ⟨s56, StepTrace.nil s56, rfl, rfl, rfl, hmatch, hin, ?_, hprot⟩
    intro i hi; rw [hempty] at hi; cases hi
  | succ k ih =>
    intro s56 hlen hs56 hin hmatch hcnt hvalid hprot
    cases hfind : findPrunableIdx retention s56.history with
    | none =>
      exact ⟨s56, StepTrace.nil s56, rfl, rfl, rfl, hmatch, hin,
        findPrunableIdx_none hvalid hfind, hprot⟩
    | some idx =>
      obtain ⟨hidx, hge, h5, hnstg⟩ := findPrunableIdx_some hfind
      have hpr : step Machines.JournalPartition.journalPartitionMachine p0
          (enc (s56.history[idx]'hidx).jp)
          ⟨"prune", [boolV true, boolV (decide (idx < retention))]⟩ =
          some (enc { (s56.history[idx]'hidx).jp with slot := 6 }) := by
        rw [step_prune p0 _ (hvalid _ (List.getElem_mem hidx))]
        have hw : decide (idx < retention) = false := decide_eq_false (by omega)
        simp [hw, h5, hnstg]
      have hstep := MaintStep.pruneOne (l := l) (d0 := d0) (migSpec := migSpec)
        (before := before) (after := after) (opID := opID) (activeModTime := activeModTime)
        (maintenance := maintenance) (activeCards := activeCards) (stagingValid := true)
        (retention := retention) hs56 hin hidx hpr
      let rec' := if (s56.history[idx]'hidx).id == opID then { s56.activeRec with slot := 6 } else s56.activeRec
      let sNext : MaintState α j := { s56 with activeRec := rec', history := s56.history.eraseIdx idx }
      have hlen' : sNext.history.length = k := by
        have hlt : idx < k + 1 := by omega
        simp [sNext, List.length_eraseIdx, hlen, hlt]
      have hs56' : sNext.activeRec.slot = 5 ∨ sNext.activeRec.slot = 6 := by
        dsimp only [sNext, rec']; split <;> simp [hs56]
      obtain ⟨hmatch', hcnt'⟩ := pruneOne_preserves_active_slot hidx hmatch hcnt
      have hvalid' : ∀ e ∈ sNext.history, e.jp.slot < 7 := fun e he =>
        hvalid e (List.Sublist.subset (List.eraseIdx_sublist s56.history idx) he)
      have hprot' := pruneOne_preserves_protected hidx hvalid hprot hpr
      obtain ⟨stF, htr, hord, hdsk, hmig, hmatchF, hinF, hfp, hprF⟩ :=
        ih sNext hlen' hs56' hin hmatch' hcnt' hvalid' hprot'
      exact ⟨stF, StepTrace.cons hstep htr, hord, hdsk, hmig, hmatchF, hinF, hfp, hprF⟩

private theorem active_slot_queries {opID : String} {activeModTime : Nat} {staged : Bool}
    {rec : JP} {hist : List JournalEntry}
    (hmatch : ActiveSlotMatchesHistory opID activeModTime staged rec hist) :
    evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc rec)
      Machines.JournalPartition.publishedVisibleQuery = some (boolV true) ∧
    evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc rec)
      Machines.JournalPartition.classifyPendingQuery = some (enumV 0) := by
  rcases hmatch with ⟨rfl, _⟩ | ⟨rfl, _⟩
  · exact ⟨by rw [query_publishedVisible p0 _ (by simp)]; rfl,
           by rw [query_classifyPending p0 _ (by simp)]; rfl⟩
  · exact ⟨by rw [query_publishedVisible p0 _ (by simp)]; rfl,
           by rw [query_classifyPending p0 _ (by simp)]; rfl⟩

/-- Main composite crash-recovery convergence theorem over `MaintState` and
per-entry `MaintStep`:
From ANY crash cut `st` reachable from `initialMaintState` (slot 1 legacy,
slot 3 mid-replay/mid-migration, slot 4 `"journal-committed-phase"`, or slot 5/6
after ANY prefix of single-entry `pruneOne` deletions), restarting converges to
`stFinal` satisfying:
- ordinary staged replay at `.committed`, form migration at `finalMigrationDisk`,
- `ActiveSlotMatchesHistory opID activeModTime staged stFinal.activeRec stFinal.history`
  (physical slot `5` iff still on disk in `committed/`, physical slot `6` iff pruned),
- `publishedVisible = true` and `classifyPending = none` in both slot 5 and slot 6,
- `HistoryFullyPruned` and `HistoryProtectedFrom` under production `(ModTime, file.name)` order. -/
theorem full_maintenance_recovery_converges [DecidableEq α]
    {j : Journal α} (l : Layout j) (d0 : Storage α) (good : Prepared l d0)
    (owners : Owners l) (ns : Names l d0) (old : InitialVersions l d0)
    (pending : d0.committed = false)
    (migSpec : MigrationPathSpec) (hadm : migSpec.admitted = true)
    (before after : List Char) (opID : String) (activeModTime : Nat)
    (legacy staged : Bool) (history0 : List JournalEntry)
    (hhist0 : ∀ e ∈ history0, e.jp.slot < 7)
    (hsort0 : SortedByModTime history0)
    (hfresh : ∀ e ∈ history0, e.id ≠ opID)
    (maintenance activeCards : Bool)
    (hwin : maintenance = true ∨ activeCards = false ∨ legacy = false)
    (retention : Nat)
    {st : MaintState α j}
    (hreach : StepTrace
      (MaintStep l d0 migSpec before after opID activeModTime maintenance activeCards true retention)
      (initialMaintState d0 before legacy staged history0) st) :
    let baseHist := insertByModTime ⟨opID, activeModTime, ⟨5, staged, true⟩⟩ history0
    RestartFinishes l ns.emptyDirectory d0 st.ordCut st.ordDisk ∧
    OriginalBytesSafe before after st.migDisk ∧
    SortedByModTime st.history ∧
    ∃ stFinal : MaintState α j,
      StepTrace (MaintStep l d0 migSpec before after opID activeModTime maintenance activeCards true retention) st stFinal ∧
      stFinal.ordCut = .committed ∧
      stFinal.ordDisk = atCut l d0 .committed ∧
      stFinal.migDisk = finalMigrationDisk after ∧
      ActiveSlotMatchesHistory opID activeModTime staged stFinal.activeRec stFinal.history ∧
      evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc stFinal.activeRec)
        Machines.JournalPartition.publishedVisibleQuery = some (boolV true) ∧
      evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc stFinal.activeRec)
        Machines.JournalPartition.classifyPendingQuery = some (enumV 0) ∧
      stFinal.activeInHistory = true ∧
      HistoryFullyPruned retention stFinal.history ∧
      HistoryProtectedFrom retention baseHist stFinal.history := by
  intro baseHist
  have hinv0 : ReachableMaintInv l d0 migSpec before after opID activeModTime staged history0 retention
      (initialMaintState d0 before legacy staged history0) := by
    refine ⟨JournalPrefix.Trace.nil _, StepTrace.nil _, rfl, ?_, ?_, ?_, ?_, hhist0, hsort0⟩
    · cases legacy <;> simp [initialMaintState]
    · intro h; cases legacy <;> simp [initialMaintState] at h
    · intro _; exact ⟨rfl, rfl⟩
    · intro h; cases legacy <;> simp [initialMaintState] at h
  have hinv := hreach.preserve (fun _ _ hi hs => maintStep_preserves_inv hfresh hi hs) hinv0
  rcases hinv with ⟨hord, hmig, hstg, hsl, hcomm, hnot56, h56, hhist, hsort⟩
  have hres := every_restart_finishes l d0 good owners ns old pending hord
  have ⟨hsafe, _, hmigSuffix⟩ := admitted_migration_trace_converges migSpec hadm before after hmig
  have hordSuffix : Trace (Durable l) (st.ordCut, st.ordDisk) (.committed, atCut l d0 .committed) := by
    obtain ⟨heq, hsuf⟩ := disk_prefix_finishes l d0 pending good old hord
    simpa [heq] using hsuf
  have hcntBase : countID opID baseHist ≤ 1 := by
    dsimp only [baseHist]
    rw [countID_insertByModTime, (countID_eq_zero_iff opID history0).mpr hfresh]; simp
  refine ⟨hres, hsafe, hsort, ?_⟩
  have finishFromSlot56 : ∀ (s56 : MaintState α j),
      s56.ordCut = .committed → s56.ordDisk = atCut l d0 .committed →
      s56.migDisk = finalMigrationDisk after →
      (s56.activeRec.slot = 5 ∨ s56.activeRec.slot = 6) → s56.activeInHistory = true →
      ActiveSlotMatchesHistory opID activeModTime staged s56.activeRec s56.history →
      countID opID s56.history ≤ 1 →
      (∀ e ∈ s56.history, e.jp.slot < 7) →
      HistoryProtectedFrom retention baseHist s56.history →
      ∃ stF,
        StepTrace (MaintStep l d0 migSpec before after opID activeModTime maintenance activeCards true retention) s56 stF ∧
        stF.ordCut = .committed ∧ stF.ordDisk = atCut l d0 .committed ∧
        stF.migDisk = finalMigrationDisk after ∧
        ActiveSlotMatchesHistory opID activeModTime staged stF.activeRec stF.history ∧
        evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc stF.activeRec)
          Machines.JournalPartition.publishedVisibleQuery = some (boolV true) ∧
        evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc stF.activeRec)
          Machines.JournalPartition.classifyPendingQuery = some (enumV 0) ∧
        stF.activeInHistory = true ∧
        HistoryFullyPruned retention stF.history ∧
        HistoryProtectedFrom retention baseHist stF.history := by
    intro s56 hc hd hm hs56 hin hmatch hcnt hh hpr
    obtain ⟨stF, htr, hordF, hdskF, hmigF, hmatchF, hinF, hfp, hprF⟩ :=
      finish_prune_prefix l d0 migSpec before after opID activeModTime staged maintenance activeCards
        retention baseHist s56.history.length s56 rfl hs56 hin hmatch hcnt hh hpr
    obtain ⟨hq1, hq2⟩ := active_slot_queries hmatchF
    exact ⟨stF, htr, hordF.trans hc, hdskF.trans hd, hmigF.trans hm, hmatchF, hq1, hq2, hinF, hfp, hprF⟩
  have finishFromSlot4 : ∀ (s4 : MaintState α j),
      s4.ordCut = .committed → s4.ordDisk = atCut l d0 .committed →
      s4.migDisk = finalMigrationDisk after →
      s4.activeRec.slot = 4 → s4.activeRec.staged = staged →
      s4.activeInHistory = false → s4.history = history0 →
      ∃ stF,
        StepTrace (MaintStep l d0 migSpec before after opID activeModTime maintenance activeCards true retention) s4 stF ∧
        stF.ordCut = .committed ∧ stF.ordDisk = atCut l d0 .committed ∧
        stF.migDisk = finalMigrationDisk after ∧
        ActiveSlotMatchesHistory opID activeModTime staged stF.activeRec stF.history ∧
        evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc stF.activeRec)
          Machines.JournalPartition.publishedVisibleQuery = some (boolV true) ∧
        evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc stF.activeRec)
          Machines.JournalPartition.classifyPendingQuery = some (enumV 0) ∧
        stF.activeInHistory = true ∧
        HistoryFullyPruned retention stF.history ∧
        HistoryProtectedFrom retention baseHist stF.history := by
    intro s4 hc hd hm hs4 hstg4 hnin hheq
    have hrec5 : ({ s4.activeRec with slot := 5, pub := true } : JP) = ⟨5, staged, true⟩ := by
      cases h : s4.activeRec; simp [h] at hstg4; simp [hstg4]
    have hren : step Machines.JournalPartition.journalPartitionMachine p0 (enc s4.activeRec)
        ⟨"finishCommitRename", []⟩ = some (enc ⟨5, staged, true⟩) := by
      rw [step_finishCommitRename p0 s4.activeRec (by omega)]; simp [hs4, hrec5]
    let s5 : MaintState α j :=
      { s4 with
        activeRec := ⟨5, staged, true⟩,
        history := insertByModTime ⟨opID, activeModTime, ⟨5, staged, true⟩⟩ s4.history,
        activeInHistory := true }
    have hstep45 := MaintStep.finishCommitRename (l := l) (d0 := d0) (migSpec := migSpec)
      (before := before) (after := after) (opID := opID) (activeModTime := activeModTime)
      (maintenance := maintenance) (activeCards := activeCards) (stagingValid := true)
      (retention := retention) hnin hren
    have heq5 : s5.history = baseHist := by simp [s5, baseHist, hheq]
    have hh5 : ∀ e ∈ s5.history, e.jp.slot < 7 := by
      intro e he; rw [heq5] at he; dsimp only [baseHist] at he
      rw [mem_insertByModTime] at he
      rcases he with rfl | he
      · simp
      · exact hhist0 e he
    have hmatch5 : ActiveSlotMatchesHistory opID activeModTime staged s5.activeRec s5.history := by
      refine Or.inl ⟨rfl, ?_⟩
      rw [heq5]; exact (mem_insertByModTime _ _ _).mpr (Or.inl rfl)
    have hpr5 : HistoryProtectedFrom retention baseHist s5.history := by
      rw [heq5]
      exact ⟨insertByModTime_sorted _ _ hsort0, fun _ h => h, fun _ _ => rfl, fun _ h _ => h, fun _ h _ => h⟩
    obtain ⟨stF, htr5, rest⟩ := finishFromSlot56 s5 hc hd hm (Or.inl rfl) rfl hmatch5 (by rw [heq5]; exact hcntBase) hh5 hpr5
    exact ⟨stF, StepTrace.cons hstep45 htr5, rest⟩
  have finishFromSlot3 : ∀ (s3 : MaintState α j),
      Trace (Durable l) (s3.ordCut, s3.ordDisk) (.committed, atCut l d0 .committed) →
      StepTrace (ValidatedMigrationStep migSpec before after) s3.migDisk (finalMigrationDisk after) →
      s3.activeRec.slot = 3 → s3.activeRec.staged = staged →
      s3.activeInHistory = false → s3.history = history0 →
      ∃ stF,
        StepTrace (MaintStep l d0 migSpec before after opID activeModTime maintenance activeCards true retention) s3 stF ∧
        stF.ordCut = .committed ∧ stF.ordDisk = atCut l d0 .committed ∧
        stF.migDisk = finalMigrationDisk after ∧
        ActiveSlotMatchesHistory opID activeModTime staged stF.activeRec stF.history ∧
        evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc stF.activeRec)
          Machines.JournalPartition.publishedVisibleQuery = some (boolV true) ∧
        evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc stF.activeRec)
          Machines.JournalPartition.classifyPendingQuery = some (enumV 0) ∧
        stF.activeInHistory = true ∧
        HistoryFullyPruned retention stF.history ∧
        HistoryProtectedFrom retention baseHist stF.history := by
    intro s3 hordS hmigS hs3 hstg3 hnin3 hheq3
    have htrOrd := lift_ord_trace l d0 migSpec before after opID activeModTime maintenance activeCards true retention hs3 hordS
    let s3a : MaintState α j := { s3 with ordCut := .committed, ordDisk := atCut l d0 .committed }
    have htrMig := lift_mig_trace l d0 migSpec before after opID activeModTime maintenance activeCards true retention (st := s3a) hs3 hmigS
    let s3b : MaintState α j := { s3a with migDisk := finalMigrationDisk after }
    have hmk : step Machines.JournalPartition.journalPartitionMachine p0 (enc s3b.activeRec)
        ⟨"markCommitted", []⟩ = some (enc { s3b.activeRec with slot := 4, pub := true }) := by
      rw [step_markCommitted p0 s3b.activeRec (by dsimp [s3b, s3a]; omega)]; simp [s3b, s3a, hs3]
    let s4 : MaintState α j := { s3b with activeRec := { s3b.activeRec with slot := 4, pub := true } }
    have hstep34 := MaintStep.markCommitted (l := l) (d0 := d0) (migSpec := migSpec)
      (before := before) (after := after) (opID := opID) (activeModTime := activeModTime)
      (maintenance := maintenance) (activeCards := activeCards) (stagingValid := true)
      (retention := retention) (st := s3b) hs3 ⟨rfl, rfl⟩ rfl hmk
    obtain ⟨stF, htr4, rest⟩ := finishFromSlot4 s4 rfl rfl rfl rfl hstg3 hnin3 hheq3
    exact ⟨stF, StepTrace.trans htrOrd (StepTrace.trans htrMig (StepTrace.cons hstep34 htr4)), rest⟩
  rcases hsl with h1 | h3 | h4 | h5s | h6s
  · have hlegTrue : legacy = true := by
      cases hl : legacy with
      | true => rfl
      | false =>
        have hnever1 : ∀ x, StepTrace
            (MaintStep l d0 migSpec before after opID activeModTime maintenance activeCards true retention)
            (initialMaintState d0 before false staged history0) x → x.activeRec.slot ≠ 1 := by
          intro x hx
          have hinv0' : ReachableMaintInv l d0 migSpec before after opID activeModTime staged history0 retention
              (initialMaintState d0 before false staged history0) :=
            ⟨JournalPrefix.Trace.nil _, StepTrace.nil _, rfl, Or.inr (Or.inl rfl),
              by intro h; simp [initialMaintState] at h, fun _ => ⟨rfl, rfl⟩,
              by intro h; simp [initialMaintState] at h, hhist0, hsort0⟩
          have hcl : ∀ a b,
              (ReachableMaintInv l d0 migSpec before after opID activeModTime staged history0 retention a ∧
                a.activeRec.slot ≠ 1) →
              MaintStep l d0 migSpec before after opID activeModTime maintenance activeCards true retention a b →
              (ReachableMaintInv l d0 migSpec before after opID activeModTime staged history0 retention b ∧
                b.activeRec.slot ≠ 1) := by
            intro a b ⟨hi, hne1⟩ hst
            refine ⟨maintStep_preserves_inv hfresh hi hst, ?_⟩
            have hlt : a.activeRec.slot < 7 := by rcases hi.2.2.2.1 with h | h | h | h | h <;> omega
            cases hst with
            | partitionActive _ hmove _ =>
              rw [step_partitionMove p0 _ hlt] at hmove
              rcases hi.2.2.2.1 with h | h | h | h | h
              · exact absurd h hne1
              · simp [h] at hmove
              · simp [h] at hmove; have hjp := enc_inj hmove; subst hjp; simp
              · simp [h] at hmove
              · simp [h] at hmove
            | replayOrd hs _ => simp [hs]
            | replayMig hs _ => simp [hs]
            | markCommitted hs _ _ hm =>
              rw [step_markCommitted p0 _ hlt] at hm
              simp [hs] at hm; have hjp := enc_inj hm; subst hjp; simp
            | finishCommitRename _ hf =>
              rw [step_finishCommitRename p0 _ hlt] at hf
              rcases hi.2.2.2.1 with h | h | h | h | h
              · exact absurd h hne1
              · simp [h] at hf
              · simp [h] at hf; have hjp := enc_inj hf; subst hjp; simp
              · simp [h] at hf
              · simp [h] at hf
            | pruneOne hs _ _ _ =>
              dsimp only
              split
              · simp
              · rcases hs with h5 | h6
                · simp [h5]
                · simp [h6]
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
      (before := before) (after := after) (opID := opID) (activeModTime := activeModTime)
      (maintenance := maintenance) (activeCards := activeCards) (stagingValid := true)
      (retention := retention) hgate hmove (by intro h; simp at h)
    obtain ⟨hnin, hheq⟩ := hnot56 ⟨by omega, by omega⟩
    obtain ⟨stF, htr3, rest⟩ := finishFromSlot3 s3 hordSuffix hmigSuffix rfl hstg hnin hheq
    exact ⟨stF, StepTrace.cons hstep13 htr3, rest⟩
  · obtain ⟨hnin, hheq⟩ := hnot56 ⟨by omega, by omega⟩
    exact finishFromSlot3 st hordSuffix hmigSuffix h3 hstg hnin hheq
  · obtain ⟨hc, hd, hm, _⟩ := hcomm (Or.inl h4)
    obtain ⟨hnin, hheq⟩ := hnot56 ⟨by omega, by omega⟩
    exact finishFromSlot4 st hc hd hm h4 hstg hnin hheq
  · obtain ⟨hc, hd, hm, _⟩ := hcomm (Or.inr (Or.inl h5s))
    obtain ⟨hin5, hmatch5, hcnt5, hpr5⟩ := h56 (Or.inl h5s)
    exact finishFromSlot56 st hc hd hm (Or.inl h5s) hin5 hmatch5 hcnt5 hhist hpr5
  · obtain ⟨hc, hd, hm, _⟩ := hcomm (Or.inr (Or.inr h6s))
    obtain ⟨hin6, hmatch6, hcnt6, hpr6⟩ := h56 (Or.inr h6s)
    exact finishFromSlot56 st hc hd hm (Or.inr h6s) hin6 hmatch6 hcnt6 hhist hpr6

/-- Explicit `"journal-committed-phase"` + partial-prune crash-cut theorem:
1. From `"journal-committed-phase"` (`slot = 4`), restarting runs
   `partitionActive` (preserving `activeModTime` via `insertByModTime`), and from
   ANY crash-interrupted prefix of single-entry `MaintStep.pruneOne` deletions
   (`stMid`), both `stMid` and the recovered `stFinal` preserve
   `ActiveSlotMatchesHistory` (physical slot `5` iff on disk, `6` iff pruned),
   `HistoryProtectedFrom`, and converge to `HistoryFullyPruned`.
2. Concrete preserved-`ModTime` witness: an older unpinned `pendingCommitted`
   record (`modTime = 1`, `staged = false`) partitioned behind `retention = 1`
   newer record (`modTime = 100`) lands at index 1 (`≥ retention`), is deleted
   by `MaintStep.pruneOne`, AND advances its physical slot to `activeRec = ⟨6, false, true⟩`
   (`pruned`) while `publishedVisible = true` and `classifyPending = none`. -/
theorem unpartitioned_crash_cut_reaches_committed_and_prunes_safely [DecidableEq α]
    {j : Journal α} (l : Layout j) (d0 : Storage α) (migSpec : MigrationPathSpec)
    (before after : List Char) (opID : String) (activeModTime : Nat)
    (staged : Bool) (history0 : List JournalEntry)
    (hhist0 : ∀ e ∈ history0, e.jp.slot < 7)
    (hsort0 : SortedByModTime history0)
    (hfresh : ∀ e ∈ history0, e.id ≠ opID)
    (retention : Nat) :
    let stCut : MaintState α j :=
      { ordCut := .committed, ordDisk := atCut l d0 .committed, migDisk := finalMigrationDisk after,
        activeRec := ⟨4, staged, true⟩, history := history0, activeInHistory := false }
    let baseHist : List JournalEntry :=
      insertByModTime ⟨opID, activeModTime, ⟨5, staged, true⟩⟩ history0
    let stRenamed : MaintState α j :=
      { stCut with activeRec := ⟨5, staged, true⟩, history := baseHist, activeInHistory := true }
    MaintStep l d0 migSpec before after opID activeModTime false true true retention stCut stRenamed ∧
    (∀ stMid : MaintState α j,
      StepTrace (MaintStep l d0 migSpec before after opID activeModTime false true true retention) stRenamed stMid →
      ActiveSlotMatchesHistory opID activeModTime staged stMid.activeRec stMid.history ∧
      HistoryProtectedFrom retention baseHist stMid.history ∧
      ∃ stFinal : MaintState α j,
        StepTrace (MaintStep l d0 migSpec before after opID activeModTime false true true retention) stMid stFinal ∧
        ActiveSlotMatchesHistory opID activeModTime staged stFinal.activeRec stFinal.history ∧
        evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc stFinal.activeRec)
          Machines.JournalPartition.publishedVisibleQuery = some (boolV true) ∧
        evalQuery Machines.JournalPartition.journalPartitionMachine p0 (enc stFinal.activeRec)
          Machines.JournalPartition.classifyPendingQuery = some (enumV 0) ∧
        HistoryFullyPruned retention stFinal.history ∧
        HistoryProtectedFrom retention baseHist stFinal.history) ∧
    (let newer : JournalEntry := ⟨"op-newer", 100, ⟨5, false, true⟩⟩
     let older : JournalEntry := ⟨"op-older", 1, ⟨5, false, true⟩⟩
     let stOldCut : MaintState α j :=
       { ordCut := .committed, ordDisk := atCut l d0 .committed, migDisk := finalMigrationDisk after,
         activeRec := ⟨4, false, true⟩, history := [newer], activeInHistory := false }
     let stOldFinal : MaintState α j :=
       { stOldCut with activeRec := ⟨6, false, true⟩, history := [newer], activeInHistory := true }
     insertByModTime older [newer] = [newer, older] ∧
     StepTrace (MaintStep l d0 migSpec before after "op-older" 1 false true true 1) stOldCut stOldFinal ∧
     ActiveSlotMatchesHistory "op-older" 1 false stOldFinal.activeRec stOldFinal.history ∧
     HistoryFullyPruned 1 stOldFinal.history) := by
  intro stCut baseHist stRenamed
  have hgate : step Machines.JournalPartition.journalPartitionMachine p0 (enc stCut.activeRec)
      ⟨"partitionWindowAllowed", [boolV false, boolV true]⟩ = some (enc stCut.activeRec) := by
    rw [step_partitionWindowAllowed p0 stCut.activeRec (by simp [stCut])]; simp [stCut]
  have hmove : step Machines.JournalPartition.journalPartitionMachine p0 (enc stCut.activeRec)
      ⟨"partitionMove", []⟩ = some (enc ⟨5, staged, true⟩) := by
    rw [step_partitionMove p0 stCut.activeRec (by simp [stCut])]; rfl
  have hstep1 := MaintStep.partitionActive (l := l) (d0 := d0) (migSpec := migSpec)
    (before := before) (after := after) (opID := opID) (activeModTime := activeModTime)
    (maintenance := false) (activeCards := true) (stagingValid := true)
    (retention := retention) (st := stCut) hgate hmove (fun _ => rfl)
  have hcntBase : countID opID baseHist ≤ 1 := by
    dsimp only [baseHist]
    rw [countID_insertByModTime, (countID_eq_zero_iff opID history0).mpr hfresh]; simp
  refine ⟨hstep1, ?_, ?_⟩
  · intro stMid htrMid
    have hinvStart : (stRenamed.activeRec.slot = 5 ∨ stRenamed.activeRec.slot = 6) ∧
        stRenamed.activeInHistory = true ∧
        ActiveSlotMatchesHistory opID activeModTime staged stRenamed.activeRec stRenamed.history ∧
        countID opID stRenamed.history ≤ 1 ∧
        (∀ e ∈ stRenamed.history, e.jp.slot < 7) ∧
        HistoryProtectedFrom retention baseHist stRenamed.history := by
      refine ⟨Or.inl rfl, rfl, Or.inl ⟨rfl, (mem_insertByModTime _ _ _).mpr (Or.inl rfl)⟩,
        hcntBase, ?_, insertByModTime_sorted _ _ hsort0,
        fun _ h => h, fun _ _ => rfl, fun _ h _ => h, fun _ h _ => h⟩
      intro e he
      simp only [stRenamed, baseHist] at he
      rw [mem_insertByModTime] at he
      rcases he with rfl | he
      · simp
      · exact hhist0 e he
    have hpres : ∀ a b : MaintState α j,
        ((a.activeRec.slot = 5 ∨ a.activeRec.slot = 6) ∧ a.activeInHistory = true ∧
          ActiveSlotMatchesHistory opID activeModTime staged a.activeRec a.history ∧
          countID opID a.history ≤ 1 ∧ (∀ e ∈ a.history, e.jp.slot < 7) ∧
          HistoryProtectedFrom retention baseHist a.history) →
        MaintStep l d0 migSpec before after opID activeModTime false true true retention a b →
        ((b.activeRec.slot = 5 ∨ b.activeRec.slot = 6) ∧ b.activeInHistory = true ∧
          ActiveSlotMatchesHistory opID activeModTime staged b.activeRec b.history ∧
          countID opID b.history ≤ 1 ∧ (∀ e ∈ b.history, e.jp.slot < 7) ∧
          HistoryProtectedFrom retention baseHist b.history) := by
      intro a b ⟨hs56, hin, hm, hcnt, hh, hp⟩ hst
      cases hst with
      | partitionActive _ hm' _ =>
        rcases hs56 with h5 | h6
        · rw [step_partitionMove p0 _ (by omega)] at hm'; simp [h5] at hm'
        · rw [step_partitionMove p0 _ (by omega)] at hm'; simp [h6] at hm'
      | replayOrd hs _ => omega
      | replayMig hs _ => omega
      | markCommitted hs _ _ _ => omega
      | finishCommitRename hnin _ => rw [hin] at hnin; cases hnin
      | @pruneOne idx _ _ hidx hpr =>
        obtain ⟨hm', hcnt'⟩ := pruneOne_preserves_active_slot hidx hm hcnt
        have hs' : (if (a.history[idx]'hidx).id == opID then { a.activeRec with slot := 6 } else a.activeRec).slot = 5 ∨
            (if (a.history[idx]'hidx).id == opID then { a.activeRec with slot := 6 } else a.activeRec).slot = 6 := by
          split <;> simp [hs56]
        exact ⟨hs', hin, hm', hcnt',
          fun e he => hh e (List.Sublist.subset (List.eraseIdx_sublist a.history _) he),
          pruneOne_preserves_protected hidx hh hp hpr⟩
    obtain ⟨hsMid, hinMid, hmatchMid, hcntMid, hhMid, hpMid⟩ := htrMid.preserve hpres hinvStart
    refine ⟨hmatchMid, hpMid, ?_⟩
    obtain ⟨stF, htrF, _, _, _, hmatchF, _, hfp, hprF⟩ :=
      finish_prune_prefix l d0 migSpec before after opID activeModTime staged false true
        retention baseHist stMid.history.length stMid rfl hsMid hinMid hmatchMid hcntMid hhMid hpMid
    obtain ⟨hq1, hq2⟩ := active_slot_queries hmatchF
    exact ⟨stF, htrF, hmatchF, hq1, hq2, hfp, hprF⟩
  · dsimp only
    have hins : insertByModTime ⟨"op-older", 1, ⟨5, false, true⟩⟩
        [⟨"op-newer", 100, ⟨5, false, true⟩⟩] =
        [⟨"op-newer", 100, ⟨5, false, true⟩⟩, ⟨"op-older", 1, ⟨5, false, true⟩⟩] := by
      simp [insertByModTime, entryHigherRank]
    refine ⟨hins, ?_, ?_, ?_⟩
    · let newer : JournalEntry := ⟨"op-newer", 100, ⟨5, false, true⟩⟩
      let stOldCut : MaintState α j :=
        { ordCut := .committed, ordDisk := atCut l d0 .committed, migDisk := finalMigrationDisk after,
          activeRec := ⟨4, false, true⟩, history := [newer], activeInHistory := false }
      have hg : step Machines.JournalPartition.journalPartitionMachine p0 (enc stOldCut.activeRec)
          ⟨"partitionWindowAllowed", [boolV false, boolV true]⟩ = some (enc stOldCut.activeRec) := by
        rw [step_partitionWindowAllowed p0 _ (by simp [stOldCut])]; rfl
      have hm : step Machines.JournalPartition.journalPartitionMachine p0 (enc stOldCut.activeRec)
          ⟨"partitionMove", []⟩ = some (enc ⟨5, false, true⟩) := by
        rw [step_partitionMove p0 _ (by simp [stOldCut])]; rfl
      have hs1 := MaintStep.partitionActive (l := l) (d0 := d0) (migSpec := migSpec)
        (before := before) (after := after) (opID := "op-older") (activeModTime := 1)
        (maintenance := false) (activeCards := true) (stagingValid := true)
        (retention := 1) (st := stOldCut) hg hm (fun _ => rfl)
      let stOldMid : MaintState α j :=
        { stOldCut with
          activeRec := ⟨5, false, true⟩,
          history := [newer, ⟨"op-older", 1, ⟨5, false, true⟩⟩],
          activeInHistory := true }
      have hs1' : MaintStep l d0 migSpec before after "op-older" 1 false true true 1 stOldCut stOldMid := by
        have hhistEq : insertByModTime ⟨"op-older", 1, ⟨5, false, true⟩⟩ stOldCut.history =
            [newer, ⟨"op-older", 1, ⟨5, false, true⟩⟩] := hins
        simpa [stOldMid, hhistEq] using hs1
      have hpr : step Machines.JournalPartition.journalPartitionMachine p0
          (enc (stOldMid.history[1]'(by simp [stOldMid])).jp)
          ⟨"prune", [boolV true, boolV (decide (1 < 1))]⟩ =
          some (enc { (stOldMid.history[1]'(by simp [stOldMid])).jp with slot := 6 }) := by
        rw [step_prune p0 _ (by simp [stOldMid])]; rfl
      have hs2 := MaintStep.pruneOne (l := l) (d0 := d0) (migSpec := migSpec)
        (before := before) (after := after) (opID := "op-older") (activeModTime := 1)
        (maintenance := false) (activeCards := true) (stagingValid := true)
        (retention := 1) (st := stOldMid) (idx := 1) (Or.inl rfl) rfl (by simp [stOldMid]) hpr
      exact StepTrace.cons hs1' (StepTrace.single (by simpa [stOldMid, newer] using hs2))
    · refine Or.inr ⟨rfl, ?_⟩; simp
    · intro i hi
      have hi0 : i = 0 := by simp at hi; omega
      subst hi0
      rw [step_prune p0 _ (by simp)]
      simp

/-! ## Negative controls -/

theorem neg_ctrl_drop_maintenance_window_moves_legacy :
    let e : JournalEntry := ⟨"op-legacy", 10, ⟨1, false, false⟩⟩
    partitionAll false true [e] = none ∧
    e.partitionStep.jp.slot = 3 := by
  refine ⟨?_, ?_⟩
  · exact legacy_partition_refused_without_maintenance [⟨"op-legacy", 10, ⟨1, false, false⟩⟩]
      (by intro x hx; simp at hx; subst hx; decide)
      ⟨⟨"op-legacy", 10, ⟨1, false, false⟩⟩, by simp, Or.inl rfl⟩
  · rfl

theorem neg_ctrl_drop_migration_pin_prunes_staged :
    let pinned : JP := ⟨5, true, true⟩
    let unpinned : JP := ⟨5, false, true⟩
    step Machines.JournalPartition.journalPartitionMachine p0 (enc pinned)
      ⟨"prune", [boolV true, boolV false]⟩ = none ∧
    step Machines.JournalPartition.journalPartitionMachine p0 (enc unpinned)
      ⟨"prune", [boolV true, boolV false]⟩ = some (enc ⟨6, false, true⟩) := by
  refine ⟨prune_protected_refused p0 ⟨5, true, true⟩ (by decide) true false (Or.inr (Or.inr (Or.inr rfl))), ?_⟩
  rw [step_prune p0 _ (by decide)]; rfl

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

/-- The physical slot determines the partition. Publication determines the
phase in the serialized record, independently of that partition. -/
def decodeSlot (x : JP) (schema name : Bool) : Nat :=
  runDecodeRecord schema name (if x.pub then 1 else 0)
    (if x.slot ≤ 2 then 0 else if x.slot ≤ 4 then 1 else 2)

/-- A pruned record is absent and cannot be read as a committed file. -/
theorem decode_maintenance_slot (x : JP) (schema name : Bool)
    (present : 1 ≤ x.slot ∧ x.slot ≤ 5)
    (published : x.slot = 5 → x.pub = true) :
    decodeSlot x schema name = 0 ↔ schema = true ∧ name = true := by
  unfold decodeSlot
  rw [decodeRecord_spec]
  have h : x.slot = 1 ∨ x.slot = 2 ∨ x.slot = 3 ∨ x.slot = 4 ∨ x.slot = 5 := by omega
  rcases h with h|h|h|h|h <;> cases hp : x.pub <;>
    simp [h, hp, expectedDecodeRecord] at published ⊢

def audited : List Lean.Name := [
  ``JournalMaintenanceOrder.legacy_partition_refused_without_maintenance,
  ``JournalMaintenanceOrder.unpartitioned_only_partitions_without_maintenance,
  ``JournalMaintenanceOrder.prune_committed_retention_and_pinning,
  ``decode_maintenance_slot,
  ``full_maintenance_recovery_converges,
  ``unpartitioned_crash_cut_reaches_committed_and_prunes_safely,
  ``neg_ctrl_drop_maintenance_window_moves_legacy,
  ``neg_ctrl_drop_migration_pin_prunes_staged,
  ``neg_ctrl_wrong_spec_projection_breaks_fast_path
]

end KanderFormal.Proofs.JournalMaintenanceRecovery
