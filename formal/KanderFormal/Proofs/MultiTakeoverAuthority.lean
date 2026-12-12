import KanderFormal.Proofs.MultiTakeoverSafety

/-! Generation/revision monotonicity, cross-path single-authority fencing across
arbitrary takeovers, post-reservation withdrawal receipt exclusion, and
at-most-once remote target advancement under multi-push Git CAS races. -/
namespace KanderFormal.Proofs.MultiTakeoverProgress

open KanderFormal Machines WorkflowProgress WorkflowRecords MultiTakeoverModel

private theorem same_other_slot {s : MultiState} (idx : Nat) (m m' : MemberSlot)
    (hGet : s.members[idx]? = some m) (hG : m.claim.gen ≤ m'.claim.gen) (hR : m.cardRev ≤ m'.cardRev) :
    ∀ (i : Nat) (m1 m2 : MemberSlot), s.members[i]? = some m1 →
      (setSlot s.members idx m')[i]? = some m2 →
      m1.claim.gen ≤ m2.claim.gen ∧ m1.cardRev ≤ m2.cardRev := by
  intro i m1 m2 h1 h2
  by_cases hi : i = idx
  · subst hi
    rw [hGet] at h1; cases h1
    have hLt := (List.getElem?_eq_some_iff.mp hGet).1
    simp only [setSlot, List.getElem?_set_self hLt, Option.some.injEq] at h2
    subst h2; exact ⟨hG, hR⟩
  · simp only [setSlot, List.getElem?_set_ne (Ne.symm hi)] at h2
    rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩

theorem step_monotone {s t : MultiState} (h : MultiTakeoverStep s t) (hInv : MultiInv s) :
    s.coord.gen ≤ t.coord.gen ∧
    s.target.gen ≤ t.target.gen ∧
    s.target.rev ≤ t.target.rev ∧
    (∀ (i : Nat) (m1 m2 : MemberSlot), s.members[i]? = some m1 → t.members[i]? = some m2 →
      m1.claim.gen ≤ m2.claim.gen ∧ m1.cardRev ≤ m2.cardRev) ∧
    (∀ g ce, s.committedExecs g = some ce → t.committedExecs g = some ce) := by
  cases h with
  | advanceToTodo hGet _ _ =>
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
      same_other_slot _ _ _ hGet (Nat.le_refl _) (Nat.le_refl _), fun _ _ hx => hx⟩
  | claimMember hGet _ _ hClaim =>
    rw [ServerClaim.step_claim] at hClaim
    split at hClaim
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hClaim)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
        same_other_slot _ _ _ hGet (Nat.le_succ _) (Nat.le_refl _), fun _ _ hx => hx⟩
    · cases hClaim
  | submitMember _ _ hGet _ _ _ _ _ _ _ =>
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
      same_other_slot _ _ _ hGet (Nat.le_refl _) (Nat.le_succ _), fun _ _ hx => hx⟩
  | republishMember _ _ hGet _ _ _ _ _ _ _ =>
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
      same_other_slot _ _ _ hGet (Nat.le_refl _) (Nat.le_succ _), fun _ _ hx => hx⟩
  | @archiveCancelMember idx m c' cl' _ hGet _ _ _ _ _ hClaim =>
    have hGenEq : cl'.gen = m.claim.gen := by
      rcases hClaim with ⟨_, rfl⟩ | ⟨_, hLeave⟩
      · rfl
      · rw [ServerClaim.step_leave] at hLeave
        split at hLeave
        · have hEq := (ServerClaim.enc_inj (Option.some.inj hLeave)).symm; subst hEq; rfl
        · cases hLeave
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
      same_other_slot _ _ _ hGet (by dsimp; omega) (Nat.le_refl _), fun _ _ hx => hx⟩
  | @withdrawAfterReserve idx m c' cl' _ hGet _ _ _ _ _ _ _ hLeave =>
    rw [ServerClaim.step_leave] at hLeave
    split at hLeave
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hLeave)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
        same_other_slot _ _ _ hGet (Nat.le_refl _) (Nat.le_refl _), fun _ _ hx => hx⟩
    · cases hLeave
  | expireMember hGet hExp =>
    rw [ServerClaim.step_expire] at hExp
    split at hExp
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hExp)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
        same_other_slot _ _ _ hGet (Nat.le_refl _) (Nat.le_refl _), fun _ _ hx => hx⟩
    · cases hExp
  | renewMember _ _ hGet hRen =>
    rw [ServerClaim.step_renew] at hRen
    split at hRen
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hRen)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
        same_other_slot _ _ _ hGet (Nat.le_refl _) (Nat.le_refl _), fun _ _ hx => hx⟩
    · cases hRen
  | releaseMember _ _ hGet hRel =>
    rw [ServerClaim.step_release] at hRel
    split at hRel
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hRel)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
        same_other_slot _ _ _ hGet (Nat.le_refl _) (Nat.le_refl _), fun _ _ hx => hx⟩
    · cases hRel
  | auditMember _ hGet hAud =>
    rw [ServerClaim.step_audit] at hAud
    split at hAud
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hAud)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
        same_other_slot _ _ _ hGet (Nat.le_succ _) (Nat.le_refl _), fun _ _ hx => hx⟩
    · cases hAud
  | takeoverMember _ _ _ _ hGet hTk =>
    rw [ServerClaim.step_takeover] at hTk
    split at hTk
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hTk)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
        same_other_slot _ _ _ hGet (Nat.le_succ _) (Nat.le_refl _), fun _ _ hx => hx⟩
    · cases hTk
  | reclaimMember _ _ _ _ hGet _ _ hTk =>
    rw [ServerClaim.step_takeover] at hTk
    split at hTk
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hTk)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
        same_other_slot _ _ _ hGet (Nat.le_succ _) (Nat.le_refl _), fun _ _ hx => hx⟩
    · cases hTk
  | claimCoord _ _ _ hClaim =>
    rw [ServerGroupLease.step_claim] at hClaim
    simp only [Bool.false_eq_true, ↓reduceIte] at hClaim
    split at hClaim
    · have hEq := (ServerGroupLease.enc_inj (Option.some.inj hClaim)).symm; subst hEq
      exact ⟨Nat.le_succ _, Nat.le_refl _, Nat.le_refl _,
        fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩,
        fun _ _ hx => hx⟩
    · cases hClaim
  | renewCoord _ _ hRen =>
    rw [ServerGroupLease.step_renew] at hRen
    split at hRen
    · have hEq := (ServerGroupLease.enc_inj (Option.some.inj hRen)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
        fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩,
        fun _ _ hx => hx⟩
    · cases hRen
  | expireCoord hExp =>
    rw [ServerGroupLease.step_expire] at hExp
    split at hExp
    · have hEq := (ServerGroupLease.enc_inj (Option.some.inj hExp)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
        fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩,
        fun _ _ hx => hx⟩
    · cases hExp
  | stopCoord _ _ hObs =>
    rw [ServerGroupLease.step_observe] at hObs
    split at hObs
    · have hEq := (ServerGroupLease.enc_inj (Option.some.inj hObs)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
        fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩,
        fun _ _ hx => hx⟩
    · cases hObs
  | releaseCoord _ _ hRel =>
    rw [ServerGroupLease.step_release] at hRel
    split at hRel
    · have hEq := (ServerGroupLease.enc_inj (Option.some.inj hRel)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
        fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩,
        fun _ _ hx => hx⟩
    · cases hRel
  | reserveDirect _ _ _ _ _ _ _ _ _ _ _ _ _ hClaim =>
    rw [ServerIntegration.step_claim] at hClaim
    split at hClaim
    · have hEq := (ServerIntegration.enc_inj (Option.some.inj hClaim)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_succ _, Nat.le_succ _,
        fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩,
        fun _ _ hx => hx⟩
    · cases hClaim
  | reserveFromUpload _ _ _ _ _ _ _ _ _ _ _ _ _ _ _ _ _ hClaim =>
    rw [ServerIntegration.step_claim] at hClaim
    split at hClaim
    · have hEq := (ServerIntegration.enc_inj (Option.some.inj hClaim)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_succ _, Nat.le_succ _,
        fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩,
        fun _ _ hx => hx⟩
    · cases hClaim
  | renewTarget _ _ _ _ hRen =>
    rw [ServerIntegration.step_renew] at hRen
    split at hRen
    · have hEq := (ServerIntegration.enc_inj (Option.some.inj hRen)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
        fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩,
        fun _ _ hx => hx⟩
    · cases hRen
  | expireTarget hExp =>
    rw [ServerIntegration.step_expire] at hExp
    split at hExp
    · have hEq := (ServerIntegration.enc_inj (Option.some.inj hExp)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
        fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩,
        fun _ _ hx => hx⟩
    · cases hExp
  | releaseTarget _ _ _ _ _ hRel =>
    rw [ServerIntegration.step_release] at hRel
    split at hRel
    · have hEq := (ServerIntegration.enc_inj (Option.some.inj hRel)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_succ _,
        fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩,
        fun _ _ hx => hx⟩
    · cases hRel
  | recordPushIntent _ _ _ _ _ _ _ hPush =>
    rw [ServerIntegration.step_pushing] at hPush
    split at hPush
    · have hEq := (ServerIntegration.enc_inj (Option.some.inj hPush)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_succ _,
        fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩,
        fun _ _ hx => hx⟩
    · cases hPush
  | confirmTarget _ _ _ _ _ _ _ _ _ _ hConf =>
    rw [ServerIntegration.step_confirm] at hConf
    split at hConf
    · rename_i hCond
      have hEq := (ServerIntegration.enc_inj (Option.some.inj hConf)).symm; subst hEq
      have hSt1 : s.target.st = 1 := hCond.2.2.2.2.2.1.2.1
      refine ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_succ _, ?_, ?_⟩
      · intro i m1 m2 h1 h2
        simp only [attachReceipts, List.getElem?_map, h1, Option.map_some, Option.some.injEq] at h2
        subst h2; split <;> exact ⟨Nat.le_refl _, Nat.le_refl _⟩
      · intro g ce hce
        have hLt := (hInv.committedValid g ce hce).2.2.1 hSt1
        have hNe : (g == s.target.gen) = false := by simp [Nat.ne_of_lt hLt]
        simp [hNe, hce]
    · cases hConf
  | prepareWrap hGet _ _ _ _ _ | endWrap _ _ hGet _ | acceptWrap _ _ hGet _ _ _ _ =>
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
      same_other_slot _ _ _ hGet (Nat.le_refl _) (Nat.le_refl _), fun _ _ hx => hx⟩
  | finishMember _ _ _ hGet _ _ _ _ _ _ _ _ hLeave _ =>
    rw [ServerClaim.step_leave] at hLeave
    split at hLeave
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hLeave)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
        same_other_slot _ _ _ hGet (Nat.le_refl _) (Nat.le_refl _), fun _ _ hx => hx⟩
    · cases hLeave
  | sealReview _ _ _ | startPagedUpload _ _ _ _ _ _ _ _ | storeUploadPart _ _ _ _
  | repeatUploadPart _ _ _ _ | expireUpload _ _ | refreshUpload _ _ _ | abortUpload _
  | applyCurrentPush _ _ _ _ | applyRacedPush _ _ _ =>
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
      fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩,
      fun _ _ hx => hx⟩

/-- Cross-path single-authority safety and monotonicity across arbitrary
`ServerClaim`, `ServerGroupLease`, and `ServerIntegration` handoffs:
1. Monotonicity of coordinator gen, target gen/rev, per-member claim gen/cardRev,
   and immutability of committed execution history.
2. Coordinator fencing: every prior coordinator generation `gOld < t.coord.gen`
   is fenced at `t` (combined with `s.coord.gen ≤ t.coord.gen`, this fences both
   generations already stale at `s` and the active holder at `s` after takeover
   `s.coord.gen < t.coord.gen`).
3. Target fencing: every prior target generation `gOld < t.target.gen` is fenced
   at `t` (fencing both pre-existing stale generations and `s.target.gen` after
   target takeover `s.target.gen < t.target.gen`).
4. Member fencing: every prior member claim generation `gOld < m2.claim.gen` is
   fenced at `t` (fencing both pre-existing stale generations and `m1.claim.gen`
   after holder takeover `m1.claim.gen < m2.claim.gen`).
5. Single-authority uniqueness at `t` across coordinator, target, and member kernels. -/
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
    | nil => exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
        fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩,
        fun _ _ hx => hx⟩
    | @cons a b c e rest ih =>
      have hInvB := step_preserves_inv e hInv
      obtain ⟨hc1, ht1, hr1, hm1, hce1⟩ := step_monotone e hInv
      obtain ⟨hc2, ht2, hr2, hm2, hce2⟩ := ih hInvB
      have hLenAB : a.members.length = b.members.length := by
        have hG := (multi_takeover_step_preserves_intent e).1
        simpa [MultiTakeoverModel.goals] using congrArg List.length hG
      refine ⟨Nat.le_trans hc1 hc2, Nat.le_trans ht1 ht2, Nat.le_trans hr1 hr2, ?_,
        fun g ce h => hce2 g ce (hce1 g ce h)⟩
      intro i m1 m3 h1 h3
      have hLtA : i < a.members.length := (List.getElem?_eq_some_iff.mp h1).1
      have hLtB : i < b.members.length := hLenAB ▸ hLtA
      obtain ⟨m2, h2⟩ : ∃ m2, b.members[i]? = some m2 := ⟨b.members[i], List.getElem?_eq_getElem hLtB⟩
      obtain ⟨g12, r12⟩ := hm1 i m1 m2 h1 h2
      obtain ⟨g23, r23⟩ := hm2 i m2 m3 h2 h3
      exact ⟨Nat.le_trans g12 g23, Nat.le_trans r12 r23⟩
  refine ⟨hMono.1, hMono.2.1, hMono.2.2.1, hMono.2.2.2.1, hMono.2.2.2.2, ?_, ?_, ?_, ?_⟩
  · intro hdr gOld tgOld hLt
    have hNe : gOld ≠ t.coord.gen := by omega
    constructor
    · rw [ServerGroupLease.step_require]
      simp [ServerGroupLease.Holder, hNe]
    · rw [ServerGroupLease.step_standing]
      simp [ServerGroupLease.Standing, hNe.symm]
  · intro hdr gOld tgOld c al ag ae ac hLt
    have hNe : gOld ≠ t.target.gen := by omega
    constructor
    · exact (ServerIntegration.stale_refused t.bounds.targetParams t.target hdr gOld tgOld c al ag ae ac (.inl hNe)).1
    · rw [ServerIntegration.step_guard]
      simp [ServerIntegration.Owner, hNe]
  · intro i m1 m2 gOld tgOld _ _ hLt
    have hNe : gOld ≠ m2.claim.gen := by omega
    constructor
    · rw [ServerClaim.step_standing]; simp [ServerClaim.Standing, hNe.symm]
    · rw [ServerClaim.step_write]; simp [ServerClaim.Holder, hNe]
  · refine ⟨?_, ?_, ?_⟩
    · intro g1 g2 h1 h2
      rw [ServerGroupLease.step_standing] at h1 h2
      split at h1
      · rename_i hc1
        split at h2
        · rename_i hc2; exact hc1.2.2.symm.trans hc2.2.2
        · exact absurd rfl h2
      · exact absurd rfl h1
    · intro g1 g2 ag1 ag2 h1 h2
      rw [ServerIntegration.step_guard] at h1 h2
      split at h1
      · rename_i hc1
        split at h2
        · rename_i hc2
          simp [ServerIntegration.Owner, ServerIntegration.Actor] at hc1 hc2
          omega
        · exact absurd rfl h2
      · exact absurd rfl h1
    · intro i m g1 g2 _ h1 h2
      rw [ServerClaim.step_standing] at h1 h2
      split at h1
      · rename_i hc1
        split at h2
        · rename_i hc2; exact hc1.2.2.symm.trans hc2.2.2
        · exact absurd rfl h2
      · exact absurd rfl h1

/-- Guard-dependent service push/confirm authority theorem:
1. Any `applyCurrentPush` requires standing coordinator & integration guard,
   forcing exact generation match `att.execGen = s.target.gen`, `att.authGen = s.coord.gen`,
   and active standing records `s.coord.st = 1 ∧ s.target.st = 1`.
2. Any `applyRacedPush` (fenced by `ServerIntegration.guard = none`) cannot pass
   `confirmTarget` for `(att.execGen, att.authGen)` on `s` or `s'`.
3. Any `confirmTarget` requires standing coordinator & integration guard plus
   `remoteRosterClean s.remote s.members = true` (giving `s.remote.reviewed = true`,
   `s.remote.advances = s.remote.ref`, `0 < s.remote.ref`, and exact live roster match). -/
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
      s.remote.landedRoster = rosterPairs s.members) := by
  refine ⟨?_, ?_, ?_⟩
  · intro idx att _ hCoord hGuard
    rw [ServerGroupLease.step_standing] at hCoord
    split at hCoord
    · rename_i hc
      rw [ServerIntegration.step_guard] at hGuard
      split at hGuard
      · rename_i hg
        simp [ServerGroupLease.Standing, ServerIntegration.Owner, ServerIntegration.Actor] at hc hg
        omega
      · cases hGuard
    · cases hCoord
  · intro att hFenced expRev room it' hConf
    rw [ServerIntegration.step_confirm] at hConf
    split at hConf
    · rename_i hc
      rw [ServerIntegration.step_guard] at hFenced
      simp [MultiBounds.targetParams, ServerIntegration.Owner, ServerIntegration.Actor] at hc hFenced
      omega
    · cases hConf
  · intro g tg ag expRev room it' hClean hCoord hGuard _
    obtain ⟨hRev, hRos⟩ := remoteRosterClean_extract hClean
    rw [ServerGroupLease.step_standing] at hCoord
    split at hCoord
    · rename_i hc
      rw [ServerIntegration.step_guard] at hGuard
      split at hGuard
      · rename_i hg
        simp [ServerGroupLease.Standing, ServerIntegration.Owner, ServerIntegration.Actor] at hc hg
        exact ⟨by omega, by omega, by omega, by omega, hRev, hInv.remoteMatch.1,
          hInv.remoteMatch.2.mp hRev, hRos⟩
      · cases hGuard
    · cases hCoord

/-- Content-level remote confirmation safety (`PMQA-005`):
whenever `confirmTarget`'s remote guards hold on a state satisfying `MultiInv s`:
1. `s.remote.reviewed = true` and `s.remote.landedRoster = rosterPairs s.members`;
2. unless the target was reserved as already-contained (`s.target.ct = true`),
   `s.remote.landedExecGen = some s.target.gen` (the confirmed remote commit was
   produced by the active generation's own push, not a stale fenced push);
3. NO withdrawn/archived member (`m.card.col = 5`) appears in `s.remote.landedRoster`
   or in `confirmMemberMap s.reservedMembers s.members`;
4. every `(tid, mgen) ∈ s.remote.landedRoster` matches a live standing review member
   in `s.members` and is recorded in `confirmMemberMap s.reservedMembers s.members`. -/
theorem confirmed_remote_excludes_withdrawn {s : MultiState} (hInv : MultiInv s)
    (hClean : remoteRosterClean s.remote s.members = true)
    (hRes : ∀ p ∈ s.remote.landedRoster, s.reservedMembers p.1 = some p.2)
    (hOwn : s.target.ct = true ∨ s.remote.landedExecGen = some s.target.gen) :
    s.remote.reviewed = true ∧
    s.remote.landedRoster = rosterPairs s.members ∧
    (s.target.ct = false → s.remote.landedExecGen = some s.target.gen) ∧
    (∀ m ∈ s.members, m.card.col = 5 →
      (∀ g', (m.taskID, g') ∉ s.remote.landedRoster) ∧
      confirmMemberMap s.reservedMembers s.members m.taskID = none) ∧
    (∀ tid mgen, (tid, mgen) ∈ s.remote.landedRoster →
      (∃ m ∈ s.members, m.taskID = tid ∧ standingReviewSlot m = true ∧ m.claim.gen = mgen) ∧
      confirmMemberMap s.reservedMembers s.members tid = some mgen) := by
  obtain ⟨hRev, hRos⟩ := remoteRosterClean_extract hClean
  refine ⟨hRev, hRos, ?_, ?_, ?_⟩
  · intro hCtF
    rcases hOwn with hCtT | hGen
    · rw [hCtF] at hCtT; cases hCtT
    · exact hGen
  · intro m hm h5
    refine ⟨fun g' hIn => ?_, confirmMemberMap_none_of_col5 hInv.idsOrdered hm h5⟩
    rw [hRos] at hIn
    obtain ⟨m', hm', hStand, hId, _⟩ := mem_rosterPairs_iff.mp hIn
    have hEq := unique_of_pairwise_taskID hInv.idsOrdered hm' hm hId
    subst hEq
    rw [standingReviewSlot_false_of_col5 h5] at hStand; cases hStand
  · intro tid mgen hIn
    have hInP : (tid, mgen) ∈ rosterPairs s.members := hRos ▸ hIn
    obtain ⟨m, hm, hStand, rfl, rfl⟩ := mem_rosterPairs_iff.mp hInP
    refine ⟨⟨m, hm, rfl, hStand, rfl⟩, ?_⟩
    unfold confirmMemberMap
    rw [find_unique_of_pairwise hInv.idsOrdered hm]
    simp [hStand, hRes (m.taskID, m.claim.gen) hIn]

/-- Single-step persistence of an archived/withdrawn slot and its exclusion from
every newly committed target execution (including post-reservation withdrawals
where `s.reservedMembers m.taskID = some oldGen`). -/
theorem archived_slot_excluded_step {s t : MultiState} (h : MultiTakeoverStep s t)
    (hInv : MultiInv s) {i : Nat} {m1 m2 : MemberSlot}
    (h1 : s.members[i]? = some m1) (h2 : t.members[i]? = some m2)
    (h5 : m1.card.col = 5) :
    m2.card.col = 5 ∧ m2.receiptGen = none ∧ m2.receiptMemberGen = none ∧
    ∀ g ce, t.committedExecs g = some ce → s.committedExecs g = none →
      ce.memberGens m1.taskID = none := by
  have hM1 := hInv.membersValid m1 (List.mem_of_getElem? h1)
  have hArch1 := hM1.archivedProps h5
  have hSameSlot : ∀ (idx : Nat) (m m' : MemberSlot),
      s.members[idx]? = some m →
      (i = idx → m'.card.col = 5 ∧ m'.receiptGen = none ∧ m'.receiptMemberGen = none) →
      (setSlot s.members idx m')[i]? = some m2 →
      m2.card.col = 5 ∧ m2.receiptGen = none ∧ m2.receiptMemberGen = none := by
    intro idx m m' hGet hIfEq h2'
    by_cases hi : i = idx
    · subst hi
      have hLt := (List.getElem?_eq_some_iff.mp hGet).1
      simp only [setSlot, List.getElem?_set_self hLt, Option.some.injEq] at h2'
      subst h2'; exact hIfEq rfl
    · simp only [setSlot, List.getElem?_set_ne (Ne.symm hi)] at h2'
      rw [h1] at h2'; cases h2'; exact ⟨h5, hArch1.2.2.2.2.1, hArch1.2.2.2.2.2⟩
  cases h with
  | advanceToTodo hGet h0 _ =>
    have hP := hSameSlot _ _ _ hGet (fun hi => by subst hi; rw [h1] at hGet; cases hGet; omega) h2
    exact ⟨hP.1, hP.2.1, hP.2.2, fun _ _ hNew hOld => by rw [hOld] at hNew; cases hNew⟩
  | claimMember hGet h1' _ _ =>
    have hP := hSameSlot _ _ _ hGet (fun hi => by subst hi; rw [h1] at hGet; cases hGet; omega) h2
    exact ⟨hP.1, hP.2.1, hP.2.2, fun _ _ hNew hOld => by rw [hOld] at hNew; cases hNew⟩
  | submitMember _ _ hGet h2' _ _ _ _ _ _ =>
    have hP := hSameSlot _ _ _ hGet (fun hi => by subst hi; rw [h1] at hGet; cases hGet; omega) h2
    exact ⟨hP.1, hP.2.1, hP.2.2, fun _ _ hNew hOld => by rw [hOld] at hNew; cases hNew⟩
  | republishMember _ _ hGet _ h3 _ _ _ _ _ =>
    have hP := hSameSlot _ _ _ hGet (fun hi => by subst hi; rw [h1] at hGet; cases hGet; omega) h2
    exact ⟨hP.1, hP.2.1, hP.2.2, fun _ _ hNew hOld => by rw [hOld] at hNew; cases hNew⟩
  | archiveCancelMember _ hGet _ hLt4 _ _ _ _ =>
    have hP := hSameSlot _ _ _ hGet (fun hi => by subst hi; rw [h1] at hGet; cases hGet; omega) h2
    exact ⟨hP.1, hP.2.1, hP.2.2, fun _ _ hNew hOld => by rw [hOld] at hNew; cases hNew⟩
  | withdrawAfterReserve _ hGet _ h3 _ _ _ _ _ _ =>
    have hP := hSameSlot _ _ _ hGet (fun hi => by subst hi; rw [h1] at hGet; cases hGet; omega) h2
    exact ⟨hP.1, hP.2.1, hP.2.2, fun _ _ hNew hOld => by rw [hOld] at hNew; cases hNew⟩
  | expireMember hGet _ | renewMember _ _ hGet _ | releaseMember _ _ hGet _
  | auditMember _ hGet _ | takeoverMember _ _ _ _ hGet _ =>
    have hP := hSameSlot _ _ _ hGet (fun hi => by subst hi; rw [h1] at hGet; cases hGet; exact ⟨h5, hArch1.2.2.2.2.1, hArch1.2.2.2.2.2⟩) h2
    exact ⟨hP.1, hP.2.1, hP.2.2, fun _ _ hNew hOld => by rw [hOld] at hNew; cases hNew⟩
  | reclaimMember _ _ _ _ hGet h3 _ _ | prepareWrap hGet h3 _ _ _ _ | acceptWrap _ _ hGet h3 _ _ _ =>
    have hP := hSameSlot _ _ _ hGet (fun hi => by subst hi; rw [h1] at hGet; cases hGet; omega) h2
    exact ⟨hP.1, hP.2.1, hP.2.2, fun _ _ hNew hOld => by rw [hOld] at hNew; cases hNew⟩
  | endWrap _ _ hGet _ =>
    have hP := hSameSlot _ _ _ hGet (fun hi => by subst hi; rw [h1] at hGet; cases hGet; exact ⟨h5, hArch1.2.2.2.2.1, hArch1.2.2.2.2.2⟩) h2
    exact ⟨hP.1, hP.2.1, hP.2.2, fun _ _ hNew hOld => by rw [hOld] at hNew; cases hNew⟩
  | finishMember _ _ _ hGet h2' _ _ _ _ _ _ _ _ _ =>
    have hP := hSameSlot _ _ _ hGet (fun hi => by subst hi; rw [h1] at hGet; cases hGet; omega) h2
    exact ⟨hP.1, hP.2.1, hP.2.2, fun _ _ hNew hOld => by rw [hOld] at hNew; cases hNew⟩
  | @confirmTarget it' _ _ _ _ _ _ _ _ _ _ _ =>
    simp only [attachReceipts, List.getElem?_map, h1, Option.map_some, Option.some.injEq] at h2
    rw [standingReviewSlot_false_of_col5 h5] at h2
    simp only [Bool.false_and, Bool.false_eq_true, ↓reduceIte] at h2
    subst h2
    refine ⟨h5, hArch1.2.2.2.2.1, hArch1.2.2.2.2.2, ?_⟩
    intro g ce hNew hOld
    by_cases hEqG : (g == it'.gen) = true
    · simp only [hEqG, ↓reduceIte, Option.some.injEq] at hNew
      subst hNew
      exact confirmMemberMap_none_of_col5 hInv.idsOrdered (List.mem_of_getElem? h1) h5
    · simp only [Bool.not_eq_true] at hEqG
      simp only [hEqG, Bool.false_eq_true, ↓reduceIte] at hNew
      rw [hOld] at hNew; cases hNew
  | _ =>
    rw [h1] at h2; cases h2
    exact ⟨h5, hArch1.2.2.2.2.1, hArch1.2.2.2.2.2, fun _ _ hNew hOld => by rw [hOld] at hNew; cases hNew⟩

/-- Post-withdrawal exclusion across arbitrary subsequent paths: once a member
is withdrawn/archived (including via `withdrawAfterReserve` while still listed in
`s.reservedMembers`!), it remains archived with zero receipt and is excluded from
every target execution committed afterwards. -/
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
      have hG := (multi_takeover_step_preserves_intent e).1
      simpa [MultiTakeoverModel.goals] using congrArg List.length hG
    have hLtA : i < a.members.length := (List.getElem?_eq_some_iff.mp h1).1
    have hLtB : i < b.members.length := hLenAB ▸ hLtA
    obtain ⟨mMid, hMid⟩ : ∃ mMid, b.members[i]? = some mMid := ⟨b.members[i], List.getElem?_eq_getElem hLtB⟩
    have hIdEq : mMid.taskID = m1.taskID := by
      have hT := congrArg (fun xs => xs[i]?) (multi_takeover_step_preserves_intent e).2.1
      simp only [List.getElem?_map, h1, hMid, Option.map_some, Option.some.injEq] at hT
      exact hT.symm
    obtain ⟨h5Mid, _, _, hStepEx⟩ := archived_slot_excluded_step e hInv h1 hMid h5
    obtain ⟨h5End, hRgEnd, hRmEnd, hRestEx⟩ := ih hInvB hMid h2 h5Mid
    refine ⟨h5End, hRgEnd, hRmEnd, ?_⟩
    intro g ce hNewC hNoneA
    cases hB : b.committedExecs g with
    | none => rw [← hIdEq]; exact hRestEx g ce hNewC hB
    | some ceB =>
      have hSame : c.committedExecs g = some ceB :=
        (multi_takeover_authority_safety hInvB rest).2.2.2.2.1 g ceB hB
      rw [hNewC] at hSame; cases hSame
      exact hStepEx g ce hB hNoneA

/-- Multi-push Git CAS remote advancement invariant (`advances = ref`,
`reviewed ↔ 0 < ref`, same-base CAS at-most-once no-op for any second push at
the same `expectedRef`) and withdrawn-member zero-receipt safety across
arbitrary finite rosters and arbitrary interleaved takeovers. -/
theorem multi_push_advances_match_ref {bounds : MultiBounds} {gs : List Goal} {startID : Nat}
    {s : MultiState} (p : Path MultiTakeoverStep (initialState bounds gs startID) s) :
    s.remote.advances = s.remote.ref ∧
    (s.remote.reviewed = true ↔ 0 < s.remote.ref) ∧
    (∀ base g1 g2 r1 r2, s.remote.ref = base →
      let rFirst := applyRemoteCAS s.remote base (base + 1) g1 r1
      applyRemoteCAS rFirst base (base + 1) g2 r2 = rFirst) ∧
    (∀ m ∈ s.members, m.card.col = 5 →
      m.card.exc = true ∧ m.claim.held = false ∧ m.archivedRecord = some cancelledRecord ∧
      m.receiptGen = none ∧ m.receiptMemberGen = none) ∧
    (∀ m ∈ s.members, m.goal = .deliver → m.card.col ≠ 5) := by
  have hInv := path_preserves_inv p (initialState_inv bounds gs startID)
  refine ⟨hInv.remoteMatch.1, hInv.remoteMatch.2, ?_, ?_, ?_⟩
  · intro base g1 g2 r1 r2 hRef
    dsimp only [applyRemoteCAS]
    have hEq : (s.remote.ref == base) = true := by simp [hRef]
    have hNe : ((base + 1) == base) = false := by simp
    simp [hEq, hNe]
  · intro m hm h5
    have hA := (hInv.membersValid m hm).archivedProps h5
    exact ⟨hA.2.1, hA.2.2.1, hA.2.2.2.1, hA.2.2.2.2.1, hA.2.2.2.2.2⟩
  · intro m hm hDel
    exact ((hInv.membersValid m hm).deliverProps hDel).1

end KanderFormal.Proofs.MultiTakeoverProgress
