import KanderFormal.Proofs.UnifiedWorkflowModel

/-! Refusals derived by inversion of the full transition relation. The
guards apply at every reachable prefix, independently of the scheduler. -/
namespace KanderFormal.Proofs.UnifiedWorkflow

variable {cfg : UnifiedConfig} {u v : UnifiedState}

/-- Even a different constructor cannot smuggle a board update through
during import or before publication. Control-plane recovery can continue. -/
theorem offline_preserves_business_state (h : UnifiedStep cfg u v)
    (down : u.control.startupLease.serving = false ∨ u.control.importLeasePause = true) :
    v = { u with control := v.control } := by
  have blocked : WritesReady u.control → False := by
    rintro ⟨⟨on, _, _, resume⟩, _⟩
    rcases down with off | paused <;> simp_all
  cases h with
  | stepControl => rfl
  | _ => exact False.elim (blocked (by assumption))

/-- The pause is reached through the production merge decision. -/
theorem reachable_import_pause_blocks_writes (cfg : UnifiedConfig) (u : UnifiedState)
    (on : BusinessReady u.control) :
    ∃ v, UnifiedStep cfg u v ∧ v.control.importLeasePause = true ∧
      ∀ t, UnifiedStep cfg v t → t = { v with control := t.control } := by
  have admit : let m := Machines.BoardImport.boardImportMachine
               (step m cfg.control.issueImport (initial m cfg.control.issueImport)
                 ⟨"admitMerge", [boolV false, boolV false]⟩).isSome = true := by rfl
  exact ⟨_, .stepControl (.beginImport on false false admit), rfl,
    fun _ h => offline_preserves_business_state h (.inr rfl)⟩

theorem pending_dispatch_blocks_clear (pending : ¬ DispatchClear u.preDispatch)
    (h : UnifiedStep cfg u v) : v.reviewGateCleared = u.reviewGateCleared := by
  cases h with
  | clearReviewGate _ _ clear _ => contradiction
  | _ => rfl

theorem stale_target_snapshot_refused (h : UnifiedStep cfg u v)
    (changed : v.targetRewrite ≠ u.targetRewrite) {w}
    (snapshot : v.targetRewrite = some w) :
    w.targetHead = v.multiTakeover.remote.ref ∧ w.srv = v.multiTakeover.target := by
  cases h with
  | stepTargetCommit _ _ write _ => cases snapshot; exact write.after
  | stepTargetRewrite _ _ _ _ bound _ =>
    cases snapshot; exact bound
  | _ => exact False.elim (changed rfl)

theorem stale_target_input_refused (h : UnifiedStep cfg u v)
    (changed : v.targetRewrite ≠ u.targetRewrite) :
    ∃ w, u.targetRewrite = some w ∧ TargetBound u.multiTakeover w := by
  cases h with
  | stepTargetCommit _ _ write _ => exact ⟨_, write.observed, write.before⟩
  | stepTargetRewrite _ eq _ before _ _ => exact ⟨_, eq, before⟩
  | _ => exact False.elim (changed rfl)

theorem stale_start_order_refused (h : UnifiedStep cfg u v)
    (stale : ¬ OrderClaim u.multiTakeover u.control.orderTask u.startOrder.claim) :
    v.startOrder = u.startOrder := by
  cases h with
  | reorder id ok _ =>
    by_cases e : id = u.control.orderTask
    · exact (stale (by simpa [taskOrder, e] using ok.scope)).elim
    · simp [restartOrder, putFocus, e]
  | orderTxn id txn =>
    change putFocus u.control u.startOrder id txn.next = _
    by_cases e : id = u.control.orderTask
    · exact (stale (by simpa [taskOrder, e] using txn.scope)).elim
    simp [putFocus, e]
  | stepStartOrder => contradiction
  | executeTaskWrite r x _ _ _ =>
    change putFocus u.control u.startOrder r.taskID x.order.next = _
    by_cases e : r.taskID = u.control.orderTask
    · rcases x.order.transition with eq | ⟨bound, _⟩
      · simp [putFocus, eq, taskOrder, e]
      · exact (stale (by simpa [taskOrder, e] using bound)).elim
    · simp [putFocus, e]
  | _ => rfl

theorem stale_worker_request_refused (h : UnifiedStep cfg u v)
    (stale : ¬ ShellClaim u.multiTakeover u.workerReq.claim u.control.requestTask)
    (bound : u.workerReq.claim.gen ≠ 0)
    (group : u.workerReq.req.st = 0 ∨
      ∀ m ∈ (u.roster.map (·.detached)).getD [], m.taskID ≠ u.control.requestTask) :
    v.workerReq = u.workerReq := by
  cases h with
  | stepWorkerRequest _ auth =>
    cases auth with
    | localStep => contradiction
    | independent created row =>
      obtain ⟨m, mem, key, _⟩ := row
      exact (group.elim created (fun h => h m mem key)).elim
    | post _ h => exact (h.elim bound stale).elim
  | _ => rfl

theorem foreign_roster_refused (h : UnifiedStep cfg u v) (changed : v.dynReopen ≠ u.dynReopen)
    {board} (obs : v.dynReopen = some board) :
    reopenedIDs board = activeIDs u.multiTakeover u.roster := by
  cases h with
  | stepDynamicReopen _ _ bound _ => cases obs; exact bound
  | _ => exact False.elim (changed rfl)

/-- Both ways to publish must consult the group's authoritative card
versions. An atomic add consumes the approval on its pre-state. -/
theorem publication_checks_main_cards (h : UnifiedStep cfg u v)
    (changed : v.reviewPub ≠ u.reviewPub) :
    PublicationBound u.multiTakeover v.reviewPub ∨
      (v.roster ≠ none ∧ PublicationBound u.multiTakeover u.reviewPub) := by
  cases h with
  | stepReviewPub _ bound _ => exact .inl bound
  | stepRoster _ _ update _ _ =>
    cases update with
    | add _ _ _ _ bound _ => exact .inr ⟨by simp, bound⟩
    | remove => exact False.elim (changed rfl)
  | _ => exact False.elim (changed rfl)

/-- A newly completed delivery must resolve to the completing service
member's own key, even if every other ledger entry has been recorded. -/
theorem own_record_at_finish {r : ResidualProgress.UnifiedState} {a b : MultiTakeoverModel.MultiState}
    (gate : FinishRecorded r a b) {i : Nat} {m : MultiTakeoverModel.MemberSlot}
    {sl : ResidualProgress.MemberSlot} (member : b.members[i]? = some m)
    (slot : r.slots[i]? = some sl) (delivery : sl.goal = .deliver)
    (fresh : ∀ n ∈ a.members, n.taskID = m.taskID → n.card.col ≠ 4) (done : m.card.col = 4) :
    sl.taskID = memberKey m ∧ ∃ c, r.ledger.cards (memberKey m) = some c ∧ c.recorded = true := by
  cases gate with
  | inl old =>
    obtain ⟨n, hn, eq, hd⟩ := old m (List.mem_of_getElem? member) done
    exact (fresh n hn eq hd).elim
  | inr keys all =>
    have eq := congrArg (fun ids => ids[i]?) keys
    simp only [List.getElem?_map, slot, member, Option.map_some, Option.some.injEq] at eq
    exact ⟨eq, eq ▸ all sl (List.mem_of_getElem? slot) delivery⟩
  | aligned check =>
    obtain ⟨s, c, pos, key, rec⟩ := check i m member done fresh
    rw [slot] at pos
    cases pos
    exact ⟨key, c, key ▸ rec⟩

/-- The position used here is the stable alignment of the Nat-valued
service ID and the String-valued ledger key. No sibling can pay this debt. -/
theorem missing_record_refuses_finish (h : UnifiedStep cfg u v)
    (i : Nat) (m : MultiTakeoverModel.MemberSlot) (sl : ResidualProgress.MemberSlot)
    (member : v.multiTakeover.members[i]? = some m)
    (fresh : ∀ n ∈ u.multiTakeover.members, n.taskID = m.taskID → n.card.col ≠ 4)
    (slot : u.residual.slots[i]? = some sl) (delivery : sl.goal = .deliver)
    (missing : ¬ ∃ c, u.residual.ledger.cards sl.taskID = some c ∧ c.recorded = true) :
    m.card.col ≠ 4 := by
  intro done
  have permission : FinishRecorded u.residual u.multiTakeover v.multiTakeover := by
    cases h with
    | orderTxn _ txn =>
      refine .inl ?_
      intro n mem complete
      rcases MultiTakeoverProgress.mem_setSlot_iff mem with rfl | old
      · exact (txn.notDone complete).elim
      exact ⟨n, old, rfl, complete⟩
    | executeTaskWrite r x _ _ _ => exact x.recorded _
    | attestDelivery _ _ _ valid _ => exact valid.recorded _
    | stepDetach i => exact .inl fun n hn hd => ⟨n, (List.eraseIdx_sublist _ i).subset hn, rfl, hd⟩
    | stepTargetCommit _ _ write => exact write.recorded
    | stepMultiTakeover _ _ _ fact _ => exact fact
    | _ => exact .inl fun n hn hd => ⟨n, hn, rfl, hd⟩
  obtain ⟨key, recorded⟩ := own_record_at_finish permission member slot delivery fresh done
  rw [key] at missing
  exact missing recorded

def causalAudited : List Lean.Name := [
  ``own_record_at_finish,
  ``roster_publication,
  ``window_preserves_slots,
  ``offline_preserves_business_state,
  ``reachable_import_pause_blocks_writes,
  ``pending_dispatch_blocks_clear,
  ``stale_target_snapshot_refused, ``stale_target_input_refused,
  ``stale_start_order_refused,
  ``stale_worker_request_refused,
  ``foreign_roster_refused,
  ``publication_checks_main_cards,
  ``missing_record_refuses_finish]

end KanderFormal.Proofs.UnifiedWorkflow
