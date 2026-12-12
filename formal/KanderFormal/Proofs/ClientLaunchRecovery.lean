import KanderFormal.Proofs.ClientLaunchReceipt

/-! Agreement at every crash cut and progress after finitely many transient
failures. Before settlement, failed reads stutter at the last durable
snapshot. During settlement, a lost service response can advance the service
independently of the local marker and credential. A live cleanup has
distinct, positive closure evidence. -/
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

theorem settlement_gate (p : Params) (held identity settled : Bool) :
    step control p (outcome 0) ⟨"settleIntent", [boolV held, boolV identity, boolV settled]⟩ =
      some (outcome 8) ↔ held ∧ identity ∧ settled := by
  have verdict : step control p (outcome 0) ⟨"settleIntent", [boolV held, boolV identity, boolV settled]⟩ =
      some (outcome (if held && identity && settled then 8 else 7)) := by
    cases held <;> cases identity <;> cases settled <;> rfl
  rw [verdict]
  cases held <;> cases identity <;> cases settled <;> decide

theorem intent_send_iff (p : Params) (held flushed : Bool) :
    step control p (outcome 0) ⟨"sendIntent", [boolV held, boolV flushed]⟩ =
      some (outcome 8) ↔ held ∧ flushed := by
  have verdict : step control p (outcome 0) ⟨"sendIntent", [boolV held, boolV flushed]⟩ =
      some (outcome (if held && flushed then 8 else 7)) := by
    cases held <;> cases flushed <;> rfl
  rw [verdict]
  cases held <;> cases flushed <;> decide

def refresh (p : Params) (refused holder stopped pending : Bool) : Option State :=
  step control p (outcome 0) ⟨"refreshRelease",
    [boolV refused, boolV holder, boolV stopped, boolV pending]⟩

theorem refresh_iff (p : Params) (refused holder stopped pending : Bool) :
    refresh p refused holder stopped pending = some (outcome 8) ↔
      refused ∧ holder ∧ stopped ∧ pending := by
  have verdict : refresh p refused holder stopped pending =
      some (outcome (if refused && holder then if stopped && pending then 8 else 7 else 0)) := by
    cases refused <;> cases holder <;> cases stopped <;> cases pending <;> rfl
  rw [verdict]
  cases refused <;> cases holder <;> cases stopped <;> cases pending <;> decide

theorem refresh_unresolved (p : Params) (x : Snapshot) (stopped pending : Bool)
    (phase : x.phase = 4 ∨ x.phase = 5) (uncertain : stopped = false ∨ pending = false) :
    refresh p true true stopped pending = some (outcome 7) ∧
    step receipt p (enc x) ⟨"unresolve", []⟩ = some (enc { x with phase := 9 }) := by
  constructor
  · cases stopped <;> cases pending <;> first | rfl | simp at uncertain
  · rw [step_unresolve, ite_eq_left (.inl phase)]

/-- A frozen launch binds the execution, generation and exact keyed update.
The service transaction atomically changes the claim and records that identity.
A duplicate returns the original receipt, even if a successor now holds the task. -/
structure Operation where
  execution : Nat
  generation : Nat
  keyedUpdate : Nat
  deriving DecidableEq

structure Pending where
  disk : Operation
  service : Option Operation
  writes : Nat
  credential : Bool

def commit (s : Pending) : Pending :=
  match s.service with
  | none => { s with service := some s.disk, writes := s.writes + 1 }
  | some _ => s

def accepts (p : Params) (s : Pending) : Prop :=
  step control p (outcome 0) ⟨"settleIntent", [boolV true,
    boolV (decide (s.service = some s.disk)), boolV s.service.isSome]⟩ = some (outcome 8)

theorem foreign_receipt_refused (p : Params) (op other : Operation) (n : Nat) (c : Bool)
    (different : other ≠ op) : ¬ accepts p (commit ⟨op, some other, n, c⟩) := by
  unfold accepts
  rw [settlement_gate]
  simp [commit, different]

inductive Cut where
  | beforeSend | syncFailure | lostReply | afterRemoval

def interrupt (s : Pending) : Cut → Pending
  | .beforeSend | .syncFailure => s
  | .lostReply => commit s
  | .afterRemoval => { commit s with credential := false }

/-- Any finite sequence of failed attempts leaves the same frozen intent.
After one successful retry there is exactly one service mutation, no old
credential and the terminal phase is the one authorized by the receipt. -/
theorem joint_recovery (p : Params) (x : Snapshot) (op : Operation)
    (phase : x.phase = 4 ∨ x.phase = 5) (cuts : List Cut) (s : Pending)
    (reachable : s = ⟨op, none, 0, true⟩ ∨ ∃ c, s = ⟨op, some op, 1, c⟩) :
    let response := commit (cuts.foldl interrupt s)
    accepts p response ∧
    { response with credential := false } = (⟨op, some op, 1, false⟩ : Pending) ∧
    step receipt p (enc x) ⟨"fail", []⟩ = some (enc {x with phase := 8}) := by
  induction cuts generalizing s with
  | nil =>
    dsimp
    rw [step_fail, ite_eq_left phase]
    rcases reachable with rfl | ⟨c, rfl⟩ <;> exact ⟨by unfold accepts; rw [settlement_gate]; simp [commit], rfl, rfl⟩
  | cons cut rest ih =>
    apply ih (interrupt s cut)
    rcases reachable with rfl | ⟨c, rfl⟩ <;> cases cut <;> simp [interrupt, commit]

/-- The automatic path starts from a locked stop decision. The generated
settlement gate following any number of interruptions accepts exactly the
original operation and the saved phase agrees with automatic rollback. -/
theorem automatic_joint_recovery (p : Params) (x : Snapshot) (op : Operation)
    (authorized : restart p x true = some (outcome 5)) (cuts : List Cut) :
    let response := commit (cuts.foldl interrupt ⟨op, none, 0, true⟩)
    accepts p response ∧
    { response with credential := false } = (⟨op, some op, 1, false⟩ : Pending) ∧
    step receipt p (enc x) ⟨"fail", []⟩ =
      step receipt p (enc x) ⟨"autoFail", []⟩ := by
  rw [restart_iff] at authorized
  have h := joint_recovery p x op authorized.2.1 cuts ⟨op, none, 0, true⟩ (.inl rfl)
  refine ⟨h.1, h.2.1, ?_⟩
  rw [step_autoFail, ite_eq_left ⟨authorized.2.1, authorized.2.2.2, authorized.2.2.1⟩]
  exact h.2.2

/-- Replacement follows an exact refusal with no service mutation. Only
the update identity changes. All subsequent attempts, including repeated
sync failures and a lost reply, share the new execution-bound operation. -/
theorem refreshed_joint_recovery (p : Params) (x : Snapshot) (op : Operation)
    (newKey : Nat) (refused holder pending held flushed : Bool) (cuts : List Cut)
    (stopped : restart p x held = some (outcome 5))
    (allowed : refresh p refused holder true pending = some (outcome 8))
    (sent : step control p (outcome 0) ⟨"sendIntent", [boolV held, boolV flushed]⟩ =
      some (outcome 8)) :
    let updated := {op with keyedUpdate := newKey}
    let response := commit (cuts.foldl interrupt ⟨updated, none, 0, true⟩)
    refused ∧ holder ∧ pending ∧ flushed ∧ accepts p response ∧
      {response with credential := false} = (⟨updated, some updated, 1, false⟩ : Pending) ∧
      step receipt p (enc x) ⟨"fail", []⟩ = some (enc {x with phase := 8}) := by
  rw [restart_iff] at stopped
  rw [refresh_iff] at allowed
  rw [intent_send_iff] at sent
  refine ⟨allowed.1, allowed.2.1, allowed.2.2.2, sent.2, ?_⟩
  exact joint_recovery p x {op with keyedUpdate := newKey} stopped.2.1 cuts _ (.inl rfl)

def audited : List Lean.Name := [
  ``controlWellTyped, ``recover_and_stop_proof_agree, ``proof_reason, ``stop_iff, ``restart_iff,
  ``automatic_failure_iff_stop, ``sent_command_never_auto_rolled_back, ``select_receipt, ``judge_plan, ``live_cleanup, ``settlement_gate,
  ``intent_send_iff, ``refresh_iff, ``refresh_unresolved]

def progress : List Lean.Name := [
  ``allocation_progress, ``finite_recovery, ``foreign_receipt_refused, ``joint_recovery, ``automatic_joint_recovery,
  ``refreshed_joint_recovery]

end KanderFormal.Proofs.ClientLaunchRecovery
