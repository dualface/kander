import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.CardLifecycle

namespace KanderFormal.Proofs.CardLifecycle

open KanderFormal KanderFormal.Machines.CardLifecycle KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := cardLifecycleMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Card where
  col : Nat
  frozen : Bool
  dec : Nat
  exc : Bool

def enc (x : Card) : State :=
  [("column", enumV x.col), ("frozen", boolV x.frozen), ("decisions", natV x.dec), ("excluded", boolV x.exc)]

theorem enc_inj {x y : Card} (h : enc x = enc y) : x = y := by
  prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.col < 8 ∧ x.dec ≤ p "maxDecision" := by
  prove_shape

def Table (c t : Nat) : Prop :=
  c = 0 ∧ (t = 1 ∨ t = 5 ∨ t = 6) ∨ c = 1 ∧ (t = 0 ∨ t = 2 ∨ t = 5 ∨ t = 6) ∨
    c = 2 ∧ (t = 7 ∨ t = 3 ∨ t = 4 ∨ t = 5 ∨ t = 6) ∨ c = 3 ∧ (t = 2 ∨ t = 4 ∨ t = 5 ∨ t = 6) ∨
    c = 4 ∧ (t = 5 ∨ t = 6) ∨ c = 7 ∧ (t = 5 ∨ t = 6)

instance (c t : Nat) : Decidable (Table c t) := by unfold Table; infer_instance

theorem table_lt {c t : Nat} (h : Table c t) : t < 8 := by unfold Table at h; omega

def excludedAfter (x : Card) (to : Nat) (m : Bool) : Bool :=
  x.exc || (m && (decide (to = 5) || decide (to = 6)) && (!decide (to = 5) || !decide (x.col = 4)))

theorem step_move (p : Params) (x : Card) (to : Nat) (m : Bool) :
    step M p (enc x) ⟨"move", [enumV to, boolV m]⟩ =
      if Table x.col to then some (enc ⟨to, true, x.dec, excludedAfter x to m⟩) else none := by
  by_cases ht : to < 8
  · kander_step_simp [enc, ht, Table, excludedAfter]
  · have hnt : ¬Table x.col to := fun h => ht (table_lt h)
    kander_step_simp [enc, ht, hnt]

theorem lt3 {c : Nat} (h : c < 3) : c = 0 ∨ c = 1 ∨ c = 2 := by omega

theorem step_rollback (p : Params) (x : Card) (hc : x.col < 8) (toTodo owns : Bool) :
    step M p (enc x) ⟨"rollback", [boolV toTodo, boolV owns]⟩ =
      if owns = true ∧ (x.col = 2 ∨ x.col = 3) ∧ (toTodo = false ∨ x.col = 2) then
        some (enc { x with col := if toTodo then 1 else x.col }) else none := by
  kander_step_simp [enc, hc]
  cases toTodo <;> cases owns <;> ite_close

theorem step_dispatchMove (p : Params) (x : Card) (authorized : Bool) :
    step M p (enc x) ⟨"dispatchMove", [boolV authorized]⟩ =
      if authorized = true ∧ x.col = 2 then some (enc { x with col := 2 }) else none := by
  kander_step_simp [enc]

theorem step_recover (p : Params) (x : Card) (cas blocked unbound settled : Bool) :
    step M p (enc x) ⟨"recover", [boolV cas, boolV blocked, boolV unbound, boolV settled]⟩ =
      if cas = true ∧ blocked = true ∧ unbound = true ∧ settled = true ∧ (x.col = 2 ∨ x.col = 3) then
        some (enc { x with col := 2 }) else none := by
  kander_step_simp [enc]

def records (x : Card) (change : Nat) (decision : Bool) : Bool :=
  x.frozen && decision && !decide (change = 0)

def UpdateOk (x : Card) (change : Nat) (decision : Bool) : Prop :=
  x.col ≠ 5 ∧ (change = 0 ∨ x.frozen = false ∨ decision = true ∨ change = 1 ∧ (x.col = 2 ∨ x.col = 3))

instance (x : Card) (change : Nat) (decision : Bool) : Decidable (UpdateOk x change decision) := by
  unfold UpdateOk; infer_instance

theorem step_update (p : Params) (x : Card) (hd : x.dec ≤ p "maxDecision") (change : Nat) (decision : Bool) :
    step M p (enc x) ⟨"update", [enumV change, boolV decision]⟩ =
      if change < 3 ∧ UpdateOk x change decision ∧ (records x change decision = true → x.dec + 1 ≤ p "maxDecision") then
        some (enc { x with dec := if records x change decision then x.dec + 1 else x.dec }) else none := by
  by_cases hch : change < 3
  · kander_step_simp [enc, hch, hd, records, UpdateOk]
    by_cases h0 : change = 0 <;> cases x.frozen <;> cases decision <;> simp [h0] <;> ite_close
  · kander_step_simp [enc, hch]

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = moveEvent ∨ ev = rollbackEvent ∨ ev = dispatchMoveEvent ∨ ev = recoverEvent ∨ ev = updateEvent := by
  simpa [cardLifecycleMachine] using h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ to m, e = ⟨"move", [enumV to, boolV m]⟩) ∨ (∃ t o, e = ⟨"rollback", [boolV t, boolV o]⟩) ∨
      (∃ au, e = ⟨"dispatchMove", [boolV au]⟩) ∨
      (∃ b1 b2 b3 b4, e = ⟨"recover", [boolV b1, boolV b2, boolV b3, boolV b4]⟩) ∨
      (∃ ch d, e = ⟨"update", [enumV ch, boolV d]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl <;> (unpack_bindArgs hb; close_accepted)

theorem move_accepted_iff (p : Params) (x : Card) (to : Nat) (m : Bool) :
    (step M p (enc x) ⟨"move", [enumV to, boolV m]⟩).isSome ↔ Table x.col to := by
  rw [step_move]; by_cases h : Table x.col to <;> simp [h]

theorem pick_accepted_iff (p : Params) (x : Card) (m : Bool) :
    (step M p (enc x) ⟨"move", [enumV 1, boolV m]⟩).isSome ↔ x.col = 0 := by
  rw [move_accepted_iff]; simp [Table]

theorem handed_off_not_done_or_working (p : Params) (x : Card) (h : x.col = 7) (m : Bool) :
    step M p (enc x) ⟨"move", [enumV 2, boolV m]⟩ = none ∧
    step M p (enc x) ⟨"move", [enumV 3, boolV m]⟩ = none ∧
    step M p (enc x) ⟨"move", [enumV 4, boolV m]⟩ = none := by
  refine ⟨?_, ?_, ?_⟩ <;> (rw [step_move]; simp [Table, h])

theorem rollback_spec {p : Params} {x : Card} {s' : State} {toTodo owns : Bool} (hc : x.col < 8)
    (h : step M p (enc x) ⟨"rollback", [boolV toTodo, boolV owns]⟩ = some s') :
    owns = true ∧ (x.col = 2 ∨ x.col = 3) ∧ (toTodo = true → x.col = 2) ∧
      s' = enc { x with col := if toTodo then 1 else x.col } := by
  rw [step_rollback p x hc] at h
  obtain ⟨hg, rfl⟩ := ite_some h
  exact ⟨hg.1, hg.2.1, fun ht => by cases toTodo <;> simp_all, rfl⟩

theorem dispatchMove_spec {p : Params} {x : Card} {s' : State} {au : Bool}
    (h : step M p (enc x) ⟨"dispatchMove", [boolV au]⟩ = some s') :
    au = true ∧ x.col = 2 ∧ s' = enc x := by
  rw [step_dispatchMove] at h
  obtain ⟨⟨h1, h2⟩, rfl⟩ := ite_some h
  obtain ⟨c, fr, d, ex⟩ := x
  simp only at h2; subst h2
  exact ⟨h1, rfl, rfl⟩

theorem recover_spec {p : Params} {x : Card} {s' : State} {cas blocked unbound settled : Bool}
    (h : step M p (enc x) ⟨"recover", [boolV cas, boolV blocked, boolV unbound, boolV settled]⟩ = some s') :
    cas = true ∧ blocked = true ∧ unbound = true ∧ settled = true ∧ (x.col = 2 ∨ x.col = 3) ∧
      s' = enc { x with col := 2 } := by
  rw [step_recover] at h
  obtain ⟨hg, rfl⟩ := ite_some h
  exact ⟨hg.1, hg.2.1, hg.2.2.1, hg.2.2.2.1, hg.2.2.2.2, rfl⟩

theorem frozen_change {p : Params} {x : Card} {s' : State} {change : Nat} {decision : Bool}
    (hd : x.dec ≤ p "maxDecision") (hf : x.frozen = true) (hch : change ≠ 0)
    (h : step M p (enc x) ⟨"update", [enumV change, boolV decision]⟩ = some s') :
    (change = 1 ∧ (x.col = 2 ∨ x.col = 3) ∧ decision = false ∧ s' = enc x) ∨
      (decision = true ∧ s' = enc { x with dec := x.dec + 1 }) := by
  rw [step_update p x hd] at h
  obtain ⟨⟨-, ⟨-, hok⟩, -⟩, rfl⟩ := ite_some h
  cases decision
  · rcases hok with h0 | h0 | h0 | ⟨h1, hcol⟩
    · exact absurd h0 hch
    · simp [hf] at h0
    · cases h0
    · left
      obtain ⟨c, fr, d, ex⟩ := x
      simp only at hf hcol; subst hf
      exact ⟨h1, hcol, rfl, by simp [records]⟩
  · right; exact ⟨rfl, by simp [records, hf, hch]⟩

theorem decisions_only_update {p : Params} {x : Card} {s' : State} {e : Event} (hc : x.col < 8)
    (h : step M p (enc x) e = some s') (hu : e.name ≠ "update") : ∃ y : Card, s' = enc y ∧ y.dec = x.dec := by
  rcases accepted_cases h with ⟨to, m, rfl⟩ | ⟨t, o, rfl⟩ | ⟨au, rfl⟩ | ⟨b1, b2, b3, b4, rfl⟩ | ⟨ch, d, rfl⟩
  · rw [step_move] at h; obtain ⟨-, rfl⟩ := ite_some h; exact ⟨_, rfl, rfl⟩
  · rw [step_rollback p x hc] at h; obtain ⟨-, rfl⟩ := ite_some h; exact ⟨_, rfl, rfl⟩
  · rw [step_dispatchMove] at h; obtain ⟨-, rfl⟩ := ite_some h; exact ⟨_, rfl, rfl⟩
  · rw [step_recover] at h; obtain ⟨-, rfl⟩ := ite_some h; exact ⟨_, rfl, rfl⟩
  · exact absurd rfl hu

structure Props (x : Card) : Prop where
  frozenOut : x.col ≠ 0 → x.frozen = true
  decisionsFrozen : x.frozen = false → x.dec = 0
  excludedFinal : x.exc = true → x.col = 5 ∨ x.col = 6

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ x, s = enc x → Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun x hx => ?_⟩
  have : x = ⟨0, false, 0, false⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  props_close

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hcol, hd⟩ := shape hc
  obtain ⟨P1, P2, P3⟩ := hp x rfl
  intro y hy; subst hy
  rcases accepted_cases h with ⟨to, m, rfl⟩ | ⟨t, o, rfl⟩ | ⟨au, rfl⟩ | ⟨b1, b2, b3, b4, rfl⟩ | ⟨ch, d, rfl⟩
  · unpack_step step_move at h with htab
    cases hx : x.exc
    · refine ⟨fun _ => rfl, by simp, fun he => ?_⟩
      simp [excludedAfter, hx] at he; simp; omega
    · rcases P3 hx with h5 | h5 <;> simp [Table, h5] at htab
  · obtain ⟨-, h23, -, hEq⟩ := rollback_spec hcol h
    cases enc_inj hEq
    have hfr := P1 (by omega)
    have hex : x.exc = false := by
      cases hx : x.exc
      · rfl
      · have := P3 hx; omega
    props_close
  · obtain ⟨-, h2, hEq⟩ := dispatchMove_spec h
    cases enc_inj hEq; exact ⟨P1, P2, P3⟩
  · obtain ⟨-, -, -, -, h23, hEq⟩ := recover_spec h
    cases enc_inj hEq
    have hfr := P1 (by omega)
    props_close
  · unpack_step step_update p x hd at h with hg
    refine ⟨P1, fun hf => ?_, P3⟩
    simp only at hf
    simp [records, hf, P2 hf]

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem reachable_frozen_change {p : Params} {x : Card} {s' : State} {change : Nat} {decision : Bool}
    (hr : Reachable M p (enc x)) (hout : x.col ≠ 0) (hch : change ≠ 0)
    (h : step M p (enc x) ⟨"update", [enumV change, boolV decision]⟩ = some s') :
    (change = 1 ∧ (x.col = 2 ∨ x.col = 3) ∧ decision = false ∧ s' = enc x) ∨
      (decision = true ∧ s' = enc { x with dec := x.dec + 1 }) := by
  obtain ⟨hc, hp⟩ := reachable_inv hr
  obtain ⟨y, hy, -, hd⟩ := shape hc
  cases enc_inj hy
  exact frozen_change hd ((hp _ rfl).frozenOut hout) hch h

end KanderFormal.Proofs.CardLifecycle
