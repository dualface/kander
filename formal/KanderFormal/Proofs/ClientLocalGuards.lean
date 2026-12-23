import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ClientLocalGuards

namespace KanderFormal.Proofs.ClientLocalGuards

open KanderFormal KanderFormal.Machines.ClientLocalGuards KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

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
    ("bindingCheck", enumV x.bindingCheck),
    ("retainedSource", enumV x.retainedSource), ("dismissPre", enumV x.dismissPre),
    ("dismissPost", enumV x.dismissPost), ("dismissTarget", enumV x.dismissTarget),
    ("dismissSend", enumV x.dismissSend),
    ("forgetGate", enumV x.forgetGate), ("forgetProbe", enumV x.forgetProbe),
    ("forgetPolicy", enumV x.forgetPolicy), ("forgetRecord", enumV x.forgetRecord),
    ("forgetExec", enumV x.forgetExec)]

private def initClg : Clg := ⟨0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0⟩

theorem credentialHeadCheck_iff (pm : Params) (x : Clg) (gz hh : Bool) (hr : Nat) (hhr : hr < 3) (se : Bool) :
    (step M pm (enc x) ⟨"credentialHeadCheck", [boolV gz, boolV hh, enumV hr, boolV se]⟩).isSome = true ↔
      (gz = false ∧ (hh = false ∨ hr = 0 ∨ (hr = 1 ∧ se = true))) := by
  kander_step_simp [enc, hhr]

theorem credentialSessionMerge_spec (pm : Params) (x : Clg) (ce oe eqv oac cao : Bool) :
    step M pm (enc x) ⟨"credentialSessionMerge", [boolV ce, boolV oe, boolV eqv, boolV oac, boolV cao]⟩ =
      some (enc { x with sessionMerge :=
        if ce || oac then 0 else if oe || eqv || cao then 1 else 2 }) := by
  kander_step_simp [enc]
  cases ce <;> cases oac <;> cases oe <;> cases eqv <;> cases cao <;> simp

theorem stopUnfinishedCheck_iff (pm : Params) (x : Clg) (lo hp hws ta : Bool) :
    (step M pm (enc x) ⟨"stopUnfinishedCheck", [boolV lo, boolV hp, boolV hws, boolV ta]⟩).isSome = true ↔
      (lo = true ∧ (hp = true ∨ hws = true) ∧ ta = false) := by
  kander_step_simp [enc]

theorem requestFailureCheck_iff (pm : Params) (x : Clg) (ia : Bool) (c : Nat) (hc : c < 14) :
    (step M pm (enc x) ⟨"requestFailureCheck", [boolV ia, enumV c]⟩).isSome = true ↔
      (ia = true ∧ c ≠ 13) := by
  kander_step_simp [enc, hc]

theorem retainedClaimCheck_spec (pm : Params) (x : Clg) (hc tv ev sc : Bool) :
    step M pm (enc x) ⟨"retainedClaimCheck", [boolV hc, boolV tv, boolV ev, boolV sc]⟩ =
      some (enc { x with claimCheck :=
        if !hc then 1 else if !tv then 2 else if !ev then 3 else if !sc then 4 else 0 }) := by
  kander_step_simp [enc]
  cases hc <;> cases tv <;> cases ev <;> cases sc <;> simp

theorem retainedBindingCheck_spec (pm : Params) (x : Clg) (bound same : Bool) :
    step M pm (enc x) ⟨"retainedBindingCheck", [boolV bound, boolV same]⟩ =
      some (enc {x with bindingCheck := if bound && !same then 1 else 0}) := by
  kander_step_simp [enc]
  cases bound <;> cases same <;> simp

theorem retainedBindingCheck_rejects_foreign_execution (pm : Params) (x : Clg) :
    step M pm (enc x) ⟨"retainedBindingCheck",[boolV true,boolV false]⟩ =
      some (enc {x with bindingCheck := 1}) := by
  rw [retainedBindingCheck_spec]
  rfl

theorem retainedSourceCheck_spec (pm : Params) (x : Clg) (cm dec fm : Bool) :
    step M pm (enc x) ⟨"retainedSourceCheck", [boolV cm, boolV dec, boolV fm]⟩ =
      some (enc { x with retainedSource := if cm then 0 else if dec && fm then 1 else 2 }) := by
  kander_step_simp [enc]
  cases cm <;> cases dec <;> cases fm <;> simp

theorem dismissScenePreRPC_spec (pm : Params) (x : Clg) (sd wm se ao : Bool) :
    step M pm (enc x) ⟨"dismissScenePreRPC", [boolV sd, boolV wm, boolV se, boolV ao]⟩ =
      some (enc { x with dismissPre :=
        if !sd then 2 else if wm && se then 0 else if wm && ao then 1 else 3 }) := by
  kander_step_simp [enc]
  cases sd <;> cases wm <;> cases se <;> cases ao <;> simp

theorem dismissScenePreRPC_lazy_mismatch (pm : Params) (x : Clg) (se ao : Bool) :
    step M pm (enc x) ⟨"dismissScenePreRPC", [boolV true, boolV false, boolV se, boolV ao]⟩ =
      some (enc { x with dismissPre := 3 }) := by
  rw [dismissScenePreRPC_spec]; rfl

theorem dismissRecordPostRPC_spec (pm : Params) (x : Clg) (sc rm : Bool) :
    step M pm (enc x) ⟨"dismissRecordPostRPC", [boolV sc, boolV rm]⟩ =
      some (enc { x with dismissPost := if sc then 1 else if !rm then 2 else 0 }) := by
  kander_step_simp [enc]
  cases sc <;> cases rm <;> simp

theorem dismissTargetPostRPC_spec (pm : Params) (x : Clg) (cs sv : Bool) :
    step M pm (enc x) ⟨"dismissTargetPostRPC", [boolV cs, boolV sv]⟩ =
      some (enc { x with dismissTarget := if !cs then 1 else if !sv then 2 else 0 }) := by
  kander_step_simp [enc]
  cases cs <;> cases sv <;> simp

theorem dismissPreSend_spec (pm : Params) (x : Clg) (tc ps ar : Bool) :
    step M pm (enc x) ⟨"dismissPreSend", [boolV tc, boolV ps, boolV ar]⟩ =
      some (enc { x with dismissSend :=
        if tc then 1 else if ps && !ar then 2 else if ps then 3 else 0 }) := by
  kander_step_simp [enc]
  cases tc <;> cases ps <;> cases ar <;> simp

theorem forgetRunGate_spec (pm : Params) (x : Clg) (y dr jm it tc pe : Bool) :
    step M pm (enc x) ⟨"forgetRunGate", [boolV y, boolV dr, boolV jm, boolV it, boolV tc, boolV pe]⟩ =
      some (enc { x with forgetGate :=
        if !y && !dr && (jm || !it) then 0
        else if tc then 1
        else if pe then 2
        else if dr then 3
        else if y then 4
        else 5 }) := by
  kander_step_simp [enc]
  cases y <;> cases dr <;> cases jm <;> cases it <;> cases tc <;> cases pe <;> simp

theorem forgetDialFailureCheck_iff (pm : Params) (x : Clg) (dr res to : Bool) :
    (step M pm (enc x) ⟨"forgetDialFailureCheck", [boolV dr, boolV res, boolV to]⟩).isSome = true ↔
      (dr = true ∨ (res = true ∧ to = true)) := by
  kander_step_simp [enc]

theorem forgetProbeClassify_spec (pm : Params) (x : Clg) (px an ia ka co en : Bool) (ds : Nat) (hds : ds < 3)
    (st dc : Bool) :
    step M pm (enc x) ⟨"forgetProbeClassify", [boolV px, boolV an, boolV ia, boolV ka, boolV co, boolV en, enumV ds, boolV st, boolV dc]⟩ =
      some (enc { x with forgetProbe :=
        if px then 3
        else if an then (if ia then 3 else if ka then 0 else 4)
        else if co then 1
        else if en then 3
        else if ds = 1 then 2
        else if ds = 2 then 3
        else if st && dc then 2
        else 3 }) := by
  kander_step_simp [enc, hds]
  cases px <;> cases an <;> cases ia <;> cases ka <;> cases co <;> cases en <;> split_fin hds <;> cases st <;> cases dc <;> simp

theorem forgetProbeClassify_not_connected_iff (pm : Params) (x : Clg) (px an ia ka co en : Bool)
    (ds : Nat) (hds : ds < 3) (st dc : Bool) :
    step M pm (enc x) ⟨"forgetProbeClassify", [boolV px, boolV an, boolV ia, boolV ka, boolV co, boolV en, enumV ds, boolV st, boolV dc]⟩ =
      some (enc { x with forgetProbe := 2 }) ↔
      (px = false ∧ an = false ∧ co = false ∧ en = false ∧
        (ds = 1 ∨ (ds = 0 ∧ st = true ∧ dc = true))) := by
  rw [forgetProbeClassify_spec pm x px an ia ka co en ds hds st dc]
  cases px <;> cases an <;> cases ia <;> cases ka <;> cases co <;> cases en
  all_goals try (simp [enc, enumV]; done)
  all_goals (split_fin hds <;> (try (cases st <;> cases dc)) <;> simp [enc, enumV])

theorem forgetProbeClassify_non_kander_iff (pm : Params) (x : Clg) (px an ia ka co en : Bool)
    (ds : Nat) (hds : ds < 3) (st dc : Bool) :
    step M pm (enc x) ⟨"forgetProbeClassify", [boolV px, boolV an, boolV ia, boolV ka, boolV co, boolV en, enumV ds, boolV st, boolV dc]⟩ =
      some (enc { x with forgetProbe := 4 }) ↔
      (px = false ∧ an = true ∧ ia = false ∧ ka = false) := by
  rw [forgetProbeClassify_spec pm x px an ia ka co en ds hds st dc]
  cases px <;> cases an <;> cases ia <;> cases ka <;> cases co <;> cases en
  all_goals try (simp [enc, enumV]; done)
  all_goals (split_fin hds <;> (try (cases st <;> cases dc)) <;> simp [enc, enumV])

theorem forgetProbeAllow_iff (pm : Params) (x : Clg) (v : Nat) (hv : v < 5) (ank : Bool) :
    (step M pm (enc x) ⟨"forgetProbeAllow", [enumV v, boolV ank]⟩).isSome = true ↔
      (v = 2 ∨ (ank = true ∧ v = 4)) := by
  kander_step_simp [enc, hv]

theorem forgetProbeAllow_never_allows_reachable (pm : Params) (x : Clg) (ank : Bool) :
    (step M pm (enc x) ⟨"forgetProbeAllow", [enumV 0, boolV ank]⟩).isSome = false := by
  rw [Bool.eq_false_iff]
  intro h
  have hspec := (forgetProbeAllow_iff pm x 0 (by decide) ank).mp h
  simp at hspec

theorem forgetPolicyFile_spec (pm : Params) (x : Clg) (id mk pc de : Bool) :
    step M pm (enc x) ⟨"forgetPolicyFile", [boolV id, boolV mk, boolV pc, boolV de]⟩ =
      some (enc { x with forgetPolicy :=
        if !id then (if mk then 1 else 0)
        else if !pc then 1
        else if de then 2
        else 3 }) := by
  kander_step_simp [enc]
  cases id <;> cases mk <;> cases pc <;> cases de <;> simp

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
  kander_step_simp [enc, htr]
  cases hv <;> cases ow <;> cases nm <;> cases kn <;> split_fin htr <;> cases bv <;> cases su <;> simp

theorem forgetRecordFile_projects_damaged_dual_action (pm : Params) (x : Clg) (kn su : Bool) :
    step M pm (enc x) ⟨"forgetRecordFile", [enumV 4, boolV true, boolV kn, boolV true, boolV true, boolV false, boolV su]⟩ =
      some (enc { x with forgetRecord := 8 }) := by
  rw [forgetRecordFile_spec pm x 4 (by decide) true kn true true false su]; rfl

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
  kander_step_simp [enc]
  cases ow <;> cases st <;> cases sp <;> cases su <;> simp

theorem forgetExecuteCheck_preserves_stop_unfinished (pm : Params) (x : Clg) (ow st sp : Bool) :
    ∃ y, step M pm (enc x) ⟨"forgetExecuteCheck", [boolV ow, boolV st, boolV sp, boolV true]⟩ = some (enc y) ∧
      y.forgetExec ≠ 0 := by
  rw [forgetExecuteCheck_spec]; refine ⟨_, rfl, ?_⟩
  cases ow <;> cases st <;> cases sp <;> simp

theorem witness_client_guards_reachable :
    Reachable M (fun _ => 0) (enc { initClg with bindingCheck := 1 }) ∧
    Reachable M (fun _ => 0) (enc { initClg with dismissPre := 3 }) ∧
    Reachable M (fun _ => 0) (enc { initClg with forgetRecord := 8 }) := by
  have h0 : Reachable M (fun _ => 0) (enc initClg) := .init
  exact ⟨.step _ h0 (retainedBindingCheck_rejects_foreign_execution (fun _ => 0) initClg),
    .step _ h0 (dismissScenePreRPC_lazy_mismatch (fun _ => 0) initClg true true),
    .step _ h0 (forgetRecordFile_projects_damaged_dual_action (fun _ => 0) initClg true false)⟩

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
  ``retainedBindingCheck_rejects_foreign_execution,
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
  ``forgetProbeClassify_non_kander_iff,
  ``forgetProbeAllow_iff,
  ``forgetProbeAllow_never_allows_reachable,
  ``forgetPolicyFile_spec,
  ``forgetRecordFile_spec,
  ``forgetRecordFile_projects_damaged_dual_action,
  ``forgetRecordFile_protects_retained_projects_and_unfinished,
  ``forgetExecuteCheck_spec,
  ``forgetExecuteCheck_preserves_stop_unfinished,
  ``witness_client_guards_reachable
]

end KanderFormal.Proofs.ClientLocalGuards
