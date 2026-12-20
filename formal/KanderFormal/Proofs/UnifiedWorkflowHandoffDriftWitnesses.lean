import KanderFormal.Proofs.UnifiedWorkflowHandoffOrders

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow TaskBoard StartOrderWorkerProgress

private def hdConfig (cfg : UnifiedConfig) : UnifiedConfig :=
  { cfg with
    control := { cfg.control with handoff := fun _ => 2, ledgerParams := fun _ => 8 }
    startOrderParams := fun _ => 2 }

private def hdLines0 : List String :=
  ["- INTEGRATION_TARGET: v2", "## GOAL", "B", "## ACCEPTANCE_CRITERIA", "- [ ] c1", "## IMPLEMENTATION", "n0"]
private def hdLines1 : List String :=
  ["- INTEGRATION_TARGET: v2", "## GOAL", "B", "## ACCEPTANCE_CRITERIA", "- [ ] c2", "## IMPLEMENTATION", "n0"]
private def hdLines2 : List String :=
  ["- INTEGRATION_TARGET: v2", "## GOAL", "B", "## ACCEPTANCE_CRITERIA", "- [ ] c3", "## IMPLEMENTATION", "n0"]
private def hdLinesTick : List String :=
  ["- INTEGRATION_TARGET: v2", "## GOAL", "B", "## ACCEPTANCE_CRITERIA", "- [x] c1", "## IMPLEMENTATION", "n0"]
private def hdLinesTarget : List String :=
  ["- INTEGRATION_TARGET: main", "## GOAL", "B", "## ACCEPTANCE_CRITERIA", "- [ ] c1", "## IMPLEMENTATION", "n0"]

private def hdBody1 : BoardText := ⟨hdLines1, false, none⟩
private def hdBody2 : BoardText := ⟨hdLines2, false, none⟩
private def hdBodyTick : BoardText := ⟨hdLinesTick, false, none⟩
private def hdBodyTarget : BoardText := ⟨hdLinesTarget, false, none⟩

private def hdSlot (id : Nat) (branch : String) (lines : List String := []) : MemberSlot :=
  { taskID := id, goal := .deliver, card := ⟨1, true, 0, false⟩, claim := ⟨false, 0, 0, false⟩,
    delivery := ⟨0, 0, 0, 0, false⟩, cardRev := 1, cycleBound := false, receiptGen := none,
    receiptMemberGen := none, archivedRecord := none, doneResult := none, git := ⟨branch, "v2"⟩,
    specLines := lines }

private def hdClaim1 : ServerClaim.Cl := ⟨true, 2, 1, true⟩
private def hdClaimRel1 : ServerClaim.Cl := ⟨false, 4, 1, true⟩
private def hdPred0 : MemberSlot := hdSlot 1 "task-pred"
private def hdPredLinked : MemberSlot :=
  { hdPred0 with handoffTo := some 2, cardRev := 2, specLines := setHandoffToLine hdPred0.specLines 2 }
private def hdPredClaimed : MemberSlot :=
  { hdPredLinked with card := ⟨2, true, 0, false⟩, claim := hdClaim1, cardRev := 3 }
private def hdPredHandedOff : MemberSlot :=
  { hdPredClaimed with card := ⟨7, true, 0, false⟩, claim := hdClaimRel1, cardRev := 4 }
private def hdSucc0 : MemberSlot := hdSlot 2 "task-succ" hdLines0
private def hdOther0 : MemberSlot := hdSlot 3 "task-other"
private def hdBoard0 : BoardState := ⟨⟨4⟩, [hdPred0, hdSucc0, hdOther0], []⟩

private def hdChain2Pred0 : MemberSlot := hdSlot 3 "task-c2-pred"
private def hdChain2PredLinked : MemberSlot :=
  { hdChain2Pred0 with handoffTo := some 4, cardRev := 2, specLines := setHandoffToLine hdChain2Pred0.specLines 4 }
private def hdChain2Succ0 : MemberSlot := hdSlot 4 "task-c2-succ" hdLines0
private def hdBoard4 : BoardState := ⟨⟨5⟩, [hdPred0, hdSucc0, hdChain2Pred0, hdChain2Succ0], []⟩

private def hdEdit1 : SpecEdit := {
  key := 11, scope := 1, taskID := 2, expected := 1, generation := 0, tokenGen := 0, holderTask := 0,
  git := ⟨"task-succ", "v2"⟩, digest := hdBody1.original, received := hdBody1.original,
  body := hdBody1, path := "spec.md", decision := "DEC-1" }

private def hdSucc1 : MemberSlot := hdEdit1.apply hdSucc0

private def hdEdit2 : SpecEdit := {
  key := 12, scope := 1, taskID := 2, expected := 2, generation := 0, tokenGen := 0, holderTask := 0,
  git := ⟨"task-succ", "v2"⟩, digest := hdBody2.original, received := hdBody2.original,
  body := hdBody2, path := "spec.md", decision := "DEC-2" }

private def hdSucc2 : MemberSlot := hdEdit2.apply hdSucc1

private def hdEditTickNoDec : SpecEdit := {
  key := 13, scope := 1, taskID := 2, expected := 1, generation := 0, tokenGen := 0, holderTask := 0,
  git := ⟨"task-succ", "v2"⟩, digest := hdBodyTick.original, received := hdBodyTick.original,
  body := hdBodyTick, path := "spec.md", decision := "" }

private def hdEditTarget : SpecEdit := {
  key := 14, scope := 1, taskID := 2, expected := 1, generation := 0, tokenGen := 0, holderTask := 0,
  git := ⟨"task-succ", "main"⟩, digest := hdBodyTarget.original, received := hdBodyTarget.original,
  body := hdBodyTarget, path := "spec.md", decision := "DEC-TARGET" }

private def hdEditTarget4 : SpecEdit := {
  key := 15, scope := 1, taskID := 4, expected := 1, generation := 0, tokenGen := 0, holderTask := 0,
  git := ⟨"task-c2-succ", "main"⟩, digest := hdBodyTarget.original, received := hdBodyTarget.original,
  body := hdBodyTarget, path := "spec.md", decision := "DEC-TARGET-4" }

private def hdAuth0 : HandoffAuthBinding := ⟨2, some 1, none, hdSucc0.contractDigest, "v2"⟩
private def hdAuth1 : HandoffAuthBinding := ⟨2, some 1, none, hdSucc1.contractDigest, "v2"⟩

private def hdHC0 : HandoffContract.HC := HandoffContract.initHC
private def hdHC1 : HandoffContract.HC :=
  { hdHC0 with predPhase := 2, frozen := true, predGen := 1, predHeld := true }
private def hdHC3NoAuth : HandoffContract.HC :=
  { hdHC1 with predPhase := 3, predHeld := false, handoffRecorded := true, handoffGen := 1 }
private def hdHC4NoAuth : HandoffContract.HC :=
  { hdHC3NoAuth with stopWriteConfirmed := true, stopWriteFresh := true }

private theorem hd_hc_claimHead :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hdHC0)
      ⟨"claimHead", [boolV true, boolV true, boolV true]⟩ = some (HandoffContract.enc hdHC1) := by decide
private theorem hd_hc_commitHandoff_noAuth :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hdHC1)
      ⟨"commitHandoff", [natV 1, boolV true, boolV true, boolV true]⟩ = some (HandoffContract.enc hdHC3NoAuth) := by decide
private theorem hd_hc_stopWrite_noAuth :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hdHC3NoAuth)
      ⟨"confirmStopWrite", [boolV true, boolV true]⟩ = some (HandoffContract.enc hdHC4NoAuth) := by decide
private theorem hd_sc_claim :
    step ServerClaim.M (fun _ => 4) (ServerClaim.enc hdPred0.claim) ⟨"claim", [boolV true]⟩ =
      some (ServerClaim.enc hdClaim1) := by decide
private theorem hd_sc_leave :
    step ServerClaim.M (fun _ => 4) (ServerClaim.enc hdClaim1)
      ⟨"leave", [natV 1, natV 1, boolV false]⟩ = some (ServerClaim.enc hdClaimRel1) := by decide
private theorem hd_so_no_supersede0 :
    step StartOrder.M (fun _ => 2) (StartOrder.enc ⟨0, 0⟩) ⟨"supersede", [natV 1]⟩ = none := by decide

private theorem hdBoard0_inv : BoardInv hdBoard0 := by
  refine ⟨by decide, ?_⟩
  intro m hm
  simp only [hdBoard0, List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl <;>
    exact ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide,
      fun _ => ⟨rfl, rfl⟩, (fun h => by cases h), (fun h => by cases h),
      fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private theorem hdBoard4_inv : BoardInv hdBoard4 := by
  refine ⟨by decide, ?_⟩
  intro m hm
  simp only [hdBoard4, List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl | rfl <;>
    exact ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide,
      fun _ => ⟨rfl, rfl⟩, (fun h => by cases h), (fun h => by cases h),
      fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private theorem hdPredClaimed_inv {b : BoardState} (hGen : hdPredClaimed.claim.gen ≤ b.bounds.maxClaimGen) :
    SlotInv b hdPredClaimed :=
  ⟨by decide, by decide, hGen, by decide, (fun h => by cases h), fun _ => by decide,
    by decide, fun _ => ⟨rfl, rfl⟩, (fun h => by cases h), (fun h => by cases h),
    fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private theorem hdPredHandedOff_inv {b : BoardState} (hGen : hdPredHandedOff.claim.gen ≤ b.bounds.maxClaimGen) :
    SlotInv b hdPredHandedOff :=
  ⟨by decide, by decide, hGen, by decide, (fun h => by cases h), (fun h => by cases h),
    by decide, fun _ => ⟨rfl, rfl⟩, (fun h => by cases h), (fun h => by cases h),
    fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private def hdProdWith (b : BoardState) (cfg : UnifiedConfig) : ProdState where
  boardFiles := { reviewPub := ReviewPublicationProgress.initialPub fun _ => ⟨1, hdPred0.claim, 1, 1⟩
                  reviewPlan := none, reviewFlow := WorkflowProgress.initial [.deliver], reviews := []
                  ledger := ⟨some "active", 0, fun _ => none, fun _ => none, []⟩
                  anchor := ⟨1, 1, true, 1, false, none⟩, issueSys := none }
  controlFiles := { board := b, claimExpiresAt := fun _ => 100
                    target := TargetRewriteProgress.initialWorld 10 1 0
                    control := servingControlPlane (hdConfig cfg).control 0 (fun _ => 0)
                    targetExpiresAt := 100, projectName := "kander", projectOpen := true }
  taskIndex := ⟨authoritativeTaskRows (fun _ => 100) b, 0⟩
  localJournals := { startOrder := initJoint, workerReq := WorkerRequestProgress.initJoint
                     eventLogCursor := 0, eventRetentionFloor := 0, eventEpoch := 1, eventAt := fun _ => .postProjects }
  env := ⟨0, true, 90⟩

private def hdProd0 (cfg : UnifiedConfig) : ProdState := hdProdWith hdBoard0 cfg
private def hdProd4 (cfg : UnifiedConfig) : ProdState := hdProdWith hdBoard4 cfg

private theorem hdProdWith_wf {b : BoardState} (hb : BoardInv b) (cfg : UnifiedConfig) :
    ProdWellFormed (hdConfig cfg) (hdProdWith b cfg) :=
  ⟨⟨hb, initialPub_inv _, TargetRewriteProgress.initialWorld_inv _ _ _ _ _, .nil _,
    fun _ => init_joint_inv _, init_joint_inv _, FiniteRequests.empty (fun _ => rfl), fun _ => .nil _,
    WorkerRequestProgress.init_joint_inv _ _ _ _, servingControlPlane_inv (hdConfig cfg).control 0 (fun _ => 0),
    by intro _ h; cases h⟩,
   NoBindings.aligned (NoBindings.init (fun _ => rfl)), rfl, Nat.le_refl 0⟩

private theorem hdProd0_wf (cfg : UnifiedConfig) : ProdWellFormed (hdConfig cfg) (hdProd0 cfg) :=
  hdProdWith_wf hdBoard0_inv cfg
private theorem hdProd4_wf (cfg : UnifiedConfig) : ProdWellFormed (hdConfig cfg) (hdProd4 cfg) :=
  hdProdWith_wf hdBoard4_inv cfg

private structure HdEnvInv (p : ProdState) : Prop where
  now0 : p.env.now = 0
  ttl90 : p.env.leaseTTL = 90
  expPos : ∀ m ∈ p.controlFiles.board.members, m.claim.held = true → 0 < p.controlFiles.claimExpiresAt m.taskID

private theorem hd_find_unique_3 {a b c : MemberSlot}
    (h1 : a.taskID = 1) (h2 : b.taskID = 2) (h3 : c.taskID = 3) :
    ∀ m ∈ [a, b, c], [a, b, c].find? (·.taskID == m.taskID) = some m := by
  intro m hm; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl <;> simp [h1, h2, h3]

private theorem hd_find_unique_4 {a b c d : MemberSlot}
    (h1 : a.taskID = 1) (h2 : b.taskID = 2) (h3 : c.taskID = 3) (h4 : d.taskID = 4) :
    ∀ m ∈ [a, b, c, d], [a, b, c, d].find? (·.taskID == m.taskID) = some m := by
  intro m hm; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl | rfl <;> simp [h1, h2, h3, h4]

private theorem hd_lift {cfg : UnifiedConfig} {p : ProdState} {u : UnifiedState} (u' : UnifiedState)
    (entry : ProdWriteEntry) (hProj : project p = u) (hEnv : HdEnvInv p)
    (neRenew : entry ≠ .postTaskRenew)
    (neAns : entry ≠ .postTaskRequestAnswer ∧ entry ≠ .loopWorkerServe)
    (neReopen : entry ≠ .loopStartupOpenReopen)
    (hTgt : u'.target.srv = u.target.srv)
    (hUnique : ∀ m ∈ u'.board.members, u'.board.members.find? (·.taskID == m.taskID) = some m)
    (hStep : UnifiedStep cfg u u') (hAllows : entryAllows entry u u') :
    ∃ q, ProdStep cfg p q ∧ project q = u' ∧ HdEnvInv q := by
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

private theorem hd_no_edge0 {mt : BoardState} {b : MemberSlot}
    (hMem : mt.members = [hdPred0, b, hdOther0]) (hToB : b.handoffTo = none) :
    ∀ a x, ¬ mt.hasHandoffEdge a x := by
  rintro a x ⟨_, ⟨m, hm, _, hTo⟩, _⟩
  rw [hMem] at hm; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl
  · cases hTo
  · rw [hToB] at hTo; cases hTo
  · cases hTo

private theorem hd4_no_edge0 {mt : BoardState}
    (hMem : mt.members = [hdPred0, hdSucc0, hdChain2Pred0, hdChain2Succ0]) :
    ∀ a x, ¬ mt.hasHandoffEdge a x := by
  rintro a x ⟨_, ⟨m, hm, _, hTo⟩, _⟩
  rw [hMem] at hm; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl | rfl <;> cases hTo

private theorem hd4_no_edge_to4 {mt : BoardState}
    (hMem : mt.members = [hdPredLinked, hdSucc0, hdChain2Pred0, hdChain2Succ0]) :
    ∀ a, ¬ mt.hasHandoffEdge a 4 := by
  rintro a ⟨_, ⟨m, hm, _, hTo⟩, _⟩
  rw [hMem] at hm; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl | rfl <;> cases hTo

private theorem hd4_has_edge_12 {mt : BoardState} {a b c d : MemberSlot}
    (hMem : mt.members = [a, b, c, d]) (hIdA : a.taskID = 1) (hToA : a.handoffTo = some 2)
    (hIdB : b.taskID = 2) : mt.hasHandoffEdge 1 2 :=
  ⟨by decide, ⟨a, by rw [hMem]; simp, hIdA, hToA⟩, ⟨b, by rw [hMem]; simp, hIdB⟩⟩

private theorem hd4_not_succ_1 {mt : BoardState} {a b c d : MemberSlot}
    (hMem : mt.members = [a, b, c, d]) (hToA : a.handoffTo = some 2) (hToB : b.handoffTo = none)
    (hToC : c.handoffTo = some 4) (hToD : d.handoffTo = none) : ¬ mt.isHandoffSucc 1 := by
  rintro ⟨p, _, ⟨m, hm, _, hmTo⟩, _⟩
  rw [hMem] at hm; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl | rfl
  · rw [hToA] at hmTo; cases hmTo
  · rw [hToB] at hmTo; cases hmTo
  · rw [hToC] at hmTo; cases hmTo
  · rw [hToD] at hmTo; cases hmTo

private theorem hd4_sameChain_12 {mt : BoardState}
    (hMem : mt.members = [hdPredClaimed, hdSucc0, hdChain2PredLinked, hdChain2Succ0])
    {a b : Nat} (h : mt.sameHandoffChain a b) (ha : a = 1 ∨ a = 2) : b = 1 ∨ b = 2 := by
  induction h with
  | refl _ => exact ha
  | @fwd x y z hxy _ ih =>
    apply ih
    rcases hxy with ⟨_, ⟨m, hm, hmId, hmTo⟩, _⟩
    rw [hMem] at hm; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
    rcases hm with rfl | rfl | rfl | rfl
    · cases hmTo; exact .inr rfl
    · cases hmTo
    · rw [← hmId] at ha; rcases ha with h | h <;> cases h
    · cases hmTo
  | @bwd x y z hyx _ ih =>
    apply ih
    rcases hyx with ⟨_, ⟨m, hm, hmId, hmTo⟩, _⟩
    rw [hMem] at hm; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
    rcases hm with rfl | rfl | rfl | rfl
    · exact .inl hmId.symm
    · cases hmTo
    · cases hmTo; rcases ha with h | h <;> cases h
    · cases hmTo

private theorem hd_has_edge_12 {mt : BoardState} {a b : MemberSlot}
    (hMem : mt.members = [a, b, hdOther0]) (hIdA : a.taskID = 1) (hToA : a.handoffTo = some 2)
    (hIdB : b.taskID = 2) : mt.hasHandoffEdge 1 2 :=
  ⟨by decide, ⟨a, by rw [hMem]; simp, hIdA, hToA⟩, ⟨b, by rw [hMem]; simp, hIdB⟩⟩

private theorem hd_not_succ_1 {mt : BoardState} {a b : MemberSlot}
    (hMem : mt.members = [a, b, hdOther0]) (hToA : a.handoffTo = some 2) (hToB : b.handoffTo = none) :
    ¬ mt.isHandoffSucc 1 := by
  rintro ⟨p, _, ⟨m, hm, _, hmTo⟩, _⟩
  rw [hMem] at hm; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl
  · rw [hToA] at hmTo; cases hmTo
  · rw [hToB] at hmTo; cases hmTo
  · cases hmTo

private theorem hdSucc1_dec : hdSucc1.card.dec = 1 := by
  have hRec : CardLifecycle.records hdSucc0.card (hdEdit1.change hdSucc0) hdEdit1.approved = true := by decide
  simp only [hdSucc1, SpecEdit.apply, SpecEdit.snapshot, hRec, ↓reduceIte, Option.isSome_some]
  rfl

private theorem hdSucc2_dec : hdSucc2.card.dec = 2 := by
  have hCard : hdSucc1.card = ⟨1, true, 1, false⟩ := by
    cases hc : hdSucc1.card with
    | mk col frz dec exc =>
      have h1 : col = 1 := congrArg CardLifecycle.Card.col hc.symm
      have h2 : frz = true := congrArg CardLifecycle.Card.frozen hc.symm
      have h3 : dec = 1 := (congrArg CardLifecycle.Card.dec hc.symm).trans hdSucc1_dec
      have h4 : exc = false := congrArg CardLifecycle.Card.exc hc.symm
      subst h1; subst h2; subst h3; subst h4; rfl
  have hCh : hdEdit2.change hdSucc1 = 2 := by
    change (if (hdEdit2.git.target != hdSucc1.git.target) || (hdEdit2.body.contractDigest != contractDigestOfLines hdLines1) then 2 else _) = 2
    decide
  have hApp : hdEdit2.approved = true := by decide
  have hRec : CardLifecycle.records hdSucc1.card (hdEdit2.change hdSucc1) hdEdit2.approved = true := by
    rw [hCard, hCh, hApp]; rfl
  simp [hdSucc2, SpecEdit.apply, SpecEdit.snapshot, hRec, hdSucc1_dec]

private theorem hd_auth_edit1 : hdEdit1.authorized ⟨4⟩ hdSucc0 :=
  SpecEdit.authorized_of_unclaimed rfl rfl rfl (show hdBody1.original = hdBody1.original from rfl)
    (show hdBody1.original = hdBody1.original from rfl)
    (by decide) (by decide) (by decide) (by decide)
    (fun h => (h rfl).elim) rfl rfl (by decide) (by decide) (by decide)

private theorem hd_auth_edit2 : hdEdit2.authorized ⟨4⟩ hdSucc1 := by
  have hUp : CardLifecycle.UpdateOk hdSucc1.card (hdEdit2.change hdSucc1) hdEdit2.approved := by
    refine ⟨by change (1 : Nat) ≠ 5; decide, .inr (.inr (.inl (by decide)))⟩
  exact SpecEdit.authorized_of_unclaimed rfl rfl rfl (show hdBody2.original = hdBody2.original from rfl)
    (show hdBody2.original = hdBody2.original from rfl)
    (by decide) (by decide) (by decide) (by decide)
    (fun h => (h rfl).elim) rfl rfl (by decide) hUp (by decide)

private theorem hd_auth_target : hdEditTarget.authorized ⟨5⟩ hdSucc0 :=
  SpecEdit.authorized_of_unclaimed rfl rfl rfl (show hdBodyTarget.original = hdBodyTarget.original from rfl)
    (show hdBodyTarget.original = hdBodyTarget.original from rfl)
    (by decide) (by decide) (by decide) (by decide)
    (fun _ => by decide) rfl rfl (by decide) (by decide) (by decide)

private theorem hd_auth_target4 : hdEditTarget4.authorized ⟨5⟩ hdChain2Succ0 :=
  SpecEdit.authorized_of_unclaimed rfl rfl rfl (show hdBodyTarget.original = hdBodyTarget.original from rfl)
    (show hdBodyTarget.original = hdBodyTarget.original from rfl)
    (by decide) (by decide) (by decide) (by decide)
    (fun _ => by decide) rfl rfl (by decide) (by decide) (by decide)

private theorem hd_dig2_ne1 : hdEdit2.body.contractDigest ≠ hdAuth1.contractDigest := by
  change contractDigestOfLines hdLines2 ≠ contractDigestOfLines hdLines1
  decide

theorem acceptance_tick_preserves_contractDigest :
    hdBodyTick.contractDigest = hdSucc0.contractDigest ∧
    hdEditTickNoDec.contractChanged hdSucc0 = false ∧
    hdEditTickNoDec.change hdSucc0 = 1 ∧
    ¬ hdEditTickNoDec.authorized ⟨4⟩ hdSucc0 := by
  refine ⟨by decide, by decide, by decide, ?_⟩
  intro h
  have hc := h.2.2.2.2.2.2.2.2.2.2.1
  have hch : hdEditTickNoDec.change hdSucc0 = 1 := by decide
  have hApp : hdEditTickNoDec.approved = false := by decide
  rw [hch, hApp, CardLifecycle.step_update (Bounds.cardParamsFor hdSucc0.card) hdSucc0.card (by decide) 1 false] at hc
  simp [hdSucc0, hdSlot, CardLifecycle.UpdateOk] at hc

theorem witness_second_decision_contract_drift_invalidates_auth (cfg : UnifiedConfig) :
    let c := hdConfig cfg
    let p0 := hdProd0 cfg
    ∃ pLinked pEdit1 pAuthed pEdit2 pClaimed pHandoff pStopWrite,
      ProdWellFormed c p0 ∧
      ProdStep c p0 pLinked ∧ entryAllows .putTaskDocument (project p0) (project pLinked) ∧
      ProdStep c pLinked pEdit1 ∧ entryAllows .putTaskDocument (project pLinked) (project pEdit1) ∧
      hdSucc1.card.dec = 1 ∧ hdSucc1.cardRev = 2 ∧
      ProdStep c pEdit1 pAuthed ∧ entryAllows .postStartAuthorizations (project pEdit1) (project pAuthed) ∧
      (project pAuthed).control.handoffAuths = [hdAuth1] ∧
      (project pAuthed).board.authBindingMatches hdAuth1 ∧
      ProdStep c pAuthed pEdit2 ∧ entryAllows .putTaskDocument (project pAuthed) (project pEdit2) ∧
      hdSucc2.card.dec = 2 ∧ hdSucc2.cardRev = 3 ∧
      ¬ (project pEdit2).board.authBindingMatches hdAuth1 ∧
      ¬ (project pEdit2).board.hasMatchingAuth (project pEdit2).control 1 2 ∧
      ProdStep c pEdit2 pClaimed ∧ entryAllows .postTaskClaim (project pEdit2) (project pClaimed) ∧
      (∀ v, entryAllows .postTaskHandoff (project pClaimed) v →
        lookup "intentState" v.control.handoff ≠ some (enumV 1)) ∧
      ProdStep c pClaimed pHandoff ∧ entryAllows .postTaskHandoff (project pClaimed) (project pHandoff) ∧
      lookup "intentState" (project pHandoff).control.handoff = some (enumV 0) ∧
      ProdStep c pHandoff pStopWrite ∧ entryAllows .postTaskHandoffStopWrite (project pHandoff) (project pStopWrite) ∧
      (∀ v, entryAllows .postHandoffIntents (project pStopWrite) v → v = project pStopWrite) ∧
      (∀ v, entryAllows .postStartOrders (project pStopWrite) v →
        lookup "intentState" v.control.handoff ≠ some (enumV 2)) ∧
      ProdWellFormed c pStopWrite := by
  intro c p0
  have hWf0 := hdProd0_wf cfg
  have hEnv0 : HdEnvInv p0 := ⟨rfl, rfl, fun _ _ _ => by simp [p0, hdProd0, hdProdWith]⟩
  have hReady0 : WritesReady (project p0).control :=
    ⟨servingControlPlane_ready c.control 0 (fun _ => 0),
     servingControlPlane_policyBindingReady c.control 0 (fun _ => 0)⟩
  let u0 := project p0

  let xLink : HandoffLinkEdit u0 := {
    index := 0, pred := hdPred0, succ := hdSucc0, slot := rfl
    succMem := by change hdSucc0 ∈ [hdPred0, hdSucc0, hdOther0]; simp
    distinct := by show (1 : Nat) ≠ 2; decide
    predTodo := rfl, predUnclaimed := rfl, succTodo := rfl, notFrozen := rfl, noPredLink := rfl
    noExistingIncoming := fun ⟨p, hp⟩ => hd_no_edge0 rfl rfl p 2 hp
    noTwoCycle := by decide
    noOpenSuccOrder := ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩ }
  let u1 := xLink.apply
  have hAllow1 : entryAllows .putTaskDocument u0 u1 := .inr (.inr (.inl ⟨xLink, rfl⟩))
  obtain ⟨p1, hp1, hP1, hEnv1⟩ :=
    hd_lift u1 .putTaskDocument rfl hEnv0 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hd_find_unique_3 rfl rfl rfl) (.linkHandoffEdge xLink hReady0 rfl) hAllow1

  have hFrozen1 : SpecEdit.frozenChainGuard u1 hdSucc0 hdEdit1 := fun _ => rfl
  have hSync1 : SpecEdit.handoffSync c.control.handoff u1 1 hdSucc0 hdEdit1 u1.control.handoff :=
    .inr ⟨(fun _ h => by cases h), rfl⟩
  let u2 : UnifiedState := { u1 with board := edit u1.board 1 hdSucc0 hdEdit1, control := { u1.control with handoff := u1.control.handoff } }
  have hAllow2 : entryAllows .putTaskDocument u1 u2 :=
    .inr (.inl ⟨c.control.handoff, 1, hdSucc0, hdEdit1, u1.control.handoff,
      rfl, ⟨hd_auth_edit1, rfl⟩, hFrozen1, hSync1, rfl⟩)
  obtain ⟨p2, hp2, hP2, hEnv2⟩ :=
    hd_lift u2 .putTaskDocument hP1 hEnv1 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hd_find_unique_3 rfl rfl rfl)
      (.editSpec 1 hdSucc0 hdEdit1 u1.control.handoff rfl hd_auth_edit1 rfl hFrozen1 hSync1 hReady0) hAllow2

  have hMatch1 : u2.board.authBindingMatches hdAuth1 :=
    ⟨hdSucc1, by change hdSucc1 ∈ [hdPredLinked, hdSucc1, hdOther0]; simp, rfl, rfl, rfl, rfl,
      hd_has_edge_12 rfl rfl rfl rfl⟩
  let xGrant : HandoffGrantAuth c u2 := {
    bindings := [hdAuth1], nonEmpty := by decide
    allMatch := fun b hb => by rcases List.mem_singleton.mp hb with rfl; exact hMatch1
    handoff := u2.control.handoff
    effect := .inr ⟨(fun _ _ _ h => by cases h), rfl⟩ }
  let u3 := xGrant.apply
  have hAllow3 : entryAllows .postStartAuthorizations u2 u3 := ⟨c, xGrant, rfl⟩
  obtain ⟨p3, hp3, hP3, hEnv3⟩ :=
    hd_lift u3 .postStartAuthorizations hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hd_find_unique_3 rfl rfl rfl) (.handoffGrantAuth xGrant hReady0) hAllow3

  have path03 : WorkflowProgress.Path (ProdStep c) p0 p3 := .cons hp1 (.cons hp2 (.cons hp3 (.nil _)))
  have hBoardInv3 : BoardInv u3.board := hP3 ▸ (prod_refines_unified_terminal_path path03 hWf0).1.unifiedInv.boardInv

  have hFresh2 : freeReceipt u3.board hdEdit2.scopedKey = true := rfl
  have hFrozen2 : SpecEdit.frozenChainGuard u3 hdSucc1 hdEdit2 := fun _ => rfl
  have hSync2 : SpecEdit.handoffSync c.control.handoff u3 1 hdSucc1 hdEdit2 u3.control.handoff :=
    .inr ⟨(fun _ h => by cases h), rfl⟩
  let u4 : UnifiedState := { u3 with board := edit u3.board 1 hdSucc1 hdEdit2, control := { u3.control with handoff := u3.control.handoff } }
  have hAllow4 : entryAllows .putTaskDocument u3 u4 :=
    .inr (.inl ⟨c.control.handoff, 1, hdSucc1, hdEdit2, u3.control.handoff,
      rfl, ⟨hd_auth_edit2, hFresh2⟩, hFrozen2, hSync2, rfl⟩)
  obtain ⟨p4, hp4, hP4, hEnv4⟩ :=
    hd_lift u4 .putTaskDocument hP3 hEnv3 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hd_find_unique_3 rfl rfl rfl)
      (.editSpec 1 hdSucc1 hdEdit2 u3.control.handoff rfl hd_auth_edit2 hFresh2 hFrozen2 hSync2 hReady0) hAllow4

  have hNotMatch4 : ¬ u4.board.authBindingMatches hdAuth1 :=
    specEdit_contract_change_invalidates_auth hBoardInv3 rfl rfl (.inl hd_dig2_ne1)
  have hNoAuth4 : ¬ u4.board.hasMatchingAuth u4.control 1 2 :=
    specEdit_contract_change_clears_matching_auth hBoardInv3 rfl (fun b hb _ _ => by
      rcases List.mem_singleton.mp hb with rfl; exact .inl hd_dig2_ne1)

  let wHead : TaskWrite c u4 := {
    kind := .claim, index := 0, m := hdPredLinked, n := hdPredClaimed
    event := ⟨"claim", [boolV true]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hdHC1
    selected := rfl, active := .inl rfl, id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl⟩, lease := hd_sc_claim, card := .inr (by decide)
    contract := .head (hd_has_edge_12 rfl rfl rfl rfl) (hd_not_succ_1 rfl rfl rfl) (.inl rfl)
      rfl rfl true true true hd_hc_claimHead
    valid := hdPredClaimed_inv (show 1 ≤ 4 by decide) }
  let u5 := wHead.apply
  have hAllow5 : entryAllows .postTaskClaim u4 u5 :=
    .inl ⟨c, wHead, rfl, by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide, rfl⟩
  obtain ⟨p5, hp5, hP5, hEnv5⟩ :=
    hd_lift u5 .postTaskClaim hP4 hEnv4 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hd_find_unique_3 rfl rfl rfl)
      (.taskWrite wHead (by show TaskMutation.claim ≠ .handoff; decide)
        (fun _ => ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩) hReady0 (fun h => by cases h.1) rfl)
      hAllow5

  have hNoMatch5 : ¬ u5.board.hasMatchingAuth u5.control 1 2 := by
    rintro ⟨b, hb, _, _, ⟨n, hn, hnId, _, hnDig, _, _⟩⟩
    rcases List.mem_singleton.mp hb with rfl
    change n ∈ [hdPredClaimed, hdSucc2, hdOther0] at hn
    simp only [List.mem_cons, List.not_mem_nil, or_false] at hn
    rcases hn with rfl | rfl | rfl
    · cases hnId
    · exact hd_dig2_ne1 hnDig
    · cases hnId

  have hNoPending5 : ∀ v, entryAllows .postTaskHandoff (project p5) v →
      lookup "intentState" v.control.handoff ≠ some (enumV 1) := by
    rw [hP5]; intro v hR
    exact route_postTaskHandoff_unmatched_auth_no_pending rfl rfl rfl hNoMatch5 hR

  let wCommit : TaskWrite c u5 := {
    kind := .handoff, index := 0, m := hdPredClaimed, n := hdPredHandedOff
    event := ⟨"leave", [natV 1, natV 1, boolV false]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hdHC3NoAuth
    selected := rfl, active := .inr (.inl rfl), id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl, rfl⟩, lease := hd_sc_leave, card := .inr (by decide)
    contract := .first (hd_has_edge_12 rfl rfl rfl rfl) rfl rfl rfl true true true hd_hc_commitHandoff_noAuth
    valid := hdPredHandedOff_inv (show 1 ≤ 4 by decide) }
  let xCommit : HandoffCommit c u5 := {
    pred := 1, succ := 2, edge := hd_has_edge_12 rfl rfl rfl rfl, activeEdge := rfl, write := wCommit
    authTargetMatch := ⟨(fun h => by
      change lookup "intentState" (HandoffContract.enc hdHC3NoAuth) = some (enumV 1) at h
      have h0 : lookup "intentState" (HandoffContract.enc hdHC3NoAuth) = some (enumV 0) := by decide
      rw [h0] at h; cases h),
      (fun ⟨hm, _⟩ => (hNoMatch5 hm).elim)⟩
    isPred := rfl, isHandoff := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    succTodo := ⟨hdSucc2, by change hdSucc2 ∈ [hdPredClaimed, hdSucc2, hdOther0]; simp, rfl, rfl⟩
    nextOrder := initJoint, orderEffect := .noneApplicable (fun h => by cases h.1) hd_so_no_supersede0 }
  let u6 := xCommit.apply
  have hAllow6 : entryAllows .postTaskHandoff u5 u6 := .inl ⟨c, xCommit, rfl⟩
  obtain ⟨p6, hp6, hP6, hEnv6⟩ :=
    hd_lift u6 .postTaskHandoff hP5 hEnv5 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hd_find_unique_3 rfl rfl rfl) (.handoffCommit xCommit hReady0 rfl) hAllow6

  let u7 : UnifiedState := { u6 with control := { u6.control with handoff := HandoffContract.enc hdHC4NoAuth } }
  have hStep7 : UnifiedStep c u6 u7 :=
    .stepControl (.handoffStandalone hReady0.1 hReady0.2 (.inl rfl) hd_hc_stopWrite_noAuth)
  have hAllow7 : entryAllows .postTaskHandoffStopWrite u6 u7 :=
    ⟨c.control.handoff, _, _, hd_hc_stopWrite_noAuth, rfl, rfl⟩
  obtain ⟨p7, hp7, hP7, _⟩ :=
    hd_lift u7 .postTaskHandoffStopWrite hP6 hEnv6 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hd_find_unique_3 rfl rfl rfl) hStep7 hAllow7

  have hNoMatch7 : ¬ u7.board.hasMatchingAuth u7.control 1 2 := by
    rintro ⟨b, hb, _, _, ⟨n, hn, hnId, _, hnDig, _, _⟩⟩
    rcases List.mem_singleton.mp hb with rfl
    change n ∈ [hdPredHandedOff, hdSucc2, hdOther0] at hn
    simp only [List.mem_cons, List.not_mem_nil, or_false] at hn
    rcases hn with rfl | rfl | rfl
    · cases hnId
    · exact hd_dig2_ne1 hnDig
    · cases hnId

  have hIntentsNoop7 : ∀ v, entryAllows .postHandoffIntents (project p7) v → v = project p7 := by
    rw [hP7]; intro v hR
    exact route_postHandoffIntents_unmatched_auth_noop rfl hNoMatch7 hR
  have hRefuseOrders7 : ∀ v, entryAllows .postStartOrders (project p7) v →
      lookup "intentState" v.control.handoff ≠ some (enumV 2) := by
    rw [hP7]; intro v hR
    exact (route_postStartOrders_unmatched_auth_no_auto_order rfl (by decide) (by decide) rfl hNoMatch7 hR).1

  have fullPath : WorkflowProgress.Path (ProdStep c) p0 p7 :=
    path03.append (.cons hp4 (.cons hp5 (.cons hp6 (.cons hp7 (.nil _)))))
  refine ⟨p1, p2, p3, p4, p5, p6, p7, hWf0,
    hp1, hP1.symm ▸ hAllow1, hp2, hP1.symm ▸ hP2.symm ▸ hAllow2, hdSucc1_dec, rfl,
    hp3, hP2.symm ▸ hP3.symm ▸ hAllow3, by rw [hP3]; rfl, hP3.symm ▸ hMatch1,
    hp4, hP3.symm ▸ hP4.symm ▸ hAllow4, hdSucc2_dec, rfl,
    hP4.symm ▸ hNotMatch4, hP4.symm ▸ hNoAuth4,
    hp5, hP4.symm ▸ hP5.symm ▸ hAllow5, hNoPending5,
    hp6, hP5.symm ▸ hP6.symm ▸ hAllow6,
    by rw [hP6]; exact (by decide : lookup "intentState" (HandoffContract.enc hdHC3NoAuth) = some (enumV 0)),
    hp7, hP6.symm ▸ hP7.symm ▸ hAllow7, hIntentsNoop7, hRefuseOrders7,
    (prod_refines_unified_terminal_path fullPath hWf0).1⟩

theorem witness_frozen_chain_target_edit_guard (cfg : UnifiedConfig) :
    let c := hdConfig cfg
    let p0 := hdProd4 cfg
    ∃ pLinked1 pLinked2 pAuthed pTargetUnfrozen pClaimed pOtherChainTarget,
      ProdWellFormed c p0 ∧
      ProdStep c p0 pLinked1 ∧ entryAllows .putTaskDocument (project p0) (project pLinked1) ∧
      ProdStep c pLinked1 pLinked2 ∧ entryAllows .putTaskDocument (project pLinked1) (project pLinked2) ∧
      ProdStep c pLinked2 pAuthed ∧ entryAllows .postStartAuthorizations (project pLinked2) (project pAuthed) ∧
      ProdStep c pAuthed pTargetUnfrozen ∧ entryAllows .putTaskDocument (project pAuthed) (project pTargetUnfrozen) ∧
      ¬ (project pTargetUnfrozen).board.authBindingMatches hdAuth0 ∧
      ProdWellFormed c pTargetUnfrozen ∧
      ProdStep c pAuthed pClaimed ∧ entryAllows .postTaskClaim (project pAuthed) (project pClaimed) ∧
      lookup "frozen" (project pClaimed).control.handoff = some (boolV true) ∧
      (project pClaimed).board.inFrozenChain (project pClaimed).control 2 ∧
      ¬ (project pClaimed).board.inFrozenChain (project pClaimed).control 4 ∧
      ¬ SpecEdit.frozenChainGuard (project pClaimed) hdSucc0 hdEditTarget ∧
      (∀ v (n : MemberSlot), v.board.members[1]? = some n → n.git.target ≠ "v2" →
        ¬ entryAllows .putTaskDocument (project pClaimed) v) ∧
      ProdStep c pClaimed pOtherChainTarget ∧
      entryAllows .putTaskDocument (project pClaimed) (project pOtherChainTarget) ∧
      (project pOtherChainTarget).board.members[3]?.map (·.git.target) = some "main" ∧
      ProdWellFormed c pOtherChainTarget := by
  intro c p0
  have hWf0 := hdProd4_wf cfg
  have hEnv0 : HdEnvInv p0 := ⟨rfl, rfl, fun _ _ _ => by simp [p0, hdProd4, hdProdWith]⟩
  have hReady0 : WritesReady (project p0).control :=
    ⟨servingControlPlane_ready c.control 0 (fun _ => 0),
     servingControlPlane_policyBindingReady c.control 0 (fun _ => 0)⟩
  let u0 := project p0

  let xLink1 : HandoffLinkEdit u0 := {
    index := 0, pred := hdPred0, succ := hdSucc0, slot := rfl
    succMem := by change hdSucc0 ∈ [hdPred0, hdSucc0, hdChain2Pred0, hdChain2Succ0]; simp
    distinct := by show (1 : Nat) ≠ 2; decide
    predTodo := rfl, predUnclaimed := rfl, succTodo := rfl, notFrozen := rfl, noPredLink := rfl
    noExistingIncoming := fun ⟨p, hp⟩ => hd4_no_edge0 rfl p 2 hp
    noTwoCycle := by decide
    noOpenSuccOrder := ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩ }
  let u1 := xLink1.apply
  have hAllow1 : entryAllows .putTaskDocument u0 u1 := .inr (.inr (.inl ⟨xLink1, rfl⟩))
  obtain ⟨p1, hp1, hP1, hEnv1⟩ :=
    hd_lift u1 .putTaskDocument rfl hEnv0 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hd_find_unique_4 rfl rfl rfl rfl) (.linkHandoffEdge xLink1 hReady0 rfl) hAllow1

  let xLink2 : HandoffLinkEdit u1 := {
    index := 2, pred := hdChain2Pred0, succ := hdChain2Succ0, slot := rfl
    succMem := by change hdChain2Succ0 ∈ [hdPredLinked, hdSucc0, hdChain2Pred0, hdChain2Succ0]; simp
    distinct := by show (3 : Nat) ≠ 4; decide
    predTodo := rfl, predUnclaimed := rfl, succTodo := rfl, notFrozen := rfl, noPredLink := rfl
    noExistingIncoming := fun ⟨p, hp⟩ => hd4_no_edge_to4 rfl p hp
    noTwoCycle := by decide
    noOpenSuccOrder := ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩ }
  let u2 := xLink2.apply
  have hAllow2 : entryAllows .putTaskDocument u1 u2 := .inr (.inr (.inl ⟨xLink2, rfl⟩))
  obtain ⟨p2, hp2, hP2, hEnv2⟩ :=
    hd_lift u2 .putTaskDocument hP1 hEnv1 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hd_find_unique_4 rfl rfl rfl rfl) (.linkHandoffEdge xLink2 hReady0 rfl) hAllow2

  have hMatch0 : u2.board.authBindingMatches hdAuth0 :=
    ⟨hdSucc0, by change hdSucc0 ∈ [hdPredLinked, hdSucc0, hdChain2PredLinked, hdChain2Succ0]; simp,
      rfl, rfl, rfl, rfl, hd4_has_edge_12 rfl rfl rfl rfl⟩
  let xGrant : HandoffGrantAuth c u2 := {
    bindings := [hdAuth0], nonEmpty := by decide
    allMatch := fun b hb => by rcases List.mem_singleton.mp hb with rfl; exact hMatch0
    handoff := u2.control.handoff
    effect := .inr ⟨(fun _ _ _ h => by cases h), rfl⟩ }
  let u3 := xGrant.apply
  have hAllow3 : entryAllows .postStartAuthorizations u2 u3 := ⟨c, xGrant, rfl⟩
  obtain ⟨p3, hp3, hP3, hEnv3⟩ :=
    hd_lift u3 .postStartAuthorizations hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hd_find_unique_4 rfl rfl rfl rfl) (.handoffGrantAuth xGrant hReady0) hAllow3

  have path03 : WorkflowProgress.Path (ProdStep c) p0 p3 := .cons hp1 (.cons hp2 (.cons hp3 (.nil _)))
  have hBoardInv3 : BoardInv u3.board := hP3 ▸ (prod_refines_unified_terminal_path path03 hWf0).1.unifiedInv.boardInv

  have hFrozenUnf : SpecEdit.frozenChainGuard u3 hdSucc0 hdEditTarget := fun hF => by
    have h1 := hF.1
    change lookup "frozen" (initial HandoffContract.M c.control.handoff) = some (boolV true) at h1
    have hFalse : lookup "frozen" (initial HandoffContract.M c.control.handoff) = some (boolV false) := rfl
    rw [hFalse] at h1; cases h1
  have hSyncTgt : SpecEdit.handoffSync c.control.handoff u3 1 hdSucc0 hdEditTarget u3.control.handoff :=
    .inr ⟨(fun _ h => by cases h), rfl⟩
  let u3T : UnifiedState := { u3 with board := edit u3.board 1 hdSucc0 hdEditTarget, control := { u3.control with handoff := u3.control.handoff } }
  have hAllow3T : entryAllows .putTaskDocument u3 u3T :=
    .inr (.inl ⟨c.control.handoff, 1, hdSucc0, hdEditTarget, u3.control.handoff,
      rfl, ⟨hd_auth_target, rfl⟩, hFrozenUnf, hSyncTgt, rfl⟩)
  obtain ⟨p3T, hp3T, hP3T, _⟩ :=
    hd_lift u3T .putTaskDocument hP3 hEnv3 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hd_find_unique_4 rfl rfl rfl rfl)
      (.editSpec 1 hdSucc0 hdEditTarget u3.control.handoff rfl hd_auth_target rfl hFrozenUnf hSyncTgt hReady0) hAllow3T
  have hNotMatch3T : ¬ u3T.board.authBindingMatches hdAuth0 :=
    specEdit_contract_change_invalidates_auth hBoardInv3 rfl rfl (.inr (by decide))

  let wHead : TaskWrite c u3 := {
    kind := .claim, index := 0, m := hdPredLinked, n := hdPredClaimed
    event := ⟨"claim", [boolV true]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hdHC1
    selected := rfl, active := .inl rfl, id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl⟩, lease := hd_sc_claim, card := .inr (by decide)
    contract := .head (hd4_has_edge_12 rfl rfl rfl rfl) (hd4_not_succ_1 rfl rfl rfl rfl rfl) (.inl rfl)
      rfl rfl true true true hd_hc_claimHead
    valid := hdPredClaimed_inv (show 1 ≤ 5 by decide) }
  let u4 := wHead.apply
  have hAllow4 : entryAllows .postTaskClaim u3 u4 :=
    .inl ⟨c, wHead, rfl, by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide, rfl⟩
  obtain ⟨p4, hp4, hP4, hEnv4⟩ :=
    hd_lift u4 .postTaskClaim hP3 hEnv3 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hd_find_unique_4 rfl rfl rfl rfl)
      (.taskWrite wHead (by show TaskMutation.claim ≠ .handoff; decide)
        (fun _ => ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩) hReady0 (fun h => by cases h.1) rfl)
      hAllow4

  have hFrozen4 : lookup "frozen" u4.control.handoff = some (boolV true) := by
    change lookup "frozen" (HandoffContract.enc hdHC1) = some (boolV true); decide
  have hInChain2 : u4.board.inFrozenChain u4.control 2 :=
    ⟨hFrozen4, 1, 2, rfl, .fwd (hd4_has_edge_12 rfl rfl rfl rfl) (.refl 2)⟩
  have hNotInChain4 : ¬ u4.board.inFrozenChain u4.control 4 := by
    rintro ⟨_, p, s, hAct, hChain⟩
    change some (1, 2) = some (p, s) at hAct
    cases hAct
    rcases hd4_sameChain_12 rfl hChain (.inl rfl) with h | h <;> cases h
  have hGuardReject4 : ¬ SpecEdit.frozenChainGuard u4 hdSucc0 hdEditTarget :=
    specEdit_frozen_chain_rejects_target_change hInChain2 (by decide)
  have hRouteReject4 : ∀ v (n : MemberSlot), v.board.members[1]? = some n → n.git.target ≠ "v2" →
      ¬ entryAllows .putTaskDocument (project p4) v := by
    rw [hP4]; intro v n hn hDiff
    exact route_putTaskDocument_frozen_chain_rejects_target_change rfl hn hInChain2 hDiff

  have hGuardAllow4 : SpecEdit.frozenChainGuard u4 hdChain2Succ0 hdEditTarget4 :=
    fun hIn => (hNotInChain4 hIn).elim
  have hSync4 : SpecEdit.handoffSync c.control.handoff u4 3 hdChain2Succ0 hdEditTarget4 u4.control.handoff :=
    .inr ⟨(fun _ h _ => by cases h), rfl⟩
  let u5 : UnifiedState := { u4 with board := edit u4.board 3 hdChain2Succ0 hdEditTarget4, control := { u4.control with handoff := u4.control.handoff } }
  have hAllow5 : entryAllows .putTaskDocument u4 u5 :=
    .inr (.inl ⟨c.control.handoff, 3, hdChain2Succ0, hdEditTarget4, u4.control.handoff,
      rfl, ⟨hd_auth_target4, rfl⟩, hGuardAllow4, hSync4, rfl⟩)
  obtain ⟨p5, hp5, hP5, _⟩ :=
    hd_lift u5 .putTaskDocument hP4 hEnv4 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hd_find_unique_4 rfl rfl rfl rfl)
      (.editSpec 3 hdChain2Succ0 hdEditTarget4 u4.control.handoff rfl hd_auth_target4 rfl hGuardAllow4 hSync4 hReady0) hAllow5

  refine ⟨p1, p2, p3, p3T, p4, p5, hWf0,
    hp1, hP1.symm ▸ hAllow1, hp2, hP1.symm ▸ hP2.symm ▸ hAllow2,
    hp3, hP2.symm ▸ hP3.symm ▸ hAllow3,
    hp3T, hP3.symm ▸ hP3T.symm ▸ hAllow3T, hP3T.symm ▸ hNotMatch3T,
    (prod_refines_unified_terminal_path (path03.append (.cons hp3T (.nil _))) hWf0).1,
    hp4, hP3.symm ▸ hP4.symm ▸ hAllow4, hP4.symm ▸ hFrozen4,
    hP4.symm ▸ hInChain2, hP4.symm ▸ hNotInChain4, hP4.symm ▸ hGuardReject4, hRouteReject4,
    hp5, hP4.symm ▸ hP5.symm ▸ hAllow5, by rw [hP5]; rfl,
    (prod_refines_unified_terminal_path (path03.append (.cons hp4 (.cons hp5 (.nil _)))) hWf0).1⟩

end KanderFormal.Proofs.UnifiedWorkflowRefinement
