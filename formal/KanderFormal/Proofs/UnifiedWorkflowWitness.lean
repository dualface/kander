import KanderFormal.Proofs.UnifiedWorkflowRefinement

namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal TaskBoard
open TargetRewriteProgress (ExternalTCB initialWorld initialWorld_inv)
private def natTCB : ExternalTCB Nat where
  Anc a b := a ≤ b
  anc_refl _ := Nat.le_refl _
  anc_trans h1 h2 := Nat.le_trans h1 h2
  mergeCommit t r := some (max t r + 1)
  merge_anc_target t r m h := by cases h; omega
  merge_anc_source t r m h := by cases h; omega
  merge_strict_target t r m h := by cases h; omega
  replayVerified _ _ := False
private def witnessBounds : TargetRewriteProgress.Bounds where
  maxAttempts := 4
  maxPasses := 3
  maxObs := 3
  maxCalls := 4
  maxGen := 4
  maxRev := 12
  maxAuth := 2
  hPasses := by decide
  hObs := by decide
  hCalls := by decide
  hAuth := by decide

def witnessConfig (cfg : UnifiedConfig) : UnifiedConfig :=
  {cfg with targetRewriteTCB := natTCB, targetRewriteBounds := witnessBounds}

def reviewTask : MemberSlot where
  taskID := 1
  goal := .deliver
  card := ⟨3,true,0,false⟩
  claim := ⟨true,2,1,true⟩
  delivery := ⟨1,1,2,1,true⟩
  cardRev := 3
  cycleBound := true
  receiptGen := none
  receiptMemberGen := none
  archivedRecord := none
  doneResult := none
  git := ⟨"task-one","v2"⟩

def reviewBoard : BoardState := ⟨⟨4⟩,[reviewTask],[]⟩

def reviewLedger : ResidualLedgerModel.ProjectLedger :=
  ⟨some "active",0,fun id => if id = "t1" then some .review else none,fun _ => none,[]⟩

def reviewWitness (cfg : UnifiedConfig) : UnifiedState where
  board := reviewBoard
  control := servingControlPlane cfg.control 0 (fun _ => 0)
  startOrder := StartOrderWorkerProgress.initJoint
  workerReq := WorkerRequestProgress.initJoint
  reviewPub := ReviewPublicationProgress.initialPub fun _ => ⟨3,reviewTask.claim,1,1⟩
  reviewPlan := none
  reviewFlow := WorkflowProgress.initial [.deliver]
  ledger := reviewLedger
  target := initialWorld 10 1 0
  issueSys := none
  anchor := ⟨1,1,true,1,false,none⟩

theorem reviewBoard_valid : BoardInv reviewBoard := by
  refine ⟨by simp [reviewBoard], ?_⟩
  intro m mem
  simp [reviewBoard] at mem
  subst m
  constructor <;> simp [reviewTask,reviewBoard]

theorem witness_inv (cfg : UnifiedConfig) : UnifiedInv cfg (reviewWitness cfg) where
  boardInv := reviewBoard_valid
  reviewPubInv := initialPub_inv _
  targetInv := initialWorld_inv _ _ _ _ _
  reviewReach := .nil _
  linkedInv := fun _ => StartOrderWorkerProgress.init_joint_inv _
  startOrderInv := StartOrderWorkerProgress.init_joint_inv _
  finiteRequests := FiniteRequests.empty (fun _ => rfl)
  requestsValid := fun _ => .nil _
  workerReqInv := WorkerRequestProgress.init_joint_inv _ _ _ _
  controlInv := servingControlPlane_inv _ _ _
  issueValid := by intro _ h; cases h

theorem standalone_delivery_witness (cfg : UnifiedConfig) (sameProcess : Bool) :
    let c := witnessConfig cfg
    let u := reviewWitness c
    ∃ v, WorkflowProgress.Path (UnifiedStep c) u v ∧ TaskBoard.outcomes v.board = some [.deliver] ∧
      Confirmed c v.target ∧ c.targetRewriteTCB.Anc u.target.targetHead v.target.targetHead ∧
      UnifiedInv c v ∧ Aligned v := by
  intro c u
  have noneOpen : NoBindings u.control u.startOrder := NoBindings.init (fun _ => rfl)
  have ok : ReviewDelivery u reviewTask :=
    ⟨rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,.inr rfl,noneOpen _,rfl⟩
  have cut : StableCut c u.target :=
    ⟨⟨1,0,.nil _⟩,fun t => ⟨max t 10 + 1,rfl⟩,fun _ => by simp [c,u,reviewWitness,witnessConfig,witnessBounds,initialWorld],
      fun _ => by simp [c,u,reviewWitness,witnessConfig,witnessBounds,initialWorld],fun _ => by simp [c,u,reviewWitness,witnessConfig,witnessBounds,initialWorld],fun _ => by simp [c,u,reviewWitness,witnessConfig,witnessBounds,initialWorld]⟩
  have room : (ResidualLedgerModel.recordResidualsStep reviewLedger (memberKey reviewTask) "" false true []).isSome =
      true := by decide +kernel
  obtain ⟨⟨l,items⟩,write⟩ := Option.isSome_iff_exists.mp room
  exact residual_to_done (witness_inv c) noneOpen.aligned
    ⟨servingControlPlane_ready _ _ _,servingControlPlane_policyBindingReady _ _ _⟩ ok cut sameProcess write

end KanderFormal.Proofs.UnifiedWorkflow
