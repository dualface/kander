import KanderFormal.Proofs.ServerDeliverySteps

namespace KanderFormal.Proofs.ServerDelivery

open KanderFormal KanderFormal.Machines.ServerDelivery KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = publishEvent ∨ ev = otherEvent ∨ ev = guardEvent := by
  simpa [serverDeliveryMachine] using h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ ho ex ba g cg r ca,
      e = ⟨"publish", [boolV ho, boolV ex, boolV ba, natV g, natV cg, natV r, natV ca]⟩) ∨
    (∃ ba, e = ⟨"other", [boolV ba]⟩) ∨
    (∃ ho ex cg ca, e = ⟨"guard", [boolV ho, boolV ex, natV cg, natV ca]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl <;> (unpack_bindArgs hb; close_accepted)

theorem ite_ne_none {c : Prop} [Decidable c] {α : Type} {v : α} (h : (if c then some v else none) ≠ none) : c :=
  ite_ne_none_iff.mp h

theorem publish_spec (p : Params) (x : Dl) (ho ex ba : Bool) (g cg r ca : Nat) :
    step M p (enc x) ⟨"publish", [boolV ho, boolV ex, boolV ba, natV g, natV cg, natV r, natV ca]⟩ ≠ none ↔
      g ≤ p "maxGen" ∧ cg ≤ p "maxGen" ∧ r ≤ p "maxRev" ∧ ca ≤ p "maxRev" ∧
        ho = true ∧ ex = true ∧ g ≠ 0 ∧ g = cg ∧ r ≠ 0 ∧ r = ca := by
  rw [step_publish, ite_ne_none_iff]

theorem publish_result (p : Params) (x : Dl) (ho ex ba : Bool) (g cg r ca : Nat) {s' : State}
    (h : step M p (enc x) ⟨"publish", [boolV ho, boolV ex, boolV ba, natV g, natV cg, natV r, natV ca]⟩ =
      some s') : s' = enc ⟨if ba = true then 2 else 1, g, r, 1, x.everDelivered || !ba⟩ := by
  rw [step_publish] at h
  exact (ite_some_enc h).2

theorem publish_refused (p : Params) (x : Dl) (ho ex ba : Bool) (g cg r ca : Nat) :
    (ho = false → step M p (enc x) ⟨"publish", [boolV ho, boolV ex, boolV ba, natV g, natV cg, natV r,
      natV ca]⟩ = none) ∧
    (ex = false → step M p (enc x) ⟨"publish", [boolV ho, boolV ex, boolV ba, natV g, natV cg, natV r,
      natV ca]⟩ = none) ∧
    (g ≠ cg → step M p (enc x) ⟨"publish", [boolV ho, boolV ex, boolV ba, natV g, natV cg, natV r,
      natV ca]⟩ = none) ∧
    (r ≠ ca → step M p (enc x) ⟨"publish", [boolV ho, boolV ex, boolV ba, natV g, natV cg, natV r,
      natV ca]⟩ = none) := by
  refine ⟨fun hn => ?_, fun hn => ?_, fun hn => ?_, fun hn => ?_⟩ <;>
    (rw [step_publish]; apply ite_none; intro ⟨_, _, _, _, c5, c6, c7, c8, c9, c10⟩; simp_all)

theorem publish_purpose (p : Params) (x : Dl) (ho ex ba : Bool) (g cg r ca : Nat) {s' : State}
    (h : step M p (enc x) ⟨"publish", [boolV ho, boolV ex, boolV ba, natV g, natV cg, natV r, natV ca]⟩ =
      some s') : ∃ y, s' = enc y ∧ (y.pur = 2 ↔ ba = true) :=
  ⟨_, publish_result p x ho ex ba g cg r ca h, by cases ba <;> simp⟩

theorem keeps_query (p : Params) (x : Dl) :
    evalQuery M p (enc x) keepsQuery = some (boolV (decide (x.pur ≠ 0))) := by
  kander_step_simp [enc, keepsQuery, ne_eq]

theorem publish_replaces_keeps (p : Params) (x : Dl) (ho ex ba : Bool) (g cg r ca : Nat)
    (_ : step M p (enc x) ⟨"publish", [boolV ho, boolV ex, boolV ba, natV g, natV cg, natV r, natV ca]⟩ ≠ none)
    (hx : x.pur ≠ 0) : evalQuery M p (enc x) keepsQuery = some (boolV true) := by
  rw [keeps_query]; simp [hx]

theorem publish_first_keeps_nothing (p : Params) (x : Dl) (hx : x.pur = 0) :
    evalQuery M p (enc x) keepsQuery = some (boolV false) := by
  rw [keeps_query]; simp [hx]

theorem publish_latest (p : Params) (x : Dl) (ho ex ba : Bool) (g cg r ca : Nat) {s' : State}
    (h : step M p (enc x) ⟨"publish", [boolV ho, boolV ex, boolV ba, natV g, natV cg, natV r, natV ca]⟩ =
      some s') : evalQuery M p s' latestHereQuery = some (boolV true) := by
  rw [publish_result p x ho ex ba g cg r ca h]
  kander_step_simp [enc, latestHereQuery]

theorem other_spec (p : Params) (x : Dl) (ba : Bool) :
    step M p (enc x) ⟨"other", [boolV ba]⟩ =
      some (enc { x with latest := 2, everDelivered := x.everDelivered || !ba }) := step_other p x ba

theorem hasDelivery_query (p : Params) (x : Dl) :
    evalQuery M p (enc x) hasDeliveryQuery = some (boolV x.everDelivered) := by
  kander_step_simp [enc, hasDeliveryQuery]

theorem publish_delivery_sets_everDelivered (p : Params) (x : Dl) (ho ex : Bool) (g cg r ca : Nat) {s' : State}
    (h : step M p (enc x) ⟨"publish", [boolV ho, boolV ex, boolV false, natV g, natV cg, natV r, natV ca]⟩ =
      some s') : ∃ y, s' = enc y ∧ y.everDelivered = true ∧ evalQuery M p s' hasDeliveryQuery = some (boolV true) := by
  refine ⟨_, publish_result p x ho ex false g cg r ca h, by simp, ?_⟩
  rw [publish_result p x ho ex false g cg r ca h, hasDelivery_query]
  simp

theorem baseline_never_clears_delivery {p : Params} {x y : Dl} {e : Event}
    (hx : x.everDelivered = true) (h : step M p (enc x) e = some (enc y)) :
    y.everDelivered = true := by
  rcases accepted_cases h with ⟨ho, ex, ba, g, cg, r, ca, rfl⟩ | ⟨ba, rfl⟩ | ⟨ho, ex, cg, ca, rfl⟩
  · unpack_step step_publish at h; simp [hx]
  · rw [step_other] at h; obtain rfl := enc_inj (Option.some.inj h).symm; simp [hx]
  · unpack_step step_guard at h; exact hx

theorem guard_spec (p : Params) (x : Dl) (ho ex : Bool) (cg ca : Nat) :
    step M p (enc x) ⟨"guard", [boolV ho, boolV ex, natV cg, natV ca]⟩ ≠ none ↔
      cg ≤ p "maxGen" ∧ ca ≤ p "maxRev" ∧ ho = true ∧ x.pur = 1 ∧ x.rgen = cg ∧ ex = true ∧ x.rrev = ca := by
  rw [step_guard, ite_ne_none_iff]

theorem guard_keeps (p : Params) (x : Dl) (ho ex : Bool) (cg ca : Nat) {s' : State}
    (h : step M p (enc x) ⟨"guard", [boolV ho, boolV ex, natV cg, natV ca]⟩ = some s') : s' = enc x := by
  rw [step_guard] at h
  exact (ite_some_enc h).2

theorem guard_refused (p : Params) (x : Dl) (ho ex : Bool) (cg ca : Nat) :
    (x.pur = 2 → step M p (enc x) ⟨"guard", [boolV ho, boolV ex, natV cg, natV ca]⟩ = none) ∧
    (x.pur = 0 → step M p (enc x) ⟨"guard", [boolV ho, boolV ex, natV cg, natV ca]⟩ = none) ∧
    (x.rgen ≠ cg → step M p (enc x) ⟨"guard", [boolV ho, boolV ex, natV cg, natV ca]⟩ = none) ∧
    (x.rrev ≠ ca → step M p (enc x) ⟨"guard", [boolV ho, boolV ex, natV cg, natV ca]⟩ = none) ∧
    (ho = false → step M p (enc x) ⟨"guard", [boolV ho, boolV ex, natV cg, natV ca]⟩ = none) ∧
    (ex = false → step M p (enc x) ⟨"guard", [boolV ho, boolV ex, natV cg, natV ca]⟩ = none) := by
  refine ⟨fun hn => ?_, fun hn => ?_, fun hn => ?_, fun hn => ?_, fun hn => ?_, fun hn => ?_⟩ <;>
    (rw [step_guard]; apply ite_none; intro ⟨_, _, c3, c4, c5, c6, c7⟩; simp_all)

theorem guard_after_publish (p : Params) (x : Dl) (ho ex : Bool) (g cg r ca : Nat) {s' : State}
    (h : step M p (enc x) ⟨"publish", [boolV ho, boolV ex, boolV false, natV g, natV cg, natV r, natV ca]⟩ =
      some s') (ho' ex' : Bool) (cg' ca' : Nat) :
    step M p s' ⟨"guard", [boolV ho', boolV ex', natV cg', natV ca']⟩ ≠ none ↔
      cg' ≤ p "maxGen" ∧ ca' ≤ p "maxRev" ∧ ho' = true ∧ ex' = true ∧ g = cg' ∧ r = ca' := by
  rw [publish_result p x ho ex false g cg r ca h, guard_spec]
  simp only [Bool.false_eq_true, ite_false]
  constructor
  · rintro ⟨h1, h2, h3, -, h5, h6, h7⟩; exact ⟨h1, h2, h3, h6, h5, h7⟩
  · rintro ⟨h1, h2, h3, h4, h5, h6⟩; exact ⟨h1, h2, h3, trivial, h5, h4, h6⟩

theorem baseline_never_guards (p : Params) (x : Dl) (ho ex : Bool) (g cg r ca : Nat) {s' : State}
    (h : step M p (enc x) ⟨"publish", [boolV ho, boolV ex, boolV true, natV g, natV cg, natV r, natV ca]⟩ =
      some s') (ho' ex' : Bool) (cg' ca' : Nat) :
    step M p s' ⟨"guard", [boolV ho', boolV ex', natV cg', natV ca']⟩ = none := by
  rw [publish_result p x ho ex true g cg r ca h]
  exact (guard_refused p ⟨2, g, r, 1, x.everDelivered || !true⟩ ho' ex' cg' ca').1 rfl

structure Props (x : Dl) : Prop where
  noneEmpty : x.pur = 0 → x.rgen = 0 ∧ x.rrev = 0 ∧ x.latest ≠ 1
  bound : x.pur ≠ 0 → x.rgen ≠ 0 ∧ x.rrev ≠ 0
  deliveredRecorded : x.pur = 1 → x.everDelivered = true

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ x, s = enc x → Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun x hx => ?_⟩
  have : x = ⟨0, 0, 0, 0, false⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  props_close

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hs, hg⟩ := shape hc
  have P := hp x rfl
  intro y hy; subst hy
  rcases accepted_cases h with ⟨ho, ex, ba, g, cg, r, ca, rfl⟩ | ⟨ba, rfl⟩ | ⟨ho, ex, cg, ca, rfl⟩
  · unpack_step step_publish at h with hc
    obtain ⟨-, -, -, -, -, -, hg0, -, hr0, -⟩ := hc
    cases ba <;> exact ⟨by simp, fun _ => ⟨hg0, hr0⟩, by simp⟩
  · rw [step_other] at h; obtain rfl := enc_inj (Option.some.inj h).symm
    exact ⟨fun h0 => ⟨(P.noneEmpty h0).1, (P.noneEmpty h0).2.1, by simp⟩, P.bound, fun h1 => by simp [P.deliveredRecorded h1]⟩
  · unpack_step step_guard at h; exact P

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem reachable_bound {p : Params} {x : Dl} (hr : Reachable M p (enc x)) (hx : x.pur ≠ 0) :
    x.rgen ≠ 0 ∧ x.rrev ≠ 0 := ((reachable_inv hr).2 x rfl).bound hx

theorem reachable_latest_record {p : Params} {x : Dl} (hr : Reachable M p (enc x)) (hl : x.latest = 1) :
    x.pur ≠ 0 := fun h0 => ((reachable_inv hr).2 x rfl).noneEmpty h0 |>.2.2 hl

theorem reachable_delivery_has_everDelivered {p : Params} {x : Dl} (hr : Reachable M p (enc x)) (hd : x.pur = 1) :
    x.everDelivered = true := ((reachable_inv hr).2 x rfl).deliveredRecorded hd

end KanderFormal.Proofs.ServerDelivery
