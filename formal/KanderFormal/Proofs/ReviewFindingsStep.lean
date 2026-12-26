import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ReviewFindings

namespace KanderFormal.Proofs.ReviewFindings

open KanderFormal KanderFormal.Machines.ReviewFindings KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := reviewFindingsMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Fd where
  opened : Bool
  schema : Nat
  structured : Bool
  fenced : Bool
  interp : Bool
  legacy : Bool
  assigned : Bool
  closed : Bool

def enc (x : Fd) : State :=
  [("opened", boolV x.opened), ("schema", enumV x.schema), ("structured", boolV x.structured),
    ("fenced", boolV x.fenced), ("interp", boolV x.interp), ("legacy", boolV x.legacy),
    ("assigned", boolV x.assigned), ("closed", boolV x.closed)]

theorem enc_inj {x y : Fd} (h : enc x = enc y) : x = y := by prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.schema < 3 := by prove_shape

theorem step_open (p : Params) (x : Fd) (sc : Nat) (st fe co : Bool) :
    step M p (enc x) ⟨"open", [enumV sc, boolV st, boolV fe, boolV co]⟩ =
      if sc < 3 ∧ x.opened = false ∧ co = true ∧ (st = false ∨ fe = true) then
        some (enc { x with opened := true, schema := sc, structured := st, fenced := fe }) else none := by
  kander_step_simp [enc]
  ite_close

theorem step_close (p : Params) (x : Fd) :
    step M p (enc x) ⟨"close", []⟩ =
      if x.opened = true ∧ x.closed = false then some (enc { x with closed := true }) else none := by
  kander_step_simp [enc]

theorem step_interpret (p : Params) (x : Fd) (v s l : Bool) :
    step M p (enc x) ⟨"interpret", [boolV v, boolV s, boolV l]⟩ =
      if x.opened = true ∧ x.schema = 2 ∧ v = true ∧
          (x.interp = true ∧ s = true ∧ l = true ∨
            x.interp = false ∧ x.closed = false ∧ x.structured = false ∧ l = true) then
        some (enc { x with interp := true }) else none := by
  kander_step_simp [enc]

theorem step_mapLegacy (p : Params) (x : Fd) (v s l : Bool) :
    step M p (enc x) ⟨"mapLegacy", [boolV v, boolV s, boolV l]⟩ =
      if x.opened = true ∧ x.closed = false ∧ x.schema = 0 ∧ v = true ∧ x.fenced = false ∧ l = true ∧
          (x.legacy = false ∨ s = true) then
        some (enc { x with legacy := true }) else none := by
  kander_step_simp [enc]

theorem step_assign (p : Params) (x : Fd) (pv l c m ac o s : Bool) :
    step M p (enc x) ⟨"assign", [boolV pv, boolV l, boolV c, boolV m, boolV ac, boolV o, boolV s]⟩ =
      if x.opened = true ∧ x.closed = false ∧
          (x.schema = 2 ∧ (x.interp = true ∨ x.structured = true) ∨
            x.schema = 1 ∧ x.structured = true ∨ x.schema = 0 ∧ (x.structured = true ∨ x.legacy = true)) ∧
          pv = true ∧ l = true ∧ c = true ∧ m = true ∧ ac = true ∧ o = true ∧ (x.assigned = false ∨ s = true) then
        some (enc { x with assigned := true }) else none := by
  kander_step_simp [enc]
  ite_close

end KanderFormal.Proofs.ReviewFindings
