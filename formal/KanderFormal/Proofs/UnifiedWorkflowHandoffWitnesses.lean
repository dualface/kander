import KanderFormal.Proofs.UnifiedWorkflowHandoffOrders

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow TaskBoard StartOrderWorkerProgress

private def hoConfig (cfg : UnifiedConfig) : UnifiedConfig :=
  { cfg with
    control := { cfg.control with handoff := fun _ => 2, ledgerParams := fun _ => 8 }
    startOrderParams := fun _ => 2 }

private def hoSlot (id : Nat) (branch : String) : MemberSlot :=
  { taskID := id, goal := .deliver, card := ⟨1, true, 0, false⟩, claim := ⟨false, 0, 0, false⟩,
    delivery := ⟨0, 0, 0, 0, false⟩, cardRev := 1, cycleBound := false, receiptGen := none,
    receiptMemberGen := none, archivedRecord := none, doneResult := none, git := ⟨branch, "v2"⟩ }

private def hoPred0 : MemberSlot := { hoSlot 1 "task-pred" with handoffTo := some 2 }
private def hoSucc0 : MemberSlot := hoSlot 2 "task-succ"
private def hoOther0 : MemberSlot := hoSlot 3 "task-other"
private def hoOrdPending : StartOrderWorkerProgress.JointState := { initJoint with ord := ⟨1, 0⟩ }
private def hoOrdAccepted : StartOrderWorkerProgress.JointState :=
  { initJoint with ord := ⟨2, 0⟩, hostOnline := true, workerKnown := true, workerQueued := true }
private def hoOrdSpawned : StartOrderWorkerProgress.JointState :=
  { hoOrdAccepted with workerQueued := false, child := .fresh, receipt := .prepared }
private def hoOrdFrozen : StartOrderWorkerProgress.JointState :=
  { hoOrdSpawned with receipt := .claimPending, claimKeyFrozen := true }
private def hoClaim1 : ServerClaim.Cl := ⟨true, 2, 1, true⟩
private def hoClaimRel1 : ServerClaim.Cl := ⟨false, 4, 1, true⟩
private def hoOrdBound : StartOrderWorkerProgress.JointState :=
  { hoOrdFrozen with claim := hoClaim1, ord := ⟨2, 1⟩, execRecord := .pending, receiptGen := 1 }
private def hoOrdSuperseded : StartOrderWorkerProgress.JointState :=
  { hoOrdBound with claim := hoClaimRel1, ord := ⟨4, 1⟩, execRecord := .ended }
private def hoOrdCancelled : StartOrderWorkerProgress.JointState := { hoOrdPending with ord := ⟨5, 0⟩ }
private def hoOrdRetry : StartOrderWorkerProgress.JointState := retryState hoOrdCancelled
private def hoOrdRetryAccepted : StartOrderWorkerProgress.JointState :=
  { hoOrdRetry with ord := ⟨2, 0⟩, hostOnline := true, workerKnown := true, workerQueued := true }
private def hoOrdRetrySpawned : StartOrderWorkerProgress.JointState :=
  { hoOrdRetryAccepted with workerQueued := false, child := .fresh, receipt := .prepared }
private def hoOrdRetryFrozen : StartOrderWorkerProgress.JointState :=
  { hoOrdRetrySpawned with receipt := .claimPending, claimKeyFrozen := true }
private def hoOrdRetryBound : StartOrderWorkerProgress.JointState :=
  { hoOrdRetryFrozen with claim := hoClaim1, ord := ⟨2, 1⟩, execRecord := .pending, receiptGen := 1 }
private def hoPredClaimed : MemberSlot := { hoPred0 with card := ⟨2, true, 0, false⟩, claim := hoClaim1, cardRev := 2 }
private def hoPredHandedOff : MemberSlot := { hoPredClaimed with card := ⟨7, true, 0, false⟩, claim := hoClaimRel1, cardRev := 3 }
private def hoSuccClaimed : MemberSlot := { hoSucc0 with card := ⟨2, true, 0, false⟩, claim := hoClaim1, cardRev := 2 }
private def hoBoard0 : BoardState := ⟨⟨4⟩, [hoPred0, hoSucc0, hoOther0], []⟩

private theorem hoBoard0_inv : BoardInv hoBoard0 := by
  refine ⟨by decide, ?_⟩
  intro m hm
  simp only [hoBoard0, List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl <;>
    exact ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide,
      fun _ => ⟨rfl, rfl⟩, (fun h => by cases h), (fun h => by cases h),
      fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private theorem hoSlot_claimed_inv (s : MemberSlot) (hBase : s = hoPredClaimed ∨ s = hoSuccClaimed) :
    SlotInv hoBoard0 s := by
  rcases hBase with rfl | rfl <;>
    exact ⟨by decide, by decide, by decide, by decide, (fun h => by cases h), fun _ => by decide,
      by decide, fun _ => ⟨rfl, rfl⟩, (fun h => by cases h), (fun h => by cases h),
      fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private theorem hoSlot_handedOff_inv : SlotInv hoBoard0 hoPredHandedOff :=
  ⟨by decide, by decide, by decide, by decide, (fun h => by cases h), (fun h => by cases h),
    by decide, fun _ => ⟨rfl, rfl⟩, (fun h => by cases h), (fun h => by cases h),
    fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private def hoControl0 (cfg : UnifiedConfig) : ControlPlaneState :=
  let c := servingControlPlane (hoConfig cfg).control 0 (fun _ => 0)
  { c with
    orderSeq := fun id => if id = 3 then 1 else 0
    otherOrders := fun id => if id = 3 then hoOrdPending else initJoint }

private def hoProd0 (cfg : UnifiedConfig) : ProdState where
  boardFiles := { reviewPub := ReviewPublicationProgress.initialPub fun _ => ⟨1, hoPred0.claim, 1, 1⟩
                  reviewPlan := none, reviewFlow := WorkflowProgress.initial [.deliver], reviews := []
                  ledger := ⟨some "active", 0, fun _ => none, fun _ => none, []⟩
                  anchor := ⟨1, 1, true, 1, false, none⟩, issueSys := none }
  controlFiles := { board := hoBoard0, claimExpiresAt := fun _ => 100
                    target := TargetRewriteProgress.initialWorld 10 1 0, control := hoControl0 cfg
                    targetExpiresAt := 100, projectName := "kander", projectOpen := true }
  taskIndex := ⟨authoritativeTaskRows (fun _ => 100) hoBoard0, 0⟩
  localJournals := { startOrder := initJoint, workerReq := WorkerRequestProgress.initJoint
                     eventLogCursor := 0, eventRetentionFloor := 0, eventEpoch := 1, eventAt := fun _ => .postProjects }
  env := ⟨0, true, 90⟩

private theorem hoOrdPending_inv : JointInv (fun _ => 2) hoOrdPending :=
  step_joint_inv (auth := ⟨True⟩) (init_joint_inv _)
    (.createOrder (by decide) ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩)

private theorem hoProd0_wf (cfg : UnifiedConfig) : ProdWellFormed (hoConfig cfg) (hoProd0 cfg) := by
  refine ⟨?_, ?_, rfl, Nat.le_refl 0⟩
  · refine ⟨hoBoard0_inv, initialPub_inv _, TargetRewriteProgress.initialWorld_inv _ _ _ _ _, .nil _,
      ?_, init_joint_inv _, FiniteRequests.empty (fun _ => rfl), fun _ => .nil _,
      WorkerRequestProgress.init_joint_inv _ _ _ _,
      { servingControlPlane_inv (hoConfig cfg).control 0 (fun _ => 0) with },
      by intro _ h; cases h⟩
    intro key
    dsimp only [project, hoProd0, hoControl0, hoConfig]
    split
    · exact hoOrdPending_inv
    · exact init_joint_inv _
  · intro id active
    dsimp only [project, hoProd0, hoControl0, taskOrder, servingControlPlane, initialControlPlane] at active
    by_cases h1 : id = 1
    · rw [ite_eq_left h1] at active; cases active.1
    · rw [ite_eq_right h1] at active
      by_cases h3 : id = 3
      · rw [ite_eq_left h3] at active; cases active.1
      · rw [ite_eq_right h3] at active; cases active.1

private structure HoEnvInv (p : ProdState) : Prop where
  now0 : p.env.now = 0
  ttl90 : p.env.leaseTTL = 90
  expPos : ∀ m ∈ p.controlFiles.board.members, m.claim.held = true → 0 < p.controlFiles.claimExpiresAt m.taskID

private theorem ho_find_unique_3 {a b c : MemberSlot}
    (h1 : a.taskID = 1) (h2 : b.taskID = 2) (h3 : c.taskID = 3) :
    ∀ m ∈ [a, b, c], [a, b, c].find? (·.taskID == m.taskID) = some m := by
  intro m hm
  simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl <;> simp [h1, h2, h3]

private theorem ho_exp_step {oldExp : Nat → Nat} {oldM newM : List MemberSlot}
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
        have hIdEq : prev.taskID = m.taskID := beq_iff_eq.mp hFind
        rw [← hIdEq]
        exact hOld prev hMem hph

private theorem ho_lift {cfg : UnifiedConfig} {p : ProdState} {u : UnifiedState} (u' : UnifiedState)
    (entry : ProdWriteEntry) (hProj : project p = u) (hEnv : HoEnvInv p)
    (neRenew : entry ≠ .postTaskRenew)
    (neAns : entry ≠ .postTaskRequestAnswer ∧ entry ≠ .loopWorkerServe)
    (neReopen : entry ≠ .loopStartupOpenReopen)
    (hTgt : u'.target.srv = u.target.srv)
    (hUnique : ∀ m ∈ u'.board.members, u'.board.members.find? (·.taskID == m.taskID) = some m)
    (hStep : UnifiedStep cfg u u')
    (hAllows : entryAllows entry u u') :
    ∃ q, ProdStep cfg p q ∧ project q = u' ∧ HoEnvInv q := by
  have hLease : LeaseWriteReady p u' := by
    refine ⟨fun m hm hHeld _ _ => ?_,
      fun _ _ ne => (ne ((congrArg (fun x => x.target.srv) hProj).trans hTgt.symm)).elim⟩
    rw [hEnv.now0]
    exact hEnv.expPos m hm hHeld
  have hStep' : UnifiedStep cfg (project p) u' := hProj.symm ▸ hStep
  have hAllows' : entryAllows entry (project p) u' := hProj.symm ▸ hAllows
  have hp : ProdStep cfg p (applyUnifiedToProd p none u' entry) :=
    .execUnified entry none (request := none) hStep' hAllows'
      ⟨fun h => (neRenew h).elim, fun _ h => by cases h⟩ hLease (AnswerGate.other neAns)
  refine ⟨applyUnifiedToProd p none u' entry, hp, rfl, ⟨hEnv.now0, hEnv.ttl90, ?_⟩⟩
  have hNotServe : (entry == .loopWorkerServe) = false := beq_false_of_ne neAns.2
  have hNoRefresh : leaseRefresh p u' entry = false := by
    cases entry <;> first | rfl | exact (neReopen rfl).elim
  intro m hm hHeld
  dsimp only [applyUnifiedToProd] at hm ⊢
  rw [hNotServe, hNoRefresh, hEnv.now0, hEnv.ttl90]
  simp only [Bool.false_eq_true, ↓reduceIte]
  exact ho_exp_step hEnv.expPos hUnique m hm hHeld

private theorem ho_wg_take :
    step StartOrderWorkerProgress.WG (fun _ => 2) (WorkerGuards.enc wgZero)
      ⟨"hostTakeOrder", [boolV true, enumV 0]⟩ =
      some (WorkerGuards.enc ⟨1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0⟩) := by decide
private theorem ho_wg_queue :
    step StartOrderWorkerProgress.WG (fun _ => 2)
      (WorkerGuards.enc ⟨1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0⟩)
      ⟨"hostQueueOrder", [boolV true, boolV false, boolV false, boolV false, boolV false]⟩ =
      some (WorkerGuards.enc ⟨1, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0⟩) := by decide
private theorem ho_wg_precheck :
    step StartOrderWorkerProgress.WG (fun _ => 2) (WorkerGuards.enc wgZero)
      ⟨"hostRunPrecheck", [boolV true, boolV true]⟩ = some (WorkerGuards.enc wgZero) := by decide
private theorem ho_step_create (auth : UserAuthorization) : JointStep (fun _ => 2) auth initJoint hoOrdPending :=
  .createOrder (by decide) ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
private theorem ho_step_accept (auth : UserAuthorization) : JointStep (fun _ => 2) auth hoOrdPending hoOrdAccepted :=
  .workerAcceptAndQueue ho_wg_take rfl (by decide) ho_wg_queue rfl rfl
private theorem ho_step_spawn (auth : UserAuthorization) : JointStep (fun _ => 2) auth hoOrdAccepted hoOrdSpawned :=
  .workerSpawnChild true rfl rfl ho_wg_precheck rfl
private theorem ho_step_freeze (auth : UserAuthorization) : JointStep (fun _ => 2) auth hoOrdSpawned hoOrdFrozen :=
  .childFreezeClaimRequest rfl rfl (by decide) rfl
private theorem ho_step_bind (auth : UserAuthorization) : JointStep (fun _ => 2) auth hoOrdFrozen hoOrdBound :=
  .childClaimBindOnServer rfl rfl rfl rfl (by decide) (by decide)
private theorem ho_step_cancel (auth : UserAuthorization) : JointStep (fun _ => 2) auth hoOrdPending hoOrdCancelled :=
  .cancelOrder (by decide)
private theorem ho_step_retry_accept (auth : UserAuthorization) : JointStep (fun _ => 2) auth hoOrdRetry hoOrdRetryAccepted :=
  .workerAcceptAndQueue ho_wg_take rfl (by decide) ho_wg_queue rfl rfl
private theorem ho_step_retry_spawn (auth : UserAuthorization) : JointStep (fun _ => 2) auth hoOrdRetryAccepted hoOrdRetrySpawned :=
  .workerSpawnChild true rfl rfl ho_wg_precheck rfl
private theorem ho_step_retry_freeze (auth : UserAuthorization) : JointStep (fun _ => 2) auth hoOrdRetrySpawned hoOrdRetryFrozen :=
  .childFreezeClaimRequest rfl rfl (by decide) rfl
private theorem ho_step_retry_bind (auth : UserAuthorization) : JointStep (fun _ => 2) auth hoOrdRetryFrozen hoOrdRetryBound :=
  .childClaimBindOnServer rfl rfl rfl rfl (by decide) (by decide)
private def hoPredRec : ExecutionRecord :=
  (startBoundLedger (fun _ => 8) 1 0 1 1 hoPred0 hoPredClaimed none).get (by decide)
private def hoSuccRec : ExecutionRecord :=
  (startBoundLedger (fun _ => 8) 1 1 2 1 hoSucc0 hoSuccClaimed none).get (by decide)
private theorem hoPredRec_spec :
    startBoundLedger (fun _ => 8) 1 0 1 1 hoPred0 hoPredClaimed none = some hoPredRec ∧
    hoPredRec.launchRevision = 2 ∧ revisionOf hoPredRec.ledger = 2 ∧ lookup "recRev" hoPredRec.ledger = some (natV 2) ∧
    hoPredRec.generation = 1 ∧ hoPredRec.boundOrder = true ∧ hoPredRec.released = none :=
  ⟨(Option.some_get _).symm, by decide, by decide, by decide, by decide, by decide, rfl⟩
private theorem hoSuccRec_spec :
    startBoundLedger (fun _ => 8) 1 1 2 1 hoSucc0 hoSuccClaimed none = some hoSuccRec ∧
    hoSuccRec.launchRevision = 2 ∧ revisionOf hoSuccRec.ledger = 2 ∧ lookup "recRev" hoSuccRec.ledger = some (natV 2) ∧
    hoSuccRec.generation = 1 ∧ hoSuccRec.boundOrder = true ∧ hoSuccRec.released = none :=
  ⟨(Option.some_get _).symm, by decide, by decide, by decide, by decide, by decide, rfl⟩
private def hoHC0 : HandoffContract.HC := HandoffContract.initHC
private def hoHC1 : HandoffContract.HC := { hoHC0 with predPhase := 2, frozen := true, predGen := 1, predHeld := true }
private def hoHC2 : HandoffContract.HC := { hoHC1 with authStatus := 1, authContractMatch := true }
private def hoHC3 : HandoffContract.HC := { hoHC2 with predPhase := 3, predHeld := false, handoffRecorded := true, handoffGen := 1, intentState := 1 }
private def hoHC4 : HandoffContract.HC :=
  { hoHC3 with stopWriteConfirmed := true, stopWriteFresh := true }
private def hoHC5 : HandoffContract.HC :=
  { hoHC4 with intentState := 2 }
private def hoHC6 : HandoffContract.HC :=
  { hoHC5 with succPhase := 2, succGen := 1, succHeld := true, intentState := 3 }
private def hoHC2Drifted : HandoffContract.HC := { hoHC2 with authContractMatch := false }
private def hoHC3Drifted : HandoffContract.HC :=
  { hoHC2Drifted with predPhase := 3, predHeld := false, handoffRecorded := true, handoffGen := 1 }
private def hoHC4Drifted : HandoffContract.HC :=
  { hoHC3Drifted with stopWriteConfirmed := true, stopWriteFresh := true }

private theorem ho_hc_claimHead :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hoHC0)
      ⟨"claimHead", [boolV true, boolV true, boolV true]⟩ = some (HandoffContract.enc hoHC1) := by decide
private theorem ho_hc_grantAuth :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hoHC1)
      ⟨"grantAuth", [boolV false, boolV true, boolV true, boolV true]⟩ = some (HandoffContract.enc hoHC2) := by decide
private theorem ho_hc_contractDrift :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hoHC2)
      ⟨"contractDrift", []⟩ = some (HandoffContract.enc hoHC2Drifted) := by decide
private theorem ho_hc_commitHandoff :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hoHC2)
      ⟨"commitHandoff", [natV 1, boolV true, boolV true, boolV true]⟩ = some (HandoffContract.enc hoHC3) := by decide
private theorem ho_hc_commitHandoff_drifted :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hoHC2Drifted)
      ⟨"commitHandoff", [natV 1, boolV true, boolV true, boolV true]⟩ = some (HandoffContract.enc hoHC3Drifted) := by decide
private theorem ho_hc_replay :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hoHC3)
      ⟨"replayHandoff", [natV 1, boolV true]⟩ = some (HandoffContract.enc hoHC3) := by decide
private theorem ho_hc_stopWrite :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hoHC3)
      ⟨"confirmStopWrite", [boolV true, boolV true]⟩ = some (HandoffContract.enc hoHC4) := by decide
private theorem ho_hc_stopWrite_drifted :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hoHC3Drifted)
      ⟨"confirmStopWrite", [boolV true, boolV true]⟩ = some (HandoffContract.enc hoHC4Drifted) := by decide
private theorem ho_hc_order_drifted_ne (p : Params) (sh auto : Bool) (s : State)
    (h : step HandoffContract.M p (HandoffContract.enc hoHC4Drifted)
      ⟨"orderSuccessor", [boolV sh, boolV auto]⟩ = some s) :
    lookup "intentState" s ≠ some (enumV 2) := by
  cases sh <;> cases auto
  · cases h
  · cases h
  · have hEq : step HandoffContract.M p (HandoffContract.enc hoHC4Drifted)
        ⟨"orderSuccessor", [boolV true, boolV false]⟩ = some (HandoffContract.enc hoHC4Drifted) := rfl
    rw [hEq] at h; rw [← Option.some.inj h]; decide
  · cases h
private theorem ho_hc_orderSucc :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hoHC4)
      ⟨"orderSuccessor", [boolV true, boolV true]⟩ = some (HandoffContract.enc hoHC5) := by decide
private theorem ho_hc_releaseOrder :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hoHC5)
      ⟨"releaseOrder", []⟩ = some (HandoffContract.enc hoHC4) := by decide
private theorem ho_hc_claimSucc :
    step HandoffContract.M (fun _ => 2) (HandoffContract.enc hoHC5)
      ⟨"claimSuccessor", [boolV true, boolV true]⟩ = some (HandoffContract.enc hoHC6) := by decide
private theorem ho_sc_claim :
    step ServerClaim.M (fun _ => 4) (ServerClaim.enc hoPred0.claim) ⟨"claim", [boolV true]⟩ =
      some (ServerClaim.enc hoClaim1) := by decide
private theorem ho_sc_leave :
    step ServerClaim.M (fun _ => 4) (ServerClaim.enc hoClaim1)
      ⟨"leave", [natV 1, natV 1, boolV false]⟩ = some (ServerClaim.enc hoClaimRel1) := by decide
private theorem ho_so_create :
    step StartOrder.M (fun _ => 2) (StartOrder.enc ⟨0, 0⟩) ⟨"create", []⟩ =
      some (StartOrder.enc ⟨1, 0⟩) := by decide
private theorem ho_so_accept :
    step StartOrder.M (fun _ => 2) (StartOrder.enc ⟨1, 0⟩) ⟨"accept", [boolV true]⟩ =
      some (StartOrder.enc ⟨2, 0⟩) := by decide
private theorem ho_so_claim :
    step StartOrder.M (fun _ => 2) (StartOrder.enc ⟨2, 0⟩)
      ⟨"claim", [boolV true, boolV true, natV 1]⟩ = some (StartOrder.enc ⟨2, 1⟩) := by decide
private theorem ho_so_supersede :
    step StartOrder.M (fun _ => 2) (StartOrder.enc ⟨2, 1⟩)
      ⟨"supersede", [natV 1]⟩ = some (StartOrder.enc ⟨4, 1⟩) := by decide
private theorem ho_so_no_supersede0 :
    step StartOrder.M (fun _ => 2) (StartOrder.enc ⟨0, 0⟩)
      ⟨"supersede", [natV 1]⟩ = none := by decide
private theorem ho_sc_leave2 :
    step ServerClaim.M (fun _ => 2) (ServerClaim.enc hoClaim1)
      ⟨"leave", [natV 1, natV 1, boolV false]⟩ = some (ServerClaim.enc hoClaimRel1) := by decide
private theorem ho_so_cancel :
    step StartOrder.M (fun _ => 2) (StartOrder.enc ⟨1, 0⟩) ⟨"cancel", []⟩ =
      some (StartOrder.enc ⟨5, 0⟩) := by decide

private theorem ho_putOrder_focus (c : ControlPlaneState) (hFocus : c.orderTask = 1) (s : StartOrderWorkerProgress.JointState) :
    putOrder c 1 s = c := by cases c; dsimp only at hFocus; subst hFocus; simp [putOrder]
private theorem ho_putFocus_focus (c : ControlPlaneState) (hFocus : c.orderTask = 1) (f s : StartOrderWorkerProgress.JointState) :
    putFocus c f 1 s = s := by unfold putFocus; rw [ite_eq_left hFocus.symm]
private theorem ho_hc_release_any_ne (p : Params) (s : State)
    (h : step HandoffContract.M p (HandoffContract.enc hoHC5) ⟨"releaseOrder", []⟩ = some s) :
    s ≠ HandoffContract.enc hoHC5 := by
  have hEq : step HandoffContract.M p (HandoffContract.enc hoHC5) ⟨"releaseOrder", []⟩ =
      some (HandoffContract.enc hoHC4) := rfl
  rw [hEq] at h; rw [← Option.some.inj h]; decide

private theorem ho_step_focus_noop {cfg : UnifiedConfig} {u : UnifiedState} {so' : StartOrderWorkerProgress.JointState}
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

private theorem ho_step_linked_noop {cfg : UnifiedConfig} {u : UnifiedState} {id : Nat}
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

private theorem ho_has_edge_12 {mt : BoardState} {a : MemberSlot}
    (hMem : mt.members = [a, hoSucc0, hoOther0]) (hId : a.taskID = 1) (hTo : a.handoffTo = some 2) :
    mt.hasHandoffEdge 1 2 :=
  ⟨by decide, ⟨a, by rw [hMem]; simp, hId, hTo⟩, ⟨hoSucc0, by rw [hMem]; simp, rfl⟩⟩

private theorem ho_not_succ_1 {mt : BoardState} {a : MemberSlot}
    (hMem : mt.members = [a, hoSucc0, hoOther0]) (hTo : a.handoffTo = some 2) :
    ¬ mt.isHandoffSucc 1 := by
  rintro ⟨p, _, ⟨m, hm, _, hmTo⟩, _⟩
  rw [hMem] at hm
  simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl
  · rw [hTo] at hmTo; cases hmTo
  · cases hmTo
  · cases hmTo

private theorem ho_ordered_blocks_generic_end {u : UnifiedState}
    (hEdge : u.board.hasHandoffEdge 1 2)
    (hActive : u.control.handoffActiveEdge = some (1, 2))
    (hHandoff : u.control.handoff = HandoffContract.enc hoHC5)
    {v : UnifiedState}
    (hSameH : v.control.handoff = u.control.handoff)
    (hChanged : taskOrder v.control v.startOrder 2 ≠ taskOrder u.control u.startOrder 2) :
    ¬ entryAllows .postStartOrderCancel u v ∧
    ¬ entryAllows .postStartOrderFail u v ∧
    ¬ entryAllows .loopStartOrderSweeper u v := by
  have hOrd : HandoffOrdered u.board u.control 2 := ⟨1, hEdge, hActive, by rw [hHandoff]; decide⟩
  have hNoBypass := route_postStartOrderCancel_fail_sweep_no_bypass hOrd hChanged
  have noRel : ∀ k, OnlyHandoffOrderRelease k u v → False := by
    rintro k ⟨cfg', x, _, rfl⟩
    have hc := x.contract
    rw [hHandoff] at hc
    exact ho_hc_release_any_ne cfg'.control.handoff x.handoff hc (hSameH.trans hHandoff)
  exact ⟨fun h => noRel .cancel (hNoBypass.1 h),
    fun h => noRel .fail (hNoBypass.2.1 h),
    fun h => noRel .sweep (hNoBypass.2.2 h)⟩

theorem witness_first_handoff_supersede_replay_and_successor_claim (cfg : UnifiedConfig) :
    let c := hoConfig cfg
    let p0 := hoProd0 cfg
    ∃ pPreHandoff pHandoff pReplay pOrdered pCancelled pReordered pSuccReady pSuccClaimed,
      ProdWellFormed c p0 ∧
      WorkflowProgress.Path (ProdStep c) p0 pPreHandoff ∧
      ProdStep c pPreHandoff pHandoff ∧
      ProdStep c pHandoff pReplay ∧
      WorkflowProgress.Path (ProdStep c) pReplay pOrdered ∧
      ProdStep c pOrdered pCancelled ∧
      ProdStep c pCancelled pReordered ∧
      WorkflowProgress.Path (ProdStep c) pReordered pSuccReady ∧
      ProdStep c pSuccReady pSuccClaimed ∧
      entryAllows .postTaskHandoff (project pPreHandoff) (project pHandoff) ∧
      entryAllows .postTaskHandoff (project pHandoff) (project pReplay) ∧
      entryAllows .postStartOrderCancel (project pOrdered) (project pCancelled) ∧
      entryAllows .postStartOrders (project pCancelled) (project pReordered) ∧
      entryAllows .postTaskClaim (project pSuccReady) (project pSuccClaimed) ∧
      (project pPreHandoff).board.members = [hoPredClaimed, hoSucc0, hoOther0] ∧
      (taskOrder (project pPreHandoff).control (project pPreHandoff).startOrder 1).ord = ⟨2, 1⟩ ∧
      (project pHandoff).board.members = [hoPredHandedOff, hoSucc0, hoOther0] ∧
      (taskOrder (project pHandoff).control (project pHandoff).startOrder 1).ord = ⟨4, 1⟩ ∧
      (taskOrder (project pHandoff).control (project pHandoff).startOrder 2).ord = ⟨0, 0⟩ ∧
      (taskOrder (project pHandoff).control (project pHandoff).startOrder 3).ord = ⟨1, 0⟩ ∧
      project pReplay = project pHandoff ∧
      (taskOrder (project pOrdered).control (project pOrdered).startOrder 2).ord = ⟨1, 0⟩ ∧
      (project pOrdered).control.orderSeq 2 = 1 ∧
      (¬ UnifiedStep c (project pOrdered) { project pOrdered with control := putOrder (project pOrdered).control 2 hoOrdCancelled }) ∧
      (∀ v, v.control.handoff = (project pOrdered).control.handoff →
        taskOrder v.control v.startOrder 2 ≠ taskOrder (project pOrdered).control (project pOrdered).startOrder 2 →
        ¬ entryAllows .postStartOrderCancel (project pOrdered) v ∧
        ¬ entryAllows .postStartOrderFail (project pOrdered) v ∧
        ¬ entryAllows .loopStartOrderSweeper (project pOrdered) v) ∧
      (taskOrder (project pCancelled).control (project pCancelled).startOrder 2).ord = ⟨5, 0⟩ ∧
      (taskOrder (project pReordered).control (project pReordered).startOrder 2).ord = ⟨1, 0⟩ ∧
      (project pReordered).control.orderSeq 2 = 2 ∧
      (∀ x : HandoffClaimOrder c (project pSuccReady), x.taskID = 2 → x.requestOrderID = 1 → False) ∧
      (project pSuccClaimed).board.members = [hoPredHandedOff, hoSuccClaimed, hoOther0] ∧
      (taskOrder (project pSuccClaimed).control (project pSuccClaimed).startOrder 1).ord = ⟨4, 1⟩ ∧
      (taskOrder (project pSuccClaimed).control (project pSuccClaimed).startOrder 2).ord = ⟨2, 1⟩ ∧
      (taskOrder (project pSuccClaimed).control (project pSuccClaimed).startOrder 3).ord = ⟨1, 0⟩ ∧
      ProdWellFormed c pSuccClaimed := by
  intro c p0
  obtain ⟨hrPred, hrPredLaunch, hrPredRev, hrPredRec, hrPredGen, hrPredBound, hrPredRel⟩ := hoPredRec_spec
  obtain ⟨hrSucc, hrSuccLaunch, hrSuccRev, hrSuccRec, hrSuccGen, hrSuccBound, hrSuccRel⟩ := hoSuccRec_spec
  have hWf0 : ProdWellFormed c p0 := hoProd0_wf cfg
  have hEnv0 : HoEnvInv p0 := ⟨rfl, rfl, fun _ _ _ => by simp [p0, hoProd0]⟩
  have hReady0 : WritesReady (project p0).control :=
    ⟨servingControlPlane_ready c.control 0 (fun _ => 0),
     servingControlPlane_policyBindingReady c.control 0 (fun _ => 0)⟩
  let u0 := project p0
  have hU0 : project p0 = u0 := rfl

  let u1 : UnifiedState := { u0 with control := bumpOrderSeq u0.control 1, startOrder := hoOrdPending }
  have hStep1 : UnifiedStep c u0 u1 := by
    have hBump : maybeBumpOrderSeq u0.control u0.control.orderTask u0.startOrder hoOrdPending =
        bumpOrderSeq u0.control 1 := by
      unfold maybeBumpOrderSeq
      exact ite_eq_left ⟨rfl, rfl⟩
    have hs := UnifiedStep.stepStartOrder (cfg := c) (u := u0) (so' := hoOrdPending)
      (ho_step_create c.startOrderAuth)
      (.current ⟨hoPred0, by simp [u0, project, p0, hoProd0, hoBoard0], rfl, rfl, rfl⟩)
      (.inl ⟨rfl, rfl, rfl, rfl⟩)
      (fun _ _ => ho_not_succ_1 rfl rfl)
      (fun hTerm => by rcases hTerm.1 with h | h <;> cases h)
      hReady0
    rwa [hBump] at hs
  have hAllow1 : entryAllows .postStartOrders u0 u1 :=
    .inl ⟨1, hoOrdPending, ho_not_succ_1 rfl rfl,
      ⟨rfl, ⟨fun _ => 2, ho_so_create⟩⟩,
      by rw [ho_putOrder_focus u0.control rfl, ho_putFocus_focus u0.control rfl]⟩
  obtain ⟨p1, hp1, hP1, hEnv1⟩ :=
    ho_lift u1 .postStartOrders hU0 hEnv0 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) hStep1 hAllow1

  let u2 : UnifiedState := { u1 with startOrder := hoOrdAccepted }
  obtain ⟨p2, hp2, hP2, hEnv2⟩ :=
    ho_lift u2 .postStartOrderAccept hP1 hEnv1 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl)
      (ho_step_focus_noop (cfg := c) (ho_step_accept c.startOrderAuth)
        (.current ⟨hoPred0, by simp [u1, u0, project, p0, hoProd0, hoBoard0], rfl, rfl, rfl⟩)
        (.inl ⟨rfl, rfl, rfl, rfl⟩) (fun h0 => by cases h0)
        (fun hTerm => by rcases hTerm.2.2 with h | h | h <;> cases h) hReady0)
      ⟨1, hoOrdAccepted, ⟨rfl, ⟨fun _ => 2, ho_so_accept⟩⟩,
        by rw [ho_putOrder_focus u1.control rfl, ho_putFocus_focus u1.control rfl]⟩

  let u3 : UnifiedState := { u2 with startOrder := hoOrdSpawned }
  obtain ⟨p3, hp3, hP3, hEnv3⟩ :=
    ho_lift u3 .loopWorkerHostAgent hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl)
      (ho_step_focus_noop (cfg := c) (ho_step_spawn c.startOrderAuth)
        (.current ⟨hoPred0, by simp [u2, u1, u0, project, p0, hoProd0, hoBoard0], rfl, rfl, rfl⟩)
        (.inr ⟨rfl, rfl, rfl⟩) (fun h0 => by cases h0)
        (fun hTerm => by rcases hTerm.2.2 with h | h | h <;> cases h) hReady0)
      (.inl ⟨1, hoOrdSpawned, .inl rfl, by rw [ho_putOrder_focus u2.control rfl, ho_putFocus_focus u2.control rfl]⟩)

  let u4 : UnifiedState := { u3 with startOrder := hoOrdFrozen }
  obtain ⟨p4, hp4, hP4, hEnv4⟩ :=
    ho_lift u4 .loopWorkerHostAgent hP3 hEnv3 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl)
      (ho_step_focus_noop (cfg := c) (ho_step_freeze c.startOrderAuth)
        (.current ⟨hoPred0, by simp [u3, u2, u1, u0, project, p0, hoProd0, hoBoard0], rfl, rfl, rfl⟩)
        (.inr ⟨rfl, rfl, rfl⟩) (fun h0 => by cases h0)
        (fun hTerm => by rcases hTerm.2.2 with h | h | h <;> cases h) hReady0)
      (.inl ⟨1, hoOrdFrozen, .inl rfl, by rw [ho_putOrder_focus u3.control rfl, ho_putFocus_focus u3.control rfl]⟩)

  let xHead : HandoffClaimOrder c u4 := {
    pred := 1, succ := 2, edge := ho_has_edge_12 rfl rfl rfl, role := .head true true true
    headOnly := fun _ => ho_not_succ_1 rfl rfl, headEdge := fun _ => .inl rfl
    succEdge := (fun ⟨_, _, h⟩ => by cases h), succAuth := (fun _ h => by cases h)
    index := 0, before := hoPred0, after := hoPredClaimed, taskID := 1, orderTask := 1, requestOrderID := 1
    nextOrder := hoOrdBound, record := hoPredRec, handoff := HandoffContract.enc hoHC1
    slot := rfl, identity := rfl, key := rfl, roleMatch := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    orderIDPos := by decide, orderIDMatch := rfl, goal := rfl, unmodified := rfl, revision := rfl
    valid := hoSlot_claimed_inv hoPredClaimed (.inl rfl), card := by decide, lease := ho_sc_claim
    orderClaim := ho_so_claim, order := ho_step_bind c.startOrderAuth
    effect := .bind rfl rfl rfl ⟨rfl, rfl, rfl, rfl, rfl⟩ rfl ⟨rfl, by decide⟩ rfl 1
      hrPred hrPredLaunch hrPredRev hrPredRec hrPredGen hrPredBound hrPredRel
    contract := ho_hc_claimHead }
  let u5 := xHead.apply
  obtain ⟨p5, hp5, hP5, hEnv5⟩ :=
    ho_lift u5 .postTaskClaim hP4 hEnv4 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) (.handoffClaimOrder xHead hReady0 rfl) (.inr (.inr (.inr (.inr ⟨c, xHead, rfl⟩))))

  let u6 : UnifiedState := { u5 with control := { u5.control with handoff := HandoffContract.enc hoHC2, handoffAuthTargets := [2] } }
  have hStep6 : UnifiedStep c u5 u6 :=
    .stepControl (.handoffGrantAuth (targets := [2]) hReady0.1 hReady0.2 (by decide) ⟨1, 2, rfl, by decide⟩ rfl ho_hc_grantAuth)
  obtain ⟨p6, hp6, hP6, hEnv6⟩ :=
    ho_lift u6 .postStartAuthorizations hP5 hEnv5 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) hStep6
      ⟨[2], by decide, .inl ⟨1, 2, rfl, by decide, c.control.handoff, _, _, ho_hc_grantAuth, rfl, rfl⟩⟩

  let wHandoff : TaskWrite c u6 := {
    kind := .handoff, index := 0, m := hoPredClaimed, n := hoPredHandedOff
    event := ⟨"leave", [natV 1, natV 1, boolV false]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hoHC3
    selected := rfl, active := .inr (.inl rfl), id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl, rfl⟩, lease := ho_sc_leave, card := .inr (by decide)
    contract := .first (ho_has_edge_12 rfl rfl rfl) rfl rfl rfl true true true ho_hc_commitHandoff
    valid := { hoSlot_handedOff_inv with } }
  let xCommit : HandoffCommit c u6 := {
    pred := 1, succ := 2, edge := ho_has_edge_12 rfl rfl rfl, activeEdge := rfl, write := wHandoff
    authTargetMatch := ⟨fun _ => List.mem_cons_self, fun _ => (by decide : lookup "authStatus" (HandoffContract.enc hoHC3) = some (enumV 1))⟩
    isPred := rfl, isHandoff := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    succTodo := ⟨hoSucc0, by change hoSucc0 ∈ [hoPredClaimed, hoSucc0, hoOther0]; simp, rfl, rfl⟩
    nextOrder := hoOrdSuperseded
    orderEffect := .supersede ⟨rfl, by show (1 : Nat) ≠ 0; decide⟩ rfl rfl ho_sc_leave2 ho_so_supersede }
  let u7 := xCommit.apply
  have hAllow7 : entryAllows .postTaskHandoff u6 u7 := .inl ⟨c, xCommit, rfl⟩
  obtain ⟨p7, hp7, hP7, hEnv7⟩ :=
    ho_lift u7 .postTaskHandoff hP6 hEnv6 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) (.handoffCommit xCommit hReady0 rfl) hAllow7

  let xReplay : HandoffReplayTxn c u7 := {
    pred := 1, succ := 2, edge := ho_has_edge_12 rfl rfl rfl, activeEdge := rfl
    index := 0, m := hoPredHandedOff, selected := rfl, isPred := rfl, handedOff := rfl, released := rfl
    gen := 1, sameGen := rfl, samePayload := true, handoff := HandoffContract.enc hoHC3, contract := ho_hc_replay }
  let u8 := xReplay.apply
  have hAllow8 : entryAllows .postTaskHandoff u7 u8 := .inr ⟨c, xReplay, rfl⟩
  obtain ⟨p8, hp8, hP8, hEnv8⟩ :=
    ho_lift u8 .postTaskHandoff hP7 hEnv7 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) (.handoffReplay xReplay hReady0) hAllow8

  let u9 : UnifiedState := { u8 with control := { u8.control with handoff := HandoffContract.enc hoHC4 } }
  have hStep9 : UnifiedStep c u8 u9 :=
    .stepControl (.handoffStandalone hReady0.1 hReady0.2 (.inl rfl) ho_hc_stopWrite)
  obtain ⟨p9, hp9, hP9, hEnv9⟩ :=
    ho_lift u9 .postTaskHandoffStopWrite hP8 hEnv8 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) hStep9 ⟨c.control.handoff, _, _, ho_hc_stopWrite, rfl, rfl⟩

  let xOrderSucc : HandoffOrderCreate c u9 := {
    pred := 1, succ := 2, edge := ho_has_edge_12 rfl rfl rfl, activeEdge := rfl
    predHandedOff := ⟨hoPredHandedOff, by change hoPredHandedOff ∈ [hoPredHandedOff, hoSucc0, hoOther0]; simp, rfl, rfl⟩
    taskID := 2, isSucc := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    target := ⟨hoSucc0, by change hoSucc0 ∈ [hoPredHandedOff, hoSucc0, hoOther0]; simp, rfl, rfl, rfl, rfl⟩
    sameHost := true, auto := true, autoAuth := fun _ => List.mem_cons_self
    handoff := HandoffContract.enc hoHC5, contract := ho_hc_orderSucc
    nextOrder := hoOrdPending, order := .fresh (ho_step_create c.startOrderAuth) ho_so_create rfl, unbound := rfl }
  let u10 := xOrderSucc.apply
  obtain ⟨p10, hp10, hP10, hEnv10⟩ :=
    ho_lift u10 .postStartOrders hP9 hEnv9 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) (.handoffOrderCreate xOrderSucc hReady0) (.inr (.inr ⟨c, xOrderSucc, rfl⟩))

  have path010 : WorkflowProgress.Path (ProdStep c) p0 p10 :=
    .cons hp1 (.cons hp2 (.cons hp3 (.cons hp4 (.cons hp5 (.cons hp6 (.cons hp7 (.cons hp8 (.cons hp9 (.cons hp10 (.nil _))))))))))
  have hWf10 : ProdWellFormed c p10 := (prod_refines_unified_terminal_path path010 hWf0).1
  have hNoBypassStep10 : ¬ UnifiedStep c (project p10)
      { project p10 with control := putOrder (project p10).control 2 hoOrdCancelled } := by
    have hInv10 : UnifiedInv c u10 := hP10 ▸ hWf10.unifiedInv
    rw [hP10]
    exact unifiedStep_handoff_ordered_blocks_generic_end (succ := 2) hInv10
      ⟨1, ho_has_edge_12 rfl rfl rfl, rfl, by change lookup "intentState" (HandoffContract.enc hoHC5) = some (enumV 2); decide⟩
      ⟨hoSucc0, by change hoSucc0 ∈ [hoPredHandedOff, hoSucc0, hoOther0]; simp, rfl, rfl⟩
      ⟨.inl rfl, rfl, .inr (.inl rfl)⟩ rfl rfl
  have hNoBypassRoute10 : ∀ v, v.control.handoff = (project p10).control.handoff →
      taskOrder v.control v.startOrder 2 ≠ taskOrder (project p10).control (project p10).startOrder 2 →
      ¬ entryAllows .postStartOrderCancel (project p10) v ∧
      ¬ entryAllows .postStartOrderFail (project p10) v ∧ ¬ entryAllows .loopStartOrderSweeper (project p10) v := by
    rw [hP10]; exact fun v hSame hChg => ho_ordered_blocks_generic_end (ho_has_edge_12 rfl rfl rfl) rfl rfl hSame hChg

  let xCancelSucc : HandoffOrderRelease c u10 := {
    pred := 1, succ := 2, edge := ho_has_edge_12 rfl rfl rfl, activeEdge := rfl, kind := .cancel, taskID := 2
    isSucc := rfl, unboundBefore := rfl, nextOrder := hoOrdCancelled, ordStep := ho_step_cancel c.startOrderAuth
    action := ⟨rfl, ho_so_cancel⟩, unboundAfter := rfl, handoff := HandoffContract.enc hoHC4, contract := ho_hc_releaseOrder }
  let u11 := xCancelSucc.apply
  have hAllow11 : entryAllows .postStartOrderCancel u10 u11 := .inr ⟨c, xCancelSucc, rfl, rfl⟩
  obtain ⟨p11, hp11, hP11, hEnv11⟩ :=
    ho_lift u11 .postStartOrderCancel hP10 hEnv10 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) (.handoffOrderRelease xCancelSucc hReady0) hAllow11

  let xReorderSucc : HandoffOrderCreate c u11 := {
    pred := 1, succ := 2, edge := ho_has_edge_12 rfl rfl rfl, activeEdge := rfl
    predHandedOff := ⟨hoPredHandedOff, by change hoPredHandedOff ∈ [hoPredHandedOff, hoSucc0, hoOther0]; simp, rfl, rfl⟩
    taskID := 2, isSucc := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    target := ⟨hoSucc0, by change hoSucc0 ∈ [hoPredHandedOff, hoSucc0, hoOther0]; simp, rfl, rfl, rfl, rfl⟩
    sameHost := true, auto := true, autoAuth := fun _ => List.mem_cons_self
    handoff := HandoffContract.enc hoHC5, contract := ho_hc_orderSucc, nextOrder := hoOrdRetry
    order := .retry ⟨.inr (.inl rfl),
      ⟨hoSucc0, by change hoSucc0 ∈ [hoPredHandedOff, hoSucc0, hoOther0]; simp, rfl, rfl, rfl, rfl, rfl⟩, ho_so_create⟩
    unbound := rfl }
  let u12 := xReorderSucc.apply
  have hAllow12 : entryAllows .postStartOrders u11 u12 := .inr (.inr ⟨c, xReorderSucc, rfl⟩)
  obtain ⟨p12, hp12, hP12, hEnv12⟩ :=
    ho_lift u12 .postStartOrders hP11 hEnv11 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) (.handoffOrderCreate xReorderSucc hReady0) hAllow12

  let u13 : UnifiedState := { u12 with control := putOrder u12.control 2 hoOrdRetryAccepted }
  obtain ⟨p13, hp13, hP13, hEnv13⟩ :=
    ho_lift u13 .postStartOrderAccept hP12 hEnv12 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl)
      (ho_step_linked_noop (cfg := c) (by show (2 : Nat) ≠ 1; decide) (ho_step_retry_accept c.startOrderAuth)
        (.current ⟨hoSucc0, by change hoSucc0 ∈ [hoPredHandedOff, hoSucc0, hoOther0]; simp, rfl, rfl, rfl⟩)
        (.inl ⟨rfl, rfl, rfl, rfl⟩) (fun h0 => by cases h0) (fun hTerm => by rcases hTerm.2.2 with h | h | h <;> cases h) hReady0)
      ⟨2, hoOrdRetryAccepted, ⟨rfl, ⟨fun _ => 2, ho_so_accept⟩⟩, rfl⟩

  let u14 : UnifiedState := { u13 with control := putOrder u13.control 2 hoOrdRetrySpawned }
  obtain ⟨p14, hp14, hP14, hEnv14⟩ :=
    ho_lift u14 .loopWorkerHostAgent hP13 hEnv13 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl)
      (ho_step_linked_noop (cfg := c) (by show (2 : Nat) ≠ 1; decide) (ho_step_retry_spawn c.startOrderAuth)
        (.current ⟨hoSucc0, by change hoSucc0 ∈ [hoPredHandedOff, hoSucc0, hoOther0]; simp, rfl, rfl, rfl⟩)
        (.inr ⟨rfl, rfl, rfl⟩) (fun h0 => by cases h0) (fun hTerm => by rcases hTerm.2.2 with h | h | h <;> cases h) hReady0)
      (.inl ⟨2, hoOrdRetrySpawned, .inl rfl, rfl⟩)

  let u15 : UnifiedState := { u14 with control := putOrder u14.control 2 hoOrdRetryFrozen }
  obtain ⟨p15, hp15, hP15, hEnv15⟩ :=
    ho_lift u15 .loopWorkerHostAgent hP14 hEnv14 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl)
      (ho_step_linked_noop (cfg := c) (by show (2 : Nat) ≠ 1; decide) (ho_step_retry_freeze c.startOrderAuth)
        (.current ⟨hoSucc0, by change hoSucc0 ∈ [hoPredHandedOff, hoSucc0, hoOther0]; simp, rfl, rfl, rfl⟩)
        (.inr ⟨rfl, rfl, rfl⟩) (fun h0 => by cases h0) (fun hTerm => by rcases hTerm.2.2 with h | h | h <;> cases h) hReady0)
      (.inl ⟨2, hoOrdRetryFrozen, .inl rfl, rfl⟩)

  have hRejectOldOrderA : ∀ x : HandoffClaimOrder c (project p15), x.taskID = 2 → x.requestOrderID = 1 → False := by
    rw [hP15]; intro x hT2 hReq1
    have hMatch := x.orderIDMatch; rw [x.orderTask_eq, hT2, hReq1] at hMatch
    have hSeq : u15.control.orderSeq 2 = 2 := rfl; rw [hSeq] at hMatch; cases hMatch

  let xSucc : HandoffClaimOrder c u15 := {
    pred := 1, succ := 2, edge := ho_has_edge_12 rfl rfl rfl, role := .successor true true
    headOnly := (fun ⟨_, _, _, h⟩ => by cases h), headEdge := (fun ⟨_, _, _, h⟩ => by cases h)
    succEdge := fun _ => ⟨rfl, ⟨hoPredHandedOff, by change hoPredHandedOff ∈ [hoPredHandedOff, hoSucc0, hoOther0]; simp, rfl, rfl⟩⟩
    succAuth := fun _ _ => List.mem_cons_self
    index := 1, before := hoSucc0, after := hoSuccClaimed, taskID := 2, orderTask := 2, requestOrderID := 2
    nextOrder := hoOrdRetryBound, record := hoSuccRec, handoff := HandoffContract.enc hoHC6
    slot := rfl, identity := rfl, key := rfl, roleMatch := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    orderIDPos := by decide, orderIDMatch := rfl, goal := rfl, unmodified := rfl, revision := rfl
    valid := { hoSlot_claimed_inv hoSuccClaimed (.inr rfl) with }, card := by decide
    lease := ho_sc_claim, orderClaim := ho_so_claim, order := ho_step_retry_bind c.startOrderAuth
    effect := .bind rfl rfl rfl ⟨rfl, rfl, rfl, rfl, rfl⟩ rfl ⟨rfl, by decide⟩ rfl 1
      hrSucc hrSuccLaunch hrSuccRev hrSuccRec hrSuccGen hrSuccBound hrSuccRel
    contract := ho_hc_claimSucc }
  let u16 := xSucc.apply
  have hAllow16 : entryAllows .postTaskClaim u15 u16 := .inr (.inr (.inr (.inr ⟨c, xSucc, rfl⟩)))
  obtain ⟨p16, hp16, hP16, _⟩ :=
    ho_lift u16 .postTaskClaim hP15 hEnv15 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) (.handoffClaimOrder xSucc hReady0 rfl) hAllow16

  have path06 : WorkflowProgress.Path (ProdStep c) p0 p6 :=
    .cons hp1 (.cons hp2 (.cons hp3 (.cons hp4 (.cons hp5 (.cons hp6 (.nil _))))))
  have path810 : WorkflowProgress.Path (ProdStep c) p8 p10 := .cons hp9 (.cons hp10 (.nil _))
  have path1215 : WorkflowProgress.Path (ProdStep c) p12 p15 := .cons hp13 (.cons hp14 (.cons hp15 (.nil _)))
  have fullPath : WorkflowProgress.Path (ProdStep c) p0 p16 :=
    path06.append (.cons hp7 (.cons hp8 (path810.append (.cons hp11 (.cons hp12 (path1215.append (.cons hp16 (.nil _))))))))
  have hWf16 : ProdWellFormed c p16 := (prod_refines_unified_terminal_path fullPath hWf0).1
  refine ⟨p6, p7, p8, p10, p11, p12, p15, p16, hWf0, path06, hp7, hp8, path810, hp11, hp12, path1215, hp16,
    hP6.symm ▸ hP7.symm ▸ hAllow7, hP7.symm ▸ hP8.symm ▸ hAllow8,
    hP10.symm ▸ hP11.symm ▸ hAllow11, hP11.symm ▸ hP12.symm ▸ hAllow12,
    hP15.symm ▸ hP16.symm ▸ hAllow16,
    by rw [hP6]; rfl, by rw [hP6]; rfl,
    by rw [hP7]; rfl, by rw [hP7]; rfl, by rw [hP7]; rfl, by rw [hP7]; rfl,
    by rw [hP8, hP7]; rfl,
    by rw [hP10]; rfl, by rw [hP10]; rfl, hNoBypassStep10, hNoBypassRoute10,
    by rw [hP11]; rfl, by rw [hP12]; rfl, by rw [hP12]; rfl, hRejectOldOrderA,
    by rw [hP16]; rfl, by rw [hP16]; rfl, by rw [hP16]; rfl, by rw [hP16]; rfl, hWf16⟩

theorem witness_handoff_no_applicable_order_preserves_orders (cfg : UnifiedConfig) :
    let c := hoConfig cfg
    let p0 := hoProd0 cfg
    ∃ pPre pAfter pDrifted pDriftHandoff pDriftStopWrite,
      ProdWellFormed c p0 ∧
      WorkflowProgress.Path (ProdStep c) p0 pPre ∧
      ProdStep c pPre pAfter ∧ entryAllows .postTaskHandoff (project pPre) (project pAfter) ∧
      (project pAfter).board.members = [hoPredHandedOff, hoSucc0, hoOther0] ∧
      (taskOrder (project pAfter).control (project pAfter).startOrder 1).ord = ⟨0, 0⟩ ∧
      (taskOrder (project pAfter).control (project pAfter).startOrder 2).ord = ⟨0, 0⟩ ∧
      (taskOrder (project pAfter).control (project pAfter).startOrder 3).ord = ⟨1, 0⟩ ∧
      ProdWellFormed c pAfter ∧
      ProdStep c pPre pDrifted ∧ entryAllows .putTaskDocument (project pPre) (project pDrifted) ∧
      (∀ x : HandoffCommit c (project pDrifted), lookup "intentState" x.write.handoff = some (enumV 0)) ∧
      ProdStep c pDrifted pDriftHandoff ∧ entryAllows .postTaskHandoff (project pDrifted) (project pDriftHandoff) ∧
      lookup "intentState" (project pDriftHandoff).control.handoff = some (enumV 0) ∧
      ProdStep c pDriftHandoff pDriftStopWrite ∧
      entryAllows .postTaskHandoffStopWrite (project pDriftHandoff) (project pDriftStopWrite) ∧
      lookup "intentState" (project pDriftStopWrite).control.handoff = some (enumV 0) ∧
      (∀ x : HandoffOrderCreate c (project pDriftStopWrite), x.auto = true → False) ∧
      (∀ v, lookup "intentState" v.control.handoff = some (enumV 2) →
        ¬ entryAllows .postStartOrders (project pDriftStopWrite) v) ∧
      ProdWellFormed c pDriftStopWrite := by
  intro c p0
  have hWf0 : ProdWellFormed c p0 := hoProd0_wf cfg
  have hEnv0 : HoEnvInv p0 := ⟨rfl, rfl, fun _ _ _ => by simp [p0, hoProd0]⟩
  have hReady0 : WritesReady (project p0).control :=
    ⟨servingControlPlane_ready c.control 0 (fun _ => 0),
     servingControlPlane_policyBindingReady c.control 0 (fun _ => 0)⟩
  let u0 := project p0
  let wHead : TaskWrite c u0 := {
    kind := .claim, index := 0, m := hoPred0, n := hoPredClaimed
    event := ⟨"claim", [boolV true]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hoHC1
    selected := rfl, active := .inl rfl, id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl⟩, lease := ho_sc_claim, card := .inr (by decide)
    contract := .head (ho_has_edge_12 rfl rfl rfl) (ho_not_succ_1 rfl rfl) (.inl rfl) rfl rfl true true true ho_hc_claimHead
    valid := hoSlot_claimed_inv hoPredClaimed (.inl rfl) }
  let u1 := wHead.apply
  obtain ⟨p1, hp1, hP1, hEnv1⟩ :=
    ho_lift u1 .postTaskClaim rfl hEnv0 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl)
      (.taskWrite wHead (by show TaskMutation.claim ≠ .handoff; decide)
        (fun _ => ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩) hReady0 (fun h => by cases h.1) rfl)
      (.inl ⟨c, wHead, rfl, by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide, rfl⟩)

  let u2 : UnifiedState := { u1 with control := { u1.control with handoff := HandoffContract.enc hoHC2, handoffAuthTargets := [2] } }
  have hStep2 : UnifiedStep c u1 u2 :=
    .stepControl (.handoffGrantAuth (targets := [2]) hReady0.1 hReady0.2 (by decide) ⟨1, 2, rfl, by decide⟩ rfl ho_hc_grantAuth)
  obtain ⟨p2, hp2, hP2, hEnv2⟩ :=
    ho_lift u2 .postStartAuthorizations hP1 hEnv1 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) hStep2
      ⟨[2], by decide, .inl ⟨1, 2, rfl, by decide, c.control.handoff, _, _, ho_hc_grantAuth, rfl, rfl⟩⟩

  let wCommit : TaskWrite c u2 := {
    kind := .handoff, index := 0, m := hoPredClaimed, n := hoPredHandedOff
    event := ⟨"leave", [natV 1, natV 1, boolV false]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hoHC3
    selected := rfl, active := .inr (.inl rfl), id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl, rfl⟩, lease := ho_sc_leave, card := .inr (by decide)
    contract := .first (ho_has_edge_12 rfl rfl rfl) rfl rfl rfl true true true ho_hc_commitHandoff
    valid := { hoSlot_handedOff_inv with } }
  let xCommit : HandoffCommit c u2 := {
    pred := 1, succ := 2, edge := ho_has_edge_12 rfl rfl rfl, activeEdge := rfl, write := wCommit
    authTargetMatch := ⟨fun _ => List.mem_cons_self, fun _ => (by decide : lookup "authStatus" (HandoffContract.enc hoHC3) = some (enumV 1))⟩
    isPred := rfl, isHandoff := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    succTodo := ⟨hoSucc0, by change hoSucc0 ∈ [hoPredClaimed, hoSucc0, hoOther0]; simp, rfl, rfl⟩
    nextOrder := initJoint, orderEffect := .noneApplicable (fun h => by cases h.1) ho_so_no_supersede0 }
  let u3 := xCommit.apply
  have hAllow3 : entryAllows .postTaskHandoff u2 u3 := .inl ⟨c, xCommit, rfl⟩
  obtain ⟨p3, hp3, hP3, _⟩ :=
    ho_lift u3 .postTaskHandoff hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) (.handoffCommit xCommit hReady0 rfl) hAllow3

  let u2D : UnifiedState := { u2 with control := { u2.control with handoff := HandoffContract.enc hoHC2Drifted } }
  have hStep2D : UnifiedStep c u2 u2D :=
    .stepControl (.handoffStandalone hReady0.1 hReady0.2 (.inr (.inr (.inl rfl))) ho_hc_contractDrift)
  have hAllow2D : entryAllows .putTaskDocument u2 u2D :=
    .inr (.inr (.inr ⟨c.control.handoff, _, _, ho_hc_contractDrift, .inr (.inl rfl), rfl⟩))
  obtain ⟨p2D, hp2D, hP2D, hEnv2D⟩ :=
    ho_lift u2D .putTaskDocument hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) hStep2D hAllow2D

  have hDriftBounds2 : HandoffContract.Bounds c.control.handoff hoHC2Drifted :=
    (⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩ :
      HandoffContract.Bounds (fun _ => 2) hoHC2Drifted)
  have hDriftNoPending : ∀ x : HandoffCommit c (project p2D), lookup "intentState" x.write.handoff = some (enumV 0) := by
    rw [hP2D]; intro x
    exact (handoffCommit_drifted_no_pending x rfl hDriftBounds2 rfl rfl rfl).1

  let wCommitD : TaskWrite c u2D := {
    kind := .handoff, index := 0, m := hoPredClaimed, n := hoPredHandedOff
    event := ⟨"leave", [natV 1, natV 1, boolV false]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hoHC3Drifted
    selected := rfl, active := .inr (.inl rfl), id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl, rfl⟩, lease := ho_sc_leave, card := .inr (by decide)
    contract := .first (ho_has_edge_12 rfl rfl rfl) rfl rfl rfl true true true ho_hc_commitHandoff_drifted
    valid := { hoSlot_handedOff_inv with } }
  let xCommitD : HandoffCommit c u2D := {
    pred := 1, succ := 2, edge := ho_has_edge_12 rfl rfl rfl, activeEdge := rfl, write := wCommitD
    authTargetMatch := ⟨fun _ => List.mem_cons_self, fun _ => (by decide : lookup "authStatus" (HandoffContract.enc hoHC3Drifted) = some (enumV 1))⟩
    isPred := rfl, isHandoff := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    succTodo := ⟨hoSucc0, by change hoSucc0 ∈ [hoPredClaimed, hoSucc0, hoOther0]; simp, rfl, rfl⟩
    nextOrder := initJoint, orderEffect := .noneApplicable (fun h => by cases h.1) ho_so_no_supersede0 }
  let u3D := xCommitD.apply
  have hAllow3D : entryAllows .postTaskHandoff u2D u3D := .inl ⟨c, xCommitD, rfl⟩
  obtain ⟨p3D, hp3D, hP3D, hEnv3D⟩ :=
    ho_lift u3D .postTaskHandoff hP2D hEnv2D (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) (.handoffCommit xCommitD hReady0 rfl) hAllow3D

  let u4D : UnifiedState := { u3D with control := { u3D.control with handoff := HandoffContract.enc hoHC4Drifted } }
  have hStep4D : UnifiedStep c u3D u4D :=
    .stepControl (.handoffStandalone hReady0.1 hReady0.2 (.inl rfl) ho_hc_stopWrite_drifted)
  have hAllow4D : entryAllows .postTaskHandoffStopWrite u3D u4D :=
    ⟨c.control.handoff, _, _, ho_hc_stopWrite_drifted, rfl, rfl⟩
  obtain ⟨p4D, hp4D, hP4D, _⟩ :=
    ho_lift u4D .postTaskHandoffStopWrite hP3D hEnv3D (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) hStep4D hAllow4D

  have hDriftBounds4 : HandoffContract.Bounds c.control.handoff hoHC4Drifted :=
    (⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩ :
      HandoffContract.Bounds (fun _ => 2) hoHC4Drifted)
  have hDriftRefuseAuto : ∀ x : HandoffOrderCreate c (project p4D), x.auto = true → False := by
    rw [hP4D]; intro x hAuto
    exact handoffOrderCreate_drifted_rejects_auto x rfl hDriftBounds4 rfl hAuto
  have hDriftRefuseRoute : ∀ v, lookup "intentState" v.control.handoff = some (enumV 2) →
      ¬ entryAllows .postStartOrders (project p4D) v := by
    rw [hP4D]; intro v hInt hAllow
    rcases hAllow with ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, x, rfl⟩
    · have h0 : lookup "intentState" (HandoffContract.enc hoHC4Drifted) = some (enumV 0) := by decide
      simp only [bumpOrderSeq, putOrder] at hInt
      change lookup "intentState" (HandoffContract.enc hoHC4Drifted) = some (enumV 2) at hInt; rw [h0] at hInt; cases hInt
    · have h0 : lookup "intentState" (HandoffContract.enc hoHC4Drifted) = some (enumV 0) := by decide
      simp only [restartOrder, bumpOrderSeq, putOrder] at hInt
      change lookup "intentState" (HandoffContract.enc hoHC4Drifted) = some (enumV 2) at hInt; rw [h0] at hInt; cases hInt
    · exact ho_hc_order_drifted_ne _ x.sameHost x.auto x.handoff x.contract hInt

  have path02 : WorkflowProgress.Path (ProdStep c) p0 p2 := .cons hp1 (.cons hp2 (.nil _))
  have hWf3 : ProdWellFormed c p3 := (prod_refines_unified_terminal_path (path02.append (.cons hp3 (.nil _))) hWf0).1
  have hWf4D : ProdWellFormed c p4D :=
    (prod_refines_unified_terminal_path (path02.append (.cons hp2D (.cons hp3D (.cons hp4D (.nil _))))) hWf0).1
  refine ⟨p2, p3, p2D, p3D, p4D, hWf0, path02, hp3, hP2.symm ▸ hP3.symm ▸ hAllow3,
    by rw [hP3]; rfl, by rw [hP3]; rfl, by rw [hP3]; rfl, by rw [hP3]; rfl, hWf3,
    hp2D, hP2.symm ▸ hP2D.symm ▸ hAllow2D, hDriftNoPending, hp3D, hP2D.symm ▸ hP3D.symm ▸ hAllow3D,
    by rw [hP3D]; exact (by decide : lookup "intentState" (HandoffContract.enc hoHC3Drifted) = some (enumV 0)),
    hp4D, hP3D.symm ▸ hP4D.symm ▸ hAllow4D,
    by rw [hP4D]; exact (by decide : lookup "intentState" (HandoffContract.enc hoHC4Drifted) = some (enumV 0)),
    hDriftRefuseAuto, hDriftRefuseRoute, hWf4D⟩

private def hoPredUnlinked : MemberSlot := hoSlot 1 "task-pred"
private def hoPredLinked : MemberSlot := { hoPredUnlinked with handoffTo := some 2, cardRev := 2 }
private def hoPredLinkedClaimed : MemberSlot :=
  { hoPredLinked with card := ⟨2, true, 0, false⟩, claim := hoClaim1, cardRev := 3 }
private def hoPredLinkedHandedOff : MemberSlot :=
  { hoPredLinkedClaimed with card := ⟨7, true, 0, false⟩, claim := hoClaimRel1, cardRev := 4 }
private def hoBoardUnlinked : BoardState := ⟨⟨4⟩, [hoPredUnlinked, hoSucc0, hoOther0], []⟩

private theorem hoBoardUnlinked_inv : BoardInv hoBoardUnlinked := by
  refine ⟨by decide, ?_⟩
  intro m hm
  simp only [hoBoardUnlinked, List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl <;>
    exact ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide,
      fun _ => ⟨rfl, rfl⟩, (fun h => by cases h), (fun h => by cases h),
      fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private theorem hoPredLinkedClaimed_inv : SlotInv hoBoardUnlinked hoPredLinkedClaimed :=
  ⟨by decide, by decide, by decide, by decide, (fun h => by cases h), fun _ => by decide,
    by decide, fun _ => ⟨rfl, rfl⟩, (fun h => by cases h), (fun h => by cases h),
    fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private theorem hoPredLinkedHandedOff_inv : SlotInv hoBoardUnlinked hoPredLinkedHandedOff :=
  ⟨by decide, by decide, by decide, by decide, (fun h => by cases h), (fun h => by cases h),
    by decide, fun _ => ⟨rfl, rfl⟩, (fun h => by cases h), (fun h => by cases h),
    fun _ => ⟨by decide, (fun h => by cases h)⟩⟩

private def hoProdUnlinked (cfg : UnifiedConfig) : ProdState :=
  { hoProd0 cfg with
    controlFiles := { (hoProd0 cfg).controlFiles with
      board := hoBoardUnlinked
      control := servingControlPlane (hoConfig cfg).control 0 (fun _ => 0) }
    taskIndex := ⟨authoritativeTaskRows (fun _ => 100) hoBoardUnlinked, 0⟩ }

theorem witness_pre_claim_auth_handoff_pending_and_auto_order (cfg : UnifiedConfig) :
    let c := hoConfig cfg
    let p0 := hoProdUnlinked cfg
    ∃ pLinked pAuthed pClaimed pHandoff pStopWrite pOrdered,
      ProdWellFormed c p0 ∧
      ProdStep c p0 pLinked ∧ entryAllows .putTaskDocument (project p0) (project pLinked) ∧
      ProdStep c pLinked pAuthed ∧ entryAllows .postStartAuthorizations (project pLinked) (project pAuthed) ∧
      (project pAuthed).control.handoffActiveEdge = none ∧
      (project pAuthed).control.handoffAuthTargets = [2] ∧
      ProdStep c pAuthed pClaimed ∧ entryAllows .postTaskClaim (project pAuthed) (project pClaimed) ∧
      ProdStep c pClaimed pHandoff ∧ entryAllows .postTaskHandoff (project pClaimed) (project pHandoff) ∧
      lookup "intentState" (project pHandoff).control.handoff = some (enumV 1) ∧
      ProdStep c pHandoff pStopWrite ∧ entryAllows .postTaskHandoffStopWrite (project pHandoff) (project pStopWrite) ∧
      ProdStep c pStopWrite pOrdered ∧ entryAllows .postStartOrders (project pStopWrite) (project pOrdered) ∧
      (taskOrder (project pOrdered).control (project pOrdered).startOrder 2).ord = ⟨1, 0⟩ ∧
      lookup "intentState" (project pOrdered).control.handoff = some (enumV 2) ∧
      ProdWellFormed c pOrdered := by
  intro c p0
  have hWf0 : ProdWellFormed c p0 :=
    ⟨⟨hoBoardUnlinked_inv, initialPub_inv _, TargetRewriteProgress.initialWorld_inv _ _ _ _ _, .nil _,
      fun _ => init_joint_inv _, init_joint_inv _, FiniteRequests.empty (fun _ => rfl), fun _ => .nil _,
      WorkerRequestProgress.init_joint_inv _ _ _ _, servingControlPlane_inv c.control 0 (fun _ => 0),
      by intro _ h; cases h⟩,
      NoBindings.aligned (NoBindings.init (fun _ => rfl)), rfl, Nat.le_refl 0⟩
  have hEnv0 : HoEnvInv p0 := ⟨rfl, rfl, fun _ _ _ => by simp [p0, hoProdUnlinked, hoProd0]⟩
  have hReady0 : WritesReady (project p0).control :=
    ⟨servingControlPlane_ready c.control 0 (fun _ => 0),
     servingControlPlane_policyBindingReady c.control 0 (fun _ => 0)⟩
  let u0 := project p0
  have hNoEdge0 : ∀ a b, ¬ u0.board.hasHandoffEdge a b := by
    rintro a b ⟨_, ⟨m, hm, _, hTo⟩, _⟩
    change m ∈ [hoPredUnlinked, hoSucc0, hoOther0] at hm
    simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
    rcases hm with rfl | rfl | rfl <;> cases hTo
  let xLink : HandoffLinkEdit u0 := {
    index := 0, pred := hoPredUnlinked, succ := hoSucc0, slot := rfl
    succMem := by change hoSucc0 ∈ [hoPredUnlinked, hoSucc0, hoOther0]; simp
    distinct := by show (1 : Nat) ≠ 2; decide
    predTodo := rfl, predUnclaimed := rfl, succTodo := rfl, notFrozen := rfl, noPredLink := rfl
    noExistingIncoming := fun ⟨p, hp⟩ => hNoEdge0 p 2 hp
    noTwoCycle := by decide
    noOpenSuccOrder := ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩ }
  let u1 := xLink.apply
  have hAllow1 : entryAllows .putTaskDocument u0 u1 := .inr (.inr (.inl ⟨xLink, rfl⟩))
  obtain ⟨p1, hp1, hP1, hEnv1⟩ :=
    ho_lift u1 .putTaskDocument rfl hEnv0 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) (.linkHandoffEdge xLink hReady0 rfl) hAllow1

  let u2 : UnifiedState := { u1 with control := { u1.control with handoffAuthTargets := [2] } }
  have hUnm2 : ∀ p s, u1.control.handoffActiveEdge = some (p, s) → s ∉ ([2] : List Nat) := fun _ _ h => by cases h
  have hStep2 : UnifiedStep c u1 u2 :=
    .stepControl (.handoffGrantAuthOther (targets := [2]) hReady0.1 hReady0.2 (by decide) hUnm2)
  have hAllow2 : entryAllows .postStartAuthorizations u1 u2 := ⟨[2], by decide, .inr ⟨hUnm2, rfl⟩⟩
  obtain ⟨p2, hp2, hP2, hEnv2⟩ :=
    ho_lift u2 .postStartAuthorizations hP1 hEnv1 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) hStep2 hAllow2

  let wHead : TaskWrite c u2 := {
    kind := .claim, index := 0, m := hoPredLinked, n := hoPredLinkedClaimed
    event := ⟨"claim", [boolV true]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hoHC1
    selected := rfl, active := .inl rfl, id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl⟩, lease := ho_sc_claim, card := .inr (by decide)
    contract := .head (ho_has_edge_12 rfl rfl rfl) (ho_not_succ_1 rfl rfl) (.inl rfl) rfl rfl true true true ho_hc_claimHead
    valid := { hoPredLinkedClaimed_inv with } }
  let u3 := wHead.apply
  have hAllow3 : entryAllows .postTaskClaim u2 u3 :=
    .inl ⟨c, wHead, rfl, by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide, rfl⟩
  obtain ⟨p3, hp3, hP3, hEnv3⟩ :=
    ho_lift u3 .postTaskClaim hP2 hEnv2 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl)
      (.taskWrite wHead (by show TaskMutation.claim ≠ .handoff; decide)
        (fun _ => ⟨by show (0 : Nat) ≠ 1; decide, by show (0 : Nat) ≠ 2; decide⟩) hReady0 (fun h => by cases h.1) rfl)
      hAllow3

  let wCommit : TaskWrite c u3 := {
    kind := .handoff, index := 0, m := hoPredLinkedClaimed, n := hoPredLinkedHandedOff
    event := ⟨"leave", [natV 1, natV 1, boolV false]⟩, activeEdge := some (1, 2), handoff := HandoffContract.enc hoHC3
    selected := rfl, active := .inr (.inl rfl), id := rfl, standing := rfl, unmodified := rfl, revision := rfl
    guard := ⟨rfl, rfl, rfl, rfl⟩, lease := ho_sc_leave, card := .inr (by decide)
    contract := .firstWithAuth (ho_has_edge_12 rfl rfl rfl) rfl rfl rfl
      (by decide : lookup "authStatus" (HandoffContract.enc hoHC1) = some (enumV 0))
      ho_hc_grantAuth true true true ho_hc_commitHandoff
    valid := { hoPredLinkedHandedOff_inv with } }
  let xCommit : HandoffCommit c u3 := {
    pred := 1, succ := 2, edge := ho_has_edge_12 rfl rfl rfl, activeEdge := rfl, write := wCommit
    authTargetMatch := ⟨fun _ => List.mem_cons_self, fun _ => (by decide : lookup "authStatus" (HandoffContract.enc hoHC3) = some (enumV 1))⟩
    isPred := rfl, isHandoff := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    succTodo := ⟨hoSucc0, by change hoSucc0 ∈ [hoPredLinkedClaimed, hoSucc0, hoOther0]; simp, rfl, rfl⟩
    nextOrder := initJoint, orderEffect := .noneApplicable (fun h => by cases h.1) ho_so_no_supersede0 }
  let u4 := xCommit.apply
  have hAllow4 : entryAllows .postTaskHandoff u3 u4 := .inl ⟨c, xCommit, rfl⟩
  obtain ⟨p4, hp4, hP4, hEnv4⟩ :=
    ho_lift u4 .postTaskHandoff hP3 hEnv3 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) (.handoffCommit xCommit hReady0 rfl) hAllow4

  let u5 : UnifiedState := { u4 with control := { u4.control with handoff := HandoffContract.enc hoHC4 } }
  have hStep5 : UnifiedStep c u4 u5 :=
    .stepControl (.handoffStandalone hReady0.1 hReady0.2 (.inl rfl) ho_hc_stopWrite)
  have hAllow5 : entryAllows .postTaskHandoffStopWrite u4 u5 := ⟨c.control.handoff, _, _, ho_hc_stopWrite, rfl, rfl⟩
  obtain ⟨p5, hp5, hP5, hEnv5⟩ :=
    ho_lift u5 .postTaskHandoffStopWrite hP4 hEnv4 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) hStep5 hAllow5

  let xOrder : HandoffOrderCreate c u5 := {
    pred := 1, succ := 2, edge := ho_has_edge_12 rfl rfl rfl, activeEdge := rfl
    predHandedOff := ⟨hoPredLinkedHandedOff, by change hoPredLinkedHandedOff ∈ [hoPredLinkedHandedOff, hoSucc0, hoOther0]; simp, rfl, rfl⟩
    taskID := 2, isSucc := rfl, distinct := by show (1 : Nat) ≠ 2; decide
    target := ⟨hoSucc0, by change hoSucc0 ∈ [hoPredLinkedHandedOff, hoSucc0, hoOther0]; simp, rfl, rfl, rfl, rfl⟩
    sameHost := true, auto := true, autoAuth := fun _ => List.mem_cons_self
    handoff := HandoffContract.enc hoHC5, contract := ho_hc_orderSucc
    nextOrder := hoOrdPending, order := .fresh (ho_step_create c.startOrderAuth) ho_so_create rfl, unbound := rfl }
  let u6 := xOrder.apply
  have hAllow6 : entryAllows .postStartOrders u5 u6 := .inr (.inr ⟨c, xOrder, rfl⟩)
  obtain ⟨p6, hp6, hP6, _⟩ :=
    ho_lift u6 .postStartOrders hP5 hEnv5 (by decide) ⟨by decide, by decide⟩ (by decide) rfl
      (ho_find_unique_3 rfl rfl rfl) (.handoffOrderCreate xOrder hReady0) hAllow6

  have fullPath : WorkflowProgress.Path (ProdStep c) p0 p6 :=
    .cons hp1 (.cons hp2 (.cons hp3 (.cons hp4 (.cons hp5 (.cons hp6 (.nil _))))))
  refine ⟨p1, p2, p3, p4, p5, p6, hWf0, hp1, hP1.symm ▸ hAllow1, hp2, hP1.symm ▸ hP2.symm ▸ hAllow2,
    by rw [hP2]; rfl, by rw [hP2], hp3, hP2.symm ▸ hP3.symm ▸ hAllow3,
    hp4, hP3.symm ▸ hP4.symm ▸ hAllow4,
    by rw [hP4]; exact (by decide : lookup "intentState" (HandoffContract.enc hoHC3) = some (enumV 1)),
    hp5, hP4.symm ▸ hP5.symm ▸ hAllow5, hp6, hP5.symm ▸ hP6.symm ▸ hAllow6,
    by rw [hP6]; rfl,
    by rw [hP6]; exact (by decide : lookup "intentState" (HandoffContract.enc hoHC5) = some (enumV 2)),
    (prod_refines_unified_terminal_path fullPath hWf0).1⟩

end KanderFormal.Proofs.UnifiedWorkflowRefinement
