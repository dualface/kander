import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.ReviewDisposition

namespace KanderFormal.Proofs.ReviewDisposition

open KanderFormal KanderFormal.Machines.ReviewDisposition KanderFormal.Proofs.Scalar

abbrev M := reviewDispositionMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Dp where
  assigned : Bool
  chain : Bool
  closed : Bool

def enc (x : Dp) : State :=
  [("assigned", boolV x.assigned), ("chain", boolV x.chain), ("closed", boolV x.closed)]

theorem enc_inj {x y : Dp} (h : enc x = enc y) : x = y := by
  cases x; cases y; simp [enc, boolV] at h; obtain ⟨rfl, rfl, rfl⟩ := h; rfl

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) : ∃ x, s = enc x := by
  obtain ⟨hn, hc⟩ := h
  match s, hn with
  | [(_, v1), (_, v2), (_, v3)], hn =>
    simp [reviewDispositionMachine] at hn; obtain ⟨rfl, rfl, rfl⟩ := hn
    obtain ⟨_, ht1, c1⟩ := hc "assigned" v1 (by simp [lookup])
    obtain ⟨_, ht2, c2⟩ := hc "chain" v2 (by simp [lookup])
    obtain ⟨_, ht3, c3⟩ := hc "closed" v3 (by simp [lookup])
    cases (rfl : M.fieldTy "assigned" = some (.scalar .bool)).symm.trans ht1
    cases (rfl : M.fieldTy "chain" = some (.scalar .bool)).symm.trans ht2
    cases (rfl : M.fieldTy "closed" = some (.scalar .bool)).symm.trans ht3
    obtain ⟨b1, rfl⟩ := conforms_bool c1
    obtain ⟨b2, rfl⟩ := conforms_bool c2
    obtain ⟨b3, rfl⟩ := conforms_bool c3
    exact ⟨⟨b1, b2, b3⟩, rfl⟩

abbrev StatusOk (st : Nat) (gate : Bool) : Prop :=
  st ≠ 6 ∧ st ≠ 7 ∧ (gate = true ∧ st ≠ 5 ∨ gate = false ∧ (st = 1 ∨ st = 5 ∨ st = 2))

abbrev ChainOk (chain : Bool) (dup ref : Nat) : Prop :=
  dup ≠ 2 ∧ (dup ≠ 1 ∨ chain = true) ∧ (dup = 1 ∨ ref = 0 ∧ chain = false ∨ ref = 1 ∧ chain = true)

private theorem bind_ite_none {α β : Type} (c : Prop) [Decidable c] (x : Option α) (f : α → Option β) :
    (if c then x else none).bind f = if c then x.bind f else none := by split <;> rfl

local macro "dp_step" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, M, reviewDispositionMachine, Machine.findEvent, Machine.enumSize, Machine.ctorsOf,
      Machine.fieldTy, Machine.findField, lookup, assignEvent, closeEvent, submitEvent, withdrawEvent,
      submitFacts, withdrawFacts, statusArg, dupArg, refArg, statusIs, dupIs, refIs,
      writableE, chainE, statusE, waiverRoleE, allArgs, boolArgs, bindArgs, Ty.conforms, STy.conforms,
      eval, evalCmp, natAdd, boolAnd, boolOr, boolNot, indexOf, enumV, boolV, natV, f, a, tt,
      andE, orE, notE, eq, evalAssigns, applyUpdates, enc, or_assoc, and_assoc, Bool.and_assoc,
      Bool.or_assoc, map_ite, bind_ite_none, ite_and_self, ite_ite_none, $ts,*])

theorem step_assign (p : Params) (x : Dp) :
    step M p (enc x) ⟨"assign", []⟩ =
      if x.assigned = false then some (enc { x with assigned := true }) else none := by
  dp_step []

theorem step_close (p : Params) (x : Dp) :
    step M p (enc x) ⟨"close", []⟩ =
      if x.closed = false then some (enc { x with closed := true }) else none := by
  dp_step []

theorem step_submit (p : Params) (x : Dp) (st du rf : Nat) (g se e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool) :
    step M p (enc x) ⟨"submit", [enumV st, enumV du, enumV rf, boolV g, boolV se, boolV e1, boolV e2, boolV e3,
        boolV e4, boolV e5, boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ =
      if st < 8 ∧ du < 3 ∧ rf < 3 ∧ x.closed = false ∧ x.assigned = true ∧
          (e1 = true ∧ e2 = true ∧ e3 = true ∧ e4 = true ∧ e5 = true ∧ e6 = true ∧ e7 = true ∧ e8 = true ∧
            e9 = true ∧ e10 = true ∧ e11 = true ∧ e12 = true) ∧
          StatusOk st g ∧ (st ≠ 4 ∨ se = true) ∧ ChainOk x.chain du rf then
        some (enc { x with chain := true }) else none := by
  dp_step [StatusOk, ChainOk]

theorem step_withdraw (p : Params) (x : Dp) (du rf : Nat) (e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool) :
    step M p (enc x) ⟨"withdraw", [enumV du, enumV rf, boolV e1, boolV e2, boolV e3, boolV e4, boolV e5,
        boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ =
      if du < 3 ∧ rf < 3 ∧ x.closed = false ∧ x.assigned = true ∧
          (e1 = true ∧ e2 = true ∧ e3 = true ∧ e4 = true ∧ e5 = true ∧ e6 = true ∧ e7 = true ∧ e8 = true ∧
            e9 = true ∧ e10 = true ∧ e11 = true ∧ e12 = true) ∧ ChainOk x.chain du rf then
        some (enc { x with chain := true }) else none := by
  dp_step [ChainOk]

end KanderFormal.Proofs.ReviewDisposition
