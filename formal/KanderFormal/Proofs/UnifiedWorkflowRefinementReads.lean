import KanderFormal.Proofs.UnifiedWorkflowRefinementOps

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow

theorem renewBinding_request_target {u u' : UnifiedState} {r : RenewRequest} {tid : Nat}
    (h : RenewBinding .postTaskRenew (some tid) u u' (some r)) :
    r.taskID = tid ∧ ∃ m, u.multiTakeover.members[r.idx]? = some m ∧ m.taskID = tid := by
  obtain ⟨_, req, m, eq, id, get, task, _⟩ := h.2 tid rfl
  cases eq
  exact ⟨id, m, get, task.trans id⟩

/-- The same-state case is genuinely possible for two live tasks with identical
generations. Neither a swapped expiry target nor a forged slot-to-task binding
can be justified by that equality. -/
theorem neg_live_renewal_sibling (u : UnifiedState) :
    let mt := { MultiTakeoverModel.initialState MultiTakeoverProgress.witnessBounds [.deliver, .deliver] 1
      with members := [MultiTakeoverProgress.readySlot 1 .deliver, MultiTakeoverProgress.readySlot 2 .deliver] }
    let v := { u with multiTakeover := mt }
    RenewBinding .postTaskRenew (some 1) v v (some ⟨0, 1, 1, 1⟩) ∧
    ¬ RenewBinding .postTaskRenew (some 2) v v (some ⟨0, 1, 1, 1⟩) ∧
    ¬ RenewBinding .postTaskRenew (some 2) v v (some ⟨0, 2, 1, 1⟩) := by
  intro mt v
  have target : RenewTargetSlot v v 1 (some ⟨0, 1, 1, 1⟩) := by
    refine ⟨⟨0, 1, 1, 1⟩, MultiTakeoverProgress.readySlot 1 .deliver, rfl, rfl, rfl, rfl, ?_, rfl⟩
    rw [ServerClaim.step_renew]
    rfl
  refine ⟨⟨fun _ => ⟨1, rfl, target⟩, fun tid h => by cases h; exact ⟨rfl, target⟩⟩, ?_, ?_⟩
  · intro h
    cases (renewBinding_request_target h).1
  · intro h
    obtain ⟨_, m, get, task⟩ := renewBinding_request_target h
    change some (MultiTakeoverProgress.readySlot 1 .deliver) = some m at get
    cases get
    cases task

/-- The generic path carries no addressed credentials. Even a proposed valid
renewal with the right target must use the concrete memberRenew evaluator. -/
theorem neg_dispatch_renewal (cfg : UnifiedConfig) (p : ProdState)
    (tid : Option Nat) (v : UnifiedState) :
    ∃ err, ProdRefused cfg p (.routeDispatch .postTaskRenew tid v) err p := by
  have noRequest : ¬ RenewBinding .postTaskRenew tid (project p) v := by
    intro h
    obtain ⟨_, _, _, _, eq, _⟩ := h.1 rfl
    cases eq
  simp only [ProdRefused, evalProdWrite]
  split
  · rename_i blocked; cases blocked
  split
  · rename_i h; exact (noRequest h.2.2.1).elim
  · split <;> exact ⟨_, rfl⟩

private theorem distinct_ids (ids : List String) : ids.eraseDups.Nodup := by
  match ids with
  | [] => exact List.nodup_nil
  | id :: rest =>
    rw [List.eraseDups_cons, List.nodup_cons]
    exact ⟨by simp [List.mem_eraseDups], distinct_ids _⟩
termination_by ids.length
decreasing_by
  exact Nat.lt_succ_of_le (List.length_filter_le _ _)

theorem renderResidualList_nodup (res : ResidualProgress.UnifiedState) :
    (renderResidualList res).withDeferredItems.Nodup ∧
    (renderResidualList res).defaultItems.Nodup ∧
    (renderResidualList res).categoryDeferredItems.Nodup := by
  exact ⟨distinct_ids _, (distinct_ids _).filter _, distinct_ids _⟩

/-- Regression with a repeated task index and an ordinary/deferred item pair.
The result contains item IDs, never a task ID or a second copy of a deferred ID. -/
theorem neg_duplicate_deferred (res : ResidualProgress.UnifiedState) :
    let item : ResidualLedgerModel.LedgerItem :=
      ⟨"item-open-1", "task", "", .record, 1, "open", "", "", "author", false, 1⟩
    let later := {item with
      itemID := "item-def-1", category := 6,
      source := .review "run" "finding" "record" "deferred"}
    let card : ResidualLedgerModel.CardLedger := ⟨"task", 3, true, [item, later], []⟩
    let ledger := { res.ledger with taskIndex := ["task", "task"], cards := fun _ => some card }
    renderResidualList { res with ledger := ledger } =
      ⟨["item-open-1"], ["item-open-1", "item-def-1"], ["item-def-1"]⟩ := by
  rfl

/-- No route name can be used as a back door to a credential-free refresh. -/
theorem neg_dispatch_expiry_override (cfg : UnifiedConfig) (p : ProdState)
    (entry : ProdWriteEntry) (tid : Nat) (v : UnifiedState) :
    (∃ err, ProdRefused cfg p (.routeDispatch entry (some tid) v) err p) ∨
    evalProdWrite cfg p (.routeDispatch entry (some tid) v) =
      .waiting (.routeDispatch entry (some tid) v) p := by
  have noRequest : ¬ RenewBinding entry (some tid) (project p) v := by
    intro h
    obtain ⟨_, _, _, eq, _⟩ := h.2 tid rfl
    cases eq
  simp only [ProdRefused, evalProdWrite]
  split
  · split
    · exact .inr rfl
    · exact .inl ⟨_,rfl⟩
  left
  split
  · rename_i h; exact (noRequest h.2.2.1).elim
  · split <;> exact ⟨_, rfl⟩

/-- Even a live-bit change cannot implicitly extend a held sibling's lease. -/
theorem held_sibling_expiry_unchanged {now id : Nat} {refresh : Option Nat}
    {oldExp : Nat → Nat} {before after : List MultiTakeoverModel.MemberSlot}
    {x y : MultiTakeoverModel.MemberSlot}
    (old : before.find? (fun m => m.taskID == id) = some x)
    (new : after.find? (fun m => m.taskID == id) = some y)
    (held : x.claim.held = true) (stillHeld : y.claim.held = true)
    (same : y.claim.gen = x.claim.gen) (different : refresh ≠ some id) :
    updateClaimExpiry now refresh oldExp before after id = oldExp id := by
  simp [updateClaimExpiry, old, new, held, stillHeld, same, different]

theorem execRead_agrees_with_project {cfg : UnifiedConfig} {p : ProdState}
    (wf : ProdWellFormed cfg p) (entry : ProdReadEntry) (req : ReadSelection) :
    execRead entry p req = selectRead (abstractReadViews (project p) p.controlFiles.claimExpiresAt
      p.taskIndex.rebuilding p.env.now p.controlFiles.groupBranchSnapshot
      p.localJournals.eventLogCursor p.localJournals.eventRetentionFloor
      p.boardFiles.compactionWarning (readMetadata p)) req entry := by
  rw [execRead, readView_agrees_with_project wf]

/-- Each read route returns its own result type. This discriminant also catches
accidental swaps between branches with coincidentally identical payload types. -/
def outputRoute : ProdReadOutput → ProdReadEntry
  | .getProjects _ => .getProjects
  | .getProject _ => .getProject
  | .getProjectPolicy _ => .getProjectPolicy
  | .getTasks _ => .getTasks
  | .getTask _ => .getTask
  | .getTaskDocument _ => .getTaskDocument
  | .getTaskDecisions _ => .getTaskDecisions
  | .getTaskExecutionRecord _ => .getTaskExecutionRecord
  | .getTaskExecution _ => .getTaskExecution
  | .getTaskRequests _ => .getTaskRequests
  | .getTaskDelivery _ => .getTaskDelivery
  | .getTaskDispatch _ => .getTaskDispatch
  | .getTaskDispatchReviewRange _ => .getTaskDispatchReviewRange
  | .getTaskDispatchValidate _ => .getTaskDispatchValidate
  | .getTaskIntegration _ => .getTaskIntegration
  | .getTaskEvidenceCleanup _ => .getTaskEvidenceCleanup
  | .getGroup _ => .getGroup
  | .getGroupEvidenceCleanup _ => .getGroupEvidenceCleanup
  | .getIntegration _ => .getIntegration
  | .getIntegrationExecution _ => .getIntegrationExecution
  | .getIntegrationObservation _ => .getIntegrationObservation
  | .getResiduals _ => .getResiduals
  | .getResidualItem _ => .getResidualItem
  | .getReviewPlan _ => .getReviewPlan
  | .getReviewBatch _ => .getReviewBatch
  | .getReviewBatchView _ => .getReviewBatchView
  | .getReviewRun _ => .getReviewRun
  | .getReviewEvidence _ => .getReviewEvidence
  | .getReviewEvidenceIncremental _ => .getReviewEvidenceIncremental
  | .getReviewEvidenceStatus _ => .getReviewEvidenceStatus
  | .getReviewProgress _ => .getReviewProgress
  | .getPublication _ => .getPublication
  | .getIssuesIndex _ => .getIssuesIndex
  | .getEvents _ => .getEvents
  | .getAllEvents _ => .getAllEvents
  | .getProjectEventsHistory _ => .getProjectEventsHistory
  | .getAllEventsHistory _ => .getAllEventsHistory
  | .getHosts _ => .getHosts
  | .getStartOrder _ => .getStartOrder
  | .queryReviewsMembers _ => .queryReviewsMembers
  | .queryCheck _ => .queryCheck
  | .querySnapshot _ => .querySnapshot
  | .queryGroupFacts _ => .queryGroupFacts
  | .queryIssuesResultsView _ => .queryIssuesResultsView
  | .embeddedTaskAccess _ => .embeddedTaskAccess
  | .embeddedSubscribe _ => .embeddedSubscribe
  | .embeddedSubscribeAll _ => .embeddedSubscribeAll

theorem execRead_route (entry : ProdReadEntry) (p : ProdState) (req : ReadSelection) :
    outputRoute (execRead entry p req) = entry := by
  cases entry <;> rfl

theorem neg_closed_batch_fix_evidence (r : ReviewRead) (h : r.active = none)
    (task round epoch : Nat) : r.validFix task round epoch = false := by
  simp [ReviewRead.validFix, h]

theorem neg_group_cleanup_before_settlement (mt : MultiTakeoverModel.MultiState)
    (m : MultiTakeoverModel.MemberSlot) (mem : m ∈ mt.members)
    (grouped : m.inGroup = true) (openCard : m.card.col < 4) :
    (renderCleanup mt).ready = false := by
  have notDone : m.card.col ≠ 4 := by omega
  have notArchived : m.card.col ≠ 5 := by omega
  have notTrash : m.card.col ≠ 6 := by omega
  apply Bool.eq_false_iff.mpr
  intro h
  have all := (Bool.and_eq_true_iff.mp h).2
  have valid := List.all_eq_true.mp all m (List.mem_filter.mpr ⟨mem, grouped⟩)
  simp [notDone, notArchived, notTrash] at valid

end KanderFormal.Proofs.UnifiedWorkflowRefinement
