import KanderFormal.Proofs.UnifiedWorkflowProdViews

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow
open WorkflowProgress (Path)

theorem apply_preserves_event_bounds (p : ProdState) (task : Option Nat) (v : UnifiedState)
    (entry : ProdWriteEntry)
    (h : p.localJournals.eventRetentionFloor ≤ p.localJournals.eventLogCursor) :
    (applyUnifiedToProd p task v entry).localJournals.eventRetentionFloor ≤
      (applyUnifiedToProd p task v entry).localJournals.eventLogCursor := by
  simp only [applyUnifiedToProd]
  split
  · exact Nat.le_refl 0
  split
  · exact h
  omega

theorem unifiedStep_lifts_to_prodStep {cfg : UnifiedConfig} {p : ProdState} {u' : UnifiedState}
    (entry : ProdWriteEntry) (renewTask : Option Nat)
    (exec : UnifiedStep cfg (project p) u') (route : entryAllows entry (project p) u')
    (request : Option RenewRequest) (target : RenewBinding entry renewTask (project p) u' request)
    (lease : LeaseWriteReady p u') (answer : AnswerGate p entry u') :
    ∃ q, ProdStep cfg p q ∧ project q = u' :=
  ⟨_, .execUnified entry renewTask exec route target lease answer, rfl⟩

theorem prod_step_refines_unified {cfg : UnifiedConfig} {p q : ProdState}
    (h : ProdStep cfg p q) :
    Path (UnifiedStep cfg) (project p) (project q) := by
  cases h with
  | execUnified _ _ h => exact .cons h (.nil _)
  | expire x kind _ ready settled clear =>
      exact .cons (.taskWrite x (by rw [kind]; decide) (fun h => by rw [kind] at h; cases h) ready settled clear) (.nil _)
  | _ => exact .nil _

theorem prod_step_preserves_inv {cfg : UnifiedConfig} {p q : ProdState}
    (h : ProdStep cfg p q) (wf : ProdWellFormed cfg p) : ProdWellFormed cfg q := by
  have safe := unified_safety_invariants (prod_step_refines_unified h) wf.unifiedInv wf.aligned
  refine ⟨safe.1,safe.2,?_,?_⟩
  · cases h with
    | execUnified | expire => rfl
    | _ => exact wf.indexSynced
  · cases h with
    | execUnified | expire => exact apply_preserves_event_bounds _ _ _ _ wf.eventBounds
    | trimEventLog _ _ upper => exact upper
    | _ => exact wf.eventBounds

theorem prod_refines_unified_terminal_path {cfg : UnifiedConfig} {p q : ProdState}
    (path : Path (ProdStep cfg) p q) (wf : ProdWellFormed cfg p) :
    ProdWellFormed cfg q ∧ Path (UnifiedStep cfg) (project p) (project q) ∧
    TaskBoard.outcomes q.controlFiles.board = TaskBoard.outcomes (project q).board := by
  induction path with
  | nil => exact ⟨wf,.nil _,rfl⟩
  | cons h _ ih =>
    obtain ⟨ok,rest,same⟩ := ih (prod_step_preserves_inv h wf)
    exact ⟨ok,(prod_step_refines_unified h).append rest,same⟩

theorem execRead_agrees_with_project {cfg : UnifiedConfig} {p : ProdState}
    (wf : ProdWellFormed cfg p) (entry : ProdReadEntry) (req : ReadSelection) :
    execRead entry p req = selectRead (project p) (readMetadata p) p.env.now p.controlFiles.claimExpiresAt
      (authoritativeTaskRows p.controlFiles.claimExpiresAt (project p).board)
      p.localJournals.eventLogCursor p.localJournals.eventRetentionFloor req entry := by
  unfold execRead
  rw [wf.indexSynced]
  rfl

theorem readOnlyQuery_preserves_state (entry : ProdReadEntry) (p : ProdState) (req : ReadSelection) :
    (readOnlyQuery entry p req).1 = p ∧ (readOnlyQuery entry p req).2 = execRead entry p req :=
  ⟨rfl,rfl⟩

theorem stale_taskindex_detected {p : ProdState} (cfg : UnifiedConfig)
    (stale : p.taskIndex.rows ≠ authoritativeTaskRows p.controlFiles.claimExpiresAt (project p).board) :
    ¬ProdWellFormed cfg p := fun wf => stale wf.indexSynced

theorem read_write_agreement {p q : ProdState} {cfg : UnifiedConfig}
    (wf : ProdWellFormed cfg p) (path : Path (ProdStep cfg) p q)
    (entry : ProdReadEntry) (req : ReadSelection) :
    readOnlyQuery entry q req =
      (q, selectRead (project q) (readMetadata q) q.env.now q.controlFiles.claimExpiresAt
        (authoritativeTaskRows q.controlFiles.claimExpiresAt (project q).board)
        q.localJournals.eventLogCursor q.localJournals.eventRetentionFloor req entry) := by
  unfold readOnlyQuery
  rw [execRead_agrees_with_project (prod_refines_unified_terminal_path path wf).1]

theorem renewBinding_request_target {u u' : UnifiedState} {r : RenewRequest} {tid : Nat}
    (h : RenewBinding .postTaskRenew (some tid) u u' (some r)) :
    r.taskID = tid ∧ ∃ m, u.board.members[r.idx]? = some m ∧ m.taskID = tid := by
  obtain ⟨_, req, m, eq, id, get, task, _⟩ := h.2 tid rfl
  cases eq
  exact ⟨id, m, get, task.trans id⟩

private theorem distinct_ids (ids : List String) : ids.eraseDups.Nodup := by
  match ids with
  | [] => exact List.nodup_nil
  | id :: rest =>
    rw [List.eraseDups_cons, List.nodup_cons]
    exact ⟨by simp [List.mem_eraseDups], distinct_ids _⟩
termination_by ids.length
decreasing_by
  exact Nat.lt_succ_of_le (List.length_filter_le _ _)

theorem renderResidualList_nodup (res : ResidualLedgerModel.ProjectLedger) :
    (renderResidualList res).withDeferredItems.Nodup ∧
    (renderResidualList res).defaultItems.Nodup ∧
    (renderResidualList res).categoryDeferredItems.Nodup := by
  exact ⟨distinct_ids _, (distinct_ids _).filter _, distinct_ids _⟩

theorem neg_duplicate_deferred (res : ResidualLedgerModel.ProjectLedger) :
    let item : ResidualLedgerModel.LedgerItem :=
      ⟨"item-open-1", "task", "", .record, 1, "open", "", "", "author", false, 1⟩
    let later := {item with
      itemID := "item-def-1", category := 6,
      source := .review "run" "finding" "record" "deferred"}
    let card : ResidualLedgerModel.CardLedger := ⟨"task", 3, true, [item, later], []⟩
    let ledger := { res with taskIndex := ["task", "task"], cards := fun _ => some card }
    renderResidualList ledger =
      ⟨["item-open-1"], ["item-open-1", "item-def-1"], ["item-def-1"]⟩ := by
  rfl

theorem held_sibling_expiry_unchanged {now id : Nat} {refresh : Option Nat}
    {oldExp : Nat → Nat} {before after : List TaskBoard.MemberSlot}
    {x y : TaskBoard.MemberSlot}
    (old : before.find? (fun m => m.taskID == id) = some x)
    (new : after.find? (fun m => m.taskID == id) = some y)
    (held : x.claim.held = true) (stillHeld : y.claim.held = true)
    (same : y.claim.gen = x.claim.gen) (different : refresh ≠ some id) :
    updateClaimExpiry now refresh oldExp before after id = oldExp id := by
  simp [updateClaimExpiry, old, new, held, stillHeld, same, different]

theorem observation_at_deadline {p : ProdState} {m : TaskBoard.MemberSlot}
    (due : p.controlFiles.claimExpiresAt m.taskID ≤ p.env.now) :
    (observedClaim p m).live = false := by
  simp [observedClaim, Nat.not_lt.mpr due]

theorem stale_renewal_refused {u v : UnifiedState} {r : RenewRequest} {id : Nat}
    {m : TaskBoard.MemberSlot} (slot : u.board.members[r.idx]? = some m)
    (stale : r.generation ≠ m.claim.gen ∨ r.tokenGeneration ≠ m.claim.gen) :
    ¬RenewBinding .postTaskRenew (some id) u v (some r) := by
  intro h
  obtain ⟨_, _, x, eq, _, found, _, step, _⟩ := h.2 id rfl
  cases eq
  rw [slot] at found
  cases found
  rw [ServerClaim.step_renew] at step
  split at step
  · rename_i ok
    exact stale.elim (fun ne => ne ok.2.2.2.2) (fun ne => ne ok.2.2.2.1)
  contradiction

theorem renew_refreshes_claimExpiresAt {now id ttl : Nat} {old : Nat → Nat}
    {before after : List TaskBoard.MemberSlot} {m : TaskBoard.MemberSlot}
    (found : before.find? (·.taskID == id) = some m)
    (held : m.claim.held = true)
    (written : after.find? (·.taskID == id) = some {m with claim := {m.claim with live := true}}) :
    updateClaimExpiry now (some id) old before after id ttl = now + ttl := by
  simp [updateClaimExpiry, found, written, held]

theorem clock_advance_flips_visibleClaim_lapsed {now deadline : Nat} {m : TaskBoard.MemberSlot}
    (held : m.claim.held = true) (active : m.claim.st = 2) (future : now < deadline) :
    (renderTaskDetail now (fun _ => deadline) m).claimSt = 2 ∧
    (renderTaskDetail deadline (fun _ => deadline) m).claimSt = 5 := by
  simp [renderTaskDetail, held, active, Nat.not_le.mpr future]

theorem task_handoff_fences_predecessor {cfg : UnifiedConfig} {u : UnifiedState}
    (x : TaskWrite cfg u) (kind : x.kind = .handoff) :
    x.n.card.col = 7 ∧ x.n.claim.held = false ∧ x.n.claim.gen = x.m.claim.gen ∧
    x.n.cardRev = x.m.cardRev + 1 ∧
    ∃ pre wt target base,
      (pre = u.control.handoff ∨
        (lookup "authStatus" u.control.handoff = some (enumV 0) ∧
          step HandoffContract.M cfg.control.handoff u.control.handoff
            ⟨"grantAuth",[boolV false,boolV true,boolV true,boolV true]⟩ = some pre)) ∧
      step HandoffContract.M cfg.control.handoff pre
        ⟨"commitHandoff",[natV x.m.claim.gen,boolV wt,boolV target,boolV base]⟩ = some x.handoff := by
  have gate := x.guard
  rw [kind] at gate
  obtain ⟨start,ended,event,args⟩ := gate
  have lease := x.lease
  have ev : x.event = ⟨"leave",[natV x.m.claim.gen,natV x.m.claim.gen,boolV false]⟩ := by
    rw [← event, ← args]
  rw [ev,ServerClaim.step_leave] at lease
  split at lease
  · have next := ServerClaim.enc_inj (Option.some.inj lease)
    refine ⟨ended, by rw [← next], by rw [← next], by simp [x.revision,start,ended],?_⟩
    have contract := x.contract
    rw [kind] at contract
    generalize hae : x.activeEdge = endEdge at contract
    generalize he : x.handoff = last at contract ⊢
    cases contract with
    | standalone no => exact (no rfl).elim
    | first _ _ _ _ wt t b h => exact ⟨u.control.handoff,wt,t,b,.inl rfl,h⟩
    | firstWithAuth _ _ _ _ notAct gOk wt t b h => exact ⟨_,wt,t,b,.inr ⟨notAct,gOk⟩,h⟩
    | head _ _ _ h | successor _ _ _ h => contradiction
  contradiction

end KanderFormal.Proofs.UnifiedWorkflowRefinement
