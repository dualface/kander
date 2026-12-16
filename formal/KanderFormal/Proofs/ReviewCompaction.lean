import KanderFormal.Machines.ReviewCompaction
import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar

namespace KanderFormal.Proofs.ReviewCompaction

open KanderFormal KanderFormal.Machines.ReviewCompaction KanderFormal.Proofs.Scalar

private abbrev M := reviewCompactionMachine

theorem wellTyped : M.wellTyped = true := by decide

structure RC where
  baseEvaluated : Bool
  c1RunFinal : Bool
  c2Published : Bool
  c3BatchClosed : Bool
  c4MembersFinal : Bool
  c5GroupSettled : Bool
  c6Retention : Bool
  c8Successor : Bool
  compacted : Bool
  deriving DecidableEq

def enc (x : RC) : State := [
  ("baseEvaluated", boolV x.baseEvaluated),
  ("condRunFinal", boolV x.c1RunFinal),
  ("condPublished", boolV x.c2Published),
  ("condBatchClosed", boolV x.c3BatchClosed),
  ("condMembersFinal", boolV x.c4MembersFinal),
  ("condGroupSettled", boolV x.c5GroupSettled),
  ("condRetention", boolV x.c6Retention),
  ("condSuccessor", boolV x.c8Successor),
  ("compacted", boolV x.compacted)
]

def rcBaseSix (x : RC) : Bool :=
  x.c1RunFinal && x.c2Published && x.c3BatchClosed &&
  x.c4MembersFinal && x.c5GroupSettled && x.c6Retention

def rcEligible (x : RC) : Bool :=
  x.baseEvaluated && rcBaseSix x && x.c8Successor

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∃ x : RC, s = enc x

theorem step_evalBase (p : Params) (x : RC) (c1 c2 c3 c4 c5 c6 : Bool) :
    step M p (enc x) ⟨"evalBase", [boolV c1, boolV c2, boolV c3, boolV c4, boolV c5, boolV c6]⟩ =
      if x.baseEvaluated = false then
        some (enc { x with
          baseEvaluated := true, c1RunFinal := c1, c2Published := c2,
          c3BatchClosed := c3, c4MembersFinal := c4, c5GroupSettled := c5,
          c6Retention := c6, c8Successor := true })
      else none := by
  cases x with | mk be b1 b2 b3 b4 b5 b6 b8 cp => cases be <;> rfl

theorem step_markSuccessorUnsettled (p : Params) (x : RC) :
    step M p (enc x) ⟨"markSuccessorUnsettled", []⟩ =
      if x.baseEvaluated = true ∧ x.c8Successor = true then
        some (enc { x with c8Successor := false })
      else none := by
  cases x with | mk be b1 b2 b3 b4 b5 b6 b8 cp => cases be <;> cases b8 <;> rfl

theorem step_compact (p : Params) (x : RC) (dryRun : Bool) :
    step M p (enc x) ⟨"compact", [boolV dryRun]⟩ =
      if rcEligible x = true ∧ dryRun = false ∧ x.compacted = false then
        some (enc { x with compacted := true })
      else none := by
  cases x with | mk be b1 b2 b3 b4 b5 b6 b8 cp =>
  cases be; · rfl
  cases b1; · rfl
  cases b2; · rfl
  cases b3; · rfl
  cases b4; · rfl
  cases b5; · rfl
  cases b6; · rfl
  cases b8; · rfl
  cases dryRun <;> cases cp <;> rfl

theorem step_restartRound (p : Params) (x : RC) :
    step M p (enc x) ⟨"restartRound", []⟩ =
      if x.baseEvaluated = true then
        some (enc { x with
          baseEvaluated := false, c1RunFinal := false, c2Published := false,
          c3BatchClosed := false, c4MembersFinal := false, c5GroupSettled := false,
          c6Retention := false, c8Successor := false })
      else none := by
  cases x with | mk be b1 b2 b3 b4 b5 b6 b8 cp => cases be <;> rfl

theorem init (p : Params) : Inv p (initial M p) :=
  ⟨initial_conforms wellTyped p, ⟨false, false, false, false, false, false, false, false, false⟩, rfl⟩

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = evalBaseEvent ∨ ev = markSuccessorUnsettledEvent ∨ ev = compactEvent ∨ ev = restartRoundEvent := by
  simpa [M, reviewCompactionMachine] using h

private theorem args_6b {p : Params} {n1 n2 n3 n4 n5 n6 : String} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p [boolArg n1, boolArg n2, boolArg n3, boolArg n4, boolArg n5, boolArg n6] vs = some args) :
    ∃ b1 b2 b3 b4 b5 b6, vs = [boolV b1, boolV b2, boolV b3, boolV b4, boolV b5, boolV b6] := by
  obtain ⟨bs, rfl, hlen⟩ := args_bools (by intro d hd; simp [boolArg] at hd; rcases hd with rfl | rfl | rfl | rfl | rfl | rfl <;> rfl) h
  match bs, hlen with
  | [b1, b2, b3, b4, b5, b6], _ => exact ⟨b1, b2, b3, b4, b5, b6, rfl⟩

theorem step_inv (p : Params) (s s' : State) (e : Event)
    (hi : Inv p s) (hstep : step M p s e = some s') : Inv p s' := by
  obtain ⟨hconf, x, rfl⟩ := hi
  refine ⟨step_preserves_conforms hconf hstep, ?_⟩
  obtain ⟨ev, args, hev, hname, hargs⟩ := accepted_event hstep
  cases e with | mk en ea =>
  simp only at hname; subst hname
  rcases events_cases hev with rfl | rfl | rfl | rfl
  · obtain ⟨c1, c2, c3, c4, c5, c6, rfl⟩ := args_6b hargs
    dsimp only [evalBaseEvent] at hstep; rw [step_evalBase] at hstep
    split at hstep <;> cases hstep; exact ⟨_, rfl⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [markSuccessorUnsettledEvent] at hstep; rw [step_markSuccessorUnsettled] at hstep
    split at hstep <;> cases hstep; exact ⟨_, rfl⟩
  · obtain ⟨dr, rfl⟩ := args_b hargs
    dsimp only [compactEvent] at hstep; rw [step_compact] at hstep
    split at hstep <;> cases hstep; exact ⟨_, rfl⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [restartRoundEvent] at hstep; rw [step_restartRound] at hstep
    split at hstep <;> cases hstep; exact ⟨_, rfl⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

theorem all_conditions_required_before_compact (p : Params) (x : RC) (dryRun : Bool) :
    (step M p (enc x) ⟨"compact", [boolV dryRun]⟩).isSome = true ↔
      (x.baseEvaluated = true ∧ x.c1RunFinal = true ∧ x.c2Published = true ∧ x.c3BatchClosed = true ∧
       x.c4MembersFinal = true ∧ x.c5GroupSettled = true ∧ x.c6Retention = true ∧
       x.c8Successor = true ∧ dryRun = false ∧ x.compacted = false) := by
  rw [step_compact]
  by_cases h : rcEligible x = true ∧ dryRun = false ∧ x.compacted = false
  · obtain ⟨hel, hdr, hcp⟩ := h
    rw [ite_eq_left_iff.mpr (fun hn => absurd ⟨hel, hdr, hcp⟩ hn)]
    simp only [Option.isSome_some, true_iff]
    simp only [rcEligible, rcBaseSix, Bool.and_eq_true] at hel
    exact ⟨hel.1.1, hel.1.2.1.1.1.1.1, hel.1.2.1.1.1.1.2, hel.1.2.1.1.1.2,
      hel.1.2.1.1.2, hel.1.2.1.2, hel.1.2.2, hel.2, hdr, hcp⟩
  · simp only [h, ite_false, Option.isSome_none, Bool.false_eq_true, false_iff]
    intro ⟨hbe, h1, h2, h3, h4, h5, h6, h8, hdr, hcp⟩
    exact h ⟨by simp [rcEligible, rcBaseSix, hbe, h1, h2, h3, h4, h5, h6, h8], hdr, hcp⟩

theorem dryRun_never_mutates (p : Params) (x : RC) :
    step M p (enc x) ⟨"compact", [boolV true]⟩ = none := by
  rw [step_compact]; simp

theorem compact_once_and_monotone (p : Params) (x : RC) (hcp : x.compacted = true) :
    (∀ dr, step M p (enc x) ⟨"compact", [boolV dr]⟩ = none) ∧
    (∀ e s', step M p (enc x) e = some s' → ∃ y : RC, s' = enc y ∧ y.compacted = true) := by
  refine ⟨fun dr => by rw [step_compact]; simp [hcp], fun e s' hstep => ?_⟩
  obtain ⟨ev, args, hev, hname, hargs⟩ := accepted_event hstep
  cases e with | mk en ea =>
  simp only at hname; subst hname
  rcases events_cases hev with rfl | rfl | rfl | rfl
  · obtain ⟨c1, c2, c3, c4, c5, c6, rfl⟩ := args_6b hargs
    dsimp only [evalBaseEvent] at hstep; rw [step_evalBase] at hstep
    split at hstep <;> cases hstep; exact ⟨_, rfl, hcp⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [markSuccessorUnsettledEvent] at hstep; rw [step_markSuccessorUnsettled] at hstep
    split at hstep <;> cases hstep; exact ⟨_, rfl, hcp⟩
  · obtain ⟨dr, rfl⟩ := args_b hargs
    dsimp only [compactEvent] at hstep; rw [step_compact] at hstep; simp [hcp] at hstep
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [restartRoundEvent] at hstep; rw [step_restartRound] at hstep
    split at hstep <;> cases hstep; exact ⟨_, rfl, hcp⟩

theorem protective_subset_exact (p : Params) (x : RC) :
    evalQuery M p (enc x) isProtectiveOnlyQuery =
      some (boolV (
        x.baseEvaluated &&
        (x.c4MembersFinal && x.c5GroupSettled && x.c6Retention && x.c8Successor) &&
        (!x.c1RunFinal || !x.c2Published || !x.c3BatchClosed))) := by
  cases x with | mk be b1 b2 b3 b4 b5 b6 b8 cp =>
  cases be; · rfl
  cases b4; · rfl
  cases b5; · rfl
  cases b6; · rfl
  cases b8; · rfl
  cases b1 <;> cases b2 <;> cases b3 <;> rfl

theorem witness_2step_compaction_done (p : Params) :
    ∃ s1 s2 : State, Reachable M p s1 ∧ Reachable M p s2 ∧
      evalQuery M p s1 isEligibleQuery = some (boolV true) ∧
      evalQuery M p s2 isCompactedDoneQuery = some (boolV true) := by
  have h0 : Reachable M p (enc ⟨false, false, false, false, false, false, false, false, false⟩) := .init
  have h1 : Reachable M p (enc ⟨true, true, true, true, true, true, true, true, false⟩) :=
    .step ⟨"evalBase", [boolV true, boolV true, boolV true, boolV true, boolV true, boolV true]⟩ h0 rfl
  have h2 : Reachable M p (enc ⟨true, true, true, true, true, true, true, true, true⟩) :=
    .step ⟨"compact", [boolV false]⟩ h1 rfl
  exact ⟨_, _, h1, h2, rfl, rfl⟩

section PredecessorGraph

variable {N : Nat}

inductive SuccChain (prev : Fin N → Option (Fin N)) : Fin N → Fin N → Prop where
  | refl (r : Fin N) : SuccChain prev r r
  | step {s p r : Fin N} : prev s = some p → SuccChain prev p r → SuccChain prev s r

theorem SuccChain.trans {prev : Fin N → Option (Fin N)} {a b c : Fin N}
    (h1 : SuccChain prev a b) (h2 : SuccChain prev b c) : SuccChain prev a c := by
  induction h1 with
  | refl => exact h2
  | step h _ ih => exact .step h (ih h2)

def applyPredEdge (prev : Fin N → Option (Fin N)) (id : Fin N)
    (st : (Fin N → Bool) × Bool) : (Fin N → Bool) × Bool :=
  match prev id with
  | some p => if !st.1 id && st.1 p then (fun x => if x = p then false else st.1 x, true) else st
  | none => st

def sweepPredEdges (prev : Fin N → Option (Fin N)) :
    List (Fin N) → (Fin N → Bool) × Bool → (Fin N → Bool) × Bool
  | [], st => st
  | id :: rest, st => sweepPredEdges prev rest (applyPredEdge prev id st)

def predClosureRound (prev : Fin N → Option (Fin N)) (settled : Fin N → Bool) :
    (Fin N → Bool) × Bool :=
  sweepPredEdges prev (List.finRange N) (settled, false)

def predClosureIter (k : Nat) (prev : Fin N → Option (Fin N)) (settled : Fin N → Bool) :
    Fin N → Bool :=
  match k with
  | 0 => settled
  | k' + 1 =>
    let res := predClosureRound prev settled
    if res.2 then predClosureIter k' prev res.1 else res.1

private def trueCount (f : Fin N → Bool) : Nat := ((List.finRange N).filter f).length

private theorem filter_length_le {α : Type} (l : List α) (f : α → Bool) :
    (l.filter f).length ≤ l.length := by
  induction l with
  | nil => simp
  | cons a t ih => simp only [List.filter]; cases f a <;> simp <;> omega

private theorem filter_length_mono {α : Type} (l : List α) (f g : α → Bool)
    (h : ∀ x, g x = true → f x = true) : (l.filter g).length ≤ (l.filter f).length := by
  induction l with
  | nil => simp
  | cons a t ih =>
    simp only [List.filter]
    cases hg : g a
    · cases f a <;> simp <;> omega
    · rw [h a hg]; simp; omega

private theorem filter_length_strict {α : Type} [DecidableEq α] (l : List α) (f : α → Bool) (p : α)
    (hmem : p ∈ l) (hp : f p = true) :
    (l.filter (fun x => if x = p then false else f x)).length < (l.filter f).length := by
  induction l with
  | nil => cases hmem
  | cons a t ih =>
    simp only [List.filter]
    by_cases hap : a = p
    · subst hap; simp only [ite_true, hp, List.length_cons]
      have hle := filter_length_mono t f (fun x => if x = a then false else f x) (fun x hx => by by_cases hxa : x = a <;> simp_all)
      omega
    · simp only [hap, ite_false]
      have hmem' : p ∈ t := by
        rcases List.mem_cons.mp hmem with rfl | ht
        · exact absurd rfl hap
        · exact ht
      have hlt := ih hmem'
      cases f a
      · exact hlt
      · simp only [List.length_cons]; omega

private theorem applyPredEdge_defl (prev : Fin N → Option (Fin N)) (id : Fin N) (st : (Fin N → Bool) × Bool) :
    (∀ x, (applyPredEdge prev id st).1 x = true → st.1 x = true) ∧
    (st.2 = true → (applyPredEdge prev id st).2 = true) ∧
    trueCount (applyPredEdge prev id st).1 ≤ trueCount st.1 ∧
    (st.2 = false → (applyPredEdge prev id st).2 = true → trueCount (applyPredEdge prev id st).1 < trueCount st.1) := by
  unfold applyPredEdge
  cases prev id with
  | none => exact ⟨fun _ h => h, fun h => h, Nat.le_refl _, fun h0 h1 => by rw [h0] at h1; cases h1⟩
  | some p =>
    cases hid : st.1 id <;> cases hp : st.1 p
    · simp only [Bool.not_false, hp, Bool.and_false, Bool.false_eq_true, ite_false]
      exact ⟨fun _ h => h, fun h => h, Nat.le_refl _, fun h0 h1 => by rw [h0] at h1; cases h1⟩
    · simp only [Bool.not_false, hp, Bool.and_true, ite_true]
      refine ⟨fun x hx => by by_cases hxp : x = p <;> simp_all, fun _ => trivial,
        Nat.le_of_lt (filter_length_strict (List.finRange N) st.1 p (List.mem_finRange p) hp),
        fun _ _ => filter_length_strict (List.finRange N) st.1 p (List.mem_finRange p) hp⟩
    · simp only [Bool.not_true, Bool.false_and, Bool.false_eq_true, ite_false]
      exact ⟨fun _ h => h, fun h => h, Nat.le_refl _, fun h0 h1 => by rw [h0] at h1; cases h1⟩
    · simp only [Bool.not_true, Bool.false_and, Bool.false_eq_true, ite_false]
      exact ⟨fun _ h => h, fun h => h, Nat.le_refl _, fun h0 h1 => by rw [h0] at h1; cases h1⟩

private theorem sweepPredEdges_props (prev : Fin N → Option (Fin N)) (l : List (Fin N)) (st : (Fin N → Bool) × Bool) :
    (∀ x, (sweepPredEdges prev l st).1 x = true → st.1 x = true) ∧
    (st.2 = true → (sweepPredEdges prev l st).2 = true) ∧
    trueCount (sweepPredEdges prev l st).1 ≤ trueCount st.1 ∧
    (st.2 = false → (sweepPredEdges prev l st).2 = true → trueCount (sweepPredEdges prev l st).1 < trueCount st.1) := by
  induction l generalizing st with
  | nil =>
    simp only [sweepPredEdges]
    exact ⟨fun _ h => h, fun h => h, Nat.le_refl _, fun h0 h1 => by rw [h0] at h1; cases h1⟩
  | cons id rest ih =>
    have ⟨hd1, hc1, hle1, hlt1⟩ := applyPredEdge_defl prev id st
    have ⟨hd2, hc2, hle2, hlt2⟩ := ih (applyPredEdge prev id st)
    refine ⟨fun x hx => hd1 x (hd2 x hx), fun h => hc2 (hc1 h), Nat.le_trans hle2 hle1, fun h0 hchg => ?_⟩
    cases hmid : (applyPredEdge prev id st).2
    · exact Nat.lt_of_lt_of_le (hlt2 hmid hchg) hle1
    · exact Nat.lt_of_le_of_lt hle2 (hlt1 h0 hmid)

private theorem sweepPredEdges_closed (prev : Fin N → Option (Fin N)) (l : List (Fin N)) (settled : Fin N → Bool)
    (hunch : (sweepPredEdges prev l (settled, false)).2 = false) :
    (sweepPredEdges prev l (settled, false)).1 = settled ∧
    ∀ id ∈ l, ∀ p, prev id = some p → settled id = false → settled p = false := by
  induction l with
  | nil => exact ⟨rfl, by simp⟩
  | cons id rest ih =>
    simp only [sweepPredEdges] at hunch ⊢
    have hmid : (applyPredEdge prev id (settled, false)).2 = false := by
      cases h : (applyPredEdge prev id (settled, false)).2
      · rfl
      · simp [(sweepPredEdges_props prev rest (applyPredEdge prev id (settled, false))).2.1 h] at hunch
    have hstep : applyPredEdge prev id (settled, false) = (settled, false) ∧
        ∀ p, prev id = some p → settled id = false → settled p = false := by
      unfold applyPredEdge at hmid ⊢
      cases hprev : prev id with
      | none => exact ⟨rfl, by simp⟩
      | some p => cases hid : settled id <;> cases hp : settled p <;> simp_all
    rw [hstep.1] at hunch ⊢
    have ⟨heq, hall⟩ := ih hunch
    refine ⟨heq, fun x hx p hpx hxf => ?_⟩
    rcases List.mem_cons.mp hx with rfl | ht
    · exact hstep.2 p hpx hxf
    · exact hall x ht p hpx hxf

private theorem sweepPredEdges_clean (prev : Fin N → Option (Fin N)) (base : Fin N → Bool)
    (l : List (Fin N)) (st : (Fin N → Bool) × Bool)
    (hinv : ∀ r, (∀ s, SuccChain prev s r → base s = true) → st.1 r = true) :
    ∀ r, (∀ s, SuccChain prev s r → base s = true) → (sweepPredEdges prev l st).1 r = true := by
  induction l generalizing st with
  | nil => exact hinv
  | cons id rest ih =>
    refine ih _ fun r hclean => ?_
    unfold applyPredEdge
    cases hprev : prev id with
    | none => exact hinv r hclean
    | some p =>
      cases hid : st.1 id <;> cases hp : st.1 p
      · simp only [Bool.not_false, hp, Bool.and_false, Bool.false_eq_true, ite_false]; exact hinv r hclean
      · simp only [Bool.not_false, hp, Bool.and_true, ite_true]
        by_cases hrp : r = p
        · subst hrp
          have := hinv id (fun s hs => hclean s (SuccChain.trans hs (SuccChain.step hprev (.refl r))))
          simp [hid] at this
        · simp [hrp, hinv r hclean]
      · simp only [Bool.not_true, Bool.false_and, Bool.false_eq_true, ite_false]; exact hinv r hclean
      · simp only [Bool.not_true, Bool.false_and, Bool.false_eq_true, ite_false]; exact hinv r hclean

private theorem predClosureIter_props (k : Nat) (prev : Fin N → Option (Fin N)) (settled : Fin N → Bool)
    (hk : trueCount settled ≤ k) :
    (∀ x, predClosureIter k prev settled x = true → settled x = true) ∧
    (∀ s p, prev s = some p → predClosureIter k prev settled s = false → predClosureIter k prev settled p = false) := by
  induction k generalizing settled with
  | zero =>
    have hzero : ∀ x, settled x = false := fun x => by
      cases hx : settled x
      · rfl
      · have : 0 < trueCount settled := List.length_pos_of_mem (List.mem_filter.mpr ⟨List.mem_finRange x, hx⟩); omega
    simp [predClosureIter, hzero]
  | succ k' ih =>
    simp only [predClosureIter]
    have ⟨hd, _, _, hlt⟩ := sweepPredEdges_props prev (List.finRange N) (settled, false)
    cases hchg : (predClosureRound prev settled).2
    · simp only [Bool.false_eq_true, ite_false]
      have ⟨heq, hclosed⟩ := sweepPredEdges_closed prev (List.finRange N) settled hchg
      exact ⟨fun x hx => by rw [predClosureRound, heq] at hx; exact hx,
        fun s p hsp hsf => by rw [predClosureRound, heq] at hsf ⊢; exact hclosed s (List.mem_finRange s) p hsp hsf⟩
    · simp only [ite_true]
      have hcnt : trueCount (predClosureRound prev settled).1 ≤ k' := by
        have hlt' : trueCount (predClosureRound prev settled).1 < trueCount settled := hlt rfl hchg
        omega
      have ⟨hd2, hclosed2⟩ := ih (predClosureRound prev settled).1 hcnt
      exact ⟨fun x hx => hd x (hd2 x hx), hclosed2⟩

private theorem predClosureIter_clean (k : Nat) (prev : Fin N → Option (Fin N)) (base settled : Fin N → Bool)
    (hinv : ∀ r, (∀ s, SuccChain prev s r → base s = true) → settled r = true) :
    ∀ r, (∀ s, SuccChain prev s r → base s = true) → predClosureIter k prev settled r = true := by
  induction k generalizing settled with
  | zero => exact hinv
  | succ k' ih =>
    simp only [predClosureIter]
    have hnext := sweepPredEdges_clean prev base (List.finRange N) (settled, false) hinv
    cases (predClosureRound prev settled).2
    · exact hnext
    · exact ih _ hnext

theorem predecessor_closure_fixedpoint_complete (prev : Fin N → Option (Fin N))
    (baseSettled : Fin N → Bool) (r : Fin N) :
    predClosureIter N prev baseSettled r = true ↔ (∀ s, SuccChain prev s r → baseSettled s = true) := by
  have hle : trueCount baseSettled ≤ N := by simpa [trueCount, List.length_finRange] using filter_length_le (List.finRange N) baseSettled
  have ⟨hdefl, hclosed⟩ := predClosureIter_props N prev baseSettled hle
  constructor
  · intro hr s hchain
    have hs : predClosureIter N prev baseSettled s = true := by
      induction hchain with
      | refl => exact hr
      | @step s0 p0 r0 hsp _ ih =>
        have hpTrue := ih hr
        cases hval : predClosureIter N prev baseSettled s0
        · have hpf := hclosed s0 p0 hsp hval; rw [hpTrue] at hpf; cases hpf
        · rfl
    exact hdefl s hs
  · exact predClosureIter_clean N prev baseSettled baseSettled (fun x hx => hx x (.refl x)) r

end PredecessorGraph

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``all_conditions_required_before_compact,
  ``dryRun_never_mutates,
  ``compact_once_and_monotone,
  ``protective_subset_exact,
  ``witness_2step_compaction_done,
  ``predecessor_closure_fixedpoint_complete
]

end KanderFormal.Proofs.ReviewCompaction
