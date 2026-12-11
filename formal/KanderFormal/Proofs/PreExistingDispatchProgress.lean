import KanderFormal.Proofs.PreExistingDispatchProposals
import KanderFormal.Proofs.JointReviewProgress
import KanderFormal.Proofs.JointReviewReworkOps

/-!
Group D1 Part 3 & 4 (AC4): top-level composition of pre-existing dispatch
cleanup (all 6 bound phases under `Dispatch.Inv`, plus wave-0 `prepared`/
`accepted` `fix` reuse) and multi/invalid-ID blocking-proposal recovery into:
1. `WorkflowProgress.paged_terminal_path` (`preexisting_intake_reaches_authorized_outcomes`),
2. `JointReviewProgress.JointStep` + `JointReviewReworkOps.rework_ops_can_finish`
   on THE EXACT SAME plan, active batch, board revisions, cycles, and `SourceRow`
   roster (`PreExistingJointStep`, `preexisting_cleanup_bridges_joint_rework`),
3. A concrete zero-assumption mixed-member witness traversing the FULL
   continuous `PreExistingJointStep` path from dirty pre-existing dispatches +
   invalid-ID blocking proposals directly through `JointStep` `submitFix` rework,
   batch closure, seal, paged upload, reservation, and terminal outcomes
   (`witness_mixed_preexisting_roster_reaches_outcomes`).
-/
namespace KanderFormal.Proofs.PreExistingDispatchProgress

open KanderFormal KanderFormal.Proofs.Scalar
open KanderFormal.Proofs.WorkflowProgress
open KanderFormal.Proofs.PreExistingDispatchCleanup

/-! ## Part 3: Top-level composed theorem with `WorkflowProgress` -/

structure PreExistingMember where
  goal : Goal
  inGroup : Bool
  col : Nat
  cardRev : Nat
  cgen : Nat
  dp : Dispatch.Dp
  reqs : List ProposalSlot

def PreExistingMember.toCleanup (m : PreExistingMember) : CleanupState := ⟨m.col, m.dp⟩
def PreExistingMember.toProposal (m : PreExistingMember) : ProposalCardState :=
  ⟨m.inGroup, m.col, m.cardRev, m.cgen, m.dp, m.reqs⟩

def PreExistingMember.clean (rqParams : Params) (m : PreExistingMember) : Prop :=
  m.col < 2 ∧
  match m.goal with
  | .deliver => m.dp.bound = false ∧
      bareMoveBlocked rqParams m.inGroup m.dp m.reqs m.cgen m.cardRev = false
  | .cancel => m.dp.bound = false ∨ Dispatch.Leg m.dp

def PreExistingMember.toWorkflowMember (m : PreExistingMember) : WorkflowProgress.Member :=
  match m.goal with
  | .deliver => .task .deliver (if m.col = 0 then .working else .review)
  | .cancel => .task .cancel (if m.col = 0 then .working else .review)

theorem toWorkflowMember_goal (m : PreExistingMember) :
    m.toWorkflowMember.goal = m.goal := by
  cases hg : m.goal <;> simp [PreExistingMember.toWorkflowMember, WorkflowProgress.Member.goal, hg]

inductive PreExistingBoard where
  | intake (ms : List PreExistingMember)
  | workflow (b : WorkflowProgress.Board)

def boardGoals : PreExistingBoard → List Goal
  | .intake ms => ms.map PreExistingMember.goal
  | .workflow b => WorkflowProgress.goals b

def boardOutcomes : PreExistingBoard → Option (List Goal)
  | .intake _ => none
  | .workflow b => WorkflowProgress.outcomes b

inductive MemberIntakeStep (dpParams rqParams : Params) :
    PreExistingMember → PreExistingMember → Prop
  | dispatch (t : CleanupState)
      (h : DispatchCleanupStep dpParams m.toCleanup t) :
      MemberIntakeStep dpParams rqParams m { m with col := t.col, dp := t.dp }
  | proposal (t : ProposalCardState)
      (h : ProposalStep dpParams rqParams m.toProposal t) :
      MemberIntakeStep dpParams rqParams m
        { m with col := t.col, cardRev := t.cardRev, dp := t.dp, reqs := t.reqs }

theorem memberIntakeStep_goal {m m' : PreExistingMember}
    (h : MemberIntakeStep dpParams rqParams m m') : m'.goal = m.goal := by
  cases h <;> rfl

inductive PreExistingStep (dpParams rqParams : Params) :
    PreExistingBoard → PreExistingBoard → Prop
  | cleanMember (h : One (MemberIntakeStep dpParams rqParams) ms ms') :
      PreExistingStep dpParams rqParams (.intake ms) (.intake ms')
  | enterWorkflow (hClean : ∀ m ∈ ms, m.clean rqParams) :
      PreExistingStep dpParams rqParams (.intake ms)
        (.workflow (.intake (ms.map PreExistingMember.toWorkflowMember)))
  | workflowStep (h : WorkflowProgress.Step true b b') :
      PreExistingStep dpParams rqParams (.workflow b) (.workflow b')

theorem preExistingStep_preserves_goals {s t : PreExistingBoard}
    (h : PreExistingStep dpParams rqParams s t) : boardGoals s = boardGoals t := by
  cases h with
  | cleanMember e =>
    exact e.map_eq PreExistingMember.goal (fun hx => (memberIntakeStep_goal hx).symm)
  | enterWorkflow _ =>
    simp [boardGoals, WorkflowProgress.goals, List.map_map, Function.comp_def, toWorkflowMember_goal]
  | workflowStep hw =>
    exact WorkflowProgress.step_preserves_intent hw

private theorem member_can_clean (dpParams rqParams : Params) (m : PreExistingMember)
    (hInv : Dispatch.Inv dpParams (Dispatch.enc m.dp)) (hCol : m.col < 2)
    (hRevRoom : ∀ q ∈ m.reqs, blocksBareMove rqParams m.reqs m.cgen m.cardRev q = true →
      q.req.rev + 1 ≤ rqParams "maxRev") :
    ∃ m', Path (MemberIntakeStep dpParams rqParams) m m' ∧
      m'.goal = m.goal ∧ m'.clean rqParams ∧ Dispatch.Inv dpParams (Dispatch.enc m'.dp) := by
  cases hGoal : m.goal with
  | cancel =>
    cases hB : m.dp.bound with
    | false =>
      exact ⟨m, .nil _, hGoal, ⟨hCol, by simp [hGoal, hB]⟩, hInv⟩
    | true =>
      obtain ⟨s', hStep, hInv', hDone⟩ := valid_dispatch_cancel_exit hInv hCol hB
      let m' : PreExistingMember := { m with col := s'.col, dp := s'.dp }
      have hCol' : s'.col < 2 := (cleanupStep_preserves_inv hInv hCol hStep).2
      have hClean : m'.clean rqParams := by
        refine ⟨hCol', ?_⟩
        simp only [m', hGoal]
        rcases hDone with ⟨_, hU, _⟩ | ⟨_, hLeg⟩
        · exact Or.inl hU
        · exact Or.inr hLeg
      exact ⟨m', .cons (.dispatch s' hStep) (.nil _), hGoal, hClean, hInv'⟩
  | deliver =>
    obtain ⟨s1, hDispPath, hCol1, hUnb1, hInv1, _, _⟩ := valid_dispatch_can_unbind hInv hCol
    let m1 : PreExistingMember := { m with col := s1.col, dp := s1.dp }
    have hLift1 : Path (MemberIntakeStep dpParams rqParams) m m1 := by
      have hAux : ∀ {a b : CleanupState}, Path (DispatchCleanupStep dpParams) a b →
          ∀ (x : PreExistingMember), x.toCleanup = a →
          Path (MemberIntakeStep dpParams rqParams) x { x with col := b.col, dp := b.dp } := by
        intro a b p
        induction p with
        | nil => intro x hx; cases x; simp [PreExistingMember.toCleanup] at hx; rcases hx with ⟨rfl, rfl⟩; exact .nil _
        | cons e _ ih =>
          intro x hx
          have e' : DispatchCleanupStep dpParams x.toCleanup _ := hx ▸ e
          exact .cons (.dispatch _ e') (ih _ rfl)
      exact hAux hDispPath m rfl
    have hRoom1 : ∀ q ∈ m1.reqs, blocksBareMove rqParams m1.reqs m1.cgen m1.cardRev q = true →
        q.req.rev + 1 ≤ rqParams "maxRev" := by
      simpa [m1] using hRevRoom
    obtain ⟨p2, hPropPath, hGrp2, hGen2, hDp2, hCol2, _, hClr2, _⟩ :=
      reject_all_blocking_proposals_unblocks_bare_move dpParams rqParams m1.toProposal hRoom1
    let m2 : PreExistingMember := { m1 with col := p2.col, cardRev := p2.cardRev, dp := p2.dp, reqs := p2.reqs }
    have hLift2 : Path (MemberIntakeStep dpParams rqParams) m1 m2 := by
      have hAux : ∀ {a b : ProposalCardState}, Path (ProposalStep dpParams rqParams) a b →
          ∀ (x : PreExistingMember), x.toProposal = a →
          Path (MemberIntakeStep dpParams rqParams) x
            { x with col := b.col, cardRev := b.cardRev, dp := b.dp, reqs := b.reqs } := by
        intro a b p
        induction p with
        | nil =>
          intro x hx; cases x; simp [PreExistingMember.toProposal] at hx
          rcases hx with ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩; exact .nil _
        | cons e _ ih =>
          intro x hx
          have e' : ProposalStep dpParams rqParams x.toProposal _ := hx ▸ e
          exact .cons (.proposal _ e') (ih _ (by cases e' <;> rfl))
      exact hAux hPropPath m1 rfl
    have hCol2' : m2.col < 2 := by simpa [m2, hCol2, PreExistingMember.toProposal, m1] using hCol1
    have hInv2 : Dispatch.Inv dpParams (Dispatch.enc m2.dp) := by
      simpa [m2, hDp2, PreExistingMember.toProposal, m1] using hInv1
    have hClean2 : m2.clean rqParams := by
      refine ⟨hCol2', ?_⟩
      simp only [m2, m1, hGoal]
      refine ⟨?_, ?_⟩
      · simpa [PreExistingMember.toProposal, m1] using hDp2.symm ▸ hUnb1
      · simpa [PreExistingMember.toProposal, m1, hGrp2, hGen2] using hClr2
    exact ⟨m2, hLift1.append hLift2, hGoal, hClean2, hInv2⟩

private theorem roster_can_clean (dpParams rqParams : Params) (ms : List PreExistingMember)
    (hValid : ∀ m ∈ ms, Dispatch.Inv dpParams (Dispatch.enc m.dp) ∧ m.col < 2 ∧
      ∀ q ∈ m.reqs, blocksBareMove rqParams m.reqs m.cgen m.cardRev q = true →
        q.req.rev + 1 ≤ rqParams "maxRev") :
    ∃ ms', Path (One (MemberIntakeStep dpParams rqParams)) ms ms' ∧
      ms'.map PreExistingMember.goal = ms.map PreExistingMember.goal ∧
      (∀ m ∈ ms', m.clean rqParams ∧ Dispatch.Inv dpParams (Dispatch.enc m.dp)) := by
  induction ms with
  | nil => exact ⟨[], .nil _, rfl, fun _ hm => by cases hm⟩
  | cons hd tl ih =>
    obtain ⟨hInvHd, hColHd, hRoomHd⟩ := hValid hd (List.mem_cons_self ..)
    obtain ⟨hd', hPathHd, hGoalHd, hCleanHd, hInvHd'⟩ :=
      member_can_clean dpParams rqParams hd hInvHd hColHd hRoomHd
    obtain ⟨tl', hPathTl, hGoalTl, hCleanTl⟩ :=
      ih (fun m hm => hValid m (List.mem_cons_of_mem _ hm))
    refine ⟨hd' :: tl',
      (hPathHd.lift (· :: tl) One.first).append (hPathTl.lift (hd' :: ·) One.later),
      by simp [hGoalHd, hGoalTl], ?_⟩
    intro m hm
    rcases List.mem_cons.mp hm with rfl | hTl
    · exact ⟨hCleanHd, hInvHd'⟩
    · exact hCleanTl m hTl

private theorem intake_admit_path (ms : List PreExistingMember) :
    Path (One WorkflowProgress.Admit)
      (ms.map (fun m => WorkflowProgress.Member.task m.goal .backlog))
      (ms.map PreExistingMember.toWorkflowMember) := by
  induction ms with
  | nil => exact .nil _
  | cons m rest ih =>
    obtain ⟨a, b, c⟩ := WorkflowRecords.intake_checked
    have hSingle : Path WorkflowProgress.Admit (.task m.goal .backlog) m.toWorkflowMember := by
      cases hG : m.goal <;> simp only [PreExistingMember.toWorkflowMember, hG]
      · split
        · exact .cons (.advance a) (.cons (.advance b) (.nil _))
        · exact .cons (.advance a) (.cons (.advance b) (.cons (.advance c) (.nil _)))
      · split
        · exact .cons (.advance a) (.cons (.advance b) (.nil _))
        · exact .cons (.advance a) (.cons (.advance b) (.cons (.advance c) (.nil _)))
    exact (hSingle.lift (· :: _) One.first).append (ih.lift (m.toWorkflowMember :: ·) One.later)

private theorem intake_to_workflow_reachable (ms : List PreExistingMember) :
    Path (WorkflowProgress.Step true)
      (WorkflowProgress.initial (ms.map PreExistingMember.goal))
      (.intake (ms.map PreExistingMember.toWorkflowMember)) := by
  simpa [WorkflowProgress.initial, List.map_map, Function.comp_def] using
    (intake_admit_path ms).lift WorkflowProgress.Board.intake WorkflowProgress.Step.member

theorem preexisting_intake_reaches_authorized_outcomes
    (dpParams rqParams : Params) (ms : List PreExistingMember)
    (hValid : ∀ m ∈ ms, Dispatch.Inv dpParams (Dispatch.enc m.dp) ∧ m.col < 2 ∧
      ∀ q ∈ m.reqs, blocksBareMove rqParams m.reqs m.cgen m.cardRev q = true →
        q.req.rev + 1 ≤ rqParams "maxRev") :
    ∃ msClean t,
      Path (PreExistingStep dpParams rqParams) (.intake ms) (.intake msClean) ∧
      (∀ m ∈ msClean, m.clean rqParams ∧ Dispatch.Inv dpParams (Dispatch.enc m.dp)) ∧
      (∀ m ∈ msClean, m.goal = .deliver →
        m.dp.round + 1 ≤ dpParams "maxRound" → 1 ≤ dpParams "maxEpoch" →
        ∀ facts memberCycle,
          JointReviewReworkOps.FixDispatchAvailable dpParams m.dp facts memberCycle m.col) ∧
      Path (PreExistingStep dpParams rqParams) (.intake msClean) t ∧
      boardOutcomes t = some (ms.map PreExistingMember.goal) := by
  obtain ⟨msClean, hCleanPath, hGoalsEq, hCleanAll⟩ := roster_can_clean dpParams rqParams ms hValid
  have hStepClean : Path (PreExistingStep dpParams rqParams) (.intake ms) (.intake msClean) :=
    hCleanPath.lift PreExistingBoard.intake PreExistingStep.cleanMember
  have hEnter : PreExistingStep dpParams rqParams (.intake msClean)
      (.workflow (.intake (msClean.map PreExistingMember.toWorkflowMember))) :=
    .enterWorkflow (fun m hm => (hCleanAll m hm).1)
  have hReach : Path (WorkflowProgress.Step true)
      (WorkflowProgress.initial (msClean.map PreExistingMember.goal))
      (.intake (msClean.map PreExistingMember.toWorkflowMember)) :=
    intake_to_workflow_reachable msClean
  obtain ⟨bFinal, hWfPath, hWfOut⟩ :=
    WorkflowProgress.paged_terminal_path (msClean.map PreExistingMember.goal) hReach
  have hLiftWf : Path (PreExistingStep dpParams rqParams)
      (.workflow (.intake (msClean.map PreExistingMember.toWorkflowMember)))
      (.workflow bFinal) :=
    hWfPath.lift PreExistingBoard.workflow PreExistingStep.workflowStep
  refine ⟨msClean, .workflow bFinal, hStepClean, hCleanAll, ?_, .cons hEnter hLiftWf, ?_⟩
  · intro m hm hDel hRmR hRmE facts memberCycle
    obtain ⟨⟨hCol, hM⟩, _⟩ := hCleanAll m hm
    simp only [hDel] at hM
    exact unbound_satisfies_fixDispatchAvailable hCol hM.1 hRmR hRmE
  · simpa [boardOutcomes, hGoalsEq] using hWfOut

/-! ## Part 4: Continuous D1 cleanup into `JointReviewProgress` / `JointReviewReworkOps` -/

/-- Unified pre-existing intake + joint multi-batch rework state: `.preRework`
holds the EXACT `JointState.rework` plan, batch slots, active batch (with its
real board revisions, runs, and head), originals, copies, chain, `SealWindow`,
per-member cycles, `ReworkExecState` (carrying pre-existing `Dispatch.Inv`-valid
dispatches across all 6 phases), `SourceRow`s, and pending reclaims, paired with
each member's current column, claim generation, group flag, and proposal list. -/
inductive PreExistingJointState where
  | preRework
      (plan : ReviewBatchDispositions.Plan) (completed : List ReviewBatchSchedule.Slot)
      (later : List ReviewBatchSchedule.Action) (active : ReviewAdvanceRounds.Batch)
      (origs : Nat → Option (String × String)) (copies : ReviewCopyProgress.Copies)
      (chain : List ReviewConclusion.Node) (source : ReviewBatchClosure.SealWindow)
      (cycle : Nat → String) (execs : JointReviewProgress.ReworkExecState)
      (rows : List ReviewedDelivery.SourceRow) (pending : List JointReviewProgress.CycleChange)
      (col : Nat → Nat) (cgen : Nat → Nat) (inGroup : Nat → Bool)
      (props : Nat → List ProposalSlot)
  | joint (js : JointReviewProgress.JointState)

def jointGoals : PreExistingJointState → List Goal
  | .preRework _ _ _ _ _ _ _ _ _ _ rows _ _ _ _ _ => rows.map ReviewedDelivery.SourceRow.goal
  | .joint js => JointReviewProgress.goals js

def jointOutcomes : PreExistingJointState → Option (List Goal)
  | .preRework .. => none
  | .joint js => JointReviewProgress.outcomes js

/-- Continuous transition relation from dirty pre-existing dispatches/proposals
directly into `JointReviewProgress.JointStep` on the SAME plan, board revisions,
cycles, rows, and cleaned `ReworkExecState`. -/
inductive PreExistingJointStep (dpParams rqParams : Params) :
    PreExistingJointState → PreExistingJointState → Prop
  | cleanupDispatch (mid : Nat) (next : CleanupState)
      (hStep : DispatchCleanupStep dpParams ⟨col mid, execs.dispatch mid⟩ next) :
      PreExistingJointStep dpParams rqParams
        (.preRework p rs later active origs copies chain source cycle execs rows pending col cgen inGroup props)
        (.preRework p rs later active origs copies chain source cycle
          { execs with dispatch := JointReviewProgress.updateDp execs.dispatch mid next.dp }
          rows pending (fun k => if k = mid then next.col else col k) cgen inGroup props)
  | cleanupProposal (mid : Nat) (next : ProposalCardState)
      (hStep : ProposalStep dpParams rqParams
        ⟨inGroup mid, col mid, active.board.revision mid, cgen mid, execs.dispatch mid, props mid⟩ next)
      (hSameRev : next.cardRev = active.board.revision mid) :
      PreExistingJointStep dpParams rqParams
        (.preRework p rs later active origs copies chain source cycle execs rows pending col cgen inGroup props)
        (.preRework p rs later active origs copies chain source cycle
          { execs with dispatch := JointReviewProgress.updateDp execs.dispatch mid next.dp }
          rows pending (fun k => if k = mid then next.col else col k) cgen inGroup
          (fun k => if k = mid then next.reqs else props k))
  | enterJointRework
      (hClean : ∀ r ∈ rows, r.goal = .deliver →
        col r.version.id < 2 ∧
        JointReviewReworkOps.FixDispatchAvailable dpParams
          (execs.dispatch r.version.id) (execs.dispatchFacts r.version.id) (cycle r.version.id) (col r.version.id) ∧
        bareMoveBlocked rqParams (inGroup r.version.id) (execs.dispatch r.version.id)
          (props r.version.id) (cgen r.version.id) (active.board.revision r.version.id) = false) :
      PreExistingJointStep dpParams rqParams
        (.preRework p rs later active origs copies chain source cycle execs rows pending col cgen inGroup props)
        (.joint (.rework p rs later active origs copies chain source cycle execs rows pending))
  | jointStep (h : JointReviewProgress.JointStep js js') :
      PreExistingJointStep dpParams rqParams (.joint js) (.joint js')

/-- Whether member `mid` is already holding a reusable wave-0 `prepared` or
`accepted` `fix` dispatch (so cleanup preserves it instead of unbinding). -/
def isWave0Fix (dpParams : Params) (execs : JointReviewProgress.ReworkExecState)
    (cycle : Nat → String) (mid : Nat) : Prop :=
  let dp := execs.dispatch mid
  let facts := execs.dispatchFacts mid
  dp.bound = true ∧ dp.kd = 0 ∧ 0 < dp.round ∧ 0 < dp.epoch ∧
    dp.round ≤ dpParams "maxRound" ∧ dp.epoch ≤ dpParams "maxEpoch" ∧
    facts.recordMatches = true ∧
    ((dp.ph = 1 ∧ facts.dispatchCycle = cycle mid ∧ facts.beforeDeadline = true) ∨ dp.ph = 3)

private theorem lift_cleanup_dispatch (dpParams rqParams : Params)
    (p : ReviewBatchDispositions.Plan) (rs : List ReviewBatchSchedule.Slot)
    (later : List ReviewBatchSchedule.Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : ReviewCopyProgress.Copies)
    (chain : List ReviewConclusion.Node) (source : ReviewBatchClosure.SealWindow)
    (cycle : Nat → String) (rows : List ReviewedDelivery.SourceRow)
    (pending : List JointReviewProgress.CycleChange)
    (cgen : Nat → Nat) (inGroup : Nat → Bool) (props : Nat → List ProposalSlot)
    (mid : Nat) {a b : CleanupState} (hPath : Path (DispatchCleanupStep dpParams) a b) :
    ∀ (execs : JointReviewProgress.ReworkExecState) (col : Nat → Nat),
      col mid = a.col → execs.dispatch mid = a.dp →
      Path (PreExistingJointStep dpParams rqParams)
        (.preRework p rs later active origs copies chain source cycle execs rows pending col cgen inGroup props)
        (.preRework p rs later active origs copies chain source cycle
          { execs with dispatch := JointReviewProgress.updateDp execs.dispatch mid b.dp }
          rows pending (fun k => if k = mid then b.col else col k) cgen inGroup props) := by
  induction hPath with
  | @nil u =>
    intro execs col hC hD
    have hEqE : ({ execs with dispatch := JointReviewProgress.updateDp execs.dispatch mid u.dp } : JointReviewProgress.ReworkExecState) = execs := by
      cases execs; simp only [JointReviewProgress.ReworkExecState.mk.injEq, true_and, and_true]
      funext k; by_cases hk : k = mid
      · subst hk; simp only [JointReviewProgress.updateDp, ite_true]; exact hD.symm
      · simp [JointReviewProgress.updateDp, hk]
    have hEqC : (fun k => if k = mid then u.col else col k) = col := by
      funext k; by_cases hk : k = mid <;> simp [hk, hC]
    rw [hEqE, hEqC]; exact .nil _
  | @cons x y z hStep _ ih =>
    intro execs col hC hD
    have hStep' : DispatchCleanupStep dpParams ⟨col mid, execs.dispatch mid⟩ y := by
      simpa [hC, hD] using hStep
    have hNext := ih { execs with dispatch := JointReviewProgress.updateDp execs.dispatch mid y.dp }
      (fun k => if k = mid then y.col else col k) (by simp) (by simp [JointReviewProgress.updateDp])
    have hEqE : ({ execs with dispatch := JointReviewProgress.updateDp (JointReviewProgress.updateDp execs.dispatch mid y.dp) mid z.dp } : JointReviewProgress.ReworkExecState) =
        { execs with dispatch := JointReviewProgress.updateDp execs.dispatch mid z.dp } := by
      cases execs; simp only [JointReviewProgress.ReworkExecState.mk.injEq, true_and, and_true]
      funext k; by_cases hk : k = mid <;> simp [JointReviewProgress.updateDp, hk]
    have hEqC : (fun k => if k = mid then z.col else if k = mid then y.col else col k) =
        (fun k => if k = mid then z.col else col k) := by
      funext k; by_cases hk : k = mid <;> simp [hk]
    rw [hEqE, hEqC] at hNext
    exact .cons (.cleanupDispatch mid y hStep') hNext

private theorem lift_reject_only (dpParams rqParams : Params)
    (p : ReviewBatchDispositions.Plan) (rs : List ReviewBatchSchedule.Slot)
    (later : List ReviewBatchSchedule.Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : ReviewCopyProgress.Copies)
    (chain : List ReviewConclusion.Node) (source : ReviewBatchClosure.SealWindow)
    (cycle : Nat → String) (rows : List ReviewedDelivery.SourceRow)
    (pending : List JointReviewProgress.CycleChange)
    (cgen : Nat → Nat) (inGroup : Nat → Bool)
    (mid : Nat) {a b : ProposalCardState} (hPath : Path (RejectOnlyStep rqParams) a b) :
    ∀ (execs : JointReviewProgress.ReworkExecState) (col : Nat → Nat) (props : Nat → List ProposalSlot),
      inGroup mid = a.inGroup → col mid = a.col → active.board.revision mid = a.cardRev →
      cgen mid = a.cgen → execs.dispatch mid = a.dp → props mid = a.reqs →
      Path (PreExistingJointStep dpParams rqParams)
        (.preRework p rs later active origs copies chain source cycle execs rows pending col cgen inGroup props)
        (.preRework p rs later active origs copies chain source cycle execs rows pending col cgen inGroup
          (fun k => if k = mid then b.reqs else props k)) := by
  induction hPath with
  | @nil u =>
    intro execs col props _ _ _ _ _ hPr
    have hEqP : (fun k => if k = mid then u.reqs else props k) = props := by
      funext k; by_cases hk : k = mid <;> simp [hk, hPr]
    rw [hEqP]; exact .nil _
  | @cons x y z hStep _ ih =>
    intro execs col props hIG hC hRev hG hD hPr
    cases hStep with
    | reject i hi rq' hReq =>
      have hStepP : ProposalStep dpParams rqParams
          ⟨inGroup mid, col mid, active.board.revision mid, cgen mid, execs.dispatch mid, props mid⟩
          { x with reqs := x.reqs.set i { x.reqs[i]'hi with req := rq' } } := by
        have hEqX : (⟨inGroup mid, col mid, active.board.revision mid, cgen mid, execs.dispatch mid, props mid⟩ : ProposalCardState) = x := by
          cases x; simp_all
        rw [hEqX]; exact .rejectProposal i hi rq' hReq
      have hEqE : ({ execs with dispatch := JointReviewProgress.updateDp execs.dispatch mid x.dp } : JointReviewProgress.ReworkExecState) = execs := by
        cases execs; simp only [JointReviewProgress.ReworkExecState.mk.injEq, true_and, and_true]
        funext k; by_cases hk : k = mid
        · subst hk; simp only [JointReviewProgress.updateDp, ite_true]; exact hD.symm
        · simp [JointReviewProgress.updateDp, hk]
      have hEqC : (fun k => if k = mid then x.col else col k) = col := by
        funext k; by_cases hk : k = mid <;> simp [hk, hC]
      have hStep1 : PreExistingJointStep dpParams rqParams
          (.preRework p rs later active origs copies chain source cycle execs rows pending col cgen inGroup props)
          (.preRework p rs later active origs copies chain source cycle execs rows pending col cgen inGroup
            (fun k => if k = mid then (x.reqs.set i { x.reqs[i]'hi with req := rq' }) else props k)) := by
        simpa [hEqE, hEqC] using PreExistingJointStep.cleanupProposal (dpParams := dpParams) (rqParams := rqParams)
          mid { x with reqs := x.reqs.set i { x.reqs[i]'hi with req := rq' } } hStepP hRev.symm
      have hRest := ih execs col (fun k => if k = mid then (x.reqs.set i { x.reqs[i]'hi with req := rq' }) else props k)
        hIG hC hRev hG hD (by simp)
      have hEqP : (fun k => if k = mid then z.reqs else if k = mid then (x.reqs.set i { x.reqs[i]'hi with req := rq' }) else props k) =
          (fun k => if k = mid then z.reqs else props k) := by
        funext k; by_cases hk : k = mid <;> simp [hk]
      rw [hEqP] at hRest
      exact .cons hStep1 hRest

/-- Clean a list of member IDs `mids` sequentially on the SAME `preRework`
board: preserves valid wave-0 `prepared`/`accepted` `fix` dispatches directly
via `prepared_or_accepted_fix_reuses_wave0`, unbinds every other `Dispatch.Inv`
pre-existing bound dispatch via `valid_dispatch_can_unbind`, and rejects all
blocking proposals via `reject_all_blocking_proposals_reject_only`. -/
private theorem clean_member_ids (dpParams rqParams : Params)
    (p : ReviewBatchDispositions.Plan) (rs : List ReviewBatchSchedule.Slot)
    (later : List ReviewBatchSchedule.Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : ReviewCopyProgress.Copies)
    (chain : List ReviewConclusion.Node) (source : ReviewBatchClosure.SealWindow)
    (cycle : Nat → String) (rows : List ReviewedDelivery.SourceRow)
    (pending : List JointReviewProgress.CycleChange)
    (cgen : Nat → Nat) (inGroup : Nat → Bool)
    (mids : List Nat) (hNodup : mids.Nodup) :
    ∀ (execs : JointReviewProgress.ReworkExecState) (col : Nat → Nat) (props : Nat → List ProposalSlot),
      (∀ mid ∈ mids,
        Dispatch.Inv dpParams (Dispatch.enc (execs.dispatch mid)) ∧
        col mid < 2 ∧
        (execs.dispatch mid).round + 1 ≤ dpParams "maxRound" ∧
        1 ≤ dpParams "maxEpoch" ∧
        (∀ q ∈ props mid,
          blocksBareMove rqParams (props mid) (cgen mid) (active.board.revision mid) q = true →
            q.req.rev + 1 ≤ rqParams "maxRev")) →
      ∃ execs' col' props',
        Path (PreExistingJointStep dpParams rqParams)
          (.preRework p rs later active origs copies chain source cycle execs rows pending col cgen inGroup props)
          (.preRework p rs later active origs copies chain source cycle execs' rows pending col' cgen inGroup props') ∧
        execs'.claimExec = execs.claimExec ∧
        execs'.publishedDelivery = execs.publishedDelivery ∧
        execs'.deliveredExec = execs.deliveredExec ∧
        execs'.deliveredGen = execs.deliveredGen ∧
        execs'.dispatchFacts = execs.dispatchFacts ∧
        (∀ k, k ∉ mids → execs'.dispatch k = execs.dispatch k ∧ col' k = col k ∧ props' k = props k) ∧
        (∀ mid ∈ mids,
          col' mid < 2 ∧
          JointReviewReworkOps.FixDispatchAvailable dpParams
            (execs'.dispatch mid) (execs'.dispatchFacts mid) (cycle mid) (col' mid) ∧
          bareMoveBlocked rqParams (inGroup mid) (execs'.dispatch mid)
            (props' mid) (cgen mid) (active.board.revision mid) = false ∧
          (isWave0Fix dpParams execs cycle mid → execs'.dispatch mid = execs.dispatch mid)) := by
  induction mids with
  | nil =>
    intro execs col props _
    exact ⟨execs, col, props, .nil _, rfl, rfl, rfl, rfl, rfl,
      fun _ _ => ⟨rfl, rfl, rfl⟩, fun _ h => by cases h⟩
  | cons mid rest ih =>
    intro execs col props hValid
    obtain ⟨hNotInRest, hNodupRest⟩ := List.nodup_cons.mp hNodup
    obtain ⟨hInv, hCol, hRmR, hRmE, hRoomP⟩ := hValid mid (List.mem_cons_self ..)
    -- Clean this single member `mid`, preserving wave-0 `prepared`/`accepted` `fix` dispatches.
    have hCleanOne : ∃ execs1 col1 props1,
        Path (PreExistingJointStep dpParams rqParams)
          (.preRework p rs later active origs copies chain source cycle execs rows pending col cgen inGroup props)
          (.preRework p rs later active origs copies chain source cycle execs1 rows pending col1 cgen inGroup props1) ∧
        execs1.claimExec = execs.claimExec ∧ execs1.publishedDelivery = execs.publishedDelivery ∧
        execs1.deliveredExec = execs.deliveredExec ∧ execs1.deliveredGen = execs.deliveredGen ∧
        execs1.dispatchFacts = execs.dispatchFacts ∧
        (∀ k, k ≠ mid → execs1.dispatch k = execs.dispatch k ∧ col1 k = col k ∧ props1 k = props k) ∧
        col1 mid < 2 ∧
        JointReviewReworkOps.FixDispatchAvailable dpParams
          (execs1.dispatch mid) (execs1.dispatchFacts mid) (cycle mid) (col1 mid) ∧
        bareMoveBlocked rqParams (inGroup mid) (execs1.dispatch mid)
          (props1 mid) (cgen mid) (active.board.revision mid) = false ∧
        (isWave0Fix dpParams execs cycle mid → execs1.dispatch mid = execs.dispatch mid) := by
      by_cases hW0 : isWave0Fix dpParams execs cycle mid
      · obtain ⟨hB, hKd, hRp, hEp, hRr, hEr, hRec, hPh⟩ := hW0
        have hAvail : JointReviewReworkOps.FixDispatchAvailable dpParams
            (execs.dispatch mid) (execs.dispatchFacts mid) (cycle mid) (col mid) := by
          rcases hPh with ⟨h1, hCyc, hBef⟩ | h3
          · exact Or.inr (Or.inl ⟨hB, h1, hKd, hRp, hEp, hRr, hEr, hRec, hCyc, hBef⟩)
          · exact Or.inr (Or.inr ⟨hB, h3, hKd, hRp, hEp, hRr, hEr, hRec⟩)
        have hNotBlk : bareMoveBlocked rqParams (inGroup mid) (execs.dispatch mid)
            (props mid) (cgen mid) (active.board.revision mid) = false := by
          simp [bareMoveBlocked, hB]
        exact ⟨execs, col, props, .nil _, rfl, rfl, rfl, rfl, rfl,
          fun _ _ => ⟨rfl, rfl, rfl⟩, hCol, hAvail, hNotBlk, fun _ => rfl⟩
      · obtain ⟨s1, hDispPath, hCol1, hUnb1, _, hSameR, _⟩ := valid_dispatch_can_unbind hInv hCol
        let execsD : JointReviewProgress.ReworkExecState :=
          { execs with dispatch := JointReviewProgress.updateDp execs.dispatch mid s1.dp }
        let colD : Nat → Nat := fun k => if k = mid then s1.col else col k
        have hPathD := lift_cleanup_dispatch dpParams rqParams p rs later active origs copies chain
          source cycle rows pending cgen inGroup props mid hDispPath execs col rfl rfl
        let pcs : ProposalCardState :=
          ⟨inGroup mid, colD mid, active.board.revision mid, cgen mid, execsD.dispatch mid, props mid⟩
        obtain ⟨pcs', hRejPath, hGrp', hGen', hDp', hCol', hRev', hClr'⟩ :=
          reject_all_blocking_proposals_reject_only rqParams pcs hRoomP
        have hPathP := lift_reject_only dpParams rqParams p rs later active origs copies chain
          source cycle rows pending cgen inGroup mid hRejPath execsD colD props rfl rfl rfl rfl rfl rfl
        let props1 : Nat → List ProposalSlot := fun k => if k = mid then pcs'.reqs else props k
        have hRmR1 : (execsD.dispatch mid).round + 1 ≤ dpParams "maxRound" := by
          simp only [execsD, JointReviewProgress.updateDp, ite_true]
          rw [hSameR]; exact hRmR
        have hUnbD : (execsD.dispatch mid).bound = false := by
          simpa [execsD, JointReviewProgress.updateDp] using hUnb1
        have hColD : colD mid < 2 := by simpa [colD] using hCol1
        have hAvail1 := unbound_satisfies_fixDispatchAvailable
          (facts := execsD.dispatchFacts mid) (memberCycle := cycle mid) hColD hUnbD hRmR1 hRmE
        have hClr1 : bareMoveBlocked rqParams (inGroup mid) (execsD.dispatch mid)
            (props1 mid) (cgen mid) (active.board.revision mid) = false := by
          simpa [props1, hGrp', hDp', hGen', hRev', pcs] using hClr'
        refine ⟨execsD, colD, props1, hPathD.append hPathP, rfl, rfl, rfl, rfl, rfl, ?_,
          hColD, hAvail1, hClr1, fun h => False.elim (hW0 h)⟩
        intro k hk
        simp [execsD, colD, props1, JointReviewProgress.updateDp, hk]
    obtain ⟨execs1, col1, props1, hP1, hCE1, hPD1, hDE1, hDG1, hDF1, hPres1, hC1, hA1, hB1, hW1⟩ := hCleanOne
    have hValidRest : ∀ m ∈ rest,
        Dispatch.Inv dpParams (Dispatch.enc (execs1.dispatch m)) ∧
        col1 m < 2 ∧
        (execs1.dispatch m).round + 1 ≤ dpParams "maxRound" ∧
        1 ≤ dpParams "maxEpoch" ∧
        (∀ q ∈ props1 m,
          blocksBareMove rqParams (props1 m) (cgen m) (active.board.revision m) q = true →
            q.req.rev + 1 ≤ rqParams "maxRev") := by
      intro m hm
      have hNe : m ≠ mid := fun h => hNotInRest (h ▸ hm)
      obtain ⟨hD, hC, hPr⟩ := hPres1 m hNe
      rw [hD, hC, hPr]
      exact hValid m (List.mem_cons_of_mem _ hm)
    obtain ⟨execs', col', props', hP2, hCE2, hPD2, hDE2, hDG2, hDF2, hPres2, hCleanRest⟩ :=
      ih hNodupRest execs1 col1 props1 hValidRest
    refine ⟨execs', col', props', hP1.append hP2,
      hCE2.trans hCE1, hPD2.trans hPD1, hDE2.trans hDE1, hDG2.trans hDG1, hDF2.trans hDF1, ?_, ?_⟩
    · intro k hk
      have hNe : k ≠ mid := fun h => hk (by simp [h])
      have hNR : k ∉ rest := fun h => hk (List.mem_cons_of_mem _ h)
      obtain ⟨hD2, hC2, hPr2⟩ := hPres2 k hNR
      obtain ⟨hD1, hC1, hPr1⟩ := hPres1 k hNe
      exact ⟨hD2.trans hD1, hC2.trans hC1, hPr2.trans hPr1⟩
    · intro m hm
      rcases List.mem_cons.mp hm with rfl | hInR
      · obtain ⟨hD2, hC2, hPr2⟩ := hPres2 m hNotInRest
        refine ⟨hC2 ▸ hC1, ?_, ?_, fun hw => hD2.trans (hW1 hw)⟩
        · rw [hD2, hC2, hDF2]; exact hA1
        · rw [hD2, hPr2]; exact hB1
      · obtain ⟨hCm, hAm, hBm, hWm⟩ := hCleanRest m hInR
        have hNe : m ≠ mid := fun h => hNotInRest (h ▸ hInR)
        obtain ⟨hD1, _, _⟩ := hPres1 m hNe
        refine ⟨hCm, hAm, hBm, fun hw => ?_⟩
        have hw1 : isWave0Fix dpParams execs1 cycle m := by
          simpa [isWave0Fix, hD1, hDF1] using hw
        exact (hWm hw1).trans hD1

/-- Real continuous bridge from dirty pre-existing dispatches & blocking
proposals directly into `JointReviewProgress.JointState.rework` and
`JointReviewReworkOps.rework_ops_can_finish` on the EXACT SAME plan, active
batch, board revisions, cycles, and `SourceRow` roster (zero independent `sMid`):
- Every `.deliver` member holding a valid wave-0 `prepared`/`accepted` `fix`
  dispatch preserves it (`prepared_or_accepted_fix_reuses_wave0`);
- Every other `.deliver` member holding any `Dispatch.Inv`-valid pre-existing
  dispatch across all 6 phases unbinds via `valid_dispatch_can_unbind`, and all
  blocking proposals (including `usable = false` invalid-ID ones) are rejected
  via `reject_all_blocking_proposals_reject_only`;
- `FixDispatchAvailable` and `bareMoveBlocked = false` are DERIVED on the exact
  cleaned `execsClean`, `.enterJointRework` enters `.joint (.rework ... execsClean ...)`
  directly, and `JointReviewReworkOps.rework_ops_can_finish` finishes to the
  exact `Goal` vector. -/
theorem preexisting_cleanup_bridges_joint_rework
    (dpParams rqParams : Params)
    (p : ReviewBatchDispositions.Plan) (rs : List ReviewBatchSchedule.Slot)
    (later : List ReviewBatchSchedule.Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : ReviewCopyProgress.Copies)
    (chain : List ReviewConclusion.Node) (source : ReviewBatchClosure.SealWindow)
    (cycle : Nat → String) (execs0 : JointReviewProgress.ReworkExecState)
    (rows : List ReviewedDelivery.SourceRow) (pending : List JointReviewProgress.CycleChange)
    (col0 : Nat → Nat) (cgen : Nat → Nat) (inGroup : Nat → Bool) (props0 : Nat → List ProposalSlot)
    (ops : List JointReviewReworkOps.ReworkOp)
    (mkEntry : ReviewAdvanceRounds.Batch → ReviewBatchClosure.Entry) (basis : String)
    (pages : List JointReviewProgress.DeliveryUploadPage) (o : ReviewedDelivery.Observation)
    (header : JointReviewProgress.UploadHeader) (actor : JointReviewProgress.UploadActor)
    (hRowIDsNodup : (rows.map fun r => r.version.id).Nodup)
    (live : 0 < (rows.map ReviewedDelivery.SourceRow.goal).count .deliver)
    (hValid : ∀ r ∈ rows, r.goal = .deliver →
      Dispatch.Inv dpParams (Dispatch.enc (execs0.dispatch r.version.id)) ∧
      col0 r.version.id < 2 ∧
      (execs0.dispatch r.version.id).round + 1 ≤ dpParams "maxRound" ∧
      1 ≤ dpParams "maxEpoch" ∧
      (∀ q ∈ props0 r.version.id,
        blocksBareMove rqParams (props0 r.version.id) (cgen r.version.id) (active.board.revision r.version.id) q = true →
          q.req.rev + 1 ≤ rqParams "maxRev"))
    (hAdmClean : ∀ (execsClean : JointReviewProgress.ReworkExecState) (colClean : Nat → Nat),
      execsClean.claimExec = execs0.claimExec →
      execsClean.publishedDelivery = execs0.publishedDelivery →
      execsClean.deliveredExec = execs0.deliveredExec →
      execsClean.deliveredGen = execs0.deliveredGen →
      execsClean.dispatchFacts = execs0.dispatchFacts →
      (∀ r ∈ rows, r.goal = .deliver →
        colClean r.version.id < 2 ∧
        JointReviewReworkOps.FixDispatchAvailable dpParams
          (execsClean.dispatch r.version.id) (execsClean.dispatchFacts r.version.id)
          (cycle r.version.id) (colClean r.version.id) ∧
        (isWave0Fix dpParams execs0 cycle r.version.id →
          execsClean.dispatch r.version.id = execs0.dispatch r.version.id)) →
      JointReviewReworkOps.OpsAdmissible
        (JointReviewReworkOps.ReworkReadyToClose mkEntry basis pages o header) ops
        (.rework p rs later active origs copies chain source cycle execsClean rows pending)) :
    ∃ execsClean t,
      (∀ r ∈ rows, r.goal = .deliver → isWave0Fix dpParams execs0 cycle r.version.id →
        execsClean.dispatch r.version.id = execs0.dispatch r.version.id) ∧
      Path (PreExistingJointStep dpParams rqParams)
        (.preRework p rs later active origs copies chain source cycle execs0 rows pending col0 cgen inGroup props0)
        (.joint (.rework p rs later active origs copies chain source cycle execsClean rows pending)) ∧
      Path (PreExistingJointStep dpParams rqParams)
        (.joint (.rework p rs later active origs copies chain source cycle execsClean rows pending))
        (.joint t) ∧
      jointOutcomes (.joint t) = some (rows.map ReviewedDelivery.SourceRow.goal) := by
  let delivRows := rows.filter (fun r => r.goal == .deliver)
  let mids := delivRows.map (fun r => r.version.id)
  have hSub : mids.Sublist (rows.map fun r => r.version.id) :=
    (List.filter_sublist).map _
  have hNodupMids : mids.Nodup := hRowIDsNodup.sublist hSub
  have hValidMids : ∀ mid ∈ mids,
      Dispatch.Inv dpParams (Dispatch.enc (execs0.dispatch mid)) ∧
      col0 mid < 2 ∧
      (execs0.dispatch mid).round + 1 ≤ dpParams "maxRound" ∧
      1 ≤ dpParams "maxEpoch" ∧
      (∀ q ∈ props0 mid,
        blocksBareMove rqParams (props0 mid) (cgen mid) (active.board.revision mid) q = true →
          q.req.rev + 1 ≤ rqParams "maxRev") := by
    intro mid hm
    obtain ⟨r, hrFilt, rfl⟩ := List.mem_map.mp hm
    obtain ⟨hrIn, hrGoal⟩ := List.mem_filter.mp hrFilt
    exact hValid r hrIn (beq_iff_eq.mp hrGoal)
  obtain ⟨execsClean, colClean, propsClean, hCleanPath, hCE, hPD, hDE, hDG, hDF, _, hCleanAll⟩ :=
    clean_member_ids dpParams rqParams p rs later active origs copies chain source cycle rows
      pending cgen inGroup mids hNodupMids execs0 col0 props0 hValidMids
  have hRowClean : ∀ r ∈ rows, r.goal = .deliver →
      colClean r.version.id < 2 ∧
      JointReviewReworkOps.FixDispatchAvailable dpParams
        (execsClean.dispatch r.version.id) (execsClean.dispatchFacts r.version.id)
        (cycle r.version.id) (colClean r.version.id) ∧
      bareMoveBlocked rqParams (inGroup r.version.id) (execsClean.dispatch r.version.id)
        (propsClean r.version.id) (cgen r.version.id) (active.board.revision r.version.id) = false ∧
      (isWave0Fix dpParams execs0 cycle r.version.id →
        execsClean.dispatch r.version.id = execs0.dispatch r.version.id) := by
    intro r hr hGoal
    have hMem : r.version.id ∈ mids :=
      List.mem_map.mpr ⟨r, List.mem_filter.mpr ⟨hr, beq_iff_eq.mpr hGoal⟩, rfl⟩
    exact hCleanAll r.version.id hMem
  have hEnter : PreExistingJointStep dpParams rqParams
      (.preRework p rs later active origs copies chain source cycle execsClean rows pending colClean cgen inGroup propsClean)
      (.joint (.rework p rs later active origs copies chain source cycle execsClean rows pending)) :=
    .enterJointRework (fun r hr hG => let h := hRowClean r hr hG; ⟨h.1, h.2.1, h.2.2.1⟩)
  have hAdm := hAdmClean execsClean colClean hCE hPD hDE hDG hDF
    (fun r hr hG => let h := hRowClean r hr hG; ⟨h.1, h.2.1, h.2.2.2⟩)
  obtain ⟨t, hJointPath, hJointOut⟩ :=
    JointReviewReworkOps.rework_ops_can_finish
      (.rework p rs later active origs copies chain source cycle execsClean rows pending)
      ops mkEntry basis pages o header actor live hAdm
  refine ⟨execsClean, t, fun r hr hG => (hRowClean r hr hG).2.2.2,
    hCleanPath.append (.cons hEnter (.nil _)),
    hJointPath.lift PreExistingJointState.joint PreExistingJointStep.jointStep,
    hJointOut⟩

/-- Concrete zero-assumption full-path mixed-member witness on
`PreExistingJointStep` + `JointReviewReworkOps`:
- Member 0 (`.deliver`): pre-existing legacy bound `failed` `sync` dispatch
  (`ph = 5, bound = true`) + 2 blocking proposals (1 `usable = false` invalid
  dispatch ID + 1 `usable = true` open proposal) in `review`;
- Member 1 (`.deliver`): pre-existing wave-0 `prepared` `fix` dispatch
  (`ph = 1, kd = 0, bound = true`, unexpired, matching cycle) in `review` —
  reused directly without unbinding;
- Member 2 (`.cancel`): withdrawn/excluded historical member;
All 3 traverse ONE continuous `Path (PreExistingJointStep dpParams rqParams)`
from dirty pre-existing intake → cleanup of member 0 (preserving member 1's
wave-0 `prepared` `fix` dispatch) → `.enterJointRework` on the SAME plan,
active batch, cycles, and rows → `JointStep` `submitFix` for BOTH member 0 and
member 1 → `finishRework` → batch close → plan seal → paged upload & reserve →
terminal `outcomes = some [.deliver, .deliver, .cancel]`. -/
theorem witness_mixed_preexisting_roster_reaches_outcomes :
    let dpParams : Params := fun _ => 4
    let rqParams : Params := fun _ => 8
    let sha1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
    let baseSha := "0000000000000000000000000000000000000000"
    let plan0 : ReviewBatchDispositions.Plan := ⟨false, 1, [false, false], [false, false]⟩
    let pair0 : ReviewReworkProgress.Pair := ⟨0, 0⟩
    let pair1 : ReviewReworkProgress.Pair := ⟨0, 1⟩
    let r0 : ReviewReworkProgress.Run :=
      ⟨0, 0, 1, fun _ => 1, [pair0, pair1], fun _ => false, false⟩
    let active0 : ReviewAdvanceRounds.Batch :=
      ⟨plan0, ⟨fun _ => [], fun _ => 2⟩, [r0], sha1, 1, 1, sha1, []⟩
    let node0 : ReviewConclusion.Node :=
      ⟨"run-0", "", sha1, "", "b1", "PMQA", "codex", baseSha, true, ["t0", "t1"]⟩
    let origs0 : Nat → Option (String × String) := fun id => if id = 0 then some ("run-0", sha1) else none
    let pubRun : ReviewRun.Rn := ⟨6, 1, 1, true, true, true, true, true, true, false, false⟩
    let copies0 : ReviewCopyProgress.Copies := fun _ _ => pubRun
    let cycle0 : Nat → String := fun id => if id = 0 then "cyc-0" else if id = 1 then "cyc-1" else "cyc-2"
    let cleanSt : ReviewObligation.St :=
      { planned := true, bound := true, done := false, count := 1,
        has := fun i => decide (i = 0), req := fun _ _ => false,
        closed := fun _ => false, cur := fun _ _ => false,
        cycNeed := false, cycFrom := 0, dropRec := fun _ => false, dropFloor := fun _ => 0,
        droppedRoles := fun _ => false, recKind := 0, recRoles := fun _ => false,
        recFloor := 0, recReleased := false }
    let source0 : ReviewBatchClosure.SealWindow :=
      ⟨1, 1, [0, 1], fun id => decide (id = 2), fun _ => cleanSt, [],
        [⟨0, true, false⟩, ⟨1, true, false⟩, ⟨2, false, true⟩], true⟩
    let dp0 : Dispatch.Dp := ⟨1, 1, true, 5, 1, false, true, false, false, false⟩
    let dp1 : Dispatch.Dp := ⟨1, 1, true, 1, 0, false, false, false, false, false⟩
    let dpEmpty : Dispatch.Dp := ⟨0, 0, false, 0, 0, false, false, false, false, false⟩
    let execs0 : JointReviewProgress.ReworkExecState :=
      ⟨fun _ => "exec", fun _ => none, fun _ => "exec", fun _ => 1,
        fun id => if id = 0 then dp0 else if id = 1 then dp1 else dpEmpty,
        fun id => ⟨true, cycle0 id, true⟩⟩
    let snap : ReviewedDelivery.DeliverySnapshot :=
      JointReviewProgress.snapshotFromRecord ⟨0, "exec", 1, 2, sha1⟩ []
    let rows0 : List ReviewedDelivery.SourceRow :=
      [⟨⟨0, 2, 1⟩, .inr snap⟩, ⟨⟨1, 2, 1⟩, .inr snap⟩, ⟨⟨2, 1, 0⟩, .inl WorkflowRecords.authorized⟩]
    let badProp : ProposalSlot := ⟨⟨1, 1, 1, true, 2⟩, 10, true, false, false⟩
    let goodProp : ProposalSlot := ⟨⟨1, 1, 1, true, 2⟩, 11, true, false, true⟩
    let props0 : Nat → List ProposalSlot := fun id => if id = 0 then [badProp, goodProp] else []
    let sStart : PreExistingJointState :=
      .preRework plan0 [] [] active0 origs0 copies0 [node0] source0 cycle0 execs0 rows0 []
        (fun _ => 1) (fun _ => 1) (fun _ => true) props0
    bareMoveBlocked rqParams true dpEmpty (props0 0) 1 2 = true ∧
    ∃ execsClean t,
      execsClean.dispatch 1 = dp1 ∧
      Path (PreExistingJointStep dpParams rqParams) sStart
        (.joint (.rework plan0 [] [] active0 origs0 copies0 [node0] source0 cycle0 execsClean rows0 [])) ∧
      Path (PreExistingJointStep dpParams rqParams)
        (.joint (.rework plan0 [] [] active0 origs0 copies0 [node0] source0 cycle0 execsClean rows0 []))
        (.joint t) ∧
      jointOutcomes (.joint t) = some [.deliver, .deliver, .cancel] := by
  let dpParams : Params := fun _ => 4
  let rqParams : Params := fun _ => 8
  let sha1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  let sha2 := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
  let baseSha := "0000000000000000000000000000000000000000"
  let plan0 : ReviewBatchDispositions.Plan := ⟨false, 1, [false, false], [false, false]⟩
  let pair0 : ReviewReworkProgress.Pair := ⟨0, 0⟩
  let pair1 : ReviewReworkProgress.Pair := ⟨0, 1⟩
  let r0 : ReviewReworkProgress.Run :=
    ⟨0, 0, 1, fun _ => 1, [pair0, pair1], fun _ => false, false⟩
  let active0 : ReviewAdvanceRounds.Batch :=
    ⟨plan0, ⟨fun _ => [], fun _ => 2⟩, [r0], sha1, 1, 1, sha1, []⟩
  let node0 : ReviewConclusion.Node :=
    ⟨"run-0", "", sha1, "", "b1", "PMQA", "codex", baseSha, true, ["t0", "t1"]⟩
  let origs0 : Nat → Option (String × String) := fun id => if id = 0 then some ("run-0", sha1) else none
  let pubRun : ReviewRun.Rn := ⟨6, 1, 1, true, true, true, true, true, true, false, false⟩
  let copies0 : ReviewCopyProgress.Copies := fun _ _ => pubRun
  let cycle0 : Nat → String := fun id => if id = 0 then "cyc-0" else if id = 1 then "cyc-1" else "cyc-2"
  let cleanSt : ReviewObligation.St :=
    { planned := true, bound := true, done := false, count := 1,
      has := fun i => decide (i = 0), req := fun _ _ => false,
      closed := fun _ => false, cur := fun _ _ => false,
      cycNeed := false, cycFrom := 0, dropRec := fun _ => false, dropFloor := fun _ => 0,
      droppedRoles := fun _ => false, recKind := 0, recRoles := fun _ => false,
      recFloor := 0, recReleased := false }
  let source0 : ReviewBatchClosure.SealWindow :=
    ⟨1, 1, [0, 1], fun id => decide (id = 2), fun _ => cleanSt, [],
      [⟨0, true, false⟩, ⟨1, true, false⟩, ⟨2, false, true⟩], true⟩
  let dp0 : Dispatch.Dp := ⟨1, 1, true, 5, 1, false, true, false, false, false⟩
  let dp1 : Dispatch.Dp := ⟨1, 1, true, 1, 0, false, false, false, false, false⟩
  let dpEmpty : Dispatch.Dp := ⟨0, 0, false, 0, 0, false, false, false, false, false⟩
  let execs0 : JointReviewProgress.ReworkExecState :=
    ⟨fun _ => "exec", fun _ => none, fun _ => "exec", fun _ => 1,
      fun id => if id = 0 then dp0 else if id = 1 then dp1 else dpEmpty,
      fun id => ⟨true, cycle0 id, true⟩⟩
  let snap : ReviewedDelivery.DeliverySnapshot :=
    JointReviewProgress.snapshotFromRecord ⟨0, "exec", 1, 2, sha1⟩ []
  let rows0 : List ReviewedDelivery.SourceRow :=
    [⟨⟨0, 2, 1⟩, .inr snap⟩, ⟨⟨1, 2, 1⟩, .inr snap⟩, ⟨⟨2, 1, 0⟩, .inl WorkflowRecords.authorized⟩]
  let badProp : ProposalSlot := ⟨⟨1, 1, 1, true, 2⟩, 10, true, false, false⟩
  let goodProp : ProposalSlot := ⟨⟨1, 1, 1, true, 2⟩, 11, true, false, true⟩
  let props0 : Nat → List ProposalSlot := fun id => if id = 0 then [badProp, goodProp] else []
  let wFix : ReviewReworkProgress.Run → ReviewReworkProgress.Window := fun _ =>
    ⟨fun id => ⟨id, id + 1, 1⟩, fun _ => true, fun _ => true, fun _ => ⟨sha2, "verified", "fixed"⟩⟩
  let ops : List JointReviewReworkOps.ReworkOp :=
    [JointReviewReworkOps.ReworkOp.submitFix wFix r0 pair0,
     JointReviewReworkOps.ReworkOp.submitFix wFix r0 pair1]
  let cycRun : ReviewCycle.Run :=
    ⟨"run-0", "b1", .pmqa, true, some (fun id => some (cycle0 id))⟩
  let mkEntry : ReviewAdvanceRounds.Batch → ReviewBatchClosure.Entry := fun b =>
    let batch : ReviewBatchClosure.Batch :=
      ⟨"b1", "p1", "", baseSha, b.head, b.revision, [0, 1],
        [(.pmqa, "required"), (.security, "N/A: repo")], "en"⟩
    let vrun : ReviewBatchClosure.ViewRun :=
      ⟨true, true, some r0, ReviewBatchDispositions.ledger b.board 0, cycRun⟩
    let mat : ReviewBatchClosure.Materials :=
      ⟨[vrun], "digest", true, true, fun _ => "run-0",
        fun id => ⟨cycle0 id, "empty", []⟩, fun id => decide (id = 2), true⟩
    ⟨batch, mat, "agy"⟩
  let page0 : JointReviewProgress.DeliveryUploadPage :=
    ⟨[⟨⟨0, 2, 1⟩, sha1, .deliver⟩, ⟨⟨1, 2, 1⟩, sha1, .deliver⟩, ⟨⟨2, 1, 0⟩, "", .cancel⟩], [], by decide⟩
  let o : ReviewedDelivery.Observation := ⟨sha1, fun id => if id = 2 then 1 else 2, fun id => if id = 2 then 0 else 1⟩
  let header : JointReviewProgress.UploadHeader :=
    ⟨false, "fast_forward", "", false, "", none, 1, "deliver", "refs/heads/v2",
      baseSha, baseSha, sha1, "g1", "ex", "ax", 1, "dec"⟩
  let actor : JointReviewProgress.UploadActor := ⟨"client", 1, "cex", "iex"⟩
  have hBlk0 : bareMoveBlocked rqParams true dpEmpty (props0 0) 1 2 = true := by decide
  have hValid : ∀ r ∈ rows0, r.goal = .deliver →
      Dispatch.Inv dpParams (Dispatch.enc (execs0.dispatch r.version.id)) ∧
      (1 : Nat) < 2 ∧
      (execs0.dispatch r.version.id).round + 1 ≤ dpParams "maxRound" ∧
      1 ≤ dpParams "maxEpoch" ∧
      (∀ q ∈ props0 r.version.id,
        blocksBareMove rqParams (props0 r.version.id) 1 (active0.board.revision r.version.id) q = true →
          q.req.rev + 1 ≤ rqParams "maxRev") := by
    intro r hr hG
    simp only [rows0, List.mem_cons, List.not_mem_nil, or_false] at hr
    rcases hr with rfl | rfl | rfl
    · refine ⟨mk_dispatch_inv (by decide) (by decide) (by decide) (by decide)
        ⟨by simp [execs0, dp0], by simp [execs0, dp0], by simp [execs0, dp0], by simp [execs0, dp0],
         by simp [execs0, dp0], by simp [execs0, dp0], by simp [execs0, dp0], by simp [execs0, dp0],
         by simp [execs0, dp0], by simp [execs0, dp0], by simp [execs0, dp0]⟩,
        by decide, by decide, by decide, ?_⟩
      intro q hq _
      simp only [props0, ite_true, List.mem_cons, List.not_mem_nil, or_false] at hq
      rcases hq with rfl | rfl <;> decide
    · refine ⟨mk_dispatch_inv (by decide) (by decide) (by decide) (by decide)
        ⟨by simp [execs0, dp1], by simp [execs0, dp1], by simp [execs0, dp1], by simp [execs0, dp1],
         by simp [execs0, dp1], by simp [execs0, dp1], by simp [execs0, dp1], by simp [execs0, dp1],
         by simp [execs0, dp1], by simp [execs0, dp1], by simp [execs0, dp1]⟩,
        by decide, by decide, by decide, fun _ h => by simp [props0] at h⟩
    · simp [ReviewedDelivery.SourceRow.goal] at hG
  have hAdmClean : ∀ (execsClean : JointReviewProgress.ReworkExecState) (colClean : Nat → Nat),
      execsClean.claimExec = execs0.claimExec →
      execsClean.publishedDelivery = execs0.publishedDelivery →
      execsClean.deliveredExec = execs0.deliveredExec →
      execsClean.deliveredGen = execs0.deliveredGen →
      execsClean.dispatchFacts = execs0.dispatchFacts →
      (∀ r ∈ rows0, r.goal = .deliver →
        colClean r.version.id < 2 ∧
        JointReviewReworkOps.FixDispatchAvailable dpParams
          (execsClean.dispatch r.version.id) (execsClean.dispatchFacts r.version.id)
          (cycle0 r.version.id) (colClean r.version.id) ∧
        (isWave0Fix dpParams execs0 cycle0 r.version.id →
          execsClean.dispatch r.version.id = execs0.dispatch r.version.id)) →
      JointReviewReworkOps.OpsAdmissible
        (JointReviewReworkOps.ReworkReadyToClose mkEntry "basis" [page0] o header) ops
        (.rework plan0 [] [] active0 origs0 copies0 [node0] source0 cycle0 execsClean rows0 []) := by
    intro execsClean colClean _ hPD _ _ _ hAv
    have hAv0 := (hAv ⟨⟨0, 2, 1⟩, .inr snap⟩ (by simp [rows0]) rfl).2.1
    have hAv1 := (hAv ⟨⟨1, 2, 1⟩, .inr snap⟩ (by simp [rows0]) rfl).2.1
    have hElig : JointReviewProgress.fixDispatchEligible sha1 [node0] sha1 node0 = true := by decide
    have hRdy0 : ReviewReworkProgress.Ready (wFix r0) pair0 := ⟨rfl, rfl, by decide, by decide⟩
    have hRdy1 : ReviewReworkProgress.Ready (wFix r0) pair1 := ⟨rfl, rfl, by decide, by decide⟩
    refine JointReviewReworkOps.OpsAdmissible.submitFix node0 dpParams (colClean 0) rfl hElig hAv0
      (by simp [active0]) (by simp [r0]) hRdy0 (by decide) ?_
    intro dpAcc0 facts0 _
    refine JointReviewReworkOps.OpsAdmissible.submitFix node0 dpParams (colClean 1) rfl hElig
      (by simpa [JointReviewProgress.updateDp, JointReviewProgress.updateDispatchFacts] using hAv1)
      (by simp [active0]) (by simp [r0]) hRdy1 (by decide) ?_
    intro _ _ _
    refine JointReviewReworkOps.OpsAdmissible.stop ?_
    let boardFinal := ReviewBatchDispositions.applyFix wFix
      (ReviewBatchDispositions.applyFix wFix active0.board (r0, pair0)) (r0, pair1)
    let bFinal : ReviewAdvanceRounds.Batch := { active0 with board := boardFinal }
    have hReadyTrue : JointReviewProgress.runConclusionReady (ReviewBatchDispositions.ledger bFinal.board 0) r0 sha1 true = true := by
      decide
    have hReadyFalse : JointReviewProgress.runConclusionReady (ReviewBatchDispositions.ledger bFinal.board 0) r0 sha1 false = true := by
      decide
    have hCopyDone : ReviewAdvanceRounds.completeCopy (ReviewRun.enc pubRun) = true := by
      decide
    have hCand : ReviewConclusion.candidate [node0] "run-0" "PMQA" "basis" sha1 = true := by decide
    refine ⟨rfl, rfl, ?_, ?_, .root, ?_, rfl, by decide, rfl, by decide, ?_, ?_, rfl, ?_, rfl, ?_, ?_, ?_, ?_, rfl, by decide⟩
    · intro role hRole
      have hRoleEq : role = .pmqa := by simpa [mkEntry, ReviewBatchClosure.Batch.required] using hRole
      subst hRoleEq
      exact ⟨node0, by simp, r0, by simp [active0],
        ⟨true, true, some r0, ReviewBatchDispositions.ledger bFinal.board 0, cycRun⟩, List.mem_singleton.mpr rfl,
        rfl, hCand, rfl, rfl, rfl, rfl, rfl, rfl, by decide,
        hReadyTrue, fun _ _ => hCopyDone⟩
    · intro r hr
      simp only [active0, List.mem_singleton] at hr
      subst hr
      exact ⟨"run-0", sha1, rfl,
        ⟨true, true, some r0, ReviewBatchDispositions.ledger bFinal.board 0, cycRun⟩, List.mem_singleton.mpr rfl,
        rfl, rfl, rfl, by decide, hReadyFalse⟩
    · refine ReviewBatchSchedule.Inputs.close (by decide) (by decide) (by decide) ?_ ?_ .nil
      · refine ⟨fun _ h => by simp [mkEntry] at h; subst h; rfl,
          fun _ h => by simp [mkEntry] at h; subst h; rfl,
          fun _ h => by simp [mkEntry] at h; subst h; decide,
          rfl, rfl, ?_, rfl⟩
        intro role hRole
        have hRoleEq : role = .pmqa := by simpa [mkEntry, ReviewBatchClosure.Batch.required] using hRole
        subst hRoleEq
        exact ⟨cycRun, rfl, by decide, rfl, rfl, rfl, fun id _ _ => rfl⟩
      · intro id _; rfl
    · intro s hs; simp only [ReviewBatchSchedule.order, List.reverse_nil, List.nil_append,
        List.map_cons, List.map_nil, List.mem_singleton] at hs; subst hs; trivial
    · intro _
      refine ⟨rfl, by decide, rfl, ?_, (fun _ h => by cases h), ?_⟩
      · intro id hId _
        simp only [ReviewedDelivery.recordedWindow, source0, List.mem_cons, List.not_mem_nil, or_false] at hId
        rcases hId with rfl | rfl <;> decide
      · intro pr hPr hPt _
        simp only [ReviewedDelivery.recordedWindow, source0, List.mem_cons, List.not_mem_nil, or_false] at hPr
        rcases hPr with rfl | rfl | rfl <;> simp at hPt ⊢
    · decide
    · intro r hr
      simp only [rows0, List.mem_cons, List.not_mem_nil, or_false] at hr
      rcases hr with rfl | rfl | rfl <;> exact ⟨rfl, rfl⟩
    · intro r hr c hc
      simp only [rows0, List.mem_cons, List.not_mem_nil, or_false] at hr
      rcases hr with rfl | rfl | rfl
      · cases hc
      · cases hc
      · decide
    · intro r hr d hd
      simp only [rows0, List.mem_cons, List.not_mem_nil, or_false] at hr
      rcases hr with rfl | rfl | rfl
      · cases hd
        exact ⟨by simp [ReviewedDelivery.recordedWindow, source0], by decide, rfl, rfl, by decide, rfl,
          ⟨rfl, rfl, rfl, ⟨0, Nat.le_refl _, by decide, by decide⟩, (fun h => by cases h),
           (fun _ _ h => by cases h), (fun h _ => absurd rfl h), (fun _ _ h => by cases h)⟩⟩
      · cases hd
        exact ⟨by simp [ReviewedDelivery.recordedWindow, source0], by decide, rfl, rfl, by decide, rfl,
          ⟨rfl, rfl, rfl, ⟨0, Nat.le_refl _, by decide, by decide⟩, (fun h => by cases h),
           (fun _ _ h => by cases h), (fun h _ => absurd rfl h), (fun _ _ h => by cases h)⟩⟩
      · cases hd
    · intro _ _ _ _ _ hP; simp [hPD, execs0] at hP
  obtain ⟨execsClean, t, hW0Pres, hP1, hP2, hOut⟩ :=
    preexisting_cleanup_bridges_joint_rework dpParams rqParams
      plan0 [] [] active0 origs0 copies0 [node0] source0 cycle0 execs0 rows0 []
      (fun _ => 1) (fun _ => 1) (fun _ => true) props0
      ops mkEntry "basis" [page0] o header actor
      (by decide) (by decide) hValid hAdmClean
  have hWave1 : isWave0Fix dpParams execs0 cycle0 1 := by
    exact ⟨rfl, rfl, by decide, by decide, by decide, by decide, rfl, Or.inl ⟨rfl, rfl, rfl⟩⟩
  exact ⟨hBlk0, execsClean, t, hW0Pres ⟨⟨1, 2, 1⟩, .inr snap⟩ (by simp [rows0]) rfl hWave1,
    hP1, hP2, hOut⟩

def audited : List Lean.Name :=
  PreExistingDispatchCleanup.audited ++ auditedProposals ++ [
    ``preExistingStep_preserves_goals,
    ``preexisting_intake_reaches_authorized_outcomes,
    ``preexisting_cleanup_bridges_joint_rework,
    ``witness_mixed_preexisting_roster_reaches_outcomes
  ]

end KanderFormal.Proofs.PreExistingDispatchProgress
