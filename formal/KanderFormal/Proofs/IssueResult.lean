import KanderFormal.Proofs.IssueResultSpecs

namespace KanderFormal.Proofs.IssueResult

open KanderFormal KanderFormal.Machines.IssueResult KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

def Ev.newRecord : Ev → Bool
  | .intent .. | .equivalent .. => true
  | _ => false

theorem status_flow {p : Params} {x y : Rq} {e : Event} (hi : Inv p (enc x))
    (h : step M p (enc x) e = some (enc y)) :
    y.st = x.st ∨ ((x.st = 0 ∨ x.st = 4) ∧ (y.st = 1 ∨ y.st = 3)) ∨ (x.st = 1 ∧ (y.st = 2 ∨ y.st = 4)) := by
  obtain ⟨-, hun, -, -, -, -, -, -, hcw, hfh, -⟩ := bounds hi
  obtain ⟨ev, rfl⟩ := accepted_ev h
  cases ev with
  | read => simp only [Ev.toEvent] at h; unpack_step step_read at h; exact .inl rfl
  | reconcile => simp only [Ev.toEvent] at h; unpack_step (step_reconcile p x hun) at h with hcn; dsimp; omega
  | reassess => simp only [Ev.toEvent] at h; unpack_step (step_reassess p x hcw) at h; exact .inl rfl
  | intent => simp only [Ev.toEvent] at h; unpack_step (step_intent p x hcw) at h with hcn; dsimp; omega
  | equivalent => simp only [Ev.toEvent] at h; unpack_step (step_equivalent p x hcw) at h with hcn; dsimp; omega
  | publish => simp only [Ev.toEvent] at h; unpack_step (step_publish p x hun) at h with hcn; dsimp; omega
  | reject => simp only [Ev.toEvent] at h; unpack_step (step_reject p x hun hfh) at h with hcn; dsimp; omega
  | decide => simp only [Ev.toEvent] at h; unpack_step step_decide at h; exact .inl rfl
  | keep => simp only [Ev.toEvent] at h; unpack_step step_keep at h; exact .inl rfl
  | failClose => simp only [Ev.toEvent] at h; unpack_step (step_failClose p x hfh) at h; exact .inl rfl
  | otherIntent => simp only [Ev.toEvent] at h; unpack_step step_otherIntent at h; exact .inl rfl
  | otherSettle => simp only [Ev.toEvent] at h; unpack_step (step_otherSettle p x hun) at h; exact .inl rfl
  | update => simp only [Ev.toEvent] at h; unpack_step step_update at h; exact .inl rfl
  | work => simp only [Ev.toEvent] at h; unpack_step step_work at h; exact .inl rfl
  | idKeep => simp only [Ev.toEvent] at h; unpack_step step_idKeep at h; exact .inl rfl
  | valid => simp only [Ev.toEvent] at h; unpack_step step_valid at h; exact .inl rfl
  | issueNeeded => simp only [Ev.toEvent] at h; unpack_step step_issueNeeded at h; exact .inl rfl

theorem published_frozen {p : Params} {x y : Rq} {e : Event} (hi : Inv p (enc x)) (hx : x.st = 2 ∨ x.st = 3)
    (h : step M p (enc x) e = some (enc y)) : y.st = x.st := by
  rcases status_flow hi h with h1 | ⟨h1, -⟩ | ⟨h1, -⟩ <;> omega

theorem rejected_only_replaced {p : Params} {x y : Rq} {e : Event} (hi : Inv p (enc x)) (hx : x.st = 4)
    (h : step M p (enc x) e = some (enc y)) : y.st = 4 ∨ y.st = 1 ∨ y.st = 3 := by
  rcases status_flow hi h with h1 | ⟨-, h1⟩ | ⟨h1, -⟩ <;> omega

abbrev SameRecord (x y : Rq) : Prop :=
  x.st = y.st ∧ x.full = y.full ∧ x.met = y.met ∧ x.cpos = y.cpos ∧ x.nf = y.nf ∧ x.nd = y.nd ∧ x.bod = y.bod ∧
    x.cid = y.cid ∧ x.chk = y.chk ∧ x.wk = y.wk ∧ x.fh = y.fh ∧ x.fp = y.fp ∧ x.sound = y.sound

def updFacts (x y : Rq) : Event :=
  ⟨"update", [boolV (decide (y.st ≠ 0)), enumV y.st,
    boolV (decide (x.bod = y.bod ∧ (x.cid = 0 ∨ x.cid = y.cid))), natV y.nf,
    boolV (decide ((y.nf = x.nf ∧ y.fh = x.fh) ∨ (y.nf = x.nf + 1 ∧ y.fp = x.fh))), natV y.nd]⟩

def workFacts (x y : Rq) : Event :=
  ⟨"work", [enumV y.st, boolV (decide (x.st = 4 ∧ SameRecord x y)), boolV (decide (x.chk = y.chk)),
    boolV (decide (y.wk = y.cw)), boolV y.sound]⟩

def validFacts (y : Rq) : Event :=
  ⟨"valid", [enumV y.st, boolV y.sound, boolV y.cpos, boolV y.sound, boolV y.full, boolV y.met]⟩

theorem client_update_ok {p : Params} {x y : Rq} {ev : Ev} (hi : Inv p (enc x)) (hs : x.st ≠ 0)
    (hc : ev.client = true) (h : step M p (enc x) ev.toEvent = some (enc y)) :
    step M p (enc x) (updFacts x y) ≠ none := by
  have hy := step_inv p _ _ _ hi h
  obtain ⟨-, hxun, -, -, -, -, -, -, hxcw, hxfh, -⟩ := bounds hi
  obtain ⟨hyst, -, hynf, hynd, -⟩ := bounds hy
  have P := hi.2 x rfl
  have hc0 := P.cid_zero
  have hn0 := P.no_decision
  unfold updFacts; rw [update_spec]; refine ⟨hyst, hynf, hynd, ?_⟩
  cases ev with
  | read => simp only [Ev.toEvent] at h; unpack_step step_read at h; simp [hs]
  | reconcile =>
    simp only [Ev.toEvent] at h; unpack_step (step_reconcile p x hxun) at h with hcn
    have := hc0 hcn.2.1; simp [this, hcn.2.1]
  | reassess => simp only [Ev.toEvent] at h; unpack_step (step_reassess p x hxcw) at h; simp [hs]
  | intent =>
    simp only [Ev.toEvent] at h; unpack_step (step_intent p x hxcw) at h with hcn
    have := hn0 (by omega); dsimp; simp only [decide_eq_true_eq]; simp <;> omega
  | equivalent =>
    simp only [Ev.toEvent] at h; unpack_step (step_equivalent p x hxcw) at h with hcn
    have := hn0 (by omega); dsimp; simp only [decide_eq_true_eq]; simp <;> omega
  | publish =>
    simp only [Ev.toEvent] at h; unpack_step (step_publish p x hxun) at h with hcn
    have := hc0 hcn.2.1; simp [this, hcn.2.1]
  | reject =>
    simp only [Ev.toEvent] at h; unpack_step (step_reject p x hxun hxfh) at h with hcn
    dsimp; simp only [decide_eq_true_eq]; simp <;> omega
  | decide =>
    simp only [Ev.toEvent] at h; unpack_step step_decide at h
    dsimp; simp only [decide_eq_true_eq]; simp <;> omega
  | keep => simp only [Ev.toEvent] at h; unpack_step step_keep at h; simp [hs]
  | failClose =>
    simp only [Ev.toEvent] at h; unpack_step (step_failClose p x hxfh) at h
    dsimp; simp only [decide_eq_true_eq]; simp <;> omega
  | _ => simp [Ev.client] at hc

theorem client_work_ok {p : Params} {x y : Rq} {ev : Ev} (hi : Inv p (enc x))
    (hs : x.st ≠ 0 ∨ ev.newRecord = true) (hc : ev.client = true)
    (h : step M p (enc x) ev.toEvent = some (enc y)) :
    step M p (enc x) (workFacts x y) ≠ none := by
  have hy := step_inv p _ _ _ hi h
  obtain ⟨hxst, hxun, -, -, -, -, -, -, hxcw, hxfh, -⟩ := bounds hi
  obtain ⟨hyst, -⟩ := bounds hy
  have hk := (hi.2 x rfl).known
  unfold workFacts; rw [work_spec]; refine ⟨hyst, ?_⟩
  cases ev with
  | read =>
    simp only [Ev.toEvent] at h; unpack_step step_read at h
    simp only [Ev.newRecord, Bool.false_eq_true, or_false] at hs
    dsimp; simp [SameRecord] <;> omega
  | reconcile => simp only [Ev.toEvent] at h; unpack_step (step_reconcile p x hxun) at h with hcn; dsimp; simp [SameRecord] <;> omega
  | reassess => simp only [Ev.toEvent] at h; unpack_step (step_reassess p x hxcw) at h with hcn; dsimp; simp [SameRecord] <;> omega
  | intent => simp only [Ev.toEvent] at h; unpack_step (step_intent p x hxcw) at h with hcn; dsimp; simp [SameRecord] <;> omega
  | equivalent => simp only [Ev.toEvent] at h; unpack_step (step_equivalent p x hxcw) at h with hcn; dsimp; simp [SameRecord] <;> omega
  | publish => simp only [Ev.toEvent] at h; unpack_step (step_publish p x hxun) at h with hcn; dsimp; simp [SameRecord] <;> omega
  | reject => simp only [Ev.toEvent] at h; unpack_step (step_reject p x hxun hxfh) at h with hcn; dsimp; simp [SameRecord] <;> omega
  | decide => simp only [Ev.toEvent] at h; unpack_step step_decide at h with hcn; dsimp; simp [SameRecord] <;> omega
  | keep => simp only [Ev.toEvent] at h; unpack_step step_keep at h with hcn; simp [SameRecord] <;> omega
  | failClose => simp only [Ev.toEvent] at h; unpack_step (step_failClose p x hxfh) at h with hcn; dsimp; simp [SameRecord] <;> omega
  | _ => simp [Ev.client] at hc

theorem read_idKeep_ok (p : Params) (x : Rq) (ro sm : Bool) (nw : Nat) {s' : State}
    (h : step M p (enc x) ⟨"read", [boolV ro, boolV sm, natV nw]⟩ = some s') :
    (x.iid = true → sm = true) ∧ step M p (enc x) ⟨"idKeep", [boolV sm]⟩ ≠ none := by
  have hr := (read_spec p x ro sm nw).mp (by rw [h]; simp)
  have hk : x.iid = true → sm = true := fun hx => by rcases hr.2.2.1 with h1 | h1; simp [hx] at h1; exact h1
  refine ⟨hk, (idKeep_spec p x sm).mpr ?_⟩
  by_cases hx : x.iid = true
  · exact .inr (hk hx)
  · exact .inl (by simpa using hx)

theorem props_valid {p : Params} {x : Rq} (hi : Inv p (enc x)) (h0 : x.st ≠ 0) :
    step M p (enc x) (validFacts x) ≠ none := by
  obtain ⟨hst, -⟩ := bounds hi
  have P := hi.2 x rfl
  unfold validFacts; rw [valid_spec]
  refine ⟨hst, by have := P.known; omega, P.has_sound h0, ?_, P.has_sound h0, ?_⟩
  · by_cases h : x.st = 2 ∨ x.st = 3
    · exact .inr (P.cpos_iff.mpr h)
    · exact .inl (by omega)
  · by_cases hf : x.full = true
    · exact .inr (P.full_met hf)
    · exact .inl (by simpa using hf)

theorem props_issueNeeded {p : Params} {x : Rq} (hi : Inv p (enc x)) :
    step M p (enc x) ⟨"issueNeeded", [boolV (decide (x.st ≠ 0)), boolV x.iid]⟩ ≠ none := by
  have P := hi.2 x rfl
  rw [issueNeeded_spec]
  by_cases h : x.st = 0
  · exact .inl (by simp [h])
  · exact .inr (P.has_iid h)

theorem reachable_client_save {p : Params} {x y : Rq} {ev : Ev} (hr : Reachable M p (enc x)) (hc : ev.client = true)
    (h : step M p (enc x) ev.toEvent = some (enc y)) :
    (x.st ≠ 0 → step M p (enc x) (updFacts x y) ≠ none) ∧
    ((x.st ≠ 0 ∨ ev.newRecord = true) → step M p (enc x) (workFacts x y) ≠ none) ∧
    (y.st ≠ 0 → step M p (enc y) (validFacts y) ≠ none) :=
  ⟨fun hs => client_update_ok (reachable_inv hr) hs hc h, fun hs => client_work_ok (reachable_inv hr) hs hc h,
    fun h0 => props_valid (step_inv p _ _ _ (reachable_inv hr) h) h0⟩

end KanderFormal.Proofs.IssueResult
