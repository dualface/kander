import KanderFormal.Proofs.UnifiedWorkflowHandoffOrders

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow TaskBoard StartOrderWorkerProgress

private def heConfig (cfg : UnifiedConfig) : UnifiedConfig :=
  { cfg with
    control := { cfg.control with handoff := fun _ => 2, ledgerParams := fun _ => 8 }
    startOrderParams := fun _ => 2 }

private def heSlot (id : Nat) (branch : String) : MemberSlot :=
  { taskID := id, goal := .deliver, card := ⟨1, true, 0, false⟩, claim := ⟨false, 0, 0, false⟩,
    delivery := ⟨0, 0, 0, 0, false⟩, cardRev := 1, cycleBound := false, receiptGen := none,
    receiptMemberGen := none, archivedRecord := none, doneResult := none, git := ⟨branch, "v2"⟩ }

private def heClaim1 : ServerClaim.Cl := ⟨true, 2, 1, true⟩
private def heClaimRel1 : ServerClaim.Cl := ⟨false, 4, 1, true⟩

private def heSlotClaimed (s : MemberSlot) : MemberSlot :=
  { s with card := ⟨2, true, 0, false⟩, claim := heClaim1, cardRev := 2 }

private def heSlotHandedOff (s : MemberSlot) : MemberSlot :=
  { heSlotClaimed s with card := ⟨7, true, 0, false⟩, claim := heClaimRel1, cardRev := 3 }

private def heOrdPending : StartOrderWorkerProgress.JointState :=
  { initJoint with ord := ⟨1, 0⟩ }

private def heOrdAccepted : StartOrderWorkerProgress.JointState :=
  { initJoint with ord := ⟨2, 0⟩, hostOnline := true, workerKnown := true, workerQueued := true }

private def heOrdSpawned : StartOrderWorkerProgress.JointState :=
  { heOrdAccepted with workerQueued := false, child := .fresh, receipt := .prepared }

private def heOrdFrozen : StartOrderWorkerProgress.JointState :=
  { heOrdSpawned with receipt := .claimPending, claimKeyFrozen := true }

private def heOrdBound : StartOrderWorkerProgress.JointState :=
  { heOrdFrozen with claim := heClaim1, ord := ⟨2, 1⟩, execRecord := .pending, receiptGen := 1 }

private def heOrdPreemptAccepted : StartOrderWorkerProgress.JointState :=
  { heOrdAccepted with claim := heClaim1, ord := ⟨4, 0⟩, execRecord := .pending }

private def heOrdPreemptPending : StartOrderWorkerProgress.JointState :=
  { heOrdPending with claim := heClaim1, ord := ⟨4, 0⟩, execRecord := .pending }

private def heT1 : MemberSlot := heSlot 1 "task-1"
private def heT2 : MemberSlot := heSlot 2 "task-2"
private def heT3 : MemberSlot := heSlot 3 "task-3"
private def heT10 : MemberSlot := heSlot 10 "task-10"
private def heT20 : MemberSlot := heSlot 20 "task-20"
private def heT30 : MemberSlot := heSlot 30 "task-30"

private def heBoardStandalone : BoardState := ⟨⟨4⟩, [heT1, heT2, heT3], []⟩
private def heBoardEdge : BoardState := ⟨⟨4⟩, [heT2, heT10, heT20, heT30], []⟩

private theorem heSlot_todo_inv (mt : BoardState) (hBound : mt.bounds = ⟨4⟩) (id : Nat) (br : String) :
    SlotInv mt (heSlot id br) :=
  ⟨by simp [heSlot], by simp [heSlot], by simp [heSlot, hBound], by simp [heSlot],
   by simp [heSlot], by simp [heSlot], by simp [heSlot], fun _ => ⟨rfl, rfl⟩,
   (fun h => by simp [heSlot] at h), (fun h => by simp [heSlot] at h),
   fun _ => ⟨by simp [heSlot], (fun h => by simp [heSlot] at h)⟩⟩

private theorem heSlot_claimed_inv (mt : BoardState) (hBound : mt.bounds = ⟨4⟩) (id : Nat) (br : String) :
    SlotInv mt (heSlotClaimed (heSlot id br)) :=
  ⟨by simp [heSlotClaimed, heSlot], by simp [heSlotClaimed, heClaim1],
   by simp [heSlotClaimed, heClaim1, hBound], by simp [heSlotClaimed, heClaim1],
   (fun h => by simp [heSlotClaimed, heClaim1] at h), fun _ => by simp [heSlotClaimed, heClaim1],
   by simp [heSlotClaimed], fun _ => ⟨rfl, rfl⟩, (fun h => by simp [heSlotClaimed] at h),
   (fun h => by simp [heSlotClaimed, heSlot] at h),
   fun _ => ⟨by simp [heSlotClaimed, heSlot], (fun h => by simp [heSlotClaimed] at h)⟩⟩

private theorem heSlot_handedOff_inv (mt : BoardState) (hBound : mt.bounds = ⟨4⟩) (id : Nat) (br : String) :
    SlotInv mt (heSlotHandedOff (heSlot id br)) :=
  ⟨by simp [heSlotHandedOff], by simp [heSlotHandedOff, heClaimRel1],
   by simp [heSlotHandedOff, heClaimRel1, hBound], by simp [heSlotHandedOff, heClaimRel1],
   (fun h => by simp [heSlotHandedOff, heClaimRel1] at h),
   (fun h => by simp [heSlotHandedOff, heClaimRel1] at h),
   by simp [heSlotHandedOff], fun _ => ⟨rfl, rfl⟩, (fun h => by simp [heSlotHandedOff] at h),
   (fun h => by simp [heSlotHandedOff, heSlotClaimed, heSlot] at h),
   fun _ => ⟨by simp [heSlotHandedOff, heSlotClaimed, heSlot], (fun h => by simp [heSlotHandedOff] at h)⟩⟩

private theorem heBoardStandalone_inv : BoardInv heBoardStandalone := by
  refine ⟨by decide, ?_⟩
  intro m hm
  simp only [heBoardStandalone, List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl <;> exact heSlot_todo_inv heBoardStandalone rfl _ _

private theorem heBoardEdge_inv : BoardInv heBoardEdge := by
  refine ⟨by decide, ?_⟩
  intro m hm
  simp only [heBoardEdge, List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl | rfl <;> exact heSlot_todo_inv heBoardEdge rfl _ _

private def heProd (board : BoardState) (ctrl : ControlPlaneState)
    (anchorID : Nat) (m0 : MemberSlot) : ProdState where
  boardFiles := { reviewPub := ReviewPublicationProgress.initialPub fun _ => ⟨1, m0.claim, 1, 1⟩
                  reviewPlan := none, reviewFlow := WorkflowProgress.initial [.deliver], reviews := []
                  ledger := ⟨some "active", 0, fun _ => none, fun _ => none, []⟩
                  anchor := ⟨anchorID, 1, true, 1, false, none⟩, issueSys := none }
  controlFiles := { board := board, claimExpiresAt := fun _ => 100
                    target := TargetRewriteProgress.initialWorld 10 1 0, control := ctrl
                    targetExpiresAt := 100, projectName := "kander", projectOpen := true }
  taskIndex := ⟨authoritativeTaskRows (fun _ => 100) board, 0⟩
  localJournals := { startOrder := initJoint, workerReq := WorkerRequestProgress.initJoint
                     eventLogCursor := 0, eventRetentionFloor := 0, eventEpoch := 1, eventAt := fun _ => .postProjects }
  env := ⟨0, true, 90⟩

private theorem heProd_wf (cfg : UnifiedConfig) (board : BoardState) (ctrl : ControlPlaneState)
    (anchorID : Nat) (m0 : MemberSlot)
    (hBoard : BoardInv board)
    (hCtrl : ControlPlaneInv (heConfig cfg).control ctrl)
    (hOtherOrd : ∀ id, ctrl.otherOrders id = initJoint)
    (hOtherReq : ∀ id, ctrl.otherRequests id = WorkerRequestProgress.initJoint) :
    ProdWellFormed (heConfig cfg) (heProd board ctrl anchorID m0) := by
  refine ⟨?_, ?_, rfl, Nat.le_refl 0⟩
  · exact {
      boardInv := hBoard
      reviewPubInv := initialPub_inv _
      targetInv := TargetRewriteProgress.initialWorld_inv _ _ _ _ _
      reviewReach := .nil _
      linkedInv := fun key => by dsimp only [project, heProd]; rw [hOtherOrd key]; exact init_joint_inv _
      startOrderInv := init_joint_inv _
      finiteRequests := FiniteRequests.empty hOtherReq
      requestsValid := fun id => by dsimp only [project, heProd]; rw [hOtherReq id]; exact .nil _
      workerReqInv := WorkerRequestProgress.init_joint_inv _ _ _ _
      controlInv := hCtrl
      issueValid := by intro _ h; cases h }
  · exact NoBindings.aligned (NoBindings.init hOtherOrd)

private structure HeEnvInv (p : ProdState) : Prop where
  now0 : p.env.now = 0
  ttl90 : p.env.leaseTTL = 90
  expPos : ∀ m ∈ p.controlFiles.board.members, m.claim.held = true → 0 < p.controlFiles.claimExpiresAt m.taskID

private theorem he_find_unique_3 {a b c : MemberSlot} {i1 i2 i3 : Nat}
    (h1 : a.taskID = i1) (h2 : b.taskID = i2) (h3 : c.taskID = i3)
    (h12 : i1 ≠ i2) (h13 : i1 ≠ i3) (h23 : i2 ≠ i3) :
    ∀ m ∈ [a, b, c], [a, b, c].find? (·.taskID == m.taskID) = some m := by
  intro m hm
  simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl <;>
    simp [h1, h2, h3, beq_false_of_ne h12, beq_false_of_ne h13, beq_false_of_ne h23]

private theorem he_find_unique_4 {a b c d : MemberSlot} {i1 i2 i3 i4 : Nat}
    (h1 : a.taskID = i1) (h2 : b.taskID = i2) (h3 : c.taskID = i3) (h4 : d.taskID = i4)
    (h12 : i1 ≠ i2) (h13 : i1 ≠ i3) (h14 : i1 ≠ i4) (h23 : i2 ≠ i3) (h24 : i2 ≠ i4) (h34 : i3 ≠ i4) :
    ∀ m ∈ [a, b, c, d], [a, b, c, d].find? (·.taskID == m.taskID) = some m := by
  intro m hm
  simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl | rfl <;>
    simp [h1, h2, h3, h4, beq_false_of_ne h12, beq_false_of_ne h13, beq_false_of_ne h14,
      beq_false_of_ne h23, beq_false_of_ne h24, beq_false_of_ne h34]

private theorem he_no_edges_of_none {mt : BoardState}
    (hAll : ∀ m ∈ mt.members, m.handoffTo = none) :
    ∀ a b, ¬ mt.hasHandoffEdge a b := by
  rintro a b ⟨_, ⟨m, hm, _, hTo⟩, _⟩
  rw [hAll m hm] at hTo
  cases hTo

private theorem he_exp_step {oldExp : Nat → Nat} {oldM newM : List MemberSlot}
    (hOld : ∀ m ∈ oldM, m.claim.held = true → 0 < oldExp m.taskID)
    (hUnique : ∀ m ∈ newM, newM.find? (·.taskID == m.taskID) = some m) :
    ∀ m ∈ newM, m.claim.held = true →
      0 < updateClaimExpiry 0 none oldExp oldM newM m.taskID 90 false := by
  intro m hm hHeld
  simp only [updateClaimExpiry, hUnique m hm, hHeld, Bool.not_true, Bool.false_eq_true, ↓reduceIte]
  cases hf : oldM.find? (fun x => x.taskID == m.taskID) with
  | none => simp
  | some prev =>
    cases hph : prev.claim.held with
    | false => simp [hph]
    | true =>
      by_cases hgen : m.claim.gen != prev.claim.gen
      · simp [hgen]
      · simp only [hph, hgen, Bool.not_true, Bool.or_false, Bool.false_or, Bool.false_eq_true,
          Bool.false_and, ↓reduceIte]
        have hMem : prev ∈ oldM := List.mem_of_find?_eq_some hf
        have hFind : (prev.taskID == m.taskID) = true := (List.find?_eq_some_iff_append.mp hf).1
        rw [← beq_iff_eq.mp hFind]
        exact hOld prev hMem hph

private theorem he_lift {cfg : UnifiedConfig} {p : ProdState} {u : UnifiedState} (u' : UnifiedState)
    (entry : ProdWriteEntry) (hProj : project p = u) (hEnv : HeEnvInv p)
    (neRenew : entry ≠ .postTaskRenew)
    (neAns : entry ≠ .postTaskRequestAnswer ∧ entry ≠ .loopWorkerServe)
    (neReopen : entry ≠ .loopStartupOpenReopen)
    (hTgt : u'.target.srv = u.target.srv)
    (hUnique : ∀ m ∈ u'.board.members, u'.board.members.find? (·.taskID == m.taskID) = some m)
    (hStep : UnifiedStep cfg u u')
    (hAllows : entryAllows entry u u') :
    ∃ q, ProdStep cfg p q ∧ project q = u' ∧ HeEnvInv q := by
  have hLease : LeaseWriteReady p u' := by
    refine ⟨fun m hm hHeld _ _ => ?_,
      fun _ _ ne => (ne ((congrArg (fun x => x.target.srv) hProj).trans hTgt.symm)).elim⟩
    rw [hEnv.now0]
    exact hEnv.expPos m hm hHeld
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
  simp only [Bool.false_eq_true, ↓reduceIte]
  exact he_exp_step hEnv.expPos hUnique m hm hHeld

private theorem he_wg_take :
    step StartOrderWorkerProgress.WG (fun _ => 2) (WorkerGuards.enc wgZero)
      ⟨"hostTakeOrder", [boolV true, enumV 0]⟩ =
      some (WorkerGuards.enc ⟨1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0⟩) := by decide
private theorem he_wg_queue :
    step StartOrderWorkerProgress.WG (fun _ => 2)
      (WorkerGuards.enc ⟨1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0⟩)
      ⟨"hostQueueOrder", [boolV true, boolV false, boolV false, boolV false, boolV false]⟩ =
      some (WorkerGuards.enc ⟨1, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0⟩) := by decide
private theorem he_wg_precheck :
    step StartOrderWorkerProgress.WG (fun _ => 2) (WorkerGuards.enc wgZero)
      ⟨"hostRunPrecheck", [boolV true, boolV true]⟩ = some (WorkerGuards.enc wgZero) := by decide
private theorem he_step_create (auth : UserAuthorization) :
    JointStep (fun _ => 2) auth initJoint heOrdPending :=
  .createOrder (by decide) ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
private theorem he_step_accept (auth : UserAuthorization) :
    JointStep (fun _ => 2) auth heOrdPending heOrdAccepted :=
  .workerAcceptAndQueue he_wg_take rfl (by decide) he_wg_queue rfl rfl
private theorem he_step_spawn (auth : UserAuthorization) :
    JointStep (fun _ => 2) auth heOrdAccepted heOrdSpawned :=
  .workerSpawnChild true rfl rfl he_wg_precheck rfl
private theorem he_step_freeze (auth : UserAuthorization) :
    JointStep (fun _ => 2) auth heOrdSpawned heOrdFrozen :=
  .childFreezeClaimRequest rfl rfl (by decide) rfl
private theorem he_step_bind (auth : UserAuthorization) :
    JointStep (fun _ => 2) auth heOrdFrozen heOrdBound :=
  .childClaimBindOnServer rfl rfl rfl rfl (by decide) (by decide)

private theorem he_sc_claim4 :
    step ServerClaim.M (fun _ => 4) (ServerClaim.enc heT1.claim) ⟨"claim", [boolV true]⟩ =
      some (ServerClaim.enc heClaim1) := by decide
private theorem he_sc_claim2 :
    step ServerClaim.M (fun _ => 2) (ServerClaim.enc heT1.claim) ⟨"claim", [boolV true]⟩ =
      some (ServerClaim.enc heClaim1) := by decide
private theorem he_sc_leave4 :
    step ServerClaim.M (fun _ => 4) (ServerClaim.enc heClaim1)
      ⟨"leave", [natV 1, natV 1, boolV false]⟩ = some (ServerClaim.enc heClaimRel1) := by decide
private theorem he_so_create :
    step StartOrder.M (fun _ => 2) (StartOrder.enc ⟨0, 0⟩) ⟨"create", []⟩ =
      some (StartOrder.enc ⟨1, 0⟩) := by decide
private theorem he_so_accept :
    step StartOrder.M (fun _ => 2) (StartOrder.enc ⟨1, 0⟩) ⟨"accept", [boolV true]⟩ =
      some (StartOrder.enc ⟨2, 0⟩) := by decide
private theorem he_so_claim :
    step StartOrder.M (fun _ => 2) (StartOrder.enc ⟨2, 0⟩)
      ⟨"claim", [boolV true, boolV true, natV 1]⟩ = some (StartOrder.enc ⟨2, 1⟩) := by decide
private theorem he_so_preempt1 :
    step StartOrder.M (fun _ => 2) (StartOrder.enc ⟨1, 0⟩) ⟨"preempt", []⟩ =
      some (StartOrder.enc ⟨4, 0⟩) := by decide
private theorem he_so_preempt2 :
    step StartOrder.M (fun _ => 2) (StartOrder.enc ⟨2, 0⟩) ⟨"preempt", []⟩ =
      some (StartOrder.enc ⟨4, 0⟩) := by decide
private theorem he_so_no_supersede0 :
    step StartOrder.M (fun _ => 2) (StartOrder.enc ⟨0, 0⟩) ⟨"supersede", [natV 1]⟩ = none := by decide

private def heRec2 : ExecutionRecord :=
  (startBoundLedger (fun _ => 8) 1 1 2 1 heT2 (heSlotClaimed heT2) none).get (by decide)

private theorem heRec2_spec :
    startBoundLedger (fun _ => 8) 1 1 2 1 heT2 (heSlotClaimed heT2) none = some heRec2 ∧
    heRec2.launchRevision = 2 ∧ revisionOf heRec2.ledger = 2 ∧
    lookup "recRev" heRec2.ledger = some (natV 2) ∧
    heRec2.generation = 1 ∧ heRec2.boundOrder = true ∧ heRec2.released = none :=
  ⟨(Option.some_get _).symm, by decide, by decide, by decide, by decide, by decide, rfl⟩

private def heT20Linked : MemberSlot := { heT20 with handoffTo := some 30, cardRev := 2, specLines := setHandoffToLine heT20.specLines 30 }
private def heT20Claimed : MemberSlot :=
  { heT20Linked with card := ⟨2, true, 0, false⟩, claim := heClaim1, cardRev := 3 }

private theorem heT20Claimed_inv (mt : BoardState) (hBound : mt.bounds = ⟨4⟩) :
    SlotInv mt heT20Claimed :=
  ⟨by decide, by decide, by rw [hBound]; decide, by decide, (fun h => by cases h),
   fun _ => by decide, by decide, fun _ => ⟨rfl, rfl⟩, (fun h => by cases h),
   (fun h => by cases h), fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private def heRec20 : ExecutionRecord :=
  (startBoundLedger (fun _ => 8) 2 2 20 1 heT20Linked heT20Claimed none).get (by decide)

private theorem heRec20_spec :
    startBoundLedger (fun _ => 8) 2 2 20 1 heT20Linked heT20Claimed none = some heRec20 ∧
    heRec20.launchRevision = 3 ∧ revisionOf heRec20.ledger = 3 ∧
    lookup "recRev" heRec20.ledger = some (natV 3) ∧
    heRec20.generation = 1 ∧ heRec20.boundOrder = true ∧ heRec20.released = none :=
  ⟨(Option.some_get _).symm, by decide, by decide, by decide, by decide, by decide, rfl⟩

private def heHC0 : HandoffContract.HC := HandoffContract.initHC
private def heHC1 : HandoffContract.HC :=
  { heHC0 with predPhase := 2, frozen := true, predGen := 1, predHeld := true }
private def heHC2 : HandoffContract.HC :=
  { heHC1 with authStatus := 1, authContractMatch := true }
private def heHC3 : HandoffContract.HC :=
  { heHC2 with predPhase := 3, predHeld := false, handoffRecorded := true, handoffGen := 1, intentState := 1 }
private def heHC4 : HandoffContract.HC :=
  { heHC3 with stopWriteConfirmed := true, stopWriteFresh := true }
private def heHC5 : HandoffContract.HC :=
  { heHC4 with intentState := 2 }
private def heHC6 : HandoffContract.HC :=
  { heHC5 with succPhase := 2, succGen := 1, succHeld := true, intentState := 3 }
private def heHC3NoAuth : HandoffContract.HC :=
  { heHC1 with predPhase := 3, predHeld := false, handoffRecorded := true, handoffGen := 1 }
private def heHC4NoAuth : HandoffContract.HC :=
  { heHC3NoAuth with stopWriteConfirmed := true, stopWriteFresh := true }

private theorem he_hc_claimHead :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc heHC0)
      ⟨"claimHead", [boolV true, boolV true, boolV true]⟩ = some (HandoffContract.enc heHC1) := by decide
private theorem he_hc_grantAuth :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc heHC1)
      ⟨"grantAuth", [boolV false, boolV true, boolV true, boolV true]⟩ = some (HandoffContract.enc heHC2) := by decide
private theorem he_hc_commitHandoff :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc heHC2)
      ⟨"commitHandoff", [natV 1, boolV true, boolV true, boolV true]⟩ = some (HandoffContract.enc heHC3) := by decide
private theorem he_hc_commitHandoff_noAuth :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc heHC1)
      ⟨"commitHandoff", [natV 1, boolV true, boolV true, boolV true]⟩ = some (HandoffContract.enc heHC3NoAuth) := by decide
private theorem he_hc_stopWrite :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc heHC3)
      ⟨"confirmStopWrite", [boolV true, boolV true]⟩ = some (HandoffContract.enc heHC4) := by decide
private theorem he_hc_stopWrite_noAuth :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc heHC3NoAuth)
      ⟨"confirmStopWrite", [boolV true, boolV true]⟩ = some (HandoffContract.enc heHC4NoAuth) := by decide
private theorem he_hc_orderSucc :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc heHC4)
      ⟨"orderSuccessor", [boolV true, boolV true]⟩ = some (HandoffContract.enc heHC5) := by decide
private theorem he_hc_claimSucc :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc heHC5)
      ⟨"claimSuccessor", [boolV true, boolV true]⟩ = some (HandoffContract.enc heHC6) := by decide
private theorem he_hc_order_noAuth_false_ne (p : Params) (sh : Bool) (s : State)
    (h : step HandoffContract.M p (HandoffContract.enc heHC4NoAuth)
      ⟨"orderSuccessor", [boolV sh, boolV false]⟩ = some s) :
    lookup "intentState" s ≠ some (enumV 2) := by
  cases sh
  · cases h
  · have hEq : step HandoffContract.M p (HandoffContract.enc heHC4NoAuth)
        ⟨"orderSuccessor", [boolV true, boolV false]⟩ = some (HandoffContract.enc heHC4NoAuth) := rfl
    rw [hEq] at h; rw [← Option.some.inj h]; decide

private theorem he_step_focus_noop {cfg : UnifiedConfig} {u : UnifiedState} {so' : StartOrderWorkerProgress.JointState}
    (hStep : JointStep cfg.startOrderParams cfg.startOrderAuth u.startOrder so')
    (hClaim : OrderClaim u.board u.control.orderTask u.startOrder.claim)
    (hFrame : OrderWritable u so')
    (hNoCreate : u.startOrder.ord.st = 0 → so'.ord.st ≠ 1)
    (hNoTerm : ¬ UnboundTermination u.startOrder so')
    (hReady : WritesReady u.control) :
    UnifiedStep cfg u { u with startOrder := so' } := by
  have hNoop := maybeBumpOrderSeq_noop u.control u.control.orderTask hNoCreate
  have hs := UnifiedStep.stepStartOrder (cfg := cfg) (u := u) (so' := so') hStep hClaim hFrame
    (fun h0 h1 => (hNoCreate h0 h1).elim) (fun hT => (hNoTerm hT).elim) hReady
  rwa [hNoop] at hs

private theorem he_step_linked_noop {cfg : UnifiedConfig} {u : UnifiedState} {id : Nat}
    {next : StartOrderWorkerProgress.JointState}
    (hOther : id ≠ u.control.orderTask)
    (hStep : JointStep cfg.startOrderParams cfg.startOrderAuth (u.control.otherOrders id) next)
    (hClaim : OrderClaim u.board id (u.control.otherOrders id).claim)
    (hFrame : OrderFrame (u.control.otherOrders id) next)
    (hNoCreate : (u.control.otherOrders id).ord.st = 0 → next.ord.st ≠ 1)
    (hNoTerm : ¬ UnboundTermination (u.control.otherOrders id) next)
    (hReady : WritesReady u.control) :
    UnifiedStep cfg u { u with control := putOrder u.control id next } := by
  have hNoop := maybeBumpOrderSeq_noop (putOrder u.control id next) id hNoCreate
  have hs := UnifiedStep.stepLinkedOrder (cfg := cfg) (u := u) id hOther hStep hClaim hFrame
    (fun h0 h1 => (hNoCreate h0 h1).elim) (fun hT => (hNoTerm hT).elim) hReady
  rwa [hNoop] at hs

private theorem he_putOrder_focus (c : ControlPlaneState) (hFocus : c.orderTask = 1)
    (s : StartOrderWorkerProgress.JointState) : putOrder c 1 s = c := by
  cases c; dsimp only at hFocus; subst hFocus; simp [putOrder]

private theorem he_putFocus_focus (c : ControlPlaneState) (hFocus : c.orderTask = 1)
    (f s : StartOrderWorkerProgress.JointState) : putFocus c f 1 s = s := by
  unfold putFocus; rw [ite_eq_left hFocus.symm]

private def heT10Linked : MemberSlot := { heT10 with handoffTo := some 20, cardRev := 2, specLines := setHandoffToLine heT10.specLines 20 }
private def heT10Claimed : MemberSlot :=
  { heT10Linked with card := ⟨2, true, 0, false⟩, claim := heClaim1, cardRev := 3 }
private def heT10HandedOff : MemberSlot :=
  { heT10Claimed with card := ⟨7, true, 0, false⟩, claim := heClaimRel1, cardRev := 4 }

private theorem heT10Claimed_inv (mt : BoardState) (hBound : mt.bounds = ⟨4⟩) :
    SlotInv mt heT10Claimed :=
  ⟨by decide, by decide, by rw [hBound]; decide, by decide, (fun h => by cases h),
   fun _ => by decide, by decide, fun _ => ⟨rfl, rfl⟩, (fun h => by cases h),
   (fun h => by cases h), fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private theorem heT10HandedOff_inv (mt : BoardState) (hBound : mt.bounds = ⟨4⟩) :
    SlotInv mt heT10HandedOff :=
  ⟨by decide, by decide, by rw [hBound]; decide, by decide, (fun h => by cases h),
   (fun h => by cases h), by decide, fun _ => ⟨rfl, rfl⟩, (fun h => by cases h),
   (fun h => by cases h), fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

theorem witness_standalone_task2_order_and_preempt_claim (cfg : UnifiedConfig) :
    let c := heConfig cfg
    let p0 := heProd heBoardStandalone (servingControlPlane c.control 0 (fun _ => 0)) 1 heT1
    ∃ pPreBind pTask2Bound pTask1Preempted pEnd,
      ProdWellFormed c p0 ∧
      (∀ a b, ¬ (project p0).board.hasHandoffEdge a b) ∧
      WorkflowProgress.Path (ProdStep c) p0 pPreBind ∧
      (∀ v, v.board.members = [heT1, { heSlotClaimed heT2 with handoffTo := some 1 }, heT3] →
        ¬ entryAllows .postTaskClaim (project pPreBind) v) ∧
      ProdStep c pPreBind pTask2Bound ∧
      WorkflowProgress.Path (ProdStep c) pTask2Bound pTask1Preempted ∧
      WorkflowProgress.Path (ProdStep c) pTask1Preempted pEnd ∧
      (project pTask2Bound).board.members = [heT1, heSlotClaimed heT2, heT3] ∧
      (taskOrder (project pTask2Bound).control (project pTask2Bound).startOrder 2).ord = ⟨2, 1⟩ ∧
      (project pTask2Bound).control.orderSeq 2 = 1 ∧
      (project pTask1Preempted).board.members = [heSlotClaimed heT1, heSlotClaimed heT2, heT3] ∧
      (taskOrder (project pTask1Preempted).control (project pTask1Preempted).startOrder 1).ord = ⟨4, 0⟩ ∧
      (project pEnd).board.members = [heSlotClaimed heT1, heSlotClaimed heT2, heSlotClaimed heT3] ∧
      (taskOrder (project pEnd).control (project pEnd).startOrder 1).ord = ⟨4, 0⟩ ∧
      (taskOrder (project pEnd).control (project pEnd).startOrder 2).ord = ⟨2, 1⟩ ∧
      (taskOrder (project pEnd).control (project pEnd).startOrder 3).ord = ⟨4, 0⟩ ∧
      ProdWellFormed c pEnd := by
  intro c p0
  obtain ⟨hr2, hr2L, hr2R, hr2Rec, hr2G, hr2B, hr2Rel⟩ := heRec2_spec
  have hWf0 : ProdWellFormed c p0 :=
    heProd_wf cfg heBoardStandalone (servingControlPlane c.control 0 (fun _ => 0)) 1 heT1
      heBoardStandalone_inv (servingControlPlane_inv c.control 0 (fun _ => 0)) (fun _ => rfl) (fun _ => rfl)
  have hEnv0 : HeEnvInv p0 := ⟨rfl, rfl, fun _ _ _ => by simp [p0, heProd]⟩
  have hReady0 : WritesReady (project p0).control :=
    ⟨servingControlPlane_ready c.control 0 (fun _ => 0),
     servingControlPlane_policyBindingReady c.control 0 (fun _ => 0)⟩
  let u0 := project p0
  have hU0 : project p0 = u0 := rfl
  have hUniq : ∀ a b d : MemberSlot, a.taskID = 1 → b.taskID = 2 → d.taskID = 3 →
      ∀ m ∈ [a, b, d], [a, b, d].find? (·.taskID == m.taskID) = some m :=
    fun _ _ _ h1 h2 h3 => he_find_unique_3 h1 h2 h3 (by decide) (by decide) (by decide)
  have hNoEdge3 : ∀ {mt : BoardState} {a b d : MemberSlot},
      mt.members = [a, b, d] → a.handoffTo = none → b.handoffTo = none → d.handoffTo = none →
      ∀ x y, ¬ mt.hasHandoffEdge x y := by
    intro mt a b d hm ha hb hd
    refine he_no_edges_of_none ?_
    intro m hmem
    rw [hm] at hmem
    simp only [List.mem_cons, List.not_mem_nil, or_false] at hmem
    rcases hmem with rfl | rfl | rfl <;> assumption

  let u1 : UnifiedState := { u0 with control := bumpOrderSeq (putOrder u0.control 2 heOrdPending) 2 }
  have hStep1 : UnifiedStep c u0 u1 := by
    have hBump : maybeBumpOrderSeq (putOrder u0.control 2 heOrdPending) 2 (u0.control.otherOrders 2) heOrdPending =
        bumpOrderSeq (putOrder u0.control 2 heOrdPending) 2 := by
      unfold maybeBumpOrderSeq; exact ite_eq_left ⟨rfl, rfl⟩
    have hs := UnifiedStep.stepLinkedOrder (cfg := c) (u := u0) 2 (by show (2 : Nat) ≠ 1; decide)
      (he_step_create c.startOrderAuth)
      (.current ⟨heT2, by change heT2 ∈ [heT1, heT2, heT3]; simp, rfl, rfl, rfl⟩)
      (.inl ⟨rfl, rfl, rfl, rfl⟩) (fun _ _ ⟨p, hp⟩ => hNoEdge3 rfl rfl rfl rfl p 2 hp)
      (fun hT => by rcases hT.1 with h | h <;> cases h) hReady0
    rwa [hBump] at hs
  have hAllow1 : entryAllows .postStartOrders u0 u1 :=
    .inl ⟨2, heOrdPending, (fun ⟨p, hp⟩ => hNoEdge3 rfl rfl rfl rfl p 2 hp), ⟨rfl, ⟨fun _ => 2, he_so_create⟩⟩, rfl⟩
  obtain ⟨p1, hp1, hP1, hEnv1⟩ :=
    he_lift u1 .postStartOrders hU0 hEnv0 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ rfl rfl rfl) hStep1 hAllow1

  let u2 : UnifiedState := { u1 with control := putOrder u1.control 2 heOrdAccepted }
  have hStep2 : UnifiedStep c u1 u2 :=
    he_step_linked_noop (by show (2 : Nat) ≠ 1; decide) (he_step_accept c.startOrderAuth)
      (.current ⟨heT2, by change heT2 ∈ [heT1, heT2, heT3]; simp, rfl, rfl, rfl⟩)
      (.inl ⟨rfl, rfl, rfl, rfl⟩) (fun h0 => by cases h0)
      (fun hT => by rcases hT.2.2 with h | h | h <;> cases h) hReady0
  have hAllow2 : entryAllows .postStartOrderAccept u1 u2 :=
    ⟨2, heOrdAccepted, ⟨rfl, ⟨fun _ => 2, he_so_accept⟩⟩, rfl⟩
  obtain ⟨p2, hp2, hP2, hEnv2⟩ :=
    he_lift u2 .postStartOrderAccept hP1 hEnv1 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ rfl rfl rfl) hStep2 hAllow2

  let u3 : UnifiedState := { u2 with control := putOrder u2.control 2 heOrdSpawned }
  have hStep3 : UnifiedStep c u2 u3 :=
    he_step_linked_noop (by show (2 : Nat) ≠ 1; decide) (he_step_spawn c.startOrderAuth)
      (.current ⟨heT2, by change heT2 ∈ [heT1, heT2, heT3]; simp, rfl, rfl, rfl⟩)
      (.inr ⟨rfl, rfl, rfl⟩) (fun h0 => by cases h0)
      (fun hT => by rcases hT.2.2 with h | h | h <;> cases h) hReady0
  have hAllow3 : entryAllows .loopWorkerHostAgent u2 u3 := .inl ⟨2, heOrdSpawned, .inl rfl, rfl⟩
  obtain ⟨p3, hp3, hP3, hEnv3⟩ :=
    he_lift u3 .loopWorkerHostAgent hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ rfl rfl rfl) hStep3 hAllow3

  let u4 : UnifiedState := { u3 with control := putOrder u3.control 2 heOrdFrozen }
  have hStep4 : UnifiedStep c u3 u4 :=
    he_step_linked_noop (by show (2 : Nat) ≠ 1; decide) (he_step_freeze c.startOrderAuth)
      (.current ⟨heT2, by change heT2 ∈ [heT1, heT2, heT3]; simp, rfl, rfl, rfl⟩)
      (.inr ⟨rfl, rfl, rfl⟩) (fun h0 => by cases h0)
      (fun hT => by rcases hT.2.2 with h | h | h <;> cases h) hReady0
  have hAllow4 : entryAllows .loopWorkerHostAgent u3 u4 := .inl ⟨2, heOrdFrozen, .inl rfl, rfl⟩
  obtain ⟨p4, hp4, hP4, hEnv4⟩ :=
    he_lift u4 .loopWorkerHostAgent hP3 hEnv3 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ rfl rfl rfl) hStep4 hAllow4

  have hRejectBindMutate : ∀ v, v.board.members = [heT1, { heSlotClaimed heT2 with handoffTo := some 1 }, heT3] →
      ¬ entryAllows .postTaskClaim (project p4) v := by
    intro v hv hRoute
    have hMap := route_postTaskClaim_preserves_handoffTo hRoute
    rw [hv, hP4] at hMap
    change [(1, none), (2, some 1), (3, none)] = [(1, none), (2, none), (3, none)] at hMap
    cases hMap

  let txn2 : OrderTxn c.control.ledgerParams c.startOrderParams c.startOrderAuth u4.board u4.control u4.startOrder 2 := {
    kind := .bind, index := 1, before := heT2, after := heSlotClaimed heT2, next := heOrdBound, record := heRec2
    slot := rfl, identity := rfl, key := rfl, notDone := by decide, revision := rfl, releaseGen := fun h => by cases h
    scope := .current ⟨heT2, by change heT2 ∈ [heT1, heT2, heT3]; simp, rfl, rfl, rfl⟩
    goal := rfl, handoff := rfl, valid := heSlot_claimed_inv u4.board rfl 2 "task-2"
    lease := ⟨⟨"claim", [boolV true]⟩, he_sc_claim4⟩, order := he_step_bind c.startOrderAuth
    standaloneBind := fun _ => ⟨(fun ⟨s, hs⟩ => hNoEdge3 rfl rfl rfl rfl 2 s hs),
      (fun ⟨p, hp⟩ => hNoEdge3 rfl rfl rfl rfl p 2 hp)⟩
    effect := .bind rfl rfl rfl ⟨rfl, rfl, rfl, rfl, rfl⟩ rfl ⟨rfl, by decide⟩ rfl 1
      hr2 hr2L hr2R hr2Rec hr2G hr2B hr2Rel }
  let u5 : UnifiedState := { u4 with
    board := { u4.board with members := [heT1, heSlotClaimed heT2, heT3] }
    control := { putOrder u4.control 2 heOrdBound with
      execution := fun k => if k = 2 then some heRec2 else u4.control.execution k } }
  obtain ⟨p5, hp5, hP5, hEnv5⟩ :=
    he_lift u5 .postTaskClaim hP4 hEnv4 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ rfl rfl rfl) (.orderTxn 2 txn2 rfl hReady0 (fun h => by cases h))
      (.inr (.inr (.inr (.inl ⟨c, 2, txn2, (fun h => by cases h), rfl, rfl⟩))))

  let u6 : UnifiedState := { u5 with control := bumpOrderSeq u5.control 1, startOrder := heOrdPending }
  have hStep6 : UnifiedStep c u5 u6 := by
    have hBump : maybeBumpOrderSeq u5.control u5.control.orderTask u5.startOrder heOrdPending =
        bumpOrderSeq u5.control 1 := by unfold maybeBumpOrderSeq; exact ite_eq_left ⟨rfl, rfl⟩
    have hs := UnifiedStep.stepStartOrder (cfg := c) (u := u5) (so' := heOrdPending)
      (he_step_create c.startOrderAuth)
      (.current ⟨heT1, by change heT1 ∈ [heT1, heSlotClaimed heT2, heT3]; simp, rfl, rfl, rfl⟩)
      (.inl ⟨rfl, rfl, rfl, rfl⟩) (fun _ _ ⟨p, hp⟩ => hNoEdge3 rfl rfl rfl rfl p 1 hp)
      (fun hT => by rcases hT.1 with h | h <;> cases h) hReady0
    rwa [hBump] at hs
  obtain ⟨p6, hp6, hP6, hEnv6⟩ :=
    he_lift u6 .postStartOrders hP5 hEnv5 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ rfl rfl rfl) hStep6
      (.inl ⟨1, heOrdPending, (fun ⟨p, hp⟩ => hNoEdge3 rfl rfl rfl rfl p 1 hp), ⟨rfl, ⟨fun _ => 2, he_so_create⟩⟩,
        by rw [he_putOrder_focus u5.control rfl, he_putFocus_focus u5.control rfl]⟩)

  let u7 : UnifiedState := { u6 with startOrder := heOrdAccepted }
  obtain ⟨p7, hp7, hP7, hEnv7⟩ :=
    he_lift u7 .postStartOrderAccept hP6 hEnv6 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ rfl rfl rfl)
      (he_step_focus_noop (cfg := c) (he_step_accept c.startOrderAuth)
        (.current ⟨heT1, by change heT1 ∈ [heT1, heSlotClaimed heT2, heT3]; simp, rfl, rfl, rfl⟩)
        (.inl ⟨rfl, rfl, rfl, rfl⟩) (fun h0 => by cases h0)
        (fun hT => by rcases hT.2.2 with h | h | h <;> cases h) hReady0)
      ⟨1, heOrdAccepted, ⟨rfl, ⟨fun _ => 2, he_so_accept⟩⟩,
        by rw [he_putOrder_focus u6.control rfl, he_putFocus_focus u6.control rfl]⟩

  let wPre1 : TaskWrite c u7 := {
    kind := .claim, index := 0, m := heT1, n := heSlotClaimed heT1
    event := ⟨"claim", [boolV true]⟩, activeEdge := none, handoff := u7.control.handoff
    selected := rfl, active := .inl rfl, id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl⟩, lease := he_sc_claim4, card := .inr (by decide)
    contract := .standalone (by decide) (fun _ => ⟨(fun ⟨s, hs⟩ => hNoEdge3 rfl rfl rfl rfl 1 s hs),
      (fun ⟨p, hp⟩ => hNoEdge3 rfl rfl rfl rfl p 1 hp)⟩)
    valid := heSlot_claimed_inv u7.board rfl 1 "task-1" }
  let xPre1 : PreemptClaimOrder c u7 := {
    write := wPre1, isClaim := rfl, sameClaim := rfl
    openUnbound := ⟨.inr rfl, rfl⟩, nextOrd := ⟨4, 0⟩, leaseOrd := he_sc_claim2, preempt := he_so_preempt2 }
  let u8 : UnifiedState := { u7 with
    board := { u7.board with members := [heSlotClaimed heT1, heSlotClaimed heT2, heT3] }, startOrder := heOrdPreemptAccepted }
  have hEq8 : xPre1.apply = u8 := by
    have hP : putOrder u7.control 1 xPre1.nextOrder = u7.control := he_putOrder_focus u7.control rfl _
    have hF : putFocus u7.control u7.startOrder 1 xPre1.nextOrder = heOrdPreemptAccepted := he_putFocus_focus u7.control rfl _ _
    have hT : xPre1.write.m.taskID = 1 := rfl
    dsimp only [PreemptClaimOrder.apply]; rw [hT, hP, hF]; rfl
  obtain ⟨p8, hp8, hP8, hEnv8⟩ :=
    he_lift u8 .postTaskClaim hP7 hEnv7 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ rfl rfl rfl) (hEq8 ▸ UnifiedStep.preemptClaimOrder xPre1 hReady0 rfl) (.inr (.inl ⟨c, xPre1, hEq8.symm⟩))

  let u9 : UnifiedState := { u8 with control := bumpOrderSeq (putOrder u8.control 3 heOrdPending) 3 }
  have hStep9 : UnifiedStep c u8 u9 := by
    have hBump : maybeBumpOrderSeq (putOrder u8.control 3 heOrdPending) 3 (u8.control.otherOrders 3) heOrdPending =
        bumpOrderSeq (putOrder u8.control 3 heOrdPending) 3 := by unfold maybeBumpOrderSeq; exact ite_eq_left ⟨rfl, rfl⟩
    have hs := UnifiedStep.stepLinkedOrder (cfg := c) (u := u8) 3 (by show (3 : Nat) ≠ 1; decide)
      (he_step_create c.startOrderAuth)
      (.current ⟨heT3, by change heT3 ∈ [heSlotClaimed heT1, heSlotClaimed heT2, heT3]; simp, rfl, rfl, rfl⟩)
      (.inl ⟨rfl, rfl, rfl, rfl⟩) (fun _ _ ⟨p, hp⟩ => hNoEdge3 rfl rfl rfl rfl p 3 hp)
      (fun hT => by rcases hT.1 with h | h <;> cases h) hReady0
    rwa [hBump] at hs
  obtain ⟨p9, hp9, hP9, hEnv9⟩ :=
    he_lift u9 .postStartOrders hP8 hEnv8 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ rfl rfl rfl) hStep9
      (.inl ⟨3, heOrdPending, (fun ⟨p, hp⟩ => hNoEdge3 rfl rfl rfl rfl p 3 hp), ⟨rfl, ⟨fun _ => 2, he_so_create⟩⟩, rfl⟩)

  let wPre3 : TaskWrite c u9 := {
    kind := .claim, index := 2, m := heT3, n := heSlotClaimed heT3
    event := ⟨"claim", [boolV true]⟩, activeEdge := none, handoff := u9.control.handoff
    selected := rfl, active := .inl rfl, id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl⟩, lease := he_sc_claim4, card := .inr (by decide)
    contract := .standalone (by decide) (fun _ => ⟨(fun ⟨s, hs⟩ => hNoEdge3 rfl rfl rfl rfl 3 s hs),
      (fun ⟨p, hp⟩ => hNoEdge3 rfl rfl rfl rfl p 3 hp)⟩)
    valid := heSlot_claimed_inv u9.board rfl 3 "task-3" }
  let xPre3 : PreemptClaimOrder c u9 := {
    write := wPre3, isClaim := rfl, sameClaim := rfl
    openUnbound := ⟨.inl rfl, rfl⟩, nextOrd := ⟨4, 0⟩, leaseOrd := he_sc_claim2, preempt := he_so_preempt1 }
  let u10 : UnifiedState := { u9 with
    board := { u9.board with members := [heSlotClaimed heT1, heSlotClaimed heT2, heSlotClaimed heT3] }
    control := putOrder u9.control 3 heOrdPreemptPending }
  obtain ⟨p10, hp10, hP10, _⟩ :=
    he_lift u10 .postTaskClaim hP9 hEnv9 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ rfl rfl rfl) (.preemptClaimOrder xPre3 hReady0 rfl) (.inr (.inl ⟨c, xPre3, rfl⟩))

  have path04 : WorkflowProgress.Path (ProdStep c) p0 p4 :=
    .cons hp1 (.cons hp2 (.cons hp3 (.cons hp4 (.nil _))))
  have path58 : WorkflowProgress.Path (ProdStep c) p5 p8 :=
    .cons hp6 (.cons hp7 (.cons hp8 (.nil _)))
  have path810 : WorkflowProgress.Path (ProdStep c) p8 p10 :=
    .cons hp9 (.cons hp10 (.nil _))
  have fullPath : WorkflowProgress.Path (ProdStep c) p0 p10 :=
    path04.append (.cons hp5 (path58.append path810))
  have hWf10 : ProdWellFormed c p10 := (prod_refines_unified_terminal_path fullPath hWf0).1
  refine ⟨p4, p5, p8, p10, hWf0, hNoEdge3 rfl rfl rfl rfl, path04, hRejectBindMutate, hp5, path58, path810,
    by rw [hP5], by rw [hP5]; rfl, by rw [hP5]; rfl,
    by rw [hP8], by rw [hP8]; rfl,
    by rw [hP10], by rw [hP10]; rfl, by rw [hP10]; rfl, by rw [hP10]; rfl, hWf10⟩

theorem witness_non_default_handoff_edge_and_standalone_task2 (cfg : UnifiedConfig) :
    let c := heConfig cfg
    let p0 := heProd heBoardEdge (servingControlPlane c.control 0 (fun _ => 0)) 2 heT2
    ∃ pTask2Ord pMidLinked pHeadLinked pHeadClaimed pStopWrite30 pHandoff pStopWrite pOrdered20 pSuccClaimed,
      ProdWellFormed c p0 ∧
      (∀ a b, ¬ (project p0).board.hasHandoffEdge a b) ∧
      ProdStep c p0 pTask2Ord ∧ entryAllows .postStartOrders (project p0) (project pTask2Ord) ∧
      ProdStep c pTask2Ord pMidLinked ∧ entryAllows .putTaskDocument (project pTask2Ord) (project pMidLinked) ∧
      (project pMidLinked).board.hasHandoffEdge 20 30 ∧
      ProdStep c pMidLinked pHeadLinked ∧ entryAllows .putTaskDocument (project pMidLinked) (project pHeadLinked) ∧
      (project pHeadLinked).board.hasHandoffEdge 10 20 ∧ (project pHeadLinked).board.hasHandoffEdge 20 30 ∧
      ProdStep c pHeadLinked pHeadClaimed ∧
      WorkflowProgress.Path (ProdStep c) pHeadClaimed pStopWrite30 ∧
      (project pStopWrite30).control.handoffAuths = [⟨30, some 20, none, heT30.contractDigest, "v2"⟩] ∧
      (∀ x : HandoffOrderCreate c (project pStopWrite30), x.taskID = 20 → x.auto = true → False) ∧
      (∀ v, lookup "intentState" v.control.handoff = some (enumV 2) →
        ¬ entryAllows .postStartOrders (project pStopWrite30) v) ∧
      WorkflowProgress.Path (ProdStep c) pHeadClaimed pHandoff ∧
      ProdStep c pHandoff pStopWrite ∧
      (project pStopWrite).control.handoffActiveEdge = some (10, 20) ∧
      (project pStopWrite).control.handoffAuths = [⟨20, some 10, some 30, heT20Linked.contractDigest, "v2"⟩] ∧
      (∀ v, taskOrder v.control v.startOrder 30 ≠
          taskOrder (project pStopWrite).control (project pStopWrite).startOrder 30 →
        ¬ entryAllows .postStartOrders (project pStopWrite) v) ∧
      ProdStep c pStopWrite pOrdered20 ∧ entryAllows .postStartOrders (project pStopWrite) (project pOrdered20) ∧
      (taskOrder (project pOrdered20).control (project pOrdered20).startOrder 20).ord = ⟨1, 0⟩ ∧
      WorkflowProgress.Path (ProdStep c) pOrdered20 pSuccClaimed ∧
      (taskOrder (project pTask2Ord).control (project pTask2Ord).startOrder 2).ord = ⟨1, 0⟩ ∧
      (project pTask2Ord).control.orderSeq 2 = 1 ∧
      (project pHandoff).board.members = [heT2, heT10HandedOff, heT20Linked, heT30] ∧
      (project pSuccClaimed).board.members = [heT2, heT10HandedOff, heT20Claimed, heT30] ∧
      (project pSuccClaimed).board.hasHandoffEdge 10 20 ∧ (project pSuccClaimed).board.hasHandoffEdge 20 30 ∧
      (taskOrder (project pSuccClaimed).control (project pSuccClaimed).startOrder 2).ord = ⟨1, 0⟩ ∧
      (taskOrder (project pSuccClaimed).control (project pSuccClaimed).startOrder 20).ord = ⟨2, 1⟩ ∧
      (project pSuccClaimed).control.orderSeq 2 = 1 ∧ (project pSuccClaimed).control.orderSeq 20 = 1 ∧
      ProdWellFormed c pSuccClaimed := by
  intro c p0
  obtain ⟨hr20, hr20L, hr20R, hr20Rec, hr20G, hr20B, hr20Rel⟩ := heRec20_spec
  have hWf0 : ProdWellFormed c p0 :=
    heProd_wf cfg heBoardEdge (servingControlPlane c.control 0 (fun _ => 0)) 2 heT2
      heBoardEdge_inv (servingControlPlane_inv c.control 0 (fun _ => 0)) (fun _ => rfl) (fun _ => rfl)
  have hEnv0 : HeEnvInv p0 := ⟨rfl, rfl, fun _ _ _ => by simp [p0, heProd]⟩
  have hReady0 : WritesReady (project p0).control :=
    ⟨servingControlPlane_ready c.control 0 (fun _ => 0),
     servingControlPlane_policyBindingReady c.control 0 (fun _ => 0)⟩
  let u0 := project p0
  have hU0 : project p0 = u0 := rfl
  have hUniq : ∀ a b d e : MemberSlot, a.taskID = 2 → b.taskID = 10 → d.taskID = 20 → e.taskID = 30 →
      ∀ m ∈ [a, b, d, e], [a, b, d, e].find? (·.taskID == m.taskID) = some m :=
    fun _ _ _ _ h1 h2 h3 h4 => he_find_unique_4 h1 h2 h3 h4
      (by decide) (by decide) (by decide) (by decide) (by decide) (by decide)
  have hNoEdge4 : ∀ {mt : BoardState}, mt.members = [heT2, heT10, heT20, heT30] →
      ∀ a b, ¬ mt.hasHandoffEdge a b := by
    intro mt hm
    refine he_no_edges_of_none ?_
    intro m hmem
    rw [hm] at hmem
    simp only [List.mem_cons, List.not_mem_nil, or_false] at hmem
    rcases hmem with rfl | rfl | rfl | rfl <;> rfl
  have hEdge1020 : ∀ {mt : BoardState} {b d : MemberSlot},
      mt.members = [heT2, b, d, heT30] → b.taskID = 10 → b.handoffTo = some 20 → d.taskID = 20 →
      mt.hasHandoffEdge 10 20 := fun hm hb1 hb2 hd =>
    ⟨by decide, ⟨_, by rw [hm]; simp, hb1, hb2⟩, ⟨_, by rw [hm]; simp, hd⟩⟩
  have hEdge2030 : ∀ {mt : BoardState} {b d : MemberSlot},
      mt.members = [heT2, b, d, heT30] → d.taskID = 20 → d.handoffTo = some 30 →
      mt.hasHandoffEdge 20 30 := fun hm hd1 hd2 =>
    ⟨by decide, ⟨_, by rw [hm]; simp, hd1, hd2⟩, ⟨heT30, by rw [hm]; simp, rfl⟩⟩
  have hNotSucc10 : ∀ {mt : BoardState} {b d : MemberSlot},
      mt.members = [heT2, b, d, heT30] → b.handoffTo = some 20 → d.handoffTo = some 30 →
      ¬ mt.isHandoffSucc 10 := by
    rintro mt b d hm hb hd ⟨p, _, ⟨m, hmem, _, hTo⟩, _⟩
    rw [hm] at hmem
    simp only [List.mem_cons, List.not_mem_nil, or_false] at hmem
    rcases hmem with rfl | rfl | rfl | rfl
    · cases hTo
    · rw [hb] at hTo; cases hTo
    · rw [hd] at hTo; cases hTo
    · cases hTo

  let u1 : UnifiedState := { u0 with control := bumpOrderSeq (putOrder u0.control 2 heOrdPending) 2 }
  have hStep1 : UnifiedStep c u0 u1 := by
    have hBump : maybeBumpOrderSeq (putOrder u0.control 2 heOrdPending) 2 (u0.control.otherOrders 2) heOrdPending =
        bumpOrderSeq (putOrder u0.control 2 heOrdPending) 2 := by
      unfold maybeBumpOrderSeq; exact ite_eq_left ⟨rfl, rfl⟩
    have hs := UnifiedStep.stepLinkedOrder (cfg := c) (u := u0) 2 (by show (2 : Nat) ≠ 1; decide)
      (he_step_create c.startOrderAuth)
      (.current ⟨heT2, by change heT2 ∈ [heT2, heT10, heT20, heT30]; simp, rfl, rfl, rfl⟩)
      (.inl ⟨rfl, rfl, rfl, rfl⟩) (fun _ _ ⟨p, hp⟩ => hNoEdge4 rfl p 2 hp)
      (fun hT => by rcases hT.1 with h | h <;> cases h) hReady0
    rwa [hBump] at hs
  have hAllow1 : entryAllows .postStartOrders u0 u1 :=
    .inl ⟨2, heOrdPending, (fun ⟨p, hp⟩ => hNoEdge4 rfl p 2 hp), ⟨rfl, ⟨fun _ => 2, he_so_create⟩⟩, rfl⟩
  obtain ⟨p1, hp1, hP1, hEnv1⟩ :=
    he_lift u1 .postStartOrders hU0 hEnv0 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ _ rfl rfl rfl rfl) hStep1 hAllow1

  let xLinkMid : HandoffLinkEdit u1 := {
    index := 2, pred := heT20, succ := heT30
    slot := rfl
    succMem := by change heT30 ∈ [heT2, heT10, heT20, heT30]; simp
    distinct := by show (20 : Nat) ≠ 30; decide
    predTodo := rfl, predUnclaimed := rfl, succTodo := rfl
    notFrozen := rfl, noPredLink := rfl
    noExistingIncoming := fun ⟨p, hp⟩ => hNoEdge4 rfl p 30 hp
    noTwoCycle := by decide
    noOpenSuccOrder := ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩ }
  let u1M := xLinkMid.apply
  have hStep1M : UnifiedStep c u1 u1M := .linkHandoffEdge xLinkMid hReady0 rfl
  have hAllow1M : entryAllows .putTaskDocument u1 u1M := .inr (.inr (.inl ⟨xLinkMid, rfl⟩))
  obtain ⟨p1M, hp1M, hP1M, hEnv1M⟩ :=
    he_lift u1M .putTaskDocument hP1 hEnv1 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ _ rfl rfl rfl rfl) hStep1M hAllow1M

  have hNotSucc20_1M : ¬ u1M.board.isHandoffSucc 20 := by
    rintro ⟨p, _, ⟨m, hm, _, hTo⟩, _⟩
    change m ∈ [heT2, heT10, heT20Linked, heT30] at hm
    simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
    rcases hm with rfl | rfl | rfl | rfl <;> cases hTo

  let xLinkHead : HandoffLinkEdit u1M := {
    index := 1, pred := heT10, succ := heT20Linked
    slot := rfl
    succMem := by change heT20Linked ∈ [heT2, heT10, heT20Linked, heT30]; simp
    distinct := by show (10 : Nat) ≠ 20; decide
    predTodo := rfl, predUnclaimed := rfl, succTodo := rfl
    notFrozen := rfl, noPredLink := rfl
    noExistingIncoming := hNotSucc20_1M
    noTwoCycle := by decide
    noOpenSuccOrder := ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩ }
  let u1L := xLinkHead.apply
  have hStep1L : UnifiedStep c u1M u1L := .linkHandoffEdge xLinkHead hReady0 rfl
  have hAllow1L : entryAllows .putTaskDocument u1M u1L := .inr (.inr (.inl ⟨xLinkHead, rfl⟩))
  obtain ⟨p1L, hp1L, hP1L, hEnv1L⟩ :=
    he_lift u1L .putTaskDocument hP1M hEnv1M (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ _ rfl rfl rfl rfl) hStep1L hAllow1L

  let wHead10 : TaskWrite c u1L := {
    kind := .claim, index := 1, m := heT10Linked, n := heT10Claimed
    event := ⟨"claim", [boolV true]⟩, activeEdge := some (10, 20), handoff := HandoffContract.enc heHC1
    selected := rfl, active := .inl rfl, id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl⟩, lease := he_sc_claim4, card := .inr (by decide)
    contract := .head (hEdge1020 rfl rfl rfl rfl) (hNotSucc10 rfl rfl rfl) (.inl rfl) rfl rfl true true true he_hc_claimHead
    valid := heT10Claimed_inv u1L.board rfl }
  let u2 := wHead10.apply
  have hStep2 : UnifiedStep c u1L u2 :=
    .taskWrite wHead10 (by show TaskMutation.claim ≠ .handoff; decide)
      (fun _ => ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩)
      hReady0 (fun h => by cases h.1) rfl
  have hAllow2 : entryAllows .postTaskClaim u1L u2 :=
    .inl ⟨c, wHead10, rfl, by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide, rfl⟩
  obtain ⟨p2, hp2, hP2, hEnv2⟩ :=
    he_lift u2 .postTaskClaim hP1L hEnv1L (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ _ rfl rfl rfl rfl) hStep2 hAllow2

  let b30 : HandoffAuthBinding := ⟨30, some 20, none, heT30.contractDigest, "v2"⟩
  let b20 : HandoffAuthBinding := ⟨20, some 10, some 30, heT20Linked.contractDigest, "v2"⟩
  have hB20Match : ∀ {mt : BoardState} {a : MemberSlot}, mt.members = [heT2, a, heT20Linked, heT30] →
      a.taskID = 10 → a.handoffTo = some 20 → mt.authBindingMatches b20 := fun hm ha1 ha2 =>
    ⟨heT20Linked, by rw [hm]; simp, rfl, rfl, rfl, rfl, hEdge1020 hm ha1 ha2 rfl⟩
  have hUnmatch30 : ∀ p s b, u2.control.handoffActiveEdge = some (p, s) → b ∈ [b30] → b.taskID = s →
      b.incomingPred = some p → False := by
    intro p s b hEq hb hTid _
    have hs : (10, 20).snd = (p, s).snd := congrArg Prod.snd (Option.some.inj hEq)
    rcases List.mem_singleton.mp hb with rfl; dsimp only at hs; rw [← hs] at hTid; cases hTid
  let xGrant30 : HandoffGrantAuth c u2 := {
    bindings := [b30], nonEmpty := by decide
    allMatch := fun b hb => by
      rcases List.mem_singleton.mp hb with rfl
      exact ⟨heT30, by change heT30 ∈ [heT2, heT10Claimed, heT20Linked, heT30]; simp, rfl, rfl, rfl, rfl, hEdge2030 rfl rfl rfl⟩
    handoff := u2.control.handoff, effect := .inr ⟨hUnmatch30, rfl⟩ }
  let u3Only30 := xGrant30.apply
  obtain ⟨p3N, hp3N, hP3N, hEnv3N⟩ :=
    he_lift u3Only30 .postStartAuthorizations hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ _ rfl rfl rfl rfl) (.handoffGrantAuth xGrant30 hReady0) ⟨c, xGrant30, rfl⟩

  have hNoAuth20Of30 : ∀ (mt : BoardState) (ct : ControlPlaneState) (p : Nat),
      ct.handoffAuths = [b30] → ¬ mt.hasMatchingAuth ct p 20 := by
    rintro mt ct p hA ⟨b, hb, hTid, _, _⟩
    rw [hA] at hb; rcases List.mem_singleton.mp hb with rfl; cases hTid

  let wCommit10N : TaskWrite c u3Only30 := {
    kind := .handoff, index := 1, m := heT10Claimed, n := heT10HandedOff
    event := ⟨"leave", [natV 1, natV 1, boolV false]⟩, activeEdge := some (10, 20)
    handoff := HandoffContract.enc heHC3NoAuth
    selected := rfl, active := .inr (.inl rfl), id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl, rfl⟩, lease := he_sc_leave4, card := .inr (by decide)
    contract := .first (hEdge1020 rfl rfl rfl rfl) rfl rfl rfl true true true he_hc_commitHandoff_noAuth
    valid := heT10HandedOff_inv u3Only30.board rfl }
  let xCommit10N : HandoffCommit c u3Only30 := {
    pred := 10, succ := 20, edge := hEdge1020 rfl rfl rfl rfl, activeEdge := rfl, write := wCommit10N
    authTargetMatch := ⟨(fun h => by
      change lookup "intentState" (HandoffContract.enc heHC3NoAuth) = some (enumV 1) at h
      have h0 : lookup "intentState" (HandoffContract.enc heHC3NoAuth) = some (enumV 0) := by decide
      rw [h0] at h; cases h),
      (fun ⟨hm, _⟩ => (hNoAuth20Of30 _ _ _ rfl hm).elim)⟩
    isPred := rfl, isHandoff := rfl, distinct := by show (10 : Nat) ≠ 20; decide
    succTodo := ⟨heT20Linked, by change heT20Linked ∈ [heT2, heT10Claimed, heT20Linked, heT30]; simp, rfl, rfl⟩
    nextOrder := initJoint, orderEffect := .noneApplicable (fun h => by cases h.1) he_so_no_supersede0 }
  let u4N := xCommit10N.apply
  obtain ⟨p4N, hp4N, hP4N, hEnv4N⟩ :=
    he_lift u4N .postTaskHandoff hP3N hEnv3N (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ _ rfl rfl rfl rfl) (.handoffCommit xCommit10N hReady0 rfl) (.inl ⟨c, xCommit10N, rfl⟩)

  let u5N : UnifiedState := { u4N with control := { u4N.control with handoff := HandoffContract.enc heHC4NoAuth } }
  have hStep5N : UnifiedStep c u4N u5N :=
    .stepControl (.handoffStandalone hReady0.1 hReady0.2 (.inl rfl) he_hc_stopWrite_noAuth)
  obtain ⟨p5N, hp5N, hP5N, _⟩ :=
    he_lift u5N .postTaskHandoffStopWrite hP4N hEnv4N (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ _ rfl rfl rfl rfl) hStep5N
      ⟨c.control.handoff, _, _, he_hc_stopWrite_noAuth, rfl, rfl⟩

  have hRejectAuto20 : ∀ x : HandoffOrderCreate c (project p5N), x.taskID = 20 → x.auto = true → False := by
    rw [hP5N]; intro x hT20 hAuto
    exact handoffOrderCreate_rejects_wrong_card x (.inr (.inr ⟨hAuto, by rw [← x.isSucc, hT20]; exact hNoAuth20Of30 _ _ _ rfl⟩))
  have hRejectAutoOrderRoute : ∀ v, lookup "intentState" v.control.handoff = some (enumV 2) →
      ¬ entryAllows .postStartOrders (project p5N) v := by
    rw [hP5N]; intro v hInt hAllow
    rcases hAllow with ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, x, rfl⟩
    · have h0 : lookup "intentState" (HandoffContract.enc heHC4NoAuth) = some (enumV 0) := by decide
      simp only [bumpOrderSeq, putOrder] at hInt
      change lookup "intentState" (HandoffContract.enc heHC4NoAuth) = some (enumV 2) at hInt; rw [h0] at hInt; cases hInt
    · have h0 : lookup "intentState" (HandoffContract.enc heHC4NoAuth) = some (enumV 0) := by decide
      simp only [restartOrder, bumpOrderSeq, putOrder] at hInt
      change lookup "intentState" (HandoffContract.enc heHC4NoAuth) = some (enumV 2) at hInt; rw [h0] at hInt; cases hInt
    · cases hAuto : x.auto with
      | true =>
        have hS : x.succ = 20 := (congrArg Prod.snd (Option.some.inj x.activeEdge)).symm
        exact handoffOrderCreate_rejects_wrong_card x (.inr (.inr ⟨hAuto, by rw [hS]; exact hNoAuth20Of30 _ _ _ rfl⟩))
      | false =>
        have hc := x.contract; rw [hAuto] at hc
        exact he_hc_order_noAuth_false_ne _ x.sameHost x.handoff hc hInt

  let xGrant20 : HandoffGrantAuth c u2 := {
    bindings := [b20], nonEmpty := by decide
    allMatch := fun b hb => by rcases List.mem_singleton.mp hb with rfl; exact hB20Match rfl rfl rfl
    handoff := HandoffContract.enc heHC2
    effect := .inl ⟨10, 20, b20, rfl, List.mem_cons_self, rfl, rfl, _, rfl, he_hc_grantAuth⟩ }
  let u3 := xGrant20.apply
  obtain ⟨p3, hp3, hP3, hEnv3⟩ :=
    he_lift u3 .postStartAuthorizations hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ _ rfl rfl rfl rfl) (.handoffGrantAuth xGrant20 hReady0) ⟨c, xGrant20, rfl⟩

  let wCommit10 : TaskWrite c u3 := {
    kind := .handoff, index := 1, m := heT10Claimed, n := heT10HandedOff
    event := ⟨"leave", [natV 1, natV 1, boolV false]⟩, activeEdge := some (10, 20), handoff := HandoffContract.enc heHC3
    selected := rfl, active := .inr (.inl rfl), id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl, rfl⟩, lease := he_sc_leave4, card := .inr (by decide)
    contract := .first (hEdge1020 rfl rfl rfl rfl) rfl rfl rfl true true true he_hc_commitHandoff
    valid := heT10HandedOff_inv u3.board rfl }
  let xCommit10 : HandoffCommit c u3 := {
    pred := 10, succ := 20, edge := hEdge1020 rfl rfl rfl rfl, activeEdge := rfl, write := wCommit10
    authTargetMatch := ⟨fun _ => ⟨⟨b20, List.mem_cons_self, rfl, rfl, hB20Match rfl rfl rfl⟩,
      .inr (by decide : lookup "authContractMatch" (HandoffContract.enc heHC2) = some (boolV true))⟩,
      fun _ => (by decide : lookup "intentState" (HandoffContract.enc heHC3) = some (enumV 1))⟩
    isPred := rfl, isHandoff := rfl, distinct := by show (10 : Nat) ≠ 20; decide
    succTodo := ⟨heT20Linked, by change heT20Linked ∈ [heT2, heT10Claimed, heT20Linked, heT30]; simp, rfl, rfl⟩
    nextOrder := initJoint, orderEffect := .noneApplicable (fun h => by cases h.1) he_so_no_supersede0 }
  let u4 := xCommit10.apply
  obtain ⟨p4, hp4, hP4, hEnv4⟩ :=
    he_lift u4 .postTaskHandoff hP3 hEnv3 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ _ rfl rfl rfl rfl) (.handoffCommit xCommit10 hReady0 rfl) (.inl ⟨c, xCommit10, rfl⟩)

  let u5 : UnifiedState := { u4 with control := { u4.control with handoff := HandoffContract.enc heHC4 } }
  have hStep5 : UnifiedStep c u4 u5 := .stepControl (.handoffStandalone hReady0.1 hReady0.2 (.inl rfl) he_hc_stopWrite)
  obtain ⟨p5, hp5, hP5, hEnv5⟩ :=
    he_lift u5 .postTaskHandoffStopWrite hP4 hEnv4 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ _ rfl rfl rfl rfl) hStep5 ⟨c.control.handoff, _, _, he_hc_stopWrite, rfl, rfl⟩

  have hRejectOrder30 : ∀ v, taskOrder v.control v.startOrder 30 ≠
      taskOrder (project p5).control (project p5).startOrder 30 →
      ¬ entryAllows .postStartOrders (project p5) v := by
    rw [hP5]
    intro v hChg hAllow
    rcases hAllow with ⟨id, next, notSucc, _, rfl⟩ | ⟨pm, id, notSucc, _, rfl⟩ | ⟨cfg', x, rfl⟩
    · by_cases hId : id = 30
      · exact notSucc (hId ▸ ⟨20, hEdge2030 rfl rfl rfl⟩)
      · exact hChg ((read_written_order u5.control u5.startOrder id 30 next).trans
          (ite_eq_right (Ne.symm hId)))
    · by_cases hId : id = 30
      · exact notSucc (hId ▸ ⟨20, hEdge2030 rfl rfl rfl⟩)
      · exact hChg ((read_written_order u5.control u5.startOrder id 30 _).trans
          (ite_eq_right (Ne.symm hId)))
    · by_cases hId : x.taskID = 30
      · exact handoffOrderCreate_rejects_wrong_card x (.inr (.inl ⟨10, 20, rfl, hId ▸ by decide⟩))
      · exact hChg ((handoffOrderCreate_targets_succ_unbound_and_preserves_others x).2.2.2.2.2 30
          (fun eq => hId (x.isSucc.trans eq.symm)))

  let xOrder20 : HandoffOrderCreate c u5 := {
    pred := 10, succ := 20, edge := hEdge1020 rfl rfl rfl rfl, activeEdge := rfl
    predHandedOff := ⟨heT10HandedOff, by change heT10HandedOff ∈ [heT2, heT10HandedOff, heT20Linked, heT30]; simp, rfl, rfl⟩
    taskID := 20, isSucc := rfl
    distinct := by show (10 : Nat) ≠ 20; decide
    target := ⟨heT20Linked, by change heT20Linked ∈ [heT2, heT10HandedOff, heT20Linked, heT30]; simp, rfl, rfl, rfl, rfl⟩
    sameHost := true, auto := true, autoAuth := fun _ => ⟨b20, List.mem_cons_self, rfl, rfl, hB20Match rfl rfl rfl⟩
    handoff := HandoffContract.enc heHC5, contract := he_hc_orderSucc
    nextOrder := heOrdPending, order := .fresh (he_step_create c.startOrderAuth) he_so_create rfl, unbound := rfl }
  let u6 := xOrder20.apply
  have hAllow6 : entryAllows .postStartOrders u5 u6 := .inr (.inr ⟨c, xOrder20, rfl⟩)
  obtain ⟨p6, hp6, hP6, hEnv6⟩ :=
    he_lift u6 .postStartOrders hP5 hEnv5 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ _ rfl rfl rfl rfl) (.handoffOrderCreate xOrder20 hReady0) hAllow6

  let u7 : UnifiedState := { u6 with control := putOrder u6.control 20 heOrdAccepted }
  obtain ⟨p7, hp7, hP7, hEnv7⟩ :=
    he_lift u7 .postStartOrderAccept hP6 hEnv6 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ _ rfl rfl rfl rfl)
      (he_step_linked_noop (cfg := c) (by show (20 : Nat) ≠ 1; decide) (he_step_accept c.startOrderAuth)
        (.current ⟨heT20Linked, by change heT20Linked ∈ [heT2, heT10HandedOff, heT20Linked, heT30]; simp, rfl, rfl, rfl⟩)
        (.inl ⟨rfl, rfl, rfl, rfl⟩) (fun h0 => by cases h0) (fun hT => by rcases hT.2.2 with h | h | h <;> cases h) hReady0)
      ⟨20, heOrdAccepted, ⟨rfl, ⟨fun _ => 2, he_so_accept⟩⟩, rfl⟩

  let u8 : UnifiedState := { u7 with control := putOrder u7.control 20 heOrdSpawned }
  obtain ⟨p8, hp8, hP8, hEnv8⟩ :=
    he_lift u8 .loopWorkerHostAgent hP7 hEnv7 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ _ rfl rfl rfl rfl)
      (he_step_linked_noop (cfg := c) (by show (20 : Nat) ≠ 1; decide) (he_step_spawn c.startOrderAuth)
        (.current ⟨heT20Linked, by change heT20Linked ∈ [heT2, heT10HandedOff, heT20Linked, heT30]; simp, rfl, rfl, rfl⟩)
        (.inr ⟨rfl, rfl, rfl⟩) (fun h0 => by cases h0) (fun hT => by rcases hT.2.2 with h | h | h <;> cases h) hReady0)
      (.inl ⟨20, heOrdSpawned, .inl rfl, rfl⟩)

  let u9 : UnifiedState := { u8 with control := putOrder u8.control 20 heOrdFrozen }
  obtain ⟨p9, hp9, hP9, hEnv9⟩ :=
    he_lift u9 .loopWorkerHostAgent hP8 hEnv8 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ _ rfl rfl rfl rfl)
      (he_step_linked_noop (cfg := c) (by show (20 : Nat) ≠ 1; decide) (he_step_freeze c.startOrderAuth)
        (.current ⟨heT20Linked, by change heT20Linked ∈ [heT2, heT10HandedOff, heT20Linked, heT30]; simp, rfl, rfl, rfl⟩)
        (.inr ⟨rfl, rfl, rfl⟩) (fun h0 => by cases h0) (fun hT => by rcases hT.2.2 with h | h | h <;> cases h) hReady0)
      (.inl ⟨20, heOrdFrozen, .inl rfl, rfl⟩)

  let xSucc20 : HandoffClaimOrder c u9 := {
    pred := 10, succ := 20, edge := hEdge1020 rfl rfl rfl rfl, role := .successor true true
    headOnly := (fun ⟨_, _, _, h⟩ => by cases h), headEdge := (fun ⟨_, _, _, h⟩ => by cases h)
    succEdge := fun _ => ⟨rfl, ⟨heT10HandedOff, by change heT10HandedOff ∈ [heT2, heT10HandedOff, heT20Linked, heT30]; simp, rfl, rfl⟩⟩
    succAuth := fun _ _ => ⟨b20, List.mem_cons_self, rfl, rfl, hB20Match rfl rfl rfl⟩
    index := 2, before := heT20Linked, after := heT20Claimed, taskID := 20, orderTask := 20
    requestOrderID := 1, nextOrder := heOrdBound, record := heRec20, handoff := HandoffContract.enc heHC6
    slot := rfl, identity := rfl, key := rfl, roleMatch := rfl, distinct := by show (10 : Nat) ≠ 20; decide
    orderIDPos := by decide, orderIDMatch := rfl, goal := rfl, unmodified := rfl, revision := rfl
    valid := heT20Claimed_inv u9.board rfl
    card := by decide, lease := he_sc_claim4, orderClaim := he_so_claim
    order := he_step_bind c.startOrderAuth
    effect := .bind rfl rfl rfl ⟨rfl, rfl, rfl, rfl, rfl⟩ rfl ⟨rfl, by decide⟩ rfl 2
      hr20 hr20L hr20R hr20Rec hr20G hr20B hr20Rel
    contract := he_hc_claimSucc }
  let u10 := xSucc20.apply
  have hStep10 : UnifiedStep c u9 u10 := .handoffClaimOrder xSucc20 hReady0 rfl
  have hAllow10 : entryAllows .postTaskClaim u9 u10 := .inr (.inr (.inr (.inr ⟨c, xSucc20, rfl⟩)))
  obtain ⟨p10, hp10, hP10, _⟩ :=
    he_lift u10 .postTaskClaim hP9 hEnv9 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (hUniq _ _ _ _ rfl rfl rfl rfl) hStep10 hAllow10

  have path25N : WorkflowProgress.Path (ProdStep c) p2 p5N := .cons hp3N (.cons hp4N (.cons hp5N (.nil _)))
  have path24 : WorkflowProgress.Path (ProdStep c) p2 p4 := .cons hp3 (.cons hp4 (.nil _))
  have path610 : WorkflowProgress.Path (ProdStep c) p6 p10 :=
    .cons hp7 (.cons hp8 (.cons hp9 (.cons hp10 (.nil _))))
  have fullPath : WorkflowProgress.Path (ProdStep c) p0 p10 :=
    .cons hp1 (.cons hp1M (.cons hp1L (.cons hp2 (path24.append (.cons hp5 (.cons hp6 path610))))))
  have hWf10 : ProdWellFormed c p10 := (prod_refines_unified_terminal_path fullPath hWf0).1
  refine ⟨p1, p1M, p1L, p2, p5N, p4, p5, p6, p10, hWf0, hNoEdge4 rfl, hp1, hP1.symm ▸ hAllow1,
    hp1M, hP1.symm ▸ hP1M.symm ▸ hAllow1M, by rw [hP1M]; exact xLinkMid.establishes_edge,
    hp1L, hP1M.symm ▸ hP1L.symm ▸ hAllow1L, by rw [hP1L]; exact xLinkHead.establishes_edge,
    by rw [hP1L]; exact xLinkHead.preserves_existing_edges xLinkMid.establishes_edge,
    hp2, path25N, by rw [hP5N]; rfl, hRejectAuto20, hRejectAutoOrderRoute,
    path24, hp5, by rw [hP5]; rfl, by rw [hP5]; rfl, hRejectOrder30, hp6, hP5.symm ▸ hP6.symm ▸ hAllow6,
    by rw [hP6]; rfl, path610,
    by rw [hP1]; rfl, by rw [hP1]; rfl, by rw [hP4]; rfl,
    by rw [hP10]; rfl, by rw [hP10]; exact hEdge1020 rfl rfl rfl rfl,
    by rw [hP10]; exact hEdge2030 rfl rfl rfl,
    by rw [hP10]; rfl, by rw [hP10]; rfl,
    by rw [hP10]; rfl, by rw [hP10]; rfl, hWf10⟩

end KanderFormal.Proofs.UnifiedWorkflowRefinement
