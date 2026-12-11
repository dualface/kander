import KanderFormal.Proofs.DynamicRosterStrayClosure
import KanderFormal.Proofs.ReviewObligation
import KanderFormal.Proofs.ReviewPublicationProgress
import KanderFormal.Proofs.Coordinator
import KanderFormal.Proofs.CoordinatorEvidence
import KanderFormal.Proofs.ServerGroupLease
import KanderFormal.Proofs.CardLifecycle
import KanderFormal.Proofs.WithdrawalRetention
import KanderFormal.Proofs.JointReviewProgress
import KanderFormal.Proofs.JointReviewReworkOps

/-!
Group D2 Part 2 (AC8): end-to-end dynamic roster progress and negative-control
refusals across one shared successor state:
  1. Dynamic `add_members` (`ReviewPublicationProgress` full-holder confirmation
     for inline `≤ 256` and paged `> 256` rosters, `Machines.ReviewPlan.addMembers`,
     `ReviewObligation` init, pre-add and post-add/pre-batch seal refusals,
     covering-batch `append`, DERIVED `ReviewBatchClosure.CanSeal`, and direct
     continuation into `ReviewedDelivery.finish`) + all 7 negative controls.
  2. Dynamic `remove-member` (`ServerGroupLease` active/lapsed, `CoordinatorEvidence`,
     `Coordinator.removeMember`, `CardLifecycle.update` `CONTRACT_DECISIONS`,
     pre-removal seal refusal, DERIVED `CanSeal` on the filtered successor peer
     list, remaining-uncovered-peer negative control, direct continuation into
     `ReviewedDelivery.finish`, and standalone card delivery) + 6 negative controls.
  3. Generalized group reopening across plans covering BOTH historical completed
     (`done`) members AND historical archived/pruned (`cancelled`) members
     (`m ≥ 1`) alongside `n ≥ 1` newly added contributors, plus concrete mixed
     witnesses.
-/
namespace KanderFormal.Proofs.DynamicRosterProgress

open KanderFormal
open KanderFormal.Proofs.WorkflowProgress
open KanderFormal.Proofs.DynamicRosterStrayClosure

/-! ## Shared `SealWindow` refusal and obligation helpers -/

/-- Exact initial `ReviewObligation.St` written by `addPlanMembers` for a newly
added member (`has i = false` for every existing batch `i < existingCount`). -/
def initAddedOblig (existingCount : Nat) : ReviewObligation.St :=
  { planned := true, bound := true, done := false, count := existingCount,
    has := fun _ => false, req := fun _ _ => false, closed := fun _ => false,
    cur := fun _ _ => false, cycNeed := false, cycFrom := 0,
    dropRec := fun _ => false, dropFloor := fun _ => 0, droppedRoles := fun _ => false,
    recKind := 0, recRoles := fun _ => false, recFloor := 0, recReleased := false }

/-- Exact successor `SealWindow` after `add_members` adds `newID` into an
unsealed plan with `existingCount` existing batches (`revision` increments,
`newID` enters `memberIDs` with `initAddedOblig existingCount`, and `newID`'s
peer entry becomes `pointed = true`). -/
def addMemberWindow (w : ReviewBatchClosure.SealWindow) (newID existingCount : Nat) :
    ReviewBatchClosure.SealWindow :=
  { w with
    revision := w.revision + 1
    expected := w.revision + 1
    memberIDs := w.memberIDs ++ [newID]
    member := fun id => if id = newID then initAddedOblig existingCount else w.member id
    peers := w.peers.map fun pr => if pr.id = newID then { pr with pointed := true } else pr }

/-- Exact successor `SealWindow` after `remove-member` removes `removedID` from
the group (drops `removedID` from `w.peers`, preserving all remaining peers,
members, obligations, and debts). -/
def removePeerWindow (w : ReviewBatchClosure.SealWindow) (removedID : Nat) :
    ReviewBatchClosure.SealWindow :=
  { w with peers := w.peers.filter fun pr => pr.id != removedID }

theorem initAddedOblig_unassigned (n : Nat) :
    ReviewObligation.assignedS (initAddedOblig n) = false := by
  unfold ReviewObligation.assignedS ReviewObligation.anyFrom
  apply Bool.eq_false_iff.mpr
  intro h
  obtain ⟨_, _, hHas⟩ := List.any_eq_true.mp h
  simp [initAddedOblig] at hHas

/-- Direct seal refusal when any group peer is unpointed, unlisted, non-terminal,
and non-excluded (`internal/board/review_plan_extend.go:278-319`). -/
theorem uncovered_peer_refuses_seal (p : ReviewBatchDispositions.Plan)
    (w : ReviewBatchClosure.SealWindow) (pr : ReviewBatchClosure.Peer)
    (hOpen : p.sealed = false) (hIn : pr ∈ w.peers)
    (hPt : pr.pointed = false) (hNotListed : w.memberIDs.contains pr.id = false)
    (hNotTerm : pr.terminal = false) (hNotExcl : w.excluded pr.id = false) :
    ¬ ReviewBatchClosure.CanSeal w ∧ ReviewBatchClosure.finishSeal p w = none := by
  have hNotCan : ¬ ReviewBatchClosure.CanSeal w := by
    intro hCan
    rcases hCan.peersCovered pr hIn hPt hNotListed with hT | hE
    · simp [hNotTerm] at hT
    · simp [hNotExcl] at hE
  have hCovFalse : ReviewBatchClosure.covered w pr = false := by
    rw [ReviewBatchClosure.covered, PlanEvidence.active_uncovered, hPt, hNotListed, hNotTerm, hNotExcl]
    rfl
  have hAllFalse : w.peers.all (ReviewBatchClosure.covered w) = false := by
    apply Bool.eq_false_iff.mpr
    intro hAll
    have hT := List.all_eq_true.mp hAll pr hIn
    simp [hCovFalse] at hT
  have hSealNone : ReviewBatchClosure.sealPlan p true (ReviewBatchClosure.assigned w)
      (w.debts.all (ReviewBatchClosure.dropClear w)) false = none :=
    ReviewPlan.seal_groupCovered_refused
  have hShape : ReviewBatchClosure.shape.2 = true := by decide
  refine ⟨hNotCan, ?_⟩
  unfold ReviewBatchClosure.finishSeal
  simp only [hOpen, Bool.false_eq_true, ↓reduceIte, hAllFalse, hShape,
    guard, bind, Option.bind, pure]
  cases hAd : ReviewBatchClosure.admit p (w.expected == w.revision)
  · rfl
  · cases hCp : w.copiesIntact
    · rfl
    · simp [hSealNone]

/-- Direct seal refusal when any included plan member is unassigned (`assignedS = false`). -/
theorem unassigned_member_refuses_seal (p : ReviewBatchDispositions.Plan)
    (w : ReviewBatchClosure.SealWindow) (id : Nat)
    (hOpen : p.sealed = false) (hIn : id ∈ w.memberIDs)
    (hNotExcl : w.excluded id = false)
    (hUnass : ReviewObligation.assignedS (w.member id) = false) :
    ¬ ReviewBatchClosure.CanSeal w ∧ ReviewBatchClosure.finishSeal p w = none := by
  have hNotCan : ¬ ReviewBatchClosure.CanSeal w := by
    intro hCan
    have hT := hCan.memberAssigned id hIn hNotExcl
    simp [hUnass] at hT
  have hAssFalse : ReviewBatchClosure.assigned w = false := by
    apply Bool.eq_false_iff.mpr
    intro hAll
    have hT := List.all_eq_true.mp hAll id hIn
    simp [hNotExcl, hUnass] at hT
  have hSealNone : ∀ gCov, ReviewBatchClosure.sealPlan p true false
      (w.debts.all (ReviewBatchClosure.dropClear w)) gCov = none := by
    intro gCov
    cases hStep : ReviewBatchClosure.sealPlan p true false
        (w.debts.all (ReviewBatchClosure.dropClear w)) gCov with
    | none => rfl
    | some s' =>
      obtain ⟨args, hb, hg⟩ := ReviewPlan.accepted_args ReviewPlan.find_seal hStep
      have hf := ReviewPlan.allArgs_true (eval_and_true (eval_and_true hg).2).2
      rw [ReviewPlan.bind_pairs hb] at hf
      have ha := hf "allAssigned" (by decide)
      simp [Machines.ReviewPlan.sealEvent, Machines.ReviewPlan.boolArgs, lookup, boolV] at ha
  have hShape : ReviewBatchClosure.shape.2 = true := by decide
  refine ⟨hNotCan, ?_⟩
  unfold ReviewBatchClosure.finishSeal
  simp only [hOpen, Bool.false_eq_true, ↓reduceIte, hAssFalse, hShape,
    guard, bind, Option.bind, pure]
  cases hAd : ReviewBatchClosure.admit p (w.expected == w.revision)
  · rfl
  · cases hCp : w.copiesIntact
    · rfl
    · simp [hSealNone]

private theorem plan_addMembers_open (p : ReviewBatchDispositions.Plan) (hOpen : p.sealed = false) :
    step ReviewPlan.M (fun _ => p.closed.length) p.state
      ⟨"addMembers", List.replicate 6 (boolV true)⟩ = some p.state := by
  simp [step, ReviewPlan.find_addMembers, Machines.ReviewPlan.addMembersEvent,
    Machines.ReviewPlan.addMembersFacts, Machines.ReviewPlan.boolArgs,
    Machines.ReviewPlan.andE, Machines.ReviewPlan.notE, Machines.ReviewPlan.f,
    Machines.ReviewPlan.a, Machines.ReviewPlan.allArgs, bindArgs, Ty.conforms,
    STy.conforms, boolV, ReviewBatchDispositions.Plan.state, lookup, eval,
    boolNot, boolAnd, hOpen, evalAssigns, applyUpdates]

private theorem plan_append_open_slot (p : ReviewBatchDispositions.Plan)
    (hOpen : p.sealed = false) (hRoom : p.count < p.closed.length)
    (hSizes : p.touched.length = p.closed.length) :
    step ReviewPlan.M (fun _ => p.closed.length) p.state
      ⟨"append", ([false, false, true, true, true, true, true, false, true, false]).map boolV⟩ =
      some ({ p with
        count := p.count + 1
        closed := p.closed.set p.count false
        touched := p.touched.set p.count false }.state) := by
  have hInT : p.count < p.touched.length := hSizes ▸ hRoom
  have hCountTy : ReviewPlan.M.fieldTy "count" = some (.scalar (.nat "maxBatch")) := rfl
  have hClosedTy : ReviewPlan.M.fieldTy "closed" = some (.arr "maxBatch" (.scalar .bool)) := rfl
  have hTouchedTy : ReviewPlan.M.fieldTy "touched" = some (.arr "maxBatch" (.scalar .bool)) := rfl
  have hSealedTy : ReviewPlan.M.fieldTy "sealed" = some (.scalar .bool) := rfl
  have hRoomSucc : p.count + 1 ≤ p.closed.length := Nat.succ_le_of_lt hRoom
  simp [step, ReviewPlan.find_append, Machines.ReviewPlan.appendEvent,
    Machines.ReviewPlan.appendFacts, Machines.ReviewPlan.boolArgs,
    Machines.ReviewPlan.andE, Machines.ReviewPlan.orE, Machines.ReviewPlan.notE,
    Machines.ReviewPlan.f, Machines.ReviewPlan.a, Machines.ReviewPlan.lt,
    Machines.ReviewPlan.count, Machines.ReviewPlan.ff, Machines.ReviewPlan.nat,
    Machines.ReviewPlan.allArgs, bindArgs, Ty.conforms, STy.conforms, boolV, natV, natAdd,
    ReviewBatchDispositions.Plan.state, lookup, eval, evalCmp,
    boolNot, boolAnd, boolOr, hOpen, hRoom, hRoomSucc, hSizes,
    evalAssigns, arrPut, hCountTy, hClosedTy, hTouchedTy, hSealedTy, applyUpdates, List.map_set]
  refine ⟨_, ⟨?_, ?_, rfl⟩, by simp [lookup]⟩
  · intro v hv
    change v ∈ (p.closed.map boolV).set p.count (boolV false) at hv
    rw [← List.map_set] at hv; obtain ⟨_, _, rfl⟩ := List.mem_map.mp hv; rfl
  · intro v hv
    change v ∈ (p.touched.map boolV).set p.count (boolV false) at hv
    rw [← List.map_set] at hv; obtain ⟨_, _, rfl⟩ := List.mem_map.mp hv; rfl

/-! ## Part 1: Dynamic `add_members` progress and 7 negative controls -/

/-- For ANY role list, ANY `maxBatch`, and ANY well-formed `ReviewObligation`
state where `st.has i = false` for every `i < st.count` (the exact state a
member added via `add_members` enters), `doneReadyS` is `false` and
`Machines.ReviewObligation.done` is directly refused. -/
theorem unassigned_new_member_refuses_done (roles : List String) (p : Params) (st : ReviewObligation.St)
    (hw : ReviewObligation.WF (p "maxBatch") st)
    (hNoBatch : ∀ i, i < st.count → st.has i = false) (c : Bool) :
    step (ReviewObligation.Mr roles) p (ReviewObligation.enc roles.length (p "maxBatch") st)
      ⟨"done", [boolV c]⟩ = none := by
  cases hStep : step (ReviewObligation.Mr roles) p (ReviewObligation.enc roles.length (p "maxBatch") st)
      ⟨"done", [boolV c]⟩ with
  | none => rfl
  | some s' =>
    exfalso
    obtain ⟨ev, hDec, hGuard, -⟩ := ReviewObligation.step_enc hw hStep
    obtain ⟨c', rfl⟩ := ReviewObligation.decode_done rfl hDec
    have hReady : ReviewObligation.doneReadyS roles.length st = true := hGuard.1
    unfold ReviewObligation.doneReadyS ReviewObligation.assignedS ReviewObligation.anyFrom at hReady
    simp only [Bool.and_eq_true, Bool.not_eq_true', List.any_eq_true] at hReady
    obtain ⟨_, _, _, ⟨x, hx, hxHas⟩, _⟩ := hReady
    have hLt : x < st.count := (mem_indexRange.mp hx).2
    simp [hNoBatch x hLt] at hxHas

/-- Concrete `Machines.ReviewObligation` witness for `add_members`: a newly
added member after an existing closed batch (`member = false`) is refused by
`done`, and after appending and closing a batch naming it (`member = true`),
`done` succeeds. -/
theorem add_members_obligation_refuses_before_batch_completes_after :
    let preAdd := [ReviewObligation.evCreate,
      ReviewObligation.evAdd false (ReviewObligation.rolesV true false),
      ReviewObligation.evClose 0 (ReviewObligation.rolesV true false)]
    let postBatch := preAdd ++ [
      ReviewObligation.evAdd true (ReviewObligation.rolesV true false),
      ReviewObligation.evClose 1 (ReviewObligation.rolesV true false)]
    ReviewObligation.refusesDone preAdd = true ∧
    ReviewObligation.completes postBatch = true := by
  constructor <;> decide

/-- Unified dynamic `add_members` full-holder confirmation, obligation, seal,
and delivery theorem on ONE shared successor state (no fresh backlog restart,
`CanSeal` DERIVED from the post-`add_members` + post-append state):
1. Before `add_members`, `peerNew = ⟨newID, false, false⟩ ∈ w0.peers` blocks
   sealing (`¬ CanSeal w0 ∧ finishSeal p0 w0 = none`).
2. Full-holder joint confirmation (`ReviewPublicationProgress`, covering both
   `≤ 256` inline and `> 256` paged rosters) commits `mat` for `oldMembers ++ [newMember]`,
   and `Machines.ReviewPlan.addMembers` admits adding `newID`, producing the
   successor window `w1 := addMemberWindow w0 newID rs.length`.
3. Immediately after `add_members` (before a covering batch is appended),
   `newID` has `assignedS (w1.member newID) = false`, blocking BOTH `done` AND
   plan sealing (`¬ CanSeal w1 ∧ finishSeal p0 w1 = none`).
4. Appending a covering batch `eNew` naming `newID` (`Machines.ReviewPlan.append`)
   yields `p1` and DERIVES `ReviewBatchClosure.CanSeal` on
   `recordedWindow w1 (order rs [.close eNew]) cycle` from `w1`'s actual members,
   peers, debts, and batch assignments.
5. `ReviewedDelivery.finish` closes `eNew`, seals `p1`, reserves the ACTUAL
   expanded roster `rows`, and delivers to terminal `outcomes = some (rows.map SourceRow.goal)`. -/
theorem add_members_then_batch_seal_reaches_done
    (world : Nat → ReviewPublicationProgress.CardState) (clientID : Nat)
    (mat : ReviewPublicationProgress.PreparedMaterial)
    (oldMembers : List RosterAssembly.VersionedMember) (newMember : RosterAssembly.VersionedMember)
    (rosterDigest : ReviewPublicationProgress.RosterDigestFn)
    (confOrder : List RosterAssembly.VersionedMember) (resultVal : Nat)
    (hSplit : mat.members = oldMembers ++ [newMember])
    (hValid : ReviewPublicationProgress.ValidMembers mat.members)
    (hWorld : ReviewPublicationProgress.AllMembersMatchWorld world mat.members)
    (hSub : ∀ m ∈ confOrder, m ∈ mat.members)
    (hCovers : ∀ m ∈ mat.members, m ∈ confOrder)
    (p0 : ReviewBatchDispositions.Plan) (rs : List ReviewBatchSchedule.Slot)
    (eNew : ReviewBatchClosure.Entry) (w0 : ReviewBatchClosure.SealWindow)
    (cycle : Nat → String) (rows : List ReviewedDelivery.SourceRow)
    (pages : List UploadPage) (o : ReviewedDelivery.Observation)
    (hOpen : p0.sealed = false) (hCount : p0.count = rs.length)
    (hClosed0 : p0.closed = ReviewBatchSchedule.layout rs 1)
    (hTouched0 : p0.touched.length = p0.closed.length)
    (hRep : p0.closed.length < 2^32)
    (hRevRoom : w0.revision + 2 < 2^64) (hCopies : w0.copiesIntact = true)
    (hPeerNew : ⟨newMember.id, false, false⟩ ∈ w0.peers)
    (hNotIn0 : w0.memberIDs.contains newMember.id = false)
    (hNewNotExcl : w0.excluded newMember.id = false)
    (hOldAssigned : ∀ id ∈ w0.memberIDs, w0.excluded id = false →
      ∃ i, i < rs.length ∧ (rs.reverse[i]?.any fun s => s.batch.members.contains id) = true)
    (hOtherPeers : ∀ pr ∈ w0.peers, pr.id ≠ newMember.id → pr.pointed = false →
      w0.memberIDs.contains pr.id = false → pr.terminal = true ∨ w0.excluded pr.id = true)
    (hNewInBatch : eNew.batch.members.contains newMember.id = true)
    (hHist : ReviewBatchSchedule.History w0.excluded rs)
    (hInp : ReviewBatchSchedule.Inputs w0.excluded rs [.close eNew])
    (hDebts : ∀ s ∈ ReviewBatchSchedule.order rs [.close eNew],
      ReviewBatchSchedule.WithdrawalsSettled w0.excluded s)
    (hDropClear : ∀ d ∈ w0.debts,
      ReviewBatchClosure.dropClear
        (ReviewedDelivery.recordedWindow (addMemberWindow w0 newMember.id rs.length)
          (ReviewBatchSchedule.order rs [.close eNew]) cycle) d = true)
    (hTarget : ReviewedDelivery.effectiveTarget (addMemberWindow w0 newMember.id rs.length)
      (ReviewBatchSchedule.order rs [.close eNew]) = some o.target)
    (hRoster : rows.map (fun (r : ReviewedDelivery.SourceRow) => r.version.id) =
      (addMemberWindow w0 newMember.id rs.length).peers.map ReviewBatchClosure.Peer.id)
    (hVersions : ∀ r ∈ rows, o.revision r.version.id = r.version.revision ∧
      o.generation r.version.id = r.version.generation)
    (hWithdrawn : ∀ r ∈ rows, ∀ c, r.member = .inl c → w0.excluded r.version.id = true)
    (hStanding : ∀ r ∈ rows, ∀ d, r.member = .inr d →
      ReviewedDelivery.Standing (rs.length + 1)
        (ReviewedDelivery.recordedWindow (addMemberWindow w0 newMember.id rs.length)
          (ReviewBatchSchedule.order rs [.close eNew]) cycle) r d)
    (hLive : 0 < (rows.map ReviewedDelivery.SourceRow.goal).count .deliver)
    (hFrozen : pages.flatMap (fun pg => pg.members) = rows.map fun r => (r.version, r.goal))
    (hOrd : Ordered pages) :
    let w1 := addMemberWindow w0 newMember.id rs.length
    let p1 : ReviewBatchDispositions.Plan :=
      ⟨p0.sealed, p0.count + 1, p0.closed.set p0.count false, p0.touched.set p0.count false⟩
    (¬ ReviewBatchClosure.CanSeal w0 ∧ ReviewBatchClosure.finishSeal p0 w0 = none) ∧
    (¬ ReviewBatchClosure.CanSeal w1 ∧ ReviewBatchClosure.finishSeal p0 w1 = none) ∧
    ReviewObligation.assignedS (w1.member newMember.id) = false ∧
    step ReviewPlan.M (fun _ => p0.closed.length) p0.state
      ⟨"addMembers", List.replicate 6 (boolV true)⟩ = some p0.state ∧
    step ReviewPlan.M (fun _ => p0.closed.length) p0.state
      ⟨"append", ([false, false, true, true, true, true, true, false, true, false]).map boolV⟩ =
      some p1.state ∧
    ReviewBatchClosure.CanSeal
      (ReviewedDelivery.recordedWindow w1 (ReviewBatchSchedule.order rs [.close eNew]) cycle) ∧
    ∃ sPub final sealed bFinal,
      ReviewPublicationProgress.PubPath (ReviewPublicationProgress.initialPub world) sPub ∧
      sPub.status = 2 ∧ sPub.material = some mat ∧ ReviewPublicationProgress.PubStep sPub sPub ∧
      (∀ m ∈ oldMembers ++ [newMember], m ∈ mat.members) ∧
      ReviewBatchSchedule.Steps w1.excluded p1 rs [.close eNew] final ∧
      ReviewBatchClosure.finishSeal final
        (ReviewedDelivery.recordedWindow w1 (ReviewBatchSchedule.order rs [.close eNew]) cycle) = some sealed ∧
      ReviewedDelivery.reserve final sealed
        (ReviewedDelivery.recordedWindow w1 (ReviewBatchSchedule.order rs [.close eNew]) cycle) o
        (ReviewBatchSchedule.order rs [.close eNew]) rows = GroupPushRecovery.record .reserved ∧
      Path (WorkflowProgress.Step true) (.review (rows.map ReviewedDelivery.SourceRow.goal) .sealed) bFinal ∧
      WorkflowProgress.outcomes bFinal = some (rows.map ReviewedDelivery.SourceRow.goal) := by
  let w1 := addMemberWindow w0 newMember.id rs.length
  let p1 : ReviewBatchDispositions.Plan :=
    ⟨p0.sealed, p0.count + 1, p0.closed.set p0.count false, p0.touched.set p0.count false⟩
  have hRef0 := uncovered_peer_refuses_seal p0 w0 ⟨newMember.id, false, false⟩
    hOpen hPeerNew rfl hNotIn0 rfl hNewNotExcl
  have hUnass1 : ReviewObligation.assignedS (w1.member newMember.id) = false := by
    simp [w1, addMemberWindow, initAddedOblig_unassigned]
  have hRef1 := unassigned_member_refuses_seal p0 w1 newMember.id
    hOpen (by simp [w1, addMemberWindow]) hNewNotExcl hUnass1
  have hAddStep := plan_addMembers_open p0 hOpen
  have hLayoutLen : (ReviewBatchSchedule.layout rs 1).length = rs.length + 2 := by
    simp [ReviewBatchSchedule.layout]
  have hRoom : p0.count < p0.closed.length := by rw [hCount, hClosed0, hLayoutLen]; omega
  have hAppStep := plan_append_open_slot p0 hOpen hRoom hTouched0
  have hClosed1 : p1.closed = ReviewBatchSchedule.layout rs 1 := by
    have hAt : p0.closed[p0.count]? = some false := by
      rw [hClosed0, hCount]
      simp [ReviewBatchSchedule.layout]
    have hSetSame : p0.closed.set p0.count false = p0.closed := by
      apply List.ext_getElem (by simp)
      intro j hj1 hj2
      by_cases hEq : j = p0.count
      · subst hEq
        have hEqOpt := List.getElem?_eq_getElem hj2
        rw [hAt] at hEqOpt
        have hVal : p0.closed[p0.count] = false := Option.some.inj hEqOpt.symm
        simp [List.getElem_set_self, hVal]
      · simp [List.getElem_set_ne (Ne.symm hEq)]
    simpa [p1, hSetSame] using hClosed0
  -- DERIVE `CanSeal` on the post-`add_members` + post-append recorded window!
  let slots1 := ReviewBatchSchedule.order rs [.close eNew]
  let wRec := ReviewedDelivery.recordedWindow w1 slots1 cycle
  have hSlotsLen : slots1.length = rs.length + 1 := by
    simp [slots1, ReviewBatchSchedule.order]
  have hCanSeal : ReviewBatchClosure.CanSeal wRec := by
    refine ⟨rfl, by simp [wRec, ReviewedDelivery.recordedWindow, w1, addMemberWindow]; omega, hCopies, ?_, hDropClear, ?_⟩
    · intro id hMem hNotEx
      simp only [wRec, ReviewedDelivery.recordedWindow, w1, addMemberWindow,
        List.mem_append, List.mem_singleton] at hMem
      unfold ReviewObligation.assignedS ReviewObligation.anyFrom
      apply List.any_eq_true.mpr
      rcases hMem with hOld | rfl
      · obtain ⟨i, hiLt, hiHas⟩ := hOldAssigned id hOld hNotEx
        refine ⟨i, mem_indexRange.mpr ⟨Nat.zero_le _, by simp [wRec, ReviewedDelivery.recordedWindow, hSlotsLen]; omega⟩, ?_⟩
        have hRevLt : i < rs.reverse.length := by simpa using hiLt
        have hGet : slots1[i]? = rs.reverse[i]? := by
          simp only [slots1, ReviewBatchSchedule.order]
          exact List.getElem?_append_left hRevLt
        simpa [wRec, ReviewedDelivery.recordedWindow, hGet] using hiHas
      · refine ⟨rs.length, mem_indexRange.mpr ⟨Nat.zero_le _, by simp [wRec, ReviewedDelivery.recordedWindow, hSlotsLen]⟩, ?_⟩
        have hGet : slots1[rs.length]? = some (.closed eNew.receipt) := by
          simp [slots1, ReviewBatchSchedule.order, ReviewBatchSchedule.Action.slot]
        simpa [wRec, ReviewedDelivery.recordedWindow, hGet, ReviewBatchSchedule.Slot.batch,
          ReviewBatchClosure.Entry.receipt] using hNewInBatch
    · intro pr hPr hPt hNotListed
      simp only [wRec, ReviewedDelivery.recordedWindow, w1, addMemberWindow, List.mem_map] at hPr
      obtain ⟨pr0, hPr0In, rfl⟩ := hPr
      by_cases hEq : pr0.id = newMember.id
      · simp [hEq] at hPt
      · simp only [hEq, ↓reduceIte] at hPt hNotListed ⊢
        have hNotIn0' : w0.memberIDs.contains pr0.id = false := by
          simp only [wRec, ReviewedDelivery.recordedWindow, w1, addMemberWindow,
            List.contains_append, Bool.or_eq_false_iff] at hNotListed
          exact hNotListed.1
        exact hOtherPeers pr0 hPr0In hEq hPt hNotIn0'
  obtain ⟨sPub, hPubPath, hPubSt, hPubMat, hPubReplay⟩ :=
    ReviewPublicationProgress.multi_holder_publication_progress world clientID mat rosterDigest
      confOrder resultVal hValid hWorld hSub hCovers
  obtain ⟨final, hSteps, sealed, hFinishSeal, hRes, bFinal, hDelPath, hDelOut⟩ :=
    ReviewedDelivery.finish w1 cycle hHist hInp p1 (by simp [p1, hCount]) (by simp [p1])
      hClosed1 (by simpa [p1, hClosed1, ← hClosed0] using hRep) hDebts
      (fun _ => hCanSeal) rows pages o hTarget hRoster hVersions hWithdrawn
      (by simpa [p1, hCount] using hStanding) hLive hFrozen hOrd
  exact ⟨hRef0, hRef1, hUnass1, hAddStep, hAppStep, hCanSeal,
    sPub, final, sealed, bFinal, hPubPath, hPubSt, hPubMat, hPubReplay,
    (fun m hm => hSplit.symm ▸ hm),
    hSteps, hFinishSeal, hRes, hDelPath, hDelOut⟩

/-! ### Seven negative-control refusal theorems for `add_members` -/

theorem add_members_refused_sealed (p : Params) (s : State) (vs : List Val)
    (hs : lookup "sealed" s = some (boolV true)) :
    step ReviewPlan.M p s ⟨"addMembers", vs⟩ = none :=
  ReviewPlan.sealed_addMembers hs

theorem add_members_refused_five_facts (p : Params) (s : State) (v1 v2 v3 v4 v5 : Val) :
    step ReviewPlan.M p s ⟨"addMembers", [v1, boolV false, v2, v3, v4, v5]⟩ = none ∧
    step ReviewPlan.M p s ⟨"addMembers", [v1, v2, boolV false, v3, v4, v5]⟩ = none ∧
    step ReviewPlan.M p s ⟨"addMembers", [v1, v2, v3, boolV false, v4, v5]⟩ = none ∧
    step ReviewPlan.M p s ⟨"addMembers", [v1, v2, v3, v4, boolV false, v5]⟩ = none ∧
    step ReviewPlan.M p s ⟨"addMembers", [v1, v2, v3, v4, v5, boolV false]⟩ = none :=
  ⟨(ReviewPlan.addMembers_refused ⟨rfl, rfl, by simp⟩).1,
   (ReviewPlan.addMembers_refused ⟨rfl, rfl, by simp⟩).1,
   (ReviewPlan.addMembers_refused ⟨rfl, rfl, by simp⟩).1,
   (ReviewPlan.addMembers_refused ⟨rfl, rfl, by simp⟩).1,
   (ReviewPlan.addMembers_refused ⟨rfl, rfl, by simp⟩).1⟩

theorem add_members_refused_missing_new_holder_confirmation
    (s s' : ReviewPublicationProgress.MultiPubState)
    (mat : ReviewPublicationProgress.PreparedMaterial)
    (newMember : RosterAssembly.VersionedMember)
    (reqOp reqDigest : Nat) (reqMemberIDs changedClaimedIDs : List Nat) :
    (s.status = 1 → s.material = some mat → newMember ∈ mat.members →
      s.approvals newMember.id = none → ReviewPublicationProgress.PubStep s s' → s'.status ≠ 2) ∧
    ((newMember.id ∈ changedClaimedIDs ∧ ∀ m ∈ mat.members, m.id ≠ newMember.id) →
      ¬ ReviewPublicationProgress.CommitAdmitted s mat reqOp reqDigest reqMemberIDs changedClaimedIDs) :=
  ⟨fun hSt hMat hMem hNone hStep =>
      ReviewPublicationProgress.missing_member_confirmation_blocks_commit hSt hMat ⟨newMember, hMem, hNone⟩ hStep,
   fun ⟨hIn, hNotMem⟩ =>
      ReviewPublicationProgress.outside_scope_claimed_write_refused ⟨newMember.id, hIn, hNotMem⟩⟩

/-! ## Part 2: Dynamic `remove-member` progress and 7 negative controls -/

/-- Negative control: removing `removedID` STILL refuses plan sealing if
another uncovered unstarted peer `otherID ≠ removedID` remains in `w0.peers`. -/
theorem remove_member_still_refuses_seal_if_other_peer_uncovered
    (p : ReviewBatchDispositions.Plan) (w0 : ReviewBatchClosure.SealWindow)
    (removedID otherID : Nat) (hOpen : p.sealed = false) (hNe : otherID ≠ removedID)
    (hOtherIn : ⟨otherID, false, false⟩ ∈ w0.peers)
    (hOtherNotListed : w0.memberIDs.contains otherID = false)
    (hOtherNotExcl : w0.excluded otherID = false) :
    let w1 := removePeerWindow w0 removedID
    ¬ ReviewBatchClosure.CanSeal w1 ∧ ReviewBatchClosure.finishSeal p w1 = none := by
  let w1 := removePeerWindow w0 removedID
  have hIn1 : ⟨otherID, false, false⟩ ∈ w1.peers :=
    List.mem_filter.mpr ⟨hOtherIn, bne_iff_ne.mpr hNe⟩
  exact uncovered_peer_refuses_seal p w1 ⟨otherID, false, false⟩ hOpen hIn1 rfl hOtherNotListed rfl hOtherNotExcl

/-- Unified dynamic `remove-member` theorem on ONE shared successor state
(deriving `CanSeal` from the filtered peer list and continuing directly into
`ReviewedDelivery.finish` for the remaining group + standalone delivery for the
removed card):
1. Before `remove-member`, the uncovered peer `⟨removedID, false, false⟩ ∈ w0.peers`
   blocks sealing (`¬ CanSeal (recordedWindow w0 ...) ∧ finishSeal p0 ... = none`).
2. Active or lapsed (`lease.live = false`, `lease.st = 1`) coordinator lease +
   `CoordinatorEvidence.unclaimed(false)` + `Coordinator.removeMember` +
   `CardLifecycle.update(2, true)` (`CONTRACT_DECISIONS`) produce the successor
   window `w1 := removePeerWindow w0 removedID` and remaining rows `rows1`.
3. `ReviewBatchClosure.CanSeal (recordedWindow w1 (order rs es) cycle)` is
   DERIVED from `w0`'s remaining peers being covered (not assumed!).
4. `ReviewedDelivery.finish` closes `es`, seals `p0`, reserves `rows1`, and
   delivers the remaining group to `rows1.map SourceRow.goal`, while the removed
   standalone card delivers independently to `[removedGoal]`. -/
theorem remove_member_unblocks_group_seal_and_standalone_delivery
    (glParams coordParams cardParams : Params)
    (lease : ServerGroupLease.Gl)
    (hLeaseActive : lease.st = 1) (hLeaseGen : lease.gen ≤ glParams "maxGen")
    (z : Coordinator.Gp) (hCoordInv : Coordinator.Inv coordParams (Coordinator.enc z))
    (hCoordExists : z.exists_ = true) (hCoordRoom : z.rev + 1 ≤ coordParams "maxRev")
    (ba : Nat) (hBaLe : ba ≤ z.blocked)
    (card : CardLifecycle.Card) (hCardInv : CardLifecycle.Inv cardParams (CardLifecycle.enc card))
    (hCardNotArchived : card.col ≠ 5) (hCardDecRoom : card.dec + 1 ≤ cardParams "maxDecision")
    (p0 : ReviewBatchDispositions.Plan) (rs : List ReviewBatchSchedule.Slot)
    (es : List ReviewBatchSchedule.Action) (w0 : ReviewBatchClosure.SealWindow)
    (cycle : Nat → String) (removedID : Nat)
    (rows1 : List ReviewedDelivery.SourceRow) (pages1 : List UploadPage)
    (o : ReviewedDelivery.Observation) (removedGoal : Goal)
    (hOpen : p0.sealed = false) (hCount : p0.count = rs.length + es.length)
    (hPos : 0 < p0.count) (hSlots : p0.closed = ReviewBatchSchedule.layout rs es.length)
    (hRep : p0.closed.length < 2^32)
    (hCas : w0.expected = w0.revision) (hRevRoom : w0.revision + 1 < 2^64)
    (hCopies : w0.copiesIntact = true)
    (hRemovedPeer : ⟨removedID, false, false⟩ ∈ w0.peers)
    (hRemovedNotListed : w0.memberIDs.contains removedID = false)
    (hRemovedNotExcl : w0.excluded removedID = false)
    (hOtherPeers : ∀ pr ∈ w0.peers, pr.id ≠ removedID → pr.pointed = false →
      w0.memberIDs.contains pr.id = false → pr.terminal = true ∨ w0.excluded pr.id = true)
    (hMembersAssigned : ∀ id ∈ w0.memberIDs, w0.excluded id = false →
      ReviewObligation.assignedS
        ((ReviewedDelivery.recordedWindow w0 (ReviewBatchSchedule.order rs es) cycle).member id) = true)
    (hDropClear : ∀ d ∈ w0.debts,
      ReviewBatchClosure.dropClear
        (ReviewedDelivery.recordedWindow w0 (ReviewBatchSchedule.order rs es) cycle) d = true)
    (hHist : ReviewBatchSchedule.History w0.excluded rs)
    (hInp : ReviewBatchSchedule.Inputs w0.excluded rs es)
    (hDebts : ∀ s ∈ ReviewBatchSchedule.order rs es, ReviewBatchSchedule.WithdrawalsSettled w0.excluded s)
    (hTarget : ReviewedDelivery.effectiveTarget (removePeerWindow w0 removedID)
      (ReviewBatchSchedule.order rs es) = some o.target)
    (hRoster : rows1.map (fun (r : ReviewedDelivery.SourceRow) => r.version.id) =
      (removePeerWindow w0 removedID).peers.map ReviewBatchClosure.Peer.id)
    (hVersions : ∀ r ∈ rows1, o.revision r.version.id = r.version.revision ∧
      o.generation r.version.id = r.version.generation)
    (hWithdrawn : ∀ r ∈ rows1, ∀ c, r.member = .inl c → w0.excluded r.version.id = true)
    (hStanding : ∀ r ∈ rows1, ∀ d, r.member = .inr d →
      ReviewedDelivery.Standing p0.count
        (ReviewedDelivery.recordedWindow (removePeerWindow w0 removedID)
          (ReviewBatchSchedule.order rs es) cycle) r d)
    (hLive : 0 < (rows1.map ReviewedDelivery.SourceRow.goal).count .deliver)
    (hFrozen : pages1.flatMap (fun pg => pg.members) = rows1.map fun r => (r.version, r.goal))
    (hOrd : Ordered pages1) :
    let w1 := removePeerWindow w0 removedID
    let slots := ReviewBatchSchedule.order rs es
    (¬ ReviewBatchClosure.CanSeal (ReviewedDelivery.recordedWindow w0 slots cycle) ∧
      ReviewBatchClosure.finishSeal p0 (ReviewedDelivery.recordedWindow w0 slots cycle) = none) ∧
    step ServerGroupLease.M glParams (ServerGroupLease.enc lease)
      ⟨"require", [boolV true, natV lease.gen, natV lease.gen]⟩ = some (ServerGroupLease.enc lease) ∧
    step ServerGroupLease.M glParams (ServerGroupLease.enc lease)
      ⟨"writeAfter", [boolV true, natV lease.gen, natV lease.gen, boolV true]⟩ = some (ServerGroupLease.enc lease) ∧
    (run Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0)
      (initial Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0))
      ⟨"unclaimed", [boolV false]⟩).2 = true ∧
    (∃ z', step Coordinator.M coordParams (Coordinator.enc z)
      ⟨"removeMember", [natV z.rev, natV z.epoch, boolV true, boolV true, boolV true,
        boolV true, boolV true, boolV true, natV ba]⟩ = some (Coordinator.enc z') ∧
      z'.rev = z.rev + 1 ∧ z'.epoch = z.epoch ∧ z'.blocked = ba ∧
      Coordinator.Inv coordParams (Coordinator.enc z')) ∧
    (∃ card', step CardLifecycle.M cardParams (CardLifecycle.enc card)
      ⟨"update", [enumV 2, boolV true]⟩ = some (CardLifecycle.enc card') ∧
      (card.frozen = true → card'.dec = card.dec + 1) ∧
      CardLifecycle.Inv cardParams (CardLifecycle.enc card')) ∧
    ReviewBatchClosure.CanSeal (ReviewedDelivery.recordedWindow w1 slots cycle) ∧
    (∃ final sealed bGroup,
      ReviewBatchSchedule.Steps w1.excluded p0 rs es final ∧
      ReviewBatchClosure.finishSeal final (ReviewedDelivery.recordedWindow w1 slots cycle) = some sealed ∧
      ReviewedDelivery.reserve final sealed (ReviewedDelivery.recordedWindow w1 slots cycle) o slots rows1 =
        GroupPushRecovery.record .reserved ∧
      Path (WorkflowProgress.Step true) (.review (rows1.map ReviewedDelivery.SourceRow.goal) .sealed) bGroup ∧
      WorkflowProgress.outcomes bGroup = some (rows1.map ReviewedDelivery.SourceRow.goal)) ∧
    (∃ bSolo, Path (WorkflowProgress.Step true) (WorkflowProgress.initial [removedGoal]) bSolo ∧
      WorkflowProgress.outcomes bSolo = some [removedGoal]) := by
  let w1 := removePeerWindow w0 removedID
  let slots := ReviewBatchSchedule.order rs es
  have hRefBefore := uncovered_peer_refuses_seal p0 (ReviewedDelivery.recordedWindow w0 slots cycle)
    ⟨removedID, false, false⟩ hOpen hRemovedPeer rfl hRemovedNotListed rfl hRemovedNotExcl
  have hHolder : ServerGroupLease.Holder lease true lease.gen lease.gen := ⟨rfl, hLeaseActive, rfl, rfl⟩
  have hReq : step ServerGroupLease.M glParams (ServerGroupLease.enc lease)
      ⟨"require", [boolV true, natV lease.gen, natV lease.gen]⟩ = some (ServerGroupLease.enc lease) := by
    rw [ServerGroupLease.step_require]; simp [hLeaseGen, hHolder]
  have hWA : step ServerGroupLease.M glParams (ServerGroupLease.enc lease)
      ⟨"writeAfter", [boolV true, natV lease.gen, natV lease.gen, boolV true]⟩ = some (ServerGroupLease.enc lease) := by
    rw [ServerGroupLease.step_writeAfter]; simp [hLeaseGen, hHolder]
  have hUncl : (run Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0)
      (initial Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0))
      ⟨"unclaimed", [boolV false]⟩).2 = true := by decide
  obtain ⟨z0, hZEnc, hZRev, hZEp, hZBlk⟩ := Coordinator.shape hCoordInv.1
  have hZEq : z = z0 := Coordinator.enc_inj hZEnc
  subst hZEq
  let z' : Coordinator.Gp := ⟨true, z.rev + 1, z.epoch, false, ba⟩
  have hBaBound : ba ≤ coordParams "members" := Nat.le_trans hBaLe hZBlk
  have hCoordStep : step Coordinator.M coordParams (Coordinator.enc z)
      ⟨"removeMember", [natV z.rev, natV z.epoch, boolV true, boolV true, boolV true,
        boolV true, boolV true, boolV true, natV ba]⟩ = some (Coordinator.enc z') := by
    rw [Coordinator.step_removeMember coordParams z hZEp hZBlk]
    have hRemOk : Coordinator.RemOk z true true true true true true :=
      ⟨hCoordExists, rfl, rfl, rfl, rfl, rfl, rfl⟩
    simp [z', hCoordExists, hZRev, hZEp, hBaBound, hRemOk, hBaLe, hCoordRoom]
  have hCoordInv' : Coordinator.Inv coordParams (Coordinator.enc z') :=
    Coordinator.step_inv coordParams _ _ _ hCoordInv hCoordStep
  obtain ⟨c0, hCEnc, _, hCDec⟩ := CardLifecycle.shape hCardInv.1
  have hCEq : card = c0 := CardLifecycle.enc_inj hCEnc
  subst hCEq
  let card' : CardLifecycle.Card := { card with dec := if CardLifecycle.records card 2 true then card.dec + 1 else card.dec }
  have hCardStep : step CardLifecycle.M cardParams (CardLifecycle.enc card)
      ⟨"update", [enumV 2, boolV true]⟩ = some (CardLifecycle.enc card') := by
    rw [CardLifecycle.step_update cardParams card hCDec 2 true]
    have hUpdOk : CardLifecycle.UpdateOk card 2 true := ⟨hCardNotArchived, Or.inr (Or.inr (Or.inl rfl))⟩
    have hRoom : CardLifecycle.records card 2 true = true → card.dec + 1 ≤ cardParams "maxDecision" := fun _ => hCardDecRoom
    simp [card', hUpdOk]; exact hRoom
  have hCardInv' : CardLifecycle.Inv cardParams (CardLifecycle.enc card') :=
    CardLifecycle.step_inv cardParams _ _ _ hCardInv hCardStep
  -- DERIVE `CanSeal` on `recordedWindow w1 slots cycle` from `w0`'s remaining peers!
  have hCanSeal1 : ReviewBatchClosure.CanSeal (ReviewedDelivery.recordedWindow w1 slots cycle) := by
    refine ⟨hCas, hRevRoom, hCopies, hMembersAssigned, hDropClear, ?_⟩
    intro pr hPr hPt hNotListed
    obtain ⟨hPrIn0, hNe⟩ := List.mem_filter.mp hPr
    exact hOtherPeers pr hPrIn0 (bne_iff_ne.mp hNe) hPt hNotListed
  obtain ⟨final, hSteps, sealed, hFinSeal, hRes, bGroup, hGrpPath, hGrpOut⟩ :=
    ReviewedDelivery.finish w1 cycle hHist hInp p0 hCount hPos hSlots hRep hDebts
      (fun _ => hCanSeal1) rows1 pages1 o hTarget hRoster hVersions hWithdrawn hStanding hLive hFrozen hOrd
  obtain ⟨bSolo, hWfSolo, hOutSolo⟩ := WorkflowProgress.paged_terminal_path [removedGoal] (.nil _)
  exact ⟨hRefBefore, hReq, hWA, hUncl,
    ⟨z', hCoordStep, rfl, rfl, rfl, hCoordInv'⟩,
    ⟨card', hCardStep, fun hFr => by simp [card', CardLifecycle.records, hFr], hCardInv'⟩,
    hCanSeal1,
    ⟨final, sealed, bGroup, hSteps, hFinSeal, hRes, hGrpPath, hGrpOut⟩,
    ⟨bSolo, hWfSolo, hOutSolo⟩⟩

/-! ### Six negative-control refusal theorems for `remove-member` -/

theorem remove_member_refused_server_claim_record :
    (run Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0)
      (initial Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0))
      ⟨"unclaimed", [boolV true]⟩).2 = false := by
  decide

theorem remove_member_refused_coordinator_guards (p : Params) (z : Coordinator.Gp) (hz : Coordinator.Fits p z)
    (er ee ba : Nat) (rm kn un mb rem nd : Bool) :
    step Coordinator.M p (Coordinator.enc z)
      ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV un, boolV mb, boolV false, boolV nd, natV ba]⟩ = none ∧
    step Coordinator.M p (Coordinator.enc z)
      ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV un, boolV mb, boolV rem, boolV false, natV ba]⟩ = none ∧
    step Coordinator.M p (Coordinator.enc z)
      ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV false, boolV mb, boolV rem, boolV nd, natV ba]⟩ = none ∧
    ((er ≠ z.rev ∨ ee ≠ z.epoch) →
      step Coordinator.M p (Coordinator.enc z)
        ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV un, boolV mb, boolV rem, boolV nd, natV ba]⟩ = none) :=
  ⟨Coordinator.removeMember_refused_last p z hz er ee rm kn un mb nd ba,
   Coordinator.removeMember_refused_dependents p z hz er ee rm kn un mb rem ba,
   Coordinator.removeMember_refused_started p z hz er ee rm kn mb rem nd ba,
   fun hCas => Coordinator.removeMember_refused_cas p z hz er ee hCas rm kn un mb rem nd ba⟩

theorem remove_member_refused_invalid_lease (p : Params) (x : ServerGroupLease.Gl)
    (hdr : Bool) (g tg : Nat) :
    ((x.st = 2 ∨ x.st = 3) →
      step ServerGroupLease.M p (ServerGroupLease.enc x) ⟨"require", [boolV hdr, natV g, natV tg]⟩ = none) ∧
    ((g ≠ x.gen ∨ tg ≠ x.gen) →
      step ServerGroupLease.M p (ServerGroupLease.enc x) ⟨"require", [boolV hdr, natV g, natV tg]⟩ = none ∧
      step ServerGroupLease.M p (ServerGroupLease.enc x) ⟨"writeAfter", [boolV hdr, natV g, natV tg, boolV true]⟩ = none) :=
  ⟨fun hEnd => ServerGroupLease.ended_refuses_holder p x hEnd hdr g tg,
   fun hStale => ⟨(ServerGroupLease.stale_refused p x hdr g tg hStale).1,
     (ServerGroupLease.stale_refused p x hdr g tg hStale).2.1 true⟩⟩

/-! ## Part 3: Generalized group reopening (`m ≥ 1` completed + archived/pruned, `n ≥ 1` new) -/

/-- Historical member carried across group reopening: EITHER an archived/pruned
member whose authorized cancellation is preserved across any cleanup/restart
prefix (`WithdrawalRetention`), OR a previously completed (`done`) member whose
prior terminal delivery record (`column = 4`, `result = completed`, published
delivery) stays intact in the group topology across reopening. -/
inductive HistoricalMember where
  | withdrawn (id : Nat)
      (store : WithdrawalRetention.Store)
      (trace : Path WithdrawalRetention.Command ⟨some WorkflowRecords.authorized.val, none, false⟩ store)
  | completed (id : Nat)
      (row : ReviewedDelivery.SourceRow) (d : ReviewedDelivery.DeliverySnapshot)
      (hID : row.version.id = id)
      (hMember : row.member = .inr d)
      (hDone : lookup "column" d.lifecycle = some (enumV 4))
      (hResult : lookup "result" d.lifecycle = some (enumV 1))
      (hPublished : ReviewedDelivery.published d.publication = true)

def HistoricalMember.goal : HistoricalMember → Goal
  | .withdrawn .. => .cancel
  | .completed .. => .deliver

def HistoricalMember.toMember : HistoricalMember → WorkflowProgress.Member
  | .withdrawn .. => .archived WorkflowRecords.authorized
  | .completed .. => .task .deliver .review

theorem HistoricalMember.toMember_goal (h : HistoricalMember) :
    h.toMember.goal = h.goal := by
  cases h <;> rfl

private theorem can_reopen_store (s : WithdrawalRetention.Store) :
    ∃ t, Path WithdrawalRetention.Command s t ∧ t.reopened = true := by
  obtain ⟨o, r, active⟩ := s
  cases active with
  | false => exact ⟨_, .cons .reopen (.nil _), rfl⟩
  | true => exact ⟨_, .nil _, rfl⟩

private theorem historical_prefix_path (hs : List HistoricalMember) :
    Path (One WorkflowProgress.Admit)
      (hs.map (fun h => WorkflowProgress.Member.task h.goal .backlog))
      (hs.map HistoricalMember.toMember) := by
  induction hs with
  | nil => exact .nil _
  | cons hd tl ih =>
    have hSingle : Path WorkflowProgress.Admit (.task hd.goal .backlog) hd.toMember := by
      cases hd with
      | withdrawn _ _ _ =>
        exact .cons (.archive WorkflowRecords.authorized (WorkflowRecords.withdrawal_checked .backlog)) (.nil _)
      | completed _ _ _ _ _ _ _ _ =>
        obtain ⟨a, b, c⟩ := WorkflowRecords.intake_checked
        exact .cons (.advance a) (.cons (.advance b) (.cons (.advance c) (.nil _)))
    exact (hSingle.lift (· :: _) One.first).append (ih.lift (hd.toMember :: ·) One.later)

private theorem historical_then_added_reachable (hs : List HistoricalMember) (added : List Goal) :
    Path (WorkflowProgress.Step true)
      (WorkflowProgress.initial (hs.map HistoricalMember.goal ++ added))
      (.intake (hs.map HistoricalMember.toMember ++ added.map (.task · .backlog))) := by
  have hAppend : ∀ {xs ys : List WorkflowProgress.Member} (zs : List WorkflowProgress.Member),
      Path (One WorkflowProgress.Admit) xs ys →
      Path (One WorkflowProgress.Admit) (xs ++ zs) (ys ++ zs) := by
    intro xs ys zs p
    induction p with
    | nil => exact .nil _
    | cons e _ ih =>
      have hLift : ∀ {a b : List WorkflowProgress.Member}, One WorkflowProgress.Admit a b →
          One WorkflowProgress.Admit (a ++ zs) (b ++ zs) := by
        intro a b oe
        induction oe with
        | first r => exact .first r
        | later _ iho => exact .later iho
      exact .cons (hLift e) ih
  simpa [WorkflowProgress.initial, List.map_append, List.map_map, Function.comp_def] using
    (hAppend (added.map (.task · .backlog)) (historical_prefix_path hs)).lift
      WorkflowProgress.Board.intake WorkflowProgress.Step.member

/-- Generalized multi-member group reopening theorem (`m ≥ 1` historical
completed + archived/pruned members, `n ≥ 1` newly added contributors):
1. Every historical `.withdrawn` member reopens its store while preserving its
   exact original authorized cancellation (`WithdrawalRetention.read t = some ...`);
2. Every historical `.completed` member retains its exact prior `done` card
   (`column = 4`, `result = completed`, published delivery, `row.goal = .deliver`)
   untouched across reopening;
3. The reopened group delivers all `n ≥ 1` newly added contributors alongside
   the historical outcomes into `WorkflowProgress.outcomes = some (hs.map HistoricalMember.goal ++ added)`
   (preserving `.deliver` for historical completed members and `.cancel` for
   historical archived/pruned members). -/
theorem reopened_group_multi_member_delivery (hs : List HistoricalMember) (added : List Goal)
    (hHistNonEmpty : hs ≠ []) (hAddedNonEmpty : added ≠ []) :
    (∀ h ∈ hs, match h with
      | .withdrawn _ store _ =>
          ∃ t, Path WithdrawalRetention.Command store t ∧ t.reopened = true ∧
            WithdrawalRetention.read t = some WorkflowRecords.authorized.val
      | .completed _ row d _ _ _ _ _ =>
          row.goal = .deliver ∧ lookup "column" d.lifecycle = some (enumV 4) ∧
          lookup "result" d.lifecycle = some (enumV 1) ∧
          ReviewedDelivery.published d.publication = true) ∧
    (∃ bFinal,
      Path (WorkflowProgress.Step true)
        (.intake (hs.map HistoricalMember.toMember ++ added.map (.task · .backlog)))
        bFinal ∧
      WorkflowProgress.outcomes bFinal = some (hs.map HistoricalMember.goal ++ added)) := by
  have _ := hHistNonEmpty
  have _ := hAddedNonEmpty
  constructor
  · intro h _
    cases h with
    | withdrawn _ store trace =>
      obtain ⟨t, hExt, hReopen⟩ := can_reopen_store store
      exact ⟨t, hExt, hReopen,
        (WithdrawalRetention.preserves_original hExt).symm.trans
          (WithdrawalRetention.preserves_original trace).symm⟩
    | completed _ row d _ hMem hDone hRes hPub =>
      exact ⟨by simp [ReviewedDelivery.SourceRow.goal, hMem], hDone, hRes, hPub⟩
  · exact WorkflowProgress.paged_terminal_path
      (hs.map HistoricalMember.goal ++ added) (historical_then_added_reachable hs added)

/-! ## Non-vacuous concrete witnesses for D2 -/

/-- Non-vacuous unified witness for `remove-member` with a lapsed coordinator
lease (`live = false`, `st = 1`): proves pre-removal seal refusal (`finishSeal = none`),
authorized removal with `CONTRACT_DECISIONS`, post-removal derived `CanSeal`,
real `ReviewedDelivery.finish` on the remaining group, AND independent
standalone delivery of the removed card. -/
theorem witness_remove_member_lapsed_lease_and_delivery :
    let baseSha := "0000000000000000000000000000000000000000"
    let sha1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
    let reqs : List (ReviewCycle.Role × String) := [(.pmqa, "N/A: fixture"), (.security, "N/A: repo")]
    let matNA : ReviewBatchClosure.Materials :=
      ⟨[], "d", true, true, fun _ => "", fun _ => ⟨"c", "e", []⟩, fun _ => false, true⟩
    let e0 : ReviewBatchClosure.Entry :=
      ⟨⟨"b1", "p1", "", baseSha, sha1, 1, [0], reqs, "en"⟩, matNA, "agy"⟩
    let p0 : ReviewBatchDispositions.Plan := ⟨false, 1, [false, false], [false, false]⟩
    let st0 : ReviewObligation.St :=
      { planned := true, bound := true, done := false, count := 1,
        has := fun i => decide (i = 0), req := fun _ _ => false, closed := fun _ => false,
        cur := fun _ _ => false, cycNeed := false, cycFrom := 0, dropRec := fun _ => false,
        dropFloor := fun _ => 0, droppedRoles := fun _ => false, recKind := 0,
        recRoles := fun _ => false, recFloor := 0, recReleased := false }
    let w0 : ReviewBatchClosure.SealWindow :=
      ⟨1, 1, [0], fun _ => false, fun _ => st0, [], [⟨0, true, false⟩, ⟨1, false, false⟩], true⟩
    let w1 := removePeerWindow w0 1
    let slots := ReviewBatchSchedule.order [] [.close e0]
    (¬ ReviewBatchClosure.CanSeal (ReviewedDelivery.recordedWindow w0 slots (fun _ => "c")) ∧
      ReviewBatchClosure.finishSeal p0 (ReviewedDelivery.recordedWindow w0 slots (fun _ => "c")) = none) ∧
    ReviewBatchClosure.CanSeal (ReviewedDelivery.recordedWindow w1 slots (fun _ => "c")) ∧
    (∃ final sealed bGroup bSolo,
      ReviewBatchSchedule.Steps w1.excluded p0 [] [.close e0] final ∧
      ReviewBatchClosure.finishSeal final (ReviewedDelivery.recordedWindow w1 slots (fun _ => "c")) = some sealed ∧
      Path (WorkflowProgress.Step true) (.review [.deliver] .sealed) bGroup ∧
      WorkflowProgress.outcomes bGroup = some [.deliver] ∧
      Path (WorkflowProgress.Step true) (WorkflowProgress.initial [.deliver]) bSolo ∧
      WorkflowProgress.outcomes bSolo = some [.deliver]) := by
  let glParams : Params := fun _ => 4
  let coordParams : Params := fun _ => 4
  let cardParams : Params := fun _ => 4
  let lease : ServerGroupLease.Gl := ⟨1, 2, false⟩
  let z : Coordinator.Gp := ⟨true, 2, 1, false, 0⟩
  let card : CardLifecycle.Card := ⟨1, true, 0, false⟩
  let baseSha := "0000000000000000000000000000000000000000"
  let sha1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  let reqs : List (ReviewCycle.Role × String) := [(.pmqa, "N/A: fixture"), (.security, "N/A: repo")]
  let matNA : ReviewBatchClosure.Materials :=
    ⟨[], "d", true, true, fun _ => "", fun _ => ⟨"c", "e", []⟩, fun _ => false, true⟩
  let e0 : ReviewBatchClosure.Entry :=
    ⟨⟨"b1", "p1", "", baseSha, sha1, 1, [0], reqs, "en"⟩, matNA, "agy"⟩
  let p0 : ReviewBatchDispositions.Plan := ⟨false, 1, [false, false], [false, false]⟩
  let st0 : ReviewObligation.St :=
    { planned := true, bound := true, done := false, count := 1,
      has := fun i => decide (i = 0), req := fun _ _ => false, closed := fun _ => false,
      cur := fun _ _ => false, cycNeed := false, cycFrom := 0, dropRec := fun _ => false,
      dropFloor := fun _ => 0, droppedRoles := fun _ => false, recKind := 0,
      recRoles := fun _ => false, recFloor := 0, recReleased := false }
  let w0 : ReviewBatchClosure.SealWindow :=
    ⟨1, 1, [0], fun _ => false, fun _ => st0, [], [⟨0, true, false⟩, ⟨1, false, false⟩], true⟩
  let snap : ReviewedDelivery.DeliverySnapshot :=
    JointReviewProgress.snapshotFromRecord ⟨0, "ex", 1, 2, sha1⟩ []
  let rows1 : List ReviewedDelivery.SourceRow := [⟨⟨0, 2, 1⟩, .inr snap⟩]
  let page1 : UploadPage := ⟨[(⟨0, 2, 1⟩, .deliver)], [], by decide⟩
  let o : ReviewedDelivery.Observation := ⟨sha1, fun _ => 2, fun _ => 1⟩
  have hCoordInv : Coordinator.Inv coordParams (Coordinator.enc z) := by
    refine ⟨?_, fun z' hEq => by have := Coordinator.enc_inj hEq; subst this; exact ⟨by simp [z], by simp [z]⟩⟩
    unfold Machine.StateConforms
    refine ⟨rfl, fun f v hfv => ?_⟩
    have hMem := lookup_mem hfv
    simp only [Coordinator.enc, z, List.mem_cons, List.not_mem_nil, or_false] at hMem
    rcases hMem with h | h | h | h | h <;> cases h <;> exact ⟨_, rfl, by decide⟩
  have hCardInv : CardLifecycle.Inv cardParams (CardLifecycle.enc card) := by
    refine ⟨?_, fun c' hEq => by have := CardLifecycle.enc_inj hEq; subst this; exact ⟨by simp [card], by simp [card], by simp [card]⟩⟩
    unfold Machine.StateConforms
    refine ⟨rfl, fun f v hfv => ?_⟩
    have hMem := lookup_mem hfv
    simp only [CardLifecycle.enc, card, List.mem_cons, List.not_mem_nil, or_false] at hMem
    rcases hMem with h | h | h | h <;> cases h <;> exact ⟨_, rfl, by decide⟩
  have hInp : ReviewBatchSchedule.Inputs w0.excluded [] [.close e0] :=
    .close (by decide) (by decide) (by decide)
      ⟨(fun _ h => by cases h), (fun _ h => by cases h), (fun _ h => by cases h), rfl, rfl,
       (fun _ h => by simp [e0, ReviewBatchClosure.Batch.required, reqs] at h), rfl⟩
      (fun _ _ => rfl) .nil
  obtain ⟨hRef0, _, _, _, _, _, hCan1, ⟨final, sealed, bGroup, hSteps, hFin, _, hGrpP, hGrpO⟩,
      ⟨bSolo, hSoloP, hSoloO⟩⟩ :=
    remove_member_unblocks_group_seal_and_standalone_delivery glParams coordParams cardParams
      lease rfl (by decide) z hCoordInv rfl (by decide) 0 (by decide) card hCardInv (by decide)
      (by decide) p0 [] [.close e0] w0 (fun _ => "c") 1 rows1 [page1] o .deliver
      rfl rfl (by decide) rfl (by decide) rfl (by decide) rfl
      (by simp [w0]) (by decide) rfl
      (fun pr hPr hNe hPt _ => by
        simp only [w0, List.mem_cons, List.not_mem_nil, or_false] at hPr
        rcases hPr with rfl | rfl
        · simp at hPt
        · exact absurd rfl hNe)
      (fun id hId _ => by simp only [w0, List.mem_singleton] at hId; subst hId; decide)
      (fun _ h => by cases h) .root hInp
      (fun s hs => by simp only [ReviewBatchSchedule.order, List.reverse_nil, List.nil_append,
        List.map_cons, List.map_nil, List.mem_singleton] at hs; subst hs; trivial)
      (by decide) (by decide)
      (fun r hr => by simp only [rows1, List.mem_singleton] at hr; subst hr; exact ⟨rfl, rfl⟩)
      (fun r hr _ hc => by simp only [rows1, List.mem_singleton] at hr; subst hr; cases hc)
      (fun r hr d hd => by
        simp only [rows1, List.mem_singleton] at hr; subst hr; cases hd
        exact ⟨by simp [ReviewedDelivery.recordedWindow, removePeerWindow, w0], rfl, rfl, rfl,
          by decide, rfl,
          ⟨rfl, rfl, rfl, ⟨0, Nat.zero_le _, by decide, by decide⟩, (fun h => by cases h),
           (fun _ _ h => by cases h), (fun h _ => absurd rfl h), (fun _ _ h => by cases h)⟩⟩)
      (by decide) rfl (by decide)
  exact ⟨hRef0, hCan1, final, sealed, bGroup, bSolo, hSteps, hFin, hGrpP, hGrpO, hSoloP, hSoloO⟩

/-- Non-vacuous mixed historical witness (`PMQA-004`): 1 historical completed
(`done`) member + 2 historical archived/pruned (`cancelled`) members + 2 newly
added contributing members reopen and deliver to exact combined outcomes
`[.deliver, .cancel, .cancel, .deliver, .deliver]`. -/
theorem witness_reopened_group_mixed_historical_and_new :
    let doneSnap : ReviewedDelivery.DeliverySnapshot :=
      ⟨[("column", enumV 4), ("result", enumV 1), ("excluded", boolV false)],
       [("rec", enumV 1), ("rgen", natV 1), ("rrev", natV 1), ("latest", enumV 1), ("everDelivered", boolV true)],
       []⟩
    let hDone : HistoricalMember :=
      .completed 0 ⟨⟨0, 5, 1⟩, .inr doneSnap⟩ doneSnap rfl rfl rfl rfl (by decide)
    let hW1 : HistoricalMember :=
      .withdrawn 1 ⟨none, some WorkflowRecords.authorized.val, true⟩ WithdrawalRetention.cleanup_reopen
    let hW2 : HistoricalMember :=
      .withdrawn 2 ⟨none, some WorkflowRecords.authorized.val, true⟩ WithdrawalRetention.cleanup_reopen
    let hs := [hDone, hW1, hW2]
    ∃ bFinal,
      hs.map HistoricalMember.goal = [.deliver, .cancel, .cancel] ∧
      WithdrawalRetention.read ⟨none, some WorkflowRecords.authorized.val, true⟩ =
        some WorkflowRecords.authorized.val ∧
      Path (WorkflowProgress.Step true)
        (.intake (hs.map HistoricalMember.toMember ++ [.task .deliver .backlog, .task .deliver .backlog]))
        bFinal ∧
      WorkflowProgress.outcomes bFinal = some [.deliver, .cancel, .cancel, .deliver, .deliver] := by
  let doneSnap : ReviewedDelivery.DeliverySnapshot :=
    ⟨[("column", enumV 4), ("result", enumV 1), ("excluded", boolV false)],
     [("rec", enumV 1), ("rgen", natV 1), ("rrev", natV 1), ("latest", enumV 1), ("everDelivered", boolV true)],
     []⟩
  let hDone : HistoricalMember :=
    .completed 0 ⟨⟨0, 5, 1⟩, .inr doneSnap⟩ doneSnap rfl rfl rfl rfl (by decide)
  let hW1 : HistoricalMember :=
    .withdrawn 1 ⟨none, some WorkflowRecords.authorized.val, true⟩ WithdrawalRetention.cleanup_reopen
  let hW2 : HistoricalMember :=
    .withdrawn 2 ⟨none, some WorkflowRecords.authorized.val, true⟩ WithdrawalRetention.cleanup_reopen
  obtain ⟨_, bFinal, hPath, hOut⟩ :=
    reopened_group_multi_member_delivery [hDone, hW1, hW2] [.deliver, .deliver] (by decide) (by decide)
  exact ⟨bFinal, rfl, rfl, hPath, hOut⟩

def audited : List Lean.Name :=
  DynamicRosterStrayClosure.audited ++ [
    ``uncovered_peer_refuses_seal,
    ``unassigned_member_refuses_seal,
    ``unassigned_new_member_refuses_done,
    ``add_members_obligation_refuses_before_batch_completes_after,
    ``add_members_then_batch_seal_reaches_done,
    ``add_members_refused_sealed,
    ``add_members_refused_five_facts,
    ``add_members_refused_missing_new_holder_confirmation,
    ``remove_member_still_refuses_seal_if_other_peer_uncovered,
    ``remove_member_unblocks_group_seal_and_standalone_delivery,
    ``remove_member_refused_server_claim_record,
    ``remove_member_refused_coordinator_guards,
    ``remove_member_refused_invalid_lease,
    ``reopened_group_multi_member_delivery,
    ``witness_remove_member_lapsed_lease_and_delivery,
    ``witness_reopened_group_mixed_historical_and_new
  ]

end KanderFormal.Proofs.DynamicRosterProgress
