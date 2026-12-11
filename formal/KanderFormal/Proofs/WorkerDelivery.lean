import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.WorkerDelivery

/-!
Safety proofs, step lemmas, non-empty reachability witnesses, and negative
controls for `WorkerDelivery` (`internal/worker/{deliver,ack}.go`).
-/
namespace KanderFormal.Proofs.WorkerDelivery

open KanderFormal KanderFormal.Machines.WorkerDelivery KanderFormal.Proofs.Scalar

abbrev M := workerDeliveryMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- Explicit state of `WorkerDelivery`.
`srv`: 0 open, 1 reserved, 2 legacyReserved, 3 typed, 4 acked, 5 rejected, 6 finished.
`stage`: 0 idle, 1 reserved, 2 marked, 3 prompted, 4 promptFailed. -/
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
  obtain ⟨_, _, _, _⟩ := x
  obtain ⟨_, _, _, _⟩ := y
  simp [enc, enumV, boolV, natV] at h
  obtain ⟨rfl, rfl, rfl, rfl⟩ := h
  rfl

theorem shape {pm : Params} {s : State} (h : M.StateConforms pm s) :
    ∃ x, s = enc x ∧ x.srv < 7 ∧ x.stage < 5 ∧ x.typedCount ≤ pm "maxTyped" := by
  obtain ⟨hn, hc⟩ := h
  match s, hn with
  | [(_, v1), (_, v2), (_, v3), (_, v4)], hn =>
    simp [workerDeliveryMachine] at hn
    obtain ⟨rfl, rfl, rfl, rfl⟩ := hn
    obtain ⟨t1, ht1, c1⟩ := hc "srv" v1 (by simp [lookup])
    obtain ⟨t2, ht2, c2⟩ := hc "delivered" v2 (by simp [lookup])
    obtain ⟨t3, ht3, c3⟩ := hc "stage" v3 (by simp [lookup])
    obtain ⟨t4, ht4, c4⟩ := hc "typedCount" v4 (by simp [lookup])
    cases (rfl : M.fieldTy "srv" = some (.scalar (.enum "srvState"))).symm.trans ht1
    cases (rfl : M.fieldTy "delivered" = some (.scalar .bool)).symm.trans ht2
    cases (rfl : M.fieldTy "stage" = some (.scalar (.enum "delivStage"))).symm.trans ht3
    cases (rfl : M.fieldTy "typedCount" = some (.scalar (.nat "maxTyped"))).symm.trans ht4
    obtain ⟨srv, rfl, hsrv⟩ := conforms_enum (rfl : M.enumSize "srvState" = some 7) c1
    obtain ⟨del, rfl⟩ := conforms_bool c2
    obtain ⟨stg, rfl, hstg⟩ := conforms_enum (rfl : M.enumSize "delivStage" = some 5) c3
    obtain ⟨tc, rfl, htc⟩ := conforms_nat c4
    exact ⟨⟨srv, del, stg, tc⟩, rfl, hsrv, hstg, htc⟩

theorem find_seedLegacy : M.findEvent "seedLegacy" = some seedLegacyEvent := rfl
theorem find_reserve : M.findEvent "reserve" = some reserveEvent := rfl
theorem find_resume : M.findEvent "resume" = some resumeEvent := rfl
theorem find_recheckReject : M.findEvent "recheckReject" = some recheckRejectEvent := rfl
theorem find_abortBeforeMark : M.findEvent "abortBeforeMark" = some abortBeforeMarkEvent := rfl
theorem find_markDelivered : M.findEvent "markDelivered" = some markDeliveredEvent := rfl
theorem find_typePrompt : M.findEvent "typePrompt" = some typePromptEvent := rfl
theorem find_recordTyped : M.findEvent "recordTyped" = some recordTypedEvent := rfl
theorem find_recordAck : M.findEvent "recordAck" = some recordAckEvent := rfl
theorem find_rejectProposal : M.findEvent "rejectProposal" = some rejectProposalEvent := rfl
theorem find_holderFinish : M.findEvent "holderFinish" = some holderFinishEvent := rfl
theorem find_workerRestart : M.findEvent "workerRestart" = some workerRestartEvent := rfl

theorem sz_srv : M.enumSize "srvState" = some 7 := rfl
theorem sz_stg : M.enumSize "delivStage" = some 5 := rfl
theorem ct_srv : M.ctorsOf "srvState" = some ["open", "reserved", "legacyReserved", "typed", "acked", "rejected", "finished"] := rfl
theorem ct_stg : M.ctorsOf "delivStage" = some ["idle", "reserved", "marked", "prompted", "promptFailed"] := rfl
theorem ty_srv : M.fieldTy "srv" = some (.scalar (.enum "srvState")) := rfl
theorem ty_del : M.fieldTy "delivered" = some (.scalar .bool) := rfl
theorem ty_stg : M.fieldTy "stage" = some (.scalar (.enum "delivStage")) := rfl
theorem ty_tc : M.fieldTy "typedCount" = some (.scalar (.nat "maxTyped")) := rfl

macro "wd_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, sz_srv, sz_stg, ct_srv, ct_stg, ty_srv, ty_del, ty_stg, ty_tc, lookup,
      srvLit, stgLit, srvIs, stgIs, boolArg, f, a, p, tt, ff, eq, ne, lt, add1, andE, orE, notE,
      bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, natAdd, boolAnd, boolOr, boolNot,
      indexOf, enumV, boolV, natV, evalAssigns, applyUpdates, enc, $ts,*])

theorem step_seedLegacy (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"seedLegacy", []⟩ =
      if x.srv = 0 ∧ x.delivered = false ∧ x.stage = 0 ∧ x.typedCount = 0 then
        some (enc { x with srv := 2 })
      else none := by
  by_cases h1 : x.srv = 0 <;> cases h2 : x.delivered <;> by_cases h3 : x.stage = 0 <;> by_cases h4 : x.typedCount = 0 <;>
    wd_simp [find_seedLegacy, seedLegacyEvent, h1, h2, h3, h4]

theorem step_reserve (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"reserve", []⟩ =
      if x.srv = 0 ∧ x.delivered = false ∧ x.stage = 0 then
        some (enc { x with srv := 1, stage := 1 })
      else none := by
  by_cases h1 : x.srv = 0 <;> cases h2 : x.delivered <;> by_cases h3 : x.stage = 0 <;>
    wd_simp [find_reserve, reserveEvent, h1, h2, h3]

theorem step_resume (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"resume", []⟩ =
      if x.srv = 1 ∧ x.delivered = false ∧ x.stage = 0 then
        some (enc { x with stage := 1 })
      else none := by
  by_cases h1 : x.srv = 1 <;> cases h2 : x.delivered <;> by_cases h3 : x.stage = 0 <;>
    wd_simp [find_resume, resumeEvent, h1, h2, h3]

theorem step_recheckReject (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"recheckReject", []⟩ =
      if x.srv = 1 ∧ x.delivered = false ∧ x.stage = 1 then
        some (enc { x with srv := 5, stage := 0 })
      else none := by
  by_cases h1 : x.srv = 1 <;> cases h2 : x.delivered <;> by_cases h3 : x.stage = 1 <;>
    wd_simp [find_recheckReject, recheckRejectEvent, h1, h2, h3]

theorem step_abortBeforeMark (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"abortBeforeMark", []⟩ =
      if x.srv = 1 ∧ x.delivered = false ∧ x.stage = 1 then
        some (enc { x with stage := 0 })
      else none := by
  by_cases h1 : x.srv = 1 <;> cases h2 : x.delivered <;> by_cases h3 : x.stage = 1 <;>
    wd_simp [find_abortBeforeMark, abortBeforeMarkEvent, h1, h2, h3]

theorem step_markDelivered (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"markDelivered", []⟩ =
      if x.srv = 1 ∧ x.delivered = false ∧ x.stage = 1 then
        some (enc { x with delivered := true, stage := 2 })
      else none := by
  by_cases h1 : x.srv = 1 <;> cases h2 : x.delivered <;> by_cases h3 : x.stage = 1 <;>
    wd_simp [find_markDelivered, markDeliveredEvent, h1, h2, h3]

theorem step_typePrompt (pm : Params) (x : Wd) (ok : Bool) :
    step M pm (enc x) ⟨"typePrompt", [boolV ok]⟩ =
      if x.stage = 2 ∧ x.delivered = true ∧ x.typedCount < pm "maxTyped" then
        some (enc { x with typedCount := x.typedCount + 1, stage := if ok then 3 else 4 })
      else none := by
  by_cases h1 : x.stage = 2
  · cases h2 : x.delivered
    · wd_simp [find_typePrompt, typePromptEvent, h1, h2]
    · by_cases h3 : x.typedCount < pm "maxTyped"
      · have hle : x.typedCount + 1 ≤ pm "maxTyped" := by omega
        cases ok <;> wd_simp [find_typePrompt, typePromptEvent, h1, h2, h3, hle]
      · wd_simp [find_typePrompt, typePromptEvent, h1, h2, h3]
  · wd_simp [find_typePrompt, typePromptEvent, h1]

theorem step_recordTyped (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"recordTyped", []⟩ =
      if x.stage = 3 ∧ x.srv = 1 then some (enc { x with srv := 3 }) else none := by
  by_cases h1 : x.stage = 3 <;> by_cases h2 : x.srv = 1 <;>
    wd_simp [find_recordTyped, recordTypedEvent, h1, h2]

theorem step_recordAck (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"recordAck", []⟩ =
      if x.stage = 3 ∧ (x.srv = 1 ∨ x.srv = 3) then some (enc { x with srv := 4, stage := 0 }) else none := by
  by_cases h1 : x.stage = 3
  · by_cases h2 : x.srv = 1 ∨ x.srv = 3
    · have hb : (decide (x.srv = 1) || decide (x.srv = 3)) = true := by rcases h2 with h | h <;> simp [h]
      wd_simp [find_recordAck, recordAckEvent, h1, h2, hb]
    · have hb : (decide (x.srv = 1) || decide (x.srv = 3)) = false := by simp [not_or] at h2; simp [h2]
      wd_simp [find_recordAck, recordAckEvent, h1, h2, hb]
  · wd_simp [find_recordAck, recordAckEvent, h1]

theorem step_rejectProposal (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"rejectProposal", []⟩ =
      if (x.srv = 0 ∨ x.srv = 1) ∧ x.delivered = false ∧ x.stage = 0 then
        some (enc { x with srv := 5 })
      else none := by
  by_cases h1 : x.srv = 0 ∨ x.srv = 1
  · have hb : (decide (x.srv = 0) || decide (x.srv = 1)) = true := by rcases h1 with h | h <;> simp [h]
    cases h2 : x.delivered <;> by_cases h3 : x.stage = 0 <;>
      wd_simp [find_rejectProposal, rejectProposalEvent, h1, hb, h2, h3]
  · have hb : (decide (x.srv = 0) || decide (x.srv = 1)) = false := by simp [not_or] at h1; simp [h1]
    wd_simp [find_rejectProposal, rejectProposalEvent, h1, hb]

theorem step_holderFinish (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"holderFinish", []⟩ =
      if x.srv ≠ 5 ∧ x.srv ≠ 6 then some (enc { x with srv := 6, stage := 0 }) else none := by
  by_cases h1 : x.srv = 5 <;> by_cases h2 : x.srv = 6 <;>
    wd_simp [find_holderFinish, holderFinishEvent, h1, h2]

theorem step_workerRestart (pm : Params) (x : Wd) :
    step M pm (enc x) ⟨"workerRestart", []⟩ = some (enc { x with stage := 0 }) := by
  wd_simp [find_workerRestart, workerRestartEvent]

/-! ## Accepted event decomposition -/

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
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inl rfl
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inl rfl)
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inl rfl))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inl rfl)))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inl rfl))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inl rfl)))))
  · obtain ⟨v, vs1, a1, rfl, c, h1, -⟩ := bindArgs_cons hb
    obtain ⟨ok, rfl⟩ := conforms_bool c
    obtain ⟨rfl, -⟩ := bindArgs_nil h1
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨ok, rfl⟩))))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl rfl)))))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl rfl))))))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl rfl)))))))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl rfl))))))))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr rfl))))))))))

private theorem ite_some_enc {c : Prop} [Decidable c] {z : Wd} {s' : State}
    (h : (if c then some (enc z) else none) = some s') : c ∧ s' = enc z := by
  split at h
  · cases h; exact ⟨‹_›, rfl⟩
  · cases h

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

/-! ## Safety invariant and proof obligations -/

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
  refine ⟨initial_conforms wellTyped pm, ?_⟩
  intro x hx
  have : x = ⟨0, false, 0, 0⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  exact ⟨by decide, by simp, by simp, by simp, by simp, by simp, by simp⟩

theorem step_inv (pm : Params) (s s' : State) (e : Event) (hi : Inv pm s)
    (h : KanderFormal.step M pm s e = some s') : Inv pm s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, -, -, -⟩ := shape hc
  obtain ⟨hLe, hTD, hMk, hPr, hLg, hTA, hRj⟩ := hp x rfl
  intro y hy
  rcases accepted_result h with
      ⟨-, c1, c2, c3, c4, rfl⟩ |
      ⟨-, c1, c2, c3, rfl⟩ |
      ⟨-, c1, c2, c3, rfl⟩ |
      ⟨-, c1, c2, c3, rfl⟩ |
      ⟨-, c1, c2, c3, rfl⟩ |
      ⟨-, c1, c2, c3, rfl⟩ |
      ⟨ok, -, c1, c2, c3, rfl⟩ |
      ⟨-, c1, c2, rfl⟩ |
      ⟨-, c1, c2, rfl⟩ |
      ⟨-, c1, c2, c3, rfl⟩ |
      ⟨-, c1, c2, rfl⟩ |
      ⟨-, rfl⟩ <;>
    obtain rfl := enc_inj hy
  · -- seedLegacy
    exact ⟨by simp [c4], by simp [c4], by simp [c3], by simp [c3], fun _ => ⟨c2, c3, c4⟩, by simp, by simp⟩
  · -- reserve
    exact ⟨hLe, hTD, by simp, by simp, by simp, by simp, by simp⟩
  · -- resume
    exact ⟨hLe, hTD, by simp, by simp, by simp [c1], by simp [c1], by simp [c1]⟩
  · -- recheckReject
    have htc0 : x.typedCount = 0 := by
      cases htc : x.typedCount with
      | zero => rfl
      | succ n => exact absurd (hTD (by omega)) (by simp [c2])
    exact ⟨hLe, hTD, by simp, by simp, by simp, by simp, fun _ => ⟨c2, rfl, htc0⟩⟩
  · -- abortBeforeMark
    exact ⟨hLe, hTD, by simp, by simp, by simp [c1], by simp [c1], by simp [c1]⟩
  · -- markDelivered
    have htc0 : x.typedCount = 0 := by
      cases htc : x.typedCount with
      | zero => rfl
      | succ n => exact absurd (hTD (by omega)) (by simp [c2])
    exact ⟨hLe, fun _ => rfl, fun _ => ⟨rfl, htc0, c1⟩, by simp, by simp [c1], by simp [c1], by simp [c1]⟩
  · -- typePrompt
    obtain ⟨_, htc0, hsrv1⟩ := hMk c1
    cases ok
    · exact ⟨by simp [htc0], fun _ => c2, by simp, fun _ => ⟨c2, by simp [htc0]⟩, by simp [hsrv1], by simp [hsrv1], by simp [hsrv1]⟩
    · exact ⟨by simp [htc0], fun _ => c2, by simp, fun _ => ⟨c2, by simp [htc0]⟩, by simp [hsrv1], by simp [hsrv1], by simp [hsrv1]⟩
  · -- recordTyped
    obtain ⟨hdel, htc1⟩ := hPr (.inl c1)
    exact ⟨hLe, hTD, by simp [c1], fun _ => ⟨hdel, htc1⟩, by simp, fun _ => ⟨hdel, htc1⟩, by simp⟩
  · -- recordAck
    obtain ⟨hdel, htc1⟩ := hPr (.inl c1)
    exact ⟨hLe, hTD, by simp, by simp, by simp, fun _ => ⟨hdel, htc1⟩, by simp⟩
  · -- rejectProposal
    have htc0 : x.typedCount = 0 := by
      cases htc : x.typedCount with
      | zero => rfl
      | succ n => exact absurd (hTD (by omega)) (by simp [c2])
    exact ⟨hLe, hTD, by simp [c3], by simp [c3], by simp, by simp, fun _ => ⟨c2, c3, htc0⟩⟩
  · -- holderFinish
    exact ⟨hLe, hTD, by simp, by simp, by simp, by simp, by simp⟩
  · -- workerRestart
    exact ⟨hLe, hTD, by simp, by simp, fun hs => ⟨(hLg hs).1, rfl, (hLg hs).2.2⟩, hTA, fun hs => ⟨(hRj hs).1, rfl, (hRj hs).2.2⟩⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {pm : Params} {s : State} (h : Reachable M pm s) : Inv pm s := cert.reachable h

/-- At-most-once typing: every reachable state satisfies `typedCount ≤ 1`. -/
theorem typed_le_one {pm : Params} {x : Wd} (hr : Reachable M pm (enc x)) : x.typedCount ≤ 1 :=
  ((reachable_inv hr).2 x rfl).typedLeOne

/-- Typing implies disk-persisted `delivered = true`. -/
theorem typed_implies_delivered {pm : Params} {x : Wd} (hr : Reachable M pm (enc x))
    (ht : x.typedCount = 1) : x.delivered = true :=
  ((reachable_inv hr).2 x rfl).typedImpliesDelivered (by omega)

/-- `delivered = true` is strictly monotone across every step, including `workerRestart`. -/
theorem delivered_monotone_across_restart {pm : Params} {x y : Wd} {e : Event}
    (hd : x.delivered = true) (h : step M pm (enc x) e = some (enc y)) : y.delivered = true := by
  rcases accepted_result h with
      ⟨-, -, c2, -, -, hs⟩ | ⟨-, -, c2, -, hs⟩ | ⟨-, -, c2, -, hs⟩ | ⟨-, -, c2, -, hs⟩ |
      ⟨-, -, c2, -, hs⟩ | ⟨-, -, c2, -, hs⟩ | ⟨_, -, -, -, -, hs⟩ | ⟨-, -, -, hs⟩ |
      ⟨-, -, -, hs⟩ | ⟨-, -, c2, -, hs⟩ | ⟨-, -, -, hs⟩ | ⟨-, hs⟩
  all_goals first | (obtain rfl := enc_inj hs; exact hd) | (rw [hd] at c2; cases c2)

/-- A legacy-reserved request (`srv = 2`) is never resumed, marked, or typed,
and always has `typedCount = 0`. -/
theorem legacy_never_resumed_or_typed {pm : Params} {x : Wd} (hr : Reachable M pm (enc x))
    (hleg : x.srv = 2) :
    x.typedCount = 0 ∧
    step M pm (enc x) ⟨"resume", []⟩ = none ∧
    step M pm (enc x) ⟨"markDelivered", []⟩ = none ∧
    (∀ ok, step M pm (enc x) ⟨"typePrompt", [boolV ok]⟩ = none) := by
  obtain ⟨hdel, hstg, htc0⟩ := ((reachable_inv hr).2 x rfl).legacyInv hleg
  refine ⟨htc0, ?_, ?_, fun ok => ?_⟩
  · rw [step_resume]; simp [hleg]
  · rw [step_markDelivered]; simp [hleg]
  · rw [step_typePrompt]; simp [hstg]

/-- Once `delivered = true` and `stage = idle` (e.g. after a crash/restart
following `markDelivered`), every step keeps `delivered = true ∧ stage = idle`
and never invokes `typePrompt` again. -/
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

/-! ## Non-empty reachability witnesses and negative controls -/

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
  refine ⟨⟨1, true, 0, 0⟩, h3, rfl, rfl, rfl, ?_, ?_⟩
  · rw [step_resume]; rfl
  · rw [step_typePrompt]; rfl

theorem neg_typePrompt_without_mark_refused (pm : Params) (x : Wd) (hd : x.delivered = false) (ok : Bool) :
    step M pm (enc x) ⟨"typePrompt", [boolV ok]⟩ = none := by
  rw [step_typePrompt]; simp [hd]

theorem neg_double_typePrompt_refused (pm : Params) (x : Wd) (hr : Reachable M pm (enc x))
    (ht : x.typedCount = 1) (ok : Bool) :
    step M pm (enc x) ⟨"typePrompt", [boolV ok]⟩ = none := by
  have hnot2 : x.stage ≠ 2 := by
    intro h2
    have := (((reachable_inv hr).2 x rfl).markedInv h2).2.1
    omega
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
