import KanderFormal.Proofs.DynamicRosterStrayClosure
import KanderFormal.Proofs.ReviewObligation
import KanderFormal.Proofs.ReviewPublicationProgress
import KanderFormal.Proofs.JointReviewProgress

/-!
Group D2 Part 2A (`PMQA-003` / AC8): shared `SealWindow` refusal helpers and
version-bound, publication-authorized dynamic `add_members` progress + negative
controls + concrete non-vacuous witness.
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

/-- Exact successor `SealWindow` after an authorized `add_members` transition
adds `newID` into an unsealed plan with `existingCount` existing batches. -/
def addMemberWindow (w : ReviewBatchClosure.SealWindow) (newID existingCount : Nat) :
    ReviewBatchClosure.SealWindow :=
  { w with
    revision := w.revision + 1
    expected := w.revision + 1
    memberIDs := w.memberIDs ++ [newID]
    member := fun id => if id = newID then initAddedOblig existingCount else w.member id
    peers := w.peers.map fun pr => if pr.id = newID then { pr with pointed := true } else pr }

/-- Exact successor `SealWindow` after `remove-member` removes `removedID` from
the group (drops `removedID` from `w.peers`, preserving remaining peers & members). -/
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

/-! ## Version-bound & publication-authorized `add_members` (`PMQA-003`) -/

/-- Request envelope for `add_members`, mirroring `server.publicationBinding`
(`internal/server/reviews.go:71-94`) and `board.addPlanMembers`
(`internal/board/review_plan_members.go:128-144`). -/
structure AddMembersRequest where
  operation : Nat
  payloadDigest : Nat
  expectedPlanRev : Nat
  newMemberID : Nat
  active : Bool
  free : Bool
  inGroup : Bool
  sameLanguage : Bool
  noUnplannedRuns : Bool
  deriving DecidableEq

/-- Authority check binding committed multi-holder publication `sPub` to THIS
exact `add_members` request (`operation`, `payloadDigest`) and roster (every
live existing plan member PLUS `req.newMemberID`). -/
def AddMembersAuthorized (w0 : ReviewBatchClosure.SealWindow) (req : AddMembersRequest)
    (sPub : ReviewPublicationProgress.MultiPubState) : Prop :=
  sPub.status = 2 ∧
  ∃ mat, sPub.material = some mat ∧
    mat.operation = req.operation ∧
    mat.materialDigest = req.payloadDigest ∧
    (∀ id ∈ w0.memberIDs, w0.excluded id = false → ∃ m ∈ mat.members, m.id = id) ∧
    (∃ m ∈ mat.members, m.id = req.newMemberID)

/-- Single version-bound & publication-authorized composite transition for
`add_members` (`reviews.go:71-94` + `review_plan_members.go:128-144`):
computes CAS directly from `decide (req.expectedPlanRev = w0.revision)` (never
hardcoded `true`), feeds `req`'s actual 5 fact booleans into `Machines.ReviewPlan.addMembers`,
and produces `(addMemberWindow w0 req.newMemberID batchCount, p0)`. -/
inductive AuthorizedAddMembersStep (batchCount : Nat) (req : AddMembersRequest)
    (sPub : ReviewPublicationProgress.MultiPubState) :
    (ReviewBatchClosure.SealWindow × ReviewBatchDispositions.Plan) →
    (ReviewBatchClosure.SealWindow × ReviewBatchDispositions.Plan) → Prop
  | add (w0 : ReviewBatchClosure.SealWindow) (p0 : ReviewBatchDispositions.Plan)
      (hAuth : AddMembersAuthorized w0 req sPub)
      (hKernel : step ReviewPlan.M (fun _ => p0.closed.length) p0.state
        ⟨"addMembers", [boolV (decide (req.expectedPlanRev = w0.revision)),
          boolV req.active, boolV req.free, boolV req.inGroup,
          boolV req.sameLanguage, boolV req.noUnplannedRuns]⟩ = some p0.state) :
      AuthorizedAddMembersStep batchCount req sPub
        (w0, p0) (addMemberWindow w0 req.newMemberID batchCount, p0)

/-- Any accepted `AuthorizedAddMembersStep` forces exact CAS match
(`req.expectedPlanRev = w0.revision`) and increments `revision` by 1. -/
theorem authorized_add_members_forces_cas {batchCount : Nat} {req : AddMembersRequest}
    {sPub : ReviewPublicationProgress.MultiPubState}
    {w0 w1 : ReviewBatchClosure.SealWindow} {p0 p1 : ReviewBatchDispositions.Plan}
    (hStep : AuthorizedAddMembersStep batchCount req sPub (w0, p0) (w1, p1)) :
    req.expectedPlanRev = w0.revision ∧ w1.revision = w0.revision + 1 ∧ p1 = p0 := by
  cases hStep with
  | add _ _ _ hKernel =>
    by_cases hEq : req.expectedPlanRev = w0.revision
    · exact ⟨hEq, rfl, rfl⟩
    · exfalso
      have hDec : decide (req.expectedPlanRev = w0.revision) = false := decide_eq_false hEq
      rw [hDec] at hKernel
      have hNone : step ReviewPlan.M (fun _ => p0.closed.length) p0.state
          ⟨"addMembers", [boolV false, boolV req.active, boolV req.free, boolV req.inGroup,
            boolV req.sameLanguage, boolV req.noUnplannedRuns]⟩ = none :=
        (ReviewPlan.addMembers_refused ⟨rfl, rfl, by simp⟩).1
      rw [hNone] at hKernel
      cases hKernel

/-- Direct negative control (`PMQA-003`): a stale `expectedPlanRev ≠ w0.revision`
is REFUSED by `AuthorizedAddMembersStep` (cannot rewrite `w0` or reset `expected`). -/
theorem add_members_step_refused_stale_cas (batchCount : Nat) (req : AddMembersRequest)
    (sPub : ReviewPublicationProgress.MultiPubState)
    (w0 : ReviewBatchClosure.SealWindow) (p0 : ReviewBatchDispositions.Plan)
    (hStale : req.expectedPlanRev ≠ w0.revision) :
    ¬ ∃ w1 p1, AuthorizedAddMembersStep batchCount req sPub (w0, p0) (w1, p1) := by
  rintro ⟨w1, p1, hStep⟩
  exact hStale (authorized_add_members_forces_cas hStep).1

/-- Direct negative control (`PMQA-003`): an uncommitted publication, wrong
operation/payload digest, or missing existing/new holder is REFUSED by
`AuthorizedAddMembersStep`. -/
theorem add_members_step_refused_unauthorized (batchCount : Nat) (req : AddMembersRequest)
    (sPub : ReviewPublicationProgress.MultiPubState)
    (w0 : ReviewBatchClosure.SealWindow) (p0 : ReviewBatchDispositions.Plan)
    (hUnauth : ¬ AddMembersAuthorized w0 req sPub) :
    ¬ ∃ w1 p1, AuthorizedAddMembersStep batchCount req sPub (w0, p0) (w1, p1) := by
  rintro ⟨_, _, hStep⟩
  cases hStep with
  | add _ _ hAuth _ => exact hUnauth hAuth

/-- For ANY role list, ANY `maxBatch`, and ANY well-formed `ReviewObligation`
state where `st.has i = false` for every `i < st.count`, `done` is directly refused. -/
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

/-- Concrete `Machines.ReviewObligation` witness for `add_members`. -/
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

/-- Unified dynamic `add_members` theorem (`PMQA-003`):
1. Before `add_members`, uncovered peer `⟨newMember.id, false, false⟩ ∈ w0.peers`
   refuses sealing (`¬ CanSeal w0 ∧ finishSeal p0 w0 = none`).
2. Full-holder confirmation (`ReviewPublicationProgress.PubPath`, covering
   `oldMembers ++ [newMember]`) commits `sPub`, which DIRECTLY authorizes
   `AuthorizedAddMembersStep rs.length req sPub (w0, p0) (w1, p0)` with
   version-bound CAS `req.expectedPlanRev = w0.revision`, producing `w1`.
3. Immediately after `add_members` (before a covering batch is appended),
   `newMember.id` is unassigned (`assignedS = false`), refusing BOTH `done` AND
   plan sealing (`¬ CanSeal w1 ∧ finishSeal p0 w1 = none`).
4. Appending a covering batch `eNew` naming `newMember.id` yields `p1`, DERIVES
   `ReviewBatchClosure.CanSeal` on `recordedWindow w1 (order rs [.close eNew]) cycle`,
   and runs `ReviewedDelivery.finish` to terminal outcomes `rows.map SourceRow.goal`. -/
theorem add_members_then_batch_seal_reaches_done
    (world : Nat → ReviewPublicationProgress.CardState) (clientID : Nat)
    (mat : ReviewPublicationProgress.PreparedMaterial)
    (oldMembers : List RosterAssembly.VersionedMember) (newMember : RosterAssembly.VersionedMember)
    (rosterDigest : ReviewPublicationProgress.RosterDigestFn)
    (confOrder : List RosterAssembly.VersionedMember) (resultVal : Nat)
    (req : AddMembersRequest)
    (hSplit : mat.members = oldMembers ++ [newMember])
    (hValid : ReviewPublicationProgress.ValidMembers mat.members)
    (hWorld : ReviewPublicationProgress.AllMembersMatchWorld world mat.members)
    (hSub : ∀ m ∈ confOrder, m ∈ mat.members)
    (hCovers : ∀ m ∈ mat.members, m ∈ confOrder)
    (p0 : ReviewBatchDispositions.Plan) (rs : List ReviewBatchSchedule.Slot)
    (eNew : ReviewBatchClosure.Entry) (w0 : ReviewBatchClosure.SealWindow)
    (cycle : Nat → String) (rows : List ReviewedDelivery.SourceRow)
    (pages : List UploadPage) (o : ReviewedDelivery.Observation)
    (hOldCovers : ∀ id ∈ w0.memberIDs, w0.excluded id = false → ∃ m ∈ oldMembers, m.id = id)
    (hReqOp : req.operation = mat.operation)
    (hReqDig : req.payloadDigest = mat.materialDigest)
    (hReqCas : req.expectedPlanRev = w0.revision)
    (hReqNew : req.newMemberID = newMember.id)
    (hReqFacts : req.active = true ∧ req.free = true ∧ req.inGroup = true ∧
      req.sameLanguage = true ∧ req.noUnplannedRuns = true)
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
      ⟨"append", ([false, false, true, true, true, true, true, false, true, false]).map boolV⟩ =
      some p1.state ∧
    ReviewBatchClosure.CanSeal
      (ReviewedDelivery.recordedWindow w1 (ReviewBatchSchedule.order rs [.close eNew]) cycle) ∧
    ∃ sPub final sealed bFinal,
      ReviewPublicationProgress.PubPath (ReviewPublicationProgress.initialPub world) sPub ∧
      sPub.status = 2 ∧ sPub.material = some mat ∧ ReviewPublicationProgress.PubStep sPub sPub ∧
      AuthorizedAddMembersStep rs.length req sPub (w0, p0) (w1, p0) ∧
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
  have hLayoutLen : (ReviewBatchSchedule.layout rs 1).length = rs.length + 2 := by
    simp [ReviewBatchSchedule.layout]
  have hRoom : p0.count < p0.closed.length := by rw [hCount, hClosed0, hLayoutLen]; omega
  have hAppStep := plan_append_open_slot p0 hOpen hRoom hTouched0
  have hClosed1 : p1.closed = ReviewBatchSchedule.layout rs 1 := by
    have hAt : p0.closed[p0.count]? = some false := by
      rw [hClosed0, hCount]; simp [ReviewBatchSchedule.layout]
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
  let slots1 := ReviewBatchSchedule.order rs [.close eNew]
  let wRec := ReviewedDelivery.recordedWindow w1 slots1 cycle
  have hSlotsLen : slots1.length = rs.length + 1 := by simp [slots1, ReviewBatchSchedule.order]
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
          simp only [slots1, ReviewBatchSchedule.order]; exact List.getElem?_append_left hRevLt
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
  have hAuth : AddMembersAuthorized w0 req sPub := by
    refine ⟨hPubSt, mat, hPubMat, hReqOp.symm, hReqDig.symm, ?_, ?_⟩
    · intro id hMem hNotEx
      obtain ⟨m, hInOld, hIdEq⟩ := hOldCovers id hMem hNotEx
      exact ⟨m, hSplit ▸ List.mem_append_left _ hInOld, hIdEq⟩
    · exact ⟨newMember, hSplit ▸ List.mem_append_right _ (List.mem_singleton.mpr rfl), hReqNew.symm⟩
  obtain ⟨hAct, hFree, hGrp, hLang, hNoUnp⟩ := hReqFacts
  have hKernelAdd : step ReviewPlan.M (fun _ => p0.closed.length) p0.state
      ⟨"addMembers", [boolV (decide (req.expectedPlanRev = w0.revision)),
        boolV req.active, boolV req.free, boolV req.inGroup,
        boolV req.sameLanguage, boolV req.noUnplannedRuns]⟩ = some p0.state := by
    rw [hReqCas, decide_eq_true rfl, hAct, hFree, hGrp, hLang, hNoUnp]
    exact plan_addMembers_open p0 hOpen
  have hAuthStep : AuthorizedAddMembersStep rs.length req sPub (w0, p0) (w1, p0) := by
    have hEqW : addMemberWindow w0 req.newMemberID rs.length = w1 := by rw [hReqNew]
    rw [← hEqW]
    exact .add w0 p0 hAuth hKernelAdd
  obtain ⟨final, hSteps, sealed, hFinishSeal, hRes, bFinal, hDelPath, hDelOut⟩ :=
    ReviewedDelivery.finish w1 cycle hHist hInp p1 (by simp [p1, hCount]) (by simp [p1])
      hClosed1 (by simpa [p1, hClosed1, ← hClosed0] using hRep) hDebts
      (fun _ => hCanSeal) rows pages o hTarget hRoster hVersions hWithdrawn
      (by simpa [p1, hCount] using hStanding) hLive hFrozen hOrd
  exact ⟨hRef0, hRef1, hUnass1, hAppStep, hCanSeal,
    sPub, final, sealed, bFinal, hPubPath, hPubSt, hPubMat, hPubReplay, hAuthStep,
    hSteps, hFinishSeal, hRes, hDelPath, hDelOut⟩

/-! ### Negative-control refusal theorems for `add_members` -/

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

/-! ### Non-vacuous concrete witness for version-bound `add_members` (`PMQA-003`) -/

/-- Non-vacuous unified witness for version-bound `add_members`:
proves stale CAS (`expectedPlanRev = 0 ≠ w0.revision = 1`) is refused by
`AuthorizedAddMembersStep`, full-holder publication commits `sPub` and executes
`AuthorizedAddMembersStep` to produce `w1` (`revision = 2`), post-add/pre-batch
sealing is refused on `w1`, appending batch `b1` derives `CanSeal`, and
`ReviewedDelivery.finish` delivers `[.deliver, .deliver]`. -/
theorem witness_add_members_authorized_and_stale_cas_refused :
    let baseSha := "0000000000000000000000000000000000000000"
    let sha1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
    let reqs : List (ReviewCycle.Role × String) := [(.pmqa, "N/A: fixture"), (.security, "N/A: repo")]
    let matNA : ReviewBatchClosure.Materials :=
      ⟨[], "d", true, true, fun _ => "", fun _ => ⟨"c", "e", []⟩, fun _ => false, true⟩
    let e0 : ReviewBatchClosure.Entry :=
      ⟨⟨"b0", "p1", "", baseSha, sha1, 1, [0], reqs, "en"⟩, matNA, "agy"⟩
    let e1 : ReviewBatchClosure.Entry :=
      ⟨⟨"b1", "p1", "b0", sha1, sha1, 1, [1], reqs, "en"⟩, matNA, "agy"⟩
    let s0 : ReviewBatchSchedule.Slot := .closed e0.receipt
    let p0 : ReviewBatchDispositions.Plan := ⟨false, 1, [true, false, false], [false, false, false]⟩
    let st0 : ReviewObligation.St :=
      { planned := true, bound := true, done := false, count := 1,
        has := fun i => decide (i = 0), req := fun _ _ => false, closed := fun _ => true,
        cur := fun _ _ => false, cycNeed := false, cycFrom := 0, dropRec := fun _ => false,
        dropFloor := fun _ => 0, droppedRoles := fun _ => false, recKind := 0,
        recRoles := fun _ => false, recFloor := 0, recReleased := false }
    let w0 : ReviewBatchClosure.SealWindow :=
      ⟨1, 1, [0], fun _ => false, fun _ => st0, [], [⟨0, true, false⟩, ⟨1, false, false⟩], true⟩
    let w1 := addMemberWindow w0 1 1
    let reqStale : AddMembersRequest := ⟨7, 99, 0, 1, true, true, true, true, true⟩
    let reqOk : AddMembersRequest := ⟨7, 99, 1, 1, true, true, true, true, true⟩
    (∀ sPub, ¬ ∃ w' p', AuthorizedAddMembersStep 1 reqStale sPub (w0, p0) (w', p')) ∧
    (¬ ReviewBatchClosure.CanSeal w0 ∧ ReviewBatchClosure.finishSeal p0 w0 = none) ∧
    (¬ ReviewBatchClosure.CanSeal w1 ∧ ReviewBatchClosure.finishSeal p0 w1 = none) ∧
    (∃ sPub final sealed bFinal,
      AuthorizedAddMembersStep 1 reqOk sPub (w0, p0) (w1, p0) ∧
      w1.revision = 2 ∧
      ReviewBatchClosure.CanSeal
        (ReviewedDelivery.recordedWindow w1 (ReviewBatchSchedule.order [s0] [.close e1]) (fun _ => "c")) ∧
      ReviewBatchSchedule.Steps w1.excluded
        ⟨false, 2, [true, false, false], [false, false, false]⟩ [s0] [.close e1] final ∧
      ReviewBatchClosure.finishSeal final
        (ReviewedDelivery.recordedWindow w1 (ReviewBatchSchedule.order [s0] [.close e1]) (fun _ => "c")) =
          some sealed ∧
      Path (WorkflowProgress.Step true) (.review [.deliver, .deliver] .sealed) bFinal ∧
      WorkflowProgress.outcomes bFinal = some [.deliver, .deliver]) := by
  let baseSha := "0000000000000000000000000000000000000000"
  let sha1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  let reqs : List (ReviewCycle.Role × String) := [(.pmqa, "N/A: fixture"), (.security, "N/A: repo")]
  let matNA : ReviewBatchClosure.Materials :=
    ⟨[], "d", true, true, fun _ => "", fun _ => ⟨"c", "e", []⟩, fun _ => false, true⟩
  let e0 : ReviewBatchClosure.Entry :=
    ⟨⟨"b0", "p1", "", baseSha, sha1, 1, [0], reqs, "en"⟩, matNA, "agy"⟩
  let e1 : ReviewBatchClosure.Entry :=
    ⟨⟨"b1", "p1", "b0", sha1, sha1, 1, [1], reqs, "en"⟩, matNA, "agy"⟩
  let s0 : ReviewBatchSchedule.Slot := .closed e0.receipt
  let p0 : ReviewBatchDispositions.Plan := ⟨false, 1, [true, false, false], [false, false, false]⟩
  let st0 : ReviewObligation.St :=
    { planned := true, bound := true, done := false, count := 1,
      has := fun i => decide (i = 0), req := fun _ _ => false, closed := fun _ => true,
      cur := fun _ _ => false, cycNeed := false, cycFrom := 0, dropRec := fun _ => false,
      dropFloor := fun _ => 0, droppedRoles := fun _ => false, recKind := 0,
      recRoles := fun _ => false, recFloor := 0, recReleased := false }
  let w0 : ReviewBatchClosure.SealWindow :=
    ⟨1, 1, [0], fun _ => false, fun _ => st0, [], [⟨0, true, false⟩, ⟨1, false, false⟩], true⟩
  let reqStale : AddMembersRequest := ⟨7, 99, 0, 1, true, true, true, true, true⟩
  let reqOk : AddMembersRequest := ⟨7, 99, 1, 1, true, true, true, true, true⟩
  let m0 : RosterAssembly.VersionedMember := ⟨0, 2, 1⟩
  let m1 : RosterAssembly.VersionedMember := ⟨1, 2, 1⟩
  let mat : ReviewPublicationProgress.PreparedMaterial := ⟨1, 7, 99, [m0, m1]⟩
  let world : Nat → ReviewPublicationProgress.CardState :=
    fun id => ⟨2, ⟨true, 2, 1, true⟩, 10, id + 1⟩
  let snap : ReviewedDelivery.DeliverySnapshot :=
    JointReviewProgress.snapshotFromRecord ⟨0, "ex", 1, 2, sha1⟩ []
  let rows : List ReviewedDelivery.SourceRow := [⟨m0, .inr snap⟩, ⟨m1, .inr snap⟩]
  let page : UploadPage := ⟨[(m0, .deliver), (m1, .deliver)], [], by decide⟩
  let o : ReviewedDelivery.Observation := ⟨sha1, fun _ => 2, fun _ => 1⟩
  have hStaleRef : ∀ sPub, ¬ ∃ w' p', AuthorizedAddMembersStep 1 reqStale sPub (w0, p0) (w', p') :=
    fun sPub => add_members_step_refused_stale_cas 1 reqStale sPub w0 p0 (by decide)
  have hHist : ReviewBatchSchedule.History w0.excluded [s0] :=
    .cons .root (by decide) (by decide) (by decide)
  have hInp : ReviewBatchSchedule.Inputs w0.excluded [s0] [.close e1] :=
    .close (by decide) (by decide) (by decide)
      ⟨(fun _ h => by cases h), (fun _ h => by cases h), (fun _ h => by cases h), rfl, rfl,
       (fun _ h => by simp [e1, ReviewBatchClosure.Batch.required, reqs] at h), rfl⟩
      (fun _ _ => rfl) .nil
  obtain ⟨hRef0, hRef1, _, _, hCanSeal, sPub, final, sealed, bFinal,
      _, _, _, _, hAuthStep, hSteps, hFin, _, hDelP, hDelO⟩ :=
    add_members_then_batch_seal_reaches_done world 10 mat [m0] m1 (fun _ _ _ _ => 5) [m0, m1] 42 reqOk
      rfl ⟨by decide, by decide, fun m hm => by
        simp only [mat, List.mem_cons, List.not_mem_nil, or_false] at hm
        rcases hm with rfl | rfl <;> exact ⟨by decide, by decide⟩⟩
      (fun m hm => by
        simp only [mat, List.mem_cons, List.not_mem_nil, or_false] at hm
        rcases hm with rfl | rfl <;> exact ⟨rfl, rfl, by decide⟩)
      (fun _ h => h) (fun _ h => h) p0 [s0] e1 w0 (fun _ => "c") rows [page] o
      (fun id hId _ => by simp only [w0, List.mem_singleton] at hId; subst hId; exact ⟨m0, by simp, rfl⟩)
      rfl rfl rfl rfl ⟨rfl, rfl, rfl, rfl, rfl⟩
      rfl rfl rfl rfl (by decide) (by decide) rfl
      (by simp [w0, m1]) (by decide) rfl
      (fun id hId _ => by simp only [w0, List.mem_singleton] at hId; subst hId; exact ⟨0, by decide, by decide⟩)
      (fun pr hPr hNe hPt _ => by
        simp only [w0, List.mem_cons, List.not_mem_nil, or_false] at hPr
        rcases hPr with rfl | rfl
        · simp at hPt
        · exact absurd rfl hNe)
      (by decide) hHist hInp
      (fun s hs => by
        simp only [ReviewBatchSchedule.order, List.reverse_cons, List.reverse_nil, List.nil_append,
          List.map_cons, List.map_nil, List.cons_append, List.mem_cons, List.not_mem_nil, or_false] at hs
        rcases hs with rfl | rfl <;> trivial)
      (fun _ h => by cases h) (by decide) (by decide)
      (fun r hr => by
        simp only [rows, List.mem_cons, List.not_mem_nil, or_false] at hr
        rcases hr with rfl | rfl <;> exact ⟨rfl, rfl⟩)
      (fun r hr _ hc => by
        simp only [rows, List.mem_cons, List.not_mem_nil, or_false] at hr
        rcases hr with rfl | rfl <;> cases hc)
      (fun r hr d hd => by
        simp only [rows, List.mem_cons, List.not_mem_nil, or_false] at hr
        rcases hr with rfl | rfl
        · cases hd
          exact ⟨by simp [ReviewedDelivery.recordedWindow, addMemberWindow, w0, m0], rfl, rfl, rfl, by decide, rfl,
            ⟨rfl, rfl, rfl, ⟨0, by decide, by decide, by decide⟩, (fun h => by cases h),
             (fun _ _ h => by cases h), (fun h _ => absurd rfl h), (fun _ _ h => by cases h)⟩⟩
        · cases hd
          exact ⟨by simp [ReviewedDelivery.recordedWindow, addMemberWindow, w0, m1], rfl, rfl, rfl, by decide, rfl,
            ⟨rfl, rfl, rfl, ⟨1, by decide, by decide, by decide⟩, (fun h => by cases h),
             (fun _ _ h => by cases h), (fun h _ => absurd rfl h), (fun _ _ h => by cases h)⟩⟩)
      (by decide) rfl (by decide)
  exact ⟨hStaleRef, hRef0, hRef1, sPub, final, sealed, bFinal, hAuthStep, rfl, hCanSeal, hSteps, hFin, hDelP, hDelO⟩

def auditedAddMembers : List Lean.Name := [
  ``uncovered_peer_refuses_seal,
  ``unassigned_member_refuses_seal,
  ``authorized_add_members_forces_cas,
  ``add_members_step_refused_stale_cas,
  ``add_members_step_refused_unauthorized,
  ``unassigned_new_member_refuses_done,
  ``add_members_obligation_refuses_before_batch_completes_after,
  ``add_members_then_batch_seal_reaches_done,
  ``add_members_refused_sealed,
  ``add_members_refused_five_facts,
  ``add_members_refused_missing_new_holder_confirmation,
  ``witness_add_members_authorized_and_stale_cas_refused
]

end KanderFormal.Proofs.DynamicRosterProgress
