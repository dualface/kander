import KanderFormal.Proofs.UnifiedWorkflowOrderBinding
import KanderFormal.Proofs.UnifiedWorkflowNegatives

/-! Reachable counterexamples to dropping the cross-subsystem checks. A
single-member service starts, both local protocols bind generation one, the
service takes over at generation two, and the old snapshots try to write.
The local steps are legal in isolation. -/
namespace KanderFormal.Proofs.UnifiedWorkflow.Prefix

open KanderFormal MultiTakeoverModel WorkflowProgress

private def two : Params := fun _ => 2

def config (cfg : UnifiedConfig) : UnifiedConfig :=
  { cfg with
    control := {cfg.control with ledgerParams := fun _ => 8}
    preRqP := fun _ => 8
    startOrderParams := two, wrClP := two, dynReopenDoneAnchor := fun _ => none
    targetRewriteTCB := {
      Anc := fun a b => a ≤ b
      anc_refl := Nat.le_refl
      anc_trans := Nat.le_trans
      mergeCommit := fun t r => some (max t r + 1)
      merge_anc_target := fun t r m hm => by simp at hm; omega
      merge_anc_source := fun t r m hm => by simp at hm; omega
      merge_strict_target := fun t r m hm => by simp at hm; omega
      replayVerified := fun _ _ => True } }

private def plan : ReviewBatchDispositions.Plan := ⟨false, 1, [false], [false]⟩
private def obligation : ReviewObligation.St :=
  { planned := true, bound := true, done := false, count := 1,
    has := fun i => decide (i = 0), req := fun _ _ => false, closed := fun _ => false,
    cur := fun _ _ => false, cycNeed := false, cycFrom := 0, dropRec := fun _ => false,
    dropFloor := fun _ => 0, droppedRoles := fun _ => false, recKind := 0,
    recRoles := fun _ => false, recFloor := 0, recReleased := false }
private def window : ReviewBatchClosure.SealWindow :=
  ⟨1, 1, [1], fun _ => false, fun _ => obligation, [], [⟨1, true, false⟩], true⟩
private def roster : PlanRoster := ⟨1, window, plan, ⟨true, 1, 1, false, 0⟩, []⟩
private def rows : List ReviewedDelivery.SourceRow :=
  [⟨⟨1, 1, 1⟩, .inr (JointReviewProgress.snapshotFromRecord ⟨1, "exec", 1, 1, "head"⟩ [])⟩]
private def pending : PreExistingDispatchProgress.PreExistingJointState :=
  .preRework plan [] [] ⟨plan, ⟨fun _ => [], fun _ => 2⟩, [], "head", 1, 1, "head", []⟩
    (fun _ => none) (fun _ _ => ⟨6, 1, 1, true, true, true, true, true, true, false, false⟩)
    [] window (fun _ => "cycle") ⟨fun _ => "exec", fun _ => none, fun _ => "exec",
      fun _ => 1, fun _ => (initSlot 1 .deliver).dispatch, fun _ => ⟨true, "cycle", true⟩⟩
    rows [] (fun _ => 2) (fun _ => 1) (fun _ => true)
    (fun _ => [⟨⟨1, 1, 1, true, 2⟩, 10, true, false, true⟩])

private def residual (clear : Bool) : ResidualProgress.UnifiedState :=
  let review : JointReviewProgress.JointState :=
    if clear then .deliveryReady plan [] plan.state window (fun _ => "cycle") (fun _ => none) rows []
    else .schedule plan [] [] window (fun _ => "cycle") (fun _ => none) rows
  ⟨.jointReview review,
    [⟨"t1", "g1", .deliver, true, [], true, false, 0, 0, none, false, false, none, none⟩],
    ⟨some "activation", 1, fun _ => some .review, fun _ => none, ["t1"]⟩⟩

private def mt0 := initialState ⟨2, 2, 2, 4, 2, 2, 2⟩ [.deliver] 1
private def pub := ReviewPublicationProgress.initialPub (fun _ => ⟨2, first, 1, 1⟩)
private def rewrite := TargetRewriteProgress.initialWorld 3 0 1
private def foreign : DynamicRosterReopen.ReopenedBoard := .admitting [.active 2 .deliver .backlog]

def seed (cfg : UnifiedConfig) (clear : Bool) : UnifiedState where
  multiTakeover := mt0
  reviewPub := pub
  preDispatch := some pending
  dynStray := none
  roster := some roster
  dynReopen := some foreign
  targetRewrite := some rewrite
  residual := residual clear
  startOrder := StartOrderWorkerProgress.initJoint
  workerReq := WorkerRequestProgress.initJoint
  control := initialControlPlane cfg.control 0 (fun _ => 10)
  reviewGateCleared := false
  anchorEvidence := ⟨1, 1, true, 1, true, none⟩
  siblingEvidences := []
  issueSys := none

private theorem residual_inv (clear : Bool) : ResidualProgress.ConsistentState (residual clear) := by
  cases clear <;> refine ⟨rfl, by decide, trivial, ?_, ?_, ?_, ?_, ?_, ?_⟩
  all_goals
    first
    | intro i sl h; cases i <;> simp [residual] at h; subst sl
    | intro sl h; simp [residual] at h; subst sl
  all_goals simp [residual, ResidualLedgerModel.cardOrInit, ResidualLedgerModel.initCard,
    ResidualLedgerModel.uint64Limit, ResidualProgress.memberColOfCore, JointReviewProgress.goals,
    ReviewedDelivery.SourceRow.goal, rows, ResidualProgress.wrapExecConsistent]

theorem seed_inv (cfg : UnifiedConfig) (clear : Bool) : UnifiedInv (config cfg) (seed cfg clear) where
  multiInv := MultiTakeoverProgress.initialState_inv _ _ _
  reviewPubInv := initialPub_inv _
  preDispatchGoals := by intro p h; cases h; rfl
  dynStrayInv := by intro d h; cases h
  dynReopenInv := by intro r _ i rec h; cases h
  targetRewriteInv := by intro w h; cases h; exact TargetRewriteProgress.initialWorld_inv _ _ _ _ _
  reviewSealedRequiresCleared := by intro h; cases h
  reviewClearedValid := by intro h; cases h
  residualCons := residual_inv clear
  idsSyncResidual := rfl
  goalsSyncResidual := rfl
  linkedInv := fun _ => StartOrderWorkerProgress.init_joint_inv _
  startOrderInv := StartOrderWorkerProgress.init_joint_inv _
  finiteRequests := .empty (fun _ => rfl)
  requestsValid := fun _ => .nil _
  workerReqInv := WorkerRequestProgress.init_joint_inv _ _ _ _
  controlInv := initialControlPlane_inv _ _ _
  issueValid := by intro sys h; cases h

private def serving (cfg : UnifiedConfig) (clear : Bool) : UnifiedState :=
  { seed cfg clear with control := servingControlPlane cfg.control 0 (fun _ => 10) }

private theorem boot (cfg : UnifiedConfig) (clear : Bool) :
    Path (UnifiedStep (config cfg)) (seed cfg clear) (serving cfg clear) :=
  .cons (.stepControl (.startupLoad (.finishOpenLoad rfl rfl rfl rfl (by intro id h; cases h))))
    (.cons (.stepControl (.startupLoad (.publishServerReady rfl rfl rfl rfl (by intro id h; cases h))))
      (.nil _))

private theorem on (cfg : UnifiedConfig) (clear : Bool) : WritesReady (serving cfg clear).control :=
  ⟨servingControlPlane_ready _ _ _, servingControlPlane_policyBindingReady _ _ _⟩

private def atMember (m : MemberSlot) : MultiState := { mt0 with members := [m] }
private def localClaim (cfg : UnifiedConfig) (clear : Bool) (m : MemberSlot) :=
  { serving cfg clear with multiTakeover := atMember m
                           workerReq := { WorkerRequestProgress.initJoint with claim := first } }

private def todo := todoAt 1
def plain (cfg : UnifiedConfig) (clear : Bool) := localClaim cfg clear claimed

private theorem pending_path (cfg : UnifiedConfig) (clear : Bool) :
    Path (UnifiedStep (config cfg)) (seed cfg clear) (localClaim cfg clear todo) := by
  have worker : UnifiedStep (config cfg) (serving cfg clear) (localClaim cfg clear (initSlot 1 .deliver)) :=
    .stepWorkerRequest (wr' := (plain cfg clear).workerReq)
      (.claimTask rfl (by rw [ServerClaim.step_claim]; rfl))
      (.localStep (.current ⟨initSlot 1 .deliver, List.mem_cons_self, rfl, rfl, rfl⟩) (.inr rfl)) (on cfg clear)
  have move : UnifiedStep (config cfg) (localClaim cfg clear (initSlot 1 .deliver)) (localClaim cfg clear todo) := by
    refine .stepMultiTakeover rfl (by intro h; cases h)
      (.advanceToTodo (idx := 0) (m := initSlot 1 .deliver) (c' := todo.card) rfl rfl rfl)
      (.inl ?_) (on cfg clear) (.no_orders (.init (fun _ => rfl)))
    intro m mem done; obtain rfl := List.mem_singleton.mp mem; cases done
  exact (boot cfg clear).append (.cons worker (.cons move (.nil _)))

theorem plain_path (cfg : UnifiedConfig) (clear : Bool) :
    Path (UnifiedStep (config cfg)) (seed cfg clear) (plain cfg clear) := by
  have e : UnifiedStep (config cfg) (localClaim cfg clear todo) (plain cfg clear) := by
    refine .stepMultiTakeover rfl (by intro h; cases h)
      (.claimMember false (idx := 0) (m := todo) (cl' := first) (c' := claimed.card) rfl rfl rfl
        (by rw [ServerClaim.step_claim]; rfl)) (.inl ?_) (on cfg clear) (.no_orders (.init (fun _ => rfl)))
    intro m mem done; obtain rfl := List.mem_singleton.mp mem; cases done
  exact (pending_path cfg clear).append (.cons e (.nil _))

def running (cfg : UnifiedConfig) (clear : Bool) (m : MemberSlot) :=
  { boundAt (localClaim cfg clear todo) 0 1 with multiTakeover := atMember m }

theorem claim_path (cfg : UnifiedConfig) (clear : Bool) :
    Path (UnifiedStep (config cfg)) (seed cfg clear) (running cfg clear boundMember) :=
  (pending_path cfg clear).append (bind_at (config cfg) (localClaim cfg clear todo) 0 1
    (by change 1 ≤ 2; decide) rfl rfl (by change 1 ≤ 2; decide) rfl rfl rfl (on cfg clear))

private def lapsed : MemberSlot := { boundMember with claim := ⟨true, 2, 1, false⟩ }
private def successor : MemberSlot := { lapsed with claim := ⟨true, 2, 2, true⟩ }

private def confirm : ExecutionRequest := ⟨0, 1, 1, 1, .confirm 1 true false⟩
private def launched (cfg : UnifiedConfig) (clear : Bool) := { running cfg clear boundMember with
  startOrder := { order with receipt := .launching, commandSent := true, agentStartedCount := 1 } }

private def confirmResult (cfg : UnifiedConfig) (clear : Bool) :=
  let u := launched cfg clear
  executeTask (config cfg).control.ledgerParams two cfg.startOrderAuth u.multiTakeover
    (taskOrder u.control u.startOrder 1) u.control confirm

set_option maxRecDepth 8000
set_option maxHeartbeats 2000000

private def confirmed (cfg : UnifiedConfig) (clear : Bool) :=
  (confirmResult cfg clear).get (by rfl)

private def settled (cfg : UnifiedConfig) (clear : Bool) (m : MemberSlot) :=
  { ExecutionCommit.apply (r := confirm) (launched cfg clear) (confirmed cfg clear) with multiTakeover := atMember m }

theorem takeover_path (cfg : UnifiedConfig) (clear : Bool) :
    Path (UnifiedStep (config cfg)) (seed cfg clear) (settled cfg clear successor) := by
  let u := running cfg clear boundMember
  let a := { u with startOrder := { order with receipt := .launching } }
  let b := { a with startOrder := { a.startOrder with commandSent := true } }
  have current : OrderClaim (atMember boundMember) 1 first :=
    .current ⟨boundMember, List.mem_cons_self, rfl, rfl, rfl⟩
  have x : UnifiedStep (config cfg) u a :=
    .stepStartOrder (.childSaveLaunchingReceipt rfl rfl rfl ⟨rfl, by change (1 : Nat) ≠ 0; decide⟩)
      current (.inr ⟨rfl,rfl,rfl⟩) (on cfg clear)
  have y : UnifiedStep (config cfg) a b :=
    .stepStartOrder (.childSaveSent rfl rfl rfl rfl) current (.inr ⟨rfl,rfl,rfl⟩) (on cfg clear)
  have z : UnifiedStep (config cfg) b (launched cfg clear) :=
    .stepStartOrder (.childStartAgentProcess rfl rfl rfl ⟨rfl, by change (1 : Nat) ≠ 0; decide⟩ rfl rfl)
      current (.inr ⟨rfl,rfl,rfl⟩) (on cfg clear)
  have done : UnifiedStep (config cfg) (launched cfg clear) (settled cfg clear boundMember) :=
    .executeTaskWrite (cfg := config cfg) (u := launched cfg clear) confirm (confirmed cfg clear) rfl rfl (by exact on cfg clear)
  have none : NoBindings (settled cfg clear boundMember).control (settled cfg clear boundMember).startOrder := by
    intro id active
    by_cases h : id = 1
    · subst id; cases active.1
    · have eq : taskOrder (settled cfg clear boundMember).control (settled cfg clear boundMember).startOrder id =
          StartOrderWorkerProgress.initJoint := by
        unfold taskOrder
        rw [ite_eq_right (show id ≠ (settled cfg clear boundMember).control.orderTask from h)]
        change (putOrder (running cfg clear boundMember).control 1 _).otherOrders id = _
        simp [putOrder, h, running, boundAt]; rfl
      rw [eq] at active; cases active.1
  have advance : ∀ a b, MultiTakeoverStep (atMember a) (atMember b) → b.card.col ≠ 4 →
      UnifiedStep (config cfg) (settled cfg clear a) (settled cfg clear b) := by
    intro m n edge nd
    refine .stepMultiTakeover rfl (by intro h; cases h) edge (.inl ?_) (on cfg clear) (.no_orders none)
    intro a mem hd; obtain rfl := List.mem_singleton.mp mem; exact (nd hd).elim
  have expired : MultiTakeoverStep (atMember boundMember) (atMember lapsed) :=
    .expireMember (idx := 0) (m := boundMember) (cl' := lapsed.claim) rfl
      (by rw [ServerClaim.step_expire]; rfl)
  have taken : MultiTakeoverStep (atMember lapsed) (atMember successor) :=
    .takeoverMember (idx := 0) (m := lapsed) (cl' := successor.claim) 1 0 0 false rfl
      (by rw [ServerClaim.step_takeover]; rfl)
  exact (claim_path cfg clear).append (.cons x (.cons y (.cons z (.cons done
    (.cons (advance _ _ expired (by decide)) (.cons (advance _ _ taken (by decide)) (.nil _)))))))

private theorem stale : ¬ ShellClaim (atMember successor) first := by
  intro h
  cases h with
  | terminal done => obtain ⟨gs, hg⟩ := done; cases hg
  | current bound =>
    obtain ⟨m, mem, _, _, same⟩ := bound
    obtain rfl := List.mem_singleton.mp mem
    cases same

/-- The exact local receipt and lease transitions are executable while the
first lease is current, then refused after the second claim. -/
theorem old_lease_blocks_both_clients (cfg : UnifiedConfig) :
    let live := running cfg false boundMember
    let old := settled cfg false successor
    let launch := { order with receipt := .launching }
    let lost := { live.workerReq with claim := ⟨true, 2, 1, false⟩ }
    Path (UnifiedStep (config cfg)) (seed cfg false) live ∧
    UnifiedStep (config cfg) live { live with startOrder := launch } ∧
    UnifiedStep (config cfg) live { live with workerReq := lost } ∧
    Path (UnifiedStep (config cfg)) (seed cfg false) old ∧ WritesReady old.control ∧
    (∀ v, UnifiedStep (config cfg) old v → v.startOrder = old.startOrder ∧ v.workerReq = old.workerReq) ∧
    ¬UnifiedStep (config cfg) old { old with startOrder := launch } ∧
    ¬UnifiedStep (config cfg) old { old with workerReq := lost } := by
  have ok : ShellClaim (atMember boundMember) first := .current ⟨boundMember, List.mem_cons_self, rfl, rfl, rfl⟩
  have matching : OrderClaim (atMember boundMember) 1 first :=
    .current ⟨boundMember, List.mem_cons_self, rfl, rfl, rfl⟩
  have wrong : ¬ OrderClaim (atMember successor) 1 first := by
    rintro (done | ⟨m, mem, _, _, eq⟩ | ⟨m, mem, _, _, eq⟩)
    · exact stale (.terminal done)
    · obtain rfl := List.mem_singleton.mp mem; cases eq
    · obtain rfl := List.mem_singleton.mp mem; cases eq
  have receipt : StartOrderWorkerProgress.JointStep two cfg.startOrderAuth order
      { order with receipt := .launching } :=
    .childSaveLaunchingReceipt rfl rfl rfl ⟨rfl, by decide⟩
  have lease : WorkerRequestProgress.JointStep two cfg.wrRqP cfg.wrWdP cfg.wrWrP
      (running cfg false boundMember).workerReq
      { (running cfg false boundMember).workerReq with claim := ⟨true, 2, 1, false⟩ } :=
    .leaseExpire (cl' := ⟨true, 2, 1, false⟩) (by rw [ServerClaim.step_expire]; rfl)
  refine ⟨claim_path cfg false, .stepStartOrder receipt matching (.inr ⟨rfl, rfl, rfl⟩) (on cfg false),
    .stepWorkerRequest lease (.localStep ok (.inr rfl)) (on cfg false), takeover_path cfg false, on cfg false,
    fun v h => ⟨stale_start_order_refused h wrong, stale_worker_request_refused h stale (.inl rfl)⟩, ?_, ?_⟩
  · intro h
    cases congrArg (fun s => s.ord.st) (stale_start_order_refused h wrong)
  · intro h
    cases congrArg (fun s => s.claim.live) (stale_worker_request_refused h stale (.inl rfl))

private def blocked : Bool :=
  match pending with
  | .preRework _ _ _ batch _ _ _ _ _ execs _ _ _ gen group props =>
    PreExistingDispatchProgress.bareMoveBlocked (fun _ => 8) (group 1) (execs.dispatch 1)
      (props 1) (gen 1) (batch.board.revision 1)
  | _ => false

theorem pending_proposal_blocks_review (cfg : UnifiedConfig) :
    let u := running cfg true boundMember
    Path (UnifiedStep (config cfg)) (seed cfg true) u ∧ WritesReady u.control ∧
    PreDispatchBound u.multiTakeover pending ∧ blocked = true ∧
    ReviewFlowClearedCore u.residual.core ∧ u.reviewGateCleared = false ∧
    ¬UnifiedStep (config cfg) u { u with reviewGateCleared := true } := by
  refine ⟨claim_path cfg true, on cfg true, ⟨rfl, ?_⟩, by decide, trivial, rfl, ?_⟩
  · intro m hm
    change m ∈ [boundMember] at hm
    obtain rfl := List.mem_singleton.mp hm
    exact ⟨rfl, rfl, rfl, rfl, rfl⟩
  · intro h
    cases pending_dispatch_blocks_clear (by exact fun x => x) h

/-- The same pending proposal, once aligned to the live card, cannot be
cleaned using the previous generation after takeover. -/
theorem takeover_freezes_pending_projection (cfg : UnifiedConfig) :
    let u := settled cfg true successor
    Path (UnifiedStep (config cfg)) (seed cfg true) u ∧ UnifiedInv (config cfg) u ∧
    WritesReady u.control ∧
    (∀ v, UnifiedStep (config cfg) u v → v.preDispatch = u.preDispatch) := by
  have path := takeover_path cfg true
  refine ⟨path, (unified_safety_invariants path (seed_inv cfg true)).1, on cfg true, ?_⟩
  intro v step
  cases step with
  | stepPreExisting eq _ bound _ =>
    cases eq
    have bad := (bound.2 successor (List.mem_singleton_self _)).2.1
    cases bad
  | stepDetach _ _ _ _ _ _ _ idle => exact False.elim idle
  | _ => rfl

/-- The same report write is blocked before startup and after the board
import starts, and succeeds between these two cuts. -/
theorem startup_and_import_fence (cfg : UnifiedConfig) :
    let a := seed cfg false
    let b := serving cfg false
    let write := fun u : UnifiedState => { u with anchorEvidence := { u.anchorEvidence with report := some "ready" } }
    ¬ UnifiedStep (config cfg) a (write a) ∧
    Path (UnifiedStep (config cfg)) a b ∧ UnifiedStep (config cfg) b (write b) ∧
    ∃ d, Path (UnifiedStep (config cfg)) a d ∧ d.control.importLeasePause = true ∧
      ¬ UnifiedStep (config cfg) d (write d) := by
  let v := serving cfg false
  let d := { v with control := { v.control with
    importLeasePause := true
    importPub := ImportPublicationRecovery.preparedFS cfg.control.importTargetDigest cfg.control.importSourceDigest } }
  have pause : UnifiedStep (config cfg) v d := .stepControl (.beginImport (on cfg false).1 false false rfl)
  refine ⟨?_, boot cfg false, .attachAnchorReport _ rfl (on cfg false),
    d, (boot cfg false).append (.cons pause (.nil _)), rfl, ?_⟩
  · intro h
    cases congrArg (fun x => x.anchorEvidence.report) (offline_preserves_business_state h (.inl rfl))
  · intro h
    cases congrArg (fun x => x.anchorEvidence.report) (offline_preserves_business_state h (.inr rfl))

private def material : ReviewPublicationProgress.PreparedMaterial := ⟨1, 1, 99, [⟨1, 2, 1⟩]⟩
private def prepared := { pub with status := 1, material := some material }

private theorem prepare : ReviewPublicationProgress.PubStep pub prepared := by
  refine .startInline pub material ⟨by decide, by decide, ?_⟩ (by decide) ?_ ?_
  · intro m h; obtain rfl := List.mem_singleton.mp h; exact ⟨by decide, by decide⟩
  · intro m h; obtain rfl := List.mem_singleton.mp h; exact ⟨rfl, rfl, by decide⟩
  · intro id; rw [ReviewPublication.step_prepare]; rfl

private theorem roster_locked (cfg : UnifiedConfig) {r r' : PlanRoster} {p : ReviewPublicationProgress.MultiPubState}
    (active : ActivePlan (settled cfg false successor) r)
    (update : RosterStep (atMember successor) r pub r' p) : False := by
  rcases active.1 with eq | ⟨eq, _⟩
  · cases eq
    cases update with
    | add n req live fresh =>
      have same : req.newMemberID = 1 := List.mem_singleton.mp live
      exact fresh (List.mem_singleton.mpr same)
    | remove _ _ m _ _ member _ _ _ _ free _ _ =>
      obtain rfl := List.mem_singleton.mp member
      cases free.1
  · cases eq

theorem conflicting_member_blocks_publication (cfg : UnifiedConfig) :
    let live := running cfg false boundMember
    let old := settled cfg false successor
    Path (UnifiedStep (config cfg)) (seed cfg false) live ∧
    UnifiedStep (config cfg) live { live with reviewPub := prepared } ∧
    Path (UnifiedStep (config cfg)) (seed cfg false) old ∧ WritesReady old.control ∧
    ReviewPublicationProgress.PubStep old.reviewPub prepared ∧
    ¬UnifiedStep (config cfg) old { old with reviewPub := prepared } := by
  refine ⟨claim_path cfg false, .stepReviewPub prepare ?_ (on cfg false),
    takeover_path cfg false, on cfg false, prepare, ?_⟩
  · intro mat heq m hm
    cases heq
    obtain rfl := List.mem_singleton.mp hm
    exact ⟨boundMember, by exact List.mem_singleton_self _, rfl, rfl, rfl, rfl⟩
  · intro h
    have denied : ¬PublicationBound (atMember successor) prepared := by
      intro bound
      obtain ⟨m, hm, _, _, _, claim⟩ := bound material rfl ⟨1, 2, 1⟩ (List.mem_singleton_self _)
      obtain rfl := List.mem_singleton.mp hm
      cases claim
    have noChange : ∀ v, UnifiedStep (config cfg) (settled cfg false successor) v →
        v.reviewPub = prepared → False := by
      intro v step hp
      cases step with
      | stepReviewPub _ bound _ => exact denied (hp ▸ bound)
      | stepRoster active _ update _ _ => exact roster_locked cfg active update
      | _ => cases congrArg ReviewPublicationProgress.MultiPubState.status hp
    exact noChange _ h rfl

private def advanced : TargetRewriteProgress.World Nat :=
  { rewrite with targetHead := 1, foreignCommits := [1, 0], rewritesLeft := 0 }

/-- An external advance is legal in the rewrite machine, but does not
change the group head by itself. -/
theorem rewrite_head_mismatch (cfg : UnifiedConfig) :
    let u := settled cfg false successor
    Path (UnifiedStep (config cfg)) (seed cfg false) u ∧
    WritesReady u.control ∧ u.targetRewrite = some rewrite ∧ TargetBound u.multiTakeover rewrite ∧
    TargetRewriteProgress.JointStep (config cfg).targetRewriteTCB (config cfg).targetRewriteBounds
      false rewrite advanced ∧ ¬UnifiedStep (config cfg) u { u with targetRewrite := some advanced } := by
  refine ⟨takeover_path cfg false, on cfg false, rfl, ⟨rfl, rfl⟩,
    .externalAdvance 1 (by decide) (Nat.zero_le _) ?_, ?_⟩
  · intro mode h; cases h.2.1
  · intro h
    have shifted : some advanced ≠ some rewrite := by
      intro heq; cases congrArg TargetRewriteProgress.World.targetHead (Option.some.inj heq)
    cases (stale_target_snapshot_refused h shifted (w := advanced) rfl).1

private def nextForeign : DynamicRosterReopen.ReopenedBoard := .admitting [.active 2 .deliver .todo]

theorem foreign_reopen (cfg : UnifiedConfig) :
    let u := settled cfg false successor
    Path (UnifiedStep (config cfg)) (seed cfg false) u ∧ WritesReady u.control ∧
    u.dynReopen = some foreign ∧ DynamicRosterReopen.ReopenedStep foreign nextForeign ∧
    ¬UnifiedStep (config cfg) u { u with dynReopen := some nextForeign } := by
  refine ⟨takeover_path cfg false, on cfg false, rfl,
    .admitRow (.first (.advanceActive 2 .deliver (by decide))), ?_⟩
  intro h
  have changed : some nextForeign ≠ some foreign := by intro eq; cases eq
  have incompatible := foreign_roster_refused h changed (board := nextForeign) rfl
  cases incompatible

private def foreignPlan : PlanRoster :=
  { roster with window := DynamicRosterProgress.addMemberWindow window 2 1 }
private def detachedPlan : PlanRoster :=
  { roster with
    window := DynamicRosterProgress.removePeerWindow window 1
    detached := [detachedWrite successor successor.card] }

/-- A request with all positive client bits could pass the plan kernel on
its own. It cannot attach an outsider, re-add task one, or detach the
already running holder. The plan and review are open throughout. -/
theorem live_roster_refusals (cfg : UnifiedConfig) :
    let u := settled cfg false successor
    Path (UnifiedStep (config cfg)) (seed cfg false) u ∧ WritesReady u.control ∧
    ActivePlan u roster ∧ u.reviewGateCleared = false ∧
    step ReviewPlan.M (fun _ => plan.closed.length) plan.state
      ⟨"addMembers", List.replicate 8 (boolV true)⟩ = some plan.state ∧
    (∀ v, UnifiedStep (config cfg) u v → v.roster = u.roster) ∧
    ¬UnifiedStep (config cfg) u { u with
      roster := some foreignPlan, residual := installWindow u.residual foreignPlan.window } ∧
    ¬UnifiedStep (config cfg) u { u with
      roster := some detachedPlan, residual := installWindow u.residual detachedPlan.window } := by
  have locked : ∀ v, UnifiedStep (config cfg) (settled cfg false successor) v → v.roster = some roster := by
    intro v h
    cases h with
    | stepRoster active _ update _ _ => exact (roster_locked cfg active update).elim
    | stepDetach _ active _ update => exact (roster_locked cfg active update).elim
    | stepDetached _ current op =>
      cases current
      cases op with
      | move _ _ _ get | claim _ _ _ _ get => simp [roster] at get
    | _ => rfl
  refine ⟨takeover_path cfg false, on cfg false, ⟨.inl rfl, rfl, rfl⟩, rfl, rfl, locked, ?_, ?_⟩
  · intro h
    have eq : foreignPlan = roster := Option.some.inj (locked _ h)
    cases congrArg (fun r => r.window.revision) eq
  · intro h
    have eq : detachedPlan = roster := Option.some.inj (locked _ h)
    cases congrArg PlanRoster.detached eq

theorem cell_requires_owner {cfg : UnifiedConfig} {u v : UnifiedState}
    (h : UnifiedStep cfg u v) : ProtocolBound u v.control := by
  cases h with
  | stepControl _ scope => exact scope
  | _ => intro k diff; exact (diff rfl).elim

theorem no_unowned_block (cfg : UnifiedConfig) (q : GroupObservation) (next : Mirrors) :
    let u := serving cfg true
    Path (UnifiedStep (config cfg)) (seed cfg true) u ∧
    ¬ CheckedReconcile cfg.control.checkpointParams u.multiTakeover u.roster u.control q next := by
  refine ⟨boot cfg true, ?_⟩
  intro h
  have lease := h.lease
  rw [ServerGroupLease.step_require] at lease
  simp [ServerGroupLease.Holder, serving, seed, mt0, initialState] at lease

end KanderFormal.Proofs.UnifiedWorkflow.Prefix

namespace KanderFormal.Proofs.UnifiedWorkflow

def prefixAudited : List Lean.Name := [
  ``Prefix.cell_requires_owner, ``Prefix.no_unowned_block,
  ``Prefix.seed_inv, ``Prefix.plain_path, ``Prefix.claim_path, ``Prefix.takeover_path, ``Prefix.old_lease_blocks_both_clients,
  ``Prefix.pending_proposal_blocks_review, ``Prefix.conflicting_member_blocks_publication,
  ``Prefix.takeover_freezes_pending_projection, ``Prefix.startup_and_import_fence,
  ``Prefix.rewrite_head_mismatch, ``Prefix.foreign_reopen, ``Prefix.live_roster_refusals
]

end KanderFormal.Proofs.UnifiedWorkflow
