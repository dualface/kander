import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ExecutionLedger

namespace KanderFormal.Proofs.ExecutionLedger

open KanderFormal KanderFormal.Machines.ExecutionLedger KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := executionLedgerMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Led where
  col : Nat
  kd : Nat
  st : Nat
  rc : Nat
  seq : Nat
  rev : Nat
  cyc : Nat
  rr : Nat

def enc (x : Led) : State :=
  [("col", enumV x.col), ("kind", enumV x.kd), ("status", enumV x.st), ("record", natV x.rc),
    ("seq", natV x.seq), ("rev", natV x.rev), ("cycle", natV x.cyc), ("recRev", natV x.rr)]

theorem enc_inj {x y : Led} (h : enc x = enc y) : x = y := by
  prove_enc_inj enc

structure Bounded (p : Params) (x : Led) : Prop where
  col : x.col < 4
  kd : x.kd < 6
  st : x.st < 6
  rc : x.rc ≤ p "maxSeq"
  seq : x.seq ≤ p "maxSeq"
  rev : x.rev ≤ p "maxRev"
  cyc : x.cyc ≤ p "maxSeq"
  rr : x.rr ≤ p "maxRev"

private theorem shape_aux {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.col < 4 ∧ x.kd < 6 ∧ x.st < 6 ∧ x.rc ≤ p "maxSeq" ∧ x.seq ≤ p "maxSeq" ∧
      x.rev ≤ p "maxRev" ∧ x.cyc ≤ p "maxSeq" ∧ x.rr ≤ p "maxRev" := by
  prove_shape

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) : ∃ x, s = enc x ∧ Bounded p x := by
  obtain ⟨x, rfl, h1, h2, h3, h4, h5, h6, h7, h8⟩ := shape_aux h
  exact ⟨x, rfl, ⟨h1, h2, h3, h4, h5, h6, h7, h8⟩⟩

def Ended (x : Led) : Prop := x.st = 0 ∨ x.st = 4 ∨ x.st = 5
def Held (x : Led) : Prop := x.col = 1 ∨ x.col = 2

instance (x : Led) : Decidable (Ended x) := by unfold Ended; infer_instance
instance (x : Led) : Decidable (Held x) := by unfold Held; infer_instance

def Fits (p : Params) (x : Led) (claims : Nat) : Prop :=
  x.rc + 1 ≤ p "maxSeq" ∧ x.seq + 1 ≤ p "maxSeq" ∧ x.rev + 1 ≤ p "maxRev" ∧ x.cyc + claims ≤ p "maxSeq"

instance (p : Params) (x : Led) (c : Nat) : Decidable (Fits p x c) := by unfold Fits; infer_instance

def fresh (x : Led) (k st claims : Nat) : Led :=
  ⟨1, k, st, x.rc + 1, x.seq + 1, x.rev + 1, x.cyc + claims, x.rev + 1⟩

theorem step_claim (p : Params) (x : Led) (hb : Bounded p x) (at_ : Nat) (owner decision released chain : Bool) :
    step M p (enc x) ⟨"claim", [natV at_, boolV owner, boolV decision, boolV released, boolV chain]⟩ =
      if at_ ≤ p "maxRev" ∧ x.col = 0 ∧ at_ = x.rev ∧ decision = false ∧ ¬(owner = true ∧ released = true) ∧
          Ended x ∧ chain = true ∧ Fits p x (if owner then 1 else 0) then
        some (enc (fresh x 2 2 (if owner then 1 else 0))) else none := by
  have _ := hb
  kander_step_simp [enc, Ended, Fits, fresh, hb.rev, hb.rc, hb.seq, hb.cyc, hb.rr, hb.col]
  cases owner <;> ite_close

theorem step_start (p : Params) (x : Led) (hb : Bounded p x) (at_ : Nat) (chain : Bool) :
    step M p (enc x) ⟨"start", [natV at_, boolV chain]⟩ =
      if at_ ≤ p "maxRev" ∧ x.col = 0 ∧ at_ = x.rev ∧ Ended x ∧ chain = true ∧ Fits p x 1 then
        some (enc (fresh x 1 1 1)) else none := by
  have _ := hb
  kander_step_simp [enc, Ended, Fits, fresh, hb.rev, hb.rc, hb.seq, hb.cyc, hb.rr, hb.col]
  ite_close

theorem step_reclaim (p : Params) (x : Led) (hb : Bounded p x) (at_ : Nat) (decision proof : Bool) :
    step M p (enc x) ⟨"reclaim", [natV at_, boolV decision, boolV proof]⟩ =
      if at_ ≤ p "maxRev" ∧ x.col = 2 ∧ at_ = x.rev ∧ decision = true ∧ proof = true ∧ Fits p x 1 then
        some (enc (fresh x 4 2 1)) else none := by
  have _ := hb
  kander_step_simp [enc, Fits, fresh, hb.rev, hb.rc, hb.seq, hb.cyc, hb.rr, hb.col]
  ite_close

theorem step_recover (p : Params) (x : Led) (hb : Bounded p x) (at_ : Nat) (unbound cas : Bool) :
    step M p (enc x) ⟨"recover", [natV at_, boolV unbound, boolV cas]⟩ =
      if at_ ≤ p "maxRev" ∧ Held x ∧ at_ = x.rev ∧ x.st ≠ 1 ∧ unbound = true ∧ cas = true ∧ Fits p x 1 then
        some (enc (fresh x 5 2 1)) else none := by
  have _ := hb
  kander_step_simp [enc, Held, Fits, fresh, hb.rev, hb.rc, hb.seq, hb.cyc, hb.rr, hb.col]
  ite_close

def Reloc (c t : Nat) : Prop :=
  c = 1 ∧ t = 2 ∨ c = 2 ∧ t = 1 ∨ c ≠ 3 ∧ t = 3 ∨ c = 0 ∧ t = 0 ∨ c = 3 ∧ t = 3

instance (c t : Nat) : Decidable (Reloc c t) := by unfold Reloc; infer_instance

theorem step_relocate (p : Params) (x : Led) (hb : Bounded p x) (at_ to : Nat) :
    step M p (enc x) ⟨"relocate", [natV at_, enumV to]⟩ =
      if at_ ≤ p "maxRev" ∧ to < 4 ∧ at_ = x.rev ∧ Reloc x.col to ∧ x.rev + 1 ≤ p "maxRev" then
        some (enc { x with col := to, rev := x.rev + 1 }) else none := by
  have _ := hb
  kander_step_simp [enc, Reloc, hb.rev, hb.rc, hb.seq, hb.cyc, hb.rr, hb.col]
  ite_close

theorem step_write (p : Params) (x : Led) (hb : Bounded p x) (at_ : Nat) :
    step M p (enc x) ⟨"write", [natV at_]⟩ =
      if at_ ≤ p "maxRev" ∧ at_ = x.rev ∧ x.rev + 1 ≤ p "maxRev" then
        some (enc { x with rev := x.rev + 1 }) else none := by
  have _ := hb
  kander_step_simp [enc, hb.rev, hb.rc, hb.seq, hb.cyc, hb.rr, hb.col]

def Fenced (x : Led) (fence : Nat) : Prop := fence = x.rc ∧ 1 ≤ x.rc

instance (x : Led) (fence : Nat) : Decidable (Fenced x fence) := by unfold Fenced; infer_instance

theorem step_confirm (p : Params) (x : Led) (hb : Bounded p x) (fence : Nat) (m session : Bool) :
    step M p (enc x) ⟨"confirm", [natV fence, boolV m, boolV session]⟩ =
      if fence ≤ p "maxSeq" ∧ Fenced x fence ∧ m = true ∧
          (x.st = 2 ∨ x.st = 1 ∧ (session = false ∨ Held x)) ∧
          (x.st = 1 → x.seq + 1 ≤ p "maxSeq") ∧ (x.st = 1 ∧ session = true → x.rev + 1 ≤ p "maxRev") then
        some (enc ⟨x.col, x.kd, 2, x.rc, if x.st = 1 then x.seq + 1 else x.seq,
          if x.st = 1 ∧ session = true then x.rev + 1 else x.rev, x.cyc, x.rr⟩) else none := by
  obtain ⟨hcol, hkd, hst, hrc, hseq, hrev, hcyc, hrr⟩ := hb
  kander_step_simp [enc, Fenced, Held, hrev, hrc, hseq, hcyc, hrr, hcol]
  by_cases h1 : x.st = 1 <;> cases session <;> ite_close

theorem step_unresolve (p : Params) (x : Led) (hb : Bounded p x) (fence at_ : Nat) (launcher window : Bool) :
    step M p (enc x) ⟨"unresolve", [natV fence, natV at_, boolV launcher, boolV window]⟩ =
      if fence ≤ p "maxSeq" ∧ at_ ≤ p "maxRev" ∧ Fenced x fence ∧ launcher = true ∧ x.st = 1 ∧ x.rr ≤ at_ ∧
          x.seq + 1 ≤ p "maxSeq" ∧ (window = true ∧ Held x → x.rev + 1 ≤ p "maxRev") then
        some (enc ⟨x.col, x.kd, 3, x.rc, x.seq + 1, if window = true ∧ Held x then x.rev + 1 else x.rev,
          x.cyc, x.rr⟩) else none := by
  obtain ⟨hcol, hkd, hst, hrc, hseq, hrev, hcyc, hrr⟩ := hb
  kander_step_simp [enc, Fenced, Held, hrev, hrc, hseq, hcyc, hrr, hcol]
  cases window <;> by_cases h1 : x.col = 1 <;> by_cases h2 : x.col = 2 <;> ite_close

theorem step_adopt (p : Params) (x : Led) (hb : Bounded p x) (fence : Nat) (decision identity : Bool) :
    step M p (enc x) ⟨"adopt", [natV fence, boolV decision, boolV identity]⟩ =
      if fence ≤ p "maxSeq" ∧ Fenced x fence ∧ decision = true ∧ (x.st = 1 ∨ x.st = 3) ∧ Held x ∧
          identity = true ∧ x.seq + 1 ≤ p "maxSeq" then
        some (enc { x with st := 2, seq := x.seq + 1 }) else none := by
  have _ := hb
  kander_step_simp [enc, Fenced, Held, hb.rev, hb.rc, hb.seq, hb.cyc, hb.rr, hb.col]

theorem step_takeover (p : Params) (x : Led) (hb : Bounded p x) (fence : Nat) (decision changes : Bool) :
    step M p (enc x) ⟨"takeover", [natV fence, boolV decision, boolV changes]⟩ =
      if fence ≤ p "maxSeq" ∧ Fenced x fence ∧ ¬Ended x ∧ (¬(x.st = 1 ∨ x.st = 3) ∨ decision = true) ∧
          (changes = false ∨ Held x) ∧ x.rc + 1 ≤ p "maxSeq" ∧ x.seq + 1 ≤ p "maxSeq" ∧
          (changes = true → x.rev + 1 ≤ p "maxRev") then
        some (enc ⟨x.col, 3, 1, x.rc + 1, x.seq + 1, if changes then x.rev + 1 else x.rev, x.cyc,
          if changes then x.rev + 1 else x.rev⟩) else none := by
  obtain ⟨hcol, hkd, hst, hrc, hseq, hrev, hcyc, hrr⟩ := hb
  kander_step_simp [enc, Fenced, Ended, Held, hrev, hrc, hseq, hcyc, hrr, hcol]
  cases changes <;> ite_close

theorem step_rollback_start (p : Params) (x : Led) (hb : Bounded p x) (fence at_ rk rs : Nat) (launcher : Bool) :
    step M p (enc x) ⟨"rollback", [natV fence, natV at_, boolV launcher, boolV true, enumV rk, enumV rs]⟩ =
      if fence ≤ p "maxSeq" ∧ at_ ≤ p "maxRev" ∧ rk < 6 ∧ rs < 6 ∧ Fenced x fence ∧ at_ = x.rev ∧
          launcher = true ∧ x.st = 1 ∧ x.rr ≤ at_ ∧ x.kd = 1 ∧ x.col = 1 ∧ 1 ≤ x.cyc ∧
          x.seq + 1 ≤ p "maxSeq" ∧ x.rev + 1 ≤ p "maxRev" then
        some (enc ⟨0, x.kd, 4, x.rc, x.seq + 1, x.rev + 1, x.cyc - 1, x.rr⟩)
      else none := by
  have hcyc : x.cyc - 1 ≤ p "maxSeq" := by have := hb.cyc; omega
  kander_step_simp [enc, Fenced, hcyc, hb.rev, hb.rc, hb.seq, hb.cyc, hb.rr, hb.col]
  ite_close

def Restorable (rk rs : Nat) : Prop :=
  rk ≠ 0 ∧ (rs = 1 ∨ rs = 2 ∨ rs = 3) ∧ (rs = 1 → rk = 1 ∨ rk = 3)

instance (rk rs : Nat) : Decidable (Restorable rk rs) := by unfold Restorable; infer_instance

theorem step_rollback_takeover (p : Params) (x : Led) (hb : Bounded p x) (fence at_ rk rs : Nat)
    (launcher : Bool) :
    step M p (enc x) ⟨"rollback", [natV fence, natV at_, boolV launcher, boolV false, enumV rk, enumV rs]⟩ =
      if fence ≤ p "maxSeq" ∧ at_ ≤ p "maxRev" ∧ rk < 6 ∧ rs < 6 ∧ Fenced x fence ∧ at_ = x.rev ∧
          launcher = true ∧ x.st = 1 ∧ x.rr ≤ at_ ∧ x.kd = 3 ∧ Held x ∧ Restorable rk rs ∧
          x.rc + 1 ≤ p "maxSeq" ∧ x.seq + 1 ≤ p "maxSeq" ∧ x.rev + 1 ≤ p "maxRev" then
        some (enc ⟨x.col, rk, rs, x.rc + 1, x.seq + 1, x.rev + 1, x.cyc, x.rev + 1⟩)
      else none := by
  kander_step_simp [enc, Fenced, Held, Restorable, hb.rev, hb.rc, hb.seq, hb.cyc, hb.rr, hb.col]
  ite_close

theorem step_field (p : Params) (x : Led) (hb : Bounded p x) (fence : Nat) (text : Bool) :
    step M p (enc x) ⟨"field", [natV fence, boolV text]⟩ =
      if fence ≤ p "maxSeq" ∧ Fenced x fence ∧ (text = false ∨ Held x) ∧ x.seq + 1 ≤ p "maxSeq" ∧
          (text = true → x.rev + 1 ≤ p "maxRev") then
        some (enc ⟨x.col, x.kd, x.st, x.rc, x.seq + 1, if text then x.rev + 1 else x.rev, x.cyc, x.rr⟩) else none := by
  obtain ⟨hcol, hkd, hst, hrc, hseq, hrev, hcyc, hrr⟩ := hb
  kander_step_simp [enc, Fenced, Held, hrev, hrc, hseq, hcyc, hrr, hcol]
  cases text <;> ite_close

theorem step_restore (p : Params) (x : Led) (hb : Bounded p x) (at_ : Nat) (same changed : Bool) :
    step M p (enc x) ⟨"restore", [natV at_, boolV same, boolV changed]⟩ =
      if at_ ≤ p "maxRev" ∧ at_ = x.rev ∧ same = true ∧ (changed = true → x.seq + 1 ≤ p "maxSeq") ∧
          x.rev + 1 ≤ p "maxRev" then
        some (enc ⟨x.col, x.kd, x.st, x.rc, if changed then x.seq + 1 else x.seq, x.rev + 1, x.cyc, x.rr⟩)
      else none := by
  obtain ⟨hcol, hkd, hst, hrc, hseq, hrev, hcyc, hrr⟩ := hb
  kander_step_simp [enc, hrev, hrc, hseq, hcyc, hrr, hcol]
  cases changed <;> ite_close

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = claimEvent ∨ ev = startEvent ∨ ev = reclaimEvent ∨ ev = recoverEvent ∨ ev = relocateEvent ∨
      ev = writeEvent ∨ ev = confirmEvent ∨ ev = unresolveEvent ∨ ev = adoptEvent ∨ ev = takeoverEvent ∨
      ev = rollbackEvent ∨ ev = fieldEvent ∨ ev = restoreEvent := by
  simpa [executionLedgerMachine] using h

theorem nat_arg {p : Params} {b : String} {v : Val} (h : Ty.conforms M p (.scalar (.nat b)) v = true) :
    ∃ n, v = natV n := by
  obtain ⟨n, rfl, -⟩ := conforms_nat h; exact ⟨n, rfl⟩

theorem bool_arg {p : Params} {v : Val} (h : Ty.conforms M p (.scalar .bool) v = true) : ∃ b, v = boolV b :=
  conforms_bool h

theorem enum_arg {p : Params} {e : String} {n : Nat} (hn : M.enumSize e = some n) {v : Val}
    (h : Ty.conforms M p (.scalar (.enum e)) v = true) : ∃ i, v = enumV i := by
  obtain ⟨i, rfl, -⟩ := conforms_enum hn h; exact ⟨i, rfl⟩

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ at_ o d r c, e = ⟨"claim", [natV at_, boolV o, boolV d, boolV r, boolV c]⟩) ∨
      (∃ at_ c, e = ⟨"start", [natV at_, boolV c]⟩) ∨
      (∃ at_ d pr, e = ⟨"reclaim", [natV at_, boolV d, boolV pr]⟩) ∨
      (∃ at_ u c, e = ⟨"recover", [natV at_, boolV u, boolV c]⟩) ∨
      (∃ at_ to, e = ⟨"relocate", [natV at_, enumV to]⟩) ∨
      (∃ at_, e = ⟨"write", [natV at_]⟩) ∨
      (∃ fe m se, e = ⟨"confirm", [natV fe, boolV m, boolV se]⟩) ∨
      (∃ fe at_ l w, e = ⟨"unresolve", [natV fe, natV at_, boolV l, boolV w]⟩) ∨
      (∃ fe d i, e = ⟨"adopt", [natV fe, boolV d, boolV i]⟩) ∨
      (∃ fe d c, e = ⟨"takeover", [natV fe, boolV d, boolV c]⟩) ∨
      (∃ fe at_ l t rk rs, e = ⟨"rollback", [natV fe, natV at_, boolV l, boolV t, enumV rk, enumV rs]⟩) ∨
      (∃ fe t, e = ⟨"field", [natV fe, boolV t]⟩) ∨
      (∃ at_ sa c, e = ⟨"restore", [natV at_, boolV sa, boolV c]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

theorem step_rollback (p : Params) (x : Led) (hb : Bounded p x) (fence at_ rk rs : Nat) (launcher toTodo : Bool)
    (hs : step M p (enc x) ⟨"rollback", [natV fence, natV at_, boolV launcher, boolV toTodo, enumV rk, enumV rs]⟩ ≠ none) :
    Fenced x fence ∧ at_ = x.rev ∧ x.rr ≤ at_ := by
  cases toTodo
  · rw [step_rollback_takeover p x hb] at hs
    have hg := ite_ne_none_iff.mp hs
    exact ⟨hg.2.2.2.2.1, hg.2.2.2.2.2.1, hg.2.2.2.2.2.2.2.2.1⟩
  · rw [step_rollback_start p x hb] at hs
    have hg := ite_ne_none_iff.mp hs
    exact ⟨hg.2.2.2.2.1, hg.2.2.2.2.2.1, hg.2.2.2.2.2.2.2.2.1⟩

theorem stale_revision_refused (p : Params) (x : Led) (hb : Bounded p x) (at_ : Nat) (h : at_ ≠ x.rev) :
    (∀ o d r c, step M p (enc x) ⟨"claim", [natV at_, boolV o, boolV d, boolV r, boolV c]⟩ = none) ∧
      (∀ c, step M p (enc x) ⟨"start", [natV at_, boolV c]⟩ = none) ∧
      (∀ d pr, step M p (enc x) ⟨"reclaim", [natV at_, boolV d, boolV pr]⟩ = none) ∧
      (∀ u c, step M p (enc x) ⟨"recover", [natV at_, boolV u, boolV c]⟩ = none) ∧
      (∀ to, step M p (enc x) ⟨"relocate", [natV at_, enumV to]⟩ = none) ∧
      step M p (enc x) ⟨"write", [natV at_]⟩ = none ∧
      (∀ fe l t rk rs, step M p (enc x) ⟨"rollback", [natV fe, natV at_, boolV l, boolV t, enumV rk, enumV rs]⟩ = none) ∧
      (∀ sa c, step M p (enc x) ⟨"restore", [natV at_, boolV sa, boolV c]⟩ = none) := by
  refine ⟨fun o d r c => ?_, fun c => ?_, fun d pr => ?_, fun u c => ?_, fun to => ?_, ?_, fun fe l t rk rs => ?_,
    fun sa c => ?_⟩
  · rw [step_claim p x hb]; simp [h]
  · rw [step_start p x hb]; simp [h]
  · rw [step_reclaim p x hb]; simp [h]
  · rw [step_recover p x hb]; simp [h]
  · rw [step_relocate p x hb]; simp [h]
  · rw [step_write p x hb]; simp [h]
  · exact Classical.byContradiction fun hs => h (step_rollback p x hb fe at_ rk rs l t hs).2.1
  · rw [step_restore p x hb]; simp [h]

theorem unresolve_stale (p : Params) (x : Led) (hb : Bounded p x) (fence at_ : Nat) (l w : Bool) (h : at_ < x.rr) :
    step M p (enc x) ⟨"unresolve", [natV fence, natV at_, boolV l, boolV w]⟩ = none := by
  rw [step_unresolve p x hb]; simp; omega

theorem stale_fence_refused (p : Params) (x : Led) (hb : Bounded p x) (fence : Nat) (h : fence ≠ x.rc) :
    (∀ m se, step M p (enc x) ⟨"confirm", [natV fence, boolV m, boolV se]⟩ = none) ∧
      (∀ at_ l w, step M p (enc x) ⟨"unresolve", [natV fence, natV at_, boolV l, boolV w]⟩ = none) ∧
      (∀ d i, step M p (enc x) ⟨"adopt", [natV fence, boolV d, boolV i]⟩ = none) ∧
      (∀ d c, step M p (enc x) ⟨"takeover", [natV fence, boolV d, boolV c]⟩ = none) ∧
      (∀ at_ l t rk rs, step M p (enc x) ⟨"rollback", [natV fence, natV at_, boolV l, boolV t, enumV rk, enumV rs]⟩ = none) ∧
      (∀ t, step M p (enc x) ⟨"field", [natV fence, boolV t]⟩ = none) := by
  refine ⟨fun m se => ?_, fun at_ l w => ?_, fun d i => ?_, fun d c => ?_, fun at_ l t rk rs => ?_, fun t => ?_⟩
  · rw [step_confirm p x hb]; simp [Fenced, h]
  · rw [step_unresolve p x hb]; simp [Fenced, h]
  · rw [step_adopt p x hb]; simp [Fenced, h]
  · rw [step_takeover p x hb]; simp [Fenced, h]
  · exact Classical.byContradiction fun hs => h (step_rollback p x hb fence at_ rk rs l t hs).1.1
  · rw [step_field p x hb]; cases t <;> simp [Fenced, h]

structure Props (x : Led) : Prop where
  noneZero : x.st = 0 ↔ x.rc = 0
  kindNone : x.kd = 0 ↔ x.st = 0
  recSeq : x.rc ≤ x.seq
  cycRec : x.cyc ≤ x.rc
  todoEnded : x.col = 0 → Ended x
  pendingKind : x.st = 1 → x.kd = 1 ∨ x.kd = 3
  rrLe : x.rr ≤ x.rev

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ x, s = enc x → Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun x hx => ?_⟩
  have : x = ⟨0, 0, 0, 0, 0, 0, 0, 0⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  props_close [Ended]

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hb⟩ := shape hc
  obtain ⟨P1, P2, P3, P4, P5, P6, P7⟩ := hp x rfl
  intro y hy; subst hy
  rcases accepted_cases h with ⟨at_, o, d, r, c, rfl⟩ | ⟨at_, c, rfl⟩ | ⟨at_, d, pr, rfl⟩ | ⟨at_, u, c, rfl⟩ |
    ⟨at_, to, rfl⟩ | ⟨at_, rfl⟩ | ⟨fe, m, se, rfl⟩ | ⟨fe, at_, l, w, rfl⟩ | ⟨fe, d, i, rfl⟩ | ⟨fe, d, c, rfl⟩ |
    ⟨fe, at_, l, t, rk, rs, rfl⟩ | ⟨fe, t, rfl⟩ | ⟨at_, sa, ch, rfl⟩
  · unpack_step step_claim p x hb at h with hg
    cases o <;> props_close [Ended, Held, Fenced, Fits, fresh, Reloc, Restorable]
  · unpack_step step_start p x hb at h with hg
    props_close [Ended, Held, Fenced, Fits, fresh, Reloc, Restorable]
  · unpack_step step_reclaim p x hb at h with hg
    props_close [Ended, Held, Fenced, Fits, fresh, Reloc, Restorable]
  · unpack_step step_recover p x hb at h with hg
    props_close [Ended, Held, Fenced, Fits, fresh, Reloc, Restorable]
  · unpack_step step_relocate p x hb at h with hg
    props_close [Ended, Held, Fenced, Fits, fresh, Reloc, Restorable]
  · unpack_step step_write p x hb at h with hg
    props_close [Ended, Held, Fenced, Fits, fresh, Reloc, Restorable]
  · unpack_step step_confirm p x hb at h with hg
    by_cases h1 : x.st = 1 <;> cases se <;> props_close [Ended, Held, Fenced, Fits, fresh, Reloc, Restorable]
  · unpack_step step_unresolve p x hb at h with hg
    by_cases hh : Held x <;> cases w <;> props_close [Ended, Held, Fenced, Fits, fresh, Reloc, Restorable]
  · unpack_step step_adopt p x hb at h with hg
    props_close [Ended, Held, Fenced, Fits, fresh, Reloc, Restorable]
  · unpack_step step_takeover p x hb at h with hg
    cases c <;> props_close [Ended, Held, Fenced, Fits, fresh, Reloc, Restorable]
  · cases t
    · unpack_step step_rollback_takeover p x hb at h with hg
      props_close [Ended, Held, Fenced, Fits, fresh, Reloc, Restorable]
    · unpack_step step_rollback_start p x hb at h with hg
      props_close [Ended, Held, Fenced, Fits, fresh, Reloc, Restorable]
  · unpack_step step_field p x hb at h with hg
    cases t <;> props_close [Ended, Held, Fenced, Fits, fresh, Reloc, Restorable]
  · unpack_step step_restore p x hb at h with hg
    cases ch <;> props_close [Ended, Held, Fenced, Fits, fresh, Reloc, Restorable]

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

end KanderFormal.Proofs.ExecutionLedger
