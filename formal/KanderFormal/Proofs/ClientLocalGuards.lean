import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.ClientLocalGuards

/-!
Safety proofs, 13-condition refusal completeness/precedence theorems,
lazy RPC short-circuit proofs, `host forget` fail-closed and protection
theorems, negative controls, and reachability witnesses for
`ClientLocalGuards`.
-/
namespace KanderFormal.Proofs.ClientLocalGuards

open KanderFormal KanderFormal.Machines.ClientLocalGuards KanderFormal.Proofs.Scalar

abbrev M := clientLocalGuardsMachine

theorem wellTyped : M.wellTyped = true := by decide

def cert : SafetyCert M where
  Inv := M.StateConforms
  init := initial_conforms wellTyped
  step := fun _ _ _ _ h hs => step_preserves_conforms h hs

theorem reachable_inv {pm : Params} {s : State} (h : Reachable M pm s) :
    M.StateConforms pm s := cert.reachable h

structure Clg where
  sessionMerge : Nat
  claimCheck : Nat
  bindingCheck : Nat
  coordGroup : Nat
  coordStandalone : Nat
  retainedSource : Nat
  dismissPre : Nat
  dismissPost : Nat
  dismissTarget : Nat
  dismissSend : Nat
  forgetGate : Nat
  forgetProbe : Nat
  forgetPolicy : Nat
  forgetRecord : Nat
  forgetExec : Nat
  deriving DecidableEq, Repr

def enc (x : Clg) : State :=
  [("sessionMerge", enumV x.sessionMerge), ("claimCheck", enumV x.claimCheck),
    ("bindingCheck", enumV x.bindingCheck), ("coordGroup", enumV x.coordGroup),
    ("coordStandalone", enumV x.coordStandalone),
    ("retainedSource", enumV x.retainedSource), ("dismissPre", enumV x.dismissPre),
    ("dismissPost", enumV x.dismissPost), ("dismissTarget", enumV x.dismissTarget),
    ("dismissSend", enumV x.dismissSend),
    ("forgetGate", enumV x.forgetGate), ("forgetProbe", enumV x.forgetProbe),
    ("forgetPolicy", enumV x.forgetPolicy), ("forgetRecord", enumV x.forgetRecord),
    ("forgetExec", enumV x.forgetExec)]

private def initClg : Clg := ⟨0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0⟩

theorem find_credentialHeadCheck : M.findEvent "credentialHeadCheck" = some credentialHeadCheckEvent := rfl
theorem find_credentialSessionMerge : M.findEvent "credentialSessionMerge" = some credentialSessionMergeEvent := rfl
theorem find_stopUnfinishedCheck : M.findEvent "stopUnfinishedCheck" = some stopUnfinishedCheckEvent := rfl
theorem find_requestFailureCheck : M.findEvent "requestFailureCheck" = some requestFailureCheckEvent := rfl
theorem find_retainedClaimCheck : M.findEvent "retainedClaimCheck" = some retainedClaimCheckEvent := rfl
theorem find_retainedBindingCheck : M.findEvent "retainedBindingCheck" = some retainedBindingCheckEvent := rfl
theorem find_coordinatorGroupCheck : M.findEvent "coordinatorGroupCheck" = some coordinatorGroupCheckEvent := rfl
theorem find_coordinatorStandaloneCheck : M.findEvent "coordinatorStandaloneCheck" = some coordinatorStandaloneCheckEvent := rfl
theorem find_retainedSourceCheck : M.findEvent "retainedSourceCheck" = some retainedSourceCheckEvent := rfl
theorem find_dismissScenePreRPC : M.findEvent "dismissScenePreRPC" = some dismissScenePreRPCEvent := rfl
theorem find_dismissRecordPostRPC : M.findEvent "dismissRecordPostRPC" = some dismissRecordPostRPCEvent := rfl
theorem find_dismissTargetPostRPC : M.findEvent "dismissTargetPostRPC" = some dismissTargetPostRPCEvent := rfl
theorem find_dismissPreSend : M.findEvent "dismissPreSend" = some dismissPreSendEvent := rfl
theorem find_forgetRunGate : M.findEvent "forgetRunGate" = some forgetRunGateEvent := rfl
theorem find_forgetDialFailureCheck : M.findEvent "forgetDialFailureCheck" = some forgetDialFailureCheckEvent := rfl
theorem find_forgetProbeClassify : M.findEvent "forgetProbeClassify" = some forgetProbeClassifyEvent := rfl
theorem find_forgetPolicyFile : M.findEvent "forgetPolicyFile" = some forgetPolicyFileEvent := rfl
theorem find_forgetRecordFile : M.findEvent "forgetRecordFile" = some forgetRecordFileEvent := rfl
theorem find_forgetExecuteCheck : M.findEvent "forgetExecuteCheck" = some forgetExecuteCheckEvent := rfl

theorem sz_hgr : M.enumSize "headGenRel" = some 3 := rfl
theorem sz_sma : M.enumSize "sessionMergeAction" = some 3 := rfl
theorem sz_rfc : M.enumSize "reqFailCode" = some 14 := rfl
theorem sz_ccv : M.enumSize "claimCheckVerdict" = some 5 := rfl
theorem sz_bcv : M.enumSize "bindingCheckVerdict" = some 5 := rfl
theorem sz_ccf : M.enumSize "coordCredFault" = some 4 := rfl
theorem sz_cgv : M.enumSize "coordGroupVerdict" = some 7 := rfl
theorem sz_csv : M.enumSize "coordStandaloneVerdict" = some 7 := rfl
theorem sz_rsv : M.enumSize "retainedSourceVerdict" = some 3 := rfl
theorem sz_dpv : M.enumSize "dismissPreVerdict" = some 4 := rfl
theorem sz_dqv : M.enumSize "dismissPostVerdict" = some 3 := rfl
theorem sz_dtv : M.enumSize "dismissTargetVerdict" = some 3 := rfl
theorem sz_dsv : M.enumSize "dismissSendVerdict" = some 4 := rfl
theorem sz_fgv : M.enumSize "forgetGateVerdict" = some 6 := rfl
theorem sz_pds : M.enumSize "probeDnsState" = some 3 := rfl
theorem sz_fpv : M.enumSize "forgetProbeVerdict" = some 4 := rfl
theorem sz_flv : M.enumSize "forgetPolicyVerdict" = some 4 := rfl
theorem sz_ftr : M.enumSize "forgetTree" = some 5 := rfl
theorem sz_frv : M.enumSize "forgetRecordVerdict" = some 10 := rfl
theorem sz_fev : M.enumSize "forgetExecVerdict" = some 3 := rfl

theorem ct_hgr : M.ctorsOf "headGenRel" = some ["lt", "eq", "gt"] := rfl
theorem ct_sma : M.ctorsOf "sessionMergeAction" = some ["useOld", "keepCurrent", "conflict"] := rfl
theorem ct_rfc : M.ctorsOf "reqFailCode" = some ["invalidRequest", "notFound", "revisionConflict",
    "heldByOther", "leaseInvalid", "leaseActive", "claimRequired", "evidenceIncomplete",
    "protocolIncompatible", "idempotencyMismatch", "projectMismatch", "projectNotEmpty",
    "boardRejected", "other"] := rfl
theorem ct_ccv : M.ctorsOf "claimCheckVerdict" = some ["ok", "noClaim", "invalidTaskId",
    "invalidClaimExecId", "foreignClient"] := rfl
theorem ct_bcv : M.ctorsOf "bindingCheckVerdict" = some ["lookupOwn", "checkCoordinator",
    "refuseBoundConflict", "refuseBoundNonDismiss", "refuseBoundCoordMismatch"] := rfl
theorem ct_ccf : M.ctorsOf "coordCredFault" = some ["none", "identityFault", "damagedFault", "otherErr"] := rfl
theorem ct_cgv : M.ctorsOf "coordGroupVerdict" = some ["allow", "mismatch", "damaged",
    "unreadable", "missing", "notGroup", "lost"] := rfl
theorem ct_csv : M.ctorsOf "coordStandaloneVerdict" = some ["allow", "invalidExecId", "unreadable",
    "missing", "damaged", "mismatch", "notInPlan"] := rfl
theorem ct_rsv : M.ctorsOf "retainedSourceVerdict" = some ["useCredential", "useRetainedFile",
    "refuseRetainedMismatch"] := rfl
theorem ct_dpv : M.ctorsOf "dismissPreVerdict" = some ["okExact", "okAgentOnly", "wrongState", "sceneMismatch"] := rfl
theorem ct_dqv : M.ctorsOf "dismissPostVerdict" = some ["ok", "selfClaimed", "recordMismatch"] := rfl
theorem ct_dtv : M.ctorsOf "dismissTargetVerdict" = some ["ok", "noContainer", "sessionInvalid"] := rfl
theorem ct_dsv : M.ctorsOf "dismissSendVerdict" = some ["proceed", "taskChanged", "paneStale", "reverseLookup"] := rfl
theorem ct_fgv : M.ctorsOf "forgetGateVerdict" = some ["refuseInteractive", "refuseConfigured", "outputEmpty",
    "probeThenOutput", "probeThenExecute", "probeConfirmProbeExecute"] := rfl
theorem ct_pds : M.ctorsOf "probeDnsState" = some ["none", "notFound", "other"] := rfl
theorem ct_fpv : M.ctorsOf "forgetProbeVerdict" = some ["reachable", "connected", "notConnected", "refused"] := rfl
theorem ct_flv : M.ctorsOf "forgetPolicyVerdict" = some ["skip", "keepDamaged", "keepDecodeError", "removePolicy"] := rfl
theorem ct_ftr : M.ctorsOf "forgetTree" = some ["executions", "sessions", "cache", "retainedExecutions", "projects"] := rfl
theorem ct_frv : M.ctorsOf "forgetRecordVerdict" = some ["skip", "keepDamaged", "keepIdentityMismatch",
    "keepStopUnfinished", "removeCredential", "removeSession", "removeViewCache",
    "countRetained", "keepDamagedAndProjectDir", "keepProjectDirOnly"] := rfl
theorem ct_fev : M.ctorsOf "forgetExecVerdict" = some ["allowRemove", "refuseIdentity", "refuseStopUnfinished"] := rfl

theorem ty_sm : M.fieldTy "sessionMerge" = some (.scalar (.enum "sessionMergeAction")) := rfl
theorem ty_cc : M.fieldTy "claimCheck" = some (.scalar (.enum "claimCheckVerdict")) := rfl
theorem ty_bc : M.fieldTy "bindingCheck" = some (.scalar (.enum "bindingCheckVerdict")) := rfl
theorem ty_cg : M.fieldTy "coordGroup" = some (.scalar (.enum "coordGroupVerdict")) := rfl
theorem ty_cs : M.fieldTy "coordStandalone" = some (.scalar (.enum "coordStandaloneVerdict")) := rfl
theorem ty_rs : M.fieldTy "retainedSource" = some (.scalar (.enum "retainedSourceVerdict")) := rfl
theorem ty_dp : M.fieldTy "dismissPre" = some (.scalar (.enum "dismissPreVerdict")) := rfl
theorem ty_dq : M.fieldTy "dismissPost" = some (.scalar (.enum "dismissPostVerdict")) := rfl
theorem ty_dt : M.fieldTy "dismissTarget" = some (.scalar (.enum "dismissTargetVerdict")) := rfl
theorem ty_ds : M.fieldTy "dismissSend" = some (.scalar (.enum "dismissSendVerdict")) := rfl
theorem ty_fg : M.fieldTy "forgetGate" = some (.scalar (.enum "forgetGateVerdict")) := rfl
theorem ty_fp : M.fieldTy "forgetProbe" = some (.scalar (.enum "forgetProbeVerdict")) := rfl
theorem ty_fl : M.fieldTy "forgetPolicy" = some (.scalar (.enum "forgetPolicyVerdict")) := rfl
theorem ty_fr : M.fieldTy "forgetRecord" = some (.scalar (.enum "forgetRecordVerdict")) := rfl
theorem ty_fe : M.fieldTy "forgetExec" = some (.scalar (.enum "forgetExecVerdict")) := rfl

macro "clg_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, lookup, boolArg, enumArg, a, tt, eq, ne, andE, orE, notE,
      bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, boolAnd, boolOr, boolNot,
      indexOf, enumV, boolV, evalAssigns, applyUpdates, enc, $ts,*])

/-! ## Credential and request-receipt helper guards -/

theorem credentialHeadCheck_iff (pm : Params) (x : Clg) (gz hh : Bool) (hr : Nat) (hhr : hr < 3) (se : Bool) :
    (step M pm (enc x) ⟨"credentialHeadCheck", [boolV gz, boolV hh, enumV hr, boolV se]⟩).isSome = true ↔
      (gz = false ∧ (hh = false ∨ hr = 0 ∨ (hr = 1 ∧ se = true))) := by
  cases gz
  · cases hh
    · clg_simp [find_credentialHeadCheck, credentialHeadCheckEvent, sz_hgr, ct_hgr, hgrLit, hhr]
    · match hr, hhr with
      | 0, _ | 2, _ => clg_simp [find_credentialHeadCheck, credentialHeadCheckEvent, sz_hgr, ct_hgr, hgrLit]
      | 1, _ => cases se <;> clg_simp [find_credentialHeadCheck, credentialHeadCheckEvent, sz_hgr, ct_hgr, hgrLit]
  · clg_simp [find_credentialHeadCheck, credentialHeadCheckEvent, sz_hgr, ct_hgr, hgrLit, hhr]

theorem credentialSessionMerge_spec (pm : Params) (x : Clg) (ce oe eqv oac cao : Bool) :
    step M pm (enc x) ⟨"credentialSessionMerge", [boolV ce, boolV oe, boolV eqv, boolV oac, boolV cao]⟩ =
      some (enc { x with sessionMerge :=
        if ce || oac then 0 else if oe || eqv || cao then 1 else 2 }) := by
  cases ce
  · cases oac
    · cases oe
      · cases eqv
        · cases cao <;> clg_simp [find_credentialSessionMerge, credentialSessionMergeEvent, sz_sma, ct_sma, ty_sm, smaLit]
        · clg_simp [find_credentialSessionMerge, credentialSessionMergeEvent, sz_sma, ct_sma, ty_sm, smaLit]
      · clg_simp [find_credentialSessionMerge, credentialSessionMergeEvent, sz_sma, ct_sma, ty_sm, smaLit]
    · clg_simp [find_credentialSessionMerge, credentialSessionMergeEvent, sz_sma, ct_sma, ty_sm, smaLit]
  · clg_simp [find_credentialSessionMerge, credentialSessionMergeEvent, sz_sma, ct_sma, ty_sm, smaLit]

theorem stopUnfinishedCheck_iff (pm : Params) (x : Clg) (lo hp hws ta : Bool) :
    (step M pm (enc x) ⟨"stopUnfinishedCheck", [boolV lo, boolV hp, boolV hws, boolV ta]⟩).isSome = true ↔
      (lo = true ∧ (hp = true ∨ hws = true) ∧ ta = false) := by
  cases lo
  · clg_simp [find_stopUnfinishedCheck, stopUnfinishedCheckEvent]
  · cases hp
    · cases hws
      · clg_simp [find_stopUnfinishedCheck, stopUnfinishedCheckEvent]
      · cases ta <;> clg_simp [find_stopUnfinishedCheck, stopUnfinishedCheckEvent]
    · cases ta <;> clg_simp [find_stopUnfinishedCheck, stopUnfinishedCheckEvent]

theorem requestFailureCheck_iff (pm : Params) (x : Clg) (ia : Bool) (c : Nat) (hc : c < 14) :
    (step M pm (enc x) ⟨"requestFailureCheck", [boolV ia, enumV c]⟩).isSome = true ↔
      (ia = true ∧ c ≠ 13) := by
  cases ia
  · clg_simp [find_requestFailureCheck, requestFailureCheckEvent, sz_rfc, ct_rfc, rfcLit, hc]
  · match c, hc with
    | 0, _ | 1, _ | 2, _ | 3, _ | 4, _ | 5, _ | 6, _ | 7, _ | 8, _ | 9, _ | 10, _ | 11, _ | 12, _ | 13, _ =>
      clg_simp [find_requestFailureCheck, requestFailureCheckEvent, sz_rfc, ct_rfc, rfcLit]

/-! ## 13-condition LocalExecutionRefused matrix proofs -/

theorem retainedClaimCheck_spec (pm : Params) (x : Clg) (hc tv ev sc : Bool) :
    step M pm (enc x) ⟨"retainedClaimCheck", [boolV hc, boolV tv, boolV ev, boolV sc]⟩ =
      some (enc { x with claimCheck :=
        if !hc then 1 else if !tv then 2 else if !ev then 3 else if !sc then 4 else 0 }) := by
  cases hc
  · clg_simp [find_retainedClaimCheck, retainedClaimCheckEvent, sz_ccv, ct_ccv, ty_cc, ccvLit]
  · cases tv
    · clg_simp [find_retainedClaimCheck, retainedClaimCheckEvent, sz_ccv, ct_ccv, ty_cc, ccvLit]
    · cases ev
      · clg_simp [find_retainedClaimCheck, retainedClaimCheckEvent, sz_ccv, ct_ccv, ty_cc, ccvLit]
      · cases sc <;> clg_simp [find_retainedClaimCheck, retainedClaimCheckEvent, sz_ccv, ct_ccv, ty_cc, ccvLit]

theorem retainedBindingCheck_spec (pm : Params) (x : Clg) (dm hb bm hc cm : Bool) :
    step M pm (enc x) ⟨"retainedBindingCheck", [boolV dm, boolV hb, boolV bm, boolV hc, boolV cm]⟩ =
      some (enc { x with bindingCheck :=
        if dm && hb && hc && !cm then 2
        else if hb && !bm then
          if !dm then 3 else if !hc || !cm then 4 else 1
        else 0 }) := by
  cases dm
  · cases hb
    · clg_simp [find_retainedBindingCheck, retainedBindingCheckEvent, sz_bcv, ct_bcv, ty_bc, bcvLit]
    · cases bm <;> clg_simp [find_retainedBindingCheck, retainedBindingCheckEvent, sz_bcv, ct_bcv, ty_bc, bcvLit]
  · cases hb
    · clg_simp [find_retainedBindingCheck, retainedBindingCheckEvent, sz_bcv, ct_bcv, ty_bc, bcvLit]
    · cases hc
      · cases bm <;> clg_simp [find_retainedBindingCheck, retainedBindingCheckEvent, sz_bcv, ct_bcv, ty_bc, bcvLit]
      · cases cm
        · clg_simp [find_retainedBindingCheck, retainedBindingCheckEvent, sz_bcv, ct_bcv, ty_bc, bcvLit]
        · cases bm <;> clg_simp [find_retainedBindingCheck, retainedBindingCheckEvent, sz_bcv, ct_bcv, ty_bc, bcvLit]

/-- Exact precedence under dismiss: `bound != "" && coord != "" && coord != bound`
is refused FIRST (`refuseBoundConflict`, 2) even if `boundMatchesClaim = true`. -/
theorem retainedBindingCheck_dismiss_bound_coord_conflict_first (pm : Params) (x : Clg) (bm : Bool) :
    step M pm (enc x) ⟨"retainedBindingCheck", [boolV true, boolV true, boolV bm, boolV true, boolV false]⟩ =
      some (enc { x with bindingCheck := 2 }) := by
  rw [retainedBindingCheck_spec]; rfl

theorem coordinatorGroupCheck_spec (pm : Params) (x : Clg) (cf : Nat) (hcf : cf < 4)
    (fd ig lo : Bool) :
    step M pm (enc x) ⟨"coordinatorGroupCheck", [enumV cf, boolV fd, boolV ig, boolV lo]⟩ =
      some (enc { x with coordGroup :=
        if cf = 1 then 1
        else if cf = 2 then 2
        else if cf = 3 then 3
        else if !fd then 4
        else if !ig then 5
        else if lo then 6
        else 0 }) := by
  match cf, hcf with
  | 1, _ | 2, _ | 3, _ =>
    clg_simp [find_coordinatorGroupCheck, coordinatorGroupCheckEvent, sz_ccf, sz_cgv, ct_ccf, ct_cgv, ty_cg, ccfLit, cgvLit]
  | 0, _ =>
    cases fd
    · clg_simp [find_coordinatorGroupCheck, coordinatorGroupCheckEvent, sz_ccf, sz_cgv, ct_ccf, ct_cgv, ty_cg, ccfLit, cgvLit]
    · cases ig
      · clg_simp [find_coordinatorGroupCheck, coordinatorGroupCheckEvent, sz_ccf, sz_cgv, ct_ccf, ct_cgv, ty_cg, ccfLit, cgvLit]
      · cases lo <;> clg_simp [find_coordinatorGroupCheck, coordinatorGroupCheckEvent, sz_ccf, sz_cgv, ct_ccf, ct_cgv, ty_cg, ccfLit, cgvLit]

theorem coordinatorStandaloneCheck_spec (pm : Params) (x : Clg) (ev re fd dec im ip : Bool) :
    step M pm (enc x) ⟨"coordinatorStandaloneCheck", [boolV ev, boolV re, boolV fd, boolV dec, boolV im, boolV ip]⟩ =
      some (enc { x with coordStandalone :=
        if !ev then 1
        else if re then 2
        else if !fd then 3
        else if !dec then 4
        else if !im then 5
        else if !ip then 6
        else 0 }) := by
  cases ev
  · clg_simp [find_coordinatorStandaloneCheck, coordinatorStandaloneCheckEvent, sz_csv, ct_csv, ty_cs, csvLit]
  · cases re
    · cases fd
      · clg_simp [find_coordinatorStandaloneCheck, coordinatorStandaloneCheckEvent, sz_csv, ct_csv, ty_cs, csvLit]
      · cases dec
        · clg_simp [find_coordinatorStandaloneCheck, coordinatorStandaloneCheckEvent, sz_csv, ct_csv, ty_cs, csvLit]
        · cases im
          · clg_simp [find_coordinatorStandaloneCheck, coordinatorStandaloneCheckEvent, sz_csv, ct_csv, ty_cs, csvLit]
          · cases ip <;> clg_simp [find_coordinatorStandaloneCheck, coordinatorStandaloneCheckEvent, sz_csv, ct_csv, ty_cs, csvLit]
    · clg_simp [find_coordinatorStandaloneCheck, coordinatorStandaloneCheckEvent, sz_csv, ct_csv, ty_cs, csvLit]

/-- Exact standalone allow condition: `coordinatorStandaloneCheck` permits
dismissal (`allow`, 0) IFF the coordinator execution ID is valid, reading
succeeded without error, the session file exists, JSON decoded cleanly,
all 4 identity fields match, and the task ID is listed in the plan. -/
theorem coordinatorStandaloneCheck_allow_iff (pm : Params) (x : Clg) (ev re fd dec im ip : Bool) :
    step M pm (enc x) ⟨"coordinatorStandaloneCheck", [boolV ev, boolV re, boolV fd, boolV dec, boolV im, boolV ip]⟩ =
      some (enc { x with coordStandalone := 0 }) ↔
      (ev = true ∧ re = false ∧ fd = true ∧ dec = true ∧ im = true ∧ ip = true) := by
  rw [coordinatorStandaloneCheck_spec pm x ev re fd dec im ip]
  cases ev <;> cases re <;> cases fd <;> cases dec <;> cases im <;> cases ip <;> simp [enc, enumV]

/-- Highest-priority fail-closed check: an invalid coordinator execution ID is
always refused FIRST (`invalidExecId`, 1), regardless of any downstream flag. -/
theorem coordinatorStandaloneCheck_invalid_exec_id_first (pm : Params) (x : Clg) (re fd dec im ip : Bool) :
    step M pm (enc x) ⟨"coordinatorStandaloneCheck", [boolV false, boolV re, boolV fd, boolV dec, boolV im, boolV ip]⟩ =
      some (enc { x with coordStandalone := 1 }) := by
  rw [coordinatorStandaloneCheck_spec]; rfl

theorem retainedSourceCheck_spec (pm : Params) (x : Clg) (cm dec fm : Bool) :
    step M pm (enc x) ⟨"retainedSourceCheck", [boolV cm, boolV dec, boolV fm]⟩ =
      some (enc { x with retainedSource := if cm then 0 else if dec && fm then 1 else 2 }) := by
  cases cm
  · cases dec
    · clg_simp [find_retainedSourceCheck, retainedSourceCheckEvent, sz_rsv, ct_rsv, ty_rs, rsvLit]
    · cases fm <;> clg_simp [find_retainedSourceCheck, retainedSourceCheckEvent, sz_rsv, ct_rsv, ty_rs, rsvLit]
  · clg_simp [find_retainedSourceCheck, retainedSourceCheckEvent, sz_rsv, ct_rsv, ty_rs, rsvLit]

theorem dismissScenePreRPC_spec (pm : Params) (x : Clg) (sd wm se ao : Bool) :
    step M pm (enc x) ⟨"dismissScenePreRPC", [boolV sd, boolV wm, boolV se, boolV ao]⟩ =
      some (enc { x with dismissPre :=
        if !sd then 2 else if wm && se then 0 else if wm && ao then 1 else 3 }) := by
  cases sd
  · clg_simp [find_dismissScenePreRPC, dismissScenePreRPCEvent, sz_dpv, ct_dpv, ty_dp, dpvLit]
  · cases wm
    · clg_simp [find_dismissScenePreRPC, dismissScenePreRPCEvent, sz_dpv, ct_dpv, ty_dp, dpvLit]
    · cases se
      · cases ao <;> clg_simp [find_dismissScenePreRPC, dismissScenePreRPCEvent, sz_dpv, ct_dpv, ty_dp, dpvLit]
      · clg_simp [find_dismissScenePreRPC, dismissScenePreRPCEvent, sz_dpv, ct_dpv, ty_dp, dpvLit]

/-- Pre-RPC lazy short-circuit: a window mismatch on a done/archived card
always refuses `sceneMismatch` (3) before calling `ExecutionRecord`. -/
theorem dismissScenePreRPC_lazy_mismatch (pm : Params) (x : Clg) (se ao : Bool) :
    step M pm (enc x) ⟨"dismissScenePreRPC", [boolV true, boolV false, boolV se, boolV ao]⟩ =
      some (enc { x with dismissPre := 3 }) := by
  rw [dismissScenePreRPC_spec]; rfl

theorem dismissRecordPostRPC_spec (pm : Params) (x : Clg) (sc rm : Bool) :
    step M pm (enc x) ⟨"dismissRecordPostRPC", [boolV sc, boolV rm]⟩ =
      some (enc { x with dismissPost := if sc then 1 else if !rm then 2 else 0 }) := by
  cases sc
  · cases rm <;> clg_simp [find_dismissRecordPostRPC, dismissRecordPostRPCEvent, sz_dqv, ct_dqv, ty_dq, dqvLit]
  · clg_simp [find_dismissRecordPostRPC, dismissRecordPostRPCEvent, sz_dqv, ct_dqv, ty_dq, dqvLit]

theorem dismissTargetPostRPC_spec (pm : Params) (x : Clg) (cs sv : Bool) :
    step M pm (enc x) ⟨"dismissTargetPostRPC", [boolV cs, boolV sv]⟩ =
      some (enc { x with dismissTarget := if !cs then 1 else if !sv then 2 else 0 }) := by
  cases cs
  · clg_simp [find_dismissTargetPostRPC, dismissTargetPostRPCEvent, sz_dtv, ct_dtv, ty_dt, dtvLit]
  · cases sv <;> clg_simp [find_dismissTargetPostRPC, dismissTargetPostRPCEvent, sz_dtv, ct_dtv, ty_dt, dtvLit]

theorem dismissPreSend_spec (pm : Params) (x : Clg) (tc ps ar : Bool) :
    step M pm (enc x) ⟨"dismissPreSend", [boolV tc, boolV ps, boolV ar]⟩ =
      some (enc { x with dismissSend :=
        if tc then 1 else if ps && !ar then 2 else if ps then 3 else 0 }) := by
  cases tc
  · cases ps
    · clg_simp [find_dismissPreSend, dismissPreSendEvent, sz_dsv, ct_dsv, ty_ds, dsvLit]
    · cases ar <;> clg_simp [find_dismissPreSend, dismissPreSendEvent, sz_dsv, ct_dsv, ty_ds, dsvLit]
  · clg_simp [find_dismissPreSend, dismissPreSendEvent, sz_dsv, ct_dsv, ty_ds, dsvLit]

/-! ## `host forget` probe, plan, and execution protection proofs -/

theorem forgetRunGate_spec (pm : Params) (x : Clg) (y dr jm it tc pe : Bool) :
    step M pm (enc x) ⟨"forgetRunGate", [boolV y, boolV dr, boolV jm, boolV it, boolV tc, boolV pe]⟩ =
      some (enc { x with forgetGate :=
        if !y && !dr && (jm || !it) then 0
        else if tc then 1
        else if pe then 2
        else if dr then 3
        else if y then 4
        else 5 }) := by
  cases y
  · cases dr
    · cases jm
      · cases it
        · clg_simp [find_forgetRunGate, forgetRunGateEvent, sz_fgv, ct_fgv, ty_fg, fgvLit]
        · cases tc
          · cases pe <;> clg_simp [find_forgetRunGate, forgetRunGateEvent, sz_fgv, ct_fgv, ty_fg, fgvLit]
          · clg_simp [find_forgetRunGate, forgetRunGateEvent, sz_fgv, ct_fgv, ty_fg, fgvLit]
      · clg_simp [find_forgetRunGate, forgetRunGateEvent, sz_fgv, ct_fgv, ty_fg, fgvLit]
    · cases tc
      · cases pe <;> clg_simp [find_forgetRunGate, forgetRunGateEvent, sz_fgv, ct_fgv, ty_fg, fgvLit]
      · clg_simp [find_forgetRunGate, forgetRunGateEvent, sz_fgv, ct_fgv, ty_fg, fgvLit]
  · cases tc
    · cases pe
      · cases dr <;> clg_simp [find_forgetRunGate, forgetRunGateEvent, sz_fgv, ct_fgv, ty_fg, fgvLit]
      · clg_simp [find_forgetRunGate, forgetRunGateEvent, sz_fgv, ct_fgv, ty_fg, fgvLit]
    · clg_simp [find_forgetRunGate, forgetRunGateEvent, sz_fgv, ct_fgv, ty_fg, fgvLit]

theorem forgetDialFailureCheck_iff (pm : Params) (x : Clg) (dr res to : Bool) :
    (step M pm (enc x) ⟨"forgetDialFailureCheck", [boolV dr, boolV res, boolV to]⟩).isSome = true ↔
      (dr = true ∨ (res = true ∧ to = true)) := by
  cases dr
  · cases res
    · clg_simp [find_forgetDialFailureCheck, forgetDialFailureCheckEvent]
    · cases to <;> clg_simp [find_forgetDialFailureCheck, forgetDialFailureCheckEvent]
  · clg_simp [find_forgetDialFailureCheck, forgetDialFailureCheckEvent]

theorem forgetProbeClassify_spec (pm : Params) (x : Clg) (px an co en : Bool) (ds : Nat) (hds : ds < 3)
    (st dc : Bool) :
    step M pm (enc x) ⟨"forgetProbeClassify", [boolV px, boolV an, boolV co, boolV en, enumV ds, boolV st, boolV dc]⟩ =
      some (enc { x with forgetProbe :=
        if px then 3
        else if an then 0
        else if co then 1
        else if en then 3
        else if ds = 1 then 2
        else if ds = 2 then 3
        else if st && dc then 2
        else 3 }) := by
  cases px
  · cases an
    · cases co
      · cases en
        · match ds, hds with
          | 1, _ | 2, _ => clg_simp [find_forgetProbeClassify, forgetProbeClassifyEvent, sz_pds, sz_fpv, ct_pds, ct_fpv, ty_fp, pdsLit, fpvLit]
          | 0, _ =>
            cases st
            · clg_simp [find_forgetProbeClassify, forgetProbeClassifyEvent, sz_pds, sz_fpv, ct_pds, ct_fpv, ty_fp, pdsLit, fpvLit]
            · cases dc <;> clg_simp [find_forgetProbeClassify, forgetProbeClassifyEvent, sz_pds, sz_fpv, ct_pds, ct_fpv, ty_fp, pdsLit, fpvLit]
        · clg_simp [find_forgetProbeClassify, forgetProbeClassifyEvent, sz_pds, sz_fpv, ct_pds, ct_fpv, ty_fp, pdsLit, fpvLit, hds]
      · clg_simp [find_forgetProbeClassify, forgetProbeClassifyEvent, sz_pds, sz_fpv, ct_pds, ct_fpv, ty_fp, pdsLit, fpvLit, hds]
    · clg_simp [find_forgetProbeClassify, forgetProbeClassifyEvent, sz_pds, sz_fpv, ct_pds, ct_fpv, ty_fp, pdsLit, fpvLit, hds]
  · clg_simp [find_forgetProbeClassify, forgetProbeClassifyEvent, sz_pds, sz_fpv, ct_pds, ct_fpv, ty_fp, pdsLit, fpvLit, hds]

/-- Fail-closed probe guarantee: `forgetProbeClassify` outputs `notConnected` (2)
IFF no proxy is configured, the server neither answered nor connected, an error
occurred, and either DNS returned NXDOMAIN or dialing started with every dial
error confirmed. -/
theorem forgetProbeClassify_not_connected_iff (pm : Params) (x : Clg) (px an co en : Bool)
    (ds : Nat) (hds : ds < 3) (st dc : Bool) :
    step M pm (enc x) ⟨"forgetProbeClassify", [boolV px, boolV an, boolV co, boolV en, enumV ds, boolV st, boolV dc]⟩ =
      some (enc { x with forgetProbe := 2 }) ↔
      (px = false ∧ an = false ∧ co = false ∧ en = false ∧
        (ds = 1 ∨ (ds = 0 ∧ st = true ∧ dc = true))) := by
  rw [forgetProbeClassify_spec pm x px an co en ds hds st dc]
  cases px <;> cases an <;> cases co <;> cases en
  all_goals try (simp [enc, enumV]; done)
  match ds, hds with
  | 0, _ => cases st <;> cases dc <;> simp [enc, enumV]
  | 1, _ => simp [enc, enumV]
  | 2, _ => simp [enc, enumV]

theorem forgetPolicyFile_spec (pm : Params) (x : Clg) (id mk pc de : Bool) :
    step M pm (enc x) ⟨"forgetPolicyFile", [boolV id, boolV mk, boolV pc, boolV de]⟩ =
      some (enc { x with forgetPolicy :=
        if !id then (if mk then 1 else 0)
        else if !pc then 1
        else if de then 2
        else 3 }) := by
  cases id
  · cases mk <;> clg_simp [find_forgetPolicyFile, forgetPolicyFileEvent, sz_flv, ct_flv, ty_fl, flvLit]
  · cases pc
    · clg_simp [find_forgetPolicyFile, forgetPolicyFileEvent, sz_flv, ct_flv, ty_fl, flvLit]
    · cases de <;> clg_simp [find_forgetPolicyFile, forgetPolicyFileEvent, sz_flv, ct_flv, ty_fl, flvLit]

private theorem forgetRecordFile_valid (pm : Params) (x : Clg) (tr : Nat) (htr : tr < 5) (bv su : Bool) :
    step M pm (enc x) ⟨"forgetRecordFile", [enumV tr, boolV true, boolV true, boolV true, boolV true, boolV bv, boolV su]⟩ =
      some (enc { x with forgetRecord :=
        if tr = 0 then (if !bv then 1 else if su then 3 else 4)
        else if tr = 1 then (if !bv then 1 else 5)
        else if tr = 2 then (if !bv then 1 else 6)
        else if tr = 3 then (if !bv then 1 else 7)
        else if !bv then 8 else 9 }) := by
  match tr, htr with
  | 0, _ => cases bv <;> (try cases su) <;>
      clg_simp [find_forgetRecordFile, forgetRecordFileEvent, sz_ftr, sz_frv, ct_ftr, ct_frv, ty_fr, ftrLit, frvLit]
  | 1, _ | 2, _ | 3, _ | 4, _ => cases bv <;>
      clg_simp [find_forgetRecordFile, forgetRecordFileEvent, sz_ftr, sz_frv, ct_ftr, ct_frv, ty_fr, ftrLit, frvLit]

theorem forgetRecordFile_spec (pm : Params) (x : Clg) (tr : Nat) (htr : tr < 5)
    (hv kn ow nm bv su : Bool) :
    step M pm (enc x) ⟨"forgetRecordFile", [enumV tr, boolV hv, boolV kn, boolV ow, boolV nm, boolV bv, boolV su]⟩ =
      some (enc { x with forgetRecord :=
        if !hv then (if kn then 1 else 0)
        else if !ow then 0
        else if !nm then 2
        else if tr = 0 then (if !bv then 1 else if su then 3 else 4)
        else if tr = 1 then (if !bv then 1 else 5)
        else if tr = 2 then (if !bv then 1 else 6)
        else if tr = 3 then (if !bv then 1 else 7)
        else if !bv then 8 else 9 }) := by
  cases hv
  · cases kn <;> clg_simp [find_forgetRecordFile, forgetRecordFileEvent, sz_ftr, sz_frv, ct_ftr, ct_frv, ty_fr, ftrLit, frvLit, htr]
  · cases ow
    · clg_simp [find_forgetRecordFile, forgetRecordFileEvent, sz_ftr, sz_frv, ct_ftr, ct_frv, ty_fr, ftrLit, frvLit, htr]
    · cases nm
      · clg_simp [find_forgetRecordFile, forgetRecordFileEvent, sz_ftr, sz_frv, ct_ftr, ct_frv, ty_fr, ftrLit, frvLit, htr]
      · cases kn
        · match tr, htr with
          | 0, _ => cases bv <;> (try cases su) <;>
              clg_simp [find_forgetRecordFile, forgetRecordFileEvent, sz_ftr, sz_frv, ct_ftr, ct_frv, ty_fr, ftrLit, frvLit]
          | 1, _ | 2, _ | 3, _ | 4, _ => cases bv <;>
              clg_simp [find_forgetRecordFile, forgetRecordFileEvent, sz_ftr, sz_frv, ct_ftr, ct_frv, ty_fr, ftrLit, frvLit]
        · simpa using forgetRecordFile_valid pm x tr htr bv su

/-- Damaged `projects/<ns>/project.json` emits the dual action
`keepDamagedAndProjectDir` (8) so both `p.Kept` and `p.KeptDirectories` record it. -/
theorem forgetRecordFile_projects_damaged_dual_action (pm : Params) (x : Clg) (kn su : Bool) :
    step M pm (enc x) ⟨"forgetRecordFile", [enumV 4, boolV true, boolV kn, boolV true, boolV true, boolV false, boolV su]⟩ =
      some (enc { x with forgetRecord := 8 }) := by
  rw [forgetRecordFile_spec pm x 4 (by decide) true kn true true false su]; rfl

/-- Protection theorem: `forgetRecordFile` NEVER schedules removal
(`removeCredential`=4, `removeSession`=5, `removeViewCache`=6) for
`retained-executions` (3), `projects` (4), or `StopUnfinished` executions. -/
theorem forgetRecordFile_protects_retained_projects_and_unfinished (pm : Params) (x : Clg)
    (tr : Nat) (htr : tr < 5) (hv kn ow nm bv su : Bool)
    (hProt : tr = 3 ∨ tr = 4 ∨ (tr = 0 ∧ su = true)) :
    ∃ y, step M pm (enc x) ⟨"forgetRecordFile", [enumV tr, boolV hv, boolV kn, boolV ow, boolV nm, boolV bv, boolV su]⟩ = some (enc y) ∧
      y.forgetRecord ≠ 4 ∧ y.forgetRecord ≠ 5 ∧ y.forgetRecord ≠ 6 := by
  rw [forgetRecordFile_spec pm x tr htr hv kn ow nm bv su]
  refine ⟨_, rfl, ?_⟩
  rcases hProt with rfl | rfl | ⟨rfl, rfl⟩ <;> cases hv <;> cases kn <;> cases ow <;> cases nm <;> cases bv <;> simp

theorem forgetExecuteCheck_spec (pm : Params) (x : Clg) (ow st sp su : Bool) :
    step M pm (enc x) ⟨"forgetExecuteCheck", [boolV ow, boolV st, boolV sp, boolV su]⟩ =
      some (enc { x with forgetExec :=
        if !ow || !st || !sp then 1 else if su then 2 else 0 }) := by
  cases ow
  · clg_simp [find_forgetExecuteCheck, forgetExecuteCheckEvent, sz_fev, ct_fev, ty_fe, fevLit]
  · cases st
    · clg_simp [find_forgetExecuteCheck, forgetExecuteCheckEvent, sz_fev, ct_fev, ty_fe, fevLit]
    · cases sp
      · clg_simp [find_forgetExecuteCheck, forgetExecuteCheckEvent, sz_fev, ct_fev, ty_fe, fevLit]
      · cases su <;> clg_simp [find_forgetExecuteCheck, forgetExecuteCheckEvent, sz_fev, ct_fev, ty_fe, fevLit]

/-- Double-locked execution TOCTOU protection: a `StopUnfinished` credential is
never authorized for removal (`forgetExec ≠ allowRemove`, 0). -/
theorem forgetExecuteCheck_preserves_stop_unfinished (pm : Params) (x : Clg) (ow st sp : Bool) :
    ∃ y, step M pm (enc x) ⟨"forgetExecuteCheck", [boolV ow, boolV st, boolV sp, boolV true]⟩ = some (enc y) ∧
      y.forgetExec ≠ 0 := by
  rw [forgetExecuteCheck_spec]; refine ⟨_, rfl, ?_⟩
  cases ow <;> cases st <;> cases sp <;> simp

/-! ## Non-empty reachability witnesses -/

theorem witness_client_guards_reachable :
    Reachable M (fun _ => 0) (enc { initClg with bindingCheck := 2 }) ∧
    Reachable M (fun _ => 0) (enc { initClg with dismissPre := 3 }) ∧
    Reachable M (fun _ => 0) (enc { initClg with forgetRecord := 8 }) := by
  have h0 : Reachable M (fun _ => 0) (enc initClg) := .init
  refine ⟨?_, ?_, ?_⟩
  · exact .step _ h0 (retainedBindingCheck_dismiss_bound_coord_conflict_first (fun _ => 0) initClg true)
  · exact .step _ h0 (dismissScenePreRPC_lazy_mismatch (fun _ => 0) initClg true true)
  · exact .step _ h0 (forgetRecordFile_projects_damaged_dual_action (fun _ => 0) initClg true false)

theorem dismiss_write_spec (pm : Params) (prepared exiting send gone : Bool) :
    (step M pm (initial M pm) ⟨"dismissWrite", [boolV prepared, boolV exiting, boolV send, boolV gone]⟩).isSome =
      ((prepared != exiting) && (if send then prepared && !gone else exiting || gone)) := by
  cases prepared <;> cases exiting <;> cases send <;> cases gone <;> rfl

theorem dismiss_recheck_spec (pm : Params) (gone same : Bool) :
    (step M pm (initial M pm) ⟨"dismissRecheck", [boolV gone, boolV same]⟩).isSome =
      (!gone && same) := by
  cases gone <;> cases same <;> rfl

def audited : List Lean.Name := [
  ``dismiss_write_spec, ``dismiss_recheck_spec,
  ``wellTyped,
  ``reachable_inv,
  ``credentialHeadCheck_iff,
  ``credentialSessionMerge_spec,
  ``stopUnfinishedCheck_iff,
  ``requestFailureCheck_iff,
  ``retainedClaimCheck_spec,
  ``retainedBindingCheck_spec,
  ``retainedBindingCheck_dismiss_bound_coord_conflict_first,
  ``coordinatorGroupCheck_spec,
  ``coordinatorStandaloneCheck_spec,
  ``coordinatorStandaloneCheck_allow_iff,
  ``coordinatorStandaloneCheck_invalid_exec_id_first,
  ``retainedSourceCheck_spec,
  ``dismissScenePreRPC_spec,
  ``dismissScenePreRPC_lazy_mismatch,
  ``dismissRecordPostRPC_spec,
  ``dismissTargetPostRPC_spec,
  ``dismissPreSend_spec,
  ``forgetRunGate_spec,
  ``forgetDialFailureCheck_iff,
  ``forgetProbeClassify_spec,
  ``forgetProbeClassify_not_connected_iff,
  ``forgetPolicyFile_spec,
  ``forgetRecordFile_spec,
  ``forgetRecordFile_projects_damaged_dual_action,
  ``forgetRecordFile_protects_retained_projects_and_unfinished,
  ``forgetExecuteCheck_spec,
  ``forgetExecuteCheck_preserves_stop_unfinished,
  ``witness_client_guards_reachable
]

end KanderFormal.Proofs.ClientLocalGuards
