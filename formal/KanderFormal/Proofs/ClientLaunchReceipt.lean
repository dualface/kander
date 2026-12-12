import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.ClientLaunchReceipt

namespace KanderFormal.Proofs.ClientLaunchReceipt
open KanderFormal KanderFormal.Machines.ClientLaunchReceipt KanderFormal.Proofs.Scalar

set_option maxHeartbeats 1500000
set_option maxRecDepth 4096

theorem wellTyped : receipt.wellTyped = true := by decide
theorem controlWellTyped : control.wellTyped = true := by decide

/-- Indices follow the phase, command and allocation enums in the machine. -/
structure Snapshot where
  phase : Nat
  command : Nat
  allocation : Nat
  window : Bool

def enc (x : Snapshot) : State :=
  [("phase", enumV x.phase), ("command", enumV x.command),
   ("allocation", enumV x.allocation), ("windowRecorded", boolV x.window)]

private theorem ty_phase : receipt.fieldTy "phase" = some (.scalar (.enum "phase")) := rfl
private theorem size_phase : receipt.enumSize "phase" = some 11 := rfl
private theorem ctors_phase : receipt.ctorsOf "phase" = some ["absent", "prepared", "allocatingSession", "sessionReady", "claimPending", "launching", "promptAttempted", "complete", "failed", "unresolved", "unknown"] := rfl
private theorem ty_command : receipt.fieldTy "command" = some (.scalar (.enum "command")) := rfl
private theorem size_command : receipt.enumSize "command" = some 3 := rfl
private theorem ctors_command : receipt.ctorsOf "command" = some ["unset", "pending", "sent"] := rfl
private theorem ty_allocation : receipt.fieldTy "allocation" = some (.scalar (.enum "allocation")) := rfl
private theorem size_allocation : receipt.enumSize "allocation" = some 3 := rfl
private theorem ctors_allocation : receipt.ctorsOf "allocation" = some ["none", "allocating", "ready"] := rfl
private theorem ty_window : receipt.fieldTy "windowRecorded" = some (.scalar .bool) := rfl

/-- Every reachable state, including a launch interrupted after the
window write, has the shape used by the transition and restart theorems. -/
theorem reachable_snapshot {p : Params} {s : State} (h : Reachable receipt p s) :
    ∃ x, s = enc x ∧ x.phase < 11 ∧ x.command < 3 ∧ x.allocation < 3 := by
  have valid : receipt.StateConforms p s := by
    induction h with
    | init => exact initial_conforms wellTyped p
    | step _ _ hs ih => exact step_preserves_conforms ih hs
  obtain ⟨hn, hc⟩ := valid
  match s, hn with
  | [(_, v1), (_, v2), (_, v3), (_, v4)], hn =>
    simp [receipt] at hn
    obtain ⟨rfl, rfl, rfl, rfl⟩ := hn
    obtain ⟨t1, ht1, c1⟩ := hc "phase" v1 (by simp [lookup])
    obtain ⟨t2, ht2, c2⟩ := hc "command" v2 (by simp [lookup])
    obtain ⟨t3, ht3, c3⟩ := hc "allocation" v3 (by simp [lookup])
    obtain ⟨t4, ht4, c4⟩ := hc "windowRecorded" v4 (by simp [lookup])
    cases ty_phase.symm.trans ht1
    cases ty_command.symm.trans ht2
    cases ty_allocation.symm.trans ht3
    cases ty_window.symm.trans ht4
    obtain ⟨a, rfl, ha⟩ := conforms_enum size_phase c1
    obtain ⟨b, rfl, hb⟩ := conforms_enum size_command c2
    obtain ⟨c, rfl, halloc⟩ := conforms_enum size_allocation c3
    obtain ⟨w, rfl⟩ := conforms_bool c4
    exact ⟨⟨a,b,c,w⟩, rfl, ha, hb, halloc⟩

macro "receipt_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, ty_phase, size_phase, ctors_phase, ty_command, size_command, ctors_command, ty_allocation, size_allocation, ctors_allocation,
      ty_window, lookup, transition, lit, atPhase, cmd, alloc, startable, live, beforeSend,
      bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, boolAnd, boolOr, boolNot,
      indexOf, enumV, boolV, evalAssigns, applyUpdates, enc, $ts,*])

private theorem find_prepare : receipt.findEvent "prepare" = some prepare := rfl

theorem step_prepare (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"prepare", []⟩ =
      if x.phase = 0 ∧ x.command = 0 then
        some (enc { x with phase := 1 }) else none := by
  receipt_simp [find_prepare, prepare]

private theorem find_beginAllocate : receipt.findEvent "beginAllocate" = some beginAllocate := rfl

theorem step_beginAllocate (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"beginAllocate", []⟩ =
      if x.phase = 1 ∧ x.command = 0 then
        some (enc { x with phase := 2 }) else none := by
  receipt_simp [find_beginAllocate, beginAllocate]

private theorem find_readyAllocate : receipt.findEvent "readyAllocate" = some readyAllocate := rfl

theorem step_readyAllocate (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"readyAllocate", []⟩ =
      if x.phase = 2 then
        some (enc { x with phase := 3 }) else none := by
  receipt_simp [find_readyAllocate, readyAllocate]

private theorem find_claimPending : receipt.findEvent "claimPending" = some claimPending := rfl

theorem step_claimPending (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"claimPending", []⟩ =
      if (x.phase = 1 ∨ x.phase = 3) ∧ x.command = 0 then
        some (enc { x with phase := 4, command := 1 }) else none := by
  receipt_simp [find_claimPending, claimPending]

private theorem find_beginDeferred : receipt.findEvent "beginDeferred" = some beginDeferred := rfl

theorem step_beginDeferred (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"beginDeferred", []⟩ =
      if x.phase = 4 ∧ x.command = 1 ∧ x.allocation = 0 then
        some (enc { x with allocation := 1 }) else none := by
  receipt_simp [find_beginDeferred, beginDeferred]

private theorem find_readyDeferred : receipt.findEvent "readyDeferred" = some readyDeferred := rfl

theorem step_readyDeferred (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"readyDeferred", []⟩ =
      if x.phase = 4 ∧ x.command = 1 ∧ x.allocation = 1 then
        some (enc { x with allocation := 2 }) else none := by
  receipt_simp [find_readyDeferred, readyDeferred]

private theorem find_enterLaunching : receipt.findEvent "enterLaunching" = some enterLaunching := rfl

theorem step_enterLaunching (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"enterLaunching", []⟩ =
      if x.phase = 4 ∧ x.command = 1 ∧ x.allocation ≠ 1 then
        some (enc { x with phase := 5 }) else none := by
  receipt_simp [find_enterLaunching, enterLaunching]

private theorem find_markCommandSent : receipt.findEvent "markCommandSent" = some markCommandSent := rfl

theorem step_markCommandSent (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"markCommandSent", []⟩ =
      if x.phase = 5 ∧ x.command = 1 then
        some (enc { x with command := 2 }) else none := by
  receipt_simp [find_markCommandSent, markCommandSent]

private theorem find_recordWindow : receipt.findEvent "recordWindow" = some recordWindow := rfl

theorem step_recordWindow (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"recordWindow", []⟩ =
      if x.phase = 4 ∨ x.phase = 5 ∨ x.phase = 6 then
        some (enc { x with window := true }) else none := by
  receipt_simp [find_recordWindow, recordWindow]

private theorem find_enterPromptAttempted : receipt.findEvent "enterPromptAttempted" = some enterPromptAttempted := rfl

theorem step_enterPromptAttempted (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"enterPromptAttempted", []⟩ =
      if x.phase = 5 ∧ x.command = 2 then
        some (enc { x with phase := 6 }) else none := by
  receipt_simp [find_enterPromptAttempted, enterPromptAttempted]

private theorem find_complete : receipt.findEvent "complete" = some complete := rfl

theorem step_complete (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"complete", []⟩ =
      if (x.phase = 5 ∨ x.phase = 6) ∧ x.command = 2 then
        some (enc { x with phase := 7 }) else none := by
  receipt_simp [find_complete, complete]

private theorem find_fail : receipt.findEvent "fail" = some Machines.ClientLaunchReceipt.fail := rfl

theorem step_fail (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"fail", []⟩ =
      if x.phase = 4 ∨ x.phase = 5 then
        some (enc { x with phase := 8 }) else none := by
  receipt_simp [find_fail, Machines.ClientLaunchReceipt.fail]

private theorem find_autoFail : receipt.findEvent "autoFail" = some autoFail := rfl

theorem step_autoFail (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"autoFail", []⟩ =
      if (x.phase = 4 ∨ x.phase = 5) ∧ x.command = 1 ∧ x.window = false then
        some (enc {x with phase := 8}) else none := by
  receipt_simp [find_autoFail, autoFail]

private theorem find_unresolve : receipt.findEvent "unresolve" = some unresolve := rfl

theorem step_unresolve (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"unresolve", []⟩ =
      if (x.phase = 4 ∨ x.phase = 5) ∨ x.phase = 6 ∨ x.phase = 10 ∨ x.phase = 9 then
        some (enc { x with phase := 9 }) else none := by
  receipt_simp [find_unresolve, unresolve]

theorem pre_command_spec (p : Params) (x : Snapshot) :
    evalQuery receipt p (enc x) preCommandQuery =
      some (boolV (decide (x.phase = 4 ∨ x.phase = 5))) := by
  receipt_simp [evalQuery, preCommandQuery]

theorem startable_spec (p : Params) (x : Snapshot) :
    evalQuery receipt p (enc x) startableQuery =
      some (boolV (decide ((x.phase = 1 ∨ x.phase = 3) ∧ x.command = 0))) := by
  receipt_simp [evalQuery, startableQuery]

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

/-- No accepted event can erase the sent marker, even through a failure
or unresolved outcome. This also covers arbitrary malformed event arguments. -/
theorem sent_sticky {p : Params} {x : Snapshot} {e : Event} {s : State}
    (hx : x.command = 2) (h : step receipt p (enc x) e = some s) :
    ∃ y, s = enc y ∧ y.command = 2 := by
  obtain ⟨ev, args, hm, hn, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hn hb
  subst hn
  rcases event_cases hm with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    obtain ⟨rfl, -⟩ := bindArgs_nil hb
  · change step receipt p (enc x) ⟨"prepare", []⟩ = some s at h
    rw [step_prepare] at h
    split at h
    · cases h; exact ⟨_, rfl, hx⟩
    · cases h
  · change step receipt p (enc x) ⟨"beginAllocate", []⟩ = some s at h
    rw [step_beginAllocate] at h
    split at h
    · cases h; exact ⟨_, rfl, hx⟩
    · cases h
  · change step receipt p (enc x) ⟨"readyAllocate", []⟩ = some s at h
    rw [step_readyAllocate] at h
    split at h
    · cases h; exact ⟨_, rfl, hx⟩
    · cases h
  · change step receipt p (enc x) ⟨"claimPending", []⟩ = some s at h
    rw [step_claimPending] at h
    split at h
    · omega
    · cases h
  · change step receipt p (enc x) ⟨"beginDeferred", []⟩ = some s at h
    rw [step_beginDeferred] at h
    split at h
    · cases h; exact ⟨_, rfl, hx⟩
    · cases h
  · change step receipt p (enc x) ⟨"readyDeferred", []⟩ = some s at h
    rw [step_readyDeferred] at h
    split at h
    · cases h; exact ⟨_, rfl, hx⟩
    · cases h
  · change step receipt p (enc x) ⟨"enterLaunching", []⟩ = some s at h
    rw [step_enterLaunching] at h
    split at h
    · cases h; exact ⟨_, rfl, hx⟩
    · cases h
  · change step receipt p (enc x) ⟨"markCommandSent", []⟩ = some s at h
    rw [step_markCommandSent] at h
    split at h
    · omega
    · cases h
  · change step receipt p (enc x) ⟨"recordWindow", []⟩ = some s at h
    rw [step_recordWindow] at h
    split at h
    · cases h; exact ⟨_, rfl, hx⟩
    · cases h
  · change step receipt p (enc x) ⟨"enterPromptAttempted", []⟩ = some s at h
    rw [step_enterPromptAttempted] at h
    split at h
    · cases h; exact ⟨_, rfl, hx⟩
    · cases h
  · change step receipt p (enc x) ⟨"complete", []⟩ = some s at h
    rw [step_complete] at h
    split at h
    · cases h; exact ⟨_, rfl, hx⟩
    · cases h
  · change step receipt p (enc x) ⟨"fail", []⟩ = some s at h
    rw [step_fail] at h
    split at h
    · cases h; exact ⟨_, rfl, hx⟩
    · cases h
  · change step receipt p (enc x) ⟨"autoFail", []⟩ = some s at h
    rw [step_autoFail] at h
    split at h
    · omega
    · cases h
  · change step receipt p (enc x) ⟨"unresolve", []⟩ = some s at h
    rw [step_unresolve] at h
    split at h
    · cases h; exact ⟨_, rfl, hx⟩
    · cases h
/-- Any finite accepted suffix following command authorization still
rejects a second send, including arbitrary crash stutters. -/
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
      split at first
      · cases first; exact ⟨_, start, rfl⟩
      · cases first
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
