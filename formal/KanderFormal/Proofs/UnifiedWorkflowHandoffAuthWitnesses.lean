import KanderFormal.Proofs.UnifiedWorkflowHandoffOrders

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow TaskBoard StartOrderWorkerProgress

private def haConfig (cfg : UnifiedConfig) : UnifiedConfig :=
  { cfg with
    control := { cfg.control with handoff := fun _ => 2, ledgerParams := fun _ => 8 }
    startOrderParams := fun _ => 2 }

private def haSlot (id : Nat) (branch : String) : MemberSlot :=
  { taskID := id, goal := .deliver, card := ⟨1, true, 0, false⟩, claim := ⟨false, 0, 0, false⟩,
    delivery := ⟨0, 0, 0, 0, false⟩, cardRev := 1, cycleBound := false, receiptGen := none,
    receiptMemberGen := none, archivedRecord := none, doneResult := none, git := ⟨branch, "v2"⟩ }

private def haClaim1 : ServerClaim.Cl := ⟨true, 2, 1, true⟩
private def haClaimRel1 : ServerClaim.Cl := ⟨false, 4, 1, true⟩
private def haPred0 : MemberSlot := haSlot 1 "task-pred"
private def haPredLinked : MemberSlot := { haPred0 with handoffTo := some 2, cardRev := 2 }
private def haPredClaimed : MemberSlot := { haPredLinked with card := ⟨2, true, 0, false⟩, claim := haClaim1, cardRev := 3 }
private def haPredHandedOff : MemberSlot := { haPredClaimed with card := ⟨7, true, 0, false⟩, claim := haClaimRel1, cardRev := 4 }
private def haSucc0 : MemberSlot := haSlot 2 "task-succ"
private def haOther0 : MemberSlot := haSlot 3 "task-other"
private def haBoard0 : BoardState := ⟨⟨4⟩, [haPred0, haSucc0, haOther0], []⟩
private def haOrdPending : StartOrderWorkerProgress.JointState := { initJoint with ord := ⟨1, 0⟩ }

private def haHC0 : HandoffContract.HC := HandoffContract.initHC
private def haHC1 : HandoffContract.HC := { haHC0 with predPhase := 2, frozen := true, predGen := 1, predHeld := true }
private def haHC2 : HandoffContract.HC := { haHC1 with authStatus := 1, authContractMatch := true }
private def haHC3 : HandoffContract.HC := { haHC2 with predPhase := 3, predHeld := false, handoffRecorded := true, handoffGen := 1, intentState := 1 }
private def haHC4 : HandoffContract.HC := { haHC3 with stopWriteConfirmed := true, stopWriteFresh := true }
private def haHC5 : HandoffContract.HC := { haHC4 with intentState := 2 }
private def haHC3NoAuth : HandoffContract.HC := { haHC1 with predPhase := 3, predHeld := false, handoffRecorded := true, handoffGen := 1 }
private def haHC4NoAuth : HandoffContract.HC := { haHC3NoAuth with stopWriteConfirmed := true, stopWriteFresh := true }

private theorem ha_hc_claimHead :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc haHC0)
      ⟨"claimHead", [boolV true, boolV true, boolV true]⟩ = some (HandoffContract.enc haHC1) := by decide
private theorem ha_hc_grantAuth :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc haHC1)
      ⟨"grantAuth", [boolV false, boolV true, boolV true, boolV true]⟩ = some (HandoffContract.enc haHC2) := by decide
private theorem ha_hc_commitHandoff :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc haHC2)
      ⟨"commitHandoff", [natV 1, boolV true, boolV true, boolV true]⟩ = some (HandoffContract.enc haHC3) := by decide
private theorem ha_hc_commitHandoff_noAuth :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc haHC1)
      ⟨"commitHandoff", [natV 1, boolV true, boolV true, boolV true]⟩ = some (HandoffContract.enc haHC3NoAuth) := by decide
private theorem ha_hc_stopWrite :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc haHC3)
      ⟨"confirmStopWrite", [boolV true, boolV true]⟩ = some (HandoffContract.enc haHC4) := by decide
private theorem ha_hc_stopWrite_noAuth :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc haHC3NoAuth)
      ⟨"confirmStopWrite", [boolV true, boolV true]⟩ = some (HandoffContract.enc haHC4NoAuth) := by decide
private theorem ha_hc_orderSucc :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc haHC4)
      ⟨"orderSuccessor", [boolV true, boolV true]⟩ = some (HandoffContract.enc haHC5) := by decide
private theorem ha_hc_order_noAuth_ne (p : Params) (sh auto : Bool) (s : State)
    (h : step HandoffContract.M p (HandoffContract.enc haHC4NoAuth)
      ⟨"orderSuccessor", [boolV sh, boolV auto]⟩ = some s) :
    lookup "intentState" s ≠ some (enumV 2) := by
  cases sh <;> cases auto
  · cases h
  · cases h
  · have hEq : step HandoffContract.M p (HandoffContract.enc haHC4NoAuth)
        ⟨"orderSuccessor", [boolV true, boolV false]⟩ = some (HandoffContract.enc haHC4NoAuth) := rfl
    rw [hEq] at h; rw [← Option.some.inj h]; decide
  · cases h
private theorem ha_sc_claim :
    step ServerClaim.M (fun _ => 4) (ServerClaim.enc haPred0.claim) ⟨"claim", [boolV true]⟩ =
      some (ServerClaim.enc haClaim1) := by decide
private theorem ha_sc_leave :
    step ServerClaim.M (fun _ => 4) (ServerClaim.enc haClaim1)
      ⟨"leave", [natV 1, natV 1, boolV false]⟩ = some (ServerClaim.enc haClaimRel1) := by decide
private theorem ha_so_create :
    step StartOrder.M (fun _ => 2) (StartOrder.enc ⟨0, 0⟩) ⟨"create", []⟩ = some (StartOrder.enc ⟨1, 0⟩) := by decide
private theorem ha_so_no_supersede0 :
    step StartOrder.M (fun _ => 2) (StartOrder.enc ⟨0, 0⟩) ⟨"supersede", [natV 1]⟩ = none := by decide
private theorem ha_step_create (auth : UserAuthorization) : JointStep (fun _ => 2) auth initJoint haOrdPending :=
  .createOrder (by decide) ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

private theorem haBoard0_inv : BoardInv haBoard0 := by
  refine ⟨by decide, ?_⟩
  intro m hm
  simp only [haBoard0, List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl <;>
    exact ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide,
      fun _ => ⟨rfl, rfl⟩, (fun h => by cases h), (fun h => by cases h),
      fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private theorem haPredClaimed_inv : SlotInv haBoard0 haPredClaimed :=
  ⟨by decide, by decide, by decide, by decide, (fun h => by cases h), fun _ => by decide,
    by decide, fun _ => ⟨rfl, rfl⟩, (fun h => by cases h), (fun h => by cases h),
    fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private theorem haPredHandedOff_inv : SlotInv haBoard0 haPredHandedOff :=
  ⟨by decide, by decide, by decide, by decide, (fun h => by cases h), (fun h => by cases h),
    by decide, fun _ => ⟨rfl, rfl⟩, (fun h => by cases h), (fun h => by cases h),
    fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private def haProd0 (cfg : UnifiedConfig) : ProdState where
  boardFiles := { reviewPub := ReviewPublicationProgress.initialPub fun _ => ⟨1, haPred0.claim, 1, 1⟩
                  reviewPlan := none, reviewFlow := WorkflowProgress.initial [.deliver], reviews := []
                  ledger := ⟨some "active", 0, fun _ => none, fun _ => none, []⟩
                  anchor := ⟨1, 1, true, 1, false, none⟩, issueSys := none }
  controlFiles := { board := haBoard0, claimExpiresAt := fun _ => 100
                    target := TargetRewriteProgress.initialWorld 10 1 0
                    control := servingControlPlane (haConfig cfg).control 0 (fun _ => 0)
                    targetExpiresAt := 100, projectName := "kander", projectOpen := true }
  taskIndex := ⟨authoritativeTaskRows (fun _ => 100) haBoard0, 0⟩
  localJournals := { startOrder := initJoint, workerReq := WorkerRequestProgress.initJoint
                     eventLogCursor := 0, eventRetentionFloor := 0, eventEpoch := 1, eventAt := fun _ => .postProjects }
  env := ⟨0, true, 90⟩

private theorem haProd0_wf (cfg : UnifiedConfig) : ProdWellFormed (haConfig cfg) (haProd0 cfg) :=
  ⟨⟨haBoard0_inv, initialPub_inv _, TargetRewriteProgress.initialWorld_inv _ _ _ _ _, .nil _,
    fun _ => init_joint_inv _, init_joint_inv _, FiniteRequests.empty (fun _ => rfl), fun _ => .nil _,
    WorkerRequestProgress.init_joint_inv _ _ _ _, servingControlPlane_inv (haConfig cfg).control 0 (fun _ => 0),
    by intro _ h; cases h⟩,
   NoBindings.aligned (NoBindings.init (fun _ => rfl)), rfl, Nat.le_refl 0⟩

private structure HaEnvInv (p : ProdState) : Prop where
  now0 : p.env.now = 0
  ttl90 : p.env.leaseTTL = 90
  expPos : ∀ m ∈ p.controlFiles.board.members, m.claim.held = true → 0 < p.controlFiles.claimExpiresAt m.taskID

private theorem ha_find_unique_3 {a b c : MemberSlot}
    (h1 : a.taskID = 1) (h2 : b.taskID = 2) (h3 : c.taskID = 3) :
    ∀ m ∈ [a, b, c], [a, b, c].find? (·.taskID == m.taskID) = some m := by
  intro m hm; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl <;> simp [h1, h2, h3]

private theorem ha_lift {cfg : UnifiedConfig} {p : ProdState} {u : UnifiedState} (u' : UnifiedState)
    (entry : ProdWriteEntry) (hProj : project p = u) (hEnv : HaEnvInv p)
    (neRenew : entry ≠ .postTaskRenew)
    (neAns : entry ≠ .postTaskRequestAnswer ∧ entry ≠ .loopWorkerServe)
    (neReopen : entry ≠ .loopStartupOpenReopen)
    (hTgt : u'.target.srv = u.target.srv)
    (hUnique : ∀ m ∈ u'.board.members, u'.board.members.find? (·.taskID == m.taskID) = some m)
    (hStep : UnifiedStep cfg u u') (hAllows : entryAllows entry u u') :
    ∃ q, ProdStep cfg p q ∧ project q = u' ∧ HaEnvInv q := by
  have hLease : LeaseWriteReady p u' := by
    refine ⟨fun m hm hHeld _ _ => ?_,
      fun _ _ ne => (ne ((congrArg (fun x => x.target.srv) hProj).trans hTgt.symm)).elim⟩
    rw [hEnv.now0]; exact hEnv.expPos m hm hHeld
  have hp : ProdStep cfg p (applyUnifiedToProd p none u' entry) :=
    .execUnified entry none (request := none) (hProj.symm ▸ hStep) (hProj.symm ▸ hAllows)
      ⟨fun h => (neRenew h).elim, fun _ h => by cases h⟩ hLease (AnswerGate.other neAns)
  refine ⟨applyUnifiedToProd p none u' entry, hp, rfl, ⟨hEnv.now0, hEnv.ttl90, ?_⟩⟩
  have hNotServe : (entry == .loopWorkerServe) = false := beq_false_of_ne neAns.2
  have hNoRefresh : leaseRefresh p u' entry = false := by
    cases entry <;> first | rfl | exact (neReopen rfl).elim
  intro m hm hHeld
  dsimp only [applyUnifiedToProd] at hm ⊢
  rw [hNotServe, hNoRefresh, hEnv.now0, hEnv.ttl90]
  simp only [Bool.false_eq_true, ↓reduceIte, updateClaimExpiry, hUnique m hm, hHeld, Bool.not_true]
  cases hf : p.controlFiles.board.members.find? (fun x => x.taskID == m.taskID) with
  | none => simp
  | some prev =>
    cases hph : prev.claim.held with
    | false => simp [hph]
    | true =>
      by_cases hgen : m.claim.gen != prev.claim.gen
      · simp [hgen]
      · simp only [hph, hgen, Bool.not_true, Bool.or_false, Bool.false_or, Bool.false_eq_true,
          Bool.false_and, ↓reduceIte]
        have hMem := List.mem_of_find?_eq_some hf
        have hIdEq := beq_iff_eq.mp (List.find?_eq_some_iff_append.mp hf).1
        rw [← hIdEq]; exact hEnv.expPos prev hMem hph

private theorem ha_no_edge0 {mt : BoardState} (hMem : mt.members = [haPred0, haSucc0, haOther0]) :
    ∀ a b, ¬ mt.hasHandoffEdge a b := by
  rintro a b ⟨_, ⟨m, hm, _, hTo⟩, _⟩
  rw [hMem] at hm; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl <;> cases hTo

private theorem ha_has_edge_12 {mt : BoardState} {a : MemberSlot}
    (hMem : mt.members = [a, haSucc0, haOther0]) (hId : a.taskID = 1) (hTo : a.handoffTo = some 2) :
    mt.hasHandoffEdge 1 2 :=
  ⟨by decide, ⟨a, by rw [hMem]; simp, hId, hTo⟩, ⟨haSucc0, by rw [hMem]; simp, rfl⟩⟩

private theorem ha_not_succ_1 {mt : BoardState} {a : MemberSlot}
    (hMem : mt.members = [a, haSucc0, haOther0]) (hTo : a.handoffTo = some 2) :
    ¬ mt.isHandoffSucc 1 := by
  rintro ⟨p, _, ⟨m, hm, _, hmTo⟩, _⟩
  rw [hMem] at hm; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl
  · rw [hTo] at hmTo; cases hmTo
  · cases hmTo
  · cases hmTo

private def haAuthLinked2 : HandoffAuthBinding := ⟨2, some 1, none, 1⟩
private def haAuthStandalone2 : HandoffAuthBinding := ⟨2, none, none, 1⟩

private theorem ha_auth_linked2_matches {mt : BoardState} {a : MemberSlot}
    (hMem : mt.members = [a, haSucc0, haOther0]) (hId : a.taskID = 1) (hTo : a.handoffTo = some 2) :
    mt.authBindingMatches haAuthLinked2 :=
  ⟨haSucc0, by rw [hMem]; simp, rfl, rfl, rfl, ha_has_edge_12 hMem hId hTo⟩

theorem witness_pre_claim_auth_handoff_pending_and_auto_order (cfg : UnifiedConfig) :
    let c := haConfig cfg
    let p0 := haProd0 cfg
    ∃ pLinked pAuthed pClaimed pHandoff pStopWrite pOrdered,
      ProdWellFormed c p0 ∧
      ProdStep c p0 pLinked ∧ entryAllows .putTaskDocument (project p0) (project pLinked) ∧
      ProdStep c pLinked pAuthed ∧ entryAllows .postStartAuthorizations (project pLinked) (project pAuthed) ∧
      (project pAuthed).control.handoffActiveEdge = none ∧
      (project pAuthed).control.handoffAuths = [haAuthLinked2] ∧
      ProdStep c pAuthed pClaimed ∧ entryAllows .postTaskClaim (project pAuthed) (project pClaimed) ∧
      ProdStep c pClaimed pHandoff ∧ entryAllows .postTaskHandoff (project pClaimed) (project pHandoff) ∧
      lookup "intentState" (project pHandoff).control.handoff = some (enumV 1) ∧
      ProdStep c pHandoff pStopWrite ∧ entryAllows .postTaskHandoffStopWrite (project pHandoff) (project pStopWrite) ∧
      ProdStep c pStopWrite pOrdered ∧ entryAllows .postStartOrders (project pStopWrite) (project pOrdered) ∧
      (taskOrder (project pOrdered).control (project pOrdered).startOrder 2).ord = ⟨1, 0⟩ ∧
      lookup "intentState" (project pOrdered).control.handoff = some (enumV 2) ∧
      ProdWellFormed c pOrdered := by
  intro c p0
  have hWf0 := haProd0_wf cfg
  have hEnv0 : HaEnvInv p0 := ⟨rfl, rfl, fun _ _ _ => by simp [p0, haProd0]⟩
  have hReady0 : WritesReady (project p0).control :=
    ⟨servingControlPlane_ready c.control 0 (fun _ => 0),
     servingControlPlane_policyBindingReady c.control 0 (fun _ => 0)⟩
  let u0 := project p0
  let xLink : HandoffLinkEdit u0 := {
    index := 0, pred := haPred0, succ := haSucc0, slot := rfl
    succMem := by change haSucc0 ∈ [haPred0, haSucc0, haOther0]; simp
    distinct := by show (1 : Nat) ≠ 2; decide
    predTodo := rfl, predUnclaimed := rfl, succTodo := rfl, notFrozen := rfl, noPredLink := rfl
    noExistingIncoming := fun ⟨p, hp⟩ => ha_no_edge0 rfl p 2 hp
    noTwoCycle := by decide
    noOpenSuccOrder := ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩ }
  let u1 := xLink.apply
  have hAllow1 : entryAllows .putTaskDocument u0 u1 := .inr (.inr (.inl ⟨xLink, rfl⟩))
  obtain ⟨p1, hp1, hP1, hEnv1⟩ :=
    ha_lift u1 .putTaskDocument rfl hEnv0 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) (.linkHandoffEdge xLink hReady0 rfl) hAllow1

  let xGrant : HandoffGrantAuth c u1 := {
    bindings := [haAuthLinked2], nonEmpty := by decide
    allMatch := fun b hb => by rcases List.mem_singleton.mp hb with rfl; exact ha_auth_linked2_matches rfl rfl rfl
    handoff := u1.control.handoff
    effect := .inr ⟨(fun _ _ _ h => by cases h), rfl⟩ }
  let u2 := xGrant.apply
  have hAllow2 : entryAllows .postStartAuthorizations u1 u2 := ⟨c, xGrant, rfl⟩
  obtain ⟨p2, hp2, hP2, hEnv2⟩ :=
    ha_lift u2 .postStartAuthorizations hP1 hEnv1 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) (.handoffGrantAuth xGrant hReady0) hAllow2

  let wHead : TaskWrite c u2 := {
    kind := .claim, index := 0, m := haPredLinked, n := haPredClaimed
    event := ⟨"claim", [boolV true]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc haHC1
    selected := rfl, active := .inl rfl, id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl⟩, lease := ha_sc_claim, card := .inr (by decide)
    contract := .head (ha_has_edge_12 rfl rfl rfl) (ha_not_succ_1 rfl rfl) (.inl rfl) rfl rfl true true true ha_hc_claimHead
    valid := { haPredClaimed_inv with } }
  let u3 := wHead.apply
  have hAllow3 : entryAllows .postTaskClaim u2 u3 :=
    .inl ⟨c, wHead, rfl, by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide, rfl⟩
  obtain ⟨p3, hp3, hP3, hEnv3⟩ :=
    ha_lift u3 .postTaskClaim hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl)
      (.taskWrite wHead (by show TaskMutation.claim ≠ .handoff; decide)
        (fun _ => ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩) hReady0 (fun h => by cases h.1) rfl)
      hAllow3

  let wCommit : TaskWrite c u3 := {
    kind := .handoff, index := 0, m := haPredClaimed, n := haPredHandedOff
    event := ⟨"leave", [natV 1, natV 1, boolV false]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc haHC3
    selected := rfl, active := .inr (.inl rfl), id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl, rfl⟩, lease := ha_sc_leave, card := .inr (by decide)
    contract := .firstWithAuth (ha_has_edge_12 rfl rfl rfl) rfl rfl rfl
      (by decide : lookup "authStatus" (HandoffContract.enc haHC1) = some (enumV 0))
      ha_hc_grantAuth true true true ha_hc_commitHandoff
    valid := { haPredHandedOff_inv with } }
  let xCommit : HandoffCommit c u3 := {
    pred := 1, succ := 2, edge := ha_has_edge_12 rfl rfl rfl, activeEdge := rfl, write := wCommit
    authTargetMatch := ⟨fun _ => ⟨⟨haAuthLinked2, List.mem_cons_self, rfl, rfl, ha_auth_linked2_matches rfl rfl rfl⟩,
      .inl (by decide : lookup "authStatus" (HandoffContract.enc haHC1) = some (enumV 0))⟩,
      fun _ => (by decide : lookup "intentState" (HandoffContract.enc haHC3) = some (enumV 1))⟩
    isPred := rfl, isHandoff := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    succTodo := ⟨haSucc0, by change haSucc0 ∈ [haPredClaimed, haSucc0, haOther0]; simp, rfl, rfl⟩
    nextOrder := initJoint, orderEffect := .noneApplicable (fun h => by cases h.1) ha_so_no_supersede0 }
  let u4 := xCommit.apply
  have hAllow4 : entryAllows .postTaskHandoff u3 u4 := .inl ⟨c, xCommit, rfl⟩
  obtain ⟨p4, hp4, hP4, hEnv4⟩ :=
    ha_lift u4 .postTaskHandoff hP3 hEnv3 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) (.handoffCommit xCommit hReady0 rfl) hAllow4

  let u5 : UnifiedState := { u4 with control := { u4.control with handoff := HandoffContract.enc haHC4 } }
  have hStep5 : UnifiedStep c u4 u5 := .stepControl (.handoffStandalone hReady0.1 hReady0.2 (.inl rfl) ha_hc_stopWrite)
  have hAllow5 : entryAllows .postTaskHandoffStopWrite u4 u5 := ⟨c.control.handoff, _, _, ha_hc_stopWrite, rfl, rfl⟩
  obtain ⟨p5, hp5, hP5, hEnv5⟩ :=
    ha_lift u5 .postTaskHandoffStopWrite hP4 hEnv4 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) hStep5 hAllow5

  let xOrder : HandoffOrderCreate c u5 := {
    pred := 1, succ := 2, edge := ha_has_edge_12 rfl rfl rfl, activeEdge := rfl
    predHandedOff := ⟨haPredHandedOff, by change haPredHandedOff ∈ [haPredHandedOff, haSucc0, haOther0]; simp, rfl, rfl⟩
    taskID := 2, isSucc := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    target := ⟨haSucc0, by change haSucc0 ∈ [haPredHandedOff, haSucc0, haOther0]; simp, rfl, rfl, rfl, rfl⟩
    sameHost := true, auto := true, autoAuth := fun _ => ⟨haAuthLinked2, List.mem_cons_self, rfl, rfl, ha_auth_linked2_matches rfl rfl rfl⟩
    handoff := HandoffContract.enc haHC5, contract := ha_hc_orderSucc
    nextOrder := haOrdPending, order := .fresh (ha_step_create c.startOrderAuth) ha_so_create rfl, unbound := rfl }
  let u6 := xOrder.apply
  have hAllow6 : entryAllows .postStartOrders u5 u6 := .inr (.inr ⟨c, xOrder, rfl⟩)
  obtain ⟨p6, hp6, hP6, _⟩ :=
    ha_lift u6 .postStartOrders hP5 hEnv5 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) (.handoffOrderCreate xOrder hReady0) hAllow6

  have fullPath : WorkflowProgress.Path (ProdStep c) p0 p6 :=
    .cons hp1 (.cons hp2 (.cons hp3 (.cons hp4 (.cons hp5 (.cons hp6 (.nil _))))))
  refine ⟨p1, p2, p3, p4, p5, p6, hWf0, hp1, hP1.symm ▸ hAllow1, hp2, hP1.symm ▸ hP2.symm ▸ hAllow2,
    by rw [hP2]; rfl, by rw [hP2]; rfl, hp3, hP2.symm ▸ hP3.symm ▸ hAllow3,
    hp4, hP3.symm ▸ hP4.symm ▸ hAllow4,
    by rw [hP4]; exact (by decide : lookup "intentState" (HandoffContract.enc haHC3) = some (enumV 1)),
    hp5, hP4.symm ▸ hP5.symm ▸ hAllow5, hp6, hP5.symm ▸ hP6.symm ▸ hAllow6,
    by rw [hP6]; rfl,
    by rw [hP6]; exact (by decide : lookup "intentState" (HandoffContract.enc haHC5) = some (enumV 2)),
    (prod_refines_unified_terminal_path fullPath hWf0).1⟩

theorem witness_standalone_auth_then_link_refuses_intent_and_auto_order (cfg : UnifiedConfig) :
    let c := haConfig cfg
    let p0 := haProd0 cfg
    ∃ pAuthed pLinked pClaimed pHandoff pStopWrite,
      ProdWellFormed c p0 ∧
      ProdStep c p0 pAuthed ∧ entryAllows .postStartAuthorizations (project p0) (project pAuthed) ∧
      (project pAuthed).control.handoffAuths = [haAuthStandalone2] ∧
      ProdStep c pAuthed pLinked ∧ entryAllows .putTaskDocument (project pAuthed) (project pLinked) ∧
      ProdStep c pLinked pClaimed ∧ entryAllows .postTaskClaim (project pLinked) (project pClaimed) ∧
      (∀ x : HandoffCommit c (project pClaimed), lookup "intentState" x.write.handoff ≠ some (enumV 1)) ∧
      ProdStep c pClaimed pHandoff ∧ entryAllows .postTaskHandoff (project pClaimed) (project pHandoff) ∧
      lookup "intentState" (project pHandoff).control.handoff = some (enumV 0) ∧
      ProdStep c pHandoff pStopWrite ∧ entryAllows .postTaskHandoffStopWrite (project pHandoff) (project pStopWrite) ∧
      lookup "intentState" (project pStopWrite).control.handoff = some (enumV 0) ∧
      (∀ v, v ≠ project pStopWrite → ¬ entryAllows .postHandoffIntents (project pStopWrite) v) ∧
      (∀ x : HandoffOrderCreate c (project pStopWrite), x.auto = true → False) ∧
      (∀ v, lookup "intentState" v.control.handoff = some (enumV 2) →
        ¬ entryAllows .postStartOrders (project pStopWrite) v) ∧
      ProdWellFormed c pStopWrite := by
  intro c p0
  have hWf0 := haProd0_wf cfg
  have hEnv0 : HaEnvInv p0 := ⟨rfl, rfl, fun _ _ _ => by simp [p0, haProd0]⟩
  have hReady0 : WritesReady (project p0).control :=
    ⟨servingControlPlane_ready c.control 0 (fun _ => 0),
     servingControlPlane_policyBindingReady c.control 0 (fun _ => 0)⟩
  let u0 := project p0

  let xGrant : HandoffGrantAuth c u0 := {
    bindings := [haAuthStandalone2], nonEmpty := by decide
    allMatch := fun b hb => by
      rcases List.mem_singleton.mp hb with rfl
      exact ⟨haSucc0, by change haSucc0 ∈ [haPred0, haSucc0, haOther0]; simp, rfl, rfl, rfl,
        fun ⟨p, hp⟩ => ha_no_edge0 rfl p 2 hp⟩
    handoff := u0.control.handoff
    effect := .inr ⟨(fun _ _ _ h => by cases h), rfl⟩ }
  let u1 := xGrant.apply
  have hAllow1 : entryAllows .postStartAuthorizations u0 u1 := ⟨c, xGrant, rfl⟩
  obtain ⟨p1, hp1, hP1, hEnv1⟩ :=
    ha_lift u1 .postStartAuthorizations rfl hEnv0 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) (.handoffGrantAuth xGrant hReady0) hAllow1

  let xLink : HandoffLinkEdit u1 := {
    index := 0, pred := haPred0, succ := haSucc0, slot := rfl
    succMem := by change haSucc0 ∈ [haPred0, haSucc0, haOther0]; simp
    distinct := by show (1 : Nat) ≠ 2; decide
    predTodo := rfl, predUnclaimed := rfl, succTodo := rfl, notFrozen := rfl, noPredLink := rfl
    noExistingIncoming := fun ⟨p, hp⟩ => ha_no_edge0 rfl p 2 hp
    noTwoCycle := by decide
    noOpenSuccOrder := ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩ }
  let u2 := xLink.apply
  have hAllow2 : entryAllows .putTaskDocument u1 u2 := .inr (.inr (.inl ⟨xLink, rfl⟩))
  obtain ⟨p2, hp2, hP2, hEnv2⟩ :=
    ha_lift u2 .putTaskDocument hP1 hEnv1 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) (.linkHandoffEdge xLink hReady0 rfl) hAllow2

  let wHead : TaskWrite c u2 := {
    kind := .claim, index := 0, m := haPredLinked, n := haPredClaimed
    event := ⟨"claim", [boolV true]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc haHC1
    selected := rfl, active := .inl rfl, id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl⟩, lease := ha_sc_claim, card := .inr (by decide)
    contract := .head (ha_has_edge_12 rfl rfl rfl) (ha_not_succ_1 rfl rfl) (.inl rfl) rfl rfl true true true ha_hc_claimHead
    valid := { haPredClaimed_inv with } }
  let u3 := wHead.apply
  have hAllow3 : entryAllows .postTaskClaim u2 u3 :=
    .inl ⟨c, wHead, rfl, by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide, rfl⟩
  obtain ⟨p3, hp3, hP3, hEnv3⟩ :=
    ha_lift u3 .postTaskClaim hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl)
      (.taskWrite wHead (by show TaskMutation.claim ≠ .handoff; decide)
        (fun _ => ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩) hReady0 (fun h => by cases h.1) rfl)
      hAllow3

  have hNoMatchAuth : ∀ (mt : BoardState) (ct : ControlPlaneState) (p s : Nat),
      ct.handoffAuths = [haAuthStandalone2] → ¬ mt.hasMatchingAuth ct p s := by
    rintro mt ct p s hAuth ⟨b, hb, _, hInc, _⟩
    rw [hAuth] at hb
    rcases List.mem_singleton.mp hb with rfl
    cases hInc

  have hCommitNoPending : ∀ x : HandoffCommit c (project p3), lookup "intentState" x.write.handoff ≠ some (enumV 1) := by
    rw [hP3]; intro x
    exact handoffCommit_unmatched_auth_no_pending x (hNoMatchAuth _ _ _ _ rfl)

  let wCommit : TaskWrite c u3 := {
    kind := .handoff, index := 0, m := haPredClaimed, n := haPredHandedOff
    event := ⟨"leave", [natV 1, natV 1, boolV false]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc haHC3NoAuth
    selected := rfl, active := .inr (.inl rfl), id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl, rfl⟩, lease := ha_sc_leave, card := .inr (by decide)
    contract := .first (ha_has_edge_12 rfl rfl rfl) rfl rfl rfl true true true ha_hc_commitHandoff_noAuth
    valid := { haPredHandedOff_inv with } }
  let xCommit : HandoffCommit c u3 := {
    pred := 1, succ := 2, edge := ha_has_edge_12 rfl rfl rfl, activeEdge := rfl, write := wCommit
    authTargetMatch := ⟨(fun h => by
      change lookup "intentState" (HandoffContract.enc haHC3NoAuth) = some (enumV 1) at h
      have h0 : lookup "intentState" (HandoffContract.enc haHC3NoAuth) = some (enumV 0) := by decide
      rw [h0] at h; cases h),
      (fun ⟨hm, _⟩ => (hNoMatchAuth _ _ _ _ rfl hm).elim)⟩
    isPred := rfl, isHandoff := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    succTodo := ⟨haSucc0, by change haSucc0 ∈ [haPredClaimed, haSucc0, haOther0]; simp, rfl, rfl⟩
    nextOrder := initJoint, orderEffect := .noneApplicable (fun h => by cases h.1) ha_so_no_supersede0 }
  let u4 := xCommit.apply
  have hAllow4 : entryAllows .postTaskHandoff u3 u4 := .inl ⟨c, xCommit, rfl⟩
  obtain ⟨p4, hp4, hP4, hEnv4⟩ :=
    ha_lift u4 .postTaskHandoff hP3 hEnv3 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) (.handoffCommit xCommit hReady0 rfl) hAllow4

  let u5 : UnifiedState := { u4 with control := { u4.control with handoff := HandoffContract.enc haHC4NoAuth } }
  have hStep5 : UnifiedStep c u4 u5 := .stepControl (.handoffStandalone hReady0.1 hReady0.2 (.inl rfl) ha_hc_stopWrite_noAuth)
  have hAllow5 : entryAllows .postTaskHandoffStopWrite u4 u5 := ⟨c.control.handoff, _, _, ha_hc_stopWrite_noAuth, rfl, rfl⟩
  obtain ⟨p5, hp5, hP5, _⟩ :=
    ha_lift u5 .postTaskHandoffStopWrite hP4 hEnv4 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) hStep5 hAllow5

  have hRefuseReconcile : ∀ v, v ≠ project p5 → ¬ entryAllows .postHandoffIntents (project p5) v := by
    rw [hP5]; intro v hNe hAllow
    rcases hAllow with rfl | ⟨_, x, rfl⟩
    · exact hNe rfl
    · exact handoffReconcileIntent_rejects_unmatched_auth x (hNoMatchAuth _ _ _ _ rfl)

  have hRefuseAuto : ∀ x : HandoffOrderCreate c (project p5), x.auto = true → False := by
    rw [hP5]; intro x hAuto
    exact handoffOrderCreate_rejects_wrong_card x (.inr (.inr ⟨hAuto, hNoMatchAuth _ _ _ _ rfl⟩))

  have hRefuseRoute : ∀ v, lookup "intentState" v.control.handoff = some (enumV 2) →
      ¬ entryAllows .postStartOrders (project p5) v := by
    rw [hP5]; intro v hInt hAllow
    rcases hAllow with ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, x, rfl⟩
    · have h0 : lookup "intentState" (HandoffContract.enc haHC4NoAuth) = some (enumV 0) := by decide
      simp only [bumpOrderSeq, putOrder] at hInt
      change lookup "intentState" (HandoffContract.enc haHC4NoAuth) = some (enumV 2) at hInt; rw [h0] at hInt; cases hInt
    · have h0 : lookup "intentState" (HandoffContract.enc haHC4NoAuth) = some (enumV 0) := by decide
      simp only [restartOrder, bumpOrderSeq, putOrder] at hInt
      change lookup "intentState" (HandoffContract.enc haHC4NoAuth) = some (enumV 2) at hInt; rw [h0] at hInt; cases hInt
    · exact ha_hc_order_noAuth_ne _ x.sameHost x.auto x.handoff x.contract hInt

  have fullPath : WorkflowProgress.Path (ProdStep c) p0 p5 :=
    .cons hp1 (.cons hp2 (.cons hp3 (.cons hp4 (.cons hp5 (.nil _)))))
  refine ⟨p1, p2, p3, p4, p5, hWf0, hp1, hP1.symm ▸ hAllow1, by rw [hP1]; rfl,
    hp2, hP1.symm ▸ hP2.symm ▸ hAllow2, hp3, hP2.symm ▸ hP3.symm ▸ hAllow3,
    hCommitNoPending, hp4, hP3.symm ▸ hP4.symm ▸ hAllow4,
    by rw [hP4]; exact (by decide : lookup "intentState" (HandoffContract.enc haHC3NoAuth) = some (enumV 0)),
    hp5, hP4.symm ▸ hP5.symm ▸ hAllow5,
    by rw [hP5]; exact (by decide : lookup "intentState" (HandoffContract.enc haHC4NoAuth) = some (enumV 0)),
    hRefuseReconcile, hRefuseAuto, hRefuseRoute,
    (prod_refines_unified_terminal_path fullPath hWf0).1⟩

end KanderFormal.Proofs.UnifiedWorkflowRefinement
