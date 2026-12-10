import KanderFormal.Proofs.JointReviewReworkOps

/-! Multi-cut HTTP two-round rework instantiation and shared cross-round
`prepared` fix-dispatch triple proof (derived from `JointStep.prepareFixDispatch`
on target `B` and `(rShared, k1)`: refusal before acceptance, explicit 1-step
acceptance + continuation to delivery, and non-vacuous expiry refusal) on the
unified `JointStep` transition relation. -/
namespace KanderFormal.Proofs.JointReviewReworkOps

open KanderFormal WorkflowProgress ReviewedDelivery ReviewBatchClosure ReviewBatchDispositions
open ReviewAdvanceRounds ReviewCopyProgress ReviewConclusion
open ReviewBatchSchedule (Slot Action order)
open JointReviewProgress JointReviewRefusals JointReviewReclaim

private theorem recordOriginals_preserves (origs : Nat → Option (String × String))
    (pubs : List (ReviewReworkProgress.Run × ReviewConclusion.Node)) (id : Nat) (v : String × String)
    (hCur : origs id = some v)
    (hSame : ∀ p ∈ pubs, p.1.id = id → (p.2.id, p.2.commit) = v) :
    recordOriginals origs pubs id = some v := by
  induction pubs generalizing origs with
  | nil => exact hCur
  | cons hd tl ih =>
    refine ih (recordOriginal origs hd.1.id (hd.2.id, hd.2.commit)) ?_
      (fun p hp => hSame p (List.mem_cons_of_mem _ hp))
    by_cases hEq : id = hd.1.id
    · simp [recordOriginal, hEq, hSame hd (List.mem_cons_self ..) hEq.symm]
    · simp [recordOriginal, hEq, hCur]

/-- Multi-cut instantiation of `rework_ops_can_finish` in the exact HTTP order
(`advance1 → priorFixes → followup(nextRun) → reclaim → publish → refresh → rebind →
advance2 → followup(clean)`), deriving both rounds via `finish_and_advance`
and `check_action_revisions` from independent external facts across all cuts,
and proving the three-way `prepared` fix-dispatch contract (refuse submit before
accept, explicit 1-step accept + continuation to delivery, and non-vacuous expiry
refusal via `JointStep.expireFixDispatch`) on one shared cross-round `sPrep` cut
with a bound `confirmed` obligation `(rShared, k1) ∈ priorFixes`. -/
theorem http_two_round_rework_all_cuts_can_finish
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
    (slots : p.closed = ReviewBatchSchedule.layout rs (later.length + 1)) (representable : p.closed.length < 2^32)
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
    (ordered : DeliveryOrdered pages) :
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
    fixDispatchEligible c1.change.target (shared :: olderNodes) c1.change.previous shared = false ∧
    (rShared, k1) ∈ priorFixes ∧
    (∃ t, Path JointStep (.rework p rs later active origs copies (shared :: olderNodes) source cycle execs rows []) t ∧ outcomes t = some (rows.map SourceRow.goal)) ∧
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
      (∃ t, Path JointStep sB1 t ∧ outcomes t = some (rows.map SourceRow.goal)) ∧
      (∀ col1 : Nat, col1 < 2 → JointStep sB1 sPrep) ∧
      (∀ e, ¬ JointStep sPrep (.schedule p rs (Action.close e :: later) source cycle prepExecs.publishedDelivery rows)) ∧
      (∀ orig1 : ReviewReworkProgress.Record, orig1.pair = k1 →
        ¬ JointStep sPrep (.rework p rs later {b1 with board := store b1.board rShared.id (ReviewReworkProgress.write (ledger b1.board rShared.id) orig1)}
          origs1 copies (shared :: olderNodes) source cycle prepExecs rows [])) ∧
      JointStep sPrep sAcc ∧
      (∃ t, Path JointStep sAcc t ∧ outcomes t = some (rows.map SourceRow.goal)) ∧
      (∃ t, Path JointStep sPrep t ∧ outcomes t = some (rows.map SourceRow.goal)) ∧
      JointStep sPrep sExpired ∧
      ¬ JointStep sExpired sExpiredAcc ∧
      (∀ dpAcc : Dispatch.Dp, dpAcc.ph = 3 →
        ¬ JointStep sExpired (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle
          {expExecs with dispatch := updateDp expExecs.dispatch m1 dpAcc} rows [])) ∧
      (∀ nextTable : ReviewCopyProgress.Table,
        (∀ id ∈ nextRun.taskIDs, completeCopy (ReviewRun.enc (nextTable id)) = true) →
        let copies1 := saveCopies copies nextAssign.id nextTable
        (∃ t, Path JointStep (.rework p rs later b1' origs1' copies1 (nextRun :: shared :: olderNodes) source nextCycle reclExecs reclaimedRows [change]) t ∧ outcomes t = some (rows.map SourceRow.goal)) ∧
        (∃ t, Path JointStep (.rework p rs later b1' origs1' copies1 (nextRun :: shared :: olderNodes) source nextCycle pubExecs pubRows [change]) t ∧ outcomes t = some (rows.map SourceRow.goal)))) := by
  intro origs1 origs1' nextCycle reclExecs pubExecs reclaimedRows pubRows
  let post := ReworkReadyToClose mkEntry basis pages o header
  let letRec : PublishedDeliveryRecord := reclaimedPubRecord change memberRow delivCommit
  let reclaimedRow : SourceRow :=
    {memberRow with
      version := {memberRow.version with revision := memberRow.version.revision + 1, generation := memberRow.version.generation + 1}
      member := memberRow.member.map id fun d => {d with lifecycle := [("column", enumV 2)], publication := [("rgen", natV 0)]}}
  have hReclRowIn : reclaimedRow ∈ reclaimedRows := by
    apply List.mem_map.mpr
    exact ⟨memberRow, memberRowIn, by simp [reclaimedRow, memberRowID]⟩
  have hExecEq : reclExecs.claimExec change.member = change.newExecutionID := by simp [reclExecs, updateCycle]
  have hRecEq : (⟨change.member, reclExecs.claimExec change.member, reclaimedRow.version.generation,
      reclaimedRow.version.revision + 1, delivCommit⟩ : PublishedDeliveryRecord) = letRec := by
    simp [letRec, reclaimedPubRecord, reclaimedRow, hExecEq]
  have hPubMatchesGen : ∀ r ∈ pubRows, r.version.id = change.member → letRec.generation = r.version.generation := by
    intro r hr hId
    obtain ⟨r1, hr1, rfl⟩ := List.mem_map.mp hr
    obtain ⟨r0, hr0, rfl⟩ := List.mem_map.mp hr1
    by_cases h0 : r0.version.id = change.member
    · have hEq := uniqueMemberRow r0 hr0 h0; subst hEq; simp [letRec, reclaimedPubRecord, h0]
    · simp [h0] at hId
  have hPubMatchesRev : ∀ r ∈ pubRows, r.version.id = change.member → r.version.revision = letRec.publishedRevision := by
    intro r hr hId
    obtain ⟨r1, hr1, rfl⟩ := List.mem_map.mp hr
    obtain ⟨r0, hr0, rfl⟩ := List.mem_map.mp hr1
    by_cases h0 : r0.version.id = change.member
    · have hEq := uniqueMemberRow r0 hr0 h0; subst hEq; simp [letRec, reclaimedPubRecord, h0]
    · simp [h0] at hId
  let nextSource := rebindMembers source [change]
  have sameExcl : nextSource.excluded = source.excluded := rfl
  have samePeers : nextSource.peers = source.peers := rfl
  have hReclGoals : reclaimedRows.map SourceRow.goal = rows.map SourceRow.goal := advanceRowVersion_goals rows change.member
  have hPubGoals : pubRows.map SourceRow.goal = rows.map SourceRow.goal :=
    (bumpRowRevision_goals reclaimedRows change.member).trans hReclGoals
  have hChain1 : ReviewConclusion.Chain (nextRun :: shared :: olderNodes) :=
    .extend nextRun shared olderNodes chainValid nextNamed nextFresh nextLink nextBinding
  have hRebindPlanW : ReviewAdvanceEvidence.revisionWritable (active.planRevision + 1) = true := by
    rw [ReviewAdvanceEvidence.revision_writable _ (by omega)]
    exact decide_eq_true (by omega)
  let ops4 : List ReworkOp :=
    [.refresh change.member letRec reviewCopy,
     .rebind (active.planRevision + 1) (expectedRebindMap [change]),
     .advance members slot c2 pub2,
     .followup clean cleanAssign nextAssign.id members excludedName cleanObs]
  let ops3 : List ReworkOp := .publish change.member delivCommit reclaimedRow :: ops4
  let ops1 : List ReworkOp :=
    (priorFixes.map fun pk => .submitFix wFix pk.1 pk.2) ++
      (.followup nextRun nextAssign sharedRunID members excludedName nextObs :: .reclaim change :: ops3)
  let ops0 : List ReworkOp := .advance members slot c1 pub1 :: ops1
  let origsF := recordOriginal (recordOriginals origs1' pub2) cleanAssign.id (clean.id, clean.commit)
  let okRec := recordCloseReady origsF
  have hFixOK1 : ∀ r ∈ c1.published ++ active.runs, ∀ k ∈ r.assigned, ∀ rec : ReviewReworkProgress.Record,
      rec.status = .fixed → rec.evidence = (c1.window r).fix k → okRec r.id k rec = true :=
    fun r hr k hk rec hSt hEv => recordCloseReady_of_fixed_diff origsF r.id k rec hSt
      (fun origID origCommit hO => by rw [hEv]; exact fixesFresh1 r hr k hk origID origCommit hO)
  have hFixOKPrior : ∀ pk ∈ priorFixes, ∀ rec : ReviewReworkProgress.Record,
      rec.status = .fixed → rec.evidence = (wFix pk.1).fix pk.2 → okRec pk.1.id pk.2 rec = true :=
    fun pk hpk rec hSt hEv => recordCloseReady_of_fixed_diff origsF pk.1.id pk.2 rec hSt
      (fun origID origCommit hO => by rw [hEv]; exact (priorFixValid pk hpk).2.2.2.2 origID origCommit hO)
  have hFixOK2 : ∀ r ∈ c2.published ++ (nextAssign :: c1.published ++ active.runs), ∀ k ∈ r.assigned,
      ∀ rec : ReviewReworkProgress.Record, rec.status = .fixed → rec.evidence = (c2.window r).fix k → okRec r.id k rec = true :=
    fun r hr k hk rec hSt hEv => recordCloseReady_of_fixed_diff origsF r.id k rec hSt
      (fun origID origCommit hO => by rw [hEv]; exact fixesFresh2 r hr k hk origID origCommit hO)
  have mkAdm4 : ∀ (disp : Nat → Dispatch.Dp) (facts : Nat → DispatchAcceptFacts) (t1 : ReviewBatchDispositions.Board),
      ReviewBatchDispositions.AdvanceProduced (fun _ _ _ => true) c1.window (c1.published ++ active.runs) (observedBoard active.board c1) t1 →
      ∀ (nextTable : ReviewCopyProgress.Table),
      (∀ id ∈ nextRun.taskIDs, completeCopy (ReviewRun.enc (nextTable id)) = true) →
      let b1 := nextBatch active c1 slot t1
      let b1' := {b1 with board := applyFixes wFix b1.board priorFixes, runs := nextAssign :: b1.runs}
      OpsAdmissible post ops4
        (.rework p rs later b1' origs1' (saveCopies copies nextAssign.id nextTable)
          (nextRun :: shared :: olderNodes) source nextCycle
          {pubExecs with dispatch := disp, dispatchFacts := facts} pubRows [change]) := by
    intro disp facts t1 hProd1 nextTable hNextSettled b1 b1'
    dsimp only [ops4]
    apply OpsAdmissible.refresh listed included (by simp [pubExecs, updateOpt, letRec]) rfl
      (by simp [pubExecs, reclExecs, updateCycle, letRec, reclaimedPubRecord]) hPubMatchesGen hPubMatchesRev
    refine OpsAdmissible.rebind (List.cons_ne_nil change []) rfl rfl hRebindPlanW ?_
    obtain ⟨hPriorDone, hPriorKeep, hPriorBnd⟩ := applyFixes_props okRec wFix b1.board priorFixes hFixOKPrior
    have hCardRoom2 : ∀ task, b1'.board.revision task + writeBudget task b1'.runs [c2] < 2^64 := by
      intro task; have hi := hProd1.2.2.2.2.2 task; have hp := hPriorBnd task; have hTot := cardRoom task
      simp only [b1', b1, nextBatch, syncedBoard, observedBoard, writeBudget] at hi hp hTot ⊢; omega
    have hNotOkToBase : ∀ id k, (ReviewReworkProgress.latest (ledger b1'.board id) k).any (okRec id k) = false →
        (ReviewReworkProgress.latest (ledger active.board id) k).any (okRec id k) = false := by
      intro id k hF
      cases hCur : ReviewReworkProgress.latest (ledger active.board id) k with
      | none => rfl
      | some rec =>
        cases hOk : okRec id k rec with
        | false => exact hOk
        | true =>
          have hT1 := hProd1.2.2.2.1 id k rec (by simpa [observedBoard, ledger, ReviewReworkProgress.latest] using hCur) rfl
          have hB1 : (ReviewReworkProgress.latest (ledger b1.board id) k).any (okRec id k) = true := by
            have hL : ReviewReworkProgress.latest (ledger b1.board id) k = some rec := hT1
            simp [hL, hOk]
          have hB1' := hPriorKeep id k hB1
          simp [b1', hB1'] at hF
    have hAuthors2 : ∀ r ∈ c2.published ++ b1'.runs, ∀ k ∈ r.assigned,
        (ReviewReworkProgress.latest (ledger (observedBoard b1'.board c2) r.id) k).any (okRec r.id k) = false →
        ReviewReworkProgress.Ready (c2.window r) k := by
      intro r hr k hk hF
      have hFB1' : (ReviewReworkProgress.latest (ledger b1'.board r.id) k).any (okRec r.id k) = false := by
        simpa [observedBoard, ledger, ReviewReworkProgress.latest] using hF
      rcases List.mem_append.mp hr with hrPub2 | hrB1'
      · exact authors2 r (List.mem_append_left _ hrPub2) k hk (hNotOkToBase r.id k hFB1')
      · rcases List.mem_cons.mp hrB1' with rfl | hrOld
        · exact authors2 r (List.mem_append_right _ (List.mem_cons_self ..)) k hk (hNotOkToBase r.id k hFB1')
        · obtain ⟨rec, hT1, _⟩ := hProd1.2.1 r hrOld k hk
          rcases hProd1.2.2.1 r.id k rec hT1 with hBase | ⟨hSt, r', hr'Mem, hr'Id, hk', hEv⟩
          · have hBase' : ReviewReworkProgress.latest (ledger active.board r.id) k = some rec := by
              simpa [observedBoard, ledger, ReviewReworkProgress.latest] using hBase
            cases hOk : okRec r.id k rec with
            | true =>
              have hB1 : (ReviewReworkProgress.latest (ledger b1.board r.id) k).any (okRec r.id k) = true := by
                have hL : ReviewReworkProgress.latest (ledger b1.board r.id) k = some rec := hT1
                simp [hL, hOk]
              have hB1' := hPriorKeep r.id k hB1; simp [b1', hB1'] at hFB1'
            | false =>
              obtain ⟨recF, hLF, hOkF⟩ := hPriorDone (r, k) (priorFixCovers r hrOld k hk rec hBase' hOk)
              simp [b1', hLF, hOkF] at hFB1'
          · have hOkT := hFixOK1 r' hr'Mem k hk' rec hSt hEv; rw [hr'Id] at hOkT
            have hB1 : (ReviewReworkProgress.latest (ledger b1.board r.id) k).any (okRec r.id k) = true := by
              have hL : ReviewReworkProgress.latest (ledger b1.board r.id) k = some rec := hT1
              simp [hL, hOkT]
            have hB1' := hPriorKeep r.id k hB1; simp [b1', hB1'] at hFB1'
    refine OpsAdmissible.advance okRec last limit (by simp [b1', b1, nextBatch, sizes]) unclosed
      (by simp [b1', b1, nextBatch]; omega) (by simp [b1', b1, nextBatch]; omega)
      hCardRoom2 rfl prev2 diff2 valid2 reason2 attr2 settled2 hAuthors2 hFixOK2 pubMatch2 pubValid2 ?_
    intro t2 hProd2
    refine OpsAdmissible.followup nextRun (shared :: olderNodes) hChain1 cleanOrigOK cleanNamed cleanFresh
      cleanLink nextCommitNonempty cleanBinding cleanCommit cleanPass cleanRoster cleanUnique cleanNonempty
      nextNonempty (by intro id hid; simpa [saveCopies] using hNextSettled id hid) cleanCopyReady ?_
    intro table2 chain2 hCleanSettled
    apply OpsAdmissible.stop
    have tipOK := ReviewConclusion.tip_can_be_selected chain2 cleanPass basisOK cleanValidCommit
    let b2 := nextBatch {b1' with planRevision := b1'.planRevision + 1} c2 slot t2
    obtain ⟨vrC, hVrCMem, hVrCId, hVrCSucc, hVrCAssign, hVrCLedger, hVrCRead, hVrCTip, hVrCPrior⟩ :=
      entryCleanRun {b2 with runs := cleanAssign :: b2.runs} rfl
    refine ⟨entryTarget _, entryRev _, ?_, ?_, sameExcl ▸ history, sameExcl ▸ inputs _,
      by simp [count]; omega, nonempty, by simpa [List.length_cons] using slots,
      representable, sameExcl ▸ debts _, ready _, headerCommit, target _,
      samePeers ▸ roster, versions, withdrawn, memberStanding _, publishedOK, frozen, ordered⟩
    · intro role hReq
      refine ⟨clean, List.mem_cons_self .., cleanAssign, List.mem_cons_self .., vrC, hVrCMem,
        entrySelectsAll _ role hReq, tipOK, cleanCommit, by simp [recordOriginal], hVrCId, hVrCSucc,
        hVrCAssign, hVrCLedger, hVrCRead, hVrCTip, ?_⟩
      intro id hid; simpa [saveCopies] using hCleanSettled id hid
    · intro r hr
      rcases List.mem_cons.mp hr with rfl | hrOld
      · exact ⟨clean.id, clean.commit, by simp [recordOriginal], vrC, hVrCMem, hVrCId, hVrCAssign,
          hVrCLedger, hVrCRead, hVrCPrior⟩
      · have hDispB2 : ReviewReworkProgress.dispositionsPresent (ledger b2.board r.id) r = true := by
          simpa [b2, nextBatch, syncedBoard, ReviewReworkProgress.dispositionsPresent,
            ReviewReworkProgress.settled, ReviewReworkProgress.latest, ledger] using hProd2.1 r hrOld
        obtain ⟨origID, origCommit, hOrig, vr, hVrMem, hVrId, hVrAssign, hVrLed, hVrRead⟩ :=
          entryPriorViews b2 r hrOld hrOld hDispB2
        refine ⟨origID, origCommit, hOrig, vr, hVrMem, hVrId, hVrAssign, hVrLed, hVrRead, ?_⟩
        apply List.all_eq_true.mpr
        intro k hk
        obtain ⟨rec, hLatestT2, hOk2⟩ := hProd2.2.1 r hrOld k hk
        have hLatestB2 : ReviewReworkProgress.latest (ledger b2.board r.id) k = some rec := by
          simpa [b2, nextBatch, syncedBoard, ledger, ReviewReworkProgress.latest] using hLatestT2
        exact recordCloseReady_not_blocking origsF _ r.id k rec origID origCommit (r.gate k.finding) hOrig hLatestB2 hOk2
  have mkAdm3 : ∀ (disp : Nat → Dispatch.Dp) (facts : Nat → DispatchAcceptFacts) (t1 : ReviewBatchDispositions.Board),
      ReviewBatchDispositions.AdvanceProduced (fun _ _ _ => true) c1.window (c1.published ++ active.runs) (observedBoard active.board c1) t1 →
      ∀ (nextTable : ReviewCopyProgress.Table),
      (∀ id ∈ nextRun.taskIDs, completeCopy (ReviewRun.enc (nextTable id)) = true) →
      let b1 := nextBatch active c1 slot t1
      let b1' := {b1 with board := applyFixes wFix b1.board priorFixes, runs := nextAssign :: b1.runs}
      OpsAdmissible post ops3
        (.rework p rs later b1' origs1' (saveCopies copies nextAssign.id nextTable)
          (nextRun :: shared :: olderNodes) source nextCycle
          {reclExecs with dispatch := disp, dispatchFacts := facts} reclaimedRows [change]) := by
    intro disp facts t1 hProd1 nextTable hNextSettled b1 b1'
    exact OpsAdmissible.publish listed included hReclRowIn memberRowID nonemptyDelivCommit
      (by simpa [pubExecs, pubRows, hRecEq, letRec] using mkAdm4 disp facts t1 hProd1 nextTable hNextSettled)
  have mkAdm1With : ∀ (t1 : ReviewBatchDispositions.Board),
      ReviewBatchDispositions.AdvanceProduced (fun _ _ _ => true) c1.window (c1.published ++ active.runs) (observedBoard active.board c1) t1 →
      ∀ (disp0 : Nat → Dispatch.Dp) (facts0 : Nat → DispatchAcceptFacts),
      (∀ pk ∈ priorFixes, ∃ (runNode : ReviewConclusion.Node) (col : Nat),
        origs1 pk.1.id = some (runNode.id, runNode.commit) ∧
        fixDispatchEligible c1.change.target (shared :: olderNodes) c1.change.target runNode = true ∧
        FixDispatchAvailable dpParams (disp0 pk.2.task) (facts0 pk.2.task) (cycle pk.2.task) col) →
      OpsAdmissible post ops1
        (.rework p rs later (nextBatch active c1 slot t1) origs1 copies (shared :: olderNodes) source cycle
          {execs with dispatch := disp0, dispatchFacts := facts0} rows []) := by
    intro t1 hProd1 disp0 facts0 hAvail0
    refine submitFixes_admissible dpParams wFix priorFixes _ _ _ _ _ _ _ _ _ _ _ _ _
      (fun pk hpk => ⟨(priorFixValid pk hpk).1, (priorFixValid pk hpk).2.1, (priorFixValid pk hpk).2.2.1, hAvail0 pk hpk⟩)
      (fun task => by
        have hi := hProd1.2.2.2.2.2 task; have hTot := cardRoom task
        simp only [nextBatch, syncedBoard, observedBoard, writeBudget] at hi hTot ⊢; omega) ?_
    intro disp facts
    apply OpsAdmissible.followup shared olderNodes chainValid nextOrigOK nextNamed nextFresh
      nextLink sharedCommit nextBinding nextCommit nextPass nextRoster nextUnique nextNonempty
      sharedNonempty sharedSettled nextCopyReady
    intro nextTable _ hNextSettled
    exact OpsAdmissible.reclaim can listed included (by simp) (mkAdm3 disp facts t1 hProd1 nextTable hNextSettled)
  have mkAdm1 : ∀ (t1 : ReviewBatchDispositions.Board),
      ReviewBatchDispositions.AdvanceProduced (fun _ _ _ => true) c1.window (c1.published ++ active.runs) (observedBoard active.board c1) t1 →
      OpsAdmissible post ops1
        (.rework p rs later (nextBatch active c1 slot t1) origs1 copies (shared :: olderNodes) source cycle execs rows []) :=
    fun t1 hProd1 => mkAdm1With t1 hProd1 execs.dispatch execs.dispatchFacts (fun pk hpk => (priorFixValid pk hpk).2.2.2.1)
  have hSharedOrig1' : origs1' rShared.id = some (shared.id, shared.commit) := by
    have hNe : rShared.id ≠ nextAssign.id := by
      intro hEq
      have hSame := nextOrigOK (shared.id, shared.commit) (by simpa [← hEq] using hSharedOrig1)
      exact nextFresh shared (List.mem_cons_self ..) (congrArg Prod.fst hSame)
    simpa [origs1', recordOriginal, hNe] using hSharedOrig1
  have hSharedOrig2 : recordOriginals origs1' pub2 rShared.id = some (shared.id, shared.commit) :=
    recordOriginals_preserves origs1' pub2 rShared.id (shared.id, shared.commit) hSharedOrig1'
      (fun pr hPr hIdEq => ((pubValid2 pr hPr).2.2 _ (by simpa [hIdEq] using hSharedOrig1')).symm)
  have hSharedOrigF : origsF rShared.id = some (shared.id, shared.commit) := by
    have hNe : rShared.id ≠ cleanAssign.id := by
      intro hEq
      have hSame := cleanOrigOK (shared.id, shared.commit) (by simpa [← hEq] using hSharedOrig2)
      exact cleanFresh shared (by simp) (congrArg Prod.fst hSame)
    simp [origsF, recordOriginal, hNe, hSharedOrig2]
  have hRec1NotReady : okRec rShared.id k1 rec1 = false := by
    simp [okRec, recordCloseReady, hSharedOrigF, hRec1Conf]
  have hSharedInPrior : (rShared, k1) ∈ priorFixes :=
    priorFixCovers rShared hSharedRun k1 hK1Assigned rec1 hRec1 hRec1NotReady
  have hAdm0 : OpsAdmissible post ops0
      (.rework p rs later active origs copies (shared :: olderNodes) source cycle execs rows []) :=
    OpsAdmissible.advance (fun _ _ _ => true) last limit sizes unclosed (by omega) (by omega)
      (fun task => by have := cardRoom task; omega) aligned1 prev1 diff1
      valid1 reason1 attr1 settled1
      (fun r hr k hk hF => authors1 r hr k hk (by cases h : ReviewReworkProgress.latest (ledger (observedBoard active.board c1) r.id) k <;> simp [h] at hF ⊢))
      (fun _ _ _ _ _ _ _ => rfl) pubMatch1 pubValid1 mkAdm1
  refine ⟨stale_base_refuses_fix_dispatch c1.change.target c1.change.previous (shared :: olderNodes) shared (by rw [prev1]; exact diff1.symm),
    hSharedInPrior,
    rework_ops_can_finish _ ops0 mkEntry basis pages o header actor live hAdm0,
    fun t1 hProd1 => by
      let b1 := nextBatch active c1 slot t1
      let dpP : Dispatch.Dp :=
        ⟨(execs.dispatch m1).round + 1,
          if (execs.dispatch m1).bound = true then (execs.dispatch m1).epoch + 1 else 1,
          true, 1, 0, false, false, false, false, false⟩
      let prepExecs : ReworkExecState :=
        {execs with
          dispatch := updateDp execs.dispatch m1 dpP
          dispatchFacts := updateDispatchFacts execs.dispatchFacts m1 ⟨true, cycle m1, true⟩}
      let dpPAcc : Dispatch.Dp := {dpP with ph := 3, racc := true}
      let expExecs : ReworkExecState :=
        {prepExecs with
          dispatchFacts := updateDispatchFacts prepExecs.dispatchFacts m1
            {prepExecs.dispatchFacts m1 with beforeDeadline := false}}
      have hLatestB1 : ReviewReworkProgress.latest (ledger b1.board rShared.id) k1 = some rec1 :=
        hProd1.2.2.2.1 rShared.id k1 rec1 (by simpa [observedBoard, ledger, ReviewReworkProgress.latest] using hRec1) rfl
      have hRPos : 0 < dpP.round := by dsimp [dpP]; omega
      have hEPos : 0 < dpP.epoch := by dsimp [dpP]; split <;> omega
      have hRRm : dpP.round ≤ dpParams "maxRound" := hM1RmR
      have hERm : dpP.epoch ≤ dpParams "maxEpoch" := hM1RmE
      have hSharedNamed : shared.id ≠ "" := by cases chainValid <;> assumption
      have hSharedUnref := ReviewConclusion.tip_unreferenced chainValid
      have hSharedElig : fixDispatchEligible b1.head (shared :: olderNodes) c1.change.target shared = true := by
        change fixDispatchEligible c1.change.target (shared :: olderNodes) c1.change.target shared = true
        simp only [fixDispatchEligible, Bool.and_eq_true, decide_eq_true_eq, List.any_eq_true, List.all_eq_true]
        refine ⟨⟨trivial, ⟨shared, List.mem_cons_self .., by simp⟩⟩, ?_⟩
        intro n hn
        simp only [bne_iff_ne, ne_eq]
        intro hPrevEq
        have hRef : ReviewConclusion.referenced (shared :: olderNodes) shared.id = true := by
          apply List.any_eq_true.mpr
          exact ⟨n, hn, by simp [hPrevEq, hSharedNamed]⟩
        rw [hSharedUnref] at hRef
        cases hRef
      have hStepPrep : ∀ col1 : Nat, col1 < 2 →
          JointStep (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle execs rows [])
            (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle prepExecs rows []) := by
        intro col1 hCol1
        have hPrep : step Dispatch.M dpParams (Dispatch.enc (execs.dispatch m1))
            ⟨"prepare", [enumV 0, enumV col1, boolV true, boolV true]⟩ = some (Dispatch.enc dpP) := by
          rw [Dispatch.step_prepare, ite_eq_left_iff]
          intro h; exact absurd ⟨by omega, by omega, by omega, rfl, hM1Free, rfl, hM1RmR, hM1RmE⟩ h
        exact .prepareFixDispatch m1 rShared k1 c1.change.target shared dpParams col1 true dpP
          (by simpa [b1, nextBatch] using hSharedRun) hK1Assigned hK1Task hSharedOrig1 hSharedElig hPrep
      have hPendP : Dispatch.Pend (prepExecs.dispatch m1) := Or.inl (by simp [prepExecs, updateDp, dpP])
      have hStepAcc : JointStep
          (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle prepExecs rows [])
          (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle
            {prepExecs with dispatch := updateDp prepExecs.dispatch m1 dpPAcc} rows []) := by
        refine .acceptFixDispatch m1 dpParams dpP.round dpP.epoch dpPAcc (by simp [prepExecs, updateDp, dpP]) ?_
        rw [Dispatch.step_accept]
        have hCond : dpP.round ≤ dpParams "maxRound" ∧ dpP.epoch ≤ dpParams "maxEpoch" ∧
            Dispatch.Fenced (prepExecs.dispatch m1) dpP.round dpP.epoch ∧
            (prepExecs.dispatchFacts m1).recordMatches = true ∧
            decide ((prepExecs.dispatchFacts m1).dispatchCycle = cycle m1) = true ∧
            ((prepExecs.dispatch m1).ph = 3 ∨ (prepExecs.dispatch m1).ph = 4 ∨
              Dispatch.Pend (prepExecs.dispatch m1) ∧ (prepExecs.dispatchFacts m1).beforeDeadline = true) :=
          ⟨hRRm, hERm, ⟨by simp [prepExecs, updateDp, dpP], by omega, by omega, by simp [prepExecs, updateDp], by simp [prepExecs, updateDp]⟩,
            by simp [prepExecs, updateDispatchFacts], by simp [prepExecs, updateDispatchFacts],
            Or.inr (Or.inr ⟨hPendP, by simp [prepExecs, updateDispatchFacts]⟩)⟩
        split
        · simp [dpPAcc, prepExecs, updateDp]
        · exact absurd hCond ‹_›
      have hAdmAcc : OpsAdmissible post ops1
          (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle
            {prepExecs with dispatch := updateDp prepExecs.dispatch m1 dpPAcc} rows []) := by
        have hEqUpd : updateDp prepExecs.dispatch m1 dpPAcc = updateDp execs.dispatch m1 dpPAcc := by
          funext x; by_cases hx : x = m1 <;> simp [prepExecs, updateDp, hx]
        have hEqState : ({prepExecs with dispatch := updateDp prepExecs.dispatch m1 dpPAcc} : ReworkExecState) =
            {execs with dispatch := updateDp execs.dispatch m1 dpPAcc, dispatchFacts := prepExecs.dispatchFacts} := by
          cases execs; simp [prepExecs, hEqUpd]
        rw [hEqState]
        refine mkAdm1With t1 hProd1 (updateDp execs.dispatch m1 dpPAcc) prepExecs.dispatchFacts (fun pk hpk => ?_)
        obtain ⟨rn, col, hO, hEl, hAv⟩ := (priorFixValid pk hpk).2.2.2.1
        refine ⟨rn, col, hO, hEl, ?_⟩
        by_cases hEq : pk.2.task = m1
        · subst hEq
          exact Or.inr (Or.inr ⟨by simp [updateDp, dpPAcc, dpP], by simp [updateDp, dpPAcc],
            by simp [updateDp, dpPAcc, dpP],
            by simp [updateDp, dpPAcc, hRPos], by simp [updateDp, dpPAcc, hEPos],
            by simp [updateDp, dpPAcc, hRRm], by simp [updateDp, dpPAcc, hERm],
            by simp [prepExecs, updateDispatchFacts]⟩)
        · simpa [prepExecs, updateDp, updateDispatchFacts, hEq] using hAv
      have hAdmPrep : OpsAdmissible post (.acceptFixDispatch m1 dpParams :: ops1)
          (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle prepExecs rows []) :=
        OpsAdmissible.acceptFixDispatch
          (by simp [prepExecs, updateDp, dpP]) (by simp [prepExecs, updateDp, dpP])
          (by simp [prepExecs, updateDp, dpP])
          (by simp [prepExecs, updateDp, hRPos]) (by simp [prepExecs, updateDp, hEPos])
          (by simp [prepExecs, updateDp, hRRm]) (by simp [prepExecs, updateDp, hERm])
          (by simp [prepExecs, updateDispatchFacts]) (by simp [prepExecs, updateDispatchFacts])
          (by simp [prepExecs, updateDispatchFacts]) (by simpa [dpPAcc, prepExecs, updateDp] using hAdmAcc)
      have hStepExp : JointStep
          (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle prepExecs rows [])
          (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle expExecs rows []) :=
        .expireFixDispatch m1 hPendP (by simp [prepExecs, updateDispatchFacts])
      have hExpBlocks : ∀ dpAcc : Dispatch.Dp, dpAcc.ph = 3 →
          ¬ JointStep (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle expExecs rows [])
            (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle
              {expExecs with dispatch := updateDp expExecs.dispatch m1 dpAcc} rows []) :=
        fun dpAcc hPh3 => expired_pending_dispatch_blocks_accept_step p rs later b1 origs1 copies
          (shared :: olderNodes) source cycle expExecs rows [] m1 dpAcc
          (Or.inl (by simp [expExecs, prepExecs, updateDp, dpP])) hPh3
          (by simp [expExecs, updateDispatchFacts])
      exact ⟨hLatestB1,
        rework_ops_can_finish _ ops1 mkEntry basis pages o header actor live (mkAdm1 t1 hProd1),
        hStepPrep,
        fun e => confirmed_or_unverifiable_cannot_finish_rework p rs e later b1 origs1 copies
          (shared :: olderNodes) source cycle prepExecs rows rShared (by simpa [b1, nextBatch] using hSharedRun)
          k1 hK1Assigned rec1 hLatestB1 (Or.inl hRec1Conf),
        fun orig1 hPair => prepared_dispatch_blocks_submit_step p rs later b1 origs1 copies
          (shared :: olderNodes) source cycle prepExecs rows [] rShared orig1
          (by simp [prepExecs, updateDp, dpP, hPair, hK1Task])
          (by simp [prepExecs, updateDp, dpP, hPair, hK1Task]),
        hStepAcc,
        rework_ops_can_finish _ ops1 mkEntry basis pages o header actor live hAdmAcc,
        rework_ops_can_finish _ (.acceptFixDispatch m1 dpParams :: ops1) mkEntry basis pages o header actor live hAdmPrep,
        hStepExp,
        hExpBlocks dpPAcc rfl,
        hExpBlocks,
        fun nextTable hNextSettled =>
          ⟨by simpa [JointReviewProgress.goals, hReclGoals] using rework_ops_can_finish _ ops3 mkEntry basis pages o header actor
                (by simpa [JointReviewProgress.goals, hReclGoals] using live) (mkAdm3 execs.dispatch execs.dispatchFacts t1 hProd1 nextTable hNextSettled),
           by simpa [JointReviewProgress.goals, hPubGoals] using rework_ops_can_finish _ ops4 mkEntry basis pages o header actor
                (by simpa [JointReviewProgress.goals, hPubGoals] using live) (mkAdm4 execs.dispatch execs.dispatchFacts t1 hProd1 nextTable hNextSettled)⟩⟩⟩

def audited := [
  ``stale_base_refuses_fix_dispatch, ``superseded_run_refuses_fix_dispatch,
  ``wrong_dispatch_auth_refuses_exec, ``derive_fix_dispatch_auth,
  ``prepared_dispatch_blocks_submit_step, ``expired_pending_dispatch_blocks_accept_step,
  ``wrong_cycle_pending_dispatch_blocks_accept_step, ``mismatched_record_pending_dispatch_blocks_accept_step,
  ``nonfix_pending_dispatch_blocks_accept_step, ``prepared_submitFix_accepts_same_round,
  ``build_rework_suffix, ``rework_ops_can_finish,
  ``http_two_round_rework_all_cuts_can_finish]

end KanderFormal.Proofs.JointReviewReworkOps
