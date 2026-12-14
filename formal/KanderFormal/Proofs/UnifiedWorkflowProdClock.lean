import KanderFormal.Proofs.UnifiedWorkflowPrefixChecks
import KanderFormal.Proofs.UnifiedWorkflowRefinementOps

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement
open KanderFormal UnifiedWorkflow

def fromUnified (u : UnifiedState) (now : Nat) (exp : Nat → Nat) : ProdState where
  boardFiles := ⟨u.reviewPub, u.preDispatch, u.dynStray, u.roster, u.dynReopen,
    u.residual, u.reviewGateCleared, u.anchorEvidence, u.siblingEvidences, u.issueSys, none, [], fun _ _ => none⟩
  controlFiles := ⟨u.multiTakeover, exp, u.targetRewrite, u.control, none,
    if u.multiTakeover.coord.live then now + 90 else 0,
    if u.multiTakeover.target.live then now + 90 else 0,
    "project", (u.control.startupLease.br "project").phase == 2, {},
    syncOrders [] u.multiTakeover u.control u.startOrder, initialRetired, false⟩
  taskIndex := ⟨authoritativeTaskRows exp (projectTasks u.multiTakeover u.roster), false, 0⟩
  localJournals := ⟨u.startOrder, u.workerReq, 0, 0, 0, fun _ => .postProjects⟩
  env := ⟨now, true, 90⟩

theorem fromUnified_wf {cfg : UnifiedConfig} {u : UnifiedState} (inv : UnifiedInv cfg u)
    (now : Nat) (exp : Nat → Nat) : ProdWellFormed cfg (fromUnified u now exp) :=
  ⟨inv, fun _ => rfl, Nat.le_refl _⟩

/-- The well-formed index and the current claim agree at each live slot.
The index stores a deadline, so this invariant survives time changes without
rewriting SQLite. -/
theorem ProdWellFormed.clockAgreement {cfg : UnifiedConfig} {p : ProdState}
    (wf : ProdWellFormed cfg p) (indexed : p.taskIndex.rebuilding = false)
    {i : Nat} {m : MultiTakeoverModel.MemberSlot}
    (slot : p.controlFiles.multiTakeover.members[i]? = some m)
    (held : m.claim.held = true) (active : m.claim.st = 2) :
    ((readView p).taskList.bind (fun rows => rows[i]?)).map (fun row => row.lapsed) =
      some (!(observedClaim p m).live) := by
  have hi := (List.getElem?_eq_some_iff.mp slot).1
  simp only [projectTasks, List.getElem?_append_left hi, readView, indexed,
    wf.indexSynced indexed, authoritativeTaskRows, renderVisibleList, Bool.false_eq_true,
    ↓reduceIte, Option.bind_some, List.getElem?_map, slot]
  simp [authoritativeRowOfSlot, observedClaim, held, active]
  by_cases h : p.env.now < p.controlFiles.claimExpiresAt m.taskID
  · simp [h, Nat.not_le.mpr h]
  · simp [h, Nat.le_of_not_lt h]

/-- At a live first claim reached by real startup and claim steps, no clock
cut can expire the member one tick early. At the boundary, the generated
transition changes the live bit without writing a new card or index. -/
theorem reachable_expiry_boundary (cfg : UnifiedConfig) :
    let u := Prefix.running cfg true Prefix.boundMember
    let p := fromUnified u 100 (fun _ => 130)
    let v := lapseMember p 0 Prefix.boundMember
    let q := clockCut p v 30
    WorkflowProgress.Path (UnifiedStep (Prefix.config cfg)) (Prefix.seed cfg true) u ∧
    ProdWellFormed (Prefix.config cfg) p ∧
    ¬ ClockObservation (Prefix.config cfg) p 29 v ∧
    ProdStep (Prefix.config cfg) p q ∧ ProdWellFormed (Prefix.config cfg) q ∧
    (q.controlFiles.multiTakeover.members[0]?).map (fun m => m.claim.live) = some false ∧
    q.taskIndex = p.taskIndex ∧ q.controlFiles.claimExpiresAt = p.controlFiles.claimExpiresAt := by
  intro u p v q
  have path := Prefix.claim_path cfg true
  have wf := fromUnified_wf (unified_safety_invariants path (Prefix.seed_inv cfg true)).1
    100 (fun _ => 130)
  have advance : ProdStep (Prefix.config cfg) p q :=
    .tickClock 30 (.expire (.member (i := 0) (m := Prefix.boundMember)
      (c := {Prefix.boundMember.claim with live := false}) rfl (by rw [ServerClaim.step_expire]; rfl))
      (Nat.le_refl 130)
      (.stepMultiTakeover rfl (by intro h; cases h)
        (.expireMember (idx := 0) (m := Prefix.boundMember)
          (cl' := {Prefix.boundMember.claim with live := false}) rfl (by rw [ServerClaim.step_expire]; rfl))
        (.inl (by intro m hm; change m ∈ [_] at hm; simp at hm; subst m; intro h; cases h))
        ⟨servingControlPlane_ready cfg.control 0 (fun _ => 10), servingControlPlane_policyBindingReady cfg.control 0 (fun _ => 10)⟩ (.expire (i := 0) (m := Prefix.boundMember) rfl)))
  refine ⟨path, wf, ?_, advance, (prod_step_refines_unified wf advance).1, rfl, rfl, rfl⟩
  intro h
  have live : (project p).multiTakeover.members ≠ v.multiTakeover.members := by
    intro e
    have he := congrArg (List.map (fun m : MultiTakeoverModel.MemberSlot => m.claim.live)) e
    change [true] = [false] at he
    contradiction
  generalize hv : v = w at h
  cases h with
  | before | sealed | waitForProtection | recovering => exact live (congrArg (fun s => s.multiTakeover.members) hv.symm)
  | expire event due _ _ =>
    cases event with
    | member => exact absurd due (by change ¬ 130 ≤ 129; decide)
    | _ => exact live (congrArg (fun s => s.multiTakeover.members) hv.symm)

/-- The first active claim can lapse at the clock boundary, but neither
recovery nor an execution, observation or renewal request owns this step. -/
theorem passive_expiry_not_a_write (cfg : UnifiedConfig) :
    let u := Prefix.running cfg true Prefix.boundMember
    let p := fromUnified u 100 (fun _ => 130)
    let v := lapseMember p 0 Prefix.boundMember
    ¬entryAllows .loopBoardRecovery u v ∧ ¬entryAllows .postTaskObservation u v ∧
    ¬entryAllows .postTaskRenew u v ∧ ¬entryAllows .postTaskExecution u v := by
  intro u p v
  have diff : v.multiTakeover.members ≠ u.multiTakeover.members := by
    intro h
    have e := congrArg (List.map (fun m : MultiTakeoverModel.MemberSlot => m.claim.live)) h
    change [false] = [true] at e
    contradiction
  let old := Prefix.boundMember
  let expired := {old with claim := {old.claim with live := false}}
  have changed : old ≠ expired := fun h => diff (congrArg (fun a => [a]) h.symm)
  refine ⟨fun h => diff (congrArg (fun s => s.multiTakeover.members) h),
    fun h => diff (congrArg (fun s => s.multiTakeover.members) h), ?_, ?_⟩
  · intro renew
    have live := ((renew.2.2 0 old expired rfl rfl).resolve_left changed).2.2.2.1
    contradiction
  · rintro (release | ledger | txn)
    · have released := ((release.2.2 0 old expired rfl rfl).resolve_left changed).2.2.1
      change 2 = 3 at released
      contradiction
    · cases ledger.fence_frame
    · have h := ((txn.slot_frame (i := 0) (m := old) (n := expired) rfl rfl).resolve_left changed).2.2 rfl
      cases h.1

end KanderFormal.Proofs.UnifiedWorkflowRefinement
