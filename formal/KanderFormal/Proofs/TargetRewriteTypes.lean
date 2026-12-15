import KanderFormal.Proofs.IntegrationClient
import KanderFormal.Proofs.IntegrationAction
import KanderFormal.Proofs.IntegrationClientGuards
import KanderFormal.Proofs.Containment
import KanderFormal.Proofs.ServerIntegrationFlow
import KanderFormal.Proofs.InFlightPush
import KanderFormal.Proofs.ProofKit

namespace KanderFormal.Proofs.TargetRewriteProgress

open KanderFormal
open KanderFormal.Proofs.IntegrationClient
open KanderFormal.Proofs.IntegrationAction
open KanderFormal.Proofs.IntegrationClientGuards
open KanderFormal.Proofs.Containment
open KanderFormal.Proofs.ServerIntegration
open KanderFormal.Proofs.ProofKit

abbrev IC := KanderFormal.Proofs.IntegrationClient.M
abbrev IA := KanderFormal.Proofs.IntegrationAction.M
abbrev IG := KanderFormal.Proofs.IntegrationClientGuards.M
abbrev SI := KanderFormal.Proofs.ServerIntegration.M

structure ExternalTCB (Commit : Type) where
  Anc : Commit → Commit → Prop
  anc_refl : ∀ c, Anc c c
  anc_trans : ∀ {a b c}, Anc a b → Anc b c → Anc a c
  mergeCommit : Commit → Commit → Option Commit
  merge_anc_target : ∀ t r m, mergeCommit t r = some m → Anc t m
  merge_anc_source : ∀ t r m, mergeCommit t r = some m → Anc r m
  merge_strict_target : ∀ t r m, mergeCommit t r = some m → ¬Anc m t
  replayVerified : Commit → Commit → Prop

structure Bounds where
  maxAttempts : Nat
  maxPasses : Nat
  maxObs : Nat
  maxCalls : Nat
  maxGen : Nat
  maxRev : Nat
  maxAuth : Nat
  hPasses : maxPasses ≥ 1
  hObs : maxObs ≥ 1
  hCalls : maxCalls ≥ 1
  hAuth : maxAuth ≥ 1

def icParams (b : Bounds) : Params :=
  fun k => if k == "maxAttempts" then b.maxAttempts else b.maxPasses

def iaParams (b : Bounds) : Params :=
  fun k => if k == "maxObs" then b.maxObs else b.maxCalls

def siParams (b : Bounds) : Params :=
  fun k => if k == "maxGen" then b.maxGen else if k == "maxRev" then b.maxRev else b.maxAuth

@[simp] theorem icParams_attempts (b : Bounds) : icParams b "maxAttempts" = b.maxAttempts := rfl
@[simp] theorem icParams_passes (b : Bounds) : icParams b "maxPasses" = b.maxPasses := rfl
@[simp] theorem iaParams_obs (b : Bounds) : iaParams b "maxObs" = b.maxObs := rfl
@[simp] theorem iaParams_calls (b : Bounds) : iaParams b "maxCalls" = b.maxCalls := rfl
@[simp] theorem siParams_gen (b : Bounds) : siParams b "maxGen" = b.maxGen := rfl
@[simp] theorem siParams_rev (b : Bounds) : siParams b "maxRev" = b.maxRev := rfl
@[simp] theorem siParams_auth (b : Bounds) : siParams b "maxAuth" = b.maxAuth := rfl

inductive ContainmentMode (Commit : Type) where
  | contained (expectedTarget : Commit)
  | fastForward (expectedTarget : Commit)
  | autoMerge (expectedTarget mergeCommit : Commit)
  | replayed (expectedTarget : Commit)
  deriving DecidableEq, Repr

def ContainmentMode.expectedTarget : ContainmentMode Commit → Commit
  | .contained t | .fastForward t | .autoMerge t _ | .replayed t => t

def ContainmentMode.isContained : ContainmentMode Commit → Bool
  | .contained _ | .replayed _ => true
  | .fastForward _ | .autoMerge _ _ => false

def ContainmentMode.isAutoMerge : ContainmentMode Commit → Bool
  | .autoMerge _ _ => true
  | _ => false

def ContainmentMode.pushCommit (reviewed : Commit) : ContainmentMode Commit → Commit
  | .contained _ | .fastForward _ | .replayed _ => reviewed
  | .autoMerge _ m => m

def ValidPreparedMode (tcb : ExternalTCB Commit) (reviewed : Commit) :
    ContainmentMode Commit → Prop
  | .contained t => tcb.Anc reviewed t
  | .fastForward t => tcb.Anc t reviewed ∧ ¬tcb.Anc reviewed t
  | .autoMerge t m => tcb.Anc t m ∧ tcb.Anc reviewed m ∧ ¬tcb.Anc m t
  | .replayed t => tcb.replayVerified reviewed t

theorem validPreparedMode_not_contained {tcb : ExternalTCB Commit} {reviewed : Commit}
    {mode : ContainmentMode Commit} (hVal : ValidPreparedMode tcb reviewed mode)
    (hNotCt : mode.isContained = false) :
    ¬tcb.Anc (mode.pushCommit reviewed) mode.expectedTarget := by
  cases mode with
  | contained _ | replayed _ => cases hNotCt
  | fastForward _ => exact hVal.2
  | autoMerge _ _ => exact hVal.2.2

def ValidConfirmedContainment (tcb : ExternalTCB Commit) (reviewed observed : Commit) :
    ContainmentMode Commit → Prop
  | .contained t => tcb.Anc reviewed t ∧ tcb.Anc t observed
  | .fastForward _ => tcb.Anc reviewed observed
  | .autoMerge t m => tcb.Anc t m ∧ tcb.Anc reviewed m ∧ tcb.Anc m observed
  | .replayed t => tcb.replayVerified reviewed t ∧ tcb.Anc t observed

theorem validConfirmedContainment_mono {tcb : ExternalTCB Commit} {reviewed obs1 obs2 : Commit}
    {mode : ContainmentMode Commit} (hVal : ValidConfirmedContainment tcb reviewed obs1 mode)
    (hAnc : tcb.Anc obs1 obs2) : ValidConfirmedContainment tcb reviewed obs2 mode := by
  cases mode with
  | contained _ => exact ⟨hVal.1, tcb.anc_trans hVal.2 hAnc⟩
  | fastForward _ => exact tcb.anc_trans hVal hAnc
  | autoMerge _ _ => exact ⟨hVal.1, hVal.2.1, tcb.anc_trans hVal.2.2 hAnc⟩
  | replayed _ => exact ⟨hVal.1, tcb.anc_trans hVal.2 hAnc⟩

def initAttemptTrace : ContainmentMode Commit → List InFlightPush.Event
  | .replayed _ => []
  | .contained _ => [.applyOld, .observe]
  | .fastForward _ | .autoMerge _ _ => [.observe]

def confirmAttemptTrace (mode : ContainmentMode Commit) (tr : List InFlightPush.Event) :
    List InFlightPush.Event :=
  match mode with
  | .replayed _ => []
  | _ => tr ++ [.confirm]

def AttemptTraceActive (mode : ContainmentMode Commit)
    (casExec extLanded directObs predSettled : Bool) (tr : List InFlightPush.Event) : Prop :=
  match mode with
  | .replayed _ =>
      casExec = false ∧ extLanded = false ∧ directObs = false ∧ predSettled = true ∧ tr = []
  | .contained _ =>
      casExec = false ∧ extLanded = false ∧ directObs = false ∧ predSettled = true ∧
      tr = [.applyOld, .observe]
  | .fastForward _ | .autoMerge _ _ =>
      (casExec = false ∧ extLanded = false ∧ directObs = false ∧ predSettled = false ∧
        tr = [.observe]) ∨
      (casExec = false ∧ extLanded = true ∧ directObs = false ∧ predSettled = true ∧
        tr = [.observe, .applyOld]) ∨
      (casExec = false ∧ extLanded = true ∧ directObs = true ∧ predSettled = true ∧
        tr = [.observe, .applyOld, .reobserveDirect]) ∨
      (casExec = true ∧ extLanded = true ∧ directObs = false ∧ predSettled = true ∧
        tr = [.observe, .applyOld, .applyNew]) ∨
      (casExec = true ∧ extLanded = false ∧ directObs = false ∧ predSettled = false ∧
        tr = [.observe, .applyNew]) ∨
      (casExec = true ∧ extLanded = false ∧ directObs = false ∧ predSettled = true ∧
        tr = [.observe, .applyNew, .applyOld])

def AttemptTraceStagedConfirm (mode : ContainmentMode Commit)
    (casExec extLanded directObs predSettled : Bool) (tr : List InFlightPush.Event) : Prop :=
  match mode with
  | .replayed _ =>
      casExec = false ∧ extLanded = false ∧ directObs = false ∧ predSettled = true ∧ tr = []
  | .contained _ =>
      casExec = false ∧ extLanded = false ∧ directObs = false ∧ predSettled = true ∧
      tr = [.applyOld, .observe]
  | .fastForward _ | .autoMerge _ _ =>
      (casExec = false ∧ extLanded = true ∧ directObs = true ∧ predSettled = true ∧
        tr = [.observe, .applyOld, .reobserveDirect]) ∨
      (casExec = true ∧ extLanded = true ∧ directObs = false ∧ predSettled = true ∧
        tr = [.observe, .applyOld, .applyNew]) ∨
      (casExec = true ∧ extLanded = false ∧ directObs = false ∧ predSettled = false ∧
        tr = [.observe, .applyNew]) ∨
      (casExec = true ∧ extLanded = false ∧ directObs = false ∧ predSettled = true ∧
        tr = [.observe, .applyNew, .applyOld])

def AttemptTraceConfirmed (mode : ContainmentMode Commit) (srvCt : Bool)
    (casExec extLanded directObs predSettled : Bool) (tr : List InFlightPush.Event) : Prop :=
  match mode with
  | .replayed _ =>
      srvCt = true ∧ casExec = false ∧ extLanded = false ∧ directObs = false ∧
      predSettled = true ∧ tr = []
  | .contained _ =>
      casExec = false ∧ extLanded = false ∧ directObs = false ∧ predSettled = true ∧
      tr = [.applyOld, .observe, .confirm]
  | .fastForward _ | .autoMerge _ _ =>
      (casExec = false ∧ extLanded = true ∧ directObs = true ∧ predSettled = true ∧
        tr = [.observe, .applyOld, .reobserveDirect, .confirm]) ∨
      (casExec = true ∧ extLanded = true ∧ directObs = false ∧ predSettled = true ∧
        tr = [.observe, .applyOld, .applyNew, .confirm]) ∨
      (casExec = true ∧ extLanded = false ∧ directObs = false ∧ predSettled = false ∧
        tr = [.observe, .applyNew, .confirm]) ∨
      (casExec = true ∧ extLanded = false ∧ directObs = false ∧ predSettled = true ∧
        (tr = [.observe, .applyNew, .applyOld, .confirm] ∨
         tr = [.observe, .applyNew, .confirm, .applyOld]))

theorem initTrace_active (mode : ContainmentMode Commit) :
    AttemptTraceActive mode false false false mode.isContained (initAttemptTrace mode) := by
  cases mode <;> simp [AttemptTraceActive, initAttemptTrace, ContainmentMode.isContained]

theorem staged_of_active_and_prov (mode : ContainmentMode Commit)
    {cas ext dir pred : Bool} {tr : List InFlightPush.Event}
    (hAct : AttemptTraceActive mode cas ext dir pred tr)
    (hProv : mode.isContained = true ∨ dir = true ∨ cas = true) :
    AttemptTraceStagedConfirm mode cas ext dir pred tr := by
  cases mode with
  | replayed _ | contained _ => exact hAct
  | fastForward _ | autoMerge _ _ =>
    rcases hAct with ⟨hc, _, hd, _, _⟩ | ⟨hc, _, hd, _, _⟩ | h3 | h4 | h5 | h6
    · simp [ContainmentMode.isContained, hc, hd] at hProv
    · simp [ContainmentMode.isContained, hc, hd] at hProv
    · exact .inl h3
    · exact .inr (.inl h4)
    · exact .inr (.inr (.inl h5))
    · exact .inr (.inr (.inr h6))

theorem active_of_staged (mode : ContainmentMode Commit)
    {cas ext dir pred : Bool} {tr : List InFlightPush.Event}
    (hStg : AttemptTraceStagedConfirm mode cas ext dir pred tr) :
    AttemptTraceActive mode cas ext dir pred tr := by
  cases mode with
  | replayed _ | contained _ => exact hStg
  | fastForward _ | autoMerge _ _ => exact .inr (.inr hStg)

theorem confirmed_of_staged (mode : ContainmentMode Commit) (srvCt : Bool)
    {cas ext dir pred : Bool} {tr : List InFlightPush.Event}
    (hCt : mode.isContained = srvCt)
    (hStg : AttemptTraceStagedConfirm mode cas ext dir pred tr) :
    AttemptTraceConfirmed mode srvCt cas ext dir pred (confirmAttemptTrace mode tr) := by
  cases mode with
  | replayed _ => exact ⟨hCt.symm, hStg.1, hStg.2.1, hStg.2.2.1, hStg.2.2.2.1, rfl⟩
  | contained _ => exact ⟨hStg.1, hStg.2.1, hStg.2.2.1, hStg.2.2.2.1, by simp [confirmAttemptTrace, hStg.2.2.2.2]⟩
  | fastForward _ | autoMerge _ _ =>
    rcases hStg with ⟨hc, he, hd, hp, htr⟩ | ⟨hc, he, hd, hp, htr⟩ | ⟨hc, he, hd, hp, htr⟩ | ⟨hc, he, hd, hp, htr⟩
    · exact .inl ⟨hc, he, hd, hp, by simp [confirmAttemptTrace, htr]⟩
    · exact .inr (.inl ⟨hc, he, hd, hp, by simp [confirmAttemptTrace, htr]⟩)
    · exact .inr (.inr (.inl ⟨hc, he, hd, hp, by simp [confirmAttemptTrace, htr]⟩))
    · exact .inr (.inr (.inr ⟨hc, he, hd, hp, .inl (by simp [confirmAttemptTrace, htr])⟩))

theorem staged_not_unready (mode : ContainmentMode Commit)
    {ext pred : Bool} {tr : List InFlightPush.Event}
    (hNotCt : mode.isContained = false)
    (hStg : AttemptTraceStagedConfirm mode false ext false pred tr) : False := by
  cases mode with
  | replayed _ | contained _ => cases hNotCt
  | fastForward _ | autoMerge _ _ => simp [AttemptTraceStagedConfirm] at hStg

theorem active_fresh_trace (mode : ContainmentMode Commit)
    {dir pred : Bool} {tr : List InFlightPush.Event}
    (hNotCt : mode.isContained = false)
    (hAct : AttemptTraceActive mode false false dir pred tr) :
    dir = false ∧ pred = false ∧ tr = [.observe] := by
  cases mode with
  | replayed _ | contained _ => cases hNotCt
  | fastForward _ | autoMerge _ _ => simpa [AttemptTraceActive] using hAct

theorem active_ext_unobserved_trace (mode : ContainmentMode Commit)
    {pred : Bool} {tr : List InFlightPush.Event}
    (hNotCt : mode.isContained = false)
    (hAct : AttemptTraceActive mode false true false pred tr) :
    pred = true ∧ tr = [.observe, .applyOld] := by
  cases mode with
  | replayed _ | contained _ => cases hNotCt
  | fastForward _ | autoMerge _ _ => simpa [AttemptTraceActive] using hAct

theorem active_settle_pred (mode : ContainmentMode Commit)
    {ext dir : Bool} {tr : List InFlightPush.Event}
    (hAct : AttemptTraceActive mode true ext dir false tr) :
    AttemptTraceActive mode true ext dir true (tr ++ [.applyOld]) := by
  cases mode with
  | replayed _ | contained _ => cases hAct.1
  | fastForward _ | autoMerge _ _ =>
    obtain ⟨he, hd, htr⟩ : ext = false ∧ dir = false ∧ tr = [.observe, .applyNew] := by
      simpa [AttemptTraceActive] using hAct
    exact .inr (.inr (.inr (.inr (.inr ⟨rfl, he, hd, rfl, by simp [htr]⟩))))

theorem staged_settle_pred (mode : ContainmentMode Commit)
    {ext dir : Bool} {tr : List InFlightPush.Event}
    (hStg : AttemptTraceStagedConfirm mode true ext dir false tr) :
    AttemptTraceStagedConfirm mode true ext dir true (tr ++ [.applyOld]) := by
  cases mode with
  | replayed _ | contained _ => cases hStg.1
  | fastForward _ | autoMerge _ _ =>
    obtain ⟨he, hd, htr⟩ : ext = false ∧ dir = false ∧ tr = [.observe, .applyNew] := by
      simpa [AttemptTraceStagedConfirm] using hStg
    exact .inr (.inr (.inr ⟨rfl, he, hd, rfl, by simp [htr]⟩))

theorem confirmed_settle_pred (mode : ContainmentMode Commit) (srvCt : Bool)
    {ext dir : Bool} {tr : List InFlightPush.Event}
    (hConf : AttemptTraceConfirmed mode srvCt true ext dir false tr) :
    AttemptTraceConfirmed mode srvCt true ext dir true (tr ++ [.applyOld]) := by
  cases mode with
  | replayed _ => cases hConf.2.1
  | contained _ => cases hConf.1
  | fastForward _ | autoMerge _ _ =>
    obtain ⟨he, hd, htr⟩ : ext = false ∧ dir = false ∧ tr = [.observe, .applyNew, .confirm] := by
      simpa [AttemptTraceConfirmed] using hConf
    exact .inr (.inr (.inr ⟨rfl, he, hd, rfl, .inr (by simp [htr])⟩))

def containmentRoute (direct forward replayed : Nat) : Option Val :=
  eval ⟨Machines.Containment.containmentMachine, fun _ => 0,
    [("deliver", boolV true), ("via", boolV false), ("direct", enumV direct),
      ("forward", enumV forward), ("replayed", enumV replayed)], [], []⟩
    Machines.Containment.selectRoute

structure World (Commit : Type) where
  reviewed : Commit
  targetHead : Commit
  foreignCommits : List Commit
  rewritesLeft : Nat
  client : Ic
  pushingSlot : Ia
  confirmSlot : Ia
  releaseSlot : Ia
  srv : It
  attemptMode : Option (ContainmentMode Commit)
  srvMode : Option (ContainmentMode Commit)
  attemptKey : Nat
  srvClaimReceipt : Option (Nat × Nat × Nat)
  srvReleaseReceipt : Option (Nat × Nat × Nat × Nat)
  attemptGen : Nat
  attemptRev : Nat
  stagedPrepRef : Option (Commit × Commit)
  pinnedRef : Option (Commit × Commit)
  carriedRef : Option (Commit × Commit)
  knownClaim : Bool
  credOk : Bool
  scopeOk : Bool
  pendingRetireReason : Nat
  confirmedTarget : Option Commit
  confirmedMode : Option (ContainmentMode Commit)
  prePushApproved : Bool
  clientCasExecuted : Bool
  externalPushLanded : Bool
  directConfirmObserved : Bool
  predecessorSettled : Bool
  attemptTrace : List InFlightPush.Event

def initialWorld (reviewed initialTarget : Commit) (rewriteBudget : Nat) : World Commit where
  reviewed := reviewed
  targetHead := initialTarget
  foreignCommits := [initialTarget]
  rewritesLeft := rewriteBudget
  client := ⟨0, 0, false, 0, 0, false, false, 0, false, false⟩
  pushingSlot := ⟨0, 0, 0, 0⟩
  confirmSlot := ⟨0, 0, 0, 0⟩
  releaseSlot := ⟨0, 0, 0, 0⟩
  srv := ⟨0, 0, 0, false, 0, 0, false, 0, false⟩
  attemptMode := none
  srvMode := none
  attemptKey := 0
  srvClaimReceipt := none
  srvReleaseReceipt := none
  attemptGen := 0
  attemptRev := 0
  stagedPrepRef := none
  pinnedRef := none
  carriedRef := none
  knownClaim := false
  credOk := false
  scopeOk := true
  pendingRetireReason := 0
  confirmedTarget := none
  confirmedMode := none
  prePushApproved := false
  clientCasExecuted := false
  externalPushLanded := false
  directConfirmObserved := false
  predecessorSettled := true
  attemptTrace := []

def emptyIg : Ig := ⟨0, 0, 0, 0, 0, 0, 0⟩
def igP : Params := fun _ => 0

private theorem ig_enc_inj {x y : Ig}
    (h : IntegrationClientGuards.enc x = IntegrationClientGuards.enc y) : x = y := by
  prove_enc_inj IntegrationClientGuards.enc

private theorem ig_retire_inj {a b : Nat}
    (h : some (IntegrationClientGuards.enc { emptyIg with retire := a }) =
      some (IntegrationClientGuards.enc { emptyIg with retire := b })) : a = b :=
  congrArg Ig.retire (ig_enc_inj (Option.some.inj h))

def ProductionRetireGuard (tcb : ExternalTCB Commit) (w : World Commit)
    (mode : ContainmentMode Commit) (reason : Nat) : Prop :=
  ∃ (moved contained kept : Bool) (r1 r2 r3 r4 : Nat),
    (moved = true ↔ w.targetHead ≠ mode.expectedTarget) ∧
    (contained = true ↔ tcb.Anc (mode.pushCommit w.reviewed) w.targetHead) ∧
    (kept = true ↔ (w.pinnedRef.isSome = true ∨ tcb.Anc (mode.pushCommit w.reviewed) w.targetHead)) ∧
    step IG igP (IntegrationClientGuards.enc emptyIg)
      ⟨"preGitRetire", [boolV w.knownClaim, boolV w.credOk, boolV w.scopeOk,
        boolV (decide (w.srv.ph = 1)), boolV moved]⟩ =
      some (IntegrationClientGuards.enc { emptyIg with retire := r1 }) ∧
    (if r1 = 0 ∧ w.srv.ph = 2 ∧ moved = true then
      step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"pushingMovedRetire", [boolV true, boolV true, boolV contained]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with retire := r2 })
     else r2 = r1) ∧
    (if r2 = 0 ∧ mode.isAutoMerge = true then
      step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"autoMergeRetire", [boolV true, boolV kept]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with retire := r3 })
     else r3 = r2) ∧
    (if r3 = 0 then
      step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"pendingReleaseRetire", [boolV w.client.rel]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with retire := r4 })
     else r4 = r3) ∧
    reason = r4

private theorem bool_of_prop (P : Prop) : ∃ b : Bool, (b = true ↔ P) := by
  by_cases h : P
  · exact ⟨true, by simp [h]⟩
  · exact ⟨false, by simp [h]⟩

private theorem bool_iff_eq {a b : Bool} {P : Prop} (ha : a = true ↔ P) (hb : b = true ↔ P) :
    a = b := by
  cases a <;> cases b <;> simp_all

theorem productionRetireGuard_exists (tcb : ExternalTCB Commit) (w : World Commit)
    (mode : ContainmentMode Commit) :
    ∃ r, r < 6 ∧ ProductionRetireGuard tcb w mode r := by
  obtain ⟨moved, hMoved⟩ := bool_of_prop (w.targetHead ≠ mode.expectedTarget)
  obtain ⟨contained, hCont⟩ := bool_of_prop (tcb.Anc (mode.pushCommit w.reviewed) w.targetHead)
  obtain ⟨kept, hKept⟩ := bool_of_prop (w.pinnedRef.isSome = true ∨ tcb.Anc (mode.pushCommit w.reviewed) w.targetHead)
  let r1 : Nat :=
    if w.knownClaim && !w.credOk then 3
    else if !w.scopeOk then 4
    else if decide (w.srv.ph = 1) && moved then 1
    else 0
  let r2 : Nat := if r1 = 0 ∧ w.srv.ph = 2 ∧ moved = true then (if !contained then 1 else 0) else r1
  let r3 : Nat := if r2 = 0 ∧ mode.isAutoMerge = true then (if !kept then 5 else 0) else r2
  let r4 : Nat := if r3 = 0 then (if w.client.rel then 2 else 0) else r3
  have hr4 : r4 < 6 := by
    dsimp only [r4, r3, r2, r1]
    repeat (first | split | omega)
  refine ⟨r4, hr4, moved, contained, kept, r1, r2, r3, r4, hMoved, hCont, hKept,
    preGitRetire_spec igP emptyIg w.knownClaim w.credOk w.scopeOk (decide (w.srv.ph = 1)) moved, ?_, ?_, ?_, rfl⟩
  · split
    · simpa [r2, ‹_›] using pushingMovedRetire_spec igP emptyIg true true contained
    · simp [r2, ‹_›]
  · split
    · simpa [r3, ‹_›] using autoMergeRetire_spec igP emptyIg true kept
    · simp [r3, ‹_›]
  · split
    · simpa [r4, ‹_›] using pendingReleaseRetire_spec igP emptyIg w.client.rel
    · simp [r4, ‹_›]

theorem productionRetireGuard_unique {tcb : ExternalTCB Commit} {w : World Commit}
    {mode : ContainmentMode Commit} {r r' : Nat}
    (h1 : ProductionRetireGuard tcb w mode r) (h2 : ProductionRetireGuard tcb w mode r') :
    r = r' := by
  obtain ⟨m1, c1, k1, a1, a2, a3, a4, hm1, hc1, hk1, hs1, hs2, hs3, hs4, hr1⟩ := h1
  obtain ⟨m2, c2, k2, b1, b2, b3, b4, hm2, hc2, hk2, ht1, ht2, ht3, ht4, hr2⟩ := h2
  cases bool_iff_eq hm1 hm2; cases bool_iff_eq hc1 hc2; cases bool_iff_eq hk1 hk2
  cases ig_retire_inj (hs1.symm.trans ht1)
  have h2eq : a2 = b2 := by split at hs2 <;> split at ht2 <;> first | exact ig_retire_inj (hs2.symm.trans ht2) | contradiction | omega
  subst h2eq
  have h3eq : a3 = b3 := by split at hs3 <;> split at ht3 <;> first | exact ig_retire_inj (hs3.symm.trans ht3) | contradiction | omega
  subst h3eq
  have h4eq : a4 = b4 := by split at hs4 <;> split at ht4 <;> first | exact ig_retire_inj (hs4.symm.trans ht4) | contradiction | omega
  omega

theorem productionRetireGuard_lt6 {tcb : ExternalTCB Commit} {w : World Commit}
    {mode : ContainmentMode Commit} {r : Nat}
    (h : ProductionRetireGuard tcb w mode r) : r < 6 := by
  obtain ⟨r', hlt, h'⟩ := productionRetireGuard_exists tcb w mode
  rwa [productionRetireGuard_unique h h']

private theorem productionRetireGuard_early {tcb : ExternalTCB Commit} {w : World Commit}
    {mode : ContainmentMode Commit} {r : Nat} (hne : r ≠ 0)
    (hs1 : ∀ moved : Bool,
      step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"preGitRetire", [boolV w.knownClaim, boolV w.credOk, boolV w.scopeOk,
          boolV (decide (w.srv.ph = 1)), boolV moved]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with retire := r })) :
    ProductionRetireGuard tcb w mode r := by
  obtain ⟨moved, hMoved⟩ := bool_of_prop (w.targetHead ≠ mode.expectedTarget)
  obtain ⟨contained, hCont⟩ := bool_of_prop (tcb.Anc (mode.pushCommit w.reviewed) w.targetHead)
  obtain ⟨kept, hKept⟩ := bool_of_prop (w.pinnedRef.isSome = true ∨ tcb.Anc (mode.pushCommit w.reviewed) w.targetHead)
  exact ⟨moved, contained, kept, r, r, r, r, hMoved, hCont, hKept, hs1 moved,
    by simp [hne], by simp [hne], by simp [hne], rfl⟩

theorem productionRetireGuard_identity_changed (tcb : ExternalTCB Commit) (w : World Commit)
    (mode : ContainmentMode Commit) (hKnown : w.knownClaim = true) (hCred : w.credOk = false) :
    ProductionRetireGuard tcb w mode 3 :=
  productionRetireGuard_early (by decide) fun moved => by
    rw [hKnown, hCred]
    exact preGitRetire_lazy_identity igP emptyIg w.scopeOk (decide (w.srv.ph = 1)) moved

theorem productionRetireGuard_scope_invalid (tcb : ExternalTCB Commit) (w : World Commit)
    (mode : ContainmentMode Commit) (hNotId : ¬(w.knownClaim = true ∧ w.credOk = false))
    (hScope : w.scopeOk = false) :
    ProductionRetireGuard tcb w mode 4 :=
  productionRetireGuard_early (by decide) fun moved => by
    rw [hScope]
    exact preGitRetire_lazy_scope igP emptyIg w.knownClaim w.credOk (decide (w.srv.ph = 1)) moved hNotId

theorem productionRetireGuard_zero_implies {tcb : ExternalTCB Commit} {w : World Commit}
    {mode : ContainmentMode Commit} (h0 : ProductionRetireGuard tcb w mode 0) :
    ¬(w.knownClaim = true ∧ w.credOk = false) ∧
    w.scopeOk = true ∧
    w.client.rel = false ∧
    (w.srv.ph = 1 → w.targetHead = mode.expectedTarget) ∧
    (w.srv.ph = 2 → w.targetHead ≠ mode.expectedTarget →
      tcb.Anc (mode.pushCommit w.reviewed) w.targetHead) ∧
    (mode.isAutoMerge = true →
      w.pinnedRef.isSome = true ∨ tcb.Anc (mode.pushCommit w.reviewed) w.targetHead) := by
  obtain ⟨moved, contained, kept, r1, r2, r3, r4, hMoved, hCont, hKept, hs1, hs2, hs3, hs4, hr4⟩ := h0
  subst hr4
  rw [preGitRetire_spec] at hs1
  have hr1Eq := ig_retire_inj hs1
  have hr3Zero : r3 = 0 := by by_cases h3 : r3 = 0; exact h3; simp [h3] at hs4; omega
  have hr2Zero : r2 = 0 := by by_cases h2 : r2 = 0; exact h2; simp [h2] at hs3; omega
  have hr1Zero : r1 = 0 := by by_cases h1 : r1 = 0; exact h1; simp [h1] at hs2; omega
  have hIdNot : ¬(w.knownClaim = true ∧ w.credOk = false) := by
    intro ⟨hk, hc⟩; simp [hk, hc] at hr1Eq; omega
  have hIdF : (w.knownClaim && !w.credOk) = false := by
    cases hkn : w.knownClaim <;> cases hcr : w.credOk <;> simp_all
  have hScope : w.scopeOk = true := by
    cases hsc : w.scopeOk
    · simp [hIdF, hsc] at hr1Eq; omega
    · rfl
  have hRelF : w.client.rel = false := by
    simp only [hr3Zero, ↓reduceIte, pendingReleaseRetire_spec] at hs4
    have hEq := ig_retire_inj hs4
    cases hr : w.client.rel <;> simp_all
  have hPh1Eq : w.srv.ph = 1 → w.targetHead = mode.expectedTarget := by
    intro hph1
    apply Classical.byContradiction
    intro hne
    have hmv : moved = true := hMoved.mpr hne
    simp [hIdF, hScope, hph1, hmv] at hr1Eq; omega
  have hPh2Cont : w.srv.ph = 2 → w.targetHead ≠ mode.expectedTarget →
      tcb.Anc (mode.pushCommit w.reviewed) w.targetHead := by
    intro hph2 hne
    have hmv : moved = true := hMoved.mpr hne
    simp only [hr1Zero, hph2, hmv, and_self, ↓reduceIte, pushingMovedRetire_spec] at hs2
    have hEq := ig_retire_inj hs2
    cases hct : contained
    · simp [hct] at hEq; omega
    · exact hCont.mp hct
  have hAmKept : mode.isAutoMerge = true →
      w.pinnedRef.isSome = true ∨ tcb.Anc (mode.pushCommit w.reviewed) w.targetHead := by
    intro ham
    simp only [hr2Zero, ham, and_self, ↓reduceIte, autoMergeRetire_spec] at hs3
    have hEq := ig_retire_inj hs3
    cases hkp : kept
    · simp [hkp] at hEq; omega
    · exact hKept.mp hkp
  exact ⟨hIdNot, hScope, hRelF, hPh1Eq, hPh2Cont, hAmKept⟩

theorem productionRetireGuard_zero_of {tcb : ExternalTCB Commit} {w : World Commit}
    {mode : ContainmentMode Commit}
    (hId : ¬(w.knownClaim = true ∧ w.credOk = false))
    (hScope : w.scopeOk = true)
    (hRel : w.client.rel = false)
    (hPh1 : w.srv.ph = 1 → w.targetHead = mode.expectedTarget)
    (hPh2 : w.srv.ph = 2 → w.targetHead ≠ mode.expectedTarget →
      tcb.Anc (mode.pushCommit w.reviewed) w.targetHead)
    (hAm : mode.isAutoMerge = true →
      w.pinnedRef.isSome = true ∨ tcb.Anc (mode.pushCommit w.reviewed) w.targetHead) :
    ProductionRetireGuard tcb w mode 0 := by
  obtain ⟨r, _, hr⟩ := productionRetireGuard_exists tcb w mode
  have hCopy := hr
  obtain ⟨moved, contained, kept, r1, r2, r3, r4, hMoved, hCont, hKept, hs1, hs2, hs3, hs4, hr4⟩ := hCopy
  have hIdF : (w.knownClaim && !w.credOk) = false := by
    cases hkn : w.knownClaim <;> cases hcr : w.credOk <;> simp_all
  rw [preGitRetire_spec] at hs1
  have hr1Eq := ig_retire_inj hs1
  have hr1Z : r1 = 0 := by
    simp [hIdF, hScope] at hr1Eq
    by_cases h1 : w.srv.ph = 1
    · have hmF : moved = false := by cases hmv : moved; rfl; exact absurd (hPh1 h1) (hMoved.mp hmv)
      simpa [h1, hmF] using hr1Eq.symm
    · simpa [h1] using hr1Eq.symm
  have hr2Z : r2 = 0 := by
    by_cases hc : r1 = 0 ∧ w.srv.ph = 2 ∧ moved = true
    · simp only [hc, pushingMovedRetire_spec] at hs2
      have hct : contained = true := hCont.mpr (hPh2 hc.2.1 (hMoved.mp hc.2.2))
      simpa [hct] using (ig_retire_inj hs2).symm
    · simp only [hc, ↓reduceIte] at hs2; omega
  have hr3Z : r3 = 0 := by
    by_cases hc : r2 = 0 ∧ mode.isAutoMerge = true
    · simp only [hc, autoMergeRetire_spec] at hs3
      have hkp : kept = true := hKept.mpr (hAm hc.2)
      simpa [hkp] using (ig_retire_inj hs3).symm
    · simp only [hc, ↓reduceIte] at hs3; omega
  have hr4Z : r4 = 0 := by
    simp only [hr3Z, ↓reduceIte, pendingReleaseRetire_spec, hRel] at hs4
    simpa using (ig_retire_inj hs4).symm
  rwa [hr4, hr4Z] at hr

end KanderFormal.Proofs.TargetRewriteProgress
