import KanderFormal.Proofs.UnifiedWorkflowControl

namespace KanderFormal.Proofs.UnifiedWorkflow
open KanderFormal

theorem policy_binding_recover_open_refused (cp : ControlPlaneParams) {c d : ControlPlaneState}
    (h : ControlPlaneStep cp c d) :
    (d.policy ≠ c.policy → (∃ e, e.name ≠ "recoverOpen" ∧
        step ProjectPolicy.M cp.policy c.policy e = some d.policy) ∨
      ∃ x y, c.policy = ProjectPolicy.enc x ∧ d.policy = ProjectPolicy.enc y ∧
        ProjectPolicyRecovery.FaithfulPolicyTrace cp.policy x y 0) ∧
    (d.binding ≠ c.binding ∨ d.bindingLog ≠ c.bindingLog →
      (∃ e x rows, BindingEnabled cp c e d.binding ∧ c.binding = ProjectBinding.enc x ∧
        ProjectBindingJournal.BindingRows x c.bindingLog e rows ∧ d.bindingLog = c.bindingLog ++ rows) ∨
      ∃ x disk stored, BindingSettled cp c disk stored x d.bindingLog ∧
        d.binding = ProjectBinding.enc (ProjectBinding.recovered x)) := by
  cases h with
  | policy _ ordinary h => exact ⟨fun _ => .inl ⟨_, ordinary, h⟩, fun h => by simp at h⟩
  | recoverPolicy _ _ _ _ _ encoded trace _ _ =>
    exact ⟨fun _ => .inr ⟨_, _, encoded, rfl, trace⟩, fun h => by simp at h⟩
  | binding h encoded written =>
    exact ⟨fun h => absurd rfl h, fun _ => .inl ⟨_, _, _, h, encoded, written, rfl⟩⟩
  | recoverBinding h => exact ⟨fun h => absurd rfl h, fun _ => .inr ⟨_, _, _, h, rfl⟩⟩
  | _ => exact ⟨fun h => absurd rfl h, fun h => by rcases h with h | h <;> exact absurd rfl h⟩

theorem binding_reopen {cp : ControlPlaneParams} {c : ControlPlaneState}
    (hi : ControlPlaneInv cp c) {x : ProjectBinding.PB} (hx : c.binding = ProjectBinding.enc x)
    (disk : ProjectBindingRecovery.BindingDisk Nat) (rev : disk.bindingRev = x.bindingRev)
    (kind : disk.kind = x.kind)
    {stored : List (ProjectBindingRecovery.BindingAuditLine Nat Nat Nat)}
    (read : ProjectBindingJournal.BindingLogRead cp.binding disk c.bindingLog stored) :
    ∃ d : ControlPlaneState,
      ControlPlaneStep cp c d ∧ ControlPlaneInv cp d ∧
      BindingSettled cp c disk stored x d.bindingLog ∧
      d = { c with binding := ProjectBinding.enc (ProjectBinding.recovered x), bindingLog := d.bindingLog } ∧
      (∀ w, .write w ∈ c.bindingLog → ¬ ProjectBindingRecovery.bindingAppliedTo disk w →
        ProjectBindingRecovery.voidedBindingAttempts d.bindingLog w.attemptId = true) ∧
      ProjectBindingRecovery.BindingRecovered x (ProjectBinding.recovered x) 0 ∧
      lookup "broken" d.binding = some (boolV false) ∧ lookup "phase" d.binding = some (enumV 0) := by
  obtain ⟨valid, h⟩ := binding_reopen_settles hi hx disk rev kind read
  obtain ⟨_, _, _, voided, _, _, _⟩ :=
    ProjectBindingRecovery.binding_startupVoidLog_sound_and_idempotent valid
  exact ⟨_, .recoverBinding h, controlPlaneStep_preserves_inv (.recoverBinding h) hi, h, rfl, voided,
    (ProjectBindingRecovery.binding_recovered_settles (hx ▸ hi.bindingReach)).2,
    by simp [ProjectBinding.enc, ProjectBinding.recovered, lookup],
    by simp [ProjectBinding.enc, ProjectBinding.recovered, lookup]⟩

theorem binding_reopen_always_possible {cp : ControlPlaneParams} {c : ControlPlaneState}
    (hi : ControlPlaneInv cp c) :
    ∃ x disk d, BindingSettled cp c disk c.bindingLog x d.bindingLog ∧ ControlPlaneStep cp c d ∧
      ControlPlaneInv cp d ∧
      lookup "broken" d.binding = some (boolV false) ∧ lookup "phase" d.binding = some (enumV 0) := by
  obtain ⟨x, hx, _⟩ := hi.bindingJournal
  obtain ⟨d, hd, hid, hs, _, _, _, clean, idle⟩ :=
    binding_reopen hi hx (ProjectBindingJournal.diskOf x 0) rfl rfl (.inl rfl)
  exact ⟨x, _, d, hs, hd, hid, clean, idle⟩

theorem binding_settlement_requires_valid_records {cp : ControlPlaneParams} {c : ControlPlaneState}
    {disk : ProjectBindingRecovery.BindingDisk Nat}
    {stored log' : List (ProjectBindingRecovery.BindingAuditLine Nat Nat Nat)} {x : ProjectBinding.PB}
    (h : BindingSettled cp c disk stored x log') :
    ProjectBindingRecovery.BindingRecordsValid cp.binding disk stored := by
  refine Decidable.byContradiction fun invalid => ?_
  have refused := (ProjectBindingRecovery.binding_invalid_records_refused).1.mpr invalid
  cases refused.symm.trans h.settled

theorem binding_lost_row_keeps_closed {cp : ControlPlaneParams} {c : ControlPlaneState}
    {stored : List (ProjectBindingRecovery.BindingAuditLine Nat Nat Nat)}
    {row : ProjectBindingRecovery.BindingAuditLine Nat Nat Nat}
    (written : row ∈ c.bindingLog) (lost : row ∉ stored) (disk : ProjectBindingRecovery.BindingDisk Nat)
    (x : ProjectBinding.PB) (log' : List (ProjectBindingRecovery.BindingAuditLine Nat Nat Nat)) :
    ¬ BindingSettled cp c disk stored x log' :=
  fun h => ProjectBindingJournal.binding_lost_row_not_read written lost h.read

theorem binding_enabled_steps {cp : ControlPlaneParams} {c : ControlPlaneState}
    (hi : ControlPlaneInv cp c) {e : Event} {s : State} (h : BindingEnabled cp c e s) :
    ∃ rows, ControlPlaneStep cp c { c with binding := s, bindingLog := c.bindingLog ++ rows } := by
  obtain ⟨x, hx, hj⟩ := hi.bindingJournal
  obtain ⟨rows, written⟩ := ProjectBindingJournal.binding_rows_exist (hj 0) (hx ▸ h.accepted)
  exact ⟨rows, .binding h hx written⟩

theorem binding_broken_persists {cp : ControlPlaneParams} {c : ControlPlaneState}
    (hi : ControlPlaneInv cp c) {x : ProjectBinding.PB} (hx : c.binding = ProjectBinding.enc x)
    (broken : x.broken = true) {e : Event} {s : State} (h : BindingEnabled cp c e s) :
    e.name ∈ ["registerExisting", "allowStartHost"] ∧
      ∃ y : ProjectBinding.PB, s = ProjectBinding.enc y ∧ y.broken = true ∧
        y.bindingRev = x.bindingRev ∧ y.kind = x.kind ∧ y.attempt = x.attempt ∧ y.attemptRev = x.attemptRev := by
  have hr : Reachable ProjectBinding.M cp.binding (ProjectBinding.enc x) := hx ▸ hi.bindingReach
  have hs : step ProjectBinding.M cp.binding (ProjectBinding.enc x) e = some s := hx ▸ h.accepted
  have hb := ProjectBinding.bounds_of_reach hr
  have P := ProjectBinding.props_of_reach hr
  obtain ⟨check, noop, begin_, commit, finish, void, voidFailed, applied⟩ :=
    (ProjectBinding.binding_crash_audit_soundness_and_broken_lock hr).2.1 broken
  have hreg := (P.brokenState broken).1
  have hkind := (P.brokenState broken).2.1
  have none_of : ∀ {t : Option State}, t = none → t = some s → False := by
    rintro _ rfl h; cases h
  rcases ProjectBinding.accepted_cases hs with
    ⟨nv, rv, lv, mv, ml, hr_, hl, cl, un, ic, do_, rfl⟩ |
    ⟨ml, rr, rl, ss, hc, hi_, hso, hsch, hrr, hrl, hss, rfl⟩ |
    ⟨cl, rfl⟩ | rfl |
    ⟨cv, tv, em, st, ss, hc, hi_, hso, hsch, rm, hss, rfl⟩ |
    ⟨cv, tv, em, rfl⟩ |
    ⟨tk, cv, tv, em, ss, hc, hi_, hso, hsch, rm, htk, hss, rfl⟩ |
    rfl | rfl | rfl | rfl | rfl | ⟨rm, rfl⟩ | ⟨sh, rfl⟩
  · rw [ProjectBinding.step_registerNew] at hs; simp [hreg] at hs
  · rw [ProjectBinding.step_registerExisting cp.binding x hb] at hs
    obtain ⟨_, rfl⟩ := ProofKit.ite_some_enc hs
    exact ⟨by simp, _, rfl, broken, rfl, rfl, rfl, rfl⟩
  · rw [ProjectBinding.step_commitFirstBind cp.binding x hb] at hs; simp [hkind] at hs
  · rw [ProjectBinding.step_rollbackFirstBind] at hs; simp [hkind] at hs
  · exact (none_of (check _ _ _ _ _ _ _ _ _ _) hs).elim
  · exact (none_of (noop _ _ _) hs).elim
  · exact (none_of (begin_ _ _ _ _ _ _ _ _ _ _) hs).elim
  · exact (none_of commit hs).elim
  · exact (none_of finish hs).elim
  · exact (none_of void hs).elim
  · exact (none_of voidFailed hs).elim
  · exact absurd rfl h.ordinary
  · exact (none_of (applied _) hs).elim
  · rw [ProjectBinding.step_allowStartHost] at hs
    obtain ⟨_, rfl⟩ := ProofKit.ite_some_enc hs
    exact ⟨by simp, x, rfl, broken, rfl, rfl, rfl, rfl⟩

theorem binding_broken_clears_only_by_settlement {cp : ControlPlaneParams} {c d : ControlPlaneState}
    (hi : ControlPlaneInv cp c) {x : ProjectBinding.PB} (hx : c.binding = ProjectBinding.enc x)
    (broken : x.broken = true) (h : ControlPlaneStep cp c d)
    (cleared : lookup "broken" d.binding = some (boolV false)) :
    ∃ disk stored, BindingSettled cp c disk stored x d.bindingLog ∧
      d.binding = ProjectBinding.enc (ProjectBinding.recovered x) ∧
      ∃ before w, c.bindingLog = before ++ [.write w] ∧ w.rev = x.attemptRev ∧
        d.bindingLog = c.bindingLog ++ [.void w.attemptId] := by
  have hr : Reachable ProjectBinding.M cp.binding (ProjectBinding.enc x) := hx ▸ hi.bindingReach
  have still : lookup "broken" c.binding ≠ some (boolV false) := by
    rw [hx]; simp [ProjectBinding.enc, lookup, broken, boolV]
  cases h with
  | recoverBinding h =>
    rename_i x' disk stored log'
    obtain rfl : x = x' := ProjectBinding.enc_inj (hx.symm.trans h.encoded)
    exact ⟨disk, stored, h, rfl, (binding_settled_log hi h).2.2
      ((ProjectBinding.props_of_reach hr).brokenState broken).2.2.2.2⟩
  | binding h _ _ =>
    obtain ⟨_, y, rfl, hy, _⟩ := binding_broken_persists hi hx broken h
    simp [ProjectBinding.enc, lookup, hy, boolV] at cleared
  | _ => exact absurd cleared still

def bindingCut (cp : ControlPlaneParams) (t0 : Nat) (exp0 : String → Nat) (x : ProjectBinding.PB)
    (log : List (ProjectBindingRecovery.BindingAuditLine Nat Nat Nat)) : ControlPlaneState :=
  { servingControlPlane cp t0 exp0 with binding := ProjectBinding.enc x, bindingLog := log }

private theorem bindingCut_step {cp : ControlPlaneParams} {t0 : Nat} {exp0 : String → Nat}
    {x y : ProjectBinding.PB} {log rows : List (ProjectBindingRecovery.BindingAuditLine Nat Nat Nat)} {e : Event}
    (ordinary : e.name ≠ "recoverOpen")
    (accepted : step ProjectBinding.M cp.binding (ProjectBinding.enc x) e = some (ProjectBinding.enc y))
    (written : ProjectBindingJournal.BindingRows x log e rows) :
    ControlPlaneStep cp (bindingCut cp t0 exp0 x log) (bindingCut cp t0 exp0 y (log ++ rows)) := by
  obtain ⟨clean, idle, _, _⟩ := servingControlPlane_policyBindingReady cp t0 exp0
  exact .binding (c := bindingCut cp t0 exp0 x log) (x := x)
    ⟨servingControlPlane_ready cp t0 exp0, idle, clean, ordinary, accepted⟩ rfl written

private theorem bindingCut_begun (cp : ControlPlaneParams) (t0 : Nat) (exp0 : String → Nat)
    (hmax : cp.binding "maxRev" = 2) :
    WorkflowProgress.Path (ControlPlaneStep cp) (initialControlPlane cp t0 exp0)
      (bindingCut cp t0 exp0 ⟨true, 1, 0, false, 2, 2, 1, 1, 1⟩ [.write ⟨1, 1, 9, 100⟩]) := by
  refine (initial_to_servingControlPlane cp t0 exp0).append ?_
  refine .cons (bindingCut_step (x := ⟨false, 0, 0, false, 0, 0, 0, 0, 0⟩)
    (y := ⟨true, 1, 0, false, 0, 0, 0, 0, 1⟩) (log := []) (rows := [])
    (e := ⟨"registerNew", [boolV true, boolV true, boolV true, boolV true, boolV false,
      boolV true, boolV false, boolV false, boolV false, boolV false, boolV false]⟩) (by decide)
    (by rw [ProjectBinding.step_registerNew]; simp [ProjectBinding.newKind])
    (.silent (by decide) (by decide))) ?_
  refine .cons (bindingCut_step (y := ⟨true, 1, 0, false, 2, 2, 1, 1, 1⟩) (rows := [.write ⟨1, 1, 9, 100⟩])
    (e := ProjectBinding.cleanBegin 2) (by decide) ?_
    (.begun ⟨1, 1, 9, 100⟩ rfl rfl ⟨by simp, by simp⟩ (by simp))) (.nil _)
  rw [ProjectBinding.cleanBegin, ProjectBinding.step_rebindBegin]
  simp [ProjectBinding.anyBlocker, hmax]

theorem witness_binding_void_failed_cut_requires_settlement (cp : ControlPlaneParams) (t0 : Nat)
    (exp0 : String → Nat) (hmax : cp.binding "maxRev" = 2) :
    let c := bindingCut cp t0 exp0 ⟨true, 1, 0, true, 0, 0, 1, 1, 1⟩ [.write ⟨1, 1, 9, 100⟩]
    let disk : ProjectBindingRecovery.BindingDisk Nat := ⟨0, 1, 0⟩
    WorkflowProgress.Path (ControlPlaneStep cp) (initialControlPlane cp t0 exp0) c ∧
    (∀ d, ControlPlaneStep cp c d → lookup "broken" d.binding = some (boolV false) →
      d.bindingLog = [.write ⟨1, 1, 9, 100⟩, .void 1]) ∧
    (∀ x log', ¬ BindingSettled cp c disk [] x log') ∧
    (∀ x log', ¬ BindingSettled cp c disk [.write ⟨1, 1, 9, 100⟩, .write ⟨1, 1, 9, 100⟩] x log') ∧
    ∃ x d, BindingSettled cp c disk [.write ⟨1, 1, 9, 100⟩] x d.bindingLog ∧ ControlPlaneStep cp c d ∧
      d.bindingLog = [.write ⟨1, 1, 9, 100⟩, .void 1] ∧ PolicyBindingReady d := by
  intro c disk
  have path : WorkflowProgress.Path (ControlPlaneStep cp) (initialControlPlane cp t0 exp0) c :=
    (bindingCut_begun cp t0 exp0 hmax).append (.cons (bindingCut_step (rows := [])
      (e := ⟨"rebindVoidFailed", []⟩) (by decide) (by rw [ProjectBinding.step_rebindVoidFailed]; simp)
      (.silent (by decide) (by decide))) (.nil _))
  have hi := controlPath_inv path (initialControlPlane_inv cp t0 exp0)
  have hx : c.binding = ProjectBinding.enc ⟨true, 1, 0, true, 0, 0, 1, 1, 1⟩ := rfl
  have only : ∀ {log' : List (ProjectBindingRecovery.BindingAuditLine Nat Nat Nat)},
      (∃ before w, c.bindingLog = before ++ [.write w] ∧ w.rev = 1 ∧
        log' = c.bindingLog ++ [.void w.attemptId]) → log' = [.write ⟨1, 1, 9, 100⟩, .void 1] := by
    rintro _ ⟨before, w, hlog, _, rfl⟩
    have hw : some (ProjectBindingRecovery.BindingAuditLine.write ⟨1, 1, 9, 100⟩) = some (.write w) :=
      (congrArg List.getLast? hlog).trans List.getLast?_concat
    cases hw; rfl
  obtain ⟨d, hd, _, hs, heq, _, _, clean, idle⟩ := binding_reopen hi hx disk rfl rfl (.inl rfl)
  refine ⟨path, fun d' hd' cleared => ?_, binding_lost_row_keeps_closed (.head _) (by simp) disk,
    fun x log' h => ?_, _, d, hs, hd, only ((binding_settled_log hi hs).2.2 rfl), ?_⟩
  · obtain ⟨_, _, _, _, h⟩ := binding_broken_clears_only_by_settlement hi hx rfl hd' cleared
    exact only h
  · have valid := binding_settlement_requires_valid_records h
    exact absurd valid.attemptsUnique (by decide)
  · obtain ⟨pclean, pidle, _, _⟩ := servingControlPlane_policyBindingReady cp t0 exp0
    have hpol : d.policy = (servingControlPlane cp t0 exp0).policy := by rw [heq]; rfl
    exact ⟨hpol ▸ pclean, hpol ▸ pidle, clean, idle⟩

def bindingControlAudited : List Lean.Name := [
  ``policy_binding_recover_open_refused, ``binding_reopen, ``binding_reopen_always_possible,
  ``binding_settlement_requires_valid_records, ``binding_lost_row_keeps_closed,
  ``binding_enabled_steps, ``binding_broken_persists,
  ``binding_broken_clears_only_by_settlement, ``witness_binding_void_failed_cut_requires_settlement
]

end KanderFormal.Proofs.UnifiedWorkflow
