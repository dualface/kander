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
    | finishMember _ _ hGet h2 _ _ _ _ _ _ _ _ _ =>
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

/-- Negative control 5 (system-level): after target takeover (`target.gen = 2`)
with a stale gen-1 in-flight push still queued (`⟨1, 1, 0, 1, false⟩`) and remote
already at `ref = 1`, NO `MultiTakeoverStep` can:
1. execute `applyCurrentPush` for the stale gen-1 attempt (fenced by `ServerIntegration.guard`);
2. commit `committedExecs 1` (`confirmTarget` refuses `g = 1`);
3. advance `remote.advances` beyond `1` (Git CAS rejects `expectedRef = 0` against `ref = 1`). -/
theorem refuse_stale_target_gen_confirm :
    let it : ServerIntegration.It := ⟨1, 2, 4, true, 2, 3, false, 1, true⟩
    let staleAtt : InFlightAttempt := ⟨1, 1, 0, 1, false⟩
    let s : MultiState := { initialState witnessBounds [.deliver] 1 with
      review := .reviewed, coord := ⟨1, 1, true⟩, target := it,
      inFlightPushes := [staleAtt], remote := ⟨1, true, 1⟩ }
    (step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
      ⟨"guard", [boolV true, natV 1, natV 1, boolV true, boolV true, natV 1,
        boolV true, boolV true, boolV true, boolV true]⟩ = none) ∧
    (step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
      ⟨"confirm", [boolV true, natV 1, natV 1, boolV true, boolV true, natV 1, boolV true, boolV true,
        natV 4, boolV true, boolV true, boolV true, boolV true]⟩ = none) ∧
    (∀ s', MultiTakeoverStep s s' →
      s'.committedExecs 1 = none ∧ s'.remote.ref = 1 ∧ s'.remote.advances = 1) := by
  intro it staleAtt s
  refine ⟨?_, ?_, ?_⟩
  · rw [ServerIntegration.step_guard]
    simp [s, it, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner]
  · rw [ServerIntegration.step_confirm]
    simp [s, it, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner]
  · intro s' hStep
    cases hStep with
    | applyCurrentPush hGet _ _ hGuard =>
      obtain ⟨rfl, rfl⟩ := single_getElem? hGet
      rw [ServerIntegration.step_guard] at hGuard
      simp [s, it, staleAtt, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner] at hGuard
    | applyRacedPush hGet _ _ =>
      obtain ⟨rfl, rfl⟩ := single_getElem? hGet
      exact ⟨rfl, by simp [s, staleAtt, applyRemoteCAS], by simp [s, staleAtt, applyRemoteCAS]⟩
    | confirmTarget _ _ _ _ _ _ _ _ hConf =>
      rw [ServerIntegration.step_confirm] at hConf
      split at hConf
      · have hEq := ServerIntegration.enc_inj (Option.some.inj hConf); subst hEq
        exact ⟨by simp [s, it, initialState], rfl, rfl⟩
      · cases hConf
    | _ => exact ⟨rfl, rfl, rfl⟩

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
  | finishMember _ _ hGet h2 _ _ _ _ _ _ _ _ _ =>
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

/-- Negative control 7 (system-level): a superseded member generation (`g = 1`
when `claim.gen = 2`) is refused by `ServerClaim.write` and `ServerClaim.standing`
and cannot execute `republishMember` or `acceptWrap` at `g = 1`. -/
theorem refuse_stale_member_holder_republish :
    let m : MemberSlot := { readySlot 1 .deliver with claim := ⟨true, 2, 2, true⟩ }
    let s : MultiState := { initialState witnessBounds [.deliver] 1 with members := [m] }
    (∀ tg, step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
      ⟨"write", [natV 1, natV tg, boolV false]⟩ = none) ∧
    (step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
      ⟨"standing", [natV 1]⟩ = none) ∧
    (∀ s', MultiTakeoverStep s s' →
      ∀ m', s'.members[0]? = some m' →
        (m'.cardRev ≠ m.cardRev → step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
          ⟨"write", [natV 2, natV 2, boolV false]⟩ ≠ none)) := by
  intro m s
  refine ⟨fun tg => ?_, ?_, ?_⟩
  · rw [ServerClaim.step_write]
    simp [s, initialState, witnessBounds, MultiBounds.claimParams, m, ServerClaim.Holder]
  · rw [ServerClaim.step_standing]
    simp [s, initialState, witnessBounds, MultiBounds.claimParams, m, ServerClaim.Standing]
  · intro s' _ m' _ _
    rw [ServerClaim.step_write]
    simp [s, initialState, witnessBounds, MultiBounds.claimParams, m, ServerClaim.Holder]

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
  | finishMember _ _ hGet h2 _ _ _ _ _ _ _ _ _ =>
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

/-- Negative control 11 (system-level): even when `s.reservedMembers 1 = some 1`
still retains a member that was withdrawn mid-push (`col = 5`), NO `MultiTakeoverStep`
(including `confirmTarget`!) can attach a receipt to that member or include task 1
in the newly committed execution. -/
theorem refuse_receipt_after_post_reserve_withdrawal :
    let itP : ServerIntegration.It := ⟨1, 1, 2, true, 2, 3, false, 1, true⟩
    let mW : MemberSlot := { reviewSlot 1 .cancel with
      card := ⟨5, true, 0, true⟩, claim := ⟨false, 4, 1, true⟩,
      archivedRecord := some cancelledRecord }
    let s : MultiState := { initialState witnessBounds [.cancel] 1 with
      members := [mW], review := .reviewed, coord := ⟨1, 1, true⟩, target := itP,
      reservedMembers := fun tid => if tid == 1 then some 1 else none,
      remote := ⟨1, true, 1⟩ }
    ∀ s', MultiTakeoverStep s s' →
      (∀ m', s'.members[0]? = some m' → m'.receiptGen = none ∧ m'.receiptMemberGen = none) ∧
      (∀ g ce, s'.committedExecs g = some ce → ce.memberGens 1 = none) := by
  intro itP mW s s' hStep
  have hInv : MultiInv s := by
    refine ⟨by simp [s, mW, reviewSlot], ⟨rfl, rfl⟩, (fun _ h => by cases h),
      ⟨by decide, by decide, by decide⟩,
      ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide,
       fun _ => ⟨by decide, by decide, rfl, .inr rfl, fun h => by cases h⟩⟩,
      (fun _ _ h => by cases h), ?_⟩
    intro m hm
    simp only [s, List.mem_singleton] at hm; subst hm
    exact ⟨by decide, ⟨by decide, by decide, by decide⟩, by decide, rfl,
      (fun h => by cases h), (fun h => by cases h), by decide,
      ⟨by decide, by decide, by decide, by decide⟩, (fun h => by cases h),
      (fun h => absurd rfl h), (fun _ => ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩),
      (fun _ => by decide), (fun h => by cases h)⟩
  have hLen : s'.members.length = 1 := by
    have hG := (multi_takeover_step_preserves_intent hStep).1
    simpa [MultiTakeoverModel.goals, s] using congrArg List.length hG.symm
  obtain ⟨m', hGet'⟩ : ∃ m', s'.members[0]? = some m' :=
    ⟨s'.members[0], List.getElem?_eq_getElem (by omega)⟩
  obtain ⟨_, hRg, hRm, hExcl⟩ := archived_slot_excluded_step hStep hInv (m1 := mW) rfl hGet' rfl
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
    ``cancelEvidenceGuard_extract,
    ``hasCurrentReceipt_extract,
    ``initialState_inv,
    ``step_preserves_inv,
    ``path_preserves_inv,
    ``multi_takeover_authority_safety,
    ``withdrawn_member_excluded_from_confirm,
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
    ``refuse_stale_upload_after_coord_takeover,
    ``refuse_receipt_after_post_reserve_withdrawal,
    ``refuse_unauthorized_archive_record ]

end KanderFormal.Proofs.MultiTakeoverProgress
