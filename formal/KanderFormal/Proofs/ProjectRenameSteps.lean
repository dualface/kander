import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ProjectRename

namespace KanderFormal.Proofs.ProjectRename

open KanderFormal KanderFormal.Machines.ProjectRename KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := projectRenameMachine

theorem wellTyped : M.wellTyped = true := by decide

structure PR where
  registered : Bool
  renameRev : Nat
  broken : Bool
  phase : Nat
  attempt : Nat
  attemptRev : Nat
  deriving DecidableEq, Repr

def enc (x : PR) : State :=
  [ ("registered", boolV x.registered),
    ("renameRev", natV x.renameRev),
    ("broken", boolV x.broken),
    ("phase", enumV x.phase),
    ("attempt", enumV x.attempt),
    ("attemptRev", natV x.attemptRev) ]

def Bounds (p : Params) (x : PR) : Prop :=
  x.renameRev ≤ p "maxRev" ∧ x.phase < 3 ∧ x.attempt < 4 ∧ x.attemptRev ≤ p "maxRev"

theorem enc_inj {x y : PR} (h : enc x = enc y) : x = y := by
  prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ Bounds p x := by
  prove_shape

def anyBlocker (hc hi hso hsch : Bool) : Bool :=
  hc || (hi || (hso || hsch))

abbrev ReadyFor (x : PR) (cv nv em : Bool) : Prop :=
  x.registered = true ∧ x.phase = 0 ∧ x.broken = false ∧ cv = true ∧ nv = true ∧ em = true

abbrev RealAllowed (p : Params) (x : PR) (nc : Bool) (ss : Nat) (hc hi hso hsch rm : Bool) : Prop :=
  nc = false ∧ ss = 0 ∧ anyBlocker hc hi hso hsch = false ∧ rm = true ∧ x.renameRev < p "maxRev"

def recoverAttempt (x : PR) : Nat :=
  if x.attempt = 1 then
    if 0 < x.attemptRev ∧ x.attemptRev ≤ x.renameRev then 2 else 3
  else x.attempt

def recovered (x : PR) : PR :=
  { x with broken := false, phase := 0, attempt := recoverAttempt x }

theorem step_registerInit (p : Params) (x : PR) :
    step M p (enc x) ⟨"registerInit", []⟩ =
      if x.registered = false ∧ x.phase = 0 ∧ x.broken = false then
        some (enc { x with registered := true, renameRev := 0 })
      else none := by
  kander_step_simp [enc]

theorem step_renameCheck (p : Params) (x : PR) (cv nv em same nc : Bool) (ss : Nat)
    (hc hi hso hsch rm : Bool) :
    step M p (enc x) ⟨"renameCheck",
      [boolV cv, boolV nv, boolV em, boolV same, boolV nc, enumV ss,
       boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩ =
      if ss < 3 ∧ ReadyFor x cv nv em ∧
          (same = true ∨ RealAllowed p x nc ss hc hi hso hsch rm) then
        some (enc x)
      else none := by
  kander_step_simp [enc, anyBlocker, ReadyFor, RealAllowed]

theorem step_renameNoop (p : Params) (x : PR) (cv nv em : Bool) :
    step M p (enc x) ⟨"renameNoop", [boolV cv, boolV nv, boolV em]⟩ =
      if ReadyFor x cv nv em then some (enc x) else none := by
  kander_step_simp [enc, ReadyFor]

theorem step_renameBegin (p : Params) (x : PR) (cv nv em nc : Bool) (ss : Nat)
    (hc hi hso hsch rm : Bool) :
    step M p (enc x) ⟨"renameBegin",
      [boolV cv, boolV nv, boolV em, boolV nc, enumV ss,
       boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩ =
      if ss < 3 ∧ ReadyFor x cv nv em ∧ RealAllowed p x nc ss hc hi hso hsch rm then
        some (enc { x with phase := 1, attempt := 1, attemptRev := x.renameRev + 1 })
      else none := by
  kander_step_simp [enc, anyBlocker, ReadyFor, RealAllowed]
  ite_close

theorem step_renameCommit (p : Params) (x : PR) (hb : Bounds p x) :
    step M p (enc x) ⟨"renameCommit", []⟩ =
      if x.registered = true ∧ x.phase = 1 ∧ x.broken = false ∧ x.attempt = 1 ∧
          x.attemptRev = x.renameRev + 1 then
        some (enc { x with renameRev := x.attemptRev, phase := 2, attempt := 2 })
      else none := by
  have harev := hb.2.2.2
  kander_step_simp [enc, harev]

theorem step_renameFinish (p : Params) (x : PR) :
    step M p (enc x) ⟨"renameFinish", []⟩ =
      if x.registered = true ∧ x.phase = 2 ∧ x.broken = false ∧ x.attempt = 2 then
        some (enc { x with phase := 0 })
      else none := by
  kander_step_simp [enc]

theorem step_renameVoid (p : Params) (x : PR) :
    step M p (enc x) ⟨"renameVoid", []⟩ =
      if x.registered = true ∧ x.phase = 1 ∧ x.broken = false ∧ x.attempt = 1 then
        some (enc { x with phase := 0, attempt := 3 })
      else none := by
  kander_step_simp [enc]

theorem step_renameVoidFailed (p : Params) (x : PR) :
    step M p (enc x) ⟨"renameVoidFailed", []⟩ =
      if x.registered = true ∧ x.phase = 1 ∧ x.broken = false ∧ x.attempt = 1 then
        some (enc { x with phase := 0, broken := true })
      else none := by
  kander_step_simp [enc]

theorem step_recoverOpen (p : Params) (x : PR) (hb : Bounds p x) :
    step M p (enc x) ⟨"recoverOpen", []⟩ =
      if x.registered = true then some (enc (recovered x)) else none := by
  have hatt := hb.2.2.1
  kander_step_simp [enc, recovered, recoverAttempt]
  ite_close

theorem step_checkApplied (p : Params) (x : PR) (rm : Bool) :
    step M p (enc x) ⟨"checkApplied", [boolV rm]⟩ =
      if x.registered = true ∧ x.phase = 0 ∧ x.broken = false ∧ rm = true ∧
          x.attempt = 2 ∧ 0 < x.renameRev ∧ 0 < x.attemptRev ∧ x.attemptRev ≤ x.renameRev then
        some (enc x)
      else none := by
  kander_step_simp [enc]

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = registerInitEvent ∨ ev = renameCheckEvent ∨ ev = renameNoopEvent ∨
      ev = renameBeginEvent ∨ ev = renameCommitEvent ∨ ev = renameFinishEvent ∨
      ev = renameVoidEvent ∨ ev = renameVoidFailedEvent ∨ ev = recoverOpenEvent ∨
      ev = checkAppliedEvent := by
  simpa [projectRenameMachine] using h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (e = ⟨"registerInit", []⟩) ∨
    (∃ cv nv em same nc ss hc hi hso hsch rm, ss < 3 ∧
      e = ⟨"renameCheck", [boolV cv, boolV nv, boolV em, boolV same, boolV nc, enumV ss,
        boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩) ∨
    (∃ cv nv em, e = ⟨"renameNoop", [boolV cv, boolV nv, boolV em]⟩) ∨
    (∃ cv nv em nc ss hc hi hso hsch rm, ss < 3 ∧
      e = ⟨"renameBegin", [boolV cv, boolV nv, boolV em, boolV nc, enumV ss,
        boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩) ∨
    (e = ⟨"renameCommit", []⟩) ∨
    (e = ⟨"renameFinish", []⟩) ∨
    (e = ⟨"renameVoid", []⟩) ∨
    (e = ⟨"renameVoidFailed", []⟩) ∨
    (e = ⟨"recoverOpen", []⟩) ∨
    (∃ rm, e = ⟨"checkApplied", [boolV rm]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

end KanderFormal.Proofs.ProjectRename
