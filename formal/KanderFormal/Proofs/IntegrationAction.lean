import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.IntegrationAction

/-!
Safety proofs, step lemmas, persisted call-key invariants, non-empty
reachability witnesses, and negative controls for `IntegrationAction`.
-/
namespace KanderFormal.Proofs.IntegrationAction

open KanderFormal KanderFormal.Machines.IntegrationAction KanderFormal.Proofs.Scalar

abbrev M := integrationActionMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- Explicit components of an `IntegrationAction` state.
`status`: 0 idle, 1 pending, 2 succeeded, 3 failed.
`kind`: 0 pushing, 1 confirm, 2 release.
`callId`: monotonic persisted idempotency key identity (`0` when never staged,
incremented only by `stageCall`, preserved across `sendUncertain`). -/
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
  obtain ⟨_, _, _, _⟩ := x
  obtain ⟨_, _, _, _⟩ := y
  simp [enc, enumV, natV] at h
  obtain ⟨rfl, rfl, rfl, rfl⟩ := h
  rfl

theorem shape {pm : Params} {s : State} (h : M.StateConforms pm s) :
    ∃ x, s = enc x ∧ x.status < 4 ∧ x.kind < 3 ∧
      x.obsCount ≤ pm "maxObs" ∧ x.callId ≤ pm "maxCalls" := by
  obtain ⟨hn, hc⟩ := h
  match s, hn with
  | [(_, v1), (_, v2), (_, v3), (_, v4)], hn =>
    simp [integrationActionMachine] at hn
    obtain ⟨rfl, rfl, rfl, rfl⟩ := hn
    obtain ⟨t1, ht1, c1⟩ := hc "status" v1 (by simp [lookup])
    obtain ⟨t2, ht2, c2⟩ := hc "kind" v2 (by simp [lookup])
    obtain ⟨t3, ht3, c3⟩ := hc "obsCount" v3 (by simp [lookup])
    obtain ⟨t4, ht4, c4⟩ := hc "callId" v4 (by simp [lookup])
    cases (rfl : M.fieldTy "status" = some (.scalar (.enum "callStatus"))).symm.trans ht1
    cases (rfl : M.fieldTy "kind" = some (.scalar (.enum "actionKind"))).symm.trans ht2
    cases (rfl : M.fieldTy "obsCount" = some (.scalar (.nat "maxObs"))).symm.trans ht3
    cases (rfl : M.fieldTy "callId" = some (.scalar (.nat "maxCalls"))).symm.trans ht4
    obtain ⟨st, rfl, hst⟩ := conforms_enum (rfl : M.enumSize "callStatus" = some 4) c1
    obtain ⟨kd, rfl, hkd⟩ := conforms_enum (rfl : M.enumSize "actionKind" = some 3) c2
    obtain ⟨oc, rfl, hoc⟩ := conforms_nat c3
    obtain ⟨ci, rfl, hci⟩ := conforms_nat c4
    exact ⟨⟨st, kd, oc, ci⟩, rfl, hst, hkd, hoc, hci⟩

theorem find_observeConfirmMove : M.findEvent "observeConfirmMove" = some observeConfirmMoveEvent := rfl
theorem find_stageCall : M.findEvent "stageCall" = some stageCallEvent := rfl
theorem find_sendSucceeded : M.findEvent "sendSucceeded" = some sendSucceededEvent := rfl
theorem find_sendKnownFailure : M.findEvent "sendKnownFailure" = some sendKnownFailureEvent := rfl
theorem find_sendUncertain : M.findEvent "sendUncertain" = some sendUncertainEvent := rfl
theorem find_replaySucceeded : M.findEvent "replaySucceeded" = some replaySucceededEvent := rfl

theorem size_status : M.enumSize "callStatus" = some 4 := rfl
theorem size_kind : M.enumSize "actionKind" = some 3 := rfl
theorem ctors_status : M.ctorsOf "callStatus" = some ["idle", "pending", "succeeded", "failed"] := rfl
theorem ctors_kind : M.ctorsOf "actionKind" = some ["pushing", "confirm", "release"] := rfl
theorem ty_status : M.fieldTy "status" = some (.scalar (.enum "callStatus")) := rfl
theorem ty_kind : M.fieldTy "kind" = some (.scalar (.enum "actionKind")) := rfl
theorem ty_obsCount : M.fieldTy "obsCount" = some (.scalar (.nat "maxObs")) := rfl
theorem ty_callId : M.fieldTy "callId" = some (.scalar (.nat "maxCalls")) := rfl

macro "ia_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, size_status, size_kind, ctors_status, ctors_kind,
      ty_status, ty_kind, ty_obsCount, ty_callId, lookup,
      stageable, statusIs, statusLit, kindLit, boolArg, kindArg,
      f, a, p, eq, ne, lt, add1, andE, orE, notE,
      bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, natAdd, boolAnd, boolOr, boolNot,
      indexOf, enumV, boolV, natV, evalAssigns, applyUpdates, enc,
      or_assoc, and_assoc, Bool.and_assoc, Bool.or_assoc, map_ite, ite_and_self,
      ite_ite_none, $ts,*])

macro "ia_close" : tactic =>
  `(tactic| ((try split) <;> (try split) <;> (first | rfl | (exfalso; simp_all; done) | (simp_all; done) | (exfalso; simp_all; omega))))

theorem step_observeConfirmMove (pm : Params) (x : Ia) (contains execMatch : Bool) :
    step M pm (enc x) ⟨"observeConfirmMove", [boolV contains, boolV execMatch]⟩ =
      if (x.status = 0 ∨ x.status = 3) ∧ x.obsCount + 1 < pm "maxObs" ∧
          contains = true ∧ execMatch = true then
        some (enc { x with obsCount := x.obsCount + 1 })
      else none := by
  by_cases hs : x.status = 0 ∨ x.status = 3
  · have hsa : (decide (x.status = 0) || decide (x.status = 3)) = true := by
      rcases hs with h | h <;> simp [h]
    by_cases h3 : x.obsCount + 1 < pm "maxObs"
    · have hle : x.obsCount + 1 ≤ pm "maxObs" := by omega
      cases contains <;> cases execMatch <;>
        ia_simp [find_observeConfirmMove, observeConfirmMoveEvent, hs, hsa, h3, hle] <;> ia_close
    · ia_simp [find_observeConfirmMove, observeConfirmMoveEvent, hs, hsa, h3] <;> ia_close
  · have hsa : (decide (x.status = 0) || decide (x.status = 3)) = false := by
      simp [not_or] at hs; simp [hs]
    ia_simp [find_observeConfirmMove, observeConfirmMoveEvent, hs, hsa] <;> ia_close

theorem step_stageCall (pm : Params) (x : Ia) (kd : Nat) (execMatch contains targetStable : Bool) :
    step M pm (enc x) ⟨"stageCall", [enumV kd, boolV execMatch, boolV contains, boolV targetStable]⟩ =
      if kd < 3 ∧ (x.status = 0 ∨ x.status = 3) ∧ x.callId < pm "maxCalls" ∧ execMatch = true ∧
          (kd ≠ 1 ∨ (contains = true ∧ targetStable = true)) then
        some (enc { x with status := 1, kind := kd, obsCount := 0, callId := x.callId + 1 })
      else none := by
  by_cases hk : kd < 3
  · by_cases hs : x.status = 0 ∨ x.status = 3
    · have hsa : (decide (x.status = 0) || decide (x.status = 3)) = true := by
        rcases hs with h | h <;> simp [h]
      by_cases hcid : x.callId < pm "maxCalls"
      · have hcidLe : x.callId + 1 ≤ pm "maxCalls" := by omega
        cases execMatch
        · ia_simp [find_stageCall, stageCallEvent, hk, hs, hsa, hcid, hcidLe] <;> ia_close
        · by_cases hkd1 : kd = 1
          · cases contains <;> cases targetStable <;>
              ia_simp [find_stageCall, stageCallEvent, hk, hs, hsa, hcid, hcidLe, hkd1] <;> ia_close
          · ia_simp [find_stageCall, stageCallEvent, hk, hs, hsa, hcid, hcidLe, hkd1] <;> ia_close
      · ia_simp [find_stageCall, stageCallEvent, hk, hs, hsa, hcid] <;> ia_close
    · have hsa : (decide (x.status = 0) || decide (x.status = 3)) = false := by
        simp [not_or] at hs; simp [hs]
      ia_simp [find_stageCall, stageCallEvent, hk, hs, hsa] <;> ia_close
  · ia_simp [find_stageCall, stageCallEvent, hk] <;> ia_close

theorem step_sendSucceeded (pm : Params) (x : Ia) :
    step M pm (enc x) ⟨"sendSucceeded", []⟩ =
      if x.status = 1 then some (enc { x with status := 2 }) else none := by
  by_cases h1 : x.status = 1 <;> ia_simp [find_sendSucceeded, sendSucceededEvent, h1] <;> ia_close

theorem step_sendKnownFailure (pm : Params) (x : Ia) :
    step M pm (enc x) ⟨"sendKnownFailure", []⟩ =
      if x.status = 1 then some (enc { x with status := 3 }) else none := by
  by_cases h1 : x.status = 1 <;> ia_simp [find_sendKnownFailure, sendKnownFailureEvent, h1] <;> ia_close

theorem step_sendUncertain (pm : Params) (x : Ia) :
    step M pm (enc x) ⟨"sendUncertain", []⟩ =
      if x.status = 1 then some (enc x) else none := by
  by_cases h1 : x.status = 1 <;> ia_simp [find_sendUncertain, sendUncertainEvent, h1] <;> ia_close

theorem step_replaySucceeded (pm : Params) (x : Ia) :
    step M pm (enc x) ⟨"replaySucceeded", []⟩ =
      if x.status = 2 then some (enc x) else none := by
  by_cases h2 : x.status = 2 <;> ia_simp [find_replaySucceeded, replaySucceededEvent, h2] <;> ia_close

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
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨bs, rfl, hl⟩ := args_bools (m := M) (p := pm)
      (by intro d hd; simp [observeConfirmMoveEvent, boolArg] at hd; rcases hd with rfl | rfl <;> rfl) hb
    match bs, hl with | [c, em], _ => exact .inl ⟨c, em, rfl⟩
  · obtain ⟨v1, vs1, _, rfl, c1, hb1, -⟩ := bindArgs_cons hb
    obtain ⟨kd, rfl, hkd⟩ := conforms_enum (rfl : M.enumSize "actionKind" = some 3) c1
    obtain ⟨bs, rfl, hl⟩ := args_bools (m := M) (p := pm)
      (by intro d hd; simp [boolArg] at hd; rcases hd with rfl | rfl | rfl <;> rfl) hb1
    match bs, hl with | [em, c, ts], _ => exact .inr (.inl ⟨kd, em, c, ts, rfl, hkd⟩)
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inl rfl))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inl rfl)))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inl rfl))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr rfl))))

/-! ## Safety invariant (`SafetyCert`) -/

structure Props (x : Ia) : Prop where
  pendingZeroObs : x.status = 1 → x.obsCount = 0
  succeededZeroObs : x.status = 2 → x.obsCount = 0
  idleZeroKey : x.status = 0 → x.callId = 0
  stagedHasKey : x.status ≠ 0 → x.callId > 0

def Inv (pm : Params) (s : State) : Prop :=
  M.StateConforms pm s ∧ ∀ x, s = enc x → Props x

theorem init (pm : Params) : Inv pm (initial M pm) := by
  refine ⟨initial_conforms wellTyped pm, ?_⟩
  intro x hx
  have heq : x = ⟨0, 0, 0, 0⟩ := enc_inj (hx.symm.trans rfl)
  subst heq
  exact ⟨by simp, by simp, fun _ => rfl, by simp⟩

theorem step_inv (pm : Params) (s s' : State) (e : Event) (h : Inv pm s)
    (hs : step M pm s e = some s') : Inv pm s' := by
  refine ⟨step_preserves_conforms h.1 hs, ?_⟩
  obtain ⟨x, rfl, -, -, -, -⟩ := shape h.1
  have px := h.2 x rfl
  intro y hy
  rcases accepted_cases hs with ⟨c, em, rfl⟩ | ⟨kd, em, c, ts, rfl, _⟩ | rfl | rfl | rfl | rfl
  · rw [step_observeConfirmMove] at hs; split at hs
    · rename_i hg; cases hs; have := enc_inj hy; subst this
      exact ⟨fun h1 => by simp at h1; rcases hg.1 with h0 | h3 <;> omega,
        fun h2 => by simp at h2; rcases hg.1 with h0 | h3 <;> omega,
        px.idleZeroKey, px.stagedHasKey⟩
    · cases hs
  · rw [step_stageCall] at hs; split at hs
    · cases hs; have := enc_inj hy; subst this
      exact ⟨fun _ => rfl, by simp, by simp, fun _ => by simp⟩
    · cases hs
  · rw [step_sendSucceeded] at hs; split at hs
    · rename_i hg; cases hs; have := enc_inj hy; subst this
      exact ⟨by simp, fun _ => px.pendingZeroObs hg, by simp, fun _ => px.stagedHasKey (by omega)⟩
    · cases hs
  · rw [step_sendKnownFailure] at hs; split at hs
    · rename_i hg; cases hs; have := enc_inj hy; subst this
      exact ⟨by simp, by simp, by simp, fun _ => px.stagedHasKey (by omega)⟩
    · cases hs
  · rw [step_sendUncertain] at hs; split at hs
    · cases hs; have := enc_inj hy; subst this; exact px
    · cases hs
  · rw [step_replaySucceeded] at hs; split at hs
    · cases hs; have := enc_inj hy; subst this; exact px
    · cases hs

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {pm : Params} {s : State} (h : Reachable M pm s) : Inv pm s :=
  cert.reachable h

/-! ## Slot idempotency, key preservation, immutability, and negative controls -/

/-- Uncertain transport errors preserve `pending`, `kind`, and the persisted
idempotency key identity `callId` unchanged. -/
theorem sendUncertain_preserves_pending (pm : Params) (x : Ia) (hp : x.status = 1) :
    step M pm (enc x) ⟨"sendUncertain", []⟩ = some (enc x) ∧
    (∀ y, step M pm (enc x) ⟨"sendUncertain", []⟩ = some (enc y) →
      y.status = 1 ∧ y.kind = x.kind ∧ y.callId = x.callId) := by
  have hst : step M pm (enc x) ⟨"sendUncertain", []⟩ = some (enc x) := by
    rw [step_sendUncertain]; simp [hp]
  refine ⟨hst, fun y hy => ?_⟩
  rw [hst] at hy
  have := enc_inj (Option.some.inj hy).symm
  subst this
  exact ⟨hp, rfl, rfl⟩

/-- Any non-idle reachable slot carries a positive persisted `callId`, and while
`status = pending`, every accepted event (`sendUncertain`, `sendSucceeded`,
`sendKnownFailure`) preserves `callId` unchanged. -/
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

/-- Once a call has succeeded (`status = 2`), no accepted event can mutate the state. -/
theorem succeeded_immutable {pm : Params} {x : Ia} {s' : State} {e : Event}
    (hs : x.status = 2) (h : step M pm (enc x) e = some s') : s' = enc x := by
  rcases accepted_cases h with ⟨c, em, rfl⟩ | ⟨kd, em, c, ts, rfl, _⟩ | rfl | rfl | rfl | rfl
  · rw [step_observeConfirmMove] at h; simp [hs] at h
  · rw [step_stageCall] at h; simp [hs] at h
  · rw [step_sendSucceeded] at h; simp [hs] at h
  · rw [step_sendKnownFailure] at h; simp [hs] at h
  · rw [step_sendUncertain] at h; simp [hs] at h
  · rw [step_replaySucceeded] at h; simp [hs] at h; exact h.symm

/-- A known refusal moves `pending` to `failed` preserving `callId`, and a subsequent
`stageCall` strictly advances `callId` to a fresh persisted key identity (`callId + 1`). -/
theorem sendKnownFailure_allows_restage (pm : Params) (x : Ia) (hp : x.status = 1)
    (kd : Nat) (hkd : kd < 3) (hRoom : x.callId < pm "maxCalls") :
    step M pm (enc x) ⟨"sendKnownFailure", []⟩ = some (enc { x with status := 3 }) ∧
    step M pm (enc { x with status := 3 })
      ⟨"stageCall", [enumV kd, boolV true, boolV true, boolV true]⟩ =
      some (enc ⟨1, kd, 0, x.callId + 1⟩) := by
  constructor
  · rw [step_sendKnownFailure]; simp [hp]
  · rw [step_stageCall]; simp [hkd, hRoom]

/-- Negative control: `confirm` staging refuses when `!contains`, `!targetStable`, or `!execMatch`. -/
theorem stageCall_confirm_refused (pm : Params) (x : Ia) (em c ts : Bool)
    (h : em = false ∨ c = false ∨ ts = false) :
    step M pm (enc x) ⟨"stageCall", [enumV 1, boolV em, boolV c, boolV ts]⟩ = none := by
  rw [step_stageCall]
  split
  · rename_i hg; exfalso; rcases h with h | h | h <;> simp_all
  · rfl

/-- Negative control: `observeConfirmMove` refuses when the observation budget is exhausted
(`obsCount + 1 ≥ maxObs`), or when `!contains` or `!execMatch`. -/
theorem observeConfirmMove_refused (pm : Params) (x : Ia) (c em : Bool)
    (h : ¬(x.obsCount + 1 < pm "maxObs") ∨ c = false ∨ em = false) :
    step M pm (enc x) ⟨"observeConfirmMove", [boolV c, boolV em]⟩ = none := by
  rw [step_observeConfirmMove]
  split
  · rename_i hg; exfalso; rcases h with h | h | h <;> simp_all
  · rfl

/-! ## Non-empty reachability witnesses -/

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
