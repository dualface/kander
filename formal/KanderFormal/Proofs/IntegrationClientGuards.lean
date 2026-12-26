import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.IntegrationClientGuards

namespace KanderFormal.Proofs.IntegrationClientGuards

open KanderFormal KanderFormal.Machines.IntegrationClientGuards KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := integrationClientGuardsMachine

theorem wellTyped : M.wellTyped = true := by decide

def cert : SafetyCert M where
  Inv := M.StateConforms
  init := initial_conforms wellTyped
  step := fun _ _ _ _ h hs => step_preserves_conforms h hs

theorem reachable_inv {pm : Params} {s : State} (h : Reachable M pm s) :
    M.StateConforms pm s := cert.reachable h

structure Ig where
  retire : Nat
  mergeResult : Nat
  observeResult : Nat
  pushAction : Nat
  postPush : Nat
  journal : Nat
  lease : Nat
  deriving DecidableEq, Repr

def enc (x : Ig) : State :=
  [("retire", enumV x.retire), ("mergeResult", enumV x.mergeResult),
    ("observeResult", enumV x.observeResult), ("pushAction", enumV x.pushAction),
    ("postPush", enumV x.postPush), ("journal", enumV x.journal), ("lease", enumV x.lease)]

private def initIg : Ig := ⟨0, 0, 0, 0, 0, 0, 0⟩

theorem preGitRetire_spec (pm : Params) (x : Ig) (known credOk scopeOk isRes moved : Bool) :
    step M pm (enc x)
      ⟨"preGitRetire", [boolV known, boolV credOk, boolV scopeOk, boolV isRes, boolV moved]⟩ =
      some (enc { x with retire :=
        if known && !credOk then 3
        else if !scopeOk then 4
        else if isRes && moved then 1
        else 0 }) := by
  kander_step_simp [enc]
  cases known <;> cases credOk <;> cases scopeOk <;> cases isRes <;> cases moved <;> simp

theorem preGitRetire_lazy_identity (pm : Params) (x : Ig) (scopeOk isRes moved : Bool) :
    step M pm (enc x) ⟨"preGitRetire", [boolV true, boolV false, boolV scopeOk, boolV isRes, boolV moved]⟩ =
      some (enc { x with retire := 3 }) := by
  rw [preGitRetire_spec]; rfl

theorem preGitRetire_lazy_scope (pm : Params) (x : Ig) (known credOk isRes moved : Bool)
    (h : ¬(known = true ∧ credOk = false)) :
    step M pm (enc x) ⟨"preGitRetire", [boolV known, boolV credOk, boolV false, boolV isRes, boolV moved]⟩ =
      some (enc { x with retire := 4 }) := by
  rw [preGitRetire_spec]
  cases known <;> cases credOk <;> first | (exfalso; exact h ⟨rfl, rfl⟩) | rfl

theorem preGitRetire_reserved_moved (pm : Params) (x : Ig) (known credOk : Bool)
    (h : ¬(known = true ∧ credOk = false)) :
    step M pm (enc x) ⟨"preGitRetire", [boolV known, boolV credOk, boolV true, boolV true, boolV true]⟩ =
      some (enc { x with retire := 1 }) := by
  rw [preGitRetire_spec]
  cases known <;> cases credOk <;> first | (exfalso; exact h ⟨rfl, rfl⟩) | rfl

theorem pushingMovedRetire_spec (pm : Params) (x : Ig) (isPushing moved contained : Bool) :
    step M pm (enc x) ⟨"pushingMovedRetire", [boolV isPushing, boolV moved, boolV contained]⟩ =
      some (enc { x with retire := if isPushing && moved && !contained then 1 else 0 }) := by
  kander_step_simp [enc]
  cases isPushing <;> cases moved <;> cases contained <;> simp

theorem autoMergeRetire_spec (pm : Params) (x : Ig) (autoMerge kept : Bool) :
    step M pm (enc x) ⟨"autoMergeRetire", [boolV autoMerge, boolV kept]⟩ =
      some (enc { x with retire := if autoMerge && !kept then 5 else 0 }) := by
  kander_step_simp [enc]
  cases autoMerge <;> cases kept <;> simp

theorem keepMergeOnRetire_iff (pm : Params) (x : Ig) (r : Nat) (hr : r < 6) :
    (step M pm (enc x) ⟨"keepMergeOnRetire", [enumV r]⟩).isSome = true ↔
      (r = 2 ∨ r = 3 ∨ r = 4) := by
  kander_step_simp [enc, hr]

theorem carryAutoMerge_iff (pm : Params) (x : Ig) (hasAtt ret fail : Bool) (r : Nat) (hr : r < 6)
    (viaAM : Bool) :
    (step M pm (enc x) ⟨"carryAutoMerge", [boolV hasAtt, boolV ret, boolV fail, enumV r, boolV viaAM]⟩).isSome = true ↔
      (hasAtt = true ∧ viaAM = true ∧
        ((ret = true ∧ (r = 2 ∨ r = 3 ∨ r = 4)) ∨ (fail = true ∧ ret = false))) := by
  kander_step_simp [enc, hr]

theorem adoptInputs_iff (pm : Params) (x : Ig) (hc st sc sv : Bool) :
    (step M pm (enc x) ⟨"adoptInputs", [boolV hc, boolV st, boolV sc, boolV sv]⟩).isSome = true ↔
      (hc = true ∧ st = true ∧ sc = true ∧ sv = true) := by
  kander_step_simp [enc]

theorem adoptRefMatch_iff (pm : Params) (x : Ig) (cz sm : Bool) :
    (step M pm (enc x) ⟨"adoptRefMatch", [boolV cz, boolV sm]⟩).isSome = true ↔
      (cz = true ∧ sm = true) := by
  kander_step_simp [enc]

theorem mergeTreeClassify_spec (pm : Params) (x : Ig) (ov : Bool) (ex : Nat) (hex : ex < 4)
    (vt hc : Bool) :
    step M pm (enc x) ⟨"mergeTreeClassify", [boolV ov, enumV ex, boolV vt, boolV hc]⟩ =
      some (enc { x with mergeResult :=
        if ov then 3
        else if ex = 0 ∧ vt then 0
        else if ex = 1 ∧ vt ∧ hc then 1
        else if ex = 2 then 2
        else 3 }) := by
  kander_step_simp [enc, hex]
  cases ov <;> split_fin hex <;> cases vt <;> cases hc <;> simp

theorem confirmObserve_spec (pm : Params) (x : Ig) (c em ts lt : Bool) :
    step M pm (enc x) ⟨"confirmObserve", [boolV c, boolV em, boolV ts, boolV lt]⟩ =
      some (enc { x with observeResult :=
        if !c || !em then 2
        else if ts then 0
        else if lt then 2
        else 1 }) := by
  kander_step_simp [enc]
  cases c <;> cases em <;> cases ts <;> cases lt <;> simp

theorem confirmObserve_lazy_not_contained (pm : Params) (x : Ig) (em ts lt : Bool) :
    step M pm (enc x) ⟨"confirmObserve", [boolV false, boolV em, boolV ts, boolV lt]⟩ =
      some (enc { x with observeResult := 2 }) := by
  rw [confirmObserve_spec]; rfl

theorem replayRangeOk_iff (pm : Params) (x : Ig) (nm rn rw cw : Bool) :
    (step M pm (enc x) ⟨"replayRangeOk", [boolV nm, boolV rn, boolV rw, boolV cw]⟩).isSome = true ↔
      (nm = true ∧ rn = true ∧ rw = true ∧ cw = true) := by
  kander_step_simp [enc]

theorem verifyReplayOk_iff (pm : Params) (x : Ig) (ro rl rw pe : Bool) :
    (step M pm (enc x) ⟨"verifyReplayOk", [boolV ro, boolV rl, boolV rw, boolV pe]⟩).isSome = true ↔
      (ro = true ∧ rl = true ∧ rw = true ∧ pe = true) := by
  kander_step_simp [enc]

theorem prePushCheck_spec (pm : Params) (x : Ig) (c he : Bool) :
    step M pm (enc x) ⟨"prePushCheck", [boolV c, boolV he]⟩ =
      some (enc { x with pushAction := if c then 0 else if he then 1 else 2 }) := by
  kander_step_simp [enc]
  cases c <;> cases he <;> simp

theorem postPushCheck_spec (pm : Params) (x : Ig) (vo c he : Bool) :
    step M pm (enc x) ⟨"postPushCheck", [boolV vo, boolV c, boolV he]⟩ =
      some (enc { x with postPush :=
        if vo && !c && !he then 1 else if vo && c then 0 else 2 }) := by
  kander_step_simp [enc]
  cases vo <;> cases c <;> cases he <;> simp

theorem intentRefusalMoved_iff (pm : Params) (x : Ig) (kf tm : Bool) :
    (step M pm (enc x) ⟨"intentRefusalMoved", [boolV kf, boolV tm]⟩).isSome = true ↔
      (kf = true ∧ tm = true) := by
  kander_step_simp [enc]

theorem resumeJournalGuard_spec (pm : Params) (x : Ig) (fr dec s1 so hr : Bool) :
    step M pm (enc x) ⟨"resumeJournalGuard", [boolV fr, boolV dec, boolV s1, boolV so, boolV hr]⟩ =
      some (enc { x with journal :=
        if fr then 0 else if !(dec && s1 && so) then 3 else if hr then 1 else 2 }) := by
  kander_step_simp [enc]
  cases fr <;> cases dec <;> cases s1 <;> cases so <;> cases hr <;> simp

theorem serverLeaseRoute_spec (pm : Params) (x : Ig) (isInt stRel stLost stStands hasRel relFail : Bool) :
    step M pm (enc x)
      ⟨"serverLeaseRoute", [boolV isInt, boolV stRel, boolV stLost, boolV stStands, boolV hasRel, boolV relFail]⟩ =
      some (enc { x with lease :=
        if isInt then 0
        else if stRel then (if hasRel && !relFail then 1 else 4)
        else if stLost then 2
        else if stStands then 3
        else 4 }) := by
  kander_step_simp [enc]
  cases isInt <;> cases stRel <;> cases stLost <;> cases stStands <;> cases hasRel <;> cases relFail <;> simp

theorem pendingReleaseRetire_spec (pm : Params) (x : Ig) (rel : Bool) :
    step M pm (enc x) ⟨"pendingReleaseRetire", [boolV rel]⟩ =
      some (enc { x with retire := if rel then 2 else 0 }) := by
  kander_step_simp [enc]
  cases rel <;> simp

theorem serverLeaseRoute_released_without_call_refused (pm : Params) (x : Ig)
    (stLost stStands hasRel relFail : Bool) (h : hasRel = false ∨ relFail = true) :
    step M pm (enc x)
      ⟨"serverLeaseRoute", [boolV false, boolV true, boolV stLost, boolV stStands, boolV hasRel, boolV relFail]⟩ =
      some (enc { x with lease := 4 }) := by
  rw [serverLeaseRoute_spec]
  rcases h with rfl | rfl <;> simp

theorem witness_guards_reachable :
    Reachable M (fun _ => 0) (enc { initIg with lease := 4 }) ∧
    Reachable M (fun _ => 0) (enc { initIg with mergeResult := 1 }) := by
  have h0 : Reachable M (fun _ => 0) (enc initIg) := .init
  exact ⟨.step _ h0 (serverLeaseRoute_released_without_call_refused (fun _ => 0) initIg false false false false (.inl rfl)),
    .step _ h0 (mergeTreeClassify_spec (fun _ => 0) initIg false 1 (by decide) true true)⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_inv,
  ``preGitRetire_spec,
  ``preGitRetire_lazy_identity,
  ``preGitRetire_lazy_scope,
  ``preGitRetire_reserved_moved,
  ``pushingMovedRetire_spec,
  ``autoMergeRetire_spec,
  ``keepMergeOnRetire_iff,
  ``carryAutoMerge_iff,
  ``adoptInputs_iff,
  ``adoptRefMatch_iff,
  ``mergeTreeClassify_spec,
  ``confirmObserve_spec,
  ``confirmObserve_lazy_not_contained,
  ``replayRangeOk_iff,
  ``verifyReplayOk_iff,
  ``prePushCheck_spec,
  ``postPushCheck_spec,
  ``intentRefusalMoved_iff,
  ``resumeJournalGuard_spec,
  ``serverLeaseRoute_spec,
  ``pendingReleaseRetire_spec,
  ``serverLeaseRoute_released_without_call_refused,
  ``witness_guards_reachable
]

end KanderFormal.Proofs.IntegrationClientGuards
