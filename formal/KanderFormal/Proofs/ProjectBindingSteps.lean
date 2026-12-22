import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ProjectBinding

namespace KanderFormal.Proofs.ProjectBinding

open KanderFormal KanderFormal.Machines.ProjectBinding KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := projectBindingMachine

theorem wellTyped : M.wellTyped = true := by decide

structure PB where
  registered : Bool
  kind : Nat
  bindingRev : Nat
  broken : Bool
  phase : Nat
  pendingKind : Nat
  attempt : Nat
  attemptRev : Nat
  lastAction : Nat
  deriving DecidableEq, Repr

def enc (x : PB) : State :=
  [ ("registered", boolV x.registered),
    ("kind", enumV x.kind),
    ("bindingRev", natV x.bindingRev),
    ("broken", boolV x.broken),
    ("phase", enumV x.phase),
    ("pendingKind", enumV x.pendingKind),
    ("attempt", enumV x.attempt),
    ("attemptRev", natV x.attemptRev),
    ("lastAction", enumV x.lastAction) ]

def Bounds (p : Params) (x : PB) : Prop :=
  x.kind < 3 ∧ x.bindingRev ≤ p "maxRev" ∧ x.phase < 4 ∧ x.pendingKind < 3 ∧
    x.attempt < 4 ∧ x.attemptRev ≤ p "maxRev" ∧ x.lastAction < 8

theorem enc_inj {x y : PB} (h : enc x = enc y) : x = y := by
  prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ Bounds p x := by
  prove_shape

def anyBlocker (hc hi hso hsch : Bool) : Bool :=
  hc || (hi || (hso || hsch))

def newKind (ml hr hl : Bool) : Nat :=
  if ml = true ∨ hr = false then (if hl = true then 2 else 0) else 1

def regWantLocalScan (kind : Nat) (ml : Bool) (rr rl : Nat) : Bool :=
  decide (kind = 0) && (ml || decide (rr = 0)) && decide (rl ≠ 0)

def regWillBindOrigin (kind : Nat) (ml : Bool) (rr : Nat) : Bool :=
  decide (kind = 0) && !ml && decide (rr ≠ 0)

def regWillBindLocal (kind : Nat) (ml : Bool) (rr rl ss : Nat) (hc hi hso hsch : Bool) : Bool :=
  regWantLocalScan kind ml rr rl && decide (ss = 0) && !anyBlocker hc hi hso hsch

abbrev regExistingGuard (x : PB) (ml : Bool) (rr rl ss : Nat) (hc hi hso hsch : Bool) : Prop :=
  rr < 3 ∧ rl < 3 ∧ ss < 3 ∧
  x.registered = true ∧ x.phase = 0 ∧
  (ml = false ∨ rl ≠ 0) ∧
  (x.kind ≠ 2 ∨ rl ≠ 2) ∧
  (x.kind ≠ 1 ∨ (ml = false ∧ rr ≠ 2)) ∧
  (regWantLocalScan x.kind ml rr rl = false ∨
    (ss ≠ 2 ∧ (ml = false ∨ (ss = 0 ∧ anyBlocker hc hi hso hsch = false))))

def regExistingNext (x : PB) (ml : Bool) (rr rl ss : Nat) (hc hi hso hsch : Bool) : PB :=
  let wo := regWillBindOrigin x.kind ml rr
  let wl := regWillBindLocal x.kind ml rr rl ss hc hi hso hsch
  { x with
    phase := if wo || wl then 1 else 0
    pendingKind := if wo then 1 else if wl then 2 else 0
    lastAction :=
      if x.kind ≠ 0 then 2
      else if wo then 4
      else if rl = 0 then 2
      else if wl then 5
      else 3 }

def recoverAttempt (x : PB) : Nat :=
  if x.attempt = 1 then
    if 0 < x.attemptRev ∧ x.attemptRev ≤ x.bindingRev then 2 else 3
  else x.attempt

def recovered (x : PB) : PB :=
  { x with broken := false, phase := 0, pendingKind := 0, attempt := recoverAttempt x }

theorem step_registerNew (p : Params) (x : PB) (nv rv lv mv ml hr hl cl un ic do_ : Bool) :
    step M p (enc x) ⟨"registerNew",
      [boolV nv, boolV rv, boolV lv, boolV mv, boolV ml, boolV hr, boolV hl,
       boolV cl, boolV un, boolV ic, boolV do_]⟩ =
      if x.registered = false ∧ x.phase = 0 ∧ x.broken = false ∧
          nv = true ∧ rv = true ∧ lv = true ∧ mv = true ∧
          (ml = false ∨ hl = true) ∧
          cl = false ∧ un = false ∧ ic = false ∧ do_ = false then
        some (enc { x with registered := true, kind := newKind ml hr hl, bindingRev := 0, lastAction := 1 })
      else none := by
  kander_step_simp [enc, newKind]
  cases ml <;> cases hr <;> cases hl <;> ite_close

theorem step_registerExisting (p : Params) (x : PB) (hb : Bounds p x)
    (ml : Bool) (rr rl ss : Nat) (hc hi hso hsch : Bool) :
    step M p (enc x) ⟨"registerExisting",
      [boolV ml, enumV rr, enumV rl, enumV ss,
       boolV hc, boolV hi, boolV hso, boolV hsch]⟩ =
      if regExistingGuard x ml rr rl ss hc hi hso hsch then
        some (enc (regExistingNext x ml rr rl ss hc hi hso hsch))
      else none := by
  let _ := hb
  kander_step_simp [enc, anyBlocker, regExistingGuard, regExistingNext,
    regWantLocalScan, regWillBindOrigin, regWillBindLocal]
  ite_close

theorem step_commitFirstBind (p : Params) (x : PB) (hb : Bounds p x) (cl : Bool) :
    step M p (enc x) ⟨"commitFirstBind", [boolV cl]⟩ =
      if x.registered = true ∧ x.phase = 1 ∧ x.kind = 0 ∧ x.pendingKind ≠ 0 ∧ cl = false then
        some (enc { x with kind := x.pendingKind, pendingKind := 0, phase := 0 })
      else none := by
  have hpk := hb.2.2.2.1
  kander_step_simp [enc, hpk]

theorem step_rollbackFirstBind (p : Params) (x : PB) :
    step M p (enc x) ⟨"rollbackFirstBind", []⟩ =
      if x.registered = true ∧ x.phase = 1 ∧ x.kind = 0 then
        some (enc { x with pendingKind := 0, phase := 0, lastAction := 0 })
      else none := by
  kander_step_simp [enc]

theorem step_rebindCheck (p : Params) (x : PB) (cv tv em st : Bool) (ss : Nat)
    (hc hi hso hsch rm : Bool) :
    step M p (enc x) ⟨"rebindCheck",
      [boolV cv, boolV tv, boolV em, boolV st, enumV ss,
       boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩ =
      if ss < 3 ∧ x.registered = true ∧ x.phase = 0 ∧ x.broken = false ∧
          cv = true ∧ tv = true ∧ em = true ∧ x.kind ≠ 0 ∧
          (st = true ∨ (ss = 0 ∧ anyBlocker hc hi hso hsch = false ∧ rm = true ∧ x.bindingRev < p "maxRev")) then
        some (enc x)
      else none := by
  kander_step_simp [enc, anyBlocker]

theorem step_rebindNoop (p : Params) (x : PB) (cv tv em : Bool) :
    step M p (enc x) ⟨"rebindNoop", [boolV cv, boolV tv, boolV em]⟩ =
      if x.registered = true ∧ x.phase = 0 ∧ x.broken = false ∧
          cv = true ∧ tv = true ∧ em = true ∧ x.kind ≠ 0 then
        some (enc { x with lastAction := 6 })
      else none := by
  kander_step_simp [enc]

theorem step_rebindBegin (p : Params) (x : PB) (tk : Nat) (cv tv em : Bool) (ss : Nat)
    (hc hi hso hsch rm : Bool) :
    step M p (enc x) ⟨"rebindBegin",
      [enumV tk, boolV cv, boolV tv, boolV em, enumV ss,
       boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩ =
      if tk < 3 ∧ ss < 3 ∧ x.registered = true ∧ x.phase = 0 ∧ x.broken = false ∧
          cv = true ∧ tv = true ∧ em = true ∧ x.kind ≠ 0 ∧ tk ≠ 0 ∧
          ss = 0 ∧ anyBlocker hc hi hso hsch = false ∧ rm = true ∧ x.bindingRev < p "maxRev" then
        some (enc { x with phase := 2, pendingKind := tk, attempt := 1, attemptRev := x.bindingRev + 1 })
      else none := by
  kander_step_simp [enc, anyBlocker]
  ite_close

theorem step_rebindCommit (p : Params) (x : PB) (hb : Bounds p x) :
    step M p (enc x) ⟨"rebindCommit", []⟩ =
      if x.registered = true ∧ x.phase = 2 ∧ x.broken = false ∧ x.kind ≠ 0 ∧
          x.pendingKind ≠ 0 ∧ x.attempt = 1 ∧ x.attemptRev = x.bindingRev + 1 then
        some (enc { x with
          kind := x.pendingKind, pendingKind := 0, bindingRev := x.attemptRev,
          phase := 3, attempt := 2, lastAction := 7 })
      else none := by
  obtain ⟨_, _, _, hpk, _, harev, _⟩ := hb
  kander_step_simp [enc, hpk, harev]

theorem step_rebindFinish (p : Params) (x : PB) :
    step M p (enc x) ⟨"rebindFinish", []⟩ =
      if x.registered = true ∧ x.phase = 3 ∧ x.broken = false then
        some (enc { x with phase := 0 })
      else none := by
  kander_step_simp [enc]

theorem step_rebindVoid (p : Params) (x : PB) :
    step M p (enc x) ⟨"rebindVoid", []⟩ =
      if x.registered = true ∧ x.phase = 2 ∧ x.broken = false ∧ x.attempt = 1 then
        some (enc { x with phase := 0, pendingKind := 0, attempt := 3 })
      else none := by
  kander_step_simp [enc]

theorem step_rebindVoidFailed (p : Params) (x : PB) :
    step M p (enc x) ⟨"rebindVoidFailed", []⟩ =
      if x.registered = true ∧ x.phase = 2 ∧ x.broken = false ∧ x.attempt = 1 then
        some (enc { x with phase := 0, pendingKind := 0, broken := true })
      else none := by
  kander_step_simp [enc]

theorem step_recoverOpen (p : Params) (x : PB) (hb : Bounds p x) :
    step M p (enc x) ⟨"recoverOpen", []⟩ =
      if x.registered = true then
        some (enc { x with broken := false, phase := 0, pendingKind := 0, attempt := recoverAttempt x })
      else none := by
  have hatt := hb.2.2.2.2.1
  kander_step_simp [enc, recoverAttempt]
  ite_close

theorem step_checkApplied (p : Params) (x : PB) (rm : Bool) :
    step M p (enc x) ⟨"checkApplied", [boolV rm]⟩ =
      if x.registered = true ∧ x.phase = 0 ∧ x.broken = false ∧ rm = true ∧
          x.attempt = 2 ∧ 0 < x.attemptRev ∧ x.attemptRev ≤ x.bindingRev then
        some (enc x)
      else none := by
  kander_step_simp [enc]

theorem step_allowStartHost (p : Params) (x : PB) (sh : Bool) :
    step M p (enc x) ⟨"allowStartHost", [boolV sh]⟩ =
      if x.registered = true ∧ (x.kind = 1 ∨ (x.kind = 2 ∧ sh = true)) then
        some (enc x)
      else none := by
  kander_step_simp [enc]

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = registerNewEvent ∨ ev = registerExistingEvent ∨ ev = commitFirstBindEvent ∨
      ev = rollbackFirstBindEvent ∨ ev = rebindCheckEvent ∨ ev = rebindNoopEvent ∨
      ev = rebindBeginEvent ∨ ev = rebindCommitEvent ∨ ev = rebindFinishEvent ∨
      ev = rebindVoidEvent ∨ ev = rebindVoidFailedEvent ∨ ev = recoverOpenEvent ∨
      ev = checkAppliedEvent ∨ ev = allowStartHostEvent := by
  simpa [projectBindingMachine] using h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ nv rv lv mv ml hr hl cl un ic do_,
      e = ⟨"registerNew", [boolV nv, boolV rv, boolV lv, boolV mv, boolV ml, boolV hr, boolV hl,
        boolV cl, boolV un, boolV ic, boolV do_]⟩) ∨
    (∃ ml rr rl ss hc hi hso hsch, rr < 3 ∧ rl < 3 ∧ ss < 3 ∧
      e = ⟨"registerExisting", [boolV ml, enumV rr, enumV rl, enumV ss,
        boolV hc, boolV hi, boolV hso, boolV hsch]⟩) ∨
    (∃ cl, e = ⟨"commitFirstBind", [boolV cl]⟩) ∨
    (e = ⟨"rollbackFirstBind", []⟩) ∨
    (∃ cv tv em st ss hc hi hso hsch rm, ss < 3 ∧
      e = ⟨"rebindCheck", [boolV cv, boolV tv, boolV em, boolV st, enumV ss,
        boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩) ∨
    (∃ cv tv em, e = ⟨"rebindNoop", [boolV cv, boolV tv, boolV em]⟩) ∨
    (∃ tk cv tv em ss hc hi hso hsch rm, tk < 3 ∧ ss < 3 ∧
      e = ⟨"rebindBegin", [enumV tk, boolV cv, boolV tv, boolV em, enumV ss,
        boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩) ∨
    (e = ⟨"rebindCommit", []⟩) ∨
    (e = ⟨"rebindFinish", []⟩) ∨
    (e = ⟨"rebindVoid", []⟩) ∨
    (e = ⟨"rebindVoidFailed", []⟩) ∨
    (e = ⟨"recoverOpen", []⟩) ∨
    (∃ rm, e = ⟨"checkApplied", [boolV rm]⟩) ∨
    (∃ sh, e = ⟨"allowStartHost", [boolV sh]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

end KanderFormal.Proofs.ProjectBinding
