import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.WorkerGuards

namespace KanderFormal.Proofs.WorkerGuards

open KanderFormal KanderFormal.Machines.WorkerGuards KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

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

theorem hostTakeOrder_spec (pm : Params) (x : Wg) (same : Bool) (st : Nat) (hst : st < 3) :
    step M pm (enc x) ⟨"hostTakeOrder", [boolV same, enumV st]⟩ =
      some (enc { x with takeAction :=
        if !same then 0 else if st = 0 then 1 else if st = 1 then 2 else 0 }) := by
  kander_step_simp [enc, hst]
  cases same <;> split_fin hst <;> simp

theorem hostTakeOrder_skips_foreign (pm : Params) (x : Wg) (st : Nat) (hst : st < 3) :
    step M pm (enc x) ⟨"hostTakeOrder", [boolV false, enumV st]⟩ =
      some (enc { x with takeAction := 0 }) := by
  rw [hostTakeOrder_spec pm x false st hst]; rfl

theorem hostQueueOrder_spec (pm : Params) (x : Wg) (acc kn ho oq od : Bool) :
    step M pm (enc x) ⟨"hostQueueOrder", [boolV acc, boolV kn, boolV ho, boolV oq, boolV od]⟩ =
      some (enc { x with queueAction :=
        if !acc then 0 else if !kn then 1 else if ho && !oq && od then 2 else 0 }) := by
  kander_step_simp [enc]
  cases acc <;> cases kn <;> cases ho <;> cases oq <;> cases od <;> simp

theorem hostRunPrecheck_spec (pm : Params) (x : Wg) (ro acc : Bool) :
    step M pm (enc x) ⟨"hostRunPrecheck", [boolV ro, boolV acc]⟩ =
      some (enc { x with runAction := if ro && !acc then 1 else 0 }) := by
  kander_step_simp [enc]
  cases ro <;> cases acc <;> simp

theorem hostSettleInspect_spec (pm : Params) (x : Wg) (ro rnf acc bd : Bool) :
    step M pm (enc x) ⟨"hostSettleInspect", [boolV ro, boolV rnf, boolV acc, boolV bd]⟩ =
      some (enc { x with settleRead :=
        if ro then (if !acc || bd then 0 else 1) else (if rnf then 0 else 2) }) := by
  kander_step_simp [enc]
  cases ro <;> cases rnf <;> cases acc <;> cases bd <;> simp

theorem hostSettleInspect_bound_drops (pm : Params) (x : Wg) (rnf acc : Bool) :
    step M pm (enc x) ⟨"hostSettleInspect", [boolV true, boolV rnf, boolV acc, boolV true]⟩ =
      some (enc { x with settleRead := 0 }) := by
  rw [hostSettleInspect_spec]; cases acc <;> rfl

theorem hostSettleFailResult_spec (pm : Params) (x : Wg) (fo fnf : Bool) :
    step M pm (enc x) ⟨"hostSettleFailResult", [boolV fo, boolV fnf]⟩ =
      some (enc { x with settlePost := if fo then 0 else if fnf then 1 else 2 }) := by
  kander_step_simp [enc]
  cases fo <;> cases fnf <;> simp

theorem candidateFilter_spec (pm : Params) (x : Wg) (st : Nat) (hst : st < 3) (nm sg ad : Bool) :
    step M pm (enc x) ⟨"candidateFilter", [enumV st, boolV nm, boolV sg, boolV ad]⟩ =
      some (enc { x with candidate :=
        if !sg || ad then 0 else if st = 0 then 1 else if st = 1 && nm then 2 else 0 }) := by
  kander_step_simp [enc, hst]
  cases sg <;> cases ad <;> split_fin hst <;> cases nm <;> simp

theorem candidateFilter_legacy_skipped (pm : Params) (x : Wg) (sg ad : Bool) :
    step M pm (enc x) ⟨"candidateFilter", [enumV 1, boolV false, boolV sg, boolV ad]⟩ =
      some (enc { x with candidate := 0 }) := by
  rw [candidateFilter_spec pm x 1 (by decide) false sg ad]
  cases sg <;> cases ad <;> rfl

theorem proposalUsability_spec (pm : Params) (x : Wg) (hd ar exp rm : Bool) :
    step M pm (enc x) ⟨"proposalUsability", [boolV hd, boolV ar, boolV exp, boolV rm]⟩ =
      some (enc { x with proposal :=
        if !hd then 0 else if ar then 1 else if exp then 2 else if !rm then 3 else 0 }) := by
  kander_step_simp [enc]
  cases hd <;> cases ar <;> cases exp <;> cases rm <;> simp

theorem proposalUsability_lazy_no_dispatch (pm : Params) (x : Wg) (ar exp rm : Bool) :
    step M pm (enc x) ⟨"proposalUsability", [boolV false, boolV ar, boolV exp, boolV rm]⟩ =
      some (enc { x with proposal := 0 }) := by
  rw [proposalUsability_spec]; rfl

theorem routeEligible_spec (pm : Params) (x : Wg) (hw hs cw cs : Bool) :
    step M pm (enc x) ⟨"routeEligible", [boolV hw, boolV hs, boolV cw, boolV cs]⟩ =
      some (enc { x with route :=
        if !hw || !hs then 1 else if !cw || !cs then 2 else 0 }) := by
  kander_step_simp [enc]
  cases hw <;> cases hs <;> cases cw <;> cases cs <;> simp

theorem canResolveGate_iff (pm : Params) (x : Wg) (bl tc be pa dr : Bool) :
    (step M pm (enc x) ⟨"canResolveGate", [boolV bl, boolV tc, boolV be, boolV pa, boolV dr]⟩).isSome = true ↔
      (bl = false ∨ tc = true ∨ be = true ∨ pa = true ∨ dr = true) := by
  kander_step_simp [enc]

theorem answerRefusalClassify_spec (pm : Params) (x : Wg) (ia s5 : Bool) (c : Nat) (hc : c < 10) :
    step M pm (enc x) ⟨"answerRefusalClassify", [boolV ia, boolV s5, enumV c]⟩ =
      some (enc { x with refusal :=
        if !ia || s5 || c = 9 then 0
        else if c = 0 then 1
        else if c = 6 then 2
        else 3 }) := by
  kander_step_simp [enc, hc]
  cases ia <;> cases s5 <;> split_fin hc <;> simp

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
  kander_step_simp [enc, hrf, hkd]
  cases en <;> split_fin hrf <;> (try cases fb) <;> (try split_fin hkd) <;> (try cases rb) <;> simp

theorem answerSendClassify_rebuilt_never_fallback (pm : Params) (x : Wg) (en : Bool)
    (rf : Nat) (hrf : rf < 4) (fb : Bool) (kd : Nat) (hkd : kd < 3) :
    ∃ y, step M pm (enc x) ⟨"answerSendClassify", [boolV en, enumV rf, boolV fb, enumV kd, boolV true]⟩ = some (enc y) ∧
      y.send ≠ 1 := by
  rw [answerSendClassify_spec pm x en rf hrf fb kd hkd true]
  refine ⟨_, rfl, ?_⟩
  cases en <;> (try split_fin hrf) <;> simp

theorem fallbackEligible_iff (pm : Params) (x : Wg) (fd sg sa nt : Bool) :
    (step M pm (enc x) ⟨"fallbackEligible", [boolV fd, boolV sg, boolV sa, boolV nt]⟩).isSome = true ↔
      (fd = true ∧ sg = true ∧ sa = true ∧ nt = true) := by
  kander_step_simp [enc]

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
  kander_step_simp [enc, hrv, hst, hnt]
  cases sg <;> cases wr <;> split_fin hrv <;> split_fin hst <;> split_fin hnt <;> simp

theorem renewInitial_spec (pm : Params) (x : Wg) (ek : Nat) (hek : ek < 5) (isInt : Bool) :
    step M pm (enc x) ⟨"renewInitial", [enumV ek, boolV isInt]⟩ =
      some (enc { x with renewFirst :=
        if ek = 0 then 0
        else if ek = 1 then 1
        else if ek = 2 || (isInt && ek = 3) then 2
        else 3 }) := by
  kander_step_simp [enc, hek]
  split_fin hek <;> cases isInt <;> simp

theorem renewViewCheck_spec (pm : Params) (x : Wg) (le hc sg cr cs rc : Bool) :
    step M pm (enc x) ⟨"renewViewCheck", [boolV le, boolV hc, boolV sg, boolV cr, boolV cs, boolV rc]⟩ =
      some (enc { x with renewView :=
        if le then 0
        else if hc && sg && cr then 1
        else if hc && sg && cs && !rc then 2
        else 3 }) := by
  kander_step_simp [enc]
  cases le <;> cases hc <;> cases sg <;> cases cr <;> cases cs <;> cases rc <;> simp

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
  kander_step_simp [enc]
  cases aa <;> cases hp <;> cases hws <;> cases hsa <;> cases hsr <;> simp

theorem stopReadyPre_spec (pm : Params) (x : Wg) (hnr si pa : Bool) :
    step M pm (enc x) ⟨"stopReadyPre", [boolV hnr, boolV si, boolV pa]⟩ =
      some (enc { x with stopPre :=
        if hnr && si && !pa then 0 else if hnr then 2 else 1 }) := by
  kander_step_simp [enc]
  cases hnr <;> cases si <;> cases pa <;> simp

theorem stopReadyPre_same_instance_unadvanced_defers (pm : Params) (x : Wg) :
    step M pm (enc x) ⟨"stopReadyPre", [boolV true, boolV true, boolV false]⟩ =
      some (enc { x with stopPre := 0 }) := by
  rw [stopReadyPre_spec]; rfl

theorem stopReadyPost_spec (pm : Params) (x : Wg) (ir nf : Bool) :
    step M pm (enc x) ⟨"stopReadyPost", [boolV ir, boolV nf]⟩ =
      some (enc { x with stopPost := if !nf then 0 else if ir then 2 else 1 }) := by
  kander_step_simp [enc]
  cases nf <;> cases ir <;> simp

theorem stopReadyPost_retry_not_found_seals (pm : Params) (x : Wg) :
    step M pm (enc x) ⟨"stopReadyPost", [boolV true, boolV true]⟩ =
      some (enc { x with stopPost := 2 }) := by
  rw [stopReadyPost_spec]; rfl

theorem witness_guards_reachable :
    Reachable M (fun _ => 0) (enc { initWg with settleRead := 0 }) ∧
    Reachable M (fun _ => 0) (enc { initWg with renewView := 2 }) ∧
    Reachable M (fun _ => 0) (enc { initWg with stopPost := 2 }) := by
  have h0 : Reachable M (fun _ => 0) (enc initWg) := .init
  exact ⟨.step _ h0 (hostSettleInspect_bound_drops (fun _ => 0) initWg false true),
    .step _ h0 (renewViewCheck_same_gen_standing_never_kills (fun _ => 0) initWg),
    .step _ h0 (stopReadyPost_retry_not_found_seals (fun _ => 0) initWg)⟩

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
