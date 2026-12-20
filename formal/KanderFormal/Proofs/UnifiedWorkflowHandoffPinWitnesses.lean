import KanderFormal.Proofs.UnifiedWorkflowHandoffOrders

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow TaskBoard StartOrderWorkerProgress

private def hpConfig (cfg : UnifiedConfig) : UnifiedConfig :=
  { cfg with
    control := { cfg.control with handoff := fun _ => 2, ledgerParams := fun _ => 8 }
    startOrderParams := fun _ => 2 }

private def hpLines0 : List String :=
  ["- INTEGRATION_TARGET: v2", "- EXEC_AGENT: claude", "## GOAL", "B",
   "## ACCEPTANCE_CRITERIA", "- [ ] c1", "## IMPLEMENTATION", "n0"]
private def hpLinesExecDrift : List String :=
  ["- INTEGRATION_TARGET: v2", "- EXEC_AGENT: codex", "## GOAL", "B",
   "## ACCEPTANCE_CRITERIA", "- [ ] c1", "## IMPLEMENTATION", "n0"]
private def hpLinesBlank : List String :=
  ["- INTEGRATION_TARGET: v2", "- EXEC_AGENT: claude", "## GOAL", "B",
   "## ACCEPTANCE_CRITERIA", "", "- [ ] c1", "", "## IMPLEMENTATION", "n0"]

private def hpBodyExecDrift : BoardText := ⟨hpLinesExecDrift, false, none⟩
private def hpBodyBlank : BoardText := ⟨hpLinesBlank, false, none⟩

private def hpSlot (id : Nat) (branch : String) (lines : List String := []) : MemberSlot :=
  { taskID := id, goal := .deliver, card := ⟨1, true, 0, false⟩, claim := ⟨false, 0, 0, false⟩,
    delivery := ⟨0, 0, 0, 0, false⟩, cardRev := 1, cycleBound := false, receiptGen := none,
    receiptMemberGen := none, archivedRecord := none, doneResult := none, git := ⟨branch, "v2"⟩,
    specLines := lines }

private def hpClaim1 : ServerClaim.Cl := ⟨true, 2, 1, true⟩
private def hpClaimRel1 : ServerClaim.Cl := ⟨false, 4, 1, true⟩
private def hpPred0 : MemberSlot := hpSlot 1 "task-pred"
private def hpPredLinked : MemberSlot :=
  { hpPred0 with handoffTo := some 2, cardRev := 2, specLines := setHandoffToLine hpPred0.specLines 2 }
private def hpPredClaimed : MemberSlot :=
  { hpPredLinked with card := ⟨2, true, 0, false⟩, claim := hpClaim1, cardRev := 3 }
private def hpPredHandedOff : MemberSlot :=
  { hpPredClaimed with card := ⟨7, true, 0, false⟩, claim := hpClaimRel1, cardRev := 4 }
private def hpSucc0 : MemberSlot := hpSlot 2 "task-succ" hpLines0
private def hpOther0 : MemberSlot := hpSlot 3 "task-other"
private def hpBoard0 : BoardState := ⟨⟨4⟩, [hpPred0, hpSucc0, hpOther0], []⟩
private def hpOrdPending : StartOrderWorkerProgress.JointState := { initJoint with ord := ⟨1, 0⟩ }

private def hpEditExecDrift : SpecEdit := {
  key := 21, scope := 1, taskID := 2, expected := 1, generation := 0, tokenGen := 0, holderTask := 0,
  git := ⟨"task-succ", "v2"⟩, digest := hpBodyExecDrift.original, received := hpBodyExecDrift.original,
  body := hpBodyExecDrift, path := "spec.md", decision := "DEC-EXEC" }

private def hpEditBlank : SpecEdit := {
  key := 22, scope := 1, taskID := 2, expected := 1, generation := 0, tokenGen := 0, holderTask := 0,
  git := ⟨"task-succ", "v2"⟩, digest := hpBodyBlank.original, received := hpBodyBlank.original,
  body := hpBodyBlank, path := "spec.md", decision := "" }

private def hpSuccDrift : MemberSlot := hpEditExecDrift.apply hpSucc0
private def hpSuccBlank : MemberSlot := hpEditBlank.apply hpSucc0
private def hpAuth0 : HandoffAuthBinding := ⟨2, some 1, none, hpSucc0.contractDigest, "v2"⟩

private def hpHC0 : HandoffContract.HC := HandoffContract.initHC
private def hpHC1 : HandoffContract.HC :=
  { hpHC0 with predPhase := 2, frozen := true, predGen := 1, predHeld := true }
private def hpHC2 : HandoffContract.HC :=
  { hpHC1 with authStatus := 1, authContractMatch := true }
private def hpHC3 : HandoffContract.HC :=
  { hpHC2 with predPhase := 3, predHeld := false, handoffRecorded := true, handoffGen := 1, intentState := 1 }
private def hpHC4 : HandoffContract.HC :=
  { hpHC3 with stopWriteConfirmed := true, stopWriteFresh := true }
private def hpHC5 : HandoffContract.HC :=
  { hpHC4 with intentState := 2 }
private def hpHC3NoAuth : HandoffContract.HC :=
  { hpHC1 with predPhase := 3, predHeld := false, handoffRecorded := true, handoffGen := 1 }
private def hpHC4NoAuth : HandoffContract.HC :=
  { hpHC3NoAuth with stopWriteConfirmed := true, stopWriteFresh := true }

private theorem hp_hc_claimHead :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hpHC0)
      ⟨"claimHead", [boolV true, boolV true, boolV true]⟩ = some (HandoffContract.enc hpHC1) := by decide
private theorem hp_hc_grantAuth :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hpHC1)
      ⟨"grantAuth", [boolV false, boolV true, boolV true, boolV true]⟩ = some (HandoffContract.enc hpHC2) := by decide
private theorem hp_hc_commitHandoff :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hpHC2)
      ⟨"commitHandoff", [natV 1, boolV true, boolV true, boolV true]⟩ = some (HandoffContract.enc hpHC3) := by decide
private theorem hp_hc_commitHandoff_noAuth :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hpHC1)
      ⟨"commitHandoff", [natV 1, boolV true, boolV true, boolV true]⟩ = some (HandoffContract.enc hpHC3NoAuth) := by decide
private theorem hp_hc_stopWrite :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hpHC3)
      ⟨"confirmStopWrite", [boolV true, boolV true]⟩ = some (HandoffContract.enc hpHC4) := by decide
private theorem hp_hc_stopWrite_noAuth :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hpHC3NoAuth)
      ⟨"confirmStopWrite", [boolV true, boolV true]⟩ = some (HandoffContract.enc hpHC4NoAuth) := by decide
private theorem hp_hc_orderSucc :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hpHC4)
      ⟨"orderSuccessor", [boolV true, boolV true]⟩ = some (HandoffContract.enc hpHC5) := by decide
private theorem hp_sc_claim :
    step ServerClaim.M (fun _ => 4) (ServerClaim.enc hpPred0.claim) ⟨"claim", [boolV true]⟩ =
      some (ServerClaim.enc hpClaim1) := by decide
private theorem hp_sc_leave :
    step ServerClaim.M (fun _ => 4) (ServerClaim.enc hpClaim1)
      ⟨"leave", [natV 1, natV 1, boolV false]⟩ = some (ServerClaim.enc hpClaimRel1) := by decide
private theorem hp_so_create :
    step StartOrder.M (fun _ => 2) (StartOrder.enc ⟨0, 0⟩) ⟨"create", []⟩ = some (StartOrder.enc ⟨1, 0⟩) := by decide
private theorem hp_so_no_supersede0 :
    step StartOrder.M (fun _ => 2) (StartOrder.enc ⟨0, 0⟩) ⟨"supersede", [natV 1]⟩ = none := by decide
private theorem hp_step_create (auth : UserAuthorization) : JointStep (fun _ => 2) auth initJoint hpOrdPending :=
  .createOrder (by decide) ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

private theorem hpBoard0_inv : BoardInv hpBoard0 := by
  refine ⟨by decide, ?_⟩
  intro m hm
  simp only [hpBoard0, List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl <;>
    exact ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide,
      fun _ => ⟨rfl, rfl⟩, (fun h => by cases h), (fun h => by cases h),
      fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private theorem hpPredClaimed_inv : SlotInv hpBoard0 hpPredClaimed :=
  ⟨by decide, by decide, by decide, by decide, (fun h => by cases h), fun _ => by decide,
    by decide, fun _ => ⟨rfl, rfl⟩, (fun h => by cases h), (fun h => by cases h),
    fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private theorem hpPredHandedOff_inv : SlotInv hpBoard0 hpPredHandedOff :=
  ⟨by decide, by decide, by decide, by decide, (fun h => by cases h), (fun h => by cases h),
    by decide, fun _ => ⟨rfl, rfl⟩, (fun h => by cases h), (fun h => by cases h),
    fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private def hpProdWith (b : BoardState) (cfg : UnifiedConfig) : ProdState where
  boardFiles := { reviewPub := ReviewPublicationProgress.initialPub fun _ => ⟨1, hpPred0.claim, 1, 1⟩
                  reviewPlan := none, reviewFlow := WorkflowProgress.initial [.deliver], reviews := []
                  ledger := ⟨some "active", 0, fun _ => none, fun _ => none, []⟩
                  anchor := ⟨1, 1, true, 1, false, none⟩, issueSys := none }
  controlFiles := { board := b, claimExpiresAt := fun _ => 100
                    target := TargetRewriteProgress.initialWorld 10 1 0
                    control := servingControlPlane (hpConfig cfg).control 0 (fun _ => 0)
                    targetExpiresAt := 100, projectName := "kander", projectOpen := true }
  taskIndex := ⟨authoritativeTaskRows (fun _ => 100) b, 0⟩
  localJournals := { startOrder := initJoint, workerReq := WorkerRequestProgress.initJoint
                     eventLogCursor := 0, eventRetentionFloor := 0, eventEpoch := 1, eventAt := fun _ => .postProjects }
  env := ⟨0, true, 90⟩

private def hpProd0 (cfg : UnifiedConfig) : ProdState := hpProdWith hpBoard0 cfg

private theorem hpProdWith_wf {b : BoardState} (hb : BoardInv b) (cfg : UnifiedConfig) :
    ProdWellFormed (hpConfig cfg) (hpProdWith b cfg) :=
  ⟨⟨hb, initialPub_inv _, TargetRewriteProgress.initialWorld_inv _ _ _ _ _, .nil _,
    fun _ => init_joint_inv _, init_joint_inv _, FiniteRequests.empty (fun _ => rfl), fun _ => .nil _,
    WorkerRequestProgress.init_joint_inv _ _ _ _, servingControlPlane_inv (hpConfig cfg).control 0 (fun _ => 0),
    by intro _ h; cases h⟩,
   NoBindings.aligned (NoBindings.init (fun _ => rfl)), rfl, Nat.le_refl 0⟩

private theorem hpProd0_wf (cfg : UnifiedConfig) : ProdWellFormed (hpConfig cfg) (hpProd0 cfg) :=
  hpProdWith_wf hpBoard0_inv cfg

private structure HpEnvInv (p : ProdState) : Prop where
  now0 : p.env.now = 0
  ttl90 : p.env.leaseTTL = 90
  expPos : ∀ m ∈ p.controlFiles.board.members, m.claim.held = true → 0 < p.controlFiles.claimExpiresAt m.taskID

private theorem hp_find_unique_3 {a b c : MemberSlot}
    (h1 : a.taskID = 1) (h2 : b.taskID = 2) (h3 : c.taskID = 3) :
    ∀ m ∈ [a, b, c], [a, b, c].find? (·.taskID == m.taskID) = some m := by
  intro m hm; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl <;> simp [h1, h2, h3]

private theorem hp_lift {cfg : UnifiedConfig} {p : ProdState} {u : UnifiedState} (u' : UnifiedState)
    (entry : ProdWriteEntry) (hProj : project p = u) (hEnv : HpEnvInv p)
    (neRenew : entry ≠ .postTaskRenew)
    (neAns : entry ≠ .postTaskRequestAnswer ∧ entry ≠ .loopWorkerServe)
    (neReopen : entry ≠ .loopStartupOpenReopen)
    (hTgt : u'.target.srv = u.target.srv)
    (hUnique : ∀ m ∈ u'.board.members, u'.board.members.find? (·.taskID == m.taskID) = some m)
    (hStep : UnifiedStep cfg u u') (hAllows : entryAllows entry u u') :
    ∃ q, ProdStep cfg p q ∧ project q = u' ∧ HpEnvInv q := by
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

private theorem hp_no_edge0 {mt : BoardState} {b : MemberSlot}
    (hMem : mt.members = [hpPred0, b, hpOther0]) (hToB : b.handoffTo = none) :
    ∀ a x, ¬ mt.hasHandoffEdge a x := by
  rintro a x ⟨_, ⟨m, hm, _, hTo⟩, _⟩
  rw [hMem] at hm; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl
  · cases hTo
  · rw [hToB] at hTo; cases hTo
  · cases hTo

private theorem hp_has_edge_12 {mt : BoardState} {a b : MemberSlot}
    (hMem : mt.members = [a, b, hpOther0]) (hIdA : a.taskID = 1) (hToA : a.handoffTo = some 2)
    (hIdB : b.taskID = 2) : mt.hasHandoffEdge 1 2 :=
  ⟨by decide, ⟨a, by rw [hMem]; simp, hIdA, hToA⟩, ⟨b, by rw [hMem]; simp, hIdB⟩⟩

private theorem hp_not_succ_1 {mt : BoardState} {a b : MemberSlot}
    (hMem : mt.members = [a, b, hpOther0]) (hToA : a.handoffTo = some 2) (hToB : b.handoffTo = none) :
    ¬ mt.isHandoffSucc 1 := by
  rintro ⟨p, _, ⟨m, hm, _, hmTo⟩, _⟩
  rw [hMem] at hm; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl
  · rw [hToA] at hmTo; cases hmTo
  · rw [hToB] at hmTo; cases hmTo
  · cases hmTo

private theorem hp_auth_drift : hpEditExecDrift.authorized ⟨4⟩ hpSucc0 :=
  SpecEdit.authorized_of_unclaimed rfl rfl rfl (show hpBodyExecDrift.original = hpBodyExecDrift.original from rfl)
    (show hpBodyExecDrift.original = hpBodyExecDrift.original from rfl)
    (by decide) (by decide) (by decide) (by decide)
    (fun h => (h rfl).elim) rfl rfl (by decide) (by decide) (by decide)

private theorem hp_blank_contract_eq : hpBodyBlank.contractDigest = hpSucc0.contractDigest := by
  change contractDigestOfLines hpLinesBlank = contractDigestOfLines hpLines0
  rfl

private theorem hp_blank_raw_eq : hpBodyBlank.rawFrozenDigest = hpSucc0.rawFrozenDigest := by
  change rawFrozenDigestOfLines hpLinesBlank = rawFrozenDigestOfLines hpLines0
  rfl

private theorem hp_blank_change0 : hpEditBlank.change hpSucc0 = 0 := by
  have h1 : hpEditBlank.contractChanged hpSucc0 = false := by
    change ((hpEditBlank.git.target != hpSucc0.git.target) || (hpBodyBlank.contractDigest != hpSucc0.contractDigest)) = false
    rw [hp_blank_contract_eq]; decide
  have h2 : hpEditBlank.ticksOnlyChange hpSucc0 = false := by
    change (!(hpEditBlank.contractChanged hpSucc0) && (hpBodyBlank.rawFrozenDigest != hpSucc0.rawFrozenDigest)) = false
    rw [h1, hp_blank_raw_eq]; decide
  simp [SpecEdit.change, h1, h2]

private theorem hp_auth_blank : hpEditBlank.authorized ⟨4⟩ hpSucc0 := by
  have hDig : hpEditBlank.digest = hpEditBlank.received := by dsimp only [hpEditBlank]
  have hOrig : hpEditBlank.body.original = hpEditBlank.received := by dsimp only [hpEditBlank]
  have hUp : CardLifecycle.UpdateOk hpSucc0.card (hpEditBlank.change hpSucc0) hpEditBlank.approved := by
    rw [hp_blank_change0]; exact ⟨by decide, .inl rfl⟩
  exact SpecEdit.authorized_of_unclaimed rfl rfl rfl hDig hOrig
    (by decide) (by decide) (by decide) (by decide)
    (fun h => (h rfl).elim) rfl rfl (by decide) hUp (by decide)

private theorem hp_drift_dig_ne : hpEditExecDrift.body.contractDigest ≠ hpAuth0.contractDigest := by
  change contractDigestOfLines hpLinesExecDrift ≠ contractDigestOfLines hpLines0
  decide

private theorem hp_blank_dig_eq : hpSuccBlank.contractDigest = hpAuth0.contractDigest :=
  hp_blank_contract_eq

theorem frozenHeader_pin_classification :
    isFrozenHeader "- EXEC_AGENT: claude" = true ∧
    isFrozenHeader "- EXEC_MODEL: opus" = true ∧
    isFrozenHeader "- EXEC_EFFORT: high" = true ∧
    isFrozenHeader "- REVIEW_PMQA_AGENT: claude" = true ∧
    isFrozenHeader "- REVIEW_SECURITY_EFFORT: medium" = true ∧
    isFrozenHeader "- EXEC_RESOLVED: claude" = false ∧
    isFrozenHeader "- REVIEW_PMQA_RESOLVED: claude" = false ∧
    isFrozenHeader "- REVIEW_SECURITY_RESOLVED: claude" = false := by decide

theorem witness_exec_pin_drift_and_blank_line_invariance (cfg : UnifiedConfig) :
    let c := hpConfig cfg
    let p0 := hpProd0 cfg
    ∃ pLinked pAuthed
      pDrift pDriftClaim pDriftHandoff pDriftStop
      pBlank pBlankClaim pBlankHandoff pBlankStop pBlankOrdered,
      ProdWellFormed c p0 ∧
      ProdStep c p0 pLinked ∧ entryAllows .putTaskDocument (project p0) (project pLinked) ∧
      ProdStep c pLinked pAuthed ∧ entryAllows .postStartAuthorizations (project pLinked) (project pAuthed) ∧
      (project pAuthed).board.authBindingMatches hpAuth0 ∧
      ProdStep c pAuthed pDrift ∧ entryAllows .putTaskDocument (project pAuthed) (project pDrift) ∧
      hpBodyExecDrift.contractDigest ≠ hpAuth0.contractDigest ∧
      ¬ (project pDrift).board.authBindingMatches hpAuth0 ∧
      ¬ (project pDrift).board.hasMatchingAuth (project pDrift).control 1 2 ∧
      ProdStep c pDrift pDriftClaim ∧ entryAllows .postTaskClaim (project pDrift) (project pDriftClaim) ∧
      (∀ v, entryAllows .postTaskHandoff (project pDriftClaim) v →
        lookup "intentState" v.control.handoff ≠ some (enumV 1)) ∧
      ProdStep c pDriftClaim pDriftHandoff ∧ entryAllows .postTaskHandoff (project pDriftClaim) (project pDriftHandoff) ∧
      lookup "intentState" (project pDriftHandoff).control.handoff = some (enumV 0) ∧
      ProdStep c pDriftHandoff pDriftStop ∧ entryAllows .postTaskHandoffStopWrite (project pDriftHandoff) (project pDriftStop) ∧
      (∀ v, entryAllows .postHandoffIntents (project pDriftStop) v → v = project pDriftStop) ∧
      (∀ v, entryAllows .postStartOrders (project pDriftStop) v →
        lookup "intentState" v.control.handoff ≠ some (enumV 2)) ∧
      ProdWellFormed c pDriftStop ∧
      ProdStep c pAuthed pBlank ∧ entryAllows .putTaskDocument (project pAuthed) (project pBlank) ∧
      hpBodyBlank.contractDigest = hpSucc0.contractDigest ∧
      hpEditBlank.contractChanged hpSucc0 = false ∧
      hpEditBlank.change hpSucc0 = 0 ∧
      hpSuccBlank.cardRev = 2 ∧
      (project pBlank).board.authBindingMatches hpAuth0 ∧
      ProdStep c pBlank pBlankClaim ∧ entryAllows .postTaskClaim (project pBlank) (project pBlankClaim) ∧
      ProdStep c pBlankClaim pBlankHandoff ∧ entryAllows .postTaskHandoff (project pBlankClaim) (project pBlankHandoff) ∧
      lookup "intentState" (project pBlankHandoff).control.handoff = some (enumV 1) ∧
      ProdStep c pBlankHandoff pBlankStop ∧ entryAllows .postTaskHandoffStopWrite (project pBlankHandoff) (project pBlankStop) ∧
      ProdStep c pBlankStop pBlankOrdered ∧ entryAllows .postStartOrders (project pBlankStop) (project pBlankOrdered) ∧
      lookup "intentState" (project pBlankOrdered).control.handoff = some (enumV 2) ∧
      (taskOrder (project pBlankOrdered).control (project pBlankOrdered).startOrder 2).ord = ⟨1, 0⟩ ∧
      ProdWellFormed c pBlankOrdered := by
  intro c p0
  have hWf0 := hpProd0_wf cfg
  have hEnv0 : HpEnvInv p0 := ⟨rfl, rfl, fun _ _ _ => by simp [p0, hpProd0, hpProdWith]⟩
  have hReady0 : WritesReady (project p0).control :=
    ⟨servingControlPlane_ready c.control 0 (fun _ => 0),
     servingControlPlane_policyBindingReady c.control 0 (fun _ => 0)⟩
  let u0 := project p0

  let xLink : HandoffLinkEdit u0 := {
    index := 0, pred := hpPred0, succ := hpSucc0, slot := rfl
    succMem := by change hpSucc0 ∈ [hpPred0, hpSucc0, hpOther0]; simp
    distinct := by show (1 : Nat) ≠ 2; decide
    predTodo := rfl, predUnclaimed := rfl, succTodo := rfl, notFrozen := rfl, noPredLink := rfl
    noExistingIncoming := fun ⟨p, hp⟩ => hp_no_edge0 rfl rfl p 2 hp
    noTwoCycle := by decide
    noOpenSuccOrder := ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩ }
  let u1 := xLink.apply
  have hAllow1 : entryAllows .putTaskDocument u0 u1 := .inr (.inr (.inl ⟨xLink, rfl⟩))
  obtain ⟨p1, hp1, hP1, hEnv1⟩ :=
    hp_lift u1 .putTaskDocument rfl hEnv0 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) (.linkHandoffEdge xLink hReady0 rfl) hAllow1

  have hMatch0 : u1.board.authBindingMatches hpAuth0 :=
    ⟨hpSucc0, by change hpSucc0 ∈ [hpPredLinked, hpSucc0, hpOther0]; simp, rfl, rfl, rfl, rfl,
      hp_has_edge_12 rfl rfl rfl rfl⟩
  let xGrant : HandoffGrantAuth c u1 := {
    bindings := [hpAuth0], nonEmpty := by decide
    allMatch := fun b hb => by rcases List.mem_singleton.mp hb with rfl; exact hMatch0
    handoff := u1.control.handoff
    effect := .inr ⟨(fun _ _ _ h => by cases h), rfl⟩ }
  let u2 := xGrant.apply
  have hAllow2 : entryAllows .postStartAuthorizations u1 u2 := ⟨c, xGrant, rfl⟩
  obtain ⟨p2, hp2, hP2, hEnv2⟩ :=
    hp_lift u2 .postStartAuthorizations hP1 hEnv1 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) (.handoffGrantAuth xGrant hReady0) hAllow2

  have path02 : WorkflowProgress.Path (ProdStep c) p0 p2 := .cons hp1 (.cons hp2 (.nil _))
  have hBoardInv2 : BoardInv u2.board := hP2 ▸ (prod_refines_unified_terminal_path path02 hWf0).1.unifiedInv.boardInv

  have hFrozenD : SpecEdit.frozenChainGuard u2 hpSucc0 hpEditExecDrift := fun _ => rfl
  have hSyncD : SpecEdit.handoffSync c.control.handoff u2 1 hpSucc0 hpEditExecDrift u2.control.handoff :=
    .inr ⟨(fun _ h => by cases h), rfl⟩
  let u2D : UnifiedState := { u2 with board := edit u2.board 1 hpSucc0 hpEditExecDrift, control := { u2.control with handoff := u2.control.handoff } }
  have hAllow2D : entryAllows .putTaskDocument u2 u2D :=
    .inr (.inl ⟨c.control.handoff, 1, hpSucc0, hpEditExecDrift, u2.control.handoff,
      rfl, ⟨hp_auth_drift, rfl⟩, hFrozenD, hSyncD, rfl⟩)
  obtain ⟨p2D, hp2D, hP2D, hEnv2D⟩ :=
    hp_lift u2D .putTaskDocument hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl)
      (.editSpec 1 hpSucc0 hpEditExecDrift u2.control.handoff rfl hp_auth_drift rfl hFrozenD hSyncD hReady0) hAllow2D

  have hNotMatch2D : ¬ u2D.board.authBindingMatches hpAuth0 :=
    specEdit_contract_change_invalidates_auth hBoardInv2 rfl rfl (.inl hp_drift_dig_ne)
  have hNoAuth2D : ¬ u2D.board.hasMatchingAuth u2D.control 1 2 :=
    specEdit_contract_change_clears_matching_auth hBoardInv2 rfl (fun b hb _ _ => by
      rcases List.mem_singleton.mp hb with rfl; exact .inl hp_drift_dig_ne)

  let wHeadD : TaskWrite c u2D := {
    kind := .claim, index := 0, m := hpPredLinked, n := hpPredClaimed
    event := ⟨"claim", [boolV true]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hpHC1
    selected := rfl, active := .inl rfl, id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl⟩, lease := hp_sc_claim, card := .inr (by decide)
    contract := .head (hp_has_edge_12 rfl rfl rfl rfl) (hp_not_succ_1 rfl rfl rfl) (.inl rfl)
      rfl rfl true true true hp_hc_claimHead
    valid := { hpPredClaimed_inv with } }
  let u3D := wHeadD.apply
  have hAllow3D : entryAllows .postTaskClaim u2D u3D :=
    .inl ⟨c, wHeadD, rfl, by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide, rfl⟩
  obtain ⟨p3D, hp3D, hP3D, hEnv3D⟩ :=
    hp_lift u3D .postTaskClaim hP2D hEnv2D (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl)
      (.taskWrite wHeadD (by show TaskMutation.claim ≠ .handoff; decide)
        (fun _ => ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩) hReady0 (fun h => by cases h.1) rfl)
      hAllow3D

  have hNoMatch3D : ¬ u3D.board.hasMatchingAuth u3D.control 1 2 := by
    rintro ⟨b, hb, _, _, ⟨n, hn, hnId, _, hnDig, _, _⟩⟩
    rcases List.mem_singleton.mp hb with rfl
    change n ∈ [hpPredClaimed, hpSuccDrift, hpOther0] at hn
    simp only [List.mem_cons, List.not_mem_nil, or_false] at hn
    rcases hn with rfl | rfl | rfl
    · cases hnId
    · exact hp_drift_dig_ne hnDig
    · cases hnId

  have hNoPending3D : ∀ v, entryAllows .postTaskHandoff (project p3D) v →
      lookup "intentState" v.control.handoff ≠ some (enumV 1) := by
    rw [hP3D]; intro v hR
    exact route_postTaskHandoff_unmatched_auth_no_pending rfl rfl rfl hNoMatch3D hR

  let wCommitD : TaskWrite c u3D := {
    kind := .handoff, index := 0, m := hpPredClaimed, n := hpPredHandedOff
    event := ⟨"leave", [natV 1, natV 1, boolV false]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hpHC3NoAuth
    selected := rfl, active := .inr (.inl rfl), id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl, rfl⟩, lease := hp_sc_leave, card := .inr (by decide)
    contract := .first (hp_has_edge_12 rfl rfl rfl rfl) rfl rfl rfl true true true hp_hc_commitHandoff_noAuth
    valid := { hpPredHandedOff_inv with } }
  let xCommitD : HandoffCommit c u3D := {
    pred := 1, succ := 2, edge := hp_has_edge_12 rfl rfl rfl rfl, activeEdge := rfl, write := wCommitD
    authTargetMatch := ⟨(fun h => by
      change lookup "intentState" (HandoffContract.enc hpHC3NoAuth) = some (enumV 1) at h
      have h0 : lookup "intentState" (HandoffContract.enc hpHC3NoAuth) = some (enumV 0) := by decide
      rw [h0] at h; cases h),
      (fun ⟨hm, _⟩ => (hNoMatch3D hm).elim)⟩
    isPred := rfl, isHandoff := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    succTodo := ⟨hpSuccDrift, by change hpSuccDrift ∈ [hpPredClaimed, hpSuccDrift, hpOther0]; simp, rfl, rfl⟩
    nextOrder := initJoint, orderEffect := .noneApplicable (fun h => by cases h.1) hp_so_no_supersede0 }
  let u4D := xCommitD.apply
  have hAllow4D : entryAllows .postTaskHandoff u3D u4D := .inl ⟨c, xCommitD, rfl⟩
  obtain ⟨p4D, hp4D, hP4D, hEnv4D⟩ :=
    hp_lift u4D .postTaskHandoff hP3D hEnv3D (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) (.handoffCommit xCommitD hReady0 rfl) hAllow4D

  let u5D : UnifiedState := { u4D with control := { u4D.control with handoff := HandoffContract.enc hpHC4NoAuth } }
  have hStep5D : UnifiedStep c u4D u5D :=
    .stepControl (.handoffStandalone hReady0.1 hReady0.2 (.inl rfl) hp_hc_stopWrite_noAuth)
  have hAllow5D : entryAllows .postTaskHandoffStopWrite u4D u5D :=
    ⟨c.control.handoff, _, _, hp_hc_stopWrite_noAuth, rfl, rfl⟩
  obtain ⟨p5D, hp5D, hP5D, _⟩ :=
    hp_lift u5D .postTaskHandoffStopWrite hP4D hEnv4D (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) hStep5D hAllow5D

  have hNoMatch5D : ¬ u5D.board.hasMatchingAuth u5D.control 1 2 := by
    rintro ⟨b, hb, _, _, ⟨n, hn, hnId, _, hnDig, _, _⟩⟩
    rcases List.mem_singleton.mp hb with rfl
    change n ∈ [hpPredHandedOff, hpSuccDrift, hpOther0] at hn
    simp only [List.mem_cons, List.not_mem_nil, or_false] at hn
    rcases hn with rfl | rfl | rfl
    · cases hnId
    · exact hp_drift_dig_ne hnDig
    · cases hnId

  have hIntentsNoop5D : ∀ v, entryAllows .postHandoffIntents (project p5D) v → v = project p5D := by
    rw [hP5D]; intro v hR
    exact route_postHandoffIntents_unmatched_auth_noop rfl hNoMatch5D hR
  have hRefuseOrders5D : ∀ v, entryAllows .postStartOrders (project p5D) v →
      lookup "intentState" v.control.handoff ≠ some (enumV 2) := by
    rw [hP5D]; intro v hR
    exact (route_postStartOrders_unmatched_auth_no_auto_order rfl (by decide) (by decide) rfl hNoMatch5D hR).1

  have hFrozenB : SpecEdit.frozenChainGuard u2 hpSucc0 hpEditBlank := fun _ => rfl
  have hSyncB : SpecEdit.handoffSync c.control.handoff u2 1 hpSucc0 hpEditBlank u2.control.handoff :=
    .inr ⟨(fun _ h => by cases h), rfl⟩
  let u2B : UnifiedState := { u2 with board := edit u2.board 1 hpSucc0 hpEditBlank, control := { u2.control with handoff := u2.control.handoff } }
  have hAllow2B : entryAllows .putTaskDocument u2 u2B :=
    .inr (.inl ⟨c.control.handoff, 1, hpSucc0, hpEditBlank, u2.control.handoff,
      rfl, ⟨hp_auth_blank, rfl⟩, hFrozenB, hSyncB, rfl⟩)
  obtain ⟨p2B, hp2B, hP2B, hEnv2B⟩ :=
    hp_lift u2B .putTaskDocument hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl)
      (.editSpec 1 hpSucc0 hpEditBlank u2.control.handoff rfl hp_auth_blank rfl hFrozenB hSyncB hReady0) hAllow2B

  have hBlankMatch : u2B.board.authBindingMatches hpAuth0 :=
    specEdit_non_contract_preserves_auth rfl (by simp [SpecEdit.contractChanged, hpEditBlank, hpSucc0, hpSlot, hp_blank_contract_eq]) hMatch0
  have hMatchBlankGen : ∀ {mt : BoardState} {a : MemberSlot}, mt.members = [a, hpSuccBlank, hpOther0] →
      a.taskID = 1 → a.handoffTo = some 2 → mt.authBindingMatches hpAuth0 := fun hm h1 h2 =>
    ⟨hpSuccBlank, by rw [hm]; simp, rfl, rfl, hp_blank_dig_eq, rfl, hp_has_edge_12 hm h1 h2 rfl⟩

  let wHeadB : TaskWrite c u2B := {
    kind := .claim, index := 0, m := hpPredLinked, n := hpPredClaimed
    event := ⟨"claim", [boolV true]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hpHC1
    selected := rfl, active := .inl rfl, id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl⟩, lease := hp_sc_claim, card := .inr (by decide)
    contract := .head (hp_has_edge_12 rfl rfl rfl rfl) (hp_not_succ_1 rfl rfl rfl) (.inl rfl)
      rfl rfl true true true hp_hc_claimHead
    valid := { hpPredClaimed_inv with } }
  let u3B := wHeadB.apply
  have hAllow3B : entryAllows .postTaskClaim u2B u3B :=
    .inl ⟨c, wHeadB, rfl, by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide, rfl⟩
  obtain ⟨p3B, hp3B, hP3B, hEnv3B⟩ :=
    hp_lift u3B .postTaskClaim hP2B hEnv2B (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl)
      (.taskWrite wHeadB (by show TaskMutation.claim ≠ .handoff; decide)
        (fun _ => ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩) hReady0 (fun h => by cases h.1) rfl)
      hAllow3B

  let wCommitB : TaskWrite c u3B := {
    kind := .handoff, index := 0, m := hpPredClaimed, n := hpPredHandedOff
    event := ⟨"leave", [natV 1, natV 1, boolV false]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hpHC3
    selected := rfl, active := .inr (.inl rfl), id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl, rfl⟩, lease := hp_sc_leave, card := .inr (by decide)
    contract := .firstWithAuth (hp_has_edge_12 rfl rfl rfl rfl) rfl rfl rfl
      (by decide : lookup "authStatus" (HandoffContract.enc hpHC1) = some (enumV 0))
      hp_hc_grantAuth true true true hp_hc_commitHandoff
    valid := { hpPredHandedOff_inv with } }
  let xCommitB : HandoffCommit c u3B := {
    pred := 1, succ := 2, edge := hp_has_edge_12 rfl rfl rfl rfl, activeEdge := rfl, write := wCommitB
    authTargetMatch := ⟨fun _ => ⟨⟨hpAuth0, List.mem_cons_self, rfl, rfl, hMatchBlankGen rfl rfl rfl⟩,
      .inl (by decide : lookup "authStatus" (HandoffContract.enc hpHC1) = some (enumV 0))⟩,
      fun _ => (by decide : lookup "intentState" (HandoffContract.enc hpHC3) = some (enumV 1))⟩
    isPred := rfl, isHandoff := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    succTodo := ⟨hpSuccBlank, by change hpSuccBlank ∈ [hpPredClaimed, hpSuccBlank, hpOther0]; simp, rfl, rfl⟩
    nextOrder := initJoint, orderEffect := .noneApplicable (fun h => by cases h.1) hp_so_no_supersede0 }
  let u4B := xCommitB.apply
  have hAllow4B : entryAllows .postTaskHandoff u3B u4B := .inl ⟨c, xCommitB, rfl⟩
  obtain ⟨p4B, hp4B, hP4B, hEnv4B⟩ :=
    hp_lift u4B .postTaskHandoff hP3B hEnv3B (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) (.handoffCommit xCommitB hReady0 rfl) hAllow4B

  let u5B : UnifiedState := { u4B with control := { u4B.control with handoff := HandoffContract.enc hpHC4 } }
  have hStep5B : UnifiedStep c u4B u5B :=
    .stepControl (.handoffStandalone hReady0.1 hReady0.2 (.inl rfl) hp_hc_stopWrite)
  have hAllow5B : entryAllows .postTaskHandoffStopWrite u4B u5B :=
    ⟨c.control.handoff, _, _, hp_hc_stopWrite, rfl, rfl⟩
  obtain ⟨p5B, hp5B, hP5B, hEnv5B⟩ :=
    hp_lift u5B .postTaskHandoffStopWrite hP4B hEnv4B (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) hStep5B hAllow5B

  let xOrderB : HandoffOrderCreate c u5B := {
    pred := 1, succ := 2, edge := hp_has_edge_12 rfl rfl rfl rfl, activeEdge := rfl
    predHandedOff := ⟨hpPredHandedOff, by change hpPredHandedOff ∈ [hpPredHandedOff, hpSuccBlank, hpOther0]; simp, rfl, rfl⟩
    taskID := 2, isSucc := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    target := ⟨hpSuccBlank, by change hpSuccBlank ∈ [hpPredHandedOff, hpSuccBlank, hpOther0]; simp, rfl, rfl, rfl, rfl⟩
    sameHost := true, auto := true, autoAuth := fun _ => ⟨hpAuth0, List.mem_cons_self, rfl, rfl, hMatchBlankGen rfl rfl rfl⟩
    handoff := HandoffContract.enc hpHC5, contract := hp_hc_orderSucc
    nextOrder := hpOrdPending, order := .fresh (hp_step_create c.startOrderAuth) hp_so_create rfl, unbound := rfl }
  let u6B := xOrderB.apply
  have hAllow6B : entryAllows .postStartOrders u5B u6B := .inr (.inr ⟨c, xOrderB, rfl⟩)
  obtain ⟨p6B, hp6B, hP6B, _⟩ :=
    hp_lift u6B .postStartOrders hP5B hEnv5B (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) (.handoffOrderCreate xOrderB hReady0) hAllow6B

  have pathD : WorkflowProgress.Path (ProdStep c) p0 p5D :=
    path02.append (.cons hp2D (.cons hp3D (.cons hp4D (.cons hp5D (.nil _)))))
  have pathB : WorkflowProgress.Path (ProdStep c) p0 p6B :=
    path02.append (.cons hp2B (.cons hp3B (.cons hp4B (.cons hp5B (.cons hp6B (.nil _))))))
  refine ⟨p1, p2, p2D, p3D, p4D, p5D, p2B, p3B, p4B, p5B, p6B, hWf0,
    hp1, hP1.symm ▸ hAllow1, hp2, hP1.symm ▸ hP2.symm ▸ hAllow2, hP2.symm ▸ hMatch0,
    hp2D, hP2.symm ▸ hP2D.symm ▸ hAllow2D, hp_drift_dig_ne,
    hP2D.symm ▸ hNotMatch2D, hP2D.symm ▸ hNoAuth2D,
    hp3D, hP2D.symm ▸ hP3D.symm ▸ hAllow3D, hNoPending3D,
    hp4D, hP3D.symm ▸ hP4D.symm ▸ hAllow4D,
    by rw [hP4D]; exact (by decide : lookup "intentState" (HandoffContract.enc hpHC3NoAuth) = some (enumV 0)),
    hp5D, hP4D.symm ▸ hP5D.symm ▸ hAllow5D, hIntentsNoop5D, hRefuseOrders5D,
    (prod_refines_unified_terminal_path pathD hWf0).1,
    hp2B, hP2.symm ▸ hP2B.symm ▸ hAllow2B, hp_blank_contract_eq,
    by simp [SpecEdit.contractChanged, hpEditBlank, hpSucc0, hpSlot, hp_blank_contract_eq],
    hp_blank_change0, rfl, hP2B.symm ▸ hBlankMatch,
    hp3B, hP2B.symm ▸ hP3B.symm ▸ hAllow3B,
    hp4B, hP3B.symm ▸ hP4B.symm ▸ hAllow4B,
    by rw [hP4B]; exact (by decide : lookup "intentState" (HandoffContract.enc hpHC3) = some (enumV 1)),
    hp5B, hP4B.symm ▸ hP5B.symm ▸ hAllow5B,
    hp6B, hP5B.symm ▸ hP6B.symm ▸ hAllow6B,
    by rw [hP6B]; exact (by decide : lookup "intentState" (HandoffContract.enc hpHC5) = some (enumV 2)),
    by rw [hP6B]; rfl,
    (prod_refines_unified_terminal_path pathB hWf0).1⟩

private def hp2Lines0 : List String :=
  ["- INTEGRATION_TARGET: v2", "## GOAL", "B", "## ACCEPTANCE_CRITERIA", "- [ ] c1",
   "## DISCUSSION", "```", "PREREQUISITES : N/A", "```", "## IMPLEMENTATION", "n0"]
private def hp2LinesPrereqDrift : List String :=
  ["- INTEGRATION_TARGET: v2", "## GOAL", "B", "## ACCEPTANCE_CRITERIA", "- [ ] c1",
   "## DISCUSSION", "```", "PREREQUISITES : 20261219-done-card", "```", "## IMPLEMENTATION", "n0"]
private def hp2LinesReorder : List String :=
  ["- INTEGRATION_TARGET: v2", "## ACCEPTANCE_CRITERIA", "- [ ] c1", "## GOAL", "B",
   "## DISCUSSION", "```", "PREREQUISITES : N/A", "```", "## IMPLEMENTATION", "n0"]

private def hp2BodyPrereqDrift : BoardText := ⟨hp2LinesPrereqDrift, false, none⟩
private def hp2BodyReorder : BoardText := ⟨hp2LinesReorder, false, none⟩
private def hp2Succ0 : MemberSlot := hpSlot 2 "task-succ" hp2Lines0
private def hp2Board0 : BoardState := ⟨⟨4⟩, [hpPred0, hp2Succ0, hpOther0], []⟩
private def hp2Prod0 (cfg : UnifiedConfig) : ProdState := hpProdWith hp2Board0 cfg

private theorem hp2Board0_inv : BoardInv hp2Board0 := by
  refine ⟨by decide, ?_⟩
  intro m hm
  simp only [hp2Board0, List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl <;>
    exact ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide,
      fun _ => ⟨rfl, rfl⟩, (fun h => by cases h), (fun h => by cases h),
      fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private theorem hp2Prod0_wf (cfg : UnifiedConfig) : ProdWellFormed (hpConfig cfg) (hp2Prod0 cfg) :=
  hpProdWith_wf hp2Board0_inv cfg

private def hp2EditPrereqDrift : SpecEdit := {
  key := 23, scope := 1, taskID := 2, expected := 1, generation := 0, tokenGen := 0, holderTask := 0,
  git := ⟨"task-succ", "v2"⟩, digest := hp2BodyPrereqDrift.original, received := hp2BodyPrereqDrift.original,
  body := hp2BodyPrereqDrift, path := "spec.md", decision := "DEC-PREREQ" }

private def hp2EditReorder : SpecEdit := {
  key := 24, scope := 1, taskID := 2, expected := 1, generation := 0, tokenGen := 0, holderTask := 0,
  git := ⟨"task-succ", "v2"⟩, digest := hp2BodyReorder.original, received := hp2BodyReorder.original,
  body := hp2BodyReorder, path := "spec.md", decision := "" }

private def hp2SuccDrift : MemberSlot := hp2EditPrereqDrift.apply hp2Succ0
private def hp2SuccReorder : MemberSlot := hp2EditReorder.apply hp2Succ0
private def hp2Auth0 : HandoffAuthBinding := ⟨2, some 1, none, hp2Succ0.contractDigest, "v2"⟩

private theorem hp2_prereq_dig_ne : hp2EditPrereqDrift.body.contractDigest ≠ hp2Auth0.contractDigest := by
  change contractDigestOfLines hp2LinesPrereqDrift ≠ contractDigestOfLines hp2Lines0
  decide

private theorem hp2_reorder_contract_eq : hp2BodyReorder.contractDigest = hp2Succ0.contractDigest := by
  change contractDigestOfLines hp2LinesReorder = contractDigestOfLines hp2Lines0
  rfl

private theorem hp2_reorder_raw_eq : hp2BodyReorder.rawFrozenDigest = hp2Succ0.rawFrozenDigest := by
  change rawFrozenDigestOfLines hp2LinesReorder = rawFrozenDigestOfLines hp2Lines0
  rfl

private theorem hp2_reorder_change0 : hp2EditReorder.change hp2Succ0 = 0 := by
  have h1 : hp2EditReorder.contractChanged hp2Succ0 = false := by
    change ((hp2EditReorder.git.target != hp2Succ0.git.target) || (hp2BodyReorder.contractDigest != hp2Succ0.contractDigest)) = false
    rw [hp2_reorder_contract_eq]; decide
  have h2 : hp2EditReorder.ticksOnlyChange hp2Succ0 = false := by
    change (!(hp2EditReorder.contractChanged hp2Succ0) && (hp2BodyReorder.rawFrozenDigest != hp2Succ0.rawFrozenDigest)) = false
    rw [h1, hp2_reorder_raw_eq]; decide
  simp [SpecEdit.change, h1, h2]

private theorem hp2_auth_prereq_drift : hp2EditPrereqDrift.authorized ⟨4⟩ hp2Succ0 := by
  have hDig : hp2EditPrereqDrift.digest = hp2EditPrereqDrift.received := by dsimp only [hp2EditPrereqDrift]
  have hOrig : hp2EditPrereqDrift.body.original = hp2EditPrereqDrift.received := by dsimp only [hp2EditPrereqDrift]
  have hCh : hp2EditPrereqDrift.change hp2Succ0 = 2 := by
    have h1 : hp2EditPrereqDrift.contractChanged hp2Succ0 = true := by
      change ((hp2EditPrereqDrift.git.target != hp2Succ0.git.target) || (hp2BodyPrereqDrift.contractDigest != hp2Succ0.contractDigest)) = true
      have hne : (hp2BodyPrereqDrift.contractDigest != hp2Succ0.contractDigest) = true := bne_iff_ne.mpr hp2_prereq_dig_ne
      rw [hne]; decide
    simp [SpecEdit.change, h1]
  have hUp : CardLifecycle.UpdateOk hp2Succ0.card (hp2EditPrereqDrift.change hp2Succ0) hp2EditPrereqDrift.approved := by
    rw [hCh]; exact ⟨by decide, .inr (.inr (.inl (by decide)))⟩
  exact SpecEdit.authorized_of_unclaimed rfl rfl rfl hDig hOrig
    (by decide) (by decide) (by decide) (by decide)
    (fun h => (h rfl).elim) rfl rfl (by decide) hUp (by decide)

private theorem hp2_auth_reorder : hp2EditReorder.authorized ⟨4⟩ hp2Succ0 := by
  have hDig : hp2EditReorder.digest = hp2EditReorder.received := by dsimp only [hp2EditReorder]
  have hOrig : hp2EditReorder.body.original = hp2EditReorder.received := by dsimp only [hp2EditReorder]
  have hUp : CardLifecycle.UpdateOk hp2Succ0.card (hp2EditReorder.change hp2Succ0) hp2EditReorder.approved := by
    rw [hp2_reorder_change0]; exact ⟨by decide, .inl rfl⟩
  exact SpecEdit.authorized_of_unclaimed rfl rfl rfl hDig hOrig
    (by decide) (by decide) (by decide) (by decide)
    (fun h => (h rfl).elim) rfl rfl (by decide) hUp (by decide)

private theorem hp2_reorder_dig_eq : hp2SuccReorder.contractDigest = hp2Auth0.contractDigest :=
  hp2_reorder_contract_eq

theorem witness_prereq_space_drift_and_section_reorder_invariance (cfg : UnifiedConfig) :
    let c := hpConfig cfg
    let p0 := hp2Prod0 cfg
    ∃ pLinked pAuthed
      pDrift pDriftClaim pDriftHandoff pDriftStop
      pReorder pReorderClaim pReorderHandoff pReorderStop pReorderOrdered,
      ProdWellFormed c p0 ∧
      ProdStep c p0 pLinked ∧ entryAllows .putTaskDocument (project p0) (project pLinked) ∧
      ProdStep c pLinked pAuthed ∧ entryAllows .postStartAuthorizations (project pLinked) (project pAuthed) ∧
      (project pAuthed).board.authBindingMatches hp2Auth0 ∧
      ProdStep c pAuthed pDrift ∧ entryAllows .putTaskDocument (project pAuthed) (project pDrift) ∧
      hp2BodyPrereqDrift.contractDigest ≠ hp2Auth0.contractDigest ∧
      ¬ (project pDrift).board.authBindingMatches hp2Auth0 ∧
      ¬ (project pDrift).board.hasMatchingAuth (project pDrift).control 1 2 ∧
      ProdStep c pDrift pDriftClaim ∧ entryAllows .postTaskClaim (project pDrift) (project pDriftClaim) ∧
      (∀ v, entryAllows .postTaskHandoff (project pDriftClaim) v →
        lookup "intentState" v.control.handoff ≠ some (enumV 1)) ∧
      ProdStep c pDriftClaim pDriftHandoff ∧ entryAllows .postTaskHandoff (project pDriftClaim) (project pDriftHandoff) ∧
      lookup "intentState" (project pDriftHandoff).control.handoff = some (enumV 0) ∧
      ProdStep c pDriftHandoff pDriftStop ∧ entryAllows .postTaskHandoffStopWrite (project pDriftHandoff) (project pDriftStop) ∧
      (∀ v, entryAllows .postHandoffIntents (project pDriftStop) v → v = project pDriftStop) ∧
      (∀ v, entryAllows .postStartOrders (project pDriftStop) v →
        lookup "intentState" v.control.handoff ≠ some (enumV 2)) ∧
      ProdWellFormed c pDriftStop ∧
      ProdStep c pAuthed pReorder ∧ entryAllows .putTaskDocument (project pAuthed) (project pReorder) ∧
      hp2BodyReorder.contractDigest = hp2Succ0.contractDigest ∧
      hp2EditReorder.contractChanged hp2Succ0 = false ∧
      hp2EditReorder.change hp2Succ0 = 0 ∧
      hp2SuccReorder.cardRev = 2 ∧
      (project pReorder).board.authBindingMatches hp2Auth0 ∧
      ProdStep c pReorder pReorderClaim ∧ entryAllows .postTaskClaim (project pReorder) (project pReorderClaim) ∧
      ProdStep c pReorderClaim pReorderHandoff ∧ entryAllows .postTaskHandoff (project pReorderClaim) (project pReorderHandoff) ∧
      lookup "intentState" (project pReorderHandoff).control.handoff = some (enumV 1) ∧
      ProdStep c pReorderHandoff pReorderStop ∧ entryAllows .postTaskHandoffStopWrite (project pReorderHandoff) (project pReorderStop) ∧
      ProdStep c pReorderStop pReorderOrdered ∧ entryAllows .postStartOrders (project pReorderStop) (project pReorderOrdered) ∧
      lookup "intentState" (project pReorderOrdered).control.handoff = some (enumV 2) ∧
      (taskOrder (project pReorderOrdered).control (project pReorderOrdered).startOrder 2).ord = ⟨1, 0⟩ ∧
      ProdWellFormed c pReorderOrdered := by
  intro c p0
  have hWf0 := hp2Prod0_wf cfg
  have hEnv0 : HpEnvInv p0 := ⟨rfl, rfl, fun _ _ _ => by simp [p0, hp2Prod0, hpProdWith]⟩
  have hReady0 : WritesReady (project p0).control :=
    ⟨servingControlPlane_ready c.control 0 (fun _ => 0),
     servingControlPlane_policyBindingReady c.control 0 (fun _ => 0)⟩
  let u0 := project p0

  let xLink : HandoffLinkEdit u0 := {
    index := 0, pred := hpPred0, succ := hp2Succ0, slot := rfl
    succMem := by change hp2Succ0 ∈ [hpPred0, hp2Succ0, hpOther0]; simp
    distinct := by show (1 : Nat) ≠ 2; decide
    predTodo := rfl, predUnclaimed := rfl, succTodo := rfl, notFrozen := rfl, noPredLink := rfl
    noExistingIncoming := fun ⟨p, hp⟩ => hp_no_edge0 rfl rfl p 2 hp
    noTwoCycle := by decide
    noOpenSuccOrder := ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩ }
  let u1 := xLink.apply
  have hAllow1 : entryAllows .putTaskDocument u0 u1 := .inr (.inr (.inl ⟨xLink, rfl⟩))
  obtain ⟨p1, hp1, hP1, hEnv1⟩ :=
    hp_lift u1 .putTaskDocument rfl hEnv0 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) (.linkHandoffEdge xLink hReady0 rfl) hAllow1

  have hMatch0 : u1.board.authBindingMatches hp2Auth0 :=
    ⟨hp2Succ0, by change hp2Succ0 ∈ [hpPredLinked, hp2Succ0, hpOther0]; simp, rfl, rfl, rfl, rfl,
      hp_has_edge_12 rfl rfl rfl rfl⟩
  let xGrant : HandoffGrantAuth c u1 := {
    bindings := [hp2Auth0], nonEmpty := by decide
    allMatch := fun b hb => by rcases List.mem_singleton.mp hb with rfl; exact hMatch0
    handoff := u1.control.handoff
    effect := .inr ⟨(fun _ _ _ h => by cases h), rfl⟩ }
  let u2 := xGrant.apply
  have hAllow2 : entryAllows .postStartAuthorizations u1 u2 := ⟨c, xGrant, rfl⟩
  obtain ⟨p2, hp2, hP2, hEnv2⟩ :=
    hp_lift u2 .postStartAuthorizations hP1 hEnv1 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) (.handoffGrantAuth xGrant hReady0) hAllow2

  have path02 : WorkflowProgress.Path (ProdStep c) p0 p2 := .cons hp1 (.cons hp2 (.nil _))
  have hBoardInv2 : BoardInv u2.board := hP2 ▸ (prod_refines_unified_terminal_path path02 hWf0).1.unifiedInv.boardInv

  have hFrozenD : SpecEdit.frozenChainGuard u2 hp2Succ0 hp2EditPrereqDrift := fun _ => rfl
  have hSyncD : SpecEdit.handoffSync c.control.handoff u2 1 hp2Succ0 hp2EditPrereqDrift u2.control.handoff :=
    .inr ⟨(fun _ h => by cases h), rfl⟩
  let u2D : UnifiedState := { u2 with board := edit u2.board 1 hp2Succ0 hp2EditPrereqDrift, control := { u2.control with handoff := u2.control.handoff } }
  have hAllow2D : entryAllows .putTaskDocument u2 u2D :=
    .inr (.inl ⟨c.control.handoff, 1, hp2Succ0, hp2EditPrereqDrift, u2.control.handoff,
      rfl, ⟨hp2_auth_prereq_drift, rfl⟩, hFrozenD, hSyncD, rfl⟩)
  obtain ⟨p2D, hp2D, hP2D, hEnv2D⟩ :=
    hp_lift u2D .putTaskDocument hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl)
      (.editSpec 1 hp2Succ0 hp2EditPrereqDrift u2.control.handoff rfl hp2_auth_prereq_drift rfl hFrozenD hSyncD hReady0) hAllow2D

  have hNotMatch2D : ¬ u2D.board.authBindingMatches hp2Auth0 :=
    specEdit_contract_change_invalidates_auth hBoardInv2 rfl rfl (.inl hp2_prereq_dig_ne)
  have hNoAuth2D : ¬ u2D.board.hasMatchingAuth u2D.control 1 2 :=
    specEdit_contract_change_clears_matching_auth hBoardInv2 rfl (fun b hb _ _ => by
      rcases List.mem_singleton.mp hb with rfl; exact .inl hp2_prereq_dig_ne)

  let wHeadD : TaskWrite c u2D := {
    kind := .claim, index := 0, m := hpPredLinked, n := hpPredClaimed
    event := ⟨"claim", [boolV true]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hpHC1
    selected := rfl, active := .inl rfl, id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl⟩, lease := hp_sc_claim, card := .inr (by decide)
    contract := .head (hp_has_edge_12 rfl rfl rfl rfl) (hp_not_succ_1 rfl rfl rfl) (.inl rfl)
      rfl rfl true true true hp_hc_claimHead
    valid := { hpPredClaimed_inv with } }
  let u3D := wHeadD.apply
  have hAllow3D : entryAllows .postTaskClaim u2D u3D :=
    .inl ⟨c, wHeadD, rfl, by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide, rfl⟩
  obtain ⟨p3D, hp3D, hP3D, hEnv3D⟩ :=
    hp_lift u3D .postTaskClaim hP2D hEnv2D (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl)
      (.taskWrite wHeadD (by show TaskMutation.claim ≠ .handoff; decide)
        (fun _ => ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩) hReady0 (fun h => by cases h.1) rfl)
      hAllow3D

  have hNoMatch3D : ¬ u3D.board.hasMatchingAuth u3D.control 1 2 := by
    rintro ⟨b, hb, _, _, ⟨n, hn, hnId, _, hnDig, _, _⟩⟩
    rcases List.mem_singleton.mp hb with rfl
    change n ∈ [hpPredClaimed, hp2SuccDrift, hpOther0] at hn
    simp only [List.mem_cons, List.not_mem_nil, or_false] at hn
    rcases hn with rfl | rfl | rfl
    · cases hnId
    · exact hp2_prereq_dig_ne hnDig
    · cases hnId

  have hNoPending3D : ∀ v, entryAllows .postTaskHandoff (project p3D) v →
      lookup "intentState" v.control.handoff ≠ some (enumV 1) := by
    rw [hP3D]; intro v hR
    exact route_postTaskHandoff_unmatched_auth_no_pending rfl rfl rfl hNoMatch3D hR

  let wCommitD : TaskWrite c u3D := {
    kind := .handoff, index := 0, m := hpPredClaimed, n := hpPredHandedOff
    event := ⟨"leave", [natV 1, natV 1, boolV false]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hpHC3NoAuth
    selected := rfl, active := .inr (.inl rfl), id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl, rfl⟩, lease := hp_sc_leave, card := .inr (by decide)
    contract := .first (hp_has_edge_12 rfl rfl rfl rfl) rfl rfl rfl true true true hp_hc_commitHandoff_noAuth
    valid := { hpPredHandedOff_inv with } }
  let xCommitD : HandoffCommit c u3D := {
    pred := 1, succ := 2, edge := hp_has_edge_12 rfl rfl rfl rfl, activeEdge := rfl, write := wCommitD
    authTargetMatch := ⟨(fun h => by
      change lookup "intentState" (HandoffContract.enc hpHC3NoAuth) = some (enumV 1) at h
      have h0 : lookup "intentState" (HandoffContract.enc hpHC3NoAuth) = some (enumV 0) := by decide
      rw [h0] at h; cases h),
      (fun ⟨hm, _⟩ => (hNoMatch3D hm).elim)⟩
    isPred := rfl, isHandoff := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    succTodo := ⟨hp2SuccDrift, by change hp2SuccDrift ∈ [hpPredClaimed, hp2SuccDrift, hpOther0]; simp, rfl, rfl⟩
    nextOrder := initJoint, orderEffect := .noneApplicable (fun h => by cases h.1) hp_so_no_supersede0 }
  let u4D := xCommitD.apply
  have hAllow4D : entryAllows .postTaskHandoff u3D u4D := .inl ⟨c, xCommitD, rfl⟩
  obtain ⟨p4D, hp4D, hP4D, hEnv4D⟩ :=
    hp_lift u4D .postTaskHandoff hP3D hEnv3D (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) (.handoffCommit xCommitD hReady0 rfl) hAllow4D

  let u5D : UnifiedState := { u4D with control := { u4D.control with handoff := HandoffContract.enc hpHC4NoAuth } }
  have hStep5D : UnifiedStep c u4D u5D :=
    .stepControl (.handoffStandalone hReady0.1 hReady0.2 (.inl rfl) hp_hc_stopWrite_noAuth)
  have hAllow5D : entryAllows .postTaskHandoffStopWrite u4D u5D :=
    ⟨c.control.handoff, _, _, hp_hc_stopWrite_noAuth, rfl, rfl⟩
  obtain ⟨p5D, hp5D, hP5D, _⟩ :=
    hp_lift u5D .postTaskHandoffStopWrite hP4D hEnv4D (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) hStep5D hAllow5D

  have hNoMatch5D : ¬ u5D.board.hasMatchingAuth u5D.control 1 2 := by
    rintro ⟨b, hb, _, _, ⟨n, hn, hnId, _, hnDig, _, _⟩⟩
    rcases List.mem_singleton.mp hb with rfl
    change n ∈ [hpPredHandedOff, hp2SuccDrift, hpOther0] at hn
    simp only [List.mem_cons, List.not_mem_nil, or_false] at hn
    rcases hn with rfl | rfl | rfl
    · cases hnId
    · exact hp2_prereq_dig_ne hnDig
    · cases hnId

  have hIntentsNoop5D : ∀ v, entryAllows .postHandoffIntents (project p5D) v → v = project p5D := by
    rw [hP5D]; intro v hR
    exact route_postHandoffIntents_unmatched_auth_noop rfl hNoMatch5D hR
  have hRefuseOrders5D : ∀ v, entryAllows .postStartOrders (project p5D) v →
      lookup "intentState" v.control.handoff ≠ some (enumV 2) := by
    rw [hP5D]; intro v hR
    exact (route_postStartOrders_unmatched_auth_no_auto_order rfl (by decide) (by decide) rfl hNoMatch5D hR).1

  have hFrozenR : SpecEdit.frozenChainGuard u2 hp2Succ0 hp2EditReorder := fun _ => rfl
  have hSyncR : SpecEdit.handoffSync c.control.handoff u2 1 hp2Succ0 hp2EditReorder u2.control.handoff :=
    .inr ⟨(fun _ h => by cases h), rfl⟩
  let u2R : UnifiedState := { u2 with board := edit u2.board 1 hp2Succ0 hp2EditReorder, control := { u2.control with handoff := u2.control.handoff } }
  have hAllow2R : entryAllows .putTaskDocument u2 u2R :=
    .inr (.inl ⟨c.control.handoff, 1, hp2Succ0, hp2EditReorder, u2.control.handoff,
      rfl, ⟨hp2_auth_reorder, rfl⟩, hFrozenR, hSyncR, rfl⟩)
  obtain ⟨p2R, hp2R, hP2R, hEnv2R⟩ :=
    hp_lift u2R .putTaskDocument hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl)
      (.editSpec 1 hp2Succ0 hp2EditReorder u2.control.handoff rfl hp2_auth_reorder rfl hFrozenR hSyncR hReady0) hAllow2R

  have hReorderChangedFalse : hp2EditReorder.contractChanged hp2Succ0 = false := by
    change ((hp2EditReorder.git.target != hp2Succ0.git.target) || (hp2BodyReorder.contractDigest != hp2Succ0.contractDigest)) = false
    rw [hp2_reorder_contract_eq]; decide
  have hReorderMatch : u2R.board.authBindingMatches hp2Auth0 :=
    specEdit_non_contract_preserves_auth rfl hReorderChangedFalse hMatch0
  have hMatchReorderGen : ∀ {mt : BoardState} {a : MemberSlot}, mt.members = [a, hp2SuccReorder, hpOther0] →
      a.taskID = 1 → a.handoffTo = some 2 → mt.authBindingMatches hp2Auth0 := fun hm h1 h2 =>
    ⟨hp2SuccReorder, by rw [hm]; simp, rfl, rfl, hp2_reorder_dig_eq, rfl, hp_has_edge_12 hm h1 h2 rfl⟩

  let wHeadR : TaskWrite c u2R := {
    kind := .claim, index := 0, m := hpPredLinked, n := hpPredClaimed
    event := ⟨"claim", [boolV true]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hpHC1
    selected := rfl, active := .inl rfl, id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl⟩, lease := hp_sc_claim, card := .inr (by decide)
    contract := .head (hp_has_edge_12 rfl rfl rfl rfl) (hp_not_succ_1 rfl rfl rfl) (.inl rfl)
      rfl rfl true true true hp_hc_claimHead
    valid := { hpPredClaimed_inv with } }
  let u3R := wHeadR.apply
  have hAllow3R : entryAllows .postTaskClaim u2R u3R :=
    .inl ⟨c, wHeadR, rfl, by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide, rfl⟩
  obtain ⟨p3R, hp3R, hP3R, hEnv3R⟩ :=
    hp_lift u3R .postTaskClaim hP2R hEnv2R (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl)
      (.taskWrite wHeadR (by show TaskMutation.claim ≠ .handoff; decide)
        (fun _ => ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩) hReady0 (fun h => by cases h.1) rfl)
      hAllow3R

  let wCommitR : TaskWrite c u3R := {
    kind := .handoff, index := 0, m := hpPredClaimed, n := hpPredHandedOff
    event := ⟨"leave", [natV 1, natV 1, boolV false]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hpHC3
    selected := rfl, active := .inr (.inl rfl), id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl, rfl⟩, lease := hp_sc_leave, card := .inr (by decide)
    contract := .firstWithAuth (hp_has_edge_12 rfl rfl rfl rfl) rfl rfl rfl
      (by decide : lookup "authStatus" (HandoffContract.enc hpHC1) = some (enumV 0))
      hp_hc_grantAuth true true true hp_hc_commitHandoff
    valid := { hpPredHandedOff_inv with } }
  let xCommitR : HandoffCommit c u3R := {
    pred := 1, succ := 2, edge := hp_has_edge_12 rfl rfl rfl rfl, activeEdge := rfl, write := wCommitR
    authTargetMatch := ⟨fun _ => ⟨⟨hp2Auth0, List.mem_cons_self, rfl, rfl, hMatchReorderGen rfl rfl rfl⟩,
      .inl (by decide : lookup "authStatus" (HandoffContract.enc hpHC1) = some (enumV 0))⟩,
      fun _ => (by decide : lookup "intentState" (HandoffContract.enc hpHC3) = some (enumV 1))⟩
    isPred := rfl, isHandoff := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    succTodo := ⟨hp2SuccReorder, by change hp2SuccReorder ∈ [hpPredClaimed, hp2SuccReorder, hpOther0]; simp, rfl, rfl⟩
    nextOrder := initJoint, orderEffect := .noneApplicable (fun h => by cases h.1) hp_so_no_supersede0 }
  let u4R := xCommitR.apply
  have hAllow4R : entryAllows .postTaskHandoff u3R u4R := .inl ⟨c, xCommitR, rfl⟩
  obtain ⟨p4R, hp4R, hP4R, hEnv4R⟩ :=
    hp_lift u4R .postTaskHandoff hP3R hEnv3R (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) (.handoffCommit xCommitR hReady0 rfl) hAllow4R

  let u5R : UnifiedState := { u4R with control := { u4R.control with handoff := HandoffContract.enc hpHC4 } }
  have hStep5R : UnifiedStep c u4R u5R :=
    .stepControl (.handoffStandalone hReady0.1 hReady0.2 (.inl rfl) hp_hc_stopWrite)
  have hAllow5R : entryAllows .postTaskHandoffStopWrite u4R u5R :=
    ⟨c.control.handoff, _, _, hp_hc_stopWrite, rfl, rfl⟩
  obtain ⟨p5R, hp5R, hP5R, hEnv5R⟩ :=
    hp_lift u5R .postTaskHandoffStopWrite hP4R hEnv4R (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) hStep5R hAllow5R

  let xOrderR : HandoffOrderCreate c u5R := {
    pred := 1, succ := 2, edge := hp_has_edge_12 rfl rfl rfl rfl, activeEdge := rfl
    predHandedOff := ⟨hpPredHandedOff, by change hpPredHandedOff ∈ [hpPredHandedOff, hp2SuccReorder, hpOther0]; simp, rfl, rfl⟩
    taskID := 2, isSucc := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    target := ⟨hp2SuccReorder, by change hp2SuccReorder ∈ [hpPredHandedOff, hp2SuccReorder, hpOther0]; simp, rfl, rfl, rfl, rfl⟩
    sameHost := true, auto := true, autoAuth := fun _ => ⟨hp2Auth0, List.mem_cons_self, rfl, rfl, hMatchReorderGen rfl rfl rfl⟩
    handoff := HandoffContract.enc hpHC5, contract := hp_hc_orderSucc
    nextOrder := hpOrdPending, order := .fresh (hp_step_create c.startOrderAuth) hp_so_create rfl, unbound := rfl }
  let u6R := xOrderR.apply
  have hAllow6R : entryAllows .postStartOrders u5R u6R := .inr (.inr ⟨c, xOrderR, rfl⟩)
  obtain ⟨p6R, hp6R, hP6R, _⟩ :=
    hp_lift u6R .postStartOrders hP5R hEnv5R (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) (.handoffOrderCreate xOrderR hReady0) hAllow6R

  have pathD : WorkflowProgress.Path (ProdStep c) p0 p5D :=
    path02.append (.cons hp2D (.cons hp3D (.cons hp4D (.cons hp5D (.nil _)))))
  have pathR : WorkflowProgress.Path (ProdStep c) p0 p6R :=
    path02.append (.cons hp2R (.cons hp3R (.cons hp4R (.cons hp5R (.cons hp6R (.nil _))))))
  refine ⟨p1, p2, p2D, p3D, p4D, p5D, p2R, p3R, p4R, p5R, p6R, hWf0,
    hp1, hP1.symm ▸ hAllow1, hp2, hP1.symm ▸ hP2.symm ▸ hAllow2, hP2.symm ▸ hMatch0,
    hp2D, hP2.symm ▸ hP2D.symm ▸ hAllow2D, hp2_prereq_dig_ne,
    hP2D.symm ▸ hNotMatch2D, hP2D.symm ▸ hNoAuth2D,
    hp3D, hP2D.symm ▸ hP3D.symm ▸ hAllow3D, hNoPending3D,
    hp4D, hP3D.symm ▸ hP4D.symm ▸ hAllow4D,
    by rw [hP4D]; exact (by decide : lookup "intentState" (HandoffContract.enc hpHC3NoAuth) = some (enumV 0)),
    hp5D, hP4D.symm ▸ hP5D.symm ▸ hAllow5D, hIntentsNoop5D, hRefuseOrders5D,
    (prod_refines_unified_terminal_path pathD hWf0).1,
    hp2R, hP2.symm ▸ hP2R.symm ▸ hAllow2R, hp2_reorder_contract_eq,
    hReorderChangedFalse, hp2_reorder_change0, rfl, hP2R.symm ▸ hReorderMatch,
    hp3R, hP2R.symm ▸ hP3R.symm ▸ hAllow3R,
    hp4R, hP3R.symm ▸ hP4R.symm ▸ hAllow4R,
    by rw [hP4R]; exact (by decide : lookup "intentState" (HandoffContract.enc hpHC3) = some (enumV 1)),
    hp5R, hP4R.symm ▸ hP5R.symm ▸ hAllow5R,
    hp6R, hP5R.symm ▸ hP6R.symm ▸ hAllow6R,
    by rw [hP6R]; exact (by decide : lookup "intentState" (HandoffContract.enc hpHC5) = some (enumV 2)),
    by rw [hP6R]; rfl,
    (prod_refines_unified_terminal_path pathR hWf0).1⟩

private def hp3Lines0 : List String :=
  ["- INTEGRATION_TARGET: v2", "## GOAL", "B", "##  ACCEPTANCE_CRITERIA", "- [ ] example",
   "## ACCEPTANCE_CRITERIA", "- [ ] c1", "## IMPLEMENTATION", "n0"]
private def hp3LinesCriterionDrift : List String :=
  ["- INTEGRATION_TARGET: v2", "## GOAL", "B", "##  ACCEPTANCE_CRITERIA", "- [ ] example",
   "## ACCEPTANCE_CRITERIA", "- [ ] c2", "## IMPLEMENTATION", "n0"]
private def hp3LinesDecoyEdit : List String :=
  ["- INTEGRATION_TARGET: v2", "## GOAL", "B", "##  ACCEPTANCE_CRITERIA", "- [ ] example2",
   "## ACCEPTANCE_CRITERIA", "- [ ] c1", "## IMPLEMENTATION", "n0"]

private def hp3BodyCriterionDrift : BoardText := ⟨hp3LinesCriterionDrift, false, none⟩
private def hp3BodyDecoyEdit : BoardText := ⟨hp3LinesDecoyEdit, false, none⟩
private def hp3Succ0 : MemberSlot := hpSlot 2 "task-succ" hp3Lines0
private def hp3Board0 : BoardState := ⟨⟨4⟩, [hpPred0, hp3Succ0, hpOther0], []⟩
private def hp3Prod0 (cfg : UnifiedConfig) : ProdState := hpProdWith hp3Board0 cfg

private theorem hp3Board0_inv : BoardInv hp3Board0 := by
  refine ⟨by decide, ?_⟩
  intro m hm
  simp only [hp3Board0, List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl <;>
    exact ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide,
      fun _ => ⟨rfl, rfl⟩, (fun h => by cases h), (fun h => by cases h),
      fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private theorem hp3Prod0_wf (cfg : UnifiedConfig) : ProdWellFormed (hpConfig cfg) (hp3Prod0 cfg) :=
  hpProdWith_wf hp3Board0_inv cfg

private def hp3EditCriterionDrift : SpecEdit := {
  key := 25, scope := 1, taskID := 2, expected := 1, generation := 0, tokenGen := 0, holderTask := 0,
  git := ⟨"task-succ", "v2"⟩, digest := hp3BodyCriterionDrift.original, received := hp3BodyCriterionDrift.original,
  body := hp3BodyCriterionDrift, path := "spec.md", decision := "DEC-CRITERION" }

private def hp3EditDecoyEdit : SpecEdit := {
  key := 26, scope := 1, taskID := 2, expected := 1, generation := 0, tokenGen := 0, holderTask := 0,
  git := ⟨"task-succ", "v2"⟩, digest := hp3BodyDecoyEdit.original, received := hp3BodyDecoyEdit.original,
  body := hp3BodyDecoyEdit, path := "spec.md", decision := "" }

private def hp3SuccDrift : MemberSlot := hp3EditCriterionDrift.apply hp3Succ0
private def hp3SuccDecoyEdit : MemberSlot := hp3EditDecoyEdit.apply hp3Succ0
private def hp3Auth0 : HandoffAuthBinding := ⟨2, some 1, none, hp3Succ0.contractDigest, "v2"⟩

private theorem hp3_criterion_dig_ne : hp3EditCriterionDrift.body.contractDigest ≠ hp3Auth0.contractDigest := by
  change contractDigestOfLines hp3LinesCriterionDrift ≠ contractDigestOfLines hp3Lines0
  decide

private theorem hp3_decoy_edit_contract_eq : hp3BodyDecoyEdit.contractDigest = hp3Succ0.contractDigest := by
  change contractDigestOfLines hp3LinesDecoyEdit = contractDigestOfLines hp3Lines0
  rfl

private theorem hp3_decoy_edit_raw_eq : hp3BodyDecoyEdit.rawFrozenDigest = hp3Succ0.rawFrozenDigest := by
  change rawFrozenDigestOfLines hp3LinesDecoyEdit = rawFrozenDigestOfLines hp3Lines0
  rfl

private theorem hp3_decoy_edit_change0 : hp3EditDecoyEdit.change hp3Succ0 = 0 := by
  have h1 : hp3EditDecoyEdit.contractChanged hp3Succ0 = false := by
    change ((hp3EditDecoyEdit.git.target != hp3Succ0.git.target) || (hp3BodyDecoyEdit.contractDigest != hp3Succ0.contractDigest)) = false
    rw [hp3_decoy_edit_contract_eq]; decide
  have h2 : hp3EditDecoyEdit.ticksOnlyChange hp3Succ0 = false := by
    change (!(hp3EditDecoyEdit.contractChanged hp3Succ0) && (hp3BodyDecoyEdit.rawFrozenDigest != hp3Succ0.rawFrozenDigest)) = false
    rw [h1, hp3_decoy_edit_raw_eq]; decide
  simp [SpecEdit.change, h1, h2]

private theorem hp3_auth_criterion_drift : hp3EditCriterionDrift.authorized ⟨4⟩ hp3Succ0 := by
  have hDig : hp3EditCriterionDrift.digest = hp3EditCriterionDrift.received := by dsimp only [hp3EditCriterionDrift]
  have hOrig : hp3EditCriterionDrift.body.original = hp3EditCriterionDrift.received := by dsimp only [hp3EditCriterionDrift]
  have hCh : hp3EditCriterionDrift.change hp3Succ0 = 2 := by
    have h1 : hp3EditCriterionDrift.contractChanged hp3Succ0 = true := by
      change ((hp3EditCriterionDrift.git.target != hp3Succ0.git.target) || (hp3BodyCriterionDrift.contractDigest != hp3Succ0.contractDigest)) = true
      have hne : (hp3BodyCriterionDrift.contractDigest != hp3Succ0.contractDigest) = true := bne_iff_ne.mpr hp3_criterion_dig_ne
      rw [hne]; decide
    simp [SpecEdit.change, h1]
  have hUp : CardLifecycle.UpdateOk hp3Succ0.card (hp3EditCriterionDrift.change hp3Succ0) hp3EditCriterionDrift.approved := by
    rw [hCh]; exact ⟨by decide, .inr (.inr (.inl (by decide)))⟩
  exact SpecEdit.authorized_of_unclaimed rfl rfl rfl hDig hOrig
    (by decide) (by decide) (by decide) (by decide)
    (fun h => (h rfl).elim) rfl rfl (by decide) hUp (by decide)

private theorem hp3_auth_decoy_edit : hp3EditDecoyEdit.authorized ⟨4⟩ hp3Succ0 := by
  have hDig : hp3EditDecoyEdit.digest = hp3EditDecoyEdit.received := by dsimp only [hp3EditDecoyEdit]
  have hOrig : hp3EditDecoyEdit.body.original = hp3EditDecoyEdit.received := by dsimp only [hp3EditDecoyEdit]
  have hUp : CardLifecycle.UpdateOk hp3Succ0.card (hp3EditDecoyEdit.change hp3Succ0) hp3EditDecoyEdit.approved := by
    rw [hp3_decoy_edit_change0]; exact ⟨by decide, .inl rfl⟩
  exact SpecEdit.authorized_of_unclaimed rfl rfl rfl hDig hOrig
    (by decide) (by decide) (by decide) (by decide)
    (fun h => (h rfl).elim) rfl rfl (by decide) hUp (by decide)

private theorem hp3_decoy_edit_dig_eq : hp3SuccDecoyEdit.contractDigest = hp3Auth0.contractDigest :=
  hp3_decoy_edit_contract_eq

theorem witness_decoy_heading_criterion_drift_and_decoy_edit_invariance (cfg : UnifiedConfig) :
    let c := hpConfig cfg
    let p0 := hp3Prod0 cfg
    ∃ pLinked pAuthed
      pDrift pDriftClaim pDriftHandoff pDriftStop
      pDecoy pDecoyClaim pDecoyHandoff pDecoyStop pDecoyOrdered,
      ProdWellFormed c p0 ∧
      ProdStep c p0 pLinked ∧ entryAllows .putTaskDocument (project p0) (project pLinked) ∧
      ProdStep c pLinked pAuthed ∧ entryAllows .postStartAuthorizations (project pLinked) (project pAuthed) ∧
      (project pAuthed).board.authBindingMatches hp3Auth0 ∧
      ProdStep c pAuthed pDrift ∧ entryAllows .putTaskDocument (project pAuthed) (project pDrift) ∧
      hp3BodyCriterionDrift.contractDigest ≠ hp3Auth0.contractDigest ∧
      ¬ (project pDrift).board.authBindingMatches hp3Auth0 ∧
      ¬ (project pDrift).board.hasMatchingAuth (project pDrift).control 1 2 ∧
      ProdStep c pDrift pDriftClaim ∧ entryAllows .postTaskClaim (project pDrift) (project pDriftClaim) ∧
      (∀ v, entryAllows .postTaskHandoff (project pDriftClaim) v →
        lookup "intentState" v.control.handoff ≠ some (enumV 1)) ∧
      ProdStep c pDriftClaim pDriftHandoff ∧ entryAllows .postTaskHandoff (project pDriftClaim) (project pDriftHandoff) ∧
      lookup "intentState" (project pDriftHandoff).control.handoff = some (enumV 0) ∧
      ProdStep c pDriftHandoff pDriftStop ∧ entryAllows .postTaskHandoffStopWrite (project pDriftHandoff) (project pDriftStop) ∧
      (∀ v, entryAllows .postHandoffIntents (project pDriftStop) v → v = project pDriftStop) ∧
      (∀ v, entryAllows .postStartOrders (project pDriftStop) v →
        lookup "intentState" v.control.handoff ≠ some (enumV 2)) ∧
      ProdWellFormed c pDriftStop ∧
      ProdStep c pAuthed pDecoy ∧ entryAllows .putTaskDocument (project pAuthed) (project pDecoy) ∧
      hp3BodyDecoyEdit.contractDigest = hp3Succ0.contractDigest ∧
      hp3EditDecoyEdit.contractChanged hp3Succ0 = false ∧
      hp3EditDecoyEdit.change hp3Succ0 = 0 ∧
      hp3SuccDecoyEdit.cardRev = 2 ∧
      (project pDecoy).board.authBindingMatches hp3Auth0 ∧
      ProdStep c pDecoy pDecoyClaim ∧ entryAllows .postTaskClaim (project pDecoy) (project pDecoyClaim) ∧
      ProdStep c pDecoyClaim pDecoyHandoff ∧ entryAllows .postTaskHandoff (project pDecoyClaim) (project pDecoyHandoff) ∧
      lookup "intentState" (project pDecoyHandoff).control.handoff = some (enumV 1) ∧
      ProdStep c pDecoyHandoff pDecoyStop ∧ entryAllows .postTaskHandoffStopWrite (project pDecoyHandoff) (project pDecoyStop) ∧
      ProdStep c pDecoyStop pDecoyOrdered ∧ entryAllows .postStartOrders (project pDecoyStop) (project pDecoyOrdered) ∧
      lookup "intentState" (project pDecoyOrdered).control.handoff = some (enumV 2) ∧
      (taskOrder (project pDecoyOrdered).control (project pDecoyOrdered).startOrder 2).ord = ⟨1, 0⟩ ∧
      ProdWellFormed c pDecoyOrdered := by
  intro c p0
  have hWf0 := hp3Prod0_wf cfg
  have hEnv0 : HpEnvInv p0 := ⟨rfl, rfl, fun _ _ _ => by simp [p0, hp3Prod0, hpProdWith]⟩
  have hReady0 : WritesReady (project p0).control :=
    ⟨servingControlPlane_ready c.control 0 (fun _ => 0),
     servingControlPlane_policyBindingReady c.control 0 (fun _ => 0)⟩
  let u0 := project p0

  let xLink : HandoffLinkEdit u0 := {
    index := 0, pred := hpPred0, succ := hp3Succ0, slot := rfl
    succMem := by change hp3Succ0 ∈ [hpPred0, hp3Succ0, hpOther0]; simp
    distinct := by show (1 : Nat) ≠ 2; decide
    predTodo := rfl, predUnclaimed := rfl, succTodo := rfl, notFrozen := rfl, noPredLink := rfl
    noExistingIncoming := fun ⟨p, hp⟩ => hp_no_edge0 rfl rfl p 2 hp
    noTwoCycle := by decide
    noOpenSuccOrder := ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩ }
  let u1 := xLink.apply
  have hAllow1 : entryAllows .putTaskDocument u0 u1 := .inr (.inr (.inl ⟨xLink, rfl⟩))
  obtain ⟨p1, hp1, hP1, hEnv1⟩ :=
    hp_lift u1 .putTaskDocument rfl hEnv0 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) (.linkHandoffEdge xLink hReady0 rfl) hAllow1

  have hMatch0 : u1.board.authBindingMatches hp3Auth0 :=
    ⟨hp3Succ0, by change hp3Succ0 ∈ [hpPredLinked, hp3Succ0, hpOther0]; simp, rfl, rfl, rfl, rfl,
      hp_has_edge_12 rfl rfl rfl rfl⟩
  let xGrant : HandoffGrantAuth c u1 := {
    bindings := [hp3Auth0], nonEmpty := by decide
    allMatch := fun b hb => by rcases List.mem_singleton.mp hb with rfl; exact hMatch0
    handoff := u1.control.handoff
    effect := .inr ⟨(fun _ _ _ h => by cases h), rfl⟩ }
  let u2 := xGrant.apply
  have hAllow2 : entryAllows .postStartAuthorizations u1 u2 := ⟨c, xGrant, rfl⟩
  obtain ⟨p2, hp2, hP2, hEnv2⟩ :=
    hp_lift u2 .postStartAuthorizations hP1 hEnv1 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) (.handoffGrantAuth xGrant hReady0) hAllow2

  have path02 : WorkflowProgress.Path (ProdStep c) p0 p2 := .cons hp1 (.cons hp2 (.nil _))
  have hBoardInv2 : BoardInv u2.board := hP2 ▸ (prod_refines_unified_terminal_path path02 hWf0).1.unifiedInv.boardInv

  have hFrozenD : SpecEdit.frozenChainGuard u2 hp3Succ0 hp3EditCriterionDrift := fun _ => rfl
  have hSyncD : SpecEdit.handoffSync c.control.handoff u2 1 hp3Succ0 hp3EditCriterionDrift u2.control.handoff :=
    .inr ⟨(fun _ h => by cases h), rfl⟩
  let u2D : UnifiedState := { u2 with board := edit u2.board 1 hp3Succ0 hp3EditCriterionDrift, control := { u2.control with handoff := u2.control.handoff } }
  have hAllow2D : entryAllows .putTaskDocument u2 u2D :=
    .inr (.inl ⟨c.control.handoff, 1, hp3Succ0, hp3EditCriterionDrift, u2.control.handoff,
      rfl, ⟨hp3_auth_criterion_drift, rfl⟩, hFrozenD, hSyncD, rfl⟩)
  obtain ⟨p2D, hp2D, hP2D, hEnv2D⟩ :=
    hp_lift u2D .putTaskDocument hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl)
      (.editSpec 1 hp3Succ0 hp3EditCriterionDrift u2.control.handoff rfl hp3_auth_criterion_drift rfl hFrozenD hSyncD hReady0) hAllow2D

  have hNotMatch2D : ¬ u2D.board.authBindingMatches hp3Auth0 :=
    specEdit_contract_change_invalidates_auth hBoardInv2 rfl rfl (.inl hp3_criterion_dig_ne)
  have hNoAuth2D : ¬ u2D.board.hasMatchingAuth u2D.control 1 2 :=
    specEdit_contract_change_clears_matching_auth hBoardInv2 rfl (fun b hb _ _ => by
      rcases List.mem_singleton.mp hb with rfl; exact .inl hp3_criterion_dig_ne)

  let wHeadD : TaskWrite c u2D := {
    kind := .claim, index := 0, m := hpPredLinked, n := hpPredClaimed
    event := ⟨"claim", [boolV true]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hpHC1
    selected := rfl, active := .inl rfl, id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl⟩, lease := hp_sc_claim, card := .inr (by decide)
    contract := .head (hp_has_edge_12 rfl rfl rfl rfl) (hp_not_succ_1 rfl rfl rfl) (.inl rfl)
      rfl rfl true true true hp_hc_claimHead
    valid := { hpPredClaimed_inv with } }
  let u3D := wHeadD.apply
  have hAllow3D : entryAllows .postTaskClaim u2D u3D :=
    .inl ⟨c, wHeadD, rfl, by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide, rfl⟩
  obtain ⟨p3D, hp3D, hP3D, hEnv3D⟩ :=
    hp_lift u3D .postTaskClaim hP2D hEnv2D (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl)
      (.taskWrite wHeadD (by show TaskMutation.claim ≠ .handoff; decide)
        (fun _ => ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩) hReady0 (fun h => by cases h.1) rfl)
      hAllow3D

  have hNoMatch3D : ¬ u3D.board.hasMatchingAuth u3D.control 1 2 := by
    rintro ⟨b, hb, _, _, ⟨n, hn, hnId, _, hnDig, _, _⟩⟩
    rcases List.mem_singleton.mp hb with rfl
    change n ∈ [hpPredClaimed, hp3SuccDrift, hpOther0] at hn
    simp only [List.mem_cons, List.not_mem_nil, or_false] at hn
    rcases hn with rfl | rfl | rfl
    · cases hnId
    · exact hp3_criterion_dig_ne hnDig
    · cases hnId

  have hNoPending3D : ∀ v, entryAllows .postTaskHandoff (project p3D) v →
      lookup "intentState" v.control.handoff ≠ some (enumV 1) := by
    rw [hP3D]; intro v hR
    exact route_postTaskHandoff_unmatched_auth_no_pending rfl rfl rfl hNoMatch3D hR

  let wCommitD : TaskWrite c u3D := {
    kind := .handoff, index := 0, m := hpPredClaimed, n := hpPredHandedOff
    event := ⟨"leave", [natV 1, natV 1, boolV false]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hpHC3NoAuth
    selected := rfl, active := .inr (.inl rfl), id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl, rfl⟩, lease := hp_sc_leave, card := .inr (by decide)
    contract := .first (hp_has_edge_12 rfl rfl rfl rfl) rfl rfl rfl true true true hp_hc_commitHandoff_noAuth
    valid := { hpPredHandedOff_inv with } }
  let xCommitD : HandoffCommit c u3D := {
    pred := 1, succ := 2, edge := hp_has_edge_12 rfl rfl rfl rfl, activeEdge := rfl, write := wCommitD
    authTargetMatch := ⟨(fun h => by
      change lookup "intentState" (HandoffContract.enc hpHC3NoAuth) = some (enumV 1) at h
      have h0 : lookup "intentState" (HandoffContract.enc hpHC3NoAuth) = some (enumV 0) := by decide
      rw [h0] at h; cases h),
      (fun ⟨hm, _⟩ => (hNoMatch3D hm).elim)⟩
    isPred := rfl, isHandoff := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    succTodo := ⟨hp3SuccDrift, by change hp3SuccDrift ∈ [hpPredClaimed, hp3SuccDrift, hpOther0]; simp, rfl, rfl⟩
    nextOrder := initJoint, orderEffect := .noneApplicable (fun h => by cases h.1) hp_so_no_supersede0 }
  let u4D := xCommitD.apply
  have hAllow4D : entryAllows .postTaskHandoff u3D u4D := .inl ⟨c, xCommitD, rfl⟩
  obtain ⟨p4D, hp4D, hP4D, hEnv4D⟩ :=
    hp_lift u4D .postTaskHandoff hP3D hEnv3D (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) (.handoffCommit xCommitD hReady0 rfl) hAllow4D

  let u5D : UnifiedState := { u4D with control := { u4D.control with handoff := HandoffContract.enc hpHC4NoAuth } }
  have hStep5D : UnifiedStep c u4D u5D :=
    .stepControl (.handoffStandalone hReady0.1 hReady0.2 (.inl rfl) hp_hc_stopWrite_noAuth)
  have hAllow5D : entryAllows .postTaskHandoffStopWrite u4D u5D :=
    ⟨c.control.handoff, _, _, hp_hc_stopWrite_noAuth, rfl, rfl⟩
  obtain ⟨p5D, hp5D, hP5D, _⟩ :=
    hp_lift u5D .postTaskHandoffStopWrite hP4D hEnv4D (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) hStep5D hAllow5D

  have hNoMatch5D : ¬ u5D.board.hasMatchingAuth u5D.control 1 2 := by
    rintro ⟨b, hb, _, _, ⟨n, hn, hnId, _, hnDig, _, _⟩⟩
    rcases List.mem_singleton.mp hb with rfl
    change n ∈ [hpPredHandedOff, hp3SuccDrift, hpOther0] at hn
    simp only [List.mem_cons, List.not_mem_nil, or_false] at hn
    rcases hn with rfl | rfl | rfl
    · cases hnId
    · exact hp3_criterion_dig_ne hnDig
    · cases hnId

  have hIntentsNoop5D : ∀ v, entryAllows .postHandoffIntents (project p5D) v → v = project p5D := by
    rw [hP5D]; intro v hR
    exact route_postHandoffIntents_unmatched_auth_noop rfl hNoMatch5D hR
  have hRefuseOrders5D : ∀ v, entryAllows .postStartOrders (project p5D) v →
      lookup "intentState" v.control.handoff ≠ some (enumV 2) := by
    rw [hP5D]; intro v hR
    exact (route_postStartOrders_unmatched_auth_no_auto_order rfl (by decide) (by decide) rfl hNoMatch5D hR).1

  have hFrozenR : SpecEdit.frozenChainGuard u2 hp3Succ0 hp3EditDecoyEdit := fun _ => rfl
  have hSyncR : SpecEdit.handoffSync c.control.handoff u2 1 hp3Succ0 hp3EditDecoyEdit u2.control.handoff :=
    .inr ⟨(fun _ h => by cases h), rfl⟩
  let u2R : UnifiedState := { u2 with board := edit u2.board 1 hp3Succ0 hp3EditDecoyEdit, control := { u2.control with handoff := u2.control.handoff } }
  have hAllow2R : entryAllows .putTaskDocument u2 u2R :=
    .inr (.inl ⟨c.control.handoff, 1, hp3Succ0, hp3EditDecoyEdit, u2.control.handoff,
      rfl, ⟨hp3_auth_decoy_edit, rfl⟩, hFrozenR, hSyncR, rfl⟩)
  obtain ⟨p2R, hp2R, hP2R, hEnv2R⟩ :=
    hp_lift u2R .putTaskDocument hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl)
      (.editSpec 1 hp3Succ0 hp3EditDecoyEdit u2.control.handoff rfl hp3_auth_decoy_edit rfl hFrozenR hSyncR hReady0) hAllow2R

  have hDecoyChangedFalse : hp3EditDecoyEdit.contractChanged hp3Succ0 = false := by
    change ((hp3EditDecoyEdit.git.target != hp3Succ0.git.target) || (hp3BodyDecoyEdit.contractDigest != hp3Succ0.contractDigest)) = false
    rw [hp3_decoy_edit_contract_eq]; decide
  have hDecoyMatch : u2R.board.authBindingMatches hp3Auth0 :=
    specEdit_non_contract_preserves_auth rfl hDecoyChangedFalse hMatch0
  have hMatchDecoyGen : ∀ {mt : BoardState} {a : MemberSlot}, mt.members = [a, hp3SuccDecoyEdit, hpOther0] →
      a.taskID = 1 → a.handoffTo = some 2 → mt.authBindingMatches hp3Auth0 := fun hm h1 h2 =>
    ⟨hp3SuccDecoyEdit, by rw [hm]; simp, rfl, rfl, hp3_decoy_edit_dig_eq, rfl, hp_has_edge_12 hm h1 h2 rfl⟩

  let wHeadR : TaskWrite c u2R := {
    kind := .claim, index := 0, m := hpPredLinked, n := hpPredClaimed
    event := ⟨"claim", [boolV true]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hpHC1
    selected := rfl, active := .inl rfl, id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl⟩, lease := hp_sc_claim, card := .inr (by decide)
    contract := .head (hp_has_edge_12 rfl rfl rfl rfl) (hp_not_succ_1 rfl rfl rfl) (.inl rfl)
      rfl rfl true true true hp_hc_claimHead
    valid := { hpPredClaimed_inv with } }
  let u3R := wHeadR.apply
  have hAllow3R : entryAllows .postTaskClaim u2R u3R :=
    .inl ⟨c, wHeadR, rfl, by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide, rfl⟩
  obtain ⟨p3R, hp3R, hP3R, hEnv3R⟩ :=
    hp_lift u3R .postTaskClaim hP2R hEnv2R (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl)
      (.taskWrite wHeadR (by show TaskMutation.claim ≠ .handoff; decide)
        (fun _ => ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩) hReady0 (fun h => by cases h.1) rfl)
      hAllow3R

  let wCommitR : TaskWrite c u3R := {
    kind := .handoff, index := 0, m := hpPredClaimed, n := hpPredHandedOff
    event := ⟨"leave", [natV 1, natV 1, boolV false]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hpHC3
    selected := rfl, active := .inr (.inl rfl), id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl, rfl⟩, lease := hp_sc_leave, card := .inr (by decide)
    contract := .firstWithAuth (hp_has_edge_12 rfl rfl rfl rfl) rfl rfl rfl
      (by decide : lookup "authStatus" (HandoffContract.enc hpHC1) = some (enumV 0))
      hp_hc_grantAuth true true true hp_hc_commitHandoff
    valid := { hpPredHandedOff_inv with } }
  let xCommitR : HandoffCommit c u3R := {
    pred := 1, succ := 2, edge := hp_has_edge_12 rfl rfl rfl rfl, activeEdge := rfl, write := wCommitR
    authTargetMatch := ⟨fun _ => ⟨⟨hp3Auth0, List.mem_cons_self, rfl, rfl, hMatchDecoyGen rfl rfl rfl⟩,
      .inl (by decide : lookup "authStatus" (HandoffContract.enc hpHC1) = some (enumV 0))⟩,
      fun _ => (by decide : lookup "intentState" (HandoffContract.enc hpHC3) = some (enumV 1))⟩
    isPred := rfl, isHandoff := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    succTodo := ⟨hp3SuccDecoyEdit, by change hp3SuccDecoyEdit ∈ [hpPredClaimed, hp3SuccDecoyEdit, hpOther0]; simp, rfl, rfl⟩
    nextOrder := initJoint, orderEffect := .noneApplicable (fun h => by cases h.1) hp_so_no_supersede0 }
  let u4R := xCommitR.apply
  have hAllow4R : entryAllows .postTaskHandoff u3R u4R := .inl ⟨c, xCommitR, rfl⟩
  obtain ⟨p4R, hp4R, hP4R, hEnv4R⟩ :=
    hp_lift u4R .postTaskHandoff hP3R hEnv3R (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) (.handoffCommit xCommitR hReady0 rfl) hAllow4R

  let u5R : UnifiedState := { u4R with control := { u4R.control with handoff := HandoffContract.enc hpHC4 } }
  have hStep5R : UnifiedStep c u4R u5R :=
    .stepControl (.handoffStandalone hReady0.1 hReady0.2 (.inl rfl) hp_hc_stopWrite)
  have hAllow5R : entryAllows .postTaskHandoffStopWrite u4R u5R :=
    ⟨c.control.handoff, _, _, hp_hc_stopWrite, rfl, rfl⟩
  obtain ⟨p5R, hp5R, hP5R, hEnv5R⟩ :=
    hp_lift u5R .postTaskHandoffStopWrite hP4R hEnv4R (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) hStep5R hAllow5R

  let xOrderR : HandoffOrderCreate c u5R := {
    pred := 1, succ := 2, edge := hp_has_edge_12 rfl rfl rfl rfl, activeEdge := rfl
    predHandedOff := ⟨hpPredHandedOff, by change hpPredHandedOff ∈ [hpPredHandedOff, hp3SuccDecoyEdit, hpOther0]; simp, rfl, rfl⟩
    taskID := 2, isSucc := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    target := ⟨hp3SuccDecoyEdit, by change hp3SuccDecoyEdit ∈ [hpPredHandedOff, hp3SuccDecoyEdit, hpOther0]; simp, rfl, rfl, rfl, rfl⟩
    sameHost := true, auto := true, autoAuth := fun _ => ⟨hp3Auth0, List.mem_cons_self, rfl, rfl, hMatchDecoyGen rfl rfl rfl⟩
    handoff := HandoffContract.enc hpHC5, contract := hp_hc_orderSucc
    nextOrder := hpOrdPending, order := .fresh (hp_step_create c.startOrderAuth) hp_so_create rfl, unbound := rfl }
  let u6R := xOrderR.apply
  have hAllow6R : entryAllows .postStartOrders u5R u6R := .inr (.inr ⟨c, xOrderR, rfl⟩)
  obtain ⟨p6R, hp6R, hP6R, _⟩ :=
    hp_lift u6R .postStartOrders hP5R hEnv5R (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hp_find_unique_3 rfl rfl rfl) (.handoffOrderCreate xOrderR hReady0) hAllow6R

  have pathD : WorkflowProgress.Path (ProdStep c) p0 p5D :=
    path02.append (.cons hp2D (.cons hp3D (.cons hp4D (.cons hp5D (.nil _)))))
  have pathR : WorkflowProgress.Path (ProdStep c) p0 p6R :=
    path02.append (.cons hp2R (.cons hp3R (.cons hp4R (.cons hp5R (.cons hp6R (.nil _))))))
  refine ⟨p1, p2, p2D, p3D, p4D, p5D, p2R, p3R, p4R, p5R, p6R, hWf0,
    hp1, hP1.symm ▸ hAllow1, hp2, hP1.symm ▸ hP2.symm ▸ hAllow2, hP2.symm ▸ hMatch0,
    hp2D, hP2.symm ▸ hP2D.symm ▸ hAllow2D, hp3_criterion_dig_ne,
    hP2D.symm ▸ hNotMatch2D, hP2D.symm ▸ hNoAuth2D,
    hp3D, hP2D.symm ▸ hP3D.symm ▸ hAllow3D, hNoPending3D,
    hp4D, hP3D.symm ▸ hP4D.symm ▸ hAllow4D,
    by rw [hP4D]; exact (by decide : lookup "intentState" (HandoffContract.enc hpHC3NoAuth) = some (enumV 0)),
    hp5D, hP4D.symm ▸ hP5D.symm ▸ hAllow5D, hIntentsNoop5D, hRefuseOrders5D,
    (prod_refines_unified_terminal_path pathD hWf0).1,
    hp2R, hP2.symm ▸ hP2R.symm ▸ hAllow2R, hp3_decoy_edit_contract_eq,
    hDecoyChangedFalse, hp3_decoy_edit_change0, rfl, hP2R.symm ▸ hDecoyMatch,
    hp3R, hP2R.symm ▸ hP3R.symm ▸ hAllow3R,
    hp4R, hP3R.symm ▸ hP4R.symm ▸ hAllow4R,
    by rw [hP4R]; exact (by decide : lookup "intentState" (HandoffContract.enc hpHC3) = some (enumV 1)),
    hp5R, hP4R.symm ▸ hP5R.symm ▸ hAllow5R,
    hp6R, hP5R.symm ▸ hP6R.symm ▸ hAllow6R,
    by rw [hP6R]; exact (by decide : lookup "intentState" (HandoffContract.enc hpHC5) = some (enumV 2)),
    by rw [hP6R]; rfl,
    (prod_refines_unified_terminal_path pathR hWf0).1⟩

end KanderFormal.Proofs.UnifiedWorkflowRefinement
