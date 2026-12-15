import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ClientLaunchReceipt

namespace KanderFormal.Proofs.ClientLaunchReceipt
open KanderFormal KanderFormal.Machines.ClientLaunchReceipt KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem wellTyped : receipt.wellTyped = true := by decide
theorem controlWellTyped : control.wellTyped = true := by decide

structure Snapshot where
  phase : Nat
  command : Nat
  allocation : Nat
  window : Bool

def enc (x : Snapshot) : State :=
  [("phase", enumV x.phase), ("command", enumV x.command),
   ("allocation", enumV x.allocation), ("windowRecorded", boolV x.window)]

private theorem shape {p : Params} {s : State} (h : receipt.StateConforms p s) :
    ∃ x, s = enc x ∧ x.phase < 11 ∧ x.command < 3 ∧ x.allocation < 3 := by
  prove_shape

theorem reachable_snapshot {p : Params} {s : State} (h : Reachable receipt p s) :
    ∃ x, s = enc x ∧ x.phase < 11 ∧ x.command < 3 ∧ x.allocation < 3 := by
  apply shape
  induction h with
  | init => exact initial_conforms wellTyped p
  | step _ _ hs ih => exact step_preserves_conforms ih hs

theorem step_prepare (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"prepare", []⟩ =
      if x.phase = 0 ∧ x.command = 0 then
        some (enc { x with phase := 1 }) else none := by
  kander_step_simp [enc]

theorem step_beginAllocate (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"beginAllocate", []⟩ =
      if x.phase = 1 ∧ x.command = 0 then
        some (enc { x with phase := 2 }) else none := by
  kander_step_simp [enc]

theorem step_readyAllocate (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"readyAllocate", []⟩ =
      if x.phase = 2 then
        some (enc { x with phase := 3 }) else none := by
  kander_step_simp [enc]

theorem step_claimPending (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"claimPending", []⟩ =
      if (x.phase = 1 ∨ x.phase = 3) ∧ x.command = 0 then
        some (enc { x with phase := 4, command := 1 }) else none := by
  kander_step_simp [enc]

theorem step_beginDeferred (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"beginDeferred", []⟩ =
      if x.phase = 4 ∧ x.command = 1 ∧ x.allocation = 0 then
        some (enc { x with allocation := 1 }) else none := by
  kander_step_simp [enc]

theorem step_readyDeferred (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"readyDeferred", []⟩ =
      if x.phase = 4 ∧ x.command = 1 ∧ x.allocation = 1 then
        some (enc { x with allocation := 2 }) else none := by
  kander_step_simp [enc]

theorem step_enterLaunching (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"enterLaunching", []⟩ =
      if x.phase = 4 ∧ x.command = 1 ∧ x.allocation ≠ 1 then
        some (enc { x with phase := 5 }) else none := by
  kander_step_simp [enc]

theorem step_markCommandSent (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"markCommandSent", []⟩ =
      if x.phase = 5 ∧ x.command = 1 then
        some (enc { x with command := 2 }) else none := by
  kander_step_simp [enc]

theorem step_recordWindow (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"recordWindow", []⟩ =
      if x.phase = 4 ∨ x.phase = 5 ∨ x.phase = 6 then
        some (enc { x with window := true }) else none := by
  kander_step_simp [enc]

theorem step_enterPromptAttempted (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"enterPromptAttempted", []⟩ =
      if x.phase = 5 ∧ x.command = 2 then
        some (enc { x with phase := 6 }) else none := by
  kander_step_simp [enc]

theorem step_complete (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"complete", []⟩ =
      if (x.phase = 5 ∨ x.phase = 6) ∧ x.command = 2 then
        some (enc { x with phase := 7 }) else none := by
  kander_step_simp [enc]

theorem step_fail (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"fail", []⟩ =
      if x.phase = 4 ∨ x.phase = 5 then
        some (enc { x with phase := 8 }) else none := by
  kander_step_simp [enc]

theorem step_autoFail (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"autoFail", []⟩ =
      if (x.phase = 4 ∨ x.phase = 5) ∧ x.command = 1 ∧ x.window = false then
        some (enc {x with phase := 8}) else none := by
  kander_step_simp [enc]

theorem step_unresolve (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"unresolve", []⟩ =
      if (x.phase = 4 ∨ x.phase = 5) ∨ x.phase = 6 ∨ x.phase = 10 ∨ x.phase = 9 then
        some (enc { x with phase := 9 }) else none := by
  kander_step_simp [enc]

theorem pre_command_spec (p : Params) (x : Snapshot) :
    evalQuery receipt p (enc x) preCommandQuery =
      some (boolV (decide (x.phase = 4 ∨ x.phase = 5))) := by
  kander_step_simp [evalQuery, preCommandQuery, enc]

theorem startable_spec (p : Params) (x : Snapshot) :
    evalQuery receipt p (enc x) startableQuery =
      some (boolV (decide ((x.phase = 1 ∨ x.phase = 3) ∧ x.command = 0))) := by
  kander_step_simp [evalQuery, startableQuery, enc]

private theorem event_cases {ev : EventDecl} (h : ev ∈ receipt.events) :
    ev = prepare ∨
    ev = beginAllocate ∨
    ev = readyAllocate ∨
    ev = claimPending ∨
    ev = beginDeferred ∨
    ev = readyDeferred ∨
    ev = enterLaunching ∨
    ev = markCommandSent ∨
    ev = recordWindow ∨
    ev = enterPromptAttempted ∨
    ev = complete ∨
    ev = Machines.ClientLaunchReceipt.fail ∨
    ev = autoFail ∨
    ev = unresolve := by
  simpa [receipt] using h

theorem sent_sticky {p : Params} {x : Snapshot} {e : Event} {s : State}
    (hx : x.command = 2) (h : step receipt p (enc x) e = some s) :
    ∃ y, s = enc y ∧ y.command = 2 := by
  obtain ⟨ev, args, hm, hn, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hn hb
  subst hn
  rcases event_cases hm with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    obtain ⟨rfl, -⟩ := bindArgs_nil hb
  · change step receipt p (enc x) ⟨"prepare", []⟩ = some s at h; rw [step_prepare] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, hx⟩
  · change step receipt p (enc x) ⟨"beginAllocate", []⟩ = some s at h; rw [step_beginAllocate] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, hx⟩
  · change step receipt p (enc x) ⟨"readyAllocate", []⟩ = some s at h; rw [step_readyAllocate] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, hx⟩
  · change step receipt p (enc x) ⟨"claimPending", []⟩ = some s at h; rw [step_claimPending] at h; obtain ⟨hg, _⟩ := ite_some_enc h; omega
  · change step receipt p (enc x) ⟨"beginDeferred", []⟩ = some s at h; rw [step_beginDeferred] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, hx⟩
  · change step receipt p (enc x) ⟨"readyDeferred", []⟩ = some s at h; rw [step_readyDeferred] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, hx⟩
  · change step receipt p (enc x) ⟨"enterLaunching", []⟩ = some s at h; rw [step_enterLaunching] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, hx⟩
  · change step receipt p (enc x) ⟨"markCommandSent", []⟩ = some s at h; rw [step_markCommandSent] at h; obtain ⟨hg, _⟩ := ite_some_enc h; omega
  · change step receipt p (enc x) ⟨"recordWindow", []⟩ = some s at h; rw [step_recordWindow] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, hx⟩
  · change step receipt p (enc x) ⟨"enterPromptAttempted", []⟩ = some s at h; rw [step_enterPromptAttempted] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, hx⟩
  · change step receipt p (enc x) ⟨"complete", []⟩ = some s at h; rw [step_complete] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, hx⟩
  · change step receipt p (enc x) ⟨"fail", []⟩ = some s at h; rw [step_fail] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, hx⟩
  · change step receipt p (enc x) ⟨"autoFail", []⟩ = some s at h; rw [step_autoFail] at h; obtain ⟨hg, _⟩ := ite_some_enc h; omega
  · change step receipt p (enc x) ⟨"unresolve", []⟩ = some s at h; rw [step_unresolve] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, hx⟩

theorem no_duplicate_executor_launch {p : Params} {x : Snapshot} {s : State}
    (first : step receipt p (enc x) ⟨"markCommandSent", []⟩ = some s)
    (n : Nat) (states : Nat → State) (start : states 0 = s)
    (trace : ∀ i < n, ∃ e, step receipt p (states i) e = some (states (i+1))) :
    step receipt p (states n) ⟨"markCommandSent", []⟩ = none := by
  have sticky : ∀ i ≤ n, ∃ y, states i = enc y ∧ y.command = 2 := by
    intro i hi
    induction i with
    | zero =>
      rw [step_markCommandSent] at first
      obtain ⟨_, h1⟩ := ite_some_enc first
      exact ⟨_, start.trans h1, rfl⟩
    | succ i ih =>
      obtain ⟨y, hy, hc⟩ := ih (by omega)
      obtain ⟨e, he⟩ := trace i (by omega)
      rw [hy] at he
      exact sent_sticky hc he
  obtain ⟨y, hy, hc⟩ := sticky n (by omega)
  rw [hy, step_markCommandSent]
  simp [hc]

def audited : List Lean.Name := [
  ``wellTyped, ``reachable_snapshot,
  ``pre_command_spec,
  ``startable_spec,
  ``sent_sticky,
  ``no_duplicate_executor_launch,
  ``step_prepare,
  ``step_beginAllocate,
  ``step_readyAllocate,
  ``step_claimPending,
  ``step_beginDeferred,
  ``step_readyDeferred,
  ``step_enterLaunching,
  ``step_markCommandSent,
  ``step_recordWindow,
  ``step_enterPromptAttempted,
  ``step_complete,
  ``step_fail,
  ``step_autoFail, ``step_unresolve]

end KanderFormal.Proofs.ClientLaunchReceipt
