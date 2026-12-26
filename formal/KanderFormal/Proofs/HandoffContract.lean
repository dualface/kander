import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.HandoffContract

namespace KanderFormal.Proofs.HandoffContract

open KanderFormal KanderFormal.Machines.HandoffContract KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M : Machine := handoffContractMachine

theorem wellTyped : M.wellTyped = true := by decide

structure HC where
  predPhase : Nat
  succPhase : Nat
  frozen : Bool
  predGen : Nat
  predHeld : Bool
  handoffRecorded : Bool
  handoffGen : Nat
  stopWriteConfirmed : Bool
  stopWriteFresh : Bool
  authStatus : Nat
  authContractMatch : Bool
  intentState : Nat
  succGen : Nat
  succHeld : Bool
  chainBroken : Bool
  chainIntegrated : Bool
  deriving DecidableEq, Repr

def enc (x : HC) : State := [
  ("predPhase", enumV x.predPhase),
  ("succPhase", enumV x.succPhase),
  ("frozen", boolV x.frozen),
  ("predGen", natV x.predGen),
  ("predHeld", boolV x.predHeld),
  ("handoffRecorded", boolV x.handoffRecorded),
  ("handoffGen", natV x.handoffGen),
  ("stopWriteConfirmed", boolV x.stopWriteConfirmed),
  ("stopWriteFresh", boolV x.stopWriteFresh),
  ("authStatus", enumV x.authStatus),
  ("authContractMatch", boolV x.authContractMatch),
  ("intentState", enumV x.intentState),
  ("succGen", natV x.succGen),
  ("succHeld", boolV x.succHeld),
  ("chainBroken", boolV x.chainBroken),
  ("chainIntegrated", boolV x.chainIntegrated)
]

def initHC : HC := {
  predPhase := 1
  succPhase := 1
  frozen := false
  predGen := 0
  predHeld := false
  handoffRecorded := false
  handoffGen := 0
  stopWriteConfirmed := false
  stopWriteFresh := false
  authStatus := 0
  authContractMatch := false
  intentState := 0
  succGen := 0
  succHeld := false
  chainBroken := false
  chainIntegrated := false
}

theorem enc_inj {x y : HC} (h : enc x = enc y) : x = y := by prove_enc_inj enc

structure Bounds (p : Params) (x : HC) : Prop where
  predPhase : x.predPhase < 6
  succPhase : x.succPhase < 6
  predGen : x.predGen ≤ p "maxGen"
  handoffGen : x.handoffGen ≤ p "maxGen"
  authStatus : x.authStatus < 3
  intentState : x.intentState < 6
  succGen : x.succGen ≤ p "maxGen"

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x : HC, s = enc x ∧ Bounds p x := by prove_shape

theorem schedule_check (p : Params) (x : HC) :
    evalQuery M p (enc x) scheduleCheckQuery = some (boolV (decide
      (x.authStatus = 1 ∧ x.authContractMatch = true ∧ x.succPhase = 1 ∧ x.succHeld = false ∧
       x.chainBroken = false ∧ (x.intentState = 0 ∨ (x.intentState = 1 ∧ x.predPhase = 3 ∧
       x.handoffRecorded = true ∧ x.predHeld = false))))) := by
  kander_step_simp [evalQuery, scheduleCheckQuery, enc]

theorem schedule_fenced (p : Params) (x : HC)
    (h : x.authStatus ≠ 1 ∨ x.authContractMatch = false ∨ x.succHeld = true ∨ x.intentState ≥ 2) :
    evalQuery M p (enc x) scheduleCheckQuery = some (boolV false) := by
  rw [schedule_check]
  rcases h with h | h | h | h
  · simp [h]
  · simp [h]
  · simp [h]
  · have hn : x.intentState ≠ 0 := by omega
    have hp : x.intentState ≠ 1 := by omega
    simp [hn, hp]

theorem step_claimHead (p : Params) (x : HC) (gv pr br : Bool) :
    step M p (enc x) ⟨"claimHead", [boolV gv, boolV pr, boolV br]⟩ =
      if x.predPhase = 1 ∧ x.predHeld = false ∧ x.succHeld = false ∧ x.chainBroken = false ∧
          gv = true ∧ pr = true ∧ br = true ∧ x.predGen + 1 ≤ p "maxGen" then
        some (enc { x with predPhase := 2, frozen := true, predGen := x.predGen + 1, predHeld := true })
      else none := by
  kander_step_simp [enc]

theorem step_mutateFrozenEdge (p : Params) (x : HC) :
    step M p (enc x) ⟨"mutateFrozenEdge", []⟩ =
      if x.frozen = false then some (enc x) else none := by
  kander_step_simp [enc]

theorem step_commitHandoff (p : Params) (x : HC) (hb : Bounds p x) (g : Nat) (wt tg bs : Bool) :
    step M p (enc x) ⟨"commitHandoff", [natV g, boolV wt, boolV tg, boolV bs]⟩ =
      if g ≤ p "maxGen" ∧ x.predPhase = 2 ∧ x.predHeld = true ∧ x.frozen = true ∧
          x.handoffRecorded = false ∧ x.chainBroken = false ∧ x.succPhase = 1 ∧
          g = x.predGen ∧ wt = true ∧ tg = true ∧ bs = true then
        some (enc { x with
          predPhase := 3,
          predHeld := false,
          handoffRecorded := true,
          handoffGen := x.predGen,
          intentState := if x.authStatus == 1 && x.authContractMatch then 1 else x.intentState })
      else none := by
  have hpg := hb.predGen
  have his := hb.intentState
  kander_step_simp [enc, hpg, his]
  cases x.authContractMatch <;> ite_close

theorem step_replayHandoff (p : Params) (x : HC) (g : Nat) (same : Bool) :
    step M p (enc x) ⟨"replayHandoff", [natV g, boolV same]⟩ =
      if g ≤ p "maxGen" ∧ x.handoffRecorded = true ∧ same = true ∧ g = x.handoffGen then
        some (enc x)
      else none := by
  kander_step_simp [enc]

theorem step_confirmStopWrite (p : Params) (x : HC) (orig pm : Bool) :
    step M p (enc x) ⟨"confirmStopWrite", [boolV orig, boolV pm]⟩ =
      if x.handoffRecorded = true ∧ x.predPhase = 3 ∧ x.chainBroken = false ∧
          orig = true ∧ pm = true then
        some (enc { x with stopWriteConfirmed := true, stopWriteFresh := true })
      else none := by
  kander_step_simp [enc]

theorem step_expireStopWrite (p : Params) (x : HC) :
    step M p (enc x) ⟨"expireStopWrite", []⟩ =
      if x.stopWriteFresh = true then some (enc { x with stopWriteFresh := false }) else none := by
  kander_step_simp [enc]

theorem step_grantAuth (p : Params) (x : HC) (hb : Bounds p x) (draft cm tm pm : Bool) :
    step M p (enc x) ⟨"grantAuth", [boolV draft, boolV cm, boolV tm, boolV pm]⟩ =
      if draft = false ∧ x.chainBroken = false ∧ cm = true ∧ tm = true ∧ pm = true then
        some (enc { x with
          authStatus := 1,
          authContractMatch := true,
          intentState := if x.handoffRecorded && (x.predPhase == 3) &&
              ((x.intentState == 0) || (x.intentState == 4) || (x.intentState == 5)) then 1 else x.intentState })
      else none := by
  have his := hb.intentState
  kander_step_simp [enc, his]
  cases x.handoffRecorded <;> ite_close

theorem step_revokeAuth (p : Params) (x : HC) (hb : Bounds p x) :
    step M p (enc x) ⟨"revokeAuth", []⟩ =
      if x.authStatus = 1 then
        some (enc { x with
          authStatus := 2,
          intentState := if (x.intentState == 1) || (x.intentState == 2) then 4 else x.intentState })
      else none := by
  have his := hb.intentState
  kander_step_simp [enc, his]
  ite_close

theorem step_contractDrift (p : Params) (x : HC) :
    step M p (enc x) ⟨"contractDrift", []⟩ =
      if x.authContractMatch = true then some (enc { x with authContractMatch := false }) else none := by
  kander_step_simp [enc]

theorem step_controlledUpdate (p : Params) (x : HC) :
    step M p (enc x) ⟨"controlledUpdate", []⟩ = some (enc x) := by
  kander_step_simp [enc]

theorem step_orderSuccessor (p : Params) (x : HC) (hb : Bounds p x) (sh auto : Bool) :
    step M p (enc x) ⟨"orderSuccessor", [boolV sh, boolV auto]⟩ =
      if x.succPhase = 1 ∧ x.predPhase = 3 ∧ x.predHeld = false ∧ x.succHeld = false ∧
          x.handoffRecorded = true ∧ x.stopWriteConfirmed = true ∧ x.stopWriteFresh = true ∧
          x.chainBroken = false ∧ sh = true ∧
          (auto = false ∨ (x.authStatus = 1 ∧ x.authContractMatch = true ∧ x.intentState = 1)) then
        some (enc { x with intentState := if auto then 2 else x.intentState })
      else none := by
  have his := hb.intentState
  kander_step_simp [enc, his]
  cases auto <;> ite_close

theorem step_claimSuccessor (p : Params) (x : HC) (hb : Bounds p x) (sh auto : Bool) :
    step M p (enc x) ⟨"claimSuccessor", [boolV sh, boolV auto]⟩ =
      if x.succPhase = 1 ∧ x.predPhase = 3 ∧ x.predHeld = false ∧ x.succHeld = false ∧
          x.handoffRecorded = true ∧ x.stopWriteConfirmed = true ∧ x.stopWriteFresh = true ∧
          x.chainBroken = false ∧ sh = true ∧
          (auto = false ∨ (x.authStatus = 1 ∧ x.authContractMatch = true ∧ (x.intentState = 1 ∨ x.intentState = 2))) ∧
          x.succGen + 1 ≤ p "maxGen" then
        some (enc { x with
          succPhase := 2,
          succGen := x.succGen + 1,
          succHeld := true,
          intentState := if (x.intentState == 1) || (x.intentState == 2) then 3 else x.intentState })
      else none := by
  have his := hb.intentState
  kander_step_simp [enc, his]
  cases auto <;> ite_close

theorem step_releaseOrder (p : Params) (x : HC) (hb : Bounds p x) :
    step M p (enc x) ⟨"releaseOrder", []⟩ =
      if x.intentState = 2 ∧ x.succHeld = false then
        some (enc { x with
          intentState :=
            if !x.chainBroken && (x.authStatus == 1) && x.authContractMatch then 1
            else if x.chainBroken || (x.authStatus == 2) then 4
            else 5 })
      else none := by
  have his := hb.intentState
  kander_step_simp [enc, his]
  cases x.chainBroken <;> cases x.authContractMatch <;> ite_close

theorem step_rollbackSuccessor (p : Params) (x : HC) (hb : Bounds p x) :
    step M p (enc x) ⟨"rollbackSuccessor", []⟩ =
      if x.succHeld = true ∧ x.succPhase = 2 then
        some (enc { x with
          succHeld := false,
          succPhase := 1,
          intentState :=
            if x.intentState == 3 then
              if !x.chainBroken && (x.authStatus == 1) && x.authContractMatch then 1
              else if x.chainBroken || (x.authStatus == 2) then 4
              else 5
            else x.intentState })
      else none := by
  have his := hb.intentState
  kander_step_simp [enc, his]
  cases x.chainBroken <;> cases x.authContractMatch <;> ite_close

theorem step_predWrite (p : Params) (x : HC) (g : Nat) :
    step M p (enc x) ⟨"predWrite", [natV g]⟩ =
      if g ≤ p "maxGen" ∧ x.predHeld = true ∧ x.predPhase = 2 ∧ g = x.predGen then
        some (enc x)
      else none := by
  kander_step_simp [enc]

theorem step_predComplete (p : Params) (x : HC) :
    step M p (enc x) ⟨"predComplete", []⟩ = none := by
  kander_step_simp [enc]

theorem step_breakChain (p : Params) (x : HC) (hb : Bounds p x) :
    step M p (enc x) ⟨"breakChain", []⟩ =
      if x.chainBroken = false ∧ x.succPhase ≠ 4 then
        some (enc { x with
          chainBroken := true,
          succPhase := 5,
          succHeld := false,
          intentState := if (x.intentState == 1) || (x.intentState == 2) then 4 else x.intentState })
      else none := by
  have his := hb.intentState
  kander_step_simp [enc, his]
  ite_close

theorem step_completeTail (p : Params) (x : HC) (ho ig cl vf eqs np : Bool) :
    step M p (enc x) ⟨"completeTail", [boolV ho, boolV ig, boolV cl, boolV vf, boolV eqs, boolV np]⟩ =
      if x.succPhase = 2 ∧ x.succHeld = true ∧ x.chainBroken = false ∧ ho = false ∧
          cl = true ∧ vf = true ∧ (ig = true ∨ eqs = true ∧ np = true) then
        some (enc { x with succPhase := 4, succHeld := false, chainIntegrated := true })
      else none := by
  kander_step_simp [enc]

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = claimHeadEvent ∨ ev = mutateFrozenEdgeEvent ∨ ev = commitHandoffEvent ∨
    ev = replayHandoffEvent ∨ ev = confirmStopWriteEvent ∨ ev = expireStopWriteEvent ∨
    ev = grantAuthEvent ∨ ev = revokeAuthEvent ∨ ev = contractDriftEvent ∨
    ev = controlledUpdateEvent ∨ ev = orderSuccessorEvent ∨ ev = claimSuccessorEvent ∨
    ev = releaseOrderEvent ∨ ev = rollbackSuccessorEvent ∨
    ev = predWriteEvent ∨ ev = predCompleteEvent ∨ ev = breakChainEvent ∨ ev = completeTailEvent := by
  simpa [handoffContractMachine] using h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ gv pr br, e = ⟨"claimHead", [boolV gv, boolV pr, boolV br]⟩) ∨
    e = ⟨"mutateFrozenEdge", []⟩ ∨
    (∃ g wt tg bs, e = ⟨"commitHandoff", [natV g, boolV wt, boolV tg, boolV bs]⟩) ∨
    (∃ g same, e = ⟨"replayHandoff", [natV g, boolV same]⟩) ∨
    (∃ orig pm, e = ⟨"confirmStopWrite", [boolV orig, boolV pm]⟩) ∨
    e = ⟨"expireStopWrite", []⟩ ∨
    (∃ draft cm tm pm, e = ⟨"grantAuth", [boolV draft, boolV cm, boolV tm, boolV pm]⟩) ∨
    e = ⟨"revokeAuth", []⟩ ∨
    e = ⟨"contractDrift", []⟩ ∨
    e = ⟨"controlledUpdate", []⟩ ∨
    (∃ sh auto, e = ⟨"orderSuccessor", [boolV sh, boolV auto]⟩) ∨
    (∃ sh auto, e = ⟨"claimSuccessor", [boolV sh, boolV auto]⟩) ∨
    e = ⟨"releaseOrder", []⟩ ∨
    e = ⟨"rollbackSuccessor", []⟩ ∨
    (∃ g, e = ⟨"predWrite", [natV g]⟩) ∨
    e = ⟨"predComplete", []⟩ ∨
    e = ⟨"breakChain", []⟩ ∨
    (∃ ho ig cl vf eqs np, e = ⟨"completeTail", [boolV ho, boolV ig, boolV cl, boolV vf, boolV eqs, boolV np]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with
    rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

structure Props (x : HC) : Prop where
  wtExclusive : ¬ (x.predHeld = true ∧ x.succHeld = true)
  handedOffNotHeld : x.predPhase = 3 → x.predHeld = false
  predNeverDone : x.predPhase ≠ 4
  succHeldRequiresHandoff : x.succHeld = true →
    x.predPhase = 3 ∧ x.handoffRecorded = true ∧ x.stopWriteConfirmed = true ∧ x.chainBroken = false
  integratedRequiresDone : x.chainIntegrated = true → x.succPhase = 4 ∧ x.handoffRecorded = true
  doneRequiresHandoff : x.succPhase = 4 → x.handoffRecorded = true ∧ x.chainIntegrated = true
  succWorkingRequiresHandoff : x.succPhase = 2 → x.handoffRecorded = true ∧ x.predPhase = 3

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ x : HC, s = enc x → Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun x hx => ?_⟩
  have h0 : initial M p = enc initHC := rfl
  cases enc_inj (hx.symm.trans h0)
  props_close [initHC]

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hb⟩ := shape hc
  have P := hp x rfl
  intro y hy; subst hy
  rcases accepted_cases h with
    ⟨gv, pr, br, rfl⟩ | rfl | ⟨g, wt, tg, bs, rfl⟩ | ⟨g, same, rfl⟩ |
    ⟨orig, pm, rfl⟩ | rfl | ⟨draft, cm, tm, pm, rfl⟩ | rfl | rfl | rfl |
    ⟨sh, auto, rfl⟩ | ⟨sh, auto, rfl⟩ | rfl | rfl | ⟨g, rfl⟩ | rfl | rfl | ⟨ho, ig, cl, vf, eqs, np, rfl⟩
  · unpack_step step_claimHead at h with hg
    refine ⟨?_, ?_, ?_, ?_, ?_, ?_, ?_⟩
    · simp [hg.2.2.1]
    · simp
    · simp
    · intro hs; simp [hg.2.2.1] at hs
    · intro hi'; exact P.integratedRequiresDone hi'
    · intro hd; exact P.doneRequiresHandoff hd
    · intro hw; have := P.succWorkingRequiresHandoff hw; simp [hg.1] at this
  · unpack_step step_mutateFrozenEdge at h; exact P
  · unpack_step step_commitHandoff p x hb at h with hg
    have hsp : x.succPhase = 1 := hg.2.2.2.2.2.2.1
    refine ⟨by simp, fun _ => rfl, by simp, ?_, ?_, ?_, ?_⟩
    · intro hs
      have hsh : x.succHeld = false := by
        cases h0 : x.succHeld
        · rfl
        · exact absurd ⟨hg.2.2.1, h0⟩ P.wtExclusive
      simp [hsh] at hs
    · intro hi'; have := P.integratedRequiresDone hi'; simp [hsp] at this
    · intro hd; simp [hsp] at hd
    · intro hw; simp [hsp] at hw
  · unpack_step step_replayHandoff at h; exact P
  · unpack_step step_confirmStopWrite at h; exact ⟨P.wtExclusive, P.handedOffNotHeld, P.predNeverDone,
      fun hs => let h := P.succHeldRequiresHandoff hs; ⟨h.1, h.2.1, rfl, h.2.2.2⟩,
      P.integratedRequiresDone, P.doneRequiresHandoff, P.succWorkingRequiresHandoff⟩
  · unpack_step step_expireStopWrite at h
    exact ⟨P.wtExclusive, P.handedOffNotHeld, P.predNeverDone, P.succHeldRequiresHandoff,
      P.integratedRequiresDone, P.doneRequiresHandoff, P.succWorkingRequiresHandoff⟩
  · unpack_step step_grantAuth p x hb at h
    exact ⟨P.wtExclusive, P.handedOffNotHeld, P.predNeverDone, P.succHeldRequiresHandoff,
      P.integratedRequiresDone, P.doneRequiresHandoff, P.succWorkingRequiresHandoff⟩
  · unpack_step step_revokeAuth p x hb at h
    exact ⟨P.wtExclusive, P.handedOffNotHeld, P.predNeverDone, P.succHeldRequiresHandoff,
      P.integratedRequiresDone, P.doneRequiresHandoff, P.succWorkingRequiresHandoff⟩
  · unpack_step step_contractDrift at h
    exact ⟨P.wtExclusive, P.handedOffNotHeld, P.predNeverDone, P.succHeldRequiresHandoff,
      P.integratedRequiresDone, P.doneRequiresHandoff, P.succWorkingRequiresHandoff⟩
  · rw [step_controlledUpdate] at h; cases enc_inj (Option.some.inj h); exact P
  · unpack_step step_orderSuccessor p x hb at h
    exact ⟨P.wtExclusive, P.handedOffNotHeld, P.predNeverDone, P.succHeldRequiresHandoff,
      P.integratedRequiresDone, P.doneRequiresHandoff, P.succWorkingRequiresHandoff⟩
  · unpack_step step_claimSuccessor p x hb at h with hg
    refine ⟨by simp [hg.2.2.1], P.handedOffNotHeld, P.predNeverDone, ?_, ?_, ?_, ?_⟩
    · intro _; exact ⟨hg.2.1, hg.2.2.2.2.1, hg.2.2.2.2.2.1, hg.2.2.2.2.2.2.2.1⟩
    · intro hi'; have := P.integratedRequiresDone hi'; simp [hg.1] at this
    · intro hd; simp at hd
    · intro _; exact ⟨hg.2.2.2.2.1, hg.2.1⟩
  · unpack_step step_releaseOrder p x hb at h
    exact ⟨P.wtExclusive, P.handedOffNotHeld, P.predNeverDone, P.succHeldRequiresHandoff,
      P.integratedRequiresDone, P.doneRequiresHandoff, P.succWorkingRequiresHandoff⟩
  · unpack_step step_rollbackSuccessor p x hb at h with hg
    refine ⟨by simp, P.handedOffNotHeld, P.predNeverDone, by simp, ?_, by simp, by simp⟩
    intro hi'; have := P.integratedRequiresDone hi'; simp [hg.2] at this
  · unpack_step step_predWrite at h; exact P
  · rw [step_predComplete] at h; cases h
  · unpack_step step_breakChain p x hb at h with hg
    refine ⟨by simp, P.handedOffNotHeld, P.predNeverDone, by simp, ?_, by simp, by simp⟩
    intro hi'; have := P.integratedRequiresDone hi'; exact absurd this.1 hg.2
  · unpack_step step_completeTail at h with hg
    have hwf := P.succWorkingRequiresHandoff hg.1
    refine ⟨by simp, P.handedOffNotHeld, P.predNeverDone, by simp,
      fun _ => ⟨rfl, hwf.1⟩, fun _ => ⟨hwf.1, rfl⟩, by simp⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem mutual_exclusion_wt {p : Params} {x : HC} (hr : Reachable M p (enc x)) :
    ¬ (x.predHeld = true ∧ x.succHeld = true) :=
  ((reachable_inv hr).2 x rfl).wtExclusive

theorem old_gen_loses_authority_after_handoff {p : Params} {x : HC}
    (hr : Reachable M p (enc x)) (hh : x.predPhase = 3) (g : Nat) :
    step M p (enc x) ⟨"predWrite", [natV g]⟩ = none := by
  have hnh := ((reachable_inv hr).2 x rfl).handedOffNotHeld hh
  rw [step_predWrite]
  simp [hnh]

theorem unique_successor_no_skip {p : Params} {x : HC} (hb : Bounds p x) (sh auto : Bool)
    (hbad : x.predPhase ≠ 3 ∨ x.handoffRecorded = false ∨ x.stopWriteConfirmed = false ∨
      x.stopWriteFresh = false ∨ x.chainBroken = true) :
    step M p (enc x) ⟨"claimSuccessor", [boolV sh, boolV auto]⟩ = none ∧
    step M p (enc x) ⟨"orderSuccessor", [boolV sh, boolV auto]⟩ = none := by
  constructor
  · rw [step_claimSuccessor p x hb]
    rcases hbad with h | h | h | h | h <;> simp [h]
  · rw [step_orderSuccessor p x hb]
    rcases hbad with h | h | h | h | h <;> simp [h]

theorem frozen_edges_immutable {p : Params} {x : HC} (hf : x.frozen = true) :
    step M p (enc x) ⟨"mutateFrozenEdge", []⟩ = none := by
  rw [step_mutateFrozenEdge]; simp [hf]

theorem handed_off_not_complete {p : Params} {x : HC} (hr : Reachable M p (enc x)) :
    x.predPhase ≠ 4 ∧ step M p (enc x) ⟨"predComplete", []⟩ = none :=
  ⟨((reachable_inv hr).2 x rfl).predNeverDone, step_predComplete p x⟩

theorem auto_advance_requires_valid_auth {p : Params} {x : HC} (hb : Bounds p x) (sh : Bool)
    (hbad : x.authStatus ≠ 1 ∨ x.authContractMatch = false) :
    step M p (enc x) ⟨"claimSuccessor", [boolV sh, boolV true]⟩ = none ∧
    step M p (enc x) ⟨"orderSuccessor", [boolV sh, boolV true]⟩ = none := by
  constructor
  · rw [step_claimSuccessor p x hb]
    rcases hbad with h | h <;> simp [h]
  · rw [step_orderSuccessor p x hb]
    rcases hbad with h | h <;> simp [h]

theorem intent_grants_no_wt_write {p : Params} {x y : HC} (hb : Bounds p x) (hsh : x.succHeld = false) :
    (∀ g wt tg bs, step M p (enc x) ⟨"commitHandoff", [natV g, boolV wt, boolV tg, boolV bs]⟩ = some (enc y) →
      y.succHeld = false) ∧
    (∀ draft cm tm pm, step M p (enc x) ⟨"grantAuth", [boolV draft, boolV cm, boolV tm, boolV pm]⟩ = some (enc y) →
      y.succHeld = false) ∧
    (∀ sh auto, step M p (enc x) ⟨"orderSuccessor", [boolV sh, boolV auto]⟩ = some (enc y) →
      y.succHeld = false) := by
  refine ⟨?_, ?_, ?_⟩
  · intro g wt tg bs h; rw [step_commitHandoff p x hb] at h; obtain ⟨-, heq⟩ := ite_some h; cases enc_inj heq; exact hsh
  · intro draft cm tm pm h; rw [step_grantAuth p x hb] at h; obtain ⟨-, heq⟩ := ite_some h; cases enc_inj heq; exact hsh
  · intro sh auto h; rw [step_orderSuccessor p x hb] at h; obtain ⟨-, heq⟩ := ite_some h; cases enc_inj heq; exact hsh

theorem unintegrated_tail_cannot_complete {p : Params} {x : HC} (ho ig cl vf eqs np : Bool)
    (hbad : ho = true ∨ cl = false ∨ vf = false ∨ (ig = false ∧ (eqs = false ∨ np = false))) :
    step M p (enc x) ⟨"completeTail", [boolV ho, boolV ig, boolV cl, boolV vf, boolV eqs, boolV np]⟩ = none := by
  rw [step_completeTail]
  rcases hbad with h | h | h | ⟨h, h' | h'⟩ <;> simp_all

theorem no_delivery_requires_equal_unpublished_chain {p : Params} {x : HC} {y : State}
    {ho cl vf eqs np : Bool}
    (h : step M p (enc x) ⟨"completeTail", [boolV ho, boolV false, boolV cl, boolV vf, boolV eqs, boolV np]⟩ = some y) :
    cl = true ∧ vf = true ∧ eqs = true ∧ np = true := by
  rw [step_completeTail] at h
  obtain ⟨hg, _⟩ := ite_some h
  simpa using hg.2.2.2.2

theorem release_order_and_rollback_allow_retry {p : Params} {x y : HC} (hb : Bounds p x)
    (hcb : x.chainBroken = false) (ha : x.authStatus = 1) (hcm : x.authContractMatch = true) :
    (step M p (enc x) ⟨"releaseOrder", []⟩ = some (enc y) → y.intentState = 1 ∧ y.succHeld = false) ∧
    (step M p (enc x) ⟨"rollbackSuccessor", []⟩ = some (enc y) →
      y.succHeld = false ∧ y.succPhase = 1 ∧ (x.intentState = 3 → y.intentState = 1)) := by
  constructor
  · intro h
    rw [step_releaseOrder p x hb] at h
    obtain ⟨hg, heq⟩ := ite_some h
    cases enc_inj heq
    simp [hcb, ha, hcm, hg.2]
  · intro h
    rw [step_rollbackSuccessor p x hb] at h
    obtain ⟨_, heq⟩ := ite_some h
    cases enc_inj heq
    refine ⟨rfl, rfl, ?_⟩
    intro hi
    simp [hi, hcb, ha, hcm]

theorem orderSuccessor_manual_preserves_state {p : Params} {x : HC} {sh : Bool} {s' : State}
    (hi : x.intentState < 6)
    (h : step M p (enc x) ⟨"orderSuccessor", [boolV sh, boolV false]⟩ = some s') :
    s' = enc x := by
  have hStep : step M p (enc x) ⟨"orderSuccessor", [boolV sh, boolV false]⟩ =
      if x.succPhase = 1 ∧ x.predPhase = 3 ∧ x.predHeld = false ∧ x.succHeld = false ∧
          x.handoffRecorded = true ∧ x.stopWriteConfirmed = true ∧ x.stopWriteFresh = true ∧
          x.chainBroken = false ∧ sh = true then
        some (enc x)
      else none := by
    kander_step_simp [enc, hi]
  rw [hStep] at h
  split at h
  · exact (Option.some.inj h).symm
  · cases h

end KanderFormal.Proofs.HandoffContract
