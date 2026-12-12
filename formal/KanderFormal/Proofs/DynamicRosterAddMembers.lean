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
      ⟨"addMembers", List.replicate 8 (boolV true)⟩ = some p.state := by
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

/-! ## Injective request digest and `PubPath` commit split (`PMQA-003`) -/

/-- Triangular number `0 + 1 + ... + n` for injective Cantor pairing. -/
private def tri : Nat → Nat
  | 0 => 0
  | n + 1 => tri n + n + 1

private theorem tri_mono {m n : Nat} (h : m ≤ n) : tri m ≤ tri n := by
  induction h with
  | refl => exact Nat.le_refl _
  | step _ ih => simp only [tri]; omega

/-- Collision-free pairing `ℕ × ℕ → ℕ` modeling `payloadDigest` over structured
request fields without any free/unconstrained digest parameter. -/
def pairNat (a b : Nat) : Nat := tri (a + b) + b

theorem pairNat_inj {a1 b1 a2 b2 : Nat} (h : pairNat a1 b1 = pairNat a2 b2) :
    a1 = a2 ∧ b1 = b2 := by
  unfold pairNat at h
  by_cases hLt : a1 + b1 < a2 + b2
  · have hM := tri_mono (Nat.succ_le_of_lt hLt)
    simp only [tri] at hM; omega
  · by_cases hGt : a2 + b2 < a1 + b1
    · have hM := tri_mono (Nat.succ_le_of_lt hGt)
      simp only [tri] at hM; omega
    · have hSum : a1 + b1 = a2 + b2 := by omega
      rw [hSum] at h; omega

/-- Request envelope for `add_members` (`internal/board/review_plan_extend.go:24-43`,
`internal/server/review_actions.go:82-90`, `internal/board/review_plan_members.go:128-144`).
Carries all persisted request fields including provenance (`author`, `basis`)
with NO independent `payloadDigest` field. -/
structure AddMembersRequest where
  operation : Nat
  planID : Nat
  expectedPlanRev : Nat
  newMemberID : Nat
  author : Nat
  basis : Nat
  active : Bool
  free : Bool
  inGroup : Bool
  sameLanguage : Bool
  candidateClear : Bool
  groupFree : Bool
  noUnplannedRuns : Bool
  deriving DecidableEq

/-- Production request payload digest derived directly from the full persisted
`add_members` extension request `(planID, expectedPlanRev, newMemberID, author, basis)`
(mirrors `payloadDigest(ReviewPlanExtension)` in `internal/server/publications.go:56-68`). -/
def addMembersPayloadDigest (req : AddMembersRequest) : Nat :=
  pairNat req.planID (pairNat req.expectedPlanRev
    (pairNat req.newMemberID (pairNat req.author req.basis)))

/-- Injectivity of `addMembersPayloadDigest`: changing ANY of `planID`,
`expectedPlanRev`, `newMemberID`, `author`, or `basis` yields a strictly distinct digest. -/
theorem addMembersPayloadDigest_inj {r1 r2 : AddMembersRequest}
    (h : addMembersPayloadDigest r1 = addMembersPayloadDigest r2) :
    r1.planID = r2.planID ∧ r1.expectedPlanRev = r2.expectedPlanRev ∧
    r1.newMemberID = r2.newMemberID ∧ r1.author = r2.author ∧ r1.basis = r2.basis := by
  obtain ⟨hPlan, h1⟩ := pairNat_inj h
  obtain ⟨hRev, h2⟩ := pairNat_inj h1
  obtain ⟨hMem, h3⟩ := pairNat_inj h2
  obtain ⟨hAuth, hBas⟩ := pairNat_inj h3
  exact ⟨hPlan, hRev, hMem, hAuth, hBas⟩

private theorem pubStep_published_preserves {s1 s2 : ReviewPublicationProgress.MultiPubState}
    (hStep : ReviewPublicationProgress.PubStep s1 s2) (hPub : s1.status = 2) :
    s2.status = 2 ∧ s2.material = s1.material := by
  cases hStep with
  | concurrentChange | uploadRosterPart | repeatRosterPart | prepareRetry | confirmMember | replayPublish =>
    exact ⟨hPub, rfl⟩
  | startInline _ _ _ _ hK =>
    have hK0 := hK 0
    rw [ReviewPublication.step_prepare] at hK0
    simp [ReviewPublicationProgress.projectMember, hPub] at hK0
  | startPaged _ _ _ _ _ _ _ hK =>
    have hK0 := hK 0
    rw [ReviewPublication.step_prepare] at hK0
    simp [ReviewPublicationProgress.projectMember, hPub] at hK0
  | commitPublish => exact ⟨rfl, rfl⟩

private theorem pubPath_published_preserves_material {s1 s2 : ReviewPublicationProgress.MultiPubState}
    (hPath : ReviewPublicationProgress.PubPath s1 s2) (hPub : s1.status = 2) :
    s2.status = 2 ∧ s2.material = s1.material := by
  induction hPath with
  | nil => exact ⟨hPub, rfl⟩
  | cons st _ ih =>
    obtain ⟨hP2, hM2⟩ := pubStep_published_preserves st hPub
    obtain ⟨hPF, hMF⟩ := ih hP2
    exact ⟨hPF, hMF.trans hM2⟩

private theorem pubPath_has_prepared_commit
    {s0 sFinal : ReviewPublicationProgress.MultiPubState}
    (hPath : ReviewPublicationProgress.PubPath s0 sFinal)
    (hStart : s0.status ≠ 2) (hEnd : sFinal.status = 2) :
    ∃ sPre sPost,
      ReviewPublicationProgress.PubPath s0 sPre ∧
      sPre.status = 1 ∧
      ReviewPublicationProgress.PubStep sPre sPost ∧
      sPost.status = 2 ∧
      sPre.material = sFinal.material ∧
      sPost.material = sFinal.material := by
  induction hPath with
  | nil => exact absurd hEnd hStart
  | cons st rest ih =>
    rename_i s1 s2 s3
    by_cases h2 : s2.status = 2
    · have h1Prep : s1.status = 1 ∧ s2.material = s1.material := by
        cases st with
        | concurrentChange | uploadRosterPart | repeatRosterPart | prepareRetry | confirmMember | replayPublish =>
          exact absurd h2 hStart
        | startInline | startPaged => simp at h2
        | commitPublish _ _ _ _ _ _ _ _ hBind _ _ =>
          by_cases h1Eq : s1.status = 1
          · exact ⟨h1Eq, rfl⟩
          · exfalso
            rw [ReviewPublication.step_bindPrepared] at hBind
            simp [ReviewPublicationProgress.projectMember, h1Eq] at hBind
      obtain ⟨_, hMatFinal⟩ := pubPath_published_preserves_material rest h2
      exact ⟨s1, s2, .nil _, h1Prep.1, st, h2, (hMatFinal.trans h1Prep.2).symm, hMatFinal.symm⟩
    · obtain ⟨sPre, sPost, hToPre, hPre1, hCom, hPost2, hMPre, hMPost⟩ := ih h2 hEnd
      exact ⟨sPre, sPost, .cons st hToPre, hPre1, hCom, hPost2, hMPre, hMPost⟩

/-- Authority check binding a PREPARED multi-holder publication (`sPubPre.status = 1`)
and its atomic commit transition (`PubStep sPubPre sPubPost`, `sPubPost.status = 2`)
to THIS exact `add_members` request (`planID`, `operation`, derived
`addMembersPayloadDigest req`, and every live existing plan member + `req.newMemberID`).
Mirrors `internal/server/publications.go:56-68` and `internal/server/reviews.go:58-94,110-113`:
an already-published receipt (`status = 2`) is replay-only and NEVER satisfies `sPubPre.status = 1`. -/
def AddMembersAuthorized (planID : Nat) (w0 : ReviewBatchClosure.SealWindow) (req : AddMembersRequest)
    (sPubPre sPubPost : ReviewPublicationProgress.MultiPubState) : Prop :=
  req.planID = planID ∧
  req.author ≠ 0 ∧ req.basis ≠ 0 ∧
  sPubPre.status = 1 ∧
  sPubPost.status = 2 ∧
  ReviewPublicationProgress.PubStep sPubPre sPubPost ∧
  ∃ mat, sPubPre.material = some mat ∧ sPubPost.material = some mat ∧
    mat.operation = req.operation ∧
    mat.materialDigest = addMembersPayloadDigest req ∧
    (∀ id ∈ w0.memberIDs, w0.excluded id = false → ∃ m ∈ mat.members, m.id = id) ∧
    (∃ m ∈ mat.members, m.id = req.newMemberID)

/-- Single atomic version-bound & publication-authorized composite transition for
`add_members` (`reviews.go:58-113` + `review_plan_members.go:128-144`):
1. Requires `AddMembersAuthorized planID w0 req sPubPre sPubPost` (binding target
   `planID`, derived `addMembersPayloadDigest req`, live roster + new member, and
   atomic `status = 1 -> 2` commit transition `PubStep sPubPre sPubPost`).
2. Computes CAS directly from `decide (req.expectedPlanRev = w0.revision)` and
   feeds `req`'s actual 7 fact booleans into `Machines.ReviewPlan.addMembers`.
3. Produces `(planID, addMemberWindow w0 req.newMemberID batchCount, p0, sPubPost)`. -/
inductive AuthorizedAddMembersStep (batchCount : Nat) (req : AddMembersRequest) :
    (Nat × ReviewBatchClosure.SealWindow × ReviewBatchDispositions.Plan × ReviewPublicationProgress.MultiPubState) →
    (Nat × ReviewBatchClosure.SealWindow × ReviewBatchDispositions.Plan × ReviewPublicationProgress.MultiPubState) → Prop
  | add (planID : Nat) (w0 : ReviewBatchClosure.SealWindow) (p0 : ReviewBatchDispositions.Plan)
      (sPubPre sPubPost : ReviewPublicationProgress.MultiPubState)
      (hAuth : AddMembersAuthorized planID w0 req sPubPre sPubPost)
      (hKernel : step ReviewPlan.M (fun _ => p0.closed.length) p0.state
        ⟨"addMembers", [boolV (decide (req.expectedPlanRev = w0.revision)),
          boolV req.active, boolV req.free, boolV req.inGroup,
          boolV req.sameLanguage, boolV req.candidateClear, boolV req.groupFree, boolV req.noUnplannedRuns]⟩ = some p0.state) :
      AuthorizedAddMembersStep batchCount req
        (planID, w0, p0, sPubPre)
        (planID, addMemberWindow w0 req.newMemberID batchCount, p0, sPubPost)

/-- Any accepted `AuthorizedAddMembersStep` forces exact plan ID, exact CAS match
(`req.expectedPlanRev = w0.revision`), and increments `revision` by 1. -/
theorem authorized_add_members_forces_cas {batchCount : Nat} {req : AddMembersRequest}
    {planID planID' : Nat} {w0 w1 : ReviewBatchClosure.SealWindow}
    {p0 p1 : ReviewBatchDispositions.Plan} {sPubPre sPubPost : ReviewPublicationProgress.MultiPubState}
    (hStep : AuthorizedAddMembersStep batchCount req (planID, w0, p0, sPubPre) (planID', w1, p1, sPubPost)) :
    req.planID = planID ∧ req.expectedPlanRev = w0.revision ∧
    w1.revision = w0.revision + 1 ∧ p1 = p0 ∧ planID' = planID := by
  cases hStep with
  | add _ _ _ _ _ hAuth hKernel =>
    by_cases hEq : req.expectedPlanRev = w0.revision
    · exact ⟨hAuth.1, hEq, rfl, rfl, rfl⟩
    · exfalso
      have hDec : decide (req.expectedPlanRev = w0.revision) = false := decide_eq_false hEq
      rw [hDec] at hKernel
      have hNone : step ReviewPlan.M (fun _ => p0.closed.length) p0.state
          ⟨"addMembers", [boolV false, boolV req.active, boolV req.free, boolV req.inGroup,
            boolV req.sameLanguage, boolV req.candidateClear, boolV req.groupFree, boolV req.noUnplannedRuns]⟩ = none :=
        (ReviewPlan.addMembers_refused ⟨rfl, rfl, by simp⟩).1
      rw [hNone] at hKernel; cases hKernel

/-- Direct negative control (`PMQA-003`): a stale `expectedPlanRev ≠ w0.revision`
is REFUSED by `AuthorizedAddMembersStep`. -/
theorem add_members_step_refused_stale_cas (batchCount : Nat) (req : AddMembersRequest)
    (planID : Nat) (w0 : ReviewBatchClosure.SealWindow) (p0 : ReviewBatchDispositions.Plan)
    (sPubPre : ReviewPublicationProgress.MultiPubState)
    (hStale : req.expectedPlanRev ≠ w0.revision) :
    ¬ ∃ planID' w1 p1 sPubPost,
      AuthorizedAddMembersStep batchCount req (planID, w0, p0, sPubPre) (planID', w1, p1, sPubPost) := by
  rintro ⟨_, _, _, _, hStep⟩
  exact hStale (authorized_add_members_forces_cas hStep).2.1

/-- Direct negative control (`PMQA-003`): a prepared publication confirmed for an
older request `reqOld` (different `planID`, `expectedPlanRev`, `newMemberID`,
`author`, OR `basis` — e.g., editing ONLY the `basis` after confirmation)
CANNOT authorize `reqNew` even when `reqNew` matches the window's CAS. -/
theorem add_members_step_refused_old_digest_with_new_request (batchCount : Nat)
    (reqOld reqNew : AddMembersRequest) (planID : Nat)
    (w0 : ReviewBatchClosure.SealWindow) (p0 : ReviewBatchDispositions.Plan)
    (sPubPre : ReviewPublicationProgress.MultiPubState) (mat : ReviewPublicationProgress.PreparedMaterial)
    (hMat : sPubPre.material = some mat)
    (hOldDigest : mat.materialDigest = addMembersPayloadDigest reqOld)
    (hChanged : reqOld.planID ≠ reqNew.planID ∨ reqOld.expectedPlanRev ≠ reqNew.expectedPlanRev ∨
      reqOld.newMemberID ≠ reqNew.newMemberID ∨ reqOld.author ≠ reqNew.author ∨
      reqOld.basis ≠ reqNew.basis) :
    ¬ ∃ planID' w1 p1 sPubPost,
      AuthorizedAddMembersStep batchCount reqNew (planID, w0, p0, sPubPre) (planID', w1, p1, sPubPost) := by
  rintro ⟨_, _, _, _, hStep⟩
  cases hStep with
  | add _ _ _ _ _ hAuth _ =>
    obtain ⟨_, _, _, _, _, _, mat', hMat', _, _, hDigNew, _, _⟩ := hAuth
    rw [hMat] at hMat'
    cases hMat'
    obtain ⟨hP, hR, hM, hA, hB⟩ := addMembersPayloadDigest_inj (hOldDigest.symm.trans hDigNew)
    rcases hChanged with h | h | h | h | h
    · exact h hP
    · exact h hR
    · exact h hM
    · exact h hA
    · exact h hB

/-- Direct negative control (`PMQA-003`, `internal/server/reviews.go:63-69`): an
already-published receipt (`sPub.status = 2`) CANNOT authorize a new plan write
— it may only replay its cached result without mutating `(w0, p0)`. -/
theorem add_members_step_refused_already_published_replay (batchCount : Nat) (req : AddMembersRequest)
    (planID : Nat) (w0 : ReviewBatchClosure.SealWindow) (p0 : ReviewBatchDispositions.Plan)
    (sPub : ReviewPublicationProgress.MultiPubState) (hPublished : sPub.status = 2) :
    ¬ ∃ planID' w1 p1 sPubPost,
      AuthorizedAddMembersStep batchCount req (planID, w0, p0, sPub) (planID', w1, p1, sPubPost) := by
  rintro ⟨_, _, _, _, hStep⟩
  cases hStep with
  | add _ _ _ _ _ hAuth _ =>
    have h1 := hAuth.2.2.2.1
    omega

/-- Direct negative control (`PMQA-003`): any request failing `AddMembersAuthorized`
(wrong planID, uncommitted, wrong operation/digest, or missing holder) is REFUSED. -/
theorem add_members_step_refused_unauthorized (batchCount : Nat) (req : AddMembersRequest)
    (planID : Nat) (w0 : ReviewBatchClosure.SealWindow) (p0 : ReviewBatchDispositions.Plan)
    (sPubPre : ReviewPublicationProgress.MultiPubState)
    (hUnauth : ∀ sPubPost, ¬ AddMembersAuthorized planID w0 req sPubPre sPubPost) :
    ¬ ∃ planID' w1 p1 sPubPost,
      AuthorizedAddMembersStep batchCount req (planID, w0, p0, sPubPre) (planID', w1, p1, sPubPost) := by
  rintro ⟨_, _, _, sPubPost, hStep⟩
  cases hStep with
  | add _ _ _ _ _ hAuth _ => exact hUnauth sPubPost hAuth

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
    (planID : Nat) (req : AddMembersRequest)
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
    (hReqPlan : req.planID = planID)
    (hReqProv : req.author ≠ 0 ∧ req.basis ≠ 0)
    (hReqOp : req.operation = mat.operation)
    (hReqDig : addMembersPayloadDigest req = mat.materialDigest)
    (hReqCas : req.expectedPlanRev = w0.revision)
    (hReqNew : req.newMemberID = newMember.id)
    (hReqFacts : req.active = true ∧ req.free = true ∧ req.inGroup = true ∧
      req.sameLanguage = true ∧ req.candidateClear = true ∧ req.groupFree = true ∧ req.noUnplannedRuns = true)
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
    ∃ sPubPre sPubPost final sealed bFinal,
      ReviewPublicationProgress.PubPath (ReviewPublicationProgress.initialPub world) sPubPre ∧
      sPubPre.status = 1 ∧ sPubPost.status = 2 ∧
      sPubPre.material = some mat ∧ sPubPost.material = some mat ∧
      ReviewPublicationProgress.PubStep sPubPost sPubPost ∧
      AuthorizedAddMembersStep rs.length req (planID, w0, p0, sPubPre) (planID, w1, p0, sPubPost) ∧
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
  obtain ⟨sPub, hPubPath, hPubSt, hPubMat, _⟩ :=
    ReviewPublicationProgress.multi_holder_publication_progress world clientID mat rosterDigest
      confOrder resultVal hValid hWorld hSub hCovers
  obtain ⟨sPubPre, sPubPost, hToPre, hPreSt, hComStep, hPostSt, hPreMatEq, hPostMatEq⟩ :=
    pubPath_has_prepared_commit hPubPath (by simp [ReviewPublicationProgress.initialPub]) hPubSt
  have hPreMat : sPubPre.material = some mat := hPreMatEq.trans hPubMat
  have hPostMat : sPubPost.material = some mat := hPostMatEq.trans hPubMat
  have hPostReplay : ReviewPublicationProgress.PubStep sPubPost sPubPost :=
    .replayPublish sPubPost mat mat.operation mat.materialDigest hPostMat (by
      rw [ReviewPublication.step_replayPublished]
      simp [ReviewPublicationProgress.projectMember, hPostSt])
  have hAuth : AddMembersAuthorized planID w0 req sPubPre sPubPost := by
    refine ⟨hReqPlan, hReqProv.1, hReqProv.2, hPreSt, hPostSt, hComStep, mat, hPreMat, hPostMat, hReqOp.symm, hReqDig.symm, ?_, ?_⟩
    · intro id hMem hNotEx
      obtain ⟨m, hInOld, hIdEq⟩ := hOldCovers id hMem hNotEx
      exact ⟨m, hSplit ▸ List.mem_append_left _ hInOld, hIdEq⟩
    · exact ⟨newMember, hSplit ▸ List.mem_append_right _ (List.mem_singleton.mpr rfl), hReqNew.symm⟩
  obtain ⟨hAct, hFree, hGrp, hLang, hCandidate, hGroupFree, hNoUnp⟩ := hReqFacts
  have hKernelAdd : step ReviewPlan.M (fun _ => p0.closed.length) p0.state
      ⟨"addMembers", [boolV (decide (req.expectedPlanRev = w0.revision)),
        boolV req.active, boolV req.free, boolV req.inGroup,
        boolV req.sameLanguage, boolV req.candidateClear, boolV req.groupFree, boolV req.noUnplannedRuns]⟩ = some p0.state := by
    rw [hReqCas, decide_eq_true rfl, hAct, hFree, hGrp, hLang, hCandidate, hGroupFree, hNoUnp]
    exact plan_addMembers_open p0 hOpen
  have hAuthStep : AuthorizedAddMembersStep rs.length req (planID, w0, p0, sPubPre) (planID, w1, p0, sPubPost) := by
    have hEqW : addMemberWindow w0 req.newMemberID rs.length = w1 := by rw [hReqNew]
    rw [← hEqW]
    exact .add planID w0 p0 sPubPre sPubPost hAuth hKernelAdd
  obtain ⟨final, hSteps, sealed, hFinishSeal, hRes, bFinal, hDelPath, hDelOut⟩ :=
    ReviewedDelivery.finish w1 cycle hHist hInp p1 (by simp [p1, hCount]) (by simp [p1])
      hClosed1 (by simpa [p1, hClosed1, ← hClosed0] using hRep) hDebts
      (fun _ => hCanSeal) rows pages o hTarget hRoster hVersions hWithdrawn
      (by simpa [p1, hCount] using hStanding) hLive hFrozen hOrd
  exact ⟨hRef0, hRef1, hUnass1, hAppStep, hCanSeal,
    sPubPre, sPubPost, final, sealed, bFinal, hToPre, hPreSt, hPostSt, hPreMat, hPostMat, hPostReplay,
    hAuthStep, hSteps, hFinishSeal, hRes, hDelPath, hDelOut⟩

/-! ### Negative-control refusal theorems for `add_members` -/

theorem add_members_refused_sealed (p : Params) (s : State) (vs : List Val)
    (hs : lookup "sealed" s = some (boolV true)) :
    step ReviewPlan.M p s ⟨"addMembers", vs⟩ = none :=
  ReviewPlan.sealed_addMembers hs

theorem add_members_refused_seven_facts (p : Params) (s : State) (v1 v2 v3 v4 v5 v6 v7 : Val) :
    step ReviewPlan.M p s ⟨"addMembers", [v1, boolV false, v2, v3, v4, v5, v6, v7]⟩ = none ∧
    step ReviewPlan.M p s ⟨"addMembers", [v1, v2, boolV false, v3, v4, v5, v6, v7]⟩ = none ∧
    step ReviewPlan.M p s ⟨"addMembers", [v1, v2, v3, boolV false, v4, v5, v6, v7]⟩ = none ∧
    step ReviewPlan.M p s ⟨"addMembers", [v1, v2, v3, v4, boolV false, v5, v6, v7]⟩ = none ∧
    step ReviewPlan.M p s ⟨"addMembers", [v1, v2, v3, v4, v5, boolV false, v6, v7]⟩ = none ∧
    step ReviewPlan.M p s ⟨"addMembers", [v1, v2, v3, v4, v5, v6, boolV false, v7]⟩ = none ∧
    step ReviewPlan.M p s ⟨"addMembers", [v1, v2, v3, v4, v5, v6, v7, boolV false]⟩ = none :=
  ⟨(ReviewPlan.addMembers_refused ⟨rfl, rfl, by simp⟩).1,
   (ReviewPlan.addMembers_refused ⟨rfl, rfl, by simp⟩).1,
   (ReviewPlan.addMembers_refused ⟨rfl, rfl, by simp⟩).1,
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

/-- Non-vacuous unified witness for version-bound `add_members` (`PMQA-003`):
proves ALL THREE refusals on concrete requests whose payload digests are derived
directly from `(planID, expectedPlanRev, newMemberID)`:
1. `reqStale` (`expectedPlanRev = 0`) is refused by CAS on `w0` (`revision = 1`);
2. ANY prepared publication confirmed for `reqStale`'s derived digest CANNOT
   authorize the edited request `reqOk` (`expectedPlanRev = 1`);
3. An already-published receipt (`status = 2`) CANNOT authorize a fresh write
   (only read-only replay `PubStep sPubPost sPubPost`);
and proves the full positive path through `PubPath`, `AuthorizedAddMembersStep`,
post-add/pre-batch seal refusal, `append`, derived `CanSeal`, and `ReviewedDelivery.finish`. -/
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
    let reqStale : AddMembersRequest := ⟨7, 1, 0, 1, 10, 20, true, true, true, true, true, true, true⟩
    let reqOk : AddMembersRequest := ⟨7, 1, 1, 1, 10, 20, true, true, true, true, true, true, true⟩
    let reqBasisEdited : AddMembersRequest := ⟨7, 1, 1, 1, 10, 21, true, true, true, true, true, true, true⟩
    let m0 : RosterAssembly.VersionedMember := ⟨0, 2, 1⟩
    let m1 : RosterAssembly.VersionedMember := ⟨1, 2, 1⟩
    let matStale : ReviewPublicationProgress.PreparedMaterial :=
      ⟨1, 7, addMembersPayloadDigest reqStale, [m0, m1]⟩
    addMembersPayloadDigest reqStale ≠ addMembersPayloadDigest reqOk ∧
    addMembersPayloadDigest reqOk ≠ addMembersPayloadDigest reqBasisEdited ∧
    (∀ sPubPre, ¬ ∃ pid' w' p' sPubPost, AuthorizedAddMembersStep 1 reqStale (1, w0, p0, sPubPre) (pid', w', p', sPubPost)) ∧
    (∀ sPubOld, sPubOld.material = some matStale →
      ¬ ∃ pid' w' p' sPubPost, AuthorizedAddMembersStep 1 reqOk (1, w0, p0, sPubOld) (pid', w', p', sPubPost)) ∧
    (¬ ReviewBatchClosure.CanSeal w0 ∧ ReviewBatchClosure.finishSeal p0 w0 = none) ∧
    (¬ ReviewBatchClosure.CanSeal w1 ∧ ReviewBatchClosure.finishSeal p0 w1 = none) ∧
    (∃ sPubPre sPubPost final sealed bFinal,
      AuthorizedAddMembersStep 1 reqOk (1, w0, p0, sPubPre) (1, w1, p0, sPubPost) ∧
      (¬ ∃ pid' w' p' sPub2, AuthorizedAddMembersStep 1 reqBasisEdited (1, w0, p0, sPubPre) (pid', w', p', sPub2)) ∧
      (¬ ∃ pid' w' p' sPub2, AuthorizedAddMembersStep 1 reqOk (1, w0, p0, sPubPost) (pid', w', p', sPub2)) ∧
      ReviewPublicationProgress.PubStep sPubPost sPubPost ∧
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
  let reqStale : AddMembersRequest := ⟨7, 1, 0, 1, 10, 20, true, true, true, true, true, true, true⟩
  let reqOk : AddMembersRequest := ⟨7, 1, 1, 1, 10, 20, true, true, true, true, true, true, true⟩
  let reqBasisEdited : AddMembersRequest := ⟨7, 1, 1, 1, 10, 21, true, true, true, true, true, true, true⟩
  let m0 : RosterAssembly.VersionedMember := ⟨0, 2, 1⟩
  let m1 : RosterAssembly.VersionedMember := ⟨1, 2, 1⟩
  let matStale : ReviewPublicationProgress.PreparedMaterial :=
    ⟨1, 7, addMembersPayloadDigest reqStale, [m0, m1]⟩
  let mat : ReviewPublicationProgress.PreparedMaterial :=
    ⟨2, 7, addMembersPayloadDigest reqOk, [m0, m1]⟩
  let world : Nat → ReviewPublicationProgress.CardState :=
    fun id => ⟨2, ⟨true, 2, 1, true⟩, 10, id + 1⟩
  let snap : ReviewedDelivery.DeliverySnapshot :=
    JointReviewProgress.snapshotFromRecord ⟨0, "ex", 1, 2, sha1⟩ []
  let rows : List ReviewedDelivery.SourceRow := [⟨m0, .inr snap⟩, ⟨m1, .inr snap⟩]
  let page : UploadPage := ⟨[(m0, .deliver), (m1, .deliver)], [], by decide⟩
  let o : ReviewedDelivery.Observation := ⟨sha1, fun _ => 2, fun _ => 1⟩
  have hDigNe : addMembersPayloadDigest reqStale ≠ addMembersPayloadDigest reqOk :=
    fun h => by have := (addMembersPayloadDigest_inj h).2.1; simp [reqStale, reqOk] at this
  have hBasisNe : addMembersPayloadDigest reqOk ≠ addMembersPayloadDigest reqBasisEdited :=
    fun h => by have := (addMembersPayloadDigest_inj h).2.2.2.2; simp [reqOk, reqBasisEdited] at this
  have hStaleRef : ∀ sPubPre, ¬ ∃ pid' w' p' sPubPost,
      AuthorizedAddMembersStep 1 reqStale (1, w0, p0, sPubPre) (pid', w', p', sPubPost) :=
    fun sPubPre => add_members_step_refused_stale_cas 1 reqStale 1 w0 p0 sPubPre (by decide)
  have hOldDigRef : ∀ sPubOld, sPubOld.material = some matStale →
      ¬ ∃ pid' w' p' sPubPost, AuthorizedAddMembersStep 1 reqOk (1, w0, p0, sPubOld) (pid', w', p', sPubPost) :=
    fun sPubOld hM => add_members_step_refused_old_digest_with_new_request 1 reqStale reqOk 1 w0 p0
      sPubOld matStale hM rfl (Or.inr (Or.inl (by decide)))
  have hHist : ReviewBatchSchedule.History w0.excluded [s0] :=
    .cons .root (by decide) (by decide) (by decide)
  have hInp : ReviewBatchSchedule.Inputs w0.excluded [s0] [.close e1] :=
    .close (by decide) (by decide) (by decide)
      ⟨(fun _ h => by cases h), (fun _ h => by cases h), (fun _ h => by cases h), rfl, rfl,
       (fun _ h => by simp [e1, ReviewBatchClosure.Batch.required, reqs] at h), rfl⟩
      (fun _ _ => rfl) .nil
  obtain ⟨hRef0, hRef1, _, _, hCanSeal, sPubPre, sPubPost, final, sealed, bFinal,
      _, _, hPostSt, hPreMat, _, hPostReplay, hAuthStep, hSteps, hFin, _, hDelP, hDelO⟩ :=
    add_members_then_batch_seal_reaches_done world 10 mat [m0] m1 (fun _ _ _ _ => 5) [m0, m1] 42 1 reqOk
      rfl ⟨by decide, by decide, fun m hm => by
        simp only [mat, List.mem_cons, List.not_mem_nil, or_false] at hm
        rcases hm with rfl | rfl <;> exact ⟨by decide, by decide⟩⟩
      (fun m hm => by
        simp only [mat, List.mem_cons, List.not_mem_nil, or_false] at hm
        rcases hm with rfl | rfl <;> exact ⟨rfl, rfl, by decide⟩)
      (fun _ h => h) (fun _ h => h) p0 [s0] e1 w0 (fun _ => "c") rows [page] o
      (fun id hId _ => by simp only [w0, List.mem_singleton] at hId; subst hId; exact ⟨m0, by simp, rfl⟩)
      rfl ⟨by decide, by decide⟩ rfl rfl rfl rfl ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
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
  have hBasisEditRef :=
    add_members_step_refused_old_digest_with_new_request 1 reqOk reqBasisEdited 1 w0 p0
      sPubPre mat hPreMat rfl (Or.inr (Or.inr (Or.inr (Or.inr (by decide)))))
  have hNoReplayWrite :=
    add_members_step_refused_already_published_replay 1 reqOk 1 w0 p0 sPubPost hPostSt
  exact ⟨hDigNe, hBasisNe, hStaleRef, hOldDigRef, hRef0, hRef1,
    sPubPre, sPubPost, final, sealed, bFinal, hAuthStep, hBasisEditRef, hNoReplayWrite, hPostReplay,
    rfl, hCanSeal, hSteps, hFin, hDelP, hDelO⟩

def auditedAddMembers : List Lean.Name := [
  ``pairNat_inj,
  ``addMembersPayloadDigest_inj,
  ``uncovered_peer_refuses_seal,
  ``unassigned_member_refuses_seal,
  ``authorized_add_members_forces_cas,
  ``add_members_step_refused_stale_cas,
  ``add_members_step_refused_old_digest_with_new_request,
  ``add_members_step_refused_already_published_replay,
  ``add_members_step_refused_unauthorized,
  ``unassigned_new_member_refuses_done,
  ``add_members_obligation_refuses_before_batch_completes_after,
  ``add_members_then_batch_seal_reaches_done,
  ``add_members_refused_sealed,
  ``add_members_refused_seven_facts,
  ``add_members_refused_missing_new_holder_confirmation,
  ``witness_add_members_authorized_and_stale_cas_refused
]

end KanderFormal.Proofs.DynamicRosterProgress
