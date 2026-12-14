import KanderFormal.Proofs.ResidualProgressSafety
import KanderFormal.Proofs.ResidualProgressInvariant
import KanderFormal.Proofs.JointReviewHttpCuts

/-!
Joint multi-batch rework + cross-round `prepared` fix-dispatch unified residual
progress (`ResidualProgressJoint`), directly lifting `JointReviewProgress`,
`JointReviewReworkOps`, and `JointReviewHttpCuts` into the atomic
`NoHumanTriageStep` / `UnifiedStep` relation (PMQA-001, PMQA-002), plus concrete
full-lifecycle atomic witnesses (including prepared refusal, stale-epoch
fencing, and card-bound withdrawal decision preservation) and the combined
`allAudited` registry list.
-/
namespace KanderFormal.Proofs.ResidualProgressJoint

open KanderFormal ResidualLedger ResidualEffective CompletionEvidence ResidualLedgerModel
open WorkflowProgress WorkflowRecords JointReviewProgress JointReviewReworkOps
open ReviewedDelivery ReviewBatchClosure ReviewBatchDispositions ReviewAdvanceRounds
open ReviewCopyProgress ReviewConclusion
open ReviewBatchSchedule (Slot Action order)
open ResidualProgress ResidualProgressSafety ResidualProgressWrap ResidualProgressSuffix ResidualProgressInvariant

/-! ## Splitting any pre-delivery `JointStep` path at entry into `.delivery` -/

private theorem joint_outcomes_eq_goals {j : JointState} {gs : List Goal}
    (h : JointReviewProgress.outcomes j = some gs) :
    JointReviewProgress.goals j = gs := by
  cases j with
  | delivery b =>
    simp only [JointReviewProgress.outcomes] at h
    exact (WorkflowProgress.outcomes_eq_goals h).symm
  | _ => simp [JointReviewProgress.outcomes] at h

/-- Lift ANY pre-delivery `Path JointStep j0 jEnd` reaching `outcomes = some gs`
into an atomic residual-gated `Path NoHumanTriageStep` reaching
`cardOutcomes t = some (slots.map expectedTerminalOfSlot)`. Every pre-delivery
step lifts through `LabeledStep.stepJointPreDelivery`, and upon entering
`.delivery` via `reserveDirect` or `claimPagedUpload`,
`finish_transfer_from_consistent` enforces `requireExecAuthor` and
`stageDoneResidualsStep` atomically on every `.deliver` card with zero
human/leader residual triage. -/
theorem split_joint_path_at_delivery
    {j0 jEnd : JointState} {gs : List Goal} {slots : List MemberSlot} {l : ProjectLedger}
    (oracle : ExecAuthOracle)
    (hPre : ∀ b, j0 ≠ .delivery b)
    (p : WorkflowProgress.Path JointStep j0 jEnd)
    (hOut : JointReviewProgress.outcomes jEnd = some gs)
    (hCons : ConsistentState ⟨.jointReview j0, slots, l⟩)
    (hHolders : ∀ sl ∈ slots, sl.goal = .deliver → sl.holderClaimed = true)
    (hOracle : ∀ sl ∈ slots, sl.goal = .deliver →
      PreparedOrGrantAuthorized (nextWrapSlot sl .waiting .prepared none) .prepared oracle)
    (hSeqRoom : l.seq + (slots.map fun sl => sl.reviewDisps.length).sum < uint64Limit)
    (hNextRoom : ∀ sl ∈ slots, (cardOrInit l sl.taskID).next + sl.reviewDisps.length < uint64Limit) :
    ∃ t : UnifiedState,
      WorkflowProgress.Path NoHumanTriageStep ⟨.jointReview j0, slots, l⟩ t ∧
      cardOutcomes t = some (slots.map expectedTerminalOfSlot) := by
  induction p with
  | @nil jA =>
    cases jA with
    | delivery b => exact absurd rfl (hPre b)
    | _ => simp [JointReviewProgress.outcomes] at hOut
  | @cons jA jB jC hj pRest ih =>
    have hStepU : NoHumanTriageStep ⟨.jointReview jA, slots, l⟩ ⟨.jointReview jB, slots, l⟩ :=
      ⟨.joint, rfl, .stepJointPreDelivery hPre hj⟩
    have hConsB : ConsistentState ⟨.jointReview jB, slots, l⟩ :=
      (consistent_step (.stepJointPreDelivery hPre hj) hCons).1
    cases hJ : jB with
    | delivery bB =>
      subst hJ
      have hGoalsEq : WorkflowProgress.goals bB = gs := by
        have h1 := JointReviewProgress.path_preserves_intent pRest
        have h2 := joint_outcomes_eq_goals hOut
        exact h1.trans h2
      have hTransfer : ∃ snap, bB = .transfer gs snap :=
        match hj with
        | .deliverStep _ => absurd rfl (hPre _)
        | .reserveDirect .. => by
          simp only [WorkflowProgress.goals] at hGoalsEq
          exact ⟨GroupPushRecovery.start, by rw [hGoalsEq]⟩
        | .claimPagedUpload .. => by
          simp only [WorkflowProgress.goals] at hGoalsEq
          exact ⟨GroupPushRecovery.start, by rw [hGoalsEq]⟩
      rcases hTransfer with ⟨snap, rfl⟩
      have hExecT : ∀ i sl, slots[i]? = some sl → sl.goal = .deliver →
          SlotExecAuthorized (.jointReview (.delivery (.transfer gs snap))) i sl oracle := fun i sl hi hDel =>
        hOracle sl (List.mem_of_getElem? hi) hDel
      obtain ⟨t, pFin, hCardOut⟩ :=
        finish_transfer_from_consistent true oracle gs snap slots l hConsB hHolders hExecT hSeqRoom hNextRoom
      exact ⟨t, .cons hStepU (recorded_no_triage pFin), hCardOut⟩
    | _ =>
      subst hJ
      obtain ⟨t, pRestU, hCardOut⟩ := ih (fun _ h => by cases h) hOut hConsB
      exact ⟨t, .cons hStepU pRestU, hCardOut⟩

private theorem nonDelivery_consistent_of_goals {j1 : JointState} (j2 : JointState)
    {slots : List MemberSlot} {l : ProjectLedger}
    (hCons : ConsistentState ⟨.jointReview j1, slots, l⟩)
    (h1 : ∀ b, j1 ≠ .delivery b) (h2 : ∀ b, j2 ≠ .delivery b)
    (hGoals : JointReviewProgress.goals j2 = JointReviewProgress.goals j1) :
    ConsistentState ⟨.jointReview j2, slots, l⟩ := by
  have hCol : ∀ i, memberColOfCore (.jointReview j2) i = memberColOfCore (.jointReview j1) i := by
    intro i
    cases j1 with
    | delivery b => exact absurd rfl (h1 b)
    | _ =>
      cases j2 with
      | delivery b => exact absurd rfl (h2 b)
      | _ => simp only [memberColOfCore, hGoals]
  have hCoh : coreCoherent (.jointReview j2) := by
    cases j2 with
    | delivery b => exact absurd rfl (h2 b)
    | _ => trivial
  exact {
    goalsMatch := by simpa [FlowCore.goals, hGoals] using hCons.goalsMatch
    idsUnique := hCons.idsUnique
    coherent := hCoh
    slotCol := fun i sl hi => by rw [hCol i]; exact hCons.slotCol i sl hi
    cardValid := hCons.cardValid
    doneSync := fun i sl hi => by rw [hCol i]; exact hCons.doneSync i sl hi
    cancelSync := fun i sl hi => by rw [hCol i]; exact hCons.cancelSync i sl hi
    execSync := fun i sl hi => by
      have hEx := hCons.execSync i sl hi
      cases j1 with
      | delivery b => exact absurd rfl (h1 b)
      | _ =>
        cases j2 with
        | delivery b => exact absurd rfl (h2 b)
        | _ => exact hEx
    grantSync := fun i sl hi hg => by
      have hw := (hCons.grantSync i sl hi hg).2.2.1
      cases j1 with
      | delivery b => exact absurd rfl (h1 b)
      | _ => cases hw
  }

/-- Direct lifting of `JointReviewReworkOps.rework_ops_can_finish` into the
atomic residual-gated `NoHumanTriageStep` transition relation. -/
theorem joint_rework_ops_residual_can_finish
    (sMid : JointState) (hPre : ∀ b, sMid ≠ .delivery b)
    (ops : List ReworkOp) (oracle : ExecAuthOracle)
    (mkEntry : ReviewAdvanceRounds.Batch → ReviewBatchClosure.Entry) (basis : String)
    (pages : List DeliveryUploadPage) (o : ReviewedDelivery.Observation)
    (header : UploadHeader) (actor : UploadActor)
    (live : 0 < (JointReviewProgress.goals sMid).count .deliver)
    (hAdm : OpsAdmissible (ReworkReadyToClose mkEntry basis pages o header) ops sMid)
    (slots : List MemberSlot) (l : ProjectLedger)
    (hCons : ConsistentState ⟨.jointReview sMid, slots, l⟩)
    (hHolders : ∀ sl ∈ slots, sl.goal = .deliver → sl.holderClaimed = true)
    (hOracle : ∀ sl ∈ slots, sl.goal = .deliver →
      PreparedOrGrantAuthorized (nextWrapSlot sl .waiting .prepared none) .prepared oracle)
    (hSeqRoom : l.seq + (slots.map fun sl => sl.reviewDisps.length).sum < uint64Limit)
    (hNextRoom : ∀ sl ∈ slots, (cardOrInit l sl.taskID).next + sl.reviewDisps.length < uint64Limit) :
    ∃ t : UnifiedState,
      WorkflowProgress.Path NoHumanTriageStep ⟨.jointReview sMid, slots, l⟩ t ∧
      cardOutcomes t = some (slots.map expectedTerminalOfSlot) := by
  obtain ⟨jEnd, pJ, hOut⟩ :=
    JointReviewReworkOps.rework_ops_can_finish sMid ops mkEntry basis pages o header actor live hAdm
  exact split_joint_path_at_delivery oracle hPre pJ hOut hCons hHolders hOracle hSeqRoom hNextRoom

/-! ## PMQA-002 + PMQA-001: Two-round HTTP rework & cross-round `prepared` fix-dispatch theorem -/

private theorem write_changes_board (b : ReviewBatchDispositions.Board) (runID : Nat)
    (r : ReviewReworkProgress.Record) :
    ReviewBatchDispositions.store b runID (ReviewReworkProgress.write (ReviewBatchDispositions.ledger b runID) r) ≠ b := by
  intro hEq
  have hL := congrArg (fun bd => (ReviewBatchDispositions.ledger bd runID).records.length) hEq
  simp [ReviewBatchDispositions.store, ReviewBatchDispositions.ledger, ReviewReworkProgress.write] at hL

/-- Directly instantiates `JointReviewReworkOps.http_two_round_rework_all_cuts_can_finish`
from PURE external authorization, disposition, review-chain, and ledger facts
(ZERO pre-proved `JointStep` paths, ZERO pre-proved refusals, ZERO pre-proved
continuations). Derives on the exact constructed cross-round cuts
`(sB1, sPrep, sAcc, sExpired, sExpiredAcc)` and reclaimed/published cuts:
1. Unified prepare step (`sB1 → sPrep`) under `NoHumanTriageStep`,
2. Unified pre-acceptance closure refusal (`sPrep ↛ .schedule ...`),
   disposition-submit refusal (`sPrep ↛ submitFix`), AND **unaccepted residual
   record write refusal on the real `sPrep` cut** (`prepared_rework_blocks_residual_write`),
3. Explicit 1-step unified acceptance (`sPrep → sAcc`) and full atomic
   residual-gated delivery from BOTH `sAcc` and `sPrep` without any human/leader
   residual triage,
4. Explicit unified expiry (`sPrep → sExpired`) and non-vacuous expiry refusal
   on `sExpiredAcc` and universally for all `dpAcc` with `dpAcc.ph = 3`,
5. Atomic residual-gated delivery from both reclaimed and published post-cuts. -/
theorem http_two_round_rework_prepared_fix_dispatch_residual_progress
    (members : List String) (slot : Nat)
    (active : ReviewAdvanceRounds.Batch) (origs : Nat → Option (String × String)) (copies : Copies)
    (shared : ReviewConclusion.Node) (olderNodes : List ReviewConclusion.Node)
    (chainValid : ReviewConclusion.Chain (shared :: olderNodes))
    (c1 c2 : Correction)
    (pub1 pub2 : List (ReviewReworkProgress.Run × ReviewConclusion.Node))
    (last : slot + 1 = active.plan.count) (limit : active.plan.count ≤ active.plan.closed.length)
    (sizes : active.plan.touched.length = active.plan.closed.length) (unclosed : active.plan.closed[slot]? = some false)
    (revRoom : active.revision + 2 < 2^64) (planRoom : active.planRevision + 3 < 2^64)
    (aligned1 : active.planTarget = active.head) (prev1 : c1.change.previous = active.head)
    (diff1 : c1.change.target ≠ active.head) (valid1 : ReviewAdvanceEvidence.validCommit c1.change.target = true)
    (reason1 : ReviewAdvanceEvidence.nonblank c1.change.reason = true)
    (attr1 : ReviewAdvanceEvidence.attributed members c1.change = true) (settled1 : c1.settled active.runs = true)
    (pubMatch1 : pub1.map Prod.fst = c1.published)
    (pubValid1 : ∀ p ∈ pub1, p.2.id ≠ "" ∧ p.2.commit = c1.change.previous ∧
      ∀ prev, origs p.1.id = some prev → prev = (p.2.id, p.2.commit))
    (nextRun : ReviewConclusion.Node) (nextAssign : ReviewReworkProgress.Run)
    (nextOrigOK : ∀ prev, recordOriginals origs pub1 nextAssign.id = some prev →
      prev = (nextRun.id, nextRun.commit))
    (excludedName : String → Bool)
    (nextNamed : nextRun.id ≠ "") (nextFresh : ∀ old ∈ shared :: olderNodes, old.id ≠ nextRun.id)
    (nextLink : nextRun.previous = shared.id ∧ nextRun.reviewed = shared.commit) (sharedCommit : shared.commit ≠ "")
    (nextBinding : nextRun.batch = shared.batch ∧ nextRun.role = shared.role ∧
      nextRun.reviewer = shared.reviewer ∧ nextRun.base = shared.base)
    (nextCommit : nextRun.commit = c1.change.target) (nextCommitNonempty : nextRun.commit ≠ "") (nextPass : nextRun.success = true)
    (nextRoster : runMembers nextRun.taskIDs members excludedName = true) (nextUnique : nextRun.taskIDs.Nodup) (nextNonempty : nextRun.taskIDs ≠ [])
    (sharedRunID : Nat) (sharedNonempty : shared.taskIDs ≠ [])
    (sharedSettled : ∀ id ∈ shared.taskIDs, completeCopy (ReviewRun.enc (copies sharedRunID id)) = true)
    (nextObs : String → ReviewCopyProgress.Observation) (nextCopyReady : ∀ id ∈ nextRun.taskIDs, ReviewCopyProgress.Ready finalized (nextObs id))
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState) (rows : List SourceRow)
    (change : CycleChange) (delivCommit : String) (reviewCopy : State) (memberRow : SourceRow)
    (memberRowIn : memberRow ∈ rows) (memberRowID : memberRow.version.id = change.member)
    (uniqueMemberRow : ∀ r ∈ rows, r.version.id = change.member → r = memberRow)
    (nonemptyDelivCommit : delivCommit ≠ "") (can : change.authority.canReclaim = true)
    (listed : change.member ∈ source.memberIDs) (included : source.excluded change.member = false)
    (prev2 : c2.change.previous = c1.change.target) (diff2 : c2.change.target ≠ c1.change.target)
    (valid2 : ReviewAdvanceEvidence.validCommit c2.change.target = true) (reason2 : ReviewAdvanceEvidence.nonblank c2.change.reason = true)
    (attr2 : ReviewAdvanceEvidence.attributed members c2.change = true) (settled2 : c2.settled (nextAssign :: c1.published ++ active.runs) = true)
    (pubMatch2 : pub2.map Prod.fst = c2.published)
    (pubValid2 : ∀ p ∈ pub2, p.2.id ≠ "" ∧ p.2.commit = c2.change.previous ∧
      ∀ prev, recordOriginal (recordOriginals origs pub1) nextAssign.id (nextRun.id, nextRun.commit) p.1.id = some prev →
        prev = (p.2.id, p.2.commit))
    (clean : ReviewConclusion.Node) (cleanAssign : ReviewReworkProgress.Run)
    (cleanOrigOK : ∀ prev,
      recordOriginals (recordOriginal (recordOriginals origs pub1) nextAssign.id (nextRun.id, nextRun.commit)) pub2 cleanAssign.id = some prev →
        prev = (clean.id, clean.commit))
    (basis : String) (cleanNamed : clean.id ≠ "") (cleanFresh : ∀ old ∈ nextRun :: shared :: olderNodes, old.id ≠ clean.id)
    (cleanLink : clean.previous = nextRun.id ∧ clean.reviewed = nextRun.commit)
    (cleanBinding : clean.batch = nextRun.batch ∧ clean.role = nextRun.role ∧ clean.reviewer = nextRun.reviewer ∧ clean.base = nextRun.base)
    (cleanCommit : clean.commit = c2.change.target) (cleanValidCommit : ReviewAdvanceEvidence.validCommit clean.commit = true)
    (cleanPass : clean.success = true) (basisOK : ReviewAdvanceEvidence.nonblank basis = true)
    (cleanRoster : runMembers clean.taskIDs members excludedName = true) (cleanUnique : clean.taskIDs.Nodup) (cleanNonempty : clean.taskIDs ≠ [])
    (cleanObs : String → ReviewCopyProgress.Observation) (cleanCopyReady : ∀ id ∈ clean.taskIDs, ReviewCopyProgress.Ready finalized (cleanObs id))
    (dpParams : Params) (wFix : ReviewReworkProgress.Run → ReviewReworkProgress.Window)
    (priorFixes : List (ReviewReworkProgress.Run × ReviewReworkProgress.Pair))
    (rShared : ReviewReworkProgress.Run) (k1 : ReviewReworkProgress.Pair)
    (m1 : Nat) (rec1 : ReviewReworkProgress.Record)
    (hSharedRun : rShared ∈ c1.published ++ active.runs)
    (hK1Assigned : k1 ∈ rShared.assigned)
    (hK1Task : k1.task = m1)
    (hSharedOrig1 : recordOriginals origs pub1 rShared.id = some (shared.id, shared.commit))
    (hRec1 : ReviewReworkProgress.latest (ledger active.board rShared.id) k1 = some rec1)
    (hRec1Conf : rec1.status = .confirmed)
    (hM1Free : (execs.dispatch m1).bound = false ∨ Dispatch.Term (execs.dispatch m1))
    (hM1RmR : (execs.dispatch m1).round + 1 ≤ dpParams "maxRound")
    (hM1RmE : (if (execs.dispatch m1).bound = true then (execs.dispatch m1).epoch + 1 else 1) ≤ dpParams "maxEpoch")
    (cardRoom : ∀ task, active.board.revision task + writeBudget task active.runs [c1] + priorFixes.length +
      writeBudget task (nextAssign :: (c1.published ++ active.runs)) [c2] < 2^64)
    (priorFixValid : ∀ pk ∈ priorFixes, pk.1 ∈ c1.published ++ active.runs ∧ pk.2 ∈ pk.1.assigned ∧
      ReviewReworkProgress.Ready (wFix pk.1) pk.2 ∧
      (∃ (runNode : ReviewConclusion.Node) (col : Nat),
        recordOriginals origs pub1 pk.1.id = some (runNode.id, runNode.commit) ∧
        fixDispatchEligible c1.change.target (shared :: olderNodes) c1.change.target runNode = true ∧
        FixDispatchAvailable dpParams (execs.dispatch pk.2.task) (execs.dispatchFacts pk.2.task) (cycle pk.2.task) col) ∧
      ∀ origID origCommit,
        recordOriginal (recordOriginals (recordOriginal (recordOriginals origs pub1) nextAssign.id (nextRun.id, nextRun.commit)) pub2)
          cleanAssign.id (clean.id, clean.commit) pk.1.id = some (origID, origCommit) → ((wFix pk.1).fix pk.2).fixCommit ≠ origCommit)
    (priorFixCovers : ∀ r ∈ c1.published ++ active.runs, ∀ k ∈ r.assigned, ∀ rec,
      ReviewReworkProgress.latest (ledger active.board r.id) k = some rec →
      recordCloseReady (recordOriginal (recordOriginals (recordOriginal (recordOriginals origs pub1) nextAssign.id (nextRun.id, nextRun.commit)) pub2) cleanAssign.id (clean.id, clean.commit)) r.id k rec = false →
      (r, k) ∈ priorFixes)
    (authors1 : ∀ r ∈ c1.published ++ active.runs, ∀ k ∈ r.assigned,
      ReviewReworkProgress.latest (ledger (observedBoard active.board c1) r.id) k = none → ReviewReworkProgress.Ready (c1.window r) k)
    (authors2 : ∀ r ∈ c2.published ++ [nextAssign], ∀ k ∈ r.assigned,
      (ReviewReworkProgress.latest (ledger active.board r.id) k).any
        (recordCloseReady (recordOriginal (recordOriginals (recordOriginal (recordOriginals origs pub1) nextAssign.id (nextRun.id, nextRun.commit)) pub2) cleanAssign.id (clean.id, clean.commit)) r.id k) = false →
      ReviewReworkProgress.Ready (c2.window r) k)
    (fixesFresh1 : ∀ r ∈ c1.published ++ active.runs, ∀ k ∈ r.assigned, ∀ origID origCommit,
      recordOriginal (recordOriginals (recordOriginal (recordOriginals origs pub1) nextAssign.id (nextRun.id, nextRun.commit)) pub2)
        cleanAssign.id (clean.id, clean.commit) r.id = some (origID, origCommit) → ((c1.window r).fix k).fixCommit ≠ origCommit)
    (fixesFresh2 : ∀ r ∈ c2.published ++ (nextAssign :: c1.published ++ active.runs), ∀ k ∈ r.assigned, ∀ origID origCommit,
      recordOriginal (recordOriginals (recordOriginal (recordOriginals origs pub1) nextAssign.id (nextRun.id, nextRun.commit)) pub2)
        cleanAssign.id (clean.id, clean.commit) r.id = some (origID, origCommit) → ((c2.window r).fix k).fixCommit ≠ origCommit)
    (mkEntry : ReviewAdvanceRounds.Batch → ReviewBatchClosure.Entry) (later : List Action)
    (entryTarget : ∀ b, (mkEntry b).batch.target = b.head) (entryRev : ∀ b, (mkEntry b).batch.revision = b.revision)
    (entrySelectsAll : ∀ b, ∀ role ∈ (mkEntry b).batch.required, (mkEntry b).view.selected role = clean.id)
    (entryCleanRun : ∀ b, b.head = c2.change.target →
      ∃ vr ∈ (mkEntry b).view.runs, vr.original.id = clean.id ∧ vr.original.successful = true ∧
        vr.assignment = some cleanAssign ∧ vr.ledger = ledger b.board cleanAssign.id ∧ vr.readable = true ∧
        runConclusionReady (ledger b.board cleanAssign.id) cleanAssign clean.commit true = true ∧
        runConclusionReady (ledger b.board cleanAssign.id) cleanAssign clean.commit false = true)
    (entryPriorViews : ∀ (b : ReviewAdvanceRounds.Batch), ∀ r ∈ b.runs,
      r ∈ c2.published ++ (nextAssign :: c1.published ++ active.runs) →
      ReviewReworkProgress.dispositionsPresent (ledger b.board r.id) r = true →
      ∃ origID origCommit : String,
        recordOriginal (recordOriginals (recordOriginal (recordOriginals origs pub1) nextAssign.id (nextRun.id, nextRun.commit)) pub2)
          cleanAssign.id (clean.id, clean.commit) r.id = some (origID, origCommit) ∧
      ∃ vr ∈ (mkEntry {b with runs := cleanAssign :: b.runs}).view.runs,
        vr.original.id = origID ∧ vr.assignment = some r ∧ vr.ledger = ledger b.board r.id ∧ vr.readable = true)
    (history : ReviewBatchSchedule.History source.excluded rs)
    (inputs : ∀ b, ReviewBatchSchedule.Inputs source.excluded rs (Action.close (mkEntry b) :: later))
    (p : Plan) (count : p.count = rs.length + 1 + later.length) (nonempty : 0 < p.count)
    (slotsP : p.closed = ReviewBatchSchedule.layout rs (later.length + 1)) (representable : p.closed.length < 2^32)
    (debts : ∀ b, ∀ s ∈ order rs (Action.close (mkEntry b) :: later), ReviewBatchSchedule.WithdrawalsSettled source.excluded s)
    (ready : ∀ b, p.sealed = false → CanSeal (recordedWindow (rebindMembers source [change])
      (order rs (Action.close (mkEntry b) :: later)) (updateCycle cycle change.member change.newCycle)))
    (pages : List DeliveryUploadPage) (o : ReviewedDelivery.Observation) (header : UploadHeader) (actor : UploadActor)
    (headerCommit : header.commit = o.target)
    (target : ∀ b, effectiveTarget source (order rs (Action.close (mkEntry b) :: later)) = some o.target)
    (roster : (applyReclaimedDelivery (bumpRowRevision (advanceRowVersion rows change.member) change.member) change.member
      (memberRow.version.revision + 3) (snapshotFromRecord (reclaimedPubRecord change memberRow delivCommit) reviewCopy)).map (fun r => r.version.id) = source.peers.map Peer.id)
    (versions : ∀ r ∈ applyReclaimedDelivery (bumpRowRevision (advanceRowVersion rows change.member) change.member) change.member
      (memberRow.version.revision + 3) (snapshotFromRecord (reclaimedPubRecord change memberRow delivCommit) reviewCopy),
      o.revision r.version.id = r.version.revision ∧ o.generation r.version.id = r.version.generation)
    (withdrawn : ∀ r ∈ applyReclaimedDelivery (bumpRowRevision (advanceRowVersion rows change.member) change.member) change.member
      (memberRow.version.revision + 3) (snapshotFromRecord (reclaimedPubRecord change memberRow delivCommit) reviewCopy),
      ∀ c, r.member = .inl c → source.excluded r.version.id = true)
    (memberStanding : ∀ b, ∀ r ∈ applyReclaimedDelivery (bumpRowRevision (advanceRowVersion rows change.member) change.member) change.member
      (memberRow.version.revision + 3) (snapshotFromRecord (reclaimedPubRecord change memberRow delivCommit) reviewCopy),
      ∀ d, r.member = .inr d → Standing p.count (recordedWindow (rebindMembers source [change])
        (order rs (Action.close (mkEntry b) :: later)) (updateCycle cycle change.member change.newCycle)) r d)
    (live : 0 < (rows.map SourceRow.goal).count .deliver)
    (publishedOK : publishedPagesMatch (updateOpt (updateOpt execs.publishedDelivery change.member none) change.member
      (some (reclaimedPubRecord change memberRow delivCommit))) pages)
    (frozen : pages.flatMap (fun page => page.members.map fun m => (m.version, m.goal)) =
      (applyReclaimedDelivery (bumpRowRevision (advanceRowVersion rows change.member) change.member) change.member
        (memberRow.version.revision + 3) (snapshotFromRecord (reclaimedPubRecord change memberRow delivCommit) reviewCopy)).map fun r => (r.version, r.goal))
    (ordered : DeliveryOrdered pages)
    (memberSlots : List MemberSlot) (l : ProjectLedger) (oracle : ExecAuthOracle)
    (hCons0 : ConsistentState ⟨.jointReview (.rework p rs later active origs copies (shared :: olderNodes) source cycle execs rows []), memberSlots, l⟩)
    (hHolders : ∀ sl ∈ memberSlots, sl.goal = .deliver → sl.holderClaimed = true)
    (hOracle : ∀ sl ∈ memberSlots, sl.goal = .deliver →
      PreparedOrGrantAuthorized (nextWrapSlot sl .waiting .prepared none) .prepared oracle)
    (hSeqRoom : l.seq + (memberSlots.map fun sl => sl.reviewDisps.length).sum < uint64Limit)
    (hNextRoom : ∀ sl ∈ memberSlots, (cardOrInit l sl.taskID).next + sl.reviewDisps.length < uint64Limit) :
    let origs1 := recordOriginals origs pub1
    let origs1' := recordOriginal origs1 nextAssign.id (nextRun.id, nextRun.commit)
    let nextCycle := updateCycle cycle change.member change.newCycle
    let reclExecs : ReworkExecState := {execs with
      claimExec := updateCycle execs.claimExec change.member change.newExecutionID
      publishedDelivery := updateOpt execs.publishedDelivery change.member none}
    let pubExecs : ReworkExecState := {reclExecs with
      publishedDelivery := updateOpt reclExecs.publishedDelivery change.member (some (reclaimedPubRecord change memberRow delivCommit))}
    let reclaimedRows := advanceRowVersion rows change.member
    let pubRows := bumpRowRevision reclaimedRows change.member
    let expectedOuts := memberSlots.map expectedTerminalOfSlot
    fixDispatchEligible c1.change.target (shared :: olderNodes) c1.change.previous shared = false ∧
    (rShared, k1) ∈ priorFixes ∧
    (∃ t, WorkflowProgress.Path NoHumanTriageStep
        ⟨.jointReview (.rework p rs later active origs copies (shared :: olderNodes) source cycle execs rows []), memberSlots, l⟩ t ∧
      cardOutcomes t = some expectedOuts) ∧
    (∀ (t1 : ReviewBatchDispositions.Board),
      ReviewBatchDispositions.AdvanceProduced (fun _ _ _ => true) c1.window
        (c1.published ++ active.runs) (observedBoard active.board c1) t1 →
      let b1 := nextBatch active c1 slot t1
      let b1' := {b1 with board := applyFixes wFix b1.board priorFixes, runs := nextAssign :: b1.runs}
      let sB1 : JointState :=
        .rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle execs rows []
      let dpP : Dispatch.Dp :=
        ⟨(execs.dispatch m1).round + 1,
          if (execs.dispatch m1).bound = true then (execs.dispatch m1).epoch + 1 else 1,
          true, 1, 0, false, false, false, false, false⟩
      let prepExecs : ReworkExecState :=
        {execs with
          dispatch := updateDp execs.dispatch m1 dpP
          dispatchFacts := updateDispatchFacts execs.dispatchFacts m1 ⟨true, cycle m1, true⟩}
      let sPrep : JointState :=
        .rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle prepExecs rows []
      let dpPAcc : Dispatch.Dp := {dpP with ph := 3, racc := true}
      let sAcc : JointState :=
        .rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle
          {prepExecs with dispatch := updateDp prepExecs.dispatch m1 dpPAcc} rows []
      let expExecs : ReworkExecState :=
        {prepExecs with
          dispatchFacts := updateDispatchFacts prepExecs.dispatchFacts m1
            {prepExecs.dispatchFacts m1 with beforeDeadline := false}}
      let sExpired : JointState :=
        .rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle expExecs rows []
      let sExpiredAcc : JointState :=
        .rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle
          {expExecs with dispatch := updateDp expExecs.dispatch m1 dpPAcc} rows []
      ReviewReworkProgress.latest (ledger b1.board rShared.id) k1 = some rec1 ∧
      (∃ t, WorkflowProgress.Path NoHumanTriageStep ⟨.jointReview sB1, memberSlots, l⟩ t ∧ cardOutcomes t = some expectedOuts) ∧
      (∀ col1 : Nat, col1 < 2 → NoHumanTriageStep ⟨.jointReview sB1, memberSlots, l⟩ ⟨.jointReview sPrep, memberSlots, l⟩) ∧
      (∀ e, ¬ UnifiedStep ⟨.jointReview sPrep, memberSlots, l⟩
        ⟨.jointReview (.schedule p rs (Action.close e :: later) source cycle prepExecs.publishedDelivery rows), memberSlots, l⟩) ∧
      (∀ orig1 : ReviewReworkProgress.Record, orig1.pair = k1 →
        ¬ UnifiedStep ⟨.jointReview sPrep, memberSlots, l⟩
          ⟨.jointReview (.rework p rs later {b1 with board := store b1.board rShared.id (ReviewReworkProgress.write (ledger b1.board rShared.id) orig1)}
            origs1 copies (shared :: olderNodes) source cycle prepExecs rows []), memberSlots, l⟩) ∧
      (∀ (i : Nat) (sl : MemberSlot) (r : SourceRow) (l' : ProjectLedger),
        memberSlots[i]? = some sl → rows[i]? = some r → r.version.id = m1 →
        (l'.cards sl.taskID).map (fun c => (c.recorded, c.items)) ≠
        (l.cards sl.taskID).map (fun c => (c.recorded, c.items)) →
        ¬ UnifiedStep ⟨.jointReview sPrep, memberSlots, l⟩ ⟨.jointReview sPrep, memberSlots, l'⟩) ∧
      NoHumanTriageStep ⟨.jointReview sPrep, memberSlots, l⟩ ⟨.jointReview sAcc, memberSlots, l⟩ ∧
      (∃ t, WorkflowProgress.Path NoHumanTriageStep ⟨.jointReview sAcc, memberSlots, l⟩ t ∧ cardOutcomes t = some expectedOuts) ∧
      (∃ t, WorkflowProgress.Path NoHumanTriageStep ⟨.jointReview sPrep, memberSlots, l⟩ t ∧ cardOutcomes t = some expectedOuts) ∧
      NoHumanTriageStep ⟨.jointReview sPrep, memberSlots, l⟩ ⟨.jointReview sExpired, memberSlots, l⟩ ∧
      ¬ UnifiedStep ⟨.jointReview sExpired, memberSlots, l⟩ ⟨.jointReview sExpiredAcc, memberSlots, l⟩ ∧
      (∀ dpAcc : Dispatch.Dp, dpAcc.ph = 3 →
        ¬ UnifiedStep ⟨.jointReview sExpired, memberSlots, l⟩
          ⟨.jointReview (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle
            {expExecs with dispatch := updateDp expExecs.dispatch m1 dpAcc} rows []), memberSlots, l⟩) ∧
      (∀ nextTable : ReviewCopyProgress.Table,
        (∀ id ∈ nextRun.taskIDs, completeCopy (ReviewRun.enc (nextTable id)) = true) →
        let copies1 := saveCopies copies nextAssign.id nextTable
        (∃ t, WorkflowProgress.Path NoHumanTriageStep
            ⟨.jointReview (.rework p rs later b1' origs1' copies1 (nextRun :: shared :: olderNodes) source nextCycle reclExecs reclaimedRows [change]), memberSlots, l⟩ t ∧
          cardOutcomes t = some expectedOuts) ∧
        (∃ t, WorkflowProgress.Path NoHumanTriageStep
            ⟨.jointReview (.rework p rs later b1' origs1' copies1 (nextRun :: shared :: olderNodes) source nextCycle pubExecs pubRows [change]), memberSlots, l⟩ t ∧
          cardOutcomes t = some expectedOuts))) := by
  obtain ⟨hInelig, hMem, ⟨jEnd0, pJ0, hOut0⟩, hCuts⟩ :=
    JointReviewReworkOps.http_two_round_rework_all_cuts_can_finish
      members slot active origs copies shared olderNodes chainValid c1 c2 pub1 pub2
      last limit sizes unclosed revRoom planRoom aligned1 prev1 diff1 valid1 reason1 attr1 settled1
      pubMatch1 pubValid1 nextRun nextAssign nextOrigOK excludedName nextNamed nextFresh nextLink sharedCommit
      nextBinding nextCommit nextCommitNonempty nextPass nextRoster nextUnique nextNonempty sharedRunID
      sharedNonempty sharedSettled nextObs nextCopyReady source cycle execs rows change delivCommit reviewCopy
      memberRow memberRowIn memberRowID uniqueMemberRow nonemptyDelivCommit can listed included
      prev2 diff2 valid2 reason2 attr2 settled2 pubMatch2 pubValid2 clean cleanAssign cleanOrigOK
      basis cleanNamed cleanFresh cleanLink cleanBinding cleanCommit cleanValidCommit cleanPass basisOK
      cleanRoster cleanUnique cleanNonempty cleanObs cleanCopyReady dpParams wFix priorFixes rShared k1
      m1 rec1 hSharedRun hK1Assigned hK1Task hSharedOrig1 hRec1 hRec1Conf hM1Free hM1RmR hM1RmE cardRoom
      priorFixValid priorFixCovers authors1 authors2 fixesFresh1 fixesFresh2 mkEntry later entryTarget entryRev
      entrySelectsAll entryCleanRun entryPriorViews history inputs p count nonempty slotsP representable
      debts ready pages o header actor headerCommit target roster versions withdrawn memberStanding live
      publishedOK frozen ordered
  refine ⟨hInelig, hMem,
    split_joint_path_at_delivery oracle (fun _ h => by cases h) pJ0 hOut0 hCons0 hHolders hOracle hSeqRoom hNextRoom,
    fun t1 hProd1 => ?_⟩
  obtain ⟨hLatestB1, ⟨jB1End, pB1, hOutB1⟩, hStepPrep, hBlockClose, hBlockSub, hStepAcc,
    ⟨jAccEnd, pAcc, hOutAcc⟩, ⟨jPrepEnd, pPrep, hOutPrep⟩, hStepExp, hExpAccNo, hExpAllNo, hReclPub⟩ :=
    hCuts t1 hProd1
  let b1 := nextBatch active c1 slot t1
  let origs1 := recordOriginals origs pub1
  let sB1 : JointState := .rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle execs rows []
  let dpP : Dispatch.Dp :=
    ⟨(execs.dispatch m1).round + 1,
      if (execs.dispatch m1).bound = true then (execs.dispatch m1).epoch + 1 else 1,
      true, 1, 0, false, false, false, false, false⟩
  let prepExecs : ReworkExecState :=
    {execs with
      dispatch := updateDp execs.dispatch m1 dpP
      dispatchFacts := updateDispatchFacts execs.dispatchFacts m1 ⟨true, cycle m1, true⟩}
  let sPrep : JointState := .rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle prepExecs rows []
  let dpPAcc : Dispatch.Dp := {dpP with ph := 3, racc := true}
  let sAcc : JointState :=
    .rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle
      {prepExecs with dispatch := updateDp prepExecs.dispatch m1 dpPAcc} rows []
  have hConsB1 := nonDelivery_consistent_of_goals sB1 hCons0 (fun _ h => by cases h) (fun _ h => JointState.noConfusion h) rfl
  have hConsPrep := nonDelivery_consistent_of_goals sPrep hCons0 (fun _ h => by cases h) (fun _ h => JointState.noConfusion h) rfl
  have hConsAcc := nonDelivery_consistent_of_goals sAcc hCons0 (fun _ h => by cases h) (fun _ h => JointState.noConfusion h) rfl
  refine ⟨hLatestB1,
    split_joint_path_at_delivery oracle (fun _ h => by cases h) pB1 hOutB1 hConsB1 hHolders hOracle hSeqRoom hNextRoom,
    fun col1 hCol1 => ⟨.joint, rfl, .stepJointPreDelivery (fun _ h => by cases h) (hStepPrep col1 hCol1)⟩,
    fun e => not_joint_pre_delivery_step_refused (fun _ h => by cases h) (by intro h; cases h) (hBlockClose e),
    fun orig1 hPair => not_joint_pre_delivery_step_refused (fun _ h => by cases h) (by
      intro hEq; injection hEq with _ _ _ hBatch
      have hBd := congrArg ReviewAdvanceRounds.Batch.board hBatch
      exact write_changes_board b1.board rShared.id orig1 hBd.symm)
      (hBlockSub orig1 hPair),
    fun i sl r l' hAt hRow hRid hChg =>
      prepared_rework_blocks_residual_write p rs later b1 origs1 copies (shared :: olderNodes) source cycle
        prepExecs rows [] memberSlots l l' i sl r hAt hRow hCons0.idsUnique
        (by simp [prepExecs, updateDp, hRid, dpP]) (by simp [prepExecs, updateDp, hRid, dpP]) hChg,
    ⟨.joint, rfl, .stepJointPreDelivery (fun _ h => by cases h) hStepAcc⟩,
    split_joint_path_at_delivery oracle (fun _ h => by cases h) pAcc hOutAcc hConsAcc hHolders hOracle hSeqRoom hNextRoom,
    split_joint_path_at_delivery oracle (fun _ h => by cases h) pPrep hOutPrep hConsPrep hHolders hOracle hSeqRoom hNextRoom,
    ⟨.joint, rfl, .stepJointPreDelivery (fun _ h => by cases h) hStepExp⟩,
    not_joint_pre_delivery_step_refused (fun _ h => by cases h) (by
      intro hEq; injection hEq with _ _ _ _ _ _ _ _ _ hEx
      have hPh := congrArg (fun ex => (ex.dispatch m1).ph) hEx
      simp [updateDp] at hPh) hExpAccNo,
    fun dpAcc hPh3 => not_joint_pre_delivery_step_refused (fun _ h => by cases h) (by
      intro hEq; injection hEq with _ _ _ _ _ _ _ _ _ hEx
      have hPh := congrArg (fun ex => (ex.dispatch m1).ph) hEx
      simp [updateDp, hPh3] at hPh) (hExpAllNo dpAcc hPh3),
    fun nextTable hNextSettled => ?_⟩
  obtain ⟨⟨jReclEnd, pRecl, hOutRecl⟩, ⟨jPubEnd, pPub, hOutPub⟩⟩ := hReclPub nextTable hNextSettled
  have hReclGoals : (advanceRowVersion rows change.member).map SourceRow.goal = rows.map SourceRow.goal :=
    advanceRowVersion_goals rows change.member
  have hPubGoals : (bumpRowRevision (advanceRowVersion rows change.member) change.member).map SourceRow.goal = rows.map SourceRow.goal :=
    (bumpRowRevision_goals (advanceRowVersion rows change.member) change.member).trans hReclGoals
  let b1' := {b1 with board := applyFixes wFix b1.board priorFixes, runs := nextAssign :: b1.runs}
  let origs1' := recordOriginal origs1 nextAssign.id (nextRun.id, nextRun.commit)
  let copies1 := saveCopies copies nextAssign.id nextTable
  let nextCycle := updateCycle cycle change.member change.newCycle
  let reclExecs : ReworkExecState := {execs with
    claimExec := updateCycle execs.claimExec change.member change.newExecutionID
    publishedDelivery := updateOpt execs.publishedDelivery change.member none}
  let pubExecs : ReworkExecState := {reclExecs with
    publishedDelivery := updateOpt reclExecs.publishedDelivery change.member (some (reclaimedPubRecord change memberRow delivCommit))}
  let jRecl : JointState := .rework p rs later b1' origs1' copies1 (nextRun :: shared :: olderNodes) source nextCycle reclExecs (advanceRowVersion rows change.member) [change]
  let jPub : JointState := .rework p rs later b1' origs1' copies1 (nextRun :: shared :: olderNodes) source nextCycle pubExecs (bumpRowRevision (advanceRowVersion rows change.member) change.member) [change]
  have hConsRecl := nonDelivery_consistent_of_goals jRecl hCons0 (fun _ h => by cases h) (fun _ h => JointState.noConfusion h) hReclGoals
  have hConsPub := nonDelivery_consistent_of_goals jPub hCons0 (fun _ h => by cases h) (fun _ h => JointState.noConfusion h) hPubGoals
  exact ⟨split_joint_path_at_delivery oracle (fun _ h => by cases h) pRecl hOutRecl hConsRecl hHolders hOracle hSeqRoom hNextRoom,
         split_joint_path_at_delivery oracle (fun _ h => by cases h) pPub hOutPub hConsPub hHolders hOracle hSeqRoom hNextRoom⟩

/-! ## Concrete full-lifecycle atomic witnesses -/

private def cf11 : CallerExecFact := ⟨"T1", ⟨1, 1⟩, true, true⟩
private def cf12 : CallerExecFact := ⟨"T1", ⟨1, 2⟩, true, true⟩
private def cf12NoRec : CallerExecFact := ⟨"T1", ⟨1, 2⟩, false, true⟩
private def cfT2_11 : CallerExecFact := ⟨"T2", ⟨1, 1⟩, true, true⟩

private def w1Slot : MemberSlot := ⟨"T1", "G1", .deliver, true, [], true, true, 1, 1, some cf11, false, false, none, none⟩
private def w1SlotDone : MemberSlot := { w1Slot with doneCommitted := true, execBound := false, execAuth := none, wrapUpGrantActive := false }
private def w1L0 : ProjectLedger := ⟨some "2026-12-09T00:00:00Z", 0,
  (fun tid => if tid == "T1" then some .working else if tid == "T2" then some .working else none),
  (fun _ => none), []⟩
private def w1It1 : LedgerItem := ⟨"T1.001", "T1", "G1", .record, 3, "", "", "", "agent", false, 1⟩
private def w1C1 : CardLedger := ⟨"T1", 2, true, [w1It1], []⟩
private def w1L1 : ProjectLedger := { w1L0 with seq := 1, cards := updateMap w1L0.cards "T1" (some w1C1), taskIndex := ["T1"] }
private def w1PropEntry : TriageInput := ⟨"T1", "T1.001", 1, "T2", "T2", "covered by T2", false⟩
private def w1PropRec : LedgerTriage := ⟨"rec-2", "T1.001", 1, "T2", "covered by T2", "agent-1", 1, "", none, 2⟩
private def w1L2 : ProjectLedger := { w1L1 with seq := 2, cards := updateMap w1L1.cards "T1" (some { w1C1 with triage := [w1PropRec] }) }
private def w1LDone : ProjectLedger := { w1L2 with boardCards := updateMap w1L2.boardCards "T1" (some .done) }
private def w1AccRec : LedgerTriage := ⟨"rec-3", "T1.001", 1, "T2", "covered by T2", "human-1", 2, "", some "rec-2", 3⟩
private def w1LFinal : ProjectLedger := { w1LDone with seq := 3, cards := updateMap w1LDone.cards "T1" (some { w1C1 with triage := [w1PropRec, w1AccRec] }) }

private theorem w1_rec : recordResidualsStep w1L0 "T1" "G1" false false [3] = some (w1L1, [w1It1]) := rfl
private theorem w1_prop : triageBatchStep w1L1 1 "agent-1" "" true false false [w1PropEntry] = some (w1L2, [w1PropRec]) := rfl
private theorem w1_stage : stageDoneResidualsStep w1L2 "T1" "G1" true w1L2.activation.isSome false [] = some w1L2 := rfl
private theorem w1_acc : acceptProposalsStep w1LDone 2 "human-1" "" true false false [] none (fun r => r) (fun _ => false) = some (w1LFinal, [w1AccRec]) := rfl

/-- Witness 1: Active ledger + unrecorded `.wrap [some .accepted]` card with
external `CallerExecFact ⟨⟨1, 1⟩, true, true⟩` →
1. `missing_record_blocks_wrap_done_step` refuses `move done`;
2. `recordOrdinary` consumes `w1Slot.execAuth` and records `T1.001`;
3. `proposeTriage` writes agent proposal `covered` (1) while `decisionView` stays `open` (0);
4. `completeWrapMember` consumes `w1Slot.execAuth` and atomically commits `.done` WITHOUT human/leader triage;
5. AFTER completion, `acceptProposalsHuman` settles `T1.001` to `covered` (1). -/
theorem deliver_with_pending_proposal_completes_then_human_decides :
    let s0 : UnifiedState := ⟨.singleBatch (.wrap [some .accepted]), [w1Slot], w1L0⟩
    (∀ slots' l', ¬ UnifiedStep s0 ⟨.singleBatch (.wrap [some .done]), slots', l'⟩) ∧
    (∃ sProp sDone sFinal,
      WorkflowProgress.Path NoHumanTriageStep s0 sProp ∧
      decisionView sProp "T1" "T1.001" = some 0 ∧
      (proposalView sProp "T1" "T1.001").isSome = true ∧
      NoHumanTriageStep sProp sDone ∧
      cardOutcomes sDone = some [.done] ∧
      decisionView sDone "T1" "T1.001" = some 0 ∧
      UnifiedStep sDone sFinal ∧
      decisionView sFinal "T1" "T1.001" = some 1) := by
  let s0 : UnifiedState := ⟨.singleBatch (.wrap [some .accepted]), [w1Slot], w1L0⟩
  let s1 : UnifiedState := ⟨.singleBatch (.wrap [some .accepted]), [w1Slot], w1L1⟩
  let sProp : UnifiedState := ⟨.singleBatch (.wrap [some .accepted]), [w1Slot], w1L2⟩
  let sDone : UnifiedState := ⟨.singleBatch (.wrap [some .done]), [w1SlotDone], w1LDone⟩
  let sFinal : UnifiedState := ⟨.singleBatch (.wrap [some .done]), [w1SlotDone], w1LFinal⟩
  have hEx1 : requireExecAuthor (execDpOf (.singleBatch (.wrap [some .accepted])) 0 w1Slot) cf11.auth cf11.hasReceipt cf11.beforeDeadline := by
    rw [requireExecAuthor_iff]; exact Or.inr ⟨⟨rfl, by decide, by decide, rfl, rfl⟩, rfl, rfl⟩
  have hS1 : NoHumanTriageStep s0 s1 :=
    ⟨.recordOrdinary, rfl, .recordOrdinary (before := []) (after := []) cf11 false [3]
      rfl rfl rfl rfl rfl (Or.inl rfl) rfl rfl hEx1 w1_rec⟩
  have hS2 : NoHumanTriageStep s1 sProp := ⟨.proposeTriage, rfl, .proposeTriage "agent-1" [w1PropEntry] w1_prop⟩
  have hS3 : NoHumanTriageStep sProp sDone :=
    ⟨.completeWrap, rfl, .completeWrapMember (before := []) (after := []) (bs := []) (as := [])
      cf11 (Or.inl rfl) rfl rfl rfl rfl rfl rfl hEx1 WorkflowRecords.wrap_checked.2.2.1 w1_stage⟩
  have hS4 : UnifiedStep sDone sFinal :=
    ⟨.acceptHuman, .acceptProposalsHuman "human-1" [] none (fun r => r) (fun _ => false) rfl w1_acc⟩
  have hOutDone : cardOutcomes sDone = some [.done] := by
    have hw : WorkflowProgress.outcomes (.wrap [some .done]) = some [.deliver] := by decide
    simp [cardOutcomes, FlowCore.outcomes, sDone, hw, w1SlotDone, w1Slot]
  refine ⟨missing_record_blocks_wrap_done_step (.singleBatch (.wrap [some .accepted])) [] [] [] [] w1Slot w1L0
      (Or.inl rfl) rfl rfl rfl trivial,
    sProp, sDone, sFinal, .cons hS1 (.cons hS2 (.nil _)), rfl, rfl, hS3, hOutDone, rfl, hS4, rfl⟩

private def freshExit : WrapUpExitFact := ⟨"T1", 1, 1, 0, "", true, true, true, true, true, true, true, false, true⟩
private def staleExit : WrapUpExitFact := { freshExit with recent := false }
private def aliveExit : WrapUpExitFact := { freshExit with exitIdx := 2 }
private def grantMissingExit : WrapUpGrantFact := ⟨"T1", 1, 1, true, true, "coord", "wrap-up", true, none, true⟩
private def grantStaleExit : WrapUpGrantFact := ⟨"T1", 1, 1, true, true, "coord", "wrap-up", true, some staleExit, true⟩
private def grantAliveExit : WrapUpGrantFact := ⟨"T1", 1, 1, true, true, "coord", "wrap-up", true, some aliveExit, true⟩
private def grantFreshFact : WrapUpGrantFact := ⟨"T1", 1, 1, true, true, "coord", "wrap-up", true, some freshExit, true⟩

private def w2Slot : MemberSlot := ⟨"T1", "G1", .deliver, true, [], true, false, 0, 0, none, false, false, none, none⟩
private def w2SlotP1 : MemberSlot := nextWrapSlot w2Slot .waiting .prepared none
private def w2SlotGr : MemberSlot := { w2SlotP1 with execEpoch := 2, execAuth := none, wrapUpGrantActive := true }
private def w2SlotGrNoAuth : MemberSlot := nextWrapSlot w2SlotGr .prepared .accepted none
private def w2SlotGrStaleAuth : MemberSlot := nextWrapSlot w2SlotGr .prepared .accepted (some cf11)
private def w2SlotGrNoRec : MemberSlot := nextWrapSlot w2SlotGr .prepared .accepted (some cf12NoRec)
private def w2SlotGrAcc2 : MemberSlot := nextWrapSlot w2SlotGr .prepared .accepted (some cf12)
private def w2SlotDone : MemberSlot := { w2SlotGrAcc2 with doneCommitted := true, execBound := false, execAuth := none, wrapUpGrantActive := false }
private def w2LInit : ProjectLedger := ⟨some "2026-12-09T00:00:00Z", 0,
  (fun tid => if tid == "T1" then some .review else none), (fun _ => none), []⟩
private def w2It1 : LedgerItem := ⟨"T1.001", "T1", "G1", .record, 3, "", "", "", "agent", false, 1⟩
private def w2It2 : LedgerItem := ⟨"T1.002", "T1", "G1", .record, 2, "", "", "", "agent", false, 2⟩
private def w2C1 : CardLedger := ⟨"T1", 2, true, [w2It1], []⟩
private def w2LRec : ProjectLedger := { w2LInit with seq := 1, cards := updateMap w2LInit.cards "T1" (some w2C1), taskIndex := ["T1"] }
private def w2LPrep : ProjectLedger := { w2LRec with boardCards := updateMap w2LRec.boardCards "T1" (some .review) }
private def w2LGrantPrep : ProjectLedger := { w2LPrep with boardCards := updateMap w2LPrep.boardCards "T1" (some .review) }
private def w2LGrantAcc : ProjectLedger := { w2LGrantPrep with boardCards := updateMap w2LGrantPrep.boardCards "T1" (some .working) }
private def w2LNone : ProjectLedger := { w2LGrantAcc with cards := updateMap w2LGrantAcc.cards "T1" (some w2C1), taskIndex := ["T1"] }
private def w2C2 : CardLedger := ⟨"T1", 3, true, [w2It1, w2It2], []⟩
private def w2LApp : ProjectLedger := { w2LNone with seq := 2, cards := updateMap w2LNone.cards "T1" (some w2C2), taskIndex := ["T1"] }
private def w2LDone : ProjectLedger := { w2LApp with boardCards := updateMap w2LApp.boardCards "T1" (some .done) }

private theorem w2_r0 : recordResidualsStep w2LInit "T1" "G1" false false [3] = some (w2LRec, [w2It1]) := rfl
private theorem w2_none : recordResidualsStep w2LGrantAcc "T1" "G1" true true [] = some (w2LNone, [w2It1]) := rfl
private theorem w2_app : recordResidualsStep w2LNone "T1" "G1" true false [2] = some (w2LApp, [w2It1, w2It2]) := rfl
private theorem w2_stage : stageDoneResidualsStep w2LApp "T1" "G1" true w2LApp.activation.isSome false [] = some w2LApp := rfl

/-- Witness 2 (PMQA-001): Exact production wrap-up grant sequence
(`cmd/kander/residual_progress_e2e_test.go:534-554`, `internal/server/dispatches.go:13-21,102-106`,
`internal/board/dispatch_wrapup.go:191-224`):
1. Starts at `.waiting` with `execAuth = none` and NO pre-stored exit evidence;
   grant cannot activate in `.waiting` (`wrapup_grant_requires_wrap_window`);
2. `.waiting → .prepared` binds `(round=1, epoch=1)` with `execAuth = none`
   (old epoch `1` is NEVER accepted);
3. Directly on `.prepared`, missing exit (`exit = none`), stale/expired exit
   (`recent = false`), and alive session (`exitIdx = 2`) ALL refuse
   `LabeledStep (.authorizeGrant ⟨1, 1⟩ fact)` (`missing_or_stale_exit_blocks_wrapup_grant`);
4. Coordinator collects fresh `grantFreshFact` AFTER `.prepared` and invokes
   `authorizeWrapUpGrant` directly on `.prepared` (using holder claim + `(1, 1)`),
   bumping `execEpoch` to `2` and setting `wrapUpGrantActive = true`;
5. Residual writes on `.prepared` remain REFUSED (`prepared_wrap_blocks_residual_write`);
6. On `.accepted` at epoch `2`, missing credential (`execAuth = none`), stale
   epoch-1 (`cf11`), and missing accept receipt (`cf12NoRec`) ALL block EVERY
   `UnifiedStep` residual write AND `.done` (`missing_or_invalid_exec_auth_blocks_wrap_actions`);
7. Accepting epoch `2` (`some cf12`) preserves `T1.001` on `--none`, appends
   `T1.002`, and atomically completes `.done` without human triage. -/
theorem wrapup_grant_none_and_append_complete_without_triage :
    recordResidualsStep w2LInit "T1" "G1" false false [3] = some (w2LRec, [w2It1]) ∧
    (∀ auth fact, ¬ ∃ (core' : FlowCore) (sl' : MemberSlot) (l' : ProjectLedger),
      sl'.wrapUpGrantActive = true ∧ w2Slot.wrapUpGrantActive = false ∧
      LabeledStep (.authorizeGrant auth fact) ⟨.singleBatch (.wrap [some .waiting]), [w2Slot], w2LRec⟩
        ⟨core', [sl'], l'⟩) ∧
    (∀ t, ¬ LabeledStep (.authorizeGrant ⟨1, 1⟩ grantMissingExit) ⟨.singleBatch (.wrap [some .prepared]), [w2SlotP1], w2LPrep⟩ t) ∧
    (∀ t, ¬ LabeledStep (.authorizeGrant ⟨1, 1⟩ grantStaleExit) ⟨.singleBatch (.wrap [some .prepared]), [w2SlotP1], w2LPrep⟩ t) ∧
    (∀ t, ¬ LabeledStep (.authorizeGrant ⟨1, 1⟩ grantAliveExit) ⟨.singleBatch (.wrap [some .prepared]), [w2SlotP1], w2LPrep⟩ t) ∧
    (∀ l', (l'.cards "T1").map (fun c => (c.recorded, c.items)) ≠
           (w2LGrantPrep.cards "T1").map (fun c => (c.recorded, c.items)) →
      ¬ UnifiedStep ⟨.singleBatch (.wrap [some .prepared]), [w2SlotGr], w2LGrantPrep⟩
          ⟨.singleBatch (.wrap [some .prepared]), [w2SlotGr], l'⟩) ∧
    ((∀ l', (l'.cards "T1").map (fun c => (c.recorded, c.items)) ≠
            (w2LGrantAcc.cards "T1").map (fun c => (c.recorded, c.items)) →
        ¬ UnifiedStep ⟨.singleBatch (.wrap [some .accepted]), [w2SlotGrNoAuth], w2LGrantAcc⟩
            ⟨.singleBatch (.wrap [some .accepted]), [w2SlotGrNoAuth], l'⟩) ∧
     (∀ slots' l',
        ¬ UnifiedStep ⟨.singleBatch (.wrap [some .accepted]), [w2SlotGrNoAuth], w2LGrantAcc⟩
            ⟨.singleBatch (.wrap [some .done]), slots', l'⟩)) ∧
    ((∀ l', (l'.cards "T1").map (fun c => (c.recorded, c.items)) ≠
            (w2LGrantAcc.cards "T1").map (fun c => (c.recorded, c.items)) →
        ¬ UnifiedStep ⟨.singleBatch (.wrap [some .accepted]), [w2SlotGrStaleAuth], w2LGrantAcc⟩
            ⟨.singleBatch (.wrap [some .accepted]), [w2SlotGrStaleAuth], l'⟩) ∧
     (∀ slots' l',
        ¬ UnifiedStep ⟨.singleBatch (.wrap [some .accepted]), [w2SlotGrStaleAuth], w2LGrantAcc⟩
            ⟨.singleBatch (.wrap [some .done]), slots', l'⟩)) ∧
    ((∀ l', (l'.cards "T1").map (fun c => (c.recorded, c.items)) ≠
            (w2LGrantAcc.cards "T1").map (fun c => (c.recorded, c.items)) →
        ¬ UnifiedStep ⟨.singleBatch (.wrap [some .accepted]), [w2SlotGrNoRec], w2LGrantAcc⟩
            ⟨.singleBatch (.wrap [some .accepted]), [w2SlotGrNoRec], l'⟩) ∧
     (∀ slots' l',
        ¬ UnifiedStep ⟨.singleBatch (.wrap [some .accepted]), [w2SlotGrNoRec], w2LGrantAcc⟩
            ⟨.singleBatch (.wrap [some .done]), slots', l'⟩)) ∧
    (∃ sDone,
      WorkflowProgress.Path NoHumanTriageStep ⟨.singleBatch (.wrap [some .waiting]), [w2Slot], w2LRec⟩ sDone ∧
      cardOutcomes sDone = some [.done] ∧
      ((sDone.ledger.cards "T1").map fun c => (c.items.filter fun it => !it.superseded).map LedgerItem.itemID) = some ["T1.001", "T1.002"]) := by
  have hS1 : NoHumanTriageStep ⟨.singleBatch (.wrap [some .waiting]), [w2Slot], w2LRec⟩
      ⟨.singleBatch (.wrap [some .prepared]), [w2SlotP1], w2LPrep⟩ :=
    ⟨.wrapAdvance, rfl, .advanceWrapMember (before := []) (after := []) (bs := []) (as := [])
      none (Or.inl rfl) rfl rfl (by decide) WorkflowRecords.wrap_checked.1⟩
  have hAuthGrant : requireAuthorizeWrapUp "T1" (wrapDpOf .prepared w2SlotP1) ⟨1, 1⟩ 1 grantFreshFact := by
    rw [requireAuthorizeWrapUp_iff]
    exact ⟨rfl, rfl, rfl, freshExit, rfl, rfl, rfl, rfl, by decide, by decide, by decide,
      ⟨rfl, by decide, by decide, rfl, rfl⟩, rfl, Or.inl rfl, rfl,
      rfl, rfl, by decide, rfl, by decide, rfl, Or.inl rfl⟩
  have hS2 : NoHumanTriageStep ⟨.singleBatch (.wrap [some .prepared]), [w2SlotP1], w2LPrep⟩
      ⟨.singleBatch (.wrap [some .prepared]), [w2SlotGr], w2LGrantPrep⟩ :=
    ⟨.authorizeGrant ⟨1, 1⟩ grantFreshFact, rfl, .authorizeWrapUpGrant (before := []) (after := []) (bs := []) (as := [])
      ⟨1, 1⟩ grantFreshFact (Or.inl rfl) rfl rfl rfl rfl hAuthGrant⟩
  have hS3 : NoHumanTriageStep ⟨.singleBatch (.wrap [some .prepared]), [w2SlotGr], w2LGrantPrep⟩
      ⟨.singleBatch (.wrap [some .accepted]), [w2SlotGrAcc2], w2LGrantAcc⟩ :=
    ⟨.wrapAdvance, rfl, .advanceWrapMember (before := []) (after := []) (bs := []) (as := [])
      (some cf12) (Or.inl rfl) rfl rfl (by decide) WorkflowRecords.wrap_checked.2.1⟩
  have hEx2 : requireExecAuthor (execDpOf (.singleBatch (.wrap [some .accepted])) 0 w2SlotGrAcc2) cf12.auth cf12.hasReceipt cf12.beforeDeadline := by
    rw [requireExecAuthor_iff]; exact Or.inr ⟨⟨rfl, by decide, by decide, rfl, rfl⟩, rfl, rfl⟩
  have hS4 : NoHumanTriageStep ⟨.singleBatch (.wrap [some .accepted]), [w2SlotGrAcc2], w2LGrantAcc⟩
      ⟨.singleBatch (.wrap [some .accepted]), [w2SlotGrAcc2], w2LNone⟩ :=
    ⟨.recordGrant, rfl, .recordWrapUpGrant (before := []) (after := []) cf12 true []
      rfl rfl rfl rfl rfl (Or.inl rfl) rfl rfl hEx2 w2_none⟩
  have hS5 : NoHumanTriageStep ⟨.singleBatch (.wrap [some .accepted]), [w2SlotGrAcc2], w2LNone⟩
      ⟨.singleBatch (.wrap [some .accepted]), [w2SlotGrAcc2], w2LApp⟩ :=
    ⟨.recordGrant, rfl, .recordWrapUpGrant (before := []) (after := []) cf12 false [2]
      rfl rfl rfl rfl rfl (Or.inl rfl) rfl rfl hEx2 w2_app⟩
  let sDone : UnifiedState := ⟨.singleBatch (.wrap [some .done]), [w2SlotDone], w2LDone⟩
  have hS6 : NoHumanTriageStep ⟨.singleBatch (.wrap [some .accepted]), [w2SlotGrAcc2], w2LApp⟩ sDone :=
    ⟨.completeWrap, rfl, .completeWrapMember (before := []) (after := []) (bs := []) (as := [])
      cf12 (Or.inl rfl) rfl rfl rfl rfl rfl rfl hEx2 WorkflowRecords.wrap_checked.2.2.1 w2_stage⟩
  have hOutDone : cardOutcomes sDone = some [.done] := by
    have hw : WorkflowProgress.outcomes (.wrap [some .done]) = some [.deliver] := by decide
    simp [cardOutcomes, FlowCore.outcomes, sDone, hw, w2SlotDone, w2SlotGrAcc2, w2SlotGr, w2SlotP1, w2Slot, nextWrapSlot]
  have hNodup1 : ∀ (sl : MemberSlot), ([sl].map MemberSlot.taskID).Nodup := fun _ =>
    List.nodup_cons.mpr ⟨by simp, List.nodup_nil⟩
  refine ⟨w2_r0,
    wrapup_grant_requires_wrap_window (.singleBatch (.wrap [some .waiting])) [] [] w2Slot w2LRec
      (by rintro (h | h) <;> cases h),
    missing_or_stale_exit_blocks_wrapup_grant _ ⟨1, 1⟩ grantMissingExit (Or.inl rfl),
    missing_or_stale_exit_blocks_wrapup_grant _ ⟨1, 1⟩ grantStaleExit (Or.inr (Or.inl ⟨staleExit, rfl, Or.inl (by decide)⟩)),
    missing_or_stale_exit_blocks_wrapup_grant _ ⟨1, 1⟩ grantAliveExit (Or.inr (Or.inl ⟨aliveExit, rfl, Or.inr (Or.inl (by decide))⟩)),
    fun l' hChg => prepared_wrap_blocks_residual_write (.singleBatch (.wrap [some .prepared])) [] [] [] [] w2SlotGr
      w2LGrantPrep l' (Or.inl rfl) rfl (hNodup1 _) hChg,
    missing_or_invalid_exec_auth_blocks_wrap_actions (.singleBatch (.wrap [some .accepted])) [] [] [] [] w2SlotGrNoAuth w2LGrantAcc
      (Or.inl rfl) rfl (hNodup1 _) (Or.inl rfl),
    missing_or_invalid_exec_auth_blocks_wrap_actions (.singleBatch (.wrap [some .accepted])) [] [] [] [] w2SlotGrStaleAuth w2LGrantAcc
      (Or.inl rfl) rfl (hNodup1 _) (Or.inr ⟨cf11, rfl, Or.inr (Or.inr (Or.inr (by decide)))⟩),
    missing_or_invalid_exec_auth_blocks_wrap_actions (.singleBatch (.wrap [some .accepted])) [] [] [] [] w2SlotGrNoRec w2LGrantAcc
      (Or.inl rfl) rfl (hNodup1 _) (Or.inr ⟨cf12NoRec, rfl, Or.inr (Or.inl rfl)⟩),
    sDone, .cons hS1 (.cons hS2 (.cons hS3 (.cons hS4 (.cons hS5 (.cons hS6 (.nil _)))))), hOutDone, rfl⟩

private def w3RawRef : String := " DEC-cancel-T2 "
private def w3Auth : WithdrawalGrant := ⟨"user withdrew", w3RawRef, .authorized⟩
private def w3SlotNoAuth : MemberSlot := ⟨"T2", "G1", .cancel, true, [], false, false, 0, 0, none, false, false, none, none⟩
private def w3SlotEmptyRef : MemberSlot := { w3SlotNoAuth with withdrawalAuth := some ⟨"user withdrew", "", .authorized⟩ }
private def w3SlotSpaceRef : MemberSlot := { w3SlotNoAuth with withdrawalAuth := some ⟨"user withdrew", " ", .authorized⟩ }
private def w3SlotTabsRef : MemberSlot := { w3SlotNoAuth with withdrawalAuth := some ⟨"user withdrew", " \t\n", .authorized⟩ }
private def w3SlotBlankReason : MemberSlot := { w3SlotNoAuth with withdrawalAuth := some ⟨"   ", w3RawRef, .authorized⟩ }
private def w3SlotAuth : MemberSlot := { w3SlotNoAuth with withdrawalAuth := some w3Auth }
private def w3SlotArchived : MemberSlot := { w3SlotAuth with cancelArchived := some ⟨WorkflowRecords.authorized, w3RawRef⟩ }
private def w3L0 : ProjectLedger := ⟨some "2026-12-09T00:00:00Z", 0,
  (fun tid => if tid == "T2" then some .working else none), (fun _ => none), []⟩
private def w3LArch : ProjectLedger := { w3L0 with boardCards := updateMap w3L0.boardCards "T2" (some .archived) }

/-- Witness 3 (PMQA-001): Cancelling an `.intake` card without a card-bound
`WithdrawalGrant`, with empty `decisionRef = ""`, with whitespace-only
`decisionRef = " "` or `" \t\n"` (Go `strings.TrimSpace`), or with whitespace-only
`reasonText = "   "` is REFUSED by EVERY `UnifiedStep`, while supplying
`WithdrawalGrant ⟨"user withdrew", " DEC-cancel-T2 ", .authorized⟩` archives the
card and preserves the EXACT verbatim `" DEC-cancel-T2 "` reference in `cardOutcomes`. -/
theorem cancelled_card_requires_withdrawal_decision_and_preserves_ref :
    (∀ rec slots' l',
      ¬ UnifiedStep ⟨.singleBatch (.intake [.task .cancel .working]), [w3SlotNoAuth], w3L0⟩
          ⟨.singleBatch (.intake [.archived rec]), slots', l'⟩) ∧
    (∀ rec slots' l',
      ¬ UnifiedStep ⟨.singleBatch (.intake [.task .cancel .working]), [w3SlotEmptyRef], w3L0⟩
          ⟨.singleBatch (.intake [.archived rec]), slots', l'⟩) ∧
    (∀ rec slots' l',
      ¬ UnifiedStep ⟨.singleBatch (.intake [.task .cancel .working]), [w3SlotSpaceRef], w3L0⟩
          ⟨.singleBatch (.intake [.archived rec]), slots', l'⟩) ∧
    (∀ rec slots' l',
      ¬ UnifiedStep ⟨.singleBatch (.intake [.task .cancel .working]), [w3SlotTabsRef], w3L0⟩
          ⟨.singleBatch (.intake [.archived rec]), slots', l'⟩) ∧
    (∀ rec slots' l',
      ¬ UnifiedStep ⟨.singleBatch (.intake [.task .cancel .working]), [w3SlotBlankReason], w3L0⟩
          ⟨.singleBatch (.intake [.archived rec]), slots', l'⟩) ∧
    (∃ sArch,
      NoHumanTriageStep ⟨.singleBatch (.intake [.task .cancel .working]), [w3SlotAuth], w3L0⟩ sArch ∧
      cardOutcomes sArch = some [.archivedCancelled WorkflowRecords.authorized " DEC-cancel-T2 "]) := by
  have hRC : WorkflowRecords.readsCancelled WorkflowRecords.authorized.val = true := by decide
  have hTD : ceAccepts "terminationDecision"
      [ReviewAdvanceEvidence.nonblank w3Auth.reasonText, ReviewAdvanceEvidence.nonblank w3Auth.decisionRef] = true := by decide
  have hW : WorkflowRecords.archiveWrite .working .cancelled (ReviewAdvanceEvidence.nonblank w3Auth.reasonText) w3Auth.refKind =
      some WorkflowRecords.authorized.val := by
    have hr : ReviewAdvanceEvidence.nonblank w3Auth.reasonText = true := by decide
    rw [hr]; exact WorkflowRecords.withdrawal_checked .working
  have hStep : NoHumanTriageStep
      ⟨.singleBatch (.intake [.task .cancel .working]), [w3SlotAuth], w3L0⟩
      ⟨.singleBatch (.intake [.archived WorkflowRecords.authorized]), [w3SlotArchived], w3LArch⟩ := by
    refine ⟨.archiveCancel, rfl, ?_⟩
    simpa [replaceSlot, w3SlotArchived, w3SlotAuth, w3SlotNoAuth, w3Auth, w3RawRef, w3LArch, WorkflowRecords.authorized] using
      LabeledStep.archiveCancelledMember (bs := []) (as := []) (before := []) (after := [])
        w3Auth .cancelled WorkflowRecords.authorized.val rfl rfl rfl hTD hW hRC
  have hOut : cardOutcomes ⟨.singleBatch (.intake [.archived WorkflowRecords.authorized]), [w3SlotArchived], w3LArch⟩ =
      some [.archivedCancelled WorkflowRecords.authorized " DEC-cancel-T2 "] := by
    have hIn : WorkflowProgress.outcomes (.intake [.archived WorkflowRecords.authorized]) = some [.cancel] := by decide
    have hNB : ReviewAdvanceEvidence.nonblank " DEC-cancel-T2 " = true := by decide
    simp [cardOutcomes, FlowCore.outcomes, hIn, w3SlotArchived, w3SlotAuth, w3SlotNoAuth, w3Auth, w3RawRef, hNB, hRC]
  exact ⟨
    missing_withdrawal_decision_blocks_archive [] [] .working [] [] w3SlotNoAuth w3L0 rfl (Or.inl rfl),
    missing_withdrawal_decision_blocks_archive [] [] .working [] [] w3SlotEmptyRef w3L0 rfl
      (Or.inr ⟨⟨"user withdrew", "", .authorized⟩, rfl, Or.inl (by decide)⟩),
    missing_withdrawal_decision_blocks_archive [] [] .working [] [] w3SlotSpaceRef w3L0 rfl
      (Or.inr ⟨⟨"user withdrew", " ", .authorized⟩, rfl, Or.inl (by decide)⟩),
    missing_withdrawal_decision_blocks_archive [] [] .working [] [] w3SlotTabsRef w3L0 rfl
      (Or.inr ⟨⟨"user withdrew", " \t\n", .authorized⟩, rfl, Or.inl (by decide)⟩),
    missing_withdrawal_decision_blocks_archive [] [] .working [] [] w3SlotBlankReason w3L0 rfl
      (Or.inr ⟨⟨"   ", w3RawRef, .authorized⟩, rfl, Or.inr (Or.inl (by decide))⟩),
    ⟨⟨.singleBatch (.intake [.archived WorkflowRecords.authorized]), [w3SlotArchived], w3LArch⟩, hStep, hOut⟩⟩

private def w4SlotA0 : MemberSlot := ⟨"T1", "G1", .deliver, true, [], true, true, 1, 1, some cf11, false, false, none, none⟩
private def w4SlotADone : MemberSlot := { w4SlotA0 with doneCommitted := true, execBound := false, execAuth := none, wrapUpGrantActive := false }
private def w4SlotB0 : MemberSlot := ⟨"T2", "G1", .deliver, true, [], true, true, 1, 1, none, false, false, none, none⟩
private def w4C1 : CardLedger := ⟨"T1", 1, true, [], []⟩
private def w4L0 : ProjectLedger := ⟨some "2026-12-09T00:00:00Z", 0,
  (fun tid => if tid == "T1" then some .working else if tid == "T2" then some .review else none),
  (fun tid => if tid == "T1" then some w4C1 else none), ["T1"]⟩
private def w4LMid : ProjectLedger := { w4L0 with boardCards := updateMap w4L0.boardCards "T1" (some .done) }
private def w4Oracle : ExecAuthOracle := fun tid r e => if tid == "T2" && r == 1 && e == 1 then some cfT2_11 else none
private theorem w4_stageA : stageDoneResidualsStep w4L0 "T1" "G1" true w4L0.activation.isSome false [] = some w4L0 := rfl

/-- Witness 4 (PMQA-010): Two-member batch where `T1` completes clearing
`execAuth := none` and `T2` stays `.prepared`; directly instantiates
`workflow_residual_prefix_can_finish` with a single-point `w4Oracle` returning
`none` for `"T1"` everywhere and for `"T2"` at all `(r, e) ≠ (1, 1)`. -/
theorem partial_completed_batch_continues_via_workflow_prefix_theorem :
    let s0 : UnifiedState := ⟨.singleBatch (.wrap [some .accepted, some .prepared]), [w4SlotA0, w4SlotB0], w4L0⟩
    let sMid : UnifiedState := ⟨.singleBatch (.wrap [some .done, some .prepared]), [w4SlotADone, w4SlotB0], w4LMid⟩
    w4SlotADone.execAuth = none ∧ (∀ r e, w4Oracle "T1" r e = none) ∧
    (∀ r e, (r ≠ 1 ∨ e ≠ 1) → w4Oracle "T2" r e = none) ∧
    WorkflowProgress.Path UnifiedStep s0 sMid ∧
    (∃ t, WorkflowProgress.Path NoHumanTriageStep sMid t ∧ cardOutcomes t = some [.done, .done]) := by
  let s0 : UnifiedState := ⟨.singleBatch (.wrap [some .accepted, some .prepared]), [w4SlotA0, w4SlotB0], w4L0⟩
  let sMid : UnifiedState := ⟨.singleBatch (.wrap [some .done, some .prepared]), [w4SlotADone, w4SlotB0], w4LMid⟩
  have hCons0 : ConsistentState s0 := {
    goalsMatch := rfl, idsUnique := by decide, coherent := trivial
    slotCol := fun i sl hi => by match i with | 0 => simp [s0] at hi; subst hi; rfl | 1 => simp [s0] at hi; subst hi; rfl | _ + 2 => simp [s0] at hi
    cardValid := fun sl hsl => by simp only [s0, List.mem_cons, List.not_mem_nil, or_false] at hsl; rcases hsl with rfl | rfl <;> exact ⟨rfl, by decide, by decide⟩
    doneSync := fun i sl hi => by match i with | 0 => simp [s0] at hi; subst hi; simp [s0, memberColOfCore, memberColOfBoard, wrapToCol, w4SlotA0] | 1 => simp [s0] at hi; subst hi; simp [s0, memberColOfCore, memberColOfBoard, wrapToCol, w4SlotB0] | _ + 2 => simp [s0] at hi
    cancelSync := fun i sl hi => by match i with | 0 => simp [s0] at hi; subst hi; simp [s0, memberColOfCore, memberColOfBoard, wrapToCol, w4SlotA0] | 1 => simp [s0] at hi; subst hi; simp [s0, memberColOfCore, memberColOfBoard, wrapToCol, w4SlotB0] | _ + 2 => simp [s0] at hi
    execSync := fun i sl hi => by match i with | 0 => simp [s0] at hi; subst hi; exact ⟨rfl, by decide, by decide⟩ | 1 => simp [s0] at hi; subst hi; exact ⟨rfl, by decide, by decide⟩ | _ + 2 => simp [s0] at hi
    grantSync := fun i sl hi hg => by match i with | 0 => simp [s0] at hi; subst hi; cases hg | 1 => simp [s0] at hi; subst hi; cases hg | _ + 2 => simp [s0] at hi }
  have hExA : requireExecAuthor (execDpOf (.singleBatch (.wrap [some .accepted, some .prepared])) 0 w4SlotA0) cf11.auth cf11.hasReceipt cf11.beforeDeadline := by
    rw [requireExecAuthor_iff]; exact Or.inr ⟨⟨rfl, by decide, by decide, rfl, rfl⟩, rfl, rfl⟩
  have hPref : WorkflowProgress.Path UnifiedStep s0 sMid :=
    .cons ⟨.completeWrap, .completeWrapMember (before := []) (after := [w4SlotB0]) (bs := []) (as := [some .prepared])
      cf11 (Or.inl rfl) rfl rfl rfl rfl rfl rfl hExA WorkflowRecords.wrap_checked.2.2.1 w4_stageA⟩ (.nil _)
  have hExecMid : ∀ i sl, sMid.slots[i]? = some sl → sl.goal = .deliver → SlotExecAuthorized sMid.core i sl w4Oracle := by
    intro i sl hi _
    match i with
    | 0 => simp [sMid] at hi; subst hi; trivial
    | 1 => simp [sMid] at hi; subst hi; exact Or.inl ⟨cfT2_11, rfl, rfl, rfl, rfl⟩
    | _ + 2 => simp [sMid] at hi
  have hFin := workflow_residual_prefix_can_finish s0 sMid (.wrap [some .accepted, some .prepared]) w4Oracle rfl hCons0
    (fun sl hsl _ => by simp only [s0, List.mem_cons, List.not_mem_nil, or_false] at hsl; rcases hsl with rfl | rfl <;> rfl)
    (fun sl hsl hCan => by simp only [s0, List.mem_cons, List.not_mem_nil, or_false] at hsl; rcases hsl with rfl | rfl <;> cases hCan)
    hPref hExecMid (by decide)
    (fun sl hsl => by simp only [sMid, List.mem_cons, List.not_mem_nil, or_false] at hsl; rcases hsl with rfl | rfl <;> decide)
  refine ⟨rfl, (fun r e => by simp [w4Oracle]), (fun r e hNe => by
    simp only [w4Oracle]
    rcases hNe with hr | he
    · simp [hr]
    · simp [he]), hPref, hFin⟩

private def w5LPrep : ProjectLedger := { w2LInit with boardCards := updateMap w2LInit.boardCards "T1" (some .review) }
private def w5Oracle : ExecAuthOracle := fun tid r e => if tid == "T1" && r == 1 && e == 2 then some cf12 else none

/-- Witness 5 (PMQA-010): From the exact pre-grant `.prepared` `(1, 1)` cut
(`cmd/kander/residual_progress_e2e_test.go:534-554`, Witness 2) with an oracle
providing ONLY the post-grant epoch-2 receipt (`w5Oracle "T1" 1 1 = none`),
directly instantiates `workflow_residual_prefix_can_finish` to reach `.done`. -/
theorem prepared_pregrant_cut_continues_via_workflow_prefix_theorem :
    let s0 : UnifiedState := ⟨.singleBatch (.wrap [some .waiting]), [w2Slot], w2LInit⟩
    let sPrep : UnifiedState := ⟨.singleBatch (.wrap [some .prepared]), [w2SlotP1], w5LPrep⟩
    w5Oracle "T1" 1 1 = none ∧ (∀ r e, (r ≠ 1 ∨ e ≠ 2) → w5Oracle "T1" r e = none) ∧
    WorkflowProgress.Path UnifiedStep s0 sPrep ∧
    (∃ t, WorkflowProgress.Path NoHumanTriageStep sPrep t ∧ cardOutcomes t = some [.done]) := by
  let s0 : UnifiedState := ⟨.singleBatch (.wrap [some .waiting]), [w2Slot], w2LInit⟩
  let sPrep : UnifiedState := ⟨.singleBatch (.wrap [some .prepared]), [w2SlotP1], w5LPrep⟩
  have hCons0 : ConsistentState s0 := {
    goalsMatch := rfl, idsUnique := by decide, coherent := trivial
    slotCol := fun i sl hi => by match i with | 0 => simp [s0] at hi; subst hi; rfl | _ + 1 => simp [s0] at hi
    cardValid := fun sl hsl => by simp only [s0, List.mem_cons, List.not_mem_nil, or_false] at hsl; subst hsl; exact ⟨rfl, by decide, by decide⟩
    doneSync := fun i sl hi => by match i with | 0 => simp [s0] at hi; subst hi; simp [s0, memberColOfCore, memberColOfBoard, wrapToCol, w2Slot] | _ + 1 => simp [s0] at hi
    cancelSync := fun i sl hi => by match i with | 0 => simp [s0] at hi; subst hi; simp [s0, memberColOfCore, memberColOfBoard, wrapToCol, w2Slot] | _ + 1 => simp [s0] at hi
    execSync := fun i sl hi => by match i with | 0 => simp [s0] at hi; subst hi; exact ⟨rfl, rfl⟩ | _ + 1 => simp [s0] at hi
    grantSync := fun i sl hi hg => by match i with | 0 => simp [s0] at hi; subst hi; cases hg | _ + 1 => simp [s0] at hi }
  have hPref : WorkflowProgress.Path UnifiedStep s0 sPrep :=
    .cons ⟨.wrapAdvance, .advanceWrapMember (before := []) (after := []) (bs := []) (as := [])
      none (Or.inl rfl) rfl rfl (by decide) WorkflowRecords.wrap_checked.1⟩ (.nil _)
  have hAuthGrant : requireAuthorizeWrapUp "T1" (wrapDpOf .prepared w2SlotP1) ⟨1, 1⟩ (wrapColIdx .prepared) grantFreshFact := by
    rw [requireAuthorizeWrapUp_iff]
    exact ⟨rfl, rfl, rfl, freshExit, rfl, rfl, rfl, rfl, by decide, by decide, by decide,
      ⟨rfl, by decide, by decide, rfl, rfl⟩, rfl, Or.inl rfl, rfl,
      rfl, rfl, by decide, rfl, by decide, rfl, Or.inl rfl⟩
  have hExecMid : ∀ i sl, sPrep.slots[i]? = some sl → sl.goal = .deliver → SlotExecAuthorized sPrep.core i sl w5Oracle := by
    intro i sl hi _
    match i with
    | 0 => simp [sPrep] at hi; subst hi; exact Or.inr ⟨grantFreshFact, cf12, hAuthGrant, rfl, rfl, rfl, rfl⟩
    | _ + 1 => simp [sPrep] at hi
  have hFin := workflow_residual_prefix_can_finish s0 sPrep (.wrap [some .waiting]) w5Oracle rfl hCons0
    (fun sl hsl _ => by simp only [s0, List.mem_cons, List.not_mem_nil, or_false] at hsl; subst hsl; rfl)
    (fun sl hsl hCan => by simp only [s0, List.mem_cons, List.not_mem_nil, or_false] at hsl; subst hsl; cases hCan)
    hPref hExecMid (by decide)
    (fun sl hsl => by simp only [sPrep, List.mem_cons, List.not_mem_nil, or_false] at hsl; subst hsl; decide)
  refine ⟨rfl, (fun r e hNe => by
    simp only [w5Oracle]
    rcases hNe with hr | he
    · simp [hr]
    · simp [he]), hPref, hFin⟩

private def freshExitT2 : WrapUpExitFact := { freshExit with taskID := "T2" }
private def grantFreshT2 : WrapUpGrantFact := { grantFreshFact with taskID := "T2", exit := some freshExitT2 }
private def grantT2WithT1Exit : WrapUpGrantFact := { grantFreshT2 with exit := some freshExit }
private def grantT1WrongEpoch : WrapUpGrantFact := { grantFreshFact with exit := some { freshExit with epoch := 2 } }
private def w6SlotT2Gr : MemberSlot := { w4SlotB0 with execEpoch := 2, execAuth := none, wrapUpGrantActive := true }
private def w6L0 : ProjectLedger := ⟨some "2026-12-09T00:00:00Z", 0,
  (fun tid => if tid == "T1" || tid == "T2" then some .review else none), (fun _ => none), []⟩

/-- Witness 6 (PMQA-001): Two `.prepared` cards (`T1`, `T2`) at the exact same
`(round=1, epoch=1)`: `T1`'s live fact authorizes `T1`, `T2`'s live fact
authorizes `T2`, `T1`'s fact CANNOT authorize `T2`, wrapping `T1`'s exit inside
a `T2`-addressed grant fact is REFUSED on every slot, and a dispatch-epoch
mismatched exit is REFUSED on every slot. -/
theorem cross_card_wrapup_grant_refused_same_round_epoch :
    let sTwo : UnifiedState := ⟨.singleBatch (.wrap [some .prepared, some .prepared]), [w2SlotP1, w4SlotB0], w6L0⟩
    (∃ t1, NoHumanTriageStep sTwo t1 ∧ t1.slots[0]? = some w2SlotGr ∧ t1.slots[1]? = some w4SlotB0) ∧
    (∃ t2, NoHumanTriageStep sTwo t2 ∧ t2.slots[0]? = some w2SlotP1 ∧ t2.slots[1]? = some w6SlotT2Gr) ∧
    (∀ core' slots' l', LabeledStep (.authorizeGrant ⟨1, 1⟩ grantFreshFact) sTwo ⟨core', slots', l'⟩ → slots'[1]? = some w4SlotB0) ∧
    (∀ t, ¬ LabeledStep (.authorizeGrant ⟨1, 1⟩ grantT2WithT1Exit) sTwo t) ∧
    (∀ t, ¬ LabeledStep (.authorizeGrant ⟨1, 1⟩ grantT1WrongEpoch) sTwo t) := by
  let sTwo : UnifiedState := ⟨.singleBatch (.wrap [some .prepared, some .prepared]), [w2SlotP1, w4SlotB0], w6L0⟩
  have hAuth1 : requireAuthorizeWrapUp "T1" (wrapDpOf .prepared w2SlotP1) ⟨1, 1⟩ (wrapColIdx .prepared) grantFreshFact := by
    rw [requireAuthorizeWrapUp_iff]
    exact ⟨rfl, rfl, rfl, freshExit, rfl, rfl, rfl, rfl, by decide, by decide, by decide,
      ⟨rfl, by decide, by decide, rfl, rfl⟩, rfl, Or.inl rfl, rfl, rfl, rfl, by decide, rfl, by decide, rfl, Or.inl rfl⟩
  have hAuth2 : requireAuthorizeWrapUp "T2" (wrapDpOf .prepared w4SlotB0) ⟨1, 1⟩ (wrapColIdx .prepared) grantFreshT2 := by
    rw [requireAuthorizeWrapUp_iff]
    exact ⟨rfl, rfl, rfl, freshExitT2, rfl, rfl, rfl, rfl, by decide, by decide, by decide,
      ⟨rfl, by decide, by decide, rfl, rfl⟩, rfl, Or.inl rfl, rfl, rfl, rfl, by decide, rfl, by decide, rfl, Or.inl rfl⟩
  have hStep1 : NoHumanTriageStep sTwo ⟨.singleBatch (.wrap [some .prepared, some .prepared]), [w2SlotGr, w4SlotB0],
      { w6L0 with boardCards := updateMap w6L0.boardCards "T1" (some .review) }⟩ :=
    ⟨.authorizeGrant ⟨1, 1⟩ grantFreshFact, rfl,
      .authorizeWrapUpGrant (before := []) (after := [w4SlotB0]) (bs := []) (as := [some .prepared])
        ⟨1, 1⟩ grantFreshFact (Or.inl rfl) rfl rfl rfl rfl hAuth1⟩
  have hStep2 : NoHumanTriageStep sTwo ⟨.singleBatch (.wrap [some .prepared, some .prepared]), [w2SlotP1, w6SlotT2Gr],
      { w6L0 with boardCards := updateMap w6L0.boardCards "T2" (some .review) }⟩ :=
    ⟨.authorizeGrant ⟨1, 1⟩ grantFreshT2, rfl,
      .authorizeWrapUpGrant (before := [w2SlotP1]) (after := []) (bs := [some .prepared]) (as := [])
        ⟨1, 1⟩ grantFreshT2 (Or.inl rfl) rfl rfl rfl rfl hAuth2⟩
  refine ⟨⟨_, hStep1, rfl, rfl⟩, ⟨_, hStep2, rfl, rfl⟩, ?_, ?_, ?_⟩
  · intro core' slots' l' hSt
    by_cases hEq : slots'[1]? = some w4SlotB0
    · exact hEq
    · exfalso
      have hBind := wrapup_grant_requires_target_card_and_dispatch_binding
        (.singleBatch (.wrap [some .prepared, some .prepared])) [w2SlotP1] [] w4SlotB0 w6L0
        ⟨1, 1⟩ grantFreshFact core' slots' l' hSt hEq
      exact absurd hBind.1 (by decide)
  · exact (fun (u t : UnifiedState) hSt => by
      cases hSt with
      | authorizeWrapUpGrant _ _ _ _ _ _ _ hA =>
        obtain ⟨hft, _, _, ex, hExEq, het, _⟩ := (requireAuthorizeWrapUp_iff _ _ _ _ _).mp hA
        simp [grantT2WithT1Exit, grantFreshT2, grantFreshFact] at hft hExEq
        subst hExEq; rw [← hft] at het; exact absurd het (by decide)) sTwo
  · exact (fun (u t : UnifiedState) hSt => by
      cases hSt with
      | authorizeWrapUpGrant _ _ _ _ _ _ _ hA =>
        obtain ⟨_, _, hfe, ex, hExEq, _, _, hee, _⟩ := (requireAuthorizeWrapUp_iff _ _ _ _ _).mp hA
        simp [grantT1WrongEpoch, grantFreshFact] at hfe hExEq
        subst hExEq; rw [← hfe] at hee; exact absurd hee (by decide)) sTwo

/-- Combined audited theorem list for `KanderFormal.Registry` across all
residual progress modules. -/
def allAudited : List Lean.Name := [
  ``ResidualProgress.requireExecAuthor_iff,
  ``ResidualProgress.requireAuthorizeWrapUp_iff,
  ``ResidualProgress.unified_step_preserves_goals,
  ``ResidualProgress.unified_path_preserves_goals,
  ``ResidualProgressSafety.missing_record_blocks_wrap_done_step,
  ``ResidualProgressSafety.wrapup_grant_requires_wrap_window,
  ``ResidualProgressSafety.nonaccepted_bound_blocks_residual_write,
  ``ResidualProgressSafety.prepared_wrap_blocks_residual_write,
  ``ResidualProgressSafety.prepared_rework_blocks_residual_write,
  ``ResidualProgressSafety.stale_epoch_blocks_exec_write,
  ``ResidualProgressSafety.missing_or_stale_exit_blocks_wrapup_grant,
  ``ResidualProgressSafety.wrapup_grant_requires_target_card_and_dispatch_binding,
  ``ResidualProgressSafety.missing_or_invalid_exec_auth_blocks_wrap_actions,
  ``ResidualProgressSafety.missing_withdrawal_decision_blocks_archive,
  ``ResidualProgressSafety.unauthorized_withdrawal_refused,
  ``ResidualProgressSafety.deliver_slot_cannot_archive,
  ``ResidualProgressSafety.agent_only_step_preserves_decision_view,
  ``ResidualProgressSafety.not_joint_pre_delivery_step_refused,
  ``ResidualProgressSafety.authorization_matrix_refines_steps,
  ``ResidualProgressWrap.stageDone_succeeds_when_recorded,
  ``ResidualProgressWrap.ensure_recorded_in_active_col,
  ``ResidualProgressWrap.finish_wrap_suffix,
  ``ResidualProgressWrap.finish_transfer_from_consistent,
  ``ResidualProgressWrap.finish_replacement_from_consistent,
  ``ResidualProgressSuffix.finish_board_from_consistent,
  ``ResidualProgressInvariant.consistent_step,
  ``ResidualProgressInvariant.consistent_path,
  ``ResidualProgressInvariant.workflow_residual_prefix_can_finish,
  ``split_joint_path_at_delivery,
  ``joint_rework_ops_residual_can_finish,
  ``http_two_round_rework_prepared_fix_dispatch_residual_progress,
  ``deliver_with_pending_proposal_completes_then_human_decides,
  ``wrapup_grant_none_and_append_complete_without_triage,
  ``cancelled_card_requires_withdrawal_decision_and_preserves_ref,
  ``partial_completed_batch_continues_via_workflow_prefix_theorem,
  ``prepared_pregrant_cut_continues_via_workflow_prefix_theorem,
  ``cross_card_wrapup_grant_refused_same_round_epoch
]

end KanderFormal.Proofs.ResidualProgressJoint
