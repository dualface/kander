import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.IntegrationClient

namespace KanderFormal.Proofs.IntegrationClient

open KanderFormal KanderFormal.Machines.IntegrationClient KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := integrationClientMachine

theorem wellTyped : M.wellTyped = true := by decide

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
  prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.op < 3 ∧ x.att < 6 ∧ x.attempts ≤ p "maxAttempts" ∧
      x.passes ≤ p "maxPasses" ∧ x.mergeRef < 3 := by
  prove_shape

theorem step_prepare (pm : Params) (x : Ic) (ct am adopt : Bool) :
    step M pm (enc x) ⟨"prepare", [boolV ct, boolV am, boolV adopt]⟩ =
      if x.op = 0 ∧ (x.att = 0 ∨ x.att = 4 ∨ x.att = 5) ∧ x.attempts < pm "maxAttempts" ∧
          x.passes < pm "maxPasses" ∧ ¬(ct = true ∧ am = true) ∧
          (adopt = false ∨ (x.mergeRef = 2 ∧ am = true)) then
        some (enc { x with
          att := 1, rel := false, attempts := x.attempts + 1,
          contained := ct, autoMerge := am, mergeRef := if am then 1 else 0, lastMoved := false })
      else none := by
  cases am <;> kander_step_simp [enc] <;> ite_close

theorem step_prepTargetMoved (pm : Params) (x : Ic) :
    step M pm (enc x) ⟨"prepTargetMoved", []⟩ =
      if x.op = 0 ∧ (x.att = 0 ∨ x.att = 4 ∨ x.att = 5) ∧ x.attempts < pm "maxAttempts" ∧
          x.passes < pm "maxPasses" then
        some (enc { x with mergeRef := 0, lastMoved := true, passes := x.passes + 1 })
      else none := by
  kander_step_simp [enc]
  ite_close

theorem step_claim (pm : Params) (x : Ic) (hmr : x.mergeRef < 3) (ok : Bool) :
    step M pm (enc x) ⟨"claim", [boolV ok]⟩ =
      if x.op = 0 ∧ ((ok = true ∧ x.att = 1) ∨ (ok = false ∧ (x.att = 1 ∨ x.att = 2 ∨ x.att = 3))) then
        some (enc { x with
          att := if ok then 2 else 5,
          rel := false,
          mergeRef := if ok then x.mergeRef else if x.autoMerge && decide (x.mergeRef = 1) then 2 else 0 })
      else none := by
  cases ok
  · kander_step_simp [enc, hmr]
    cases x.autoMerge <;> by_cases h1 : x.mergeRef = 1 <;> simp [h1]
  · kander_step_simp [enc, hmr]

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
  cases ok
  · kander_step_simp [enc, hmr]
    cases x.autoMerge <;> by_cases h1 : x.mergeRef = 1 <;> simp [h1]
  · kander_step_simp [enc, hmr]
    ite_close

theorem step_enterPushing (pm : Params) (x : Ic) :
    step M pm (enc x) ⟨"enterPushing", []⟩ =
      if x.op = 0 ∧ x.att = 2 ∧ x.contained = false then
        some (enc { x with att := 3 })
      else none := by
  kander_step_simp [enc]

theorem step_startRelease (pm : Params) (x : Ic) :
    step M pm (enc x) ⟨"startRelease", []⟩ =
      if x.op = 0 ∧ (x.att = 2 ∨ x.att = 3) ∧ x.rel = false then
        some (enc { x with rel := true })
      else none := by
  kander_step_simp [enc]

theorem step_releaseFailed (pm : Params) (x : Ic) :
    step M pm (enc x) ⟨"releaseFailed", []⟩ =
      if x.op = 0 ∧ x.rel = true then
        some (enc { x with rel := false })
      else none := by
  kander_step_simp [enc]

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
  kander_step_simp [enc]
  cases x.autoMerge <;> by_cases h1 : x.mergeRef = 1 <;> cases carry <;> simp [h1] <;> ite_close

theorem step_confirmOk (pm : Params) (x : Ic) :
    step M pm (enc x) ⟨"confirmOk", []⟩ =
      if x.op = 0 ∧ x.rel = false ∧ ((x.att = 2 ∧ x.contained = true) ∨ x.att = 3) then
        some (enc { x with op := 1 })
      else none := by
  kander_step_simp [enc]

theorem step_recoverIntegrated (pm : Params) (x : Ic) :
    step M pm (enc x) ⟨"recoverIntegrated", []⟩ =
      if x.op = 0 ∧ x.attempts > 0 then
        some (enc { x with op := 1, rel := false })
      else none := by
  kander_step_simp [enc]

theorem step_cleanupDone (pm : Params) (x : Ic) :
    step M pm (enc x) ⟨"cleanupDone", []⟩ =
      if x.op = 1 ∨ x.op = 2 then
        some (enc { x with op := 2, rel := false, mergeRef := 0 })
      else none := by
  kander_step_simp [enc]

theorem step_newInvocation (pm : Params) (x : Ic) :
    step M pm (enc x) ⟨"newInvocation", []⟩ =
      some (enc { x with passes := 0, refreshed := false, lastMoved := false }) := by
  kander_step_simp [enc]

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
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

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
  refine ⟨initial_conforms wellTyped pm, fun x hx => ?_⟩
  have : x = ⟨0, 0, false, 0, 0, false, false, 0, false, false⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  props_close

theorem step_inv (pm : Params) (s s' : State) (e : Event) (h : Inv pm s)
    (hs : step M pm s e = some s') : Inv pm s' := by
  refine ⟨step_preserves_conforms h.1 hs, ?_⟩
  obtain ⟨x, rfl, -, -, -, -, hmr⟩ := shape h.1
  obtain ⟨P1, P2, P3, P4, P5, P6, P7⟩ := h.2 x rfl
  intro y hy; subst hy
  rcases accepted_cases hs with ⟨ct, am, ad, rfl⟩ | rfl | ⟨ok, rfl⟩ | ⟨ok, rfl⟩ | rfl | rfl |
      rfl | ⟨ca, mo, rfl⟩ | rfl | rfl | rfl | rfl
  · unpack_step step_prepare at hs with hg
    cases am <;> props_close
  · unpack_step step_prepTargetMoved at hs with hg; props_close
  · unpack_step step_claim pm x hmr at hs with hg
    cases ok
    · have : x.attempts > 0 := by rcases hg.2 with ⟨_, h1⟩ | ⟨_, h1 | h2 | h3⟩ <;> exact P6 (by omega)
      cases ham : x.autoMerge <;> by_cases h1 : x.mergeRef = 1 <;> props_close
    · have : x.attempts > 0 := by
        rcases hg.2 with ⟨_, h1⟩ | ⟨h2, _⟩
        · exact P6 (by omega)
        · cases h2
      props_close
  · unpack_step step_claimRefresh pm x hmr at hs with hg
    cases ok
    · have : x.attempts > 0 := by rcases hg.2.2 with ⟨_, h1⟩ | ⟨_, h1 | h2 | h3⟩ <;> exact P6 (by omega)
      cases ham : x.autoMerge <;> by_cases h1 : x.mergeRef = 1 <;> props_close
    · props_close
  · unpack_step step_enterPushing at hs with hg; props_close
  · unpack_step step_startRelease at hs with hg; props_close
  · unpack_step step_releaseFailed at hs with hg; props_close
  · unpack_step step_retire at hs with hg
    have : x.attempts > 0 := by rcases hg.2.1 with h2 | h3 <;> exact P6 (by omega)
    cases ham : x.autoMerge <;> by_cases h1 : x.mergeRef = 1 <;> cases ca <;> props_close
  · unpack_step step_confirmOk at hs with hg
    have : x.attempts > 0 := by rcases hg.2.2 with ⟨h2, _⟩ | h3 <;> exact P6 (by omega)
    props_close
  · unpack_step step_recoverIntegrated at hs with hg; props_close
  · unpack_step step_cleanupDone at hs with hg
    have : x.attempts > 0 := by rcases hg with h1 | h2 <;> exact P7 (by omega)
    props_close
  · rw [step_newInvocation] at hs; obtain rfl := enc_inj (Option.some.inj hs).symm; props_close

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {pm : Params} {s : State} (h : Reachable M pm s) : Inv pm s :=
  cert.reachable h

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

theorem prepare_contained_automerge_refused (pm : Params) (x : Ic) (adopt : Bool) :
    step M pm (enc x) ⟨"prepare", [boolV true, boolV true, boolV adopt]⟩ = none := by
  rw [step_prepare]; simp

theorem prepare_adopt_requires_carried_automerge (pm : Params) (x : Ic) (ct am : Bool)
    (h : x.mergeRef ≠ 2 ∨ am = false) :
    step M pm (enc x) ⟨"prepare", [boolV ct, boolV am, boolV true]⟩ = none := by
  rw [step_prepare]
  exact ite_none fun hg => by
    rcases hg.2.2.2.2.2 with h1 | ⟨h2, h3⟩
    · cases h1
    · rcases h with h | h <;> simp_all

theorem prepTargetMoved_budget_refused (pm : Params) (x : Ic)
    (h : ¬(x.attempts < pm "maxAttempts") ∨ ¬(x.passes < pm "maxPasses")) :
    step M pm (enc x) ⟨"prepTargetMoved", []⟩ = none := by
  rw [step_prepTargetMoved]
  exact ite_none fun hg => by
    rcases h with h | h
    · exact h hg.2.2.1
    · exact h hg.2.2.2

theorem confirmOk_refused_while_releasing (pm : Params) (x : Ic) (hr : x.rel = true) :
    step M pm (enc x) ⟨"confirmOk", []⟩ = none := by
  rw [step_confirmOk]; simp [hr]

theorem releaseFailed_preserves_phase (pm : Params) (x : Ic) (hop : x.op = 0) (hr : x.rel = true) :
    step M pm (enc x) ⟨"releaseFailed", []⟩ = some (enc { x with rel := false }) := by
  rw [step_releaseFailed]; simp [hop, hr]

theorem claim_failure_carries_pinned_across_active_phases (pm : Params) (x : Ic)
    (hop : x.op = 0) (hatt : x.att = 1 ∨ x.att = 2 ∨ x.att = 3) (ham : x.autoMerge = true)
    (hmr : x.mergeRef = 1) :
    step M pm (enc x) ⟨"claim", [boolV false]⟩ =
      some (enc { x with att := 5, rel := false, mergeRef := 2 }) ∧
    (x.refreshed = false →
      step M pm (enc x) ⟨"claimRefresh", [boolV false]⟩ =
        some (enc { x with refreshed := true, att := 5, rel := false, mergeRef := 2 })) :=
  ⟨by rw [step_claim pm x (by omega)]; simp [hop, hatt, ham, hmr],
   fun hrf => by rw [step_claimRefresh pm x (by omega)]; simp [hop, hrf, hatt, ham, hmr]⟩

theorem claimRefresh_second_refused (pm : Params) (x : Ic) (hmr : x.mergeRef < 3)
    (hrf : x.refreshed = true) (ok : Bool) :
    step M pm (enc x) ⟨"claimRefresh", [boolV ok]⟩ = none := by
  rw [step_claimRefresh pm x hmr]; simp [hrf]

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

theorem cleanupDone_idempotent (pm : Params) (x : Ic) (hc : x.op = 1 ∨ x.op = 2) :
    step M pm (enc x) ⟨"cleanupDone", []⟩ = some (enc { x with op := 2, rel := false, mergeRef := 0 }) := by
  rw [step_cleanupDone]; simp [hc]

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
