import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ClientRequestReceipt

namespace KanderFormal.Proofs.ClientRequestReceipt

open KanderFormal KanderFormal.Machines.ClientRequestReceipt KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := clientRequestReceiptMachine

theorem wellTyped : M.wellTyped = true := by decide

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
  prove_enc_inj enc

theorem shape {pm : Params} {s : State} (h : M.StateConforms pm s) :
    ∃ x, s = enc x ∧ x.phase < 4 ∧ x.call < 3 ∧
      x.keySlot ≤ pm "maxKey" ∧ x.inputSlot ≤ pm "maxKey" := by
  prove_shape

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
  by_cases hp1 : x.phase = 1 <;> kander_step_simp [enc, hp1, hks, his] <;> ite_close

theorem step_beginRecover (pm : Params) (x : Crr) :
    step M pm (enc x) ⟨"beginRecover", []⟩ =
      if x.call = 0 ∧ x.phase = 1 then some (enc { x with call := 1 }) else none := by
  kander_step_simp [enc]

theorem step_inspectHit (pm : Params) (x : Crr) (fm : Bool) :
    step M pm (enc x) ⟨"inspectHit", [boolV fm]⟩ =
      if x.call = 1 ∧ x.phase = 1 ∧ x.serverCommitted = true then
        some (enc { x with phase := if fm then 2 else 1, call := 0 })
      else none := by
  cases fm <;> kander_step_simp [enc]

theorem step_inspectMiss (pm : Params) (x : Crr) :
    step M pm (enc x) ⟨"inspectMiss", []⟩ =
      if x.call = 1 ∧ x.phase = 1 ∧ x.serverCommitted = false then
        some (enc { x with call := 2 })
      else none := by
  kander_step_simp [enc]

theorem step_sendOk (pm : Params) (x : Crr) (fm : Bool) :
    step M pm (enc x) ⟨"sendOk", [boolV fm]⟩ =
      if x.call = 2 ∧ x.phase = 1 then
        some (enc { x with serverCommitted := true, phase := if fm then 2 else 1, call := 0 })
      else none := by
  cases fm <;> kander_step_simp [enc]

theorem step_sendLostAfterCommit (pm : Params) (x : Crr) :
    step M pm (enc x) ⟨"sendLostAfterCommit", []⟩ =
      if x.call = 2 ∧ x.phase = 1 then
        some (enc { x with serverCommitted := true, call := 0 })
      else none := by
  kander_step_simp [enc]

theorem step_sendKnownFail (pm : Params) (x : Crr) :
    step M pm (enc x) ⟨"sendKnownFail", []⟩ =
      if x.call = 2 ∧ x.phase = 1 ∧ x.serverCommitted = false then
        some (enc { x with phase := 3, call := 0 })
      else none := by
  kander_step_simp [enc]

theorem step_sendTransient (pm : Params) (x : Crr) :
    step M pm (enc x) ⟨"sendTransient", []⟩ =
      if x.phase = 1 ∧ (x.call = 1 ∨ x.call = 2) then
        some (enc { x with call := 0 })
      else none := by
  kander_step_simp [enc]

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
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;> (unpack_bindArgs hb; close_accepted)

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

structure Props (x : Crr) : Prop where
  inFlightPending : x.call ≠ 0 → x.phase = 1
  absentClean : x.phase = 0 → x.keySlot = 0 ∧ x.inputSlot = 0 ∧ x.serverCommitted = false
  nonAbsentKeyAndInputPos : x.phase ≠ 0 → x.keySlot ≠ 0 ∧ x.inputSlot ≠ 0
  completeCommitted : x.phase = 2 → x.serverCommitted = true
  failedUncommitted : x.phase = 3 → x.serverCommitted = false

def Inv (pm : Params) (s : State) : Prop :=
  M.StateConforms pm s ∧ ∀ x, s = enc x → Props x

theorem init (pm : Params) : Inv pm (initial M pm) := by
  refine ⟨initial_conforms wellTyped pm, fun x hx => ?_⟩
  have : x = ⟨0, 0, 0, 0, false⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  props_close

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
  · by_cases hp1 : x.phase = 1 <;> props_close
  · props_close
  · cases fm <;> props_close
  · props_close
  · cases fm <;> props_close
  · props_close
  · props_close
  · props_close

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {pm : Params} {s : State} (h : Reachable M pm s) : Inv pm s := cert.reachable h

theorem pending_preserves_key_and_input {pm : Params} {x y : Crr} {e : Event}
    (hks : x.keySlot ≤ pm "maxKey") (his : x.inputSlot ≤ pm "maxKey") (hp : x.phase = 1)
    (h : step M pm (enc x) e = some (enc y)) :
    y.keySlot = x.keySlot ∧ y.inputSlot = x.inputSlot := by
  rcases accepted_result hks his h with
      ⟨_, _, -, _, _, _, _, _, hs⟩ | ⟨-, _, _, hs⟩ | ⟨_, -, _, _, _, hs⟩ | ⟨-, _, _, _, hs⟩ |
      ⟨_, -, _, _, hs⟩ | ⟨-, _, _, hs⟩ | ⟨-, _, _, _, hs⟩ | ⟨-, _, _, hs⟩ <;>
    (obtain rfl := enc_inj hs; simp [hp])

theorem pending_preserves_key {pm : Params} {x y : Crr} {e : Event}
    (hks : x.keySlot ≤ pm "maxKey") (his : x.inputSlot ≤ pm "maxKey") (hp : x.phase = 1)
    (h : step M pm (enc x) e = some (enc y)) : y.keySlot = x.keySlot :=
  (pending_preserves_key_and_input hks his hp h).1

theorem recover_noop_unless_pending (pm : Params) (x : Crr) (hne : x.phase ≠ 1) :
    step M pm (enc x) ⟨"beginRecover", []⟩ = none := by
  rw [step_beginRecover]; simp [hne]

theorem inspect_miss_resends_same_key (pm : Params) (x : Crr)
    (hc : x.call = 1) (hp : x.phase = 1) (hsc : x.serverCommitted = false) :
    step M pm (enc x) ⟨"inspectMiss", []⟩ = some (enc { x with call := 2 }) := by
  rw [step_inspectMiss]; simp [hc, hp, hsc]

theorem lost_commit_recovers_to_complete (pm : Params) (x : Crr)
    (hc : x.call = 0) (hp : x.phase = 1) (hsc : x.serverCommitted = true) :
    step M pm (enc x) ⟨"beginRecover", []⟩ = some (enc { x with call := 1 }) ∧
    step M pm (enc { x with call := 1 }) ⟨"inspectHit", [boolV true]⟩ =
      some (enc { x with phase := 2, call := 0 }) :=
  ⟨by rw [step_beginRecover]; simp [hc, hp], by rw [step_inspectHit]; simp [hp, hsc]⟩

theorem transient_keeps_pending (pm : Params) (x : Crr)
    (hp : x.phase = 1) (hc : x.call = 1 ∨ x.call = 2) :
    step M pm (enc x) ⟨"sendTransient", []⟩ = some (enc { x with call := 0 }) := by
  rw [step_sendTransient]; simp [hp, hc]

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

private def p2 : Params := fun _ => 2

theorem witness_inspect_miss_resends_same_key :
    Reachable M p2 (enc ⟨2, 0, 1, 1, true⟩) := by
  have h0 : Reachable M p2 (enc ⟨0, 0, 0, 0, false⟩) := .init
  have h1 : Reachable M p2 (enc ⟨1, 2, 1, 1, false⟩) :=
    .step _ h0 (by rw [step_beginSend p2 _ (by decide) (by decide) 1 1]; rfl)
  have h2 : Reachable M p2 (enc ⟨1, 0, 1, 1, false⟩) :=
    .step _ h1 (by rw [step_sendTransient]; rfl)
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
