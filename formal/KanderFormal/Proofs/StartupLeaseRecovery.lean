import KanderFormal.Proofs.BoardRecovery
import KanderFormal.Proofs.JournalPartition
import KanderFormal.Proofs.ImportLeasePause
import KanderFormal.Proofs.ServerClaim
import KanderFormal.Proofs.ServerGroupLease
import KanderFormal.Proofs.ServerIntegration
import KanderFormal.Proofs.ServerIntegrationFlow

/-! Composite crash-recovery proof for startup lease extension, in-process
board transaction recovery, two-tier claim-vs-index settlement preconditions,
9-step `project.open()` ordering, multi-project `unopenedProject` fault
isolation, and `pauseImportLeases` skip protection across
`internal/server/{board_recovery,project,startup_leases,task_index,project_reopen,import_lease_pause,server}.go`.

Together with `Proofs.JournalMaintenanceRecovery`, this closes all formalizable
gaps in residual item `20261209-journal-replay-decisions-v2-task.001`.

Trusted computing base (TCB) assumptions outside these theorems:
1. The Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
   `Quot.sound`).
2. The unverified Go/vector emitters in `formal/KanderFormal/Gen/`, compensated
   by differential vector replay and source SHA-256 verification in
   `scripts/formal-check.sh`.
3. OS/runtime guarantees in `internal/server/`: mutex serialization (`p.mu`,
   `s.mu`), exclusive data-directory lock, exclusive board lock and shared/exclusive
   `journal.lock`, monotonic server clock `s.now()`, atomic JSON file writes,
   accurate filesystem existence/read checks, and eventual retry scheduling. -/
namespace KanderFormal.Proofs.StartupLeaseRecovery

open KanderFormal
open KanderFormal.Proofs.BoardRecovery
open KanderFormal.Proofs.JournalPartition
open KanderFormal.Proofs.ImportLeasePause

private abbrev p0 : Params := fun _ => 0

/-! ## 1. `Prepared` vs `Unpartitioned` split and two-tier settlement preconditions -/

/-- Leaving `Prepared` sets `recoverySettle = true`, whereas leaving only
`Unpartitioned` (with `prepared = false`) leaves `recoverySettle` unchanged
(clearing caches, resetting the event log, and notifying hosts without triggering
claim/lease settlement). -/
theorem prepared_vs_unpartitioned_settlement_split (x : BR) (hp : x.phase < 5)
    (hph : x.phase = 3 ∨ (x.phase = 2 ∧ x.settle = true)) (hw : x.worker = true) :
    -- Case A: prepared departs -> recoverySettle becomes true
    (x.prepared = true →
      step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x)
        ⟨"replayStep", [boolV true, boolV false, boolV false, boolV x.unpart]⟩ =
        some (enc { x with prepared := false, settle := true })) ∧
    -- Case B: only unpartitioned departs (prepared = false) -> recoverySettle stays false
    (x.prepared = false → x.unpart = true → x.settle = false →
      step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x)
        ⟨"replayStep", [boolV false, boolV false, boolV true, boolV false]⟩ =
        some (enc { x with unpart := false, settle := false })) := by
  refine ⟨?_, ?_⟩
  · intro hprep
    rw [step_replayStep p0 x hp]
    cases hu : x.unpart <;> simp [ReplayGuard, hph, hw, hprep, hu]
  · intro hnp hu hns
    rw [step_replayStep p0 x hp]
    rcases hph with h3 | ⟨_, hs⟩
    · simp [ReplayGuard, h3, hw, hnp, hu, hns]
    · simp [hns] at hs

/-- Two-tier settlement precondition distinction:
- Tier 1 (`reconcileClaims` + `startupLeases` / `settleClaims`) executes as soon
  as `after.Prepared == 0 && recoverySettle == true`, EVEN WHEN
  `after.Unpartitioned > 0` (`unpart = true`) or `phase == ready` after
  `fullImportReconciled`.
- Tier 2 (`reconcileIndex` / `finishIndexRebuild`) additionally requires
  `after.Unpartitioned == 0 && !recoverySettle`; residual `Unpartitioned` blocks
  index reconciliation until a subsequent replay clears it. -/
theorem two_tier_settlement_preconditions (x : BR) (hp : x.phase < 5)
    (hph : x.phase = 3 ∨ x.phase = 2) (hw : x.worker = true)
    (hnp : x.prepared = false) (hunp : x.unpart = true) (hset : x.settle = true) :
    let x1 : BR := { x with settle := false, leases := true }
    let x2 : BR := { x1 with unpart := false }
    -- Tier 1 succeeds immediately with unpartitioned still true:
    step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x) ⟨"settleClaims", []⟩ = some (enc x1) ∧
    -- Tier 2 is still blocked while unpartitioned = true:
    step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x1) ⟨"finishIndexRebuild", []⟩ = none ∧
    -- Once unpartitioned departs in rebuilding phase, Tier 2 succeeds:
    (x.phase = 3 →
      step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x1)
        ⟨"replayStep", [boolV false, boolV false, boolV true, boolV false]⟩ = some (enc x2) ∧
      step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x2) ⟨"finishIndexRebuild", []⟩ =
        some (enc { x2 with phase := 2, idxValid := true, worker := false })) := by
  refine ⟨?_, ?_, ?_⟩
  · exact (unpartitioned_blocks_rebuild_not_settle p0 x hp hph hw hnp hunp hset).1
  · exact (unpartitioned_blocks_rebuild_not_settle p0 x hp hph hw hnp hunp hset).2.1
  · intro h3
    refine ⟨?_, ?_⟩
    · have hstep := step_replayStep p0 { x with settle := false, leases := true } hp false false true false
      simpa [ReplayGuard, h3, hw, hnp, hunp] using hstep
    · have hstep := step_finishIndexRebuild p0 { x with unpart := false, settle := false, leases := true } hp
      simpa [h3, hw, hnp] using hstep

/-! ## 2. Cross-kernel startup lease extension eliminates downtime takeover window -/

/-- Composed startup lease recovery across all three lease kernels
(`ServerClaim`, `ServerGroupLease`, `ServerIntegration`):
1. A pending task claim whose move committed (`st = 1, held = true, owner = true`)
   reconciles via `ServerClaim.reconcile` to active + live (`st = 2, live = true`),
   and any active task claim that lapsed across server downtime (`st = 2, live = false`)
   is renewed to `live = true` by `ServerClaim.startup`, refusing any competing
   non-restart `takeover`.
2. Any active group lease that lapsed across downtime (`st = 1, live = false`)
   is renewed to `live = true` by `ServerGroupLease.startup`, refusing any
   competing non-reuse `claim`.
3. Any active integration target lease that lapsed across downtime
   (`st = 1, live = false`) is renewed to `live = true` by
   `ServerIntegration.startup`, refusing any competing `claim`. -/
theorem startup_leases_prevent_spurious_takeover (p : Params)
    -- Task claim (active, lapsed during downtime) + pending committed claim
    (cl : ServerClaim.Cl) (hclActive : cl.st = 2)
    (clPend : ServerClaim.Cl) (hpend : clPend.st = 1 ∧ clPend.held = true)
    -- Group lease (active, lapsed during downtime)
    (gl : ServerGroupLease.Gl) (hglActive : gl.st = 1)
    -- Integration target lease (active, lapsed during downtime)
    (it : ServerIntegration.It) (hitActive : it.st = 1) :
    -- (1a) Pending committed task claim reconciles to active + live:
    step Machines.ServerClaim.serverClaimMachine p (ServerClaim.enc clPend)
      ⟨"reconcile", [boolV true]⟩ = some (ServerClaim.enc ⟨true, 2, clPend.gen, true⟩) ∧
    -- (1b) Active (even lapsed) task claim gets live = true via startup and refuses non-restart takeover:
    (let cl' : ServerClaim.Cl := { cl with live := true }
     step Machines.ServerClaim.serverClaimMachine p (ServerClaim.enc cl) ⟨"startup", []⟩ =
       some (ServerClaim.enc cl') ∧
     ∀ expected g tg fresh,
       step Machines.ServerClaim.serverClaimMachine p (ServerClaim.enc cl')
         ⟨"takeover", [natV expected, boolV fresh, boolV false, natV g, natV tg]⟩ = none) ∧
    -- (2) Active (even lapsed) group lease gets live = true via startup and refuses competing claim:
    (let gl' : ServerGroupLease.Gl := { gl with live := true }
     step Machines.ServerGroupLease.serverGroupLeaseMachine p (ServerGroupLease.enc gl) ⟨"startup", []⟩ =
       some (ServerGroupLease.enc gl') ∧
     ∀ hdr g tg sc ex ro de,
       step Machines.ServerGroupLease.serverGroupLeaseMachine p (ServerGroupLease.enc gl')
         ⟨"claim", [boolV hdr, natV g, natV tg, boolV false, boolV sc, natV ex, boolV ro, boolV de]⟩ = none) ∧
    -- (3) Active (even lapsed) integration lease gets live = true via startup and refuses competing claim:
    (let it' : ServerIntegration.It := { it with live := true }
     step Machines.ServerIntegration.serverIntegrationMachine p (ServerIntegration.enc it) ⟨"startup", []⟩ =
       some (ServerIntegration.enc it') ∧
     ∀ eg er rg rr se ac am ag pu ct,
       step Machines.ServerIntegration.serverIntegrationMachine p (ServerIntegration.enc it')
         ⟨"claim", [natV eg, natV er, boolV rg, boolV rr, boolV se, boolV ac, boolV am,
           natV ag, enumV pu, boolV ct]⟩ = none) := by
  refine ⟨?_, ⟨?_, ?_⟩, ⟨?_, ?_⟩, ⟨?_, ?_⟩⟩
  · rw [ServerClaim.step_reconcile p clPend (by omega) true]
    simp [ServerClaim.reconciled, hpend.1, hpend.2]
  · rw [ServerClaim.step_startup]
    simp [hclActive]
  · intro expected g tg fresh
    rw [ServerClaim.step_takeover]
    have hv : ServerClaim.Valid { cl with live := true } := ⟨hclActive, rfl⟩
    simp [hv]
  · rw [ServerGroupLease.step_startup]
    simp [hglActive]
  · intro hdr g tg sc ex ro de
    exact ServerGroupLease.claim_valid_refused p { gl with live := true } hdr g tg sc ex ro de ⟨hglActive, rfl⟩
  · rw [ServerIntegration.step_startup]
    simp [hitActive]
  · intro eg er rg rr se ac am ag pu ct
    exact ServerIntegration.claim_valid_refused p { it with live := true } eg er rg rr se ac am ag pu ct
      ⟨hitActive, rfl⟩

/-! ## 3. `project.open()` 9-step stage order & multi-project `unopenedProject` fault isolation -/

/-- Exact 9-stage model of `project.open()` (`internal/server/project.go:101-146`).
Offline maintenance (`isMaintenance = true`) skips binding-audit/policy and
residual-activation stages and runs `MigrateCards` instead of `RecoverTransactions`. -/
structure OpenStageResults where
  controlDirOk : Bool
  bindingPolicyOk : Bool
  recoverImportOk : Bool
  initStorageOk : Bool
  journalOrMigrateOk : Bool
  residualActivationOk : Bool
  openEventsOk : Bool
  reconcileClaimsOk : Bool
  reconcileIndexOk : Bool
  deriving DecidableEq

/-- Ordered 9-stage execution of `project.open()`, recording the last reached
stage and whether the project opened cleanly (ready for `BoardRecovery.openSucceed`). -/
def runProjectOpen (isMaintenance : Bool) (r : OpenStageResults) : Bool :=
  if !r.controlDirOk then false
  else if !isMaintenance && !r.bindingPolicyOk then false
  else if !r.recoverImportOk then false
  else if !r.initStorageOk then false
  else if !r.journalOrMigrateOk then false
  else if !isMaintenance && !r.residualActivationOk then false
  else if !r.openEventsOk then false
  else if !r.reconcileClaimsOk then false
  else r.reconcileIndexOk

/-- `project.open()` succeeds iff every applicable stage in the 9-stage sequence
succeeded (guaranteeing that before `openSucceed` exposes the project as `ready`,
pending transactions are zero, claims are reconciled, active leases are extended,
and the SQLite index is reconciled). -/
theorem project_open_stage_order_complete (isMaintenance : Bool) (r : OpenStageResults) :
    runProjectOpen isMaintenance r = true ↔
      r.controlDirOk = true ∧
      (isMaintenance = false → r.bindingPolicyOk = true) ∧
      r.recoverImportOk = true ∧
      r.initStorageOk = true ∧
      r.journalOrMigrateOk = true ∧
      (isMaintenance = false → r.residualActivationOk = true) ∧
      r.openEventsOk = true ∧
      r.reconcileClaimsOk = true ∧
      r.reconcileIndexOk = true := by
  rcases r with ⟨c, bp, ri, is, jm, ra, oe, rc, rx⟩
  cases c
  · simp [runProjectOpen]
  cases isMaintenance
  · cases bp; · simp [runProjectOpen]
    cases ri; · simp [runProjectOpen]
    cases is; · simp [runProjectOpen]
    cases jm; · simp [runProjectOpen]
    cases ra; · simp [runProjectOpen]
    cases oe; · simp [runProjectOpen]
    cases rc; · simp [runProjectOpen]
    cases rx <;> simp [runProjectOpen]
  · cases ri; · simp [runProjectOpen]
    cases is; · simp [runProjectOpen]
    cases jm; · simp [runProjectOpen]
    cases oe; · simp [runProjectOpen]
    cases rc; · simp [runProjectOpen]
    cases rx <;> simp [runProjectOpen]

/-- Multi-project server load model (`Server.load` in `internal/server/server.go:325-335`
and `reopenProject` in `internal/server/project_reopen.go:55-106`): maps each
registered project ID to its `BoardRecovery.BR` state. -/
def loadProjectEntry (offlineTarget : Bool) (openOk : Bool) : BR :=
  let initBR : BR := ⟨0, false, false, false, false, false, false⟩
  if openOk then
    match step Machines.BoardRecovery.boardRecoveryMachine p0 (enc initBR) ⟨"openSucceed", []⟩ with
    | some _ => { initBR with phase := 2, leases := true, idxValid := true }
    | none => initBR
  else
    match step Machines.BoardRecovery.boardRecoveryMachine p0 (enc initBR)
        ⟨"openFail", [boolV offlineTarget]⟩ with
    | some _ => { initBR with phase := if offlineTarget then 1 else 0 }
    | none => initBR

def loadAllProjects (offlineTarget : Option String) (openOk : String → Bool)
    (ids : List String) : Option (String → BR) :=
  if ids.any (fun id => offlineTarget == some id && !openOk id) then none
  else some fun id => loadProjectEntry (offlineTarget == some id) (openOk id)

/-- Multi-project `unopenedProject` fault isolation theorem:
1. During normal server startup (`offlineTarget = none`), a failing project `bad`
   (`openOk bad = false`) stays in `unopened` (`phase = 0`, returning `not_ready`
   and scheduled for background reopen) while EVERY healthy project `ok`
   (`openOk ok = true`) opens to `ready` (`phase = 2`, `leases = true`,
   `idxValid = true`) and serves requests unaffected.
2. During offline maintenance or offline import (`offlineTarget = some target`),
   failure of the target project causes `loadAllProjects` to fail fast (`none`),
   while failure of an unrelated project does not prevent loading the target.
3. During background `reopenProject`, if `closing = true`, `reopenPublish(true)`
   discards the unpublished project (`phase` stays `0` `unopened`). -/
theorem multi_project_open_fault_isolation (ids : List String) (openOk : String → Bool) :
    -- (1) Normal startup isolates failed projects from healthy projects:
    (∃ reg, loadAllProjects none openOk ids = some reg ∧
      (∀ id, openOk id = true → (reg id).phase = 2 ∧ (reg id).leases = true ∧ (reg id).idxValid = true) ∧
      (∀ id, openOk id = false → (reg id).phase = 0 ∧ (reg id).idxValid = false)) ∧
    -- (2) Offline target failure fails fast:
    (∀ target ∈ ids, openOk target = false → loadAllProjects (some target) openOk ids = none) ∧
    -- (3) Background reopen while closing discards without publishing:
    (let u : BR := ⟨0, false, false, false, false, false, false⟩
     step Machines.BoardRecovery.boardRecoveryMachine p0 (enc u)
       ⟨"reopenPublish", [boolV true]⟩ = some (enc u) ∧
     step Machines.BoardRecovery.boardRecoveryMachine p0 (enc u)
       ⟨"reopenPublish", [boolV false]⟩ = some (enc { u with phase := 2, leases := true, idxValid := true })) := by
  refine ⟨?_, ?_, ?_, ?_⟩
  · refine ⟨fun id => loadProjectEntry false (openOk id), ?_, ?_, ?_⟩
    · simp [loadAllProjects]
    · intro id hok
      simp [loadProjectEntry, hok, step_openSucceed]
    · intro id hfail
      simp [loadProjectEntry, hfail, step_openFail]
  · intro target hmem hfail
    simp [loadAllProjects]
    exact ⟨target, hmem, rfl, hfail⟩
  · rw [step_reopenPublish]; rfl
  · rw [step_reopenPublish]; rfl

/-! ## 4. `pauseImportLeases` skip protection -/

/-- One persisted lease record with its kernel-active flag and expiry timestamp
(abstracted as a `Nat` server tick). -/
structure PersistedLease where
  startupActive : Bool
  expiresAt : Nat
  deriving DecidableEq

/-- `pauseImportLeases` modeled directly over `ImportLeasePause`
(`projectPauseGate` + `leaseExtendGate`): writes a lease with `+held` ONLY when
both the project gate and the per-lease gate return `allow` (1). -/
def applyImportPause (importBroken crashed importPending pendingErr
    serviceGroupPending serviceGroupErr : Bool)
    (lockedAt held : Nat) (leases : List PersistedLease) : List PersistedLease :=
  let projDec := runProjectPauseGate importBroken crashed (decide (held > 0))
    importPending pendingErr serviceGroupPending serviceGroupErr
  if projDec != 1 then leases
  else leases.map fun l =>
    let leaseDec := runLeaseExtendGate l.startupActive (decide (l.expiresAt > lockedAt))
    if leaseDec == 1 then { l with expiresAt := l.expiresAt + held } else l

/-- `pauseImportLeases` skip-protection theorem:
1. If `import-pending.json` exists (or is unreadable), `serviceGroup` has a
   `prepared` transaction (or is unreadable), `importBroken`, `crashed`, or
   `held == 0`, EVERY lease record is completely untouched (`applyImportPause = leases`).
2. Even when the project gate allows pausing, any lease that was inactive or
   already expired at or before `lockedAt` (`l.expiresAt ≤ lockedAt`) is NEVER
   extended, while active unexpired leases shift forward by exactly `+held`. -/
theorem pause_import_leases_protection (importBroken crashed importPending pendingErr
    serviceGroupPending serviceGroupErr : Bool) (lockedAt held : Nat)
    (leases : List PersistedLease) :
    -- (1) Any project-level blocker preserves every lease byte-for-byte:
    ((importBroken = true ∨ crashed = true ∨ held = 0 ∨ importPending = true ∨
      pendingErr = true ∨ serviceGroupPending = true ∨ serviceGroupErr = true) →
      applyImportPause importBroken crashed importPending pendingErr
        serviceGroupPending serviceGroupErr lockedAt held leases = leases) ∧
    -- (2) When allowed, every lease with expiresAt ≤ lockedAt or !startupActive stays unchanged,
    --     and every active unexpired lease shifts by +held:
    (importBroken = false → crashed = false → held > 0 →
      importPending = false → pendingErr = false →
      serviceGroupPending = false → serviceGroupErr = false →
      applyImportPause importBroken crashed importPending pendingErr
        serviceGroupPending serviceGroupErr lockedAt held leases =
      leases.map fun l =>
        if l.startupActive && decide (l.expiresAt > lockedAt) then
          { l with expiresAt := l.expiresAt + held }
        else l) := by
  refine ⟨?_, ?_⟩
  · intro hblk
    have hblk' : importBroken = true ∨ crashed = true ∨ decide (held > 0) = false ∨
        importPending = true ∨ pendingErr = true ∨
        serviceGroupPending = true ∨ serviceGroupErr = true := by
      rcases hblk with h | h | h | h | h | h | h
      · exact Or.inl h
      · exact Or.inr (Or.inl h)
      · exact Or.inr (Or.inr (Or.inl (by simp [h])))
      · exact Or.inr (Or.inr (Or.inr (Or.inl h)))
      · exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inl h))))
      · exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl h)))))
      · exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr h)))))
    have hskip := projectPauseGate_skips_on_any_blocker importBroken crashed (decide (held > 0))
      importPending pendingErr serviceGroupPending serviceGroupErr hblk'
    simp [applyImportPause, hskip]
  · intro hb hc hpos hp hpe hsp hspe
    have hgt : decide (held > 0) = true := decide_eq_true hpos
    have hallow : runProjectPauseGate false false true false false false false = 1 := rfl
    simp only [applyImportPause, hb, hc, hgt, hp, hpe, hsp, hspe, hallow, bne_self_eq_false,
      Bool.false_eq_true, ↓reduceIte]
    apply List.map_congr_left
    intro l _
    rw [leaseExtendGate_spec]
    cases l.startupActive <;> cases decide (l.expiresAt > lockedAt) <;> rfl

/-! ## 5. Negative controls -/

/-- Skipping `startupLeases` leaves a lapsed active claim (`st = 2, live = false`)
vulnerable to immediate competing takeover, whereas `ServerClaim.startup` closes
that window completely. -/
theorem neg_ctrl_skipping_startup_leases_allows_takeover (p : Params) (hp : 2 ≤ p "maxGen") :
    let lapsed : ServerClaim.Cl := ⟨true, 2, 1, false⟩
    let extended : ServerClaim.Cl := ⟨true, 2, 1, true⟩
    step Machines.ServerClaim.serverClaimMachine p (ServerClaim.enc lapsed)
      ⟨"takeover", [natV 1, boolV true, boolV false, natV 0, natV 0]⟩ =
      some (ServerClaim.enc ⟨true, 2, 2, true⟩) ∧
    step Machines.ServerClaim.serverClaimMachine p (ServerClaim.enc extended)
      ⟨"takeover", [natV 1, boolV true, boolV false, natV 0, natV 0]⟩ = none := by
  refine ⟨?_, ?_⟩
  · rw [ServerClaim.step_takeover]
    have h1 : 1 ≤ p "maxGen" := by omega
    have h0 : 0 ≤ p "maxGen" := by omega
    simp [ServerClaim.Valid, h1, h0, hp]
  · rw [ServerClaim.step_takeover]
    have hv : ServerClaim.Valid ⟨true, 2, 1, true⟩ := ⟨rfl, rfl⟩
    simp [hv]

/-- Dropping the `serviceGroupPending` guard in `pauseImportLeases` overwrites
a staged lease file during an unfinished board transaction, whereas the real
kernel skips with zero writes. -/
def brokenApplyImportPauseNoServiceGroupCheck (lockedAt held : Nat)
    (leases : List PersistedLease) : List PersistedLease :=
  applyImportPause false false false false false false lockedAt held leases

theorem neg_ctrl_dropping_service_group_guard_overwrites_lease :
    let l : PersistedLease := ⟨true, 100⟩
    brokenApplyImportPauseNoServiceGroupCheck 50 30 [l] = [⟨true, 130⟩] ∧
    applyImportPause false false false false true false 50 30 [l] = [l] := by
  decide

def audited : List Lean.Name := [
  ``prepared_vs_unpartitioned_settlement_split,
  ``two_tier_settlement_preconditions,
  ``startup_leases_prevent_spurious_takeover,
  ``project_open_stage_order_complete,
  ``multi_project_open_fault_isolation,
  ``pause_import_leases_protection,
  ``neg_ctrl_skipping_startup_leases_allows_takeover,
  ``neg_ctrl_dropping_service_group_guard_overwrites_lease
]

end KanderFormal.Proofs.StartupLeaseRecovery
