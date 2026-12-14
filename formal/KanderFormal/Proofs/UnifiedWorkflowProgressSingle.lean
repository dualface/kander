import KanderFormal.Proofs.UnifiedWorkflowProgressBoard

namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal ResidualLedgerModel ResidualProgressSuffix

def AtDelivery (cfg : UnifiedConfig) (u : UnifiedState) : Prop :=
  ∃ r, WorkflowProgress.Path (UnifiedStep cfg) u { u with reviewGateCleared := true, residual := r } ∧
    LedgerRoom r ∧ InDeliveryCore r.core ∧ ∀ xs, r.core ≠ .jointReview (.delivery (.intake xs))

theorem gate_now {cfg : UnifiedConfig} {u : UnifiedState} (ready : WritesReady u.control)
    (dispatch : DispatchClear u.preDispatch) (room : LedgerRoom u.residual)
    (inside : InDeliveryCore u.residual.core)
    (legal : ∀ xs, u.residual.core ≠ .jointReview (.delivery (.intake xs))) :
    AtDelivery cfg u := by
  refine ⟨u.residual, ?_, room, inside, legal⟩
  cases hc : u.reviewGateCleared with
  | false => exact .cons (.clearReviewGate hc (inDeliveryCore_implies_cleared inside) dispatch ready) (.nil _)
  | true =>
    have he : { u with reviewGateCleared := true, residual := u.residual } = u := by rw [← hc]
    rw [he]; exact .nil _

theorem LedgerRoom.recore {r : ResidualProgress.UnifiedState} (room : LedgerRoom r)
    (c : ResidualProgress.FlowCore) :
    LedgerRoom { r with core := c } := ⟨room.seq, room.next, room.recorded⟩

private theorem single_until_delivery {cfg : UnifiedConfig} {u : UnifiedState}
    (ready : WritesReady u.control) (dispatch : DispatchClear u.preDispatch)
    (no : u.issueSys = none) (room : LedgerRoom u.residual) (unset : u.reviewGateCleared = false)
    {a b : WorkflowProgress.Board} (start : u.residual.core = .singleBatch a)
    (finish : InDeliveryCore (.singleBatch b))
    (p : WorkflowProgress.Path ResidualProgress.NonTerminalBoardStep a b) :
    AtDelivery cfg u := by
  induction p generalizing u with
  | nil => exact gate_now ready dispatch room (start ▸ finish) (by rw [start]; simp)
  | @cons x y _ e _ ih =>
    by_cases inside : InDeliveryCore u.residual.core
    · exact gate_now ready dispatch room inside (by rw [start]; simp)
    let v := { u with residual := { u.residual with core := .singleBatch y } }
    have edge : UnifiedStep cfg u v := by
      refine .stepResidual no (fun h => by rw [unset] at h; cases h) (fun h => False.elim (inside h)) ?_ ready
      refine ⟨.board, ?_⟩
      have eq : u.residual = ⟨.singleBatch x, u.residual.slots, u.residual.ledger⟩ := by rw [← start]
      exact eq.symm ▸ ResidualProgress.LabeledStep.stepNonTerminalBoard (.single e)
    obtain ⟨r, pr, hr⟩ := ih (u := v) ready dispatch no (room.recore _) unset rfl finish
    exact ⟨r, .cons edge pr, hr⟩

private theorem lift_intake {cfg : UnifiedConfig} {u : UnifiedState} {r : ResidualProgress.UnifiedState}
    (ready : WritesReady u.control) (no : u.issueSys = none) (unset : u.reviewGateCleared = false)
    (p : WorkflowProgress.Path IntakeStep u.residual r) :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with residual := r } := by
  generalize h : u.residual = a at p
  induction p generalizing u with
  | nil => rw [← h]; exact .nil _
  | @cons x y _ e _ ih =>
    subst h
    obtain ⟨⟨k, _, hk⟩, xs, he⟩ := e
    have edge : UnifiedStep cfg u { u with residual := y } :=
      .stepResidual no (fun h => by rw [unset] at h; cases h)
        (fun h => by rw [he] at h; cases h) ⟨k, hk⟩ ready
    exact .cons edge (ih (u := { u with residual := y }) ready no unset rfl)

def WithdrawalInputs (r : ResidualProgress.UnifiedState) : Prop :=
  ∀ xs, r.core = .singleBatch (.intake xs) → ∀ sl ∈ r.slots, sl.goal = .cancel →
    ∃ auth, sl.withdrawalAuth = some auth ∧ ReviewAdvanceEvidence.nonblank auth.reasonText = true ∧
      auth.refKind = .authorized ∧ ReviewAdvanceEvidence.nonblank auth.decisionRef = true

theorem single_progress {cfg : UnifiedConfig} {u : UnifiedState}
    (ready : WritesReady u.control) (dispatch : DispatchClear u.preDispatch)
    (no : u.issueSys = none) (room : LedgerRoom u.residual)
    (inv : UnifiedInv cfg u) (withdraw : WithdrawalInputs u.residual)
    {b : WorkflowProgress.Board} (start : u.residual.core = .singleBatch b)
    (live : 0 < (WorkflowProgress.goals b).count .deliver) : AtDelivery cfg u := by
  by_cases inside : InDeliveryCore u.residual.core
  · exact gate_now ready dispatch room inside (by rw [start]; simp)
  have unset : u.reviewGateCleared = false := by
    cases h : u.reviewGateCleared with
    | false => rfl
    | true =>
      have bad := inv.reviewClearedValid h
      rw [start] at inside bad
      cases b <;> exact False.elim (inside bad)
  have consistent := inv.residualCons
  rw [start] at inside
  cases b with
  | review gs q =>
    exact single_until_delivery ready dispatch no room unset start (by exact trivial)
      (review_to_transfer gs q live)
  | uploading stored rest fresh =>
    have hc := consistent.coherent
    rw [start] at hc
    exact single_until_delivery ready dispatch no room unset start (by exact trivial)
      (upload_to_transfer stored rest fresh live hc.2)
  | intake xs =>
    let slots := u.residual.slots
    let l := u.residual.ledger
    let gs := xs.map WorkflowProgress.Member.goal
    have hCons : ResidualProgress.ConsistentState ⟨.singleBatch (.intake xs), slots, l⟩ := by
      rw [← start]; exact consistent
    have hGoalsEq : slots.map ResidualProgress.MemberSlot.goal = gs := hCons.goalsMatch
    have hl : xs.length = slots.length := by simpa [gs] using (congrArg List.length hGoalsEq).symm
    obtain ⟨fin, l1, pIn, hs, _, hc, _, hID, _, hd, -⟩ :=
      finish_intake_members [] xs [] slots l rfl hl rfl hGoalsEq hCons.idsUnique
        (fun _ _ h => by cases h) (fun i sl hi => by simpa [ResidualProgress.memberColOfCore] using hCons.slotCol i sl hi)
        (fun i sl hi => ⟨fun hg => ((hCons.cancelSync i sl hi).1 hg).1,
          fun hg ha => ((hCons.cancelSync i sl hi).2 hg).mp (by simpa [ResidualProgress.memberColOfCore] using ha)⟩)
        (withdraw xs start)
    let r : ResidualProgress.UnifiedState := ⟨.singleBatch (.intake (gs.map WorkflowProgress.expected)), fin, l1⟩
    have p : WorkflowProgress.Path IntakeStep u.residual r := by
      change WorkflowProgress.Path IntakeStep ⟨u.residual.core, slots, l⟩ r
      rw [start]; exact pIn
    let v := { u with residual := r }
    have p0 := lift_intake (cfg := cfg) ready no unset p
    have room' : LedgerRoom r := by
      refine ⟨?_, ?_, ResidualProgress.recorded_path_preserves (intake_recorded p) room.recorded⟩
      · change l1.seq + (fin.map fun sl => sl.reviewDisps.length).sum < uint64Limit
        have eq := congrArg (List.map List.length) hd
        simp only [List.map_map, Function.comp_def] at eq
        rw [hs, eq]; exact room.seq
      · intro sl hm
        obtain ⟨i, hi, rfl⟩ := List.mem_iff_getElem.mp hm
        have hlen : fin.length = slots.length := by simpa using congrArg List.length hID
        have hi : i < fin.length := hi
        have hj : i < slots.length := by omega
        have hid := congrArg (fun ys => ys[i]?) hID
        have hdisp := congrArg (fun ys => ys[i]?) hd
        simp [hi, hj] at hid hdisp
        change (cardOrInit l1 fin[i].taskID).next + fin[i].reviewDisps.length < _
        rw [hid, hdisp]
        simpa [cardOrInit, hc, l] using room.next slots[i] (List.getElem_mem hj)
    have op : ResidualProgress.NonTerminalBoardStep (.intake (gs.map WorkflowProgress.expected)) (.review gs .running) := by
      have mg := map_expected_goals gs
      simpa [mg] using ResidualProgress.NonTerminalBoardStep.openPlan (xs := gs.map WorkflowProgress.expected)
        (by rw [mg]) (by rw [mg]; exact live) WorkflowRecords.review_checked.1
    obtain ⟨t, pt, ht⟩ := single_until_delivery (cfg := cfg) (u := v) ready dispatch no room' unset
      (a := .intake (gs.map WorkflowProgress.expected)) rfl (by exact trivial)
      (.cons op (review_to_transfer gs .running live))
    exact ⟨t, p0.append pt, ht⟩
  | _ => exact False.elim (inside trivial)

end KanderFormal.Proofs.UnifiedWorkflow
