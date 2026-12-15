import KanderFormal.Proofs.IssueResultInv

namespace KanderFormal.Proofs.IssueResult

open KanderFormal KanderFormal.Machines.IssueResult KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem update_spec (p : Params) (x : Rq) (pr : Bool) (ns : Nat) (is : Bool) (nfn : Nat) (pf : Bool) (ndn : Nat) :
    step M p (enc x) ⟨"update", [boolV pr, enumV ns, boolV is, natV nfn, boolV pf, natV ndn]⟩ ≠ none ↔
      ns < 6 ∧ nfn ≤ p "maxN" ∧ ndn ≤ p "maxN" ∧ pr = true ∧
        (x.st = 4 ∨ ((x.st = 1 ∨ ns = x.st) ∧ is = true)) ∧ x.nf ≤ nfn ∧ pf = true ∧ x.nd ≤ ndn := by
  rw [step_update, ite_ne_none_iff]

theorem update_keeps (p : Params) (x : Rq) (pr : Bool) (ns : Nat) (is : Bool) (nfn : Nat) (pf : Bool) (ndn : Nat)
    {s' : State}
    (h : step M p (enc x) ⟨"update", [boolV pr, enumV ns, boolV is, natV nfn, boolV pf, natV ndn]⟩ = some s') :
    s' = enc x := by
  rw [step_update] at h; exact (ite_some_enc h).2

theorem update_append_only (p : Params) (x : Rq) (pr : Bool) (ns : Nat) (is : Bool) (nfn : Nat) (pf : Bool)
    (ndn : Nat)
    (h : step M p (enc x) ⟨"update", [boolV pr, enumV ns, boolV is, natV nfn, boolV pf, natV ndn]⟩ ≠ none) :
    pr = true ∧ x.nf ≤ nfn ∧ pf = true ∧ x.nd ≤ ndn :=
  let ⟨_, _, _, h4, _, h6, h7, h8⟩ := (update_spec p x pr ns is nfn pf ndn).mp h
  ⟨h4, h6, h7, h8⟩

theorem update_published_frozen (p : Params) (x : Rq) (pr : Bool) (ns : Nat) (is : Bool) (nfn : Nat) (pf : Bool)
    (ndn : Nat) (hx : x.st = 2 ∨ x.st = 3)
    (h : step M p (enc x) ⟨"update", [boolV pr, enumV ns, boolV is, natV nfn, boolV pf, natV ndn]⟩ ≠ none) :
    ns = x.st ∧ is = true := by
  obtain ⟨-, -, -, -, h5, -⟩ := (update_spec p x pr ns is nfn pf ndn).mp h
  rcases h5 with h5 | ⟨h5 | h5, h6⟩ <;> first | omega | exact ⟨h5, h6⟩

theorem update_uncertain_any (p : Params) (x : Rq) (pr : Bool) (ns : Nat) (nfn : Nat) (ndn : Nat) (hx : x.st = 1)
    (hns : ns < 6) (hf : nfn ≤ p "maxN") (hd : ndn ≤ p "maxN") (hp : pr = true) (hnf : x.nf ≤ nfn)
    (hnd : x.nd ≤ ndn) :
    step M p (enc x) ⟨"update", [boolV pr, enumV ns, boolV true, natV nfn, boolV true, natV ndn]⟩ ≠ none := by
  rw [update_spec]; exact ⟨hns, hf, hd, hp, .inr ⟨.inl hx, rfl⟩, hnf, rfl, hnd⟩

theorem update_rejected_spec (p : Params) (x : Rq) (pr : Bool) (ns : Nat) (is : Bool) (nfn : Nat) (pf : Bool)
    (ndn : Nat) (hx : x.st = 4) :
    step M p (enc x) ⟨"update", [boolV pr, enumV ns, boolV is, natV nfn, boolV pf, natV ndn]⟩ ≠ none ↔
      ns < 6 ∧ nfn ≤ p "maxN" ∧ ndn ≤ p "maxN" ∧ pr = true ∧ x.nf ≤ nfn ∧ pf = true ∧ x.nd ≤ ndn := by
  rw [update_spec]; simp [hx]

theorem update_refused_removed (p : Params) (x : Rq) (ns : Nat) (is : Bool) (nfn : Nat) (pf : Bool) (ndn : Nat) :
    step M p (enc x) ⟨"update", [boolV false, enumV ns, boolV is, natV nfn, boolV pf, natV ndn]⟩ = none := by
  rw [step_update]; simp

theorem update_refused_failures (p : Params) (x : Rq) (pr : Bool) (ns : Nat) (is : Bool) (nfn : Nat) (ndn : Nat)
    (hn : nfn < x.nf) :
    step M p (enc x) ⟨"update", [boolV pr, enumV ns, boolV is, natV nfn, boolV true, natV ndn]⟩ = none := by
  rw [step_update]; apply ite_none; intro c; have := c.2.2.2.2.2.1; omega

theorem update_refused_prefix (p : Params) (x : Rq) (pr : Bool) (ns : Nat) (is : Bool) (nfn : Nat) (ndn : Nat) :
    step M p (enc x) ⟨"update", [boolV pr, enumV ns, boolV is, natV nfn, boolV false, natV ndn]⟩ = none := by
  rw [step_update]; simp

theorem update_refused_decisions (p : Params) (x : Rq) (pr : Bool) (ns : Nat) (is : Bool) (nfn : Nat) (pf : Bool)
    (ndn : Nat) (hn : ndn < x.nd) :
    step M p (enc x) ⟨"update", [boolV pr, enumV ns, boolV is, natV nfn, boolV pf, natV ndn]⟩ = none := by
  rw [step_update]; apply ite_none; intro c; have := c.2.2.2.2.2.2.2; omega

theorem update_refused_regress (p : Params) (x : Rq) (pr : Bool) (ns : Nat) (nfn : Nat) (pf : Bool) (ndn : Nat)
    (hx : x.st = 2 ∨ x.st = 3) (hn : ns ≠ x.st) (is : Bool) :
    step M p (enc x) ⟨"update", [boolV pr, enumV ns, boolV is, natV nfn, boolV pf, natV ndn]⟩ = none := by
  rw [step_update]; apply ite_none; intro c; rcases c.2.2.2.2.1 with c5 | ⟨c5, -⟩ <;> omega

theorem update_refused_identity (p : Params) (x : Rq) (pr : Bool) (ns : Nat) (nfn : Nat) (pf : Bool) (ndn : Nat)
    (hx : x.st ≠ 4) :
    step M p (enc x) ⟨"update", [boolV pr, enumV ns, boolV false, natV nfn, boolV pf, natV ndn]⟩ = none := by
  rw [step_update]; apply ite_none; intro c; rcases c.2.2.2.2.1 with c5 | ⟨-, c5⟩ <;> simp_all

theorem work_spec (p : Params) (x : Rq) (ns : Nat) (id cs ws vo : Bool) :
    step M p (enc x) ⟨"work", [enumV ns, boolV id, boolV cs, boolV ws, boolV vo]⟩ ≠ none ↔
      ns < 6 ∧ ((x.st = 4 ∧ id = true) ∨ ((x.st = 1 ∨ x.st = 2 ∨ x.st = 3) ∧ cs = true) ∨
        ((x.st = 0 ∨ x.st = 4) ∧ (ns = 1 ∨ ns = 3) ∧ x.unc = 0 ∧ ws = true ∧ vo = true)) := by
  rw [step_work, ite_ne_none_iff]

theorem work_keeps (p : Params) (x : Rq) (ns : Nat) (id cs ws vo : Bool) {s' : State}
    (h : step M p (enc x) ⟨"work", [enumV ns, boolV id, boolV cs, boolV ws, boolV vo]⟩ = some s') :
    s' = enc x := by
  rw [step_work] at h; exact (ite_some_enc h).2

theorem work_new_record (p : Params) (x : Rq) (ns : Nat) (id cs ws vo : Bool) (hx : x.st = 0 ∨ x.st = 4)
    (hid : ¬(x.st = 4 ∧ id = true))
    (h : step M p (enc x) ⟨"work", [enumV ns, boolV id, boolV cs, boolV ws, boolV vo]⟩ ≠ none) :
    (ns = 1 ∨ ns = 3) ∧ x.unc = 0 ∧ ws = true ∧ vo = true := by
  obtain ⟨-, h2⟩ := (work_spec p x ns id cs ws vo).mp h
  rcases h2 with h2 | ⟨h2, -⟩ | h2
  · exact absurd h2 hid
  · omega
  · exact h2.2

theorem work_rejected_only (p : Params) (x : Rq) (ns : Nat) (id cs ws vo : Bool) (hx : x.st = 4)
    (h : step M p (enc x) ⟨"work", [enumV ns, boolV id, boolV cs, boolV ws, boolV vo]⟩ ≠ none) :
    id = true ∨ ((ns = 1 ∨ ns = 3) ∧ x.unc = 0 ∧ ws = true ∧ vo = true) := by
  obtain ⟨-, h2⟩ := (work_spec p x ns id cs ws vo).mp h
  rcases h2 with ⟨-, h2⟩ | ⟨h2, -⟩ | h2
  · exact .inl h2
  · omega
  · exact .inr h2.2

theorem work_kept (p : Params) (x : Rq) (ns : Nat) (id cs ws vo : Bool) (hx : x.st = 1 ∨ x.st = 2 ∨ x.st = 3)
    (h : step M p (enc x) ⟨"work", [enumV ns, boolV id, boolV cs, boolV ws, boolV vo]⟩ ≠ none) : cs = true := by
  obtain ⟨-, h2⟩ := (work_spec p x ns id cs ws vo).mp h
  rcases h2 with ⟨h2, -⟩ | ⟨-, h2⟩ | h2 <;> first | omega | exact h2

theorem work_refused_other_uncertain (p : Params) (x : Rq) (ns : Nat) (id cs ws vo : Bool) (hx : x.st = 0 ∨ x.st = 4)
    (hu : x.unc ≠ 0) (hid : id = false ∨ x.st = 0) :
    step M p (enc x) ⟨"work", [enumV ns, boolV id, boolV cs, boolV ws, boolV vo]⟩ = none := by
  rw [step_work]; apply ite_none; intro ⟨_, c2⟩
  rcases c2 with ⟨_, _⟩ | ⟨_, _⟩ | ⟨-, -, c4, -⟩
  · rcases hid with hid | hid <;> simp_all
  · omega
  · exact hu c4

theorem work_refused_status (p : Params) (x : Rq) (ns : Nat) (id cs ws vo : Bool) (hx : x.st = 0 ∨ x.st = 4)
    (hs : ns ≠ 1 ∧ ns ≠ 3) (hid : id = false ∨ x.st = 0) :
    step M p (enc x) ⟨"work", [enumV ns, boolV id, boolV cs, boolV ws, boolV vo]⟩ = none := by
  rw [step_work]; apply ite_none; intro ⟨_, c2⟩
  rcases c2 with ⟨_, _⟩ | ⟨_, _⟩ | ⟨-, _, -⟩
  · rcases hid with hid | hid <;> simp_all
  · omega
  · omega

theorem work_refused_work (p : Params) (x : Rq) (ns : Nat) (id cs vo : Bool) (hx : x.st = 0 ∨ x.st = 4)
    (hid : id = false ∨ x.st = 0) :
    step M p (enc x) ⟨"work", [enumV ns, boolV id, boolV cs, boolV false, boolV vo]⟩ = none ∧
    step M p (enc x) ⟨"work", [enumV ns, boolV id, boolV cs, boolV true, boolV false]⟩ = none := by
  refine ⟨?_, ?_⟩ <;> (rw [step_work]; apply ite_none; intro ⟨_, c2⟩; grind)

theorem idKeep_spec (p : Params) (x : Rq) (same : Bool) :
    step M p (enc x) ⟨"idKeep", [boolV same]⟩ ≠ none ↔ (x.iid = false ∨ same = true) := by
  rw [step_idKeep, ite_ne_none_iff]

theorem idKeep_refused (p : Params) (x : Rq) (h : x.iid = true) :
    step M p (enc x) ⟨"idKeep", [boolV false]⟩ = none := by
  rw [step_idKeep]; simp [h]

theorem valid_spec (p : Params) (x : Rq) (vs : Nat) (ap cp oo nf nm : Bool) :
    step M p (enc x) ⟨"valid", [enumV vs, boolV ap, boolV cp, boolV oo, boolV nf, boolV nm]⟩ ≠ none ↔
      vs < 6 ∧ (vs = 1 ∨ vs = 2 ∨ vs = 3 ∨ vs = 4) ∧ ap = true ∧ ((vs ≠ 2 ∧ vs ≠ 3) ∨ cp = true) ∧ oo = true ∧
        (nf = false ∨ nm = true) := by
  rw [step_valid, ite_ne_none_iff]

theorem valid_refused (p : Params) (x : Rq) (vs : Nat) (ap cp oo nf nm : Bool) :
    ((vs = 0 ∨ vs = 5) →
      step M p (enc x) ⟨"valid", [enumV vs, boolV ap, boolV cp, boolV oo, boolV nf, boolV nm]⟩ = none) ∧
    (ap = false →
      step M p (enc x) ⟨"valid", [enumV vs, boolV ap, boolV cp, boolV oo, boolV nf, boolV nm]⟩ = none) ∧
    ((vs = 2 ∨ vs = 3) → cp = false →
      step M p (enc x) ⟨"valid", [enumV vs, boolV ap, boolV cp, boolV oo, boolV nf, boolV nm]⟩ = none) ∧
    (oo = false →
      step M p (enc x) ⟨"valid", [enumV vs, boolV ap, boolV cp, boolV oo, boolV nf, boolV nm]⟩ = none) ∧
    (nf = true → nm = false →
      step M p (enc x) ⟨"valid", [enumV vs, boolV ap, boolV cp, boolV oo, boolV nf, boolV nm]⟩ = none) := by
  refine ⟨fun h => ?_, fun h => ?_, fun h1 h2 => ?_, fun h => ?_, fun h1 h2 => ?_⟩ <;>
    (rw [step_valid]; apply ite_none; intro ⟨_, c2, c3, c4, c5, c6⟩; simp_all <;> omega)

theorem issueNeeded_spec (p : Params) (x : Rq) (hr ip : Bool) :
    step M p (enc x) ⟨"issueNeeded", [boolV hr, boolV ip]⟩ ≠ none ↔ (hr = false ∨ ip = true) := by
  rw [step_issueNeeded, ite_ne_none_iff]

theorem apply_refused_uncertain (p : Params) (x : Rq) (hcw : x.cw ≤ p "maxId") (hu : x.unc ≠ 0) :
    (∀ nf nm dp bo nb nk ns, step M p (enc x) ⟨"intent", [boolV nf, boolV nm, boolV dp, boolV bo, natV nb, natV nk,
      boolV ns]⟩ = none) ∧
    (∀ nf nm fo nb nc nk ns, step M p (enc x) ⟨"equivalent", [boolV nf, boolV nm, boolV fo, natV nb, natV nc,
      natV nk, boolV ns]⟩ = none) ∧
    step M p (enc x) ⟨"reassess", []⟩ = none :=
  ⟨fun _ _ _ _ _ _ _ => by rw [step_intent p x hcw]; apply ite_none; intro c; exact hu c.2.2.2.2.1,
   fun _ _ _ _ _ _ _ => by rw [step_equivalent p x hcw]; apply ite_none; intro c; exact hu c.2.2.2.2.1,
   by rw [step_reassess p x hcw]; apply ite_none; intro c; exact hu c.1⟩

theorem apply_refused_uncertain_record {p : Params} {x : Rq} (hr : Reachable M p (enc x)) (hs : x.st = 1) :
    (∀ nf nm dp bo nb nk ns, step M p (enc x) ⟨"intent", [boolV nf, boolV nm, boolV dp, boolV bo, natV nb, natV nk,
      boolV ns]⟩ = none) ∧
    (∀ nf nm fo nb nc nk ns, step M p (enc x) ⟨"equivalent", [boolV nf, boolV nm, boolV fo, natV nb, natV nc,
      natV nk, boolV ns]⟩ = none) ∧
    step M p (enc x) ⟨"reassess", []⟩ = none :=
  apply_refused_uncertain p x (bounds (reachable_inv hr)).2.2.2.2.2.2.2.2.1
    (by have := reachable_uncertain_counted hr hs; omega)

theorem reassess_spec (p : Params) (x : Rq) (hcw : x.cw ≤ p "maxId") :
    step M p (enc x) ⟨"reassess", []⟩ ≠ none ↔ x.unc = 0 ∧ (x.st = 2 ∨ x.st = 3) := by
  rw [step_reassess p x hcw, ite_ne_none_iff]

theorem intent_spec (p : Params) (x : Rq) (hcw : x.cw ≤ p "maxId") (nf nm dp bo : Bool) (nb nk : Nat) (ns : Bool) :
    step M p (enc x) ⟨"intent", [boolV nf, boolV nm, boolV dp, boolV bo, natV nb, natV nk, boolV ns]⟩ ≠ none ↔
      nb ≤ p "maxId" ∧ nk ≤ p "maxId" ∧ x.unc + 1 ≤ p "maxN" ∧ x.iid = true ∧ x.unc = 0 ∧
        (x.st = 0 ∨ x.st = 4) ∧ dp = false ∧ bo = true ∧ (nf = false ∨ nm = true) ∧ nb ≠ 0 ∧ ns = true := by
  rw [step_intent p x hcw, ite_ne_none_iff]

theorem intent_result (p : Params) (x : Rq) (hcw : x.cw ≤ p "maxId") (nf nm dp bo : Bool) (nb nk : Nat) (ns : Bool)
    {s' : State}
    (h : step M p (enc x) ⟨"intent", [boolV nf, boolV nm, boolV dp, boolV bo, natV nb, natV nk, boolV ns]⟩ =
      some s') :
    s' = enc { x with st := 1, unc := x.unc + 1, full := nf, met := nm, cpos := false, nd := 0, bod := nb, cid := 0, chk := nk, wk := x.cw, sound := true } := by
  rw [step_intent p x hcw] at h; exact (ite_some_enc h).2

theorem intent_refused (p : Params) (x : Rq) (hcw : x.cw ≤ p "maxId") (nf nm : Bool) (nb nk : Nat) (ns : Bool) :
    (∀ bo, step M p (enc x) ⟨"intent", [boolV nf, boolV nm, boolV true, boolV bo, natV nb, natV nk, boolV ns]⟩ =
      none) ∧
    (∀ dp, step M p (enc x) ⟨"intent", [boolV nf, boolV nm, boolV dp, boolV false, natV nb, natV nk, boolV ns]⟩ =
      none) ∧
    (x.st = 1 ∨ x.st = 2 ∨ x.st = 3 → ∀ dp bo,
      step M p (enc x) ⟨"intent", [boolV nf, boolV nm, boolV dp, boolV bo, natV nb, natV nk, boolV ns]⟩ = none) :=
  ⟨fun _ => by rw [step_intent p x hcw]; simp,
   fun _ => by rw [step_intent p x hcw]; simp,
   fun hs _ _ => by rw [step_intent p x hcw]; apply ite_none; intro c; have := c.2.2.2.2.2.1; omega⟩

theorem equivalent_spec (p : Params) (x : Rq) (hcw : x.cw ≤ p "maxId") (nf nm fo : Bool) (nb nc nk : Nat)
    (ns : Bool) :
    step M p (enc x) ⟨"equivalent", [boolV nf, boolV nm, boolV fo, natV nb, natV nc, natV nk, boolV ns]⟩ ≠ none ↔
      nb ≤ p "maxId" ∧ nc ≤ p "maxId" ∧ nk ≤ p "maxId" ∧ x.iid = true ∧ x.unc = 0 ∧ (x.st = 0 ∨ x.st = 4) ∧
        fo = true ∧ (nf = false ∨ nm = true) ∧ nb ≠ 0 ∧ nc ≠ 0 ∧ ns = true := by
  rw [step_equivalent p x hcw, ite_ne_none_iff]

theorem equivalent_result (p : Params) (x : Rq) (hcw : x.cw ≤ p "maxId") (nf nm fo : Bool) (nb nc nk : Nat)
    (ns : Bool) {s' : State}
    (h : step M p (enc x) ⟨"equivalent", [boolV nf, boolV nm, boolV fo, natV nb, natV nc, natV nk, boolV ns]⟩ =
      some s') :
    s' = enc { x with st := 3, cpos := true, full := nf, met := nm, nd := 0, bod := nb, cid := nc, chk := nk, wk := x.cw, sound := true } := by
  rw [step_equivalent p x hcw] at h; exact (ite_some_enc h).2

theorem publish_spec (p : Params) (x : Rq) (hb : x.unc ≤ p "maxN") (ok : Bool) (nc : Nat) :
    step M p (enc x) ⟨"publish", [boolV ok, natV nc]⟩ ≠ none ↔
      nc ≤ p "maxId" ∧ x.st = 1 ∧ ok = true ∧ nc ≠ 0 ∧ 1 ≤ x.unc := by
  rw [step_publish p x hb, ite_ne_none_iff]

theorem publish_result (p : Params) (x : Rq) (hb : x.unc ≤ p "maxN") (ok : Bool) (nc : Nat) {s' : State}
    (h : step M p (enc x) ⟨"publish", [boolV ok, natV nc]⟩ = some s') :
    s' = enc { x with st := 2, cpos := true, unc := x.unc - 1, cid := nc } := by
  rw [step_publish p x hb] at h; exact (ite_some_enc h).2

theorem reject_spec (p : Params) (x : Rq) (hb : x.unc ≤ p "maxN") (hfh : x.fh ≤ p "maxId") (nh : Nat) :
    step M p (enc x) ⟨"reject", [natV nh]⟩ ≠ none ↔
      nh ≤ p "maxId" ∧ x.nf + 1 ≤ p "maxN" ∧ x.st = 1 ∧ nh ≠ 0 ∧ 1 ≤ x.unc := by
  rw [step_reject p x hb hfh, ite_ne_none_iff]

theorem reject_result (p : Params) (x : Rq) (hb : x.unc ≤ p "maxN") (hfh : x.fh ≤ p "maxId") (nh : Nat)
    {s' : State} (h : step M p (enc x) ⟨"reject", [natV nh]⟩ = some s') :
    s' = enc { x with st := 4, unc := x.unc - 1, nf := x.nf + 1, fp := x.fh, fh := nh } := by
  rw [step_reject p x hb hfh] at h; exact (ite_some_enc h).2

theorem decide_spec (p : Params) (x : Rq) (dg cl : Bool) (sc : Nat) (fk : Bool) :
    step M p (enc x) ⟨"decide", [boolV dg, boolV cl, enumV sc, boolV fk]⟩ ≠ none ↔
      sc < 5 ∧ x.nd + 1 ≤ p "maxN" ∧ (x.st = 2 ∨ x.st = 3) ∧ dg = true ∧ x.full = true ∧ cl = false ∧ sc = 0 ∧
        fk = true := by
  rw [step_decide, ite_ne_none_iff]

theorem decide_result (p : Params) (x : Rq) (dg cl : Bool) (sc : Nat) (fk : Bool) {s' : State}
    (h : step M p (enc x) ⟨"decide", [boolV dg, boolV cl, enumV sc, boolV fk]⟩ = some s') :
    s' = enc { x with nd := x.nd + 1 } := by
  rw [step_decide] at h; exact (ite_some_enc h).2

theorem decide_refused (p : Params) (x : Rq) (dg cl : Bool) (sc : Nat) (fk : Bool) :
    ((x.st ≠ 2 ∧ x.st ≠ 3) →
      step M p (enc x) ⟨"decide", [boolV dg, boolV cl, enumV sc, boolV fk]⟩ = none) ∧
    (dg = false → step M p (enc x) ⟨"decide", [boolV dg, boolV cl, enumV sc, boolV fk]⟩ = none) ∧
    (x.full = false → step M p (enc x) ⟨"decide", [boolV dg, boolV cl, enumV sc, boolV fk]⟩ = none) ∧
    (cl = true → step M p (enc x) ⟨"decide", [boolV dg, boolV cl, enumV sc, boolV fk]⟩ = none) ∧
    (sc ≠ 0 → step M p (enc x) ⟨"decide", [boolV dg, boolV cl, enumV sc, boolV fk]⟩ = none) ∧
    (fk = false → step M p (enc x) ⟨"decide", [boolV dg, boolV cl, enumV sc, boolV fk]⟩ = none) := by
  refine ⟨fun h => ?_, fun h => ?_, fun h => ?_, fun h => ?_, fun h => ?_, fun h => ?_⟩ <;>
    (rw [step_decide]; apply ite_none; intro ⟨_, _, c3, c4, c5, c6, c7, c8⟩; simp_all <;> omega)

theorem keep_spec (p : Params) (x : Rq) (dg cl : Bool) (sc : Nat) :
    step M p (enc x) ⟨"keep", [boolV dg, boolV cl, enumV sc]⟩ ≠ none ↔
      sc < 5 ∧ (x.st = 2 ∨ x.st = 3) ∧ dg = true ∧ x.full = true ∧ (cl = true ∨ sc = 4) := by
  rw [step_keep, ite_ne_none_iff]

theorem keep_keeps (p : Params) (x : Rq) (dg cl : Bool) (sc : Nat) {s' : State}
    (h : step M p (enc x) ⟨"keep", [boolV dg, boolV cl, enumV sc]⟩ = some s') : s' = enc x := by
  rw [step_keep] at h; exact (ite_some_enc h).2

theorem keep_decide_exclusive (p : Params) (x : Rq) (dg cl : Bool) (sc : Nat) (fk : Bool)
    (h1 : step M p (enc x) ⟨"keep", [boolV dg, boolV cl, enumV sc]⟩ ≠ none)
    (h2 : step M p (enc x) ⟨"decide", [boolV dg, boolV cl, enumV sc, boolV fk]⟩ ≠ none) : False := by
  obtain ⟨-, -, -, -, h5⟩ := (keep_spec p x dg cl sc).mp h1
  obtain ⟨-, -, -, -, -, h6, h7, -⟩ := (decide_spec p x dg cl sc fk).mp h2
  rcases h5 with h5 | h5 <;> simp_all

theorem failClose_spec (p : Params) (x : Rq) (hfh : x.fh ≤ p "maxId") (nh : Nat) :
    step M p (enc x) ⟨"failClose", [natV nh]⟩ ≠ none ↔
      nh ≤ p "maxId" ∧ x.nf + 1 ≤ p "maxN" ∧ (x.st = 2 ∨ x.st = 3) ∧ nh ≠ 0 := by
  rw [step_failClose p x hfh, ite_ne_none_iff]

theorem failClose_result (p : Params) (x : Rq) (hfh : x.fh ≤ p "maxId") (nh : Nat) {s' : State}
    (h : step M p (enc x) ⟨"failClose", [natV nh]⟩ = some s') :
    s' = enc { x with nf := x.nf + 1, fp := x.fh, fh := nh } := by
  rw [step_failClose p x hfh] at h; exact (ite_some_enc h).2

theorem reconcile_spec (p : Params) (x : Rq) (hb : x.unc ≤ p "maxN") (fo : Bool) (nc : Nat) :
    step M p (enc x) ⟨"reconcile", [boolV fo, natV nc]⟩ ≠ none ↔
      nc ≤ p "maxId" ∧ x.st = 1 ∧ fo = true ∧ nc ≠ 0 ∧ 1 ≤ x.unc := by
  rw [step_reconcile p x hb, ite_ne_none_iff]

theorem reconcile_result (p : Params) (x : Rq) (hb : x.unc ≤ p "maxN") (fo : Bool) (nc : Nat) {s' : State}
    (h : step M p (enc x) ⟨"reconcile", [boolV fo, natV nc]⟩ = some s') :
    s' = enc { x with st := 2, cpos := true, unc := x.unc - 1, cid := nc } := by
  rw [step_reconcile p x hb] at h; exact (ite_some_enc h).2

theorem reconcile_refused (p : Params) (x : Rq) (hb : x.unc ≤ p "maxN") (fo : Bool) (nc : Nat) (hs : x.st ≠ 1) :
    step M p (enc x) ⟨"reconcile", [boolV fo, natV nc]⟩ = none := by
  rw [step_reconcile p x hb]; apply ite_none; intro c; exact hs c.2.1

theorem read_spec (p : Params) (x : Rq) (ro sm : Bool) (nw : Nat) :
    step M p (enc x) ⟨"read", [boolV ro, boolV sm, natV nw]⟩ ≠ none ↔
      nw ≤ p "maxId" ∧ ro = true ∧ (x.iid = false ∨ sm = true) ∧ nw ≠ 0 := by
  rw [step_read, ite_ne_none_iff]

theorem read_result (p : Params) (x : Rq) (ro sm : Bool) (nw : Nat) {s' : State}
    (h : step M p (enc x) ⟨"read", [boolV ro, boolV sm, natV nw]⟩ = some s') :
    s' = enc { x with iid := true, cw := nw } := by
  rw [step_read] at h; exact (ite_some_enc h).2

theorem read_refused (p : Params) (x : Rq) (hi : x.iid = true) (ro : Bool) (nw : Nat) :
    step M p (enc x) ⟨"read", [boolV ro, boolV false, natV nw]⟩ = none := by
  rw [step_read]; simp [hi]

end KanderFormal.Proofs.IssueResult
