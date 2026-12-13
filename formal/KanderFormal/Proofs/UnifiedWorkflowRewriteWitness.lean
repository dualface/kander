import KanderFormal.Proofs.UnifiedWorkflow
import KanderFormal.Proofs.UnifiedWorkflowPrefixChecks

/-! The single-card target rewriter and the authoritative group perform one
reservation and one push, including the durable server and Git projections.
Two independent service writes demonstrate rejection of stale clients. -/
namespace KanderFormal.Proofs.UnifiedWorkflow.Rewrite

open KanderFormal MultiTakeoverProgress MultiTakeoverModel WorkflowProgress TargetRewriteProgress

set_option maxRecDepth 4096
set_option maxHeartbeats 1500000

private def cfg := Prefix.config witnessUnifiedConfig
private def root := initialState MultiTakeoverProgress.witnessBounds [.deliver] 1
private def world := initialWorld 1 0 1
private def seed := { Prefix.seed witnessUnifiedConfig true with
  multiTakeover := root
  targetRewrite := some world
  preDispatch := none
  dynReopen := none
  roster := none }
private def serving := { seed with control := servingControlPlane cfg.control 0 (fun _ => 10) }
private def opened := { serving with reviewGateCleared := true }
private def reviewed := { root with members := [reviewSlot 1 .deliver] }
private def authority := { reviewed with review := .reviewed, coord := ⟨1,1,true⟩ }
private def start := { opened with multiTakeover := authority }

private theorem inv : UnifiedInv cfg seed := by
  have old := Prefix.seed_inv witnessUnifiedConfig true
  exact { old with
    multiInv := initialState_inv _ _ _
    preDispatchGoals := by intro p h; cases h
    dynReopenInv := by intro p h; cases h
    targetRewriteInv := by intro w h; cases h; exact initialWorld_inv _ _ _ _ _
    reviewSealedRequiresCleared := by intro h; cases h
    issueValid := by intro _ h; cases h }

private theorem ready : WritesReady serving.control :=
  ⟨servingControlPlane_ready _ _ _, servingControlPlane_policyBindingReady _ _ _⟩

private theorem live : ∀ m ∈ reviewed.members, MemberReadyForIntegration reviewed.bounds m := by
  intro m h
  obtain rfl := List.mem_singleton.mp h
  refine .inr ⟨rfl, rfl, rfl, rfl, ?_, ?_, by decide⟩
  · rw [ServerClaim.step_standing]; exact fun h => by cases h
  · rw [ServerDelivery.step_guard]; exact fun h => by cases h

private theorem reach : Path (UnifiedStep cfg) seed start := by
  have boot : Path (UnifiedStep cfg) seed serving :=
    .cons (.stepControl (.startupLoad (.finishOpenLoad rfl rfl rfl rfl (by intro id h; cases h))))
      (.cons (.stepControl (.startupLoad (.publishServerReady rfl rfl rfl rfl (by intro id h; cases h))))
        (.nil _))
  have gate : UnifiedStep cfg serving opened := .clearReviewGate rfl trivial trivial ready
  have cardsPath : Path MultiTakeoverStep root reviewed :=
    prepare_review_slot (idx := 0) (tid := 1) (g := .deliver) rfl (by decide) (by decide)
  have reviewStep : MultiTakeoverStep reviewed { reviewed with review := .reviewed } :=
    .sealReview rfl (by decide) live
  have claim : MultiTakeoverStep { reviewed with review := .reviewed } authority :=
    coord_claim_step (by decide) (fun h => by cases h.1) (by decide)
  have path := before_commits (initialState_inv _ _ _) (cardsPath.append (.cons reviewStep (.cons claim (.nil _))))
    (fun _ => rfl)
  exact boot.append (.cons gate (lift_before_finish_path rfl rfl (.init (fun _ => rfl)) path ready))

private def ff : ContainmentMode Nat := .fastForward 0
private def prepared : World Nat := { world with
  client := { world.client with att := 1, attempts := 1 }
  attemptMode := some ff
  attemptKey := 1
  predecessorSettled := false
  attemptTrace := initAttemptTrace ff }
private def localClient := { start with targetRewrite := some prepared }
private def lease : ServerIntegration.It := ⟨1,1,1,true,1,3,false,1,false⟩
private def reserved : MultiState := { authority with
  target := lease
  reservedMembers := rosterMemberMap authority.members }
private def claimed : World Nat := { prepared with
  srv := lease
  srvMode := some ff
  srvClaimReceipt := some (1,1,1) }
private def bound := { localClient with multiTakeover := reserved, targetRewrite := some claimed }

private theorem prepare : UnifiedStep cfg start localClient := by
  refine .stepTargetRewrite true (w := world) rfl ?_ ⟨rfl,rfl⟩ ⟨rfl,rfl⟩ ready
  exact @JointStep.commitPreparedAttempt _ cfg.targetRewriteTCB cfg.targetRewriteBounds world prepared.client ff false rfl
    ⟨Nat.zero_le _, by exact Nat.not_succ_le_zero _⟩ rfl ⟨by decide,rfl⟩
    (by rw [IntegrationClient.step_prepare]; rfl)

private theorem reserve : MultiTakeoverStep authority reserved :=
  target_reserve_direct_step false rfl (by unfold fits; decide) (by decide) live rfl rfl
    (by decide) (fun h => by cases h.1) (by decide) (by decide)

private theorem clientClaim : JointStep cfg.targetRewriteTCB cfg.targetRewriteBounds true prepared claimed :=
  .serverCommitClaim ⟨rfl,rfl⟩ (by intro _ _ _ h; cases h)
    (by rw [ServerIntegration.step_claim]; rfl)

private theorem coupled : UnifiedStep cfg localClient bound :=
  .stepTargetCommit true clientClaim
    ⟨rfl, ⟨rfl,rfl⟩, ⟨rfl,rfl⟩, reserve, .inl (by decide), fun _ => rfl, rfl,
      .inl (fun m hm hd => ⟨m,hm,rfl,hd⟩), rfl⟩ ready

theorem stale_server_snapshot_refused :
    let stale := { localClient with multiTakeover := reserved }
    UnifiedInv cfg seed ∧ Path (UnifiedStep cfg) seed stale ∧ WritesReady stale.control ∧
    JointStep cfg.targetRewriteTCB cfg.targetRewriteBounds true prepared claimed ∧
    stale.targetRewrite = some prepared ∧ stale.multiTakeover.target = claimed.srv ∧
    (∀ v, UnifiedStep cfg stale v → v.targetRewrite = stale.targetRewrite) := by
  have old : Path (UnifiedStep cfg) seed localClient := reach.append (.cons prepare (.nil _))
  refine ⟨inv, old.append (.cons (.stepMultiTakeover rfl (fun _ => rfl) reserve
    (.inl fun m hm hd => ⟨m,hm,rfl,hd⟩) ready (.same_members rfl)) (.nil _)), ready, clientClaim, rfl, rfl, ?_⟩
  intro v step
  apply Classical.byContradiction
  intro changed
  obtain ⟨w, eq, _, srv⟩ := stale_target_input_refused step changed
  cases eq
  cases srv

private def saved : World Nat := { claimed with
  client := { claimed.client with att := 2 }
  attemptGen := 1
  attemptRev := 1 }
private def credential := { saved with credOk := true }
private def staged : World Nat := { credential with pushingSlot := ⟨1,0,0,1⟩ }
private def pushing : World Nat := { staged with
  client := { staged.client with att := 3 }
  pushingSlot := ⟨2,0,0,1⟩
  srv := { lease with ph := 2, rev := 2, ob := true }
  attemptRev := 2 }
private def approved := { pushing with prePushApproved := true }
private def pushed : World Nat := { approved with
  targetHead := 1
  clientCasExecuted := true
  attemptTrace := approved.attemptTrace ++ [.applyNew] }
private def attempt : InFlightAttempt := ⟨1,1,0,1,[(1,1)],false⟩
private def pending := { reserved with target := pushing.srv, inFlightPushes := [attempt] }
private def landed := { pending with
  inFlightPushes := settleAttemptAt pending.inFlightPushes 0
  remote := applyRemoteCAS pending.remote 0 1 1 [(1,1)] }
private def clientState (w : World Nat) (mt : MultiState) :=
  { bound with targetRewrite := some w, multiTakeover := mt }

private theorem preparePush : Path (UnifiedStep cfg) bound (clientState approved pending) := by
  have save : JointStep cfg.targetRewriteTCB cfg.targetRewriteBounds true claimed saved :=
    .clientPersistClaim 1 rfl (by rw [IntegrationClient.step_claim _ _ (by decide)]; rfl)
  have cred : JointStep cfg.targetRewriteTCB cfg.targetRewriteBounds true saved credential :=
    .saveCredential ff ⟨rfl, .inl rfl, rfl, rfl, rfl⟩
      (productionRetireGuard_zero_of (fun h => by cases h.1) rfl rfl (fun _ => rfl)
        (fun h => by cases h) (fun h => by cases h))
  have stage : JointStep cfg.targetRewriteTCB cfg.targetRewriteBounds true credential staged :=
    .stagePushing ⟨rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩ (by rw [IntegrationAction.step_stageCall]; rfl)
  have send : JointStep cfg.targetRewriteTCB cfg.targetRewriteBounds true staged pushing :=
    .sendPushingOk ff rfl rfl rfl rfl
      (by rw [ServerIntegration.step_pushing]; rfl)
      (by rw [IntegrationAction.step_sendSucceeded]; rfl)
      (by rw [IntegrationClient.step_enterPushing]; rfl)
  have log : MultiTakeoverStep reserved pending :=
    target_push_step rfl (by decide) rfl rfl rfl rfl (by decide) (by decide) (by decide)
  have approve : JointStep cfg.targetRewriteTCB cfg.targetRewriteBounds true pushing approved :=
    .prePushProceedApprove ff ⟨rfl,rfl⟩ ⟨rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩ rfl
      ⟨rfl,rfl,rfl,rfl⟩ rfl (IntegrationClientGuards.prePushCheck_spec igP emptyIg false true)
  have a : UnifiedStep cfg bound (clientState saved reserved) :=
    .stepTargetRewrite true rfl save ⟨rfl,rfl⟩ ⟨rfl,rfl⟩ ready
  have b : UnifiedStep cfg (clientState saved reserved) (clientState credential reserved) :=
    .stepTargetRewrite true rfl cred ⟨rfl,rfl⟩ ⟨rfl,rfl⟩ ready
  have c : UnifiedStep cfg (clientState credential reserved) (clientState staged reserved) :=
    .stepTargetRewrite true rfl stage ⟨rfl,rfl⟩ ⟨rfl,rfl⟩ ready
  have d : UnifiedStep cfg (clientState staged reserved) (clientState pushing pending) :=
    .stepTargetCommit true send
      ⟨rfl, ⟨rfl,rfl⟩, ⟨rfl,rfl⟩, log, .inl (by decide), fun _ => rfl, rfl,
        .inl (fun m hm hd => ⟨m,hm,rfl,hd⟩), rfl⟩ ready
  have e : UnifiedStep cfg (clientState pushing pending) (clientState approved pending) :=
    .stepTargetRewrite true rfl approve ⟨rfl,rfl⟩ ⟨rfl,rfl⟩ ready
  exact .cons a (.cons b (.cons c (.cons d (.cons e (.nil _)))))

private theorem cas : JointStep cfg.targetRewriteTCB cfg.targetRewriteBounds true approved pushed :=
  .casPushSuccess ff ⟨rfl,rfl⟩ ⟨rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩ rfl ⟨rfl,rfl,rfl,rfl⟩ rfl

private theorem land : MultiTakeoverStep pending landed :=
  .applyCurrentPush (idx := 0) (att := attempt) rfl rfl
    (by rw [ServerGroupLease.step_standing]; rfl) (by rw [ServerIntegration.step_guard]; rfl)

private theorem beforeCAS : Path (UnifiedStep cfg) seed (clientState approved pending) :=
  reach.append (.cons prepare (.cons coupled preparePush))

theorem rewrite_advances_authority :
    let a := clientState approved pending
    let b := clientState pushed landed
    UnifiedInv cfg seed ∧ Path (UnifiedStep cfg) seed localClient ∧
    UnifiedStep cfg localClient bound ∧ localClient.multiTakeover.target.gen = 0 ∧
    bound.multiTakeover.target.gen = 1 ∧ bound.multiTakeover.reservedMembers 1 = some 1 ∧
    Path (UnifiedStep cfg) bound a ∧ a.multiTakeover.remote.ref = 0 ∧
    UnifiedStep cfg a b ∧ b.multiTakeover.remote.ref = 1 ∧
    b.multiTakeover.remote.landedRoster = [(1,1)] ∧ TargetBound b.multiTakeover pushed := by
  have step : UnifiedStep cfg (clientState approved pending) (clientState pushed landed) :=
    .stepTargetCommit true cas
      ⟨rfl, ⟨rfl,rfl⟩, ⟨rfl,rfl⟩, land, .inr (by decide), fun _ => rfl, rfl,
        .inl (fun m hm hd => ⟨m,hm,rfl,hd⟩), rfl⟩ ready
  exact ⟨inv, reach.append (.cons prepare (.nil _)), coupled, rfl, rfl, rfl,
    preparePush, rfl, step, rfl, rfl, rfl, rfl⟩

theorem stale_remote_snapshot_refused :
    let stale := clientState approved landed
    Path (UnifiedStep cfg) seed stale ∧ WritesReady stale.control ∧
    stale.targetRewrite = some approved ∧ stale.multiTakeover.remote.ref ≠ approved.targetHead ∧
    JointStep cfg.targetRewriteTCB cfg.targetRewriteBounds true approved pushed ∧
    (∀ v, UnifiedStep cfg stale v → v.targetRewrite = stale.targetRewrite) := by
  have race : UnifiedStep cfg (clientState approved pending) (clientState approved landed) :=
    .stepMultiTakeover rfl (fun _ => rfl) land (.inl fun m hm hd => ⟨m,hm,rfl,hd⟩) ready (.same_members rfl)
  refine ⟨beforeCAS.append (.cons race (.nil _)), ready, rfl, by decide, cas, ?_⟩
  intro v step
  apply Classical.byContradiction
  intro changed
  obtain ⟨w, eq, head, _⟩ := stale_target_input_refused step changed
  cases eq
  cases head

end KanderFormal.Proofs.UnifiedWorkflow.Rewrite
