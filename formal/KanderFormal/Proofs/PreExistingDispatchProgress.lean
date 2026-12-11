import KanderFormal.Proofs.PreExistingDispatchProposals
import KanderFormal.Proofs.JointReviewProgress
import KanderFormal.Proofs.JointReviewReworkOps

/-!
Group D1 Part 4 (AC4): continuous in-place D1 cleanup directly into
`JointReviewProgress.JointStep` + `JointReviewReworkOps.rework_ops_can_finish`
on THE EXACT SAME plan, active batch, incremented card revisions, cycles, and
`SourceRow` roster (`PreExistingJointStep`, `preexisting_cleanup_bridges_joint_rework`),
plus the concrete zero-assumption 4-member mixed end-to-end witness
(`witness_mixed_preexisting_roster_reaches_outcomes`) verifying the full
revision chain from cleanup -> proposal staleness -> rework -> reservation.
-/
namespace KanderFormal.Proofs.PreExistingDispatchProgress

open KanderFormal KanderFormal.Proofs.Scalar
open KanderFormal.Proofs.WorkflowProgress
open KanderFormal.Proofs.PreExistingDispatchCleanup

/-! ## Part 4: Continuous D1 cleanup into `JointReviewProgress` / `JointReviewReworkOps` -/

/-- Increment one card's board revision by `k` (exact mirror of board card write
transactions in `internal/board/dispatch_release.go:98-111` and
`internal/board/transaction.go:195-207`). -/
def addBoardRev (b : ReviewBatchDispositions.Board) (mid k : Nat) : ReviewBatchDispositions.Board :=
  { b with revision := fun j => if j = mid then b.revision j + k else b.revision j }

def addBatchRev (active : ReviewAdvanceRounds.Batch) (mid k : Nat) : ReviewAdvanceRounds.Batch :=
  { active with board := addBoardRev active.board mid k }

def addRowsRev (rows : List ReviewedDelivery.SourceRow) (mid k : Nat) : List ReviewedDelivery.SourceRow :=
  rows.map fun r =>
    if r.version.id = mid then { r with version := { r.version with revision := r.version.revision + k } } else r

private theorem addBoardRev_zero (b : ReviewBatchDispositions.Board) (mid : Nat) :
    addBoardRev b mid 0 = b := by
  cases b; simp only [addBoardRev, ReviewBatchDispositions.Board.mk.injEq, true_and]
  funext j; split <;> simp

private theorem addBatchRev_zero (active : ReviewAdvanceRounds.Batch) (mid : Nat) :
    addBatchRev active mid 0 = active := by
  cases active; simp [addBatchRev, addBoardRev_zero]

private theorem addRowsRev_zero (rows : List ReviewedDelivery.SourceRow) (mid : Nat) :
    addRowsRev rows mid 0 = rows := by
  induction rows with
  | nil => rfl
  | cons r rs ih =>
    simp only [addRowsRev, List.map_cons]
    have hR : (if r.version.id = mid then { r with version := { r.version with revision := r.version.revision + 0 } } else r) = r := by
      split <;> simp
    rw [hR]; exact congrArg (r :: ·) ih

private theorem addBatchRev_add (active : ReviewAdvanceRounds.Batch) (mid k1 k2 : Nat) :
    addBatchRev (addBatchRev active mid k1) mid k2 = addBatchRev active mid (k1 + k2) := by
  cases active with
  | mk p b rs h s e t rds =>
    cases b
    simp only [addBatchRev, addBoardRev, ReviewAdvanceRounds.Batch.mk.injEq,
      ReviewBatchDispositions.Board.mk.injEq, true_and, and_true]
    funext j; split <;> omega

private theorem addRowsRev_add (rows : List ReviewedDelivery.SourceRow) (mid k1 k2 : Nat) :
    addRowsRev (addRowsRev rows mid k1) mid k2 = addRowsRev rows mid (k1 + k2) := by
  induction rows with
  | nil => rfl
  | cons r rs ih =>
    simp only [addRowsRev, List.map_cons]
    have hR : (if (if r.version.id = mid then { r with version := { r.version with revision := r.version.revision + k1 } } else r).version.id = mid then
        { (if r.version.id = mid then { r with version := { r.version with revision := r.version.revision + k1 } } else r) with
          version := { (if r.version.id = mid then { r with version := { r.version with revision := r.version.revision + k1 } } else r).version with
            revision := (if r.version.id = mid then { r with version := { r.version with revision := r.version.revision + k1 } } else r).version.revision + k2 } }
      else (if r.version.id = mid then { r with version := { r.version with revision := r.version.revision + k1 } } else r)) =
      (if r.version.id = mid then { r with version := { r.version with revision := r.version.revision + (k1 + k2) } } else r) := by
      by_cases h : r.version.id = mid <;> simp [h, Nat.add_assoc]
    rw [hR]; exact congrArg (_ :: ·) ih

private def rowShape (r : ReviewedDelivery.SourceRow) :
    Nat × Nat × (WorkflowRecords.Cancellation ⊕ ReviewedDelivery.DeliverySnapshot) :=
  (r.version.id, r.version.generation, r.member)

private theorem addRowsRev_shape (rows : List ReviewedDelivery.SourceRow) (mid k : Nat) :
    (addRowsRev rows mid k).map rowShape = rows.map rowShape := by
  induction rows with
  | nil => rfl
  | cons r rs ih =>
    simp only [addRowsRev, List.map_cons]
    have hS : rowShape (if r.version.id = mid then { r with version := { r.version with revision := r.version.revision + k } } else r) = rowShape r := by
      by_cases h : r.version.id = mid <;> simp [h, rowShape]
    rw [hS]; exact congrArg (_ :: ·) ih

private theorem addRowsRev_goals (rows : List ReviewedDelivery.SourceRow) (mid k : Nat) :
    (addRowsRev rows mid k).map ReviewedDelivery.SourceRow.goal =
      rows.map ReviewedDelivery.SourceRow.goal := by
  induction rows with
  | nil => rfl
  | cons r rs ih =>
    simp only [addRowsRev, List.map_cons]
    have hG : (if r.version.id = mid then { r with version := { r.version with revision := r.version.revision + k } } else r).goal = r.goal := by
      by_cases h : r.version.id = mid <;> simp [h, ReviewedDelivery.SourceRow.goal]
    rw [hG]; exact congrArg (_ :: ·) ih

private theorem addRowsRev_ids (rows : List ReviewedDelivery.SourceRow) (mid k : Nat) :
    (addRowsRev rows mid k).map (fun r => r.version.id) = rows.map (fun r => r.version.id) := by
  induction rows with
  | nil => rfl
  | cons r rs ih =>
    simp only [addRowsRev, List.map_cons]
    have hI : (if r.version.id = mid then { r with version := { r.version with revision := r.version.revision + k } } else r).version.id = r.version.id := by
      by_cases h : r.version.id = mid <;> simp [h]
    rw [hI]; exact congrArg (_ :: ·) ih

private theorem addRowsRev_synced (rows : List ReviewedDelivery.SourceRow) (b : ReviewBatchDispositions.Board)
    (mid k : Nat) (hSync : ∀ r ∈ rows, r.version.revision = b.revision r.version.id) :
    ∀ r ∈ addRowsRev rows mid k, r.version.revision = (addBoardRev b mid k).revision r.version.id := by
  intro r hr
  obtain ⟨r0, hr0, rfl⟩ := List.mem_map.mp hr
  have h0 := hSync r0 hr0
  by_cases hEq : r0.version.id = mid
  · simp [hEq, addBoardRev, h0]
  · simp [hEq, addBoardRev, h0]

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
directly into `JointReviewProgress.JointStep` on the SAME plan, cycles, and
roster. Every `cleanupDispatch` write step (`end`/`complete`/`settle`) increments
the card's revision in BOTH `active.board.revision` and `rows` (matching
`internal/board/dispatch_release.go:98-111` + `transaction.go:195-207`), which
feeds directly into subsequent proposal checks, rework, and reservation facts. -/
inductive PreExistingJointStep (dpParams rqParams : Params) :
    PreExistingJointState → PreExistingJointState → Prop
  | cleanupDispatch (mid : Nat) (next : CleanupState)
      (hStep : DispatchCleanupStep dpParams ⟨col mid, execs.dispatch mid⟩ next) :
      PreExistingJointStep dpParams rqParams
        (.preRework p rs later active origs copies chain source cycle execs rows pending col cgen inGroup props)
        (.preRework p rs later (addBatchRev active mid 1) origs copies chain source cycle
          { execs with dispatch := JointReviewProgress.updateDp execs.dispatch mid next.dp }
          (addRowsRev rows mid 1) pending (fun k => if k = mid then next.col else col k) cgen inGroup props)
  | cleanupProposal (mid : Nat) (next : ProposalCardState)
      (hStep : ProposalStep dpParams rqParams
        ⟨inGroup mid, col mid, active.board.revision mid, cgen mid, execs.dispatch mid, props mid, none, none⟩ next)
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
      a.boundDispatchID = none → a.completedPayload = none →
      Path (PreExistingJointStep dpParams rqParams)
        (.preRework p rs later active origs copies chain source cycle execs rows pending col cgen inGroup props)
        (.preRework p rs later active origs copies chain source cycle execs rows pending col cgen inGroup
          (fun k => if k = mid then b.reqs else props k)) := by
  induction hPath with
  | @nil u =>
    intro execs col props _ _ _ _ _ hPr _ _
    have hEqP : (fun k => if k = mid then u.reqs else props k) = props := by
      funext k; by_cases hk : k = mid <;> simp [hk, hPr]
    rw [hEqP]; exact .nil _
  | @cons x y z hStep _ ih =>
    intro execs col props hIG hC hRev hG hD hPr hBid hPay
    cases hStep with
    | reject i hi rq' hReq =>
      have hStepP : ProposalStep dpParams rqParams
          ⟨inGroup mid, col mid, active.board.revision mid, cgen mid, execs.dispatch mid, props mid, none, none⟩
          { x with reqs := x.reqs.set i { x.reqs[i]'hi with req := rq' } } := by
        have hEqX : (⟨inGroup mid, col mid, active.board.revision mid, cgen mid, execs.dispatch mid, props mid, none, none⟩ : ProposalCardState) = x := by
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
        hIG hC hRev hG hD (by simp) hBid hPay
      have hEqP : (fun k => if k = mid then z.reqs else if k = mid then (x.reqs.set i { x.reqs[i]'hi with req := rq' }) else props k) =
          (fun k => if k = mid then z.reqs else props k) := by
        funext k; by_cases hk : k = mid <;> simp [hk]
      rw [hEqP] at hRest
      exact .cons hStep1 hRest

/-- Clean a list of member IDs `mids` sequentially on the SAME `preRework`
board, propagating actual incremented card revisions from every dispatch unbind
step into `active'.board.revision`, `rows'`, and proposal clearance checks:
- Valid wave-0 `prepared`/`accepted` `fix` dispatches stay intact with zero
  card revision bump;
- Every bound non-wave-0 `Dispatch.Inv` dispatch unbinds via
  `valid_dispatch_can_unbind`, strictly bumping `active'.board.revision mid` and
  `rows'` (`active.board.revision mid < active'.board.revision mid`), which
  automatically makes old-revision proposals non-blocking;
- Any remaining blocking proposals at the post-unbind revision `active'.board.revision mid`
  (including invalid-ID `usable = false` ones on already-unbound cards) are
  rejected via `reject_all_blocking_proposals_reject_only`. -/
private theorem clean_member_ids (dpParams rqParams : Params)
    (p : ReviewBatchDispositions.Plan) (rs : List ReviewBatchSchedule.Slot)
    (later : List ReviewBatchSchedule.Action)
    (origs : Nat → Option (String × String)) (copies : ReviewCopyProgress.Copies)
    (chain : List ReviewConclusion.Node) (source : ReviewBatchClosure.SealWindow)
    (cycle : Nat → String) (pending : List JointReviewProgress.CycleChange)
    (cgen : Nat → Nat) (inGroup : Nat → Bool)
    (mids : List Nat) (hNodup : mids.Nodup) :
    ∀ (active : ReviewAdvanceRounds.Batch) (execs : JointReviewProgress.ReworkExecState)
      (rows : List ReviewedDelivery.SourceRow) (col : Nat → Nat) (props : Nat → List ProposalSlot),
      (∀ r ∈ rows, r.version.revision = active.board.revision r.version.id) →
      (∀ mid ∈ mids,
        Dispatch.Inv dpParams (Dispatch.enc (execs.dispatch mid)) ∧
        col mid < 2 ∧
        (execs.dispatch mid).round + 1 ≤ dpParams "maxRound" ∧
        1 ≤ dpParams "maxEpoch" ∧
        (∀ q ∈ props mid, q.req.rev + 1 ≤ rqParams "maxRev")) →
      ∃ active' execs' rows' col' props',
        Path (PreExistingJointStep dpParams rqParams)
          (.preRework p rs later active origs copies chain source cycle execs rows pending col cgen inGroup props)
          (.preRework p rs later active' origs copies chain source cycle execs' rows' pending col' cgen inGroup props') ∧
        active' = { active with board := ⟨active.board.records, active'.board.revision⟩ } ∧
        rows'.map rowShape = rows.map rowShape ∧
        rows'.map ReviewedDelivery.SourceRow.goal = rows.map ReviewedDelivery.SourceRow.goal ∧
        rows'.map (fun r => r.version.id) = rows.map (fun r => r.version.id) ∧
        (∀ r ∈ rows', r.version.revision = active'.board.revision r.version.id) ∧
        execs'.claimExec = execs.claimExec ∧ execs'.publishedDelivery = execs.publishedDelivery ∧
        execs'.deliveredExec = execs.deliveredExec ∧ execs'.deliveredGen = execs.deliveredGen ∧
        execs'.dispatchFacts = execs.dispatchFacts ∧
        (∀ k, k ∉ mids →
          active'.board.revision k = active.board.revision k ∧
          execs'.dispatch k = execs.dispatch k ∧ col' k = col k ∧ props' k = props k) ∧
        (∀ mid ∈ mids,
          col' mid < 2 ∧
          active.board.revision mid ≤ active'.board.revision mid ∧
          active'.board.revision mid ≤ active.board.revision mid + 1 ∧
          ((execs.dispatch mid).bound = true → ¬ isWave0Fix dpParams execs cycle mid →
            active'.board.revision mid = active.board.revision mid + 1) ∧
          (isWave0Fix dpParams execs cycle mid →
            execs'.dispatch mid = execs.dispatch mid ∧ active'.board.revision mid = active.board.revision mid) ∧
          JointReviewReworkOps.FixDispatchAvailable dpParams
            (execs'.dispatch mid) (execs'.dispatchFacts mid) (cycle mid) (col' mid) ∧
          bareMoveBlocked rqParams (inGroup mid) (execs'.dispatch mid)
            (props' mid) (cgen mid) (active'.board.revision mid) = false) := by
  induction mids with
  | nil =>
    intro active execs rows col props hSync _
    exact ⟨active, execs, rows, col, props, .nil _, by cases active; cases ‹ReviewBatchDispositions.Board›; rfl,
      rfl, rfl, rfl, hSync, rfl, rfl, rfl, rfl, rfl,
      fun _ _ => ⟨rfl, rfl, rfl, rfl⟩, fun _ h => by cases h⟩
  | cons mid rest ih =>
    intro active execs rows col props hSync hValid
    obtain ⟨hNotInRest, hNodupRest⟩ := List.nodup_cons.mp hNodup
    obtain ⟨hInv, hCol, hRmR, hRmE, hRoomP⟩ := hValid mid (List.mem_cons_self ..)
    have hCleanOne : ∃ active1 execs1 rows1 col1 props1,
        Path (PreExistingJointStep dpParams rqParams)
          (.preRework p rs later active origs copies chain source cycle execs rows pending col cgen inGroup props)
          (.preRework p rs later active1 origs copies chain source cycle execs1 rows1 pending col1 cgen inGroup props1) ∧
        active1 = { active with board := ⟨active.board.records, active1.board.revision⟩ } ∧
        rows1.map rowShape = rows.map rowShape ∧
        rows1.map ReviewedDelivery.SourceRow.goal = rows.map ReviewedDelivery.SourceRow.goal ∧
        rows1.map (fun r => r.version.id) = rows.map (fun r => r.version.id) ∧
        (∀ r ∈ rows1, r.version.revision = active1.board.revision r.version.id) ∧
        execs1.claimExec = execs.claimExec ∧ execs1.publishedDelivery = execs.publishedDelivery ∧
        execs1.deliveredExec = execs.deliveredExec ∧ execs1.deliveredGen = execs.deliveredGen ∧
        execs1.dispatchFacts = execs.dispatchFacts ∧
        (∀ k, k ≠ mid →
          active1.board.revision k = active.board.revision k ∧
          execs1.dispatch k = execs.dispatch k ∧ col1 k = col k ∧ props1 k = props k) ∧
        col1 mid < 2 ∧
        active.board.revision mid ≤ active1.board.revision mid ∧
        active1.board.revision mid ≤ active.board.revision mid + 1 ∧
        ((execs.dispatch mid).bound = true → ¬ isWave0Fix dpParams execs cycle mid →
          active1.board.revision mid = active.board.revision mid + 1) ∧
        (isWave0Fix dpParams execs cycle mid →
          execs1.dispatch mid = execs.dispatch mid ∧ active1.board.revision mid = active.board.revision mid) ∧
        JointReviewReworkOps.FixDispatchAvailable dpParams
          (execs1.dispatch mid) (execs1.dispatchFacts mid) (cycle mid) (col1 mid) ∧
        bareMoveBlocked rqParams (inGroup mid) (execs1.dispatch mid)
          (props1 mid) (cgen mid) (active1.board.revision mid) = false := by
      by_cases hW0 : isWave0Fix dpParams execs cycle mid
      · have ⟨hB, hKd, hRp, hEp, hRr, hEr, hRec, hPh⟩ := hW0
        have hAvail : JointReviewReworkOps.FixDispatchAvailable dpParams
            (execs.dispatch mid) (execs.dispatchFacts mid) (cycle mid) (col mid) := by
          rcases hPh with ⟨h1, hCyc, hBef⟩ | h3
          · exact Or.inr (Or.inl ⟨hB, h1, hKd, hRp, hEp, hRr, hEr, hRec, hCyc, hBef⟩)
          · exact Or.inr (Or.inr ⟨hB, h3, hKd, hRp, hEp, hRr, hEr, hRec⟩)
        have hNotBlk : bareMoveBlocked rqParams (inGroup mid) (execs.dispatch mid)
            (props mid) (cgen mid) (active.board.revision mid) = false := by
          simp [bareMoveBlocked, hB]
        exact ⟨active, execs, rows, col, props, .nil _, by cases active; cases ‹ReviewBatchDispositions.Board›; rfl,
          rfl, rfl, rfl, hSync, rfl, rfl, rfl, rfl, rfl,
          fun _ _ => ⟨rfl, rfl, rfl, rfl⟩, hCol, Nat.le_refl _, Nat.le_succ _,
          fun _ hNot => False.elim (hNot hW0), fun _ => ⟨rfl, rfl⟩, hAvail, hNotBlk⟩
      · obtain ⟨s1, _, hCol1, hUnb1, _, hSameR, _, hUnbNoop, hBndStep⟩ := valid_dispatch_can_unbind hInv hCol
        let kBump : Nat := if (execs.dispatch mid).bound then 1 else 0
        let activeD := addBatchRev active mid kBump
        let rowsD := addRowsRev rows mid kBump
        let execsD : JointReviewProgress.ReworkExecState :=
          { execs with dispatch := JointReviewProgress.updateDp execs.dispatch mid s1.dp }
        let colD : Nat → Nat := fun k => if k = mid then s1.col else col k
        have hPathD : Path (PreExistingJointStep dpParams rqParams)
            (.preRework p rs later active origs copies chain source cycle execs rows pending col cgen inGroup props)
            (.preRework p rs later activeD origs copies chain source cycle execsD rowsD pending colD cgen inGroup props) := by
          cases hB : (execs.dispatch mid).bound with
          | false =>
            have hS1 := hUnbNoop hB
            have hEqE : execsD = execs := by
              cases execs; simp only [execsD, JointReviewProgress.ReworkExecState.mk.injEq, true_and, and_true]
              funext k; by_cases hk : k = mid
              · subst hk; simp [JointReviewProgress.updateDp, hS1]
              · simp [JointReviewProgress.updateDp, hk]
            have hEqC : colD = col := by
              funext k; by_cases hk : k = mid <;> simp [colD, hk, hS1]
            have hK0 : kBump = 0 := by simp [kBump, hB]
            simp only [activeD, rowsD, hK0, addBatchRev_zero, addRowsRev_zero, hEqE, hEqC]
            exact .nil _
          | true =>
            have hK1 : kBump = 1 := by simp [kBump, hB]
            simp only [activeD, rowsD, hK1]
            exact .cons (.cleanupDispatch mid s1 (hBndStep hB)) (.nil _)
        let pcs : ProposalCardState :=
          ⟨inGroup mid, colD mid, activeD.board.revision mid, cgen mid, execsD.dispatch mid, props mid, none, none⟩
        obtain ⟨pcs', hRejPath, hGrp', hGen', hDp', hCol', hRev', hClr'⟩ :=
          reject_all_blocking_proposals_reject_only rqParams pcs (fun q hq _ => hRoomP q hq)
        have hPathP := lift_reject_only dpParams rqParams p rs later activeD origs copies chain
          source cycle rowsD pending cgen inGroup mid hRejPath execsD colD props rfl rfl rfl rfl rfl rfl rfl rfl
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
            (props1 mid) (cgen mid) (activeD.board.revision mid) = false := by
          simpa [props1, hGrp', hDp', hGen', hRev', pcs] using hClr'
        refine ⟨activeD, execsD, rowsD, colD, props1, hPathD.append hPathP,
          rfl,
          addRowsRev_shape rows mid kBump,
          addRowsRev_goals rows mid kBump, addRowsRev_ids rows mid kBump,
          addRowsRev_synced rows active.board mid kBump hSync,
          rfl, rfl, rfl, rfl, rfl, ?_, hColD, ?_, ?_, ?_, fun h => False.elim (hW0 h), hAvail1, hClr1⟩
        · intro k hk
          simp [activeD, addBatchRev, addBoardRev, execsD, colD, props1, JointReviewProgress.updateDp, hk]
        · simp [activeD, addBatchRev, addBoardRev]
        · simp only [activeD, addBatchRev, addBoardRev, ite_true, kBump]
          cases (execs.dispatch mid).bound <;> simp
        · intro hBnd _
          simp [activeD, addBatchRev, addBoardRev, kBump, hBnd]
    obtain ⟨active1, execs1, rows1, col1, props1, hP1,
      hAct1, hSh1, hGl1, hId1, hSy1,
      hCE1, hPD1, hDE1, hDG1, hDF1, hPres1, hC1, hRevLe1, hRevUb1, hRevEq1, hW1, hA1, hB1⟩ := hCleanOne
    have hValidRest : ∀ m ∈ rest,
        Dispatch.Inv dpParams (Dispatch.enc (execs1.dispatch m)) ∧
        col1 m < 2 ∧
        (execs1.dispatch m).round + 1 ≤ dpParams "maxRound" ∧
        1 ≤ dpParams "maxEpoch" ∧
        (∀ q ∈ props1 m, q.req.rev + 1 ≤ rqParams "maxRev") := by
      intro m hm
      have hNe : m ≠ mid := fun h => hNotInRest (h ▸ hm)
      obtain ⟨_, hD, hC, hPr⟩ := hPres1 m hNe
      rw [hD, hC, hPr]
      exact hValid m (List.mem_cons_of_mem _ hm)
    obtain ⟨active', execs', rows', col', props', hP2,
      hAct2, hSh2, hGl2, hId2, hSy2,
      hCE2, hPD2, hDE2, hDG2, hDF2, hPres2, hCleanRest⟩ :=
      ih hNodupRest active1 execs1 rows1 col1 props1 hSy1 hValidRest
    have hActAll : active' = { active with board := ⟨active.board.records, active'.board.revision⟩ } := by
      rw [hAct2, hAct1]
    refine ⟨active', execs', rows', col', props', hP1.append hP2,
      hActAll, hSh2.trans hSh1, hGl2.trans hGl1, hId2.trans hId1, hSy2,
      hCE2.trans hCE1, hPD2.trans hPD1, hDE2.trans hDE1, hDG2.trans hDG1, hDF2.trans hDF1, ?_, ?_⟩
    · intro k hk
      have hNe : k ≠ mid := fun h => hk (by simp [h])
      have hNR : k ∉ rest := fun h => hk (List.mem_cons_of_mem _ h)
      obtain ⟨hR2, hD2, hC2, hPr2⟩ := hPres2 k hNR
      obtain ⟨hR1, hD1, hC1, hPr1⟩ := hPres1 k hNe
      exact ⟨hR2.trans hR1, hD2.trans hD1, hC2.trans hC1, hPr2.trans hPr1⟩
    · intro m hm
      rcases List.mem_cons.mp hm with rfl | hInR
      · obtain ⟨hR2, hD2, hC2, hPr2⟩ := hPres2 m hNotInRest
        refine ⟨hC2 ▸ hC1, hR2 ▸ hRevLe1, hR2 ▸ hRevUb1, fun hB hNW => hR2.trans (hRevEq1 hB hNW),
          fun hw => ⟨hD2.trans (hW1 hw).1, hR2.trans (hW1 hw).2⟩, ?_, ?_⟩
        · rw [hD2, hC2, hDF2]; exact hA1
        · rw [hD2, hPr2, hR2]; exact hB1
      · obtain ⟨hCm, hLeM, hUbM, hEqM, hWm, hAm, hBm⟩ := hCleanRest m hInR
        have hNe : m ≠ mid := fun h => hNotInRest (h ▸ hInR)
        obtain ⟨hR1, hD1, _, _⟩ := hPres1 m hNe
        refine ⟨hCm, hR1 ▸ hLeM, hR1 ▸ hUbM, fun hB hNW => ?_, fun hw => ?_, hAm, hBm⟩
        · have hw1 : ¬ isWave0Fix dpParams execs1 cycle m := by
            intro h1; exact hNW (by simpa [isWave0Fix, hD1, hDF1] using h1)
          rw [← hR1]; exact hEqM (hD1 ▸ hB) hw1
        · have hw1 : isWave0Fix dpParams execs1 cycle m := by
            simpa [isWave0Fix, hD1, hDF1] using hw
          exact ⟨(hWm hw1).1.trans hD1, (hWm hw1).2.trans hR1⟩

/-- Real continuous bridge from dirty pre-existing dispatches & blocking
proposals directly into `JointReviewProgress.JointState.rework` and
`JointReviewReworkOps.rework_ops_can_finish` on the EXACT SAME plan, cycles,
and roster, propagating real incremented card revisions from dispatch cleanup
into `activeClean.board.revision`, `rowsClean`, proposal clearance checks,
rework, and final reservation observation facts. -/
theorem preexisting_cleanup_bridges_joint_rework
    (dpParams rqParams : Params)
    (p : ReviewBatchDispositions.Plan) (rs : List ReviewBatchSchedule.Slot)
    (later : List ReviewBatchSchedule.Action) (active0 : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : ReviewCopyProgress.Copies)
    (chain : List ReviewConclusion.Node) (source : ReviewBatchClosure.SealWindow)
    (cycle : Nat → String) (execs0 : JointReviewProgress.ReworkExecState)
    (rows0 : List ReviewedDelivery.SourceRow) (pending : List JointReviewProgress.CycleChange)
    (col0 : Nat → Nat) (cgen : Nat → Nat) (inGroup : Nat → Bool) (props0 : Nat → List ProposalSlot)
    (ops : List JointReviewReworkOps.ReworkOp)
    (mkEntry : ReviewAdvanceRounds.Batch → ReviewBatchClosure.Entry) (basis : String)
    (mkPages : List ReviewedDelivery.SourceRow → List JointReviewProgress.DeliveryUploadPage)
    (mkObs : ReviewAdvanceRounds.Batch → ReviewedDelivery.Observation)
    (header : JointReviewProgress.UploadHeader) (actor : JointReviewProgress.UploadActor)
    (hRowIDsNodup : (rows0.map fun r => r.version.id).Nodup)
    (hSync0 : ∀ r ∈ rows0, r.version.revision = active0.board.revision r.version.id)
    (live : 0 < (rows0.map ReviewedDelivery.SourceRow.goal).count .deliver)
    (hValid : ∀ r ∈ rows0, r.goal = .deliver →
      Dispatch.Inv dpParams (Dispatch.enc (execs0.dispatch r.version.id)) ∧
      col0 r.version.id < 2 ∧
      (execs0.dispatch r.version.id).round + 1 ≤ dpParams "maxRound" ∧
      1 ≤ dpParams "maxEpoch" ∧
      (∀ q ∈ props0 r.version.id, q.req.rev + 1 ≤ rqParams "maxRev"))
    (hAdmClean : ∀ (activeClean : ReviewAdvanceRounds.Batch)
      (execsClean : JointReviewProgress.ReworkExecState)
      (rowsClean : List ReviewedDelivery.SourceRow) (colClean : Nat → Nat),
      activeClean = { active0 with board := ⟨active0.board.records, activeClean.board.revision⟩ } →
      rowsClean.map rowShape = rows0.map rowShape →
      rowsClean.map ReviewedDelivery.SourceRow.goal = rows0.map ReviewedDelivery.SourceRow.goal →
      rowsClean.map (fun r => r.version.id) = rows0.map (fun r => r.version.id) →
      (∀ r ∈ rowsClean, r.version.revision = activeClean.board.revision r.version.id) →
      execsClean.claimExec = execs0.claimExec →
      execsClean.publishedDelivery = execs0.publishedDelivery →
      execsClean.deliveredExec = execs0.deliveredExec →
      execsClean.deliveredGen = execs0.deliveredGen →
      execsClean.dispatchFacts = execs0.dispatchFacts →
      (∀ r ∈ rows0, r.goal = .deliver →
        colClean r.version.id < 2 ∧
        active0.board.revision r.version.id ≤ activeClean.board.revision r.version.id ∧
        activeClean.board.revision r.version.id ≤ active0.board.revision r.version.id + 1 ∧
        ((execs0.dispatch r.version.id).bound = true → ¬ isWave0Fix dpParams execs0 cycle r.version.id →
          activeClean.board.revision r.version.id = active0.board.revision r.version.id + 1) ∧
        (isWave0Fix dpParams execs0 cycle r.version.id →
          execsClean.dispatch r.version.id = execs0.dispatch r.version.id ∧
          activeClean.board.revision r.version.id = active0.board.revision r.version.id) ∧
        JointReviewReworkOps.FixDispatchAvailable dpParams
          (execsClean.dispatch r.version.id) (execsClean.dispatchFacts r.version.id)
          (cycle r.version.id) (colClean r.version.id)) →
      JointReviewReworkOps.OpsAdmissible
        (JointReviewReworkOps.ReworkReadyToClose mkEntry basis (mkPages rowsClean) (mkObs activeClean) header) ops
        (.rework p rs later activeClean origs copies chain source cycle execsClean rowsClean pending)) :
    ∃ activeClean execsClean rowsClean t,
      (∀ r ∈ rows0, r.goal = .deliver → (execs0.dispatch r.version.id).bound = true →
        ¬ isWave0Fix dpParams execs0 cycle r.version.id →
        activeClean.board.revision r.version.id = active0.board.revision r.version.id + 1) ∧
      (∀ r ∈ rows0, r.goal = .deliver → isWave0Fix dpParams execs0 cycle r.version.id →
        execsClean.dispatch r.version.id = execs0.dispatch r.version.id ∧
        activeClean.board.revision r.version.id = active0.board.revision r.version.id) ∧
      (∀ r ∈ rowsClean, r.version.revision = activeClean.board.revision r.version.id) ∧
      Path (PreExistingJointStep dpParams rqParams)
        (.preRework p rs later active0 origs copies chain source cycle execs0 rows0 pending col0 cgen inGroup props0)
        (.joint (.rework p rs later activeClean origs copies chain source cycle execsClean rowsClean pending)) ∧
      Path (PreExistingJointStep dpParams rqParams)
        (.joint (.rework p rs later activeClean origs copies chain source cycle execsClean rowsClean pending))
        (.joint t) ∧
      jointOutcomes (.joint t) = some (rows0.map ReviewedDelivery.SourceRow.goal) := by
  let delivRows := rows0.filter (fun r => r.goal == .deliver)
  let mids := delivRows.map (fun r => r.version.id)
  have hSub : mids.Sublist (rows0.map fun r => r.version.id) := (List.filter_sublist).map _
  have hNodupMids : mids.Nodup := hRowIDsNodup.sublist hSub
  have hValidMids : ∀ mid ∈ mids,
      Dispatch.Inv dpParams (Dispatch.enc (execs0.dispatch mid)) ∧
      col0 mid < 2 ∧
      (execs0.dispatch mid).round + 1 ≤ dpParams "maxRound" ∧
      1 ≤ dpParams "maxEpoch" ∧
      (∀ q ∈ props0 mid, q.req.rev + 1 ≤ rqParams "maxRev") := by
    intro mid hm
    obtain ⟨r, hrFilt, rfl⟩ := List.mem_map.mp hm
    obtain ⟨hrIn, hrGoal⟩ := List.mem_filter.mp hrFilt
    exact hValid r hrIn (beq_iff_eq.mp hrGoal)
  obtain ⟨activeClean, execsClean, rowsClean, colClean, propsClean, hCleanPath,
    hAct, hSh, hGl, hId, hSy,
    hCE, hPD, hDE, hDG, hDF, _, hCleanAll⟩ :=
    clean_member_ids dpParams rqParams p rs later origs copies chain source cycle
      pending cgen inGroup mids hNodupMids active0 execs0 rows0 col0 props0 hSync0 hValidMids
  have hRowClean0 : ∀ r ∈ rows0, r.goal = .deliver →
      colClean r.version.id < 2 ∧
      active0.board.revision r.version.id ≤ activeClean.board.revision r.version.id ∧
      activeClean.board.revision r.version.id ≤ active0.board.revision r.version.id + 1 ∧
      ((execs0.dispatch r.version.id).bound = true → ¬ isWave0Fix dpParams execs0 cycle r.version.id →
        activeClean.board.revision r.version.id = active0.board.revision r.version.id + 1) ∧
      (isWave0Fix dpParams execs0 cycle r.version.id →
        execsClean.dispatch r.version.id = execs0.dispatch r.version.id ∧
        activeClean.board.revision r.version.id = active0.board.revision r.version.id) ∧
      JointReviewReworkOps.FixDispatchAvailable dpParams
        (execsClean.dispatch r.version.id) (execsClean.dispatchFacts r.version.id)
        (cycle r.version.id) (colClean r.version.id) ∧
      bareMoveBlocked rqParams (inGroup r.version.id) (execsClean.dispatch r.version.id)
        (propsClean r.version.id) (cgen r.version.id) (activeClean.board.revision r.version.id) = false := by
    intro r hr hGoal
    exact hCleanAll r.version.id
      (List.mem_map.mpr ⟨r, List.mem_filter.mpr ⟨hr, beq_iff_eq.mpr hGoal⟩, rfl⟩)
  have hInMidsOfClean : ∀ r ∈ rowsClean, r.goal = .deliver → r.version.id ∈ mids := by
    intro r hr hGoal
    obtain ⟨i, hi, rfl⟩ := List.getElem_of_mem hr
    have hLen : rowsClean.length = rows0.length := by
      have := congrArg List.length hGl; simpa using this
    have hi0 : i < rows0.length := hLen ▸ hi
    have hGoal0 : (rows0[i]'hi0).goal = .deliver := by
      have hEq : (rowsClean.map ReviewedDelivery.SourceRow.goal)[i]? =
          (rows0.map ReviewedDelivery.SourceRow.goal)[i]? := by rw [hGl]
      simp [hi, hi0, hGoal] at hEq
      exact hEq.symm
    have hIdEq : (rowsClean[i]'hi).version.id = (rows0[i]'hi0).version.id := by
      have hEq : (rowsClean.map fun x => x.version.id)[i]? =
          (rows0.map fun x => x.version.id)[i]? := by rw [hId]
      simp [hi, hi0] at hEq
      exact hEq
    rw [hIdEq]
    exact List.mem_map.mpr ⟨rows0[i]'hi0,
      List.mem_filter.mpr ⟨List.getElem_mem hi0, beq_iff_eq.mpr hGoal0⟩, rfl⟩
  have hEnter : PreExistingJointStep dpParams rqParams
      (.preRework p rs later activeClean origs copies chain source cycle execsClean rowsClean pending colClean cgen inGroup propsClean)
      (.joint (.rework p rs later activeClean origs copies chain source cycle execsClean rowsClean pending)) := by
    refine .enterJointRework fun r hr hG => ?_
    obtain ⟨hC, _, _, _, _, hA, hB⟩ := hCleanAll r.version.id (hInMidsOfClean r hr hG)
    exact ⟨hC, hA, hB⟩
  have hAdm := hAdmClean activeClean execsClean rowsClean colClean
    hAct hSh hGl hId hSy hCE hPD hDE hDG hDF
    (fun r hr hG => let h := hRowClean0 r hr hG; ⟨h.1, h.2.1, h.2.2.1, h.2.2.2.1, h.2.2.2.2.1, h.2.2.2.2.2.1⟩)
  have hLiveClean : 0 < (rowsClean.map ReviewedDelivery.SourceRow.goal).count .deliver := by
    rw [hGl]; exact live
  obtain ⟨t, hJointPath, hJointOut⟩ :=
    JointReviewReworkOps.rework_ops_can_finish
      (.rework p rs later activeClean origs copies chain source cycle execsClean rowsClean pending)
      ops mkEntry basis (mkPages rowsClean) (mkObs activeClean) header actor hLiveClean hAdm
  refine ⟨activeClean, execsClean, rowsClean, t,
    fun r hr hG hB hNW => (hRowClean0 r hr hG).2.2.2.1 hB hNW,
    fun r hr hG hw => (hRowClean0 r hr hG).2.2.2.2.1 hw,
    hSy,
    hCleanPath.append (.cons hEnter (.nil _)),
    hJointPath.lift PreExistingJointState.joint PreExistingJointStep.jointStep,
    by simpa [jointOutcomes, JointReviewProgress.goals, hGl] using hJointOut⟩

private abbrev mixDpParams : Params := fun _ => 4
private abbrev mixRqParams : Params := fun _ => 8
private abbrev mixBaseSha : String := "0000000000000000000000000000000000000000"
private abbrev mixSha1 : String := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
private abbrev mixSha2 : String := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
private abbrev mixPlan0 : ReviewBatchDispositions.Plan := ⟨false, 1, [false, false], [false, false]⟩
private abbrev mixR0 : ReviewReworkProgress.Run :=
  ⟨0, 0, 1, fun _ => 1, [⟨0, 0⟩, ⟨0, 1⟩, ⟨0, 2⟩], fun _ => false, false⟩
private abbrev mixActive0 : ReviewAdvanceRounds.Batch :=
  ⟨mixPlan0, ⟨fun _ => [], fun id => if id = 3 then 1 else 2⟩, [mixR0], mixSha1, 1, 1, mixSha1, []⟩
private abbrev mixNode0 : ReviewConclusion.Node :=
  ⟨"run-0", "", mixSha1, "", "b1", "PMQA", "codex", mixBaseSha, true, ["t0", "t1", "t2"]⟩
private abbrev mixOrigs0 : Nat → Option (String × String) :=
  fun id => if id = 0 then some ("run-0", mixSha1) else none
private abbrev mixPubRun : ReviewRun.Rn := ⟨6, 1, 1, true, true, true, true, true, true, false, false⟩
private abbrev mixCopies0 : ReviewCopyProgress.Copies := fun _ _ => mixPubRun
private abbrev mixCycle0 : Nat → String :=
  fun id => if id = 0 then "cyc-0" else if id = 1 then "cyc-1" else if id = 2 then "cyc-2" else "cyc-3"
private abbrev mixCleanSt : ReviewObligation.St :=
  { planned := true, bound := true, done := false, count := 1,
    has := fun i => decide (i = 0), req := fun _ _ => false, closed := fun _ => false,
    cur := fun _ _ => false, cycNeed := false, cycFrom := 0, dropRec := fun _ => false,
    dropFloor := fun _ => 0, droppedRoles := fun _ => false, recKind := 0,
    recRoles := fun _ => false, recFloor := 0, recReleased := false }
private abbrev mixSource0 : ReviewBatchClosure.SealWindow :=
  ⟨1, 1, [0, 1, 2], fun id => decide (id = 3), fun _ => mixCleanSt, [],
    [⟨0, true, false⟩, ⟨1, true, false⟩, ⟨2, true, false⟩, ⟨3, false, true⟩], true⟩
private abbrev mixDp0 : Dispatch.Dp := ⟨1, 1, true, 5, 1, false, true, false, false, false⟩
private abbrev mixDp2 : Dispatch.Dp := ⟨1, 1, true, 1, 0, false, false, false, false, false⟩
private abbrev mixDpEmpty : Dispatch.Dp := ⟨0, 0, false, 0, 0, false, false, false, false, false⟩
private abbrev mixExecs0 : JointReviewProgress.ReworkExecState :=
  ⟨fun _ => "exec", fun _ => none, fun _ => "exec", fun _ => 1,
    fun id => if id = 0 then mixDp0 else if id = 2 then mixDp2 else mixDpEmpty,
    fun id => ⟨true, mixCycle0 id, true⟩⟩
private abbrev mixSnap : ReviewedDelivery.DeliverySnapshot :=
  JointReviewProgress.snapshotFromRecord ⟨0, "exec", 1, 2, mixSha1⟩ []
private abbrev mixRows0 : List ReviewedDelivery.SourceRow :=
  [⟨⟨0, 2, 1⟩, .inr mixSnap⟩, ⟨⟨1, 2, 1⟩, .inr mixSnap⟩,
   ⟨⟨2, 2, 1⟩, .inr mixSnap⟩, ⟨⟨3, 1, 0⟩, .inl WorkflowRecords.authorized⟩]
private abbrev mixOldProp : ProposalSlot := ⟨⟨1, 1, 1, true, 2⟩, 10, true, false, true⟩
private abbrev mixBadProp : ProposalSlot := ⟨⟨1, 1, 1, true, 2⟩, 11, true, false, false⟩
private abbrev mixGoodProp : ProposalSlot := ⟨⟨1, 1, 1, true, 2⟩, 12, true, false, true⟩
private abbrev mixProps0 : Nat → List ProposalSlot :=
  fun id => if id = 0 then [mixOldProp] else if id = 1 then [mixBadProp, mixGoodProp] else []
private abbrev mixStart : PreExistingJointState :=
  .preRework mixPlan0 [] [] mixActive0 mixOrigs0 mixCopies0 [mixNode0] mixSource0 mixCycle0
    mixExecs0 mixRows0 [] (fun _ => 1) (fun _ => 1) (fun _ => true) mixProps0

private theorem latestAction_fixed_closed (l : ReviewReworkProgress.Ledger)
    (k : ReviewReworkProgress.Pair) (r : ReviewReworkProgress.Record)
    (hLat : ReviewReworkProgress.latest l k = some r) (hFix : r.status = .fixed)
    (hMech : r.mechanical = "") (hEv : r.evidence.fixCommit = mixSha2) (reviewed : String) (must tip : Bool) :
    ReviewConclusion.latestAction l k reviewed must tip =
      ReviewConclusion.latestAction
        ⟨[⟨0, none, k, 0, 0, 0, 0, ⟨0, 0, 0⟩, 0, .fixed, "", ⟨mixSha2, "", ""⟩⟩], fun _ => 0⟩
        k reviewed must tip := by
  simp only [ReviewConclusion.latestAction, hLat, bind, Option.bind, hFix, hMech, hEv]
  simp [ReviewReworkProgress.latest]

/-- Concrete 0-assumption 4-member mixed end-to-end joint rework witness proving
the FULL post-cleanup revision chain from cleanup → proposal staleness → rework
→ delivery reservation:
- Member 0 (`.deliver`, starts `rev = 2`): legacy bound `failed` `sync` dispatch
  + open proposal at `rev = 2`. Unbinding strictly increments `m0`'s revision
  (`activeClean.board.revision 0 > 2`), automatically making its `rev = 2`
  proposal non-blocking (`bareMoveBlocked` at the new revision is `false` even
  without rejecting it) and threading the new revision into `rowsClean` and the
  delivery reservation;
- Member 1 (`.deliver`, starts `rev = 2`): unbound card with 2 blocking proposals
  at `rev = 2` (1 `usable = false` invalid ID + 1 `usable = true`) -> stays at
  `rev = 2`, rejects both via `RejectOnlyStep`;
- Member 2 (`.deliver`, starts `rev = 2`): wave-0 `prepared` `fix` dispatch ->
  preserved directly without unbinding (`execsClean.dispatch 2 = mixDp2`,
  `activeClean.board.revision 2 = 2`);
- Member 3 (`.cancel`, `rev = 1`): withdrawn/excluded historical member. -/
theorem witness_mixed_preexisting_roster_reaches_outcomes :
    bareMoveBlocked mixRqParams true mixDpEmpty (mixProps0 1) 1 2 = true ∧
    ∃ activeClean execsClean rowsClean t,
      activeClean.board.revision 0 = 3 ∧
      bareMoveBlocked mixRqParams true mixDpEmpty (mixProps0 0) 1 (activeClean.board.revision 0) = false ∧
      execsClean.dispatch 2 = mixDp2 ∧
      activeClean.board.revision 2 = 2 ∧
      (∀ r ∈ rowsClean, r.version.revision = activeClean.board.revision r.version.id) ∧
      Path (PreExistingJointStep mixDpParams mixRqParams) mixStart
        (.joint (.rework mixPlan0 [] [] activeClean mixOrigs0 mixCopies0 [mixNode0] mixSource0
          mixCycle0 execsClean rowsClean [])) ∧
      Path (PreExistingJointStep mixDpParams mixRqParams)
        (.joint (.rework mixPlan0 [] [] activeClean mixOrigs0 mixCopies0 [mixNode0] mixSource0
          mixCycle0 execsClean rowsClean []))
        (.joint t) ∧
      jointOutcomes (.joint t) = some [.deliver, .deliver, .deliver, .cancel] := by
  let wFix : ReviewReworkProgress.Run → ReviewReworkProgress.Window := fun _ =>
    ⟨fun id => ⟨id, id + 1, 1⟩, fun _ => true, fun _ => true, fun _ => ⟨mixSha2, "verified", "fixed"⟩⟩
  let ops : List JointReviewReworkOps.ReworkOp :=
    [JointReviewReworkOps.ReworkOp.submitFix wFix mixR0 ⟨0, 0⟩,
     JointReviewReworkOps.ReworkOp.submitFix wFix mixR0 ⟨0, 1⟩,
     JointReviewReworkOps.ReworkOp.submitFix wFix mixR0 ⟨0, 2⟩]
  let cycRun : ReviewCycle.Run :=
    ⟨"run-0", "b1", .pmqa, true, some (fun id => some (mixCycle0 id))⟩
  let mkEntry : ReviewAdvanceRounds.Batch → ReviewBatchClosure.Entry := fun b =>
    let batch : ReviewBatchClosure.Batch :=
      ⟨"b1", "p1", "", mixBaseSha, b.head, b.revision, [0, 1, 2],
        [(.pmqa, "required"), (.security, "N/A: repo")], "en"⟩
    let vrun : ReviewBatchClosure.ViewRun :=
      ⟨true, true, some mixR0, ReviewBatchDispositions.ledger b.board 0, cycRun⟩
    let mat : ReviewBatchClosure.Materials :=
      ⟨[vrun], "digest", true, true, fun _ => "run-0",
        fun id => ⟨mixCycle0 id, "empty", []⟩, fun id => decide (id = 3), true⟩
    ⟨batch, mat, "agy"⟩
  let mkPages : List ReviewedDelivery.SourceRow → List JointReviewProgress.DeliveryUploadPage := fun rs =>
    match rs with
    | [r0, r1, r2, r3] =>
      [⟨[⟨r0.version, mixSha1, .deliver⟩, ⟨r1.version, mixSha1, .deliver⟩,
         ⟨r2.version, mixSha1, .deliver⟩, ⟨r3.version, "", .cancel⟩], [],
        by change RosterAssembly.partOK 4 0 = true; decide⟩]
    | _ => []
  let mkObs : ReviewAdvanceRounds.Batch → ReviewedDelivery.Observation := fun b =>
    ⟨mixSha1, b.board.revision, fun id => if id = 3 then 0 else 1⟩
  let header : JointReviewProgress.UploadHeader :=
    ⟨false, "fast_forward", "", false, "", none, 1, "deliver", "refs/heads/v2",
      mixBaseSha, mixBaseSha, mixSha1, "g1", "ex", "ax", 1, "dec"⟩
  let actor : JointReviewProgress.UploadActor := ⟨"client", 1, "cex", "iex"⟩
  have hBlk1 : bareMoveBlocked mixRqParams true mixDpEmpty (mixProps0 1) 1 2 = true := by decide
  have hSync0 : ∀ r ∈ mixRows0, r.version.revision = mixActive0.board.revision r.version.id := by
    intro r hr; simp only [mixRows0, List.mem_cons, List.not_mem_nil, or_false] at hr
    rcases hr with rfl | rfl | rfl | rfl <;> rfl
  have hValid : ∀ r ∈ mixRows0, r.goal = .deliver →
      Dispatch.Inv mixDpParams (Dispatch.enc (mixExecs0.dispatch r.version.id)) ∧
      (1 : Nat) < 2 ∧
      (mixExecs0.dispatch r.version.id).round + 1 ≤ mixDpParams "maxRound" ∧
      1 ≤ mixDpParams "maxEpoch" ∧
      (∀ q ∈ mixProps0 r.version.id, q.req.rev + 1 ≤ mixRqParams "maxRev") := by
    intro r hr hG
    simp only [mixRows0, List.mem_cons, List.not_mem_nil, or_false] at hr
    rcases hr with rfl | rfl | rfl | rfl
    · refine ⟨mk_dispatch_inv (by decide) (by decide) (by decide) (by decide)
        ⟨by simp [mixDp0], by simp [mixDp0], by simp [mixDp0], by simp [mixDp0],
         by simp [mixDp0], by simp [mixDp0], by simp [mixDp0], by simp [mixDp0],
         by simp [mixDp0], by simp [mixDp0], by simp [mixDp0]⟩,
        by decide, by decide, by decide, fun q hq => by
          have := List.mem_singleton.mp hq; subst this; decide⟩
    · refine ⟨mk_dispatch_inv (by decide) (by decide) (by decide) (by decide)
        ⟨by simp [mixDpEmpty], by simp [mixDpEmpty], by simp [mixDpEmpty], by simp [mixDpEmpty],
         by simp [mixDpEmpty], by simp [mixDpEmpty], by simp [mixDpEmpty], by simp [mixDpEmpty],
         by simp [mixDpEmpty], by simp [mixDpEmpty], by simp [mixDpEmpty]⟩,
        by decide, by decide, by decide, fun q hq => by
          rcases List.mem_cons.mp hq with rfl | hq2
          · decide
          · have := List.mem_singleton.mp hq2; subst this; decide⟩
    · refine ⟨mk_dispatch_inv (by decide) (by decide) (by decide) (by decide)
        ⟨by simp [mixDp2], by simp [mixDp2], by simp [mixDp2], by simp [mixDp2],
         by simp [mixDp2], by simp [mixDp2], by simp [mixDp2], by simp [mixDp2],
         by simp [mixDp2], by simp [mixDp2], by simp [mixDp2]⟩,
        by decide, by decide, by decide, fun _ h => by cases h⟩
    · simp [ReviewedDelivery.SourceRow.goal] at hG
  have hAdmClean : ∀ (activeClean : ReviewAdvanceRounds.Batch)
      (execsClean : JointReviewProgress.ReworkExecState)
      (rowsClean : List ReviewedDelivery.SourceRow) (colClean : Nat → Nat),
      activeClean = { mixActive0 with board := ⟨mixActive0.board.records, activeClean.board.revision⟩ } →
      rowsClean.map rowShape = mixRows0.map rowShape →
      rowsClean.map ReviewedDelivery.SourceRow.goal = mixRows0.map ReviewedDelivery.SourceRow.goal →
      rowsClean.map (fun r => r.version.id) = mixRows0.map (fun r => r.version.id) →
      (∀ r ∈ rowsClean, r.version.revision = activeClean.board.revision r.version.id) →
      execsClean.claimExec = mixExecs0.claimExec →
      execsClean.publishedDelivery = mixExecs0.publishedDelivery →
      execsClean.deliveredExec = mixExecs0.deliveredExec →
      execsClean.deliveredGen = mixExecs0.deliveredGen →
      execsClean.dispatchFacts = mixExecs0.dispatchFacts →
      (∀ r ∈ mixRows0, r.goal = .deliver →
        colClean r.version.id < 2 ∧
        mixActive0.board.revision r.version.id ≤ activeClean.board.revision r.version.id ∧
        activeClean.board.revision r.version.id ≤ mixActive0.board.revision r.version.id + 1 ∧
        ((mixExecs0.dispatch r.version.id).bound = true → ¬ isWave0Fix mixDpParams mixExecs0 mixCycle0 r.version.id →
          activeClean.board.revision r.version.id = mixActive0.board.revision r.version.id + 1) ∧
        (isWave0Fix mixDpParams mixExecs0 mixCycle0 r.version.id →
          execsClean.dispatch r.version.id = mixExecs0.dispatch r.version.id ∧
          activeClean.board.revision r.version.id = mixActive0.board.revision r.version.id) ∧
        JointReviewReworkOps.FixDispatchAvailable mixDpParams
          (execsClean.dispatch r.version.id) (execsClean.dispatchFacts r.version.id)
          (mixCycle0 r.version.id) (colClean r.version.id)) →
      JointReviewReworkOps.OpsAdmissible
        (JointReviewReworkOps.ReworkReadyToClose mkEntry "basis" (mkPages rowsClean) (mkObs activeClean) header) ops
        (.rework mixPlan0 [] [] activeClean mixOrigs0 mixCopies0 [mixNode0] mixSource0 mixCycle0 execsClean rowsClean []) := by
    intro activeClean execsClean rowsClean colClean hAct hSh hGl hId hSy _ hPD _ _ _ hAv
    cases activeClean with
    | mk plClean bdClean rnsClean hdClean revBatchClean planRevClean planTgtClean chgsClean =>
      cases bdClean with
      | mk recsClean revClean =>
        simp only [ReviewAdvanceRounds.Batch.mk.injEq, ReviewBatchDispositions.Board.mk.injEq] at hAct
        obtain ⟨rfl, ⟨rfl, _⟩, rfl, rfl, rfl, rfl, rfl, rfl⟩ := hAct
        have hM0 := hAv ⟨⟨0, 2, 1⟩, .inr mixSnap⟩ (by simp [mixRows0]) rfl
        have hM1 := hAv ⟨⟨1, 2, 1⟩, .inr mixSnap⟩ (by simp [mixRows0]) rfl
        have hM2 := hAv ⟨⟨2, 2, 1⟩, .inr mixSnap⟩ (by simp [mixRows0]) rfl
        have hUb0 : revClean 0 ≤ 3 := hM0.2.2.1
        have hUb1 : revClean 1 ≤ 3 := hM1.2.2.1
        have hUb2 : revClean 2 ≤ 3 := hM2.2.2.1
        have hAv0 := hM0.2.2.2.2.2
        have hAv1 := hM1.2.2.2.2.2
        have hAv2 := hM2.2.2.2.2.2
        have hElig : JointReviewProgress.fixDispatchEligible mixSha1 [mixNode0] mixSha1 mixNode0 = true := by decide
        have hRdy0 : ReviewReworkProgress.Ready (wFix mixR0) ⟨0, 0⟩ := ⟨rfl, rfl, by decide, by decide⟩
        have hRdy1 : ReviewReworkProgress.Ready (wFix mixR0) ⟨0, 1⟩ := ⟨rfl, rfl, by decide, by decide⟩
        have hRdy2 : ReviewReworkProgress.Ready (wFix mixR0) ⟨0, 2⟩ := ⟨rfl, rfl, by decide, by decide⟩
        have hRunMem : mixR0 ∈ mixActive0.runs := by simp
        refine JointReviewReworkOps.OpsAdmissible.submitFix mixNode0 mixDpParams (colClean 0) rfl hElig hAv0
          hRunMem (by simp) hRdy0 (by simp only []; omega) ?_
        intro _ _ _
        refine JointReviewReworkOps.OpsAdmissible.submitFix mixNode0 mixDpParams (colClean 1) rfl hElig
          (by simpa [JointReviewProgress.updateDp, JointReviewProgress.updateDispatchFacts] using hAv1)
          hRunMem (by simp) hRdy1 (by
            simp [ReviewBatchDispositions.store, ReviewBatchDispositions.ledger,
              ReviewReworkProgress.write, ReviewReworkProgress.makeFix, wFix]; omega) ?_
        intro _ _ _
        refine JointReviewReworkOps.OpsAdmissible.submitFix mixNode0 mixDpParams (colClean 2) rfl hElig
          (by simpa [JointReviewProgress.updateDp, JointReviewProgress.updateDispatchFacts] using hAv2)
          hRunMem (by simp) hRdy2 (by
            simp [ReviewBatchDispositions.store, ReviewBatchDispositions.ledger,
              ReviewReworkProgress.write, ReviewReworkProgress.makeFix, wFix]; omega) ?_
        intro _ _ _
        refine JointReviewReworkOps.OpsAdmissible.stop ?_
        let bClean : ReviewAdvanceRounds.Batch :=
          { mixActive0 with board := ⟨mixActive0.board.records, revClean⟩ }
        let boardFinal := ReviewBatchDispositions.applyFix wFix
          (ReviewBatchDispositions.applyFix wFix
            (ReviewBatchDispositions.applyFix wFix bClean.board (mixR0, ⟨0, 0⟩)) (mixR0, ⟨0, 1⟩))
          (mixR0, ⟨0, 2⟩)
        let bFinal : ReviewAdvanceRounds.Batch := { bClean with board := boardFinal }
        have hDispPres : ReviewReworkProgress.dispositionsPresent (ReviewBatchDispositions.ledger bFinal.board 0) mixR0 = true := by
          simp [bFinal, boardFinal, bClean, ReviewBatchDispositions.applyFix, ReviewBatchDispositions.ledger,
            ReviewBatchDispositions.store, ReviewReworkProgress.write, ReviewReworkProgress.makeFix,
            ReviewReworkProgress.dispositionsPresent, ReviewReworkProgress.settled, ReviewReworkProgress.latest, wFix]
        have hReadyTip : ∀ tip : Bool,
            JointReviewProgress.runConclusionReady (ReviewBatchDispositions.ledger bFinal.board 0) mixR0 mixSha1 tip = true := by
          intro tip
          unfold JointReviewProgress.runConclusionReady
          apply List.all_eq_true.mpr
          intro p hp
          simp only [List.mem_cons, List.not_mem_nil, or_false] at hp
          have hSpec : ∃ r, ReviewReworkProgress.latest (ReviewBatchDispositions.ledger bFinal.board 0) p = some r ∧
              r.status = .fixed ∧ r.mechanical = "" ∧ r.evidence.fixCommit = mixSha2 := by
            rcases hp with rfl | rfl | rfl <;>
              simp [bFinal, boardFinal, bClean, wFix, ReviewBatchDispositions.applyFix,
                ReviewBatchDispositions.ledger, ReviewBatchDispositions.store,
                ReviewReworkProgress.write, ReviewReworkProgress.latest, ReviewReworkProgress.makeFix]
          obtain ⟨r, hLat, hFix, hMech, hEv⟩ := hSpec
          rw [latestAction_fixed_closed _ _ r hLat hFix hMech hEv]
          rcases hp with rfl | rfl | rfl <;> cases tip <;> decide
        have hReadyTrue := hReadyTip true
        have hReadyFalse := hReadyTip false
        have hCopyDone : ReviewAdvanceRounds.completeCopy (ReviewRun.enc mixPubRun) = true := by decide
        have hCand : ReviewConclusion.candidate [mixNode0] "run-0" "PMQA" "basis" mixSha1 = true := by decide
        match rowsClean, hSh, hGl, hId, hSy with
        | [r0, r1, r2, r3], hSh', _, _, hSy' =>
          simp only [mixRows0, rowShape, List.map_cons, List.map_nil, List.cons.injEq, Prod.mk.injEq, and_true] at hSh'
          obtain ⟨⟨hI0, hGen0, hM0⟩, ⟨hI1, hGen1, hM1⟩, ⟨hI2, hGen2, hM2⟩, ⟨hI3, hGen3, hM3⟩⟩ := hSh'
          have hVer0 : r0.version = ⟨0, revClean 0, 1⟩ := by
            have hRev := hSy' r0 (by simp); cases hV : r0.version; simp_all
          have hVer1 : r1.version = ⟨1, revClean 1, 1⟩ := by
            have hRev := hSy' r1 (by simp); cases hV : r1.version; simp_all
          have hVer2 : r2.version = ⟨2, revClean 2, 1⟩ := by
            have hRev := hSy' r2 (by simp); cases hV : r2.version; simp_all
          have hVer3 : r3.version = ⟨3, revClean 3, 0⟩ := by
            have hRev := hSy' r3 (by simp); cases hV : r3.version; simp_all
          have hR0 : r0 = ⟨⟨0, revClean 0, 1⟩, .inr mixSnap⟩ := by cases r0; simp_all
          have hR1 : r1 = ⟨⟨1, revClean 1, 1⟩, .inr mixSnap⟩ := by cases r1; simp_all
          have hR2 : r2 = ⟨⟨2, revClean 2, 1⟩, .inr mixSnap⟩ := by cases r2; simp_all
          have hR3 : r3 = ⟨⟨3, revClean 3, 0⟩, .inl WorkflowRecords.authorized⟩ := by cases r3; simp_all
          subst hR0 hR1 hR2 hR3
          refine ⟨rfl, rfl, ?_, ?_, .root, ?_, rfl, by decide, rfl, by decide, ?_, ?_, rfl, ?_, rfl, ?_, ?_, ?_, ?_, rfl,
            by change ([0, 1, 2, 3] : List Nat).Pairwise (· < ·); decide⟩
          · intro role hRole
            have hRoleEq : role = .pmqa := by simpa [mkEntry, ReviewBatchClosure.Batch.required] using hRole
            subst hRoleEq
            exact ⟨mixNode0, by simp, mixR0, hRunMem,
              ⟨true, true, some mixR0, ReviewBatchDispositions.ledger bFinal.board 0, cycRun⟩, List.mem_singleton.mpr rfl,
              rfl, hCand, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
              hReadyTrue, fun _ _ => hCopyDone⟩
          · intro r hr
            simp only [List.mem_singleton] at hr; subst hr
            exact ⟨"run-0", mixSha1, rfl,
              ⟨true, true, some mixR0, ReviewBatchDispositions.ledger bFinal.board 0, cycRun⟩, List.mem_singleton.mpr rfl,
              rfl, rfl, rfl, rfl, hReadyFalse⟩
          · refine ReviewBatchSchedule.Inputs.close (by simp [mkEntry]; decide) (by simp [mkEntry]; decide)
              (by simp [mkEntry]; decide) ?_ ?_ .nil
            · refine ⟨fun _ h => by simp [mkEntry] at h; subst h; rfl,
                fun _ h => by simp [mkEntry] at h; subst h; rfl,
                fun _ h => by simp [mkEntry] at h; subst h; exact hDispPres,
                rfl, rfl, ?_, rfl⟩
              intro role hRole
              have hRoleEq : role = .pmqa := by simpa [mkEntry, ReviewBatchClosure.Batch.required] using hRole
              subst hRoleEq
              exact ⟨cycRun, rfl, by change "run-0" ≠ ""; decide, rfl, rfl, rfl, fun id _ _ => rfl⟩
            · intro id _; rfl
          · intro s hs; simp only [ReviewBatchSchedule.order, List.reverse_nil, List.nil_append,
              List.map_cons, List.map_nil, List.mem_singleton] at hs; subst hs; trivial
          · intro _
            refine ⟨rfl, by simp [ReviewedDelivery.recordedWindow], rfl, ?_, (fun _ h => by cases h), ?_⟩
            · intro id hId _
              simp only [ReviewedDelivery.recordedWindow, List.mem_cons, List.not_mem_nil, or_false] at hId
              rcases hId with rfl | rfl | rfl <;>
                simp [ReviewedDelivery.recordedWindow, ReviewBatchSchedule.order, ReviewBatchSchedule.Action.slot,
                  ReviewBatchSchedule.Slot.batch, ReviewBatchClosure.Entry.receipt, mkEntry,
                  ReviewObligation.assignedS, ReviewObligation.anyFrom, indexRange]
            · intro pr hPr hPt _
              simp only [ReviewedDelivery.recordedWindow, List.mem_cons, List.not_mem_nil, or_false] at hPr
              rcases hPr with rfl | rfl | rfl | rfl <;> simp at hPt ⊢
          · change some mixSha1 = some mixSha1; rfl
          · intro r hr
            simp only [List.mem_cons, List.not_mem_nil, or_false] at hr
            rcases hr with rfl | rfl | rfl | rfl <;> exact ⟨rfl, rfl⟩
          · intro r hr c hc
            simp only [List.mem_cons, List.not_mem_nil, or_false] at hr
            rcases hr with rfl | rfl | rfl | rfl
            · cases hc
            · cases hc
            · cases hc
            · rfl
          · intro r hr d hd
            simp only [List.mem_cons, List.not_mem_nil, or_false] at hr
            rcases hr with rfl | rfl | rfl | rfl
            · cases hd
              exact ⟨by simp [ReviewedDelivery.recordedWindow], rfl, rfl, rfl, by decide, rfl,
                ⟨rfl, rfl, rfl, ⟨0, Nat.le_refl _, by decide, by simp [ReviewedDelivery.recordedWindow,
                  ReviewBatchSchedule.order, ReviewBatchSchedule.Action.slot, ReviewBatchSchedule.Slot.batch,
                  ReviewBatchClosure.Entry.receipt, mkEntry]⟩, (fun h => by cases h),
                 (fun _ _ h => by cases h), (fun h _ => absurd rfl h), (fun _ _ h => by cases h)⟩⟩
            · cases hd
              exact ⟨by simp [ReviewedDelivery.recordedWindow], rfl, rfl, rfl, by decide, rfl,
                ⟨rfl, rfl, rfl, ⟨0, Nat.le_refl _, by decide, by simp [ReviewedDelivery.recordedWindow,
                  ReviewBatchSchedule.order, ReviewBatchSchedule.Action.slot, ReviewBatchSchedule.Slot.batch,
                  ReviewBatchClosure.Entry.receipt, mkEntry]⟩, (fun h => by cases h),
                 (fun _ _ h => by cases h), (fun h _ => absurd rfl h), (fun _ _ h => by cases h)⟩⟩
            · cases hd
              exact ⟨by simp [ReviewedDelivery.recordedWindow], rfl, rfl, rfl, by decide, rfl,
                ⟨rfl, rfl, rfl, ⟨0, Nat.le_refl _, by decide, by simp [ReviewedDelivery.recordedWindow,
                  ReviewBatchSchedule.order, ReviewBatchSchedule.Action.slot, ReviewBatchSchedule.Slot.batch,
                  ReviewBatchClosure.Entry.receipt, mkEntry]⟩, (fun h => by cases h),
                 (fun _ _ h => by cases h), (fun h _ => absurd rfl h), (fun _ _ h => by cases h)⟩⟩
            · cases hd
          · intro _ _ _ _ _ hP; simp [hPD] at hP
        | [], hSh', _, _, _ | [_], hSh', _, _, _ | [_, _], hSh', _, _, _
        | [_, _, _], hSh', _, _, _ | _ :: _ :: _ :: _ :: _ :: _, hSh', _, _, _ =>
          simp [mixRows0] at hSh'
  obtain ⟨activeClean, execsClean, rowsClean, t, hRevEq, hW0Pres, hSyncClean, hP1, hP2, hOut⟩ :=
    preexisting_cleanup_bridges_joint_rework mixDpParams mixRqParams
      mixPlan0 [] [] mixActive0 mixOrigs0 mixCopies0 [mixNode0] mixSource0 mixCycle0 mixExecs0 mixRows0 []
      (fun _ => 1) (fun _ => 1) (fun _ => true) mixProps0
      ops mkEntry "basis" mkPages mkObs header actor
      (by decide) hSync0 (by decide) hValid hAdmClean
  have hNotWave0 : ¬ isWave0Fix mixDpParams mixExecs0 mixCycle0 0 := by
    intro h; have := h.2.1; simp [mixDp0] at this
  have hRev0Eq : activeClean.board.revision 0 = 3 :=
    hRevEq ⟨⟨0, 2, 1⟩, .inr mixSnap⟩ (by simp [mixRows0]) rfl rfl hNotWave0
  have hWave2 : isWave0Fix mixDpParams mixExecs0 mixCycle0 2 :=
    ⟨rfl, rfl, by decide, by decide, by decide, by decide, rfl, Or.inl ⟨rfl, rfl, rfl⟩⟩
  have hOldAutoStale : bareMoveBlocked mixRqParams true mixDpEmpty (mixProps0 0) 1 (activeClean.board.revision 0) = false := by
    have hNe2 : mixOldProp.req.prev ≠ activeClean.board.revision 0 := by
      rw [hRev0Eq]; decide
    have hStale := (stale_or_expired_proposal_never_blocks mixRqParams (mixProps0 0) 1
      (activeClean.board.revision 0) mixOldProp (Or.inr (Or.inl hNe2))).2
    simp only [bareMoveBlocked, Bool.true_and, Bool.not_false, List.any_eq_false]
    intro x hx
    have hEq := List.mem_singleton.mp hx
    subst hEq; rw [hStale]; decide
  obtain ⟨hW2Dp, hW2Rev⟩ := hW0Pres ⟨⟨2, 2, 1⟩, .inr mixSnap⟩ (by simp [mixRows0]) rfl hWave2
  exact ⟨hBlk1, activeClean, execsClean, rowsClean, t, hRev0Eq, hOldAutoStale, hW2Dp, hW2Rev, hSyncClean, hP1, hP2, hOut⟩

def audited : List Lean.Name :=
  PreExistingDispatchCleanup.audited ++ auditedProposals ++ [
    ``preexisting_cleanup_bridges_joint_rework,
    ``witness_mixed_preexisting_roster_reaches_outcomes
  ]

end KanderFormal.Proofs.PreExistingDispatchProgress
