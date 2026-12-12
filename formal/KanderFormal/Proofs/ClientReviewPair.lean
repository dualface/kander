import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.ClientReviewPair

namespace KanderFormal.Proofs.ClientReviewPair

open KanderFormal KanderFormal.Machines.ClientReviewPair KanderFormal.Proofs.Scalar

abbrev M := clientReviewPairMachine

theorem wellTyped : M.wellTyped = true := by decide

def cert : SafetyCert M where
  Inv := M.StateConforms
  init := initial_conforms wellTyped
  step := fun _ _ _ _ h hs => step_preserves_conforms h hs

def enc (n : Nat) : State := [("phase", enumV n)]

theorem reachable_phase {pm : Params} {s : State} (h : Reachable M pm s) :
    ∃ n, s = enc n ∧ n < 12 := by
  obtain ⟨hn, hc⟩ := cert.reachable h
  match s, hn with
  | [(_, v)], hn =>
    simp [clientReviewPairMachine] at hn
    subst_vars
    obtain ⟨t, ht, hv⟩ := hc "phase" v (by simp [lookup])
    cases (rfl : M.fieldTy "phase" = some (.scalar (.enum "phase"))).symm.trans ht
    obtain ⟨n, rfl, hn⟩ := conforms_enum (rfl : M.enumSize "phase" = some 12) hv
    exact ⟨n, rfl, hn⟩

private theorem ct : M.ctorsOf "phase" = some phases := rfl
private theorem sz : M.enumSize "phase" = some 12 := rfl
private theorem ft : M.fieldTy "phase" = some (.scalar (.enum "phase")) := rfl

macro "runtime_simp" h:ident e:ident : tactic =>
  `(tactic| simp [step, $h:ident, $e:ident, edge, inPhase, ct, sz, ft, phases, enc, bindArgs,
    Ty.conforms, STy.conforms, eval, evalCmp, lookup, indexOf, enumV, boolV,
    boolAnd, boolOr, boolNot, evalAssigns, applyUpdates])

theorem start_spec (pm : Params) (n : Nat) (first second : Bool) :
    step M pm (enc n) ⟨"start", [boolV first, boolV second]⟩ =
      if (n = 0) ∧ ((!first) && (!second)) then some (enc 1) else none := by
  have hf : M.findEvent "start" = some startEvent := rfl
  cases first <;> cases second <;> runtime_simp hf startEvent

theorem both_spec (pm : Params) (n : Nat) (first second : Bool) :
    step M pm (enc n) ⟨"both", [boolV first, boolV second]⟩ =
      if (n = 0) ∧ (first && second) then some (enc 6) else none := by
  have hf : M.findEvent "both" = some bothEvent := rfl
  cases first <;> cases second <;> runtime_simp hf bothEvent

theorem loneFirst_spec (pm : Params) (n : Nat) (first second : Bool) :
    step M pm (enc n) ⟨"loneFirst", [boolV first, boolV second]⟩ =
      if (n = 0) ∧ (first && (!second)) then some (enc 7) else none := by
  have hf : M.findEvent "loneFirst" = some loneFirstEvent := rfl
  cases first <;> cases second <;> runtime_simp hf loneFirstEvent

theorem loneSecond_spec (pm : Params) (n : Nat) (first second : Bool) :
    step M pm (enc n) ⟨"loneSecond", [boolV first, boolV second]⟩ =
      if (n = 0) ∧ ((!first) && second) then some (enc 8) else none := by
  have hf : M.findEvent "loneSecond" = some loneSecondEvent := rfl
  cases first <;> cases second <;> runtime_simp hf loneSecondEvent

theorem authorizeFirst_spec (pm : Params) (n : Nat) (authorized : Bool) :
    step M pm (enc n) ⟨"authorizeFirst", [boolV authorized]⟩ =
      if (n = 1) ∧ authorized then some (enc 2) else none := by
  have hf : M.findEvent "authorizeFirst" = some authorizeFirstEvent := rfl
  cases authorized <;> runtime_simp hf authorizeFirstEvent

theorem authorizeSecond_spec (pm : Params) (n : Nat) (authorized : Bool) :
    step M pm (enc n) ⟨"authorizeSecond", [boolV authorized]⟩ =
      if (n = 2) ∧ authorized then some (enc 3) else none := by
  have hf : M.findEvent "authorizeSecond" = some authorizeSecondEvent := rfl
  cases authorized <;> runtime_simp hf authorizeSecondEvent

theorem prepareFirst_spec (pm : Params) (n : Nat) (fresh matching : Bool) :
    step M pm (enc n) ⟨"prepareFirst", [boolV fresh, boolV matching]⟩ =
      if (n = 3) ∧ (fresh && matching) then some (enc 4) else none := by
  have hf : M.findEvent "prepareFirst" = some prepareFirstEvent := rfl
  cases fresh <;> cases matching <;> runtime_simp hf prepareFirstEvent

theorem prepareSecond_spec (pm : Params) (n : Nat) (fresh matching : Bool) :
    step M pm (enc n) ⟨"prepareSecond", [boolV fresh, boolV matching]⟩ =
      if (n = 4) ∧ (fresh && matching) then some (enc 5) else none := by
  have hf : M.findEvent "prepareSecond" = some prepareSecondEvent := rfl
  cases fresh <;> cases matching <;> runtime_simp hf prepareSecondEvent

theorem launch_spec (pm : Params) (n : Nat) (bothReady : Bool) :
    step M pm (enc n) ⟨"launch", [boolV bothReady]⟩ =
      if (n = 5) ∧ bothReady then some (enc 10) else none := by
  have hf : M.findEvent "launch" = some launchEvent := rfl
  cases bothReady <;> runtime_simp hf launchEvent

theorem replay_spec (pm : Params) (n : Nat) (freshFirst freshSecond : Bool) :
    step M pm (enc n) ⟨"replay", [boolV freshFirst, boolV freshSecond]⟩ =
      if (n = 6) ∧ ((!freshFirst) && (!freshSecond)) then some (enc 11) else none := by
  have hf : M.findEvent "replay" = some replayEvent := rfl
  cases freshFirst <;> cases freshSecond <;> runtime_simp hf replayEvent

theorem recover_spec (pm : Params) (n : Nat) (matching unfinished unpublished independent : Bool) :
    step M pm (enc n) ⟨"recover", [boolV matching, boolV unfinished, boolV unpublished, boolV independent]⟩ =
      if (n = 4 ∨ n = 7 ∨ n = 8) ∧ (matching && (unfinished || (unpublished || independent))) then some (enc 9) else none := by
  have hf : M.findEvent "recover" = some recoverEvent := rfl
  cases matching <;> cases unfinished <;> cases unpublished <;> cases independent <;> runtime_simp hf recoverEvent

theorem retire_spec (pm : Params) (n : Nat) (fresh matching : Bool) :
    step M pm (enc n) ⟨"retire", [boolV fresh, boolV matching]⟩ =
      if (n = 9) ∧ ((!fresh) && matching) then some (enc 11) else none := by
  have hf : M.findEvent "retire" = some retireEvent := rfl
  cases fresh <;> cases matching <;> runtime_simp hf retireEvent


theorem launch_requires_both {pm : Params} {s t : State} (h : Reachable M pm s)
    {ready : Bool} (e : step M pm s ⟨"launch", [boolV ready]⟩ = some t) :
    s = enc 5 ∧ t = enc 10 ∧ ready := by
  obtain ⟨n, rfl, _⟩ := reachable_phase h
  rw [launch_spec] at e
  split at e <;> simp_all

theorem no_prepare_before_authority (pm : Params) (n : Nat) (hn : n < 3) (f m : Bool) :
    step M pm (enc n) ⟨"prepareFirst", [boolV f, boolV m]⟩ = none := by
  rw [prepareFirst_spec]; simp [Nat.ne_of_lt hn]

def retireLone : List Event :=
  [⟨"recover", [boolV true, boolV true, boolV false, boolV false]⟩,
   ⟨"retire", [boolV false, boolV true]⟩]

theorem one_sided_recovery (pm : Params) :
    retireLone.foldlM (step M pm) (enc 4) = some (enc 11) ∧
    retireLone.foldlM (step M pm) (enc 7) = some (enc 11) ∧
    retireLone.foldlM (step M pm) (enc 8) = some (enc 11) := by
  exact ⟨rfl, rfl, rfl⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_phase,
  ``launch_requires_both,
  ``no_prepare_before_authority,
  ``one_sided_recovery,
  ``start_spec,
  ``both_spec,
  ``loneFirst_spec,
  ``loneSecond_spec,
  ``authorizeFirst_spec,
  ``authorizeSecond_spec,
  ``prepareFirst_spec,
  ``prepareSecond_spec,
  ``launch_spec,
  ``replay_spec,
  ``recover_spec,
  ``retire_spec]

end KanderFormal.Proofs.ClientReviewPair
