import KanderFormal.Proofs.ServerReceiptModel

/-! Step evaluation lemmas (post-run, crash/recovery, replay, observation) and
accepted-event enumeration for `Machines.ServerReceipt`. -/
namespace KanderFormal.Proofs.ServerReceipt

open KanderFormal KanderFormal.Machines.ServerReceipt KanderFormal.Proofs.Scalar

theorem step_otherScopeWrite (p : Params) (x : RS) :
    step M p (enc x) ⟨"otherScopeWrite", []⟩ =
    if x.otherScopeWrites + 1 ≤ p "maxOps" then
      some (enc { x with otherScopeWrites := x.otherScopeWrites + 1 })
    else none := by
  by_cases ho : x.otherScopeWrites + 1 ≤ p "maxOps"
  · simp only [ho, ↓reduceIte]
    rw [step, findEvent_otherScopeWrite]
    simp [otherScopeWriteEvent, bindArgs, tt, incNat, f, eval, lookup, natAdd, natV, boolV, evalAssigns,
      fieldTy_otherScopeWrites, Ty.conforms, STy.conforms, applyUpdates, enc, ho]
  · simp only [ho, ↓reduceIte]
    rw [step, findEvent_otherScopeWrite]
    simp [otherScopeWriteEvent, bindArgs, tt, incNat, f, eval, lookup, natAdd, natV, boolV, evalAssigns,
      fieldTy_otherScopeWrites, Ty.conforms, STy.conforms, enc, ho]

theorem step_stageTxCommit (p : Params) (x : RS) (hb : Bounds p x)
    (committedMatch isConfirm200 published : Bool) :
    step M p (enc x) ⟨"stageTxCommit", [boolV committedMatch, boolV isConfirm200, boolV published]⟩ =
    if x.phase = 6 ∧ x.lastAction = 14 ∧ x.hasPreparedServiceTx = false ∧ x.committedDone = false ∧
        (committedMatch && !x.domainCommitted = true → x.commitCount + 1 ≤ p "maxOps") then
      some (enc (nextStageTxCommit x committedMatch isConfirm200 published))
    else none := by
  by_cases hg : x.phase = 6 ∧ x.lastAction = 14 ∧ x.hasPreparedServiceTx = false ∧ x.committedDone = false
  · let env : Env := ⟨M, p, enc x, [
      ("committedMatch", boolV committedMatch),
      ("isConfirm200", boolV isConfirm200),
      ("published", boolV published)], []⟩
    have hgu : eval env stageTxCommitEvent.guard = some (boolV true) := by
      simp only [stageTxCommitEvent, phaseIs, actIs, eqEnum, f, env]
      rw [eval_and_bool (eval_eq_enum (by rfl) (by rfl))
        (eval_and_bool (eval_eq_enum (by rfl) (by rfl))
          (eval_and_bool (eval_not_bool (by rfl)) (eval_not_bool (by rfl))))]
      simp [hg.1, hg.2.1, hg.2.2.1, hg.2.2.2]
    have h0 : eval env (.enumLit "slotStatus" "done") = some (enumV 2) := rfl
    have htt : eval env tt = some (boolV true) := rfl
    have ha1 : eval env (a "committedMatch") = some (boolV committedMatch) := rfl
    have ha2 : eval env (a "isConfirm200") = some (boolV isConfirm200) := rfl
    have ha3 : eval env (a "published") = some (boolV published) := rfl
    have h1 : eval env (.ite (a "committedMatch") tt (f "domainCommitted")) =
        some (boolV (nextStageTxCommit x committedMatch isConfirm200 published).domainCommitted) :=
      eval_ite_bool (by rfl) (by rfl) (by rfl)
    have h2 : eval env (.ite (andE (a "committedMatch") (notE (f "domainCommitted"))) (incNat "commitCount") (f "commitCount")) =
        some (natV (nextStageTxCommit x committedMatch isConfirm200 published).commitCount) :=
      eval_ite_nat (eval_and_bool (by rfl) (eval_not_bool (by rfl))) (eval_add_nat (by rfl) (by rfl)) (by rfl)
    by_cases hcc : (committedMatch && !x.domainCommitted = true → x.commitCount + 1 ≤ p "maxOps")
    · have hcond : x.phase = 6 ∧ x.lastAction = 14 ∧ x.hasPreparedServiceTx = false ∧ x.committedDone = false ∧
          (committedMatch && !x.domainCommitted = true → x.commitCount + 1 ≤ p "maxOps") :=
        ⟨hg.1, hg.2.1, hg.2.2.1, hg.2.2.2, hcc⟩
      rw [ite_eq_left_of_eq_true _ _ (eq_true hcond)]
      have hcc' : (nextStageTxCommit x committedMatch isConfirm200 published).commitCount ≤ p "maxOps" := by
        dsimp [nextStageTxCommit]; split
        · rename_i hc; exact hcc hc
        · exact hb.commits
      rw [step, findEvent_stageTxCommit]
      simp only [stageTxCommitEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        boolV, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env stageTxCommitEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env stageTxCommitEvent.assigns) else none) = _
      rw [hgu]
      simp only [Option.bind_some, ↓reduceIte, stageTxCommitEvent, evalAssigns, h0, htt, ha1, ha2, ha3, h1, h2]
      dsimp only [env]
      have h23 : 2 < 3 := by omega
      simp only [fieldTy_slotStatus, fieldTy_committedDone, fieldTy_committedMatch,
        fieldTy_slotOpDigestMatch, fieldTy_slotIsConfirm200, fieldTy_confirmPublished,
        fieldTy_domainCommitted, fieldTy_commitCount,
        Ty.conforms, STy.conforms, enumSize_slotStatus, enumV, boolV, natV,
        h23, hcc', decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
      rfl
    · have hnot : ¬(x.phase = 6 ∧ x.lastAction = 14 ∧ x.hasPreparedServiceTx = false ∧ x.committedDone = false ∧
          (committedMatch && !x.domainCommitted = true → x.commitCount + 1 ≤ p "maxOps")) := fun h => hcc h.2.2.2.2
      simp only [hnot, ↓reduceIte]
      have hcc' : ¬((nextStageTxCommit x committedMatch isConfirm200 published).commitCount ≤ p "maxOps") := by
        dsimp [nextStageTxCommit]; split
        · rename_i hc; intro hle; exact hcc (fun _ => hle)
        · rename_i hc; exact absurd (fun h => absurd h hc) hcc
      rw [step, findEvent_stageTxCommit]
      simp only [stageTxCommitEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        boolV, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env stageTxCommitEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env stageTxCommitEvent.assigns) else none) = none
      rw [hgu]
      simp only [Option.bind_some, ↓reduceIte, stageTxCommitEvent, evalAssigns, h0, htt, ha1, ha2, ha3, h1, h2]
      dsimp only [env]
      simp only [fieldTy_slotStatus, fieldTy_committedDone, fieldTy_committedMatch,
        fieldTy_slotOpDigestMatch, fieldTy_slotIsConfirm200, fieldTy_confirmPublished,
        fieldTy_domainCommitted, fieldTy_commitCount,
        Ty.conforms, STy.conforms, enumSize_slotStatus, enumV, boolV, natV,
        hcc', decide_false, Option.bind_some, Option.map_some, ↓reduceIte]
      rfl
  · have hnot : ¬(x.phase = 6 ∧ x.lastAction = 14 ∧ x.hasPreparedServiceTx = false ∧ x.committedDone = false ∧
        (committedMatch && !x.domainCommitted = true → x.commitCount + 1 ≤ p "maxOps")) := fun h => hg ⟨h.1, h.2.1, h.2.2.1, h.2.2.2.1⟩
    simp only [hnot, ↓reduceIte]
    let env : Env := ⟨M, p, enc x, [
      ("committedMatch", boolV committedMatch),
      ("isConfirm200", boolV isConfirm200),
      ("published", boolV published)], []⟩
    have hgu : eval env stageTxCommitEvent.guard = some (boolV false) := by
      simp only [stageTxCommitEvent, phaseIs, actIs, eqEnum, f, env]
      rw [eval_and_bool (eval_eq_enum (by rfl) (by rfl))
        (eval_and_bool (eval_eq_enum (by rfl) (by rfl))
          (eval_and_bool (eval_not_bool (by rfl)) (eval_not_bool (by rfl))))]
      have hbf : ((x.phase == 6) && ((x.lastAction == 14) && (!x.hasPreparedServiceTx && !x.committedDone))) = false := by
        cases h1 : (x.phase == 6) <;> cases h2 : (x.lastAction == 14) <;>
          cases h3 : x.hasPreparedServiceTx <;> cases h4 : x.committedDone <;> simp_all
      rw [hbf]
    rw [step, findEvent_stageTxCommit]
    simp only [stageTxCommitEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      boolV, Option.bind_some, Option.map_some, ↓reduceIte]
    change (eval env stageTxCommitEvent.guard).bind _ = none
    rw [hgu]; rfl

theorem step_crashInRunning (p : Params) (x : RS) (hb : Bounds p x)
    (domainApplied stagedPrepared isConfirm200 : Bool) :
    step M p (enc x) ⟨"crashInRunning", [boolV domainApplied, boolV stagedPrepared, boolV isConfirm200]⟩ =
    if x.phase = 6 ∧ !(domainApplied && stagedPrepared) = true ∧
        ((!x.committedDone && (x.lastAction == 14) && domainApplied && !x.domainCommitted) = true →
          x.commitCount + 1 ≤ p "maxOps") then
      some (enc (nextCrashInRunning x domainApplied stagedPrepared isConfirm200))
    else none := by
  by_cases hg : x.phase = 6 ∧ !(domainApplied && stagedPrepared) = true
  · let env : Env := ⟨M, p, enc x, [
      ("domainApplied", boolV domainApplied),
      ("stagedPrepared", boolV stagedPrepared),
      ("isConfirm200", boolV isConfirm200)], []⟩
    have hgu : eval env crashInRunningEvent.guard = some (boolV true) := by
      simp only [crashInRunningEvent, phaseIs, eqEnum, f, a, env]
      rw [eval_and_bool (eval_eq_enum (by rfl) (by rfl)) (eval_not_bool (eval_and_bool (by rfl) (by rfl)))]
      have hbt : ((x.phase == 6) && !(domainApplied && stagedPrepared)) = true := by
        cases domainApplied <;> cases stagedPrepared <;> simp_all
      rw [hbt]
    have hph0 : eval env (phaseLit "idle") = some (enumV 0) := rfl
    have hact0 : eval env (actLit "none") = some (enumV 0) := rfl
    have hprep : eval env (andE (notE (f "committedDone")) (andE (actIs "runDomain") (a "stagedPrepared"))) =
        some (boolV (!x.committedDone && (x.lastAction == 14) && stagedPrepared)) := by
      rw [Bool.and_assoc]
      exact eval_and_bool (eval_not_bool (by rfl)) (eval_and_bool (eval_eq_enum (by rfl) (by rfl)) (by rfl))
    have happ : eval env (andE (notE (f "committedDone")) (andE (actIs "runDomain") (a "domainApplied"))) =
        some (boolV (!x.committedDone && (x.lastAction == 14) && domainApplied)) := by
      rw [Bool.and_assoc]
      exact eval_and_bool (eval_not_bool (by rfl)) (eval_and_bool (eval_eq_enum (by rfl) (by rfl)) (by rfl))
    have hccg : eval env (andE (notE (f "committedDone"))
        (andE (actIs "runDomain") (andE (a "domainApplied") (notE (f "domainCommitted"))))) =
        some (boolV (!x.committedDone && (x.lastAction == 14) && domainApplied && !x.domainCommitted)) := by
      rw [Bool.and_assoc, Bool.and_assoc]
      exact eval_and_bool (eval_not_bool (by rfl))
        (eval_and_bool (eval_eq_enum (by rfl) (by rfl)) (eval_and_bool (by rfl) (eval_not_bool (by rfl))))
    have h1 : eval env (.ite (andE (notE (f "committedDone")) (andE (actIs "runDomain") (a "stagedPrepared")))
        tt (f "hasPreparedServiceTx")) =
        some (boolV (nextCrashInRunning x domainApplied stagedPrepared isConfirm200).hasPreparedServiceTx) :=
      eval_ite_bool hprep (by rfl) (by rfl)
    have h2 : eval env (.ite (andE (notE (f "committedDone")) (andE (actIs "runDomain") (a "stagedPrepared")))
        (a "isConfirm200") (f "slotIsConfirm200")) =
        some (boolV (nextCrashInRunning x domainApplied stagedPrepared isConfirm200).slotIsConfirm200) :=
      eval_ite_bool hprep (by rfl) (by rfl)
    have h3 : eval env (.ite (andE (notE (f "committedDone")) (andE (actIs "runDomain") (a "stagedPrepared")))
        (notE (a "isConfirm200")) (f "confirmPublished")) =
        some (boolV (nextCrashInRunning x domainApplied stagedPrepared isConfirm200).confirmPublished) :=
      eval_ite_bool hprep (eval_not_bool (by rfl)) (by rfl)
    have h4 : eval env (.ite (andE (notE (f "committedDone")) (andE (actIs "runDomain") (a "domainApplied")))
        tt (f "domainCommitted")) =
        some (boolV (nextCrashInRunning x domainApplied stagedPrepared isConfirm200).domainCommitted) :=
      eval_ite_bool happ (by rfl) (by rfl)
    have h5 : eval env (.ite (andE (notE (f "committedDone"))
        (andE (actIs "runDomain") (andE (a "domainApplied") (notE (f "domainCommitted")))))
        (incNat "commitCount") (f "commitCount")) =
        some (natV (nextCrashInRunning x domainApplied stagedPrepared isConfirm200).commitCount) :=
      eval_ite_nat hccg (eval_add_nat (by rfl) (by rfl)) (by rfl)
    by_cases hcc : ((!x.committedDone && (x.lastAction == 14) && domainApplied && !x.domainCommitted) = true →
        x.commitCount + 1 ≤ p "maxOps")
    · have hcond : x.phase = 6 ∧ !(domainApplied && stagedPrepared) = true ∧
          ((!x.committedDone && (x.lastAction == 14) && domainApplied && !x.domainCommitted) = true →
            x.commitCount + 1 ≤ p "maxOps") := ⟨hg.1, hg.2, hcc⟩
      rw [ite_eq_left_of_eq_true _ _ (eq_true hcond)]
      have hcc' : (nextCrashInRunning x domainApplied stagedPrepared isConfirm200).commitCount ≤ p "maxOps" := by
        dsimp [nextCrashInRunning]; split
        · rename_i hc; exact hcc hc
        · exact hb.commits
      rw [step, findEvent_crashInRunning]
      simp only [crashInRunningEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        boolV, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env crashInRunningEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env crashInRunningEvent.assigns) else none) = _
      rw [hgu]
      simp only [Option.bind_some, ↓reduceIte, crashInRunningEvent, evalAssigns, hph0, hact0, h1, h2, h3, h4, h5]
      dsimp only [env]
      have h07 : 0 < 7 := by omega
      have h017 : 0 < 17 := by omega
      simp only [fieldTy_phase, fieldTy_lastAction, fieldTy_hasPreparedServiceTx,
        fieldTy_slotIsConfirm200, fieldTy_confirmPublished, fieldTy_domainCommitted, fieldTy_commitCount,
        Ty.conforms, STy.conforms, enumSize_phase, enumSize_action,
        enumV, boolV, natV, h07, h017, hcc', decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
      rfl
    · have hnot : ¬(x.phase = 6 ∧ !(domainApplied && stagedPrepared) = true ∧
          ((!x.committedDone && (x.lastAction == 14) && domainApplied && !x.domainCommitted) = true →
            x.commitCount + 1 ≤ p "maxOps")) := fun h => hcc h.2.2
      simp only [hnot, ↓reduceIte]
      have hcc' : ¬((nextCrashInRunning x domainApplied stagedPrepared isConfirm200).commitCount ≤ p "maxOps") := by
        dsimp [nextCrashInRunning]; split
        · rename_i hc; intro hle; exact hcc (fun _ => hle)
        · rename_i hc; exact absurd (fun h => absurd h hc) hcc
      rw [step, findEvent_crashInRunning]
      simp only [crashInRunningEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        boolV, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env crashInRunningEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env crashInRunningEvent.assigns) else none) = none
      rw [hgu]
      simp only [Option.bind_some, ↓reduceIte, crashInRunningEvent, evalAssigns, hph0, hact0, h1, h2, h3, h4, h5]
      dsimp only [env]
      simp only [fieldTy_phase, fieldTy_lastAction, fieldTy_hasPreparedServiceTx,
        fieldTy_slotIsConfirm200, fieldTy_confirmPublished, fieldTy_domainCommitted, fieldTy_commitCount,
        Ty.conforms, STy.conforms, enumSize_phase, enumSize_action,
        enumV, boolV, natV, hcc', decide_false, Option.bind_some, Option.map_some, ↓reduceIte]
      rfl
  · have hnot : ¬(x.phase = 6 ∧ !(domainApplied && stagedPrepared) = true ∧
        ((!x.committedDone && (x.lastAction == 14) && domainApplied && !x.domainCommitted) = true →
          x.commitCount + 1 ≤ p "maxOps")) := fun h => hg ⟨h.1, h.2.1⟩
    simp only [hnot, ↓reduceIte]
    let env : Env := ⟨M, p, enc x, [
      ("domainApplied", boolV domainApplied),
      ("stagedPrepared", boolV stagedPrepared),
      ("isConfirm200", boolV isConfirm200)], []⟩
    have hgu : eval env crashInRunningEvent.guard = some (boolV false) := by
      simp only [crashInRunningEvent, phaseIs, eqEnum, f, a, env]
      rw [eval_and_bool (eval_eq_enum (by rfl) (by rfl)) (eval_not_bool (eval_and_bool (by rfl) (by rfl)))]
      have hbf : ((x.phase == 6) && !(domainApplied && stagedPrepared)) = false := by
        cases h1 : (x.phase == 6) <;> cases domainApplied <;> cases stagedPrepared <;> simp_all
      rw [hbf]
    rw [step, findEvent_crashInRunning]
    simp only [crashInRunningEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      boolV, Option.bind_some, Option.map_some, ↓reduceIte]
    change (eval env crashInRunningEvent.guard).bind _ = none
    rw [hgu]; rfl

theorem step_recoverBoardTx (p : Params) (x : RS) (hb : Bounds p x) :
    step M p (enc x) ⟨"recoverBoardTx", []⟩ =
    if x.phase = 0 ∧
        (x.hasPreparedServiceTx = true ∨
          (x.slotStatus = 2 ∧ x.slotIsConfirm200 = true ∧ x.confirmPublished = false)) ∧
        (x.domainCommitted = false → x.commitCount + 1 ≤ p "maxOps") then
      some (enc (nextRecoverBoardTx x))
    else none := by
  by_cases hg : x.phase = 0 ∧
      (x.hasPreparedServiceTx = true ∨
        (x.slotStatus = 2 ∧ x.slotIsConfirm200 = true ∧ x.confirmPublished = false))
  · let env : Env := ⟨M, p, enc x, [], []⟩
    have hgu : eval env recoverBoardTxEvent.guard = some (boolV true) := by
      simp only [recoverBoardTxEvent, phaseIs, statusIs, eqEnum, f, env]
      rw [eval_and_bool (eval_eq_enum (by rfl) (by rfl))
        (eval_or_bool (by rfl) (eval_and_bool (eval_eq_enum (by rfl) (by rfl))
          (eval_and_bool (by rfl) (eval_not_bool (by rfl)))))]
      have hbt : ((x.phase == 0) && (x.hasPreparedServiceTx || ((x.slotStatus == 2) && (x.slotIsConfirm200 && !x.confirmPublished)))) = true := by
        rcases hg with ⟨hp0, hprep | ⟨hs2, hc200, hcp⟩⟩
        · simp [hp0, hprep]
        · simp [hp0, hs2, hc200, hcp]
      rw [hbt]
    have hff : eval env ff = some (boolV false) := rfl
    have htt : eval env tt = some (boolV true) := rfl
    have hst2 : eval env (.enumLit "slotStatus" "done") = some (enumV 2) := rfl
    have h1 : eval env (.ite (f "domainCommitted") (f "commitCount") (incNat "commitCount")) =
        some (natV (nextRecoverBoardTx x).commitCount) :=
      eval_ite_nat (by rfl) (by rfl) (eval_add_nat (by rfl) (by rfl))
    by_cases hcc : (x.domainCommitted = false → x.commitCount + 1 ≤ p "maxOps")
    · have hcond : x.phase = 0 ∧
          (x.hasPreparedServiceTx = true ∨
            (x.slotStatus = 2 ∧ x.slotIsConfirm200 = true ∧ x.confirmPublished = false)) ∧
          (x.domainCommitted = false → x.commitCount + 1 ≤ p "maxOps") := ⟨hg.1, hg.2, hcc⟩
      rw [ite_eq_left_of_eq_true _ _ (eq_true hcond)]
      have hcc' : (nextRecoverBoardTx x).commitCount ≤ p "maxOps" := by
        dsimp [nextRecoverBoardTx]; cases hdc : x.domainCommitted
        · simp [hcc hdc]
        · simp [hb.commits]
      rw [step, findEvent_recoverBoardTx]
      simp only [recoverBoardTxEvent, bindArgs, Option.bind_some]
      change (eval env recoverBoardTxEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env recoverBoardTxEvent.assigns) else none) = _
      rw [hgu]
      simp only [Option.bind_some, ↓reduceIte, recoverBoardTxEvent, evalAssigns, hff, htt, hst2, h1]
      dsimp only [env]
      have h23 : 2 < 3 := by omega
      simp only [fieldTy_hasPreparedServiceTx, fieldTy_slotStatus, fieldTy_committedDone,
        fieldTy_committedMatch, fieldTy_slotOpDigestMatch, fieldTy_confirmPublished,
        fieldTy_domainCommitted, fieldTy_commitCount,
        Ty.conforms, STy.conforms, enumSize_slotStatus, enumV, boolV, natV,
        h23, hcc', decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
      rfl
    · have hnot : ¬(x.phase = 0 ∧
          (x.hasPreparedServiceTx = true ∨
            (x.slotStatus = 2 ∧ x.slotIsConfirm200 = true ∧ x.confirmPublished = false)) ∧
          (x.domainCommitted = false → x.commitCount + 1 ≤ p "maxOps")) := fun h => hcc h.2.2
      simp only [hnot, ↓reduceIte]
      have hcc' : ¬((nextRecoverBoardTx x).commitCount ≤ p "maxOps") := by
        dsimp [nextRecoverBoardTx]; cases hdc : x.domainCommitted
        · simp only [Bool.false_eq_true, ↓reduceIte]; exact fun hle => hcc (fun _ => hle)
        · exact absurd (fun h => by simp [hdc] at h) hcc
      rw [step, findEvent_recoverBoardTx]
      simp only [recoverBoardTxEvent, bindArgs, Option.bind_some]
      change (eval env recoverBoardTxEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env recoverBoardTxEvent.assigns) else none) = none
      rw [hgu]
      simp only [Option.bind_some, ↓reduceIte, recoverBoardTxEvent, evalAssigns, hff, htt, hst2, h1]
      dsimp only [env]
      simp only [fieldTy_hasPreparedServiceTx, fieldTy_slotStatus, fieldTy_committedDone,
        fieldTy_committedMatch, fieldTy_slotOpDigestMatch, fieldTy_confirmPublished,
        fieldTy_domainCommitted, fieldTy_commitCount,
        Ty.conforms, STy.conforms, enumSize_slotStatus, enumV, boolV, natV,
        hcc', decide_false, Option.bind_some, Option.map_some, ↓reduceIte]
      rfl
  · have hnot : ¬(x.phase = 0 ∧
        (x.hasPreparedServiceTx = true ∨
          (x.slotStatus = 2 ∧ x.slotIsConfirm200 = true ∧ x.confirmPublished = false)) ∧
        (x.domainCommitted = false → x.commitCount + 1 ≤ p "maxOps")) := fun h => hg ⟨h.1, h.2.1⟩
    simp only [hnot, ↓reduceIte]
    let env : Env := ⟨M, p, enc x, [], []⟩
    have hgu : eval env recoverBoardTxEvent.guard = some (boolV false) := by
      simp only [recoverBoardTxEvent, phaseIs, statusIs, eqEnum, f, env]
      rw [eval_and_bool (eval_eq_enum (by rfl) (by rfl))
        (eval_or_bool (by rfl) (eval_and_bool (eval_eq_enum (by rfl) (by rfl))
          (eval_and_bool (by rfl) (eval_not_bool (by rfl)))))]
      have hbf : ((x.phase == 0) && (x.hasPreparedServiceTx || ((x.slotStatus == 2) && (x.slotIsConfirm200 && !x.confirmPublished)))) = false := by
        cases h1 : (x.phase == 0) <;> cases h2 : x.hasPreparedServiceTx <;>
          cases h3 : (x.slotStatus == 2) <;> cases h4 : x.slotIsConfirm200 <;>
          cases h5 : x.confirmPublished <;> simp_all
      rw [hbf]
    rw [step, findEvent_recoverBoardTx]
    simp only [recoverBoardTxEvent, bindArgs, Option.bind_some]
    change (eval env recoverBoardTxEvent.guard).bind _ = none
    rw [hgu]; rfl

theorem step_finish (p : Params) (x : RS) (hb : Bounds p x)
    (committedDone committedMatch : Bool) (outKind : Nat) (isConfirm200 confirmPublished : Bool) :
    step M p (enc x) ⟨"finish", [boolV committedDone, boolV committedMatch, enumV outKind,
      boolV isConfirm200, boolV confirmPublished]⟩ =
    let effCD := x.committedDone || committedDone
    let effCM := if x.committedDone then x.committedMatch else committedMatch
    let willOk := (!effCD && (outKind == 0)) || (effCD && effCM)
    if outKind < 3 ∧ x.phase = 6 ∧
        (willOk && !x.domainCommitted = true → x.commitCount + 1 ≤ p "maxOps") then
      some (enc (nextFinish x committedDone committedMatch outKind isConfirm200 confirmPublished))
    else none := by
  dsimp only
  by_cases ho : outKind < 3
  · by_cases hp : x.phase = 6
    · let env : Env := ⟨M, p, enc x, [
        ("committedDone", boolV committedDone),
        ("committedMatch", boolV committedMatch),
        ("outKind", enumV outKind),
        ("isConfirm200", boolV isConfirm200),
        ("confirmPublished", boolV confirmPublished)], []⟩
      have heCD : eval env effCommittedDoneExpr = some (boolV (x.committedDone || committedDone)) :=
        eval_or_bool (by rfl) (by rfl)
      have heCM : eval env effCommittedMatchExpr =
          some (boolV (if x.committedDone then x.committedMatch else committedMatch)) :=
        eval_ite_bool (by rfl) (by rfl) (by rfl)
      have heC200 : eval env effFinishConfirm200Expr =
          some (boolV (if x.committedDone then x.slotIsConfirm200 || isConfirm200 else isConfirm200)) :=
        eval_ite_bool (by rfl) (eval_or_bool (by rfl) (by rfl)) (by rfl)
      have heCPub : eval env effFinishConfirmPubExpr =
          some (boolV (if x.committedDone then
            (!x.slotIsConfirm200 || x.confirmPublished) && confirmPublished else confirmPublished)) :=
        eval_ite_bool (by rfl)
          (eval_and_bool (eval_or_bool (eval_not_bool (by rfl)) (by rfl)) (by rfl)) (by rfl)
      have hcb : eval env finishConfirmBlockedExpr =
          some (boolV ((if x.committedDone then x.slotIsConfirm200 || isConfirm200 else isConfirm200) &&
            !(if x.committedDone then (!x.slotIsConfirm200 || x.confirmPublished) && confirmPublished else confirmPublished))) :=
        eval_and_bool heC200 (eval_not_bool heCPub)
      have hok : eval env finishWillCommitOkExpr =
          some (boolV ((!(x.committedDone || committedDone) && (outKind == 0)) ||
            ((x.committedDone || committedDone) && (if x.committedDone then x.committedMatch else committedMatch)))) :=
        eval_or_bool (eval_and_bool (eval_not_bool heCD) (eval_eq_enum (by rfl) (by rfl)))
          (eval_and_bool heCD heCM)
      have h1 : eval env (.ite effCommittedDoneExpr
          (.ite (notE effCommittedMatchExpr) (actLit "refuseMismatch")
            (.ite finishConfirmBlockedExpr (actLit "refuseConfirmUnpublished") (actLit "replay")))
          (.ite (outIs "transient") (actLit "keepPending") (actLit "commitDone"))) =
          some (enumV (nextFinish x committedDone committedMatch outKind isConfirm200 confirmPublished).lastAction) :=
        eval_ite_enum heCD
          (eval_ite_enum (eval_not_bool heCM) (by rfl) (eval_ite_enum hcb (by rfl) (by rfl)))
          (eval_ite_enum (eval_eq_enum (by rfl) (by rfl)) (by rfl) (by rfl))
      have h2 : eval env (.ite effCommittedDoneExpr (.enumLit "slotStatus" "done")
          (.ite (outIs "transient") (f "slotStatus") (.enumLit "slotStatus" "done"))) =
          some (enumV (nextFinish x committedDone committedMatch outKind isConfirm200 confirmPublished).slotStatus) :=
        eval_ite_enum heCD (by rfl) (eval_ite_enum (eval_eq_enum (by rfl) (by rfl)) (by rfl) (by rfl))
      have h3 : eval env (.ite effCommittedDoneExpr effCommittedMatchExpr (f "committedMatch")) =
          some (boolV (nextFinish x committedDone committedMatch outKind isConfirm200 confirmPublished).committedMatch) :=
        eval_ite_bool heCD heCM (by rfl)
      have h4 : eval env (.ite effCommittedDoneExpr effCommittedMatchExpr (f "slotOpDigestMatch")) =
          some (boolV (nextFinish x committedDone committedMatch outKind isConfirm200 confirmPublished).slotOpDigestMatch) :=
        eval_ite_bool heCD heCM (by rfl)
      have h5 : eval env (.ite effCommittedDoneExpr effFinishConfirm200Expr
          (.ite (outIs "ok") (a "isConfirm200") (.ite (outIs "apiErr") ff (f "slotIsConfirm200")))) =
          some (boolV (nextFinish x committedDone committedMatch outKind isConfirm200 confirmPublished).slotIsConfirm200) :=
        eval_ite_bool heCD heC200
          (eval_ite_bool (eval_eq_enum (by rfl) (by rfl)) (by rfl)
            (eval_ite_bool (eval_eq_enum (by rfl) (by rfl)) (by rfl) (by rfl)))
      have h6 : eval env (.ite effCommittedDoneExpr effFinishConfirmPubExpr
          (.ite (outIs "ok") (a "confirmPublished") (.ite (outIs "apiErr") tt (f "confirmPublished")))) =
          some (boolV (nextFinish x committedDone committedMatch outKind isConfirm200 confirmPublished).confirmPublished) :=
        eval_ite_bool heCD heCPub
          (eval_ite_bool (eval_eq_enum (by rfl) (by rfl)) (by rfl)
            (eval_ite_bool (eval_eq_enum (by rfl) (by rfl)) (by rfl) (by rfl)))
      have h7 : eval env (.ite finishWillCommitOkExpr tt (f "domainCommitted")) =
          some (boolV (nextFinish x committedDone committedMatch outKind isConfirm200 confirmPublished).domainCommitted) :=
        eval_ite_bool hok (by rfl) (by rfl)
      have h8 : eval env (.ite (andE finishWillCommitOkExpr (notE (f "domainCommitted")))
          (incNat "commitCount") (f "commitCount")) =
          some (natV (nextFinish x committedDone committedMatch outKind isConfirm200 confirmPublished).commitCount) :=
        eval_ite_nat (eval_and_bool hok (eval_not_bool (by rfl))) (eval_add_nat (by rfl) (by rfl)) (by rfl)
      have hst' : (nextFinish x committedDone committedMatch outKind isConfirm200 confirmPublished).slotStatus < 3 := by
        dsimp [nextFinish]; exact cond_lt_of_ite (by omega) (cond_lt_of_ite hb.status (by omega))
      have hact' : (nextFinish x committedDone committedMatch outKind isConfirm200 confirmPublished).lastAction < 17 := by
        dsimp [nextFinish]; repeat (split <;> try omega)
      have hph0 : eval env (phaseLit "idle") = some (enumV 0) := rfl
      have hgu : eval env finishEvent.guard = some (boolV true) := by
        simp only [finishEvent, phaseIs, eqEnum, f, env]
        rw [eval_eq_enum (by rfl) (by rfl)]; simp [hp]
      by_cases hcc : (((!(x.committedDone || committedDone) && (outKind == 0)) ||
          ((x.committedDone || committedDone) && (if x.committedDone then x.committedMatch else committedMatch))) &&
          !x.domainCommitted = true → x.commitCount + 1 ≤ p "maxOps")
      · have hcond : outKind < 3 ∧ x.phase = 6 ∧
            ((((!(x.committedDone || committedDone) && (outKind == 0)) ||
              ((x.committedDone || committedDone) && (if x.committedDone then x.committedMatch else committedMatch))) &&
              !x.domainCommitted = true) → x.commitCount + 1 ≤ p "maxOps") := ⟨ho, hp, hcc⟩
        rw [ite_eq_left_of_eq_true _ _ (eq_true hcond)]
        have hcc' : (nextFinish x committedDone committedMatch outKind isConfirm200 confirmPublished).commitCount ≤ p "maxOps" := by
          dsimp [nextFinish]
          by_cases hw : (((!(x.committedDone || committedDone) && (outKind == 0)) ||
              ((x.committedDone || committedDone) && (if x.committedDone then x.committedMatch else committedMatch))) &&
              !x.domainCommitted) = true
          · simp only [hw]; exact hcc hw
          · simp only [hw]; exact hb.commits
        rw [step, findEvent_finish]
        simp only [finishEvent, flag, bindArgs, Ty.conforms, STy.conforms,
          enumSize_outKind, enumV, boolV, ho, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
        change (eval env finishEvent.guard).bind (fun g =>
          if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env finishEvent.assigns) else none) = _
        rw [hgu]
        simp only [Option.bind_some, ↓reduceIte, finishEvent, evalAssigns, hph0, heCD, h1, h2, h3, h4, h5, h6, h7, h8]
        dsimp only [env]
        have h07 : 0 < 7 := by omega
        simp only [fieldTy_phase, fieldTy_lastAction, fieldTy_slotStatus, fieldTy_committedDone,
          fieldTy_committedMatch, fieldTy_slotOpDigestMatch, fieldTy_slotIsConfirm200, fieldTy_confirmPublished,
          fieldTy_domainCommitted, fieldTy_commitCount,
          Ty.conforms, STy.conforms, enumSize_phase, enumSize_action, enumSize_slotStatus,
          enumV, boolV, natV, h07, hst', hact', hcc', decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
        rfl
      · have hnot : ¬(outKind < 3 ∧ x.phase = 6 ∧
            ((((!(x.committedDone || committedDone) && (outKind == 0)) ||
              ((x.committedDone || committedDone) && (if x.committedDone then x.committedMatch else committedMatch))) &&
              !x.domainCommitted = true) → x.commitCount + 1 ≤ p "maxOps")) := fun h => hcc h.2.2
        simp only [hnot, ↓reduceIte]
        have hcc' : ¬((nextFinish x committedDone committedMatch outKind isConfirm200 confirmPublished).commitCount ≤ p "maxOps") := by
          dsimp [nextFinish]
          by_cases hw : (((!(x.committedDone || committedDone) && (outKind == 0)) ||
              ((x.committedDone || committedDone) && (if x.committedDone then x.committedMatch else committedMatch))) &&
              !x.domainCommitted) = true
          · simp only [hw, ↓reduceIte]; exact fun hle => hcc (fun _ => hle)
          · exact absurd (fun h => absurd h hw) hcc
        rw [step, findEvent_finish]
        simp only [finishEvent, flag, bindArgs, Ty.conforms, STy.conforms,
          enumSize_outKind, enumV, boolV, ho, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
        change (eval env finishEvent.guard).bind (fun g =>
          if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env finishEvent.assigns) else none) = none
        rw [hgu]
        simp only [Option.bind_some, ↓reduceIte, finishEvent, evalAssigns, hph0, heCD, h1, h2, h3, h4, h5, h6, h7, h8]
        dsimp only [env]
        simp only [fieldTy_phase, fieldTy_lastAction, fieldTy_slotStatus, fieldTy_committedDone,
          fieldTy_committedMatch, fieldTy_slotOpDigestMatch, fieldTy_slotIsConfirm200, fieldTy_confirmPublished,
          fieldTy_domainCommitted, fieldTy_commitCount,
          Ty.conforms, STy.conforms, enumSize_phase, enumSize_action, enumSize_slotStatus,
          enumV, boolV, natV, hst', hact', hcc', decide_true, decide_false, Option.bind_some, Option.map_some, ↓reduceIte]
        rfl
    · have hnot : ¬(outKind < 3 ∧ x.phase = 6 ∧
          ((((!(x.committedDone || committedDone) && (outKind == 0)) ||
            ((x.committedDone || committedDone) && (if x.committedDone then x.committedMatch else committedMatch))) &&
            !x.domainCommitted = true) → x.commitCount + 1 ≤ p "maxOps")) := fun h => hp h.2.1
      simp only [hnot, ↓reduceIte]
      let env : Env := ⟨M, p, enc x, [
        ("committedDone", boolV committedDone),
        ("committedMatch", boolV committedMatch),
        ("outKind", enumV outKind),
        ("isConfirm200", boolV isConfirm200),
        ("confirmPublished", boolV confirmPublished)], []⟩
      have hgu : eval env finishEvent.guard = some (boolV false) := by
        simp only [finishEvent, phaseIs, eqEnum, f, env]
        rw [eval_eq_enum (by rfl) (by rfl)]; simp [beq_eq_false_iff_ne.mpr hp]
      rw [step, findEvent_finish]
      simp only [finishEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        enumSize_outKind, enumV, boolV, ho, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env finishEvent.guard).bind _ = none
      rw [hgu]; rfl
  · have hnot : ¬(outKind < 3 ∧ x.phase = 6 ∧
        ((((!(x.committedDone || committedDone) && (outKind == 0)) ||
          ((x.committedDone || committedDone) && (if x.committedDone then x.committedMatch else committedMatch))) &&
          !x.domainCommitted = true) → x.commitCount + 1 ≤ p "maxOps")) := fun h => ho h.1
    simp only [hnot, ↓reduceIte]
    rw [step, findEvent_finish]
    simp [finishEvent, flag, bindArgs, Ty.conforms, STy.conforms, enumSize_outKind, enumV, boolV, ho]

theorem step_replay (p : Params) (x : RS) (isConfirm200 confirmPublished : Bool) :
    step M p (enc x) ⟨"replay", [boolV isConfirm200, boolV confirmPublished]⟩ =
    if x.phase = 0 ∧ x.slotStatus = 2 then
      some (enc (nextReplay x isConfirm200 confirmPublished))
    else none := by
  by_cases hg : x.phase = 0 ∧ x.slotStatus = 2
  · simp only [hg.1, hg.2, and_self, ↓reduceIte]
    let env : Env := ⟨M, p, enc x, [("isConfirm200", boolV isConfirm200), ("confirmPublished", boolV confirmPublished)], []⟩
    have hscb : eval env slotConfirmBlockedExpr = some (boolV (slotConfirmBlockedFn x isConfirm200 confirmPublished)) := by
      simp only [slotConfirmBlockedExpr, slotConfirmBlockedFn, f, a, env]
      exact eval_and_bool (eval_or_bool (by rfl) (by rfl))
        (eval_not_bool (eval_and_bool (eval_or_bool (eval_not_bool (by rfl)) (by rfl)) (by rfl)))
    have h1 : eval env (.ite slotConfirmBlockedExpr (actLit "refuseConfirmUnpublished") (actLit "replay")) =
        some (enumV (nextReplay x isConfirm200 confirmPublished).lastAction) :=
      eval_ite_enum hscb (by rfl) (by rfl)
    have hact' : (nextReplay x isConfirm200 confirmPublished).lastAction < 17 := by dsimp [nextReplay]; split <;> omega
    have hgu : eval env replayEvent.guard = some (boolV true) := by
      simp only [replayEvent, phaseIs, statusIs, eqEnum, f, env]
      rw [eval_and_bool (eval_eq_enum (by rfl) (by rfl)) (eval_eq_enum (by rfl) (by rfl))]
      simp [hg.1, hg.2]
    rw [step, findEvent_replay]
    simp only [replayEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      boolV, Option.bind_some, Option.map_some, ↓reduceIte]
    change (eval env replayEvent.guard).bind (fun g =>
      if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env replayEvent.assigns) else none) = _
    rw [hgu]
    simp only [Option.bind_some, ↓reduceIte, replayEvent, evalAssigns, h1]
    dsimp only [env]
    simp only [fieldTy_lastAction, Ty.conforms, STy.conforms, enumSize_action,
      enumV, hact', decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
    rfl
  · simp only [hg, ↓reduceIte]
    let env : Env := ⟨M, p, enc x, [("isConfirm200", boolV isConfirm200), ("confirmPublished", boolV confirmPublished)], []⟩
    have hgu : eval env replayEvent.guard = some (boolV false) := by
      simp only [replayEvent, phaseIs, statusIs, eqEnum, f, env]
      rw [eval_and_bool (eval_eq_enum (by rfl) (by rfl)) (eval_eq_enum (by rfl) (by rfl))]
      have hbf : ((x.phase == 0) && (x.slotStatus == 2)) = false := by
        cases h1 : (x.phase == 0) <;> cases h2 : (x.slotStatus == 2) <;> simp_all
      rw [hbf]
    rw [step, findEvent_replay]
    simp only [replayEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      boolV, Option.bind_some, Option.map_some, ↓reduceIte]
    change (eval env replayEvent.guard).bind _ = none
    rw [hgu]; rfl

theorem step_checkObservation (p : Params) (x : RS) (statusValid reasonOk runtimeOk stateClaimed : Bool) :
    step M p (enc x) ⟨"checkObservation", [boolV statusValid, boolV reasonOk, boolV runtimeOk, boolV stateClaimed]⟩ =
    if statusValid = true ∧ reasonOk = true ∧ runtimeOk = true ∧ stateClaimed = true then
      some (enc x)
    else none := by
  rw [step, findEvent_checkObservation]
  cases statusValid <;> cases reasonOk <;> cases runtimeOk <;> cases stateClaimed <;>
    simp [checkObservationEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      andE, a, eval, lookup, boolAnd, boolV, evalAssigns, applyUpdates]

/-! ## Event enumeration -/

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = lookupEvent ∨ ev = pendingTxCheckEvent ∨ ev = inspectAppliedEvent ∨
    ev = gateCheckPendingEvent ∨ ev = gateCheckNewEvent ∨ ev = slotPendingTxCheckEvent ∨
    ev = otherScopeWriteEvent ∨ ev = stageTxCommitEvent ∨ ev = crashInRunningEvent ∨
    ev = recoverBoardTxEvent ∨ ev = finishEvent ∨ ev = replayEvent ∨ ev = checkObservationEvent := by
  simpa [M, serverReceiptMachine] using h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ mode kv skm ls lm odm inew sc c200 cp,
      e = ⟨"lookup", [enumV mode, boolV kv, boolV skm, enumV ls, boolV lm, boolV odm,
        boolV inew, boolV sc, boolV c200, boolV cp]⟩) ∨
    (∃ pr, e = ⟨"pendingTxCheck", [boolV pr]⟩) ∨
    (∃ ap, e = ⟨"inspectApplied", [boolV ap]⟩) ∨
    (∃ ck, e = ⟨"gateCheckPending", [boolV ck]⟩) ∨
    (∃ ck, e = ⟨"gateCheckNew", [boolV ck]⟩) ∨
    (∃ pr, e = ⟨"slotPendingTxCheck", [boolV pr]⟩) ∨
    (e = ⟨"otherScopeWrite", []⟩) ∨
    (∃ cm c200 pub, e = ⟨"stageTxCommit", [boolV cm, boolV c200, boolV pub]⟩) ∨
    (∃ da sp c200, e = ⟨"crashInRunning", [boolV da, boolV sp, boolV c200]⟩) ∨
    (e = ⟨"recoverBoardTx", []⟩) ∨
    (∃ cd cm ok c200 cp, e = ⟨"finish", [boolV cd, boolV cm, enumV ok, boolV c200, boolV cp]⟩) ∨
    (∃ c200 cp, e = ⟨"replay", [boolV c200, boolV cp]⟩) ∨
    (∃ sv ro rto sc, e = ⟨"checkObservation", [boolV sv, boolV ro, boolV rto, boolV sc]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨v1, vs1, _, rfl, c1, h1, -⟩ := bindArgs_cons hb
    obtain ⟨v2, vs2, _, rfl, c2, h2, -⟩ := bindArgs_cons h1
    obtain ⟨v3, vs3, _, rfl, c3, h3, -⟩ := bindArgs_cons h2
    obtain ⟨v4, vs4, _, rfl, c4, h4, -⟩ := bindArgs_cons h3
    obtain ⟨bs, rfl, hl⟩ := args_bools (by simp [flag]) h4
    obtain ⟨m, rfl, -⟩ := conforms_enum (rfl : M.enumSize "slotMode" = some 2) c1
    obtain ⟨kv, rfl⟩ := conforms_bool c2
    obtain ⟨skm, rfl⟩ := conforms_bool c3
    obtain ⟨ls, rfl, -⟩ := conforms_enum (rfl : M.enumSize "legacyStatus" = some 3) c4
    match bs, hl with
    | [lm, odm, inew, sc, c200, cp], _ =>
      exact .inl ⟨m, kv, skm, ls, lm, odm, inew, sc, c200, cp, rfl⟩
  · obtain ⟨b, rfl⟩ := args_b hb; exact .inr (.inl ⟨b, rfl⟩)
  · obtain ⟨b, rfl⟩ := args_b hb; exact .inr (.inr (.inl ⟨b, rfl⟩))
  · obtain ⟨b, rfl⟩ := args_b hb; exact .inr (.inr (.inr (.inl ⟨b, rfl⟩)))
  · obtain ⟨b, rfl⟩ := args_b hb; exact .inr (.inr (.inr (.inr (.inl ⟨b, rfl⟩))))
  · obtain ⟨b, rfl⟩ := args_b hb; exact .inr (.inr (.inr (.inr (.inr (.inl ⟨b, rfl⟩)))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inr (.inl rfl))))))
  · obtain ⟨bs, rfl, hl⟩ := args_bools (by simp [stageTxCommitEvent, flag]) hb
    match bs, hl with
    | [cm, c200, pub], _ => exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨cm, c200, pub, rfl⟩)))))))
  · obtain ⟨bs, rfl, hl⟩ := args_bools (by simp [crashInRunningEvent, flag]) hb
    match bs, hl with
    | [da, sp, c200], _ => exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨da, sp, c200, rfl⟩))))))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl rfl)))))))))
  · obtain ⟨v1, vs1, _, rfl, c1, h1, -⟩ := bindArgs_cons hb
    obtain ⟨v2, vs2, _, rfl, c2, h2, -⟩ := bindArgs_cons h1
    obtain ⟨v3, vs3, _, rfl, c3, h3, -⟩ := bindArgs_cons h2
    obtain ⟨bs, rfl, hl⟩ := args_bools (by simp [flag]) h3
    obtain ⟨cd, rfl⟩ := conforms_bool c1
    obtain ⟨cm, rfl⟩ := conforms_bool c2
    obtain ⟨ok, rfl, -⟩ := conforms_enum (rfl : M.enumSize "outKind" = some 3) c3
    match bs, hl with
    | [c200, cp], _ => exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨cd, cm, ok, c200, cp, rfl⟩))))))))))
  · obtain ⟨bs, rfl, hl⟩ := args_bools (by simp [replayEvent, flag]) hb
    match bs, hl with
    | [c200, cp], _ => exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨c200, cp, rfl⟩)))))))))))
  · obtain ⟨bs, rfl, hl⟩ := args_bools (by simp [checkObservationEvent, flag]) hb
    match bs, hl with
    | [sv, ro, rto, sc], _ => exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr ⟨sv, ro, rto, sc, rfl⟩)))))))))))

end KanderFormal.Proofs.ServerReceipt
