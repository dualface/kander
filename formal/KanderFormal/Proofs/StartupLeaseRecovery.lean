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
sequential per-project publication-boundary lease refresh with fail-closed slow-
project isolation (`ServerLoadStep`), background reopen trajectories, and
`pauseImportLeases` skip protection across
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
open KanderFormal.Proofs.FormMigration
open KanderFormal.Proofs.StartupLeaseOpen

private abbrev p0 : Params := fun _ => 0

/-! ## 1. `Prepared` vs `Unpartitioned` split and two-tier settlement preconditions -/

theorem prepared_vs_unpartitioned_settlement_split (x : BR) (hp : x.phase < 5)
    (hph : x.phase = 3 ∨ (x.phase = 2 ∧ x.settle = true)) (hw : x.worker = true) :
    (x.prepared = true →
      step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x)
        ⟨"replayStep", [boolV true, boolV false, boolV false, boolV x.unpart]⟩ =
        some (enc { x with prepared := false, settle := true })) ∧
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

theorem two_tier_settlement_preconditions (x : BR) (hp : x.phase < 5)
    (hph : x.phase = 3 ∨ x.phase = 2) (hw : x.worker = true)
    (hnp : x.prepared = false) (hunp : x.unpart = true) (hset : x.settle = true) :
    let x1 : BR := { x with settle := false, leases := true }
    let x2 : BR := { x1 with unpart := false }
    step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x) ⟨"settleClaims", []⟩ = some (enc x1) ∧
    step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x1) ⟨"finishIndexRebuild", []⟩ = none ∧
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

/-! ## 2. Sequential multi-project `ServerLoadStep` barrier, isolation & reopen -/

structure MultiProjectState where
  br            : String → BR
  leaseExp      : String → Nat
  now           : Nat
  serving       : Bool
  closing       : Bool
  offlineFailed : Bool

def initialMultiProjectState (t0 : Nat) (exp0 : String → Nat) : MultiProjectState :=
  { br := fun _ => ⟨0, false, false, false, false, false, false⟩
    leaseExp := exp0
    now := t0
    serving := false
    closing := false
    offlineFailed := false }

def updateFn [DecidableEq α] (f : α → β) (k : α) (v : β) : α → β :=
  fun x => if x = k then v else f x

/-- Multi-project server load, sequential per-project publication-boundary
lease refresh, fail-closed isolation of chronically slow projects, and gated
background reopen transition relation (`internal/server/server.go`,
`internal/server/startup_leases.go`, `internal/server/project_reopen.go`).
`refreshProjectLease` computes one project's deadline BEFORE its disk/index I/O
and advances the shared server clock by `dIO`, so a slow sibling refresh
(`dIO ≥ ttl`) can lapse earlier projects; `publishServerReady` is strictly
guarded by `liveAt s.now = true` on every opened project. -/
inductive ServerLoadStep (ttl : Nat) : MultiProjectState → MultiProjectState → Prop where
  | loadOpenSucceed {s : MultiProjectState} (id : String) (dOpen dRefresh : Nat)
      (hnot : s.serving = false) (hnof : s.offlineFailed = false)
      (hstep : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (s.br id)) ⟨"openSucceed", []⟩ =
        some (enc { s.br id with phase := 2, leases := true, idxValid := true })) :
      ServerLoadStep ttl s
        { s with
          br := updateFn s.br id { s.br id with phase := 2, leases := true, idxValid := true }
          leaseExp := updateFn s.leaseExp id (extendStartupLease (s.now + dOpen) ttl (s.leaseExp id))
          now := s.now + dOpen + dRefresh }
  | loadOpenFail {s : MultiProjectState} (id : String) (offlineTarget : Bool) (d : Nat)
      (hnot : s.serving = false) (hnof : s.offlineFailed = false)
      (hstep : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (s.br id))
        ⟨"openFail", [boolV offlineTarget]⟩ =
        some (enc { s.br id with phase := if offlineTarget then 1 else 0 })) :
      ServerLoadStep ttl s
        { s with
          br := updateFn s.br id { s.br id with phase := if offlineTarget then 1 else 0 }
          now := s.now + d
          offlineFailed := offlineTarget }
  | refreshProjectLease {s : MultiProjectState} (id : String) (dIO : Nat)
      (hnot : s.serving = false) (hnof : s.offlineFailed = false)
      (hopen : (s.br id).phase = 2) :
      ServerLoadStep ttl s
        { s with
          leaseExp := updateFn s.leaseExp id (extendStartupLease s.now ttl (s.leaseExp id))
          now := s.now + dIO }
  | isolateLapsedProject {s : MultiProjectState} (id : String)
      (hnot : s.serving = false) (hnof : s.offlineFailed = false)
      (hopen : (s.br id).phase = 2)
      (hlapsed : liveAt s.now (s.leaseExp id) = false) :
      ServerLoadStep ttl s
        { s with
          br := updateFn s.br id { s.br id with phase := 0, leases := false, idxValid := false } }
  | publishServerReady {s : MultiProjectState}
      (hnot : s.serving = false) (hnof : s.offlineFailed = false)
      (hallLive : ∀ id, (s.br id).phase = 2 → liveAt s.now (s.leaseExp id) = true) :
      ServerLoadStep ttl s { s with serving := true }
  | reopenRetryFail {s : MultiProjectState} (id : String) (d : Nat)
      (hserv : s.serving = true) (hnc : s.closing = false)
      (hun : (s.br id).phase = 0) :
      ServerLoadStep ttl s { s with now := s.now + d }
  | reopenRetryPublish {s : MultiProjectState} (id : String) (dOpen dRefresh : Nat)
      (hserv : s.serving = true)
      (hgate : s.closing = false →
        liveAt (s.now + dOpen + dRefresh) (extendStartupLease (s.now + dOpen) ttl (s.leaseExp id)) = true)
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

/-- Universal publication-gate safety theorem: any `ServerLoadStep` transitioning
`serving` from `false` to `true` guarantees EVERY opened project (`phase = 2`)
satisfies `liveAt s'.now (s'.leaseExp id) = true`, so all three lease kernels
(`ServerClaim`, `ServerGroupLease`, `ServerIntegration`) refuse competing
takeover/claim at the moment serving starts. -/
theorem serverLoadStep_publish_requires_every_ready_project_live (p : Params) (ttl : Nat)
    {s s' : MultiProjectState} (hstep : ServerLoadStep ttl s s')
    (hbefore : s.serving = false) (hafter : s'.serving = true) :
    ∀ id, (s'.br id).phase = 2 →
      liveAt s'.now (s'.leaseExp id) = true ∧
      (∀ (cl : ServerClaim.Cl), cl.st = 2 →
        ∀ expected g tg fresh,
          step Machines.ServerClaim.serverClaimMachine p
            (ServerClaim.enc { cl with live := liveAt s'.now (s'.leaseExp id) })
            ⟨"takeover", [natV expected, boolV fresh, boolV false, natV g, natV tg]⟩ = none) ∧
      (∀ (gl : ServerGroupLease.Gl), gl.st = 1 →
        ∀ hdr g tg sc ex ro de,
          step Machines.ServerGroupLease.serverGroupLeaseMachine p
            (ServerGroupLease.enc { gl with live := liveAt s'.now (s'.leaseExp id) })
            ⟨"claim", [boolV hdr, natV g, natV tg, boolV false, boolV sc, natV ex, boolV ro, boolV de]⟩ = none) ∧
      (∀ (it : ServerIntegration.It), it.st = 1 →
        ∀ eg er rg rr se ac am ag pu ct,
          step Machines.ServerIntegration.serverIntegrationMachine p
            (ServerIntegration.enc { it with live := liveAt s'.now (s'.leaseExp id) })
            ⟨"claim", [natV eg, natV er, boolV rg, boolV rr, boolV se, boolV ac, boolV am,
              natV ag, enumV pu, boolV ct]⟩ = none) := by
  cases hstep with
  | loadOpenSucceed _ _ _ _ _ _ => simp at hafter; rw [hafter] at hbefore; cases hbefore
  | loadOpenFail _ _ _ _ _ _ => simp at hafter; rw [hafter] at hbefore; cases hbefore
  | refreshProjectLease _ _ _ _ _ => simp at hafter; rw [hafter] at hbefore; cases hbefore
  | isolateLapsedProject _ _ _ _ _ => simp at hafter; rw [hafter] at hbefore; cases hbefore
  | reopenRetryFail _ _ hs _ _ => rw [hs] at hbefore; cases hbefore
  | reopenRetryPublish _ _ _ hs _ _ => rw [hs] at hbefore; cases hbefore
  | beginClosing => simp at hafter; rw [hafter] at hbefore; cases hbefore
  | publishServerReady _ _ hallLive =>
    intro id hphase
    have hlive : liveAt s.now (s.leaseExp id) = true := hallLive id hphase
    refine ⟨hlive, ?_, ?_, ?_⟩
    · intro cl hst expected g tg fresh
      rw [ServerClaim.step_takeover]
      have hv : ServerClaim.Valid { cl with live := liveAt s.now (s.leaseExp id) } := ⟨hst, hlive⟩
      simp [hv]
    · intro gl hst hdr g tg sc ex ro de
      exact ServerGroupLease.claim_valid_refused p _ hdr g tg sc ex ro de ⟨hst, hlive⟩
    · intro it hst eg er rg rr se ac am ag pu ct
      exact ServerIntegration.claim_valid_refused p _ eg er rg rr se ac am ag pu ct ⟨hst, hlive⟩

/-- Multi-project sequential refresh, slow-sibling recovery, fail-closed isolation,
background reopen retry trajectory, closing discard, and offline fail-fast theorem. -/
theorem multi_project_load_and_reopen_trajectory
    (t0 ttl dOk dOkRef dSib dSibRef dBad dOk1 dSib1 dOk2 dSib2 dOkFast dReopen dReopenRef : Nat)
    (_httl : ttl > 0) (hsibSlow : dSib1 ≥ ttl) (hpass2Fast : dOk2 + dSib2 < ttl)
    (hokFast : dOkFast < ttl) (hreopenFast : dReopenRef < ttl)
    (ok sib bad : String) (hne1 : sib ≠ ok) (hne2 : bad ≠ ok) (hne3 : bad ≠ sib)
    (exp0 : String → Nat) (hexpOk : exp0 ok ≤ t0) (hexpSib : exp0 sib ≤ t0)
    (retries : List Nat) :
    let s0 := initialMultiProjectState t0 exp0
    (∃ sPass1 sReady sIso,
      StepTrace (ServerLoadStep ttl) s0 sPass1 ∧
      liveAt sPass1.now (sPass1.leaseExp ok) = false ∧
      liveAt sPass1.now (sPass1.leaseExp sib) = false ∧
      ¬ ServerLoadStep ttl sPass1 { sPass1 with serving := true } ∧
      StepTrace (ServerLoadStep ttl) sPass1 sReady ∧
      sReady.serving = true ∧
      (sReady.br ok).phase = 2 ∧
      (sReady.br sib).phase = 2 ∧
      (sReady.br bad).phase = 0 ∧
      liveAt sReady.now (sReady.leaseExp ok) = true ∧
      liveAt sReady.now (sReady.leaseExp sib) = true ∧
      evalQuery Machines.BoardRecovery.boardRecoveryMachine p0 (enc (sReady.br ok))
        Machines.BoardRecovery.servesRequestsQuery = some (boolV true) ∧
      evalQuery Machines.BoardRecovery.boardRecoveryMachine p0 (enc (sReady.br bad))
        Machines.BoardRecovery.servesRequestsQuery = some (boolV false) ∧
      StepTrace (ServerLoadStep ttl) sPass1 sIso ∧
      sIso.serving = true ∧
      (sIso.br ok).phase = 2 ∧
      (sIso.br sib).phase = 0 ∧
      liveAt sIso.now (sIso.leaseExp ok) = true ∧
      evalQuery Machines.BoardRecovery.boardRecoveryMachine p0 (enc (sIso.br sib))
        Machines.BoardRecovery.servesRequestsQuery = some (boolV false) ∧
      (∃ sDone,
        StepTrace (ServerLoadStep ttl) sReady sDone ∧
        (sDone.br ok).phase = 2 ∧
        (sDone.br bad).phase = 2 ∧
        evalQuery Machines.BoardRecovery.boardRecoveryMachine p0 (enc (sDone.br bad))
          Machines.BoardRecovery.servesRequestsQuery = some (boolV true) ∧
        liveAt sDone.now (sDone.leaseExp bad) = true) ∧
      (∃ sClosed,
        StepTrace (ServerLoadStep ttl) sReady sClosed ∧
        sClosed.closing = true ∧
        (sClosed.br bad).phase = 0 ∧
        evalQuery Machines.BoardRecovery.boardRecoveryMachine p0 (enc (sClosed.br bad))
          Machines.BoardRecovery.servesRequestsQuery = some (boolV false))) ∧
    (∃ sOff,
      ServerLoadStep ttl s0 sOff ∧
      sOff.offlineFailed = true ∧
      (sOff.br bad).phase = 1 ∧
      ∀ sNext : MultiProjectState, ServerLoadStep ttl sOff sNext → sNext.serving = false) := by
  intro s0
  have hok0 : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (s0.br ok)) ⟨"openSucceed", []⟩ =
      some (enc { s0.br ok with phase := 2, leases := true, idxValid := true }) := by
    rw [step_openSucceed]; rfl
  have hstep1 := ServerLoadStep.loadOpenSucceed (ttl := ttl) (s := s0) ok dOk dOkRef rfl rfl hok0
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
  have hstep2 := ServerLoadStep.loadOpenSucceed (ttl := ttl) (s := s1) sib dSib dSibRef rfl rfl hsib0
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
  have hstep3 := ServerLoadStep.loadOpenFail (ttl := ttl) (s := s2) bad false dBad rfl rfl hbadFail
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
  have hstepP1a := ServerLoadStep.refreshProjectLease (ttl := ttl) (s := s3) ok dOk1 rfl rfl hokPh3
  let sP1a : MultiProjectState :=
    { s3 with
      leaseExp := updateFn s3.leaseExp ok (extendStartupLease s3.now ttl (s3.leaseExp ok))
      now := s3.now + dOk1 }
  have hstepP1b := ServerLoadStep.refreshProjectLease (ttl := ttl) (s := sP1a) sib dSib1 rfl rfl hsibPh3
  let sPass1 : MultiProjectState :=
    { sP1a with
      leaseExp := updateFn sP1a.leaseExp sib (extendStartupLease sP1a.now ttl (sP1a.leaseExp sib))
      now := sP1a.now + dSib1 }
  have htrPass1 : StepTrace (ServerLoadStep ttl) s0 sPass1 :=
    StepTrace.cons hstep1 (StepTrace.cons hstep2 (StepTrace.cons hstep3
      (StepTrace.cons hstepP1a (StepTrace.single hstepP1b))))
  have hokLapsed1 : liveAt sPass1.now (sPass1.leaseExp ok) = false := by
    have h1' : ok ≠ sib := hne1.symm
    have hexp : sPass1.leaseExp ok = extendStartupLease s3.now ttl (extendStartupLease (t0 + dOk) ttl (exp0 ok)) := by
      simp [sPass1, sP1a, s3, s2, s1, s0, initialMultiProjectState, updateFn, h1']
    have hnow : sPass1.now = s3.now + dOk1 + dSib1 := rfl
    have hle3 : t0 + dOk ≤ s3.now := by
      change t0 + dOk ≤ t0 + dOk + dOkRef + dSib + dSibRef + dBad; omega
    rw [hexp, hnow]
    unfold liveAt extendStartupLease
    split <;> split <;> simp <;> omega
  have hsibLapsed1 : liveAt sPass1.now (sPass1.leaseExp sib) = false := by
    have hexp : sPass1.leaseExp sib = extendStartupLease sP1a.now ttl (extendStartupLease (s1.now + dSib) ttl (exp0 sib)) := by
      simp [sPass1, sP1a, s3, s2, s1, s0, initialMultiProjectState, updateFn, hne1]
    have hnow : sPass1.now = sP1a.now + dSib1 := rfl
    have hle : s1.now + dSib ≤ sP1a.now := by
      change t0 + dOk + dOkRef + dSib ≤ t0 + dOk + dOkRef + dSib + dSibRef + dBad + dOk1; omega
    have hexpSib1 : exp0 sib ≤ s1.now := by
      change exp0 sib ≤ t0 + dOk + dOkRef; omega
    rw [hexp, hnow]
    unfold liveAt extendStartupLease
    split <;> split <;> simp <;> omega
  have hnoPub1 : ¬ ServerLoadStep ttl sPass1 { sPass1 with serving := true } := by
    intro hpub
    have hl := (serverLoadStep_publish_requires_every_ready_project_live p0 ttl hpub rfl rfl ok hokPh3).1
    rw [hokLapsed1] at hl; cases hl
  have honlyOkSib : ∀ id, (sPass1.br id).phase = 2 → id = ok ∨ id = sib := by
    intro id hid
    by_cases h1 : id = ok
    · exact Or.inl h1
    · by_cases h2 : id = sib
      · exact Or.inr h2
      · by_cases h3 : id = bad
        · subst h3; simp [sPass1, sP1a, s3, updateFn] at hid
        · simp [sPass1, sP1a, s3, s2, s1, s0, initialMultiProjectState, updateFn, h1, h2, h3] at hid
  have hstepP2a := ServerLoadStep.refreshProjectLease (ttl := ttl) (s := sPass1) ok dOk2 rfl rfl hokPh3
  let sP2a : MultiProjectState :=
    { sPass1 with
      leaseExp := updateFn sPass1.leaseExp ok (extendStartupLease sPass1.now ttl (sPass1.leaseExp ok))
      now := sPass1.now + dOk2 }
  have hstepP2b := ServerLoadStep.refreshProjectLease (ttl := ttl) (s := sP2a) sib dSib2 rfl rfl hsibPh3
  let sP2b : MultiProjectState :=
    { sP2a with
      leaseExp := updateFn sP2a.leaseExp sib (extendStartupLease sP2a.now ttl (sP2a.leaseExp sib))
      now := sP2a.now + dSib2 }
  have hokLive2 : liveAt sP2b.now (sP2b.leaseExp ok) = true := by
    have h1' : ok ≠ sib := hne1.symm
    have heq : sP2b.leaseExp ok = extendStartupLease sPass1.now ttl (sPass1.leaseExp ok) := by
      simp [sP2b, sP2a, updateFn, h1']
    rw [heq]
    exact liveAt_extendStartupLease sPass1.now ttl _ (sPass1.now + dOk2 + dSib2) (by omega)
  have hsibLive2 : liveAt sP2b.now (sP2b.leaseExp sib) = true := by
    have heq : sP2b.leaseExp sib = extendStartupLease sP2a.now ttl (sP2a.leaseExp sib) := by
      simp [sP2b, updateFn]
    rw [heq]
    exact liveAt_extendStartupLease sP2a.now ttl _ (sP2a.now + dSib2) (by omega)
  have hallLive2 : ∀ id, (sP2b.br id).phase = 2 → liveAt sP2b.now (sP2b.leaseExp id) = true := by
    intro id hid
    rcases honlyOkSib id hid with rfl | rfl
    · exact hokLive2
    · exact hsibLive2
  have hstepPub2 := ServerLoadStep.publishServerReady (ttl := ttl) (s := sP2b) rfl rfl hallLive2
  let sReady : MultiProjectState := { sP2b with serving := true }
  have htrReady : StepTrace (ServerLoadStep ttl) sPass1 sReady :=
    StepTrace.cons hstepP2a (StepTrace.cons hstepP2b (StepTrace.single hstepPub2))
  have hstepIso1 := ServerLoadStep.isolateLapsedProject (ttl := ttl) (s := sPass1) sib rfl rfl hsibPh3 hsibLapsed1
  let sIso1 : MultiProjectState :=
    { sPass1 with br := updateFn sPass1.br sib { sPass1.br sib with phase := 0, leases := false, idxValid := false } }
  have hokPhIso : (sIso1.br ok).phase = 2 := by
    have h1' : ok ≠ sib := hne1.symm
    simpa [sIso1, updateFn, h1'] using hokPh3
  have hstepIso2 := ServerLoadStep.refreshProjectLease (ttl := ttl) (s := sIso1) ok dOkFast rfl rfl hokPhIso
  let sIso2 : MultiProjectState :=
    { sIso1 with
      leaseExp := updateFn sIso1.leaseExp ok (extendStartupLease sIso1.now ttl (sIso1.leaseExp ok))
      now := sIso1.now + dOkFast }
  have hokLiveIso : liveAt sIso2.now (sIso2.leaseExp ok) = true := by
    have heq : sIso2.leaseExp ok = extendStartupLease sIso1.now ttl (sIso1.leaseExp ok) := by
      simp [sIso2, updateFn]
    rw [heq]
    exact liveAt_extendStartupLease sIso1.now ttl _ (sIso1.now + dOkFast) (by omega)
  have hallLiveIso : ∀ id, (sIso2.br id).phase = 2 → liveAt sIso2.now (sIso2.leaseExp id) = true := by
    intro id hid
    by_cases h1 : id = ok
    · subst h1; exact hokLiveIso
    · by_cases h2 : id = sib
      · subst h2; simp [sIso2, sIso1, updateFn] at hid
      · have hprev : (sPass1.br id).phase = 2 := by simpa [sIso2, sIso1, updateFn, h2] using hid
        rcases honlyOkSib id hprev with heq | heq
        · exact absurd heq h1
        · exact absurd heq h2
  have hstepIso3 := ServerLoadStep.publishServerReady (ttl := ttl) (s := sIso2) rfl rfl hallLiveIso
  let sIso : MultiProjectState := { sIso2 with serving := true }
  have htrIso : StepTrace (ServerLoadStep ttl) sPass1 sIso :=
    StepTrace.cons hstepIso1 (StepTrace.cons hstepIso2 (StepTrace.single hstepIso3))
  have hokReadyPh : (sReady.br ok).phase = 2 := hokPh3
  have hbadPhase : (sReady.br bad).phase = 0 := by simp [sReady, sP2b, sP2a, sPass1, sP1a, s3, updateFn]
  have hsibIsoPhase : (sIso.br sib).phase = 0 := by simp [sIso, sIso2, sIso1, updateFn]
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
  · refine ⟨sPass1, sReady, sIso, htrPass1, hokLapsed1, hsibLapsed1, hnoPub1,
      htrReady, rfl, hokReadyPh, hsibPh3, hbadPhase, hokLive2, hsibLive2, ?_, ?_,
      htrIso, rfl, hokPhIso, hsibIsoPhase, hokLiveIso, ?_, ?_, ?_⟩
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
          liveAt (sMid.now + dReopen + dReopenRef)
            (extendStartupLease (sMid.now + dReopen) ttl (sMid.leaseExp bad)) = true := fun _ =>
        liveAt_extendStartupLease (sMid.now + dReopen) ttl _ (sMid.now + dReopen + dReopenRef) (by omega)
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
        exact liveAt_extendStartupLease (sMid.now + dReopen) ttl _ (sMid.now + dReopen + dReopenRef) (by omega)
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
    have hstepOff := ServerLoadStep.loadOpenFail (ttl := ttl) (s := s0) bad true dBad rfl rfl hbadOff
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

def audited : List Lean.Name := [
  ``prepared_vs_unpartitioned_settlement_split,
  ``two_tier_settlement_preconditions,
  ``StartupLeaseOpen.liveAt_extendStartupLease,
  ``StartupLeaseOpen.publication_boundary_startup_leases_prevent_takeover,
  ``StartupLeaseOpen.project_open_strict_stage_order_and_ready_leases,
  ``StartupLeaseOpen.openStep_strict_rank_order,
  ``serverLoadStep_publish_requires_every_ready_project_live,
  ``multi_project_load_and_reopen_trajectory,
  ``pause_import_leases_protection,
  ``neg_ctrl_slow_index_or_load_lapses_without_boundary_refresh,
  ``neg_ctrl_dropping_service_group_guard_overwrites_lease
]

end KanderFormal.Proofs.StartupLeaseRecovery
