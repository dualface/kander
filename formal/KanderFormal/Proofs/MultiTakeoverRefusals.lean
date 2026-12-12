import KanderFormal.Proofs.MultiTakeoverWitnesses

/-! Direct system-level negative-control refusal theorems (`MultiTakeoverStep`
blocking across all 9 production kernels, stale target push/confirm after target
takeover, post-reservation withdrawal receipt exclusion, and unauthorized archive
record refusal), plus the `audited` theorem registry for `formal/Audit.lean`. -/
namespace KanderFormal.Proofs.MultiTakeoverProgress

open KanderFormal Machines WorkflowProgress WorkflowRecords MultiTakeoverModel

private theorem single_getElem? {α : Type _} {x y : α} {idx : Nat}
    (h : [x][idx]? = some y) : idx = 0 ∧ y = x := by
  cases idx with
  | zero => simp at h; exact ⟨rfl, h.symm⟩
  | succ _ => simp at h

/-- Negative control 1 (system-level): an active member claim (`st = 2, live = true`)
cannot be preempted by any non-self takeover or audit in `MultiTakeoverStep`:
`ServerClaim.takeover` returns `none` for every non-self attempt, and every
non-restart `MultiTakeoverStep` leaves `claim.gen = 1`. -/
theorem refuse_preempt_active_member_claim :
    let m : MemberSlot := readySlot 1 .deliver
    let s : MultiState := { initialState witnessBounds [.deliver] 1 with members := [m] }
    (∀ expected g tg restart, (restart = false ∨ g ≠ 1 ∨ tg ≠ 1) →
      step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"takeover", [natV expected, boolV true, boolV restart, natV g, natV tg]⟩ = none) ∧
    (∀ s', MultiTakeoverStep s s' →
      s' ≠ { s with members := setSlot s.members 0 { m with claim := ⟨true, 2, 2, true⟩, cycleBound := false } } →
      s' ≠ { s with members := setSlot s.members 0 { m with card := ⟨2, true, 0, false⟩, claim := ⟨true, 2, 2, true⟩, cycleBound := false } } →
      ∀ m', s'.members[0]? = some m' → m'.claim.gen = 1) := by
  intro m s
  constructor
  · intro expected g tg restart hNonSelf
    rw [ServerClaim.step_takeover]
    rcases hNonSelf with rfl | hg | htg
    · simp [s, initialState, witnessBounds, MultiBounds.claimParams, m, readySlot, reviewSlot, ServerClaim.Valid]
    · simp [s, initialState, witnessBounds, MultiBounds.claimParams, m, readySlot, reviewSlot, ServerClaim.Valid, ServerClaim.Holder, hg]
    · simp [s, initialState, witnessBounds, MultiBounds.claimParams, m, readySlot, reviewSlot, ServerClaim.Valid, ServerClaim.Holder, htg]
  · intro s' hStep hNoSelfTk hNoSelfRc m' hGet'
    cases hStep with
    | advanceToTodo hGet h0 _ =>
      obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at h0
    | claimMember hGet h1 _ _ =>
      obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at h1
    | submitMember _ _ hGet h2 _ _ _ _ _ _ =>
      obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at h2
    | republishMember _ _ hGet _ _ _ _ _ _ _ | prepareWrap hGet _ _ _ _ _ =>
      obtain ⟨rfl, rfl⟩ := single_getElem? hGet
      simp [s, setSlot] at hGet'; subst hGet'; rfl
    | archiveCancelMember _ hGet hCan _ _ _ _ _ | withdrawAfterReserve _ hGet hCan _ _ _ _ _ _ _ =>
      obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at hCan
    | expireMember hGet hExp =>
      obtain ⟨rfl, rfl⟩ := single_getElem? hGet
      rw [ServerClaim.step_expire] at hExp
      split at hExp
      · have hEq := ServerClaim.enc_inj (Option.some.inj hExp); subst hEq
        simp [s, setSlot] at hGet'; subst hGet'; rfl
      · cases hExp
    | renewMember _ _ hGet hRen =>
      obtain ⟨rfl, rfl⟩ := single_getElem? hGet
      rw [ServerClaim.step_renew] at hRen
      split at hRen
      · have hEq := ServerClaim.enc_inj (Option.some.inj hRen); subst hEq
        simp [s, setSlot] at hGet'; subst hGet'; rfl
      · cases hRen
    | releaseMember _ _ hGet hRel =>
      obtain ⟨rfl, rfl⟩ := single_getElem? hGet
      rw [ServerClaim.step_release] at hRel
      split at hRel
      · have hEq := ServerClaim.enc_inj (Option.some.inj hRel); subst hEq
        simp [s, setSlot] at hGet'; subst hGet'; rfl
      · cases hRel
    | auditMember _ hGet hAud =>
      obtain ⟨rfl, rfl⟩ := single_getElem? hGet
      rw [ServerClaim.step_audit] at hAud
      simp [s, initialState, witnessBounds, MultiBounds.claimParams, m, readySlot, reviewSlot, ServerClaim.Valid] at hAud
    | takeoverMember _ _ _ _ hGet hTk =>
      obtain ⟨rfl, rfl⟩ := single_getElem? hGet
      rw [ServerClaim.step_takeover] at hTk
      split at hTk
      · have hEq := ServerClaim.enc_inj (Option.some.inj hTk); subst hEq
        exact absurd rfl hNoSelfTk
      · cases hTk
    | reclaimMember _ _ _ _ hGet _ hMv hTk =>
      obtain ⟨rfl, rfl⟩ := single_getElem? hGet
      rw [CardLifecycle.step_move] at hMv
      split at hMv
      · have hEqC := CardLifecycle.enc_inj (Option.some.inj hMv); subst hEqC
        rw [ServerClaim.step_takeover] at hTk
        split at hTk
        · have hEq := ServerClaim.enc_inj (Option.some.inj hTk); subst hEq
          have hEx : CardLifecycle.excludedAfter ⟨3, true, 0, false⟩ 2 true = false := by decide
          exact absurd (by simp [m, readySlot, reviewSlot, hEx]) hNoSelfRc
        · cases hTk
      · cases hMv
    | endWrap _ _ hGet _ | acceptWrap _ _ hGet _ _ _ _ =>
      obtain ⟨rfl, rfl⟩ := single_getElem? hGet
      simp [s, setSlot] at hGet'; subst hGet'; rfl
    | finishMember _ _ _ hGet h2 _ _ _ _ _ _ _ _ _ =>
      obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at h2
    | confirmTarget _ _ _ _ _ _ _ _ hC =>
      rw [ServerIntegration.step_confirm] at hC
      simp [s, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner] at hC
    | _ => simp [s] at hGet'; subst hGet'; rfl

/-- Negative control 2: an active coordinator lease (`st = 1, live = true`) cannot be preempted. -/
theorem refuse_preempt_active_coord_lease :
    let s : MultiState := { initialState witnessBounds [.deliver] 1 with coord := ⟨1, 1, true⟩ }
    ∀ s', MultiTakeoverStep s s' → s'.coord.gen = 1 := by
  intro s s' hStep
  cases hStep with
  | claimCoord _ _ _ hCl =>
    rw [ServerGroupLease.step_claim] at hCl
    simp [s, initialState, witnessBounds, MultiBounds.coordParams, ServerGroupLease.Valid] at hCl
  | renewCoord _ _ hRen =>
    rw [ServerGroupLease.step_renew] at hRen
    split at hRen
    · have hEq := ServerGroupLease.enc_inj (Option.some.inj hRen); subst hEq; rfl
    · cases hRen
  | expireCoord hExp =>
    rw [ServerGroupLease.step_expire] at hExp
    simp [s] at hExp
    have hEq := ServerGroupLease.enc_inj hExp; subst hEq; rfl
  | stopCoord _ _ hObs =>
    rw [ServerGroupLease.step_observe] at hObs
    split at hObs
    · have hEq := ServerGroupLease.enc_inj (Option.some.inj hObs); subst hEq; rfl
    · cases hObs
  | releaseCoord _ _ hRel =>
    rw [ServerGroupLease.step_release] at hRel
    split at hRel
    · have hEq := ServerGroupLease.enc_inj (Option.some.inj hRel); subst hEq; rfl
    · cases hRel
  | _ => rfl

/-- Negative control 3: an active target integration (`st = 1, live = true`) cannot be preempted. -/
theorem refuse_preempt_active_target_exec :
    let it : ServerIntegration.It := ⟨1, 1, 1, true, 1, 3, false, 1, false⟩
    let s : MultiState := { initialState witnessBounds [.deliver] 1 with
      review := .reviewed, coord := ⟨1, 1, true⟩, target := it }
    ∀ s', MultiTakeoverStep s s' → s'.target.gen = 1 := by
  intro it s s' hStep
  cases hStep with
  | reserveDirect _ _ _ _ _ _ _ _ _ _ _ _ _ hCT =>
    rw [ServerIntegration.step_claim] at hCT
    simp [s, it, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Valid] at hCT
  | reserveFromUpload _ _ _ _ _ _ _ hU _ _ _ _ _ _ _ _ _ _ => simp [s, initialState] at hU
  | renewTarget _ _ _ _ hRen =>
    rw [ServerIntegration.step_renew] at hRen
    split at hRen
    · have hEq := ServerIntegration.enc_inj (Option.some.inj hRen); subst hEq; rfl
    · cases hRen
  | recordPushIntent _ _ _ _ _ _ _ hP =>
    rw [ServerIntegration.step_pushing] at hP
    split at hP
    · have hEq := ServerIntegration.enc_inj (Option.some.inj hP); subst hEq; rfl
    · cases hP
  | confirmTarget _ _ _ _ _ _ _ _ hC =>
    rw [ServerIntegration.step_confirm] at hC
    split at hC
    · have hEq := ServerIntegration.enc_inj (Option.some.inj hC); subst hEq; rfl
    · cases hC
  | expireTarget hE =>
    rw [ServerIntegration.step_expire] at hE; simp [s, it] at hE
    have hEq := ServerIntegration.enc_inj hE; subst hEq; rfl
  | releaseTarget _ _ _ _ _ hR =>
    rw [ServerIntegration.step_release] at hR
    split at hR
    · have hEq := ServerIntegration.enc_inj (Option.some.inj hR); subst hEq; rfl
    · cases hR
  | _ => rfl

/-- Negative control 4: a lapsed/stale coordinator (`coord.st = 2`) cannot confirm target integration. -/
theorem refuse_stale_coord_confirm :
    let it : ServerIntegration.It := ⟨1, 1, 2, true, 2, 3, false, 1, true⟩
    let s : MultiState := { initialState witnessBounds [.deliver] 1 with
      review := .reviewed, coord := ⟨2, 1, true⟩, target := it, remote := ⟨1, true, 1⟩ }
    ∀ s', MultiTakeoverStep s s' → s'.target.ph ≠ 3 ∧ s'.committedExecs 1 = none := by
  intro it s s' hStep
  cases hStep with
  | confirmTarget _ _ _ _ _ _ hCoord _ _ =>
    rw [ServerGroupLease.step_standing] at hCoord
    simp [s, initialState, witnessBounds, MultiBounds.coordParams, ServerGroupLease.Standing] at hCoord
  | reserveDirect _ _ _ _ _ _ _ _ _ _ _ hCoord _ _ =>
    rw [ServerGroupLease.step_standing] at hCoord
    simp [s, initialState, witnessBounds, MultiBounds.coordParams, ServerGroupLease.Standing] at hCoord
  | reserveFromUpload _ _ _ _ _ _ _ hU _ _ _ _ _ _ _ _ _ _ => simp [s, initialState] at hU
  | renewTarget _ _ _ hCoord _ =>
    rw [ServerGroupLease.step_standing] at hCoord
    simp [s, initialState, witnessBounds, MultiBounds.coordParams, ServerGroupLease.Standing] at hCoord
  | recordPushIntent _ _ _ _ _ hCoord _ _ =>
    rw [ServerGroupLease.step_standing] at hCoord
    simp [s, initialState, witnessBounds, MultiBounds.coordParams, ServerGroupLease.Standing] at hCoord
  | expireTarget hE =>
    rw [ServerIntegration.step_expire] at hE; simp [s, it] at hE
    have hEq := ServerIntegration.enc_inj hE; subst hEq; exact ⟨by decide, rfl⟩
  | releaseTarget _ _ _ _ _ hR =>
    rw [ServerIntegration.step_release] at hR
    split at hR
    · have hEq := ServerIntegration.enc_inj (Option.some.inj hR); subst hEq; exact ⟨by decide, rfl⟩
    · cases hR
  | _ => exact ⟨by simp [s, it], rfl⟩

/-- Positive witness for post-reservation withdrawal excluded at SAME-generation
confirmation (`PMQA-005`): starting from `initialState witnessBounds goals4 1`,
target `gen 1` reserves with `w4_s6w.reservedMembers 3 = some 1`, member #2 (task 3)
withdraws mid-push via `withdrawAfterReserve`, and **SAME target `gen 1`** executes
`applyCurrentPush` and `confirmTarget`, producing `committedExecs 1 = some ce`
with `ce.memberGens 3 = none`, all three live contributors confirmed
(`ce.memberGens 1 = some 2`, `2 = some 2`, `4 = some 1`), and zero receipt on task 3. -/
def w4_s6w_pushed : MultiState :=
  { w4_s6w with inFlightPushes := [⟨1, 3, 0, 1, true⟩], remote := ⟨1, true, 1⟩ }

theorem w4_s6w_pushed_reachable :
    Path MultiTakeoverStep (initialState witnessBounds goals4 1) w4_s6w_pushed ∧
    w4_s6w_pushed.reservedMembers 3 = some 1 := by
  have hGuard : step ServerIntegration.M w4_s6w.bounds.targetParams (ServerIntegration.enc w4_s6w.target)
      ⟨"guard", [boolV true, natV 1, natV 1, boolV true, boolV true, natV 3,
        boolV true, boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc w4_s6w.target) := by
    rw [ServerIntegration.step_guard]
    simp [w4_s6w, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner, ServerIntegration.Actor]
  have hPush : MultiTakeoverStep w4_s6w w4_s6w_pushed :=
    .applyCurrentPush (idx := 0) (att := ⟨1, 3, 0, 1, false⟩) rfl rfl
      (coord_stand_eq (s := w4_s6w) rfl (by decide)) hGuard
  exact ⟨w4_s6w_reachable.1.append (.cons hPush (.nil _)), w4_s6w_reachable.2⟩

theorem multi_takeover_post_reserve_withdraw_same_gen_confirm_witness :
    ∃ sConf : MultiState, ∃ ce : CommittedExec,
      Path MultiTakeoverStep (initialState witnessBounds goals4 1) w4_s6w_pushed ∧
      MultiTakeoverStep w4_s6w_pushed sConf ∧
      w4_s6w_pushed.target.gen = 1 ∧
      w4_s6w_pushed.reservedMembers 3 = some 1 ∧
      sConf.committedExecs 1 = some ce ∧
      ce.memberGens 1 = some 2 ∧
      ce.memberGens 2 = some 2 ∧
      ce.memberGens 3 = none ∧
      ce.memberGens 4 = some 1 ∧
      (∀ m, sConf.members[2]? = some m → m.card.col = 5 ∧ m.receiptGen = none ∧ m.receiptMemberGen = none) := by
  let it1c : ServerIntegration.It := ⟨3, 1, 3, false, 3, 3, false, 3, true⟩
  let conf1 := confirmMemberMap w4_s6w_pushed.reservedMembers w4_s6w_pushed.members
  let sConf : MultiState := { w4_s6w_pushed with
    target := it1c
    committedExecs := fun k => if k == 1 then some ⟨it1c, conf1⟩ else w4_s6w_pushed.committedExecs k
    members := attachReceipts 1 conf1 w4_s6w_pushed.members }
  have hConf : MultiTakeoverStep w4_s6w_pushed sConf :=
    target_confirm_step (s := w4_s6w_pushed) rfl rfl (by decide) rfl rfl (.inr rfl)
      (by decide) (by decide) (by decide)
  have hSt0 : standingReviewSlot w4M0 = true := by
    unfold standingReviewSlot w4M0 reviewSlot
    simp only [beq_self_eq_true, Bool.not_false, Option.isNone_none, Bool.and_true, Bool.true_and]
    have h1 : memberAccepts "contributorStanding" [true, true] = true := by decide
    have h2 : memberAccepts "publication" [true, false, true, true, true] = true := by decide
    simp [h1, h2]
  have hSt1 : standingReviewSlot w4M1 = true := by
    unfold standingReviewSlot w4M1 reviewSlot
    simp only [beq_self_eq_true, Bool.not_false, Option.isNone_none, Bool.and_true, Bool.true_and]
    have h1 : memberAccepts "contributorStanding" [true, true] = true := by decide
    have h2 : memberAccepts "publication" [true, false, true, true, true] = true := by decide
    simp [h1, h2]
  have hSt3 : standingReviewSlot (reviewSlot 4 .deliver) = true := standingReviewSlot_reviewSlot 4 .deliver
  have hSt2F : standingReviewSlot w4M2w = false := standingReviewSlot_false_of_col5 rfl
  have hRes1 : rosterMemberMap w4MembersPre 1 = some 2 := by
    unfold rosterMemberMap
    have hF : w4MembersPre.find? (fun m => m.taskID == 1) = some w4M0 := by
      simp [w4MembersPre, w4M0, reviewSlot]
    rw [hF]; dsimp only; rw [hSt0]; rfl
  have hRes2 : rosterMemberMap w4MembersPre 2 = some 2 := by
    unfold rosterMemberMap
    have hF : w4MembersPre.find? (fun m => m.taskID == 2) = some w4M1 := by
      simp [w4MembersPre, w4M0, w4M1, reviewSlot]
    rw [hF]; dsimp only; rw [hSt1]; rfl
  have hRes4 : rosterMemberMap w4MembersPre 4 = some 1 := by
    unfold rosterMemberMap
    have hF : w4MembersPre.find? (fun m => m.taskID == 4) = some (reviewSlot 4 .deliver) := by
      simp [w4MembersPre, w4M0, w4M1, reviewSlot]
    rw [hF]; dsimp only; rw [hSt3]; rfl
  have hC1 : conf1 1 = some 2 := by
    unfold conf1 confirmMemberMap
    have hF : w4_s6w_pushed.members.find? (fun m => m.taskID == 1) = some w4M0 := by
      simp [w4_s6w_pushed, w4_s6w, w4MembersPost, w4M0, reviewSlot]
    rw [hF]; dsimp only; rw [hSt0]; simp [w4_s6w_pushed, w4_s6w, hRes1, w4M0]
  have hC2 : conf1 2 = some 2 := by
    unfold conf1 confirmMemberMap
    have hF : w4_s6w_pushed.members.find? (fun m => m.taskID == 2) = some w4M1 := by
      simp [w4_s6w_pushed, w4_s6w, w4MembersPost, w4M0, w4M1, reviewSlot]
    rw [hF]; dsimp only; rw [hSt1]; simp [w4_s6w_pushed, w4_s6w, hRes2, w4M1]
  have hC3 : conf1 3 = none := by
    unfold conf1 confirmMemberMap
    have hF : w4_s6w_pushed.members.find? (fun m => m.taskID == 3) = some w4M2w := by
      simp [w4_s6w_pushed, w4_s6w, w4MembersPost, w4M0, w4M1, w4M2w, reviewSlot]
    rw [hF]; dsimp only; rw [hSt2F]; rfl
  have hC4 : conf1 4 = some 1 := by
    unfold conf1 confirmMemberMap
    have hF : w4_s6w_pushed.members.find? (fun m => m.taskID == 4) = some (reviewSlot 4 .deliver) := by
      simp [w4_s6w_pushed, w4_s6w, w4MembersPost, w4M0, w4M1, w4M2w, reviewSlot]
    rw [hF]; dsimp only; rw [hSt3]; simp [w4_s6w_pushed, w4_s6w, hRes4, reviewSlot]
  refine ⟨sConf, ⟨it1c, conf1⟩, w4_s6w_pushed_reachable.1, hConf, rfl, w4_s6w_pushed_reachable.2,
    rfl, hC1, hC2, hC3, hC4, ?_⟩
  intro m hm
  simp only [sConf, attachReceipts, w4_s6w_pushed, w4_s6w, w4MembersPost, List.map_cons,
    List.getElem?_cons_succ, List.getElem?_cons_zero, Option.some.injEq] at hm
  rw [hSt2F] at hm; simp only [Bool.false_and, Bool.false_eq_true, ↓reduceIte] at hm
  subst hm; exact ⟨rfl, rfl, rfl⟩

/-- Negative control 5 (system-level on reachable state `w4_s8a`): after two consecutive
target takeovers (`gen 1 → 2 → 3`) with `remote = ⟨0, false, 0⟩` (NOT yet advanced!) and
stale gen-1 and gen-2 in-flight pushes still queued:
1. `ServerIntegration.guard` and `confirm` both refuse stale `g = 1`;
2. NO `MultiTakeoverStep` from reachable `w4_s8a` can execute `applyCurrentPush`
   for gen-1 or gen-2 (guard fenced!) or create `committedExecs 1 = some _` or
   `committedExecs 2 = some _`. -/
theorem refuse_stale_target_gen_confirm :
    Path MultiTakeoverStep (initialState witnessBounds goals4 1) w4_s8a ∧
    w4_s8a.remote = ⟨0, false, 0⟩ ∧
    (step ServerIntegration.M w4_s8a.bounds.targetParams (ServerIntegration.enc w4_s8a.target)
      ⟨"guard", [boolV true, natV 1, natV 1, boolV true, boolV true, natV 3,
        boolV true, boolV true, boolV true, boolV true]⟩ = none) ∧
    (step ServerIntegration.M w4_s8a.bounds.targetParams (ServerIntegration.enc w4_s8a.target)
      ⟨"confirm", [boolV true, natV 1, natV 1, boolV true, boolV true, natV 3, boolV true, boolV true,
        natV 5, boolV true, boolV true, boolV true, boolV true]⟩ = none) ∧
    (∀ s', MultiTakeoverStep w4_s8a s' →
      s'.committedExecs 1 = none ∧ s'.committedExecs 2 = none ∧
      (∀ (idx : Nat) (att : InFlightAttempt), w4_s8a.inFlightPushes[idx]? = some att →
        step ServerIntegration.M w4_s8a.bounds.targetParams (ServerIntegration.enc w4_s8a.target)
          ⟨"guard", [boolV true, natV att.execGen, natV att.execGen, boolV true, boolV true,
            natV att.authGen, boolV true, boolV true, boolV true, boolV true]⟩ = none)) := by
  have hFencedAll : ∀ (idx : Nat) (att : InFlightAttempt), w4_s8a.inFlightPushes[idx]? = some att →
      step ServerIntegration.M w4_s8a.bounds.targetParams (ServerIntegration.enc w4_s8a.target)
        ⟨"guard", [boolV true, natV att.execGen, natV att.execGen, boolV true, boolV true,
          natV att.authGen, boolV true, boolV true, boolV true, boolV true]⟩ = none := by
    intro idx att hGet
    match idx with
    | 0 =>
      simp [w4_s8a, w4_s7e] at hGet; subst hGet
      rw [ServerIntegration.step_guard]
      simp [w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner]
    | 1 =>
      simp [w4_s8a, w4_s7e] at hGet; subst hGet
      rw [ServerIntegration.step_guard]
      simp [w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner]
    | _ + 2 => simp [w4_s8a, w4_s7e] at hGet
  refine ⟨w4_s8a_reachable, rfl, hFencedAll 0 _ rfl, ?_, ?_⟩
  · rw [ServerIntegration.step_confirm]
    simp [w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner]
  · intro s' hStep
    cases hStep with
    | confirmTarget _ _ _ _ _ hRem _ _ _ => simp [w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, initialState] at hRem
    | _ => exact ⟨rfl, rfl, hFencedAll⟩

/-- Negative control 6: after a member holder takeover (`claim.gen = 2` while receipt records `memberGen = 1`),
no `MultiTakeoverStep` can prepare wrap or finish the member without re-integration. -/
theorem refuse_stale_member_receipt_finish :
    let itC : ServerIntegration.It := ⟨3, 1, 3, false, 3, 3, false, 1, true⟩
    let m : MemberSlot := { readySlot 1 .deliver with
      claim := ⟨true, 2, 2, true⟩, delivery := ⟨1, 2, 3, 1, true⟩, cardRev := 3,
      receiptGen := some 1, receiptMemberGen := some 1 }
    let s : MultiState := { initialState witnessBounds [.deliver] 1 with
      members := [m], review := .reviewed, coord := ⟨1, 1, true⟩, target := itC,
      committedExecs := fun k => if k == 1 then some ⟨itC, fun id => if id == 1 then some 1 else none⟩ else none,
      remote := ⟨1, true, 1⟩ }
    ∀ s', MultiTakeoverStep s s' → ∀ m', s'.members[0]? = some m' →
      m'.dispatch.bound = false ∧ m'.card.col ≠ 4 := by
  intro itC m s s' hStep m' hGet'
  cases hStep with
  | prepareWrap hGet _ _ hRec _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    have hEx := hasCurrentReceipt_extract hRec
    simp [m, readySlot, reviewSlot] at hEx
  | acceptWrap _ _ hGet _ _ hAcc _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    rw [Dispatch.step_accept] at hAcc; simp [m, readySlot, reviewSlot, initDispatch, Dispatch.Fenced] at hAcc
  | endWrap _ _ hGet hEnd =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    rw [Dispatch.step_end] at hEnd; simp [m, readySlot, reviewSlot, initDispatch, Dispatch.Fenced] at hEnd
  | finishMember _ _ _ hGet h2 _ _ _ _ _ _ _ _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at h2
  | advanceToTodo hGet h0 _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at h0
  | claimMember hGet h1 _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at h1
  | submitMember _ _ hGet h2 _ _ _ _ _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at h2
  | republishMember _ _ hGet _ _ _ _ _ _ _ | expireMember hGet _ | renewMember _ _ hGet _
  | releaseMember _ _ hGet _ | auditMember _ hGet _ | takeoverMember _ _ _ _ hGet _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    simp [s, setSlot] at hGet'; subst hGet'; simp [m, readySlot, reviewSlot, initDispatch]
  | reclaimMember _ _ _ _ hGet _ hMove _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    rw [CardLifecycle.step_move] at hMove
    split at hMove
    · have hEq := CardLifecycle.enc_inj (Option.some.inj hMove); subst hEq
      simp [s, setSlot] at hGet'; subst hGet'; simp [m, readySlot, reviewSlot, initDispatch]
    · cases hMove
  | archiveCancelMember _ hGet hCan _ _ _ _ _ | withdrawAfterReserve _ hGet hCan _ _ _ _ _ _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at hCan
  | confirmTarget _ _ _ _ _ _ _ _ hC =>
    rw [ServerIntegration.step_confirm] at hC
    simp [s, itC, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner] at hC
  | _ => simp [s] at hGet'; subst hGet'; simp [m, readySlot, reviewSlot, initDispatch]

/-- Negative control 7 (system-level on reachable state `w4_s6w`): after member 0
is taken over (`claim.gen = 2`), stale generation `g = 1` is refused by `ServerClaim.write`
and `ServerClaim.standing`, and EVERY `MultiTakeoverStep` from reachable `w4_s6w` keeps
slot 0 at `m'.claim.gen ≥ 2` and refuses `republishMember` at `g = 1` (any `cardRev`
bump on slot 0 sets `m'.delivery.rgen = 2 ≠ 1`). -/
theorem refuse_stale_member_holder_republish :
    Path MultiTakeoverStep (initialState witnessBounds goals4 1) w4_s6w ∧
    (∀ tg, step ServerClaim.M w4_s6w.bounds.claimParams (ServerClaim.enc w4M0.claim)
      ⟨"write", [natV 1, natV tg, boolV false]⟩ = none) ∧
    (step ServerClaim.M w4_s6w.bounds.claimParams (ServerClaim.enc w4M0.claim)
      ⟨"standing", [natV 1]⟩ = none) ∧
    (∀ s', MultiTakeoverStep w4_s6w s' →
      ∀ m', s'.members[0]? = some m' →
        2 ≤ m'.claim.gen ∧ (m'.cardRev ≠ w4M0.cardRev → m'.delivery.rgen = 2)) := by
  have hInv := path_preserves_inv w4_s6w_reachable.1 (initialState_inv witnessBounds goals4 1)
  refine ⟨w4_s6w_reachable.1, fun tg => ?_, ?_, ?_⟩
  · rw [ServerClaim.step_write]
    simp [w4_s6w, initialState, witnessBounds, MultiBounds.claimParams, w4M0, ServerClaim.Holder]
  · rw [ServerClaim.step_standing]
    simp [w4_s6w, initialState, witnessBounds, MultiBounds.claimParams, w4M0, ServerClaim.Standing]
  · intro s' hStep m' hGet'
    have hGe2 : 2 ≤ m'.claim.gen := (step_monotone hStep hInv).2.2.2.1 0 w4M0 m' rfl hGet' |>.1
    refine ⟨hGe2, ?_⟩
    intro hRevNe
    have hUnchRev : ∀ {idx : Nat} {m mNew : MemberSlot},
        w4_s6w.members[idx]? = some m →
        (setSlot w4_s6w.members idx mNew)[0]? = some m' →
        mNew.cardRev = m.cardRev → False := by
      intro idx m mNew hG hG' hEqR
      by_cases hi : idx = 0
      · subst hi
        simp only [w4_s6w, w4MembersPost, setSlot] at hG'
        rw [List.getElem?_set_self (by simp)] at hG'; cases hG'
        simp [w4_s6w, w4MembersPost] at hG; subst hG
        exact hRevNe hEqR
      · simp only [w4_s6w, w4MembersPost, setSlot] at hG'
        rw [List.getElem?_set_ne hi] at hG'; cases hG'; exact hRevNe rfl
    cases hStep with
    | @republishMember idx m dl' g tg hGet _ _ _ _ hStand hPub _ =>
      by_cases hi : idx = 0
      · subst hi
        simp [w4_s6w, w4MembersPost] at hGet; subst hGet
        rw [ServerClaim.step_standing] at hStand
        have hG2 : g = 2 := by
          split at hStand
          · rename_i hsc; exact hsc.2.2.symm
          · cases hStand
        subst hG2
        rw [ServerDelivery.step_publish] at hPub
        split at hPub
        · have hEq := (ServerDelivery.enc_inj (Option.some.inj hPub)).symm; subst hEq
          simp only [w4_s6w, w4MembersPost, setSlot] at hGet'
          rw [List.getElem?_set_self (by simp)] at hGet'; cases hGet'; rfl
        · cases hPub
      · simp only [w4_s6w, w4MembersPost, setSlot] at hGet'
        rw [List.getElem?_set_ne hi] at hGet'; cases hGet'; exact absurd rfl hRevNe
    | @submitMember idx m c' dl' g tg hGet h2 _ _ _ _ _ _ =>
      by_cases hi : idx = 0
      · subst hi; simp [w4_s6w, w4MembersPost, w4M0, reviewSlot] at hGet; subst hGet; cases h2
      · simp only [w4_s6w, w4MembersPost, setSlot] at hGet'
        rw [List.getElem?_set_ne hi] at hGet'; cases hGet'; exact absurd rfl hRevNe
    | advanceToTodo hGet _ _ | claimMember hGet _ _ _ | archiveCancelMember _ hGet _ _ _ _ _ _
    | withdrawAfterReserve _ hGet _ _ _ _ _ _ _ _ | expireMember hGet _ | renewMember _ _ hGet _
    | releaseMember _ _ hGet _ | auditMember _ hGet _ | takeoverMember _ _ _ _ hGet _
    | reclaimMember _ _ _ _ hGet _ _ _ | prepareWrap hGet _ _ _ _ _ | endWrap _ _ hGet _
    | acceptWrap _ _ hGet _ _ _ _ | finishMember _ _ _ hGet _ _ _ _ _ _ _ _ _ _ =>
      exact False.elim (hUnchRev hGet hGet' rfl)
    | confirmTarget _ _ _ _ _ hRem _ _ _ =>
      simp [w4_s6w, initialState] at hRem
    | _ =>
      simp only [w4_s6w, w4MembersPost, List.getElem?_cons_zero, Option.some.injEq] at hGet'
      subst hGet'; exact absurd rfl hRevNe

/-- Negative control 8: a `.deliver` member can never be archived/cancelled by `MultiTakeoverStep`. -/
theorem refuse_cancel_on_deliver_member :
    let s : MultiState := { initialState witnessBounds [.deliver] 1 with members := [readySlot 1 .deliver] }
    ∀ s', MultiTakeoverStep s s' → ∀ m', s'.members[0]? = some m' → m'.card.col ≠ 5 := by
  intro s s' hStep m' hGet'
  have hInv : MultiInv s := by
    have p := prepare_init_prefix witnessBounds [.deliver] 1 (by decide) (by decide) 1 (by decide)
    have hEq : readyPrefix [.deliver] 1 1 = [readySlot 1 .deliver] := rfl
    have p' : Path MultiTakeoverStep (initialState witnessBounds [.deliver] 1) s := by
      simpa [s, hEq] using p
    exact path_preserves_inv p' (initialState_inv witnessBounds [.deliver] 1)
  have hInv' := step_preserves_inv hStep hInv
  have hG' : m'.goal = .deliver := by
    have hEq := (multi_takeover_step_preserves_intent hStep).1
    have h0 := congrArg (fun xs => xs[0]?) hEq
    simp [MultiTakeoverModel.goals, s, readySlot, reviewSlot, hGet'] at h0
    exact h0.symm
  exact ((hInv'.membersValid m' (List.mem_of_getElem? hGet')).deliverProps hG').1

/-- Negative control 9: once `claim.gen = maxClaimGen` and the lease lapses (`st = 3`),
ceiling exhaustion blocks any takeover, reclaim, or return to active `st = 2`. -/
theorem refuse_ceiling_exhausted_takeover :
    let b : MultiBounds := ⟨1, 4, 4, 8, 4, 4, 4⟩
    let m : MemberSlot := { readySlot 1 .deliver with claim := ⟨true, 3, 1, true⟩ }
    let s : MultiState := { initialState b [.deliver] 1 with members := [m] }
    ∀ s', MultiTakeoverStep s s' → ∀ m', s'.members[0]? = some m' → m'.claim.st ≠ 2 := by
  intro b m s s' hStep m' hGet'
  cases hStep with
  | takeoverMember _ _ _ _ hGet hTk =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    rw [ServerClaim.step_takeover] at hTk
    simp [s, b, initialState, MultiBounds.claimParams, m] at hTk
  | reclaimMember _ _ _ _ hGet _ _ hTk =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    rw [ServerClaim.step_takeover] at hTk
    simp [s, b, initialState, MultiBounds.claimParams, m] at hTk
  | claimMember hGet h1 _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at h1
  | expireMember hGet hExp =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    rw [ServerClaim.step_expire] at hExp
    split at hExp
    · have hEq := ServerClaim.enc_inj (Option.some.inj hExp); subst hEq
      simp [s, setSlot] at hGet'; subst hGet'; decide
    · cases hExp
  | renewMember _ _ hGet hRen =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    rw [ServerClaim.step_renew] at hRen
    simp [s, b, initialState, MultiBounds.claimParams, m, ServerClaim.Holder] at hRen
  | releaseMember _ _ hGet hRel =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    rw [ServerClaim.step_release] at hRel
    split at hRel
    · have hEq := ServerClaim.enc_inj (Option.some.inj hRel); subst hEq
      simp [s, setSlot] at hGet'; subst hGet'; decide
    · cases hRel
  | auditMember _ hGet hAud =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    rw [ServerClaim.step_audit] at hAud
    split at hAud
    · have hEq := ServerClaim.enc_inj (Option.some.inj hAud); subst hEq
      simp [s, setSlot] at hGet'; subst hGet'; decide
    · cases hAud
  | archiveCancelMember _ hGet hCan _ _ _ _ _ | withdrawAfterReserve _ hGet hCan _ _ _ _ _ _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at hCan
  | submitMember _ _ hGet h2 _ _ _ _ _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at h2
  | republishMember _ _ hGet _ _ _ hWr _ _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    rw [ServerClaim.step_write] at hWr
    simp [s, b, initialState, MultiBounds.claimParams, m, ServerClaim.Holder] at hWr
  | prepareWrap hGet _ hSt _ _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    rw [ServerClaim.step_standing] at hSt
    simp [s, b, initialState, MultiBounds.claimParams, m, ServerClaim.Standing] at hSt
  | acceptWrap _ _ hGet _ hWr _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    rw [ServerClaim.step_write] at hWr
    simp [s, b, initialState, MultiBounds.claimParams, m, ServerClaim.Holder] at hWr
  | endWrap _ _ hGet hEnd =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    rw [Dispatch.step_end] at hEnd; simp [m, readySlot, reviewSlot, initDispatch, Dispatch.Fenced] at hEnd
  | finishMember _ _ _ hGet h2 _ _ _ _ _ _ _ _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at h2
  | advanceToTodo hGet h0 _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at h0
  | confirmTarget _ _ _ _ _ _ _ _ hC =>
    rw [ServerIntegration.step_confirm] at hC
    simp [s, b, initialState, MultiBounds.targetParams, ServerIntegration.Owner] at hC
  | _ => simp [s] at hGet'; subst hGet'; decide

/-- Negative control 10: a protocol-8 paged upload started by a superseded coordinator
(`u.coordGen = 1` when `coord.gen = 2`) cannot be used to reserve the target. -/
theorem refuse_stale_upload_after_coord_takeover :
    let ms := (goals257.zipIdx 1).map (fun ⟨g, tid⟩ => readySlot tid g)
    let pages := singleUploadPages ms
    let s : MultiState := { initialState witnessBounds goals257 1 with
      members := ms, review := .reviewed, coord := ⟨1, 2, true⟩,
      upload := some ⟨pages, [], true, 1⟩ }
    ∀ s', MultiTakeoverStep s s' → s'.target.gen = 0 := by
  intro ms pages s s' hStep
  cases hStep with
  | reserveDirect _ _ _ _ _ _ _ hFit _ _ _ _ _ _ =>
    have hG : MultiTakeoverModel.goals s = goals257 := by
      unfold MultiTakeoverModel.goals s ms
      rw [List.map_map]
      have : ((fun x => x.goal) ∘ fun (p : Goal × Nat) => readySlot p.2 p.1) = Prod.fst := by
        funext ⟨g, tid⟩; cases g <;> rfl
      rw [this, list_map_fst_zipIdx]
    exact absurd (hG ▸ hFit) goals257_exceeds_inline
  | reserveFromUpload _ _ _ _ _ _ _ hU _ hCg _ _ _ _ _ hCoord _ _ =>
    simp [s] at hU; subst hU; dsimp at hCg; subst hCg
    rw [ServerGroupLease.step_standing] at hCoord
    simp [s, initialState, witnessBounds, MultiBounds.coordParams, ServerGroupLease.Standing] at hCoord
  | renewTarget _ _ _ _ hRen =>
    rw [ServerIntegration.step_renew] at hRen
    simp [s, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner] at hRen
  | recordPushIntent _ _ _ _ _ _ _ hP =>
    rw [ServerIntegration.step_pushing] at hP
    simp [s, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner] at hP
  | confirmTarget _ _ _ _ _ _ _ _ hC =>
    rw [ServerIntegration.step_confirm] at hC
    simp [s, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner] at hC
  | expireTarget hE =>
    rw [ServerIntegration.step_expire] at hE; simp [s, initialState] at hE
  | releaseTarget _ _ _ _ _ hR =>
    rw [ServerIntegration.step_release] at hR
    simp [s, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner] at hR
  | _ => rfl

/-- Negative control 11 (system-level on genuinely REACHABLE state `w4_s6w_pushed`):
even when `w4_s6w_pushed.reservedMembers 3 = some 1` still retains task 3 (withdrawn mid-push
via `withdrawAfterReserve` while target gen 1 was active) AND target gen 1 is ready to confirm
(`remote = ⟨1, true, 1⟩`), NO `MultiTakeoverStep` from `w4_s6w_pushed` (including `confirmTarget`
by SAME gen 1!) can attach a receipt to task 3 or include task 3 in `committedExecs`. -/
theorem refuse_receipt_after_post_reserve_withdrawal :
    Path MultiTakeoverStep (initialState witnessBounds goals4 1) w4_s6w_pushed ∧
    w4_s6w_pushed.reservedMembers 3 = some 1 ∧
    ∀ s', MultiTakeoverStep w4_s6w_pushed s' →
      (∀ m', s'.members[2]? = some m' → m'.receiptGen = none ∧ m'.receiptMemberGen = none) ∧
      (∀ g ce, s'.committedExecs g = some ce → ce.memberGens 3 = none) := by
  have hInv : MultiInv w4_s6w_pushed :=
    path_preserves_inv w4_s6w_pushed_reachable.1 (initialState_inv witnessBounds goals4 1)
  refine ⟨w4_s6w_pushed_reachable.1, w4_s6w_pushed_reachable.2, fun s' hStep => ?_⟩
  have hLen : s'.members.length = 4 := by
    have hG := (multi_takeover_step_preserves_intent hStep).1
    simpa [MultiTakeoverModel.goals, w4_s6w_pushed, w4_s6w, w4MembersPost] using congrArg List.length hG.symm
  obtain ⟨m', hGet'⟩ : ∃ m', s'.members[2]? = some m' :=
    ⟨s'.members[2], List.getElem?_eq_getElem (by omega)⟩
  obtain ⟨_, hRg, hRm, hExcl⟩ := archived_slot_excluded_step hStep hInv (i := 2) (m1 := w4M2w) rfl hGet' rfl
  refine ⟨fun x hx => by rw [hGet'] at hx; cases hx; exact ⟨hRg, hRm⟩, ?_⟩
  intro g ce hce
  exact hExcl g ce hce rfl

/-- Negative control 12: forged/unauthorized `ArchiveRecord` inputs (missing reason,
missing decision reference, or `.completed` on a non-done card) are rejected by
`CancelEvidenceGuard` (`CompletionEvidence` + `MemberDelivery.archiveDecision`). -/
theorem refuse_unauthorized_archive_record (m : MemberSlot) (rec : ArchiveRecord)
    (hBad : rec.reason = false ∨ rec.reference ≠ .authorized ∨ rec.result ≠ .cancelled ∨ rec.column ≠ 5) :
    ¬CancelEvidenceGuard m rec := by
  intro hGuard
  obtain ⟨hEq, _⟩ := cancelEvidenceGuard_extract hGuard
  subst hEq
  rcases hBad with h | h | h | h
  · cases h
  · exact h rfl
  · exact h rfl
  · exact h rfl

/-! ## Audit registry for `formal/Audit.lean` -/

def audited : List Lean.Name :=
  [ ``multi_takeover_step_preserves_intent,
    ``multi_takeover_preserves_intent,
    ``standingReviewSlot_extract,
    ``doneResult_extract,
    ``wrapIdentity_extract,
    ``cancelEvidenceGuard_extract,
    ``hasCurrentReceipt_extract,
    ``initialState_inv,
    ``step_preserves_inv,
    ``path_preserves_inv,
    ``multi_takeover_authority_safety,
    ``guarded_intent_and_confirm_require_active_authority,
    ``withdrawn_member_excluded_from_confirm,
    ``multi_push_advances_match_ref,
    ``multi_takeover_reachable_progress,
    ``multi_takeover_four_member_witness,
    ``multi_takeover_post_reserve_withdraw_same_gen_confirm_witness,
    ``goals257_exceeds_inline,
    ``multi_takeover_paged_257_witness,
    ``refuse_preempt_active_member_claim,
    ``refuse_preempt_active_coord_lease,
    ``refuse_preempt_active_target_exec,
    ``refuse_stale_coord_confirm,
    ``refuse_stale_target_gen_confirm,
    ``refuse_stale_member_receipt_finish,
    ``refuse_stale_member_holder_republish,
    ``refuse_cancel_on_deliver_member,
    ``refuse_ceiling_exhausted_takeover,
    ``refuse_stale_upload_after_coord_takeover,
    ``refuse_receipt_after_post_reserve_withdrawal,
    ``refuse_unauthorized_archive_record ]

end KanderFormal.Proofs.MultiTakeoverProgress
