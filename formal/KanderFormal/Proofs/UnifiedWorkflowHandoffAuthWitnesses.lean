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
private def haSuccLines0 : List String :=
  ["- INTEGRATION_TARGET: v2", "## GOAL", "B", "## ACCEPTANCE_CRITERIA", "- [ ] c1", "## IMPLEMENTATION", "n0"]

private def haPred0 : MemberSlot := haSlot 1 "task-pred"
private def haPredLinked : MemberSlot := { haPred0 with handoffTo := some 2, cardRev := 2, specLines := setHandoffToLine haPred0.specLines 2 }
private def haPredClaimed : MemberSlot := { haPredLinked with card := ⟨2, true, 0, false⟩, claim := haClaim1, cardRev := 3 }
private def haPredHandedOff : MemberSlot := { haPredClaimed with card := ⟨7, true, 0, false⟩, claim := haClaimRel1, cardRev := 4 }
private def haSucc0 : MemberSlot := { haSlot 2 "task-succ" with specLines := haSuccLines0 }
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

private def haAuthLinked2 : HandoffAuthBinding := ⟨2, some 1, none, haSucc0.contractDigest, "v2"⟩
private def haAuthStandalone2 : HandoffAuthBinding := ⟨2, none, none, haSucc0.contractDigest, "v2"⟩

private theorem ha_auth_linked2_matches {mt : BoardState} {a : MemberSlot}
    (hMem : mt.members = [a, haSucc0, haOther0]) (hId : a.taskID = 1) (hTo : a.handoffTo = some 2) :
    mt.authBindingMatches haAuthLinked2 :=
  ⟨haSucc0, by rw [hMem]; simp, rfl, rfl, rfl, rfl, ha_has_edge_12 hMem hId hTo⟩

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
      exact ⟨haSucc0, by change haSucc0 ∈ [haPred0, haSucc0, haOther0]; simp, rfl, rfl, rfl, rfl,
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

private def haSuccLinesDrift : List String :=
  ["- INTEGRATION_TARGET: v2", "## GOAL", "B", "## ACCEPTANCE_CRITERIA", "- [ ] c2", "## IMPLEMENTATION", "n0"]

private def haSuccLinesNote : List String :=
  ["- INTEGRATION_TARGET: v2", "## GOAL", "B", "## ACCEPTANCE_CRITERIA", "- [ ] c1", "## IMPLEMENTATION", "n1"]

private def haSuccBodyDrift : BoardText := ⟨haSuccLinesDrift, false, none⟩
private def haSuccBodyNote : BoardText := ⟨haSuccLinesNote, false, none⟩

private def haSuccDriftEdit : SpecEdit := {
  key := 1, scope := 1, taskID := 2, expected := 1, generation := 0, tokenGen := 0, holderTask := 0,
  git := ⟨"task-succ", "v2"⟩, digest := haSuccBodyDrift.original, received := haSuccBodyDrift.original,
  body := haSuccBodyDrift, path := "spec.md", decision := "DEC-DRIFT" }

private def haSuccDriftEditNoDecision : SpecEdit := { haSuccDriftEdit with decision := "" }

private def haSuccNoteEdit : SpecEdit := {
  key := 2, scope := 1, taskID := 2, expected := 1, generation := 0, tokenGen := 0, holderTask := 0,
  git := ⟨"task-succ", "v2"⟩, digest := haSuccBodyNote.original, received := haSuccBodyNote.original,
  body := haSuccBodyNote, path := "spec.md", decision := "" }

private def haSuccDrifted : MemberSlot := haSuccDriftEdit.apply haSucc0
private def haSuccNoted : MemberSlot := haSuccNoteEdit.apply haSucc0

private theorem ha_drift_edit_authorized : haSuccDriftEdit.authorized ⟨4⟩ haSucc0 :=
  SpecEdit.authorized_of_unclaimed rfl rfl rfl (show haSuccBodyDrift.original = haSuccBodyDrift.original from rfl)
    (show haSuccBodyDrift.original = haSuccBodyDrift.original from rfl)
    (by decide) (by decide) (by decide) (by decide)
    (fun h => (h rfl).elim) rfl rfl (by decide) (by decide) (by decide)

private theorem ha_drift_edit_requires_decision : ¬ haSuccDriftEditNoDecision.authorized ⟨4⟩ haSucc0 := by
  intro h
  have hApp := (specEdit_todo_contract_change_requires_decision rfl rfl (by decide) h).1
  have hFalse : haSuccDriftEditNoDecision.approved = false := by decide
  rw [hFalse] at hApp; cases hApp

private theorem ha_note_edit_authorized : haSuccNoteEdit.authorized ⟨4⟩ haSucc0 :=
  SpecEdit.authorized_of_unclaimed rfl rfl rfl (show haSuccBodyNote.original = haSuccBodyNote.original from rfl)
    (show haSuccBodyNote.original = haSuccBodyNote.original from rfl)
    (by decide) (by decide) (by decide) (by decide)
    (fun h => (h rfl).elim) rfl rfl (by decide) (by decide) (by decide)

private theorem ha_has_edge_12_gen {mt : BoardState} {a b : MemberSlot}
    (hMem : mt.members = [a, b, haOther0]) (hIdA : a.taskID = 1) (hToA : a.handoffTo = some 2)
    (hIdB : b.taskID = 2) : mt.hasHandoffEdge 1 2 :=
  ⟨by decide, ⟨a, by rw [hMem]; simp, hIdA, hToA⟩, ⟨b, by rw [hMem]; simp, hIdB⟩⟩

private theorem ha_not_succ_1_gen {mt : BoardState} {a b : MemberSlot}
    (hMem : mt.members = [a, b, haOther0]) (hToA : a.handoffTo = some 2) (hToB : b.handoffTo = none) :
    ¬ mt.isHandoffSucc 1 := by
  rintro ⟨p, _, ⟨m, hm, _, hmTo⟩, _⟩
  rw [hMem] at hm; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl
  · rw [hToA] at hmTo; cases hmTo
  · rw [hToB] at hmTo; cases hmTo
  · cases hmTo

theorem witness_todo_contract_drift_invalidates_auth_vs_valid_controls (cfg : UnifiedConfig) :
    let c := haConfig cfg
    let p0 := haProd0 cfg
    ∃ pLinked pAuthed
      pDrifted pClaimedD pHandoffD pStopWriteD
      pNote pClaimedN pHandoffN pStopWriteN pOrderedN
      pClaimedOk pHandoffOk pStopWriteOk pOrderedOk,
      ProdWellFormed c p0 ∧
      ProdStep c p0 pLinked ∧ entryAllows .putTaskDocument (project p0) (project pLinked) ∧
      ProdStep c pLinked pAuthed ∧ entryAllows .postStartAuthorizations (project pLinked) (project pAuthed) ∧
      (project pAuthed).control.handoffActiveEdge = none ∧
      (project pAuthed).control.handoffAuths = [haAuthLinked2] ∧
      (project pAuthed).board.authBindingMatches haAuthLinked2 ∧
      ¬ haSuccDriftEditNoDecision.authorized ⟨4⟩ haSucc0 ∧
      ProdStep c pAuthed pDrifted ∧ entryAllows .putTaskDocument (project pAuthed) (project pDrifted) ∧
      (project pDrifted).control.handoffAuths = [haAuthLinked2] ∧
      ¬ (project pDrifted).board.authBindingMatches haAuthLinked2 ∧
      ¬ (project pDrifted).board.hasMatchingAuth (project pDrifted).control 1 2 ∧
      ProdStep c pDrifted pClaimedD ∧ entryAllows .postTaskClaim (project pDrifted) (project pClaimedD) ∧
      (∀ v, entryAllows .postTaskHandoff (project pClaimedD) v →
        lookup "intentState" v.control.handoff ≠ some (enumV 1)) ∧
      ProdStep c pClaimedD pHandoffD ∧ entryAllows .postTaskHandoff (project pClaimedD) (project pHandoffD) ∧
      lookup "intentState" (project pHandoffD).control.handoff = some (enumV 0) ∧
      ProdStep c pHandoffD pStopWriteD ∧ entryAllows .postTaskHandoffStopWrite (project pHandoffD) (project pStopWriteD) ∧
      lookup "intentState" (project pStopWriteD).control.handoff = some (enumV 0) ∧
      (∀ v, entryAllows .postHandoffIntents (project pStopWriteD) v → v = project pStopWriteD) ∧
      (∀ cfg' (x : HandoffOrderCreate cfg' (project pStopWriteD)), x.auto = true → False) ∧
      (∀ v, entryAllows .postStartOrders (project pStopWriteD) v →
        lookup "intentState" v.control.handoff ≠ some (enumV 2)) ∧
      (∀ cfg' (x : HandoffClaimOrder cfg' (project pStopWriteD)) sh, x.role = .successor sh true → False) ∧
      ProdWellFormed c pStopWriteD ∧
      ProdStep c pAuthed pNote ∧ entryAllows .putTaskDocument (project pAuthed) (project pNote) ∧
      (project pNote).board.authBindingMatches haAuthLinked2 ∧
      ProdStep c pNote pClaimedN ∧ entryAllows .postTaskClaim (project pNote) (project pClaimedN) ∧
      ProdStep c pClaimedN pHandoffN ∧ entryAllows .postTaskHandoff (project pClaimedN) (project pHandoffN) ∧
      lookup "intentState" (project pHandoffN).control.handoff = some (enumV 1) ∧
      ProdStep c pHandoffN pStopWriteN ∧ entryAllows .postTaskHandoffStopWrite (project pHandoffN) (project pStopWriteN) ∧
      ProdStep c pStopWriteN pOrderedN ∧ entryAllows .postStartOrders (project pStopWriteN) (project pOrderedN) ∧
      (taskOrder (project pOrderedN).control (project pOrderedN).startOrder 2).ord = ⟨1, 0⟩ ∧
      lookup "intentState" (project pOrderedN).control.handoff = some (enumV 2) ∧
      ProdWellFormed c pOrderedN ∧
      ProdStep c pAuthed pClaimedOk ∧ entryAllows .postTaskClaim (project pAuthed) (project pClaimedOk) ∧
      ProdStep c pClaimedOk pHandoffOk ∧ entryAllows .postTaskHandoff (project pClaimedOk) (project pHandoffOk) ∧
      lookup "intentState" (project pHandoffOk).control.handoff = some (enumV 1) ∧
      ProdStep c pHandoffOk pStopWriteOk ∧ entryAllows .postTaskHandoffStopWrite (project pHandoffOk) (project pStopWriteOk) ∧
      ProdStep c pStopWriteOk pOrderedOk ∧ entryAllows .postStartOrders (project pStopWriteOk) (project pOrderedOk) ∧
      (taskOrder (project pOrderedOk).control (project pOrderedOk).startOrder 2).ord = ⟨1, 0⟩ ∧
      lookup "intentState" (project pOrderedOk).control.handoff = some (enumV 2) ∧
      ProdWellFormed c pOrderedOk := by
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

  have path02 : WorkflowProgress.Path (ProdStep c) p0 p2 := .cons hp1 (.cons hp2 (.nil _))
  have hWf2 : ProdWellFormed c p2 := (prod_refines_unified_terminal_path path02 hWf0).1
  have hBoardInv2 : BoardInv u2.board := hP2 ▸ hWf2.unifiedInv.boardInv
  have hMatch2 : u2.board.authBindingMatches haAuthLinked2 := ha_auth_linked2_matches rfl rfl rfl

  have hFrozenD : SpecEdit.frozenChainGuard u2 haSucc0 haSuccDriftEdit := fun _ _ => rfl
  have hSyncD : SpecEdit.handoffSync c.control.handoff u2 1 haSucc0 haSuccDriftEdit u2.control.handoff :=
    .inr ⟨(fun _ h => by cases h), rfl⟩
  let u2D : UnifiedState := { u2 with board := edit u2.board 1 haSucc0 haSuccDriftEdit, control := { u2.control with handoff := u2.control.handoff } }
  have hStep2D : UnifiedStep c u2 u2D :=
    .editSpec 1 haSucc0 haSuccDriftEdit u2.control.handoff rfl ha_drift_edit_authorized rfl hFrozenD hSyncD hReady0
  have hAllow2D : entryAllows .putTaskDocument u2 u2D :=
    .inr (.inl ⟨c.control.handoff, 1, haSucc0, haSuccDriftEdit, u2.control.handoff,
      rfl, ⟨ha_drift_edit_authorized, rfl⟩, hFrozenD, hSyncD, rfl⟩)
  obtain ⟨p2D, hp2D, hP2D, hEnv2D⟩ :=
    ha_lift u2D .putTaskDocument hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) hStep2D hAllow2D

  have hDriftDigNe : haSuccDriftEdit.body.contractDigest ≠ haAuthLinked2.contractDigest := by decide
  have hDriftNotMatch : ¬ u2D.board.authBindingMatches haAuthLinked2 :=
    specEdit_contract_change_invalidates_auth hBoardInv2 rfl rfl (.inl hDriftDigNe)
  have hDriftNoAuth : ¬ u2D.board.hasMatchingAuth u2D.control 1 2 :=
    specEdit_contract_change_clears_matching_auth hBoardInv2 rfl (fun b hb _ _ => by
      rcases List.mem_singleton.mp hb with rfl; exact .inl hDriftDigNe)

  let wHeadD : TaskWrite c u2D := {
    kind := .claim, index := 0, m := haPredLinked, n := haPredClaimed
    event := ⟨"claim", [boolV true]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc haHC1
    selected := rfl, active := .inl rfl, id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl⟩, lease := ha_sc_claim, card := .inr (by decide)
    contract := .head (ha_has_edge_12_gen rfl rfl rfl rfl) (ha_not_succ_1_gen rfl rfl rfl) (.inl rfl)
      rfl rfl true true true ha_hc_claimHead
    valid := { haPredClaimed_inv with } }
  let u3D := wHeadD.apply
  have hAllow3D : entryAllows .postTaskClaim u2D u3D :=
    .inl ⟨c, wHeadD, rfl, by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide, rfl⟩
  obtain ⟨p3D, hp3D, hP3D, hEnv3D⟩ :=
    ha_lift u3D .postTaskClaim hP2D hEnv2D (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl)
      (.taskWrite wHeadD (by show TaskMutation.claim ≠ .handoff; decide)
        (fun _ => ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩) hReady0 (fun h => by cases h.1) rfl)
      hAllow3D

  have hNoMatch3D : ¬ u3D.board.hasMatchingAuth u3D.control 1 2 := by
    rintro ⟨b, hb, _, _, ⟨n, hn, hnId, _, hnDig, _, _⟩⟩
    rcases List.mem_singleton.mp hb with rfl
    change n ∈ [haPredClaimed, haSuccDrifted, haOther0] at hn
    simp only [List.mem_cons, List.not_mem_nil, or_false] at hn
    rcases hn with rfl | rfl | rfl
    · cases hnId
    · exact hDriftDigNe hnDig
    · cases hnId

  have hNoPending3D : ∀ v, entryAllows .postTaskHandoff (project p3D) v →
      lookup "intentState" v.control.handoff ≠ some (enumV 1) := by
    rw [hP3D]; intro v hR
    exact route_postTaskHandoff_unmatched_auth_no_pending rfl rfl rfl hNoMatch3D hR

  let wCommitD : TaskWrite c u3D := {
    kind := .handoff, index := 0, m := haPredClaimed, n := haPredHandedOff
    event := ⟨"leave", [natV 1, natV 1, boolV false]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc haHC3NoAuth
    selected := rfl, active := .inr (.inl rfl), id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl, rfl⟩, lease := ha_sc_leave, card := .inr (by decide)
    contract := .first (ha_has_edge_12_gen rfl rfl rfl rfl) rfl rfl rfl true true true ha_hc_commitHandoff_noAuth
    valid := { haPredHandedOff_inv with } }
  let xCommitD : HandoffCommit c u3D := {
    pred := 1, succ := 2, edge := ha_has_edge_12_gen rfl rfl rfl rfl, activeEdge := rfl, write := wCommitD
    authTargetMatch := ⟨(fun h => by
      change lookup "intentState" (HandoffContract.enc haHC3NoAuth) = some (enumV 1) at h
      have h0 : lookup "intentState" (HandoffContract.enc haHC3NoAuth) = some (enumV 0) := by decide
      rw [h0] at h; cases h),
      (fun ⟨hm, _⟩ => (hNoMatch3D hm).elim)⟩
    isPred := rfl, isHandoff := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    succTodo := ⟨haSuccDrifted, by change haSuccDrifted ∈ [haPredClaimed, haSuccDrifted, haOther0]; simp, rfl, rfl⟩
    nextOrder := initJoint, orderEffect := .noneApplicable (fun h => by cases h.1) ha_so_no_supersede0 }
  let u4D := xCommitD.apply
  have hAllow4D : entryAllows .postTaskHandoff u3D u4D := .inl ⟨c, xCommitD, rfl⟩
  obtain ⟨p4D, hp4D, hP4D, hEnv4D⟩ :=
    ha_lift u4D .postTaskHandoff hP3D hEnv3D (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) (.handoffCommit xCommitD hReady0 rfl) hAllow4D

  let u5D : UnifiedState := { u4D with control := { u4D.control with handoff := HandoffContract.enc haHC4NoAuth } }
  have hStep5D : UnifiedStep c u4D u5D :=
    .stepControl (.handoffStandalone hReady0.1 hReady0.2 (.inl rfl) ha_hc_stopWrite_noAuth)
  have hAllow5D : entryAllows .postTaskHandoffStopWrite u4D u5D :=
    ⟨c.control.handoff, _, _, ha_hc_stopWrite_noAuth, rfl, rfl⟩
  obtain ⟨p5D, hp5D, hP5D, _⟩ :=
    ha_lift u5D .postTaskHandoffStopWrite hP4D hEnv4D (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) hStep5D hAllow5D

  have hNoMatch5D : ¬ u5D.board.hasMatchingAuth u5D.control 1 2 := by
    rintro ⟨b, hb, _, _, ⟨n, hn, hnId, _, hnDig, _, _⟩⟩
    rcases List.mem_singleton.mp hb with rfl
    change n ∈ [haPredHandedOff, haSuccDrifted, haOther0] at hn
    simp only [List.mem_cons, List.not_mem_nil, or_false] at hn
    rcases hn with rfl | rfl | rfl
    · cases hnId
    · exact hDriftDigNe hnDig
    · cases hnId

  have hIntentsNoop5D : ∀ v, entryAllows .postHandoffIntents (project p5D) v → v = project p5D := by
    rw [hP5D]; intro v hR
    exact route_postHandoffIntents_unmatched_auth_noop rfl hNoMatch5D hR
  have hRefuseOrder5D : ∀ cfg' (x : HandoffOrderCreate cfg' (project p5D)), x.auto = true → False := by
    rw [hP5D]; intro cfg' x hAuto
    have hPair := Option.some.inj x.activeEdge
    have hp : x.pred = 1 := congrArg Prod.fst hPair.symm
    have hs : x.succ = 2 := congrArg Prod.snd hPair.symm
    exact hNoMatch5D (by rw [← hp, ← hs]; exact x.autoAuth hAuto)
  have hRefuseStartOrders5D : ∀ v, entryAllows .postStartOrders (project p5D) v →
      lookup "intentState" v.control.handoff ≠ some (enumV 2) := by
    rw [hP5D]; intro v hR
    exact (route_postStartOrders_unmatched_auth_no_auto_order rfl (by decide) (by decide) rfl hNoMatch5D hR).1
  have hRefuseClaimAuto5D : ∀ cfg' (x : HandoffClaimOrder cfg' (project p5D)) sh,
      x.role = .successor sh true → False := by
    rw [hP5D]; intro cfg' x sh hRole
    exact handoffClaimOrder_unmatched_auth_rejects_auto x rfl hNoMatch5D hRole

  have hFrozenN : SpecEdit.frozenChainGuard u2 haSucc0 haSuccNoteEdit := fun _ _ => rfl
  have hSyncN : SpecEdit.handoffSync c.control.handoff u2 1 haSucc0 haSuccNoteEdit u2.control.handoff :=
    .inr ⟨(fun _ h => by cases h), rfl⟩
  let u2N : UnifiedState := { u2 with board := edit u2.board 1 haSucc0 haSuccNoteEdit, control := { u2.control with handoff := u2.control.handoff } }
  have hStep2N : UnifiedStep c u2 u2N :=
    .editSpec 1 haSucc0 haSuccNoteEdit u2.control.handoff rfl ha_note_edit_authorized rfl hFrozenN hSyncN hReady0
  have hAllow2N : entryAllows .putTaskDocument u2 u2N :=
    .inr (.inl ⟨c.control.handoff, 1, haSucc0, haSuccNoteEdit, u2.control.handoff,
      rfl, ⟨ha_note_edit_authorized, rfl⟩, hFrozenN, hSyncN, rfl⟩)
  obtain ⟨p2N, hp2N, hP2N, hEnv2N⟩ :=
    ha_lift u2N .putTaskDocument hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) hStep2N hAllow2N

  have hNoteMatch : u2N.board.authBindingMatches haAuthLinked2 :=
    specEdit_non_contract_preserves_auth rfl (by decide) hMatch2

  let wHeadN : TaskWrite c u2N := {
    kind := .claim, index := 0, m := haPredLinked, n := haPredClaimed
    event := ⟨"claim", [boolV true]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc haHC1
    selected := rfl, active := .inl rfl, id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl⟩, lease := ha_sc_claim, card := .inr (by decide)
    contract := .head (ha_has_edge_12_gen rfl rfl rfl rfl) (ha_not_succ_1_gen rfl rfl rfl) (.inl rfl)
      rfl rfl true true true ha_hc_claimHead
    valid := { haPredClaimed_inv with } }
  let u3N := wHeadN.apply
  have hAllow3N : entryAllows .postTaskClaim u2N u3N :=
    .inl ⟨c, wHeadN, rfl, by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide, rfl⟩
  obtain ⟨p3N, hp3N, hP3N, hEnv3N⟩ :=
    ha_lift u3N .postTaskClaim hP2N hEnv2N (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl)
      (.taskWrite wHeadN (by show TaskMutation.claim ≠ .handoff; decide)
        (fun _ => ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩) hReady0 (fun h => by cases h.1) rfl)
      hAllow3N

  have hNoteDigEq : haSuccNoted.contractDigest = haAuthLinked2.contractDigest := by decide
  have hMatchNoteGen : ∀ {mt : BoardState} {a : MemberSlot}, mt.members = [a, haSuccNoted, haOther0] →
      a.taskID = 1 → a.handoffTo = some 2 → mt.authBindingMatches haAuthLinked2 := fun hm h1 h2 =>
    ⟨haSuccNoted, by rw [hm]; simp, rfl, rfl, hNoteDigEq, rfl, ha_has_edge_12_gen hm h1 h2 rfl⟩

  let wCommitN : TaskWrite c u3N := {
    kind := .handoff, index := 0, m := haPredClaimed, n := haPredHandedOff
    event := ⟨"leave", [natV 1, natV 1, boolV false]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc haHC3
    selected := rfl, active := .inr (.inl rfl), id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl, rfl⟩, lease := ha_sc_leave, card := .inr (by decide)
    contract := .firstWithAuth (ha_has_edge_12_gen rfl rfl rfl rfl) rfl rfl rfl
      (by decide : lookup "authStatus" (HandoffContract.enc haHC1) = some (enumV 0))
      ha_hc_grantAuth true true true ha_hc_commitHandoff
    valid := { haPredHandedOff_inv with } }
  let xCommitN : HandoffCommit c u3N := {
    pred := 1, succ := 2, edge := ha_has_edge_12_gen rfl rfl rfl rfl, activeEdge := rfl, write := wCommitN
    authTargetMatch := ⟨fun _ => ⟨⟨haAuthLinked2, List.mem_cons_self, rfl, rfl, hMatchNoteGen rfl rfl rfl⟩,
      .inl (by decide : lookup "authStatus" (HandoffContract.enc haHC1) = some (enumV 0))⟩,
      fun _ => (by decide : lookup "intentState" (HandoffContract.enc haHC3) = some (enumV 1))⟩
    isPred := rfl, isHandoff := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    succTodo := ⟨haSuccNoted, by change haSuccNoted ∈ [haPredClaimed, haSuccNoted, haOther0]; simp, rfl, rfl⟩
    nextOrder := initJoint, orderEffect := .noneApplicable (fun h => by cases h.1) ha_so_no_supersede0 }
  let u4N := xCommitN.apply
  have hAllow4N : entryAllows .postTaskHandoff u3N u4N := .inl ⟨c, xCommitN, rfl⟩
  obtain ⟨p4N, hp4N, hP4N, hEnv4N⟩ :=
    ha_lift u4N .postTaskHandoff hP3N hEnv3N (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) (.handoffCommit xCommitN hReady0 rfl) hAllow4N

  let u5N : UnifiedState := { u4N with control := { u4N.control with handoff := HandoffContract.enc haHC4 } }
  have hStep5N : UnifiedStep c u4N u5N :=
    .stepControl (.handoffStandalone hReady0.1 hReady0.2 (.inl rfl) ha_hc_stopWrite)
  have hAllow5N : entryAllows .postTaskHandoffStopWrite u4N u5N :=
    ⟨c.control.handoff, _, _, ha_hc_stopWrite, rfl, rfl⟩
  obtain ⟨p5N, hp5N, hP5N, hEnv5N⟩ :=
    ha_lift u5N .postTaskHandoffStopWrite hP4N hEnv4N (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) hStep5N hAllow5N

  let xOrderN : HandoffOrderCreate c u5N := {
    pred := 1, succ := 2, edge := ha_has_edge_12_gen rfl rfl rfl rfl, activeEdge := rfl
    predHandedOff := ⟨haPredHandedOff, by change haPredHandedOff ∈ [haPredHandedOff, haSuccNoted, haOther0]; simp, rfl, rfl⟩
    taskID := 2, isSucc := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    target := ⟨haSuccNoted, by change haSuccNoted ∈ [haPredHandedOff, haSuccNoted, haOther0]; simp, rfl, rfl, rfl, rfl⟩
    sameHost := true, auto := true, autoAuth := fun _ => ⟨haAuthLinked2, List.mem_cons_self, rfl, rfl, hMatchNoteGen rfl rfl rfl⟩
    handoff := HandoffContract.enc haHC5, contract := ha_hc_orderSucc
    nextOrder := haOrdPending, order := .fresh (ha_step_create c.startOrderAuth) ha_so_create rfl, unbound := rfl }
  let u6N := xOrderN.apply
  have hAllow6N : entryAllows .postStartOrders u5N u6N := .inr (.inr ⟨c, xOrderN, rfl⟩)
  obtain ⟨p6N, hp6N, hP6N, _⟩ :=
    ha_lift u6N .postStartOrders hP5N hEnv5N (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) (.handoffOrderCreate xOrderN hReady0) hAllow6N

  let wHeadOk : TaskWrite c u2 := {
    kind := .claim, index := 0, m := haPredLinked, n := haPredClaimed
    event := ⟨"claim", [boolV true]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc haHC1
    selected := rfl, active := .inl rfl, id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl⟩, lease := ha_sc_claim, card := .inr (by decide)
    contract := .head (ha_has_edge_12 rfl rfl rfl) (ha_not_succ_1 rfl rfl) (.inl rfl) rfl rfl true true true ha_hc_claimHead
    valid := { haPredClaimed_inv with } }
  let u3Ok := wHeadOk.apply
  have hAllow3Ok : entryAllows .postTaskClaim u2 u3Ok :=
    .inl ⟨c, wHeadOk, rfl, by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide, rfl⟩
  obtain ⟨p3Ok, hp3Ok, hP3Ok, hEnv3Ok⟩ :=
    ha_lift u3Ok .postTaskClaim hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl)
      (.taskWrite wHeadOk (by show TaskMutation.claim ≠ .handoff; decide)
        (fun _ => ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩) hReady0 (fun h => by cases h.1) rfl)
      hAllow3Ok

  let wCommitOk : TaskWrite c u3Ok := {
    kind := .handoff, index := 0, m := haPredClaimed, n := haPredHandedOff
    event := ⟨"leave", [natV 1, natV 1, boolV false]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc haHC3
    selected := rfl, active := .inr (.inl rfl), id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl, rfl⟩, lease := ha_sc_leave, card := .inr (by decide)
    contract := .firstWithAuth (ha_has_edge_12 rfl rfl rfl) rfl rfl rfl
      (by decide : lookup "authStatus" (HandoffContract.enc haHC1) = some (enumV 0))
      ha_hc_grantAuth true true true ha_hc_commitHandoff
    valid := { haPredHandedOff_inv with } }
  let xCommitOk : HandoffCommit c u3Ok := {
    pred := 1, succ := 2, edge := ha_has_edge_12 rfl rfl rfl, activeEdge := rfl, write := wCommitOk
    authTargetMatch := ⟨fun _ => ⟨⟨haAuthLinked2, List.mem_cons_self, rfl, rfl, ha_auth_linked2_matches rfl rfl rfl⟩,
      .inl (by decide : lookup "authStatus" (HandoffContract.enc haHC1) = some (enumV 0))⟩,
      fun _ => (by decide : lookup "intentState" (HandoffContract.enc haHC3) = some (enumV 1))⟩
    isPred := rfl, isHandoff := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    succTodo := ⟨haSucc0, by change haSucc0 ∈ [haPredClaimed, haSucc0, haOther0]; simp, rfl, rfl⟩
    nextOrder := initJoint, orderEffect := .noneApplicable (fun h => by cases h.1) ha_so_no_supersede0 }
  let u4Ok := xCommitOk.apply
  have hAllow4Ok : entryAllows .postTaskHandoff u3Ok u4Ok := .inl ⟨c, xCommitOk, rfl⟩
  obtain ⟨p4Ok, hp4Ok, hP4Ok, hEnv4Ok⟩ :=
    ha_lift u4Ok .postTaskHandoff hP3Ok hEnv3Ok (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) (.handoffCommit xCommitOk hReady0 rfl) hAllow4Ok

  let u5Ok : UnifiedState := { u4Ok with control := { u4Ok.control with handoff := HandoffContract.enc haHC4 } }
  have hStep5Ok : UnifiedStep c u4Ok u5Ok :=
    .stepControl (.handoffStandalone hReady0.1 hReady0.2 (.inl rfl) ha_hc_stopWrite)
  have hAllow5Ok : entryAllows .postTaskHandoffStopWrite u4Ok u5Ok :=
    ⟨c.control.handoff, _, _, ha_hc_stopWrite, rfl, rfl⟩
  obtain ⟨p5Ok, hp5Ok, hP5Ok, hEnv5Ok⟩ :=
    ha_lift u5Ok .postTaskHandoffStopWrite hP4Ok hEnv4Ok (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) hStep5Ok hAllow5Ok

  let xOrderOk : HandoffOrderCreate c u5Ok := {
    pred := 1, succ := 2, edge := ha_has_edge_12 rfl rfl rfl, activeEdge := rfl
    predHandedOff := ⟨haPredHandedOff, by change haPredHandedOff ∈ [haPredHandedOff, haSucc0, haOther0]; simp, rfl, rfl⟩
    taskID := 2, isSucc := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    target := ⟨haSucc0, by change haSucc0 ∈ [haPredHandedOff, haSucc0, haOther0]; simp, rfl, rfl, rfl, rfl⟩
    sameHost := true, auto := true, autoAuth := fun _ => ⟨haAuthLinked2, List.mem_cons_self, rfl, rfl, ha_auth_linked2_matches rfl rfl rfl⟩
    handoff := HandoffContract.enc haHC5, contract := ha_hc_orderSucc
    nextOrder := haOrdPending, order := .fresh (ha_step_create c.startOrderAuth) ha_so_create rfl, unbound := rfl }
  let u6Ok := xOrderOk.apply
  have hAllow6Ok : entryAllows .postStartOrders u5Ok u6Ok := .inr (.inr ⟨c, xOrderOk, rfl⟩)
  obtain ⟨p6Ok, hp6Ok, hP6Ok, _⟩ :=
    ha_lift u6Ok .postStartOrders hP5Ok hEnv5Ok (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ha_find_unique_3 rfl rfl rfl) (.handoffOrderCreate xOrderOk hReady0) hAllow6Ok

  have hWf5D : ProdWellFormed c p5D :=
    (prod_refines_unified_terminal_path (path02.append (.cons hp2D (.cons hp3D (.cons hp4D (.cons hp5D (.nil _)))))) hWf0).1
  have hWf6N : ProdWellFormed c p6N :=
    (prod_refines_unified_terminal_path (path02.append (.cons hp2N (.cons hp3N (.cons hp4N (.cons hp5N (.cons hp6N (.nil _))))))) hWf0).1
  have hWf6Ok : ProdWellFormed c p6Ok :=
    (prod_refines_unified_terminal_path (path02.append (.cons hp3Ok (.cons hp4Ok (.cons hp5Ok (.cons hp6Ok (.nil _)))))) hWf0).1

  refine ⟨p1, p2, p2D, p3D, p4D, p5D, p2N, p3N, p4N, p5N, p6N, p3Ok, p4Ok, p5Ok, p6Ok,
    hWf0, hp1, hP1.symm ▸ hAllow1, hp2, hP1.symm ▸ hP2.symm ▸ hAllow2,
    by rw [hP2]; rfl, by rw [hP2]; rfl, hP2.symm ▸ hMatch2, ha_drift_edit_requires_decision,
    hp2D, hP2.symm ▸ hP2D.symm ▸ hAllow2D, by rw [hP2D]; rfl,
    hP2D.symm ▸ hDriftNotMatch, hP2D.symm ▸ hDriftNoAuth,
    hp3D, hP2D.symm ▸ hP3D.symm ▸ hAllow3D, hNoPending3D,
    hp4D, hP3D.symm ▸ hP4D.symm ▸ hAllow4D,
    by rw [hP4D]; exact (by decide : lookup "intentState" (HandoffContract.enc haHC3NoAuth) = some (enumV 0)),
    hp5D, hP4D.symm ▸ hP5D.symm ▸ hAllow5D,
    by rw [hP5D]; exact (by decide : lookup "intentState" (HandoffContract.enc haHC4NoAuth) = some (enumV 0)),
    hIntentsNoop5D, hRefuseOrder5D, hRefuseStartOrders5D, hRefuseClaimAuto5D, hWf5D,
    hp2N, hP2.symm ▸ hP2N.symm ▸ hAllow2N, hP2N.symm ▸ hNoteMatch,
    hp3N, hP2N.symm ▸ hP3N.symm ▸ hAllow3N,
    hp4N, hP3N.symm ▸ hP4N.symm ▸ hAllow4N,
    by rw [hP4N]; exact (by decide : lookup "intentState" (HandoffContract.enc haHC3) = some (enumV 1)),
    hp5N, hP4N.symm ▸ hP5N.symm ▸ hAllow5N,
    hp6N, hP5N.symm ▸ hP6N.symm ▸ hAllow6N,
    by rw [hP6N]; rfl,
    by rw [hP6N]; exact (by decide : lookup "intentState" (HandoffContract.enc haHC5) = some (enumV 2)),
    hWf6N,
    hp3Ok, hP2.symm ▸ hP3Ok.symm ▸ hAllow3Ok,
    hp4Ok, hP3Ok.symm ▸ hP4Ok.symm ▸ hAllow4Ok,
    by rw [hP4Ok]; exact (by decide : lookup "intentState" (HandoffContract.enc haHC3) = some (enumV 1)),
    hp5Ok, hP4Ok.symm ▸ hP5Ok.symm ▸ hAllow5Ok,
    hp6Ok, hP5Ok.symm ▸ hP6Ok.symm ▸ hAllow6Ok,
    by rw [hP6Ok]; rfl,
    by rw [hP6Ok]; exact (by decide : lookup "intentState" (HandoffContract.enc haHC5) = some (enumV 2)),
    hWf6Ok⟩

end KanderFormal.Proofs.UnifiedWorkflowRefinement
