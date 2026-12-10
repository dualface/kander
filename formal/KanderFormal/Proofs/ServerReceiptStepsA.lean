import KanderFormal.Proofs.ServerReceiptModel

/-! Step evaluation lemmas (lookup and pre-run gating stages) for
`Machines.ServerReceipt`. -/
namespace KanderFormal.Proofs.ServerReceipt

open KanderFormal KanderFormal.Machines.ServerReceipt KanderFormal.Proofs.Scalar

theorem step_lookup (p : Params) (x : RS) (hb : Bounds p x)
    (mode : Nat) (keyValid slotKeyMatch : Bool) (legacyStatus : Nat)
    (legacyMatch opDigestMatch isNew schemaCurrent isConfirm200 confirmPublished : Bool) :
    step M p (enc x) ⟨"lookup", [enumV mode, boolV keyValid, boolV slotKeyMatch,
      enumV legacyStatus, boolV legacyMatch, boolV opDigestMatch, boolV isNew,
      boolV schemaCurrent, boolV isConfirm200, boolV confirmPublished]⟩ =
    if mode < 2 ∧ legacyStatus < 3 ∧ x.phase = 0 ∧
        ((x.slotStatus = 0 ∧ x.legacyActive = false) ∨ x.slotMode = mode) then
      some (enc (nextLookup x mode keyValid slotKeyMatch legacyStatus legacyMatch
        opDigestMatch isNew schemaCurrent isConfirm200 confirmPublished))
    else none := by
  by_cases hm : mode < 2
  · by_cases hl : legacyStatus < 3
    · by_cases hg : x.phase = 0 ∧ ((x.slotStatus = 0 ∧ x.legacyActive = false) ∨ x.slotMode = mode)
      · have hcond : (mode < 2 ∧ legacyStatus < 3 ∧ x.phase = 0 ∧
            ((x.slotStatus = 0 ∧ x.legacyActive = false) ∨ x.slotMode = mode)) := ⟨hm, hl, hg⟩
        simp only [hcond]
        let env : Env := ⟨M, p, enc x, [
          ("mode", enumV mode), ("keyValid", boolV keyValid),
          ("slotKeyMatch", boolV slotKeyMatch), ("legacyStatus", enumV legacyStatus),
          ("legacyMatch", boolV legacyMatch), ("opDigestMatch", boolV opDigestMatch),
          ("isNew", boolV isNew), ("schemaCurrent", boolV schemaCurrent),
          ("isConfirm200", boolV isConfirm200), ("confirmPublished", boolV confirmPublished)], []⟩
        have hsh : eval env slotHitExpr = some (boolV (slotHitFn x mode slotKeyMatch)) := by
          simp only [slotHitExpr, slotHitFn, statusNe, neEnum, modeIs, eqEnum, f, a, env]
          apply eval_and_bool
          · apply eval_ne_enum <;> rfl
          · apply eval_or_bool
            · apply eval_eq_enum <;> rfl
            · rfl
        have hldh : eval env legacyDoneHitExpr =
            some (boolV (legacyDoneHitFn x mode slotKeyMatch legacyStatus legacyMatch)) := by
          simp only [legacyDoneHitExpr, legacyDoneHitFn, legacyIs, eqEnum, f, a, env, Bool.and_assoc]
          apply eval_and_bool (eval_not_bool hsh)
          apply eval_and_bool (eval_not_bool (by rfl))
          apply eval_and_bool (eval_eq_enum (by rfl) (by rfl)) (by rfl)
        have hlph : eval env legacyPendingHitExpr =
            some (boolV (legacyPendingHitFn x mode slotKeyMatch legacyStatus legacyMatch)) := by
          simp only [legacyPendingHitExpr, legacyPendingHitFn, modeIs, legacyIs, eqEnum, f, a, env, Bool.and_assoc]
          apply eval_and_bool (eval_not_bool hsh)
          apply eval_and_bool (eval_eq_enum (by rfl) (by rfl))
          apply eval_or_bool (by rfl) (eval_and_bool (eval_eq_enum (by rfl) (by rfl)) (by rfl))
        have hscb : eval env slotConfirmBlockedExpr =
            some (boolV (slotConfirmBlockedFn x isConfirm200 confirmPublished)) := by
          simp only [slotConfirmBlockedExpr, slotConfirmBlockedFn, f, a, env]
          apply eval_and_bool
          · apply eval_or_bool <;> rfl
          · apply eval_not_bool; apply eval_and_bool
            · apply eval_or_bool (eval_not_bool (by rfl)) (by rfl)
            · rfl
        have hlcb : eval env legacyConfirmBlockedExpr =
            some (boolV (isConfirm200 && !confirmPublished)) := by
          simp only [legacyConfirmBlockedExpr, a, env]
          exact eval_and_bool (by rfl) (eval_not_bool (by rfl))
        have hguard : eval env lookupEvent.guard = some (boolV true) := by
          simp only [lookupEvent, phaseIs, statusIs, eqEnum, f, a, env]
          rw [eval_and_bool (eval_eq_enum (by rfl) (by rfl))
            (eval_or_bool (eval_and_bool (eval_eq_enum (by rfl) (by rfl)) (eval_not_bool (by rfl)))
              (eval_eq_enum (by rfl) (by rfl)))]
          have hbg : ((x.phase == 0) && (((x.slotStatus == 0) && !x.legacyActive) || (x.slotMode == mode))) = true := by
            rcases hg with ⟨hp0, ⟨hs0, hla⟩ | hme⟩
            · simp [hp0, hs0, hla]
            · simp [hp0, hme]
          rw [hbg]
        have hm' : (if keyValid then mode else x.slotMode) < 2 := cond_lt_of_ite hm hb.mode
        have hph' : (nextLookup x mode keyValid slotKeyMatch legacyStatus legacyMatch
            opDigestMatch isNew schemaCurrent isConfirm200 confirmPublished).phase < 7 := by
          dsimp [nextLookup]; repeat (split <;> try omega)
        have hact' : (nextLookup x mode keyValid slotKeyMatch legacyStatus legacyMatch
            opDigestMatch isNew schemaCurrent isConfirm200 confirmPublished).lastAction < 17 := by
          dsimp [nextLookup]; repeat (split <;> try omega)
        have h1 : eval env (.ite (a "keyValid") (a "mode") (f "slotMode")) =
            some (enumV (if keyValid then mode else x.slotMode)) :=
          eval_ite_enum (by rfl) (by rfl) (by rfl)
        have h2 : eval env (.ite (notE (a "keyValid")) (f "slotKeyMatch")
            (.ite slotHitExpr tt (.ite legacyDoneHitExpr (f "slotKeyMatch")
              (.ite legacyPendingHitExpr (f "slotKeyMatch") ff)))) =
            some (boolV (nextLookup x mode keyValid slotKeyMatch legacyStatus legacyMatch
              opDigestMatch isNew schemaCurrent isConfirm200 confirmPublished).slotKeyMatch) := by
          dsimp [nextLookup]
          exact eval_ite_bool (eval_not_bool (by rfl)) (by rfl)
            (eval_ite_bool hsh (by rfl)
              (eval_ite_bool hldh (by rfl) (eval_ite_bool hlph (by rfl) (by rfl))))
        have h3 : eval env (.ite (notE (a "keyValid")) (f "slotOpDigestMatch")
            (.ite slotHitExpr (a "opDigestMatch")
              (.ite legacyPendingHitExpr tt (f "slotOpDigestMatch")))) =
            some (boolV (nextLookup x mode keyValid slotKeyMatch legacyStatus legacyMatch
              opDigestMatch isNew schemaCurrent isConfirm200 confirmPublished).slotOpDigestMatch) := by
          dsimp [nextLookup]
          exact eval_ite_bool (eval_not_bool (by rfl)) (by rfl)
            (eval_ite_bool hsh (by rfl) (eval_ite_bool hlph (by rfl) (by rfl)))
        have hpend : eval env (andE slotHitExpr (andE (a "opDigestMatch") (statusIs (f "slotStatus") "pending"))) =
            some (boolV (slotHitFn x mode slotKeyMatch && opDigestMatch && (x.slotStatus == 1))) := by
          rw [Bool.and_assoc]
          exact eval_and_bool hsh (eval_and_bool (by rfl) (eval_eq_enum (by rfl) (by rfl)))
        have h4 : eval env (.ite (notE (a "keyValid")) (f "slotSchemaCurrent")
            (.ite (andE slotHitExpr (andE (a "opDigestMatch") (statusIs (f "slotStatus") "pending")))
              (orE (f "slotSchemaCurrent") (a "schemaCurrent"))
              (.ite legacyPendingHitExpr (a "schemaCurrent") (f "slotSchemaCurrent")))) =
            some (boolV (nextLookup x mode keyValid slotKeyMatch legacyStatus legacyMatch
              opDigestMatch isNew schemaCurrent isConfirm200 confirmPublished).slotSchemaCurrent) := by
          dsimp [nextLookup]
          exact eval_ite_bool (eval_not_bool (by rfl)) (by rfl)
            (eval_ite_bool hpend (eval_or_bool (by rfl) (by rfl)) (eval_ite_bool hlph (by rfl) (by rfl)))
        have h5 : eval env (.ite (notE (a "keyValid")) (f "slotIsNew")
            (.ite (andE slotHitExpr (andE (a "opDigestMatch") (statusIs (f "slotStatus") "pending")))
              (a "isNew")
              (.ite legacyPendingHitExpr (a "isNew")
                (.ite (andE (notE slotHitExpr) (notE legacyDoneHitExpr)) (a "isNew") (f "slotIsNew"))))) =
            some (boolV (nextLookup x mode keyValid slotKeyMatch legacyStatus legacyMatch
              opDigestMatch isNew schemaCurrent isConfirm200 confirmPublished).slotIsNew) := by
          dsimp [nextLookup]
          exact eval_ite_bool (eval_not_bool (by rfl)) (by rfl)
            (eval_ite_bool hpend (by rfl)
              (eval_ite_bool hlph (by rfl)
                (eval_ite_bool (eval_and_bool (eval_not_bool hsh) (eval_not_bool hldh)) (by rfl) (by rfl))))
        have h6 : eval env (.ite (andE (a "keyValid") legacyPendingHitExpr) tt (f "legacyActive")) =
            some (boolV (nextLookup x mode keyValid slotKeyMatch legacyStatus legacyMatch
              opDigestMatch isNew schemaCurrent isConfirm200 confirmPublished).legacyActive) := by
          dsimp [nextLookup]
          exact eval_ite_bool (eval_and_bool (by rfl) hlph) (by rfl) (by rfl)
        have h7 : eval env (.ite (notE (a "keyValid")) (phaseLit "idle")
            (.ite slotHitExpr
              (.ite (notE (a "opDigestMatch")) (phaseLit "idle")
                (.ite (statusIs (f "slotStatus") "done") (phaseLit "idle") (phaseLit "foundPending")))
              (.ite legacyDoneHitExpr (phaseLit "idle")
                (.ite legacyPendingHitExpr (phaseLit "foundPending") (phaseLit "needCheckNew"))))) =
            some (enumV (nextLookup x mode keyValid slotKeyMatch legacyStatus legacyMatch
              opDigestMatch isNew schemaCurrent isConfirm200 confirmPublished).phase) := by
          dsimp [nextLookup]
          exact eval_ite_enum (eval_not_bool (by rfl)) (by rfl)
            (eval_ite_enum hsh
              (eval_ite_enum (eval_not_bool (by rfl)) (by rfl)
                (eval_ite_enum (eval_eq_enum (by rfl) (by rfl)) (by rfl) (by rfl)))
              (eval_ite_enum hldh (by rfl) (eval_ite_enum hlph (by rfl) (by rfl))))
        have h8 : eval env (.ite (notE (a "keyValid")) (actLit "refuseInvalidKey")
            (.ite slotHitExpr
              (.ite (notE (a "opDigestMatch")) (actLit "refuseMismatch")
                (.ite (statusIs (f "slotStatus") "done")
                  (.ite slotConfirmBlockedExpr (actLit "refuseConfirmUnpublished") (actLit "replay"))
                  (actLit "checkPendingTx")))
              (.ite legacyDoneHitExpr
                (.ite legacyConfirmBlockedExpr (actLit "refuseConfirmUnpublished") (actLit "replay"))
                (.ite legacyPendingHitExpr (actLit "checkPendingTx") (actLit "checkGateNew"))))) =
            some (enumV (nextLookup x mode keyValid slotKeyMatch legacyStatus legacyMatch
              opDigestMatch isNew schemaCurrent isConfirm200 confirmPublished).lastAction) := by
          dsimp [nextLookup]
          exact eval_ite_enum (eval_not_bool (by rfl)) (by rfl)
            (eval_ite_enum hsh
              (eval_ite_enum (eval_not_bool (by rfl)) (by rfl)
                (eval_ite_enum (eval_eq_enum (by rfl) (by rfl))
                  (eval_ite_enum hscb (by rfl) (by rfl)) (by rfl)))
              (eval_ite_enum hldh
                (eval_ite_enum hlcb (by rfl) (by rfl))
                (eval_ite_enum hlph (by rfl) (by rfl))))
        rw [step, findEvent_lookup]
        simp only [lookupEvent, flag, bindArgs, Ty.conforms, STy.conforms,
          enumSize_slotMode, enumSize_legacyStatus, enumV, boolV,
          hm, hl, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
        change (eval env lookupEvent.guard).bind (fun g =>
          if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env lookupEvent.assigns) else none) = _
        rw [hguard]
        simp only [Option.bind_some, ↓reduceIte, lookupEvent, evalAssigns, h1, h2, h3, h4, h5, h6, h7, h8]
        dsimp only [env]
        simp only [fieldTy_slotMode, fieldTy_slotKeyMatch, fieldTy_slotOpDigestMatch, fieldTy_slotSchemaCurrent,
          fieldTy_slotIsNew, fieldTy_legacyActive, fieldTy_phase, fieldTy_lastAction,
          Ty.conforms, STy.conforms, enumSize_slotMode, enumSize_phase, enumSize_action,
          enumV, boolV, hm', hph', hact', decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
        rfl
      · have hnot : ¬(mode < 2 ∧ legacyStatus < 3 ∧ x.phase = 0 ∧
            ((x.slotStatus = 0 ∧ x.legacyActive = false) ∨ x.slotMode = mode)) := fun h => hg ⟨h.2.2.1, h.2.2.2⟩
        simp only [hnot, ↓reduceIte]
        let env : Env := ⟨M, p, enc x, [
          ("mode", enumV mode), ("keyValid", boolV keyValid),
          ("slotKeyMatch", boolV slotKeyMatch), ("legacyStatus", enumV legacyStatus),
          ("legacyMatch", boolV legacyMatch), ("opDigestMatch", boolV opDigestMatch),
          ("isNew", boolV isNew), ("schemaCurrent", boolV schemaCurrent),
          ("isConfirm200", boolV isConfirm200), ("confirmPublished", boolV confirmPublished)], []⟩
        have hguard : eval env lookupEvent.guard = some (boolV false) := by
          simp only [lookupEvent, phaseIs, statusIs, eqEnum, f, a, env]
          rw [eval_and_bool (eval_eq_enum (by rfl) (by rfl))
            (eval_or_bool (eval_and_bool (eval_eq_enum (by rfl) (by rfl)) (eval_not_bool (by rfl)))
              (eval_eq_enum (by rfl) (by rfl)))]
          have hbf : ((x.phase == 0) && (((x.slotStatus == 0) && !x.legacyActive) || (x.slotMode == mode))) = false := by
            cases hb1 : (x.phase == 0)
            · simp
            · cases hb2 : (x.slotStatus == 0) <;> cases hla : x.legacyActive <;> cases hb3 : (x.slotMode == mode) <;> simp_all
          rw [hbf]
        rw [step, findEvent_lookup]
        simp only [lookupEvent, flag, bindArgs, Ty.conforms, STy.conforms,
          enumSize_slotMode, enumSize_legacyStatus, enumV, boolV,
          hm, hl, decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
        change (eval env lookupEvent.guard).bind _ = none
        rw [hguard]; rfl
    · have hnot : ¬(mode < 2 ∧ legacyStatus < 3 ∧ x.phase = 0 ∧
          ((x.slotStatus = 0 ∧ x.legacyActive = false) ∨ x.slotMode = mode)) := fun h => hl h.2.1
      simp only [hnot, ↓reduceIte]
      rw [step, findEvent_lookup]
      simp [lookupEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        enumSize_slotMode, enumSize_legacyStatus, enumV, boolV, hm, hl]
  · have hnot : ¬(mode < 2 ∧ legacyStatus < 3 ∧ x.phase = 0 ∧
        ((x.slotStatus = 0 ∧ x.legacyActive = false) ∨ x.slotMode = mode)) := fun h => hm h.1
    simp only [hnot, ↓reduceIte]
    rw [step, findEvent_lookup]
    simp [lookupEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      enumSize_slotMode, enumV, boolV, hm]

theorem step_pendingTxCheck (p : Params) (x : RS) (argPrepared : Bool) :
    step M p (enc x) ⟨"pendingTxCheck", [boolV argPrepared]⟩ =
    if x.phase = 1 then some (enc (nextPendingTxCheck x argPrepared)) else none := by
  by_cases hp : x.phase = 1
  · simp only [hp, ↓reduceIte]
    let env : Env := ⟨M, p, enc x, [("hasPreparedServiceTx", boolV argPrepared)], []⟩
    have heff : eval env effPreparedExpr = some (boolV (x.hasPreparedServiceTx || argPrepared)) :=
      eval_or_bool (by rfl) (by rfl)
    have hln : eval env (andE (f "slotIsNew") (notE (f "slotSchemaCurrent"))) =
        some (boolV (x.slotIsNew && !x.slotSchemaCurrent)) :=
      eval_and_bool (by rfl) (eval_not_bool (by rfl))
    have h1 : eval env (.ite effPreparedExpr (phaseLit "idle")
        (.ite (andE (f "slotIsNew") (notE (f "slotSchemaCurrent"))) (phaseLit "idle") (phaseLit "pendingTxCleared"))) =
        some (enumV (nextPendingTxCheck x argPrepared).phase) :=
      eval_ite_enum heff (by rfl) (eval_ite_enum hln (by rfl) (by rfl))
    have h2 : eval env (.ite effPreparedExpr (actLit "refusePendingTx")
        (.ite (andE (f "slotIsNew") (notE (f "slotSchemaCurrent"))) (actLit "refuseLegacyNew") (actLit "checkApplied"))) =
        some (enumV (nextPendingTxCheck x argPrepared).lastAction) :=
      eval_ite_enum heff (by rfl) (eval_ite_enum hln (by rfl) (by rfl))
    have hph' : (nextPendingTxCheck x argPrepared).phase < 7 := by dsimp [nextPendingTxCheck]; repeat (split <;> try omega)
    have hact' : (nextPendingTxCheck x argPrepared).lastAction < 17 := by dsimp [nextPendingTxCheck]; repeat (split <;> try omega)
    rw [step, findEvent_pendingTxCheck]
    simp only [pendingTxCheckEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      boolV, Option.bind_some, Option.map_some, ↓reduceIte]
    change (eval env pendingTxCheckEvent.guard).bind (fun g =>
      if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env pendingTxCheckEvent.assigns) else none) = _
    have hg : eval env pendingTxCheckEvent.guard = some (boolV true) := by
      simp only [pendingTxCheckEvent, phaseIs, eqEnum, f, env]
      rw [eval_eq_enum (by rfl) (by rfl)]; simp [hp]
    rw [hg]
    simp only [Option.bind_some, ↓reduceIte, pendingTxCheckEvent, evalAssigns, h1, h2]
    dsimp only [env]
    simp only [fieldTy_phase, fieldTy_lastAction, Ty.conforms, STy.conforms,
      enumSize_phase, enumSize_action, enumV, hph', hact', decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
    rfl
  · simp only [hp, ↓reduceIte]
    let env : Env := ⟨M, p, enc x, [("hasPreparedServiceTx", boolV argPrepared)], []⟩
    have hg : eval env pendingTxCheckEvent.guard = some (boolV false) := by
      simp only [pendingTxCheckEvent, phaseIs, eqEnum, f, env]
      rw [eval_eq_enum (by rfl) (by rfl)]; simp [beq_eq_false_iff_ne.mpr hp]
    rw [step, findEvent_pendingTxCheck]
    simp only [pendingTxCheckEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      boolV, Option.bind_some, Option.map_some, ↓reduceIte]
    change (eval env pendingTxCheckEvent.guard).bind _ = none
    rw [hg]; rfl

theorem step_inspectApplied (p : Params) (x : RS) (hb : Bounds p x) (appliedOk : Bool) :
    step M p (enc x) ⟨"inspectApplied", [boolV appliedOk]⟩ =
    if x.phase = 2 ∧
        ((x.domainCommitted || appliedOk) && !x.domainCommitted = true → x.commitCount + 1 ≤ p "maxOps") then
      some (enc (nextInspectApplied x appliedOk))
    else none := by
  by_cases hp : x.phase = 2
  · let env : Env := ⟨M, p, enc x, [("appliedOk", boolV appliedOk)], []⟩
    have heff : eval env effAppliedExpr = some (boolV (x.domainCommitted || appliedOk)) :=
      eval_or_bool (by rfl) (by rfl)
    have h1 : eval env (.ite effAppliedExpr (phaseLit "running") (phaseLit "needCheckPending")) =
        some (enumV (nextInspectApplied x appliedOk).phase) :=
      eval_ite_enum heff (by rfl) (by rfl)
    have h2 : eval env (.ite effAppliedExpr (actLit "finishApplied") (actLit "checkGatePending")) =
        some (enumV (nextInspectApplied x appliedOk).lastAction) :=
      eval_ite_enum heff (by rfl) (by rfl)
    have h3 : eval env (.ite effAppliedExpr tt (f "domainCommitted")) =
        some (boolV (nextInspectApplied x appliedOk).domainCommitted) :=
      eval_ite_bool heff (by rfl) (by rfl)
    have h4 : eval env (.ite (andE effAppliedExpr (notE (f "domainCommitted"))) (incNat "commitCount") (f "commitCount")) =
        some (natV (nextInspectApplied x appliedOk).commitCount) :=
      eval_ite_nat (eval_and_bool heff (eval_not_bool (by rfl))) (eval_add_nat (by rfl) (by rfl)) (by rfl)
    have hph' : (nextInspectApplied x appliedOk).phase < 7 := by dsimp [nextInspectApplied]; split <;> omega
    have hact' : (nextInspectApplied x appliedOk).lastAction < 17 := by dsimp [nextInspectApplied]; split <;> omega
    have hg : eval env inspectAppliedEvent.guard = some (boolV true) := by
      simp only [inspectAppliedEvent, phaseIs, eqEnum, f, env]
      rw [eval_eq_enum (by rfl) (by rfl)]; simp [hp]
    by_cases hcc : ((x.domainCommitted || appliedOk) && !x.domainCommitted = true → x.commitCount + 1 ≤ p "maxOps")
    · have hcond : x.phase = 2 ∧ ((x.domainCommitted || appliedOk) && !x.domainCommitted = true → x.commitCount + 1 ≤ p "maxOps") := ⟨hp, hcc⟩
      rw [ite_eq_left_of_eq_true _ _ (eq_true hcond)]
      have hcc' : (nextInspectApplied x appliedOk).commitCount ≤ p "maxOps" := by
        dsimp [nextInspectApplied]; split
        · rename_i hc; exact hcc hc
        · exact hb.commits
      rw [step, findEvent_inspectApplied]
      simp only [inspectAppliedEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        boolV, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env inspectAppliedEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env inspectAppliedEvent.assigns) else none) = _
      rw [hg]
      simp only [Option.bind_some, ↓reduceIte, inspectAppliedEvent, evalAssigns, h1, h2, h3, h4]
      dsimp only [env]
      simp only [fieldTy_phase, fieldTy_lastAction, fieldTy_domainCommitted, fieldTy_commitCount,
        Ty.conforms, STy.conforms, enumSize_phase, enumSize_action,
        enumV, boolV, natV, hph', hact', hcc', decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
      rfl
    · have hnot : ¬(x.phase = 2 ∧ ((x.domainCommitted || appliedOk) && !x.domainCommitted = true → x.commitCount + 1 ≤ p "maxOps")) := fun h => hcc h.2
      simp only [hnot, ↓reduceIte]
      have hcc' : ¬((nextInspectApplied x appliedOk).commitCount ≤ p "maxOps") := by
        dsimp [nextInspectApplied]; split
        · rename_i hc; intro hle; exact hcc (fun _ => hle)
        · rename_i hc; exact absurd (fun h => absurd h hc) hcc
      rw [step, findEvent_inspectApplied]
      simp only [inspectAppliedEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        boolV, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env inspectAppliedEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env inspectAppliedEvent.assigns) else none) = none
      rw [hg]
      simp only [Option.bind_some, ↓reduceIte, inspectAppliedEvent, evalAssigns, h1, h2, h3, h4]
      dsimp only [env]
      simp only [fieldTy_phase, fieldTy_lastAction, fieldTy_domainCommitted, fieldTy_commitCount,
        Ty.conforms, STy.conforms, enumSize_phase, enumSize_action,
        enumV, boolV, natV, hph', hact', hcc', decide_true, decide_false, Option.bind_some, Option.map_some, ↓reduceIte]
      rfl
  · have hnot : ¬(x.phase = 2 ∧ ((x.domainCommitted || appliedOk) && !x.domainCommitted = true → x.commitCount + 1 ≤ p "maxOps")) := fun h => hp h.1
    simp only [hnot, ↓reduceIte]
    let env : Env := ⟨M, p, enc x, [("appliedOk", boolV appliedOk)], []⟩
    have hg : eval env inspectAppliedEvent.guard = some (boolV false) := by
      simp only [inspectAppliedEvent, phaseIs, eqEnum, f, env]
      rw [eval_eq_enum (by rfl) (by rfl)]; simp [beq_eq_false_iff_ne.mpr hp]
    rw [step, findEvent_inspectApplied]
    simp only [inspectAppliedEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      boolV, Option.bind_some, Option.map_some, ↓reduceIte]
    change (eval env inspectAppliedEvent.guard).bind _ = none
    rw [hg]; rfl

theorem step_gateCheckPending (p : Params) (x : RS) (hb : Bounds p x) (checkOk : Bool) :
    step M p (enc x) ⟨"gateCheckPending", [boolV checkOk]⟩ =
    if x.phase = 3 ∧ (checkOk && x.domainCommitted = true → x.postCommitRuns + 1 ≤ p "maxOps") then
      some (enc (nextGateCheckPending x checkOk))
    else none := by
  by_cases hp : x.phase = 3
  · let env : Env := ⟨M, p, enc x, [("checkOk", boolV checkOk)], []⟩
    have h1 : eval env (.ite (a "checkOk") (phaseLit "running") (phaseLit "idle")) =
        some (enumV (nextGateCheckPending x checkOk).phase) :=
      eval_ite_enum (by rfl) (by rfl) (by rfl)
    have h2 : eval env (.ite (a "checkOk") (actLit "runDomain") (actLit "refuseCheck")) =
        some (enumV (nextGateCheckPending x checkOk).lastAction) :=
      eval_ite_enum (by rfl) (by rfl) (by rfl)
    have h3 : eval env (.ite (andE (a "checkOk") (f "domainCommitted")) (incNat "postCommitRuns") (f "postCommitRuns")) =
        some (natV (nextGateCheckPending x checkOk).postCommitRuns) :=
      eval_ite_nat (eval_and_bool (by rfl) (by rfl)) (eval_add_nat (by rfl) (by rfl)) (by rfl)
    have hph' : (nextGateCheckPending x checkOk).phase < 7 := by dsimp [nextGateCheckPending]; split <;> omega
    have hact' : (nextGateCheckPending x checkOk).lastAction < 17 := by dsimp [nextGateCheckPending]; split <;> omega
    have hg : eval env gateCheckPendingEvent.guard = some (boolV true) := by
      simp only [gateCheckPendingEvent, phaseIs, eqEnum, f, env]
      rw [eval_eq_enum (by rfl) (by rfl)]; simp [hp]
    by_cases hpr : (checkOk && x.domainCommitted = true → x.postCommitRuns + 1 ≤ p "maxOps")
    · have hcond : x.phase = 3 ∧ (checkOk && x.domainCommitted = true → x.postCommitRuns + 1 ≤ p "maxOps") := ⟨hp, hpr⟩
      rw [ite_eq_left_of_eq_true _ _ (eq_true hcond)]
      have hpr' : (nextGateCheckPending x checkOk).postCommitRuns ≤ p "maxOps" := by
        dsimp [nextGateCheckPending]; split
        · rename_i hc; exact hpr hc
        · exact hb.postRuns
      rw [step, findEvent_gateCheckPending]
      simp only [gateCheckPendingEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        boolV, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env gateCheckPendingEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env gateCheckPendingEvent.assigns) else none) = _
      rw [hg]
      simp only [Option.bind_some, ↓reduceIte, gateCheckPendingEvent, evalAssigns, h1, h2, h3]
      dsimp only [env]
      simp only [fieldTy_phase, fieldTy_lastAction, fieldTy_postCommitRuns,
        Ty.conforms, STy.conforms, enumSize_phase, enumSize_action,
        enumV, natV, hph', hact', hpr', decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
      rfl
    · have hnot : ¬(x.phase = 3 ∧ (checkOk && x.domainCommitted = true → x.postCommitRuns + 1 ≤ p "maxOps")) := fun h => hpr h.2
      simp only [hnot, ↓reduceIte]
      have hpr' : ¬((nextGateCheckPending x checkOk).postCommitRuns ≤ p "maxOps") := by
        dsimp [nextGateCheckPending]; split
        · rename_i hc; intro hle; exact hpr (fun _ => hle)
        · rename_i hc; exact absurd (fun h => absurd h hc) hpr
      rw [step, findEvent_gateCheckPending]
      simp only [gateCheckPendingEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        boolV, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env gateCheckPendingEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env gateCheckPendingEvent.assigns) else none) = none
      rw [hg]
      simp only [Option.bind_some, ↓reduceIte, gateCheckPendingEvent, evalAssigns, h1, h2, h3]
      dsimp only [env]
      simp only [fieldTy_phase, fieldTy_lastAction, fieldTy_postCommitRuns,
        Ty.conforms, STy.conforms, enumSize_phase, enumSize_action,
        enumV, natV, hph', hact', hpr', decide_true, decide_false, Option.bind_some, Option.map_some, ↓reduceIte]
      rfl
  · have hnot : ¬(x.phase = 3 ∧ (checkOk && x.domainCommitted = true → x.postCommitRuns + 1 ≤ p "maxOps")) := fun h => hp h.1
    simp only [hnot, ↓reduceIte]
    let env : Env := ⟨M, p, enc x, [("checkOk", boolV checkOk)], []⟩
    have hg : eval env gateCheckPendingEvent.guard = some (boolV false) := by
      simp only [gateCheckPendingEvent, phaseIs, eqEnum, f, env]
      rw [eval_eq_enum (by rfl) (by rfl)]; simp [beq_eq_false_iff_ne.mpr hp]
    rw [step, findEvent_gateCheckPending]
    simp only [gateCheckPendingEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      boolV, Option.bind_some, Option.map_some, ↓reduceIte]
    change (eval env gateCheckPendingEvent.guard).bind _ = none
    rw [hg]; rfl

theorem step_gateCheckNew (p : Params) (x : RS) (hb : Bounds p x) (checkOk : Bool) :
    step M p (enc x) ⟨"gateCheckNew", [boolV checkOk]⟩ =
    if x.phase = 4 ∧
        ((checkOk && (x.slotMode == 0) && x.domainCommitted) = true → x.postCommitRuns + 1 ≤ p "maxOps") then
      some (enc (nextGateCheckNew x checkOk))
    else none := by
  by_cases hp : x.phase = 4
  · let env : Env := ⟨M, p, enc x, [("checkOk", boolV checkOk)], []⟩
    have hsc : eval env (andE (a "checkOk") (modeIs (f "slotMode") "scoped")) =
        some (boolV (checkOk && (x.slotMode == 0))) :=
      eval_and_bool (by rfl) (eval_eq_enum (by rfl) (by rfl))
    have hlv : eval env (modeIs (f "slotMode") "liveSlot") = some (boolV (x.slotMode == 1)) :=
      eval_eq_enum (by rfl) (by rfl)
    have h1 : eval env (.ite (andE (a "checkOk") (modeIs (f "slotMode") "scoped"))
        (.enumLit "slotStatus" "pending") (f "slotStatus")) =
        some (enumV (nextGateCheckNew x checkOk).slotStatus) :=
      eval_ite_enum hsc (by rfl) (by rfl)
    have h2 : eval env (.ite (andE (a "checkOk") (modeIs (f "slotMode") "scoped")) tt (f "slotKeyMatch")) =
        some (boolV (nextGateCheckNew x checkOk).slotKeyMatch) :=
      eval_ite_bool hsc (by rfl) (by rfl)
    have h3 : eval env (.ite (andE (a "checkOk") (modeIs (f "slotMode") "scoped")) tt (f "slotOpDigestMatch")) =
        some (boolV (nextGateCheckNew x checkOk).slotOpDigestMatch) :=
      eval_ite_bool hsc (by rfl) (by rfl)
    have h4 : eval env (.ite (andE (a "checkOk") (modeIs (f "slotMode") "scoped")) tt (f "slotSchemaCurrent")) =
        some (boolV (nextGateCheckNew x checkOk).slotSchemaCurrent) :=
      eval_ite_bool hsc (by rfl) (by rfl)
    have h5 : eval env (.ite (andE (a "checkOk") (modeIs (f "slotMode") "scoped")) ff (f "slotIsConfirm200")) =
        some (boolV (nextGateCheckNew x checkOk).slotIsConfirm200) :=
      eval_ite_bool hsc (by rfl) (by rfl)
    have h6 : eval env (.ite (andE (a "checkOk") (modeIs (f "slotMode") "scoped")) ff (f "committedDone")) =
        some (boolV (nextGateCheckNew x checkOk).committedDone) :=
      eval_ite_bool hsc (by rfl) (by rfl)
    have h7 : eval env (.ite (andE (a "checkOk") (modeIs (f "slotMode") "scoped")) ff (f "committedMatch")) =
        some (boolV (nextGateCheckNew x checkOk).committedMatch) :=
      eval_ite_bool hsc (by rfl) (by rfl)
    have h8 : eval env (.ite (andE (a "checkOk") (modeIs (f "slotMode") "scoped")) ff (f "confirmPublished")) =
        some (boolV (nextGateCheckNew x checkOk).confirmPublished) :=
      eval_ite_bool hsc (by rfl) (by rfl)
    have h9 : eval env (.ite (notE (a "checkOk")) (phaseLit "idle")
        (.ite (modeIs (f "slotMode") "liveSlot") (phaseLit "needSlotTxCheck") (phaseLit "running"))) =
        some (enumV (nextGateCheckNew x checkOk).phase) :=
      eval_ite_enum (eval_not_bool (by rfl)) (by rfl) (eval_ite_enum hlv (by rfl) (by rfl))
    have h10 : eval env (.ite (notE (a "checkOk")) (actLit "refuseCheck")
        (.ite (modeIs (f "slotMode") "liveSlot") (actLit "checkSlotPendingTx") (actLit "runDomain"))) =
        some (enumV (nextGateCheckNew x checkOk).lastAction) :=
      eval_ite_enum (eval_not_bool (by rfl)) (by rfl) (eval_ite_enum hlv (by rfl) (by rfl))
    have h11 : eval env (.ite (andE (a "checkOk") (andE (modeIs (f "slotMode") "scoped") (f "domainCommitted")))
        (incNat "postCommitRuns") (f "postCommitRuns")) =
        some (natV (nextGateCheckNew x checkOk).postCommitRuns) := by
      dsimp [nextGateCheckNew]
      rw [Bool.and_assoc]
      exact eval_ite_nat (eval_and_bool (by rfl) (eval_and_bool (eval_eq_enum (by rfl) (by rfl)) (by rfl)))
        (eval_add_nat (by rfl) (by rfl)) (by rfl)
    have hst' : (nextGateCheckNew x checkOk).slotStatus < 3 := by
      dsimp [nextGateCheckNew]; exact cond_lt_of_ite (by omega) hb.status
    have hph' : (nextGateCheckNew x checkOk).phase < 7 := by dsimp [nextGateCheckNew]; repeat (split <;> try omega)
    have hact' : (nextGateCheckNew x checkOk).lastAction < 17 := by dsimp [nextGateCheckNew]; repeat (split <;> try omega)
    have hg : eval env gateCheckNewEvent.guard = some (boolV true) := by
      simp only [gateCheckNewEvent, phaseIs, eqEnum, f, env]
      rw [eval_eq_enum (by rfl) (by rfl)]; simp [hp]
    by_cases hpr : ((checkOk && (x.slotMode == 0) && x.domainCommitted) = true → x.postCommitRuns + 1 ≤ p "maxOps")
    · have hcond : x.phase = 4 ∧ ((checkOk && (x.slotMode == 0) && x.domainCommitted) = true → x.postCommitRuns + 1 ≤ p "maxOps") := ⟨hp, hpr⟩
      rw [ite_eq_left_of_eq_true _ _ (eq_true hcond)]
      have hpr' : (nextGateCheckNew x checkOk).postCommitRuns ≤ p "maxOps" := by
        dsimp [nextGateCheckNew]; split
        · rename_i hc; exact hpr hc
        · exact hb.postRuns
      rw [step, findEvent_gateCheckNew]
      simp only [gateCheckNewEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        boolV, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env gateCheckNewEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env gateCheckNewEvent.assigns) else none) = _
      rw [hg]
      simp only [Option.bind_some, ↓reduceIte, gateCheckNewEvent, evalAssigns,
        h1, h2, h3, h4, h5, h6, h7, h8, h9, h10, h11]
      dsimp only [env]
      simp only [fieldTy_slotStatus, fieldTy_slotKeyMatch, fieldTy_slotOpDigestMatch, fieldTy_slotSchemaCurrent,
        fieldTy_slotIsConfirm200, fieldTy_committedDone, fieldTy_committedMatch, fieldTy_confirmPublished,
        fieldTy_phase, fieldTy_lastAction, fieldTy_postCommitRuns,
        Ty.conforms, STy.conforms, enumSize_slotStatus, enumSize_phase, enumSize_action,
        enumV, boolV, natV, hst', hph', hact', hpr', decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
      rfl
    · have hnot : ¬(x.phase = 4 ∧ ((checkOk && (x.slotMode == 0) && x.domainCommitted) = true → x.postCommitRuns + 1 ≤ p "maxOps")) := fun h => hpr h.2
      simp only [hnot, ↓reduceIte]
      have hpr' : ¬((nextGateCheckNew x checkOk).postCommitRuns ≤ p "maxOps") := by
        dsimp [nextGateCheckNew]; split
        · rename_i hc; intro hle; exact hpr (fun _ => hle)
        · rename_i hc; exact absurd (fun h => absurd h hc) hpr
      rw [step, findEvent_gateCheckNew]
      simp only [gateCheckNewEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        boolV, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env gateCheckNewEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env gateCheckNewEvent.assigns) else none) = none
      rw [hg]
      simp only [Option.bind_some, ↓reduceIte, gateCheckNewEvent, evalAssigns,
        h1, h2, h3, h4, h5, h6, h7, h8, h9, h10, h11]
      dsimp only [env]
      simp only [fieldTy_slotStatus, fieldTy_slotKeyMatch, fieldTy_slotOpDigestMatch, fieldTy_slotSchemaCurrent,
        fieldTy_slotIsConfirm200, fieldTy_committedDone, fieldTy_committedMatch, fieldTy_confirmPublished,
        fieldTy_phase, fieldTy_lastAction, fieldTy_postCommitRuns,
        Ty.conforms, STy.conforms, enumSize_slotStatus, enumSize_phase, enumSize_action,
        enumV, boolV, natV, hst', hph', hact', hpr', decide_true, decide_false, Option.bind_some, Option.map_some, ↓reduceIte]
      rfl
  · have hnot : ¬(x.phase = 4 ∧ ((checkOk && (x.slotMode == 0) && x.domainCommitted) = true → x.postCommitRuns + 1 ≤ p "maxOps")) := fun h => hp h.1
    simp only [hnot, ↓reduceIte]
    let env : Env := ⟨M, p, enc x, [("checkOk", boolV checkOk)], []⟩
    have hg : eval env gateCheckNewEvent.guard = some (boolV false) := by
      simp only [gateCheckNewEvent, phaseIs, eqEnum, f, env]
      rw [eval_eq_enum (by rfl) (by rfl)]; simp [beq_eq_false_iff_ne.mpr hp]
    rw [step, findEvent_gateCheckNew]
    simp only [gateCheckNewEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      boolV, Option.bind_some, Option.map_some, ↓reduceIte]
    change (eval env gateCheckNewEvent.guard).bind _ = none
    rw [hg]; rfl

theorem step_slotPendingTxCheck (p : Params) (x : RS) (hb : Bounds p x) (argPrepared : Bool) :
    step M p (enc x) ⟨"slotPendingTxCheck", [boolV argPrepared]⟩ =
    if x.phase = 5 ∧
        ((!(x.hasPreparedServiceTx || argPrepared) && (x.slotStatus == 0) && x.domainCommitted) = true →
          x.postCommitRuns + 1 ≤ p "maxOps") then
      some (enc (nextSlotPendingTxCheck x argPrepared))
    else none := by
  by_cases hp : x.phase = 5
  · let env : Env := ⟨M, p, enc x, [("hasPreparedServiceTx", boolV argPrepared)], []⟩
    have heff : eval env effPreparedExpr = some (boolV (x.hasPreparedServiceTx || argPrepared)) :=
      eval_or_bool (by rfl) (by rfl)
    have hneff : eval env (notE effPreparedExpr) = some (boolV (!(x.hasPreparedServiceTx || argPrepared))) :=
      eval_not_bool heff
    have hover : eval env (statusNe (f "slotStatus") "none") = some (boolV (x.slotStatus != 0)) :=
      eval_ne_enum (by rfl) (by rfl)
    have h1 : eval env (.ite (notE effPreparedExpr) (orE (f "slotOverwritten") (statusNe (f "slotStatus") "none")) (f "slotOverwritten")) =
        some (boolV (nextSlotPendingTxCheck x argPrepared).slotOverwritten) :=
      eval_ite_bool hneff (eval_or_bool (by rfl) hover) (by rfl)
    have h2 : eval env (.ite (notE effPreparedExpr) (.enumLit "slotStatus" "pending") (f "slotStatus")) =
        some (enumV (nextSlotPendingTxCheck x argPrepared).slotStatus) :=
      eval_ite_enum hneff (by rfl) (by rfl)
    have h3 : eval env (.ite (notE effPreparedExpr) tt (f "slotKeyMatch")) =
        some (boolV (nextSlotPendingTxCheck x argPrepared).slotKeyMatch) :=
      eval_ite_bool hneff (by rfl) (by rfl)
    have h4 : eval env (.ite (notE effPreparedExpr) tt (f "slotOpDigestMatch")) =
        some (boolV (nextSlotPendingTxCheck x argPrepared).slotOpDigestMatch) :=
      eval_ite_bool hneff (by rfl) (by rfl)
    have h5 : eval env (.ite (notE effPreparedExpr) tt (f "slotSchemaCurrent")) =
        some (boolV (nextSlotPendingTxCheck x argPrepared).slotSchemaCurrent) :=
      eval_ite_bool hneff (by rfl) (by rfl)
    have h6 : eval env (.ite (notE effPreparedExpr) ff (f "slotIsConfirm200")) =
        some (boolV (nextSlotPendingTxCheck x argPrepared).slotIsConfirm200) :=
      eval_ite_bool hneff (by rfl) (by rfl)
    have h7 : eval env (.ite (notE effPreparedExpr) ff (f "committedDone")) =
        some (boolV (nextSlotPendingTxCheck x argPrepared).committedDone) :=
      eval_ite_bool hneff (by rfl) (by rfl)
    have h8 : eval env (.ite (notE effPreparedExpr) ff (f "committedMatch")) =
        some (boolV (nextSlotPendingTxCheck x argPrepared).committedMatch) :=
      eval_ite_bool hneff (by rfl) (by rfl)
    have h9 : eval env (.ite (notE effPreparedExpr) ff (f "confirmPublished")) =
        some (boolV (nextSlotPendingTxCheck x argPrepared).confirmPublished) :=
      eval_ite_bool hneff (by rfl) (by rfl)
    have h10 : eval env (.ite (andE (notE effPreparedExpr) (statusNe (f "slotStatus") "none")) ff (f "domainCommitted")) =
        some (boolV (nextSlotPendingTxCheck x argPrepared).domainCommitted) :=
      eval_ite_bool (eval_and_bool hneff hover) (by rfl) (by rfl)
    have h10b : eval env (.ite (andE (notE effPreparedExpr) (statusNe (f "slotStatus") "none")) (.natLit 0) (f "commitCount")) =
        some (natV (nextSlotPendingTxCheck x argPrepared).commitCount) :=
      eval_ite_nat (eval_and_bool hneff hover) (by rfl) (by rfl)
    have h11 : eval env (.ite effPreparedExpr (phaseLit "idle") (phaseLit "running")) =
        some (enumV (nextSlotPendingTxCheck x argPrepared).phase) :=
      eval_ite_enum heff (by rfl) (by rfl)
    have h12 : eval env (.ite effPreparedExpr (actLit "refusePendingTx") (actLit "runDomain")) =
        some (enumV (nextSlotPendingTxCheck x argPrepared).lastAction) :=
      eval_ite_enum heff (by rfl) (by rfl)
    have h13 : eval env (.ite (andE (notE effPreparedExpr) (statusNe (f "slotStatus") "none")) (.natLit 0)
        (.ite (andE (notE effPreparedExpr) (andE (statusIs (f "slotStatus") "none") (f "domainCommitted")))
          (incNat "postCommitRuns") (f "postCommitRuns"))) =
        some (natV (nextSlotPendingTxCheck x argPrepared).postCommitRuns) := by
      dsimp [nextSlotPendingTxCheck]
      rw [Bool.and_assoc]
      exact eval_ite_nat (eval_and_bool hneff hover) (by rfl)
        (eval_ite_nat (eval_and_bool hneff (eval_and_bool (eval_eq_enum (by rfl) (by rfl)) (by rfl)))
          (eval_add_nat (by rfl) (by rfl)) (by rfl))
    have hcc' : (nextSlotPendingTxCheck x argPrepared).commitCount ≤ p "maxOps" := by
      dsimp [nextSlotPendingTxCheck]; split
      · exact Nat.zero_le _
      · exact hb.commits
    have hst' : (nextSlotPendingTxCheck x argPrepared).slotStatus < 3 := by
      dsimp [nextSlotPendingTxCheck]; exact cond_lt_of_ite (by omega) hb.status
    have hph' : (nextSlotPendingTxCheck x argPrepared).phase < 7 := by dsimp [nextSlotPendingTxCheck]; split <;> omega
    have hact' : (nextSlotPendingTxCheck x argPrepared).lastAction < 17 := by dsimp [nextSlotPendingTxCheck]; split <;> omega
    have hg : eval env slotPendingTxCheckEvent.guard = some (boolV true) := by
      simp only [slotPendingTxCheckEvent, phaseIs, eqEnum, f, env]
      rw [eval_eq_enum (by rfl) (by rfl)]; simp [hp]
    by_cases hpr : ((!(x.hasPreparedServiceTx || argPrepared) && (x.slotStatus == 0) && x.domainCommitted) = true →
        x.postCommitRuns + 1 ≤ p "maxOps")
    · have hcond : x.phase = 5 ∧ ((!(x.hasPreparedServiceTx || argPrepared) && (x.slotStatus == 0) && x.domainCommitted) = true →
          x.postCommitRuns + 1 ≤ p "maxOps") := ⟨hp, hpr⟩
      rw [ite_eq_left_of_eq_true _ _ (eq_true hcond)]
      have hpr' : (nextSlotPendingTxCheck x argPrepared).postCommitRuns ≤ p "maxOps" := by
        dsimp [nextSlotPendingTxCheck]; split
        · exact Nat.zero_le _
        · split
          · rename_i _ hc; exact hpr hc
          · exact hb.postRuns
      rw [step, findEvent_slotPendingTxCheck]
      simp only [slotPendingTxCheckEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        boolV, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env slotPendingTxCheckEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env slotPendingTxCheckEvent.assigns) else none) = _
      rw [hg]
      simp only [Option.bind_some, ↓reduceIte, slotPendingTxCheckEvent, evalAssigns,
        h1, h2, h3, h4, h5, h6, h7, h8, h9, h10, h10b, h11, h12, h13]
      dsimp only [env]
      simp only [fieldTy_slotOverwritten, fieldTy_slotStatus, fieldTy_slotKeyMatch, fieldTy_slotOpDigestMatch,
        fieldTy_slotSchemaCurrent, fieldTy_slotIsConfirm200, fieldTy_committedDone, fieldTy_committedMatch,
        fieldTy_confirmPublished, fieldTy_domainCommitted, fieldTy_commitCount, fieldTy_phase, fieldTy_lastAction, fieldTy_postCommitRuns,
        Ty.conforms, STy.conforms, enumSize_slotStatus, enumSize_phase, enumSize_action,
        enumV, boolV, natV, hst', hph', hact', hcc', hpr', decide_true, Option.bind_some, Option.map_some, ↓reduceIte]
      rfl
    · have hnot : ¬(x.phase = 5 ∧ ((!(x.hasPreparedServiceTx || argPrepared) && (x.slotStatus == 0) && x.domainCommitted) = true →
          x.postCommitRuns + 1 ≤ p "maxOps")) := fun h => hpr h.2
      simp only [hnot, ↓reduceIte]
      have hpr' : ¬((nextSlotPendingTxCheck x argPrepared).postCommitRuns ≤ p "maxOps") := by
        dsimp [nextSlotPendingTxCheck]; split
        · rename_i hover_t
          have : (!(x.hasPreparedServiceTx || argPrepared) && (x.slotStatus == 0) && x.domainCommitted) = false := by
            cases hst : x.slotStatus <;> simp [hst] at hover_t ⊢
          exact absurd (fun h => by rw [this] at h; cases h) hpr
        · split
          · rename_i _ hc; intro hle; exact hpr (fun _ => hle)
          · rename_i _ hc; exact absurd (fun h => absurd h hc) hpr
      rw [step, findEvent_slotPendingTxCheck]
      simp only [slotPendingTxCheckEvent, flag, bindArgs, Ty.conforms, STy.conforms,
        boolV, Option.bind_some, Option.map_some, ↓reduceIte]
      change (eval env slotPendingTxCheckEvent.guard).bind (fun g =>
        if g = boolV true then Option.map (applyUpdates (enc x)) (evalAssigns env slotPendingTxCheckEvent.assigns) else none) = none
      rw [hg]
      simp only [Option.bind_some, ↓reduceIte, slotPendingTxCheckEvent, evalAssigns,
        h1, h2, h3, h4, h5, h6, h7, h8, h9, h10, h10b, h11, h12, h13]
      dsimp only [env]
      simp only [fieldTy_slotOverwritten, fieldTy_slotStatus, fieldTy_slotKeyMatch, fieldTy_slotOpDigestMatch,
        fieldTy_slotSchemaCurrent, fieldTy_slotIsConfirm200, fieldTy_committedDone, fieldTy_committedMatch,
        fieldTy_confirmPublished, fieldTy_domainCommitted, fieldTy_commitCount, fieldTy_phase, fieldTy_lastAction, fieldTy_postCommitRuns,
        Ty.conforms, STy.conforms, enumSize_slotStatus, enumSize_phase, enumSize_action,
        enumV, boolV, natV, hst', hph', hact', hcc', hpr', decide_true, decide_false, Option.bind_some, Option.map_some, ↓reduceIte]
      rfl
  · have hnot : ¬(x.phase = 5 ∧ ((!(x.hasPreparedServiceTx || argPrepared) && (x.slotStatus == 0) && x.domainCommitted) = true →
        x.postCommitRuns + 1 ≤ p "maxOps")) := fun h => hp h.1
    simp only [hnot, ↓reduceIte]
    let env : Env := ⟨M, p, enc x, [("hasPreparedServiceTx", boolV argPrepared)], []⟩
    have hg : eval env slotPendingTxCheckEvent.guard = some (boolV false) := by
      simp only [slotPendingTxCheckEvent, phaseIs, eqEnum, f, env]
      rw [eval_eq_enum (by rfl) (by rfl)]; simp [beq_eq_false_iff_ne.mpr hp]
    rw [step, findEvent_slotPendingTxCheck]
    simp only [slotPendingTxCheckEvent, flag, bindArgs, Ty.conforms, STy.conforms,
      boolV, Option.bind_some, Option.map_some, ↓reduceIte]
    change (eval env slotPendingTxCheckEvent.guard).bind _ = none
    rw [hg]; rfl

end KanderFormal.Proofs.ServerReceipt
