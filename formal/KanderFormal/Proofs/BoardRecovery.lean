import KanderFormal.Machines.BoardRecovery
import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar

namespace KanderFormal.Proofs.BoardRecovery

open KanderFormal KanderFormal.Machines.BoardRecovery KanderFormal.Proofs.Scalar

private abbrev M := boardRecoveryMachine

theorem wellTyped : M.wellTyped = true := by decide

structure BR where
  phase : Nat
  deriving DecidableEq

def enc (x : BR) : State := [("phase", enumV x.phase)]

theorem enc_inj {x y : BR} (h : enc x = enc y) : x = y := by
  cases x; cases y
  simp only [enc, enumV, List.cons.injEq, Prod.mk.injEq, Val.scalar.injEq, Scalar.enum.injEq, and_true, true_and] at h
  subst h; rfl

def Good (x : BR) : Prop := x.phase < 3

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∃ x : BR, s = enc x ∧ Good x

private theorem find_openSucceed : M.findEvent "openSucceed" = some openSucceedEvent := rfl
private theorem find_openFail : M.findEvent "openFail" = some openFailEvent := rfl
private theorem find_reopenPublish : M.findEvent "reopenPublish" = some reopenPublishEvent := rfl
private theorem ctors_phase : M.ctorsOf "projectPhase" = some ["unopened", "openFailed", "ready"] := rfl
private theorem size_phase : M.enumSize "projectPhase" = some 3 := rfl
private theorem ty_phase : M.fieldTy "phase" = some (.scalar (.enum "projectPhase")) := rfl

macro "br_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, evalQuery, find_openSucceed, find_openFail, find_reopenPublish,
      ctors_phase, size_phase, ty_phase, lookup, openSucceedEvent, openFailEvent, reopenPublishEvent,
      servesRequestsQuery, boolArg, phaseLit, phaseIs, bindArgs, Ty.conforms, STy.conforms,
      eval, evalCmp, indexOf, enumV, boolV, evalAssigns, applyUpdates, enc, map_ite, $ts,*])

theorem step_openSucceed (p : Params) (x : BR) :
    step M p (enc x) ⟨"openSucceed", []⟩ =
      if x.phase = 0 then some (enc ⟨2⟩) else none := by
  by_cases h : x.phase = 0 <;> br_simp [h]

theorem step_openFail (p : Params) (x : BR) (offlineTarget : Bool) :
    step M p (enc x) ⟨"openFail", [boolV offlineTarget]⟩ =
      if x.phase = 0 then some (enc ⟨if offlineTarget then 1 else 0⟩) else none := by
  cases offlineTarget <;> by_cases h : x.phase = 0 <;> br_simp [h]

theorem step_reopenPublish (p : Params) (x : BR) (closing : Bool) :
    step M p (enc x) ⟨"reopenPublish", [boolV closing]⟩ =
      if x.phase = 0 then some (enc (if closing then x else ⟨2⟩)) else none := by
  cases closing <;> by_cases h : x.phase = 0 <;> br_simp [h]

theorem query_servesRequests (p : Params) (x : BR) (hp : x.phase < 3) :
    evalQuery M p (enc x) servesRequestsQuery = some (boolV (decide (x.phase = 2))) := by
  have : x.phase = 0 ∨ x.phase = 1 ∨ x.phase = 2 := by omega
  rcases this with h | h | h <;> br_simp [h]

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, ⟨0⟩, rfl, by simp [Good]⟩

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = openSucceedEvent ∨ ev = openFailEvent ∨ ev = reopenPublishEvent := by
  simpa [M, boardRecoveryMachine] using h

theorem step_inv (p : Params) (s s' : State) (e : Event)
    (hi : Inv p s) (hstep : step M p s e = some s') : Inv p s' := by
  obtain ⟨hconf, x, rfl, hgood⟩ := hi
  refine ⟨step_preserves_conforms hconf hstep, ?_⟩
  obtain ⟨ev, args, hev, hname, hargs⟩ := accepted_event hstep
  cases e with | mk en ea =>
  simp only at hname; subst hname
  rcases events_cases hev with rfl | rfl | rfl
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [openSucceedEvent] at hstep; rw [step_openSucceed] at hstep
    split at hstep <;> cases hstep
    exact ⟨⟨2⟩, rfl, by simp [Good]⟩
  · obtain ⟨off, rfl⟩ := args_b hargs
    dsimp only [openFailEvent] at hstep; rw [step_openFail] at hstep
    split at hstep <;> cases hstep
    cases off <;> exact ⟨_, rfl, by simp [Good]⟩
  · obtain ⟨cl, rfl⟩ := args_b hargs
    dsimp only [reopenPublishEvent] at hstep; rw [step_reopenPublish] at hstep
    split at hstep <;> cases hstep
    cases cl
    · exact ⟨⟨2⟩, rfl, by simp [Good]⟩
    · exact ⟨x, rfl, hgood⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

theorem openFail_offline_blocks_reopen (p : Params) (cl : Bool) :
    step M p (enc ⟨0⟩) ⟨"openFail", [boolV true]⟩ = some (enc ⟨1⟩) ∧
    step M p (enc ⟨1⟩) ⟨"openSucceed", []⟩ = none ∧
    step M p (enc ⟨1⟩) ⟨"openFail", [boolV cl]⟩ = none ∧
    step M p (enc ⟨1⟩) ⟨"reopenPublish", [boolV cl]⟩ = none ∧
    evalQuery M p (enc ⟨1⟩) servesRequestsQuery = some (boolV false) := by
  refine ⟨by rw [step_openFail]; rfl, by rw [step_openSucceed]; rfl,
    by rw [step_openFail]; rfl, by rw [step_reopenPublish]; rfl,
    by rw [query_servesRequests p ⟨1⟩ (by decide)]; rfl⟩

theorem openFail_online_isolates_and_reopens (p : Params) :
    step M p (enc ⟨0⟩) ⟨"openFail", [boolV false]⟩ = some (enc ⟨0⟩) ∧
    evalQuery M p (enc ⟨0⟩) servesRequestsQuery = some (boolV false) ∧
    step M p (enc ⟨0⟩) ⟨"reopenPublish", [boolV true]⟩ = some (enc ⟨0⟩) ∧
    step M p (enc ⟨0⟩) ⟨"reopenPublish", [boolV false]⟩ = some (enc ⟨2⟩) ∧
    evalQuery M p (enc ⟨2⟩) servesRequestsQuery = some (boolV true) := by
  refine ⟨by rw [step_openFail]; rfl, by rw [query_servesRequests p ⟨0⟩ (by decide)]; rfl,
    by rw [step_reopenPublish]; rfl, by rw [step_reopenPublish]; rfl,
    by rw [query_servesRequests p ⟨2⟩ (by decide)]; rfl⟩

theorem ready_is_terminal (p : Params) (b : Bool) :
    evalQuery M p (enc ⟨2⟩) servesRequestsQuery = some (boolV true) ∧
    step M p (enc ⟨2⟩) ⟨"openSucceed", []⟩ = none ∧
    step M p (enc ⟨2⟩) ⟨"openFail", [boolV b]⟩ = none ∧
    step M p (enc ⟨2⟩) ⟨"reopenPublish", [boolV b]⟩ = none := by
  refine ⟨by rw [query_servesRequests p ⟨2⟩ (by decide)]; rfl,
    by rw [step_openSucceed]; rfl, by rw [step_openFail]; rfl, by rw [step_reopenPublish]; rfl⟩

theorem witness_all_phases_reachable (p : Params) :
    Reachable M p (enc ⟨0⟩) ∧ Reachable M p (enc ⟨1⟩) ∧ Reachable M p (enc ⟨2⟩) := by
  have r0 : Reachable M p (enc ⟨0⟩) := .init
  have r1 : Reachable M p (enc ⟨1⟩) := .step ⟨"openFail", [boolV true]⟩ r0 (by rw [step_openFail]; rfl)
  have r2 : Reachable M p (enc ⟨2⟩) := .step ⟨"openSucceed", []⟩ r0 (by rw [step_openSucceed]; rfl)
  exact ⟨r0, r1, r2⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``openFail_offline_blocks_reopen,
  ``openFail_online_isolates_and_reopens,
  ``ready_is_terminal,
  ``witness_all_phases_reachable
]

end KanderFormal.Proofs.BoardRecovery
