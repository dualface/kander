import KanderFormal.Proofs.UnifiedWorkflowBinding
import KanderFormal.Proofs.ProjectBindingRegistryWrite
import KanderFormal.Proofs.ProjectRenameRegistryWrite

namespace KanderFormal.Proofs.UnifiedWorkflow
open KanderFormal

theorem rename_failed_write_reopens {cp : ControlPlaneParams} {c : ControlPlaneState}
    (hi : ControlPlaneInv cp c) {x : ProjectRename.PR} (hx : c.rename = ProjectRename.enc x)
    (audited : x.phase = 1) (ready : BusinessReady c)
    (policyIdle : lookup "writePhase" c.policy = some (enumV 0))
    (bindingIdle : lookup "phase" c.binding = some (enumV 0)) :
    ∃ before w, c.renameLog = before ++ [.write w] ∧ w.rev = x.renameRev + 1 ∧
      (∃ d, ControlPlaneStep cp c d ∧ ControlPlaneInv cp d ∧ RenameReady d ∧
        d.rename = ProjectRename.enc (ProjectRename.recovered x) ∧
        (ProjectRename.recovered x).renameRev = x.renameRev ∧ (ProjectRename.recovered x).attempt = 3 ∧
        d.renameLog = c.renameLog ++ [.void w.attemptId]) ∧
      (∃ y m d, ControlPlaneStep cp c m ∧ ControlPlaneStep cp m d ∧ ControlPlaneInv cp d ∧ RenameReady d ∧
        d.rename = ProjectRename.enc y ∧ y.renameRev = x.renameRev + 1 ∧ y.attempt = 2 ∧
        d.renameLog = c.renameLog) := by
  have hr : Reachable ProjectRename.M cp.rename (ProjectRename.enc x) := hx ▸ hi.renameReach
  have hb := ProjectRename.bounds_of_reach hr
  obtain ⟨hreg, hbr, ha1, harev⟩ := (ProjectRename.props_of_reach hr).phaseAudit audited
  obtain ⟨x', hx', hj⟩ := hi.renameJournal
  obtain rfl : x = x' := ProjectRename.enc_inj (hx.symm.trans hx')
  obtain ⟨before, w, hlog, wrev, failed⟩ := ProjectRenameRegistryWrite.rename_pending_write hr (hj 0) ha1
  refine ⟨before, w, hlog, by omega, ?_, ?_⟩
  · obtain ⟨d, hd, hid, hs, heq, _, _, hready, _⟩ := rename_reopen hi hx hreg ⟨0, x.renameRev⟩ rfl (.inl rfl)
    refine ⟨d, hd, hid, hready, by rw [heq], rfl,
      ((ProjectRename.rename_crash_audit_soundness_and_broken_lock hr).2.2.1 audited).2.1, ?_⟩
    have kept := (ProjectRenameRegistryWrite.rename_failed_write_kept_restart failed false).2.1
    rw [hlog]
    exact Option.some.inj (hs.settled.symm.trans (by rw [hlog]; simpa using kept))
  · let y : ProjectRename.PR := ⟨x.registered, x.attemptRev, x.broken, 2, 2, x.attemptRev⟩
    have commit : step ProjectRename.M cp.rename c.rename ⟨"renameCommit", []⟩ = some (ProjectRename.enc y) := by
      rw [hx, ProjectRename.step_renameCommit cp.rename x hb]; simp [hreg, hbr, ha1, harev, audited, y]
    let m : ControlPlaneState := { c with rename := ProjectRename.enc y, renameLog := c.renameLog ++ [] }
    have hm : ControlPlaneStep cp c m :=
      .rename ⟨ready, policyIdle, bindingIdle, by decide, commit⟩ hx (.silent (by decide) (by decide))
    have him := controlPlaneStep_preserves_inv hm hi
    have replaced := (ProjectRenameRegistryWrite.rename_failed_write_replaced_restart failed 0).2.1
    have hs : RenameSettled cp m ⟨0, x.renameRev + 1⟩ c.renameLog y c.renameLog :=
      ⟨rfl, by dsimp only [y]; omega, .inl (by simp [m]), by rw [hlog]; exact replaced⟩
    refine ⟨ProjectRename.recovered y, m, _, hm, .recoverRename hs,
      controlPlaneStep_preserves_inv (.recoverRename hs) him, ?_, rfl, ?_, ?_, rfl⟩
    · simp [RenameReady, ProjectRename.enc, ProjectRename.recovered, lookup, y, hreg]
    · simp [ProjectRename.recovered, y, harev]
    · simp [ProjectRename.recovered, ProjectRename.recoverAttempt, y]

theorem binding_failed_write_reopens {cp : ControlPlaneParams} {c : ControlPlaneState}
    (hi : ControlPlaneInv cp c) {x : ProjectBinding.PB} (hx : c.binding = ProjectBinding.enc x)
    (audited : x.phase = 2) (ready : BusinessReady c)
    (policyIdle : lookup "writePhase" c.policy = some (enumV 0))
    (policyClean : lookup "broken" c.policy = some (boolV false)) :
    ∃ before w, c.bindingLog = before ++ [.write w] ∧ w.rev = x.bindingRev + 1 ∧
      (∃ d, ControlPlaneStep cp c d ∧ ControlPlaneInv cp d ∧ PolicyBindingReady d ∧
        d.binding = ProjectBinding.enc (ProjectBinding.recovered x) ∧
        (ProjectBinding.recovered x).bindingRev = x.bindingRev ∧ (ProjectBinding.recovered x).attempt = 3 ∧
        d.bindingLog = c.bindingLog ++ [.void w.attemptId]) ∧
      (∃ y m d, ControlPlaneStep cp c m ∧ ControlPlaneStep cp m d ∧ ControlPlaneInv cp d ∧
        PolicyBindingReady d ∧ d.binding = ProjectBinding.enc y ∧ y.bindingRev = x.bindingRev + 1 ∧
        y.kind = x.pendingKind ∧ y.attempt = 2 ∧ d.bindingLog = c.bindingLog) := by
  have hr : Reachable ProjectBinding.M cp.binding (ProjectBinding.enc x) := hx ▸ hi.bindingReach
  have hb := ProjectBinding.bounds_of_reach hr
  obtain ⟨hreg, hkind, hpk, hbr, ha1, harev⟩ := (ProjectBinding.props_of_reach hr).phaseRebindAudit audited
  obtain ⟨x', hx', hj⟩ := hi.bindingJournal
  obtain rfl : x = x' := ProjectBinding.enc_inj (hx.symm.trans hx')
  obtain ⟨before, w, hlog, wrev, failed⟩ := ProjectBindingRegistryWrite.binding_pending_write hr (hj 0) ha1
  refine ⟨before, w, hlog, by omega, ?_, ?_⟩
  · obtain ⟨d, hd, hid, hs, heq, _, _, clean, idle⟩ :=
      binding_reopen hi hx (ProjectBindingJournal.diskOf x 0) rfl rfl (.inl rfl)
    refine ⟨d, hd, hid, ⟨by rw [heq]; exact policyClean, by rw [heq]; exact policyIdle, clean, idle⟩,
      by rw [heq], rfl, by simp [ProjectBinding.recovered, ProjectBinding.recoverAttempt, ha1, harev], ?_⟩
    have kept := (ProjectBindingRegistryWrite.binding_failed_write_kept_restart failed false).2.1
    rw [hlog]
    exact Option.some.inj (hs.settled.symm.trans (by rw [hlog]; simpa using kept))
  · let y : ProjectBinding.PB := { x with
      kind := x.pendingKind, pendingKind := 0, bindingRev := x.attemptRev, phase := 3, attempt := 2,
      lastAction := 7 }
    have commit : step ProjectBinding.M cp.binding c.binding ⟨"rebindCommit", []⟩ =
        some (ProjectBinding.enc y) := by
      rw [hx, ProjectBinding.step_rebindCommit cp.binding x hb]
      simp [hreg, hbr, ha1, harev, audited, hkind, hpk, y]
    let m : ControlPlaneState := { c with binding := ProjectBinding.enc y, bindingLog := c.bindingLog ++ [] }
    have hm : ControlPlaneStep cp c m :=
      .binding ⟨ready, policyIdle, policyClean, by decide, commit⟩ hx (.silent (by decide) (by decide))
    have him := controlPlaneStep_preserves_inv hm hi
    have replaced := (ProjectBindingRegistryWrite.binding_failed_write_replaced_restart failed 0
      (kind := x.pendingKind) hpk hb.2.2.2.1).2.1
    have hs : BindingSettled cp m ⟨0, x.pendingKind, x.bindingRev + 1⟩ c.bindingLog y c.bindingLog :=
      ⟨rfl, by dsimp only [y]; omega, rfl, .inl (by simp [m]), by rw [hlog]; exact replaced⟩
    refine ⟨ProjectBinding.recovered y, m, _, hm, .recoverBinding hs,
      controlPlaneStep_preserves_inv (.recoverBinding hs) him, ?_, rfl, ?_, rfl, ?_, rfl⟩
    · exact ⟨policyClean, policyIdle, by simp [ProjectBinding.enc, ProjectBinding.recovered, lookup],
        by simp [ProjectBinding.enc, ProjectBinding.recovered, lookup]⟩
    · simp [ProjectBinding.recovered, y, harev]
    · simp [ProjectBinding.recovered, ProjectBinding.recoverAttempt, y]

theorem rename_settlement_requires_valid_records {cp : ControlPlaneParams} {c : ControlPlaneState}
    {disk : ProjectRenameRecovery.RenameDisk Nat}
    {stored log' : List (ProjectRenameRecovery.RenameAuditLine Nat Nat Nat)} {x : ProjectRename.PR}
    (h : RenameSettled cp c disk stored x log') :
    ProjectRenameRecovery.RenameRecordsValid cp.rename disk stored := by
  refine Decidable.byContradiction fun invalid => ?_
  have refused := (ProjectRenameRecovery.rename_invalid_records_refused).1.mpr invalid
  cases refused.symm.trans h.settled

def registryWriteAudited : List Lean.Name := [
  ``rename_failed_write_reopens, ``binding_failed_write_reopens,
  ``rename_settlement_requires_valid_records
]

end KanderFormal.Proofs.UnifiedWorkflow
