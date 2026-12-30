import KanderFormal.Obligations
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ClientProjectChange

namespace KanderFormal.Proofs.ClientProjectChange

open KanderFormal KanderFormal.Machines.ClientProjectChange KanderFormal.Proofs.ProofKit

abbrev M := clientProjectChangeMachine

structure PC where
  phase : Nat
  mode : Nat
  deriving DecidableEq, Repr

def enc (x : PC) : State :=
  [("phase", enumV x.phase), ("mode", enumV x.mode)]

theorem wellTyped : M.wellTyped = true := by decide

theorem enc_inj {x y : PC} (h : enc x = enc y) : x = y := by
  prove_enc_inj

theorem shape {p : Params} {s : State} (hc : M.StateConforms p s) :
    ∃ x : PC, s = enc x ∧ x.phase < 11 ∧ x.mode < 3 := by
  prove_shape

structure InvProps (x : PC) : Prop where
  phaseLt : x.phase < 11
  modeLt : x.mode < 3
  emptyIffNone : x.phase = 0 ↔ x.mode = 0
  serverPhasesOnlyServerMode : (x.phase = 6 ∨ x.phase = 7) → x.mode = 2

theorem inspect_spec (p : Params) (x : PC)
    (mode : Nat) (hasID compatible targetReadable idMatches nameValid : Bool) :
    step M p (enc x) ⟨"inspect", [enumV mode, boolV hasID, boolV compatible,
      boolV targetReadable, boolV idMatches, boolV nameValid]⟩ =
      if mode < 3 ∧ x.phase = 0 ∧ mode ≠ 0 ∧ hasID = true ∧ compatible = true ∧
          targetReadable = true ∧ idMatches = true ∧ nameValid = true then
        some (enc ⟨1, mode⟩)
      else none := by
  kander_step_simp [M, clientProjectChangeMachine, enc]
  ite_close

theorem verifySameServer_spec (p : Params) (x : PC)
    (sameServer bindingMatches nameAllowed : Bool) :
    step M p (enc x) ⟨"verifySameServer", [boolV sameServer, boolV bindingMatches, boolV nameAllowed]⟩ =
      if x.phase = 1 ∧ sameServer = true ∧ bindingMatches = true ∧ nameAllowed = true then
        some (enc { x with phase := 2 })
      else none := by
  kander_step_simp [M, clientProjectChangeMachine, enc]

theorem verifyCrossServer_spec (p : Params) (x : PC)
    (oldServer : Nat) (nameMatches bindingMatches : Bool) (createdEvidence epochEvidence : Nat) :
    step M p (enc x) ⟨"verifyCrossServer", [enumV oldServer, boolV nameMatches, boolV bindingMatches,
      enumV createdEvidence, enumV epochEvidence]⟩ =
      if oldServer < 3 ∧ createdEvidence < 3 ∧ epochEvidence < 3 ∧ x.phase = 1 ∧ x.mode = 1 ∧
          oldServer ≠ 2 ∧ nameMatches = true ∧ bindingMatches = true ∧
          createdEvidence ≠ 2 ∧ epochEvidence ≠ 2 ∧
          (createdEvidence = 1 ∨ epochEvidence = 1) then
        some (enc { x with phase := 2 })
      else none := by
  kander_step_simp [M, clientProjectChangeMachine, enc]

theorem unchanged_spec (p : Params) (x : PC) (alreadyAligned : Bool) :
    step M p (enc x) ⟨"unchanged", [boolV alreadyAligned]⟩ =
      if x.phase = 2 ∧ alreadyAligned = true then some (enc { x with phase := 3 }) else none := by
  kander_step_simp [M, clientProjectChangeMachine, enc]

theorem prompt_spec (p : Params) (x : PC) (yes interactive : Bool) :
    step M p (enc x) ⟨"prompt", [boolV yes, boolV interactive]⟩ =
      if x.phase = 2 ∧ (yes = true ∨ interactive = true) then some (enc { x with phase := 4 }) else none := by
  kander_step_simp [M, clientProjectChangeMachine, enc]

theorem confirm_spec (p : Params) (x : PC) (confirmed notCancelled : Bool) :
    step M p (enc x) ⟨"confirm", [boolV confirmed, boolV notCancelled]⟩ =
      if x.phase = 4 ∧ confirmed = true ∧ notCancelled = true then some (enc { x with phase := 5 }) else none := by
  kander_step_simp [M, clientProjectChangeMachine, enc]

theorem beginServerWrite_spec (p : Params) (x : PC)
    (identityMatches baselineMatches notCancelled : Bool) :
    step M p (enc x) ⟨"beginServerWrite", [boolV identityMatches, boolV baselineMatches, boolV notCancelled]⟩ =
      if x.phase = 5 ∧ x.mode = 2 ∧ identityMatches = true ∧ baselineMatches = true ∧ notCancelled = true then
        some (enc { x with phase := 6 })
      else none := by
  kander_step_simp [M, clientProjectChangeMachine, enc]

theorem serverCommit_spec (p : Params) (x : PC) (accepted : Bool) :
    step M p (enc x) ⟨"serverCommit", [boolV accepted]⟩ =
      if x.phase = 6 ∧ accepted = true then some (enc { x with phase := 7 }) else none := by
  kander_step_simp [M, clientProjectChangeMachine, enc]

theorem beginLocalWrite_spec (p : Params) (x : PC)
    (identityMatches baselineMatches notCancelled : Bool) :
    step M p (enc x) ⟨"beginLocalWrite", [boolV identityMatches, boolV baselineMatches, boolV notCancelled]⟩ =
      if ((x.phase = 5 ∧ x.mode = 1) ∨ (x.phase = 7 ∧ x.mode = 2)) ∧
          identityMatches = true ∧ baselineMatches = true ∧ notCancelled = true then
        some (enc { x with phase := 8 })
      else none := by
  kander_step_simp [M, clientProjectChangeMachine, enc]

theorem finishLocalWrite_spec (p : Params) (x : PC) (succeeded : Bool) :
    step M p (enc x) ⟨"finishLocalWrite", [boolV succeeded]⟩ =
      if x.phase = 8 then some (enc { x with phase := if succeeded then 9 else 10 }) else none := by
  kander_step_simp [M, clientProjectChangeMachine, enc]
  cases succeeded <;> ite_close

theorem resetAfterFailure_spec (p : Params) (x : PC) (freshSnapshot : Bool) :
    step M p (enc x) ⟨"resetAfterFailure", [boolV freshSnapshot]⟩ =
      if x.phase = 10 ∧ freshSnapshot = true then some (enc ⟨0, 0⟩) else none := by
  kander_step_simp [M, clientProjectChangeMachine, enc]

theorem canWriteServer_spec (p : Params) (x : PC) :
    evalQuery M p (enc x) canWriteServerQuery = some (boolV (decide (x.phase = 6))) := by
  kander_step_simp [M, clientProjectChangeMachine, canWriteServerQuery, enc]

theorem canWriteLocal_spec (p : Params) (x : PC) :
    evalQuery M p (enc x) canWriteLocalQuery = some (boolV (decide (x.phase = 8))) := by
  kander_step_simp [M, clientProjectChangeMachine, canWriteLocalQuery, enc]

theorem needsFreshSnapshot_spec (p : Params) (x : PC) :
    evalQuery M p (enc x) needsFreshSnapshotQuery = some (boolV (decide (x.phase = 10))) := by
  kander_step_simp [M, clientProjectChangeMachine, needsFreshSnapshotQuery, enc]

theorem isSettled_spec (p : Params) (x : PC) :
    evalQuery M p (enc x) isSettledQuery = some (boolV (decide (x.phase = 3) || decide (x.phase = 9))) := by
  kander_step_simp [M, clientProjectChangeMachine, isSettledQuery, enc]

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ mode hasID comp read idm nv, mode < 3 ∧
      e = ⟨"inspect", [enumV mode, boolV hasID, boolV comp, boolV read, boolV idm, boolV nv]⟩) ∨
    (∃ ss bm na, e = ⟨"verifySameServer", [boolV ss, boolV bm, boolV na]⟩) ∨
    (∃ os nm bm ce ee, os < 3 ∧ ce < 3 ∧ ee < 3 ∧
      e = ⟨"verifyCrossServer", [enumV os, boolV nm, boolV bm, enumV ce, enumV ee]⟩) ∨
    (∃ al, e = ⟨"unchanged", [boolV al]⟩) ∨
    (∃ y i, e = ⟨"prompt", [boolV y, boolV i]⟩) ∨
    (∃ c nc, e = ⟨"confirm", [boolV c, boolV nc]⟩) ∨
    (∃ im bm nc, e = ⟨"beginServerWrite", [boolV im, boolV bm, boolV nc]⟩) ∨
    (∃ acc, e = ⟨"serverCommit", [boolV acc]⟩) ∨
    (∃ im bm nc, e = ⟨"beginLocalWrite", [boolV im, boolV bm, boolV nc]⟩) ∨
    (∃ succ, e = ⟨"finishLocalWrite", [boolV succ]⟩) ∨
    (∃ fs, e = ⟨"resetAfterFailure", [boolV fs]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := Scalar.accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  change ev ∈ [_, _, _, _, _, _, _, _, _, _, _] at hmem
  simp only [List.mem_cons, List.not_mem_nil, or_false] at hmem
  rcases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

def cert : SafetyCert M where
  Inv := fun p s => M.StateConforms p s ∧ ∃ x, s = enc x ∧ InvProps x
  init := fun p => ⟨initial_conforms wellTyped p, ⟨⟨0, 0⟩, rfl, by props_close⟩⟩
  step := fun p s s' e h hs => by
    obtain ⟨hc, x, rfl, hi⟩ := h
    have hc' := step_preserves_conforms hc hs
    refine ⟨hc', ?_⟩
    rcases accepted_cases hs with
      ⟨mode, hasID, comp, read, idm, nv, hm, rfl⟩ |
      ⟨ss, bm, na, rfl⟩ |
      ⟨os, nm, bm, ce, ee, hos, hce, hee, rfl⟩ |
      ⟨al, rfl⟩ |
      ⟨y, i, rfl⟩ |
      ⟨c, nc, rfl⟩ |
      ⟨im, bm, nc, rfl⟩ |
      ⟨acc, rfl⟩ |
      ⟨im, bm, nc, rfl⟩ |
      ⟨succ, rfl⟩ |
      ⟨fs, rfl⟩
    · rw [inspect_spec] at hs; obtain ⟨hg, rfl⟩ := ite_some_enc hs
      exact ⟨⟨1, mode⟩, rfl, by props_close⟩
    · rw [verifySameServer_spec] at hs; obtain ⟨hg, rfl⟩ := ite_some_enc hs
      exact ⟨{ x with phase := 2 }, rfl, by have := hi.phaseLt; have := hi.modeLt; have := hi.emptyIffNone; props_close⟩
    · rw [verifyCrossServer_spec] at hs; obtain ⟨hg, rfl⟩ := ite_some_enc hs
      exact ⟨{ x with phase := 2 }, rfl, by have := hi.phaseLt; have := hi.modeLt; have := hi.emptyIffNone; props_close⟩
    · rw [unchanged_spec] at hs; obtain ⟨hg, rfl⟩ := ite_some_enc hs
      exact ⟨{ x with phase := 3 }, rfl, by have := hi.phaseLt; have := hi.modeLt; have := hi.emptyIffNone; props_close⟩
    · rw [prompt_spec] at hs; obtain ⟨hg, rfl⟩ := ite_some_enc hs
      exact ⟨{ x with phase := 4 }, rfl, by have := hi.phaseLt; have := hi.modeLt; have := hi.emptyIffNone; props_close⟩
    · rw [confirm_spec] at hs; obtain ⟨hg, rfl⟩ := ite_some_enc hs
      exact ⟨{ x with phase := 5 }, rfl, by have := hi.phaseLt; have := hi.modeLt; have := hi.emptyIffNone; props_close⟩
    · rw [beginServerWrite_spec] at hs; obtain ⟨hg, rfl⟩ := ite_some_enc hs
      exact ⟨{ x with phase := 6 }, rfl, by have := hi.phaseLt; have := hi.modeLt; have := hi.emptyIffNone; props_close⟩
    · rw [serverCommit_spec] at hs; obtain ⟨hg, rfl⟩ := ite_some_enc hs
      exact ⟨{ x with phase := 7 }, rfl, by have := hi.phaseLt; have := hi.modeLt; have := hi.emptyIffNone; have := hi.serverPhasesOnlyServerMode; props_close⟩
    · rw [beginLocalWrite_spec] at hs; obtain ⟨hg, rfl⟩ := ite_some_enc hs
      exact ⟨{ x with phase := 8 }, rfl, by have := hi.phaseLt; have := hi.modeLt; have := hi.emptyIffNone; props_close⟩
    · rw [finishLocalWrite_spec] at hs; obtain ⟨hg, rfl⟩ := ite_some_enc hs
      exact ⟨{ x with phase := if succ then 9 else 10 }, rfl, by
        cases succ <;> (have := hi.phaseLt; have := hi.modeLt; have := hi.emptyIffNone; props_close)⟩
    · rw [resetAfterFailure_spec] at hs; obtain ⟨hg, rfl⟩ := ite_some_enc hs
      exact ⟨⟨0, 0⟩, rfl, by props_close⟩

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) :
    ∃ x : PC, s = enc x ∧ InvProps x := (cert.reachable h).2

theorem inspect_requires_valid_target {p : Params} {s : State} (h : Reachable M p s)
    (mode : Nat) (hasID compatible targetReadable idMatches nameValid : Bool)
    (bad : mode = 0 ∨ hasID = false ∨ compatible = false ∨ targetReadable = false ∨ idMatches = false ∨ nameValid = false) :
    step M p s ⟨"inspect", [enumV mode, boolV hasID, boolV compatible,
      boolV targetReadable, boolV idMatches, boolV nameValid]⟩ = none := by
  obtain ⟨x, rfl, _⟩ := reachable_inv h
  rw [inspect_spec]
  rcases bad with rfl | rfl | rfl | rfl | rfl | rfl <;> simp

theorem crossServer_requires_continuity_evidence {p : Params} {s : State} (h : Reachable M p s)
    (oldServer : Nat) (nameMatches bindingMatches : Bool) (createdEvidence epochEvidence : Nat)
    (bad : oldServer = 2 ∨ nameMatches = false ∨ bindingMatches = false ∨
      createdEvidence = 2 ∨ epochEvidence = 2 ∨ (createdEvidence ≠ 1 ∧ epochEvidence ≠ 1)) :
    step M p s ⟨"verifyCrossServer", [enumV oldServer, boolV nameMatches, boolV bindingMatches,
      enumV createdEvidence, enumV epochEvidence]⟩ = none := by
  obtain ⟨x, rfl, _⟩ := reachable_inv h
  rw [verifyCrossServer_spec]
  rcases bad with rfl | rfl | rfl | rfl | rfl | ⟨h1, h2⟩ <;> simp_all

theorem localSync_never_writes_server {p : Params} {s : State} (h : Reachable M p s)
    {x : PC} (hx : s = enc x) (hm : x.mode = 1) :
    x.phase ≠ 6 ∧ x.phase ≠ 7 ∧
    ∀ im bm nc, step M p s ⟨"beginServerWrite", [boolV im, boolV bm, boolV nc]⟩ = none := by
  obtain ⟨y, hy, hi⟩ := reachable_inv h
  have : x = y := enc_inj (hx.symm.trans hy)
  subst this
  refine ⟨fun h6 => by have := hi.serverPhasesOnlyServerMode (.inl h6); omega,
    fun h7 => by have := hi.serverPhasesOnlyServerMode (.inr h7); omega,
    fun im bm nc => by rw [hx, beginServerWrite_spec]; simp [hm]⟩

theorem serverThenLocal_localWrite_requires_commit {p : Params} {s : State} (h : Reachable M p s)
    {x : PC} (hx : s = enc x) (hm : x.mode = 2) :
    (∀ im bm nc, x.phase ≠ 7 → step M p s ⟨"beginLocalWrite", [boolV im, boolV bm, boolV nc]⟩ = none) ∧
    step M p s ⟨"serverCommit", [boolV false]⟩ = none := by
  subst hx
  refine ⟨fun im bm nc h7 => by rw [beginLocalWrite_spec]; simp [hm, h7],
    by rw [serverCommit_spec]; simp⟩

theorem prompt_and_confirm_gates {p : Params} {s : State} (h : Reachable M p s) :
    step M p s ⟨"prompt", [boolV false, boolV false]⟩ = none ∧
    (∀ nc, step M p s ⟨"confirm", [boolV false, boolV nc]⟩ = none) ∧
    (∀ c, step M p s ⟨"confirm", [boolV c, boolV false]⟩ = none) := by
  obtain ⟨x, rfl, _⟩ := reachable_inv h
  exact ⟨by rw [prompt_spec]; simp,
    fun nc => by rw [confirm_spec]; simp,
    fun c => by rw [confirm_spec]; simp⟩

theorem prewrite_drift_and_cancel_refused {p : Params} {s : State} (h : Reachable M p s)
    (im bm nc : Bool) (bad : im = false ∨ bm = false ∨ nc = false) :
    step M p s ⟨"beginLocalWrite", [boolV im, boolV bm, boolV nc]⟩ = none ∧
    step M p s ⟨"beginServerWrite", [boolV im, boolV bm, boolV nc]⟩ = none := by
  obtain ⟨x, rfl, _⟩ := reachable_inv h
  constructor
  · rw [beginLocalWrite_spec]; rcases bad with rfl | rfl | rfl <;> simp
  · rw [beginServerWrite_spec]; rcases bad with rfl | rfl | rfl <;> simp

theorem localFailed_blocks_writes_until_reset {p : Params} {s : State} (h : Reachable M p s)
    {x : PC} (hx : s = enc x) (hf : x.phase = 10) :
    (∀ im bm nc, step M p s ⟨"beginLocalWrite", [boolV im, boolV bm, boolV nc]⟩ = none) ∧
    (∀ im bm nc, step M p s ⟨"beginServerWrite", [boolV im, boolV bm, boolV nc]⟩ = none) ∧
    step M p s ⟨"resetAfterFailure", [boolV false]⟩ = none ∧
    (∀ e s', step M p s e = some s' → e = ⟨"resetAfterFailure", [boolV true]⟩ ∧ s' = initial M p) := by
  subst hx
  refine ⟨fun im bm nc => by rw [beginLocalWrite_spec]; simp [hf],
    fun im bm nc => by rw [beginServerWrite_spec]; simp [hf],
    by rw [resetAfterFailure_spec]; simp, ?_⟩
  intro e s' hs
  rcases accepted_cases hs with
    ⟨mode, hasID, comp, read, idm, nv, _, rfl⟩ |
    ⟨ss, bm, na, rfl⟩ |
    ⟨os, nm, bm, ce, ee, _, _, _, rfl⟩ |
    ⟨al, rfl⟩ |
    ⟨y, i, rfl⟩ |
    ⟨c, nc, rfl⟩ |
    ⟨im, bm, nc, rfl⟩ |
    ⟨acc, rfl⟩ |
    ⟨im, bm, nc, rfl⟩ |
    ⟨succ, rfl⟩ |
    ⟨fs, rfl⟩
  · rw [inspect_spec] at hs; simp [hf] at hs
  · rw [verifySameServer_spec] at hs; simp [hf] at hs
  · rw [verifyCrossServer_spec] at hs; simp [hf] at hs
  · rw [unchanged_spec] at hs; simp [hf] at hs
  · rw [prompt_spec] at hs; simp [hf] at hs
  · rw [confirm_spec] at hs; simp [hf] at hs
  · rw [beginServerWrite_spec] at hs; simp [hf] at hs
  · rw [serverCommit_spec] at hs; simp [hf] at hs
  · rw [beginLocalWrite_spec] at hs; simp [hf] at hs
  · rw [finishLocalWrite_spec] at hs; simp [hf] at hs
  · rw [resetAfterFailure_spec] at hs
    obtain ⟨⟨_, rfl⟩, rfl⟩ := ite_some_enc hs
    exact ⟨rfl, rfl⟩

inductive AttemptRun (p : Params) : List Event → State → Prop where
  | init : AttemptRun p [] (initial M p)
  | step {es : List Event} {s s' : State} (e : Event) (prior : AttemptRun p es s)
      (noReset : e.name ≠ "resetAfterFailure")
      (h : KanderFormal.step M p s e = some s') : AttemptRun p (es ++ [e]) s'

theorem AttemptRun.reachable {p : Params} {es : List Event} {s : State} (h : AttemptRun p es s) :
    Reachable M p s := by
  induction h with
  | init => exact .init
  | step e _ _ hs ih => exact .step e ih hs

def InspectedEv (mode : Nat) (es : List Event) : Prop :=
  ⟨"inspect", [enumV mode, boolV true, boolV true, boolV true, boolV true, boolV true]⟩ ∈ es

def VerifiedEv (mode : Nat) (es : List Event) : Prop :=
  InspectedEv mode es ∧
  (⟨"verifySameServer", [boolV true, boolV true, boolV true]⟩ ∈ es ∨
    (mode = 1 ∧ ∃ os ce ee, os < 3 ∧ os ≠ 2 ∧ ce < 3 ∧ ce ≠ 2 ∧ ee < 3 ∧ ee ≠ 2 ∧
      (ce = 1 ∨ ee = 1) ∧
      ⟨"verifyCrossServer", [enumV os, boolV true, boolV true, enumV ce, enumV ee]⟩ ∈ es))

def PermittedEv (mode : Nat) (es : List Event) : Prop :=
  VerifiedEv mode es ∧
  ∃ yes interactive, ⟨"prompt", [boolV yes, boolV interactive]⟩ ∈ es ∧ (yes = true ∨ interactive = true)

def ConfirmedEv (mode : Nat) (es : List Event) : Prop :=
  PermittedEv mode es ∧ ⟨"confirm", [boolV true, boolV true]⟩ ∈ es

def ServerWrittenEv (es : List Event) : Prop :=
  ConfirmedEv 2 es ∧ ⟨"beginServerWrite", [boolV true, boolV true, boolV true]⟩ ∈ es

def ServerCommittedEv (es : List Event) : Prop :=
  ServerWrittenEv es ∧ ⟨"serverCommit", [boolV true]⟩ ∈ es

def NoServerWriteEv (es : List Event) : Prop :=
  ∀ e ∈ es, e.name ≠ "beginServerWrite" ∧ e.name ≠ "serverCommit"

def LocalAuthorizedEv (mode : Nat) (es : List Event) : Prop :=
  ConfirmedEv mode es ∧
  ⟨"beginLocalWrite", [boolV true, boolV true, boolV true]⟩ ∈ es ∧
  ((mode = 1 ∧ NoServerWriteEv es) ∨ (mode = 2 ∧ ServerCommittedEv es))

private theorem InspectedEv.mono {m : Nat} {es : List Event} {e : Event} (h : InspectedEv m es) :
    InspectedEv m (es ++ [e]) := List.mem_append_left _ h

private theorem VerifiedEv.mono {m : Nat} {es : List Event} {e : Event} (h : VerifiedEv m es) :
    VerifiedEv m (es ++ [e]) := by
  refine ⟨h.1.mono, ?_⟩
  rcases h.2 with hsame | ⟨hm, os, ce, ee, h1, h2, h3, h4, h5, h6, h7, hmem⟩
  · exact .inl (List.mem_append_left _ hsame)
  · exact .inr ⟨hm, os, ce, ee, h1, h2, h3, h4, h5, h6, h7, List.mem_append_left _ hmem⟩

private theorem PermittedEv.mono {m : Nat} {es : List Event} {e : Event} (h : PermittedEv m es) :
    PermittedEv m (es ++ [e]) := by
  obtain ⟨hv, y, i, hm, hyi⟩ := h
  exact ⟨hv.mono, y, i, List.mem_append_left _ hm, hyi⟩

private theorem ConfirmedEv.mono {m : Nat} {es : List Event} {e : Event} (h : ConfirmedEv m es) :
    ConfirmedEv m (es ++ [e]) := ⟨h.1.mono, List.mem_append_left _ h.2⟩

private theorem ServerWrittenEv.mono {es : List Event} {e : Event} (h : ServerWrittenEv es) :
    ServerWrittenEv (es ++ [e]) := ⟨h.1.mono, List.mem_append_left _ h.2⟩

private theorem ServerCommittedEv.mono {es : List Event} {e : Event} (h : ServerCommittedEv es) :
    ServerCommittedEv (es ++ [e]) := ⟨h.1.mono, List.mem_append_left _ h.2⟩

private theorem NoServerWriteEv.snoc {es : List Event} {e : Event}
    (h : NoServerWriteEv es) (h1 : e.name ≠ "beginServerWrite") (h2 : e.name ≠ "serverCommit") :
    NoServerWriteEv (es ++ [e]) := by
  intro x hx
  rcases List.mem_append.mp hx with hx | hx
  · exact h x hx
  · rw [List.mem_singleton] at hx; subst hx; exact ⟨h1, h2⟩

theorem attempt_history {p : Params} {es : List Event} {s : State} (h : AttemptRun p es s) :
    ∀ x : PC, s = enc x →
      (x.phase = 0 → es = []) ∧
      (x.mode = 1 → NoServerWriteEv es) ∧
      (x.phase = 1 → InspectedEv x.mode es) ∧
      (x.phase = 2 → VerifiedEv x.mode es) ∧
      (x.phase = 4 → PermittedEv x.mode es) ∧
      (x.phase = 5 → ConfirmedEv x.mode es) ∧
      (x.phase = 6 → ServerWrittenEv es) ∧
      (x.phase = 7 → ServerCommittedEv es) ∧
      ((x.phase = 8 ∨ x.phase = 9 ∨ x.phase = 10) → LocalAuthorizedEv x.mode es) := by
  induction h with
  | init =>
    intro x hx
    have : x = ⟨0, 0⟩ := enc_inj hx.symm
    subst this
    refine ⟨fun _ => rfl, fun h => by simp at h, fun h => by simp at h, fun h => by simp at h,
      fun h => by simp at h, fun h => by simp at h, fun h => by simp at h,
      fun h => by simp at h, fun h => by simp at h⟩
  | @step es s s' e prior noReset hs ih =>
    obtain ⟨x, rfl, hi⟩ := reachable_inv prior.reachable
    obtain ⟨ih0, ihNoSrv, ih1, ih2, ih4, ih5, ih6, ih7, ih8⟩ := ih x rfl
    intro y hy
    rcases accepted_cases hs with
      ⟨mode, hasID, comp, read, idm, nv, hm, rfl⟩ |
      ⟨ss, bm, na, rfl⟩ |
      ⟨os, nm, bm, ce, ee, hos, hce, hee, rfl⟩ |
      ⟨al, rfl⟩ |
      ⟨yes, inter, rfl⟩ |
      ⟨conf, nc, rfl⟩ |
      ⟨im, bm, nc, rfl⟩ |
      ⟨acc, rfl⟩ |
      ⟨im, bm, nc, rfl⟩ |
      ⟨succ, rfl⟩ |
      ⟨fs, rfl⟩
    · rw [inspect_spec] at hs
      obtain ⟨⟨_, hx0, hmn, rfl, rfl, rfl, rfl, rfl⟩, rfl⟩ := ite_some_enc hs
      have := enc_inj hy.symm; subst this
      have hno0 : NoServerWriteEv es := by
        rw [ih0 hx0]; intro _ hev; cases hev
      refine ⟨fun h => by simp at h,
        fun _ => hno0.snoc (by simp) (by simp),
        fun _ => by simp [InspectedEv],
        fun h => by simp at h, fun h => by simp at h, fun h => by simp at h,
        fun h => by simp at h, fun h => by simp at h, fun h => by simp at h⟩
    · rw [verifySameServer_spec] at hs
      obtain ⟨⟨hx1, rfl, rfl, rfl⟩, rfl⟩ := ite_some_enc hs
      have := enc_inj hy.symm; subst this
      refine ⟨fun h => by simp at h,
        fun hm => (ihNoSrv hm).snoc (by simp) (by simp),
        fun h => by simp at h,
        fun _ => ⟨(ih1 hx1).mono, .inl (by simp)⟩,
        fun h => by simp at h, fun h => by simp at h, fun h => by simp at h,
        fun h => by simp at h, fun h => by simp at h⟩
    · rw [verifyCrossServer_spec] at hs
      obtain ⟨⟨_, _, _, hx1, hxm, hos2, rfl, rfl, hce2, hee2, hev⟩, rfl⟩ := ite_some_enc hs
      have := enc_inj hy.symm; subst this
      refine ⟨fun h => by simp at h,
        fun hm => (ihNoSrv hm).snoc (by simp) (by simp),
        fun h => by simp at h,
        fun _ => ⟨(ih1 hx1).mono, .inr ⟨hxm, os, ce, ee, hos, hos2, hce, hce2, hee, hee2, hev, by simp⟩⟩,
        fun h => by simp at h, fun h => by simp at h, fun h => by simp at h,
        fun h => by simp at h, fun h => by simp at h⟩
    · rw [unchanged_spec] at hs
      obtain ⟨⟨_, rfl⟩, rfl⟩ := ite_some_enc hs
      have := enc_inj hy.symm; subst this
      refine ⟨fun h => by simp at h,
        fun hm => (ihNoSrv hm).snoc (by simp) (by simp),
        fun h => by simp at h, fun h => by simp at h, fun h => by simp at h,
        fun h => by simp at h, fun h => by simp at h, fun h => by simp at h, fun h => by simp at h⟩
    · rw [prompt_spec] at hs
      obtain ⟨⟨hx2, hyi⟩, rfl⟩ := ite_some_enc hs
      have := enc_inj hy.symm; subst this
      refine ⟨fun h => by simp at h,
        fun hm => (ihNoSrv hm).snoc (by simp) (by simp),
        fun h => by simp at h, fun h => by simp at h,
        fun _ => ⟨(ih2 hx2).mono, yes, inter, by simp, hyi⟩,
        fun h => by simp at h, fun h => by simp at h, fun h => by simp at h, fun h => by simp at h⟩
    · rw [confirm_spec] at hs
      obtain ⟨⟨hx4, rfl, rfl⟩, rfl⟩ := ite_some_enc hs
      have := enc_inj hy.symm; subst this
      refine ⟨fun h => by simp at h,
        fun hm => (ihNoSrv hm).snoc (by simp) (by simp),
        fun h => by simp at h, fun h => by simp at h, fun h => by simp at h,
        fun _ => ⟨(ih4 hx4).mono, by simp⟩,
        fun h => by simp at h, fun h => by simp at h, fun h => by simp at h⟩
    · rw [beginServerWrite_spec] at hs
      obtain ⟨⟨hx5, hxm, rfl, rfl, rfl⟩, rfl⟩ := ite_some_enc hs
      have := enc_inj hy.symm; subst this
      refine ⟨fun h => by simp at h,
        fun hm => by simp [hxm] at hm,
        fun h => by simp at h, fun h => by simp at h, fun h => by simp at h, fun h => by simp at h,
        fun _ => ⟨hxm ▸ (ih5 hx5).mono, by simp⟩,
        fun h => by simp at h, fun h => by simp at h⟩
    · rw [serverCommit_spec] at hs
      obtain ⟨⟨hx6, rfl⟩, rfl⟩ := ite_some_enc hs
      have := enc_inj hy.symm; subst this
      have hxm : x.mode = 2 := hi.serverPhasesOnlyServerMode (.inl hx6)
      refine ⟨fun h => by simp at h,
        fun hm => by simp [hxm] at hm,
        fun h => by simp at h, fun h => by simp at h, fun h => by simp at h,
        fun h => by simp at h, fun h => by simp at h,
        fun _ => ⟨(ih6 hx6).mono, by simp⟩,
        fun h => by simp at h⟩
    · rw [beginLocalWrite_spec] at hs
      obtain ⟨⟨hsrc, rfl, rfl, rfl⟩, rfl⟩ := ite_some_enc hs
      have := enc_inj hy.symm; subst this
      refine ⟨fun h => by simp at h,
        fun hm => (ihNoSrv hm).snoc (by simp) (by simp),
        fun h => by simp at h, fun h => by simp at h, fun h => by simp at h,
        fun h => by simp at h, fun h => by simp at h, fun h => by simp at h,
        fun _ => ?_⟩
      rcases hsrc with ⟨hx5, hxm⟩ | ⟨hx7, hxm⟩
      · exact ⟨(ih5 hx5).mono, by simp, .inl ⟨hxm, (ihNoSrv hxm).snoc (by simp) (by simp)⟩⟩
      · have hcom := ih7 hx7
        exact ⟨hxm ▸ hcom.1.1.mono, by simp, .inr ⟨hxm, hcom.mono⟩⟩
    · rw [finishLocalWrite_spec] at hs
      obtain ⟨hx8, rfl⟩ := ite_some_enc hs
      have := enc_inj hy.symm; subst this
      have hloc := ih8 (.inl hx8)
      have hloc' : LocalAuthorizedEv x.mode (es ++ [⟨"finishLocalWrite", [boolV succ]⟩]) := by
        refine ⟨hloc.1.mono, List.mem_append_left _ hloc.2.1, ?_⟩
        rcases hloc.2.2 with ⟨hm1, hns⟩ | ⟨hm2, hsc⟩
        · exact .inl ⟨hm1, hns.snoc (by simp) (by simp)⟩
        · exact .inr ⟨hm2, hsc.mono⟩
      cases succ
      · refine ⟨fun h => by simp at h,
          fun hm => (ihNoSrv hm).snoc (by simp) (by simp),
          fun h => by simp at h, fun h => by simp at h, fun h => by simp at h,
          fun h => by simp at h, fun h => by simp at h, fun h => by simp at h, fun _ => hloc'⟩
      · refine ⟨fun h => by simp at h,
          fun hm => (ihNoSrv hm).snoc (by simp) (by simp),
          fun h => by simp at h, fun h => by simp at h, fun h => by simp at h,
          fun h => by simp at h, fun h => by simp at h, fun h => by simp at h, fun _ => hloc'⟩
    · exact absurd rfl noReset

theorem witness_localSync_sameServer_completed (p : Params) :
    (do
      let s ← step M p (initial M p) ⟨"inspect", [enumV 1, boolV true, boolV true, boolV true, boolV true, boolV true]⟩
      let s ← step M p s ⟨"verifySameServer", [boolV true, boolV true, boolV true]⟩
      let s ← step M p s ⟨"prompt", [boolV false, boolV true]⟩
      let s ← step M p s ⟨"confirm", [boolV true, boolV true]⟩
      let s ← step M p s ⟨"beginLocalWrite", [boolV true, boolV true, boolV true]⟩
      step M p s ⟨"finishLocalWrite", [boolV true]⟩) = some (enc ⟨9, 1⟩) := by
  have h0 : initial M p = enc ⟨0, 0⟩ := rfl
  rw [h0]
  simp [inspect_spec, verifySameServer_spec, prompt_spec, confirm_spec, beginLocalWrite_spec, finishLocalWrite_spec]

theorem witness_localSync_sameServer_unchanged (p : Params) :
    (do
      let s ← step M p (initial M p) ⟨"inspect", [enumV 1, boolV true, boolV true, boolV true, boolV true, boolV true]⟩
      let s ← step M p s ⟨"verifySameServer", [boolV true, boolV true, boolV true]⟩
      step M p s ⟨"unchanged", [boolV true]⟩) = some (enc ⟨3, 1⟩) := by
  have h0 : initial M p = enc ⟨0, 0⟩ := rfl
  rw [h0]
  simp [inspect_spec, verifySameServer_spec, unchanged_spec]

theorem witness_localSync_crossServer_offline_epoch_completed (p : Params) :
    (do
      let s ← step M p (initial M p) ⟨"inspect", [enumV 1, boolV true, boolV true, boolV true, boolV true, boolV true]⟩
      let s ← step M p s ⟨"verifyCrossServer", [enumV 1, boolV true, boolV true, enumV 0, enumV 1]⟩
      let s ← step M p s ⟨"prompt", [boolV true, boolV false]⟩
      let s ← step M p s ⟨"confirm", [boolV true, boolV true]⟩
      let s ← step M p s ⟨"beginLocalWrite", [boolV true, boolV true, boolV true]⟩
      step M p s ⟨"finishLocalWrite", [boolV true]⟩) = some (enc ⟨9, 1⟩) := by
  have h0 : initial M p = enc ⟨0, 0⟩ := rfl
  rw [h0]
  simp [inspect_spec, verifyCrossServer_spec, prompt_spec, confirm_spec, beginLocalWrite_spec, finishLocalWrite_spec]

theorem witness_localSync_crossServer_offline_created_completed (p : Params) :
    (do
      let s ← step M p (initial M p) ⟨"inspect", [enumV 1, boolV true, boolV true, boolV true, boolV true, boolV true]⟩
      let s ← step M p s ⟨"verifyCrossServer", [enumV 1, boolV true, boolV true, enumV 1, enumV 0]⟩
      let s ← step M p s ⟨"prompt", [boolV true, boolV false]⟩
      let s ← step M p s ⟨"confirm", [boolV true, boolV true]⟩
      let s ← step M p s ⟨"beginLocalWrite", [boolV true, boolV true, boolV true]⟩
      step M p s ⟨"finishLocalWrite", [boolV true]⟩) = some (enc ⟨9, 1⟩) := by
  have h0 : initial M p = enc ⟨0, 0⟩ := rfl
  rw [h0]
  simp [inspect_spec, verifyCrossServer_spec, prompt_spec, confirm_spec, beginLocalWrite_spec, finishLocalWrite_spec]

theorem witness_serverThenLocal_completed (p : Params) :
    (do
      let s ← step M p (initial M p) ⟨"inspect", [enumV 2, boolV true, boolV true, boolV true, boolV true, boolV true]⟩
      let s ← step M p s ⟨"verifySameServer", [boolV true, boolV true, boolV true]⟩
      let s ← step M p s ⟨"prompt", [boolV true, boolV false]⟩
      let s ← step M p s ⟨"confirm", [boolV true, boolV true]⟩
      let s ← step M p s ⟨"beginServerWrite", [boolV true, boolV true, boolV true]⟩
      let s ← step M p s ⟨"serverCommit", [boolV true]⟩
      let s ← step M p s ⟨"beginLocalWrite", [boolV true, boolV true, boolV true]⟩
      step M p s ⟨"finishLocalWrite", [boolV true]⟩) = some (enc ⟨9, 2⟩) := by
  have h0 : initial M p = enc ⟨0, 0⟩ := rfl
  rw [h0]
  simp [inspect_spec, verifySameServer_spec, prompt_spec, confirm_spec, beginServerWrite_spec,
    serverCommit_spec, beginLocalWrite_spec, finishLocalWrite_spec]

theorem witness_localFailed_reset_and_reverify_completed (p : Params) :
    (do
      let s ← step M p (initial M p) ⟨"inspect", [enumV 1, boolV true, boolV true, boolV true, boolV true, boolV true]⟩
      let s ← step M p s ⟨"verifySameServer", [boolV true, boolV true, boolV true]⟩
      let s ← step M p s ⟨"prompt", [boolV true, boolV false]⟩
      let s ← step M p s ⟨"confirm", [boolV true, boolV true]⟩
      let s ← step M p s ⟨"beginLocalWrite", [boolV true, boolV true, boolV true]⟩
      let s ← step M p s ⟨"finishLocalWrite", [boolV false]⟩
      let s ← step M p s ⟨"resetAfterFailure", [boolV true]⟩
      let s ← step M p s ⟨"inspect", [enumV 1, boolV true, boolV true, boolV true, boolV true, boolV true]⟩
      let s ← step M p s ⟨"verifySameServer", [boolV true, boolV true, boolV true]⟩
      let s ← step M p s ⟨"prompt", [boolV true, boolV false]⟩
      let s ← step M p s ⟨"confirm", [boolV true, boolV true]⟩
      let s ← step M p s ⟨"beginLocalWrite", [boolV true, boolV true, boolV true]⟩
      step M p s ⟨"finishLocalWrite", [boolV true]⟩) = some (enc ⟨9, 1⟩) := by
  have h0 : initial M p = enc ⟨0, 0⟩ := rfl
  rw [h0]
  simp [inspect_spec, verifySameServer_spec, prompt_spec, confirm_spec, beginLocalWrite_spec,
    finishLocalWrite_spec, resetAfterFailure_spec]

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_inv,
  ``inspect_spec,
  ``verifySameServer_spec,
  ``verifyCrossServer_spec,
  ``unchanged_spec,
  ``prompt_spec,
  ``confirm_spec,
  ``beginServerWrite_spec,
  ``serverCommit_spec,
  ``beginLocalWrite_spec,
  ``finishLocalWrite_spec,
  ``resetAfterFailure_spec,
  ``canWriteServer_spec,
  ``canWriteLocal_spec,
  ``needsFreshSnapshot_spec,
  ``isSettled_spec,
  ``inspect_requires_valid_target,
  ``crossServer_requires_continuity_evidence,
  ``localSync_never_writes_server,
  ``serverThenLocal_localWrite_requires_commit,
  ``prompt_and_confirm_gates,
  ``prewrite_drift_and_cancel_refused,
  ``localFailed_blocks_writes_until_reset,
  ``attempt_history,
  ``witness_localSync_sameServer_completed,
  ``witness_localSync_sameServer_unchanged,
  ``witness_localSync_crossServer_offline_epoch_completed,
  ``witness_localSync_crossServer_offline_created_completed,
  ``witness_serverThenLocal_completed,
  ``witness_localFailed_reset_and_reverify_completed
]

end KanderFormal.Proofs.ClientProjectChange
