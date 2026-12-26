import KanderFormal.Proofs.StartOrderSteps

namespace KanderFormal.Proofs.StartOrder

open KanderFormal KanderFormal.Machines.StartOrder KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = createEvent ∨ ev = acceptEvent ∨ ev = claimEvent ∨ ev = confirmEvent ∨ ev = rollbackEvent ∨
      ev = supersedeEvent ∨ ev = failEvent ∨ ev = cancelEvent ∨ ev = expireEvent ∨ ev = hostLostEvent ∨
      ev = preemptEvent := by
  simpa [startOrderMachine] using h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    e = ⟨"create", []⟩ ∨
    (∃ t, e = ⟨"accept", [boolV t]⟩) ∨
    (∃ t k g, e = ⟨"claim", [boolV t, boolV k, natV g]⟩) ∨
    (∃ g, e = ⟨"confirm", [natV g]⟩) ∨
    (∃ g, e = ⟨"rollback", [natV g]⟩) ∨
    (∃ g, e = ⟨"supersede", [natV g]⟩) ∨
    (∃ t, e = ⟨"fail", [boolV t]⟩) ∨
    e = ⟨"cancel", []⟩ ∨
    (∃ d, e = ⟨"expire", [boolV d]⟩) ∨
    (∃ l, e = ⟨"hostLost", [boolV l]⟩) ∨
    e = ⟨"preempt", []⟩ := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

theorem accepted_result {p : Params} {x : Ord} {e : Event} {s' : State} (h : step M p (enc x) e = some s') :
    (e = ⟨"create", []⟩ ∧ x.st = 0 ∧ s' = enc ⟨1, x.bgen⟩) ∨
    (∃ t, e = ⟨"accept", [boolV t]⟩ ∧ x.st = 1 ∧ t = true ∧ s' = enc ⟨2, x.bgen⟩) ∨
    (∃ t k g, e = ⟨"claim", [boolV t, boolV k, natV g]⟩ ∧ g ≤ p "maxGen" ∧ x.st = 2 ∧ x.bgen = 0 ∧
      t = true ∧ k = true ∧ g ≠ 0 ∧ s' = enc ⟨2, g⟩) ∨
    (∃ g, e = ⟨"confirm", [natV g]⟩ ∧ x.st = 2 ∧ x.bgen ≠ 0 ∧ x.bgen = g ∧ s' = enc ⟨3, x.bgen⟩) ∨
    (∃ g, e = ⟨"rollback", [natV g]⟩ ∧ x.st = 2 ∧ x.bgen ≠ 0 ∧ x.bgen = g ∧ s' = enc ⟨4, x.bgen⟩) ∨
    (∃ g, e = ⟨"supersede", [natV g]⟩ ∧ x.st = 2 ∧ x.bgen ≠ 0 ∧ x.bgen = g ∧ s' = enc ⟨4, x.bgen⟩) ∨
    (∃ t, e = ⟨"fail", [boolV t]⟩ ∧ x.st = 2 ∧ x.bgen = 0 ∧ t = true ∧ s' = enc ⟨4, x.bgen⟩) ∨
    (e = ⟨"cancel", []⟩ ∧ (x.st = 1 ∨ (x.st = 2 ∧ x.bgen = 0)) ∧ s' = enc ⟨5, x.bgen⟩) ∨
    (∃ d, e = ⟨"expire", [boolV d]⟩ ∧ x.st = 1 ∧ d = true ∧ s' = enc ⟨6, x.bgen⟩) ∨
    (∃ l, e = ⟨"hostLost", [boolV l]⟩ ∧ x.st = 2 ∧ x.bgen = 0 ∧ l = true ∧ s' = enc ⟨4, x.bgen⟩) ∨
    (e = ⟨"preempt", []⟩ ∧ (x.st = 1 ∨ x.st = 2) ∧ x.bgen = 0 ∧ s' = enc ⟨4, x.bgen⟩) := by
  rcases accepted_cases h with rfl | ⟨t, rfl⟩ | ⟨t, k, g, rfl⟩ | ⟨g, rfl⟩ | ⟨g, rfl⟩ | ⟨g, rfl⟩ | ⟨t, rfl⟩ |
      rfl | ⟨d, rfl⟩ | ⟨l, rfl⟩ | rfl
  · rw [step_create] at h; obtain ⟨c, rfl⟩ := ite_some_enc h; exact .inl ⟨rfl, c, rfl⟩
  · rw [step_accept] at h; obtain ⟨⟨c1, c2⟩, rfl⟩ := ite_some_enc h; exact .inr (.inl ⟨t, rfl, c1, c2, rfl⟩)
  · rw [step_claim] at h; obtain ⟨⟨c1, c2, c3, c4, c5, c6⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inl ⟨t, k, g, rfl, c1, c2, c3, c4, c5, c6, rfl⟩))
  · rw [step_confirm] at h; obtain ⟨⟨-, c2, c3, c4⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inr (.inl ⟨g, rfl, c2, c3, c4, rfl⟩)))
  · rw [step_rollback] at h; obtain ⟨⟨-, c2, c3, c4⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inr (.inr (.inl ⟨g, rfl, c2, c3, c4, rfl⟩))))
  · rw [step_supersede] at h; obtain ⟨⟨-, c2, c3, c4⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inr (.inr (.inr (.inl ⟨g, rfl, c2, c3, c4, rfl⟩)))))
  · rw [step_fail] at h; obtain ⟨⟨c1, c2, c3⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨t, rfl, c1, c2, c3, rfl⟩))))))
  · rw [step_cancel] at h; obtain ⟨c, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨rfl, c, rfl⟩)))))))
  · rw [step_expire] at h; obtain ⟨⟨c1, c2⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨d, rfl, c1, c2, rfl⟩))))))))
  · rw [step_hostLost] at h; obtain ⟨⟨c1, c2, c3⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨l, rfl, c1, c2, c3, rfl⟩)))))))))
  · rw [step_preempt] at h; obtain ⟨⟨c1, c2⟩, rfl⟩ := ite_some_enc h
    exact .inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr (.inr ⟨rfl, c1, c2, rfl⟩)))))))))

theorem terminal_stable (p : Params) (x : Ord) (hx : 3 ≤ x.st) (e : Event) : step M p (enc x) e = none := by
  cases h : step M p (enc x) e with
  | none => rfl
  | some s' =>
    exfalso
    rcases accepted_result h with ⟨-, c, -⟩ | ⟨-, -, c, -⟩ | ⟨-, -, -, -, -, c, -⟩ | ⟨-, -, c, -⟩ | ⟨-, -, c, -⟩ |
        ⟨-, -, c, -⟩ | ⟨-, -, c, -⟩ | ⟨-, c, -⟩ | ⟨-, -, c, -⟩ | ⟨-, -, c, -⟩ | ⟨-, c, -⟩ <;> omega

theorem claim_spec (p : Params) (x : Ord) (t k : Bool) (g : Nat) :
    step M p (enc x) ⟨"claim", [boolV t, boolV k, natV g]⟩ ≠ none ↔
      g ≤ p "maxGen" ∧ x.st = 2 ∧ x.bgen = 0 ∧ t = true ∧ k = true ∧ g ≠ 0 := by
  rw [step_claim]; exact ite_ne_none_iff

theorem claim_refused (p : Params) (x : Ord) (t k : Bool) (g : Nat) :
    (t = false → step M p (enc x) ⟨"claim", [boolV t, boolV k, natV g]⟩ = none) ∧
    (k = false → step M p (enc x) ⟨"claim", [boolV t, boolV k, natV g]⟩ = none) ∧
    (x.bgen ≠ 0 → step M p (enc x) ⟨"claim", [boolV t, boolV k, natV g]⟩ = none) := by
  refine ⟨fun hn => ?_, fun hn => ?_, fun hn => ?_⟩ <;> (rw [step_claim]; simp_all)

theorem bind_once {p : Params} {x : Ord} {e : Event} {s' : State} (hb : x.bgen ≠ 0)
    (h : step M p (enc x) e = some s') : ∃ y, s' = enc y ∧ y.bgen = x.bgen := by
  rcases accepted_result h with ⟨-, -, rfl⟩ | ⟨-, -, -, -, rfl⟩ | ⟨-, -, -, -, -, -, c, -⟩ |
      ⟨-, -, -, -, -, rfl⟩ | ⟨-, -, -, -, -, rfl⟩ | ⟨-, -, -, -, -, rfl⟩ | ⟨-, -, -, -, -, rfl⟩ | ⟨-, -, rfl⟩ |
      ⟨-, -, -, -, rfl⟩ | ⟨-, -, -, -, -, rfl⟩ | ⟨-, -, -, rfl⟩
  all_goals first | exact ⟨_, rfl, rfl⟩ | exact absurd c hb

theorem started_only_confirm {p : Params} {x y : Ord} {e : Event} (h : step M p (enc x) e = some (enc y))
    (hy : y.st = 3) : ∃ g, e = ⟨"confirm", [natV g]⟩ ∧ x.bgen = g ∧ g ≠ 0 := by
  rcases accepted_result h with ⟨-, -, hs⟩ | ⟨-, -, -, -, hs⟩ | ⟨_t, _k, _g, -, -, -, -, -, -, -, hs⟩ |
      ⟨g, rfl, -, hg, hgx, -⟩ | ⟨-, -, -, -, -, hs⟩ | ⟨-, -, -, -, -, hs⟩ | ⟨-, -, -, -, -, hs⟩ | ⟨-, -, hs⟩ |
      ⟨-, -, -, -, hs⟩ | ⟨-, -, -, -, -, hs⟩ | ⟨-, -, -, hs⟩
  all_goals first | exact ⟨g, rfl, hgx, by omega⟩ | (obtain rfl := enc_inj hs; simp at hy)

theorem pending_expires (p : Params) (x : Ord) (hx : x.st = 1) :
    step M p (enc x) ⟨"expire", [boolV true]⟩ = some (enc ⟨6, x.bgen⟩) := by
  rw [step_expire]; simp [hx]

theorem unbound_host_lost (p : Params) (x : Ord) (hx : x.st = 2) (hb : x.bgen = 0) :
    step M p (enc x) ⟨"hostLost", [boolV true]⟩ = some (enc ⟨4, x.bgen⟩) := by
  rw [step_hostLost]; simp [hx, hb]

theorem bound_ends (p : Params) (x : Ord) (hx : x.st = 2) (hb : x.bgen ≠ 0) (hg : x.bgen ≤ p "maxGen") :
    step M p (enc x) ⟨"confirm", [natV x.bgen]⟩ = some (enc ⟨3, x.bgen⟩) ∧
    step M p (enc x) ⟨"rollback", [natV x.bgen]⟩ = some (enc ⟨4, x.bgen⟩) ∧
    step M p (enc x) ⟨"supersede", [natV x.bgen]⟩ = some (enc ⟨4, x.bgen⟩) :=
  ⟨by rw [step_confirm]; simp [hx, hb, hg],
   by rw [step_rollback]; simp [hx, hb, hg],
   by rw [step_supersede]; simp [hx, hb, hg]⟩

theorem cancel_spec (p : Params) (x : Ord) :
    step M p (enc x) ⟨"cancel", []⟩ ≠ none ↔ x.st = 1 ∨ (x.st = 2 ∧ x.bgen = 0) := by
  rw [step_cancel]; exact ite_ne_none_iff

structure Props (x : Ord) : Prop where
  noneUnbound : x.st = 0 → x.bgen = 0
  pendingUnbound : x.st = 1 → x.bgen = 0
  startedBound : x.st = 3 → x.bgen ≠ 0
  cancelledUnbound : x.st = 5 → x.bgen = 0
  expiredUnbound : x.st = 6 → x.bgen = 0

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ x, s = enc x → Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun x hx => ?_⟩
  have : x = ⟨0, 0⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  props_close

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, -, -⟩ := shape hc
  obtain ⟨P0, P1, -, -, -⟩ := hp x rfl
  intro y hy
  rcases accepted_result h with ⟨-, c, rfl⟩ | ⟨-, -, -, -, rfl⟩ | ⟨_t, _k, _g, -, -, -, -, -, -, -, rfl⟩ |
      ⟨-, -, -, b0, -, rfl⟩ | ⟨-, -, -, -, -, rfl⟩ | ⟨-, -, -, -, -, rfl⟩ | ⟨-, -, -, -, -, rfl⟩ | ⟨-, c, rfl⟩ |
      ⟨-, -, c, -, rfl⟩ | ⟨-, -, -, -, -, rfl⟩ | ⟨-, -, -, rfl⟩ <;>
    obtain rfl := enc_inj hy
  all_goals props_close

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem reachable_started_bound {p : Params} {x : Ord} (hr : Reachable M p (enc x)) (hx : x.st = 3) :
    x.bgen ≠ 0 := ((reachable_inv hr).2 x rfl).startedBound hx

theorem reachable_open_exit {p : Params} {x : Ord} (hr : Reachable M p (enc x)) (ho : x.st = 1 ∨ x.st = 2) :
    ∃ e y, step M p (enc x) e = some (enc y) ∧ 3 ≤ y.st := by
  obtain ⟨hc, -⟩ := reachable_inv hr
  obtain ⟨z, hz, -, hg⟩ := shape hc
  obtain rfl := enc_inj hz
  rcases ho with h1 | h2
  · exact ⟨_, _, pending_expires p x h1, by simp⟩
  · by_cases hb : x.bgen = 0
    · exact ⟨_, _, unbound_host_lost p x h2 hb, by simp⟩
    · exact ⟨_, _, (bound_ends p x h2 hb hg).1, by simp⟩

end KanderFormal.Proofs.StartOrder
