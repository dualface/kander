import KanderFormal.Proofs.ServerRequestCases

namespace KanderFormal.Proofs.ServerRequest

open KanderFormal KanderFormal.Machines.ServerRequest KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem create_spec (p : Params) (x : Rq) (he sd : Bool) (tg : Nat) (pr : Bool) (ir : Nat) :
    step M p (enc x) ⟨"create", [boolV he, boolV sd, natV tg, boolV pr, natV ir]⟩ ≠ none ↔
      tg ≤ p "maxGen" ∧ ir ≤ p "maxRev" ∧ 1 ≤ p "maxRev" ∧ x.st = 0 ∧
        he = true ∧ sd = true ∧ (pr = true ↔ ir ≠ 0) := by
  rw [step_create, ite_ne_none_iff]

theorem create_result (p : Params) (x : Rq) (he sd : Bool) (tg : Nat) (pr : Bool) (ir : Nat) {s' : State}
    (h : step M p (enc x) ⟨"create", [boolV he, boolV sd, natV tg, boolV pr, natV ir]⟩ =
      some s') : s' = enc ⟨1, 1, tg, pr, ir⟩ := by
  rw [step_create] at h
  exact (ite_some_enc h).2

theorem create_refused (p : Params) (x : Rq) (he sd : Bool) (tg : Nat) (pr : Bool) (ir : Nat) :
    (x.st ≠ 0 → step M p (enc x) ⟨"create", [boolV he, boolV sd, natV tg, boolV pr, natV ir]⟩ = none) ∧
    (he = false → step M p (enc x) ⟨"create", [boolV he, boolV sd, natV tg, boolV pr, natV ir]⟩ = none) ∧
    (sd = false → step M p (enc x) ⟨"create", [boolV he, boolV sd, natV tg, boolV pr, natV ir]⟩ = none) := by
  refine ⟨fun hn => ?_, fun hn => ?_, fun hn => ?_⟩ <;>
    (rw [step_create]; apply ite_none; intro ⟨_, _, _, c4, c5, c6, _⟩; simp_all)

theorem bind_spec (p : Params) (x : Rq) (tk : Bool) (ir ca : Nat) :
    step M p (enc x) ⟨"bind", [boolV tk, natV ir, natV ca]⟩ ≠ none ↔
      ir ≤ p "maxRev" ∧ ca ≤ p "maxRev" ∧ tk = true ∧ ir ≠ 0 ∧ ir = ca := by
  rw [step_bind, ite_ne_none_iff]

theorem bind_refused (p : Params) (x : Rq) (tk : Bool) (ir ca : Nat) :
    (tk = false → step M p (enc x) ⟨"bind", [boolV tk, natV ir, natV ca]⟩ = none) ∧
    (ir = 0 → step M p (enc x) ⟨"bind", [boolV tk, natV ir, natV ca]⟩ = none) ∧
    (ir ≠ ca → step M p (enc x) ⟨"bind", [boolV tk, natV ir, natV ca]⟩ = none) := by
  refine ⟨fun hn => ?_, fun hn => ?_, fun hn => ?_⟩ <;>
    (rw [step_bind]; apply ite_none; intro ⟨_, _, c3, c4, c5⟩; simp_all)

theorem flow {p : Params} {x y : Rq} {e : Event} {s' : State} (hs : x.st < 6)
    (h : step M p (enc x) e = some s') (hy : s' = enc y) :
    y.st = x.st ∨ (x.st = 0 ∧ y.st = 1) ∨ (x.st = 1 ∧ 2 ≤ y.st) ∨ (x.st = 2 ∧ 3 ≤ y.st) := by
  subst hy
  rcases accepted_cases h with ⟨tk, ir, ca, rfl⟩ | ⟨he, sd, tg, pr, ir, rfl⟩ |
    ⟨he, sd, tg, ca, sm, rfl⟩ | ⟨ho, cg, an, ex, sn, wi, ca, rfl⟩ | ⟨ho, cg, an, ex, sn, wi, ca, rfl⟩ |
    ⟨ng, rfl⟩ | ⟨un, ho, cg, wi, ca, ma, rfl⟩ | ⟨co, fo, im, cg, rfl⟩
  · unpack_step step_bind at h; exact .inl rfl
  · unpack_step step_create at h with hc; exact .inr (.inl ⟨hc.2.2.2.1, rfl⟩)
  · unpack_step step_recreate at h; exact .inl rfl
  · unpack_step step_answerSame at h; exact .inl rfl
  · unpack_step step_answer at h with hc
    obtain ⟨-, -, -, -, -, ⟨hA, -, hA3, -, hA5, -, -⟩, -, hset⟩ := hc
    dsimp only; omega
  · unpack_step step_supersede at h with hc; dsimp only; omega
  · unpack_step step_prepare at h with hc; dsimp only; omega
  · unpack_step step_complete at h with hc; dsimp only; omega

theorem settled_frozen {p : Params} {x : Rq} {e : Event} {s' : State} (hs : x.st < 6) (hx : 3 ≤ x.st)
    (h : step M p (enc x) e = some s') : s' = enc x := by
  rcases accepted_cases h with ⟨tk, ir, ca, rfl⟩ | ⟨he, sd, tg, pr, ir, rfl⟩ |
    ⟨he, sd, tg, ca, sm, rfl⟩ | ⟨ho, cg, an, ex, sn, wi, ca, rfl⟩ | ⟨ho, cg, an, ex, sn, wi, ca, rfl⟩ |
    ⟨ng, rfl⟩ | ⟨un, ho, cg, wi, ca, ma, rfl⟩ | ⟨co, fo, im, cg, rfl⟩
  · rw [step_bind] at h; exact (ite_some_enc h).2
  · rw [step_create] at h; have := (ite_some_enc h).1.2.2.2.1; omega
  · rw [step_recreate] at h; exact (ite_some_enc h).2
  · rw [step_answerSame] at h; exact (ite_some_enc h).2
  · rw [step_answer] at h
    obtain ⟨-, -, -, -, -, ⟨-, -, hA3, -, hA5, -, -⟩, -, hset⟩ := (ite_some_enc h).1
    omega
  · rw [step_supersede] at h; have := (ite_some_enc h).1.2.2.2; omega
  · rw [step_prepare] at h; have := (ite_some_enc h).1.2.2.2.2.2.2.2.1; omega
  · rw [step_complete] at h; have := (ite_some_enc h).1.2.2.2.2.2.2.1; omega

theorem answer_same_spec (p : Params) (x : Rq) (ho : Bool) (cg an ex : Nat) (sn wi : Bool) (ca : Nat) :
    step M p (enc x) ⟨"answerSame", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ ≠ none ↔
      cg ≤ p "maxGen" ∧ an < 6 ∧ ex ≤ p "maxRev" ∧ ca ≤ p "maxRev" ∧
        AnsChecks x ho cg an ex wi ca ∧ SameAns x an sn := by
  rw [step_answerSame, ite_ne_none_iff]

theorem answer_same_keeps (p : Params) (x : Rq) (ho : Bool) (cg an ex : Nat) (sn wi : Bool) (ca : Nat)
    {s' : State}
    (h : step M p (enc x) ⟨"answerSame", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi,
      natV ca]⟩ = some s') : s' = enc x := by
  rw [step_answerSame] at h
  exact (ite_some_enc h).2

theorem answer_same_accepted (p : Params) (x : Rq) (ho : Bool) (cg ex : Nat) (sn wi : Bool) (ca : Nat)
    (hcg : cg ≤ p "maxGen") (hex : ex ≤ p "maxRev") (hca : ca ≤ p "maxRev") (hx : 2 ≤ x.st ∧ x.st ≤ 4)
    (hho : ho = true) (hg : x.tgen = cg) (he : ex = 0 ∨ ex = x.rev) (hsn : sn = true) :
    step M p (enc x) ⟨"answerSame", [boolV ho, natV cg, enumV x.st, natV ex, boolV sn, boolV wi, natV ca]⟩ ≠
      none := by
  rw [answer_same_spec]
  exact ⟨hcg, by omega, hex, hca, ⟨by omega, hho, by omega, hg, by omega, he, .inl fun ⟨_, h1, _⟩ => by omega⟩,
    rfl, hsn⟩

theorem answer_spec (p : Params) (x : Rq) (ho : Bool) (cg an ex : Nat) (sn wi : Bool) (ca : Nat) :
    step M p (enc x) ⟨"answer", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ ≠ none ↔
      cg ≤ p "maxGen" ∧ an < 6 ∧ ex ≤ p "maxRev" ∧ ca ≤ p "maxRev" ∧ x.rev + 1 ≤ p "maxRev" ∧
        AnsChecks x ho cg an ex wi ca ∧ ¬SameAns x an sn ∧ ¬(x.st = 3 ∨ x.st = 4) := by
  rw [step_answer, ite_ne_none_iff]

theorem answer_result (p : Params) (x : Rq) (ho : Bool) (cg an ex : Nat) (sn wi : Bool) (ca : Nat) {s' : State}
    (h : step M p (enc x) ⟨"answer", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ =
      some s') : s' = enc { x with st := an, rev := x.rev + 1 } := by
  rw [step_answer] at h
  exact (ite_some_enc h).2

theorem settled_answer (p : Params) (x : Rq) (hx : x.st = 3 ∨ x.st = 4) (ho : Bool) (cg an ex : Nat)
    (sn wi : Bool) (ca : Nat) :
    step M p (enc x) ⟨"answer", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ = none ∧
    (step M p (enc x) ⟨"answerSame", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ ≠
      none → an = x.st ∧ sn = true) :=
  ⟨by rw [step_answer]; exact ite_none fun c => c.2.2.2.2.2.2.2 hx,
   fun h => ((answer_same_spec ..).mp h).2.2.2.2.2⟩

theorem answer_exclusive (p : Params) (x : Rq) (ho : Bool) (cg an ex : Nat) (sn wi : Bool) (ca : Nat)
    (h : step M p (enc x) ⟨"answerSame", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi,
      natV ca]⟩ ≠ none) :
    step M p (enc x) ⟨"answer", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ = none := by
  have hs := ((answer_same_spec ..).mp h).2.2.2.2.2
  rw [step_answer]
  exact ite_none fun c => c.2.2.2.2.2.2.1 hs

theorem answer_bumps {p : Params} {x y : Rq} {ho : Bool} {cg an ex : Nat} {sn wi : Bool} {ca : Nat} {s' : State}
    (h : step M p (enc x) ⟨"answer", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ =
      some s') (hy : s' = enc y) : y.rev = x.rev + 1 ∧ y.st = an := by
  subst hy
  unpack_step step_answer at h
  exact ⟨rfl, rfl⟩

theorem answer_expected (p : Params) (x : Rq) (ho : Bool) (cg an ex : Nat) (sn wi : Bool) (ca : Nat) :
    (step M p (enc x) ⟨"answer", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ ≠ none →
      ex = 0 ∨ ex = x.rev) ∧
    (step M p (enc x) ⟨"answerSame", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ ≠
      none → ex = 0 ∨ ex = x.rev) :=
  ⟨fun h => ((answer_spec ..).mp h).2.2.2.2.2.1.2.2.2.2.2.1,
   fun h => ((answer_same_spec ..).mp h).2.2.2.2.1.2.2.2.2.2.1⟩

theorem answer_accept_proposal (p : Params) (x : Rq) (ho : Bool) (cg an ex : Nat) (sn wi : Bool) (ca : Nat)
    (hp : x.prop = true) (hs : x.st = 1) (ha : an = 2) :
    step M p (enc x) ⟨"answer", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ ≠ none →
      wi = true ∧ x.prev = ca := fun h =>
  ((answer_spec ..).mp h).2.2.2.2.2.1.2.2.2.2.2.2.resolve_left fun hc => hc ⟨hp, hs, ha⟩

theorem answer_holder (p : Params) (x : Rq) (ho : Bool) (cg an ex : Nat) (sn wi : Bool) (ca : Nat) :
    (step M p (enc x) ⟨"answer", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ ≠ none →
      ho = true ∧ x.tgen = cg ∧ x.st ≠ 5 ∧ x.st ≠ 0) ∧
    (step M p (enc x) ⟨"answerSame", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ ≠
      none → ho = true ∧ x.tgen = cg ∧ x.st ≠ 5 ∧ x.st ≠ 0) :=
  ⟨fun h => by
    obtain ⟨-, -, -, -, -, ⟨-, hho, hn0, hg, hn5, -, -⟩, -⟩ := (answer_spec ..).mp h
    exact ⟨hho, hg, hn5, hn0⟩,
   fun h => by
    obtain ⟨-, -, -, -, ⟨-, hho, hn0, hg, hn5, -, -⟩, -⟩ := (answer_same_spec ..).mp h
    exact ⟨hho, hg, hn5, hn0⟩⟩

theorem superseded_unanswerable (p : Params) (x : Rq) (hx : x.st = 5) (ho : Bool) (cg an ex : Nat)
    (sn wi : Bool) (ca : Nat) :
    step M p (enc x) ⟨"answer", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ = none ∧
    step M p (enc x) ⟨"answerSame", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ =
      none :=
  ⟨by rw [step_answer]; exact ite_none fun c => c.2.2.2.2.2.1.2.2.2.2.1 hx,
   by rw [step_answerSame]; exact ite_none fun c => c.2.2.2.2.1.2.2.2.2.1 hx⟩

theorem stale_unanswerable (p : Params) (x : Rq) (hx : x.tgen ≠ cg) (ho : Bool) (an ex : Nat) (sn wi : Bool)
    (ca : Nat) :
    step M p (enc x) ⟨"answer", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ = none ∧
    step M p (enc x) ⟨"answerSame", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ =
      none :=
  ⟨by rw [step_answer]; exact ite_none fun c => hx c.2.2.2.2.2.1.2.2.2.1,
   by rw [step_answerSame]; exact ite_none fun c => hx c.2.2.2.2.1.2.2.2.1⟩

theorem non_holder_unanswerable (p : Params) (x : Rq) (cg an ex : Nat) (sn wi : Bool) (ca : Nat) :
    step M p (enc x) ⟨"answer", [boolV false, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ = none ∧
    step M p (enc x) ⟨"answerSame", [boolV false, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ =
      none :=
  ⟨by rw [step_answer]; exact ite_none fun c => Bool.false_ne_true c.2.2.2.2.2.1.2.1,
   by rw [step_answerSame]; exact ite_none fun c => Bool.false_ne_true c.2.2.2.2.1.2.1⟩

theorem supersede_spec (p : Params) (x : Rq) (ng : Nat) :
    step M p (enc x) ⟨"supersede", [natV ng]⟩ ≠ none ↔
      ng ≤ p "maxGen" ∧ x.rev + 1 ≤ p "maxRev" ∧ x.tgen < ng ∧ (x.st = 1 ∨ x.st = 2) := by
  rw [step_supersede, ite_ne_none_iff]

theorem supersede_result (p : Params) (x : Rq) (ng : Nat) {s' : State}
    (h : step M p (enc x) ⟨"supersede", [natV ng]⟩ = some s') :
    s' = enc { x with st := 5, rev := x.rev + 1 } := by
  rw [step_supersede] at h
  exact (ite_some_enc h).2

theorem supersede_others (p : Params) (x : Rq) (ng : Nat) :
    (ng ≤ x.tgen → step M p (enc x) ⟨"supersede", [natV ng]⟩ = none) ∧
    (x.st = 0 ∨ 3 ≤ x.st → step M p (enc x) ⟨"supersede", [natV ng]⟩ = none) := by
  refine ⟨fun hn => ?_, fun hn => ?_⟩ <;>
    (rw [step_supersede]; apply ite_none; intro ⟨_, _, c3, c4⟩; omega)

theorem supersede_then_unanswerable (p : Params) (x : Rq) (ng : Nat) {s' : State}
    (h : step M p (enc x) ⟨"supersede", [natV ng]⟩ = some s') (ho : Bool) (cg an ex : Nat) (sn wi : Bool)
    (ca : Nat) :
    step M p s' ⟨"answer", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ = none ∧
    step M p s' ⟨"answerSame", [boolV ho, natV cg, enumV an, natV ex, boolV sn, boolV wi, natV ca]⟩ = none := by
  rw [supersede_result p x ng h]
  exact superseded_unanswerable p _ rfl ho cg an ex sn wi ca

end KanderFormal.Proofs.ServerRequest
