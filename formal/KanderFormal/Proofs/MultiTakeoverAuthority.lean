import KanderFormal.Proofs.MultiTakeoverSafety

namespace KanderFormal.Proofs.MultiTakeoverProgress

open KanderFormal Machines WorkflowProgress WorkflowRecords MultiTakeoverModel KanderFormal.Proofs.ProofKit

private theorem same_other_slot {s : MultiState} (idx : Nat) (m m' : MemberSlot)
    (hGet : s.members[idx]? = some m) (hG : m.claim.gen ≤ m'.claim.gen) (hR : m.cardRev ≤ m'.cardRev) :
    ∀ (i : Nat) (m1 m2 : MemberSlot), s.members[i]? = some m1 →
      (setSlot s.members idx m')[i]? = some m2 →
      m1.claim.gen ≤ m2.claim.gen ∧ m1.cardRev ≤ m2.cardRev := by
  intro i m1 m2 h1 h2
  by_cases hi : i = idx
  · subst hi; rw [hGet] at h1; cases h1
    simp only [setSlot, List.getElem?_set_self (List.getElem?_eq_some_iff.mp hGet).1, Option.some.injEq] at h2
    subst h2; exact ⟨hG, hR⟩
  · simp only [setSlot, List.getElem?_set_ne (Ne.symm hi)] at h2
    rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩

private theorem same_members_mono {ms : List MemberSlot} :
    ∀ (i : Nat) (m1 m2 : MemberSlot), ms[i]? = some m1 → ms[i]? = some m2 →
      m1.claim.gen ≤ m2.claim.gen ∧ m1.cardRev ≤ m2.cardRev := by
  intro _ _ _ h1 h2; rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩

theorem step_monotone {s t : MultiState} (h : MultiTakeoverStep s t) (hInv : MultiInv s) :
    s.coord.gen ≤ t.coord.gen ∧
    s.target.gen ≤ t.target.gen ∧
    s.target.rev ≤ t.target.rev ∧
    (∀ (i : Nat) (m1 m2 : MemberSlot), s.members[i]? = some m1 → t.members[i]? = some m2 →
      m1.claim.gen ≤ m2.claim.gen ∧ m1.cardRev ≤ m2.cardRev) ∧
    (∀ g ce, s.committedExecs g = some ce → t.committedExecs g = some ce) := by
  cases h with
  | advanceToTodo hGet _ _ | prepareWrap hGet _ _ _ _ _ | endWrap _ _ hGet _ | acceptWrap _ _ hGet _ _ _ _ =>
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, same_other_slot _ _ _ hGet (Nat.le_refl _) (Nat.le_refl _), fun _ _ hx => hx⟩
  | submitMember _ _ hGet _ _ _ _ _ _ _ | editSpec _ hGet _ _ | republishMember _ _ hGet _ _ _ _ _ _ _ =>
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, same_other_slot _ _ _ hGet (Nat.le_refl _) (Nat.le_succ _), fun _ _ hx => hx⟩
  | claimMember publish hGet _ _ hClaim =>
    unpack_step ServerClaim.step_claim using ServerClaim.enc_inj at hClaim
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, same_other_slot _ _ _ hGet (Nat.le_succ _) (by dsimp; split <;> omega), fun _ _ hx => hx⟩
  | @archiveCancelMember idx m c' cl' _ hGet _ _ _ _ _ hClaim =>
    have hGenEq : cl'.gen = m.claim.gen := by
      rcases hClaim with ⟨_, rfl⟩ | ⟨_, hLeave⟩
      · rfl
      · unpack_step ServerClaim.step_leave using ServerClaim.enc_inj at hLeave; rfl
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, same_other_slot _ _ _ hGet (by dsimp; omega) (Nat.le_refl _), fun _ _ hx => hx⟩
  | withdrawAfterReserve _ hGet _ _ _ _ _ _ _ hLeave | finishMember _ _ _ hGet _ _ _ _ _ _ _ _ hLeave _ =>
    unpack_step ServerClaim.step_leave using ServerClaim.enc_inj at hLeave
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, same_other_slot _ _ _ hGet (Nat.le_refl _) (Nat.le_refl _), fun _ _ hx => hx⟩
  | expireMember hGet hExp =>
    unpack_step ServerClaim.step_expire using ServerClaim.enc_inj at hExp
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, same_other_slot _ _ _ hGet (Nat.le_refl _) (Nat.le_refl _), fun _ _ hx => hx⟩
  | renewMember _ _ hGet hRen =>
    unpack_step ServerClaim.step_renew using ServerClaim.enc_inj at hRen
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, same_other_slot _ _ _ hGet (Nat.le_refl _) (Nat.le_refl _), fun _ _ hx => hx⟩
  | releaseMember _ _ hGet hRel =>
    unpack_step ServerClaim.step_release using ServerClaim.enc_inj at hRel
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, same_other_slot _ _ _ hGet (Nat.le_refl _) (Nat.le_refl _), fun _ _ hx => hx⟩
  | auditMember _ hGet hAud =>
    unpack_step ServerClaim.step_audit using ServerClaim.enc_inj at hAud
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, same_other_slot _ _ _ hGet (Nat.le_succ _) (Nat.le_refl _), fun _ _ hx => hx⟩
  | takeoverMember _ _ _ _ hGet hTk | reclaimMember _ _ _ _ hGet _ _ hTk =>
    unpack_step ServerClaim.step_takeover using ServerClaim.enc_inj at hTk
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, same_other_slot _ _ _ hGet (Nat.le_succ _) (Nat.le_refl _), fun _ _ hx => hx⟩
  | claimCoord _ _ _ hClaim =>
    rw [ServerGroupLease.step_claim] at hClaim; simp only [Bool.false_eq_true, ↓reduceIte] at hClaim
    split at hClaim
    · have hEq := (ServerGroupLease.enc_inj (Option.some.inj hClaim)).symm; subst hEq
      exact ⟨Nat.le_succ _, Nat.le_refl _, Nat.le_refl _, same_members_mono, fun _ _ hx => hx⟩
    · cases hClaim
  | renewCoord _ _ hRen =>
    unpack_step ServerGroupLease.step_renew using ServerGroupLease.enc_inj at hRen
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, same_members_mono, fun _ _ hx => hx⟩
  | expireCoord hExp =>
    unpack_step ServerGroupLease.step_expire using ServerGroupLease.enc_inj at hExp
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, same_members_mono, fun _ _ hx => hx⟩
  | stopCoord _ _ hObs =>
    unpack_step ServerGroupLease.step_observe using ServerGroupLease.enc_inj at hObs
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, same_members_mono, fun _ _ hx => hx⟩
  | releaseCoord _ _ hRel =>
    unpack_step ServerGroupLease.step_release using ServerGroupLease.enc_inj at hRel
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, same_members_mono, fun _ _ hx => hx⟩
  | reserveDirect _ _ _ _ _ _ _ _ _ _ _ _ _ hClaim | reserveFromUpload _ _ _ _ _ _ _ _ _ _ _ _ _ _ _ _ _ hClaim =>
    unpack_step ServerIntegration.step_claim using ServerIntegration.enc_inj at hClaim
    exact ⟨Nat.le_refl _, Nat.le_succ _, Nat.le_succ _, same_members_mono, fun _ _ hx => hx⟩
  | renewTarget _ _ _ _ hRen =>
    unpack_step ServerIntegration.step_renew using ServerIntegration.enc_inj at hRen
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, same_members_mono, fun _ _ hx => hx⟩
  | expireTarget hExp =>
    unpack_step ServerIntegration.step_expire using ServerIntegration.enc_inj at hExp
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, same_members_mono, fun _ _ hx => hx⟩
  | releaseTarget _ _ _ _ _ hRel =>
    unpack_step ServerIntegration.step_release using ServerIntegration.enc_inj at hRel
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_succ _, same_members_mono, fun _ _ hx => hx⟩
  | recordPushIntent _ _ _ _ _ _ _ hPush =>
    unpack_step ServerIntegration.step_pushing using ServerIntegration.enc_inj at hPush
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_succ _, same_members_mono, fun _ _ hx => hx⟩
  | confirmTarget _ _ _ _ _ _ _ _ _ _ hConf =>
    unpack_step ServerIntegration.step_confirm using ServerIntegration.enc_inj at hConf with hCond
    have hSt1 : s.target.st = 1 := hCond.2.2.2.2.2.1.2.1
    refine ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_succ _, ?_, ?_⟩
    · intro i m1 m2 h1 h2
      simp only [attachReceipts, List.getElem?_map, h1, Option.map_some, Option.some.injEq] at h2
      subst h2; split <;> exact ⟨Nat.le_refl _, Nat.le_refl _⟩
    · intro g ce hce
      have hLt := (hInv.committedValid g ce hce).2.2.1 hSt1
      simp [Nat.ne_of_lt hLt, hce]
  | sealReview _ _ _ | startPagedUpload _ _ _ _ _ _ _ _ | storeUploadPart _ _ _ _
  | repeatUploadPart _ _ _ _ | expireUpload _ _ | refreshUpload _ _ _ | abortUpload _
  | applyCurrentPush _ _ _ _ | applyRacedPush _ _ _ =>
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, same_members_mono, fun _ _ hx => hx⟩

theorem multi_takeover_authority_safety {s t : MultiState}
    (hInv : MultiInv s) (p : Path MultiTakeoverStep s t) :
    s.coord.gen ≤ t.coord.gen ∧
    s.target.gen ≤ t.target.gen ∧
    s.target.rev ≤ t.target.rev ∧
    (∀ (i : Nat) (m1 m2 : MemberSlot), s.members[i]? = some m1 → t.members[i]? = some m2 →
      m1.claim.gen ≤ m2.claim.gen ∧ m1.cardRev ≤ m2.cardRev) ∧
    (∀ g ce, s.committedExecs g = some ce → t.committedExecs g = some ce) ∧
    (∀ hdr gOld tgOld, gOld < t.coord.gen →
      step ServerGroupLease.M t.bounds.coordParams (ServerGroupLease.enc t.coord)
        ⟨"require", [boolV hdr, natV gOld, natV tgOld]⟩ = none ∧
      step ServerGroupLease.M t.bounds.coordParams (ServerGroupLease.enc t.coord)
        ⟨"standing", [natV gOld]⟩ = none) ∧
    (∀ hdr gOld tgOld c al ag ae ac, gOld < t.target.gen →
      step ServerIntegration.M t.bounds.targetParams (ServerIntegration.enc t.target)
        ⟨"requireOwner", [boolV hdr, natV gOld, natV tgOld, boolV c]⟩ = none ∧
      step ServerIntegration.M t.bounds.targetParams (ServerIntegration.enc t.target)
        ⟨"guard", [boolV hdr, natV gOld, natV tgOld, boolV c, boolV al, natV ag,
          boolV ae, boolV ac, boolV true, boolV true]⟩ = none) ∧
    (∀ (i : Nat) (m1 m2 : MemberSlot) (gOld tgOld : Nat),
      s.members[i]? = some m1 → t.members[i]? = some m2 → gOld < m2.claim.gen →
      step ServerClaim.M t.bounds.claimParams (ServerClaim.enc m2.claim)
        ⟨"standing", [natV gOld]⟩ = none ∧
      step ServerClaim.M t.bounds.claimParams (ServerClaim.enc m2.claim)
        ⟨"write", [natV gOld, natV tgOld, boolV false]⟩ = none) ∧
    ((∀ g1 g2,
        step ServerGroupLease.M t.bounds.coordParams (ServerGroupLease.enc t.coord) ⟨"standing", [natV g1]⟩ ≠ none →
        step ServerGroupLease.M t.bounds.coordParams (ServerGroupLease.enc t.coord) ⟨"standing", [natV g2]⟩ ≠ none →
        g1 = g2) ∧
     (∀ g1 g2 ag1 ag2,
        step ServerIntegration.M t.bounds.targetParams (ServerIntegration.enc t.target)
          ⟨"guard", [boolV true, natV g1, natV g1, boolV true, boolV true, natV ag1, boolV true, boolV true, boolV true, boolV true]⟩ ≠ none →
        step ServerIntegration.M t.bounds.targetParams (ServerIntegration.enc t.target)
          ⟨"guard", [boolV true, natV g2, natV g2, boolV true, boolV true, natV ag2, boolV true, boolV true, boolV true, boolV true]⟩ ≠ none →
        g1 = g2 ∧ ag1 = ag2) ∧
     (∀ (i : Nat) (m : MemberSlot) (g1 g2 : Nat), t.members[i]? = some m →
        step ServerClaim.M t.bounds.claimParams (ServerClaim.enc m.claim) ⟨"standing", [natV g1]⟩ ≠ none →
        step ServerClaim.M t.bounds.claimParams (ServerClaim.enc m.claim) ⟨"standing", [natV g2]⟩ ≠ none →
        g1 = g2)) := by
  have hMono : s.coord.gen ≤ t.coord.gen ∧ s.target.gen ≤ t.target.gen ∧ s.target.rev ≤ t.target.rev ∧
      (∀ (i : Nat) (m1 m2 : MemberSlot), s.members[i]? = some m1 → t.members[i]? = some m2 →
        m1.claim.gen ≤ m2.claim.gen ∧ m1.cardRev ≤ m2.cardRev) ∧
      (∀ g ce, s.committedExecs g = some ce → t.committedExecs g = some ce) := by
    induction p with
    | nil => exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, same_members_mono, fun _ _ hx => hx⟩
    | @cons a b c e rest ih =>
      have hInvB := step_preserves_inv e hInv
      obtain ⟨hc1, ht1, hr1, hm1, hce1⟩ := step_monotone e hInv
      obtain ⟨hc2, ht2, hr2, hm2, hce2⟩ := ih hInvB
      have hLenAB : a.members.length = b.members.length := by
        simpa [MultiTakeoverModel.goals] using congrArg List.length (multi_takeover_step_preserves_intent e).1
      refine ⟨Nat.le_trans hc1 hc2, Nat.le_trans ht1 ht2, Nat.le_trans hr1 hr2, ?_, fun g ce h => hce2 g ce (hce1 g ce h)⟩
      intro i m1 m3 h1 h3
      have hLtB : i < b.members.length := hLenAB ▸ (List.getElem?_eq_some_iff.mp h1).1
      obtain ⟨g12, r12⟩ := hm1 i m1 b.members[i] h1 (List.getElem?_eq_getElem hLtB)
      obtain ⟨g23, r23⟩ := hm2 i b.members[i] m3 (List.getElem?_eq_getElem hLtB) h3
      exact ⟨Nat.le_trans g12 g23, Nat.le_trans r12 r23⟩
  refine ⟨hMono.1, hMono.2.1, hMono.2.2.1, hMono.2.2.2.1, hMono.2.2.2.2, ?_, ?_, ?_, ?_⟩
  · intro hdr gOld tgOld hLt
    have hNe : gOld ≠ t.coord.gen := by omega
    exact ⟨by rw [ServerGroupLease.step_require]; simp [ServerGroupLease.Holder, hNe],
      by rw [ServerGroupLease.step_standing]; simp [ServerGroupLease.Standing, hNe.symm]⟩
  · intro hdr gOld tgOld c al ag ae ac hLt
    have hNe : gOld ≠ t.target.gen := by omega
    exact ⟨(ServerIntegration.stale_refused t.bounds.targetParams t.target hdr gOld tgOld c al ag ae ac (.inl hNe)).1,
      by rw [ServerIntegration.step_guard]; simp [ServerIntegration.Owner, hNe]⟩
  · intro i m1 m2 gOld tgOld _ _ hLt
    have hNe : gOld ≠ m2.claim.gen := by omega
    exact ⟨by rw [ServerClaim.step_standing]; simp [ServerClaim.Standing, hNe.symm],
      by rw [ServerClaim.step_write]; simp [ServerClaim.Holder, hNe]⟩
  · have ne_none : ∀ {α : Type _} {P : Prop} [Decidable P] {x : α}, (if P then some x else none) ≠ none → P :=
      fun h => by split at h; assumption; exact absurd rfl h
    refine ⟨?_, ?_, ?_⟩
    · intro g1 g2 h1 h2
      rw [ServerGroupLease.step_standing] at h1 h2
      exact (ne_none h1).2.2.symm.trans (ne_none h2).2.2
    · intro g1 g2 ag1 ag2 h1 h2
      rw [ServerIntegration.step_guard] at h1 h2
      have hc1 := ne_none h1; have hc2 := ne_none h2
      simp [ServerIntegration.Owner, ServerIntegration.Actor] at hc1 hc2; omega
    · intro i m g1 g2 _ h1 h2
      rw [ServerClaim.step_standing] at h1 h2
      exact (ne_none h1).2.2.symm.trans (ne_none h2).2.2

theorem guarded_intent_and_confirm_require_active_authority {s : MultiState} (hInv : MultiInv s) :
    (∀ (idx : Nat) (att : InFlightAttempt), s.inFlightPushes[idx]? = some att →
      step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord) ⟨"standing", [natV att.authGen]⟩ =
        some (ServerGroupLease.enc s.coord) →
      step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"guard", [boolV true, natV att.execGen, natV att.execGen, boolV true, boolV true,
          natV att.authGen, boolV true, boolV true, boolV true, boolV true]⟩ =
        some (ServerIntegration.enc s.target) →
      att.execGen = s.target.gen ∧ att.authGen = s.coord.gen ∧ s.coord.st = 1 ∧ s.target.st = 1) ∧
    (∀ (att : InFlightAttempt),
      step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"guard", [boolV true, natV att.execGen, natV att.execGen, boolV true, boolV true,
          natV att.authGen, boolV true, boolV true, boolV true, boolV true]⟩ = none →
      ∀ expRev room it',
        step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
          ⟨"confirm", [boolV true, natV att.execGen, natV att.execGen, boolV true, boolV true,
            natV att.authGen, boolV true, boolV true, natV expRev, boolV room,
            boolV true, boolV true, boolV true]⟩ ≠ some (ServerIntegration.enc it')) ∧
    (∀ g tg ag expRev room it',
      remoteRosterClean s.remote s.members = true →
      step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord) ⟨"standing", [natV ag]⟩ =
        some (ServerGroupLease.enc s.coord) →
      step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"guard", [boolV true, natV g, natV tg, boolV true, boolV true, natV ag,
          boolV true, boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc s.target) →
      step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"confirm", [boolV true, natV g, natV tg, boolV true, boolV true, natV ag,
          boolV true, boolV true, natV expRev, boolV room, boolV true, boolV true, boolV true]⟩ =
        some (ServerIntegration.enc it') →
      g = s.target.gen ∧ ag = s.coord.gen ∧ s.coord.st = 1 ∧ s.target.st = 1 ∧
      s.remote.reviewed = true ∧ s.remote.advances = s.remote.ref ∧ 0 < s.remote.ref ∧
      s.remote.lastRoster = rosterPairs s.members) := by
  have hStandGuard : ∀ g tg ag,
      step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord) ⟨"standing", [natV ag]⟩ = some (ServerGroupLease.enc s.coord) →
      step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"guard", [boolV true, natV g, natV tg, boolV true, boolV true, natV ag, boolV true, boolV true, boolV true, boolV true]⟩ =
        some (ServerIntegration.enc s.target) →
      g = s.target.gen ∧ ag = s.coord.gen ∧ s.coord.st = 1 ∧ s.target.st = 1 := by
    intro g tg ag hCoord hGuard
    unpack_step ServerGroupLease.step_standing using ServerGroupLease.enc_inj at hCoord with hc
    unpack_step ServerIntegration.step_guard using ServerIntegration.enc_inj at hGuard with hg
    simp [ServerGroupLease.Standing, ServerIntegration.Owner, ServerIntegration.Actor] at hc hg; omega
  refine ⟨fun _ att _ hC hG => hStandGuard att.execGen att.execGen att.authGen hC hG, ?_, ?_⟩
  · intro att hFenced expRev room it' hConf
    unpack_step ServerIntegration.step_confirm using ServerIntegration.enc_inj at hConf with hc
    rw [ServerIntegration.step_guard] at hFenced
    simp [MultiBounds.targetParams, ServerIntegration.Owner, ServerIntegration.Actor] at hc hFenced; omega
  · intro g tg ag _ _ _ hClean hCoord hGuard _
    obtain ⟨hRev, hRos, _⟩ := remoteRosterClean_extract hClean
    obtain ⟨h1, h2, h3, h4⟩ := hStandGuard g tg ag hCoord hGuard
    exact ⟨h1, h2, h3, h4, hRev, hInv.remoteMatch.1, hInv.remoteMatch.2.1.mp hRev, hRos⟩

theorem archived_slot_excluded_step {s t : MultiState} (h : MultiTakeoverStep s t)
    (hInv : MultiInv s) {i : Nat} {m1 m2 : MemberSlot}
    (h1 : s.members[i]? = some m1) (h2 : t.members[i]? = some m2)
    (h5 : m1.card.col = 5) :
    m2.card.col = 5 ∧ m2.receiptGen = none ∧ m2.receiptMemberGen = none ∧
    ∀ g ce, t.committedExecs g = some ce → s.committedExecs g = none →
      ce.memberGens m1.taskID = none := by
  have hArch1 := (hInv.membersValid m1 (List.mem_of_getElem? h1)).archivedProps h5
  have hSameSlot : ∀ (idx : Nat) (m m' : MemberSlot),
      s.members[idx]? = some m →
      (i = idx → m'.card.col = 5 ∧ m'.receiptGen = none ∧ m'.receiptMemberGen = none) →
      (setSlot s.members idx m')[i]? = some m2 →
      m2.card.col = 5 ∧ m2.receiptGen = none ∧ m2.receiptMemberGen = none ∧
      ∀ g ce, s.committedExecs g = some ce → s.committedExecs g = none → ce.memberGens m1.taskID = none := by
    intro idx m m' hGet hIfEq h2'
    refine ⟨?_, ?_, ?_, fun _ _ hNew hOld => by rw [hOld] at hNew; cases hNew⟩ <;>
    · by_cases hi : i = idx
      · subst hi
        simp only [setSlot, List.getElem?_set_self (List.getElem?_eq_some_iff.mp hGet).1, Option.some.injEq] at h2'
        subst h2'; first | exact (hIfEq rfl).1 | exact (hIfEq rfl).2.1 | exact (hIfEq rfl).2.2
      · simp only [setSlot, List.getElem?_set_ne (Ne.symm hi)] at h2'
        rw [h1] at h2'; cases h2'; first | exact h5 | exact hArch1.2.2.2.2.1 | exact hArch1.2.2.2.2.2
  cases h with
  | advanceToTodo hGet hC _ | claimMember _ hGet hC _ _ | submitMember _ _ hGet hC _ _ _ _ _ _
  | editSpec _ hGet hC _ | republishMember _ _ hGet _ hC _ _ _ _ _ | archiveCancelMember _ hGet _ hC _ _ _ _
  | withdrawAfterReserve _ hGet _ hC _ _ _ _ _ _ | reclaimMember _ _ _ _ hGet hC _ _
  | prepareWrap hGet hC _ _ _ _ | acceptWrap _ _ hGet hC _ _ _ | finishMember _ _ _ hGet hC _ _ _ _ _ _ _ _ _ =>
    exact hSameSlot _ _ _ hGet (fun hi => by subst hi; rw [h1] at hGet; cases hGet; omega) h2
  | expireMember hGet _ | renewMember _ _ hGet _ | releaseMember _ _ hGet _
  | auditMember _ hGet _ | takeoverMember _ _ _ _ hGet _ | endWrap _ _ hGet _ =>
    exact hSameSlot _ _ _ hGet (fun hi => by subst hi; rw [h1] at hGet; cases hGet; exact ⟨h5, hArch1.2.2.2.2.1, hArch1.2.2.2.2.2⟩) h2
  | @confirmTarget it' _ _ _ _ _ _ _ _ _ _ _ =>
    simp only [attachReceipts, List.getElem?_map, h1, Option.map_some, Option.some.injEq] at h2
    rw [standingReviewSlot_false_of_col5 h5] at h2
    simp only [Bool.false_and, Bool.false_eq_true, ↓reduceIte] at h2; subst h2
    refine ⟨h5, hArch1.2.2.2.2.1, hArch1.2.2.2.2.2, fun g ce hNew hOld => ?_⟩
    by_cases hEqG : (g == it'.gen) = true
    · simp only [hEqG, ↓reduceIte, Option.some.injEq] at hNew; subst hNew
      exact confirmMemberMap_none_of_col5 hInv.idsOrdered (List.mem_of_getElem? h1) h5
    · simp only [Bool.not_eq_true] at hEqG; simp only [hEqG, Bool.false_eq_true, ↓reduceIte] at hNew
      rw [hOld] at hNew; cases hNew
  | _ =>
    rw [h1] at h2; cases h2
    exact ⟨h5, hArch1.2.2.2.2.1, hArch1.2.2.2.2.2, fun _ _ hNew hOld => by rw [hOld] at hNew; cases hNew⟩

theorem withdrawn_member_excluded_from_confirm {s t : MultiState}
    (hInv : MultiInv s) (p : Path MultiTakeoverStep s t)
    {i : Nat} {m1 m2 : MemberSlot}
    (h1 : s.members[i]? = some m1) (h2 : t.members[i]? = some m2)
    (h5 : m1.card.col = 5) :
    m2.card.col = 5 ∧ m2.receiptGen = none ∧ m2.receiptMemberGen = none ∧
    ∀ g ce, t.committedExecs g = some ce → s.committedExecs g = none →
      ce.memberGens m1.taskID = none := by
  induction p generalizing m1 with
  | nil =>
    rw [h1] at h2; cases h2
    have hA := (hInv.membersValid m2 (List.mem_of_getElem? h1)).archivedProps h5
    exact ⟨h5, hA.2.2.2.2.1, hA.2.2.2.2.2, fun _ _ hNew hOld => by rw [hOld] at hNew; cases hNew⟩
  | @cons a b c e rest ih =>
    have hInvB := step_preserves_inv e hInv
    have hLenAB : a.members.length = b.members.length := by
      simpa [MultiTakeoverModel.goals] using congrArg List.length (multi_takeover_step_preserves_intent e).1
    have hLtB : i < b.members.length := hLenAB ▸ (List.getElem?_eq_some_iff.mp h1).1
    have hMid : b.members[i]? = some b.members[i] := List.getElem?_eq_getElem hLtB
    have hIdEq : b.members[i].taskID = m1.taskID := by
      have hT := congrArg (fun xs => xs[i]?) (multi_takeover_step_preserves_intent e).2.1
      simp only [List.getElem?_map, h1, hMid, Option.map_some, Option.some.injEq] at hT; exact hT.symm
    obtain ⟨h5Mid, _, _, hStepEx⟩ := archived_slot_excluded_step e hInv h1 hMid h5
    obtain ⟨h5End, hRgEnd, hRmEnd, hRestEx⟩ := ih hInvB hMid h2 h5Mid
    refine ⟨h5End, hRgEnd, hRmEnd, fun g ce hNewC hNoneA => ?_⟩
    cases hB : b.committedExecs g with
    | none => rw [← hIdEq]; exact hRestEx g ce hNewC hB
    | some ceB =>
      have hSame := (multi_takeover_authority_safety hInvB rest).2.2.2.2.1 g ceB hB
      rw [hNewC] at hSame; cases hSame; exact hStepEx g ce hB hNoneA

end KanderFormal.Proofs.MultiTakeoverProgress
