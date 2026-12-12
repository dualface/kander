import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.WorkerSchedule

namespace KanderFormal.Proofs.WorkerSchedule

open KanderFormal KanderFormal.Machines.WorkerSchedule

abbrev M := workerScheduleMachine

theorem wellTyped : M.wellTyped = true := by decide

def cert : SafetyCert M where
  Inv := M.StateConforms
  init := initial_conforms wellTyped
  step := fun _ _ _ _ h hs => step_preserves_conforms h hs

theorem reachable_inv {pm : Params} {s : State} (h : Reachable M pm s) :
    M.StateConforms pm s := cert.reachable h

def enc (n : Nat) : State := [("delay", natV n)]

private theorem ft : M.fieldTy "delay" = some (.scalar (.nat "limit")) := rfl

macro "schedule_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, gate, ft, flag, duration, a, enc, bindArgs, Ty.conforms,
    STy.conforms, eval, evalCmp, lookup, natV, boolV, boolAnd, boolOr, boolNot,
    natAdd, evalAssigns, applyUpdates, $ts,*])

theorem startLoop_spec (pm : Params) (n : Nat) (enabled running : Bool) :
    step M pm (enc n) ⟨"startLoop", [boolV enabled, boolV running]⟩ =
      if enabled && !running then some (enc n) else none := by
  have hf : M.findEvent "startLoop" = some startLoop := rfl
  cases enabled <;> cases running <;> schedule_simp [hf, startLoop]

theorem reclaim_spec (pm : Params) (n : Nat) (terminal cancelled : Bool) :
    step M pm (enc n) ⟨"reclaim", [boolV terminal, boolV cancelled]⟩ =
      if terminal && !cancelled then some (enc n) else none := by
  have hf : M.findEvent "reclaim" = some reclaim := rfl
  cases terminal <;> cases cancelled <;> schedule_simp [hf, reclaim]

theorem quietWait_spec (pm : Params) (n : Nat) (executor unconfirmed : Bool) :
    step M pm (enc n) ⟨"quietWait", [boolV executor, boolV unconfirmed]⟩ =
      if executor && !unconfirmed then some (enc n) else none := by
  have hf : M.findEvent "quietWait" = some quietWait := rfl
  cases executor <;> cases unconfirmed <;> schedule_simp [hf, quietWait]

theorem endLease_spec (pm : Params) (n : Nat) (integration stopped : Bool) :
    step M pm (enc n) ⟨"endLease", [boolV integration, boolV stopped]⟩ =
      if integration && stopped then some (enc n) else none := by
  have hf : M.findEvent "endLease" = some endLease := rfl
  cases integration <;> cases stopped <;> schedule_simp [hf, endLease]

theorem enterOutage_spec (pm : Params) (n : Nat) (observed allTransport : Bool) :
    step M pm (enc n) ⟨"enterOutage", [boolV observed, boolV allTransport]⟩ =
      if observed && allTransport then some (enc n) else none := by
  have hf : M.findEvent "enterOutage" = some enterOutage := rfl
  cases observed <;> cases allTransport <;> schedule_simp [hf, enterOutage]

theorem allowRenewal_spec (pm : Params) (n : Nat) (failedHere due selected : Bool) :
    step M pm (enc n) ⟨"allowRenewal", [boolV failedHere, boolV due, boolV selected]⟩ =
      if !failedHere || (due && !selected) then some (enc n) else none := by
  have hf : M.findEvent "allowRenewal" = some allowRenewal := rfl
  cases failedHere <;> cases due <;> cases selected <;> schedule_simp [hf, allowRenewal]

theorem moveProbe_spec (pm : Params) (n : Nat) (entering probeFailed : Bool) :
    step M pm (enc n) ⟨"moveProbe", [boolV entering, boolV probeFailed]⟩ =
      if entering || probeFailed then some (enc n) else none := by
  have hf : M.findEvent "moveProbe" = some moveProbe := rfl
  cases entering <;> cases probeFailed <;> schedule_simp [hf, moveProbe]

theorem clearMarks_spec (pm : Params) (n : Nat) (renewing marked : Bool) :
    step M pm (enc n) ⟨"clearMarks", [boolV renewing, boolV marked]⟩ =
      if !renewing && !marked then some (enc n) else none := by
  have hf : M.findEvent "clearMarks" = some clearMarks := rfl
  cases renewing <;> cases marked <;> schedule_simp [hf, clearMarks]

theorem admitCard_spec (pm : Params) (n elapsed timeout budget : Nat) (cancelled : Bool)
    (he : elapsed ≤ pm "limit") (ht : timeout ≤ pm "limit") (hb : budget ≤ pm "limit") :
    step M pm (enc n) ⟨"admitCard", [boolV cancelled, natV elapsed, natV timeout, natV budget]⟩ =
      if cancelled = false ∧ elapsed + timeout ≤ budget then some (enc n) else none := by
  have hf : M.findEvent "admitCard" = some admitCard := rfl
  cases cancelled <;> schedule_simp [hf, admitCard, he, ht, hb]

def nextDelay (n first cap : Nat) (pastTTL : Bool) :=
  if pastTTL then min (if n = 0 then first else n + n) cap else 0

theorem backoff_spec (pm : Params) (n first cap : Nat) (pastTTL : Bool)
    (hf : first ≤ pm "limit") (hc : cap ≤ pm "limit") :
    step M pm (enc n) ⟨"backoff", [boolV pastTTL, natV first, natV cap]⟩ =
      some (enc (nextDelay n first cap pastTTL)) := by
  have h : M.findEvent "backoff" = some backoff := rfl
  cases pastTTL with
  | false => schedule_simp [h, backoff, hf, hc, nextDelay]
  | true =>
    by_cases hn : n = 0
    · subst n
      by_cases hfc : first ≤ cap
      · schedule_simp [h, backoff, hf, hc, nextDelay, hfc, Nat.min_def]
      · schedule_simp [h, backoff, hf, hc, nextDelay, hfc, Nat.min_def]
    · by_cases hnc : n + n ≤ cap
      · have hlim := Nat.le_trans hnc hc
        schedule_simp [h, backoff, hf, hc, nextDelay, hn, hnc, hlim, Nat.min_def]
      · schedule_simp [h, backoff, hf, hc, nextDelay, hn, hnc, Nat.min_def]

theorem capped_after_ttl (n first cap : Nat) :
    nextDelay n first cap true ≤ cap := by
  exact Nat.min_le_right _ _

theorem failed_probe_unique (pm : Params) (n : Nat) (due : Bool) :
    step M pm (enc n) ⟨"allowRenewal", [boolV true, boolV due, boolV true]⟩ = none := by
  rw [allowRenewal_spec]; cases due <;> rfl

theorem nonterminal_never_reclaimed (pm : Params) (n : Nat) (cancelled : Bool) :
    step M pm (enc n) ⟨"reclaim", [boolV false, boolV cancelled]⟩ = none := by
  rw [reclaim_spec]; rfl

def audited : List Lean.Name := [
  ``wellTyped, ``reachable_inv, ``admitCard_spec, ``backoff_spec, ``capped_after_ttl,
  ``failed_probe_unique, ``nonterminal_never_reclaimed,
  ``startLoop_spec, ``reclaim_spec, ``quietWait_spec, ``endLease_spec, ``enterOutage_spec, ``allowRenewal_spec, ``moveProbe_spec, ``clearMarks_spec]

end KanderFormal.Proofs.WorkerSchedule
