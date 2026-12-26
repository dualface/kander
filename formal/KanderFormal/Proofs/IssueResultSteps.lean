import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.IssueResult

namespace KanderFormal.Proofs.IssueResult

open KanderFormal KanderFormal.Machines.IssueResult KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := issueResultMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Rq where
  st : Nat
  unc : Nat
  iid : Bool
  full : Bool
  met : Bool
  cpos : Bool
  nf : Nat
  nd : Nat
  bod : Nat
  cid : Nat
  chk : Nat
  wk : Nat
  cw : Nat
  fh : Nat
  fp : Nat
  sound : Bool

def enc (x : Rq) : State :=
  [("st", enumV x.st), ("unc", natV x.unc), ("iid", boolV x.iid), ("full", boolV x.full), ("met", boolV x.met),
    ("cpos", boolV x.cpos), ("nf", natV x.nf), ("nd", natV x.nd), ("bod", natV x.bod), ("cid", natV x.cid),
    ("chk", natV x.chk), ("wk", natV x.wk), ("cw", natV x.cw), ("fh", natV x.fh), ("fp", natV x.fp),
    ("sound", boolV x.sound)]

theorem enc_inj {x y : Rq} (h : enc x = enc y) : x = y := by prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.st < 6 ∧ x.unc ≤ p "maxN" ∧ x.nf ≤ p "maxN" ∧ x.nd ≤ p "maxN" ∧ x.bod ≤ p "maxId" ∧
      x.cid ≤ p "maxId" ∧ x.chk ≤ p "maxId" ∧ x.wk ≤ p "maxId" ∧ x.cw ≤ p "maxId" ∧ x.fh ≤ p "maxId" ∧
      x.fp ≤ p "maxId" := by
  prove_shape

theorem step_read (p : Params) (x : Rq) (remoteOk same : Bool) (nw : Nat) :
    step M p (enc x) ⟨"read", [boolV remoteOk, boolV same, natV nw]⟩ =
      if nw ≤ p "maxId" ∧ remoteOk = true ∧ (x.iid = false ∨ same = true) ∧ nw ≠ 0 then
        some (enc { x with iid := true, cw := nw }) else none := by
  kander_step_simp [enc]; try ite_close

theorem step_reconcile (p : Params) (x : Rq) (hb : x.unc ≤ p "maxN") (found : Bool) (ncid : Nat) :
    step M p (enc x) ⟨"reconcile", [boolV found, natV ncid]⟩ =
      if ncid ≤ p "maxId" ∧ x.st = 1 ∧ found = true ∧ ncid ≠ 0 ∧ 1 ≤ x.unc then
        some (enc { x with st := 2, cpos := true, unc := x.unc - 1, cid := ncid }) else none := by
  have hb' : x.unc - 1 ≤ p "maxN" := by omega
  kander_step_simp [enc, hb']; try ite_close

theorem step_reassess (p : Params) (x : Rq) (hcw : x.cw ≤ p "maxId") :
    step M p (enc x) ⟨"reassess", []⟩ =
      if x.unc = 0 ∧ (x.st = 2 ∨ x.st = 3) then some (enc { x with wk := x.cw }) else none := by
  kander_step_simp [enc, hcw]; try ite_close

theorem step_intent (p : Params) (x : Rq) (hcw : x.cw ≤ p "maxId") (nfull nmet dup bodyOk : Bool) (nbod nchk : Nat)
    (nsound : Bool) :
    step M p (enc x) ⟨"intent", [boolV nfull, boolV nmet, boolV dup, boolV bodyOk, natV nbod, natV nchk,
        boolV nsound]⟩ =
      if nbod ≤ p "maxId" ∧ nchk ≤ p "maxId" ∧ x.unc + 1 ≤ p "maxN" ∧ x.iid = true ∧ x.unc = 0 ∧
          (x.st = 0 ∨ x.st = 4) ∧ dup = false ∧ bodyOk = true ∧ (nfull = false ∨ nmet = true) ∧ nbod ≠ 0 ∧
          nsound = true then
        some (enc { x with st := 1, unc := x.unc + 1, full := nfull, met := nmet, cpos := false, nd := 0, bod := nbod, cid := 0, chk := nchk, wk := x.cw, sound := true })
      else none := by
  kander_step_simp [enc, hcw]; try ite_close

theorem step_equivalent (p : Params) (x : Rq) (hcw : x.cw ≤ p "maxId") (nfull nmet found : Bool)
    (nbod ncid nchk : Nat) (nsound : Bool) :
    step M p (enc x) ⟨"equivalent", [boolV nfull, boolV nmet, boolV found, natV nbod, natV ncid, natV nchk,
        boolV nsound]⟩ =
      if nbod ≤ p "maxId" ∧ ncid ≤ p "maxId" ∧ nchk ≤ p "maxId" ∧ x.iid = true ∧ x.unc = 0 ∧
          (x.st = 0 ∨ x.st = 4) ∧ found = true ∧ (nfull = false ∨ nmet = true) ∧ nbod ≠ 0 ∧ ncid ≠ 0 ∧
          nsound = true then
        some (enc { x with st := 3, cpos := true, full := nfull, met := nmet, nd := 0, bod := nbod, cid := ncid, chk := nchk, wk := x.cw, sound := true })
      else none := by
  kander_step_simp [enc, hcw]; try ite_close

theorem step_publish (p : Params) (x : Rq) (hb : x.unc ≤ p "maxN") (ok : Bool) (ncid : Nat) :
    step M p (enc x) ⟨"publish", [boolV ok, natV ncid]⟩ =
      if ncid ≤ p "maxId" ∧ x.st = 1 ∧ ok = true ∧ ncid ≠ 0 ∧ 1 ≤ x.unc then
        some (enc { x with st := 2, cpos := true, unc := x.unc - 1, cid := ncid }) else none := by
  have hb' : x.unc - 1 ≤ p "maxN" := by omega
  kander_step_simp [enc, hb']; try ite_close

theorem step_reject (p : Params) (x : Rq) (hb : x.unc ≤ p "maxN") (hfh : x.fh ≤ p "maxId") (nfh : Nat) :
    step M p (enc x) ⟨"reject", [natV nfh]⟩ =
      if nfh ≤ p "maxId" ∧ x.nf + 1 ≤ p "maxN" ∧ x.st = 1 ∧ nfh ≠ 0 ∧ 1 ≤ x.unc then
        some (enc { x with st := 4, unc := x.unc - 1, nf := x.nf + 1, fp := x.fh, fh := nfh }) else none := by
  have hb' : x.unc - 1 ≤ p "maxN" := by omega
  kander_step_simp [enc, hb', hfh]; try ite_close

theorem step_decide (p : Params) (x : Rq) (digestOk closed : Bool) (scan : Nat) (fieldsOk : Bool) :
    step M p (enc x) ⟨"decide", [boolV digestOk, boolV closed, enumV scan, boolV fieldsOk]⟩ =
      if scan < 5 ∧ x.nd + 1 ≤ p "maxN" ∧ (x.st = 2 ∨ x.st = 3) ∧ digestOk = true ∧ x.full = true ∧
          closed = false ∧ scan = 0 ∧ fieldsOk = true then some (enc { x with nd := x.nd + 1 }) else none := by
  kander_step_simp [enc]; try ite_close

theorem step_keep (p : Params) (x : Rq) (digestOk closed : Bool) (scan : Nat) :
    step M p (enc x) ⟨"keep", [boolV digestOk, boolV closed, enumV scan]⟩ =
      if scan < 5 ∧ (x.st = 2 ∨ x.st = 3) ∧ digestOk = true ∧ x.full = true ∧ (closed = true ∨ scan = 4) then
        some (enc x) else none := by
  kander_step_simp [enc]; try ite_close

theorem step_failClose (p : Params) (x : Rq) (hfh : x.fh ≤ p "maxId") (nfh : Nat) :
    step M p (enc x) ⟨"failClose", [natV nfh]⟩ =
      if nfh ≤ p "maxId" ∧ x.nf + 1 ≤ p "maxN" ∧ (x.st = 2 ∨ x.st = 3) ∧ nfh ≠ 0 then
        some (enc { x with nf := x.nf + 1, fp := x.fh, fh := nfh }) else none := by
  kander_step_simp [enc, hfh]; try ite_close

theorem step_otherIntent (p : Params) (x : Rq) :
    step M p (enc x) ⟨"otherIntent", []⟩ =
      if x.unc + 1 ≤ p "maxN" ∧ x.unc = 0 then some (enc { x with unc := x.unc + 1 }) else none := by
  kander_step_simp [enc]; try ite_close

theorem step_otherSettle (p : Params) (x : Rq) (hb : x.unc ≤ p "maxN") :
    step M p (enc x) ⟨"otherSettle", []⟩ =
      if x.unc = 1 ∧ x.st ≠ 1 then some (enc { x with unc := x.unc - 1 }) else none := by
  have hb' : x.unc - 1 ≤ p "maxN" := by omega
  kander_step_simp [enc, hb']; try ite_close

theorem step_update (p : Params) (x : Rq) (present : Bool) (newSt : Nat) (identSame : Bool) (nfNew : Nat)
    (prefixF : Bool) (ndNew : Nat) :
    step M p (enc x) ⟨"update", [boolV present, enumV newSt, boolV identSame, natV nfNew, boolV prefixF,
        natV ndNew]⟩ =
      if newSt < 6 ∧ nfNew ≤ p "maxN" ∧ ndNew ≤ p "maxN" ∧ present = true ∧
          (x.st = 4 ∨ ((x.st = 1 ∨ newSt = x.st) ∧ identSame = true)) ∧ x.nf ≤ nfNew ∧ prefixF = true ∧
          x.nd ≤ ndNew then some (enc x) else none := by
  kander_step_simp [enc]; try ite_close

theorem step_work (p : Params) (x : Rq) (newSt : Nat) (identical checksSame workSame versionOk : Bool) :
    step M p (enc x) ⟨"work", [enumV newSt, boolV identical, boolV checksSame, boolV workSame, boolV versionOk]⟩ =
      if newSt < 6 ∧ ((x.st = 4 ∧ identical = true) ∨ ((x.st = 1 ∨ x.st = 2 ∨ x.st = 3) ∧ checksSame = true) ∨
          ((x.st = 0 ∨ x.st = 4) ∧ (newSt = 1 ∨ newSt = 3) ∧ x.unc = 0 ∧ workSame = true ∧ versionOk = true))
      then some (enc x) else none := by
  kander_step_simp [enc]; try ite_close

theorem step_idKeep (p : Params) (x : Rq) (same : Bool) :
    step M p (enc x) ⟨"idKeep", [boolV same]⟩ =
      if x.iid = false ∨ same = true then some (enc x) else none := by
  kander_step_simp [enc]; try ite_close

theorem step_valid (p : Params) (x : Rq) (vst : Nat) (actorPos commentPos outOk nfull nmet : Bool) :
    step M p (enc x) ⟨"valid", [enumV vst, boolV actorPos, boolV commentPos, boolV outOk, boolV nfull,
        boolV nmet]⟩ =
      if vst < 6 ∧ (vst = 1 ∨ vst = 2 ∨ vst = 3 ∨ vst = 4) ∧ actorPos = true ∧
          ((vst ≠ 2 ∧ vst ≠ 3) ∨ commentPos = true) ∧ outOk = true ∧ (nfull = false ∨ nmet = true)
      then some (enc x) else none := by
  kander_step_simp [enc]; try ite_close

theorem step_issueNeeded (p : Params) (x : Rq) (hasRecords idPos : Bool) :
    step M p (enc x) ⟨"issueNeeded", [boolV hasRecords, boolV idPos]⟩ =
      if hasRecords = false ∨ idPos = true then some (enc x) else none := by
  kander_step_simp [enc]; try ite_close

end KanderFormal.Proofs.IssueResult
