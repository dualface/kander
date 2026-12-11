import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.ClientRequestReceipt

/-!
Safety proofs, step lemmas, non-empty reachability witnesses, and negative
controls for `ClientRequestReceipt` (`internal/remote/request_receipt.go`).
-/
namespace KanderFormal.Proofs.ClientRequestReceipt

open KanderFormal KanderFormal.Machines.ClientRequestReceipt KanderFormal.Proofs.Scalar

abbrev M := clientRequestReceiptMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- Explicit state of `ClientRequestReceipt`.
`phase`: 0 absent, 1 pending, 2 complete, 3 failed.
`call`: 0 idle, 1 inspecting, 2 sending.
`keySlot`: frozen idempotency key identity (0 when absent, 1..maxKey otherwise).
`inputSlot`: frozen logical request-input identity (0 when absent, 1..maxKey otherwise). -/
structure Crr where
  phase : Nat
  call : Nat
  keySlot : Nat
  inputSlot : Nat
  serverCommitted : Bool
  deriving DecidableEq, Repr

def enc (x : Crr) : State :=
  [("phase", enumV x.phase), ("call", enumV x.call),
    ("keySlot", natV x.keySlot), ("inputSlot", natV x.inputSlot),
    ("serverCommitted", boolV x.serverCommitted)]

theorem enc_inj {x y : Crr} (h : enc x = enc y) : x = y := by
  obtain ⟨_, _, _, _, _⟩ := x
  obtain ⟨_, _, _, _, _⟩ := y
  simp [enc, enumV, natV, boolV] at h
  obtain ⟨rfl, rfl, rfl, rfl, rfl⟩ := h
  rfl

theorem shape {pm : Params} {s : State} (h : M.StateConforms pm s) :
    ∃ x, s = enc x ∧ x.phase < 4 ∧ x.call < 3 ∧
      x.keySlot ≤ pm "maxKey" ∧ x.inputSlot ≤ pm "maxKey" := by
  obtain ⟨hn, hc⟩ := h
  match s, hn with
  | [(_, v1), (_, v2), (_, v3), (_, v4), (_, v5)], hn =>
    simp [clientRequestReceiptMachine] at hn
    obtain ⟨rfl, rfl, rfl, rfl, rfl⟩ := hn
    obtain ⟨t1, ht1, c1⟩ := hc "phase" v1 (by simp [lookup])
    obtain ⟨t2, ht2, c2⟩ := hc "call" v2 (by simp [lookup])
    obtain ⟨t3, ht3, c3⟩ := hc "keySlot" v3 (by simp [lookup])
    obtain ⟨t4, ht4, c4⟩ := hc "inputSlot" v4 (by simp [lookup])
    obtain ⟨t5, ht5, c5⟩ := hc "serverCommitted" v5 (by simp [lookup])
    cases (rfl : M.fieldTy "phase" = some (.scalar (.enum "receiptPhase"))).symm.trans ht1
    cases (rfl : M.fieldTy "call" = some (.scalar (.enum "callStep"))).symm.trans ht2
    cases (rfl : M.fieldTy "keySlot" = some (.scalar (.nat "maxKey"))).symm.trans ht3
    cases (rfl : M.fieldTy "inputSlot" = some (.scalar (.nat "maxKey"))).symm.trans ht4
    cases (rfl : M.fieldTy "serverCommitted" = some (.scalar .bool)).symm.trans ht5
    obtain ⟨ph, rfl, hph⟩ := conforms_enum (rfl : M.enumSize "receiptPhase" = some 4) c1
    obtain ⟨cl, rfl, hcl⟩ := conforms_enum (rfl : M.enumSize "callStep" = some 3) c2
    obtain ⟨ks, rfl, hks⟩ := conforms_nat c3
    obtain ⟨ins, rfl, hins⟩ := conforms_nat c4
    obtain ⟨sc, rfl⟩ := conforms_bool c5
    exact ⟨⟨ph, cl, ks, ins, sc⟩, rfl, hph, hcl, hks, hins⟩

theorem find_beginSend : M.findEvent "beginSend" = some beginSendEvent := rfl
theorem find_beginRecover : M.findEvent "beginRecover" = some beginRecoverEvent := rfl
theorem find_inspectHit : M.findEvent "inspectHit" = some inspectHitEvent := rfl
theorem find_inspectMiss : M.findEvent "inspectMiss" = some inspectMissEvent := rfl
theorem find_sendOk : M.findEvent "sendOk" = some sendOkEvent := rfl
theorem find_sendLostAfterCommit : M.findEvent "sendLostAfterCommit" = some sendLostAfterCommitEvent := rfl
theorem find_sendKnownFail : M.findEvent "sendKnownFail" = some sendKnownFailEvent := rfl
theorem find_sendTransient : M.findEvent "sendTransient" = some sendTransientEvent := rfl

theorem sz_ph : M.enumSize "receiptPhase" = some 4 := rfl
theorem sz_cs : M.enumSize "callStep" = some 3 := rfl
theorem ct_ph : M.ctorsOf "receiptPhase" = some ["absent", "pending", "complete", "failed"] := rfl
theorem ct_cs : M.ctorsOf "callStep" = some ["idle", "inspecting", "sending"] := rfl
theorem ty_ph : M.fieldTy "phase" = some (.scalar (.enum "receiptPhase")) := rfl
theorem ty_cs : M.fieldTy "call" = some (.scalar (.enum "callStep")) := rfl
theorem ty_ks : M.fieldTy "keySlot" = some (.scalar (.nat "maxKey")) := rfl
theorem ty_is : M.fieldTy "inputSlot" = some (.scalar (.nat "maxKey")) := rfl
theorem ty_sc : M.fieldTy "serverCommitted" = some (.scalar .bool) := rfl

macro "crr_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, sz_ph, sz_cs, ct_ph, ct_cs, ty_ph, ty_cs, ty_ks, ty_is, ty_sc, lookup,
      phLit, csLit, phIs, csIs, boolArg, keyArg, f, a, tt, ff, eq, ne, andE, orE, notE, zero,
      bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, boolAnd, boolOr, boolNot,
      indexOf, enumV, boolV, natV, evalAssigns, applyUpdates, enc, $ts,*])

theorem step_beginSend (pm : Params) (x : Crr)
    (hks : x.keySlot ≤ pm "maxKey") (his : x.inputSlot ≤ pm "maxKey") (k inp : Nat) :
    step M pm (enc x) ⟨"beginSend", [natV k, natV inp]⟩ =
      if k ≤ pm "maxKey" ∧ inp ≤ pm "maxKey" ∧ x.call = 0 ∧ k ≠ 0 ∧ inp ≠ 0 then
        some (enc { x with
          phase := 1,
          call := if x.phase = 1 then 1 else 2,
          keySlot := if x.phase = 1 then x.keySlot else k,
          inputSlot := if x.phase = 1 then x.inputSlot else inp,
          serverCommitted := if x.phase = 1 then x.serverCommitted else false })
      else none := by
  by_cases hkle : k ≤ pm "maxKey"
  · by_cases hile : inp ≤ pm "maxKey"
    · by_cases hc0 : x.call = 0
      · by_cases hk0 : k = 0
        · crr_simp [find_beginSend, beginSendEvent, hkle, hile, hc0, hk0]
        · by_cases hi0 : inp = 0
          · crr_simp [find_beginSend, beginSendEvent, hkle, hile, hc0, hk0, hi0]
          · by_cases hp1 : x.phase = 1 <;>
              crr_simp [find_beginSend, beginSendEvent, hkle, hile, hc0, hk0, hi0, hp1, hks, his]
      · crr_simp [find_beginSend, beginSendEvent, hkle, hile, hc0]
    · crr_simp [find_beginSend, beginSendEvent, hkle, hile]
  · crr_simp [find_beginSend, beginSendEvent, hkle]

theorem step_beginRecover (pm : Params) (x : Crr) :
    step M pm (enc x) ⟨"beginRecover", []⟩ =
      if x.call = 0 ∧ x.phase = 1 then some (enc { x with call := 1 }) else none := by
  by_cases hc0 : x.call = 0 <;> by_cases hp1 : x.phase = 1 <;>
    crr_simp [find_beginRecover, beginRecoverEvent, hc0, hp1]

theorem step_inspectHit (pm : Params) (x : Crr) (fm : Bool) :
    step M pm (enc x) ⟨"inspectHit", [boolV fm]⟩ =
      if x.call = 1 ∧ x.phase = 1 ∧ x.serverCommitted = true then
        some (enc { x with phase := if fm then 2 else 1, call := 0 })
      else none := by
  by_cases hc1 : x.call = 1 <;> by_cases hp1 : x.phase = 1 <;> cases hsc : x.serverCommitted
  all_goals try cases fm
  all_goals crr_simp [find_inspectHit, inspectHitEvent, hc1, hp1, hsc]

theorem step_inspectMiss (pm : Params) (x : Crr) :
    step M pm (enc x) ⟨"inspectMiss", []⟩ =
      if x.call = 1 ∧ x.phase = 1 ∧ x.serverCommitted = false then
        some (enc { x with call := 2 })
      else none := by
  by_cases hc1 : x.call = 1 <;> by_cases hp1 : x.phase = 1 <;> cases hsc : x.serverCommitted <;>
    crr_simp [find_inspectMiss, inspectMissEvent, hc1, hp1, hsc]

theorem step_sendOk (pm : Params) (x : Crr) (fm : Bool) :
    step M pm (enc x) ⟨"sendOk", [boolV fm]⟩ =
      if x.call = 2 ∧ x.phase = 1 then
        some (enc { x with serverCommitted := true, phase := if fm then 2 else 1, call := 0 })
      else none := by
  by_cases hc2 : x.call = 2 <;> by_cases hp1 : x.phase = 1
  all_goals try cases fm
  all_goals crr_simp [find_sendOk, sendOkEvent, hc2, hp1]

theorem step_sendLostAfterCommit (pm : Params) (x : Crr) :
    step M pm (enc x) ⟨"sendLostAfterCommit", []⟩ =
      if x.call = 2 ∧ x.phase = 1 then
        some (enc { x with serverCommitted := true, call := 0 })
      else none := by
  by_cases hc2 : x.call = 2 <;> by_cases hp1 : x.phase = 1 <;>
    crr_simp [find_sendLostAfterCommit, sendLostAfterCommitEvent, hc2, hp1]

theorem step_sendKnownFail (pm : Params) (x : Crr) :
    step M pm (enc x) ⟨"sendKnownFail", []⟩ =
      if x.call = 2 ∧ x.phase = 1 ∧ x.serverCommitted = false then
        some (enc { x with phase := 3, call := 0 })
      else none := by
  by_cases hc2 : x.call = 2 <;> by_cases hp1 : x.phase = 1 <;> cases hsc : x.serverCommitted <;>
    crr_simp [find_sendKnownFail, sendKnownFailEvent, hc2, hp1, hsc]

theorem step_sendTransient (pm : Params) (x : Crr) :
    step M pm (enc x) ⟨"sendTransient", []⟩ =
      if x.phase = 1 ∧ (x.call = 1 ∨ x.call = 2) then
        some (enc { x with call := 0 })
      else none := by
  by_cases hp1 : x.phase = 1
  · by_cases hc : x.call = 1 ∨ x.call = 2
    · have hb : (decide (x.call = 1) || decide (x.call = 2)) = true := by rcases hc with h | h <;> simp [h]
      crr_simp [find_sendTransient, sendTransientEvent, hp1, hc, hb]
    · have hb : (decide (x.call = 1) || decide (x.call = 2)) = false := by simp [not_or] at hc; simp [hc]
      crr_simp [find_sendTransient, sendTransientEvent, hp1, hc, hb]
  · crr_simp [find_sendTransient, sendTransientEvent, hp1]

/-! ## Accepted event decomposition -/

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = beginSendEvent ∨ ev = beginRecoverEvent ∨ ev = inspectHitEvent ∨ ev = inspectMissEvent ∨
    ev = sendOkEvent ∨ ev = sendLostAfterCommitEvent ∨ ev = sendKnownFailEvent ∨ ev = sendTransientEvent := by
  simpa [clientRequestReceiptMachine] using h

private theorem accepted_cases {pm : Params} {s s' : State} {e : Event} (h : step M pm s e = some s') :
    (∃ k inp, e = ⟨"beginSend", [natV k, natV inp]⟩) ∨ e = ⟨"beginRecover", []⟩ ∨
    (∃ fm, e = ⟨"inspectHit", [boolV fm]⟩) ∨ e = ⟨"inspectMiss", []⟩ ∨
    (∃ fm, e = ⟨"sendOk", [boolV fm]⟩) ∨ e = ⟨"sendLostAfterCommit", []⟩ ∨
    e = ⟨"sendKnownFail", []⟩ ∨ e = ⟨"sendTransient", []⟩ := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨v1, vs1, _, rfl, c1, h1, -⟩ := bindArgs_cons hb
    obtain ⟨k, rfl, -⟩ := conforms_nat c1
    obtain ⟨v2, vs2, _, rfl, c2, h2, -⟩ := bindArgs_cons h1
    obtain ⟨inp, rfl, -⟩ := conforms_nat c2
    obtain ⟨rfl, -⟩ := bindArgs_nil h2
    exact .inl ⟨k, inp, rfl⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inl rfl)
  · obtain ⟨v, vs1, _, rfl, c, h1, -⟩ := bindArgs_cons hb
    obtain ⟨fm, rfl⟩ := conforms_bool c
    obtain ⟨rfl, -⟩ := bindArgs_nil h1
    exact .inr (.inr (.inl ⟨fm, rfl⟩))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inl rfl)))
  · obtain ⟨v, vs1, _, rfl, c, h1, -⟩ := bindArgs_cons hb
    obtain ⟨fm, rfl⟩ := conforms_bool c
    obtain ⟨rfl, -⟩ := bindArgs_nil h1
    exact .inr (.inr (.inr (.inr (.inl ⟨fm, rfl⟩))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inl rfl)))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inr (.inl rfl))))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inr (.inr rfl))))))

private theorem ite_some_enc {c : Prop} [Decidable c] {z : Crr} {s' : State}
    (h : (if c then some (enc z) else none) = some s') : c ∧ s' = enc z := by
  split at h
  · cases h; exact ⟨‹_›, rfl⟩
  · cases h

theorem accepted_result {pm : Params} {x : Crr} {e : Event} {s' : State}
    (hks : x.keySlot ≤ pm "maxKey") (his : x.inputSlot ≤ pm "maxKey")
    (h : step M pm (enc x) e = some s') :
    (∃ k inp, e = ⟨"beginSend", [natV k, natV inp]⟩ ∧
      k ≤ pm "maxKey" ∧ inp ≤ pm "maxKey" ∧ x.call = 0 ∧ k ≠ 0 ∧ inp ≠ 0 ∧
      s' = enc { x with
        phase := 1, call := if x.phase = 1 then 1 else 2,
        keySlot := if x.phase = 1 then x.keySlot else k,
        inputSlot := if x.phase = 1 then x.inputSlot else inp,
        serverCommitted := if x.phase = 1 then x.serverCommitted else false }) ∨
    (e = ⟨"beginRecover", []⟩ ∧ x.call = 0 ∧ x.phase = 1 ∧ s' = enc { x with call := 1 }) ∨
    (∃ fm, e = ⟨"inspectHit", [boolV fm]⟩ ∧ x.call = 1 ∧ x.phase = 1 ∧ x.serverCommitted = true ∧
      s' = enc { x with phase := if fm then 2 else 1, call := 0 }) ∨
    (e = ⟨"inspectMiss", []⟩ ∧ x.call = 1 ∧ x.phase = 1 ∧ x.serverCommitted = false ∧
      s' = enc { x with call := 2 }) ∨
    (∃ fm, e = ⟨"sendOk", [boolV fm]⟩ ∧ x.call = 2 ∧ x.phase = 1 ∧
      s' = enc { x with serverCommitted := true, phase := if fm then 2 else 1, call := 0 }) ∨
    (e = ⟨"sendLostAfterCommit", []⟩ ∧ x.call = 2 ∧ x.phase = 1 ∧
      s' = enc { x with serverCommitted := true, call := 0 }) ∨
    (e = ⟨"sendKnownFail", []⟩ ∧ x.call = 2 ∧ x.phase = 1 ∧ x.serverCommitted = false ∧
      s' = enc { x with phase := 3, call := 0 }) ∨
    (e = ⟨"sendTransient", []⟩ ∧ x.phase = 1 ∧ (x.call = 1 ∨ x.call = 2) ∧
      s' = enc { x with call := 0 }) := by
  rcases accepted_cases h with ⟨k, inp, rfl⟩ | rfl | ⟨fm, rfl⟩ | rfl | ⟨fm, rfl⟩ | rfl | rfl | rfl
  · rw [step_beginSend pm x hks his k inp] at h
    obtain ⟨⟨c1, c2, c3, c4, c5⟩, rfl⟩ := ite_some_enc h
    exact .inl ⟨k, inp, rfl, c1, c2, c3, c4, c5, rfl⟩
  · rw [step_beginRecover] at h; obtain ⟨⟨c1, c2⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inl ⟨rfl, c1, c2, rfl⟩)
  · rw [step_inspectHit] at h; obtain ⟨⟨c1, c2, c3⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inl ⟨fm, rfl, c1, c2, c3, rfl⟩))
  · rw [step_inspectMiss] at h; obtain ⟨⟨c1, c2, c3⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inr (.inl ⟨rfl, c1, c2, c3, rfl⟩)))
  · rw [step_sendOk] at h; obtain ⟨⟨c1, c2⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inr (.inr (.inl ⟨fm, rfl, c1, c2, rfl⟩))))
  · rw [step_sendLostAfterCommit] at h; obtain ⟨⟨c1, c2⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inr (.inr (.inr (.inl ⟨rfl, c1, c2, rfl⟩)))))
  · rw [step_sendKnownFail] at h; obtain ⟨⟨c1, c2, c3⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨rfl, c1, c2, c3, rfl⟩))))))
  · rw [step_sendTransient] at h; obtain ⟨⟨c1, c2⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr ⟨rfl, c1, c2, rfl⟩))))))

/-! ## Safety invariant and proof obligations -/

structure Props (x : Crr) : Prop where
  inFlightPending : x.call ≠ 0 → x.phase = 1
  absentClean : x.phase = 0 → x.keySlot = 0 ∧ x.inputSlot = 0 ∧ x.serverCommitted = false
  nonAbsentKeyAndInputPos : x.phase ≠ 0 → x.keySlot ≠ 0 ∧ x.inputSlot ≠ 0
  completeCommitted : x.phase = 2 → x.serverCommitted = true
  failedUncommitted : x.phase = 3 → x.serverCommitted = false

def Inv (pm : Params) (s : State) : Prop :=
  M.StateConforms pm s ∧ ∀ x, s = enc x → Props x

theorem init (pm : Params) : Inv pm (initial M pm) := by
  refine ⟨initial_conforms wellTyped pm, ?_⟩
  intro x hx
  have : x = ⟨0, 0, 0, 0, false⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  exact ⟨by simp, fun _ => ⟨rfl, rfl, rfl⟩, by simp, by simp, by simp⟩

theorem step_inv (pm : Params) (s s' : State) (e : Event) (hi : Inv pm s)
    (h : KanderFormal.step M pm s e = some s') : Inv pm s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, -, -, hks, his⟩ := shape hc
  obtain ⟨hIF, hAb, hKP, hCC, hFU⟩ := hp x rfl
  intro y hy
  rcases accepted_result hks his h with
      ⟨k, inp, -, _, _, _, hk0, hi0, rfl⟩ | ⟨-, _, hp1, rfl⟩ | ⟨fm, -, _, hp1, hsc, rfl⟩ |
      ⟨-, _, hp1, _, rfl⟩ | ⟨fm, -, _, hp1, rfl⟩ | ⟨-, _, hp1, rfl⟩ |
      ⟨-, _, hp1, hsc, rfl⟩ | ⟨-, hp1, _, rfl⟩ <;>
    obtain rfl := enc_inj hy
  · by_cases hp1 : x.phase = 1
    · exact ⟨fun _ => rfl, by simp, fun _ => by simp [hp1]; exact hKP (by omega), by simp, by simp⟩
    · exact ⟨fun _ => rfl, by simp, fun _ => by simp [hp1, hk0, hi0], by simp, by simp⟩
  · exact ⟨fun _ => hp1, by simp [hp1], fun _ => hKP (by omega), by simp [hp1], by simp [hp1]⟩
  · cases fm
    · exact ⟨by simp, by simp, fun _ => hKP (by omega), by simp, by simp⟩
    · exact ⟨by simp, by simp, fun _ => hKP (by omega), fun _ => hsc, by simp⟩
  · exact ⟨fun _ => hp1, by simp [hp1], fun _ => hKP (by omega), by simp [hp1], by simp [hp1]⟩
  · cases fm
    · exact ⟨by simp, by simp, fun _ => hKP (by omega), by simp, by simp⟩
    · exact ⟨by simp, by simp, fun _ => hKP (by omega), fun _ => rfl, by simp⟩
  · exact ⟨by simp, by simp [hp1], fun _ => hKP (by omega), by simp [hp1], by simp [hp1]⟩
  · exact ⟨by simp, by simp, fun _ => hKP (by omega), by simp, fun _ => hsc⟩
  · exact ⟨by simp, by simp [hp1], fun _ => hKP (by omega), by simp [hp1], by simp [hp1]⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {pm : Params} {s : State} (h : Reachable M pm s) : Inv pm s := cert.reachable h

/-- While `phase = pending` (1), EVERY accepted step preserves BOTH the frozen
original `keySlot` AND the frozen original `inputSlot` (even when `beginSend`
is invoked with a different key and/or a different logical input!). -/
theorem pending_preserves_key_and_input {pm : Params} {x y : Crr} {e : Event}
    (hks : x.keySlot ≤ pm "maxKey") (his : x.inputSlot ≤ pm "maxKey") (hp : x.phase = 1)
    (h : step M pm (enc x) e = some (enc y)) :
    y.keySlot = x.keySlot ∧ y.inputSlot = x.inputSlot := by
  rcases accepted_result hks his h with
      ⟨_, _, -, _, _, _, _, _, hs⟩ | ⟨-, _, _, hs⟩ | ⟨_, -, _, _, _, hs⟩ | ⟨-, _, _, _, hs⟩ |
      ⟨_, -, _, _, hs⟩ | ⟨-, _, _, hs⟩ | ⟨-, _, _, _, hs⟩ | ⟨-, _, _, hs⟩
  · obtain rfl := enc_inj hs; simp [hp]
  · obtain rfl := enc_inj hs; exact ⟨rfl, rfl⟩
  · obtain rfl := enc_inj hs; exact ⟨rfl, rfl⟩
  · obtain rfl := enc_inj hs; exact ⟨rfl, rfl⟩
  · obtain rfl := enc_inj hs; exact ⟨rfl, rfl⟩
  · obtain rfl := enc_inj hs; exact ⟨rfl, rfl⟩
  · obtain rfl := enc_inj hs; exact ⟨rfl, rfl⟩
  · obtain rfl := enc_inj hs; exact ⟨rfl, rfl⟩

/-- Corollary preserving the frozen `keySlot` while `phase = pending`. -/
theorem pending_preserves_key {pm : Params} {x y : Crr} {e : Event}
    (hks : x.keySlot ≤ pm "maxKey") (his : x.inputSlot ≤ pm "maxKey") (hp : x.phase = 1)
    (h : step M pm (enc x) e = some (enc y)) : y.keySlot = x.keySlot :=
  (pending_preserves_key_and_input hks his hp h).1

/-- `RecoverRequest` (`beginRecover`) is refused unless `phase = pending` (1). -/
theorem recover_noop_unless_pending (pm : Params) (x : Crr) (hne : x.phase ≠ 1) :
    step M pm (enc x) ⟨"beginRecover", []⟩ = none := by
  rw [step_beginRecover]; simp [hne]

/-- `inspectMiss` keeps `phase = pending` and both original frozen `keySlot`
and `inputSlot`, flowing back into `call = sending` (2) to resend `CreateRequest`. -/
theorem inspect_miss_resends_same_key (pm : Params) (x : Crr)
    (hc : x.call = 1) (hp : x.phase = 1) (hsc : x.serverCommitted = false) :
    step M pm (enc x) ⟨"inspectMiss", []⟩ = some (enc { x with call := 2 }) := by
  rw [step_inspectMiss]; simp [hc, hp, hsc]

/-- A lost response after server commit recovers directly to `complete` via
`beginRecover` -> `inspectHit(true)`, keeping the original `keySlot` and `inputSlot`. -/
theorem lost_commit_recovers_to_complete (pm : Params) (x : Crr)
    (hc : x.call = 0) (hp : x.phase = 1) (hsc : x.serverCommitted = true) :
    step M pm (enc x) ⟨"beginRecover", []⟩ = some (enc { x with call := 1 }) ∧
    step M pm (enc { x with call := 1 }) ⟨"inspectHit", [boolV true]⟩ =
      some (enc { x with phase := 2, call := 0 }) := by
  constructor
  · rw [step_beginRecover]; simp [hc, hp]
  · rw [step_inspectHit]; simp [hp, hsc]

/-- Transient failures keep `phase = pending` and return `call = idle` with
`keySlot` and `inputSlot` intact. -/
theorem transient_keeps_pending (pm : Params) (x : Crr)
    (hp : x.phase = 1) (hc : x.call = 1 ∨ x.call = 2) :
    step M pm (enc x) ⟨"sendTransient", []⟩ = some (enc { x with call := 0 }) := by
  rw [step_sendTransient]; simp [hp, hc]

/-- Settled states (`complete` or `failed`) allow a fresh `beginSend(k, inp)`
binding new `keySlot = k` and `inputSlot = inp`. -/
theorem settled_allows_new_send (pm : Params) (x : Crr)
    (hks : x.keySlot ≤ pm "maxKey") (his : x.inputSlot ≤ pm "maxKey")
    (hc : x.call = 0) (hs : x.phase = 2 ∨ x.phase = 3)
    (k inp : Nat) (hk0 : k ≠ 0) (hi0 : inp ≠ 0)
    (hkle : k ≤ pm "maxKey") (hile : inp ≤ pm "maxKey") :
    step M pm (enc x) ⟨"beginSend", [natV k, natV inp]⟩ =
      some (enc { x with phase := 1, call := 2, keySlot := k, inputSlot := inp, serverCommitted := false }) := by
  rw [step_beginSend pm x hks his k inp]
  have hne : x.phase ≠ 1 := by omega
  simp [hkle, hile, hc, hk0, hi0, hne]

/-! ## Non-empty reachability witnesses and negative controls -/

private def p2 : Params := fun _ => 2

theorem witness_inspect_miss_resends_same_key :
    Reachable M p2 (enc ⟨2, 0, 1, 1, true⟩) := by
  have h0 : Reachable M p2 (enc ⟨0, 0, 0, 0, false⟩) := .init
  have h1 : Reachable M p2 (enc ⟨1, 2, 1, 1, false⟩) :=
    .step _ h0 (by rw [step_beginSend p2 _ (by decide) (by decide) 1 1]; rfl)
  have h2 : Reachable M p2 (enc ⟨1, 0, 1, 1, false⟩) :=
    .step _ h1 (by rw [step_sendTransient]; rfl)
  -- Caller attempts to substitute BOTH a new key (2) and a new input (2),
  -- yet pending freezes both keySlot = 1 and inputSlot = 1 across inspectMiss and resend.
  have h3 : Reachable M p2 (enc ⟨1, 1, 1, 1, false⟩) :=
    .step _ h2 (by rw [step_beginSend p2 _ (by decide) (by decide) 2 2]; rfl)
  have h4 : Reachable M p2 (enc ⟨1, 2, 1, 1, false⟩) :=
    .step _ h3 (by rw [step_inspectMiss]; rfl)
  exact .step _ h4 (by rw [step_sendOk p2 _ true]; rfl)

theorem witness_lost_commit_recovers :
    Reachable M p2 (enc ⟨2, 0, 1, 1, true⟩) := by
  have h0 : Reachable M p2 (enc ⟨0, 0, 0, 0, false⟩) := .init
  have h1 : Reachable M p2 (enc ⟨1, 2, 1, 1, false⟩) :=
    .step _ h0 (by rw [step_beginSend p2 _ (by decide) (by decide) 1 1]; rfl)
  have h2 : Reachable M p2 (enc ⟨1, 0, 1, 1, true⟩) :=
    .step _ h1 (by rw [step_sendLostAfterCommit]; rfl)
  have h3 : Reachable M p2 (enc ⟨1, 1, 1, 1, true⟩) :=
    .step _ h2 (by rw [step_beginRecover]; rfl)
  exact .step _ h3 (by rw [step_inspectHit p2 _ true]; rfl)

theorem witness_settled_new_send :
    Reachable M p2 (enc ⟨1, 2, 2, 2, false⟩) := by
  have h0 : Reachable M p2 (enc ⟨0, 0, 0, 0, false⟩) := .init
  have h1 : Reachable M p2 (enc ⟨1, 2, 1, 1, false⟩) :=
    .step _ h0 (by rw [step_beginSend p2 _ (by decide) (by decide) 1 1]; rfl)
  have h2 : Reachable M p2 (enc ⟨3, 0, 1, 1, false⟩) :=
    .step _ h1 (by rw [step_sendKnownFail]; rfl)
  exact .step _ h2 (by rw [step_beginSend p2 _ (by decide) (by decide) 2 2]; rfl)

theorem neg_recover_absent_refused :
    step M p2 (enc ⟨0, 0, 0, 0, false⟩) ⟨"beginRecover", []⟩ = none :=
  recover_noop_unless_pending p2 _ (by decide)

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_inv,
  ``pending_preserves_key_and_input,
  ``pending_preserves_key,
  ``recover_noop_unless_pending,
  ``inspect_miss_resends_same_key,
  ``lost_commit_recovers_to_complete,
  ``transient_keeps_pending,
  ``settled_allows_new_send,
  ``witness_inspect_miss_resends_same_key,
  ``witness_lost_commit_recovers,
  ``witness_settled_new_send,
  ``neg_recover_absent_refused
]

end KanderFormal.Proofs.ClientRequestReceipt
