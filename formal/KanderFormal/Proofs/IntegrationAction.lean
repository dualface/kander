import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.IntegrationAction

namespace KanderFormal.Proofs.IntegrationAction

open KanderFormal KanderFormal.Machines.IntegrationAction KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := integrationActionMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Ia where
  status : Nat
  kind : Nat
  obsCount : Nat
  callId : Nat
  deriving DecidableEq, Repr

def enc (x : Ia) : State :=
  [("status", enumV x.status), ("kind", enumV x.kind), ("obsCount", natV x.obsCount),
   ("callId", natV x.callId)]

theorem enc_inj {x y : Ia} (h : enc x = enc y) : x = y := by
  prove_enc_inj enc

theorem shape {pm : Params} {s : State} (h : M.StateConforms pm s) :
    ∃ x, s = enc x ∧ x.status < 4 ∧ x.kind < 3 ∧
      x.obsCount ≤ pm "maxObs" ∧ x.callId ≤ pm "maxCalls" := by
  prove_shape

theorem step_observeConfirmMove (pm : Params) (x : Ia) (contains execMatch : Bool) :
    step M pm (enc x) ⟨"observeConfirmMove", [boolV contains, boolV execMatch]⟩ =
      if (x.status = 0 ∨ x.status = 3) ∧ x.obsCount + 1 < pm "maxObs" ∧
          contains = true ∧ execMatch = true then
        some (enc { x with obsCount := x.obsCount + 1 })
      else none := by
  kander_step_simp [enc]
  ite_close

theorem step_stageCall (pm : Params) (x : Ia) (kd : Nat) (execMatch contains targetStable : Bool) :
    step M pm (enc x) ⟨"stageCall", [enumV kd, boolV execMatch, boolV contains, boolV targetStable]⟩ =
      if kd < 3 ∧ (x.status = 0 ∨ x.status = 3) ∧ x.callId < pm "maxCalls" ∧ execMatch = true ∧
          (kd ≠ 1 ∨ (contains = true ∧ targetStable = true)) then
        some (enc { x with status := 1, kind := kd, obsCount := 0, callId := x.callId + 1 })
      else none := by
  kander_step_simp [enc]
  ite_close

theorem step_sendSucceeded (pm : Params) (x : Ia) :
    step M pm (enc x) ⟨"sendSucceeded", []⟩ =
      if x.status = 1 then some (enc { x with status := 2 }) else none := by
  kander_step_simp [enc]

theorem step_sendKnownFailure (pm : Params) (x : Ia) :
    step M pm (enc x) ⟨"sendKnownFailure", []⟩ =
      if x.status = 1 then some (enc { x with status := 3 }) else none := by
  kander_step_simp [enc]

theorem step_sendUncertain (pm : Params) (x : Ia) :
    step M pm (enc x) ⟨"sendUncertain", []⟩ =
      if x.status = 1 then some (enc x) else none := by
  kander_step_simp [enc]

theorem step_replaySucceeded (pm : Params) (x : Ia) :
    step M pm (enc x) ⟨"replaySucceeded", []⟩ =
      if x.status = 2 then some (enc x) else none := by
  kander_step_simp [enc]

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = observeConfirmMoveEvent ∨ ev = stageCallEvent ∨ ev = sendSucceededEvent ∨
      ev = sendKnownFailureEvent ∨ ev = sendUncertainEvent ∨ ev = replaySucceededEvent := by
  simpa [integrationActionMachine] using h

theorem accepted_cases {pm : Params} {s s' : State} {e : Event} (h : step M pm s e = some s') :
    (∃ c em, e = ⟨"observeConfirmMove", [boolV c, boolV em]⟩) ∨
      (∃ kd em c ts, e = ⟨"stageCall", [enumV kd, boolV em, boolV c, boolV ts]⟩ ∧ kd < 3) ∨
      e = ⟨"sendSucceeded", []⟩ ∨
      e = ⟨"sendKnownFailure", []⟩ ∨
      e = ⟨"sendUncertain", []⟩ ∨
      e = ⟨"replaySucceeded", []⟩ := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

structure Props (x : Ia) : Prop where
  pendingZeroObs : x.status = 1 → x.obsCount = 0
  succeededZeroObs : x.status = 2 → x.obsCount = 0
  idleZeroKey : x.status = 0 → x.callId = 0
  stagedHasKey : x.status ≠ 0 → x.callId > 0

def Inv (pm : Params) (s : State) : Prop :=
  M.StateConforms pm s ∧ ∀ x, s = enc x → Props x

theorem init (pm : Params) : Inv pm (initial M pm) := by
  refine ⟨initial_conforms wellTyped pm, fun x hx => ?_⟩
  have : x = ⟨0, 0, 0, 0⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  props_close

theorem step_inv (pm : Params) (s s' : State) (e : Event) (h : Inv pm s)
    (hs : step M pm s e = some s') : Inv pm s' := by
  refine ⟨step_preserves_conforms h.1 hs, ?_⟩
  obtain ⟨x, rfl, -, -, -, -⟩ := shape h.1
  obtain ⟨P1, P2, P3, P4⟩ := h.2 x rfl
  intro y hy; subst hy
  rcases accepted_cases hs with ⟨c, em, rfl⟩ | ⟨kd, em, c, ts, rfl, _⟩ | rfl | rfl | rfl | rfl
  · unpack_step step_observeConfirmMove at hs with hg; props_close
  · unpack_step step_stageCall at hs with hg; props_close
  · unpack_step step_sendSucceeded at hs with hg; props_close
  · unpack_step step_sendKnownFailure at hs with hg; props_close
  · unpack_step step_sendUncertain at hs with hg; props_close
  · unpack_step step_replaySucceeded at hs with hg; props_close

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {pm : Params} {s : State} (h : Reachable M pm s) : Inv pm s :=
  cert.reachable h

theorem sendUncertain_preserves_pending (pm : Params) (x : Ia) (hp : x.status = 1) :
    step M pm (enc x) ⟨"sendUncertain", []⟩ = some (enc x) ∧
    (∀ y, step M pm (enc x) ⟨"sendUncertain", []⟩ = some (enc y) →
      y.status = 1 ∧ y.kind = x.kind ∧ y.callId = x.callId) := by
  have hst : step M pm (enc x) ⟨"sendUncertain", []⟩ = some (enc x) := by
    rw [step_sendUncertain]; simp [hp]
  refine ⟨hst, fun y hy => ?_⟩
  rw [hst] at hy
  obtain rfl := enc_inj (Option.some.inj hy).symm
  exact ⟨hp, rfl, rfl⟩

theorem pending_preserves_callId {pm : Params} {x y : Ia} {e : Event}
    (hp : x.status = 1) (h : step M pm (enc x) e = some (enc y)) :
    y.callId = x.callId := by
  rcases accepted_cases h with ⟨c, em, rfl⟩ | ⟨kd, em, c, ts, rfl, _⟩ | rfl | rfl | rfl | rfl
  · rw [step_observeConfirmMove] at h; simp [hp] at h
  · rw [step_stageCall] at h; simp [hp] at h
  · rw [step_sendSucceeded] at h; simp [hp] at h; cases enc_inj h; rfl
  · rw [step_sendKnownFailure] at h; simp [hp] at h; cases enc_inj h; rfl
  · rw [step_sendUncertain] at h; simp [hp] at h; cases enc_inj h; rfl
  · rw [step_replaySucceeded] at h; simp [hp] at h

theorem succeeded_immutable {pm : Params} {x : Ia} {s' : State} {e : Event}
    (hs : x.status = 2) (h : step M pm (enc x) e = some s') : s' = enc x := by
  rcases accepted_cases h with ⟨c, em, rfl⟩ | ⟨kd, em, c, ts, rfl, _⟩ | rfl | rfl | rfl | rfl
  · rw [step_observeConfirmMove] at h; simp [hs] at h
  · rw [step_stageCall] at h; simp [hs] at h
  · rw [step_sendSucceeded] at h; simp [hs] at h
  · rw [step_sendKnownFailure] at h; simp [hs] at h
  · rw [step_sendUncertain] at h; simp [hs] at h
  · rw [step_replaySucceeded] at h; simp [hs] at h; exact h.symm

theorem sendKnownFailure_allows_restage (pm : Params) (x : Ia) (hp : x.status = 1)
    (kd : Nat) (hkd : kd < 3) (hRoom : x.callId < pm "maxCalls") :
    step M pm (enc x) ⟨"sendKnownFailure", []⟩ = some (enc { x with status := 3 }) ∧
    step M pm (enc { x with status := 3 })
      ⟨"stageCall", [enumV kd, boolV true, boolV true, boolV true]⟩ =
      some (enc ⟨1, kd, 0, x.callId + 1⟩) :=
  ⟨by rw [step_sendKnownFailure]; simp [hp], by rw [step_stageCall]; simp [hkd, hRoom]⟩

theorem stageCall_confirm_refused (pm : Params) (x : Ia) (em c ts : Bool)
    (h : em = false ∨ c = false ∨ ts = false) :
    step M pm (enc x) ⟨"stageCall", [enumV 1, boolV em, boolV c, boolV ts]⟩ = none := by
  rw [step_stageCall]
  exact ite_none fun hg => by rcases h with h | h | h <;> simp_all

theorem observeConfirmMove_refused (pm : Params) (x : Ia) (c em : Bool)
    (h : ¬(x.obsCount + 1 < pm "maxObs") ∨ c = false ∨ em = false) :
    step M pm (enc x) ⟨"observeConfirmMove", [boolV c, boolV em]⟩ = none := by
  rw [step_observeConfirmMove]
  exact ite_none fun hg => by rcases h with h | h | h <;> simp_all

private def sampleParams : Params := fun _ => 3

private theorem reach_step {pm : Params} {s s' : State} {e : Event}
    (hr : Reachable M pm s) (hs : step M pm s e = some s') : Reachable M pm s' :=
  .step e hr hs

theorem witness_uncertain_then_succeed_replay :
    Reachable M sampleParams (enc ⟨2, 1, 0, 1⟩) := by
  have h0 : Reachable M sampleParams (enc ⟨0, 0, 0, 0⟩) := .init
  have h1 := reach_step h0 (by rw [step_stageCall]; simp [sampleParams] :
    step M sampleParams _ ⟨"stageCall", [enumV 1, boolV true, boolV true, boolV true]⟩ =
      some (enc ⟨1, 1, 0, 1⟩))
  have h2 := reach_step h1 (by rw [step_sendUncertain]; simp :
    step M sampleParams _ ⟨"sendUncertain", []⟩ = some (enc ⟨1, 1, 0, 1⟩))
  have h3 := reach_step h2 (by rw [step_sendSucceeded]; simp :
    step M sampleParams _ ⟨"sendSucceeded", []⟩ = some (enc ⟨2, 1, 0, 1⟩))
  exact reach_step h3 (by rw [step_replaySucceeded]; simp)

theorem witness_known_failure_restage :
    Reachable M sampleParams (enc ⟨2, 1, 0, 2⟩) := by
  have h0 : Reachable M sampleParams (enc ⟨0, 0, 0, 0⟩) := .init
  have h1 := reach_step h0 (by rw [step_stageCall]; simp [sampleParams] :
    step M sampleParams _ ⟨"stageCall", [enumV 0, boolV true, boolV false, boolV false]⟩ =
      some (enc ⟨1, 0, 0, 1⟩))
  have h2 := reach_step h1 (by rw [step_sendKnownFailure]; simp :
    step M sampleParams _ ⟨"sendKnownFailure", []⟩ = some (enc ⟨3, 0, 0, 1⟩))
  have h3 := reach_step h2 (by rw [step_stageCall]; simp [sampleParams] :
    step M sampleParams _ ⟨"stageCall", [enumV 1, boolV true, boolV true, boolV true]⟩ =
      some (enc ⟨1, 1, 0, 2⟩))
  exact reach_step h3 (by rw [step_sendSucceeded]; simp)

theorem witness_confirm_reobserve_exhausts_budget :
    Reachable M sampleParams (enc ⟨0, 0, 2, 0⟩) ∧
    step M sampleParams (enc ⟨0, 0, 2, 0⟩) ⟨"observeConfirmMove", [boolV true, boolV true]⟩ = none := by
  have h0 : Reachable M sampleParams (enc ⟨0, 0, 0, 0⟩) := .init
  have h1 := reach_step h0 (by rw [step_observeConfirmMove]; simp [sampleParams] :
    step M sampleParams _ ⟨"observeConfirmMove", [boolV true, boolV true]⟩ = some (enc ⟨0, 0, 1, 0⟩))
  have h2 := reach_step h1 (by rw [step_observeConfirmMove]; simp [sampleParams] :
    step M sampleParams _ ⟨"observeConfirmMove", [boolV true, boolV true]⟩ = some (enc ⟨0, 0, 2, 0⟩))
  exact ⟨h2, by rw [step_observeConfirmMove]; simp [sampleParams]⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``sendUncertain_preserves_pending,
  ``pending_preserves_callId,
  ``succeeded_immutable,
  ``sendKnownFailure_allows_restage,
  ``stageCall_confirm_refused,
  ``observeConfirmMove_refused,
  ``witness_uncertain_then_succeed_replay,
  ``witness_known_failure_restage,
  ``witness_confirm_reobserve_exhausts_budget
]

end KanderFormal.Proofs.IntegrationAction
