import KanderFormal.Proofs.JointReviewProgress
import KanderFormal.Proofs.Dispatch

/-! State-driven rework continuation (`ReworkOp`, `OpsAdmissible`,
`build_rework_suffix`, `rework_ops_can_finish`), dispatch-authorization
derivation (`fixDispatchEligible`, `derive_fix_dispatch_auth`), and multi-cut
HTTP rework instantiation on the unified `JointStep` transition relation. -/
namespace KanderFormal.Proofs.JointReviewReworkOps

open KanderFormal WorkflowProgress ReviewedDelivery ReviewBatchClosure ReviewBatchDispositions
open ReviewAdvanceRounds ReviewCopyProgress ReviewConclusion
open ReviewBatchSchedule (Slot Action order)
open JointReviewProgress

/-- Closure-readiness predicate for a prior-run disposition record against `origs`:
false for `confirmed`, `unverifiable`, or `equalFix`, true otherwise. -/
def recordCloseReady (origs : Nat → Option (String × String))
    (runID : Nat) (_ : ReviewReworkProgress.Pair) (rec : ReviewReworkProgress.Record) : Bool :=
  match origs runID with
  | none => true
  | some (_, origCommit) =>
    rec.status != .confirmed && rec.status != .unverifiable &&
      !(rec.status == .fixed && rec.evidence.fixCommit == origCommit)

theorem recordCloseReady_not_blocking (origs : Nat → Option (String × String))
    (s : ReviewReworkProgress.Ledger) (runID : Nat) (k : ReviewReworkProgress.Pair)
    (rec : ReviewReworkProgress.Record) (origID origCommit : String) (must : Bool)
    (hOrig : origs runID = some (origID, origCommit))
    (hLatest : ReviewReworkProgress.latest s k = some rec)
    (hOk : recordCloseReady origs runID k rec = true) :
    !actionBlocksClose (ReviewConclusion.latestAction s k origCommit must false) = true := by
  simp only [recordCloseReady, hOrig] at hOk
  simp only [ReviewConclusion.latestAction, hLatest, bind, Option.bind]
  cases hSt : rec.status <;> cases hEq : (rec.evidence.fixCommit == origCommit) <;>
    cases must <;> cases (rec.mechanical != "") <;> simp [hSt, hEq] at hOk ⊢ <;> decide

theorem recordCloseReady_of_fixed_diff (origs : Nat → Option (String × String))
    (runID : Nat) (k : ReviewReworkProgress.Pair) (rec : ReviewReworkProgress.Record)
    (hFixed : rec.status = .fixed)
    (hDiff : ∀ origID origCommit, origs runID = some (origID, origCommit) → rec.evidence.fixCommit ≠ origCommit) :
    recordCloseReady origs runID k rec = true := by
  unfold recordCloseReady
  cases hO : origs runID with
  | none => rfl
  | some p => simp [hFixed, beq_false_of_ne (hDiff p.1 p.2 hO)]

theorem stale_base_refuses_fix_dispatch (activeHead baseCommit : String)
    (chain : List ReviewConclusion.Node) (runNode : ReviewConclusion.Node)
    (hStale : baseCommit ≠ activeHead) :
    fixDispatchEligible activeHead chain baseCommit runNode = false := by
  simp [fixDispatchEligible, hStale]

theorem superseded_run_refuses_fix_dispatch (activeHead baseCommit : String)
    (chain : List ReviewConclusion.Node) (runNode succ : ReviewConclusion.Node)
    (hSucc : succ ∈ chain) (hPrev : succ.previous = runNode.id) :
    fixDispatchEligible activeHead chain baseCommit runNode = false := by
  have hAll : chain.all (fun n => n.previous != runNode.id) = false := by
    apply Bool.eq_false_iff.mpr; intro h
    have := List.all_eq_true.mp h succ hSucc; simp [hPrev] at this
  simp [fixDispatchEligible, hAll]

theorem wrong_dispatch_auth_refuses_exec (params : Params) (dp : Dispatch.Dp) (ar ae : Nat)
    (hBound : dp.bound = true) (hWrong : ar ≠ dp.round ∨ ae ≠ dp.epoch) :
    step Dispatch.M params (Dispatch.enc dp)
      ⟨"exec", [natV ar, natV ae, boolV true, boolV true, boolV true]⟩ = none := by
  rw [Dispatch.step_exec]
  split
  · rename_i h
    rcases h.2.2 with ⟨hUnb, _⟩ | ⟨hFenc, _⟩
    · simp [hBound] at hUnb
    · rcases hWrong with hR | hE
      · exact absurd hFenc.2.2.2.1 hR
      · exact absurd hFenc.2.2.2.2 hE
  · rfl

/-- Card dispatch availability for a post-advance fix submission: either the card
is unbound or in a terminal dispatch phase with room to prepare and accept a fresh
fix round, or it already holds an open accepted dispatch that can be reused. -/
def FixDispatchAvailable (params : Params) (dp : Dispatch.Dp) (col : Nat) : Prop :=
  (col < 2 ∧ (dp.bound = false ∨ Dispatch.Term dp) ∧
    dp.round + 1 ≤ params "maxRound" ∧ (if dp.bound = true then dp.epoch + 1 else 1) ≤ params "maxEpoch") ∨
  (dp.bound = true ∧ dp.ph = 3 ∧ 0 < dp.round ∧ 0 < dp.epoch ∧
    dp.round ≤ params "maxRound" ∧ dp.epoch ≤ params "maxEpoch")

/-- Derive an author-write-authorized `Dispatch.Dp` state and `(authRound, authEpoch)`
through the production `Machines.Dispatch` kernel: either `prepare(fix) → accept → exec`
on an unbound/terminal card, or direct `exec` on an existing accepted dispatch. -/
theorem derive_fix_dispatch_auth (params : Params) (dp : Dispatch.Dp) (col : Nat)
    (hAvail : FixDispatchAvailable params dp col) :
    ∃ dpAcc ar ae,
      FixDispatchAvailable params dpAcc col ∧
      step Dispatch.M params (Dispatch.enc dpAcc)
        ⟨"exec", [natV ar, natV ae, boolV true, boolV true, boolV true]⟩ = some (Dispatch.enc dpAcc) ∧
      ((∃ dpPrep,
          step Dispatch.M params (Dispatch.enc dp) ⟨"prepare", [enumV 0, enumV col, boolV true, boolV true]⟩ =
            some (Dispatch.enc dpPrep) ∧
          step Dispatch.M params (Dispatch.enc dpPrep)
            ⟨"accept", [natV ar, natV ae, boolV true, boolV true, boolV true]⟩ = some (Dispatch.enc dpAcc)) ∨
       (dpAcc = dp ∧ ar = dp.round ∧ ae = dp.epoch)) := by
  rcases hAvail with ⟨hCol, hFree, hRmR, hRmE⟩ | ⟨hB, hPh, hR, hE, hRmR, hRmE⟩
  · let ar := dp.round + 1
    let ae := if dp.bound = true then dp.epoch + 1 else 1
    let dpPrep : Dispatch.Dp := ⟨ar, ae, true, 1, 0, false, false, false, false, false⟩
    let dpAcc : Dispatch.Dp := {dpPrep with ph := 3, racc := true}
    have hAePos : ae ≠ 0 := by dsimp [ae]; split <;> omega
    have hPrep : step Dispatch.M params (Dispatch.enc dp)
        ⟨"prepare", [enumV 0, enumV col, boolV true, boolV true]⟩ = some (Dispatch.enc dpPrep) := by
      rw [Dispatch.step_prepare, ite_eq_left_iff]
      intro h; exact absurd ⟨by omega, by omega, by omega, rfl, hFree, rfl, hRmR, hRmE⟩ h
    have hAcc : step Dispatch.M params (Dispatch.enc dpPrep)
        ⟨"accept", [natV ar, natV ae, boolV true, boolV true, boolV true]⟩ = some (Dispatch.enc dpAcc) := by
      rw [Dispatch.step_accept]
      have hPend : Dispatch.Pend dpPrep := Or.inl rfl
      have hCond : ar ≤ params "maxRound" ∧ ae ≤ params "maxEpoch" ∧ Dispatch.Fenced dpPrep ar ae ∧
          true = true ∧ true = true ∧ (dpPrep.ph = 3 ∨ dpPrep.ph = 4 ∨ Dispatch.Pend dpPrep ∧ true = true) :=
        ⟨hRmR, hRmE, ⟨rfl, by omega, hAePos, rfl, rfl⟩, rfl, rfl, Or.inr (Or.inr ⟨hPend, rfl⟩)⟩
      split
      · simp [dpAcc]
      · exact absurd hCond ‹_›
    have hExec : step Dispatch.M params (Dispatch.enc dpAcc)
        ⟨"exec", [natV ar, natV ae, boolV true, boolV true, boolV true]⟩ = some (Dispatch.enc dpAcc) := by
      rw [Dispatch.step_exec, ite_eq_left_iff]
      intro h; exact absurd ⟨hRmR, hRmE, Or.inr ⟨⟨rfl, by omega, hAePos, rfl, rfl⟩, rfl, Or.inl rfl, Or.inr (Or.inr rfl), Or.inr rfl⟩⟩ h
    exact ⟨dpAcc, ar, ae, Or.inr ⟨rfl, rfl, by dsimp [dpAcc, dpPrep, ar]; omega, by dsimp [dpAcc, dpPrep]; omega, hRmR, hRmE⟩, hExec, Or.inl ⟨dpPrep, hPrep, hAcc⟩⟩
  · have hExec : step Dispatch.M params (Dispatch.enc dp)
        ⟨"exec", [natV dp.round, natV dp.epoch, boolV true, boolV true, boolV true]⟩ = some (Dispatch.enc dp) := by
      rw [Dispatch.step_exec, ite_eq_left_iff]
      intro h; exact absurd ⟨hRmR, hRmE, Or.inr ⟨⟨hB, by omega, by omega, rfl, rfl⟩, rfl, Or.inl hPh, Or.inr (Or.inr hPh), Or.inr hPh⟩⟩ h
    exact ⟨dp, dp.round, dp.epoch, Or.inr ⟨hB, hPh, hR, hE, hRmR, hRmE⟩, hExec, Or.inr ⟨rfl, rfl, rfl⟩⟩

/-- Direct `¬ JointStep` refusal: a bound card whose dispatch is still `prepared`
(`ph = 1`, not yet `accepted`) cannot submit an author disposition. -/
theorem prepared_dispatch_blocks_submit_step
    (p : Plan) (rs : List Slot) (later : List Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState)
    (rows : List SourceRow) (pending : List CycleChange)
    (r : ReviewReworkProgress.Run) (orig : ReviewReworkProgress.Record)
    (hBound : (execs.dispatch orig.pair.task).bound = true)
    (hPrep : (execs.dispatch orig.pair.task).ph = 1) :
    ¬ JointStep (.rework p rs later active origs copies chain source cycle execs rows pending)
      (.rework p rs later {active with board := store active.board r.id (ReviewReworkProgress.write (ledger active.board r.id) orig)}
        origs copies chain source cycle execs rows pending) := by
  intro hStep
  have hDiffBoard : store active.board r.id (ReviewReworkProgress.write (ledger active.board r.id) orig) ≠ active.board := by
    intro hEq
    have hLen := congrArg List.length (congrFun (congrArg ReviewBatchDispositions.Board.records hEq) r.id)
    simp [store, ReviewReworkProgress.write, ledger] at hLen
  generalize hS : JointState.rework p rs later active origs copies chain source cycle execs rows pending = s1 at hStep
  generalize hT : JointState.rework p rs later
    {active with board := store active.board r.id (ReviewReworkProgress.write (ledger active.board r.id) orig)}
    origs copies chain source cycle execs rows pending = s2 at hStep
  cases hStep with
  | publishCopies | prepareFixDispatch | acceptFixDispatch | publishReclaimedDelivery | refreshReworkMemberRevision =>
    cases hS; injection hT with _ _ _ hActive; exact hDiffBoard (congrArg ReviewAdvanceRounds.Batch.board hActive)
  | submitDisposition _ r' _ orig' params ar ae authOK _ _ =>
    cases hS
    injection hT with _ _ _ hActive _ _ _ _ _ _ _ _
    have hBoardEq : store active.board r'.id (ReviewReworkProgress.write (ledger active.board r'.id) orig') =
        store active.board r.id (ReviewReworkProgress.write (ledger active.board r.id) orig) := by
      have := congrArg ReviewAdvanceRounds.Batch.board hActive; simpa using this.symm
    have hRecEq := congrFun (congrArg ReviewBatchDispositions.Board.records hBoardEq) r.id
    have hSameId : r'.id = r.id := by
      cases Decidable.em (r'.id = r.id) with
      | inl h => exact h
      | inr hNe =>
        have hLen := congrArg List.length hRecEq
        simp [store, ReviewReworkProgress.write, ledger, Ne.symm hNe] at hLen
    have hOrigEq : orig' = orig := by
      simp [store, ReviewReworkProgress.write, ledger, hSameId] at hRecEq
      exact hRecEq
    subst hOrigEq
    rw [Dispatch.step_exec] at authOK
    split at authOK
    · rename_i hCond
      rcases hCond.2.2 with ⟨hUnb, _⟩ | ⟨_, _, _, _, hAuth⟩
      · simp [hBound] at hUnb
      · rcases hAuth with hF | hAcc
        · cases hF
        · omega
    · cases authOK
  | advanceBatch =>
    cases hS; injection hT with _ _ _ hActive _ _ _ _ _ _ _ _
    have hRev := congrArg ReviewAdvanceRounds.Batch.revision hActive
    simp [nextBatch] at hRev
  | reclaimDuringRework =>
    cases hS; injection hT with _ _ _ _ _ _ _ _ _ _ _ hPend
    have hLen := congrArg List.length hPend; simp at hLen
  | rebindDuringRework =>
    cases hS; injection hT with _ _ _ hActive _ _ _ _ _ _ _ _
    have hPR := congrArg ReviewAdvanceRounds.Batch.planRevision hActive; simp at hPR
  | followupRun =>
    cases hS; injection hT with _ _ _ hActive _ _ _ _ _ _ _ _
    have hLen := congrArg (fun b => b.runs.length) hActive; simp at hLen
  | finishRework | stepBatch | sealPlan | reclaimMember | rebindCycles | appendCycleBatch
  | prepareDelivery | discardDeliveryRoster | reserveDirect | startPagedUpload
  | storeUploadPart | repeatUploadPart | expireUpload | refreshUpload | handoffCoordinator
  | claimPagedUpload | deliverStep =>
    cases hS; try cases hT

private theorem plan_rebind_open_refusal (p : Plan) :
    planRebind p p.state true true true = some p.state := by
  have hFind : Machines.ReviewPlan.reviewPlanMachine.findEvent "rebind" = some Machines.ReviewPlan.rebindEvent := rfl
  simp [planRebind, step, hFind,
    Machines.ReviewPlan.rebindEvent, Machines.ReviewPlan.boolArgs, Machines.ReviewPlan.allArgs,
    Machines.ReviewPlan.andE, Machines.ReviewPlan.f, Machines.ReviewPlan.a,
    bindArgs, Ty.conforms, STy.conforms, boolV, Plan.state, lookup, eval, boolAnd,
    evalAssigns, applyUpdates]

/-- Pure data-only external rework operation inputs (no pre-proved `JointStep`
or `ReworkSuffix` values): a state-driven sequence of these operations can be
executed in ANY order by `build_rework_suffix` and `rework_ops_can_finish`. -/
inductive ReworkOp where
  | rebind (expectedPlanRev : Nat) (proposed : List (Nat × String))
  | reclaim (change : CycleChange)
  | publish (memberID : Nat) (delivCommit : String) (srcRow : SourceRow)
  | refresh (memberID : Nat) (rec : PublishedDeliveryRecord) (reviewCopy : State)
  | submitFix (w : ReviewReworkProgress.Run → ReviewReworkProgress.Window)
      (r : ReviewReworkProgress.Run) (k : ReviewReworkProgress.Pair)
  | advance (members : List String) (slot : Nat) (c : Correction)
      (pubOrigs : List (ReviewReworkProgress.Run × ReviewConclusion.Node))
  | followup (n : ReviewConclusion.Node) (runAssign : ReviewReworkProgress.Run)
      (parentRunID : Nat) (members : List String) (excluded : String → Bool)
      (obs : String → ReviewCopyProgress.Observation)

/-- Independent external admissibility facts for executing a `List ReworkOp`
from a `.rework` state: contains NO `JointStep`, `Path`, or `ReworkSuffix`
proofs; every guard evaluation and `JointStep` construction happens inside
`build_rework_suffix`. -/
inductive OpsAdmissible (post : JointState → Prop) : List ReworkOp → JointState → Prop
  | stop :
      post (.rework p rs later active origs copies chain source cycle execs rows []) →
      OpsAdmissible post [] (.rework p rs later active origs copies chain source cycle execs rows [])
  | rebind (nonempty : pending ≠ []) (casEq : expectedPlanRev = active.planRevision)
      (mapEq : proposed = expectedRebindMap pending) (planRoom : ReviewAdvanceEvidence.revisionWritable active.planRevision = true)
      (tail : OpsAdmissible post rest (.rework p rs later {active with planRevision := active.planRevision + 1}
        origs copies chain (rebindMembers source pending) cycle execs rows [])) :
      OpsAdmissible post (.rebind expectedPlanRev proposed :: rest)
        (.rework p rs later active origs copies chain source cycle execs rows pending)
  | reclaim (can : change.authority.canReclaim = true) (listed : change.member ∈ source.memberIDs)
      (included : source.excluded change.member = false) (fresh : change.member ∉ pending.map CycleChange.member)
      (tail : OpsAdmissible post rest (.rework p rs later active origs copies chain source
        (updateCycle cycle change.member change.newCycle)
        {execs with claimExec := updateCycle execs.claimExec change.member change.newExecutionID,
                    publishedDelivery := updateOpt execs.publishedDelivery change.member none}
        (advanceRowVersion rows change.member) (pending ++ [change]))) :
      OpsAdmissible post (.reclaim change :: rest)
        (.rework p rs later active origs copies chain source cycle execs rows pending)
  | publish (listed : memberID ∈ source.memberIDs) (included : source.excluded memberID = false)
      (inRows : srcRow ∈ rows) (sameID : srcRow.version.id = memberID) (nonemptyCommit : delivCommit ≠ "")
      (tail : OpsAdmissible post rest (.rework p rs later active origs copies chain source cycle
        {execs with
          publishedDelivery := updateOpt execs.publishedDelivery memberID
            (some ⟨memberID, execs.claimExec memberID, srcRow.version.generation, srcRow.version.revision + 1, delivCommit⟩)}
        (bumpRowRevision rows memberID) pending)) :
      OpsAdmissible post (.publish memberID delivCommit srcRow :: rest)
        (.rework p rs later active origs copies chain source cycle execs rows pending)
  | refresh (listed : memberID ∈ source.memberIDs) (included : source.excluded memberID = false)
      (hasPub : execs.publishedDelivery memberID = some rec) (sameMember : rec.memberID = memberID)
      (matchesExec : rec.executionID = execs.claimExec memberID)
      (matchesGen : ∀ r ∈ rows, r.version.id = memberID → rec.generation = r.version.generation)
      (matchesRev : ∀ r ∈ rows, r.version.id = memberID → r.version.revision = rec.publishedRevision)
      (tail : OpsAdmissible post rest (.rework p rs later active origs copies chain source cycle
        {execs with deliveredExec := updateCycle execs.deliveredExec memberID rec.executionID,
                    deliveredGen := updateNat execs.deliveredGen memberID rec.generation}
        (applyReclaimedDelivery rows memberID (rec.publishedRevision + 1) (snapshotFromRecord rec reviewCopy)) pending)) :
      OpsAdmissible post (.refresh memberID rec reviewCopy :: rest)
        (.rework p rs later active origs copies chain source cycle execs rows pending)
  | submitFix
      (runNode : ReviewConclusion.Node) (params : Params) (col : Nat)
      (origMatch : origs r.id = some (runNode.id, runNode.commit))
      (eligible : fixDispatchEligible active.head chain active.head runNode = true)
      (avail : FixDispatchAvailable params (execs.dispatch k.task) col)
      (member : r ∈ active.runs) (assigned : k ∈ r.assigned) (ready : ReviewReworkProgress.Ready (w r) k)
      (room : active.board.revision k.task + 1 < 2^64)
      (tail : ∀ dpAcc : Dispatch.Dp, FixDispatchAvailable params dpAcc col →
        OpsAdmissible post rest (.rework p rs later
          {active with board := store active.board r.id (ReviewReworkProgress.write (ledger active.board r.id)
            (ReviewReworkProgress.makeFix (w r) r (ledger active.board r.id) k))}
          origs copies chain source cycle
          {execs with dispatch := updateDp execs.dispatch k.task dpAcc} rows pending)) :
      OpsAdmissible post (.submitFix w r k :: rest)
        (.rework p rs later active origs copies chain source cycle execs rows pending)
  | advance
      (ok : Nat → ReviewReworkProgress.Pair → ReviewReworkProgress.Record → Bool)
      (last : slot + 1 = active.plan.count) (limit : active.plan.count ≤ active.plan.closed.length)
      (sizes : active.plan.touched.length = active.plan.closed.length) (unclosed : active.plan.closed[slot]? = some false)
      (revRoom : active.revision + 1 < 2^64) (planRoom : active.planRevision + 1 < 2^64)
      (cardRoom : ∀ task, active.board.revision task + writeBudget task active.runs [c] < 2^64)
      (aligned : active.planTarget = active.head) (previous : c.change.previous = active.head) (different : c.change.target ≠ active.head)
      (valid : ReviewAdvanceEvidence.validCommit c.change.target = true) (reason : ReviewAdvanceEvidence.nonblank c.change.reason = true)
      (attributed : ReviewAdvanceEvidence.attributed members c.change = true) (settledRounds : c.settled active.runs = true)
      (authors : ∀ r ∈ c.published ++ active.runs, ∀ k ∈ r.assigned,
        (ReviewReworkProgress.latest (ledger (observedBoard active.board c) r.id) k).any (ok r.id k) = false →
        ReviewReworkProgress.Ready (c.window r) k)
      (fixOK : ∀ r ∈ c.published ++ active.runs, ∀ k ∈ r.assigned, ∀ rec : ReviewReworkProgress.Record,
        rec.status = .fixed → rec.evidence = (c.window r).fix k → ok r.id k rec = true)
      (pubMatch : pubOrigs.map Prod.fst = c.published)
      (pubValid : ∀ pr ∈ pubOrigs, pr.2.id ≠ "" ∧ pr.2.commit = c.change.previous ∧
        ∀ prev, origs pr.1.id = some prev → prev = (pr.2.id, pr.2.commit))
      (tail : ∀ t : ReviewBatchDispositions.Board,
        ReviewBatchDispositions.AdvanceProduced ok c.window (c.published ++ active.runs) (observedBoard active.board c) t →
        OpsAdmissible post rest
          (.rework p rs later (nextBatch active c slot t) (recordOriginals origs pubOrigs)
            copies chain source cycle execs rows pending)) :
      OpsAdmissible post (.advance members slot c pubOrigs :: rest)
        (.rework p rs later active origs copies chain source cycle execs rows pending)
  | followup
      (headNode : ReviewConclusion.Node) (olderNodes : List ReviewConclusion.Node)
      (chainValid : ReviewConclusion.Chain (headNode :: olderNodes))
      (consistent : ∀ prev, origs runAssign.id = some prev → prev = (n.id, n.commit))
      (named : n.id ≠ "") (fresh : ∀ old ∈ headNode :: olderNodes, old.id ≠ n.id)
      (link : n.previous = headNode.id ∧ n.reviewed = headNode.commit)
      (prevCommit : headNode.commit ≠ "")
      (binding : n.batch = headNode.batch ∧ n.role = headNode.role ∧
        n.reviewer = headNode.reviewer ∧ n.base = headNode.base)
      (commitEq : n.commit = active.head) (pass : n.success = true)
      (rosterOK : runMembers n.taskIDs members excluded = true)
      (uniqueTasks : n.taskIDs.Nodup) (nonemptyTasks : n.taskIDs ≠ [])
      (oldNonempty : headNode.taskIDs ≠ [])
      (parentSettled : ∀ id ∈ headNode.taskIDs, completeCopy (ReviewRun.enc (copies parentRunID id)) = true)
      (copyReady : ∀ id ∈ n.taskIDs, ReviewCopyProgress.Ready finalized (obs id))
      (tail : ∀ nextTable, ReviewConclusion.Chain (n :: headNode :: olderNodes) →
        (∀ id ∈ n.taskIDs, completeCopy (ReviewRun.enc (nextTable id)) = true) →
        OpsAdmissible post rest
          (.rework p rs later {active with runs := runAssign :: active.runs}
            (recordOriginal origs runAssign.id (n.id, n.commit))
            (saveCopies copies runAssign.id nextTable)
            (n :: headNode :: olderNodes) source cycle execs rows pending)) :
      OpsAdmissible post (.followup n runAssign parentRunID members excluded obs :: rest)
        (.rework p rs later active origs copies (headNode :: olderNodes) source cycle execs rows pending)

private theorem advance_step_of_facts
    (ok : Nat → ReviewReworkProgress.Pair → ReviewReworkProgress.Record → Bool)
    (p : Plan) (rs : List Slot) (later : List Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState) (rows : List SourceRow)
    (pending : List CycleChange) (members : List String) (slot : Nat) (c : Correction)
    (pubOrigs : List (ReviewReworkProgress.Run × ReviewConclusion.Node))
    (last : slot + 1 = active.plan.count) (limit : active.plan.count ≤ active.plan.closed.length)
    (sizes : active.plan.touched.length = active.plan.closed.length) (unclosed : active.plan.closed[slot]? = some false)
    (revRoom : active.revision + 1 < 2^64) (planRoom : active.planRevision + 1 < 2^64)
    (cardRoom : ∀ task, active.board.revision task + writeBudget task active.runs [c] < 2^64)
    (aligned : active.planTarget = active.head) (previous : c.change.previous = active.head)
    (different : c.change.target ≠ active.head) (valid : ReviewAdvanceEvidence.validCommit c.change.target = true)
    (reason : ReviewAdvanceEvidence.nonblank c.change.reason = true)
    (attributed : ReviewAdvanceEvidence.attributed members c.change = true) (settledRounds : c.settled active.runs = true)
    (authors : ∀ r ∈ c.published ++ active.runs, ∀ k ∈ r.assigned,
      (ReviewReworkProgress.latest (ledger (observedBoard active.board c) r.id) k).any (ok r.id k) = false →
      ReviewReworkProgress.Ready (c.window r) k)
    (fixOK : ∀ r ∈ c.published ++ active.runs, ∀ k ∈ r.assigned, ∀ rec : ReviewReworkProgress.Record,
      rec.status = .fixed → rec.evidence = (c.window r).fix k → ok r.id k rec = true)
    (pubMatch : pubOrigs.map Prod.fst = c.published)
    (pubValid : ∀ pr ∈ pubOrigs, pr.2.id ≠ "" ∧ pr.2.commit = c.change.previous ∧
      ∀ prev, origs pr.1.id = some prev → prev = (pr.2.id, pr.2.commit)) :
    ∃ t : ReviewBatchDispositions.Board,
      JointStep (.rework p rs later active origs copies chain source cycle execs rows pending)
        (.rework p rs later (nextBatch active c slot t) (recordOriginals origs pubOrigs)
          copies chain source cycle execs rows pending) ∧
      ReviewBatchDispositions.AdvanceProduced ok c.window (c.published ++ active.runs) (observedBoard active.board c) t := by
  obtain ⟨t, writes, accepted, hProd⟩ :=
    ReviewBatchDispositions.finish_and_advance_produced ok c.window (c.published ++ active.runs)
      (observedBoard active.board c) authors fixOK active.plan slot last limit (c.request active members)
      rfl previous (by simpa [Correction.request, previous] using different) valid reason attributed
      settledRounds sizes unclosed
  have capacity : ∀ task, t.revision task + copyWrites c task < 2^64 := by
    intro task; have hi := hProd.2.2.2.2.2 task; have budget := cardRoom task
    simp only [writeBudget, observedBoard] at budget hi; omega
  have checked := (ReviewBatchDispositions.check_action_revisions writes (fun task => by have := capacity task; omega)).1
  have copyRoom : ∀ task ∈ c.planCopies, ReviewAdvanceEvidence.revisionWritable (t.revision task) = true := by
    intro task hMem; have bound := capacity task; simp [copyWrites, hMem] at bound
    rw [ReviewAdvanceEvidence.revision_writable _ (by omega)]; exact decide_eq_true (by omega)
  have hRevW : ReviewAdvanceEvidence.revisionWritable active.revision = true := by
    rw [ReviewAdvanceEvidence.revision_writable _ (by omega)]; exact decide_eq_true (by omega)
  have hPlanW : ReviewAdvanceEvidence.revisionWritable active.planRevision = true := by
    rw [ReviewAdvanceEvidence.revision_writable _ (by omega)]; exact decide_eq_true (by omega)
  exact ⟨t, .advanceBatch members slot c pubOrigs t hRevW hPlanW (aligned.trans previous.symm)
    pubMatch pubValid checked copyRoom accepted, hProd⟩

private theorem submitFix_path_of_facts
    (p : Plan) (rs : List Slot) (later : List Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState) (rows : List SourceRow)
    (pending : List CycleChange) (w : ReviewReworkProgress.Run → ReviewReworkProgress.Window)
    (r : ReviewReworkProgress.Run) (k : ReviewReworkProgress.Pair)
    (runNode : ReviewConclusion.Node) (params : Params) (col : Nat)
    (origMatch : origs r.id = some (runNode.id, runNode.commit))
    (eligible : fixDispatchEligible active.head chain active.head runNode = true)
    (avail : FixDispatchAvailable params (execs.dispatch k.task) col)
    (member : r ∈ active.runs) (assigned : k ∈ r.assigned) (ready : ReviewReworkProgress.Ready (w r) k)
    (room : active.board.revision k.task + 1 < 2^64) :
    ∃ dpAcc : Dispatch.Dp, FixDispatchAvailable params dpAcc col ∧
      Path JointStep (.rework p rs later active origs copies chain source cycle execs rows pending)
        (.rework p rs later
          {active with board := store active.board r.id (ReviewReworkProgress.write (ledger active.board r.id)
            (ReviewReworkProgress.makeFix (w r) r (ledger active.board r.id) k))}
          origs copies chain source cycle
          {execs with dispatch := updateDp execs.dispatch k.task dpAcc} rows pending) := by
  obtain ⟨dpAcc, ar, ae, hAvailAcc, hExec, hVia⟩ := derive_fix_dispatch_auth params (execs.dispatch k.task) col avail
  have hRoomW : ReviewAdvanceEvidence.revisionWritable (active.board.revision (ReviewReworkProgress.makeFix (w r) r (ledger active.board r.id) k).pair.task) = true := by
    simp only [ReviewReworkProgress.makeFix]
    rw [ReviewAdvanceEvidence.revision_writable _ (by omega)]; exact decide_eq_true (by omega)
  have hSub : JointStep
      (.rework p rs later active origs copies chain source cycle {execs with dispatch := updateDp execs.dispatch k.task dpAcc} rows pending)
      (.rework p rs later {active with board := store active.board r.id (ReviewReworkProgress.write (ledger active.board r.id)
        (ReviewReworkProgress.makeFix (w r) r (ledger active.board r.id) k))} origs copies chain source cycle
        {execs with dispatch := updateDp execs.dispatch k.task dpAcc} rows pending) := by
    refine .submitDisposition w r member _ params ar ae ?_ hRoomW (ReviewReworkProgress.submit_fresh assigned ready)
    simpa [ReviewReworkProgress.makeFix, updateDp] using hExec
  refine ⟨dpAcc, hAvailAcc, ?_⟩
  rcases hVia with ⟨dpPrep, hPrep, hAcc⟩ | ⟨hEqDp, _, _⟩
  · have hStepPrep : JointStep (.rework p rs later active origs copies chain source cycle execs rows pending)
        (.rework p rs later active origs copies chain source cycle {execs with dispatch := updateDp execs.dispatch k.task dpPrep} rows pending) :=
      .prepareFixDispatch k.task r active.head runNode params col dpPrep origMatch eligible hPrep
    have hStepAcc : JointStep
        (.rework p rs later active origs copies chain source cycle {execs with dispatch := updateDp execs.dispatch k.task dpPrep} rows pending)
        (.rework p rs later active origs copies chain source cycle {execs with dispatch := updateDp execs.dispatch k.task dpAcc} rows pending) := by
      have hEqUpd : updateDp (updateDp execs.dispatch k.task dpPrep) k.task dpAcc = updateDp execs.dispatch k.task dpAcc := by
        funext x; by_cases hx : x = k.task <;> simp [updateDp, hx]
      rw [← hEqUpd]
      exact .acceptFixDispatch k.task params ar ae dpAcc (by simpa [updateDp] using hAcc)
    exact .cons hStepPrep (.cons hStepAcc (.cons hSub (.nil _)))
  · have hSameExecs : {execs with dispatch := updateDp execs.dispatch k.task dpAcc} = execs := by
      cases execs; simp only [ReworkExecState.mk.injEq, true_and]
      funext x; by_cases hx : x = k.task <;> simp [updateDp, hx, hEqDp]
    rw [hSameExecs] at hSub ⊢
    exact .cons hSub (.nil _)

theorem build_rework_suffix {post : JointState → Prop} {ops : List ReworkOp} {s0 : JointState}
    (hAdm : OpsAdmissible post ops s0) :
    ∃ sF, Path JointStep s0 sF ∧ post sF := by
  induction hAdm with
  | stop hPost => exact ⟨_, .nil _, hPost⟩
  | @rebind pending expectedPlanRev proposed rest p _ _ _ _ _ _ _ _ _ _ nonempty casEq mapEq planRoom _ ih =>
    obtain ⟨sF, tailPath, hPost⟩ := ih
    exact ⟨sF, .cons (.rebindDuringRework expectedPlanRev proposed nonempty planRoom
      (by subst casEq mapEq; simpa using plan_rebind_open_refusal p)) tailPath, hPost⟩
  | reclaim can listed included fresh _ ih =>
    obtain ⟨sF, tailPath, hPost⟩ := ih
    exact ⟨sF, .cons (.reclaimDuringRework _ can listed included fresh) tailPath, hPost⟩
  | publish listed included inRows sameID nonemptyCommit _ ih =>
    obtain ⟨sF, tailPath, hPost⟩ := ih
    exact ⟨sF, .cons (.publishReclaimedDelivery _ _ _ listed included inRows sameID nonemptyCommit) tailPath, hPost⟩
  | refresh listed included hasPub sameMember matchesExec matchesGen matchesRev _ ih =>
    obtain ⟨sF, tailPath, hPost⟩ := ih
    exact ⟨sF, .cons (.refreshReworkMemberRevision _ _ _ listed included hasPub sameMember matchesExec matchesGen matchesRev) tailPath, hPost⟩
  | submitFix runNode params col origMatch eligible avail member assigned ready room _ ih =>
    obtain ⟨dpAcc, hAvailAcc, prefPath⟩ := submitFix_path_of_facts _ _ _ _ _ _ _ _ _ _ _ _ _ _ _
      runNode params col origMatch eligible avail member assigned ready room
    obtain ⟨sF, tailPath, hPost⟩ := ih dpAcc hAvailAcc
    exact ⟨sF, prefPath.append tailPath, hPost⟩
  | advance ok last limit sizes unclosed revRoom planRoom cardRoom aligned previous different valid reason attributed
      settledRounds authors fixOK pubMatch pubValid _ ih =>
    obtain ⟨t, sStep, hProd⟩ := advance_step_of_facts ok _ _ _ _ _ _ _ _ _ _ _ _ _ _ _ _
      last limit sizes unclosed revRoom planRoom cardRoom aligned previous different valid reason attributed
      settledRounds authors fixOK pubMatch pubValid
    obtain ⟨sF, tailPath, hPost⟩ := ih t hProd
    exact ⟨sF, .cons sStep tailPath, hPost⟩
  | followup headNode olderNodes chainValid consistent named fresh link prevCommit binding commitEq pass rosterOK uniqueTasks nonemptyTasks
      oldNonempty parentSettled copyReady _ ih =>
    obtain ⟨ranOK, nextChain, nextTable, visitsOK, copiesComplete⟩ :=
      ReviewConclusion.publish_successor _ headNode olderNodes chainValid named fresh
        link prevCommit binding _ _ _ commitEq pass rosterOK
        uniqueTasks nonemptyTasks _ oldNonempty parentSettled _ copyReady
    have copiesAll : _ = true := (Bool.and_eq_true _ _ |>.mp copiesComplete).2
    have hSettled : ∀ id ∈ _, completeCopy (ReviewRun.enc (nextTable id)) = true :=
      fun id hid => List.all_eq_true.mp copiesAll id hid
    obtain ⟨sF, tailPath, hPost⟩ := ih nextTable nextChain hSettled
    exact ⟨sF, .cons (.followupRun _ _ _ _ _ true true _ nextTable consistent ranOK visitsOK) tailPath, hPost⟩

private theorem submitFixes_admissible {post : JointState → Prop}
    (dpParams : Params) (w : ReviewReworkProgress.Run → ReviewReworkProgress.Window)
    (pks : List (ReviewReworkProgress.Run × ReviewReworkProgress.Pair)) (rest : List ReworkOp)
    (p : Plan) (rs : List Slot) (later : List Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState) (rows : List SourceRow) (pending : List CycleChange)
    (hMem : ∀ pk ∈ pks, pk.1 ∈ active.runs ∧ pk.2 ∈ pk.1.assigned ∧ ReviewReworkProgress.Ready (w pk.1) pk.2 ∧
      ∃ (runNode : ReviewConclusion.Node) (col : Nat),
        origs pk.1.id = some (runNode.id, runNode.commit) ∧
        fixDispatchEligible active.head chain active.head runNode = true ∧
        FixDispatchAvailable dpParams (execs.dispatch pk.2.task) col)
    (hRoom : ∀ task, active.board.revision task + pks.length < 2^64)
    (hTail : ∀ disp : Nat → Dispatch.Dp,
      OpsAdmissible post rest (.rework p rs later {active with board := applyFixes w active.board pks} origs copies chain source cycle {execs with dispatch := disp} rows pending)) :
    OpsAdmissible post ((pks.map fun pk => ReworkOp.submitFix w pk.1 pk.2) ++ rest)
      (.rework p rs later active origs copies chain source cycle execs rows pending) := by
  induction pks generalizing active execs with
  | nil => exact hTail execs.dispatch
  | cons pk qs ih =>
    obtain ⟨hIn, hAss, hRdy, runNode, col, hOrig, hElig, hAvail⟩ := hMem pk (by simp)
    refine OpsAdmissible.submitFix runNode dpParams col hOrig hElig hAvail
      hIn hAss hRdy (by have := hRoom pk.2.task; simp at this; omega) ?_
    intro dpAcc hAvailAcc
    refine ih {active with board := applyFix w active.board pk} {execs with dispatch := updateDp execs.dispatch pk.2.task dpAcc}
      (fun q hq => by
        obtain ⟨hInQ, hAssQ, hRdyQ, rnQ, colQ, hOrigQ, hEligQ, hAvailQ⟩ := hMem q (List.mem_cons_of_mem _ hq)
        refine ⟨hInQ, hAssQ, hRdyQ, rnQ, ?_⟩
        by_cases hEq : q.2.task = pk.2.task
        · exact ⟨col, hOrigQ, hEligQ, by simpa [updateDp, hEq] using hAvailAcc⟩
        · exact ⟨colQ, hOrigQ, hEligQ, by simpa [updateDp, hEq] using hAvailQ⟩)
      (fun task => by
        have h0 := hRoom task
        have h1 : (applyFix w active.board pk).revision task ≤ active.board.revision task + 1 := by
          simp only [applyFix, store, ReviewReworkProgress.write, ledger, ReviewReworkProgress.makeFix]
          by_cases hEq : task = pk.2.task <;> simp [hEq]
        change (applyFix w active.board pk).revision task + qs.length < 2^64
        simp at h0; omega)
      (fun disp => hTail disp)

/-- Final closure and delivery predicate evaluated at the `.rework ... []`
state produced by `build_rework_suffix`, constructing `e := mkEntry activeF`
from the dynamically produced post-rework batch `activeF` (independent of any
pre-filled `e` or `pages` in earlier states). -/
def ReworkReadyToClose (mkEntry : ReviewAdvanceRounds.Batch → ReviewBatchClosure.Entry) (basis : String)
    (pages : List DeliveryUploadPage) (o : ReviewedDelivery.Observation)
    (header : UploadHeader) : JointState → Prop
  | .rework p rs later activeF origsF copiesF chainF sourceF cycleF execsF rowsF [] =>
    let e := mkEntry activeF
    e.batch.target = activeF.head ∧ e.batch.revision = activeF.revision ∧
    (∀ role ∈ e.batch.required,
      ∃ n ∈ chainF, ∃ r ∈ activeF.runs, ∃ vr ∈ e.view.runs,
        e.view.selected role = n.id ∧ candidate chainF n.id n.role basis n.commit = true ∧
        n.commit = activeF.head ∧ origsF r.id = some (n.id, n.commit) ∧
        vr.original.id = n.id ∧ vr.original.successful = true ∧
        vr.assignment = some r ∧ vr.ledger = ledger activeF.board r.id ∧ vr.readable = true ∧
        runConclusionReady (ledger activeF.board r.id) r n.commit true = true ∧
        (∀ id ∈ n.taskIDs, completeCopy (ReviewRun.enc (copiesF r.id id)) = true)) ∧
    (∀ r ∈ activeF.runs,
      ∃ origID origCommit : String, origsF r.id = some (origID, origCommit) ∧
      ∃ vr ∈ e.view.runs, vr.original.id = origID ∧ vr.assignment = some r ∧
        vr.ledger = ledger activeF.board r.id ∧ vr.readable = true ∧
        runConclusionReady (ledger activeF.board r.id) r origCommit false = true) ∧
    ReviewBatchSchedule.History sourceF.excluded rs ∧
    ReviewBatchSchedule.Inputs sourceF.excluded rs (Action.close e :: later) ∧
    p.count = rs.length + (Action.close e :: later).length ∧ 0 < p.count ∧
    p.closed = ReviewBatchSchedule.layout rs (Action.close e :: later).length ∧ p.closed.length < 2^32 ∧
    (∀ s ∈ order rs (Action.close e :: later), ReviewBatchSchedule.WithdrawalsSettled sourceF.excluded s) ∧
    (p.sealed = false → CanSeal (recordedWindow sourceF (order rs (Action.close e :: later)) cycleF)) ∧
    header.commit = o.target ∧ effectiveTarget sourceF (order rs (Action.close e :: later)) = some o.target ∧
    rowsF.map (fun (r : SourceRow) => r.version.id) = sourceF.peers.map Peer.id ∧
    (∀ r ∈ rowsF, o.revision r.version.id = r.version.revision ∧ o.generation r.version.id = r.version.generation) ∧
    (∀ r ∈ rowsF, ∀ c, r.member = .inl c → sourceF.excluded r.version.id = true) ∧
    (∀ r ∈ rowsF, ∀ d, r.member = .inr d → Standing p.count (recordedWindow sourceF (order rs (Action.close e :: later)) cycleF) r d) ∧
    publishedPagesMatch execsF.publishedDelivery pages ∧
    pages.flatMap (fun page => page.members.map fun m => (m.version, m.goal)) = (rowsF.map fun r => (r.version, r.goal)) ∧
    DeliveryOrdered pages
  | _ => False

/-- General non-circular continuation from ANY `.rework` state: given ONLY pure
`List ReworkOp` data and independent external facts (`OpsAdmissible`),
`build_rework_suffix` evaluates all rework guards and produces the `JointStep`
path, then `finishRework` constructs `Action.close e`, `schedule_prefix_can_finish`
closes remaining batches, seals, constructs `pages` at `prepareDelivery`, and
delivers to terminal outcomes preserving `goals sMid`. -/
theorem rework_ops_can_finish
    (sMid : JointState) (ops : List ReworkOp)
    (mkEntry : ReviewAdvanceRounds.Batch → ReviewBatchClosure.Entry) (basis : String)
    (pages : List DeliveryUploadPage) (o : ReviewedDelivery.Observation)
    (header : UploadHeader) (actor : UploadActor)
    (live : 0 < (goals sMid).count .deliver)
    (hAdm : OpsAdmissible (ReworkReadyToClose mkEntry basis pages o header) ops sMid) :
    ∃ t, Path JointStep sMid t ∧ outcomes t = some (goals sMid) := by
  obtain ⟨sF, pSuff, hPost⟩ := build_rework_suffix hAdm
  cases sF with
  | schedule | sealed | deliveryReady | pagedUpload | delivery => exact hPost.elim
  | rework p rs later activeF origsF copiesF chainF sourceF cycleF execsF rowsF pendingF =>
    cases pendingF with
    | cons _ _ => exact hPost.elim
    | nil =>
      obtain ⟨hTarg, hRev, hReq, hLed, hHist, hInp, hCnt, hPos, hSlots, hRep, hDebts, hSeal,
        hHdr, hEff, hRost, hVers, hWith, hStand, hPub, hFroz, hOrd⟩ := hPost
      have hGoals : goals sMid = rowsF.map SourceRow.goal := path_preserves_intent pSuff
      have sFinish : JointStep
          (.rework p rs later activeF origsF copiesF chainF sourceF cycleF execsF rowsF [])
          (.schedule p rs (Action.close (mkEntry activeF) :: later) sourceF cycleF execsF.publishedDelivery rowsF) :=
        .finishRework (mkEntry activeF) later basis hTarg hRev hReq hLed
      obtain ⟨term, pSched, out⟩ := schedule_prefix_can_finish sourceF cycleF execsF.publishedDelivery
        hHist hInp p hCnt hPos hSlots hRep hDebts hSeal rowsF pages o header actor hHdr hEff hRost
        hVers hWith hStand (by simpa [hGoals] using live) hPub hFroz hOrd
      exact ⟨term, pSuff.append (.cons sFinish pSched), by simpa [hGoals] using out⟩

/-- Multi-cut instantiation of `rework_ops_can_finish` in the exact HTTP order
(`advance1 → followup(nextRun) → reclaim → publish → refresh → rebind →
advance2 → followup(clean)`), deriving both rounds via `finish_and_advance`
and `check_action_revisions` from independent external facts across all four cuts. -/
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
    (cardRoom : ∀ task, active.board.revision task + writeBudget task active.runs [c1] + priorFixes.length +
      writeBudget task (nextAssign :: (c1.published ++ active.runs)) [c2] < 2^64)
    (priorFixValid : ∀ pk ∈ priorFixes, pk.1 ∈ c1.published ++ active.runs ∧ pk.2 ∈ pk.1.assigned ∧
      ReviewReworkProgress.Ready (wFix pk.1) pk.2 ∧
      (∃ (runNode : ReviewConclusion.Node) (col : Nat),
        recordOriginals origs pub1 pk.1.id = some (runNode.id, runNode.commit) ∧
        fixDispatchEligible c1.change.target (shared :: olderNodes) c1.change.target runNode = true ∧
        FixDispatchAvailable dpParams (execs.dispatch pk.2.task) col) ∧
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
    (∀ (r0 : ReviewReworkProgress.Run) (orig0 : ReviewReworkProgress.Record) (dpP : Dispatch.Dp) (t1 : ReviewBatchDispositions.Board),
      dpP.bound = true → dpP.ph = 1 →
      let b1 := nextBatch active c1 slot t1
      let prepExecs := {execs with dispatch := updateDp execs.dispatch orig0.pair.task dpP}
      ¬ JointStep (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle prepExecs rows [])
        (.rework p rs later {b1 with board := store b1.board r0.id (ReviewReworkProgress.write (ledger b1.board r0.id) orig0)}
          origs1 copies (shared :: olderNodes) source cycle prepExecs rows [])) ∧
    (∃ t, Path JointStep (.rework p rs later active origs copies (shared :: olderNodes) source cycle execs rows []) t ∧ outcomes t = some (rows.map SourceRow.goal)) ∧
    (∀ (t1 : ReviewBatchDispositions.Board),
      ReviewBatchDispositions.AdvanceProduced (fun _ _ _ => true) c1.window
        (c1.published ++ active.runs) (observedBoard active.board c1) t1 →
      let b1 := nextBatch active c1 slot t1
      let b1' := {b1 with board := applyFixes wFix b1.board priorFixes, runs := nextAssign :: b1.runs}
      (∃ t, Path JointStep (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle execs rows []) t ∧ outcomes t = some (rows.map SourceRow.goal)) ∧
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
  have mkAdm4 : ∀ (disp : Nat → Dispatch.Dp) (t1 : ReviewBatchDispositions.Board),
      ReviewBatchDispositions.AdvanceProduced (fun _ _ _ => true) c1.window (c1.published ++ active.runs) (observedBoard active.board c1) t1 →
      ∀ (nextTable : ReviewCopyProgress.Table),
      (∀ id ∈ nextRun.taskIDs, completeCopy (ReviewRun.enc (nextTable id)) = true) →
      let b1 := nextBatch active c1 slot t1
      let b1' := {b1 with board := applyFixes wFix b1.board priorFixes, runs := nextAssign :: b1.runs}
      OpsAdmissible post ops4
        (.rework p rs later b1' origs1' (saveCopies copies nextAssign.id nextTable)
          (nextRun :: shared :: olderNodes) source nextCycle {pubExecs with dispatch := disp} pubRows [change]) := by
    intro disp t1 hProd1 nextTable hNextSettled b1 b1'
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
  have mkAdm3 : ∀ (disp : Nat → Dispatch.Dp) (t1 : ReviewBatchDispositions.Board),
      ReviewBatchDispositions.AdvanceProduced (fun _ _ _ => true) c1.window (c1.published ++ active.runs) (observedBoard active.board c1) t1 →
      ∀ (nextTable : ReviewCopyProgress.Table),
      (∀ id ∈ nextRun.taskIDs, completeCopy (ReviewRun.enc (nextTable id)) = true) →
      let b1 := nextBatch active c1 slot t1
      let b1' := {b1 with board := applyFixes wFix b1.board priorFixes, runs := nextAssign :: b1.runs}
      OpsAdmissible post ops3
        (.rework p rs later b1' origs1' (saveCopies copies nextAssign.id nextTable)
          (nextRun :: shared :: olderNodes) source nextCycle {reclExecs with dispatch := disp} reclaimedRows [change]) := by
    intro disp t1 hProd1 nextTable hNextSettled b1 b1'
    exact OpsAdmissible.publish listed included hReclRowIn memberRowID nonemptyDelivCommit
      (by simpa [pubExecs, pubRows, hRecEq, letRec] using mkAdm4 disp t1 hProd1 nextTable hNextSettled)
  have mkAdm1 : ∀ (t1 : ReviewBatchDispositions.Board),
      ReviewBatchDispositions.AdvanceProduced (fun _ _ _ => true) c1.window (c1.published ++ active.runs) (observedBoard active.board c1) t1 →
      OpsAdmissible post ops1
        (.rework p rs later (nextBatch active c1 slot t1) origs1 copies (shared :: olderNodes) source cycle execs rows []) := by
    intro t1 hProd1
    refine submitFixes_admissible dpParams wFix priorFixes _ _ _ _ _ _ _ _ _ _ _ _ _
      (fun pk hpk => ⟨(priorFixValid pk hpk).1, (priorFixValid pk hpk).2.1, (priorFixValid pk hpk).2.2.1, (priorFixValid pk hpk).2.2.2.1⟩)
      (fun task => by
        have hi := hProd1.2.2.2.2.2 task; have hTot := cardRoom task
        simp only [nextBatch, syncedBoard, observedBoard, writeBudget] at hi hTot ⊢; omega) ?_
    intro disp
    apply OpsAdmissible.followup shared olderNodes chainValid nextOrigOK nextNamed nextFresh
      nextLink sharedCommit nextBinding nextCommit nextPass nextRoster nextUnique nextNonempty
      sharedNonempty sharedSettled nextCopyReady
    intro nextTable _ hNextSettled
    exact OpsAdmissible.reclaim can listed included (by simp) (mkAdm3 disp t1 hProd1 nextTable hNextSettled)
  have hAdm0 : OpsAdmissible post ops0
      (.rework p rs later active origs copies (shared :: olderNodes) source cycle execs rows []) :=
    OpsAdmissible.advance (fun _ _ _ => true) last limit sizes unclosed (by omega) (by omega)
      (fun task => by have := cardRoom task; omega) aligned1 prev1 diff1
      valid1 reason1 attr1 settled1
      (fun r hr k hk hF => authors1 r hr k hk (by cases h : ReviewReworkProgress.latest (ledger (observedBoard active.board c1) r.id) k <;> simp [h] at hF ⊢))
      (fun _ _ _ _ _ _ _ => rfl) pubMatch1 pubValid1 mkAdm1
  refine ⟨stale_base_refuses_fix_dispatch c1.change.target c1.change.previous (shared :: olderNodes) shared (by rw [prev1]; exact diff1.symm),
    fun r0 orig0 dpP t1 hB hP => prepared_dispatch_blocks_submit_step _ _ _ _ _ _ _ _ _ _ _ _ r0 orig0 (by simp [updateDp, hB]) (by simp [updateDp, hP]),
    rework_ops_can_finish _ ops0 mkEntry basis pages o header actor live hAdm0,
    fun t1 hProd1 =>
      ⟨rework_ops_can_finish _ ops1 mkEntry basis pages o header actor live (mkAdm1 t1 hProd1),
       fun nextTable hNextSettled =>
         ⟨by simpa [JointReviewProgress.goals, hReclGoals] using rework_ops_can_finish _ ops3 mkEntry basis pages o header actor
               (by simpa [JointReviewProgress.goals, hReclGoals] using live) (mkAdm3 execs.dispatch t1 hProd1 nextTable hNextSettled),
          by simpa [JointReviewProgress.goals, hPubGoals] using rework_ops_can_finish _ ops4 mkEntry basis pages o header actor
               (by simpa [JointReviewProgress.goals, hPubGoals] using live) (mkAdm4 execs.dispatch t1 hProd1 nextTable hNextSettled)⟩⟩⟩

def audited := [
  ``stale_base_refuses_fix_dispatch, ``superseded_run_refuses_fix_dispatch,
  ``wrong_dispatch_auth_refuses_exec, ``derive_fix_dispatch_auth,
  ``prepared_dispatch_blocks_submit_step,
  ``build_rework_suffix, ``rework_ops_can_finish, ``http_two_round_rework_all_cuts_can_finish]

end KanderFormal.Proofs.JointReviewReworkOps
