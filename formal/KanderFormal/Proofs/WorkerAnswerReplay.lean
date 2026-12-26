import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.WorkerAnswerReplay

namespace KanderFormal.Proofs.WorkerAnswerReplay

open KanderFormal KanderFormal.Machines.WorkerAnswerReplay KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := workerAnswerReplayMachine

theorem wellTyped : M.wellTyped = true := by decide

structure War where
  attempt : Nat
  openKind : Nat
  rebuilt : Bool
  fbUsed : Bool
  closedRej : Bool
  tableRebuilt : Bool
  srv : Nat
  deriving DecidableEq, Repr

def enc (x : War) : State :=
  [("attempt", enumV x.attempt), ("openKind", enumV x.openKind),
    ("rebuilt", boolV x.rebuilt), ("fbUsed", boolV x.fbUsed),
    ("closedRej", boolV x.closedRej), ("tableRebuilt", boolV x.tableRebuilt),
    ("srv", enumV x.srv)]

theorem enc_inj {x y : War} (h : enc x = enc y) : x = y := by
  prove_enc_inj enc

theorem shape {pm : Params} {s : State} (h : M.StateConforms pm s) :
    ∃ x, s = enc x ∧ x.attempt < 3 ∧ x.openKind < 3 ∧ x.srv < 4 := by
  prove_shape

theorem step_submit (pm : Params) (x : War) (k : Nat) (hk : k < 3) :
    step M pm (enc x) ⟨"submit", [enumV k]⟩ =
      if x.attempt = 0 ∧ (k ≠ 2 ∨ x.closedRej = false) then
        some (enc { x with attempt := 1, openKind := k, rebuilt := false, fbUsed := false })
      else none := by
  kander_step_simp [enc, hk]

theorem step_sendOk (pm : Params) (x : War) (hsrv : x.srv < 4) :
    step M pm (enc x) ⟨"sendOk", []⟩ =
      if x.attempt = 1 ∧ (x.rebuilt = true ∨ x.srv = 0) then
        some (enc { x with
          attempt := 0, rebuilt := false, fbUsed := false,
          closedRej := x.closedRej || decide (x.openKind = 2),
          srv := if x.rebuilt then x.srv
            else if x.openKind = 1 then 1
            else if x.openKind = 2 then 2
            else x.srv })
      else none := by
  kander_step_simp [enc, hsrv]
  cases hrb : x.rebuilt <;> by_cases hk1 : x.openKind = 1 <;> by_cases hk2 : x.openKind = 2 <;>
    simp [hk1, hk2, hsrv]

theorem step_sendRevConflict (pm : Params) (x : War) :
    step M pm (enc x) ⟨"sendRevConflict", []⟩ =
      if x.attempt = 1 ∧ x.openKind = 1 ∧ x.rebuilt = false ∧ x.fbUsed = false then
        some (enc { x with attempt := 2 })
      else none := by
  kander_step_simp [enc]

theorem step_fallbackResolve (pm : Params) (x : War) :
    step M pm (enc x) ⟨"fallbackResolve", []⟩ =
      if x.attempt = 2 then
        some (enc { x with
          attempt := if x.srv = 0 then 1 else 0,
          fbUsed := decide (x.srv = 0) })
      else none := by
  kander_step_simp [enc]
  by_cases hs : x.srv = 0 <;> simp [hs]

theorem step_settleDrop (pm : Params) (x : War) :
    step M pm (enc x) ⟨"settleDrop", []⟩ =
      if x.attempt = 1 then
        some (enc { x with
          attempt := 0, rebuilt := false, fbUsed := false,
          closedRej := x.closedRej || decide (x.openKind = 2) })
      else none := by
  kander_step_simp [enc]

theorem step_holderDone (pm : Params) (x : War) :
    step M pm (enc x) ⟨"holderDone", []⟩ =
      if x.srv ≠ 3 then some (enc { x with srv := 3 }) else none := by
  kander_step_simp [enc]

theorem step_workerRestart (pm : Params) (x : War) :
    step M pm (enc x) ⟨"workerRestart", []⟩ =
      some (enc { x with attempt := 0, rebuilt := false, fbUsed := false, closedRej := false, tableRebuilt := false }) := by
  kander_step_simp [enc]

theorem step_rebuild (pm : Params) (x : War) :
    step M pm (enc x) ⟨"rebuild", []⟩ =
      if x.tableRebuilt = false ∧ x.attempt = 0 then
        some (enc { x with
          tableRebuilt := true,
          attempt := if x.srv = 3 then 0 else 1,
          openKind := if x.srv = 1 then 1 else if x.srv = 2 then 2 else 0,
          rebuilt := decide (x.srv ≠ 3),
          fbUsed := false })
      else none := by
  kander_step_simp [enc]
  by_cases hs3 : x.srv = 3 <;> by_cases hs1 : x.srv = 1 <;> by_cases hs2 : x.srv = 2 <;>
    simp [hs3, hs1, hs2]

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = submitEvent ∨ ev = sendOkEvent ∨ ev = sendRevConflictEvent ∨ ev = fallbackResolveEvent ∨
    ev = settleDropEvent ∨ ev = holderDoneEvent ∨ ev = workerRestartEvent ∨ ev = rebuildEvent := by
  simpa [workerAnswerReplayMachine] using h

private theorem accepted_cases {pm : Params} {s s' : State} {e : Event} (h : step M pm s e = some s') :
    (∃ k, k < 3 ∧ e = ⟨"submit", [enumV k]⟩) ∨ e = ⟨"sendOk", []⟩ ∨ e = ⟨"sendRevConflict", []⟩ ∨
    e = ⟨"fallbackResolve", []⟩ ∨ e = ⟨"settleDrop", []⟩ ∨ e = ⟨"holderDone", []⟩ ∨
    e = ⟨"workerRestart", []⟩ ∨ e = ⟨"rebuild", []⟩ := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

theorem accepted_result {pm : Params} {x : War} {e : Event} {s' : State}
    (hsrv : x.srv < 4) (h : step M pm (enc x) e = some s') :
    (∃ k, k < 3 ∧ e = ⟨"submit", [enumV k]⟩ ∧ x.attempt = 0 ∧ (k ≠ 2 ∨ x.closedRej = false) ∧
      s' = enc { x with attempt := 1, openKind := k, rebuilt := false, fbUsed := false }) ∨
    (e = ⟨"sendOk", []⟩ ∧ x.attempt = 1 ∧ (x.rebuilt = true ∨ x.srv = 0) ∧
      s' = enc { x with
        attempt := 0, rebuilt := false, fbUsed := false,
        closedRej := x.closedRej || decide (x.openKind = 2),
        srv := if x.rebuilt then x.srv else if x.openKind = 1 then 1 else if x.openKind = 2 then 2 else x.srv }) ∨
    (e = ⟨"sendRevConflict", []⟩ ∧ x.attempt = 1 ∧ x.openKind = 1 ∧ x.rebuilt = false ∧ x.fbUsed = false ∧
      s' = enc { x with attempt := 2 }) ∨
    (e = ⟨"fallbackResolve", []⟩ ∧ x.attempt = 2 ∧
      s' = enc { x with attempt := if x.srv = 0 then 1 else 0, fbUsed := decide (x.srv = 0) }) ∨
    (e = ⟨"settleDrop", []⟩ ∧ x.attempt = 1 ∧
      s' = enc { x with
        attempt := 0, rebuilt := false, fbUsed := false,
        closedRej := x.closedRej || decide (x.openKind = 2) }) ∨
    (e = ⟨"holderDone", []⟩ ∧ x.srv ≠ 3 ∧ s' = enc { x with srv := 3 }) ∨
    (e = ⟨"workerRestart", []⟩ ∧
      s' = enc { x with attempt := 0, rebuilt := false, fbUsed := false, closedRej := false, tableRebuilt := false }) ∨
    (e = ⟨"rebuild", []⟩ ∧ x.tableRebuilt = false ∧ x.attempt = 0 ∧
      s' = enc { x with
        tableRebuilt := true,
        attempt := if x.srv = 3 then 0 else 1,
        openKind := if x.srv = 1 then 1 else if x.srv = 2 then 2 else 0,
        rebuilt := decide (x.srv ≠ 3), fbUsed := false }) := by
  rcases accepted_cases h with ⟨k, hk, rfl⟩ | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · rw [step_submit pm x k hk] at h; obtain ⟨⟨c1, c2⟩, rfl⟩ := ite_some_enc h; exact .inl ⟨k, hk, rfl, c1, c2, rfl⟩
  · rw [step_sendOk pm x hsrv] at h; obtain ⟨⟨c1, c2⟩, rfl⟩ := ite_some_enc h; exact .inr (.inl ⟨rfl, c1, c2, rfl⟩)
  · rw [step_sendRevConflict] at h; obtain ⟨⟨c1, c2, c3, c4⟩, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inl ⟨rfl, c1, c2, c3, c4, rfl⟩))
  · rw [step_fallbackResolve] at h; obtain ⟨c1, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inr (.inl ⟨rfl, c1, rfl⟩)))
  · rw [step_settleDrop] at h; obtain ⟨c1, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inr (.inr (.inl ⟨rfl, c1, rfl⟩))))
  · rw [step_holderDone] at h; obtain ⟨c1, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inr (.inr (.inr (.inl ⟨rfl, c1, rfl⟩)))))
  · rw [step_workerRestart] at h; cases h; exact .inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨rfl, rfl⟩))))))
  · rw [step_rebuild] at h; obtain ⟨⟨c1, c2⟩, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inr (.inr (.inr (.inr (.inr ⟨rfl, c1, c2, rfl⟩))))))

structure Props (x : War) : Prop where
  noneClean : x.attempt = 0 → x.rebuilt = false ∧ x.fbUsed = false
  fbWaitInv : x.attempt = 2 → x.openKind = 1 ∧ x.rebuilt = false ∧ x.fbUsed = false
  rebuiltInv : x.rebuilt = true → x.attempt = 1 ∧ x.fbUsed = false ∧ x.tableRebuilt = true
  fbUsedInv : x.fbUsed = true → x.attempt = 1 ∧ x.openKind = 1 ∧ x.rebuilt = false

def Inv (pm : Params) (s : State) : Prop :=
  M.StateConforms pm s ∧ ∀ x, s = enc x → Props x

theorem init (pm : Params) : Inv pm (initial M pm) := by
  refine ⟨initial_conforms wellTyped pm, fun x hx => ?_⟩
  have : x = ⟨0, 0, false, false, false, false, 0⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  props_close

theorem step_inv (pm : Params) (s s' : State) (e : Event) (hi : Inv pm s)
    (h : KanderFormal.step M pm s e = some s') : Inv pm s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, -, -, hsrv⟩ := shape hc
  obtain ⟨hNC, hFW, hRb, hFU⟩ := hp x rfl
  intro y hy
  rcases accepted_result hsrv h with
      ⟨k, hk, -, c1, c2, rfl⟩ | ⟨-, c1, c2, rfl⟩ | ⟨-, c1, c2, c3, c4, rfl⟩ |
      ⟨-, c1, rfl⟩ | ⟨-, c1, rfl⟩ | ⟨-, c1, rfl⟩ | ⟨-, rfl⟩ | ⟨-, c1, c2, rfl⟩ <;>
    obtain rfl := enc_inj hy
  · props_close
  · props_close
  · props_close
  · obtain ⟨hk1, hrb0, _⟩ := hFW c1
    by_cases hs : x.srv = 0 <;> props_close
  · props_close
  · exact ⟨hNC, hFW, hRb, hFU⟩
  · props_close
  · by_cases hs3 : x.srv = 3 <;> props_close

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {pm : Params} {s : State} (h : Reachable M pm s) : Inv pm s := cert.reachable h

theorem single_open_attempt (pm : Params) (x : War) (ho : x.attempt ≠ 0) (k : Nat) (hk : k < 3) :
    step M pm (enc x) ⟨"submit", [enumV k]⟩ = none := by
  rw [step_submit pm x k hk]; simp [ho]

theorem closed_rejection_blocks_resubmit (pm : Params) (x : War) (hc : x.closedRej = true) :
    step M pm (enc x) ⟨"submit", [enumV 2]⟩ = none := by
  rw [step_submit pm x 2 (by decide)]; simp [hc]

theorem fallback_at_most_once (pm : Params) (x : War) (hf : x.fbUsed = true) :
    step M pm (enc x) ⟨"sendRevConflict", []⟩ = none := by
  rw [step_sendRevConflict]; simp [hf]

theorem fallback_requires_non_rebuilt_result_and_active_note (pm : Params) (x : War) :
    (step M pm (enc x) ⟨"sendRevConflict", []⟩ ≠ none ↔
      x.attempt = 1 ∧ x.openKind = 1 ∧ x.rebuilt = false ∧ x.fbUsed = false) ∧
    (x.attempt = 2 → x.srv ≠ 0 →
      step M pm (enc x) ⟨"fallbackResolve", []⟩ = some (enc { x with attempt := 0, fbUsed := false })) :=
  ⟨by rw [step_sendRevConflict]; exact ite_ne_none_iff,
   fun ha hs => by rw [step_fallbackResolve]; simp [ha, hs]⟩

theorem rebuilt_never_mutates_srv {pm : Params} {x y : War} {e : Event}
    (hr : Reachable M pm (enc x)) (hrb : x.rebuilt = true) (hne : e ≠ ⟨"holderDone", []⟩)
    (h : step M pm (enc x) e = some (enc y)) :
    y.srv = x.srv ∧ step M pm (enc x) ⟨"sendRevConflict", []⟩ = none := by
  obtain ⟨hc, hp⟩ := reachable_inv hr
  obtain ⟨_, heq, -, -, hsrv⟩ := shape hc
  obtain rfl := enc_inj heq
  refine ⟨?_, by rw [step_sendRevConflict]; simp [hrb]⟩
  have ha1 := ((hp x rfl).rebuiltInv hrb).1
  rcases accepted_result hsrv h with
      ⟨_, _, -, c1, -, hs⟩ | ⟨-, -, -, hs⟩ | ⟨-, -, -, c3, -, hs⟩ |
      ⟨-, c1, hs⟩ | ⟨-, -, hs⟩ | ⟨he, -, _⟩ | ⟨-, hs⟩ | ⟨-, -, c2, hs⟩
  · omega
  · obtain rfl := enc_inj hs; simp [hrb]
  · rw [hrb] at c3; cases c3
  · omega
  · obtain rfl := enc_inj hs; rfl
  · exact absurd he hne
  · obtain rfl := enc_inj hs; rfl
  · omega

theorem holder_done_drops_fallback {pm : Params} {x y : War} {e : Event}
    (hsrv : x.srv = 3) (h : step M pm (enc x) e = some (enc y)) :
    y.srv = 3 := by
  rcases accepted_result (by omega : x.srv < 4) h with
      ⟨_, _, -, -, -, hs⟩ | ⟨-, -, c2, hs⟩ | ⟨-, -, -, -, -, hs⟩ |
      ⟨-, -, hs⟩ | ⟨-, -, hs⟩ | ⟨-, c1, _⟩ | ⟨-, hs⟩ | ⟨-, -, -, hs⟩
  all_goals first
    | exact absurd hsrv c1
    | (obtain rfl := enc_inj hs; exact hsrv)
    | (obtain rfl := enc_inj hs; rcases c2 with hrb | hs0 <;> simp_all)

private def p0 : Params := fun _ => 0

theorem witness_fallback_single_round :
    ∃ x, Reachable M p0 (enc x) ∧ x.attempt = 1 ∧ x.fbUsed = true ∧
      step M p0 (enc x) ⟨"sendRevConflict", []⟩ = none := by
  have h0 : Reachable M p0 (enc ⟨0, 0, false, false, false, false, 0⟩) := .init
  have h1 : Reachable M p0 (enc ⟨1, 1, false, false, false, false, 0⟩) :=
    .step _ h0 (by rw [step_submit p0 _ 1 (by decide)]; rfl)
  have h2 : Reachable M p0 (enc ⟨2, 1, false, false, false, false, 0⟩) :=
    .step _ h1 (by rw [step_sendRevConflict]; rfl)
  have h3 : Reachable M p0 (enc ⟨1, 1, false, true, false, false, 0⟩) :=
    .step _ h2 (by rw [step_fallbackResolve]; rfl)
  exact ⟨_, h3, rfl, rfl, fallback_at_most_once p0 _ rfl⟩

theorem witness_holder_done_drops_fallback :
    Reachable M p0 (enc ⟨0, 1, false, false, false, false, 3⟩) := by
  have h0 : Reachable M p0 (enc ⟨0, 0, false, false, false, false, 0⟩) := .init
  have h1 : Reachable M p0 (enc ⟨1, 1, false, false, false, false, 0⟩) :=
    .step _ h0 (by rw [step_submit p0 _ 1 (by decide)]; rfl)
  have h2 : Reachable M p0 (enc ⟨2, 1, false, false, false, false, 0⟩) :=
    .step _ h1 (by rw [step_sendRevConflict]; rfl)
  have h3 : Reachable M p0 (enc ⟨2, 1, false, false, false, false, 3⟩) :=
    .step _ h2 (by rw [step_holderDone]; rfl)
  exact .step _ h3 (by rw [step_fallbackResolve]; rfl)

theorem witness_restart_rebuild_replays_without_mutation :
    Reachable M p0 (enc ⟨0, 1, false, false, false, true, 1⟩) := by
  have h0 : Reachable M p0 (enc ⟨0, 0, false, false, false, false, 0⟩) := .init
  have h1 : Reachable M p0 (enc ⟨1, 1, false, false, false, false, 0⟩) :=
    .step _ h0 (by rw [step_submit p0 _ 1 (by decide)]; rfl)
  have h2 : Reachable M p0 (enc ⟨0, 1, false, false, false, false, 1⟩) :=
    .step _ h1 (by rw [step_sendOk p0 _ (by decide)]; rfl)
  have h3 : Reachable M p0 (enc ⟨0, 1, false, false, false, false, 1⟩) :=
    .step _ h2 (by rw [step_workerRestart])
  have h4 : Reachable M p0 (enc ⟨1, 1, true, false, false, true, 1⟩) :=
    .step _ h3 (by rw [step_rebuild]; rfl)
  exact .step _ h4 (by rw [step_sendOk p0 _ (by decide)]; rfl)

theorem witness_closed_rejection_blocks_resubmit :
    ∃ x, Reachable M p0 (enc x) ∧ x.closedRej = true ∧
      step M p0 (enc x) ⟨"submit", [enumV 2]⟩ = none := by
  have h0 : Reachable M p0 (enc ⟨0, 0, false, false, false, false, 0⟩) := .init
  have h1 : Reachable M p0 (enc ⟨1, 2, false, false, false, false, 0⟩) :=
    .step _ h0 (by rw [step_submit p0 _ 2 (by decide)]; rfl)
  have h2 : Reachable M p0 (enc ⟨0, 2, false, false, true, false, 0⟩) :=
    .step _ h1 (by rw [step_settleDrop]; rfl)
  exact ⟨_, h2, rfl, closed_rejection_blocks_resubmit p0 _ rfl⟩

theorem neg_rebuilt_fallback_refused (pm : Params) (x : War) (hrb : x.rebuilt = true) :
    step M pm (enc x) ⟨"sendRevConflict", []⟩ = none := by
  rw [step_sendRevConflict]; simp [hrb]

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_inv,
  ``single_open_attempt,
  ``closed_rejection_blocks_resubmit,
  ``fallback_at_most_once,
  ``fallback_requires_non_rebuilt_result_and_active_note,
  ``rebuilt_never_mutates_srv,
  ``holder_done_drops_fallback,
  ``witness_fallback_single_round,
  ``witness_holder_done_drops_fallback,
  ``witness_restart_rebuild_replays_without_mutation,
  ``witness_closed_rejection_blocks_resubmit,
  ``neg_rebuilt_fallback_refused
]

end KanderFormal.Proofs.WorkerAnswerReplay
