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
    rw [ite_eq_right (by intro h; have e1 := eq_of_beq h; subst e; cases mark)]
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
    (hidden : p.taskIndex.rebuilding = true) (ok : IndexClear p)
    (index : p.controlFiles.recovery.indexed = true)
    (fresh : p.controlFiles.recovery.reserve = none) : Rebuilt cfg p := by
  cases due : p.controlFiles.recovery.renewal with
  | false =>
    have pass := (RecoveryPlan.publish_iff p.controlFiles.recovery p.env.now p.env.leaseTTL).mpr
      ⟨ok.2.2,index,by simp [due]⟩
    exact ⟨_,.cons (.recovery hidden (.publish ⟨ok.1,ok.2.1,pass⟩)) (.nil _),rfl,rfl,rfl,rfl⟩
  | true =>
    let q := refreshBoundary p
    have step : ProdStep cfg p q := .recovery hidden (.refresh ok index due fresh)
    have pass : q.controlFiles.recovery.canPublish q.env.now q.env.leaseTTL := by
      refine (RecoveryPlan.publish_iff ..).mpr ⟨ok.2.2,index,fun _ => ⟨rebuildFloor p,rfl,?_⟩⟩
      change p.env.now + p.env.leaseTTL / 2 < p.env.now + max 1 p.env.leaseTTL
      omega
    exact ⟨_,.cons step (.cons (.recovery rfl (.publish ⟨ok.1,ok.2.1,pass⟩)) (.nil _)),rfl,rfl,rfl,rfl⟩

theorem scanStep {p : ProdState} {cfg : UnifiedConfig} (hidden : p.taskIndex.rebuilding = true) :
    ProdStep cfg p (rescan p) := .recovery hidden (.scan _ rfl)

private theorem afterSettlement (cfg : UnifiedConfig) (p : ProdState)
    (hidden : p.taskIndex.rebuilding = true) (clear : MainClear (project p))
    (ok : p.controlFiles.recovery.canIndex) : Rebuilt cfg p := by
  have guard : IndexClear (rescan p) := ⟨rfl,clear,ok⟩
  have run := afterIndex cfg (reconcileIndex (rescan p)) rfl guard rfl rfl
  exact (run.prepend (.recovery rfl (.reconcile guard)) rfl rfl).prepend (scanStep hidden) rfl rfl

theorem no_prepared {p : ProdState} (clear : MainClear (project p))
    (empty : p.controlFiles.recovery.queue.ops = []) : (pendingScan p).prepared = [] := by
  simp only [MainClear,project] at clear
  rcases clear with h | h <;> simp [pendingScan,h,empty]

private theorem drainPartitions (cfg : UnifiedConfig) (p : ProdState)
    (hidden : p.taskIndex.rebuilding = true) (clear : MainClear (project p))
    (empty : p.controlFiles.recovery.queue.ops = []) : Rebuilt cfg p := by
  generalize h : p.controlFiles.recovery.unpartitioned = ids
  induction ids generalizing p with
  | nil =>
    cases due : p.controlFiles.recovery.settlement with
    | false => exact afterSettlement cfg p hidden clear ((RecoveryPlan.index_iff _).mpr ⟨empty,h,due⟩)
    | true =>
      let s := staging (rescan p) (rescan p).controlFiles.recovery.settled true
      have step : ProdStep cfg (rescan p) s :=
        .recovery rfl (.settle rfl (no_prepared (p := p) clear empty)
          ((RecoveryPlan.settle_iff _).mpr ⟨empty,due⟩))
      have run := afterSettlement cfg s rfl clear ((RecoveryPlan.index_iff _).mpr ⟨empty,h,rfl⟩)
      exact (run.prepend step rfl rfl).prepend (scanStep hidden) rfl rfl
  | cons id rest ih =>
    let s := staging (rescan p) ((rescan p).controlFiles.recovery.partition rest) true
    have step : ProdStep cfg (rescan p) s :=
      .recovery rfl (.partition (p := rescan p) rfl id rest h
        (by rw [JournalPartition.step_finishCommitRename _ _ (by decide)]; rfl)
        (RecoveryPlan.partition_head h))
    exact ((ih s rfl clear empty rfl).prepend step rfl rfl).prepend (scanStep hidden) rfl rfl

theorem companion_recovery_progress (cfg : UnifiedConfig) (p : ProdState)
    (hidden : p.taskIndex.rebuilding = true) (clear : MainClear (project p)) : Rebuilt cfg p := by
  generalize h : p.controlFiles.recovery.queue.ops = ops
  induction ops generalizing p with
  | nil => exact drainPartitions cfg p hidden clear h
  | cons op rest ih =>
    obtain ⟨_,tail,run⟩ := p.controlFiles.recovery.queue.next (by simp [h])
    let s := staging (rescan p) ((rescan p).controlFiles.recovery.replay tail) true
    have step : ProdStep cfg (rescan p) s :=
      .recovery rfl (.replay (p := rescan p) rfl _ tail run (RecoveryPlan.replay_head run))
    exact ((ih s rfl clear (List.cons.inj (run.head.symm.trans h)).2).prepend step rfl rfl).prepend
      (scanStep hidden) rfl rfl

/-- The only way to return a visible list from a rebuilding state is a
successful worker publication. This includes execution of arbitrary writes,
clock steps, re-invalidation, retry and log retention in the case split. -/
theorem visible_index_requires_publication {cfg : UnifiedConfig} {p q : ProdState}
    (hidden : p.taskIndex.rebuilding = true) (step : ProdStep cfg p q)
    (visible : q.taskIndex.rebuilding = false) :
    PublishReady p ∧ q = publishIndex p := by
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

theorem visible_index_requires_complete_scan {cfg : UnifiedConfig} {p q : ProdState}
    (hidden : p.taskIndex.rebuilding = true) (step : ProdStep cfg p q)
    (visible : q.taskIndex.rebuilding = false) :
    CurrentScan p ∧ MainClear (project p) ∧ (pendingScan p).prepared = [] ∧
      (pendingScan p).unpartitioned = [] := by
  have ok := (visible_index_requires_publication hidden step visible).1
  obtain ⟨empty,parts,_⟩ := (RecoveryPlan.index_iff _).mp ok.2.2.1
  refine ⟨ok.1,ok.2.1,no_prepared ok.2.1 empty,?_⟩
  have clear := ok.2.1
  simp only [MainClear,project] at clear
  rcases clear with h | h <;> simp [pendingScan,h,parts]

theorem failed_recovery_keeps_list_closed {cfg : UnifiedConfig} {p q : ProdState}
    (hidden : p.taskIndex.rebuilding = true) (step : ProdStep cfg p q)
    (blocked : ¬PublishReady p) :
    q.taskIndex.rebuilding = true ∧ execRead .getTasks q = .getTasks none := by
  cases h : q.taskIndex.rebuilding with
  | false => exact (blocked (visible_index_requires_publication hidden step h).1).elim
  | true => exact ⟨rfl,by simp [execRead, selectRead, readView, h]⟩

end KanderFormal.Proofs.UnifiedWorkflowRefinement
