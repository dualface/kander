import KanderFormal.Proofs.UnifiedWorkflowRecoveryJournal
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
  exact boot.append (.cons gate (lift_before_finish_path rfl rfl (.init (fun _ => rfl)) before ready))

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
    exact ⟨m, hm, rfl, done⟩)) ready (.same_members (ht.trans hs.symm))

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
  | before | sealed | waitForProtection | recovering => rfl
  | expire event due _ _ =>
    cases event with
    | coordinator => exact (Nat.not_le.mpr early due).elim
    | _ => rfl

theorem no_early_target_expiry {cfg : UnifiedConfig} {p : ProdState} {u : UnifiedState} {delta : Nat}
    (cut : ClockObservation cfg p delta u) (early : p.env.now + delta < p.controlFiles.targetExpiresAt) :
    u.multiTakeover.target = p.controlFiles.multiTakeover.target := by
  cases cut with
  | before | sealed | waitForProtection | recovering => rfl
  | expire event due _ _ =>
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
private def legacy := Prefix.running legacyCfg true Prefix.boundMember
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
      ⟨(fun h => by cases h), (fun _ h => by cases h)⟩ (.unchanged rfl rfl rfl (.inr (.inl rfl))),
    rfl,rfl,rfl,rfl,rfl⟩

open ImportPublicationRecovery

private def importCut (s : ProdState) (fs : PubFS) :=
  applyUnifiedToProd s none {project s with control := {(project s).control with
    importPub := fs, importLeasePause := true}} .postProjectImport

private theorem publication (s : ProdState) (fs : PubFS)
    (pause : (project s).control.importLeasePause = true)
    (next : PubStep cfg.control.importIntent (project s).control.importPub fs) :
    ProdStep cfg s (importCut s fs) := by
  unfold importCut
  rw [← pause]
  exact .execUnified (request := none) .postProjectImport none
    (.stepControl (.importPub rfl rfl rfl next)) rfl
    ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl)

private def begun := importCut p (preparedFS 0 1)
private def backed := importCut begun ⟨true,.absent,.tree 1,.tree 0,.absent⟩
private def moved := importCut backed ⟨true,.tree 1,.absent,.tree 0,.absent⟩
private def receipt := importCut moved ⟨true,.tree 1,.absent,.tree 0,.matched⟩
private def interrupted := importCut receipt ⟨true,.tree 1,.absent,.partialRem,.matched⟩
private def cleaned (s : ProdState) := importCut s ⟨true,.tree 1,.absent,.absent,.matched⟩
private def completed (s : ProdState) := importCut (cleaned s) (finalFS 1)
private def resumed (s : ProdState) := applyUnifiedToProd s none
  {project s with control := {(project s).control with importLeasePause := false}} .postProjectImport

private def ImportObservation (s : ProdState) :=
  let done := completed s
  let active := resumed done
  let req : ReadSelection := {cursor := some ⟨0,0⟩}
  ProdStep cfg s (cleaned s) ∧ ProdStep cfg (cleaned s) done ∧ ProdStep cfg done active ∧
  BusinessReady (project active).control ∧
  execRead .getEvents (cleaned s) req = .getEvents ⟨⟨0,0⟩,false,[]⟩ ∧
  execRead .getEvents done req = .getEvents ⟨⟨1,0⟩,true,[]⟩ ∧
  execRead .embeddedSubscribe active req = .embeddedSubscribe [.reset ⟨1,0⟩] ∧
  execRead .getEvents active {cursor := some ⟨1,0⟩} = .getEvents ⟨⟨1,0⟩,false,[]⟩

/-- Both paths start with the real import gate and replace the board, then
persist the snapshot receipt. Partial backup deletion uses the recovery
kernel to retry cleanup. Only clearing the durable intent rotates the epoch. -/
theorem online_import_resets :
    ProdWellFormed cfg p ∧ Path (ProdStep cfg) p receipt ∧
    ProdStep cfg receipt interrupted ∧ ImportObservation receipt ∧ ImportObservation interrupted := by
  have startStep : ProdStep cfg p begun :=
    .execUnified (request := none) .postProjectImport none
      (.stepControl (.beginImport ready.1 false false rfl)) rfl
      ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl)
  have path : Path (ProdStep cfg) p receipt :=
    .cons startStep (.cons (publication begun _ rfl (.exec rfl))
      (.cons (publication backed _ rfl (.exec rfl))
        (.cons (publication moved _ rfl (.exec rfl)) (.nil _))))
  refine ⟨reachable_renewals.2.1,path,publication receipt _ rfl (.crashDuringRemoveBackup rfl),?_,?_⟩
  all_goals
    unfold ImportObservation
    intro done active req
    refine ⟨publication _ _ rfl (.exec rfl),publication _ _ rfl (.exec rfl),?_,
      ⟨ready.1.1,ready.1.2.1,rfl,rfl⟩,rfl,rfl,rfl,rfl⟩
    exact .execUnified (request := none) .postProjectImport none
      (.stepControl (.resumeImport rfl false false false false false rfl)) rfl
      ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl)

open JournalMaintenanceRecovery FormMigration

private abbrev cp := cfg.control
private abbrev Replay := MaintStep cp.maintLayout cp.maintD0 cp.maintMigSpec cp.maintBefore
  cp.maintAfter cp.maintOpID cp.maintModTime cp.maintMode cp.maintActiveCards true cp.maintRetention

private def initialJournal : MaintState Nat cp.maintJournal :=
  initialMaintState cp.maintD0 cp.maintBefore cp.maintLegacy cp.maintStaged cp.maintHistory0

private def journalAt (disk : MigrationDisk) : MaintState Nat cp.maintJournal :=
  { initialJournal with
    ordCut := .committed, ordDisk := JournalDisk.atCut cp.maintLayout cp.maintD0 .committed,
    migDisk := disk }

private def replayed := journalAt (finalMigrationDisk cp.maintAfter)

private theorem migrationPath {a b : MigrationDisk}
    (tr : StepTrace (ValidatedMigrationStep cp.maintMigSpec cp.maintBefore cp.maintAfter) a b) :
    StepTrace Replay (journalAt a) (journalAt b) := by
  induction tr with
  | nil => exact .nil _
  | cons step _ ih => exact .cons (.replayMig rfl step) ih

private theorem replayPath : StepTrace Replay initialJournal replayed := by
  have tr := admitted_migration_trace_converges cp.maintMigSpec rfl cp.maintBefore cp.maintAfter (.nil _)
  exact .cons (.replayOrd rfl (.startEntries _))
    (.cons (.replayOrd rfl (.startVersions _))
      (.cons (.replayOrd rfl (.commit _)) (migrationPath tr.2.2)))

private def beforeSettlement :=
  { renewed with controlFiles := { renewed.controlFiles with
    control := { renewed.controlFiles.control with maint := ⟨cp.maintJournal, replayed⟩ } } }

private theorem beforeSettlement_wf : ProdWellFormed cfg beforeSettlement := by
  have wf := reachable_renewals.2.2.2.1
  exact ⟨{wf.unifiedInv with controlInv := {wf.unifiedInv.controlInv with
    maintTrace := ⟨rfl,replayPath⟩}}, wf.indexSynced, wf.eventBounds⟩

private def marked := {project beforeSettlement with control := {beforeSettlement.controlFiles.control with
    maint := ⟨cp.maintJournal,{replayed with activeRec := ⟨4,false,true⟩}⟩}}
private def peer : PendingOp Nat where
  j := {cp.maintJournal with operation := "peer"}
  layout := {
    file := Fin.elim0, create := Fin.elim0, move := Fin.elim0, doc := Fin.elim0,
    key := Fin.elim0, index := fun _ => none,
    lookup := fun i => Fin.elim0 i, named := fun _ i => Fin.elim0 i }
  disk := cp.maintD0
  good := by constructor <;> intro i <;> exact Fin.elim0 i
  owners := by constructor <;> intro i <;> exact Fin.elim0 i
  names := by
    refine ⟨Fin.elim0,fun _ => false,?_,?_,?_,?_,?_,?_,?_⟩ <;> intro i <;> exact Fin.elim0 i
  versions := fun i => Fin.elim0 i
  pending := rfl
  spec := cp.maintMigSpec
  admitted := rfl
  before := cp.maintBefore
  after := cp.maintAfter
  id := "peer"
  stamp := 101
  legacy := false
  staged := false

private def peers := ReplayQueue.scan 1 [peer] [] (by simp) .nil
  (by simp) (by simp)

private def invalid := invalidate beforeSettlement
private def oneScan := rescan invalid
private def withPeer := staging oneScan {oneScan.controlFiles.recovery.retry with queue := peers}
private def scanned := rescan withPeer
private def settling := applyUnifiedToProd scanned none marked .loopRebuildWorkerRecovery
private def blocked := invalidate settling

private theorem replayPeer : ∃ history, BatchRecovery 1 [peer] [] history :=
  peers.converges

noncomputable section

private def tailQueue : ReplayQueue := ⟨1,[],Classical.choose replayPeer,⟨_, .nil _⟩⟩
private theorem head : peers.Departed tailQueue peer :=
  ⟨rfl,rfl,Classical.choose_spec replayPeer⟩

private def drained := staging (rescan blocked) ((rescan blocked).controlFiles.recovery.replay tailQueue) true
private def unpartitioned := invalidate drained
private def claimsSettled := staging (rescan unpartitioned) (rescan unpartitioned).controlFiles.recovery.settled true
private def completedJournal :=
  { replayed with
    activeRec := ⟨5,false,true⟩
    activeInHistory := true
    history := JournalMaintenanceOrder.insertByModTime
      ⟨cp.maintOpID,cp.maintModTime,⟨5,false,true⟩⟩ replayed.history }
private def committed := {marked with control := {marked.control with
  maint := ⟨cp.maintJournal,completedJournal⟩}}
private def partitionDone :=
  applyUnifiedToProd (rescan claimsSettled) none committed .loopRebuildWorkerRecovery
private def indexFailed := invalidate partitionDone
private def delayed := clockCut indexFailed committed 110
private def indexed := reconcileIndex (rescan delayed)
private def extended := refreshBoundary indexed
private def published := publishIndex extended
private def newOwner := {committed with multiTakeover := nextOwner}
private def newTarget := {committed with multiTakeover := nextTarget}
private def replaceMember := {committed with multiTakeover := {acquired with members :=
  [{reviewSlot 1 .deliver with claim := ⟨true,2,2,true⟩}]}}

private theorem markStep : ProdStep cfg scanned settling := by
  have step : UnifiedStep cfg (project beforeSettlement) marked := by
    apply UnifiedStep.stepControl
    apply ControlPlaneStep.maintStep rfl true true ((pendingJournalDecoded_iff rfl).mpr ⟨rfl,rfl⟩)
    apply MaintStep.markCommitted rfl ⟨rfl,rfl⟩ rfl
    rw [JournalPartition.step_markCommitted _ _ (by decide)]
    rfl
    intro k diff; exact (diff rfl).elim
  exact .execUnified (request := none) .loopRebuildWorkerRecovery none step rfl
    ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl rfl (.inr (.inr (.inr rfl))))

private theorem peerArrives : ProdStep cfg oneScan withPeer :=
  .recovery rfl (.enqueue peers [] rfl (by change ["peer"].Nodup; simp))

private theorem prefixScan : Path (ProdStep cfg) beforeSettlement settling :=
  .cons .invalidateIndex (.cons (scanStep rfl) (.cons peerArrives
    (.cons (scanStep rfl) (.cons markStep (.nil _)))))

private theorem replayStep : Path (ProdStep cfg) blocked drained :=
  .cons (scanStep rfl) (.cons (.recovery rfl
    (.replay (p := rescan blocked) rfl peer tailQueue head (RecoveryPlan.replay_head head))) (.nil _))

private theorem settleStep : Path (ProdStep cfg) unpartitioned claimsSettled :=
  .cons (scanStep rfl) (.cons (.recovery rfl
    (.settle rfl rfl ((RecoveryPlan.settle_iff _).mpr ⟨rfl,rfl⟩))) (.nil _))

private theorem renameStep : ProdStep cfg (rescan claimsSettled) partitionDone := by
  have step : UnifiedStep cfg (project claimsSettled) committed := by
    apply UnifiedStep.stepControl
    apply ControlPlaneStep.maintStep rfl true true (by intro h; cases h)
    apply MaintStep.finishCommitRename rfl
    rw [JournalPartition.step_finishCommitRename _ _ (by decide)]
    rfl
    intro k diff; exact (diff rfl).elim
  exact .execUnified (request := none) .loopRebuildWorkerRecovery none step rfl
    ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl rfl (.inr (.inr (.inr rfl))))

private theorem partitionStep : Path (ProdStep cfg) claimsSettled partitionDone :=
  .cons (scanStep rfl) (.cons renameStep (.nil _))

private theorem readyForIndex : partitionDone.controlFiles.recovery.canIndex :=
  (RecoveryPlan.index_iff _).mpr ⟨rfl,rfl,rfl⟩

private theorem failedAttempt {s : ProdState} (hidden : s.taskIndex.rebuilding = true)
    (reason : RecoveryFault) (guard : reason.atStage (rescan s).controlFiles.recovery) :
    Path (ProdStep cfg) s (invalidate s) :=
  .cons (scanStep hidden) (.cons (.recovery rfl (.retry reason guard)) (.nil _))

private theorem replayFailure : Path (ProdStep cfg) settling blocked :=
  failedAttempt rfl .replay (.inl (by intro h; cases h))

private theorem settlementFailure : Path (ProdStep cfg) drained unpartitioned :=
  failedAttempt rfl .claims ((RecoveryPlan.settle_iff _).mpr ⟨rfl,rfl⟩)

private theorem indexFailure : Path (ProdStep cfg) partitionDone indexFailed :=
  failedAttempt rfl .index readyForIndex

private theorem retries : Path (ProdStep cfg) settling delayed :=
  replayFailure.append (replayStep.append (settlementFailure.append
    (settleStep.append (partitionStep.append (indexFailure.append
      (.cons (.tickClock 110 (.recovering rfl)) (.nil _)))))))

private theorem indexStep : Path (ProdStep cfg) delayed indexed :=
  .cons (scanStep rfl) (.cons (.recovery rfl (.reconcile ⟨rfl,.inl rfl,readyForIndex⟩)) (.nil _))

private theorem extendStep : ProdStep cfg indexed extended :=
  .recovery rfl (.refresh ⟨rfl,.inl rfl,readyForIndex⟩ rfl rfl rfl)

private theorem publishStep : ProdStep cfg extended published :=
  .recovery rfl (.publish ⟨rfl,.inl rfl,(RecoveryPlan.publish_iff ..).mpr
    ⟨readyForIndex,rfl,fun _ => ⟨320,rfl,by change 230 + 90 / 2 < 320; decide⟩⟩⟩)

private def NoPublication (s : ProdState) :=
  execRead .getTasks s = .getTasks none ∧
  ProdRefused cfg s .indexedListQuery .indexRebuilding s ∧
  ∀ q, ProdStep cfg s q → q.taskIndex.rebuilding = true ∧ execRead .getTasks q = .getTasks none

private theorem locked {s : ProdState} (hidden : s.taskIndex.rebuilding = true)
    (guarded : ¬PublishReady s) :
    NoPublication s := by
  refine ⟨by simp [execRead,selectRead,readView,hidden],by simp [ProdRefused,evalProdWrite,hidden],?_⟩
  exact fun _ step => failed_recovery_keeps_list_closed hidden step guarded

private theorem notIndexed {s : ProdState} (hidden : s.taskIndex.rebuilding = true)
    (failed : s.controlFiles.recovery.indexed = false) : NoPublication s :=
  locked hidden (fun ok => Bool.noConfusion (failed.symm.trans ok.2.2.2.1))

/-- The first mark leaves one prepared peer and one unpartitioned
commit. After replay, a failed settlement still blocks all publication.
A successful settlement may precede partitioning, but no index rebuild
can succeed until the committed directory has also been reconciled. -/
theorem partial_replay_blocks_publication :
    ProdWellFormed cfg beforeSettlement ∧ Path (ProdStep cfg) beforeSettlement settling ∧
    settling.controlFiles.recovery.queue.ops.map PendingOp.id = ["peer"] ∧
    settling.controlFiles.recovery.unpartitioned = ["op-unified"] ∧
    ¬settling.controlFiles.recovery.canSettle ∧ ¬settling.controlFiles.recovery.canIndex ∧
    NoPublication settling ∧ Path (ProdStep cfg) settling blocked ∧ NoPublication blocked ∧
    Path (ProdStep cfg) blocked drained ∧ drained.controlFiles.recovery.queue.ops = [] ∧
    Path (ProdStep cfg) drained unpartitioned ∧ unpartitioned.controlFiles.recovery.settlement = true ∧
    NoPublication unpartitioned ∧ Path (ProdStep cfg) unpartitioned claimsSettled ∧
    claimsSettled.controlFiles.recovery.renewal = true ∧
    ¬claimsSettled.controlFiles.recovery.canIndex ∧ NoPublication claimsSettled ∧
    Path (ProdStep cfg) claimsSettled partitionDone ∧ Path (ProdStep cfg) partitionDone indexFailed ∧
    NoPublication indexFailed ∧ indexFailed.controlFiles.claimExpiresAt 1 = 190 ∧
    indexFailed.controlFiles.coordExpiresAt = 210 ∧ indexFailed.controlFiles.targetExpiresAt = 210 ∧
    ProdStep cfg indexFailed delayed ∧ Path (ProdStep cfg) delayed indexed ∧ NoPublication indexed := by
  refine ⟨beforeSettlement_wf,prefixScan,rfl,rfl,?_,?_,notIndexed rfl rfl,
    replayFailure,notIndexed rfl rfl,replayStep,rfl,settlementFailure,
    rfl,notIndexed rfl rfl,settleStep,rfl,?_,notIndexed rfl rfl,partitionStep,
    indexFailure,notIndexed rfl rfl,rfl,rfl,rfl,
    .tickClock 110 (.recovering rfl),indexStep,locked rfl ?_⟩
  · intro h; cases ((RecoveryPlan.settle_iff _).mp h).1
  · intro h; cases ((RecoveryPlan.index_iff _).mp h).1
  · intro h; cases ((RecoveryPlan.index_iff _).mp h).2.1
  · intro h; obtain ⟨_,e,_⟩ := (h.2.2.2.2.1 rfl).1; cases e

private def tooSlow := clockCut extended committed 45
private def unhealthy := invalidate tooSlow
private def retried := reconcileIndex (rescan unhealthy)
private def refreshedAgain := refreshBoundary retried
private def healthy := publishIndex refreshedAgain

/-- The disk writes already happened, but exactly half a TTL is not a
healthy reserve. Confirmation fails closed and a new successful attempt
must use the new service time rather than the first attempt's timestamp. -/
theorem confirmation_retry :
    Path (ProdStep cfg) beforeSettlement extended ∧
    ProdStep cfg extended tooSlow ∧ tooSlow.env.now = 275 ∧ NoPublication tooSlow ∧
    ProdStep cfg tooSlow unhealthy ∧ NoPublication unhealthy ∧
    unhealthy.controlFiles.recovery.renewal = true ∧
    unhealthy.controlFiles.claimExpiresAt 1 = 320 ∧
    Path (ProdStep cfg) unhealthy retried ∧ ProdStep cfg retried refreshedAgain ∧
    ProdStep cfg refreshedAgain healthy ∧
    healthy.controlFiles.claimExpiresAt 1 = 365 ∧ healthy.controlFiles.coordExpiresAt = 365 ∧
    healthy.controlFiles.targetExpiresAt = 365 ∧
    healthy.taskIndex.rows = [⟨1,3,true,1,2,365,2⟩] ∧
    execRead .getTasks healthy = .getTasks (some [⟨1,3,1,false,2⟩]) ∧
    healthy.controlFiles.recoveryLeasePending = false := by
  refine ⟨(prefixScan.append retries).append (indexStep.append (.cons extendStep (.nil _))),
    .tickClock 45 (.recovering rfl),rfl,locked rfl ?_,
    .recovery rfl (.retry .confirm ⟨(by intro h; cases h),rfl⟩),notIndexed rfl rfl,rfl,rfl,
    .cons (scanStep rfl) (.cons (.recovery rfl (.reconcile ⟨rfl,.inl rfl,readyForIndex⟩)) (.nil _)),
    .recovery rfl (.refresh ⟨rfl,.inl rfl,readyForIndex⟩ rfl rfl rfl),
    .recovery rfl (.publish ⟨rfl,.inl rfl,(RecoveryPlan.publish_iff ..).mpr
      ⟨readyForIndex,rfl,fun _ => ⟨365,rfl,by change 275 + 90 / 2 < 365; decide⟩⟩⟩),
    rfl,rfl,rfl,rfl,rfl,rfl⟩
  intro ok
  obtain ⟨deadline,e,h⟩ := (ok.2.2.2.2.1 rfl).1
  change some 320 = some deadline at e
  obtain rfl := Option.some.inj e
  exact (Nat.lt_irrefl 320) h

private theorem wf_path {a b : ProdState} (wf : ProdWellFormed cfg a)
    (path : Path (ProdStep cfg) a b) : ProdWellFormed cfg b := by
  induction path with
  | nil => exact wf
  | cons step _ ih => exact ih (prod_step_refines_unified wf step).1

/-- The service clock passes all three former deadlines while reconciliation
is in flight. Publication samples the later clock, writes all three deadlines,
and updates the indexed row. An unrelated later rebuild does not renew again. -/
theorem delayed_index_publication :
    ProdWellFormed cfg beforeSettlement ∧ Path (ProdStep cfg) beforeSettlement settling ∧
    settling.env.now = 120 ∧ settling.controlFiles.recoveryLeasePending = true ∧
    settling.controlFiles.claimExpiresAt 1 = 190 ∧ settling.controlFiles.coordExpiresAt = 210 ∧
    settling.controlFiles.targetExpiresAt = 210 ∧ (readView settling).taskList = none ∧
    Path (ProdStep cfg) settling delayed ∧ delayed.env.now = 230 ∧
    ¬LeaseWriteReady delayed newOwner ∧ ¬LeaseWriteReady delayed newTarget ∧
    ¬LeaseWriteReady delayed replaceMember ∧ Path (ProdStep cfg) delayed published ∧
    ProdWellFormed cfg published ∧ published.controlFiles.recoveryLeasePending = false ∧
    published.controlFiles.claimExpiresAt 1 = 320 ∧ published.controlFiles.coordExpiresAt = 320 ∧
    published.controlFiles.targetExpiresAt = 320 ∧
    published.taskIndex.rows = [⟨1,3,true,1,2,320,2⟩] ∧
    (readView published).taskList = some [⟨1,3,1,false,2⟩] ∧
    ¬LeaseWriteReady published newOwner ∧ ¬LeaseWriteReady published newTarget ∧
    ¬LeaseWriteReady published replaceMember ∧
    let later := clockCut published committed 89
    ProdStep cfg published later ∧ Path (ProdStep cfg) later (publishIndex (reconcileIndex (rescan (invalidate later)))) ∧
    (publishIndex (reconcileIndex (rescan (invalidate later)))).controlFiles.coordExpiresAt = 320 ∧
    (publishIndex (reconcileIndex (rescan (invalidate later)))).controlFiles.targetExpiresAt = 320 ∧
    (publishIndex (reconcileIndex (rescan (invalidate later)))).controlFiles.claimExpiresAt 1 = 320 ∧
    ¬LeaseWriteReady later newOwner ∧ ¬LeaseWriteReady later newTarget ∧
    ¬LeaseWriteReady later replaceMember ∧
    ProdStep cfg later (clockCut later (lapseMember later 0 (reviewSlot 1 .deliver)) 1) := by
  have success : Path (ProdStep cfg) delayed published :=
    indexStep.append (.cons extendStep (.cons publishStep (.nil _)))
  have wf := wf_path beforeSettlement_wf ((prefixScan.append retries).append success)
  refine ⟨beforeSettlement_wf,prefixScan,rfl,rfl,rfl,rfl,rfl,rfl,retries,rfl,
    by decide,by decide,by decide,success,wf,rfl,rfl,rfl,rfl,rfl,rfl,
    by decide,by decide,by decide,?_⟩
  intro later
  have tick : ProdStep cfg published later := .tickClock 89 (.before (by
    intro m hm _
    change m ∈ [reviewSlot 1 .deliver] at hm
    obtain rfl := List.mem_singleton.mp hm
    decide) (fun _ => by decide) (fun _ => by decide))
  have restart : Path (ProdStep cfg) later (publishIndex (reconcileIndex (rescan (invalidate later)))) :=
    .cons .invalidateIndex (.cons (scanStep rfl)
      (.cons (.recovery rfl (.reconcile ⟨rfl,.inl rfl,(RecoveryPlan.index_iff _).mpr ⟨rfl,rfl,rfl⟩⟩))
        (.cons (.recovery rfl (.publish ⟨rfl,.inl rfl,(RecoveryPlan.publish_iff ..).mpr
          ⟨(RecoveryPlan.index_iff _).mpr ⟨rfl,rfl,rfl⟩,rfl,by intro h; cases h⟩⟩)) (.nil _))))
  exact ⟨tick,restart,rfl,rfl,rfl,by unfold later; decide,by unfold later; decide,by unfold later; decide,
    (expire_at_deadline (p := later) (i := 0) (delta := 1) (m := reviewSlot 1 .deliver) rfl rfl
      (Nat.le_refl 320) rfl rfl rfl ⟨ready.1,ready.2⟩).1⟩

private def blank := {pendingScan invalid with prepared := []}
private def scanFailed := invalidate oneScan
private def cleanScan := rescan delayed
private def failedClean := invalidate cleanScan

theorem scan_covers_active_journal :
    ProdWellFormed cfg beforeSettlement ∧ ProdStep cfg beforeSettlement invalid ∧
    invalid.controlFiles.control.maint.state.activeRec.slot = 3 ∧
    invalid.controlFiles.recovery.queue.ops = [] ∧
    (pendingScan invalid).prepared = ["op-unified"] ∧
    ¬ CurrentScan invalid ∧ ¬ IndexClear invalid ∧ NoPublication invalid ∧
    ¬ ReplayGate invalid marked ∧
    ProdRefused cfg invalid (.routeDispatch .loopRebuildWorkerRecovery none marked)
      .invalidTransition invalid ∧
    blank ≠ pendingScan invalid ∧
    ProdStep cfg invalid oneScan ∧ CurrentScan oneScan ∧ ¬ IndexClear oneScan ∧ NoPublication oneScan ∧
    ProdStep cfg oneScan scanFailed ∧ (pendingScan scanFailed).prepared = (pendingScan oneScan).prepared ∧
    pendingScan scanFailed ≠ pendingScan oneScan ∧ ¬CurrentScan scanFailed ∧ NoPublication scanFailed ∧
    ProdStep cfg oneScan withPeer ∧ (pendingScan withPeer).prepared = ["op-unified","peer"] ∧
    pendingScan oneScan ≠ pendingScan withPeer ∧ ¬CurrentScan withPeer ∧ ¬ReplayGate withPeer marked ∧
    ProdStep cfg withPeer scanned ∧ CurrentScan scanned ∧ ProdStep cfg scanned settling ∧
    ¬CurrentScan settling ∧ (pendingScan settling).prepared = ["peer"] ∧
    (pendingScan settling).unpartitioned = ["op-unified"] := by
  have gate : ¬ReplayGate invalid marked := by unfold ReplayGate CurrentScan MainClear; decide
  have denied : ¬LeaseWriteReady invalid marked := fun h => gate h.2.2
  have ok : entryAllows .loopRebuildWorkerRecovery (project invalid) marked := rfl
  exact ⟨beforeSettlement_wf,.invalidateIndex,rfl,rfl,rfl,(by intro h; cases h),
    (fun h => by cases h.1),notIndexed rfl rfl,gate,by simp [ProdRefused,evalProdWrite,denied,ok],
    by decide,scanStep rfl,rfl,(fun h => by rcases h.2.1 with h|h <;> cases h),notIndexed rfl rfl,
    .recovery rfl (.retry .scan trivial),rfl,by decide,(by intro h; cases h),notIndexed rfl rfl,
    peerArrives,rfl,by decide,(by intro h; cases h),by unfold ReplayGate CurrentScan MainClear; decide,
    scanStep rfl,rfl,markStep,(by intro h; cases h),rfl,rfl⟩

theorem stale_clean_scan :
    Path (ProdStep cfg) beforeSettlement delayed ∧
    delayed.controlFiles.recovery.canIndex ∧ ¬IndexClear delayed ∧
    ProdStep cfg delayed cleanScan ∧ IndexClear cleanScan ∧
    ProdStep cfg cleanScan failedClean ∧ (pendingScan failedClean).prepared = [] ∧
    pendingScan cleanScan ≠ pendingScan failedClean ∧ ¬IndexClear failedClean ∧ NoPublication failedClean ∧
    ProdStep cfg failedClean (rescan failedClean) ∧ IndexClear (rescan failedClean) ∧
    ProdStep cfg (rescan failedClean) (reconcileIndex (rescan failedClean)) ∧
    Path (ProdStep cfg) delayed published := by
  have fresh : IndexClear (rescan failedClean) := ⟨rfl,.inl rfl,readyForIndex⟩
  exact ⟨prefixScan.append retries,readyForIndex,(fun h => by cases h.1),scanStep rfl,
    ⟨rfl,.inl rfl,readyForIndex⟩,.recovery rfl (.retry .scan trivial),rfl,
    fun h => Nat.ne_of_lt (Nat.lt_succ_self _) (congrArg PendingScan.revision h),
    (fun h => by cases h.1),notIndexed rfl rfl,scanStep rfl,fresh,.recovery rfl (.reconcile fresh),
    indexStep.append (.cons extendStep (.cons publishStep (.nil _)))⟩

private def inputs : RecoveryInputs cp where
  good := by constructor <;> intro i <;> exact Fin.elim0 i
  owners := by constructor <;> intro i <;> exact Fin.elim0 i
  names := by
    refine ⟨Fin.elim0,fun _ => false,?_,?_,?_,?_,?_,?_,?_⟩ <;> intro i <;> exact Fin.elim0 i
  old := fun i => Fin.elim0 i
  pending := rfl
  admitted := rfl
  valid := by intro e h; cases h
  sorted := .nil
  fresh := by intro e h; cases h
  window := .inl rfl

theorem scan_progress_from_slot_three :
    ∃ q, Path (ProdStep cfg) beforeSettlement q ∧ MainClear (project q) ∧ q.taskIndex.rebuilding = false := by
  obtain ⟨q,_,path,_,_,clean,_,visible,_⟩ :=
    recovery_worker_progress (cfg := cfg) (p := invalid) inputs
      (prod_step_refines_unified beforeSettlement_wf .invalidateIndex).1 rfl
  exact ⟨q,.cons .invalidateIndex path,clean,visible⟩

end

def audited : List Lean.Name :=
  [ ``scan_covers_active_journal, ``stale_clean_scan, ``scan_progress_from_slot_three,
    ``partial_replay_blocks_publication, ``confirmation_retry, ``delayed_index_publication,
    ``online_import_resets, ``partition_recovery_resets, ``reachable_renewals, ``no_early_group_expiry, ``no_early_target_expiry,
    ``reachable_group_target_expiry, ``recovery_protects_leases, ``http_subscribe_same_window,
    ``event_order_and_reopen_reset, ``events_in_order, ``retention_reset, ``named_project_lookup ]

end KanderFormal.Proofs.UnifiedWorkflowRefinement.LeaseChecks
