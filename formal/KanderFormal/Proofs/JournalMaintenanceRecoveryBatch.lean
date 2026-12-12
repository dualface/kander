import KanderFormal.Proofs.JournalMaintenanceRecovery

/-! A sequence of pending operations shares the committed directory.
Each operation supplies its own durable prefix and file layout. A failed
staging scan freezes pruning until a subsequent valid scan. The external
storage and serialization assumptions are those of JournalMaintenanceRecovery. -/
namespace KanderFormal.Proofs.JournalMaintenanceRecovery

open KanderFormal KanderFormal.Proofs.JournalReplay KanderFormal.Proofs.JournalPrefix
open KanderFormal.Proofs.JournalPaths KanderFormal.Proofs.JournalDisk
open KanderFormal.Proofs.JournalRescan KanderFormal.Proofs.JournalPartition
open KanderFormal.Proofs.FormMigration KanderFormal.Proofs.JournalMaintenanceOrder

structure PendingOp (α : Type) [DecidableEq α] where
  j : Journal α
  layout : Layout j
  disk : Storage α
  good : Prepared layout disk
  owners : Owners layout
  names : Names layout disk
  versions : InitialVersions layout disk
  pending : disk.committed = false
  spec : MigrationPathSpec
  admitted : spec.admitted = true
  before : List Char
  after : List Char
  id : String
  stamp : Nat
  legacy : Bool
  staged : Bool

variable {α : Type} [DecidableEq α]

def PendingOp.start (o : PendingOp α) (hist : List JournalEntry) : MaintState α o.j :=
  initialMaintState o.disk o.before o.legacy o.staged hist

def PendingOp.move (o : PendingOp α) (valid : Bool) (keep : Nat) :=
  MaintStep o.layout o.disk o.spec o.before o.after o.id o.stamp true false valid keep

def PendingOp.entry (o : PendingOp α) : JournalEntry := ⟨o.id, o.stamp, ⟨5, o.staged, true⟩⟩

def PendingOp.inv (o : PendingOp α) (hist : List JournalEntry) (keep : Nat) :=
  ReachableMaintInv o.layout o.disk o.spec o.before o.after o.id o.stamp o.staged hist keep

/-- Corrupt staging metadata cannot authorize a deletion. Even a crash
during this scan leaves a valid prefix for the next clean rescan. -/
theorem damaged_scan_preserves (o : PendingOp α) (hist : List JournalEntry) (keep : Nat)
    (fresh : ∀ e ∈ hist, e.id ≠ o.id)
    {s t : MaintState α o.j} (inv : o.inv hist keep s)
    (tr : StepTrace (o.move false keep) s t) :
    o.inv hist keep t ∧ StepTrace (o.move true keep) s t ∧
    ∀ e ∈ s.history, e ∈ t.history := by
  induction tr with
  | nil => exact ⟨inv, .nil _, fun _ h => h⟩
  | @cons s u t edge _ ih =>
    obtain ⟨it, tail, mem⟩ := ih (maintStep_preserves_inv fresh inv edge)
    have facts : o.move true keep s u ∧ ∀ e ∈ s.history, e ∈ u.history := by
      cases edge with
      | partitionActive hw hm hn =>
        refine ⟨.partitionActive hw hm hn, ?_⟩
        intro e he
        dsimp only
        split
        · exact (mem_insertByModTime _ _ _).mpr (.inr he)
        exact he
      | replayOrd hs hd => exact ⟨.replayOrd hs hd, fun _ h => h⟩
      | replayMig hs hd => exact ⟨.replayMig hs hd, fun _ h => h⟩
      | markCommitted hs ho hm he => exact ⟨.markCommitted hs ho hm he, fun _ h => h⟩
      | finishCommitRename hn he =>
        exact ⟨.finishCommitRename hn he, fun _ h => (mem_insertByModTime _ _ _).mpr (.inr h)⟩
      | pruneOne _ _ idx he =>
        have valid := inv.2.2.2.2.2.2.2.1 _ (List.getElem_mem idx)
        have bad := (prune_accept_facts valid he).1
        contradiction
    exact ⟨it, .cons facts.1 tail, fun e h => mem e (facts.2 e h)⟩

/-- Every on-disk cut must pass the actual decoder. Slot six has no file. -/
def readable (x : JP) : Prop := x.slot = 6 ∨
  (1 ≤ x.slot ∧ x.slot ≤ 5 ∧ decodeSlot x true true = 0)

theorem reachable_cut_readable (o : PendingOp α) (h : List JournalEntry) (k : Nat)
    {s : MaintState α o.j} (inv : o.inv h k s) : readable s.activeRec := by
  by_cases gone : s.activeRec.slot = 6
  · exact .inl gone
  have slots := inv.2.2.2.1
  have bounds : 1 ≤ s.activeRec.slot ∧ s.activeRec.slot ≤ 5 := by omega
  exact .inr ⟨bounds.1, bounds.2, (decode_maintenance_slot _ _ _ bounds
    (fun eq => (inv.2.2.2.2.1 (.inr (.inl eq))).2.2.2)).mpr ⟨rfl, rfl⟩⟩

/-- The recovered history, not the original one, feeds the next operation.
All operations run under the maintenance window. -/
inductive BatchRecovery (keep : Nat) :
    List (PendingOp α) → List JournalEntry → List JournalEntry → Prop where
  | nil (h) : BatchRecovery keep [] h h
  | cons (o : PendingOp α) {ops h out} (cut final : MaintState α o.j)
      (crash : StepTrace (o.move false keep) (o.start h) cut)
      (preserved : ∀ e ∈ h, e ∈ cut.history)
      (read : readable cut.activeRec)
      (suffix : StepTrace (o.move true keep) cut final)
      (committed : final.ordCut = .committed ∧ final.ordDisk = atCut o.layout o.disk .committed ∧
        final.migDisk = finalMigrationDisk o.after)
      (visible : ActiveSlotMatchesHistory o.id o.stamp o.staged final.activeRec final.history)
      (clean : HistoryFullyPruned keep final.history)
      (safe : HistoryProtectedFrom keep (insertByModTime o.entry h) final.history)
      (tail : BatchRecovery keep ops final.history out) :
      BatchRecovery keep (o :: ops) h out

/-- A schedule picks any finite interrupted prefix, including zero steps.
It may depend on the accumulated committed directory. -/
def CrashSchedule (α : Type) [DecidableEq α] (keep : Nat) :=
  (o : PendingOp α) → (h : List JournalEntry) →
    {s : MaintState α o.j // StepTrace (o.move false keep) (o.start h) s}

theorem batch_maintenance_converges (ops : List (PendingOp α)) (keep : Nat)
    (schedule : CrashSchedule α keep)
    (unique : (ops.map PendingOp.id).Nodup) (h : List JournalEntry)
    (sorted : SortedByModTime h) (valid : ∀ e ∈ h, e.jp.slot < 7)
    (fresh : ∀ e ∈ h, e.id ∉ ops.map PendingOp.id) :
    ∃ out, BatchRecovery keep ops h out ∧ SortedByModTime out ∧
      ∀ e ∈ h, e.jp.staged = true → e ∈ out := by
  induction ops generalizing h with
  | nil => exact ⟨h, .nil _, sorted, fun _ he _ => he⟩
  | cons o ops ih =>
    obtain ⟨newID, rest⟩ := List.nodup_cons.mp unique
    have new : ∀ e ∈ h, e.id ≠ o.id := fun e he eq => fresh e he (List.mem_cons.mpr (.inl eq))
    have init : o.inv h keep (o.start h) := by
      refine ⟨JournalPrefix.Trace.nil _, StepTrace.nil _, rfl, ?_, ?_, ?_, ?_, valid, sorted⟩
      · cases hl : o.legacy <;> simp [PendingOp.start, initialMaintState, hl]
      · intro hs; cases hl : o.legacy <;> simp [PendingOp.start, initialMaintState, hl] at hs
      · intro _; exact ⟨rfl, rfl⟩
      · intro hs; cases hl : o.legacy <;> simp [PendingOp.start, initialMaintState, hl] at hs
    obtain ⟨cut, crash⟩ := schedule o h
    obtain ⟨inv, trace, preserved⟩ := damaged_scan_preserves o h keep new init crash
    have read := reachable_cut_readable o h keep inv
    obtain ⟨_, _, _, final, suffix, committed, disk, mig, vis, _, _, _, clean, safe⟩ :=
      full_maintenance_recovery_converges o.layout o.disk o.good o.owners o.names o.versions
        o.pending o.spec o.admitted o.before o.after o.id o.stamp o.legacy o.staged h
        valid sorted new true false (.inl rfl) keep trace
    have src : ∀ e ∈ final.history, e = o.entry ∨ e ∈ h :=
      fun e he => (mem_insertByModTime _ _ _).mp (safe.2.1 e he)
    have bounds : ∀ e ∈ final.history, e.jp.slot < 7 := by
      intro e he
      rcases src e he with rfl | old
      · change 5 < 7; decide
      exact valid e old
    have free : ∀ e ∈ final.history, e.id ∉ ops.map PendingOp.id := by
      intro e he
      rcases src e he with rfl | old
      · exact newID
      exact fun hm => fresh e old (List.mem_cons.mpr (.inr hm))
    obtain ⟨out, tail, sortedOut, pins⟩ := ih rest _ safe.1 bounds free
    refine ⟨out, .cons o cut final crash preserved read suffix ⟨committed, disk, mig⟩
      vis clean safe tail, sortedOut, ?_⟩
    intro e he pin
    exact pins e (safe.2.2.2.1 e ((mem_insertByModTime _ _ _).mpr (.inr he)) pin) pin

def batchAudited : List Lean.Name := [
  ``damaged_scan_preserves, ``reachable_cut_readable, ``batch_maintenance_converges]

end KanderFormal.Proofs.JournalMaintenanceRecovery
