import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.HostRegistry

namespace KanderFormal.Proofs.HostRegistry

open KanderFormal KanderFormal.Machines.HostRegistry KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := hostRegistryMachine

theorem wellTyped : M.wellTyped = true := by decide

structure HSt where
  phase : Nat
  found : Bool
  conflictActive : Bool
  conflictTriggered : Bool
  recentCount : Nat
  prevFound : Bool
  prevConflictActive : Bool
  prevRecentCount : Nat
  viewOnline : Bool
  viewConflict : Bool
  deriving DecidableEq

def enc (x : HSt) : State := [
  ("phase", enumV x.phase),
  ("found", boolV x.found),
  ("conflictActive", boolV x.conflictActive),
  ("conflictTriggered", boolV x.conflictTriggered),
  ("recentCount", natV x.recentCount),
  ("prevFound", boolV x.prevFound),
  ("prevConflictActive", boolV x.prevConflictActive),
  ("prevRecentCount", natV x.prevRecentCount),
  ("viewOnline", boolV x.viewOnline),
  ("viewConflict", boolV x.viewConflict)
]

theorem enc_inj {x y : HSt} (h : enc x = enc y) : x = y := by
  prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.phase < 2 ∧ x.recentCount ≤ p "maxRecent" ∧ x.prevRecentCount ≤ p "maxRecent" := by
  prove_shape

theorem find_begin : M.findEvent "beginHeartbeat" = some beginHeartbeatEvent := rfl

def nextRecent (maxR : Nat) (inRecent : Bool) (prunedCount : Nat) : Nat :=
  if inRecent then prunedCount
  else if prunedCount < maxR then prunedCount + 1
  else maxR

theorem nextRecent_le {maxR prunedCount : Nat} {inRecent : Bool} (h : prunedCount ≤ maxR) :
    nextRecent maxR inRecent prunedCount ≤ maxR := by
  unfold nextRecent; split; exact h; split <;> omega

def beginNextState (maxR : Nat) (x : HSt) (sameWorker inPrunedRecent : Bool) (prunedCount : Nat) : HSt :=
  let trig := x.found && inPrunedRecent && !sameWorker
  { phase := 1
    found := true
    conflictActive := (x.found && x.conflictActive) || trig
    conflictTriggered := trig
    recentCount := nextRecent maxR inPrunedRecent prunedCount
    prevFound := x.found
    prevConflictActive := x.conflictActive
    prevRecentCount := x.recentCount
    viewOnline := x.viewOnline
    viewConflict := x.viewConflict }

theorem step_beginHeartbeat (pr : Params) (x : HSt) (hrc : x.recentCount ≤ pr "maxRecent")
    (nameUsedByOther sameWorker inPrunedRecent : Bool) (prunedCount : Nat) :
    step M pr (enc x) ⟨"beginHeartbeat", [boolV nameUsedByOther, boolV sameWorker, boolV inPrunedRecent, natV prunedCount]⟩ =
      if prunedCount ≤ pr "maxRecent" ∧ x.phase = 0 ∧ nameUsedByOther = false ∧
          (x.found = true ∨ (sameWorker = false ∧ inPrunedRecent = false ∧ prunedCount = 0)) ∧
          (inPrunedRecent = false ∨ 1 ≤ prunedCount ∨ pr "maxRecent" = 0) then
        some (enc (beginNextState (pr "maxRecent") x sameWorker inPrunedRecent prunedCount))
      else none := by
  kander_step_simp [enc, beginNextState, nextRecent, hrc]
  ite_close

theorem step_commitWrite (pr : Params) (x : HSt) :
    step M pr (enc x) ⟨"commitWrite", []⟩ =
      if x.phase = 1 then
        some (enc { x with phase := 0, conflictTriggered := false, prevFound := false,
                           prevConflictActive := false, prevRecentCount := 0 })
      else none := by
  kander_step_simp [enc]

theorem step_rollbackWrite (pr : Params) (x : HSt) (hprc : x.prevRecentCount ≤ pr "maxRecent") :
    step M pr (enc x) ⟨"rollbackWrite", []⟩ =
      if x.phase = 1 then
        some (enc { x with phase := 0, found := x.prevFound, conflictActive := x.prevConflictActive,
                           recentCount := x.prevRecentCount, conflictTriggered := false,
                           prevFound := false, prevConflictActive := false, prevRecentCount := 0 })
      else none := by
  kander_step_simp [enc, hprc]

theorem step_pruneEntry (pr : Params) (x : HSt) (elapsedLtWindow : Bool) :
    step M pr (enc x) ⟨"pruneEntry", [boolV elapsedLtWindow]⟩ =
      if elapsedLtWindow = true then some (enc x) else none := by
  kander_step_simp [enc]

theorem step_evictOrder (pr : Params) (x : HSt) (timeCmp : Nat) (idLt : Bool) :
    step M pr (enc x) ⟨"evictOrder", [enumV timeCmp, boolV idLt]⟩ =
      if timeCmp < 3 ∧ (timeCmp = 0 ∨ (timeCmp = 1 ∧ idLt = true)) then some (enc x) else none := by
  kander_step_simp [enc]

theorem step_viewStatus (pr : Params) (x : HSt) (lastLt conflictPresent conflictLt : Bool) :
    step M pr (enc x) ⟨"viewStatus", [boolV lastLt, boolV conflictPresent, boolV conflictLt]⟩ =
      if x.phase = 0 then
        some (enc { x with viewOnline := lastLt, viewConflict := conflictPresent && conflictLt })
      else none := by
  kander_step_simp [enc]

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = beginHeartbeatEvent ∨ ev = commitWriteEvent ∨ ev = rollbackWriteEvent ∨
      ev = pruneEntryEvent ∨ ev = evictOrderEvent ∨ ev = viewStatusEvent := by
  simpa [hostRegistryMachine] using h

theorem accepted_cases {pr : Params} {s s' : State} {e : Event} (h : step M pr s e = some s') :
    (∃ nu sw ir pc, e = ⟨"beginHeartbeat", [boolV nu, boolV sw, boolV ir, natV pc]⟩) ∨
    e = ⟨"commitWrite", []⟩ ∨
    e = ⟨"rollbackWrite", []⟩ ∨
    (∃ el, e = ⟨"pruneEntry", [boolV el]⟩) ∨
    (∃ tc il, e = ⟨"evictOrder", [enumV tc, boolV il]⟩) ∨
    (∃ ll cp cl, e = ⟨"viewStatus", [boolV ll, boolV cp, boolV cl]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

structure Props (x : HSt) : Prop where
  idleClean : x.phase = 0 →
    x.conflictTriggered = false ∧ x.prevFound = false ∧ x.prevConflictActive = false ∧ x.prevRecentCount = 0
  unfoundClean : x.found = false → x.conflictActive = false ∧ x.recentCount = 0
  pendingFound : x.phase = 1 → x.found = true
  prevUnfoundClean : x.phase = 1 → x.prevFound = false → x.prevConflictActive = false ∧ x.prevRecentCount = 0
  triggerSound : x.phase = 1 → x.conflictTriggered = true → x.conflictActive = true ∧ x.prevFound = true

def Inv (pr : Params) (s : State) : Prop :=
  M.StateConforms pr s ∧ ∀ x, s = enc x → Props x

theorem init (pr : Params) : Inv pr (initial M pr) := by
  refine ⟨initial_conforms wellTyped pr, fun x hx => ?_⟩
  have h0 : x = ⟨0, false, false, false, 0, false, false, 0, false, false⟩ := enc_inj (hx.symm.trans rfl)
  subst h0; props_close

theorem step_inv (pr : Params) (s s' : State) (e : Event) (hi : Inv pr s)
    (h : KanderFormal.step M pr s e = some s') : Inv pr s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hph, hrc, hprc⟩ := shape hc
  have P := hp x rfl
  intro y hy; subst hy
  rcases accepted_cases h with ⟨nu, sw, ir, pc, rfl⟩ | rfl | rfl | ⟨el, rfl⟩ | ⟨tc, il, rfl⟩ | ⟨ll, cp, cl, rfl⟩
  · unpack_step (step_beginHeartbeat pr x hrc) at h
    dsimp [beginNextState]
    preserve_inv { P with
      prevUnfoundClean := fun _ hpf => P.unfoundClean hpf,
      triggerSound := fun _ htr => by
        dsimp only at htr ⊢
        simp only [Bool.and_eq_true, Bool.not_eq_true'] at htr
        simp [htr] }
  · unpack_step step_commitWrite at h with hg
    have hfd := P.pendingFound hg
    props_close
  · unpack_step (step_rollbackWrite pr x hprc) at h with hg
    preserve_inv { P with unfoundClean := fun hpf => P.prevUnfoundClean hg hpf }
  · unpack_step step_pruneEntry at h; exact P
  · unpack_step step_evictOrder at h; exact P
  · unpack_step step_viewStatus at h; preserve_inv P

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {pr : Params} {s : State} (h : Reachable M pr s) : Inv pr s := cert.reachable h

end KanderFormal.Proofs.HostRegistry
