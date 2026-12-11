import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.IntegrationClientGuards

/-!
Safety proofs, lazy short-circuit equivalences, negative controls, and
reachability witnesses for the stateless exhaustive decision table
`IntegrationClientGuards`.
-/
namespace KanderFormal.Proofs.IntegrationClientGuards

open KanderFormal KanderFormal.Machines.IntegrationClientGuards KanderFormal.Proofs.Scalar

abbrev M := integrationClientGuardsMachine

theorem wellTyped : M.wellTyped = true := by decide

def cert : SafetyCert M where
  Inv := M.StateConforms
  init := initial_conforms wellTyped
  step := fun _ _ _ _ h hs => step_preserves_conforms h hs

theorem reachable_inv {pm : Params} {s : State} (h : Reachable M pm s) :
    M.StateConforms pm s := cert.reachable h

/-- Explicit state components of `IntegrationClientGuards`. -/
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

theorem find_preGitRetire : M.findEvent "preGitRetire" = some preGitRetireEvent := rfl
theorem find_pushingMovedRetire : M.findEvent "pushingMovedRetire" = some pushingMovedRetireEvent := rfl
theorem find_autoMergeRetire : M.findEvent "autoMergeRetire" = some autoMergeRetireEvent := rfl
theorem find_carryAutoMerge : M.findEvent "carryAutoMerge" = some carryAutoMergeEvent := rfl
theorem find_keepMergeOnRetire : M.findEvent "keepMergeOnRetire" = some keepMergeOnRetireEvent := rfl
theorem find_adoptInputs : M.findEvent "adoptInputs" = some adoptInputsEvent := rfl
theorem find_adoptRefMatch : M.findEvent "adoptRefMatch" = some adoptRefMatchEvent := rfl
theorem find_mergeTreeClassify : M.findEvent "mergeTreeClassify" = some mergeTreeClassifyEvent := rfl
theorem find_confirmObserve : M.findEvent "confirmObserve" = some confirmObserveEvent := rfl
theorem find_replayRangeOk : M.findEvent "replayRangeOk" = some replayRangeOkEvent := rfl
theorem find_verifyReplayOk : M.findEvent "verifyReplayOk" = some verifyReplayOkEvent := rfl
theorem find_prePushCheck : M.findEvent "prePushCheck" = some prePushCheckEvent := rfl
theorem find_postPushCheck : M.findEvent "postPushCheck" = some postPushCheckEvent := rfl
theorem find_intentRefusalMoved : M.findEvent "intentRefusalMoved" = some intentRefusalMovedEvent := rfl
theorem find_resumeJournalGuard : M.findEvent "resumeJournalGuard" = some resumeJournalGuardEvent := rfl
theorem find_serverLeaseRoute : M.findEvent "serverLeaseRoute" = some serverLeaseRouteEvent := rfl
theorem find_pendingReleaseRetire : M.findEvent "pendingReleaseRetire" = some pendingReleaseRetireEvent := rfl

theorem sz_ret : M.enumSize "retireReason" = some 6 := rfl
theorem sz_exit : M.enumSize "exitKind" = some 4 := rfl
theorem sz_merge : M.enumSize "mergeOutcome" = some 4 := rfl
theorem sz_obs : M.enumSize "observeOutcome" = some 3 := rfl
theorem sz_pp : M.enumSize "pushPlan" = some 3 := rfl
theorem sz_pr : M.enumSize "pushResult" = some 3 := rfl
theorem sz_jr : M.enumSize "journalRoute" = some 4 := rfl
theorem sz_lr : M.enumSize "leaseRoute" = some 5 := rfl

theorem ct_ret : M.ctorsOf "retireReason" =
    some ["none", "targetMoved", "claimEnded", "identityChanged", "scopeInvalid", "autoMergeLost"] := rfl
theorem ct_exit : M.ctorsOf "exitKind" = some ["zero", "one", "usage", "other"] := rfl
theorem ct_merge : M.ctorsOf "mergeOutcome" = some ["clean", "conflict", "gitTooOld", "unverified"] := rfl
theorem ct_obs : M.ctorsOf "observeOutcome" = some ["confirmed", "retry", "recoveryRequired"] := rfl
theorem ct_pp : M.ctorsOf "pushPlan" = some ["confirmDirectly", "proceedPush", "rotateMoved"] := rfl
theorem ct_pr : M.ctorsOf "pushResult" = some ["confirmedOnRemote", "rotateMoved", "recoveryRequired"] := rfl
theorem ct_jr : M.ctorsOf "journalRoute" =
    some ["startFresh", "returnResult", "resumePending", "rejectChanged"] := rfl
theorem ct_lr : M.ctorsOf "leaseRoute" =
    some ["finishIntegrated", "replayReleaseThenRetire", "retireClaimEnded", "continueActive", "recoveryRequired"] := rfl

theorem ty_ret : M.fieldTy "retire" = some (.scalar (.enum "retireReason")) := rfl
theorem ty_mr : M.fieldTy "mergeResult" = some (.scalar (.enum "mergeOutcome")) := rfl
theorem ty_or : M.fieldTy "observeResult" = some (.scalar (.enum "observeOutcome")) := rfl
theorem ty_pa : M.fieldTy "pushAction" = some (.scalar (.enum "pushPlan")) := rfl
theorem ty_pp : M.fieldTy "postPush" = some (.scalar (.enum "pushResult")) := rfl
theorem ty_jr : M.fieldTy "journal" = some (.scalar (.enum "journalRoute")) := rfl
theorem ty_lr : M.fieldTy "lease" = some (.scalar (.enum "leaseRoute")) := rfl

macro "ig_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, sz_ret, sz_exit, sz_merge, sz_obs, sz_pp, sz_pr, sz_jr, sz_lr,
      ct_ret, ct_exit, ct_merge, ct_obs, ct_pp, ct_pr, ct_jr, ct_lr,
      ty_ret, ty_mr, ty_or, ty_pa, ty_pp, ty_jr, ty_lr, lookup,
      isCarryReason, retLit, exitLit, mergeLit, obsLit, pushPlanLit, pushResLit, journalLit, leaseLit,
      boolArg, enumArg, a, tt, eq, andE, orE, notE,
      bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, boolAnd, boolOr, boolNot,
      indexOf, enumV, boolV, evalAssigns, applyUpdates, enc, $ts,*])

/-! ## Lazy short-circuit and precedence theorems -/

theorem preGitRetire_spec (pm : Params) (x : Ig) (known credOk scopeOk isRes moved : Bool) :
    step M pm (enc x)
      ⟨"preGitRetire", [boolV known, boolV credOk, boolV scopeOk, boolV isRes, boolV moved]⟩ =
      some (enc { x with retire :=
        if known && !credOk then 3
        else if !scopeOk then 4
        else if isRes && moved then 1
        else 0 }) := by
  cases known <;> cases credOk
  · cases scopeOk <;> (try cases isRes <;> cases moved) <;>
      ig_simp [find_preGitRetire, preGitRetireEvent]
  · cases scopeOk <;> (try cases isRes <;> cases moved) <;>
      ig_simp [find_preGitRetire, preGitRetireEvent]
  · ig_simp [find_preGitRetire, preGitRetireEvent]
  · cases scopeOk <;> (try cases isRes <;> cases moved) <;>
      ig_simp [find_preGitRetire, preGitRetireEvent]

/-- `preGitRetire` returns `identityChanged` (3) whenever `knownClaim ∧ ¬credOk`,
independently of `scopeOk`, `isReserved`, and `moved`. -/
theorem preGitRetire_lazy_identity (pm : Params) (x : Ig) (scopeOk isRes moved : Bool) :
    step M pm (enc x) ⟨"preGitRetire", [boolV true, boolV false, boolV scopeOk, boolV isRes, boolV moved]⟩ =
      some (enc { x with retire := 3 }) := by
  rw [preGitRetire_spec]; rfl

/-- `preGitRetire` returns `scopeInvalid` (4) when credential check passes and `scopeOk = false`,
independently of `isReserved` and `moved`. -/
theorem preGitRetire_lazy_scope (pm : Params) (x : Ig) (known credOk isRes moved : Bool)
    (h : ¬(known = true ∧ credOk = false)) :
    step M pm (enc x) ⟨"preGitRetire", [boolV known, boolV credOk, boolV false, boolV isRes, boolV moved]⟩ =
      some (enc { x with retire := 4 }) := by
  rw [preGitRetire_spec]
  cases known <;> cases credOk <;> first | (exfalso; exact h ⟨rfl, rfl⟩) | rfl

/-- `preGitRetire` returns `targetMoved` (1) when reserved and moved with valid identity and scope. -/
theorem preGitRetire_reserved_moved (pm : Params) (x : Ig) (known credOk : Bool)
    (h : ¬(known = true ∧ credOk = false)) :
    step M pm (enc x) ⟨"preGitRetire", [boolV known, boolV credOk, boolV true, boolV true, boolV true]⟩ =
      some (enc { x with retire := 1 }) := by
  rw [preGitRetire_spec]
  cases known <;> cases credOk <;> first | (exfalso; exact h ⟨rfl, rfl⟩) | rfl

/-- `pushingMovedRetire` retires for `targetMoved` (1) iff `isPushing ∧ moved ∧ ¬contained`. -/
theorem pushingMovedRetire_spec (pm : Params) (x : Ig) (isPushing moved contained : Bool) :
    step M pm (enc x) ⟨"pushingMovedRetire", [boolV isPushing, boolV moved, boolV contained]⟩ =
      some (enc { x with retire := if isPushing && moved && !contained then 1 else 0 }) := by
  cases isPushing <;> cases moved <;> cases contained <;>
    ig_simp [find_pushingMovedRetire, pushingMovedRetireEvent]

/-- `autoMergeRetire` retires for `autoMergeLost` (5) iff `autoMerge ∧ ¬kept`. -/
theorem autoMergeRetire_spec (pm : Params) (x : Ig) (autoMerge kept : Bool) :
    step M pm (enc x) ⟨"autoMergeRetire", [boolV autoMerge, boolV kept]⟩ =
      some (enc { x with retire := if autoMerge && !kept then 5 else 0 }) := by
  cases autoMerge <;> cases kept <;> ig_simp [find_autoMergeRetire, autoMergeRetireEvent]

/-! ## Auto-merge carry, adoption, and merge-tree classification -/

/-- `keepMergeOnRetire` accepts iff `reason ∈ {claimEnded (2), identityChanged (3), scopeInvalid (4)}`.
In particular `targetMoved` (1) and `autoMergeLost` (5) are always refused. -/
theorem keepMergeOnRetire_iff (pm : Params) (x : Ig) (r : Nat) (hr : r < 6) :
    (step M pm (enc x) ⟨"keepMergeOnRetire", [enumV r]⟩).isSome = true ↔
      (r = 2 ∨ r = 3 ∨ r = 4) := by
  match r, hr with
  | 0, _ | 1, _ | 2, _ | 3, _ | 4, _ | 5, _ => ig_simp [find_keepMergeOnRetire, keepMergeOnRetireEvent]

/-- `carryAutoMerge` accepts iff there is an auto-merge attempt that either retired
for a carry reason (`2, 3, 4`) or failed without retiring. -/
theorem carryAutoMerge_iff (pm : Params) (x : Ig) (hasAtt ret fail : Bool) (r : Nat) (hr : r < 6)
    (viaAM : Bool) :
    (step M pm (enc x) ⟨"carryAutoMerge", [boolV hasAtt, boolV ret, boolV fail, enumV r, boolV viaAM]⟩).isSome = true ↔
      (hasAtt = true ∧ viaAM = true ∧
        ((ret = true ∧ (r = 2 ∨ r = 3 ∨ r = 4)) ∨ (fail = true ∧ ret = false))) := by
  cases hasAtt
  · have hlt : r < 6 := hr
    ig_simp [find_carryAutoMerge, carryAutoMergeEvent, hlt]
  · cases viaAM
    · have hlt : r < 6 := hr
      ig_simp [find_carryAutoMerge, carryAutoMergeEvent, hlt]
    · cases ret
      · cases fail <;> ig_simp [find_carryAutoMerge, carryAutoMergeEvent, hr]
      · match r, hr with
        | 0, _ | 1, _ | 2, _ | 3, _ | 4, _ | 5, _ =>
          ig_simp [find_carryAutoMerge, carryAutoMergeEvent]

/-- `adoptInputs` short-circuits to refusal whenever any of the four preconditions fails,
avoiding unnecessary `git rev-parse` calls. -/
theorem adoptInputs_iff (pm : Params) (x : Ig) (hc st sc sv : Bool) :
    (step M pm (enc x) ⟨"adoptInputs", [boolV hc, boolV st, boolV sc, boolV sv]⟩).isSome = true ↔
      (hc = true ∧ st = true ∧ sc = true ∧ sv = true) := by
  cases hc
  · ig_simp [find_adoptInputs, adoptInputsEvent]
  · cases st
    · ig_simp [find_adoptInputs, adoptInputsEvent]
    · cases sc
      · ig_simp [find_adoptInputs, adoptInputsEvent]
      · cases sv <;> ig_simp [find_adoptInputs, adoptInputsEvent]

theorem adoptRefMatch_iff (pm : Params) (x : Ig) (cz sm : Bool) :
    (step M pm (enc x) ⟨"adoptRefMatch", [boolV cz, boolV sm]⟩).isSome = true ↔
      (cz = true ∧ sm = true) := by
  cases cz <;> cases sm <;> ig_simp [find_adoptRefMatch, adoptRefMatchEvent]

/-- `mergeTreeClassify` specification covering `clean` (0), `conflict` (1),
`gitTooOld` (2), and `unverified` (3). -/
theorem mergeTreeClassify_spec (pm : Params) (x : Ig) (ov : Bool) (ex : Nat) (hex : ex < 4)
    (vt hc : Bool) :
    step M pm (enc x) ⟨"mergeTreeClassify", [boolV ov, enumV ex, boolV vt, boolV hc]⟩ =
      some (enc { x with mergeResult :=
        if ov then 3
        else if ex = 0 ∧ vt then 0
        else if ex = 1 ∧ vt ∧ hc then 1
        else if ex = 2 then 2
        else 3 }) := by
  cases ov
  · match ex, hex with
    | 0, _ => cases vt <;> ig_simp [find_mergeTreeClassify, mergeTreeClassifyEvent]
    | 1, _ => cases vt <;> cases hc <;> ig_simp [find_mergeTreeClassify, mergeTreeClassifyEvent]
    | 2, _ => ig_simp [find_mergeTreeClassify, mergeTreeClassifyEvent]
    | 3, _ => ig_simp [find_mergeTreeClassify, mergeTreeClassifyEvent]
  · ig_simp [find_mergeTreeClassify, mergeTreeClassifyEvent, hex]

/-! ## Confirmation re-observation lazy short-circuit -/

/-- `confirmObserve` exact decision table. -/
theorem confirmObserve_spec (pm : Params) (x : Ig) (c em ts lt : Bool) :
    step M pm (enc x) ⟨"confirmObserve", [boolV c, boolV em, boolV ts, boolV lt]⟩ =
      some (enc { x with observeResult :=
        if !c || !em then 2
        else if ts then 0
        else if lt then 2
        else 1 }) := by
  cases c
  · ig_simp [find_confirmObserve, confirmObserveEvent]
  · cases em
    · ig_simp [find_confirmObserve, confirmObserveEvent]
    · cases ts
      · cases lt <;> ig_simp [find_confirmObserve, confirmObserveEvent]
      · ig_simp [find_confirmObserve, confirmObserveEvent]

/-- When `contains = false`, `confirmObserve` always returns `recoveryRequired` (2),
independent of `execMatch`, `targetSame`, and `lastTry`. This proves the Go shell
may short-circuit `!contains` before issuing `IntegrationObservation` or re-reading
the remote target. -/
theorem confirmObserve_lazy_not_contained (pm : Params) (x : Ig) (em ts lt : Bool) :
    step M pm (enc x) ⟨"confirmObserve", [boolV false, boolV em, boolV ts, boolV lt]⟩ =
      some (enc { x with observeResult := 2 }) := by
  rw [confirmObserve_spec]; rfl

/-! ## Replay bounds, push checks, journal, and server lease routing -/

theorem replayRangeOk_iff (pm : Params) (x : Ig) (nm rn rw cw : Bool) :
    (step M pm (enc x) ⟨"replayRangeOk", [boolV nm, boolV rn, boolV rw, boolV cw]⟩).isSome = true ↔
      (nm = true ∧ rn = true ∧ rw = true ∧ cw = true) := by
  cases nm
  · ig_simp [find_replayRangeOk, replayRangeOkEvent]
  · cases rn
    · ig_simp [find_replayRangeOk, replayRangeOkEvent]
    · cases rw
      · ig_simp [find_replayRangeOk, replayRangeOkEvent]
      · cases cw <;> ig_simp [find_replayRangeOk, replayRangeOkEvent]

theorem verifyReplayOk_iff (pm : Params) (x : Ig) (ro rl rw pe : Bool) :
    (step M pm (enc x) ⟨"verifyReplayOk", [boolV ro, boolV rl, boolV rw, boolV pe]⟩).isSome = true ↔
      (ro = true ∧ rl = true ∧ rw = true ∧ pe = true) := by
  cases ro
  · ig_simp [find_verifyReplayOk, verifyReplayOkEvent]
  · cases rl
    · ig_simp [find_verifyReplayOk, verifyReplayOkEvent]
    · cases rw
      · ig_simp [find_verifyReplayOk, verifyReplayOkEvent]
      · cases pe <;> ig_simp [find_verifyReplayOk, verifyReplayOkEvent]

theorem prePushCheck_spec (pm : Params) (x : Ig) (c he : Bool) :
    step M pm (enc x) ⟨"prePushCheck", [boolV c, boolV he]⟩ =
      some (enc { x with pushAction := if c then 0 else if he then 1 else 2 }) := by
  cases c <;> cases he <;> ig_simp [find_prePushCheck, prePushCheckEvent]

theorem postPushCheck_spec (pm : Params) (x : Ig) (vo c he : Bool) :
    step M pm (enc x) ⟨"postPushCheck", [boolV vo, boolV c, boolV he]⟩ =
      some (enc { x with postPush :=
        if vo && !c && !he then 1 else if vo && c then 0 else 2 }) := by
  cases vo
  · ig_simp [find_postPushCheck, postPushCheckEvent]
  · cases c <;> cases he <;> ig_simp [find_postPushCheck, postPushCheckEvent]

theorem intentRefusalMoved_iff (pm : Params) (x : Ig) (kf tm : Bool) :
    (step M pm (enc x) ⟨"intentRefusalMoved", [boolV kf, boolV tm]⟩).isSome = true ↔
      (kf = true ∧ tm = true) := by
  cases kf <;> cases tm <;> ig_simp [find_intentRefusalMoved, intentRefusalMovedEvent]

theorem resumeJournalGuard_spec (pm : Params) (x : Ig) (fr dec s1 so hr : Bool) :
    step M pm (enc x) ⟨"resumeJournalGuard", [boolV fr, boolV dec, boolV s1, boolV so, boolV hr]⟩ =
      some (enc { x with journal :=
        if fr then 0 else if !(dec && s1 && so) then 3 else if hr then 1 else 2 }) := by
  cases fr
  · cases dec
    · ig_simp [find_resumeJournalGuard, resumeJournalGuardEvent]
    · cases s1
      · ig_simp [find_resumeJournalGuard, resumeJournalGuardEvent]
      · cases so
        · ig_simp [find_resumeJournalGuard, resumeJournalGuardEvent]
        · cases hr <;> ig_simp [find_resumeJournalGuard, resumeJournalGuardEvent]
  · ig_simp [find_resumeJournalGuard, resumeJournalGuardEvent]

theorem serverLeaseRoute_spec (pm : Params) (x : Ig) (isInt stRel stLost stStands hasRel relFail : Bool) :
    step M pm (enc x)
      ⟨"serverLeaseRoute", [boolV isInt, boolV stRel, boolV stLost, boolV stStands, boolV hasRel, boolV relFail]⟩ =
      some (enc { x with lease :=
        if isInt then 0
        else if stRel then (if hasRel && !relFail then 1 else 4)
        else if stLost then 2
        else if stStands then 3
        else 4 }) := by
  cases isInt
  · cases stRel
    · cases stLost
      · cases stStands <;> ig_simp [find_serverLeaseRoute, serverLeaseRouteEvent]
      · ig_simp [find_serverLeaseRoute, serverLeaseRouteEvent]
    · cases hasRel
      · ig_simp [find_serverLeaseRoute, serverLeaseRouteEvent]
      · cases relFail <;> ig_simp [find_serverLeaseRoute, serverLeaseRouteEvent]
  · ig_simp [find_serverLeaseRoute, serverLeaseRouteEvent]

theorem pendingReleaseRetire_spec (pm : Params) (x : Ig) (rel : Bool) :
    step M pm (enc x) ⟨"pendingReleaseRetire", [boolV rel]⟩ =
      some (enc { x with retire := if rel then 2 else 0 }) := by
  cases rel <;> ig_simp [find_pendingReleaseRetire, pendingReleaseRetireEvent]

/-- Negative control: `ClaimReleased` without a non-failed `"release"` action call
must always route to `recoveryRequired` (4), never silently retiring the attempt. -/
theorem serverLeaseRoute_released_without_call_refused (pm : Params) (x : Ig)
    (stLost stStands hasRel relFail : Bool) (h : hasRel = false ∨ relFail = true) :
    step M pm (enc x)
      ⟨"serverLeaseRoute", [boolV false, boolV true, boolV stLost, boolV stStands, boolV hasRel, boolV relFail]⟩ =
      some (enc { x with lease := 4 }) := by
  rw [serverLeaseRoute_spec]
  rcases h with rfl | rfl <;> simp

/-! ## Non-empty reachability witness -/

theorem witness_guards_reachable :
    Reachable M (fun _ => 0) (enc { initIg with lease := 4 }) ∧
    Reachable M (fun _ => 0) (enc { initIg with mergeResult := 1 }) := by
  have h0 : Reachable M (fun _ => 0) (enc initIg) := .init
  constructor
  · exact .step _ h0 (serverLeaseRoute_released_without_call_refused (fun _ => 0) initIg false false false false (.inl rfl))
  · exact .step _ h0 (mergeTreeClassify_spec (fun _ => 0) initIg false 1 (by decide) true true)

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
