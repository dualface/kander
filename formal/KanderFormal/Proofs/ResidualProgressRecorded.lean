import KanderFormal.Proofs.ResidualProgress

namespace KanderFormal.Proofs.ResidualProgress

open ResidualLedgerModel

def Recorded (l : ProjectLedger) (id : String) : Prop :=
  ∃ c, l.cards id = some c ∧ c.recorded = true

def DoneRecorded (r : UnifiedState) : Prop :=
  ∀ sl ∈ r.slots, sl.doneCommitted = true → Recorded r.ledger sl.taskID

/-- Only the constructive suffix is restricted. The ambient model still allows
triage, pruning and cards that predate ledger activation. -/
def KeepsRecords (s t : UnifiedState) : StepKind → Prop
  | .board | .intakeAdvance | .archiveCancel | .wrapAdvance | .authorizeGrant .. => True
  | .recordOrdinary | .recordGrant | .completeWrap | .completeRepl0 | .completeRepl1 =>
    DoneRecorded s → DoneRecorded t
  | _ => False

def RecordedStep (s t : UnifiedState) : Prop :=
  ∃ k, KeepsRecords s t k ∧ LabeledStep k s t

theorem recorded_no_triage {s t : UnifiedState} (p : WorkflowProgress.Path RecordedStep s t) :
    WorkflowProgress.Path NoHumanTriageStep s t := by
  apply p.lift id
  rintro _ _ ⟨k, hk, e⟩
  exact ⟨k, by cases k <;> first | rfl | exact False.elim hk, e⟩

private theorem replace_preserves {s t : UnifiedState} {before after : List MemberSlot}
    {x y : MemberSlot} (hs : s.slots = before ++ [x] ++ after)
    (ht : t.slots = replaceSlot before y after)
    (hid : y.taskID = x.taskID) (hd : y.doneCommitted = x.doneCommitted)
    (he : t.ledger.cards = s.ledger.cards) (h : DoneRecorded s) : DoneRecorded t := by
  intro sl hm done
  unfold Recorded; rw [he]
  rw [ht, replaceSlot] at hm
  simp only [List.mem_append, List.mem_singleton] at hm
  rcases hm with (hb | rfl) | ha
  · exact h sl (by simp [hs, hb]) done
  · rw [hid]; exact h x (by simp [hs]) (hd ▸ done)
  · exact h sl (by simp [hs, ha]) done

theorem recorded_path_preserves {s t : UnifiedState} (p : WorkflowProgress.Path RecordedStep s t)
    (h : DoneRecorded s) : DoneRecorded t := by
  induction p with
  | nil => exact h
  | cons e _ ih =>
    apply ih
    obtain ⟨k, hk, e⟩ := e
    cases e with
    | stepNonTerminalBoard | advanceIntakeMember => exact h
    | @archiveCancelledMember _ _ _ _ sl | @authorizeWrapUpGrant _ _ _ _ _ sl => refine replace_preserves (h := h) (x := sl) ?_ rfl ?_ ?_ ?_ <;> rfl
    | @advanceWrapMember _ _ _ _ _ sl _ w w' =>
      refine replace_preserves (h := h) (x := sl) ?_ rfl ?_ ?_ ?_ <;> cases w <;> cases w' <;> rfl
    | recordOrdinary | recordWrapUpGrant | completeWrapMember | completeReplacement0 | completeReplacement1 =>
      exact hk h
    | _ => exact False.elim hk

theorem record_update_preserves {s t : UnifiedState} (same : s.slots = t.slots)
    {id : String} (has : Recorded t.ledger id)
    (other : ∀ tid, tid ≠ id → t.ledger.cards tid = s.ledger.cards tid)
    (h : DoneRecorded s) : DoneRecorded t := by
  intro sl hm hd
  by_cases he : sl.taskID = id
  · exact he.symm ▸ has
  · unfold Recorded; rw [other _ he]; exact h sl (same ▸ hm) hd

theorem complete_preserves {s t : UnifiedState} (before after : List MemberSlot)
    (x y : MemberSlot) (hs : s.slots = before ++ [x] ++ after)
    (ht : t.slots = before ++ [y] ++ after) (hid : y.taskID = x.taskID)
    (has : Recorded t.ledger x.taskID)
    (other : ∀ tid, tid ≠ x.taskID → t.ledger.cards tid = s.ledger.cards tid)
    (h : DoneRecorded s) : DoneRecorded t := by
  intro sl hm hd
  by_cases he : sl.taskID = x.taskID
  · exact he.symm ▸ has
  · unfold Recorded; rw [other _ he]
    apply h sl _ hd
    rw [ht] at hm; rw [hs]
    simp only [List.mem_append, List.mem_singleton] at hm ⊢
    rcases hm with (hb | rfl) | ha
    · exact .inl (.inl hb)
    · exact False.elim (he hid)
    · exact .inr ha

end KanderFormal.Proofs.ResidualProgress
