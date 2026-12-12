import KanderFormal.Machines.ClientGCAdmission
import KanderFormal.Obligations

/-! Exact transition specifications over arbitrary input phases. The phase
numbers are the indices in Machines.ClientGCAdmission.phases. -/
namespace KanderFormal.Proofs.ClientGCAdmission

open KanderFormal KanderFormal.Machines.ClientGCAdmission

abbrev M := clientGCAdmissionMachine

theorem wellTyped : M.wellTyped = true := by decide

def enc (n : Nat) : State := [("phase", enumV n)]

private theorem phaseSize : M.enumSize "gcPhase" = some 11 := rfl
private theorem phaseType : M.fieldTy "phase" = some (.scalar (.enum "gcPhase")) := rfl
private theorem phaseCtors : M.ctorsOf "gcPhase" = some phases := rfl

macro "gc_step" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, enc, $ts,*, check, transition, arg, neg, atPhase, phaseType,
      phaseSize, phaseCtors, phases, and_assoc, or_assoc, bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, lookup,
      boolAnd, boolOr, boolNot, enumV, boolV, indexOf, evalAssigns, applyUpdates])

private theorem find_stoppedSafely : M.findEvent "stoppedSafely" = some stoppedSafely := rfl

theorem stoppedSafely_spec (pm : Params) (n : Nat) (lost task zeroPid window session stopped unfinished : Bool) :
    step M pm (enc n) ⟨"stoppedSafely", [boolV lost, boolV task, boolV zeroPid, boolV window, boolV session, boolV stopped, boolV unfinished]⟩ =
      if lost && task && zeroPid && window && session && stopped && !unfinished then some (enc n) else none := by
  gc_step [stoppedSafely, find_stoppedSafely]

private theorem find_stoppedExecution : M.findEvent "stoppedExecution" = some stoppedExecution := rfl

theorem stoppedExecution_spec (pm : Params) (n : Nat) (safe project server client generation task execution : Bool) :
    step M pm (enc n) ⟨"stoppedExecution", [boolV safe, boolV project, boolV server, boolV client, boolV generation, boolV task, boolV execution]⟩ =
      if safe && project && server && client && generation && task && execution then some (enc n) else none := by
  gc_step [stoppedExecution, find_stoppedExecution]

private theorem find_validReceipt : M.findEvent "validReceipt" = some validReceipt := rfl

theorem validReceipt_spec (pm : Params) (n : Nat) (decoded same schema hasTask : Bool) :
    step M pm (enc n) ⟨"validReceipt", [boolV decoded, boolV same, boolV schema, boolV hasTask]⟩ =
      if decoded && (!same || (schema && hasTask)) then some (enc n) else none := by
  gc_step [validReceipt, find_validReceipt]

private theorem find_rollbackClear : M.findEvent "rollbackClear" = some rollbackClear := rfl

theorem rollbackClear_spec (pm : Params) (n : Nat)
    (settled taskLaunch sameTask claimKey sameExecution sameClient pending held : Bool) :
    step M pm (enc n) ⟨"rollbackClear", [boolV settled, boolV taskLaunch, boolV sameTask,
      boolV claimKey, boolV sameExecution, boolV sameClient, boolV pending, boolV held]⟩ =
      if settled && taskLaunch && sameTask && claimKey && sameExecution && sameClient &&
        !pending && !held then some (enc n) else none := by
  gc_step [rollbackClear, find_rollbackClear]

private theorem find_undelivered : M.findEvent "undelivered" = some undelivered := rfl

theorem undelivered_spec (pm : Params) (n : Nat) (rollback unique pendingCommand unaddressed window process : Bool) :
    step M pm (enc n) ⟨"undelivered", [boolV rollback, boolV unique, boolV pendingCommand, boolV unaddressed, boolV window, boolV process]⟩ =
      if rollback && unique && pendingCommand && unaddressed && !window && !process then some (enc n) else none := by
  gc_step [undelivered, find_undelivered]

private theorem find_retainedIdentity : M.findEvent "retainedIdentity" = some retainedIdentity := rfl

theorem retainedIdentity_spec (pm : Params) (n : Nat) (server project client task execution generation : Bool) :
    step M pm (enc n) ⟨"retainedIdentity", [boolV server, boolV project, boolV client, boolV task, boolV execution, boolV generation]⟩ =
      if server && project && client && task && execution && generation then some (enc n) else none := by
  gc_step [retainedIdentity, find_retainedIdentity]

private theorem find_skipProbe : M.findEvent "skipProbe" = some skipProbe := rfl

theorem skipProbe_spec (pm : Params) (n : Nat) (pending identity session window workspace : Bool) :
    step M pm (enc n) ⟨"skipProbe", [boolV pending, boolV identity, boolV session, boolV window, boolV workspace]⟩ =
      if pending && identity && session && !window && workspace then some (enc n) else none := by
  gc_step [skipProbe, find_skipProbe]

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

private theorem find_launchClear : M.findEvent "launchClear" = some launchClear := rfl

theorem launchClear_spec (pm : Params) (n : Nat) (same complete rolledBack : Bool) :
    step M pm (enc n) ⟨"launchClear", [boolV same, boolV complete, boolV rolledBack]⟩ =
      if !same || complete || rolledBack then some (enc n) else none := by
  gc_step [launchClear, find_launchClear]

/-- For a matching receipt without a successful launch, only the bound,
settled failure can clear this gate. The executor probe and Git checks
remain separate obligations of worktree_admission_iff. -/
theorem failed_launch_clear_iff (pm : Params) (n : Nat)
    (settled taskLaunch sameTask claimKey sameExecution sameClient pending held : Bool) :
    let rollback := step M pm (enc n) ⟨"rollbackClear", [boolV settled, boolV taskLaunch,
      boolV sameTask, boolV claimKey, boolV sameExecution, boolV sameClient, boolV pending, boolV held]⟩
    step M pm (enc n) ⟨"launchClear", [boolV true, boolV false, boolV rollback.isSome]⟩ =
      some (enc n) ↔
      settled = true ∧ taskLaunch = true ∧ sameTask = true ∧ claimKey = true ∧
      sameExecution = true ∧ sameClient = true ∧ pending = false ∧ held = false := by
  simp [rollbackClear_spec, launchClear_spec, and_assoc]

private theorem find_beginWorktree : M.findEvent "beginWorktree" = some beginWorktree := rfl

theorem beginWorktree_spec (pm : Params) (n : Nat) (terminal standing own generation : Bool) :
    step M pm (enc n) ⟨"beginWorktree", [boolV terminal, boolV standing, boolV own, boolV generation]⟩ =
      if n == 0 && terminal && !(standing && own && generation) then some (enc 1) else none := by
  gc_step [beginWorktree, find_beginWorktree]

private theorem find_localClear : M.findEvent "localClear" = some localClear := rfl

theorem localClear_spec (pm : Params) (n : Nat) (held stopped unfinished allStopped : Bool) :
    step M pm (enc n) ⟨"localClear", [boolV held, boolV stopped, boolV unfinished, boolV allStopped]⟩ =
      if n == 1 && (!held || stopped) && !unfinished && allStopped then some (enc 2) else none := by
  gc_step [localClear, find_localClear]

private theorem find_judgeTip : M.findEvent "judgeTip" = some judgeTip := rfl

theorem judgeTip_spec (pm : Params) (n : Nat) (clean base integrated delivered evidence : Bool) :
    step M pm (enc n) ⟨"judgeTip", [boolV clean, boolV base, boolV integrated, boolV delivered, boolV evidence]⟩ =
      if n == 2 && clean && (base || integrated || (delivered && evidence)) then some (enc 3) else none := by
  gc_step [judgeTip, find_judgeTip]

private theorem find_waitUnconfirmed : M.findEvent "waitUnconfirmed" = some waitUnconfirmed := rfl

theorem waitUnconfirmed_spec (pm : Params) (n : Nat) (observed unknown : Bool) :
    step M pm (enc n) ⟨"waitUnconfirmed", [boolV observed, boolV unknown]⟩ =
      if !observed || unknown then some (enc n) else none := by
  gc_step [waitUnconfirmed, find_waitUnconfirmed]

private theorem find_releasedClaim : M.findEvent "releasedClaim" = some releasedClaim := rfl

theorem releasedClaim_spec (pm : Params) (n : Nat) (released own : Bool) :
    step M pm (enc n) ⟨"releasedClaim", [boolV released, boolV own]⟩ =
      if n == 0 && released && own then some (enc 4) else none := by
  gc_step [releasedClaim, find_releasedClaim]

private theorem find_forgetCredential : M.findEvent "forgetCredential" = some forgetCredential := rfl

theorem forgetCredential_spec (pm : Params) (n : Nat) (found generation task : Bool) :
    step M pm (enc n) ⟨"forgetCredential", [boolV found, boolV generation, boolV task]⟩ =
      if n == 4 && found && generation && task then some (enc 5) else none := by
  gc_step [forgetCredential, find_forgetCredential]

private theorem find_stableLock : M.findEvent "stableLock" = some stableLock := rfl

theorem stableLock_spec (pm : Params) (n : Nat) (held : Bool) :
    step M pm (enc n) ⟨"stableLock", [boolV held]⟩ =
      if n == 0 && held then some (enc 6) else none := by
  gc_step [stableLock, find_stableLock]

private theorem find_runtimeLock : M.findEvent "runtimeLock" = some runtimeLock := rfl

theorem runtimeLock_spec (pm : Params) (n : Nat) (held : Bool) :
    step M pm (enc n) ⟨"runtimeLock", [boolV held]⟩ =
      if n == 6 && held then some (enc 7) else none := by
  gc_step [runtimeLock, find_runtimeLock]

private theorem find_retireRuntime : M.findEvent "retireRuntime" = some retireRuntime := rfl

theorem retireRuntime_spec (pm : Params) (n : Nat) (found pending abandoned finalized published : Bool) :
    step M pm (enc n) ⟨"retireRuntime", [boolV found, boolV pending, boolV abandoned, boolV finalized, boolV published]⟩ =
      if n == 7 && ((!found && !pending) || (found && (abandoned || (finalized && published)))) then some (enc 8) else none := by
  gc_step [retireRuntime, find_retireRuntime]

private theorem find_localScan : M.findEvent "localScan" = some localScan := rfl

theorem localScan_spec (pm : Params) (n : Nat) (known : Bool) :
    step M pm (enc n) ⟨"localScan", [boolV known]⟩ =
      if n == 0 && known then some (enc 9) else none := by
  gc_step [localScan, find_localScan]

private theorem find_confirmedTerminated : M.findEvent "confirmedTerminated" = some confirmedTerminated := rfl

theorem confirmedTerminated_spec (pm : Params) (n : Nat) (unsure archived trash : Bool) :
    step M pm (enc n) ⟨"confirmedTerminated", [boolV unsure, boolV archived, boolV trash]⟩ =
      if n == 9 && !unsure && (archived || trash) then some (enc 10) else none := by
  gc_step [confirmedTerminated, find_confirmedTerminated]

/-! ## Protocol safety

The shell starts a fresh value for each object and only chains successful
steps. These equivalences cover refusals as well as the successful paths. -/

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

/-- Abandonment explicitly retires the publication obligation. No other
unpublished finalized run is eligible, even with both locks. -/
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
  have fresh : Reachable M pm (enc 0) := .init
  have checking : Reachable M pm (enc 1) :=
    .step _ fresh (by rw [beginWorktree_spec pm 0 true false true true]; rfl)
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
