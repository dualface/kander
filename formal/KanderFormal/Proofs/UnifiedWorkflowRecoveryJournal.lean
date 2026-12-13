import KanderFormal.Proofs.UnifiedWorkflowRecoveryProgress

/-! A successful pending scan must include the control plane journal.
Recovery of that journal changes the projected control state. The worker
lifts the actual replay trace before draining the companion journals. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement
open KanderFormal UnifiedWorkflow WorkflowProgress JournalMaintenanceRecovery

/-- Exactly the filesystem and maintenance-window inputs of
`full_maintenance_recovery_converges`. Safety needs none of these. -/
structure RecoveryInputs (cp : ControlPlaneParams) where
  good : JournalDisk.Prepared cp.maintLayout cp.maintD0
  owners : JournalRescan.Owners cp.maintLayout
  names : JournalRescan.Names cp.maintLayout cp.maintD0
  old : JournalDisk.InitialVersions cp.maintLayout cp.maintD0
  pending : cp.maintD0.committed = false
  admitted : cp.maintMigSpec.admitted = true
  valid : ∀ e ∈ cp.maintHistory0, e.jp.slot < 7
  sorted : JournalMaintenanceOrder.SortedByModTime cp.maintHistory0
  fresh : ∀ e ∈ cp.maintHistory0, e.id ≠ cp.maintOpID
  window : cp.maintMode = true ∨ cp.maintActiveCards = false ∨ cp.maintLegacy = false

def withJournal (u : UnifiedState) (m : MaintBox) :=
  {u with control := {u.control with maint := m}}

private abbrev Move (c : ControlPlaneParams) :=
  MaintStep c.maintLayout c.maintD0 c.maintMigSpec c.maintBefore c.maintAfter c.maintOpID
    c.maintModTime c.maintMode c.maintActiveCards true c.maintRetention

private theorem pack_box {m : MaintBox} {j : JournalPrefix.Journal Nat} (eq : m.journal = j) :
    (⟨j,eq ▸ m.state⟩ : MaintBox) = m := by
  cases m
  cases eq
  rfl

private theorem lift_replay {cfg : UnifiedConfig}
    {a b : MaintState Nat cfg.control.maintJournal} (tr : FormMigration.StepTrace (Move cfg.control) a b) :
    ∀ (p : ProdState) (_ : p.taskIndex.rebuilding = true)
      (eq : (project p).control.maint.journal = cfg.control.maintJournal),
      (eq ▸ (project p).control.maint.state) = a →
      ∃ q, Path (ProdStep cfg) p q ∧
        project q = withJournal (project p) ⟨cfg.control.maintJournal,b⟩ ∧
        Path (UnifiedStep cfg) (project p) (project q) ∧ q.taskIndex.rebuilding = true ∧
        q.taskIndex.indexVersion = p.taskIndex.indexVersion := by
  induction tr with
  | nil a =>
    intro p hidden eq same
    subst a
    exact ⟨p,.nil _,by rw [pack_box eq]; rfl,.nil _,hidden,rfl⟩
  | @cons x y z move _ ih =>
    intro p hidden eq same
    let u := withJournal (project p) ⟨cfg.control.maintJournal,y⟩
    have transition : UnifiedStep cfg (project p) u :=
      .stepControl (.maintStep eq true true (by
        intro pending
        exact (pendingJournalDecoded_iff pending).mpr ⟨rfl,rfl⟩ pending) (same.symm ▸ move))
    let s := applyUnifiedToProd (rescan p) none u .loopRebuildWorkerRecovery
    have run : ProdStep cfg (rescan p) s :=
      .execUnified (request := none) .loopRebuildWorkerRecovery none transition rfl
        ⟨(by intro h; cases h),(by intro i h; cases h)⟩ (.unchanged rfl rfl rfl (.inr (.inr (.inr rfl))))
    have saved : s.taskIndex = (rescan p).taskIndex := by
      simp only [s,applyUnifiedToProd]
      split <;> rfl
    have busy : s.taskIndex.rebuilding = true := by rw [saved]; rfl
    obtain ⟨q,path,proj,unified,closed,v⟩ := ih s busy rfl rfl
    exact ⟨q,.cons (scanStep hidden) (.cons run path),proj,.cons transition unified,closed,
      v.trans (by rw [saved]; rfl)⟩

/-- Both kinds of replay are accounted for. The projected path may
advance the primary journal, but it cannot edit unrelated board state. -/
theorem recovery_worker_progress {cfg : UnifiedConfig} {p : ProdState}
    (inputs : RecoveryInputs cfg.control) (wf : ProdWellFormed cfg p)
    (hidden : p.taskIndex.rebuilding = true) :
    ∃ q box, Path (ProdStep cfg) p q ∧ project q = withJournal (project p) box ∧
      Path (UnifiedStep cfg) (project p) (project q) ∧ MainClear (project q) ∧
      q.controlFiles.recoveryLeasePending = false ∧ q.taskIndex.rebuilding = false ∧
      q.taskIndex.indexVersion = p.taskIndex.indexVersion + 1 := by
  let cp := cfg.control
  obtain ⟨eq,prior⟩ := wf.unifiedInv.controlInv.maintTrace
  obtain ⟨_,_,_,final,tr,_,_,_,active,_⟩ :=
    full_maintenance_recovery_converges cp.maintLayout cp.maintD0 inputs.good inputs.owners
      inputs.names inputs.old inputs.pending cp.maintMigSpec inputs.admitted cp.maintBefore cp.maintAfter
      cp.maintOpID cp.maintModTime cp.maintLegacy cp.maintStaged cp.maintHistory0 inputs.valid
      inputs.sorted inputs.fresh cp.maintMode cp.maintActiveCards inputs.window cp.maintRetention prior
  obtain ⟨s,path,proj,steps,busy,v⟩ := lift_replay (cfg := cfg) tr p hidden eq rfl
  have clear : MainClear (project s) := by
    rw [proj]
    change final.activeRec.slot = 5 ∨ final.activeRec.slot = 6
    rcases active with ⟨a,_⟩|⟨a,_⟩ <;> simp [a]
  obtain ⟨q,tail,same,ready,opened,version⟩ := companion_recovery_progress cfg s busy clear
  exact ⟨q,_,path.append tail,same.trans proj,same.symm ▸ steps,same.symm ▸ clear,ready,opened,
    by omega⟩

private theorem stays_complete {c : ControlPlaneParams} {a b : MaintState Nat c.maintJournal}
    (h : Move c a b) (clean : a.activeRec.slot = 5 ∨ a.activeRec.slot = 6) :
    b.activeRec.slot = 5 ∨ b.activeRec.slot = 6 := by
  cases h with
  | partitionActive _ move _ =>
    rw [JournalPartition.step_partitionMove _ _ (by omega)] at move
    rcases clean with x | x <;> simp [x] at move
  | finishCommitRename _ move =>
    rw [JournalPartition.step_finishCommitRename _ _ (by omega)] at move
    rcases clean with x | x <;> simp [x] at move
  | markCommitted slot => omega
  | pruneOne =>
    dsimp only
    split <;> first | exact clean | exact .inr rfl
  | _ => exact clean

private theorem clean_box {cp : ControlPlaneParams} {m : MaintBox}
    (eq : m.journal = cp.maintJournal)
    (clear : m.state.activeRec.slot = 5 ∨ m.state.activeRec.slot = 6) :
    (eq ▸ m.state : MaintState Nat cp.maintJournal).activeRec.slot = 5 ∨
    (eq ▸ m.state : MaintState Nat cp.maintJournal).activeRec.slot = 6 := by
  have same := pack_box eq
  exact (show ∀ n : MaintBox, n = m → n.state.activeRec.slot = 5 ∨ n.state.activeRec.slot = 6
    from fun n hn => hn.symm ▸ clear) _ same

theorem MainClear.preserved {cfg : UnifiedConfig} {u v : UnifiedState}
    (clear : MainClear u) (step : UnifiedStep cfg u v) : MainClear v := by
  cases step with
  | stepControl change =>
    cases change with
    | maintStep eq _ _ _ move => exact stays_complete (c := cfg.control) move (clean_box eq clear)
    | _ => exact clear
  | _ => exact clear

end KanderFormal.Proofs.UnifiedWorkflowRefinement
