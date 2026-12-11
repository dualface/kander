import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.IntegrationClient

/-!
Safety proofs, step lemmas, non-empty reachability witnesses, and negative
controls for `IntegrationClient`.
-/
namespace KanderFormal.Proofs.IntegrationClient

open KanderFormal KanderFormal.Machines.IntegrationClient KanderFormal.Proofs.Scalar

abbrev M := integrationClientMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- Explicit components of an `IntegrationClient` state.
`op`: 0 pending, 1 finished, 2 cleaned.
`att`: 0 none, 1 prepared, 2 claimed, 3 pushing, 4 retired, 5 failed.
`mergeRef`: 0 absent, 1 pinned, 2 carried. -/
structure Ic where
  op : Nat
  att : Nat
  rel : Bool
  attempts : Nat
  passes : Nat
  contained : Bool
  autoMerge : Bool
  mergeRef : Nat
  refreshed : Bool
  lastMoved : Bool
  deriving DecidableEq, Repr

def enc (x : Ic) : State :=
  [("op", enumV x.op), ("attempt", enumV x.att), ("releasing", boolV x.rel),
    ("attempts", natV x.attempts), ("passes", natV x.passes), ("contained", boolV x.contained),
    ("autoMerge", boolV x.autoMerge), ("mergeRef", enumV x.mergeRef),
    ("refreshed", boolV x.refreshed), ("lastMoved", boolV x.lastMoved)]

theorem enc_inj {x y : Ic} (h : enc x = enc y) : x = y := by
  obtain ⟨_, _, _, _, _, _, _, _, _, _⟩ := x
  obtain ⟨_, _, _, _, _, _, _, _, _, _⟩ := y
  simp [enc, enumV, boolV, natV] at h
  obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := h
  rfl

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.op < 3 ∧ x.att < 6 ∧ x.attempts ≤ p "maxAttempts" ∧
      x.passes ≤ p "maxPasses" ∧ x.mergeRef < 3 := by
  obtain ⟨hn, hc⟩ := h
  match s, hn with
  | [(_, v1), (_, v2), (_, v3), (_, v4), (_, v5), (_, v6), (_, v7), (_, v8), (_, v9), (_, v10)], hn =>
    simp [integrationClientMachine] at hn
    obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := hn
    obtain ⟨t1, ht1, c1⟩ := hc "op" v1 (by simp [lookup])
    obtain ⟨t2, ht2, c2⟩ := hc "attempt" v2 (by simp [lookup])
    obtain ⟨t3, ht3, c3⟩ := hc "releasing" v3 (by simp [lookup])
    obtain ⟨t4, ht4, c4⟩ := hc "attempts" v4 (by simp [lookup])
    obtain ⟨t5, ht5, c5⟩ := hc "passes" v5 (by simp [lookup])
    obtain ⟨t6, ht6, c6⟩ := hc "contained" v6 (by simp [lookup])
    obtain ⟨t7, ht7, c7⟩ := hc "autoMerge" v7 (by simp [lookup])
    obtain ⟨t8, ht8, c8⟩ := hc "mergeRef" v8 (by simp [lookup])
    obtain ⟨t9, ht9, c9⟩ := hc "refreshed" v9 (by simp [lookup])
    obtain ⟨t10, ht10, c10⟩ := hc "lastMoved" v10 (by simp [lookup])
    cases (rfl : M.fieldTy "op" = some (.scalar (.enum "opPhase"))).symm.trans ht1
    cases (rfl : M.fieldTy "attempt" = some (.scalar (.enum "attemptPhase"))).symm.trans ht2
    cases (rfl : M.fieldTy "releasing" = some (.scalar .bool)).symm.trans ht3
    cases (rfl : M.fieldTy "attempts" = some (.scalar (.nat "maxAttempts"))).symm.trans ht4
    cases (rfl : M.fieldTy "passes" = some (.scalar (.nat "maxPasses"))).symm.trans ht5
    cases (rfl : M.fieldTy "contained" = some (.scalar .bool)).symm.trans ht6
    cases (rfl : M.fieldTy "autoMerge" = some (.scalar .bool)).symm.trans ht7
    cases (rfl : M.fieldTy "mergeRef" = some (.scalar (.enum "mergeRefState"))).symm.trans ht8
    cases (rfl : M.fieldTy "refreshed" = some (.scalar .bool)).symm.trans ht9
    cases (rfl : M.fieldTy "lastMoved" = some (.scalar .bool)).symm.trans ht10
    obtain ⟨op, rfl, hop⟩ := conforms_enum (rfl : M.enumSize "opPhase" = some 3) c1
    obtain ⟨att, rfl, hatt⟩ := conforms_enum (rfl : M.enumSize "attemptPhase" = some 6) c2
    obtain ⟨rel, rfl⟩ := conforms_bool c3
    obtain ⟨attempts, rfl, hatts⟩ := conforms_nat c4
    obtain ⟨passes, rfl, hpass⟩ := conforms_nat c5
    obtain ⟨ct, rfl⟩ := conforms_bool c6
    obtain ⟨am, rfl⟩ := conforms_bool c7
    obtain ⟨mr, rfl, hmr⟩ := conforms_enum (rfl : M.enumSize "mergeRefState" = some 3) c8
    obtain ⟨rf, rfl⟩ := conforms_bool c9
    obtain ⟨lm, rfl⟩ := conforms_bool c10
    exact ⟨⟨op, att, rel, attempts, passes, ct, am, mr, rf, lm⟩, rfl, hop, hatt, hatts, hpass, hmr⟩

theorem find_prepare : M.findEvent "prepare" = some prepareEvent := rfl
theorem find_prepTargetMoved : M.findEvent "prepTargetMoved" = some prepTargetMovedEvent := rfl
theorem find_claim : M.findEvent "claim" = some claimEvent := rfl
theorem find_claimRefresh : M.findEvent "claimRefresh" = some claimRefreshEvent := rfl
theorem find_enterPushing : M.findEvent "enterPushing" = some enterPushingEvent := rfl
theorem find_startRelease : M.findEvent "startRelease" = some startReleaseEvent := rfl
theorem find_releaseFailed : M.findEvent "releaseFailed" = some releaseFailedEvent := rfl
theorem find_retire : M.findEvent "retire" = some retireEvent := rfl
theorem find_confirmOk : M.findEvent "confirmOk" = some confirmOkEvent := rfl
theorem find_recoverIntegrated : M.findEvent "recoverIntegrated" = some recoverIntegratedEvent := rfl
theorem find_cleanupDone : M.findEvent "cleanupDone" = some cleanupDoneEvent := rfl
theorem find_newInvocation : M.findEvent "newInvocation" = some newInvocationEvent := rfl

theorem size_op : M.enumSize "opPhase" = some 3 := rfl
theorem size_att : M.enumSize "attemptPhase" = some 6 := rfl
theorem size_mr : M.enumSize "mergeRefState" = some 3 := rfl
theorem ctors_op : M.ctorsOf "opPhase" = some ["pending", "finished", "cleaned"] := rfl
theorem ctors_att : M.ctorsOf "attemptPhase" = some ["none", "prepared", "claimed", "pushing", "retired", "failed"] := rfl
theorem ctors_mr : M.ctorsOf "mergeRefState" = some ["absent", "pinned", "carried"] := rfl
theorem ty_op : M.fieldTy "op" = some (.scalar (.enum "opPhase")) := rfl
theorem ty_att : M.fieldTy "attempt" = some (.scalar (.enum "attemptPhase")) := rfl
theorem ty_rel : M.fieldTy "releasing" = some (.scalar .bool) := rfl
theorem ty_attempts : M.fieldTy "attempts" = some (.scalar (.nat "maxAttempts")) := rfl
theorem ty_passes : M.fieldTy "passes" = some (.scalar (.nat "maxPasses")) := rfl
theorem ty_contained : M.fieldTy "contained" = some (.scalar .bool) := rfl
theorem ty_autoMerge : M.fieldTy "autoMerge" = some (.scalar .bool) := rfl
theorem ty_mr : M.fieldTy "mergeRef" = some (.scalar (.enum "mergeRefState")) := rfl
theorem ty_refreshed : M.fieldTy "refreshed" = some (.scalar .bool) := rfl
theorem ty_lastMoved : M.fieldTy "lastMoved" = some (.scalar .bool) := rfl

macro "ic_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, size_op, size_att, size_mr, ctors_op, ctors_att, ctors_mr,
      ty_op, ty_att, ty_rel, ty_attempts, ty_passes, ty_contained, ty_autoMerge, ty_mr,
      ty_refreshed, ty_lastMoved, lookup,
      attemptOpenForNew, attemptActiveLease, attemptUnfinished, carriedOnClaimFail,
      opIs, attIs, refIs, opLit, attLit, refLit, boolArg,
      f, a, p, tt, ff, eq, ne, lt, gt, add1, andE, orE, notE,
      bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, natAdd, boolAnd, boolOr, boolNot,
      indexOf, enumV, boolV, natV, evalAssigns, applyUpdates, enc,
      or_assoc, and_assoc, Bool.and_assoc, Bool.or_assoc, map_ite, ite_and_self,
      ite_ite_none, $ts,*])

macro "ic_close" : tactic =>
  `(tactic| ((try split) <;> (try split) <;> (first | rfl | (exfalso; simp_all; done) | (simp_all; done) | (exfalso; simp_all; omega))))

theorem step_prepare (pm : Params) (x : Ic) (ct am adopt : Bool) :
    step M pm (enc x) ⟨"prepare", [boolV ct, boolV am, boolV adopt]⟩ =
      if x.op = 0 ∧ (x.att = 0 ∨ x.att = 4 ∨ x.att = 5) ∧ x.attempts < pm "maxAttempts" ∧
          x.passes < pm "maxPasses" ∧ ¬(ct = true ∧ am = true) ∧
          (adopt = false ∨ (x.mergeRef = 2 ∧ am = true)) then
        some (enc { x with
          att := 1, rel := false, attempts := x.attempts + 1,
          contained := ct, autoMerge := am, mergeRef := if am then 1 else 0, lastMoved := false })
      else none := by
  by_cases h1 : x.op = 0
  · by_cases h5 : x.attempts < pm "maxAttempts"
    · have h5le : x.attempts + 1 ≤ pm "maxAttempts" := by omega
      by_cases h6 : x.passes < pm "maxPasses"
      · by_cases h2 : x.att = 0 ∨ x.att = 4 ∨ x.att = 5
        · have ha : (decide (x.att = 0) || (decide (x.att = 4) || decide (x.att = 5))) = true := by
            rcases h2 with h | h | h <;> simp [h]
          cases ct
          · cases am
            · cases adopt <;> ic_simp [find_prepare, prepareEvent, h1, h5, h5le, h6, h2, ha] <;> ic_close
            · cases adopt
              · ic_simp [find_prepare, prepareEvent, h1, h5, h5le, h6, h2, ha] <;> ic_close
              · by_cases h7 : x.mergeRef = 2 <;>
                  ic_simp [find_prepare, prepareEvent, h1, h5, h5le, h6, h2, ha, h7] <;> ic_close
          · cases am
            · cases adopt <;> ic_simp [find_prepare, prepareEvent, h1, h5, h5le, h6, h2, ha] <;> ic_close
            · ic_simp [find_prepare, prepareEvent, h1, h5, h5le, h6, h2, ha] <;> ic_close
        · have ha : (decide (x.att = 0) || (decide (x.att = 4) || decide (x.att = 5))) = false := by
            simp [not_or] at h2; simp [h2]
          ic_simp [find_prepare, prepareEvent, h1, h5, h5le, h6, h2, ha] <;> ic_close
      · ic_simp [find_prepare, prepareEvent, h1, h5, h5le, h6] <;> ic_close
    · ic_simp [find_prepare, prepareEvent, h1, h5] <;> ic_close
  · ic_simp [find_prepare, prepareEvent, h1] <;> ic_close

theorem step_prepTargetMoved (pm : Params) (x : Ic) :
    step M pm (enc x) ⟨"prepTargetMoved", []⟩ =
      if x.op = 0 ∧ (x.att = 0 ∨ x.att = 4 ∨ x.att = 5) ∧ x.attempts < pm "maxAttempts" ∧
          x.passes < pm "maxPasses" then
        some (enc { x with mergeRef := 0, lastMoved := true, passes := x.passes + 1 })
      else none := by
  by_cases h1 : x.op = 0
  · by_cases h5 : x.attempts < pm "maxAttempts"
    · by_cases h6 : x.passes < pm "maxPasses"
      · have h6le : x.passes + 1 ≤ pm "maxPasses" := by omega
        by_cases h2 : x.att = 0 ∨ x.att = 4 ∨ x.att = 5
        · have ha : (decide (x.att = 0) || (decide (x.att = 4) || decide (x.att = 5))) = true := by
            rcases h2 with h | h | h <;> simp [h]
          ic_simp [find_prepTargetMoved, prepTargetMovedEvent, h1, h5, h6, h6le, h2, ha] <;> ic_close
        · have ha : (decide (x.att = 0) || (decide (x.att = 4) || decide (x.att = 5))) = false := by
            simp [not_or] at h2; simp [h2]
          ic_simp [find_prepTargetMoved, prepTargetMovedEvent, h1, h5, h6, h6le, h2, ha] <;> ic_close
      · ic_simp [find_prepTargetMoved, prepTargetMovedEvent, h1, h5, h6] <;> ic_close
    · ic_simp [find_prepTargetMoved, prepTargetMovedEvent, h1, h5] <;> ic_close
  · ic_simp [find_prepTargetMoved, prepTargetMovedEvent, h1] <;> ic_close

theorem step_claim (pm : Params) (x : Ic) (hmr : x.mergeRef < 3) (ok : Bool) :
    step M pm (enc x) ⟨"claim", [boolV ok]⟩ =
      if x.op = 0 ∧ ((ok = true ∧ x.att = 1) ∨ (ok = false ∧ (x.att = 1 ∨ x.att = 2 ∨ x.att = 3))) then
        some (enc { x with
          att := if ok then 2 else 5,
          rel := false,
          mergeRef := if ok then x.mergeRef else if x.autoMerge && decide (x.mergeRef = 1) then 2 else 0 })
      else none := by
  by_cases h1 : x.op = 0
  · cases ok
    · by_cases hu : x.att = 1 ∨ x.att = 2 ∨ x.att = 3
      · have hua : (decide (x.att = 1) || (decide (x.att = 2) || decide (x.att = 3))) = true := by
          rcases hu with h | h | h <;> simp [h]
        cases h_am : x.autoMerge <;> by_cases hmr1 : x.mergeRef = 1 <;>
          ic_simp [find_claim, claimEvent, h1, hu, hua, h_am, hmr1] <;> ic_close
      · have hua : (decide (x.att = 1) || (decide (x.att = 2) || decide (x.att = 3))) = false := by
          simp [not_or] at hu; simp [hu]
        ic_simp [find_claim, claimEvent, h1, hu, hua] <;> ic_close
    · by_cases h2 : x.att = 1
      · ic_simp [find_claim, claimEvent, h1, h2, hmr] <;> ic_close
      · ic_simp [find_claim, claimEvent, h1, h2, hmr] <;> ic_close
  · ic_simp [find_claim, claimEvent, h1] <;> ic_close

theorem step_claimRefresh (pm : Params) (x : Ic) (hmr : x.mergeRef < 3) (ok : Bool) :
    step M pm (enc x) ⟨"claimRefresh", [boolV ok]⟩ =
      if x.op = 0 ∧ x.refreshed = false ∧
          ((ok = true ∧ x.att = 1) ∨ (ok = false ∧ (x.att = 1 ∨ x.att = 2 ∨ x.att = 3))) then
        some (enc { x with
          refreshed := true,
          att := if ok then x.att else 5,
          rel := if ok then x.rel else false,
          mergeRef := if ok then x.mergeRef else if x.autoMerge && decide (x.mergeRef = 1) then 2 else 0 })
      else none := by
  by_cases h1 : x.op = 0
  · cases hrf : x.refreshed
    · cases ok
      · by_cases hu : x.att = 1 ∨ x.att = 2 ∨ x.att = 3
        · have hua : (decide (x.att = 1) || (decide (x.att = 2) || decide (x.att = 3))) = true := by
            rcases hu with h | h | h <;> simp [h]
          cases h_am : x.autoMerge <;> by_cases hmr1 : x.mergeRef = 1 <;>
            ic_simp [find_claimRefresh, claimRefreshEvent, h1, hrf, hu, hua, h_am, hmr1] <;> ic_close
        · have hua : (decide (x.att = 1) || (decide (x.att = 2) || decide (x.att = 3))) = false := by
            simp [not_or] at hu; simp [hu]
          ic_simp [find_claimRefresh, claimRefreshEvent, h1, hrf, hu, hua] <;> ic_close
      · by_cases h2 : x.att = 1
        · ic_simp [find_claimRefresh, claimRefreshEvent, h1, hrf, h2, hmr] <;> ic_close
        · ic_simp [find_claimRefresh, claimRefreshEvent, h1, hrf, h2, hmr] <;> ic_close
    · ic_simp [find_claimRefresh, claimRefreshEvent, h1, hrf] <;> ic_close
  · ic_simp [find_claimRefresh, claimRefreshEvent, h1] <;> ic_close

theorem step_enterPushing (pm : Params) (x : Ic) :
    step M pm (enc x) ⟨"enterPushing", []⟩ =
      if x.op = 0 ∧ x.att = 2 ∧ x.contained = false then
        some (enc { x with att := 3 })
      else none := by
  by_cases h1 : x.op = 0
  · by_cases h2 : x.att = 2
    · cases hc : x.contained <;> ic_simp [find_enterPushing, enterPushingEvent, h1, h2, hc] <;> ic_close
    · ic_simp [find_enterPushing, enterPushingEvent, h1, h2] <;> ic_close
  · ic_simp [find_enterPushing, enterPushingEvent, h1] <;> ic_close

theorem step_startRelease (pm : Params) (x : Ic) :
    step M pm (enc x) ⟨"startRelease", []⟩ =
      if x.op = 0 ∧ (x.att = 2 ∨ x.att = 3) ∧ x.rel = false then
        some (enc { x with rel := true })
      else none := by
  by_cases h1 : x.op = 0
  · cases hr : x.rel
    · by_cases ha : x.att = 2 ∨ x.att = 3
      · have haa : (decide (x.att = 2) || decide (x.att = 3)) = true := by rcases ha with h | h <;> simp [h]
        ic_simp [find_startRelease, startReleaseEvent, h1, hr, ha, haa] <;> ic_close
      · have haa : (decide (x.att = 2) || decide (x.att = 3)) = false := by simp [not_or] at ha; simp [ha]
        ic_simp [find_startRelease, startReleaseEvent, h1, hr, ha, haa] <;> ic_close
    · ic_simp [find_startRelease, startReleaseEvent, h1, hr] <;> ic_close
  · ic_simp [find_startRelease, startReleaseEvent, h1] <;> ic_close

theorem step_releaseFailed (pm : Params) (x : Ic) :
    step M pm (enc x) ⟨"releaseFailed", []⟩ =
      if x.op = 0 ∧ x.rel = true then
        some (enc { x with rel := false })
      else none := by
  by_cases h1 : x.op = 0 <;> cases hr : x.rel <;>
    ic_simp [find_releaseFailed, releaseFailedEvent, h1, hr] <;> ic_close

theorem step_retire (pm : Params) (x : Ic) (carry moved : Bool) :
    step M pm (enc x) ⟨"retire", [boolV carry, boolV moved]⟩ =
      if x.op = 0 ∧ (x.att = 2 ∨ x.att = 3) ∧ x.passes < pm "maxPasses" then
        some (enc { x with
          att := 4,
          rel := false,
          passes := x.passes + 1,
          lastMoved := moved,
          mergeRef := if x.autoMerge && decide (x.mergeRef = 1) && carry then 2 else 0 })
      else none := by
  by_cases h1 : x.op = 0
  · by_cases h4 : x.passes < pm "maxPasses"
    · have h4le : x.passes + 1 ≤ pm "maxPasses" := by omega
      by_cases ha : x.att = 2 ∨ x.att = 3
      · have haa : (decide (x.att = 2) || decide (x.att = 3)) = true := by rcases ha with h | h <;> simp [h]
        cases h_am : x.autoMerge <;> by_cases hmr : x.mergeRef = 1 <;> cases carry <;>
          ic_simp [find_retire, retireEvent, h1, h4, h4le, ha, haa, h_am, hmr] <;> ic_close
      · have haa : (decide (x.att = 2) || decide (x.att = 3)) = false := by simp [not_or] at ha; simp [ha]
        ic_simp [find_retire, retireEvent, h1, h4, h4le, ha, haa] <;> ic_close
    · ic_simp [find_retire, retireEvent, h1, h4] <;> ic_close
  · ic_simp [find_retire, retireEvent, h1] <;> ic_close

theorem step_confirmOk (pm : Params) (x : Ic) :
    step M pm (enc x) ⟨"confirmOk", []⟩ =
      if x.op = 0 ∧ x.rel = false ∧ ((x.att = 2 ∧ x.contained = true) ∨ x.att = 3) then
        some (enc { x with op := 1 })
      else none := by
  by_cases h1 : x.op = 0
  · cases hr : x.rel
    · by_cases h2 : x.att = 2 <;> by_cases h3 : x.att = 3 <;> cases hc : x.contained <;>
        ic_simp [find_confirmOk, confirmOkEvent, h1, hr, h2, h3, hc] <;> ic_close
    · ic_simp [find_confirmOk, confirmOkEvent, h1, hr] <;> ic_close
  · ic_simp [find_confirmOk, confirmOkEvent, h1] <;> ic_close

theorem step_recoverIntegrated (pm : Params) (x : Ic) :
    step M pm (enc x) ⟨"recoverIntegrated", []⟩ =
      if x.op = 0 ∧ x.attempts > 0 then
        some (enc { x with op := 1, rel := false })
      else none := by
  by_cases h1 : x.op = 0 <;> by_cases h2 : x.attempts > 0 <;>
    ic_simp [find_recoverIntegrated, recoverIntegratedEvent, h1, h2] <;> ic_close

theorem step_cleanupDone (pm : Params) (x : Ic) :
    step M pm (enc x) ⟨"cleanupDone", []⟩ =
      if x.op = 1 ∨ x.op = 2 then
        some (enc { x with op := 2, rel := false, mergeRef := 0 })
      else none := by
  by_cases h1 : x.op = 1 <;> by_cases h2 : x.op = 2 <;>
    ic_simp [find_cleanupDone, cleanupDoneEvent, h1, h2] <;> ic_close

theorem step_newInvocation (pm : Params) (x : Ic) :
    step M pm (enc x) ⟨"newInvocation", []⟩ =
      some (enc { x with passes := 0, refreshed := false, lastMoved := false }) := by
  ic_simp [find_newInvocation, newInvocationEvent]

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = prepareEvent ∨ ev = prepTargetMovedEvent ∨ ev = claimEvent ∨ ev = claimRefreshEvent ∨
      ev = enterPushingEvent ∨ ev = startReleaseEvent ∨ ev = releaseFailedEvent ∨ ev = retireEvent ∨
      ev = confirmOkEvent ∨ ev = recoverIntegratedEvent ∨ ev = cleanupDoneEvent ∨
      ev = newInvocationEvent := by
  simpa [integrationClientMachine] using h

theorem accepted_cases {pm : Params} {s s' : State} {e : Event} (h : step M pm s e = some s') :
    (∃ ct am ad, e = ⟨"prepare", [boolV ct, boolV am, boolV ad]⟩) ∨
      e = ⟨"prepTargetMoved", []⟩ ∨
      (∃ ok, e = ⟨"claim", [boolV ok]⟩) ∨
      (∃ ok, e = ⟨"claimRefresh", [boolV ok]⟩) ∨
      e = ⟨"enterPushing", []⟩ ∨
      e = ⟨"startRelease", []⟩ ∨
      e = ⟨"releaseFailed", []⟩ ∨
      (∃ ca mo, e = ⟨"retire", [boolV ca, boolV mo]⟩) ∨
      e = ⟨"confirmOk", []⟩ ∨
      e = ⟨"recoverIntegrated", []⟩ ∨
      e = ⟨"cleanupDone", []⟩ ∨
      e = ⟨"newInvocation", []⟩ := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨bs, rfl, hl⟩ := args_bools (m := M) (p := pm)
      (by intro d hd; simp [prepareEvent, boolArg] at hd; rcases hd with rfl | rfl | rfl <;> rfl) hb
    match bs, hl with | [ct, am, ad], _ => exact .inl ⟨ct, am, ad, rfl⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inl rfl)
  · obtain ⟨ok, rfl⟩ := args_b hb; exact .inr (.inr (.inl ⟨ok, rfl⟩))
  · obtain ⟨ok, rfl⟩ := args_b hb; exact .inr (.inr (.inr (.inl ⟨ok, rfl⟩)))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inl rfl))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inl rfl)))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inr (.inl rfl))))))
  · obtain ⟨bs, rfl, hl⟩ := args_bools (m := M) (p := pm)
      (by intro d hd; simp [retireEvent, boolArg] at hd; rcases hd with rfl | rfl <;> rfl) hb
    match bs, hl with | [ca, mo], _ => exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨ca, mo, rfl⟩)))))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl rfl))))))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl rfl)))))))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl rfl))))))))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr rfl))))))))))

/-! ## Safety invariant (`SafetyCert`) -/

structure Props (x : Ic) : Prop where
  notContainedAndAutoMerge : ¬(x.contained = true ∧ x.autoMerge = true)
  releasingActive : x.rel = true → x.op = 0 ∧ (x.att = 2 ∨ x.att = 3)
  cleanedNoMergeRef : x.op = 2 → x.mergeRef = 0
  pinnedValid : x.mergeRef = 1 → x.autoMerge = true ∧ (x.att = 1 ∨ x.att = 2 ∨ x.att = 3)
  pushingNotContained : x.att = 3 → x.contained = false
  attAttempts : x.att ≠ 0 → x.attempts > 0
  doneAttempts : x.op ≠ 0 → x.attempts > 0

def Inv (pm : Params) (s : State) : Prop :=
  M.StateConforms pm s ∧ ∀ x, s = enc x → Props x

theorem init (pm : Params) : Inv pm (initial M pm) := by
  refine ⟨initial_conforms wellTyped pm, ?_⟩
  intro x hx
  have heq : x = ⟨0, 0, false, 0, 0, false, false, 0, false, false⟩ :=
    enc_inj (hx.symm.trans rfl)
  subst heq
  exact ⟨by simp, by simp, by simp, by simp, by simp, by simp, by simp⟩

theorem step_inv (pm : Params) (s s' : State) (e : Event) (h : Inv pm s)
    (hs : step M pm s e = some s') : Inv pm s' := by
  refine ⟨step_preserves_conforms h.1 hs, ?_⟩
  obtain ⟨x, rfl, -, -, -, -, hmr⟩ := shape h.1
  have px := h.2 x rfl
  intro y hy
  rcases accepted_cases hs with ⟨ct, am, ad, rfl⟩ | rfl | ⟨ok, rfl⟩ | ⟨ok, rfl⟩ | rfl | rfl |
      rfl | ⟨ca, mo, rfl⟩ | rfl | rfl | rfl | rfl
  · rw [step_prepare] at hs; split at hs
    · rename_i hg; cases hs; have := enc_inj hy; subst this
      refine ⟨hg.2.2.2.2.1, by simp, by simp [hg.1], ?_, by simp, by intro _; simp, by simp [hg.1]⟩
      intro hm; cases am <;> simp at hm; exact ⟨rfl, .inl rfl⟩
    · cases hs
  · rw [step_prepTargetMoved] at hs; split at hs
    · rename_i hg; cases hs; have := enc_inj hy; subst this
      exact ⟨px.notContainedAndAutoMerge, px.releasingActive, by simp, by simp,
        px.pushingNotContained, px.attAttempts, px.doneAttempts⟩
    · cases hs
  · rw [step_claim pm x hmr] at hs; split at hs
    · rename_i hg; cases hs; have := enc_inj hy; subst this
      refine ⟨px.notContainedAndAutoMerge, by simp, by simp [hg.1], ?_, ?_, ?_, by simp [hg.1]⟩
      · intro hm
        cases ok
        · simp at hm; split at hm <;> omega
        · simp at hm; have hp := px.pinnedValid hm; exact ⟨hp.1, .inr (.inl rfl)⟩
      · intro ha; cases ok <;> simp at ha
      · intro _; rcases hg.2 with ⟨_, h1⟩ | ⟨_, h1 | h2 | h3⟩
        · exact px.attAttempts (by omega)
        · exact px.attAttempts (by omega)
        · exact px.attAttempts (by omega)
        · exact px.attAttempts (by omega)
    · cases hs
  · rw [step_claimRefresh pm x hmr] at hs; split at hs
    · rename_i hg; cases hs; have := enc_inj hy; subst this
      refine ⟨px.notContainedAndAutoMerge, ?_, by simp [hg.1], ?_, ?_, ?_, by simp [hg.1]⟩
      · intro hr; cases ok
        · simp at hr
        · simp at hr; exact px.releasingActive hr
      · intro hm; cases ok
        · simp at hm; split at hm <;> omega
        · simp at hm; exact px.pinnedValid hm
      · intro ha; cases ok
        · simp at ha
        · simp at ha; exact px.pushingNotContained ha
      · intro _; rcases hg.2.2 with ⟨_, h1⟩ | ⟨_, h1 | h2 | h3⟩
        · exact px.attAttempts (by omega)
        · exact px.attAttempts (by omega)
        · exact px.attAttempts (by omega)
        · exact px.attAttempts (by omega)
    · cases hs
  · rw [step_enterPushing] at hs; split at hs
    · rename_i hg; cases hs; have := enc_inj hy; subst this
      refine ⟨px.notContainedAndAutoMerge, ?_, by simp [hg.1], ?_, by simp [hg.2.2], ?_, by simp [hg.1]⟩
      · intro _; exact ⟨hg.1, .inr rfl⟩
      · intro hm; exact ⟨(px.pinnedValid hm).1, .inr (.inr rfl)⟩
      · intro _; exact px.attAttempts (by omega)
    · cases hs
  · rw [step_startRelease] at hs; split at hs
    · rename_i hg; cases hs; have := enc_inj hy; subst this
      exact ⟨px.notContainedAndAutoMerge, fun _ => ⟨hg.1, hg.2.1⟩, by simp [hg.1],
        px.pinnedValid, px.pushingNotContained, px.attAttempts, by simp [hg.1]⟩
    · cases hs
  · rw [step_releaseFailed] at hs; split at hs
    · rename_i hg; cases hs; have := enc_inj hy; subst this
      exact ⟨px.notContainedAndAutoMerge, by simp, by simp [hg.1],
        px.pinnedValid, px.pushingNotContained, px.attAttempts, by simp [hg.1]⟩
    · cases hs
  · rw [step_retire] at hs; split at hs
    · rename_i hg; cases hs; have := enc_inj hy; subst this
      refine ⟨px.notContainedAndAutoMerge, by simp, by simp [hg.1], ?_, by simp, ?_, by simp [hg.1]⟩
      · intro hm; simp at hm; split at hm <;> omega
      · intro _; rcases hg.2.1 with h2 | h3 <;> exact px.attAttempts (by omega)
    · cases hs
  · rw [step_confirmOk] at hs; split at hs
    · rename_i hg; cases hs; have := enc_inj hy; subst this
      refine ⟨px.notContainedAndAutoMerge, by simp [hg.2.1], by simp,
        px.pinnedValid, px.pushingNotContained, px.attAttempts, ?_⟩
      intro _; rcases hg.2.2 with ⟨h2, _⟩ | h3 <;> exact px.attAttempts (by omega)
    · cases hs
  · rw [step_recoverIntegrated] at hs; split at hs
    · rename_i hg; cases hs; have := enc_inj hy; subst this
      exact ⟨px.notContainedAndAutoMerge, by simp, by simp,
        px.pinnedValid, px.pushingNotContained, px.attAttempts, fun _ => hg.2⟩
    · cases hs
  · rw [step_cleanupDone] at hs; split at hs
    · rename_i hg; cases hs; have := enc_inj hy; subst this
      refine ⟨px.notContainedAndAutoMerge, by simp, by simp, by simp,
        px.pushingNotContained, px.attAttempts, ?_⟩
      intro _; rcases hg with h1 | h2 <;> exact px.doneAttempts (by omega)
    · cases hs
  · rw [step_newInvocation] at hs; cases hs; have := enc_inj hy; subst this
    exact ⟨px.notContainedAndAutoMerge, px.releasingActive, px.cleanedNoMergeRef,
      px.pinnedValid, px.pushingNotContained, px.attAttempts, px.doneAttempts⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {pm : Params} {s : State} (h : Reachable M pm s) : Inv pm s :=
  cert.reachable h

/-! ## Safety corollaries and negative controls -/

theorem reachable_not_contained_automerge {pm : Params} {x : Ic}
    (h : Reachable M pm (enc x)) : ¬(x.contained = true ∧ x.autoMerge = true) :=
  ((reachable_inv h).2 x rfl).notContainedAndAutoMerge

theorem reachable_releasing_active {pm : Params} {x : Ic}
    (h : Reachable M pm (enc x)) (hr : x.rel = true) : x.op = 0 ∧ (x.att = 2 ∨ x.att = 3) :=
  ((reachable_inv h).2 x rfl).releasingActive hr

theorem reachable_cleaned_no_merge_ref {pm : Params} {x : Ic}
    (h : Reachable M pm (enc x)) (hc : x.op = 2) : x.mergeRef = 0 :=
  ((reachable_inv h).2 x rfl).cleanedNoMergeRef hc

theorem reachable_pinned_valid {pm : Params} {x : Ic}
    (h : Reachable M pm (enc x)) (hp : x.mergeRef = 1) :
    x.autoMerge = true ∧ (x.att = 1 ∨ x.att = 2 ∨ x.att = 3) :=
  ((reachable_inv h).2 x rfl).pinnedValid hp

/-- Direct negative control: `prepare` always refuses `contained = true ∧ autoMerge = true`. -/
theorem prepare_contained_automerge_refused (pm : Params) (x : Ic) (adopt : Bool) :
    step M pm (enc x) ⟨"prepare", [boolV true, boolV true, boolV adopt]⟩ = none := by
  rw [step_prepare]; simp

/-- Negative control: `prepare` with `adoptCarried = true` refuses unless `mergeRef = carried ∧ autoMerge`. -/
theorem prepare_adopt_requires_carried_automerge (pm : Params) (x : Ic) (ct am : Bool)
    (h : x.mergeRef ≠ 2 ∨ am = false) :
    step M pm (enc x) ⟨"prepare", [boolV ct, boolV am, boolV true]⟩ = none := by
  rw [step_prepare]
  split
  · rename_i hg; exfalso; rcases hg.2.2.2.2.2 with h1 | ⟨h2, h3⟩
    · cases h1
    · rcases h with h | h <;> simp_all
  · rfl

/-- Negative control: `prepTargetMoved` refuses once `attempts ≥ maxAttempts` or `passes ≥ maxPasses`. -/
theorem prepTargetMoved_budget_refused (pm : Params) (x : Ic)
    (h : ¬(x.attempts < pm "maxAttempts") ∨ ¬(x.passes < pm "maxPasses")) :
    step M pm (enc x) ⟨"prepTargetMoved", []⟩ = none := by
  rw [step_prepTargetMoved]
  split
  · rename_i hg; exfalso; rcases h with h | h
    · exact h hg.2.2.1
    · exact h hg.2.2.2
  · rfl

/-- Negative control: `confirmOk` is refused whenever `releasing = true`. -/
theorem confirmOk_refused_while_releasing (pm : Params) (x : Ic) (hr : x.rel = true) :
    step M pm (enc x) ⟨"confirmOk", []⟩ = none := by
  rw [step_confirmOk]; simp [hr]

/-- `releaseFailed` clears `releasing` and preserves the underlying `claimed`/`pushing` phase. -/
theorem releaseFailed_preserves_phase (pm : Params) (x : Ic) (hop : x.op = 0) (hr : x.rel = true) :
    step M pm (enc x) ⟨"releaseFailed", []⟩ = some (enc { x with rel := false }) := by
  rw [step_releaseFailed]; simp [hop, hr]

/-- `claim(false)` and `claimRefresh(false)` both accept `prepared`, `claimed`, and `pushing`,
fail the attempt, clear `releasing`, and carry a pinned auto-merge ref. -/
theorem claim_failure_carries_pinned_across_active_phases (pm : Params) (x : Ic)
    (hop : x.op = 0) (hatt : x.att = 1 ∨ x.att = 2 ∨ x.att = 3) (ham : x.autoMerge = true)
    (hmr : x.mergeRef = 1) :
    step M pm (enc x) ⟨"claim", [boolV false]⟩ =
      some (enc { x with att := 5, rel := false, mergeRef := 2 }) ∧
    (x.refreshed = false →
      step M pm (enc x) ⟨"claimRefresh", [boolV false]⟩ =
        some (enc { x with refreshed := true, att := 5, rel := false, mergeRef := 2 })) := by
  constructor
  · rw [step_claim pm x (by omega)]; simp [hop, hatt, ham, hmr]
  · intro hrf; rw [step_claimRefresh pm x (by omega)]; simp [hop, hrf, hatt, ham, hmr]

/-- Negative control: a second `claimRefresh` within the same invocation is always refused. -/
theorem claimRefresh_second_refused (pm : Params) (x : Ic) (hmr : x.mergeRef < 3)
    (hrf : x.refreshed = true) (ok : Bool) :
    step M pm (enc x) ⟨"claimRefresh", [boolV ok]⟩ = none := by
  rw [step_claimRefresh pm x hmr]; simp [hrf]

/-- `retire` carries a pinned auto-merge ref when `carry = true` and drops it when `carry = false`. -/
theorem retire_merge_ref_handling (pm : Params) (x : Ic) (hop : x.op = 0)
    (hatt : x.att = 2 ∨ x.att = 3) (hpass : x.passes < pm "maxPasses")
    (ham : x.autoMerge = true) (hmr : x.mergeRef = 1) :
    step M pm (enc x) ⟨"retire", [boolV true, boolV false]⟩ =
      some (enc { x with att := 4, rel := false, passes := x.passes + 1, lastMoved := false, mergeRef := 2 }) ∧
    step M pm (enc x) ⟨"retire", [boolV false, boolV true]⟩ =
      some (enc { x with att := 4, rel := false, passes := x.passes + 1, lastMoved := true, mergeRef := 0 }) ∧
    step M pm (enc x) ⟨"retire", [boolV false, boolV false]⟩ =
      some (enc { x with att := 4, rel := false, passes := x.passes + 1, lastMoved := false, mergeRef := 0 }) := by
  refine ⟨?_, ?_, ?_⟩ <;> rw [step_retire] <;> simp [hop, hatt, hpass, ham, hmr]

/-- `cleanupDone` is idempotent on `cleaned` and always leaves `mergeRef = absent`. -/
theorem cleanupDone_idempotent (pm : Params) (x : Ic) (hc : x.op = 1 ∨ x.op = 2) :
    step M pm (enc x) ⟨"cleanupDone", []⟩ = some (enc { x with op := 2, rel := false, mergeRef := 0 }) := by
  rw [step_cleanupDone]; simp [hc]

/-! ## Non-empty reachability witnesses -/

private def sampleParams : Params := fun _ => 2

private theorem reach_step {pm : Params} {s s' : State} {e : Event}
    (hr : Reachable M pm s) (hs : step M pm s e = some s') : Reachable M pm s' :=
  .step e hr hs

theorem witness_contained_reaches_cleaned :
    Reachable M sampleParams (enc ⟨2, 2, false, 1, 0, true, false, 0, false, false⟩) := by
  have h0 : Reachable M sampleParams (enc ⟨0, 0, false, 0, 0, false, false, 0, false, false⟩) := .init
  have h1 := reach_step h0 (by rw [step_prepare]; simp [sampleParams] :
    step M sampleParams _ ⟨"prepare", [boolV true, boolV false, boolV false]⟩ =
      some (enc ⟨0, 1, false, 1, 0, true, false, 0, false, false⟩))
  have h2 := reach_step h1 (by rw [step_claim sampleParams _ (by decide)]; simp :
    step M sampleParams _ ⟨"claim", [boolV true]⟩ =
      some (enc ⟨0, 2, false, 1, 0, true, false, 0, false, false⟩))
  have h3 := reach_step h2 (by rw [step_confirmOk]; simp :
    step M sampleParams _ ⟨"confirmOk", []⟩ =
      some (enc ⟨1, 2, false, 1, 0, true, false, 0, false, false⟩))
  exact reach_step h3 (by rw [step_cleanupDone]; simp)

theorem witness_automerge_push_confirm_cleaned :
    Reachable M sampleParams (enc ⟨2, 3, false, 1, 0, false, true, 0, false, false⟩) := by
  have h0 : Reachable M sampleParams (enc ⟨0, 0, false, 0, 0, false, false, 0, false, false⟩) := .init
  have h1 := reach_step h0 (by rw [step_prepare]; simp [sampleParams] :
    step M sampleParams _ ⟨"prepare", [boolV false, boolV true, boolV false]⟩ =
      some (enc ⟨0, 1, false, 1, 0, false, true, 1, false, false⟩))
  have h2 := reach_step h1 (by rw [step_claim sampleParams _ (by decide)]; simp :
    step M sampleParams _ ⟨"claim", [boolV true]⟩ =
      some (enc ⟨0, 2, false, 1, 0, false, true, 1, false, false⟩))
  have h3 := reach_step h2 (by rw [step_enterPushing]; simp :
    step M sampleParams _ ⟨"enterPushing", []⟩ =
      some (enc ⟨0, 3, false, 1, 0, false, true, 1, false, false⟩))
  have h4 := reach_step h3 (by rw [step_confirmOk]; simp :
    step M sampleParams _ ⟨"confirmOk", []⟩ =
      some (enc ⟨1, 3, false, 1, 0, false, true, 1, false, false⟩))
  exact reach_step h4 (by rw [step_cleanupDone]; simp)

theorem witness_claim_fail_carry_adopt :
    Reachable M sampleParams (enc ⟨0, 2, false, 2, 0, false, true, 1, false, false⟩) := by
  have h0 : Reachable M sampleParams (enc ⟨0, 0, false, 0, 0, false, false, 0, false, false⟩) := .init
  have h1 := reach_step h0 (by rw [step_prepare]; simp [sampleParams] :
    step M sampleParams _ ⟨"prepare", [boolV false, boolV true, boolV false]⟩ =
      some (enc ⟨0, 1, false, 1, 0, false, true, 1, false, false⟩))
  have h2 := reach_step h1 (by rw [step_claim sampleParams _ (by decide)]; simp :
    step M sampleParams _ ⟨"claim", [boolV false]⟩ =
      some (enc ⟨0, 5, false, 1, 0, false, true, 2, false, false⟩))
  have h3 := reach_step h2 (by rw [step_prepare]; simp [sampleParams] :
    step M sampleParams _ ⟨"prepare", [boolV false, boolV true, boolV true]⟩ =
      some (enc ⟨0, 1, false, 2, 0, false, true, 1, false, false⟩))
  exact reach_step h3 (by rw [step_claim sampleParams _ (by decide) true]; simp)

theorem witness_release_failed_preserves_phase :
    Reachable M sampleParams (enc ⟨0, 3, false, 1, 0, false, true, 1, false, false⟩) := by
  have h0 : Reachable M sampleParams (enc ⟨0, 0, false, 0, 0, false, false, 0, false, false⟩) := .init
  have h1 := reach_step h0 (by rw [step_prepare]; simp [sampleParams] :
    step M sampleParams _ ⟨"prepare", [boolV false, boolV true, boolV false]⟩ =
      some (enc ⟨0, 1, false, 1, 0, false, true, 1, false, false⟩))
  have h2 := reach_step h1 (by rw [step_claim sampleParams _ (by decide)]; simp :
    step M sampleParams _ ⟨"claim", [boolV true]⟩ =
      some (enc ⟨0, 2, false, 1, 0, false, true, 1, false, false⟩))
  have h3 := reach_step h2 (by rw [step_enterPushing]; simp :
    step M sampleParams _ ⟨"enterPushing", []⟩ =
      some (enc ⟨0, 3, false, 1, 0, false, true, 1, false, false⟩))
  have h4 := reach_step h3 (by rw [step_startRelease]; simp :
    step M sampleParams _ ⟨"startRelease", []⟩ =
      some (enc ⟨0, 3, true, 1, 0, false, true, 1, false, false⟩))
  exact reach_step h4 (by rw [step_releaseFailed]; simp)

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``reachable_not_contained_automerge,
  ``reachable_releasing_active,
  ``reachable_cleaned_no_merge_ref,
  ``reachable_pinned_valid,
  ``prepare_contained_automerge_refused,
  ``prepare_adopt_requires_carried_automerge,
  ``prepTargetMoved_budget_refused,
  ``confirmOk_refused_while_releasing,
  ``releaseFailed_preserves_phase,
  ``claim_failure_carries_pinned_across_active_phases,
  ``claimRefresh_second_refused,
  ``retire_merge_ref_handling,
  ``cleanupDone_idempotent,
  ``witness_contained_reaches_cleaned,
  ``witness_automerge_push_confirm_cleaned,
  ``witness_claim_fail_carry_adopt,
  ``witness_release_failed_preserves_phase
]

end KanderFormal.Proofs.IntegrationClient
