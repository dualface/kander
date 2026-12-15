import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ClientCredential

namespace KanderFormal.Proofs.ClientCredential

open KanderFormal KanderFormal.Machines.ClientCredential KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := clientCredentialMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Cc where
  file : Nat
  execGen : Nat
  headGen : Nat
  latestPointsHere : Bool
  lost : Bool
  delivered : Bool
  stopAttempted : Bool
  sessionStage : Nat
  retained : Bool
  replaceRetained : Bool
  deriving DecidableEq, Repr

def enc (x : Cc) : State :=
  [("file", enumV x.file), ("execGen", natV x.execGen), ("headGen", natV x.headGen),
    ("latestPointsHere", boolV x.latestPointsHere), ("lost", boolV x.lost),
    ("delivered", boolV x.delivered), ("stopAttempted", boolV x.stopAttempted),
    ("sessionStage", enumV x.sessionStage), ("retained", boolV x.retained),
    ("replaceRetained", boolV x.replaceRetained)]

theorem enc_inj {x y : Cc} (h : enc x = enc y) : x = y := by
  prove_enc_inj enc

theorem shape {pm : Params} {s : State} (h : M.StateConforms pm s) :
    ∃ x, s = enc x ∧ x.file < 3 ∧ x.execGen ≤ pm "maxGen" ∧ x.headGen ≤ pm "maxGen" ∧ x.sessionStage < 3 := by
  prove_shape

theorem step_saveNew (pm : Params) (x : Cc) (g : Nat) (same : Bool) :
    step M pm (enc x) ⟨"saveNew", [natV g, boolV same]⟩ =
      if g ≤ pm "maxGen" ∧ g ≠ 0 ∧ x.file ≠ 2 ∧ (x.file = 0 ∨ x.execGen = g) ∧
          (x.headGen < g ∨ (x.headGen = g ∧ same = true)) then
        some (enc { x with replaceRetained := false, file := 1, execGen := g, headGen := g, latestPointsHere := true })
      else none := by
  kander_step_simp [enc]
  ite_close

theorem step_saveSuccessor (pm : Params) (x : Cc) (g : Nat) :
    step M pm (enc x) ⟨"saveSuccessor", [natV g]⟩ =
      if g ≤ pm "maxGen" ∧ g ≠ 0 ∧ x.headGen < g then
        some (enc { x with replaceRetained := false, headGen := g, latestPointsHere := false })
      else none := by
  kander_step_simp [enc]
  ite_close

theorem step_mergeWrite (pm : Params) (x : Cc) (hss : x.sessionStage < 3)
    (idOk nl nd ns : Bool) (sess : Nat) (hs : sess < 3) (sComp : Bool) :
    step M pm (enc x) ⟨"mergeWrite", [boolV idOk, boolV nl, boolV nd, boolV ns, enumV sess, boolV sComp]⟩ =
      if x.file = 1 ∧ idOk = true ∧ sComp = true then
        some (enc { x with
          replaceRetained := false, lost := x.lost || nl,
          delivered := x.delivered || nd,
          stopAttempted := x.stopAttempted || ns,
          sessionStage := if sess = 2 then 2 else if sess = 1 ∧ x.sessionStage = 0 then 1 else x.sessionStage })
      else none := by
  kander_step_simp [enc, hs, hss]
  split_fin hs <;> (try by_cases hs0 : x.sessionStage = 0) <;> simp [hs0, hss] <;> ite_close

theorem step_remove (pm : Params) (x : Cc) (idOk chkOk pr : Bool) :
    step M pm (enc x) ⟨"remove", [boolV idOk, boolV chkOk, boolV pr]⟩ =
      if (x.file ≠ 1 ∨ idOk = true) ∧ chkOk = true then
        some (enc { x with file := 2, retained := true, replaceRetained := !pr, latestPointsHere := false })
      else none := by
  kander_step_simp [enc]

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = saveNewEvent ∨ ev = saveSuccessorEvent ∨ ev = mergeWriteEvent ∨ ev = removeEvent := by
  simpa [clientCredentialMachine] using h

private theorem accepted_cases {pm : Params} {s s' : State} {e : Event} (h : step M pm s e = some s') :
    (∃ g same, e = ⟨"saveNew", [natV g, boolV same]⟩) ∨
    (∃ g, e = ⟨"saveSuccessor", [natV g]⟩) ∨
    (∃ idOk nl nd ns sess sComp, sess < 3 ∧
      e = ⟨"mergeWrite", [boolV idOk, boolV nl, boolV nd, boolV ns, enumV sess, boolV sComp]⟩) ∨
    (∃ idOk chkOk pr, e = ⟨"remove", [boolV idOk, boolV chkOk, boolV pr]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl <;> (unpack_bindArgs hb; close_accepted)

theorem accepted_result {pm : Params} {x : Cc} {e : Event} {s' : State}
    (hss : x.sessionStage < 3) (h : step M pm (enc x) e = some s') :
    (∃ g same, e = ⟨"saveNew", [natV g, boolV same]⟩ ∧ g ≤ pm "maxGen" ∧ g ≠ 0 ∧ x.file ≠ 2 ∧
      (x.file = 0 ∨ x.execGen = g) ∧ (x.headGen < g ∨ (x.headGen = g ∧ same = true)) ∧
      s' = enc { x with replaceRetained := false, file := 1, execGen := g, headGen := g, latestPointsHere := true }) ∨
    (∃ g, e = ⟨"saveSuccessor", [natV g]⟩ ∧ g ≤ pm "maxGen" ∧ g ≠ 0 ∧ x.headGen < g ∧
      s' = enc { x with replaceRetained := false, headGen := g, latestPointsHere := false }) ∨
    (∃ idOk nl nd ns sess sComp, sess < 3 ∧
      e = ⟨"mergeWrite", [boolV idOk, boolV nl, boolV nd, boolV ns, enumV sess, boolV sComp]⟩ ∧
      x.file = 1 ∧ idOk = true ∧ sComp = true ∧
      s' = enc { x with
        replaceRetained := false, lost := x.lost || nl, delivered := x.delivered || nd, stopAttempted := x.stopAttempted || ns,
        sessionStage := if sess = 2 then 2 else if sess = 1 ∧ x.sessionStage = 0 then 1 else x.sessionStage }) ∨
    (∃ idOk chkOk pr, e = ⟨"remove", [boolV idOk, boolV chkOk, boolV pr]⟩ ∧
      (x.file ≠ 1 ∨ idOk = true) ∧ chkOk = true ∧
      s' = enc { x with file := 2, retained := true, replaceRetained := !pr, latestPointsHere := false }) := by
  rcases accepted_cases h with ⟨g, same, rfl⟩ | ⟨g, rfl⟩ | ⟨idOk, nl, nd, ns, sess, sComp, hs, rfl⟩ | ⟨idOk, chkOk, pr, rfl⟩
  · rw [step_saveNew] at h; obtain ⟨⟨c1, c2, c3, c4, c5⟩, rfl⟩ := ite_some_enc h
    exact .inl ⟨g, same, rfl, c1, c2, c3, c4, c5, rfl⟩
  · rw [step_saveSuccessor] at h; obtain ⟨⟨c1, c2, c3⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inl ⟨g, rfl, c1, c2, c3, rfl⟩)
  · rw [step_mergeWrite pm x hss idOk nl nd ns sess hs sComp] at h
    obtain ⟨⟨c1, c2, c3⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inl ⟨idOk, nl, nd, ns, sess, sComp, hs, rfl, c1, c2, c3, rfl⟩))
  · rw [step_remove] at h; obtain ⟨⟨c1, c2⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inr ⟨idOk, chkOk, pr, rfl, c1, c2, rfl⟩))

structure Props (x : Cc) : Prop where
  absentGenZero : x.file = 0 → x.execGen = 0 ∧ x.latestPointsHere = false
  activeGenPos : x.file = 1 → x.execGen ≠ 0 ∧ x.execGen ≤ x.headGen
  releasedNotLatest : x.file = 2 → x.latestPointsHere = false ∧ x.retained = true
  latestMatchesHead : x.latestPointsHere = true → x.file = 1 ∧ x.execGen = x.headGen

def Inv (pm : Params) (s : State) : Prop :=
  M.StateConforms pm s ∧ ∀ x, s = enc x → Props x

theorem init (pm : Params) : Inv pm (initial M pm) := by
  refine ⟨initial_conforms wellTyped pm, fun x hx => ?_⟩
  have : x = ⟨0, 0, 0, false, false, false, false, 0, false, false⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  props_close

theorem step_inv (pm : Params) (s s' : State) (e : Event) (hi : Inv pm s)
    (h : KanderFormal.step M pm s e = some s') : Inv pm s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, -, -, -, hss⟩ := shape hc
  obtain ⟨hAb, hAc, hRl, hLt⟩ := hp x rfl
  intro y hy
  rcases accepted_result hss h with
      ⟨g, same, -, _, c2, _, _, _, rfl⟩ |
      ⟨g, -, _, _, c3, rfl⟩ |
      ⟨_, _, _, _, _, _, _, -, _, _, _, rfl⟩ |
      ⟨_, _, _, -, _, _, rfl⟩ <;>
    obtain rfl := enc_inj hy
  · props_close
  · exact ⟨fun hf => ⟨(hAb hf).1, rfl⟩,
      fun hf => ⟨(hAc hf).1, Nat.le_trans (hAc hf).2 (Nat.le_of_lt c3)⟩,
      fun hf => ⟨rfl, (hRl hf).2⟩, by simp⟩
  · exact ⟨hAb, hAc, hRl, hLt⟩
  · props_close

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {pm : Params} {s : State} (h : Reachable M pm s) : Inv pm s := cert.reachable h

theorem released_irreversible {pm : Params} {x y : Cc} {e : Event}
    (hss : x.sessionStage < 3) (hrl : x.file = 2)
    (h : step M pm (enc x) e = some (enc y)) :
    y.file = 2 ∧
    (∀ g same, step M pm (enc x) ⟨"saveNew", [natV g, boolV same]⟩ = none) ∧
    (∀ idOk nl nd ns sess sComp, sess < 3 →
      step M pm (enc x) ⟨"mergeWrite", [boolV idOk, boolV nl, boolV nd, boolV ns, enumV sess, boolV sComp]⟩ = none) := by
  refine ⟨?_, fun g same => by rw [step_saveNew]; simp [hrl],
    fun idOk nl nd ns sess sComp hs => by rw [step_mergeWrite pm x hss idOk nl nd ns sess hs sComp]; simp [hrl]⟩
  rcases accepted_result hss h with
      ⟨_, _, -, _, _, c3, _, _, _⟩ | ⟨_, -, _, _, _, hs⟩ | ⟨_, _, _, _, _, _, _, -, c1, _, _, _⟩ | ⟨_, _, _, -, _, _, hs⟩
  · exact absurd hrl c3
  · obtain rfl := enc_inj hs; exact hrl
  · omega
  · obtain rfl := enc_inj hs; rfl

theorem remove_from_absent_tombstones (pm : Params) (x : Cc) (hab : x.file = 0) (idOk pr : Bool) :
    step M pm (enc x) ⟨"remove", [boolV idOk, boolV true, boolV pr]⟩ =
      some (enc { x with file := 2, retained := true, replaceRetained := !pr, latestPointsHere := false }) := by
  rw [step_remove]; simp [hab]

theorem remove_preserveRetained_forbids_replace (pm : Params) (x y : Cc) (idOk chkOk : Bool)
    (h : step M pm (enc x) ⟨"remove", [boolV idOk, boolV chkOk, boolV true]⟩ = some (enc y)) :
    y.retained = true ∧ y.replaceRetained = false := by
  unpack_step step_remove at h; exact ⟨rfl, rfl⟩

theorem remove_default_allows_replace (pm : Params) (x y : Cc) (idOk chkOk : Bool)
    (h : step M pm (enc x) ⟨"remove", [boolV idOk, boolV chkOk, boolV false]⟩ = some (enc y)) :
    y.retained = true ∧ y.replaceRetained = true := by
  unpack_step step_remove at h; exact ⟨rfl, rfl⟩

theorem head_gen_monotone {pm : Params} {x y : Cc} {e : Event}
    (hss : x.sessionStage < 3) (h : step M pm (enc x) e = some (enc y)) :
    x.headGen ≤ y.headGen := by
  rcases accepted_result hss h with
      ⟨g, _, -, _, _, _, _, c5, hs⟩ | ⟨g, -, _, _, c3, hs⟩ | ⟨_, _, _, _, _, _, _, -, _, _, _, hs⟩ | ⟨_, _, _, -, _, _, hs⟩
  · obtain rfl := enc_inj hs; rcases c5 with hlt | ⟨heq, _⟩ <;> (simp only; omega)
  · obtain rfl := enc_inj hs; simp only; omega
  · obtain rfl := enc_inj hs; exact Nat.le_refl _
  · obtain rfl := enc_inj hs; exact Nat.le_refl _

theorem stale_save_refused (pm : Params) (x : Cc) (g : Nat) (same : Bool)
    (h : g = 0 ∨ g < x.headGen ∨ (g = x.headGen ∧ same = false)) :
    step M pm (enc x) ⟨"saveNew", [natV g, boolV same]⟩ = none := by
  rw [step_saveNew]
  exact ite_none fun hg => by rcases h with rfl | hlt | ⟨rfl, rfl⟩ <;> simp_all <;> omega

theorem facts_monotone {pm : Params} {x y : Cc} {e : Event}
    (hss : x.sessionStage < 3) (h : step M pm (enc x) e = some (enc y)) :
    (x.lost = true → y.lost = true) ∧
    (x.delivered = true → y.delivered = true) ∧
    (x.stopAttempted = true → y.stopAttempted = true) ∧
    x.sessionStage ≤ y.sessionStage := by
  rcases accepted_result hss h with
      ⟨_, _, -, _, _, _, _, _, hs⟩ | ⟨_, -, _, _, _, hs⟩ | ⟨_, nl, nd, ns, sess, _, _, -, _, _, _, hs⟩ | ⟨_, _, _, -, _, _, hs⟩
  · obtain rfl := enc_inj hs; exact ⟨id, id, id, Nat.le_refl _⟩
  · obtain rfl := enc_inj hs; exact ⟨id, id, id, Nat.le_refl _⟩
  · obtain rfl := enc_inj hs
    refine ⟨fun h => by simp [h], fun h => by simp [h], fun h => by simp [h], ?_⟩
    by_cases h2 : sess = 2
    · simp only [h2, ite_true]; omega
    · by_cases h1 : sess = 1 ∧ x.sessionStage = 0 <;> simp [h2, h1]
  · obtain rfl := enc_inj hs; exact ⟨id, id, id, Nat.le_refl _⟩

theorem remove_preserves_successor_latest (pm : Params) (x y : Cc) (idOk chkOk pr : Bool)
    (h : step M pm (enc x) ⟨"remove", [boolV idOk, boolV chkOk, boolV pr]⟩ = some (enc y)) :
    y.headGen = x.headGen ∧ y.latestPointsHere = false := by
  unpack_step step_remove at h; exact ⟨rfl, rfl⟩

theorem remove_check_refused_unchanged (pm : Params) (x : Cc) (idOk chkOk pr : Bool)
    (h : chkOk = false ∨ (x.file = 1 ∧ idOk = false)) :
    step M pm (enc x) ⟨"remove", [boolV idOk, boolV chkOk, boolV pr]⟩ = none := by
  rw [step_remove]
  rcases h with rfl | ⟨hf1, rfl⟩ <;> simp_all

private def p2 : Params := fun _ => 2

theorem witness_absent_remove_tombstone :
    Reachable M p2 (enc ⟨2, 0, 0, false, false, false, false, 0, true, true⟩) := by
  have h0 : Reachable M p2 (enc ⟨0, 0, 0, false, false, false, false, 0, false, false⟩) := .init
  exact .step _ h0 (remove_from_absent_tombstones p2 _ rfl true false)

theorem witness_save_merge_remove :
    Reachable M p2 (enc ⟨2, 1, 1, false, true, true, true, 2, true, true⟩) := by
  have h0 : Reachable M p2 (enc ⟨0, 0, 0, false, false, false, false, 0, false, false⟩) := .init
  have h1 : Reachable M p2 (enc ⟨1, 1, 1, true, false, false, false, 0, false, false⟩) :=
    .step _ h0 (by rw [step_saveNew p2 _ 1 true]; rfl)
  have h2 : Reachable M p2 (enc ⟨1, 1, 1, true, false, false, false, 1, false, false⟩) :=
    .step _ h1 (by rw [step_mergeWrite p2 _ (by decide) true false false false 1 (by decide) true]; rfl)
  have h3 : Reachable M p2 (enc ⟨1, 1, 1, true, true, true, true, 2, false, false⟩) :=
    .step _ h2 (by rw [step_mergeWrite p2 _ (by decide) true true true true 2 (by decide) true]; rfl)
  exact .step _ h3 (by rw [step_remove p2 _ true true false]; rfl)

theorem witness_successor_blocks_stale_save :
    ∃ x, Reachable M p2 (enc x) ∧ x.headGen = 2 ∧ x.latestPointsHere = false ∧
      step M p2 (enc x) ⟨"saveNew", [natV 1, boolV true]⟩ = none := by
  have h0 : Reachable M p2 (enc ⟨0, 0, 0, false, false, false, false, 0, false, false⟩) := .init
  have h1 : Reachable M p2 (enc ⟨0, 0, 2, false, false, false, false, 0, false, false⟩) :=
    .step _ h0 (by rw [step_saveSuccessor p2 _ 2]; rfl)
  exact ⟨_, h1, rfl, rfl, stale_save_refused p2 _ 1 true (.inr (.inl (by decide)))⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_inv,
  ``released_irreversible,
  ``remove_from_absent_tombstones,
  ``remove_preserveRetained_forbids_replace,
  ``remove_default_allows_replace,
  ``head_gen_monotone,
  ``stale_save_refused,
  ``facts_monotone,
  ``remove_preserves_successor_latest,
  ``remove_check_refused_unchanged,
  ``witness_absent_remove_tombstone,
  ``witness_save_merge_remove,
  ``witness_successor_blocks_stale_save
]

end KanderFormal.Proofs.ClientCredential
