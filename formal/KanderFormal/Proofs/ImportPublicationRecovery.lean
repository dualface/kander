import KanderFormal.Proofs.ImportPublicationModel

/-! Crash-recovery convergence, fail-closed zero-mutation refusals, Schema 1/2
compatibility, and negative controls for v1 board import atomic directory
publication (`recoverImport` and `publishImport`).

Trusted computing base (TCB) assumptions outside these theorems:
1. The Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
   `Quot.sound`).
2. The unverified Go/vector emitters in `formal/KanderFormal/Gen/`, compensated
   by exhaustive `depth := 1` differential vector replay and source SHA-256 checks
   in `scripts/formal-check.sh`.
3. OS/filesystem guarantees in the server shell: project lock exclusivity
   (`p.maintenance`, `p.mu`), atomic same-directory `os.Rename`, durable atomic
   file writes (`writeJSON`) and stage fsync (`syncImportStage`), SHA-256
   collision resistance, and symlink/reparse-point refusal (`importDirectoryExists`). -/
namespace KanderFormal.Proofs.ImportPublicationRecovery

open KanderFormal KanderFormal.Proofs.ImportPublication

/-! ## Post-intent reachable cuts and finite convergence -/

def preparedFS (dt ds : Digest) : PubFS where
  intentPresent := true
  board         := .tree dt
  staging       := .tree ds
  backup        := .absent
  receipt       := .absent

def finalFS (ds : Digest) : PubFS where
  intentPresent := false
  board         := .tree ds
  staging       := .absent
  backup        := .absent
  receipt       := .matched

def PubFS.isCleanPublished (r : IntentRecord) (fs : PubFS) : Prop :=
  fs.intentPresent = false ∧
  projectBoard r fs.board = ⟨2, by decide⟩ ∧
  fs.staging = .absent ∧
  fs.backup = .absent ∧
  fs.receipt = .matched

theorem finalFS_isCleanPublished {r : IntentRecord} {ds : Digest}
    (hs : r.effStaged = .valid ds) : (finalFS ds).isCleanPublished r := by
  simp [PubFS.isCleanPublished, finalFS, projectBoard_staged hs]

/-- Exact characterization of every state reachable after `import-pending.json`
with effective target digest `dt` and effective staged digest `ds` is persisted. -/
def ReachableCut (dt ds : Digest) (fs : PubFS) : Prop :=
  if dt = ds then
    fs = { intentPresent := true,  board := .tree ds, staging := .tree ds,   backup := .absent, receipt := .absent } ∨
    fs = { intentPresent := true,  board := .tree ds, staging := .tree ds,   backup := .absent, receipt := .matched } ∨
    fs = { intentPresent := true,  board := .tree ds, staging := .partialRem, backup := .absent, receipt := .matched } ∨
    fs = { intentPresent := true,  board := .tree ds, staging := .absent,    backup := .absent, receipt := .matched } ∨
    fs = { intentPresent := false, board := .tree ds, staging := .absent,    backup := .absent, receipt := .matched }
  else
    fs = { intentPresent := true,  board := .tree dt, staging := .tree ds, backup := .absent,    receipt := .absent } ∨
    fs = { intentPresent := true,  board := .absent,  staging := .tree ds, backup := .tree dt,   receipt := .absent } ∨
    fs = { intentPresent := true,  board := .tree ds, staging := .absent,  backup := .tree dt,   receipt := .absent } ∨
    fs = { intentPresent := true,  board := .tree ds, staging := .absent,  backup := .tree dt,   receipt := .matched } ∨
    fs = { intentPresent := true,  board := .tree ds, staging := .absent,  backup := .partialRem, receipt := .matched } ∨
    fs = { intentPresent := true,  board := .tree ds, staging := .absent,  backup := .absent,    receipt := .matched } ∨
    fs = { intentPresent := false, board := .tree ds, staging := .absent,  backup := .absent,    receipt := .matched }

private theorem reachableCut_closed {r : IntentRecord} (hv : projectIntentValid r = true)
    {dt ds : Digest} (ht : r.effTarget = .valid dt) (hs : r.effStaged = .valid ds)
    (hsd : r.sameDigest = decide (dt = ds)) {fs fs' : PubFS}
    (hcut : ReachableCut dt ds fs) (hstep : PubStep r fs fs') : ReachableCut dt ds fs' := by
  unfold ReachableCut at hcut ⊢
  by_cases heq : dt = ds
  · have hsdT : r.sameDigest = true := by rw [hsd, decide_eq_true heq]
    simp only [heq, ↓reduceIte] at hcut ⊢
    rcases hcut with rfl | rfl | rfl | rfl | rfl <;>
      cases hstep with
      | crashRestart => simp
      | exec hex =>
        simp only [applyAction, kernelAction_eval hv, hsdT,
          projectBoard_staged hs, projectStaging_staged hs,
          projectStaging_absent, projectStaging_matched_tree, projectStaging_matched_partial,
          projectBackup_absent, projectReceipt, expectedDecideStep] at hex
        injection hex with hex; subst hex; simp
      | crashDuringDiscardStaging h1 =>
        simp only [kernelAction_eval hv, hsdT,
          projectBoard_staged hs, projectStaging_staged hs,
          projectStaging_absent, projectStaging_matched_tree, projectStaging_matched_partial,
          projectBackup_absent, projectReceipt, expectedDecideStep] at h1
        cases h1
      | crashDuringRemoveStaging h5 =>
        simp only [kernelAction_eval hv, hsdT,
          projectBoard_staged hs, projectStaging_staged hs,
          projectStaging_absent, projectStaging_matched_tree, projectStaging_matched_partial,
          projectBackup_absent, projectReceipt, expectedDecideStep] at h5
        try cases h5
        try simp
      | crashDuringRemoveBackup h6 =>
        simp only [kernelAction_eval hv, hsdT,
          projectBoard_staged hs, projectStaging_staged hs,
          projectStaging_absent, projectStaging_matched_tree, projectStaging_matched_partial,
          projectBackup_absent, projectReceipt, expectedDecideStep] at h6
        cases h6
  · have hsdF : r.sameDigest = false := by rw [hsd, decide_eq_false heq]
    simp only [heq, ↓reduceIte] at hcut ⊢
    rcases hcut with rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
      cases hstep with
      | crashRestart => simp
      | exec hex =>
        simp only [applyAction, kernelAction_eval hv, hsdF,
          projectBoard_target_ne ht hs heq, projectBoard_staged hs, projectBoard_absent,
          projectStaging_staged hs, projectStaging_absent,
          projectBackup_target ht, projectBackup_absent,
          projectBackup_matched_tree, projectBackup_matched_partial,
          projectReceipt, expectedDecideStep] at hex
        injection hex with hex; subst hex; simp
      | crashDuringDiscardStaging h1 =>
        simp only [kernelAction_eval hv, hsdF,
          projectBoard_target_ne ht hs heq, projectBoard_staged hs, projectBoard_absent,
          projectStaging_staged hs, projectStaging_absent,
          projectBackup_target ht, projectBackup_absent,
          projectBackup_matched_tree, projectBackup_matched_partial,
          projectReceipt, expectedDecideStep] at h1
        cases h1
      | crashDuringRemoveStaging h5 =>
        simp only [kernelAction_eval hv, hsdF,
          projectBoard_target_ne ht hs heq, projectBoard_staged hs, projectBoard_absent,
          projectStaging_staged hs, projectStaging_absent,
          projectBackup_target ht, projectBackup_absent,
          projectBackup_matched_tree, projectBackup_matched_partial,
          projectReceipt, expectedDecideStep] at h5
        cases h5
      | crashDuringRemoveBackup h6 =>
        simp only [kernelAction_eval hv, hsdF,
          projectBoard_target_ne ht hs heq, projectBoard_staged hs, projectBoard_absent,
          projectStaging_staged hs, projectStaging_absent,
          projectBackup_target ht, projectBackup_absent,
          projectBackup_matched_tree, projectBackup_matched_partial,
          projectReceipt, expectedDecideStep] at h6
        try cases h6
        try simp

private theorem reachableCut_recover {r : IntentRecord} (hv : projectIntentValid r = true)
    {dt ds : Digest} (ht : r.effTarget = .valid dt) (hs : r.effStaged = .valid ds)
    (hsd : r.sameDigest = decide (dt = ds)) {fs : PubFS}
    (hcut : ReachableCut dt ds fs) :
    recover 6 r fs = some (finalFS ds) ∧ Trace (ExecStep r) fs (finalFS ds) := by
  unfold ReachableCut at hcut
  by_cases heq : dt = ds
  · have hsdT : r.sameDigest = true := by rw [hsd, decide_eq_true heq]
    simp only [heq, ↓reduceIte] at hcut
    have ha0 : applyAction r { intentPresent := true, board := .tree ds, staging := .tree ds, backup := .absent, receipt := .absent } =
        some { intentPresent := true, board := .tree ds, staging := .tree ds, backup := .absent, receipt := .matched } := by
      simp [applyAction, kernelAction_eval hv, hsdT, projectBoard_staged hs,
        projectStaging_staged hs, projectBackup_absent, projectReceipt, expectedDecideStep]
    have ha1 : applyAction r { intentPresent := true, board := .tree ds, staging := .tree ds, backup := .absent, receipt := .matched } =
        some { intentPresent := true, board := .tree ds, staging := .absent, backup := .absent, receipt := .matched } := by
      simp [applyAction, kernelAction_eval hv, hsdT, projectBoard_staged hs,
        projectStaging_matched_tree, projectBackup_absent, projectReceipt, expectedDecideStep]
    have ha1p : applyAction r { intentPresent := true, board := .tree ds, staging := .partialRem, backup := .absent, receipt := .matched } =
        some { intentPresent := true, board := .tree ds, staging := .absent, backup := .absent, receipt := .matched } := by
      simp [applyAction, kernelAction_eval hv, hsdT, projectBoard_staged hs,
        projectStaging_matched_partial, projectBackup_absent, projectReceipt, expectedDecideStep]
    have ha2 : applyAction r { intentPresent := true, board := .tree ds, staging := .absent, backup := .absent, receipt := .matched } =
        some (finalFS ds) := by
      simp [applyAction, finalFS, kernelAction_eval hv, hsdT, projectBoard_staged hs,
        projectStaging_absent, projectBackup_absent, projectReceipt, expectedDecideStep]
    have hdone : kernelAction r (finalFS ds) = 0 := by
      simp [finalFS, kernelAction_eval hv, projectStaging_absent, expectedDecideStep]
    rcases hcut with rfl | rfl | rfl | rfl | rfl
    · exact ⟨by simp [recover, ha0, ha1, ha2, hdone, kernelAction_eval hv, hsdT,
          projectBoard_staged hs, projectStaging_staged hs, projectStaging_matched_tree,
          projectStaging_absent, projectBackup_absent, projectReceipt, expectedDecideStep],
        .cons (.step ha0) (.cons (.step ha1) (.cons (.step ha2) (.nil _)))⟩
    · exact ⟨by simp [recover, ha1, ha2, hdone, kernelAction_eval hv, hsdT,
          projectBoard_staged hs, projectStaging_matched_tree,
          projectStaging_absent, projectBackup_absent, projectReceipt, expectedDecideStep],
        .cons (.step ha1) (.cons (.step ha2) (.nil _))⟩
    · exact ⟨by simp [recover, ha1p, ha2, hdone, kernelAction_eval hv, hsdT,
          projectBoard_staged hs, projectStaging_matched_partial,
          projectStaging_absent, projectBackup_absent, projectReceipt, expectedDecideStep],
        .cons (.step ha1p) (.cons (.step ha2) (.nil _))⟩
    · exact ⟨by simp [recover, ha2, hdone, kernelAction_eval hv, hsdT,
          projectBoard_staged hs, projectStaging_absent, projectBackup_absent,
          projectReceipt, expectedDecideStep],
        .cons (.step ha2) (.nil _)⟩
    · exact ⟨by
          change recover 6 r (finalFS ds) = some (finalFS ds)
          unfold recover; rw [hdone]; rfl,
        .nil _⟩
  · have hsdF : r.sameDigest = false := by rw [hsd, decide_eq_false heq]
    simp only [heq, ↓reduceIte] at hcut
    have hb0 : applyAction r { intentPresent := true, board := .tree dt, staging := .tree ds, backup := .absent, receipt := .absent } =
        some { intentPresent := true, board := .absent, staging := .tree ds, backup := .tree dt, receipt := .absent } := by
      simp [applyAction, kernelAction_eval hv, hsdF, projectBoard_target_ne ht hs heq,
        projectStaging_staged hs, projectBackup_absent, projectReceipt, expectedDecideStep]
    have hb1 : applyAction r { intentPresent := true, board := .absent, staging := .tree ds, backup := .tree dt, receipt := .absent } =
        some { intentPresent := true, board := .tree ds, staging := .absent, backup := .tree dt, receipt := .absent } := by
      simp [applyAction, kernelAction_eval hv, hsdF, projectBoard_absent,
        projectStaging_staged hs, projectBackup_target ht, projectReceipt, expectedDecideStep]
    have hb2 : applyAction r { intentPresent := true, board := .tree ds, staging := .absent, backup := .tree dt, receipt := .absent } =
        some { intentPresent := true, board := .tree ds, staging := .absent, backup := .tree dt, receipt := .matched } := by
      simp [applyAction, kernelAction_eval hv, hsdF, projectBoard_staged hs,
        projectStaging_absent, projectBackup_target ht, projectReceipt, expectedDecideStep]
    have hb3 : applyAction r { intentPresent := true, board := .tree ds, staging := .absent, backup := .tree dt, receipt := .matched } =
        some { intentPresent := true, board := .tree ds, staging := .absent, backup := .absent, receipt := .matched } := by
      simp [applyAction, kernelAction_eval hv, hsdF, projectBoard_staged hs,
        projectStaging_absent, projectBackup_matched_tree, projectReceipt, expectedDecideStep]
    have hb3p : applyAction r { intentPresent := true, board := .tree ds, staging := .absent, backup := .partialRem, receipt := .matched } =
        some { intentPresent := true, board := .tree ds, staging := .absent, backup := .absent, receipt := .matched } := by
      simp [applyAction, kernelAction_eval hv, hsdF, projectBoard_staged hs,
        projectStaging_absent, projectBackup_matched_partial, projectReceipt, expectedDecideStep]
    have hb4 : applyAction r { intentPresent := true, board := .tree ds, staging := .absent, backup := .absent, receipt := .matched } =
        some (finalFS ds) := by
      simp [applyAction, finalFS, kernelAction_eval hv, hsdF, projectBoard_staged hs,
        projectStaging_absent, projectBackup_absent, projectReceipt, expectedDecideStep]
    have hdone : kernelAction r (finalFS ds) = 0 := by
      simp [finalFS, kernelAction_eval hv, projectStaging_absent, expectedDecideStep]
    rcases hcut with rfl | rfl | rfl | rfl | rfl | rfl | rfl
    · exact ⟨by simp [recover, hb0, hb1, hb2, hb3, hb4, hdone, kernelAction_eval hv, hsdF,
          projectBoard_target_ne ht hs heq, projectBoard_absent, projectBoard_staged hs,
          projectStaging_staged hs, projectStaging_absent, projectBackup_target ht,
          projectBackup_absent, projectBackup_matched_tree, projectReceipt, expectedDecideStep],
        .cons (.step hb0) (.cons (.step hb1) (.cons (.step hb2) (.cons (.step hb3) (.cons (.step hb4) (.nil _)))))⟩
    · exact ⟨by simp [recover, hb1, hb2, hb3, hb4, hdone, kernelAction_eval hv, hsdF,
          projectBoard_absent, projectBoard_staged hs, projectStaging_staged hs,
          projectStaging_absent, projectBackup_target ht, projectBackup_absent,
          projectBackup_matched_tree, projectReceipt, expectedDecideStep],
        .cons (.step hb1) (.cons (.step hb2) (.cons (.step hb3) (.cons (.step hb4) (.nil _))))⟩
    · exact ⟨by simp [recover, hb2, hb3, hb4, hdone, kernelAction_eval hv, hsdF,
          projectBoard_staged hs, projectStaging_absent, projectBackup_target ht,
          projectBackup_absent, projectBackup_matched_tree, projectReceipt, expectedDecideStep],
        .cons (.step hb2) (.cons (.step hb3) (.cons (.step hb4) (.nil _)))⟩
    · exact ⟨by simp [recover, hb3, hb4, hdone, kernelAction_eval hv, hsdF,
          projectBoard_staged hs, projectStaging_absent, projectBackup_absent,
          projectBackup_matched_tree, projectReceipt, expectedDecideStep],
        .cons (.step hb3) (.cons (.step hb4) (.nil _))⟩
    · exact ⟨by simp [recover, hb3p, hb4, hdone, kernelAction_eval hv, hsdF,
          projectBoard_staged hs, projectStaging_absent, projectBackup_absent,
          projectBackup_matched_partial, projectReceipt, expectedDecideStep],
        .cons (.step hb3p) (.cons (.step hb4) (.nil _))⟩
    · exact ⟨by simp [recover, hb4, hdone, kernelAction_eval hv, hsdF,
          projectBoard_staged hs, projectStaging_absent, projectBackup_absent,
          projectReceipt, expectedDecideStep],
        .cons (.step hb4) (.nil _)⟩
    · exact ⟨by
          change recover 6 r (finalFS ds) = some (finalFS ds)
          unfold recover; rw [hdone]; rfl,
        .nil _⟩

/-- Main convergence theorem: for ANY valid concrete `IntentRecord` (Schema 1
with omitted or explicit `StagedDigest`, or Schema 2, with arbitrary target and
staged digests `dt, ds`) and ANY trace of atomic steps, arbitrary crashes,
restarts, and mid-cleanup partial deletions starting from `preparedFS dt ds`,
recovery always finishes in at most 6 atomic steps to the unique clean published
terminal state `finalFS ds`. -/
theorem every_reachable_cut_finishes (r : IntentRecord) (hv : projectIntentValid r = true)
    {dt ds : Digest} (ht : r.effTarget = .valid dt) (hs : r.effStaged = .valid ds)
    {fs : PubFS} (htr : Trace (PubStep r) (preparedFS dt ds) fs) :
    recover 6 r fs = some (finalFS ds) ∧
    (finalFS ds).isCleanPublished r ∧
    Trace (ExecStep r) fs (finalFS ds) := by
  have hsd : r.sameDigest = decide (dt = ds) := by
    simp only [IntentRecord.sameDigest, ht, hs]
  have h0 : ReachableCut dt ds (preparedFS dt ds) := by
    unfold ReachableCut preparedFS
    by_cases heq : dt = ds
    · simp [heq]
    · simp [heq]
  have hcut : ReachableCut dt ds fs :=
    Trace.preserve htr (fun _ _ h e => reachableCut_closed hv ht hs hsd h e) h0
  obtain ⟨hrec, hexec⟩ := reachableCut_recover hv ht hs hsd hcut
  exact ⟨hrec, finalFS_isCleanPublished hs, hexec⟩

/-- Concrete Schema 1 intent with omitted `StagedDigest` and `EmptyDigest ==
Record.Snapshot` derives `effTarget = effStaged = .valid d` and `sameDigest = true`
directly from its persisted fields, takes the zero-rename fast path without ever
creating `board.before-import`, and converges cleanly to `finalFS d`. -/
theorem schema1_omitted_staged_same_digest_fast_path (d : Digest) :
    let r : IntentRecord := {
      schema := .schema1, snapshot := .valid d, emptyDigest := .valid d,
      targetDigest := .missing, stagedDigest := .missing,
      sourceNonEmpty := true, countsValid := true
    }
    projectIntentValid r = true ∧
    r.effTarget = .valid d ∧
    r.effStaged = .valid d ∧
    r.sameDigest = true ∧
    kernelAction r (preparedFS d d) = 4 ∧
    recover 6 r (preparedFS d d) = some (finalFS d) ∧
    (finalFS d).isCleanPublished r := by
  intro r
  have hv : projectIntentValid r = true := by
    simp [r, projectIntentValid, validateIntent_spec, expectedValidateIntent,
      SchemaKind.toFin, DigestField.isValid, DigestField.isPresent]
  have ht : r.effTarget = .valid d := rfl
  have hs : r.effStaged = .valid d := rfl
  have hsd : r.sameDigest = true := by
    simp [r, IntentRecord.sameDigest, IntentRecord.effTarget, IntentRecord.effStaged]
  have hact : kernelAction r (preparedFS d d) = 4 := by
    simp [kernelAction_eval hv, hsd, preparedFS, projectBoard_staged hs,
      projectStaging_staged hs, projectBackup_absent, projectReceipt, expectedDecideStep]
  obtain ⟨hrec, hclean, _⟩ := every_reachable_cut_finishes r hv ht hs (.nil _)
  exact ⟨hv, ht, hs, hsd, hact, hrec, hclean⟩

/-! ## Fail-closed zero-mutation refusals on non-canonical / tampered cuts -/

/-- Exact set of the four canonical reachable pre-`recorded` disk states. -/
def CanonicalPreRecorded (dt ds : Digest) (fs : PubFS) : Prop :=
  if dt = ds then
    fs = { intentPresent := true, board := .tree ds, staging := .tree ds, backup := .absent, receipt := .absent }
  else
    fs = { intentPresent := true, board := .tree dt, staging := .tree ds, backup := .absent, receipt := .absent } ∨
    fs = { intentPresent := true, board := .absent,  staging := .tree ds, backup := .tree dt, receipt := .absent } ∨
    fs = { intentPresent := true, board := .tree ds, staging := .absent,  backup := .tree dt, receipt := .absent }

private theorem applyAction_none_of_ge8 (r : IntentRecord) (fs : PubFS)
    (hge : kernelAction r fs ≥ 8) :
    applyAction r fs = none ∧ runStep r fs = (fs, false) := by
  have hnone : applyAction r fs = none := by
    unfold applyAction
    have hcases : kernelAction r fs ≠ 0 ∧ kernelAction r fs ≠ 1 ∧ kernelAction r fs ≠ 2 ∧
        kernelAction r fs ≠ 3 ∧ kernelAction r fs ≠ 4 ∧ kernelAction r fs ≠ 5 ∧
        kernelAction r fs ≠ 6 ∧ kernelAction r fs ≠ 7 := by omega
    split <;> simp_all
  exact ⟨hnone, runStep_refused_zero_mutation r fs hnone⟩

/-- Complete fail-closed characterization before `recorded`: for ANY valid
`IntentRecord` and ANY disk state with `intentPresent = true` and
`receipt ≠ .matched`, if `fs` is NOT one of the canonical reachable pre-recorded
cuts, the kernel refuses it (`action ≥ 8`) with ZERO filesystem mutations.
This includes tampered/missing/partial directories, conflicting receipts,
copying `board.import` onto `board` when `dt ≠ ds`, missing `backup` at
`published`, and missing `staging` before `recorded` in a zero-add merge. -/
theorem pre_recorded_non_canonical_refused_without_mutation (r : IntentRecord)
    (hv : projectIntentValid r = true)
    {dt ds : Digest} (ht : r.effTarget = .valid dt) (hs : r.effStaged = .valid ds)
    (fs : PubFS) (hi : fs.intentPresent = true) (hnotrec : fs.receipt ≠ .matched)
    (hnoncan : ¬ CanonicalPreRecorded dt ds fs) :
    kernelAction r fs ≥ 8 ∧ applyAction r fs = none ∧ runStep r fs = (fs, false) := by
  have hsd : r.sameDigest = decide (dt = ds) := by
    simp only [IntentRecord.sameDigest, ht, hs]
  have hge : kernelAction r fs ≥ 8 := by
    cases hr : fs.receipt with
    | matched => exact absurd hr hnotrec
    | conflicts =>
      unfold kernelAction
      rw [hi, hv, hr]
      cases hbd : (projectBoard r fs.board).val == 3 with
      | true =>
        have h3 : projectBoard r fs.board = ⟨3, by decide⟩ := by
          cases hb : projectBoard r fs.board with
          | mk v hvlt =>
            simp only [hb, beq_iff_eq] at hbd
            subst hbd; rfl
        rw [h3, decide_board_other_independent]; omega
      | false =>
        have hne3 : (projectBoard r fs.board).val ≠ 3 := by
          intro h; rw [h] at hbd; cases hbd
        rw [projectReceipt, decide_record_conflict_independent r.sameDigest _ _ _ hne3]; omega
    | absent =>
      cases Nat.lt_or_ge (kernelAction r fs) 8 with
      | inr hge8 => exact hge8
      | inl hlt8 =>
      exfalso
      unfold kernelAction at hlt8
      rw [hi, hv, hr, projectReceipt, pre_recorded_only_canonical_cuts_advance] at hlt8
      have hprojEq : ∀ e, projectBoard r e = ⟨2, by decide⟩ → e = .tree ds := by
        intro e he; cases e with
        | absent | partialRem => simp [projectBoard] at he
        | tree d =>
          simp only [projectBoard, hs] at he
          by_cases hde : d = ds
          · subst hde; rfl
          · have hbf : (DigestField.valid ds == DigestField.valid d) = false := by
              simp; exact Ne.symm hde
            rw [hbf] at he; simp at he
            split at he <;> simp at he
      have hprojTarget : ∀ e, projectBoard r e = ⟨1, by decide⟩ → e = .tree dt := by
        intro e he; cases e with
        | absent | partialRem => simp [projectBoard] at he
        | tree d =>
          simp only [projectBoard, hs, ht] at he
          split at he
          · simp at he
          · by_cases hdt : d = dt
            · subst hdt; rfl
            · have hbf : (DigestField.valid dt == DigestField.valid d) = false := by
                simp; exact Ne.symm hdt
              rw [hbf] at he; simp at he
      have hprojBoardAbs : ∀ e, projectBoard r e = ⟨0, by decide⟩ → e = .absent := by
        intro e he; cases e with
        | absent => rfl
        | partialRem => simp [projectBoard] at he
        | tree d =>
          simp only [projectBoard] at he
          split at he
          · simp at he
          · split at he <;> simp at he
      have hprojStgStaged : ∀ e, projectStaging r .absent e = ⟨1, by decide⟩ → e = .tree ds := by
        intro e he; cases e with
        | absent | partialRem => simp [projectStaging] at he
        | tree d =>
          simp only [projectStaging, hs] at he
          by_cases hde : d = ds
          · subst hde; rfl
          · have hbf : (DigestField.valid ds == DigestField.valid d) = false := by
              simp; exact Ne.symm hde
            rw [hbf] at he; simp at he
      have hprojStgAbs : ∀ e, projectStaging r .absent e = ⟨0, by decide⟩ → e = .absent := by
        intro e he; exact (projectStaging_absent_iff r .absent e).mp (congrArg Fin.val he)
      have hprojBakTarget : ∀ e, projectBackup r .absent e = ⟨1, by decide⟩ → e = .tree dt := by
        intro e he; cases e with
        | absent | partialRem => simp [projectBackup] at he
        | tree d =>
          simp only [projectBackup, ht] at he
          by_cases hdt : d = dt
          · subst hdt; rfl
          · have hbf : (DigestField.valid dt == DigestField.valid d) = false := by
              simp; exact Ne.symm hdt
            rw [hbf] at he; simp at he
      have hprojBakAbs : ∀ e, projectBackup r .absent e = ⟨0, by decide⟩ → e = .absent := by
        intro e he; cases e with
        | absent => rfl
        | partialRem => simp [projectBackup] at he
        | tree d => simp only [projectBackup] at he; split at he <;> simp at he
      cases fs with
      | mk ip bd st bk rc =>
        simp only at hi hr hlt8 hnoncan
        subst hi hr
        rcases hlt8 with ⟨hsf, hbv, hsv, hkv⟩ | ⟨hsf, hbv, hsv, hkv⟩ | ⟨hsf, hbv, hsv, hkv⟩ | ⟨hst, hbv, hsv, hkv⟩
        · have hne : dt ≠ ds := by rw [hsd] at hsf; exact of_decide_eq_false hsf
          have hbd := hprojTarget bd (Fin.ext hbv)
          have hst := hprojStgStaged st (Fin.ext hsv)
          have hbk := hprojBakAbs bk (Fin.ext hkv)
          subst hbd hst hbk
          exact hnoncan (by unfold CanonicalPreRecorded; simp [hne])
        · have hne : dt ≠ ds := by rw [hsd] at hsf; exact of_decide_eq_false hsf
          have hbd := hprojBoardAbs bd (Fin.ext hbv)
          have hst := hprojStgStaged st (Fin.ext hsv)
          have hbk := hprojBakTarget bk (Fin.ext hkv)
          subst hbd hst hbk
          exact hnoncan (by unfold CanonicalPreRecorded; simp [hne])
        · have hne : dt ≠ ds := by rw [hsd] at hsf; exact of_decide_eq_false hsf
          have hbd := hprojEq bd (Fin.ext hbv)
          have hst := hprojStgAbs st (Fin.ext hsv)
          have hbk := hprojBakTarget bk (Fin.ext hkv)
          subst hbd hst hbk
          exact hnoncan (by unfold CanonicalPreRecorded; simp [hne])
        · have heq : dt = ds := by rw [hsd] at hst; exact of_decide_eq_true hst
          have hbd := hprojEq bd (Fin.ext hbv)
          have hst' := hprojStgStaged st (Fin.ext hsv)
          have hbk := hprojBakAbs bk (Fin.ext hkv)
          subst hbd hst' hbk
          exact hnoncan (by unfold CanonicalPreRecorded; simp [heq])
  obtain ⟨hnone, hrun⟩ := applyAction_none_of_ge8 r fs hge
  exact ⟨hge, hnone, hrun⟩

/-- Unified fail-closed refusal predicate covering BOTH:
1. any pre-`recorded` non-canonical state (tampered/missing/copied dirs,
   conflicting receipt, missing backup at `published`, missing staging in zero-add);
2. any post-`recorded` state whose `board` does not match `effStaged` (missing,
   partial, reverted to `dt ≠ ds`, or tampered to any other digest). -/
def TamperedOrMissing (dt ds : Digest) (fs : PubFS) : Prop :=
  fs.intentPresent = true ∧ (
    (fs.receipt ≠ .matched ∧ ¬ CanonicalPreRecorded dt ds fs) ∨
    (fs.receipt = .matched ∧ fs.board ≠ .tree ds)
  )

theorem tampered_cut_refused_without_mutation (r : IntentRecord)
    (hv : projectIntentValid r = true)
    {dt ds : Digest} (ht : r.effTarget = .valid dt) (hs : r.effStaged = .valid ds)
    (fs : PubFS) (hbad : TamperedOrMissing dt ds fs) :
    kernelAction r fs ≥ 8 ∧ applyAction r fs = none ∧ runStep r fs = (fs, false) := by
  obtain ⟨hi, hpre | hpost⟩ := hbad
  · exact pre_recorded_non_canonical_refused_without_mutation r hv ht hs fs hi hpre.1 hpre.2
  · obtain ⟨hrec, hne⟩ := hpost
    have hnot2 : projectBoard r fs.board ≠ ⟨2, by decide⟩ := by
      intro h2
      cases hb : fs.board with
      | absent | partialRem => simp [hb, projectBoard] at h2
      | tree d =>
        simp only [hb, projectBoard, hs] at h2
        by_cases hde : d = ds
        · subst hde; exact hne hb
        · have hbf : (DigestField.valid ds == DigestField.valid d) = false := by
            simp; exact Ne.symm hde
          rw [hbf] at h2; simp at h2
          split at h2 <;> simp at h2
    have hge : kernelAction r fs ≥ 8 := by
      unfold kernelAction
      rw [hi, hv, hrec, projectReceipt]
      cases hbd : projectBoard r fs.board with
      | mk v hvlt =>
        have hvne2 : v ≠ 2 := by intro hv2; subst hv2; exact hnot2 hbd
        match v, hvlt, hvne2 with
        | 0, _, _ => rw [decide_recorded_without_published_independent _ _ _ _ (by simp) (by simp)]; omega
        | 1, _, _ => rw [decide_recorded_without_published_independent _ _ _ _ (by simp) (by simp)]; omega
        | 3, _, _ => rw [decide_board_other_independent]; omega
    obtain ⟨hnone, hrun⟩ := applyAction_none_of_ge8 r fs hge
    exact ⟨hge, hnone, hrun⟩

/-- Explicit refusal theorem for the exact PMQA-001 counterexample: on a
distinct-digest import (`dt ≠ ds`), copying `board.import` onto `board` while
keeping `board.import` (with no backup and no receipt) is refused with
`rejectBoardDigest` (9) and zero filesystem mutation. -/
theorem pmqa001_copied_staging_over_board_refused (r : IntentRecord)
    (hv : projectIntentValid r = true)
    {dt ds : Digest} (ht : r.effTarget = .valid dt) (hs : r.effStaged = .valid ds)
    (hne : dt ≠ ds) :
    let bad : PubFS := {
      intentPresent := true, board := .tree ds, staging := .tree ds,
      backup := .absent, receipt := .absent
    }
    kernelAction r bad = 9 ∧ applyAction r bad = none ∧ runStep r bad = (bad, false) := by
  intro bad
  have hsdF : r.sameDigest = false := by
    simp only [IntentRecord.sameDigest, ht, hs, decide_eq_false hne]
  have hact : kernelAction r bad = 9 := by
    simp [bad, kernelAction_eval hv, hsdF, projectBoard_staged hs,
      projectStaging_staged hs, projectBackup_absent, projectReceipt, expectedDecideStep]
  have hge : kernelAction r bad ≥ 8 := by omega
  obtain ⟨hnone, hrun⟩ := applyAction_none_of_ge8 r bad hge
  exact ⟨hact, hnone, hrun⟩

/-! ## Schema 1 / Schema 2 compatibility and post-recovery idempotency -/

/-- Any valid Schema 1 `IntentRecord` (whether `StagedDigest` is omitted falling
back to `Record.Snapshot` or explicitly set) and any valid Schema 2 `IntentRecord`
with matching effective target and staged digests induce the exact same derived
`sameDigest`, identical kernel decisions, identical recovery outcomes on every
disk state, and idempotent replay after reaching `finalFS`. -/
theorem schema1_schema2_compat_and_post_recovery_idempotent (r1 r2 : IntentRecord)
    (_hs1 : r1.schema = .schema1) (_hs2 : r2.schema = .schema2)
    (hv1 : projectIntentValid r1 = true) (hv2 : projectIntentValid r2 = true)
    (htEq : r1.effTarget = r2.effTarget) (hsEq : r1.effStaged = r2.effStaged)
    (fs : PubFS) (k : Nat) :
    r1.sameDigest = r2.sameDigest ∧
    kernelAction r1 fs = kernelAction r2 fs ∧
    recover k r1 fs = recover k r2 fs ∧
    (∀ ds, r1.effStaged = .valid ds →
      kernelAction r1 (finalFS ds) = 0 ∧
      recover k r1 (finalFS ds) = some (finalFS ds) ∧
      (finalFS ds).receipt = .matched) := by
  have hsdEq : r1.sameDigest = r2.sameDigest := by
    unfold IntentRecord.sameDigest; rw [htEq, hsEq]
  have hact : ∀ s, kernelAction r1 s = kernelAction r2 s := by
    intro s; unfold kernelAction
    have hpb : projectBoard r1 s.board = projectBoard r2 s.board := by
      cases s.board <;> simp [projectBoard, htEq, hsEq]
    have hps : projectStaging r1 s.receipt s.staging = projectStaging r2 s.receipt s.staging := by
      cases s.staging <;> cases s.receipt <;> simp [projectStaging, hsEq]
    have hpk : projectBackup r1 s.receipt s.backup = projectBackup r2 s.receipt s.backup := by
      cases s.backup <;> cases s.receipt <;> simp [projectBackup, htEq]
    rw [hv1, hv2, hsdEq, hpb, hps, hpk]
  have hrecEq : ∀ n s, recover n r1 s = recover n r2 s := by
    intro n
    induction n with
    | zero => intro s; rfl
    | succ n ih =>
      intro s; simp only [recover, hact s, applyAction]
      split
      · rfl
      · split <;> try rfl
        all_goals exact ih _
  refine ⟨hsdEq, hact fs, hrecEq k fs, ?_⟩
  intro ds _hds
  have hdone : kernelAction r1 (finalFS ds) = 0 := by
    simp [kernelAction_eval hv1, finalFS, projectStaging_absent, expectedDecideStep]
  have hidem : recover k r1 (finalFS ds) = some (finalFS ds) := by
    cases k with
    | zero => rfl
    | succ n => simp [recover, hdone]
  exact ⟨hdone, hidem, rfl⟩

/-! ## Negative controls (Lean side) -/

private def sampleSchema2 (dt ds : Digest) : IntentRecord where
  schema         := .schema2
  snapshot       := .valid ds
  emptyDigest    := .missing
  targetDigest   := .valid dt
  stagedDigest   := .valid ds
  sourceNonEmpty := true
  countsValid    := true

def strictBackupAfterRecorded (intentPresent intentValid sameDigest : Bool)
    (board staging backup : Fin 4) (receipt : Fin 3) : Nat :=
  if intentPresent && intentValid && backup.val != 0 && backup.val != 1 then 12
  else expectedDecideStep intentPresent intentValid sameDigest board staging backup receipt

theorem neg_ctrl_strict_backup_after_recorded_stalls :
    let r := sampleSchema2 1 2
    let cut : PubFS := {
      intentPresent := true, board := .tree 2, staging := .absent,
      backup := .partialRem, receipt := .matched
    }
    Trace (PubStep r) (preparedFS 1 2) cut ∧
    strictBackupAfterRecorded cut.intentPresent (projectIntentValid r) r.sameDigest
      (projectBoard r cut.board) (projectStaging r cut.receipt cut.staging)
      (projectBackup r cut.receipt cut.backup) (projectReceipt cut.receipt) = 12 ∧
    kernelAction r cut = 6 ∧
    recover 6 r cut = some (finalFS 2) := by
  intro r cut
  have s0 : PubStep r (preparedFS 1 2)
      { intentPresent := true, board := .absent, staging := .tree 2, backup := .tree 1, receipt := .absent } :=
    .exec (by decide)
  have s1 : PubStep r
      { intentPresent := true, board := .absent, staging := .tree 2, backup := .tree 1, receipt := .absent }
      { intentPresent := true, board := .tree 2, staging := .absent, backup := .tree 1, receipt := .absent } :=
    .exec (by decide)
  have s2 : PubStep r
      { intentPresent := true, board := .tree 2, staging := .absent, backup := .tree 1, receipt := .absent }
      { intentPresent := true, board := .tree 2, staging := .absent, backup := .tree 1, receipt := .matched } :=
    .exec (by decide)
  have s3 : PubStep r
      { intentPresent := true, board := .tree 2, staging := .absent, backup := .tree 1, receipt := .matched }
      cut :=
    .crashDuringRemoveBackup (by decide)
  exact ⟨.cons s0 (.cons s1 (.cons s2 (.cons s3 (.nil _)))), by decide, by decide, by decide⟩

def strictStagingAfterRecorded (intentPresent intentValid sameDigest : Bool)
    (board staging backup : Fin 4) (receipt : Fin 3) : Nat :=
  if intentPresent && intentValid && staging.val != 0 && staging.val != 1 then 14
  else expectedDecideStep intentPresent intentValid sameDigest board staging backup receipt

theorem neg_ctrl_strict_staging_after_recorded_zero_diff_stalls :
    let r := sampleSchema2 7 7
    let cut : PubFS := {
      intentPresent := true, board := .tree 7, staging := .partialRem,
      backup := .absent, receipt := .matched
    }
    Trace (PubStep r) (preparedFS 7 7) cut ∧
    strictStagingAfterRecorded cut.intentPresent (projectIntentValid r) r.sameDigest
      (projectBoard r cut.board) (projectStaging r cut.receipt cut.staging)
      (projectBackup r cut.receipt cut.backup) (projectReceipt cut.receipt) = 14 ∧
    kernelAction r cut = 5 ∧
    recover 6 r cut = some (finalFS 7) := by
  intro r cut
  have s0 : PubStep r (preparedFS 7 7)
      { intentPresent := true, board := .tree 7, staging := .tree 7, backup := .absent, receipt := .matched } :=
    .exec (by decide)
  have s1 : PubStep r
      { intentPresent := true, board := .tree 7, staging := .tree 7, backup := .absent, receipt := .matched }
      cut :=
    .crashDuringRemoveStaging (by decide)
  exact ⟨.cons s0 (.cons s1 (.nil _)), by decide, by decide, by decide⟩

def laxBackupBeforeRecorded (intentPresent intentValid sameDigest : Bool)
    (board staging backup : Fin 4) (receipt : Fin 3) : Nat :=
  if !intentPresent then
    if staging.val != 0 then 1 else 0
  else if !intentValid then 8
  else if board.val == 3 then 9
  else if receipt.val == 2 then 10
  else if receipt.val == 1 && board.val != 2 then 11
  else if board.val != 2 && staging.val == 0 then 13
  else if receipt.val == 0 && staging.val != 0 && staging.val != 1 then 14
  else if board.val != 2 then
    if sameDigest then 15
    else if backup.val == 0 then
      if board.val == 0 then 15 else 2
    else 3
  else if receipt.val == 0 then 4
  else if staging.val != 0 then 5
  else if backup.val != 0 then 6
  else 7

theorem neg_ctrl_unchecked_backup_before_recorded_accepts_tampered :
    let r := sampleSchema2 1 2
    let bad : PubFS := {
      intentPresent := true, board := .absent, staging := .tree 2,
      backup := .tree 99, receipt := .absent
    }
    laxBackupBeforeRecorded bad.intentPresent (projectIntentValid r) r.sameDigest
      (projectBoard r bad.board) (projectStaging r bad.receipt bad.staging)
      (projectBackup r bad.receipt bad.backup) (projectReceipt bad.receipt) = 3 ∧
    kernelAction r bad = 12 ∧
    runStep r bad = (bad, false) := by
  decide

/-- Mutated decision rule that ignores `sameDigest` when `board = staged` and
`receipt = absent` (reproducing the PMQA-001 vulnerability). -/
def laxSameDigestWriteRecord (intentPresent intentValid _sameDigest : Bool)
    (board staging backup : Fin 4) (receipt : Fin 3) : Nat :=
  if intentPresent && intentValid && board.val == 2 && receipt.val == 0 then 4
  else expectedDecideStep intentPresent intentValid false board staging backup receipt

/-- Dropping the `sameDigest` check erroneously advances with `writeRecord` (4)
when `board.import` was copied onto `board` before `recorded` on a distinct-digest
import, whereas the real kernel refuses with `rejectBoardDigest` (9) and zero
filesystem mutation. -/
theorem neg_ctrl_omitted_sameDigest_accepts_copied_board :
    let r := sampleSchema2 1 2
    let bad : PubFS := {
      intentPresent := true, board := .tree 2, staging := .tree 2,
      backup := .absent, receipt := .absent
    }
    laxSameDigestWriteRecord bad.intentPresent (projectIntentValid r) r.sameDigest
      (projectBoard r bad.board) (projectStaging r bad.receipt bad.staging)
      (projectBackup r bad.receipt bad.backup) (projectReceipt bad.receipt) = 4 ∧
    kernelAction r bad = 9 ∧
    runStep r bad = (bad, false) := by
  decide

def audited : List Lean.Name := [
  ``valid_effective_digests,
  ``runStep_refused_zero_mutation,
  ``pre_intent_crash_preserves_target,
  ``finalFS_isCleanPublished,
  ``every_reachable_cut_finishes,
  ``schema1_omitted_staged_same_digest_fast_path,
  ``pre_recorded_non_canonical_refused_without_mutation,
  ``tampered_cut_refused_without_mutation,
  ``pmqa001_copied_staging_over_board_refused,
  ``schema1_schema2_compat_and_post_recovery_idempotent,
  ``neg_ctrl_strict_backup_after_recorded_stalls,
  ``neg_ctrl_strict_staging_after_recorded_zero_diff_stalls,
  ``neg_ctrl_unchecked_backup_before_recorded_accepts_tampered,
  ``neg_ctrl_omitted_sameDigest_accepts_copied_board
]

end KanderFormal.Proofs.ImportPublicationRecovery
