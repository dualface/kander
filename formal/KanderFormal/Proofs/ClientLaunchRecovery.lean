import KanderFormal.Proofs.ClientLaunchReceipt

/-! Agreement at every crash cut and progress after finitely many transient
failures. A failed attempt to read, flush or contact the service stutters at
the last durable snapshot. Once the required IO succeeds, the next decision
is deterministic. A live cleanup has distinct, positive closure evidence. -/
namespace KanderFormal.Proofs.ClientLaunchRecovery
open KanderFormal KanderFormal.Machines.ClientLaunchReceipt KanderFormal.Proofs.ClientLaunchReceipt

set_option maxHeartbeats 1500000
set_option maxRecDepth 4096

def outcome (i : Nat) : State := [("result", enumV i)]
def facts (locked pre window pending sent : Bool) : List Val :=
  [boolV locked, boolV pre, boolV window, boolV pending, boolV sent]

theorem recover_and_stop_proof_agree (p : Params) (i : Nat) (l b w c s : Bool) :
    step control p (outcome i) ⟨"evalStopProof", facts l b w c s⟩ =
    step control p (outcome i) ⟨"recoverOnRestart", facts l b w c s⟩ := by
  cases l <;> cases b <;> cases w <;> cases c <;> cases s <;> rfl

theorem proof_reason (p : Params) (i : Nat) (l b w c s : Bool) :
    step control p (outcome i) ⟨"evalStopProof", facts l b w c s⟩ =
      some (outcome (if !l then 1 else if w then 2 else if s then 3 else if !c then 4
        else if b then 5 else 0)) := by
  cases l <;> cases b <;> cases w <;> cases c <;> cases s <;> rfl

theorem stop_iff (p : Params) (i : Nat) (l b w c s : Bool) :
    step control p (outcome i) ⟨"recoverOnRestart", facts l b w c s⟩ = some (outcome 5) ↔
    l ∧ b ∧ w = false ∧ c ∧ s = false := by
  rw [← recover_and_stop_proof_agree, proof_reason]
  cases l <;> cases b <;> cases w <;> cases c <;> cases s <;> decide

def restart (p : Params) (x : Snapshot) (held : Bool) : Option State := do
  let .scalar (.bool pre) ← evalQuery receipt p (enc x) preCommandQuery | none
  step control p (initial control p) ⟨"recoverOnRestart",
    facts held pre x.window (decide (x.command = 1)) (decide (x.command = 2))⟩

theorem restart_iff (p : Params) (x : Snapshot) (held : Bool) :
    restart p x held = some (outcome 5) ↔
      held ∧ (x.phase = 4 ∨ x.phase = 5) ∧ x.window = false ∧ x.command = 1 := by
  unfold restart
  rw [pre_command_spec]
  change step control p (outcome 0) ⟨"recoverOnRestart",
    facts held (decide (x.phase = 4 ∨ x.phase = 5)) x.window
      (decide (x.command = 1)) (decide (x.command = 2))⟩ = some (outcome 5) ↔ _
  rw [stop_iff]
  simp
  omega

theorem automatic_failure_iff_stop (p : Params) (x : Snapshot) :
    step receipt p (enc x) ⟨"autoFail", []⟩ ≠ none ↔ restart p x true = some (outcome 5) := by
  rw [step_autoFail, restart_iff]
  simp [and_comm, and_assoc]
  omega

theorem sent_command_never_auto_rolled_back (p : Params) (x : Snapshot) (held : Bool)
    (sent : x.command = 2) : restart p x held ≠ some (outcome 5) := by
  rw [Ne, restart_iff]
  simp [sent]

theorem select_receipt (p : Params) (i : Nat) (ambiguous found other : Bool) :
    step control p (outcome i) ⟨"selectReceipt", [boolV ambiguous, boolV found, boolV other]⟩ =
      some (outcome (if ambiguous then 0 else if found then 9 else if other then 10 else 11)) := by
  cases ambiguous <;> cases found <;> cases other <;> rfl

theorem judge_plan (p : Params) (i : Nat) (superseded known evidence attempted : Bool) :
    step control p (outcome i) ⟨"judgePlan",
      [boolV superseded, boolV known, boolV evidence, boolV attempted]⟩ =
      some (outcome (if superseded then 6 else if !known || evidence || attempted then 7 else 8)) := by
  cases superseded <;> cases known <;> cases evidence <;> cases attempted <;> rfl

theorem live_cleanup (p : Params) (i : Nat) (cleanup known closed : Bool) :
    step control p (outcome i) ⟨"settleLive", [boolV cleanup, boolV known, boolV closed]⟩ =
      some (outcome (if cleanup && known && closed then 8 else 7)) := by
  cases cleanup <;> cases known <;> cases closed <;> rfl

/-- Both allocation paths reach the same send boundary, without any
second allocator authorization. Window recording can precede the send. -/
theorem allocation_progress (p : Params) (deferred : Bool) :
    (do
      let a ← step receipt p (initial receipt p) ⟨"prepare", []⟩
      let b ← if deferred then do
        let s ← step receipt p a ⟨"claimPending", []⟩
        let s ← step receipt p s ⟨"beginDeferred", []⟩
        step receipt p s ⟨"readyDeferred", []⟩
      else do
        let s ← step receipt p a ⟨"beginAllocate", []⟩
        let s ← step receipt p s ⟨"readyAllocate", []⟩
        step receipt p s ⟨"claimPending", []⟩
      let s ← step receipt p b ⟨"enterLaunching", []⟩
      let s ← step receipt p s ⟨"recordWindow", []⟩
      let s ← step receipt p s ⟨"markCommandSent", []⟩
      let s ← step receipt p s ⟨"enterPromptAttempted", []⟩
      step receipt p s ⟨"complete", []⟩) = some (enc ⟨7, 2, if deferred then 2 else 0, true⟩) := by
  cases deferred <;> rfl

/-- At every post-claim cut, either authorization permits a rollback and
the failed marker, or ambiguity is durably fenced without launching. -/
theorem finite_recovery (p : Params) (states : Nat → Snapshot) (n : Nat)
    (cut : (states 0).phase = 4 ∨ (states 0).phase = 5 ∨ (states 0).phase = 6 ∨
      (states 0).phase = 9 ∨ (states 0).phase = 10)
    (failures : ∀ i < n, states (i+1) = states i) :
    let x := states n
    (restart p x true = some (outcome 5) ∧
      step receipt p (enc x) ⟨"autoFail", []⟩ = some (enc {x with phase := 8})) ∨
    (restart p x true ≠ some (outcome 5) ∧
      step receipt p (enc x) ⟨"unresolve", []⟩ = some (enc {x with phase := 9})) := by
  have same : ∀ i ≤ n, states i = states 0 := by
    intro i hi
    induction i with
    | zero => rfl
    | succ i ih => exact (failures i (by omega)).trans (ih (by omega))
  dsimp
  rw [same n (by omega), step_autoFail, step_unresolve]
  by_cases h : restart p (states 0) true = some (outcome 5)
  · refine Or.inl ⟨h, ?_⟩
    rw [restart_iff] at h
    rw [ite_eq_left ⟨h.2.1, h.2.2.2, h.2.2.1⟩]
  · exact Or.inr ⟨h, ite_eq_left (by omega)⟩

def audited : List Lean.Name := [
  ``controlWellTyped, ``recover_and_stop_proof_agree, ``proof_reason, ``stop_iff, ``restart_iff,
  ``automatic_failure_iff_stop, ``sent_command_never_auto_rolled_back, ``select_receipt, ``judge_plan, ``live_cleanup]

def progress : List Lean.Name := [
  ``allocation_progress, ``finite_recovery]

end KanderFormal.Proofs.ClientLaunchRecovery
