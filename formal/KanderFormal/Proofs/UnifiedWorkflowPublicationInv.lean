import KanderFormal.Proofs.UnifiedWorkflowCoupling

namespace KanderFormal.Proofs.UnifiedWorkflow
open KanderFormal

/-! ## `ReviewPublicationProgress` invariant and preservation across `PubStep` -/

/-- Structural safety invariant for `ReviewPublicationProgress.MultiPubState`:
`status ∈ {0, 1, 2}`, prepared state (`status = 1`) maintains `ValidPartialPrepared`
on the current world or a frozen pre-drift snapshot with an outdated member,
and published state (`status = 2`) carries both
`material` and `publishedResult`. -/
def ReviewPubInv (s : ReviewPublicationProgress.MultiPubState) : Prop :=
  s.status < 3 ∧
  (s.status = 1 → ∀ mat, s.material = some mat →
    ReviewPublicationProgress.ValidPartialPrepared s mat ∨
    (ReviewPublicationProgress.Outdated s mat ∧
      ∃ world, ReviewPublicationProgress.ValidPartialPrepared { s with world := world } mat)) ∧
  (s.status = 2 → s.material.isSome ∧ s.publishedResult.isSome)

theorem initialPub_inv (world : Nat → ReviewPublicationProgress.CardState) :
    ReviewPubInv (ReviewPublicationProgress.initialPub world) :=
  ⟨by simp [ReviewPublicationProgress.initialPub],
   fun h => by simp [ReviewPublicationProgress.initialPub] at h,
   fun h => by simp [ReviewPublicationProgress.initialPub] at h⟩

open ReviewPublicationProgress in
theorem reviewPubStep_preserves_inv {s s' : ReviewPublicationProgress.MultiPubState}
    (hInv : ReviewPubInv s) (hStep : ReviewPublicationProgress.PubStep s s') :
    ReviewPubInv s' := by
  have hEdge := hStep
  cases hStep with
  | concurrentChange id d _ =>
    refine ⟨hInv.1, fun hs mat hm => ?_, hInv.2.2⟩
    rcases hInv.2.1 hs mat hm with hv | ⟨⟨m, hmem, hd⟩, world, hv⟩
    · by_cases hit : ∃ m ∈ mat.members, m.id = id
      · obtain ⟨m, hmem, rfl⟩ := hit
        obtain ⟨hr, -, hc⟩ := hv.2.2.2.1 m hmem
        have hg := ((claimStanding_iff ..).mp hc).2
        refine .inr ⟨⟨m, hmem, ?_⟩, s.world, hv⟩
        cases d <;> simp [interfere, changed, hr, hg]
      · have same : ∀ m ∈ mat.members, (interfere s id d).world m.id = s.world m.id := by
          intro m hmem
          have hne : m.id ≠ id := fun he => hit ⟨m, hmem, he⟩
          simp [interfere, hne]
        refine .inl ⟨hs, hm, hv.2.2.1, ?_, ?_⟩
        · intro m hmem; rw [same m hmem]; exact hv.2.2.2.1 m hmem
        · intro m hmem a ha
          unfold approvalMatches
          rw [same m hmem]
          exact hv.2.2.2.2 m hmem a ha
    · refine .inr ⟨⟨m, hmem, ?_⟩, world, hv⟩
      simp only [interfere]
      split
      · cases d <;> simp only [changed] <;> omega
      · exact hd
  | uploadRosterPart _ _ _ _ _ _ _ _ _ => exact hInv
  | repeatRosterPart _ _ _ _ _ _ _ _ => exact hInv
  | startInline mat hVal _ hMatch _ =>
    refine ⟨by simp, fun _ m hm => ?_, fun h => by simp at h⟩
    simp only [Option.some.injEq] at hm; subst hm
    exact .inl ⟨rfl, rfl, hVal, hMatch, fun _ _ _ h => by cases h⟩
  | startPaged _ mat _ _ _ hVal hMatch _ =>
    refine ⟨by simp, fun _ m hm => ?_, fun h => by simp at h⟩
    simp only [Option.some.injEq] at hm; subst hm
    exact .inl ⟨rfl, rfl, hVal, hMatch, fun _ _ _ h => by cases h⟩
  | prepareRetry _ _ _ _ _ => exact hInv
  | confirmMember mat m reqDig reqRev reqGen presGen presTok hMat hMem appr hRec hKern =>
    have hK := hKern
    rw [ReviewPublication.step_confirm] at hK
    simp at hK
    have hSt1 : s.status = 1 := hK.1
    have hVpp := hInv.2.1 hSt1 mat hMat
    refine ⟨hInv.1, fun _ mat' hMat' => ?_, fun h2 => by dsimp only at h2; omega⟩
    dsimp only at hMat'
    rw [hMat] at hMat'; cases hMat'
    rcases hVpp with hVpp | ⟨ho, world, hv⟩
    case inr =>
      have same := (outdated_path_cannot_publish hSt1 hMat ho (.cons hEdge (.nil _))).2.2
      refine .inr ⟨ho, world, hSt1, hMat, hv.2.2.1, hv.2.2.2.1, ?_⟩
      intro x hx a ha
      rw [same] at ha
      exact hv.2.2.2.2 x hx a ha
    refine .inl ⟨hSt1, hMat, hVpp.2.2.1, hVpp.2.2.2.1, ?_⟩
    intro x hx a ha
    dsimp only at ha
    by_cases hEq : x.id = m.id
    · simp only [hEq, ↓reduceIte, Option.some.injEq] at ha; subst ha
      have hXM : x = m := by
        have hNodup := hVpp.2.2.1.2.1
        have hAux : ∀ (ms : List RosterAssembly.VersionedMember),
            (ms.map (·.id)).Nodup → ∀ a ∈ ms, ∀ b ∈ ms, a.id = b.id → a = b := by
          intro ms; induction ms with
          | nil => intro _ _ ha; cases ha
          | cons hd tl ih =>
            intro hnd a ha b hb heq
            simp only [List.map_cons, List.nodup_cons] at hnd
            rcases List.mem_cons.mp ha with rfl | ha' <;> rcases List.mem_cons.mp hb with rfl | hb'
            · rfl
            · exact absurd (heq ▸ List.mem_map_of_mem hb') hnd.1
            · exact absurd (heq.symm ▸ List.mem_map_of_mem ha') hnd.1
            · exact ih hnd.2 a ha' b hb' heq
        exact hAux mat.members hNodup x hx m hMem hEq
      subst hXM
      obtain ⟨_, hDig, hRev, hGen, _⟩ := hK
      unfold ReviewPublicationProgress.approvalMatches
      simp [hRec, hDig, hRev, hGen]
    · simp only [hEq, ↓reduceIte] at ha
      exact hVpp.2.2.2.2 x hx a ha
  | commitPublish mat _ _ _ _ _ hMat _ _ _ _ =>
    exact ⟨by simp, fun h => by simp at h, fun _ => ⟨by simp [hMat], rfl⟩⟩
  | replayPublish _ _ _ _ _ => exact hInv

end KanderFormal.Proofs.UnifiedWorkflow
