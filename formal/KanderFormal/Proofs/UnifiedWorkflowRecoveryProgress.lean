import KanderFormal.Proofs.UnifiedWorkflowRefinementOps

/-! Recovery may retry at every I/O boundary. The existence proof
chooses a successful retry and drains a finite queue one operation at
a time. It cannot discharge an obligation via plain index invalidation. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement
open KanderFormal UnifiedWorkflow WorkflowProgress

/-- The concrete maintenance branch must satisfy the recovery kernel
even when a second journal is still prepared. -/
theorem mark_enters_recovery {p : ProdState} {u : UnifiedState} {e : ProdWriteEntry}
    (mark : markReplay p u e = true) (renewTask : Option Nat) :
    let r := p.controlFiles.recovery
    let q := applyUnifiedToProd p renewTask u e
    q.taskIndex.rebuilding = true ∧ q.controlFiles.recovery.settlement = true ∧
    step RecoveryPlan.kernel RecoveryPlan.params (BoardRecovery.enc {r.scan with prepared := true})
      ⟨"replayStep", [boolV true,boolV r.scan.prepared,boolV false,boolV true]⟩ =
        some (BoardRecovery.enc q.controlFiles.recovery.scan) := by
  intro r q
  have eq : q.controlFiles.recovery = r.marked p.controlFiles.control.maint.journal.operation := by
    simp only [q,applyUnifiedToProd,journalAfterWrite,mark,↓reduceIte]
    rfl
  rw [eq]
  exact ⟨by simp [q,applyUnifiedToProd,mark],rfl,RecoveryPlan.primary_mark _ _⟩

def Rebuilt (cfg : UnifiedConfig) (p : ProdState) :=
  ∃ q, Path (ProdStep cfg) p q ∧ project q = project p ∧
    q.controlFiles.recoveryLeasePending = false ∧ q.taskIndex.rebuilding = false ∧
    q.taskIndex.indexVersion = p.taskIndex.indexVersion + 1

private theorem Rebuilt.prepend {cfg : UnifiedConfig} {p q : ProdState}
    (tail : Rebuilt cfg q) (s : ProdStep cfg p q) (same : project q = project p)
    (version : q.taskIndex.indexVersion = p.taskIndex.indexVersion) : Rebuilt cfg p := by
  obtain ⟨t,path,proj,done,openIndex,rev⟩ := tail
  exact ⟨t,.cons s path,proj.trans same,done,openIndex,by omega⟩

private theorem afterIndex (cfg : UnifiedConfig) (p : ProdState)
    (hidden : p.taskIndex.rebuilding = true) (ok : p.controlFiles.recovery.canIndex)
    (index : p.controlFiles.recovery.indexed = true)
    (fresh : p.controlFiles.recovery.reserve = none) : Rebuilt cfg p := by
  cases due : p.controlFiles.recovery.renewal with
  | false =>
    have pass := (RecoveryPlan.publish_iff p.controlFiles.recovery p.env.now p.env.leaseTTL).mpr
      ⟨ok,index,by simp [due]⟩
    exact ⟨_,.cons (.recovery hidden (.publish pass)) (.nil _),rfl,rfl,rfl,rfl⟩
  | true =>
    let q := refreshBoundary p
    have step : ProdStep cfg p q := .recovery hidden (.refresh ok index due fresh)
    have pass : q.controlFiles.recovery.canPublish q.env.now q.env.leaseTTL := by
      refine (RecoveryPlan.publish_iff ..).mpr ⟨ok,index,fun _ => ⟨rebuildFloor p,rfl,?_⟩⟩
      change p.env.now + p.env.leaseTTL / 2 < p.env.now + max 1 p.env.leaseTTL
      omega
    exact ⟨_,.cons step (.cons (.recovery rfl (.publish pass)) (.nil _)),rfl,rfl,rfl,rfl⟩

private theorem afterSettlement (cfg : UnifiedConfig) (p : ProdState)
    (hidden : p.taskIndex.rebuilding = true) (ok : p.controlFiles.recovery.canIndex) :
    Rebuilt cfg p :=
  (afterIndex cfg (reconcileIndex p) rfl ok rfl rfl).prepend (.recovery hidden (.reconcile ok)) rfl rfl

private theorem drainPartitions (cfg : UnifiedConfig) (p : ProdState)
    (hidden : p.taskIndex.rebuilding = true) (empty : p.controlFiles.recovery.queue.ops = []) :
    Rebuilt cfg p := by
  generalize h : p.controlFiles.recovery.unpartitioned = ids
  induction ids generalizing p with
  | nil =>
    cases due : p.controlFiles.recovery.settlement with
    | false => exact afterSettlement cfg p hidden ((RecoveryPlan.index_iff _).mpr ⟨empty,h,due⟩)
    | true =>
      have step : ProdStep cfg p (staging p p.controlFiles.recovery.settled true) :=
        .recovery hidden (.settle ((RecoveryPlan.settle_iff _).mpr ⟨empty,due⟩))
      exact (afterSettlement cfg (staging p p.controlFiles.recovery.settled true) rfl ((RecoveryPlan.index_iff _).mpr ⟨empty,h,rfl⟩)).prepend
        step rfl rfl
  | cons id rest ih =>
    let s := staging p (p.controlFiles.recovery.partition rest) true
    have step : ProdStep cfg p s :=
      .recovery hidden (.partition id rest h
        (by rw [JournalPartition.step_finishCommitRename _ _ (by decide)]; rfl)
        (RecoveryPlan.partition_head h))
    exact (ih s rfl empty rfl).prepend step rfl rfl

theorem recovery_worker_progress (cfg : UnifiedConfig) (p : ProdState)
    (hidden : p.taskIndex.rebuilding = true) : Rebuilt cfg p := by
  generalize h : p.controlFiles.recovery.queue.ops = ops
  induction ops generalizing p with
  | nil => exact drainPartitions cfg p hidden h
  | cons op rest ih =>
    obtain ⟨_,tail,run⟩ := p.controlFiles.recovery.queue.next (by simp [h])
    let s := staging p (p.controlFiles.recovery.replay tail) true
    have step : ProdStep cfg p s :=
      .recovery hidden (.replay _ tail run (RecoveryPlan.replay_head run))
    exact (ih s rfl (List.cons.inj (run.head.symm.trans h)).2).prepend step rfl rfl

/-- The only way to return a visible list from a rebuilding state is a
successful worker publication. This includes execution of arbitrary writes,
clock steps, re-invalidation, retry and log retention in the case split. -/
theorem visible_index_requires_publication {cfg : UnifiedConfig} {p q : ProdState}
    (hidden : p.taskIndex.rebuilding = true) (step : ProdStep cfg p q)
    (visible : q.taskIndex.rebuilding = false) :
    p.controlFiles.recovery.canPublish p.env.now p.env.leaseTTL ∧ q = publishIndex p := by
  cases step with
  | execUnified =>
    simp only [applyUnifiedToProd, hidden, ↓reduceIte] at visible
    split at visible <;> simp [hidden] at visible
  | invalidateIndex => cases visible
  | recovery _ action =>
    cases action with
    | publish ok => exact ⟨ok,rfl⟩
    | _ => cases visible
  | _ => exact (Bool.noConfusion (hidden.symm.trans visible))

theorem failed_recovery_keeps_list_closed {cfg : UnifiedConfig} {p q : ProdState}
    (hidden : p.taskIndex.rebuilding = true) (step : ProdStep cfg p q)
    (blocked : ¬p.controlFiles.recovery.canPublish p.env.now p.env.leaseTTL) :
    q.taskIndex.rebuilding = true ∧ execRead .getTasks q = .getTasks none := by
  cases h : q.taskIndex.rebuilding with
  | false => exact (blocked (visible_index_requires_publication hidden step h).1).elim
  | true => exact ⟨rfl,by simp [execRead, selectRead, readView, h]⟩

end KanderFormal.Proofs.UnifiedWorkflowRefinement
