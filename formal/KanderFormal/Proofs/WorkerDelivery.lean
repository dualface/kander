import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.WorkerDelivery

namespace KanderFormal.Proofs.WorkerDelivery

open KanderFormal KanderFormal.Machines.WorkerDelivery KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := workerDeliveryMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Wd where
  srv : Nat
  delivered : Bool
  stage : Nat
  typedCount : Nat
  deriving DecidableEq, Repr

def enc (x : Wd) : State :=
  [("srv", enumV x.srv), ("delivered", boolV x.delivered),
    ("stage", enumV x.stage), ("typedCount", natV x.typedCount)]

theorem enc_inj {x y : Wd} (h : enc x = enc y) : x = y := by
  prove_enc_inj enc

theorem shape {pm : Params} {s : State} (h : M.StateConforms pm s) :
    ∃ x, s = enc x ∧ x.srv < 7 ∧ x.stage < 5 ∧ x.typedCount ≤ pm "maxTyped" := by
  prove_shape

theorem step_seedLegacy (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"seedLegacy", []⟩ =
      if x.srv = 0 ∧ x.delivered = false ∧ x.stage = 0 ∧ x.typedCount = 0 then
        some (enc { x with srv := 2 })
      else none := by
  kander_step_simp [enc]

theorem step_reserve (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"reserve", []⟩ =
      if x.srv = 0 ∧ x.delivered = false ∧ x.stage = 0 then
        some (enc { x with srv := 1, stage := 1 })
      else none := by
  kander_step_simp [enc]

theorem step_resume (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"resume", []⟩ =
      if x.srv = 1 ∧ x.delivered = false ∧ x.stage = 0 then
        some (enc { x with stage := 1 })
      else none := by
  kander_step_simp [enc]

theorem step_recheckReject (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"recheckReject", []⟩ =
      if x.srv = 1 ∧ x.delivered = false ∧ x.stage = 1 then
        some (enc { x with srv := 5, stage := 0 })
      else none := by
  kander_step_simp [enc]

theorem step_abortBeforeMark (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"abortBeforeMark", []⟩ =
      if x.srv = 1 ∧ x.delivered = false ∧ x.stage = 1 then
        some (enc { x with stage := 0 })
      else none := by
  kander_step_simp [enc]

theorem step_markDelivered (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"markDelivered", []⟩ =
      if x.srv = 1 ∧ x.delivered = false ∧ x.stage = 1 then
        some (enc { x with delivered := true, stage := 2 })
      else none := by
  kander_step_simp [enc]

theorem step_typePrompt (pm : Params) (x : Wd) (ok : Bool) :
    step M pm (enc x) ⟨"typePrompt", [boolV ok]⟩ =
      if x.stage = 2 ∧ x.delivered = true ∧ x.typedCount < pm "maxTyped" then
        some (enc { x with typedCount := x.typedCount + 1, stage := if ok then 3 else 4 })
      else none := by
  cases ok <;> kander_step_simp [enc] <;> ite_close

theorem step_recordTyped (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"recordTyped", []⟩ =
      if x.stage = 3 ∧ x.srv = 1 then some (enc { x with srv := 3 }) else none := by
  kander_step_simp [enc]

theorem step_recordAck (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"recordAck", []⟩ =
      if x.stage = 3 ∧ (x.srv = 1 ∨ x.srv = 3) then some (enc { x with srv := 4, stage := 0 }) else none := by
  kander_step_simp [enc]

theorem step_rejectProposal (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"rejectProposal", []⟩ =
      if (x.srv = 0 ∨ x.srv = 1) ∧ x.delivered = false ∧ x.stage = 0 then
        some (enc { x with srv := 5 })
      else none := by
  kander_step_simp [enc]

theorem step_holderFinish (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"holderFinish", []⟩ =
      if x.srv ≠ 5 ∧ x.srv ≠ 6 then some (enc { x with srv := 6, stage := 0 }) else none := by
  kander_step_simp [enc]

theorem step_workerRestart (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"workerRestart", []⟩ = some (enc { x with stage := 0 }) := by
  kander_step_simp [enc]

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = seedLegacyEvent ∨ ev = reserveEvent ∨ ev = resumeEvent ∨ ev = recheckRejectEvent ∨
    ev = abortBeforeMarkEvent ∨ ev = markDeliveredEvent ∨ ev = typePromptEvent ∨
    ev = recordTypedEvent ∨ ev = recordAckEvent ∨ ev = rejectProposalEvent ∨
    ev = holderFinishEvent ∨ ev = workerRestartEvent := by
  simpa [workerDeliveryMachine] using h

private theorem accepted_cases {pm : Params} {s s' : State} {e : Event} (h : step M pm s e = some s') :
    e = ⟨"seedLegacy", []⟩ ∨ e = ⟨"reserve", []⟩ ∨ e = ⟨"resume", []⟩ ∨ e = ⟨"recheckReject", []⟩ ∨
    e = ⟨"abortBeforeMark", []⟩ ∨ e = ⟨"markDelivered", []⟩ ∨ (∃ ok, e = ⟨"typePrompt", [boolV ok]⟩) ∨
    e = ⟨"recordTyped", []⟩ ∨ e = ⟨"recordAck", []⟩ ∨ e = ⟨"rejectProposal", []⟩ ∨
    e = ⟨"holderFinish", []⟩ ∨ e = ⟨"workerRestart", []⟩ := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

theorem accepted_result {pm : Params} {x : Wd} {e : Event} {s' : State}
    (h : step M pm (enc x) e = some s') :
    (e = ⟨"seedLegacy", []⟩ ∧ x.srv = 0 ∧ x.delivered = false ∧ x.stage = 0 ∧ x.typedCount = 0 ∧ s' = enc { x with srv := 2 }) ∨
    (e = ⟨"reserve", []⟩ ∧ x.srv = 0 ∧ x.delivered = false ∧ x.stage = 0 ∧ s' = enc { x with srv := 1, stage := 1 }) ∨
    (e = ⟨"resume", []⟩ ∧ x.srv = 1 ∧ x.delivered = false ∧ x.stage = 0 ∧ s' = enc { x with stage := 1 }) ∨
    (e = ⟨"recheckReject", []⟩ ∧ x.srv = 1 ∧ x.delivered = false ∧ x.stage = 1 ∧ s' = enc { x with srv := 5, stage := 0 }) ∨
    (e = ⟨"abortBeforeMark", []⟩ ∧ x.srv = 1 ∧ x.delivered = false ∧ x.stage = 1 ∧ s' = enc { x with stage := 0 }) ∨
    (e = ⟨"markDelivered", []⟩ ∧ x.srv = 1 ∧ x.delivered = false ∧ x.stage = 1 ∧ s' = enc { x with delivered := true, stage := 2 }) ∨
    (∃ ok, e = ⟨"typePrompt", [boolV ok]⟩ ∧ x.stage = 2 ∧ x.delivered = true ∧ x.typedCount < pm "maxTyped" ∧
      s' = enc { x with typedCount := x.typedCount + 1, stage := if ok then 3 else 4 }) ∨
    (e = ⟨"recordTyped", []⟩ ∧ x.stage = 3 ∧ x.srv = 1 ∧ s' = enc { x with srv := 3 }) ∨
    (e = ⟨"recordAck", []⟩ ∧ x.stage = 3 ∧ (x.srv = 1 ∨ x.srv = 3) ∧ s' = enc { x with srv := 4, stage := 0 }) ∨
    (e = ⟨"rejectProposal", []⟩ ∧ (x.srv = 0 ∨ x.srv = 1) ∧ x.delivered = false ∧ x.stage = 0 ∧ s' = enc { x with srv := 5 }) ∨
    (e = ⟨"holderFinish", []⟩ ∧ x.srv ≠ 5 ∧ x.srv ≠ 6 ∧ s' = enc { x with srv := 6, stage := 0 }) ∨
    (e = ⟨"workerRestart", []⟩ ∧ s' = enc { x with stage := 0 }) := by
  rcases accepted_cases h with rfl | rfl | rfl | rfl | rfl | rfl | ⟨ok, rfl⟩ | rfl | rfl | rfl | rfl | rfl
  · rw [step_seedLegacy] at h; obtain ⟨⟨c1, c2, c3, c4⟩, rfl⟩ := ite_some_enc h; exact .inl ⟨rfl, c1, c2, c3, c4, rfl⟩
  · rw [step_reserve] at h; obtain ⟨⟨c1, c2, c3⟩, rfl⟩ := ite_some_enc h; exact .inr (.inl ⟨rfl, c1, c2, c3, rfl⟩)
  · rw [step_resume] at h; obtain ⟨⟨c1, c2, c3⟩, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inl ⟨rfl, c1, c2, c3, rfl⟩))
  · rw [step_recheckReject] at h; obtain ⟨⟨c1, c2, c3⟩, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inr (.inl ⟨rfl, c1, c2, c3, rfl⟩)))
  · rw [step_abortBeforeMark] at h; obtain ⟨⟨c1, c2, c3⟩, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inr (.inr (.inl ⟨rfl, c1, c2, c3, rfl⟩))))
  · rw [step_markDelivered] at h; obtain ⟨⟨c1, c2, c3⟩, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inr (.inr (.inr (.inl ⟨rfl, c1, c2, c3, rfl⟩)))))
  · rw [step_typePrompt] at h; obtain ⟨⟨c1, c2, c3⟩, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨ok, rfl, c1, c2, c3, rfl⟩))))))
  · rw [step_recordTyped] at h; obtain ⟨⟨c1, c2⟩, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨rfl, c1, c2, rfl⟩)))))))
  · rw [step_recordAck] at h; obtain ⟨⟨c1, c2⟩, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨rfl, c1, c2, rfl⟩))))))))
  · rw [step_rejectProposal] at h; obtain ⟨⟨c1, c2, c3⟩, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨rfl, c1, c2, c3, rfl⟩)))))))))
  · rw [step_holderFinish] at h; obtain ⟨⟨c1, c2⟩, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨rfl, c1, c2, rfl⟩))))))))))
  · rw [step_workerRestart] at h; cases h; exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr ⟨rfl, rfl⟩))))))))))

structure Props (x : Wd) : Prop where
  typedLeOne : x.typedCount ≤ 1
  typedImpliesDelivered : x.typedCount ≠ 0 → x.delivered = true
  markedInv : x.stage = 2 → x.delivered = true ∧ x.typedCount = 0 ∧ x.srv = 1
  promptedInv : (x.stage = 3 ∨ x.stage = 4) → x.delivered = true ∧ x.typedCount = 1
  legacyInv : x.srv = 2 → x.delivered = false ∧ x.stage = 0 ∧ x.typedCount = 0
  typedAckInv : (x.srv = 3 ∨ x.srv = 4) → x.delivered = true ∧ x.typedCount = 1
  rejectedInv : x.srv = 5 → x.delivered = false ∧ x.stage = 0 ∧ x.typedCount = 0

def Inv (pm : Params) (s : State) : Prop :=
  M.StateConforms pm s ∧ ∀ x, s = enc x → Props x

theorem init (pm : Params) : Inv pm (initial M pm) := by
  refine ⟨initial_conforms wellTyped pm, fun x hx => ?_⟩
  have : x = ⟨0, false, 0, 0⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  props_close

theorem step_inv (pm : Params) (s s' : State) (e : Event) (hi : Inv pm s)
    (h : KanderFormal.step M pm s e = some s') : Inv pm s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, -, -, -⟩ := shape hc
  obtain ⟨hLe, hTD, hMk, hPr, hLg, hTA, hRj⟩ := hp x rfl
  intro y hy
  rcases accepted_result h with
      ⟨-, c1, c2, c3, c4, rfl⟩ | ⟨-, c1, c2, c3, rfl⟩ | ⟨-, c1, c2, c3, rfl⟩ |
      ⟨-, c1, c2, c3, rfl⟩ | ⟨-, c1, c2, c3, rfl⟩ | ⟨-, c1, c2, c3, rfl⟩ |
      ⟨ok, -, c1, c2, c3, rfl⟩ | ⟨-, c1, c2, rfl⟩ | ⟨-, c1, c2, rfl⟩ |
      ⟨-, c1, c2, c3, rfl⟩ | ⟨-, c1, c2, rfl⟩ | ⟨-, rfl⟩ <;>
    obtain rfl := enc_inj hy
  · props_close
  · props_close
  · props_close
  · have htc0 : x.typedCount = 0 := Classical.byContradiction fun hne => by have := hTD hne; simp [c2] at this
    props_close
  · props_close
  · have htc0 : x.typedCount = 0 := Classical.byContradiction fun hne => by have := hTD hne; simp [c2] at this
    props_close
  · obtain ⟨_, htc0, hsrv1⟩ := hMk c1
    cases ok <;> props_close
  · obtain ⟨hdel, htc1⟩ := hPr (.inl c1)
    props_close
  · obtain ⟨hdel, htc1⟩ := hPr (.inl c1)
    props_close
  · have htc0 : x.typedCount = 0 := Classical.byContradiction fun hne => by have := hTD hne; simp [c2] at this
    props_close
  · props_close
  · props_close

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {pm : Params} {s : State} (h : Reachable M pm s) : Inv pm s := cert.reachable h

theorem typed_le_one {pm : Params} {x : Wd} (hr : Reachable M pm (enc x)) : x.typedCount ≤ 1 :=
  ((reachable_inv hr).2 x rfl).typedLeOne

theorem typed_implies_delivered {pm : Params} {x : Wd} (hr : Reachable M pm (enc x))
    (ht : x.typedCount = 1) : x.delivered = true :=
  ((reachable_inv hr).2 x rfl).typedImpliesDelivered (by omega)

theorem delivered_monotone_across_restart {pm : Params} {x y : Wd} {e : Event}
    (hd : x.delivered = true) (h : step M pm (enc x) e = some (enc y)) : y.delivered = true := by
  rcases accepted_result h with
      ⟨-, -, c2, -, -, hs⟩ | ⟨-, -, c2, -, hs⟩ | ⟨-, -, c2, -, hs⟩ | ⟨-, -, c2, -, hs⟩ |
      ⟨-, -, c2, -, hs⟩ | ⟨-, -, c2, -, hs⟩ | ⟨_, -, -, -, -, hs⟩ | ⟨-, -, -, hs⟩ |
      ⟨-, -, -, hs⟩ | ⟨-, -, c2, -, hs⟩ | ⟨-, -, -, hs⟩ | ⟨-, hs⟩
  all_goals first | (obtain rfl := enc_inj hs; exact hd) | (rw [hd] at c2; cases c2)

theorem legacy_never_resumed_or_typed {pm : Params} {x : Wd} (hr : Reachable M pm (enc x))
    (hleg : x.srv = 2) :
    x.typedCount = 0 ∧
    step M pm (enc x) ⟨"resume", []⟩ = none ∧
    step M pm (enc x) ⟨"markDelivered", []⟩ = none ∧
    (∀ ok, step M pm (enc x) ⟨"typePrompt", [boolV ok]⟩ = none) := by
  obtain ⟨_, hstg, htc0⟩ := ((reachable_inv hr).2 x rfl).legacyInv hleg
  exact ⟨htc0, by rw [step_resume]; simp [hleg], by rw [step_markDelivered]; simp [hleg],
    fun ok => by rw [step_typePrompt]; simp [hstg]⟩

theorem post_mark_restart_never_retypes {pm : Params} {x y : Wd} {e : Event}
    (hd : x.delivered = true) (hi : x.stage = 0)
    (h : step M pm (enc x) e = some (enc y)) :
    y.delivered = true ∧ y.stage = 0 ∧ y.typedCount = x.typedCount := by
  rcases accepted_result h with
      ⟨-, -, c2, -, -, hs⟩ | ⟨-, -, c2, -, hs⟩ | ⟨-, -, c2, -, hs⟩ | ⟨-, -, c2, -, hs⟩ |
      ⟨-, -, c2, -, hs⟩ | ⟨-, -, c2, -, hs⟩ | ⟨_, -, c1, -, -, hs⟩ | ⟨-, c1, -, hs⟩ |
      ⟨-, c1, -, hs⟩ | ⟨-, -, c2, -, hs⟩ | ⟨-, -, -, hs⟩ | ⟨-, hs⟩
  all_goals first
    | (rw [hd] at c2; cases c2)
    | (rw [hi] at c1; cases c1)
    | (obtain rfl := enc_inj hs; exact ⟨hd, rfl, rfl⟩)

private def p2 : Params := fun _ => 2

theorem witness_normal_delivery_acked :
    Reachable M p2 (enc ⟨4, true, 0, 1⟩) := by
  have h0 : Reachable M p2 (enc ⟨0, false, 0, 0⟩) := .init
  have h1 : Reachable M p2 (enc ⟨1, false, 1, 0⟩) := .step _ h0 (by rw [step_reserve]; rfl)
  have h2 : Reachable M p2 (enc ⟨1, true, 2, 0⟩) := .step _ h1 (by rw [step_markDelivered]; rfl)
  have h3 : Reachable M p2 (enc ⟨1, true, 3, 1⟩) := .step _ h2 (by rw [step_typePrompt p2 _ true]; rfl)
  have h4 : Reachable M p2 (enc ⟨3, true, 3, 1⟩) := .step _ h3 (by rw [step_recordTyped]; rfl)
  exact .step _ h4 (by rw [step_recordAck]; rfl)

theorem witness_crash_before_mark_resumes :
    Reachable M p2 (enc ⟨1, true, 3, 1⟩) := by
  have h0 : Reachable M p2 (enc ⟨0, false, 0, 0⟩) := .init
  have h1 : Reachable M p2 (enc ⟨1, false, 1, 0⟩) := .step _ h0 (by rw [step_reserve]; rfl)
  have h2 : Reachable M p2 (enc ⟨1, false, 0, 0⟩) := .step _ h1 (by rw [step_workerRestart])
  have h3 : Reachable M p2 (enc ⟨1, false, 1, 0⟩) := .step _ h2 (by rw [step_resume]; rfl)
  have h4 : Reachable M p2 (enc ⟨1, true, 2, 0⟩) := .step _ h3 (by rw [step_markDelivered]; rfl)
  exact .step _ h4 (by rw [step_typePrompt p2 _ true]; rfl)

theorem witness_crash_after_mark_suppresses :
    ∃ x, Reachable M p2 (enc x) ∧ x.delivered = true ∧ x.stage = 0 ∧ x.typedCount = 0 ∧
      step M p2 (enc x) ⟨"resume", []⟩ = none ∧
      step M p2 (enc x) ⟨"typePrompt", [boolV true]⟩ = none := by
  have h0 : Reachable M p2 (enc ⟨0, false, 0, 0⟩) := .init
  have h1 : Reachable M p2 (enc ⟨1, false, 1, 0⟩) := .step _ h0 (by rw [step_reserve]; rfl)
  have h2 : Reachable M p2 (enc ⟨1, true, 2, 0⟩) := .step _ h1 (by rw [step_markDelivered]; rfl)
  have h3 : Reachable M p2 (enc ⟨1, true, 0, 0⟩) := .step _ h2 (by rw [step_workerRestart])
  exact ⟨⟨1, true, 0, 0⟩, h3, rfl, rfl, rfl, by rw [step_resume]; rfl, by rw [step_typePrompt]; rfl⟩

theorem neg_typePrompt_without_mark_refused (pm : Params) (x : Wd) (hd : x.delivered = false) (ok : Bool) :
    step M pm (enc x) ⟨"typePrompt", [boolV ok]⟩ = none := by
  rw [step_typePrompt]; simp [hd]

theorem neg_double_typePrompt_refused (pm : Params) (x : Wd) (hr : Reachable M pm (enc x))
    (ht : x.typedCount = 1) (ok : Bool) :
    step M pm (enc x) ⟨"typePrompt", [boolV ok]⟩ = none := by
  have hnot2 : x.stage ≠ 2 := fun h2 => by have := (((reachable_inv hr).2 x rfl).markedInv h2).2.1; omega
  rw [step_typePrompt]; simp [hnot2]

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_inv,
  ``typed_le_one,
  ``typed_implies_delivered,
  ``delivered_monotone_across_restart,
  ``legacy_never_resumed_or_typed,
  ``post_mark_restart_never_retypes,
  ``witness_normal_delivery_acked,
  ``witness_crash_before_mark_resumes,
  ``witness_crash_after_mark_suppresses,
  ``neg_typePrompt_without_mark_refused,
  ``neg_double_typePrompt_refused
]

end KanderFormal.Proofs.WorkerDelivery
