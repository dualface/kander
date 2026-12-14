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
    | claimMember publish hGet h1 _ _ =>
      obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at h1
    | submitMember _ _ hGet h2 _ _ _ _ _ _ =>
      obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at h2
    | editSpec _ hGet _ _ | republishMember _ _ hGet _ _ _ _ _ _ _ | prepareWrap hGet _ _ _ _ _ =>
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
    | confirmTarget _ _ _ _ _ _ _ _ _ _ hC =>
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
  | confirmTarget _ _ _ _ _ _ _ _ _ _ hC =>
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
      review := .reviewed, coord := ⟨2, 1, true⟩, target := it, remote := ⟨1, true, 1, some 1, [], []⟩ }
    ∀ s', MultiTakeoverStep s s' → s'.target.ph ≠ 3 ∧ s'.committedExecs 1 = none := by
  intro it s s' hStep
  cases hStep with
  | confirmTarget _ _ _ _ _ _ _ _ hCoord _ _ =>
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
confirmation (`PMQA-005`): starting from reachable `w4_s6a` (`target.gen = 1, ph = 1`,
`reservedMembers 3 = some 1`), member #2 (task 3) withdraws via `withdrawAfterReserve`,
then **SAME target `gen 1`** records push intent with the live clean roster
(`w4RosterPost`, excluding task 3), lands `applyCurrentPush` (`remote = ⟨1, true, 1, some 1, w4RosterPost⟩`),
and executes `confirmTarget`, producing `committedExecs 1 = some ce` with
`ce.memberGens 1 = some 2`, `2 = some 2`, `3 = none`, `4 = some 1`, zero task-3 entry in
`remote.landedRoster`, and zero receipt on task 3. -/
def w4_s6a_pushed : MultiState :=
  { w4_s6a with
    members := w4MembersPost,
    target := ⟨1, 1, 2, true, 2, 3, false, 3, true⟩,
    inFlightPushes := [⟨1, 3, 0, 1, w4RosterPost, true⟩],
    remote := ⟨1, true, 1, some 1, w4RosterPost, w4RosterPost⟩ }

theorem w4_s6a_pushed_reachable :
    Path MultiTakeoverStep (initialState witnessBounds goals4 1) w4_s6a_pushed ∧
    w4_s6a_pushed.reservedMembers 3 = some 1 := by
  let s6aw : MultiState := { w4_s6a with members := w4MembersPost }
  have hMvW : step CardLifecycle.M MultiBounds.cardParams (CardLifecycle.enc (reviewSlot 3 .cancel).card)
      ⟨"move", [enumV 5, boolV true]⟩ = some (CardLifecycle.enc ⟨5, true, 0, true⟩) := by
    have h := card_move_step (reviewSlot 3 .cancel).card 5 (by unfold CardLifecycle.Table reviewSlot; decide)
    have hExcW : CardLifecycle.excludedAfter ⟨3, true, 0, false⟩ 5 true = true := by decide
    simpa [reviewSlot, hExcW] using h
  have hLvW : step ServerClaim.M w4_s6a.bounds.claimParams (ServerClaim.enc (reviewSlot 3 .cancel).claim)
      ⟨"leave", [natV 1, natV 1, boolV true]⟩ = some (ServerClaim.enc ⟨false, 4, 1, true⟩) := by
    rw [ServerClaim.step_leave]
    simp [w4_s6a, initialState, witnessBounds, MultiBounds.claimParams, reviewSlot, ServerClaim.Holder]
  have hWithdraw : MultiTakeoverStep w4_s6a s6aw :=
    MultiTakeoverStep.withdrawAfterReserve (s := w4_s6a) (idx := 2) (m := reviewSlot 3 .cancel)
      cancelledRecord rfl rfl rfl ⟨rfl, .inl rfl⟩ w4_s6a_reachable.2
      (cancelEvidenceGuard_of_cancelled (by decide))
      (by rw [memberAccepts_retainWithdrawal_iff]; exact ⟨rfl, rfl⟩) hMvW hLvW
  let s6ap : MultiState := { s6aw with
    target := ⟨1, 1, 2, true, 2, 3, false, 3, true⟩,
    inFlightPushes := [⟨1, 3, 0, 1, w4RosterPost, false⟩] }
  have hIntent : MultiTakeoverStep s6aw s6ap := by
    simpa [s6ap, s6aw, w4_s6a, initialState, rosterPairs_w4Post] using
      target_push_step (s := s6aw) rfl (by decide) rfl rfl rfl rfl (by decide) (by decide) (by decide)
  have hGuard : step ServerIntegration.M s6ap.bounds.targetParams (ServerIntegration.enc s6ap.target)
      ⟨"guard", [boolV true, natV 1, natV 1, boolV true, boolV true, natV 3,
        boolV true, boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc s6ap.target) := by
    rw [ServerIntegration.step_guard]
    simp [s6ap, s6aw, w4_s6a, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner, ServerIntegration.Actor]
  have hPush : MultiTakeoverStep s6ap w4_s6a_pushed := by
    simpa [w4_s6a_pushed, s6ap, s6aw, w4_s6a, initialState, settleAttemptAt, applyRemoteCAS] using
      MultiTakeoverStep.applyCurrentPush (s := s6ap) (idx := 0) (att := ⟨1, 3, 0, 1, w4RosterPost, false⟩)
        rfl rfl (coord_stand_eq (s := s6ap) rfl (by decide)) hGuard
  exact ⟨w4_s6a_reachable.1.append (.cons hWithdraw (.cons hIntent (.cons hPush (.nil _)))), w4_s6a_reachable.2⟩

theorem multi_takeover_post_reserve_withdraw_same_gen_confirm_witness :
    ∃ sConf : MultiState, ∃ ce : CommittedExec,
      Path MultiTakeoverStep (initialState witnessBounds goals4 1) w4_s6a_pushed ∧
      MultiTakeoverStep w4_s6a_pushed sConf ∧
      w4_s6a_pushed.target.gen = 1 ∧
      w4_s6a_pushed.reservedMembers 3 = some 1 ∧
      sConf.committedExecs 1 = some ce ∧
      ce.memberGens 1 = some 2 ∧
      ce.memberGens 2 = some 2 ∧
      ce.memberGens 3 = none ∧
      ce.memberGens 4 = some 1 ∧
      (∀ g', (3, g') ∉ sConf.remote.landedRoster) ∧
      (∀ m, sConf.members[2]? = some m → m.card.col = 5 ∧ m.receiptGen = none ∧ m.receiptMemberGen = none) := by
  have hSt0 := standingReviewSlot_w4M0
  have hSt1 := standingReviewSlot_w4M1
  have hSt3 := standingReviewSlot_reviewSlot 4 .deliver
  have hSt2F : standingReviewSlot w4M2w = false := standingReviewSlot_false_of_col5 rfl
  have hRes1 : rosterMemberMap w4MembersPre 1 = some 2 := by
    unfold rosterMemberMap; have hF : w4MembersPre.find? (fun m => m.taskID == 1) = some w4M0 := by simp [w4MembersPre, w4M0, reviewSlot]
    rw [hF]; dsimp only; rw [hSt0]; rfl
  have hRes2 : rosterMemberMap w4MembersPre 2 = some 2 := by
    unfold rosterMemberMap; have hF : w4MembersPre.find? (fun m => m.taskID == 2) = some w4M1 := by simp [w4MembersPre, w4M0, w4M1, reviewSlot]
    rw [hF]; dsimp only; rw [hSt1]; rfl
  have hRes4 : rosterMemberMap w4MembersPre 4 = some 1 := by
    unfold rosterMemberMap; have hF : w4MembersPre.find? (fun m => m.taskID == 4) = some (reviewSlot 4 .deliver) := by simp [w4MembersPre, w4M0, w4M1, reviewSlot]
    rw [hF]; dsimp only; rw [hSt3]; rfl
  have hClean : remoteRosterClean w4_s6a_pushed.remote w4_s6a_pushed.members = true := by
    simp only [w4_s6a_pushed, remoteRosterClean, rosterPairs_w4Post, Bool.and_eq_true, beq_self_eq_true, true_and]
    decide
  have hRemRes : ∀ p ∈ w4_s6a_pushed.remote.lastRoster, w4_s6a_pushed.reservedMembers p.1 = some p.2 := by
    intro p hp
    simp only [w4_s6a_pushed, w4RosterPost, List.mem_cons, List.not_mem_nil, or_false] at hp
    rcases hp with rfl | rfl | rfl
    · exact hRes1
    · exact hRes2
    · exact hRes4
  let it1c : ServerIntegration.It := ⟨3, 1, 3, false, 3, 3, false, 3, true⟩
  let conf1 := confirmMemberMap w4_s6a_pushed.reservedMembers w4_s6a_pushed.members
  let sConf : MultiState := { w4_s6a_pushed with
    target := it1c
    committedExecs := fun k => if k == 1 then some ⟨it1c, conf1⟩ else w4_s6a_pushed.committedExecs k
    members := attachReceipts 1 conf1 w4_s6a_pushed.members }
  have hConf : MultiTakeoverStep w4_s6a_pushed sConf :=
    target_confirm_step (s := w4_s6a_pushed) hClean hRemRes (.inr rfl) rfl (by decide) rfl rfl (.inr rfl)
      (by decide) (by decide) (by decide)
  have hC1 : conf1 1 = some 2 := by
    unfold conf1 confirmMemberMap
    have hF : w4_s6a_pushed.members.find? (fun m => m.taskID == 1) = some w4M0 := by simp [w4_s6a_pushed, w4MembersPost, w4M0, reviewSlot]
    rw [hF]; dsimp only; rw [hSt0]; simp [w4_s6a_pushed, w4_s6a, hRes1, w4M0]
  have hC2 : conf1 2 = some 2 := by
    unfold conf1 confirmMemberMap
    have hF : w4_s6a_pushed.members.find? (fun m => m.taskID == 2) = some w4M1 := by simp [w4_s6a_pushed, w4MembersPost, w4M0, w4M1, reviewSlot]
    rw [hF]; dsimp only; rw [hSt1]; simp [w4_s6a_pushed, w4_s6a, hRes2, w4M1]
  have hC3 : conf1 3 = none := by
    unfold conf1 confirmMemberMap
    have hF : w4_s6a_pushed.members.find? (fun m => m.taskID == 3) = some w4M2w := by simp [w4_s6a_pushed, w4MembersPost, w4M0, w4M1, w4M2w, reviewSlot]
    rw [hF]; dsimp only; rw [hSt2F]; rfl
  have hC4 : conf1 4 = some 1 := by
    unfold conf1 confirmMemberMap
    have hF : w4_s6a_pushed.members.find? (fun m => m.taskID == 4) = some (reviewSlot 4 .deliver) := by simp [w4_s6a_pushed, w4MembersPost, w4M0, w4M1, w4M2w, reviewSlot]
    rw [hF]; dsimp only; rw [hSt3]; simp [w4_s6a_pushed, w4_s6a, hRes4, reviewSlot]
  refine ⟨sConf, ⟨it1c, conf1⟩, w4_s6a_pushed_reachable.1, hConf, rfl, w4_s6a_pushed_reachable.2,
    rfl, hC1, hC2, hC3, hC4, (fun g' hIn => by simp [sConf, w4_s6a_pushed, w4RosterPost] at hIn), ?_⟩
  intro m hm
  simp only [sConf, attachReceipts, w4_s6a_pushed, w4MembersPost, List.map_cons,
    List.getElem?_cons_succ, List.getElem?_cons_zero, Option.some.injEq] at hm
  rw [hSt2F] at hm; simp only [Bool.false_and, Bool.false_eq_true, ↓reduceIte] at hm
  subst hm; exact ⟨rfl, rfl, rfl⟩

/-- Reachable state where stale gen-1's pre-withdrawal push (carrying withdrawn
task 3 in `w4RosterPre`) wins Git CAS first from `w4_s8b`, leaving a tainted
remote at `ref = 1`. -/
def w4_s8b_tainted : MultiState :=
  { w4_s8b with
    inFlightPushes := [⟨1, 3, 0, 1, w4RosterPre, true⟩, ⟨2, 3, 0, 1, w4RosterPost, false⟩, ⟨3, 3, 0, 1, w4RosterPost, false⟩],
    remote := ⟨1, true, 1, some 1, w4RosterPre, w4RosterPre⟩ }

theorem w4_s8b_tainted_reachable :
    Path MultiTakeoverStep (initialState witnessBounds goals4 1) w4_s8b_tainted := by
  have hFence1 : step ServerIntegration.M w4_s8b.bounds.targetParams (ServerIntegration.enc w4_s8b.target)
      ⟨"guard", [boolV true, natV 1, natV 1, boolV true, boolV true, natV 3,
        boolV true, boolV true, boolV true, boolV true]⟩ = none := by
    rw [ServerIntegration.step_guard]
    simp [w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, w4_s6a, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner]
  have hStep : MultiTakeoverStep w4_s8b w4_s8b_tainted := by
    simpa [w4_s8b_tainted, w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, w4_s6a, initialState,
      settleAttemptAt, applyRemoteCAS] using
      MultiTakeoverStep.applyRacedPush (s := w4_s8b) (idx := 0) (att := ⟨1, 3, 0, 1, w4RosterPre, false⟩) rfl rfl hFence1
  exact w4_s8b_reachable.append (.cons hStep (.nil _))

/-- Negative control 5 (system-level on genuinely REACHABLE states `w4_s8c_clean`
and `w4_s8b_tainted`, closing `PMQA-N02` and `PMQA-005` content-level refusal):
1. On reachable `w4_s8c_clean` (`remote.reviewed = true`, `remoteRosterClean = true`,
   `target.gen = 3`):
   - Positive contrast: active `gen 3` CAN execute `confirmTarget` (`∃ s3, ... s3.committedExecs 3 = some _`);
   - Stale fencing: stale `gen 1` and `gen 2` are BOTH fenced by `ServerIntegration.guard = none`
     and `confirm = none` EVEN THOUGH `remote.reviewed = true ∧ remoteRosterClean = true`,
     and NO `MultiTakeoverStep` from `w4_s8c_clean` can commit `committedExecs 1` or `2`.
2. On reachable `w4_s8b_tainted` (where stale `gen 1`'s raced push carrying withdrawn
   task 3 landed at `ref = 1`):
   - `remoteRosterClean = false` and `RemoteTainted w4_s8b_tainted`;
   - By `tainted_remote_permanently_blocks_confirm`, along EVERY `MultiTakeoverPath`
     of ANY length from `w4_s8b_tainted` (including arbitrary expiry, takeover,
     re-reservation at `reservedRef ≥ 1`, and forward cumulative re-pushes
     `1 → 2 → 3 → ...`), `(3, 1)` remains in `t.remote.landedRoster`,
     `remoteRosterClean` stays `false`, and NO target execution can ever be
     confirmed (`∀ g, t.committedExecs g = none`). -/
theorem refuse_stale_target_gen_confirm :
    Path MultiTakeoverStep (initialState witnessBounds goals4 1) w4_s8c_clean ∧
    w4_s8c_clean.remote.reviewed = true ∧
    remoteRosterClean w4_s8c_clean.remote w4_s8c_clean.members = true ∧
    (∃ s3, MultiTakeoverStep w4_s8c_clean s3 ∧ (s3.committedExecs 3).isSome) ∧
    (∀ gOld, (gOld = 1 ∨ gOld = 2) →
      step ServerIntegration.M w4_s8c_clean.bounds.targetParams (ServerIntegration.enc w4_s8c_clean.target)
        ⟨"guard", [boolV true, natV gOld, natV gOld, boolV true, boolV true, natV 3,
          boolV true, boolV true, boolV true, boolV true]⟩ = none ∧
      step ServerIntegration.M w4_s8c_clean.bounds.targetParams (ServerIntegration.enc w4_s8c_clean.target)
        ⟨"confirm", [boolV true, natV gOld, natV gOld, boolV true, boolV true, natV 3, boolV true, boolV true,
          natV 6, boolV true, boolV true, boolV true, boolV true]⟩ = none) ∧
    (∀ s', MultiTakeoverStep w4_s8c_clean s' →
      s'.committedExecs 1 = none ∧ s'.committedExecs 2 = none) ∧
    Path MultiTakeoverStep (initialState witnessBounds goals4 1) w4_s8b_tainted ∧
    remoteRosterClean w4_s8b_tainted.remote w4_s8b_tainted.members = false ∧
    (∀ {t}, Path MultiTakeoverStep w4_s8b_tainted t →
      (3, 1) ∈ t.remote.landedRoster ∧
      remoteRosterClean t.remote t.members = false ∧
      ∀ g, t.committedExecs g = none) := by
  have hCleanC : remoteRosterClean w4_s8c_clean.remote w4_s8c_clean.members = true := by
    simp only [w4_s8c_clean, w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w,
      remoteRosterClean, rosterPairs_w4Post, Bool.and_eq_true, beq_self_eq_true, true_and]
    decide
  have hOrdPost : (w4MembersPost.map (·.taskID)).Pairwise (· < ·) := by
    simp [w4MembersPost, w4M0, w4M1, w4M2w, reviewSlot]
  have hRemResC : ∀ p ∈ w4_s8c_clean.remote.lastRoster, w4_s8c_clean.reservedMembers p.1 = some p.2 := by
    intro p hp
    have hp' : p ∈ rosterPairs w4MembersPost := by simpa [w4_s8c_clean, rosterPairs_w4Post] using hp
    exact rosterMemberMap_of_mem_rosterPairs hOrdPost hp'
  have hContrast : ∃ s3, MultiTakeoverStep w4_s8c_clean s3 ∧ (s3.committedExecs 3).isSome := by
    have hConf := target_confirm_step (s := w4_s8c_clean) hCleanC hRemResC (.inr rfl) rfl (by decide)
      rfl rfl (.inr rfl) (by decide) (by decide) (by decide)
    exact ⟨_, hConf, by simp [w4_s8c_clean, w4_s8b]⟩
  have hDirty : remoteRosterClean w4_s8b_tainted.remote w4_s8b_tainted.members = false := by
    simp only [w4_s8b_tainted, w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w,
      remoteRosterClean, rosterPairs_w4Post]
    decide
  refine ⟨w4_s8c_clean_reachable, rfl, hCleanC, hContrast, ?_, ?_, w4_s8b_tainted_reachable, hDirty, ?_⟩
  · intro gOld hg
    rcases hg with rfl | rfl
    · constructor
      · rw [ServerIntegration.step_guard]
        simp [w4_s8c_clean, w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, w4_s6a, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner]
      · rw [ServerIntegration.step_confirm]
        simp [w4_s8c_clean, w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, w4_s6a, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner]
    · constructor
      · rw [ServerIntegration.step_guard]
        simp [w4_s8c_clean, w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, w4_s6a, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner]
      · rw [ServerIntegration.step_confirm]
        simp [w4_s8c_clean, w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, w4_s6a, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner]
  · intro s' hStep
    cases hStep with
    | confirmTarget _ _ _ _ _ _ _ _ _ _ hConf =>
      rw [ServerIntegration.step_confirm] at hConf
      split at hConf
      · have hEq := (ServerIntegration.enc_inj (Option.some.inj hConf)).symm; subst hEq
        exact ⟨by simp [w4_s8c_clean, w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, w4_s6a, initialState],
          by simp [w4_s8c_clean, w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, w4_s6a, initialState]⟩
      · cases hConf
    | _ => exact ⟨rfl, rfl⟩
  · intro t pTaint
    have hInvTainted := path_preserves_inv w4_s8b_tainted_reachable (initialState_inv witnessBounds goals4 1)
    have hInLR : (3, 1) ∈ w4_s8b_tainted.remote.landedRoster := by
      simp [w4_s8b_tainted, w4RosterPre]
    have hTainted : RemoteTainted w4_s8b_tainted :=
      ⟨(3, 1), hInLR, w4M2w, by simp [w4_s8b_tainted, w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, w4MembersPost],
        rfl, rfl⟩
    obtain ⟨hSub, _, hNotClean, hCommEq⟩ := tainted_remote_permanently_blocks_confirm hInvTainted hTainted pTaint
    exact ⟨hSub (3, 1) hInLR, hNotClean, fun g => by rw [hCommEq]; rfl⟩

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
      remote := ⟨1, true, 1, some 1, [(1, 1)], [(1, 1)]⟩ }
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
  | claimMember publish hGet h1 _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at h1
  | submitMember _ _ hGet h2 _ _ _ _ _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at h2
  | editSpec _ hGet _ _ | republishMember _ _ hGet _ _ _ _ _ _ _ | expireMember hGet _ | renewMember _ _ hGet _
  | releaseMember _ _ hGet _ | auditMember _ hGet _ | takeoverMember _ _ _ _ hGet _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    simp [s, setSlot] at hGet'; subst hGet'; simp [m, readySlot, reviewSlot, initDispatch] <;> exact ⟨rfl,fun h => by cases h⟩
  | reclaimMember _ _ _ _ hGet _ hMove _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    rw [CardLifecycle.step_move] at hMove
    split at hMove
    · have hEq := CardLifecycle.enc_inj (Option.some.inj hMove); subst hEq
      simp [s, setSlot] at hGet'; subst hGet'; simp [m, readySlot, reviewSlot, initDispatch]
    · cases hMove
  | archiveCancelMember _ hGet hCan _ _ _ _ _ | withdrawAfterReserve _ hGet hCan _ _ _ _ _ _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot, reviewSlot] at hCan
  | confirmTarget _ _ _ _ _ _ _ _ _ _ hC =>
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
    simp [w4_s6w, w4_s6a, initialState, witnessBounds, MultiBounds.claimParams, w4M0, ServerClaim.Holder]
  · rw [ServerClaim.step_standing]
    simp [w4_s6w, w4_s6a, initialState, witnessBounds, MultiBounds.claimParams, w4M0, ServerClaim.Standing]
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
    | @editSpec idx m q hGet _ _ =>
      by_cases hi : idx = 0
      · subst hi
        simp [w4_s6w, w4MembersPost] at hGet; subst hGet
        simp [w4_s6w, w4MembersPost, setSlot] at hGet'; subst hGet'; rfl
      · simp only [w4_s6w, w4MembersPost, setSlot] at hGet'
        rw [List.getElem?_set_ne hi] at hGet'; cases hGet'; rfl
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
    | @claimMember idx m _ _ _ hGet h2 _ _
    | @submitMember idx m _ _ _ _ hGet h2 _ _ _ _ _ _ =>
      by_cases hi : idx = 0
      · subst hi; simp [w4_s6w, w4MembersPost, w4M0, reviewSlot] at hGet; subst hGet; cases h2
      · simp only [w4_s6w, w4MembersPost, setSlot] at hGet'
        rw [List.getElem?_set_ne hi] at hGet'; cases hGet'; exact absurd rfl hRevNe
    | advanceToTodo hGet _ _ | archiveCancelMember _ hGet _ _ _ _ _ _
    | withdrawAfterReserve _ hGet _ _ _ _ _ _ _ _ | expireMember hGet _ | renewMember _ _ hGet _
    | releaseMember _ _ hGet _ | auditMember _ hGet _ | takeoverMember _ _ _ _ hGet _
    | reclaimMember _ _ _ _ hGet _ _ _ | prepareWrap hGet _ _ _ _ _ | endWrap _ _ hGet _
    | acceptWrap _ _ hGet _ _ _ _ | finishMember _ _ _ hGet _ _ _ _ _ _ _ _ _ _ =>
      exact False.elim (hUnchRev hGet hGet' rfl)
    | confirmTarget _ _ _ _ _ hClean _ _ _ _ _ =>
      simp [w4_s6w, w4_s6a, initialState, remoteRosterClean] at hClean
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
  | claimMember publish hGet h1 _ _ =>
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
  | editSpec _ hGet _ auth =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    have hWr := auth.1.2.2.2.2.2.2.2.1
    rw [ServerClaim.step_write] at hWr
    simp [s, b, initialState, MultiBounds.claimParams, m, ServerClaim.Holder] at hWr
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
  | confirmTarget _ _ _ _ _ _ _ _ _ _ hC =>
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
  | confirmTarget _ _ _ _ _ _ _ _ _ _ hC =>
    rw [ServerIntegration.step_confirm] at hC
    simp [s, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner] at hC
  | expireTarget hE =>
    rw [ServerIntegration.step_expire] at hE; simp [s, initialState] at hE
  | releaseTarget _ _ _ _ _ hR =>
    rw [ServerIntegration.step_release] at hR
    simp [s, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner] at hR
  | _ => rfl

/-- Negative control 11 (system-level on genuinely REACHABLE state `w4_s6a_pushed`):
even when `w4_s6a_pushed.reservedMembers 3 = some 1` still retains task 3 (withdrawn
via `withdrawAfterReserve` while target gen 1 was active) AND target gen 1 is ready
to confirm (`remote = ⟨1, true, 1, some 1, w4RosterPost⟩`), NO `MultiTakeoverStep`
from `w4_s6a_pushed` (including `confirmTarget` by SAME gen 1!) can attach a receipt
to task 3 or include task 3 in `committedExecs`. -/
theorem refuse_receipt_after_post_reserve_withdrawal :
    Path MultiTakeoverStep (initialState witnessBounds goals4 1) w4_s6a_pushed ∧
    w4_s6a_pushed.reservedMembers 3 = some 1 ∧
    ∀ s', MultiTakeoverStep w4_s6a_pushed s' →
      (∀ m', s'.members[2]? = some m' → m'.receiptGen = none ∧ m'.receiptMemberGen = none) ∧
      (∀ g ce, s'.committedExecs g = some ce → ce.memberGens 3 = none) := by
  have hInv : MultiInv w4_s6a_pushed :=
    path_preserves_inv w4_s6a_pushed_reachable.1 (initialState_inv witnessBounds goals4 1)
  refine ⟨w4_s6a_pushed_reachable.1, w4_s6a_pushed_reachable.2, fun s' hStep => ?_⟩
  have hLen : s'.members.length = 4 := by
    have hG := (multi_takeover_step_preserves_intent hStep).1
    simpa [MultiTakeoverModel.goals, w4_s6a_pushed, w4MembersPost] using congrArg List.length hG.symm
  obtain ⟨m', hGet'⟩ : ∃ m', s'.members[2]? = some m' :=
    ⟨s'.members[2], List.getElem?_eq_getElem (by omega)⟩
  obtain ⟨_, hRg, hRm, hExcl⟩ := archived_slot_excluded_step hStep hInv (i := 2) (m1 := w4M2w) rfl hGet' rfl
  refine ⟨fun x hx => by rw [hGet'] at hx; cases hx; exact ⟨hRg, hRm⟩, ?_⟩
  intro g ce hce
  exact hExcl g ce hce rfl

/-- Negative control 12: forged/unauthorized `ArchiveRecord` inputs (missing reason,
missing decision reference, or `.completed` on a non-done card) are rejected by
`CancelEvidenceGuard`, and non-group slots (`inGroup = false`) are rejected by
`MemberDelivery.retainWithdrawal`. -/
theorem refuse_unauthorized_archive_record (m : MemberSlot) (rec : ArchiveRecord)
    (hBad : rec.reason = false ∨ rec.reference ≠ .authorized ∨ rec.result ≠ .cancelled ∨ rec.column ≠ 5) :
    ¬CancelEvidenceGuard m rec ∧ memberAccepts "retainWithdrawal" [false, true] = false := by
  refine ⟨?_, by decide⟩
  intro hGuard
  obtain ⟨hEq, _⟩ := cancelEvidenceGuard_extract hGuard
  subst hEq
  rcases hBad with h | h | h | h
  · cases h
  · exact h rfl
  · exact h rfl
  · exact h rfl

/-- Positive witness for post-push, pre-confirmation deliverable member takeover
(`PMQA-011` Scheme 1): from genuinely reachable `w4_s8c_clean` (where push
`0 → 1` already landed `[(1, 2), (2, 2), (4, 1)]` at `target.ph = 2` before
confirmation), deliverable member #1 (slot 0) lapses (`expireMember`) and is
taken over (`takeoverMember`, `gen 2 → 3`). At the resulting state `sTk`:
- `remoteRosterClean sTk.remote sTk.members = false` (mirroring
  `integration_validation.go:203-205` refusing confirmation on stale gen 2);
- `¬ RemoteTainted sTk` and `NoCancelLanded sTk` (earlier deliverable gen-2
  history is legitimate, NOT taint);
- `multi_takeover_reachable_progress` converges from `sTk` to a terminal state
  `t` with `multiOutcomes t = some goals4`, cumulative Git history still
  containing `(1, 2)`, zero withdrawn `#3` entries anywhere in `landedRoster`,
  and `t.remote.advances ≤ 2` (re-pushing `1 → 2` cleanly and confirming!). -/
theorem post_push_member_takeover_reintegrates_and_confirms :
    ∃ sTk t : MultiState,
      Path MultiTakeoverStep (initialState witnessBounds goals4 1) sTk ∧
      Path MultiTakeoverStep sTk t ∧
      sTk.remote.ref = 1 ∧
      (1, 2) ∈ sTk.remote.landedRoster ∧
      remoteRosterClean sTk.remote sTk.members = false ∧
      ¬ RemoteTainted sTk ∧
      NoCancelLanded sTk ∧
      multiOutcomes t = some goals4 ∧
      (1, 2) ∈ t.remote.landedRoster ∧
      (∀ g', (3, g') ∉ t.remote.landedRoster) ∧
      t.remote.advances ≤ 2 := by
  let m0Exp : MemberSlot := { w4M0 with claim := { w4M0.claim with live := false } }
  let m0Tk : MemberSlot := { m0Exp with claim := { m0Exp.claim with st := 2, gen := 3, live := true }, cycleBound := false }
  let sExp : MultiState := { w4_s8c_clean with members := [m0Exp, w4M1, w4M2w, reviewSlot 4 .deliver] }
  let sTk : MultiState := { sExp with members := [m0Tk, w4M1, w4M2w, reviewSlot 4 .deliver] }
  have hExp : MultiTakeoverStep w4_s8c_clean sExp := by
    have hE : step ServerClaim.M w4_s8c_clean.bounds.claimParams (ServerClaim.enc w4M0.claim)
        ⟨"expire", []⟩ = some (ServerClaim.enc m0Exp.claim) := by
      rw [ServerClaim.step_expire]; rfl
    exact MultiTakeoverStep.expireMember (s := w4_s8c_clean) (idx := 0) (m := w4M0) rfl hE
  have hTk : MultiTakeoverStep sExp sTk := by
    have hT : step ServerClaim.M sExp.bounds.claimParams (ServerClaim.enc m0Exp.claim)
        ⟨"takeover", [natV 2, boolV true, boolV false, natV 2, natV 2]⟩ =
        some (ServerClaim.enc m0Tk.claim) := by
      rw [ServerClaim.step_takeover]
      simp [sExp, w4_s8c_clean, w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, w4_s6a,
        initialState, witnessBounds, MultiBounds.claimParams, ServerClaim.Valid, m0Exp, m0Tk, w4M0, reviewSlot]
    exact MultiTakeoverStep.takeoverMember (s := sExp) (idx := 0) (m := m0Exp) 2 2 2 false rfl hT
  let pToTk : Path MultiTakeoverStep (initialState witnessBounds goals4 1) sTk :=
    w4_s8c_clean_reachable.append (.cons hExp (.cons hTk (.nil _)))
  have hNotClean : remoteRosterClean sTk.remote sTk.members = false := by
    cases h : remoteRosterClean sTk.remote sTk.members
    · rfl
    · have hEq := (remoteRosterClean_extract h).2.1
      have hMem : (1, 2) ∈ rosterPairs sTk.members := by
        rw [← hEq]; simp [sTk, sExp, w4_s8c_clean, w4RosterPost]
      rw [rosterPairs, List.mem_filterMap] at hMem
      rcases hMem with ⟨m, hm, hSome⟩
      simp only [sTk, List.mem_cons, List.not_mem_nil, or_false] at hm
      rcases hm with rfl | rfl | rfl | rfl <;>
        (split at hSome <;> simp [m0Tk, m0Exp, w4M0, w4M1, w4M2w, reviewSlot] at hSome)
  have hNoTaint : ¬ RemoteTainted sTk := by
    rintro ⟨p, hp, m, hm, hId, h5⟩
    simp only [sTk, sExp, w4_s8c_clean, w4RosterPost, List.mem_cons, List.not_mem_nil, or_false] at hp hm
    rcases hm with rfl | rfl | rfl | rfl
    · simp [m0Tk, m0Exp, w4M0, reviewSlot] at h5
    · simp [w4M1, reviewSlot] at h5
    · rcases hp with rfl | rfl | rfl <;> simp [w4M2w, reviewSlot] at hId
    · simp [reviewSlot] at h5
  have hNoCan : NoCancelLanded sTk := by
    intro p hp m hm hId hCan
    simp only [sTk, sExp, w4_s8c_clean, w4RosterPost, List.mem_cons, List.not_mem_nil, or_false] at hp hm
    rcases hm with rfl | rfl | rfl | rfl
    · simp [m0Tk, m0Exp, w4M0, reviewSlot] at hCan
    · simp [w4M1, reviewSlot] at hCan
    · rcases hp with rfl | rfl | rfl <;> simp [w4M2w, reviewSlot] at hId
    · simp [reviewSlot] at hCan
  have hRoomTk : HasSuffixRoom sTk := by
    refine ⟨by decide, by decide, by decide, fun m hm => ?_⟩
    simp only [sTk, List.mem_cons, List.not_mem_nil, or_false] at hm
    rcases hm with rfl | rfl | rfl | rfl <;>
      simp [sTk, sExp, w4_s8c_clean, w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, w4_s6a,
        initialState, witnessBounds, m0Tk, m0Exp, w4M0, w4M1, w4M2w, reviewSlot, initDispatch]
  obtain ⟨t, pSuf, hOut, _, _, _, hAdvLe, hNoCanT, _, _⟩ :=
    multi_takeover_reachable_progress witnessBounds goals4 1 pToTk ⟨hRoomTk, hNoCan⟩
  have hIn12 : (1, 2) ∈ sTk.remote.landedRoster := by simp [sTk, sExp, w4_s8c_clean, w4RosterPost]
  have hNo3T : ∀ g', (3, g') ∉ t.remote.landedRoster := by
    intro g' hIn
    have hInt := multi_takeover_preserves_intent pSuf
    have hLenT : t.members.length = 4 := by
      simpa [MultiTakeoverModel.goals, sTk] using congrArg List.length hInt.1.symm
    have h2T : t.members[2]? = some t.members[2] := List.getElem?_eq_getElem (by omega)
    have hId3 : t.members[2].taskID = 3 := by
      have hEq := congrArg (fun xs => xs[2]?) hInt.2.1
      simp only [List.getElem?_map, h2T, Option.map_some, sTk, w4M2w, reviewSlot,
        List.getElem?_cons_succ, List.getElem?_cons_zero, Option.some.injEq] at hEq
      exact hEq.symm
    have hG3 : t.members[2].goal = .cancel := by
      have hEq := congrArg (fun xs => xs[2]?) hInt.1
      simp only [MultiTakeoverModel.goals, List.getElem?_map, h2T, Option.map_some, sTk, w4M2w,
        reviewSlot, List.getElem?_cons_succ, List.getElem?_cons_zero, Option.some.injEq] at hEq
      exact hEq.symm
    exact hNoCanT (3, g') hIn t.members[2] (List.getElem_mem (by omega)) hId3 hG3
  exact ⟨sTk, t, pToTk, pSuf, rfl, hIn12, hNotClean, hNoTaint, hNoCan, hOut,
    path_landedRoster_subset pSuf (1, 2) hIn12, hNo3T, hAdvLe⟩

/-! ## Audit registry for `formal/Audit.lean` -/

def audited : List Lean.Name :=
  [ ``multi_takeover_step_preserves_intent,
    ``multi_takeover_preserves_intent,
    ``standingReviewSlot_extract,
    ``doneResult_extract,
    ``cancelEvidenceGuard_extract,
    ``hasCurrentReceipt_extract,
    ``initialState_inv,
    ``step_preserves_inv,
    ``path_preserves_inv,
    ``multi_takeover_authority_safety,
    ``guarded_intent_and_confirm_require_active_authority,
    ``tainted_remote_permanently_blocks_confirm,
    ``confirmed_remote_excludes_withdrawn,
    ``withdrawn_member_excluded_from_confirm,
    ``multi_push_advances_match_ref,
    ``multi_takeover_reachable_progress,
    ``multi_takeover_reachable_split_progress,
    ``continue_standing_reservation,
    ``finish_ready,
    ``standing_at_ceiling_progress,
    ``multi_takeover_four_member_witness,
    ``multi_takeover_post_reserve_withdraw_same_gen_confirm_witness,
    ``post_push_member_takeover_reintegrates_and_confirms,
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
