import KanderFormal.Proofs.MultiTakeoverProgressHelpers

/-! Constructive general progress theorem (`multi_takeover_reachable_progress`)
for arbitrary finite rosters (`≤ 256` inline and `> 256` protocol-8 paged
upload) and arbitrary finite reachable prefixes of interleaved `ServerClaim`,
`ServerGroupLease`, and `ServerIntegration` takeovers plus concurrent in-flight
Git CAS pushes. -/
namespace KanderFormal.Proofs.MultiTakeoverProgress

open KanderFormal Machines WorkflowProgress WorkflowRecords MultiTakeoverModel


/-- An unchanged reservation has the same reference, holder, roster and
containment observation. No expiry, new generation or upload is needed. -/
def StandingReservation (s : MultiState) : Prop :=
  s.target = ⟨1, s.target.gen, s.target.rev, true, 1, 3, remoteRosterClean s.remote s.members, s.coord.gen, false⟩ ∧
  s.reservedRef = s.remote.ref ∧ s.reservedMembers = rosterMemberMap s.members ∧ s.target.rev ≠ 0

/-- A live reservation skips normalization, claim, expiry and upload. Only
two target revisions (push intent, confirmation) and the dispatch room in
SlotNormalized remain necessary. No spare target or coordinator generation. -/
structure StandingBudget (s : MultiState) : Prop where
  normalized : ∀ m ∈ s.members, SlotNormalized s.bounds m
  upload : s.upload = none
  reviewed : s.review = .reviewed
  coord : s.coord.st = 1
  reservation : StandingReservation s
  revisions : s.target.rev + 2 ≤ s.bounds.maxTargetRev
  clean : NoCancelLanded s

def ProgressBudget (s : MultiState) : Prop := MultiTakeoverTCB s ∨ StandingBudget s

/-- The reservation continuation accepts zero spare target generations. -/
theorem continue_standing_reservation (s : MultiState)
    (same : StandingReservation s) (hu : s.upload = none) :
    Path BeforeFinish s { s with
      upload := none, reservedRef := s.remote.ref,
      reservedMembers := rosterMemberMap s.members,
      target := ⟨1, s.target.gen, s.target.rev, true, 1, 3, remoteRosterClean s.remote s.members, s.coord.gen, false⟩ } := by
  obtain ⟨ht, hr, hm, -⟩ := same
  rw [← ht, ← hu, ← hr, ← hm]
  exact .nil _

/-- General reachable progress theorem for arbitrary finite rosters (`≤ 256` inline
and `> 256` protocol-8 paged upload) and arbitrary finite interleaved takeovers
(including post-push deliverable member takeovers!) plus multi-push CAS races.
From any reachable prefix with `ProgressBudget`, including a standing
reservation at the target generation ceiling, reaches `multiOutcomes t = some gs` preserving
`committedExecs`, `remote.advances = remote.ref`, `reviewed ↔ 0 < ref`,
`advances ≤ s.remote.advances + 1`, exact global single-advance
`t.remote.advances = if t.remote.reviewed then 1 else 0` when starting from
`s.remote.reviewed = false`, and zero extra pushes (`t.remote = s.remote`) when
`s` is already normalized and `remoteRosterClean`. -/
theorem multi_takeover_invariant_split_progress
    (gs : List Goal) {s : MultiState} (hInvS : MultiInv s)
    (hGoalsS : MultiTakeoverModel.goals s = gs)
    (budget : ProgressBudget s) :
    ∃ mid t : MultiState,
      Path BeforeFinish s mid ∧
      (∀ i m, i < mid.members.length → mid.members[i]? = some m → SlotWrapReady mid m) ∧
      Path MultiTakeoverStep mid t ∧
      multiOutcomes t = some gs ∧
      (∀ g ce, s.committedExecs g = some ce → t.committedExecs g = some ce) ∧
      t.remote.advances = t.remote.ref ∧
      (t.remote.reviewed = true ↔ 0 < t.remote.ref) ∧
      t.remote.advances ≤ s.remote.advances + 1 ∧
      NoCancelLanded t ∧
      (s.remote.reviewed = false → t.remote.advances = if t.remote.reviewed then 1 else 0) ∧
      ((∀ m ∈ s.members, SlotNormalized s.bounds m) → remoteRosterClean s.remote s.members = true →
        t.remote = s.remote) := by
  have hNoCancel : NoCancelLanded s := budget.elim (·.noCancelLanded) (·.clean)
  -- Phase 0: abort any in-progress stale upload so upload = none
  have hP0 : ∃ s0, Path BeforeFinish s s0 ∧ s0.upload = none ∧
      s0.bounds = s.bounds ∧ s0.members = s.members ∧ s0.review = s.review ∧
      s0.coord = s.coord ∧ s0.target = s.target ∧ s0.remote = s.remote ∧
      (StandingBudget s → s0 = s) := by
    cases hU : s.upload with
    | none => exact ⟨s, .nil _, hU, rfl, rfl, rfl, rfl, rfl, rfl, fun _ => rfl⟩
    | some u => exact ⟨{ s with upload := none }, .cons (before_same (.abortUpload hU) rfl) (.nil _),
        rfl, rfl, rfl, rfl, rfl, rfl, rfl, fun st => by have := st.upload; rw [hU] at this; cases this⟩
  obtain ⟨s0, p0, hUp0, hB0, hMem0, _, hCo0, hTg0, hRem0, keep0⟩ := hP0
  have hInv0 := path_preserves_inv (before_path p0) hInvS
  -- Phase 1: normalize all member slots (no-op if already normalized)
  have hP1 : ∃ s1, Path BeforeFinish s0 s1 ∧ s1.bounds = s0.bounds ∧
      s1.coord = s0.coord ∧ s1.upload = s0.upload ∧ s1.target = s0.target ∧
      s1.remote = s0.remote ∧ (∀ m ∈ s1.members, SlotNormalized s1.bounds m) ∧
      ((∀ m ∈ s0.members, SlotNormalized s0.bounds m) → s1.members = s0.members) ∧ (StandingBudget s → s1 = s) := by
    by_cases hAlr : ∀ m ∈ s0.members, SlotNormalized s0.bounds m
    · exact ⟨s0, .nil _, rfl, rfl, rfl, rfl, rfl, hAlr, (fun _ => rfl), keep0⟩
    · have ns : ¬StandingBudget s := fun st => hAlr (by rw [keep0 st]; exact st.normalized)
      have hRoom0 := (budget.resolve_right ns).headroom
      obtain ⟨s1, p1, hB1, _, hCo1, hUp1, hTg1, hRem1, _, _, _, hNorm1, _⟩ :=
        normalize_prefix s0.members.length s0 hInv0 (Nat.le_refl _) (fun i m _ hGet => by
          simpa [hB0] using hRoom0.memberRoom m (hMem0 ▸ List.mem_of_getElem? hGet))
      refine ⟨s1, p1, hB1, hCo1, hUp1, hTg1, hRem1, fun m hm => ?_, (fun h => absurd h hAlr), fun st => False.elim (ns st)⟩
      obtain ⟨i, hi, rfl⟩ := List.mem_iff_getElem.mp hm
      have hL : s1.members.length = s0.members.length := by
        simpa [MultiTakeoverModel.goals] using congrArg List.length (multi_takeover_preserves_intent (before_path p1)).1.symm
      exact hB1 ▸ hNorm1 i _ (by omega) (List.getElem?_eq_getElem hi)
  obtain ⟨s1, p1, hB1, hCo1, hUp1, hTg1, hRem1, hAllNorm1, hId1, keep1⟩ := hP1
  have hInv1 := path_preserves_inv (before_path p1) hInv0
  have hGoals1 : MultiTakeoverModel.goals s1 = gs :=
    (multi_takeover_preserves_intent (before_path (p0.append p1))).1.symm.trans hGoalsS
  -- Phase 2: check if any `.deliver` member is still unfinished (col = 3)
  by_cases hAnyUnfin : ∃ m ∈ s1.members, m.goal = .deliver ∧ m.card.col = 3
  · -- Phase 3: seal review, stand coordinator, reserve (inline or paged), push if needed, confirm
    obtain ⟨mUnf, hmUnf, hGUnf, hCol3Unf⟩ := hAnyUnfin
    have hLive1 : 0 < (MultiTakeoverModel.goals s1).count .deliver :=
      List.count_pos_iff.mpr (List.mem_map.mpr ⟨mUnf, hmUnf, hGUnf⟩)
    have hP3a : ∃ s2, Path BeforeFinish s1 s2 ∧ s2.review = .reviewed ∧
        s2.bounds = s1.bounds ∧ s2.members = s1.members ∧ s2.coord = s1.coord ∧
        s2.upload = none ∧ s2.target = s1.target ∧ s2.remote = s1.remote ∧ (StandingBudget s → s2 = s) := by
      cases hR : s1.review with
      | reviewed => exact ⟨s1, .nil _, hR, rfl, rfl, rfl, hUp1.trans hUp0, rfl, rfl, keep1⟩
      | intake => exact ⟨{ s1 with review := .reviewed },
          .cons (before_same (.sealReview hR hLive1 (fun m hm => slotNormalized_ready (hAllNorm1 m hm))) rfl) (.nil _),
          rfl, rfl, rfl, rfl, hUp1.trans hUp0, rfl, rfl, fun st => by rw [keep1 st, st.reviewed] at hR; cases hR⟩
    obtain ⟨s2, p3a, hRev2, hB2, hMem2, hCo2, hUp2, hTg2, hRem2, keep2⟩ := hP3a
    have hInv2 := path_preserves_inv (before_path p3a) hInv1
    have hP3b : ∃ s3, Path BeforeFinish s2 s3 ∧ s3.coord.st = 1 ∧
        s3.coord.gen ≤ s3.bounds.maxCoordGen ∧ s3.review = .reviewed ∧
        s3.bounds = s2.bounds ∧ s3.members = s2.members ∧ s3.upload = none ∧
        s3.target = s2.target ∧ s3.remote = s2.remote ∧ (StandingBudget s → s3 = s) := by
      by_cases hC1 : s2.coord.st = 1
      · exact ⟨s2, .nil _, hC1, hInv2.coordValid.2.2, hRev2, rfl, rfl, hUp2, rfl, rfl, keep2⟩
      · have ns : ¬StandingBudget s := fun st => hC1 (by rw [keep2 st]; exact st.coord)
        have hCoordRoom2 : s2.coord.gen + 1 ≤ s2.bounds.maxCoordGen := by
          rw [hCo2, hCo1, hCo0, hB2, hB1, hB0]; exact (budget.resolve_right ns).headroom.coordGenRoom
        have hNotV : ¬ServerGroupLease.Valid s2.coord := fun ⟨h1, _⟩ => hC1 h1
        have hClC : step ServerGroupLease.M s2.bounds.coordParams (ServerGroupLease.enc s2.coord)
            ⟨"claim", [boolV false, natV 0, natV 0, boolV false, boolV false, natV s2.coord.gen,
              boolV true, boolV true]⟩ = some (ServerGroupLease.enc ⟨1, s2.coord.gen + 1, true⟩) := by
          rw [ServerGroupLease.step_claim]
          simp [MultiBounds.coordParams, hInv2.coordValid.2.2, hNotV, hCoordRoom2]
        exact ⟨{ s2 with coord := ⟨1, s2.coord.gen + 1, true⟩ },
          .cons (before_same (.claimCoord s2.coord.gen true true hClC) rfl) (.nil _),
          rfl, hCoordRoom2, hRev2, rfl, rfl, hUp2, rfl, rfl, fun st => False.elim (ns st)⟩
    obtain ⟨s3, p3b, hCSt3, hCGen3, hRev3, hB3, hMem3, hUp3, hTg3, hRem3, keep3⟩ := hP3b
    have hInv3 := path_preserves_inv (before_path p3b) hInv2
    have hP3c : ∃ s4, Path BeforeFinish s3 s4 ∧ (StandingReservation s4 ∨ ¬ServerIntegration.Valid s4.target) ∧
        s4.coord = s3.coord ∧ s4.review = .reviewed ∧ s4.bounds = s3.bounds ∧
        s4.members = s3.members ∧ s4.upload = none ∧ s4.target.gen = s3.target.gen ∧
        s4.target.rev = s3.target.rev ∧ s4.remote = s3.remote ∧ (StandingBudget s → s4 = s) := by
      by_cases standing : StandingReservation s3
      · exact ⟨s3, .nil _, .inl standing, rfl, hRev3, rfl, rfl, hUp3, rfl, rfl, rfl, keep3⟩
      by_cases hLv : s3.target.live = true
      · have hExp : step ServerIntegration.M s3.bounds.targetParams (ServerIntegration.enc s3.target)
            ⟨"expire", []⟩ = some (ServerIntegration.enc { s3.target with live := false }) := by
          rw [ServerIntegration.step_expire]; simp [hLv]
        exact ⟨{ s3 with target := { s3.target with live := false } }, .cons (before_same (.expireTarget hExp) rfl) (.nil _),
          .inr (fun ⟨_, h⟩ => by cases h), rfl, hRev3, rfl, rfl, hUp3, rfl, rfl, rfl, fun st => False.elim (standing (by rw [keep3 st]; exact st.reservation))⟩
      · exact ⟨s3, .nil _, .inr (fun ⟨_, h⟩ => hLv h), rfl, hRev3, rfl, rfl, hUp3, rfl, rfl, rfl, fun st => False.elim (standing (by rw [keep3 st]; exact st.reservation))⟩
    obtain ⟨s4, p3c, hReserve4, hCo4, hRev4, hB4, hMem4, hUp4, hTGen4, hTRev4, hRem4, keep4⟩ := hP3c
    have hInv4 := path_preserves_inv (before_path p3c) hInv3
    have hFreshRoom (invalid : ¬ ServerIntegration.Valid s4.target) : HasSuffixRoom s := by
      refine (budget.resolve_right (fun st => invalid ?_)).headroom
      rw [keep4 st]
      exact ⟨congrArg ServerIntegration.It.st st.reservation.1, congrArg ServerIntegration.It.live st.reservation.1⟩
    have hTGenRoom4 (invalid : ¬ ServerIntegration.Valid s4.target) : s4.target.gen + 1 ≤ s4.bounds.maxTargetGen := by
      rw [hTGen4, hTg3, hTg2, hTg1, hTg0, hB4, hB3, hB2, hB1, hB0]; exact (hFreshRoom invalid).targetGenRoom
    have hTRevRoom4 (invalid : ¬ ServerIntegration.Valid s4.target) : s4.target.rev + 4 ≤ s4.bounds.maxTargetRev := by
      rw [hTRev4, hTg3, hTg2, hTg1, hTg0, hB4, hB3, hB2, hB1, hB0]; exact (hFreshRoom invalid).targetRevRoom
    have hAllNorm4 : ∀ m ∈ s4.members, SlotNormalized s4.bounds m := by
      rw [hMem4, hMem3, hMem2, hB4, hB3, hB2]; exact hAllNorm1
    have hLive4 : 0 < (MultiTakeoverModel.goals s4).count .deliver := by
      simpa [MultiTakeoverModel.goals, hMem4, hMem3, hMem2] using hLive1
    have hCoordStand4 : step ServerGroupLease.M s4.bounds.coordParams (ServerGroupLease.enc s4.coord)
        ⟨"standing", [natV s4.coord.gen]⟩ = some (ServerGroupLease.enc s4.coord) := by
      rw [ServerGroupLease.step_standing]
      simp [MultiBounds.coordParams, ServerGroupLease.Standing, hCo4, hB4, hCGen3, hCSt3]
    have hClaimGuard4 : step ServerIntegration.M s4.bounds.targetParams (ServerIntegration.enc s4.target)
        ⟨"claimGuard", [boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc s4.target) := by
      rw [ServerIntegration.step_claimGuard]; simp
    let clean4 := remoteRosterClean s4.remote s4.members

    let inc := if s4.target.st = 1 ∧ s4.target.live = true then 0 else 1
    let gen := s4.target.gen + inc
    let rev := s4.target.rev + inc
    have hGen : gen ≤ s4.bounds.maxTargetGen := by
      unfold gen inc; split
      · exact hInv4.targetValid.2.2.2.2.1
      · exact hTGenRoom4 (by assumption)
    have hRev : rev + 2 ≤ s4.bounds.maxTargetRev := by
      unfold rev inc; split
      · rcases budget with tcb | st
        · rw [hTRev4, hTg3, hTg2, hTg1, hTg0, hB4, hB3, hB2, hB1, hB0]
          have := tcb.headroom.targetRevRoom; omega
        · rw [keep4 st]; exact st.revisions
      · have := hTRevRoom4 (by assumption); omega
    have hPos : rev ≠ 0 := by
      unfold rev inc; split
      · rename_i hv; exact (hReserve4.resolve_right (fun h => h hv)).2.2.2
      · omega
    let itRes : ServerIntegration.It := ⟨1, gen, rev, true, 1, 3, clean4, s4.coord.gen, false⟩
    -- 3d. Reserve target: inline (`≤ 256`) or protocol-8 paged upload (`> 256`)
    have hP3d : Path BeforeFinish s4
        { s4 with upload := none, target := itRes, reservedRef := s4.remote.ref, reservedMembers := rosterMemberMap s4.members } := by
      rcases hReserve4 with hs | hTNotV4
      · have hi : inc = 0 := by
          have ht : s4.target.st = 1 := congrArg ServerIntegration.It.st hs.1
          have hl : s4.target.live = true := congrArg ServerIntegration.It.live hs.1
          simp [inc, ht, hl]
        simpa only [itRes, gen, rev, hi, Nat.add_zero, clean4] using continue_standing_reservation s4 hs hUp4
      have hi : inc = 1 := by unfold inc; exact ite_eq_right hTNotV4
      have hTGenRoom4 := hTGenRoom4 hTNotV4
      have hTRevRoom4 := hTRevRoom4 hTNotV4
      have hClaimT4 : step ServerIntegration.M s4.bounds.targetParams (ServerIntegration.enc s4.target)
          ⟨"claim", [natV s4.target.gen, natV s4.target.rev, boolV true, boolV true, boolV false,
            boolV true, boolV true, natV s4.coord.gen, enumV 3, boolV clean4]⟩ =
          some (ServerIntegration.enc itRes) := by
        rw [ServerIntegration.step_claim]
        have hAG : s4.coord.gen ≤ s4.bounds.maxCoordGen := by rw [hCo4, hB4]; exact hCGen3
        simp [MultiBounds.targetParams, hInv4.targetValid.2.2.2.2.1, hInv4.targetValid.2.2.2.2.2.1,
          hAG, hTGenRoom4, (show s4.target.rev + 1 ≤ s4.bounds.maxTargetRev by omega), hTNotV4, itRes, gen, rev, hi]
      by_cases hFit : fits (MultiTakeoverModel.goals s4)
      · have hStep := MultiTakeoverStep.reserveDirect s4.target.gen s4.target.rev s4.coord.gen
          true true clean4 hRev4 hFit hLive4
          (fun m hm => slotNormalized_ready (hAllNorm4 m hm)) rfl hCoordStand4 hClaimGuard4 hClaimT4
        have hEq : { s4 with upload := none, target := itRes, reservedRef := s4.remote.ref, reservedMembers := rosterMemberMap s4.members } =
            { s4 with target := itRes, reservedRef := s4.remote.ref, reservedMembers := rosterMemberMap s4.members } := by
          cases s4; simp_all
        rw [hEq]; exact .cons (before_same hStep rfl) (.nil _)
      · let pages := singleUploadPages s4.members
        have hStart : MultiTakeoverStep s4 { s4 with upload := some ⟨[], pages, true, s4.coord.gen⟩ } :=
          .startPagedUpload pages hRev4 hUp4 hFit hCoordStand4
            (singleUploadPages_ordered s4.members hInv4.idsOrdered)
            (singleUploadPages_members s4.members) (singleUploadPages_goals s4.members)
        have hSend := send_before_finish pages { s4 with upload := some ⟨[], pages, true, s4.coord.gen⟩ } [] true s4.coord.gen rfl
        have hNeMem : s4.members ≠ [] := fun hNil => by simp [MultiTakeoverModel.goals, hNil] at hLive4
        have hSnap : RosterAssembly.acceptsSnapshot true (!pages.isEmpty) true true true
            (uploadPageMembers pages) (currentVersions s4) = true := by
          unfold RosterAssembly.acceptsSnapshot currentVersions; dsimp only [pages]
          rw [singleUploadPages_nonempty hNeMem, RosterAssembly.complete_claim,
            (RosterAssembly.same_members_iff _ _).mpr (singleUploadPages_members s4.members)]; rfl
        let s4u : MultiState := { s4 with upload := some ⟨pages, [], true, s4.coord.gen⟩ }
        have hFresh : RosterAssembly.freshClaim true = true := by decide
        have hRes : MultiTakeoverStep s4u
            { s4u with upload := none, target := itRes, reservedRef := s4u.remote.ref, reservedMembers := rosterMemberMap s4u.members } :=
          .reserveFromUpload s4.target.gen s4.target.rev s4.coord.gen
            true true clean4 (s := s4u) hRev4 (u := ⟨pages, [], true, s4.coord.gen⟩) rfl rfl rfl
            hFresh hSnap hLive4 (fun m hm => slotNormalized_ready (hAllNorm4 m hm)) rfl
            hCoordStand4 hClaimGuard4 hClaimT4
        simpa [s4u] using (Path.cons (before_same hStart rfl) hSend).append (.cons (before_same hRes rfl) (.nil _))
    let s5 := { s4 with upload := none, target := itRes, reservedRef := s4.remote.ref, reservedMembers := rosterMemberMap s4.members }
    have hInv5 := path_preserves_inv (before_path hP3d) hInv4
    -- 3e. Push ref → ref + 1 if clean4 = false (covers both ref = 0 and ref > 0 post-push member takeovers!)
    have hRemEq4 : s4.remote = s.remote := hRem4.trans (hRem3.trans (hRem2.trans (hRem1.trans hRem0)))
    have hNoCan5 : NoCancelLanded s5 :=
      noCancelLanded_of_path_same_remote (before_path (p0.append (p1.append (p3a.append (p3b.append (p3c.append hP3d))))))
        (by simpa [s5] using hRemEq4) hNoCancel
    have hP3e : ∃ s6, Path BeforeFinish s5 s6 ∧ remoteRosterClean s6.remote s6.members = true ∧
        (s6.target.ct = true ∨ s6.remote.landedExecGen = some s6.target.gen) ∧
        s6.remote.advances ≤ s4.remote.advances + 1 ∧
        NoCancelLanded s6 ∧
        (s.remote.reviewed = false → s6.remote.advances = if s6.remote.reviewed then 1 else 0) ∧
        (clean4 = true → s6.remote = s4.remote) ∧
        s6.bounds = s5.bounds ∧ s6.members = s5.members ∧ s6.coord = s5.coord ∧
        s6.reservedMembers = s5.reservedMembers ∧ s6.target.st = 1 ∧
        s6.target.gen = itRes.gen ∧ s6.target.au = itRes.au ∧
        ((s6.target.ph = 1 ∧ s6.target.ct = true) ∨ s6.target.ph = 2) ∧
        s6.target.rev ≠ 0 ∧ s6.target.rev + 1 ≤ s6.bounds.maxTargetRev := by
      cases hCleanR : clean4 with
      | true =>
        have hRevS : s.remote.reviewed = true := by
          have := (remoteRosterClean_extract (show remoteRosterClean s4.remote s4.members = true from hCleanR)).1
          rwa [hRemEq4] at this
        exact ⟨s5, .nil _, by simpa [s5, clean4] using hCleanR, .inl (by simp [s5, itRes, hCleanR]),
          Nat.le_succ _, hNoCan5, (fun hF => by rw [hRevS] at hF; cases hF), fun _ => rfl,
          rfl, rfl, rfl, rfl, rfl, rfl, rfl, .inl ⟨rfl, by simp [s5, itRes, hCleanR]⟩,
          by dsimp [s5, itRes]; omega, by dsimp [s5, itRes]; omega⟩
      | false =>
        have hAG : s5.coord.gen ≤ s5.bounds.maxCoordGen := by dsimp [s5]; rw [hCo4, hB4]; exact hCGen3
        have hGuard5 : step ServerIntegration.M s5.bounds.targetParams (ServerIntegration.enc s5.target)
            ⟨"guard", [boolV true, natV itRes.gen, natV itRes.gen, boolV true, boolV true,
              natV itRes.au, boolV true, boolV true, boolV true, boolV true]⟩ =
            some (ServerIntegration.enc s5.target) := by
          rw [ServerIntegration.step_guard]
          simp [MultiBounds.targetParams, s5, itRes, ServerIntegration.Owner, ServerIntegration.Actor, hGen, hAG]
        let itP : ServerIntegration.It := { itRes with ph := 2, rev := itRes.rev + 1, ob := true }
        have hPush5 : step ServerIntegration.M s5.bounds.targetParams (ServerIntegration.enc s5.target)
            ⟨"pushing", [boolV true, natV itRes.gen, natV itRes.gen, boolV true, boolV true,
              natV itRes.au, boolV true, boolV true, natV itRes.rev, boolV true, boolV true, boolV true]⟩ =
            some (ServerIntegration.enc itP) := by
          rw [ServerIntegration.step_pushing]
          simp [MultiBounds.targetParams, s5, itRes, itP, ServerIntegration.Owner, ServerIntegration.Actor,
            hGen, hAG, hCleanR, hPos, (show rev ≤ s4.bounds.maxTargetRev by omega),
            (show rev + 1 ≤ s4.bounds.maxTargetRev by omega)]
        let attP : InFlightAttempt := ⟨itP.gen, itP.au, s5.reservedRef, s5.reservedRef + 1, rosterPairs s5.members, false⟩
        let s5p : MultiState := { s5 with target := itP, inFlightPushes := s5.inFlightPushes ++ [attP] }
        have hStepP := MultiTakeoverStep.recordPushIntent (s := s5) itRes.gen itRes.gen itRes.au itRes.rev true
          hCoordStand4 hGuard5 hPush5
        have hGetAtt : s5p.inFlightPushes[s5.inFlightPushes.length]? = some attP := by simp [s5p]
        have hGuard5p : step ServerIntegration.M s5p.bounds.targetParams (ServerIntegration.enc s5p.target)
            ⟨"guard", [boolV true, natV itP.gen, natV itP.gen, boolV true, boolV true,
              natV itP.au, boolV true, boolV true, boolV true, boolV true]⟩ =
            some (ServerIntegration.enc s5p.target) := by
          rw [ServerIntegration.step_guard]
          simp [MultiBounds.targetParams, s5p, s5, itP, itRes, ServerIntegration.Owner, ServerIntegration.Actor, hGen, hAG]
        have hStepA := MultiTakeoverStep.applyCurrentPush hGetAtt rfl hCoordStand4 hGuard5p
        have hNoCanAfter : NoCancelLanded
            { s5p with inFlightPushes := settleAttemptAt s5p.inFlightPushes s5.inFlightPushes.length
                       remote := applyRemoteCAS s5p.remote attP.expectedRef attP.targetRef attP.execGen attP.roster } := by
          intro p hp m hm hId hCan
          simp only [s5p, s5, attP, applyRemoteCAS, beq_self_eq_true, ↓reduceIte, List.mem_append] at hp
          rcases hp with hOld | hNew
          · exact hNoCan5 p hOld m hm hId hCan
          · obtain ⟨m', hm', hStand, hId', _⟩ := mem_rosterPairs_iff.mp hNew
            have hEq := unique_of_pairwise_taskID hInv5.idsOrdered hm' hm (hId'.trans hId.symm)
            subst hEq
            have h5 : m'.card.col = 5 := by have := hAllNorm4 m' hm'; simp [SlotNormalized, hCan] at this; exact this.1
            rw [standingReviewSlot_false_of_col5 h5] at hStand; cases hStand
        have hNoWAfter : noWithdrawnInLanded
            (applyRemoteCAS s5p.remote attP.expectedRef attP.targetRef attP.execGen attP.roster)
            s5p.members = true := by
          rw [noWithdrawnInLanded_iff]
          intro p hp m hm hId h5
          exact hNoCanAfter p hp m hm hId ((hInv5.membersValid m hm).archivedProps h5).1
        have hCleanAfter : remoteRosterClean
            (applyRemoteCAS s5p.remote attP.expectedRef attP.targetRef attP.execGen attP.roster)
            s5p.members = true := by
          unfold remoteRosterClean; rw [hNoWAfter]; simp [s5p, s5, attP, applyRemoteCAS]
        have hUnrevAdv : s.remote.reviewed = false →
            (applyRemoteCAS s5p.remote attP.expectedRef attP.targetRef attP.execGen attP.roster).advances =
            if (applyRemoteCAS s5p.remote attP.expectedRef attP.targetRef attP.execGen attP.roster).reviewed
            then 1 else 0 := by
          intro hUnrevS
          have hRef0S : s.remote.ref = 0 := by
            by_cases h0 : s.remote.ref = 0
            · exact h0
            · have := hInvS.remoteMatch.2.1.mpr (Nat.pos_of_ne_zero h0); rw [hUnrevS] at this; cases this
          have hAdv0S : s.remote.advances = 0 := hInvS.remoteMatch.1.trans hRef0S
          simp [s5p, s5, attP, applyRemoteCAS, hRemEq4, hAdv0S]
        refine ⟨_, .cons (before_same hStepP rfl) (.cons (before_same hStepA rfl) (.nil _)),
          hCleanAfter,
          .inr (by simp [s5p, s5, attP, applyRemoteCAS]),
          by simp [s5p, s5, attP, applyRemoteCAS],
          hNoCanAfter,
          hUnrevAdv,
          (fun hT => by cases hT),
          rfl, rfl, rfl, rfl, rfl, rfl, rfl, .inr rfl, (by dsimp [s5p, s5, itP, itRes]; omega),
          (by dsimp [s5p, s5, itP, itRes]; omega)⟩
    obtain ⟨s6, p3e, hClean6, hOwn6, hAdvLe6, hNoCan6, hAdvSingle6, hSameRem6, hB6, hMem6, hCo6, hRes6, hTSt6, _, hTAu6, hTPh6, hTRevPos6, hTRevRoom6⟩ := hP3e
    have hInv6 := path_preserves_inv (before_path p3e) hInv5
    have hCoord6 : step ServerGroupLease.M s6.bounds.coordParams (ServerGroupLease.enc s6.coord)
        ⟨"standing", [natV s6.target.au]⟩ = some (ServerGroupLease.enc s6.coord) := by
      rw [hB6, hCo6, hTAu6]; exact hCoordStand4
    have hGuard6 : step ServerIntegration.M s6.bounds.targetParams (ServerIntegration.enc s6.target)
        ⟨"guard", [boolV true, natV s6.target.gen, natV s6.target.gen, boolV true, boolV true,
          natV s6.target.au, boolV true, boolV true, boolV true, boolV true]⟩ =
        some (ServerIntegration.enc s6.target) := by
      rw [ServerIntegration.step_guard]
      simp [MultiBounds.targetParams, ServerIntegration.Owner, ServerIntegration.Actor,
        hInv6.targetValid.2.2.2.2.1, hInv6.targetValid.2.2.2.2.2.2.1, hTSt6]
    let itConf : ServerIntegration.It :=
      { s6.target with st := 3, ph := 3, live := false, rev := s6.target.rev + 1, ob := true }
    have hConf6 : step ServerIntegration.M s6.bounds.targetParams (ServerIntegration.enc s6.target)
        ⟨"confirm", [boolV true, natV s6.target.gen, natV s6.target.gen, boolV true, boolV true,
          natV s6.target.au, boolV true, boolV true, natV s6.target.rev, boolV true,
          boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc itConf) := by
      rw [ServerIntegration.step_confirm]
      simp [MultiBounds.targetParams, ServerIntegration.Owner, ServerIntegration.Actor,
        hInv6.targetValid.2.2.2.2.1, hInv6.targetValid.2.2.2.2.2.1, hInv6.targetValid.2.2.2.2.2.2.1,
        hTSt6, hTRevPos6, hTRevRoom6, hTPh6, itConf]
    let confirmed6 := confirmMemberMap s6.reservedMembers s6.members
    let s7 := { s6 with
      target := itConf
      committedExecs := fun k => if k == itConf.gen then some ⟨itConf, confirmed6⟩ else s6.committedExecs k
      members := attachReceipts itConf.gen confirmed6 s6.members }
    have hRemRes6 : ∀ p ∈ s6.remote.lastRoster, s6.reservedMembers p.1 = some p.2 := by
      intro p hp
      have hRos := (remoteRosterClean_extract hClean6).2.1
      rw [hRos, hMem6] at hp; rw [hRes6]
      exact rosterMemberMap_of_mem_rosterPairs hInv4.idsOrdered hp
    have hStepConf : MultiTakeoverStep s6 s7 :=
      .confirmTarget s6.target.gen s6.target.gen s6.target.au s6.target.rev true
        hClean6 hRemRes6 hOwn6 hCoord6 hGuard6 hConf6
    have hInv7 := step_preserves_inv hStepConf hInv6
    have hWrapReady7 : ∀ i m, i < s7.members.length → s7.members[i]? = some m → SlotWrapReady s7 m := by
      intro i m _ hGet7
      have hm7 : m ∈ s7.members := List.mem_of_getElem? hGet7
      simp only [s7, attachReceipts, List.mem_map] at hm7
      obtain ⟨m0, hm0, rfl⟩ := hm7
      have hm04 : m0 ∈ s4.members := by simpa [hMem6, s5] using hm0
      have hN0 := hAllNorm4 m0 hm04
      cases hG : m0.goal with
      | cancel =>
        simp only [SlotNormalized, hG] at hN0
        simp [SlotWrapReady, hG, standingReviewSlot_false_of_col5 hN0.1, hN0]
      | deliver =>
        simp only [SlotNormalized, hG] at hN0
        rcases hN0 with ⟨h4, _, _, _, _, _⟩ | ⟨h3, hExc, hH, hSt, hArch, hGB, hPur, hRg, hRr, _, hCyc, hUb, hRR, hER⟩
        · have hStF : standingReviewSlot m0 = false := by
            cases hS : standingReviewSlot m0 with
            | false => rfl
            | true => have := (standingReviewSlot_extract hS).1; omega
          simp [SlotWrapReady, hG, hStF, h4]
        · have hStandM0 : standingReviewSlot m0 = true := by
            unfold standingReviewSlot
            have hMP : memberAccepts "publication"
                [m0.delivery.pur != 0, m0.delivery.pur == 2, m0.delivery.rrev == m0.cardRev,
                 m0.delivery.rgen == m0.claim.gen, m0.cycleBound] = true := by
              rw [memberAccepts_publication_iff]; simp [hPur, hRg, hRr, hCyc]
            simp only [h3, hExc, hH, hSt, hArch, hMP, beq_self_eq_true, Bool.not_false,
              Option.isNone_none, Bool.and_true, Bool.true_and]; decide
          have hResHit : s6.reservedMembers m0.taskID = some m0.claim.gen := by
            rw [hRes6]; dsimp only [s5]; unfold rosterMemberMap; rw [find_unique_of_pairwise hInv4.idsOrdered hm04]; simp [hStandM0]
          have hMapHit : confirmed6 m0.taskID = some m0.claim.gen := by
            unfold confirmed6 confirmMemberMap; rw [find_unique_of_pairwise hInv6.idsOrdered hm0]; simp [hStandM0, hResHit]
          have hCondA : (standingReviewSlot m0 && (confirmed6 m0.taskID == some m0.claim.gen)) = true := by
            simp [hStandM0, hMapHit]
          simp only [hCondA, ↓reduceIte]; dsimp only [SlotWrapReady]
          refine .inr ⟨h3, hH, hSt, by simpa [s7, hB6, s5] using hGB, hUb,
            by simpa [s7, hB6, s5] using hRR, by simpa [s7, hB6, s5] using hER,
            itConf.gen, ⟨itConf, confirmed6⟩, rfl, by simp [s7], rfl, ?_, ?_⟩
          · rw [memberAccepts_receiptMember_iff]
            exact ⟨by simp [itConf, (hInv6.targetValid.2.2.2.2.2.2.2 hTSt6).2.2.1], by simp [h3], by simp [hMapHit]⟩
          · rw [completionAccepts_receiptMember_iff]
            exact ⟨by simp [hMapHit], by simp, by simp [itConf]⟩
    -- Phase 4: finish every col=3 deliver member
    obtain ⟨s8, p4, _, hRem8, _, _, hTerm8, _⟩ := finish_prefix s7.members.length s7 hInv7 (Nat.le_refl _) hWrapReady7
    have hInv8 := path_preserves_inv p4 hInv7
    have hAllTerm8 : ∀ m ∈ s8.members, (m.goal = .cancel → m.card.col = 5) ∧ (m.goal = .deliver → m.card.col = 4) := by
      intro m hm; obtain ⟨i, hi, rfl⟩ := List.mem_iff_getElem.mp hm
      have hLen8 : s8.members.length = s7.members.length := by
        simpa [MultiTakeoverModel.goals] using congrArg List.length (multi_takeover_preserves_intent p4).1.symm
      exact hTerm8 i _ (hLen8 ▸ hi) (List.getElem?_eq_getElem hi)
    have hBefore : BeforeFinish s6 s7 := by
      refine ⟨hStepConf, ?_⟩
      intro x hx hd
      obtain ⟨m, hm, rfl⟩ := List.mem_map.mp hx
      refine ⟨m, hm, ?_⟩
      split at hd <;> simp_all only [↓reduceIte, Bool.false_eq_true, and_self]
    let pPre : Path BeforeFinish s s7 :=
      p0.append (p1.append (p3a.append (p3b.append (p3c.append (hP3d.append (p3e.append (.cons hBefore (.nil _))))))))
    let pFull := (before_path pPre).append p4
    have hNoCan8 : NoCancelLanded s8 :=
      noCancelLanded_of_path_same_remote (.cons hStepConf p4) hRem8 hNoCan6
    refine ⟨s7, s8, pPre, hWrapReady7, p4, by rw [all_terminal_outcomes hInv8 hAllTerm8, (multi_takeover_preserves_intent pFull).1.symm, hGoalsS],
      (multi_takeover_authority_safety hInvS pFull).2.2.2.2.1, hInv8.remoteMatch.1, hInv8.remoteMatch.2.1,
      (by simpa [hRem8, s7, hRemEq4] using hAdvLe6), hNoCan8,
      (fun hF => by simpa [hRem8, s7] using hAdvSingle6 hF),
      (fun hNormS hCleanS => by
        have hMemEqS : s4.members = s.members :=
          hMem4.trans (hMem3.trans (hMem2.trans ((hId1 (by simpa [hMem0, hB0] using hNormS)).trans hMem0)))
        have hC4 : clean4 = true := by simpa [clean4, hRemEq4, hMemEqS] using hCleanS
        simpa [hRem8, s7, hRemEq4] using hSameRem6 hC4)⟩
  · -- Phase 2 fast path: every member is already terminal!
    have hAllTerm1 : ∀ m ∈ s1.members, (m.goal = .cancel → m.card.col = 5) ∧ (m.goal = .deliver → m.card.col = 4) := by
      intro m hm; have hN := hAllNorm1 m hm; constructor
      · intro hCan; simp only [SlotNormalized, hCan] at hN; exact hN.1
      · intro hDel; simp only [SlotNormalized, hDel] at hN
        rcases hN with h4 | h3
        · exact h4.1
        · exact absurd ⟨m, hm, hDel, h3.1⟩ hAnyUnfin
    let pPre := p0.append p1
    let pFull := before_path pPre
    have ready : ∀ i m, i < s1.members.length → s1.members[i]? = some m → SlotWrapReady s1 m := by
      intro i m _ hi
      have hm := List.mem_of_getElem? hi
      have h := hAllNorm1 m hm
      cases g : m.goal with
      | cancel => simpa [SlotWrapReady, SlotNormalized, g] using h
      | deliver => simp [SlotWrapReady, g, (hAllTerm1 m hm).2 g]
    have hRem1S : s1.remote = s.remote := hRem1.trans hRem0
    refine ⟨s1, s1, pPre, ready, .nil _, by rw [all_terminal_outcomes hInv1 hAllTerm1, hGoals1],
      (multi_takeover_authority_safety hInvS pFull).2.2.2.2.1, hInv1.remoteMatch.1, hInv1.remoteMatch.2.1,
      (by rw [hRem1S]; exact Nat.le_succ _),
      noCancelLanded_of_path_same_remote pFull hRem1S hNoCancel,
      (fun hF => by
        have hRef0 : s.remote.ref = 0 := by
          by_cases h0 : s.remote.ref = 0
          · exact h0
          · have := hInvS.remoteMatch.2.1.mpr (Nat.pos_of_ne_zero h0); rw [hF] at this; cases this
        rw [hRem1S, hF]; exact hInvS.remoteMatch.1.trans hRef0),
      (fun _ _ => hRem1S)⟩

theorem multi_takeover_reachable_split_progress
    (bounds : MultiBounds) (gs : List Goal) (startID : Nat := 1) {s : MultiState}
    (hPref : Path MultiTakeoverStep (initialState bounds gs startID) s)
    (budget : ProgressBudget s) :
    ∃ mid t : MultiState,
      Path BeforeFinish s mid ∧
      (∀ i m, i < mid.members.length → mid.members[i]? = some m → SlotWrapReady mid m) ∧
      Path MultiTakeoverStep mid t ∧
      multiOutcomes t = some gs ∧
      (∀ g ce, s.committedExecs g = some ce → t.committedExecs g = some ce) ∧
      t.remote.advances = t.remote.ref ∧
      (t.remote.reviewed = true ↔ 0 < t.remote.ref) ∧
      t.remote.advances ≤ s.remote.advances + 1 ∧
      NoCancelLanded t ∧
      (s.remote.reviewed = false → t.remote.advances = if t.remote.reviewed then 1 else 0) ∧
      ((∀ m ∈ s.members, SlotNormalized s.bounds m) → remoteRosterClean s.remote s.members = true →
        t.remote = s.remote) := by
  have hInvS := path_preserves_inv hPref (initialState_inv bounds gs startID)
  have hGoalsInit : MultiTakeoverModel.goals (initialState bounds gs startID) = gs := by
    unfold MultiTakeoverModel.goals initialState initSlots; rw [List.map_map]
    exact list_map_fst_zipIdx gs startID
  have hGoalsS : MultiTakeoverModel.goals s = gs :=
    (multi_takeover_preserves_intent hPref).1.symm.trans hGoalsInit
  exact multi_takeover_invariant_split_progress gs hInvS hGoalsS budget

theorem multi_takeover_reachable_progress
    (bounds : MultiBounds) (gs : List Goal) (startID : Nat := 1) {s : MultiState}
    (hPref : Path MultiTakeoverStep (initialState bounds gs startID) s)
    (tcb : MultiTakeoverTCB s) :
    ∃ t : MultiState,
      Path MultiTakeoverStep s t ∧
      multiOutcomes t = some gs ∧
      (∀ g ce, s.committedExecs g = some ce → t.committedExecs g = some ce) ∧
      t.remote.advances = t.remote.ref ∧
      (t.remote.reviewed = true ↔ 0 < t.remote.ref) ∧
      t.remote.advances ≤ s.remote.advances + 1 ∧
      NoCancelLanded t ∧
      (s.remote.reviewed = false → t.remote.advances = if t.remote.reviewed then 1 else 0) ∧
      ((∀ m ∈ s.members, SlotNormalized s.bounds m) → remoteRosterClean s.remote s.members = true →
        t.remote = s.remote) := by
  obtain ⟨_, t, a, _, b, rest⟩ := multi_takeover_reachable_split_progress bounds gs startID hPref (.inl tcb)
  exact ⟨t, (before_path a).append b, rest⟩

/-- At the generation ceiling an expiry and re-claim is impossible. The
standing branch still reaches the requested outcomes at that generation. -/
theorem standing_at_ceiling_progress
    (bounds : MultiBounds) (gs : List Goal) (startID : Nat) {s : MultiState}
    (p : Path MultiTakeoverStep (initialState bounds gs startID) s)
    (ready : StandingBudget s) (ceiling : s.target.gen = s.bounds.maxTargetGen) :
    ∃ t, Path MultiTakeoverStep s t ∧ multiOutcomes t = some gs ∧ t.target.gen = s.target.gen := by
  obtain ⟨_, t, pre, _, post, out, -⟩ :=
    multi_takeover_reachable_split_progress bounds gs startID p (.inr ready)
  have path := (before_path pre).append post
  have inv := path_preserves_inv p (initialState_inv bounds gs startID)
  have upper := (path_preserves_inv path inv).targetValid.2.2.2.2.1
  rw [← (multi_takeover_preserves_intent path).2.2, ← ceiling] at upper
  exact ⟨t, path, out, Nat.le_antisymm upper (multi_takeover_authority_safety inv path).2.1⟩

end KanderFormal.Proofs.MultiTakeoverProgress
