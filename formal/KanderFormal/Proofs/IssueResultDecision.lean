import KanderFormal.Proofs.IssueResultDecisionSteps

namespace KanderFormal.Proofs.IssueResultDecision

open KanderFormal KanderFormal.Machines.IssueResultDecision KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = appendNoEvent ∨ ev = appendYesEvent ∨ ev = closeDoneEvent ∨ ev = closeRejectedEvent ∨
      ev = reconcileEvent ∨ ev = visitEvent ∨ ev = settleEvent ∨ ev = validEvent := by
  simpa [issueResultDecisionMachine] using h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ nd, e = ⟨"appendNo", [natV nd]⟩) ∨ (∃ nd, e = ⟨"appendYes", [natV nd]⟩) ∨ e = ⟨"closeDone", []⟩ ∨
    e = ⟨"closeRejected", []⟩ ∨
    (∃ c sm, e = ⟨"reconcile", [boolV c, boolV sm]⟩) ∨
    (∃ d rc nn, e = ⟨"visit", [enumV d, boolV rc, boolV nn]⟩) ∨
    (∃ nd id, e = ⟨"settle", [enumV nd, boolV id]⟩) ∨ (∃ y v, e = ⟨"valid", [boolV y, enumV v]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

theorem flow {p : Params} {x y : Rq} {e : Event} (hx : x.acc < 5) (h : step M p (enc x) e = some (enc y)) :
    y.ds = x.ds ∨ (x.ds = 0 ∧ (y.ds = 1 ∨ y.ds = 2)) ∨ (x.ds = 2 ∧ 3 ≤ y.ds ∧ y.ds ≤ 6) := by
  rcases accepted_cases h with ⟨ndn, rfl⟩ | ⟨ndn, rfl⟩ | rfl | rfl | ⟨c, sm, rfl⟩ | ⟨d, rc, nn, rfl⟩ | ⟨nd, id, rfl⟩ | ⟨v, w, rfl⟩
  · unpack_step step_appendNo at h with hc; exact .inr (.inl ⟨hc.2.1, .inl rfl⟩)
  · unpack_step step_appendYes at h with hc; exact .inr (.inl ⟨hc.2.1, .inr rfl⟩)
  · unpack_step step_closeDone at h with hc; exact .inr (.inr ⟨hc, by simp, by simp⟩)
  · unpack_step step_closeRejected at h with hc; exact .inr (.inr ⟨hc, by simp, by simp⟩)
  · unpack_step step_reconcile at h with hc; refine .inr (.inr ⟨hc.1, ?_, ?_⟩) <;> dsimp <;> split <;> omega
  · unpack_step (step_visit p x hx) at h; exact .inl rfl
  · unpack_step step_settle at h; exact .inl rfl
  · unpack_step step_valid at h; exact .inl rfl

theorem settled_frozen {p : Params} {x y : Rq} {e : Event} (hx : x.acc < 5) (hs : x.ds ≠ 0 ∧ x.ds ≠ 2)
    (h : step M p (enc x) e = some (enc y)) : y.ds = x.ds := by
  rcases flow hx h with h1 | ⟨h1, -⟩ | ⟨h1, -⟩ <;> omega

theorem declined_only_new {p : Params} {x y : Rq} {e : Event} (hx : x.acc < 5)
    (h : step M p (enc x) e = some (enc y)) (hy : y.ds = 1) : x.ds = 1 ∨ x.ds = 0 := by
  rcases flow hx h with h1 | ⟨h1, -⟩ | ⟨h1, h2, h3⟩ <;> omega

theorem append_spec (p : Params) (x : Rq) (nd : Nat) :
    (step M p (enc x) ⟨"appendNo", [natV nd]⟩ ≠ none ↔ nd ≤ p "maxId" ∧ x.ds = 0 ∧ nd ≠ 0) ∧
    (step M p (enc x) ⟨"appendYes", [natV nd]⟩ ≠ none ↔ nd ≤ p "maxId" ∧ x.ds = 0 ∧ nd ≠ 0) ∧
    (∀ s', step M p (enc x) ⟨"appendNo", [natV nd]⟩ = some s' → s' = enc { x with ds := 1, did := nd }) ∧
    (∀ s', step M p (enc x) ⟨"appendYes", [natV nd]⟩ = some s' → s' = enc { x with ds := 2, did := nd }) :=
  ⟨by rw [step_appendNo, ite_ne_none_iff],
   by rw [step_appendYes, ite_ne_none_iff],
   fun _ h => by rw [step_appendNo] at h; exact (ite_some_enc h).2,
   fun _ h => by rw [step_appendYes] at h; exact (ite_some_enc h).2⟩

theorem close_spec (p : Params) (x : Rq) :
    (step M p (enc x) ⟨"closeDone", []⟩ ≠ none ↔ x.ds = 2) ∧
    (step M p (enc x) ⟨"closeRejected", []⟩ ≠ none ↔ x.ds = 2) ∧
    (∀ s', step M p (enc x) ⟨"closeDone", []⟩ = some s' → s' = enc { x with ds := 3 }) ∧
    (∀ s', step M p (enc x) ⟨"closeRejected", []⟩ = some s' → s' = enc { x with ds := 6 }) :=
  ⟨by rw [step_closeDone, ite_ne_none_iff],
   by rw [step_closeRejected, ite_ne_none_iff],
   fun _ h => by rw [step_closeDone] at h; exact (ite_some_enc h).2,
   fun _ h => by rw [step_closeRejected] at h; exact (ite_some_enc h).2⟩

theorem reconcile_spec (p : Params) (x : Rq) (c sm : Bool) :
    step M p (enc x) ⟨"reconcile", [boolV c, boolV sm]⟩ ≠ none ↔ x.ds = 2 ∧ (c = true ∨ sm = false) := by
  rw [step_reconcile, ite_ne_none_iff]

theorem reconcile_result (p : Params) (x : Rq) (c sm : Bool) {s' : State}
    (h : step M p (enc x) ⟨"reconcile", [boolV c, boolV sm]⟩ = some s') :
    s' = enc { x with ds := if c = true then 4 else 5 } := by
  rw [step_reconcile] at h; exact (ite_some_enc h).2

theorem reconcile_refused_settled (p : Params) (x : Rq) (c sm : Bool) (h : x.ds ≠ 2) :
    step M p (enc x) ⟨"reconcile", [boolV c, boolV sm]⟩ = none := by
  rw [step_reconcile]; apply ite_none; intro hc; exact h hc.1

theorem settle_spec (p : Params) (x : Rq) (nd : Nat) (id : Bool) :
    step M p (enc x) ⟨"settle", [enumV nd, boolV id]⟩ ≠ none ↔
      nd < 8 ∧ id = true ∧ x.ds ≠ 0 ∧ (x.ds = 2 ∨ nd = x.ds) := by
  rw [step_settle, ite_ne_none_iff]

theorem settle_keeps (p : Params) (x : Rq) (nd : Nat) (id : Bool) {s' : State}
    (h : step M p (enc x) ⟨"settle", [enumV nd, boolV id]⟩ = some s') : s' = enc x := by
  rw [step_settle] at h; exact (ite_some_enc h).2

theorem settle_identity_refused (p : Params) (x : Rq) (nd : Nat) :
    step M p (enc x) ⟨"settle", [enumV nd, boolV false]⟩ = none := by
  rw [step_settle]; simp

theorem settle_settled_refused (p : Params) (x : Rq) (nd : Nat) (id : Bool) (hx : x.ds ≠ 2) (hn : nd ≠ x.ds) :
    step M p (enc x) ⟨"settle", [enumV nd, boolV id]⟩ = none := by
  rw [step_settle]; apply ite_none; intro c; have := c.2.2.2; omega

theorem settle_absent_refused (p : Params) (nd : Nat) (id : Bool) :
    step M p (enc ⟨0, 0, 0⟩) ⟨"settle", [enumV nd, boolV id]⟩ = none := by
  rw [step_settle]; simp

theorem valid_spec (p : Params) (x : Rq) (y : Bool) (v : Nat) :
    step M p (enc x) ⟨"valid", [boolV y, enumV v]⟩ ≠ none ↔
      v < 8 ∧ ((y = true ∧ 2 ≤ v ∧ v ≤ 6) ∨ (y = false ∧ v = 1)) := by
  rw [step_valid, ite_ne_none_iff]

theorem valid_refused (p : Params) (x : Rq) :
    step M p (enc x) ⟨"valid", [boolV true, enumV 1]⟩ = none ∧
    (∀ v, 2 ≤ v → step M p (enc x) ⟨"valid", [boolV false, enumV v]⟩ = none) ∧
    step M p (enc x) ⟨"valid", [boolV true, enumV 0]⟩ = none ∧
    step M p (enc x) ⟨"valid", [boolV true, enumV 7]⟩ = none ∧
    step M p (enc x) ⟨"valid", [boolV false, enumV 7]⟩ = none :=
  ⟨by rw [step_valid]; simp,
   fun _ hv => by rw [step_valid]; apply ite_none; intro c; simp at c; omega,
   by rw [step_valid]; simp,
   by rw [step_valid]; simp,
   by rw [step_valid]; simp⟩

def stepAcc (rc nn : Bool) (acc d : Nat) : Nat := if acc = 0 then cls d rc nn else acc

def scanAcc (rc nn : Bool) : Nat → List Nat → Nat
  | acc, [] => acc
  | acc, d :: ds => scanAcc rc nn (stepAcc rc nn acc d) ds

theorem cls_lt (d : Nat) (rc nn : Bool) : cls d rc nn < 5 := by
  unfold cls; split <;> (try split) <;> (try split) <;> omega

theorem stepAcc_lt {rc nn : Bool} {acc : Nat} (d : Nat) (h : acc < 5) : stepAcc rc nn acc d < 5 := by
  unfold stepAcc; split; exact cls_lt d rc nn; exact h

theorem visit_enc (p : Params) (x : Rq) (hx : x.acc < 5) (d : Nat) (rc nn : Bool) (hd : d < 8) :
    step M p (enc x) ⟨"visit", [enumV d, boolV rc, boolV nn]⟩ = some (enc { x with acc := stepAcc rc nn x.acc d }) := by
  rw [step_visit p x hx]; simp [hd, stepAcc]

def visitAll (p : Params) (rc nn : Bool) : State → List Nat → Option State
  | s, [] => some s
  | s, d :: ds => (step M p s ⟨"visit", [enumV d, boolV rc, boolV nn]⟩).bind fun s' => visitAll p rc nn s' ds

theorem visitAll_enc (p : Params) (rc nn : Bool) :
    ∀ (l : List Nat) (x : Rq), x.acc < 5 → (∀ d ∈ l, d < 8) →
      visitAll p rc nn (enc x) l = some (enc { x with acc := scanAcc rc nn x.acc l })
  | [], x, _, _ => by simp [visitAll, scanAcc]
  | d :: ds, x, hx, hl => by
    have hd : d < 8 := hl d List.mem_cons_self
    simp only [visitAll, scanAcc]
    rw [visit_enc p x hx d rc nn hd, Option.bind_some]
    exact visitAll_enc p rc nn ds { x with acc := stepAcc rc nn x.acc d } (stepAcc_lt d hx)
      (fun e he => hl e (List.mem_cons_of_mem _ he))

theorem scanAcc_first (rc nn : Bool) :
    ∀ (l : List Nat) (acc : Nat), scanAcc rc nn acc l =
      if acc ≠ 0 then acc else
        match l.find? (fun d => decide (cls d rc nn ≠ 0)) with
        | none => 0
        | some d => cls d rc nn
  | [], acc => by by_cases h : acc = 0 <;> simp [scanAcc, h]
  | d :: ds, acc => by
    simp only [scanAcc, stepAcc]
    by_cases h : acc = 0
    · subst h
      by_cases hc : cls d rc nn = 0 <;> simp [hc, scanAcc_first rc nn ds]
    · simp [h, scanAcc_first rc nn ds]

theorem scan_first_blocker (p : Params) (rc nn : Bool) (ds : Nat) (l : List Nat) (hl : ∀ d ∈ l, d < 8) :
    visitAll p rc nn (enc ⟨ds, 0, 0⟩) l = some (enc ⟨ds, match l.find? (fun d => decide (cls d rc nn ≠ 0)) with
      | none => 0
      | some d => cls d rc nn, 0⟩) := by
  rw [visitAll_enc p rc nn l ⟨ds, 0, 0⟩ (by show 0 < 5; decide) hl]; simp [scanAcc_first]

theorem scanAcc_zero (rc nn : Bool) :
    ∀ (l : List Nat) (acc : Nat), scanAcc rc nn acc l = 0 ↔ acc = 0 ∧ ∀ d ∈ l, cls d rc nn = 0
  | [], acc => by simp [scanAcc]
  | d :: ds, acc => by
    simp only [scanAcc]; rw [scanAcc_zero rc nn ds (stepAcc rc nn acc d)]
    by_cases h : acc = 0 <;> simp [stepAcc, h]

theorem scan_open_iff (rc nn : Bool) (l : List Nat) : scanAcc rc nn 0 l = 0 ↔ ∀ d ∈ l, cls d rc nn = 0 := by
  simpa using scanAcc_zero rc nn l 0

theorem cls_uncertain (rc nn : Bool) : cls 2 rc nn = 1 := by simp [cls]

theorem cls_declined (nn : Bool) :
    cls 1 false nn = (if nn = true then 4 else 2) ∧ cls 1 true nn = 0 := by
  constructor <;> simp [cls]

theorem cls_consent (rc nn : Bool) :
    cls 3 rc nn = 3 ∧ cls 4 rc nn = 3 ∧ cls 5 rc nn = 3 ∧ cls 6 false nn = 3 ∧ cls 6 true nn = 0 := by
  refine ⟨?_, ?_, ?_, ?_, ?_⟩ <;> simp [cls]

theorem cls_other (rc nn : Bool) : cls 0 rc nn = 0 ∧ cls 7 rc nn = 0 := by
  constructor <;> simp [cls]

def Inv (p : Params) (s : State) : Prop := M.StateConforms p s ∧ ∀ x, s = enc x → x.ds ≠ 7

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun x hx => ?_⟩
  have h0 : x = ⟨0, 0, 0⟩ := enc_inj (hx.symm.trans rfl)
  subst h0; simp

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, _, ha, _⟩ := shape hc
  have hx := hp x rfl
  intro y hy; rw [hy] at h
  rcases flow ha h with h1 | ⟨h1, h2⟩ | ⟨h1, h2, h3⟩ <;> omega

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

def settleFacts (x y : Rq) : Event := ⟨"settle", [enumV y.ds, boolV (decide (x.did = y.did))]⟩

def validFacts (y : Rq) : Event := ⟨"valid", [boolV (decide (y.ds ≠ 1)), enumV y.ds]⟩

theorem did_kept {p : Params} {x y : Rq} {e : Event} (hx : x.acc < 5) (hs : x.ds ≠ 0)
    (h : step M p (enc x) e = some (enc y)) : y.did = x.did := by
  rcases accepted_cases h with ⟨nd, rfl⟩ | ⟨nd, rfl⟩ | rfl | rfl | ⟨c, sm, rfl⟩ | ⟨d, rc, nn, rfl⟩ | ⟨nd, id, rfl⟩ |
    ⟨v, w, rfl⟩
  · unpack_step step_appendNo at h with hc; omega
  · unpack_step step_appendYes at h with hc; omega
  · unpack_step step_closeDone at h; rfl
  · unpack_step step_closeRejected at h; rfl
  · unpack_step step_reconcile at h; rfl
  · unpack_step (step_visit p x hx) at h; rfl
  · unpack_step step_settle at h; rfl
  · unpack_step step_valid at h; rfl

theorem client_settle_ok {p : Params} {x y : Rq} {e : Event} (hi : Inv p (enc x)) (hs : x.ds ≠ 0)
    (h : step M p (enc x) e = some (enc y)) : step M p (enc x) (settleFacts x y) ≠ none := by
  obtain ⟨z, hz, _, ha, _⟩ := shape hi.1; obtain rfl := enc_inj hz.symm
  obtain ⟨z, hz, hd', _, _⟩ := shape (step_inv p _ _ _ hi h).1; obtain rfl := enc_inj hz.symm
  unfold settleFacts; rw [settle_spec]
  have hk := did_kept ha hs h; have hf := flow ha h
  simp only [decide_eq_true_eq]; exact ⟨hd', by omega, hs, by omega⟩

theorem props_valid {p : Params} {y : Rq} (hi : Inv p (enc y)) (h0 : y.ds ≠ 0) :
    step M p (enc y) (validFacts y) ≠ none := by
  obtain ⟨z, hz, hd, _, _⟩ := shape hi.1; obtain rfl := enc_inj hz.symm
  have h7 := hi.2 z rfl
  unfold validFacts; rw [valid_spec]; simp only [decide_eq_true_eq]
  refine ⟨hd, ?_⟩
  by_cases h1 : z.ds = 1
  · exact .inr ⟨by simp [h1], h1⟩
  · exact .inl ⟨by simp [h1], by omega, by omega⟩

end KanderFormal.Proofs.IssueResultDecision
