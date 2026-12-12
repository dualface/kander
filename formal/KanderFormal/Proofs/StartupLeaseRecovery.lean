import KanderFormal.Proofs.BoardRecovery
import KanderFormal.Proofs.JournalPartition
import KanderFormal.Proofs.ImportLeasePause
import KanderFormal.Proofs.FormMigration
import KanderFormal.Proofs.StartupLeaseOpen
import KanderFormal.Proofs.ServerClaim
import KanderFormal.Proofs.ServerGroupLease
import KanderFormal.Proofs.ServerIntegration
import KanderFormal.Proofs.ServerIntegrationFlow

/-! Composite crash-recovery proof for startup lease extension, in-process
board transaction recovery, two-tier claim-vs-index settlement preconditions,
strictly ordered `project.open()` stage transition trajectories (`StartupLeaseOpen`),
sequential per-project publication-boundary lease refresh across BOTH `Server.load`
and post-`Open` / pre-`Serve` activation (`net.Listen`, listen-record write,
`Ready` callback -> `refreshServingLeases`) with `> ttl/2` reserve enforcement
and fail-closed slow-project isolation (`ServerLoadStep`), background reopen
trajectories, and `pauseImportLeases` skip protection across
`internal/server/{board_recovery,project,startup_leases,task_index,project_reopen,import_lease_pause,server,http,main}.go`.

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
open KanderFormal.Proofs.FormMigration
open KanderFormal.Proofs.StartupLeaseOpen

private abbrev p0 : Params := fun _ => 0

/-! ## 1. `Prepared` vs `Unpartitioned` split and two-tier settlement preconditions -/

theorem prepared_vs_unpartitioned_settlement_split (x : BR) (hp : x.phase < 5)
    (hph : x.phase = 3 ∨ (x.phase = 2 ∧ (x.settle = true ∨ x.leases = false))) (hw : x.worker = true) :
    (x.prepared = true →
      step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x)
        ⟨"replayStep", [boolV true, boolV false, boolV false, boolV x.unpart]⟩ =
        some (enc { x with prepared := false, settle := true, leases := false })) ∧
    (x.prepared = false → x.unpart = true → x.settle = false →
      step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x)
        ⟨"replayStep", [boolV false, boolV false, boolV true, boolV false]⟩ =
        some (enc { x with unpart := false, settle := false, leases := x.leases })) := by
  refine ⟨?_, ?_⟩
  · intro hprep
    rw [step_replayStep p0 x hp]
    cases hu : x.unpart <;> simp [ReplayGuard, hph, hw, hprep, hu]
  · intro hnp hu hns
    rw [step_replayStep p0 x hp]
    rcases hph with h3 | ⟨h2, hpend⟩
    · simp [ReplayGuard, h3, hw, hnp, hu, hns]
    · rcases hpend with hs | hnl
      · simp [hns] at hs
      · simp [ReplayGuard, h2, hnl, hw, hnp, hu, hns]

theorem two_tier_settlement_preconditions (x : BR) (hp : x.phase < 5)
    (hph : x.phase = 3 ∨ x.phase = 2) (hw : x.worker = true)
    (hnp : x.prepared = false) (hunp : x.unpart = true)
    (hset : x.settle = true) (hnl : x.leases = false) :
    let x1 : BR := { x with settle := false }
    let x2 : BR := { x1 with unpart := false }
    let x3 : BR := { x2 with leases := true }
    step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x) ⟨"settleClaims", []⟩ = some (enc x1) ∧
    step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x1) ⟨"finishIndexRebuild", []⟩ = none ∧
    evalQuery Machines.BoardRecovery.boardRecoveryMachine p0 (enc x1)
      Machines.BoardRecovery.leasesReadyQuery = some (boolV false) ∧
    (x.phase = 3 →
      step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x1)
        ⟨"replayStep", [boolV false, boolV false, boolV true, boolV false]⟩ = some (enc x2) ∧
      step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x2) ⟨"finishIndexRebuild", []⟩ = none ∧
      step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x2) ⟨"confirmRecoveryLeases", []⟩ = some (enc x3) ∧
      step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x3) ⟨"finishIndexRebuild", []⟩ =
        some (enc { x3 with phase := 2, idxValid := true, worker := false })) := by
  refine ⟨?_, ?_, ?_, ?_⟩
  · exact (unpartitioned_blocks_rebuild_not_settle p0 x hp hph hw hnp hunp hset).1
  · exact (unpartitioned_blocks_rebuild_not_settle p0 x hp hph hw hnp hunp hset).2.1
  · rw [query_leasesReady]; simp [hnl]
  · intro h3
    refine ⟨?_, ?_, ?_, ?_⟩
    · have hstep := step_replayStep p0 { x with settle := false } hp false false true false
      simpa [ReplayGuard, h3, hw, hnp, hunp] using hstep
    · have hstep := step_finishIndexRebuild p0 { x with unpart := false, settle := false } hp
      simpa [hnl] using hstep
    · have hstep := step_confirmRecoveryLeases p0 { x with unpart := false, settle := false } hp
      simpa [h3, hw, hnp, hnl] using hstep
    · have hstep := step_finishIndexRebuild p0 { x with unpart := false, settle := false, leases := true } hp
      simpa [h3, hw, hnp] using hstep

/-! ## 2. Sequential `ServerLoadStep` barrier across `Open` and post-`Open` -> `Serve` -/

/-- Publication-reserve predicate matching `p.startupLeaseHealthy(now)`
(`p.startupLeaseFloor.Sub(now) > p.server.ttl/2`): guarantees strictly more
than half a TTL of remaining lease margin, preventing near-expiry (e.g. 1s left)
pass-through. -/
def healthyAt (now ttl expiresAt : Nat) : Bool :=
  decide (now + ttl / 2 < expiresAt)

theorem healthyAt_implies_liveAt_window (now ttl expiresAt dReq : Nat)
    (hh : healthyAt now ttl expiresAt = true) (hd : dReq ≤ ttl / 2) :
    liveAt (now + dReq) expiresAt = true := by
  unfold healthyAt at hh
  unfold liveAt
  simp only [decide_eq_true_eq] at hh ⊢
  omega

theorem healthyAt_extendStartupLease (now ttl expiresAt reqNow : Nat)
    (hwin : reqNow + ttl / 2 < now + ttl) :
    healthyAt reqNow ttl (extendStartupLease now ttl expiresAt) = true := by
  unfold healthyAt extendStartupLease
  split <;> simp <;> omega

structure MultiProjectState where
  br            : String → BR
  leaseExp      : String → Nat
  now           : Nat
  opened        : Bool
  handlers      : Nat
  serving       : Bool
  closing       : Bool
  offlineFailed : Bool

def initialMultiProjectState (t0 : Nat) (exp0 : String → Nat) : MultiProjectState :=
  { br := fun _ => ⟨0, false, false, false, false, false, false⟩
    leaseExp := exp0
    now := t0
    opened := false
    handlers := 0
    serving := false
    closing := false
    offlineFailed := false }

def updateFn [DecidableEq α] (f : α → β) (k : α) (v : β) : α → β :=
  fun x => if x = k then v else f x

/-- Multi-project startup, sequential per-project refresh (`Server.load` AND
shared `activateServing` / `refreshServingLeases` for both `RunForeground`
pre-`Serve` and embedded `Handler()` first-request admission), fail-closed
isolation, closing quiescence (`Server.close` waiting on `servingWorkers` and
blocking lease writes once `closing = true`), and gated background reopen
transition relation. -/
inductive ServerLoadStep (ttl : Nat) : MultiProjectState → MultiProjectState → Prop where
  | loadOpenSucceed {s : MultiProjectState} (id : String) (dOpen dRefresh : Nat)
      (hnot : s.opened = false) (hns : s.serving = false) (hnc : s.closing = false) (hnof : s.offlineFailed = false)
      (hstep : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (s.br id)) ⟨"openSucceed", []⟩ =
        some (enc { s.br id with phase := 2, leases := true, idxValid := true })) :
      ServerLoadStep ttl s
        { s with
          br := updateFn s.br id { s.br id with phase := 2, leases := true, idxValid := true }
          leaseExp := updateFn s.leaseExp id (extendStartupLease (s.now + dOpen) ttl (s.leaseExp id))
          now := s.now + dOpen + dRefresh }
  | loadOpenFail {s : MultiProjectState} (id : String) (offlineTarget : Bool) (d : Nat)
      (hnot : s.opened = false) (hns : s.serving = false) (hnc : s.closing = false) (hnof : s.offlineFailed = false)
      (hstep : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (s.br id))
        ⟨"openFail", [boolV offlineTarget]⟩ =
        some (enc { s.br id with phase := if offlineTarget then 1 else 0 })) :
      ServerLoadStep ttl s
        { s with
          br := updateFn s.br id { s.br id with phase := if offlineTarget then 1 else 0 }
          now := s.now + d
          offlineFailed := offlineTarget }
  | refreshProjectLease {s : MultiProjectState} (id : String) (dIO : Nat)
      (hns : s.serving = false) (hnc : s.closing = false) (hnof : s.offlineFailed = false)
      (hopen : (s.br id).phase = 2) :
      ServerLoadStep ttl s
        { s with
          leaseExp := updateFn s.leaseExp id (extendStartupLease s.now ttl (s.leaseExp id))
          now := s.now + dIO }
  | isolateLapsedProject {s : MultiProjectState} (id : String)
      (hns : s.serving = false) (hnc : s.closing = false) (hnof : s.offlineFailed = false)
      (hopen : (s.br id).phase = 2)
      (hunhealthy : healthyAt s.now ttl (s.leaseExp id) = false) :
      ServerLoadStep ttl s
        { s with
          br := updateFn s.br id { s.br id with phase := 0, leases := false, idxValid := false } }
  /-- End of `Server.load` (`Open()` returns): requires every opened project to
  hold `> ttl/2` reserve (`healthyAt`), BEFORE post-`Open` setup or handler
  construction begins. -/
  | finishOpenLoad {s : MultiProjectState}
      (hno : s.opened = false) (hns : s.serving = false) (hnc : s.closing = false) (hnof : s.offlineFailed = false)
      (hallHealthy : ∀ id, (s.br id).phase = 2 → healthyAt s.now ttl (s.leaseExp id) = true) :
      ServerLoadStep ttl s { s with opened := true }
  /-- Constructing an embedded HTTP handler (`Server.Handler()`): may be called
  multiple times (or concurrently) after `Open()`; never flips `serving := true`
  and never bypasses the shared first-request activation barrier. -/
  | constructHandler {s : MultiProjectState}
      (ho : s.opened = true) (hnc : s.closing = false) (hnof : s.offlineFailed = false) :
      ServerLoadStep ttl s { s with handlers := s.handlers + 1 }
  /-- Post-`Open` / post-`Handler()` / pre-first-request setup delay (`net.Listen`,
  `server-listen.json`, `options.Ready`, or embedded host initialization)
  consuming `dSetup` before request serving activates. -/
  | postOpenSetup {s : MultiProjectState} (dSetup : Nat)
      (ho : s.opened = true) (hns : s.serving = false) (hnof : s.offlineFailed = false) :
      ServerLoadStep ttl s { s with now := s.now + dSetup }
  /-- Shared serving-activation barrier (`activateServing` via `sync.Once`
  before `httpServer.Serve` and on the first `ServeHTTP` across ALL embedded
  `Handler()` instances): flips `serving := true` ONLY when `!closing` and
  EVERY opened project satisfies `healthyAt s.now ttl (s.leaseExp id) = true`. -/
  | publishServerReady {s : MultiProjectState}
      (ho : s.opened = true) (hns : s.serving = false) (hnc : s.closing = false) (hnof : s.offlineFailed = false)
      (hallHealthy : ∀ id, (s.br id).phase = 2 → healthyAt s.now ttl (s.leaseExp id) = true) :
      ServerLoadStep ttl s { s with serving := true }
  | reopenRetryFail {s : MultiProjectState} (id : String) (d : Nat)
      (hserv : s.serving = true) (hnc : s.closing = false)
      (hun : (s.br id).phase = 0) :
      ServerLoadStep ttl s { s with now := s.now + d }
  | reopenRetryPublish {s : MultiProjectState} (id : String) (dOpen dRefresh : Nat)
      (hserv : s.serving = true)
      (hgate : s.closing = false →
        healthyAt (s.now + dOpen + dRefresh) ttl (extendStartupLease (s.now + dOpen) ttl (s.leaseExp id)) = true)
      (hstep : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (s.br id))
        ⟨"reopenPublish", [boolV s.closing]⟩ =
        some (enc { s.br id with
          phase := if s.closing then 0 else 2,
          leases := if s.closing then (s.br id).leases else true,
          idxValid := if s.closing then (s.br id).idxValid else true })) :
      ServerLoadStep ttl s
        { s with
          br := updateFn s.br id
            { s.br id with
              phase := if s.closing then 0 else 2,
              leases := if s.closing then (s.br id).leases else true,
              idxValid := if s.closing then (s.br id).idxValid else true }
          leaseExp := if s.closing then s.leaseExp
            else updateFn s.leaseExp id (extendStartupLease (s.now + dOpen) ttl (s.leaseExp id))
          now := s.now + dOpen + dRefresh }
  | beginClosing {s : MultiProjectState} :
      ServerLoadStep ttl s { s with closing := true }

/-- PMQA-007 closing quiescence: once `closing = true`, no `ServerLoadStep`
can write or extend any project's leases (`leaseExp` unchanged) or activate
serving (`serving` unchanged). -/
theorem serverLoadStep_closing_blocks_refresh_and_publish (ttl : Nat)
    {s s' : MultiProjectState} (hstep : ServerLoadStep ttl s s')
    (hcl : s.closing = true) :
    s'.leaseExp = s.leaseExp ∧ s'.serving = s.serving ∧ s'.closing = true := by
  cases hstep <;> simp_all

/-- Universal serving-activation safety theorem: any `ServerLoadStep` that
flips `serving` from `false` to `true` guarantees EVERY opened project (`phase = 2`)
retains strictly more than `ttl / 2` reserve (`healthyAt s'.now ttl = true`), so
for EVERY request arriving at `s'.now + dReq` with `dReq ≤ ttl / 2` (including
immediately at activation `dReq = 0`), `liveAt` is `true` and all three lease
kernels (`ServerClaim`, `ServerGroupLease`, `ServerIntegration`) refuse
competing takeover/claim. -/
theorem serverLoadStep_publish_requires_every_ready_project_live (p : Params) (ttl : Nat)
    {s s' : MultiProjectState} (hstep : ServerLoadStep ttl s s')
    (hbefore : s.serving = false) (hafter : s'.serving = true) :
    ∀ id, (s'.br id).phase = 2 →
      healthyAt s'.now ttl (s'.leaseExp id) = true ∧
      ∀ dReq, dReq ≤ ttl / 2 →
        liveAt (s'.now + dReq) (s'.leaseExp id) = true ∧
        (∀ (cl : ServerClaim.Cl), cl.st = 2 →
          ∀ expected g tg fresh,
            step Machines.ServerClaim.serverClaimMachine p
              (ServerClaim.enc { cl with live := liveAt (s'.now + dReq) (s'.leaseExp id) })
              ⟨"takeover", [natV expected, boolV fresh, boolV false, natV g, natV tg]⟩ = none) ∧
        (∀ (gl : ServerGroupLease.Gl), gl.st = 1 →
          ∀ hdr g tg sc ex ro de,
            step Machines.ServerGroupLease.serverGroupLeaseMachine p
              (ServerGroupLease.enc { gl with live := liveAt (s'.now + dReq) (s'.leaseExp id) })
              ⟨"claim", [boolV hdr, natV g, natV tg, boolV false, boolV sc, natV ex, boolV ro, boolV de]⟩ = none) ∧
        (∀ (it : ServerIntegration.It), it.st = 1 →
          ∀ eg er rg rr se ac am ag pu ct,
            step Machines.ServerIntegration.serverIntegrationMachine p
              (ServerIntegration.enc { it with live := liveAt (s'.now + dReq) (s'.leaseExp id) })
              ⟨"claim", [natV eg, natV er, boolV rg, boolV rr, boolV se, boolV ac, boolV am,
                natV ag, enumV pu, boolV ct]⟩ = none) := by
  cases hstep with
  | loadOpenSucceed _ _ _ _ _ _ _ _ => simp at hafter; rw [hafter] at hbefore; cases hbefore
  | loadOpenFail _ _ _ _ _ _ _ _ => simp at hafter; rw [hafter] at hbefore; cases hbefore
  | refreshProjectLease _ _ _ _ _ _ => simp at hafter; rw [hafter] at hbefore; cases hbefore
  | isolateLapsedProject _ _ _ _ _ _ => simp at hafter; rw [hafter] at hbefore; cases hbefore
  | finishOpenLoad _ _ _ _ _ => simp at hafter; rw [hafter] at hbefore; cases hbefore
  | constructHandler _ _ _ => simp at hafter; rw [hafter] at hbefore; cases hbefore
  | postOpenSetup _ _ _ _ => simp at hafter; rw [hafter] at hbefore; cases hbefore
  | reopenRetryFail _ _ hs _ _ => rw [hs] at hbefore; cases hbefore
  | reopenRetryPublish _ _ _ hs _ _ => rw [hs] at hbefore; cases hbefore
  | beginClosing => simp at hafter; rw [hafter] at hbefore; cases hbefore
  | publishServerReady _ _ _ _ hallHealthy =>
    intro id hphase
    have hh : healthyAt s.now ttl (s.leaseExp id) = true := hallHealthy id hphase
    refine ⟨hh, ?_⟩
    intro dReq hdReq
    have hlive : liveAt (s.now + dReq) (s.leaseExp id) = true :=
      healthyAt_implies_liveAt_window s.now ttl (s.leaseExp id) dReq hh hdReq
    refine ⟨hlive, ?_, ?_, ?_⟩
    · intro cl hst expected g tg fresh
      rw [ServerClaim.step_takeover]
      have hv : ServerClaim.Valid { cl with live := liveAt (s.now + dReq) (s.leaseExp id) } := ⟨hst, hlive⟩
      simp [hv]
    · intro gl hst hdr g tg sc ex ro de
      exact ServerGroupLease.claim_valid_refused p _ hdr g tg sc ex ro de ⟨hst, hlive⟩
    · intro it hst eg er rg rr se ac am ag pu ct
      exact ServerIntegration.claim_valid_refused p _ eg er rg rr se ac am ag pu ct ⟨hst, hlive⟩

private theorem finishOpenLoad_requires_healthy (ttl : Nat) {s s' : MultiProjectState}
    (hstep : ServerLoadStep ttl s s') (hb : s.opened = false) (ha : s'.opened = true) :
    ∀ id, (s.br id).phase = 2 → healthyAt s.now ttl (s.leaseExp id) = true := by
  cases hstep <;> simp_all

/-- Multi-project sequential startup, partial-TTL / slow-sibling recovery,
post-`Open` -> pre-`Serve` setup-delay recovery (`refreshServingLeases`),
fail-closed isolation of chronically slow projects, background reopen retries,
closing discard, and offline fail-fast theorem. -/
theorem multi_project_load_and_reopen_trajectory
    (t0 ttl dOk dOkRef dSib dSibRef dBad dOk1 dSib1 dOk2 dSib2 dSetup dOk3 dSib3 dOkFast dReopen dReopenRef : Nat)
    (hsibErode : dSib1 ≥ ttl - ttl / 2)
    (hpass2Fast : dOk2 + dSib2 + ttl / 2 < ttl)
    (hsetupSlow : dSetup ≥ ttl - ttl / 2)
    (hserveRefFast : dOk3 + dSib3 + ttl / 2 < ttl)
    (hokFast : dOkFast + ttl / 2 < ttl)
    (hreopenFast : dReopenRef + ttl / 2 < ttl)
    (ok sib bad : String) (hne1 : sib ≠ ok) (hne2 : bad ≠ ok) (hne3 : bad ≠ sib)
    (exp0 : String → Nat) (hexpOk : exp0 ok ≤ t0) (hexpSib : exp0 sib ≤ t0)
    (retries : List Nat) :
    let s0 := initialMultiProjectState t0 exp0
    (∃ sPass1 sOpened sPostSetup sReady sIso,
      -- (1a) Pass 1 sibling erosion (even partial TTL >= ttl - ttl/2, e.g. 89s of 90s)
      -- makes ok and sib unhealthy and blocks finishOpenLoad:
      StepTrace (ServerLoadStep ttl) s0 sPass1 ∧
      healthyAt sPass1.now ttl (sPass1.leaseExp ok) = false ∧
      healthyAt sPass1.now ttl (sPass1.leaseExp sib) = false ∧
      ¬ ServerLoadStep ttl sPass1 { sPass1 with opened := true } ∧
      -- (1b) Pass 2 refreshes both > ttl/2 and finishes Open(); constructing
      -- TWO embedded handlers (handlers = 2) still keeps serving = false, and
      -- post-construct postOpenSetup erodes reserve again and BLOCKS
      -- publishServerReady until the shared activation barrier re-establishes > ttl/2:
      StepTrace (ServerLoadStep ttl) sPass1 sOpened ∧
      sOpened.opened = true ∧ sOpened.serving = false ∧
      StepTrace (ServerLoadStep ttl) sOpened sPostSetup ∧
      sPostSetup.handlers = 2 ∧ sPostSetup.serving = false ∧
      healthyAt sPostSetup.now ttl (sPostSetup.leaseExp ok) = false ∧
      ¬ ServerLoadStep ttl sPostSetup { sPostSetup with serving := true } ∧
      StepTrace (ServerLoadStep ttl) sPostSetup sReady ∧
      sReady.serving = true ∧
      (sReady.br ok).phase = 2 ∧
      (sReady.br sib).phase = 2 ∧
      (sReady.br bad).phase = 0 ∧
      healthyAt sReady.now ttl (sReady.leaseExp ok) = true ∧
      healthyAt sReady.now ttl (sReady.leaseExp sib) = true ∧
      evalQuery Machines.BoardRecovery.boardRecoveryMachine p0 (enc (sReady.br ok))
        Machines.BoardRecovery.servesRequestsQuery = some (boolV true) ∧
      evalQuery Machines.BoardRecovery.boardRecoveryMachine p0 (enc (sReady.br bad))
        Machines.BoardRecovery.servesRequestsQuery = some (boolV false) ∧
      -- (1c) Fail-closed isolation of chronically slow sib publishes ok healthy:
      StepTrace (ServerLoadStep ttl) sPass1 sIso ∧
      sIso.serving = true ∧
      (sIso.br ok).phase = 2 ∧
      (sIso.br sib).phase = 0 ∧
      healthyAt sIso.now ttl (sIso.leaseExp ok) = true ∧
      evalQuery Machines.BoardRecovery.boardRecoveryMachine p0 (enc (sIso.br sib))
        Machines.BoardRecovery.servesRequestsQuery = some (boolV false) ∧
      -- (2) Arbitrary failed backoff retries followed by gated non-closing reopen:
      (∃ sDone,
        StepTrace (ServerLoadStep ttl) sReady sDone ∧
        (sDone.br ok).phase = 2 ∧
        (sDone.br bad).phase = 2 ∧
        evalQuery Machines.BoardRecovery.boardRecoveryMachine p0 (enc (sDone.br bad))
          Machines.BoardRecovery.servesRequestsQuery = some (boolV true) ∧
        healthyAt sDone.now ttl (sDone.leaseExp bad) = true) ∧
      -- (3) Closing before reopen publish discards `bad`:
      (∃ sClosed,
        StepTrace (ServerLoadStep ttl) sReady sClosed ∧
        sClosed.closing = true ∧
        (sClosed.br bad).phase = 0 ∧
        evalQuery Machines.BoardRecovery.boardRecoveryMachine p0 (enc (sClosed.br bad))
          Machines.BoardRecovery.servesRequestsQuery = some (boolV false))) ∧
    -- (4) Offline target failure sets offlineFailed = true and blocks serving:
    (∃ sOff,
      ServerLoadStep ttl s0 sOff ∧
      sOff.offlineFailed = true ∧
      (sOff.br bad).phase = 1 ∧
      ∀ sNext : MultiProjectState, ServerLoadStep ttl sOff sNext → sNext.serving = false) := by
  intro s0
  have hok0 : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (s0.br ok)) ⟨"openSucceed", []⟩ =
      some (enc { s0.br ok with phase := 2, leases := true, idxValid := true }) := by
    rw [step_openSucceed]; rfl
  have hstep1 := ServerLoadStep.loadOpenSucceed (ttl := ttl) (s := s0) ok dOk dOkRef rfl rfl rfl rfl hok0
  let s1 : MultiProjectState :=
    { s0 with
      br := updateFn s0.br ok { s0.br ok with phase := 2, leases := true, idxValid := true }
      leaseExp := updateFn s0.leaseExp ok (extendStartupLease (s0.now + dOk) ttl (s0.leaseExp ok))
      now := s0.now + dOk + dOkRef }
  have hsib1_eq : s1.br sib = ⟨0, false, false, false, false, false, false⟩ := by
    simp [s1, updateFn, hne1, s0, initialMultiProjectState]
  have hsib0 : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (s1.br sib)) ⟨"openSucceed", []⟩ =
      some (enc { s1.br sib with phase := 2, leases := true, idxValid := true }) := by
    rw [hsib1_eq, step_openSucceed]; rfl
  have hstep2 := ServerLoadStep.loadOpenSucceed (ttl := ttl) (s := s1) sib dSib dSibRef rfl rfl rfl rfl hsib0
  let s2 : MultiProjectState :=
    { s1 with
      br := updateFn s1.br sib { s1.br sib with phase := 2, leases := true, idxValid := true }
      leaseExp := updateFn s1.leaseExp sib (extendStartupLease (s1.now + dSib) ttl (s1.leaseExp sib))
      now := s1.now + dSib + dSibRef }
  have hbad2_eq : s2.br bad = ⟨0, false, false, false, false, false, false⟩ := by
    simp [s2, s1, updateFn, hne2, hne3, s0, initialMultiProjectState]
  have hbadFail : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (s2.br bad))
      ⟨"openFail", [boolV false]⟩ = some (enc { s2.br bad with phase := 0 }) := by
    rw [hbad2_eq, step_openFail]; rfl
  have hstep3 := ServerLoadStep.loadOpenFail (ttl := ttl) (s := s2) bad false dBad rfl rfl rfl rfl hbadFail
  let s3 : MultiProjectState :=
    { s2 with
      br := updateFn s2.br bad { s2.br bad with phase := 0 }
      now := s2.now + dBad
      offlineFailed := false }
  have hokPh3 : (s3.br ok).phase = 2 := by
    have h1' : ok ≠ sib := hne1.symm; have h2' : ok ≠ bad := hne2.symm
    simp [s3, s2, s1, updateFn, h1', h2']
  have hsibPh3 : (s3.br sib).phase = 2 := by
    have h3' : sib ≠ bad := hne3.symm
    simp [s3, s2, updateFn, h3']
  have hstepP1a := ServerLoadStep.refreshProjectLease (ttl := ttl) (s := s3) ok dOk1 rfl rfl rfl hokPh3
  let sP1a : MultiProjectState :=
    { s3 with
      leaseExp := updateFn s3.leaseExp ok (extendStartupLease s3.now ttl (s3.leaseExp ok))
      now := s3.now + dOk1 }
  have hstepP1b := ServerLoadStep.refreshProjectLease (ttl := ttl) (s := sP1a) sib dSib1 rfl rfl rfl hsibPh3
  let sPass1 : MultiProjectState :=
    { sP1a with
      leaseExp := updateFn sP1a.leaseExp sib (extendStartupLease sP1a.now ttl (sP1a.leaseExp sib))
      now := sP1a.now + dSib1 }
  have htrPass1 : StepTrace (ServerLoadStep ttl) s0 sPass1 :=
    StepTrace.cons hstep1 (StepTrace.cons hstep2 (StepTrace.cons hstep3
      (StepTrace.cons hstepP1a (StepTrace.single hstepP1b))))
  have hokUnhealthy1 : healthyAt sPass1.now ttl (sPass1.leaseExp ok) = false := by
    have h1' : ok ≠ sib := hne1.symm
    have hexp : sPass1.leaseExp ok = extendStartupLease s3.now ttl (extendStartupLease (t0 + dOk) ttl (exp0 ok)) := by
      simp [sPass1, sP1a, s3, s2, s1, s0, initialMultiProjectState, updateFn, h1']
    have hnow : sPass1.now = s3.now + dOk1 + dSib1 := rfl
    have hle3 : t0 + dOk ≤ s3.now := by
      change t0 + dOk ≤ t0 + dOk + dOkRef + dSib + dSibRef + dBad; omega
    rw [hexp, hnow]; unfold healthyAt extendStartupLease; split <;> split <;> simp <;> omega
  have hsibUnhealthy1 : healthyAt sPass1.now ttl (sPass1.leaseExp sib) = false := by
    have hexp : sPass1.leaseExp sib = extendStartupLease sP1a.now ttl (extendStartupLease (s1.now + dSib) ttl (exp0 sib)) := by
      simp [sPass1, sP1a, s3, s2, s1, s0, initialMultiProjectState, updateFn, hne1]
    have hnow : sPass1.now = sP1a.now + dSib1 := rfl
    have hle : s1.now + dSib ≤ sP1a.now := by
      change t0 + dOk + dOkRef + dSib ≤ t0 + dOk + dOkRef + dSib + dSibRef + dBad + dOk1; omega
    have hexpSib1 : exp0 sib ≤ s1.now := by change exp0 sib ≤ t0 + dOk + dOkRef; omega
    rw [hexp, hnow]; unfold healthyAt extendStartupLease; split <;> split <;> simp <;> omega
  have hnoOpen1 : ¬ ServerLoadStep ttl sPass1 { sPass1 with opened := true } := by
    intro hop
    have hh := finishOpenLoad_requires_healthy ttl hop rfl rfl ok hokPh3
    rw [hokUnhealthy1] at hh; cases hh
  have honlyOkSib : ∀ id, (sPass1.br id).phase = 2 → id = ok ∨ id = sib := by
    intro id hid
    by_cases h1 : id = ok
    · exact Or.inl h1
    · by_cases h2 : id = sib
      · exact Or.inr h2
      · by_cases h3 : id = bad
        · subst h3; simp [sPass1, sP1a, s3, updateFn] at hid
        · simp [sPass1, sP1a, s3, s2, s1, s0, initialMultiProjectState, updateFn, h1, h2, h3] at hid
  -- Pass 2 -> finishOpenLoad
  have hstepP2a := ServerLoadStep.refreshProjectLease (ttl := ttl) (s := sPass1) ok dOk2 rfl rfl rfl hokPh3
  let sP2a : MultiProjectState :=
    { sPass1 with
      leaseExp := updateFn sPass1.leaseExp ok (extendStartupLease sPass1.now ttl (sPass1.leaseExp ok))
      now := sPass1.now + dOk2 }
  have hstepP2b := ServerLoadStep.refreshProjectLease (ttl := ttl) (s := sP2a) sib dSib2 rfl rfl rfl hsibPh3
  let sP2b : MultiProjectState :=
    { sP2a with
      leaseExp := updateFn sP2a.leaseExp sib (extendStartupLease sP2a.now ttl (sP2a.leaseExp sib))
      now := sP2a.now + dSib2 }
  have hokH2 : healthyAt sP2b.now ttl (sP2b.leaseExp ok) = true := by
    have h1' : ok ≠ sib := hne1.symm
    have heq : sP2b.leaseExp ok = extendStartupLease sPass1.now ttl (sPass1.leaseExp ok) := by
      simp [sP2b, sP2a, updateFn, h1']
    rw [heq]; exact healthyAt_extendStartupLease sPass1.now ttl _ (sPass1.now + dOk2 + dSib2) (by omega)
  have hsibH2 : healthyAt sP2b.now ttl (sP2b.leaseExp sib) = true := by
    have heq : sP2b.leaseExp sib = extendStartupLease sP2a.now ttl (sP2a.leaseExp sib) := by
      simp [sP2b, updateFn]
    rw [heq]; exact healthyAt_extendStartupLease sP2a.now ttl _ (sP2a.now + dSib2) (by omega)
  have hallH2 : ∀ id, (sP2b.br id).phase = 2 → healthyAt sP2b.now ttl (sP2b.leaseExp id) = true := by
    intro id hid; rcases honlyOkSib id hid with rfl | rfl
    · exact hokH2
    · exact hsibH2
  have hstepOpen := ServerLoadStep.finishOpenLoad (ttl := ttl) (s := sP2b) rfl rfl rfl rfl hallH2
  let sOpened : MultiProjectState := { sP2b with opened := true }
  have htrOpened : StepTrace (ServerLoadStep ttl) sPass1 sOpened :=
    StepTrace.cons hstepP2a (StepTrace.cons hstepP2b (StepTrace.single hstepOpen))
  -- Two embedded Handler() constructions + post-construct setup delay before first request
  have hstepH1 := ServerLoadStep.constructHandler (ttl := ttl) (s := sOpened) rfl rfl rfl
  let sH1 : MultiProjectState := { sOpened with handlers := sOpened.handlers + 1 }
  have hstepH2 := ServerLoadStep.constructHandler (ttl := ttl) (s := sH1) rfl rfl rfl
  let sH2 : MultiProjectState := { sH1 with handlers := sH1.handlers + 1 }
  have hstepSetup := ServerLoadStep.postOpenSetup (ttl := ttl) (s := sH2) dSetup rfl rfl rfl
  let sPostSetup : MultiProjectState := { sH2 with now := sH2.now + dSetup }
  have htrPostSetup : StepTrace (ServerLoadStep ttl) sOpened sPostSetup :=
    StepTrace.cons hstepH1 (StepTrace.cons hstepH2 (StepTrace.single hstepSetup))
  have hokUnhealthyPost : healthyAt sPostSetup.now ttl (sPostSetup.leaseExp ok) = false := by
    have h1' : ok ≠ sib := hne1.symm
    have hexp : sPostSetup.leaseExp ok = extendStartupLease sPass1.now ttl (sPass1.leaseExp ok) := by
      simp [sPostSetup, sH2, sH1, sOpened, sP2b, sP2a, updateFn, h1']
    have hexpPrev : sPass1.leaseExp ok ≤ sPass1.now + ttl / 2 := by
      unfold healthyAt at hokUnhealthy1; simp only [decide_eq_false_iff_not] at hokUnhealthy1; omega
    have hnow : sPostSetup.now = sPass1.now + dOk2 + dSib2 + dSetup := rfl
    rw [hexp, hnow]; unfold healthyAt extendStartupLease; split <;> simp <;> omega
  have hnoPubPost : ¬ ServerLoadStep ttl sPostSetup { sPostSetup with serving := true } := by
    intro hpub
    have hh := (serverLoadStep_publish_requires_every_ready_project_live p0 ttl hpub rfl rfl ok hokPh3).1
    rw [hokUnhealthyPost] at hh; cases hh
  -- Pre-Serve / first-request shared activation refreshServingLeases -> publishServerReady
  have hstepS3a := ServerLoadStep.refreshProjectLease (ttl := ttl) (s := sPostSetup) ok dOk3 rfl rfl rfl hokPh3
  let sS3a : MultiProjectState :=
    { sPostSetup with
      leaseExp := updateFn sPostSetup.leaseExp ok (extendStartupLease sPostSetup.now ttl (sPostSetup.leaseExp ok))
      now := sPostSetup.now + dOk3 }
  have hstepS3b := ServerLoadStep.refreshProjectLease (ttl := ttl) (s := sS3a) sib dSib3 rfl rfl rfl hsibPh3
  let sS3b : MultiProjectState :=
    { sS3a with
      leaseExp := updateFn sS3a.leaseExp sib (extendStartupLease sS3a.now ttl (sS3a.leaseExp sib))
      now := sS3a.now + dSib3 }
  have hokH3 : healthyAt sS3b.now ttl (sS3b.leaseExp ok) = true := by
    have h1' : ok ≠ sib := hne1.symm
    have heq : sS3b.leaseExp ok = extendStartupLease sPostSetup.now ttl (sPostSetup.leaseExp ok) := by
      simp [sS3b, sS3a, updateFn, h1']
    rw [heq]; exact healthyAt_extendStartupLease sPostSetup.now ttl _ (sPostSetup.now + dOk3 + dSib3) (by omega)
  have hsibH3 : healthyAt sS3b.now ttl (sS3b.leaseExp sib) = true := by
    have heq : sS3b.leaseExp sib = extendStartupLease sS3a.now ttl (sS3a.leaseExp sib) := by
      simp [sS3b, updateFn]
    rw [heq]; exact healthyAt_extendStartupLease sS3a.now ttl _ (sS3a.now + dSib3) (by omega)
  have hallH3 : ∀ id, (sS3b.br id).phase = 2 → healthyAt sS3b.now ttl (sS3b.leaseExp id) = true := by
    intro id hid; rcases honlyOkSib id hid with rfl | rfl
    · exact hokH3
    · exact hsibH3
  have hstepPub3 := ServerLoadStep.publishServerReady (ttl := ttl) (s := sS3b) rfl rfl rfl rfl hallH3
  let sReady : MultiProjectState := { sS3b with serving := true }
  have htrReady : StepTrace (ServerLoadStep ttl) sPostSetup sReady :=
    StepTrace.cons hstepS3a (StepTrace.cons hstepS3b (StepTrace.single hstepPub3))
  -- (1c) Fail-closed isolation of chronically slow sib -> ok healthy -> finishOpenLoad -> publishServerReady
  have hstepIso1 := ServerLoadStep.isolateLapsedProject (ttl := ttl) (s := sPass1) sib rfl rfl rfl hsibPh3 hsibUnhealthy1
  let sIso1 : MultiProjectState :=
    { sPass1 with br := updateFn sPass1.br sib { sPass1.br sib with phase := 0, leases := false, idxValid := false } }
  have hokPhIso : (sIso1.br ok).phase = 2 := by
    have h1' : ok ≠ sib := hne1.symm; simpa [sIso1, updateFn, h1'] using hokPh3
  have hstepIso2 := ServerLoadStep.refreshProjectLease (ttl := ttl) (s := sIso1) ok dOkFast rfl rfl rfl hokPhIso
  let sIso2 : MultiProjectState :=
    { sIso1 with
      leaseExp := updateFn sIso1.leaseExp ok (extendStartupLease sIso1.now ttl (sIso1.leaseExp ok))
      now := sIso1.now + dOkFast }
  have hokHIso : healthyAt sIso2.now ttl (sIso2.leaseExp ok) = true := by
    have heq : sIso2.leaseExp ok = extendStartupLease sIso1.now ttl (sIso1.leaseExp ok) := by
      simp [sIso2, updateFn]
    rw [heq]; exact healthyAt_extendStartupLease sIso1.now ttl _ (sIso1.now + dOkFast) (by omega)
  have hallHIso : ∀ id, (sIso2.br id).phase = 2 → healthyAt sIso2.now ttl (sIso2.leaseExp id) = true := by
    intro id hid
    by_cases h1 : id = ok
    · subst h1; exact hokHIso
    · by_cases h2 : id = sib
      · subst h2; simp [sIso2, sIso1, updateFn] at hid
      · have hprev : (sPass1.br id).phase = 2 := by simpa [sIso2, sIso1, updateFn, h2] using hid
        rcases honlyOkSib id hprev with heq | heq
        · exact absurd heq h1
        · exact absurd heq h2
  have hstepIsoOpen := ServerLoadStep.finishOpenLoad (ttl := ttl) (s := sIso2) rfl rfl rfl rfl hallHIso
  let sIso3 : MultiProjectState := { sIso2 with opened := true }
  have hstepIsoPub := ServerLoadStep.publishServerReady (ttl := ttl) (s := sIso3) rfl rfl rfl rfl hallHIso
  let sIso : MultiProjectState := { sIso3 with serving := true }
  have htrIso : StepTrace (ServerLoadStep ttl) sPass1 sIso :=
    StepTrace.cons hstepIso1 (StepTrace.cons hstepIso2 (StepTrace.cons hstepIsoOpen (StepTrace.single hstepIsoPub)))
  have hokReadyPh : (sReady.br ok).phase = 2 := hokPh3
  have hbadPhase : (sReady.br bad).phase = 0 := by
    simp [sReady, sS3b, sS3a, sPostSetup, sH2, sH1, sOpened, sP2b, sP2a, sPass1, sP1a, s3, updateFn]
  have hsibIsoPhase : (sIso.br sib).phase = 0 := by simp [sIso, sIso3, sIso2, sIso1, updateFn]
  have runRetries : ∀ (ds : List Nat) (s : MultiProjectState),
      s.serving = true → s.closing = false → (s.br bad).phase = 0 →
      ∃ s', StepTrace (ServerLoadStep ttl) s s' ∧
        s'.br = s.br ∧ s'.serving = true ∧ s'.closing = false := by
    intro ds
    induction ds with
    | nil => intro s hs hc _; exact ⟨s, StepTrace.nil s, rfl, hs, hc⟩
    | cons d rest ih =>
      intro s hs hc hb
      have hrf := ServerLoadStep.reopenRetryFail (ttl := ttl) (s := s) bad d hs hc hb
      obtain ⟨s', htr', hbr', hs', hc'⟩ := ih { s with now := s.now + d } hs hc hb
      exact ⟨s', StepTrace.cons hrf htr', hbr', hs', hc'⟩
  refine ⟨?_, ?_⟩
  · refine ⟨sPass1, sOpened, sPostSetup, sReady, sIso, htrPass1, hokUnhealthy1, hsibUnhealthy1, hnoOpen1,
      htrOpened, rfl, rfl, htrPostSetup, rfl, rfl, hokUnhealthyPost, hnoPubPost, htrReady, rfl,
      hokReadyPh, hsibPh3, hbadPhase, hokH3, hsibH3, ?_, ?_,
      htrIso, rfl, hokPhIso, hsibIsoPhase, hokHIso, ?_, ?_, ?_⟩
    · rw [query_servesRequests p0 _ (by omega)]; simp [hokReadyPh]
    · rw [query_servesRequests p0 _ (by omega)]; simp [hbadPhase]
    · rw [query_servesRequests p0 _ (by omega)]; simp [hsibIsoPhase]
    · obtain ⟨sMid, htrMid, hbrMid, hservMid, hncMid⟩ := runRetries retries sReady rfl rfl hbadPhase
      have hbadMid : (sMid.br bad).phase = 0 := by rw [hbrMid]; exact hbadPhase
      have hpub : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (sMid.br bad))
          ⟨"reopenPublish", [boolV sMid.closing]⟩ =
          some (enc { sMid.br bad with
            phase := if sMid.closing then 0 else 2,
            leases := if sMid.closing then (sMid.br bad).leases else true,
            idxValid := if sMid.closing then (sMid.br bad).idxValid else true }) := by
        have h := step_reopenPublish p0 (sMid.br bad) sMid.closing
        simpa [hbadMid, hncMid] using h
      have hgateReopen : sMid.closing = false →
          healthyAt (sMid.now + dReopen + dReopenRef) ttl
            (extendStartupLease (sMid.now + dReopen) ttl (sMid.leaseExp bad)) = true := fun _ =>
        healthyAt_extendStartupLease (sMid.now + dReopen) ttl _ (sMid.now + dReopen + dReopenRef) (by omega)
      have hstepPub := ServerLoadStep.reopenRetryPublish (ttl := ttl) (s := sMid)
        bad dReopen dReopenRef hservMid hgateReopen hpub
      let sDone : MultiProjectState :=
        { sMid with
          br := updateFn sMid.br bad
            { sMid.br bad with
              phase := if sMid.closing then 0 else 2,
              leases := if sMid.closing then (sMid.br bad).leases else true,
              idxValid := if sMid.closing then (sMid.br bad).idxValid else true }
          leaseExp := if sMid.closing then sMid.leaseExp
            else updateFn sMid.leaseExp bad (extendStartupLease (sMid.now + dReopen) ttl (sMid.leaseExp bad))
          now := sMid.now + dReopen + dReopenRef }
      have hokDone : (sDone.br ok).phase = 2 := by
        have hne' : ok ≠ bad := hne2.symm
        simp [sDone, updateFn, hne', hbrMid, hokReadyPh]
      have hbadDone : (sDone.br bad).phase = 2 := by simp [sDone, updateFn, hncMid]
      refine ⟨sDone, StepTrace.trans htrMid (StepTrace.single hstepPub), hokDone, hbadDone, ?_, ?_⟩
      · rw [query_servesRequests p0 _ (by omega)]; simp [hbadDone]
      · simp only [sDone, hncMid, Bool.false_eq_true, ↓reduceIte, updateFn]
        exact healthyAt_extendStartupLease (sMid.now + dReopen) ttl _ (sMid.now + dReopen + dReopenRef) (by omega)
    · have hstepClose := ServerLoadStep.beginClosing (ttl := ttl) (s := sReady)
      let sC1 : MultiProjectState := { sReady with closing := true }
      have hpubC : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (sC1.br bad))
          ⟨"reopenPublish", [boolV sC1.closing]⟩ =
          some (enc { sC1.br bad with
            phase := if sC1.closing then 0 else 2,
            leases := if sC1.closing then (sC1.br bad).leases else true,
            idxValid := if sC1.closing then (sC1.br bad).idxValid else true }) := by
        have hbr0 : { sC1.br bad with
            phase := if sC1.closing then 0 else 2,
            leases := if sC1.closing then (sC1.br bad).leases else true,
            idxValid := if sC1.closing then (sC1.br bad).idxValid else true } = sC1.br bad := by
          cases h : sC1.br bad
          have hp : (sC1.br bad).phase = 0 := by simpa [sC1] using hbadPhase
          rw [h] at hp; simp only at hp; simp [sC1, hp]
        rw [hbr0]
        have h := step_reopenPublish p0 (sC1.br bad) sC1.closing
        simpa [sC1, hbadPhase] using h
      have hstepDisc := ServerLoadStep.reopenRetryPublish (ttl := ttl) (s := sC1)
        bad dReopen dReopenRef rfl (by intro h; simp [sC1] at h) hpubC
      let sClosed : MultiProjectState :=
        { sC1 with
          br := updateFn sC1.br bad
            { sC1.br bad with
              phase := if sC1.closing then 0 else 2,
              leases := if sC1.closing then (sC1.br bad).leases else true,
              idxValid := if sC1.closing then (sC1.br bad).idxValid else true }
          leaseExp := if sC1.closing then sC1.leaseExp
            else updateFn sC1.leaseExp bad (extendStartupLease (sC1.now + dReopen) ttl (sC1.leaseExp bad))
          now := sC1.now + dReopen + dReopenRef }
      have hbadDisc : (sClosed.br bad).phase = 0 := by simp [sClosed, sC1, updateFn]
      refine ⟨sClosed, StepTrace.cons hstepClose (StepTrace.single hstepDisc), rfl, hbadDisc, ?_⟩
      rw [query_servesRequests p0 _ (by omega)]; simp [hbadDisc]
  · have hbadOff : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (s0.br bad))
        ⟨"openFail", [boolV true]⟩ = some (enc { s0.br bad with phase := 1 }) := by
      rw [step_openFail]; rfl
    have hstepOff := ServerLoadStep.loadOpenFail (ttl := ttl) (s := s0) bad true dBad rfl rfl rfl rfl hbadOff
    refine ⟨_, hstepOff, rfl, by simp [updateFn], ?_⟩
    intro sNext hsNext
    cases hsNext <;> simp_all [s0, initialMultiProjectState]

/-! ## 3. `pauseImportLeases` skip protection -/

structure PersistedLease where
  startupActive : Bool
  expiresAt : Nat
  deriving DecidableEq

def applyImportPause (importBroken crashed importPending pendingErr
    serviceGroupPending serviceGroupErr : Bool)
    (lockedAt held : Nat) (leases : List PersistedLease) : List PersistedLease :=
  let projDec := runProjectPauseGate importBroken crashed (decide (held > 0))
    importPending pendingErr serviceGroupPending serviceGroupErr
  if projDec != 1 then leases
  else leases.map fun l =>
    let dec := runLeaseExtendGate l.startupActive (decide (l.expiresAt > lockedAt))
    if dec == 1 then { l with expiresAt := l.expiresAt + held } else l

theorem pause_import_leases_protection
    (importBroken crashed importPending pendingErr serviceGroupPending serviceGroupErr : Bool)
    (lockedAt held : Nat) (leases : List PersistedLease) :
    ((importBroken = true ∨ crashed = true ∨ held = 0 ∨ importPending = true ∨
      pendingErr = true ∨ serviceGroupPending = true ∨ serviceGroupErr = true) →
      applyImportPause importBroken crashed importPending pendingErr
        serviceGroupPending serviceGroupErr lockedAt held leases = leases) ∧
    (importBroken = false → crashed = false → held > 0 →
      importPending = false → pendingErr = false →
      serviceGroupPending = false → serviceGroupErr = false →
      applyImportPause false false false false false false lockedAt held leases =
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
      · exact Or.inr (Or.inr (Or.inl (by subst h; rfl)))
      · exact Or.inr (Or.inr (Or.inr (Or.inl h)))
      · exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inl h))))
      · exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl h)))))
      · exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr h)))))
    have hskip := projectPauseGate_skips_on_any_blocker importBroken crashed (decide (held > 0))
      importPending pendingErr serviceGroupPending serviceGroupErr hblk'
    simp [applyImportPause, hskip]
  · intro _ _ hpos _ _ _ _
    have hp : decide (held > 0) = true := decide_eq_true hpos
    have hallow : runProjectPauseGate false false true false false false false = 1 := by
      rw [projectPauseGate_spec]; rfl
    unfold applyImportPause
    simp only [hp, hallow, bne_self_eq_false, Bool.false_eq_true, ↓reduceIte]
    apply List.map_congr_left
    intro l _
    rw [leaseExtendGate_spec]
    cases l.startupActive <;> cases decide (l.expiresAt > lockedAt) <;> rfl

/-! ## 4. Negative controls -/

theorem neg_ctrl_slow_index_or_load_lapses_without_boundary_refresh (p : Params)
    (hp : 2 ≤ p "maxGen") (t0 exp0 delta ttl : Nat)
    (hlapsed : exp0 ≤ t0) (httl : ttl > 0) (hslow : delta ≥ ttl) :
    let expWithoutBoundary := extendStartupLease t0 ttl exp0
    let expWithBoundary := extendStartupLease (t0 + delta) ttl expWithoutBoundary
    let clNoBoundary : ServerClaim.Cl := ⟨true, 2, 1, liveAt (t0 + delta) expWithoutBoundary⟩
    let clWithBoundary : ServerClaim.Cl := ⟨true, 2, 1, liveAt (t0 + delta) expWithBoundary⟩
    liveAt (t0 + delta) expWithoutBoundary = false ∧
    step Machines.ServerClaim.serverClaimMachine p (ServerClaim.enc clNoBoundary)
      ⟨"takeover", [natV 1, boolV true, boolV false, natV 0, natV 0]⟩ =
      some (ServerClaim.enc ⟨true, 2, 2, true⟩) ∧
    liveAt (t0 + delta) expWithBoundary = true ∧
    step Machines.ServerClaim.serverClaimMachine p (ServerClaim.enc clWithBoundary)
      ⟨"takeover", [natV 1, boolV true, boolV false, natV 0, natV 0]⟩ = none := by
  have hnb : liveAt (t0 + delta) (extendStartupLease t0 ttl exp0) = false := by
    unfold liveAt extendStartupLease; split <;> simp <;> omega
  have hwb : liveAt (t0 + delta) (extendStartupLease (t0 + delta) ttl (extendStartupLease t0 ttl exp0)) = true :=
    liveAt_extendStartupLease (t0 + delta) ttl _ (t0 + delta) (by omega)
  refine ⟨hnb, ?_, hwb, ?_⟩
  · rw [ServerClaim.step_takeover]
    have h1 : 1 ≤ p "maxGen" := by omega
    have h0 : 0 ≤ p "maxGen" := by omega
    simp [ServerClaim.Valid, hnb, h1, h0, hp]
  · rw [ServerClaim.step_takeover]
    have hv : ServerClaim.Valid ⟨true, 2, 1, liveAt (t0 + delta) (extendStartupLease (t0 + delta) ttl (extendStartupLease t0 ttl exp0))⟩ :=
      ⟨rfl, hwb⟩
    simp [hv]

def brokenApplyImportPauseNoServiceGroupCheck (lockedAt held : Nat)
    (leases : List PersistedLease) : List PersistedLease :=
  applyImportPause false false false false false false lockedAt held leases

theorem neg_ctrl_dropping_service_group_guard_overwrites_lease :
    let l : PersistedLease := ⟨true, 100⟩
    brokenApplyImportPauseNoServiceGroupCheck 50 30 [l] = [⟨true, 130⟩] ∧
    applyImportPause false false false false true false 50 30 [l] = [l] := by
  decide

/-- A sweep over any finite registry. Before serving this loads projects,
after activation it publishes previously isolated projects. Reserve is
checked at the common deadline, so later siblings cannot erode it. -/
theorem finite_registry_sweep (ttl deadline : Nat) (cost : String → Nat)
    (ps : List String) (s : MultiProjectState)
    (unique : ps.Nodup) (fresh : ∀ i ∈ ps, (s.br i).phase = 0)
    (mode : s.opened = s.serving) (nc : s.closing = false) (ok : s.offlineFailed = false)
    (budget : s.now + (ps.map cost).sum ≤ deadline)
    (reserve : deadline + ttl / 2 < s.now + ttl)
    (live : ∀ i, (s.br i).phase = 2 → deadline + ttl / 2 < s.leaseExp i) :
    ∃ t, StepTrace (ServerLoadStep ttl) s t ∧
      t.now = s.now + (ps.map cost).sum ∧ t.serving = s.serving ∧ t.opened = s.opened ∧
      t.closing = false ∧ t.offlineFailed = false ∧
      (∀ i, (t.br i).phase = if i ∈ ps then 2 else (s.br i).phase) ∧
      ∀ i, (t.br i).phase = 2 → deadline + ttl / 2 < t.leaseExp i := by
  induction ps generalizing s with
  | nil => exact ⟨s, .nil _, by simp, rfl, rfl, nc, ok, by simp, live⟩
  | cons i ps ih =>
    simp only [List.map_cons, List.sum_cons] at budget
    have hz := fresh i (by simp)
    obtain ⟨hi, hp⟩ := List.nodup_cons.mp unique
    let u : MultiProjectState := { s with
      br := updateFn s.br i { s.br i with phase := 2, leases := true, idxValid := true }
      leaseExp := updateFn s.leaseExp i (extendStartupLease s.now ttl (s.leaseExp i))
      now := s.now + cost i }
    have ext : deadline + ttl / 2 < u.leaseExp i := by
      simp [u, updateFn, extendStartupLease]
      split <;> omega
    have edge : ServerLoadStep ttl s u := by
      cases hs : s.serving with
      | false =>
        apply ServerLoadStep.loadOpenSucceed i 0 (cost i) (mode.trans hs) hs nc ok
        rw [step_openSucceed, ite_eq_left hz]
      | true =>
        have gate : s.closing = false →
            healthyAt (s.now + 0 + cost i) ttl (extendStartupLease (s.now + 0) ttl (s.leaseExp i)) = true := by
          simp [u, updateFn] at ext
          simp [healthyAt]
          omega
        have h := step_reopenPublish p0 (s.br i) s.closing
        rw [ite_eq_left hz] at h
        have he := ServerLoadStep.reopenRetryPublish (ttl := ttl) (s := s) i 0 (cost i) hs gate
          (by simp only [nc, Bool.false_eq_true, ↓reduceIte] at h ⊢; exact h)
        simpa only [u, Nat.add_zero, nc, Bool.false_eq_true, ↓reduceIte] using he
    have uf : ∀ k ∈ ps, (u.br k).phase = 0 := by
      intro k hk
      have ne : k ≠ i := by rintro rfl; contradiction
      simpa [u, updateFn, ne] using fresh k (by simp [hk])
    have ul : ∀ k, (u.br k).phase = 2 → deadline + ttl / 2 < u.leaseExp k := by
      intro k
      by_cases eq : k = i
      · subst k; exact fun _ => ext
      simpa [u, updateFn, eq] using live k
    obtain ⟨t, tr, ht, hs, ho, hc, hf, phases, hl⟩ :=
      ih u hp uf mode nc ok (by simp [u]; omega) (by simp [u]; omega) ul
    refine ⟨t, .cons edge tr, by simp [ht, u, Nat.add_assoc], hs, ho, hc, hf, ?_, hl⟩
    intro k
    rw [phases]
    by_cases eq : k = i
    · subst k; simp [hi, u, updateFn]
    simp [eq, u, updateFn]

private theorem isolate_registry (ttl : Nat) (ps : List String) (s : MultiProjectState)
    (h : ∀ i ∈ ps, (s.br i).phase = 0) (ho : s.opened = false)
    (hs : s.serving = false) (hc : s.closing = false) (hf : s.offlineFailed = false) :
    StepTrace (ServerLoadStep ttl) s s := by
  induction ps with
  | nil => exact .nil _
  | cons i ps ih =>
    have hz := h i (by simp)
    have he := ServerLoadStep.loadOpenFail (ttl := ttl) (s := s) i false 0 ho hs hc hf
      (by rw [step_openFail, ite_eq_left hz])
    have hu : updateFn s.br i { s.br i with phase := 0 } = s.br := by
      funext k; by_cases eq : k = i
      · subst k; simp [updateFn, ← hz]
      simp [updateFn, eq]
    change ServerLoadStep ttl s {s with br := updateFn s.br i {s.br i with phase := 0}, offlineFailed := false} at he
    rw [hu, ← hf] at he
    exact .cons he (ih (fun k hk => h k (by simp [hk])))

/-- Any disjoint split of a finite registry into immediate successes and
failed opens. Activate only the first set, then reopen every failed project
in order. The time bound is on a successful sweep, not on registry size. -/
theorem finite_registry_load_reopen (ready retry : List String)
    (unique : (ready ++ retry).Nodup) (ttl now : Nat) (cost exp : String → Nat)
    (fast : (ready.map cost).sum + (retry.map cost).sum + ttl / 2 < ttl) :
    ∃ opened serving final,
      StepTrace (ServerLoadStep ttl) (initialMultiProjectState now exp) opened ∧
      opened.serving = false ∧ ServerLoadStep ttl opened serving ∧ serving.serving = true ∧
      (∀ i, (serving.br i).phase = if i ∈ ready then 2 else 0) ∧
      (∀ i, (serving.br i).phase = 2 → healthyAt serving.now ttl (serving.leaseExp i) = true) ∧
      StepTrace (ServerLoadStep ttl) serving final ∧ final.serving = true ∧
      (∀ i, (final.br i).phase = if i ∈ ready ++ retry then 2 else 0) ∧
      ∀ i, (final.br i).phase = 2 → healthyAt final.now ttl (final.leaseExp i) = true := by
  let d := now + (ready.map cost).sum + (retry.map cost).sum
  let s := initialMultiProjectState now exp
  obtain ⟨hu, hv, disj⟩ := List.nodup_append.mp unique
  have fail := isolate_registry ttl retry s (fun _ _ => rfl) rfl rfl rfl rfl
  obtain ⟨u, tu, time, hs, ho, hc, hf, ph, live⟩ :=
    finite_registry_sweep ttl d cost ready s hu (fun _ _ => rfl) rfl rfl rfl
      (by simp [d, s, initialMultiProjectState]) (by simp [d, s, initialMultiProjectState]; omega)
      (by intro i; simp [s, initialMultiProjectState])
  change u.now = now + _ at time
  have safe : ∀ i, (u.br i).phase = 2 → healthyAt u.now ttl (u.leaseExp i) = true := by
    intro i hi
    have h := live i hi
    unfold d at h
    simp only [healthyAt, decide_eq_true_eq]; omega
  let v := { u with opened := true }
  let w := { v with serving := true }
  have op : ServerLoadStep ttl u v := .finishOpenLoad ho hs hc hf safe
  have pub : ServerLoadStep ttl v w := .publishServerReady rfl hs hc hf safe
  have fresh : ∀ i ∈ retry, (w.br i).phase = 0 := by
    intro i hi
    have ne : i ∉ ready := fun h => disj i h i hi rfl
    change (u.br i).phase = 0
    rw [ph]; simp [ne, s, initialMultiProjectState]
  obtain ⟨t, tr, ht, hserv, _, _, _, pt, lt⟩ :=
    finite_registry_sweep ttl d cost retry w hv fresh rfl hc hf
      (by simp [w, v, time, d]) (by simp [w, v, time, d]; omega) live
  refine ⟨v, w, t, .trans fail (.trans tu (.single op)), hs, pub, rfl, ph, safe, tr, hserv, ?_, ?_⟩
  · intro i
    change (t.br i).phase = _
    rw [pt]
    change (if i ∈ retry then 2 else (u.br i).phase) = _
    rw [ph]
    by_cases h : i ∈ retry <;> simp [h, s, initialMultiProjectState]
  · intro i hi
    have eq : t.now = d := by simp [ht, w, v, time, d]
    simpa [healthyAt, eq] using lt i hi

def audited : List Lean.Name := [
  ``finite_registry_sweep, ``finite_registry_load_reopen,
  ``prepared_vs_unpartitioned_settlement_split,
  ``two_tier_settlement_preconditions,
  ``StartupLeaseOpen.liveAt_extendStartupLease,
  ``StartupLeaseOpen.publication_boundary_startup_leases_prevent_takeover,
  ``StartupLeaseOpen.project_open_strict_stage_order_and_ready_leases,
  ``StartupLeaseOpen.openStep_strict_rank_order,
  ``healthyAt_implies_liveAt_window,
  ``serverLoadStep_closing_blocks_refresh_and_publish,
  ``serverLoadStep_publish_requires_every_ready_project_live,
  ``multi_project_load_and_reopen_trajectory,
  ``pause_import_leases_protection,
  ``neg_ctrl_slow_index_or_load_lapses_without_boundary_refresh,
  ``neg_ctrl_dropping_service_group_guard_overwrites_lease
]

end KanderFormal.Proofs.StartupLeaseRecovery
