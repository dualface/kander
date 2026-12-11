import KanderFormal.Proofs.MultiTakeoverWitnesses

/-! Direct negative-control refusal theorems (`¬ MultiTakeoverStep` / kernel
blocking) for `MultiTakeoverProgress`, plus the `audited` theorem registry for
`formal/Audit.lean`. -/
namespace KanderFormal.Proofs.MultiTakeoverProgress

open KanderFormal Machines WorkflowProgress WorkflowRecords MultiTakeoverModel

private theorem single_getElem? {α : Type _} {x y : α} {idx : Nat}
    (h : [x][idx]? = some y) : idx = 0 ∧ y = x := by
  cases idx with
  | zero => simp at h; exact ⟨rfl, h.symm⟩
  | succ _ => simp at h

/-- Negative control 1: an active member claim (`st = 2, live = true`) cannot be
preempted by any non-holder or non-restart takeover attempt (`ServerClaim.takeover = none`). -/
theorem refuse_preempt_active_member_claim (expected g tg : Nat) (restart : Bool)
    (hNonSelf : restart = false ∨ g ≠ 1 ∨ tg ≠ 1) :
    let cl : ServerClaim.Cl := ⟨true, 2, 1, true⟩
    step ServerClaim.M witnessBounds.claimParams (ServerClaim.enc cl)
      ⟨"takeover", [natV expected, boolV true, boolV restart, natV g, natV tg]⟩ = none := by
  dsimp only
  rw [ServerClaim.step_takeover]
  rcases hNonSelf with rfl | hg | htg
  · simp [witnessBounds, MultiBounds.claimParams, ServerClaim.Valid]
  · simp [witnessBounds, MultiBounds.claimParams, ServerClaim.Valid, ServerClaim.Holder, hg]
  · simp [witnessBounds, MultiBounds.claimParams, ServerClaim.Valid, ServerClaim.Holder, htg]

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
      review := .reviewed, coord := ⟨2, 1, true⟩, target := it, remote := ⟨true, 1⟩ }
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

/-- Negative control 5: a stale target generation (`g = 1` when `it.gen = 2`) is refused by `ServerIntegration.confirm`. -/
theorem refuse_stale_target_gen_confirm :
    let it : ServerIntegration.It := ⟨1, 2, 4, true, 2, 3, false, 1, true⟩
    step ServerIntegration.M witnessBounds.targetParams (ServerIntegration.enc it)
      ⟨"confirm", [boolV true, natV 1, natV 1, boolV true, boolV true, natV 1, boolV true, boolV true,
        natV 4, boolV true, boolV true, boolV true, boolV true]⟩ = none := by
  dsimp only
  rw [ServerIntegration.step_confirm]
  simp [witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner]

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
      remote := ⟨true, 1⟩ }
    ∀ s', MultiTakeoverStep s s' → ∀ m', s'.members[0]? = some m' →
      m'.dispatch.bound = false ∧ m'.card.col ≠ 4 := by
  intro itC m s s' hStep m' hGet'
  cases hStep with
  | prepareWrap hGet _ _ hRec _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [HasCurrentReceipt, m, readySlot] at hRec
  | acceptWrap _ _ hGet _ _ hAcc _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    rw [Dispatch.step_accept] at hAcc; simp [m, readySlot, initDispatch, Dispatch.Fenced] at hAcc
  | endWrap _ _ hGet hEnd =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    rw [Dispatch.step_end] at hEnd; simp [m, readySlot, initDispatch, Dispatch.Fenced] at hEnd
  | finishMember _ _ hGet h2 _ _ _ _ _ _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot] at h2
  | advanceToTodo hGet h0 _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot] at h0
  | claimMember hGet h1 _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot] at h1
  | submitMember _ _ hGet _ h2 _ _ _ _ _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot] at h2
  | republishMember _ _ hGet _ _ _ _ _ _ _ | expireMember hGet _ | renewMember _ _ hGet _
  | releaseMember _ _ hGet _ | auditMember _ hGet _ | takeoverMember _ _ _ _ hGet _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    simp [s, setSlot] at hGet'; subst hGet'; simp [m, readySlot, initDispatch]
  | reclaimMember _ _ _ _ hGet _ hMove _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet
    rw [CardLifecycle.step_move] at hMove
    split at hMove
    · have hEq := CardLifecycle.enc_inj (Option.some.inj hMove); subst hEq
      simp [s, setSlot] at hGet'; subst hGet'; simp [m, readySlot, initDispatch]
    · cases hMove
  | archiveCancelMember hGet hCan _ _ _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot] at hCan
  | confirmTarget _ _ _ _ _ _ _ _ hC =>
    rw [ServerIntegration.step_confirm] at hC
    simp [s, itC, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner] at hC
  | _ => simp [s] at hGet'; subst hGet'; simp [m, readySlot, initDispatch]

/-- Negative control 7: a superseded member generation (`g = 1` when `claim.gen = 2`) is refused by `ServerClaim.write`. -/
theorem refuse_stale_member_holder_republish :
    let cl : ServerClaim.Cl := ⟨true, 2, 2, true⟩
    step ServerClaim.M witnessBounds.claimParams (ServerClaim.enc cl)
      ⟨"write", [natV 1, natV 1, boolV false]⟩ = none := by
  dsimp only
  rw [ServerClaim.step_write]
  simp [witnessBounds, MultiBounds.claimParams, ServerClaim.Holder]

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
    simp [MultiTakeoverModel.goals, s, readySlot, hGet'] at h0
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
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot] at h1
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
  | archiveCancelMember hGet hCan _ _ _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot] at hCan
  | submitMember _ _ hGet _ h2 _ _ _ _ _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot] at h2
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
    rw [Dispatch.step_end] at hEnd; simp [m, readySlot, initDispatch, Dispatch.Fenced] at hEnd
  | finishMember _ _ hGet h2 _ _ _ _ _ _ _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot] at h2
  | advanceToTodo hGet h0 _ =>
    obtain ⟨rfl, rfl⟩ := single_getElem? hGet; simp [m, readySlot] at h0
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

/-! ## Audit registry for `formal/Audit.lean` -/

def audited : List Lean.Name :=
  [ ``multi_takeover_step_preserves_intent,
    ``multi_takeover_preserves_intent,
    ``initialState_inv,
    ``step_preserves_inv,
    ``path_preserves_inv,
    ``multi_takeover_authority_safety,
    ``multi_push_advances_match_ref,
    ``multi_takeover_reachable_progress,
    ``multi_takeover_four_member_witness,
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
    ``refuse_stale_upload_after_coord_takeover ]

end KanderFormal.Proofs.MultiTakeoverProgress
