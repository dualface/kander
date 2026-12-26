import KanderFormal.Machines.ClientGCAdmission
import KanderFormal.Obligations
import KanderFormal.Proofs.ProofKit

namespace KanderFormal.Proofs.ClientGCAdmission

open KanderFormal KanderFormal.Machines.ClientGCAdmission KanderFormal.Proofs.ProofKit

abbrev M := clientGCAdmissionMachine

theorem wellTyped : M.wellTyped = true := by decide

def enc (n : Nat) : State := [("phase", enumV n)]

theorem stoppedSafely_spec (pm : Params) (n : Nat) (lost task zeroPid window session stopped unfinished : Bool) :
    step M pm (enc n) ⟨"stoppedSafely", [boolV lost, boolV task, boolV zeroPid, boolV window, boolV session, boolV stopped, boolV unfinished]⟩ =
      if lost && task && zeroPid && window && session && stopped && !unfinished then some (enc n) else none := by
  kander_step_simp [enc]

theorem stoppedExecution_spec (pm : Params) (n : Nat) (safe project server client generation task execution : Bool) :
    step M pm (enc n) ⟨"stoppedExecution", [boolV safe, boolV project, boolV server, boolV client, boolV generation, boolV task, boolV execution]⟩ =
      if safe && project && server && client && generation && task && execution then some (enc n) else none := by
  kander_step_simp [enc]

theorem validReceipt_spec (pm : Params) (n : Nat) (decoded same schema hasTask : Bool) :
    step M pm (enc n) ⟨"validReceipt", [boolV decoded, boolV same, boolV schema, boolV hasTask]⟩ =
      if decoded && (!same || (schema && hasTask)) then some (enc n) else none := by
  kander_step_simp [enc]

theorem rollbackClear_spec (pm : Params) (n : Nat)
    (settled taskLaunch sameTask claimKey sameExecution sameClient pending held : Bool) :
    step M pm (enc n) ⟨"rollbackClear", [boolV settled, boolV taskLaunch, boolV sameTask,
      boolV claimKey, boolV sameExecution, boolV sameClient, boolV pending, boolV held]⟩ =
      if settled && taskLaunch && sameTask && claimKey && sameExecution && sameClient &&
        !pending && !held then some (enc n) else none := by
  kander_step_simp [enc]

theorem undelivered_spec (pm : Params) (n : Nat) (rollback unique pendingCommand unaddressed window process : Bool) :
    step M pm (enc n) ⟨"undelivered", [boolV rollback, boolV unique, boolV pendingCommand, boolV unaddressed, boolV window, boolV process]⟩ =
      if rollback && unique && pendingCommand && unaddressed && !window && !process then some (enc n) else none := by
  kander_step_simp [enc]

theorem retainedIdentity_spec (pm : Params) (n : Nat) (server project client task execution generation : Bool) :
    step M pm (enc n) ⟨"retainedIdentity", [boolV server, boolV project, boolV client, boolV task, boolV execution, boolV generation]⟩ =
      if server && project && client && task && execution && generation then some (enc n) else none := by
  kander_step_simp [enc]

theorem skipProbe_spec (pm : Params) (n : Nat) (pending identity session window workspace : Bool) :
    step M pm (enc n) ⟨"skipProbe", [boolV pending, boolV identity, boolV session, boolV window, boolV workspace]⟩ =
      if pending && identity && session && !window && workspace then some (enc n) else none := by
  kander_step_simp [enc]

theorem skip_probe_iff (pm : Params) (n : Nat)
    (rollback unique pendingCommand unaddressed window process server project client task
      execution generation session retainedWindow workspace : Bool) :
    let pending := step M pm (enc n) ⟨"undelivered", [boolV rollback, boolV unique,
      boolV pendingCommand, boolV unaddressed, boolV window, boolV process]⟩
    let identity := step M pm (enc n) ⟨"retainedIdentity", [boolV server, boolV project,
      boolV client, boolV task, boolV execution, boolV generation]⟩
    step M pm (enc n) ⟨"skipProbe", [boolV pending.isSome, boolV identity.isSome,
      boolV session, boolV retainedWindow, boolV workspace]⟩ = some (enc n) ↔
      rollback = true ∧ unique = true ∧ pendingCommand = true ∧ unaddressed = true ∧
      window = false ∧ process = false ∧ server = true ∧ project = true ∧ client = true ∧
      task = true ∧ execution = true ∧ generation = true ∧ session = true ∧
      retainedWindow = false ∧ workspace = true := by
  simp [undelivered_spec, retainedIdentity_spec, skipProbe_spec, and_assoc]

theorem launchClear_spec (pm : Params) (n : Nat) (same complete rolledBack : Bool) :
    step M pm (enc n) ⟨"launchClear", [boolV same, boolV complete, boolV rolledBack]⟩ =
      if !same || complete || rolledBack then some (enc n) else none := by
  kander_step_simp [enc]

theorem failed_launch_clear_iff (pm : Params) (n : Nat)
    (settled taskLaunch sameTask claimKey sameExecution sameClient pending held : Bool) :
    let rollback := step M pm (enc n) ⟨"rollbackClear", [boolV settled, boolV taskLaunch,
      boolV sameTask, boolV claimKey, boolV sameExecution, boolV sameClient, boolV pending, boolV held]⟩
    step M pm (enc n) ⟨"launchClear", [boolV true, boolV false, boolV rollback.isSome]⟩ =
      some (enc n) ↔
      settled = true ∧ taskLaunch = true ∧ sameTask = true ∧ claimKey = true ∧
      sameExecution = true ∧ sameClient = true ∧ pending = false ∧ held = false := by
  simp [rollbackClear_spec, launchClear_spec, and_assoc]

theorem beginWorktree_spec (pm : Params) (n : Nat) (terminal standing own generation : Bool) :
    step M pm (enc n) ⟨"beginWorktree", [boolV terminal, boolV standing, boolV own, boolV generation]⟩ =
      if n == 0 && terminal && !(standing && own && generation) then some (enc 1) else none := by
  kander_step_simp [enc]

theorem localClear_spec (pm : Params) (n : Nat) (held stopped unfinished allStopped : Bool) :
    step M pm (enc n) ⟨"localClear", [boolV held, boolV stopped, boolV unfinished, boolV allStopped]⟩ =
      if n == 1 && (!held || stopped) && !unfinished && allStopped then some (enc 2) else none := by
  kander_step_simp [enc]

theorem judgeTip_spec (pm : Params) (n : Nat) (clean base integrated delivered evidence : Bool) :
    step M pm (enc n) ⟨"judgeTip", [boolV clean, boolV base, boolV integrated, boolV delivered, boolV evidence]⟩ =
      if n == 2 && clean && (base || integrated || (delivered && evidence)) then some (enc 3) else none := by
  kander_step_simp [enc]

theorem waitUnconfirmed_spec (pm : Params) (n : Nat) (observed unknown : Bool) :
    step M pm (enc n) ⟨"waitUnconfirmed", [boolV observed, boolV unknown]⟩ =
      if !observed || unknown then some (enc n) else none := by
  kander_step_simp [enc]

theorem releasedClaim_spec (pm : Params) (n : Nat) (released own : Bool) :
    step M pm (enc n) ⟨"releasedClaim", [boolV released, boolV own]⟩ =
      if n == 0 && released && own then some (enc 4) else none := by
  kander_step_simp [enc]

theorem forgetCredential_spec (pm : Params) (n : Nat) (found generation task : Bool) :
    step M pm (enc n) ⟨"forgetCredential", [boolV found, boolV generation, boolV task]⟩ =
      if n == 4 && found && generation && task then some (enc 5) else none := by
  kander_step_simp [enc]

theorem stableLock_spec (pm : Params) (n : Nat) (held : Bool) :
    step M pm (enc n) ⟨"stableLock", [boolV held]⟩ =
      if n == 0 && held then some (enc 6) else none := by
  kander_step_simp [enc]

theorem runtimeLock_spec (pm : Params) (n : Nat) (held : Bool) :
    step M pm (enc n) ⟨"runtimeLock", [boolV held]⟩ =
      if n == 6 && held then some (enc 7) else none := by
  kander_step_simp [enc]

theorem retireRuntime_spec (pm : Params) (n : Nat) (found pending abandoned finalized published : Bool) :
    step M pm (enc n) ⟨"retireRuntime", [boolV found, boolV pending, boolV abandoned, boolV finalized, boolV published]⟩ =
      if n == 7 && ((!found && !pending) || (found && (abandoned || (finalized && published)))) then some (enc 8) else none := by
  kander_step_simp [enc]

theorem localScan_spec (pm : Params) (n : Nat) (known : Bool) :
    step M pm (enc n) ⟨"localScan", [boolV known]⟩ =
      if n == 0 && known then some (enc 9) else none := by
  kander_step_simp [enc]

theorem confirmedTerminated_spec (pm : Params) (n : Nat) (unsure archived trash : Bool) :
    step M pm (enc n) ⟨"confirmedTerminated", [boolV unsure, boolV archived, boolV trash]⟩ =
      if n == 9 && !unsure && (archived || trash) then some (enc 10) else none := by
  kander_step_simp [enc]

theorem worktree_admission_iff (pm : Params)
    (terminal standing own generation held stopped unfinished allStopped
      clean base integrated delivered evidence : Bool) :
    (do
      let checking ← step M pm (enc 0)
        ⟨"beginWorktree", [boolV terminal, boolV standing, boolV own, boolV generation]⟩
      let idle ← step M pm checking
        ⟨"localClear", [boolV held, boolV stopped, boolV unfinished, boolV allStopped]⟩
      step M pm idle
        ⟨"judgeTip", [boolV clean, boolV base, boolV integrated, boolV delivered, boolV evidence]⟩) =
      some (enc 3) ↔
    terminal = true ∧ ¬ (standing = true ∧ own = true ∧ generation = true) ∧
      (held = false ∨ stopped = true) ∧ unfinished = false ∧ allStopped = true ∧ clean = true ∧
      (base = true ∨ integrated = true ∨ (delivered = true ∧ evidence = true)) := by
  simp [beginWorktree_spec, localClear_spec, judgeTip_spec, Option.bind_eq_some_iff,
    and_assoc, or_assoc]
  grind

theorem terminated_evidence_iff (pm : Params) (known unsure archived trash : Bool) :
    (do
      let scanned ← step M pm (enc 0) ⟨"localScan", [boolV known]⟩
      step M pm scanned ⟨"confirmedTerminated", [boolV unsure, boolV archived, boolV trash]⟩) =
      some (enc 10) ↔
    known = true ∧ unsure = false ∧ (archived = true ∨ trash = true) := by
  simp [localScan_spec, confirmedTerminated_spec, Option.bind_eq_some_iff,
    and_assoc]
  grind

theorem runtime_admission_iff (pm : Params)
    (stable runtime found pending abandoned finalized published : Bool) :
    (do
      let first ← step M pm (enc 0) ⟨"stableLock", [boolV stable]⟩
      let locked ← step M pm first ⟨"runtimeLock", [boolV runtime]⟩
      step M pm locked ⟨"retireRuntime",
        [boolV found, boolV pending, boolV abandoned, boolV finalized, boolV published]⟩) =
      some (enc 8) ↔
    stable = true ∧ runtime = true ∧ ((found = false ∧ pending = false) ∨
      (found = true ∧ (abandoned = true ∨ (finalized = true ∧ published = true)))) := by
  simp [stableLock_spec, runtimeLock_spec, retireRuntime_spec, Option.bind_eq_some_iff,
    and_assoc]
  grind

theorem forget_iff (pm : Params) (released own found generation task : Bool) :
    (do
      let claim ← step M pm (enc 0) ⟨"releasedClaim", [boolV released, boolV own]⟩
      step M pm claim ⟨"forgetCredential", [boolV found, boolV generation, boolV task]⟩) =
      some (enc 5) ↔
    released = true ∧ own = true ∧ found = true ∧ generation = true ∧ task = true := by
  simp [releasedClaim_spec, forgetCredential_spec, Option.bind_eq_some_iff,
    and_assoc]

theorem witness_removable (pm : Params) : Reachable M pm (enc 3) := by
  have h0 : Reachable M pm (enc 0) := .init
  have checking : Reachable M pm (enc 1) :=
    .step _ h0 (by rw [beginWorktree_spec pm 0 true false true true]; rfl)
  have idle : Reachable M pm (enc 2) :=
    .step _ checking (by rw [localClear_spec pm 1 true true false true]; rfl)
  exact .step _ idle (by rw [judgeTip_spec pm 2 true false false true true]; rfl)

def audited : List Lean.Name := [
  ``wellTyped,
  ``worktree_admission_iff,
  ``terminated_evidence_iff,
  ``runtime_admission_iff,
  ``forget_iff,
  ``witness_removable,
  ``stoppedSafely_spec,
  ``stoppedExecution_spec,
  ``validReceipt_spec,
  ``rollbackClear_spec,
  ``undelivered_spec,
  ``retainedIdentity_spec,
  ``skipProbe_spec,
  ``skip_probe_iff,
  ``launchClear_spec,
  ``failed_launch_clear_iff,
  ``beginWorktree_spec,
  ``localClear_spec,
  ``judgeTip_spec,
  ``waitUnconfirmed_spec,
  ``releasedClaim_spec,
  ``forgetCredential_spec,
  ``stableLock_spec,
  ``runtimeLock_spec,
  ``retireRuntime_spec,
  ``localScan_spec,
  ``confirmedTerminated_spec
]

end KanderFormal.Proofs.ClientGCAdmission
