import KanderFormal.Machines.ClientGCRemoval
import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit

namespace KanderFormal.Proofs.ClientGCRemoval

open KanderFormal KanderFormal.Machines.ClientGCRemoval KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

private abbrev M := clientGCRemovalMachine

theorem wellTyped : M.wellTyped = true := by decide

structure CGR where
  dir : Nat
  reg : Nat
  branch : Nat
  intentPresent : Bool
  recordPresent : Bool
  deriving DecidableEq

def enc (x : CGR) : State :=
  [ ("dir", enumV x.dir),
    ("reg", enumV x.reg),
    ("branch", enumV x.branch),
    ("intentPresent", boolV x.intentPresent),
    ("recordPresent", boolV x.recordPresent) ]

def Good (x : CGR) : Prop :=
  x.dir < 2 ∧ x.reg < 4 ∧ x.branch < 3 ∧
  (x.dir = 0 → x.reg = 0 ∧ x.branch ≠ 2 ∧ x.intentPresent = true) ∧
  (x.dir = 1 → x.reg ≠ 0) ∧
  (x.branch = 2 → x.dir = 1 ∧ x.reg = 3) ∧
  (x.intentPresent = false → x.dir = 1 ∧ x.reg = 3 ∧ (x.branch = 1 ∨ x.branch = 2)) ∧
  (x.dir = 1 → x.recordPresent = false → x.intentPresent = false)

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∃ x : CGR, s = enc x ∧ Good x

theorem step_writeRecord (p : Params) (x : CGR) (hd : x.dir < 2) (lockHeld dryRun : Bool) :
    step M p (enc x) ⟨"writeRecord", [boolV lockHeld, boolV dryRun]⟩ =
      if x.recordPresent = false ∧ x.dir = 0 ∧ x.intentPresent = true ∧
         lockHeld = true ∧ dryRun = false then
        some (enc { x with recordPresent := true })
      else none := by
  let _ := hd
  kander_step_simp [enc]

theorem step_removeWorktreeDir (p : Params) (x : CGR) (hd : x.dir < 2)
    (unregNow lockHeld dryRun : Bool) :
    step M p (enc x) ⟨"removeWorktreeDir", [boolV unregNow, boolV lockHeld, boolV dryRun]⟩ =
      if x.recordPresent = true ∧ x.dir = 0 ∧ lockHeld = true ∧ dryRun = false then
        some (enc { x with dir := 1, reg := if unregNow then 3 else 1 })
      else none := by
  let _ := hd
  kander_step_simp [enc]
  ite_close

theorem step_dropStaleRecord (p : Params) (x : CGR) (hd : x.dir < 2) (lockHeld dryRun : Bool) :
    step M p (enc x) ⟨"dropStaleRecord", [boolV lockHeld, boolV dryRun]⟩ =
      if x.recordPresent = true ∧ x.dir = 0 ∧ lockHeld = true ∧ dryRun = false then
        some (enc { x with recordPresent := false })
      else none := by
  let _ := hd
  kander_step_simp [enc]

theorem step_pruneRegistration (p : Params) (x : CGR) (hd : x.dir < 2) (hr : x.reg < 4)
    (lockHeld dryRun stillRegistered stillPrunable : Bool) :
    step M p (enc x) ⟨"pruneRegistration", [boolV lockHeld, boolV dryRun, boolV stillRegistered, boolV stillPrunable]⟩ =
      if x.recordPresent = true ∧ x.dir = 1 ∧ x.reg = 1 ∧
         lockHeld = true ∧ dryRun = false then
        some (enc { x with reg := if !stillRegistered then 3 else if stillPrunable then 1 else 2 })
      else none := by
  have _ := hd; have _ := hr
  kander_step_simp [enc]
  ite_close

theorem step_observePinned (p : Params) (x : CGR) (hd : x.dir < 2) (hr : x.reg < 4) :
    step M p (enc x) ⟨"observePinned", []⟩ =
      if x.recordPresent = true ∧ x.dir = 1 ∧ x.reg = 1 then
        some (enc { x with reg := 2 })
      else none := by
  have _ := hd; have _ := hr
  kander_step_simp [enc]

theorem step_unlockRegistration (p : Params) (x : CGR) (hd : x.dir < 2) (hr : x.reg < 4) :
    step M p (enc x) ⟨"unlockRegistration", []⟩ =
      if x.recordPresent = true ∧ x.dir = 1 ∧ x.reg = 2 then
        some (enc { x with reg := 1 })
      else none := by
  have _ := hd; have _ := hr
  kander_step_simp [enc]

theorem step_unregisterDryRunCheck (p : Params) (x : CGR) (hd : x.dir < 2) (hr : x.reg < 4) :
    step M p (enc x) ⟨"unregisterDryRunCheck", []⟩ =
      if x.recordPresent = true ∧ x.dir = 1 ∧ (x.reg = 3 ∨ x.reg = 1) then
        some (enc x)
      else none := by
  have _ := hd; have _ := hr
  kander_step_simp [enc]

theorem step_branchMoved (p : Params) (x : CGR) (hb : x.branch < 3) :
    step M p (enc x) ⟨"branchMoved", []⟩ =
      if x.recordPresent = true ∧ x.branch = 0 then
        some (enc { x with branch := 1 })
      else none := by
  let _ := hb
  kander_step_simp [enc]

theorem step_observeBranchGone (p : Params) (x : CGR) (hd : x.dir < 2) (hr : x.reg < 4) (hb : x.branch < 3) :
    step M p (enc x) ⟨"observeBranchGone", []⟩ =
      if x.recordPresent = true ∧ x.dir = 1 ∧ x.reg = 3 ∧ x.branch = 0 then
        some (enc { x with branch := 2 })
      else none := by
  have _ := hd; have _ := hr; have _ := hb
  kander_step_simp [enc]

theorem step_observeIntentGone (p : Params) (x : CGR) (hd : x.dir < 2) (hr : x.reg < 4) (hb : x.branch < 3) :
    step M p (enc x) ⟨"observeIntentGone", []⟩ =
      if x.recordPresent = true ∧ x.dir = 1 ∧ x.reg = 3 ∧ (x.branch = 2 ∨ x.branch = 1) ∧
         x.intentPresent = true then
        some (enc { x with intentPresent := false })
      else none := by
  have _ := hd; have _ := hr; have _ := hb
  kander_step_simp [enc]

theorem step_deleteBranch (p : Params) (x : CGR) (hd : x.dir < 2) (hr : x.reg < 4) (hb : x.branch < 3)
    (lockHeld dryRun : Bool) :
    step M p (enc x) ⟨"deleteBranch", [boolV lockHeld, boolV dryRun]⟩ =
      if x.recordPresent = true ∧ x.dir = 1 ∧ x.reg = 3 ∧ x.branch = 0 ∧
         lockHeld = true ∧ dryRun = false then
        some (enc { x with branch := 2 })
      else none := by
  have _ := hd; have _ := hr; have _ := hb
  kander_step_simp [enc]

theorem step_removeIntent (p : Params) (x : CGR) (hd : x.dir < 2) (hr : x.reg < 4) (hb : x.branch < 3)
    (lockHeld dryRun : Bool) :
    step M p (enc x) ⟨"removeIntent", [boolV lockHeld, boolV dryRun]⟩ =
      if x.recordPresent = true ∧ x.dir = 1 ∧ x.reg = 3 ∧ (x.branch = 2 ∨ x.branch = 1) ∧
         x.intentPresent = true ∧ lockHeld = true ∧ dryRun = false then
        some (enc { x with intentPresent := false })
      else none := by
  have _ := hd; have _ := hr; have _ := hb
  kander_step_simp [enc]

theorem step_removeRecord (p : Params) (x : CGR) (hd : x.dir < 2) (hr : x.reg < 4) (hb : x.branch < 3)
    (lockHeld dryRun : Bool) :
    step M p (enc x) ⟨"removeRecord", [boolV lockHeld, boolV dryRun]⟩ =
      if x.recordPresent = true ∧ x.dir = 1 ∧ x.reg = 3 ∧ (x.branch = 2 ∨ x.branch = 1) ∧
         x.intentPresent = false ∧ lockHeld = true ∧ dryRun = false then
        some (enc { x with recordPresent := false })
      else none := by
  have _ := hd; have _ := hr; have _ := hb
  kander_step_simp [enc]

theorem step_preflightResume (p : Params) (x : CGR) (hd : x.dir < 2)
    (recordValid lockHeld repoOk : Bool) :
    step M p (enc x) ⟨"preflightResume", [boolV recordValid, boolV lockHeld, boolV repoOk]⟩ =
      if x.recordPresent = true ∧ recordValid = true ∧ lockHeld = true ∧
         (x.dir = 0 ∨ repoOk = true) then
        some (enc x)
      else none := by
  let _ := hd
  kander_step_simp [enc]

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, ⟨0, 0, 0, true, false⟩, rfl, by simp [Good]⟩

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = writeRecordEvent ∨ ev = removeWorktreeDirEvent ∨ ev = dropStaleRecordEvent ∨
    ev = pruneRegistrationEvent ∨ ev = observePinnedEvent ∨ ev = unlockRegistrationEvent ∨
    ev = unregisterDryRunCheckEvent ∨ ev = branchMovedEvent ∨ ev = observeBranchGoneEvent ∨
    ev = observeIntentGoneEvent ∨ ev = deleteBranchEvent ∨ ev = removeIntentEvent ∨
    ev = removeRecordEvent ∨ ev = preflightResumeEvent := by
  simpa [M, clientGCRemovalMachine] using h

private theorem enc_inj {x y : CGR} (h : enc x = enc y) : x = y := by
  prove_enc_inj enc

theorem step_inv (p : Params) (s s' : State) (e : Event)
    (hi : Inv p s) (hstep : step M p s e = some s') : Inv p s' := by
  obtain ⟨hconf, x, rfl, hgood⟩ := hi
  refine ⟨step_preserves_conforms hconf hstep, ?_⟩
  obtain ⟨ev, args, hev, hname, hargs⟩ := accepted_event hstep
  obtain ⟨hd, hreg, hbr, hpres, hgone, hbr2, hint, hrec⟩ := hgood
  cases e with | mk en ea =>
  simp only at hname; subst hname
  rcases events_cases hev with
    rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · unpack_bindArgs hargs; dsimp only [writeRecordEvent] at hstep
    unpack_step (step_writeRecord p x hd) at hstep with hg
    refine ⟨_, rfl, ?_⟩; simp_all [Good]
  · unpack_bindArgs hargs; dsimp only [removeWorktreeDirEvent] at hstep
    unpack_step (step_removeWorktreeDir p x hd) at hstep with hg
    have ⟨_, hbrne2, _⟩ := hpres hg.2.1
    refine ⟨_, rfl, ?_⟩; simp only [Good]; grind
  · unpack_bindArgs hargs; dsimp only [dropStaleRecordEvent] at hstep
    unpack_step (step_dropStaleRecord p x hd) at hstep with hg
    refine ⟨_, rfl, ?_⟩; simp_all [Good]
  · unpack_bindArgs hargs; dsimp only [pruneRegistrationEvent] at hstep
    unpack_step (step_pruneRegistration p x hd hreg) at hstep with hg
    refine ⟨_, rfl, ?_⟩; simp only [Good]; grind
  · unpack_bindArgs hargs; dsimp only [observePinnedEvent] at hstep
    unpack_step (step_observePinned p x hd hreg) at hstep with hg
    refine ⟨_, rfl, ?_⟩; simp only [Good]; grind
  · unpack_bindArgs hargs; dsimp only [unlockRegistrationEvent] at hstep
    unpack_step (step_unlockRegistration p x hd hreg) at hstep with hg
    refine ⟨_, rfl, ?_⟩; simp only [Good]; grind
  · unpack_bindArgs hargs; dsimp only [unregisterDryRunCheckEvent] at hstep
    unpack_step (step_unregisterDryRunCheck p x hd hreg) at hstep
    exact ⟨x, rfl, hd, hreg, hbr, hpres, hgone, hbr2, hint, hrec⟩
  · unpack_bindArgs hargs; dsimp only [branchMovedEvent] at hstep
    unpack_step (step_branchMoved p x hbr) at hstep with hg
    refine ⟨_, rfl, ?_⟩; simp only [Good]; grind
  · unpack_bindArgs hargs; dsimp only [observeBranchGoneEvent] at hstep
    unpack_step (step_observeBranchGone p x hd hreg hbr) at hstep with hg
    refine ⟨_, rfl, ?_⟩; simp only [Good]; grind
  · unpack_bindArgs hargs; dsimp only [observeIntentGoneEvent] at hstep
    unpack_step (step_observeIntentGone p x hd hreg hbr) at hstep with hg
    refine ⟨_, rfl, ?_⟩; simp only [Good]; grind
  · unpack_bindArgs hargs; dsimp only [deleteBranchEvent] at hstep
    unpack_step (step_deleteBranch p x hd hreg hbr) at hstep with hg
    refine ⟨_, rfl, ?_⟩; simp only [Good]; grind
  · unpack_bindArgs hargs; dsimp only [removeIntentEvent] at hstep
    unpack_step (step_removeIntent p x hd hreg hbr) at hstep with hg
    refine ⟨_, rfl, ?_⟩; simp only [Good]; grind
  · unpack_bindArgs hargs; dsimp only [removeRecordEvent] at hstep
    unpack_step (step_removeRecord p x hd hreg hbr) at hstep with hg
    refine ⟨_, rfl, ?_⟩; simp only [Good]; grind
  · unpack_bindArgs hargs; dsimp only [preflightResumeEvent] at hstep
    unpack_step (step_preflightResume p x hd) at hstep
    exact ⟨x, rfl, hd, hreg, hbr, hpres, hgone, hbr2, hint, hrec⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

theorem moved_branch_never_deleted (p : Params) (x : CGR)
    (hd : x.dir < 2) (hreg : x.reg < 4) (hbr : x.branch < 3)
    (e : Event) (s' : State)
    (hmoved : x.branch = 1) (hstep : step M p (enc x) e = some s') :
    ∃ x' : CGR, s' = enc x' ∧ x'.branch = 1 := by
  obtain ⟨ev, args, hev, hname, hargs⟩ := accepted_event hstep
  cases e with | mk en ea =>
  simp only at hname; subst hname
  rcases events_cases hev with
    rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · unpack_bindArgs hargs; dsimp only [writeRecordEvent] at hstep; unpack_step (step_writeRecord p x hd) at hstep; exact ⟨_, rfl, hmoved⟩
  · unpack_bindArgs hargs; dsimp only [removeWorktreeDirEvent] at hstep; unpack_step (step_removeWorktreeDir p x hd) at hstep; exact ⟨_, rfl, hmoved⟩
  · unpack_bindArgs hargs; dsimp only [dropStaleRecordEvent] at hstep; unpack_step (step_dropStaleRecord p x hd) at hstep; exact ⟨_, rfl, hmoved⟩
  · unpack_bindArgs hargs; dsimp only [pruneRegistrationEvent] at hstep; unpack_step (step_pruneRegistration p x hd hreg) at hstep; exact ⟨_, rfl, hmoved⟩
  · unpack_bindArgs hargs; dsimp only [observePinnedEvent] at hstep; unpack_step (step_observePinned p x hd hreg) at hstep; exact ⟨_, rfl, hmoved⟩
  · unpack_bindArgs hargs; dsimp only [unlockRegistrationEvent] at hstep; unpack_step (step_unlockRegistration p x hd hreg) at hstep; exact ⟨_, rfl, hmoved⟩
  · unpack_bindArgs hargs; dsimp only [unregisterDryRunCheckEvent] at hstep; unpack_step (step_unregisterDryRunCheck p x hd hreg) at hstep; exact ⟨x, rfl, hmoved⟩
  · unpack_bindArgs hargs; dsimp only [branchMovedEvent] at hstep; rw [step_branchMoved p x hbr] at hstep; simp [hmoved] at hstep
  · unpack_bindArgs hargs; dsimp only [observeBranchGoneEvent] at hstep; rw [step_observeBranchGone p x hd hreg hbr] at hstep; simp [hmoved] at hstep
  · unpack_bindArgs hargs; dsimp only [observeIntentGoneEvent] at hstep; unpack_step (step_observeIntentGone p x hd hreg hbr) at hstep; exact ⟨_, rfl, hmoved⟩
  · unpack_bindArgs hargs; dsimp only [deleteBranchEvent] at hstep; rw [step_deleteBranch p x hd hreg hbr] at hstep; simp [hmoved] at hstep
  · unpack_bindArgs hargs; dsimp only [removeIntentEvent] at hstep; unpack_step (step_removeIntent p x hd hreg hbr) at hstep; exact ⟨_, rfl, hmoved⟩
  · unpack_bindArgs hargs; dsimp only [removeRecordEvent] at hstep; unpack_step (step_removeRecord p x hd hreg hbr) at hstep; exact ⟨_, rfl, hmoved⟩
  · unpack_bindArgs hargs; dsimp only [preflightResumeEvent] at hstep; unpack_step (step_preflightResume p x hd) at hstep; exact ⟨x, rfl, hmoved⟩

theorem branch_and_intent_require_unregistered_gone_dir {p : Params} {s : State}
    (h : Reachable M p s) :
    ∃ x : CGR, s = enc x ∧
      (x.branch = 2 → x.dir = 1 ∧ x.reg = 3) ∧
      (x.intentPresent = false → x.dir = 1 ∧ x.reg = 3 ∧ (x.branch = 1 ∨ x.branch = 2)) := by
  obtain ⟨_, x, rfl, hgood⟩ := reachable_inv h
  exact ⟨x, rfl, hgood.2.2.2.2.2.1, hgood.2.2.2.2.2.2.1⟩

theorem record_removed_after_intent {p : Params} {s : State} (h : Reachable M p s) :
    ∃ x : CGR, s = enc x ∧
      (x.dir = 1 → x.recordPresent = false → x.intentPresent = false) := by
  obtain ⟨_, x, rfl, hgood⟩ := reachable_inv h
  exact ⟨x, rfl, hgood.2.2.2.2.2.2.2⟩

theorem pinned_blocks_all_gc_actions (p : Params) (x : CGR)
    (hd : x.dir < 2) (hbr : x.branch < 3) (hpin : x.reg = 2) :
    (∀ lh dr sr sp, step M p (enc x) ⟨"pruneRegistration", [boolV lh, boolV dr, boolV sr, boolV sp]⟩ = none) ∧
    step M p (enc x) ⟨"unregisterDryRunCheck", []⟩ = none ∧
    (∀ lh dr, step M p (enc x) ⟨"deleteBranch", [boolV lh, boolV dr]⟩ = none) ∧
    (∀ lh dr, step M p (enc x) ⟨"removeIntent", [boolV lh, boolV dr]⟩ = none) ∧
    (∀ lh dr, step M p (enc x) ⟨"removeRecord", [boolV lh, boolV dr]⟩ = none) ∧
    evalQuery M p (enc x) canFinishRemovalQuery = some (boolV false) ∧
    evalQuery M p (enc x) dryRunUnregisterAllowsQuery = some (boolV false) := by
  have hr : x.reg < 4 := by omega
  refine ⟨fun _ _ _ _ => by rw [step_pruneRegistration p x hd hr]; simp [hpin],
    by rw [step_unregisterDryRunCheck p x hd hr]; simp [hpin],
    fun _ _ => by rw [step_deleteBranch p x hd hr hbr]; simp [hpin],
    fun _ _ => by rw [step_removeIntent p x hd hr hbr]; simp [hpin],
    fun _ _ => by rw [step_removeRecord p x hd hr hbr]; simp [hpin],
    by kander_step_simp [enc, canFinishRemovalQuery, hpin],
    by kander_step_simp [enc, dryRunUnregisterAllowsQuery, hpin]⟩

theorem transient_prune_failure_stays_prunable (p : Params) (x : CGR)
    (hrec : x.recordPresent = true) (hd : x.dir = 1) (hpr : x.reg = 1) :
    step M p (enc x) ⟨"pruneRegistration", [boolV true, boolV false, boolV true, boolV true]⟩ =
      some (enc x) ∧
    step M p (enc x) ⟨"unregisterDryRunCheck", []⟩ = some (enc x) ∧
    step M p (enc x) ⟨"pruneRegistration", [boolV true, boolV false, boolV false, boolV false]⟩ =
      some (enc { x with reg := 3 }) := by
  cases x; simp only at hrec hd hpr; subst hrec hd hpr; exact ⟨rfl, rfl, rfl⟩

theorem dryRun_unregister_allows_prunable_readonly (p : Params) (x : CGR)
    (hreg : x.reg < 4) (hr : x.recordPresent = true) (hd : x.dir = 1) :
    (step M p (enc x) ⟨"unregisterDryRunCheck", []⟩ =
      if x.reg = 3 ∨ x.reg = 1 then some (enc x) else none) ∧
    (evalQuery M p (enc x) dryRunUnregisterAllowsQuery =
      some (boolV (decide (x.reg = 3 ∨ x.reg = 1)))) :=
  ⟨by rw [step_unregisterDryRunCheck p x (by omega) hreg]; simp [hr, hd],
   by kander_step_simp [enc, dryRunUnregisterAllowsQuery, hr, hd]⟩

theorem stale_record_dropped_without_touching_branch_or_intent (p : Params) (x : CGR)
    (hr : x.recordPresent = true) (hd : x.dir = 0) :
    step M p (enc x) ⟨"dropStaleRecord", [boolV true, boolV false]⟩ =
      some (enc { x with recordPresent := false }) := by
  rw [step_dropStaleRecord p x (by omega)]; simp [hr, hd]

theorem dryRun_and_unlocked_never_mutate (p : Params) (x : CGR)
    (hd : x.dir < 2) (hreg : x.reg < 4) (hbr : x.branch < 3) :
    (∀ lockHeld, step M p (enc x) ⟨"writeRecord", [boolV lockHeld, boolV true]⟩ = none) ∧
    (∀ unreg lockHeld, step M p (enc x) ⟨"removeWorktreeDir", [boolV unreg, boolV lockHeld, boolV true]⟩ = none) ∧
    (∀ lockHeld, step M p (enc x) ⟨"dropStaleRecord", [boolV lockHeld, boolV true]⟩ = none) ∧
    (∀ lockHeld sr sp, step M p (enc x) ⟨"pruneRegistration", [boolV lockHeld, boolV true, boolV sr, boolV sp]⟩ = none) ∧
    (∀ lockHeld, step M p (enc x) ⟨"deleteBranch", [boolV lockHeld, boolV true]⟩ = none) ∧
    (∀ lockHeld, step M p (enc x) ⟨"removeIntent", [boolV lockHeld, boolV true]⟩ = none) ∧
    (∀ lockHeld, step M p (enc x) ⟨"removeRecord", [boolV lockHeld, boolV true]⟩ = none) ∧
    (∀ dryRun, step M p (enc x) ⟨"writeRecord", [boolV false, boolV dryRun]⟩ = none) ∧
    (∀ unreg dryRun, step M p (enc x) ⟨"removeWorktreeDir", [boolV unreg, boolV false, boolV dryRun]⟩ = none) ∧
    (∀ dryRun, step M p (enc x) ⟨"dropStaleRecord", [boolV false, boolV dryRun]⟩ = none) ∧
    (∀ dryRun sr sp, step M p (enc x) ⟨"pruneRegistration", [boolV false, boolV dryRun, boolV sr, boolV sp]⟩ = none) ∧
    (∀ dryRun, step M p (enc x) ⟨"deleteBranch", [boolV false, boolV dryRun]⟩ = none) ∧
    (∀ dryRun, step M p (enc x) ⟨"removeIntent", [boolV false, boolV dryRun]⟩ = none) ∧
    (∀ dryRun, step M p (enc x) ⟨"removeRecord", [boolV false, boolV dryRun]⟩ = none) ∧
    (∀ lockHeld repoOk, step M p (enc x) ⟨"preflightResume", [boolV false, boolV lockHeld, boolV repoOk]⟩ = none) ∧
    (∀ recordValid repoOk, step M p (enc x) ⟨"preflightResume", [boolV recordValid, boolV false, boolV repoOk]⟩ = none) ∧
    (x.dir = 1 → ∀ recordValid lockHeld, step M p (enc x) ⟨"preflightResume", [boolV recordValid, boolV lockHeld, boolV false]⟩ = none) :=
  ⟨fun _ => by rw [step_writeRecord p x hd]; simp,
   fun _ _ => by rw [step_removeWorktreeDir p x hd]; simp,
   fun _ => by rw [step_dropStaleRecord p x hd]; simp,
   fun _ _ _ => by rw [step_pruneRegistration p x hd hreg]; simp,
   fun _ => by rw [step_deleteBranch p x hd hreg hbr]; simp,
   fun _ => by rw [step_removeIntent p x hd hreg hbr]; simp,
   fun _ => by rw [step_removeRecord p x hd hreg hbr]; simp,
   fun _ => by rw [step_writeRecord p x hd]; simp,
   fun _ _ => by rw [step_removeWorktreeDir p x hd]; simp,
   fun _ => by rw [step_dropStaleRecord p x hd]; simp,
   fun _ _ _ => by rw [step_pruneRegistration p x hd hreg]; simp,
   fun _ => by rw [step_deleteBranch p x hd hreg hbr]; simp,
   fun _ => by rw [step_removeIntent p x hd hreg hbr]; simp,
   fun _ => by rw [step_removeRecord p x hd hreg hbr]; simp,
   fun _ _ => by rw [step_preflightResume p x hd]; simp,
   fun _ _ => by rw [step_preflightResume p x hd]; simp,
   fun hd1 _ _ => by rw [step_preflightResume p x hd]; simp [hd1]⟩

theorem restart_projection_reachable (p : Params) (x : CGR)
    (hrec : x.recordPresent = true) (hgood : Good x) :
    Reachable M p (enc x) := by
  obtain ⟨hd, hreg, hbr, hpres, hgone, hbr2, hint, _⟩ := hgood
  have h1 : Reachable M p (enc ⟨0, 0, 0, true, true⟩) :=
    .step ⟨"writeRecord", [boolV true, boolV false]⟩ .init rfl
  have h1m : Reachable M p (enc ⟨0, 0, 1, true, true⟩) := .step ⟨"branchMoved", []⟩ h1 rfl
  have hP0 : Reachable M p (enc ⟨1, 1, 0, true, true⟩) :=
    .step ⟨"removeWorktreeDir", [boolV false, boolV true, boolV false]⟩ h1 rfl
  have hP1 : Reachable M p (enc ⟨1, 1, 1, true, true⟩) := .step ⟨"branchMoved", []⟩ hP0 rfl
  have hPin0 : Reachable M p (enc ⟨1, 2, 0, true, true⟩) := .step ⟨"observePinned", []⟩ hP0 rfl
  have hPin1 : Reachable M p (enc ⟨1, 2, 1, true, true⟩) := .step ⟨"branchMoved", []⟩ hPin0 rfl
  have hU0 : Reachable M p (enc ⟨1, 3, 0, true, true⟩) :=
    .step ⟨"removeWorktreeDir", [boolV true, boolV true, boolV false]⟩ h1 rfl
  have hU1 : Reachable M p (enc ⟨1, 3, 1, true, true⟩) := .step ⟨"branchMoved", []⟩ hU0 rfl
  have hU2 : Reachable M p (enc ⟨1, 3, 2, true, true⟩) := .step ⟨"observeBranchGone", []⟩ hU0 rfl
  have hU1i : Reachable M p (enc ⟨1, 3, 1, false, true⟩) := .step ⟨"observeIntentGone", []⟩ hU1 rfl
  have hU2i : Reachable M p (enc ⟨1, 3, 2, false, true⟩) := .step ⟨"observeIntentGone", []⟩ hU2 rfl
  cases x with | mk d r b i recP =>
  simp only at hrec hd hreg hbr hpres hgone hbr2 hint; subst hrec
  split_fin hd <;> split_fin hreg <;> split_fin hbr <;> cases i <;>
    first
    | (exfalso; grind)
    | exact h1 | exact h1m | exact hP0 | exact hP1 | exact hPin0 | exact hPin1
    | exact hU0 | exact hU1 | exact hU2 | exact hU1i | exact hU2i

def runTrace (p : Params) : State → List Event → Option State
  | s, [] => some s
  | s, e :: es => (step M p s e).bind fun s' => runTrace p s' es

def isPureGCTrace (trace : List Event) : Prop :=
  ∀ e ∈ trace, e.name ≠ "unlockRegistration"

private def evWR : Event := ⟨"writeRecord", [boolV true, boolV false]⟩
private def evDrop : Event := ⟨"dropStaleRecord", [boolV true, boolV false]⟩
private def evRmDir : Event := ⟨"removeWorktreeDir", [boolV true, boolV true, boolV false]⟩
private def evPrune : Event := ⟨"pruneRegistration", [boolV true, boolV false, boolV false, boolV false]⟩
private def evDelBr : Event := ⟨"deleteBranch", [boolV true, boolV false]⟩
private def evRmInt : Event := ⟨"removeIntent", [boolV true, boolV false]⟩
private def evRmRec : Event := ⟨"removeRecord", [boolV true, boolV false]⟩

theorem arbitrary_cut_restart_converges {p : Params} {s : State} (h : Reachable M p s) :
    ∃ x : CGR, s = enc x ∧
      (x.reg ≠ 2 →
        ∃ trace : List Event, ∃ sFin : State,
          isPureGCTrace trace ∧
          runTrace p (enc x) trace = some sFin ∧
          evalQuery M p sFin isConvergedQuery = some (boolV true)) ∧
      (x.reg = 2 →
        ∃ trace : List Event, ∃ sFin : State,
          isPureGCTrace trace ∧
          runTrace p (enc x) (⟨"unlockRegistration", []⟩ :: trace) = some sFin ∧
          evalQuery M p sFin isConvergedQuery = some (boolV true)) := by
  obtain ⟨_, x, rfl, hd, hreg, hbr, hpres, hgone, hbr2, hint, hrec⟩ := reachable_inv h
  refine ⟨x, rfl, fun hne2 => ?_, fun hpin => ?_⟩
  · cases x with | mk d r b i recP =>
    simp only at hd hreg hbr hpres hgone hbr2 hint hrec hne2
    split_fin hd <;> split_fin hreg <;> split_fin hbr <;> cases i <;> cases recP <;>
      first
      | (exfalso; grind)
      | exact ⟨[evWR, evRmDir, evDelBr, evRmInt, evRmRec], enc ⟨1, 3, 2, false, false⟩, by simp [isPureGCTrace, evWR, evRmDir, evDelBr, evRmInt, evRmRec], rfl, rfl⟩
      | exact ⟨[evWR, evRmDir, evRmInt, evRmRec], enc ⟨1, 3, 1, false, false⟩, by simp [isPureGCTrace, evWR, evRmDir, evRmInt, evRmRec], rfl, rfl⟩
      | exact ⟨[evDrop, evWR, evRmDir, evDelBr, evRmInt, evRmRec], enc ⟨1, 3, 2, false, false⟩, by simp [isPureGCTrace, evDrop, evWR, evRmDir, evDelBr, evRmInt, evRmRec], rfl, rfl⟩
      | exact ⟨[evDrop, evWR, evRmDir, evRmInt, evRmRec], enc ⟨1, 3, 1, false, false⟩, by simp [isPureGCTrace, evDrop, evWR, evRmDir, evRmInt, evRmRec], rfl, rfl⟩
      | exact ⟨[], enc ⟨1, 3, 1, false, false⟩, by simp [isPureGCTrace], rfl, rfl⟩
      | exact ⟨[], enc ⟨1, 3, 2, false, false⟩, by simp [isPureGCTrace], rfl, rfl⟩
      | exact ⟨[evPrune, evDelBr, evRmInt, evRmRec], enc ⟨1, 3, 2, false, false⟩, by simp [isPureGCTrace, evPrune, evDelBr, evRmInt, evRmRec], rfl, rfl⟩
      | exact ⟨[evPrune, evRmInt, evRmRec], enc ⟨1, 3, 1, false, false⟩, by simp [isPureGCTrace, evPrune, evRmInt, evRmRec], rfl, rfl⟩
      | exact ⟨[evDelBr, evRmInt, evRmRec], enc ⟨1, 3, 2, false, false⟩, by simp [isPureGCTrace, evDelBr, evRmInt, evRmRec], rfl, rfl⟩
      | exact ⟨[evRmRec], enc ⟨1, 3, 1, false, false⟩, by simp [isPureGCTrace, evRmRec], rfl, rfl⟩
      | exact ⟨[evRmInt, evRmRec], enc ⟨1, 3, 1, false, false⟩, by simp [isPureGCTrace, evRmInt, evRmRec], rfl, rfl⟩
      | exact ⟨[evRmRec], enc ⟨1, 3, 2, false, false⟩, by simp [isPureGCTrace, evRmRec], rfl, rfl⟩
      | exact ⟨[evRmInt, evRmRec], enc ⟨1, 3, 2, false, false⟩, by simp [isPureGCTrace, evRmInt, evRmRec], rfl, rfl⟩
  · cases x with | mk d r b i recP =>
    simp only at hd hreg hbr hpres hgone hbr2 hint hrec hpin; subst hpin
    split_fin hd <;> split_fin hbr <;> cases i <;> cases recP <;>
      first
      | (exfalso; grind)
      | exact ⟨[evPrune, evDelBr, evRmInt, evRmRec], enc ⟨1, 3, 2, false, false⟩, by simp [isPureGCTrace, evPrune, evDelBr, evRmInt, evRmRec], rfl, rfl⟩
      | exact ⟨[evPrune, evRmInt, evRmRec], enc ⟨1, 3, 1, false, false⟩, by simp [isPureGCTrace, evPrune, evRmInt, evRmRec], rfl, rfl⟩

theorem witness_normal_5step_converges (p : Params) :
    ∃ s5 : State,
      Reachable M p s5 ∧
      s5 = enc ⟨1, 3, 2, false, false⟩ ∧
      evalQuery M p s5 isConvergedQuery = some (boolV true) :=
  ⟨_, .step evRmRec (.step evRmInt (.step evDelBr (.step evRmDir (.step evWR .init rfl) rfl) rfl) rfl) rfl, rfl, rfl⟩

theorem witness_pruneRegistration_moved_branch_6step_converges (p : Params) :
    ∃ s2 s6 : State,
      Reachable M p s2 ∧ Reachable M p s6 ∧
      s2 = enc ⟨1, 1, 0, true, true⟩ ∧
      evalQuery M p s2 dryRunUnregisterAllowsQuery = some (boolV true) ∧
      s6 = enc ⟨1, 3, 1, false, false⟩ ∧
      evalQuery M p s6 isConvergedQuery = some (boolV true) := by
  have h2 : Reachable M p (enc ⟨1, 1, 0, true, true⟩) :=
    .step ⟨"removeWorktreeDir", [boolV false, boolV true, boolV false]⟩ (.step evWR .init rfl) rfl
  exact ⟨_, _, h2, .step evRmRec (.step evRmInt (.step ⟨"branchMoved", []⟩ (.step evPrune h2 rfl) rfl) rfl) rfl, rfl, rfl, rfl, rfl⟩

theorem witness_pinned_stalls_until_unlock_converges (p : Params) :
    ∃ sPin sDone : State,
      Reachable M p sPin ∧ Reachable M p sDone ∧
      sPin = enc ⟨1, 2, 0, true, true⟩ ∧
      step M p sPin ⟨"pruneRegistration", [boolV true, boolV false, boolV false, boolV false]⟩ = none ∧
      evalQuery M p sPin canFinishRemovalQuery = some (boolV false) ∧
      sDone = enc ⟨1, 3, 2, false, false⟩ ∧
      evalQuery M p sDone isConvergedQuery = some (boolV true) := by
  have h3 : Reachable M p (enc ⟨1, 2, 0, true, true⟩) :=
    .step ⟨"observePinned", []⟩ (.step ⟨"removeWorktreeDir", [boolV false, boolV true, boolV false]⟩ (.step evWR .init rfl) rfl) rfl
  exact ⟨_, _, h3, .step evRmRec (.step evRmInt (.step evDelBr (.step evPrune (.step ⟨"unlockRegistration", []⟩ h3 rfl) rfl) rfl) rfl) rfl,
    rfl, rfl, rfl, rfl, rfl⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``moved_branch_never_deleted,
  ``branch_and_intent_require_unregistered_gone_dir,
  ``record_removed_after_intent,
  ``pinned_blocks_all_gc_actions,
  ``transient_prune_failure_stays_prunable,
  ``dryRun_unregister_allows_prunable_readonly,
  ``stale_record_dropped_without_touching_branch_or_intent,
  ``dryRun_and_unlocked_never_mutate,
  ``restart_projection_reachable,
  ``arbitrary_cut_restart_converges,
  ``witness_normal_5step_converges,
  ``witness_pruneRegistration_moved_branch_6step_converges,
  ``witness_pinned_stalls_until_unlock_converges
]

end KanderFormal.Proofs.ClientGCRemoval
