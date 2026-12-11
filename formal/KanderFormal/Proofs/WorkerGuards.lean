import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.WorkerGuards

/-!
Safety proofs, lazy short-circuit equivalences, negative controls, and
reachability witnesses for the stateless exhaustive decision table
`WorkerGuards`.
-/
namespace KanderFormal.Proofs.WorkerGuards

open KanderFormal KanderFormal.Machines.WorkerGuards KanderFormal.Proofs.Scalar

abbrev M := workerGuardsMachine

theorem wellTyped : M.wellTyped = true := by decide

def cert : SafetyCert M where
  Inv := M.StateConforms
  init := initial_conforms wellTyped
  step := fun _ _ _ _ h hs => step_preserves_conforms h hs

theorem reachable_inv {pm : Params} {s : State} (h : Reachable M pm s) :
    M.StateConforms pm s := cert.reachable h

structure Wg where
  takeAction : Nat
  queueAction : Nat
  runAction : Nat
  settleRead : Nat
  settlePost : Nat
  candidate : Nat
  proposal : Nat
  route : Nat
  refusal : Nat
  send : Nat
  rebuild : Nat
  renewFirst : Nat
  renewView : Nat
  stopGate : Nat
  stopPre : Nat
  stopPost : Nat
  deriving DecidableEq, Repr

def enc (x : Wg) : State :=
  [("takeAction", enumV x.takeAction), ("queueAction", enumV x.queueAction),
    ("runAction", enumV x.runAction), ("settleRead", enumV x.settleRead),
    ("settlePost", enumV x.settlePost), ("candidate", enumV x.candidate),
    ("proposal", enumV x.proposal), ("route", enumV x.route),
    ("refusal", enumV x.refusal), ("send", enumV x.send),
    ("rebuild", enumV x.rebuild), ("renewFirst", enumV x.renewFirst),
    ("renewView", enumV x.renewView), ("stopGate", enumV x.stopGate),
    ("stopPre", enumV x.stopPre), ("stopPost", enumV x.stopPost)]

private def initWg : Wg := ⟨0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0⟩

theorem find_hostTakeOrder : M.findEvent "hostTakeOrder" = some hostTakeOrderEvent := rfl
theorem find_hostQueueOrder : M.findEvent "hostQueueOrder" = some hostQueueOrderEvent := rfl
theorem find_hostRunPrecheck : M.findEvent "hostRunPrecheck" = some hostRunPrecheckEvent := rfl
theorem find_hostSettleInspect : M.findEvent "hostSettleInspect" = some hostSettleInspectEvent := rfl
theorem find_hostSettleFailResult : M.findEvent "hostSettleFailResult" = some hostSettleFailResultEvent := rfl
theorem find_candidateFilter : M.findEvent "candidateFilter" = some candidateFilterEvent := rfl
theorem find_proposalUsability : M.findEvent "proposalUsability" = some proposalUsabilityEvent := rfl
theorem find_routeEligible : M.findEvent "routeEligible" = some routeEligibleEvent := rfl
theorem find_canResolveGate : M.findEvent "canResolveGate" = some canResolveGateEvent := rfl
theorem find_answerRefusalClassify : M.findEvent "answerRefusalClassify" = some answerRefusalClassifyEvent := rfl
theorem find_answerSendClassify : M.findEvent "answerSendClassify" = some answerSendClassifyEvent := rfl
theorem find_fallbackEligible : M.findEvent "fallbackEligible" = some fallbackEligibleEvent := rfl
theorem find_rebuildClassify : M.findEvent "rebuildClassify" = some rebuildClassifyEvent := rfl
theorem find_renewInitial : M.findEvent "renewInitial" = some renewInitialEvent := rfl
theorem find_renewViewCheck : M.findEvent "renewViewCheck" = some renewViewCheckEvent := rfl
theorem find_stopLostGate : M.findEvent "stopLostGate" = some stopLostGateEvent := rfl
theorem find_stopReadyPre : M.findEvent "stopReadyPre" = some stopReadyPreEvent := rfl
theorem find_stopReadyPost : M.findEvent "stopReadyPost" = some stopReadyPostEvent := rfl

theorem sz_hos : M.enumSize "hostOrderState" = some 3 := rfl
theorem sz_hta : M.enumSize "hostTakeAction" = some 3 := rfl
theorem sz_hqa : M.enumSize "hostQueueAction" = some 3 := rfl
theorem sz_hra : M.enumSize "hostRunAction" = some 2 := rfl
theorem sz_hsr : M.enumSize "hostSettleRead" = some 3 := rfl
theorem sz_hsp : M.enumSize "hostSettlePost" = some 3 := rfl
theorem sz_rst : M.enumSize "reqStatus" = some 3 := rfl
theorem sz_cand : M.enumSize "candidateVerdict" = some 3 := rfl
theorem sz_prop : M.enumSize "proposalVerdict" = some 4 := rfl
theorem sz_route : M.enumSize "routeVerdict" = some 3 := rfl
theorem sz_rc : M.enumSize "ansRefusalCode" = some 10 := rfl
theorem sz_rcls : M.enumSize "refusalClass" = some 4 := rfl
theorem sz_ak : M.enumSize "ansKind" = some 3 := rfl
theorem sz_sa : M.enumSize "sendAction" = some 5 := rfl
theorem sz_rrev : M.enumSize "rebuildRev" = some 3 := rfl
theorem sz_rsts : M.enumSize "rebuildStatus" = some 3 := rfl
theorem sz_rnt : M.enumSize "rebuildNote" = some 5 := rfl
theorem sz_ract : M.enumSize "rebuildAction" = some 6 := rfl
theorem sz_rek : M.enumSize "renewErrKind" = some 5 := rfl
theorem sz_rfa : M.enumSize "renewFirstAction" = some 4 := rfl
theorem sz_rva : M.enumSize "renewViewAction" = some 4 := rfl
theorem sz_sga : M.enumSize "stopGateAction" = some 3 := rfl
theorem sz_spa : M.enumSize "stopPreAction" = some 3 := rfl
theorem sz_spo : M.enumSize "stopPostAction" = some 3 := rfl

theorem ct_hos : M.ctorsOf "hostOrderState" = some ["pending", "accepted", "other"] := rfl
theorem ct_hta : M.ctorsOf "hostTakeAction" = some ["skip", "acceptThenQueue", "queueAccepted"] := rfl
theorem ct_hqa : M.ctorsOf "hostQueueAction" = some ["skip", "queueStart", "queueReport"] := rfl
theorem ct_hra : M.ctorsOf "hostRunAction" = some ["proceed", "abort"] := rfl
theorem ct_hsr : M.ctorsOf "hostSettleRead" = some ["drop", "reportFail", "retryBackoff"] := rfl
theorem ct_hsp : M.ctorsOf "hostSettlePost" = some ["dropLogged", "dropSilent", "retryBackoff"] := rfl
theorem ct_rst : M.ctorsOf "reqStatus" = some ["open", "accepted", "other"] := rfl
theorem ct_cand : M.ctorsOf "candidateVerdict" = some ["skip", "deliverOpen", "resumeReserved"] := rfl
theorem ct_prop : M.ctorsOf "proposalVerdict" = some ["usable", "dropAlreadyRejecting", "rejectExpired", "rejectStale"] := rfl
theorem ct_route : M.ctorsOf "routeVerdict" = some ["routeOk", "missingRoute", "routeMismatch"] := rfl
theorem ct_rc : M.ctorsOf "ansRefusalCode" = some ["revisionConflict", "leaseInvalid", "takenOver",
    "claimRequired", "heldByOther", "notFound", "idempotencyMismatch",
    "invalidRequest", "evidenceIncomplete", "other"] := rfl
theorem ct_rcls : M.ctorsOf "refusalClass" = some ["transient", "revisionConflict", "idempotencyMismatch", "deterministic"] := rfl
theorem ct_ak : M.ctorsOf "ansKind" = some ["typed", "result", "rejection"] := rfl
theorem ct_sa : M.ctorsOf "sendAction" = some ["settleOk", "fallback", "dropIdempotency", "dropRefused", "keepTransient"] := rfl
theorem ct_rrev : M.ctorsOf "rebuildRev" = some ["lt2", "eq2", "ge3"] := rfl
theorem ct_rsts : M.ctorsOf "rebuildStatus" = some ["accepted", "rejected", "other"] := rfl
theorem ct_rnt : M.ctorsOf "rebuildNote" = some ["typed", "ackOrUnconfirmed", "stale", "expiredPrefix", "other"] := rfl
theorem ct_ract : M.ctorsOf "rebuildAction" = some ["none", "typedOnly", "resultOnly", "typedAndResult",
    "staleRejection", "expiredRejection"] := rfl
theorem ct_rek : M.ctorsOf "renewErrKind" = some ["none", "takenOver", "leaseRefusal", "revisionConflict", "other"] := rfl
theorem ct_rfa : M.ctorsOf "renewFirstAction" = some ["confirmed", "markLost", "inspectView", "retry"] := rfl
theorem ct_rva : M.ctorsOf "renewViewAction" = some ["retry", "removeReleased", "retryStillStanding", "markLost"] := rfl
theorem ct_sga : M.ctorsOf "stopGateAction" = some ["skip", "checkReadyFirst", "proceedStop"] := rfl
theorem ct_spa : M.ctorsOf "stopPreAction" = some ["deferNoLookup", "lookupFirst", "lookupRetry"] := rfl
theorem ct_spo : M.ctorsOf "stopPostAction" = some ["proceedStop", "recordNotRun", "sealUnresolved"] := rfl

theorem ty_ta : M.fieldTy "takeAction" = some (.scalar (.enum "hostTakeAction")) := rfl
theorem ty_qa : M.fieldTy "queueAction" = some (.scalar (.enum "hostQueueAction")) := rfl
theorem ty_ra : M.fieldTy "runAction" = some (.scalar (.enum "hostRunAction")) := rfl
theorem ty_sr : M.fieldTy "settleRead" = some (.scalar (.enum "hostSettleRead")) := rfl
theorem ty_sp : M.fieldTy "settlePost" = some (.scalar (.enum "hostSettlePost")) := rfl
theorem ty_ca : M.fieldTy "candidate" = some (.scalar (.enum "candidateVerdict")) := rfl
theorem ty_pr : M.fieldTy "proposal" = some (.scalar (.enum "proposalVerdict")) := rfl
theorem ty_ro : M.fieldTy "route" = some (.scalar (.enum "routeVerdict")) := rfl
theorem ty_rf : M.fieldTy "refusal" = some (.scalar (.enum "refusalClass")) := rfl
theorem ty_se : M.fieldTy "send" = some (.scalar (.enum "sendAction")) := rfl
theorem ty_rb : M.fieldTy "rebuild" = some (.scalar (.enum "rebuildAction")) := rfl
theorem ty_r1 : M.fieldTy "renewFirst" = some (.scalar (.enum "renewFirstAction")) := rfl
theorem ty_r2 : M.fieldTy "renewView" = some (.scalar (.enum "renewViewAction")) := rfl
theorem ty_sg : M.fieldTy "stopGate" = some (.scalar (.enum "stopGateAction")) := rfl
theorem ty_s1 : M.fieldTy "stopPre" = some (.scalar (.enum "stopPreAction")) := rfl
theorem ty_s2 : M.fieldTy "stopPost" = some (.scalar (.enum "stopPostAction")) := rfl

macro "wg_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, sz_hos, sz_hta, sz_hqa, sz_hra, sz_hsr, sz_hsp, sz_rst, sz_cand,
      sz_prop, sz_route, sz_rc, sz_rcls, sz_ak, sz_sa, sz_rrev, sz_rsts, sz_rnt, sz_ract,
      sz_rek, sz_rfa, sz_rva, sz_sga, sz_spa, sz_spo,
      ct_hos, ct_hta, ct_hqa, ct_hra, ct_hsr, ct_hsp, ct_rst, ct_cand,
      ct_prop, ct_route, ct_rc, ct_rcls, ct_ak, ct_sa, ct_rrev, ct_rsts, ct_rnt, ct_ract,
      ct_rek, ct_rfa, ct_rva, ct_sga, ct_spa, ct_spo,
      ty_ta, ty_qa, ty_ra, ty_sr, ty_sp, ty_ca, ty_pr, ty_ro, ty_rf, ty_se, ty_rb,
      ty_r1, ty_r2, ty_sg, ty_s1, ty_s2, lookup,
      hosLit, htaLit, hqaLit, hraLit, hsrLit, hspLit, rstLit, candLit, propLit, routeLit,
      rcLit, rclsLit, akLit, saLit, rrevLit, rstsLit, rntLit, ractLit, rekLit, rfaLit,
      rvaLit, sgaLit, spaLit, spoLit,
      boolArg, enumArg, a, tt, eq, ne, andE, orE, notE,
      bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, boolAnd, boolOr, boolNot,
      indexOf, enumV, boolV, evalAssigns, applyUpdates, enc, $ts,*])

/-! ## Host start-order guard specifications -/

theorem hostTakeOrder_spec (pm : Params) (x : Wg) (same : Bool) (st : Nat) (hst : st < 3) :
    step M pm (enc x) ⟨"hostTakeOrder", [boolV same, enumV st]⟩ =
      some (enc { x with takeAction :=
        if !same then 0 else if st = 0 then 1 else if st = 1 then 2 else 0 }) := by
  cases same
  · wg_simp [find_hostTakeOrder, hostTakeOrderEvent, hst]
  · match st, hst with
    | 0, _ | 1, _ | 2, _ => wg_simp [find_hostTakeOrder, hostTakeOrderEvent]

theorem hostTakeOrder_skips_foreign (pm : Params) (x : Wg) (st : Nat) (hst : st < 3) :
    step M pm (enc x) ⟨"hostTakeOrder", [boolV false, enumV st]⟩ =
      some (enc { x with takeAction := 0 }) := by
  rw [hostTakeOrder_spec pm x false st hst]; rfl

theorem hostQueueOrder_spec (pm : Params) (x : Wg) (acc kn ho oq od : Bool) :
    step M pm (enc x) ⟨"hostQueueOrder", [boolV acc, boolV kn, boolV ho, boolV oq, boolV od]⟩ =
      some (enc { x with queueAction :=
        if !acc then 0 else if !kn then 1 else if ho && !oq && od then 2 else 0 }) := by
  cases acc
  · wg_simp [find_hostQueueOrder, hostQueueOrderEvent]
  · cases kn
    · wg_simp [find_hostQueueOrder, hostQueueOrderEvent]
    · cases ho
      · wg_simp [find_hostQueueOrder, hostQueueOrderEvent]
      · cases oq
        · cases od <;> wg_simp [find_hostQueueOrder, hostQueueOrderEvent]
        · wg_simp [find_hostQueueOrder, hostQueueOrderEvent]

theorem hostRunPrecheck_spec (pm : Params) (x : Wg) (ro acc : Bool) :
    step M pm (enc x) ⟨"hostRunPrecheck", [boolV ro, boolV acc]⟩ =
      some (enc { x with runAction := if ro && !acc then 1 else 0 }) := by
  cases ro <;> cases acc <;> wg_simp [find_hostRunPrecheck, hostRunPrecheckEvent]

theorem hostSettleInspect_spec (pm : Params) (x : Wg) (ro rnf acc bd : Bool) :
    step M pm (enc x) ⟨"hostSettleInspect", [boolV ro, boolV rnf, boolV acc, boolV bd]⟩ =
      some (enc { x with settleRead :=
        if ro then (if !acc || bd then 0 else 1) else (if rnf then 0 else 2) }) := by
  cases ro
  · cases rnf <;> wg_simp [find_hostSettleInspect, hostSettleInspectEvent]
  · cases acc <;> cases bd <;> wg_simp [find_hostSettleInspect, hostSettleInspectEvent]

theorem hostSettleInspect_bound_drops (pm : Params) (x : Wg) (rnf acc : Bool) :
    step M pm (enc x) ⟨"hostSettleInspect", [boolV true, boolV rnf, boolV acc, boolV true]⟩ =
      some (enc { x with settleRead := 0 }) := by
  rw [hostSettleInspect_spec]; cases acc <;> rfl

theorem hostSettleFailResult_spec (pm : Params) (x : Wg) (fo fnf : Bool) :
    step M pm (enc x) ⟨"hostSettleFailResult", [boolV fo, boolV fnf]⟩ =
      some (enc { x with settlePost := if fo then 0 else if fnf then 1 else 2 }) := by
  cases fo <;> cases fnf <;> wg_simp [find_hostSettleFailResult, hostSettleFailResultEvent]

/-! ## Delivery and block guard specifications -/

theorem candidateFilter_spec (pm : Params) (x : Wg) (st : Nat) (hst : st < 3) (nm sg ad : Bool) :
    step M pm (enc x) ⟨"candidateFilter", [enumV st, boolV nm, boolV sg, boolV ad]⟩ =
      some (enc { x with candidate :=
        if !sg || ad then 0 else if st = 0 then 1 else if st = 1 && nm then 2 else 0 }) := by
  cases sg
  · wg_simp [find_candidateFilter, candidateFilterEvent, hst]
  · cases ad
    · match st, hst with
      | 0, _ => wg_simp [find_candidateFilter, candidateFilterEvent]
      | 1, _ => cases nm <;> wg_simp [find_candidateFilter, candidateFilterEvent]
      | 2, _ => wg_simp [find_candidateFilter, candidateFilterEvent]
    · wg_simp [find_candidateFilter, candidateFilterEvent, hst]

theorem candidateFilter_legacy_skipped (pm : Params) (x : Wg) (sg ad : Bool) :
    step M pm (enc x) ⟨"candidateFilter", [enumV 1, boolV false, boolV sg, boolV ad]⟩ =
      some (enc { x with candidate := 0 }) := by
  rw [candidateFilter_spec pm x 1 (by decide) false sg ad]
  cases sg <;> cases ad <;> rfl

theorem proposalUsability_spec (pm : Params) (x : Wg) (hd ar exp rm : Bool) :
    step M pm (enc x) ⟨"proposalUsability", [boolV hd, boolV ar, boolV exp, boolV rm]⟩ =
      some (enc { x with proposal :=
        if !hd then 0 else if ar then 1 else if exp then 2 else if !rm then 3 else 0 }) := by
  cases hd
  · wg_simp [find_proposalUsability, proposalUsabilityEvent]
  · cases ar
    · cases exp
      · cases rm <;> wg_simp [find_proposalUsability, proposalUsabilityEvent]
      · wg_simp [find_proposalUsability, proposalUsabilityEvent]
    · wg_simp [find_proposalUsability, proposalUsabilityEvent]

theorem proposalUsability_lazy_no_dispatch (pm : Params) (x : Wg) (ar exp rm : Bool) :
    step M pm (enc x) ⟨"proposalUsability", [boolV false, boolV ar, boolV exp, boolV rm]⟩ =
      some (enc { x with proposal := 0 }) := by
  rw [proposalUsability_spec]; rfl

theorem routeEligible_spec (pm : Params) (x : Wg) (hw hs cw cs : Bool) :
    step M pm (enc x) ⟨"routeEligible", [boolV hw, boolV hs, boolV cw, boolV cs]⟩ =
      some (enc { x with route :=
        if !hw || !hs then 1 else if !cw || !cs then 2 else 0 }) := by
  cases hw
  · wg_simp [find_routeEligible, routeEligibleEvent]
  · cases hs
    · wg_simp [find_routeEligible, routeEligibleEvent]
    · cases cw
      · wg_simp [find_routeEligible, routeEligibleEvent]
      · cases cs <;> wg_simp [find_routeEligible, routeEligibleEvent]

theorem canResolveGate_iff (pm : Params) (x : Wg) (bl tc be pa dr : Bool) :
    (step M pm (enc x) ⟨"canResolveGate", [boolV bl, boolV tc, boolV be, boolV pa, boolV dr]⟩).isSome = true ↔
      (bl = false ∨ tc = true ∨ be = true ∨ pa = true ∨ dr = true) := by
  cases bl
  · wg_simp [find_canResolveGate, canResolveGateEvent]
  · cases tc
    · cases be
      · cases pa
        · cases dr <;> wg_simp [find_canResolveGate, canResolveGateEvent]
        · wg_simp [find_canResolveGate, canResolveGateEvent]
      · wg_simp [find_canResolveGate, canResolveGateEvent]
    · wg_simp [find_canResolveGate, canResolveGateEvent]

/-! ## Answer replay guard specifications -/

theorem answerRefusalClassify_spec (pm : Params) (x : Wg) (ia s5 : Bool) (c : Nat) (hc : c < 10) :
    step M pm (enc x) ⟨"answerRefusalClassify", [boolV ia, boolV s5, enumV c]⟩ =
      some (enc { x with refusal :=
        if !ia || s5 || c = 9 then 0
        else if c = 0 then 1
        else if c = 6 then 2
        else 3 }) := by
  cases ia
  · wg_simp [find_answerRefusalClassify, answerRefusalClassifyEvent, hc]
  · cases s5
    · match c, hc with
      | 0, _ | 1, _ | 2, _ | 3, _ | 4, _ | 5, _ | 6, _ | 7, _ | 8, _ | 9, _ =>
        wg_simp [find_answerRefusalClassify, answerRefusalClassifyEvent]
    · wg_simp [find_answerRefusalClassify, answerRefusalClassifyEvent, hc]

theorem answerRefusalClassify_5xx_always_transient (pm : Params) (x : Wg) (ia : Bool) (c : Nat) (hc : c < 10) :
    step M pm (enc x) ⟨"answerRefusalClassify", [boolV ia, boolV true, enumV c]⟩ =
      some (enc { x with refusal := 0 }) := by
  rw [answerRefusalClassify_spec pm x ia true c hc]; cases ia <;> rfl

theorem answerSendClassify_spec (pm : Params) (x : Wg) (en : Bool) (rf : Nat) (hrf : rf < 4)
    (fb : Bool) (kd : Nat) (hkd : kd < 3) (rb : Bool) :
    step M pm (enc x) ⟨"answerSendClassify", [boolV en, enumV rf, boolV fb, enumV kd, boolV rb]⟩ =
      some (enc { x with send :=
        if en then 0
        else if rf = 1 && fb && kd = 1 && !rb then 1
        else if rf = 2 then 2
        else if rf ≠ 0 then 3
        else 4 }) := by
  cases en
  · match rf, hrf with
    | 0, _ => wg_simp [find_answerSendClassify, answerSendClassifyEvent, hkd]
    | 1, _ =>
      cases fb
      · wg_simp [find_answerSendClassify, answerSendClassifyEvent, hkd]
      · match kd, hkd with
        | 0, _ | 2, _ => wg_simp [find_answerSendClassify, answerSendClassifyEvent]
        | 1, _ => cases rb <;> wg_simp [find_answerSendClassify, answerSendClassifyEvent]
    | 2, _ => wg_simp [find_answerSendClassify, answerSendClassifyEvent, hkd]
    | 3, _ => wg_simp [find_answerSendClassify, answerSendClassifyEvent, hkd]
  · wg_simp [find_answerSendClassify, answerSendClassifyEvent, hrf, hkd]

theorem answerSendClassify_rebuilt_never_fallback (pm : Params) (x : Wg) (en : Bool)
    (rf : Nat) (hrf : rf < 4) (fb : Bool) (kd : Nat) (hkd : kd < 3) :
    ∃ y, step M pm (enc x) ⟨"answerSendClassify", [boolV en, enumV rf, boolV fb, enumV kd, boolV true]⟩ = some (enc y) ∧
      y.send ≠ 1 := by
  rw [answerSendClassify_spec pm x en rf hrf fb kd hkd true]
  refine ⟨_, rfl, ?_⟩
  cases en <;> (try match rf, hrf with | 0, _ | 1, _ | 2, _ | 3, _ => simp) <;> simp

theorem fallbackEligible_iff (pm : Params) (x : Wg) (fd sg sa nt : Bool) :
    (step M pm (enc x) ⟨"fallbackEligible", [boolV fd, boolV sg, boolV sa, boolV nt]⟩).isSome = true ↔
      (fd = true ∧ sg = true ∧ sa = true ∧ nt = true) := by
  cases fd
  · wg_simp [find_fallbackEligible, fallbackEligibleEvent]
  · cases sg
    · wg_simp [find_fallbackEligible, fallbackEligibleEvent]
    · cases sa
      · wg_simp [find_fallbackEligible, fallbackEligibleEvent]
      · cases nt <;> wg_simp [find_fallbackEligible, fallbackEligibleEvent]

macro "rb_simp" : tactic =>
  `(tactic| simp [step, find_rebuildClassify, rebuildClassifyEvent,
      sz_rrev, sz_rsts, sz_rnt, sz_ract, ct_rrev, ct_rsts, ct_rnt, ct_ract, ty_rb, lookup,
      rrevLit, rstsLit, rntLit, ractLit, boolArg, enumArg, a, tt, eq, andE, orE, notE,
      bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, boolAnd, boolOr, boolNot,
      indexOf, enumV, boolV, evalAssigns, applyUpdates, enc])

private theorem rebuildClassify_rv1 (pm : Params) (x : Wg) (st : Nat) (hst : st < 3) (nt : Nat) (hnt : nt < 5) :
    step M pm (enc x) ⟨"rebuildClassify", [boolV true, boolV true, enumV 1, enumV st, enumV nt]⟩ =
      some (enc { x with rebuild :=
        if st = 0 && nt = 0 then 1
        else if st = 0 && nt = 1 then 2
        else if st = 1 && nt = 2 then 4
        else if st = 1 && nt = 3 then 5
        else 0 }) := by
  match st, hst with
  | 0, _ =>
    match nt, hnt with
    | 0, _ | 1, _ | 2, _ | 3, _ | 4, _ => rb_simp
  | 1, _ =>
    match nt, hnt with
    | 0, _ | 1, _ | 2, _ | 3, _ | 4, _ => rb_simp
  | 2, _ =>
    simp [step, find_rebuildClassify, rebuildClassifyEvent, sz_rrev, sz_rsts, sz_rnt, sz_ract,
      ct_rrev, ct_rsts, ct_rnt, ct_ract, ty_rb, lookup, rrevLit, rstsLit, rntLit, ractLit,
      boolArg, enumArg, a, tt, eq, andE, orE, notE, bindArgs, Ty.conforms, STy.conforms,
      eval, evalCmp, boolAnd, boolOr, boolNot, indexOf, enumV, boolV, evalAssigns, applyUpdates,
      enc, hnt]

private theorem rebuildClassify_rv2 (pm : Params) (x : Wg) (st : Nat) (hst : st < 3) (nt : Nat) (hnt : nt < 5) :
    step M pm (enc x) ⟨"rebuildClassify", [boolV true, boolV true, enumV 2, enumV st, enumV nt]⟩ =
      some (enc { x with rebuild :=
        if st = 0 && nt = 0 then 1
        else if st = 0 && nt = 1 then 3
        else if st = 1 && nt = 2 then 4
        else if st = 1 && nt = 3 then 5
        else 0 }) := by
  match st, hst with
  | 0, _ =>
    match nt, hnt with
    | 0, _ | 1, _ | 2, _ | 3, _ | 4, _ => rb_simp
  | 1, _ =>
    match nt, hnt with
    | 0, _ | 1, _ | 2, _ | 3, _ | 4, _ => rb_simp
  | 2, _ =>
    simp [step, find_rebuildClassify, rebuildClassifyEvent, sz_rrev, sz_rsts, sz_rnt, sz_ract,
      ct_rrev, ct_rsts, ct_rnt, ct_ract, ty_rb, lookup, rrevLit, rstsLit, rntLit, ractLit,
      boolArg, enumArg, a, tt, eq, andE, orE, notE, bindArgs, Ty.conforms, STy.conforms,
      eval, evalCmp, boolAnd, boolOr, boolNot, indexOf, enumV, boolV, evalAssigns, applyUpdates,
      enc, hnt]

theorem rebuildClassify_spec (pm : Params) (x : Wg) (sg wr : Bool) (rv : Nat) (hrv : rv < 3)
    (st : Nat) (hst : st < 3) (nt : Nat) (hnt : nt < 5) :
    step M pm (enc x) ⟨"rebuildClassify", [boolV sg, boolV wr, enumV rv, enumV st, enumV nt]⟩ =
      some (enc { x with rebuild :=
        if !sg || !wr || rv = 0 then 0
        else if st = 0 && nt = 0 then 1
        else if st = 0 && nt = 1 then (if rv = 2 then 3 else 2)
        else if st = 1 && nt = 2 then 4
        else if st = 1 && nt = 3 then 5
        else 0 }) := by
  cases sg
  · simp [step, find_rebuildClassify, rebuildClassifyEvent, sz_rrev, sz_rsts, sz_rnt, sz_ract,
      ct_rrev, ct_rsts, ct_rnt, ct_ract, ty_rb, lookup, rrevLit, rstsLit, rntLit, ractLit,
      boolArg, enumArg, a, tt, eq, andE, orE, notE, bindArgs, Ty.conforms, STy.conforms,
      eval, evalCmp, boolAnd, boolOr, boolNot, indexOf, enumV, boolV, evalAssigns, applyUpdates,
      enc, hrv, hst, hnt]
  · cases wr
    · simp [step, find_rebuildClassify, rebuildClassifyEvent, sz_rrev, sz_rsts, sz_rnt, sz_ract,
        ct_rrev, ct_rsts, ct_rnt, ct_ract, ty_rb, lookup, rrevLit, rstsLit, rntLit, ractLit,
        boolArg, enumArg, a, tt, eq, andE, orE, notE, bindArgs, Ty.conforms, STy.conforms,
        eval, evalCmp, boolAnd, boolOr, boolNot, indexOf, enumV, boolV, evalAssigns, applyUpdates,
        enc, hrv, hst, hnt]
    · match rv, hrv with
      | 0, _ =>
        simp [step, find_rebuildClassify, rebuildClassifyEvent, sz_rrev, sz_rsts, sz_rnt, sz_ract,
          ct_rrev, ct_rsts, ct_rnt, ct_ract, ty_rb, lookup, rrevLit, rstsLit, rntLit, ractLit,
          boolArg, enumArg, a, tt, eq, andE, orE, notE, bindArgs, Ty.conforms, STy.conforms,
          eval, evalCmp, boolAnd, boolOr, boolNot, indexOf, enumV, boolV, evalAssigns, applyUpdates,
          enc, hst, hnt]
      | 1, _ => simpa using rebuildClassify_rv1 pm x st hst nt hnt
      | 2, _ => simpa using rebuildClassify_rv2 pm x st hst nt hnt

/-! ## Renewal and lost-agent stop guard specifications -/

theorem renewInitial_spec (pm : Params) (x : Wg) (ek : Nat) (hek : ek < 5) (isInt : Bool) :
    step M pm (enc x) ⟨"renewInitial", [enumV ek, boolV isInt]⟩ =
      some (enc { x with renewFirst :=
        if ek = 0 then 0
        else if ek = 1 then 1
        else if ek = 2 || (isInt && ek = 3) then 2
        else 3 }) := by
  match ek, hek with
  | 0, _ | 1, _ | 2, _ | 4, _ => wg_simp [find_renewInitial, renewInitialEvent]
  | 3, _ => cases isInt <;> wg_simp [find_renewInitial, renewInitialEvent]

theorem renewViewCheck_spec (pm : Params) (x : Wg) (le hc sg cr cs rc : Bool) :
    step M pm (enc x) ⟨"renewViewCheck", [boolV le, boolV hc, boolV sg, boolV cr, boolV cs, boolV rc]⟩ =
      some (enc { x with renewView :=
        if le then 0
        else if hc && sg && cr then 1
        else if hc && sg && cs && !rc then 2
        else 3 }) := by
  cases le
  · cases hc
    · wg_simp [find_renewViewCheck, renewViewCheckEvent]
    · cases sg
      · wg_simp [find_renewViewCheck, renewViewCheckEvent]
      · cases cr
        · cases cs
          · wg_simp [find_renewViewCheck, renewViewCheckEvent]
          · cases rc <;> wg_simp [find_renewViewCheck, renewViewCheckEvent]
        · wg_simp [find_renewViewCheck, renewViewCheckEvent]
  · wg_simp [find_renewViewCheck, renewViewCheckEvent]

/-- Same-generation standing claim on a non-revision-conflict refusal is never
falsely killed (`renewView = retryStillStanding`, 2). -/
theorem renewViewCheck_same_gen_standing_never_kills (pm : Params) (x : Wg) :
    step M pm (enc x) ⟨"renewViewCheck", [boolV false, boolV true, boolV true, boolV false, boolV true, boolV false]⟩ =
      some (enc { x with renewView := 2 }) := by
  rw [renewViewCheck_spec]; rfl

theorem stopLostGate_spec (pm : Params) (x : Wg) (hp hws aa hsa hsr : Bool) :
    step M pm (enc x) ⟨"stopLostGate", [boolV hp, boolV hws, boolV aa, boolV hsa, boolV hsr]⟩ =
      some (enc { x with stopGate :=
        if (!hp && !hws) || aa then 0
        else if !hp && hsa && hsr then 1
        else 2 }) := by
  cases aa
  · cases hp
    · cases hws
      · wg_simp [find_stopLostGate, stopLostGateEvent]
      · cases hsa
        · wg_simp [find_stopLostGate, stopLostGateEvent]
        · cases hsr <;> wg_simp [find_stopLostGate, stopLostGateEvent]
    · wg_simp [find_stopLostGate, stopLostGateEvent]
  · wg_simp [find_stopLostGate, stopLostGateEvent]

theorem stopReadyPre_spec (pm : Params) (x : Wg) (hnr si pa : Bool) :
    step M pm (enc x) ⟨"stopReadyPre", [boolV hnr, boolV si, boolV pa]⟩ =
      some (enc { x with stopPre :=
        if hnr && si && !pa then 0 else if hnr then 2 else 1 }) := by
  cases hnr
  · wg_simp [find_stopReadyPre, stopReadyPreEvent]
  · cases si
    · wg_simp [find_stopReadyPre, stopReadyPreEvent]
    · cases pa <;> wg_simp [find_stopReadyPre, stopReadyPreEvent]

theorem stopReadyPre_same_instance_unadvanced_defers (pm : Params) (x : Wg) :
    step M pm (enc x) ⟨"stopReadyPre", [boolV true, boolV true, boolV false]⟩ =
      some (enc { x with stopPre := 0 }) := by
  rw [stopReadyPre_spec]; rfl

theorem stopReadyPost_spec (pm : Params) (x : Wg) (ir nf : Bool) :
    step M pm (enc x) ⟨"stopReadyPost", [boolV ir, boolV nf]⟩ =
      some (enc { x with stopPost := if !nf then 0 else if ir then 2 else 1 }) := by
  cases nf <;> cases ir <;> wg_simp [find_stopReadyPost, stopReadyPostEvent]

theorem stopReadyPost_retry_not_found_seals (pm : Params) (x : Wg) :
    step M pm (enc x) ⟨"stopReadyPost", [boolV true, boolV true]⟩ =
      some (enc { x with stopPost := 2 }) := by
  rw [stopReadyPost_spec]; rfl

/-! ## Non-empty reachability witnesses -/

theorem witness_guards_reachable :
    Reachable M (fun _ => 0) (enc { initWg with settleRead := 0 }) ∧
    Reachable M (fun _ => 0) (enc { initWg with renewView := 2 }) ∧
    Reachable M (fun _ => 0) (enc { initWg with stopPost := 2 }) := by
  have h0 : Reachable M (fun _ => 0) (enc initWg) := .init
  refine ⟨?_, ?_, ?_⟩
  · exact .step _ h0 (hostSettleInspect_bound_drops (fun _ => 0) initWg false true)
  · exact .step _ h0 (renewViewCheck_same_gen_standing_never_kills (fun _ => 0) initWg)
  · exact .step _ h0 (stopReadyPost_retry_not_found_seals (fun _ => 0) initWg)

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_inv,
  ``hostTakeOrder_spec,
  ``hostTakeOrder_skips_foreign,
  ``hostQueueOrder_spec,
  ``hostRunPrecheck_spec,
  ``hostSettleInspect_spec,
  ``hostSettleInspect_bound_drops,
  ``hostSettleFailResult_spec,
  ``candidateFilter_spec,
  ``candidateFilter_legacy_skipped,
  ``proposalUsability_spec,
  ``proposalUsability_lazy_no_dispatch,
  ``routeEligible_spec,
  ``canResolveGate_iff,
  ``answerRefusalClassify_spec,
  ``answerRefusalClassify_5xx_always_transient,
  ``answerSendClassify_spec,
  ``answerSendClassify_rebuilt_never_fallback,
  ``fallbackEligible_iff,
  ``rebuildClassify_spec,
  ``renewInitial_spec,
  ``renewViewCheck_spec,
  ``renewViewCheck_same_gen_standing_never_kills,
  ``stopLostGate_spec,
  ``stopReadyPre_spec,
  ``stopReadyPre_same_instance_unadvanced_defers,
  ``stopReadyPost_spec,
  ``stopReadyPost_retry_not_found_seals,
  ``witness_guards_reachable
]

end KanderFormal.Proofs.WorkerGuards
