import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.ClientReviewRuntime

namespace KanderFormal.Proofs.ClientReviewRuntime

open KanderFormal KanderFormal.Machines.ClientReviewRuntime KanderFormal.Proofs.Scalar

abbrev M := clientReviewRuntimeMachine

theorem wellTyped : M.wellTyped = true := by decide

def cert : SafetyCert M where
  Inv := M.StateConforms
  init := initial_conforms wellTyped
  step := fun _ _ _ _ h hs => step_preserves_conforms h hs

def enc (n : Nat) : State := [("phase", enumV n)]

theorem reachable_phase {pm : Params} {s : State} (h : Reachable M pm s) :
    ∃ n, s = enc n ∧ n < 9 := by
  obtain ⟨hn, hc⟩ := cert.reachable h
  match s, hn with
  | [(_, v)], hn =>
    simp [clientReviewRuntimeMachine] at hn
    subst_vars
    obtain ⟨t, ht, hv⟩ := hc "phase" v (by simp [lookup])
    cases (rfl : M.fieldTy "phase" = some (.scalar (.enum "phase"))).symm.trans ht
    obtain ⟨n, rfl, hn⟩ := conforms_enum (rfl : M.enumSize "phase" = some 9) hv
    exact ⟨n, rfl, hn⟩

private theorem ct : M.ctorsOf "phase" = some phases := rfl
private theorem sz : M.enumSize "phase" = some 9 := rfl
private theorem ft : M.fieldTy "phase" = some (.scalar (.enum "phase")) := rfl

macro "runtime_simp" h:ident e:ident : tactic =>
  `(tactic| simp [step, $h:ident, $e:ident, edge, inPhase, ct, sz, ft, phases, enc, bindArgs,
    Ty.conforms, STy.conforms, eval, evalCmp, lookup, indexOf, enumV, boolV,
    boolAnd, boolOr, boolNot, evalAssigns, applyUpdates])

theorem lockID_spec (pm : Params) (n : Nat) (validID acquired : Bool) :
    step M pm (enc n) ⟨"lockID", [boolV validID, boolV acquired]⟩ =
      if (n = 0) ∧ (validID && acquired) then some (enc 1) else none := by
  have hf : M.findEvent "lockID" = some lockIDEvent := rfl
  cases validID <;> cases acquired <;> runtime_simp hf lockIDEvent

theorem lockRuntime_spec (pm : Params) (n : Nat) (acquired : Bool) :
    step M pm (enc n) ⟨"lockRuntime", [boolV acquired]⟩ =
      if (n = 1) ∧ acquired then some (enc 2) else none := by
  have hf : M.findEvent "lockRuntime" = some lockRuntimeEvent := rfl
  cases acquired <;> runtime_simp hf lockRuntimeEvent

theorem bindWriter_spec (pm : Params) (n : Nat) (validSecret exclusive : Bool) :
    step M pm (enc n) ⟨"bindWriter", [boolV validSecret, boolV exclusive]⟩ =
      if (n = 2) ∧ (validSecret && exclusive) then some (enc 3) else none := by
  have hf : M.findEvent "bindWriter" = some bindWriterEvent := rfl
  cases validSecret <;> cases exclusive <;> runtime_simp hf bindWriterEvent

theorem authorize_spec (pm : Params) (n : Nat) (writer : Bool) :
    step M pm (enc n) ⟨"authorize", [boolV writer]⟩ =
      if (n = 3 ∨ n = 4) ∧ writer then some (enc n) else none := by
  have hf : M.findEvent "authorize" = some authorizeEvent := rfl
  cases writer <;> runtime_simp hf authorizeEvent

theorem admit_spec (pm : Params) (n : Nat) (existing pending : Bool) :
    step M pm (enc n) ⟨"admit", [boolV existing, boolV pending]⟩ =
      if (n = 3 ∨ n = 4) ∧ (existing || (!pending)) then some (enc n) else none := by
  have hf : M.findEvent "admit" = some admitEvent := rfl
  cases existing <;> cases pending <;> runtime_simp hf admitEvent

theorem prepare_spec (pm : Params) (n : Nat) (writer matching openRun : Bool) :
    step M pm (enc n) ⟨"prepare", [boolV writer, boolV matching, boolV openRun]⟩ =
      if (n = 3 ∨ n = 4) ∧ (writer && (matching && openRun)) then some (enc 4) else none := by
  have hf : M.findEvent "prepare" = some prepareEvent := rfl
  cases writer <;> cases matching <;> cases openRun <;> runtime_simp hf prepareEvent

theorem restoreFinal_spec (pm : Params) (n : Nat) (writer matching finalized fresh : Bool) :
    step M pm (enc n) ⟨"restoreFinal", [boolV writer, boolV matching, boolV finalized, boolV fresh]⟩ =
      if (n = 3 ∨ n = 4) ∧ (writer && (matching && (finalized && (!fresh)))) then some (enc 6) else none := by
  have hf : M.findEvent "restoreFinal" = some restoreFinalEvent := rfl
  cases writer <;> cases matching <;> cases finalized <;> cases fresh <;> runtime_simp hf restoreFinalEvent

theorem edit_spec (pm : Params) (n : Nat) (writer : Bool) :
    step M pm (enc n) ⟨"edit", [boolV writer]⟩ =
      if (n = 4) ∧ writer then some (enc n) else none := by
  have hf : M.findEvent "edit" = some editEvent := rfl
  cases writer <;> runtime_simp hf editEvent

theorem staging_spec (pm : Params) (n : Nat) (writer : Bool) :
    step M pm (enc n) ⟨"staging", [boolV writer]⟩ =
      if (n = 4 ∨ n = 5 ∨ n = 6) ∧ writer then some (enc n) else none := by
  have hf : M.findEvent "staging" = some stagingEvent := rfl
  cases writer <;> runtime_simp hf stagingEvent

theorem freeze_spec (pm : Params) (n : Nat) (writer sameInput existsFile : Bool) :
    step M pm (enc n) ⟨"freeze", [boolV writer, boolV sameInput, boolV existsFile]⟩ =
      if (n = 4) ∧ (writer && (sameInput && (!existsFile))) then some (enc 5) else none := by
  have hf : M.findEvent "freeze" = some freezeEvent := rfl
  cases writer <;> cases sameInput <;> cases existsFile <;> runtime_simp hf freezeEvent

theorem replay_spec (pm : Params) (n : Nat) (writer sameInput recovering : Bool) :
    step M pm (enc n) ⟨"replay", [boolV writer, boolV sameInput, boolV recovering]⟩ =
      if (n = 4 ∨ n = 5) ∧ (writer && (sameInput && recovering)) then some (enc 5) else none := by
  have hf : M.findEvent "replay" = some replayEvent := rfl
  cases writer <;> cases sameInput <;> cases recovering <;> runtime_simp hf replayEvent

theorem submit_spec (pm : Params) (n : Nat) (writer : Bool) :
    step M pm (enc n) ⟨"submit", [boolV writer]⟩ =
      if (n = 5) ∧ writer then some (enc n) else none := by
  have hf : M.findEvent "submit" = some submitEvent := rfl
  cases writer <;> runtime_simp hf submitEvent

theorem finalize_spec (pm : Params) (n : Nat) (matching finalized : Bool) :
    step M pm (enc n) ⟨"finalize", [boolV matching, boolV finalized]⟩ =
      if (n = 5) ∧ (matching && finalized) then some (enc 6) else none := by
  have hf : M.findEvent "finalize" = some finalizeEvent := rfl
  cases matching <;> cases finalized <;> runtime_simp hf finalizeEvent

theorem publish_spec (pm : Params) (n : Nat) (writer finalized : Bool) :
    step M pm (enc n) ⟨"publish", [boolV writer, boolV finalized]⟩ =
      if (n = 6) ∧ (writer && finalized) then some (enc n) else none := by
  have hf : M.findEvent "publish" = some publishEvent := rfl
  cases writer <;> cases finalized <;> runtime_simp hf publishEvent

theorem published_spec (pm : Params) (n : Nat) (matching finalized allMembers : Bool) :
    step M pm (enc n) ⟨"published", [boolV matching, boolV finalized, boolV allMembers]⟩ =
      if (n = 6) ∧ (matching && (finalized && allMembers)) then some (enc 7) else none := by
  have hf : M.findEvent "published" = some publishedEvent := rfl
  cases matching <;> cases finalized <;> cases allMembers <;> runtime_simp hf publishedEvent

theorem clean_spec (pm : Params) (n : Nat) (writer confirmed : Bool) :
    step M pm (enc n) ⟨"clean", [boolV writer, boolV confirmed]⟩ =
      if (n = 7) ∧ (writer && confirmed) then some (enc 8) else none := by
  have hf : M.findEvent "clean" = some cleanEvent := rfl
  cases writer <;> cases confirmed <;> runtime_simp hf cleanEvent

theorem unlock_spec (pm : Params) (n : Nat) (owner : Bool) :
    step M pm (enc n) ⟨"unlock", [boolV owner]⟩ =
      if (n = 3 ∨ n = 4 ∨ n = 5 ∨ n = 6 ∨ n = 7 ∨ n = 8) ∧ owner then some (enc 0) else none := by
  have hf : M.findEvent "unlock" = some unlockEvent := rfl
  cases owner <;> runtime_simp hf unlockEvent

theorem launch_spec (pm : Params) (n : Nat) (fresh prepared : Bool) :
    step M pm (enc n) ⟨"launch", [boolV fresh, boolV prepared]⟩ =
      if (n = 4) ∧ (fresh && prepared) then some (enc n) else none := by
  have hf : M.findEvent "launch" = some launchEvent := rfl
  cases fresh <;> cases prepared <;> runtime_simp hf launchEvent

theorem recover_spec (pm : Params) (n : Nat) (finalized : Bool) :
    step M pm (enc n) ⟨"recover", [boolV finalized]⟩ =
      if (n = 4) ∧ (!finalized) then some (enc n) else none := by
  have hf : M.findEvent "recover" = some recoverEvent := rfl
  cases finalized <;> runtime_simp hf recoverEvent

theorem settle_spec (pm : Params) (n : Nat) (finalized allMembers noFailures : Bool) :
    step M pm (enc n) ⟨"settle", [boolV finalized, boolV allMembers, boolV noFailures]⟩ =
      if (n = 6) ∧ (finalized && (allMembers && noFailures)) then some (enc n) else none := by
  have hf : M.findEvent "settle" = some settleEvent := rfl
  cases finalized <;> cases allMembers <;> cases noFailures <;> runtime_simp hf settleEvent


theorem exclusive_epoch {pm : Params} {s : State} (h : Reachable M pm s) (held : s ≠ enc 0)
    (valid acquired : Bool) : step M pm s ⟨"lockID", [boolV valid, boolV acquired]⟩ = none := by
  obtain ⟨n, rfl, _⟩ := reachable_phase h
  have hn : n ≠ 0 := fun e => held (congrArg enc e)
  rw [lockID_spec]; simp [hn]

theorem writer_has_both_locks {pm : Params} {s t : State} (h : Reachable M pm s)
    {valid exclusive : Bool}
    (e : step M pm s ⟨"bindWriter", [boolV valid, boolV exclusive]⟩ = some t) :
    s = enc 2 ∧ t = enc 3 ∧ valid ∧ exclusive := by
  obtain ⟨n, rfl, _⟩ := reachable_phase h
  rw [bindWriter_spec] at e
  split at e <;> simp_all

theorem cannot_clean_unpublished {pm : Params} {s t : State} (h : Reachable M pm s)
    {writer confirmed : Bool}
    (e : step M pm s ⟨"clean", [boolV writer, boolV confirmed]⟩ = some t) :
    s = enc 7 ∧ t = enc 8 ∧ confirmed := by
  obtain ⟨n, rfl, _⟩ := reachable_phase h
  rw [clean_spec] at e
  split at e <;> simp_all

theorem cannot_replace_pending (pm : Params) (n : Nat) (writer same : Bool) :
    step M pm (enc n) ⟨"freeze", [boolV writer, boolV same, boolV true]⟩ = none := by
  rw [freeze_spec]; simp

theorem pending_cannot_start_fresh (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"admit", [boolV false, boolV true]⟩ = none := by
  rw [admit_spec]; simp

theorem replay_never_launches (pm : Params) (n : Nat) (prepared : Bool) :
    step M pm (enc n) ⟨"launch", [boolV false, boolV prepared]⟩ = none := by
  rw [launch_spec]; simp

def yes (name : String) (arity : Nat) : Event := ⟨name, List.replicate arity (boolV true)⟩
def acquire := [yes "lockID" 2, yes "lockRuntime" 1, yes "bindWriter" 2]
def publication := [yes "publish" 2, yes "published" 3, yes "clean" 2]
def retryPending := [yes "prepare" 3, yes "replay" 3, yes "submit" 1, yes "finalize" 2]
def retryFinal : List Event := [⟨"restoreFinal", [boolV true, boolV true, boolV true, boolV false]⟩]

/- After any finite transport outage, the next lock epoch can settle
either server observation with the same frozen input and no launch. -/
set_option maxRecDepth 4096 in
theorem interrupted_recovery (pm : Params) :
    (acquire ++ retryPending ++ publication).foldlM (step M pm) (enc 0) = some (enc 8) ∧
    (acquire ++ retryFinal ++ publication).foldlM (step M pm) (enc 0) = some (enc 8) := by
  exact ⟨rfl, rfl⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_phase,
  ``exclusive_epoch,
  ``writer_has_both_locks,
  ``cannot_clean_unpublished,
  ``cannot_replace_pending,
  ``pending_cannot_start_fresh,
  ``replay_never_launches,
  ``interrupted_recovery,
  ``lockID_spec,
  ``lockRuntime_spec,
  ``bindWriter_spec,
  ``authorize_spec,
  ``admit_spec,
  ``prepare_spec,
  ``restoreFinal_spec,
  ``edit_spec,
  ``staging_spec,
  ``freeze_spec,
  ``replay_spec,
  ``submit_spec,
  ``finalize_spec,
  ``publish_spec,
  ``published_spec,
  ``clean_spec,
  ``unlock_spec,
  ``launch_spec,
  ``recover_spec,
  ``settle_spec]

end KanderFormal.Proofs.ClientReviewRuntime
