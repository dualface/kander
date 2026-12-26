import KanderFormal.Obligations
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.Example

namespace KanderFormal.Proofs.Example

open KanderFormal KanderFormal.Machines KanderFormal.Proofs.ProofKit

abbrev M := exampleMachine

theorem wellTyped : M.wellTyped = true := by decide

def mk (ph ep i j : Nat) (x y z : Bool) : State :=
  [("phase", enumV ph), ("epoch", natV ep), ("reviews", .map [.enum i, .enum j]),
    ("reviewed", .set [x, y]), ("sealed", boolV z)]

theorem mk_inj {ph ep i j x y z ph' ep' i' j' x' y' z'} :
    mk ph ep i j x y z = mk ph' ep' i' j' x' y' z' →
      ph = ph' ∧ ep = ep' ∧ i = i' ∧ j = j' ∧ x = x' ∧ y = y' ∧ z = z' := by
  simp only [mk, enumV, natV, boolV, List.cons.injEq, Prod.mk.injEq, Val.scalar.injEq, Scalar.enum.injEq,
    Scalar.nat.injEq, Scalar.bool.injEq, Val.map.injEq, Val.set.injEq, and_true, true_and]
  intro h; simp_all

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ ph ep i j x y z, s = mk ph ep i j x y z ∧ ph < 3 ∧ ep ≤ p "maxEpoch" ∧ i < 3 ∧ j < 3 := by
  obtain ⟨hn, hc⟩ := h
  match s, hn with
  | [(_, v1), (_, v2), (_, v3), (_, v4), (_, v5)], hn =>
    simp [exampleMachine] at hn
    obtain ⟨rfl, rfl, rfl, rfl, rfl⟩ := hn
    obtain ⟨ph, rfl, hph⟩ := conforms_field_enum hc (f := "phase") (v := v1) (by simp [lookup]) rfl rfl
    obtain ⟨ep, rfl, hep⟩ := conforms_field_nat hc (f := "epoch") (v := v2) (by simp [lookup]) rfl
    obtain ⟨t3, ht3, c3⟩ := hc "reviews" v3 (by simp [lookup])
    obtain ⟨t4, ht4, c4⟩ := hc "reviewed" v4 (by simp [lookup])
    obtain ⟨z, rfl⟩ := conforms_field_bool hc (f := "sealed") (v := v5) (by simp [lookup]) rfl
    cases (rfl : M.fieldTy "reviews" = some (.map "role" (.enum "verdict"))).symm.trans ht3
    cases (rfl : M.fieldTy "reviewed" = some (.set "role")).symm.trans ht4
    obtain ⟨is, rfl, hlen, hlt⟩ := conforms_map_enum (rfl : M.enumSize "role" = some 2)
      (rfl : M.enumSize "verdict" = some 3) c3
    obtain ⟨bs, rfl, hbl⟩ := conforms_set (rfl : M.enumSize "role" = some 2) c4
    match is, bs, hlen, hbl with
    | [i, j], [x, y], _, _ =>
      exact ⟨ph, ep, i, j, x, y, z, rfl, hph, hep, hlt i (by simp), hlt j (by simp)⟩

structure Props (ph ep i j : Nat) (x y z : Bool) : Prop where
  claimedEpoch : ph ≠ 0 → 0 < ep
  sealedDone : z = true ↔ ph = 2
  donePassed : ph = 2 → i = 1 ∧ j = 1
  pmqaReviewed : i ≠ 0 → x = true
  securityReviewed : j ≠ 0 → y = true

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ ph ep i j x y z, s = mk ph ep i j x y z → Props ph ep i j x y z

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = claimEvent ∨ ev = reviewEvent ∨ ev = releaseEvent ∨ ev = finishEvent ∨ ev = bumpEvent := by
  simpa [exampleMachine] using h

theorem init : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, ?_⟩
  intro ph ep i j x y z h
  obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := mk_inj (h.symm.trans (rfl : initial M p = mk 0 0 0 0 false false false)).symm
  props_close

local macro "eval_simp" " at " h:ident : tactic =>
  `(tactic| simp [eval, evalCmp, evalAssigns, iteBind, natAdd, mapGet, mapPut, setWith, boolAnd, lookup, mk,
      indexOf, enumV, natV, boolV, Ty.conforms, STy.conforms, Machine.enumSize, Machine.ctorsOf,
      Machine.fieldTy, Machine.findField, List.set, M, exampleMachine,
      claimEvent, reviewEvent, releaseEvent, finishEvent, bumpEvent] at $h:ident)

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨ph, ep, i, j, x, y, z, rfl, hph, hep, hi, hj⟩ := shape hc
  obtain ⟨P1, P2, P3, P4, P5⟩ := hp ph ep i j x y z rfl
  obtain ⟨ev, args, us, hev, hargs, hg, hus, rfl⟩ := step_accepted h
  intro ph' ep' i' j' x' y' z' heq
  have hmem := lookup_map_mem hev
  clear h hp hc hev
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl
  · obtain ⟨-, rfl⟩ := bindArgs_nil hargs
    eval_simp at hg; subst hg; eval_simp at hus; obtain ⟨-, rfl⟩ := hus
    simp [applyUpdates, mk, lookup, enumV, natV, boolV] at heq
    obtain ⟨rfl, rfl, ⟨rfl, rfl⟩, ⟨rfl, rfl⟩, rfl⟩ := heq
    props_close
  · obtain ⟨v1, vs1, a1, -, c1, h1, rfl⟩ := bindArgs_cons hargs
    obtain ⟨v2, vs2, a2, rfl, c2, h2, rfl⟩ := bindArgs_cons h1
    obtain ⟨-, rfl⟩ := bindArgs_nil h2
    obtain ⟨r, rfl, hr⟩ := conforms_enum (rfl : M.enumSize "role" = some 2) c1
    obtain ⟨b, rfl⟩ := conforms_bool c2
    eval_simp at hg; subst hg
    cases b <;> (match r, hr with
      | 0, _ =>
        eval_simp at hus; obtain ⟨-, rfl⟩ := hus
        simp [applyUpdates, mk, lookup, enumV, natV, boolV] at heq
        obtain ⟨rfl, rfl, ⟨rfl, rfl⟩, ⟨rfl, rfl⟩, rfl⟩ := heq
        props_close
      | 1, _ =>
        eval_simp at hus; obtain ⟨-, rfl⟩ := hus
        simp [applyUpdates, mk, lookup, enumV, natV, boolV] at heq
        obtain ⟨rfl, rfl, ⟨rfl, rfl⟩, ⟨rfl, rfl⟩, rfl⟩ := heq
        props_close
      | _ + 2, h => simp at h; omega)
  · obtain ⟨-, rfl⟩ := bindArgs_nil hargs
    eval_simp at hg; subst hg; eval_simp at hus; obtain ⟨-, rfl⟩ := hus
    simp [applyUpdates, mk, lookup, enumV, natV, boolV] at heq
    obtain ⟨rfl, rfl, ⟨rfl, rfl⟩, ⟨rfl, rfl⟩, rfl⟩ := heq
    props_close
  · obtain ⟨-, rfl⟩ := bindArgs_nil hargs
    eval_simp at hg; obtain ⟨rfl, rfl, rfl⟩ := hg; eval_simp at hus; obtain ⟨-, rfl⟩ := hus
    simp [applyUpdates, mk, lookup, enumV, natV, boolV] at heq
    obtain ⟨rfl, rfl, ⟨rfl, rfl⟩, ⟨rfl, rfl⟩, rfl⟩ := heq
    props_close
  · obtain ⟨v1, vs1, a1, -, c1, h1, rfl⟩ := bindArgs_cons hargs
    obtain ⟨-, rfl⟩ := bindArgs_nil h1
    obtain ⟨n, rfl, hn⟩ := conforms_nat c1
    eval_simp at hg; obtain ⟨rfl, -, -⟩ := hg; eval_simp at hus; obtain ⟨-, rfl⟩ := hus
    simp [applyUpdates, mk, lookup, enumV, natV, boolV] at heq
    obtain ⟨rfl, rfl, ⟨rfl, rfl⟩, ⟨rfl, rfl⟩, rfl⟩ := heq
    props_close

def cert : SafetyCert M where
  Inv := Inv
  init := fun _ => init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem reachable_sealed_passed {p : Params} {ph ep i j : Nat} {x y : Bool}
    (h : Reachable M p (mk ph ep i j x y true)) : ph = 2 ∧ i = 1 ∧ j = 1 := by
  have P := (reachable_inv h).2 ph ep i j x y true rfl
  have hd := P.sealedDone.mp rfl
  exact ⟨hd, P.donePassed hd⟩
