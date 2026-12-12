import KanderFormal.Proofs.UnifiedWorkflowProdRequests

/-! Deadline witnesses start with a real open, one delivered member and
review clearance. Both leases are acquired via production handlers and
renewed without changing either generation. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement.LeaseChecks

open KanderFormal UnifiedWorkflow MultiTakeoverModel MultiTakeoverProgress WorkflowProgress

set_option maxRecDepth 6000
set_option maxHeartbeats 2000000

private def cfg := Prefix.config witnessUnifiedConfig
private def seed := { Prefix.seed witnessUnifiedConfig true with preDispatch := none, targetRewrite := none }
private def serving := {seed with control := servingControlPlane cfg.control 0 (fun _ => 10)}
private def cleared := {serving with reviewGateCleared := true}
private def prepared := {cleared.multiTakeover with members := [reviewSlot 1 .deliver]}
private def reviewed := {prepared with review := ReviewStage.reviewed}
private def start := {cleared with multiTakeover := reviewed}

private theorem ready : WritesReady serving.control :=
  ⟨servingControlPlane_ready _ _ _, servingControlPlane_policyBindingReady _ _ _⟩

private theorem memberReady : ∀ m ∈ prepared.members, MemberReadyForIntegration prepared.bounds m := by
  intro m hm
  change m ∈ [reviewSlot 1 .deliver] at hm
  obtain rfl := List.mem_singleton.mp hm
  exact .inr ⟨rfl, rfl, rfl, rfl, by rw [ServerClaim.step_standing]; decide,
    by rw [ServerDelivery.step_guard]; decide, by decide⟩

private theorem prefixPath : Path (UnifiedStep cfg) seed start := by
  have boot : Path (UnifiedStep cfg) seed serving :=
    .cons (.stepControl (.startupLoad (.finishOpenLoad rfl rfl rfl rfl (by intro id h; cases h))))
      (.cons (.stepControl (.startupLoad (.publishServerReady rfl rfl rfl rfl (by intro id h; cases h))))
        (.nil _))
  have gate : UnifiedStep cfg serving cleared := .clearReviewGate rfl trivial trivial ready
  have prep : Path MultiTakeoverStep cleared.multiTakeover prepared :=
    prepare_init_prefix cleared.multiTakeover.bounds [.deliver] 1 (by decide) (by decide) 1 (by decide)
  have sealedStep : MultiTakeoverStep prepared reviewed := .sealReview rfl (by decide) memberReady
  have before := before_commits (initialState_inv _ _ _) (prep.append (.cons sealedStep (.nil _))) (fun _ => rfl)
  exact boot.append (.cons gate (lift_before_finish_path rfl rfl before ready))

private theorem seed_inv : UnifiedInv cfg seed :=
  { Prefix.seed_inv witnessUnifiedConfig true with
    preDispatchGoals := by intro _ h; cases h
    targetRewriteInv := by intro _ h; cases h }

private def p := fromUnified start 100 (fun _ => 190)
private def owned := {reviewed with coord := ⟨1,1,true⟩}
private def acquired := {owned with
  target := ⟨1,1,1,true,1,3,false,1,false⟩
  reservedRef := owned.remote.ref
  reservedMembers := rosterMemberMap owned.members}
private def board (s : MultiState) := {start with multiTakeover := s}
private def owner := applyUnifiedToProd p none (board owned) .postGroupClaim
private def both := applyUnifiedToProd owner none (board acquired) .postIntegrationClaim
private def elapsed := clockCut both (board acquired) 20
private def refreshed := applyUnifiedToProd elapsed none (board acquired) .postGroupRenew
private def renewed := applyUnifiedToProd refreshed none (board acquired) .postIntegrationRenew

private theorem atBoard {s t : MultiState} (hs : s.members = reviewed.members)
    (ht : t.members = reviewed.members) (h : MultiTakeoverStep s t) :
    UnifiedStep cfg (board s) (board t) :=
  .stepMultiTakeover rfl (fun _ => rfl) h (.inl (by
    intro m hm done
    change m ∈ t.members at hm
    rw [ht, ← hs] at hm
    exact ⟨m, hm, rfl, done⟩)) ready

private theorem claim : ProdStep cfg p owner := by
  have k : CoordEvent reviewed owned ⟨"claim", [boolV false, natV 0, natV 0, boolV false,
      boolV false, natV 0, boolV true, boolV false]⟩ := by
    unfold CoordEvent; rw [ServerGroupLease.step_claim]; rfl
  exact .execUnified (request := none) .postGroupClaim none
    (atBoard (s := reviewed) (t := owned) rfl rfl (.claimCoord 0 true false k))
    ⟨rfl, ⟨0, true, false, k⟩, claim_advances_checkpoint _ ⟨0, true, false, k⟩⟩ ⟨(fun h => by cases h), (fun _ h => by cases h)⟩ (by decide)

private theorem reserve : ProdStep cfg owner both := by
  have k : TargetEvent owned acquired ⟨"claim", [natV 0, natV 0, boolV true, boolV true, boolV false,
      boolV true, boolV true, natV 1, enumV 3, boolV false]⟩ := by
    unfold TargetEvent; rw [ServerIntegration.step_claim]; rfl
  have step : MultiTakeoverStep owned acquired :=
    .reserveDirect 0 0 1 true true false rfl (by unfold fits; decide) (by decide) memberReady
      rfl (by rw [ServerGroupLease.step_standing]; rfl) (by rw [ServerIntegration.step_claimGuard]; rfl) k
  exact .execUnified (request := none) .postIntegrationClaim none
    (atBoard (s := owned) (t := acquired) rfl rfl step)
    (.inl ⟨rfl, ⟨0,0,1,true,true,false,k⟩,rfl⟩) ⟨(fun h => by cases h), (fun _ h => by cases h)⟩ (by decide)

private theorem delay : ProdStep cfg both elapsed :=
  .tickClock 20 (.before (by
    intro m hm _
    change m ∈ [reviewSlot 1 .deliver] at hm
    obtain rfl := List.mem_singleton.mp hm
    decide) (fun _ => by decide) (fun _ => by decide))

private theorem renewGroup : ProdStep cfg elapsed refreshed := by
  have k : CoordEvent acquired acquired ⟨"renew", [boolV true, natV 1, natV 1]⟩ := by
    unfold CoordEvent; rw [ServerGroupLease.step_renew]; rfl
  exact .execUnified (request := none) .postGroupRenew none
    (atBoard (s := acquired) (t := acquired) rfl rfl (.renewCoord 1 1 k))
    ⟨rfl,1,1,k⟩ ⟨(fun h => by cases h), (fun _ h => by cases h)⟩ (by decide)

private theorem renewIntegration : ProdStep cfg refreshed renewed := by
  have k : TargetEvent acquired acquired ⟨"renew", [boolV true, natV 1, natV 1, boolV true, boolV true,
      natV 1, boolV true, boolV true, boolV true]⟩ := by
    unfold TargetEvent; rw [ServerIntegration.step_renew]; rfl
  exact .execUnified (request := none) .postIntegrationRenew none
    (atBoard (s := acquired) (t := acquired) rfl rfl
      (.renewTarget 1 1 1 (by rw [ServerGroupLease.step_standing]; rfl) k))
    ⟨rfl,1,1,1,k⟩ ⟨(fun h => by cases h), (fun _ h => by cases h)⟩ (by decide)

theorem reachable_renewals :
    Path (UnifiedStep cfg) seed (project p) ∧ ProdWellFormed cfg p ∧
    Path (ProdStep cfg) p renewed ∧ ProdWellFormed cfg renewed ∧
    owner.controlFiles.coordExpiresAt = 190 ∧ both.controlFiles.targetExpiresAt = 190 ∧
    refreshed.controlFiles.coordExpiresAt = 210 ∧ refreshed.controlFiles.targetExpiresAt = 190 ∧
    renewed.controlFiles.coordExpiresAt = 210 ∧ renewed.controlFiles.targetExpiresAt = 210 := by
  have wf : ProdWellFormed cfg p :=
    fromUnified_wf (unified_safety_invariants prefixPath seed_inv).1 _ _
  have wf' := (prod_step_refines_unified wf claim).1
  have wf'' := (prod_step_refines_unified wf' reserve).1
  have ok := (prod_step_refines_unified (prod_step_refines_unified wf'' delay).1 renewGroup).1
  exact ⟨prefixPath, wf, .cons claim (.cons reserve (.cons delay (.cons renewGroup
    (.cons renewIntegration (.nil _))))), (prod_step_refines_unified ok renewIntegration).1,
    rfl, rfl, rfl, rfl, rfl, rfl⟩

/-- For any reachable or recovered concrete state, a tick which actually
changes the coordinator (respectively target) must have reached its deadline.
Other due events cannot be used to bypass this guard. -/
theorem no_early_group_expiry {cfg : UnifiedConfig} {p : ProdState} {u : UnifiedState} {delta : Nat}
    (cut : ClockObservation cfg p delta u) (early : p.env.now + delta < p.controlFiles.coordExpiresAt) :
    u.multiTakeover.coord = p.controlFiles.multiTakeover.coord := by
  cases cut with
  | before | sealed | waitForProtection => rfl
  | expire event due _ =>
    cases event with
    | coordinator => exact (Nat.not_le.mpr early due).elim
    | _ => rfl

theorem no_early_target_expiry {cfg : UnifiedConfig} {p : ProdState} {u : UnifiedState} {delta : Nat}
    (cut : ClockObservation cfg p delta u) (early : p.env.now + delta < p.controlFiles.targetExpiresAt) :
    u.multiTakeover.target = p.controlFiles.multiTakeover.target := by
  cases cut with
  | before | sealed | waitForProtection => rfl
  | expire event due _ =>
    cases event with
    | target => exact (Nat.not_le.mpr early due).elim
    | _ => rfl

private def lapseG := { acquired with coord := {acquired.coord with live := false} }
private def lapseT := { acquired with target := {acquired.target with live := false} }
private def past := {lapseG with target := lapseT.target}
private def q := clockCut renewed (board lapseG) 90
private def last := clockCut q (board past) 0

theorem reachable_group_target_expiry :
    Path (ProdStep cfg) p renewed ∧ ProdWellFormed cfg renewed ∧
    ¬ ClockObservation cfg renewed 89 (board lapseG) ∧
    ¬ ClockObservation cfg renewed 89 (board lapseT) ∧
    ProdStep cfg renewed q ∧ ProdStep cfg q last ∧ ProdWellFormed cfg last ∧
    (readView renewed).groupLease.live = true ∧ (readView renewed).target.live = true ∧
    (readView q).groupLease.live = false ∧ (readView q).target.live = false ∧
    last.controlFiles.coordExpiresAt = last.env.now ∧ last.controlFiles.targetExpiresAt = last.env.now ∧
    last.controlFiles.multiTakeover.coord.live = false ∧ last.controlFiles.multiTakeover.target.live = false := by
  obtain ⟨_, _, path, wf, _⟩ := reachable_renewals
  have eg : ProdStep cfg renewed q :=
    .tickClock 90 (.expire (.coordinator (g := lapseG.coord)
      (by rw [ServerGroupLease.step_expire]; rfl)) (Nat.le_refl 210)
      (atBoard (s := acquired) (t := lapseG) rfl rfl
        (.expireCoord (by rw [ServerGroupLease.step_expire]; rfl))))
  have et : ProdStep cfg q last :=
    .tickClock 0 (.expire (.target (t := past.target)
      (by rw [ServerIntegration.step_expire]; rfl)) (Nat.le_refl 210)
      (atBoard (s := lapseG) (t := past) rfl rfl
        (.expireTarget (by rw [ServerIntegration.step_expire]; rfl))))
  refine ⟨path, wf, ?_, ?_, eg, et, (prod_step_refines_unified (prod_step_refines_unified wf eg).1 et).1,
    rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
  · intro cut
    have h := congrArg ServerGroupLease.Gl.live (no_early_group_expiry cut (by decide))
    cases h
  · intro cut
    have h := congrArg ServerIntegration.It.live (no_early_target_expiry cut (by decide))
    cases h

/-- Existing project lookup and in-process reopen use the same project key.
The startup kernel commits an actual phase transition from unopened to ready. -/
private def publish (s : ProdState) : UnifiedState :=
  let c := s.controlFiles.control
  let sl := c.startupLease
  let name := s.controlFiles.projectName
  {project s with control := {c with startupLease := {sl with
    br := StartupLeaseRecovery.updateFn sl.br name
      {sl.br name with phase := 2, leases := true, idxValid := true}
    leaseExp := StartupLeaseRecovery.updateFn sl.leaseExp name
      (StartupLeaseOpen.extendStartupLease sl.now cfg.control.startupTTL (sl.leaseExp name)) }}}

private def reopen (s : ProdState) := applyUnifiedToProd s none (publish s) .loopStartupOpenReopen

private theorem reopen_step (s : ProdState) (name : s.controlFiles.projectName = "project")
    (server : s.controlFiles.control.startupLease = serving.control.startupLease) :
    ProdStep cfg s (reopen s) := by
  have h : StartupLeaseRecovery.ServerLoadStep cfg.control.startupTTL
      (project s).control.startupLease (publish s).control.startupLease := by
    dsimp only [publish, project]
    rw [server, name]
    exact .reopenRetryPublish "project" 0 0 rfl (fun _ => by decide)
      (by rw [BoardRecovery.step_reopenPublish]; rfl)
  exact .execUnified (request := none) .loopStartupOpenReopen none (.stepControl (.startupLoad h))
    rfl ⟨(fun h => by cases h), (fun _ h => by cases h)⟩ (.unchanged rfl rfl)

private def afterRestart := reopen last
private def nextOwner := {past with coord := ⟨1,2,true⟩}
private def nextTarget := {past with target := ⟨1,2,2,true,1,3,false,1,false⟩}
private def takeover (mt : MultiState) := {(project afterRestart) with multiTakeover := mt}

/-- An old inactive sample alone is insufficient to take over after reopen.
Both proposed kernel calls would succeed without the persisted deadline. -/
theorem recovery_protects_leases :
    ProdWellFormed cfg last ∧ ProdStep cfg last afterRestart ∧
    afterRestart.controlFiles.coordExpiresAt = 300 ∧ afterRestart.controlFiles.targetExpiresAt = 300 ∧
    (readView afterRestart).groupLease.live = true ∧ (readView afterRestart).target.live = true ∧
    CoordClaim past nextOwner ∧ TargetClaim past nextTarget ∧
    ¬ LeaseWriteReady afterRestart (takeover nextOwner) ∧
    ¬ LeaseWriteReady afterRestart (takeover nextTarget) ∧
    ProdRefused cfg afterRestart (.routeDispatch .postGroupClaim none (takeover nextOwner))
      .invalidTransition afterRestart ∧
    ProdRefused cfg afterRestart (.routeDispatch .postIntegrationClaim none (takeover nextTarget))
      .invalidTransition afterRestart := by
  have cg : CoordClaim past nextOwner := by
    refine ⟨1, true, true, ?_⟩
    unfold CoordEvent; rw [ServerGroupLease.step_claim]; rfl
  have tg : TargetClaim past nextTarget := by
    refine ⟨1,1,1,true,true,false,?_⟩
    unfold TargetEvent; rw [ServerIntegration.step_claim]; rfl
  have ca : entryAllows .postGroupClaim (project afterRestart) (takeover nextOwner) := ⟨rfl, cg, claim_advances_checkpoint _ cg⟩
  have ta : entryAllows .postIntegrationClaim (project afterRestart) (takeover nextTarget) :=
    .inl ⟨rfl, tg, rfl⟩
  have earlyG : ¬LeaseWriteReady afterRestart (takeover nextOwner) := by decide
  have earlyT : ¬LeaseWriteReady afterRestart (takeover nextTarget) := by decide
  refine ⟨reachable_group_target_expiry.2.2.2.2.2.2.1, reopen_step last rfl rfl,
    rfl,rfl,rfl,rfl,cg,tg,earlyG,earlyT,?_,?_⟩
  · simp [ProdRefused, evalProdWrite, earlyG, ca]
  · simp [ProdRefused, evalProdWrite, earlyT, ta]

theorem http_subscribe_same_window (s : ProdState) (req : ReadSelection) :
    let page := (readView s).events.page req.cursor
    execRead .getEvents s req = .getEvents page ∧
    execRead .embeddedSubscribe s req = .embeddedSubscribe page.subscribe ∧
    (page.reset = false → page.events.length ≤ 64 →
      page.subscribe = page.events.map Notification.change) ∧
    (page.reset = true ∨ 64 < page.events.length → page.subscribe = [.reset page.cursor]) := by
  intro page
  refine ⟨rfl,rfl,?_,?_⟩
  · intro noReset fits
    simp [EventPage.subscribe, noReset, Nat.not_lt.mpr fits]
  · rintro (reset | overflow) <;> simp [EventPage.subscribe, *]

private def suffix : List EventHint :=
  [⟨⟨0, 1⟩, .postGroupClaim⟩, ⟨⟨0, 2⟩, .postIntegrationClaim⟩]

theorem event_order_and_reopen_reset :
    let req : ReadSelection := {cursor := some ⟨0, 0⟩}
    Path (ProdStep cfg) p renewed ∧ ProdStep cfg last afterRestart ∧
    execRead .getEvents renewed req = .getEvents ⟨⟨0,2⟩,false,suffix⟩ ∧
    execRead .embeddedSubscribe renewed req = .embeddedSubscribe (suffix.map Notification.change) ∧
    execRead .getEvents renewed {cursor := some ⟨0,2⟩} = .getEvents ⟨⟨0,2⟩,false,[]⟩ ∧
    execRead .getEvents renewed {cursor := some ⟨0,3⟩} = .getEvents ⟨⟨0,2⟩,true,[]⟩ ∧
    execRead .getEvents afterRestart {cursor := some ⟨0,0⟩} = .getEvents ⟨⟨1,0⟩,true,[]⟩ ∧
    execRead .embeddedSubscribe afterRestart {cursor := some ⟨0,0⟩} = .embeddedSubscribe [.reset ⟨1,0⟩] ∧
    execRead .getEvents afterRestart {cursor := some ⟨1,0⟩} = .getEvents ⟨⟨1,0⟩,false,[]⟩ :=
  ⟨reachable_renewals.2.2.1, reopen_step last rfl rfl, rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩

theorem events_in_order (v : EventsView) (cursor : Option EventCursor) :
    ((v.page cursor).events.map (·.cursor.seq)).Pairwise (· < ·) := by
  cases cursor with
  | none => exact .nil
  | some c =>
    simp only [EventsView.page]
    split
    · exact .nil
    · simp only [List.map_map, Function.comp_def]
      rw [show (fun i : Nat => i) = id from rfl, List.map_id]
      exact List.pairwise_lt_range' 1 (by decide)

theorem retention_reset :
    let trimmed := {renewed with localJournals := {renewed.localJournals with eventRetentionFloor := 1}}
    let stale : ReadSelection := {cursor := some ⟨0, 0⟩}
    ProdStep cfg renewed trimmed ∧
    execRead .getEvents trimmed stale = .getEvents ⟨⟨0,2⟩,true,[]⟩ ∧
    execRead .embeddedSubscribe trimmed stale = .embeddedSubscribe [.reset ⟨0,2⟩] ∧
    execRead .getEvents trimmed {cursor := some ⟨0,1⟩} = .getEvents ⟨⟨0,2⟩,false,[⟨⟨0,2⟩,.postIntegrationClaim⟩]⟩ :=
  ⟨.trimEventLog 1 (by decide) (by decide), rfl, rfl, rfl⟩

private def registration : CoreWrite :=
  .register ⟨"registerNew", [true,true,true,true,false,true,false,false,false,false,false].map boolV⟩

private def registered :=
  match executeCore cfg (project p) registration with
  | some m => applyUnifiedToProd p none m.next m.entry
  | none => p

/-- Restart opens a new in-memory service from the registered binding. While
the board is unopened a matching name returns notReady, not notFound. -/
theorem named_project_lookup :
    let req : ReadSelection := {name := "project"}
    let loading := fromUnified (project registered) 121 (fun _ => 190)
    let opened := reopen loading
    let response := ProjectResponse.found "project" (project registered).control.binding
      (project registered).control.policy
    execRead .getProjects p req = .getProjects .notFound ∧
    evalProdWrite cfg p (.core registration) = .accepted registered ∧
    ProdStep cfg p registered ∧
    execRead .getProjects registered req = .getProjects response ∧
    execRead .getProjects registered {name := "absent"} = .getProjects .notFound ∧
    execRead .getProjects loading req = .getProjects .notReady ∧
    ProdStep cfg loading opened ∧ execRead .getProjects opened req = .getProjects response := by
  intro req loading opened response
  have accepted : evalProdWrite cfg p (.core registration) = .accepted registered := rfl
  exact ⟨rfl, accepted, (core_write_refines accepted).1, rfl, rfl, rfl,
    reopen_step loading rfl rfl, rfl⟩

private def legacyCfg := {cfg with control := {cfg.control with maintLegacy := true}}
private def legacy := Prefix.running legacyCfg true Prefix.claimed
private def oldService := fromUnified legacy 100 (fun _ => 190)
private def partitioned := {legacy with control := {legacy.control with
  maint := ⟨legacyCfg.control.maintJournal,
    {legacy.control.maint.state with activeRec := ⟨3,false,false⟩}⟩}}
private def recovered :=
  applyUnifiedToProd oldService none partitioned .loopRebuildWorkerRecovery

/-- A partition move invalidates the previous event window without touching
the service lease. A cursor from the old epoch cannot silently resume at
the same numeric offset after the worker publishes its replay. -/
theorem partition_recovery_resets :
    let request : ReadSelection := {cursor := some ⟨0,0⟩}
    ProdWellFormed (Prefix.config legacyCfg) oldService ∧
    ProdStep (Prefix.config legacyCfg) oldService recovered ∧
    execRead .getEvents oldService request = .getEvents ⟨⟨0,0⟩,false,[]⟩ ∧
    execRead .embeddedSubscribe oldService request = .embeddedSubscribe [] ∧
    execRead .getEvents recovered request = .getEvents ⟨⟨1,0⟩,true,[]⟩ ∧
    execRead .embeddedSubscribe recovered request = .embeddedSubscribe [.reset ⟨1,0⟩] ∧
    recovered.controlFiles.claimExpiresAt 1 = oldService.controlFiles.claimExpiresAt 1 := by
  have inv := (unified_safety_invariants (Prefix.claim_path legacyCfg true)
    (Prefix.seed_inv legacyCfg true)).1
  have transition : UnifiedStep (Prefix.config legacyCfg) (project oldService) partitioned := by
    refine UnifiedStep.stepControl ?_
    apply ControlPlaneStep.maintStep rfl true true (by intro h; cases h)
    apply JournalMaintenanceRecovery.MaintStep.partitionActive
    · rw [JournalPartition.step_partitionWindowAllowed _ _ (by decide)]
      rfl
    · rw [JournalPartition.step_partitionMove _ _ (by decide)]
      rfl
    · intro h; cases h
  exact ⟨fromUnified_wf inv _ _,
    .execUnified (request := none) .loopRebuildWorkerRecovery none transition rfl
      ⟨(fun h => by cases h), (fun _ h => by cases h)⟩ (.unchanged rfl rfl),
    rfl,rfl,rfl,rfl,rfl⟩

def audited : List Lean.Name :=
  [ ``partition_recovery_resets, ``reachable_renewals, ``no_early_group_expiry, ``no_early_target_expiry,
    ``reachable_group_target_expiry, ``recovery_protects_leases, ``http_subscribe_same_window,
    ``event_order_and_reopen_reset, ``events_in_order, ``retention_reset, ``named_project_lookup ]

end KanderFormal.Proofs.UnifiedWorkflowRefinement.LeaseChecks
