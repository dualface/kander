import KanderFormal.Proofs.JointReviewProgress
import KanderFormal.Proofs.JointReviewRefusals
import KanderFormal.Proofs.JointReviewReclaim
import KanderFormal.Proofs.Dispatch

/-! State-driven rework continuation (`ReworkOp`, `OpsAdmissible`,
`build_rework_suffix`, `rework_ops_can_finish`) and dispatch-authorization
derivation (`fixDispatchEligible`, `FixDispatchAvailable`,
`derive_fix_dispatch_auth`, `prepared_submitFix_accepts_same_round`) on the
unified `JointStep` transition relation. -/
namespace KanderFormal.Proofs.JointReviewReworkOps

open KanderFormal WorkflowProgress ReviewedDelivery ReviewBatchClosure ReviewBatchDispositions
open ReviewAdvanceRounds ReviewCopyProgress ReviewConclusion
open ReviewBatchSchedule (Slot Action order)
open JointReviewProgress JointReviewRefusals JointReviewReclaim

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
    (rec before : Bool)
    (hBound : dp.bound = true) (hWrong : ar ≠ dp.round ∨ ae ≠ dp.epoch) :
    step Dispatch.M params (Dispatch.enc dp)
      ⟨"exec", [natV ar, natV ae, boolV rec, boolV before, boolV true]⟩ = none := by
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
fix round, it holds a valid unexpired `prepared` (`ph = 1`) dispatch in the
member's current cycle that can be accepted directly without re-preparing, or it
already holds an accepted (`ph = 3`) dispatch whose persisted record matches. -/
def FixDispatchAvailable (params : Params) (dp : Dispatch.Dp)
    (facts : DispatchAcceptFacts) (memberCycle : String) (col : Nat) : Prop :=
  (col < 2 ∧ (dp.bound = false ∨ Dispatch.Term dp) ∧
    dp.round + 1 ≤ params "maxRound" ∧ (if dp.bound = true then dp.epoch + 1 else 1) ≤ params "maxEpoch") ∨
  (dp.bound = true ∧ dp.ph = 1 ∧ 0 < dp.round ∧ 0 < dp.epoch ∧
    dp.round ≤ params "maxRound" ∧ dp.epoch ≤ params "maxEpoch" ∧
    facts.recordMatches = true ∧ facts.dispatchCycle = memberCycle ∧ facts.beforeDeadline = true) ∨
  (dp.bound = true ∧ dp.ph = 3 ∧ 0 < dp.round ∧ 0 < dp.epoch ∧
    dp.round ≤ params "maxRound" ∧ dp.epoch ≤ params "maxEpoch" ∧
    facts.recordMatches = true)

/-- Derive an author-write-authorized `Dispatch.Dp` state, acceptance facts, and
`(authRound, authEpoch)` through the production `Machines.Dispatch` kernel:
`prepare(fix) → accept → exec` on an unbound/terminal card, direct `accept → exec`
on an existing unexpired `prepared` (`ph = 1`) dispatch (preserving `(dp.round,
dp.epoch)` without re-preparing), or direct `exec` on an existing accepted
(`ph = 3`) dispatch. -/
theorem derive_fix_dispatch_auth (params : Params) (dp : Dispatch.Dp)
    (facts : DispatchAcceptFacts) (memberCycle : String) (col : Nat)
    (hAvail : FixDispatchAvailable params dp facts memberCycle col) :
    ∃ dpAcc facts' ar ae,
      FixDispatchAvailable params dpAcc facts' memberCycle col ∧
      step Dispatch.M params (Dispatch.enc dpAcc)
        ⟨"exec", [natV ar, natV ae, boolV facts'.recordMatches, boolV facts'.beforeDeadline, boolV true]⟩ =
        some (Dispatch.enc dpAcc) ∧
      ((∃ dpPrep,
          facts' = ⟨true, memberCycle, true⟩ ∧
          step Dispatch.M params (Dispatch.enc dp) ⟨"prepare", [enumV 0, enumV col, boolV true, boolV true]⟩ =
            some (Dispatch.enc dpPrep) ∧
          step Dispatch.M params (Dispatch.enc dpPrep)
            ⟨"accept", [natV ar, natV ae, boolV facts'.recordMatches,
              boolV (decide (facts'.dispatchCycle = memberCycle)), boolV facts'.beforeDeadline]⟩ =
            some (Dispatch.enc dpAcc)) ∨
       (facts' = facts ∧ ar = dp.round ∧ ae = dp.epoch ∧
          dpAcc = {dp with ph := 3, racc := true} ∧
          step Dispatch.M params (Dispatch.enc dp)
            ⟨"accept", [natV ar, natV ae, boolV facts.recordMatches,
              boolV (decide (facts.dispatchCycle = memberCycle)), boolV facts.beforeDeadline]⟩ =
            some (Dispatch.enc dpAcc)) ∨
       (facts' = facts ∧ dpAcc = dp ∧ ar = dp.round ∧ ae = dp.epoch)) := by
  rcases hAvail with ⟨hCol, hFree, hRmR, hRmE⟩ | ⟨hB, hPh, hR, hE, hRmR, hRmE, hRec, hCyc, hBef⟩ | ⟨hB, hPh, hR, hE, hRmR, hRmE, hRec⟩
  · let ar := dp.round + 1
    let ae := if dp.bound = true then dp.epoch + 1 else 1
    let dpPrep : Dispatch.Dp := ⟨ar, ae, true, 1, 0, false, false, false, false, false⟩
    let dpAcc : Dispatch.Dp := {dpPrep with ph := 3, racc := true}
    let facts' : DispatchAcceptFacts := ⟨true, memberCycle, true⟩
    have hAePos : ae ≠ 0 := by dsimp [ae]; split <;> omega
    have hPrep : step Dispatch.M params (Dispatch.enc dp)
        ⟨"prepare", [enumV 0, enumV col, boolV true, boolV true]⟩ = some (Dispatch.enc dpPrep) := by
      rw [Dispatch.step_prepare, ite_eq_left_iff]
      intro h; exact absurd ⟨by omega, by omega, by omega, rfl, hFree, rfl, hRmR, hRmE⟩ h
    have hAcc : step Dispatch.M params (Dispatch.enc dpPrep)
        ⟨"accept", [natV ar, natV ae, boolV facts'.recordMatches,
          boolV (decide (facts'.dispatchCycle = memberCycle)), boolV facts'.beforeDeadline]⟩ =
        some (Dispatch.enc dpAcc) := by
      rw [Dispatch.step_accept]
      have hPend : Dispatch.Pend dpPrep := Or.inl rfl
      have hCond : ar ≤ params "maxRound" ∧ ae ≤ params "maxEpoch" ∧ Dispatch.Fenced dpPrep ar ae ∧
          facts'.recordMatches = true ∧ decide (facts'.dispatchCycle = memberCycle) = true ∧
          (dpPrep.ph = 3 ∨ dpPrep.ph = 4 ∨ Dispatch.Pend dpPrep ∧ facts'.beforeDeadline = true) :=
        ⟨hRmR, hRmE, ⟨rfl, by omega, hAePos, rfl, rfl⟩, rfl, by simp [facts'], Or.inr (Or.inr ⟨hPend, rfl⟩)⟩
      split
      · simp [dpAcc]
      · exact absurd hCond ‹_›
    have hExec : step Dispatch.M params (Dispatch.enc dpAcc)
        ⟨"exec", [natV ar, natV ae, boolV facts'.recordMatches, boolV facts'.beforeDeadline, boolV true]⟩ =
        some (Dispatch.enc dpAcc) := by
      rw [Dispatch.step_exec, ite_eq_left_iff]
      intro h; exact absurd ⟨hRmR, hRmE, Or.inr ⟨⟨rfl, by omega, hAePos, rfl, rfl⟩, rfl, Or.inl rfl, Or.inr (Or.inr rfl), Or.inr rfl⟩⟩ h
    exact ⟨dpAcc, facts', ar, ae, Or.inr (Or.inr ⟨rfl, rfl, by dsimp [dpAcc, dpPrep, ar]; omega, by dsimp [dpAcc, dpPrep]; omega, hRmR, hRmE, rfl⟩), hExec, Or.inl ⟨dpPrep, rfl, hPrep, hAcc⟩⟩
  · let dpAcc : Dispatch.Dp := {dp with ph := 3, racc := true}
    have hPend : Dispatch.Pend dp := Or.inl hPh
    have hAcc : step Dispatch.M params (Dispatch.enc dp)
        ⟨"accept", [natV dp.round, natV dp.epoch, boolV facts.recordMatches,
          boolV (decide (facts.dispatchCycle = memberCycle)), boolV facts.beforeDeadline]⟩ =
        some (Dispatch.enc dpAcc) := by
      rw [Dispatch.step_accept]
      have hCond : dp.round ≤ params "maxRound" ∧ dp.epoch ≤ params "maxEpoch" ∧
          Dispatch.Fenced dp dp.round dp.epoch ∧ facts.recordMatches = true ∧
          decide (facts.dispatchCycle = memberCycle) = true ∧
          (dp.ph = 3 ∨ dp.ph = 4 ∨ Dispatch.Pend dp ∧ facts.beforeDeadline = true) :=
        ⟨hRmR, hRmE, ⟨hB, by omega, by omega, rfl, rfl⟩, hRec, decide_eq_true hCyc, Or.inr (Or.inr ⟨hPend, hBef⟩)⟩
      split
      · simp [dpAcc]
      · exact absurd hCond ‹_›
    have hExec : step Dispatch.M params (Dispatch.enc dpAcc)
        ⟨"exec", [natV dp.round, natV dp.epoch, boolV facts.recordMatches, boolV facts.beforeDeadline, boolV true]⟩ =
        some (Dispatch.enc dpAcc) := by
      rw [Dispatch.step_exec, ite_eq_left_iff]
      intro h; exact absurd ⟨hRmR, hRmE, Or.inr ⟨⟨hB, by omega, by omega, rfl, rfl⟩, hRec, Or.inl rfl, Or.inr (Or.inr rfl), Or.inr rfl⟩⟩ h
    exact ⟨dpAcc, facts, dp.round, dp.epoch, Or.inr (Or.inr ⟨hB, rfl, hR, hE, hRmR, hRmE, hRec⟩), hExec, Or.inr (Or.inl ⟨rfl, rfl, rfl, rfl, hAcc⟩)⟩
  · have hExec : step Dispatch.M params (Dispatch.enc dp)
        ⟨"exec", [natV dp.round, natV dp.epoch, boolV facts.recordMatches, boolV facts.beforeDeadline, boolV true]⟩ =
        some (Dispatch.enc dp) := by
      rw [Dispatch.step_exec, ite_eq_left_iff]
      intro h; exact absurd ⟨hRmR, hRmE, Or.inr ⟨⟨hB, by omega, by omega, rfl, rfl⟩, hRec, Or.inl hPh, Or.inr (Or.inr hPh), Or.inr hPh⟩⟩ h
    exact ⟨dp, facts, dp.round, dp.epoch, Or.inr (Or.inr ⟨hB, hPh, hR, hE, hRmR, hRmE, hRec⟩), hExec, Or.inr (Or.inr ⟨rfl, rfl, rfl, rfl⟩)⟩

/-- On an unexpired `prepared` (`ph = 1`) fix dispatch in the member's current
cycle, `JointStep` accepts the existing round directly (preserving `(dp.round,
dp.epoch)` and `dispatchFacts` without calling `prepareFixDispatch`) and then
submits the author disposition. -/
theorem prepared_submitFix_accepts_same_round
    (p : Plan) (rs : List Slot) (later : List Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState) (rows : List SourceRow)
    (pending : List CycleChange) (w : ReviewReworkProgress.Run → ReviewReworkProgress.Window)
    (r : ReviewReworkProgress.Run) (k : ReviewReworkProgress.Pair) (params : Params)
    (hBound : (execs.dispatch k.task).bound = true) (hPrep : (execs.dispatch k.task).ph = 1)
    (hRPos : 0 < (execs.dispatch k.task).round) (hEPos : 0 < (execs.dispatch k.task).epoch)
    (hRRm : (execs.dispatch k.task).round ≤ params "maxRound")
    (hERm : (execs.dispatch k.task).epoch ≤ params "maxEpoch")
    (hRec : (execs.dispatchFacts k.task).recordMatches = true)
    (hCyc : (execs.dispatchFacts k.task).dispatchCycle = cycle k.task)
    (hBef : (execs.dispatchFacts k.task).beforeDeadline = true)
    (member : r ∈ active.runs) (assigned : k ∈ r.assigned) (ready : ReviewReworkProgress.Ready (w r) k)
    (room : active.board.revision k.task + 1 < 2^64) :
    let dpAcc := {execs.dispatch k.task with ph := 3, racc := true}
    let s0 := JointState.rework p rs later active origs copies chain source cycle execs rows pending
    let sAcc := JointState.rework p rs later active origs copies chain source cycle
      {execs with dispatch := updateDp execs.dispatch k.task dpAcc} rows pending
    let sDone := JointState.rework p rs later
      {active with board := store active.board r.id (ReviewReworkProgress.write (ledger active.board r.id)
        (ReviewReworkProgress.makeFix (w r) r (ledger active.board r.id) k))}
      origs copies chain source cycle
      {execs with dispatch := updateDp execs.dispatch k.task dpAcc} rows pending
    JointStep s0 sAcc ∧ JointStep sAcc sDone := by
  intro dpAcc s0 sAcc sDone
  have hPend : Dispatch.Pend (execs.dispatch k.task) := Or.inl hPrep
  have hAcc : step Dispatch.M params (Dispatch.enc (execs.dispatch k.task))
      ⟨"accept", [natV (execs.dispatch k.task).round, natV (execs.dispatch k.task).epoch,
        boolV (execs.dispatchFacts k.task).recordMatches,
        boolV (decide ((execs.dispatchFacts k.task).dispatchCycle = cycle k.task)),
        boolV (execs.dispatchFacts k.task).beforeDeadline]⟩ = some (Dispatch.enc dpAcc) := by
    rw [Dispatch.step_accept]
    have hCond : (execs.dispatch k.task).round ≤ params "maxRound" ∧
        (execs.dispatch k.task).epoch ≤ params "maxEpoch" ∧
        Dispatch.Fenced (execs.dispatch k.task) (execs.dispatch k.task).round (execs.dispatch k.task).epoch ∧
        (execs.dispatchFacts k.task).recordMatches = true ∧
        decide ((execs.dispatchFacts k.task).dispatchCycle = cycle k.task) = true ∧
        ((execs.dispatch k.task).ph = 3 ∨ (execs.dispatch k.task).ph = 4 ∨
          Dispatch.Pend (execs.dispatch k.task) ∧ (execs.dispatchFacts k.task).beforeDeadline = true) :=
      ⟨hRRm, hERm, ⟨hBound, by omega, by omega, rfl, rfl⟩, hRec, decide_eq_true hCyc, Or.inr (Or.inr ⟨hPend, hBef⟩)⟩
    split
    · simp [dpAcc]
    · exact absurd hCond ‹_›
  have hExec : step Dispatch.M params (Dispatch.enc dpAcc)
      ⟨"exec", [natV (execs.dispatch k.task).round, natV (execs.dispatch k.task).epoch,
        boolV (execs.dispatchFacts k.task).recordMatches,
        boolV (execs.dispatchFacts k.task).beforeDeadline, boolV true]⟩ = some (Dispatch.enc dpAcc) := by
    rw [Dispatch.step_exec, ite_eq_left_iff]
    intro h; exact absurd ⟨hRRm, hERm, Or.inr ⟨⟨hBound, by omega, by omega, rfl, rfl⟩, hRec, Or.inl rfl, Or.inr (Or.inr rfl), Or.inr rfl⟩⟩ h
  have hRoomW : ReviewAdvanceEvidence.revisionWritable (active.board.revision (ReviewReworkProgress.makeFix (w r) r (ledger active.board r.id) k).pair.task) = true := by
    simp only [ReviewReworkProgress.makeFix]
    rw [ReviewAdvanceEvidence.revision_writable _ (by omega)]; exact decide_eq_true (by omega)
  refine ⟨.acceptFixDispatch k.task params (execs.dispatch k.task).round (execs.dispatch k.task).epoch dpAcc hAcc, ?_⟩
  refine .submitDisposition w r member _ params (execs.dispatch k.task).round (execs.dispatch k.task).epoch ?_ hRoomW
    (ReviewReworkProgress.submit_fresh assigned ready)
  simpa [ReviewReworkProgress.makeFix, updateDp] using hExec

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
  | acceptFixDispatch (memberID : Nat) (params : Params)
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
  | acceptFixDispatch
      (bound : (execs.dispatch memberID).bound = true)
      (prep : (execs.dispatch memberID).ph = 1)
      (roundPos : 0 < (execs.dispatch memberID).round)
      (epochPos : 0 < (execs.dispatch memberID).epoch)
      (roundRoom : (execs.dispatch memberID).round ≤ params "maxRound")
      (epochRoom : (execs.dispatch memberID).epoch ≤ params "maxEpoch")
      (recMatch : (execs.dispatchFacts memberID).recordMatches = true)
      (cycleMatch : (execs.dispatchFacts memberID).dispatchCycle = cycle memberID)
      (fresh : (execs.dispatchFacts memberID).beforeDeadline = true)
      (tail : OpsAdmissible post rest (.rework p rs later active origs copies chain source cycle
        {execs with dispatch := updateDp execs.dispatch memberID {execs.dispatch memberID with ph := 3, racc := true}}
        rows pending)) :
      OpsAdmissible post (.acceptFixDispatch memberID params :: rest)
        (.rework p rs later active origs copies chain source cycle execs rows pending)
  | submitFix
      (runNode : ReviewConclusion.Node) (params : Params) (col : Nat)
      (origMatch : origs r.id = some (runNode.id, runNode.commit))
      (eligible : fixDispatchEligible active.head chain active.head runNode = true)
      (avail : FixDispatchAvailable params (execs.dispatch k.task) (execs.dispatchFacts k.task) (cycle k.task) col)
      (member : r ∈ active.runs) (assigned : k ∈ r.assigned) (ready : ReviewReworkProgress.Ready (w r) k)
      (room : active.board.revision k.task + 1 < 2^64)
      (tail : ∀ (dpAcc : Dispatch.Dp) (facts' : DispatchAcceptFacts),
        FixDispatchAvailable params dpAcc facts' (cycle k.task) col →
        OpsAdmissible post rest (.rework p rs later
          {active with board := store active.board r.id (ReviewReworkProgress.write (ledger active.board r.id)
            (ReviewReworkProgress.makeFix (w r) r (ledger active.board r.id) k))}
          origs copies chain source cycle
          {execs with
            dispatch := updateDp execs.dispatch k.task dpAcc
            dispatchFacts := updateDispatchFacts execs.dispatchFacts k.task facts'} rows pending)) :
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

private theorem acceptFix_step_of_facts
    (p : Plan) (rs : List Slot) (later : List Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState) (rows : List SourceRow)
    (pending : List CycleChange) (memberID : Nat) (params : Params)
    (bound : (execs.dispatch memberID).bound = true)
    (prep : (execs.dispatch memberID).ph = 1)
    (roundPos : 0 < (execs.dispatch memberID).round)
    (epochPos : 0 < (execs.dispatch memberID).epoch)
    (roundRoom : (execs.dispatch memberID).round ≤ params "maxRound")
    (epochRoom : (execs.dispatch memberID).epoch ≤ params "maxEpoch")
    (recMatch : (execs.dispatchFacts memberID).recordMatches = true)
    (cycleMatch : (execs.dispatchFacts memberID).dispatchCycle = cycle memberID)
    (fresh : (execs.dispatchFacts memberID).beforeDeadline = true) :
    JointStep (.rework p rs later active origs copies chain source cycle execs rows pending)
      (.rework p rs later active origs copies chain source cycle
        {execs with dispatch := updateDp execs.dispatch memberID {execs.dispatch memberID with ph := 3, racc := true}}
        rows pending) := by
  have hPend : Dispatch.Pend (execs.dispatch memberID) := Or.inl prep
  have hAcc : step Dispatch.M params (Dispatch.enc (execs.dispatch memberID))
      ⟨"accept", [natV (execs.dispatch memberID).round, natV (execs.dispatch memberID).epoch,
        boolV (execs.dispatchFacts memberID).recordMatches,
        boolV (decide ((execs.dispatchFacts memberID).dispatchCycle = cycle memberID)),
        boolV (execs.dispatchFacts memberID).beforeDeadline]⟩ =
      some (Dispatch.enc {execs.dispatch memberID with ph := 3, racc := true}) := by
    rw [Dispatch.step_accept]
    have hCond : (execs.dispatch memberID).round ≤ params "maxRound" ∧
        (execs.dispatch memberID).epoch ≤ params "maxEpoch" ∧
        Dispatch.Fenced (execs.dispatch memberID) (execs.dispatch memberID).round (execs.dispatch memberID).epoch ∧
        (execs.dispatchFacts memberID).recordMatches = true ∧
        decide ((execs.dispatchFacts memberID).dispatchCycle = cycle memberID) = true ∧
        ((execs.dispatch memberID).ph = 3 ∨ (execs.dispatch memberID).ph = 4 ∨
          Dispatch.Pend (execs.dispatch memberID) ∧ (execs.dispatchFacts memberID).beforeDeadline = true) :=
      ⟨roundRoom, epochRoom, ⟨bound, by omega, by omega, rfl, rfl⟩, recMatch, decide_eq_true cycleMatch, Or.inr (Or.inr ⟨hPend, fresh⟩)⟩
    split
    · simp
    · exact absurd hCond ‹_›
  exact .acceptFixDispatch memberID params (execs.dispatch memberID).round (execs.dispatch memberID).epoch _ hAcc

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
    (avail : FixDispatchAvailable params (execs.dispatch k.task) (execs.dispatchFacts k.task) (cycle k.task) col)
    (member : r ∈ active.runs) (assigned : k ∈ r.assigned) (ready : ReviewReworkProgress.Ready (w r) k)
    (room : active.board.revision k.task + 1 < 2^64) :
    ∃ (dpAcc : Dispatch.Dp) (facts' : DispatchAcceptFacts),
      FixDispatchAvailable params dpAcc facts' (cycle k.task) col ∧
      Path JointStep (.rework p rs later active origs copies chain source cycle execs rows pending)
        (.rework p rs later
          {active with board := store active.board r.id (ReviewReworkProgress.write (ledger active.board r.id)
            (ReviewReworkProgress.makeFix (w r) r (ledger active.board r.id) k))}
          origs copies chain source cycle
          {execs with
            dispatch := updateDp execs.dispatch k.task dpAcc
            dispatchFacts := updateDispatchFacts execs.dispatchFacts k.task facts'} rows pending) := by
  obtain ⟨dpAcc, facts', ar, ae, hAvailAcc, hExec, hVia⟩ :=
    derive_fix_dispatch_auth params (execs.dispatch k.task) (execs.dispatchFacts k.task) (cycle k.task) col avail
  have hRoomW : ReviewAdvanceEvidence.revisionWritable (active.board.revision (ReviewReworkProgress.makeFix (w r) r (ledger active.board r.id) k).pair.task) = true := by
    simp only [ReviewReworkProgress.makeFix]
    rw [ReviewAdvanceEvidence.revision_writable _ (by omega)]; exact decide_eq_true (by omega)
  let execsAfter : ReworkExecState :=
    {execs with
      dispatch := updateDp execs.dispatch k.task dpAcc
      dispatchFacts := updateDispatchFacts execs.dispatchFacts k.task facts'}
  have hSub : JointStep
      (.rework p rs later active origs copies chain source cycle execsAfter rows pending)
      (.rework p rs later {active with board := store active.board r.id (ReviewReworkProgress.write (ledger active.board r.id)
        (ReviewReworkProgress.makeFix (w r) r (ledger active.board r.id) k))} origs copies chain source cycle
        execsAfter rows pending) := by
    refine .submitDisposition w r member _ params ar ae ?_ hRoomW (ReviewReworkProgress.submit_fresh assigned ready)
    simpa [execsAfter, ReviewReworkProgress.makeFix, updateDp, updateDispatchFacts] using hExec
  refine ⟨dpAcc, facts', hAvailAcc, ?_⟩
  rcases hVia with ⟨dpPrep, hFactsEq, hPrep, hAcc⟩ | ⟨hFactsEq, _, _, _, hAcc⟩ | ⟨hFactsEq, hEqDp, _, _⟩
  · let execsPrep : ReworkExecState :=
      {execs with
        dispatch := updateDp execs.dispatch k.task dpPrep
        dispatchFacts := updateDispatchFacts execs.dispatchFacts k.task ⟨true, cycle k.task, true⟩}
    have hStepPrep : JointStep (.rework p rs later active origs copies chain source cycle execs rows pending)
        (.rework p rs later active origs copies chain source cycle execsPrep rows pending) :=
      .prepareFixDispatch k.task r active.head runNode params col true dpPrep origMatch eligible hPrep
    have hStepAcc : JointStep
        (.rework p rs later active origs copies chain source cycle execsPrep rows pending)
        (.rework p rs later active origs copies chain source cycle execsAfter rows pending) := by
      have hEqExecs : {execsPrep with dispatch := updateDp execsPrep.dispatch k.task dpAcc} = execsAfter := by
        cases execs
        simp only [execsPrep, execsAfter, hFactsEq, ReworkExecState.mk.injEq, true_and, and_true]
        funext x; by_cases hx : x = k.task <;> simp [updateDp, hx]
      rw [← hEqExecs]
      exact .acceptFixDispatch k.task params ar ae dpAcc
        (by simpa [execsPrep, updateDp, updateDispatchFacts, hFactsEq] using hAcc)
    exact .cons hStepPrep (.cons hStepAcc (.cons hSub (.nil _)))
  · have hEqFacts : updateDispatchFacts execs.dispatchFacts k.task facts' = execs.dispatchFacts := by
      funext x; by_cases hx : x = k.task <;> simp [updateDispatchFacts, hx, hFactsEq]
    have hEqExecs : {execs with dispatch := updateDp execs.dispatch k.task dpAcc} = execsAfter := by
      cases execs; simp [execsAfter, hEqFacts]
    have hStepAcc : JointStep (.rework p rs later active origs copies chain source cycle execs rows pending)
        (.rework p rs later active origs copies chain source cycle execsAfter rows pending) := by
      rw [← hEqExecs]
      exact .acceptFixDispatch k.task params ar ae dpAcc hAcc
    exact .cons hStepAcc (.cons hSub (.nil _))
  · have hSameExecs : execsAfter = execs := by
      cases execs
      simp only [execsAfter, ReworkExecState.mk.injEq, true_and]
      constructor
      · funext x; by_cases hx : x = k.task <;> simp [updateDp, hx, hEqDp]
      · funext x; by_cases hx : x = k.task <;> simp [updateDispatchFacts, hx, hFactsEq]
    change Path JointStep _ (.rework _ _ _ _ _ _ _ _ _ execsAfter _ _)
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
  | acceptFixDispatch bound prep roundPos epochPos roundRoom epochRoom recMatch cycleMatch fresh _ ih =>
    obtain ⟨sF, tailPath, hPost⟩ := ih
    exact ⟨sF, .cons (acceptFix_step_of_facts _ _ _ _ _ _ _ _ _ _ _ _ _ _
      bound prep roundPos epochPos roundRoom epochRoom recMatch cycleMatch fresh) tailPath, hPost⟩
  | submitFix runNode params col origMatch eligible avail member assigned ready room _ ih =>
    obtain ⟨dpAcc, facts', hAvailAcc, prefPath⟩ := submitFix_path_of_facts _ _ _ _ _ _ _ _ _ _ _ _ _ _ _
      runNode params col origMatch eligible avail member assigned ready room
    obtain ⟨sF, tailPath, hPost⟩ := ih dpAcc facts' hAvailAcc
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

theorem submitFixes_admissible {post : JointState → Prop}
    (dpParams : Params) (w : ReviewReworkProgress.Run → ReviewReworkProgress.Window)
    (pks : List (ReviewReworkProgress.Run × ReviewReworkProgress.Pair)) (rest : List ReworkOp)
    (p : Plan) (rs : List Slot) (later : List Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState) (rows : List SourceRow) (pending : List CycleChange)
    (hMem : ∀ pk ∈ pks, pk.1 ∈ active.runs ∧ pk.2 ∈ pk.1.assigned ∧ ReviewReworkProgress.Ready (w pk.1) pk.2 ∧
      ∃ (runNode : ReviewConclusion.Node) (col : Nat),
        origs pk.1.id = some (runNode.id, runNode.commit) ∧
        fixDispatchEligible active.head chain active.head runNode = true ∧
        FixDispatchAvailable dpParams (execs.dispatch pk.2.task) (execs.dispatchFacts pk.2.task) (cycle pk.2.task) col)
    (hRoom : ∀ task, active.board.revision task + pks.length < 2^64)
    (hTail : ∀ (disp : Nat → Dispatch.Dp) (facts : Nat → DispatchAcceptFacts),
      OpsAdmissible post rest (.rework p rs later {active with board := applyFixes w active.board pks} origs copies chain source cycle
        {execs with dispatch := disp, dispatchFacts := facts} rows pending)) :
    OpsAdmissible post ((pks.map fun pk => ReworkOp.submitFix w pk.1 pk.2) ++ rest)
      (.rework p rs later active origs copies chain source cycle execs rows pending) := by
  induction pks generalizing active execs with
  | nil => exact hTail execs.dispatch execs.dispatchFacts
  | cons pk qs ih =>
    obtain ⟨hIn, hAss, hRdy, runNode, col, hOrig, hElig, hAvail⟩ := hMem pk (by simp)
    refine OpsAdmissible.submitFix runNode dpParams col hOrig hElig hAvail
      hIn hAss hRdy (by have := hRoom pk.2.task; simp at this; omega) ?_
    intro dpAcc facts' hAvailAcc
    refine ih {active with board := applyFix w active.board pk}
      {execs with
        dispatch := updateDp execs.dispatch pk.2.task dpAcc
        dispatchFacts := updateDispatchFacts execs.dispatchFacts pk.2.task facts'}
      (fun q hq => by
        obtain ⟨hInQ, hAssQ, hRdyQ, rnQ, colQ, hOrigQ, hEligQ, hAvailQ⟩ := hMem q (List.mem_cons_of_mem _ hq)
        refine ⟨hInQ, hAssQ, hRdyQ, rnQ, ?_⟩
        by_cases hEq : q.2.task = pk.2.task
        · exact ⟨col, hOrigQ, hEligQ, by simpa [updateDp, updateDispatchFacts, hEq] using hAvailAcc⟩
        · exact ⟨colQ, hOrigQ, hEligQ, by simpa [updateDp, updateDispatchFacts, hEq] using hAvailQ⟩)
      (fun task => by
        have h0 := hRoom task
        have h1 : (applyFix w active.board pk).revision task ≤ active.board.revision task + 1 := by
          simp only [applyFix, store, ReviewReworkProgress.write, ledger, ReviewReworkProgress.makeFix]
          by_cases hEq : task = pk.2.task <;> simp [hEq]
        change (applyFix w active.board pk).revision task + qs.length < 2^64
        simp at h0; omega)
      (fun disp facts => hTail disp facts)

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

def audited := [
  ``stale_base_refuses_fix_dispatch, ``superseded_run_refuses_fix_dispatch,
  ``wrong_dispatch_auth_refuses_exec, ``derive_fix_dispatch_auth,
  ``prepared_dispatch_blocks_submit_step, ``expired_pending_dispatch_blocks_accept_step,
  ``wrong_cycle_pending_dispatch_blocks_accept_step, ``mismatched_record_pending_dispatch_blocks_accept_step,
  ``prepared_submitFix_accepts_same_round,
  ``build_rework_suffix, ``rework_ops_can_finish]

end KanderFormal.Proofs.JointReviewReworkOps
