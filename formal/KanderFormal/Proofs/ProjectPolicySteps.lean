import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ProjectPolicy

namespace KanderFormal.Proofs.ProjectPolicy

open KanderFormal KanderFormal.Machines.ProjectPolicy KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := projectPolicyMachine

theorem wellTyped : M.wellTyped = true := by decide

structure PP where
  rev : Nat
  hasEpoch : Bool
  broken : Bool
  writePhase : Nat
  attempt : Nat
  attemptRev : Nat
  attemptSameEpoch : Bool
  lastSnapshotFromPolicy : Bool
  lastRecordDecision : Bool
  deriving DecidableEq, Repr

def enc (x : PP) : State :=
  [ ("rev", natV x.rev),
    ("hasEpoch", boolV x.hasEpoch),
    ("broken", boolV x.broken),
    ("writePhase", enumV x.writePhase),
    ("attempt", enumV x.attempt),
    ("attemptRev", natV x.attemptRev),
    ("attemptSameEpoch", boolV x.attemptSameEpoch),
    ("lastSnapshotFromPolicy", boolV x.lastSnapshotFromPolicy),
    ("lastRecordDecision", boolV x.lastRecordDecision) ]

def Bounds (p : Params) (x : PP) : Prop :=
  x.rev ≤ p "maxRev" ∧ x.writePhase < 3 ∧ x.attempt < 4 ∧ x.attemptRev ≤ p "maxRev"

theorem enc_inj {x y : PP} (h : enc x = enc y) : x = y := by
  prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ Bounds p x := by
  prove_shape

theorem step_admitPut (p : Params) (x : PP) (cv vv re sv : Bool) :
    step M p (enc x) ⟨"admitPut", [boolV cv, boolV vv, boolV re, boolV sv]⟩ =
      if x.broken = false ∧ cv = true ∧ vv = true ∧ (re = true ∨ sv = true) then
        some (enc x) else none := by
  kander_step_simp [enc]

theorem step_writeBegin (p : Params) (x : PP) (exp : Nat) (rm cv vv sv : Bool) :
    step M p (enc x) ⟨"writeBegin", [natV exp, boolV rm, boolV cv, boolV vv, boolV sv]⟩ =
      if exp ≤ p "maxRev" ∧ x.writePhase = 0 ∧ x.broken = false ∧ cv = true ∧ vv = true ∧
          sv = true ∧ exp = x.rev ∧ rm = true ∧ x.rev < p "maxRev" then
        some (enc { x with writePhase := 1, attempt := 1, attemptRev := x.rev + 1, attemptSameEpoch := true })
      else none := by
  kander_step_simp [enc]
  ite_close

theorem step_writeCommit (p : Params) (x : PP) (hb : Bounds p x) :
    step M p (enc x) ⟨"writeCommit", []⟩ =
      if x.writePhase = 1 ∧ x.broken = false ∧ x.attempt = 1 ∧ x.attemptRev = x.rev + 1 then
        some (enc { x with rev := x.attemptRev, hasEpoch := true, writePhase := 2, attempt := 2 })
      else none := by
  have harev := hb.2.2.2
  kander_step_simp [enc, harev]

theorem step_writeFinish (p : Params) (x : PP) :
    step M p (enc x) ⟨"writeFinish", []⟩ =
      if x.writePhase = 2 ∧ x.broken = false then
        some (enc { x with writePhase := 0 }) else none := by
  kander_step_simp [enc]

theorem step_writeVoid (p : Params) (x : PP) :
    step M p (enc x) ⟨"writeVoid", []⟩ =
      if x.writePhase = 1 ∧ x.broken = false ∧ x.attempt = 1 then
        some (enc { x with writePhase := 0, attempt := 3 }) else none := by
  kander_step_simp [enc]

theorem step_writeVoidFailed (p : Params) (x : PP) :
    step M p (enc x) ⟨"writeVoidFailed", []⟩ =
      if x.writePhase = 1 ∧ x.broken = false ∧ x.attempt = 1 then
        some (enc { x with writePhase := 0, broken := true }) else none := by
  kander_step_simp [enc]

def recoverAttempt (x : PP) : Nat :=
  if x.attempt = 1 then
    if 0 < x.rev ∧ x.attemptSameEpoch = true ∧ x.attemptRev ≤ x.rev then 2 else 3
  else x.attempt

theorem step_recoverOpen (p : Params) (x : PP) (hb : Bounds p x) (df dr de dv : Bool) :
    step M p (enc x) ⟨"recoverOpen", [boolV df, boolV dr, boolV de, boolV dv]⟩ =
      if (df = false ∧ x.rev = 0 ∧ x.hasEpoch = false) ∨
          (df = true ∧ dr = true ∧ de = true ∧ dv = true ∧ 0 < x.rev ∧ x.hasEpoch = true) then
        some (enc { x with broken := false, writePhase := 0, attempt := recoverAttempt x })
      else none := by
  have hatt := hb.2.2.1
  kander_step_simp [enc, recoverAttempt]
  ite_close

theorem step_checkApplied (p : Params) (x : PP) (km : Bool) :
    step M p (enc x) ⟨"checkApplied", [boolV km]⟩ =
      if x.writePhase = 0 ∧ x.broken = false ∧ km = true ∧ x.attempt = 2 ∧
          0 < x.rev ∧ x.attemptSameEpoch = true ∧ x.attemptRev ≤ x.rev then
        some (enc x) else none := by
  kander_step_simp [enc]

theorem step_requireCurrent (p : Params) (x : PP) (rr : Nat) :
    step M p (enc x) ⟨"requireCurrent", [natV rr]⟩ =
      if rr ≤ p "maxRev" ∧ (x.rev = 0 ∨ rr = x.rev) then some (enc x) else none := by
  kander_step_simp [enc]

theorem step_checkSnapshotClaim (p : Params) (x : PP) (cr : Bool) (rr : Nat) (bmv bme : Bool) :
    step M p (enc x) ⟨"checkSnapshotClaim", [boolV cr, natV rr, boolV bmv, boolV bme]⟩ =
      if rr ≤ p "maxRev" ∧
          ((cr = false ∧ (bme = true ∨ bmv = true)) ∨
           (cr = true ∧ bme = false ∧ bmv = true ∧ (x.rev = 0 ∨ rr = x.rev))) then
        some (enc { x with lastSnapshotFromPolicy := decide (0 < x.rev) })
      else none := by
  kander_step_simp [enc]

theorem step_selectSnapshotSource (p : Params) (x : PP) (bmv : Bool) :
    step M p (enc x) ⟨"selectSnapshotSource", [boolV bmv]⟩ =
      if 0 < x.rev ∨ bmv = true then
        some (enc { x with lastSnapshotFromPolicy := decide (0 < x.rev) })
      else none := by
  kander_step_simp [enc]

def roleNeedsDecision (rev : Nat) (aml sr lr rl na : Bool) : Bool :=
  decide (0 < rev) && rl && (if aml then lr else sr) && na

theorem step_checkBatchRole (p : Params) (x : PP) (aml sr lr rl na hd dom : Bool) :
    step M p (enc x)
      ⟨"checkBatchRole", [boolV aml, boolV sr, boolV lr, boolV rl, boolV na, boolV hd, boolV dom]⟩ =
      if roleNeedsDecision x.rev aml sr lr rl na = false ∨ (hd = true ∧ dom = true) then
        some (enc { x with lastRecordDecision := roleNeedsDecision x.rev aml sr lr rl na })
      else none := by
  kander_step_simp [enc, roleNeedsDecision]
  ite_close

theorem step_cacheBehind (p : Params) (x : PP) (cs : Nat) (se ngb nrp : Bool) :
    step M p (enc x) ⟨"cacheBehind", [enumV cs, boolV se, boolV ngb, boolV nrp]⟩ =
      if cs < 4 ∧
          (if cs = 2 ∨ cs = 3 then (se = false ∨ ngb = true) else nrp = true) then
        some (enc x) else none := by
  kander_step_simp [enc]

theorem step_cacheStore (p : Params) (x : PP) (cs : Nat) (se ngb : Bool) :
    step M p (enc x) ⟨"cacheStore", [enumV cs, boolV se, boolV ngb]⟩ =
      if cs < 4 ∧ (if cs = 2 ∨ cs = 3 then (se = false ∨ ngb = true) else True) then
        some (enc x) else none := by
  kander_step_simp [enc]
  ite_close

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = admitPutEvent ∨ ev = writeBeginEvent ∨ ev = writeCommitEvent ∨
      ev = writeFinishEvent ∨ ev = writeVoidEvent ∨ ev = writeVoidFailedEvent ∨
      ev = recoverOpenEvent ∨ ev = checkAppliedEvent ∨ ev = requireCurrentEvent ∨
      ev = checkSnapshotClaimEvent ∨ ev = selectSnapshotSourceEvent ∨
      ev = checkBatchRoleEvent ∨ ev = cacheBehindEvent ∨ ev = cacheStoreEvent := by
  simpa [projectPolicyMachine] using h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ cv vv re sv, e = ⟨"admitPut", [boolV cv, boolV vv, boolV re, boolV sv]⟩) ∨
    (∃ exp rm cv vv sv, exp ≤ p "maxRev" ∧
      e = ⟨"writeBegin", [natV exp, boolV rm, boolV cv, boolV vv, boolV sv]⟩) ∨
    (e = ⟨"writeCommit", []⟩) ∨
    (e = ⟨"writeFinish", []⟩) ∨
    (e = ⟨"writeVoid", []⟩) ∨
    (e = ⟨"writeVoidFailed", []⟩) ∨
    (∃ df dr de dv, e = ⟨"recoverOpen", [boolV df, boolV dr, boolV de, boolV dv]⟩) ∨
    (∃ km, e = ⟨"checkApplied", [boolV km]⟩) ∨
    (∃ rr, rr ≤ p "maxRev" ∧ e = ⟨"requireCurrent", [natV rr]⟩) ∨
    (∃ cr rr bmv bme, rr ≤ p "maxRev" ∧
      e = ⟨"checkSnapshotClaim", [boolV cr, natV rr, boolV bmv, boolV bme]⟩) ∨
    (∃ bmv, e = ⟨"selectSnapshotSource", [boolV bmv]⟩) ∨
    (∃ aml sr lr rl na hd dom,
      e = ⟨"checkBatchRole", [boolV aml, boolV sr, boolV lr, boolV rl, boolV na, boolV hd, boolV dom]⟩) ∨
    (∃ cs se ngb nrp, cs < 4 ∧
      e = ⟨"cacheBehind", [enumV cs, boolV se, boolV ngb, boolV nrp]⟩) ∨
    (∃ cs se ngb, cs < 4 ∧ e = ⟨"cacheStore", [enumV cs, boolV se, boolV ngb]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

end KanderFormal.Proofs.ProjectPolicy
