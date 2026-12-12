import KanderFormal.Proofs.MultiTakeoverAuthority

/-! Cumulative Git ancestry monotonicity (`path_landedRoster_subset`), permanent
remote taint refusal (`tainted_remote_permanently_blocks_confirm`), content-level
remote confirmation safety (`confirmed_remote_excludes_withdrawn`), and per-base
Git CAS advancement safety (`multi_push_advances_match_ref`) for generalized
multi-takeover workflows. -/
namespace KanderFormal.Proofs.MultiTakeoverProgress

open KanderFormal Machines WorkflowProgress WorkflowRecords MultiTakeoverModel

theorem rosterPairs_pairwise_fst {ms : List MemberSlot}
    (hOrd : (ms.map (·.taskID)).Pairwise (· < ·)) :
    ((rosterPairs ms).map Prod.fst).Pairwise (· < ·) := by
  induction ms with
  | nil => simp [rosterPairs]
  | cons m rest ih =>
    simp only [List.map_cons, List.pairwise_cons] at hOrd
    unfold rosterPairs; rw [List.filterMap_cons]
    cases hSt : standingReviewSlot m with
    | false => simpa [rosterPairs, hSt] using ih hOrd.2
    | true =>
      simp only [↓reduceIte, List.map_cons, List.pairwise_cons]
      refine ⟨fun tid htid => ?_, ih hOrd.2⟩
      obtain ⟨p, hp, rfl⟩ := List.mem_map.mp htid
      obtain ⟨m', hm', _, hId, _⟩ := mem_rosterPairs_iff.mp hp
      exact hId ▸ hOrd.1 m'.taskID (List.mem_map.mpr ⟨m', hm', rfl⟩)

theorem remoteTainted_implies_not_clean {s : MultiState} (hInv : MultiInv s)
    (hTaint : RemoteTainted s) : remoteRosterClean s.remote s.members = false := by
  cases hC : remoteRosterClean s.remote s.members with
  | false => rfl
  | true =>
    obtain ⟨_, hRos⟩ := remoteRosterClean_extract hC
    rcases hTaint with hNotPw | ⟨p, hp, m, hm, hId, _, hDead⟩
    · exact absurd (hRos ▸ rosterPairs_pairwise_fst hInv.idsOrdered) hNotPw
    · rw [hRos] at hp
      obtain ⟨m', hm', hStand, hId', hGen'⟩ := mem_rosterPairs_iff.mp hp
      have hEq := unique_of_pairwise_taskID hInv.idsOrdered hm' hm (hId'.trans hId.symm)
      subst hEq; have hEx := standingReviewSlot_extract hStand
      rcases hDead with h4 | h5 | hSt3 | hSt4 | hLt <;> omega

theorem step_landedRoster_subset {s t : MultiState} (h : MultiTakeoverStep s t) :
    ∀ p ∈ s.remote.landedRoster, p ∈ t.remote.landedRoster := by
  cases h with
  | applyCurrentPush _ _ _ _ | applyRacedPush _ _ _ =>
    intro p hp; dsimp only [applyRemoteCAS]; split
    · exact List.mem_append_left _ hp
    · exact hp
  | _ => exact fun _ hp => hp

theorem path_landedRoster_subset {s t : MultiState} (p : Path MultiTakeoverStep s t) :
    ∀ x ∈ s.remote.landedRoster, x ∈ t.remote.landedRoster := by
  induction p with
  | nil _ => exact fun _ hx => hx
  | cons e _ ih => exact fun x hx => ih x (step_landedRoster_subset e x hx)

theorem step_preserves_all_deliver_col4 {s t : MultiState} (h : MultiTakeoverStep s t)
    (hAll : ∀ m ∈ s.members, m.goal = .deliver → m.card.col = 4) :
    ∀ m ∈ t.members, m.goal = .deliver → m.card.col = 4 := by
  have hSet : ∀ {idx : Nat} {m0 m0' : MemberSlot},
      s.members[idx]? = some m0 → (m0'.goal = .deliver → m0'.card.col = 4) →
      ∀ m ∈ setSlot s.members idx m0', m.goal = .deliver → m.card.col = 4 := by
    intro idx m0 m0' _ hAt m hm hDel
    rcases mem_setSlot_iff hm with rfl | hOld
    · exact hAt hDel
    · exact hAll m hOld hDel
  cases h with
  | advanceToTodo hGet h0 _ | claimMember hGet h0 _ _ | submitMember _ _ hGet h0 _ _ _ _ _ _
  | republishMember _ _ hGet _ h0 _ _ _ _ _ | withdrawAfterReserve _ hGet _ h0 _ _ _ _ _ _
  | reclaimMember _ _ _ _ hGet h0 _ _ | prepareWrap hGet h0 _ _ _ _ | acceptWrap _ _ hGet h0 _ _ _ =>
    exact hSet hGet fun hDel => by have := hAll _ (List.mem_of_getElem? hGet) hDel; omega
  | archiveCancelMember _ hGet hCan _ _ _ _ _ =>
    exact hSet hGet fun hDel => by simp [hCan] at hDel
  | expireMember hGet _ | renewMember _ _ hGet _ | releaseMember _ _ hGet _
  | auditMember _ hGet _ | takeoverMember _ _ _ _ hGet _ | endWrap _ _ hGet _ =>
    exact hSet hGet fun hDel => by dsimp at hDel ⊢; exact hAll _ (List.mem_of_getElem? hGet) hDel
  | @finishMember idx m0 _ _ _ _ _ _ _ _ _ hGet _ _ _ _ _ _ _ _ _ hMove =>
    rw [CardLifecycle.step_move] at hMove; split at hMove
    · have hC := (CardLifecycle.enc_inj (Option.some.inj hMove)).symm; subst hC
      exact hSet hGet fun _ => rfl
    · cases hMove
  | confirmTarget _ _ _ _ _ _ _ _ _ _ _ =>
    intro m hm hDel
    obtain ⟨m0, hm0, rfl⟩ := List.mem_map.mp hm
    split at hDel
    · rename_i hc; simp only [hc]; exact hAll m0 hm0 hDel
    · rename_i hc; simp only [hc]; exact hAll m0 hm0 hDel
  | _ => exact hAll

theorem path_preserves_all_deliver_col4 {s t : MultiState} (p : Path MultiTakeoverStep s t)
    (hAll : ∀ m ∈ s.members, m.goal = .deliver → m.card.col = 4) :
    ∀ m ∈ t.members, m.goal = .deliver → m.card.col = 4 := by
  induction p with
  | nil _ => exact hAll
  | cons e _ ih => exact ih (step_preserves_all_deliver_col4 e hAll)

/-! ## Protocol-8 single-member upload pages for arbitrary finite rosters -/

def singleUploadPages : List MemberSlot → List MultiUploadPage
  | [] => []
  | m :: rest =>
    ⟨[(slotVersion m, m.goal)], [], by change RosterAssembly.partOK 1 0 = true; decide⟩ ::
      singleUploadPages rest

theorem singleUploadPages_members (ms : List MemberSlot) :
    uploadPageMembers (singleUploadPages ms) = ms.map slotVersion := by
  induction ms with
  | nil => rfl
  | cons m rest ih => simpa [singleUploadPages, uploadPageMembers] using ih

theorem singleUploadPages_goals (ms : List MemberSlot) :
    uploadPageGoals (singleUploadPages ms) = ms.map (·.goal) := by
  induction ms with
  | nil => rfl
  | cons m rest ih => simpa [singleUploadPages, uploadPageGoals] using ih

theorem singleUploadPages_ordered (ms : List MemberSlot)
    (hOrd : (ms.map (·.taskID)).Pairwise (· < ·)) :
    uploadOrdered (singleUploadPages ms) := by
  unfold uploadOrdered
  rw [singleUploadPages_members, List.map_map]
  exact hOrd

theorem singleUploadPages_nonempty {ms : List MemberSlot} (hNe : ms ≠ []) :
    (!(singleUploadPages ms).isEmpty) = true := by
  cases ms with
  | nil => exact absurd rfl hNe
  | cons _ _ => rfl

private theorem setSlot_pairDead_preserve {s : MultiState} {idx : Nat} {m0 : MemberSlot}
    (m0' : MemberSlot) (hGet : s.members[idx]? = some m0) (hId0 : m0'.taskID = m0.taskID)
    {m : MemberSlot} {g : Nat} (hm : m ∈ s.members) (hLe : g ≤ m.claim.gen) (hDead : PairDead m g)
    (hAt : m = m0 → g ≤ m0'.claim.gen ∧ PairDead m0' g) :
    ∃ m' ∈ setSlot s.members idx m0', m'.taskID = m.taskID ∧ g ≤ m'.claim.gen ∧ PairDead m' g := by
  obtain ⟨i, hi, rfl⟩ := List.mem_iff_getElem.mp hm
  by_cases hEq : i = idx
  · subst hEq
    have hM0 : s.members[i] = m0 := by
      have := hGet; rw [List.getElem?_eq_getElem hi] at this; exact Option.some.inj this
    have hMem' : m0' ∈ setSlot s.members i m0' := by
      rw [setSlot]; exact List.mem_of_getElem? (by rw [List.getElem?_set_self hi])
    obtain ⟨h1, h2⟩ := hAt hM0
    exact ⟨m0', hMem', hId0.trans (congrArg (·.taskID) hM0.symm), h1, h2⟩
  · have hMem' : s.members[i] ∈ setSlot s.members idx m0' := by
      rw [setSlot]; exact List.mem_of_getElem? (by rw [List.getElem?_set_ne (Ne.symm hEq), List.getElem?_eq_getElem hi])
    exact ⟨s.members[i], hMem', rfl, hLe, hDead⟩

private theorem step_slot_pairDead_preserve {s t : MultiState} (h : MultiTakeoverStep s t)
    {m : MemberSlot} {g : Nat} (hm : m ∈ s.members) (hLe : g ≤ m.claim.gen) (hDead : PairDead m g) :
    ∃ m' ∈ t.members, m'.taskID = m.taskID ∧ g ≤ m'.claim.gen ∧ PairDead m' g := by
  have genBump : ∀ {idx : Nat} {m0 : MemberSlot} (m0' : MemberSlot),
      s.members[idx]? = some m0 → m0'.taskID = m0.taskID → m0'.claim.gen = m0.claim.gen + 1 →
      ∃ m' ∈ setSlot s.members idx m0', m'.taskID = m.taskID ∧ g ≤ m'.claim.gen ∧ PairDead m' g :=
    fun m0' hGet hId0 hGInc => setSlot_pairDead_preserve m0' hGet hId0 hm hLe hDead fun hM => by
      have hLt0 : g < m0'.claim.gen := by have := hM ▸ hLe; omega
      exact ⟨Nat.le_of_lt hLt0, .inr (.inr (.inr (.inr hLt0)))⟩
  cases h with
  | @advanceToTodo idx m0 c' hGet hCol _ =>
    exact setSlot_pairDead_preserve { m0 with card := c' } hGet rfl hm hLe hDead fun hM => by
      have hD0 : PairDead m0 g := hM ▸ hDead
      refine ⟨hM ▸ hLe, ?_⟩
      rcases hD0 with h4 | h5 | h3 | h4s | hlt
      · omega
      · omega
      · exact .inr (.inr (.inl h3))
      · exact .inr (.inr (.inr (.inl h4s)))
      · exact .inr (.inr (.inr (.inr hlt)))
  | @claimMember idx m0 c' cl' hGet _ _ hClaim =>
    rw [ServerClaim.step_claim] at hClaim; split at hClaim
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hClaim)).symm; subst hEq
      exact genBump { m0 with card := c', claim := ⟨true, 2, m0.claim.gen + 1, true⟩ } hGet rfl rfl
    · cases hClaim
  | @submitMember idx m0 c' dl' _ _ hGet hCol _ _ hStand _ _ _ =>
    rw [ServerClaim.step_standing] at hStand; split at hStand
    · rename_i hs; unfold ServerClaim.Standing at hs; have hSt2 : m0.claim.st = 2 := hs.2.1
      exact setSlot_pairDead_preserve
        { m0 with card := c', delivery := dl', cardRev := m0.cardRev + 1, cycleBound := true }
        hGet rfl hm hLe hDead fun hM => by
        have hD0 : PairDead m0 g := hM ▸ hDead
        refine ⟨hM ▸ hLe, ?_⟩
        rcases hD0 with h4 | h5 | h3 | h4s | hlt
        · omega
        · omega
        · omega
        · omega
        · exact .inr (.inr (.inr (.inr hlt)))
    · cases hStand
  | @republishMember idx m0 dl' _ _ hGet _ hCol _ _ hStand _ _ =>
    rw [ServerClaim.step_standing] at hStand; split at hStand
    · rename_i hs; unfold ServerClaim.Standing at hs; have hSt2 : m0.claim.st = 2 := hs.2.1
      exact setSlot_pairDead_preserve
        { m0 with delivery := dl', cardRev := m0.cardRev + 1, cycleBound := true }
        hGet rfl hm hLe hDead fun hM => by
        have hD0 : PairDead m0 g := hM ▸ hDead
        refine ⟨hM ▸ hLe, ?_⟩
        rcases hD0 with h4 | h5 | h3 | h4s | hlt
        · omega
        · omega
        · omega
        · omega
        · exact .inr (.inr (.inr (.inr hlt)))
    · cases hStand
  | @archiveCancelMember idx m0 c' cl' rec hGet _ _ _ _ hMove hClaim =>
    rw [CardLifecycle.step_move] at hMove; split at hMove
    · have hC := (CardLifecycle.enc_inj (Option.some.inj hMove)).symm; subst hC
      have hGenEq : cl'.gen = m0.claim.gen := by
        rcases hClaim with ⟨_, rfl⟩ | ⟨_, hL⟩
        · rfl
        · rw [ServerClaim.step_leave] at hL; split at hL
          · have hCl := (ServerClaim.enc_inj (Option.some.inj hL)).symm; subst hCl; rfl
          · cases hL
      exact setSlot_pairDead_preserve
        { m0 with
            card := ⟨5, true, m0.card.dec, CardLifecycle.excludedAfter m0.card 5 true⟩
            claim := cl'
            archivedRecord := some rec
            receiptGen := none
            receiptMemberGen := none }
        hGet rfl hm hLe hDead fun hM => ⟨by have := hM ▸ hLe; dsimp; omega, .inr (.inl rfl)⟩
    · cases hMove
  | @withdrawAfterReserve idx m0 c' cl' rec hGet _ _ _ _ _ _ hMove hLeave =>
    rw [CardLifecycle.step_move] at hMove; split at hMove
    · have hC := (CardLifecycle.enc_inj (Option.some.inj hMove)).symm; subst hC
      rw [ServerClaim.step_leave] at hLeave; split at hLeave
      · have hCl := (ServerClaim.enc_inj (Option.some.inj hLeave)).symm; subst hCl
        exact setSlot_pairDead_preserve
          { m0 with
              card := ⟨5, true, m0.card.dec, CardLifecycle.excludedAfter m0.card 5 true⟩
              claim := ⟨false, if m0.claim.st = 0 then 0 else 4, m0.claim.gen, m0.claim.live⟩
              archivedRecord := some rec
              receiptGen := none
              receiptMemberGen := none }
          hGet rfl hm hLe hDead fun hM => ⟨hM ▸ hLe, .inr (.inl rfl)⟩
      · cases hLeave
    · cases hMove
  | @expireMember idx m0 cl' hGet hExp =>
    rw [ServerClaim.step_expire] at hExp; split at hExp
    · have hCl := (ServerClaim.enc_inj (Option.some.inj hExp)).symm; subst hCl
      exact setSlot_pairDead_preserve { m0 with claim := ⟨m0.claim.held, m0.claim.st, m0.claim.gen, false⟩ }
        hGet rfl hm hLe hDead fun hM => ⟨hM ▸ hLe, hM ▸ hDead⟩
    · cases hExp
  | @renewMember idx m0 cl' _ _ hGet hRen =>
    rw [ServerClaim.step_renew] at hRen; split at hRen
    · have hCl := (ServerClaim.enc_inj (Option.some.inj hRen)).symm; subst hCl
      exact setSlot_pairDead_preserve { m0 with claim := ⟨m0.claim.held, m0.claim.st, m0.claim.gen, true⟩ }
        hGet rfl hm hLe hDead fun hM => ⟨hM ▸ hLe, hM ▸ hDead⟩
    · cases hRen
  | @releaseMember idx m0 cl' _ _ hGet hRel =>
    rw [ServerClaim.step_release] at hRel; split at hRel
    · have hCl := (ServerClaim.enc_inj (Option.some.inj hRel)).symm; subst hCl
      exact setSlot_pairDead_preserve { m0 with claim := ⟨m0.claim.held, 3, m0.claim.gen, false⟩ }
        hGet rfl hm hLe hDead fun hM => ⟨hM ▸ hLe, .inr (.inr (.inl rfl))⟩
    · cases hRel
  | @auditMember idx m0 cl' _ hGet hAud =>
    rw [ServerClaim.step_audit] at hAud; split at hAud
    · have hCl := (ServerClaim.enc_inj (Option.some.inj hAud)).symm; subst hCl
      exact genBump { m0 with claim := ⟨m0.claim.held, 4, m0.claim.gen + 1, false⟩, cycleBound := false } hGet rfl rfl
    · cases hAud
  | @takeoverMember idx m0 cl' _ _ _ _ hGet hTk =>
    rw [ServerClaim.step_takeover] at hTk; split at hTk
    · have hCl := (ServerClaim.enc_inj (Option.some.inj hTk)).symm; subst hCl
      exact genBump { m0 with claim := ⟨m0.claim.held, 2, m0.claim.gen + 1, true⟩, cycleBound := false } hGet rfl rfl
    · cases hTk
  | @reclaimMember idx m0 c' cl' _ _ _ _ hGet _ _ hTk =>
    rw [ServerClaim.step_takeover] at hTk; split at hTk
    · have hCl := (ServerClaim.enc_inj (Option.some.inj hTk)).symm; subst hCl
      exact genBump { m0 with card := c', claim := ⟨m0.claim.held, 2, m0.claim.gen + 1, true⟩, cycleBound := false } hGet rfl rfl
    · cases hTk
  | @prepareWrap idx m0 _ _ dp' hGet _ _ _ _ _ | @endWrap idx m0 dp' _ _ hGet _ =>
    exact setSlot_pairDead_preserve { m0 with dispatch := dp' } hGet rfl hm hLe hDead fun hM => ⟨hM ▸ hLe, hM ▸ hDead⟩
  | @acceptWrap idx m0 dp' c' _ _ hGet hCol hWrite _ _ =>
    rw [ServerClaim.step_write] at hWrite; split at hWrite
    · rename_i hw; unfold ServerClaim.Holder at hw
      have hSt2 : m0.claim.st = 2 := by
        rcases hw.2.2 with hH | ⟨hF, _⟩
        · exact hH.1
        · cases hF
      exact setSlot_pairDead_preserve { m0 with dispatch := dp', card := c' } hGet rfl hm hLe hDead fun hM => by
        have hD0 : PairDead m0 g := hM ▸ hDead
        refine ⟨hM ▸ hLe, ?_⟩
        rcases hD0 with h4 | h5 | h3 | h4s | hlt
        · omega
        · omega
        · omega
        · omega
        · exact .inr (.inr (.inr (.inr hlt)))
    · cases hWrite
  | @finishMember idx m0 _ _ _ dp2 cl' c' _ _ res hGet _ _ _ _ _ _ _ _ hLeave hMove =>
    rw [CardLifecycle.step_move] at hMove; split at hMove
    · have hC := (CardLifecycle.enc_inj (Option.some.inj hMove)).symm; subst hC
      rw [ServerClaim.step_leave] at hLeave; split at hLeave
      · have hCl := (ServerClaim.enc_inj (Option.some.inj hLeave)).symm; subst hCl
        exact setSlot_pairDead_preserve
          { m0 with
              card := ⟨4, true, m0.card.dec, CardLifecycle.excludedAfter m0.card 4 true⟩
              claim := ⟨false, if m0.claim.st = 0 then 0 else 4, m0.claim.gen, m0.claim.live⟩
              dispatch := dp2
              doneResult := some res }
          hGet rfl hm hLe hDead fun hM => ⟨hM ▸ hLe, .inl rfl⟩
      · cases hLeave
    · cases hMove
  | @confirmTarget it' _ _ _ _ _ _ _ _ _ _ _ =>
    let confirmed := confirmMemberMap s.reservedMembers s.members
    let m' := if standingReviewSlot m && confirmed m.taskID == some m.claim.gen then
        { m with receiptGen := some it'.gen, receiptMemberGen := some m.claim.gen } else m
    refine ⟨m', List.mem_map.mpr ⟨m, hm, rfl⟩, by dsimp only [m']; split <;> rfl,
      by dsimp only [m']; split <;> exact hLe, by dsimp only [m']; split <;> exact hDead⟩
  | _ => exact ⟨m, hm, rfl, hLe, hDead⟩

theorem step_preserves_remoteTainted {s t : MultiState} (h : MultiTakeoverStep s t)
    (hT : RemoteTainted s) : RemoteTainted t := by
  rcases hT with hNotPw | ⟨p, hp, m, hm, hId, hLe, hDead⟩
  · left; intro hPw; apply hNotPw
    cases h with
    | applyCurrentPush _ _ _ _ | applyRacedPush _ _ _ =>
      dsimp only [applyRemoteCAS] at hPw; split at hPw
      · rw [List.map_append, List.pairwise_append] at hPw; exact hPw.1
      · exact hPw
    | _ => exact hPw
  · right
    obtain ⟨m', hm', hId', hLe', hDead'⟩ := step_slot_pairDead_preserve h hm hLe hDead
    exact ⟨p, step_landedRoster_subset h p hp, m', hm', hId'.trans hId, hLe', hDead'⟩

/-- Permanent all-paths refusal after cumulative Git remote taint (`PMQA-005`):
once `RemoteTainted s` holds — in particular whenever a withdrawn `col = 5`
member's work has landed on `s.remote.landedRoster` (via an old-generation raced
push such as `w4_s8b_tainted`, or via post-push `withdrawAfterReserve`), or
whenever a released/audited/superseded member pair or duplicate task ID is in
`s.remote.landedRoster` — EVERY finite continuation `p` of ANY length (including
arbitrary target expiry, takeover, re-reservation at `reservedRef ≥ 1`, and
forward re-pushes `1 → 2 → 3 → ...`) preserves every previously landed pair in
`t.remote.landedRoster` (`applyRemoteCAS` accumulates `r.landedRoster ++ roster`),
preserves `RemoteTainted t`, keeps `remoteRosterClean t.remote t.members = false`,
and leaves `t.committedExecs = s.committedExecs` (NO future `confirmTarget` can
ever succeed without out-of-band human Git history intervention). -/
theorem tainted_remote_permanently_blocks_confirm {s t : MultiState}
    (hInv : MultiInv s) (hTaint : RemoteTainted s) (p : Path MultiTakeoverStep s t) :
    (∀ x ∈ s.remote.landedRoster, x ∈ t.remote.landedRoster) ∧
    RemoteTainted t ∧
    remoteRosterClean t.remote t.members = false ∧
    t.committedExecs = s.committedExecs := by
  induction p with
  | nil _ =>
    exact ⟨fun _ hx => hx, hTaint, remoteTainted_implies_not_clean hInv hTaint, rfl⟩
  | @cons a b c e rest ih =>
    have hInvB := step_preserves_inv e hInv
    have hTaintB := step_preserves_remoteTainted e hTaint
    have hCommEq : b.committedExecs = a.committedExecs := by
      cases e with
      | confirmTarget _ _ _ _ _ hClean _ _ _ _ _ =>
        rw [remoteTainted_implies_not_clean hInv hTaint] at hClean; cases hClean
      | _ => rfl
    obtain ⟨hSub, hTC, hNotCleanC, hCommC⟩ := ih hInvB hTaintB
    exact ⟨fun x hx => hSub x (step_landedRoster_subset e x hx), hTC, hNotCleanC, hCommC.trans hCommEq⟩

/-- Content-level remote confirmation safety (`PMQA-005`):
whenever `confirmTarget`'s remote guards hold on a state satisfying `MultiInv s`:
1. `s.remote.reviewed = true`, `¬ RemoteTainted s`, and
   `s.remote.landedRoster = rosterPairs s.members` (under cumulative Git ancestry,
   no withdrawn/superseded pair ever landed on the remote ref);
2. unless the target was reserved as already-contained (`s.target.ct = true`),
   `s.remote.landedExecGen = some s.target.gen`;
3. NO withdrawn/archived member (`m.card.col = 5`) appears in `s.remote.landedRoster`
   or in `confirmMemberMap s.reservedMembers s.members`;
4. every `(tid, mgen) ∈ s.remote.landedRoster` matches a live standing review member
   in `s.members` and is recorded in `confirmMemberMap s.reservedMembers s.members`. -/
theorem confirmed_remote_excludes_withdrawn {s : MultiState} (hInv : MultiInv s)
    (hClean : remoteRosterClean s.remote s.members = true)
    (hRes : ∀ p ∈ s.remote.landedRoster, s.reservedMembers p.1 = some p.2)
    (hOwn : s.target.ct = true ∨ s.remote.landedExecGen = some s.target.gen) :
    s.remote.reviewed = true ∧
    ¬ RemoteTainted s ∧
    s.remote.landedRoster = rosterPairs s.members ∧
    (s.target.ct = false → s.remote.landedExecGen = some s.target.gen) ∧
    (∀ m ∈ s.members, m.card.col = 5 →
      (∀ g', (m.taskID, g') ∉ s.remote.landedRoster) ∧
      confirmMemberMap s.reservedMembers s.members m.taskID = none) ∧
    (∀ tid mgen, (tid, mgen) ∈ s.remote.landedRoster →
      (∃ m ∈ s.members, m.taskID = tid ∧ standingReviewSlot m = true ∧ m.claim.gen = mgen) ∧
      confirmMemberMap s.reservedMembers s.members tid = some mgen) := by
  obtain ⟨hRev, hRos⟩ := remoteRosterClean_extract hClean
  refine ⟨hRev, (fun hT => by rw [remoteTainted_implies_not_clean hInv hT] at hClean; cases hClean),
    hRos, ?_, ?_, ?_⟩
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

/-- Per-base cumulative Git CAS remote advancement invariant (`advances = ref`,
`reviewed ↔ 0 < ref`, empty landed roster at `ref = 0`, same-base CAS at-most-once
no-op) and withdrawn-member zero-receipt safety across arbitrary finite rosters
and arbitrary interleaved takeovers. Note: per-base single-advance is guaranteed
by Git CAS (`--force-with-lease=<base>`), while global single-advance
(`advances = if reviewed then 1 else 0`) holds for every untainted delivery from
`s.remote.reviewed = false` (`multi_takeover_reachable_progress`); a second
cumulative push onto an already-tainted ref can never pass `confirmTarget`
(`tainted_remote_permanently_blocks_confirm`). -/
theorem multi_push_advances_match_ref {bounds : MultiBounds} {gs : List Goal} {startID : Nat}
    {s : MultiState} (p : Path MultiTakeoverStep (initialState bounds gs startID) s) :
    s.remote.advances = s.remote.ref ∧
    (s.remote.reviewed = true ↔ 0 < s.remote.ref) ∧
    (s.remote.ref = 0 → s.remote.landedRoster = []) ∧
    (∀ base g1 g2 r1 r2, s.remote.ref = base →
      let rFirst := applyRemoteCAS s.remote base (base + 1) g1 r1
      applyRemoteCAS rFirst base (base + 1) g2 r2 = rFirst) ∧
    (∀ m ∈ s.members, m.card.col = 5 →
      m.card.exc = true ∧ m.claim.held = false ∧ m.archivedRecord = some cancelledRecord ∧
      m.receiptGen = none ∧ m.receiptMemberGen = none) ∧
    (∀ m ∈ s.members, m.goal = .deliver → m.card.col ≠ 5) := by
  have hInv := path_preserves_inv p (initialState_inv bounds gs startID)
  refine ⟨hInv.remoteMatch.1, hInv.remoteMatch.2.1, hInv.remoteMatch.2.2, ?_, ?_, ?_⟩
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
