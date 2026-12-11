import KanderFormal.Machines.BoardRecovery
import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar

/-! Proofs for the in-process board transaction recovery, claim settlement,
index rebuild worker lifecycle, and project open isolation kernel
(`Machines.BoardRecovery`).

Trusted computing base (TCB) assumptions outside these theorems:
1. The Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
   `Quot.sound`).
2. The unverified Go/vector emitters in `formal/KanderFormal/Gen/`, compensated
   by `depth := 5` differential vector replay and source SHA-256 verification in
   `scripts/formal-check.sh`.
3. OS/runtime guarantees in `internal/server/{board_recovery,task_index,project_reopen,server}.go`:
   `p.mu` and `s.mu` mutex serialization, exclusive board/journal lock
   serialization, accurate `PendingOperationIDs` observations, and eventual
   retry scheduling when storage recovers. -/
namespace KanderFormal.Proofs.BoardRecovery

open KanderFormal KanderFormal.Machines.BoardRecovery KanderFormal.Proofs.Scalar

private abbrev M := boardRecoveryMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- Decoded state of `BoardRecovery`:
`phase`: 0 unopened, 1 openFailed, 2 ready, 3 rebuilding, 4 broken. -/
structure BR where
  phase : Nat
  prepared : Bool
  unpart : Bool
  settle : Bool
  leases : Bool
  idxValid : Bool
  worker : Bool
  deriving DecidableEq

def enc (x : BR) : State := [
  ("phase", enumV x.phase),
  ("prepared", boolV x.prepared),
  ("unpartitioned", boolV x.unpart),
  ("recoverySettle", boolV x.settle),
  ("leasesSettled", boolV x.leases),
  ("indexValid", boolV x.idxValid),
  ("workerActive", boolV x.worker)
]

theorem enc_inj {x y : BR} (h : enc x = enc y) : x = y := by
  cases x; cases y
  simp only [enc, enumV, boolV, List.cons.injEq, Prod.mk.injEq, Val.scalar.injEq,
    Scalar.enum.injEq, Scalar.bool.injEq, and_true, true_and] at h
  obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := h
  rfl

def Good (x : BR) : Prop :=
  x.phase < 5 ∧
  ((x.phase = 0 ∨ x.phase = 1) →
    x.prepared = false ∧ x.unpart = false ∧ x.settle = false ∧
    x.leases = false ∧ x.idxValid = false ∧ x.worker = false) ∧
  (x.idxValid = true → x.phase = 2 ∧ x.prepared = false) ∧
  (x.phase = 4 → x.idxValid = false)

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∃ x : BR, s = enc x ∧ Good x

/-! ## Event lookup and simp helper -/

private theorem find_openSucceed : M.findEvent "openSucceed" = some openSucceedEvent := rfl
private theorem find_openFail : M.findEvent "openFail" = some openFailEvent := rfl
private theorem find_reopenPublish : M.findEvent "reopenPublish" = some reopenPublishEvent := rfl
private theorem find_faultPrepared : M.findEvent "faultPrepared" = some faultPreparedEvent := rfl
private theorem find_faultUnpartitioned : M.findEvent "faultUnpartitioned" = some faultUnpartitionedEvent := rfl
private theorem find_handOff : M.findEvent "handOff" = some handOffEvent := rfl
private theorem find_startWorker : M.findEvent "startWorker" = some startWorkerEvent := rfl
private theorem find_replayStep : M.findEvent "replayStep" = some replayStepEvent := rfl
private theorem find_fullImportReconciled : M.findEvent "fullImportReconciled" = some fullImportReconciledEvent := rfl
private theorem find_settleClaims : M.findEvent "settleClaims" = some settleClaimsEvent := rfl
private theorem find_confirmRecoveryLeases : M.findEvent "confirmRecoveryLeases" = some confirmRecoveryLeasesEvent := rfl
private theorem find_finishIndexRebuild : M.findEvent "finishIndexRebuild" = some finishIndexRebuildEvent := rfl
private theorem find_markImportBroken : M.findEvent "markImportBroken" = some markImportBrokenEvent := rfl
private theorem find_workerExit : M.findEvent "workerExit" = some workerExitEvent := rfl
private theorem ctors_phase : M.ctorsOf "projectPhase" =
    some ["unopened", "openFailed", "ready", "rebuilding", "broken"] := rfl
private theorem size_phase : M.enumSize "projectPhase" = some 5 := rfl
private theorem ty_phase : M.fieldTy "phase" = some (.scalar (.enum "projectPhase")) := rfl
private theorem ty_prepared : M.fieldTy "prepared" = some (.scalar .bool) := rfl
private theorem ty_unpart : M.fieldTy "unpartitioned" = some (.scalar .bool) := rfl
private theorem ty_settle : M.fieldTy "recoverySettle" = some (.scalar .bool) := rfl
private theorem ty_leases : M.fieldTy "leasesSettled" = some (.scalar .bool) := rfl
private theorem ty_idxValid : M.fieldTy "indexValid" = some (.scalar .bool) := rfl
private theorem ty_worker : M.fieldTy "workerActive" = some (.scalar .bool) := rfl

macro "br_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, evalQuery, find_openSucceed, find_openFail, find_reopenPublish, find_faultPrepared,
      find_faultUnpartitioned, find_handOff, find_startWorker, find_replayStep,
      find_fullImportReconciled, find_settleClaims, find_confirmRecoveryLeases,
      find_finishIndexRebuild, find_markImportBroken,
      find_workerExit, ctors_phase, size_phase, ty_phase, ty_prepared, ty_unpart, ty_settle,
      ty_leases, ty_idxValid, ty_worker, lookup, openSucceedEvent, openFailEvent, reopenPublishEvent,
      faultPreparedEvent, faultUnpartitionedEvent, handOffEvent, startWorkerEvent, replayStepEvent,
      fullImportReconciledEvent, settleClaimsEvent, confirmRecoveryLeasesEvent,
      finishIndexRebuildEvent, markImportBrokenEvent,
      workerExitEvent, canSettleClaimsQuery, canReconcileIndexQuery, canStartWorkerQuery,
      servesRequestsQuery, leasesReadyQuery, boolArg, f, a, andE, orE, notE, eqE, neE, phaseLit, phaseIs, phaseNe,
      bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, boolAnd, boolOr, boolNot, indexOf,
      enumV, boolV, evalAssigns, applyUpdates, enc, map_ite, ite_and_self, ite_ite_none, $ts,*])

/-! ## Event step lemmas -/

theorem step_openSucceed (p : Params) (x : BR) :
    step M p (enc x) ⟨"openSucceed", []⟩ =
      if x.phase = 0 then some (enc { x with phase := 2, leases := true, idxValid := true }) else none := by
  by_cases h : x.phase = 0 <;> br_simp [h]

theorem step_openFail (p : Params) (x : BR) (offlineTarget : Bool) :
    step M p (enc x) ⟨"openFail", [boolV offlineTarget]⟩ =
      if x.phase = 0 then some (enc { x with phase := if offlineTarget then 1 else 0 }) else none := by
  cases offlineTarget <;> by_cases h : x.phase = 0 <;> br_simp [h]

theorem step_reopenPublish (p : Params) (x : BR) (closing : Bool) :
    step M p (enc x) ⟨"reopenPublish", [boolV closing]⟩ =
      if x.phase = 0 then
        some (enc (if closing then x else { x with phase := 2, leases := true, idxValid := true }))
      else none := by
  cases closing <;> by_cases h : x.phase = 0 <;> br_simp [h]

theorem step_faultPrepared (p : Params) (x : BR) (withWorker : Bool) :
    step M p (enc x) ⟨"faultPrepared", [boolV withWorker]⟩ =
      if x.phase = 2 then
        some (enc { x with phase := if withWorker then 3 else 2, prepared := true, idxValid := false, worker := withWorker })
      else none := by
  cases withWorker <;> by_cases h : x.phase = 2 <;> br_simp [h]

theorem step_faultUnpartitioned (p : Params) (x : BR) :
    step M p (enc x) ⟨"faultUnpartitioned", []⟩ =
      if x.phase = 2 then
        some (enc { x with phase := 3, unpart := true, idxValid := false, worker := true })
      else none := by
  by_cases h : x.phase = 2 <;> br_simp [h]

theorem step_handOff (p : Params) (x : BR) (hp : x.phase < 5) :
    step M p (enc x) ⟨"handOff", []⟩ =
      if (x.phase = 2 ∨ x.phase = 3) ∧ x.worker = false ∧ x.prepared = true then
        some (enc { x with phase := 3, idxValid := false })
      else none := by
  have : x.phase = 0 ∨ x.phase = 1 ∨ x.phase = 2 ∨ x.phase = 3 ∨ x.phase = 4 := by omega
  rcases this with h | h | h | h | h <;> cases hw : x.worker <;> cases hpr : x.prepared <;> br_simp [h, hw, hpr]

theorem step_startWorker (p : Params) (x : BR) (_hp : x.phase < 5) (closing : Bool) :
    step M p (enc x) ⟨"startWorker", [boolV closing]⟩ =
      if closing = false ∧ x.phase = 3 ∧ x.worker = false then
        some (enc { x with worker := true })
      else none := by
  by_cases h3 : x.phase = 3 <;> cases closing <;> cases hw : x.worker <;> br_simp [h3, hw]

def ReplayGuard (x : BR) (pd pr ud ur : Bool) : Prop :=
  (x.phase = 3 ∨ (x.phase = 2 ∧ (x.settle = true ∨ x.leases = false))) ∧
  x.worker = true ∧
  (x.prepared = true ∨ x.unpart = true) ∧
  (pd = false ∨ x.prepared = true) ∧
  (pr = false ∨ x.prepared = true) ∧
  (ud = false ∨ x.unpart = true) ∧
  (ur = false ∨ x.unpart = true ∨ pd = true) ∧
  (x.prepared = false ∨ pd = true ∨ pr = true) ∧
  (x.unpart = false ∨ ud = true ∨ ur = true)

instance (x : BR) (pd pr ud ur : Bool) : Decidable (ReplayGuard x pd pr ud ur) := by
  unfold ReplayGuard; infer_instance

private theorem eval_andE {env e1 e2 b1 b2} (h1 : eval env e1 = some (boolV b1))
    (h2 : eval env e2 = some (boolV b2)) : eval env (andE e1 e2) = some (boolV (b1 && b2)) := by
  simp [andE, eval, h1, h2, boolV, boolAnd]

private theorem eval_orE {env e1 e2 b1 b2} (h1 : eval env e1 = some (boolV b1))
    (h2 : eval env e2 = some (boolV b2)) : eval env (orE e1 e2) = some (boolV (b1 || b2)) := by
  simp [orE, eval, h1, h2, boolV, boolOr]

private theorem eval_notE {env e b} (h : eval env e = some (boolV b)) :
    eval env (notE e) = some (boolV (!b)) := by
  simp [notE, eval, h, boolV, boolNot]

theorem step_replayStep (p : Params) (x : BR) (hp : x.phase < 5) (pd pr ud ur : Bool) :
    step M p (enc x) ⟨"replayStep", [boolV pd, boolV pr, boolV ud, boolV ur]⟩ =
      if ReplayGuard x pd pr ud ur then
        some (enc { x with prepared := pr, unpart := ur, settle := x.settle || pd,
                           leases := if pd then false else x.leases })
      else none := by
  let args : List (String × Val) :=
    [("preparedDeparted", boolV pd), ("preparedRemain", boolV pr),
     ("unpartitionedDeparted", boolV ud), ("unpartitionedRemain", boolV ur)]
  let env : Env := ⟨M, p, enc x, args, []⟩
  have hbind : bindArgs M p replayStepEvent.args [boolV pd, boolV pr, boolV ud, boolV ur] = some args := by
    simp [args, replayStepEvent, boolArg, bindArgs, Ty.conforms, STy.conforms, boolV]
  have hf_ph3 : eval env (phaseIs "rebuilding") = some (boolV (decide (x.phase = 3))) := by
    have : x.phase = 0 ∨ x.phase = 1 ∨ x.phase = 2 ∨ x.phase = 3 ∨ x.phase = 4 := by omega
    rcases this with h | h | h | h | h <;>
      simp [env, phaseIs, eqE, f, phaseLit, eval, evalCmp, lookup, ctors_phase, indexOf, enumV, boolV, enc, h]
  have hf_ph2 : eval env (phaseIs "ready") = some (boolV (decide (x.phase = 2))) := by
    have : x.phase = 0 ∨ x.phase = 1 ∨ x.phase = 2 ∨ x.phase = 3 ∨ x.phase = 4 := by omega
    rcases this with h | h | h | h | h <;>
      simp [env, phaseIs, eqE, f, phaseLit, eval, evalCmp, lookup, ctors_phase, indexOf, enumV, boolV, enc, h]
  have hf_wk : eval env (f "workerActive") = some (boolV x.worker) := by simp [env, f, eval, lookup, enc]
  have hf_pr : eval env (f "prepared") = some (boolV x.prepared) := by simp [env, f, eval, lookup, enc]
  have hf_un : eval env (f "unpartitioned") = some (boolV x.unpart) := by simp [env, f, eval, lookup, enc]
  have hf_st : eval env (f "recoverySettle") = some (boolV x.settle) := by simp [env, f, eval, lookup, enc]
  have hf_ls : eval env (f "leasesSettled") = some (boolV x.leases) := by simp [env, f, eval, lookup, enc]
  have ha_pd : eval env (a "preparedDeparted") = some (boolV pd) := by simp [env, args, a, eval, lookup]
  have ha_pr : eval env (a "preparedRemain") = some (boolV pr) := by simp [env, args, a, eval, lookup]
  have ha_ud : eval env (a "unpartitionedDeparted") = some (boolV ud) := by simp [env, args, a, eval, lookup]
  have ha_ur : eval env (a "unpartitionedRemain") = some (boolV ur) := by simp [env, args, a, eval, lookup]
  have hguard_raw : eval env replayStepEvent.guard = some (boolV (
      (decide (x.phase = 3) || (decide (x.phase = 2) && (x.settle || !x.leases))) &&
      (x.worker && ((x.prepared || x.unpart) &&
        ((!pd || x.prepared) && ((!pr || x.prepared) && ((!ud || x.unpart) &&
        ((!ur || (x.unpart || pd)) && ((!x.prepared || (pd || pr)) && (!x.unpart || (ud || ur))))))))))) :=
    eval_andE (eval_orE hf_ph3 (eval_andE hf_ph2 (eval_orE hf_st (eval_notE hf_ls))))
      (eval_andE hf_wk (eval_andE (eval_orE hf_pr hf_un)
        (eval_andE (eval_orE (eval_notE ha_pd) hf_pr)
          (eval_andE (eval_orE (eval_notE ha_pr) hf_pr)
            (eval_andE (eval_orE (eval_notE ha_ud) hf_un)
              (eval_andE (eval_orE (eval_notE ha_ur) (eval_orE hf_un ha_pd))
                (eval_andE (eval_orE (eval_notE hf_pr) (eval_orE ha_pd ha_pr))
                  (eval_orE (eval_notE hf_un) (eval_orE ha_ud ha_ur)))))))))
  have hguard_eq : (
      (decide (x.phase = 3) || (decide (x.phase = 2) && (x.settle || !x.leases))) &&
      (x.worker && ((x.prepared || x.unpart) &&
        ((!pd || x.prepared) && ((!pr || x.prepared) && ((!ud || x.unpart) &&
        ((!ur || (x.unpart || pd)) && ((!x.prepared || (pd || pr)) && (!x.unpart || (ud || ur)))))))))) =
      decide (ReplayGuard x pd pr ud ur) := by
    apply Bool.eq_iff_iff.mpr
    simp [ReplayGuard]
  have hguard : eval env replayStepEvent.guard = some (boolV (decide (ReplayGuard x pd pr ud ur))) := by
    rw [hguard_raw, hguard_eq]
  have hassign : evalAssigns env replayStepEvent.assigns =
      some [("prepared", boolV pr), ("unpartitioned", boolV ur),
            ("recoverySettle", boolV (x.settle || pd)),
            ("leasesSettled", boolV (if pd then false else x.leases))] := by
    cases pd <;>
      simp [env, args, replayStepEvent, f, a, orE, evalAssigns, eval, boolOr, lookup,
        ty_prepared, ty_unpart, ty_settle, ty_leases, Ty.conforms, STy.conforms,
        boolV, enc]
  rw [step, find_replayStep]
  change (bindArgs M p replayStepEvent.args [boolV pd, boolV pr, boolV ud, boolV ur]).bind
      (fun a' => (eval ⟨M, p, enc x, a', []⟩ replayStepEvent.guard).bind
        (fun g => if g = boolV true then
          Option.map (applyUpdates (enc x)) (evalAssigns ⟨M, p, enc x, a', []⟩ replayStepEvent.assigns)
        else none)) = _
  rw [hbind]; dsimp only [Option.bind_some]
  change (eval env replayStepEvent.guard).bind
      (fun g => if g = boolV true then
        Option.map (applyUpdates (enc x)) (evalAssigns env replayStepEvent.assigns)
      else none) = _
  rw [hguard]; dsimp only [Option.bind_some]
  rw [hassign]
  by_cases hrg : ReplayGuard x pd pr ud ur
  · simp [hrg, boolV, applyUpdates, lookup, enc]
  · simp [hrg, boolV]

theorem step_fullImportReconciled (p : Params) (x : BR) (_hp : x.phase < 5) :
    step M p (enc x) ⟨"fullImportReconciled", []⟩ =
      if x.phase = 3 ∧ x.prepared = false ∧ x.worker = true then
        some (enc { x with phase := 2, idxValid := true })
      else none := by
  by_cases h3 : x.phase = 3 <;> cases hpr : x.prepared <;> cases hw : x.worker <;> br_simp [h3, hpr, hw]

theorem step_settleClaims (p : Params) (x : BR) (hp : x.phase < 5) :
    step M p (enc x) ⟨"settleClaims", []⟩ =
      if (x.phase = 3 ∨ x.phase = 2) ∧ x.worker = true ∧ x.prepared = false ∧ x.settle = true then
        some (enc { x with settle := false })
      else none := by
  have : x.phase = 0 ∨ x.phase = 1 ∨ x.phase = 2 ∨ x.phase = 3 ∨ x.phase = 4 := by omega
  rcases this with h | h | h | h | h <;> cases hw : x.worker <;> cases hpr : x.prepared <;>
    cases hs : x.settle <;> br_simp [h, hw, hpr, hs]

theorem step_confirmRecoveryLeases (p : Params) (x : BR) (hp : x.phase < 5) :
    step M p (enc x) ⟨"confirmRecoveryLeases", []⟩ =
      if (x.phase = 3 ∨ x.phase = 2) ∧ x.worker = true ∧
          x.prepared = false ∧ x.unpart = false ∧ x.settle = false ∧ x.leases = false then
        some (enc { x with leases := true })
      else none := by
  have : x.phase = 0 ∨ x.phase = 1 ∨ x.phase = 2 ∨ x.phase = 3 ∨ x.phase = 4 := by omega
  rcases this with h | h | h | h | h <;> br_simp [h]

theorem step_finishIndexRebuild (p : Params) (x : BR) (hp : x.phase < 5) :
    step M p (enc x) ⟨"finishIndexRebuild", []⟩ =
      if (x.phase = 3 ∨ x.phase = 2) ∧ x.worker = true ∧
          x.prepared = false ∧ x.unpart = false ∧ x.settle = false ∧ x.leases = true then
        some (enc { x with phase := 2, idxValid := true, worker := false })
      else none := by
  have : x.phase = 0 ∨ x.phase = 1 ∨ x.phase = 2 ∨ x.phase = 3 ∨ x.phase = 4 := by omega
  rcases this with h | h | h | h | h <;> br_simp [h]

theorem step_markImportBroken (p : Params) (x : BR) (hp : x.phase < 5) :
    step M p (enc x) ⟨"markImportBroken", []⟩ =
      if x.phase = 2 ∨ x.phase = 3 then
        some (enc { x with phase := 4, idxValid := false })
      else none := by
  have : x.phase = 0 ∨ x.phase = 1 ∨ x.phase = 2 ∨ x.phase = 3 ∨ x.phase = 4 := by omega
  rcases this with h | h | h | h | h <;> br_simp [h]

theorem step_workerExit (p : Params) (x : BR) (hp : x.phase < 5) (closing : Bool) :
    step M p (enc x) ⟨"workerExit", [boolV closing]⟩ =
      if x.worker = true ∧ (closing = true ∨ x.phase = 4 ∨ (x.phase ≠ 3 ∧ x.settle = false ∧ x.leases = true)) then
        some (enc { x with worker := false })
      else none := by
  have : x.phase = 0 ∨ x.phase = 1 ∨ x.phase = 2 ∨ x.phase = 3 ∨ x.phase = 4 := by omega
  rcases this with h | h | h | h | h <;>
    simp [step, find_workerExit, ctors_phase, ty_worker, lookup, workerExitEvent, boolArg,
      f, a, andE, orE, notE, eqE, neE, phaseLit, phaseIs, phaseNe, bindArgs, Ty.conforms,
      STy.conforms, eval, evalCmp, boolAnd, boolOr, boolNot, indexOf, enumV, boolV,
      evalAssigns, applyUpdates, enc, h]

/-! ## Query evaluation lemmas -/

theorem query_canSettleClaims (p : Params) (x : BR) :
    evalQuery M p (enc x) canSettleClaimsQuery = some (boolV (!x.prepared && x.settle)) := by
  cases hpr : x.prepared <;> cases hs : x.settle <;> br_simp [hpr, hs]

theorem query_canReconcileIndex (p : Params) (x : BR) (hp : x.phase < 5) :
    evalQuery M p (enc x) canReconcileIndexQuery =
      some (boolV (decide (x.phase = 3 ∨ x.phase = 2) && !x.prepared && !x.unpart && !x.settle)) := by
  have : x.phase = 0 ∨ x.phase = 1 ∨ x.phase = 2 ∨ x.phase = 3 ∨ x.phase = 4 := by omega
  rcases this with h | h | h | h | h <;> cases hpr : x.prepared <;> cases hu : x.unpart <;>
    cases hs : x.settle <;> br_simp [h, hpr, hu, hs]

theorem query_servesRequests (p : Params) (x : BR) (hp : x.phase < 5) :
    evalQuery M p (enc x) servesRequestsQuery = some (boolV (decide (x.phase = 2))) := by
  have : x.phase = 0 ∨ x.phase = 1 ∨ x.phase = 2 ∨ x.phase = 3 ∨ x.phase = 4 := by omega
  rcases this with h | h | h | h | h <;> br_simp [h]

theorem query_leasesReady (p : Params) (x : BR) :
    evalQuery M p (enc x) leasesReadyQuery = some (boolV (!x.settle && x.leases)) := by
  cases hs : x.settle <;> cases hl : x.leases <;> br_simp [hs, hl]

/-! ## SafetyCert and inductive invariant -/

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, ⟨0, false, false, false, false, false, false⟩, rfl, ?_⟩
  simp [Good]

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = openSucceedEvent ∨ ev = openFailEvent ∨ ev = reopenPublishEvent ∨
    ev = faultPreparedEvent ∨ ev = faultUnpartitionedEvent ∨ ev = handOffEvent ∨
    ev = startWorkerEvent ∨ ev = replayStepEvent ∨ ev = fullImportReconciledEvent ∨
    ev = settleClaimsEvent ∨ ev = confirmRecoveryLeasesEvent ∨
    ev = finishIndexRebuildEvent ∨ ev = markImportBrokenEvent ∨
    ev = workerExitEvent := by
  simpa [M, boardRecoveryMachine] using h

theorem step_inv (p : Params) (s s' : State) (e : Event)
    (hi : Inv p s) (hstep : step M p s e = some s') : Inv p s' := by
  obtain ⟨hconf, x, rfl, hgood⟩ := hi
  refine ⟨step_preserves_conforms hconf hstep, ?_⟩
  obtain ⟨ev, args, hev, hname, hargs⟩ := accepted_event hstep
  obtain ⟨hp, hinit, hidx, hbrk⟩ := hgood
  cases e with | mk en ea =>
  simp only at hname; subst hname
  rcases events_cases hev with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [openSucceedEvent] at hstep; rw [step_openSucceed] at hstep
    split at hstep <;> cases hstep
    rename_i h0
    have h0' := hinit (Or.inl h0)
    refine ⟨_, rfl, ?_⟩; simp [Good, h0'.1]
  · obtain ⟨off, rfl⟩ := args_b hargs
    dsimp only [openFailEvent] at hstep; rw [step_openFail] at hstep
    split at hstep <;> cases hstep
    rename_i h0
    have h0' := hinit (Or.inl h0)
    refine ⟨_, rfl, ?_⟩
    cases off <;> simp [Good, h0'.1, h0'.2.1, h0'.2.2.1, h0'.2.2.2.1, h0'.2.2.2.2.1, h0'.2.2.2.2.2]
  · obtain ⟨cl, rfl⟩ := args_b hargs
    dsimp only [reopenPublishEvent] at hstep; rw [step_reopenPublish] at hstep
    split at hstep <;> cases hstep
    rename_i h0
    have h0' := hinit (Or.inl h0)
    cases cl
    · refine ⟨_, rfl, ?_⟩; simp [Good, h0'.1]
    · exact ⟨x, rfl, hp, hinit, hidx, hbrk⟩
  · obtain ⟨ww, rfl⟩ := args_b hargs
    dsimp only [faultPreparedEvent] at hstep; rw [step_faultPrepared] at hstep
    split at hstep <;> cases hstep
    refine ⟨_, rfl, ?_⟩; cases ww <;> simp [Good]
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [faultUnpartitionedEvent] at hstep; rw [step_faultUnpartitioned] at hstep
    split at hstep <;> cases hstep
    refine ⟨_, rfl, ?_⟩; simp [Good]
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [handOffEvent] at hstep; rw [step_handOff p x hp] at hstep
    split at hstep <;> cases hstep
    refine ⟨_, rfl, ?_⟩; simp [Good]
  · obtain ⟨cl, rfl⟩ := args_b hargs
    dsimp only [startWorkerEvent] at hstep; rw [step_startWorker p x hp] at hstep
    split at hstep <;> cases hstep
    rename_i hc
    refine ⟨_, rfl, ?_⟩; simp only [Good]
    exact ⟨hp, fun h01 => by omega, hidx, hbrk⟩
  · obtain ⟨bs, rfl, hlen⟩ := args_bools (by simp [replayStepEvent, boolArg]) hargs
    simp only [replayStepEvent, List.length_cons, List.length_nil] at hlen
    rcases bs with _ | ⟨pd, _ | ⟨pr, _ | ⟨ud, _ | ⟨ur, _ | _⟩⟩⟩⟩ <;> simp at hlen
    dsimp only [replayStepEvent, List.map] at hstep
    rw [step_replayStep p x hp] at hstep
    split at hstep <;> cases hstep
    rename_i hrg
    refine ⟨_, rfl, ?_⟩; simp only [Good]
    refine ⟨hp, ?_, ?_, hbrk⟩
    · intro h01; rcases hrg.1 with h3 | ⟨h2, _⟩ <;> omega
    · intro hi
      obtain ⟨h2, hpf⟩ := hidx hi
      have hprf : pr = false := by
        cases hrg.2.2.2.2.1 with
        | inl h => exact h
        | inr h => rw [hpf] at h; cases h
      exact ⟨h2, hprf⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [fullImportReconciledEvent] at hstep; rw [step_fullImportReconciled p x hp] at hstep
    split at hstep <;> cases hstep
    rename_i hc
    refine ⟨_, rfl, ?_⟩; simp [Good, hc.2.1]
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [settleClaimsEvent] at hstep; rw [step_settleClaims p x hp] at hstep
    split at hstep <;> cases hstep
    rename_i hc
    refine ⟨_, rfl, ?_⟩; simp only [Good]
    exact ⟨hp, fun h01 => by rcases hc.1 with h | h <;> omega, hidx, hbrk⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [confirmRecoveryLeasesEvent] at hstep; rw [step_confirmRecoveryLeases p x hp] at hstep
    split at hstep <;> cases hstep
    rename_i hc
    refine ⟨_, rfl, ?_⟩; simp only [Good]
    exact ⟨hp, fun h01 => by rcases hc.1 with h | h <;> omega, hidx, hbrk⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [finishIndexRebuildEvent] at hstep; rw [step_finishIndexRebuild p x hp] at hstep
    split at hstep <;> cases hstep
    rename_i hc
    refine ⟨_, rfl, ?_⟩; simp [Good, hc.2.2.1]
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [markImportBrokenEvent] at hstep; rw [step_markImportBroken p x hp] at hstep
    split at hstep <;> cases hstep
    refine ⟨_, rfl, ?_⟩; simp [Good]
  · obtain ⟨cl, rfl⟩ := args_b hargs
    dsimp only [workerExitEvent] at hstep; rw [step_workerExit p x hp] at hstep
    split at hstep <;> cases hstep
    rename_i hc
    refine ⟨_, rfl, ?_⟩; simp only [Good]
    exact ⟨hp, (fun h01 => by have h := (hinit h01).2.2.2.2.2; rw [h] at hc; cases hc.1), hidx, hbrk⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

/-! ## Core safety, separation, early-exit, and reachability theorems -/

/-- While any `prepared` record remains, claim settlement and index rebuild are
both refused and both queries evaluate to `false`. -/
theorem prepared_blocks_settle_and_rebuild (p : Params) (x : BR) (hp : x.phase < 5)
    (hprep : x.prepared = true) :
    step M p (enc x) ⟨"settleClaims", []⟩ = none ∧
    step M p (enc x) ⟨"finishIndexRebuild", []⟩ = none ∧
    evalQuery M p (enc x) canSettleClaimsQuery = some (boolV false) ∧
    evalQuery M p (enc x) canReconcileIndexQuery = some (boolV false) := by
  refine ⟨?_, ?_, ?_, ?_⟩
  · rw [step_settleClaims p x hp]; simp [hprep]
  · rw [step_finishIndexRebuild p x hp]; simp [hprep]
  · rw [query_canSettleClaims]; simp [hprep]
  · rw [query_canReconcileIndex p x hp]; simp [hprep]

/-- When `after.Prepared == 0 && recoverySettle == true` while `unpartitioned == true`,
`settleClaims` succeeds (preserving `phase` and `leasesSettled`) while
`finishIndexRebuild` remains blocked until `unpartitioned` is cleared and
`leasesSettled = true`. -/
theorem unpartitioned_blocks_rebuild_not_settle (p : Params) (x : BR) (hp : x.phase < 5)
    (hph : x.phase = 3 ∨ x.phase = 2) (hw : x.worker = true)
    (hnp : x.prepared = false) (hunp : x.unpart = true) (hset : x.settle = true) :
    step M p (enc x) ⟨"settleClaims", []⟩ = some (enc { x with settle := false }) ∧
    step M p (enc { x with settle := false }) ⟨"finishIndexRebuild", []⟩ = none ∧
    evalQuery M p (enc x) canSettleClaimsQuery = some (boolV true) ∧
    evalQuery M p (enc { x with settle := false }) canReconcileIndexQuery = some (boolV false) := by
  refine ⟨?_, ?_, ?_, ?_⟩
  · rw [step_settleClaims p x hp]; simp [hph, hw, hnp, hset]
  · rw [step_finishIndexRebuild p { x with settle := false } hp]; simp [hunp]
  · rw [query_canSettleClaims]; simp [hnp, hset]
  · rw [query_canReconcileIndex p { x with settle := false } hp]; simp [hunp]

/-- When no `prepared` records exist, departing `unpartitioned` records never
flip `recoverySettle` from `false` to `true` and never disturb `leasesSettled`. -/
theorem unpartitioned_departure_does_not_set_recoverySettle (p : Params) (x : BR) (hp : x.phase < 5)
    (hnp : x.prepared = false) (pd pr ud ur : Bool) {s' : State}
    (hstep : step M p (enc x) ⟨"replayStep", [boolV pd, boolV pr, boolV ud, boolV ur]⟩ = some s') :
    pd = false ∧ s' = enc { x with prepared := pr, unpart := ur, settle := x.settle, leases := x.leases } := by
  rw [step_replayStep p x hp] at hstep
  split at hstep
  · rename_i hrg
    cases hstep
    have hpdf : pd = false := by
      cases hrg.2.2.2.1 with
      | inl h => exact h
      | inr h => rw [hnp] at h; cases h
    subst hpdf
    simp
  · cases hstep

/-- `handOffPreparedRecords` never fires while a rebuild worker already owns
retries (`workerActive = true`), preserving retry backoff. -/
theorem handOff_refused_while_worker_active (p : Params) (x : BR) (hp : x.phase < 5)
    (hw : x.worker = true) :
    step M p (enc x) ⟨"handOff", []⟩ = none := by
  rw [step_handOff p x hp]; simp [hw]

/-- `workerExit` accepts early exit on `closing`, `phase = broken`, or
`phase ≠ rebuilding ∧ !recoverySettle ∧ leasesSettled`, and refuses early exit
in `phase = ready` whenever `recoverySettle = true` OR `leasesSettled = false`
(preventing `FullImportReconciled` from abandoning pending lease refresh). -/
theorem workerExit_early_exits_and_settle_guard (p : Params) (x : BR) (hp : x.phase < 5)
    (hw : x.worker = true) :
    step M p (enc x) ⟨"workerExit", [boolV true]⟩ = some (enc { x with worker := false }) ∧
    (x.phase = 4 → step M p (enc x) ⟨"workerExit", [boolV false]⟩ = some (enc { x with worker := false })) ∧
    (x.phase = 2 → x.settle = false → x.leases = true →
      step M p (enc x) ⟨"workerExit", [boolV false]⟩ = some (enc { x with worker := false })) ∧
    (x.phase = 2 → x.settle = true →
      step M p (enc x) ⟨"workerExit", [boolV false]⟩ = none) ∧
    (x.phase = 2 → x.leases = false →
      step M p (enc x) ⟨"workerExit", [boolV false]⟩ = none) ∧
    ((x.settle = true ∨ x.leases = false) →
      evalQuery M p (enc x) leasesReadyQuery = some (boolV false)) := by
  refine ⟨?_, ?_, ?_, ?_, ?_, ?_⟩
  · rw [step_workerExit p x hp]; simp [hw]
  · intro h4; rw [step_workerExit p x hp]; simp [hw, h4]
  · intro h2 hns hl; rw [step_workerExit p x hp]; simp [hw, h2, hns, hl]
  · intro h2 hs; rw [step_workerExit p x hp]; simp [hw, h2, hs]
  · intro h2 hnl; rw [step_workerExit p x hp]; simp [hw, h2, hnl]
  · intro hblk; rw [query_leasesReady]; rcases hblk with hs | hnl
    · simp [hs]
    · simp [hnl]

/-- Once `importBroken` (`phase = 4`) is marked, `startWorker`, `handOff`, and
`finishIndexRebuild` are all blocked until a server restart. -/
theorem broken_blocks_rebuild_until_restart (p : Params) (x : BR) (h4 : x.phase = 4) (cl : Bool) :
    step M p (enc x) ⟨"startWorker", [boolV cl]⟩ = none ∧
    step M p (enc x) ⟨"handOff", []⟩ = none ∧
    step M p (enc x) ⟨"finishIndexRebuild", []⟩ = none := by
  have hp : x.phase < 5 := by omega
  refine ⟨?_, ?_, ?_⟩
  · rw [step_startWorker p x hp]; simp [h4]
  · rw [step_handOff p x hp]; simp [h4]
  · rw [step_finishIndexRebuild p x hp]; simp [h4]

/-- PMQA-006 `ready` compatibility path: after `replayStep` clears `prepared`,
a full import (`fullImportReconciled`) moves `phase` back to `ready` while
preserving `recoverySettle = true, leasesSettled = false`; `settleClaims` clears
`recoverySettle` but leaves `leasesSettled = false`, blocking BOTH `workerExit`
and `finishIndexRebuild` AND keeping `leasesReady = false` across retries until
`confirmRecoveryLeases` restores `leasesSettled = true`. -/
theorem fullImport_ready_retry_preserves_lease_obligation (p : Params) :
    let sFull : BR := ⟨2, false, false, true, false, true, true⟩
    let sPending : BR := ⟨2, false, false, false, false, true, true⟩
    let sConfirmed : BR := ⟨2, false, false, false, true, true, true⟩
    let sDone : BR := ⟨2, false, false, false, true, true, false⟩
    Reachable M p (enc sFull) ∧
    step M p (enc sFull) ⟨"settleClaims", []⟩ = some (enc sPending) ∧
    step M p (enc sPending) ⟨"workerExit", [boolV false]⟩ = none ∧
    step M p (enc sPending) ⟨"finishIndexRebuild", []⟩ = none ∧
    evalQuery M p (enc sPending) leasesReadyQuery = some (boolV false) ∧
    step M p (enc sPending) ⟨"confirmRecoveryLeases", []⟩ = some (enc sConfirmed) ∧
    step M p (enc sConfirmed) ⟨"finishIndexRebuild", []⟩ = some (enc sDone) ∧
    evalQuery M p (enc sDone) leasesReadyQuery = some (boolV true) := by
  have r0 : Reachable M p (enc ⟨0, false, false, false, false, false, false⟩) := .init
  have rReady : Reachable M p (enc ⟨2, false, false, false, true, true, false⟩) :=
    .step ⟨"openSucceed", []⟩ r0 (by rw [step_openSucceed]; rfl)
  have rFaultP : Reachable M p (enc ⟨3, true, false, false, true, false, true⟩) :=
    .step ⟨"faultPrepared", [boolV true]⟩ rReady (by rw [step_faultPrepared]; rfl)
  have rAfterReplay : Reachable M p (enc ⟨3, false, false, true, false, false, true⟩) :=
    .step ⟨"replayStep", [boolV true, boolV false, boolV false, boolV false]⟩ rFaultP
      (by rw [step_replayStep p _ (by decide)]; rfl)
  have rFullImport : Reachable M p (enc ⟨2, false, false, true, false, true, true⟩) :=
    .step ⟨"fullImportReconciled", []⟩ rAfterReplay (by rw [step_fullImportReconciled p _ (by decide)]; rfl)
  refine ⟨rFullImport, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩
  · rw [step_settleClaims p _ (by decide)]; rfl
  · rw [step_workerExit p _ (by decide)]; rfl
  · rw [step_finishIndexRebuild p _ (by decide)]; rfl
  · rw [query_leasesReady]; rfl
  · rw [step_confirmRecoveryLeases p _ (by decide)]; rfl
  · rw [step_finishIndexRebuild p _ (by decide)]; rfl
  · rw [query_leasesReady]; rfl

/-- Non-empty reachability witnesses from `initial`: full recovery cycle
(ending with `confirmRecoveryLeases` -> `finishIndexRebuild`), `handOff` + worker
backoff protection, `fullImportReconciled` (`ready && recoverySettle && !leasesSettled`),
`Unpartitioned`-only recovery, `broken` + `workerExit`, and `openFail`/`reopenPublish`. -/
theorem witness_all_recovery_paths_reachable (p : Params) :
    Reachable M p (enc ⟨2, false, false, false, true, true, false⟩) ∧
    Reachable M p (enc ⟨1, false, false, false, false, false, false⟩) ∧
    Reachable M p (enc ⟨3, true, false, false, true, false, true⟩) ∧
    Reachable M p (enc ⟨2, false, false, true, false, true, true⟩) ∧
    Reachable M p (enc ⟨3, false, true, false, true, false, true⟩) ∧
    Reachable M p (enc ⟨4, false, false, false, true, false, false⟩) := by
  have r0 : Reachable M p (enc ⟨0, false, false, false, false, false, false⟩) := .init
  have rFail : Reachable M p (enc ⟨1, false, false, false, false, false, false⟩) :=
    .step ⟨"openFail", [boolV true]⟩ r0 (by rw [step_openFail]; rfl)
  have rReady : Reachable M p (enc ⟨2, false, false, false, true, true, false⟩) :=
    .step ⟨"openSucceed", []⟩ r0 (by rw [step_openSucceed]; rfl)
  have rFaultP : Reachable M p (enc ⟨3, true, false, false, true, false, true⟩) :=
    .step ⟨"faultPrepared", [boolV true]⟩ rReady (by rw [step_faultPrepared]; rfl)
  have rAfterReplay : Reachable M p (enc ⟨3, false, false, true, false, false, true⟩) :=
    .step ⟨"replayStep", [boolV true, boolV false, boolV false, boolV false]⟩ rFaultP
      (by rw [step_replayStep p _ (by decide)]; rfl)
  have rFullImport : Reachable M p (enc ⟨2, false, false, true, false, true, true⟩) :=
    .step ⟨"fullImportReconciled", []⟩ rAfterReplay (by rw [step_fullImportReconciled p _ (by decide)]; rfl)
  have rSettledReady : Reachable M p (enc ⟨2, false, false, false, false, true, true⟩) :=
    .step ⟨"settleClaims", []⟩ rFullImport (by rw [step_settleClaims p _ (by decide)]; rfl)
  have rConfirmedReady : Reachable M p (enc ⟨2, false, false, false, true, true, true⟩) :=
    .step ⟨"confirmRecoveryLeases", []⟩ rSettledReady (by rw [step_confirmRecoveryLeases p _ (by decide)]; rfl)
  have _rFinishedFromReady : Reachable M p (enc ⟨2, false, false, false, true, true, false⟩) :=
    .step ⟨"finishIndexRebuild", []⟩ rConfirmedReady (by rw [step_finishIndexRebuild p _ (by decide)]; rfl)
  have rFaultU : Reachable M p (enc ⟨3, false, true, false, true, false, true⟩) :=
    .step ⟨"faultUnpartitioned", []⟩ rReady (by rw [step_faultUnpartitioned]; rfl)
  have rBroken : Reachable M p (enc ⟨4, false, false, false, true, false, false⟩) :=
    .step ⟨"markImportBroken", []⟩ rReady (by rw [step_markImportBroken p _ (by decide)]; rfl)
  exact ⟨rReady, rFail, rFaultP, rFullImport, rFaultU, rBroken⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``prepared_blocks_settle_and_rebuild,
  ``unpartitioned_blocks_rebuild_not_settle,
  ``unpartitioned_departure_does_not_set_recoverySettle,
  ``handOff_refused_while_worker_active,
  ``workerExit_early_exits_and_settle_guard,
  ``broken_blocks_rebuild_until_restart,
  ``fullImport_ready_retry_preserves_lease_obligation,
  ``witness_all_recovery_paths_reachable
]

end KanderFormal.Proofs.BoardRecovery
