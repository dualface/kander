import KanderFormal.Proofs.MemberDelivery
import KanderFormal.Proofs.WorkflowProgress

/-! A grouped archive is the last live member until an independently authorized
new member joins. The cleanup publishes the receipt before deleting an original.
The producer record here is the same cancellation projection read at wrap-up. -/
namespace KanderFormal.Proofs.WithdrawalRetention
open WorkflowProgress WorkflowRecords

structure Store where
  original : Option ArchiveRecord
  receipt : Option ArchiveRecord
  reopened : Bool

def read (s : Store) := s.original.orElse fun _ => s.receipt

inductive Command : Store → Store → Prop where
  | copy (accepted : (MemberDelivery.runFacts "retainWithdrawal" [true, true]).2 = true) :
      Command ⟨some v, old, active⟩ ⟨some v, some v, active⟩
  | prune : Command ⟨some v, some v, active⟩ ⟨none, some v, active⟩
  | restart : Command s s
  | reopen : Command ⟨o, r, false⟩ ⟨o, r, true⟩

theorem preserves_original (p : Path Command s t) : read s = read t := by
  induction p with
  | nil => rfl
  | cons e _ ih => cases e <;> exact ih

theorem cleanup_reopen : Path Command ⟨some v, none, false⟩ ⟨none, some v, true⟩ :=
  .cons (.copy (by decide +kernel)) (.cons .prune (.cons .restart (.cons .reopen (.nil _))))

private theorem can_reopen (s : Store) :
    ∃ t, Path Command s t ∧ t.reopened = true := by
  obtain ⟨o, r, active⟩ := s
  cases active with
  | false => exact ⟨_, .cons .reopen (.nil _), rfl⟩
  | true => exact ⟨_, .nil _, rfl⟩

/-- From every cleanup prefix, the newly admitted contributor can complete
with the same authorized withdrawal at the old position. The founder does not
need another archive command. Identity and persistence are assumptions of the
record projection; service tests exercise actual files after process restart. -/
theorem reopened_delivery (paged : Bool) (p : Path Command ⟨some authorized.val, none, false⟩ s) :
    ∃ t, Path Command s t ∧ t.reopened = true ∧
      ∃ stored : Cancellation, read t = some stored.val ∧
      ∃ b, Path (Step paged) (.intake [.archived stored, .task .deliver .backlog]) b ∧
        outcomes b = some [.cancel, .deliver] := by
  obtain ⟨t, extension, active⟩ := can_reopen s
  refine ⟨t, extension, active, authorized, (preserves_original extension).symm.trans (preserves_original p).symm, ?_⟩
  apply every_reachable_board_can_finish [.cancel,.deliver] (fun _ => Or.inl (by unfold fits; decide))
  exact .cons (.member (.first (.archive authorized (withdrawal_checked .backlog)))) (.nil _)

def audited := [``preserves_original, ``cleanup_reopen, ``reopened_delivery]

end KanderFormal.Proofs.WithdrawalRetention
