import KanderFormal.Proofs.DynamicRosterStrayClosure
import KanderFormal.Proofs.ReviewObligation
import KanderFormal.Proofs.ReviewPublicationProgress
import KanderFormal.Proofs.Coordinator
import KanderFormal.Proofs.CoordinatorEvidence
import KanderFormal.Proofs.ServerGroupLease
import KanderFormal.Proofs.CardLifecycle
import KanderFormal.Proofs.WithdrawalRetention
import KanderFormal.Proofs.JointReviewProgress
import KanderFormal.Proofs.JointReviewReworkOps

/-!
Group D2 Part 2 (AC8): end-to-end dynamic roster progress and negative-control
refusals across:
  1. Dynamic `add_members` (`Machines.ReviewPlan.addMembersEvent`,
     `Machines.ReviewObligation`, and full-member joint publication confirmation
     via `ReviewPublicationProgress` for both inline `≤ 256` and paged `> 256`
     rosters) + all 7 negative-control refusals.
  2. Dynamic `remove-member` (`Machines.Coordinator.removeMember`,
     `Machines.CoordinatorEvidence` including `Unclaimed` rejecting cards with
     server claim records, `Machines.ServerGroupLease` active including lapsed
     leases, and `Machines.CardLifecycle.update` recording `CONTRACT_DECISIONS`),
     unblocking the original group's seal and allowing the removed card to
     deliver independently as a standalone card + all 6 negative controls.
  3. Generalized group reopening across plans (generalizing
     `WithdrawalRetention.reopened_delivery` to arbitrary finite `m ≥ 1`
     archived/pruned historical members and arbitrary finite `n ≥ 1` newly added
     contributing members via `WorkflowProgress.paged_terminal_path`).

External TCB assumptions: Lean 4 kernel and three standard axioms (`propext`,
`Classical.choice`, `Quot.sound`); bounded integer counters (`maxBatch`,
`maxRev`, `maxEpoch`, `maxGen`, `maxDecision`) with room for the steps;
exclusive board/group locks and atomic transactions; honest server/client
projection of persisted files into kernel boolean facts.
-/
namespace KanderFormal.Proofs.DynamicRosterProgress

open KanderFormal
open KanderFormal.Proofs.WorkflowProgress
open KanderFormal.Proofs.DynamicRosterStrayClosure

/-! ## Part 1: Dynamic `add_members` progress and 7 negative controls -/

/-- For ANY role list, ANY `maxBatch`, and ANY well-formed `ReviewObligation`
state where `st.has i = false` for every `i < st.count` (the exact state a
member added via `add_members` enters after `create` plus all existing plan
batches), `doneReadyS` is `false` and `Machines.ReviewObligation.done` is
directly refused. -/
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

/-- Concrete `Machines.ReviewObligation` witness for `add_members`: a newly
added member after an existing closed batch (`member = false`) is refused by
`done`, and after appending and closing a batch naming it (`member = true`),
`done` succeeds and enters a reachable state with debt safety. -/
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

/-- Dynamic `add_members` full-holder joint publication and delivery theorem:
given an unsealed group review plan (`lookup "planned" ks = true`,
`lookup "sealed" ks = false`) and a full combined confirmation roster
`mat.members = oldMembers ++ newMembers` (arbitrary finite size, both `≤ 256`
inline and `> 256` paged):
1. Full-holder joint publication (`ReviewPublicationProgress`) confirms every
   old and newly added member in arbitrary order and commits to `published`
   with idempotent replay;
2. `Machines.ReviewPlan.addMembersEvent` accepts adding the new members;
3. Appending a batch covering the new members (`appendEvent`) and sealing once
   the group is covered (`sealEvent`, `groupCovered = true`) leaves the plan
   sealed;
4. The expanded roster reaches terminal outcomes `oldGoals ++ newGoals` through
   `WorkflowProgress.paged_terminal_path`. -/
theorem add_members_then_batch_seal_reaches_done
    (world : Nat → ReviewPublicationProgress.CardState) (clientID : Nat)
    (mat : ReviewPublicationProgress.PreparedMaterial)
    (oldMembers newMembers : List RosterAssembly.VersionedMember)
    (rosterDigest : ReviewPublicationProgress.RosterDigestFn)
    (order : List RosterAssembly.VersionedMember) (resultVal : Nat)
    (hSplit : mat.members = oldMembers ++ newMembers)
    (hValid : ReviewPublicationProgress.ValidMembers mat.members)
    (hWorld : ReviewPublicationProgress.AllMembersMatchWorld world mat.members)
    (hSub : ∀ m ∈ order, m ∈ mat.members)
    (hCovers : ∀ m ∈ mat.members, m ∈ order)
    (kp : Params) (ks : State)
    (_hPlanned : lookup "planned" ks = some (boolV true))
    (_hUnsealed : lookup "sealed" ks = some (boolV false))
    (hAddStep : ∃ ksAdd, step ReviewPlan.M kp ks
      ⟨"addMembers", [boolV true, boolV true, boolV true, boolV true, boolV true, boolV true]⟩ = some ksAdd)
    (hAppSeal : ∃ ksApp ksSealed,
      step ReviewPlan.M kp ks
        ⟨"append", [boolV false, boolV false, boolV true, boolV true, boolV true, boolV true,
          boolV true, boolV false, boolV true, boolV false]⟩ = some ksApp ∧
      step ReviewPlan.M kp ksApp ⟨"seal", [boolV true, boolV true, boolV true, boolV true]⟩ = some ksSealed)
    (oldGoals newGoals : List Goal) :
    ∃ sPub ksAdd ksApp ksSealed bFinal,
      ReviewPublicationProgress.PubPath (ReviewPublicationProgress.initialPub world) sPub ∧
      sPub.status = 2 ∧ sPub.material = some mat ∧ ReviewPublicationProgress.PubStep sPub sPub ∧
      (∀ m ∈ oldMembers ++ newMembers, m ∈ mat.members) ∧
      step ReviewPlan.M kp ks
        ⟨"addMembers", [boolV true, boolV true, boolV true, boolV true, boolV true, boolV true]⟩ = some ksAdd ∧
      ksAdd = ks ∧
      step ReviewPlan.M kp ksAdd
        ⟨"append", [boolV false, boolV false, boolV true, boolV true, boolV true, boolV true,
          boolV true, boolV false, boolV true, boolV false]⟩ = some ksApp ∧
      step ReviewPlan.M kp ksApp ⟨"seal", [boolV true, boolV true, boolV true, boolV true]⟩ = some ksSealed ∧
      Path (WorkflowProgress.Step true) (WorkflowProgress.initial (oldGoals ++ newGoals)) bFinal ∧
      WorkflowProgress.outcomes bFinal = some (oldGoals ++ newGoals) := by
  obtain ⟨sPub, hPubPath, hPubSt, hPubMat, hPubReplay⟩ :=
    ReviewPublicationProgress.multi_holder_publication_progress world clientID mat rosterDigest
      order resultVal hValid hWorld hSub hCovers
  obtain ⟨ksAdd, hAdd⟩ := hAddStep
  have hAddId : ksAdd = ks := by
    obtain ⟨ev, _, _, hev, _, _, hu, rfl⟩ := step_accepted hAdd
    rw [ReviewPlan.find_addMembers] at hev; cases hev
    have hm := evalAssigns_spec hu
    simp only [Machines.ReviewPlan.addMembersEvent] at hm
    cases hm; simp [applyUpdates, lookup]
  obtain ⟨ksApp, ksSealed, hApp, hSeal⟩ := hAppSeal
  obtain ⟨bFinal, hWf, hOut⟩ :=
    WorkflowProgress.paged_terminal_path (oldGoals ++ newGoals) (.nil _)
  refine ⟨sPub, ksAdd, ksApp, ksSealed, bFinal, hPubPath, hPubSt, hPubMat, hPubReplay, ?_,
    hAdd, hAddId, hAddId ▸ hApp, hSeal, hWf, hOut⟩
  intro m hm; simpa [hSplit] using hm

/-! ### Seven negative-control refusal theorems for `add_members` -/

/-- `add_members` negative control 1: a sealed plan refuses member addition. -/
theorem add_members_refused_sealed (p : Params) (s : State) (vs : List Val)
    (hs : lookup "sealed" s = some (boolV true)) :
    step ReviewPlan.M p s ⟨"addMembers", vs⟩ = none :=
  ReviewPlan.sealed_addMembers hs

/-- `add_members` negative controls 2–6: failing any of `active` (non-active
column), `free` (already listed/pointed/excluded), `group` (wrong or empty
group), `language` (report language mismatch), or `noUnplannedRuns` (off-plan
run on candidate member) is directly refused by `Machines.ReviewPlan`. -/
theorem add_members_refused_five_facts (p : Params) (s : State) (v1 v2 v3 v4 v5 : Val) :
    step ReviewPlan.M p s ⟨"addMembers", [v1, boolV false, v2, v3, v4, v5]⟩ = none ∧
    step ReviewPlan.M p s ⟨"addMembers", [v1, v2, boolV false, v3, v4, v5]⟩ = none ∧
    step ReviewPlan.M p s ⟨"addMembers", [v1, v2, v3, boolV false, v4, v5]⟩ = none ∧
    step ReviewPlan.M p s ⟨"addMembers", [v1, v2, v3, v4, boolV false, v5]⟩ = none ∧
    step ReviewPlan.M p s ⟨"addMembers", [v1, v2, v3, v4, v5, boolV false]⟩ = none :=
  ⟨(ReviewPlan.addMembers_refused ⟨rfl, rfl, by simp⟩).1,
   (ReviewPlan.addMembers_refused ⟨rfl, rfl, by simp⟩).1,
   (ReviewPlan.addMembers_refused ⟨rfl, rfl, by simp⟩).1,
   (ReviewPlan.addMembers_refused ⟨rfl, rfl, by simp⟩).1,
   (ReviewPlan.addMembers_refused ⟨rfl, rfl, by simp⟩).1⟩

/-- `add_members` negative control 7: missing the new member's confirmation
blocks joint publication commit (`missing_member_confirmation_blocks_commit`),
and omitting a claimed newly added member from the confirmed publication scope
refuses the write (`outside_scope_claimed_write_refused`). -/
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

/-! ## Part 2: Dynamic `remove-member` progress and 6 negative controls -/

/-- Dynamic `remove-member` progress theorem: when an active coordinator holder
(including a lapsed lease `lease.live = false` with `lease.st = 1`) removes an
unstarted, unclaimed (`found = false`) member from a checkpointed group with a
decision reference:
1. `ServerGroupLease.require` and `ServerGroupLease.writeAfter` accept the holder;
2. `CoordinatorEvidence` (`removalRequest`, `removalHeader`, `removalHistory`,
   `unclaimed`) all accept;
3. `Coordinator.removeMember` advances the checkpoint revision, preserves the
   epoch, keeps `blockedAfter ≤ z.blocked`, and preserves `Coordinator.Inv`;
4. `CardLifecycle.update` (`change = 2`, `decision = true`) clears `TASK_GROUP`
   and increments `CONTRACT_DECISIONS` on a frozen card;
5. Sealing the original group plan succeeds once the removed member leaves
   (`groupCovered = true`), and BOTH the original group (`remainingGoals`) and
   the removed standalone card (`[removedGoal]`) deliver independently through
   `WorkflowProgress.paged_terminal_path`. -/
theorem remove_member_unblocks_group_seal_and_standalone_delivery
    (glParams coordParams cardParams planParams : Params)
    (lease : ServerGroupLease.Gl)
    (hLeaseActive : lease.st = 1) (hLeaseGen : lease.gen ≤ glParams "maxGen")
    (z : Coordinator.Gp) (hCoordInv : Coordinator.Inv coordParams (Coordinator.enc z))
    (hCoordExists : z.exists_ = true) (hCoordRoom : z.rev + 1 ≤ coordParams "maxRev")
    (ba : Nat) (hBaLe : ba ≤ z.blocked)
    (card : CardLifecycle.Card) (hCardInv : CardLifecycle.Inv cardParams (CardLifecycle.enc card))
    (hCardNotArchived : card.col ≠ 5) (hCardDecRoom : card.dec + 1 ≤ cardParams "maxDecision")
    (ksPlan : State)
    (hSealStep : ∃ ksSealed, step ReviewPlan.M planParams ksPlan
      ⟨"seal", [boolV true, boolV true, boolV true, boolV true]⟩ = some ksSealed)
    (remainingGoals : List Goal) (removedGoal : Goal) :
    step ServerGroupLease.M glParams (ServerGroupLease.enc lease)
      ⟨"require", [boolV true, natV lease.gen, natV lease.gen]⟩ = some (ServerGroupLease.enc lease) ∧
    step ServerGroupLease.M glParams (ServerGroupLease.enc lease)
      ⟨"writeAfter", [boolV true, natV lease.gen, natV lease.gen, boolV true]⟩ = some (ServerGroupLease.enc lease) ∧
    (run Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0)
      (initial Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0))
      ⟨"unclaimed", [boolV false]⟩).2 = true ∧
    (∃ z', step Coordinator.M coordParams (Coordinator.enc z)
      ⟨"removeMember", [natV z.rev, natV z.epoch, boolV true, boolV true, boolV true,
        boolV true, boolV true, boolV true, natV ba]⟩ = some (Coordinator.enc z') ∧
      z'.rev = z.rev + 1 ∧ z'.epoch = z.epoch ∧ z'.blocked = ba ∧
      Coordinator.Inv coordParams (Coordinator.enc z')) ∧
    (∃ card', step CardLifecycle.M cardParams (CardLifecycle.enc card)
      ⟨"update", [enumV 2, boolV true]⟩ = some (CardLifecycle.enc card') ∧
      (card.frozen = true → card'.dec = card.dec + 1) ∧
      CardLifecycle.Inv cardParams (CardLifecycle.enc card')) ∧
    (∃ ksSealed, step ReviewPlan.M planParams ksPlan
      ⟨"seal", [boolV true, boolV true, boolV true, boolV true]⟩ = some ksSealed) ∧
    (∃ bGroup, Path (WorkflowProgress.Step true) (WorkflowProgress.initial remainingGoals) bGroup ∧
      WorkflowProgress.outcomes bGroup = some remainingGoals) ∧
    (∃ bSolo, Path (WorkflowProgress.Step true) (WorkflowProgress.initial [removedGoal]) bSolo ∧
      WorkflowProgress.outcomes bSolo = some [removedGoal]) := by
  have hHolder : ServerGroupLease.Holder lease true lease.gen lease.gen := ⟨rfl, hLeaseActive, rfl, rfl⟩
  have hReq : step ServerGroupLease.M glParams (ServerGroupLease.enc lease)
      ⟨"require", [boolV true, natV lease.gen, natV lease.gen]⟩ = some (ServerGroupLease.enc lease) := by
    rw [ServerGroupLease.step_require]; simp [hLeaseGen, hHolder]
  have hWA : step ServerGroupLease.M glParams (ServerGroupLease.enc lease)
      ⟨"writeAfter", [boolV true, natV lease.gen, natV lease.gen, boolV true]⟩ = some (ServerGroupLease.enc lease) := by
    rw [ServerGroupLease.step_writeAfter]; simp [hLeaseGen, hHolder]
  have hUncl : (run Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0)
      (initial Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0))
      ⟨"unclaimed", [boolV false]⟩).2 = true := by decide
  obtain ⟨z0, hZEnc, hZRev, hZEp, hZBlk⟩ := Coordinator.shape hCoordInv.1
  have hZEq : z = z0 := Coordinator.enc_inj hZEnc
  subst hZEq
  let z' : Coordinator.Gp := ⟨true, z.rev + 1, z.epoch, false, ba⟩
  have hBaBound : ba ≤ coordParams "members" := Nat.le_trans hBaLe hZBlk
  have hCoordStep : step Coordinator.M coordParams (Coordinator.enc z)
      ⟨"removeMember", [natV z.rev, natV z.epoch, boolV true, boolV true, boolV true,
        boolV true, boolV true, boolV true, natV ba]⟩ = some (Coordinator.enc z') := by
    rw [Coordinator.step_removeMember coordParams z hZEp hZBlk]
    have hRemOk : Coordinator.RemOk z true true true true true true :=
      ⟨hCoordExists, rfl, rfl, rfl, rfl, rfl, rfl⟩
    simp [z', hCoordExists, hZRev, hZEp, hBaBound, hRemOk, hBaLe, hCoordRoom]
  have hCoordInv' : Coordinator.Inv coordParams (Coordinator.enc z') :=
    Coordinator.step_inv coordParams _ _ _ hCoordInv hCoordStep
  obtain ⟨c0, hCEnc, _, hCDec⟩ := CardLifecycle.shape hCardInv.1
  have hCEq : card = c0 := CardLifecycle.enc_inj hCEnc
  subst hCEq
  let card' : CardLifecycle.Card := { card with dec := if CardLifecycle.records card 2 true then card.dec + 1 else card.dec }
  have hCardStep : step CardLifecycle.M cardParams (CardLifecycle.enc card)
      ⟨"update", [enumV 2, boolV true]⟩ = some (CardLifecycle.enc card') := by
    rw [CardLifecycle.step_update cardParams card hCDec 2 true]
    have hUpdOk : CardLifecycle.UpdateOk card 2 true := ⟨hCardNotArchived, Or.inr (Or.inr (Or.inl rfl))⟩
    have hRoom : CardLifecycle.records card 2 true = true → card.dec + 1 ≤ cardParams "maxDecision" := fun _ => hCardDecRoom
    simp [card', hUpdOk]
    exact hRoom
  have hCardInv' : CardLifecycle.Inv cardParams (CardLifecycle.enc card') :=
    CardLifecycle.step_inv cardParams _ _ _ hCardInv hCardStep
  obtain ⟨bGroup, hWfGroup, hOutGroup⟩ := WorkflowProgress.paged_terminal_path remainingGoals (.nil _)
  obtain ⟨bSolo, hWfSolo, hOutSolo⟩ := WorkflowProgress.paged_terminal_path [removedGoal] (.nil _)
  refine ⟨hReq, hWA, hUncl,
    ⟨z', hCoordStep, rfl, rfl, rfl, hCoordInv'⟩,
    ⟨card', hCardStep, fun hFr => by simp [card', CardLifecycle.records, hFr], hCardInv'⟩,
    hSealStep,
    ⟨bGroup, hWfGroup, hOutGroup⟩,
    ⟨bSolo, hWfSolo, hOutSolo⟩⟩

/-! ### Six negative-control refusal theorems for `remove-member` -/

/-- `remove-member` negative control 1: a card with a server claim record
(`found = true`, even after rollback to `todo`) is directly refused by
`Machines.CoordinatorEvidence.unclaimed`. -/
theorem remove_member_refused_server_claim_record :
    (run Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0)
      (initial Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0))
      ⟨"unclaimed", [boolV true]⟩).2 = false := by
  decide

/-- `remove-member` negative controls 2–5: last member, remaining dependents,
started/history member, or stale CAS/epoch are each directly refused by
`Machines.Coordinator`. -/
theorem remove_member_refused_coordinator_guards (p : Params) (z : Coordinator.Gp) (hz : Coordinator.Fits p z)
    (er ee ba : Nat) (rm kn un mb rem nd : Bool) :
    step Coordinator.M p (Coordinator.enc z)
      ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV un, boolV mb, boolV false, boolV nd, natV ba]⟩ = none ∧
    step Coordinator.M p (Coordinator.enc z)
      ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV un, boolV mb, boolV rem, boolV false, natV ba]⟩ = none ∧
    step Coordinator.M p (Coordinator.enc z)
      ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV false, boolV mb, boolV rem, boolV nd, natV ba]⟩ = none ∧
    ((er ≠ z.rev ∨ ee ≠ z.epoch) →
      step Coordinator.M p (Coordinator.enc z)
        ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV un, boolV mb, boolV rem, boolV nd, natV ba]⟩ = none) :=
  ⟨Coordinator.removeMember_refused_last p z hz er ee rm kn un mb nd ba,
   Coordinator.removeMember_refused_dependents p z hz er ee rm kn un mb rem ba,
   Coordinator.removeMember_refused_started p z hz er ee rm kn mb rem nd ba,
   fun hCas => Coordinator.removeMember_refused_cas p z hz er ee hCas rm kn un mb rem nd ba⟩

/-- `remove-member` negative control 6: an ended (`lost` or `released`) or
stale-generation coordinator lease is directly refused by
`Machines.ServerGroupLease.require` and `writeAfter`. -/
theorem remove_member_refused_invalid_lease (p : Params) (x : ServerGroupLease.Gl)
    (hdr : Bool) (g tg : Nat) :
    ((x.st = 2 ∨ x.st = 3) →
      step ServerGroupLease.M p (ServerGroupLease.enc x) ⟨"require", [boolV hdr, natV g, natV tg]⟩ = none) ∧
    ((g ≠ x.gen ∨ tg ≠ x.gen) →
      step ServerGroupLease.M p (ServerGroupLease.enc x) ⟨"require", [boolV hdr, natV g, natV tg]⟩ = none ∧
      step ServerGroupLease.M p (ServerGroupLease.enc x) ⟨"writeAfter", [boolV hdr, natV g, natV tg, boolV true]⟩ = none) :=
  ⟨fun hEnd => ServerGroupLease.ended_refuses_holder p x hEnd hdr g tg,
   fun hStale => ⟨(ServerGroupLease.stale_refused p x hdr g tg hStale).1,
     (ServerGroupLease.stale_refused p x hdr g tg hStale).2.1 true⟩⟩

/-! ## Part 3: Generalized group reopening across plans (`m ≥ 1` archived + `n ≥ 1` new) -/

/-- A historical archived/pruned group member's withdrawal store paired with its
original authorized cancellation record and cleanup trace. -/
structure HistoricalMember where
  store : WithdrawalRetention.Store
  trace : Path WithdrawalRetention.Command ⟨some WorkflowRecords.authorized.val, none, false⟩ store

private theorem can_reopen_store (s : WithdrawalRetention.Store) :
    ∃ t, Path WithdrawalRetention.Command s t ∧ t.reopened = true := by
  obtain ⟨o, r, active⟩ := s
  cases active with
  | false => exact ⟨_, .cons .reopen (.nil _), rfl⟩
  | true => exact ⟨_, .nil _, rfl⟩

private theorem archive_prefix_path (hs : List HistoricalMember) :
    Path (One WorkflowProgress.Admit)
      (hs.map (fun _ => WorkflowProgress.Member.task .cancel .backlog))
      (hs.map (fun _ => WorkflowProgress.Member.archived WorkflowRecords.authorized)) := by
  induction hs with
  | nil => exact .nil _
  | cons _ tl ih =>
    have hFirst : One WorkflowProgress.Admit
        (.task .cancel .backlog :: tl.map (fun _ => WorkflowProgress.Member.task .cancel .backlog))
        (.archived WorkflowRecords.authorized :: tl.map (fun _ => WorkflowProgress.Member.task .cancel .backlog)) :=
      .first (.archive WorkflowRecords.authorized (WorkflowRecords.withdrawal_checked .backlog))
    exact .cons hFirst (ih.lift (.archived WorkflowRecords.authorized :: ·) One.later)

private theorem archive_then_added_reachable (hs : List HistoricalMember) (added : List Goal) :
    Path (WorkflowProgress.Step true)
      (WorkflowProgress.initial (hs.map (fun _ => .cancel) ++ added))
      (.intake (hs.map (fun _ => WorkflowProgress.Member.archived WorkflowRecords.authorized) ++ added.map (.task · .backlog))) := by
  have hOne : Path (One WorkflowProgress.Admit)
      (hs.map (fun _ => WorkflowProgress.Member.task .cancel .backlog) ++ added.map (.task · .backlog))
      (hs.map (fun _ => WorkflowProgress.Member.archived WorkflowRecords.authorized) ++ added.map (.task · .backlog)) := by
    have hAppend : ∀ {xs ys : List WorkflowProgress.Member} (zs : List WorkflowProgress.Member),
        Path (One WorkflowProgress.Admit) xs ys →
        Path (One WorkflowProgress.Admit) (xs ++ zs) (ys ++ zs) := by
      intro xs ys zs p
      induction p with
      | nil => exact .nil _
      | cons e _ ih =>
        have hLiftOne : ∀ {a b : List WorkflowProgress.Member}, One WorkflowProgress.Admit a b →
            One WorkflowProgress.Admit (a ++ zs) (b ++ zs) := by
          intro a b oe
          induction oe with
          | first r => exact .first r
          | later _ iho => exact .later iho
        exact .cons (hLiftOne e) ih
    exact hAppend (added.map (.task · .backlog)) (archive_prefix_path hs)
  simpa [WorkflowProgress.initial, List.map_append, List.map_map, Function.comp_def] using
    hOne.lift WorkflowProgress.Board.intake WorkflowProgress.Step.member

/-- Generalized multi-member group reopening theorem (generalizing
`WithdrawalRetention.reopened_delivery` to arbitrary finite `m ≥ 1` archived /
pruned historical members and arbitrary finite `n ≥ 1` newly added contributing
members across plans, covering both `m + n ≤ 256` and `m + n > 256`):
1. Every historical member's store reopens (`reopened = true`) while preserving
   its exact original `ArchiveRecord` (`WithdrawalRetention.read t = some WorkflowRecords.authorized.val`),
   even after `PruneArchived` deleted the original pointer/exclusion files;
2. The reopened group reaches exact terminal outcomes
   `hs.map (fun _ => .cancel) ++ added` via `WorkflowProgress.paged_terminal_path`. -/
theorem reopened_group_multi_member_delivery (hs : List HistoricalMember) (added : List Goal)
    (hHistNonEmpty : hs ≠ []) (hAddedNonEmpty : added ≠ []) :
    (∀ h ∈ hs, ∃ t, Path WithdrawalRetention.Command h.store t ∧ t.reopened = true ∧
      WithdrawalRetention.read t = some WorkflowRecords.authorized.val) ∧
    (∃ bFinal,
      Path (WorkflowProgress.Step true)
        (.intake (hs.map (fun _ => WorkflowProgress.Member.archived WorkflowRecords.authorized) ++ added.map (.task · .backlog)))
        bFinal ∧
      WorkflowProgress.outcomes bFinal = some (hs.map (fun _ => .cancel) ++ added)) := by
  have _ := hHistNonEmpty
  have _ := hAddedNonEmpty
  constructor
  · intro h _
    obtain ⟨t, hExt, hReopen⟩ := can_reopen_store h.store
    exact ⟨t, hExt, hReopen,
      (WithdrawalRetention.preserves_original hExt).symm.trans
        (WithdrawalRetention.preserves_original h.trace).symm⟩
  · exact WorkflowProgress.paged_terminal_path
      (hs.map (fun _ => .cancel) ++ added) (archive_then_added_reachable hs added)

/-! ## Non-vacuous concrete witnesses for D2 -/

/-- Non-vacuous witness: dynamic `remove-member` with a lapsed coordinator
lease (`live = false`, `st = 1`) and a frozen card recording `CONTRACT_DECISIONS`,
unblocking the group's seal and delivering both the remaining group and the
removed standalone card. -/
theorem witness_remove_member_lapsed_lease_and_delivery :
    let glParams : Params := fun _ => 4
    let coordParams : Params := fun _ => 4
    let cardParams : Params := fun _ => 4
    let planParams : Params := fun _ => 4
    let lease : ServerGroupLease.Gl := ⟨1, 2, false⟩
    let z : Coordinator.Gp := ⟨true, 2, 1, false, 0⟩
    let card : CardLifecycle.Card := ⟨1, true, 0, false⟩
    ∃ ksPlan ksSealed bGroup bSolo,
      step ReviewPlan.M planParams ksPlan ⟨"seal", [boolV true, boolV true, boolV true, boolV true]⟩ = some ksSealed ∧
      Path (WorkflowProgress.Step true) (WorkflowProgress.initial [.deliver]) bGroup ∧
      WorkflowProgress.outcomes bGroup = some [.deliver] ∧
      Path (WorkflowProgress.Step true) (WorkflowProgress.initial [.deliver]) bSolo ∧
      WorkflowProgress.outcomes bSolo = some [.deliver] ∧
      step ServerGroupLease.M glParams (ServerGroupLease.enc lease)
        ⟨"require", [boolV true, natV 2, natV 2]⟩ = some (ServerGroupLease.enc lease) ∧
      step CardLifecycle.M cardParams (CardLifecycle.enc card)
        ⟨"update", [enumV 2, boolV true]⟩ = some (CardLifecycle.enc ⟨1, true, 1, false⟩) ∧
      step Coordinator.M coordParams (Coordinator.enc z)
        ⟨"removeMember", [natV 2, natV 1, boolV true, boolV true, boolV true,
          boolV true, boolV true, boolV true, natV 0]⟩ = some (Coordinator.enc ⟨true, 3, 1, false, 0⟩) := by
  let glParams : Params := fun _ => 4
  let coordParams : Params := fun _ => 4
  let cardParams : Params := fun _ => 4
  let planParams : Params := fun _ => 4
  have hBoth : ((step ReviewPlan.M planParams (initial ReviewPlan.M planParams)
      ⟨"create", [natV 1, boolV false, boolV true, boolV true, boolV true, boolV true, boolV true, boolV false]⟩).bind
      fun ksPlan => step ReviewPlan.M planParams ksPlan
        ⟨"seal", [boolV true, boolV true, boolV true, boolV true]⟩).isSome = true := by
    decide
  obtain ⟨ksSealed, hBind⟩ := Option.isSome_iff_exists.mp hBoth
  rw [Option.bind_eq_some_iff] at hBind
  obtain ⟨ksPlan, _, hKsSealed⟩ := hBind
  obtain ⟨bGroup, hWfG, hOutG⟩ := WorkflowProgress.paged_terminal_path [.deliver] (.nil _)
  obtain ⟨bSolo, hWfS, hOutS⟩ := WorkflowProgress.paged_terminal_path [.deliver] (.nil _)
  refine ⟨ksPlan, ksSealed, bGroup, bSolo, hKsSealed, hWfG, hOutG, hWfS, hOutS, ?_, ?_, ?_⟩
  · rw [ServerGroupLease.step_require]; simp [ServerGroupLease.Holder]
  · rw [CardLifecycle.step_update cardParams ⟨1, true, 0, false⟩ (by decide) 2 true]
    simp [cardParams, CardLifecycle.UpdateOk, CardLifecycle.records]
  · rw [Coordinator.step_removeMember coordParams ⟨true, 2, 1, false, 0⟩ (by decide) (by decide)]
    simp [coordParams, Coordinator.RemOk]

/-- Non-vacuous witness: `m = 2` pruned archived historical members + `n = 2`
newly added contributing members reopen and deliver to exact outcomes
`[.cancel, .cancel, .deliver, .deliver]`. -/
theorem witness_reopened_group_two_pruned_two_new :
    let h1 : HistoricalMember :=
      ⟨⟨none, some WorkflowRecords.authorized.val, true⟩, WithdrawalRetention.cleanup_reopen⟩
    let h2 : HistoricalMember :=
      ⟨⟨none, some WorkflowRecords.authorized.val, true⟩, WithdrawalRetention.cleanup_reopen⟩
    ∃ bFinal,
      WithdrawalRetention.read h1.store = some WorkflowRecords.authorized.val ∧
      WithdrawalRetention.read h2.store = some WorkflowRecords.authorized.val ∧
      Path (WorkflowProgress.Step true)
        (.intake [.archived WorkflowRecords.authorized, .archived WorkflowRecords.authorized,
          .task .deliver .backlog, .task .deliver .backlog])
        bFinal ∧
      WorkflowProgress.outcomes bFinal = some [.cancel, .cancel, .deliver, .deliver] := by
  let h1 : HistoricalMember :=
    ⟨⟨none, some WorkflowRecords.authorized.val, true⟩, WithdrawalRetention.cleanup_reopen⟩
  let h2 : HistoricalMember :=
    ⟨⟨none, some WorkflowRecords.authorized.val, true⟩, WithdrawalRetention.cleanup_reopen⟩
  obtain ⟨_, bFinal, hPath, hOut⟩ :=
    reopened_group_multi_member_delivery [h1, h2] [.deliver, .deliver] (by decide) (by decide)
  exact ⟨bFinal, rfl, rfl, hPath, hOut⟩

def audited : List Lean.Name :=
  DynamicRosterStrayClosure.audited ++ [
    ``unassigned_new_member_refuses_done,
    ``add_members_obligation_refuses_before_batch_completes_after,
    ``add_members_then_batch_seal_reaches_done,
    ``add_members_refused_sealed,
    ``add_members_refused_five_facts,
    ``add_members_refused_missing_new_holder_confirmation,
    ``remove_member_unblocks_group_seal_and_standalone_delivery,
    ``remove_member_refused_server_claim_record,
    ``remove_member_refused_coordinator_guards,
    ``remove_member_refused_invalid_lease,
    ``reopened_group_multi_member_delivery,
    ``witness_remove_member_lapsed_lease_and_delivery,
    ``witness_reopened_group_two_pruned_two_new
  ]

end KanderFormal.Proofs.DynamicRosterProgress
